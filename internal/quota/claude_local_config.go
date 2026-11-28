package quota

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const maxClaudeConfigSize = 8 << 20

var errClaudeLocalConfigUnavailable = errors.New("Claude local quota config unavailable")

type claudeLocalAccount struct {
	accountUUID, email, displayName             string
	organizationUUID, organizationName          string
	organizationType, organizationRateLimitTier string
}

type claudeLocalWindow struct {
	Utilization *int   `json:"utilization"`
	ResetsAt    string `json:"resets_at"`
}

type claudeLocalLimit struct {
	claudeLocalWindow
	Kind  string `json:"kind"`
	Scope struct {
		Model struct {
			DisplayName string `json:"display_name"`
		} `json:"model"`
	} `json:"scope"`
}

type claudeLocalUsage struct {
	FetchedAtMS        int64
	FiveHour, SevenDay *claudeLocalWindow
	Limits             []claudeLocalLimit
}

// A decoded config is immutable after publication by the process cache.
type claudeLocalConfig struct {
	account *claudeLocalAccount
	usage   *claudeLocalUsage
}

type claudeConfigCache struct {
	mu     sync.Mutex
	path   string
	size   int64
	mtime  time.Time
	config *claudeLocalConfig
	err    error
}

var claudeConfigProcessCache claudeConfigCache

func readClaudeLocalConfig(home string) (*claudeLocalConfig, error) {
	return claudeConfigProcessCache.read(home, false)
}

// rereadClaudeLocalConfig bypasses the metadata check after /usage.
func rereadClaudeLocalConfig(home string) (*claudeLocalConfig, error) {
	return claudeConfigProcessCache.read(home, true)
}

func (c *claudeConfigCache) read(home string, force bool) (*claudeLocalConfig, error) {
	// G2 has not established the location for a custom Claude config directory.
	if _, custom := os.LookupEnv("CLAUDE_CONFIG_DIR"); custom || home == "" {
		return nil, errClaudeLocalConfigUnavailable
	}
	path := filepath.Join(home, ".claude.json")
	c.mu.Lock()
	defer c.mu.Unlock()

	// Nonblocking open lets us reject non-regular files without waiting for a
	// writer if the configuration path has been replaced by a FIFO.
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		c.path, c.config = "", nil
		return nil, errClaudeLocalConfigUnavailable
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxClaudeConfigSize {
		c.path, c.config = "", nil
		return nil, errClaudeLocalConfigUnavailable
	}
	if !force && c.path == path && c.size == info.Size() && c.mtime.Equal(info.ModTime()) {
		return c.config, c.err
	}
	reader := &io.LimitedReader{R: file, N: maxClaudeConfigSize + 1}
	config, decodeErr := decodeClaudeLocalConfig(reader)
	after, err := file.Stat()
	if err != nil || reader.N == 0 || info.Size() != after.Size() || !info.ModTime().Equal(after.ModTime()) {
		c.path, c.config = "", nil
		return nil, errClaudeLocalConfigUnavailable
	}
	c.path, c.size, c.mtime = path, info.Size(), info.ModTime()
	c.config, c.err = config, decodeErr
	return c.config, c.err
}

func decodeClaudeLocalConfig(r io.Reader) (*claudeLocalConfig, error) {
	d := json.NewDecoder(r)
	d.UseNumber()
	var config claudeLocalConfig
	var account claudeLocalAccount
	var cachedAccount string
	var usage claudeLocalUsage
	_, err := decodeClaudeConfigObject(d, map[string]any{
		"oauthAccount": func() error {
			present, err := decodeClaudeConfigObject(d, map[string]any{
				"accountUuid":               &account.accountUUID,
				"emailAddress":              &account.email,
				"displayName":               &account.displayName,
				"organizationUuid":          &account.organizationUUID,
				"organizationName":          &account.organizationName,
				"organizationType":          &account.organizationType,
				"organizationRateLimitTier": &account.organizationRateLimitTier,
			})
			if present {
				config.account = &account
			}
			return err
		},
		"cachedUsageUtilization": func() error {
			// A1 voids only the cache when its contents have an unexpected shape:
			// oauthAccount stays usable for identity. Take the whole value first, so
			// a syntax error still fails the file, then parse it on its own decoder
			// and drop the cache on any shape or type error.
			var raw json.RawMessage
			if err := d.Decode(&raw); err != nil {
				return err
			}
			cache := json.NewDecoder(bytes.NewReader(raw))
			cache.UseNumber()
			var parsed claudeLocalUsage
			var parsedAccount string
			present, err := decodeClaudeConfigObject(cache, map[string]any{
				"accountUuid": &parsedAccount,
				"fetchedAtMs": &parsed.FetchedAtMS,
				"utilization": func() error {
					_, err := decodeClaudeConfigObject(cache, map[string]any{
						"five_hour": &parsed.FiveHour,
						"seven_day": &parsed.SevenDay,
						"limits":    &parsed.Limits,
					})
					return err
				},
			})
			if err == nil && present {
				usage, cachedAccount = parsed, parsedAccount
				config.usage = &usage
			}
			return nil
		},
	})
	if err != nil || (config.account == nil && config.usage == nil) {
		return nil, errClaudeLocalConfigUnavailable
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errClaudeLocalConfigUnavailable
	}
	if config.account == nil || cachedAccount == "" || cachedAccount != config.account.accountUUID {
		config.usage = nil
	}
	return &config, nil
}

// decodeClaudeConfigObject accepts an absent (null) object. Its whitelist
// contains decode destinations and streaming decoders for nested objects.
func decodeClaudeConfigObject(d *json.Decoder, fields map[string]any) (bool, error) {
	head, err := d.Token()
	if err != nil || head == nil {
		return false, err
	}
	if head != json.Delim('{') {
		return false, errClaudeLocalConfigUnavailable
	}
	for d.More() {
		name, err := d.Token()
		if err != nil {
			return false, err
		}
		key := name.(string)
		field, known := fields[key]
		switch {
		case !known:
			err = skipClaudeConfigValue(d)
		case field == nil:
			err = errClaudeLocalConfigUnavailable
		default:
			switch v := field.(type) {
			case func() error:
				err = v()
			default:
				err = d.Decode(v)
			}
			fields[key] = nil // Repeated known fields are ambiguous.
		}
		if err != nil {
			return false, err
		}
	}
	_, err = d.Token()
	return err == nil, err
}

// Consume unknown values as tokens without building arrays, objects, or
// retaining raw JSON for fields outside the whitelist.
func skipClaudeConfigValue(d *json.Decoder) error {
	depth := 0
	for {
		token, err := d.Token()
		if err != nil {
			return err
		}
		switch token {
		case json.Delim('{'), json.Delim('['):
			depth++
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
		if depth <= 0 {
			return nil
		}
	}
}
