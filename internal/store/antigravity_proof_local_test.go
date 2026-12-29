package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/platform"
)

func TestAntigravityProofCoordinationLocalPublication(t *testing.T) {
	const usage, session = ingest.AntigravityProofUsage, ingest.AntigravityProofSession
	for _, tc := range []struct {
		name         string
		domain, peer ingest.AntigravityProofDomain
		peerFile     string
		query        string
	}{
		{"usage", usage, session, "sessions.sqlite3", "SELECT antigravity_proof FROM usage_source_files WHERE path=?"},
		{"session", session, usage, "agentdeck.sqlite3", "SELECT antigravity_proof FROM session_sources WHERE source_path=?"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, root, src := t.Context(), physicalTempDir(t), coordinationSource(t)
			if ReserveLocalAntigravityProofRound(ctx, root, tc.domain) != nil {
				t.Fatal("reserved without scan.lock")
			}
			scan, err := AcquireScanLock(ctx, root, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer scan.Release()
			var local *Store
			if tc.domain == usage {
				// A watch iteration already has an authorized core handle.
				local, err = Open(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				defer local.Close()
			}
			r := ReserveLocalAntigravityProofRound(ctx, root, tc.domain)
			if r == nil {
				t.Fatal("cannot reserve local round")
			}
			defer r.Close()
			if tc.domain == session {
				// Rebuild opens the database inside the existing state lock.
				state, err := AcquireLock(ctx, root, 0)
				if err != nil {
					t.Fatal(err)
				}
				defer state.Release()
				local, err = OpenSessions(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				defer local.Close()
			}
			if _, err := r.Begin(ctx, tc.domain, local.DB, beginCoordinationTx); !errors.Is(err, ErrAntigravityProofUnavailable) {
				t.Fatalf("unbound writer: %v", err)
			}
			if r.BindLocal(ctx, &Store{DB: local.DB, path: local.path}) || !r.BindLocal(ctx, local) || r.BindLocal(ctx, local) {
				t.Fatal("binding must require one admitted Store and be immutable")
			}
			if r.Store(tc.peer) != nil || r.Prepare(ctx, tc.domain, src) != nil || r.Prepare(ctx, tc.peer, src) != nil {
				t.Fatal("local round granted peer access")
			}
			if _, err := r.Begin(ctx, tc.peer, local.DB, beginCoordinationTx); !errors.Is(err, ErrAntigravityProofUnavailable) {
				t.Fatalf("peer writer: %v", err)
			}
			p, err := r.Begin(ctx, tc.domain, local.DB, beginCoordinationTx)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Rollback()
			if err := p.Mark(src.Path); err != nil {
				t.Fatal(err)
			}
			row := writeCoordinationProof(t, r.Store(tc.domain), src, p.Tx.Exec)
			if err := p.Commit(); err != nil {
				t.Fatal(err)
			}
			var raw []byte
			if err := local.DB.QueryRow(tc.query, src.Path).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			if record, err := ingest.DecodeAntigravityProofRecord(raw, row); err != nil || record == nil || len(raw) != 159 {
				t.Fatalf("expected P without E, got %d bytes: %v", len(raw), err)
			}
			if len(r.writers) != 0 || r.active[tc.domain] || !coordinationLeaseFree(local) || local.DB.Stats().InUse != 0 {
				t.Fatal("local publication leaked ownership")
			}
			for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
				if _, err := os.Lstat(filepath.Join(root, tc.peerFile+suffix)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("unexpected peer file %q: %v", tc.peerFile+suffix, err)
				}
			}
		})
	}
}

func TestAntigravityProofCoordinationLocalAuthority(t *testing.T) {
	f := newCoordinationFixture(t)
	ctx := t.Context()
	const usage, session = ingest.AntigravityProofUsage, ingest.AntigravityProofSession
	reserve := func() *AntigravityProofRound { return ReserveLocalAntigravityProofRound(ctx, f.root, usage) }
	f.seed(t, session)
	if f.round.Prepare(ctx, usage, f.src).Lender() == nil || reserve() != nil {
		t.Fatal("a dual round must retain exclusive coordination of the scan")
	}
	f.round.Close()
	state, err := AcquireLock(ctx, f.root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Release()
	if reserve() != nil {
		t.Fatal("reserved inside state.lock")
	}
	if err := state.Release(); err != nil {
		t.Fatal(err)
	}
	a := f.access
	a.SessionFailures = nil
	if NewAntigravityProofRound(ctx, f.root, a) != nil {
		t.Fatal("missing peer cache admitted as a dual round")
	}
	f.round = reserve()
	defer f.round.Close()
	if f.round == nil || f.round.BindLocal(ctx, f.sessions) || !f.round.BindLocal(ctx, f.core) {
		t.Fatal("wrong local domain admitted or valid domain refused")
	}
	if f.round.Prepare(ctx, usage, f.src) != nil || NewAntigravityProofRound(ctx, f.root, f.access) != nil ||
		ReserveLocalAntigravityProofRound(ctx, f.root, session) != nil {
		t.Fatal("local round obtained peer evidence or shared its scan token")
	}
	wrong := func(ctx context.Context, _ *sql.DB) (*sql.Tx, func(), error) {
		return beginCoordinationTx(ctx, f.sessions.DB)
	}
	for _, test := range []struct {
		db    *sql.DB
		begin AntigravityBegin
	}{{f.sessions.DB, beginCoordinationTx}, {f.core.DB, wrong}} {
		if p, err := f.round.Begin(ctx, usage, test.db, test.begin); p != nil || !errors.Is(err, ErrAntigravityProofUnavailable) {
			t.Fatalf("wrong pool or transaction admitted: %v", err)
		}
		f.idle(t)
	}
	p, err := f.round.Begin(ctx, usage, f.core.DB, beginCoordinationTx)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Rollback()
	if err := p.Mark(f.src.Path); err != nil {
		t.Fatal(err)
	}
	f.round.Close()
	if reserve() != nil || NewAntigravityProofRound(ctx, f.root, f.access) != nil {
		t.Fatal("scan token released before rollback")
	}
	if err := p.Rollback(); err != nil {
		t.Fatal(err)
	}
	f.idle(t)
	dual := NewAntigravityProofRound(ctx, f.root, f.access)
	defer dual.Close()
	if dual == nil || dual.Prepare(ctx, usage, f.src).Lender() == nil {
		t.Fatal("dual round did not regain the token and committed peer proof")
	}
}

func TestAntigravityProofCoordinationLocalReservation(t *testing.T) {
	ctx, root := t.Context(), physicalTempDir(t)
	const session = ingest.AntigravityProofSession
	first, err := AcquireScanLock(ctx, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Release()
	if ReserveLocalAntigravityProofRound(ctx, root, 0) != nil {
		t.Fatal("unspecified domain reserved the token")
	}
	stale := ReserveLocalAntigravityProofRound(ctx, root, session)
	defer stale.Close()
	local, err := OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	reader, err := OpenSessionsReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if stale == nil || stale.BindLocal(ctx, reader) {
		t.Fatal("expected a reservation that refuses a read-only handle")
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	second, err := AcquireScanLock(ctx, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Release()
	if stale.BindLocal(ctx, local) {
		t.Fatal("bound across scan.lock generations")
	}
	fresh := ReserveLocalAntigravityProofRound(ctx, root, session)
	defer fresh.Close()
	if !fresh.BindLocal(ctx, local) {
		t.Fatal("new token refused the same valid Store")
	}
	if err := second.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.Begin(ctx, session, local.DB, beginCoordinationTx); !errors.Is(err, ErrAntigravityProofUnavailable) {
		t.Fatalf("begin after scan.lock release: %v", err)
	}
}

func TestAntigravityProofCoordinationLocalRevocation(t *testing.T) {
	f := newCoordinationFixture(t)
	ctx := t.Context()
	const usage = ingest.AntigravityProofUsage
	f.seed(t, usage)
	f.round.Close()
	f.round = ReserveLocalAntigravityProofRound(ctx, f.root, usage)
	defer f.round.Close()
	if !f.round.BindLocal(ctx, f.core) {
		t.Fatal("cannot bind local writer")
	}
	p, err := f.round.Begin(ctx, usage, f.core.DB, beginCoordinationTx)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Rollback()
	if err := p.Mark(f.src.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Tx.Exec("DELETE FROM usage_source_files"); err != nil {
		t.Fatal(err)
	}
	if err := f.core.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.Commit(); !errors.Is(err, ErrAntigravityProofUnavailable) {
		t.Fatalf("commit after close: %v", err)
	}
	f.idle(t)
	reader, err := OpenReadOnly(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var count int
	if err := reader.DB.QueryRow("SELECT count(*) FROM usage_source_files").Scan(&count); err != nil || count != 1 {
		t.Fatalf("lost pre-close publication: rows=%d err=%v", count, err)
	}
}

func TestAntigravityProofCoordinationLocalCommit(t *testing.T) {
	f := newCoordinationFixture(t)
	f.round.Close()
	f.round = ReserveLocalAntigravityProofRound(t.Context(), f.root, ingest.AntigravityProofSession)
	defer f.round.Close()
	if !f.round.BindLocal(t.Context(), f.sessions) {
		t.Fatal("cannot bind local writer")
	}
	testOrdinaryCommit(t, f, false)
}

func TestReserveLocalAntigravityProofRoundGuardsStateRoot(t *testing.T) {
	ctx := t.Context()
	account, err := platform.AccountHome()
	if err != nil {
		t.Fatal(err)
	}
	physicalAccount, err := filepath.EvalSymlinks(account)
	if err != nil {
		t.Fatal(err)
	}
	protected := filepath.Join(physicalAccount, ".agentdeck")
	if err := os.MkdirAll(protected, platform.DirectoryMode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(protected) })

	var refused *platform.ErrStateOwnershipRefused
	if _, err := platform.GuardStateRoot(protected); !errors.As(err, &refused) {
		t.Fatalf("expected protected root to be refused, got %v", err)
	}

	token, err := newLockToken()
	if err != nil {
		t.Fatal(err)
	}
	lock, err := createLockEntry(filepath.Join(protected, "scan.lock"), token)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()

	alias := filepath.Join(physicalTempDir(t), "alias")
	if err := os.Symlink(protected, alias); err != nil {
		t.Fatal(err)
	}

	if r := ReserveLocalAntigravityProofRound(ctx, protected, ingest.AntigravityProofUsage); r != nil {
		r.Close()
		t.Fatal("reserved protected state root without ownership guard")
	}
	if r := ReserveLocalAntigravityProofRound(ctx, alias, ingest.AntigravityProofSession); r != nil {
		r.Close()
		t.Fatal("reserved symlink to protected state root without ownership guard")
	}
}
