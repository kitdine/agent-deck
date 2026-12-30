package usage

import (
	"path/filepath"
	"strings"
	"testing"
)

// A rebuild reads each checkpointed source from its start, which counts once
// for the source, as it does for a compact Claude source. Neither a first read
// nor a scan of what is known is one.
func TestRebuildCountsCheckpointedSourcesAsReplaced(t *testing.T) {
	const (
		codex = `{"timestamp":"2026-08-18T10:00:00Z","type":"session_meta","payload":{"id":"one"}}
{"timestamp":"2026-08-18T10:00:01Z","type":"turn_context","payload":{"turn_id":"t1","model":"gpt-5"}}
{"timestamp":"2026-08-18T10:00:02Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":5,"output_tokens":1},"last_token_usage":{"input_tokens":5,"output_tokens":1}}}}
`
		more = `{"timestamp":"2026-08-18T10:00:03Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":9,"output_tokens":2},"last_token_usage":{"input_tokens":4,"output_tokens":1}}}}
`
		rollout = "rollout-2026-08-18T10-00-00-019fed00-0000-7000-8000-000000000001.jsonl"
	)
	for name, source := range map[string]struct{ path, content, more string }{
		"codex":                    {filepath.Join(".codex", "sessions", "one.jsonl"), codex, more},
		"codex rollout":            {filepath.Join(".codex", "sessions", "2026", "08", "18", rollout), codex, more},
		"compressed codex rollout": {filepath.Join(".codex", "sessions", "2026", "08", "18", rollout+".zst"), codex, more},
		"claude": {filepath.Join(".claude", "projects", "p", "s.jsonl"), claudeLine{"s", "m1", "r1", 20, 1}.String(),
			claudeLine{"s", "m2", "r2", 30, 2}.String()},
	} {
		t.Run(name, func(t *testing.T) {
			s := identityService(t)
			path := filepath.Join(s.Home, source.path)
			check := func(when string, changes map[string]int, imported, replaced int) {
				t.Helper()
				if changes["files"] != 1 || changes["imported"] != imported || changes["updated"] != 0 || changes["replaced"] != replaced || changes["source_resets"] != 0 {
					t.Fatalf("%s: %v, want imported=%d replaced=%d", when, changes, imported, replaced)
				}
			}
			write := func(content string) {
				if strings.HasSuffix(path, ".zst") {
					writeRolloutBytes(t, path, rolloutEncoder(t).EncodeAll([]byte(content), nil))
					return
				}
				writeSource(t, path, strings.TrimSuffix(content, "\n"))
			}
			content := strings.TrimSuffix(source.content, "\n") + "\n"
			write(content)
			check("a first rebuild", rebuildUsage(t, s), 1, 0)
			check("a scan", scanFacts(t, s), 0, 0)
			check("a rebuild", rebuildUsage(t, s), 0, 1)
			write(content + source.more)
			check("a rebuild after an append", rebuildUsage(t, s), 1, 1)
			check("a last scan", scanFacts(t, s), 0, 0)
		})
	}
}
