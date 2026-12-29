package scanruntime

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/usage"
)

func readChangeReplay(t *testing.T, db *sql.DB, key sourceid.Key, id string, d ingest.Domain) ingest.ReplayCapture {
	t.Helper()
	cap, err := ingest.CaptureReplay(t.Context(), db, key, id, d)
	if err != nil {
		t.Fatal(err)
	}
	return cap
}

func TestChangeSetUncommittedMember(t *testing.T) {
	t.Run("new", func(t *testing.T) { checkUncommittedMember(t, false) })
	t.Run("previous-receipt", func(t *testing.T) { checkUncommittedMember(t, true) })
}
func checkUncommittedMember(t *testing.T, legacy bool) {
	ctx := t.Context()
	home, root := t.TempDir(), t.TempDir()
	core, index := changeStores(t, root)
	path := writeServingSource(t, home, "source-session", time.Now(), 3)
	changeScan(t, core, home, 1, 3)
	original, err := ingest.Discover(home)
	if err != nil || len(original) != 1 {
		t.Fatalf("original: %v %v", original, err)
	}
	late := filepath.Join(home, ".codex", "archived_sessions", "late.jsonl")
	if err := os.MkdirAll(filepath.Dir(late), 0700); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(late, body, 0600); err != nil {
		t.Fatal(err)
	}
	source := sourceid.PathKey(sourceid.Codex, sourceid.Transcript, path)
	member := sourceid.PathKey(sourceid.Codex, sourceid.Transcript, late)
	req := replayRequest{replayTarget{sourceid.Codex, "source-session"}, ingest.ReasonEvidence, "two-members"}
	rows := []ingest.SourceRow{{Key: source, Session: req.target.session}, {Key: member, Session: req.target.session}}
	register := func() {
		changeTx(t, core.DB, func(tx *sql.Tx) error {
			_, err := registerReplay(ctx, tx, changeRegistry(), ingest.DomainUsage, rows, req)
			return err
		})
	}
	if legacy {
		// Recreate the previous dispatch protocol using the public T1 marks,
		// without the explicit manifest. The old checkpoint can then settle early.
		changeTx(t, core.DB, func(tx *sql.Tx) error {
			r := changeRegistry()
			sets, err := replayClosure(ctx, r, ingest.DomainUsage, rows, req.target)
			if err != nil {
				return err
			}
			k, v, err := dispatchReceipt(req, sets, 0)
			if err != nil {
				return err
			}
			if err := r.MarkSessionReplayWithEvidence(ctx, tx, source.Client, req.target.session, ingest.DomainUsage, req.reason, req.digest); err != nil {
				return err
			}
			if err := ingest.MarkReplayWithEvidence(ctx, tx, member, ingest.DomainUsage, req.reason, req.digest); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, saveReplayReceipt, k, v)
			return err
		})
	} else {
		register()
	}
	first := readChangeReplay(t, core.DB, member, req.target.session, ingest.DomainUsage)
	if first.SourceGeneration == 0 || first.SessionGeneration == 0 {
		t.Fatalf("initial replay: %+v", first)
	}
	s := usage.New(core, home)
	s.MachineIdentity = func(context.Context) (string, error) { return "synthetic", nil }
	s.PreparedSources = original
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	mid := readChangeReplay(t, core.DB, member, req.target.session, ingest.DomainUsage)
	core.Close()
	index.Close()
	core, index = changeStores(t, root)
	register()
	after := readChangeReplay(t, core.DB, member, req.target.session, ingest.DomainUsage)
	if legacy {
		if mid.SessionGeneration != 0 || after.SessionGeneration == 0 || after.SourceGeneration != first.SourceGeneration {
			t.Fatalf("old receipt suppressed recovery: %+v -> %+v", mid, after)
		}
	} else if mid.SessionGeneration != first.SessionGeneration || after.SessionGeneration != first.SessionGeneration {
		t.Fatalf("new member has not been read but owning session marker disappeared and receipt suppresses re-registration: before=%+v after first batch=%+v after restart=%+v", first, mid, after)
	}

	if !legacy && readChangeReplay(t, core.DB, source, req.target.session, ingest.DomainUsage).Pending() {
		t.Fatal("completed sibling reopened")
	}
	changeScan(t, core, home, 1, 3)
	if got := readChangeReplay(t, core.DB, member, req.target.session, ingest.DomainUsage); got.Pending() {
		t.Fatalf("fresh checkpoint did not settle session: %+v", got)
	}
	register()
	if readChangeReplay(t, core.DB, source, req.target.session, ingest.DomainUsage).Pending() || readChangeReplay(t, core.DB, member, req.target.session, ingest.DomainUsage).Pending() {
		t.Fatal("completed closure reissued")
	}
}

func TestChangeSetUsageOnlyGroup(t *testing.T) {
	core, home, rows := changeArchives(t, 1)
	ctx := t.Context()
	req := replayRequest{replayTarget{sourceid.Claude, "first"}, ingest.ReasonEvidence, "late"}
	src, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	registry := changeRegistry()
	c, err := planChanges(ctx, registry, src, home, usage.New(core, home), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.usage.NeedsBody(rows[0].Key.Stored) {
		t.Fatal("expected stable archive")
	}
	c.groups = nil
	if err = c.dispatchUsageReplay(ctx, core, registry, rows, req); !errors.Is(err, errReplayGroupUnsupported) {
		t.Fatalf("missing partial: %v", err)
	}
	before := readChangeReplay(t, core.DB, rows[0].Key, "first", ingest.DomainUsage)
	if before.SessionGeneration == 0 || before.SourceGeneration == 0 {
		t.Fatalf("missing resumable request: %+v", before)
	}
	// Start a fresh planner without passing back the original evidence.
	service := usage.New(core, home)
	service.PreparedSources = src
	writer := new(changeGroupWriter)
	c, err = planChanges(ctx, registry, src, home, service, nil, func(p *usage.SourcePlan, ctx context.Context, g ingest.UsageReplayGroup) error {
		if p == nil {
			return errors.New("group promotion missing plan")
		}
		return writer.PromoteReplayGroup(ctx, g)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(writer.group.Sessions) != 2 || writer.group.Sessions[0].Capture != before || writer.group.Sessions[1].Capture.Session != "second" {
		t.Fatalf("restart group %+v", writer.group)
	}
	writer.group = ingest.UsageReplayGroup{}
	if err = c.dispatchUsageReplay(ctx, core, registry, rows, req); err != nil {
		t.Fatal(err)
	}
	if len(writer.group.Sessions) != 2 || writer.group.Sessions[0].Capture != before || len(c.sessionsPending) > 0 {
		t.Fatalf("usage-only promotion %+v", writer.group)
	}
	for _, m := range writer.group.Sessions {
		if len(m.Members) != 1 || m.Members[0] != rows[0].Key || m.Capture.SessionGeneration == 0 {
			t.Fatalf("incomplete group %+v", m)
		}
	}
	// Stand in for the Task 6 writer after successful publication. Even
	// "first", which has no checkpoint row of its own, must be consumable.
	changeTx(t, core.DB, func(tx *sql.Tx) error {
		for _, m := range writer.group.Sessions {
			if err := ingest.CompleteUsageReplayWithMembers(ctx, tx, writer.group.Key, m.Capture, m.Members); err != nil {
				return err
			}
		}
		return nil
	})
	for _, row := range rows {
		if readChangeReplay(t, core.DB, row.Key, row.Session, ingest.DomainUsage).Pending() {
			t.Fatalf("archive still pending for %s", row.Session)
		}
	}
	var outstanding, manifests int
	if err := core.DB.QueryRow("SELECT count(*) FROM usage_replay_pending").Scan(&outstanding); err != nil || outstanding != 0 {
		t.Fatalf("remaining replay rows %d %v", outstanding, err)
	}
	if err := core.DB.QueryRow("SELECT count(*) FROM settings WHERE key GLOB 'scan.replay-members.*'").Scan(&manifests); err != nil || manifests != 0 {
		t.Fatalf("remaining manifests %d %v", manifests, err)
	}
	changeScan(t, core, home, 2, 30)

}

func TestChangeSetNewOrdinaryProof(t *testing.T) {
	item := companionItem{key: sourceid.Key{Client: sourceid.Claude, Kind: sourceid.Sidecar, Stored: "/a.record"}, target: replayTarget{sourceid.Claude, "A"}, generation: "same", proof: "v1"}
	past := item
	past.state = companionUnproven
	ordinary := map[sourceid.Key]ordinaryIndex{sourceid.PathKey(sourceid.Claude, sourceid.Transcript, "/a.jsonl"): {sessions: []string{"A"}, committed: true}}
	plan := func(history ...companionItem) companionPlan {
		return planCompanions(ordinary, []companionItem{item, item}, nil, history)
	}
	if p := plan(past); !p.settled() || p.complete() || p.admitted(item.key.Stored) {
		t.Fatal("unchanged proof reread or certified")
	}
	item.proof = "v2"
	if p := plan(past); len(p.items) != 1 || !p.admitted(item.key.Stored) || p.settled() || p.complete() {
		t.Fatalf("new proof must allow one partial retry: %+v", p)
	}
	core, _ := changeStores(t, t.TempDir())
	scheduled := func(p companionPlan) int {
		var n int
		changeTx(t, core.DB, func(tx *sql.Tx) error {
			sets, err := p.registerPrerequisites(t.Context(), tx, item.proof)
			n = len(sets)
			if n > 0 && !sets[0].Contains(item.key) {
				t.Fatalf("wrong recheck %+v", sets)
			}
			return err
		})
		return n
	}
	if scheduled(plan(past)) != 1 {
		t.Fatal("new ordinary proof did not promote the unchanged companion")
	}
	retry := item
	retry.state = companionUnproven
	if p := plan(past, retry); scheduled(p) != 0 || !p.settled() || p.complete() || p.admitted(item.key.Stored) {
		t.Fatal("same proof retried twice")
	}
	retry.state = companionComplete
	if p := plan(past, retry); !p.complete() || p.admitted(item.key.Stored) {
		t.Fatal("old doubt masked new proof")
	}
}

func TestChangeSetSessionReceiptGap(t *testing.T) {
	ctx := t.Context()
	root, home := t.TempDir(), t.TempDir()
	core, index := changeStores(t, root)
	path := writeServingSource(t, home, "shared", time.Now(), 3)
	changeScan(t, core, home, 1, 3)
	key := sourceid.PathKey(sourceid.Codex, sourceid.Transcript, path)
	rows := []ingest.SourceRow{{Key: key, Session: "shared"}}
	req := replayRequest{replayTarget{sourceid.Codex, "shared"}, ingest.ReasonEvidence, "digest"}
	registry := changeRegistry()
	src, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	dispatch := func() error {
		c, err := planChanges(ctx, registry, src, home, usage.New(core, home), index.DB, nil)
		if err != nil {
			return err
		}
		return c.dispatchReplay(ctx, core, index, registry, rows, req)
	}
	sets, err := replayClosure(ctx, registry, ingest.DomainSession, rows, req.target)
	if err != nil {
		t.Fatal(err)
	}
	receipt, _, err := dispatchReceipt(req, sets, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = core.DB.Exec("CREATE TRIGGER interrupt_receipt BEFORE INSERT ON settings WHEN NEW.key='" + receipt + "' BEGIN SELECT RAISE(ABORT,'receipt interrupted'); END"); err != nil {
		t.Fatal(err)
	}
	if dispatch() == nil {
		t.Fatal("lost receipt failure")
	}
	sessionMark := readChangeReplay(t, index.DB, key, "shared", ingest.DomainSession)
	usageMark := readChangeReplay(t, core.DB, key, "shared", ingest.DomainUsage)
	if !sessionMark.Pending() || !usageMark.Pending() {
		t.Fatal("interruption did not follow both commits")
	}
	// The usage domain can commit independently before the retry.
	changeScan(t, core, home, 1, 3)
	if readChangeReplay(t, core.DB, key, "shared", ingest.DomainUsage).Pending() {
		t.Fatal("usage commit did not settle")
	}
	if _, err := core.DB.Exec("DROP TRIGGER interrupt_receipt"); err != nil {
		t.Fatal(err)
	}
	core.Close()
	index.Close()
	core, index = changeStores(t, root)
	if err := dispatch(); err != nil {
		t.Fatal(err)
	}
	if readChangeReplay(t, index.DB, key, "shared", ingest.DomainSession) != sessionMark || readChangeReplay(t, core.DB, key, "shared", ingest.DomainUsage).Pending() {
		t.Fatal("request lost or duplicated after receipt failure")
	}
	changeScan(t, core, home, 1, 3)
	changeTx(t, index.DB, func(tx *sql.Tx) error { return ingest.CompleteReplay(ctx, tx, key, sessionMark, ingest.DomainSession) })
	if err := dispatch(); err != nil {
		t.Fatal(err)
	}
	if readChangeReplay(t, index.DB, key, "shared", ingest.DomainSession).Pending() || readChangeReplay(t, core.DB, key, "shared", ingest.DomainUsage).Pending() {
		t.Fatal("completed domains reissued")
	}
}

func TestChangeSetRemovedCompanionRetainsUnresolvedNewProof(t *testing.T) {
	key := sourceid.PathKey(sourceid.Claude, sourceid.Sidecar, "/project/A/subagents/model-calls/part.jsonl.record")
	historical := companionItem{key: key, target: replayTarget{sourceid.Claude, "A"}, generation: "same-bytes", proof: "old-index", state: companionComplete}
	unresolved := historical
	unresolved.proof = "new-index"
	unresolved.state = companionUnproven
	p := planCompanions(nil, nil, []companionItem{historical}, []companionItem{unresolved})
	if !p.settled() || p.complete() || p.admitted(key.Stored) {
		t.Fatalf("removed companion forgot authoritative pending proof: settled=%v complete=%v", p.settled(), p.complete())
	}
	// A returned file carrying the same proof reuses the unresolved
	// verdict. Discovery with a verified later proof can reopen it.
	returned := unresolved
	returned.state = companionUnread
	if p = planCompanions(nil, []companionItem{returned}, []companionItem{historical}, []companionItem{unresolved}); !p.settled() || p.complete() || p.admitted(key.Stored) {
		t.Fatalf("return lost verdict %+v", p)
	}
	returned.proof = "later-index"
	if p = planCompanions(nil, []companionItem{returned}, []companionItem{historical}, []companionItem{unresolved}); p.settled() || p.complete() || !p.ready(returned) {
		t.Fatalf("changed proof did not reopen %+v", p)
	}
}

func TestChangeSetFreshSessionMemberAfterRestart(t *testing.T) {
	ctx := t.Context()
	home, root := t.TempDir(), t.TempDir()
	core, index := changeStores(t, root)
	path := writeServingSource(t, home, "fresh", time.Now(), 3)
	key := sourceid.PathKey(sourceid.Codex, sourceid.Transcript, path)
	req := replayRequest{replayTarget{sourceid.Codex, "fresh"}, ingest.ReasonEvidence, "review"}
	rows := []ingest.SourceRow{{Key: key, Session: "fresh"}}
	r := changeRegistry()
	src, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	changeTx(t, index.DB, func(tx *sql.Tx) error {
		_, err := registerReplay(ctx, tx, r, ingest.DomainSession, rows, req)
		return err
	})
	core.Close()
	index.Close()
	core, index = changeStores(t, root)
	c, err := planChanges(ctx, r, src, home, nil, index.DB, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := c.sessionsPending[path]; !slices.ContainsFunc(s, func(c ingest.ReplayCapture) bool { return c.Session == "fresh" && c.SessionGeneration != 0 }) {
		t.Fatal("test did not schedule the fresh file")
	}
	// Publish a real session projection, then invoke the task-five completion seam
	// from its intended transaction. No metadata row existed when the plan was recovered.
	if _, err := session.Scan(ctx, index.DB, home); err != nil {
		t.Fatal(err)
	}
	changeTx(t, index.DB, func(tx *sql.Tx) error { return c.completeSessionReplay(ctx, tx, r, key) })
	next, err := ingest.CaptureReplay(ctx, index.DB, key, "fresh", ingest.DomainSession)
	if err != nil || next.Pending() {
		t.Fatalf("successful fresh projection leaves session request after restart: %+v %v", next, err)
	}
	var remaining int
	if err := index.DB.QueryRow("SELECT count(*) FROM session_replay_pending").Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("session replay table %+v %v", remaining, err)
	}
}

func TestChangeSetShortReplayGroupKeepsSibling(t *testing.T) {
	ctx := t.Context()
	core, home, rows := changeArchives(t, 1)
	registry := changeRegistry()
	src, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	sibling := sourceid.PathKey(sourceid.Claude, sourceid.Transcript, filepath.Join(home, "pending.jsonl"))
	rows = append(rows, ingest.SourceRow{Key: sibling, Session: "first"})
	writer := new(changeGroupWriter)
	c, err := planChanges(ctx, registry, src, home, usage.New(core, home), nil, func(_ *usage.SourcePlan, ctx context.Context, g ingest.UsageReplayGroup) error {
		return writer.PromoteReplayGroup(ctx, g)
	})
	if err != nil {
		t.Fatal(err)
	}
	req := replayRequest{replayTarget{sourceid.Claude, "first"}, ingest.ReasonEvidence, "two-archives"}
	if err = c.dispatchUsageReplay(ctx, core, registry, rows, req); err != nil {
		t.Fatal(err)
	}
	before := readChangeReplay(t, core.DB, sibling, "first", ingest.DomainUsage)
	if before.SessionGeneration == 0 || before.SourceGeneration == 0 || len(writer.group.Sessions) != 2 {
		t.Fatalf("incomplete fixture %+v %+v", before, writer.group)
	}
	changeTx(t, core.DB, func(tx *sql.Tx) error {
		for _, member := range writer.group.Sessions {
			// A later plan may only supply the sources it observed. The writer
			// must still preserve the pending member of the original generation.
			if err := ingest.CompleteUsageReplayWithMembers(ctx, tx, writer.group.Key, member.Capture, []sourceid.Key{writer.group.Key}); err != nil {
				return err
			}
		}
		return nil
	})
	if after := readChangeReplay(t, core.DB, sibling, "first", ingest.DomainUsage); after != before {
		t.Fatalf("short group cleared unobserved sibling: %+v -> %+v", before, after)
	}
	changeTx(t, core.DB, func(tx *sql.Tx) error {
		return ingest.CompleteUsageReplayWithMembers(ctx, tx, sibling, before, []sourceid.Key{sibling})
	})
	var n int
	if err = core.DB.QueryRow("SELECT count(*) FROM usage_replay_pending").Scan(&n); err != nil || n != 0 {
		t.Fatalf("remaining replay rows %d %v", n, err)
	}
}
