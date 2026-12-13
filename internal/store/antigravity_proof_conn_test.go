package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
)

// openHookDriver runs around each physical Open, between openProofConn's two
// observations, to change the state root while SQLite opens the file.
// Every physical connection it returns counts its own Close, so a test can
// tell a discarded connection from a leaked one.
type openHookDriver struct {
	base   driver.Driver
	mu     sync.Mutex
	opens  int
	closes int
	around func(attempt int, open func() (driver.Conn, error)) (driver.Conn, error)
}

type closeCountingConn struct {
	sqliteDriverConn
	d *openHookDriver
}

func (c *closeCountingConn) Close() error {
	c.d.mu.Lock()
	c.d.closes++
	c.d.mu.Unlock()
	return c.sqliteDriverConn.Close()
}

func (d *openHookDriver) Open(dsn string) (driver.Conn, error) {
	d.mu.Lock()
	d.opens++
	attempt, around := d.opens, d.around
	d.mu.Unlock()
	open := func() (driver.Conn, error) {
		raw, err := d.base.Open(dsn)
		if conn, ok := raw.(sqliteDriverConn); ok && err == nil {
			return &closeCountingConn{conn, d}, nil
		}
		return raw, err
	}
	if around == nil {
		return open()
	}
	return around(attempt, open)
}

func (d *openHookDriver) set(around func(int, func() (driver.Conn, error)) (driver.Conn, error)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.opens, d.closes, d.around = 0, 0, around
}

func (d *openHookDriver) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.opens
}

func (d *openHookDriver) closed() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.closes
}

func newOpenHookDriver(t *testing.T) *openHookDriver {
	t.Helper()
	base, err := registeredSQLiteDriver()
	if err != nil {
		t.Fatal(err)
	}
	return &openHookDriver{base: base}
}

// installOpenHook routes every store connector opened from now on through d.
func installOpenHook(t *testing.T) *openHookDriver {
	t.Helper()
	d := newOpenHookDriver(t)
	previous := registeredSQLiteDriver
	registeredSQLiteDriver = func() (driver.Driver, error) { return d, nil }
	t.Cleanup(func() { registeredSQLiteDriver = previous })
	return d
}

// churnOnce performs change during the first n physical Opens only.
func churnOnce(n int, change func()) func(int, func() (driver.Conn, error)) (driver.Conn, error) {
	return func(attempt int, open func() (driver.Conn, error)) (driver.Conn, error) {
		if attempt <= n {
			change()
		}
		return open()
	}
}

// unrelatedStateWrite is what scan receipts, serving snapshots and state.lock
// do to the root directory: create and remove an entry.
func unrelatedStateWrite(t *testing.T, root string) func() {
	return func() {
		name := filepath.Join(root, "scan-receipts.json.tmp")
		if err := os.WriteFile(name, []byte("{}"), 0o600); err != nil {
			t.Error(err)
		}
		if err := os.Remove(name); err != nil {
			t.Error(err)
		}
	}
}

func markedDatabase(t *testing.T, path, marker string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", sqliteFileURI(path, "mode=rwc"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE coordination_marker(value TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO coordination_marker VALUES (?)", marker); err != nil {
		t.Fatal(err)
	}
}

type proofConnector struct {
	d    *openHookDriver
	path string
}

func (c proofConnector) Connect(context.Context) (driver.Conn, error) {
	return openProofConn(c.d, sqliteFileURI(c.path, "mode=rw&"+writablePragmas), c.path)
}

func (c proofConnector) Driver() driver.Driver { return c.d }

// openedThroughHook opens one physical connection and reports its proof
// identity, the marker of the file SQLite really opened, and how many physical
// connections Connect closed before handing this one over.
func openedThroughHook(t *testing.T, d *openHookDriver, path string) (sqliteMain, string, int) {
	t.Helper()
	db := sql.OpenDB(proofConnector{d, path})
	defer db.Close()
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var main sqliteMain
	if err := conn.Raw(func(raw any) error {
		if pc, ok := raw.(*proofConn); ok {
			main = pc.main
		} else {
			t.Errorf("unexpected driver connection %T", raw)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var marker string
	if err := conn.QueryRowContext(t.Context(), "SELECT value FROM main.coordination_marker").Scan(&marker); err != nil {
		t.Fatal(err)
	}
	return main, marker, d.closed()
}

func TestProofConnSurvivesNormalChangesDuringOpen(t *testing.T) {
	t.Run("unrelated state write", func(t *testing.T) {
		root := t.TempDir()
		path := filepath.Join(root, "agentdeck.sqlite3")
		markedDatabase(t, path, "A")
		d := newOpenHookDriver(t)
		d.set(churnOnce(1, unrelatedStateWrite(t, root)))
		main, marker, closed := openedThroughHook(t, d, path)
		if !main.same(observeSQLiteMain(path)) || marker != "A" {
			t.Fatalf("an unrelated write in the root left no proof identity: main=%q marker=%s opens=%d", main.path, marker, d.count())
		}
		if d.count() != 2 || closed != 1 {
			t.Fatalf("opens=%d closed=%d, want the unverifiable Open closed and replaced once", d.count(), closed)
		}
	})
	t.Run("wal checkpoint", func(t *testing.T) {
		root := t.TempDir()
		s, err := Open(t.Context(), root)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		for _, statement := range []string{"CREATE TABLE coordination_marker(value TEXT)", "INSERT INTO coordination_marker VALUES ('A')"} {
			if _, err := s.DB.Exec(statement); err != nil {
				t.Fatal(err)
			}
		}
		var checkpointed sqliteMain
		d := newOpenHookDriver(t)
		d.set(churnOnce(1, func() {
			before := observeSQLiteMain(s.path)
			if _, err := s.DB.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
				t.Error(err)
			}
			checkpointed = observeSQLiteMain(s.path)
			if !before.same(checkpointed) || unchangedDuringOpen(before.file, checkpointed.file) {
				t.Error("the checkpoint did not change the database file in place")
			}
		}))
		main, marker, closed := openedThroughHook(t, d, s.path)
		if !main.same(observeSQLiteMain(s.path)) || marker != "A" || d.count() != 2 || closed != 1 {
			t.Fatalf("a WAL checkpoint left no proof identity: main=%q marker=%s opens=%d closed=%d", main.path, marker, d.count(), closed)
		}
	})
	t.Run("bounded", func(t *testing.T) {
		root := t.TempDir()
		path := filepath.Join(root, "agentdeck.sqlite3")
		markedDatabase(t, path, "A")
		d := newOpenHookDriver(t)
		d.set(churnOnce(proofOpenAttempts+10, unrelatedStateWrite(t, root)))
		main, marker, closed := openedThroughHook(t, d, path)
		if main.path != "" || marker != "A" || d.count() != proofOpenAttempts || closed != proofOpenAttempts-1 {
			t.Fatalf("persistent churn: main=%q marker=%s opens=%d closed=%d, want no identity after %d opens and every discarded one closed", main.path, marker, d.count(), closed, proofOpenAttempts)
		}
	})
}

// A connection with a proof identity must have opened that very file. Each
// case really points SQLite at a different database during Open.
func TestProofConnRefusesSwitchedFilesDuringOpen(t *testing.T) {
	setup := func(t *testing.T) (pathA, pathB string) {
		parent := t.TempDir()
		pathA = filepath.Join(parent, "a", "agentdeck.sqlite3")
		pathB = filepath.Join(parent, "b", "agentdeck.sqlite3")
		markedDatabase(t, pathA, "A")
		markedDatabase(t, pathB, "B")
		return pathA, pathB
	}
	move := func(t *testing.T, from, to string) {
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
	}
	swapDuringFirstOpen := func(t *testing.T, a, b string) func(int, func() (driver.Conn, error)) (driver.Conn, error) {
		return func(attempt int, open func() (driver.Conn, error)) (driver.Conn, error) {
			if attempt != 1 {
				return open()
			}
			aside := a + ".aside"
			move(t, a, aside)
			move(t, b, a)
			defer move(t, aside, a)
			defer move(t, a, b)
			return open()
		}
	}
	t.Run("file renamed away and back", func(t *testing.T) {
		pathA, pathB := setup(t)
		d := newOpenHookDriver(t)
		d.set(swapDuringFirstOpen(t, pathA, pathB))
		main, marker, closed := openedThroughHook(t, d, pathA)
		if main.path != "" && marker != "A" {
			t.Fatalf("proof identity of A on a connection to %s", marker)
		}
		if closed != d.count()-1 {
			t.Fatalf("opens=%d closed=%d, want every discarded connection closed", d.count(), closed)
		}
	})
	t.Run("root renamed away and back", func(t *testing.T) {
		pathA, pathB := setup(t)
		d := newOpenHookDriver(t)
		d.set(swapDuringFirstOpen(t, filepath.Dir(pathA), filepath.Dir(pathB)))
		main, marker, closed := openedThroughHook(t, d, pathA)
		if main.path != "" && marker != "A" {
			t.Fatalf("proof identity of A on a connection to %s", marker)
		}
		if closed != d.count()-1 {
			t.Fatalf("opens=%d closed=%d, want every discarded connection closed", d.count(), closed)
		}
	})
	t.Run("file replaced", func(t *testing.T) {
		pathA, pathB := setup(t)
		d := newOpenHookDriver(t)
		d.set(func(attempt int, open func() (driver.Conn, error)) (driver.Conn, error) {
			if attempt == 1 {
				move(t, pathB, pathA)
			}
			return open()
		})
		main, marker, closed := openedThroughHook(t, d, pathA)
		if main.path != "" || marker != "B" || d.count() != 1 || closed != 0 {
			t.Fatalf("observed replacement: main=%q marker=%s opens=%d closed=%d, want no identity and no retry", main.path, marker, d.count(), closed)
		}
	})
	t.Run("file replaced by symlink", func(t *testing.T) {
		pathA, pathB := setup(t)
		if err := os.Remove(pathA); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(pathB, pathA); err != nil {
			t.Fatal(err)
		}
		d := newOpenHookDriver(t)
		main, marker, closed := openedThroughHook(t, d, pathA)
		if main.path != "" || marker != "B" || d.count() != 1 || closed != 0 {
			t.Fatalf("symlinked database: main=%q marker=%s opens=%d closed=%d", main.path, marker, d.count(), closed)
		}
	})
}

// Store-level shape of the measured failure: the lease connection and a later
// pool connection open while the root changes, and usage still binds.
func TestAntigravityProofBindsDespiteStateWritesDuringOpen(t *testing.T) {
	ctx := t.Context()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	seed, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	d := installOpenHook(t)
	core := filepath.Join(root, "agentdeck.sqlite3")
	var armed atomic.Bool
	armed.Store(true)
	d.set(func(attempt int, open func() (driver.Conn, error)) (driver.Conn, error) {
		if armed.CompareAndSwap(true, false) {
			unrelatedStateWrite(t, root)()
		}
		return open()
	})
	lock, err := AcquireScanLock(ctx, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	s, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if armed.Load() || s.path != core {
		t.Fatalf("no physical Open of the core database changed the root (opens=%d)", d.count())
	}
	sessions, err := OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	access := AntigravityProofAccess{Usage: s, Session: sessions, UsageFailures: ingest.NewFailureCache(nil), SessionFailures: ingest.NewFailureCache(nil), AllWriters: true}
	round := NewAntigravityProofRound(ctx, root, access)
	if round == nil || round.Store(ingest.AntigravityProofUsage) == nil {
		t.Fatal("bind_usage refused after an unrelated write during the lease Open")
	}
	defer round.Close()

	// Pin every idle connection so the batch needs a new physical one, opened
	// while the root changes again.
	var pinned []*sql.Conn
	for s.DB.Stats().Idle > 0 {
		c, err := s.DB.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		pinned = append(pinned, c)
	}
	defer func() {
		for _, c := range pinned {
			_ = c.Close()
		}
	}()
	opened := s.DB.Stats().OpenConnections
	d.set(churnOnce(1, unrelatedStateWrite(t, root)))
	p, err := round.Begin(ctx, ingest.AntigravityProofUsage, s.DB, beginCoordinationTx)
	if err != nil {
		t.Fatalf("batch on a connection opened during a state write: %v (opens=%d)", err, d.count())
	}
	defer p.Rollback()
	if d.count() == 0 || s.DB.Stats().OpenConnections <= opened {
		t.Fatal("the batch did not open a new physical connection")
	}
}
