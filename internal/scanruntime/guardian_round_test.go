package scanruntime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// Use the native requester and execution records from the usage attribution
// fixtures. The two files are in different ordinary serving priority batches.
func TestGuardianBatchFinalization(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	root, _, err := prepareStateRoot(filepath.Join(home, "state"))
	if err != nil {
		t.Fatal(err)
	}
	core, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	sessions, err := store.OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	dir := filepath.Join(home, ".codex", "sessions")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const parent = "8199b283-4635-4e6a-acb0-be35e3af2601"
	const child = "8199b283-4635-4e6a-acb0-be35e3af2602"
	const counts = `{"input_tokens":100,"cached_input_tokens":10,"output_tokens":10,"reasoning_output_tokens":0,"cache_write_input_tokens":0,"total_tokens":110}`
	now := time.Date(2026, 11, 12, 12, 0, 0, 0, time.Local)
	at := now.UTC().Format(time.RFC3339Nano)
	write := func(name, body string, mtime time.Time) string {
		t.Helper()
		path := filepath.Join(dir, name+".jsonl")
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatal(err)
		}
		return path
	}
	request := write("parent", fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":%q,"session_id":%q,"cli_version":"0.220.0"}}
{"timestamp":%q,"type":"event_msg","payload":{"type":"raw_response_completed","response_id":"response","guardian":{"parent_turn_id":"root","model":"gpt-5.4","incomplete_error":true},"token_usage":%s}}
`, at, parent, parent, at, counts), now)
	execution := write("child", fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":%q,"session_id":%q,"parent_thread_id":%q,"thread_source":"guardian_review","source":{"subagent":{"other":"guardian"}},"cli_version":"0.220.0"}}
{"timestamp":%q,"type":"event_msg","payload":{"type":"task_started","turn_id":"execution-turn"}}
{"timestamp":%q,"type":"turn_context","payload":{"turn_id":"execution-turn","root_turn_id":"root","model":"gpt-5.4"}}
{"timestamp":%q,"type":"token_usage_record","payload":{"thread_id":%q,"session_id":%q,"turn_id":"execution-turn","root_turn_id":"root","response_id":"response","model":"gpt-5.4","usage":%s}}
`, at, child, parent, parent, at, at, at, child, parent, counts), now.AddDate(0, 0, -7))
	check := func(id string, n int, complete bool) {
		t.Helper()
		for _, db := range []*store.Store{core, sessions} {
			coverage, err := db.ReadSourceCoverage(ctx)
			if err != nil || coverage.InventoryID != id || coverage.Sources != n || (coverage.State == "complete") != complete || complete && coverage.Committed != n {
				t.Fatalf("coverage=%+v want %s %d complete=%t err=%v", coverage, id, n, complete, err)
			}
		}
	}
	run := func(serving bool, batches int) {
		t.Helper()
		sources, err := ingest.Discover(home)
		if err != nil {
			t.Fatal(err)
		}
		if sources == nil {
			sources = []ingest.Source{}
		}
		r := newRound(home)
		r.serving = serving
		r.cacheNow = func() time.Time { return now }
		starts, seen := 0, 0
		begin := func(s *usage.Service, ctx context.Context, inv usage.Inventory) (*usage.GuardianRound, error) {
			starts++
			if len(inv.Entries) != len(sources) {
				t.Error("batch plan lost full inventory")
			}
			return s.BeginGuardianRound(ctx, inv)
		}
		r.beforeServingBatch = func(index int) {
			seen++
			if index == 1 {
				check(r.inventoryID, len(sources), false)
				var pending int
				if err := core.DB.QueryRow(`SELECT count(*) FROM usage_request_facts WHERE instr(facts_json,'"pending":true')>0`).Scan(&pending); err != nil || pending != 1 {
					t.Fatalf("first batch pending=%d err=%v", pending, err)
				}
				if r.publication == nil || r.publication.Header.UsageCoverage.State == "complete" {
					t.Fatal("missing or premature intermediate coverage")
				}
			}
		}
		if serving {
			r.executeServingInventory(ctx, root, now, sources, core, sessions, &nativeCleanup{}, begin)
		} else {
			r.executeSharedInventory(ctx, root, now, sources, core, sessions, nil, nil, &nativeCleanup{}, begin)
		}
		res := r.snapshot()
		if starts != 1 || seen != batches || res.Usage.State != "completed" || res.Session.State != "completed" || len(res.Usage.Issues)+len(res.Session.Issues) != 0 {
			t.Fatalf("starts=%d batches=%d usage=%+v session=%+v", starts, seen, res.Usage, res.Session)
		}
		check(r.inventoryID, len(sources), true)
		var rows, tokens, pending int
		var owner string
		if err = core.DB.QueryRow(`SELECT COUNT(*),SUM(input_tokens),min(session_id),sum(instr(facts_json,'"pending":true')>0) FROM usage_events JOIN usage_request_facts USING(event_key) WHERE event_key GLOB 'codex:response:*'`).Scan(&rows, &tokens, &owner, &pending); err != nil || rows != 1 || tokens != 100 || pending != 0 || owner != child {
			t.Fatalf("rows=%d tokens=%d owner=%q pending=%d err=%v", rows, tokens, owner, pending, err)
		}
	}
	run(true, 2)
	run(true, 1)
	run(false, 0)
	for _, p := range []string{request, execution} {
		if err = os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	run(true, 0)
	run(true, 0)
}
