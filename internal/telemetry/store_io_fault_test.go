//go:build darwin || linux

package telemetry

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/store/storetest"
	sqlite3 "modernc.org/sqlite/lib"
)

func TestTelemetryIOM6DrainCursor(t *testing.T) {
	for _, fault := range []walFault{walWriteFaults[0], walSyncFault} {
		t.Run(fault.name, func(t *testing.T) {
			core, root := openStore(t)
			j := openFaultJournal(t, core, t.TempDir())
			j.SegmentBytes = 1 // One complete delivery per segment.
			seed := faultRecords(t, "io-drain-prefix")
			nextRecords := faultRecords(t, "io-drain-next")
			// The first segment must be eligible for deletion. Replay the first
			// delivery in a second segment to move the cursor without adding usage.
			for range 2 {
				if err := j.Append(seed); err != nil {
					t.Fatal(err)
				}
			}
			r := Reconciler{Store: core, Journal: j, Now: j.Now, Batch: 10}
			if result, err := r.Drain(t.Context()); err != nil || result.Inserted != 1 || result.Duplicate != 1 {
				t.Fatalf("could not drain confirmed prefix: %+v %v", result, err)
			}
			before := faultCursor(t, core)
			if err := j.Append(nextRecords); err != nil {
				t.Fatal(err)
			}
			recs, after, err := j.ReadFrom(before, 10)
			if err != nil || len(recs) != 1 || before.Segment != 2 || after.Segment != 3 || after.Offset <= 0 {
				t.Fatalf("cursor fixture before=%+v after=%+v records=%d: %v", before, after, len(recs), err)
			}
			primeFaultWAL(t, core.DB)
			v := connectFaultCore(t, core, root)
			v.Arm(fault.rule)
			size := faultWALSize(t, root)
			got, err := r.Drain(t.Context())
			requireFaultCode(t, err, fault.rule.Code)
			storetest.RequireAutocommit(t, core.DB)
			if got != (store.TelemetryApplyResult{}) {
				t.Fatalf("failed drain exposed work: %+v", got)
			}
			events := requireFaultHit(t, v, fault.rule)
			if fault.rule.Op == "xSync" {
				requireWALCommitFrame(t, root, size, events)
			}
			live := readFaultCore(t, root)
			requireFaultValue(t, live, "1", "SELECT count(*) FROM telemetry_observations")
			if c := faultCursor(t, core); c != before {
				t.Fatalf("failed drain moved cursor to %+v, want %+v", c, before)
			}
			// Age all three files relative to the fixture clock, not host time.
			// Only the segment strictly before the committed cursor may disappear.
			expired := j.Now().Add(-j.Retention - time.Hour)
			for id := int64(1); id <= after.Segment; id++ {
				if err := os.Chtimes(filepath.Join(j.Dir, segmentName(id)), expired, expired); err != nil {
					t.Fatal(err)
				}
			}
			if err := j.Cleanup(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(j.Dir, segmentName(1))); !os.IsNotExist(err) {
				t.Fatalf("expired consumed segment was not removed: %v", err)
			}
			if _, err := os.Stat(filepath.Join(j.Dir, segmentName(after.Segment))); err != nil {
				t.Fatalf("unconsumed journal segment disappeared: %v", err)
			}
			if _, err := os.Stat(filepath.Join(j.Dir, segmentName(before.Segment))); err != nil {
				t.Fatalf("cursor segment disappeared: %v", err)
			}
			t.Logf("cleanup: removed segment 1, kept cursor segment %d and unconsumed segment %d", before.Segment, after.Segment)
			crash := reopenFaultCore(t, crashFaultCopy(t, root))
			cursor, obs := before, "1"
			fsReplays := fault.rule.Op == "xSync"
			if fsReplays {
				cursor, obs = after, "2"
			}
			requireFaultValue(t, crash.DB, obs, "SELECT count(*) FROM telemetry_observations")
			if c := faultCursor(t, crash); c != cursor {
				t.Fatalf("WAL recovery observations/cursor split: observations=%s cursor=%+v want %+v", obs, c, cursor)
			}
			for _, dest := range []*store.Store{core, crash} {
				r.Store = dest
				got, err = r.Drain(t.Context())
				inserted := 1
				if dest == crash && fsReplays {
					inserted = 0
				}
				if err != nil || got != (store.TelemetryApplyResult{Inserted: inserted, Pending: inserted}) || faultCursor(t, dest) != after {
					t.Fatalf("retry drain %+v want inserted=%d: %v cursor=%+v want %+v", got, inserted, err, faultCursor(t, dest), after)
				}
				obs := Observation(nextRecords[0], "receiver", j.Now())
				got, err = dest.ApplyTelemetryObservations(t.Context(), []store.TelemetryObservation{obs}, nil, nil)
				if err != nil || got != (store.TelemetryApplyResult{Duplicate: 1}) {
					t.Fatalf("redelivery did not deduplicate: %+v %v", got, err)
				}
				requireFaultValue(t, dest.DB, "2", "SELECT count(DISTINCT observation_key) FROM telemetry_observations")
				requireFaultValue(t, dest.DB, "ok", "PRAGMA integrity_check")
			}
		})
	}
}

func requireCheckpoint(t *testing.T, db *sql.DB, op string) {
	t.Helper()
	var busy, log, n int
	if err := db.QueryRowContext(t.Context(), "PRAGMA wal_checkpoint("+op+")").Scan(&busy, &log, &n); err != nil || busy != 0 || log != n {
		t.Fatalf("checkpoint %s busy=%d log=%d checkpointed=%d: %v", op, busy, log, n, err)
	}
}

func TestTelemetryIOM8Checkpoint(t *testing.T) {
	for _, rule := range []storetest.Rule{
		{Kind: storetest.Main, Op: "xWrite", Nth: 2, Code: sqlite3.SQLITE_IOERR_WRITE},
		{Kind: storetest.Main, Op: "xSync", Nth: 1, Code: sqlite3.SQLITE_IOERR_FSYNC},
		{Kind: storetest.Main, Op: "xTruncate", Nth: 1, Code: sqlite3.SQLITE_IOERR_TRUNCATE},
	} {
		t.Run(rule.Op, func(t *testing.T) {
			core, root := openStore(t)
			if rule.Op == "xTruncate" {
				faultExec(t, core.DB, "PRAGMA auto_vacuum=FULL")
				faultExec(t, core.DB, "VACUUM")
				requireFaultValue(t, core.DB, "1", "PRAGMA auto_vacuum")
				faultExec(t, core.DB, "CREATE TABLE io_checkpoint_padding (data BLOB)")
				faultExec(t, core.DB, "INSERT INTO io_checkpoint_padding VALUES(zeroblob(1048576))")
				requireCheckpoint(t, core.DB, "TRUNCATE")
			}
			stageFaultOrdinary(t, core)
			now := receivedAt.Add(time.Hour)
			got, err := core.SettleTelemetry(t.Context(), now, SettleAfter)
			if got.Owned != 1 || err != nil {
				t.Fatalf("checkpoint fixture did not pay: %+v %v", got, err)
			}
			if rule.Op == "xTruncate" {
				faultExec(t, core.DB, "DROP TABLE io_checkpoint_padding")
			}
			v := connectFaultCore(t, core, root)
			live := readFaultCore(t, root)
			before := faultTableState(t, live)
			wal := faultWALSize(t, root)
			v.Arm(rule)
			var busy, log, n int
			err = core.DB.QueryRowContext(t.Context(), "PRAGMA wal_checkpoint(PASSIVE)").Scan(&busy, &log, &n)
			requireFaultCode(t, err, rule.Code)
			requireFaultHit(t, v, rule)
			if s := faultWALSize(t, root); s != wal {
				t.Fatalf("failed checkpoint changed WAL size: %d -> %d", wal, s)
			}
			requireFaultSnapshot(t, live, before)
			reopened := reopenFaultCore(t, crashFaultCopy(t, root))
			requireFaultSnapshot(t, reopened.DB, before)
			requireCheckpoint(t, reopened.DB, "TRUNCATE")
			requireCheckpoint(t, core.DB, "TRUNCATE")
			for _, target := range []*store.Store{reopened, core} {
				r := faultSettle(t, target, now)
				got, err = r.Settle(t.Context())
				if got != (store.TelemetrySettleResult{}) || err != nil {
					t.Fatalf("checkpoint replay changed accounting: %+v %v", got, err)
				}
				requireFaultOrdinary(t, target.DB, true)
				requireFaultValue(t, target.DB, "ok", "PRAGMA integrity_check")
			}
		})
	}
}

func TestTelemetryIOM8ShmMap(t *testing.T) {
	core, root := openStore(t)
	stageFaultOrdinary(t, core)
	now := receivedAt.Add(time.Hour)
	if got, err := core.SettleTelemetry(t.Context(), now, SettleAfter); got.Owned != 1 || err != nil {
		t.Fatalf("shm fixture did not pay: %+v %v", got, err)
	}
	live := readFaultCore(t, root)
	before := faultTableState(t, live)
	// Register a VFS for a fresh handle. An established WAL reader can keep
	// its mapped page and skip xShmMap entirely during the next transaction.
	v := storetest.RegisterFaultVFS(t, root, faultCoreName)
	db, err := sql.Open("sqlite", v.DSN(map[string][]string{"mode": {"rw"}}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rule := storetest.Rule{Kind: storetest.SHM, Op: "xShmMap", Nth: 1, Code: sqlite3.SQLITE_IOERR_SHMMAP}
	saved := core.DB
	core.DB = db
	defer func() { core.DB = saved }()
	v.Arm(rule)
	r := faultSettle(t, core, now)
	r.RefreshSessions = true
	callbacks := 0
	r.SessionsChanged = func(context.Context) error { callbacks++; return nil }
	got, err := r.Settle(t.Context())
	requireFaultCode(t, err, rule.Code)
	requireFaultHit(t, v, rule)
	if got.Owned != 0 || got.Restored != 0 || got.Retracted != 0 || callbacks != 0 || !r.projectionPending {
		t.Fatalf("shm error changed committed counts or lost refresh debt: %+v calls=%d debt=%t", got, callbacks, r.projectionPending)
	}
	requireFaultSnapshot(t, live, before)
	reopened := reopenFaultCore(t, crashFaultCopy(t, root))
	requireFaultSnapshot(t, reopened.DB, before)
	r.Store = reopened
	for pass := 1; pass <= 2; pass++ {
		got, err = r.Settle(t.Context())
		if got != (store.TelemetrySettleResult{Changed: pass == 1}) || err != nil || callbacks != 1 {
			t.Fatalf("shm recovery pass=%d result=%+v err=%v callbacks=%d", pass, got, err, callbacks)
		}
	}
	requireFaultOrdinary(t, reopened.DB, true)
	requireFaultValue(t, reopened.DB, "ok", "PRAGMA integrity_check")
}
