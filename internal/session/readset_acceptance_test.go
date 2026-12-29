//go:build agentdeck_acceptance

package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/platform"
)

func readsetReasons(t *testing.T, run func()) map[string]map[string]int {
	t.Helper()
	out := filepath.Join(t.TempDir(), "reads")
	t.Setenv("AGENTDECK_ACCEPTANCE_READSET_OUT", out)
	run()
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	result := map[string]map[string]int{}
	for dec.More() {
		var e struct {
			Phase, Reason, Source, Domain string
			Bytes                         int
		}
		if err := dec.Decode(&e); err != nil {
			t.Fatal(err)
		}
		if e.Phase != "parse" || e.Domain != "session" || e.Bytes == 0 {
			continue
		}
		if result[e.Reason] == nil {
			result[e.Reason] = map[string]int{}
		}
		result[e.Reason][e.Source] += e.Bytes
	}
	return result
}

func TestAcceptanceReadsetFactRepair(t *testing.T) {
	home := t.TempDir()
	writeProjectSource(t, claudeSource(home), untimed(128), timedRecord)
	db := openProjectIndex(t)
	if _, err := Scan(t.Context(), db.DB, home); err != nil {
		t.Fatal(err)
	}
	age(t, db)
	got := readsetReasons(t, func() { repairPass(t, db) })
	if len(got["fact_repair"]) != 1 {
		t.Fatalf("missing plain fact repair: %v", got)
	}
}

func TestAcceptanceReadsetRebuild(t *testing.T) {
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	plain := filepath.Join(f.home, ".codex", "sessions", "a.jsonl")
	if err := os.MkdirAll(filepath.Dir(plain), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(text string) {
		if err := os.WriteFile(plain, []byte("{\"type\":\"visible_user_prompt\",\"session_id\":\"s\",\"payload\":{\"text\":\""+text+"\"}}\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("before")
	writeSessionRollout(t, filepath.Join(f.home, ".codex", "archived_sessions", "b.jsonl.zst"), "{\"type\":\"session_meta\",\"payload\":{\"id\":\"b\"}}\n")
	f.scan(t, false)
	write("after!")
	changed := readsetReasons(t, func() { f.scan(t, false) })
	if len(changed["rewrite"]) != 1 || len(changed["session_rebuild"]) != 0 {
		t.Fatalf("rewrite: %v", changed)
	}
	rebuilt := readsetReasons(t, func() { f.scan(t, true) })
	if len(rebuilt["session_rebuild"]) != 3 || len(rebuilt) != 1 {
		t.Fatalf("expected plain, compressed and native rebuild: %v", rebuilt)
	}
}
