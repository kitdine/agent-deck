package usage

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
	"modernc.org/sqlite"
)

func acceptUsageCoverage(t *testing.T, service *Service, id string, inv Inventory) {
	t.Helper()
	ctx := t.Context()
	generation, err := service.Store.DerivedSnapshotGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	entries := make([]store.InventorySource, 0, len(inv.Entries))
	for _, source := range inv.Entries {
		entries = append(entries, store.InventorySource{Path: source.Path, Identity: source.Identity, End: source.Size})
	}
	if err = service.Store.AcceptInventory(ctx, id, generation.Epoch, entries, time.Now()); err != nil {
		t.Fatal(err)
	}
	service.CoverageInventoryID = id
}

var registerCoverageCacheObservation sync.Once
var coverageCacheSize func() int

func TestUnchangedNativeCoverageSettlesOtherSources(t *testing.T) {
	registerCoverageCacheObservation.Do(func() {
		sqlite.MustRegisterScalarFunction("coverage_cache_size", 0, func(_ *sqlite.FunctionContext, _ []driver.Value) (driver.Value, error) {
			return int64(coverageCacheSize()), nil
		})
	})
	for _, mode := range []string{"one_late", "two_late", "with_removal_issue", "across_blocks"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			first, second := fixture.Planner(1, 11, ""), fixture.Planner(2, 12, "")
			log := newUsageProofLog(t, first)
			paths := map[string]string{"cursor": log.path}
			for _, id := range []string{"a", "peer", "z"} {
				fixture.Row(t, log.summary, id, "", "")
				paths[id] = fixture.Log(t, log.root, id, platform.AntigravityPrimaryLog, first)
			}
			var removal string
			if mode == "with_removal_issue" {
				fixture.Row(t, log.summary, "removal", "", "")
				removal = fixture.Log(t, log.root, "removal", platform.AntigravityPrimaryLog, first)
			}
			if mode == "across_blocks" {
				for i := range writeTxRows {
					writeSource(t, filepath.Join(log.s.Home, ".claude", "projects", "p", fmt.Sprintf("%04d.jsonl", i)),
						claudeUser(fmt.Sprintf("coverage-%d", i), "2026-10-08T12:00:00Z", "hello"))
				}
			}
			log.scan(t)
			if removal != "" {
				if _, err := log.summary.Exec("DELETE FROM conversation_summaries WHERE conversation_id='removal'"); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(removal); err != nil {
					t.Fatal(err)
				}
			}
			fixture.Append(t, paths["z"], second)
			inv, sources, co := settlementInventory(t, log, 0)
			if !slices.Equal(inv.Appended, []string{paths["z"]}) || len(inv.Added)+len(inv.Mutated) != 0 ||
				(removal != "" && !slices.Equal(inv.Removed, []string{removal})) {
				t.Fatalf("fixture skipped planning boundary: %+v", inv)
			}
			if mode == "across_blocks" {
				// The coverage input follows inventory order. Ensure that a
				// good row precedes the failed row and a second block follows.
				inv.Entries = slices.DeleteFunc(inv.Entries, func(entry InventoryEntry) bool { return entry.Path == paths["cursor"] })
				for _, src := range sources {
					if src.Path == paths["cursor"] {
						inv.Entries = slices.Insert(inv.Entries, writeTxRows/2, inventoryEntry(src))
					}
				}
			}
			acceptUsageCoverage(t, log.s, "late", inv)
			if mode == "one_late" {
				coverageCacheSize = func() int { return len(log.s.Failures.Snapshot(sources)) }
				t.Cleanup(func() { coverageCacheSize = nil })
				trigger := fmt.Sprintf(`CREATE TRIGGER inspect_coverage_failure AFTER UPDATE ON source_domain_checkpoints
					WHEN NEW.source_path=CAST(X'%x' AS TEXT) AND coverage_cache_size()<>0
					BEGIN SELECT RAISE(ABORT, 'coverage registered a failure while the writer was open'); END`, paths["peer"])
				if _, err := log.s.Store.DB.Exec(trigger); err != nil {
					t.Fatal(err)
				}
			}
			latePaths := []string{log.path}
			if mode == "two_late" {
				latePaths = append(latePaths, paths["peer"])
			}
			for _, path := range latePaths {
				fixture.Append(t, path, second)
			}
			wantedPaths := append([]string(nil), latePaths...)
			if removal != "" {
				// The removal was accepted while missing. Reappearing invalidates
				// its true absence proof, even without restoring the summary.
				fixture.Log(t, log.root, "removal", platform.AntigravityPrimaryLog, first)
				wantedPaths = append(wantedPaths, removal)
			}
			wantFailures := make(map[string]bool, len(wantedPaths))
			for _, path := range wantedPaths {
				wantFailures[path] = true
			}
			var progress []ScanProgress
			log.s.Progress = churnProgress{update: func(p ScanProgress) { progress = append(progress, p) }}
			var reduced []string
			log.s.ReduceWorkers = 1
			log.s.afterSourceReduced = func(path string) { reduced = append(reduced, path) }
			co.Start(ctx)
			changes, scanErr := log.s.ScanInventory(ctx, inv)
			reported := ingest.SourceFailures(scanErr)
			cache := log.s.Failures.Snapshot(sources)
			if len(reported) != len(wantedPaths) || len(cache) != len(latePaths) || !slices.Equal(reduced, []string{paths["z"]}) ||
				changes["imported"] != 1 || changes["files"] != len(inv.Entries) {
				t.Fatalf("changes=%v errors=%v cache=%v reduced=%v", changes, reported, cache, reduced)
			}
			for _, failed := range reported {
				if !wantFailures[failed.Path] || !errors.Is(failed, ingest.ErrSourceChanged) {
					t.Fatalf("unexpected or duplicate failure: %v", failed)
				}
				delete(wantFailures, failed.Path)
			}
			if len(progress) == 0 {
				t.Fatal("missing progress")
			}
			last := progress[len(progress)-1]
			if last.Total != len(inv.Entries) || last.Processed != len(inv.Entries)-len(latePaths) || last.Skipped != last.Processed-1 {
				t.Fatalf("final progress counted a failed source: %+v", last)
			}
			if err := log.s.Store.MarkInventorySourceFailures(ctx, "late", scanErr); err != nil {
				t.Fatal(err)
			}
			coverage, err := log.s.Store.ReadSourceCoverage(ctx)
			if err != nil || coverage.Committed != len(inv.Entries)-len(latePaths) {
				t.Fatalf("coverage=%+v %v", coverage, err)
			}
			for _, path := range latePaths {
				state := ""
				err := log.s.Store.DB.QueryRow("SELECT state FROM source_domain_checkpoints WHERE inventory_id='late' AND source_path=?", path).Scan(&state)
				if err != nil || state != "failed" || !cache[path].Retry || cache[path].Replay {
					t.Fatalf("coverage=%q cached=%+v (%v)", state, cache[path], err)
				}
			}
			co.Close()
			log.s.Coordinator, log.s.Progress, log.s.afterSourceReduced = nil, nil, nil
			log.s.CoverageInventoryID = ""
			if removal != "" {
				if err := os.Remove(removal); err != nil {
					t.Fatal(err)
				}
			}
			next, err := log.s.Scan(ctx)
			if err != nil || next["imported"] != len(latePaths) || log.s.Failures.NeedsRetry() {
				t.Fatalf("next round did not append the failed sources: %+v %v", next, err)
			}
		})
	}
}

var registerCoverageCancellation sync.Once
var cancelCoverageScan context.CancelFunc

func TestUnchangedCoverageKeepsDomainErrors(t *testing.T) {
	registerCoverageCancellation.Do(func() {
		sqlite.MustRegisterScalarFunction("cancel_usage_coverage", 0, func(_ *sqlite.FunctionContext, _ []driver.Value) (driver.Value, error) {
			cancelCoverageScan()
			return nil, nil
		})
	})
	for _, mode := range []string{"sqlite", "checkpoint", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			first, next := fixture.Planner(1, 11, ""), fixture.Planner(2, 12, "")
			log := newUsageProofLog(t, first)
			fixture.Row(t, log.summary, "a", "", "")
			early := fixture.Log(t, log.root, "a", platform.AntigravityPrimaryLog, first)
			fixture.Row(t, log.summary, "z", "", "")
			z := fixture.Log(t, log.root, "z", platform.AntigravityPrimaryLog, first)
			log.scan(t)
			fixture.Append(t, z, next)
			inv, sources, co := settlementInventory(t, log, 0)
			acceptUsageCoverage(t, log.s, "hard", inv)
			fixture.Append(t, early, next)
			var query string
			switch mode {
			case "sqlite":
				query = `CREATE TRIGGER coverage_failure BEFORE UPDATE ON source_domain_checkpoints
					BEGIN SELECT RAISE(ABORT,'coverage storage failure'); END`
			case "checkpoint":
				query = `UPDATE usage_source_files SET parser_version=0 WHERE session_id='cursor'`
			case "canceled":
				cancelCoverageScan = cancel
				t.Cleanup(func() { cancelCoverageScan = nil })
				query = `CREATE TRIGGER coverage_cancel AFTER UPDATE ON source_domain_checkpoints
					BEGIN SELECT cancel_usage_coverage(); END`
			}
			if _, err := log.s.Store.DB.Exec(query); err != nil {
				t.Fatal(err)
			}
			co.Start(ctx)
			changes, err := log.s.ScanInventory(ctx, inv)
			got, readErr := loadUsageCheckpoint(t.Context(), log.s.Store.DB, z)
			coverage, coverErr := log.s.Store.ReadSourceCoverage(t.Context())
			if err == nil || ingest.IsSourceReadError(err) || changes != nil ||
				readErr != nil || got.cursor != int64(len(first)) || coverErr != nil || coverage.Committed != 0 ||
				len(log.s.Failures.Snapshot(sources)) != 1 {
				t.Fatalf("hard error=%v changes=%v cursor=%d (%v) coverage=%+v (%v)", err, changes, got.cursor, readErr, coverage, coverErr)
			}
			switch mode {
			case "sqlite":
				if !strings.Contains(err.Error(), "coverage storage failure") {
					t.Fatal(err)
				}
			case "checkpoint":
				if !errors.Is(err, errUsageSourceChanged) {
					t.Fatal(err)
				}
			case "canceled":
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			}
		})
	}
}
