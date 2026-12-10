package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/extension"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/scanruntime"
	"github.com/kitdine/agent-deck/internal/sessionorigin"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

func seedAntigravityObservation(t *testing.T, home, id string) (nativePath string) {
	t.Helper()
	roots := fixture.Roots(t, home)
	db := fixture.Summary(t, roots[1], false)
	fixture.Row(t, db, id, "", "")
	fixture.Row(t, db, id+"-child", "", "")
	if _, err := db.Exec(`UPDATE conversation_summaries SET parent_conversation_id=?, nesting_depth=1 WHERE conversation_id=?`, id, id+"-child"); err != nil {
		t.Fatal(err)
	}
	// The App's verified source does not exist at the index's logical CLI path.
	log := fixture.Planner(1, 10, `,"text":"FauxApprovedNativeText","thinking":"FauxPrivateThought","tool_calls":[{"id":"read","name":"read_file","status":"completed"}]`) +
		fixture.Planner(2, 20, `,"text":"FauxSecondNativeText"`)
	nativePath = fixture.Log(t, roots[1], id, platform.AntigravityPrimaryLog, log)
	writeCohortFile(t, filepath.Join(home, ".gemini", "config", "mcp_config.json"),
		`{"mcpServers":{"native-fixture":{"command":"FauxPrivateCommand","env":{"SECRET":"FauxPrivateExtensionValue"}}}}`)
	writeCohortFile(t, filepath.Join(roots[0], "settings.json"), `{"modelProvider":"gemini"}`)
	return nativePath
}

func TestAntigravityObservationCommandsUseIndexedSources(t *testing.T) {
	home, state := watchOriginFixture(t)
	t.Chdir(t.TempDir())
	const id = "native-observation"
	path := seedAntigravityObservation(t, home, id)
	writeCohortFile(t, filepath.Join(home, ".codex", "sessions", "collision.jsonl"),
		`{"timestamp":"2026-11-20T08:00:00Z","type":"session_meta","payload":{"id":"native-observation"}}`+"\n"+
			`{"timestamp":"2026-11-20T08:00:00Z","type":"visible_user_prompt","session_id":"native-observation","payload":{"text":"FauxCodexCollision"}}`+"\n")
	noExecution := stubAntigravityExecutable(t)
	runJSON := func(target any, args ...string) []byte {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if exit := execute(append([]string{"--state-dir", state, "--format", "json"}, args...), bytes.NewReader(nil), &stdout, &stderr); exit != 0 {
			t.Fatalf("%v: exit %d stdout=%s stderr=%s", args, exit, &stdout, &stderr)
		}
		if args[0] == "scan" || len(args) >= 2 && args[0] == "usage" && args[1] == "signals" {
			// The client can return a publication while the standalone test
			// scanner still owns the final checkpoint. Serialize fixture commands.
			release, err := scanruntime.AcquireMaintenance(t.Context(), state, 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			if err := release(); err != nil {
				t.Fatal(err)
			}
		}
		var envelope struct {
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
			t.Fatalf("%v: decode: %v", args, err)
		}
		if target != nil {
			if err := json.Unmarshal(envelope.Data, target); err != nil {
				t.Fatalf("%v: decode data: %v", args, err)
			}
		}
		for _, private := range []string{"FauxPrivateThought", "FauxPrivateCommand", "FauxPrivateExtensionValue", "FauxPreviewPrivate"} {
			if bytes.Contains(stdout.Bytes(), []byte(private)) || bytes.Contains(stderr.Bytes(), []byte(private)) {
				t.Fatalf("%v exposed private fixture content", args)
			}
		}
		return stdout.Bytes()
	}

	runJSON(nil, "scan")
	var list struct {
		Sessions []struct {
			Client string `json:"client"`
		} `json:"sessions"`
		Pagination map[string]struct {
			Total   int  `json:"total"`
			HasMore bool `json:"has_more"`
		} `json:"pagination"`
	}
	runJSON(&list, "session", "list", "--client", "antigravity", "--session-scope", "work", "--limit", "1")
	if len(list.Sessions) != 1 || list.Sessions[0].Client != "antigravity" || list.Pagination["sessions"].Total != 2 ||
		!list.Pagination["sessions"].HasMore {
		t.Fatalf("scoped page = %+v", list)
	}
	if search := runJSON(nil, "session", "search", "FauxApprovedNativeText", "--client", "antigravity", "--session-scope", "work"); !bytes.Contains(search, []byte("FauxApprovedNativeText")) {
		t.Fatalf("approved visible content missing: %s", search)
	}
	var stdout, stderr bytes.Buffer
	if exit := execute([]string{"--state-dir", state, "session", "show", id}, nil, &stdout, &stderr); exit != 2 ||
		stderr.String() != "session id is ambiguous; use --client\n" || stdout.Len() != 0 {
		t.Fatalf("ambiguous session: exit %d stdout=%s stderr=%s", exit, &stdout, &stderr)
	}
	var show sessionShowPage
	runJSON(&show, "session", "show", id, "--client", "antigravity", "--tokens", "--limit", "1")
	if show.Client != "antigravity" || show.Usage == nil || len(show.Invocations) != 1 || show.Pagination["invocations"].Total != 2 || show.SourceStale {
		t.Fatalf("native token page = %+v", show)
	}
	pricing := show.Invocations[0].Pricing
	if pricing == nil || pricing.ObservedModel != "gemini-4-carbon-high" || pricing.PricedModel != "gemini-4-carbon" ||
		pricing.Subscription == nil || pricing.Subscription.Channel != "personal_subscription" || pricing.Attribution != "exact" {
		t.Fatalf("native pricing = %+v", pricing)
	}

	var stats usage.StatsReport
	runJSON(&stats, "usage", "stats", "--client", "antigravity", "--period", "all", "--no-scan")
	if len(stats.Models) != 1 || stats.Models[0].LogicalInputTokens != 44 || stats.Models[0].Tokens != 50 || stats.Models[0].CachedReadTokens != 14 {
		t.Fatalf("native usage stats = %+v", stats.Models)
	}
	if child := runJSON(nil, "session", "classify", id+"-child", "--client", "antigravity"); !bytes.Contains(child, []byte(sessionorigin.ReasonTaskChildUnconfirmed)) {
		t.Fatalf("child without proven purpose = %s", child)
	}
	runJSON(nil, "session", "classify", id, "--client", "antigravity", "--set", "auxiliary", "--expected-revision", "0", "--request-id", "agy-fixture-set")
	if receipt := runJSON(nil, "session", "classify", "--request", "agy-fixture-set"); !bytes.Contains(receipt, []byte(`"revision":1`)) {
		t.Fatalf("receipt = %s", receipt)
	}
	var work, all usage.SignalReport
	runJSON(&work, "usage", "signals", "--client", "antigravity", "--period", "all", "--session-scope", "work")
	runJSON(&all, "usage", "signals", "--client", "antigravity", "--period", "all", "--session-scope", "all")
	if work.Tooling != nil && work.Tooling.Calls != 0 || all.Tooling == nil || all.Tooling.Calls != 1 {
		t.Fatalf("override failed to select signals, work=%+v all=%+v", work.Tooling, all.Tooling)
	}

	runJSON(nil, "extension", "scan")
	var inventory []extension.DTO
	runJSON(&inventory, "extension", "list", "--client", "antigravity", "--kind", "mcp")
	const extensionID = "antigravity:mcp:user:native-fixture"
	if len(inventory) != 1 || inventory[0].ID != extensionID || !slices.Equal(inventory[0].Capabilities, []string{extension.ReadOnlyCapability}) {
		t.Fatalf("native inventory = %+v", inventory)
	}
	runJSON(nil, "extension", "show", extensionID)
	runJSON(nil, "extension", "doctor")

	runJSON(nil, "session", "exclude", "--kind", "client", "--value", "antigravity")
	var excluded []json.RawMessage
	runJSON(&excluded, "session", "list", "--client", "antigravity", "--session-scope", "all")
	var after usage.StatsReport
	runJSON(&after, "usage", "stats", "--client", "antigravity", "--period", "all", "--no-scan")
	if len(excluded) != 0 || !reflect.DeepEqual(after.Totals, stats.Totals) {
		t.Fatalf("index exclusion changed usage: listed=%v before=%+v after=%+v", excluded, stats.Totals, after.Totals)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("exclude changed native source: %v", err)
	}
	noExecution()
}

func TestAntigravityDelegatedTaskWithoutPurposeStaysInWork(t *testing.T) {
	home, state := watchOriginFixture(t)
	t.Chdir(t.TempDir())
	root := fixture.Roots(t, home)[0]
	db := fixture.Summary(t, root, true)
	fixture.Row(t, db, "parent", "", "")
	fixture.Row(t, db, "child", "", "")
	if _, err := db.Exec(`UPDATE conversation_summaries SET parent_conversation_id='parent', nesting_depth=1 WHERE conversation_id='child'`); err != nil {
		t.Fatal(err)
	}
	// The native invocation and completion identify the child. A system SDK
	// message starting that child establishes how it was started, not its purpose.
	fixture.Log(t, root, "parent", platform.AntigravityPrimaryLog,
		fixture.Planner(4, 12, `,"source":"MODEL","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"TypeName":"self","Role":"worker","Prompt":"FauxPrivateDelegationPrompt"}}]`)+
			`{"type":"GENERIC","source":"MODEL","status":"DONE","step_index":5,"created_at":"2026-11-20T08:00:01Z","content":"Created worker: {\"conversationId\":\"child\",\"logAbsoluteUri\":\"file:///synthetic/child\",\"workspaceUris\":[]}"}`+"\n")
	fixture.Log(t, root, "child", platform.AntigravityPrimaryLog,
		`{"type":"EPHEMERAL_MESSAGE","source":"SYSTEM_SDK","status":"DONE","step_index":0,"created_at":"2026-11-20T08:00:01Z","content":"FauxPrivateDelegationPrompt"}`+"\n"+
			fixture.Planner(1, 9, `,"text":"FauxVisibleChildAnswer"`))
	var stdout, stderr bytes.Buffer
	if exit := execute([]string{"--state-dir", state, "scan"}, nil, &stdout, &stderr); exit != 0 {
		t.Fatalf("scan: exit %d stdout=%s stderr=%s", exit, &stdout, &stderr)
	}
	stdout.Reset()
	stderr.Reset()
	if exit := execute([]string{"--state-dir", state, "--format", "json", "session", "classify", "child", "--client", "antigravity"}, nil, &stdout, &stderr); exit != 0 ||
		!bytes.Contains(stdout.Bytes(), []byte(sessionorigin.ReasonTaskChildUnconfirmed)) {
		t.Fatalf("classification: exit %d stdout=%s stderr=%s", exit, &stdout, &stderr)
	}
	stdout.Reset()
	stderr.Reset()
	if exit := execute([]string{"--state-dir", state, "--format", "json", "session", "search", "FauxVisibleChildAnswer", "--client", "antigravity", "--session-scope", "work"}, nil, &stdout, &stderr); exit != 0 ||
		!bytes.Contains(stdout.Bytes(), []byte("FauxVisibleChildAnswer")) || bytes.Contains(stdout.Bytes(), []byte("FauxPrivateDelegationPrompt")) {
		t.Fatalf("work search: exit %d stdout=%s stderr=%s", exit, &stdout, &stderr)
	}
}

func stubAntigravityExecutable(t *testing.T) func() {
	t.Helper()
	dir := t.TempDir()
	marker := filepath.Join(dir, "executed")
	t.Setenv("AGENTDECK_AGY_TEST_EXEC_MARKER", marker)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(dir, "agy"), []byte("#!/bin/sh\n: > \"$AGENTDECK_AGY_TEST_EXEC_MARKER\"\nexit 91\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Antigravity was executed or its marker is unavailable: %v", err)
		}
	}
}

func TestAntigravityRuntimeAndProviderCommandsRejectBeforeEffects(t *testing.T) {
	home, state := watchOriginFixture(t)
	t.Chdir(t.TempDir())
	noExecution := stubAntigravityExecutable(t)
	codexPath := filepath.Join(home, ".codex", "config.toml")
	claudePath := filepath.Join(home, ".claude", "settings.json")
	nativeHooks := filepath.Join(home, ".gemini", "antigravity-cli", "hooks.json")
	files := map[string]string{codexPath: "model = 'fake'\n", claudePath: "{}\n", nativeHooks: "{\"fixture\":true}\n"}
	for path, data := range files {
		writeCohortFile(t, path, data)
	}
	runCommand := func(jsonFormat bool, stdin string, args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		base := []string{"--state-dir", state}
		if jsonFormat {
			base = append(base, "--format", "json")
		}
		exit := execute(append(base, args...), strings.NewReader(stdin), &out, &errOut)
		return exit, out.String(), errOut.String()
	}
	if exit, _, stderr := runCommand(true, "fake-guard-key\n", "provider", "add", "guard", "--endpoint", "https://example.invalid", "--clients", "codex"); exit != 0 {
		t.Fatalf("fixture provider: %s", stderr)
	}
	counts := func() [3]int {
		t.Helper()
		db, err := store.OpenReadOnly(t.Context(), state)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		var result [3]int
		if err := db.DB.QueryRow(`SELECT (SELECT count(*) FROM providers),(SELECT count(*) FROM provider_credentials),
(SELECT count(*) FROM provider_selections)`).Scan(&result[0], &result[1], &result[2]); err != nil {
			t.Fatal(err)
		}
		return result
	}
	before := counts()
	const badClient = `invalid client "antigravity"`
	cases := []struct {
		args     []string
		err      string
		textOnly bool
	}{
		{[]string{"provider", "add", "rejected", "--endpoint", "https://example.invalid", "--clients", "codex,antigravity"}, badClient, false},
		{[]string{"provider", "update", "guard", "--clients", "codex,antigravity"}, badClient, false},
		{[]string{"provider", "use", "guard", "--client", "antigravity"}, "invalid_provider: client", false},
		{[]string{"credential", "add", "guard", "--credential", "rejected", "--endpoint", "https://example.invalid", "--clients", "codex,antigravity"}, badClient, false},
		{[]string{"credential", "update", "guard", "--clients", "codex,antigravity"}, badClient, false},
		{[]string{"credential", "list", "--client", "antigravity"}, badClient, false},
		{[]string{"run", "antigravity", "--"}, "usage: agentdeck run <codex|claude> -- <client arguments>", false},
		{[]string{"shell", "env", "antigravity"}, `unsupported client "antigravity"`, false},
		{[]string{"usage", "hook", "setup", "--client", "antigravity"}, "usage hook client must be codex, claude, or all", false},
		{[]string{"usage", "hook", "status", "--client", "antigravity"}, "usage hook client must be codex, claude, or all", false},
		{[]string{"usage", "hook", "remove", "--client", "antigravity"}, "usage hook client must be codex, claude, or all", false},
		{[]string{"usage", "hook", "event", "antigravity"}, "usage hook client must be codex, claude, or all", true},
		{[]string{"usage", "hook", "event", "all"}, "usage hook event requires codex or claude client", true},
	}
	for _, test := range cases {
		t.Run(strings.Join(test.args[:2], "_"), func(t *testing.T) {
			exit, stdout, stderr := runCommand(false, "fake-rejected-key\n", test.args...)
			if exit != 2 || stdout != "" || stderr != test.err+"\n" {
				t.Fatalf("%v text exit %d, stdout %q stderr %q", test.args, exit, stdout, stderr)
			}
			if test.textOnly {
				return
			}
			exit, stdout, stderr = runCommand(true, "fake-rejected-key\n", test.args...)
			var envelope struct {
				Error struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if exit != 2 || stdout != "" || json.Unmarshal([]byte(stderr), &envelope) != nil ||
				envelope.Error.Code != "invalid_argument" || envelope.Error.Message != test.err {
				t.Fatalf("%v JSON exit %d, stdout %q stderr %q", test.args, exit, stdout, stderr)
			}
		})
	}
	if after := counts(); before != after {
		t.Fatalf("rejected commands changed provider state: %v → %v", before, after)
	}
	assertFile := func(path, want string) {
		t.Helper()
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatalf("client fixture modified: %s, %v", filepath.Base(path), err)
		}
	}
	for path, data := range files {
		assertFile(path, data)
	}
	for _, operation := range []string{"setup", "status", "remove"} {
		exit, stdout, stderr := runCommand(true, "", "usage", "hook", operation, "--client", "all")
		if exit != 0 || !strings.Contains(stdout, "\"codex\"") || !strings.Contains(stdout, "\"claude\"") || strings.Contains(stdout, "\"antigravity\"") {
			t.Fatalf("hook %s all: exit %d stdout %s stderr %s", operation, exit, stdout, stderr)
		}
		assertFile(nativeHooks, files[nativeHooks])
	}
	noExecution()
}
