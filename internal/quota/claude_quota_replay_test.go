package quota

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

type claudeReplay struct {
	*testing.T
	ctx        context.Context
	s          *Store
	root, home string
	base       time.Time
	lock       *store.Lock
	cycle      RefreshCycle
	identity   ClaudeIdentityResult
	account    IdentityObservation
}

func newClaudeReplay(t *testing.T) *claudeReplay {
	t.Helper()
	useDefaultClaudeConfigDir(t)
	ctx, s, lock, root := newIdentityStore(t)
	r := &claudeReplay{T: t, ctx: ctx, s: s, lock: lock, root: root, home: t.TempDir(), base: time.Date(2034, 3, 2, 10, 0, 0, 0, time.UTC)}
	r.file("fixture")
	r.account = localWindowsFixture(t, r.base, "{}").identity(root, r.base)
	r.account.observedAt = time.Time{}
	if r.account.claude == nil {
		t.Fatal("fixture account unavailable")
	}
	return r
}

func (r *claudeReplay) file(name string) {
	r.Helper()
	raw := `{"oauthAccount":{"emailAddress":"` + name + `@example.test","organizationUuid":"org-fixture","accountUuid":"fixture"}}`
	if err := os.WriteFile(filepath.Join(r.home, ".claude.json"), []byte(raw), 0600); err != nil {
		r.Fatal(err)
	}
}
func (r *claudeReplay) login(d time.Duration, id IdentityObservation) {
	r.Helper()
	r.cycle = startIdentityCycle(r.T, r.ctx, r.s, r.lock, r.base.Add(d))
	var err error
	r.identity, err = r.s.ApplyClaudeIdentity(r.ctx, r.cycle, id, time.Time{}, time.Time{}, func(context.Context, Generation) error { return nil })
	requireQuotaOutcome(r.T, r.identity.Outcome, err, WriteCommitted)
}
func (r *claudeReplay) local(d time.Duration, raw string, mode ClaudeLocalCommitMode, want WriteOutcome) {
	r.Helper()
	local := localWindowsFixture(r.T, r.base.Add(d), raw).localWindows(r.account.claude)
	out, err := r.s.CommitClaudeLocal(r.ctx, r.cycle, r.identity.Generation, local, mode, r.identity, ClaudeUsageSchedule{AttemptedAt: r.cycle.at})
	requireQuotaOutcome(r.T, out, err, want)
}
func (r *claudeReplay) status(d, mono time.Duration, comparison *claudeComparison, keys ...string) {
	r.Helper()
	var windows []Observation
	for _, key := range keys {
		minutes, _ := ClaudeWindowMinutes(key)
		windows = append(windows, Observation{WindowKey: key, WindowMinutes: minutes, UsedPercent: 42})
	}
	out, err := r.s.RecordStatusLineCapture(r.ctx, r.base.Add(d), &BootStamp{Boot: "replay", Mono: int64(mono)}, windows, comparison)
	requireQuotaOutcome(r.T, out, err, WriteCommitted)
}
func (r *claudeReplay) fail(d time.Duration) {
	r.Helper()
	out, err := r.s.CommitClaudeUsageFailure(r.ctx, r.cycle, r.identity.Generation, UsageFailure{Trigger: TriggerManual, Reason: ReasonParseFailed, Detail: DetailMissingLine, FailureObservedAt: r.base.Add(d), FailureStamp: BootStamp{"replay", int64(d)}})
	requireQuotaOutcome(r.T, out, err, WriteCommitted)
}
func (r *claudeReplay) read(d time.Duration, count int, confirmed, failed, partial bool) map[string]WindowPresentation {
	r.Helper()
	clock := ObservationClock{r.base.Add(d), BootStamp{"replay", int64(d)}}
	got, err := readQuota(r.s.db, r.ctx, func(q *SnapshotReader) (RetentionProjection, error) {
		out, err := q.DesktopRetention(r.ctx, r.root, ClientClaude, clock, 5*time.Minute)
		if err == nil {
			err = q.ProjectClaudeDisplay(r.ctx, r.home, r.root, clock, 5*time.Minute, &out)
		}
		return out, err
	})
	if err != nil || len(got.Windows) != count || got.Confirmed != confirmed || got.Failed != failed || got.Partial != partial {
		r.Fatalf("at %v want count=%d confirmed=%v failed=%v partial=%v got %+v err=%v", d, count, confirmed, failed, partial, got, err)
	}
	rows := map[string]WindowPresentation{}
	for _, w := range got.Windows {
		rows[w.Key] = w
		if w.Retained && !partial {
			r.Fatal("spurious last-reading marker", w)
		}
	}
	return rows
}

const replayShared = `{"five_hour":{"utilization":82},"seven_day":{"utilization":21}}`

func TestClaudeQuotaStabilityReplay(t *testing.T) {
	replayClaudeIdentity(t)
	replayClaudeRecovery(t)
	t.Run("firstFileAfterProbe", func(t *testing.T) {
		r := newClaudeReplay(t)
		r.login(0, IdentityObservation{Failure: IdentityIncomparable})
		r.local(0, replayShared, ClaudeLocalUsageSuccess, WriteCommitted)
		rows := r.read(0, 2, false, false, false)
		if rows[five].Interval != 5*time.Minute || rows[week].Reading.AccountEvidence != 0 {
			t.Fatal(rows)
		}
		r.login(time.Minute, r.account)
		r.read(time.Minute, 2, true, false, false)
		r.file("other")
		r.login(2*time.Minute, r.fileIdentity(2*time.Minute))
		r.read(2*time.Minute, 0, false, false, false)
	})
	t.Run("revokedConsent", func(t *testing.T) {
		r := newClaudeReplay(t)
		settings := DefaultSettings()
		settings.ProbeEnabled = true
		settings.StatusLineConsent = true
		if err := saveSettingsWithClock(r.ctx, r.s.core, settings, func() time.Time { return r.base }); err != nil {
			t.Fatal(err)
		}
		r.login(0, r.account)
		r.status(time.Minute, time.Minute, r.account.claude, five)
		settings.StatusLineConsent = false
		if err := saveSettingsWithClock(r.ctx, r.s.core, settings, func() time.Time { return r.base.Add(2 * time.Minute) }); err != nil {
			t.Fatal(err)
		}
		out, err := r.s.RecordStatusLineCapture(r.ctx, r.base.Add(2*time.Minute), &BootStamp{"replay", int64(2 * time.Minute)}, []Observation{{WindowKey: week, UsedPercent: 89}}, r.account.claude)
		requireQuotaOutcome(t, out, err, WriteDropped)
		r.read(2*time.Minute, 1, true, false, false)
	})
	const m = time.Minute
	t.Run("partial", func(t *testing.T) {
		r := newClaudeReplay(t)
		r.read(0, 0, false, false, false)
		r.login(0, r.account)
		r.local(0, replayShared, ClaudeLocalPassive, WriteCommitted)
		r.read(0, 2, true, false, false)
		r.login(m, r.account)
		r.fail(m)
		r.read(m, 2, true, true, false)
		r.status(m, m+1, r.account.claude, five)
		r.read(m, 2, true, true, false)
		r.status(m+1, m, r.account.claude, five)
		r.read(m+1, 2, true, true, false)
		r.status(2*m, 2*m, r.account.claude, five)
		rows := r.read(2*m, 2, true, true, true)
		if !rows[week].Retained || rows[five].Retained || !rows[week].Reading.ObservedAt.Equal(r.base) || rows[week].Reading.UsedPercent != 21 || rows[five].Reading.UsedPercent != 42 {
			t.Fatal(rows)
		}
		r.status(3*m, 3*m, r.account.claude, week)
		r.read(3*m, 2, true, false, false)
		r.fail(90 * time.Second)
		r.read(4*m, 2, true, false, false)
	})
	t.Run("models", func(t *testing.T) {
		r := newClaudeReplay(t)
		r.login(0, r.account)
		r.local(0, `{"five_hour":{"utilization":82},"seven_day":{"utilization":21},"limits":[{"kind":"weekly_scoped","scope":{"model":{"display_name":"Fable"}},"percent":29}]}`, ClaudeLocalPassive, WriteCommitted)
		r.status(m, m, r.account.claude, five)
		r.read(m, 3, true, false, false)
		r.fail(2 * m)
		r.login(3*m, r.account)
		r.local(3*m, `{"five_hour":{"utilization":17},"seven_day":{"utilization":19},"limits":[{"kind":"weekly_scoped","scope":{"model":{"display_name":"Fable"}}}]}`, ClaudeLocalUsageSuccess, WriteCommitted)
		rows := r.read(3*m, 3, true, true, true)
		if !rows["seven_day_model:fable"].Retained {
			t.Fatal(rows)
		}
		r.login(4*m, r.account)
		r.local(4*m, `{"five_hour":{"utilization":17},"seven_day":{"utilization":19},"limits":[]}`, ClaudeLocalPassive, WriteCommitted)
		r.read(4*m, 2, true, false, false)
	})
	t.Run("anonymous", func(t *testing.T) {
		r := newClaudeReplay(t)
		r.login(0, r.account)
		r.local(0, replayShared, ClaudeLocalPassive, WriteCommitted)
		r.status(m, m, nil, five)
		rows := r.read(m, 2, false, false, false)
		if rows[five].Confirmed || !rows[week].Confirmed || rows[five].Reading.UsedPercent != 42 {
			t.Fatal(rows)
		}
		r.login(2*m, r.account)
		r.read(2*m, 2, false, false, false)
		r.fail(2 * m)
		r.login(3*m, r.account)
		out, err := r.s.CommitClaudeUsage(r.ctx, r.cycle, 0, ClaudeProseResult{Windows: []Observation{{WindowKey: five, UsedPercent: 65}, {WindowKey: week, UsedPercent: 12}}}, r.identity)
		requireQuotaOutcome(t, out, err, WriteCommitted)
		rows = r.read(3*m, 2, false, false, false)
		if rows[five].Confirmed || rows[week].Confirmed || rows[week].Reading.Source != SourceClaudeProse {
			t.Fatal(rows)
		}
	})
	for _, idle := range []time.Duration{40 * m, 60 * m} {
		t.Run("idle"+idle.String(), func(t *testing.T) {
			r := newClaudeReplay(t)
			r.login(0, r.account)
			r.local(0, replayShared, ClaudeLocalUsageSuccess, WriteCommitted)
			if _, err := r.s.db.Exec("UPDATE quota_envelopes_v2 SET usage_interval_seconds=? WHERE client='claude'", int(idle/time.Second)); err != nil {
				t.Fatal(err)
			}
			r.login(m, r.account)
			r.local(m, replayShared, ClaudeLocalPassive, WriteCommitted)
			rows := r.read(2*idle, 2, false, false, false)
			if rows[week].Expired || rows[week].Interval != idle {
				t.Fatal(rows[week])
			}
			rows = r.read(m+2*idle, 2, false, false, false)
			if !rows[week].Expired || rows[week].Reading.UsedPercent != 21 {
				t.Fatal(rows)
			}
		})
	}
	t.Run("reset", func(t *testing.T) {
		r := newClaudeReplay(t)
		r.login(0, r.account)
		r.local(0, `{"five_hour":{"utilization":82,"resets_at":"2034-03-02T10:40:00Z"},"seven_day":{"utilization":21}}`, ClaudeLocalPassive, WriteCommitted)
		rows := r.read(40*m, 2, false, false, false)
		if !rows[five].PreviousPeriod || rows[five].Expired || !rows[week].Expired || rows[five].Reading.UsedPercent != 82 {
			t.Fatal(rows)
		}
	})
}

func replayClaudeIdentity(t *testing.T) {
	const m = time.Minute
	t.Run("interrupted", func(t *testing.T) {
		r := newClaudeReplay(t)
		r.login(0, r.account)
		r.local(0, replayShared, ClaudeLocalPassive, WriteCommitted)
		r.status(m, m, r.account.claude, five)
		check := func(at time.Duration, confirmed bool) {
			rows := r.read(at, 2, confirmed, false, false)
			if !rows[five].Reading.ObservedAt.Equal(r.base.Add(m)) || !rows[week].Reading.ObservedAt.Equal(r.base) {
				t.Fatal(rows)
			}
			state, err := r.s.CommittedClaudeContext(r.ctx, r.cycle)
			if err != nil || state.Generation != 0 || state.Gate != CaptureOpenInitial || state.OpenedAt != (BootStamp{}) {
				t.Fatal(state, err)
			}
		}
		check(m, true)
		path := filepath.Join(r.home, ".claude.json")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		check(2*m, false)
		if err := os.WriteFile(path, []byte(`{"oauthAccount":`), 0600); err != nil {
			t.Fatal(err)
		}
		check(3*m, false)
		r.file("fixture")
		check(4*m, true)
		// A canceled comparison has no durable intent. A new reader must use
		// the last committed baseline, with no synthetic generation transition.
		canceled, cancel := context.WithCancel(r.ctx)
		cancel()
		if _, err := readQuota(r.s.db, canceled, func(q *SnapshotReader) (RetentionProjection, error) {
			return q.DesktopRetention(canceled, r.root, ClientClaude, r.onClock(4*m), 5*m)
		}); err == nil {
			t.Fatal("canceled request succeeded")
		}
		// Lose the delivery guard after an attempted account change. The
		// transaction must roll back every private write, including cache vetoes.
		r.cycle = startIdentityCycle(t, r.ctx, r.s, r.lock, r.base.Add(4*m))
		_, err := r.s.ApplyClaudeIdentity(r.ctx, r.cycle, syntheticClaudeIdentity(9, 2), time.Time{}, time.Time{}, func(context.Context, Generation) error { return context.DeadlineExceeded })
		if err == nil {
			t.Fatal("interrupted transition committed")
		}
		r.reopen(4*m, 2, true)
		check(4*m, true)
		r.login(5*m, IdentityObservation{Failure: IdentityProbeFailed})
		check(5*m, false)
		r.login(6*m, r.account)
		check(6*m, true)
		key := filepath.Join(r.root, claudeIdentityKeyName)
		original, err := os.ReadFile(key)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Remove(key); err != nil {
			t.Fatal(err)
		}
		check(7*m, false)
		if _, err = os.Stat(key); !os.IsNotExist(err) {
			t.Fatal("missing key recreated")
		}
		if err = os.WriteFile(key, original, 0600); err != nil {
			t.Fatal(err)
		}
		check(7*m, true)
		original[len(original)-1] ^= 1
		if err = os.WriteFile(key, original, 0600); err != nil {
			t.Fatal(err)
		}
		r.read(8*m, 0, false, false, false)
	})
	t.Run("change", func(t *testing.T) {
		r := newClaudeReplay(t)
		r.login(0, r.account)
		r.local(0, replayShared, ClaudeLocalPassive, WriteCommitted)
		old, oldID := r.cycle, r.identity
		a := r.account
		// A newer request has started in the same generation. The previous
		// request cannot replace its result even with a later source clock.
		r.login(30*time.Second, a)
		late := localWindowsFixture(t, r.base.Add(2*m), replayShared).localWindows(a.claude)
		prior, priorErr := r.s.CommitClaudeLocal(r.ctx, old, 0, late, ClaudeLocalPassive, oldID, ClaudeUsageSchedule{})
		requireQuotaOutcome(t, prior, priorErr, WriteDropped)
		prior, priorErr = r.s.CommitClaudeUsageFailure(r.ctx, old, 0, UsageFailure{Trigger: TriggerManual, Reason: ReasonProbeFailed, FailureObservedAt: r.base.Add(2 * m)})
		requireQuotaOutcome(t, prior, priorErr, WriteDropped)
		r.read(30*time.Second, 2, true, false, false)
		r.file("other")
		r.read(m, 0, false, false, false)
		b := r.fileIdentity(m)
		r.login(m, b)
		if r.identity.Generation != 1 {
			t.Fatal(r.identity.Generation)
		}
		r.file("fixture")
		r.reopen(m, 0, false)
		r.read(m, 0, false, false, false)
		r.file("other")
		r.account = b
		r.local(0, `{"five_hour":{"utilization":12}}`, ClaudeLocalPassive, WriteCommitted)
		rows := r.read(2*m, 1, true, false, false)
		if rows[five].Reading.UsedPercent != 12 {
			t.Fatal(rows)
		}
		out, err := r.s.CommitClaudeLocal(r.ctx, old, 0, localWindowsFixture(t, r.base.Add(2*m), replayShared).localWindows(a.claude), ClaudeLocalPassive, oldID, ClaudeUsageSchedule{})
		requireQuotaOutcome(t, out, err, WriteDropped)
		out, err = r.s.CommitClaudeUsageFailure(r.ctx, old, 0, UsageFailure{Trigger: TriggerManual, Reason: ReasonProbeFailed, FailureObservedAt: r.base.Add(2 * m)})
		requireQuotaOutcome(t, out, err, WriteDropped)
		out, err = r.s.PublishClaudeCaptureGate(r.ctx, r.cycle, 1, BootStamp{"replay", 10})
		requireQuotaOutcome(t, out, err, WriteCommitted)
		for _, stamp := range []BootStamp{{"old", 11}, {"replay", 10}, {"replay", 11}} {
			comp := b.claude
			if stamp.Mono == 11 && stamp.Boot == "replay" {
				comp = a.claude
			}
			out, err = r.s.RecordStatusLineCapture(r.ctx, r.base.Add(2*m), &stamp, []Observation{{WindowKey: week, UsedPercent: 91}}, comp)
			requireQuotaOutcome(t, out, err, WriteDropped)
		}
		r.read(2*m, 1, true, false, false)
		r.login(3*m, IdentityObservation{State: IdentitySignedOut})
		if r.identity.Generation != 2 || r.identity.Invalidation != InvalidatedSignedOut {
			t.Fatal("logout failed to invalidate", r.identity.Generation)
		}
		if windows, err := r.s.Windows(r.ctx, ClientClaude); err != nil || len(windows) != 0 {
			t.Fatal("logout retained ordinary rows", windows, err)
		}
		r.read(3*m, 0, false, false, false)
		r.login(3*m, b)
		r.local(0, replayShared, ClaudeLocalPassive, WriteCommitted)
		if windows, err := r.s.Windows(r.ctx, ClientClaude); err != nil || len(windows) != 0 {
			t.Fatal("rejected cache restored old windows", windows, err)
		}
		r.reopen(3*m, 0, false)
		r.file("fixture")
		r.account = a
		r.login(4*m, a)
		r.local(0, replayShared, ClaudeLocalPassive, WriteCommitted)
		if windows, err := r.s.Windows(r.ctx, ClientClaude); err != nil || len(windows) != 0 {
			t.Fatal("rejected cache restored old windows", windows, err)
		}
		r.read(4*m, 0, false, false, false)
		r.local(4*m, replayShared, ClaudeLocalPassive, WriteCommitted)
		r.read(4*m, 2, true, false, false)
	})
	for _, name := range []string{"same", "different", "key", "incomparable"} {
		t.Run("pause-"+name, func(t *testing.T) {
			r := newClaudeReplay(t)
			r.login(0, r.account)
			r.local(0, replayShared, ClaudeLocalPassive, WriteCommitted)
			r.login(m, IdentityObservation{State: IdentityNonSubscription})
			r.read(m, 0, false, false, false)
			if db, err := r.s.Windows(r.ctx, ClientClaude); err != nil || len(db) != 0 {
				t.Fatal(db, err)
			}
			if name == "incomparable" {
				r.login(2*m, IdentityObservation{Failure: IdentityIncomparable})
				r.read(2*m, 2, false, false, false)
			}
			if name == "different" || name == "incomparable" {
				r.file("other")
			}
			if name == "key" {
				path := filepath.Join(r.root, claudeIdentityKeyName)
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				raw[len(raw)-1] ^= 1
				if err = os.WriteFile(path, raw, 0600); err != nil {
					t.Fatal(err)
				}
				r.read(2*m, 0, false, false, false)
			}
			r.account = r.fileIdentity(3 * m)
			r.login(3*m, r.account)
			if name == "same" {
				rows := r.read(3*m, 2, true, false, false)
				if !rows[week].Reading.ObservedAt.Equal(r.base) || rows[week].Interval != 5*m {
					t.Fatal(rows)
				}
				r.fail(3 * m)
				r.read(3*m, 2, true, true, false)
				r.login(4*m, r.account)
				r.local(4*m, `{"five_hour":{"utilization":53}}`, ClaudeLocalPassive, WriteCommitted)
				entries, err := retentionEntries(r.ctx, r.s.db, ClientClaude, r.identity.Generation)
				if err != nil || entries[five].Boundary.Stamp != (BootStamp{"replay", int64(3 * m)}) || !entries[five].Later {
					t.Fatal("replacement lost suspended failure order", err)
				}
				rows = r.read(4*m, 2, true, true, true)
				if rows[five].Reading.UsedPercent != 53 || rows[week].Reading.UsedPercent != 21 {
					t.Fatal(rows)
				}
				if db, err := r.s.Windows(r.ctx, ClientClaude); err != nil || len(db) != 1 {
					t.Fatal("private history leaked", err)
				}
			} else {
				r.read(3*m, 0, false, false, false)
				var count int
				if err := r.s.db.QueryRow("SELECT count(*) FROM quota_display_state WHERE suspended_windows IS NOT NULL").Scan(&count); err != nil || count != 0 {
					t.Fatal(count, err)
				}
				r.local(3*m, replayShared, ClaudeLocalPassive, WriteCommitted)
				r.read(4*m, 2, true, false, false)
			}
		})
	}
}
func (r *claudeReplay) onClock(d time.Duration) ObservationClock {
	return ObservationClock{r.base.Add(d), BootStamp{"replay", int64(d)}}
}
func (r *claudeReplay) fileIdentity(d time.Duration) IdentityObservation {
	r.Helper()
	config, err := rereadClaudeLocalConfig(r.home)
	if err != nil {
		r.Fatal(err)
	}
	return config.identity(r.root, r.base.Add(d))
}

func (r *claudeReplay) reopen(d time.Duration, count int, confirmed bool) {
	r.Helper()
	db, err := store.OpenReadOnly(r.ctx, r.root)
	if err != nil {
		r.Fatal(err)
	}
	defer db.Close()
	got, err := readQuota(db.DB, r.ctx, func(q *SnapshotReader) (RetentionProjection, error) {
		clock := r.onClock(d)
		p, err := q.DesktopRetention(r.ctx, r.root, ClientClaude, clock, 5*time.Minute)
		if err == nil {
			err = q.ProjectClaudeDisplay(r.ctx, r.home, r.root, clock, 5*time.Minute, &p)
		}
		return p, err
	})
	if err != nil || len(got.Windows) != count || got.Confirmed != confirmed {
		r.Fatal("reopened projection", got, err)
	}
}

func replayClaudeRecovery(t *testing.T) {
	const m = time.Minute
	t.Run("firstFileChange", func(t *testing.T) {
		r := newClaudeReplay(t)
		r.login(0, IdentityObservation{Failure: IdentityIncomparable})
		r.local(0, replayShared, ClaudeLocalUsageSuccess, WriteCommitted)
		r.read(0, 2, false, false, false)
		// No intervening successful login to establish the first file's binding.
		r.file("other")
		r.login(m, r.fileIdentity(m))
		if r.identity.Generation != 1 {
			t.Fatal("first file did not bind its account")
		}
		r.reopen(m, 0, false)
	})
	t.Run("pausedReturnToA", func(t *testing.T) {
		r := newClaudeReplay(t)
		r.login(0, r.account)
		r.local(0, replayShared, ClaudeLocalPassive, WriteCommitted)
		r.login(m, IdentityObservation{State: IdentityNonSubscription})
		r.file("other")
		r.login(2*m, r.fileIdentity(2*m))
		r.file("fixture")
		r.login(3*m, r.account)
		r.local(0, replayShared, ClaudeLocalPassive, WriteCommitted)
		if rows, err := r.s.Windows(r.ctx, ClientClaude); err != nil || len(rows) != 0 {
			t.Fatal("rejected cache returned after pause", rows, err)
		}
		r.read(3*m, 0, false, false, false)
	})
	t.Run("pausedWinner", func(t *testing.T) {
		r := newClaudeReplay(t)
		r.login(m, r.account)
		r.local(m, replayShared, ClaudeLocalPassive, WriteCommitted)
		r.login(2*m, IdentityObservation{State: IdentityNonSubscription})
		r.login(3*m, r.account)
		r.local(0, `{"five_hour":{"utilization":1}}`, ClaudeLocalPassive, WriteCommitted)
		rows := r.read(3*m, 2, true, false, false)
		if rows[five].Reading.UsedPercent != 82 || !rows[five].Reading.ObservedAt.Equal(r.base.Add(m)) {
			t.Fatal("older cache won", rows)
		}
	})
	t.Run("pausedModels", func(t *testing.T) {
		r := newClaudeReplay(t)
		r.login(0, r.account)
		r.local(0, `{"five_hour":{"utilization":82},"seven_day":{"utilization":21},"limits":[{"kind":"weekly_scoped","scope":{"model":{"display_name":"Fable"}},"percent":29}]}`, ClaudeLocalPassive, WriteCommitted)
		r.login(m, IdentityObservation{State: IdentityNonSubscription})
		r.login(2*m, r.account)
		r.read(2*m, 3, true, false, false)
		r.local(3*m, `{"five_hour":{"utilization":19},"limits":[]}`, ClaudeLocalUsageSuccess, WriteCommitted)
		rows := r.read(3*m, 2, true, false, false)
		if _, exists := rows["seven_day_model:fable"]; exists || rows[week].Reading.UsedPercent != 21 {
			t.Fatal("incorrect suspended prune", rows)
		}
	})
	t.Run("secondPause", func(t *testing.T) {
		r := newClaudeReplay(t)
		r.login(0, r.account)
		r.local(0, replayShared, ClaudeLocalPassive, WriteCommitted)
		r.login(m, IdentityObservation{State: IdentityNonSubscription})
		r.login(2*m, r.account)
		r.local(2*m, `{"five_hour":{"utilization":39}}`, ClaudeLocalPassive, WriteCommitted)
		r.login(3*m, IdentityObservation{State: IdentityNonSubscription})
		r.read(3*m, 0, false, false, false)
		r.login(4*m, r.account)
		rows := r.read(4*m, 2, true, false, false)
		if !rows[week].Reading.ObservedAt.Equal(r.base) || rows[five].Reading.UsedPercent != 39 {
			t.Fatal("second pause lost one source", rows)
		}
	})
	t.Run("suspendedProof", func(t *testing.T) {
		r := newClaudeReplay(t)
		r.login(0, r.account)
		r.local(0, replayShared, ClaudeLocalPassive, WriteCommitted)
		// Exercise the row proof independently from the card's baseline.
		if _, err := r.s.db.Exec(`UPDATE quota_windows_v2 SET presentation_evidence=json_set(presentation_evidence,'$.Proof.Ref','another-binding') WHERE client='claude' AND window_key='seven_day'`); err != nil {
			t.Fatal(err)
		}
		r.login(m, IdentityObservation{State: IdentityNonSubscription})
		r.login(2*m, r.account)
		rows := r.read(2*m, 2, false, false, false)
		if !rows[five].Confirmed || rows[week].Confirmed {
			t.Fatal("borrowed card proof", rows)
		}
	})
	for _, source := range []string{"local", "status"} {
		t.Run("replan-"+source, func(t *testing.T) {
			r := newClaudeReplay(t)
			r.login(0, r.account)
			r.local(0, replayShared, ClaudeLocalUsageSuccess, WriteCommitted)
			if _, err := r.s.db.Exec("UPDATE quota_envelopes_v2 SET usage_interval_seconds=3600 WHERE client='claude'"); err != nil {
				t.Fatal(err)
			}
			r.login(m, r.account)
			r.local(m, replayShared, ClaudeLocalPassive, WriteCommitted)
			if w := r.read(m, 2, true, false, false)[week]; w.Interval != time.Hour {
				t.Fatal(w)
			}
			r.login(40*m, r.account)
			if source == "local" {
				r.local(40*m, `{"five_hour":{"utilization":39}}`, ClaudeLocalPassive, WriteCommitted)
			} else {
				r.status(40*m, 40*m, r.account.claude, five)
			}
			rows := r.read(40*m, 2, true, false, false)
			if w := rows[week]; w.Interval != 5*m || !w.ExpectedUpdateAt.Equal(r.base.Add(40*m)) || !w.Reading.ObservedAt.Equal(r.base.Add(m)) || w.Expired {
				t.Fatal("wrong sibling plan", w)
			}
			if !r.read(45*m, 2, true, false, false)[week].Expired {
				t.Fatal("missed changed schedule")
			}
		})
	}
	t.Run("expiredStatusAfterFailure", func(t *testing.T) {
		r := newClaudeReplay(t)
		r.login(0, r.account)
		r.local(0, replayShared, ClaudeLocalPassive, WriteCommitted)
		r.login(6*m, r.account)
		r.fail(6 * m)
		r.read(6*m, 2, true, true, false)

		r.status(30*m, 30*m, r.account.claude, five, week)
		r.login(31*m, r.account)
		rows := r.read(31*m, 2, true, false, false)
		for _, key := range []string{five, week} {
			w := rows[key]
			if !w.Confirmed || w.Reading.Source != SourceClaudeStatusLine || !w.Reading.ObservedAt.Equal(r.base.Add(30*m)) {
				t.Fatal("reconfirmation lost the recovering capture", key, w)
			}
		}
	})
	t.Run("statusBeforeFirstLogin", func(t *testing.T) {
		r := newClaudeReplay(t)
		// The file is comparable, but the store has no baseline yet.
		r.status(0, 0, r.account.claude, five, week)
		r.login(m, r.account)
		rows := r.read(m, 2, false, false, false)
		for _, key := range []string{five, week} {
			w := rows[key]
			if w.Confirmed || w.Reading.Source != SourceClaudeStatusLine || !w.Reading.ObservedAt.Equal(r.base) {
				t.Fatal("first login must preserve the anonymous capture", key, w)
			}
		}
	})
	t.Run("expiredStatus", func(t *testing.T) {
		r := newClaudeReplay(t)
		r.login(0, r.account)
		r.local(0, replayShared, ClaudeLocalPassive, WriteCommitted)
		r.status(30*m, 30*m, r.account.claude, five, week)
		r.read(30*m, 2, false, false, false)
		r.login(31*m, r.account)
		rows := r.read(31*m, 2, true, false, false)
		for _, w := range rows {
			if w.Reading.Source != SourceClaudeStatusLine || !w.Reading.ObservedAt.Equal(r.base.Add(30*m)) || w.Reading.UsedPercent != 42 {
				t.Fatal(w)
			}
		}
		r.status(45*m, 45*m, nil, five)
		r.login(46*m, r.account)
		rows = r.read(46*m, 2, false, false, false)
		if rows[five].Confirmed || !rows[week].Confirmed {
			t.Fatal("anonymous capture borrowed proof", rows)
		}
	})
}
