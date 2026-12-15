package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
)

// openHookDriver runs around each physical Open, between openProofConn's
// observations, to change the state root while SQLite opens the file.
type openHookDriver struct {
	base   driver.Driver
	mu     sync.Mutex
	opens  int
	around func(attempt int, open func() (driver.Conn, error)) (driver.Conn, error)
}

func (d *openHookDriver) Open(dsn string) (driver.Conn, error) {
	d.mu.Lock()
	d.opens++
	attempt, around := d.opens, d.around
	d.mu.Unlock()
	open := func() (driver.Conn, error) { return d.base.Open(dsn) }
	if around == nil {
		return open()
	}
	return around(attempt, open)
}

func (d *openHookDriver) set(around func(int, func() (driver.Conn, error)) (driver.Conn, error)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.opens, d.around = 0, around
}

func (d *openHookDriver) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.opens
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
// identity and the marker of the file SQLite really opened.
func openedThroughHook(t *testing.T, d *openHookDriver, path string) (sqliteMain, string) {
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
	if d.count() != 1 {
		t.Fatalf("one connection took %d opens", d.count())
	}
	return main, marker
}

// An import keeps writing the root and the database, so change times move
// during nearly every Open. None of that says anything about which file the
// connection holds.
func TestProofConnSurvivesNormalChangesDuringOpen(t *testing.T) {
	t.Run("state write on every open", func(t *testing.T) {
		root := t.TempDir()
		path := filepath.Join(root, "agentdeck.sqlite3")
		markedDatabase(t, path, "A")
		d := newOpenHookDriver(t)
		write := unrelatedStateWrite(t, root)
		d.set(func(_ int, open func() (driver.Conn, error)) (driver.Conn, error) {
			write()
			conn, err := open()
			write()
			return conn, err
		})
		main, marker := openedThroughHook(t, d, path)
		if !main.same(observeSQLiteMain(path)) || marker != "A" {
			t.Fatalf("writes in the root left no proof identity: main=%q marker=%s", main.path, marker)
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
		d := newOpenHookDriver(t)
		d.set(churnOnce(1, func() {
			before := changedAt(t, s.path)
			if _, err := s.DB.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
				t.Error(err)
			}
			if changedAt(t, s.path) == before {
				t.Error("the checkpoint did not change the database file in place")
			}
		}))
		main, marker := openedThroughHook(t, d, s.path)
		if !main.same(observeSQLiteMain(s.path)) || marker != "A" {
			t.Fatalf("a WAL checkpoint left no proof identity: main=%q marker=%s", main.path, marker)
		}
	})
}

func changedAt(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	_, at, ok := ingest.FileGeneration(info)
	if !ok {
		t.Fatal("no change time")
	}
	return at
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
	// Every observation sees A at its name; only the Open sees B.
	swapDuringOpen := func(t *testing.T, a, b string) func(int, func() (driver.Conn, error)) (driver.Conn, error) {
		return func(_ int, open func() (driver.Conn, error)) (driver.Conn, error) {
			aside := a + ".aside"
			move(t, a, aside)
			move(t, b, a)
			defer move(t, aside, a)
			defer move(t, a, b)
			return open()
		}
	}
	for _, tc := range []struct {
		name string
		at   func(string) string
	}{
		{"file renamed away and back", func(path string) string { return path }},
		{"root renamed away and back", filepath.Dir},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pathA, pathB := setup(t)
			d := newOpenHookDriver(t)
			d.set(swapDuringOpen(t, tc.at(pathA), tc.at(pathB)))
			main, marker := openedThroughHook(t, d, pathA)
			if main.path != "" || marker != "B" {
				t.Fatalf("switched database: main=%q marker=%s, want B without identity", main.path, marker)
			}
		})
	}
	t.Run("file replaced", func(t *testing.T) {
		pathA, pathB := setup(t)
		d := newOpenHookDriver(t)
		d.set(churnOnce(1, func() { move(t, pathB, pathA) }))
		main, marker := openedThroughHook(t, d, pathA)
		if main.path != "" || marker != "B" {
			t.Fatalf("observed replacement: main=%q marker=%s, want no identity", main.path, marker)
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
		main, marker := openedThroughHook(t, d, pathA)
		if main.path != "" || marker != "B" {
			t.Fatalf("symlinked database: main=%q marker=%s", main.path, marker)
		}
	})
}

// The descriptor read from the driver is the database file's own. A driver
// upgrade that moves those handles fails here.
func TestProofConnReadsOpenedDescriptor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agentdeck.sqlite3")
	markedDatabase(t, path, "A")
	d := newOpenHookDriver(t)
	raw, err := d.Open(sqliteFileURI(path, "mode=rw&"+writablePragmas))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	dev, ino, ok := openedMain(raw)
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !ok || !(sqliteMain{path: path, file: info}).holds(dev, ino) {
		t.Fatalf("opened main = %d:%d ok=%v, not %s", dev, ino, ok, path)
	}
}

// Store-level shape of the measured failure: the lease connection and later
// pool connections open while the root changes, and usage binds and writes.
func TestAntigravityProofBindsDespiteStateWritesDuringOpen(t *testing.T) {
	ctx := t.Context()
	root := physicalTempDir(t)
	seed, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	d := installOpenHook(t)
	write := unrelatedStateWrite(t, root)
	churn := func(_ int, open func() (driver.Conn, error)) (driver.Conn, error) {
		write()
		conn, err := open()
		write()
		return conn, err
	}
	d.set(churn)
	lock, err := AcquireScanLock(ctx, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	s, sessions, round := boundRound(t, root)
	defer s.Close()
	defer sessions.Close()
	defer round.Close()

	// Pin every idle connection so the batch needs a new physical one, opened
	// while the root changes again.
	defer pinIdle(t, s.DB)()
	opened := s.DB.Stats().OpenConnections
	d.set(churn)
	p, err := round.Begin(ctx, ingest.AntigravityProofUsage, s.DB, beginCoordinationTx)
	if err != nil {
		t.Fatalf("batch on a connection opened during a state write: %v (opens=%d)", err, d.count())
	}
	defer p.Rollback()
	if p.Unverified() || d.count() != 1 || s.DB.Stats().OpenConnections <= opened {
		t.Fatalf("unverified=%v opens=%d, want one new proven connection", p.Unverified(), d.count())
	}
}

func boundRound(t *testing.T, root string) (*Store, *Store, *AntigravityProofRound) {
	t.Helper()
	ctx := t.Context()
	s, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	access := AntigravityProofAccess{Usage: s, Session: sessions, UsageFailures: ingest.NewFailureCache(nil), SessionFailures: ingest.NewFailureCache(nil), AllWriters: true}
	round := NewAntigravityProofRound(ctx, root, access)
	if round == nil || round.Store(ingest.AntigravityProofUsage) == nil || round.Store(ingest.AntigravityProofSession) == nil {
		t.Fatal("binding refused")
	}
	return s, sessions, round
}

func pinIdle(t *testing.T, db *sql.DB) func() {
	t.Helper()
	var pinned []*sql.Conn
	for db.Stats().Idle > 0 {
		c, err := db.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		pinned = append(pinned, c)
	}
	return func() {
		for _, c := range pinned {
			_ = c.Close()
		}
	}
}

// probe replaces what the driver reports for the next n opened connections.
func probe(t *testing.T, n int, answer func() (uint64, uint64, bool)) {
	t.Helper()
	original := mainOpened
	t.Cleanup(func() { mainOpened = original })
	calls := new(atomic.Int64)
	mainOpened = func(conn driver.Conn) (uint64, uint64, bool) {
		if calls.Add(1) <= int64(n) {
			return answer()
		}
		return original(conn)
	}
}

// A batch on a connection that does not prove the leased database retires it
// and tries another. A connection to another file is refused to the end. One
// that cannot be told apart leaves a batch that may write only what has no
// part in proofs, and never an exclusive one.
func TestAntigravityProofBatchReplacesUnprovenConnection(t *testing.T) {
	other := func() (uint64, uint64, bool) { return 0, 0, true }
	unknown := func() (uint64, uint64, bool) { return 0, 0, false }
	for _, tc := range []struct {
		name       string
		bad        int
		answer     func() (uint64, uint64, bool)
		wantErr    bool
		unverified bool
		tries      int64
	}{
		{"one other file", 1, other, false, false, 2},
		{"one unknown", 1, unknown, false, false, 2},
		{"always another file", 1 << 20, other, true, false, proofAttempts},
		{"always unknown", 1 << 20, unknown, false, true, proofAttempts + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, root := t.Context(), physicalTempDir(t)
			lock, err := AcquireScanLock(ctx, root, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Release()
			s, sessions, round := boundRound(t, root)
			defer s.Close()
			defer sessions.Close()
			defer round.Close()
			// One proven connection stays in use and none is kept idle, so every
			// try of the batch opens its own and nothing else opens any.
			held, err := s.DB.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer held.Close()
			s.DB.SetMaxIdleConns(0)
			probe(t, tc.bad, tc.answer)
			var tries int64
			begin := func(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
				tries++
				return beginCoordinationTx(ctx, db)
			}
			p, err := round.Begin(ctx, ingest.AntigravityProofUsage, s.DB, begin)
			if tc.wantErr {
				if !errors.Is(err, ErrAntigravityProofUnavailable) || tries != tc.tries {
					t.Fatalf("other database: %v after %d tries", err, tries)
				}
				// The refused batch left nothing reserved.
				mainOpened = openedMain
				p, err = round.Begin(ctx, ingest.AntigravityProofUsage, s.DB, beginCoordinationTx)
			}
			if err != nil {
				t.Fatal(err)
			}
			if p.Unverified() != tc.unverified || !tc.wantErr && tries != tc.tries {
				t.Fatalf("unverified=%v after %d tries", p.Unverified(), tries)
			}
			if _, err := p.Tx.ExecContext(ctx, "CREATE TABLE unrelated(value TEXT)"); err != nil {
				t.Fatal(err)
			}
			if err := p.Commit(); err != nil {
				t.Fatal(err)
			}
			// Retiring connections never loses the binding for later batches.
			mainOpened = openedMain
			next, err := round.Begin(ctx, ingest.AntigravityProofUsage, s.DB, beginCoordinationTx)
			if err != nil || next.Unverified() {
				t.Fatalf("next batch: %v", err)
			}
			if err := next.Rollback(); err != nil {
				t.Fatal(err)
			}
			// A pool emptied by retiring connections is still bound.
			if err := held.Close(); err != nil {
				t.Fatal(err)
			}
			if open := s.DB.Stats().OpenConnections; open != 0 {
				t.Fatalf("%d connections remain", open)
			}
			last, err := round.Begin(ctx, ingest.AntigravityProofUsage, s.DB, beginCoordinationTx)
			if err != nil {
				t.Fatalf("batch from an empty pool: %v", err)
			}
			if err := last.Rollback(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A driver that cannot say what it opened still binds, so domains run, but
// grants no peer read and no exclusive publication.
func TestAntigravityProofUnknownConnectionsGrantNothing(t *testing.T) {
	ctx, root := t.Context(), physicalTempDir(t)
	lock, err := AcquireScanLock(ctx, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	probe(t, 1<<20, func() (uint64, uint64, bool) { return 0, 0, false })
	s, sessions, round := boundRound(t, root)
	defer s.Close()
	defer sessions.Close()
	defer round.Close()
	if round.Store(ingest.AntigravityProofUsage).connection(ctx, func(*sql.Conn) error { return nil }) {
		t.Fatal("read through an unknown connection")
	}
	p, err := round.reserve(round.Store(ingest.AntigravityProofUsage), s.DB, coordinationSource(t).Path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.start(ctx, s.DB, beginCoordinationTx); !errors.Is(err, ErrAntigravityProofUnavailable) {
		t.Fatalf("exclusive publication on an unknown connection: %v", err)
	}
}
