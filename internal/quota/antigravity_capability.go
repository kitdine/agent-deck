package quota

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/platform"
	"golang.org/x/sys/unix"
)

type antigravityCapability string

const (
	antigravityUsage       antigravityCapability = "usage"
	antigravityLegacyQuota antigravityCapability = "legacy_quota"
	antigravityUnsupported antigravityCapability = "unsupported"
	antigravityUnknown     antigravityCapability = "unknown"

	antigravityCapabilityName    = "quota-capability-antigravity.json"
	antigravityCapabilityVersion = 1
	antigravityCapabilityLimit   = 4096
)

type antigravityVersionFormat struct {
	id    string
	parse func([]byte) (string, bool)
}

type antigravityProfileRegistry struct {
	versions []antigravityVersionFormat
	shapes   map[string]antigravityShapes // normalized version -> registered response shapes
}

// No native version or response format has passed G1.
var registeredAntigravityProfiles antigravityProfileRegistry

func (r antigravityProfileRegistry) permitsDiscovery(trigger Trigger) bool {
	if len(r.versions) == 0 {
		return false
	}
	for _, shapes := range r.shapes {
		if shapes.usage != nil || trigger == TriggerManual && shapes.quota != nil {
			return true
		}
	}
	return false
}

func (r antigravityProfileRegistry) digest() string {
	parts := make([]string, 0, len(r.versions)+len(r.shapes))
	for _, format := range r.versions {
		parts = append(parts, fmt.Sprintf("version:%q", format.id))
	}
	for version, shapes := range r.shapes {
		parts = append(parts, fmt.Sprintf("response:%q:%q:%t:%t:%t",
			version, shapes.id, shapes.usage != nil, shapes.quota != nil, shapes.credits != nil))
	}
	slices.Sort(parts)
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:])
}

func (r antigravityProfileRegistry) capability(version string) antigravityCapability {
	var parts [3]uint64
	tokens := strings.Split(version, ".")
	if len(tokens) != len(parts) {
		return antigravityUnknown
	}
	for i, token := range tokens {
		part, err := strconv.ParseUint(token, 10, 64)
		if err != nil || strconv.FormatUint(part, 10) != token {
			return antigravityUnknown
		}
		parts[i] = part
	}
	// The usage subcommand was introduced in the stable 1.5.22 release.
	if slices.Compare(parts[:], []uint64{1, 5, 22}) >= 0 {
		return antigravityUsage
	}
	if r.shapes[version].quota != nil {
		return antigravityLegacyQuota
	}
	return antigravityUnsupported
}

func (r antigravityProfileRegistry) parseVersion(raw []byte) (string, antigravityCapability) {
	version := ""
	for _, format := range r.versions {
		parsed, ok := format.parse(raw)
		if ok {
			if version != "" && parsed != version {
				return "", antigravityUnknown
			}
			version = parsed
		}
	}
	capability := r.capability(version)
	if capability == antigravityUnknown {
		version = ""
	}
	return version, capability
}

type antigravityExecutableFacts struct {
	Path  string    `json:"path"`
	Dev   uint64    `json:"dev"`
	Inode uint64    `json:"inode"`
	Size  int64     `json:"size"`
	Mtime time.Time `json:"mtime"`
	Ctime time.Time `json:"ctime"`
	Mode  uint32    `json:"mode"`
	UID   uint32    `json:"uid"`
}

func readAntigravityExecutableFacts(path string) (antigravityExecutableFacts, bool) {
	real, ok := resolveTrustedExecutablePath(path, false, antigravityExecutablePathAllowed)
	var stat unix.Stat_t
	if !ok || real != path || unix.Lstat(path, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG ||
		stat.Mode&0111 == 0 || stat.Mode&0022 != 0 || stat.Uid != 0 && stat.Uid != uint32(os.Geteuid()) {
		return antigravityExecutableFacts{}, false
	}
	return antigravityExecutableFacts{
		Path: path, Dev: uint64(stat.Dev), Inode: stat.Ino, Size: stat.Size,
		Mtime: time.Unix(stat.Mtim.Unix()).UTC(), Ctime: time.Unix(stat.Ctim.Unix()).UTC(),
		Mode: uint32(stat.Mode), UID: stat.Uid,
	}, true
}

type antigravityCapabilityRecord struct {
	Schema       int                        `json:"record_version"`
	Executable   antigravityExecutableFacts `json:"executable"`
	Version      string                     `json:"version"`
	Capability   antigravityCapability      `json:"capability"`
	ShapesDigest string                     `json:"shapes_digest"`
	CheckedAt    time.Time                  `json:"checked_at"`
	FailureAt    time.Time                  `json:"failure_at,omitzero"`
	BackoffUntil time.Time                  `json:"backoff_until,omitzero"`
}

func (r antigravityCapabilityRecord) matches(executable antigravityExecutableFacts, registry antigravityProfileRegistry, digest string) bool {
	if r.Schema != antigravityCapabilityVersion || r.Executable != executable || r.ShapesDigest != digest || r.CheckedAt.IsZero() {
		return false
	}
	if r.Capability == antigravityUnknown {
		return r.Version == "" && r.FailureAt.Equal(r.CheckedAt) && r.BackoffUntil.After(r.FailureAt)
	}
	known := registry.capability(r.Version)
	return known != antigravityUnknown && known == r.Capability && r.FailureAt.IsZero() && r.BackoffUntil.IsZero()
}

// The refresh lock owns all capability file access. The directory descriptor
// binds relative opens, replacements and removals to that same physical root.
type antigravityCapabilityCache struct {
	root  string
	cycle RefreshCycle
}

func (c antigravityCapabilityCache) ownsLock() bool {
	return c.cycle.owner != nil && c.cycle.owner.checkCycle(c.cycle) == nil
}

func (c antigravityCapabilityCache) open() *os.File {
	if !c.ownsLock() {
		return nil
	}
	root, err := platform.GuardStateRoot(c.root)
	if err != nil {
		return nil
	}
	dir, err := openClaudeIdentityDir(root)
	if err != nil {
		return nil
	}
	if !c.cycle.lock.AcquiredIn(dir) {
		_ = dir.Close()
		return nil
	}
	return dir
}

func (c antigravityCapabilityCache) invalidate() {
	if dir := c.open(); dir != nil {
		defer dir.Close()
		_ = unix.Unlinkat(int(dir.Fd()), antigravityCapabilityName, 0)
	}
}

func readAntigravityCapability(dir int) (record antigravityCapabilityRecord) {
	fd, err := unix.Openat(dir, antigravityCapabilityName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return record
	}
	file := os.NewFile(uintptr(fd), antigravityCapabilityName)
	defer file.Close()
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Mode&07777 != 0600 ||
		stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 || stat.Size <= 0 || stat.Size > antigravityCapabilityLimit {
		return record
	}
	decoder := json.NewDecoder(io.LimitReader(file, antigravityCapabilityLimit+1))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&record) != nil || !errors.Is(decoder.Decode(new(any)), io.EOF) {
		return antigravityCapabilityRecord{}
	}
	return record
}

func writeAntigravityCapability(dir int, record antigravityCapabilityRecord) error {
	name := "." + antigravityCapabilityName + "-" + rand.Text()
	fd, err := unix.Openat(dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	defer unix.Unlinkat(dir, name, 0)
	file := os.NewFile(uintptr(fd), name)
	if err = file.Chmod(0600); err == nil {
		err = json.NewEncoder(file).Encode(record)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := unix.Renameat(dir, name, dir, antigravityCapabilityName); err != nil {
		return err
	}
	if err := unix.Fsync(dir); err != nil {
		_ = unix.Unlinkat(dir, antigravityCapabilityName, 0)
		return err
	}
	return nil
}

func (p *antigravityExecutor) resolveCapability(ctx context.Context, s Scheduler, registry antigravityProfileRegistry) {
	digest := registry.digest()
	var prior antigravityCapabilityRecord
	if dir := p.cache.open(); dir != nil {
		record := readAntigravityCapability(int(dir.Fd()))
		_ = dir.Close()
		if record.matches(p.executable, registry, digest) {
			if record.Capability != antigravityUnknown || s.now().Before(record.BackoffUntil) {
				p.capability, p.shapes = record.Capability, registry.shapes[record.Version]
				return
			}
			prior = record
		}
	}

	// Keep time in the same cycle for checking eligibility again and running
	// the quota command, including its process cleanup.
	deadline, _ := ctx.Deadline()
	versionCutoff := deadline.Add(-refreshGuardWait - refreshProcessExit)
	if ctx.Err() != nil || time.Until(versionCutoff) < refreshProcessExit {
		return
	}
	versionCtx, cancel := context.WithDeadline(ctx, versionCutoff)
	defer cancel()
	raw, reason := p.query(versionCtx, "--version")
	if !p.executableCurrent() {
		return
	}
	record := antigravityCapabilityRecord{
		Schema: antigravityCapabilityVersion, Executable: p.executable, ShapesDigest: digest,
		CheckedAt: s.now().UTC(), Capability: antigravityUnknown,
	}
	if reason == "" {
		record.Version, record.Capability = registry.parseVersion(raw)
	}
	if record.Capability == antigravityUnknown {
		record.FailureAt = record.CheckedAt
		rec := EnvelopeRecord{FailureAt: prior.FailureAt, BackoffUntil: prior.BackoffUntil}
		record.BackoffUntil = record.FailureAt.Add(s.nextBackoff(rec, !prior.FailureAt.IsZero()))
	}
	if dir := p.cache.open(); dir != nil {
		_ = writeAntigravityCapability(int(dir.Fd()), record)
		_ = dir.Close()
	}
	p.capability, p.shapes = record.Capability, registry.shapes[record.Version]
}
