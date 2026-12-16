package scanruntime

import (
	"database/sql/driver"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
	"modernc.org/sqlite"
)

var registerReceiptSettlementFixture sync.Once

func TestMultiSourceTerminalReceipt(t *testing.T) {
	registerReceiptSettlementFixture.Do(func() {
		sqlite.MustRegisterScalarFunction("receipt_settlement_append", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			f, err := os.OpenFile(args[0].(string), os.O_WRONLY|os.O_APPEND, 0)
			if err != nil {
				return nil, err
			}
			defer f.Close()
			_, err = f.WriteString(fixture.Planner(4, 14, ""))
			return nil, err
		})
	})
	t.Run("only_first_changes", func(t *testing.T) { checkMultiSourceTerminalReceipt(t, 1) })
	t.Run("same_public_issue", func(t *testing.T) { checkMultiSourceTerminalReceipt(t, 2) })
}

func checkMultiSourceTerminalReceipt(t *testing.T, wantFailed int) {
	t.Helper()
	ctx, root := t.Context(), acpStateRoot(t)
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	native := fixture.Roots(t, home)[0]
	summary := fixture.Summary(t, native, true)
	var paths []string
	for _, id := range []string{"synthetic-first", "synthetic-second"} {
		fixture.Row(t, summary, id, "", "")
		paths = append(paths, fixture.Log(t, native, id, platform.AntigravityPrimaryLog, fixture.Planner(1, 11, "")))
	}
	initial := acpRound(t, home, root)
	if err := initial.ErrorFor(ScopeBoth); err != nil {
		t.Fatal(err)
	}
	db := acpOpen(t, root)
	writable, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writable.Close() })
	condition := ""
	if wantFailed == 1 {
		condition = "WHEN NEW.session_id='synthetic-first'"
	}
	if _, err := writable.DB.Exec(`CREATE TRIGGER receipt_interleave AFTER UPDATE ON usage_source_files ` + condition +
		` BEGIN SELECT receipt_settlement_append(NEW.path); END`); err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		fixture.Append(t, p, "torn\n"+fixture.Planner(3, 13, ""))
	}
	sources, err := ingest.Discover(home)
	if err != nil || len(sources) != len(paths) {
		t.Fatalf("inventory: %v %v", sources, err)
	}
	id := "multi-source-settlement"
	recoverAcceptedRound(t, home, root, id)
	journal, err := openReceiptJournal(root)
	if err != nil {
		t.Fatal(err)
	}
	final, found := journal.get("receipt-" + id)
	if !found || !final.RoundTerminal || final.State != receiptTerminal || final.Result == nil {
		t.Fatalf("terminal receipt: %+v", final)
	}
	result := final.Result
	issues := result.Usage.Issues
	wantIssue := ingest.SourceIssue{Path: "transcript.jsonl", Category: "transcript", Reason: "source_changed"}
	wantIssues := []ingest.SourceIssue{wantIssue}
	wantCommitted := len(paths) - wantFailed
	if err := result.ErrorFor(ScopeBoth); err != nil || !slices.Equal(issues, wantIssues) ||
		result.Usage.Changes["malformed"] != wantCommitted || result.Usage.Changes["imported"] != wantCommitted {
		t.Fatalf("usage terminal: %+v %v", result.Usage, err)
	}
	cache, err := db.core.LoadSourceFailures(ctx, ingest.ConsumerUsage)
	if err != nil {
		t.Fatal(err)
	}
	failed := cache.Snapshot(sources)
	coverage, err := db.core.ReadSourceCoverage(ctx)
	if err != nil || coverage.State != "partial" || coverage.Committed != wantCommitted || len(failed) != wantFailed {
		t.Fatalf("coverage %+v, failures %v: %v", coverage, failed, err)
	}
	for index, path := range paths {
		record, cached := failed[path]
		var state string
		err := db.core.DB.QueryRow(`SELECT state FROM source_domain_checkpoints WHERE inventory_id=? AND source_path=?`, coverage.InventoryID, path).Scan(&state)
		wantState := "complete"
		if index < wantFailed {
			wantState = "failed"
		}
		if err != nil || state != wantState || cached != (index < wantFailed) ||
			(cached && (!record.Retry || record.Issue != wantIssue)) {
			t.Fatalf("path=%d coverage state=%q cached issue=%+v receipt=%v: %v", index, state, record, issues, err)
		}
	}
	diagnostics, err := db.core.SourceIssues(ctx)
	if err != nil || !slices.Equal(diagnostics, wantIssues) {
		t.Fatalf("source health diagnostics: %+v %v", diagnostics, err)
	}

	if _, err := writable.DB.Exec("DROP TRIGGER receipt_interleave"); err != nil {
		t.Fatal(err)
	}
	finalRound := acpRound(t, home, root)
	if err := finalRound.ErrorFor(ScopeBoth); err != nil || len(finalRound.Usage.Issues) != 0 ||
		finalRound.Usage.Changes["malformed"] != wantFailed {
		t.Fatalf("convergence: %+v %v", finalRound, err)
	}
	coverage, err = db.core.ReadSourceCoverage(ctx)
	if err != nil || coverage.State != "complete" || coverage.Committed != 2 {
		t.Fatalf("converged coverage %+v: %v", coverage, err)
	}
}
