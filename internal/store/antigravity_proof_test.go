package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"modernc.org/sqlite"
)

type coordinationFixture struct {
	scan           *Lock
	root           string
	core, sessions *Store
	access         AntigravityProofAccess
	round          *AntigravityProofRound
	src            ingest.Source
}

// physicalTempDir is t.TempDir without symlinked ancestors, such as macOS
// /var. A proof lease accepts only the physical state root that production
// callers pass.
func physicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func newCoordinationFixture(t *testing.T) *coordinationFixture {
	t.Helper()
	ctx := t.Context()
	f := &coordinationFixture{root: physicalTempDir(t)}
	lock, err := AcquireScanLock(ctx, f.root, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Release() })
	f.scan = lock
	f.core, err = Open(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.core.Close() })
	f.sessions, err = OpenSessions(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.sessions.Close() })
	f.src = coordinationSource(t)
	f.access = AntigravityProofAccess{Usage: f.core, Session: f.sessions, UsageFailures: ingest.NewFailureCache(nil), SessionFailures: ingest.NewFailureCache(nil), AllWriters: true}
	f.round = NewAntigravityProofRound(ctx, f.root, f.access)
	if f.round == nil {
		t.Fatal("valid round refused")
	}
	t.Cleanup(f.round.Close)
	return f
}

func coordinationSource(t *testing.T) ingest.Source {
	t.Helper()
	home := t.TempDir()
	root := antigravitytest.Roots(t, home)[0]
	antigravitytest.Row(t, antigravitytest.Summary(t, root, false), "coord", root, "synthetic")
	antigravitytest.Log(t, root, "coord", platform.AntigravityPrimaryLog, antigravitytest.Planner(1, 7, ""))
	sources, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range sources {
		if src.Native != nil && src.Native.Summary.ID == "coord" && !src.Native.SummaryOnly() {
			return src
		}
	}
	t.Fatal("missing discovered transcript")
	return ingest.Source{}
}

// Like the batch writers, keep the pinned connection until the transaction ends.
func beginCoordinationTx(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, nil, err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	return tx, func() { _ = conn.Close() }, nil
}

// Synthetic storage-level exercise. The checkpoint and proof come from the
// actual reader and codec. Domain scan reachability belongs to the integration tests.
func (f *coordinationFixture) seed(t *testing.T, domain ingest.AntigravityProofDomain) {
	t.Helper()
	local := f.round.Store(domain)
	writeCoordinationProof(t, local, f.src, local.db.Exec)
}

func writeCoordinationProof(t *testing.T, local *AntigravityProofStore, src ingest.Source, exec func(string, ...any) (sql.Result, error)) ingest.AntigravityProofRow {
	t.Helper()
	ctx := t.Context()
	capture, err := ingest.ReadAntigravity(ctx, src, ingest.AntigravityCheckpoint{}, func(ingest.AntigravityRecord) {})
	if err != nil {
		t.Fatal(err)
	}
	row, ok := local.Row(src, src.Identity, src.Size, capture.Cursor, capture.Prefix)
	if !ok {
		t.Fatal("cannot bind selected log")
	}
	record, err := (ingest.AntigravityProofChange{Action: ingest.AntigravityProofPublish, FullRead: true, Recognized: true}).Apply(row, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := record.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	if local.domain == ingest.AntigravityProofUsage {
		_, err = exec(`INSERT OR REPLACE INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,antigravity_proof)
    VALUES(?,?,?,?,?,?,?)`, row.SourceKey, row.Identity, row.Size, row.Cursor, row.Prefix, row.SessionID, raw)
	} else {
		_, err = exec(`INSERT OR REPLACE INTO session_sources(source_path,identity,size,cursor,prefix_hash,priority,modified_at,parser_version,scanned_at,antigravity_proof)
    VALUES(?,?,?,?,?,0,0,1,'',?)`, row.SourceKey, row.Identity, row.Size, row.Cursor, row.Prefix, raw)
		if err == nil {
			_, err = exec(`INSERT INTO session_metadata(source_path,client,session_id,parser_version,first_at,last_at) VALUES(?,?,?,1,'','')`, row.SourceKey, ingest.Antigravity, row.SessionID)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func TestAntigravityProofCoordinationCommitted(t *testing.T) {
	f := newCoordinationFixture(t)
	ctx := t.Context()
	f.seed(t, ingest.AntigravityProofSession)
	candidate := f.round.Prepare(ctx, ingest.AntigravityProofUsage, f.src)
	if candidate.Lender() == nil || f.sessions.DB.Stats().InUse != 0 {
		t.Fatal("missing committed proof or leaked read connection")
	}
	f.seed(t, ingest.AntigravityProofSession)
	_, err := candidate.Begin(ctx, f.core.DB, beginCoordinationTx)
	if !errors.Is(err, ErrAntigravityProofUnavailable) {
		t.Fatalf("new ID for identical prefix accepted: %v", err)
	}
}

func TestAntigravityProofCoordinationWALRotation(t *testing.T) {
	f := newCoordinationFixture(t)
	ctx := t.Context()
	f.seed(t, ingest.AntigravityProofSession)
	before := f.round.Prepare(ctx, ingest.AntigravityProofUsage, f.src)
	db, path := f.sessions.DB, f.sessions.path
	if before.Lender() == nil || coordinationFile(t, path+"-wal").Size() == 0 || coordinationFile(t, path+"-shm").Size() == 0 {
		t.Fatal("missing initial WAL-backed proof")
	}
	var busy, frames, copied int
	err := db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &copied)
	if err != nil || busy != 0 || frames != 0 || copied != 0 || coordinationFile(t, path+"-wal").Size() != 0 {
		t.Fatalf("checkpoint (%d, %d, %d): %v", busy, frames, copied, err)
	}
	// Drain this database's primed reader first, then the idle writer.
	// SQLite removes the sidecars on last close; keep the Store and round.
	reader, release, err := acquireReadOnlySQL(ctx, path, "identity")
	if err != nil {
		t.Fatal(err)
	}
	for _, pool := range []*sql.DB{reader, db} {
		pool.SetMaxIdleConns(0)
		pool.SetMaxIdleConns(1)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected SQLite to retire %s: %v", suffix, err)
		}
	}
	if err := db.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	if restored := f.round.Prepare(ctx, ingest.AntigravityProofUsage, f.src); restored.Lender() == nil || restored.observed != before.observed {
		t.Fatal("checkpointed proof did not survive WAL rotation")
	}
	f.seed(t, ingest.AntigravityProofSession)
	after := f.round.Prepare(ctx, ingest.AntigravityProofUsage, f.src)
	if after.Lender() == nil || after.observed.value == before.observed.value ||
		coordinationFile(t, path+"-wal").Size() == 0 || coordinationFile(t, path+"-shm").Size() == 0 {
		t.Fatal("missing fresh proof after WAL rotation")
	}
	p, err := after.Begin(ctx, f.core.DB, beginCoordinationTx)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Commit(); err != nil {
		t.Fatal(err)
	}
	f.idle(t)
}

func TestAntigravityProofCoordinationMoved(t *testing.T) {
	f := newCoordinationFixture(t)
	f.seed(t, ingest.AntigravityProofSession)
	path := filepath.Join(f.root, "sessions.sqlite3")
	if err := os.Rename(path, path+".previous"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Rename(path+".previous", path); err != nil {
			t.Error(err)
		}
	}()
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if f.round.Prepare(t.Context(), ingest.AntigravityProofUsage, f.src) != nil {
		t.Fatal("replaced store accepted")
	}
	f.round.Close()
	if NewAntigravityProofRound(t.Context(), f.root, f.access) != nil {
		t.Fatal("stale open handle rebound to new file")
	}
}

func coordinationLeaseFree(s *Store) bool {
	if !s.proof.commit.TryLock() {
		return false
	}
	s.proof.commit.Unlock()
	return true
}

func (f *coordinationFixture) idle(t *testing.T) {
	t.Helper()
	r := f.round
	r.mu.Lock()
	defer r.mu.Unlock()
	if !coordinationLeaseFree(f.core) || !coordinationLeaseFree(f.sessions) {
		t.Error("leaked commit guard")
	}
	if len(r.failures) != 0 {
		t.Errorf("leaked %d failure guards", len(r.failures))
	}
	if len(r.writers) != 0 || r.active[ingest.AntigravityProofSession] || r.active[ingest.AntigravityProofUsage] ||
		f.sessions.DB.Stats().InUse != 0 || f.core.DB.Stats().InUse != 0 {
		t.Fatalf("leaked claims %v active=%v, in use %d/%d", r.writers, r.active, f.core.DB.Stats().InUse, f.sessions.DB.Stats().InUse)
	}
}

func TestAntigravityProofCoordinationIsolation(t *testing.T) {
	f := newCoordinationFixture(t)
	ctx := t.Context()
	f.seed(t, ingest.AntigravityProofUsage)
	f.seed(t, ingest.AntigravityProofSession)
	if f.round.Prepare(ctx, ingest.AntigravityProofSession, f.src).Lender() == nil {
		t.Fatal("missing usage proof")
	}
	old := f.round.Prepare(ctx, ingest.AntigravityProofUsage, f.src)
	if old == nil {
		t.Fatal("missing session proof")
	}
	batch, err := f.round.Begin(ctx, ingest.AntigravityProofSession, f.sessions.DB, beginCoordinationTx)
	if err != nil {
		t.Fatal(err)
	}
	defer batch.Rollback()
	if err := batch.Mark(f.src.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := batch.Tx.Exec("SAVEPOINT source; DELETE FROM session_sources; RELEASE source"); err != nil {
		t.Fatal(err)
	}
	// Reserve a second pooled connection while the writer holds its first.
	if err := f.sessions.DB.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	during := f.round.Prepare(ctx, ingest.AntigravityProofUsage, f.src)
	if during == nil || during.observed != old.observed {
		t.Fatal("read an uncommitted deletion")
	}
	usage, err := f.round.Begin(ctx, ingest.AntigravityProofUsage, f.core.DB, beginCoordinationTx)
	if err != nil {
		t.Fatal(err)
	}
	defer usage.Rollback()
	for _, path := range []string{f.src.Path, f.src.Path, f.src.Path + "-other"} {
		if err := usage.Mark(path); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := usage.Tx.Exec("UPDATE usage_source_files SET modified_at=77"); err != nil {
		t.Fatal(err)
	}
	if len(f.round.writers) != 2 || f.round.writers[f.src.Path] != 2 {
		t.Fatal("parallel ordinary batch accounting")
	}
	if err := usage.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := during.Begin(ctx, f.core.DB, beginCoordinationTx); !errors.Is(err, ErrAntigravityProofBusy) {
		t.Fatalf("savepoint released writer: %v", err)
	}
	if err := batch.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := during.Begin(ctx, f.core.DB, beginCoordinationTx); !errors.Is(err, ErrAntigravityProofUnavailable) {
		t.Fatal("busy preparation reused")
	}
	if candidate := f.round.Prepare(ctx, ingest.AntigravityProofSession, f.src); candidate == nil || candidate.observed.modified != 77 {
		t.Fatal("session rollback undid usage commit")
	}
	if _, err := f.sessions.DB.Exec("DELETE FROM session_sources"); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Begin(ctx, f.core.DB, beginCoordinationTx); !errors.Is(err, ErrAntigravityProofUnavailable) {
		t.Fatalf("accepted deleted checkpoint: %v", err)
	}
	f.idle(t)
}

func TestAntigravityProofCoordinationFallback(t *testing.T) {
	f := newCoordinationFixture(t)
	f.seed(t, ingest.AntigravityProofSession)
	f.seed(t, ingest.AntigravityProofUsage)
	ctx := t.Context()
	if f.round.Prepare(ctx, ingest.AntigravityProofSession, f.src) == nil || f.round.Prepare(ctx, ingest.AntigravityProofUsage, f.src) == nil {
		t.Fatal("positive control failed")
	}
	batch, err := f.round.Begin(ctx, ingest.AntigravityProofUsage, f.core.DB, beginCoordinationTx)
	if err != nil {
		t.Fatal(err)
	}
	defer batch.Rollback()
	if err := batch.Mark(f.src.Path); err != nil {
		t.Fatal(err)
	}
	path := f.sessions.path
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := batch.Commit(); err != nil {
		t.Errorf("ordinary publication coupled to peer availability: %v", err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error("missing peer recreated")
	}
	if err := os.Rename(path+".old", path); err != nil {
		t.Fatal(err)
	}
	if err := f.sessions.Close(); err != nil {
		t.Fatal(err)
	}
	if f.round.Prepare(ctx, ingest.AntigravityProofSession, f.src) != nil {
		t.Error("closed local handle accepted")
	}
	if f.round.Prepare(ctx, ingest.AntigravityProofUsage, f.src) != nil {
		t.Error("closed peer accepted")
	}
	f.idle(t)
}

func TestAntigravityProofCoordinationLimits(t *testing.T) {
	f := newCoordinationFixture(t)
	ctx := t.Context()
	f.seed(t, ingest.AntigravityProofSession)
	peer := f.round.session
	selectRow := peer.selectRow
	reads := 0
	peer.selectRow = func(ctx context.Context, conn *sql.Conn, key ingest.AntigravityProofSource) *sql.Row {
		reads++
		return selectRow(ctx, conn, key)
	}
	prepare := func() *AntigravityProofCandidate { return f.round.Prepare(ctx, ingest.AntigravityProofUsage, f.src) }
	batch, err := f.round.Begin(ctx, ingest.AntigravityProofUsage, f.core.DB, beginCoordinationTx)
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Mark(f.src.Path); err != nil {
		t.Fatal(err)
	}
	if err := batch.Commit(); err != nil || reads != 0 {
		t.Fatalf("ordinary commit read peer %d times: %v", reads, err)
	}
	c := prepare()
	if c == nil || reads != 1 {
		t.Fatalf("prepare reads=%d", reads)
	}
	copy := *c
	p, err := c.Begin(ctx, f.core.DB, func(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
		if reads != 2 || f.sessions.DB.Stats().InUse != 0 {
			t.Error("overlapping reader or wrong query count")
		}
		return beginCoordinationTx(ctx, db)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := copy.Begin(ctx, f.core.DB, beginCoordinationTx); !errors.Is(err, ErrAntigravityProofUnavailable) || reads != 2 {
		t.Fatalf("preparation reused: %v reads=%d", err, reads)
	}
	f.idle(t)

	c = prepare()
	f.access.SessionFailures.Remember(f.src, &ingest.SourceReadError{Client: f.src.Client, Path: f.src.Path, Reason: "synthetic"}, f.root, false)
	if _, err := c.Begin(ctx, f.core.DB, beginCoordinationTx); !errors.Is(err, ErrAntigravityProofUnavailable) {
		t.Fatalf("failure not rechecked: %v", err)
	}
	blocked := prepare()
	if blocked.Target() == nil || blocked.Lender() != nil {
		t.Fatal("failed source can only be a recovery target")
	}
	f.access.SessionFailures.Clear(f.src.Path)
	if prepare().Lender() == nil {
		t.Fatal("fresh attempt did not recover")
	}
	before := reads
	f.sessions.DB.SetMaxOpenConns(1)
	held, err := f.sessions.DB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	waits := f.sessions.DB.Stats().WaitCount
	if prepare() != nil || f.sessions.DB.Stats().WaitCount != waits || reads != before {
		t.Error("waited for unavailable connection")
	}
	_ = held.Close()
	if _, err := f.sessions.DB.Exec("UPDATE session_metadata SET session_id='other'"); err != nil {
		t.Fatal(err)
	}
	if prepare() != nil {
		t.Error("wrong session accepted")
	}
	if _, err := f.sessions.DB.Exec("ALTER TABLE session_sources DROP COLUMN antigravity_proof"); err != nil {
		t.Fatal(err)
	}
	if prepare() != nil {
		t.Error("missing proof column accepted")
	}
	f.idle(t)
}

func TestAntigravityProofCoordinationAuthority(t *testing.T) {
	f := newCoordinationFixture(t)
	f.seed(t, ingest.AntigravityProofUsage)
	ctx := t.Context()
	other := t.TempDir()
	alias := filepath.Join(other, "alias")
	if err := os.Symlink(f.root, alias); err != nil {
		t.Fatal(err)
	}
	if f.core.BindAntigravityProof(ctx, alias, ingest.AntigravityProofUsage) != nil {
		t.Error("root symlink admitted")
	}
	if NewAntigravityProofRound(ctx, f.root, f.access) != nil {
		t.Error("second coordinator admitted")
	}
	bad := f.src
	bad.Path += ".wrong"
	if f.round.Prepare(ctx, ingest.AntigravityProofSession, bad) != nil {
		t.Error("bad source key admitted")
	}
	bad = f.src
	native := *bad.Native
	native.Summary.ID = "unrelated"
	bad.Native = &native
	if f.round.Prepare(ctx, ingest.AntigravityProofSession, bad) != nil {
		t.Error("bad summary ID admitted")
	}
	if _, ok := f.round.usage.Row(f.src, "agy:1:1:"+f.src.Identity[len(f.src.Identity)-64:], 1, 1, ""); ok {
		t.Error("wrong physical identity admitted")
	}
	hardlink := filepath.Join(other, "linked")
	if err := os.Link(f.core.path, hardlink); err != nil {
		t.Fatal(err)
	}
	if f.round.Prepare(ctx, ingest.AntigravityProofSession, f.src) != nil {
		t.Error("linked database admitted")
	}
	if err := os.Remove(hardlink); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(f.root, f.root+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(f.root, 0700); err != nil {
		t.Fatal(err)
	}
	if f.round.Prepare(ctx, ingest.AntigravityProofSession, f.src) != nil {
		t.Error("substituted root admitted")
	}
	if err := os.Remove(f.root); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(f.root+".old", f.root); err != nil {
		t.Fatal(err)
	}
	c := f.round.Prepare(ctx, ingest.AntigravityProofSession, f.src)
	if c == nil {
		t.Fatal("valid binding refused")
	}
	if _, err := c.Begin(ctx, f.core.DB, beginCoordinationTx); !errors.Is(err, ErrAntigravityProofUnavailable) {
		t.Error("swapped local DB admitted")
	}
	if err := f.scan.Release(); err != nil {
		t.Fatal(err)
	}
	if f.round.Prepare(ctx, ingest.AntigravityProofSession, f.src) != nil {
		t.Error("lost lock admitted")
	}
	f.round.Close()
	reject := func(a AntigravityProofAccess) {
		t.Helper()
		if r := NewAntigravityProofRound(ctx, f.root, a); r != nil {
			r.Close()
			t.Error("invalid access granted")
		}
	}
	reject(f.access)
	state, err := AcquireLock(ctx, f.root, 0)
	if err != nil {
		t.Fatal(err)
	}
	scan, err := AcquireScanLock(ctx, f.root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer scan.Release()
	reject(f.access)
	if err := state.Release(); err != nil {
		t.Fatal(err)
	}
	a := f.access
	a.AllWriters = false
	reject(a)
	a = f.access
	a.Session = &Store{DB: f.sessions.DB}
	reject(a)
	a.Session = &Store{path: f.sessions.path, DB: f.core.DB}
	reject(a)
	cross, err := OpenSessions(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	defer cross.Close()
	a.Session = cross
	reject(a)
	a = f.access
	a.Session, err = OpenSessionsReadOnly(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	r := NewAntigravityProofRound(ctx, f.root, a)
	if r == nil {
		t.Fatal("active read lease refused")
	}
	r.Close()
	if err := a.Session.Close(); err != nil {
		t.Fatal(err)
	}
	reject(a)
}

func TestAntigravityProofCoordinationBusy(t *testing.T) {
	// Use rollback journaling to force a deterministic SQLITE_BUSY for a reader.
	ctx := t.Context()
	root := physicalTempDir(t)
	path := filepath.Join(root, "sessions.sqlite3")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := openWritableSQL(sqliteFileURI(path, "mode=rw&_pragma=busy_timeout(5000)"), "session")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("CREATE TABLE held(k PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	s := &Store{DB: db, path: path, proof: newProofLease(ctx, db, path, db)}
	b := s.BindAntigravityProof(ctx, root, ingest.AntigravityProofSession)
	if b == nil {
		t.Fatal("cannot bind private database")
	}
	writer, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.Exec("BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	defer writer.Exec("ROLLBACK")
	attempt, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var busy error
	if b.connection(attempt, func(conn *sql.Conn) error {
		var n int
		busy = conn.QueryRowContext(attempt, "SELECT k FROM held WHERE k=1").Scan(&n)
		return busy
	}) {
		t.Fatal("exclusive lock ignored")
	}
	var coded interface{ Code() int }
	if attempt.Err() != nil || !errors.As(busy, &coded) || coded.Code() != 5 {
		t.Fatalf("wanted immediate SQLITE_BUSY, got %v (%v)", busy, attempt.Err())
	}
	var ms int
	if err := db.QueryRow("PRAGMA busy_timeout").Scan(&ms); err != nil || ms != 5000 {
		t.Fatalf("shared timeout=%d: %v", ms, err)
	}
}

func TestAntigravityProofCoordinationOrdinaryRevocation(t *testing.T) {
	for _, test := range []struct {
		name         string
		peer, closed bool
	}{
		{"local-closed", false, true},
		{"local-closing", false, false},
		{"peer-closed", true, true},
		{"peer-closing", true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newCoordinationFixture(t)
			f.seed(t, ingest.AntigravityProofUsage)
			ctx := t.Context()
			p, err := f.round.Begin(ctx, ingest.AntigravityProofUsage, f.core.DB, beginCoordinationTx)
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
			target := f.core
			if test.peer {
				target = f.sessions
			}
			if test.closed {
				if err := target.Close(); err != nil {
					t.Fatal(err)
				}
				err = p.Commit()
			} else {
				// Hold the revoker's lock until Commit has returned.
				target.proof.commit.Lock()
				done := make(chan error, 1)
				go func() { done <- p.Commit() }()
				select {
				case err = <-done:
					target.proof.commit.Unlock()
				case <-time.After(5 * time.Second):
					target.proof.commit.Unlock()
					t.Fatalf("commit waited for revocation: %v", <-done)
				}
			}
			f.idle(t)
			wantErr, wantRows := ErrAntigravityProofUnavailable, 1
			if test.peer {
				wantErr, wantRows = nil, 0
			}
			reader, openErr := OpenReadOnly(ctx, f.root)
			if openErr != nil {
				t.Fatal(openErr)
			}
			defer reader.Close()
			var rows int
			if readErr := reader.DB.QueryRow("SELECT count(*) FROM usage_source_files").Scan(&rows); readErr != nil {
				t.Fatal(readErr)
			}
			if !errors.Is(err, wantErr) || rows != wantRows {
				t.Fatalf("commit=%v, rows=%d; want %v, %d", err, rows, wantErr, wantRows)
			}
		})
	}
}

func TestAntigravityProofCoordinationOrdinaryCommit(t *testing.T) {
	t.Run("commit", func(t *testing.T) { testOrdinaryCommit(t, newCoordinationFixture(t), false) })
	t.Run("veto", func(t *testing.T) { testOrdinaryCommit(t, newCoordinationFixture(t), true) })
}

func testOrdinaryCommit(t *testing.T, f *coordinationFixture, veto bool) {
	t.Helper()
	f.seed(t, ingest.AntigravityProofSession)
	ctx := t.Context()
	local := f.sessions
	conn, err := local.DB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	entered, resume := make(chan struct{}), make(chan struct{})
	if err := conn.Raw(func(raw any) error {
		raw.(sqlite.HookRegisterer).RegisterCommitHook(func() int32 {
			close(entered)
			<-resume
			if veto {
				return 1
			}
			return 0
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p, err := f.round.Begin(ctx, ingest.AntigravityProofSession, local.DB, func(ctx context.Context, _ *sql.DB) (*sql.Tx, func(), error) {
		tx, err := conn.BeginTx(ctx, nil)
		return tx, func() {
			_ = conn.Raw(func(raw any) error {
				raw.(sqlite.HookRegisterer).RegisterCommitHook(nil)
				return nil
			})
			_ = conn.Close()
		}, err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Rollback()
	if err := p.Mark(f.src.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Tx.Exec("UPDATE session_sources SET modified_at=99"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- p.Commit() }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("commit missed SQLite barrier: %v", err)
	case <-time.After(5 * time.Second):
		close(resume)
		t.Fatalf("missing SQLite barrier: %v", <-done)
	}
	if f.round.writers[f.src.Path] != 1 || !f.round.active[ingest.AntigravityProofSession] {
		t.Error("ordinary writer released before SQLite finished")
	}
	if !coordinationLeaseFree(f.core) {
		t.Error("ordinary commit locked the peer lease")
	}
	// If revocation can enter, force Close to finish before SQLite resumes.
	// Otherwise Close must wait for the actual commit, not just its precheck.
	closed := make(chan error, 1)
	if coordinationLeaseFree(local) {
		closed <- local.Close()
	} else {
		go func() { closed <- local.Close() }()
	}
	revoked := local.proof.closed.Load()
	close(resume)
	if err := <-done; (err == nil) == veto {
		t.Errorf("commit=%v, veto=%v", err, veto)
	}
	if err := <-closed; err != nil {
		t.Error(err)
	}
	f.idle(t)
	reader, err := OpenSessionsReadOnly(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var modified int
	if err := reader.DB.QueryRow("SELECT modified_at FROM session_sources").Scan(&modified); err != nil {
		t.Fatal(err)
	}
	want := 99
	if veto {
		want = 0
	}
	if revoked || !local.proof.closed.Load() || modified != want {
		t.Fatalf("lease revoked inside SQLite commit=%v, final closed=%v, persisted modified_at=%d", revoked, local.proof.closed.Load(), modified)
	}
}

func TestAntigravityProofCoordinationTransactionEnd(t *testing.T) {
	f := newCoordinationFixture(t)
	f.seed(t, ingest.AntigravityProofSession)
	f.seed(t, ingest.AntigravityProofUsage)
	for _, mode := range []string{"veto", "cancel", "commit"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			entered, resume := make(chan struct{}), make(chan struct{})
			releasing := make(chan struct{})
			pause := func() { close(entered); <-resume }
			// Pause inside SQLite, after database/sql considers the Tx done.
			begin := func(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
				conn, err := db.Conn(ctx)
				if err != nil {
					return nil, nil, err
				}
				release := func() {
					close(releasing)
					_ = conn.Raw(func(raw any) error {
						hooks := raw.(sqlite.HookRegisterer)
						hooks.RegisterCommitHook(nil)
						hooks.RegisterRollbackHook(nil)
						return nil
					})
					_ = conn.Close()
				}
				err = conn.Raw(func(raw any) error {
					hooks := raw.(sqlite.HookRegisterer)
					if mode == "cancel" {
						hooks.RegisterRollbackHook(pause)
					} else {
						hooks.RegisterCommitHook(func() int32 {
							pause()
							if mode == "veto" {
								return 1
							}
							return 0
						})
					}
					return nil
				})
				if err != nil {
					release()
					return nil, nil, err
				}
				tx, err := conn.BeginTx(ctx, nil)
				if err != nil {
					release()
					return nil, nil, err
				}
				return tx, release, nil
			}
			c := f.round.Prepare(ctx, ingest.AntigravityProofUsage, f.src)
			other := f.round.Prepare(ctx, ingest.AntigravityProofSession, f.src)
			if c == nil || other == nil {
				t.Fatal("missing candidate")
			}
			p, err := c.Begin(ctx, f.core.DB, begin)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.Tx.Exec("UPDATE usage_source_files SET modified_at=99"); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			if mode == "cancel" {
				cancel()
				// Let database/sql own the rollback before calling Commit.
				select {
				case <-entered:
				case <-time.After(5 * time.Second):
					close(resume)
					t.Fatal("automatic rollback did not start")
				}
			}
			go func() { done <- p.Commit() }()
			select {
			case <-entered:
			case err := <-done:
				close(resume)
				t.Fatalf("publication ended before SQLite: %v", err)
			case <-time.After(5 * time.Second):
				close(resume)
				t.Fatal("missing SQLite barrier")
			}
			if mode == "cancel" {
				select {
				case <-releasing:
				case <-time.After(5 * time.Second):
					close(resume)
					t.Fatal("missing pinned connection cleanup")
				}
			} else if coordinationLeaseFree(f.core) || coordinationLeaseFree(f.sessions) {
				t.Error("exclusive commit left a lease unprotected")
			}
			// The two domains contend in opposite directions. No writer waits.
			if loser, err := other.Begin(t.Context(), f.sessions.DB, beginCoordinationTx); !errors.Is(err, ErrAntigravityProofBusy) {
				if loser != nil {
					_ = loser.Rollback()
				}
				t.Errorf("exclusive contender got %v", err)
			}
			ordinary, err := f.round.Begin(t.Context(), ingest.AntigravityProofSession, f.sessions.DB, beginCoordinationTx)
			if err != nil {
				t.Error(err)
			} else {
				if !errors.Is(ordinary.Mark(f.src.Path), ErrAntigravityProofBusy) {
					t.Error("ordinary writer entered exclusive path")
				}
				if err := ordinary.Mark(f.src.Path + "-other"); err != nil {
					t.Error(err)
				}
				if err := ordinary.Rollback(); err != nil {
					t.Error(err)
				}
			}
			close(resume)
			err = <-done
			success := mode == "commit"
			if (err == nil) != success {
				t.Fatalf("commit=%v, want success=%v", err, success)
			}
			f.idle(t)
			if after := f.round.Prepare(t.Context(), ingest.AntigravityProofSession, f.src); after == nil || (after.observed.modified == 99) != success {
				t.Fatal("wrong committed usage row")
			}
			if after := f.round.Prepare(t.Context(), ingest.AntigravityProofUsage, f.src); after == nil || after.observed != c.observed {
				t.Fatal("altered opposite domain")
			}
		})
	}
}

// The old check-then-Conn path consults Deadline between Stats and checkout.
// Take the only idle slot at precisely that point, without timing a goroutine.
type coordinationAdmissionContext struct {
	context.Context
	once  sync.Once
	take  func()
	atErr bool
}

func (c *coordinationAdmissionContext) Deadline() (time.Time, bool) {
	c.once.Do(c.take)
	return c.Context.Deadline()
}

func (c *coordinationAdmissionContext) Err() error {
	if c.atErr {
		c.once.Do(c.take)
	}
	return c.Context.Err()
}

func TestAntigravityProofCoordinationAdmission(t *testing.T) {
	f := newCoordinationFixture(t)
	f.seed(t, ingest.AntigravityProofSession)
	peer := f.round.session
	db := f.sessions.DB
	db.SetMaxIdleConns(1)
	for _, test := range []struct {
		name  string
		limit int
		move  bool
	}{
		{"unbounded", 0, false}, {"one", 1, false}, {"moved", 0, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			db.SetMaxOpenConns(test.limit)
			before := db.Stats()
			if before.Idle != 1 {
				t.Fatalf("need one idle connection, got %d", before.Idle)
			}
			ctx := &coordinationAdmissionContext{Context: t.Context()}
			path := f.sessions.path
			taken := false
			ctx.take = func() {
				taken = true
				conn, err := db.Conn(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = conn.Close() })
				if test.move {
					if err := os.Rename(path, path+".old"); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() {
						if err := os.Rename(path+".old", path); err != nil {
							t.Error(err)
						}
					})
				}
			}
			ping := func(conn *sql.Conn) error { return conn.PingContext(ctx) }
			ok := peer.connection(ctx, ping)
			if !taken {
				// Private admission needs no deadline. Interpose on its
				// cancellation check immediately before the read-only open.
				ctx.atErr = true
				ok = peer.connection(ctx, ping)
			}
			if !taken || ok == test.move {
				t.Errorf("admission barrier=%v, read=%v, moved=%v", taken, ok, test.move)
			}
			after := db.Stats()
			if after.OpenConnections != before.OpenConnections || after.WaitCount != before.WaitCount {
				t.Errorf("shared pool open %d -> %d, waits %d -> %d", before.OpenConnections, after.OpenConnections, before.WaitCount, after.WaitCount)
			}
			if test.move {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("database recreated: %v", err)
				}
			}
		})
	}
}

// Both consumers of a scan run at once, so the peer's pooled connection is
// often in use when the other one needs its proof. That refuses the read only
// when the pool has no room left.
func TestAntigravityProofCoordinationBusyPeerPool(t *testing.T) {
	f := newCoordinationFixture(t)
	f.seed(t, ingest.AntigravityProofSession)
	db := f.sessions.DB
	db.SetMaxIdleConns(1)
	for _, test := range []struct {
		name  string
		limit int
		lends bool
	}{
		{"unlimited", 0, true}, {"room left", 2, true}, {"exhausted", 1, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			db.SetMaxOpenConns(test.limit)
			held, err := db.Conn(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer held.Close()
			before := db.Stats()
			if before.Idle != 0 || before.InUse != 1 {
				t.Fatalf("need one busy and no idle connection, got %+v", before)
			}
			lender := f.round.Prepare(t.Context(), ingest.AntigravityProofUsage, f.src).Lender()
			if (lender != nil) != test.lends {
				t.Errorf("lender present=%t, want %t", lender != nil, test.lends)
			}
			after := db.Stats()
			if after.OpenConnections != before.OpenConnections || after.WaitCount != before.WaitCount {
				t.Errorf("shared pool open %d -> %d, waits %d -> %d", before.OpenConnections, after.OpenConnections, before.WaitCount, after.WaitCount)
			}
		})
	}
}

func TestAntigravityProofCoordinationPrivateReader(t *testing.T) {
	f := newCoordinationFixture(t)
	f.seed(t, ingest.AntigravityProofSession)
	ctx := t.Context()
	peer := f.round.session
	db := f.sessions.DB
	db.SetMaxOpenConns(1)
	if !peer.connection(ctx, func(conn *sql.Conn) error {
		contender := make(chan bool, 1)
		go func() {
			contender <- peer.connection(ctx, func(*sql.Conn) error { return nil })
		}()
		select {
		case admitted := <-contender:
			if admitted {
				t.Error("concurrent lookup bypassed private reader")
			}
		case <-time.After(5 * time.Second):
			t.Error("concurrent lookup queued")
		}
		if db.Stats().InUse != 0 {
			t.Error("proof read borrowed the shared connection")
		} else {
			var ms int
			if err := db.QueryRow("PRAGMA busy_timeout").Scan(&ms); err != nil || ms != 5000 {
				t.Errorf("shared timeout during proof read %d: %v", ms, err)
			}
		}
		var timeout int
		if err := conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 0 {
			t.Errorf("proof timeout %d: %v", timeout, err)
		}
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		_, err = tx.Exec("DELETE FROM session_sources")
		var coded interface{ Code() int }
		if !errors.As(err, &coded) || coded.Code() != 8 {
			t.Errorf("proof connection is writable: %v", err)
		}
		return tx.Rollback()
	}) {
		t.Error("private connection unavailable")
	}
	if f.round.Prepare(ctx, ingest.AntigravityProofUsage, f.src).Lender() == nil {
		t.Fatal("healthy peer did not supply candidate")
	}
}

func TestAntigravityProofCoordinationClosedLease(t *testing.T) {
	f := newCoordinationFixture(t)
	f.seed(t, ingest.AntigravityProofSession)
	f.round.Close()
	ctx := t.Context()
	second, err := OpenSessionsReadOnly(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	for _, phase := range []string{"before-bind", "before-prepare", "during-recheck", "before-commit"} {
		t.Run(phase, func(t *testing.T) {
			a := f.access
			first, err := OpenSessionsReadOnly(ctx, f.root)
			if err != nil {
				t.Fatal(err)
			}
			defer first.Close()
			if first.DB != second.DB {
				t.Fatal("expected two leases of one pool")
			}
			a.Session = first
			closeFirst := func() {
				if err := first.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if phase == "before-bind" {
				closeFirst()
			}
			r := NewAntigravityProofRound(ctx, f.root, a)
			defer r.Close()
			if phase == "before-bind" {
				if r != nil {
					t.Error("closed lease admitted using another tenant")
				}
				return
			}
			if r == nil {
				t.Fatal("live lease refused")
			}
			if phase == "before-prepare" {
				closeFirst()
			}
			c := r.Prepare(ctx, ingest.AntigravityProofUsage, f.src)
			if phase == "before-prepare" {
				if c != nil {
					t.Error("observed closed lease")
				}
				return
			}
			if c.Lender() == nil {
				t.Fatal("positive control failed")
			}
			if phase == "during-recheck" {
				selectRow := r.session.selectRow
				entered, resume := make(chan struct{}), make(chan struct{})
				r.session.selectRow = func(ctx context.Context, conn *sql.Conn, key ingest.AntigravityProofSource) *sql.Row {
					row := selectRow(ctx, conn, key)
					close(entered)
					<-resume
					return row
				}
				closed := make(chan error, 1)
				go func() {
					defer close(resume)
					select {
					case <-entered:
						closed <- first.Close()
					case <-time.After(5 * time.Second):
						closed <- errors.New("second observation was skipped")
					}
				}()
				p, err := c.Begin(ctx, f.core.DB, beginCoordinationTx)
				if p != nil {
					_ = p.Rollback()
				}
				if closeErr := <-closed; closeErr != nil {
					t.Fatal(closeErr)
				}
				if !errors.Is(err, ErrAntigravityProofUnavailable) {
					t.Errorf("recheck after lease closure: %v", err)
				}
			} else {
				p, err := c.Begin(ctx, f.core.DB, beginCoordinationTx)
				if err != nil {
					t.Fatal(err)
				}
				closeFirst()
				if err := p.Commit(); !errors.Is(err, ErrAntigravityProofUnavailable) {
					t.Errorf("closed lease allowed commit: %v", err)
				}
			}
			if c.Target() != nil || c.Lender() != nil {
				t.Error("revoked proof still exposed")
			}
		})
	}
	a := f.access
	a.Session = second
	live := NewAntigravityProofRound(ctx, f.root, a)
	defer live.Close()
	if live.Prepare(ctx, ingest.AntigravityProofUsage, f.src).Lender() == nil {
		t.Error("unrelated lease was invalidated")
	}
}
