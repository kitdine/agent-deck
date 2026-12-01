package session

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/store"
)

// group resolves value among the rest of an index.
func group(home string, value Metadata, rest ...Metadata) (string, string) {
	if value.SessionID == "" {
		value.SessionID = "session-under-test"
	}
	values := []*Metadata{&value}
	for i := range rest {
		values = append(values, &rest[i])
	}
	ResolveProjects(home, values)
	return value.ProjectID, value.ProjectLabel
}

func at(client, project string) Metadata { return Metadata{Client: client, Project: project} }

func TestProjectGroupRules(t *testing.T) {
	const home = "/Users/fixture"
	repository := Metadata{Client: "codex", SessionID: "r", Project: home + "/src/agent-deck", projectRoot: home + "/src/agent-deck"}
	ordinary := Metadata{Client: "codex", SessionID: "o", Project: home + "/src/notes"}
	duplicate := Metadata{Client: "codex", SessionID: "d", Project: home + "/fork/agent-deck", projectRoot: home + "/fork/agent-deck"}
	linked := Metadata{Client: "claude", SessionID: "l", Project: home + "/elsewhere/wt", projectRoot: home + "/src/agent-deck"}
	main := home + "/src/agent-deck"
	background := Metadata{Client: "claude", Project: "/", facts: FactsComplete | FactLocalCommand | FactSDKEntry}
	for _, tc := range []struct {
		name      string
		value     Metadata
		rest      []Metadata
		id, label string
	}{
		{"chatgpt dated", at("codex", home+"/Documents/Codex/2026-11-05/shu"), nil, "chatgpt-work://", LabelChatGPTWork},
		{"chatgpt subdirectory", at("codex", home+"/Documents/Codex/2026-11-05/shu/a/b"), nil, "chatgpt-work://", LabelChatGPTWork},
		{"chatgpt reference", at("codex", home+"/Documents/Codex/2026-11-05/referenced-chatgpt-conversation-1"), nil, "chatgpt-work://", LabelChatGPTWork},
		{"chatgpt reference in documents", at("codex", home+"/Documents/x/Referenced-ChatGPT-Conversation-1"), nil, "chatgpt-work://", LabelChatGPTWork},
		{"below a chatgpt reference in documents", at("codex", home+"/Documents/x/referenced-chatgpt-conversation-1/src"), nil, home + "/Documents/x/referenced-chatgpt-conversation-1/src", "src"},
		{"chatgpt reference elsewhere", at("codex", "/w/Referenced-ChatGPT-Conversation-1"), nil, "/w/Referenced-ChatGPT-Conversation-1", "Referenced-ChatGPT-Conversation-1"},
		{"repository named like a chatgpt reference", at("codex", "/workspace/referenced-chatgpt-conversation-parser/src"), nil, "/workspace/referenced-chatgpt-conversation-parser/src", "src"},
		{"chatgpt directory of another home", at("codex", "/Users/other/Documents/Codex/2026-11-05/x"), nil, "/Users/other/Documents/Codex/2026-11-05/x", "x"},
		{"codex documents without a date", at("codex", home+"/Documents/Codex/plan"), nil, home + "/Documents/Codex/plan", "plan"},
		{"dated directory itself", at("codex", home+"/Documents/Codex/2026-11-05"), nil, home + "/Documents/Codex/2026-11-05", "2026-11-05"},
		{"repository worktree", at("codex", main+"/.worktrees/topic/internal"), nil, main, "agent-deck"},
		{"claude worktree", at("claude", main+"/.claude/worktrees/topic"), nil, main, "agent-deck"},
		{"worktree directory of a name only", at("codex", main+"/.worktrees-old/x"), nil, main + "/.worktrees-old/x", "x"},
		{"git pointer", linked, nil, main, "agent-deck"},
		{"below a git pointer", at("claude", home+"/elsewhere/wt/cmd"), []Metadata{linked}, main, "agent-deck"},
		{"t3 worktree of a known repository", at("codex", home+"/.t3/worktrees/agent-deck/t3-1/cmd"), []Metadata{repository}, main, "agent-deck"},
		{"t3 worktree known through another worktree", at("codex", home+"/.t3/worktrees/agent-deck/t3-1"), []Metadata{at("codex", main+"/.worktrees/x")}, main, "agent-deck"},
		{"t3 worktree of a known directory", at("codex", home+"/.t3/worktrees/notes/t3-1"), []Metadata{ordinary}, home + "/src/notes", "notes"},
		{"t3 worktree of an ambiguous name", at("codex", home+"/.t3/worktrees/agent-deck/t3-1"), []Metadata{repository, duplicate}, "repository://agent-deck", "agent-deck"},
		{"t3 worktree of an unknown name", at("codex", home+"/.t3/worktrees/other/t3-1"), []Metadata{repository}, "repository://other", "other"},
		{"codex worktree", at("codex", home+"/.codex/worktrees/a1b2/agent-deck/cmd"), []Metadata{repository}, main, "agent-deck"},
		{"codex worktree of an unknown name", at("codex", home+"/.codex/worktrees/a1b2/other"), nil, "repository://other", "other"},
		{"below a known repository", at("codex", main+"/internal/store"), []Metadata{repository}, main, "agent-deck"},
		{"below a directory that is not a repository", at("codex", home+"/src/notes/a"), []Metadata{ordinary}, home + "/src/notes/a", "a"},
		{"beside a known repository", at("codex", main+"-old"), []Metadata{repository}, main + "-old", "agent-deck-old"},
		{"home repository", at("codex", home+"/src/x"), []Metadata{{Client: "codex", SessionID: "h", Project: home, projectRoot: home}}, home + "/src/x", "x"},
		{"observer", at("claude", home+"/.claude-mem/observer-sessions/a"), nil, "claude-mem://", LabelClaudeMem},
		{"observer logs", at("claude", home+"/.claude-mem/logs/a"), nil, "claude-mem://", LabelClaudeMem},
		{"observer log directory", Metadata{Client: "claude", Project: home + "/.claude/projects/-Users-fixture--claude-mem-observer-sessions", SourcePath: home + "/.claude/projects/-Users-fixture--claude-mem-observer-sessions/a.jsonl"}, nil, "claude-mem://", LabelClaudeMem},
		{"observer of another home", at("claude", "/Users/other/.claude-mem/observer-sessions"), nil, "/Users/other/.claude-mem/observer-sessions", "observer-sessions"},
		{"telemetry only", Metadata{Client: "codex", SourcePath: "otel:codex/a"}, nil, "chats://codex", LabelCodexChats},
		{"telemetry only in the background", Metadata{Client: "codex", SourcePath: "otel:codex/a", facts: FactBackground}, nil, "background://codex", LabelCodexBackground},
		{"claude background and then by hand", Metadata{Client: "claude", Project: "/", facts: background.facts | FactOtherEntry}, nil, "home://", LabelHome},
		{"claude background", background, nil, "background://claude", LabelClaudeBackground},
		{"claude at the root by hand", Metadata{Client: "claude", Project: "/", facts: FactsComplete | FactLocalCommand}, nil, "home://", LabelHome},
		{"claude sdk work at the root", Metadata{Client: "claude", Project: "/", facts: FactsComplete | FactLocalCommand | FactSDKEntry | FactModelCall}, nil, "home://", LabelHome},
		{"temporary", at("codex", "/tmp/x/y"), nil, "temporary://", LabelTemporary},
		{"private temporary", at("codex", "/private/tmp/x"), nil, "temporary://", LabelTemporary},
		{"temporary user directory", at("codex", "/private/var/folders/ab/T/x"), nil, "temporary://", LabelTemporary},
		{"temporary repository", Metadata{Client: "codex", Project: "/tmp/x", projectRoot: "/tmp/x"}, nil, "temporary://", LabelTemporary},
		{"temporary worktree", Metadata{Client: "codex", Project: "/private/tmp/wt", projectRoot: main}, nil, main, "agent-deck"},
		{"not temporary", at("codex", "/tmpfiles/x"), nil, "/tmpfiles/x", "x"},
		{"root", at("codex", "/"), nil, "home://", LabelHome},
		{"home", at("codex", home+"/"), nil, "home://", LabelHome},
		{"ordinary", at("codex", " /w//alpha/ "), nil, "/w/alpha", "alpha"},
		{"backslashes", at("codex", `C:\w\beta`), nil, "C:/w/beta", "beta"},
		{"parent", Metadata{Client: "codex", parentID: "r"}, []Metadata{repository}, main, "agent-deck"},
		{"grandparent", Metadata{Client: "codex", parentID: "p"}, []Metadata{{Client: "codex", SessionID: "p", parentID: "r"}, repository}, main, "agent-deck"},
		{"parent of another client", Metadata{Client: "claude", parentID: "r"}, []Metadata{repository}, "chats://claude", LabelClaudeChats},
		{"parent loop", Metadata{Client: "codex", SessionID: "s", parentID: "p"}, []Metadata{{Client: "codex", SessionID: "p", parentID: "s"}}, "chats://codex", LabelCodexChats},
		{"codex source directory", Metadata{Client: "codex", Project: home + "/.codex/sessions/2026/11/05", SourcePath: home + "/.codex/sessions/2026/11/05/rollout.jsonl"}, nil, "chats://codex", LabelCodexChats},
		{"codex source directory before archiving", Metadata{Client: "codex", Project: home + "/.codex/sessions/2026/11/05", SourcePath: home + "/.codex/archived_sessions/rollout.jsonl"}, nil, "chats://codex", LabelCodexChats},
		{"claude log directory", Metadata{Client: "claude", Project: home + "/.claude/projects/-w-a", SourcePath: home + "/.claude/projects/-w-a/s.jsonl"}, nil, "chats://claude", LabelClaudeChats},
		{"nothing", Metadata{Client: "codex"}, nil, "chats://codex", LabelCodexChats},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, label := group(home, tc.value, tc.rest...)
			if id != tc.id || label != tc.label {
				t.Fatalf("got %q/%q, want %q/%q", id, label, tc.id, tc.label)
			}
			if strings.Contains(label, "/") || label == "" {
				t.Fatalf("label %q", label)
			}
		})
	}
	// A home below a temporary directory is still a home.
	if id, label := group("/private/tmp/home", at("codex", "/private/tmp/home/src/a")); id != "/private/tmp/home/src/a" || label != "a" {
		t.Fatalf("%q/%q", id, label)
	}
}

func writeProjectSource(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func openProjectIndex(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.OpenSessions(context.Background(), filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func labels(t *testing.T, db *store.Store, home string) map[string]string {
	t.Helper()
	values, err := List(context.Background(), db.DB)
	if err != nil {
		t.Fatal(err)
	}
	whole := []*Metadata{}
	for i := range values {
		whole = append(whole, &values[i])
	}
	ResolveProjects(home, whole)
	out := map[string]string{}
	for _, value := range values {
		if value.ProjectID == "" || value.ProjectLabel == "" {
			t.Fatalf("no project: %+v", value)
		}
		out[value.SessionID] = value.ProjectLabel
	}
	return out
}

// No Codex session takes its source directory for a project: it takes the
// directory its own records, its source or its parent name.
func TestCodexSessionsTakeTheirRealWorkingDirectory(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	day := filepath.Join(home, ".codex", "sessions", "2026", "11", "05")
	writeProjectSource(t, filepath.Join(day, "rollout-a.jsonl"),
		`{"type":"session_meta","timestamp":"2026-11-05T01:00:00Z","payload":{"id":"main","cwd":"`+home+`/src/app"}}`,
		`{"type":"event_msg","timestamp":"2026-11-05T01:00:01Z","payload":{"type":"review","session_id":"review"}}`)
	writeProjectSource(t, filepath.Join(day, "rollout-b.jsonl"),
		`{"type":"session_meta","timestamp":"2026-11-05T01:00:00Z","payload":{"id":"turn"}}`,
		`{"type":"turn_context","timestamp":"2026-11-05T01:00:01Z","payload":{"cwd":"`+home+`/src/turn"}}`)
	writeProjectSource(t, filepath.Join(day, "rollout-c.jsonl"),
		`{"type":"session_meta","timestamp":"2026-11-05T01:00:00Z","payload":{"id":"environment"}}`,
		`{"type":"response_item","timestamp":"2026-11-05T01:00:01Z","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>\n<cwd>`+home+`/src/env</cwd>\n</environment_context>"}]}}`)
	writeProjectSource(t, filepath.Join(day, "rollout-d.jsonl"),
		`{"type":"session_meta","timestamp":"2026-11-05T01:00:00Z","payload":{"id":"child","source":{"subagent":{"thread_spawn":{"parent_thread_id":"main"}}}}}`)
	writeProjectSource(t, filepath.Join(day, "rollout-e.jsonl"),
		`{"type":"session_meta","timestamp":"2026-11-05T01:00:00Z","payload":{"id":"bare"}}`)
	db := openProjectIndex(t)
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"main": "app", "review": "app", "turn": "turn", "environment": "env", "child": "app", "bare": LabelCodexChats}
	check := func(step string) {
		t.Helper()
		got := labels(t, db, home)
		for id, label := range want {
			if got[id] != label {
				t.Errorf("%s: %s = %q, want %q", step, id, got[id], label)
			}
		}
	}
	check("new")
	var dated int
	if err := db.DB.QueryRowContext(ctx, `SELECT count(*) FROM session_metadata WHERE project=?`, day).Scan(&dated); err != nil || dated != 0 {
		t.Fatalf("rows with a date directory = %d %v", dated, err)
	}

	// Rows an earlier version wrote are completed without a full rescan.
	if _, err := db.DB.ExecContext(ctx, `UPDATE session_metadata SET project=?,record_facts=0,parent_id=''`, day); err != nil {
		t.Fatal(err)
	}
	if got := labels(t, db, home)["main"]; got != LabelCodexChats {
		t.Fatalf("unrepaired row = %q", got)
	}
	var cursor int64
	if err := db.DB.QueryRowContext(ctx, `SELECT sum(cursor) FROM session_sources`).Scan(&cursor); err != nil {
		t.Fatal(err)
	}
	repairs, err := PlanFactRepairs(ctx, db.DB)
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplyFactRepairs(ctx, db.DB, &repairs); err != nil {
		t.Fatal(err)
	}
	check("repaired")
	var after int64
	if err := db.DB.QueryRowContext(ctx, `SELECT sum(cursor) FROM session_sources`).Scan(&after); err != nil || after != cursor {
		t.Fatalf("cursors moved: %d %d %v", cursor, after, err)
	}
}

// A copy that names the directory completes the visible one that does not.
func TestOtherCopiesNameTheWorkingDirectory(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	writeProjectSource(t, filepath.Join(home, ".codex", "sessions", "2026", "11", "05", "rollout-z.jsonl"),
		`{"type":"session_meta","timestamp":"2026-11-05T01:00:00Z","payload":{"id":"s"}}`)
	writeProjectSource(t, filepath.Join(home, ".codex", "archived_sessions", "rollout-a.jsonl"),
		`{"type":"session_meta","timestamp":"2026-11-05T01:00:00Z","payload":{"id":"s","cwd":"`+home+`/src/app"}}`)
	db := openProjectIndex(t)
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if got := labels(t, db, home)["s"]; got != "app" {
		t.Fatalf("label = %q", got)
	}
	if value, err := ShowMetadata(ctx, db.DB, "codex", "s"); err != nil || value.Project != home+"/src/app" {
		t.Fatalf("%+v %v", value, err)
	}
}

func TestCompleteIndexRecordsRepositories(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	repository, worktree, submodule := filepath.Join(home, "src", "app"), filepath.Join(home, "elsewhere", "wt"), filepath.Join(home, "src", "app", "lib")
	for _, directory := range []string{filepath.Join(repository, ".git", "worktrees", "wt"), worktree, submodule, filepath.Join(home, "Documents", "repo", ".git")} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range map[string]string{
		filepath.Join(worktree, ".git"):  "gitdir: " + filepath.Join(repository, ".git", "worktrees", "wt") + "\n",
		filepath.Join(submodule, ".git"): "gitdir: ../.git/modules/lib\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	projects := map[string]string{"main": repository, "linked": worktree, "deep": filepath.Join(worktree, "cmd"), "below": filepath.Join(repository, "cmd"), "module": submodule, "guarded": filepath.Join(home, "Documents", "repo"), "gone": filepath.Join(home, "gone")}
	for id, project := range projects {
		writeProjectSource(t, filepath.Join(home, ".codex", "sessions", "2026", "11", "05", "rollout-"+id+".jsonl"),
			`{"type":"session_meta","timestamp":"2026-11-05T01:00:00Z","payload":{"id":"`+id+`","cwd":"`+project+`"}}`)
	}
	db := openProjectIndex(t)
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if err := CompleteIndex(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"main": "app", "linked": "app", "deep": "app", "below": "app", "module": "lib", "guarded": "repo", "gone": "gone"}
	if got := labels(t, db, home); len(got) != len(want) {
		t.Fatal(got)
	} else {
		for id, label := range want {
			if got[id] != label {
				t.Errorf("%s = %q, want %q", id, got[id], label)
			}
		}
	}
	var guarded string
	if err := db.DB.QueryRowContext(ctx, `SELECT project_root FROM session_metadata WHERE session_id='guarded'`).Scan(&guarded); err != nil || guarded != "" {
		t.Fatalf("a guarded folder was read: %q %v", guarded, err)
	}
	revision := func() (value int64) {
		if err := db.DB.QueryRowContext(ctx, `SELECT revision FROM serving_generation`).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	before := revision()
	if err := CompleteIndex(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if revision() != before {
		t.Fatal("an unchanged pass wrote")
	}
	// Once the worktree is gone its earlier record still names the repository.
	if err := os.RemoveAll(worktree); err != nil {
		t.Fatal(err)
	}
	if err := CompleteIndex(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if got := labels(t, db, home)["linked"]; got != "app" {
		t.Fatalf("label = %q", got)
	}
}

func titles(t *testing.T, db *store.Store) map[string]string {
	t.Helper()
	values, err := List(context.Background(), db.DB)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, value := range values {
		out[value.SessionID] = value.Title
	}
	return out
}

func TestSessionTitles(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	index := filepath.Join(home, ".codex", "session_index.jsonl")
	writeProjectSource(t, index,
		`{"id":"c1","thread_name":"old"}`, `{"id":"c1",`, `not json`,
		`{"id":"c1","thread_name":"`+strings.Repeat("长", 100)+`"}`, `{"id":"c2","thread_name":"a\u0007b\n  c\u202e"}`)
	for _, id := range []string{"c1", "c2", "c3"} {
		writeProjectSource(t, filepath.Join(home, ".codex", "sessions", "2026", "11", "05", "rollout-"+id+".jsonl"),
			`{"type":"session_meta","timestamp":"2026-11-05T01:00:00Z","payload":{"id":"`+id+`","cwd":"/w/a"}}`)
	}
	claude := filepath.Join(home, ".claude", "projects", "-w-a", "k1.jsonl")
	prompt := `{"type":"user","sessionId":"k1","cwd":"/w/a","timestamp":"2026-11-05T01:00:00Z","message":{"content":"hi"}}`
	writeProjectSource(t, claude, prompt, `{"type":"ai-title","aiTitle":"generated","sessionId":"k1"}`)
	db := openProjectIndex(t)
	scan := func() {
		t.Helper()
		if _, err := Scan(ctx, db.DB, home); err != nil {
			t.Fatal(err)
		}
		if err := CompleteIndex(ctx, db.DB, home); err != nil {
			t.Fatal(err)
		}
	}
	check := func(step string, want map[string]string) {
		t.Helper()
		got := titles(t, db)
		for id, title := range want {
			if got[id] != title {
				t.Errorf("%s: %s = %q, want %q", step, id, got[id], title)
			}
		}
	}
	scan()
	check("scan", map[string]string{"c1": strings.Repeat("长", 80), "c2": "ab c", "c3": "", "k1": "generated"})

	// The user's own title stays above generated ones, in an append too.
	writeProjectSource(t, claude, prompt, `{"type":"ai-title","aiTitle":"generated","sessionId":"k1"}`,
		`{"type":"custom-title","customTitle":"mine","sessionId":"k1"}`, `{"type":"ai-title","aiTitle":"later","sessionId":"k1"}`)
	writeProjectSource(t, index, `{"id":"c1","thread_name":"renamed"}`)
	scan()
	check("update", map[string]string{"c1": "renamed", "c2": "", "k1": "mine"})

	// A row from an earlier version gets the titles near its source's ends.
	padding := strings.Repeat(prompt+"\n", 2000)
	writeProjectSource(t, claude, padding+`{"type":"custom-title","customTitle":"tail","sessionId":"k1"}`)
	scan()
	if _, err := db.DB.ExecContext(ctx, `UPDATE session_metadata SET custom_title='',ai_title='',record_facts=0,model='m' WHERE client='claude'`); err != nil {
		t.Fatal(err)
	}
	repairs, err := PlanFactRepairs(ctx, db.DB)
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplyFactRepairs(ctx, db.DB, &repairs); err != nil {
		t.Fatal(err)
	}
	check("repair", map[string]string{"k1": "tail"})

	if err := os.Remove(index); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(index, 0o700); err != nil {
		t.Fatal(err)
	}
	scan()
	check("unreadable", map[string]string{"c1": "", "k1": "tail"})
}

func TestLargeTitleIndexKeepsTheNewestEntries(t *testing.T) {
	home := t.TempDir()
	writeProjectSource(t, filepath.Join(home, ".codex", "session_index.jsonl"),
		`{"id":"first","thread_name":"first"}`, strings.Repeat("x", titleIndexBytes), `{"id":"last","thread_name":"last"}`)
	got := codexTitles(home)
	if len(got) != 1 || got["last"] != "last" {
		t.Fatalf("%v", got)
	}
}

func TestDropLocalFactsLeavesNoBytes(t *testing.T) {
	ctx, state := context.Background(), filepath.Join(t.TempDir(), "state")
	db, err := store.OpenSessions(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 200 {
		id := "s"
		if i > 0 {
			id = fmt.Sprintf("s%d", i)
		}
		if err := ReplaceDocuments(ctx, db.DB, "claude", id, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.DB.ExecContext(ctx, `UPDATE session_metadata SET custom_title='secret title one '||hex(randomblob(60)),ai_title='secret title two',project_root='/secret title/root'`); err != nil {
		t.Fatal(err)
	}
	if err := DropLocalFacts(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	if got := titles(t, db)["s"]; got != "" {
		t.Fatalf("title = %q", got)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(state, "sessions.sqlite3"))
	if err != nil || strings.Contains(string(content), "secret title") {
		t.Fatalf("title bytes remain: %v", err)
	}
}

// A database opened read-only before its upgrade has none of the new columns.
func TestListReadsAnIndexWithoutTheNewColumns(t *testing.T) {
	ctx := context.Background()
	db := openProjectIndex(t)
	if err := ReplaceDocuments(ctx, db.DB, "claude", "s", nil); err != nil {
		t.Fatal(err)
	}
	for _, column := range []string{"record_facts", "project_root", "parent_id", "custom_title", "ai_title"} {
		if _, err := db.DB.ExecContext(ctx, `ALTER TABLE session_metadata DROP COLUMN `+column); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := List(ctx, db.DB); err != nil || len(got) != 1 || got[0].SessionID != "s" {
		t.Fatalf("%+v %v", got, err)
	}
}
