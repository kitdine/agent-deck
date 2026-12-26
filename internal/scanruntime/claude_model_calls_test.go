package scanruntime

import (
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
