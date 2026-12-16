package session

import (
	"slices"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
)

// newSessionSummaryWrite runs an accepted round of three unchanged native
// sources while Antigravity writes and removes a summary row of another
// conversation. The fast path falls back, and the per-source scan records
// every native observation of the round.
func newSessionSummaryWrite(t *testing.T) (*sessionProofFixture, map[string]string) {
	t.Helper()
	ctx := t.Context()
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	paths := map[string]string{"cursor": f.path}
	for _, id := range []string{"ahead", "zhealth"} {
		fixture.Row(t, f.summary, id, f.root, "")
		paths[id] = fixture.Log(t, f.root, id, platform.AntigravityPrimaryLog, proofStep(1, id))
	}
	f.scan(t, false)
	captured, err := ingest.Discover(f.home)
	if err != nil || len(captured) != 3 {
		t.Fatalf("sources=%v err=%v", captured, err)
	}
	epoch, err := f.index.SessionIndexEpoch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	entries := make([]store.InventorySource, 0, len(captured))
	for _, src := range captured {
		entries = append(entries, store.InventorySource{Path: src.Path, Identity: src.Identity, End: src.Size})
	}
	if err = f.index.AcceptInventory(ctx, "summary-write", epoch, entries, time.Now()); err != nil {
		t.Fatal(err)
	}
	fixture.Row(t, f.summary, "transient", f.root, "")
	if _, err = f.summary.Exec("DELETE FROM conversation_summaries WHERE conversation_id='transient'"); err != nil {
		t.Fatal(err)
	}
	options := f.options
	options.PreparedSources, options.CoverageInventoryID = captured, "summary-write"
	_, scanErr := ScanWithOptions(ctx, f.index.DB, f.home, options)
	if failed := ingest.SourceFailures(scanErr); len(failed) != 3 {
		t.Fatalf("summary write round: %v", scanErr)
	}
	requireSessionFailures(t, f, 3)
	return f, paths
}

func requireSessionFailures(t *testing.T, f *sessionProofFixture, want int) {
	t.Helper()
	sources, err := ingest.Discover(f.home)
	if err != nil {
		t.Fatal(err)
	}
	cache := f.options.Failures.Snapshot(sources)
	for path, failure := range cache {
		if !failure.Retry || failure.Issue.Reason != "source_changed" {
			t.Fatalf("cached failure of %s = %+v", path, failure)
		}
	}
	if len(cache) != want || f.options.Failures.NeedsRetry() != (want != 0) {
		t.Fatalf("cache=%v want %d", cache, want)
	}
}

// The later rounds observe the unchanged sources again. The unchanged set
// proof and a per-source confirmation each clear the failures they prove
// stale; a source that grew is read again.
func TestSessionSummaryWriteFailuresClearAfterConfirmation(t *testing.T) {
	for _, mode := range []string{"fast_path", "per_source"} {
		t.Run(mode, func(t *testing.T) {
			f, paths := newSessionSummaryWrite(t)
			want := ScanResult{Skipped: 3}
			if mode == "per_source" {
				fixture.Append(t, paths["zhealth"], proofStep(2, "Grown"))
				want = ScanResult{Sources: 1, Documents: 1, Skipped: 2}
			}
			if result := f.scan(t, false); result != want {
				t.Fatalf("round took the wrong path: %+v", result)
			}
			requireSessionFailures(t, f, 0)
			if result := f.scan(t, false); result.Skipped != 3 {
				t.Fatalf("settled round left the fast path: %+v", result)
			}
			requireSessionFailures(t, f, 0)
		})
	}
}

// A fast path whose coverage confirmation does not commit keeps them.
func TestSessionSummaryWriteFailuresSurviveFailedConfirmation(t *testing.T) {
	ctx := t.Context()
	f, _ := newSessionSummaryWrite(t)
	captured, err := ingest.Discover(f.home)
	if err != nil {
		t.Fatal(err)
	}
	epoch, err := f.index.SessionIndexEpoch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	entries := make([]store.InventorySource, 0, len(captured))
	for _, src := range captured {
		entries = append(entries, store.InventorySource{Path: src.Path, Identity: src.Identity, End: src.Size})
	}
	if err = f.index.AcceptInventory(ctx, "uncommitted", epoch, entries, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err = f.index.DB.Exec(`CREATE TRIGGER coverage_failure BEFORE UPDATE ON source_domain_checkpoints
		BEGIN SELECT RAISE(ABORT,'coverage storage failure'); END`); err != nil {
		t.Fatal(err)
	}
	options := f.options
	options.PreparedSources, options.CoverageInventoryID = captured, "uncommitted"
	result, scanErr := ScanWithOptions(ctx, f.index.DB, f.home, options)
	if scanErr == nil || ingest.IsSourceReadError(scanErr) || !slices.Equal([]int{result.Sources, result.Skipped}, []int{0, 0}) {
		t.Fatalf("result=%+v err=%v", result, scanErr)
	}
	requireSessionFailures(t, f, 3)
}
