package main

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// A Guardian subtotal with an unproven model keeps every group, the status
// line and the exit key at the smallest terminal; only the legend and
// advisory lines give way.
func TestCodexSessionTreeViewerTokensKeepGuardianAndHelpAtTheSmallestTerminal(t *testing.T) {
	lab := newTreeLab(t)
	requester, _ := guardianPair()
	lab.write(t, requester)
	lab.scan(t)
	state := newScopedSessionBrowserState(lab.browserPage(t, "work"))
	node, ok := state.forest.nodes[codexKey(treeP)]
	if !ok {
		t.Fatal("the requester is not a browsable root")
	}
	ctx := context.Background()
	viewer := newSessionViewerState(withSessionTreeOverview(newSessionViewerLoad(ctx, nil, node.meta, lab.usageService(t)), state.forest.facts(codexKey(treeP))))
	viewer.section = viewerTokens
	if err := viewer.refresh(ctx); err != nil {
		t.Fatal(err)
	}
	for _, size := range [][2]int{{48, 10}, {80, 24}, {120, 40}} {
		var out bytes.Buffer
		if err := renderSessionViewer(&out, size[0], size[1], viewer); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimRight(strings.TrimPrefix(out.String(), "\x1b[H\x1b[2J"), "\n"), "\n")
		text := strings.Join(lines, "\n")
		if len(lines) > size[1] {
			t.Fatalf("%dx%d frame has %d rows:\n%s", size[0], size[1], len(lines), text)
		}
		for _, line := range lines {
			if statsVisibleWidth(line) > size[0] {
				t.Fatalf("%dx%d row %q is %d cells", size[0], size[1], line, statsVisibleWidth(line))
			}
		}
		for _, want := range []string{"[TOKENS]", "SELF", "DESCENDANTS", "GUARDIAN", "TOTAL", "q/esc back"} {
			if !strings.Contains(text, want) {
				t.Fatalf("%dx%d frame lacks %q:\n%s", size[0], size[1], want, text)
			}
		}
		if size[1] >= 24 && !strings.Contains(text, sessionViewerTokenLegend) {
			t.Fatalf("%dx%d frame has room for the legend:\n%s", size[0], size[1], text)
		}
	}
}

// Synthetic values a real rollout carries and no aggregate surface may print.
const (
	privacySourcePath = "/synthetic-private/sources/rollout-source-marker-0007.jsonl"
	privacyResponseID = "resp-privacy-marker-9f31"
	privacyAccountID  = "acct-privacy-marker-4c72"
	privacyEmail      = "privacy.marker@example.invalid"
	privacyBody       = "BODY-PRIVACY-MARKER-5d18"
)

// Nothing a session owns beyond its totals reaches the aggregate surfaces:
// response IDs, turn IDs, rollout paths, account identity and prompt text stay
// in the rollout. The values are injected into every rollout, then every
// output of the tree commands, diagnostics and scan reports included, is
// searched for them while the safe fields are shown to be there.
func TestCodexSessionTreePrivacy(t *testing.T) {
	lab := newTreeLab(t)
	private := map[string]any{"rollout_path": privacySourcePath, "account_id": privacyAccountID, "user_email": privacyEmail}
	requester, executor := guardianPair()
	nodes := append([]treeNode{requester}, treeBasic()[1:]...)
	for _, node := range nodes {
		node.private = private
		node.texts = append(slices.Clone(node.texts), privacyBody+" "+node.role)
		if node.id == treeC {
			node.calls = append(slices.Clone(node.calls), treeCall{response: privacyResponseID, at: "2026-11-12T03:01:20Z", input: 7, output: 1})
		}
		lab.write(t, node)
	}
	lab.scan(t)
	// Replacing the grandchild file retains resp-g1. Input is 100 + 50 + 7 + 30 + 100.
	writeGuardianExecution(t, lab, executor)
	lab.scan(t)

	forbidden := []string{privacySourcePath, "rollout_path", privacyResponseID, privacyAccountID, privacyEmail, privacyBody,
		"resp-", "response_id", "turn-", "execution-turn", "rollout-", "synthetic-private", lab.home, "ledger "}
	check := func(label, text string) {
		t.Helper()
		for _, bad := range forbidden {
			if strings.Contains(text, bad) {
				t.Errorf("%s leaks %q:\n%s", label, bad, text)
			}
		}
	}
	mustShow := func(label, text string, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("%s lost the safe field %q:\n%s", label, want, text)
			}
		}
	}
	// `session show` also prints the session's own approved documents and its
	// source path: that view is the session itself, so only what the tokens
	// option adds is held to the rule, in text from the TOKENS block on and in
	// JSON for everything but those two members.
	tokensText := func(text string) string {
		_, rest, found := strings.Cut(text, "\nTOKENS\n")
		if !found {
			t.Errorf("session show text has no TOKENS block:\n%s", text)
		}
		return rest
	}
	tokensJSON := func(text string) string {
		var envelope map[string]any
		if err := json.Unmarshal([]byte(text), &envelope); err != nil {
			t.Fatalf("%v\n%s", err, text)
		}
		data, _ := envelope["data"].(map[string]any)
		delete(data, "documents")
		delete(data, "source_path")
		encoded, err := json.Marshal(envelope)
		if err != nil {
			t.Fatal(err)
		}
		return string(encoded)
	}
	for _, tc := range []struct {
		label  string
		args   []string
		narrow func(string) string
		safe   []string
	}{
		{"usage sessions text", []string{"--no-color", "usage", "sessions"}, nil, []string{treeP, treeC, treeG, "Spawn", "Guardian", "DESCENDANTS", "TOTAL", "INPUT 287"}},
		{"usage sessions json", []string{"--format", "json", "usage", "sessions"}, nil, []string{`"session_id":"` + treeP + `"`, `"role":"spawn"`, `"role":"guardian"`, `"root_session_id":"` + treeP + `"`, `"session_tree"`, `"input_tokens":57`}},
		{"session show text", []string{"--no-color", "session", "show", treeP, "--client", "codex", "--tokens"}, tokensText, []string{"SELF", "DESCENDANTS", "TOTAL", "input 100"}},
		{"session show json", []string{"--format", "json", "session", "show", treeP, "--client", "codex", "--tokens"}, tokensJSON, []string{`"root_session_id":"` + treeP + `"`, `"descendants"`, `"input_tokens":100`}},
		{"session show child text", []string{"--no-color", "session", "show", treeC, "--client", "codex", "--tokens"}, tokensText, []string{"SELF", "TOTAL", "input 57"}},
		{"session show child json", []string{"--format", "json", "session", "show", treeC, "--client", "codex", "--tokens"}, tokensJSON, []string{`"parent_session_id":"` + treeP + `"`, `"role":"spawn"`, `"input_tokens":57`}},
		{"usage diagnose text", []string{"--no-color", "usage", "diagnose"}, nil, nil},
		{"usage diagnose json", []string{"--format", "json", "usage", "diagnose"}, nil, nil},
	} {
		result := lab.run(t, tc.args...)
		if result.exit != 0 {
			t.Fatalf("%s: %#v", tc.label, result)
		}
		text := result.stdout
		if tc.narrow != nil {
			text = tc.narrow(text)
		}
		check(tc.label+" stdout", text)
		check(tc.label+" stderr", result.stderr)
		mustShow(tc.label, text, tc.safe...)
	}
	// Every other command the lab ran, the scans and their diagnostics
	// included, prints none of it either. The `session show` views are judged
	// above, narrowed to what they add.
	for _, text := range lab.outputs {
		command, _, _ := strings.Cut(text, "\n")
		if !strings.Contains(command, "session show ") {
			check("command output", text)
		}
	}
}

// When the notices and the four groups do not all fit, the legend gives way
// first: every group, the pricing warning and the way out stay.
func TestCodexSessionTreeViewerTokensDropTheLegendBeforeAnyGroup(t *testing.T) {
	page := sessionViewerPage{
		Warning: "unattributed attribution", TreeSummary: true, Partial: true,
		Summary: []string{
			sessionTreeLinksCopy,
			sessionViewerTokenLegend,
			"SELF         I 100  C 40  O 20  <$0.01",
			"DESCENDANTS  I   0  C  0  O  0  USD 0.00",
			"GUARDIAN     I 100  C 10  O 10  Unavailable",
			"TOTAL        I 200  C 50  O 30  ≈<$0.01",
		},
	}
	viewer := newSessionViewerState(func(context.Context, sessionViewerSection, int, int) (sessionViewerPage, error) { return page, nil })
	viewer.section = viewerTokens
	if err := viewer.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		width, height int
		legend        bool
	}{{48, 10, false}, {80, 24, true}} {
		var out bytes.Buffer
		if err := renderSessionViewer(&out, tc.width, tc.height, viewer); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimRight(strings.TrimPrefix(out.String(), "\x1b[H\x1b[2J"), "\n"), "\n")
		text := strings.Join(lines, "\n")
		if len(lines) > tc.height {
			t.Fatalf("%dx%d frame has %d rows:\n%s", tc.width, tc.height, len(lines), text)
		}
		for _, want := range []string{"PARTIAL: Some session links", "WARNING · unattributed", "SELF", "DESCENDANTS", "GUARDIAN", "TOTAL", "q/esc back"} {
			if !strings.Contains(text, want) {
				t.Fatalf("%dx%d frame lacks %q:\n%s", tc.width, tc.height, want, text)
			}
		}
		if got := strings.Contains(text, sessionViewerTokenLegend); got != tc.legend {
			t.Fatalf("%dx%d legend shown = %v, want %v:\n%s", tc.width, tc.height, got, tc.legend, text)
		}
	}
}
