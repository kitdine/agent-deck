package scanruntime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

func changeRegistry() *ingest.Registry {
	formats := ingest.DefaultRegistry().Formats()
	for _, f := range []ingest.Format{
		{ID: "test-companion", Client: sourceid.Claude, Kind: sourceid.Sidecar, FullOnChange: true},
		{ID: "test-db", Client: sourceid.OpenCode, Kind: sourceid.DBSession},
	} {
		f.Domains = []ingest.Domain{ingest.DomainUsage}
		f.Revisions = map[ingest.Domain]ingest.Revision{ingest.DomainUsage: {Current: 1}}
		formats = append(formats, f)
	}
	return ingest.MustRegistry(formats...)
}

type changeSnapshot struct {
	ingest.LogicalSnapshot
	live  []ingest.LogicalMark
	fail  error
	wrong bool
}

func (s changeSnapshot) Enumerate(ctx context.Context, domain ingest.Domain, yield func(ingest.LogicalMark) error) (ingest.DomainManifest, error) {
	for _, m := range s.live {
		if err := yield(m); err != nil {
			return ingest.DomainManifest{}, err
		}
	}
	manifest := ingest.NewDomainManifest(domain, s.live)
	if s.wrong {
		manifest.MemberCount++
	}
	return manifest, s.fail
}

func TestChangeSetCompleteDifference(t *testing.T) {
	r := changeRegistry()
	capture := ingest.ContainerCapture{State: ingest.KnownLineage, Client: sourceid.OpenCode, FormatID: "test-db", Lineage: "L", Generation: "g"}
	mark := func(id string) ingest.LogicalMark {
		key, err := sourceid.LogicalKey(capture.Client, sourceid.DBSession, "L", id)
		if err != nil {
			t.Fatal(err)
		}
		return ingest.LogicalMark{Key: key, Domain: ingest.DomainUsage, Lineage: "L", Generation: "g", CapturedToken: id}
	}
	a, b, c := mark("a"), mark("b"), mark("c")
	other, foreign, search := mark("old"), mark("other"), mark("index")
	other.Lineage = "earlier"
	foreign.Key.Client = sourceid.Claude
	search.Domain = ingest.DomainSession
	active := []ingest.LogicalMark{a, b, c, other, foreign, search}
	for _, tc := range []struct {
		snap changeSnapshot
		want []sourceid.Key
	}{
		{changeSnapshot{live: []ingest.LogicalMark{b}}, []sourceid.Key{a.Key, c.Key}},
		{changeSnapshot{}, []sourceid.Key{a.Key, b.Key, c.Key}},
	} {
		diff, err := enumerateChanges(t.Context(), r, tc.snap, capture, ingest.DomainUsage, active)
		if err != nil || !slices.Equal(diff.absent, tc.want) || !slices.Equal(diff.live, tc.snap.live) {
			t.Fatalf("diff %+v err %v", diff, err)
		}
	}
	for _, snap := range []changeSnapshot{{live: []ingest.LogicalMark{a}, fail: context.Canceled}, {wrong: true}, {live: []ingest.LogicalMark{other}}, {live: []ingest.LogicalMark{a, a}}} {
		if diff, err := enumerateChanges(t.Context(), r, snap, capture, ingest.DomainUsage, active); err == nil || len(diff.absent)+len(diff.live) != 0 {
			t.Fatalf("unsafe diff %+v err %v", diff, err)
		}
	}
	if _, err := enumerateChanges(t.Context(), r, changeSnapshot{}, capture, ingest.DomainSession, active); err == nil {
		t.Fatal("usage-only manifest admitted to session")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := enumerateChanges(ctx, r, changeSnapshot{}, capture, ingest.DomainUsage, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func changeStores(t *testing.T, root string) (*store.Store, *store.Store) {
	t.Helper()
	core, err := store.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	index, err := store.OpenSessions(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { index.Close(); core.Close() })
	return core, index
}
func changeTx(t *testing.T, db *sql.DB, fn func(*sql.Tx) error) {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestChangeSetSharedBody(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	core, index := changeStores(t, t.TempDir())
	path := writeServingSource(t, home, "shared", time.Now(), 3)
	src, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	svc := usage.New(core, home)
	svc.Failures = ingest.NewFailureCache(nil)
	r := changeRegistry()
	c, err := planChanges(ctx, r, src, home, svc, index.DB, nil)
	if err != nil {
		t.Fatal(err)
	}
	work := c.bodies()
	if len(work) != 1 || !work[0].usage || !work[0].session {
		t.Fatalf("work %+v", work)
	}
	m := new(ingest.Metrics)
	co := bodyCoordinator(work, ingest.Options{Metrics: m})
	defer co.Close()
	if _, err = c.usage.PlanForCoordinator(ctx, co, []string{path}, true); err != nil {
		t.Fatal(err)
	}
	if err = session.PlanForCoordinatorWithUnreadablePaths(ctx, index.DB, home, src, co, c.sessions.UnreadablePaths); err != nil {
		t.Fatal(err)
	}
	co.Start(ctx)
	done := make(chan bool, 2)
	for _, consumer := range []string{ingest.ConsumerUsage, ingest.ConsumerSession} {
		go func() {
			s, shared, err := co.Snapshot(ctx, path, consumer)
			done <- shared && err == nil && len(s.Records) == 3
		}()
	}
	if !<-done || !<-done || m.Counts()[0].Value != src[0].Size {
		t.Fatalf("shared counts %+v", m.Counts())
	}
}

func TestChangeSetReplayRestart(t *testing.T) {
	ctx := t.Context()
	home, root := t.TempDir(), t.TempDir()
	core, index := changeStores(t, root)
	path := writeServingSource(t, home, "shared", time.Now(), 3)
	svc := usage.New(core, home)
	svc.MachineIdentity = func(context.Context) (string, error) { return "synthetic", nil }
	if _, err := svc.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Scan(ctx, index.DB, home); err != nil {
		t.Fatal(err)
	}
	src, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	r := changeRegistry()
	key := sourceid.PathKey(sourceid.Codex, sourceid.Transcript, path)
	rows := []ingest.SourceRow{{Key: key, Session: "shared"}}
	request := replayRequest{replayTarget{sourceid.Codex, "shared"}, ingest.ReasonEvidence, "one"}
	register := func(db *sql.DB, d ingest.Domain) (sets []ingest.DependencySet) {
		changeTx(t, db, func(tx *sql.Tx) error {
			var err error
			sets, err = registerReplay(ctx, tx, r, d, rows, request)
			return err
		})
		return
	}
	read := func(db *sql.DB, d ingest.Domain) ingest.ReplayCapture {
		cap, err := ingest.CaptureReplay(ctx, db, key, "shared", d)
		if err != nil {
			t.Fatal(err)
		}
		return cap
	}
	plan := func() *changeSet {
		service := usage.New(core, home)
		service.Failures = ingest.NewFailureCache(nil)
		c, err := planChanges(ctx, r, src, home, service, index.DB, nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := plan()
	if len(c.bodies()) != 0 {
		t.Fatalf("initial %+v", c.bodies())
	}
	u, s := ingest.DomainUsage, ingest.DomainSession
	sets := register(core.DB, u)
	first := read(core.DB, u)
	if first.SourceGeneration == 0 || first.SessionGeneration == 0 || read(index.DB, s).Pending() {
		t.Fatalf("cross-domain %+v", first)
	}
	if err := c.refreshReplay(ctx, core.DB, sets); err != nil {
		t.Fatal(err)
	}
	if w := c.bodies(); len(w) != 1 || !w[0].usage || w[0].session {
		t.Fatalf("usage promotion %+v", w)
	}
	core.Close()
	index.Close()
	core, index = changeStores(t, root)
	register(core.DB, u)
	if got := read(core.DB, u); got != first {
		t.Fatalf("restart changed generation %+v -> %+v", first, got)
	}
	c = plan()
	sets = register(index.DB, s)
	if err := c.refreshReplay(ctx, index.DB, sets); err != nil {
		t.Fatal(err)
	}
	if w := c.bodies(); len(w) != 1 || !w[0].session || !w[0].usage {
		t.Fatalf("restart %+v", w)
	}
	c = plan()
	if len(c.sessionsPending[path]) == 0 || !c.bodies()[0].session {
		t.Fatal("restart lost durable session replay")
	}
	old := read(index.DB, s)
	request.digest = "two"
	sets = register(index.DB, s)
	newer := read(index.DB, s)
	if newer.SourceGeneration == old.SourceGeneration || newer.SessionGeneration == old.SessionGeneration {
		t.Fatal("new evidence retained old generation")
	}
	finish := func(tx *sql.Tx) error { return c.completeSessionReplay(ctx, tx, r, key) }
	changeTx(t, index.DB, finish)
	if got := read(index.DB, s); got != newer {
		t.Fatalf("stale completion cleared newer request: %+v", got)
	}
	if err := c.refreshReplay(ctx, index.DB, sets); err != nil {
		t.Fatal(err)
	}
	changeTx(t, index.DB, finish)
	if got := read(index.DB, s); got.Pending() || read(core.DB, u) != first {
		t.Fatalf("completion %+v", got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	empty, err := planChanges(ctx, r, nil, home, usage.New(core, home), index.DB, nil)
	if err != nil || !slices.Equal(empty.usage.Inventory.Removed, []string{path}) || !empty.sessions.Unobserved[path] || len(empty.bodies()) != 0 {
		t.Fatalf("removal plan %+v err %v", empty, err)
	}
}

func TestChangeSetEmptyReplay(t *testing.T) {
	core, index := changeStores(t, t.TempDir())
	ctx := t.Context()
	r := changeRegistry()
	for _, tc := range []struct {
		db     *sql.DB
		domain ingest.Domain
		table  string
	}{{core.DB, ingest.DomainUsage, "usage_replay_pending"}, {index.DB, ingest.DomainSession, "session_replay_pending"}} {
		req := replayRequest{replayTarget{sourceid.Claude, "empty"}, ingest.ReasonEvidence, "new"}
		changeTx(t, tc.db, func(tx *sql.Tx) error {
			sets, err := registerReplay(ctx, tx, r, tc.domain, nil, req)
			if err != nil {
				return err
			}
			if len(sets) != 1 || len(sets[0].Members) != 0 {
				t.Fatalf("empty closure %+v", sets)
			}
			return nil
		})
		var total, sessions int
		if err := tc.db.QueryRow("SELECT count(*),count(*) FILTER (WHERE target_kind='session' AND target_key='empty') FROM "+tc.table).Scan(&total, &sessions); err != nil || total != 1 || sessions != 1 {
			t.Fatalf("%s empty marks %d %d %v", tc.domain, total, sessions, err)
		}
		key := sourceid.PathKey(sourceid.Claude, sourceid.Transcript, "/later.jsonl")
		changeTx(t, tc.db, func(tx *sql.Tx) error {
			_, err := registerReplay(ctx, tx, r, tc.domain, []ingest.SourceRow{{Key: key, Session: "empty"}}, req)
			return err
		})
		cap, err := ingest.CaptureReplay(ctx, tc.db, key, "empty", tc.domain)
		if err != nil || cap.SourceGeneration == 0 || cap.SessionGeneration == 0 {
			t.Fatalf("late %+v %v", cap, err)
		}
	}
	tx, err := core.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := registerReplay(ctx, tx, r, ingest.DomainSession, nil, replayRequest{replayTarget{sourceid.Claude, "wrong"}, ingest.ReasonEvidence, "x"}); !errors.Is(err, ingest.ErrReplayDomainUnsupported) {
		t.Fatalf("core accepted session marker %v", err)
	}
}

func TestChangeSetDependencyClosure(t *testing.T) {
	r := changeRegistry()
	main := sourceid.PathKey(sourceid.Claude, sourceid.Transcript, "/main.jsonl")
	copyKey := sourceid.PathKey(sourceid.Claude, sourceid.Transcript, "/copy.jsonl")
	side := sourceid.Key{Client: sourceid.Claude, Kind: sourceid.Sidecar, Stored: "/first.record"}
	gone := sourceid.Key{Client: sourceid.Claude, Kind: sourceid.Sidecar, Stored: "/gone.record"}
	rows := []ingest.SourceRow{{Key: main, Session: "A"}, {Key: main, Session: "B"}, {Key: copyKey, Session: "B"}, {Key: side, Session: "A", FormatID: "test-companion"}, {Key: gone, Session: "B", FormatID: "test-companion"}, {Key: main, Session: "A"}, {Key: sourceid.PathKey(sourceid.Codex, sourceid.Transcript, "/other"), Session: "A"}}
	if _, err := replayClosure(t.Context(), r, ingest.DomainUsage, append(rows, ingest.SourceRow{Session: "A"}), replayTarget{sourceid.Claude, "A"}); !errors.Is(err, errFullReplayRequired) {
		t.Fatalf("unknown client did not force fallback: %v", err)
	}
	// One archive linking three sessions is a star, not a cycle.
	star := append(slices.Clone(rows), ingest.SourceRow{Key: main, Session: "C"})
	if sets, err := replayClosure(t.Context(), r, ingest.DomainUsage, star, replayTarget{sourceid.Claude, "A"}); err != nil || len(sets) != 3 {
		t.Fatalf("shared member mistaken for cycle: %v %v", sets, err)
	}
	req := replayRequest{replayTarget{sourceid.Claude, "A"}, ingest.ReasonEvidence, "digest"}
	core, index := changeStores(t, t.TempDir())
	ctx := t.Context()
	for _, tc := range []struct {
		db     *sql.DB
		domain ingest.Domain
		want   int
	}{{core.DB, ingest.DomainUsage, 5}, {index.DB, ingest.DomainSession, 3}} {
		changeTx(t, tc.db, func(tx *sql.Tx) error {
			sets, err := replayClosure(ctx, r, tc.domain, rows, req.target)
			if err == nil {
				err = markReplaySets(ctx, tx, r, sets, req)
			}
			if err != nil {
				return err
			}
			if len(sets) != 2 || len(sets[0].Members)+len(sets[1].Members) != tc.want || !sets[1].Contains(copyKey) {
				t.Fatalf("closure %+v", sets)
			}
			for _, key := range []sourceid.Key{main, copyKey, side, gone} {
				cap, err := ingest.CaptureReplay(ctx, tx, key, "", tc.domain)
				if err != nil || (cap.SourceGeneration != 0) != (key.Kind == sourceid.Transcript || tc.domain == ingest.DomainUsage) {
					t.Fatalf("%s %v %+v %v", tc.domain, key, cap, err)
				}
			}
			return nil
		})
	}
}

func TestChangeSetCompanionAdmission(t *testing.T) {
	r := changeRegistry()
	key := func(path string) sourceid.Key {
		return sourceid.Key{Client: sourceid.Claude, Kind: sourceid.Sidecar, Stored: path}
	}
	ordinary := sourceid.PathKey(sourceid.Claude, sourceid.Transcript, "/ordinary.jsonl")
	first := companionItem{key("/first.record"), replayTarget{sourceid.Claude, "A"}, "new", companionUnread, ""}
	history := companionItem{key("/history.record"), replayTarget{sourceid.Claude, "B"}, "old", companionUnread, ""}
	moved := companionItem{key("/gone.record"), replayTarget{sourceid.Claude, "A"}, "pending", companionUnread, ""}
	captured := []ingest.Source{{Client: "claude", Path: ordinary.Stored}, {Client: "claude", Path: first.key.Stored, Format: "test-companion"}}
	core, index := changeStores(t, t.TempDir())
	home := t.TempDir()
	c, err := planChanges(t.Context(), r, captured, home, usage.New(core, home), index.DB, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.live[ingest.DomainUsage]) != 2 || len(c.live[ingest.DomainSession]) != 1 || c.live[ingest.DomainSession][0].Path != ordinary.Stored {
		t.Fatalf("domain inventories %+v", c.live)
	}
	p := planCompanions(map[sourceid.Key]ordinaryIndex{ordinary: {}}, []companionItem{first}, []companionItem{history, first}, []companionItem{moved})
	if len(p.items) != 3 {
		t.Fatalf("merged items %+v", p.items)
	}
	c.companions = p
	changeTx(t, core.DB, func(tx *sql.Tx) error {
		sets, err := p.registerPrerequisites(t.Context(), tx, "e1")
		if err != nil {
			return err
		}
		if len(sets) != 1 || !sets[0].Contains(ordinary) {
			t.Fatalf("prerequisites %+v", sets)
		}
		return nil
	})
	if w := c.bodies(); len(w) != 1 || w[0].source.Path != ordinary.Stored {
		t.Fatalf("premature body %+v", w)
	}
	if !p.prerequisites()[ordinary] || p.ready(first) || p.ready(history) || p.ready(moved) || p.settled() {
		t.Fatal("unknown ordinary ownership admitted companion")
	}
	p.ordinary[ordinary] = ordinaryIndex{sessions: []string{"A"}}
	if !p.ready(history) || p.ready(first) || p.ready(moved) {
		t.Fatal("ordinary parse bypassed index commit or blocked unrelated history")
	}
	p.ordinary[ordinary] = ordinaryIndex{sessions: []string{"A"}, committed: true}
	if w := c.bodies(); len(w) != 2 || !w[1].usage || w[1].session {
		t.Fatalf("companion admission %+v", w)
	}
	stale := first
	stale.generation = "old"
	if p.ready(stale) || !p.ready(first) || !p.ready(moved) || len(p.prerequisites()) != 0 {
		t.Fatal("generation or prerequisite mismatch")
	}
	p.items[0].state = companionComplete
	p.items[1].state = companionComplete
	if p.settled() || p.ready(first) {
		t.Fatal("removed unresolved evidence lost or terminal retried")
	}
	p.items[2].state = companionComplete
	if !p.settled() {
		t.Fatal("terminal evidence not settled")
	}
}

func TestChangeSetOneConsumer(t *testing.T) {
	src := ingest.Source{Client: "claude", Path: "/only.record", Format: "test-companion", Size: 5}
	co := bodyCoordinator([]bodyWork{{source: src, usage: true}}, ingest.Options{})
	defer co.Close()
	if err := co.Seal(ingest.ConsumerSession); err != nil {
		t.Fatal(err)
	}
	if err := co.Seal(ingest.ConsumerUsage); !errors.Is(err, ingest.ErrPlanIncomplete) {
		t.Fatal("usage plan was skipped")
	}
	if err := co.Plan(src.Path, ingest.ConsumerUsage, ingest.ReadRange{End: src.Size}); err != nil {
		t.Fatal(err)
	}
	if err := co.Seal(ingest.ConsumerUsage); err != nil {
		t.Fatal(err)
	}
}

func changeScan(t *testing.T, core *store.Store, home string, count, tokens int) {
	t.Helper()
	s := usage.New(core, home)
	s.MachineIdentity = func(context.Context) (string, error) { return "synthetic", nil }
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	var n, total int
	if err := core.DB.QueryRow("SELECT count(*),sum(input_tokens) FROM usage_events").Scan(&n, &total); err != nil || n != count || total != tokens {
		t.Fatalf("usage %d/%d err %v", n, total, err)
	}
}

func TestChangeSetCompletedDomain(t *testing.T) {
	ctx := t.Context()
	root, home := t.TempDir(), t.TempDir()
	core, index := changeStores(t, root)
	path := writeServingSource(t, home, "shared", time.Now(), 3)
	changeScan(t, core, home, 1, 3)
	if _, err := session.Scan(ctx, index.DB, home); err != nil {
		t.Fatal(err)
	}
	key := sourceid.PathKey(sourceid.Codex, sourceid.Transcript, path)
	rows := []ingest.SourceRow{{Key: key, Session: "shared"}}
	req := replayRequest{replayTarget{sourceid.Codex, "shared"}, ingest.ReasonEvidence, "e1"}
	dispatch := func() {
		src, err := ingest.Discover(home)
		if err != nil {
			t.Fatal(err)
		}
		c, err := planChanges(ctx, changeRegistry(), src, home, usage.New(core, home), index.DB, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.dispatchReplay(ctx, core, index, changeRegistry(), rows, req); err != nil {
			t.Fatal(err)
		}
	}
	read := func(db *sql.DB, d ingest.Domain) ingest.ReplayCapture {
		cap, err := ingest.CaptureReplay(ctx, db, key, "shared", d)
		if err != nil {
			t.Fatal(err)
		}
		return cap
	}
	dispatch()
	pending := read(index.DB, ingest.DomainSession)
	if !pending.Pending() || !read(core.DB, ingest.DomainUsage).Pending() {
		t.Fatal("missing registration")
	}
	changeScan(t, core, home, 1, 3)
	if read(core.DB, ingest.DomainUsage).Pending() {
		t.Fatal("usage did not finish")
	}
	core.Close()
	index.Close()
	core, index = changeStores(t, root)
	dispatch()
	if got := read(core.DB, ingest.DomainUsage); got.Pending() || read(index.DB, ingest.DomainSession) != pending {
		t.Fatalf("reissued completed domain: %+v", got)
	}
	changeScan(t, core, home, 1, 3)
	req.digest = "e2"
	dispatch()
	if !read(core.DB, ingest.DomainUsage).Pending() || read(index.DB, ingest.DomainSession) == pending {
		t.Fatal("new evidence lost")
	}
	second := read(core.DB, ingest.DomainUsage)
	capture := read(index.DB, ingest.DomainSession)
	changeTx(t, index.DB, func(tx *sql.Tx) error { return ingest.CompleteReplay(ctx, tx, key, capture, ingest.DomainSession) })
	core.Close()
	index.Close()
	core, index = changeStores(t, root)
	dispatch()
	if read(index.DB, ingest.DomainSession).Pending() || read(core.DB, ingest.DomainUsage) != second {
		t.Fatal("reissued completed session domain")
	}
	changeScan(t, core, home, 1, 3)

	if _, err := store.MintSessionIndexEpoch(ctx, index.DB); err != nil {
		t.Fatal(err)
	}
	dispatch()
	if got := read(index.DB, ingest.DomainSession); got.SessionGeneration <= capture.SessionGeneration || read(core.DB, ingest.DomainUsage).Pending() {
		t.Fatalf("epoch should renew only session replay: %+v", got)
	}

	pendingEpoch := read(index.DB, ingest.DomainSession)
	if _, err := store.MintSessionIndexEpoch(ctx, index.DB); err != nil {
		t.Fatal(err)
	}
	dispatch()
	nextEpoch := read(index.DB, ingest.DomainSession)
	if nextEpoch.SessionGeneration <= pendingEpoch.SessionGeneration || nextEpoch.SourceGeneration <= pendingEpoch.SourceGeneration {
		t.Fatalf("pending capture survived changed epoch: %+v -> %+v", pendingEpoch, nextEpoch)
	}
	changeTx(t, index.DB, func(tx *sql.Tx) error { return ingest.CompleteReplay(ctx, tx, key, pendingEpoch, ingest.DomainSession) })
	if got := read(index.DB, ingest.DomainSession); got != nextEpoch || read(core.DB, ingest.DomainUsage).Pending() {
		t.Fatalf("stale epoch completion changed work: %+v", got)
	}

}

func changeArchives(t *testing.T, n int) (*store.Store, string, []ingest.SourceRow) {
	t.Helper()
	home := t.TempDir()
	core, _ := changeStores(t, t.TempDir())
	dir := filepath.Join(home, ".claude", "projects", "fixture")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		var body string
		for j, id := range []string{"first", "second"} {
			body += fmt.Sprintf(`{"type":"assistant","timestamp":"2026-10-01T00:00:00Z","sessionId":%q,"requestId":"r%d","message":{"id":"m%d","model":"claude-sonnet-4-5","usage":{"input_tokens":%d,"output_tokens":1}}}`+"\n", id, 2*i+j, 2*i+j, 10*(j+1))
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.jsonl", i)), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	changeScan(t, core, home, 2*n, 30*n)
	result, err := core.DB.Query("SELECT source_path,session_id FROM usage_events ORDER BY source_path,session_id")
	if err != nil {
		t.Fatal(err)
	}
	defer result.Close()
	var rows []ingest.SourceRow
	for result.Next() {
		var path, id string
		if err := result.Scan(&path, &id); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, ingest.SourceRow{Key: sourceid.PathKey(sourceid.Claude, sourceid.Transcript, path), Session: id})
	}
	if result.Err() != nil || len(rows) != 2*n {
		t.Fatalf("rows %v %v", rows, result.Err())
	}
	return core, home, rows
}
func TestChangeSetArchiveReplay(t *testing.T) {
	core, home, rows := changeArchives(t, 1)
	ctx := t.Context()
	req := replayRequest{replayTarget{sourceid.Claude, "first"}, ingest.ReasonEvidence, "archive"}
	index, err := store.OpenSessions(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	src, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	c, err := planChanges(ctx, changeRegistry(), src, home, usage.New(core, home), index.DB, nil)
	if err != nil {
		t.Fatal(err)
	}
	var checkpoint string
	if err := core.DB.QueryRow("SELECT session_id FROM usage_source_files").Scan(&checkpoint); err != nil || checkpoint != "second" {
		t.Fatalf("checkpoint %q %v", checkpoint, err)
	}
	c.groups = nil // simulate the pre-Task-6 writer even after integration
	if err := c.dispatchReplay(ctx, core, index, changeRegistry(), rows, req); !errors.Is(err, errReplayGroupUnsupported) {
		t.Fatalf("unsupported group admitted: %v", err)
	}
	for _, row := range rows {
		cap, err := ingest.CaptureUsageReplay(ctx, core.DB, row.Key, row.Session)
		if err != nil || cap.SessionGeneration == 0 || cap.SourceGeneration == 0 {
			t.Fatalf("blocked request lost %+v %v", cap, err)
		}
	}
	// A group-aware writer receives every generation with the exact closure.
	writer := new(changeGroupWriter)
	c.groups = writer.PromoteReplayGroup
	if err := c.dispatchReplay(ctx, core, index, changeRegistry(), rows, req); err != nil {
		t.Fatal(err)
	}
	if writer.group.Key != rows[0].Key || len(writer.group.Sessions) != 2 {
		t.Fatalf("incomplete handoff %+v", writer.group)
	}
	for i, row := range rows {
		cap, err := ingest.CaptureUsageReplay(ctx, core.DB, row.Key, row.Session)
		member := writer.group.Sessions[i]
		if err != nil || cap.SessionGeneration == 0 || cap.SourceGeneration == 0 || member.Capture != cap || !slices.Equal(member.Members, []sourceid.Key{row.Key}) {
			t.Fatalf("capture %+v actual %+v %v", member, cap, err)
		}
	}
	writer.err = errors.New("writer rejected stale capture")
	if err := c.dispatchReplay(ctx, core, index, changeRegistry(), rows, req); !errors.Is(err, writer.err) {
		t.Fatalf("writer refusal lost: %v", err)
	}
}

type changeGroupWriter struct {
	group ingest.UsageReplayGroup
	err   error
}

func (w *changeGroupWriter) PromoteReplayGroup(_ context.Context, g ingest.UsageReplayGroup) error {
	w.group = g
	return w.err
}

func TestChangeSetArchiveCycle(t *testing.T) {
	core, _, rows := changeArchives(t, 2)
	req := replayRequest{replayTarget{sourceid.Claude, "first"}, ingest.ReasonEvidence, "archive"}
	changeTx(t, core.DB, func(tx *sql.Tx) error {
		if _, err := replayClosure(t.Context(), changeRegistry(), ingest.DomainUsage, rows, req.target); !errors.Is(err, errFullReplayRequired) {
			t.Fatalf("cycle not recognized: %v", err)
		}
		sets, err := registerReplay(t.Context(), tx, changeRegistry(), ingest.DomainUsage, rows, req)
		if !errors.Is(err, errFullReplayRequired) || len(sets) > 0 {
			t.Fatalf("cycle admitted: %d sets %v", len(sets), err)
		}
		var n int
		if err := tx.QueryRow("SELECT count(*) FROM usage_replay_pending").Scan(&n); err != nil || n != 0 {
			t.Fatalf("registered before fallback: %d %v", n, err)
		}
		return nil
	})
}

func TestChangeSetCompanionOverlap(t *testing.T) {
	item := companionItem{key: sourceid.Key{Client: sourceid.Claude, Kind: sourceid.Sidecar, Stored: "/a.record"}, target: replayTarget{sourceid.Claude, "A"}, generation: "g"}
	done := item
	done.state = companionComplete
	ordinary := map[sourceid.Key]ordinaryIndex{sourceid.PathKey(sourceid.Claude, sourceid.Transcript, "/unknown"): {}}
	plan := planCompanions(ordinary, []companionItem{item}, []companionItem{done}, nil)
	if len(plan.items) != 1 || !plan.settled() || len(plan.prerequisites()) != 0 {
		t.Fatalf("same generation reopened: %+v", plan)
	}

	if !plan.complete() || plan.admitted(item.key.Stored) {
		t.Fatal("completed generation scheduled again")
	}
	next := item
	next.generation = "g2"
	plan = planCompanions(nil, []companionItem{next}, []companionItem{done}, nil)
	if !plan.ready(next) || plan.complete() || !plan.admitted(next.key.Stored) {
		t.Fatal("successor skipped")
	}
	plan = planCompanions(ordinary, nil, nil, []companionItem{item})
	if plan.settled() || plan.complete() || len(plan.prerequisites()) != 1 {
		t.Fatal("missing pending companion forgotten")
	}
	pending := item
	pending.state = companionUnproven
	plan = planCompanions(ordinary, []companionItem{item}, []companionItem{done}, []companionItem{pending})
	if !plan.settled() || plan.complete() || len(plan.prerequisites()) != 0 || plan.admitted(item.key.Stored) {
		t.Fatal("unproven generation reread or certified")
	}
}

func TestChangeSetExplicitEmpty(t *testing.T) {
	home := t.TempDir()
	core, index := changeStores(t, t.TempDir())
	writeServingSource(t, home, "still-present", time.Now(), 3)
	live, err := ingest.Discover(home)
	if err != nil || len(live) != 1 {
		t.Fatalf("fixture %+v %v", live, err)
	}
	c, err := planChanges(t.Context(), changeRegistry(), nil, home, usage.New(core, home), index.DB, nil)
	if err != nil || len(c.usage.Inventory.Entries) != 0 || len(c.sessions.NeedsScan) != 0 {
		t.Fatalf("empty capture rediscovered sources %+v %v", c, err)
	}
}

func TestChangeSetOtherClient(t *testing.T) {
	key := sourceid.PathKey(sourceid.Codex, sourceid.Transcript, "/unknown")
	item := companionItem{key: sourceid.Key{Client: sourceid.Claude, Kind: sourceid.Sidecar, Stored: "/a.record"}, target: replayTarget{sourceid.Claude, "A"}, generation: "g"}
	p := planCompanions(map[sourceid.Key]ordinaryIndex{key: {}}, []companionItem{item}, nil, nil)
	core, _ := changeStores(t, t.TempDir())
	changeTx(t, core.DB, func(tx *sql.Tx) error {
		sets, err := p.registerPrerequisites(t.Context(), tx, "g")
		if err != nil {
			return err
		}
		cap, err := ingest.CaptureUsageReplay(t.Context(), tx, key, "")
		if len(sets) != 0 || cap.Pending() || !p.ready(item) {
			t.Fatalf("unrelated client blocked Claude: %+v %+v", sets, cap)
		}
		return err
	})
}
