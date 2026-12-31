package scanruntime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/store/storetest"
	"github.com/kitdine/agent-deck/internal/usage"
	"github.com/klauspost/compress/zstd"
)

// Reverse the source identity migration as well as the coverage migrations.
// Keep the populated legacy checkpoint and ledger through the upgrade.
const parityCore41 = storetest.CoreSchema42 + `
UPDATE usage_source_files SET parser_version=16 WHERE client='claude';
DROP TABLE usage_correction_evidence;
DROP TABLE usage_replay_pending;
ALTER TABLE usage_source_files DROP COLUMN adapter_cursor;
ALTER TABLE usage_source_files DROP COLUMN format_id;
ALTER TABLE usage_source_files DROP COLUMN source_kind;
ALTER TABLE usage_source_files DROP COLUMN client;
CREATE TRIGGER telemetry_jsonl_retracts_otel AFTER INSERT ON usage_events
WHEN NEW.client = 'codex' AND substr(NEW.source_path, 1, 5) <> 'otel:'
 AND EXISTS (SELECT 1 FROM telemetry_sessions WHERE client = 'codex' AND session_id = NEW.session_id)
BEGIN
 DELETE FROM telemetry_contributions WHERE observation_key IN
  (SELECT observation_key FROM telemetry_observations WHERE thread_id = NEW.session_id);
 UPDATE telemetry_observations SET state = 'jsonl_owned', reason = 'jsonl_evidence'
  WHERE thread_id = NEW.session_id AND state IN ('pending','otel_owned');
 DELETE FROM usage_events WHERE client = 'codex' AND session_id = NEW.session_id AND substr(source_path, 1, 5) = 'otel:';
 DELETE FROM telemetry_sessions WHERE client = 'codex' AND session_id = NEW.session_id;
 UPDATE usage_sessions SET
  first_at = (SELECT min(event_at) FROM usage_events WHERE client = 'codex' AND session_id = NEW.session_id),
  last_at = (SELECT max(event_at) FROM usage_events WHERE client = 'codex' AND session_id = NEW.session_id)
  WHERE client = 'codex' AND session_id = NEW.session_id;
END;
UPDATE schema_metadata SET version=41;`

func TestUpgradeParityMatrix(t *testing.T) {
	for _, mode := range []string{"fresh", "append", "upgrade", "interrupted"} {
		t.Run(mode, func(t *testing.T) {
			ctx, home := t.Context(), t.TempDir()
			state, _, rootErr := prepareStateRoot(filepath.Join(home, "state"))
			if rootErr != nil {
				t.Fatal(rootErr)
			}
			at := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(home, ".codex", "sessions", "shared.jsonl")
			check(os.MkdirAll(filepath.Dir(path), 0700))
			// Cached input is part of the ten input tokens. Cache writes
			// have their own counter and are not added to the total of 12.
			const first = `{"type":"session_meta","payload":{"id":"shared"}}
{"type":"turn_context","payload":{"turn_id":"turn-1","model":"gpt-5"}}
{"type":"visible_user_prompt","session_id":"shared","payload":{"text":"firstneedle"}}
{"timestamp":"2026-10-02T12:00:00Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":10,"cached_input_tokens":3,"output_tokens":2,"cache_write_input_tokens":5,"total_tokens":12}}}}
`
			check(os.WriteFile(path, []byte(first), 0600))
			claude := filepath.Join(home, ".claude", "projects", "p", "shared.jsonl")
			check(os.MkdirAll(filepath.Dir(claude), 0700))
			check(os.WriteFile(claude, []byte(`{"type":"assistant","timestamp":"2026-10-02T12:00:00Z","sessionId":"shared","requestId":"r1","message":{"id":"m1","model":"claude-sonnet-4-5","usage":{"input_tokens":13,"output_tokens":3,"cache_read_input_tokens":7,"cache_creation_input_tokens":5,"cache_creation":{"ephemeral_5m_input_tokens":2,"ephemeral_1h_input_tokens":3}}}}`+"\n"), 0600))
			round := func() {
				t.Helper()
				r := newRound(home)
				r.cacheNow = func() time.Time { return at }
				r.execute(ctx, state, false)
				res, err := r.wait(ctx, ScopeBoth)
				check(err)
				if res.Usage.State != "completed" || res.Session.State != "completed" {
					t.Fatalf("round: %+v", res)
				}
			}
			// A row per client, UTC day, session and model. Every stored token
			// column is explicit, including the two distinct cache write durations.
			const c = "claude|2026-10-02|shared|claude-sonnet-4-5|13|0|3|7|5|2|3|0"
			const x = "codex|2026-10-02|shared|gpt-5|10|3|2|0|0|0|0|5"
			const late = "codex|2026-10-01|shared|gpt-5|4|0|0|0|0|0|0|0"
			assert := func(want ...string) {
				t.Helper()
				db, err := store.OpenReadOnly(ctx, state)
				check(err)
				defer db.Close()
				rows, err := db.DB.Query(`SELECT printf('%s|%s|%s|%s|%d|%d|%d|%d|%d|%d|%d|%d',client,substr(event_at,1,10),session_id,model,input_tokens,cached_input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,cache_write_5m_tokens,cache_write_1h_tokens,cache_write_tokens) FROM usage_events ORDER BY 1`)
				check(err)
				defer rows.Close()
				var got []string
				for rows.Next() {
					var v string
					check(rows.Scan(&v))
					got = append(got, v)
				}
				check(rows.Err())
				if !slices.Equal(got, want) {
					t.Fatalf("ledger %q want %q", got, want)
				}
			}
			if mode != "fresh" {
				round()
				assert(c, x)
			}
			if mode == "upgrade" {
				db, err := store.Open(ctx, state)
				check(err)
				_, err = db.DB.Exec(parityCore41)
				check(err)
				check(db.Close())
				execIndex(t, state, storetest.SessionStorage1)
			}
			appendRolloutFixture(t, path, "shared", "lateneedle", at.AddDate(0, 0, -1), 4)
			if mode == "interrupted" {
				db, err := store.Open(ctx, state)
				check(err)
				s := usage.New(db, home)
				s.MachineIdentity = func(context.Context) (string, error) { return "fixture", nil }
				_, err = s.Scan(ctx)
				check(err)
				check(db.Close())
				assert(c, late, x)
				index, err := store.OpenSessions(ctx, state)
				check(err)
				canceled, cancel := context.WithCancel(ctx)
				cancel()
				if _, err = session.Scan(canceled, index.DB, home); !errors.Is(err, context.Canceled) {
					t.Fatalf("session interruption: %v", err)
				}
				docs, err := session.Search(ctx, index.DB, "lateneedle")
				check(err)
				if len(docs) != 0 {
					t.Fatal("canceled index advanced")
				}
				check(index.Close())
			}
			round()
			assert(c, late, x)
			index, err := store.OpenSessions(ctx, state)
			check(err)
			docs, err := session.Search(ctx, index.DB, "lateneedle")
			check(err)
			check(index.Close())
			if len(docs) != 1 {
				t.Fatalf("recovered documents: %d", len(docs))
			}
			body, err := os.ReadFile(path)
			check(err)
			enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
			check(err)
			check(os.WriteFile(path+".zst", enc.EncodeAll(body, nil), 0600))
			check(enc.Close())
			check(os.Remove(path))
			round()
			assert(c, late, x)
			for range 2 {
				db, err := store.Open(ctx, state)
				check(err)
				s := usage.New(db, home)
				s.MachineIdentity = func(context.Context) (string, error) { return "fixture", nil }
				_, warnings, err := s.Rebuild(ctx)
				check(err)
				if len(warnings) != 0 {
					t.Fatal(warnings)
				}
				check(db.Close())
				assert(c, late, x)
			}
		})
	}
}
