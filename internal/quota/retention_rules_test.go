package quota

import (
	"context"
	"testing"
	"time"
)

const (
	five = ClaudeWindowFiveHour
	week = ClaudeWindowSevenDay
)

// Every read uses a fresh transaction and only committed evidence.
type retentionRig struct {
	*testing.T
	ctx   context.Context
	s     *Store
	base  time.Time
	cycle RefreshCycle
	start func(time.Duration)
}

func newRetentionRig(t *testing.T) *retentionRig {
	ctx, s, lock, _ := newIdentityStore(t)
	r := &retentionRig{T: t, ctx: ctx, s: s, base: time.Date(2034, 3, 2, 10, 0, 0, 0, time.UTC)}
	r.start = func(d time.Duration) { r.cycle = startIdentityCycle(t, ctx, s, lock, r.base.Add(d)) }
	return r
}

// on gives boot A and boot B unrelated monotonic clocks; B's restarts near 0.
func (r *retentionRig) on(boot string, d time.Duration) ObservationClock {
	mono := d + time.Hour
	if boot == "B" {
		mono = d/1000 + 1
	}
	return ObservationClock{r.base.Add(d), BootStamp{boot, int64(mono)}}
}

func (r *retentionRig) identify(d time.Duration, obs IdentityObservation) {
	r.Helper()
	r.start(d)
	got, err := r.s.ApplyClaudeIdentity(r.ctx, r.cycle, obs, time.Time{}, time.Time{}, func(context.Context, Generation) error { return nil })
	requireQuotaOutcome(r.T, got.Outcome, err, WriteCommitted)
}

func (r *retentionRig) login(d time.Duration) {
	r.Helper()
	r.identify(d, syntheticClaudeIdentity(1, 1))
}

func (r *retentionRig) put(c ObservationClock, kind evidenceKind, seq CycleSeq, keys ...string) {
	r.Helper()
	tx, err := r.s.db.BeginTx(r.ctx, nil)
	if err != nil {
		r.Fatal(err)
	}
	defer tx.Rollback()
	p, err := readRetentionProof(r.ctx, tx, ClientClaude, 5*time.Minute)
	if err != nil {
		r.Fatal(err)
	}
	var evidence *windowEvidence
	if kind != "" {
		evidence = &windowEvidence{kind, c, 5 * time.Minute, p}
	}
	for _, key := range keys {
		o := Observation{Client: ClientClaude, WindowKey: key, ObservedAt: c.Wall, Source: SourceClaudeStatusLine, UsedPercent: 20, WindowMinutes: 300}
		if key != five {
			o.WindowMinutes = 10080
		}
		if ok, _, _, err := writeQuotaWindowWithEvidence(r.ctx, tx, o, 0, seq, evidence); err != nil || !ok {
			r.Fatalf("write %s %v %v", key, ok, err)
		}
	}
	if err := tx.Commit(); err != nil {
		r.Fatal(err)
	}
}

func (r *retentionRig) fail(c ObservationClock) {
	r.Helper()
	got, err := r.s.CommitClaudeUsageFailure(r.ctx, r.cycle, 0, UsageFailure{Trigger: TriggerManual, Reason: ReasonProbeFailed, FailureObservedAt: c.Wall, FailureStamp: c.Stamp})
	requireQuotaOutcome(r.T, got, err, WriteCommitted)
}

func (r *retentionRig) clearFailure() {
	r.Helper()
	if _, err := r.s.db.Exec(`UPDATE quota_envelopes_v2 SET failure='',failure_observed_at='' WHERE client='claude'`); err != nil {
		r.Fatal(err)
	}
}

func (r *retentionRig) read(c ObservationClock) RetentionProjection {
	r.Helper()
	got, err := readQuota(r.s.db, r.ctx, func(q *SnapshotReader) (RetentionProjection, error) {
		return q.DesktopRetention(r.ctx, "", ClientClaude, c, 5*time.Minute)
	})
	if err != nil {
		r.Fatal(err)
	}
	return got
}

func (r *retentionRig) shows(c ObservationClock) map[string]bool {
	r.Helper()
	shown := map[string]bool{}
	for _, w := range r.read(c).Windows {
		shown[w.Key] = w.Reading != nil
	}
	return shown
}

func (r *retentionRig) want(label string, got map[string]bool, five5, week7 bool) {
	r.Helper()
	if got[five] != five5 || got[week] != week7 {
		r.Errorf("%s: five=%v week=%v, want %v %v", label, got[five], got[week], five5, week7)
	}
}

// Rule 1, both directions. Each case fails at +5m on boot A and then writes a
// five-hour frame; want is whether that frame recovers.
func testLaterThanFailure(t *testing.T) {
	const s, m = time.Second, time.Minute
	type rows string
	const evidence, unclassified, none rows = "evidence", "unclassified", "none"
	at := 5 * m
	for _, tc := range []struct {
		name      string
		before    rows
		unstamped bool
		wall      time.Duration // frame time after the failure
		mono      time.Duration // same-boot receipt after the failure
		reboot    bool
		laterSeq  bool
		want      bool
	}{
		{"same boot, received later", evidence, false, s, s, false, false, true},
		{"same boot, received earlier", evidence, false, s, -1, false, false, false},
		{"same boot, received at once", evidence, false, s, 0, false, false, false},
		{"same boot, observed earlier", evidence, false, -s, s, false, false, false},
		{"reboot, observed later", evidence, false, s, 0, true, false, true},
		{"reboot, observed earlier", evidence, false, -s, 0, true, false, false},
		{"stamp on unclassified rows, later", unclassified, false, s, 1, false, false, true},
		{"stamp on unclassified rows, earlier", unclassified, false, s, -1, false, false, false},
		{"reboot, unclassified rows", unclassified, false, s, 0, true, false, true},
		{"no row, beyond the tolerance", none, false, 2*s + 1, 2*s + 1, false, false, true},
		{"no row, within the tolerance", none, false, 2 * s, 2 * s, false, false, false},
		{"no row, later cycle", none, false, s, s, false, true, true},
		{"no row, later cycle observed earlier", none, false, -s, s, false, true, false},
		{"missing stamp, beyond the tolerance", evidence, true, 2*s + 1, 2*s + 1, false, false, true},
		{"missing stamp, within the tolerance", evidence, true, 2 * s, 2 * s, false, false, false},
	} {
		for _, cleared := range []bool{false, true} {
			name := tc.name
			if cleared {
				name += ", failure cleared"
			}
			t.Run(name, func(t *testing.T) {
				r := newRetentionRig(t)
				r.login(0)
				switch tc.before {
				case evidence:
					r.put(r.on("A", 0), directEvidence, 0, five, week)
				case unclassified:
					r.put(r.on("A", 0), "", 0, five, week)
				}
				r.login(at - m)
				failure := r.on("A", at)
				if tc.unstamped {
					failure.Stamp = BootStamp{}
				}
				r.fail(failure)
				frame := r.on("A", at+tc.mono)
				if tc.reboot {
					frame = r.on("B", at+tc.wall)
				}
				frame.Wall = r.base.Add(at + tc.wall)
				var seq CycleSeq
				if tc.laterSeq {
					r.start(at)
					seq = r.cycle.seq
				}
				keys := []string{five}
				if tc.laterSeq {
					// One cycle reports both windows, in one transaction.
					keys = append(keys, week)
				}
				r.put(frame, directEvidence, seq, keys...)
				if cleared {
					r.clearFailure()
				}
				now := frame
				now.Wall, now.Stamp.Mono = now.Wall.Add(m), now.Stamp.Mono+int64(m)
				got := r.read(now)
				r.want("retained", r.shows(now), true, tc.before != none || tc.laterSeq)
				if got.Failed != (!tc.want || !tc.laterSeq) || got.Partial != (tc.want && !tc.laterSeq) {
					t.Fatalf("recovery %+v", got)
				}
				for _, w := range got.Windows {
					if w.Retained != (w.Key == week && got.Partial) {
						t.Fatalf("label %+v", w)
					}
				}
				if !tc.want {
					// The next ordered frame recovers.
					next := now
					next.Wall, next.Stamp.Mono = next.Wall.Add(m), next.Stamp.Mono+int64(m)
					r.login(at + m)
					r.put(next, directEvidence, 0, five, week)
					r.want("next frame", r.shows(next), true, true)
				}
			})
		}
	}
}

// QS-T1-R3-F1. A failure, a restart, then only successes.
func testRebootThenSuccess(t *testing.T) {
	const m = time.Minute
	for _, recovered := range []bool{false, true} {
		r := newRetentionRig(t)
		r.login(0)
		r.put(r.on("A", 0), directEvidence, 0, five, week)
		r.login(5 * m)
		r.fail(r.on("A", 5*m))
		if recovered {
			r.put(r.on("A", 6*m), directEvidence, 0, five, week)
			r.want("recovered on the old boot", r.shows(r.on("A", 7*m)), true, true)
		}
		// The restart alone releases nothing, nor does a renewed login.
		r.login(8 * m)
		r.want("restart only", r.shows(r.on("B", 9*m)), true, true)
		for _, d := range []time.Duration{20 * m, 140 * m, 22 * time.Hour} {
			r.login(d)
			if !recovered {
				r.clearFailure()
			}
			r.put(r.on("B", d+time.Second), directEvidence, 0, five, week)
			got := r.read(r.on("B", d+m))
			if got.Failed || got.Partial || len(got.Windows) != 2 {
				t.Fatalf("recovered=%v +%v: %+v", recovered, d, got)
			}
			r.want("restart then success", r.shows(r.on("B", d+m)), true, true)
		}
	}
}
