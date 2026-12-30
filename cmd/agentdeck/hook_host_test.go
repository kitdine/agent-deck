package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/store"
)

// hookHostEnvironment is what tells the client that runs a Hook. It names
// every variable the Hook looks at, because the tests themselves may run
// inside Claude Code or Cursor.
func hookHostEnvironment(client string) []string {
	claudeCode := ""
	if client == "claude" {
		claudeCode = "1"
	}
	return []string{"CLAUDECODE=" + claudeCode, "CURSOR_VERSION=", "CURSOR_PROJECT_DIR="}
}

// setHookHost makes this process look like a Hook that client runs.
func setHookHost(t *testing.T, client string) {
	t.Helper()
	for _, entry := range hookHostEnvironment(client) {
		name, value, _ := strings.Cut(entry, "=")
		t.Setenv(name, value)
	}
}

type hookHostEvent struct{ client, name, body string }

// hookHostFixture is a home and a state with a completed official selection
// for both clients, and one event of each kind that is stored for them. The
// Claude transcripts are inside Claude's own directory.
func hookHostFixture(t *testing.T) (state string, events []hookHostEvent) {
	t.Helper()
	home := t.TempDir()
	withTestHome(t, home)
	settings := filepath.Join(home, ".claude", "settings.json")
	claude := filepath.Join(home, ".claude", "projects", "-fixture", "s1.jsonl")
	codex := filepath.Join(home, ".codex", "sessions", "rollout-s1.jsonl")
	for path, body := range map[string]string{settings: "{}\n", claude: "{}\n", codex: "{}\n"} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	state = filepath.Join(t.TempDir(), "state")
	database, err := store.Open(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.DB.Exec(`
		INSERT INTO providers(id,name,endpoint,credential_ref,multiplier,created_at,updated_at)
		VALUES(1,'official','x','','1','2026-12-01T00:00:00Z','2026-12-01T00:00:00Z');
		INSERT INTO provider_selections(provider_id,client,provider_name_snapshot,endpoint_snapshot,multiplier_snapshot,selected_at)
		VALUES(1,'codex','official','x','1','2026-12-01T00:00:00Z'),(1,'claude','official','x','1','2026-12-01T00:00:00Z');
		UPDATE derived_snapshot_generation SET dirty=0;`); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	return state, []hookHostEvent{
		{"claude", "SessionStart", fmt.Sprintf(`{"session_id":"s1","hook_event_name":"SessionStart","source":"startup","transcript_path":%q}`, claude)},
		{"claude", "ConfigChange", fmt.Sprintf(`{"session_id":"s1","hook_event_name":"ConfigChange","source":"user_settings","file_path":%q}`, settings)},
		{"claude", "SessionEnd", `{"session_id":"s1","hook_event_name":"SessionEnd"}`},
		{"codex", "SessionStart", fmt.Sprintf(`{"session_id":"s1","hook_event_name":"SessionStart","source":"startup","transcript_path":%q}`, codex)},
	}
}

// fromCursor adds the field that Cursor adds to every event.
func (e hookHostEvent) fromCursor() hookHostEvent {
	e.body = strings.TrimSuffix(e.body, "}") + `,"cursor_version":"2.0.0"}`
	return e
}

func (e hookHostEvent) send(t *testing.T, state string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := execute([]string{"--state-dir", state, "usage", "hook", "event", e.client}, strings.NewReader(e.body), &stdout, &stderr)
	if code != 0 || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}

// hookEffects is everything a stored event changes.
type hookEffects struct{ observations, routes, quotaRevision, derivedDirty int }

func readHookEffects(t *testing.T, state string) (effects hookEffects) {
	t.Helper()
	core, err := store.OpenReadOnly(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	if err := core.DB.QueryRow(`SELECT (SELECT count(*) FROM usage_session_observations), (SELECT count(*) FROM usage_session_routes),
		(SELECT revision FROM quota_projection_revision), (SELECT dirty FROM derived_snapshot_generation)`).
		Scan(&effects.observations, &effects.routes, &effects.quotaRevision, &effects.derivedDirty); err != nil {
		t.Fatal(err)
	}
	return effects
}

// Cursor runs the Hooks in Claude's settings when its own sessions start and
// end. Nothing of an event from another program than the named client is kept.
func TestUsageHookEventIgnoresOtherHosts(t *testing.T) {
	state, events := hookHostFixture(t)
	ahead := copyState(t, state)
	execState(t, ahead, "agentdeck.sqlite3", `UPDATE schema_metadata SET version=99`)
	refusals := filepath.Join(ahead, "hook-refusals.json")
	before := readHookEffects(t, state)
	for _, host := range []struct {
		name       string
		env        []string
		field      bool // the event has cursor_version
		claudeOnly bool // the host is no evidence against Codex
	}{
		{"Cursor", []string{"CURSOR_VERSION=2.0.0", "CURSOR_PROJECT_DIR=/p", "CLAUDE_PROJECT_DIR=/p"}, true, false},
		{"Cursor in Claude Code by version", []string{"CLAUDECODE=1", "CURSOR_VERSION=2.0.0"}, false, false},
		{"Cursor in Claude Code by project", []string{"CLAUDECODE=1", "CURSOR_PROJECT_DIR=/p"}, false, false},
		{"Cursor in Claude Code by event", []string{"CLAUDECODE=1"}, true, false},
		{"unmarked", nil, false, true},
		{"empty CLAUDECODE", []string{"CLAUDECODE="}, false, true},
		{"CLAUDECODE=0", []string{"CLAUDECODE=0"}, false, true},
		{"CLAUDECODE=true", []string{"CLAUDECODE=true"}, false, true},
	} {
		for _, event := range events {
			if host.claudeOnly && event.client != "claude" {
				continue
			}
			t.Run(host.name+"/"+event.client+" "+event.name, func(t *testing.T) {
				setHookHost(t, "codex")
				if host.env == nil {
					// Absent, not only empty; setHookHost restores it.
					if err := os.Unsetenv("CLAUDECODE"); err != nil {
						t.Fatal(err)
					}
				}
				for _, entry := range host.env {
					name, value, _ := strings.Cut(entry, "=")
					t.Setenv(name, value)
				}
				if host.field {
					event = event.fromCursor()
				}
				event.send(t, state)
				if after := readHookEffects(t, state); after != before {
					t.Errorf("the state changed from %+v to %+v", before, after)
				}
				absent := filepath.Join(t.TempDir(), "state")
				event.send(t, absent)
				if _, err := os.Lstat(absent); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("the state root was created: %v", err)
				}
				event.send(t, ahead)
				if _, err := os.Lstat(refusals); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("a refusal was recorded: %v", err)
					_ = os.Remove(refusals)
				}
				before = readHookEffects(t, state)
			})
		}
	}
}

func TestUsageHookEventStoresEventsOfItsClient(t *testing.T) {
	state, events := hookHostFixture(t)
	for i, want := range []hookEffects{
		{observations: 1, routes: 1, quotaRevision: 1, derivedDirty: 1},
		{observations: 1, routes: 0, quotaRevision: 1, derivedDirty: 1},
		{observations: 1, routes: 0, quotaRevision: 1, derivedDirty: 1},
		{observations: 1, routes: 1, quotaRevision: 1, derivedDirty: 1},
	} {
		event := events[i]
		t.Run(event.client+" "+event.name, func(t *testing.T) {
			setHookHost(t, event.client)
			state := copyState(t, state)
			want.quotaRevision += readHookEffects(t, state).quotaRevision
			event.send(t, state)
			if got := readHookEffects(t, state); got != want {
				t.Errorf("stored %+v, want %+v", got, want)
			}
		})
	}
}

// Each of these events upgrades an older state when its client sends it. An
// ignored one leaves both databases as they were.
func TestUsageHookEventFromOtherHostsLeavesOldState(t *testing.T) {
	start := hookHostEvent{"codex", "SessionStart", hookFixture(t)}
	end := hookHostEvent{"claude", "SessionEnd", `{"session_id":"s1","hook_event_name":"SessionEnd"}`}
	template := oldState(t)
	old := stateVersions(t, copyState(t, template))
	for _, tc := range []struct {
		name  string
		event hookHostEvent
		env   []string // beside what the client itself sets
		keeps bool
	}{
		{"claude/its own", end, nil, false},
		{"claude/CURSOR_VERSION", end, []string{"CURSOR_VERSION=2.0.0"}, true},
		{"claude/CURSOR_PROJECT_DIR", end, []string{"CURSOR_PROJECT_DIR=/p"}, true},
		{"claude/cursor_version", end.fromCursor(), nil, true},
		{"claude/no CLAUDECODE", end, []string{"CLAUDECODE="}, true},
		{"codex/its own", start, nil, false},
		{"codex/CURSOR_VERSION", start, []string{"CURSOR_VERSION=2.0.0"}, true},
		{"codex/CURSOR_PROJECT_DIR", start, []string{"CURSOR_PROJECT_DIR=/p"}, true},
		{"codex/cursor_version", start.fromCursor(), nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setHookHost(t, tc.event.client)
			for _, entry := range tc.env {
				name, value, _ := strings.Cut(entry, "=")
				t.Setenv(name, value)
			}
			state := copyState(t, template)
			files := func() (names []string) {
				entries, err := os.ReadDir(state)
				if err != nil {
					t.Fatal(err)
				}
				for _, entry := range entries {
					names = append(names, entry.Name())
				}
				return names
			}
			digests, names := databaseDigests(t, state), files()
			tc.event.send(t, state)
			if !tc.keeps {
				if got := stateVersions(t, state); got != [3]int{store.CurrentSchemaVersion, 2, 2} {
					t.Fatalf("the event of the client left state versions %v", got)
				}
				return
			}
			if got := files(); !slices.Equal(got, names) {
				t.Errorf("the state has files %v, want %v", got, names)
			}
			if databaseDigests(t, state) != digests {
				t.Error("a database file changed")
			}
			if got := stateVersions(t, state); got != old {
				t.Errorf("state versions %v, want %v", got, old)
			}
		})
	}
}
