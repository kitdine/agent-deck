package scanruntime

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/store"
)

// Session coverage completes without a checkpoint for a source that only
// serves usage, in ordinary and serving rounds.
func TestSessionCoverageDoesNotAwaitClaudeModelCalls(t *testing.T) {
	for _, serving := range []bool{false, true} {
		t.Run(map[bool]string{false: "Ordinary", true: "Serving"}[serving], func(t *testing.T) {
			home, root := t.TempDir(), acpStateRoot(t)
			project := filepath.Join(home, ".claude", "projects", "p")
			record := filepath.Join(project, "S", "subagents", "model-calls", "calls.jsonl.record")
			if err := os.MkdirAll(filepath.Dir(record), 0o700); err != nil {
				t.Fatal(err)
			}
			for path, content := range map[string]string{
				filepath.Join(project, "S.jsonl"): `{"type":"assistant","sessionId":"S","timestamp":"2026-11-21T12:00:00Z","message":{"id":"m","role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"text","text":"reply"}],"usage":{"input_tokens":11,"output_tokens":3}}}` + "\n",
				record:                            `{"type":"attachment","uuid":"u","sessionId":"S","timestamp":"2026-11-21T12:01:00Z","attachment":{"type":"model_call","source":"compact","sent":{"model":"claude-sonnet-4-6"}}}` + "\n",
			} {
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			r := newRound(home)
			r.serving = serving
			r.execute(t.Context(), root, false)
			result, err := r.wait(t.Context(), ScopeBoth)
			if err != nil {
				t.Fatal(err)
			}
			if err := result.ErrorFor(ScopeSession); err != nil || len(result.Session.Issues) != 0 {
				t.Fatalf("session result = %+v (%v)", result.Session, err)
			}
			if result.Usage.Changes["imported"] != 1 {
				t.Fatalf("usage result = %+v, want the transcript's event", result.Usage)
			}
			sessions, err := store.OpenSessions(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer sessions.Close()
			coverage, err := sessions.ReadSourceCoverage(t.Context())
			if err != nil || coverage.State != "complete" || coverage.Committed != 1 {
				t.Fatalf("session coverage = %+v (%v)", coverage, err)
			}
		})
	}
}

// The call and the message of one request are counted once by whole rounds,
// whichever round brings which, and a round without changes reads neither.
func TestClaudeModelCallsAreCountedOnceAcrossRounds(t *testing.T) {
	const (
		usage   = `"usage":{"input_tokens":11,"output_tokens":3,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}`
		message = `{"type":"assistant","sessionId":"S","requestId":"r","timestamp":"2026-11-21T12:00:00Z","message":{"id":"m","role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"text","text":"reply"}],` + usage + `}}` + "\n"
		call    = `{"type":"attachment","uuid":"u","sessionId":"S","timestamp":"2026-11-21T12:01:00Z","attachment":{"type":"model_call","source":"compact","sent":{"model":"claude-sonnet-4-6"}}}` + "\n" +
			`{"type":"attachment","uuid":"v","parentUuid":"u","sessionId":"S","timestamp":"2026-11-21T12:01:00Z","attachment":{"type":"model_call","source":"compact","came":{"requestId":"r","isAnswered":true,` + usage + `}}}` + "\n"
	)
	for _, serving := range []bool{false, true} {
		for _, callFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("serving=%t, call first=%t", serving, callFirst), func(t *testing.T) {
				home, root := t.TempDir(), acpStateRoot(t)
				project := filepath.Join(home, ".claude", "projects", "p")
				sources := [][2]string{{filepath.Join(project, "S.jsonl"), message},
					{filepath.Join(project, "S", "subagents", "model-calls", "calls.jsonl.record"), call}}
				imported := []int{1, 0, 0}
				if callFirst {
					sources[0], sources[1] = sources[1], sources[0]
					imported[1] = 1 // The message takes the place of the call.
				}
				for i, want := range imported {
					if i < len(sources) {
						if err := os.MkdirAll(filepath.Dir(sources[i][0]), 0o700); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(sources[i][0], []byte(sources[i][1]), 0o600); err != nil {
							t.Fatal(err)
						}
					}
					r := newRound(home)
					r.serving = serving
					r.execute(t.Context(), root, false)
					result, err := r.wait(t.Context(), ScopeBoth)
					if err != nil {
						t.Fatal(err)
					}
					if err := result.ErrorFor(ScopeBoth); err != nil || result.Usage.Changes["imported"] != want || result.Usage.Changes["unsupported"] != 0 {
						t.Fatalf("round %d = %+v (%v)", i, result.Usage, err)
					}
				}
				core, err := store.Open(t.Context(), root)
				if err != nil {
					t.Fatal(err)
				}
				defer core.Close()
				var events, tokens int
				var key string
				if err := core.DB.QueryRow(`SELECT count(*),sum(input_tokens+output_tokens),max(event_key) FROM usage_events`).Scan(&events, &tokens, &key); err != nil {
					t.Fatal(err)
				}
				if events != 1 || tokens != 14 || key != "claude:S:m" {
					t.Fatalf("%d events with %d tokens, last %s", events, tokens, key)
				}
				coverage, err := core.ReadSourceCoverage(t.Context())
				if err != nil || coverage.State != "complete" || coverage.Sources != 2 {
					t.Fatalf("usage coverage = %+v (%v)", coverage, err)
				}
			})
		}
	}
}
