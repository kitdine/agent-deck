package main

import (
	"os"
	"path/filepath"
	"testing"

	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestAntigravityWatchCommandIndexesNativeSource(t *testing.T) {
	home, state := watchOriginFixture(t)
	roots := fixture.Roots(t, home)
	fixture.Row(t, fixture.Summary(t, roots[2], false), "native-watch", "", "")
	fixture.Log(t, roots[2], "native-watch", platform.AntigravityPrimaryLog,
		fixture.Planner(1, 10, `,"text":"FauxNativeWatch"`))
	if event := runOneSessionWatchEvent(t, state); event.Type != "scan_completed" || event.Domain != "session" {
		t.Fatalf("native watch did not complete: %+v", event)
	}
	db, err := store.OpenSessionsReadOnly(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if docs, err := session.Search(t.Context(), db.DB, "FauxNativeWatch"); err != nil || len(docs) != 1 {
		t.Fatalf("native watch FTS: %+v %v", docs, err)
	}
	settings := filepath.Join(roots[0], "settings.json")
	writeCohortFile(t, settings, "{\"fixture\":true}\n")
	if event := runOneSessionWatchEvent(t, state); event.Type != "scan_completed" || event.Changes != 0 {
		t.Fatalf("settings-only change: %+v", event)
	}
	if _, err := os.Stat(settings); err != nil {
		t.Fatal(err)
	}
}
