package scanruntime

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// Start at discovery on every pass. A metadata-only pass may use the
// ordinary shared path after the first complete serving publication.
func TestGuardianWholeRoundParity(t *testing.T) {
	for _, mode := range []string{"usage", "shared", "single", "priority", "history"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			home := t.TempDir()
			root, _, err := prepareStateRoot(filepath.Join(home, "state"))
			if err != nil {
				t.Fatal(err)
			}
			now := time.Date(2026, 11, 12, 12, 0, 0, 0, time.Local)
			at := now.UTC().Format(time.RFC3339Nano)
			dir := filepath.Join(home, ".codex", "sessions")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			const parent = "8199b283-4635-4e6a-acb0-be35e3af2601"
			const child = "8199b283-4635-4e6a-acb0-be35e3af2602"
			const other = "8199b283-4635-4e6a-acb0-be35e3af2603"
			const tokens = `{"input_tokens":200,"cached_input_tokens":10,"cache_write_input_tokens":0,"output_tokens":10,"reasoning_output_tokens":0,"total_tokens":210}`
			record := func(kind, payload string) string {
				return fmt.Sprintf(`{"timestamp":%q,"type":%q,"payload":%s}`, at, kind, payload)
			}
			put := func(name string, lines ...string) string {
				t.Helper()
				p := filepath.Join(dir, name+".jsonl")
				if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
				when := now
				if mode == "priority" && name != "G" || mode == "history" && name == "G" {
					when = now.AddDate(0, 0, -7)
				}
				if err := os.Chtimes(p, when, when); err != nil {
					t.Fatal(err)
				}
				return p
			}
			exec := func(name, id string) {
				put(name, record("session_meta", fmt.Sprintf(`{"id":%q,"session_id":%q,"parent_thread_id":%q,"thread_source":"guardian_review","source":{"subagent":{"other":"guardian"}},"cli_version":"0.220.0"}`, id, parent, parent)),
					record("event_msg", `{"type":"task_started","turn_id":"child"}`),
					record("turn_context", `{"turn_id":"child","root_turn_id":"origin","model":"gpt-5.4"}`),
					record("token_usage_record", fmt.Sprintf(`{"thread_id":%q,"session_id":%q,"turn_id":"child","root_turn_id":"origin","response_id":"response","model":"gpt-5.4","usage":%s}`, id, parent, tokens)))
			}
			exec("B", child)
			exec("C", other)
			g := put("G", record("session_meta", fmt.Sprintf(`{"id":%q,"session_id":%q,"cli_version":"0.220.0"}`, parent, parent)),
				record("event_msg", fmt.Sprintf(`{"type":"raw_response_completed","response_id":"response","guardian":{"parent_turn_id":"origin","model":"gpt-5.4"},"token_usage":%s}`, tokens)))
			key := fmt.Sprintf("codex:response:%x:guardian:%s", sha256.Sum256([]byte("response")), parent)
			for pass := range 3 {
				if pass == 1 {
					if err := os.Remove(g); err != nil {
						t.Fatal(err)
					}
				}
				if mode == "usage" {
					core, err := store.Open(ctx, root)
					if err != nil {
						t.Fatal(err)
					}
					service := usage.New(core, home)
					if _, err := service.Scan(ctx); err != nil {
						t.Fatal(err)
					}
					if err := core.Close(); err != nil {
						t.Fatal(err)
					}
				} else {
					r := newRound(home)
					r.cacheNow = func() time.Time { return now }
					r.serving = mode != "shared"
					var batches int
					r.beforeServingBatch = func(i int) {
						batches++
						if i > 0 && (r.publication == nil || r.publication.Header.UsageCoverage.State == "complete") {
							t.Errorf("history began without a pending publication")
						}
					}
					r.execute(ctx, root, false)
					result, err := r.wait(ctx, ScopeBoth)
					if err != nil || result.Usage.State != "completed" || result.Session.State != "completed" || len(result.Usage.Issues)+len(result.Session.Issues) != 0 {
						t.Fatalf("round %d: %+v %+v %v", pass, result.Usage, result.Session, err)
					}
					if pass == 0 && batches != map[string]int{"shared": 0, "single": 1, "priority": 2, "history": 2}[mode] {
						t.Fatalf("unexpected production batches %d", batches)
					}
				}
				func() {
					t.Helper()
					core, err := store.OpenReadOnly(ctx, root)
					if err != nil {
						t.Fatal(err)
					}
					defer core.Close()
					var count, input int
					var carrier, k, scope string
					var pending int
					if err := core.DB.QueryRowContext(ctx, `SELECT count(*),sum(input_tokens),min(source_path),min(event_key),min(json_extract(facts_json,'$.codex_rollout.scope')),sum(instr(facts_json,'"pending":true')>0)
      FROM usage_events LEFT JOIN usage_request_facts USING(event_key)`).Scan(&count, &input, &carrier, &k, &scope, &pending); err != nil || count != 1 || input != 200 || carrier != g || k != key || scope != "unplaced" || pending != 0 {
						t.Fatalf("pass %d: count=%d input=%d path=%s key=%s scope=%s pending=%d err=%v", pass, count, input, carrier, k, scope, pending, err)
					}
					s := usage.New(core, home)
					summary, err := s.Summary(ctx)
					if err != nil || summary.Counts["events"] != 1 || summary.Tokens["input_tokens"] != 200 || !slices.Contains(summary.Warnings, "session_tree_response_conflict") {
						t.Fatalf("summary=%+v %v", summary, err)
					}
					if mode == "usage" {
						return
					}
					index, err := store.OpenSessionsReadOnly(ctx, root)
					if err != nil {
						t.Fatal(err)
					}
					defer index.Close()
					for _, db := range []*store.Store{core, index} {
						c, err := db.ReadSourceCoverage(ctx)
						if err != nil || c.State != "complete" || c.Committed != c.Sources || c.Sources != 3-min(pass, 1) {
							t.Fatalf("pass %d: coverage=%+v %v", pass, c, err)
						}
					}
					view, err := (desktop.Service{StateRoot: root, Home: home, Now: func() time.Time { return now }}).ReadOrBootstrapServingSnapshot(ctx, desktop.Request{WireVersion: desktop.WireVersion, RecentLimit: desktop.DefaultRecentLimit})
					u := view.Payload.Data.Usage
					if err != nil || !u.Available || u.Tokens["input_tokens"] != 200 || u.Counts["events"] != 1 || !slices.Contains(u.Warnings, "session_tree_response_conflict") || view.Header.UsageCoverage.State != "complete" {
						t.Fatalf("pass %d: coverage=%+v got %v %v %v", pass, view.Header.UsageCoverage, u.Tokens, u.Warnings, err)
					}
				}()
			}
		})
	}
}
