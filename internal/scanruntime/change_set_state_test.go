package scanruntime

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/usage"
)

func TestChangeSetEvidenceReplacementRemovesSupersededManifests(t *testing.T) {
	ctx := t.Context()
	core, _, rows := changeArchives(t, 1)
	registry := changeRegistry()
	path := rows[0].Key
	var previous uint64
	for round := 0; round < 3; round++ {
		req := replayRequest{replayTarget{path.Client, "first"}, ingest.ReasonEvidence, fmt.Sprintf("proof-%d", round)}
		changeTx(t, core.DB, func(tx *sql.Tx) error {
			_, err := registerReplay(ctx, tx, registry, ingest.DomainUsage, rows, req)
			return err
		})
		capture := readChangeReplay(t, core.DB, path, "first", ingest.DomainUsage)
		if capture.SessionGeneration <= previous {
			t.Fatalf("round %d did not advance generation: previous=%d capture=%+v", round, previous, capture)
		}
		previous = capture.SessionGeneration

		var total, orphaned int
		err := core.DB.QueryRow(`SELECT count(*), count(*) FILTER (WHERE p.generation IS NULL)
			FROM settings s LEFT JOIN usage_replay_pending p
			  ON s.key='scan.replay-members.'||p.generation AND p.target_kind='session'
			WHERE s.key GLOB 'scan.replay-members.*'`).Scan(&total, &orphaned)
		if err != nil || total != 2 || orphaned != 0 {
			t.Errorf("round %d manifests=%d, orphaned=%d, error=%v", round, total, orphaned, err)
		}
	}
}

func TestChangeSetWriterMembersCompleteUnboundRequest(t *testing.T) {
	ctx := t.Context()
	core, _ := changeStores(t, t.TempDir())
	home := t.TempDir()
	a := sourceid.PathKey(sourceid.Claude, sourceid.Transcript, filepath.Join(home, "first.jsonl"))
	b := sourceid.PathKey(sourceid.Claude, sourceid.Transcript, filepath.Join(home, "second.jsonl"))
	changeTx(t, core.DB, func(tx *sql.Tx) error {
		if err := ingest.MarkSessionReplay(ctx, tx, a.Client, "S", ingest.DomainUsage, ingest.ReasonEvidence); err != nil {
			return err
		}
		return ingest.MarkReplay(ctx, tx, b, ingest.DomainUsage, ingest.ReasonEvidence)
	})

	// Only the writer supplies the member relationship. There are no
	// checkpoints or bound manifests for this legacy T1 request.
	sets, err := ingest.PendingReplaySets(ctx, core.DB, ingest.DomainUsage)
	if err != nil || len(sets) != 0 {
		t.Fatalf("expected unbound request, got %+v, error=%v", sets, err)
	}
	members := []sourceid.Key{a, b}
	for i, key := range members {
		capture := readChangeReplay(t, core.DB, key, "S", ingest.DomainUsage)
		if capture.SessionGeneration == 0 {
			t.Fatalf("session request missing before member %d", i+1)
		}
		changeTx(t, core.DB, func(tx *sql.Tx) error {
			return ingest.CompleteUsageReplayWithMembers(ctx, tx, key, capture, members)
		})
		var remaining int
		err := core.DB.QueryRow("SELECT count(*) FROM usage_replay_pending WHERE target_kind='session'").Scan(&remaining)
		if err != nil || remaining != 1-i {
			t.Fatalf("after %d completions session rows=%d, want %d, error=%v", i+1, remaining, 1-i, err)
		}
	}
}

func TestChangeSetReducedRedispatchPreservesUnreadMember(t *testing.T) {
	ctx := t.Context()
	home, root := t.TempDir(), t.TempDir()
	core, index := changeStores(t, root)
	first := writeServingSource(t, home, "shared", time.Now(), 3)
	second := filepath.Join(home, ".codex", "archived_sessions", "second.jsonl")
	if err := os.MkdirAll(filepath.Dir(second), 0700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, data, 0600); err != nil {
		t.Fatal(err)
	}
	a := sourceid.PathKey(sourceid.Codex, sourceid.Transcript, first)
	b := sourceid.PathKey(sourceid.Codex, sourceid.Transcript, second)
	rows := []ingest.SourceRow{{Key: a, Session: "shared"}, {Key: b, Session: "shared"}}
	req := replayRequest{replayTarget{sourceid.Codex, "shared"}, ingest.ReasonEvidence, "same-proof"}
	registry := changeRegistry()
	makePlan := func(withUsage bool) *changeSet {
		t.Helper()
		src, err := ingest.Discover(home)
		if err != nil {
			t.Fatal(err)
		}
		var service *usage.Service
		if withUsage {
			service = usage.New(core, home)
		}
		c, err := planChanges(ctx, registry, src, home, service, index.DB, nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if err := makePlan(true).dispatchReplay(ctx, core, index, registry, rows, req); err != nil {
		t.Fatal(err)
	}

	initialUsage := readChangeReplay(t, core.DB, b, "shared", ingest.DomainUsage)
	initialSession := readChangeReplay(t, index.DB, b, "shared", ingest.DomainSession)
	if initialUsage.SessionGeneration == 0 || initialSession.SessionGeneration == 0 {
		t.Fatal("missing initial barriers")
	}
	away := filepath.Join(t.TempDir(), "second.jsonl")
	if err := os.Rename(second, away); err != nil {
		t.Fatal(err)
	}
	core.Close()
	index.Close()
	core, index = changeStores(t, root)

	if err := makePlan(true).dispatchReplay(ctx, core, index, registry, rows[:1], req); err != nil {
		t.Fatal(err)
	}
	completeSession := func(key sourceid.Key) {
		t.Helper()
		c := makePlan(false)
		if _, err := session.Scan(ctx, index.DB, home); err != nil {
			t.Fatal(err)
		}
		changeTx(t, index.DB, func(tx *sql.Tx) error { return c.completeSessionReplay(ctx, tx, registry, key) })
	}
	completeSession(a)
	changeScan(t, core, home, 1, 3)
	if got := readChangeReplay(t, core.DB, b, "shared", ingest.DomainUsage); got != initialUsage {
		t.Errorf("missing member lost its usage barrier: before=%+v after=%+v", initialUsage, got)
	}
	if got := readChangeReplay(t, index.DB, b, "shared", ingest.DomainSession); got != initialSession {
		t.Errorf("missing member lost its session barrier: before=%+v after=%+v", initialSession, got)
	}

	if err := os.Rename(away, second); err != nil {
		t.Fatal(err)
	}
	completeSession(b)
	changeScan(t, core, home, 1, 3)
	for _, stored := range []struct {
		db    *sql.DB
		table string
	}{{core.DB, "usage_replay_pending"}, {index.DB, "session_replay_pending"}} {
		var remaining int
		if err := stored.db.QueryRow("SELECT count(*) FROM " + stored.table).Scan(&remaining); err != nil || remaining != 0 {
			t.Errorf("returned member did not settle %s: rows=%d, error=%v", stored.table, remaining, err)
		}
	}
}

func TestChangeSetOffDiskUnreadCompanionProofStaysPending(t *testing.T) {
	old := companionItem{
		key:        sourceid.PathKey(sourceid.Claude, sourceid.Sidecar, "/project/A/subagents/model-calls/part.jsonl.record"),
		target:     replayTarget{sourceid.Claude, "A"},
		generation: "same-bytes",
		proof:      "old-index",
		state:      companionComplete,
	}
	current := old
	current.proof = "new-index"
	current.state = companionUnread
	plan := planCompanions(nil, nil, []companionItem{old}, []companionItem{current})
	if plan.settled() || plan.complete() || len(plan.items) != 1 || plan.items[0] != current {
		t.Fatalf("old completed proof hid unread off-disk proof: settled=%v complete=%v items=%+v", plan.settled(), plan.complete(), plan.items)
	}
}
