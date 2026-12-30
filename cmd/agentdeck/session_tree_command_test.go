package main

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// jsonAt walks decoded JSON by object keys and array indexes (as strings).
func jsonAt(t *testing.T, value any, path ...string) any {
	t.Helper()
	for _, step := range path {
		switch typed := value.(type) {
		case map[string]any:
			next, found := typed[step]
			if !found {
				t.Fatalf("missing key %q in %v (path %v)", step, keysOf(typed), path)
			}
			value = next
		case []any:
			index, err := strconv.Atoi(step)
			if err != nil || index >= len(typed) {
				t.Fatalf("index %s out of range %d (path %v)", step, len(typed), path)
			}
			value = typed[index]
		default:
			t.Fatalf("cannot step %q into %T (path %v)", step, value, path)
		}
	}
	return value
}

func keysOf(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	return keys
}

func hasKey(value any, key string) bool {
	m, ok := value.(map[string]any)
	if !ok {
		return false
	}
	_, found := m[key]
	return found
}

// usageRows maps the flat `usage sessions` array by session ID.
func usageRows(t *testing.T, envelope map[string]any) (map[string]map[string]any, []string) {
	t.Helper()
	rows := map[string]map[string]any{}
	var order []string
	for _, item := range jsonAt(t, envelope, "data").([]any) {
		row := item.(map[string]any)
		id := row["session_id"].(string)
		rows[id] = row
		order = append(order, id)
	}
	return rows, order
}

func treeInput(t *testing.T, block any) float64 {
	t.Helper()
	if block == nil {
		t.Fatal("usage block is null")
	}
	return jsonAt(t, block, "tokens", "input_tokens").(float64)
}

func statsAtTreeFixtureTime(t *testing.T, lab *treeLab) map[string]any {
	t.Helper()
	// The tree rollouts are dated November 12. Scope the fixed clock to
	// the relative window so later commands still use their own clocks.
	previous := commandNow
	commandNow = func() time.Time { return time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC) }
	defer func() { commandNow = previous }()
	return lab.json(t, "usage", "stats", "--period", "30d")
}

// The command entries agree on one root with two visible descendants: three
// list rows, five documents of three sessions, and one root everywhere that
// counts sessions of work.
func TestCodexSessionTreeListSearchStatsAndDesktopAgree(t *testing.T) {
	lab := newTreeLab(t)
	for _, node := range treeBasic() {
		lab.write(t, node)
	}
	lab.scan(t)

	type page struct {
		total, shown int
		more         bool
		next         float64
	}
	check := func(label string, envelope map[string]any, set string, want page) {
		t.Helper()
		got := jsonAt(t, envelope, "data", "pagination", set).(map[string]any)
		if got["total"] != float64(want.total) || got["shown"] != float64(want.shown) || got["has_more"] != want.more || got["limit"] != float64(2) {
			t.Fatalf("%s pagination = %v, want %+v", label, got, want)
		}
		next, hasNext := got["next_page"]
		if want.more && (!hasNext || next != want.next) || !want.more && hasNext {
			t.Fatalf("%s next_page = %v (present %v), want %+v", label, next, hasNext, want)
		}
	}
	listPages := []page{{3, 2, true, 2}, {3, 1, false, 0}}
	for index, want := range listPages {
		envelope := lab.json(t, "session", "list", "--session-scope", "work", "--limit", "2", "--page", strconv.Itoa(index+1))
		check("list", envelope, "sessions", want)
		if got := jsonAt(t, envelope, "session_selection", "unknown_count"); got != float64(0) {
			t.Fatalf("list unknown_count = %v", got)
		}
		if shown := len(jsonAt(t, envelope, "data", "sessions").([]any)); shown != want.shown {
			t.Fatalf("list rows = %d, want %d", shown, want.shown)
		}
	}
	searchPages := []page{{5, 2, true, 2}, {5, 2, true, 3}, {5, 1, false, 0}}
	for index, want := range searchPages {
		envelope := lab.json(t, "session", "search", "ledger", "--session-scope", "work", "--limit", "2", "--page", strconv.Itoa(index+1))
		check("search", envelope, "search", want)
		if got := jsonAt(t, envelope, "session_selection", "selected_session_count"); got != float64(3) {
			t.Fatalf("search page %d selected_session_count = %v, want 3 before pagination", index+1, got)
		}
		if shown := len(jsonAt(t, envelope, "data", "documents").([]any)); shown != want.shown {
			t.Fatalf("search rows = %d, want %d", shown, want.shown)
		}
	}

	// The same single root is what the session average and the desktop count.
	stats := statsAtTreeFixtureTime(t, lab)
	totals := jsonAt(t, stats, "data", "totals").(map[string]any)
	if totals["sessions"] != float64(1) || totals["tokens"] != float64(208) || totals["average_tokens_per_session"] != "208.00" {
		t.Fatalf("stats totals = %v", totals)
	}
	rows, _ := usageRows(t, lab.json(t, "usage", "sessions"))
	treeTotal := jsonAt(t, rows[treeP], "session_tree", "total", "pricing", "api_equivalent", "amount")
	if statsAmount := jsonAt(t, totals, "pricing", "api_equivalent", "amount"); statsAmount != treeTotal {
		t.Fatalf("stats amount %v differs from the root's tree total %v", statsAmount, treeTotal)
	}
	desktop := lab.json(t, "desktop", "session-scope", "--scope", "work", "--client", "codex", "--period", "30d", "--as-of", "2026-11-12T23:00:00Z", "--recent-limit", "20")
	if got := jsonAt(t, desktop, "data", "counts", "sessions"); got != float64(1) {
		t.Fatalf("desktop sessions = %v, want the one root", got)
	}
	if recent := jsonAt(t, desktop, "data", "recent").([]any); len(recent) != 1 || jsonAt(t, recent, "0", "session_id") != treeP {
		t.Fatalf("desktop recent = %v", recent)
	}
}

// A window holding only a descendant's usage still counts its verified root
// once, and the root's own outside usage is not added.
func TestCodexSessionTreeStatsCountsTheRootOfDescendantOnlyUsage(t *testing.T) {
	lab := newTreeLab(t)
	nodes := treeBasic()[:2]
	nodes[1].calls = []treeCall{{response: "resp-c1", at: "2026-11-13T03:01:10Z", input: 50, cached: 10, output: 5}}
	nodes[1].started = "2026-11-13T03:01:00Z"
	for _, node := range nodes {
		lab.write(t, node)
	}
	lab.scan(t)
	for _, window := range []struct {
		day, average string
		input        float64
	}{{"2026-11-12", "120.00", 100}, {"2026-11-13", "55.00", 50}} {
		stats := lab.json(t, "usage", "stats", "--from", window.day, "--to", window.day)
		totals := jsonAt(t, stats, "data", "totals").(map[string]any)
		if totals["sessions"] != float64(1) || totals["input_tokens"] != window.input || totals["average_tokens_per_session"] != window.average {
			t.Fatalf("%s totals = %v", window.day, totals)
		}
	}
}

// Keep the November rollouts in the 30-day window and the bundled price
// catalog current for tests that assert the exact report warnings.
const treeReportClock = "2026-12-02T13:00:00Z"

func TestCodexSessionTreeUsageSessionsJSONKeepsFlatRowsAndAddsTheTree(t *testing.T) {
	useCommandClock(t, treeReportClock)
	lab := newTreeLab(t)
	for _, node := range treeBasic() {
		lab.write(t, node)
	}
	lab.scan(t)
	envelope := lab.json(t, "usage", "sessions")
	rows, order := usageRows(t, envelope)
	// The flat order is each row's own first usage, newest first.
	if want := []string{treeG, treeC, treeP}; !reflect.DeepEqual(order, want) {
		t.Fatalf("row order = %v, want %v", order, want)
	}
	if envelope["partial"] != false || len(envelope["warnings"].([]any)) != 0 {
		t.Fatalf("complete tree reported coverage gaps: %v", envelope)
	}
	if envelope["generated_at"] != treeReportClock || jsonAt(t, envelope, "price_catalog", "state") != "current" {
		t.Fatalf("report time = %v, price catalog = %v", envelope["generated_at"], envelope["price_catalog"])
	}
	// The unchanged row fields describe the node's own events.
	for id, want := range map[string]float64{treeP: 100, treeC: 50, treeG: 30} {
		if got := jsonAt(t, rows[id], "tokens", "input_tokens"); got != want {
			t.Fatalf("%s own input = %v, want %v", id, got, want)
		}
		for _, field := range []string{"first_at", "last_at", "warnings", "pricing", "catalog_base_cost", "known_provider_cost", "unpriced_components"} {
			if !hasKey(rows[id], field) {
				t.Fatalf("%s lost the existing %s field", id, field)
			}
		}
	}
	type shape struct {
		role                string
		parent              any
		depth               float64
		children, descended float64
		self, descendants   float64
		total               float64
	}
	for id, want := range map[string]shape{
		treeP: {"root", nil, 0, 2, 2, 100, 80, 180},
		treeC: {"spawn", treeP, 1, 0, 0, 50, 0, 50},
		treeG: {"guardian", treeP, 1, 0, 0, 30, 0, 30},
	} {
		tree := jsonAt(t, rows[id], "session_tree")
		got := shape{jsonAt(t, tree, "role").(string), jsonAt(t, tree, "parent_session_id"), jsonAt(t, tree, "depth").(float64),
			jsonAt(t, tree, "child_count").(float64), jsonAt(t, tree, "descendant_count").(float64),
			treeInput(t, jsonAt(t, tree, "self")), treeInput(t, jsonAt(t, tree, "descendants")), treeInput(t, jsonAt(t, tree, "total"))}
		if got != want {
			t.Fatalf("%s tree = %+v, want %+v", id, got, want)
		}
		if jsonAt(t, tree, "root_session_id") != treeP || jsonAt(t, tree, "coverage") != "complete" ||
			len(jsonAt(t, tree, "warnings").([]any)) != 0 || hasKey(tree, "guardian") {
			t.Fatalf("%s tree = %v", id, tree)
		}
		// Every block carries the full component set and a shared cost.
		for _, block := range []string{"self", "descendants", "total"} {
			for _, field := range []string{"event_count", "tokens", "pricing", "catalog_base_cost", "provider_cost", "known_catalog_base_cost", "known_provider_cost", "unpriced_components", "coverage", "warnings"} {
				if !hasKey(jsonAt(t, tree, block), field) {
					t.Fatalf("%s %s lacks %s", id, block, field)
				}
			}
			pricing := jsonAt(t, tree, block, "pricing")
			if !reflect.DeepEqual(jsonAt(t, pricing, "cost"), jsonAt(t, pricing, "api_equivalent")) {
				t.Fatalf("%s %s cost differs from api_equivalent", id, block)
			}
		}
	}
	// The scope is the root's: Work for the whole tree, Guardian included.
	for id := range rows {
		if got := jsonAt(t, rows[id], "session_tree", "scope"); got != "work" {
			t.Fatalf("%s scope = %v", id, got)
		}
	}
	// Totals are reproducible from the same batch.
	var own float64
	for _, id := range []string{treeP, treeC, treeG} {
		own += jsonAt(t, rows[id], "tokens", "input_tokens").(float64)
	}
	if got := treeInput(t, jsonAt(t, rows[treeP], "session_tree", "total")); got != own {
		t.Fatalf("root total %v differs from the sum of own events %v", got, own)
	}
}

func TestCodexSessionTreeUsageSessionsTextGroupsTheTreeAtNarrowAndWideWidths(t *testing.T) {
	lab := newTreeLab(t)
	for _, node := range treeBasic() {
		lab.write(t, node)
	}
	lab.scan(t)
	for _, columns := range []string{"48", "80", "120"} {
		t.Setenv("COLUMNS", columns)
		text := lab.text(t, "--no-color", "usage", "sessions")
		lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
		position := func(prefix string, from int) int {
			for index := from; index < len(lines); index++ {
				if strings.HasPrefix(lines[index], prefix) {
					return index
				}
			}
			t.Fatalf("width %s: no line starting %q after %d in\n%s", columns, prefix, from, text)
			return -1
		}
		root := position("CLIENT codex", 0)
		// Children are indented one level under the root, behind a role line
		// that is only a hint: the session field still holds the plain ID.
		descendants := position("  DESCENDANTS", root)
		total := position("  TOTAL", descendants)
		guardian := position("  Guardian", total)
		spawn := position("  Spawn", guardian)
		if !strings.Contains(text, "SESSION "+treeP) || !strings.Contains(text, "SESSION "+treeG) || !strings.Contains(text, "SESSION "+treeC) {
			t.Fatalf("width %s: a row lost its plain session ID:\n%s", columns, text)
		}
		if !strings.Contains(strings.Join(lines[descendants:descendants+2], " "), "INPUT 80") || !strings.Contains(strings.Join(lines[total:total+2], " "), "INPUT 180") {
			t.Fatalf("width %s: group values:\n%s", columns, text)
		}
		limit, _ := strconv.Atoi(columns)
		for _, line := range lines {
			if statsVisibleWidth(line) > max(48, limit) {
				t.Fatalf("width %s: %d-cell line %q", columns, statsVisibleWidth(line), line)
			}
		}
		if strings.Contains(text, "UNLINKED SESSIONS") || strings.Contains(text, "PARTIAL") {
			t.Fatalf("complete tree printed a coverage notice:\n%s", text)
		}
		if spawn <= guardian {
			t.Fatalf("width %s: siblings are not ordered by their first usage:\n%s", columns, text)
		}
	}
}

func TestCodexSessionTreeShowTokensJSONPagesOwnCallsAndKeepsTheTree(t *testing.T) {
	lab := newTreeLab(t)
	nodes := treeBasic()
	nodes[0].calls = append(nodes[0].calls, treeCall{response: "resp-p2", at: "2026-11-12T03:00:20Z", input: 10, cached: 0, output: 1})
	for _, node := range nodes {
		lab.write(t, node)
	}
	lab.scan(t)

	// Without paging the full call set stays; the tree is added beside it.
	whole := lab.json(t, "session", "show", treeP, "--client", "codex", "--tokens")
	if got := len(jsonAt(t, whole, "data", "invocations").([]any)); got != 2 || hasKey(jsonAt(t, whole, "data"), "pagination") {
		t.Fatalf("unpaged show: %d invocations, pagination present %v", got, hasKey(jsonAt(t, whole, "data"), "pagination"))
	}
	if got := jsonAt(t, whole, "data", "usage", "tokens", "input_tokens"); got != float64(110) {
		t.Fatalf("data.usage covers the node's own calls: input = %v", got)
	}
	tree := jsonAt(t, whole, "data", "session_tree")
	for block, want := range map[string]float64{"self": 110, "descendants": 80, "total": 190} {
		if got := treeInput(t, jsonAt(t, tree, block)); got != want {
			t.Fatalf("%s input = %v, want %v", block, got, want)
		}
	}
	if whole["partial"] != false || hasKey(tree, "guardian") {
		t.Fatalf("complete tree: partial=%v tree=%v", whole["partial"], tree)
	}
	// Only the node's own responses are listed, never a descendant's.
	for _, call := range jsonAt(t, whole, "data", "invocations").([]any) {
		if input := jsonAt(t, call, "tokens", "input_tokens").(float64); input == 50 || input == 30 {
			t.Fatalf("a descendant's call %v is listed as the root's", input)
		}
	}

	// Explicit paging changes only the calls shown.
	second := lab.json(t, "session", "show", treeP, "--client", "codex", "--tokens", "--limit", "1", "--page", "2")
	calls := jsonAt(t, second, "data", "invocations").([]any)
	pagination := jsonAt(t, second, "data", "pagination", "invocations").(map[string]any)
	if len(calls) != 1 || jsonAt(t, calls, "0", "sequence") != float64(2) ||
		!reflect.DeepEqual(pagination, map[string]any{"page": float64(2), "limit": float64(1), "total": float64(2), "shown": float64(1), "has_more": false}) {
		t.Fatalf("page 2 calls=%v pagination=%v", calls, pagination)
	}
	if got := treeInput(t, jsonAt(t, second, "data", "session_tree", "total")); got != 190 {
		t.Fatalf("paged show changed the tree total to %v", got)
	}
	// A page past the last call is empty but keeps the tree.
	past := lab.json(t, "session", "show", treeP, "--client", "codex", "--tokens", "--limit", "1", "--page", "3")
	if hasKey(jsonAt(t, past, "data"), "invocations") || jsonAt(t, past, "data", "pagination", "invocations", "shown") != float64(0) ||
		treeInput(t, jsonAt(t, past, "data", "session_tree", "self")) != 110 {
		t.Fatalf("empty page: %v", jsonAt(t, past, "data"))
	}
	first := lab.json(t, "session", "show", treeP, "--client", "codex", "--tokens", "--limit", "1")
	if jsonAt(t, first, "data", "pagination", "invocations", "next_page") != float64(2) || jsonAt(t, first, "data", "pagination", "invocations", "has_more") != true {
		t.Fatalf("page 1 pagination = %v", jsonAt(t, first, "data", "pagination"))
	}

	// A child reports its own place and only its own call.
	child := lab.json(t, "session", "show", treeC, "--client", "codex", "--tokens")
	if jsonAt(t, child, "data", "session_tree", "role") != "spawn" || jsonAt(t, child, "data", "session_tree", "parent_session_id") != treeP ||
		jsonAt(t, child, "data", "session_tree", "root_session_id") != treeP || jsonAt(t, child, "data", "session_tree", "depth") != float64(1) ||
		len(jsonAt(t, child, "data", "invocations").([]any)) != 1 {
		t.Fatalf("child show = %v", jsonAt(t, child, "data"))
	}
	encoded := lab.run(t, "--format", "json", "session", "show", treeP, "--client", "codex", "--tokens").stdout
	for _, private := range []string{"resp-", "response_id", "turn-"} {
		if strings.Contains(encoded, private) {
			t.Fatalf("session show exposed %q", private)
		}
	}
}

func TestCodexSessionTreeShowTokensTextLabelsEveryGroup(t *testing.T) {
	lab := newTreeLab(t)
	for _, node := range treeBasic() {
		lab.write(t, node)
	}
	lab.scan(t)
	for _, columns := range []string{"48", "80", "120"} {
		t.Setenv("COLUMNS", columns)
		text := lab.text(t, "session", "show", treeP, "--client", "codex", "--tokens")
		_, tokens, _ := strings.Cut(text, "\nTOKENS\n")
		tokens, _, _ = strings.Cut(tokens, "\nINVOCATIONS")
		lines := strings.Split(tokens, "\n")
		next := 0
		for _, label := range []string{"SELF", "DESCENDANTS", "TOTAL"} {
			found := false
			for ; next < len(lines); next++ {
				if lines[next] == label {
					found, next = true, next+1
					break
				}
			}
			if !found {
				t.Fatalf("width %s: group %s missing or out of order in\n%s", columns, label, tokens)
			}
		}
		for _, want := range []string{"input 100 · cached input 40", "input 80 · cached input 30", "input 180 · cached input 70"} {
			if !strings.Contains(strings.Join(strings.Fields(tokens), " "), want) {
				t.Fatalf("width %s: %q missing in\n%s", columns, want, tokens)
			}
		}
		if strings.Contains(tokens, "\nGUARDIAN") || strings.Contains(tokens, "PARTIAL") {
			t.Fatalf("width %s: an absent Guardian group or a notice was printed:\n%s", columns, tokens)
		}
		if strings.Count(text, "INVOCATION #") != 1 {
			t.Fatalf("width %s: the root lists only its own call:\n%s", columns, text)
		}
	}
}

// guardianPair is a requester with one parent-side Guardian response, and the
// later child rollout that proves which thread executed it.
func guardianPair() (requester, executor treeNode) {
	requester = treeNode{id: treeP, role: "root", started: "2026-11-12T03:00:00Z",
		texts: []string{"ledger requester"},
		calls: []treeCall{
			{response: "resp-p1", at: "2026-11-12T03:00:10Z", input: 100, cached: 40, output: 20},
			{response: "resp-guardian", at: "2026-11-12T03:00:20Z", input: 100, cached: 10, output: 10, guardianRequest: true},
		}}
	executor = treeNode{id: treeG, role: "guardian", parent: treeP, root: treeP, started: "2026-11-12T03:02:00Z"}
	return requester, executor
}

// writeGuardianExecution writes the child rollout that executed the requester's
// Guardian response: its own turn answers the requester's turn.
func writeGuardianExecution(t *testing.T, lab *treeLab, executor treeNode) {
	t.Helper()
	lab.drain(t)
	meta := map[string]any{"id": executor.id, "session_id": executor.root, "timestamp": executor.started, "cli_version": "0.220.0",
		"cwd": "/project", "parent_thread_id": executor.parent, "thread_source": "guardian_review",
		"source": map[string]any{"subagent": map[string]any{"other": "guardian"}}}
	requesterTurn := "turn-" + executor.parent
	lines := []string{
		treeLine(t, executor.started, "session_meta", meta),
		treeLine(t, executor.started, "event_msg", map[string]any{"type": "task_started", "turn_id": "execution-turn"}),
		treeLine(t, executor.started, "turn_context", map[string]any{"turn_id": "execution-turn", "root_turn_id": requesterTurn, "model": "gpt-5.4"}),
		treeLine(t, "2026-11-12T03:02:10Z", "token_usage_record", map[string]any{"thread_id": executor.id, "session_id": executor.root, "turn_id": "execution-turn",
			"root_turn_id": requesterTurn, "response_id": "resp-guardian", "model": "gpt-5.4", "usage": treeUsageTokens(100, 10, 10)}),
	}
	path := filepath.Join(lab.home, ".codex", "sessions", "2026", "11", "12", "rollout-2026-11-12T03-02-00-"+executor.id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCodexSessionTreeGuardianSubtotalLeavesTheRequesterWhenTheChildProvesIt(t *testing.T) {
	lab := newTreeLab(t)
	requester, executor := guardianPair()
	lab.write(t, requester)
	lab.scan(t)

	rows, _ := usageRows(t, lab.json(t, "usage", "sessions"))
	root := jsonAt(t, rows[treeP], "session_tree")
	// The parent-side response is an independent subtotal; it is neither the
	// requester's own call nor a child, and the root count stays one.
	if got := treeInput(t, jsonAt(t, root, "guardian")); got != 100 {
		t.Fatalf("guardian input = %v, want the one parent-side response", got)
	}
	if treeInput(t, jsonAt(t, root, "self")) != 100 || treeInput(t, jsonAt(t, root, "descendants")) != 0 || treeInput(t, jsonAt(t, root, "total")) != 200 {
		t.Fatalf("buckets are not disjoint: %v", root)
	}
	if jsonAt(t, root, "child_count") != float64(0) || jsonAt(t, rows[treeP], "tokens", "input_tokens") != float64(100) {
		t.Fatalf("the Guardian response became a child or an own call: %v", rows[treeP])
	}
	// Its model is not proven, so the subtotal has no trustworthy amount and the
	// total is only partly known.
	if jsonAt(t, root, "guardian", "pricing", "api_equivalent", "status") != "unavailable" || jsonAt(t, root, "total", "pricing", "api_equivalent", "status") != "partial" {
		t.Fatalf("pricing coverage: %v", root)
	}
	text := lab.text(t, "--no-color", "usage", "sessions")
	if !strings.Contains(text, "  GUARDIAN") || !strings.Contains(text, "COST Unavailable") || !strings.Contains(text, "≈") {
		t.Fatalf("text lacks the Guardian group or its unavailable cost:\n%s", text)
	}
	show := lab.json(t, "session", "show", treeP, "--client", "codex", "--tokens")
	if treeInput(t, jsonAt(t, show, "data", "session_tree", "guardian")) != 100 || len(jsonAt(t, show, "data", "invocations").([]any)) != 1 {
		t.Fatalf("show: %v", jsonAt(t, show, "data"))
	}
	if stats := statsAtTreeFixtureTime(t, lab); jsonAt(t, stats, "data", "totals", "sessions") != float64(1) || jsonAt(t, stats, "data", "totals", "input_tokens") != float64(200) {
		t.Fatalf("the Guardian response must count once in tokens and add no session: %v", jsonAt(t, stats, "data", "totals"))
	}

	// The executing child arrives later: the subtotal moves, the total stays.
	writeGuardianExecution(t, lab, executor)
	lab.scan(t)
	rows, _ = usageRows(t, lab.json(t, "usage", "sessions"))
	root = jsonAt(t, rows[treeP], "session_tree")
	if hasKey(root, "guardian") || treeInput(t, jsonAt(t, root, "descendants")) != 100 || treeInput(t, jsonAt(t, root, "total")) != 200 {
		t.Fatalf("placement did not move the subtotal: %v", root)
	}
	if got := treeInput(t, jsonAt(t, rows[treeG], "session_tree", "self")); got != 100 {
		t.Fatalf("the child's own input = %v", got)
	}
	if jsonAt(t, rows[treeP], "session_tree", "total", "pricing", "api_equivalent", "status") != "complete" {
		t.Fatalf("a proven model must complete the price: %v", jsonAt(t, root, "total", "pricing"))
	}
}

func TestCodexSessionTreeUnlinkedChildStaysQueryableAndOutOfTheRoots(t *testing.T) {
	useCommandClock(t, treeReportClock)
	lab := newTreeLab(t)
	const missing = "8199b283-4635-4e6a-acb0-be35e3affff0"
	lab.write(t, treeNode{id: treeF, role: "root", started: "2026-11-12T03:05:00Z",
		calls: []treeCall{{response: "resp-f1", at: "2026-11-12T03:05:10Z", input: 60, cached: 20, output: 6}}})
	lab.write(t, treeNode{id: treeG, role: "guardian", parent: missing, root: missing, started: "2026-11-12T03:02:00Z",
		calls: []treeCall{{response: "resp-g1", at: "2026-11-12T03:02:10Z", input: 30, cached: 20, output: 3}}})
	lab.scan(t)

	envelope := lab.json(t, "usage", "sessions")
	rows, _ := usageRows(t, envelope)
	tree := jsonAt(t, rows[treeG], "session_tree")
	if !hasKey(tree, "root_session_id") || tree.(map[string]any)["root_session_id"] != nil ||
		tree.(map[string]any)["depth"] != nil || jsonAt(t, tree, "role") != "guardian" || jsonAt(t, tree, "coverage") != "partial" {
		t.Fatalf("unlinked tree = %v", tree)
	}
	if !reflect.DeepEqual(jsonAt(t, tree, "warnings"), []any{"session_tree_unresolved"}) || envelope["partial"] != true ||
		!reflect.DeepEqual(envelope["warnings"], []any{"session_tree_unresolved"}) {
		t.Fatalf("coverage reasons: tree=%v envelope=%v/%v", tree, envelope["partial"], envelope["warnings"])
	}
	// The node's own proven usage stays; what is not provable is unavailable.
	if treeInput(t, jsonAt(t, tree, "self")) != 30 || jsonAt(t, tree, "descendants") != nil || jsonAt(t, rows[treeG], "tokens", "input_tokens") != float64(30) {
		t.Fatalf("unlinked usage = %v", tree)
	}
	if jsonAt(t, rows[treeF], "session_tree", "coverage") != "complete" {
		t.Fatalf("the independent root was degraded: %v", rows[treeF])
	}
	text := lab.text(t, "--no-color", "usage", "sessions")
	linked, unlinked, found := strings.Cut(text, "UNLINKED SESSIONS · 1\n")
	if !found || !strings.Contains(text, sessionTreeLinksCopy) || !strings.Contains(linked, "SESSION "+treeF) || strings.Contains(linked, "SESSION "+treeG) ||
		!strings.Contains(unlinked, "SESSION "+treeG) || !strings.Contains(unlinked, "INPUT —") || !strings.Contains(unlinked, "COST Unavailable") {
		t.Fatalf("text layout:\n%s", text)
	}
	// It stays reachable by its ID and out of every root count.
	show := lab.json(t, "session", "show", treeG, "--client", "codex", "--tokens")
	if show["partial"] != true || jsonAt(t, show, "data", "session_tree", "root_session_id") != nil || treeInput(t, jsonAt(t, show, "data", "session_tree", "self")) != 30 {
		t.Fatalf("show of an unlinked node: %v", show)
	}
	stats := statsAtTreeFixtureTime(t, lab)
	if jsonAt(t, stats, "data", "totals", "sessions") != float64(1) || jsonAt(t, stats, "data", "totals", "input_tokens") != float64(90) {
		t.Fatalf("the unlinked node counts in tokens, not as a root: %v", jsonAt(t, stats, "data", "totals"))
	}
}

func TestCodexSessionTreeRestoredUsageWithoutSourcesStaysUnresolved(t *testing.T) {
	useCommandClock(t, treeReportClock)
	lab := newTreeLab(t)
	lab.write(t, treeNode{id: treeR, started: "2026-11-12T03:05:00Z",
		private: map[string]any{"source": "vscode", "thread_source": "subagent"},
		calls:   []treeCall{{response: "resp-r1", at: "2026-11-12T03:05:10Z", input: 1000, cached: 190, output: 55}}})
	lab.scan(t)
	before, _ := usageRows(t, lab.json(t, "usage", "sessions"))
	wantTokens := jsonAt(t, before[treeR], "tokens")
	wantPrice := jsonAt(t, before[treeR], "pricing", "api_equivalent")
	amount, _ := jsonAt(t, wantPrice, "known_amount").(string)
	if jsonAt(t, wantTokens, "input_tokens") != float64(1000) ||
		jsonAt(t, wantPrice, "status") != "complete" || amount == "" || amount == "0.000000000" {
		t.Fatalf("the source scan must have measured and priced usage: %v, %v", wantTokens, wantPrice)
	}

	archive := filepath.Join(t.TempDir(), "portable.adb")
	if result := runOriginCLIInput(t, lab.state, "passphrase\n", "backup", "create", archive); result.exit != 0 {
		t.Fatalf("backup create: %v", result)
	}
	t.Run("restored into an empty home", func(t *testing.T) {
		restored := newTreeLab(t)
		if result := runOriginCLIInput(t, restored.state, "passphrase\n", "backup", "restore", archive); result.exit != 0 {
			t.Fatalf("backup restore: %v", result)
		}
		check := func() {
			t.Helper()
			envelope := restored.json(t, "usage", "sessions")
			rows, _ := usageRows(t, envelope)
			row := rows[treeR]
			tree := jsonAt(t, row, "session_tree").(map[string]any)
			want := []any{"session_tree_unresolved"}
			if tree["role"] != "unknown" || tree["root_session_id"] != nil || tree["coverage"] != "unavailable" || tree["total"] != nil ||
				!reflect.DeepEqual(tree["warnings"], want) || !reflect.DeepEqual(envelope["warnings"], want) || envelope["partial"] != true {
				t.Fatalf("restored tree = %v, partial = %v, warnings = %v", tree, envelope["partial"], envelope["warnings"])
			}
			if !reflect.DeepEqual(row["tokens"], wantTokens) || !reflect.DeepEqual(jsonAt(t, row, "pricing", "api_equivalent"), wantPrice) {
				t.Fatalf("restored usage changed: %v", row)
			}
			text := restored.text(t, "--no-color", "usage", "sessions")
			_, unlinked, found := strings.Cut(text, "UNLINKED SESSIONS · 1\n")
			if !found || !strings.Contains(text, sessionTreeLinksCopy) || strings.Contains(text, sessionTreeReindexCopy) ||
				strings.Contains(text, sessionTreeRescanCopy) || !strings.Contains(unlinked, "SESSION "+treeR) ||
				!strings.Contains(unlinked, "INPUT 1000") || !strings.Contains(unlinked, "COST "+costText("USD", amount, false)) {
				t.Fatalf("restored text:\n%s", text)
			}
		}
		check()
		scanned := restored.json(t, "scan")
		if jsonAt(t, scanned, "data", "usage", "changes", "files") != float64(0) ||
			jsonAt(t, scanned, "data", "session", "scan", "sources") != float64(0) {
			t.Fatalf("restored scan found sources: %v", scanned)
		}
		restored.drain(t)
		check()
	})
}

func TestCodexSessionTreeReadButUnknownDoesNotAskForRescan(t *testing.T) {
	useCommandClock(t, treeReportClock)
	lab := newTreeLab(t)
	for id, meta := range map[string]map[string]any{
		treeC: {"source": "vscode", "thread_source": "subagent"},
		treeG: {"source": map[string]any{"subagent": map[string]any{"other": "guardian"}},
			"thread_source": "subagent", "parent_thread_id": treeP},
	} {
		lab.write(t, treeNode{id: id, started: "2026-11-12T03:02:00Z", private: meta,
			calls: []treeCall{{response: "resp-" + id, at: "2026-11-12T03:02:10Z", input: 30, output: 3}}})
	}
	want := []any{"session_tree_unresolved"}
	checkRows := func() {
		t.Helper()
		envelope := lab.json(t, "usage", "sessions")
		rows, _ := usageRows(t, envelope)
		for _, id := range []string{treeC, treeG} {
			tree := jsonAt(t, rows[id], "session_tree").(map[string]any)
			if tree["role"] != "unknown" || tree["parent_session_id"] != nil || tree["root_session_id"] != nil ||
				tree["coverage"] != "unavailable" || !reflect.DeepEqual(tree["warnings"], want) ||
				treeInput(t, tree["self"]) != 30 || jsonAt(t, rows[id], "tokens", "input_tokens") != float64(30) {
				t.Errorf("row %s = %v", id, rows[id])
			}
		}
		if envelope["partial"] != true || !reflect.DeepEqual(envelope["warnings"], want) {
			t.Errorf("usage sessions coverage = %v/%v", envelope["partial"], envelope["warnings"])
		}
	}
	lab.json(t, "usage", "scan")
	lab.drain(t)
	checkRows() // Usage cursors supply coverage before the search index exists.
	lab.json(t, "session", "scan")
	lab.drain(t)
	checkRows()

	for _, id := range []string{treeC, treeG} {
		show := lab.json(t, "session", "show", id, "--client", "codex", "--tokens")
		if show["partial"] != true || !reflect.DeepEqual(show["warnings"], want) ||
			treeInput(t, jsonAt(t, show, "data", "session_tree", "self")) != 30 {
			t.Errorf("session show coverage = %v/%v", show["partial"], show["warnings"])
		}
	}
	text := lab.text(t, "--no-color", "usage", "sessions")
	if !strings.Contains(text, "UNLINKED SESSIONS · 2") || !strings.Contains(text, sessionTreeLinksCopy) ||
		strings.Contains(text, sessionTreeReindexCopy) || strings.Contains(text, sessionTreeRescanCopy) {
		t.Errorf("usage sessions notices:\n%s", text)
	}
	stats := statsAtTreeFixtureTime(t, lab)
	if jsonAt(t, stats, "data", "totals", "sessions") != float64(0) ||
		jsonAt(t, stats, "data", "totals", "input_tokens") != float64(60) ||
		!reflect.DeepEqual(stats["warnings"], want) {
		t.Errorf("stats totals = %v, warnings = %v", jsonAt(t, stats, "data", "totals"), stats["warnings"])
	}
	for _, scope := range []string{"work", "auxiliary", "all"} {
		page := lab.browserPage(t, scope)
		frame := strings.Join(renderBrowserLines(t, newScopedSessionBrowserState(page), 80, 24), "\n")
		if page.rootCount != 0 || !page.treeGap || page.rescan || strings.Contains(frame, sessionTreeRescanCopy) {
			t.Errorf("%s browser frame:\n%s", scope, frame)
		}
		desktop := lab.json(t, "desktop", "session-scope", "--scope", scope, "--client", "codex",
			"--period", "30d", "--as-of", "2026-11-12T23:00:00Z")
		if jsonAt(t, desktop, "data", "counts", "sessions") != float64(0) ||
			jsonAt(t, desktop, "data", "origin_coverage", "complete") != false {
			t.Errorf("%s desktop coverage = %v", scope, jsonAt(t, desktop, "data", "origin_coverage"))
		}
		reasons := jsonAt(t, desktop, "data", "origin_coverage", "reasons").([]any)
		if !slices.Contains(reasons, want[0]) || slices.Contains(reasons, any("session_tree_reindex_required")) {
			t.Errorf("%s desktop reasons = %v", scope, reasons)
		}
	}
}

func TestCodexSessionTreeRowsWithoutOwnUsageStayVisible(t *testing.T) {
	lab := newTreeLab(t)
	requester, _ := guardianPair()
	requester.id, requester.calls = treeF, requester.calls[1:] // only the parent-side Guardian response
	lab.write(t, requester)
	lab.write(t, treeNode{id: treeP, role: "root", started: "2026-11-12T03:00:00Z"})
	lab.write(t, treeNode{id: treeC, role: "spawn", parent: treeP, root: treeP, started: "2026-11-12T03:01:00Z",
		calls: []treeCall{{response: "resp-c1", at: "2026-11-12T03:01:10Z", input: 50, cached: 10, output: 5}}})
	lab.scan(t)

	rows, _ := usageRows(t, lab.json(t, "usage", "sessions"))
	for id, want := range map[string]struct{ descendants, guardian float64 }{treeP: {50, 0}, treeF: {0, 100}} {
		row := rows[id]
		if row == nil {
			t.Fatalf("%s has usage only below or beside it and vanished from the rows", id)
		}
		if row["first_at"] != "" || row["last_at"] != "" || jsonAt(t, row, "tokens", "input_tokens") != float64(0) {
			t.Fatalf("%s own fields = %v", id, row)
		}
		tree := jsonAt(t, row, "session_tree")
		if treeInput(t, jsonAt(t, tree, "self")) != 0 || treeInput(t, jsonAt(t, tree, "descendants")) != want.descendants {
			t.Fatalf("%s tree = %v", id, tree)
		}
		if want.guardian > 0 && treeInput(t, jsonAt(t, tree, "guardian")) != want.guardian {
			t.Fatalf("%s guardian = %v", id, tree)
		}
	}
	text := lab.text(t, "--no-color", "usage", "sessions")
	if !strings.Contains(text, "SESSION "+treeP) || !strings.Contains(text, "SESSION "+treeF) || !strings.Contains(text, "INPUT 0") {
		t.Fatalf("rows without own usage:\n%s", text)
	}
}

func TestCodexSessionTreePartialPriceKeepsTokensAndKnownAmounts(t *testing.T) {
	lab := newTreeLab(t)
	nodes := treeBasic()[:2]
	nodes[1].calls[0].model = "unlisted-model-x"
	for _, node := range nodes {
		lab.write(t, node)
	}
	lab.scan(t)
	envelope := lab.json(t, "usage", "sessions")
	rows, _ := usageRows(t, envelope)
	total := jsonAt(t, rows[treeP], "session_tree", "total")
	api := jsonAt(t, total, "pricing", "api_equivalent").(map[string]any)
	if treeInput(t, total) != 150 || api["status"] != "partial" || api["amount"] != nil || api["known_amount"] == nil {
		t.Fatalf("total = %v", total)
	}
	if !reflect.DeepEqual(jsonAt(t, total, "pricing", "unpriced_models"), []any{"unlisted-model-x"}) || total.(map[string]any)["catalog_base_cost"] != nil {
		t.Fatalf("unpriced model = %v", total)
	}
	child := jsonAt(t, rows[treeC], "session_tree", "self", "pricing", "api_equivalent").(map[string]any)
	if child["status"] != "unavailable" || child["known_amount"] != nil || jsonAt(t, rows[treeC], "tokens", "input_tokens") != float64(50) {
		t.Fatalf("an unpriced call keeps its measured tokens: %v", child)
	}
	if envelope["partial"] != false {
		t.Fatalf("a missing price is not a tree coverage gap: %v", envelope)
	}
	text := lab.text(t, "--no-color", "usage", "sessions")
	if !strings.Contains(text, "COST ≈<$0.01") || !strings.Contains(text, "COST Unavailable") {
		t.Fatalf("partial and unavailable amounts are not distinguished:\n%s", text)
	}
}

func TestCodexSessionTreeConflictingResponseIsACoverageGapNotAnAmount(t *testing.T) {
	useCommandClock(t, treeReportClock)
	lab := newTreeLab(t)
	node := treeNode{id: treeP, role: "root", started: "2026-11-12T03:00:00Z"}
	lines := node.lines(t)
	for _, input := range []int64{100, 120} {
		lines = append(lines, treeLine(t, "2026-11-12T03:00:10Z", "token_usage_record", map[string]any{"thread_id": treeP, "session_id": treeP,
			"turn_id": "turn-" + treeP, "root_turn_id": "turn-" + treeP, "response_id": "resp-disputed", "model": "gpt-5.4", "usage": treeUsageTokens(input, 0, 0)}))
	}
	path := filepath.Join(lab.home, ".codex", "sessions", "2026", "11", "12", "rollout-2026-11-12T03-00-00-"+treeP+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lab.scan(t)

	show := lab.json(t, "session", "show", treeP, "--client", "codex", "--tokens")
	tree := jsonAt(t, show, "data", "session_tree").(map[string]any)
	if tree["self"] != nil || tree["total"] != nil || show["partial"] != true || !reflect.DeepEqual(show["warnings"], []any{"session_tree_response_conflict"}) {
		t.Fatalf("conflict show = %v", show)
	}
	if treeInput(t, tree["descendants"]) != 0 || jsonAt(t, show, "data", "usage", "pricing", "api_equivalent", "amount") != nil {
		t.Fatalf("a contradicted response must not become a charge: %v", jsonAt(t, show, "data"))
	}
	text := lab.text(t, "session", "show", treeP, "--client", "codex", "--tokens")
	if !strings.Contains(text, sessionTreeConflictCopy) || !strings.Contains(text, "input — · cached input — · output —") {
		t.Fatalf("conflict text:\n%s", text)
	}
	// No row remains to list, but the selection still reports the gap.
	rows := lab.json(t, "usage", "sessions")
	if len(rows["data"].([]any)) != 0 || rows["partial"] != true || !reflect.DeepEqual(rows["warnings"], []any{"session_tree_response_conflict"}) {
		t.Fatalf("empty rows must keep the gap: %v", rows)
	}
	if empty := lab.text(t, "usage", "sessions"); !strings.Contains(empty, sessionTreeConflictCopy) || !strings.Contains(empty, "No measurable usage sessions.") {
		t.Fatalf("empty conflict text:\n%s", empty)
	}
}

func TestCodexSessionTreeKeepsNonCodexRowsAndCommandsUnchanged(t *testing.T) {
	lab := newTreeLab(t)
	for _, node := range treeBasic() {
		lab.write(t, node)
	}
	writeCohortFile(t, filepath.Join(lab.home, ".claude", "projects", "-project", cohortWork+".jsonl"), claudeTranscript(cohortWork, "claude-sonnet-4-5", "change the cache", 100, 10))
	lab.scan(t)

	rows, order := usageRows(t, lab.json(t, "usage", "sessions"))
	if len(order) != 4 || rows[cohortWork] == nil {
		t.Fatalf("rows = %v", order)
	}
	if hasKey(rows[cohortWork], "session_tree") || jsonAt(t, rows[cohortWork], "tokens", "input_tokens") != float64(100) {
		t.Fatalf("a Claude row gained a tree: %v", rows[cohortWork])
	}
	show := lab.json(t, "session", "show", cohortWork, "--client", "claude", "--tokens")
	if hasKey(jsonAt(t, show, "data"), "session_tree") || !hasKey(jsonAt(t, show, "data"), "usage") || show["partial"] != false {
		t.Fatalf("Claude show: %v", jsonAt(t, show, "data"))
	}
	text := lab.text(t, "--no-color", "usage", "sessions")
	claudeAt := strings.Index(text, "SESSION "+cohortWork)
	if claudeAt < 0 {
		t.Fatalf("Claude row text:\n%s", text)
	}
	// The Claude row keeps the original fields and prints no tree groups.
	claudeBlock := text[claudeAt:]
	if next := strings.Index(claudeBlock[1:], "CLIENT "); next >= 0 {
		claudeBlock = claudeBlock[:next+1]
	}
	if strings.Contains(claudeBlock, "DESCENDANTS") || strings.Contains(claudeBlock, "TOTAL") {
		t.Fatalf("non-Codex row printed tree groups:\n%s", claudeBlock)
	}
}
