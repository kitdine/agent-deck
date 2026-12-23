package quota

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

const (
	replayAccountA = "fixture-account-a@example.invalid"
	replayAccountB = "fixture-account-b@example.invalid"
	personalRoute  = `{}`
	geminiRoute    = `{"modelProvider":"gemini"}`
)

var replayBuckets = []string{"gemini-5h", "gemini-weekly", "3p-5h", "3p-weekly"}

func bucketKey(name string) string { return fmt.Sprintf("agy:%x", sha256.Sum256([]byte(name))) }

// agyReplay drives the production writers with injected wall times and reads
// the desktop projection from a fresh transaction after every step.
type agyReplay struct {
	*antigravitySampleFixture
	*testing.T
	s Scheduler
}

func newAgyReplay(t *testing.T) *agyReplay {
	t.Helper()
	f, s := scheduledAntigravitySampleFixture(t)
	f.exec(`INSERT INTO settings(key,value) VALUES(?, 'on') ON CONFLICT(key) DO UPDATE SET value='on'`, settingAntigravityStatusLineConsent)
	r := &agyReplay{f, t, s}
	r.cycle(0, TriggerLocalOnly, "")
	return r
}

func (r *agyReplay) route(raw string) {
	r.Helper()
	if err := os.WriteFile(filepath.Join(r.s.AntigravityHome, ".gemini", "antigravity-cli", "settings.json"), []byte(raw), 0600); err != nil {
		r.Fatal(err)
	}
}

// frame names no account when email is empty. An empty bucket body is a
// window without a percentage.
func (r *agyReplay) send(entry AntigravityCaptureEntry, email string, buckets map[string]string) {
	r.Helper()
	var fields []string
	for _, name := range replayBuckets {
		if body, ok := buckets[name]; ok {
			fields = append(fields, fmt.Sprintf("%q:{%s}", name, body))
		}
	}
	raw := fmt.Sprintf(`{"plan_tier":"Fixture Tier","email":%q,"quota":{%s}}`, email, strings.Join(fields, ","))
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if _, err := CaptureAntigravityStatusLine(ctx, r.root.Root(), entry, []byte(raw), func() bool { return true }, nil); err != nil {
		r.Fatal(err)
	}
}

func (r *agyReplay) frame(advance time.Duration, email string, buckets map[string]string) {
	r.Helper()
	r.send(r.entry(advance), email, buckets)
}

func fraction(remaining float64) string { return fmt.Sprintf(`"remaining_fraction":%v`, remaining) }

func allBuckets(remaining float64) map[string]string {
	out := map[string]string{}
	for _, name := range replayBuckets {
		out[name] = fraction(remaining)
	}
	return out
}

func (r *agyReplay) usage(remaining float64) {
	r.probe.reading = AntigravityQuotaReading{}
	for _, name := range replayBuckets {
		r.probe.reading.Windows = append(r.probe.reading.Windows, Observation{WindowKey: bucketKey(name), Label: name,
			WindowMinutesReason: ReasonNotReported, UsedPercentKnown: true, UsedPercent: (1 - remaining) * 100})
	}
}

func (r *agyReplay) cycle(advance time.Duration, trigger Trigger, want Reason, calls ...string) {
	r.Helper()
	*r.now = r.now.Add(advance)
	r.probe.calls = nil
	lock, err := store.AcquireQuotaRefreshLock(r.Context(), r.root.Root(), 0)
	if err != nil {
		r.Fatal(err)
	}
	defer lock.Release()
	if got, _ := runAntigravityCycle(r.T, r.root, lock, r.s, trigger); got != want || !slices.Equal(r.probe.calls, calls) {
		r.Fatalf("cycle = %q %v, want %q %v", got, r.probe.calls, want, calls)
	}
}

func (r *agyReplay) read(after time.Duration) RetentionProjection {
	r.Helper()
	got, err := readQuota(r.root.Core().DB, r.Context(), func(q *SnapshotReader) (RetentionProjection, error) {
		return q.DesktopRetention(r.Context(), r.root.Root(), ClientAntigravity, ObservationClock{Wall: r.now.Add(after)}, r.s.Interval)
	})
	if err != nil {
		r.Fatal(err)
	}
	return got
}

type replayRow struct {
	at    time.Time
	used  float64
	known bool
	due   time.Time
}

func replayRows(p RetentionProjection) map[string]replayRow {
	out := map[string]replayRow{}
	for _, w := range p.Windows {
		out[w.Key] = replayRow{w.Reading.ObservedAt, w.Reading.UsedPercent, w.Reading.UsedPercentKnown, w.ExpectedUpdateAt}
	}
	return out
}

func (r *agyReplay) kinds() (out []string) {
	r.Helper()
	entries, err := retentionEntries(r.Context(), r.root.Core().DB, ClientAntigravity, r.state().Generation)
	if err != nil {
		r.Fatal(err)
	}
	for _, name := range replayBuckets {
		out = append(out, string(entries[bucketKey(name)].Kind))
	}
	return
}

func (r *agyReplay) state() antigravityCaptureState {
	r.Helper()
	s, err := readAntigravityCaptureState(r.Context(), r.root.Core().DB)
	if err != nil {
		r.Fatal(err)
	}
	return s
}

// reference returns the private account reference and saved window count.
func (r *agyReplay) reference() (correlation, key string, windows bool) {
	r.Helper()
	if err := r.root.Core().DB.QueryRowContext(r.Context(), `SELECT COALESCE(max(baseline_correlation),''),COALESCE(max(baseline_key_id),''),
		COALESCE(max(suspended_windows IS NOT NULL),0) FROM quota_display_state WHERE client='antigravity'`).Scan(&correlation, &key, &windows); err != nil {
		r.Fatal(err)
	}
	return
}

func (r *agyReplay) check(label string, p RetentionProjection, windows int, confirmed bool) {
	r.Helper()
	if len(p.Windows) != windows || p.Confirmed != confirmed {
		r.Fatalf("%s: windows=%d confirmed=%v withdrawn=%v paused=%v failed=%v, want %d %v", label,
			len(p.Windows), p.Confirmed, p.Withdrawn, p.Paused, p.Failed, windows, confirmed)
	}
}

func (r *agyReplay) kindsAre(label string, want ...string) {
	r.Helper()
	if got := r.kinds(); !slices.Equal(got, want) {
		r.Fatalf("%s: evidence = %v, want %v", label, got, want)
	}
}

// warm signs all four windows in for account A.
func (r *agyReplay) warm() map[string]replayRow {
	r.Helper()
	r.frame(time.Second, replayAccountA, allBuckets(0.5)) // opens the gate
	r.frame(time.Second, replayAccountA, map[string]string{
		"gemini-5h": fraction(0.5), "gemini-weekly": fraction(1), "3p-5h": `"remaining_amount":7`, "3p-weekly": fraction(0.2),
	})
	p := r.read(0)
	r.check("warm", p, 4, true)
	r.kindsAre("warm", "direct", "direct", "direct", "direct")
	return replayRows(p)
}

func TestAntigravityQuotaStabilityReplay(t *testing.T) {
	r := newAgyReplay(t)
	interval := r.s.Interval
	r.check("cold", r.read(0), 0, false)
	first := r.warm()
	if zero, unknown := first[bucketKey("gemini-weekly")], first[bucketKey("3p-5h")]; !zero.known || zero.used != 0 || unknown.known {
		t.Fatalf("a real zero and a missing percentage read alike: %+v %+v", zero, unknown)
	}
	for key, row := range first {
		if !row.due.Equal(r.now.Add(interval)) {
			t.Fatalf("%s plan = %s, want one interval after %s", key, row.due, r.now)
		}
	}

	// The official usage reading names no account.
	r.usage(0.4)
	r.cycle(time.Minute, TriggerManual, "", "/quota")
	p := r.read(0)
	r.check("usage", p, 4, false)
	r.kindsAre("usage", "inherited", "inherited", "inherited", "inherited")
	for _, w := range p.Windows {
		if w.Confirmed || !w.Reading.ObservedAt.Equal(*r.now) || w.Reading.AccountEvidence != 1 {
			t.Fatalf("usage window %+v %+v", w, w.Reading)
		}
	}
	r.frame(time.Second, replayAccountA, allBuckets(0.4))
	before := r.read(0)
	r.check("named again", before, 4, true)

	// Identity expiry removes the name only.
	r.check("identity limit", r.read(2*interval), 4, true)
	expired := r.read(2*interval + 1)
	r.check("identity expired", expired, 4, false)
	if got, want := replayRows(expired), replayRows(before); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("expiry changed readings: %v, want %v", got, want)
	}

	// Partial frames without an account, after the identity expired. They move
	// the planned read, so siblings with a plan still open follow it.
	stale := *r.now
	r.frame(2*interval-time.Second, "", map[string]string{"gemini-5h": fraction(0.3)})
	r.kindsAre("partial inside the identity", "inherited", "direct", "direct", "direct")
	for key, row := range replayRows(r.read(0)) {
		if !row.due.Equal(r.now.Add(interval)) {
			t.Fatalf("%s plan did not follow the deferred read: %s", key, row.due)
		}
	}
	r.frame(2*time.Second, "", map[string]string{"gemini-5h": fraction(0.3)})
	r.kindsAre("partial after expiry", "anonymous", "direct", "direct", "direct")
	for range 3 {
		r.frame(interval/2, "", map[string]string{"gemini-5h": fraction(0.3)})
	}
	p = r.read(0)
	r.check("partial", p, 4, false)
	for _, w := range p.Windows {
		want := stale
		if w.Key == bucketKey("gemini-5h") {
			want = *r.now
		}
		if !w.Reading.ObservedAt.Equal(want) || w.Retained || w.Expired || w.Confirmed {
			t.Fatalf("healthy partial update: %+v %+v, want read at %s", w, w.Reading, want)
		}
	}

	// A failed read keeps every number and its time.
	partial := replayRows(p)
	r.probe.quotaReason = ReasonParseFailed
	r.cycle(interval+time.Second, TriggerBackground, ReasonParseFailed, "usage --json")
	r.probe.quotaReason = ""
	p = r.read(0)
	r.check("failed", p, 4, false)
	if !p.Failed || p.Partial || !p.FailureAt.Equal(*r.now) || fmt.Sprint(replayRows(p)) != fmt.Sprint(partial) {
		t.Fatalf("failure: %+v", p)
	}
	r.frame(time.Second, "", map[string]string{"gemini-5h": fraction(0.2)})
	p = r.read(0)
	if !p.Failed || !p.Partial {
		t.Fatalf("one recovered window: %+v", p)
	}
	for _, w := range p.Windows {
		if w.Retained == (w.Key == bucketKey("gemini-5h")) {
			t.Fatalf("last-reading label %+v", w)
		}
	}
	r.usage(0.1)
	r.cycle(interval+time.Second, TriggerBackground, "", "usage --json")
	p = r.read(0)
	r.check("recovered", p, 4, false)
	if p.Failed || p.Partial {
		t.Fatalf("full recovery: %+v", p)
	}

	// A plan missed by a whole round stays missed until its own window is read.
	r.frame(2*interval, "", map[string]string{"gemini-5h": fraction(0.1)})
	for _, w := range r.read(0).Windows {
		if w.Expired == (w.Key == bucketKey("gemini-5h")) {
			t.Fatalf("missed round %+v", w)
		}
	}

	// An interrupted query changes nothing.
	kept, generation := replayRows(r.read(0)), r.state().Generation
	ctx, cancel := context.WithCancel(refreshContext(t))
	defer cancel()
	r.probe.beforeQuotaReply = cancel
	*r.now = r.now.Add(interval + time.Second)
	lock, err := store.AcquireQuotaRefreshLock(t.Context(), r.root.Root(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = r.s.RunRefreshWithGuards(ctx, r.root, lock, TriggerBackground, map[Client]Reason{ClientAntigravity: ""}); err != nil {
		t.Fatal(err)
	}
	if err = lock.Release(); err != nil {
		t.Fatal(err)
	}
	r.probe.beforeQuotaReply = nil
	if got := r.state().Generation; got != generation || generation != 0 || fmt.Sprint(replayRows(r.read(0))) != fmt.Sprint(kept) {
		t.Fatalf("interruption: generation %d, want %d", got, generation)
	}

	// A proven other account withdraws the earlier generation as a whole.
	late := r.entry(time.Second)
	r.frame(time.Second, replayAccountB, allBuckets(0.9))
	p = r.read(0)
	r.check("switched", p, 0, false)
	if !p.Withdrawn || r.state().Generation != 1 {
		t.Fatalf("switch: %+v", p)
	}
	r.send(late, replayAccountA, allBuckets(0.5))
	r.check("late frame", r.read(0), 0, false)
	r.frame(time.Second, replayAccountB, map[string]string{"gemini-5h": fraction(0.9)})
	r.send(late, replayAccountA, allBuckets(0.5))
	p = r.read(0)
	r.check("successor", p, 1, true)

	r.probe.quotaReason = ReasonSignedOut
	r.cycle(interval+time.Second, TriggerBackground, ReasonSignedOut, "usage --json")
	if p = r.read(0); !p.Withdrawn || len(p.Windows) != 0 {
		t.Fatalf("signed out: %+v", p)
	}
}

func TestAntigravityRouteResume(t *testing.T) {
	t.Run("unknown", func(t *testing.T) {
		r := newAgyReplay(t)
		r.warm()
		want := replayRows(r.read(0))
		r.route(`{"modelProvider":"unregistered"}`)
		r.usage(0.1)
		r.cycle(r.s.Interval+time.Second, TriggerBackground, ReasonRouteUnknown)
		r.cycle(time.Second, TriggerManual, ReasonRouteUnknown)
		r.frame(time.Second, replayAccountB, allBuckets(0.9))
		if got := r.read(0); got.Paused || got.Withdrawn || fmt.Sprint(replayRows(got)) != fmt.Sprint(want) || r.state().Generation != 0 {
			t.Fatalf("unknown route: %+v", got)
		}
		r.route(personalRoute)
		r.cycle(time.Second, TriggerBackground, "", "usage --json")
	})

	for _, resume := range []string{"refresh", "statusline"} {
		t.Run(resume, func(t *testing.T) {
			r := newAgyReplay(t)
			r.warm()
			reset := r.now.Add(5 * time.Hour).Truncate(time.Second)
			r.frame(time.Second, replayAccountA, map[string]string{"3p-weekly": fmt.Sprintf(`"remaining_fraction":0.05,"reset_time":%q`, reset.Format(time.RFC3339))})
			before := r.read(0)
			want := replayRows(before)
			account := r.state().baseline
			due := func() int {
				t.Helper()
				alerts, err := readQuota(r.root.Core().DB, t.Context(), func(q *SnapshotReader) ([]DueAlert, error) {
					return q.dueAlerts(t.Context(), map[Client]bool{ClientAntigravity: true}, AlertConfig{Enabled: true, Thresholds: []float64{80}}, *r.now)
				})
				if err != nil {
					t.Fatal(err)
				}
				return len(alerts)
			}
			if due() != 1 {
				t.Fatal("fixture window raises no alert")
			}
			// Pausing twice keeps the same account reference and readings.
			for _, route := range []string{geminiRoute, `{"gcp":{"project":"synthetic"}}`} {
				reason := ReasonNonSubscription
				if route != geminiRoute {
					reason = ReasonRouteConflict
				}
				r.route(route)
				r.cycle(time.Second, TriggerBackground, reason)
				r.cycle(r.s.Interval+time.Second, TriggerManual, reason)
				p := r.read(0)
				r.check("paused", p, 0, false)
				if !p.Paused || p.Withdrawn || r.state().identity != "" {
					t.Fatalf("paused: %+v", p)
				}
				if correlation, key, windows := r.reference(); correlation != account.correlation || key != account.keyID || !windows {
					t.Fatal("pause lost its private account reference")
				}
				r.route(personalRoute)
				if resume == "refresh" {
					r.cycle(time.Second, TriggerLocalOnly, "")
				} else {
					// Opens the gate only. It writes no window of its own.
					r.frame(time.Second, replayAccountA, allBuckets(0.9))
				}
				p = r.read(0)
				r.check("resumed", p, 4, false)
				if p.Paused || p.Withdrawn || p.Failed || fmt.Sprint(replayRows(p)) != fmt.Sprint(want) {
					t.Fatalf("resumed: %+v, want %v", replayRows(p), want)
				}
				if due() != 0 {
					t.Fatal("a saved reading raised an alert")
				}
			}
			// The same account signs its restored readings again.
			for range 2 {
				r.frame(time.Second, replayAccountA, map[string]string{"3p-weekly": fmt.Sprintf(`"remaining_fraction":0.04,"reset_time":%q`, reset.Format(time.RFC3339))})
			}
			p := r.read(0)
			r.check("same account", p, 4, true)
			got := replayRows(p)
			for _, name := range replayBuckets[:3] {
				if !got[bucketKey(name)].at.Equal(want[bucketKey(name)].at) {
					t.Fatalf("%s lost its reading time", name)
				}
			}
			if due() != 1 {
				t.Fatal("a new reading raised no alert")
			}
		})
	}

	// Sampling, alerts and the planned read work from admitted observations. A
	// saved reading is neither a baseline nor fresh.
	t.Run("saved reading is no baseline", func(t *testing.T) {
		r := newAgyReplay(t)
		window := &r.probe.reading.Windows[0]
		window.UsedPercent = 90
		r.cycle(time.Second, TriggerManual, "", "/quota", "/credits")
		r.route(geminiRoute)
		r.cycle(time.Second, TriggerLocalOnly, ReasonNonSubscription)
		r.route(personalRoute)
		r.cycle(time.Second, TriggerLocalOnly, "")
		r.check("resumed", r.read(0), 1, false)
		if rows, err := r.root.Store().Windows(t.Context(), ClientAntigravity); err != nil || len(rows) != 0 {
			t.Fatalf("a saved reading is stored as an observation: %+v, %v", rows, err)
		}
		r.command(SampleStart, "selected", MeasurementPendingStart, "")
		window.UsedPercent, window.ResetsAt = 5, window.ResetsAt.Add(5*time.Hour)
		r.cycle(time.Second, TriggerManual, "", "/quota", "/credits")
		row := r.sample(sampleActive)
		if row == nil || row.status != MeasurementActive {
			t.Fatalf("sample = %+v", row)
		}
		endpoint, err := decodeValuationEndpoint(row.startJSON.String)
		if err != nil || len(endpoint.Windows) != 1 || !endpoint.Windows[0].ObservedResetAt.IsZero() {
			t.Fatalf("start endpoint = %+v, %v", endpoint, err)
		}
		alerts, err := readQuota(r.root.Core().DB, t.Context(), func(q *SnapshotReader) ([]DueAlert, error) {
			return q.dueAlerts(t.Context(), map[Client]bool{ClientAntigravity: true}, AlertConfig{Enabled: true, Thresholds: []float64{80}, ResetNotice: true}, *r.now)
		})
		if err != nil || len(alerts) != 0 {
			t.Fatalf("alerts = %+v, %v", alerts, err)
		}
	})
	t.Run("saved reading is not fresh", func(t *testing.T) {
		// The windows are newer than one interval, the last planned read is not.
		r := newAgyReplay(t)
		r.usage(0.5)
		r.cycle(time.Second, TriggerBackground, "", "usage --json")
		r.frame(r.s.Interval-time.Minute, replayAccountA, allBuckets(0.5))
		r.frame(time.Second, replayAccountA, allBuckets(0.5))
		r.cycle(time.Minute, TriggerBackground, "")
		r.route(geminiRoute)
		r.cycle(time.Second, TriggerLocalOnly, ReasonNonSubscription)
		r.route(personalRoute)
		r.cycle(time.Second, TriggerBackground, "", "usage --json")
	})
}

func TestAntigravitySuspendedBaseline(t *testing.T) {
	keyFile := func(r *agyReplay) string { return filepath.Join(r.root.Root(), antigravityIdentityKeyName) }
	replaceKey := func(r *agyReplay) {
		r.Helper()
		if err := os.Remove(keyFile(r)); err != nil {
			r.Fatal(err)
		}
		if err := createIdentityKey(int(r.root.dir.Fd()), antigravityIdentityKeyName); err != nil {
			r.Fatal(err)
		}
	}
	pause := func(r *agyReplay) {
		r.Helper()
		r.route(geminiRoute)
		r.cycle(time.Second, TriggerLocalOnly, ReasonNonSubscription)
	}
	resume := func(r *agyReplay) {
		r.Helper()
		r.route(personalRoute)
		r.cycle(time.Second, TriggerLocalOnly, "")
	}
	withdrawn := func(r *agyReplay, reason ContextInvalidation) {
		r.Helper()
		p := r.read(0)
		r.check("withdrawn", p, 0, false)
		if correlation, key, windows := r.reference(); !p.Withdrawn || p.Paused || r.state().Invalidation != reason || correlation != "" || key != "" || windows {
			r.Fatalf("%s: %+v, state %+v, saved %v", reason, p, r.state().ClaudeContext, windows)
		}
	}
	for _, name := range []string{"refresh", "statusline", "after usage"} {
		t.Run("other account "+name, func(t *testing.T) {
			r := newAgyReplay(t)
			r.warm()
			pause(r)
			switch name {
			case "refresh":
				resume(r)
			case "statusline":
				r.route(personalRoute)
			case "after usage":
				resume(r)
				r.usage(0.7)
				r.cycle(r.s.Interval+time.Second, TriggerBackground, "", "usage --json")
				r.check("usage", r.read(0), 4, false)
			}
			// The very first comparable frame is compared with the paused one.
			r.frame(time.Second, replayAccountB, allBuckets(0.9))
			withdrawn(r, InvalidatedContextChanged)
			r.frame(time.Second, replayAccountB, map[string]string{"gemini-5h": fraction(0.9)})
			r.check("successor", r.read(0), 1, true)
			resume(r)
			r.check("no revival", r.read(0), 1, true)
		})
	}
	t.Run("other account reading", func(t *testing.T) {
		r := newAgyReplay(t)
		r.warm()
		pause(r)
		r.route(personalRoute)
		r.usage(0.7)
		r.probe.reading.Email, r.probe.reading.Windows = replayAccountB, r.probe.reading.Windows[:1]
		r.cycle(r.s.Interval+time.Second, TriggerBackground, "", "usage --json")
		p := r.read(0)
		r.check("reading of another account", p, 1, true)
		if _, _, windows := r.reference(); windows || r.state().Generation != 2 {
			t.Fatalf("saved=%v generation=%d", windows, r.state().Generation)
		}
	})
	t.Run("key replaced while paused", func(t *testing.T) {
		r := newAgyReplay(t)
		r.warm()
		pause(r)
		replaceKey(r)
		if p := r.read(0); !p.Withdrawn || p.Paused || p.KeyState != KeyReplaced {
			t.Fatalf("reader before the writer: %+v", p)
		}
		r.cycle(time.Second, TriggerLocalOnly, ReasonNonSubscription)
		withdrawn(r, InvalidatedIdentityKeyReset)
		// Losing the new key afterwards proves nothing and restores nothing.
		if err := os.Remove(keyFile(r)); err != nil {
			t.Fatal(err)
		}
		resume(r)
		withdrawn(r, InvalidatedIdentityKeyReset)
	})
	t.Run("key replaced before the first frame", func(t *testing.T) {
		r := newAgyReplay(t)
		r.warm()
		pause(r)
		replaceKey(r)
		r.route(personalRoute)
		r.frame(time.Second, replayAccountA, allBuckets(0.9))
		withdrawn(r, InvalidatedIdentityKeyReset)
	})
	t.Run("key unavailable", func(t *testing.T) {
		r := newAgyReplay(t)
		r.warm()
		want := replayRows(r.read(0))
		pause(r)
		if err := os.Rename(keyFile(r), keyFile(r)+".fixture"); err != nil {
			t.Fatal(err)
		}
		resume(r)
		p := r.read(0)
		r.check("not comparable", p, 4, false)
		if _, key, windows := r.reference(); p.KeyState != KeyUnknown || key == "" || !windows || fmt.Sprint(replayRows(p)) != fmt.Sprint(want) {
			t.Fatalf("not comparable: %+v", p)
		}
		if err := os.Rename(keyFile(r)+".fixture", keyFile(r)); err != nil {
			t.Fatal(err)
		}
		r.frame(time.Second, replayAccountB, allBuckets(0.9))
		withdrawn(r, InvalidatedContextChanged)
	})
	t.Run("stored before the upgrade", func(t *testing.T) {
		r := newAgyReplay(t)
		r.warm()
		r.exec(`UPDATE quota_windows_v2 SET presentation_evidence=NULL,expected_update_at=NULL,effective_interval_seconds=NULL`)
		want := replayRows(r.read(0))
		pause(r)
		resume(r)
		p := r.read(0)
		r.check("resumed", p, 4, false)
		if fmt.Sprint(replayRows(p)) != fmt.Sprint(want) {
			t.Fatalf("resumed: %v, want %v", replayRows(p), want)
		}
	})
	t.Run("interval changed while paused", func(t *testing.T) {
		for _, tc := range []struct {
			from, to, wait time.Duration
			atResume       bool
			missed         bool
		}{
			{5 * time.Minute, 15 * time.Minute, time.Minute, false, false},
			// The new plan would already be due, so it starts when it applies.
			{30 * time.Minute, 5 * time.Minute, 12 * time.Minute, true, false},
			// A plan already missed by a whole round is not revived.
			{5 * time.Minute, 15 * time.Minute, 12 * time.Minute, false, true},
		} {
			r := newAgyReplay(t)
			set := func(interval time.Duration) {
				t.Helper()
				settings, err := LoadSettings(t.Context(), r.root.Core())
				if err != nil {
					t.Fatal(err)
				}
				settings.ProbeInterval = interval
				if err = SaveSettings(t.Context(), r.root.Core(), settings); err != nil {
					t.Fatal(err)
				}
			}
			set(tc.from)
			r.warm()
			read := *r.now
			pause(r)
			set(tc.to)
			*r.now = r.now.Add(tc.wait)
			resume(r)
			want, interval := read.Add(tc.to), tc.to
			if tc.atResume {
				want = *r.now
			}
			if tc.missed {
				want, interval = read.Add(tc.from), tc.from
			}
			// Later cycles leave the plan alone.
			r.cycle(time.Minute, TriggerLocalOnly, "")
			p := r.read(0)
			r.check("resumed", p, 4, false)
			for _, w := range p.Windows {
				if w.Interval != interval || !w.ExpectedUpdateAt.Equal(want) {
					t.Fatalf("plan = %s every %s, want %s every %s", w.ExpectedUpdateAt, w.Interval, want, interval)
				}
			}
		}
	})
	t.Run("known key unavailable", func(t *testing.T) {
		r := newAgyReplay(t)
		r.warm()
		want := replayRows(r.read(0))
		pause(r)
		if err := os.Rename(keyFile(r), keyFile(r)+".fixture"); err != nil {
			t.Fatal(err)
		}
		resume(r)
		r.usage(0.7)
		r.cycle(r.s.Interval+time.Second, TriggerBackground, ReasonProbeFailed)
		r.cycle(time.Second, TriggerManual, ReasonProbeFailed)
		p := r.read(0)
		r.check("kept", p, 4, false)
		if fmt.Sprint(replayRows(p)) != fmt.Sprint(want) {
			t.Fatalf("kept: %v, want %v", replayRows(p), want)
		}
		if err := os.Rename(keyFile(r)+".fixture", keyFile(r)); err != nil {
			t.Fatal(err)
		}
		r.cycle(time.Second, TriggerBackground, "", "usage --json")
		r.cycle(time.Second, TriggerManual, "", "/quota")
	})
	t.Run("first binding", func(t *testing.T) {
		r := newAgyReplay(t)
		r.usage(0.7)
		r.cycle(time.Second, TriggerBackground, "", "usage --json")
		r.cycle(time.Second, TriggerManual, "", "/quota")
		if _, err := os.Stat(keyFile(r)); !os.IsNotExist(err) {
			t.Fatalf("fixture already has a key: %v", err)
		}
		// Readings that never had an account do not hold later reads back.
		pause(r)
		resume(r)
		r.cycle(r.s.Interval+time.Second, TriggerBackground, "", "usage --json")
	})
	t.Run("saved again with newer windows", func(t *testing.T) {
		r := newAgyReplay(t)
		want := r.warm()
		pause(r)
		resume(r)
		first := bucketKey("gemini-5h")
		r.usage(0.75)
		r.probe.reading.Windows = append(r.probe.reading.Windows[:1], Observation{WindowKey: bucketKey("3p-weekly"), Disabled: true})
		r.cycle(r.s.Interval+time.Second, TriggerBackground, "", "usage --json")
		row := want[first]
		row.at, row.used = *r.now, 25
		want[first] = row
		delete(want, bucketKey("3p-weekly"))
		same := func(label string) {
			t.Helper()
			p := r.read(0)
			r.check(label, p, 3, false)
			for key, got := range replayRows(p) {
				if w := want[key]; !got.at.Equal(w.at) || got.used != w.used || got.known != w.known {
					t.Fatalf("%s: %s = %+v, want %+v", label, key, got, w)
				}
			}
		}
		same("partly replaced")
		pause(r)
		resume(r)
		same("saved again")
		r.frame(time.Second, replayAccountB, allBuckets(0.9))
		withdrawn(r, InvalidatedContextChanged)
	})
	t.Run("failure and recovery after the return", func(t *testing.T) {
		r := newAgyReplay(t)
		r.warm()
		pause(r)
		resume(r)
		r.probe.quotaReason = ReasonProbeFailed
		r.cycle(r.s.Interval+time.Second, TriggerBackground, ReasonProbeFailed, "usage --json")
		r.probe.quotaReason = ""
		p := r.read(0)
		r.check("failed", p, 4, false)
		if !p.Failed || p.Partial || !p.FailureAt.Equal(*r.now) {
			t.Fatalf("failed: %+v", p)
		}
		r.frame(3*time.Second, replayAccountA, allBuckets(0.5)) // opens the gate
		r.frame(time.Second, replayAccountA, map[string]string{"gemini-5h": fraction(0.5)})
		p = r.read(0)
		r.check("one window back", p, 4, true)
		for _, w := range p.Windows {
			if !p.Partial || w.Retained == (w.Key == bucketKey("gemini-5h")) || !w.ExpectedUpdateAt.Equal(r.now.Add(r.s.Interval)) {
				t.Fatalf("one window back: %+v", w)
			}
		}
		r.frame(time.Second, replayAccountA, allBuckets(0.5))
		if p = r.read(0); p.Failed || len(p.Windows) != 4 {
			t.Fatalf("all back: %+v", p)
		}
	})
	for _, tc := range []struct {
		name                string
		statusline, partial bool
	}{{"refresh", false, false}, {"statusline", true, false}, {"partial", false, true}} {
		t.Run("route unreadable after the return "+tc.name, func(t *testing.T) {
			r := newAgyReplay(t)
			r.warm()
			unreadable := func() {
				r.route(`{"modelProvider":`)
				r.cycle(time.Second, TriggerLocalOnly, ReasonRouteUnknown)
			}
			paused := func(label string) {
				t.Helper()
				if p := r.read(0); !p.Paused || p.Withdrawn || len(p.Windows) != 0 {
					t.Fatalf("%s: %+v", label, p)
				}
			}
			// Nothing has confirmed the return yet.
			pause(r)
			unreadable()
			paused("never confirmed")
			if tc.statusline {
				r.route(personalRoute)
				r.frame(time.Second, replayAccountA, allBuckets(0.5)) // opens the gate only
			} else {
				resume(r)
			}
			r.usage(0.75)
			if tc.partial {
				all := r.probe.reading.Windows
				r.probe.reading.Windows = all[:1]
				r.cycle(r.s.Interval+time.Second, TriggerBackground, "", "usage --json")
				r.probe.reading.Windows = all
			}
			before := r.read(0)
			r.check("resumed", before, 4, false)
			for _, raw := range []string{`{"modelProvider":`, `{"modelProvider":"unregistered"}`} {
				r.route(raw)
				r.cycle(time.Second, TriggerLocalOnly, ReasonRouteUnknown)
				r.cycle(2*r.s.Interval, TriggerBackground, ReasonRouteUnknown)
				r.cycle(time.Second, TriggerManual, ReasonRouteUnknown)
				r.frame(time.Second, replayAccountB, allBuckets(0.9))
				p := r.read(0)
				r.check(raw, p, 4, false)
				if p.Paused || p.Withdrawn || fmt.Sprint(replayRows(p)) != fmt.Sprint(replayRows(before)) {
					t.Fatalf("%s: %v, want %v", raw, replayRows(p), replayRows(before))
				}
			}
			resume(r)
			r.check("readable again", r.read(0), 4, false)
			// Another route is proven, so the return is no longer confirmed.
			unreadable()
			pause(r)
			paused("paused again")
			unreadable()
			paused("unreadable while paused")
			resume(r)
			r.check("second return", r.read(0), 4, false)
			unreadable()
			replaceKey(r)
			r.cycle(time.Second, TriggerLocalOnly, ReasonRouteUnknown)
			withdrawn(r, InvalidatedIdentityKeyReset)
		})
	}
	t.Run("window order", func(t *testing.T) {
		order := func(windows []Window) (out []string) {
			for _, w := range windows {
				name := w.Label
				if w.Disabled {
					name += " disabled"
				}
				out = append(out, name)
			}
			return
		}
		var want []string
		for _, paused := range []bool{false, true} {
			r := newAgyReplay(t)
			var got []string
			step := func(names ...string) {
				t.Helper()
				if len(names) > 0 {
					r.probe.reading = AntigravityQuotaReading{}
					for _, name := range names {
						key, disabled := strings.CutSuffix(name, " disabled")
						r.probe.reading.Windows = append(r.probe.reading.Windows, Observation{WindowKey: bucketKey(key), Label: key,
							WindowMinutesReason: ReasonNotReported, UsedPercentKnown: !disabled, UsedPercent: 25, Disabled: disabled})
					}
					r.cycle(time.Second, TriggerManual, "", "/quota")
				}
				var windows []Window
				for _, w := range r.read(0).Windows {
					windows = append(windows, *w.Reading)
				}
				got = append(got, fmt.Sprint(order(windows)))
			}
			step(replayBuckets...)
			if paused {
				pause(r)
				resume(r)
			}
			step()
			step("3p-weekly") // the last one alone
			if got[1] != fmt.Sprint(replayBuckets) || got[2] != got[1] {
				t.Fatalf("paused=%v: order = %v", paused, got)
			}
			if paused {
				rows, err := r.root.Store().Windows(t.Context(), ClientAntigravity)
				if err != nil || fmt.Sprint(order(rows)) != "[3p-weekly]" || rows[0].VendorOrder != 0 {
					t.Fatalf("stored windows = %+v, %v", rows, err)
				}
			}
			step("gemini-weekly")
			step("3p-weekly", "gemini-5h")          // swaps their slots
			step("added", "3p-5h")                  // takes the slot, the other goes last
			step("gemini-weekly disabled", "added") // keeps a slot without a figure
			if paused {
				pause(r)
				resume(r)
			}
			step()
			if want == nil {
				want = got
			} else if !slices.Equal(got, want) {
				t.Fatalf("order after a return:\n%v\nwant\n%v", got, want)
			}
		}
	})
	pauseAndReturn := func(r *agyReplay) {
		r.Helper()
		pause(r)
		resume(r)
		r.frame(time.Second, replayAccountA, nil) // reopens the capture only
	}
	for _, tc := range []struct {
		name         string
		first, again int // route returns before and after the disabling frame
	}{{"same pause", 1, 0}, {"second pause", 1, 1}, {"repeated pauses", 1, 3}, {"disabled before the first pause", 0, 1}} {
		t.Run("re-enabled window order "+tc.name, func(t *testing.T) {
			for _, disabled := range [][]int{{1}, {0}, {3}, {0, 2}, {1, 2, 3}, {0, 1, 2, 3}} {
				r := newAgyReplay(t)
				r.warm()
				for range tc.first {
					pauseAndReturn(r)
				}
				hidden := map[string]bool{}
				buckets := map[string]string{}
				for _, i := range disabled {
					hidden[replayBuckets[i]], buckets[replayBuckets[i]] = true, `"disabled":true`
				}
				for _, name := range replayBuckets {
					if !hidden[name] {
						buckets[name] = fraction(0.7)
						break
					}
				}
				check := func(label string) RetentionProjection {
					t.Helper()
					var want, got []string
					for _, name := range replayBuckets {
						if !hidden[name] {
							want = append(want, bucketKey(name))
						}
					}
					p := r.read(0)
					for _, w := range p.Windows {
						got = append(got, w.Key)
					}
					if !slices.Equal(got, want) {
						t.Fatalf("disabled %v, %s: order = %v, want %v", disabled, label, got, want)
					}
					return p
				}
				r.frame(time.Second, replayAccountA, buckets)
				check("disabled")
				for range tc.again {
					pauseAndReturn(r)
					// Slots alone are no reading to bring back or compare with.
					if p := check("returned"); p.Paused != (len(hidden) == 4) || r.state().resuming == p.Paused {
						t.Fatalf("disabled %v returned: %+v", disabled, p)
					}
				}
				for _, i := range slices.Backward(disabled) {
					name := replayBuckets[i]
					r.frame(time.Second, replayAccountA, map[string]string{name: fraction(0.25)})
					delete(hidden, name)
					for _, w := range check(name + " enabled").Windows {
						if w.Key == bucketKey(name) && (w.Reading.UsedPercent != 75 || !w.Reading.ObservedAt.Equal(*r.now)) {
							t.Fatalf("%s returned with an old reading: %+v", name, w.Reading)
						}
					}
				}
			}
		})
	}
	t.Run("disabled window after a failure", func(t *testing.T) {
		r := newAgyReplay(t)
		r.warm()
		r.frame(time.Second, replayAccountA, map[string]string{"gemini-weekly": `"disabled":true`, "gemini-5h": fraction(0.5)})
		pause(r)
		var raw string
		if err := r.root.Core().DB.QueryRowContext(t.Context(), `SELECT j.value FROM quota_display_state d,json_each(d.suspended_windows) j
			WHERE d.client='antigravity' AND json_extract(j.value,'$.Window.WindowKey')=?`, bucketKey("gemini-weekly")).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var slot suspendedWindow
		if err := json.Unmarshal([]byte(raw), &slot); err != nil || slot != (suspendedWindow{Window: Window{WindowKey: bucketKey("gemini-weekly"), Disabled: true}}) {
			t.Fatalf("disabled slot carries a reading: %s, %v", raw, err)
		}
		resume(r)
		r.probe.quotaReason = ReasonProbeFailed
		r.cycle(r.s.Interval+time.Second, TriggerManual, ReasonProbeFailed, "/quota")
		r.probe.quotaReason = ""
		if p := r.read(0); !p.Failed || len(p.Windows) != 3 {
			t.Fatalf("failed: %+v", p)
		}
		r.usage(0.75)
		r.probe.reading.Windows = slices.Delete(r.probe.reading.Windows, 1, 2)
		r.cycle(time.Second, TriggerManual, "", "/quota")
		if p := r.read(0); p.Failed || p.Partial || len(p.Windows) != 3 {
			t.Fatalf("the disabled window holds the failure: %+v", p)
		}
	})
	for _, name := range []string{"clocked", "unclassified", "no boot stamp"} {
		t.Run("failure before the first reading "+name, func(t *testing.T) {
			for _, paused := range []bool{false, true} {
				r := newAgyReplay(t)
				r.warm()
				if name == "unclassified" {
					r.exec(`UPDATE quota_windows_v2 SET presentation_evidence=NULL,expected_update_at=NULL,effective_interval_seconds=NULL`)
				}
				if paused {
					pause(r)
					resume(r)
				}
				failing := r.s
				if name == "no boot stamp" {
					failing.QuotaBootStamp = func() *BootStamp { return nil }
				}
				healthy := r.s
				r.s, r.probe.quotaReason = failing, ReasonProbeFailed
				r.cycle(r.s.Interval+time.Second, TriggerManual, ReasonProbeFailed, "/quota")
				r.s, r.probe.quotaReason = healthy, ""
				failedAt := *r.now
				if p := r.read(0); !p.Failed || p.Partial || !p.FailureAt.Equal(failedAt) || len(p.Windows) != 4 {
					t.Fatalf("paused=%v failed: %+v", paused, p)
				}
				r.usage(0.75)
				all := r.probe.reading.Windows
				r.probe.reading.Windows = all[:1]
				r.cycle(time.Second, TriggerManual, "", "/quota")
				p := r.read(0)
				if !p.Failed || p.Partial != (name != "no boot stamp") || !p.FailureAt.Equal(failedAt) || len(p.Windows) != 4 {
					t.Fatalf("paused=%v one window back: %+v", paused, p)
				}
				r.probe.reading.Windows = all
				r.cycle(500*time.Millisecond, TriggerManual, "", "/quota")
				if p = r.read(0); p.Failed != (name == "no boot stamp") || len(p.Windows) != 4 {
					t.Fatalf("paused=%v back within two seconds: %+v", paused, p)
				}
				r.cycle(time.Second, TriggerManual, "", "/quota")
				if p = r.read(0); p.Failed || p.Partial || len(p.Windows) != 4 {
					t.Fatalf("paused=%v all back: %+v", paused, p)
				}
			}
		})
	}
	t.Run("no account to compare", func(t *testing.T) {
		r := newAgyReplay(t)
		r.usage(0.7)
		r.cycle(time.Second, TriggerManual, "", "/quota")
		r.kindsAre("anonymous", "anonymous", "anonymous", "anonymous", "anonymous")
		pause(r)
		resume(r)
		r.check("resumed", r.read(0), 4, false)
		for range 2 {
			r.frame(time.Second, replayAccountA, map[string]string{"gemini-5h": fraction(0.9)})
		}
		p := r.read(0)
		r.check("first account", p, 4, false)
		for _, w := range p.Windows {
			if w.Confirmed != (w.Key == bucketKey("gemini-5h")) {
				t.Fatalf("the first account signed a reading it did not make: %+v", w)
			}
		}
	})
}

func TestAntigravityDisabledWindowRecovery(t *testing.T) {
	r := newAgyReplay(t)
	r.warm()
	const off = "3p-weekly"
	shown := func(p RetentionProjection) bool {
		return slices.ContainsFunc(p.Windows, func(w WindowPresentation) bool { return w.Key == bucketKey(off) })
	}
	disabled := func(remaining float64) map[string]string {
		out := allBuckets(remaining)
		out[off] = `"disabled":true,"remaining_fraction":0.2`
		return out
	}
	older := r.entry(time.Second)
	r.frame(time.Second, replayAccountA, disabled(0.4))
	p := r.read(0)
	r.check("disabled", p, 3, true)
	if shown(p) || p.Failed {
		t.Fatalf("disabled window stayed: %+v", p)
	}
	r.send(older, replayAccountA, allBuckets(0.5))
	r.check("older frame", r.read(0), 3, true)

	// It takes no part in a failure or its recovery.
	r.probe.quotaReason = ReasonProbeFailed
	r.cycle(r.s.Interval+time.Second, TriggerBackground, ReasonProbeFailed, "usage --json")
	r.probe.quotaReason = ""
	if p = r.read(0); !p.Failed || len(p.Windows) != 3 {
		t.Fatalf("failure: %+v", p)
	}
	r.frame(time.Second, replayAccountA, disabled(0.3))
	p = r.read(0)
	r.check("recovered without it", p, 3, true)
	if p.Failed || p.Partial {
		t.Fatalf("a disabled window blocked recovery: %+v", p)
	}
	// Not being mentioned is neither a removal nor a return.
	r.frame(time.Second, replayAccountA, map[string]string{"gemini-5h": fraction(0.3)})
	r.check("not mentioned", r.read(0), 3, true)
	r.frame(time.Second, replayAccountA, map[string]string{off: fraction(0.8)})
	p = r.read(0)
	r.check("usable again", p, 4, true)
	if got := replayRows(p)[bucketKey(off)]; !shown(p) || !got.at.Equal(*r.now) {
		t.Fatalf("later reading: %+v", got)
	}
}
