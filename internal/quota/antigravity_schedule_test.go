package quota

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

func TestAntigravityScheduledUsageCadenceFreshnessAndBackoff(t *testing.T) {
	f := newAntigravityCommandFixture(t)
	interval := f.scheduler.Interval
	first := *f.now
	f.cycle(TriggerBackground, "", "--version", "usage --json")
	read := func() UsageRecord {
		t.Helper()
		s, err := f.scheduler.scheduleState(t.Context(), ClientAntigravity)
		if err != nil || !s.hasUsage {
			t.Fatalf("read Antigravity usage state: %v, %v", s.hasUsage, err)
		}
		return s.usage
	}
	initial := read()
	if !initial.claudeSchedule.AttemptedAt.Equal(first) || !initial.Envelope.ObservedAt.Equal(first) ||
		initial.Envelope.Source != SourceAntigravityQuota || !initial.Envelope.CreditsObservedAt.IsZero() {
		t.Fatalf("first usage did not publish only its window: %+v", initial)
	}
	for _, advance := range []time.Duration{30 * time.Second, time.Minute, interval} {
		*f.now = first.Add(advance)
		f.cycle(TriggerBackground, "")
		if attempted := read().claudeSchedule.AttemptedAt; !attempted.Equal(first) {
			t.Fatalf("freshness check wrote an attempt at %s", attempted)
		}
	}
	*f.now = first.Add(interval + time.Nanosecond)
	f.copy("manual-quota-synthetic-v1.json", "usage.json")
	f.cycle(TriggerBackground, ReasonParseFailed, "usage --json")
	failed := read()
	if failed.Detail != DetailShapeInvalid || failed.Envelope.Failure != ReasonParseFailed ||
		!failed.Envelope.ObservedAt.Equal(first) || !failed.claudeSchedule.AttemptedAt.Equal(*f.now) ||
		!failed.Envelope.FailureAt.Equal(*f.now) || !failed.Envelope.BackoffUntil.Equal(f.now.Add(interval)) {
		t.Fatalf("shape mismatch lost last-good age or backoff: %+v", failed)
	}

	f.write("usage-exit", "")
	for _, step := range []time.Duration{2 * interval, 4 * interval, 8 * interval, time.Hour, time.Hour} {
		*f.now = failed.Envelope.BackoffUntil.Add(-time.Nanosecond)
		f.cycle(TriggerBackground, "")
		*f.now = failed.Envelope.BackoffUntil
		f.cycle(TriggerBackground, ReasonProbeFailed, "usage --json")
		failed = read()
		if failed.Envelope.Failure != ReasonProbeFailed || failed.Detail != "" ||
			!failed.Envelope.ObservedAt.Equal(first) || !failed.Envelope.BackoffUntil.Equal(f.now.Add(step)) {
			t.Fatalf("failure did not retain age with %s backoff: %+v", step, failed)
		}
	}
	if err := os.Remove(filepath.Join(f.home, "usage-exit")); err != nil {
		t.Fatal(err)
	}
	f.copy("usage-synthetic-v1.json", "usage.json")
	*f.now = failed.Envelope.BackoffUntil
	f.cycle(TriggerBackground, "", "usage --json")
	recovered := read()
	if recovered.Envelope.Failure != "" || !recovered.Envelope.FailureAt.IsZero() ||
		!recovered.Envelope.BackoffUntil.IsZero() || !recovered.Envelope.ObservedAt.Equal(*f.now) {
		t.Fatalf("successful usage did not clear backoff: %+v", recovered)
	}
}

func TestAntigravityScheduledUsageRequiresCurrentVersionShape(t *testing.T) {
	f := newAntigravityCommandFixture(t)
	profiles := f.profiles
	f.profiles = antigravityProfileRegistry{}
	f.cycle(TriggerBackground, "")
	f.cycle(TriggerManual, ReasonProbeFailed)
	*f.now = f.now.Add(f.scheduler.Interval)
	f.profiles = profiles
	f.write("version.txt", "agentdeck-fixture-agy 1.5.23\n")
	f.cycle(TriggerBackground, "", "--version")
	*f.now = f.now.Add(f.scheduler.Interval)
	f.cycle(TriggerBackground, "")
	f.cycle(TriggerManual, ReasonProbeFailed)

	usage := syntheticAntigravityUsageShapes()
	usage.credits = nil
	f.profiles.shapes["1.5.23"] = usage
	f.cycle(TriggerManual, "", "--version", "usage --json")
	*f.now = f.now.Add(time.Second)
	f.copy("manual-quota-synthetic-v1.json", "usage.json")
	f.cycle(TriggerManual, ReasonParseFailed, "usage --json")
}

func TestAntigravityScheduledUsageIgnoresFreshDisabledWindow(t *testing.T) {
	f := newAntigravityCommandFixture(t)
	f.cycle(TriggerManual, "", "--version", "usage --json", "-p /credits --output-format json")
	*f.now = f.now.Add(time.Second)
	f.write("usage.json", `{
		"fixture_schema":"agentdeck.synthetic.antigravity.usage/v1",
		"credits_applicable":false,
		"quota":{"synthetic-usage":{"disabled":true}}
	}`)
	f.cycle(TriggerManual, ReasonNotReported, "usage --json")
	*f.now = f.now.Add(time.Second)
	f.copy("usage-synthetic-v1.json", "usage.json")
	f.cycle(TriggerBackground, "", "usage --json")
}

func TestAntigravityScheduledUsageAuthPausesUntilExplicitRecovery(t *testing.T) {
	f := newAntigravityCommandFixture(t)
	f.cycle(TriggerBackground, "", "--version", "usage --json")
	*f.now = f.now.Add(f.scheduler.Interval + time.Second)
	f.write("usage.json", "Authentication required.")
	f.cycle(TriggerBackground, ReasonSignedOut, "usage --json")
	state, err := readAntigravityCaptureState(t.Context(), f.root.Core().DB)
	windows, windowErr := f.root.Store().Windows(t.Context(), ClientAntigravity)
	if err != nil || windowErr != nil || !state.signedOut() || len(windows) != 0 {
		t.Fatalf("authentication did not invalidate the acquired generation: %+v, %v, %v", state, err, windowErr)
	}
	*f.now = f.now.Add(time.Hour)
	f.cycle(TriggerBackground, ReasonSignedOut)
	f.copy("usage-synthetic-v1.json", "usage.json")
	f.cycle(TriggerManual, "", "usage --json", "-p /credits --output-format json")
	*f.now = f.now.Add(f.scheduler.Interval + time.Second)
	f.cycle(TriggerBackground, "", "usage --json")
}

type syntheticScheduledAntigravityProbe struct {
	*syntheticAntigravityProbe
}

func (p syntheticScheduledAntigravityProbe) Usage(ctx context.Context, _ time.Time) (AntigravityQuotaReading, Reason) {
	return p.readQuota(ctx, "usage --json")
}

func scheduledAntigravitySampleFixture(t *testing.T) (*antigravitySampleFixture, Scheduler) {
	t.Helper()
	f := newAntigravitySampleFixture(t)
	s := f.sampler.Scheduler
	s.NewAntigravityProbe = func(string) (AntigravityManualProbe, error) {
		return syntheticScheduledAntigravityProbe{f.probe}, nil
	}
	return f, s
}

func runScheduledAntigravitySample(t *testing.T, f *antigravitySampleFixture, s Scheduler) Reason {
	t.Helper()
	lock, err := store.AcquireQuotaRefreshLock(t.Context(), f.root.Root(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	reason, _ := runAntigravityCycle(t, f.root, lock, s, TriggerBackground)
	return reason
}

func TestAntigravityScheduledUsageDoesNotSettleSampleOrTouchCredits(t *testing.T) {
	f, s := scheduledAntigravitySampleFixture(t)
	f.refresh(time.Second)
	cached, _, err := f.root.Store().Envelope(t.Context(), ClientAntigravity)
	if err != nil || cached.CreditsObservedAt.IsZero() {
		t.Fatalf("manual Credits fixture = %+v, %v", cached, err)
	}
	f.command(SampleStart, "selected", MeasurementPendingStart, "")
	binding := f.sample(sampleActive).antigravitySampleBinding
	f.probe.calls = nil
	inapplicable := false
	f.probe.reading.CreditsApplicable = &inapplicable
	*f.now = f.now.Add(s.Interval + time.Second)
	reason := runScheduledAntigravitySample(t, f, s)
	updated := f.sample(sampleActive)
	envelope, _, err := f.root.Store().Envelope(t.Context(), ClientAntigravity)
	if reason != "" || !slices.Equal(f.probe.calls, []string{"usage --json"}) || err != nil ||
		updated == nil || updated.antigravitySampleBinding != binding || updated.status != MeasurementPendingStart ||
		!envelope.ObservedAt.Equal(*f.now) || !envelope.CreditsObservedAt.Equal(cached.CreditsObservedAt) ||
		envelope.CreditsAccountEvidence != cached.CreditsAccountEvidence {
		t.Fatalf("scheduled refresh = %q, calls %v, sample %+v, envelope %+v, %v", reason, f.probe.calls, updated, envelope, err)
	}
}

func TestAntigravityScheduledUsageRetainsEarliestSampleReset(t *testing.T) {
	f, s := scheduledAntigravitySampleFixture(t)
	f.command(SampleStart, "selected", MeasurementPendingStart, "")
	f.refresh(time.Second)
	f.command(SampleFinish, "selected", MeasurementPendingFinish, "")
	binding := f.sample(sampleActive).antigravitySampleBinding

	window := &f.probe.reading.Windows[0]
	advance := s.Interval + time.Second
	earliest := f.now.Add(advance)
	for _, usedPercent := range []float64{20, 0} {
		window.UsedPercent = usedPercent
		*f.now = f.now.Add(advance)
		if reason := runScheduledAntigravitySample(t, f, s); reason != "" {
			t.Fatalf("scheduled reset observation at %s: %s", *f.now, reason)
		}

		var latestReset string
		err := f.root.Core().DB.QueryRowContext(t.Context(), `SELECT observed_reset_at FROM quota_windows_v2
			WHERE client='antigravity' AND window_key=?`, window.WindowKey).Scan(&latestReset)
		if err != nil || latestReset != timeValue(*f.now) {
			t.Fatalf("window reset = %q, %v, want %s", latestReset, err, *f.now)
		}

		row := f.sample(sampleActive)
		if row == nil || row.antigravitySampleBinding != binding || row.status != MeasurementPendingFinish ||
			row.finishedAt != nil || f.sample(sampleLatest) != nil {
			t.Fatalf("scheduled usage changed the finish binding or settled the sample: %+v", row)
		}
		before, err := decodeValuationEndpoint(row.startJSON.String)
		if err != nil || len(before.Windows) != 1 || !before.Windows[0].ObservedResetAt.Equal(earliest) {
			t.Fatalf("sample did not retain earliest reset %s: %+v, %v", earliest, before, err)
		}
	}
}

func TestAntigravityScheduledUsageHonorsStatusLineFreshnessAndDropsLateAccount(t *testing.T) {
	f, s := scheduledAntigravitySampleFixture(t)
	f.exec(`INSERT INTO settings(key,value) VALUES(?, 'on') ON CONFLICT(key) DO UPDATE SET value='on'`, settingAntigravityStatusLineConsent)
	f.refresh(time.Second)
	f.capture(f.entry(time.Second), "selected", f.probe.reading.Email, "account-a-window", 0.8)
	a, err := readAntigravityCaptureState(t.Context(), f.root.Core().DB)
	if err != nil || !a.framesAt.Equal(*f.now) || a.identity != IdentityIdentified {
		t.Fatalf("account A StatusLine fixture = %+v, %v", a, err)
	}
	f.probe.calls = nil
	*f.now = f.now.Add(s.Interval)
	if reason := runScheduledAntigravitySample(t, f, s); reason != "" || len(f.probe.calls) != 0 {
		t.Fatalf("fresh StatusLine did not suppress usage: %q, %v", reason, f.probe.calls)
	}
	const accountB = "fixture-account-b@example.invalid"
	var bAt time.Time
	f.probe.beforeQuotaReply = func() {
		f.capture(f.entry(time.Second), "other", accountB, "account-b-window", 0.6)
		bAt = *f.now
		*f.now = f.now.Add(time.Second)
	}
	*f.now = f.now.Add(time.Nanosecond)
	runScheduledAntigravitySample(t, f, s)
	b, err := readAntigravityCaptureState(t.Context(), f.root.Core().DB)
	envelope, _, envelopeErr := f.root.Store().Envelope(t.Context(), ClientAntigravity)
	windows, windowErr := f.root.Store().Windows(t.Context(), ClientAntigravity)
	if err != nil || envelopeErr != nil || windowErr != nil || !slices.Equal(f.probe.calls, []string{"usage --json"}) ||
		b.Generation != a.Generation+1 || b.baseline == a.baseline || b.identity != IdentityIdentified ||
		!b.identityAt.Equal(bAt) || b.Invalidation != InvalidatedContextChanged ||
		!envelope.ObservedAt.IsZero() || len(windows) != 0 {
		t.Fatalf("late A replaced B: generation %d, windows %+v, calls %v, envelope %+v, %v %v %v",
			b.Generation, windows, f.probe.calls, envelope, err, envelopeErr, windowErr)
	}
	// The first frame for B establishes the new identity and withdraws A's
	// projection. The next frame publishes B's own observation.
	f.capture(f.entry(time.Second), "other", accountB, "account-b-window", 0.7)
	windows, err = f.root.Store().Windows(t.Context(), ClientAntigravity)
	if err != nil || len(windows) != 1 || windows[0].Source != SourceAntigravityStatusLine || !windows[0].ObservedAt.Equal(*f.now) {
		t.Fatalf("next account B frame did not publish alone: %+v, %v", windows, err)
	}
}

func TestAntigravityScheduledUsageSingleFlightAndCancellation(t *testing.T) {
	f, s := scheduledAntigravitySampleFixture(t)
	quotaProbeInFlight.Store(ClientAntigravity, struct{}{})
	t.Cleanup(func() { quotaProbeInFlight.Delete(ClientAntigravity) })
	if reason := runScheduledAntigravitySample(t, f, s); reason != "" || len(f.probe.calls) != 0 {
		t.Fatalf("busy usage started another query: %q, %v", reason, f.probe.calls)
	}
	quotaProbeInFlight.Delete(ClientAntigravity)
	lock, err := store.AcquireQuotaRefreshLock(t.Context(), f.root.Root(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	ctx, cancel := context.WithCancel(refreshContext(t))
	defer cancel()
	f.probe.beforeQuotaReply = cancel
	gates := map[Client]Reason{ClientAntigravity: ""}
	_, _, _, err = s.RunRefreshWithGuards(ctx, f.root, lock, TriggerBackground, gates)
	if err != nil || !slices.Equal(f.probe.calls, []string{"usage --json"}) {
		t.Fatalf("canceled refresh = %v, %v", f.probe.calls, err)
	}
	envelope, _, err := f.root.Store().Envelope(t.Context(), ClientAntigravity)
	if err != nil || !envelope.ObservedAt.IsZero() {
		t.Fatalf("canceled refresh published a response: %+v, %v", envelope, err)
	}
	f.probe.calls, f.probe.beforeQuotaReply = nil, nil
	if reason, _ := runAntigravityCycle(t, f.root, lock, s, TriggerBackground); reason != "" || len(f.probe.calls) != 0 {
		t.Fatalf("canceled request was immediately repeated: %q, %v", reason, f.probe.calls)
	}
}
