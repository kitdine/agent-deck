package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestResolveUsageSettlement(t *testing.T) {
	ctx := t.Context()
	_, core, index := servingTestStores(t)
	g, err := core.DerivedSnapshotGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	revision := func() int64 {
		t.Helper()
		var rev int64
		if err := core.DB.QueryRow("SELECT revision FROM serving_generation WHERE singleton=1").Scan(&rev); err != nil {
			t.Fatal(err)
		}
		return rev
	}
	accept := func(id string, at time.Time) {
		t.Helper()
		if err := core.AcceptInventory(ctx, id, g.Epoch, nil, at); err != nil {
			t.Fatal(err)
		}
	}
	prior := time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)
	accept("previous", prior)
	if err := core.FinishInventory(ctx, "previous", "complete"); err != nil {
		t.Fatal(err)
	}
	accept("current", prior.Add(time.Hour))
	before := revision()
	current, err := core.FinishUsageForSettlement(ctx, "current", false)
	if err != nil || revision() != before || inventoryStates(t, core)["current"] != "pending" {
		t.Fatalf("seal=%v revision=%d want pending, revision %d", err, revision(), before)
	}
	if _, err := index.FinishUsageForSettlement(ctx, "current", false); !errors.Is(err, ErrCoverageConflict) {
		t.Fatalf("session seal: %v", err)
	}
	if err := core.resolveUsageSettlement(ctx, &UsageSettlement{core: core, id: "previous", epoch: g.Epoch, revision: before}, true); !errors.Is(err, ErrCoverageConflict) {
		t.Fatalf("stale head: %v", err)
	}
	if revision() != before || inventoryStates(t, core)["previous"] != "complete" {
		t.Fatal("stale withdrawal modified prior evidence")
	}
	ownershipExec(t, core.DB, `CREATE TRIGGER refuse_revision BEFORE UPDATE ON serving_generation BEGIN SELECT RAISE(ABORT,'refuse revision'); END`)
	if err := core.resolveUsageSettlement(ctx, current, true); err == nil || !strings.Contains(err.Error(), "refuse revision") {
		t.Fatalf("revision failure %v", err)
	}
	if revision() != before || inventoryStates(t, core)["current"] != "pending" {
		t.Fatal("revision failure did not roll back coverage")
	}
	ownershipExec(t, core.DB, "DROP TRIGGER refuse_revision")
	for range 2 {
		if err := core.resolveUsageSettlement(ctx, current, true); err != nil {
			t.Fatal(err)
		}
		if state := inventoryStates(t, core); state["previous"] != "complete" || state["current"] != "partial" || coverageHead(t, core) != "current" || revision() != before+1 {
			t.Fatalf("state=%v revision=%d want %d", state, revision(), before+1)
		}
	}
	if err := core.FinishInventory(ctx, "current", "partial"); err == nil {
		t.Fatal("ordinary finish rewrote a terminal inventory")
	}
	var boundary string
	if err := core.DB.QueryRow("SELECT max(captured_at) FROM inventory_runs i WHERE " + telemetryInventoryBoundary).Scan(&boundary); err != nil || boundary != prior.Format(time.RFC3339Nano) {
		t.Fatalf("boundary=%s err=%v", boundary, err)
	}
	if err := index.resolveUsageSettlement(ctx, current, true); !errors.Is(err, ErrCoverageConflict) {
		t.Fatalf("session store: %v", err)
	}
	accept("next", prior.Add(2*time.Hour))
	if err := core.resolveUsageSettlement(ctx, current, true); !errors.Is(err, ErrCoverageConflict) {
		t.Fatalf("late partial accepted: %v", err)
	}
	next, err := core.FinishUsageForSettlement(ctx, "next", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"failed", "paused", "complete", "update_pending", "partial"} {
		ownershipExec(t, core.DB, "UPDATE inventory_runs SET state=? WHERE inventory_id='next'", state)
		if err := core.resolveUsageSettlement(ctx, next, true); !errors.Is(err, ErrCoverageConflict) {
			t.Fatalf("rewrote %s: %v", state, err)
		}
	}
	ownershipExec(t, core.DB, "UPDATE inventory_runs SET state='pending',epoch=epoch+1 WHERE inventory_id='next'")
	if err := core.resolveUsageSettlement(ctx, next, false); !errors.Is(err, ErrCoverageConflict) {
		t.Fatalf("stale epoch: %v", err)
	}
	ownershipExec(t, core.DB, "UPDATE inventory_runs SET epoch=epoch-1 WHERE inventory_id='next'")
	ownershipExec(t, core.DB, "INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash) VALUES('/late','i',0,0,'')")
	if err := core.resolveUsageSettlement(ctx, next, false); !errors.Is(err, ErrCoverageConflict) {
		t.Fatalf("stale revision: %v", err)
	}
	if _, err, coverageErr := core.SettleUsageInventory(ctx, next, time.Now(), time.Minute); !errors.Is(err, ErrCoverageConflict) || coverageErr != nil || inventoryStates(t, core)["next"] != "pending" {
		t.Fatalf("stale settlement: %v %v", err, coverageErr)
	}
	if _, err := core.AbandonScanInventories(ctx, "next"); err != nil {
		t.Fatal(err)
	}
	accept("retry", prior.Add(3*time.Hour))
	retry, err := core.FinishUsageForSettlement(ctx, "retry", false)
	if err != nil {
		t.Fatal(err)
	}
	before = revision()
	if _, err, coverageErr := core.SettleUsageInventory(ctx, retry, time.Now(), time.Minute); err != nil || coverageErr != nil || len(inventoryStates(t, core)) != 1 || inventoryStates(t, core)["retry"] != "complete" || revision() != before+1 {
		t.Fatalf("retry failed: %v %v %v revision=%d", err, coverageErr, inventoryStates(t, core), revision())
	}
	if _, err, _ := core.SettleUsageInventory(ctx, retry, time.Now(), time.Minute); !errors.Is(err, ErrCoverageConflict) || revision() != before+1 {
		t.Fatalf("duplicate settlement: %v", err)
	}
}

// A write between rounds can mark a complete inventory update_pending.
// It is still a valid time boundary for the telemetry ownership query.
func TestSettlementRetainsPriorTelemetryBoundary(t *testing.T) {
	ctx := t.Context()
	_, core, _ := servingTestStores(t)
	g, err := core.DerivedSnapshotGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	if err := core.AcceptInventory(ctx, "old", g.Epoch, nil, at); err != nil {
		t.Fatal(err)
	}
	if err := core.FinishInventory(ctx, "old", "complete"); err != nil {
		t.Fatal(err)
	}
	ownershipExec(t, core.DB, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash) VALUES('/fresh','i',0,0,'')`)
	if state := inventoryStates(t, core)["old"]; state != "update_pending" {
		t.Fatalf("setup old state: %q", state)
	}
	for i, id := range []string{"abandon", "new", "again"} {
		if err := core.AcceptInventory(ctx, id, g.Epoch, nil, at.Add(time.Duration(i+1)*time.Hour)); err != nil {
			t.Fatal(err)
		}
		seal, err := core.FinishUsageForSettlement(ctx, id, false)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if _, err = core.AbandonScanInventories(ctx, id); err != nil {
				t.Fatal(err)
			}
			if states := inventoryStates(t, core); states["old"] != "update_pending" || states[id] != "paused" {
				t.Fatalf("lost previous proof after interruption: %v", states)
			}
			continue
		}
		if err := core.resolveUsageSettlement(ctx, seal, true); err != nil {
			t.Fatal(err)
		}
		if states := inventoryStates(t, core); len(states) != 2 || states["old"] != "update_pending" || states[id] != "partial" {
			t.Fatalf("lost earlier telemetry boundary or leaked runs: %v", states)
		}
	}
}

func TestSettlementRejectsSupersededFinish(t *testing.T) {
	_, core, _ := servingTestStores(t)
	ctx := t.Context()
	g, err := core.DerivedSnapshotGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"old", "current"} {
		if err = core.AcceptInventory(ctx, id, g.Epoch, nil, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = core.FinishUsageForSettlement(ctx, "old", false); !errors.Is(err, ErrCoverageConflict) {
		t.Fatalf("stale finish got %v", err)
	}
	if states := inventoryStates(t, core); states["old"] != "pending" || states["current"] != "pending" || coverageHead(t, core) != "current" {
		t.Fatalf("stale finish changed %v", states)
	}
}
