package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/platform"
)

var (
	// ErrAntigravityProofBusy means finish the batch, Await the source, then
	// prepare again.
	ErrAntigravityProofBusy = errors.New("Antigravity publication in progress")
	// ErrAntigravityProofUnavailable invalidates a borrow. An independently
	// readable source may still publish locally without issuing a replacement.
	ErrAntigravityProofUnavailable = errors.New("Antigravity proof unavailable")
)

// ProofBindError exposes a fixed check name and retains the cause for the
// private diagnostic classifier. Never include driver text or paths in Error.
type ProofBindError struct {
	check string
	cause error
}

// Public error classification must see only the original sentinel. In
// particular a cancelled identity check is not a cancelled scan.
func (e *ProofBindError) Error() string          { return ErrAntigravityProofUnavailable.Error() }
func (e *ProofBindError) Unwrap() error          { return ErrAntigravityProofUnavailable }
func (e *ProofBindError) Check() string          { return e.check }
func (e *ProofBindError) DiagnosticCause() error { return e.cause }

// Each Store, including each lease of a pooled reader, owns its own revocation
// state. Stamp the opened target at admission, never infer it later from a DB.
type proofLease struct {
	sqliteMain
	db     *sql.DB
	closed atomic.Bool
	commit sync.RWMutex
}

type sqliteRowQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Require the physical connection's opening identity as well as SQLite's
// reported filename and the current directory entry. A bare driver without
// proofConn cannot consume the sqliteMain option.
func (l *proofLease) matchesMain(ctx context.Context, q sqliteRowQueryer, path string) bool {
	return l.verifyMain(ctx, q, path) == nil
}

func (l *proofLease) verifyMain(ctx context.Context, q sqliteRowQueryer, path string) error {
	var seq int
	var schema, actual string
	if err := q.QueryRowContext(ctx, "PRAGMA database_list", l.sqliteMain).Scan(&seq, &schema, &actual); err != nil {
		if errors.Is(err, errProofUnverifiable) {
			return errProofUnverifiable
		}
		if errors.Is(err, ErrAntigravityProofUnavailable) {
			return &ProofBindError{"connection_identity", err}
		}
		return &ProofBindError{"database_list", err}
	}
	if seq != 0 || schema != "main" || actual != path || !l.same(observeSQLiteMain(actual)) || l.closed.Load() {
		return &ProofBindError{"main_identity", nil}
	}
	return nil
}

// proofAttempts bounds identity checks. A displaced connection is retired
// before retrying. A busy database may keep its connection.
const proofAttempts = 3

// Only the authorized opener records a lease. Read-only opens check main
// on the same connection used for schema validation, with no extra checkout.
// A connection nothing can be said about does not deny the lease: every use
// of it checks its own connection again, so it grants nothing there either.
func newProofLease(ctx context.Context, db *sql.DB, path string, q sqliteRowQueryer) *proofLease {
	l, _ := acquireProofLease(ctx, db, path, q)
	return l
}

func acquireProofLease(ctx context.Context, db *sql.DB, path string, q sqliteRowQueryer) (*proofLease, error) {
	l := &proofLease{db: db, sqliteMain: observeSQLiteMain(path)}
	if l.path == "" {
		return nil, &ProofBindError{"observe_main", nil}
	}
	for attempt := 1; ; attempt++ {
		err := l.verifyMain(ctx, q, path)
		if err == nil || errors.Is(err, errProofUnverifiable) {
			return l, nil
		}
		if attempt >= proofAttempts || ctx.Err() != nil {
			return nil, err
		}
	}
}

func (l *proofLease) revoke() {
	l.commit.Lock()
	l.closed.Store(true)
	l.commit.Unlock()
}

// AntigravityProofStore binds just one already admitted Store. Local P
// publication (including usage-only watch) needs no permission to touch a peer.
type AntigravityProofStore struct {
	domain    ingest.AntigravityProofDomain
	store     *Store
	db        *sql.DB
	root      string
	dir, file os.FileInfo
	reading   sync.Mutex
	selectRow func(context.Context, *sql.Conn, ingest.AntigravityProofSource) *sql.Row
}

func (s *Store) BindAntigravityProof(ctx context.Context, root string, domain ingest.AntigravityProofDomain) *AntigravityProofStore {
	b, _ := s.bindAntigravityProof(ctx, root, domain)
	return b
}

func (s *Store) bindAntigravityProof(ctx context.Context, root string, domain ingest.AntigravityProofDomain) (*AntigravityProofStore, error) {
	if ctx.Err() != nil {
		return nil, &ProofBindError{"context", ctx.Err()}
	}
	if s != nil && s.proofErr != nil {
		return nil, s.proofErr
	}
	if s == nil || s.DB == nil || s.proof == nil || s.proof.db != s.DB || s.proof.closed.Load() {
		return nil, &ProofBindError{"lease", nil}
	}
	if s.missingProofColumn {
		return nil, &ProofBindError{"schema", nil}
	}
	b := &AntigravityProofStore{domain: domain, store: s, db: s.DB, root: root}
	var name string
	switch domain {
	case ingest.AntigravityProofUsage:
		name = "agentdeck.sqlite3"
		b.selectRow = func(ctx context.Context, conn *sql.Conn, key ingest.AntigravityProofSource) *sql.Row {
			return conn.QueryRowContext(ctx, usageProofLookup+proofBounds, key.Path, key.SessionID)
		}
	case ingest.AntigravityProofSession:
		name = "sessions.sqlite3"
		b.selectRow = func(ctx context.Context, conn *sql.Conn, key ingest.AntigravityProofSource) *sql.Row {
			return conn.QueryRowContext(ctx, sessionProofLookup+proofBounds, key.Path, key.SessionID, ingest.Antigravity)
		}
	default:
		return nil, &ProofBindError{"domain", nil}
	}
	if !filepath.IsAbs(root) || s.path != filepath.Join(root, name) {
		return nil, &ProofBindError{"store_path", nil}
	}
	physical, err := platform.GuardStateRoot(root)
	if err != nil || physical != root {
		return nil, &ProofBindError{"ownership", err}
	}
	b.dir, b.file = s.proof.dir, s.proof.file
	if err := b.checkCurrent(); err != nil {
		return nil, err
	}
	return b, nil
}

func (b *AntigravityProofStore) current() bool { return b.checkCurrent() == nil }

func (b *AntigravityProofStore) checkCurrent() error {
	if b == nil || b.store == nil || b.store.proof.closed.Load() || b.store.DB != b.db {
		return &ProofBindError{"lease", nil}
	}
	// Retiring connections can empty a live pool; only a closed one cannot
	// open another.
	if b.db.Stats().OpenConnections == 0 {
		if err := b.db.Ping(); err != nil {
			return &ProofBindError{"pool_ping", err}
		}
	}
	root, err := filepath.EvalSymlinks(b.root)
	if err != nil || root != b.root {
		return &ProofBindError{"root_path", err}
	}
	dir, err := os.Lstat(root)
	if err != nil || !os.SameFile(b.dir, dir) || dir.Mode().Perm() != platform.DirectoryMode {
		return &ProofBindError{"root_identity", err}
	}
	file, err := os.Lstat(b.store.path)
	if err != nil || !os.SameFile(b.file, file) || file.Mode().Perm() != platform.FileMode {
		return &ProofBindError{"file_identity", err}
	}
	if !b.validLinks(file, countSchemaProbeLinks) {
		return &ProofBindError{"file_link_count", nil}
	}
	if b.store.readOnly {
		// Check the pool's original file, independently of this Store's lifetime.
		if !processReadPools.mu.TryLock() {
			return &ProofBindError{"read_pool_busy", nil}
		}
		defer processReadPools.mu.Unlock()
		entry := processReadPools.entries[readPoolKey{b.store.path, "read-only"}]
		if entry == nil || entry.db != b.db || !os.SameFile(entry.file, file) {
			return &ProofBindError{"read_pool_identity", nil}
		}
	}
	return nil
}

// Probes can appear and disappear between the two stats, including an
// instant with nlink == 0 on APFS. Reobserve without waiting in a transaction.
// A changed identity, unlike a changing link count, is never retried.
const proofLinkAttempts = 5

func (b *AntigravityProofStore) validLinks(file os.FileInfo, count func(string, os.FileInfo) (uint64, error)) bool {
	for attempt := 0; attempt < proofLinkAttempts; attempt++ {
		links := lockLinkCount(file)
		if links == 1 {
			return true
		}
		if b.domain != ingest.AntigravityProofUsage {
			return false
		}
		var probes uint64
		if links > 1 {
			var err error
			probes, err = count(b.root, file)
			if err != nil {
				return false
			}
		}
		dir, err := os.Lstat(b.root)
		if err != nil || !os.SameFile(dir, b.dir) || dir.Mode().Perm() != platform.DirectoryMode {
			return false
		}
		after, err := os.Lstat(b.store.path)
		if err != nil || !os.SameFile(after, b.file) || after.Mode().Perm() != platform.FileMode {
			return false
		}
		if links == lockLinkCount(after) && links == 1+probes {
			return true
		}
		file = after
	}
	return false
}

// A locked WAL probe reads the core through a private hard link. Never
// open a DB descriptor here: closing one could drop SQLite's POSIX locks.
func countSchemaProbeLinks(root string, main os.FileInfo) (uint64, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0, err
	}
	var count uint64
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), schemaProbeDirPrefix) {
			continue
		}
		path := filepath.Join(root, entry.Name())
		dir, err := os.Lstat(path)
		if err != nil || dir.Mode() != os.ModeDir|platform.DirectoryMode || !ownedByCurrentUser(dir) {
			continue
		}
		// Check the literal spelling even on a case-insensitive volume.
		children, err := os.ReadDir(path)
		if err != nil {
			continue
		}
		for _, child := range children {
			if child.Name() != "agentdeck.sqlite3" {
				continue
			}
			linked, err := os.Lstat(filepath.Join(path, child.Name()))
			if err != nil || !linked.Mode().IsRegular() || !os.SameFile(main, linked) {
				continue
			}
			if now, err := os.Lstat(path); err == nil && os.SameFile(dir, now) && now.Mode() == dir.Mode() && ownedByCurrentUser(now) {
				count++
			}
		}
	}
	return count, nil
}

func openProofReader(path string) (*sql.DB, error) {
	return openStoreSQL(sqliteFileURI(path, "mode=ro&cache=private&_pragma=busy_timeout(0)"), "")
}

// connection never checks out from b.db. database/sql cannot atomically take
// an idle slot: it may queue, or open a new connection with the writer's DSN.
// Use a single private, read-only connection to this lease's exact target.
// No other caller can occupy its pool, and a missing file cannot be created.
func (b *AntigravityProofStore) connection(ctx context.Context, read func(*sql.Conn) error) bool {
	if !b.reading.TryLock() {
		return false
	}
	defer b.reading.Unlock()
	// An exhausted owner opts out. This observation grants no connection.
	// A busy pool that may still grow is not exhausted: the read below opens
	// its own connection and takes nothing from the pool.
	pool := b.db.Stats()
	exhausted := pool.MaxOpenConnections > 0 && pool.InUse >= pool.MaxOpenConnections
	if !b.current() || exhausted || ctx.Err() != nil {
		return false
	}
	db, err := openProofReader(b.store.path)
	if err != nil {
		return false
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return false
	}
	defer conn.Close()
	if !b.current() || !b.store.proof.matchesMain(ctx, conn, b.store.path) || read(conn) != nil {
		return false
	}
	return ctx.Err() == nil && b.current()
}

// Row binds a local old or new checkpoint to the selected physical log. The
// caller must also compare the stored session ID or metadata with SessionID.
func (b *AntigravityProofStore) Row(src ingest.Source, identity string, size, cursor int64, prefix string) (ingest.AntigravityProofRow, bool) {
	key, ok := src.AntigravityProofSource()
	if !ok || !key.Matches(identity) || !b.current() {
		return ingest.AntigravityProofRow{}, false
	}
	return b.row(key, identity, size, cursor, prefix), true
}

func (b *AntigravityProofStore) row(key ingest.AntigravityProofSource, identity string, size, cursor int64, prefix string) ingest.AntigravityProofRow {
	return ingest.AntigravityProofRow{
		Domain: b.domain, RootIdentity: ingest.FileIdentity(b.dir), StoreIdentity: ingest.FileIdentity(b.file),
		SourceKey: key.Path, SessionID: key.SessionID, Identity: identity, Size: size, Cursor: cursor, Prefix: prefix,
	}
}

// AntigravityProofAccess must describe the entire scan, including all batches,
// retries, deletions, revocations and changes to the two live failure caches.
// AllWriters includes routing failures through RememberFailure, even when
// publication was refused before a writer started. Retain both Store leases.
type AntigravityProofAccess struct {
	Usage, Session                 *Store
	UsageFailures, SessionFailures *ingest.FailureCache
	AllWriters                     bool
}

// antigravityProofWait bounds how long one round waits, in all, for the other
// domain to release a source. A small source is held for tens of milliseconds
// even on a loaded machine. A source that takes longer to publish is refused
// for this round and read again by the next one.
const antigravityProofWait = 2 * time.Second

type AntigravityProofRound struct {
	usage, session *AntigravityProofStore
	access         AntigravityProofAccess
	root, token    string
	localDomain    ingest.AntigravityProofDomain // zero for a dual round
	mu             sync.Mutex
	closed         bool
	active         [3]bool        // one batch writer per domain
	writers        map[string]int // -1 exclusive, positive count of ordinary batches
	failures       map[proofFailureKey]*proofFailureGuard
	released       chan struct{} // closed by the next release; nil while nobody waits
	waited         time.Duration // of antigravityProofWait
}

// A loan depends on the lender's logical path, including failures of other
// generations. Do not serialize unrelated paths or the opposite cache.
type proofFailureKey struct {
	cache *ingest.FailureCache
	path  string
}

type proofFailureGuard struct {
	proofFailureKey
	commit sync.Mutex
	users  int // protected by the round mutex
}

func (r *AntigravityProofRound) retainFailureGuard(cache *ingest.FailureCache, path string) *proofFailureGuard {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failures == nil {
		r.failures = make(map[proofFailureKey]*proofFailureGuard)
	}
	key := proofFailureKey{cache, path}
	guard := r.failures[key]
	if guard == nil {
		guard = &proofFailureGuard{proofFailureKey: key}
		r.failures[key] = guard
	}
	guard.users++
	return guard
}

// Called with r.mu held. A registering writer may still be using the guard
// after the previous loan ended and before the next attempt starts.
func (r *AntigravityProofRound) releaseFailureGuard(guard *proofFailureGuard) {
	guard.users--
	if guard.users == 0 {
		delete(r.failures, guard.proofFailureKey)
	}
}

// RememberFailure replaces FailureCache.Remember for all writers in a dual
// round. Call outside a write transaction: registration waits only if the
// same source is already committing a loan or recording a failure.
func (r *AntigravityProofRound) RememberFailure(cache *ingest.FailureCache, src ingest.Source, err error, home string, replay bool) {
	if r != nil && r.access.AllWriters && cache != nil && ingest.IsSourceReadError(err) {
		guard := r.retainFailureGuard(cache, src.Path)
		guard.commit.Lock()
		defer func() {
			guard.commit.Unlock()
			r.mu.Lock()
			r.releaseFailureGuard(guard)
			r.mu.Unlock()
		}()
	}
	cache.Remember(src, err, home, replay)
}

var antigravityRounds sync.Map // one coordinator per owned scan.lock token

func reserveProofRound(ctx context.Context, root string, local ingest.AntigravityProofDomain) *AntigravityProofRound {
	if ctx.Err() != nil || !filepath.IsAbs(root) {
		return nil
	}
	root, err := platform.GuardStateRoot(root)
	if err != nil {
		return nil
	}
	entry, state, err := readLockFile(filepath.Join(root, "scan.lock"))
	if err != nil || state != lockFileOK || !entry.owned || LockOwnedByCurrentProcess(filepath.Join(root, "state.lock")) {
		return nil
	}
	r := &AntigravityProofRound{root: root, token: entry.token, localDomain: local, writers: make(map[string]int)}
	if _, loaded := antigravityRounds.LoadOrStore(r.token, r); loaded {
		return nil
	}
	return r
}

// ReserveLocalAntigravityProofRound claims the scan token before state.lock.
// BindLocal may then use a preopened Store or one opened under state.lock.
// Close even an unbound round before releasing scan.lock.
func ReserveLocalAntigravityProofRound(ctx context.Context, root string, domain ingest.AntigravityProofDomain) *AntigravityProofRound {
	if domain != ingest.AntigravityProofUsage && domain != ingest.AntigravityProofSession {
		return nil
	}
	return reserveProofRound(ctx, root, domain)
}

// BindLocal admits one writable Store for ordinary publication only. A local
// round never acquires a peer, failure caches or permission to exchange proofs.
func (r *AntigravityProofRound) BindLocal(ctx context.Context, s *Store) bool {
	if r == nil || r.localDomain == 0 || s == nil || s.readOnly {
		return false
	}
	local := s.BindAntigravityProof(ctx, r.root, r.localDomain)
	if local == nil || !r.held() {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.usage != nil || r.session != nil {
		return false
	}
	if r.localDomain == ingest.AntigravityProofUsage {
		r.usage = local
	} else {
		r.session = local
	}
	return true
}

// NewAntigravityProofRound never acquires a lock. Bind after scan.lock and
// before taking state.lock. Close after all writers and before releasing scan.lock.
func NewAntigravityProofRound(ctx context.Context, root string, a AntigravityProofAccess) *AntigravityProofRound {
	r, _, _ := TryAntigravityProofRound(ctx, root, a)
	return r
}

// TryAntigravityProofRound preserves each failed binding for scan diagnostics
// even when the caller can still reserve the other domain locally.
func TryAntigravityProofRound(ctx context.Context, root string, a AntigravityProofAccess) (round *AntigravityProofRound, usageErr, sessionErr error) {
	if !a.AllWriters || a.Usage == nil || a.Session == nil ||
		a.UsageFailures == nil || a.SessionFailures == nil || a.UsageFailures == a.SessionFailures ||
		filepath.Dir(a.Usage.path) != root || filepath.Dir(a.Session.path) != root {
		err := &ProofBindError{"access", nil}
		return nil, err, err
	}
	r := reserveProofRound(ctx, root, 0)
	if r == nil {
		err := &ProofBindError{"scan_lock", ctx.Err()}
		return nil, err, err
	}
	r.access = a
	r.usage, usageErr = a.Usage.bindAntigravityProof(ctx, root, ingest.AntigravityProofUsage)
	r.session, sessionErr = a.Session.bindAntigravityProof(ctx, root, ingest.AntigravityProofSession)
	if usageErr == nil && sessionErr == nil {
		usageErr = r.usage.checkCurrent()
		sessionErr = r.session.checkCurrent()
		if usageErr == nil && sessionErr == nil && r.held() {
			return r, nil, nil
		}
	}
	r.Close()
	if usageErr == nil && sessionErr == nil {
		err := &ProofBindError{"scan_lock", ctx.Err()}
		return nil, err, err
	}
	return nil, usageErr, sessionErr
}

func (r *AntigravityProofRound) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	r.notify()
	if !r.active[ingest.AntigravityProofUsage] && !r.active[ingest.AntigravityProofSession] {
		antigravityRounds.CompareAndDelete(r.token, r)
	}
}

// Await blocks until no publication holds path, or until ctx, the round or
// its waiting allowance ends, and reports whether path is free. It reserves
// nothing: prepare and reserve again. Call it only while holding no
// transaction and no publication, so that no holder can be waiting for the
// caller.
func (r *AntigravityProofRound) Await(ctx context.Context, path string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for !r.closed && r.writers[path] != 0 {
		remaining := antigravityProofWait - r.waited
		if remaining <= 0 || ctx.Err() != nil {
			return false
		}
		if r.released == nil {
			r.released = make(chan struct{})
		}
		released, started := r.released, time.Now()
		r.mu.Unlock()
		timer := time.NewTimer(remaining)
		select {
		case <-released:
		case <-timer.C:
		case <-ctx.Done():
		}
		timer.Stop()
		r.mu.Lock()
		r.waited += time.Since(started)
	}
	return !r.closed
}

// Called with r.mu held.
func (r *AntigravityProofRound) notify() {
	if r.released != nil {
		close(r.released)
		r.released = nil
	}
}

func (r *AntigravityProofRound) canExchange() bool {
	return r != nil && r.access.AllWriters && r.usage.current() && r.session.current() && r.held()
}

func (r *AntigravityProofRound) held() bool {
	if r == nil || r.root == "" {
		return false
	}
	entry, state, err := readLockFile(filepath.Join(r.root, "scan.lock"))
	if err != nil || state != lockFileOK || !entry.owned || entry.token != r.token {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.closed
}

func (r *AntigravityProofRound) Store(domain ingest.AntigravityProofDomain) *AntigravityProofStore {
	if r != nil {
		if r.localDomain != 0 {
			r.mu.Lock()
			defer r.mu.Unlock()
		}
		switch domain {
		case ingest.AntigravityProofUsage:
			return r.usage
		case ingest.AntigravityProofSession:
			return r.session
		}
	}
	return nil
}

type proofObservation struct {
	row               ingest.AntigravityProofRow
	value             string
	modified, changed int64
	failed            bool
}

const usageProofLookup = `SELECT identity,size,cursor,prefix_hash,modified_at,changed_at,antigravity_proof
 FROM main.usage_source_files WHERE path=? AND session_id=? AND changed_at>=0`
const sessionProofLookup = `SELECT identity,size,cursor,prefix_hash,modified_at,changed_at,antigravity_proof
 FROM main.session_sources AS s WHERE source_path=? AND EXISTS (
 SELECT 1 FROM main.session_metadata AS m WHERE m.source_path=s.source_path AND m.session_id=? AND m.client=?)`
const proofBounds = ` AND typeof(antigravity_proof)='blob' AND length(antigravity_proof)<=288
 AND length(CAST(identity AS BLOB))<=128 AND length(CAST(prefix_hash AS BLOB))<=512`

func (r *AntigravityProofRound) peer(local *AntigravityProofStore) (*AntigravityProofStore, *ingest.FailureCache) {
	if local == r.usage {
		return r.session, r.access.SessionFailures
	}
	return r.usage, r.access.UsageFailures
}

func (r *AntigravityProofRound) lookup(ctx context.Context, local *AntigravityProofStore, key ingest.AntigravityProofSource) (proofObservation, *ingest.AntigravityProofRecord) {
	peer, failures := r.peer(local)
	var o proofObservation
	var raw any
	var id, prefix string
	var size, cursor int64
	if !peer.connection(ctx, func(conn *sql.Conn) error {
		return peer.selectRow(ctx, conn, key).Scan(&id, &size, &cursor, &prefix, &o.modified, &o.changed, &raw)
	}) || !key.Matches(id) || !r.canExchange() {
		return proofObservation{}, nil
	}
	o.row = peer.row(key, id, size, cursor, prefix)
	record, err := ingest.DecodeAntigravityProofRecord(raw, o.row)
	if err != nil || record == nil {
		return proofObservation{}, nil
	}
	o.value = string(raw.([]byte))
	o.failed = key.Failed(failures)
	return o, record
}

// AntigravityProofCandidate represents one preparation, not a reusable lease.
type AntigravityProofCandidate struct {
	round    *AntigravityProofRound
	local    *AntigravityProofStore
	key      ingest.AntigravityProofSource
	observed proofObservation
	record   *ingest.AntigravityProofRecord
	used     *atomic.Bool
}

// Prepare is only for a potential rewrite, outside the caller's write
// transaction. Skips and appends need no peer read. A retry inside a
// savepoint must leave the batch before preparing again.
func (r *AntigravityProofRound) Prepare(ctx context.Context, domain ingest.AntigravityProofDomain, src ingest.Source) *AntigravityProofCandidate {
	local := r.Store(domain)
	key, ok := src.AntigravityProofSource()
	if !ok || local == nil || local.store.readOnly || !r.canExchange() {
		return nil
	}
	o, record := r.lookup(ctx, local, key)
	if record == nil {
		return nil
	}
	return &AntigravityProofCandidate{r, local, key, o, record, new(atomic.Bool)}
}

// Target is the peer P that an independent clean rewrite may supersede.
func (c *AntigravityProofCandidate) Target() *ingest.AntigravityProofRecord {
	if c == nil || c.record == nil || !c.round.canExchange() {
		return nil
	}
	copy := *c.record
	return &copy
}

// Lender checks both the preparation and the live cache. A read that depends
// on this proof must use BeginBorrow to protect the actual commit.
func (c *AntigravityProofCandidate) Lender() *ingest.AntigravityProofRecord {
	if c == nil || c.record == nil || c.observed.failed {
		return nil
	}
	_, failures := c.round.peer(c.local)
	if !failures.CanLendAntigravity(c.key.Path) {
		return nil
	}
	return c.Target()
}

// AntigravityBegin uses the domain's existing admission policy. The returned
// release must close the pinned connection, including when database/sql has
// started an asynchronous rollback after cancellation.
type AntigravityBegin func(context.Context, *sql.DB) (*sql.Tx, func(), error)

// AntigravityPublication belongs to a single writer. Use Tx for statements
// and savepoints only. Always finish through Commit or Rollback here.
type AntigravityPublication struct {
	Tx         *sql.Tx
	round      *AntigravityProofRound
	domain     ingest.AntigravityProofDomain
	release    func()
	paths      map[string]bool
	exclusive  bool
	loan       *proofFailureGuard
	unverified bool
}

// Unverified is an ordinary batch whose connections could not be told apart.
// It may write what has no part in proofs; its caller must refuse Antigravity
// sources and leave their rows as they are.
func (p *AntigravityPublication) Unverified() bool { return p != nil && p.unverified }

func (r *AntigravityProofRound) reserve(local *AntigravityProofStore, db *sql.DB, path string) (*AntigravityPublication, error) {
	if local == nil || local.db != db || local.store.readOnly || !r.canWrite(local, path != "") {
		return nil, ErrAntigravityProofUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, ErrAntigravityProofUnavailable
	}
	if r.active[local.domain] || path != "" && r.writers[path] != 0 {
		return nil, ErrAntigravityProofBusy
	}
	r.active[local.domain] = true
	p := &AntigravityPublication{round: r, domain: local.domain, paths: make(map[string]bool), exclusive: path != ""}
	if p.exclusive {
		r.writers[path] = -1
		p.paths[path] = true
	}
	return p, nil
}

func (p *AntigravityPublication) finish() {
	if p.release != nil {
		p.release()
	}
	r := p.round
	r.mu.Lock()
	defer r.mu.Unlock()
	r.active[p.domain] = false
	if p.loan != nil {
		r.releaseFailureGuard(p.loan)
		p.loan = nil
	}
	for path := range p.paths {
		if r.writers[path] > 1 {
			r.writers[path]--
		} else {
			delete(r.writers, path)
		}
	}
	r.notify()
	if r.closed && !r.active[ingest.AntigravityProofUsage] && !r.active[ingest.AntigravityProofSession] {
		antigravityRounds.CompareAndDelete(r.token, r)
	}
	p.round = nil
}

func (p *AntigravityPublication) start(ctx context.Context, db *sql.DB, begin AntigravityBegin) (*AntigravityPublication, error) {
	if begin == nil {
		p.finish()
		return nil, ErrAntigravityProofUnavailable
	}
	for attempt := 1; ; attempt++ {
		if ctx.Err() != nil {
			p.finish()
			return nil, ctx.Err()
		}
		tx, release, err := begin(ctx, db)
		mismatch := false
		if err == nil && tx != nil && !p.unverified {
			local := p.round.Store(p.domain)
			if !local.current() {
				err = ErrAntigravityProofUnavailable
			} else if err = local.store.proof.verifyMain(ctx, tx, local.store.path); err != nil {
				mismatch = true
			}
			if err != nil && ctx.Err() != nil {
				err = ctx.Err()
			}
		}
		if err == nil && tx != nil && release != nil {
			p.Tx, p.release = tx, release
			return p, nil
		}
		if tx != nil {
			_ = tx.Rollback()
		}
		if release != nil {
			release()
		}
		if mismatch && !p.exclusive && ctx.Err() == nil {
			// The connection is retired; an ordinary batch may take a new one,
			// which must pass on its own. A batch that only cannot be told
			// apart then runs unverified, so that sources with no part in
			// proofs are not held back. One on another file never does.
			if attempt < proofAttempts {
				continue
			}
			if errors.Is(err, errProofUnverifiable) {
				p.unverified = true
				continue
			}
		}
		p.finish()
		if err == nil {
			err = ErrAntigravityProofUnavailable
		}
		return nil, err
	}
}

// Begin starts an ordinary local batch. Mark every logical path before its
// first mutation, including a deletion, conflict or revocation.
func (r *AntigravityProofRound) Begin(ctx context.Context, domain ingest.AntigravityProofDomain, db *sql.DB, begin AntigravityBegin) (*AntigravityPublication, error) {
	p, err := r.reserve(r.Store(domain), db, "")
	if err != nil {
		return nil, err
	}
	return p.start(ctx, db, begin)
}

func (p *AntigravityPublication) Mark(path string) error {
	if p.round == nil || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return ErrAntigravityProofUnavailable
	}
	if p.paths[path] {
		return nil
	}
	if p.exclusive {
		return ErrAntigravityProofUnavailable
	}
	r := p.round
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ErrAntigravityProofUnavailable
	}
	if r.writers[path] < 0 {
		return ErrAntigravityProofBusy
	}
	r.writers[path]++
	p.paths[path] = true
	return nil
}

// Begin is for an independent rewrite using only Target. A failed peer may
// still be the target of a replacement.
func (c *AntigravityProofCandidate) Begin(ctx context.Context, db *sql.DB, begin AntigravityBegin) (*AntigravityPublication, error) {
	return c.begin(ctx, db, begin, false)
}

// BeginBorrow is required for AntigravityProofBorrow in either domain.
// Failure of the lender invalidates the loan, never retry it as a local write.
func (c *AntigravityProofCandidate) BeginBorrow(ctx context.Context, db *sql.DB, begin AntigravityBegin) (*AntigravityPublication, error) {
	return c.begin(ctx, db, begin, true)
}

// Both paths consume the candidate even on contention. Finish any ordinary
// batch first. The second autocommit SELECT releases its connection before
// begin runs. Recheck the local checkpoint, source observations and completion
// evidence inside the transaction and again before committing.
func (c *AntigravityProofCandidate) begin(ctx context.Context, db *sql.DB, begin AntigravityBegin, borrow bool) (*AntigravityPublication, error) {
	if c == nil || c.used == nil || c.used.Swap(true) {
		return nil, ErrAntigravityProofUnavailable
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	p, err := c.round.reserve(c.local, db, c.key.Path)
	if err != nil {
		return nil, err
	}
	now, record := c.round.lookup(ctx, c.local, c.key)
	if record == nil || now != c.observed || borrow && now.failed {
		p.finish()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrAntigravityProofUnavailable
	}
	if borrow {
		_, failures := c.round.peer(c.local)
		p.loan = c.round.retainFailureGuard(failures, c.key.Path)
	}
	return p.start(ctx, db, begin)
}

// A peer becoming unavailable must not undo an independent publication.
func (r *AntigravityProofRound) canWrite(local *AntigravityProofStore, exclusive bool) bool {
	if exclusive {
		return r.canExchange()
	}
	return local.current() && r.held()
}

func (p *AntigravityPublication) Commit() error {
	if p.round == nil {
		return sql.ErrTxDone
	}
	defer p.finish()
	// Order the final validity check and the real COMMIT against Store.Close.
	// Never wait for a lease while holding a transaction. Ordinary publication
	// has no dependency on the opposite Store.
	if p.exclusive || p.domain == ingest.AntigravityProofUsage {
		usage := p.round.usage.store.proof
		if !usage.commit.TryRLock() {
			_ = p.Tx.Rollback()
			return ErrAntigravityProofUnavailable
		}
		defer usage.commit.RUnlock()
	}
	if p.exclusive || p.domain == ingest.AntigravityProofSession {
		session := p.round.session.store.proof
		if !session.commit.TryRLock() {
			_ = p.Tx.Rollback()
			return ErrAntigravityProofUnavailable
		}
		defer session.commit.RUnlock()
	}
	if !p.round.canWrite(p.round.Store(p.domain), p.exclusive) {
		_ = p.Tx.Rollback()
		return ErrAntigravityProofUnavailable
	}
	if loan := p.loan; loan != nil {
		// Registration wins if already active. Otherwise keep this source
		// protected from the final cache check through the SQLite commit.
		if !loan.commit.TryLock() {
			_ = p.Tx.Rollback()
			return ErrAntigravityProofUnavailable
		}
		defer loan.commit.Unlock()
		if !loan.cache.CanLendAntigravity(loan.path) {
			_ = p.Tx.Rollback()
			return ErrAntigravityProofUnavailable
		}
	}
	err := p.Tx.Commit()
	if err != nil {
		_ = p.Tx.Rollback()
	}
	return err
}

func (p *AntigravityPublication) Rollback() error {
	if p.round == nil {
		return sql.ErrTxDone
	}
	defer p.finish()
	return p.Tx.Rollback()
}
