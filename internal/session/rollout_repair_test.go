package session

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/klauspost/compress/zstd"
)

func TestRolloutSessionDoctorOpensPhysicalCompressedSource(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	state, home := filepath.Join(root, "state"), filepath.Join(root, "home")
	index, err := store.OpenSessions(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	path := filepath.Join(home, ".codex", "sessions", "fixture.jsonl.zst")
	writeSessionRollout(t, path, sessionRolloutFixture)
	if _, err := Scan(ctx, index.DB, home); err != nil {
		t.Fatal(err)
	}
	health, err := CheckHealth(ctx, state, true)
	if err != nil || health.UnreadableSources != 0 || !health.FTSAvailable {
		t.Fatalf("doctor did not find indexed compressed source: %+v %v", health, err)
	}
}

const sessionRolloutFixture = `{"type":"session_meta","payload":{"id":"fixture","cwd":"/synthetic"}}
{"type":"visible_user_prompt","payload":{"text":"originalprompt"}}
`

func writeSessionRollout(t *testing.T, path, data string) {
	t.Helper()
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, encoder.EncodeAll([]byte(data), nil), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestRolloutSessionCompressedUnchangedProofRevalidatesGeneration(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	index, err := store.OpenSessions(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	path := filepath.Join(home, ".codex", "sessions", "fixture.jsonl.zst")
	writeSessionRollout(t, path, sessionRolloutFixture)
	if _, err := Scan(ctx, index.DB, home); err != nil {
		t.Fatal(err)
	}
	captured, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	writeSessionRollout(t, path, sessionRolloutFixture+"{\"type\":\"visible_assistant_final\",\"payload\":{\"text\":\"tooearly\"}}\n")
	result, err := ScanWithOptions(ctx, index.DB, home, ScanOptions{PreparedSources: captured})
	if !ingest.IsSourceReadError(err) || result.Documents != 0 {
		t.Fatalf("changed compressed path certified as unchanged: %+v %v", result, err)
	}
}

func TestRolloutSessionIgnoresOldPartialBytesOnCompression(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	index, err := store.OpenSessions(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	dir := filepath.Join(home, ".codex", "sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "a.jsonl")
	if err := os.WriteFile(path, []byte(sessionRolloutFixture+`{"type":"visible_user_p`), 0600); err != nil {
		t.Fatal(err)
	}
	peer := filepath.Join(dir, "z.jsonl")
	if err := os.WriteFile(peer, []byte("{\"type\":\"visible_user_prompt\",\"session_id\":\"peer\",\"payload\":{\"text\":\"peerprompt\"}}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(ctx, index.DB, home); err != nil {
		t.Fatal(err)
	}
	row := func() int {
		t.Helper()
		var id int
		if err := index.DB.QueryRow(`SELECT rowid FROM session_documents WHERE text='originalprompt'`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	if _, err := index.DB.Exec(`UPDATE session_metadata SET previous_first_at='2026-11-18T08:00:00Z' WHERE session_id='fixture'`); err != nil {
		t.Fatal(err)
	}
	before := row()
	writeSessionRollout(t, path+".zst", sessionRolloutFixture+"{\"type\":\"visible_assistant_final\",\"payload\":{\"text\":\"newprompt\"}}\n")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(ctx, index.DB, home); err != nil {
		t.Fatal(err)
	}
	if after := row(); after != before {
		t.Fatalf("uncommitted partial bytes forced old documents to replay: %d => %d", before, after)
	}
	if docs, err := Search(ctx, index.DB, "newprompt"); err != nil || len(docs) != 1 {
		t.Fatalf("new complete record was not indexed: %v %v", docs, err)
	}
	var aliases string
	if err := index.DB.QueryRow(`SELECT previous_first_at FROM session_metadata WHERE session_id='fixture'`).Scan(&aliases); err != nil || aliases != "" {
		t.Fatalf("aliases followed a different physical generation: %q %v", aliases, err)
	}
}

func TestRolloutSessionRejectsChangedPlainGenerationAfterSealedSkip(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	index, err := store.OpenSessions(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	path := filepath.Join(home, ".codex", "sessions", "fixture.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(sessionRolloutFixture), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(ctx, index.DB, home); err != nil {
		t.Fatal(err)
	}
	sources, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	coordinator := ingest.NewCoordinator(sources, ingest.Options{RequirePlans: true})
	defer coordinator.Close()
	if err := PlanForCoordinator(ctx, index.DB, home, sources, coordinator); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".replacement", []byte(sessionRolloutFixture+"{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".replacement", path); err != nil {
		t.Fatal(err)
	}
	result, err := ScanWithOptions(ctx, index.DB, home, ScanOptions{PreparedSources: sources, Coordinator: coordinator})
	if !ingest.IsSourceReadError(err) || result.Documents != 0 {
		t.Fatalf("replaced input caused a domain failure or published stale state: %+v %v", result, err)
	}
}

func TestCompressedRolloutChecksTailWhenOnlyHeadProofIsAvailable(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	db := openProjectIndex(t)
	path := filepath.Join(home, ".codex", "sessions", "fixture.jsonl.zst")
	head := sessionRolloutFixture + `{"type":"event_msg","payload":{"pad":"` + strings.Repeat("x", 5<<10) + `"}}` + "\n"
	writeSessionRollout(t, path, head+`{"type":"visible_assistant_final","payload":{"text":"oldtail"}}`+"\n")
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	old, found, err := loadSource(ctx, db.DB, strings.TrimSuffix(path, ".zst"))
	if err != nil || !found || tailAt(old.cursor, old.tailHash) == "" {
		t.Fatalf("missing anchor: %+v %v", old, err)
	}
	prefix, _, _ := ingest.UnpackPrefix(old.prefixHash)
	if _, err := db.DB.Exec("UPDATE session_sources SET prefix_hash=?", prefix); err != nil {
		t.Fatal(err)
	}
	writeSessionRollout(t, path, head+`{"type":"visible_assistant_final","payload":{"text":"newtail with a longer body"}}`+"\n")
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	before, err := Search(ctx, db.DB, "oldtail")
	if err != nil || len(before) != 0 {
		t.Fatalf("stale documents survived a replaced compressed tail: %v %v", before, err)
	}
	after, err := Search(ctx, db.DB, "newtail")
	if err != nil || len(after) != 1 {
		t.Fatalf("new compressed tail was not captured: %v %v", after, err)
	}
}

func TestRebuildDropsAliasesWhenCompressedTailChangesUnderSameHead(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	db := openProjectIndex(t)
	path := filepath.Join(home, ".codex", "sessions", "fixture.jsonl.zst")
	head := sessionRolloutFixture + `{"type":"event_msg","payload":{"pad":"` + strings.Repeat("x", 5<<10) + `"}}` + "\n"
	writeSessionRollout(t, path, head+`{"type":"visible_assistant_final","payload":{"text":"oldtail"}}`+"\n")
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec("UPDATE session_metadata SET previous_first_at='2026-11-18T08:00:00Z'"); err != nil {
		t.Fatal(err)
	}
	original, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	writeSessionRollout(t, path, head+`{"type":"visible_assistant_final","payload":{"text":"newtail with several different words and a longer encoded body"}}`+"\n")
	now, err := os.Stat(path)
	if err != nil || !os.SameFile(original, now) || now.Size() < original.Size() {
		t.Fatalf("test must preserve inode and not shrink: %v", err)
	}
	if _, err := Rebuild(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	var aliases string
	if err := db.DB.QueryRow("SELECT previous_first_at FROM session_metadata WHERE session_id='fixture'").Scan(&aliases); err != nil || aliases != "" {
		t.Fatalf("compressed rebuild carried prior aliases: %q %v", aliases, err)
	}
}
