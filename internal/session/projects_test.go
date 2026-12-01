package session

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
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
	ResolveProjects(home, "", values)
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
	ResolveProjects(home, "", whole)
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

func TestCompleteIndexFindsNearestRepositoryFromOnlyChildSessions(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	repo := filepath.Join(home, "src", "app")
	nested := filepath.Join(repo, "vendor", "nested")
	module := filepath.Join(repo, "submodule")
	worktree := filepath.Join(home, "checkout")
	guarded := filepath.Join(home, "Downloads", "guarded")
	broken := filepath.Join(repo, "broken")
	malformed := filepath.Join(broken, "malformed")
	link := filepath.Join(repo, "alias")
	cases := []struct{ id, project, root, label string }{
		{"cmd", filepath.Join(repo, "cmd"), repo, "app"},
		{"internal", filepath.Join(repo, "internal"), repo, "app"},
		{"nested", filepath.Join(nested, "deep"), nested, "nested"},
		{"module", filepath.Join(module, "src"), module, "submodule"},
		{"worktree", filepath.Join(worktree, "cmd"), repo, "app"},
		{"malformed", filepath.Join(malformed, "child"), repo, "app"},
		{"dangling", filepath.Join(broken, "child"), repo, "app"},
		{"guarded", filepath.Join(guarded, "deep"), "", "deep"},
		{"symlink", filepath.Join(link, "deep"), "", "deep"},
		{"home", filepath.Join(home, "personal"), "", "personal"},
		{"gone", filepath.Join(repo, "gone"), "", "gone"},
	}
	for _, dir := range []string{
		filepath.Join(home, ".git"), filepath.Join(repo, ".git", "worktrees", "checkout"),
		filepath.Join(nested, ".git"), filepath.Join(guarded, ".git"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range cases {
		if tc.id == "symlink" || tc.id == "gone" {
			continue
		}
		if err := os.MkdirAll(tc.project, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(guarded, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "missing-git-dir"), filepath.Join(broken, ".git")); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		filepath.Join(malformed, ".git"): "gitdir: \n",
		filepath.Join(worktree, ".git"):  "gitdir: " + filepath.Join(repo, ".git", "worktrees", "checkout") + "\n",
		filepath.Join(module, ".git"):    "gitdir: ../.git/modules/submodule\n",
	} {
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range cases {
		writeProjectSource(t, filepath.Join(home, ".codex", "sessions", "rollout-"+tc.id+".jsonl"),
			fmt.Sprintf(`{"type":"session_meta","timestamp":"2026-11-05T01:00:00Z","payload":{"id":%q,"cwd":%q}}`, tc.id, tc.project))
	}
	db := openProjectIndex(t)
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	var rootsBefore int
	if err := db.DB.QueryRow("SELECT count(*) FROM session_metadata WHERE project_root<>''").Scan(&rootsBefore); err != nil || rootsBefore != 0 {
		t.Fatalf("indexed legacy shape has %d resolved roots: %v", rootsBefore, err)
	}
	if err := CompleteIndex(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	gotLabels := labels(t, db, home)
	for _, tc := range cases {
		var root string
		err := db.DB.QueryRow("SELECT project_root FROM session_metadata WHERE session_id=?", tc.id).Scan(&root)
		if err != nil || root != tc.root || gotLabels[tc.id] != tc.label {
			t.Errorf("%s: root %q label %q want %q/%q (%v)", tc.id, root, gotLabels[tc.id], tc.root, tc.label, err)
		}
	}
}

func TestProjectRootProbesMemoizeAncestorsAndRespectBudget(t *testing.T) {
	home := t.TempDir()
	repo := filepath.Join(home, "repo")
	common := filepath.Join(repo, "shared", "parents")
	projects := []string{filepath.Join(common, "cmd"), filepath.Join(common, "internal")}
	for _, dir := range append([]string{filepath.Join(repo, ".git")}, projects...) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// macOS exposes the same temporary directory with and without /private.
	if runtime.GOOS == "darwin" && strings.HasPrefix(systemPath(projects[0]), "/private/tmp/") {
		original := projects[0]
		alias := strings.TrimPrefix(systemPath(original), "/private")
		if alias == original {
			alias = systemPath(original)
		}
		projects = append(projects, alias)
	}
	counts := map[string]int{}
	markers := map[string]int{}
	goOn := true
	stat := func(path string) (os.FileInfo, error) {
		counts[path]++
		return os.Lstat(path)
	}
	marker := func(project, local string) (string, error) {
		markers[local]++
		if !goOn {
			t.Fatalf("read at %s after the probing deadline", local)
		}
		return repositoryRoot(project, local)
	}
	got := probeProjectRoots(home, projects, nil, func() bool { return goOn }, stat, marker)
	if len(got) != len(projects) {
		t.Fatalf("roots=%v want all %v", got, projects)
	}
	for project, root := range got {
		if systemPath(root.path) != systemPath(repo) {
			t.Errorf("resolved %s to %s", project, root.path)
		}
	}
	if markers[systemPath(common)] != 1 || markers[systemPath(repo)] != 1 || counts[systemPath(common)] != 1 {
		t.Fatalf("shared ancestor not probed exactly once: stats=%v markers=%v", counts, markers)
	}
	for _, calls := range []map[string]int{counts, markers} {
		for path, n := range calls {
			if n != 1 {
				t.Errorf("%s probed %d times", path, n)
			}
		}
	}
	budget := func() bool { return goOn }
	markerAttempts := 0
	spendBudget := func(_, _ string) (string, error) {
		markerAttempts++
		goOn = false
		return "", nil
	}
	if got := probeProjectRoots(home, projects, nil, budget, os.Lstat, spendBudget); len(got) != 0 || markerAttempts != 1 {
		t.Fatalf("walk crossed the shared budget: %v, %d marker attempts", got, markerAttempts)
	}
}

func TestProjectRootProbesStopAtForeignAndTemporaryBoundaries(t *testing.T) {
	local := t.TempDir()
	info, err := os.Lstat(local)
	if err != nil {
		t.Fatal(err)
	}
	// Fake directory facts keep the boundary test independent of the host
	// mount table and avoid creating files outside the disposable fixture.
	const home = "/fixture/user"
	const scratch = "/workspace/repo/scratch"
	t.Setenv("TMPDIR", scratch)
	for _, tc := range []struct{ project, mount string }{
		{scratch + "/sub", ""},
		{"/workspace/repo/mount/sub", "/workspace/repo/mount"},
		{"/fixture/user/Documents/repository/sub", ""},
	} {
		t.Run(tc.project, func(t *testing.T) {
			stat := func(path string) (os.FileInfo, error) {
				if tc.mount != "" || strings.Contains(tc.project, "/Documents/") {
					t.Fatalf("guarded path triggered stat at %s", path)
				}
				return info, nil
			}
			marker := func(project, _ string) (string, error) {
				if !underFold(project, scratch) {
					t.Fatalf("walk crossed the temporary root: %s", project)
				}
				return "", nil
			}
			var mounts []string
			if tc.mount != "" {
				mounts = append(mounts, tc.mount)
			}
			probeProjectRoots(home, []string{tc.project}, mounts, func() bool { return true }, stat, marker)
		})
	}
}

func TestRepositoryWalkStopsAtThePhysicalHomeOfAnAlias(t *testing.T) {
	root := t.TempDir()
	physicalHome := filepath.Join(root, "actual-home")
	alias := filepath.Join(root, "home-alias")
	subdir := filepath.Join(physicalHome, "personal", "sub")
	for _, dir := range []string{subdir, filepath.Join(physicalHome, ".git")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(physicalHome, alias); err != nil {
		t.Fatal(err)
	}
	probe := func(project, local string) (string, error) {
		if systemPath(project) == systemPath(physicalHome) {
			t.Fatalf("probed the physical home directory: %s", local)
		}
		return repositoryRoot(project, local)
	}
	if got := probeProjectRoots(alias, []string{subdir}, nil, func() bool { return true }, os.Lstat, probe); len(got) != 0 {
		t.Fatalf("personal session inherited the home repository: %v", got)
	}
}

// indexProjectSessions adds synthetic Codex sessions through the normal scan
// and existing-index completion paths.
func indexProjectSessions(t *testing.T, db *store.Store, home string, entries map[string]string) {
	t.Helper()
	for id, dir := range entries {
		writeProjectSource(t, filepath.Join(home, ".codex", "sessions", "rollout-"+id+".jsonl"),
			fmt.Sprintf(`{"type":"session_meta","timestamp":"2026-11-05T01:00:00Z","payload":{"id":%q,"cwd":%q}}`, id, dir))
	}
	ctx := context.Background()
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if err := CompleteIndex(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
}

func makeProjectDirectories(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func indexedProjectRoot(t *testing.T, db *store.Store, id string) (root string, facts RecordFacts) {
	t.Helper()
	if err := db.DB.QueryRow("SELECT project_root,record_facts FROM session_metadata WHERE session_id=?", id).Scan(&root, &facts); err != nil {
		t.Fatal(err)
	}
	return
}

func TestIndexedNestedRootsStayDistinctFromOuterRepositorySessions(t *testing.T) {
	home, db := t.TempDir(), openProjectIndex(t)
	repo := filepath.Join(home, "app")
	nested := filepath.Join(repo, "vendor", "nested")
	submodule := filepath.Join(repo, "sub")
	makeProjectDirectories(t, filepath.Join(repo, ".git"), filepath.Join(nested, ".git"),
		filepath.Join(nested, "deep"), filepath.Join(submodule, "src"))
	if err := os.WriteFile(filepath.Join(submodule, ".git"), []byte("gitdir: ../.git/modules/sub\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	indexProjectSessions(t, db, home, map[string]string{
		"outer": repo, "nested": filepath.Join(nested, "deep"), "submodule": filepath.Join(submodule, "src"),
	})
	assertChildren := func() {
		t.Helper()
		want := map[string]string{"outer": "app", "nested": "nested", "submodule": "sub"}
		got := labels(t, db, home)
		for id, label := range want {
			if got[id] != label {
				root, _ := indexedProjectRoot(t, db, id)
				t.Errorf("%s label=%q want %q (persisted root %s)", id, got[id], label, root)
			}
		}
	}
	assertChildren()
	indexProjectSessions(t, db, home, map[string]string{"extra": nested})
	assertChildren()
}

func TestAncestorSessionKeepsTwoDiscoveredChildRepositoriesSeparate(t *testing.T) {
	home, db := t.TempDir(), openProjectIndex(t)
	outer := filepath.Join(home, "src")
	a, b := filepath.Join(outer, "a"), filepath.Join(outer, "b")
	makeProjectDirectories(t, filepath.Join(outer, ".git"), filepath.Join(a, ".git"), filepath.Join(b, ".git"),
		filepath.Join(a, "cmd"), filepath.Join(b, "cmd"), filepath.Join(outer, "notes"))
	indexProjectSessions(t, db, home, map[string]string{
		"outer": outer, "a": filepath.Join(a, "cmd"), "b": filepath.Join(b, "cmd"), "notes": filepath.Join(outer, "notes"),
	})
	if got := labels(t, db, home); got["outer"] != "src" || got["notes"] != "src" || got["a"] != "a" || got["b"] != "b" {
		t.Fatalf("discovered roots collapsed into the outer repository: %v", got)
	}
}

func TestProjectGroupingPrefersCloserPersistedRootAcrossRows(t *testing.T) {
	home := t.TempDir()
	outer := filepath.Join(home, "src")
	inner := filepath.Join(outer, "new")
	cwd := filepath.Join(inner, "cmd")
	for _, test := range []struct{ closer, want string }{{inner, "new"}, {cwd, "cmd"}} {
		values := []Metadata{
			{Client: "codex", SessionID: "newer", Project: cwd, projectRoot: test.closer},
			{Client: "codex", SessionID: "older", Project: cwd, projectRoot: outer},
		}
		for range 2 {
			ResolveProjects(home, "", []*Metadata{&values[0], &values[1]})
			if values[0].ProjectLabel != test.want || values[1].ProjectLabel != test.want {
				t.Fatalf("picked farther stored root for %s: %+v", cwd, values)
			}
			values[0], values[1] = values[1], values[0]
		}
	}
}

func TestCompleteIndexRefreshesInheritedRootsAfterRepositoryAppears(t *testing.T) {
	ctx, home, db := context.Background(), t.TempDir(), openProjectIndex(t)
	outer := filepath.Join(home, "src")
	project := filepath.Join(outer, "new")
	child := filepath.Join(project, "cmd")
	makeProjectDirectories(t, filepath.Join(outer, ".git"), child)
	indexProjectSessions(t, db, home, map[string]string{"old": project, "child": child})
	for _, id := range []string{"old", "child"} {
		if root, _ := indexedProjectRoot(t, db, id); root != outer {
			t.Fatalf("%s did not start with an inherited root: %s", id, root)
		}
	}

	makeProjectDirectories(t, filepath.Join(project, ".git"))
	// The next pass must refresh the inherited copy and fill the new
	// empty row at the same directory.
	indexProjectSessions(t, db, home, map[string]string{"new": project})
	for _, id := range []string{"old", "new", "child"} {
		if root, _ := indexedProjectRoot(t, db, id); root != project {
			t.Fatalf("%s still points to %s after nested repository appeared", id, root)
		}
	}
	if got := labels(t, db, home); got["old"] != "new" || got["new"] != "new" || got["child"] != "new" {
		t.Fatalf("mixed-age rows disagree after the repository appeared: %v", got)
	}
	var before int64
	if err := db.DB.QueryRow("SELECT revision FROM serving_generation").Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err := CompleteIndex(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	var after int64
	if err := db.DB.QueryRow("SELECT revision FROM serving_generation").Scan(&after); err != nil || after != before {
		t.Fatalf("unchanged recheck advanced serving generation: %d -> %d (%v)", before, after, err)
	}

	for _, marker := range []string{filepath.Join(project, ".git"), filepath.Join(outer, ".git")} {
		if err := os.Remove(marker); err != nil {
			t.Fatal(err)
		}
		if err := CompleteIndex(ctx, db.DB, home); err != nil {
			t.Fatal(err)
		}
		if root, _ := indexedProjectRoot(t, db, "child"); root != project {
			t.Fatalf("removing %s changed the established closer root to %q", marker, root)
		}
	}
}

func TestCompleteIndexDoesNotOverwriteFixedRowsDuringAnInheritedRefresh(t *testing.T) {
	ctx, home, db := context.Background(), t.TempDir(), openProjectIndex(t)
	outer := filepath.Join(home, "outer")
	worktree := filepath.Join(outer, "checkout")
	subdir := filepath.Join(worktree, "cmd")
	direct := filepath.Join(outer, "direct")
	makeProjectDirectories(t, filepath.Join(outer, ".git", "worktrees", "checkout"), subdir, filepath.Join(direct, ".git"))
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte("gitdir: "+filepath.Join(outer, ".git", "worktrees", "checkout")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	indexProjectSessions(t, db, home, map[string]string{"pointer": subdir, "direct": direct})
	got, facts := indexedProjectRoot(t, db, "pointer")
	if got != outer || facts&FactProjectWorktree == 0 {
		t.Fatalf("explicit pointer to an ancestor lost its provenance: %q %b", got, facts)
	}
	if got, _ := indexedProjectRoot(t, db, "direct"); got != direct {
		t.Fatalf("missing direct root: %q", got)
	}

	// Remove both markers, then give the previously established child
	// its own repository. The fixed rows do not enter the refresh plan.
	if err := os.Remove(filepath.Join(worktree, ".git")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(direct, ".git")); err != nil {
		t.Fatal(err)
	}
	makeProjectDirectories(t, filepath.Join(subdir, ".git"))
	if updates, err := planProjectRoots(ctx, db.DB, home); err != nil || len(updates) != 0 {
		t.Fatalf("fixed roots reentered the planner: %+v %v", updates, err)
	}

	// Same directory, same stored path, different provenance. Only the
	// inherited row may change if other evidence demands a fresh probe.
	indexProjectSessions(t, db, home, map[string]string{"refreshable": subdir, "direct-neighbor": direct})
	if got, _ := indexedProjectRoot(t, db, "direct"); got != direct {
		t.Fatalf("filling an empty root overwrote the proven direct row: %q", got)
	}
	if got, _ := indexedProjectRoot(t, db, "direct-neighbor"); got != outer {
		t.Fatalf("new row should inherit the currently discoverable ancestor: %q", got)
	}
	if _, err := db.DB.Exec(`UPDATE session_metadata SET project_root=? WHERE session_id='refreshable'`, outer); err != nil {
		t.Fatal(err)
	}
	if err := CompleteIndex(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if now, _ := indexedProjectRoot(t, db, "pointer"); now != outer {
		t.Fatalf("refresh of a neighboring row rewrote an explicit pointer: %q", now)
	}
	if now, _ := indexedProjectRoot(t, db, "refreshable"); now != subdir {
		t.Fatalf("inherited root did not refresh to a closer root: %q", now)
	}
	if err := DropLocalFacts(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	if now, facts := indexedProjectRoot(t, db, "pointer"); now != "" || facts&FactProjectWorktree != 0 {
		t.Fatalf("portable copy retained worktree root or provenance: %q %b", now, facts)
	}
}

func TestProjectRootProbeStopsOnTransientMarkerErrors(t *testing.T) {
	home := t.TempDir()
	repo := filepath.Join(home, "src")
	shared := filepath.Join(repo, "sub")
	a, b := filepath.Join(shared, "a"), filepath.Join(shared, "b")
	makeProjectDirectories(t, filepath.Join(repo, ".git"), a, b)
	for _, injected := range []error{syscall.EACCES, syscall.EMFILE, syscall.EIO} {
		t.Run(injected.Error(), func(t *testing.T) {
			probes := map[string]int{}
			probe := func(project, local string) (string, error) {
				probes[local]++
				if local == systemPath(shared) {
					return "", &os.PathError{Op: "open", Path: filepath.Join(local, ".git"), Err: injected}
				}
				return repositoryRoot(project, local)
			}
			if got := probeProjectRoots(home, []string{a, b}, nil, func() bool { return true }, os.Lstat, probe); len(got) != 0 {
				t.Fatalf("transient error inherited a farther repository: %v", got)
			}
			if probes[systemPath(shared)] != 1 || probes[systemPath(repo)] != 0 {
				t.Fatalf("probe should stop at and memoize the failed marker: %v", probes)
			}
		})
	}
	// The real marker reader must return a permission error, while a
	// dangling link remains an invalid marker that the walk can skip.
	if os.Geteuid() == 0 {
		return // permission checks above are independent of the test actor
	}
	marker := filepath.Join(shared, ".git")
	if err := os.WriteFile(marker, []byte("gitdir: /fixture/.git/worktrees/locked\n"), 0); err != nil {
		t.Fatal(err)
	}
	if got := probeProjectRoots(home, []string{a}, nil, func() bool { return true }, os.Lstat, repositoryRoot); len(got) != 0 {
		t.Fatalf("unreadable real marker was treated as absent: %v", got)
	}
}

func TestProjectRootWalkStopsAtEveryKnownWorktreeLayout(t *testing.T) {
	for _, tc := range []struct{ ancestor, container, entry, want string }{
		{".codex", ".codex/worktrees", "ab/named/cmd", "named"},
		{".t3", ".t3/worktrees", "named/ab/cmd", "named"},
		{"actual", "actual/.worktrees", "ab/cmd", "actual"},
		{"actual", "actual/.claude/worktrees", "ab/cmd", "actual"},
		{"actual/.worktrees/first", "actual/.worktrees/first/.claude/worktrees", "inner/cmd", "actual"},
	} {
		t.Run(tc.container, func(t *testing.T) {
			home, db := t.TempDir(), openProjectIndex(t)
			ancestor := filepath.Join(home, tc.ancestor)
			container := filepath.Join(home, tc.container)
			project := filepath.Join(container, tc.entry)
			makeProjectDirectories(t, filepath.Join(ancestor, ".git"), project)
			indexProjectSessions(t, db, home, map[string]string{"ancestor": ancestor, "worktree": project})
			if root, _ := indexedProjectRoot(t, db, "worktree"); root != "" {
				t.Fatalf("walk escaped the worktree container: %q", root)
			}
			if got := labels(t, db, home)["worktree"]; got != tc.want {
				t.Fatalf("grouping crossed the worktree container: %q want %q", got, tc.want)
			}
			// An index from before the boundary fix may already contain
			// the unrelated ancestor. Preserve the row but group by layout.
			if _, err := db.DB.Exec("UPDATE session_metadata SET project_root=? WHERE session_id='worktree'", ancestor); err != nil {
				t.Fatal(err)
			}
			if got := labels(t, db, home)["worktree"]; got != tc.want {
				t.Fatalf("an inherited legacy root hid the worktree layout: %q want %q", got, tc.want)
			}
		})
	}
}

func TestObserverProjectsRespectClientAndRepositoryBoundaries(t *testing.T) {
	home := t.TempDir()
	repo := filepath.Join(home, "app")
	dataDir := filepath.Join(repo, "instrumentation")
	observer := filepath.Join(dataDir, "observer-sessions")
	logDir := filepath.Join(home, ".claude", "projects", EncodedProject(observer))
	values := []Metadata{
		{Client: "codex", SessionID: "cwd", Project: observer, projectRoot: repo},
		{Client: "codex", SessionID: "raw-log-path", Project: logDir, SourcePath: filepath.Join(logDir, "rollout.jsonl")},
		{Client: "claude", SessionID: "observer", Project: logDir, SourcePath: filepath.Join(logDir, "observer.jsonl")},
	}
	ResolveProjects(home, dataDir, []*Metadata{&values[0], &values[1], &values[2]})
	if values[0].ProjectLabel != LabelClaudeMem || values[1].ProjectLabel != LabelCodexChats || values[2].ProjectLabel != LabelClaudeMem {
		t.Fatalf("observer project precedence or client fallback changed: %+v", values)
	}
}

func writeProjectGitdir(t *testing.T, worktree, root string) {
	t.Helper()
	gitdir := filepath.Join(root, ".git", "worktrees", "fixture")
	makeProjectDirectories(t, worktree, gitdir)
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte("gitdir: "+gitdir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMissingProjectFallbackRespectsTheClosestKnownRepositoryBoundary(t *testing.T) {
	home, db := t.TempDir(), openProjectIndex(t)
	outer := filepath.Join(home, "src")
	inner := filepath.Join(outer, "app")
	cmd := filepath.Join(inner, "cmd")
	removed := filepath.Join(inner, "gone")
	makeProjectDirectories(t, filepath.Join(outer, ".git"), filepath.Join(inner, ".git"), cmd, removed)
	if err := os.Remove(removed); err != nil {
		t.Fatal(err)
	}
	indexProjectSessions(t, db, home, map[string]string{"outer": outer, "cmd": cmd, "gone": removed})
	assertLabels := func() {
		t.Helper()
		if got := labels(t, db, home); got["outer"] != "src" || got["cmd"] != "app" || got["gone"] != "app" {
			t.Fatalf("deleted directory crossed the closer repository boundary: %v", got)
		}
		if stored, _ := indexedProjectRoot(t, db, "gone"); stored != "" {
			t.Fatalf("deleted directory was assigned a newly probed root: %q", stored)
		}
	}
	assertLabels()
	indexProjectSessions(t, db, home, map[string]string{"inner": inner})
	assertLabels()
}

func TestLegacyAppendKeepsFixedBitUntilTheCWDChanges(t *testing.T) {
	ctx, home, db := context.Background(), t.TempDir(), openProjectIndex(t)
	main := filepath.Join(home, "main")
	worktree := filepath.Join(home, "tree")
	next := filepath.Join(home, "new")
	makeProjectDirectories(t, filepath.Join(next, ".git"))
	writeProjectGitdir(t, worktree, main)
	log := filepath.Join(home, ".codex", "sessions", "rollout-s.jsonl")
	head := fmt.Sprintf(`{"type":"session_meta","timestamp":"2026-11-05T01:00:00Z","payload":{"id":"s","project":%q}}`, worktree)
	writeProjectSource(t, log, head)
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if err := CompleteIndex(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if root, facts := indexedProjectRoot(t, db, "s"); root != main || facts&FactProjectWorktree == 0 {
		t.Fatalf("fixture did not establish a worktree root: %q %b", root, facts)
	}

	if _, err := db.DB.Exec("UPDATE session_sources SET tail_hash=''"); err != nil {
		t.Fatal(err)
	}
	unchanged := `{"type":"visible_user_prompt","payload":{"text":"unchanged project"}}`
	writeProjectSource(t, log, head, unchanged)
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if root, facts := indexedProjectRoot(t, db, "s"); root != main || facts&FactProjectWorktree == 0 || facts&FactsComplete != 0 {
		t.Fatalf("legacy append lost the fixed bit or failed to invalidate record facts: %q %b", root, facts)
	}

	writeProjectSource(t, log, head, unchanged, fmt.Sprintf(`{"type":"turn_context","payload":{"cwd":%q}}`, next))
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if m, err := ShowMetadata(ctx, db.DB, "codex", "s"); err != nil || m.Project != next || m.projectRoot != "" || m.facts&FactProjectWorktree != 0 {
		t.Fatalf("CWD correction left the previous root or fixed bit: %+v %v", m, err)
	}
	if err := CompleteIndex(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if root, facts := indexedProjectRoot(t, db, "s"); root != next || facts&FactProjectWorktree != 0 {
		t.Fatalf("corrected cwd did not receive its own root: %q %b", root, facts)
	}
}

func TestFoldedProjectCarriesOnlyItsDonorsWorktreeProvenance(t *testing.T) {
	ctx, home, db := context.Background(), t.TempDir(), openProjectIndex(t)
	main := filepath.Join(home, ".t3")
	project := filepath.Join(main, "worktrees", "alias", "checkout")
	writeProjectGitdir(t, project, main)
	active := filepath.Join(home, ".codex", "sessions", "rollout-s.jsonl")
	archive := filepath.Join(home, ".codex", "archived_sessions", "rollout-s.jsonl")
	writeProjectSource(t, active, `{"type":"session_meta","timestamp":"2026-11-05T01:00:00Z","payload":{"id":"s"}}`)
	writeProjectSource(t, archive, fmt.Sprintf(`{"type":"session_meta","timestamp":"2026-11-05T01:00:00Z","payload":{"id":"s","cwd":%q}}`, project))
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if err := CompleteIndex(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	read := func() Metadata {
		t.Helper()
		visible, err := ShowMetadata(ctx, db.DB, "codex", "s")
		if err != nil || systemPath(visible.SourcePath) != systemPath(active) || visible.Project != project {
			t.Fatalf("active copy should have inherited the archived project: %+v %v", visible, err)
		}
		return visible
	}
	if m := read(); m.projectRoot != main || m.facts&FactProjectWorktree == 0 || labels(t, db, home)["s"] != ".t3" {
		t.Fatalf("archived copy did not carry its explicit pointer through the container boundary: %+v", m)
	}

	// Now only the preferred copy has a stale local fact. Its project donor
	// has neither a root nor the provenance bit.
	if _, err := db.DB.Exec("UPDATE session_metadata SET project_root='',record_facts=record_facts&~? WHERE source_path=?",
		int64(FactProjectWorktree), archive); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec("UPDATE session_metadata SET project_root=?,record_facts=record_facts|? WHERE source_path=?",
		main, int64(FactProjectWorktree), active); err != nil {
		t.Fatal(err)
	}
	if m := read(); m.projectRoot != "" || m.facts&FactProjectWorktree != 0 {
		t.Fatalf("folding retained provenance for a different project: %+v", m)
	}
}

func TestSameInheritedRootCanBecomeAFixedWorktreePointer(t *testing.T) {
	ctx, home, db := context.Background(), t.TempDir(), openProjectIndex(t)
	main := filepath.Join(home, "main")
	worktree := filepath.Join(main, "external-checkout")
	project := filepath.Join(worktree, "cmd")
	writeProjectGitdir(t, worktree, main)
	makeProjectDirectories(t, project)
	indexProjectSessions(t, db, home, map[string]string{"s": project})
	if _, err := db.DB.Exec("UPDATE session_metadata SET record_facts=record_facts&~?", int64(FactProjectWorktree)); err != nil {
		t.Fatal(err)
	}
	if err := CompleteIndex(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if root, facts := indexedProjectRoot(t, db, "s"); root != main || facts&FactProjectWorktree == 0 {
		t.Fatalf("same-path gitdir evidence failed to establish fixed provenance: %q %b", root, facts)
	}
}

func TestLegacyExternalWorktreeRootIsNotReprobed(t *testing.T) {
	ctx, home, db := context.Background(), t.TempDir(), openProjectIndex(t)
	main := filepath.Join(home, "main")
	worktree := filepath.Join(home, "ordinary-checkout")
	writeProjectGitdir(t, worktree, main)
	indexProjectSessions(t, db, home, map[string]string{"s": worktree})
	if _, err := db.DB.Exec("UPDATE session_metadata SET record_facts=record_facts&~?", int64(FactProjectWorktree)); err != nil {
		t.Fatal(err)
	}
	// A mistaken recheck would now find a closer, direct root in the
	// checkout and overwrite this legacy explicit destination.
	if err := os.Remove(filepath.Join(worktree, ".git")); err != nil {
		t.Fatal(err)
	}
	makeProjectDirectories(t, filepath.Join(worktree, ".git"))
	if roots, err := planProjectRoots(ctx, db.DB, home); err != nil || len(roots) != 0 {
		t.Fatalf("legacy non-ancestor worktree pointer was rechecked: %v %v", roots, err)
	}
	if root, _ := indexedProjectRoot(t, db, "s"); root != main {
		t.Fatalf("explicit legacy pointer changed to %q", root)
	}
}

func TestRepositoryMarkerUnderAFileIsAnAbsentCandidate(t *testing.T) {
	file := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(file, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	impossible := filepath.Join(file, "child")
	if root, err := repositoryRoot(impossible, impossible); err != nil || root != "" {
		t.Fatalf("ENOTDIR should allow ancestor lookup: %q %v", root, err)
	}
}

func TestCompleteIndexConvergesAfterRepositoryLayoutChanges(t *testing.T) {
	ctx := context.Background()
	for seed := int64(0); seed < 12; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			choice := rand.New(rand.NewSource(seed))
			home, db := t.TempDir(), openProjectIndex(t)
			outer := filepath.Join(home, "src")
			inner := filepath.Join(outer, "app")
			markers := []string{outer, inner, filepath.Join(inner, "cmd"), filepath.Join(home, ".t3"), filepath.Join(home, ".t3", "worktrees", "app", "checkout")}
			sessions := map[string]string{"outer": outer, "cmd": filepath.Join(inner, "cmd", "child"),
				"test": filepath.Join(inner, "test"), "worktree": filepath.Join(markers[4], "child")}
			for _, cwd := range sessions {
				makeProjectDirectories(t, cwd)
			}
			indexProjectSessions(t, db, home, sessions)
			for round := 0; round < 5; round++ {
				for _, dir := range markers {
					marker := filepath.Join(dir, ".git")
					if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
						t.Fatal(err)
					}
					switch choice.Intn(4) {
					case 0:
						makeProjectDirectories(t, marker)
					case 1:
						if err := os.WriteFile(marker, []byte("gitdir: "+filepath.Join(outer, ".git/worktrees/fixture")+"\n"), 0o600); err != nil {
							t.Fatal(err)
						}
					case 2:
						if err := os.WriteFile(marker, []byte("invalid marker"), 0o600); err != nil {
							t.Fatal(err)
						}
					}
				}
				if err := CompleteIndex(ctx, db.DB, home); err != nil {
					t.Fatal(err)
				}
				want := labels(t, db, home)
				next, err := planProjectRoots(ctx, db.DB, home)
				if err != nil || len(next) != 0 {
					t.Fatalf("round %d: second pass planned writes: %v %v", round, next, err)
				}
				if err := CompleteIndex(ctx, db.DB, home); err != nil {
					t.Fatal(err)
				}
				if got := labels(t, db, home); !reflect.DeepEqual(got, want) {
					t.Fatalf("round %d: repeated pass changed labels: %v -> %v", round, want, got)
				}
			}
		})
	}
}

func TestProjectRootProbeScaleSharesAncestorIO(t *testing.T) {
	home := t.TempDir()
	info, err := os.Stat(home)
	if err != nil {
		t.Fatal(err)
	}
	var projects []string
	for i := 0; i < 3000; i++ {
		projects = append(projects, filepath.Join(home, "workspace", fmt.Sprintf("repo-%d", i%300), "shared", fmt.Sprintf("dir-%d", i)))
	}
	for pass := 0; pass < 2; pass++ {
		directories, markers := map[string]int{}, map[string]int{}
		got := probeProjectRoots(home, projects, nil, func() bool { return true }, func(path string) (os.FileInfo, error) {
			directories[path]++
			return info, nil
		}, func(_, local string) (string, error) {
			markers[local]++
			if strings.HasPrefix(filepath.Base(local), "repo-") {
				return local, nil
			}
			return "", nil
		})
		if len(got) != len(projects) || len(markers) != 3600 {
			t.Fatalf("pass %d: %d roots and %d marker paths", pass, len(got), len(markers))
		}
		for _, counts := range []map[string]int{directories, markers} {
			for name, count := range counts {
				if count != 1 {
					t.Fatalf("pass %d: probed %s %d times", pass, name, count)
				}
			}
		}
	}
}

func TestFartherWorktreeMarkerKeepsTheCloserStoredRoot(t *testing.T) {
	ctx, home, db := context.Background(), t.TempDir(), openProjectIndex(t)
	main := filepath.Join(home, "main")
	worktree := filepath.Join(home, "feature")
	app := filepath.Join(worktree, "app")
	cmd := filepath.Join(app, "cmd")
	marker := filepath.Join(app, ".git")
	saved := filepath.Join(app, "fixture-marker")
	writeProjectGitdir(t, worktree, main)
	makeProjectDirectories(t, marker, cmd)
	indexProjectSessions(t, db, home, map[string]string{"root": app, "cmd": cmd})
	assertApp := func() {
		t.Helper()
		if roots := labels(t, db, home); roots["root"] != "app" || roots["cmd"] != "app" {
			t.Fatalf("outer worktree marker split the inner repository: %v", roots)
		}
		if root, facts := indexedProjectRoot(t, db, "cmd"); root != app || facts&FactProjectWorktree != 0 {
			t.Fatalf("outer marker replaced or pinned the inherited closer root: %q %b", root, facts)
		}
	}
	assertApp()
	if err := os.Rename(marker, saved); err != nil {
		t.Fatal(err)
	}
	if err := CompleteIndex(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	assertApp()
	if err := os.Rename(saved, marker); err != nil {
		t.Fatal(err)
	}
	if err := CompleteIndex(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	assertApp()

	// An explicit pointer at the stored root itself can still fix the row.
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	writeProjectGitdir(t, app, main)
	if err := CompleteIndex(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if root, facts := indexedProjectRoot(t, db, "cmd"); root != main || facts&FactProjectWorktree == 0 {
		t.Fatalf("explicit pointer at the stored root did not take effect: %q %b", root, facts)
	}
}

func TestAppendWithoutCWDOrSeedKeepsFixedBit(t *testing.T) {
	ctx, home, db := context.Background(), t.TempDir(), openProjectIndex(t)
	main := filepath.Join(home, "main")
	worktree := filepath.Join(home, "feature")
	writeProjectGitdir(t, worktree, main)
	log := filepath.Join(home, ".codex", "sessions", "rollout-s.jsonl")
	head := `{"type":"session_meta","timestamp":"2026-11-05T01:00:00Z","payload":{"id":"s"}}`
	writeProjectSource(t, log, head)
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec("UPDATE session_metadata SET project=? WHERE session_id='s'", worktree); err != nil {
		t.Fatal(err)
	}
	assertEmptySeed := func() {
		t.Helper()
		var project string
		if err := db.DB.QueryRow("SELECT COALESCE(json_extract(parser_context,'$.project'),'') FROM session_sources").Scan(&project); err != nil || project != "" {
			t.Fatalf("fixture unexpectedly seeded the parser with a cwd: %q %v", project, err)
		}
	}
	assertFixed := func() {
		t.Helper()
		if m, err := ShowMetadata(ctx, db.DB, "codex", "s"); err != nil || m.Project != worktree || m.projectRoot != main || m.facts&FactProjectWorktree == 0 {
			t.Fatalf("stored cwd lost its explicit pointer: %+v %v", m, err)
		}
	}
	assertEmptySeed()
	if err := CompleteIndex(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	assertFixed()

	writeProjectSource(t, log, head, `{"type":"visible_user_prompt","payload":{"text":"no cwd here"}}`)
	if _, err := Scan(ctx, db.DB, home); err != nil {
		t.Fatal(err)
	}
	assertEmptySeed()
	assertFixed()
}

func TestMissingProjectFallbackChoosesTheClosestOfTwoBoundaries(t *testing.T) {
	home, db := t.TempDir(), openProjectIndex(t)
	outer := filepath.Join(home, "src")
	first := filepath.Join(outer, "a")
	closer := filepath.Join(first, "b")
	makeProjectDirectories(t, filepath.Join(outer, ".git"), filepath.Join(first, ".git"),
		filepath.Join(closer, ".git"), filepath.Join(first, "cmd"), filepath.Join(closer, "cmd"))
	indexProjectSessions(t, db, home, map[string]string{
		"outer": outer, "a": filepath.Join(first, "cmd"), "b": filepath.Join(closer, "cmd"), "gone": filepath.Join(closer, "gone"),
	})
	if got := labels(t, db, home); got["gone"] != "b" || got["a"] != "a" || got["b"] != "b" || got["outer"] != "src" {
		t.Fatalf("missing directory crossed its closest discovered boundary: %v", got)
	}
}
