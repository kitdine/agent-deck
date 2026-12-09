package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/scanruntime"
	"github.com/kitdine/agent-deck/internal/sessionorigin"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// seedCodexTreeSource commits the source-cursor witness a current Codex scan
// leaves beside a session: its owner, role and verified parent. Usage rows
// seeded without it are legacy rows whose tree is not yet proven.
func seedCodexTreeSource(t *testing.T, database *store.Store, id, role, parent string) {
	t.Helper()
	meta := map[string]string{"owner": id, "role": role}
	if parent != "" {
		meta["parent"] = parent
	}
	cursor, err := json.Marshal(map[string]any{"rollout": map[string]any{"meta": meta}})
	if err != nil {
		t.Fatal(err)
	}
	path := "fixture-tree/" + id
	if _, err := database.Exec(context.Background(), `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,turn_id,parser_version)
VALUES(?,?,0,0,'',?,?,?)`, path, path, id, fmt.Sprintf("codex-signal-cursor:%s", cursor), usage.ParserVersion); err != nil {
		t.Fatal(err)
	}
}

// Synthetic Codex thread IDs. Real rollouts are replaced by the same record
// shapes a current Codex writes; nothing here reads any real state.
const (
	treeP = "8199b283-4635-4e6a-acb0-be35e3af2601"
	treeC = "8199b283-4635-4e6a-acb0-be35e3af2602"
	treeG = "8199b283-4635-4e6a-acb0-be35e3af2603"
	treeR = "8199b283-4635-4e6a-acb0-be35e3af2604"
	treeF = "8199b283-4635-4e6a-acb0-be35e3af2605"
)

// treeLab is an isolated home and state directory the real commands run on.
type treeLab struct {
	home, state string
	lastScan    time.Time
	// outputs keeps what every command run through the lab printed, the
	// stderr diagnostics of scans included.
	outputs []string
}

func newTreeLab(t *testing.T) *treeLab {
	t.Helper()
	useUTCDisplayClock(t)
	home := t.TempDir()
	previous := userHomeDir
	userHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { userHomeDir = previous })
	state := filepath.Join(t.TempDir(), "state")
	waitForDetachedScanCleanup(t, state)
	return &treeLab{home: home, state: state}
}

// treeCall is one priced response of a node.
type treeCall struct {
	response, at    string
	input, cached   int64
	output          int64
	model           string
	guardianRequest bool // a parent-side record, with no execution evidence
}

// treeNode describes one Codex rollout. root is the tree's root thread ID.
type treeNode struct {
	id, role, parent, root string
	started                string
	texts                  []string
	calls                  []treeCall
	// private fields are written into the rollout's session metadata and into
	// every usage record, where a real Codex keeps account and path details.
	private map[string]any
}

func treeLine(t *testing.T, at, kind string, payload map[string]any) string {
	t.Helper()
	encoded, err := json.Marshal(map[string]any{"timestamp": at, "type": kind, "payload": payload})
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func treeUsageTokens(input, cached, output int64) map[string]any {
	return map[string]any{"input_tokens": input, "cached_input_tokens": cached, "output_tokens": output,
		"cache_write_input_tokens": 0, "reasoning_output_tokens": 0, "total_tokens": input + output}
}

func (n treeNode) lines(t *testing.T) []string {
	t.Helper()
	root := n.root
	if root == "" {
		root = n.id
	}
	meta := map[string]any{"id": n.id, "session_id": root, "timestamp": n.started, "cli_version": "0.220.0", "cwd": "/project"}
	for key, value := range n.private {
		meta[key] = value
	}
	switch n.role {
	case "spawn":
		meta["source"] = map[string]any{"subagent": map[string]any{"thread_spawn": map[string]any{"parent_thread_id": n.parent}}}
	case "guardian":
		meta["parent_thread_id"], meta["thread_source"] = n.parent, "guardian_review"
		meta["source"] = map[string]any{"subagent": map[string]any{"other": "guardian"}}
	case "review":
		meta["parent_thread_id"] = n.parent
		meta["source"] = map[string]any{"subagent": "review"}
	}
	turn := "turn-" + n.id
	out := []string{treeLine(t, n.started, "session_meta", meta),
		treeLine(t, n.started, "turn_context", map[string]any{"turn_id": turn, "root_turn_id": turn, "model": "gpt-5.4"})}
	for index, text := range n.texts {
		at := n.started
		if index < len(n.calls) {
			at = n.calls[index].at
		}
		out = append(out, treeLine(t, at, "response_item", map[string]any{"type": "message", "role": "user",
			"content": []map[string]any{{"type": "input_text", "text": text}}}))
	}
	for _, call := range n.calls {
		model := call.model
		if model == "" {
			model = "gpt-5.4"
		}
		if call.guardianRequest {
			out = append(out, treeLine(t, call.at, "event_msg", map[string]any{"type": "raw_response_completed", "response_id": call.response,
				"guardian":    map[string]any{"parent_turn_id": turn, "model": call.model, "incomplete_error": true},
				"token_usage": treeUsageTokens(call.input, call.cached, call.output)}))
			continue
		}
		record := map[string]any{"thread_id": n.id, "session_id": root, "turn_id": turn,
			"root_turn_id": turn, "response_id": call.response, "model": model, "usage": treeUsageTokens(call.input, call.cached, call.output)}
		for key, value := range n.private {
			record[key] = value
		}
		out = append(out, treeLine(t, call.at, "token_usage_record", record))
	}
	return out
}

// write stores the rollout where Codex keeps live sessions.
func (l *treeLab) write(t *testing.T, node treeNode) {
	t.Helper()
	l.settle()
	day := node.started[:10]
	path := filepath.Join(l.home, ".codex", "sessions", strings.ReplaceAll(day, "-", "/"),
		"rollout-"+strings.ReplaceAll(node.started[:19], ":", "-")+"-"+node.id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(node.lines(t), "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

type treeResult struct {
	exit           int
	stdout, stderr string
}

func (l *treeLab) run(t *testing.T, args ...string) treeResult {
	t.Helper()
	var stdout, stderr bytes.Buffer
	exit := execute(append([]string{"--state-dir", l.state}, args...), bytes.NewReader(nil), &stdout, &stderr)
	l.outputs = append(l.outputs, strings.Join(args, " ")+"\n"+stdout.String()+"\n"+stderr.String())
	return treeResult{exit: exit, stdout: stdout.String(), stderr: stderr.String()}
}

// json runs a command expecting success and returns its decoded envelope.
func (l *treeLab) json(t *testing.T, args ...string) map[string]any {
	t.Helper()
	result := l.run(t, append([]string{"--format", "json"}, args...)...)
	if result.exit != 0 {
		t.Fatalf("%v: exit %d stdout=%q stderr=%q", args, result.exit, result.stdout, result.stderr)
	}
	var envelope map[string]any
	if err := json.Unmarshal([]byte(result.stdout), &envelope); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, result.stdout)
	}
	return envelope
}

// text runs a command expecting success and returns its plain stdout.
func (l *treeLab) text(t *testing.T, args ...string) string {
	t.Helper()
	result := l.run(t, args...)
	if result.exit != 0 {
		t.Fatalf("%v: exit %d stdout=%q stderr=%q", args, result.exit, result.stdout, result.stderr)
	}
	return result.stdout
}

// scan publishes the usage ledger and the session index. The two explicit
// scans read the home again, where the combined `scan` may reuse the file
// inventory of a scan that ran moments earlier. The second scan returns while
// the detached worker still finishes its round, so the scan ends by waiting
// for that worker: whatever follows sees a state nothing else is writing.
func (l *treeLab) scan(t *testing.T) {
	t.Helper()
	l.json(t, "usage", "scan")
	l.json(t, "session", "scan")
	l.drain(t)
	l.lastScan = time.Now()
}

// drain waits for the detached scan worker of this state to finish.
func (l *treeLab) drain(t *testing.T) {
	t.Helper()
	release, err := scanruntime.AcquireMaintenance(context.Background(), l.state, 10*time.Second)
	if err != nil {
		t.Fatalf("the detached scan worker did not finish: %v", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
}

// settle waits until a file written now lies at least two seconds past the
// last scan's second. One second was measured to be too little: the next scan
// then sometimes did not see the new file (3 of 8 runs), two seconds never
// missed it (8 of 8). Draining the detached worker does not replace the wait:
// with the wait removed and the worker drained, the Guardian-execution case
// failed 3 of 3 runs. That is a property of the source inventory, outside
// this task's scope; the wait only orders the file after the scan's second.
func (l *treeLab) settle() {
	if wait := time.Until(l.lastScan.Truncate(time.Second).Add(2*time.Second + 50*time.Millisecond)); wait > 0 {
		time.Sleep(wait)
	}
}

// titles writes Codex's own thread-name index, where the session index reads
// the titles of Codex sessions.
func (l *treeLab) titles(t *testing.T, names map[string]string) {
	t.Helper()
	var lines []string
	for id, name := range names {
		encoded, err := json.Marshal(map[string]string{"id": id, "thread_name": name})
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, string(encoded))
	}
	path := filepath.Join(l.home, ".codex", "session_index.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// treeBasic is the compatibility fixture: one root and two visible
// descendants, five documents containing "ledger" and three priced calls.
func treeBasic() []treeNode {
	return []treeNode{
		{id: treeP, role: "root", started: "2026-11-12T03:00:00Z",
			texts: []string{"ledger parent first", "ledger parent second"},
			calls: []treeCall{{response: "resp-p1", at: "2026-11-12T03:00:10Z", input: 100, cached: 40, output: 20}}},
		{id: treeC, role: "spawn", parent: treeP, root: treeP, started: "2026-11-12T03:01:00Z",
			texts: []string{"ledger child first", "ledger child second"},
			calls: []treeCall{{response: "resp-c1", at: "2026-11-12T03:01:10Z", input: 50, cached: 10, output: 5}}},
		{id: treeG, role: "guardian", parent: treeP, root: treeP, started: "2026-11-12T03:02:00Z",
			texts: []string{"ledger guardian only"},
			calls: []treeCall{{response: "resp-g1", at: "2026-11-12T03:02:10Z", input: 30, cached: 20, output: 3}}},
	}
}

// seedLegacyUsage adds a ledger row the way a pre-attribution writer left it:
// events with no source cursor, so no role or parent is proven for it.
func (l *treeLab) seedLegacyUsage(t *testing.T, id string, input int64) {
	t.Helper()
	ctx := context.Background()
	core, err := store.Open(ctx, l.state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	if _, err := core.Exec(ctx, `INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES('codex',?,'2026-11-12T01:00:00Z','2026-11-12T01:00:00Z')`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := core.Exec(ctx, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
VALUES('legacy-'||?,'codex',?,'event','2026-11-12T01:00:00Z','gpt-5.4',?,'fixture',0)`, id, id, input); err != nil {
		t.Fatal(err)
	}
}

// A chain below the root deep enough to need the depth label, with long IDs.
const (
	treeD = "8199b283-4635-4e6a-acb0-be35e3af2606"
	treeL = "8199b283-4635-4e6a-acb0-be35e3af2607"
	treeJ = "8199b283-4635-4e6a-acb0-be35e3af2608"
)

// treeDeep is P > C (Spawn) > R (Review) > D (Spawn) > L (Guardian) > J
// (Review), plus an independent root F that was active earlier.
func treeDeep() []treeNode {
	chain := []struct{ id, role, parent string }{
		{treeP, "root", ""}, {treeC, "spawn", treeP}, {treeR, "review", treeC},
		{treeD, "spawn", treeR}, {treeL, "guardian", treeD}, {treeJ, "review", treeL},
	}
	var nodes []treeNode
	for index, link := range chain {
		at := time.Date(2026, 11, 12, 3, index, 0, 0, time.UTC).Format(time.RFC3339)
		later := time.Date(2026, 11, 12, 3, index, 10, 0, time.UTC).Format(time.RFC3339)
		nodes = append(nodes, treeNode{id: link.id, role: link.role, parent: link.parent, root: treeP, started: at,
			texts: []string{"deep " + link.role},
			calls: []treeCall{{response: "resp-deep-" + link.id[len(link.id)-2:], at: later, input: int64(10 * (index + 1)), cached: 1, output: 1}}})
	}
	nodes[0].parent, nodes[0].root = "", treeP
	return append(nodes, treeNode{id: treeF, role: "root", started: "2026-11-12T02:00:00Z", texts: []string{"independent"},
		calls: []treeCall{{response: "resp-f1", at: "2026-11-12T02:00:10Z", input: 60, cached: 20, output: 6}}})
}

// browserSnapshot reads the committed selection exactly as the browser does.
func (l *treeLab) browserSnapshot(t *testing.T, scope string) sessionorigin.Snapshot {
	t.Helper()
	ctx := context.Background()
	sessions, err := store.OpenSessionsReadOnly(ctx, l.state)
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	reader := openSessionSelectionReader(ctx, l.state, sessions)
	defer reader.Close()
	snapshot, err := reader.selectSessions(ctx, sessionorigin.Selection{Scope: scope}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func (l *treeLab) browserPage(t *testing.T, scope string) sessionBrowserPage {
	t.Helper()
	return newSessionBrowserPage(scope, l.browserSnapshot(t, scope))
}

// usageService opens the committed core read-only, as the viewer does.
func (l *treeLab) usageService(t *testing.T) *usage.Service {
	t.Helper()
	core, err := store.OpenReadOnly(context.Background(), l.state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { core.Close() })
	return usage.New(core, l.home)
}
