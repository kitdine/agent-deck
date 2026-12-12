package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/platform"
)

var (
	// ErrAntigravityProofBusy means finish the batch before preparing again.
	ErrAntigravityProofBusy = errors.New("Antigravity publication in progress")
	// ErrAntigravityProofUnavailable invalidates a borrow. An independently
	// readable source may still publish locally without issuing a replacement.
	ErrAntigravityProofUnavailable = errors.New("Antigravity proof unavailable")
)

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
	var seq int
	var schema, actual string
	if err := q.QueryRowContext(ctx, "PRAGMA database_list", l.sqliteMain).Scan(&seq, &schema, &actual); err != nil ||
		seq != 0 || schema != "main" || actual != path {
		return false
	}
	return l.same(observeSQLiteMain(actual)) && !l.closed.Load()
}

// Only the authorized opener records a lease. Read-only opens check main
// on the same connection used for schema validation, with no extra checkout.
func newProofLease(ctx context.Context, db *sql.DB, path string, q sqliteRowQueryer) *proofLease {
	l := &proofLease{db: db, sqliteMain: observeSQLiteMain(path)}
	if l.path == "" || !l.matchesMain(ctx, q, path) {
		return nil
	}
	return l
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
	if s == nil || s.DB == nil || s.proof == nil || s.proof.db != s.DB || s.proof.closed.Load() ||
		s.missingProofColumn || ctx.Err() != nil || !filepath.IsAbs(root) {
		return nil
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
		return nil
	}
	if s.path != filepath.Join(root, name) {
		return nil
	}
	physical, err := platform.GuardStateRoot(root)
	if err != nil || physical != root {
		return nil
	}
	b.dir, b.file = s.proof.dir, s.proof.file
	if !b.current() {
		return nil
	}
	return b
}

func (b *AntigravityProofStore) current() bool {
	if b == nil || b.store == nil || b.store.proof.closed.Load() || b.store.DB != b.db || b.db.Stats().OpenConnections == 0 {
		return false
	}
	root, err := filepath.EvalSymlinks(b.root)
	if err != nil || root != b.root {
		return false
	}
	dir, err := os.Lstat(root)
	if err != nil || !os.SameFile(b.dir, dir) || dir.Mode().Perm() != platform.DirectoryMode {
		return false
	}
	file, err := os.Lstat(b.store.path)
	if err != nil || !os.SameFile(b.file, file) || file.Mode().Perm() != platform.FileMode || lockLinkCount(file) != 1 {
		return false
	}
	if b.store.readOnly {
		// Check the pool's original file, independently of this Store's lifetime.
		if !processReadPools.mu.TryLock() {
			return false
		}
		defer processReadPools.mu.Unlock()
		entry := processReadPools.entries[readPoolKey{b.store.path, "read-only"}]
		return entry != nil && entry.db == b.db && os.SameFile(entry.file, file)
	}
	return true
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
	if !b.current() || b.db.Stats().Idle == 0 || ctx.Err() != nil {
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
	if !a.AllWriters || a.Usage == nil || a.Session == nil ||
		a.UsageFailures == nil || a.SessionFailures == nil || a.UsageFailures == a.SessionFailures ||
		filepath.Dir(a.Usage.path) != root || filepath.Dir(a.Session.path) != root {
		return nil
	}
	r := reserveProofRound(ctx, root, 0)
	if r == nil {
		return nil
	}
	r.access = a
	r.usage = a.Usage.BindAntigravityProof(ctx, root, ingest.AntigravityProofUsage)
	r.session = a.Session.BindAntigravityProof(ctx, root, ingest.AntigravityProofSession)
	if !r.canExchange() {
		r.Close()
		return nil
	}
	return r
}

func (r *AntigravityProofRound) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	if !r.active[ingest.AntigravityProofUsage] && !r.active[ingest.AntigravityProofSession] {
		antigravityRounds.CompareAndDelete(r.token, r)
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
	Tx        *sql.Tx
	round     *AntigravityProofRound
	domain    ingest.AntigravityProofDomain
	release   func()
	paths     map[string]bool
	exclusive bool
	loan      *proofFailureGuard
}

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
	if ctx.Err() != nil {
		p.finish()
		return nil, ctx.Err()
	}
	tx, release, err := begin(ctx, db)
	if err == nil && tx != nil {
		local := p.round.Store(p.domain)
		if !local.current() || !local.store.proof.matchesMain(ctx, tx, local.store.path) {
			err = ErrAntigravityProofUnavailable
			if ctx.Err() != nil {
				err = ctx.Err()
			}
		}
	}
	if err != nil || tx == nil || release == nil {
		if tx != nil {
			_ = tx.Rollback()
		}
		if release != nil {
			release()
		}
		p.finish()
		if err == nil {
			err = ErrAntigravityProofUnavailable
		}
		return nil, err
	}
	p.Tx, p.release = tx, release
	return p, nil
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
