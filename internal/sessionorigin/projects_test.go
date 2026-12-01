package sessionorigin

import (
	"context"
	"maps"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/session"
)

// Every record shape the clients write without a project directory reaches a
// named project, from the source files to the counts.
func TestNoSessionIsLeftWithoutAProject(t *testing.T) {
	s, home := openStores(t), t.TempDir()
	day := filepath.Join(home, ".codex", "sessions", "2026", "11", "13")
	meta := func(id, fields string) {
		writeLog(t, filepath.Join(day, "rollout-2026-11-13T08-00-00-"+id+".jsonl"),
			`{"timestamp":"2026-11-13T08:00:00Z","type":"session_meta","payload":{"id":"`+id+`"`+fields+`}}`)
	}
	meta("main", `,"cwd":"/work/app"`)
	meta("worktree", `,"cwd":"/work/app/.worktrees/topic"`)
	meta("child", `,"source":{"subagent":{"thread_spawn":{"parent_thread_id":"main"}}}`)
	meta("bare", ``)
	meta("chatgpt", `,"cwd":"`+home+`/Documents/Codex/2026-11-13/referenced-chatgpt-conversation-x"`)
	meta("home", `,"cwd":"`+home+`"`)
	meta("temp", `,"cwd":"/private/tmp/x"`)
	claude := filepath.Join(home, ".claude", "projects")
	writeLog(t, filepath.Join(claude, "-", "usage.jsonl"), localUsage("usage", "2026-11-13T08:00:00Z")...)
	observer := filepath.Join(home, ".claude-mem", "observer-sessions", "-1")
	writeLog(t, filepath.Join(claude, "observer", "observer.jsonl"), claudeUser("observer", "2026-11-13T08:00:00Z", observer, "x"))
	s.scan(t, home)
	s.settleBackground(t, "codex-app-server", "codex-tui", "background")
	if err := session.ProjectTelemetrySessions(context.Background(), s.sessions.DB, []session.TelemetrySession{
		{Client: "codex", SessionID: "background", Model: "m", FirstAt: "2026-11-13T08:00:00Z", LastAt: "2026-11-13T08:00:01Z"},
		{Client: "codex", SessionID: "telemetry", Model: "m", FirstAt: "2026-11-13T08:00:00Z", LastAt: "2026-11-13T08:00:01Z"},
	}); err != nil {
		t.Fatal(err)
	}
	s.reconcile(t, ReconcileOptions{Home: home})
	reader := s.reader()
	reader.Home = home
	snapshot, err := reader.Select(context.Background(), Selection{Scope: ScopeAll}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, total := map[string]int{}, 0
	for _, project := range snapshot.Projects {
		got[project.Label] += project.Sessions
		total += project.Sessions
	}
	want := map[string]int{"app": 3, session.LabelCodexChats: 2, session.LabelChatGPTWork: 1, session.LabelHome: 1,
		session.LabelTemporary: 1, session.LabelClaudeBackground: 1, session.LabelClaudeMem: 1, session.LabelCodexBackground: 1}
	if !maps.Equal(got, want) || total != snapshot.Counts.Sessions {
		t.Fatalf("projects %v of %d, want %v", got, snapshot.Counts.Sessions, want)
	}
}
