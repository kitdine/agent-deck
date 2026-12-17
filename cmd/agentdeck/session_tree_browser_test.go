package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
)

func codexKey(id string) session.TreeKey { return session.TreeKey{Client: "codex", ID: id} }

// renderBrowserLines renders one browser frame and returns its visible rows,
// checking that it fits the terminal.
func renderBrowserLines(t *testing.T, state *sessionBrowserState, width, height int) []string {
	t.Helper()
	var out bytes.Buffer
	if err := renderSessionBrowser(&out, width, height, state); err != nil {
		t.Fatal(err)
	}
	text := strings.TrimPrefix(out.String(), "\x1b[H\x1b[2J")
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) > height {
		t.Fatalf("%dx%d frame has %d rows:\n%s", width, height, len(lines), text)
	}
	for _, line := range lines {
		if !utf8.ValidString(line) || statsVisibleWidth(line) > width {
			t.Fatalf("%dx%d frame row %q is %d cells wide", width, height, line, statsVisibleWidth(line))
		}
	}
	return lines
}

func selectedLine(t *testing.T, lines []string) string {
	t.Helper()
	for _, line := range lines {
		if strings.HasPrefix(line, "> ") {
			return line
		}
	}
	t.Fatalf("no selected row in %q", lines)
	return ""
}

func visibleIDs(state *sessionBrowserState) []string {
	ids := make([]string, 0, len(state.items))
	for _, item := range state.items {
		ids = append(ids, item.SessionID)
	}
	return ids
}

func deepLab(t *testing.T) *treeLab {
	t.Helper()
	lab := newTreeLab(t)
	for _, node := range treeDeep() {
		lab.write(t, node)
	}
	lab.scan(t)
	return lab
}

func expandAll(state *sessionBrowserState, ids ...string) {
	for _, id := range ids {
		state.expanded[codexKey(id)] = true
	}
	state.rebuild()
}

// The browser lists roots only; a branch opens one level, and the arrow keys
// keep opening, closing and returning to the parent without losing place.
func TestCodexSessionTreeBrowserOpensOneLevelAtATimeAndKeepsItsPlace(t *testing.T) {
	lab := deepLab(t)
	state := newScopedSessionBrowserState(lab.browserPage(t, "work"))
	if got := visibleIDs(state); len(got) != 2 || got[0] != treeP || got[1] != treeF || state.rootCount != 2 || state.unknown != 0 {
		t.Fatalf("initial rows = %v roots=%d unknown=%d, want only the roots newest first", got, state.rootCount, state.unknown)
	}
	if !state.rows[0].hasChildren || state.rows[1].hasChildren {
		t.Fatalf("branch marks = %+v", state.rows)
	}

	state.apply("right", 20)
	if got := visibleIDs(state); len(got) != 3 || got[1] != treeC || state.items[state.selected].SessionID != treeP {
		t.Fatalf("after Right: rows=%v selected=%s, want only the next level and the same selection", got, state.items[state.selected].SessionID)
	}
	state.apply("right", 20) // already open: nothing changes
	if len(state.items) != 3 {
		t.Fatalf("a second Right changed the rows: %v", visibleIDs(state))
	}
	state.apply("down", 20)
	state.apply("right", 20)
	if got := visibleIDs(state); len(got) != 4 || got[2] != treeR || state.rows[2].depth != 2 || state.rows[2].role != "Review" {
		t.Fatalf("multi-level opening: rows=%v %+v", got, state.rows)
	}
	state.apply("left", 20) // closes C, stays on C
	if got := visibleIDs(state); len(got) != 3 || state.items[state.selected].SessionID != treeC {
		t.Fatalf("Left on an open branch: rows=%v selected=%s", got, state.items[state.selected].SessionID)
	}
	state.apply("left", 20) // C is closed: go to its parent
	if state.items[state.selected].SessionID != treeP || len(state.items) != 3 {
		t.Fatalf("Left on a closed branch: selected=%s rows=%v", state.items[state.selected].SessionID, visibleIDs(state))
	}
	state.apply("left", 20) // closes P
	state.apply("left", 20) // a closed root has nothing to close or leave
	if got := visibleIDs(state); len(got) != 2 || state.items[state.selected].SessionID != treeP {
		t.Fatalf("Left on a root: rows=%v selected=%s", got, state.items[state.selected].SessionID)
	}
	state.apply("down", 20)
	state.apply("right", 20) // a leaf cannot open
	state.apply("left", 20)  // a root cannot go to a parent
	if got := visibleIDs(state); len(got) != 2 || state.items[state.selected].SessionID != treeF {
		t.Fatalf("leaf/root keys changed the selection: rows=%v selected=%s", got, state.items[state.selected].SessionID)
	}
	// Enter opens the selected node, not a group.
	if open, exit := state.apply("enter", 20); !open || exit {
		t.Fatalf("Enter = %v/%v", open, exit)
	}
}

func TestCodexSessionTreeBrowserScopeChangeKeepsOpenBranchesAndTheSelection(t *testing.T) {
	lab := deepLab(t)
	state := newScopedSessionBrowserState(lab.browserPage(t, "work"))
	expandAll(state, treeP, treeC)
	state.selectKey(codexKey(treeR))
	state.replace(lab.browserPage(t, "all"))
	if got := state.items[state.selected].SessionID; got != treeR || len(state.items) != 4 {
		t.Fatalf("scope change lost the place: selected=%s rows=%v", got, visibleIDs(state))
	}
	// A scope without the selected session selects its first root; the opened
	// branches are remembered for when their tree is shown again.
	aux := lab.browserPage(t, "auxiliary")
	state.replace(aux)
	if len(state.items) != 0 || state.selected != 0 {
		t.Fatalf("auxiliary selection = %v", visibleIDs(state))
	}
	state.replace(lab.browserPage(t, "work"))
	if got := visibleIDs(state); len(got) != 4 || got[0] != treeP || got[2] != treeR || state.selected != 0 {
		t.Fatalf("return to work: rows=%v selected=%d, want the opened branches and the first root", got, state.selected)
	}
}

// Every frame fits its terminal, keeps each role whole, and shows the depth
// where the cell had to shorten the ID.
func TestCodexSessionTreeBrowserFramesKeepRoleDepthAndCJKAtEveryWidth(t *testing.T) {
	lab := deepLab(t)
	state := newScopedSessionBrowserState(lab.browserPage(t, "work"))
	expandAll(state, treeP, treeC, treeR, treeD)
	state.selectKey(codexKey(treeL))
	const title = "逐笔核对压缩后会话的归属与已知用量"
	node := state.forest.nodes[codexKey(treeL)]
	node.meta.Title = title
	state.forest.nodes[codexKey(treeL)] = node
	state.rebuild()
	state.selectKey(codexKey(treeL))

	for _, tc := range []struct {
		width, height int
		cell          string
	}{
		{80, 24, "d4 [+] 8… Guardian"},
		{120, 24, "depth 4 [+] 8199b283-463… Guardian"},
		{48, 10, "depth 4 [+] 8199b283-4635… Guardian"},
	} {
		lines := renderBrowserLines(t, state, tc.width, tc.height)
		selected := selectedLine(t, lines)
		if !strings.Contains(selected, tc.cell) || !strings.Contains(selected, "WORK codex") {
			t.Fatalf("%dx%d selected row %q lacks %q", tc.width, tc.height, selected, tc.cell)
		}
		joined := strings.Join(lines, "\n")
		for _, want := range []string{"SELECTED · depth 4 · 逐笔核对", "row 5/6"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("%dx%d frame lacks %q:\n%s", tc.width, tc.height, want, joined)
			}
		}
		// A role is a whole word wherever it is shown.
		for _, role := range []string{"Spawn", "Review"} {
			if tc.width >= 80 && !strings.Contains(joined, role) {
				t.Fatalf("%dx%d frame cut the %s role:\n%s", tc.width, tc.height, role, joined)
			}
		}
		if !strings.Contains(joined, "←/→ tree") {
			t.Fatalf("%dx%d help lost the tree keys:\n%s", tc.width, tc.height, joined)
		}
		// The preview is cut on a whole character.
		for _, line := range lines {
			if strings.HasPrefix(line, "SELECTED") && strings.Count(line, "�") != 0 {
				t.Fatalf("preview broke a character: %q", line)
			}
		}
	}
	// Shallow rows pack the indent; deeper than three levels use the label.
	lines := renderBrowserLines(t, state, 120, 24)
	if !strings.Contains(strings.Join(lines, "\n"), "  [-] 8199b283-4635-4e6a-ac… Spawn") {
		t.Fatalf("shallow indent:\n%s", strings.Join(lines, "\n"))
	}
	// Too small keeps only the size notice and the way out.
	small := renderBrowserLines(t, state, 40, 8)
	if strings.Join(small, "\n") != "AGENTDECK · SESSIONS\nTerminal too small for session browser.\nResize to at least 48x10.\nq/esc quit" {
		t.Fatalf("too small = %q", small)
	}
}

func TestCodexSessionTreeBrowserCoverageNoticesUseOneLine(t *testing.T) {
	lab := deepLab(t)
	for _, tc := range []struct {
		name           string
		tree, classify bool
		want           string
	}{
		{"tree", true, false, sessionTreeLinksCopy},
		{"classification", false, true, "PARTIAL coverage: origin_source_unavailable"},
		{"both", true, true, "PARTIAL: classification and tree coverage"},
	} {
		state := newScopedSessionBrowserState(lab.browserPage(t, "work"))
		state.treeGap = tc.tree
		if tc.classify {
			state.coverageGaps = []string{"origin_source_unavailable"}
		}
		expandAll(state, treeP, treeC, treeR, treeD)
		state.selectKey(codexKey(treeL))
		lines := renderBrowserLines(t, state, 48, 10)
		partial := 0
		for _, line := range lines {
			if strings.HasPrefix(line, "PARTIAL") {
				partial++
				if !strings.HasPrefix(line, tc.want) {
					t.Fatalf("%s: notice %q, want %q", tc.name, line, tc.want)
				}
			}
		}
		selected := selectedLine(t, lines)
		if partial != 1 || !strings.Contains(selected, "[+]") || !strings.Contains(selected, "Guardian") || !strings.Contains(strings.Join(lines, "\n"), "row 5/6") {
			t.Fatalf("%s: %d notices; selected %q in\n%s", tc.name, partial, selected, strings.Join(lines, "\n"))
		}
		if len(lines) != 10 {
			t.Fatalf("%s: the compact frame uses %d rows, want all 10:\n%s", tc.name, len(lines), strings.Join(lines, "\n"))
		}
	}
}

func TestCodexSessionTreeBrowserEmptyStatesKeepScopeAndExitKeys(t *testing.T) {
	// Selected sessions exist but no root is proven yet: the index needs a rescan.
	for _, classified := range []bool{false, true} {
		state := newScopedSessionBrowserState(sessionBrowserPage{scope: "work", rescan: true, treeGap: true})
		if classified {
			state.coverageGaps = []string{"origin_source_unavailable"}
		}
		text := strings.Join(renderBrowserLines(t, state, 48, 10), "\n")
		wantNotice := sessionTreeReindexCopy
		if classified {
			wantNotice = "PARTIAL: classification and tree coverage"
		}
		for _, want := range []string{"0 SESSIONS · Scope: work · 0 unknown", wantNotice, sessionTreeRescanCopy, "s scope · q/esc quit"} {
			if !strings.Contains(text, want) {
				t.Fatalf("rescan page (classification gap %v) lacks %q:\n%s", classified, want, text)
			}
		}
		if strings.Contains(text, "No work sessions") || strings.Contains(text, "No indexed sessions.") {
			t.Fatalf("an index that needs a rescan was shown as empty:\n%s", text)
		}
	}
	// A trusted empty Work scope still offers All.
	state := newScopedSessionBrowserState(sessionBrowserPage{scope: "work"})
	text := strings.Join(renderBrowserLines(t, state, 48, 10), "\n")
	if !strings.Contains(text, "No work sessions in this selection.") || !strings.Contains(text, "Press s to choose All.") || strings.Contains(text, "rescan") {
		t.Fatalf("empty scope:\n%s", text)
	}
}

// The viewer's overview names the node's role and relations, and the TOKENS
// summary shows each usage group in a terminal as small as 48x10.
func TestCodexSessionTreeViewerOverviewAndTokensFrames(t *testing.T) {
	lab := deepLab(t)
	page := lab.browserPage(t, "work")
	state := newScopedSessionBrowserState(page)
	service := lab.usageService(t)
	ctx := context.Background()

	facts := state.forest.facts(codexKey(treeR))
	rows := facts.overviewRows()
	got := map[string]string{}
	for _, row := range rows {
		got[row.Label] = row.Value
	}
	if got["ROLE"] != "Review" || got["PARENT"] != treeC || got["ROOT"] != treeP || got["SCOPE"] != "Work" || len(got["PARENT"]) != 36 {
		t.Fatalf("overview facts = %v", got)
	}
	root := state.forest.facts(codexKey(treeP)).overviewRows()
	if root[0].Value != "Root" || root[1].Value != "none" {
		t.Fatalf("root facts = %+v", root)
	}
	if state.forest.facts(session.TreeKey{Client: "claude", ID: "x"}) != nil {
		t.Fatal("a non-Codex session got tree facts")
	}

	metadata := state.forest.nodes[codexKey(treeP)].meta
	load := withSessionTreeOverview(newSessionViewerLoad(ctx, nil, metadata, service), state.forest.facts(codexKey(treeP)))
	viewer := newSessionViewerState(load)
	if err := viewer.refresh(ctx); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := renderSessionViewer(&out, 80, 24, viewer); err != nil {
		t.Fatal(err)
	}
	if text := out.String(); !strings.Contains(text, "ROLE") || !strings.Contains(text, "Root") || !strings.Contains(text, "SCOPE") {
		t.Fatalf("overview:\n%s", text)
	}

	viewer.section = viewerTokens
	if err := viewer.refresh(ctx); err != nil {
		t.Fatal(err)
	}
	for _, size := range [][2]int{{48, 10}, {80, 24}, {120, 40}} {
		out.Reset()
		if err := renderSessionViewer(&out, size[0], size[1], viewer); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimRight(strings.TrimPrefix(out.String(), "\x1b[H\x1b[2J"), "\n"), "\n")
		if len(lines) > size[1] {
			t.Fatalf("%dx%d tokens frame has %d rows:\n%s", size[0], size[1], len(lines), out.String())
		}
		text := strings.Join(lines, "\n")
		for _, want := range []string{"[TOKENS]", sessionViewerTokenLegend, "SELF", "DESCENDANTS", "TOTAL", "I 10  C 1  O 1", "q/esc back"} {
			if !strings.Contains(text, want) && !(want == "I 10  C 1  O 1" && strings.Contains(text, "I  10")) {
				t.Fatalf("%dx%d tokens frame lacks %q:\n%s", size[0], size[1], want, text)
			}
		}
		if strings.Contains(text, "GUARDIAN") {
			t.Fatalf("a subtree without an independent subtotal printed GUARDIAN:\n%s", text)
		}
		for _, line := range lines {
			if statsVisibleWidth(line) > size[0] {
				t.Fatalf("%dx%d row %q is %d cells", size[0], size[1], line, statsVisibleWidth(line))
			}
		}
	}
}

// The SESSION cell is never wider than its column at any depth: the indent
// gives way, then the ID, and the role and branch mark stay whole.
func TestCodexSessionTreeBrowserCellNeverExceedsItsColumn(t *testing.T) {
	const id = "8199b283-4635-4e6a-acb0-be35e3af2606"
	for width := 18; width <= 44; width++ {
		for depth := 0; depth <= 8; depth++ {
			for _, role := range []string{"Spawn", "Review", "Guardian"} {
				row := sessionBrowserTreeRow{depth: depth, role: role, hasChildren: true}
				cell := sessionBrowserCell(row, id, width)
				if statsVisibleWidth(cell) > width || !strings.HasSuffix(cell, " "+role) || !strings.Contains(cell, "[+] ") {
					t.Fatalf("depth %d %s at %d columns: %q (%d cells)", depth, role, width, cell, statsVisibleWidth(cell))
				}
			}
		}
	}
}

const treeMissingParent = "8199b283-4635-4e6a-acb0-be35e3affff0"

// partialTreeLab holds a connected tree (P > C), an independent root F, an
// unconnected Guardian G whose parent never appeared, and an index row
// without a verified role for that parent.
func partialTreeLab(t *testing.T) *treeLab {
	t.Helper()
	lab := newTreeLab(t)
	lab.write(t, treeNode{id: treeF, role: "root", started: "2026-11-12T03:05:00Z", texts: []string{"independent"},
		calls: []treeCall{{response: "resp-f1", at: "2026-11-12T03:05:10Z", input: 60, cached: 20, output: 6}}})
	for _, node := range treeBasic()[:2] {
		lab.write(t, node)
	}
	// session_id names a thread that has no rollout: the index keeps a row for
	// it, and no usage cursor proves its role.
	lab.write(t, treeNode{id: treeG, role: "guardian", parent: treeMissingParent, root: treeMissingParent, started: "2026-11-12T03:02:00Z",
		texts: []string{"unconnected"}, calls: []treeCall{{response: "resp-g1", at: "2026-11-12T03:02:10Z", input: 30, cached: 20, output: 3}}})
	lab.scan(t)
	return lab
}

// A committed snapshot with unconnected nodes lists only
// the connected forest. Neither is a root, a child or a row of the list; both
// only make the tree partial.
func TestCodexSessionTreeBrowserLeavesUnconnectedNodesOutOfTheList(t *testing.T) {
	lab := partialTreeLab(t)

	for _, scope := range []string{"work", "all"} {
		snapshot := lab.browserSnapshot(t, scope)
		if node := snapshot.Tree.Node(codexKey(treeG)); node.Root != "" || node.Role != "guardian" {
			t.Fatalf("%s: the fixture lost its unconnected Guardian: %+v", scope, node)
		}
		if node := snapshot.Tree.Node(codexKey(treeMissingParent)); node.Root != "" || node.Role != "unknown" {
			t.Fatalf("%s: the fixture lost its unproven parent row: %+v", scope, node)
		}
		page := newSessionBrowserPage(scope, snapshot)
		state := newScopedSessionBrowserState(page)
		if got := visibleIDs(state); len(got) != 2 || got[0] != treeF || got[1] != treeP {
			t.Fatalf("%s: rows = %v, want only the two roots", scope, got)
		}
		expandAll(state, treeP, treeF, treeG, treeMissingParent)
		if got := visibleIDs(state); len(got) != 3 || got[2] != treeC {
			t.Fatalf("%s: opened rows = %v, want the roots and the connected child", scope, got)
		}
		for _, key := range []string{treeG, treeMissingParent} {
			if _, listed := state.forest.nodes[codexKey(key)]; listed {
				t.Fatalf("%s: unconnected %s entered the forest", scope, key)
			}
			if _, parented := state.forest.children[codexKey(key)]; parented {
				t.Fatalf("%s: unconnected %s became a parent", scope, key)
			}
		}
		if state.rootCount != 2 || !state.treeGap || state.rescan {
			t.Fatalf("%s: roots=%d treeGap=%v rescan=%v, want 2 roots, a gap and no rescan", scope, state.rootCount, state.treeGap, state.rescan)
		}
		text := strings.Join(renderBrowserLines(t, state, 80, 24), "\n")
		if !strings.Contains(text, "2 SESSIONS · Scope: "+scope) || strings.Count(text, sessionTreeLinksCopy) != 1 || strings.Contains(text, sessionTreeRescanCopy) {
			t.Fatalf("%s: frame:\n%s", scope, text)
		}
	}
}

// Zero proven roots asks for a rescan only when a selected row's role has to
// be read again. Children whose parent never appeared are unavailable links:
// a rescan does not help, so none is offered in any scope.
func TestCodexSessionTreeBrowserAsksForARescanOnlyWhenARoleNeedsRereading(t *testing.T) {
	const (
		linksOnly = "unresolved links only"
		legacy    = "a row needs rereading"
	)
	labs := map[string]*treeLab{}
	for name, node := range map[string]treeNode{
		// The parent is named, but the session itself is its own thread: no row
		// of the index lacks a proven role.
		linksOnly: {id: treeG, role: "guardian", parent: treeMissingParent, started: "2026-11-12T03:02:00Z",
			texts: []string{"unconnected"}, calls: []treeCall{{response: "resp-g1", at: "2026-11-12T03:02:10Z", input: 30, output: 3}}},
		legacy: {id: treeMissingParent, role: "root", started: "2026-11-12T03:02:00Z", texts: []string{"an old source"}},
	} {
		lab := newTreeLab(t)
		lab.write(t, node)
		if name == legacy {
			// Publish only the old index. A usage cursor can otherwise supply
			// the role for the same generation.
			ctx := context.Background()
			index, err := store.OpenSessions(ctx, lab.state)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { index.Close() })
			if _, err := session.Scan(ctx, index.DB, lab.home); err != nil {
				t.Fatal(err)
			}
			_, err = index.DB.Exec(`UPDATE session_metadata SET parser_version=?,record_facts=0;
UPDATE session_sources SET parser_version=?`, session.CodexTreeParserVersion-1, session.CodexTreeParserVersion-1)
			if err != nil {
				t.Fatal(err)
			}
		} else {
			lab.scan(t)
		}
		labs[name] = lab
	}
	for _, tc := range []struct {
		name   string
		rescan bool
	}{{linksOnly, false}, {legacy, true}} {
		for _, scope := range []string{"work", "all"} {
			page := newSessionBrowserPage(scope, labs[tc.name].browserSnapshot(t, scope))
			if len(page.forest.top) != 0 || page.rootCount != 0 || !page.treeGap || page.rescan != tc.rescan {
				t.Fatalf("%s/%s: roots=%d count=%d treeGap=%v rescan=%v, want no roots, a gap and rescan=%v",
					tc.name, scope, len(page.forest.top), page.rootCount, page.treeGap, page.rescan, tc.rescan)
			}
			for _, size := range [][2]int{{48, 10}, {80, 24}} {
				text := strings.Join(renderBrowserLines(t, newScopedSessionBrowserState(page), size[0], size[1]), "\n")
				if !strings.Contains(text, "0 SESSIONS · Scope: "+scope) || !strings.Contains(text, "s scope · q/esc quit") {
					t.Fatalf("%s/%s %dx%d lost the scope summary or the keys:\n%s", tc.name, scope, size[0], size[1], text)
				}
				asked := strings.Contains(text, sessionTreeRescanCopy)
				notice := sessionTreeLinksCopy
				if tc.rescan {
					notice = sessionTreeReindexCopy
				}
				if len(page.coverageGaps) > 0 {
					notice = "PARTIAL: classification and tree coverage"
				}
				if asked != tc.rescan || !strings.Contains(text, notice) {
					t.Fatalf("%s/%s %dx%d rescan copy shown=%v, want %v:\n%s", tc.name, scope, size[0], size[1], asked, tc.rescan, text)
				}
				if strings.Contains(text, "No indexed sessions.") {
					t.Fatalf("%s/%s %dx%d called an indexed selection empty:\n%s", tc.name, scope, size[0], size[1], text)
				}
				if !tc.rescan && scope == "all" && !strings.Contains(text, "No session roots in this selection.") {
					t.Fatalf("%s/%s: missing rootless empty state:\n%s", tc.name, scope, text)
				}
			}
		}
	}
}

// A title is made safe before it is used: one that holds only whitespace or
// control characters is no title, at any depth.
func TestCodexSessionTreeBrowserPreviewTreatsAnEmptyTitleAsNone(t *testing.T) {
	lab := deepLab(t)
	state := newScopedSessionBrowserState(lab.browserPage(t, "work"))
	meta := state.forest.nodes[codexKey(treeP)].meta
	p := usageTextPrimitives{}
	for _, title := range []string{"", "   ", "\t\n", "\x07\x1b[31m\x1b[0m  \u0085"} {
		meta.Title = title
		shallow := sessionBrowserPreview(meta, 120, p, sessionBrowserTreeRow{depth: 1})
		if !strings.Contains(shallow, "MODEL") || !strings.Contains(shallow, "PROJECT") || strings.Contains(shallow, "SELECTED · SELECTED") {
			t.Fatalf("title %q at depth 1: %q lost the node's own facts", title, shallow)
		}
		deep := sessionBrowserPreview(meta, 120, p, sessionBrowserTreeRow{depth: 4})
		if deep != "SELECTED · depth 4" {
			t.Fatalf("title %q at depth 4: %q, want the depth alone", title, deep)
		}
	}
	meta.Title = "  \x1b[31m逐笔核对\x1b[0m  "
	if got := sessionBrowserPreview(meta, 120, p, sessionBrowserTreeRow{depth: 1}); got != "SELECTED · 逐笔核对" {
		t.Fatalf("a real title = %q", got)
	}
}
