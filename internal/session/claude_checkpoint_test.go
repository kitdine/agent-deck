package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

func claudeLine(id, text string) string {
	return `{"type":"user","sessionId":"` + id + `","timestamp":"2026-08-11T00:00:00Z","cwd":"/work/p","message":{"content":"` + text + `"}}` + "\n"
}

// newClaudeFixture commits two plain Claude sources, whose checkpoints carry
// no whole accepted digest. a holds body; b holds one record.
func newClaudeFixture(t *testing.T, body string) *publicationFixture {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	f := &publicationFixture{ctx: ctx, t: t, home: filepath.Join(root, "home"), acceptAt: time.Now()}
	dir := filepath.Join(f.home, ".claude", "projects", "p")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f.a, f.b = filepath.Join(dir, "a.jsonl"), filepath.Join(dir, "b.jsonl")
	for path, contents := range map[string]string{f.a: body, f.b: claudeLine("b", "boriginal")} {
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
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
	var prefix string
	if err = db.DB.QueryRowContext(ctx, "SELECT prefix_hash FROM session_sources WHERE source_path=?", f.a).Scan(&prefix); err != nil {
		t.Fatal(err)
	}
	if _, encoded, _ := ingest.UnpackPrefix(prefix); encoded != "" {
		t.Fatalf("Claude checkpoint unexpectedly has a whole digest: %q", prefix)
	}
	return f
}

func (f *publicationFixture) appendClaude(path, text string) {
	f.t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err = file.WriteString(claudeLine("a", text)); err != nil {
		f.t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		f.t.Fatal(err)
	}
}

// capturedEnd confirms the round kept a at its accepted end with the
// suffix unread, and that the next round reads the suffix.
func (f *publicationFixture) confirmsCapturedEndThenReadsSuffix(err error, end int64, present string) {
	f.t.Helper()
	if err != nil {
		f.t.Fatalf("healthy append after capture: %v", err)
	}
	if f.committed() != 2 || f.cursor(f.a) != end || !f.found(present) || f.found("adeferred") || !f.found("boriginal") {
		f.t.Fatalf("round committed=%d cursor=%d want=%d present=%t", f.committed(), f.cursor(f.a), end, f.found(present))
	}
	f.nextRoundReadsSuffix("adeferred")
}

// A healthy plain Claude source, committed at its accepted observation and
// appended afterwards, has no whole digest to prove its accepted bytes. Its
// captured range is rebuilt and confirmed, with or without a coordinator.
func TestClaudeCheckpointAppendedAfterCaptureConfirmsAcceptedEnd(t *testing.T) {
	for _, withCoordinator := range []bool{false, true} {
		name := "bounded-direct"
		if withCoordinator {
			name = "sealed-coordinator"
		}
		t.Run(name, func(t *testing.T) {
			f := newClaudeFixture(t, claudeLine("a", "aoriginal"))
			captured := f.accept("old")
			end := f.cursor(f.a)
			options := ScanOptions{PreparedSources: captured, CoverageInventoryID: "old"}
			var coordinator *ingest.Coordinator
			if withCoordinator {
				coordinator = f.sealedCoordinator(captured)
				options.Coordinator = coordinator
			}
			f.appendClaude(f.a, "adeferred")
			if coordinator != nil {
				coordinator.Start(f.ctx)
			}
			_, err := ScanWithOptions(f.ctx, f.db.DB, f.home, options)
			if coordinator != nil {
				coordinator.ConsumerDone(ingest.ConsumerSession)
			}
			f.confirmsCapturedEndThenReadsSuffix(err, end, "aoriginal")
		})
	}
}

// The same healthy append, landing only while a publication waits for the
// writer, reaches the per-source publication and the whole-set fast path.
func TestClaudeCheckpointAppendedWhileWriterAwaitedConfirmsAcceptedEnd(t *testing.T) {
	for _, fastPath := range []bool{false, true} {
		name := "source-publication"
		if fastPath {
			name = "fast-path"
		}
		t.Run(name, func(t *testing.T) {
			f := newClaudeFixture(t, claudeLine("a", "aoriginal"))
			if !fastPath {
				// A changed sibling keeps the set off the fast path.
				file, err := os.OpenFile(f.b, os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = file.WriteString(claudeLine("b", "bappended")); err != nil {
					t.Fatal(err)
				}
				if err = file.Close(); err != nil {
					t.Fatal(err)
				}
			}
			captured := f.accept("old")
			end := f.cursor(f.a)
			f.duringFirstReservation(func() { f.appendClaude(f.a, "adeferred") })
			_, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{PreparedSources: captured, CoverageInventoryID: "old"})
			if !fastPath && !f.found("bappended") {
				t.Fatal("sibling append not published")
			}
			f.confirmsCapturedEndThenReadsSuffix(err, end, "aoriginal")
		})
	}
}

// Contrast: the rebuild never trusts unread bytes. A rewrite past the 4 KiB
// anchor inside the accepted range is indexed from the bytes actually read;
// a rewrite inside the anchor defers the source with its rows kept.
func TestClaudeCheckpointRewrittenInsideAcceptedRange(t *testing.T) {
	var body strings.Builder
	for i := 0; body.Len() <= 4096; i++ {
		body.WriteString(claudeLine("a", fmt.Sprintf("afiller%03d", i)))
	}
	body.WriteString(claudeLine("a", "amiddle"))
	for _, tc := range []struct {
		name, old, new string
		deferred       bool
	}{
		{name: "past-anchor", old: "amiddle", new: "achange"},
		{name: "inside-anchor", old: "afiller000", new: "achange00", deferred: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newClaudeFixture(t, body.String())
			captured := f.accept("old")
			end := f.cursor(f.a)
			contents, err := os.ReadFile(f.a)
			if err != nil {
				t.Fatal(err)
			}
			replacement := tc.new + strings.Repeat("0", len(tc.old)-len(tc.new))
			rewritten := strings.Replace(string(contents), tc.old, replacement, 1) + claudeLine("a", "adeferred")
			file, err := os.OpenFile(f.a, os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = file.WriteAt([]byte(rewritten), 0); err != nil {
				t.Fatal(err)
			}
			if err = file.Close(); err != nil {
				t.Fatal(err)
			}
			_, err = ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{PreparedSources: captured, CoverageInventoryID: "old"})
			if tc.deferred {
				if path := f.failedPath(err); path != f.a {
					t.Fatalf("failed source=%s want %s", path, f.a)
				}
				if f.cursor(f.a) != end || !f.found(tc.old) || f.found(replacement) || f.committed() != 1 {
					t.Fatalf("deferred source changed: cursor=%d committed=%d", f.cursor(f.a), f.committed())
				}
				return
			}
			if err != nil {
				t.Fatalf("rewrite past anchor: %v", err)
			}
			if f.cursor(f.a) != end || f.found(tc.old) || !f.found(replacement) || f.found("adeferred") || f.committed() != 2 {
				t.Fatalf("captured range not indexed as read: cursor=%d want=%d committed=%d", f.cursor(f.a), end, f.committed())
			}
		})
	}
}

func TestClaudeCheckpointRebuildRejectsConcurrentCheckpointReplacement(t *testing.T) {
	f := newClaudeFixture(t, claudeLine("a", "aoriginal")+claudeLine("a", "aexpired"))
	captured := f.accept("old")
	paths, err := sessionSources(f.home, captured)
	if err != nil {
		t.Fatal(err)
	}
	var src source
	for _, path := range paths {
		if path.path == f.a {
			src = path
			break
		}
	}
	if src.path == "" {
		t.Fatal("accepted inventory omitted the first source")
	}
	src.bounded = true
	update, changed, err := prepareSourceUpdate(f.ctx, f.db.DB, src, nil)
	if err != nil || changed {
		t.Fatalf("prepare the accepted checkpoint: changed=%t err=%v", changed, err)
	}
	p := &preparedUpdate{src: src, update: update, changed: changed}

	f.appendClaude(f.a, "adeferred")
	w := &sessionWriter{ctx: f.ctx, db: f.db.DB, inventoryID: "old"}
	defer w.abort()
	if err := w.begin(); err != nil {
		t.Fatal(err)
	}
	if err := w.confirmUnchanged(p); !errors.Is(err, errAcceptedRangeUnprovable) || w.tx != nil {
		t.Fatalf("legacy proof must leave the writer for a rebuild: err=%v", err)
	}

	// Another scan commits a truncated generation while the writer is
	// released. The old inventory must leave that new checkpoint in place.
	if err := os.WriteFile(f.a, []byte(claudeLine("a", "anewer")), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(f.ctx, f.db.DB, f.home); err != nil {
		t.Fatalf("commit the new generation: %v", err)
	}
	cursor := f.cursor(f.a)
	modified, changedAt := f.times(f.a)
	if cursor >= src.size || !f.found("anewer") || f.found("aexpired") {
		t.Fatalf("newer generation was not committed: cursor=%d old=%d", cursor, src.size)
	}
	f.appendClaude(f.a, strings.Repeat("suffix ", int(src.size)))

	err = w.rebuildCaptured(p)
	if !ingest.IsSourceReadError(err) || !errors.Is(err, ingest.ErrSourceChanged) {
		t.Fatalf("old inventory reused a replacement checkpoint: err=%v", err)
	}
	gotModified, gotChanged := f.times(f.a)
	if f.cursor(f.a) != cursor || gotModified != modified || gotChanged != changedAt || !f.found("anewer") {
		t.Fatal("old inventory changed the replacement checkpoint")
	}
}
