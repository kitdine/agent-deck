package scanruntime

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
	"golang.org/x/sys/unix"
)

func TestOpenCodeRoundHandles(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(1, 1)
	a := s.adapter
	for i, serving := range []bool{false, true, false} {
		reg, err := ingest.RegisterOpenCodeFormat(ingest.DefaultRegistry())
		if err != nil {
			t.Fatal(err)
		}
		var opened *store.Store
		used := false
		a.observe = func(u openCodeUnit) {
			used = true
			if opened == nil || a.core != opened || a.registry != reg || a.ledger == nil {
				t.Errorf("round %d %s did not use its own handles", i, u.Kind)
			}
		}
		r := s.run(t.Context(), serving, func(r *round) {
			r.registry = reg
			r.openCore = func(ctx context.Context, root string) (*store.Store, error) {
				core, err := store.Open(ctx, root)
				opened = core
				return core, err
			}
		})
		if !used || opened == nil || opened.DB.Ping() == nil || r.snapshot().ErrorFor(ScopeBoth) != nil {
			t.Fatalf("round %d: used=%v result=%+v", i, used, r.snapshot())
		}
		if a.core != nil || a.registry != nil || a.ledger != nil || a.metrics != nil || a.stages != nil || a.awaitsSweep != nil {
			t.Fatalf("round %d kept its handles", i)
		}
		if i == 0 && (!a.staged || !r.databaseOutcome.More) {
			t.Fatal("lost the staged roster")
		}
		if i == 1 && (s.input() != 1 || s.fixture.query("SELECT current_status FROM opencode_session_state") != "finalized") {
			t.Fatal("roster was not resumed on both axes")
		}
	}
}

func TestOpenCodeCancelledStageUnderLock(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(1, 1)
	s.done()
	f := s.fixture
	before := f.query("SELECT current_generation FROM opencode_session_state")
	f.message(s.db, "s000001", "extra", 2, 3, 7)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var cancelled time.Time
	var counted int64
	var locks []*sql.Conn
	for _, db := range []*store.Store{s.core, s.sessions} {
		conn, err := db.DB.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		locks = append(locks, conn)
	}
	s.adapter.observe = func(u openCodeUnit) {
		if u.Kind == "view" && cancelled.IsZero() {
			for _, conn := range locks {
				if _, err := conn.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
					t.Fatal(err)
				}
			}
			// For an admitted slot the current axis can run before the new
			// history page. Keep exactly the amount committed at cancellation.
			counted = s.input()
			cancelled = time.Now()
			cancel()
		}
	}
	r := s.roundOnly(ctx)
	if s.adapter.staged && cancelled.IsZero() {
		r = s.roundOnly(ctx)
	}
	elapsed := time.Since(cancelled)
	if cancelled.IsZero() {
		t.Fatalf("missed projection: %+v", r.snapshot())
	}
	for _, conn := range locks {
		if _, err := conn.ExecContext(t.Context(), "ROLLBACK"); err != nil {
			t.Fatal(err)
		}
	}
	if r.snapshot().Usage.ErrorCode != "cancelled" {
		t.Fatalf("unexpected result: %+v", r.snapshot())
	}
	t.Logf("cancel to round return with both writers held: %s", elapsed)
	if elapsed > 2*time.Second {
		t.Fatal("cancelled stage exceeded shutdown budget")
	}
	generation := f.query("SELECT current_generation FROM opencode_session_state")
	stages := f.query("SELECT count(*) FROM opencode_session_state WHERE json_extract(head_evidence,'$.stage') IS NOT NULL")
	t.Logf("history %d -> %d, published generation %s -> %s, abandoned stages %s", counted, s.input(), before, generation, stages)
	if (counted != 1 && counted != 8) || s.input() != counted || generation != before || stages != "1" {
		t.Fatal("lost history, published a cancelled stage, or missed contention")
	}
	s.done()
	if s.input() != 8 || f.query("SELECT count(*) FROM opencode_session_state WHERE current_status='finalized' AND json_extract(head_evidence,'$.stage') IS NULL AND current_generation>?", before) != "1" {
		t.Fatal("retry did not reclaim the abandoned stage")
	}
}

func TestOpenCodeEarlyDetach(t *testing.T) {
	s := scheduledFixture(t)
	s.fixture.setAside(s.db, "missing")
	a := s.adapter
	for _, cancelled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		r := newRound(s.home)
		r.databases, r.registry, r.metrics = s.databases, s.registry, &ingest.Metrics{}
		var calls int
		a.source.bind = func(core *store.Store, reg *ingest.Registry, m *ingest.Metrics, awaitsSweep func(string) bool) {
			calls++
			if calls == 1 && (core != s.core || reg != s.registry || m != r.metrics) {
				t.Fatal("first bind did not receive round resources")
			}
			a.bind(core, reg, m, awaitsSweep)
			if cancelled && calls == 1 {
				cancel() // fail the registration read before observe
			}
		}
		dbs, err := r.captureDatabases(ctx, s.core, s.sessions)
		cancel()
		if !dbs.empty() || (cancelled && !errors.Is(err, context.Canceled)) || (!cancelled && err != nil) {
			t.Fatalf("cancelled=%t capture error=%v", cancelled, err)
		}
		dbs.close()
		if calls != 2 || a.core != nil || a.registry != nil || a.ledger != nil || a.metrics != nil {
			t.Fatalf("cancelled=%t bind calls=%d, handles not paired", cancelled, calls)
		}
	}
}

type cancelAfterFreeze struct {
	*openCodeDatabase
	cancel context.CancelFunc
}

func (a cancelAfterFreeze) Read(ctx context.Context, r usage.LogicalRound, key string) (func(context.Context) error, error) {
	commit, err := a.openCodeDatabase.Read(ctx, r, key)
	if err != nil {
		return nil, err
	}
	return func(call context.Context) error {
		err := commit(call)
		if len(a.stages) > 0 {
			a.cancel()
		}
		return err
	}, nil
}

func TestOpenCodeCancelBetweenReads(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(1, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.adapter.source.current = cancelAfterFreeze{s.adapter, cancel}
	s.roundOnly(ctx)
	r := s.roundOnly(ctx)
	if ctx.Err() == nil || r.snapshot().Usage.ErrorCode != "cancelled" || s.adapter.stages != nil || s.adapter.ledger != nil ||
		s.input() != 1 || s.fixture.query("SELECT count(*) FROM opencode_session_state WHERE current_generation=0 AND json_extract(head_evidence,'$.stage') IS NULL") != "1" {
		t.Fatalf("did not drain the interrupted freeze: %+v", r.snapshot())
	}
	s.adapter.source.current = s.adapter
	s.done()
	if s.input() != 1 {
		t.Fatal("recovery double counted history")
	}
}

func TestOpenCodeLocalSlotIdentity(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(1, 1)
	second, _, err := prepareStateRoot(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	home, err := filepath.EvalSymlinks(s.home)
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(home, alias); err != nil {
		t.Fatal(err)
	}
	original, registry := clientDatabases, localRounds.registry
	defer func() {
		localRounds.Lock()
		defer localRounds.Unlock()
		clientDatabases, localRounds.registry = original, registry
		delete(localRounds.databases, s.root)
		delete(localRounds.databases, second)
	}()
	localRounds.registry = s.registry
	var opened []*openCodeDatabase
	clientDatabases = func(root, home string) []*databaseSource {
		src := newOpenCodeDatabase(home, root)
		opened = append(opened, src.adapter.(*openCodeDatabase))
		return []*databaseSource{src}
	}
	run := func(root, path string) {
		t.Helper()
		result, err := localRequest(t.Context(), root, path, ScopeBoth, nil, nil)
		if err != nil || result.ErrorFor(ScopeBoth) != nil {
			t.Fatalf("local request: %v %+v", err, result)
		}
	}
	run(s.root, alias)
	run(s.root, home)
	if len(opened) != 1 || opened[0].root != s.root || opened[0].home != home || opened[0].core != nil || s.input() != 1 {
		t.Fatal("physical home did not resume its list")
	}
	run(second, home)
	other := physicalTempDir(t)
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, alias); err != nil {
		t.Fatal(err)
	}
	run(s.root, alias)
	if len(opened) != 3 || opened[1].root != second || opened[1].home != home || opened[2].root != s.root || opened[2].home != other || s.input() != 1 {
		t.Fatal("crossed state roots or followed an old home")
	}
}

type currentYieldProbe struct {
	currentProjection
	read func()
}

func (p currentYieldProbe) Read(context.Context, usage.LogicalRound, string) (func(context.Context) error, error) {
	p.read()
	return func(context.Context) error { return nil }, nil
}

func TestOpenCodeScanYieldChecksMaintenance(t *testing.T) {
	root, _, err := prepareStateRoot(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	r := newRound(t.TempDir())
	r.unclaimed = true
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r.requests = roundRequests{server: &server{stateRoot: root, round: r}, round: r}
	r.cancelWork = cancel
	clock := &batchClock{now: time.Now()}
	var intent *os.File
	r.waiting = func() bool {
		intent, err = tryIntent(root, unix.LOCK_EX)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { intent.Close() })
		return true
	}
	source := &databaseSource{current: currentYieldProbe{read: func() { clock.advance(databaseSlice) }}}
	source.schedule.now = clock.read
	scan := &pagedScan{
		round: r, database: &capturedDatabase{swept: true, source: source}, schedule: &source.schedule,
		admitted: true, current: []string{"finished", "waiting"},
	}
	outcome, err := scan.run(ctx, false)
	if intent == nil || !errors.Is(err, context.Canceled) || !r.pausing || outcome.More || outcome.Yielded != "" {
		t.Fatalf("normal yield passed a pending maintenance intent: %+v, %v", outcome, err)
	}
}
