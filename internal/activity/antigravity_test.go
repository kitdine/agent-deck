package activity

import (
	"testing"
)

func TestAntigravityCompletionComparesInstants(t *testing.T) {
	const whole = "2026-11-20T12:00:00Z"
	const fraction = "2026-11-20T12:00:00.1Z"
	for _, tc := range []struct{ start, end, status, want string }{
		{whole, fraction, "completed", fraction},
		{fraction, whole, "completed", ""},
		{fraction, fraction, "failed", fraction},
		{whole, fraction, "started", ""},
		{whole, "invalid", "completed", ""},
		{"", fraction, "completed", ""},
	} {
		tools := []any{map[string]any{"name": "read_file", "completed_at": tc.end, "status": tc.status}}
		calls := AntigravityCalls("event", "session", "gemini", tc.start, "fixture-path", "/work", "fixture", 0, 1, tools)
		if len(calls) != 1 || calls[0].CompletedAt != tc.want {
			t.Errorf("start %q, end %q, status %q: want completion %q, got %+v", tc.start, tc.end, tc.status, tc.want, calls)
		}
	}
}

func TestAntigravityToolsUseSafeMetadata(t *testing.T) {
	cases := []struct{ name, kind string }{
		{"read_file", "read"}, {"view_file", "read"}, {"grep_search", "read"}, {"list_dir", "read"}, {"find_by_name", "read"},
		{"write_file", "edit"}, {"edit_file", "edit"}, {"write_to_file", "edit"}, {"replace_file_content", "edit"}, {"multi_replace_file_content", "edit"},
		{"run_command", "bash"}, {"call_mcp_tool", "mcp"}, {"mcp_disk_search_files", "mcp"},
		{"enter_plan_mode", "other"}, {"exit_plan_mode", "other"}, {"update_steps", "other"},
		{"invoke_subagent", "other"}, {"manage_task", "other"}, {"FauxNativeUnknown", "other"},
	}
	var tools []any
	for _, tc := range cases {
		tools = append(tools, map[string]any{"name": tc.name, "arguments": map[string]any{"file_path": "/work/faux-path"}, "status": "FauxUnapprovedStatus"})
	}
	with := func(salt string, calls []any) []Record {
		return AntigravityCalls("stable-event", "fixture", "gemini", "2026-11-20T08:00:00Z", "fixture-path", "/work", salt, 0, 1, calls)
	}
	left, right := with("machine-one", tools), with("machine-two", tools)
	if len(left) != len(cases) || len(right) != len(cases) {
		t.Fatal("missing tool")
	}
	for i, tc := range cases {
		if left[i].ToolKind != tc.kind || left[i].Status != "" || left[i].Key != right[i].Key {
			t.Errorf("unsafe or unstable call: %+v", left[i])
		}
		if i > 0 && left[i].Key == left[i-1].Key {
			t.Error("sequence did not distinguish calls")
		}
		if tc.kind == "read" || tc.kind == "edit" {
			if len(left[i].Files) != 1 || len(right[i].Files) != 1 || left[i].Files[0].BaseName != "" ||
				left[i].Files[0].PathDigest == right[i].Files[0].PathDigest || left[i].Files[0].Wrote != (tc.kind == "edit") {
				t.Errorf("unsafe file reduction: %+v", left[i].Files)
			}
		}
	}
	if left[12].MCPServer != "disk" || left[18].Tool != "other" {
		t.Fatalf("unsafe MCP or unknown reduction: %+v %+v", left[12], left[18])
	}
	explicit := map[string]any{"name": "write_file", "id": "native-id", "status": "failed"}
	a, b := with("machine-one", []any{explicit, explicit}), with("machine-one", []any{tools[0], explicit})
	if len(a) != 1 || len(b) != 2 || a[0].Key != b[1].Key || a[0].Status != "failed" {
		t.Fatalf("explicit ID or state did not survive replay: %v %v", a, b)
	}
}
