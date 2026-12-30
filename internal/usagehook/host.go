package usagehook

import "encoding/json"

// AdmitsHost reports whether a hook event for client comes from that client
// rather than from another program that runs the hooks in its configuration.
//
// Cursor runs the hooks in Claude's settings. Its marks are checked first,
// because a Cursor started from a Claude Code terminal inherits CLAUDECODE.
// Claude Code sets CLAUDECODE=1 for the hooks it runs; Codex documents no such
// variable, so only the marks of other programs are held against it.
func AdmitsHost(client Client, getenv func(string) string, contents []byte) bool {
	if getenv("CURSOR_VERSION") != "" || getenv("CURSOR_PROJECT_DIR") != "" {
		return false
	}
	// ParseEvent reports input that is not one JSON object.
	var event map[string]json.RawMessage
	_ = json.Unmarshal(contents, &event)
	if _, ok := event["cursor_version"]; ok {
		return false
	}
	return client != ClientClaude || getenv("CLAUDECODE") == "1"
}
