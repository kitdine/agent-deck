package usagehook

import "testing"

func TestAdmitsHost(t *testing.T) {
	const plain = `{"session_id":"s","hook_event_name":"SessionStart","source":"startup"}`
	const cursor = `{"session_id":"s","hook_event_name":"SessionStart","source":"startup","cursor_version":"2.0.0"}`
	for name, tc := range map[string]struct {
		env           map[string]string
		contents      string
		claude, codex bool
	}{
		"Claude Code":                        {map[string]string{"CLAUDECODE": "1"}, plain, true, true},
		"Claude Code with a project":         {map[string]string{"CLAUDECODE": "1", "CLAUDE_PROJECT_DIR": "/p"}, plain, true, true},
		"empty Cursor marks":                 {map[string]string{"CLAUDECODE": "1", "CURSOR_VERSION": "", "CURSOR_PROJECT_DIR": ""}, plain, true, true},
		"nested cursor_version":              {map[string]string{"CLAUDECODE": "1"}, `{"other":{"cursor_version":"2.0.0"}}`, true, true},
		"cursor_version in an array":         {map[string]string{"CLAUDECODE": "1"}, `{"other":[{"cursor_version":"2.0.0"}]}`, true, true},
		"cursor_version as a value":          {map[string]string{"CLAUDECODE": "1"}, `{"session_id":"cursor_version"}`, true, true},
		"no mark":                            {nil, plain, false, true},
		"empty CLAUDECODE":                   {map[string]string{"CLAUDECODE": ""}, plain, false, true},
		"CLAUDECODE=0":                       {map[string]string{"CLAUDECODE": "0"}, plain, false, true},
		"CLAUDECODE=true":                    {map[string]string{"CLAUDECODE": "true"}, plain, false, true},
		"only the project alias":             {map[string]string{"CLAUDE_PROJECT_DIR": "/p"}, plain, false, true},
		"CURSOR_VERSION":                     {map[string]string{"CURSOR_VERSION": "2.0.0"}, plain, false, false},
		"CURSOR_PROJECT_DIR":                 {map[string]string{"CURSOR_PROJECT_DIR": "/p"}, plain, false, false},
		"cursor_version":                     {nil, cursor, false, false},
		"inherited CLAUDECODE, version":      {map[string]string{"CLAUDECODE": "1", "CURSOR_VERSION": "2.0.0"}, plain, false, false},
		"inherited CLAUDECODE, project":      {map[string]string{"CLAUDECODE": "1", "CURSOR_PROJECT_DIR": "/p"}, plain, false, false},
		"inherited CLAUDECODE, event":        {map[string]string{"CLAUDECODE": "1"}, cursor, false, false},
		"inherited CLAUDECODE, empty string": {map[string]string{"CLAUDECODE": "1"}, `{"cursor_version":""}`, false, false},
		"inherited CLAUDECODE, null":         {map[string]string{"CLAUDECODE": "1"}, `{"cursor_version":null}`, false, false},
		"inherited CLAUDECODE, number":       {map[string]string{"CLAUDECODE": "1"}, `{"cursor_version":2}`, false, false},
		"inherited CLAUDECODE, boolean":      {map[string]string{"CLAUDECODE": "1"}, `{"cursor_version":false}`, false, false},
		"inherited CLAUDECODE, object":       {map[string]string{"CLAUDECODE": "1"}, `{"cursor_version":{}}`, false, false},
		"inherited CLAUDECODE, array":        {map[string]string{"CLAUDECODE": "1"}, `{"cursor_version":[]}`, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			getenv := func(name string) string { return tc.env[name] }
			for client, want := range map[Client]bool{ClientClaude: tc.claude, ClientCodex: tc.codex} {
				if got := AdmitsHost(client, getenv, []byte(tc.contents)); got != want {
					t.Errorf("%s: admitted %v, want %v", client, got, want)
				}
			}
		})
	}
}
