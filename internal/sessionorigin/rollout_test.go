package sessionorigin

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/klauspost/compress/zstd"
)

func TestRolloutAppendAndMoveKeepOriginInput(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	state, home := filepath.Join(root, "state"), filepath.Join(root, "home")
	core, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	index, err := store.OpenSessions(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	path := filepath.Join(home, ".codex", "sessions", "rollout.jsonl")
	archive := filepath.Join(home, ".codex", "archived_sessions", "rollout.jsonl")
	for _, dir := range []string{filepath.Dir(path), filepath.Dir(archive)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path string, body []byte) {
		t.Helper()
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	remove := func(path string) {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	origin := func() string {
		t.Helper()
		if _, err := session.Scan(ctx, index.DB, home); err != nil {
			t.Fatal(err)
		}
		if _, err := Reconcile(ctx, core, index, ReconcileOptions{StateRoot: state, Home: home}); err != nil {
			t.Fatal(err)
		}
		data, err := core.OriginDerivedState(ctx)
		if err != nil || len(data.Origins) != 1 {
			t.Fatalf("origin=%+v error=%v", data, err)
		}
		return data.Origins[0].InputToken
	}
	meta := "{\"type\":\"session_meta\",\"payload\":{\"id\":\"rollout\",\"cwd\":\"/synthetic\"}}\n"
	before := "{\"type\":\"visible_user_prompt\",\"payload\":{\"text\":\"before\"}}\n"
	after := "{\"type\":\"visible_assistant_final\",\"payload\":{\"text\":\"after\"}}\n"
	write(path, []byte(meta+before))
	initial := origin()
	var revision int
	if err := core.DB.QueryRow(`SELECT revision FROM serving_generation`).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	write(path, []byte(meta+before+after))
	if got := origin(); got != initial {
		t.Fatalf("append changed the origin input: %s => %s", initial, got)
	}
	var updatedRevision int
	if err := core.DB.QueryRow(`SELECT revision FROM serving_generation`).Scan(&updatedRevision); err != nil || updatedRevision != revision {
		t.Fatalf("append rewrote origin revision: before=%d after=%d error=%v", revision, updatedRevision, err)
	}
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	write(path+".zst", encoder.EncodeAll([]byte(meta+before+after), nil))
	remove(path)
	if got := origin(); got != initial {
		t.Fatalf("identical compression changed origin input: %s", got)
	}
	if err := os.Rename(path+".zst", archive+".zst"); err != nil {
		t.Fatal(err)
	}
	if got := origin(); got != initial {
		t.Fatalf("same-inode archive move changed origin input: %s", got)
	}
	write(archive+".zst", encoder.EncodeAll([]byte(meta+after), nil))
	if got := origin(); got == initial {
		t.Fatal("a rewrite did not invalidate origin evidence")
	}
}
