//go:build quotaacceptance && !pricingacceptance && !agentdeck_release

package main

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
)

const quotaNativePrefix = "/private/tmp/agentdeck-menubar-acceptance."

//go:embed testdata/quota-native-timeline.json
var quotaNativeTimeline []byte

var quotaNativeRunID = regexp.MustCompile(`^[a-z0-9]{12}$`)

type quotaNativeFileID struct {
	Device uint64 `json:"device"`
	Inode  uint64 `json:"inode"`
}

type quotaNativeBinding struct {
	Run   string            `json:"run"`
	Home  quotaNativeFileID `json:"home"`
	State quotaNativeFileID `json:"state"`
}

type quotaNativeInstallation string

func (h quotaNativeInstallation) AccountHome() (string, error) { return string(h), nil }
func (quotaNativeInstallation) Resolve() platform.InstallationIdentity {
	return platform.InstallationIdentity{Reason: "receipt_missing"}
}

func init() {
	processInstallationResolver = func() (platform.InstallationResolver, error) {
		home, err := quotaNativeHome()
		if err != nil {
			return nil, err
		}
		return quotaNativeInstallation(home), nil
	}
	commandNow = func() time.Time {
		home, err := quotaNativeHome()
		if err == nil {
			var clock struct {
				Now time.Time `json:"now"`
			}
			if readQuotaNativeJSON(filepath.Join(home, "clock.json"), &clock) == nil && !clock.Now.IsZero() {
				return clock.Now
			}
		}
		return time.Now()
	}
	registerAcceptanceCommands = addQuotaNativeCommand
}

func quotaNativeHome() (string, error) {
	run := os.Getenv("AGENTDECK_QUOTA_FIXTURE_RUN")
	home := os.Getenv("HOME")
	if !quotaNativeRunID.MatchString(run) || home != quotaNativePrefix+run+"/home" {
		return "", errors.New("quota fixture requires the registered physical HOME")
	}
	physical, err := filepath.EvalSymlinks(home)
	if err != nil || physical != home {
		return "", errors.New("quota fixture refuses linked HOME")
	}
	var binding quotaNativeBinding
	if err := readQuotaNativeJSON(filepath.Join(home, "quota-native-binding.json"), &binding); err != nil {
		return "", err
	}
	if binding.Run != run || !quotaNativeDirectory(home, binding.Home) ||
		!quotaNativeDirectory(filepath.Join(home, ".agentdeck-dev"), binding.State) {
		return "", errors.New("quota fixture HOME or state root identity changed")
	}
	if _, err := quotaNativeSQLite(filepath.Join(home, ".agentdeck-dev")); err != nil {
		return "", err
	}
	return home, nil
}

// The fixture admits no aliased SQLite leaves. Inspect relative to a pinned
// directory without opening existing files, which could disturb SQLite locks.
type quotaNativeSQLiteID struct {
	root   quotaNativeFileID
	leaves [4]quotaNativeFileID
}

func quotaNativeSQLite(state string) (quotaNativeSQLiteID, error) {
	var identity quotaNativeSQLiteID
	dir, err := unix.Open(state, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return identity, err
	}
	defer unix.Close(dir)
	var parent unix.Stat_t
	if err := unix.Fstat(dir, &parent); err != nil {
		return identity, err
	}
	identity.root = quotaNativeFileID{uint64(parent.Dev), uint64(parent.Ino)}
	for i, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		name := "agentdeck.sqlite3" + suffix
		var st unix.Stat_t
		err := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW)
		if errors.Is(err, unix.ENOENT) {
			continue
		}
		if err != nil {
			return identity, err
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != uint32(os.Geteuid()) ||
			st.Nlink != 1 || st.Dev != parent.Dev || st.Mode&07777 != 0600 {
			return identity, fmt.Errorf("unsafe SQLite fixture leaf %s", name)
		}
		identity.leaves[i] = quotaNativeFileID{uint64(st.Dev), uint64(st.Ino)}
	}
	return identity, nil
}

func quotaNativeDirectory(path string, expected quotaNativeFileID) bool {
	physical, err := filepath.EvalSymlinks(path)
	if err != nil || physical != path {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode() != os.ModeDir|0700 {
		return false
	}
	s, ok := info.Sys().(*syscall.Stat_t)
	return ok && s.Uid == uint32(os.Geteuid()) &&
		quotaNativeFileID{uint64(s.Dev), uint64(s.Ino)} == expected
}

func readQuotaNativeJSON(path string, out any) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok || s.Uid != uint32(os.Geteuid()) || s.Nlink != 1 || info.Mode() != 0600 || info.Size() > 16384 {
		return errors.New("unsafe quota fixture control file")
	}
	descriptor, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(descriptor), path)
	defer file.Close()
	current, err := file.Stat()
	if err != nil || !os.SameFile(info, current) {
		return errors.New("quota fixture control file was replaced")
	}
	raw, err := io.ReadAll(io.LimitReader(file, 16385))
	if err != nil {
		return err
	}
	if len(raw) > 16384 {
		return errors.New("oversized quota fixture control file")
	}
	return json.Unmarshal(raw, out)
}

// Stall only the fixture helper's read-only comparison request, before any
// store is opened. The real Swift runner owns the process timeout.
func quotaNativeHoldComparison(ctx context.Context, home, requestID string) error {
	var request struct {
		Version int    `json:"version"`
		Step    int    `json:"step"`
		Action  string `json:"action"`
	}
	path := filepath.Join(home, "host-request.json")
	err := readQuotaNativeJSON(path, &request)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if request.Version != 1 || request.Step < 0 || request.Action != "comparison-timeout" {
		return nil
	}
	marker, err := json.Marshal(map[string]any{
		"comparison_helper_blocked": requestID, "step": request.Step, "pid": os.Getpid(),
	})
	if err != nil {
		return err
	}
	event := fmt.Sprintf("events/source-comparison-%d-%d.json", request.Step, os.Getpid())
	if err := quotaNativeReplace(filepath.Dir(home), event, marker); err != nil {
		return err
	}
	timer := time.NewTimer(45 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return errors.New("synthetic comparison reply withheld")
	}
}

func addQuotaNativeCommand(root *cobra.Command, opts *commandOptions) {
	original := root.PersistentPreRunE
	root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		home, err := quotaNativeHome()
		if err != nil {
			return err
		}
		state := filepath.Join(home, ".agentdeck-dev")
		if opts.stateDir != "" && opts.stateDir != state {
			return errors.New("quota fixture refuses a different state root")
		}
		opts.stateDir = state
		if cmd.CommandPath() == "agentdeck desktop quota-snapshot" {
			requestID, err := cmd.Flags().GetString("request-id")
			if err != nil {
				return err
			}
			if err := quotaNativeHoldComparison(cmd.Context(), home, requestID); err != nil {
				return err
			}
		}
		return original(cmd, args)
	}
	root.AddCommand(&cobra.Command{
		Use: "seed-quota-fixture <case> <index>", Hidden: true, Args: exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := quotaNativeHome()
			if err != nil {
				return err
			}
			step, err := loadQuotaNativeStep(args[0], args[1])
			if err != nil {
				return err
			}
			return writeQuotaNativeStep(cmd.Context(), home, step, opts.stdout)
		},
	})
}

type quotaNativeStep struct {
	name, action string
	at, anchor   time.Time
	scenario     string
}

func loadQuotaNativeStep(scenario, index string) (quotaNativeStep, error) {
	var source struct {
		Version int                            `json:"version"`
		Anchor  time.Time                      `json:"anchor"`
		Cases   map[string][][]json.RawMessage `json:"cases"`
	}
	if err := json.Unmarshal(quotaNativeTimeline, &source); err != nil {
		return quotaNativeStep{}, err
	}
	var i int
	if _, err := fmt.Sscan(index, &i); err != nil || fmt.Sprint(i) != index || i < 0 || i >= len(source.Cases[scenario]) || source.Version != 1 {
		return quotaNativeStep{}, errors.New("unknown quota fixture step")
	}
	var step quotaNativeStep
	var seconds int64
	values := source.Cases[scenario][i]
	if len(values) != 3 || json.Unmarshal(values[0], &step.name) != nil ||
		json.Unmarshal(values[1], &seconds) != nil || json.Unmarshal(values[2], &step.action) != nil {
		return quotaNativeStep{}, errors.New("invalid quota fixture timeline")
	}
	step.anchor, step.scenario = source.Anchor, scenario
	step.at = step.anchor.Add(time.Duration(seconds) * time.Second)
	return step, nil
}

func initializeQuotaNative(ctx context.Context, core *store.Store, at time.Time) (quota.Settings, error) {
	settings := quota.DefaultSettings()
	settings.ProbeEnabled = true
	settings.AntigravityStatusLineConsent = true
	settings.ProbeClients = []quota.Client{quota.ClientClaude, quota.ClientCodex, quota.ClientAntigravity}
	for _, client := range []quota.Client{quota.ClientClaude, quota.ClientCodex} {
		if err := core.RecordSelection(ctx, store.Selection{
			Client: string(client), ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: at,
		}); err != nil {
			return settings, err
		}
	}
	return settings, quota.SaveNativeFixtureSettings(ctx, core, settings, at)
}

type quotaNativeCounts struct {
	mu      sync.Mutex
	entries map[string]int
}

func (c *quotaNativeCounts) add(call string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[call]++
}

type quotaNativeAGY struct {
	step   quotaNativeStep
	counts *quotaNativeCounts
}

func (p quotaNativeAGY) Quota(ctx context.Context, at time.Time) (quota.AntigravityQuotaReading, quota.Reason) {
	// This fixture is the current AGY adapter. Its manual route also uses
	// usage; legacy /quota and version discovery are outside this adapter.
	return p.Usage(ctx, at)
}

func (p quotaNativeAGY) Usage(_ context.Context, at time.Time) (quota.AntigravityQuotaReading, quota.Reason) {
	p.counts.add("agy.usage")
	switch p.step.action {
	case "agy-signout":
		return quota.AntigravityQuotaReading{}, quota.ReasonSignedOut
	case "agy-fail":
		return quota.AntigravityQuotaReading{}, quota.ReasonProbeFailed
	}
	buckets := []map[string]any{
		{"id": "3p-5h", "remaining_fraction": 1.0, "reset_time": at.Add(time.Hour)},
		{"id": "3p-weekly", "remaining_fraction": 0.54, "reset_time": at.Add(7 * 24 * time.Hour)},
		{"id": "gemini-5h", "remaining_fraction": 0.20, "reset_time": at.Add(time.Hour)},
		{"id": "gemini-weekly", "remaining_fraction": 0.18, "reset_time": at.Add(7 * 24 * time.Hour)},
	}
	if p.step.action == "agy-partial" {
		buckets = buckets[:1]
		buckets[0]["remaining_fraction"] = 0.43
	}
	raw, err := json.Marshal(map[string]any{"status": "SUCCESS", "num_turns": 0, "command": map[string]any{
		"name": "usage", "data": map[string]any{"groups": []any{map[string]any{"buckets": buckets}}},
	}})
	if err != nil {
		return quota.AntigravityQuotaReading{}, quota.ReasonParseFailed
	}
	reading, ok := quota.DecodeNativeFixtureAntigravityUsage(raw, at)
	if !ok {
		return quota.AntigravityQuotaReading{}, quota.ReasonParseFailed
	}
	return reading, ""
}

func captureQuotaNativeAGY(ctx context.Context, state, home, account string, at time.Time, counts *quotaNativeCounts) error {
	raw, err := json.Marshal(map[string]any{
		"email": "fixture-agy-" + account + "@example.test", "plan_tier": "Google AI Ultra",
		"quota": map[string]any{
			"3p-5h":         map[string]any{"remaining_fraction": 1.0, "reset_time": at.Add(time.Hour)},
			"3p-weekly":     map[string]any{"remaining_fraction": 0.54, "reset_time": at.Add(7 * 24 * time.Hour)},
			"gemini-5h":     map[string]any{"remaining_amount": 8, "reset_time": at.Add(time.Hour)},
			"gemini-weekly": map[string]any{"remaining_fraction": 0.18, "reset_time": at.Add(7 * 24 * time.Hour)},
		},
	})
	if err != nil {
		return err
	}
	// The first frame can rearm the production gate. A second native entry
	// supplies the figures after the gate's own genuine monotonic watermark.
	for i := range 2 {
		counts.add("agy.statusline")
		bounded, cancel := context.WithTimeout(ctx, time.Second)
		_, err := quota.CaptureNativeFixtureAntigravity(bounded, state, home, at.Add(time.Duration(i-1)*time.Millisecond), raw)
		cancel()
		if err != nil {
			return err
		}
	}
	return nil
}

func (p quotaNativeAGY) Credits(context.Context) quota.Reason {
	p.counts.add("agy.credits")
	return quota.ReasonProbeFailed
}

func quotaNativeClaudeFile(home string, step quotaNativeStep, account string, windows bool) error {
	if account == "" {
		return quotaNativeReplace(home, ".claude.json", []byte("{}"))
	}
	data := map[string]any{
		"oauthAccount": map[string]string{"accountUuid": "fixture-" + account,
			"emailAddress": "fixture-claude-" + account + "@example.test", "organizationUuid": "fixture-org"},
	}
	if windows {
		short, weekly := quotaNativeClaudeWindows(step)
		usage := map[string]any{"five_hour": map[string]any{"utilization": short.UsedPercent, "resets_at": short.ResetsAt}}
		if step.action != "claude-partial" {
			usage["seven_day"] = map[string]any{"utilization": weekly.UsedPercent, "resets_at": weekly.ResetsAt}
		}
		data["cachedUsageUtilization"] = map[string]any{"accountUuid": "fixture-" + account,
			"fetchedAtMs": step.at.UnixMilli(), "utilization": usage}
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return quotaNativeReplace(home, ".claude.json", raw)
}

func quotaNativeClaudeWindows(step quotaNativeStep) (quota.Observation, quota.Observation) {
	short := quota.Observation{WindowKey: quota.ClaudeWindowFiveHour, UsedPercent: 57,
		WindowMinutes: 300, ResetsAt: step.at.Add(5 * time.Minute)}
	weekly := quota.Observation{WindowKey: quota.ClaudeWindowSevenDay, UsedPercent: 82,
		WindowMinutes: 10080, ResetsAt: step.at.Add(7 * 24 * time.Hour)}
	switch step.scenario {
	case "i1", "healthy-cadence":
		short.ResetsAt = step.anchor.Add(4 * time.Hour)
		if step.scenario == "i1" && !step.at.Before(short.ResetsAt) {
			short.ResetsAt = short.ResetsAt.Add(5 * time.Hour)
		}
		weekly.ResetsAt = step.anchor.Add(7 * 24 * time.Hour)
		if step.scenario == "healthy-cadence" {
			short.ResetsAt = step.anchor.Add(5 * time.Minute)
			for _, offset := range []time.Duration{15 * time.Minute, 30 * time.Minute} {
				cycle := step.anchor.Add(offset)
				if !step.at.Before(cycle) {
					short.ResetsAt = cycle.Add(5 * time.Hour)
					weekly.ResetsAt = cycle.Add(7 * 24 * time.Hour)
				}
			}
		}
	case "stopped":
		short.UsedPercent, weekly.UsedPercent = 82, 57
		weekly.ResetsAt = step.anchor.Add(2 * time.Hour)
	}
	if step.action == "interrupt-approval" || step.action == "claude-partial" {
		short.UsedPercent = 64
		short.ResetsAt = step.at.Add(5 * time.Hour)
	}
	return short, weekly
}

// Replace only fixture paths. Rename replaces the leaf itself and cannot
// follow that leaf if it was unexpectedly replaced by a link.
func quotaNativeReplace(home, relative string, data []byte) error {
	base := filepath.Join(home, filepath.Dir(relative))
	if physical, err := filepath.EvalSymlinks(base); err != nil || physical != base {
		return errors.New("unsafe quota fixture path parent")
	}
	path := filepath.Join(home, relative)
	old, err := os.Lstat(path)
	if err == nil {
		st, ok := old.Sys().(*syscall.Stat_t)
		if !ok || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) || old.Mode() != 0600 {
			return errors.New("unsafe existing quota fixture file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	file, err := os.CreateTemp(base, ".quota-native-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func writeQuotaNativeStep(ctx context.Context, home string, step quotaNativeStep, out io.Writer) error {
	state := filepath.Join(home, ".agentdeck-dev")
	before, err := quotaNativeSQLite(state)
	if err != nil {
		return err
	}
	core, err := quota.OpenRefreshCore(ctx, state)
	if err != nil {
		return err
	}
	defer core.Close()
	after, err := quotaNativeSQLite(state)
	if err != nil {
		return err
	}
	if before.root != after.root || after.leaves[0].Inode == 0 || quota.VerifyNativeFixtureRefreshCore(core) != nil {
		return errors.New("SQLite fixture core identity changed during open")
	}
	for i, inode := range before.leaves {
		if inode.Inode != 0 && after.leaves[i].Inode != 0 && inode != after.leaves[i] {
			return errors.New("SQLite fixture leaf changed during open")
		}
	}
	settings, err := quota.LoadSettings(ctx, core.Core())
	if before.leaves[0].Inode == 0 {
		settings, err = initializeQuotaNative(ctx, core.Core(), step.at)
	}
	// Recover the fixture settings after the deliberate committed invalid row.
	if step.action == "root-restored" || step.action == "official-route" {
		settings, err = initializeQuotaNative(ctx, core.Core(), step.at)
	}
	if err != nil && !(step.scenario == "section-unavailable" && step.name == "verified-root") {
		return err
	}

	action := step.action
	changeCadenceWithReading := step.scenario == "healthy-cadence" && (action == "interval-15" || action == "interval-30")
	err = nil
	switch action {
	case "all", "claude-a", "claude-partial", "interrupt-approval":
		err = quotaNativeClaudeFile(home, step, "a", true)
	case "claude-b":
		err = quotaNativeClaudeFile(home, step, "b", true)
	case "claude-file-a":
		err = quotaNativeClaudeFile(home, step, "a", false)
	case "claude-file-b":
		err = quotaNativeClaudeFile(home, step, "b", false)
	case "claude-fail", "claude-repeat", "claude-periodic", "claude-reset-clock":
		err = quotaNativeClaudeFile(home, step, "a", false)
	case "claude-signout":
		err = quotaNativeClaudeFile(home, step, "", false)
	case "claude-unreadable":
		err = quotaNativeReplace(home, ".claude.json", []byte("{"))
	case "agy-key-reset":
		synthetic := make([]byte, 32)
		if _, err := rand.Read(synthetic); err != nil {
			return err
		}
		err = quotaNativeReplace(state, "quota-identity-antigravity.key", append([]byte("AGENTDECK-QUOTA-IDENTITY-KEY\n\x01"), synthetic...))
	case "agy-key-missing":
		err = os.Remove(filepath.Join(state, "quota-identity-antigravity.key"))
	case "unknown-route", "third-party", "official-route":
		route := map[string]string{"unknown-route": "{", "third-party": `{"modelProvider":"gemini"}`, "official-route": "{}"}[action]
		err = quotaNativeReplace(home, ".gemini/antigravity-cli/settings.json", []byte(route))
	case "interval-5", "interval-15", "interval-30":
		var minutes int
		_, _ = fmt.Sscan(strings.TrimPrefix(action, "interval-"), &minutes)
		settings.ProbeInterval = time.Duration(minutes) * time.Minute
		err = quota.SaveNativeFixtureSettings(ctx, core.Core(), settings, step.at)
		if err == nil && changeCadenceWithReading {
			err = quotaNativeClaudeFile(home, step, "a", true)
		}
	case "invalid-settings":
		err = core.Core().SetSetting(ctx, "quota.probe", "invalid")
	case "disabled":
		settings.ProbeEnabled = false
		settings.StatusLineConsent = false
		settings.AntigravityStatusLineConsent = false
		err = quota.SaveNativeFixtureSettings(ctx, core.Core(), settings, step.at)
	}
	if err != nil {
		return err
	}

	counts := &quotaNativeCounts{entries: make(map[string]int)}
	service := desktop.Service{Home: home, StateRoot: state, Now: func() time.Time { return step.at }}
	runClaude := strings.HasPrefix(action, "claude-") && action != "claude-file-a" && action != "claude-file-b" && action != "claude-unreadable" || action == "interrupt-approval" || changeCadenceWithReading
	agyAccount := map[string]string{"all": "a", "agy-a": "a", "agy-b": "b"}[action]
	runAGY := strings.HasPrefix(action, "agy-") && action != "agy-key-reset" && action != "agy-key-missing" && agyAccount == ""
	runCodex := strings.HasPrefix(action, "codex-")
	if action == "all" || action == "periodic" {
		runClaude, runCodex = true, true
		runAGY = action == "periodic"
	}
	if runClaude || runAGY || runCodex {
		service.QuotaProbeClaudeIdentity = func(context.Context, string) quota.IdentityObservation {
			counts.add("claude.auth-status")
			if action == "claude-signout" {
				return quota.IdentityObservation{State: quota.IdentitySignedOut}
			}
			return quota.IdentityObservation{Failure: quota.IdentityProbeFailed}
		}
		service.QuotaProbeClaudeProse = func(context.Context, time.Time, time.Duration) (quota.ClaudeProseResult, error) {
			counts.add("claude.usage")
			if action == "claude-fail" {
				return quota.ClaudeProseResult{}, errors.New("synthetic Claude query failed")
			}
			short, weekly := quotaNativeClaudeWindows(step)
			return quota.ClaudeProseResult{Windows: []quota.Observation{short, weekly}}, nil
		}
		service.NewAntigravityProbe = func(string) (quota.AntigravityManualProbe, error) {
			return quotaNativeAGY{step: step, counts: counts}, nil
		}
		service.QuotaProbeCodexCycle = func(ctx context.Context, at time.Time, identity, usage bool) quota.CodexCycleResult {
			identity = identity && action != "codex-usage"
			usage = usage && action != "codex-identity" && action != "codex-signout"
			if identity {
				counts.add("codex.identity")
			}
			if usage {
				counts.add("codex.usage")
			}
			return quota.ProbeCodexCycle(ctx, at, identity, usage)
		}
		probeSettings := settings
		probeSettings.ProbeClients = nil
		for _, item := range []struct {
			run bool
			id  quota.Client
		}{{runClaude, quota.ClientClaude}, {runAGY, quota.ClientAntigravity}, {runCodex, quota.ClientCodex}} {
			if item.run {
				probeSettings.ProbeClients = append(probeSettings.ProbeClients, item.id)
			}
		}
		probeCtx, cancel := context.WithTimeout(ctx, quota.RefreshTimeout)
		defer cancel()
		lock, err := store.AcquireQuotaRefreshLock(probeCtx, state, 0)
		if err != nil {
			return err
		}
		trigger := quota.TriggerManual
		if action == "periodic" || action == "claude-periodic" || action == "agy-usage" {
			trigger = quota.TriggerBackground
		} else if action == "claude-reset-clock" || changeCadenceWithReading {
			trigger = quota.TriggerLocalOnly
		}
		_, _, _, err = service.RefreshQuotaCycle(probeCtx, core, lock, home, trigger, probeSettings, time.Hour)
		lock.Release()
		if err != nil {
			return fmt.Errorf("refresh synthetic quota: %w", err)
		}
	}
	if agyAccount != "" {
		// Initialize the production capture watermark, without first writing
		// an anonymous observation at the same wall time as the account frame.
		lock, err := store.AcquireQuotaRefreshLock(ctx, state, 0)
		if err != nil {
			return err
		}
		err = quota.PrepareAntigravityDelivery(ctx, core.Core(), lock, state)
		lock.Release()
		if err != nil {
			return fmt.Errorf("prepare the Antigravity StatusLine gate: %w", err)
		}
		if err := captureQuotaNativeAGY(ctx, state, home, agyAccount, step.at, counts); err != nil {
			return fmt.Errorf("capture the Antigravity StatusLine: %w", err)
		}
	}
	root, err := quota.OpenReadRoot(state)
	if err != nil {
		return err
	}
	defer root.Close()
	reader, err := store.OpenReadOnly(ctx, state)
	if err != nil {
		return err
	}
	defer reader.Close()
	view, err := service.DesktopSubscription(ctx, root, reader, "quota-native-fixture")
	// Preserve the unavailable projection from the two deliberate reads.
	badSettings := step.scenario == "section-unavailable" && (step.name == "invalid-settings" || step.name == "verified-root")
	if err != nil && !errors.Is(err, desktop.ErrSubscriptionUnread) &&
		!(badSettings && view.Presentation != nil && view.Presentation.Root != nil && !view.Presentation.Available) {
		return err
	}
	return json.NewEncoder(out).Encode(struct {
		Action string                       `json:"action"`
		Now    time.Time                    `json:"fixture_time"`
		Calls  map[string]int               `json:"simulated_calls"`
		Frame  desktop.SubscriptionSnapshot `json:"production_projection"`
	}{action, step.at, counts.entries, view})
}
