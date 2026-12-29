package scanruntime

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

// The context selects two scheduling points in the caller. The production
// round helpers, SQLite transactions and file and coverage readers are unmodified.
type settlementWindow struct {
	context.Context
	beforeReadiness  func()
	beforeResolution func()
	readinessCalled  sync.Once
	resolutionCalled sync.Once
}

func (c *settlementWindow) Done() <-chan struct{} {
	var stack [32]uintptr
	frames := runtime.CallersFrames(stack[:runtime.Callers(2, stack[:])])
	frame, more := frames.Next()
	if frame.Function != "database/sql.(*DB).conn" {
		return c.Context.Done()
	}
	for more {
		frame, more = frames.Next()
		switch {
		case strings.HasSuffix(frame.Function, "/internal/store.beginTelemetrySettlement"):
			c.readinessCalled.Do(c.beforeReadiness)
			return c.Context.Done()
		case strings.HasSuffix(frame.Function, "/internal/store.(*Store).resolveUsageSettlement"):
			c.resolutionCalled.Do(c.beforeResolution)
			return c.Context.Done()
		}
	}
	return c.Context.Done()
}

// Leave the legacy orphan tuple behind after ingesting a real rollout. A
// rename alone can invalidate readiness after the verified inventory closes.
func TestSettlementPendingVisibility(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		for _, interrupt := range []bool{false, true} {
			name := "resolve"
			if interrupt {
				name = "cancel"
			}
			t.Run(name, func(t *testing.T) {
				f := newBatchRounds(t)
				ctx := t.Context()
				path := f.file("019a1234-abcd-7000-8000-0000000000d1", 7, true)
				f.complete(false)
				parked := path + ".parked"
				if err := os.Rename(path, parked); err != nil {
					t.Fatal(err)
				}
				changeTx(t, f.core.DB, func(tx *sql.Tx) error {
					for _, q := range []string{"DELETE FROM usage_run_sources WHERE path=?", "DELETE FROM usage_source_files WHERE path=?"} {
						if _, err := tx.ExecContext(ctx, q, path); err != nil {
							return err
						}
					}
					return nil
				})
				if ready, err := f.core.TelemetrySourceIdentityReady(ctx); !ready || err != nil || count(t, f.core.DB, "SELECT count(*) FROM usage_events WHERE source_path=?", path) != 1 {
					t.Fatalf("absent orphan ready=%v err=%v", ready, err)
				}
				stageObservation(t, f.core, "waiting", i3aLate)
				reader, err := store.OpenReadOnly(ctx, f.root)
				if err != nil {
					t.Fatal(err)
				}
				defer reader.Close()
				writer, cancel := context.WithCancel(ctx)
				defer cancel()
				var before, during store.SourceCoverage
				var firstErr, secondErr, renameErr error
				probe := &settlementWindow{Context: writer, beforeReadiness: func() {
					before, firstErr = reader.ReadSourceCoverage(ctx)
					renameErr = os.Rename(parked, path)
				}, beforeResolution: func() {
					during, secondErr = reader.ReadSourceCoverage(ctx)
					if interrupt {
						cancel()
					}
				}}
				r := f.run(probe, serving)
				if firstErr != nil || secondErr != nil || renameErr != nil || !r.settlement.committed || !errors.Is(r.settlement.err, store.ErrTelemetrySourceIdentityPending) {
					t.Fatalf("reads=%v/%v rename=%v outcome=%+v", firstErr, secondErr, renameErr, r.settlement)
				}
				for _, view := range []store.SourceCoverage{before, during} {
					if view.InventoryID != r.inventoryID || view.State != "update_pending" || view.Sources != 0 || view.Committed != 0 {
						t.Fatalf("unconfirmed read %+v head=%s", view, r.inventoryID)
					}
				}
				if count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions WHERE observation_key='waiting'") != 0 {
					t.Fatal("pending observation counted")
				}
				if interrupt {
					if !errors.Is(r.settlement.err, context.Canceled) {
						t.Fatalf("lost cancellation %v", r.settlement.err)
					}
					if found, err := f.core.AbandonScanInventories(ctx, r.id); !found || err != nil {
						t.Fatalf("abandon=%v err=%v", found, err)
					}
				}
				if got := f.coverage(f.core); got != "partial" {
					t.Fatalf("pending coverage %s", got)
				}
				if err := os.Rename(path, parked); err != nil {
					t.Fatal(err)
				}
				f.complete(serving)
				if f.coverage(f.core) != "complete" || count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions WHERE observation_key='waiting'") != 1 || count(t, f.core.DB, "SELECT count(*) FROM usage_events WHERE source_path=?", path) != 1 {
					t.Fatal("recovery did not preserve history and count once")
				}
			})
		}
	})
}

// A real process stops immediately after the telemetry commit. No deferred
// rollback, scan cleanup or coverage write can run before the new opener.
func TestSettlementCrashBeforeConfirmation(t *testing.T) {
	const child = "AGENTDECK_TEST_SETTLEMENT_CRASH_HOME"
	if home := os.Getenv(child); home != "" {
		f := openBatchRounds(t, home)
		stageObservation(t, f.core, "confirmed", i3aCounted)
		f.run(&settlementWindow{Context: t.Context(), beforeReadiness: func() {}, beforeResolution: func() { os.Exit(87) }}, true)
		t.Fatal("did not reach committed settlement")
	}
	home := t.TempDir()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSettlementCrashBeforeConfirmation$")
	cmd.Env = append(os.Environ(), child+"="+home)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 87 {
		t.Fatalf("child: %v %s", err, out)
	}
	prepareCrashReplay(t, home, cmd.Process.Pid)
	f := openBatchRounds(t, home)
	if f.coverage(f.core) != "update_pending" || count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions WHERE observation_key='confirmed'") != 1 {
		t.Fatal("lost commit or prematurely published complete")
	}
	if _, err := f.core.AbandonScanInventories(t.Context(), "next"); err != nil || f.coverage(f.core) != "partial" {
		t.Fatalf("recovery: %v", err)
	}
	r := f.complete(true)
	if r.settlement.result.Owned != 0 || count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions") != 1 || f.coverage(f.core) != "complete" {
		t.Fatalf("retry %+v", r.settlement)
	}
}

func TestSettlementBoundaryIsPrivate(t *testing.T) {
	f := newBatchRounds(t)
	ctx := t.Context()
	g, err := f.core.DerivedSnapshotGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	received := time.Date(2026, 10, 1, 1, 2, 3, 0, time.UTC)
	if err = f.core.AcceptInventory(ctx, "old", g.Epoch, nil, received.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err = f.core.FinishInventory(ctx, "old", "complete"); err != nil {
		t.Fatal(err)
	}
	i3aObservation(t, f.core, "due", i3aLate, "due")
	if err = f.core.AcceptInventory(ctx, "new", g.Epoch, nil, received.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	seal, err := f.core.FinishUsageForSettlement(ctx, "new", false)
	if err != nil {
		t.Fatal(err)
	}
	independent, err := store.Open(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer independent.Close()
	if needed, err := independent.TelemetryNeedsInventory(ctx); !needed || err != nil {
		t.Fatalf("independent inventory needed=%v err=%v", needed, err)
	}
	now := received.Add(2 * time.Hour)
	if got, err := independent.SettleTelemetry(ctx, now, time.Minute); err != nil || got != (store.TelemetrySettleResult{}) || count(t, independent.DB, "SELECT count(*) FROM telemetry_contributions") != 0 {
		t.Fatalf("independent settlement consumed unconfirmed proof: %+v %v", got, err)
	}
	got, err, coverageErr := f.core.SettleUsageInventory(ctx, seal, now, time.Minute)
	if err != nil || coverageErr != nil || got.Owned != 1 || f.coverage(independent) != "complete" || count(t, independent.DB, "SELECT count(*) FROM telemetry_contributions") != 1 {
		t.Fatalf("round did not settle once: %+v %v %v", got, err, coverageErr)
	}
}

// The settlement's own synthetic writes can advance the revision. A different
// source write after commit must invalidate even an otherwise successful seal.
func TestSettlementLateWriteRequiresNewRound(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f := newBatchRounds(t)
		stageObservation(t, f.core, "confirmed", i3aLate)
		var writeErr error
		probe := &settlementWindow{Context: t.Context(), beforeReadiness: func() {}, beforeResolution: func() {
			_, writeErr = f.core.DB.ExecContext(t.Context(), `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash) VALUES('/late','i',0,0,'')`)
		}}
		r := f.run(probe, serving)
		if writeErr != nil || !errors.Is(r.settlement.err, store.ErrCoverageConflict) || !r.settlement.committed || r.settlement.result.Owned != 1 || r.snapshot().Usage.State != "failed" || f.coverage(f.core) == "complete" {
			t.Fatalf("write=%v receipt=%+v usage=%+v", writeErr, r.settlement, r.snapshot().Usage)
		}
		if count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions WHERE observation_key='confirmed'") != 1 {
			t.Fatal("lost committed telemetry")
		}
		next := f.complete(serving)
		if next.settlement.result.Owned != 0 || f.coverage(f.core) != "complete" || count(t, f.core.DB, "SELECT count(*) FROM telemetry_contributions") != 1 {
			t.Fatalf("retry %+v", next.settlement)
		}
	})
}
