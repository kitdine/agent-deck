package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/watch"
	"github.com/klauspost/compress/zstd"
)

func TestCLICompressedRolloutUsageAndSessionIndex(t *testing.T) {
	home := t.TempDir()
	// Either scan can finish indexing both domains. Give each scan its own
	// fresh state so the test observes both first-scan results.
	usageState := filepath.Join(t.TempDir(), "state")
	sessionState := filepath.Join(t.TempDir(), "state")
	oldHome := userHomeDir
	userHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { userHomeDir = oldHome })
	waitForBackgroundScan(t, usageState)
	waitForBackgroundScan(t, sessionState)
	path := filepath.Join(home, ".codex", "archived_sessions", "synthetic.jsonl.zst")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderCRC(false))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	body := `{"type":"session_meta","payload":{"id":"synthetic"}}
{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"zipcliprompt"}]}}
{"type":"response_item","timestamp":"2026-10-01T00:00:01Z","payload":{"type":"function_call","name":"shell_command","call_id":"testcall","arguments":"{}"}}
{"type":"response_item","timestamp":"2026-10-01T00:00:02Z","payload":{"type":"function_call_output","call_id":"testcall","output":"synthetic"}}
{"type":"event_msg","timestamp":"2026-10-01T00:00:03Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":17,"output_tokens":1}}}}
`
	if err := os.WriteFile(path, encoder.EncodeAll([]byte(body), nil), 0600); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		state string
		args  []string
		want  string
	}{
		{usageState, []string{"usage", "scan"}, `"imported":1`},
		{sessionState, []string{"session", "scan"}, `"documents":1`},
		{sessionState, []string{"session", "search", "zipcliprompt"}, "zipcliprompt"},
		{sessionState, []string{"session", "show", "synthetic", "--client", "codex", "--activity"}, "shell_command"},
	} {
		args := append([]string{"--state-dir", row.state, "--format", "json"}, row.args...)
		var output, stderr bytes.Buffer
		if exit := execute(args, bytes.NewReader(nil), &output, &stderr); exit != 0 {
			t.Fatalf("%v exit=%d stdout=%q stderr=%q", row.args, exit, output.String(), stderr.String())
		}
		compacted := strings.ReplaceAll(output.String(), " ", "")
		if !strings.Contains(compacted, row.want) {
			t.Fatalf("%v missing %q: %s", row.args, row.want, output.String())
		}
		if row.args[1] == "scan" {
			waitForScanCheckpoint(t, row.state)
		}
	}
}

func TestCLICompressedRolloutReportsPartialUsageAndDoctorCause(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(t.TempDir(), "state")
	oldHome := userHomeDir
	userHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { userHomeDir = oldHome })
	dir := filepath.Join(home, ".codex", "archived_sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.jsonl.zst"), []byte("invalid synthetic frame"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"usage", "scan"}, {"doctor"}} {
		var stdout, stderr bytes.Buffer
		call := append([]string{"--state-dir", state, "--format", "json"}, args...)
		if result := execute(call, bytes.NewReader(nil), &stdout, &stderr); result != 0 {
			t.Fatalf("partial %v exit=%d stdout=%s stderr=%s", args, result, stdout.String(), stderr.String())
		}
		output := stdout.String()
		for _, want := range []string{"codex_archive", "rollout_invalid"} {
			if !strings.Contains(output, want) {
				t.Fatalf("%v output missing %q: %s", args, want, output)
			}
		}
		if args[0] == "usage" && (!strings.Contains(output, `"partial":true`) || !strings.Contains(output, "bad.jsonl")) {
			t.Fatalf("usage scan did not report the source and its partial result: %s", output)
		}
		if strings.Contains(output, home) || strings.Contains(output, "invalid synthetic frame") {
			t.Fatalf("%v exposed content or absolute home path", args)
		}
		waitForBackgroundScan(t, state)
	}
}

func TestCLIUnreadableSourceIsPartialAndKeepsCompressedSessionsAvailable(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(t.TempDir(), "state")
	oldHome := userHomeDir
	userHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { userHomeDir = oldHome })
	dir := filepath.Join(home, ".codex", "archived_sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	body := `{"type":"session_meta","payload":{"id":"synthetic"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"zipcliprompt"}]}}
`
	bad := filepath.Join(dir, "bad.jsonl.zst")
	for path, data := range map[string][]byte{filepath.Join(dir, "good.jsonl.zst"): encoder.EncodeAll([]byte(body), nil), bad: []byte("invalid synthetic frame")} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	call := func(format string, args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if exit := execute(append([]string{"--state-dir", state, "--format", format}, args...), bytes.NewReader(nil), &stdout, &stderr); exit != 0 {
			t.Fatalf("%v exit=%d stdout=%s stderr=%s", args, exit, stdout.String(), stderr.String())
		}
		waitForBackgroundScan(t, state)
		return stdout.String()
	}
	const source = `.codex/archived_sessions/bad.jsonl`
	commands := [][]string{{"scan"}, {"scan", "--scope", "session"}, {"scan", "--scope", "usage"}, {"session", "scan"}, {"usage", "scan"}, {"session", "rebuild"}}
	for _, args := range commands {
		var envelope struct {
			Partial  bool     `json:"partial"`
			Warnings []string `json:"warnings"`
		}
		if output := call("json", args...); json.Unmarshal([]byte(output), &envelope) != nil || !envelope.Partial || len(envelope.Warnings) != 1 ||
			envelope.Warnings[0] != `codex_archive "`+source+`": rollout_invalid` {
			t.Fatalf("%v json=%s", args, output)
		}
		text := call("text", args...)
		if !strings.Contains(text, "warnings: codex_archive") || !strings.Contains(text, source) || strings.Contains(text, "complete") || strings.Contains(text, "Completed") {
			t.Fatalf("%v text=%q", args, text)
		}
		if strings.Contains(text, home) || strings.Contains(text, "invalid synthetic frame") {
			t.Fatalf("%v exposed content or the absolute home path", args)
		}
	}
	var event struct {
		Type    string `json:"type"`
		Partial bool   `json:"partial"`
	}
	lines := strings.Split(strings.TrimSpace(call("ndjson", "scan")), "\n")
	if json.Unmarshal([]byte(lines[len(lines)-1]), &event) != nil || event.Type != "result" || !event.Partial {
		t.Fatalf("ndjson result=%s", lines[len(lines)-1])
	}
	if show := call("json", "session", "show", "synthetic", "--client", "codex"); !strings.Contains(show, "zipcliprompt") || strings.Contains(show, `"stale":true`) {
		t.Fatalf("compressed session reported unavailable: %s", show)
	}
	if show := call("text", "session", "show", "synthetic", "--client", "codex"); strings.Contains(show, "stale") || strings.Contains(show, "unavailable") {
		t.Fatalf("compressed session reported unavailable: %s", show)
	}
	index, err := store.OpenSessionsReadOnly(context.Background(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	metadata, err := session.ShowMetadata(context.Background(), index.DB, "codex", "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	load := newSessionViewerLoad(context.Background(), index, metadata, nil)
	stale := func() bool {
		t.Helper()
		page, err := load(context.Background(), viewerDocuments, 1, 20)
		if err != nil {
			t.Fatal(err)
		}
		return page.Stale
	}
	if stale() {
		t.Fatal("viewer reported a compressed session unavailable")
	}
	if err := os.Remove(filepath.Join(dir, "good.jsonl.zst")); err != nil {
		t.Fatal(err)
	}
	if !stale() {
		t.Fatal("viewer hid a removed source")
	}
	if err := os.Remove(bad); err != nil {
		t.Fatal(err)
	}
	for _, args := range commands {
		if output := call("json", args...); !strings.Contains(output, `"partial":false`) || !strings.Contains(output, `"warnings":[]`) {
			t.Fatalf("%v after removal: %s", args, output)
		}
	}
	if text := call("text", "scan"); text != "Scan complete: usage and sessions.\n" {
		t.Fatalf("scan text=%q", text)
	}
}

func TestSessionWatchSettlesOnlyRememberedUnreadableSources(t *testing.T) {
	home, state := watchOriginFixture(t)
	path := filepath.Join(home, ".codex", "sessions", "bad.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, path); err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		event   string
		settled bool
	}{{"scan_pending", false}, {"scan_completed", true}} {
		if event := runOneSessionWatchEvent(t, state); event.Type != want.event || event.Reason != "source_unreadable" {
			t.Fatalf("event=%+v want=%s", event, want.event)
		}
		core, err := store.OpenReadOnly(context.Background(), state)
		if err != nil {
			t.Fatal(err)
		}
		_, found, err := core.Setting(context.Background(), "watch.fingerprint.session")
		issues, issuesErr := core.SourceIssues(context.Background())
		if closeErr := core.Close(); err != nil || closeErr != nil || found != want.settled {
			t.Fatalf("%s checkpoint=%t err=%v close=%v", want.event, found, err, closeErr)
		}
		if issuesErr != nil || len(issues) != 1 {
			t.Fatalf("%s recorded %+v err=%v", want.event, issues, issuesErr)
		}
		if want.settled {
			// A watch that starts with a remembered failure has nothing to scan.
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			command := newRootCommand(bytes.NewReader(nil), eventWriter(func(line []byte) { t.Errorf("event %s", line) }))
			command.SetContext(ctx)
			command.SetArgs([]string{"--state-dir", state, "--format", "ndjson", "watch", "--domains", "session", "--interval", "10ms"})
			if err := command.Execute(); err != nil {
				t.Fatal(err)
			}
		}
		// The next round finds a generation whose content can never decode.
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := os.WriteFile(path+".zst", []byte("invalid synthetic frame"), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSessionRebuildRecordsFailuresAndSettlesOnlyRememberedOnes(t *testing.T) {
	home, state := watchOriginFixture(t)
	path := filepath.Join(home, ".codex", "sessions", "bad.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, path); err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		reason  string
		settled bool
	}{{"source_unreadable", false}, {"rollout_invalid", true}} {
		var stdout, stderr bytes.Buffer
		if exit := execute([]string{"--state-dir", state, "--format", "json", "session", "rebuild"}, bytes.NewReader(nil), &stdout, &stderr); exit != 0 {
			t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
		}
		core, err := store.OpenReadOnly(context.Background(), state)
		if err != nil {
			t.Fatal(err)
		}
		_, found, err := core.Setting(context.Background(), "watch.fingerprint.session")
		issues, issuesErr := core.SourceIssues(context.Background())
		if closeErr := core.Close(); err != nil || issuesErr != nil || closeErr != nil {
			t.Fatal(err, issuesErr, closeErr)
		}
		if found != want.settled || len(issues) != 1 || issues[0].Reason != want.reason {
			t.Fatalf("checkpoint=%t issues=%+v want=%+v", found, issues, want)
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := os.WriteFile(path+".zst", []byte("invalid synthetic frame"), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

// A directory link that leads nowhere is reported for the indexed source below
// it by each command that assesses missing sources.
func TestSessionCommandsReportSourceBelowDanglingDirectoryLink(t *testing.T) {
	for _, args := range [][2]string{{"rebuild", "session"}, {"watch", "session"}, {"rebuild", "usage"}, {"watch", "usage"}} {
		// Either index may be the only one that knows the source.
		command, index := args[0], args[1]
		t.Run(command+"/"+index, func(t *testing.T) {
			home, state := watchOriginFixture(t)
			path := filepath.Join(home, ".codex", "sessions", "day", "own.jsonl")
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(`{"type":"session_meta","payload":{"id":"own"}}`+"\n"+`{"type":"visible_user_prompt","payload":{"text":"needle"}}`+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			rebuild := func(index string) {
				t.Helper()
				var stdout, stderr bytes.Buffer
				if exit := execute([]string{"--state-dir", state, "--format", "json", index, "rebuild"}, bytes.NewReader(nil), &stdout, &stderr); exit != 0 {
					t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
				}
			}
			rebuild(index)
			if err := errors.Join(os.Rename(filepath.Dir(path), filepath.Join(home, "away")), os.Symlink("missing", filepath.Dir(path)), os.Symlink("missing", filepath.Join(home, ".codex", "sessions", "unused"))); err != nil {
				t.Fatal(err)
			}
			if command == "rebuild" {
				rebuild("session")
			} else if event := runOneSessionWatchEvent(t, state); event.Type != "scan_pending" || event.Reason != "source_unreadable" {
				t.Fatalf("event=%+v", event)
			}
			core, err := store.OpenReadOnly(context.Background(), state)
			if err != nil {
				t.Fatal(err)
			}
			defer core.Close()
			issues, err := core.SourceIssues(context.Background())
			if err != nil || len(issues) != 1 || issues[0].Path != filepath.Join(".codex", "sessions", "day", "own.jsonl") || issues[0].Reason != "source_unreadable" {
				t.Fatalf("issues=%+v err=%v", issues, err)
			}
		})
	}
}

// A run is exact only while every source of its client that cannot be read at
// its end is proven unchanged since its start.
func TestRunWithUnreadableSourceIsExactOnlyWhenProvenUnchanged(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	const (
		codexHead  = `{"type":"session_meta","payload":{"id":"own"}}` + "\n" + `{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5"}}` + "\n"
		codexLine  = `{"type":"event_msg","timestamp":"2026-10-01T00:00:0%dZ","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":17,"output_tokens":1}}}}` + "\n"
		claudeLine = `{"type":"assistant","timestamp":"2026-10-01T00:00:0%d.000Z","sessionId":"own","requestId":"r%[1]d","message":{"id":"m%[1]d","model":"claude-sonnet-4-5","usage":{"input_tokens":17,"output_tokens":1}}}` + "\n"
	)
	codex := codexHead + fmt.Sprintf(codexLine, 1)
	claude := fmt.Sprintf(claudeLine, 1)
	for name, row := range map[string]struct {
		client, path string
		// before is the content at run start and at scan time; script runs as
		// the client with $1 naming the source.
		before, script string
		blocked, exact bool
		// broken counts the levels up to a link to nothing that the source's
		// name or directory becomes after the scan before the run.
		broken int
		// linked makes the source's directory, a root, a symbolic link.
		linked bool
		// unscanned skips the scan before the run.
		unscanned bool
		// beside is an ignored name next to the broken one.
		beside string
	}{
		"codex new plain":             {client: "codex", path: ".codex/sessions/own.jsonl", script: `echo '{}' > "$1"; chmod 000 "$1"`},
		"codex existing plain":        {client: "codex", path: ".codex/sessions/own.jsonl", before: codex, script: `echo '{}' >> "$1"; chmod 000 "$1"`},
		"codex new compressed":        {client: "codex", path: ".codex/sessions/own.jsonl.zst", script: `echo invalid > "$1"`},
		"codex existing compressed":   {client: "codex", path: ".codex/sessions/own.jsonl.zst", before: string(encoder.EncodeAll([]byte(codex), nil)), script: `echo invalid > "$1"`},
		"codex compressed in place":   {client: "codex", path: ".codex/sessions/own.jsonl", before: codex, script: `rm "$1"; echo invalid > "$1.zst"`},
		"codex unreadable, rewritten": {client: "codex", path: ".codex/sessions/own.jsonl.zst", before: "invalid", script: `echo invalid again > "$1"`},
		"codex unlisted directory":    {client: "codex", path: ".codex/sessions/day/own.jsonl", before: codex, script: `chmod 000 "$(dirname "$1")"`},
		"codex unlisted throughout":   {client: "codex", path: ".codex/sessions/day", blocked: true, script: `:`},
		"claude new":                  {client: "claude", path: ".claude/projects/p/own.jsonl", script: `echo '{}' > "$1"; chmod 000 "$1"`},
		"claude unresolvable":         {client: "claude", path: ".claude/projects/p/day/own.jsonl", before: claude, script: `chmod 400 "$(dirname "$1")"`},
		"codex unresolvable":          {client: "codex", path: ".codex/sessions/day/own.jsonl", before: codex, script: `chmod 400 "$(dirname "$1")"`},
		"codex root link broken":      {client: "codex", path: ".codex/archived_sessions/own.jsonl", before: codex, linked: true, script: `rm "$(dirname "$1")"; ln -s missing "$(dirname "$1")"`},
		"codex file link broken":      {client: "codex", path: ".codex/sessions/own.jsonl", before: codex, script: `mv "$1" "$1.away"; ln -s missing "$1"`},
		"claude file link broken":     {client: "claude", path: ".claude/projects/p/own.jsonl", before: claude, script: `mv "$1" "$1.away"; ln -s missing "$1"`},
		"claude existing":             {client: "claude", path: ".claude/projects/p/own.jsonl", before: claude, script: `echo '{}' >> "$1"; chmod 000 "$1"`},

		"codex directory link broken":         {client: "codex", path: ".codex/sessions/day/own.jsonl", before: codex, script: `mv "$(dirname "$1")" "$(dirname "$0")/../away"; ln -s missing "$(dirname "$1")"`},
		"codex unscanned link broken":         {client: "codex", path: ".codex/sessions/day/own.jsonl", before: codex, unscanned: true, script: `mv "$(dirname "$1")" "$(dirname "$0")/../away"; ln -s missing "$(dirname "$1")"`},
		"codex file link stays":               {client: "codex", path: ".codex/sessions/own.jsonl", before: codex, broken: 1, script: `:`, exact: true},
		"claude file link stays":              {client: "claude", path: ".claude/projects/p/own.jsonl", before: claude, broken: 1, script: `:`, exact: true},
		"codex directory link stays":          {client: "codex", path: ".codex/sessions/day/own.jsonl", before: codex, broken: 2, script: `:`, exact: true},
		"codex directory link changed":        {client: "codex", path: ".codex/sessions/day/own.jsonl", before: codex, broken: 2, script: `rm "$(dirname "$1")"; ln -s other "$(dirname "$1")"`},
		"codex file link removed":             {client: "codex", path: ".codex/sessions/own.jsonl", before: codex, broken: 1, script: `rm "$1"`},
		"claude file link removed":            {client: "claude", path: ".claude/projects/p/own.jsonl", before: claude, broken: 1, script: `rm "$1"`},
		"codex file link restored":            {client: "codex", path: ".codex/sessions/own.jsonl", before: codex, broken: 1, script: `rm "$1"; mv "$1.away" "$1"`},
		"codex directory link removed":        {client: "codex", path: ".codex/sessions/day/own.jsonl", before: codex, broken: 2, script: `rm "$(dirname "$1")"`},
		"codex root link removed":             {client: "codex", path: ".codex/archived_sessions/own.jsonl", before: codex, broken: 2, script: `rm "$(dirname "$1")"`},
		"codex root link resolves":            {client: "codex", path: ".codex/archived_sessions/own.jsonl", before: codex, broken: 2, script: `mkdir "$(dirname "$(dirname "$1")")/missing"`},
		"codex link stays beside directory":   {client: "codex", path: ".codex/sessions/own.jsonl.zst", before: string(encoder.EncodeAll([]byte(codex), nil)), broken: 1, beside: "own.jsonl", script: `:`, exact: true},
		"codex link removed beside directory": {client: "codex", path: ".codex/sessions/own.jsonl.zst", before: string(encoder.EncodeAll([]byte(codex), nil)), broken: 1, beside: "own.jsonl", script: `rm "$1"`},
		"codex link restored at other name":   {client: "codex", path: ".codex/sessions/own.jsonl.zst", before: string(encoder.EncodeAll([]byte(codex), nil)), broken: 1, beside: "own.jsonl", script: `rmdir "${1%.zst}"; echo '{}' > "${1%.zst}"`},
		"codex unlisted beside link":          {client: "codex", path: ".codex/sessions/day", blocked: true, beside: "day.zst", script: `:`},
		"codex unlisted beside compressed":    {client: "codex", path: ".codex/sessions/day.jsonl", blocked: true, beside: "day.jsonl.zst", script: `:`},
		"codex compressed beside unlisted":    {client: "codex", path: ".codex/sessions/day.jsonl", blocked: true, beside: "day.jsonl.zst", script: `chmod 700 "$1"; rmdir "$1"; ln -s missing "$1"`},
		"link of another client":              {client: "codex", path: ".claude/projects/p/own.jsonl", before: claude, broken: 1, script: `rm "$1"`, exact: true},
		"codex root link stays":               {client: "codex", path: ".codex/archived_sessions/own.jsonl", before: codex, broken: 2, script: `:`, exact: true},
		"codex unrelated plain":               {client: "codex", path: ".codex/sessions/old.jsonl", before: codex, blocked: true, script: `:`, exact: true},
		"codex unrelated compressed":          {client: "codex", path: ".codex/archived_sessions/old.jsonl.zst", before: "invalid", script: `:`, exact: true},
		"claude unrelated":                    {client: "claude", path: ".claude/projects/p/old.jsonl", before: claude, blocked: true, script: `:`, exact: true},
		"source of another client":            {client: "codex", path: ".claude/projects/p/own.jsonl", before: claude, script: `echo '{}' >> "$1"; chmod 000 "$1"`, exact: true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			state, home, bin := filepath.Join(root, "state"), filepath.Join(root, "home"), filepath.Join(root, "bin")
			source := filepath.Join(home, row.path)
			if row.linked {
				if err := os.MkdirAll(filepath.Join(root, "real"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Dir(filepath.Dir(source)), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(root, "real"), filepath.Dir(source)); err != nil {
					t.Fatal(err)
				}
			}
			for _, dir := range []string{bin, filepath.Dir(source), filepath.Join(home, ".codex", "sessions"), filepath.Join(home, ".claude", "projects", "p")} {
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			readable := func() {
				for away, name := range map[string]string{source + ".away": source, filepath.Join(root, "away"): filepath.Dir(source)} {
					if _, err := os.Lstat(away); err == nil {
						_ = os.Remove(name)
						_ = os.Rename(away, name)
					}
				}
				_ = os.Chmod(filepath.Dir(source), 0700)
				_ = os.Chmod(source, 0600)
				if row.before == "" && row.blocked {
					_ = os.Chmod(source, 0700)
				}
			}
			t.Cleanup(readable)
			if row.before != "" {
				if err := os.WriteFile(source, []byte(row.before), 0600); err != nil {
					t.Fatal(err)
				}
			} else if row.blocked {
				if err := os.Mkdir(source, 0700); err != nil {
					t.Fatal(err)
				}
			}
			// The client also writes a source of its own that can be read.
			good := filepath.Join(home, ".codex", "sessions", "good.jsonl")
			line := strings.Replace(codexHead, `"own"`, `"good"`, 1) + strings.Replace(codexLine, "2026-10-01T00:00:0%dZ", time.Now().Add(time.Minute).UTC().Format(time.RFC3339), 1)
			if row.client == "claude" {
				good = filepath.Join(home, ".claude", "projects", "p", "good.jsonl")
				line = strings.NewReplacer("2026-10-01T00:00:0%d.000Z", time.Now().Add(time.Minute).UTC().Format(time.RFC3339), "own", "good", "%[1]d", "9").Replace(claudeLine)
			}
			script := fmt.Sprintf("#!/bin/sh\nset -- '%s'\n%s\ncat > '%s' <<'EOF'\n%sEOF\n", source, row.script, good, line)
			if err := os.WriteFile(filepath.Join(bin, row.client), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			core, err := store.Open(ctx, state)
			if err != nil {
				t.Fatal(err)
			}
			defer core.Close()
			created, err := core.CreateProvider(ctx, store.Provider{Name: "synthetic", Endpoint: "https://example.invalid", CredentialRef: "agentdeck:test", Multiplier: "1", Clients: []store.ClientMapping{{Client: row.client}}})
			if err != nil {
				t.Fatal(err)
			}
			if err := core.RecordSelection(ctx, store.Selection{ProviderID: created.ID, Client: row.client, MultiplierSnapshot: "1", SelectedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			// An orphaned wrapper closes without a scan and is never exact.
			if _, err := core.Exec(ctx, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,process_pid,exact,ambiguity_reason) VALUES(7,?,'synthetic','1','2026-10-01T00:00:00Z',0,1,'')`, row.client); err != nil {
				t.Fatal(err)
			}
			oldHome, oldProcesses := userHomeDir, runClientProcesses
			userHomeDir = func() (string, error) { return home, nil }
			runClientProcesses = func(string) ([]int, error) { return nil, nil }
			t.Cleanup(func() { userHomeDir, runClientProcesses = oldHome, oldProcesses })
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			call := func(args ...string) (int, string) {
				var stdout, stderr bytes.Buffer
				exit := execute(append([]string{"--state-dir", state, "--format", "json"}, args...), bytes.NewReader(nil), &stdout, &stderr)
				waitForScanCheckpoint(t, state)
				return exit, stdout.String() + stderr.String()
			}
			if row.before != "" && !row.unscanned {
				if exit, output := call("usage", "scan"); exit != 0 {
					t.Fatalf("seed exit=%d %s", exit, output)
				}
			}
			if row.blocked {
				if err := os.Chmod(source, 0); err != nil {
					t.Fatal(err)
				}
			}
			if row.broken != 0 {
				name, away := source, source+".away"
				if row.broken == 2 {
					name, away = filepath.Dir(source), filepath.Join(root, "away")
				}
				if err := errors.Join(os.Rename(name, away), os.Symlink("missing", name)); err != nil {
					t.Fatal(err)
				}
			}
			switch beside := filepath.Join(filepath.Dir(source), row.beside); {
			case row.beside == "":
			case row.blocked:
				if err = os.Symlink("missing", beside); row.beside == "day.jsonl.zst" {
					err = errors.Join(os.Remove(beside), os.WriteFile(beside, encoder.EncodeAll([]byte(codex), nil), 0600))
				}
			default:
				err = os.Mkdir(beside, 0700)
			}
			if err != nil {
				t.Fatal(err)
			}
			exit, output := call("run", row.client, "--", "synthetic")
			var exact, stale, bound int
			var reason string
			if err := core.DB.QueryRow(`SELECT exact,ambiguity_reason FROM usage_runs WHERE id<>7 AND ended_at IS NOT NULL`).Scan(&exact, &reason); err != nil {
				t.Fatalf("exit=%d output=%s err=%v", exit, output, err)
			}
			if row.exact != (exit == 0) || row.exact != (exact == 1) || row.exact != (reason == "") || !row.exact && (exit != 1 || reason != "wrapper_cleanup_failed" || !strings.Contains(output, `"code":"runtime_error"`)) {
				t.Fatalf("exit=%d exact=%d reason=%q output=%s", exit, exact, reason, output)
			}
			readable()
			if exit, output := call("usage", "scan"); exit != 0 {
				t.Fatalf("recovery exit=%d %s", exit, output)
			}
			if err := core.DB.QueryRow(`SELECT (SELECT count(*) FROM usage_runs WHERE id=7 AND exact=0 AND ambiguity_reason='stale_wrapper'),(SELECT count(*) FROM usage_run_bindings)`).Scan(&stale, &bound); err != nil || stale != 1 || (bound == 1) != row.exact || bound > 1 {
				t.Fatalf("stale=%d bound=%d err=%v", stale, bound, err)
			}
		})
	}
}

// A running watch notices each way a known source is hidden and returns to the
// state it had acknowledged before, and so does a watch that starts after the
// source returned.
func TestWatchFollowsHiddenAndReturningSources(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	type change struct {
		// hide and show work on the directory of the source, a root if direct.
		linked, direct bool
		hide, show     func(dir, away string) error
		// beside is a compressed source that takes the directory's name.
		beside bool
	}
	move := func(dir, away string) error { return os.Rename(away, away+".gone") }
	back := func(dir, away string) error { return os.Rename(away+".gone", away) }
	for name, row := range map[string]change{
		"directory link loses its target": {linked: true, hide: move, show: back},
		"root link loses its target":      {linked: true, direct: true, hide: move, show: back},
		"directory becomes a link": {
			hide: func(dir, away string) error { return errors.Join(os.Rename(dir, away), os.Symlink("missing", dir)) },
			show: func(dir, away string) error { return errors.Join(os.Remove(dir), os.Rename(away, dir)) },
		},
		"directory cannot be listed": {
			hide: func(dir, _ string) error { return os.Chmod(dir, 0300) },
			show: func(dir, _ string) error { return os.Chmod(dir, 0700) },
		},
		"directory beside a source cannot be listed": {
			hide:   func(dir, _ string) error { return os.Chmod(dir, 0300) },
			show:   func(dir, _ string) error { return os.Chmod(dir, 0700) },
			beside: true,
		},
	} {
		for _, domains := range []string{"usage", "session", "usage,session"} {
			for _, restart := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/restart=%t", name, domains, restart), func(t *testing.T) {
					home, state := watchOriginFixture(t)
					dir, away := filepath.Join(home, ".codex", "sessions"), filepath.Join(home, "away")
					if !row.direct {
						dir = filepath.Join(dir, "day")
					}
					write := func(dir string) {
						if err := os.MkdirAll(dir, 0700); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(dir, "own.jsonl"), []byte(`{"type":"session_meta","payload":{"id":"own"}}`+"\n"+`{"type":"visible_user_prompt","payload":{"text":"needle"}}`+"\n"), 0600); err != nil {
							t.Fatal(err)
						}
					}
					if row.beside {
						dir += ".jsonl"
					}
					write(dir)
					t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
					if row.beside {
						encoder, err := zstd.NewWriter(nil)
						if err != nil {
							t.Fatal(err)
						}
						defer encoder.Close()
						if err := os.WriteFile(dir+".zst", encoder.EncodeAll([]byte(`{"type":"session_meta","payload":{"id":"beside"}}`+"\n"), nil), 0600); err != nil {
							t.Fatal(err)
						}
					}
					// Each step waits until every domain reported its event.
					type step struct {
						event string
						then  func() error
					}
					run := func(steps ...step) {
						t.Helper()
						ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
						defer cancel()
						reported := map[string]bool{}
						command := newRootCommand(bytes.NewReader(nil), eventWriter(func(line []byte) {
							var event watch.Event
							if err := json.Unmarshal(line, &event); err != nil {
								t.Errorf("event=%q err=%v", line, err)
							}
							if len(steps) == 0 {
								return
							}
							if want := steps[0].event; event.Type == want && (event.Reason == "source_unreadable") == (want == "scan_pending") {
								reported[event.Domain] = true
							}
							if len(reported) != len(strings.Split(domains, ",")) {
								return
							}
							if steps[0].then != nil {
								if err := steps[0].then(); err != nil {
									t.Error(err)
								}
							}
							reported = map[string]bool{}
							if steps = steps[1:]; len(steps) == 0 {
								cancel()
							}
						}))
						command.SetContext(ctx)
						command.SetArgs([]string{"--state-dir", state, "--format", "ndjson", "watch", "--domains", domains, "--interval", "10ms"})
						if err := command.Execute(); err != nil || len(steps) != 0 {
							t.Fatalf("watch err=%v, missing %d steps, next %q of %v", err, len(steps), append(steps, step{})[0].event, reported)
						}
					}
					steps := []step{{event: "scan_completed"}}
					if row.linked {
						steps[0].then = func() error { return errors.Join(os.Rename(dir, away), os.Symlink(away, dir)) }
						if !row.direct {
							steps = append(steps, step{event: "scan_completed"})
						}
					}
					if restart {
						run(steps...)
						if err := row.hide(dir, away); err != nil {
							t.Fatal(err)
						}
						run(step{event: "scan_pending", then: func() error { return row.show(dir, away) }})
						run(step{event: "scan_completed"})
					} else {
						last := &steps[len(steps)-1]
						if before := last.then; before == nil {
							last.then = func() error { return row.hide(dir, away) }
						} else {
							last.then = func() error { return errors.Join(before(), row.hide(dir, away)) }
						}
						run(append(steps, step{"scan_pending", func() error { return row.show(dir, away) }}, step{event: "scan_completed"})...)
					}
					core, err := store.OpenReadOnly(context.Background(), state)
					if err != nil {
						t.Fatal(err)
					}
					defer core.Close()
					if issues, err := core.SourceIssues(context.Background()); err != nil || len(issues) != 0 {
						t.Fatalf("issues=%+v err=%v", issues, err)
					}
				})
			}
		}
	}
}

// Each command reports a directory that cannot be listed beside a compressed
// source of its name, and keeps the known source below it.
func TestCommandsReportUnlistedDirectoryBesideCompressedSource(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	home, state := watchOriginFixture(t)
	directory := filepath.Join(home, ".codex", "sessions", "x.jsonl")
	known := filepath.Join(directory, "known.jsonl")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	const body = `{"type":"session_meta","payload":{"id":%q}}` + "\n" + `{"type":"visible_user_prompt","payload":{"text":"needle"}}` + "\n"
	if err := os.WriteFile(known, []byte(fmt.Sprintf(body, "known")), 0600); err != nil {
		t.Fatal(err)
	}
	call := func(args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if exit := execute(append([]string{"--state-dir", state, "--format", "json"}, args...), bytes.NewReader(nil), &stdout, &stderr); exit != 0 {
			t.Fatalf("%v exit=%d stderr=%s", args, exit, stderr.String())
		}
		waitForBackgroundScan(t, state)
		return stdout.String()
	}
	call("scan")
	if err := errors.Join(os.Remove(known), os.Chmod(directory, 0100), os.WriteFile(directory+".zst", encoder.EncodeAll([]byte(fmt.Sprintf(body, "beside")), nil), 0600)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(directory, 0700) })
	for _, args := range [][]string{{"scan"}, {"session", "scan"}, {"usage", "scan"}, {"session", "rebuild"}} {
		var envelope struct {
			Partial  bool     `json:"partial"`
			Warnings []string `json:"warnings"`
		}
		if output := call(args...); json.Unmarshal([]byte(output), &envelope) != nil || !envelope.Partial || len(envelope.Warnings) != 1 ||
			envelope.Warnings[0] != `codex_active ".codex/sessions/x.jsonl/": source_permission_denied` {
			t.Fatalf("%v %s", args, output)
		}
		for _, id := range []string{"known", "beside"} {
			if show := call("session", "show", id, "--client", "codex"); !strings.Contains(show, "needle") {
				t.Fatalf("%v %s: %s", args, id, show)
			}
		}
	}
	if output := call("usage", "rebuild"); !strings.Contains(output, "usage_source_rebuild_failed") {
		t.Fatalf("usage rebuild %s", output)
	}
}

type eventWriter func([]byte)

func (write eventWriter) Write(line []byte) (int, error) {
	write(line)
	return len(line), nil
}

// A run reads sources below a linked root, and a source that was away when the
// run started binds only what the run recorded.
func TestRunBindsSourcesOfLinkedRootAndReturningSource(t *testing.T) {
	const line = `{"type":"event_msg","timestamp":%q,"payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":%d,"output_tokens":1}}}}` + "\n"
	ctx := context.Background()
	root := t.TempDir()
	state, home, bin, target := filepath.Join(root, "state"), filepath.Join(root, "home"), filepath.Join(root, "bin"), filepath.Join(root, "real")
	for _, dir := range []string{bin, target, filepath.Join(home, ".codex")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(target, filepath.Join(home, ".codex", "sessions")); err != nil {
		t.Fatal(err)
	}
	source, away := filepath.Join(home, ".codex", "sessions", "own.jsonl"), filepath.Join(root, "away.jsonl")
	head := `{"type":"session_meta","payload":{"id":"own"}}` + "\n" + `{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5"}}` + "\n"
	if err := os.WriteFile(source, []byte(head+fmt.Sprintf(line, "2026-10-01T00:00:01Z", 10)), 0600); err != nil {
		t.Fatal(err)
	}
	core, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	created, err := core.CreateProvider(ctx, store.Provider{Name: "synthetic", Endpoint: "https://example.invalid", CredentialRef: "agentdeck:test", Multiplier: "1", Clients: []store.ClientMapping{{Client: "codex"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := core.RecordSelection(ctx, store.Selection{ProviderID: created.ID, Client: "codex", MultiplierSnapshot: "1", SelectedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	oldHome, oldProcesses := userHomeDir, runClientProcesses
	userHomeDir = func() (string, error) { return home, nil }
	runClientProcesses = func(string) ([]int, error) { return nil, nil }
	t.Cleanup(func() { userHomeDir, runClientProcesses = oldHome, oldProcesses })
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	call := func(args ...string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if exit := execute(append([]string{"--state-dir", state, "--format", "json"}, args...), bytes.NewReader(nil), &stdout, &stderr); exit != 0 {
			t.Fatalf("%v exit=%d %s%s", args, exit, stdout.String(), stderr.String())
		}
		waitForBackgroundScan(t, state)
	}
	call("usage", "scan")
	if err := os.Rename(source, away); err != nil {
		t.Fatal(err)
	}
	tail := fmt.Sprintf(line, "2026-10-01T00:00:02Z", 90) + fmt.Sprintf(line, time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano), 20)
	script := fmt.Sprintf("#!/bin/sh\nmv '%s' '%s'\ncat >> '%s' <<'EOF'\n%sEOF\n", away, source, source, tail)
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	call("run", "codex", "--", "synthetic")
	var exact, bound int
	if err := core.DB.QueryRow(`SELECT (SELECT exact FROM usage_runs),(SELECT COALESCE(sum(e.input_tokens),0) FROM usage_run_bindings b JOIN usage_events e USING(event_key))`).Scan(&exact, &bound); err != nil || exact != 1 || bound != 20 {
		t.Fatalf("exact=%d bound=%d err=%v", exact, bound, err)
	}
}
