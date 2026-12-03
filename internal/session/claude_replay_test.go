package session

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
)

// projectionSnapshot is what a no-rewrite confirmation must leave untouched:
// the identity and text of a's rows, a's metadata row identities and derived
// facts, the checkpoint's scan time, and a count of every write to a's
// checkpoint or metadata rows. The FTS document table cannot carry a trigger,
// so its rows are compared by rowid and text.
type projectionSnapshot struct {
	documents []string
	metadata  []string
	scannedAt string
	writes    int64
}

// countSourceWrites installs test-only triggers counting writes to a's
// checkpoint and metadata rows.
func (f *publicationFixture) countSourceWrites() {
	f.t.Helper()
	statements := []string{"CREATE TABLE test_source_writes(n INTEGER NOT NULL)", "INSERT INTO test_source_writes VALUES(0)"}
	for _, table := range []string{"session_sources", "session_metadata"} {
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			row := "NEW"
			if op == "DELETE" {
				row = "OLD"
			}
			statements = append(statements, fmt.Sprintf("CREATE TRIGGER test_count_%s_%s AFTER %s ON %s WHEN %s.source_path=%q BEGIN UPDATE test_source_writes SET n=n+1; END", table, op, op, table, row, f.a))
		}
	}
	for _, statement := range statements {
		if _, err := f.db.DB.ExecContext(f.ctx, statement); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *publicationFixture) revision() int64 {
	f.t.Helper()
	var revision int64
	if err := f.db.DB.QueryRowContext(f.ctx, "SELECT revision FROM serving_generation WHERE singleton=1").Scan(&revision); err != nil {
		f.t.Fatal(err)
	}
	return revision
}

func (f *publicationFixture) snapshot() projectionSnapshot {
	f.t.Helper()
	var s projectionSnapshot
	if err := f.db.DB.QueryRowContext(f.ctx, "SELECT n FROM test_source_writes").Scan(&s.writes); err != nil {
		f.t.Fatal(err)
	}
	collect := func(query string) []string {
		rows, err := f.db.DB.QueryContext(f.ctx, query, f.a)
		if err != nil {
			f.t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var rowid int64
			var value string
			if err = rows.Scan(&rowid, &value); err != nil {
				f.t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("%d:%s", rowid, value))
		}
		if err = rows.Err(); err != nil {
			f.t.Fatal(err)
		}
		return out
	}
	s.documents = collect("SELECT rowid,text FROM session_documents WHERE source_path=? ORDER BY rowid")
	s.metadata = collect("SELECT rowid,session_id||'|'||record_facts||'|'||project||'|'||project_root FROM session_metadata WHERE source_path=? ORDER BY rowid")
	if err := f.db.DB.QueryRowContext(f.ctx, "SELECT scanned_at FROM session_sources WHERE source_path=?", f.a).Scan(&s.scannedAt); err != nil {
		f.t.Fatal(err)
	}
	return s
}

// A healthy plain Claude checkpoint, built over several appends and without
// a whole digest, is confirmed at its accepted end by a replay outside the
// writer: no row, metadata, checkpoint or serving revision is rewritten.
// The next round reads the suffix, and the confirmation repeats when the
// source grows again after a later capture.
func TestClaudeReplayConfirmsAcceptedEndWithoutRewrite(t *testing.T) {
	for _, entry := range []string{"bounded-direct", "sealed-coordinator", "writer-wait-fast-path", "writer-wait-publication", "legacy-incomplete-facts"} {
		t.Run(entry, func(t *testing.T) {
			f := newClaudeFixture(t, claudeLine("a", "aoriginal"))
			for _, text := range []string{"asecond", "athird"} {
				f.appendClaude(f.a, text)
				if _, err := Scan(f.ctx, f.db.DB, f.home); err != nil {
					t.Fatal(err)
				}
			}
			if entry == "legacy-incomplete-facts" {
				if _, err := f.db.DB.ExecContext(f.ctx, "UPDATE session_metadata SET record_facts=? WHERE source_path=?", int64(FactProjectWorktree), f.a); err != nil {
					t.Fatal(err)
				}
			}
			f.countSourceWrites()
			for round, suffix := range []string{"adeferred", "alater"} {
				id := fmt.Sprintf("round%d", round)
				if entry == "writer-wait-publication" {
					// A changed sibling keeps this round off the fast path.
					file, openErr := os.OpenFile(f.b, os.O_APPEND|os.O_WRONLY, 0)
					if openErr != nil {
						t.Fatal(openErr)
					}
					if _, openErr = file.WriteString(claudeLine("b", "b"+id)); openErr != nil {
						t.Fatal(openErr)
					}
					if openErr = file.Close(); openErr != nil {
						t.Fatal(openErr)
					}
				}
				captured := f.accept(id)
				end := f.cursor(f.a)
				before, revision := f.snapshot(), f.revision()
				options := ScanOptions{PreparedSources: captured, CoverageInventoryID: id}
				var coordinator *ingest.Coordinator
				switch entry {
				case "sealed-coordinator":
					coordinator = f.sealedCoordinator(captured)
					options.Coordinator = coordinator
					f.appendClaude(f.a, suffix)
					coordinator.Start(f.ctx)
				case "writer-wait-fast-path", "writer-wait-publication":
					f.duringFirstReservation(func() { f.appendClaude(f.a, suffix) })
				default:
					f.appendClaude(f.a, suffix)
				}
				_, err := ScanWithOptions(f.ctx, f.db.DB, f.home, options)
				if coordinator != nil {
					coordinator.ConsumerDone(ingest.ConsumerSession)
				}
				if err != nil {
					t.Fatalf("round %d: %v", round, err)
				}
				after := f.snapshot()
				// Only the two coverage rows advance the revision; the
				// sibling's own append adds more in the publication variant.
				if delta := f.revision() - revision; entry != "writer-wait-publication" && delta != 2 {
					t.Fatalf("round %d advanced the serving revision by %d, want 2 coverage commits", round, delta)
				}
				if !reflect.DeepEqual(before, after) {
					t.Fatalf("round %d rewrote the confirmed projection:\nbefore=%+v\nafter=%+v", round, before, after)
				}
				if f.committed() != 2 || f.cursor(f.a) != end || f.found(suffix) {
					t.Fatalf("round %d committed=%d cursor=%d want=%d", round, f.committed(), f.cursor(f.a), end)
				}
				// The next capture reads the suffix through the ordinary append.
				next := f.accept(id + "next")
				if _, err = ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{PreparedSources: next, CoverageInventoryID: id + "next"}); err != nil {
					t.Fatalf("round %d suffix: %v", round, err)
				}
				info, statErr := os.Stat(f.a)
				if statErr != nil {
					t.Fatal(statErr)
				}
				if !f.found(suffix) || f.cursor(f.a) != info.Size() || !f.found("aoriginal") || !f.found("athird") {
					t.Fatalf("round %d suffix not read: cursor=%d size=%d", round, f.cursor(f.a), info.Size())
				}
			}
		})
	}
}

// A representative writer-hold comparison for an 8 MiB healthy source. Only
// the projection assertions are checked; the durations are reported.
func TestClaudeReplayWriterHoldReport(t *testing.T) {
	pad := strings.Repeat("lorem ipsum dolor sit amet ", 75)
	var body strings.Builder
	for i := 0; body.Len() < 8<<20; i++ {
		body.WriteString(claudeLine("a", fmt.Sprintf("afiller%07d %s", i, pad)))
	}
	f := newClaudeFixture(t, body.String())
	var held time.Duration
	original := beginSessionPublication
	t.Cleanup(func() { beginSessionPublication = original })
	beginSessionPublication = func(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
		tx, release, err := original(ctx, db)
		if err != nil {
			return tx, release, err
		}
		start := time.Now()
		return tx, func() { held += time.Since(start); release() }, nil
	}
	f.countSourceWrites()
	captured := f.accept("old")
	before, revision := f.snapshot(), f.revision()
	f.appendClaude(f.a, "adeferred")
	start := time.Now()
	if _, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{PreparedSources: captured, CoverageInventoryID: "old"}); err != nil {
		t.Fatal(err)
	}
	replayTotal, replayHeld := time.Since(start), held
	if after := f.snapshot(); !reflect.DeepEqual(before, after) || f.revision()-revision != 2 {
		t.Fatal("8 MiB confirmation rewrote the projection")
	}
	held = 0
	fresh := f.accept("fresh")
	start = time.Now()
	if _, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{PreparedSources: fresh, CoverageInventoryID: "fresh"}); err != nil {
		t.Fatal(err)
	}
	t.Logf("WRITER-HOLD size=%d replayTotal=%s replayWriterHeld=%s nextAppendTotal=%s nextAppendWriterHeld=%s",
		captured[0].Size, replayTotal.Round(time.Millisecond), replayHeld.Round(time.Millisecond),
		time.Since(start).Round(time.Millisecond), held.Round(time.Millisecond))
}

// A newer, shorter checkpoint committed before reduction stays, and so do
// its times, when the file then grows past the old capture.
func TestBoundedInventoryKeepsNewerReducedCheckpoint(t *testing.T) {
	f := newClaudeFixture(t, claudeLine("a", "aoriginal")+claudeLine("a", "aremoved")+claudeLine("a", "agone"))
	captured := f.accept("old")
	if err := os.WriteFile(f.a, []byte(claudeLine("a", "aoriginal")), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(f.ctx, f.db.DB, f.home); err != nil {
		t.Fatal(err)
	}
	cursor := f.cursor(f.a)
	modified, changed := f.times(f.a)
	f.appendClaude(f.a, strings.Repeat("agrown ", 40))
	_, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{PreparedSources: captured, CoverageInventoryID: "old"})
	if path := f.failedPath(err); path != f.a {
		t.Fatalf("failed source=%s want %s", path, f.a)
	}
	gotModified, gotChanged := f.times(f.a)
	if f.cursor(f.a) != cursor || gotModified != modified || gotChanged != changed || f.found("aremoved") || f.found("agrown") || !f.found("aoriginal") || f.committed() != 1 {
		t.Fatalf("newer checkpoint changed: cursor=%d want=%d times=%d/%d want %d/%d committed=%d", f.cursor(f.a), cursor, gotModified, gotChanged, modified, changed, f.committed())
	}
	f.nextRoundReadsSuffix("agrown")
}

// A rewrite after the leading anchor and before the tail window is invisible
// to both; the replay sees it, so the accepted range is rebuilt from the
// bytes read, the cursor stays at the accepted end, and the suffix follows.
func TestClaudeReplayRebuildsRewriteBetweenAnchorAndTail(t *testing.T) {
	var body strings.Builder
	filler := func(prefix string) {
		for start, i := body.Len(), 0; body.Len()-start <= 4096; i++ {
			body.WriteString(claudeLine("a", fmt.Sprintf("%s%03d", prefix, i)))
		}
	}
	filler("ahead")
	body.WriteString(claudeLine("a", "amiddle"))
	filler("atail")
	f := newClaudeFixture(t, body.String())
	captured := f.accept("old")
	end := f.cursor(f.a)
	contents, err := os.ReadFile(f.a)
	if err != nil {
		t.Fatal(err)
	}
	middle := strings.Index(string(contents), "amiddle")
	if middle <= 4096 || int64(middle) >= end-4096 {
		t.Fatalf("rewrite at %d is not between the anchor and the tail window of %d", middle, end)
	}
	file, err := os.OpenFile(f.a, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteAt([]byte("achange"), int64(middle)); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	f.appendClaude(f.a, "adeferred")
	if _, err = ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{PreparedSources: captured, CoverageInventoryID: "old"}); err != nil {
		t.Fatalf("rewrite between anchor and tail: %v", err)
	}
	if f.cursor(f.a) != end || f.found("amiddle") || !f.found("achange") || f.found("adeferred") || f.committed() != 2 {
		t.Fatalf("accepted range not rebuilt from the bytes read: cursor=%d want=%d committed=%d", f.cursor(f.a), end, f.committed())
	}
	f.nextRoundReadsSuffix("adeferred")
}

func TestClaudeReplayRebuildsMetadataOnlyChanges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		record string
		before string
		after  string
	}{
		{name: "title", record: `{"type":"custom-title","sessionId":"a","customTitle":"mytitle"}` + "\n", before: "mytitle", after: "newname"},
		{name: "entrypoint", record: `{"type":"system","sessionId":"a","entrypoint":"sdk-cli"}` + "\n", before: "sdk-cli", after: "tty-cli"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body strings.Builder
			fill := func(text string) {
				for start := body.Len(); body.Len()-start <= 4096; {
					body.WriteString(claudeLine("a", text))
				}
			}
			fill("ahead")
			middle := body.Len() + strings.Index(tc.record, tc.before)
			body.WriteString(tc.record)
			fill("atail")
			f := newClaudeFixture(t, body.String())
			captured := f.accept("old")
			end := f.cursor(f.a)
			if len(tc.before) != len(tc.after) || middle <= 4096 || int64(middle+len(tc.before)) >= end-4096 {
				t.Fatalf("invalid equal-length rewrite at %d for captured end %d", middle, end)
			}

			file, err := os.OpenFile(f.a, os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			_, writeErr := file.WriteAt([]byte(tc.after), int64(middle))
			closeErr := file.Close()
			if writeErr != nil || closeErr != nil {
				t.Fatalf("rewrite projection metadata: write=%v close=%v", writeErr, closeErr)
			}
			f.appendClaude(f.a, "adeferred")
			if _, err = ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{
				PreparedSources: captured, CoverageInventoryID: "old",
			}); err != nil {
				t.Fatal(err)
			}
			var title string
			var facts RecordFacts
			if err = f.db.DB.QueryRowContext(f.ctx, "SELECT custom_title,record_facts FROM session_metadata WHERE source_path=? AND session_id=?", f.a, "a").Scan(&title, &facts); err != nil {
				t.Fatal(err)
			}
			switch tc.name {
			case "title":
				if title != tc.after {
					t.Fatalf("stale title after bounded replay: got %q want %q", title, tc.after)
				}
			case "entrypoint":
				if entry := facts & (FactSDKEntry | FactOtherEntry); entry != FactOtherEntry {
					t.Fatalf("stale entrypoint facts after bounded replay: got %v want %v", entry, FactOtherEntry)
				}
			}
			if f.cursor(f.a) != end || f.committed() != 2 || !f.found("ahead") || !f.found("atail") || f.found("adeferred") {
				t.Fatalf("replay violated the accepted range: cursor=%d want=%d committed=%d", f.cursor(f.a), end, f.committed())
			}
			f.nextRoundReadsSuffix("adeferred")
		})
	}
}
