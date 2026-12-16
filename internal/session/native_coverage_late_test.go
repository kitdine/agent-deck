package session

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
	"modernc.org/sqlite"
)

var registerSessionCoverageChange sync.Once

func TestUnchangedNativeCoverageLateChangeFallsBack(t *testing.T) {
	registerSessionCoverageChange.Do(func() {
		sqlite.MustRegisterScalarFunction("session_coverage_append", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			path, size := args[0].(string), args[1].(int64)
			f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
			if err != nil {
				return nil, err
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil || info.Size() != size {
				return nil, err
			}
			_, err = f.WriteString(proofStep(2, "Late"))
			return nil, err
		})
	})
	ctx := t.Context()
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	for _, id := range []string{"ahead", "zhealth"} {
		fixture.Row(t, f.summary, id, f.root, "")
		fixture.Log(t, f.root, id, platform.AntigravityPrimaryLog, proofStep(1, id))
	}
	f.scan(t, false)
	captured, err := ingest.Discover(f.home)
	if err != nil || len(captured) != 3 || captured[1].Path != f.path {
		t.Fatalf("sources=%+v, err=%v", captured, err)
	}
	paths, err := sessionSources(f.home, captured)
	if err != nil {
		t.Fatal(err)
	}
	if unchanged, err := unchangedSources(ctx, f.index.DB, paths); err != nil || !unchanged {
		t.Fatalf("fixture misses fast path: %t %v", unchanged, err)
	}
	epoch, err := f.index.SessionIndexEpoch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	entries := make([]store.InventorySource, 0, len(captured))
	for _, src := range captured {
		entries = append(entries, store.InventorySource{Path: src.Path, Identity: src.Identity, End: src.Size})
	}
	const id = "late-cover"
	if err := f.index.AcceptInventory(ctx, id, epoch, entries, time.Now()); err != nil {
		t.Fatal(err)
	}
	quote := func(value string) string {
		return fmt.Sprintf("CAST(X'%x' AS TEXT)", value)
	}
	// First row is written after unchangedSetCurrent validates all files.
	// Mutate the second file before the per-row observation reaches it.
	query := fmt.Sprintf(`CREATE TRIGGER late_coverage AFTER UPDATE ON source_domain_checkpoints
		WHEN NEW.source_path=%s BEGIN SELECT session_coverage_append(%s,%d); END`,
		quote(captured[0].Path), quote(f.path), captured[1].Size)
	if _, err := f.index.DB.Exec(query); err != nil {
		t.Fatal(err)
	}
	options := f.options
	options.PreparedSources, options.CoverageInventoryID = captured, id
	result, scanErr := ScanWithOptions(ctx, f.index.DB, f.home, options)
	failed := ingest.SourceFailures(scanErr)
	cache := options.Failures.Snapshot(captured)
	coverage, err := f.index.ReadSourceCoverage(ctx)
	if err != nil || !errors.Is(scanErr, ingest.ErrSourceChanged) || len(failed) != 1 || failed[0].Path != f.path ||
		len(cache) != 1 || !cache[f.path].Retry || coverage.Committed != 2 || result.Sources != 0 || result.Skipped != 3 {
		t.Fatalf("result=%+v error=%v cache=%v coverage=%+v read=%v", result, scanErr, cache, coverage, err)
	}
	var cursor int64
	if err := f.index.DB.QueryRow("SELECT cursor FROM session_sources WHERE source_path=?", f.path).Scan(&cursor); err != nil || cursor != captured[1].Size {
		t.Fatalf("failed source advanced: %d %v", cursor, err)
	}
	if _, err := f.index.DB.Exec("DROP TRIGGER late_coverage"); err != nil {
		t.Fatal(err)
	}
	f.scan(t, false)
	f.search(t, "Late", 1)
	info, err := os.Stat(f.path)
	if err != nil || info.Size() <= cursor || len(options.Failures.Snapshot(captured)) != 0 {
		t.Fatalf("retry did not settle the change: %v", err)
	}
}
