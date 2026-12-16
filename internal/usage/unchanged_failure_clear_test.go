package usage

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"modernc.org/sqlite"
)

// summaryWriteFixture has three committed native sources. z grows after the
// first scan, and Antigravity then writes its shared summary database for an
// unrelated conversation while the accepted round runs, so every native
// observation of that round fails, a and cursor while their logs are
// unchanged.
type summaryWriteFixture struct {
	log   usageProofLog
	paths map[string]string
}

func newSummaryWriteFixture(t *testing.T) summaryWriteFixture {
	t.Helper()
	ctx := t.Context()
	first := fixture.Planner(1, 11, "")
	log := newUsageProofLog(t, first)
	paths := map[string]string{"cursor": log.path}
	for _, id := range []string{"a", "z"} {
		fixture.Row(t, log.summary, id, "", "")
		paths[id] = fixture.Log(t, log.root, id, platform.AntigravityPrimaryLog, first)
	}
	log.scan(t)
	fixture.Append(t, paths["z"], fixture.Planner(2, 12, ""))
	inv, _, co := settlementInventory(t, log, 0)
	acceptUsageCoverage(t, log.s, "summary-write", inv)
	// The new conversation has no log yet. Later inventories list it.
	fixture.Row(t, log.summary, "other", "", "")
	paths["other"] = platform.AntigravityLogPath(log.root, "other", platform.AntigravityPrimaryLog)
	co.Start(ctx)
	changes, scanErr := log.s.ScanInventory(ctx, inv)
	co.Close()
	f := summaryWriteFixture{log, paths}
	reported := failedPaths(scanErr)
	if !slices.Equal(reported, f.sorted("a", "cursor", "z")) || !errors.Is(scanErr, ingest.ErrSourceChanged) || changes["imported"] != 0 {
		t.Fatalf("summary write round: changes=%v errors=%v", changes, scanErr)
	}
	f.requireRetained(t, "a", "cursor", "z")
	return f
}

func failedPaths(err error) []string {
	var paths []string
	for _, failure := range ingest.SourceFailures(err) {
		paths = append(paths, failure.Path)
	}
	slices.Sort(paths)
	return paths
}

func (f summaryWriteFixture) sorted(ids ...string) []string {
	paths := make([]string, 0, len(ids))
	for _, id := range ids {
		paths = append(paths, f.paths[id])
	}
	slices.Sort(paths)
	return paths
}

func (f summaryWriteFixture) sources(t *testing.T) []ingest.Source {
	t.Helper()
	sources, err := ingest.Discover(f.log.s.Home)
	if err != nil {
		t.Fatal(err)
	}
	return sources
}

// requireRetained checks the live cache and what a scan would persist.
func (f summaryWriteFixture) requireRetained(t *testing.T, ids ...string) {
	t.Helper()
	cache := f.log.s.Failures.Snapshot(f.sources(t))
	cached := make([]string, 0, len(cache))
	for path, failure := range cache {
		if !failure.Retry || failure.Replay || failure.Issue.Reason != "source_changed" {
			t.Fatalf("cached failure of %s = %+v", path, failure)
		}
		cached = append(cached, path)
	}
	slices.Sort(cached)
	if !slices.Equal(cached, f.sorted(ids...)) || f.log.s.Failures.NeedsRetry() != (len(ids) != 0) {
		t.Fatalf("cached=%v want %v", cache, ids)
	}
}

// requireSettled is what doctor and watch read after the round saved its
// cache: no source issue, and no failure that forces the next scan.
func (f summaryWriteFixture) requireSettled(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	f.requireRetained(t)
	if err := f.log.s.Store.SaveSourceFailures(ctx, ingest.ConsumerUsage, f.log.s.Failures, f.sources(t)); err != nil {
		t.Fatal(err)
	}
	issues, err := f.log.s.Store.SourceIssues(ctx)
	if err != nil || len(issues) != 0 {
		t.Fatalf("doctor source issues=%v err=%v", issues, err)
	}
	saved, err := f.log.s.Store.LoadSourceFailures(ctx, ingest.ConsumerUsage)
	if err != nil || saved.NeedsRetry() {
		t.Fatalf("saved failures force a rescan: %v", err)
	}
}

// coverageRound plans, accepts and scans one managed round.
func (f summaryWriteFixture) coverageRound(t *testing.T, ctx context.Context, id string) (map[string]int, error) {
	t.Helper()
	inv, _, co := settlementInventory(t, f.log, 0)
	acceptUsageCoverage(t, f.log.s, id, inv)
	co.Start(ctx)
	defer co.Close()
	return f.log.s.ScanInventory(ctx, inv)
}

// Two later accepted rounds confirm the unchanged sources, the first together
// with z's healthy increment. Each confirmation clears the failure it proves
// stale, so neither doctor nor watch keeps reporting the summary write.
func TestSummaryWriteCoverageFailuresClearAfterConfirmation(t *testing.T) {
	ctx := t.Context()
	f := newSummaryWriteFixture(t)
	for round, imported := range []int{1, 0} {
		changes, err := f.coverageRound(t, ctx, fmt.Sprintf("confirm-%d", round))
		coverage, coverErr := f.log.s.Store.ReadSourceCoverage(ctx)
		if err != nil || changes["imported"] != imported || coverErr != nil || coverage.Sources != 4 || coverage.Committed != coverage.Sources {
			t.Fatalf("round %d: changes=%v err=%v coverage=%+v (%v)", round, changes, err, coverage, coverErr)
		}
		f.requireSettled(t)
	}
}

// A confirmation that does not commit proves nothing. A failed commit, a
// storage error after an earlier entry of the block was confirmed, and a
// cancellation after the last one all keep the earlier failures.
func TestSummaryWriteCoverageFailuresSurviveUncommittedConfirmation(t *testing.T) {
	registerCoverageCancellation.Do(func() {
		sqlite.MustRegisterScalarFunction("cancel_usage_coverage", 0, func(_ *sqlite.FunctionContext, _ []driver.Value) (driver.Value, error) {
			cancelCoverageScan()
			return nil, nil
		})
	})
	for _, mode := range []string{"commit", "sqlite", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f := newSummaryWriteFixture(t)
			// a sorts before cursor in the accepted inventory, so the
			// failure follows a's confirmed coverage in the same block.
			last := fmt.Sprintf("CAST(X'%x' AS TEXT)", f.paths["cursor"])
			var query string
			switch mode {
			case "commit":
				query = `CREATE TABLE coverage_commit_parent(id INTEGER PRIMARY KEY);
					CREATE TABLE coverage_commit_gate(parent INTEGER REFERENCES coverage_commit_parent(id) DEFERRABLE INITIALLY DEFERRED);
					CREATE TRIGGER coverage_commit_failure AFTER UPDATE ON source_domain_checkpoints
					BEGIN INSERT INTO coverage_commit_gate VALUES(1); END`
			case "sqlite":
				query = `CREATE TRIGGER coverage_failure BEFORE UPDATE ON source_domain_checkpoints
					WHEN NEW.source_path=` + last + ` BEGIN SELECT RAISE(ABORT,'coverage storage failure'); END`
			case "canceled":
				cancelCoverageScan = cancel
				t.Cleanup(func() { cancelCoverageScan = nil })
				query = `CREATE TRIGGER coverage_cancel AFTER UPDATE ON source_domain_checkpoints
					WHEN NEW.source_path=` + last + ` BEGIN SELECT cancel_usage_coverage(); END`
			}
			if _, err := f.log.s.Store.DB.Exec(query); err != nil {
				t.Fatal(err)
			}
			changes, err := f.coverageRound(t, ctx, "uncommitted")
			if err == nil || ingest.IsSourceReadError(err) || changes != nil {
				t.Fatalf("changes=%v err=%v", changes, err)
			}
			switch mode {
			case "commit":
				if !strings.Contains(err.Error(), "FOREIGN KEY") {
					t.Fatal(err)
				}
			case "sqlite":
				if !strings.Contains(err.Error(), "coverage storage failure") {
					t.Fatal(err)
				}
			case "canceled":
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			}
			f.requireRetained(t, "a", "cursor", "z")
		})
	}
}

// A scan without a coverage inventory, as the CLI and watch run it, skips
// unchanged sources unread. One that still holds a retryable failure is
// observed again: a repeated failure stays recorded and is reported with the
// scan, and a clean observation clears it.
func TestUnchangedSourceFailuresRetryWithoutCoverage(t *testing.T) {
	ctx := t.Context()
	f := newSummaryWriteFixture(t)
	f.log.s.Coordinator, f.log.s.CoverageInventoryID = nil, ""
	inv, err := f.log.s.Inventory(ctx)
	if err != nil || !slices.Equal(inv.Appended, []string{f.paths["z"]}) {
		t.Fatalf("inventory=%+v err=%v", inv, err)
	}
	fixture.Row(t, f.log.summary, "still-writing", "", "")
	changes, scanErr := f.log.s.ScanInventory(ctx, inv)
	if !slices.Equal(failedPaths(scanErr), f.sorted("a", "cursor", "other", "z")) || !errors.Is(scanErr, ingest.ErrSourceChanged) ||
		changes["imported"] != 0 || !ingest.NeedsRetry(scanErr) {
		t.Fatalf("changes=%v errors=%v", changes, scanErr)
	}
	f.requireRetained(t, "a", "cursor", "other", "z")
	for round, imported := range []int{1, 0} {
		changes, err := f.log.s.Scan(ctx)
		if err != nil || changes["imported"] != imported {
			t.Fatalf("round %d: changes=%v err=%v", round, changes, err)
		}
		f.requireSettled(t)
	}
}
