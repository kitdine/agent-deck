package session

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestCodexSessionTreeTypedIndexAndIndependentFork(t *testing.T) {
	ctx := context.Background()
	home, state := t.TempDir(), t.TempDir()
	index, err := store.OpenSessions(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	dir := filepath.Join(home, ".codex", "sessions")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		"root": `{"type":"session_meta","payload":{"id":"P","source":"cli"}}`,
		"child": `{"type":"session_meta","payload":{"id":"C","session_id":"P","source":{"subagent":{"thread_spawn":{"parent_thread_id":"P"}}}}}
{"type":"visible_user_prompt","timestamp":"2026-11-12T03:00:00Z","payload":{"text":"findable child"}}`,
		"review":    `{"type":"session_meta","payload":{"id":"G","parent_thread_id":"C","source":{"subagent":"review"}}}`,
		"fork":      `{"type":"session_meta","payload":{"id":"F","forked_from_id":"P","source":"cli"}}`,
		"cycle1":    `{"type":"session_meta","payload":{"id":"A","source":{"subagent":{"thread_spawn":{"parent_thread_id":"B"}}}}}`,
		"cycle2":    `{"type":"session_meta","payload":{"id":"B","source":{"subagent":{"thread_spawn":{"parent_thread_id":"A"}}}}}`,
		"missing":   `{"type":"session_meta","payload":{"id":"M","source":{"subagent":{"thread_spawn":{"parent_thread_id":"absent"}}}}}`,
		"conflict1": `{"type":"session_meta","payload":{"id":"D","source":{"subagent":{"thread_spawn":{"parent_thread_id":"P"}}}}}`,
		"conflict2": `{"type":"session_meta","payload":{"id":"D","source":{"subagent":{"thread_spawn":{"parent_thread_id":"F"}}}}}`,
	} {
		if err = os.WriteFile(filepath.Join(dir, path+".jsonl"), []byte(body+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = Scan(ctx, index.DB, home); err != nil {
		t.Fatal(err)
	}
	// Even an inherited meta appended after a checkpoint supplies no edge.
	f, err := os.OpenFile(filepath.Join(dir, "child.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(`{"type":"session_meta","payload":{"id":"C","source":{"subagent":{"thread_spawn":{"parent_thread_id":"F"}}}}}` + "\n")
	if closeErr := f.Close(); err != nil || closeErr != nil {
		t.Fatalf("append: %v %v", err, closeErr)
	}
	if _, err = Scan(ctx, index.DB, home); err != nil {
		t.Fatal(err)
	}
	if err = ReplaceDocuments(ctx, index.DB, "codex", "X", []Document{{Client: "codex", SessionID: "X", Kind: "user_prompt", Text: "older node"}}); err != nil {
		t.Fatal(err)
	}
	if _, err = index.DB.Exec(`UPDATE session_metadata SET parent_id='P' WHERE client='codex' AND session_id='X'`); err != nil {
		t.Fatal(err)
	}
	snapshot, err := ReadIndexSnapshot(ctx, index.DB, "findable")
	if err != nil || len(snapshot.Documents) != 1 || snapshot.Documents[0].SessionID != "C" {
		t.Fatalf("searchable child: %+v %v", snapshot.Documents, err)
	}
	if shown, err := Show(ctx, index.DB, "codex", "C"); err != nil || len(shown.Documents) != 1 {
		t.Fatalf("direct child read: %+v %v", shown, err)
	}
	tree := BuildTree(snapshot, CoreTreeSnapshot{}, home)
	for id, want := range map[string]TreeNode{
		"P": {Role: "root", Root: "P", Descendants: 2},
		"C": {Role: "spawn", Parent: "P", Root: "P", Depth: 1, Descendants: 1},
		"G": {Role: "review", Parent: "C", Root: "P", Depth: 2},
		"F": {Role: "root", Root: "F"},
	} {
		n := tree.Node(TreeKey{"codex", id})
		if n.Role != want.Role || n.Parent != want.Parent || n.Root != want.Root || n.Depth != want.Depth || n.Descendants != want.Descendants {
			t.Errorf("%s: %+v", id, n)
		}
	}
	for _, id := range []string{"A", "B", "M", "D", "X"} {
		n := tree.Node(TreeKey{"codex", id})
		if n.Root != "" || n.Parent != "" || len(n.Warnings) == 0 {
			t.Errorf("unproved link for %s: %+v", id, n)
		}
	}
	if claude := tree.Node(TreeKey{"claude", "C"}); claude.Root != "C" || claude.Role != "root" {
		t.Fatalf("cross-client edge: %+v", claude)
	}
}

func TestCodexSessionTreeDisagreedSourceAndUnreadablePrior(t *testing.T) {
	a, b, c := TreeKey{"codex", "a"}, TreeKey{"codex", "b"}, TreeKey{"codex", "c"}
	index := IndexSnapshot{treeSources: []treeEvidence{
		{key: a, path: "a", identity: "1", role: "root"},
		{key: b, path: "b", identity: "2", role: "spawn", parent: "a"},
		{key: c, path: "c", identity: "3"},
	}}
	tree := BuildTree(index, CoreTreeSnapshot{
		unreadable: map[string]bool{"a": true, "c": true},
		sources:    []treeEvidence{{key: b, path: "b", identity: "2", role: "spawn", parent: "c"}},
	}, "")
	if n := tree.Node(a); n.Root != "a" || len(n.Warnings) != 1 || n.Warnings[0] != TreeSourceUnreadable {
		t.Fatalf("known prior root: %+v", n)
	}
	if n := tree.Node(b); n.Root != "" || len(n.Warnings) != 1 || n.Warnings[0] != TreeUnresolved {
		t.Fatalf("contradictory cross-store parent: %+v", n)
	}
	if n := tree.Node(c); n.Root != "" || n.Role != "unknown" || len(n.Warnings) != 2 {
		t.Fatalf("source failure with unproved role: %+v", n)
	}
	moved := BuildTree(index, CoreTreeSnapshot{sources: []treeEvidence{{key: c, path: "c", identity: "new", role: "root"}}}, "")
	if n := moved.Node(c); n.Root != "" || !slices.Contains(n.Warnings, TreeUnresolved) {
		t.Fatalf("the old index copy borrowed the new source's role: %+v", n)
	}
	index.treeSources[1].parent = "c"
	unrooted := BuildTree(index, CoreTreeSnapshot{}, "")
	if n := unrooted.Node(b); n.Parent != "c" || n.Root != "" {
		t.Fatalf("the independent direct edge was lost with root coverage: %+v", n)
	}
}

func TestCodexSessionTreeRoleRewriteClearsSourceEvidence(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	index, err := store.OpenSessions(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	dir := filepath.Join(home, ".codex", "sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(dir, "child.jsonl")
	write := func(path, line string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(line+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	tree := func() Tree {
		t.Helper()
		if _, err := Scan(ctx, index.DB, home); err != nil {
			t.Fatal(err)
		}
		view, err := ReadIndexSnapshot(ctx, index.DB, "")
		if err != nil {
			t.Fatal(err)
		}
		return BuildTree(view, CoreTreeSnapshot{}, home)
	}
	write(filepath.Join(dir, "parent.jsonl"), `{"type":"session_meta","payload":{"id":"P","source":"cli"}}`)
	write(child, `{"type":"session_meta","payload":{"id":"C","source":{"subagent":{"thread_spawn":{"parent_thread_id":"P"}}}}}`)
	key, parent := TreeKey{"codex", "C"}, TreeKey{"codex", "P"}
	if n := tree().Node(key); n.Role != "spawn" || n.Parent != "P" || n.Root != "P" {
		t.Fatalf("originating spawn: %+v", n)
	}
	write(child, `{"type":"session_meta","payload":{"id":"C","source":"cli","forked_from_id":"P"}}`)
	asFork := tree()
	if n := asFork.Node(key); n.Role != "root" || n.Parent != "" || n.Root != "C" || len(asFork.Node(parent).Children) != 0 {
		t.Fatalf("retained spawn edge after rewrite: %+v", n)
	}
	write(child, `{"type":"visible_user_prompt","session_id":"C","timestamp":"2026-11-12T03:00:00Z","payload":{"text":"searchable old source"}}`)
	if n := tree().Node(key); n.Role != "unknown" || n.Parent != "" || n.Root != "" ||
		!slices.Equal(n.Warnings, []string{TreeUnresolved}) {
		t.Fatalf("retained role after losing the source witness: %+v", n)
	}
	if docs, err := Search(ctx, index.DB, "searchable"); err != nil || len(docs) != 1 || docs[0].SessionID != "C" {
		t.Fatalf("rewrite made legacy content unsearchable: %+v %v", docs, err)
	}
}

func TestCodexSessionTreeLegacyIndexEvidenceIsRecoveredByScan(t *testing.T) {
	ctx := context.Background()
	home, state := t.TempDir(), t.TempDir()
	index, err := store.OpenSessions(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	archive := filepath.Join(home, ".codex", "archived_sessions", "root.jsonl")
	active := filepath.Join(home, ".codex", "sessions", "helper.jsonl")
	write := func(path, meta string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(meta+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(archive, `{"type":"session_meta","payload":{"id":"P","source":"cli"}}`)
	scan := func() {
		t.Helper()
		if _, err := Scan(ctx, index.DB, home); err != nil {
			t.Fatal(err)
		}
	}
	node := func() TreeNode {
		t.Helper()
		view, err := ReadIndexSnapshot(ctx, index.DB, "")
		if err != nil {
			t.Fatal(err)
		}
		return BuildTree(view, CoreTreeSnapshot{}, home).Node(TreeKey{"codex", "P"})
	}
	scan()
	if _, err := index.DB.Exec(`UPDATE session_metadata SET parser_version=?, record_facts=0;
UPDATE session_sources SET parser_version=?`, CodexTreeParserVersion-1, CodexTreeParserVersion-1); err != nil {
		t.Fatal(err)
	}
	if n := node(); n.Role != "unknown" || n.Root != "" || !slices.Equal(n.Warnings, []string{TreeReindexRequired}) {
		t.Fatalf("legacy index: %+v", n)
	}
	write(active, `{"type":"session_meta","payload":{"id":"P","source":"vscode","thread_source":"subagent"}}`)
	sources, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	sources = slices.DeleteFunc(sources, func(source ingest.Source) bool { return source.Path != active })
	if len(sources) != 1 {
		t.Fatalf("found %d active sources", len(sources))
	}
	if _, err := ScanWithOptions(ctx, index.DB, home, ScanOptions{PreparedSources: sources, Batch: true}); err != nil {
		t.Fatal(err)
	}
	if n := node(); n.Role != "unknown" || n.Root != "" || !slices.Equal(n.Warnings, []string{TreeReindexRequired}) {
		t.Fatalf("the active batch hid a recoverable archived source: %+v", n)
	}
	scan()
	if n := node(); n.Role != "root" || n.Root != "P" || len(n.Warnings) != 0 {
		t.Fatalf("rescanned index: %+v", n)
	}
}

func TestCodexSessionTreeUnknownRoleEvidenceAcrossCopies(t *testing.T) {
	key, child := TreeKey{"codex", "P"}, TreeKey{"codex", "C"}
	old := treeEvidence{key: key, path: "old", identity: "old"}
	read := treeEvidence{key: key, path: "read", identity: "read", roleRead: true}
	known := treeEvidence{key: key, path: "known", identity: "known", role: "root"}
	linked := treeEvidence{key: child, path: "child", identity: "child", role: "spawn", parent: "P"}
	index := IndexSnapshot{treeSources: []treeEvidence{old, linked}}
	core := CoreTreeSnapshot{sources: []treeEvidence{read}, unreadable: map[string]bool{"read": true}}
	tree := BuildTree(index, core, "")
	if n := tree.Node(key); n.Role != "unknown" || n.Root != "" || !n.UnprovenRole() ||
		!slices.Equal(n.Warnings, []string{TreeReindexRequired, TreeSourceUnreadable}) {
		t.Fatalf("mixed copies with an unreadable current generation: %+v", n)
	}
	if n := tree.Node(child); n.Parent != "P" || n.Root != "" || !slices.Equal(n.Warnings, []string{TreeUnresolved}) {
		t.Fatalf("a verified parent edge was lost: %+v", n)
	}
	core.unreadable[old.path] = true
	if n := BuildTree(index, core, "").Node(key); !slices.Equal(n.Warnings, []string{TreeUnresolved, TreeSourceUnreadable}) {
		t.Fatalf("unreadable legacy sources offered a rescan: %+v", n)
	}
	index.treeSources = append(index.treeSources, known)
	tree = BuildTree(index, core, "")
	if n := tree.Node(child); n.Parent != "P" || n.Root != "P" || len(n.Warnings) != 0 {
		t.Fatalf("a copy with verified role did not connect the tree: %+v", n)
	}
	known.role, known.parent = "spawn", "other"
	core.sources = append(core.sources, known)
	tree = BuildTree(index, core, "")
	if n := tree.Node(key); n.UnprovenRole() || n.Root != "" || n.Parent != "" ||
		!slices.Equal(n.Warnings, []string{TreeUnresolved, TreeSourceUnreadable}) {
		t.Fatalf("conflicting roles supplied a usable proof: %+v", n)
	}
	if n := tree.Node(child); n.Parent != "" || n.Root != "" {
		t.Fatalf("a conflicting parent remained traversable: %+v", n)
	}
}

func TestCodexSessionTreeLegacyCopyAlreadyReadOrGone(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".codex", "archived_sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "old.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"event_msg","payload":{"type":"task_started"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	src := ingest.ObserveSource("codex", path, 0, info)
	key := TreeKey{"codex", "P"}
	old := treeEvidence{key: key, path: path, identity: src.Identity, size: src.Size,
		modified: src.ModifiedAt, changed: src.ChangedAt, prefix: ingest.PackPrefix("anchor", "same-complete-digest", false)}
	check := func(old, current treeEvidence, want string) {
		t.Helper()
		tree := BuildTree(IndexSnapshot{treeSources: []treeEvidence{old}}, CoreTreeSnapshot{sources: []treeEvidence{current}}, home)
		if n := tree.Node(key); n.Role != "unknown" || n.Root != "" || !slices.Equal(n.Warnings, []string{want}) {
			t.Fatalf("warnings = %v, want %s", n.Warnings, want)
		}
	}
	current := old
	current.roleRead = true
	check(old, current, TreeUnresolved) // One parser read the same path and generation.
	current.key = TreeKey{}
	check(old, current, TreeUnresolved) // A source checkpoint need not carry an owner.
	current.key = key
	t.Run("index checkpoint without session metadata", func(t *testing.T) {
		ctx := context.Background()
		index, err := store.OpenSessions(ctx, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer index.Close()
		if _, err := Scan(ctx, index.DB, home); err != nil {
			t.Fatal(err)
		}
		snapshot, err := ReadIndexSnapshot(ctx, index.DB, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(snapshot.Sessions) != 0 {
			t.Fatal("the rollout fixture produced session metadata")
		}
		tree := BuildTree(snapshot, CoreTreeSnapshot{sources: []treeEvidence{old}}, home)
		if n := tree.Node(key); !slices.Equal(n.Warnings, []string{TreeUnresolved}) {
			t.Fatalf("the old cursor ignored the index's source checkpoint: %+v", n)
		}
	})
	current.changed++
	current.prefix = ingest.PackPrefix("anchor", "changed-digest", false)
	check(old, current, TreeReindexRequired) // A different generation cannot cover it.
	current.path = filepath.Join(home, ".codex", "sessions", "copy.jsonl")
	current.prefix = old.prefix
	check(old, current, TreeUnresolved) // The captured bytes match across paths.
	stale := old
	stale.changed++
	stale.prefix = ingest.PackPrefix("anchor", "changed-digest", false)
	for _, tc := range []struct {
		name           string
		indexed, usage treeEvidence
	}{
		{"covered generation first", old, stale},
		{"pending generation first", stale, old},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The source observation is shared, but only the generation
			// that matches it is covered by the current copy's digest.
			tree := BuildTree(IndexSnapshot{treeSources: []treeEvidence{tc.indexed, current}},
				CoreTreeSnapshot{sources: []treeEvidence{tc.usage}}, home)
			if n := tree.Node(key); !slices.Equal(n.Warnings, []string{TreeReindexRequired}) {
				t.Fatalf("warnings = %v, want %s", n.Warnings, TreeReindexRequired)
			}
		})
	}
	current.prefix = ingest.PackPrefix("anchor", "same-complete-digest", true)
	check(old, current, TreeReindexRequired) // A partial capture cannot cover a copy.
	if err := os.WriteFile(path, []byte("{\"changed\":true}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	current.prefix = old.prefix
	check(old, current, TreeReindexRequired) // The legacy file has since changed.
	if err := os.Rename(path, path+".zst"); err != nil {
		t.Fatal(err)
	}
	check(old, current, TreeReindexRequired) // The compressed alias is present.
	if err := os.Remove(path + ".zst"); err != nil {
		t.Fatal(err)
	}
	check(old, current, TreeUnresolved) // The retained index cannot recover it.
}
