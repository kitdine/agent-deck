package session

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestScanAndIndexExcludeClaudeModelCalls(t *testing.T) {
	home, state := t.TempDir(), t.TempDir()
	if err := os.Chmod(state, 0o700); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(home, ".claude", "projects", "p")
	transcript := filepath.Join(project, "kept.jsonl")
	record := filepath.Join(project, "kept", "subagents", "model-calls", "calls.jsonl.record")
	line := func(session, text string) string {
		return `{"type":"user","sessionId":"` + session + `","timestamp":"2026-11-21T12:00:00Z","message":{"role":"user","content":"` + text + `"}}` + "\n"
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	discover := func() []ingest.Source {
		t.Helper()
		sources, err := ingest.Discover(home)
		if err != nil {
			t.Fatal(err)
		}
		return sources
	}
	write(transcript, line("kept", "modelcallfixture kept"))
	fingerprint := InventoryFingerprint(home, discover())
	// The session reader would index these lines if it ever saw the file.
	write(record, line("leaked", "modelcallfixture leaked"))
	sources := discover()
	if len(sources) != 2 {
		t.Fatalf("sources = %+v, want the transcript and the record", sources)
	}
	if got := InventoryFingerprint(home, sources); got != fingerprint {
		t.Fatal("a record changed the session inventory fingerprint")
	}

	db, err := store.OpenSessions(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	check := func(stage string) {
		t.Helper()
		snapshot, err := ReadIndexSnapshot(t.Context(), db.DB, "modelcallfixture*")
		if err != nil {
			t.Fatal(err)
		}
		if len(snapshot.Sessions) != 1 || snapshot.Sessions[0].SessionID != "kept" || len(snapshot.Documents) != 1 {
			t.Fatalf("%s: sessions=%+v documents=%+v", stage, snapshot.Sessions, snapshot.Documents)
		}
		rows, err := db.DB.QueryContext(t.Context(), "SELECT source_path FROM session_sources")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var paths []string
		for rows.Next() {
			var path string
			if err := rows.Scan(&path); err != nil {
				t.Fatal(err)
			}
			paths = append(paths, path)
		}
		if err := rows.Err(); err != nil || !slices.Equal(paths, []string{transcript}) {
			t.Fatalf("%s: session checkpoints = %v (%v)", stage, paths, err)
		}
	}

	// A planned scan must seal although it never plans the record.
	coordinator := ingest.NewCoordinator(sources, ingest.Options{RequirePlans: true})
	defer coordinator.Close()
	if err := coordinator.AbandonPlan(ingest.ConsumerUsage); err != nil {
		t.Fatal(err)
	}
	coordinator.ConsumerDone(ingest.ConsumerUsage)
	if err := PlanForCoordinator(t.Context(), db.DB, home, sources, coordinator); err != nil {
		t.Fatal(err)
	}
	coordinator.Start(t.Context())
	if _, err := ScanWithOptions(t.Context(), db.DB, home, ScanOptions{PreparedSources: sources, Coordinator: coordinator}); err != nil {
		t.Fatal(err)
	}
	check("planned scan")
	if unchanged, err := PreparedSourcesUnchanged(t.Context(), db.DB, home, sources); err != nil || !unchanged {
		t.Fatalf("unchanged = %t (%v), want no session work for the record", unchanged, err)
	}
	if _, err := Scan(t.Context(), db.DB, home); err != nil {
		t.Fatal(err)
	}
	check("standalone scan")
	if _, err := RebuildWithOptions(t.Context(), db.DB, home, ScanOptions{}); err != nil {
		t.Fatal(err)
	}
	check("rebuild")
}

// The session tree reads usage checkpoints. A record's checkpoint must not
// supply origin evidence for its session.
func TestIndexTreeIgnoresClaudeModelCallCheckpoints(t *testing.T) {
	home, state := t.TempDir(), t.TempDir()
	if err := os.Chmod(state, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	insert := func(path, client, kind, format string, revision int) {
		t.Helper()
		if _, err := db.DB.ExecContext(t.Context(), `INSERT INTO usage_source_files
		  (path,identity,size,cursor,prefix_hash,session_id,client,source_kind,format_id,parser_version)
		  VALUES (?,'fixture',0,0,'','S',?,?,?,?)`, path, client, kind, format, revision); err != nil {
			t.Fatal(err)
		}
	}
	insert(filepath.Join(home, ".claude", "projects", "p", "S", "subagents", "model-calls", "calls.jsonl.record"),
		"claude", "sidecar", ingest.FormatClaudeModelCalls, 1)
	rollout := filepath.Join(home, ".codex", "sessions", "rollout.jsonl")
	insert(rollout, "codex", "transcript", ingest.FormatCodexRollout, 16)
	tx, err := db.DB.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	core, err := ReadCoreTree(t.Context(), tx, home)
	if err != nil {
		t.Fatal(err)
	}
	if len(core.sources) != 1 || core.sources[0].path != rollout {
		t.Fatalf("tree sources = %+v, want only the rollout", core.sources)
	}
}
