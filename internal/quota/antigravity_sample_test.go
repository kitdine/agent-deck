package quota

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

type antigravitySampleFixture struct {
	t       *testing.T
	root    *RefreshCore
	sampler Sampler
	probe   *syntheticAntigravityProbe
	now     *time.Time
	pending bool
}

func newAntigravitySampleFixture(t *testing.T) *antigravitySampleFixture {
	t.Helper()
	root, lock, scheduler, probe, now := antigravityManualFixture(t)
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	f := &antigravitySampleFixture{t: t, root: root, probe: probe, now: now}
	f.sampler = Sampler{
		Scheduler: scheduler, StateRoot: root.Root(), AntigravityRoot: root,
		UsagePending: func(context.Context, SampleUsageReader, string, string, time.Time) (bool, error) {
			return f.pending, nil
		},
	}
	f.sampler.Scheduler.SampleUsagePending = f.sampler.UsagePending
	at := timeValue(now.Add(-time.Minute))
	for _, id := range []string{"selected", "other"} {
		f.exec(`INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES('antigravity', ?,?,?)`, id, at, at)
	}
	f.exec(`INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES('claude','foreign',?,?)`, at, at)
	pool, precision := "fixture-pool", 1.0
	probe.reading.Windows = []Observation{{
		WindowKey: "fixture:five-hour", PoolKey: &pool, PrecisionPP: &precision,
		UsedPercent: 40, UsedPercentKnown: true, WindowMinutes: 300, ResetsAt: now.Truncate(time.Second).Add(time.Hour),
	}}
	return f
}

func (f *antigravitySampleFixture) exec(statement string, args ...any) {
	f.t.Helper()
	if _, err := f.root.Core().DB.ExecContext(f.t.Context(), statement, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *antigravitySampleFixture) command(action SampleAction, sessionID string, status MeasurementStatus, code SampleErrorCode) SampleResult {
	f.t.Helper()
	result, err := f.sampler.Run(f.t.Context(), action, ClientAntigravity, sessionID)
	if code != "" {
		var sampleErr *SampleError
		if !errors.As(err, &sampleErr) || sampleErr.Code != code {
			f.t.Fatalf("%s %s: got %v, want %s", action, sessionID, err, code)
		}
		return result
	}
	if err != nil || result.Status != status {
		f.t.Fatalf("%s %s: got %+v, error %v, want %s", action, sessionID, result, err, status)
	}
	return result
}

func (f *antigravitySampleFixture) sample(slot sampleSlot) *antigravitySample {
	f.t.Helper()
	sample, err := readAntigravitySample(f.t.Context(), f.root.Core().DB, slot)
	if err != nil {
		f.t.Fatal(err)
	}
	return sample
}

func (f *antigravitySampleFixture) refresh(advance time.Duration) {
	f.t.Helper()
	*f.now = f.now.Add(advance)
	lock, err := store.AcquireQuotaRefreshLock(f.t.Context(), f.root.Root(), 0)
	if err != nil {
		f.t.Fatal(err)
	}
	defer lock.Release()
	reason, _ := runAntigravityCycle(f.t, f.root, lock, f.sampler.Scheduler, TriggerManual)
	if reason != "" && reason != ReasonNotReported {
		f.t.Fatalf("manual quota refresh: %s", reason)
	}
}

func (f *antigravitySampleFixture) entry(advance time.Duration) AntigravityCaptureEntry {
	f.t.Helper()
	*f.now = f.now.Add(advance)
	entry := BeginAntigravityStatusLineCapture(f.sampler.Scheduler.AntigravityHome)
	entry.clock.ObservedAt = *f.now
	return entry
}

func (f *antigravitySampleFixture) capture(entry AntigravityCaptureEntry, sessionID, email, window string, fraction float64) {
	f.t.Helper()
	raw := fmt.Sprintf(`{"conversation_id":%q,"email":%q,"quota":{%q:{"remaining_fraction":%v,"remaining_amount":12981}},"credits":"private-balance"}`,
		sessionID, email, window, fraction)
	ctx, cancel := context.WithTimeout(f.t.Context(), time.Second)
	defer cancel()
	_, err := CaptureAntigravityStatusLine(ctx, f.root.Root(), entry, []byte(raw), func() bool { return true }, f.sampler.UsagePending)
	if err != nil {
		f.t.Fatal(err)
	}
}

func TestAntigravitySampleStatusLineRegistrationAndAccountIsolation(t *testing.T) {
	f := newAntigravitySampleFixture(t)
	f.exec(`INSERT INTO settings(key,value) VALUES(?, 'on') ON CONFLICT(key) DO UPDATE SET value='on'`, settingAntigravityStatusLineConsent)
	const account = "fixture-account-a@example.invalid"
	const bucket = "private-native-bucket"

	f.command(SampleStart, "foreign", "", SampleSessionNotFound)
	f.command(SampleFinish, "selected", "", SampleMissing)
	// First open the capture gate. The helper time and kernel watermark are
	// separately controlled so old entry clocks can be delivered out of order.
	f.command(SampleStart, "selected", MeasurementPendingStart, "")
	f.capture(f.entry(time.Second), "selected", account, bucket, 0.8)
	if cleared := f.command(SampleCancel, "selected", MeasurementMissing, "").Cleared(); !cleared {
		t.Fatal("cancel did not remove the awaiting warm-up")
	}
	late := f.entry(time.Second)
	if r := f.command(SampleStart, "selected", MeasurementPendingStart, ""); r.StartedAt != nil || r.FinishedAt != nil {
		t.Fatalf("unobserved times: %+v", r)
	}
	binding := f.sample(sampleActive).antigravitySampleBinding
	f.command(SampleStart, "selected", MeasurementPendingStart, "")
	f.command(SampleStart, "other", "", SampleConflict)
	f.command(SampleFinish, "other", "", SampleConflict)
	f.command(SampleFinish, "selected", "", SampleUnsettled)
	if f.command(SampleCancel, "other", MeasurementMissing, "").Cleared() {
		t.Fatal("another session's cancel removed the slot")
	}

	f.capture(late, "selected", account, bucket, 0.75)
	f.capture(f.entry(time.Second), "other", account, bucket, 0.7)
	f.capture(f.entry(time.Second), "selected", account, bucket, -1)
	assertWaiting := func() {
		t.Helper()
		if row := f.sample(sampleActive); row == nil || row.antigravitySampleBinding != binding || row.startedAt != nil {
			t.Fatalf("a rejected observation changed the waiting endpoint: %+v", row)
		}
	}
	assertWaiting()
	for _, boot := range []string{"", "another-boot"} {
		f.exec(`UPDATE quota_antigravity_samples SET registered_boot=? WHERE slot='active'`, boot)
		f.capture(f.entry(time.Second), "selected", account, bucket, 0.68)
		if f.sample(sampleActive).status != MeasurementPendingStart {
			t.Fatalf("registration boot %q allowed a capture", boot)
		}
	}
	f.exec(`UPDATE quota_antigravity_samples SET registered_boot=?,registered_mono=0 WHERE slot='active'`, binding.registeredStamp.Boot)
	f.capture(f.entry(time.Second), "selected", account, bucket, 0.65)
	if f.sample(sampleActive).status != MeasurementPendingStart {
		t.Fatal("a placeholder monotonic clock allowed a capture")
	}
	f.exec(`UPDATE quota_antigravity_samples SET registered_mono=? WHERE slot='active'`, binding.registeredStamp.Mono)
	assertWaiting()

	entry := f.entry(time.Second)
	f.capture(entry, "selected", account, bucket, 0.6)
	row := f.sample(sampleActive)
	if row.status != MeasurementActive || !row.startedAt.Equal(entry.clock.ObservedAt) {
		t.Fatalf("start did not use the StatusLine entry: %+v", row)
	}
	before, err := decodeValuationEndpoint(row.startJSON.String)
	if err != nil || !before.ProbeStartedAt.Equal(*row.startedAt) || !before.ProbeCompletedAt.Equal(*row.startedAt) ||
		before.AccountKeyID == "" || before.AccountDigest == "" || len(before.Windows) != 1 {
		t.Fatalf("saved StatusLine endpoint = %+v, %v", before, err)
	}
	for _, raw := range []string{account, bucket, "12981", "private-balance"} {
		if strings.Contains(row.startJSON.String, raw) {
			t.Fatalf("private input %q entered sample JSON", raw)
		}
	}

	f.pending = true
	f.command(SampleFinish, "selected", "", SampleUnsettled)
	f.pending = false
	f.command(SampleFinish, "selected", MeasurementPendingFinish, "")
	finish := f.sample(sampleActive).antigravitySampleBinding
	if finish.token == binding.token || finish.sampleID != binding.sampleID {
		t.Fatal("finish did not replace just the endpoint token")
	}
	f.command(SampleStart, "selected", MeasurementPendingFinish, "")
	f.command(SampleFinish, "selected", MeasurementPendingFinish, "")
	f.pending = true
	f.capture(f.entry(time.Second), "selected", account, bucket, 0.55)
	if f.sample(sampleActive).antigravitySampleBinding != finish {
		t.Fatal("late pending usage consumed the finish token")
	}
	f.pending = false
	f.capture(f.entry(time.Second), "selected", account, bucket, 0.5)
	completed := f.command(SampleFinish, "selected", MeasurementComplete, "")
	if !completed.FinishedAt.Equal(*f.now) || completed.Completion() == nil {
		t.Fatalf("unexpected completion: %+v", completed)
	}
	f.command(SampleStart, "other", MeasurementPendingStart, "")
	f.command(SampleFinish, "selected", MeasurementComplete, "")
	f.capture(f.entry(time.Second), "other", "fixture-account-b@example.invalid", bucket, 0.3)
	if f.sample(sampleActive) != nil || f.sample(sampleLatest) != nil {
		t.Fatal("account change retained a sample slot")
	}
	f.command(SampleFinish, "selected", "", SampleAccountChanged)
	tx, err := f.root.Core().DB.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	_, err = ReadAntigravitySessionMeasurement(t.Context(), tx, f.sampler.Scheduler.AntigravityHome, "selected", completed.Completion())
	var refusal *SampleError
	if !errors.As(err, &refusal) || refusal.Code != SampleAccountChanged {
		t.Fatalf("finish valuation raced with account change: %v", err)
	}
}

func TestAntigravitySampleSupersededCompletionAttribution(t *testing.T) {
	f := newAntigravitySampleFixture(t)
	complete := func() *SampleCompletion {
		t.Helper()
		f.command(SampleStart, "selected", MeasurementPendingStart, "")
		f.refresh(time.Second)
		f.command(SampleStart, "selected", MeasurementActive, "")
		f.command(SampleFinish, "selected", MeasurementPendingFinish, "")
		f.refresh(time.Second)
		result := f.command(SampleFinish, "selected", MeasurementComplete, "")
		completion := result.Completion()
		if completion == nil {
			t.Fatal("finish did not return a completion identity")
		}
		return completion
	}
	assertCompletionError := func(completion *SampleCompletion, want SampleErrorCode) {
		t.Helper()
		tx, err := f.root.Core().DB.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		_, err = ReadAntigravitySessionMeasurement(t.Context(), tx, f.sampler.Scheduler.AntigravityHome, "selected", completion)
		var refusal *SampleError
		if !errors.As(err, &refusal) || refusal.Code != want {
			t.Fatalf("completion refusal = %v, want %s", err, want)
		}
	}

	older, latest := complete(), complete()
	if older.generation == latest.generation || older.antigravityGeneration != latest.antigravityGeneration {
		t.Fatal("fixture did not replace the completion within the same account generation")
	}
	assertCompletionError(older, SampleMissing)

	f.probe.reading.Email = "fixture-account-b@example.invalid"
	f.refresh(time.Second)
	if f.sample(sampleLatest) != nil {
		t.Fatal("account change retained the latest completion")
	}
	assertCompletionError(latest, SampleAccountChanged)
	assertCompletionError(older, SampleMissing)
}

func TestAntigravitySampleAccountChangeAttributionRollsBackWithSlots(t *testing.T) {
	f := newAntigravitySampleFixture(t)
	f.command(SampleStart, "selected", MeasurementPendingStart, "")
	active := f.sample(sampleActive)
	f.exec(`INSERT INTO quota_antigravity_samples(slot,sample_id,session_id,status,context_generation,endpoint_token,
		registered_at,registered_mono,started_at,finished_at,start_json,finish_json)
		VALUES('latest','stale-sample','other','complete',?,'stale-token',?,0,?,?,'{}','{}')`,
		active.generation+1, timeValue(*f.now), timeValue(*f.now), timeValue(*f.now))

	rollback := errors.New("abort invalidation fixture")
	out, err := f.root.Store().refreshWrite(t.Context(), func(ctx context.Context, conn *sql.Conn) (bool, error) {
		next := active.generation + 1
		if err := invalidateAntigravity(ctx, conn, next, *f.now, InvalidatedContextChanged, false); err != nil {
			return false, err
		}
		var raw string
		if err := conn.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, settingAntigravitySampleAccountChange).Scan(&raw); err != nil {
			return false, err
		}
		change, err := readAntigravitySampleAccountChange(ctx, conn, next)
		want := antigravityInvalidatedSample{
			SessionDigest: antigravitySampleDigest("session", "selected"),
			SampleDigest:  antigravitySampleDigest("id", active.sampleID),
		}
		if err != nil || change.Generation != next || len(change.Samples) != 1 ||
			change.Samples[0] != want || strings.Contains(raw, "selected") || strings.Contains(raw, active.sampleID) {
			t.Errorf("invalidation stored unexpected sample attribution: %+v (%v)", change, err)
		}
		var slots int
		if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM quota_antigravity_samples`).Scan(&slots); err != nil || slots != 0 {
			t.Errorf("staged slot count = %d: %v", slots, err)
		}
		return false, rollback
	})
	if out != WriteUnresolved || !errors.Is(err, rollback) {
		t.Fatalf("aborted invalidation = %v, %v", out, err)
	}
	if _, ok, err := f.root.Core().Setting(t.Context(), settingAntigravitySampleAccountChange); err != nil || ok {
		t.Fatalf("aborted invalidation left attribution: present=%t, %v", ok, err)
	}
	if restored := f.sample(sampleActive); restored == nil || restored.antigravitySampleBinding != active.antigravitySampleBinding || f.sample(sampleLatest) == nil {
		t.Fatal("aborted invalidation changed the two slots")
	}
}

func TestAntigravitySampleManualRechecksUsageAndKeepsEarliestReset(t *testing.T) {
	f := newAntigravitySampleFixture(t)
	f.command(SampleStart, "selected", MeasurementPendingStart, "")
	// The manual binding supplies its own causal proof across boot IDs.
	f.exec(`UPDATE quota_antigravity_samples SET registered_boot='',registered_mono=0 WHERE slot='active'`)
	f.probe.beforeQuotaReply = func() { *f.now = f.now.Add(2 * time.Second) }
	f.refresh(time.Second)
	started := f.sample(sampleActive)
	if started == nil || started.status != MeasurementActive || !started.startedAt.Equal(*f.now) {
		t.Fatalf("manual start did not settle: %+v", started)
	}
	before, err := decodeValuationEndpoint(started.startJSON.String)
	if err != nil || before.ProbeCompletedAt.Sub(before.ProbeStartedAt) != 2*time.Second ||
		!before.ObservedAt.Equal(*started.startedAt) {
		t.Fatalf("manual acquisition bounds: %+v, %v", before, err)
	}
	f.command(SampleFinish, "selected", MeasurementPendingFinish, "")
	finish := f.sample(sampleActive).antigravitySampleBinding

	w := &f.probe.reading.Windows[0]
	w.UsedPercent = 20
	f.probe.beforeQuotaReply = func() {
		// A call at the first bound was admitted while the sample was waiting.
		// Leave the aggregate deliberately stale.
		f.exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,source_path,source_offset)
			VALUES('boundary-call','antigravity','selected','1',?,'fixture-model','fixture',0)`, timeValue(*f.now))
		*f.now = f.now.Add(2 * time.Second)
	}
	f.refresh(time.Second)
	earliest := *f.now
	if row := f.sample(sampleActive); row == nil || row.antigravitySampleBinding != finish {
		t.Fatalf("call on the finish boundary consumed the token: %+v", row)
	}
	w.UsedPercent = 10
	f.probe.beforeQuotaReply = func() {
		f.exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,source_path,source_offset)
			VALUES('late-call','antigravity','selected','2',?,'fixture-model','fixture',1)`, timeValue(f.now.Add(time.Second)))
		*f.now = f.now.Add(2 * time.Second)
	}
	f.refresh(time.Second)
	if row := f.sample(sampleActive); row == nil || row.antigravitySampleBinding != finish {
		t.Fatalf("call inside capture interval consumed the token: %+v", row)
	}
	f.probe.beforeQuotaReply = func() { *f.now = f.now.Add(2 * time.Second) }
	w.Disabled = true
	f.refresh(time.Second)
	if f.sample(sampleActive).antigravitySampleBinding != finish {
		t.Fatal("tombstone consumed the token")
	}
	w.Disabled, w.UsedPercent = false, 43
	f.refresh(time.Second)
	latest := f.sample(sampleLatest)
	if latest == nil || f.sample(sampleActive) != nil || !latest.finishedAt.Equal(*f.now) {
		t.Fatalf("finish did not move the slot: %+v", latest)
	}
	before, err = decodeValuationEndpoint(latest.startJSON.String)
	if err != nil || len(before.Windows) != 1 || !before.Windows[0].ObservedResetAt.Equal(earliest) {
		t.Fatalf("earliest reset %v was lost: %+v, %v", earliest, before, err)
	}
	f.command(SampleCancel, "selected", MeasurementMissing, "")
	f.command(SampleFinish, "selected", MeasurementComplete, "")
}

func TestAntigravitySampleManualRejectsReplacedBindingAndClockReversal(t *testing.T) {
	f := newAntigravitySampleFixture(t)
	f.command(SampleStart, "selected", MeasurementPendingStart, "")
	old := f.sample(sampleActive).antigravitySampleBinding
	f.probe.beforeQuotaReply = func() {
		// Inject replacement directly beneath the lock to exercise the
		// publication predicate independently of command serialization.
		f.exec(`UPDATE quota_antigravity_samples SET endpoint_token='new-token' WHERE slot='active'`)
	}
	f.refresh(2 * time.Second)
	row := f.sample(sampleActive)
	if row.status != MeasurementPendingStart || row.token == old.token || row.startedAt != nil {
		t.Fatalf("an old result used the new binding: %+v", row)
	}
	newBinding := row.antigravitySampleBinding
	f.probe.beforeQuotaReply = func() { *f.now = f.now.Add(-time.Second) }
	lock, err := store.AcquireQuotaRefreshLock(t.Context(), f.root.Root(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.sampler.Run(t.Context(), SampleCancel, ClientAntigravity, "selected"); !errors.Is(err, store.ErrStateBusy) {
		t.Fatalf("another quota-refresh owner did not prevent cancel: %v", err)
	}
	*f.now = f.now.Add(2 * time.Second)
	reason, _ := runAntigravityCycle(t, f.root, lock, f.sampler.Scheduler, TriggerManual)
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	if reason != ReasonProbeFailed || f.sample(sampleActive).antigravitySampleBinding != newBinding {
		t.Fatalf("wall-clock reversal: %s, %+v", reason, f.sample(sampleActive))
	}

	f.probe.beforeQuotaReply = nil
	f.refresh(2 * time.Second)
	f.command(SampleStart, "selected", MeasurementActive, "")
	config := filepath.Join(f.sampler.Scheduler.AntigravityHome, ".gemini", "antigravity-cli", "settings.json")
	if err := os.WriteFile(config, []byte(`{"modelProvider":"gemini"}`), 0600); err != nil {
		t.Fatal(err)
	}
	f.command(SampleFinish, "selected", "", SampleNotOfficial)
	if f.sample(sampleActive) != nil {
		t.Fatal("a confirmed non-personal route kept an active measurement")
	}
}

func TestAntigravitySampleGenerationFenceAndSafeCancel(t *testing.T) {
	f := newAntigravitySampleFixture(t)
	f.command(SampleStart, "selected", MeasurementPendingStart, "")
	bound := f.sample(sampleActive).antigravitySampleBinding
	f.probe.beforeQuotaReply = func() {
		// A retained row from another generation must not be an endpoint,
		// even when its session, registered clocks and token are unchanged.
		f.exec(`UPDATE quota_antigravity_samples SET context_generation=context_generation+1 WHERE slot='active'`)
	}
	f.refresh(time.Second)
	if row := f.sample(sampleActive); row == nil || row.status != MeasurementPendingStart ||
		row.generation == bound.generation || row.token != bound.token {
		t.Fatalf("stale generation settled: %+v", row)
	}
	f.command(SampleFinish, "selected", "", SampleMissing)
	f.command(SampleStart, "other", MeasurementPendingStart, "")
	if row := f.sample(sampleActive); row.generation != bound.generation || row.token == bound.token || row.sessionID != "other" {
		t.Fatalf("could not register over a stale slot: %+v", row)
	}
	settings := DefaultSettings()
	if err := SaveSettings(t.Context(), f.root.Core(), settings); err != nil {
		t.Fatal(err)
	}
	if !f.command(SampleCancel, "other", MeasurementMissing, "").Cleared() || f.sample(sampleActive) != nil {
		t.Fatal("disabling reading prevented safe cancellation")
	}
}

// Windows read without an account keep the one the generation proved, from a
// status-line frame and from a usage read alike. A sample endpoint and Credits
// never take that carried account.
func TestAntigravityCarriedAccountStaysOutOfSamplesAndCredits(t *testing.T) {
	f := newAntigravitySampleFixture(t)
	f.exec(`INSERT INTO settings(key,value) VALUES(?, 'on') ON CONFLICT(key) DO UPDATE SET value='on'`, settingAntigravityStatusLineConsent)
	const account = "fixture-account-a@example.invalid"
	const bucket = "private-native-bucket"
	evidence := func() (windows, confirmed, credits int) {
		t.Helper()
		if err := f.root.Core().DB.QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM quota_windows_v2 WHERE client='antigravity'),
			(SELECT COALESCE(sum(account_evidence),0) FROM quota_windows_v2 WHERE client='antigravity'),
			(SELECT credits_account_evidence FROM quota_envelopes_v2 WHERE client='antigravity')`).Scan(&windows, &confirmed, &credits); err != nil {
			t.Fatal(err)
		}
		return windows, confirmed, credits
	}
	f.command(SampleStart, "selected", MeasurementPendingStart, "")
	f.capture(f.entry(time.Second), "selected", account, bucket, 0.8)
	if !f.command(SampleCancel, "selected", MeasurementMissing, "").Cleared() {
		t.Fatal("cancel did not remove the awaiting warm-up")
	}
	f.capture(f.entry(time.Second), "selected", account, bucket, 0.75)
	if windows, confirmed, _ := evidence(); windows == 0 || confirmed != windows {
		t.Fatalf("frame with the account: %d windows, %d confirmed", windows, confirmed)
	}

	f.command(SampleStart, "selected", MeasurementPendingStart, "")
	f.capture(f.entry(time.Second), "selected", "", bucket, 0.6)
	if windows, confirmed, _ := evidence(); windows == 0 || confirmed != windows {
		t.Fatalf("frame without an account: %d windows, %d confirmed", windows, confirmed)
	}
	row := f.sample(sampleActive)
	if row == nil || !row.startJSON.Valid {
		t.Fatalf("the frame without an account did not start the sample: %+v", row)
	}
	endpoint, err := decodeValuationEndpoint(row.startJSON.String)
	if err != nil || endpoint.AccountDigest != "" || endpoint.AccountKeyID != "" || len(endpoint.Windows) == 0 {
		t.Fatalf("endpoint took the carried account: %+v, %v", endpoint, err)
	}

	f.probe.reading.Email = ""
	f.refresh(time.Minute)
	windows, confirmed, credits := evidence()
	if windows == 0 || confirmed != windows || credits != 0 || !strings.Contains(strings.Join(f.probe.calls, " "), "/credits") {
		t.Fatalf("usage read: %d windows, %d confirmed, Credits evidence %d, calls %v", windows, confirmed, credits, f.probe.calls)
	}
}

// A usage read that settles a sample endpoint keeps the proven account on its
// windows and still leaves the endpoint without one.
func TestAntigravityUsageReadEndpointNeverTakesTheCarriedAccount(t *testing.T) {
	f := newAntigravitySampleFixture(t)
	f.refresh(time.Second)
	var identified int
	if err := f.root.Core().DB.QueryRowContext(t.Context(), `SELECT count(*) FROM quota_identities
		WHERE client='antigravity' AND success_state='identified' AND baseline_correlation<>''`).Scan(&identified); err != nil || identified != 1 {
		t.Fatalf("the read with an account proved none: %d, %v", identified, err)
	}
	f.probe.reading.Email = ""
	f.command(SampleStart, "selected", MeasurementPendingStart, "")
	f.exec(`UPDATE quota_antigravity_samples SET registered_boot='',registered_mono=0 WHERE slot='active'`)
	f.refresh(time.Second)
	started := f.sample(sampleActive)
	if started == nil || started.status != MeasurementActive || !started.startJSON.Valid {
		t.Fatalf("manual start did not settle: %+v", started)
	}
	endpoint, err := decodeValuationEndpoint(started.startJSON.String)
	if err != nil || endpoint.AccountDigest != "" || endpoint.AccountKeyID != "" || len(endpoint.Windows) == 0 {
		t.Fatalf("endpoint took the carried account: %+v, %v", endpoint, err)
	}
	var windows, confirmed int
	if err := f.root.Core().DB.QueryRowContext(t.Context(), `SELECT count(*), COALESCE(sum(account_evidence),0)
		FROM quota_windows_v2 WHERE client='antigravity'`).Scan(&windows, &confirmed); err != nil || windows == 0 || confirmed != windows {
		t.Fatalf("%d windows, %d confirmed, %v", windows, confirmed, err)
	}
}
