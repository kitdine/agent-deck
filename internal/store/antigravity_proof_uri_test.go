package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
)

// Ask SQLite about the connection executing the statement, independently
// of the Store's path and the admission checks.
func coordinationMain(t *testing.T, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) string {
	t.Helper()
	var actual string
	if err := q.QueryRowContext(t.Context(), "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&actual); err != nil {
		t.Fatal(err)
	}
	return actual
}

func coordinationFile(t *testing.T, path string) os.FileInfo {
	t.Helper()
	file, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func TestAntigravityProofCoordinationActualDatabase(t *testing.T) {
	ctx := t.Context()
	base := physicalTempDir(t)
	root, other := filepath.Join(base, "run%41"), filepath.Join(base, "runA")
	for _, dir := range []string{root, other} {
		s, err := Open(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	target := coordinationFile(t, filepath.Join(root, "agentdeck.sqlite3"))
	foreign := coordinationFile(t, filepath.Join(other, "agentdeck.sqlite3"))
	if os.SameFile(target, foreign) {
		t.Fatal("need distinct databases")
	}
	scan, err := AcquireScanLock(ctx, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer scan.Release()
	core, err := OpenExisting(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	sessions, err := OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	access := AntigravityProofAccess{Usage: core, Session: sessions, UsageFailures: ingest.NewFailureCache(nil), SessionFailures: ingest.NewFailureCache(nil), AllWriters: true}
	r := NewAntigravityProofRound(ctx, root, access)
	if r == nil {
		t.Fatal("valid percent path refused")
	}
	defer r.Close()
	var reader string
	if !r.usage.connection(ctx, func(c *sql.Conn) error { reader = coordinationMain(t, c); return nil }) {
		t.Fatal("private reader refused")
	}
	p, err := r.Begin(ctx, ingest.AntigravityProofUsage, core.DB, beginCoordinationTx)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Rollback()
	writer := coordinationMain(t, p.Tx)
	err = p.Commit()
	if err != nil || !os.SameFile(target, coordinationFile(t, reader)) || !os.SameFile(target, coordinationFile(t, writer)) {
		t.Fatalf("reader=%q writer=%q commit=%v, want both on %q", filepath.Base(filepath.Dir(reader)), filepath.Base(filepath.Dir(writer)), err, filepath.Base(root))
	}
}

func TestAntigravityProofCoordinationReservedNames(t *testing.T) {
	ctx := t.Context()
	base := physicalTempDir(t)
	root := filepath.Join(base, "run%3F #+?mode=memory&cache=shared")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	scan, err := AcquireScanLock(ctx, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer scan.Release()
	for _, test := range []struct {
		name   string
		open   func(context.Context, string) (*Store, error)
		domain ingest.AntigravityProofDomain
		file   string
	}{
		{"create-core", Open, ingest.AntigravityProofUsage, "agentdeck.sqlite3"},
		{"create-session", OpenSessions, ingest.AntigravityProofSession, "sessions.sqlite3"},
		{"existing", OpenExisting, ingest.AntigravityProofUsage, "agentdeck.sqlite3"},
		{"current", OpenExistingCurrent, ingest.AntigravityProofUsage, "agentdeck.sqlite3"},
		{"read-core", OpenReadOnly, ingest.AntigravityProofUsage, "agentdeck.sqlite3"},
		{"read-session", OpenSessionsReadOnly, ingest.AntigravityProofSession, "sessions.sqlite3"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			s, err := test.open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			expected := coordinationFile(t, filepath.Join(root, test.file))
			bound := s.BindAntigravityProof(ctx, root, test.domain)
			if bound == nil || !os.SameFile(expected, bound.file) || !os.SameFile(expected, coordinationFile(t, coordinationMain(t, s.DB))) {
				t.Fatal("opener and lease do not identify the intended file")
			}
			if !bound.connection(ctx, func(c *sql.Conn) error {
				if !os.SameFile(expected, coordinationFile(t, coordinationMain(t, c))) {
					t.Error("wrong private reader")
				}
				return nil
			}) {
				t.Fatal("private connection refused")
			}
		})
	}
	entries, err := os.ReadDir(base)
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(root) {
		t.Fatalf("unexpected sibling files %v: %v", entries, err)
	}
}

func TestAntigravityProofCoordinationTransactionIdentity(t *testing.T) {
	f := newCoordinationFixture(t)
	ctx := t.Context()
	f.seed(t, ingest.AntigravityProofSession)
	other, err := OpenSessions(ctx, physicalTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if newProofLease(ctx, other.DB, f.sessions.path, other.DB) != nil {
		t.Fatal("issued a lease for another database's path")
	}
	// Both Stores are genuine. A mistaken callback must not substitute the
	// other transaction after the pool argument has passed the pointer check.
	wrong := func(ctx context.Context, _ *sql.DB) (*sql.Tx, func(), error) {
		return beginCoordinationTx(ctx, other.DB)
	}
	reject := func(p *AntigravityPublication, err error) {
		t.Helper()
		if p != nil {
			_ = p.Rollback()
		}
		if p != nil || !errors.Is(err, ErrAntigravityProofUnavailable) || other.DB.Stats().InUse != 0 {
			t.Fatalf("mismatched transaction: %v, in use=%d", err, other.DB.Stats().InUse)
		}
		f.idle(t)
	}
	reject(f.round.Begin(ctx, ingest.AntigravityProofSession, f.sessions.DB, wrong))
	c := f.round.Prepare(ctx, ingest.AntigravityProofUsage, f.src)
	if c == nil {
		t.Fatal("valid candidate refused")
	}
	reject(c.Begin(ctx, f.core.DB, wrong))
	// An idle reader already exists. Replace its name without touching the
	// open descriptor and check both re-binding and an in-flight commit.
	ro, err := OpenSessionsReadOnly(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	b := ro.BindAntigravityProof(ctx, f.root, ingest.AntigravityProofSession)
	if b == nil {
		t.Fatal("read lease refused")
	}
	batch, err := f.round.Begin(ctx, ingest.AntigravityProofSession, f.sessions.DB, beginCoordinationTx)
	if err != nil {
		t.Fatal(err)
	}
	defer batch.Rollback()
	path := f.sessions.path
	if err := os.Rename(path, path+".held"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Rename(path+".held", path); err != nil {
			t.Error(err)
		}
	}()
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if b.connection(ctx, func(*sql.Conn) error { t.Error("used replacement file"); return nil }) ||
		ro.BindAntigravityProof(ctx, f.root, ingest.AntigravityProofSession) != nil {
		t.Fatal("read lease survived file replacement")
	}
	if err := batch.Commit(); !errors.Is(err, ErrAntigravityProofUnavailable) {
		t.Fatalf("commit after replacement: %v", err)
	}
	if coordinationFile(t, path).Size() != 0 {
		t.Error("replacement was modified")
	}
	f.idle(t)
}
