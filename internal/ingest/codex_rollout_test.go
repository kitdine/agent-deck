package ingest

import "testing"

func TestCodexRolloutAttributionSourceMeta(t *testing.T) {
	const child, parent = "8da70202-9bf7-4a5a-8095-b653f4ad0f62", "7ea83442-7641-464e-af9a-b37270701261"
	base := map[string]any{"id": "8DA70202-9BF7-4A5A-8095-B653F4AD0F62", "session_id": parent, "parent_thread_id": parent}
	tests := []struct {
		name, role, parent, fork string
		more                     map[string]any
	}{
		{"user fork", "root", "", parent, map[string]any{"forked_from_id": parent}},
		{"spawn", "spawn", parent, "", map[string]any{"source": map[string]any{"subagent": map[string]any{"thread_spawn": map[string]any{"parent_thread_id": parent}}}}},
		{"guardian", "guardian", parent, "", map[string]any{"thread_source": "guardian_review", "source": map[string]any{"subagent": map[string]any{"other": "guardian"}}}},
		{"review", "review", parent, "", map[string]any{"source": map[string]any{"subagent": "review"}}},
		{"missing proof", "unknown", "", "", map[string]any{"thread_source": "guardian_review"}},
		{"conflicting parents", "spawn", "", "", map[string]any{"source": map[string]any{"subagent": map[string]any{"thread_spawn": map[string]any{"parent_thread_id": child}}}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			meta := make(map[string]any)
			for k, v := range base {
				meta[k] = v
			}
			for k, v := range tc.more {
				meta[k] = v
			}
			got := ReadCodexRolloutMeta(meta)
			if got.Owner != child || got.RootThread != parent || got.Role != tc.role || got.Parent != tc.parent || got.ForkedFrom != tc.fork {
				t.Fatalf("metadata = %+v", got)
			}
		})
	}
	if got := ReadCodexRolloutMeta(map[string]any{"session_id": "legacy", "subagent_history_start_ordinal": float64(42)}); got.Owner != "legacy" || got.OwnOrdinal == nil || *got.OwnOrdinal != 42 {
		t.Fatalf("legacy metadata = %+v", got)
	}
}
