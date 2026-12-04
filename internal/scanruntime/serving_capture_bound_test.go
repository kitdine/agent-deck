package scanruntime

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
)

// An ordinary append after a serving round captured its inventory belongs to
// the next round: the round's closing full scan keeps the session cursor at
// the accepted range, and the next round imports the appended record.
func TestServingClosingScanKeepsAcceptedCursorAndNextRoundImportsAppend(t *testing.T) {
	home := t.TempDir()
	root, _, err := prepareStateRoot(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	path := filepath.Join(home, ".codex", "sessions", "day", "rollout.jsonl")
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	stamp := now.Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	original := `{"type":"session_meta","payload":{"id":"capture"}}
{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5"}}
{"type":"visible_user_prompt","session_id":"capture","timestamp":"` + stamp + `","payload":{"text":"servingoriginal"}}
{"type":"event_msg","timestamp":"` + stamp + `","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":17,"output_tokens":1}}}}
`
	appended := `{"type":"visible_user_prompt","session_id":"capture","timestamp":"` + stamp + `","payload":{"text":"servingappended"}}
`
	if err = os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	run := func(hook func(int)) Result {
		t.Helper()
		r := newRound(home)
		r.serving = true
		r.cacheNow = func() time.Time { return now }
		r.beforeServingBatch = hook
		r.diagnostics = newDiagnosticLog(root)
		go r.execute(ctx, root, false)
		result, waitErr := r.wait(ctx, ScopeBoth)
		if waitErr != nil || result.Usage.State != "completed" || result.Session.State != "completed" {
			log, _ := os.ReadFile(filepath.Join(root, diagnosticLogFilename))
			t.Logf("diagnostics: %s", log)
			t.Fatalf("serving round failed: %+v %v", result, waitErr)
		}
		if r.inventoryID == "" {
			t.Fatal("serving round ran without an inventory")
		}
		return result
	}
	observe := func() (int64, bool, bool) {
		t.Helper()
		index, openErr := store.OpenSessions(ctx, root)
		if openErr != nil {
			t.Fatal(openErr)
		}
		defer index.Close()
		var cursor int64
		if scanErr := index.DB.QueryRowContext(ctx, "SELECT cursor FROM session_sources WHERE source_path=?", path).Scan(&cursor); scanErr != nil {
			t.Fatal(scanErr)
		}
		has := func(query string) bool {
			docs, searchErr := session.Search(ctx, index.DB, query)
			if searchErr != nil {
				t.Fatal(searchErr)
			}
			return len(docs) > 0
		}
		return cursor, has("servingoriginal"), has("servingappended")
	}

	// Round 1 captures the original file; the append lands before its first
	// batch reads, after the inventory was accepted.
	added := false
	first := run(func(int) {
		if added {
			return
		}
		added = true
		file, openErr := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if openErr != nil {
			t.Error(openErr)
			return
		}
		if _, writeErr := file.WriteString(appended); writeErr != nil {
			t.Error(writeErr)
		}
		if closeErr := file.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if !added {
		t.Fatal("serving round had no batch")
	}
	if len(first.Session.Issues) != 0 {
		t.Fatalf("legal append reported as a session issue: %+v", first.Session.Issues)
	}
	cursor, hasOriginal, hasAppended := observe()
	if cursor != int64(len(original)) || !hasOriginal || hasAppended {
		t.Fatalf("round 1 cursor=%d want=%d original=%t appended=%t", cursor, len(original), hasOriginal, hasAppended)
	}

	// Round 2 reads the appended record.
	run(nil)
	cursor, hasOriginal, hasAppended = observe()
	if cursor != int64(len(original)+len(appended)) || !hasOriginal || !hasAppended {
		t.Fatalf("round 2 cursor=%d want=%d original=%t appended=%t", cursor, len(original)+len(appended), hasOriginal, hasAppended)
	}
}
