package session

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestUpgradeParitySearch(t *testing.T) {
	ctx, home, state := t.Context(), t.TempDir(), t.TempDir()
	path := filepath.Join(home, ".codex", "sessions", "shared.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const text = "{\"type\":\"visible_user_prompt\",\"session_id\":\"shared\",\"payload\":{\"text\":\"parityneedle\"}}\n"
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	scan := func(rebuild, unknown bool, want int) {
		t.Helper()
		db, err := store.OpenSessions(ctx, state)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		run := Scan
		if rebuild {
			run = Rebuild
		}
		_, err = run(ctx, db.DB, home)
		if unknown {
			issues := ingest.SourceIssues(err, home)
			if len(issues) != 1 || issues[0].Reason != ingest.ReasonSourceFormatUnrecognized {
				t.Fatalf("unknown: %v", err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
		docs, err := Search(ctx, db.DB, "parityneedle")
		if err != nil || len(docs) != want {
			t.Fatalf("search got %d, want %d: %v", len(docs), want, err)
		}
	}
	write(text)
	scan(false, false, 1)
	write("{}\n")
	scan(false, true, 1)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	scan(false, false, 0)
	write(text)
	scan(false, false, 1)
	scan(true, false, 1)
	scan(true, false, 1)
}
