package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
)

func poolMarker(t *testing.T, q sqliteRowQueryer) string {
	t.Helper()
	var marker string
	if err := q.QueryRowContext(t.Context(), "SELECT value FROM main.coordination_marker").Scan(&marker); err != nil {
		t.Fatal(err)
	}
	return marker
}

func temporarilyReplaceRoot(t *testing.T, a, b string, open func()) {
	t.Helper()
	move := func(from, to string) {
		t.Helper()
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
	}
	aside := filepath.Join(filepath.Dir(a), "aside")
	move(a, aside)
	defer move(aside, a)
	move(b, a)
	defer move(a, b)
	open()
}

// Keep A's first connection checked out. The second connection really opens B
// under A's name. Both directory entries are back in place before it is pooled.
func restoredPool(t *testing.T, f *coordinationFixture, db *sql.DB) (*sql.Conn, *Store) {
	t.Helper()
	ctx := t.Context()
	f.round.Close()
	if err := f.scan.Release(); err != nil {
		t.Fatal(err)
	}
	rootB := physicalTempDir(t)
	b, err := Open(ctx, rootB)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	for marker, s := range map[string]*Store{"A": f.core, "B": b} {
		var journal string
		if err := s.DB.QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil || journal != "wal" {
			t.Fatalf("journal %q: %v", journal, err)
		}
		if _, err := s.DB.Exec("CREATE TABLE coordination_marker(value TEXT)"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB.Exec("INSERT INTO coordination_marker VALUES (?)", marker); err != nil {
			t.Fatal(err)
		}
	}
	aFile, bFile := coordinationFile(t, f.core.path), coordinationFile(t, b.path)
	first, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close() })
	if poolMarker(t, first) != "A" || db.Stats().Idle != 0 {
		t.Fatal("expected to hold the only connection to A")
	}
	var second *sql.Conn
	temporarilyReplaceRoot(t, f.root, rootB, func() {
		second, err = db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = second.Close() })
		if poolMarker(t, second) != "B" {
			t.Fatal("second connection did not open B")
		}
	})
	if !os.SameFile(aFile, coordinationFile(t, f.core.path)) || !os.SameFile(bFile, coordinationFile(t, b.path)) ||
		coordinationMain(t, second) != f.core.path || poolMarker(t, first) != "A" || poolMarker(t, second) != "B" {
		t.Fatal("expected two different open files reporting A after restoration")
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	return first, b
}

func TestAntigravityProofCoordinationRestoredPool(t *testing.T) {
	for _, mode := range []string{"ordinary", "exclusive"} {
		t.Run(mode, func(t *testing.T) {
			f := newCoordinationFixture(t)
			ctx := t.Context()
			f.seed(t, ingest.AntigravityProofSession)
			f.seed(t, ingest.AntigravityProofUsage)
			db := f.core.DB
			first, b := restoredPool(t, f, db)
			lock, err := AcquireScanLock(ctx, f.root, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Release()
			f.round = NewAntigravityProofRound(ctx, f.root, f.access)
			defer f.round.Close()
			if f.round == nil || f.round.Prepare(ctx, ingest.AntigravityProofSession, f.src).Lender() == nil {
				t.Fatal("private reader failed to observe A's committed proof")
			}
			begin := func() (*AntigravityPublication, error) {
				if mode == "ordinary" {
					return f.round.Begin(ctx, ingest.AntigravityProofUsage, db, beginCoordinationTx)
				}
				c := f.round.Prepare(ctx, ingest.AntigravityProofUsage, f.src)
				if c.Lender() == nil {
					t.Fatal("missing peer proof")
				}
				return c.Begin(ctx, db, beginCoordinationTx)
			}
			p, err := begin()
			if mode == "ordinary" {
				// The displaced connection is retired and the batch takes a
				// new one, which writes A and leaves B alone.
				if err != nil || p.Unverified() || poolMarker(t, p.Tx) != "A" {
					t.Fatalf("batch after retiring the displaced connection: %v", err)
				}
				if _, err := p.Tx.Exec("UPDATE main.coordination_marker SET value='next'"); err != nil {
					t.Fatal(err)
				}
				if err := p.Commit(); err != nil {
					t.Fatal(err)
				}
				if aValue, bValue := poolMarker(t, first), poolMarker(t, b.DB); aValue != "next" || bValue != "B" {
					t.Fatalf("after the new connection A=%s B=%s", aValue, bValue)
				}
				if stats := db.Stats(); stats.InUse != 1 {
					t.Fatalf("expected only the original pinned connection in use, got %+v", stats)
				}
			} else if p != nil {
				defer p.Rollback()
				actual, value := coordinationMain(t, p.Tx), poolMarker(t, p.Tx)
				if err := p.Mark(f.src.Path); err != nil {
					t.Fatal(err)
				}
				if _, err := p.Tx.Exec("UPDATE main.coordination_marker SET value='wrong'"); err != nil {
					t.Fatal(err)
				}
				t.Errorf("stale transaction admitted: main=%s marker=%s commit=%v", actual, value, p.Commit())
			} else if !errors.Is(err, ErrAntigravityProofUnavailable) {
				t.Fatalf("unexpected refusal: %v", err)
			}
			if mode == "exclusive" {
				if aValue, bValue := poolMarker(t, first), poolMarker(t, b.DB); aValue != "A" || bValue != "B" {
					t.Fatalf("after rejection A=%s B=%s", aValue, bValue)
				}
				if stats := db.Stats(); stats.InUse != 1 || stats.Idle != 0 {
					t.Fatalf("expected only the original pinned connection, got %+v", stats)
				}
			}
			if err := first.Close(); err != nil {
				t.Fatal(err)
			}
			f.idle(t)
			valid, err := begin()
			if err != nil {
				t.Fatal(err)
			}
			defer valid.Rollback()
			if err := valid.Mark(f.src.Path); err != nil {
				t.Fatal(err)
			}
			if _, err := valid.Tx.Exec("UPDATE main.coordination_marker SET value='committed'"); err != nil {
				t.Fatal(err)
			}
			if err := valid.Commit(); err != nil {
				t.Fatal(err)
			}
			f.idle(t)
			if poolMarker(t, db) != "committed" || poolMarker(t, b.DB) != "B" {
				t.Fatal("healthy transaction did not commit to A alone")
			}
		})
	}
}

func TestAntigravityProofCoordinationRestoredReadLease(t *testing.T) {
	f := newCoordinationFixture(t)
	ctx := t.Context()
	original, err := OpenReadOnly(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer original.Close()
	first, _ := restoredPool(t, f, original.DB)
	if poolMarker(t, original.DB) != "B" {
		t.Fatal("stale reader was not pooled")
	}
	reader, err := OpenReadOnly(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if reader.DB != original.DB {
		t.Fatal("did not reuse the read pool")
	}
	if reader.BindAntigravityProof(ctx, f.root, ingest.AntigravityProofUsage) != nil {
		t.Error("issued A's proof lease using B's connection")
	}
	if poolMarker(t, reader.DB) != "A" {
		t.Error("stale reader remained in the pool")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if original.DB.Stats().InUse != 0 {
		t.Fatal("leaked pooled reader")
	}
}

func TestAntigravityProofCoordinationPrivateIdentity(t *testing.T) {
	ctx := t.Context()
	a, b := physicalTempDir(t), physicalTempDir(t)
	owner, err := OpenSessions(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	other, err := OpenSessions(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.DB.Exec("CREATE TABLE coordination_marker(value TEXT); INSERT INTO coordination_marker VALUES ('B')"); err != nil {
		t.Fatal(err)
	}
	private, err := openProofReader(owner.path)
	if err != nil {
		t.Fatal(err)
	}
	defer private.Close()
	var conn *sql.Conn
	defer func() {
		if conn != nil {
			if err := conn.Close(); err != nil {
				t.Error(err)
			}
		}
	}()
	temporarilyReplaceRoot(t, a, b, func() {
		conn, err = private.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		// SQLite opens the WAL on first read. Read B while its WAL is still at A's path.
		if poolMarker(t, conn) != "B" {
			t.Fatal("private reader did not open B")
		}
	})
	if coordinationMain(t, conn) != owner.path || poolMarker(t, conn) != "B" {
		t.Fatal("private reader did not keep B under A's name")
	}
	if owner.proof == nil || owner.proof.matchesMain(ctx, conn, owner.path) {
		t.Fatal("private reader confused B with A")
	}
	bare, err := sql.Open("sqlite", sqliteFileURI(owner.path, "mode=ro"))
	if err != nil {
		t.Fatal(err)
	}
	defer bare.Close()
	if coordinationMain(t, bare) != owner.path || newProofLease(ctx, bare, owner.path, bare) != nil {
		t.Fatal("bare pool issued a lease without physical connection binding")
	}
}
