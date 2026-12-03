package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"modernc.org/sqlite"
)

const finishCoverageRead = "SELECT i.source_count,count(c.source_path)"

// acceptFinishFixture stages a pending inventory with one source; covered
// commits its complete checkpoint.
func acceptFinishFixture(t *testing.T, core *Store, id string, covered bool) {
	t.Helper()
	ctx := context.Background()
	generation, err := core.DerivedSnapshotGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = core.AcceptInventory(ctx, id, generation.Epoch, []InventorySource{{Path: "source", Identity: "identity", End: 123}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !covered {
		return
	}
	tx, err := core.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = CommitSourceCoverage(ctx, tx, id, "source", "identity", 123, 123); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func inventoryState(t *testing.T, db *sql.DB, id string) string {
	t.Helper()
	var state string
	if err := db.QueryRow("SELECT state FROM inventory_runs WHERE inventory_id=?", id).Scan(&state); err != nil {
		t.Fatal(err)
	}
	return state
}

func finishRevision(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	var revision int64
	if err := db.QueryRow("SELECT revision FROM serving_generation WHERE singleton=1").Scan(&revision); err != nil {
		t.Fatal(err)
	}
	return revision
}

func TestFinishInventoryCompleteReservesWriterBeforeCoverageRead(t *testing.T) {
	for _, covered := range []bool{true, false} {
		name := "covered"
		if !covered {
			name = "incomplete"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			d := &settleDriver{match: finishCoverageRead}
			core, base, path := openSettleFixture(t, d)
			acceptFinishFixture(t, core, "finite", covered)
			before := finishRevision(t, base)
			external, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(0)")
			if err != nil {
				t.Fatal(err)
			}
			defer external.Close()
			attempted := 0
			var writerErr error
			d.afterRead = func() {
				attempted++
				_, writerErr = external.ExecContext(ctx, "INSERT INTO external_writer VALUES(1)")
			}
			err = core.FinishInventory(ctx, "finite", "complete")
			if attempted != 1 {
				t.Fatalf("attempts=%d", attempted)
			}
			var busy *sqlite.Error
			if !errors.As(writerErr, &busy) || busy.Code() != 5 {
				t.Fatalf("external writer error = %v, want SQLITE_BUSY while completion holds the writer", writerErr)
			}
			if covered {
				if err != nil {
					t.Fatalf("finish during external write: %v", err)
				}
				if state := inventoryState(t, base, "finite"); state != "complete" {
					t.Fatalf("state=%s", state)
				}
				if after := finishRevision(t, base); after != before+1 {
					t.Fatalf("revision=%d want %d", after, before+1)
				}
			} else {
				if !errors.Is(err, ErrCoverageIncomplete) {
					t.Fatalf("incomplete finish err=%v", err)
				}
				if state := inventoryState(t, base, "finite"); state != "pending" {
					t.Fatalf("incomplete inventory state=%s", state)
				}
				if after := finishRevision(t, base); after != before {
					t.Fatalf("incomplete finish advanced revision %d -> %d", before, after)
				}
			}
			if _, err = external.ExecContext(ctx, "INSERT INTO external_writer VALUES(2)"); err != nil {
				t.Fatalf("writer retained after completion: %v", err)
			}
		})
	}
}

func TestFinishInventoryCompleteCancelsWriterWaitAndRestoresTimeout(t *testing.T) {
	core, base, _ := openSettleFixture(t, &settleDriver{})
	acceptFinishFixture(t, core, "finite", true)
	// One pooled connection also proves completion returns its pinned
	// connection before reclaim needs one.
	core.DB.SetMaxOpenConns(1)
	holder, err := base.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = holder.Exec("INSERT INTO external_writer VALUES(1)"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	err = core.FinishInventory(ctx, "finite", "complete")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("finish while writer held err=%v, want deadline", err)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("cancellation took %s", elapsed)
	}
	if err = holder.Rollback(); err != nil {
		t.Fatal(err)
	}
	if state := inventoryState(t, base, "finite"); state != "pending" {
		t.Fatalf("cancelled finish state=%s", state)
	}
	var timeout int
	if err = core.DB.QueryRowContext(context.Background(), "PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 5000 {
		t.Fatalf("pooled busy_timeout=%d err=%v", timeout, err)
	}
	done, cancelDone := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelDone()
	if err = core.FinishInventory(done, "finite", "complete"); err != nil {
		t.Fatalf("finish after writer released: %v", err)
	}
	if state := inventoryState(t, base, "finite"); state != "complete" {
		t.Fatalf("state=%s", state)
	}
}
