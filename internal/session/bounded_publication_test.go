package session

import (
	"errors"
	"os"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

// A direct inventory call without a coordinator keeps its fast path bounded:
// an ordinary append while the writer is awaited confirms the captured range
// of both sources, and the next round reads the suffix.
func TestInventoryFastPathAppendWhileWriterAwaitedKeepsCapturedRange(t *testing.T) {
	f := newPublicationFixture(t)
	captured := f.accept("first")
	cursor := f.cursor(f.a)
	f.duringFirstReservation(func() { f.appendTo(f.a, "aappended") })
	if _, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{PreparedSources: captured, CoverageInventoryID: "first"}); err != nil {
		t.Fatalf("append while the fast path awaited the writer: %v", err)
	}
	if f.committed() != 2 || f.cursor(f.a) != cursor || f.found("aappended") || !f.found("aoriginal") || !f.found("boriginal") {
		t.Fatalf("round 1 committed=%d cursor=%d want=%d", f.committed(), f.cursor(f.a), cursor)
	}

	next := f.accept("second")
	if _, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{PreparedSources: next, CoverageInventoryID: "second"}); err != nil {
		t.Fatalf("round 2: %v", err)
	}
	info, err := os.Stat(f.a)
	if err != nil {
		t.Fatal(err)
	}
	if f.committed() != 2 || f.cursor(f.a) != info.Size() || !f.found("aappended") {
		t.Fatalf("round 2 committed=%d cursor=%d want=%d", f.committed(), f.cursor(f.a), info.Size())
	}
}

// The range read of a changed bounded source happens with the writer
// released: while it runs, an independent small write transaction acquires
// the writer at once. The source then publishes only its captured range.
func TestBoundedRangeProofRunsWithoutTheWriter(t *testing.T) {
	f := newPublicationFixture(t)
	f.appendTo(f.a, "afirst")
	captured := f.accept("inventory")
	other, err := store.OpenSessions(f.ctx, f.state)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	f.duringFirstReservation(func() { f.appendTo(f.a, "asecond") })
	original := beforeRangeReprove
	t.Cleanup(func() { beforeRangeReprove = original })
	reproved := 0
	beforeRangeReprove = func() {
		reproved++
		conn, connErr := other.DB.Conn(f.ctx)
		if connErr != nil {
			t.Error(connErr)
			return
		}
		defer conn.Close()
		// No busy wait: the transaction must find the writer free now.
		for _, statement := range []string{"PRAGMA busy_timeout=0", "BEGIN IMMEDIATE", "UPDATE session_sources SET cursor=cursor WHERE 0", "COMMIT"} {
			if _, execErr := conn.ExecContext(f.ctx, statement); execErr != nil {
				t.Errorf("independent write during range read: %s: %v", statement, execErr)
				_, _ = conn.ExecContext(f.ctx, "ROLLBACK")
				return
			}
		}
	}
	if _, err = ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{PreparedSources: captured, CoverageInventoryID: "inventory"}); err != nil {
		t.Fatalf("append while the writer was awaited: %v", err)
	}
	if reproved != 1 {
		t.Fatalf("range reads outside the writer=%d want 1", reproved)
	}
	var want int64
	for _, src := range captured {
		if src.Path == f.a {
			want = src.Size
		}
	}
	if f.committed() != 2 || f.cursor(f.a) != want || !f.found("afirst") || f.found("asecond") {
		t.Fatalf("captured range not published alone: committed=%d cursor=%d want=%d", f.committed(), f.cursor(f.a), want)
	}
}

func TestBoundedInventoryPreservesNewerCheckpoint(t *testing.T) {
	for _, tc := range []struct {
		name            string
		waitForWriter   bool
		appendAfterward bool
	}{
		{name: "newer-checkpoint-before-reduction", appendAfterward: true},
		{name: "newer-checkpoint-during-writer-wait", waitForWriter: true, appendAfterward: true},
		{name: "newer-checkpoint-already-matches-file", waitForWriter: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPublicationFixture(t)
			f.appendTo(f.a, "acaptured")
			captured := f.accept("old")

			var newerCursor int64
			publishNewer := func() {
				f.appendTo(f.a, "acommitted")
				if _, err := Scan(f.ctx, f.db.DB, f.home); err != nil {
					t.Fatalf("publish newer checkpoint: %v", err)
				}
				newerCursor = f.cursor(f.a)
				if !f.found("acommitted") {
					t.Fatal("newer scan did not commit the appended document")
				}
				if tc.appendAfterward {
					f.appendTo(f.a, "adeferred")
				}
			}
			if tc.waitForWriter {
				f.duringFirstReservation(publishNewer)
			} else {
				publishNewer()
			}

			_, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{
				PreparedSources: captured, CoverageInventoryID: "old",
			})
			cursor := f.cursor(f.a)
			if newerCursor == 0 || cursor != newerCursor || !f.found("acommitted") || f.found("adeferred") {
				t.Fatalf("old inventory changed the newer checkpoint: err=%v cursor=%d want=%d", err, cursor, newerCursor)
			}
			if !errors.Is(err, ingest.ErrSourceChanged) || f.failedPath(err) != f.a {
				t.Fatalf("old inventory did not defer only the changed source: %v", err)
			}
			var coverageState string
			if err := f.db.DB.QueryRowContext(f.ctx, "SELECT state FROM source_domain_checkpoints WHERE inventory_id=? AND source_path=?", "old", f.a).Scan(&coverageState); err != nil {
				t.Fatal(err)
			}
			if coverageState != "pending" || f.committed() != 1 || !f.found("boriginal") {
				t.Fatalf("old inventory coverage for a=%s committed=%d want pending and 1", coverageState, f.committed())
			}

			fresh := f.accept("fresh")
			if _, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{
				PreparedSources: fresh, CoverageInventoryID: "fresh",
			}); err != nil {
				t.Fatalf("fresh inventory: %v", err)
			}
			info, err := os.Stat(f.a)
			if err != nil {
				t.Fatal(err)
			}
			if f.committed() != 2 || f.cursor(f.a) != info.Size() || !f.found("acommitted") || f.found("adeferred") != tc.appendAfterward {
				t.Fatalf("fresh inventory did not finish: committed=%d cursor=%d want=%d", f.committed(), f.cursor(f.a), info.Size())
			}
		})
	}
}

func TestBoundedInventoryRebuildsCapturedTruncation(t *testing.T) {
	f := newPublicationFixture(t)
	end := f.cursor(f.a)
	f.appendTo(f.a, "aoldtail")
	if _, err := Scan(f.ctx, f.db.DB, f.home); err != nil {
		t.Fatal(err)
	}
	if f.cursor(f.a) <= end || !f.found("aoldtail") {
		t.Fatal("full scan did not index the tail before truncation")
	}
	if err := os.Truncate(f.a, end); err != nil {
		t.Fatal(err)
	}

	captured := f.accept("truncated")
	if _, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{
		PreparedSources: captured, CoverageInventoryID: "truncated",
	}); err != nil {
		t.Fatalf("current truncated inventory: %v", err)
	}
	if f.committed() != 2 || f.cursor(f.a) != end || f.found("aoldtail") || !f.found("aoriginal") {
		t.Fatalf("truncated inventory did not rebuild: committed=%d cursor=%d want=%d", f.committed(), f.cursor(f.a), end)
	}
}
