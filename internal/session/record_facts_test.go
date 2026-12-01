package session

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/store"
)

func TestRecordsWithoutTimestampKeepTheStartTime(t *testing.T) {
	ctx := context.Background()
	home, root := t.TempDir(), t.TempDir()
	index, err := store.OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	path := filepath.Join(home, ".claude", "projects", "p", "s.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(lines ...string) {
		t.Helper()
		file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err := file.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
			t.Fatal(err)
		}
		if _, err := Scan(ctx, index.DB, home); err != nil {
			t.Fatal(err)
		}
	}
	want := func(first, last string) {
		t.Helper()
		var gotFirst, gotLast string
		if err := index.DB.QueryRow(`SELECT first_at,last_at FROM session_metadata`).Scan(&gotFirst, &gotLast); err != nil || gotFirst != first || gotLast != last {
			t.Fatalf("%s..%s (%v), want %s..%s", gotFirst, gotLast, err, first, last)
		}
	}
	untimed := func(kind string) string { return `{"type":"` + kind + `","sessionId":"s"}` }
	record := func(at string) string {
		return `{"type":"user","sessionId":"s","cwd":"/p","timestamp":"` + at + `","message":{"role":"user","content":"` + strings.Repeat("x", 5000) + `"}}`
	}
	write(untimed("session-owner"), record("2026-11-20T23:00:00Z"), untimed("last-prompt"), untimed("data-flow-records"))
	want("2026-11-20T23:00:00Z", "2026-11-20T23:00:00Z")
	// Appended parts cross midnight; one has no timestamp at all.
	write(record("2026-11-21T01:00:00Z"), untimed("atis-latch"))
	want("2026-11-20T23:00:00Z", "2026-11-21T01:00:00Z")
	write(untimed("last-prompt"))
	want("2026-11-20T23:00:00Z", "2026-11-21T01:00:00Z")

	// The same comparison in SQL alone.
	if err := replace(ctx, index.DB, Result{Metadata: Metadata{Client: "claude", SessionID: "s", SourcePath: path}}); err != nil {
		t.Fatal(err)
	}
	want("2026-11-20T23:00:00Z", "2026-11-21T01:00:00Z")
}

// Records appended before an old row was completed never complete it.
func TestAppendDoesNotCompleteAnOldRow(t *testing.T) {
	ctx := context.Background()
	index, err := store.OpenSessions(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if _, err := index.DB.Exec(`INSERT INTO session_sources(source_path,identity,cursor,size,modified_at,prefix_hash,priority,parser_version,scanned_at) VALUES('/p','i',0,0,0,'',1,1,'');
INSERT INTO session_metadata(source_path,client,session_id,parser_version,first_at,last_at) VALUES('/p','claude','s',1,'','')`); err != nil {
		t.Fatal(err)
	}
	if err := insertResult(ctx, index.DB, Result{Metadata: Metadata{Client: "claude", SessionID: "s", SourcePath: "/p", facts: FactLocalCommand}}); err != nil {
		t.Fatal(err)
	}
	var facts RecordFacts
	if err := index.DB.QueryRow(`SELECT record_facts FROM session_metadata`).Scan(&facts); err != nil || facts != FactLocalCommand || facts.LocalCommandsOnly() {
		t.Fatalf("facts %b (%v)", facts, err)
	}
}
