package scanruntime

import (
	"database/sql/driver"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
	"modernc.org/sqlite"
)

var registerReceiptCoverageChange sync.Once

func TestUnchangedCoverageLateSourceInTerminalReceipt(t *testing.T) {
	registerReceiptCoverageChange.Do(func() {
		sqlite.MustRegisterScalarFunction("receipt_coverage_append", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			f, err := os.OpenFile(args[0].(string), os.O_WRONLY|os.O_APPEND, 0)
			if err != nil {
				return nil, err
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil || info.Size() != args[1].(int64) {
				return nil, err
			}
			_, err = f.WriteString(fixture.Planner(2, 12, ""))
			return nil, err
		})
	})
	ctx, root := t.Context(), acpStateRoot(t)
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rootPath := fixture.Roots(t, home)[0]
	summary := fixture.Summary(t, rootPath, true)
	first := fixture.Planner(1, 11, "")
	var paths []string
	for _, id := range []string{"ahealthy", "blate", "chealthy", "zappended"} {
		fixture.Row(t, summary, id, "", "")
		paths = append(paths, fixture.Log(t, rootPath, id, platform.AntigravityPrimaryLog, first))
	}
	if result := acpRound(t, home, root); result.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("seed round: %+v", result)
	}
	writer, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writer.Close() })
	// The first usage row's coverage update is after planning and before the
	// later source's coverage validation, inside the same coverage block.
	trigger := fmt.Sprintf(`CREATE TRIGGER late_receipt_coverage AFTER UPDATE ON source_domain_checkpoints
		WHEN NEW.source_path=CAST(X'%x' AS TEXT) BEGIN
		SELECT receipt_coverage_append(CAST(X'%x' AS TEXT),%d); END`, paths[0], paths[1], len(first))
	if _, err := writer.DB.Exec(trigger); err != nil {
		t.Fatal(err)
	}
	fixture.Append(t, paths[3], fixture.Planner(2, 12, ""))
	accepted, err := ingest.Discover(home)
	if err != nil || len(accepted) != len(paths) {
		t.Fatalf("accepted=%v error=%v", accepted, err)
	}
	const roundID = "late-usage-coverage"
	recoverAcceptedRound(t, home, root, roundID)
	journal, err := openReceiptJournal(root)
	if err != nil {
		t.Fatal(err)
	}
	final, found := journal.get("receipt-" + roundID)
	if !found || !final.RoundTerminal || final.State != receiptTerminal || final.Result == nil {
		t.Fatalf("missing durable terminal: %+v", final)
	}
	wantIssue := ingest.SourceIssue{Path: "transcript.jsonl", Category: "transcript", Reason: "source_changed"}
	if err = final.Result.ErrorFor(ScopeBoth); err != nil || !slices.Equal(final.Result.Usage.Issues, []ingest.SourceIssue{wantIssue}) ||
		final.Result.Usage.Changes["files"] != 4 || final.Result.Usage.Changes["imported"] != 1 {
		t.Fatalf("terminal=%+v err=%v", final.Result.Usage, err)
	}
	failures, err := writer.LoadSourceFailures(ctx, ingest.ConsumerUsage)
	if err != nil {
		t.Fatal(err)
	}
	cached := failures.Snapshot(accepted)
	coverage, err := writer.ReadSourceCoverage(ctx)
	if err != nil || coverage.State != "partial" || coverage.Committed != 3 ||
		len(cached) != 1 || cached[paths[1]].Issue != wantIssue || !cached[paths[1]].Retry {
		t.Fatalf("cache=%v coverage=%+v err=%v", cached, coverage, err)
	}
	for index, path := range paths {
		var status string
		err := writer.DB.QueryRow(`SELECT state FROM source_domain_checkpoints WHERE inventory_id=? AND source_path=?`, coverage.InventoryID, path).Scan(&status)
		want := "complete"
		if index == 1 {
			want = "failed"
		}
		if err != nil || status != want {
			t.Fatalf("source %d coverage=%q want=%q (%v)", index, status, want, err)
		}
	}
	if _, err := writer.DB.Exec("DROP TRIGGER late_receipt_coverage"); err != nil {
		t.Fatal(err)
	}
	next := acpRound(t, home, root)
	coverage, err = writer.ReadSourceCoverage(ctx)
	if next.ErrorFor(ScopeBoth) != nil || len(next.Usage.Issues) != 0 || next.Usage.Changes["imported"] != 1 ||
		err != nil || coverage.State != "complete" || coverage.Committed != len(paths) {
		t.Fatalf("next terminal=%+v coverage=%+v err=%v", next.Usage, coverage, err)
	}
}

func TestServingCoverageLateSourceKeepsHistoryBatch(t *testing.T) {
	ctx := t.Context()
	home, root := t.TempDir(), acpStateRoot(t)
	native := fixture.Roots(t, home)[0]
	summary := fixture.Summary(t, native, true)
	day := time.Now().AddDate(0, 0, 2)
	old := day.AddDate(0, 0, -3)
	first, next := fixture.Planner(1, 11, ""), fixture.Planner(2, 12, "")
	paths := make(map[string]string)
	for _, id := range []string{"ahealthy", "blate", "chealthy", "zolder"} {
		fixture.Row(t, summary, id, "", "")
		path := fixture.Log(t, native, id, platform.AntigravityPrimaryLog, first)
		paths[id] = path
		stamp := day
		if id == "zolder" {
			stamp = old
		}
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if initial := acpRound(t, home, root); initial.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("seed: %+v", initial)
	}
	fixture.Append(t, paths["zolder"], next)
	if err := os.Chtimes(paths["zolder"], old, old); err != nil {
		t.Fatal(err)
	}
	r := newRound(home)
	r.serving = true
	r.cacheNow = func() time.Time { return day }
	var batches []int
	r.beforeServingBatch = func(index int) {
		batches = append(batches, index)
		if index == 0 {
			fixture.Append(t, paths["blate"], next)
		}
	}
	r.execute(ctx, root, false)
	result, err := r.wait(ctx, ScopeBoth)
	if err != nil || result.ErrorFor(ScopeBoth) != nil || !slices.Equal(batches, []int{0, 1}) ||
		!slices.Equal(result.Usage.Issues, []ingest.SourceIssue{{Path: "transcript.jsonl", Category: "transcript", Reason: "source_changed"}}) ||
		result.Usage.Changes["imported"] != 1 || result.Usage.Changes["files"] != 4 {
		t.Fatalf("serving batches=%v result=%+v err=%v", batches, result, err)
	}
	coverage, err := acpOpen(t, root).core.ReadSourceCoverage(ctx)
	if err != nil || coverage.State != "partial" || coverage.Committed != 3 {
		t.Fatalf("serving usage coverage=%+v err=%v", coverage, err)
	}
}
