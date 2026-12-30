package quota

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

type syntheticAntigravityProbe struct {
	reading          AntigravityQuotaReading
	quotaReason      Reason
	creditsReason    Reason
	calls            []string
	deadlines        []time.Time
	beforeQuotaReply func()
}

func (p *syntheticAntigravityProbe) Quota(ctx context.Context, _ time.Time) (AntigravityQuotaReading, Reason) {
	return p.readQuota(ctx, "/quota")
}

func (p *syntheticAntigravityProbe) readQuota(ctx context.Context, command string) (AntigravityQuotaReading, Reason) {
	d, _ := ctx.Deadline()
	p.calls, p.deadlines = append(p.calls, command), append(p.deadlines, d)
	if p.beforeQuotaReply != nil {
		p.beforeQuotaReply()
	}
	reading := p.reading
	reading.Windows = slices.Clone(reading.Windows)
	return reading, p.quotaReason
}

func (p *syntheticAntigravityProbe) Credits(ctx context.Context) Reason {
	d, _ := ctx.Deadline()
	p.calls, p.deadlines = append(p.calls, "/credits"), append(p.deadlines, d)
	return p.creditsReason
}

func antigravityManualFixture(t *testing.T) (*RefreshCore, *store.Lock, Scheduler, *syntheticAntigravityProbe, *time.Time) {
	t.Helper()
	ctx, root, lock := refreshFixture(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	config := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	if err := os.MkdirAll(filepath.Dir(config), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	settings := DefaultSettings()
	settings.ProbeEnabled, settings.ProbeClients = true, []Client{ClientAntigravity}
	if err := SaveSettings(ctx, root.core, settings); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	raw, err := os.ReadFile(filepath.Join("testdata", "antigravity", "manual-quota-synthetic-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	reading, ok := syntheticAntigravityShapes().quota(raw, now)
	if !ok {
		t.Fatal("unrecognized synthetic quota")
	}
	probe := &syntheticAntigravityProbe{reading: reading}
	s := Scheduler{
		Store: root.store, AntigravityHome: home, Interval: settings.ProbeInterval, Now: func() time.Time { return now },
		NewAntigravityProbe: func(resolved string) (AntigravityManualProbe, error) {
			physical, _ := filepath.EvalSymlinks(home)
			if resolved != physical {
				t.Errorf("probed fixture HOME = %q, want %q", resolved, physical)
			}
			return probe, nil
		},
	}
	return root, lock, s, probe, &now
}

func runAntigravityCycle(t *testing.T, root *RefreshCore, lock *store.Lock, s Scheduler, trigger Trigger) (Reason, *QuotaDeliveryGuard) {
	t.Helper()
	gates := map[Client]Reason{ClientAntigravity: ReasonProbeDisabled}
	_, guards, _, err := s.RunRefreshWithGuards(refreshContext(t), root, lock, trigger, gates)
	if err != nil {
		t.Fatal(err)
	}
	return gates[ClientAntigravity], guards[ClientAntigravity]
}

func TestAntigravityRefreshLocalModesAndEpochRecovery(t *testing.T) {
	root, lock, scheduler, probe, _ := antigravityManualFixture(t)
	if _, _, err := scheduler.RunRefresh(refreshContext(t), root, lock, TriggerManual, map[Client]Reason{ClientAntigravity: ""}); err != nil || len(probe.calls) != 0 {
		t.Fatalf("legacy scheduler dispatched Antigravity: %v, %v", probe.calls, err)
	}
	for _, trigger := range []Trigger{TriggerLocalOnly, TriggerBackground, TriggerLegacyManual} {
		reason, guard := runAntigravityCycle(t, root, lock, scheduler, trigger)
		if reason != "" || guard == nil || guard.client != ClientAntigravity || len(probe.calls) != 0 {
			t.Fatalf("trigger %d = %q, guard %v, calls %v", trigger, reason, guard != nil, probe.calls)
		}
		if err := guard.locked(t.Context(), func(held heldDeliveryGuard) error { return guard.publish(held, 17) }); err != nil {
			t.Fatal(err)
		}
	}
	settings, err := LoadSettings(t.Context(), root.core)
	if err != nil {
		t.Fatal(err)
	}
	settings.ProbeEnabled = false
	if err := SaveSettings(t.Context(), root.core, settings); err != nil {
		t.Fatal(err)
	}
	reason, guard := runAntigravityCycle(t, root, lock, scheduler, TriggerManual)
	if reason != ReasonProbeDisabled || guard == nil || len(probe.calls) != 0 {
		t.Fatalf("disabled manual = %q, guard %v, calls %v", reason, guard != nil, probe.calls)
	}
	if err := guard.locked(t.Context(), func(held heldDeliveryGuard) error {
		if epoch, ok := guard.layout().readEpoch(held.dir); !ok || epoch != 0 {
			t.Fatalf("crash-ahead mirror = %d, %t", epoch, ok)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAntigravityRefreshSharedDeadlineCreditsEvidenceAndWindowAge(t *testing.T) {
	root, lock, scheduler, probe, now := antigravityManualFixture(t)
	observe := func(want Reason, calls ...string) {
		t.Helper()
		probe.calls, probe.deadlines = nil, nil
		got, _ := runAntigravityCycle(t, root, lock, scheduler, TriggerManual)
		if got != want || !slices.Equal(probe.calls, calls) {
			t.Fatalf("cycle = %q, %v, want %q, %v", got, probe.calls, want, calls)
		}
		if len(probe.deadlines) > 0 && (probe.deadlines[0].IsZero() || time.Until(probe.deadlines[0]) >= RefreshTimeout) {
			t.Fatal("missing shared worker deadline")
		}
		if len(probe.deadlines) == 2 && !probe.deadlines[0].Equal(probe.deadlines[1]) {
			t.Fatal("Credits got an independent deadline")
		}
	}
	observe("", "/quota", "/credits")
	state, err := readAntigravityCaptureState(t.Context(), root.core.DB)
	if err != nil || state.Gate != CaptureBlocked {
		t.Fatalf("manual probe introduced passive authorization: %s, %v", state.Gate, err)
	}
	probe.reading.CreditsApplicable = nil
	*now = now.Add(time.Minute)
	observe("", "/quota", "/credits") // a fresh, comparable success
	originalEmail := probe.reading.Email
	probe.reading.Email = ""
	*now = now.Add(time.Minute)
	observe("", "/quota") // a cached email supplies no evidence for this frame
	probe.reading.Email = originalEmail
	*now = now.Add(3 * scheduler.Interval)
	observe("", "/quota") // earlier applicability has expired
	before, err := root.store.Windows(t.Context(), ClientAntigravity)
	if err != nil || len(before) != 4 {
		t.Fatalf("windows before failed response = %d, %v", len(before), err)
	}
	*now = now.Add(time.Minute)
	probe.quotaReason = ReasonParseFailed
	observe(ReasonParseFailed, "/quota")
	env, _, err := root.store.Envelope(t.Context(), ClientAntigravity)
	after, readErr := root.store.Windows(t.Context(), ClientAntigravity)
	if err != nil || readErr != nil || env.Failure != ReasonParseFailed || !env.ObservedAt.Equal(before[0].ObservedAt) ||
		len(before) != len(after) || !before[0].ObservedAt.Equal(after[0].ObservedAt) {
		t.Fatalf("ordinary failure changed last-good age: %s %v %v", env.Failure, err, readErr)
	}
	*now = now.Add(time.Minute)
	probe.quotaReason, probe.reading.Email = "", originalEmail
	no := false
	probe.reading.CreditsApplicable = &no
	observe("", "/quota")
	if env, _, err := root.store.Envelope(t.Context(), ClientAntigravity); err != nil || !env.CreditsObservedAt.IsZero() {
		t.Fatalf("explicit inapplicability left Credits published: %v", err)
	}
}

func TestAntigravityRefreshRejectsLateSettingsAndRouteChanges(t *testing.T) {
	for _, changed := range []string{"settings-aba", "non-personal-route", "account-generation", "identity-key"} {
		t.Run(changed, func(t *testing.T) {
			root, lock, scheduler, probe, now := antigravityManualFixture(t)
			reason, _ := runAntigravityCycle(t, root, lock, scheduler, TriggerManual)
			if reason != "" {
				t.Fatal(reason)
			}
			before, _, err := root.store.Envelope(t.Context(), ClientAntigravity)
			if err != nil {
				t.Fatal(err)
			}
			*now = now.Add(time.Minute)
			probe.calls = nil
			ticket := []Client{ClientAntigravity}
			probe.beforeQuotaReply = func() {
				// These writes must all finish while the probe is active.
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				var err error
				switch changed {
				case "settings-aba":
					settings := DefaultSettings()
					settings.ProbeClients = ticket
					if err = SaveSettings(ctx, root.core, settings); err == nil {
						settings.ProbeEnabled = true
						err = SaveSettings(ctx, root.core, settings)
					}
				case "non-personal-route":
					err = os.WriteFile(filepath.Join(scheduler.AntigravityHome, ".gemini", "antigravity-cli", "settings.json"), []byte(`{"modelProvider":"gemini"}`), 0600)
				case "account-generation":
					_, err = root.core.DB.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET context_generation=context_generation+1 WHERE client='antigravity'`)
				case "identity-key":
					err = os.Rename(filepath.Join(root.root, antigravityIdentityKeyName), filepath.Join(root.root, "fixture-retired-key"))
					if err == nil {
						err = createIdentityKey(int(root.dir.Fd()), antigravityIdentityKeyName)
					}
				}
				if err != nil {
					t.Error(err)
				}
			}
			gates := map[Client]Reason{ClientAntigravity: ""}
			_, _, _, err = scheduler.RunRefreshWithGuards(refreshContext(t), root, lock, TriggerManual, gates)
			if err != nil && !errors.Is(err, ErrQuotaDeliveryUnavailable) {
				t.Fatal(err)
			}
			after, _, err := root.store.Envelope(t.Context(), ClientAntigravity)
			invalidated := changed == "non-personal-route" || changed == "identity-key"
			unchanged := after.ObservedAt.Equal(before.ObservedAt) && after.CreditsObservedAt.Equal(before.CreditsObservedAt)
			if err != nil || !slices.Equal(probe.calls, []string{"/quota"}) ||
				invalidated && (!after.ObservedAt.IsZero() || !after.CreditsObservedAt.IsZero()) || !invalidated && !unchanged {
				t.Fatalf("late %s response published or queried Credits: %v, %v", changed, probe.calls, err)
			}
		})
	}
}

func TestAntigravityRefreshSignedOutAndNewAccountDoNotCarryOldWindows(t *testing.T) {
	root, lock, scheduler, probe, now := antigravityManualFixture(t)
	if reason, _ := runAntigravityCycle(t, root, lock, scheduler, TriggerManual); reason != "" {
		t.Fatal(reason)
	}
	*now = now.Add(time.Minute)
	probe.creditsReason = ReasonSignedOut
	if reason, _ := runAntigravityCycle(t, root, lock, scheduler, TriggerManual); reason != ReasonSignedOut {
		t.Fatal(reason)
	}
	state, err := readAntigravityCaptureState(t.Context(), root.core.DB)
	windows, readErr := root.store.Windows(t.Context(), ClientAntigravity)
	if err != nil || readErr != nil || state.Generation != 1 || state.Invalidation != InvalidatedSignedOut || len(windows) != 0 {
		t.Fatalf("signed-out context = %+v, windows %d, %v %v", state.ClaudeContext, len(windows), err, readErr)
	}
	*now = now.Add(time.Minute)
	probe.creditsReason, probe.reading.Email = "", "fixture-successor@example.invalid"
	probe.reading.Windows = probe.reading.Windows[:1]
	if reason, _ := runAntigravityCycle(t, root, lock, scheduler, TriggerManual); reason != "" {
		t.Fatal(reason)
	}
	state, err = readAntigravityCaptureState(t.Context(), root.core.DB)
	windows, readErr = root.store.Windows(t.Context(), ClientAntigravity)
	if err != nil || readErr != nil || state.Generation != 1 || state.Invalidation != "" || len(windows) != 1 || windows[0].AccountEvidence != 1 {
		t.Fatalf("re-login context = %+v, windows %d, %v %v", state.ClaudeContext, len(windows), err, readErr)
	}
	*now = now.Add(time.Minute)
	probe.reading.Email = "fixture-third@example.invalid"
	if reason, _ := runAntigravityCycle(t, root, lock, scheduler, TriggerManual); reason != "" {
		t.Fatal(reason)
	}
	state, err = readAntigravityCaptureState(t.Context(), root.core.DB)
	if err != nil || state.Generation != 2 {
		t.Fatalf("account change = %d, %v", state.Generation, err)
	}
}

func TestAntigravityRefreshPhysicalLockAndSingleFlight(t *testing.T) {
	root, lock, scheduler, probe, _ := antigravityManualFixture(t)
	probe.beforeQuotaReply = func() {
		if contender, err := store.AcquireQuotaRefreshLock(t.Context(), root.root, 0); !errors.Is(err, store.ErrStateBusy) {
			if contender != nil {
				_ = contender.Release()
			}
			t.Errorf("physical refresh lock was not held during the child: %v", err)
		}
	}
	finish, err := beginQuotaQuery(refreshContext(t), root.dir, ClientAntigravity)
	if err != nil {
		t.Fatal(err)
	}
	_, guards, _, err := scheduler.RunRefreshWithGuards(refreshContext(t), root, lock, TriggerManual, map[Client]Reason{ClientAntigravity: ""})
	finish.release()
	if len(probe.calls) != 0 || guards[ClientAntigravity] != nil || !errors.Is(err, ErrQuotaDeliveryBusy) {
		t.Fatalf("single-flight tried to launch again: %v, %v", probe.calls, err)
	}
	if reason, _ := runAntigravityCycle(t, root, lock, scheduler, TriggerManual); reason != "" || len(probe.calls) != 2 {
		t.Fatalf("release = %s, %v", reason, probe.calls)
	}
}
