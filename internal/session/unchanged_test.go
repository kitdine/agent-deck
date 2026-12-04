package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestUnchangedSourcesRequireCompleteCurrentCheckpoints(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	path := filepath.Join(home, ".codex", "sessions", "s.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	contents := []byte(`{"type":"visible_user_prompt","session_id":"s","payload":{"text":"original"}}` + "\n")
	if err := os.WriteFile(path, contents, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := store.OpenSessions(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	paths, err := sessionSources(home, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 || !paths[0].stable {
		t.Skip("stable file generations unavailable")
	}
	if ok, err := unchangedSources(ctx, db.DB, paths); err != nil || !ok {
		t.Fatalf("unchanged=%v, %v", ok, err)
	}
	for _, column := range []string{"changed_at", "parser_version", "cursor"} {
		var original int64
		if err := db.DB.QueryRow("SELECT " + column + " FROM session_sources").Scan(&original); err != nil {
			t.Fatal(err)
		}
		if _, err := db.DB.Exec("UPDATE session_sources SET " + column + "=0"); err != nil {
			t.Fatal(err)
		}
		if ok, err := unchangedSources(ctx, db.DB, paths); err != nil || ok {
			t.Fatalf("missing %s checkpoint accepted: %v, %v", column, ok, err)
		}
		if _, err := db.DB.Exec("UPDATE session_sources SET "+column+"=?", original); err != nil {
			t.Fatal(err)
		}
	}
	// Pure growth after discovery is not a failure, but the bounded anchor
	// cannot vouch for the captured range, so the fast path steps aside.
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(contents, contents...), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if ok, err := unchangedSources(ctx, db.DB, paths); err != nil || ok {
		t.Fatalf("growth after discovery kept the fast path: %v, %v", ok, err)
	}
	refreshed, err := sessionSources(home, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := unchangedSources(ctx, db.DB, refreshed); err != nil || ok {
		t.Fatalf("fresh inventory skipped appended suffix: %v, %v", ok, err)
	}
}

func TestUnchangedSourcesRejectRewriteAfterDiscovery(t *testing.T) {
	for _, test := range []struct {
		name    string
		rewrite func([]byte) []byte
	}{
		{name: "equal size", rewrite: func(contents []byte) []byte {
			return []byte(strings.Replace(string(contents), "original", "modified", 1))
		}},
		{name: "rewrite plus growth", rewrite: func(contents []byte) []byte {
			changed := strings.Replace(string(contents), "original", "modified", 1)
			return []byte(changed + `{"type":"visible_user_prompt","session_id":"s","payload":{"text":"later"}}` + "\n")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			home := t.TempDir()
			path := filepath.Join(home, ".codex", "sessions", "s.jsonl")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			contents := []byte(`{"type":"visible_user_prompt","session_id":"s","payload":{"text":"original"}}` + "\n")
			if err := os.WriteFile(path, contents, 0o600); err != nil {
				t.Fatal(err)
			}
			db, err := store.OpenSessions(ctx, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err = Scan(ctx, db.DB, home); err != nil {
				t.Fatal(err)
			}
			paths, err := sessionSources(home, nil)
			if err != nil || len(paths) != 1 || !paths[0].stable {
				t.Skipf("stable file generation unavailable: paths=%#v err=%v", paths, err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(path, test.rewrite(contents), 0o600); err != nil {
				t.Fatal(err)
			}
			if err = os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
				t.Fatal(err)
			}
			if unchanged, validateErr := unchangedSources(ctx, db.DB, paths); unchanged || !errors.Is(validateErr, ingest.ErrSourceChanged) {
				t.Fatalf("rewrite accepted: unchanged=%t err=%v", unchanged, validateErr)
			}
		})
	}
}

func TestUnchangedScanRereadsPreservedMtimeRewriteBeyondAnchor(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	path := filepath.Join(home, ".codex", "sessions", "s.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	original := strings.Repeat(" ", 5000) + `{"type":"visible_user_prompt","session_id":"s","payload":{"text":"original"}}` + "\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := store.OpenSessions(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(original, "original", "modified", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	got, err := Search(ctx, db.DB, "modified")
	if err != nil || len(got) != 1 {
		t.Fatalf("same-size rewrite not indexed: %v, %v", got, err)
	}
	stale, err := Search(ctx, db.DB, "original")
	if err != nil || len(stale) != 0 {
		t.Fatalf("old text retained: %v, %v", stale, err)
	}
}

func TestBatchedSessionDocumentsPreserveOrderAndRollback(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenSessions(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	docs := make([]Document, 137)
	for i := range docs {
		docs[i] = Document{Client: "codex", SessionID: "batch", Kind: "user", Text: string(rune('a' + i))}
	}
	if err := ReplaceDocuments(ctx, db.DB, "codex", "batch", docs); err != nil {
		t.Fatal(err)
	}
	before := captureSessionIndex(t, db.DB)
	rows, err := db.DB.Query("SELECT text FROM session_documents ORDER BY rowid")
	if err != nil {
		t.Fatal(err)
	}
	i := 0
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			t.Fatal(err)
		}
		if i >= len(docs) || text != docs[i].Text {
			t.Fatalf("wrong document at %d: %q", i, text)
		}
		i++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	if i != len(docs) {
		t.Fatalf("documents=%d", i)
	}
	// Fail after the batches have inserted their FTS rows. The transaction
	// must restore all preexisting FTS and metadata, not retain a partial batch.
	if _, err := db.DB.Exec(`CREATE TRIGGER reject_batch BEFORE INSERT ON session_metadata BEGIN SELECT RAISE(ABORT,'reject batch'); END`); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceDocuments(ctx, db.DB, "codex", "batch", docs[:70]); err == nil {
		t.Fatal("injected metadata failure ignored")
	}
	after := captureSessionIndex(t, db.DB)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("failed batch changed committed session index")
	}
}

func TestUnchangedSourcesIgnoreProjectedTelemetrySessions(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	path := filepath.Join(home, ".codex", "sessions", "s.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"type":"visible_user_prompt","session_id":"s","payload":{"text":"original"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := store.OpenSessions(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if err := ProjectTelemetrySessions(ctx, db.DB, []TelemetrySession{background}); err != nil {
		t.Fatal(err)
	}
	paths, err := sessionSources(home, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 || !paths[0].stable {
		t.Skip("stable file generations unavailable")
	}
	if ok, err := unchangedSources(ctx, db.DB, paths); err != nil || !ok {
		t.Fatalf("a projected session must not defeat the unchanged proof: unchanged=%v, %v", ok, err)
	}
	if ok, err := unchangedSources(ctx, db.DB, nil); err != nil || ok {
		t.Fatalf("a removed file source must still fail the full set: unchanged=%v, %v", ok, err)
	}
}

func TestUnchangedFastPathKeepsStableSourcesAndDefersGrowthToNormalScan(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	dir := filepath.Join(home, ".codex", "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "s.jsonl")
	line := func(text string) string {
		return `{"type":"visible_user_prompt","payload":{"text":"` + text + `"}}` + "\n"
	}
	// Longer than the 4096-byte anchor, as ordinary sessions are.
	var body strings.Builder
	body.WriteString(`{"type":"session_meta","payload":{"session_id":"s"}}` + "\n")
	for i := 0; i < 80; i++ {
		body.WriteString(line("stablefiller" + strings.Repeat("x", i%7)))
	}
	body.WriteString(line("stableoriginal"))
	if err := os.WriteFile(path, []byte(body.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := store.OpenSessions(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	found := func(query string) bool {
		t.Helper()
		docs, searchErr := Search(ctx, db.DB, query)
		if searchErr != nil {
			t.Fatal(searchErr)
		}
		return len(docs) > 0
	}
	cursor := func() int64 {
		t.Helper()
		var value int64
		if scanErr := db.DB.QueryRowContext(ctx, "SELECT cursor FROM session_sources WHERE source_path=?", path).Scan(&value); scanErr != nil {
			t.Fatal(scanErr)
		}
		return value
	}
	captured, err := ingest.Discover(home)
	if err != nil || len(captured) != 1 || !captured[0].Stable || captured[0].Size <= 4096 {
		t.Skipf("stable file generation unavailable: sources=%#v err=%v", captured, err)
	}
	paths, err := sessionSources(home, captured)
	if err != nil {
		t.Fatal(err)
	}

	// A stable source keeps the metadata-only fast path in every caller shape.
	for _, fullSet := range []bool{true, false} {
		if ok, checkErr := unchangedSourceSet(ctx, db.DB, paths, fullSet); checkErr != nil || !ok {
			t.Fatalf("stable fullSet=%t unchanged=%t err=%v", fullSet, ok, checkErr)
		}
	}
	if ok, checkErr := PreparedSourcesUnchanged(ctx, db.DB, home, captured); checkErr != nil || !ok {
		t.Fatalf("stable prepared unchanged=%t err=%v", ok, checkErr)
	}
	if result, scanErr := ScanWithOptions(ctx, db.DB, home, ScanOptions{PreparedSources: captured}); scanErr != nil || result.Skipped != 1 {
		t.Fatalf("stable round result=%+v err=%v", result, scanErr)
	}

	// An ordinary append after capture leaves only the bounded anchor as
	// evidence for the captured range, so no caller may take the fast path.
	committed := cursor()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteString(line("grownappended")); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	for _, fullSet := range []bool{true, false} {
		if ok, checkErr := unchangedSourceSet(ctx, db.DB, paths, fullSet); checkErr != nil || ok {
			t.Fatalf("grown fullSet=%t unchanged=%t err=%v", fullSet, ok, checkErr)
		}
	}
	if ok, checkErr := PreparedSourcesUnchanged(ctx, db.DB, home, captured); checkErr != nil || ok {
		t.Fatalf("grown prepared unchanged=%t err=%v", ok, checkErr)
	}
	// Declining the fast path writes nothing: committed rows and checkpoint stay.
	if cursor() != committed || !found("stableoriginal") || found("grownappended") {
		t.Fatalf("fast-path check changed committed state: cursor=%d want=%d", cursor(), committed)
	}

	// The normal scan of the captured round and the next fresh round read the
	// appended record, after which the stable fast path returns.
	if _, err = ScanWithOptions(ctx, db.DB, home, ScanOptions{PreparedSources: captured}); err != nil {
		t.Fatalf("captured round after growth: %v", err)
	}
	if _, err = Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !found("stableoriginal") || !found("grownappended") || cursor() != info.Size() {
		t.Fatalf("appended input not recovered: cursor=%d size=%d", cursor(), info.Size())
	}
	fresh, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	if ok, checkErr := PreparedSourcesUnchanged(ctx, db.DB, home, fresh); checkErr != nil || !ok {
		t.Fatalf("fresh stable inventory unchanged=%t err=%v", ok, checkErr)
	}
}
