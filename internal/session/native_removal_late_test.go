package session

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"modernc.org/sqlite"
)

var registerNativeRemovalChange sync.Once

func TestScanKeepsIndependentSessionRemovalAndReadIssue(t *testing.T) {
	registerNativeRemovalChange.Do(func() {
		sqlite.MustRegisterScalarFunction("restore_missing_transcript", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			return nil, os.WriteFile(args[0].(string), []byte(proofStep(1, "Reappeared")), 0600)
		})
	})
	ctx := t.Context()
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	fixture.Row(t, f.summary, "good-removal", f.root, "")
	fixture.Row(t, f.summary, "raced-removal", f.root, "")
	good := fixture.Log(t, f.root, "good-removal", platform.AntigravityPrimaryLog, proofStep(1, "Good"))
	raced := fixture.Log(t, f.root, "raced-removal", platform.AntigravityPrimaryLog, proofStep(1, "Raced"))
	f.scan(t, false)
	priorSources, err := ingest.Discover(f.home)
	if err != nil {
		t.Fatal(err)
	}
	cache := f.options.Failures
	for _, src := range priorSources {
		if src.Path == good || src.Path == raced {
			cache.Remember(src, ingest.SourceFailure(src, ingest.ErrSourceChanged), f.home, false)
		}
	}
	prior := cache.Snapshot(priorSources)
	if !prior[good].Retry || !prior[raced].Retry {
		t.Fatalf("missing initial failures: %+v", prior)
	}
	for _, path := range []string{good, raced} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.summary.Exec("DELETE FROM conversation_summaries WHERE conversation_id IN ('good-removal', 'raced-removal')"); err != nil {
		t.Fatal(err)
	}
	sources, err := ingest.Discover(f.home)
	if err != nil || len(sources) != 1 || sources[0].Path != f.path {
		t.Fatalf("inventory = %+v %v", sources, err)
	}
	fixture.Append(t, f.path, proofStep(2, "Late"))
	// Simulate the external writer recreating one admitted removal after the
	// SQL deletion is staged, without changing the shared summary.
	trigger := fmt.Sprintf(`CREATE TRIGGER raced_delete AFTER DELETE ON session_sources
		WHEN OLD.source_path=CAST(X'%x' AS TEXT) BEGIN SELECT restore_missing_transcript(OLD.source_path); END`, raced)
	if _, err := f.index.DB.Exec(trigger); err != nil {
		t.Fatal(err)
	}
	options := f.options
	options.PreparedSources = sources
	result, scanErr := ScanWithOptions(ctx, f.index.DB, f.home, options)
	failures := ingest.SourceFailures(scanErr)
	want := map[string]bool{raced: true, f.path: true}
	for _, failure := range failures {
		delete(want, failure.Path)
	}
	var goodRows, racedRows int
	if err := f.index.DB.QueryRow("SELECT count(*) FROM session_sources WHERE source_path=?", good).Scan(&goodRows); err != nil {
		t.Fatal(err)
	}
	if err := f.index.DB.QueryRow("SELECT count(*) FROM session_sources WHERE source_path=?", raced).Scan(&racedRows); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(scanErr, ingest.ErrSourceChanged) || len(failures) != 2 || len(want) != 0 || goodRows != 0 || racedRows != 1 || result.Removed != 1 {
		t.Fatalf("issues=%v good rows=%d raced rows=%d result=%+v", failures, goodRows, racedRows, result)
	}
	if err := f.core.SaveSourceFailures(ctx, ingest.ConsumerSession, cache, sources); err != nil {
		t.Fatal(err)
	}
	saved, err := f.core.LoadSourceFailures(ctx, ingest.ConsumerSession)
	if err != nil {
		t.Fatal(err)
	}
	got := saved.Snapshot(priorSources)
	if got[raced] != prior[raced] || saved.CanLendAntigravity(raced) || !saved.CanLendAntigravity(good) {
		t.Fatalf("confirmed and rejected session removals settled incorrectly: %+v", got)
	}
}

func TestAntigravitySessionRebuildRollbackKeepsUnconfirmedRemovalFailure(t *testing.T) {
	ctx := t.Context()
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	fixture.Row(t, f.summary, "removed", f.root, "")
	removed := fixture.Log(t, f.root, "removed", platform.AntigravityPrimaryLog, proofStep(1, "Removed"))
	f.scan(t, false)
	priorSources, err := ingest.Discover(f.home)
	if err != nil {
		t.Fatal(err)
	}
	cache := f.options.Failures
	for _, src := range priorSources {
		if src.Path == removed {
			cache.Remember(src, ingest.SourceFailure(src, ingest.ErrSourceChanged), f.home, false)
		}
	}
	prior := cache.Snapshot(priorSources)[removed]
	if !prior.Retry {
		t.Fatal("missing initial failure for removal")
	}
	if err := os.Remove(removed); err != nil {
		t.Fatal(err)
	}
	if _, err := f.summary.Exec("DELETE FROM conversation_summaries WHERE conversation_id='removed'"); err != nil {
		t.Fatal(err)
	}
	options := f.options
	options.PreparedSources, err = ingest.Discover(f.home)
	if err != nil || len(options.PreparedSources) != 1 || options.PreparedSources[0].Path != f.path {
		t.Fatalf("rebuild inventory = %+v, err = %v", options.PreparedSources, err)
	}
	options.Progress = &proofRebuildProgress{afterWrite: func() {
		fixture.Log(t, f.root, "proof", platform.AntigravityPrimaryLog, proofStep(2, "Rewrite"))
	}}
	if _, err = RebuildWithOptions(ctx, f.index.DB, f.home, options); !errors.Is(err, ingest.ErrSourceChanged) {
		t.Fatalf("expected source validation to roll back the rebuild: %v", err)
	}
	var rows int
	if err := f.index.DB.QueryRow("SELECT count(*) FROM session_sources WHERE source_path=?", removed).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("rolled-back removal rows = %d, err = %v", rows, err)
	}
	if err := f.core.SaveSourceFailures(ctx, ingest.ConsumerSession, cache, options.PreparedSources); err != nil {
		t.Fatal(err)
	}
	saved, err := f.core.LoadSourceFailures(ctx, ingest.ConsumerSession)
	if err != nil {
		t.Fatal(err)
	}
	if got := saved.Snapshot(priorSources)[removed]; got != prior || saved.CanLendAntigravity(removed) {
		t.Fatalf("rebuild rollback lost the unconfirmed removal failure: got %+v, want %+v", got, prior)
	}
}
