package quota

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

// TestClaudeQuotaActualCallCounts uses the cache reader and executable paths of
// a desktop refresh. Expected sequences come from the Claude R2 F5 count table.
func TestClaudeQuotaActualCallCounts(t *testing.T) {
	t.Run("comparable", func(t *testing.T) {
		f := newClaudeCommandCountFixture(t)
		f.fixture(f.now, f.now.Add(time.Hour))
		f.check("fresh", TriggerBackground, "", []int{1, 0, 0, 0})
		f.now = f.now.Add(f.scheduler.Interval)
		f.check("exact-cache-age", TriggerBackground, "", []int{1, 0, 0, 0})
		f.now = f.now.Add(time.Second)
		f.check("expired", TriggerBackground, "", []int{1, 1, 0, 1})
		f.check("attempt-throttle", TriggerBackground, "", []int{1, 0, 0, 0})
		f.check("manual", TriggerManual, "", []int{1, 1, 0, 1})
		f.check("legacy", TriggerLegacyManual, "", []int{1, 1, 0, 1})
		f.check("local-only", TriggerLocalOnly, "", []int{1, 0, 0, 0})
		f.project()
		f.assertCounts("read-only", []int{1, 0, 0, 0})
		f.check("disabled", TriggerManual, ReasonProbeDisabled, []int{0, 0, 0, 0})
		f.check("disabled-local-only", TriggerLocalOnly, ReasonProbeDisabled, []int{0, 0, 0, 0})
		f.check("unofficial", TriggerManual, ReasonNotOfficial, []int{0, 0, 0, 0})
	})

	t.Run("incomparable", func(t *testing.T) {
		f := newClaudeCommandCountFixture(t)
		writeClaudeConfig(t, f.home, []byte("{}"))
		f.check("initial-both-due", TriggerBackground, "", []int{1, 1, 1, 1})
		f.now = f.now.Add(f.scheduler.Interval - time.Second)
		f.check("neither-due", TriggerBackground, "", []int{1, 0, 0, 0})
		// Make the persisted sides differ by one interval, independently.
		if _, err := f.root.core.DB.Exec("UPDATE quota_identities SET attempted_at=? WHERE client='claude'", timeValue(f.now.Add(-f.scheduler.Interval))); err != nil {
			t.Fatal("cannot age identity attempt")
		}
		f.check("auth-only", TriggerBackground, "", []int{1, 0, 1, 0})
		f.now = f.now.Add(time.Second)
		f.check("usage-only", TriggerBackground, "", []int{1, 1, 0, 1})
		f.now = f.now.Add(f.scheduler.Interval)
		f.check("both-due-again", TriggerBackground, "", []int{1, 1, 1, 1})
		f.check("manual", TriggerManual, "", []int{1, 1, 1, 1})
		if _, err := f.root.core.DB.Exec("UPDATE quota_identities SET backoff_until=? WHERE client='claude'", timeValue(f.now.Add(time.Hour))); err != nil {
			t.Fatal("cannot seed auth backoff")
		}
		f.check("legacy-while-auth-backed-off", TriggerLegacyManual, "", []int{1, 1, 0, 1})
		f.check("local-only", TriggerLocalOnly, "", []int{1, 0, 0, 0})
	})

	t.Run("usage-failure-and-backoff", func(t *testing.T) {
		f := newClaudeCommandCountFixture(t)
		f.fixture(f.now.Add(-time.Hour), f.now.Add(time.Hour))
		if err := os.WriteFile(filepath.Join(f.home, "fail-usage"), nil, 0600); err != nil {
			t.Fatal("cannot configure usage exit")
		}
		f.check("failed-usage-still-rereads", TriggerBackground, "", []int{1, 1, 0, 1})
		f.now = f.now.Add(f.scheduler.Interval)
		f.check("second-consecutive-failure", TriggerBackground, "", []int{1, 1, 0, 1})
		secondFailure := f.now
		backoffEnd := secondFailure.Add(2 * f.scheduler.Interval)
		state := readLocalEnvelopeState(t, f.root.store)
		if state.usageAt != timeValue(secondFailure) || state.backoff != timeValue(backoffEnd) {
			t.Fatal("the second failure did not double the quota backoff")
		}
		f.now = secondFailure.Add(f.scheduler.Interval + time.Second)
		f.check("background-backoff-after-attempt-interval", TriggerBackground, "", []int{1, 0, 0, 0})
		f.check("manual-bypasses-usage-backoff", TriggerManual, "", []int{1, 1, 0, 1})
		if err := os.Remove(filepath.Join(f.home, "fail-usage")); err != nil {
			t.Fatal("cannot restore successful usage fixture")
		}
		// The manual attempt above also spends an attempt interval.
		f.now = f.now.Add(f.scheduler.Interval)
		f.check("background-after-backoff-and-attempt-interval", TriggerBackground, "", []int{1, 1, 0, 1})
		if state := readLocalEnvelopeState(t, f.root.store); state.failure != "" || state.backoff != "" {
			t.Fatal("successful recovery did not clear quota backoff")
		}
	})

	t.Run("unchanged-idle-interval", func(t *testing.T) {
		f := newClaudeCommandCountFixture(t)
		reset := f.now.Add(time.Hour)
		f.fixture(f.now, reset)
		f.check("seed-fresh-cache", TriggerBackground, "", []int{1, 0, 0, 0})
		for range 2 {
			f.now = f.now.Add(time.Minute)
			f.stageCache(f.now, reset)
			f.check("unchanged-usage", TriggerManual, "", []int{1, 1, 0, 1})
		}
		cadence := readLocalEnvelopeState(t, f.root.store)
		if cadence.interval != int(2*f.scheduler.Interval/time.Second) {
			t.Fatal("two unchanged usage reads did not double the interval")
		}
		f.now = f.now.Add(f.scheduler.Interval + time.Second)
		f.check("past-base-before-doubled", TriggerBackground, "", []int{1, 0, 0, 0})
		f.now = f.now.Add(f.scheduler.Interval)
		f.check("past-doubled", TriggerBackground, "", []int{1, 1, 0, 1})
	})

	t.Run("reset-boundaries", func(t *testing.T) {
		f := newClaudeCommandCountFixture(t)
		reset := f.now.Add(time.Minute)
		f.fixture(f.now.Add(-time.Minute), reset)
		f.stageCache(f.now, reset)
		f.check("seed-attempt", TriggerManual, "", []int{1, 1, 0, 1})
		f.now = reset.Add(-time.Second)
		f.check("before-reset", TriggerBackground, "", []int{1, 0, 0, 0})
		f.now = reset.Add(59 * time.Second)
		f.check("less-than-two-minutes-since-attempt", TriggerBackground, "", []int{1, 0, 0, 0})
		f.now = reset.Add(time.Minute)
		f.stageCache(f.now, reset)
		f.check("two-minutes-since-attempt", TriggerBackground, "", []int{1, 1, 0, 1})
		f.now = reset.Add(15*time.Minute + time.Second)
		f.fixture(f.now, reset)
		f.check("past-reset-grace-with-fresh-cache", TriggerBackground, "", []int{1, 0, 0, 0})
	})

	t.Run("same-end-in-flight", func(t *testing.T) {
		f := newClaudeCommandCountFixture(t)
		f.fixture(f.now, f.now.Add(time.Hour))
		query, err := beginQuotaQuery(refreshContext(t), f.root.dir, ClientClaude)
		if err != nil {
			t.Fatal("cannot hold fixture query")
		}
		defer query.release()
		settings := DefaultSettings()
		settings.ProbeEnabled = true
		settings.ProbeClients = []Client{ClientClaude, ClientCodex}
		if err := f.lock.Release(); err != nil {
			t.Fatal("cannot release fixture setup lock")
		}
		codexCalls := 0
		f.scheduler.ProbeCodexCycle = func(context.Context, time.Time, bool, bool) CodexCycleResult {
			codexCalls++
			return CodexCycleResult{}
		}
		for index, tc := range []struct {
			name    string
			trigger Trigger
			want    Reason
		}{
			{"periodic-skip", TriggerBackground, ReasonProbeDisabled},
			{"manual-busy", TriggerManual, RefreshQueryBusy},
		} {
			gates := map[Client]Reason{ClientClaude: "", ClientCodex: ""}
			ctx := refreshContext(t)
			ctx, lock, excluded, err := f.root.AcquireDesktopRefresh(ctx, RefreshLockDeadline(ctx), tc.trigger, settings, gates)
			if lock != nil {
				t.Cleanup(func() { _ = lock.Release() })
			}
			if err != nil || lock == nil || len(excluded) != 1 || excluded[ClientClaude] != tc.want {
				t.Fatalf("%s: wrong query admission", tc.name)
			}
			_, _, outcome, runErr := f.scheduler.RunRefreshWithGuards(ctx, f.root, lock, tc.trigger, gates)
			if releaseErr := lock.Release(); releaseErr != nil {
				t.Fatal("cannot release cycle lock")
			}
			if runErr != nil || outcome.GateReasons[ClientClaude] != tc.want || outcome.GateReasons[ClientCodex] != "" ||
				codexCalls != index+1 {
				t.Fatalf("%s: admitted peer did not run alone", tc.name)
			}
			f.assertCounts(tc.name, []int{0, 0, 0, 0})
		}
	})
}

type claudeCommandCountFixture struct {
	t         *testing.T
	root      *RefreshCore
	lock      *store.Lock
	home      string
	now       time.Time
	scheduler Scheduler
	reads     [2]int
}

func newClaudeCommandCountFixture(t *testing.T) *claudeCommandCountFixture {
	t.Helper()
	_, root, lock := refreshFixture(t)
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin)
	useDefaultClaudeConfigDir(t)
	const script = `#!/bin/sh
case "$*" in
'auth status --json') printf '%s\n' auth >> "$HOME/client-calls"; printf '%s\n' '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"quota@example.test","orgId":"test-org"}';;
'-p /usage') printf '%s\n' usage >> "$HOME/client-calls"
  if [ -f "$HOME/fail-usage" ]; then exit 1; fi
  if [ -f "$HOME/next-claude.json" ]; then /bin/mv "$HOME/next-claude.json" "$HOME/.claude.json" || exit 99; fi
  printf '%s' '` + claudeProseSample + `';;
*) printf '%s\n' unexpected >> "$HOME/client-calls"; exit 98;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0700); err != nil {
		t.Fatal("cannot install isolated Claude executable")
	}
	f := &claudeCommandCountFixture{t: t, root: root, lock: lock, home: home, now: time.Date(2026, 9, 8, 12, 0, 0, 0, time.UTC)}
	f.scheduler = Scheduler{Store: root.store, ClaudeHome: home, Interval: 5 * time.Minute, MaxBackoff: time.Hour, Now: func() time.Time { return f.now }}
	observe := func(path string, force bool) {
		if path == home {
			if force {
				f.reads[1]++
			} else {
				f.reads[0]++
			}
		}
	}
	previous := claudeLocalReadObserver.Swap(&observe)
	t.Cleanup(func() { claudeLocalReadObserver.Store(previous) })
	return f
}

func (f *claudeCommandCountFixture) fixture(fetched, reset time.Time) {
	f.t.Helper()
	claudeScheduleFixture{fetched: fetched, reset: reset, percent: 22}.write(f.t, f.home)
}

func (f *claudeCommandCountFixture) stageCache(fetched, reset time.Time) {
	f.t.Helper()
	staging := f.t.TempDir()
	claudeScheduleFixture{fetched: fetched, reset: reset, percent: 22}.write(f.t, staging)
	if err := os.Rename(filepath.Join(staging, ".claude.json"), filepath.Join(f.home, "next-claude.json")); err != nil {
		f.t.Fatal("cannot stage next Claude cache")
	}
}

func (f *claudeCommandCountFixture) check(label string, trigger Trigger, gate Reason, want []int) {
	f.t.Helper()
	gates := map[Client]Reason{ClientClaude: gate}
	_, _, outcome, err := f.scheduler.RunRefreshWithGuards(refreshContext(f.t), f.root, f.lock, trigger, gates)
	if err != nil || outcome.GateReasons[ClientClaude] != gate {
		f.t.Fatalf("%s: unexpected refresh result", label)
	}
	f.assertCounts(label, want)
}

func (f *claudeCommandCountFixture) project() {
	f.t.Helper()
	ctx := f.t.Context()
	clock := ObservationClock{Wall: f.now}
	_, err := readQuota(f.root.store.db, ctx, func(reader *SnapshotReader) (RetentionProjection, error) {
		out, err := reader.DesktopRetention(ctx, f.root.Root(), ClientClaude, clock, f.scheduler.Interval)
		if err == nil {
			err = reader.ProjectClaudeDisplay(ctx, f.home, f.root.Root(), clock, f.scheduler.Interval, &out)
		}
		return out, err
	})
	if err != nil {
		f.t.Fatal("Claude read-only projection failed")
	}
}

func (f *claudeCommandCountFixture) assertCounts(label string, want []int) {
	f.t.Helper()
	file := filepath.Join(f.home, "client-calls")
	raw, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		f.t.Fatal("cannot read fixture counters")
	}
	got := []int{f.reads[0], f.reads[1], 0, 0}
	for _, call := range strings.Fields(string(raw)) {
		switch call {
		case "auth":
			got[2]++
		case "usage":
			got[3]++
		default:
			f.t.Fatal("unexpected Claude command")
		}
	}
	if !slices.Equal(got, want) {
		f.t.Fatalf("%s: initial/reread/auth/usage = %v, want %v", label, got, want)
	}
	f.t.Logf("%s initial/reread/auth/usage = %v", label, got)
	f.reads = [2]int{}
	if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
		f.t.Fatal("cannot reset fixture counters")
	}
}

// TestAntigravityQuotaActualCallCounts reuses the executable fixture: each
// expected command is matched against what the child actually received.
func TestAntigravityQuotaActualCallCounts(t *testing.T) {
	t.Run("shipped-modern", func(t *testing.T) {
		f := newAntigravityCommandFixture(t)
		f.profiles = registeredAntigravityProfiles
		f.write("version.txt", "1.5.26\n")
		f.copy("usage-1.5.26.json", "usage.json")
		f.cycle(TriggerLocalOnly, "")
		f.cycle(TriggerLegacyManual, "")
		f.cycle(TriggerBackground, "", "--version", "usage --json")
		f.cycle(TriggerBackground, "")
		f.cycle(TriggerManual, "", "usage --json")
		f.write("usage.json", "{}")
		f.cycle(TriggerManual, ReasonParseFailed, "usage --json")
		t.Log("local/legacy/fresh periodic: zero; cold periodic: version/usage; manual/cache/failure: usage")
	})
	t.Run("gated", func(t *testing.T) {
		f := newAntigravityCommandFixture(t)
		f.profiles = registeredAntigravityProfiles
		f.write("version.txt", "1.5.26\n")
		settings, err := LoadSettings(t.Context(), f.root.core)
		if err != nil {
			t.Fatal("cannot read isolated settings")
		}
		settings.ProbeEnabled = false
		if err := SaveSettings(t.Context(), f.root.core, settings); err != nil {
			t.Fatal("cannot disable isolated quota reading")
		}
		f.cycle(TriggerManual, ReasonProbeDisabled)
		settings.ProbeEnabled = true
		settings.ProbeClients = []Client{ClientClaude}
		if err := SaveSettings(t.Context(), f.root.core, settings); err != nil {
			t.Fatal("cannot remove Antigravity selection")
		}
		f.cycle(TriggerManual, ReasonProbeDisabled)
		settings.ProbeClients = []Client{ClientAntigravity}
		if err := SaveSettings(t.Context(), f.root.core, settings); err != nil {
			t.Fatal("cannot restore Antigravity selection")
		}
		f.write(".gemini/antigravity-cli/settings.json", `{"modelProvider":"gemini"}`)
		f.cycle(TriggerManual, ReasonNonSubscription)
		f.write(".gemini/antigravity-cli/settings.json", "{")
		f.cycle(TriggerBackground, ReasonRouteUnknown)
		t.Log("disabled/unselected/non-subscription/route-unknown: zero")
	})

	t.Run("shipped-old", func(t *testing.T) {
		f := newAntigravityCommandFixture(t)
		f.profiles = registeredAntigravityProfiles
		f.write("version.txt", "1.5.21\n")
		f.cycle(TriggerBackground, "", "--version")
		f.cycle(TriggerManual, ReasonProbeFailed)
		t.Log("old cold periodic: version; old manual: zero")
	})
	t.Run("registered-legacy-and-credits", func(t *testing.T) {
		f := newAntigravityCommandFixture(t)
		delete(f.profiles.shapes, "1.5.22")
		f.write("version.txt", "agentdeck-fixture-agy 1.5.21\n")
		f.cycle(TriggerBackground, "")
		f.cycle(TriggerLegacyManual, "")
		f.cycle(TriggerManual, "", "--version", "-p /quota --output-format json", "-p /credits --output-format json")
		f.cycle(TriggerManual, "", "-p /quota --output-format json", "-p /credits --output-format json")
		t.Log("periodic/legacy: zero; cold explicit: version/quota/credits; cached explicit: quota/credits")
	})
}

// A plain holder never consumes the original intent. A same-client query
// marker, by contrast, excludes that client before waiting for the writer.
func TestQuotaActualCallAdmission(t *testing.T) {
	for _, client := range []Client{ClientCodex, ClientClaude, ClientAntigravity} {
		t.Run(string(client), func(t *testing.T) {
			_, root, _ := refreshFixture(t)
			t.Setenv("HOME", t.TempDir())
			t.Setenv("PATH", t.TempDir())
			settings := DefaultSettings()
			settings.ProbeEnabled = true
			settings.ProbeClients = []Client{client}
			gates := map[Client]Reason{client: ""}
			ctx := refreshContext(t)
			query, err := beginQuotaQuery(ctx, root.dir, client)
			if err != nil {
				t.Fatal("cannot hold the fixture query marker")
			}
			defer query.release()
			for _, test := range []struct {
				trigger Trigger
				want    Reason
			}{
				{TriggerBackground, ReasonProbeDisabled},
				{TriggerManual, RefreshQueryBusy},
			} {
				_, lock, excluded, err := root.AcquireDesktopRefresh(ctx, time.Now().Add(time.Second), test.trigger, settings, gates)
				if lock != nil {
					_ = lock.Release()
				}
				if err != nil || lock != nil || excluded[client] != test.want {
					t.Fatalf("active query admission: want %s", test.want)
				}
			}
			query.release()
			started, active, err := root.queryStatus(client)
			if err != nil || active || started != 1 {
				t.Fatal("no blocked action may start or replace the original query")
			}

			// With only the root lock left, the same request waits instead
			// of reporting an in-flight query or receiving a fresh action.
			// A fresh root lets the marker's creation witness preflight.
			_, root, holder := refreshFixture(t)
			type admissionResult struct {
				lock     *store.Lock
				excluded map[Client]Reason
				err      error
			}
			result := make(chan admissionResult, 1)
			go func() {
				_, lock, excluded, err := root.AcquireDesktopRefresh(ctx, RefreshLockDeadline(ctx), TriggerManual, settings, gates)
				result <- admissionResult{lock, excluded, err}
			}()
			marker := filepath.Join(root.Root(), "quota-query-"+string(client)+".lock")
			deadline := time.Now().Add(3 * time.Second)
			for {
				_, err := os.Stat(marker)
				if err == nil {
					break
				}
				if !errors.Is(err, os.ErrNotExist) || time.Now().After(deadline) {
					t.Fatal("root wait did not reach query preflight")
				}
				time.Sleep(5 * time.Millisecond)
			}
			select {
			case got := <-result:
				if got.lock != nil {
					_ = got.lock.Release()
				}
				t.Fatal("root lock wait ended before release")
			case <-time.After(100 * time.Millisecond):
			}
			if err := holder.Release(); err != nil {
				t.Fatal("cannot release fixture root lock")
			}
			got := <-result
			if got.lock != nil {
				defer got.lock.Release()
			}
			if got.err != nil || got.lock == nil || len(got.excluded) != 0 {
				t.Fatal("original action must be admitted after root lock release")
			}
			started, active, err = root.queryStatus(client)
			if err != nil || active || started != 0 {
				t.Fatal("root admission did not preserve the original query count")
			}
			t.Log("same-end skip/busy: zero additional queries; plain root holder: original action admitted")
		})
	}
}
