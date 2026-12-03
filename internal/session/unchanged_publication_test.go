package session

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

// publicationFixture holds two ordinary Codex sources whose checkpoints are
// committed. Source a sorts first, so its reduction completes before the
// writer reservation that the hook observes.
type publicationFixture struct {
	ctx      context.Context
	t        *testing.T
	home     string
	a, b     string
	db       *store.Store
	state    string
	acceptAt time.Time
}

func publicationLine(text string) string {
	return `{"type":"visible_user_prompt","payload":{"text":"` + text + `"}}` + "\n"
}

func newPublicationFixture(t *testing.T) *publicationFixture {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	f := &publicationFixture{ctx: ctx, t: t, home: filepath.Join(root, "home"), acceptAt: time.Now()}
	dir := filepath.Join(f.home, ".codex", "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f.a, f.b = filepath.Join(dir, "a.jsonl"), filepath.Join(dir, "b.jsonl")
	for path, id := range map[string]string{f.a: "a", f.b: "b"} {
		body := `{"type":"session_meta","payload":{"session_id":"` + id + `"}}` + "\n" + publicationLine(id+"original")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.state = filepath.Join(root, "state")
	db, err := store.OpenSessions(ctx, f.state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f.db = db
	if _, err = Scan(ctx, db.DB, f.home); err != nil {
		t.Fatal(err)
	}
	return f
}

// accept records the current files as the accepted inventory id.
func (f *publicationFixture) accept(id string) []ingest.Source {
	f.t.Helper()
	sources, err := ingest.Discover(f.home)
	if err != nil || len(sources) != 2 || !sources[0].Stable || !sources[1].Stable {
		f.t.Skipf("stable file generations unavailable: %#v %v", sources, err)
	}
	var epoch int64
	if err = f.db.DB.QueryRowContext(f.ctx, `SELECT epoch FROM session_index_generation WHERE singleton=1`).Scan(&epoch); err != nil {
		f.t.Fatal(err)
	}
	var inventory []store.InventorySource
	for _, src := range sources {
		inventory = append(inventory, store.InventorySource{Path: src.Path, Identity: src.Identity, End: src.Size})
	}
	if err = f.db.AcceptInventory(f.ctx, id, epoch, inventory, f.acceptAt); err != nil {
		f.t.Fatal(err)
	}
	return sources
}

func (f *publicationFixture) appendTo(path, text string) {
	f.t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err = file.WriteString(publicationLine(text)); err != nil {
		f.t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		f.t.Fatal(err)
	}
}

// rewrite replaces a's committed record in place with one of the same size.
func (f *publicationFixture) rewrite() {
	f.t.Helper()
	body, err := os.ReadFile(f.a)
	if err != nil {
		f.t.Fatal(err)
	}
	if err = os.WriteFile(f.a, []byte(strings.Replace(string(body), "aoriginal", "amodified", 1)), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// duringFirstReservation runs change once, while the first publication
// waits for the writer, after every earlier reduction has finished.
func (f *publicationFixture) duringFirstReservation(change func()) {
	f.t.Helper()
	original := beginSessionPublication
	f.t.Cleanup(func() { beginSessionPublication = original })
	done := false
	beginSessionPublication = func(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
		if !done {
			done = true
			change()
		}
		return original(ctx, db)
	}
}

func (f *publicationFixture) cursor(path string) int64 {
	f.t.Helper()
	var cursor int64
	if err := f.db.DB.QueryRowContext(f.ctx, "SELECT cursor FROM session_sources WHERE source_path=?", path).Scan(&cursor); err != nil {
		f.t.Fatal(err)
	}
	return cursor
}

func (f *publicationFixture) found(query string) bool {
	f.t.Helper()
	docs, err := Search(f.ctx, f.db.DB, query)
	if err != nil {
		f.t.Fatal(err)
	}
	return len(docs) > 0
}

func (f *publicationFixture) committed() int {
	f.t.Helper()
	coverage, err := f.db.ReadSourceCoverage(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	return coverage.Committed
}

func (f *publicationFixture) failedPath(err error) string {
	f.t.Helper()
	failures := ingest.SourceFailures(err)
	if !ingest.IsSourceReadError(err) || len(failures) != 1 {
		f.t.Fatalf("want one source failure, got %v", err)
	}
	return failures[0].Path
}

// The pipeline's unchanged publication confirms coverage only with evidence
// that still holds under the writer. A source rewritten while the writer was
// awaited fails alone; the appended source beside it still publishes.
func TestUnchangedPublicationRejectsSourceChangedWhileWriterAwaited(t *testing.T) {
	f := newPublicationFixture(t)
	f.appendTo(f.b, "bappended")
	f.accept("inventory")
	cursor := f.cursor(f.a)
	f.duringFirstReservation(f.rewrite)
	_, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{CoverageInventoryID: "inventory"})
	if path := f.failedPath(err); path != f.a {
		t.Fatalf("failed source=%s want %s", path, f.a)
	}
	if f.committed() != 1 || !f.found("bappended") {
		t.Fatalf("other source did not continue: committed=%d", f.committed())
	}
	if f.cursor(f.a) != cursor || !f.found("aoriginal") || f.found("amodified") {
		t.Fatalf("changed source lost its committed rows or cursor: cursor=%d want=%d", f.cursor(f.a), cursor)
	}
}

// An ordinary append while the writer was awaited still proves the accepted
// range: only the captured range is confirmed, and the next round reads the
// suffix.
func TestUnchangedPublicationConfirmsCapturedRangeAfterAppendWhileWriterAwaited(t *testing.T) {
	f := newPublicationFixture(t)
	f.appendTo(f.b, "bappended")
	f.accept("inventory")
	cursor := f.cursor(f.a)
	f.duringFirstReservation(func() { f.appendTo(f.a, "aappended") })
	if _, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{CoverageInventoryID: "inventory"}); err != nil {
		t.Fatalf("append while writer awaited: %v", err)
	}
	if f.committed() != 2 || f.cursor(f.a) != cursor || f.found("aappended") || !f.found("bappended") {
		t.Fatalf("captured range not confirmed alone: committed=%d cursor=%d want=%d", f.committed(), f.cursor(f.a), cursor)
	}
	if _, err := Scan(f.ctx, f.db.DB, f.home); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(f.a)
	if err != nil {
		t.Fatal(err)
	}
	if !f.found("aappended") || !f.found("aoriginal") || f.cursor(f.a) != info.Size() {
		t.Fatalf("next round did not read the suffix: cursor=%d size=%d", f.cursor(f.a), info.Size())
	}
}

// The whole-set fast path confirms its proof under the writer too. A source
// rewritten while the writer was awaited sends the set to the normal scan,
// where that source fails alone and the unchanged one is covered.
func TestUnchangedSetFastPathRejectsSourceChangedWhileWriterAwaited(t *testing.T) {
	f := newPublicationFixture(t)
	captured := f.accept("inventory")
	paths, err := sessionSources(f.home, captured)
	if err != nil {
		t.Fatal(err)
	}
	if ok, checkErr := unchangedSources(f.ctx, f.db.DB, paths); checkErr != nil || !ok {
		t.Fatalf("fixture is not on the fast path: %t %v", ok, checkErr)
	}
	cursor := f.cursor(f.a)
	f.duringFirstReservation(f.rewrite)
	_, err = ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{PreparedSources: captured, CoverageInventoryID: "inventory"})
	if path := f.failedPath(err); path != f.a {
		t.Fatalf("failed source=%s want %s", path, f.a)
	}
	if f.committed() != 1 {
		t.Fatalf("stale fast-path coverage confirmed: committed=%d", f.committed())
	}
	if f.cursor(f.a) != cursor || !f.found("aoriginal") || f.found("amodified") || !f.found("boriginal") {
		t.Fatalf("committed rows or cursor changed: cursor=%d want=%d", f.cursor(f.a), cursor)
	}
}
