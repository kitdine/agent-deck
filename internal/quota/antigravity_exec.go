package quota

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

var errAntigravityExecutable = errors.New("untrusted Antigravity executable")

// FindAntigravityExecutable checks existence and trust without starting agy.
// A refused PATH result never falls through to the fixed home candidate.
func FindAntigravityExecutable(home string) (string, error) {
	path, _, err := antigravityExecutable(home)
	return path, err
}

func antigravityExecutable(home string) (string, string, error) {
	dirs := make(map[string]bool)
	var pathDirs []string
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if real, ok := resolveTrustedExecutablePath(dir, true, antigravityExecutablePathAllowed); ok &&
			!strings.ContainsRune(real, os.PathListSeparator) && !dirs[real] {
			dirs[real] = true
			pathDirs = append(pathDirs, real)
		}
	}
	candidate, err := exec.LookPath("agy")
	if errors.Is(err, exec.ErrNotFound) {
		if !filepath.IsAbs(home) {
			return "", "", exec.ErrNotFound
		}
		candidate = home + "/.local/bin/agy"
	} else if err != nil {
		if errors.Is(err, exec.ErrDot) {
			return "", "", exec.ErrDot
		}
		return "", "", errAntigravityExecutable
	} else if dir, ok := resolveTrustedExecutablePath(filepath.Dir(candidate), true, antigravityExecutablePathAllowed); !ok || !dirs[dir] {
		return "", "", errAntigravityExecutable
	}
	real, trustErr := walkTrustedExecutablePath(candidate, false, antigravityExecutablePathAllowed)
	if trustErr != nil {
		if errors.Is(err, exec.ErrNotFound) && errors.Is(trustErr, os.ErrNotExist) {
			return "", "", exec.ErrNotFound
		}
		return "", "", errAntigravityExecutable
	}
	if len(pathDirs) == 0 {
		if dir, ok := resolveTrustedExecutablePath(filepath.Dir(real), true, antigravityExecutablePathAllowed); ok &&
			!strings.ContainsRune(dir, os.PathListSeparator) {
			pathDirs = append(pathDirs, dir)
		}
	}
	const executeAccess = 1 // X_OK
	if err := unix.Faccessat(unix.AT_FDCWD, real, executeAccess, unix.AT_EACCESS); err != nil {
		return "", "", errAntigravityExecutable
	}
	return real, strings.Join(pathDirs, string(os.PathListSeparator)), nil
}

func antigravityExecutablePathAllowed(path string) bool {
	path = strings.ToLower(path)
	leaf := filepath.Base(path)
	return !strings.HasSuffix(leaf, ".app") && leaf != "antigravity-acp" &&
		!strings.HasSuffix(path, "/.t3/userdata/providers/antigravity")
}

// AntigravityManualProbe is the injection boundary for a manual cycle.
type AntigravityManualProbe interface {
	Quota(context.Context, time.Time) (AntigravityQuotaReading, Reason)
	Credits(context.Context) Reason
}

// A fixture can also supply an approved usage response for periodic refreshes.
type antigravityUsageProbe interface {
	Usage(context.Context, time.Time) (AntigravityQuotaReading, Reason)
}

type AntigravityQuotaReading struct {
	Windows           []Observation
	Email             string
	PlanTier          string
	CreditsApplicable *bool
}

type antigravityShapes struct {
	// Change the ID whenever any of this version's response contracts change.
	id      string
	usage   antigravityQuotaDecoder
	quota   antigravityQuotaDecoder
	credits func([]byte) bool
}

type antigravityQuotaDecoder func([]byte, time.Time) (AntigravityQuotaReading, bool)

type antigravityExecutor struct {
	home       string
	executable antigravityExecutableFacts
	env        []string
	capability antigravityCapability
	shapes     antigravityShapes
	cache      antigravityCapabilityCache
	admit      func(context.Context) (context.Context, error)
	refused    bool // the marker did not admit the last command
}

func newAntigravityExecutor(home string) (*antigravityExecutor, error) {
	path, trustedPath, err := antigravityExecutable(home)
	if err != nil {
		return nil, err
	}
	executable, ok := readAntigravityExecutableFacts(path)
	if !ok {
		return nil, errAntigravityExecutable
	}
	physical, ok := resolveTrustedExecutablePath(home, true, antigravityExecutablePathAllowed)
	if !ok || trustedPath == "" {
		return nil, errAntigravityExecutable
	}
	return &antigravityExecutor{home: physical, executable: executable, env: antigravityEnvironment(physical, trustedPath)}, nil
}

func (p *antigravityExecutor) executableCurrent() bool {
	facts, ok := readAntigravityExecutableFacts(p.executable.Path)
	if !ok || facts != p.executable {
		p.cache.invalidate()
		return false
	}
	return true
}

func antigravityEnvironment(home, trustedPath string) []string {
	env := []string{"HOME=" + home, "PATH=" + trustedPath}
	if tmp, ok := resolveTrustedExecutablePath(os.Getenv("TMPDIR"), true, antigravityExecutablePathAllowed); ok {
		if info, err := os.Lstat(tmp); err == nil && info.Mode().Perm() == 0700 {
			if stat, ok := info.Sys().(*syscall.Stat_t); ok && int(stat.Uid) == os.Geteuid() {
				env = append(env, "TMPDIR="+tmp)
			}
		}
	}
	for _, name := range []string{"LANG", "LC_CTYPE"} {
		value := os.Getenv(name)
		if len(value) > 0 && len(value) <= 64 && strings.IndexFunc(value, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_.@-", r))
		}) == -1 {
			env = append(env, name+"="+value)
		}
	}
	return env
}

func (p *antigravityExecutor) Quota(ctx context.Context, at time.Time) (AntigravityQuotaReading, Reason) {
	var decode antigravityQuotaDecoder
	var args []string
	switch p.capability {
	case antigravityUsage:
		decode, args = p.shapes.usage, []string{"usage", "--json"}
	case antigravityLegacyQuota:
		decode, args = p.shapes.quota, []string{"-p", "/quota", "--output-format", "json"}
	}
	if decode == nil {
		return AntigravityQuotaReading{}, ReasonProbeFailed
	}
	raw, reason := p.query(ctx, args...)
	if reason != "" {
		return AntigravityQuotaReading{}, reason
	}
	if reading, ok := decode(raw, at); ok {
		return reading, ""
	}
	return AntigravityQuotaReading{}, ReasonParseFailed
}

func (p *antigravityExecutor) Credits(ctx context.Context) Reason {
	if p.shapes.credits == nil || p.capability != antigravityUsage && p.capability != antigravityLegacyQuota {
		return ReasonProbeFailed
	}
	raw, reason := p.query(ctx, "-p", "/credits", "--output-format", "json")
	if reason != "" {
		return reason
	}
	if !p.shapes.credits(raw) {
		return ReasonParseFailed
	}
	return ""
}

const (
	antigravityOutputLimit = 1 << 20
	antigravityAuthPrompt  = "Authentication required."
)

func (p *antigravityExecutor) query(ctx context.Context, args ...string) ([]byte, Reason) {
	if ctx.Err() != nil || !p.executableCurrent() {
		return nil, ReasonProbeFailed
	}
	if p.admit != nil {
		var err error
		if ctx, err = p.admit(ctx); err != nil {
			p.refused = true
			return nil, ReasonProbeFailed
		}
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	stdout, stderr := antigravityOutput{capture: true, cancel: cancel}, antigravityOutput{cancel: cancel}
	cmd := exec.Command(p.executable.Path, args...)
	cmd.Env, cmd.Dir = p.env, p.home
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = refreshProcessExit
	group, err := startQueryProcess(child, cmd, nil)
	if err != nil {
		p.refused = queryStartError(err) != nil
		return nil, ReasonProbeFailed
	}
	err = group.wait()
	canceled := ctx.Err() != nil
	// A descendant can outlive the client even after closing both streams.
	group.end()
	if stdout.auth || stderr.auth {
		return nil, ReasonSignedOut
	}
	if err != nil || canceled || stdout.overflow || stderr.overflow {
		return nil, ReasonProbeFailed
	}
	return stdout.data.Bytes(), ""
}

type antigravityOutput struct {
	data     bytes.Buffer
	tail     []byte
	size     int
	capture  bool
	auth     bool
	overflow bool
	cancel   context.CancelFunc
}

func (w *antigravityOutput) Write(p []byte) (int, error) {
	const overlap = len(antigravityAuthPrompt) - 1
	prefix := append(w.tail, p[:min(len(p), overlap)]...)
	if bytes.Contains(prefix, []byte(antigravityAuthPrompt)) || bytes.Contains(p, []byte(antigravityAuthPrompt)) {
		w.auth = true
		w.cancel()
	}
	if len(p) >= overlap {
		w.tail = append(w.tail[:0], p[len(p)-overlap:]...)
	} else {
		w.tail = append(w.tail[:0], prefix[max(0, len(prefix)-overlap):]...)
	}
	n := min(len(p), antigravityOutputLimit-w.size)
	if w.capture {
		_, _ = w.data.Write(p[:n])
	}
	w.size += n
	if n != len(p) {
		w.overflow = true
		w.cancel()
	}
	return len(p), nil
}

// decodeAntigravityUsageJSON reads `agy usage --json`. It accepts only a
// completed usage command that started no turn, and names windows the same
// way the status line does so both sources update one window.
func decodeAntigravityUsageJSON(raw []byte, at time.Time) (AntigravityQuotaReading, bool) {
	if len(raw) > MaxStatusLinePayloadBytes || !utf8.Valid(raw) {
		return AntigravityQuotaReading{}, false
	}
	if _, err := orderedAntigravityObject(raw); err != nil || !antigravityKeysDistinctIgnoringCase(raw) {
		return AntigravityQuotaReading{}, false
	}
	var response struct {
		Status   string `json:"status"`
		NumTurns *int   `json:"num_turns"`
		Command  struct {
			Name string `json:"name"`
			Data struct {
				Groups []struct {
					Buckets []struct {
						ID                string          `json:"id"`
						RemainingFraction json.RawMessage `json:"remaining_fraction"`
						ResetTime         json.RawMessage `json:"reset_time"`
					} `json:"buckets"`
				} `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if json.Unmarshal(raw, &response) != nil || response.Status != "SUCCESS" || response.Command.Name != "usage" ||
		response.NumTurns == nil || *response.NumTurns != 0 {
		return AntigravityQuotaReading{}, false
	}
	var reading AntigravityQuotaReading
	var buckets []antigravityUsageBucket
	seen := map[string]bool{}
	for _, group := range response.Command.Data.Groups {
		for _, bucket := range group.Buckets {
			if bucket.ID == "" || seen[bucket.ID] || bucket.RemainingFraction == nil {
				return AntigravityQuotaReading{}, false
			}
			seen[bucket.ID] = true
			fields := map[string]json.RawMessage{"remaining_fraction": bucket.RemainingFraction}
			if bucket.ResetTime != nil {
				fields["reset_time"] = bucket.ResetTime
			}
			value, err := json.Marshal(fields)
			if err != nil {
				return AntigravityQuotaReading{}, false
			}
			buckets = append(buckets, antigravityUsageBucket{id: bucket.ID, value: value})
		}
	}
	// The status line lists buckets by name. Keep that order here so the
	// windows do not swap places when the source alternates.
	slices.SortStableFunc(buckets, func(a, b antigravityUsageBucket) int { return strings.Compare(a.id, b.id) })
	for _, bucket := range buckets {
		window, ok := antigravityBucketV1(antigravityJSONField{name: bucket.id, value: bucket.value}, at.UTC(), len(reading.Windows))
		if !ok || !window.UsedPercentKnown {
			return AntigravityQuotaReading{}, false
		}
		window.Source = SourceAntigravityQuota
		reading.Windows = append(reading.Windows, window)
	}
	return reading, len(reading.Windows) > 0
}

// antigravityFoldRune maps a rune to the smallest member of its simple
// case-folding orbit, so "s", "S" and U+017F compare equal.
func antigravityFoldRune(r rune) rune {
	least := r
	for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
		least = min(least, next)
	}
	return least
}

type antigravityUsageBucket struct {
	id    string
	value []byte
}

// antigravityKeysDistinctIgnoringCase reports whether no object in raw holds
// two keys that differ only by case. encoding/json matches struct fields under
// Unicode simple case folding, so such a pair could replace a checked field.
func antigravityKeysDistinctIgnoringCase(raw []byte) bool {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	type frame struct {
		object bool
		key    bool
		seen   map[string]bool
	}
	var stack []frame
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return len(stack) == 0
		}
		if err != nil {
			return false
		}
		top := len(stack) - 1
		if delim, ok := token.(json.Delim); ok {
			switch delim {
			case '{':
				stack = append(stack, frame{object: true, key: true, seen: map[string]bool{}})
			case '[':
				stack = append(stack, frame{})
			default:
				stack = stack[:top]
				if top > 0 && stack[top-1].object {
					stack[top-1].key = true
				}
			}
			continue
		}
		if top < 0 || !stack[top].object {
			continue
		}
		if !stack[top].key {
			stack[top].key = true
			continue
		}
		name, _ := token.(string)
		folded := strings.Map(antigravityFoldRune, name)
		if stack[top].seen[folded] {
			return false
		}
		stack[top].seen[folded] = true
		stack[top].key = false
	}
}
