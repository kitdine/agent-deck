package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

const (
	TreeReindexRequired   = "session_tree_reindex_required"
	TreeUnresolved        = "session_tree_unresolved"
	TreeSourceUnreadable  = "source_unreadable"
	TreeOpeningUnresolved = "session_tree_opening_unresolved"
)

// TreeKey qualifies a session with its client. Equal IDs across clients
// never establish a relationship.
type TreeKey struct {
	Client, ID string
}

type TreeNode struct {
	Role              string
	Parent, Root      string
	Depth             int
	Children          []TreeKey
	Descendants       int
	Warnings          []string
	blocksParentChain bool
}

// UnprovenRole allows independent telemetry ownership to keep its classification
// while a rollout supplies neither a root nor an edge. Conflicting proofs and
// withdrawn projections cannot do so.
func (n TreeNode) UnprovenRole() bool {
	return n.Role == "unknown" && !n.blocksParentChain
}

type Tree struct {
	nodes map[TreeKey]TreeNode
	order []TreeKey // verified roots before their descendants
}

func (t Tree) Node(key TreeKey) TreeNode {
	if key.Client != "codex" {
		return TreeNode{Role: "root", Root: key.ID}
	}
	if node, found := t.nodes[key]; found {
		return node
	}
	return TreeNode{Role: "unknown", Warnings: []string{TreeReindexRequired}}
}

// Postorder visits connected nodes after their children. Unconnected nodes
// can be queried individually and never contribute to another node's sum.
func (t Tree) Postorder() []TreeKey {
	out := slices.Clone(t.order)
	slices.Reverse(out)
	return out
}

func (t Tree) Subtree(key TreeKey) []TreeKey {
	out := []TreeKey{key}
	for i := 0; i < len(out); i++ {
		out = append(out, t.Node(out[i]).Children...)
	}
	return out
}

type treeEvidence struct {
	key                    TreeKey
	path, identity, prefix string
	role, parent           string
	roleRead               bool
}

func indexTreeEvidence(client, id, path, identity, prefix string, version int64, facts RecordFacts, parent string) treeEvidence {
	e := treeEvidence{key: TreeKey{client, id}, path: path, identity: identity, prefix: prefix,
		roleRead: version >= CodexTreeParserVersion}
	switch facts & codexTreeRoles {
	case FactCodexTreeRoot:
		e.role = "root"
	case FactCodexTreeSpawn:
		e.role = "spawn"
	case FactCodexTreeGuardian:
		e.role = "guardian"
	case FactCodexTreeReview:
		e.role = "review"
	}
	if facts&FactCodexTreeParent != 0 {
		e.parent = ingest.CodexThreadID(parent)
	}
	return e
}

// CoreTreeSnapshot is the minimum projection from the already committed usage
// source cursors. The source locators remain private to topology assembly.
type CoreTreeSnapshot struct {
	Epoch, Revision int64
	Database        string `json:"-"`
	sources         []treeEvidence
	telemetryRoots  map[TreeKey]bool
	unreadable      map[string]bool
	OpeningGaps     map[TreeKey]bool
	UsageGaps       map[TreeKey]string
}

func (s CoreTreeSnapshot) TelemetryOwns(key TreeKey) bool {
	return s.telemetryRoots[key]
}

// ReadCoreTree reads within the caller's core transaction. No rollout paths
// are opened. Cursors from pre-attribution writers supply no role or edge.
func ReadCoreTree(ctx context.Context, tx *sql.Tx, home string) (CoreTreeSnapshot, error) {
	var out CoreTreeSnapshot
	var hasGeneration, hasTelemetry bool
	err := tx.QueryRowContext(ctx, `SELECT file,EXISTS(SELECT 1 FROM sqlite_schema WHERE name='serving_generation'),
EXISTS(SELECT 1 FROM sqlite_schema WHERE name='telemetry_sessions') FROM pragma_database_list WHERE name='main'`).
		Scan(&out.Database, &hasGeneration, &hasTelemetry)
	if err != nil {
		return out, err
	}
	if hasGeneration {
		err = tx.QueryRowContext(ctx, `SELECT d.epoch,g.revision FROM derived_snapshot_generation d JOIN serving_generation g USING(singleton) WHERE d.singleton=1`).Scan(&out.Epoch, &out.Revision)
		if err != nil {
			return out, err
		}
	}
	out.unreadable = map[string]bool{}
	usageFailures := map[string]bool{}
	failures, err := tx.QueryContext(ctx, `SELECT key,value FROM settings WHERE key IN ('scan.source_failures.usage','scan.source_failures.session')`)
	if err != nil {
		return out, err
	}
	for failures.Next() {
		var key, raw string
		if err = failures.Scan(&key, &raw); err != nil {
			failures.Close()
			return out, err
		}
		var values map[string]ingest.FailedGeneration
		if json.Unmarshal([]byte(raw), &values) != nil {
			continue
		}
		for path, failure := range values {
			if failure.Generation != "" && failure.Issue.Reason != "" {
				out.unreadable[path] = true
				if key == "scan.source_failures.usage" {
					usageFailures[path] = true
				}
			}
		}
	}
	if err = failures.Close(); err != nil {
		return out, err
	}
	query := `SELECT path,identity,prefix_hash,COALESCE(session_id,''),COALESCE(turn_id,''),parser_version,0
FROM usage_source_files`
	var args []any
	if hasTelemetry {
		// This is the ownership marker used by the existing telemetry
		// projection. JSONL admission withdraws it with the contributions.
		// Read it in the same transaction and batch as the file checkpoints.
		query += `
UNION ALL SELECT '', '', '', session_id, '', 0, 1
FROM telemetry_sessions WHERE client='codex' AND source_kind=?`
		args = append(args, store.TelemetrySessionSourceKind)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	out.OpeningGaps = map[TreeKey]bool{}
	out.UsageGaps = map[TreeKey]string{}
	out.telemetryRoots = map[TreeKey]bool{}
	for rows.Next() {
		var path, identity, prefix, id, cursor string
		var version int
		var telemetry bool
		if err := rows.Scan(&path, &identity, &prefix, &id, &cursor, &version, &telemetry); err != nil {
			return out, err
		}
		if telemetry {
			if id != "" {
				out.telemetryRoots[TreeKey{"codex", id}] = true
			}
			continue
		}
		e := treeEvidence{key: TreeKey{"codex", id}, path: path, identity: identity, prefix: prefix}
		var proof struct {
			Rollout struct {
				Meta    ingest.CodexRolloutMeta
				Opening bool
				Gap     struct{ Records int64 } `json:"opening_gap"`
			}
		}
		raw, encoded := strings.CutPrefix(cursor, "codex-signal-cursor:")
		if version >= 11 && encoded && json.Unmarshal([]byte(raw), &proof) == nil &&
			proof.Rollout.Meta.Owner != "" && proof.Rollout.Meta.Owner == id {
			switch proof.Rollout.Meta.Role {
			case "root", "spawn", "guardian", "review":
				e.role, e.parent = proof.Rollout.Meta.Role, ingest.CodexThreadID(proof.Rollout.Meta.Parent)
			case "unknown":
				// A compatible owner cursor can explicitly say that the
				// rollout did not identify its role.
				e.roleRead = true
			}
			if proof.Rollout.Opening || proof.Rollout.Gap.Records > 0 {
				out.OpeningGaps[e.key] = true
			}
		}
		if e.role == "" && ingest.SourceClient(home, path) != "codex" {
			continue
		}
		if id != "" {
			out.sources = append(out.sources, e)
			if usageFailures[path] {
				out.UsageGaps[e.key] = TreeSourceUnreadable
			}
		}
	}
	return out, rows.Err()
}

// BuildTree resolves verified links in client-qualified space. Conflicting
// copies supply no traversable link. Pending or unreadable sources can still
// contribute their last published compatible proof.
func BuildTree(index IndexSnapshot, core CoreTreeSnapshot) Tree {
	type candidate struct {
		role, parent                string
		conflict, failure, roleRead bool
		rollout, projectedTelemetry bool
	}
	proofs := map[TreeKey]candidate{}
	paths := map[string][]treeEvidence{}
	for _, e := range index.treeSources {
		paths[e.path] = append(paths[e.path], e)
	}
	for _, e := range core.sources {
		if e.role == "" {
			continue
		}
		indexed := paths[e.path]
		for _, prior := range indexed {
			// Legacy index sources could contain additional inherited IDs.
			// They cannot contradict the source owner on identity alone.
			claimsOwner := prior.role != "" || prior.key == e.key || len(indexed) == 1
			if !claimsOwner || (prior.key == e.key && (prior.identity == e.identity || sameTreePrefix(prior.prefix, e.prefix))) {
				continue
			}
			for _, key := range []TreeKey{prior.key, e.key} {
				p := proofs[key]
				p.conflict = true
				proofs[key] = p
			}
		}
	}
	for _, sources := range [][]treeEvidence{index.treeSources, core.sources} {
		for _, e := range sources {
			p := proofs[e.key]
			if IsTelemetrySource(e.path) {
				p.projectedTelemetry = p.projectedTelemetry ||
					e.path == TelemetrySourcePath(e.key.Client, e.key.ID) && e.path == e.identity
				proofs[e.key] = p
				continue
			}
			p.rollout = true
			p.failure = p.failure || core.unreadable[e.path]
			p.roleRead = p.roleRead || e.roleRead
			if e.role != "" && e.role != "unknown" {
				if p.role != "" && p.role != e.role ||
					p.parent != "" && e.parent != "" && p.parent != e.parent {
					p.conflict = true
				}
				p.role = e.role
				if e.parent != "" {
					p.parent = e.parent
				}
			}
			proofs[e.key] = p
		}
	}
	for key := range core.telemetryRoots {
		p := proofs[key]
		// Every file copy outranks the synthetic projection. Only verified
		// rollout evidence can supply a role once a file owns the node.
		if !p.rollout && !p.conflict {
			p.role = "root"
			proofs[key] = p
		}
	}
	nodes := make(map[TreeKey]TreeNode, len(proofs))
	for key, proof := range proofs {
		n := TreeNode{Role: proof.role, Parent: proof.parent}
		switch {
		case proof.conflict || proof.role == "" && proof.projectedTelemetry && !proof.rollout:
			n.Role, n.Parent, n.blocksParentChain = "unknown", "", true
			n.Warnings = append(n.Warnings, TreeUnresolved)
		case proof.role == "" && proof.roleRead:
			n.Role, n.Parent = "unknown", ""
			n.Warnings = append(n.Warnings, TreeUnresolved)
		case proof.role == "":
			n.Role, n.Parent = "unknown", ""
			n.Warnings = append(n.Warnings, TreeReindexRequired)
		case proof.role == "root":
			n.Parent, n.Root = "", key.ID
		}
		if proof.failure {
			n.Warnings = append(n.Warnings, TreeSourceUnreadable)
		}
		nodes[key] = n
	}
	tree := Tree{nodes: nodes}
	tree.connect()
	return tree
}

func sameTreePrefix(a, b string) bool {
	_, x, _ := ingest.UnpackPrefix(a)
	_, y, _ := ingest.UnpackPrefix(b)
	x, _, _ = strings.Cut(x, ".")
	y, _, _ = strings.Cut(y, ".")
	return x != "" && x == y
}

func (t *Tree) connect() {
	resolved := make(map[TreeKey]bool, len(t.nodes))
	visiting := make(map[TreeKey]bool)
	brokenChain := make(map[TreeKey]bool)
	var roots []TreeKey
	children := map[TreeKey][]TreeKey{}
	for key, node := range t.nodes {
		if node.Root == key.ID && key.ID != "" {
			roots = append(roots, key)
			resolved[key] = true
		}
	}
	for start := range t.nodes {
		var path []TreeKey
		key := start
		for !resolved[key] && !visiting[key] {
			node, found := t.nodes[key]
			if !found || key.ID == "" {
				break
			}
			visiting[key] = true
			path = append(path, key)
			key = TreeKey{key.Client, node.Parent}
		}
		parent := t.nodes[key]
		broken := visiting[key] || brokenChain[key]
		for i := len(path) - 1; i >= 0; i-- {
			key := path[i]
			node := t.nodes[key]
			broken = broken || node.blocksParentChain
			if parent.Root != "" {
				node.Root, node.Depth = parent.Root, parent.Depth+1
				p := TreeKey{key.Client, node.Parent}
				children[p] = append(children[p], key)
			} else {
				if _, available := t.nodes[TreeKey{key.Client, node.Parent}]; !available || broken {
					node.Parent = ""
				}
				if node.Role != "unknown" {
					node.Warnings = append(node.Warnings, TreeUnresolved)
				}
			}
			t.nodes[key] = node
			parent = node
			resolved[key] = true
			brokenChain[key] = broken
			delete(visiting, key)
		}
	}
	sortKeys := func(keys []TreeKey) {
		slices.SortFunc(keys, func(a, b TreeKey) int {
			if a.Client != b.Client {
				return strings.Compare(a.Client, b.Client)
			}
			return strings.Compare(a.ID, b.ID)
		})
	}
	sortKeys(roots)
	t.order = roots
	for i := 0; i < len(t.order); i++ {
		key := t.order[i]
		node := t.nodes[key]
		sortKeys(children[key])
		node.Children = children[key]
		t.nodes[key] = node
		t.order = append(t.order, node.Children...)
	}
	for i := len(t.order) - 1; i >= 0; i-- {
		key := t.order[i]
		node := t.nodes[key]
		for _, child := range node.Children {
			node.Descendants += 1 + t.nodes[child].Descendants
		}
		t.nodes[key] = node
	}
}
