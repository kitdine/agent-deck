package store

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func TestGuardianCoverageReadTx(t *testing.T) {
	ctx := context.Background()
	root, writer, _ := servingTestStores(t)
	reader, err := OpenReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	reader.DB.SetMaxOpenConns(1)
	generation, err := writer.DerivedSnapshotGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	source := InventorySource{Path: "rollout", Identity: "generation", End: 123}
	freeze := func(before, after, id string, sources, committed int, commit func()) {
		t.Helper()
		tx, err := reader.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		first, err := reader.ReadSourceCoverageTx(ctx, tx)
		if err != nil || first.State != before {
			t.Fatalf("before: %+v %v", first, err)
		}
		commit()
		again, err := reader.ReadSourceCoverageTx(ctx, tx)
		if err != nil || first != again {
			t.Fatalf("snapshot changed: %+v to %+v %v", first, again, err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		next, err := reader.ReadSourceCoverage(ctx)
		if err != nil || next.State != after || next.ObservedAt == "" {
			t.Fatalf("next: %+v %v", next, err)
		}
		if next.InventoryID != id || next.Sources != sources || next.Committed != committed {
			t.Fatalf("wrong source counts: %+v", next)
		}
	}
	freeze("unknown", "update_pending", "first", 1, 0, func() {
		if err := writer.AcceptInventory(ctx, "first", generation.Epoch, []InventorySource{source}, time.Now()); err != nil {
			t.Fatal(err)
		}
	})
	freeze("update_pending", "partial", "first", 1, 1, func() {
		tx, err := writer.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err := CommitSourceCoverage(ctx, tx, "first", source.Path, source.Identity, source.End, source.End); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	})
	freeze("partial", "complete", "first", 1, 1, func() {
		if err := writer.FinishInventory(ctx, "first", "complete"); err != nil {
			t.Fatal(err)
		}
	})
	freeze("complete", "update_pending", "second", 0, 0, func() {
		if err := writer.AcceptInventory(ctx, "second", generation.Epoch, nil, time.Now()); err != nil {
			t.Fatal(err)
		}
	})
}
