package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usagehook"
)

func withTestHome(t *testing.T, home string) {
	t.Helper()
	old := userHomeDir
	userHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { userHomeDir = old })
}

type firstCaptureRead struct {
	before func()
	io.Reader
}

func (r *firstCaptureRead) Read(b []byte) (int, error) {
	if r.before != nil {
		r.before()
		r.before = nil
	}
	return r.Reader.Read(b)
}

type captureWriteFunc func([]byte) (int, error)

func (write captureWriteFunc) Write(p []byte) (int, error) {
	return write(p)
}

// The capture fixtures run serially because they replace process-wide CLI
// dependencies. Give each clock bubble its own lifecycle for the process-wide
// SQL pools: drain earlier tests' pools at entry, open and prewarm inside, and
// close the pools after the fixture's handles close and before the bubble exits.
func withQuotaCaptureClock(t *testing.T, capture func(*testing.T)) {
	t.Helper()
	if err := store.CloseReadPools(); err != nil {
		t.Fatalf("close previous read pools: %v", err)
	}
	synctest.Test(t, func(t *testing.T) {
		defer func() {
			if err := store.CloseReadPools(); err != nil {
				t.Errorf("close capture read pools: %v", err)
			}
		}()
		capture(t)
	})
}

func TestQuotaCaptureCLIEntryBeforeStdinAndPublication(t *testing.T) {
	home, state := t.TempDir(), t.TempDir()
	withTestHome(t, home)
	if quota.BeginStatusLineCapture().BootStamp() == nil {
		t.Skip("boot/monotonic source unavailable")
	}
	settingsPath := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settingsPath, []byte(`{"statusLine":{"type":"command","command":"cat"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := usagehook.New(usagehook.Environment{Home: home, StateDir: state}).SetupStatusLine(); err != nil {
		t.Fatal(err)
	}
	const raw = " \n" + `{"rate_limits":{"five_hour":{"used_percentage":20},"seven_day":{"used_percentage":30}}}` + "\t\n"
	invoke := func(t *testing.T, before func()) {
		t.Helper()
		var output bytes.Buffer
		if err := run([]string{"--state-dir", state, "quota", "capture"}, &firstCaptureRead{before, strings.NewReader(raw)}, &output); err != nil || output.String() != raw {
			t.Fatalf("capture returned %v and output %q, want %q", err, output.String(), raw)
		}
	}
	count := func(t *testing.T, core *store.Store, want int) {
		t.Helper()
		var rows int
		if err := core.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM quota_windows_v2").Scan(&rows); err != nil || rows != want {
			t.Fatalf("captured %d windows, want %d (query error: %v)", rows, want, err)
		}
	}
	settings := quota.DefaultSettings()
	settings.ProbeEnabled, settings.StatusLineConsent = true, true
	withQuotaCaptureClock(t, func(t *testing.T) {
		ctx := t.Context()
		core, err := store.Open(ctx, state)
		if err != nil {
			t.Fatal(err)
		}
		defer core.Close()
		if err := quota.SaveSettings(ctx, core, settings); err != nil {
			t.Fatal(err)
		}
		// Publish twice while stdin is pending and finish with an open gate.
		// The syscall-backed boot stamp still orders those events in the bubble.
		invoke(t, func() {
			for gen := 1; gen <= 2; gen++ {
				_, err := core.DB.ExecContext(ctx, `INSERT INTO quota_envelopes_v2(client,context_generation,confirmed_generation,capture_gate) VALUES('claude',?,-1,'blocked')
					ON CONFLICT(client) DO UPDATE SET context_generation=excluded.context_generation,confirmed_generation=-1,capture_gate='blocked'`, gen)
				if err != nil {
					t.Fatal(err)
				}
				stamp := quota.BeginStatusLineCapture().BootStamp()
				if stamp == nil {
					t.Fatal("boot/monotonic source stopped after fixture setup")
				}
				if _, err := core.DB.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET confirmed_generation=?,capture_gate='open',capture_open_boot=?,capture_open_mono=? WHERE client='claude'`, gen, stamp.Boot, stamp.Mono); err != nil {
					t.Fatal(err)
				}
			}
		})
		count(t, core, 0)
		startedAt := time.Now()
		var stdinAt time.Time
		invoke(t, func() {
			// Distinguish entry wall time from time after io.ReadAll even though
			// the fake clock doesn't advance while the CLI does ordinary work.
			time.Sleep(time.Second)
			stdinAt = time.Now()
		})
		count(t, core, 2)
		windows, err := quota.NewStore(core.DB).Windows(ctx, quota.ClientClaude)
		if err != nil {
			t.Fatal(err)
		}
		for _, window := range windows {
			if window.ObservedAt.Before(startedAt) || !window.ObservedAt.Before(stdinAt) {
				t.Fatalf("%s observed at %s, want within [%s, %s) before stdin was delivered", window.WindowKey, window.ObservedAt, startedAt, stdinAt)
			}
		}
		if _, err := core.DB.ExecContext(ctx, `DELETE FROM quota_windows_v2`); err != nil {
			t.Fatal(err)
		}
		withoutConsent := settings
		withoutConsent.StatusLineConsent = false
		if err := quota.SaveSettings(ctx, core, withoutConsent); err != nil {
			t.Fatal(err)
		}
		invoke(t, nil)
		count(t, core, 0)
	})

	// Exercise the real elapsed-time bound with a SQLite writer and capture
	// enabled. The clock-scoped store and pools have already been closed.
	ctx := t.Context()
	core, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	if err := quota.SaveSettings(ctx, core, settings); err != nil {
		t.Fatal(err)
	}
	conn, err := core.DB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	invoke(t, nil)
	elapsed := time.Since(start)
	if _, err := conn.ExecContext(ctx, "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if elapsed > time.Second {
		t.Fatalf("CLI capture blocked on writer for %s", elapsed)
	}
	count(t, core, 0)
}

func TestRunQuotaCaptureChainsAndPersists(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	stateDir := t.TempDir()

	manager := usagehook.New(usagehook.Environment{Home: home, StateDir: stateDir})
	if _, err := manager.SetupStatusLine(); err != nil {
		t.Fatalf("SetupStatusLine: %v", err)
	}
	// Simulate a real prior tool already having been registered before
	// AgentDeck, by overwriting the recorded prior value: SetupStatusLine
	// ran against an empty settings.json, so its own prior is "nothing was
	// there". Rerun registration against a settings.json that already had
	// a command, so the sidecar prior record captures it.
	settingsPath := filepath.Join(home, ".claude", "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"statusLine":{"type":"command","command":"printf prior-output"}}`), 0o600); err != nil {
		t.Fatalf("seed settings.json: %v", err)
	}
	if _, err := manager.SetupStatusLine(); err != nil {
		t.Fatalf("SetupStatusLine (with prior): %v", err)
	}

	payload := `{"rate_limits":{"five_hour":{"used_percentage":22.4,"resets_at":1757516400},"seven_day":{"used_percentage":3,"resets_at":1758121200}}}`
	var stdout bytes.Buffer
	opts := &commandOptions{
		stateDir: stateDir,
		format:   "text",
		stdin:    strings.NewReader(payload),
		stderr:   &bytes.Buffer{},
	}

	withQuotaCaptureClock(t, func(t *testing.T) {
		ctx := t.Context()
		warmup, _, err := opts.openStore(ctx)
		if err != nil {
			t.Fatalf("openStore (warmup): %v", err)
		}
		defer warmup.Close()
		// Codex PR #5 eleventh review, P1: capture now persists only when
		// both switches authorize it.
		settings := quota.DefaultSettings()
		settings.ProbeEnabled, settings.StatusLineConsent = true, true
		if err := quota.SaveSettings(ctx, warmup, settings); err != nil {
			t.Fatalf("SaveSettings (warmup): %v", err)
		}
		if err := warmup.Close(); err != nil {
			t.Fatalf("close warmup store: %v", err)
		}

		// Let the prior command's output release the lock. Opening the store
		// before chaining would time out on this lock and leave no windows.
		lock, err := store.AcquireLock(ctx, stateDir, 0)
		if err != nil {
			t.Fatalf("AcquireLock: %v", err)
		}
		releaseLock := sync.OnceValue(lock.Release)
		defer func() {
			if err := releaseLock(); err != nil {
				t.Errorf("release state lock: %v", err)
			}
		}()
		opts.stdout = captureWriteFunc(func(p []byte) (int, error) {
			n, err := stdout.Write(p)
			return n, errors.Join(err, releaseLock())
		})

		if err := runQuotaCapture(ctx, opts); err != nil {
			t.Fatalf("runQuotaCapture: %v", err)
		}
		if stdout.String() != "prior-output" {
			t.Fatalf("stdout = %q, want the prior command's output passed through unchanged", stdout.String())
		}

		database, _, err := opts.openStore(ctx)
		if err != nil {
			t.Fatalf("openStore: %v", err)
		}
		defer database.Close()
		windows, err := quota.NewStore(database.DB).Windows(ctx, quota.ClientClaude)
		if err != nil {
			t.Fatalf("Windows: %v", err)
		}
		if len(windows) != 2 {
			t.Fatalf("windows = %+v, want both five_hour and seven_day captured", windows)
		}
	})
}

// Codex PR #5 eleventh review, P1: AgentDeck's capture command can remain
// registered in ~/.claude/settings.json after its state directory is
// deleted, reset, or replaced, or after the user has turned reading or
// status-line consent back off. Persisting on every invocation regardless
// bypasses the feature's default-off and explicit-consent boundary. Capture
// must still chain the prior command (the unrelated part of its contract)
// but must not persist when either switch is off.
func TestRunQuotaCaptureChainsButDoesNotPersistWhenSwitchesAreOff(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	stateDir := t.TempDir()

	manager := usagehook.New(usagehook.Environment{Home: home, StateDir: stateDir})
	if _, err := manager.SetupStatusLine(); err != nil {
		t.Fatalf("SetupStatusLine: %v", err)
	}
	settingsPath := filepath.Join(home, ".claude", "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"statusLine":{"type":"command","command":"printf prior-output"}}`), 0o600); err != nil {
		t.Fatalf("seed settings.json: %v", err)
	}
	if _, err := manager.SetupStatusLine(); err != nil {
		t.Fatalf("SetupStatusLine (with prior): %v", err)
	}

	payload := `{"rate_limits":{"five_hour":{"used_percentage":22.4,"resets_at":1757516400}}}`
	var stdout bytes.Buffer
	opts := &commandOptions{
		stateDir: stateDir, format: "text",
		stdin: strings.NewReader(payload), stdout: &stdout, stderr: &bytes.Buffer{},
	}
	// Pre-migrate once (CLA-R1-F3, matching the sibling test above) but seed
	// no settings: a fresh/deleted state dir defaults every switch off
	// (requirements.md clause 1).
	if warmup, _, err := opts.openStore(context.Background()); err != nil {
		t.Fatalf("openStore (warmup): %v", err)
	} else if err := warmup.Close(); err != nil {
		t.Fatalf("close warmup store: %v", err)
	}
	readLocal := func(string, string) quota.StatusLineAccountEvidence {
		t.Fatal("capture read local account with switches off")
		return quota.StatusLineAccountEvidence{}
	}
	if err := runQuotaCaptureWithReader(context.Background(), opts, readLocal); err != nil {
		t.Fatalf("runQuotaCapture: %v", err)
	}
	if stdout.String() != "prior-output" {
		t.Fatalf("stdout = %q, want the prior command's output still passed through even though capture itself is not authorized", stdout.String())
	}

	database, _, err := opts.openStore(context.Background())
	if err != nil {
		t.Fatalf("openStore: %v", err)
	}
	defer database.Close()
	windows, err := quota.NewStore(database.DB).Windows(context.Background(), quota.ClientClaude)
	if err != nil {
		t.Fatalf("Windows: %v", err)
	}
	if len(windows) != 0 {
		t.Fatalf("windows = %+v, want none: neither switch authorized capture", windows)
	}
	settings := quota.DefaultSettings()
	settings.ProbeEnabled = true
	if err := quota.SaveSettings(context.Background(), database, settings); err != nil {
		t.Fatal(err)
	}
	opts.stdin = strings.NewReader(payload)
	if err := runQuotaCaptureWithReader(context.Background(), opts, readLocal); err != nil {
		t.Fatal(err)
	}
	if windows, err := quota.NewStore(database.DB).Windows(context.Background(), quota.ClientClaude); err != nil || len(windows) != 0 {
		t.Fatalf("capture with reading on and consent off: %+v, %v", windows, err)
	}
}

func TestQuotaCaptureLocalAccountEvidence(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if err := os.Unsetenv("CLAUDE_CONFIG_DIR"); err != nil {
		t.Fatal(err)
	}
	home, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
	withTestHome(t, home)
	withQuotaCaptureClock(t, func(t *testing.T) {
		ctx := t.Context()
		fixture, err := store.Open(ctx, state)
		if err != nil {
			t.Fatal(err)
		}
		defer fixture.Close()
		settings := quota.DefaultSettings()
		settings.ProbeEnabled, settings.StatusLineConsent = true, true
		settings.ProbeClients = []quota.Client{quota.ClientClaude}
		if err := quota.SaveSettings(ctx, fixture, settings); err != nil {
			t.Fatal(err)
		}
		if err := fixture.RecordSelection(ctx, store.Selection{
			Client: "claude", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: time.Now(),
		}); err != nil {
			t.Fatal(err)
		}
		writeAccount := func(org string) {
			t.Helper()
			input := fmt.Appendf(nil, `{"oauthAccount":{"emailAddress":"capture@example.test","organizationUuid":%q},
			"cachedUsageUtilization":{"utilization":{"five_hour":"not parsed by capture"}}}`, org)
			if err := os.WriteFile(filepath.Join(home, ".claude.json"), input, 0600); err != nil {
				t.Fatal(err)
			}
		}
		capture := func(used int) quota.Window {
			t.Helper()
			// Give every observation a strictly later wall time than the
			// previous one, including the attempt from a different account.
			time.Sleep(time.Second)
			raw := fmt.Sprintf(`{"rate_limits":{"five_hour":{"used_percentage":%d}}}`, used)
			opts := &commandOptions{stateDir: state, format: "text", stdin: strings.NewReader(raw), stdout: io.Discard}
			if err := runQuotaCapture(ctx, opts); err != nil {
				t.Fatal(err)
			}
			core, err := store.OpenReadOnly(ctx, state)
			if err != nil {
				t.Fatal(err)
			}
			defer core.Close()
			windows, err := quota.NewStore(core.DB).Windows(ctx, quota.ClientClaude)
			if err != nil || len(windows) != 1 {
				t.Fatalf("captured windows: %+v, %v", windows, err)
			}
			return windows[0]
		}

		writeAccount("capture-fixture-org")
		unproved := capture(20)
		if unproved.AccountEvidence != 0 || unproved.UsedPercent != 20 {
			t.Fatalf("missing key should keep an unproved reading: %+v", unproved)
		}
		key := filepath.Join(state, "quota-identity.key")
		if _, err := os.Stat(key); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("capture created the identity key", err)
		}
		previous := quotaRefreshService
		defer func() { quotaRefreshService = previous }()
		quotaRefreshService = func(_, _ string) desktop.Service {
			return desktop.Service{
				QuotaProbeClaudeIdentity: func(context.Context, string) quota.IdentityObservation {
					t.Fatal("valid local identity unexpectedly fell back")
					return quota.IdentityObservation{}
				},
				QuotaProbeClaudeProse: func(context.Context, time.Time, time.Duration) (quota.ClaudeProseResult, error) {
					return quota.ClaudeProseResult{}, &quota.ClaudeFailureError{Kind: quota.ClaudeFailureParse}
				},
			}
		}
		if _, stderr, exit := runRouteCommand(t, "--state-dir", state, "--format", "json", "desktop", "quota-refresh", "--manual"); exit != 0 {
			t.Fatalf("fixture refresh exit=%d: %s", exit, stderr)
		}
		proved := capture(40)
		if proved.AccountEvidence != 1 || proved.UsedPercent != 40 {
			t.Fatalf("matching local account did not prove the captured window: %+v", proved)
		}
		if !proved.ObservedAt.After(unproved.ObservedAt) {
			t.Fatalf("proved observation at %s must follow unproved observation at %s", proved.ObservedAt, unproved.ObservedAt)
		}
		writeAccount("different-capture-fixture-org")
		if w := capture(60); w != proved {
			t.Fatalf("capture from another account changed the stored window: %+v", w)
		}
	})
}

func TestRunQuotaCaptureNeverErrorsOnMalformedStdin(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)

	var stdout bytes.Buffer
	opts := &commandOptions{
		stateDir: t.TempDir(),
		format:   "text",
		stdin:    strings.NewReader("not json at all"),
		stdout:   &stdout,
		stderr:   &bytes.Buffer{},
	}

	if err := runQuotaCapture(context.Background(), opts); err != nil {
		t.Fatalf("runQuotaCapture must be fail-open, got: %v", err)
	}
}

func TestRunQuotaCaptureNoPriorCommandProducesNoOutput(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	// AgentDeck was never registered: PriorStatusLineCommand has nothing to
	// find, so no subprocess runs and stdout stays empty.

	var stdout bytes.Buffer
	opts := &commandOptions{
		stateDir: t.TempDir(),
		format:   "text",
		stdin:    strings.NewReader(`{"rate_limits":{"five_hour":{"used_percentage":1,"resets_at":1}}}`),
		stdout:   &stdout,
		stderr:   &bytes.Buffer{},
	}

	if err := runQuotaCapture(context.Background(), opts); err != nil {
		t.Fatalf("runQuotaCapture: %v", err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty with no prior command registered", stdout.String())
	}
}

func TestRunQuotaCaptureDoesNotDelayPriorCommandWhenStateLockIsHeld(t *testing.T) {
	// CLA-R1-F3 regression: opening the core store (behind a lock another
	// process may be holding, plus a possible first-run migration) must
	// never sit in front of the chain. The prior command's output must
	// appear promptly regardless.
	home := t.TempDir()
	withTestHome(t, home)
	stateDir := t.TempDir()

	manager := usagehook.New(usagehook.Environment{Home: home, StateDir: stateDir})
	settingsPath := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(settingsPath, []byte(`{"statusLine":{"type":"command","command":"printf prior-output"}}`), 0o600); err != nil {
		t.Fatalf("seed settings.json: %v", err)
	}
	if _, err := manager.SetupStatusLine(); err != nil {
		t.Fatalf("SetupStatusLine: %v", err)
	}

	lock, err := store.AcquireLock(context.Background(), stateDir, 0)
	if err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}
	defer lock.Release()

	var stdout bytes.Buffer
	opts := &commandOptions{
		stateDir: stateDir,
		format:   "text",
		stdin:    strings.NewReader(`{"rate_limits":{"five_hour":{"used_percentage":1,"resets_at":1}}}`),
		stdout:   &stdout,
		stderr:   &bytes.Buffer{},
	}

	started := time.Now()
	if err := runQuotaCapture(context.Background(), opts); err != nil {
		t.Fatalf("runQuotaCapture: %v", err)
	}
	elapsed := time.Since(started)

	if stdout.String() != "prior-output" {
		t.Fatalf("stdout = %q, want the prior command's output despite the state lock being held", stdout.String())
	}
	if elapsed > time.Second {
		t.Fatalf("runQuotaCapture took %v with the state lock held, want well under the old 5s default lock wait", elapsed)
	}
}

func TestRunQuotaCapturePassesFullOriginalStdinToPriorRegardlessOfSize(t *testing.T) {
	// CLA-R1-F5 regression: the prior command must receive the complete,
	// untruncated original stdin even when it exceeds
	// quota.MaxStatusLinePayloadBytes — that limit bounds only what capture
	// itself parses.
	home := t.TempDir()
	withTestHome(t, home)
	stateDir := t.TempDir()

	manager := usagehook.New(usagehook.Environment{Home: home, StateDir: stateDir})
	settingsPath := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(settingsPath, []byte(`{"statusLine":{"type":"command","command":"wc -c"}}`), 0o600); err != nil {
		t.Fatalf("seed settings.json: %v", err)
	}
	if _, err := manager.SetupStatusLine(); err != nil {
		t.Fatalf("SetupStatusLine: %v", err)
	}

	oversized := strings.Repeat("x", int(quota.MaxStatusLinePayloadBytes)+7000)
	var stdout bytes.Buffer
	opts := &commandOptions{
		stateDir: stateDir,
		format:   "text",
		stdin:    strings.NewReader(oversized),
		stdout:   &stdout,
		stderr:   &bytes.Buffer{},
	}

	if err := runQuotaCapture(context.Background(), opts); err != nil {
		t.Fatalf("runQuotaCapture: %v", err)
	}

	got := strings.TrimSpace(stdout.String())
	want := strconv.Itoa(len(oversized))
	if got != want {
		t.Fatalf("prior command (wc -c) saw %s bytes, want %s (the full original stdin, not truncated or zeroed)", got, want)
	}
}

func TestRunQuotaCaptureSkipsPersistenceOnceStdinExceedsSizeLimitButStillChainsFullPayload(t *testing.T) {
	// CLA-R2-F1 regression: once stdin exceeds quota.MaxStatusLinePayloadBytes,
	// runQuotaCapture must skip RecordStatusLinePayload entirely — no store
	// opened, no rows written — even for a payload that would otherwise parse
	// cleanly, while ChainStatusLine still receives and forwards the exact,
	// complete, oversized stdin unchanged.
	home := t.TempDir()
	withTestHome(t, home)
	stateDir := t.TempDir()

	manager := usagehook.New(usagehook.Environment{Home: home, StateDir: stateDir})
	settingsPath := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(settingsPath, []byte(`{"statusLine":{"type":"command","command":"wc -c"}}`), 0o600); err != nil {
		t.Fatalf("seed settings.json: %v", err)
	}
	if _, err := manager.SetupStatusLine(); err != nil {
		t.Fatalf("SetupStatusLine: %v", err)
	}

	// Leading whitespace is insignificant JSON: this payload still decodes
	// cleanly, isolating the size limit as the reason capture is skipped
	// rather than a parse failure.
	padding := strings.Repeat(" ", int(quota.MaxStatusLinePayloadBytes)+7000)
	payload := padding + `{"rate_limits":{"five_hour":{"used_percentage":22.4,"resets_at":1757516400}}}`
	var stdout bytes.Buffer
	opts := &commandOptions{
		stateDir: stateDir,
		format:   "text",
		stdin:    strings.NewReader(payload),
		stdout:   &stdout,
		stderr:   &bytes.Buffer{},
	}

	if err := runQuotaCapture(context.Background(), opts); err != nil {
		t.Fatalf("runQuotaCapture: %v", err)
	}

	got := strings.TrimSpace(stdout.String())
	want := strconv.Itoa(len(payload))
	if got != want {
		t.Fatalf("prior command (wc -c) saw %s bytes, want %s (the full oversized stdin, unaffected by the size limit)", got, want)
	}

	database, _, err := opts.openStore(context.Background())
	if err != nil {
		t.Fatalf("openStore: %v", err)
	}
	defer database.Close()
	quotaStore := quota.NewStore(database.DB)
	windows, err := quotaStore.Windows(context.Background(), quota.ClientClaude)
	if err != nil {
		t.Fatalf("Windows: %v", err)
	}
	if len(windows) != 0 {
		t.Fatalf("windows = %+v, want none: a payload over quota.MaxStatusLinePayloadBytes must skip capture entirely, even though this one parses cleanly", windows)
	}
}
