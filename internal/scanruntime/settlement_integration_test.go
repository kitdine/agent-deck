package scanruntime

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

func stageObservation(t *testing.T, core *store.Store, key, thread string) {
	t.Helper()
	i3aObservation(t, core, key, thread, key)
	i3aExec(t, core, `UPDATE telemetry_observations SET received_at='2000-01-01T00:00:00Z' WHERE observation_key=?`, key)
}

func TestUsageBarrierOwnsSettlement(t *testing.T) {
	f := newBatchRounds(t)
	stageObservation(t, f.core, "first", i3aCounted)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	r := newRound(f.home)
	// An independent index writer stalls the session finish but cannot
	// delay the usage receipt. Take it after both inventories were accepted.
	blocker, err := f.sessions.DB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	r.beforeImport = func() {
		if _, err := blocker.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
			t.Error(err)
		}
	}
	go r.execute(ctx, f.root, false)
	defer func() { cancel(); <-r.done }()
	defer blocker.ExecContext(context.Background(), "ROLLBACK")
	got, err := r.wait(ctx, ScopeUsage)
	if err != nil || got.Usage.State != "completed" || !r.settlement.committed || r.settlement.result.Owned != 1 || !r.settlement.result.Changed || r.settlement.err != nil {
		t.Fatalf("usage=%+v saved=%+v err=%v", got.Usage, r.settlement, err)
	}
	select {
	case <-r.sessionDone:
		t.Fatal("session done despite blocked index")
	default:
	}
	if f.coverage(f.core) != "complete" || count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions WHERE observation_key='first'") != 1 {
		t.Fatal("usage released before coverage and settlement")
	}
	stageObservation(t, f.core, "late", i3aLate)
	if _, err := blocker.ExecContext(ctx, "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	result, err := r.wait(ctx, ScopeBoth)
	if err != nil || result.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("round %+v %v", result, err)
	}
	if n := count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions WHERE observation_key='late'"); n != 0 {
		t.Fatal("session domain settled late evidence")
	}
	if n := count(t, f.sessions.DB, "SELECT count(*) FROM session_metadata WHERE source_path LIKE 'otel:%'"); n != 1 {
		t.Fatalf("projected %d conversations", n)
	}
	next := f.complete(false)
	if next.settlement.result.Owned != 1 || count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions") != 2 || count(t, f.sessions.DB, "SELECT count(*) FROM session_metadata WHERE source_path LIKE 'otel:%'") != 2 {
		t.Fatalf("next settlement %+v", next.settlement)
	}
	if again := f.complete(false); again.settlement.result != (store.TelemetrySettleResult{}) {
		t.Fatalf("repeat %+v", again.settlement)
	}
}

func TestScanSettlementFailurePaths(t *testing.T) {
	t.Run("session unavailable", func(t *testing.T) {
		f := newBatchRounds(t)
		stageObservation(t, f.core, "counted", i3aCounted)
		r := f.run(t.Context(), false, func(r *round) {
			r.openSessions = func(context.Context, string) (*store.Store, error) { return nil, errors.New("session unavailable") }
		})
		if result := r.snapshot(); result.Usage.State != "completed" || result.Session.State != "failed" || !r.settlement.committed || r.settlement.result.Owned != 1 || count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions") != 1 {
			t.Fatalf("result %+v settle %+v", result, r.settlement)
		}
	})
	t.Run("usage finish refused", func(t *testing.T) {
		f := newBatchRounds(t)
		stageObservation(t, f.core, "confirmed", i3aCounted)
		f.complete(false)
		i3aExec(t, f.sessions, "DELETE FROM session_metadata WHERE source_path LIKE 'otel:%'; DELETE FROM session_sources WHERE source_path LIKE 'otel:%'")
		stageObservation(t, f.core, "unsettled", i3aLate)
		i3aExec(t, f.core, `CREATE TRIGGER refuse_finish BEFORE UPDATE OF state ON inventory_runs WHEN OLD.state='pending' AND NEW.state='pending' BEGIN SELECT RAISE(ABORT,'finish refused'); END`)
		r := f.run(t.Context(), false)
		if result := r.snapshot(); result.Usage.State != "failed" || result.Session.State != "completed" || r.settlement.committed || count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions WHERE observation_key='unsettled'") != 0 || count(t, f.sessions.DB, "SELECT count(*) FROM session_metadata WHERE session_id=?", i3aCounted) != 1 {
			t.Fatalf("result=%+v settlement=%+v", result, r.settlement)
		}
	})
	t.Run("rolled back", func(t *testing.T) {
		bothPaths(t, func(t *testing.T, serving bool) {
			f := newBatchRounds(t)
			stageObservation(t, f.core, "uncommitted", i3aLate)
			i3aExec(t, f.core, `CREATE TRIGGER abort_settlement BEFORE INSERT ON telemetry_sessions BEGIN SELECT RAISE(ABORT,'rollback telemetry'); END`)
			r := f.run(t.Context(), serving)
			if result := r.snapshot(); result.Usage.State != "failed" || result.Session.State != "failed" || r.settlement.committed || r.settlement.result != (store.TelemetrySettleResult{}) || r.settlement.err == nil || !strings.Contains(r.settlement.err.Error(), "rollback telemetry") || count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions") != 0 {
				t.Fatalf("result=%+v settlement=%+v", result, r.settlement)
			}
			i3aExec(t, f.core, "DROP TRIGGER abort_settlement")
			if retry := f.complete(serving); retry.settlement.result.Owned != 1 {
				t.Fatalf("retry=%+v", retry.settlement)
			}
		})
	})
	t.Run("projection retry", func(t *testing.T) {
		f := newBatchRounds(t)
		stageObservation(t, f.core, "counted", i3aCounted)
		i3aExec(t, f.sessions, `CREATE TRIGGER abort_projection BEFORE INSERT ON session_sources WHEN NEW.source_path LIKE 'otel:%' BEGIN SELECT RAISE(ABORT,'refused projection'); END`)
		r := f.run(t.Context(), false)
		if result := r.snapshot(); result.Usage.State != "completed" || result.Session.State != "failed" || !r.settlement.committed || r.settlement.result.Owned != 1 || r.settlement.err != nil || count(t, f.sessions.DB, "SELECT count(*) FROM session_metadata") != 0 {
			t.Fatalf("result=%+v settlement=%+v", result, r.settlement)
		}
		i3aExec(t, f.sessions, "DROP TRIGGER abort_projection")
		retry := f.complete(false)
		if retry.settlement.result.Changed || count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions") != 1 || count(t, f.sessions.DB, "SELECT count(*) FROM session_metadata WHERE session_id=?", i3aCounted) != 1 {
			t.Fatalf("retry=%+v", retry.settlement)
		}
	})
}

// The coverage write follows the committed settlement. Its failure must
// reach the caller without erasing the pending result or advancing the watch.
func TestSettlementCoverageWriteFailure(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f := newBatchRounds(t)
		stageObservation(t, f.core, "waiting", i3aLate)
		orphan := filepath.Join(f.home, "unconfirmed.jsonl")
		writeUnassessedSource(t, orphan)
		i3aExec(t, f.core, "CREATE TABLE late_source(path TEXT)")
		i3aExec(t, f.core, "INSERT INTO late_source VALUES(?)", orphan)
		i3aExec(t, f.core, `CREATE TRIGGER late_pending BEFORE UPDATE OF state ON inventory_runs WHEN OLD.state='pending' AND NEW.state='pending'
 BEGIN INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
 SELECT 'held','codex','other','other','2026-10-01T12:00:00Z','m',9,path,0 FROM late_source; END;
 CREATE TRIGGER fail_partial BEFORE UPDATE OF state ON inventory_runs WHEN OLD.state='pending' AND NEW.state='partial'
 BEGIN SELECT RAISE(ABORT,'coverage refused'); END`)
		r := f.run(t.Context(), serving)
		got := r.snapshot()
		if !r.settlement.committed || !errors.Is(r.settlement.err, store.ErrTelemetrySourceIdentityPending) || !strings.Contains(r.settlement.err.Error(), "coverage refused") ||
			got.Usage.State != "failed" || got.Session.State != "failed" || got.Usage.ErrorCode != "source_identity_pending" || got.Session.ErrorCode != "source_identity_pending" {
			t.Fatalf("lost pending or coverage failure: %+v, %+v", r.settlement, got)
		}
		if _, found, err := f.core.Setting(t.Context(), "watch.fingerprint.session"); err != nil || found {
			t.Fatalf("checkpoint advanced: %v %v", found, err)
		}
		if f.coverage(f.core) != "update_pending" || count(t, f.core.DB, "SELECT count(*) FROM inventory_runs WHERE inventory_id=? AND state='pending'", r.inventoryID) != 1 || count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions") != 0 {
			t.Fatal("failed resolution published inventory or promoted a pending fact")
		}
	})
}

func TestPendingProjectionAndClassificationErrors(t *testing.T) {
	for _, step := range []string{"projection", "classification"} {
		t.Run(step, func(t *testing.T) {
			f := newBatchRounds(t)
			stageObservation(t, f.core, "readable", i3aRetained)
			f.complete(false)
			if step == "projection" {
				i3aExec(t, f.sessions, `CREATE TRIGGER fail_projection BEFORE INSERT ON session_sources WHEN NEW.source_path LIKE 'otel:%' BEGIN SELECT RAISE(ABORT,'projection refused'); END`)
			} else {
				i3aExec(t, f.core, `DELETE FROM session_origins; CREATE TRIGGER fail_classification BEFORE INSERT ON session_origins BEGIN SELECT RAISE(ABORT,'classification refused'); END`)
			}
			r := newRound(f.home)
			r.settlement = roundSettlement{committed: true, err: store.ErrTelemetrySourceIdentityPending}
			err := r.projectAndClassify(t.Context(), f.root, f.core, f.sessions)
			if !errors.Is(err, store.ErrTelemetrySourceIdentityPending) || !strings.Contains(err.Error(), step+" refused") || r.settlement.err != store.ErrTelemetrySourceIdentityPending {
				t.Fatalf("lost error or rewrote released usage: returned %v saved=%+v", err, r.settlement)
			}
		})
	}
}

// Once the usage inventory is sealed, a failing session terminal write must
// not lose this round's settlement. The combined round still reports failure.
func TestBatchedSessionFinishFailureKeepsUsageSettlement(t *testing.T) {
	f := newBatchRounds(t)
	stageObservation(t, f.core, "confirmed", i3aCounted)
	i3aExec(t, f.sessions, `CREATE TRIGGER refuse_session_finish BEFORE UPDATE OF state ON inventory_runs WHEN NEW.state='complete' BEGIN SELECT RAISE(ABORT,'session finish failed'); END`)
	r := f.run(t.Context(), true)
	if got := r.snapshot(); got.Session.State != "failed" || !r.settlement.committed || r.settlement.result.Owned != 1 || count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions WHERE observation_key='confirmed'") != 1 {
		t.Fatalf("session failure lost sealed usage: session=%s saved=%+v", got.Session.State, r.settlement)
	}
}
