package quota

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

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
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	stdout, stderr := antigravityOutput{capture: true, cancel: cancel}, antigravityOutput{cancel: cancel}
	cmd := exec.CommandContext(child, p.executable.Path, args...)
	cmd.Env, cmd.Dir = p.env, p.home
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = refreshProcessExit
	killGroup := func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.Cancel = killGroup
	if err := cmd.Start(); err != nil {
		return nil, ReasonProbeFailed
	}
	err := cmd.Wait()
	// A descendant can outlive the leader even after closing both streams.
	_ = killGroup()
	if stdout.auth || stderr.auth {
		return nil, ReasonSignedOut
	}
	if err != nil || ctx.Err() != nil || stdout.overflow || stderr.overflow {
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
