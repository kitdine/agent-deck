package quota

import (
	"database/sql"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

func (f *localSampleFixture) shown(t *testing.T) RetentionProjection {
	t.Helper()
	got, err := readQuota(f.core.DB, f.ctx, func(q *SnapshotReader) (RetentionProjection, error) {
		at := ObservationClock{Wall: f.now}
		out, err := q.DesktopRetention(f.ctx, f.sampler.StateRoot, ClientClaude, at, 5*time.Minute)
		if err == nil {
			err = q.ProjectClaudeDisplay(f.ctx, f.home, f.sampler.StateRoot, at, 5*time.Minute, &out)
		}
		return out, err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// login reads one account's own file and commits it as the identity.
func (f *localSampleFixture) login(t *testing.T, account string, used int) {
	t.Helper()
	f.now = f.now.Add(time.Minute)
	f.write(t, sampleCache(f.now.Add(-time.Second), used, f.reset()).withLogin(account))
	f.applyIdentity(t)
}

func TestSampleClaudeRejectedObservation(t *testing.T) {
	t.Run("vetoed version", func(t *testing.T) {
		f := newLocalSampleFixture(t)
		f.establishBaseline(t)
		f.refreshCache(t, 40)
		f.run(t, SampleStart, ClientClaude, "selected", "")
		vetoed := *f.endpoint(t, sampleActive, false).ObservedAt
		f.login(t, "b", 70)
		f.login(t, "a", 40)
		f.exec(t, `UPDATE quota_envelopes_v2 SET failure='probe_failed',failure_observed_at=? WHERE client='claude'`, timeValue(f.now))
		before := f.cacheState(t)

		// A's own file, but the very version withdrawn with A's generation.
		f.write(t, sampleCache(vetoed.Add(-time.Minute), 30, f.reset()))
		f.usage = func() { f.write(t, sampleCache(vetoed, 48, f.reset())) }
		f.run(t, SampleStart, ClientClaude, "selected", "")
		f.assertCacheState(t, before)
		endpoint := f.endpoint(t, sampleActive, false)
		if endpoint.Source != SourceClaudeLocalCache || endpoint.AccountDigest == "" || len(endpoint.Windows) != 3 ||
			endpoint.Windows[0].UsedPercent != 48 || endpoint.Windows[0].ObservedResetAt != nil {
			t.Fatalf("private endpoint = %+v", endpoint)
		}

		f.now = f.now.Add(time.Minute)
		f.refreshCache(t, 50)
		f.run(t, SampleFinish, ClientClaude, "selected", "")
		got := f.shown(t)
		if len(got.Windows) != 3 || !got.Confirmed || got.Failed || got.Windows[0].Reading.UsedPercent != 50 || got.Generation != 2 {
			t.Fatalf("a newer version of the same account = %+v", got)
		}
	})
	t.Run("previous account", func(t *testing.T) {
		f := newLocalSampleFixture(t)
		f.establishBaseline(t)
		f.refreshCache(t, 40)
		f.run(t, SampleStart, ClientClaude, "selected", "")
		f.login(t, "b", 70)
		before := f.cacheState(t)
		if len(before["windows"]) != 0 {
			t.Fatalf("the previous account kept windows: %+v", before)
		}
		f.now = f.now.Add(time.Minute)
		f.refreshCache(t, 41)
		f.run(t, SampleStart, ClientClaude, "selected", "")
		f.assertCacheState(t, before)

		// The new account's first windows belong to the new generation.
		f.now = f.now.Add(time.Minute)
		f.write(t, sampleCache(f.now.Add(-time.Minute), 70, f.reset()).withLogin("b"))
		f.usage = func() { f.write(t, sampleCache(f.now.Add(-time.Second), 71, f.reset()).withLogin("b")) }
		f.run(t, SampleStart, ClientClaude, "other", SampleConflict)
		f.run(t, SampleFinish, ClientClaude, "selected", SampleAccountChanged)
		got := f.shown(t)
		if len(got.Windows) != 3 || !got.Confirmed || got.Windows[0].Reading.UsedPercent != 71 || got.Generation != 1 {
			t.Fatalf("the new account's first windows = %+v", got)
		}
		for _, w := range got.Windows {
			if w.Interval != 5*time.Minute || !w.ExpectedUpdateAt.Equal(w.Reading.ObservedAt.Add(5*time.Minute)) {
				t.Fatalf("window has no plan: %+v", w)
			}
		}
	})
	t.Run("resumed subscription", func(t *testing.T) {
		f := newLocalSampleFixture(t)
		f.establishBaseline(t)
		f.refreshCache(t, 40)
		f.run(t, SampleStart, ClientClaude, "selected", "")
		f.now = f.now.Add(time.Minute)
		f.pauseSubscription(t)
		f.login(t, "a", 40)
		if got := f.shown(t); len(got.Windows) != 3 || got.Windows[0].Reading.UsedPercent != 40 {
			t.Fatalf("suspended windows = %+v", got)
		}
		f.now = f.now.Add(time.Minute)
		f.refreshCache(t, 55)
		f.run(t, SampleStart, ClientClaude, "selected", "")
		got := f.shown(t)
		if len(got.Windows) != 3 || got.Windows[0].Key != ClaudeWindowFiveHour || got.Windows[0].Reading.UsedPercent != 55 {
			t.Fatalf("a sampled window did not replace its suspended copy: %+v", got.Windows)
		}
	})
	t.Run("text", func(t *testing.T) {
		f := newLocalSampleFixture(t)
		f.establishBaseline(t)
		f.run(t, SampleStart, ClientClaude, "selected", "")
		got := f.shown(t)
		if len(got.Windows) != 2 || got.Confirmed {
			t.Fatalf("text windows = %+v", got)
		}
		for _, w := range got.Windows {
			if w.Reading.Source != SourceClaudeProse || w.Confirmed || w.Interval <= 0 {
				t.Fatalf("text window = %+v", w)
			}
		}
	})
}

func (f *localSampleFixture) pauseSubscription(t *testing.T) {
	t.Helper()
	writer := f.sampler.Scheduler.Store
	lock, err := store.AcquireQuotaRefreshLock(f.ctx, f.sampler.StateRoot, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	guard, err := writer.ReconcileQuotaDelivery(f.ctx, startIdentityCycle(t, f.ctx, writer, lock, f.now))
	if err != nil {
		t.Fatal(err)
	}
	result, err := guard.ApplyClaudeIdentity(f.ctx, IdentityObservation{State: IdentityNonSubscription}, time.Time{}, time.Time{})
	requireQuotaOutcome(t, result.Outcome, err, WriteCommitted)
}

// A Codex sample replaces ordinary windows, so it carries their plan, and a
// proven account change still fences every earlier reading.
func TestSampleCodexKeepsPlanAndFence(t *testing.T) {
	f := newSampleFixture(t)
	read := func() (due sql.NullString, rejected, cycle int64) {
		t.Helper()
		if err := f.core.DB.QueryRow(`SELECT (SELECT expected_update_at FROM quota_windows_v2 WHERE client='codex' LIMIT 1),
			rejected_through_seq,cycle_seq FROM quota_envelopes_v2 WHERE client='codex'`).Scan(&due, &rejected, &cycle); err != nil {
			t.Fatal(err)
		}
		return due, rejected, cycle
	}
	f.run(t, SampleStart, ClientCodex, "selected", "")
	due, rejected, first := read()
	if !due.Valid || rejected != 0 {
		t.Fatalf("plan = %v, fence = %d", due, rejected)
	}
	f.now = f.now.Add(time.Minute)
	f.account = "synthetic-account-B"
	f.run(t, SampleFinish, ClientCodex, "selected", SampleAccountChanged)
	if due, rejected, _ = read(); !due.Valid || rejected != first {
		t.Fatalf("plan = %v, fence = %d, want %d", due, rejected, first)
	}
	f.now = f.now.Add(time.Minute)
	f.run(t, SampleStart, ClientCodex, "selected", "")
	if _, rejected, _ = read(); rejected != first {
		t.Fatalf("a later sample dropped the fence: %d, want %d", rejected, first)
	}
}
