package scanruntime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/klauspost/compress/zstd"
)

func TestCodexRolloutAttributionRoundPublishesCanonicalOwner(t *testing.T) {
	for _, serving := range []bool{false, true} {
		t.Run(fmt.Sprintf("serving=%t", serving), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			home := t.TempDir()
			state, _, err := prepareStateRoot(filepath.Join(home, "state"))
			if err != nil {
				t.Fatal(err)
			}
			const child, parent = "8da70202-9bf7-4a5a-8095-b653f4ad0f62", "7ea83442-7641-464e-af9a-b37270701261"
			now := time.Now().UTC()
			at := now.Format(time.RFC3339Nano)
			sessions := filepath.Join(home, ".codex", "sessions")
			if err = os.MkdirAll(sessions, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(sessions, "rollout-"+now.Format("2006-01-02T15-04-05")+"-"+child+".jsonl")
			head := fmt.Sprintf(`{"type":"session_meta","timestamp":%q,"payload":{"id":%q,"session_id":%q}}
{"type":"turn_context","payload":{"turn_id":"local-turn","model":"gpt-5.4"}}
`, at, child, parent)
			request := func(response string, input int) string {
				return fmt.Sprintf(`{"type":"token_usage_record","timestamp":%q,"payload":{"thread_id":%q,"session_id":%q,"turn_id":"local-turn","root_turn_id":"local-turn","response_id":%q,"model":"gpt-5.4","usage":{"input_tokens":%d,"cached_input_tokens":1,"output_tokens":2}}}
`, at, child, parent, response, input)
			}
			body := head + request("first", 210)
			if err = os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			run := func() Result {
				t.Helper()
				round := newRound(home)
				round.serving = serving
				round.cacheNow = func() time.Time { return now }
				round.execute(ctx, state, false)
				result, err := round.wait(ctx, ScopeBoth)
				if err != nil {
					t.Fatal(err)
				}
				return result
			}
			assert := func(count, input int) {
				t.Helper()
				core, err := store.OpenReadOnly(ctx, state)
				if err != nil {
					t.Fatal(err)
				}
				defer core.Close()
				var n, tokens int
				var owners string
				err = core.DB.QueryRowContext(ctx, `SELECT COUNT(*),SUM(input_tokens),group_concat(DISTINCT session_id)
FROM usage_events WHERE client='codex'`).Scan(&n, &tokens, &owners)
				if err != nil || n != count || tokens != input || owners != child {
					t.Fatalf("count=%d input=%d owner=%q err=%v", n, tokens, owners, err)
				}
			}
			if result := run(); result.Usage.State != "completed" || len(result.Usage.Issues) != 0 {
				t.Fatalf("initial round=%+v", result.Usage)
			}
			assert(1, 210)
			encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
			if err != nil {
				t.Fatal(err)
			}
			defer encoder.Close()
			frame := encoder.EncodeAll([]byte(body+request("second", 90)), nil)
			if err = os.WriteFile(path+".zst", frame[:len(frame)-1], 0600); err != nil {
				t.Fatal(err)
			}
			if err = os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if result := run(); result.Usage.State != "completed" || len(result.Usage.Issues) != 1 {
				t.Fatalf("unreadable generation round=%+v", result.Usage)
			}
			assert(1, 210)
			if err = os.WriteFile(path+".zst", frame, 0600); err != nil {
				t.Fatal(err)
			}
			if result := run(); result.Usage.State != "completed" || len(result.Usage.Issues) != 0 {
				t.Fatalf("recovered round=%+v", result.Usage)
			}
			assert(2, 300)
		})
	}
}
