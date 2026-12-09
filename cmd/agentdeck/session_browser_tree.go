package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/sessionorigin"
)

// The browser shows the committed session forest of one scope selection. Only
// verified roots start the list; opening a branch reveals its next level. A
// node whose relation to a root is not proven never enters this list, and its
// usage stays reachable through `session show` and `usage sessions`.

type sessionBrowserNode struct {
	meta  session.Metadata
	class string
	scope string
}

// sessionBrowserForest is the immutable graph snapshot of one selection.
type sessionBrowserForest struct {
	nodes    map[session.TreeKey]sessionBrowserNode
	tree     session.Tree
	top      []session.TreeKey
	children map[session.TreeKey][]session.TreeKey
}

// sessionBrowserTreeRow is one visible row of the expanded forest.
type sessionBrowserTreeRow struct {
	key         session.TreeKey
	depth       int
	role        string
	hasChildren bool
	expanded    bool
}

func newSessionBrowserForest(snapshot sessionorigin.Snapshot) *sessionBrowserForest {
	forest := &sessionBrowserForest{
		nodes: map[session.TreeKey]sessionBrowserNode{}, tree: snapshot.Tree,
		children: map[session.TreeKey][]session.TreeKey{},
	}
	add := func(value sessionorigin.SelectedSession) {
		key := session.TreeKey{Client: value.Client, ID: value.SessionID}
		// A tree is selected, and so labeled, by its root's class: a Guardian
		// under a Work root is shown as Work, whatever its own class reads.
		scope := snapshot.TreeScope(value.Client, value.SessionID)
		forest.nodes[key] = sessionBrowserNode{meta: value.Metadata, class: scope, scope: scope}
	}
	for _, value := range snapshot.Sessions {
		add(value)
	}
	for _, value := range snapshot.Roots {
		add(value)
	}
	for key := range forest.nodes {
		node := snapshot.Tree.Node(key)
		if node.Root == "" {
			// An unconnected Codex node has no place in a tree.
			delete(forest.nodes, key)
		}
	}
	for key := range forest.nodes {
		node := snapshot.Tree.Node(key)
		parent := session.TreeKey{Client: key.Client, ID: node.Parent}
		if _, found := forest.nodes[parent]; node.Parent != "" && found {
			forest.children[parent] = append(forest.children[parent], key)
		} else {
			// A root, or a node whose parent row is not in this selection.
			forest.top = append(forest.top, key)
		}
	}
	forest.sortKeys(forest.top)
	for _, keys := range forest.children {
		forest.sortKeys(keys)
	}
	return forest
}

// sortKeys orders siblings by last activity, newest first, then by full ID.
func (f *sessionBrowserForest) sortKeys(keys []session.TreeKey) {
	slices.SortFunc(keys, func(a, b session.TreeKey) int {
		if order := sessionBrowserLastCompare(f.nodes[a].meta.LastAt, f.nodes[b].meta.LastAt); order != 0 {
			return order
		}
		if a.Client != b.Client {
			return strings.Compare(a.Client, b.Client)
		}
		return strings.Compare(a.ID, b.ID)
	})
}

// sessionBrowserLastCompare is negative when a is newer than b. A missing
// time sorts after every known time.
func sessionBrowserLastCompare(a, b string) int {
	left, leftErr := time.Parse(time.RFC3339Nano, a)
	right, rightErr := time.Parse(time.RFC3339Nano, b)
	switch {
	case leftErr != nil && rightErr != nil:
		return strings.Compare(b, a)
	case leftErr != nil:
		return 1
	case rightErr != nil:
		return -1
	case left.After(right):
		return -1
	case left.Before(right):
		return 1
	}
	return 0
}

// visible flattens the forest depth-first under the opened branches.
func (f *sessionBrowserForest) visible(expanded map[session.TreeKey]bool) []sessionBrowserTreeRow {
	var rows []sessionBrowserTreeRow
	var walk func(key session.TreeKey, depth int)
	walk = func(key session.TreeKey, depth int) {
		children := f.children[key]
		row := sessionBrowserTreeRow{key: key, depth: depth, role: sessionTreeRoleLabel(f.tree.Node(key).Role), hasChildren: len(children) > 0, expanded: expanded[key]}
		rows = append(rows, row)
		if row.hasChildren && row.expanded {
			for _, child := range children {
				walk(child, depth+1)
			}
		}
	}
	for _, key := range f.top {
		walk(key, 0)
	}
	return rows
}

// sessionBrowserCell is the SESSION cell of a tree row within width columns:
// indent or depth label, branch mark, ID and the edge role. The role is never
// shortened and the ID keeps at least its first character and an ellipsis.
func sessionBrowserCell(row sessionBrowserTreeRow, id string, width int) string {
	marker := ""
	if row.hasChildren {
		marker = "[+] "
		if row.expanded {
			marker = "[-] "
		}
	}
	suffix := ""
	if row.role != "" {
		suffix = " " + row.role
	}
	budget := max(0, width-len(marker)-len(suffix)-2)
	indent := strings.Repeat(" ", min(row.depth*2, budget))
	if row.depth > 3 {
		indent = ""
		for _, label := range []string{fmt.Sprintf("depth %d ", row.depth), fmt.Sprintf("d%d ", row.depth)} {
			if len(label) <= budget {
				indent = label
				break
			}
		}
	}
	return indent + marker + statsFit(id, max(0, width-len(indent)-len(marker)-len(suffix))) + suffix
}

// sessionBrowserTreeFacts are the relation facts the viewer overview adds.
type sessionBrowserTreeFacts struct {
	role, parent, root, scope string
}

func (f *sessionBrowserForest) facts(key session.TreeKey) *sessionBrowserTreeFacts {
	if f == nil || key.Client != "codex" {
		return nil
	}
	return newSessionTreeFacts(f.tree, key, f.nodes[key].scope)
}

func newSessionTreeFacts(tree session.Tree, key session.TreeKey, scope string) *sessionBrowserTreeFacts {
	if key.Client != "codex" {
		return nil
	}
	node := tree.Node(key)
	facts := &sessionBrowserTreeFacts{role: node.Role, parent: node.Parent, root: node.Root, scope: scope}
	if facts.scope == "" {
		facts.scope = sessionorigin.ClassUnknown
	}
	return facts
}

// overviewRows are the ROLE, PARENT, ROOT and SCOPE rows. A relation that is
// not proven reads "unavailable"; a root has no parent.
func (f *sessionBrowserTreeFacts) overviewRows() []sessionViewerRow {
	role := "Unknown"
	switch f.role {
	case "root":
		role = "Root"
	case "spawn", "guardian", "review":
		role = sessionTreeRoleLabel(f.role)
	}
	parent, root := f.parent, f.root
	if parent == "" {
		parent = "unavailable"
		if f.role == "root" {
			parent = "none"
		}
	}
	if root == "" {
		root = "unavailable"
	}
	scope := map[string]string{sessionorigin.ClassWork: "Work", sessionorigin.ClassAuxiliary: "Auxiliary"}[f.scope]
	if scope == "" {
		scope = "Unknown"
	}
	row := func(identity, label, value string) sessionViewerRow {
		return sessionViewerRow{Identity: identity, Label: label, Value: sessionViewerKnown(value), LabelColor: usageColorBrand, ValueColor: usageColorBrand}
	}
	return []sessionViewerRow{
		row("tree-role", "ROLE", role), row("tree-parent", "PARENT", parent),
		row("tree-root", "ROOT", root), row("tree-scope", "SCOPE", scope),
	}
}

// withSessionTreeOverview appends the relation rows to the overview page of a
// loaded session. Other sections pass through unchanged.
func withSessionTreeOverview(load sessionViewerLoad, facts *sessionBrowserTreeFacts) sessionViewerLoad {
	if facts == nil {
		return load
	}
	return func(ctx context.Context, section sessionViewerSection, page, limit int) (sessionViewerPage, error) {
		result, err := load(ctx, section, page, limit)
		if err != nil || section != viewerOverview {
			return result, err
		}
		result.Rows = append(slices.Clone(result.Rows), facts.overviewRows()...)
		result.Total = len(result.Rows)
		return result, nil
	}
}
