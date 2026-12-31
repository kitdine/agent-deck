package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"modernc.org/sqlite"
)

// settleDriver observes a real read of the settlement transaction and runs an
// independent write at that read-to-write window. No production hooks are used.
type settleDriver struct {
	audit      *settlementAudit
	match      string
	afterRead  func()
	afterWrite func(driver.QueryerContext)
	onBusy     func()
}

func (d *settleDriver) Open(name string) (driver.Conn, error) {
	c, err := (&sqlite.Driver{}).Open(name)
	if err != nil {
		return nil, err
	}
	return &settleConn{Conn: c, owner: d}, nil
}

type settleConn struct {
	driver.Conn
	owner *settleDriver
	inTx  bool
}

// The connection can be reused outside the settlement transaction.
func (c *settleConn) Begin() (driver.Tx, error) {
	tx, err := c.Conn.Begin()
	if err != nil {
		return nil, err
	}
	c.inTx = true
	if a := c.owner.audit; a != nil {
		a.begins.Add(1)
	}
	return &settleTx{Tx: tx, conn: c}, nil
}

type settleTx struct {
	driver.Tx
	conn *settleConn
}

func (tx *settleTx) Commit() error {
	tx.conn.inTx = false
	err := tx.Tx.Commit()
	if a := tx.conn.owner.audit; a != nil {
		a.commits.Add(1)
		a.recordError(err)
	}
	return err
}
func (tx *settleTx) Rollback() error {
	tx.conn.inTx = false
	err := tx.Tx.Rollback()
	if a := tx.conn.owner.audit; a != nil {
		a.rollbacks.Add(1)
		a.recordError(err)
	}
	return err
}

// Before reservation compile on a separate read-only connection so inspection
// cannot pin a snapshot. SQLite emits Transaction for persistent b-tree
// access, with P1=0 for main and P2>0 for a writer. Constant expressions and
// connection settings such as busy_timeout need no such transaction.
type settlementAudit struct {
	inspect                                      driver.QueryerContext
	t                                            *testing.T
	writer                                       atomic.Pointer[settleConn]
	begins, commits, rollbacks, snapshots, reads atomic.Int32
}

func (a *settlementAudit) recordError(err error) {
	var code *sqlite.Error
	if errors.As(err, &code) && code.Code() == 517 {
		a.snapshots.Add(1)
	}
}

// Only the connection setting used by beginReservedWrite. Other pragmas
// can open a main-database snapshot and must still be inspected.
var settlementBusyTimeout = regexp.MustCompile(`(?i)^PRAGMA\s+busy_timeout(?:\s*=\s*[0-9]+)?$`)

func (a *settlementAudit) inspectionTimeout() int64 {
	a.t.Helper()
	rows, err := a.inspect.QueryContext(context.Background(), "PRAGMA busy_timeout", nil)
	if err != nil {
		a.t.Fatal(err)
	}
	defer rows.Close()
	var row [1]driver.Value
	if err := rows.Next(row[:]); err != nil {
		a.t.Fatal(err)
	}
	timeout, ok := row[0].(int64)
	if !ok {
		a.t.Fatalf("unexpected inspection busy_timeout: %v", row[0])
	}
	return timeout
}

func (a *settlementAudit) observe(c *settleConn, q string, args []driver.NamedValue, err error) {
	a.recordError(err)
	if err != nil {
		return
	}
	// EXPLAIN applies only to the first statement. Reject even ambiguous
	// separators (e.g. in literals) rather than execute a tail on either
	// connection. A single trailing terminator is harmless.
	statement := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(q), ";"))
	if strings.Contains(statement, ";") {
		a.t.Error("settlement audit does not support multi-statement SQL or embedded semicolons; use separate calls or add SQLite-aware statement splitting before EXPLAIN")
		return
	}
	// SQLite applies this setting while preparing even an EXPLAIN.
	if settlementBusyTimeout.MatchString(statement) {
		return
	}
	inspect := a.inspect
	if c.inTx && a.writer.Load() == c {
		// Only the reserved connection can see its TEMP schema. Bypass the
		// wrapper so the probe does not observe itself.
		inspect = c.Conn.(driver.QueryerContext)
	}
	rows, e := inspect.QueryContext(context.Background(), "EXPLAIN "+q, args)
	if e != nil {
		a.t.Errorf("compile settlement probe: %v", e)
		return
	}
	defer rows.Close()
	var access, write bool
	var row [8]driver.Value
	for {
		e := rows.Next(row[:])
		if e == io.EOF {
			break
		}
		if e != nil {
			a.t.Errorf("read SQLite program: %v", e)
			return
		}
		if row[1] == "Transaction" && row[2] == int64(0) {
			access = true
			write = write || row[3] != int64(0)
		}
	}
	if !access {
		return
	}
	// The recount looks for work before it takes the writer. The transaction
	// that does the work reads everything again.
	if !write && !c.inTx && (q == codexRecountNextSQL || strings.HasSuffix(q, " FROM codex_recount_state WHERE singleton=1")) {
		return
	}
	if write && c.inTx {
		a.writer.CompareAndSwap(nil, c)
	} else if !write {
		a.reads.Add(1)
	}
	if !c.inTx || a.writer.Load() != c {
		a.t.Errorf("database access outside reserved writer: connection=%p writer=%p inTx=%t write=%t", c, a.writer.Load(), c.inTx, write)
	}
}

// Cover explicitly prepared statements as well as the driver's fast paths.
type settleStmt struct {
	driver.Stmt
	c     *settleConn
	query string
}

func (c *settleConn) Prepare(q string) (driver.Stmt, error) {
	stmt, err := c.Conn.Prepare(q)
	if err != nil {
		return stmt, err
	}
	return &settleStmt{Stmt: stmt, c: c, query: q}, nil
}
func (s *settleStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	r, err := s.Stmt.(driver.StmtExecContext).ExecContext(ctx, args)
	return s.c.afterExec(s.query, args, r, err)
}
func (s *settleStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	r, err := s.Stmt.(driver.StmtQueryContext).QueryContext(ctx, args)
	return s.c.afterQuery(s.query, args, r, err)
}

func (c *settleConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.Conn.(driver.QueryerContext).QueryContext(ctx, q, args)
	return c.afterQuery(q, args, rows, err)
}

func (c *settleConn) afterQuery(q string, args []driver.NamedValue, rows driver.Rows, err error) (driver.Rows, error) {
	if a := c.owner.audit; a != nil {
		a.observe(c, q, args, err)
	}
	if err != nil || c.owner.afterRead == nil {
		return rows, err
	}
	matched := c.inTx
	// Only the separate FinishInventory fixtures opt into a query match.
	if c.owner.match != "" {
		matched = strings.Contains(q, c.owner.match)
	}
	if matched {
		return &settleRows{Rows: rows, after: c.owner.afterRead}, nil
	}
	return rows, err
}

func (c *settleConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	result, err := c.Conn.(driver.ExecerContext).ExecContext(ctx, q, args)
	return c.afterExec(q, args, result, err)
}

func (c *settleConn) afterExec(q string, args []driver.NamedValue, result driver.Result, err error) (driver.Result, error) {
	if a := c.owner.audit; a != nil {
		a.observe(c, q, args, err)
	}
	if err == nil && c.owner.afterWrite != nil {
		if n, _ := result.RowsAffected(); n > 0 {
			c.owner.afterWrite(c.Conn.(driver.QueryerContext))
		}
	}
	var busy *sqlite.Error
	if c.owner.onBusy != nil && errors.As(err, &busy) && busy.Code() == 5 {
		c.owner.onBusy()
	}
	return result, err
}

type settleRows struct {
	driver.Rows
	after func()
	once  sync.Once
}

func (r *settleRows) Close() error { err := r.Rows.Close(); r.once.Do(r.after); return err }

func openSettleFixture(t *testing.T, d *settleDriver) (*Store, *sql.DB, string) {
	t.Helper()
	ctx := context.Background()
	state := t.TempDir()
	base, err := Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { base.Close() })
	if _, err = base.DB.ExecContext(ctx, "CREATE TABLE external_writer(value INTEGER)"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(state, "agentdeck.sqlite3")
	name := fmt.Sprintf("settle-%p", d)
	sql.Register(name, d)
	db, err := sql.Open(name, path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &Store{DB: db}, base.DB, path
}

// Try an independent commit after each transaction query until SQLite
// refuses the write. A constant expression can precede reservation: its
// successful probe leaves the transaction free to acquire the writer.
// A real unreserved snapshot instead makes the later upgrade fail with 517.
func probeSettlementWriter(d *settleDriver, external *sql.DB) func(*testing.T) int {
	var probeErr error
	committed := 0
	d.afterRead = func() {
		if probeErr != nil {
			return
		}
		_, probeErr = external.Exec("INSERT INTO external_writer VALUES(3)")
		if probeErr == nil {
			committed++
		}
	}
	return func(t *testing.T) int {
		t.Helper()
		var busy *sqlite.Error
		if !errors.As(probeErr, &busy) || busy.Code() != 5 {
			t.Fatalf("writer probe after %d commits: %v, want SQLITE_BUSY", committed, probeErr)
		}
		return committed
	}
}

func TestSettleTelemetryReservesWriterBeforeReading(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	d := &settleDriver{}
	settler, base, path := openSettleFixture(t, d)
	external, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer external.Close()
	probe := probeSettlementWriter(d, external)
	if _, err = settler.SettleTelemetry(ctx, i3Now, time.Minute); err != nil {
		t.Fatalf("settle during external write: %v", err)
	}
	committed := probe(t)
	if _, err = external.ExecContext(ctx, "INSERT INTO external_writer VALUES(2)"); err != nil {
		t.Fatalf("writer retained after settlement: %v", err)
	}
	var rows int
	if err = base.QueryRowContext(ctx, "SELECT count(*) FROM external_writer").Scan(&rows); err != nil || rows != committed+1 {
		t.Fatalf("external rows=%d err=%v", rows, err)
	}
}

func TestSettleTelemetryCancelsWriterWaitAndRestoresTimeout(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	settler, base, _ := openSettleFixture(t, &settleDriver{})
	settler.DB.SetMaxOpenConns(1)
	holder, err := base.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = holder.Exec("INSERT INTO external_writer VALUES(1)"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err = settler.SettleTelemetry(ctx, i3Now, time.Minute)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("settle while writer held err=%v, want deadline", err)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("cancellation took %s, busy timeout not bypassed", elapsed)
	}
	if err = holder.Rollback(); err != nil {
		t.Fatal(err)
	}
	var timeout int
	if err = settler.DB.QueryRowContext(context.Background(), "PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 5000 {
		t.Fatalf("pooled busy_timeout=%d err=%v", timeout, err)
	}
	if _, err = settler.SettleTelemetry(context.Background(), i3Now, time.Minute); err != nil {
		t.Fatalf("settle after writer released: %v", err)
	}
}

func TestI3DeferredSnapshotAndReservedWriter(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	d := &settleDriver{}
	s, base, path := openSettleFixture(t, d)
	i3Inventory(t, base)
	i3Pending(t, base, "1")
	external, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer external.Close()
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var n int
	if err = tx.QueryRow("PRAGMA busy_timeout").Scan(&n); err != nil || n != 5000 {
		t.Fatalf("timeout=%d err=%v", n, err)
	}
	if err = tx.QueryRow("SELECT count(*) FROM inventory_runs").Scan(&n); err != nil || n != 1 {
		t.Fatalf("snapshot=%d err=%v", n, err)
	}
	ownershipExec(t, external, "INSERT INTO external_writer VALUES(1)")
	_, err = tx.Exec("INSERT INTO external_writer VALUES(2)")
	var coded *sqlite.Error
	if !errors.As(err, &coded) || coded.Code() != 517 {
		t.Fatalf("want SQLITE_BUSY_SNAPSHOT, got %v", err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	probe := probeSettlementWriter(d, external)
	got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
	if err != nil || got != (TelemetrySettleResult{Owned: 1, Restored: 1, Changed: true}) {
		t.Fatalf("settle=%+v err=%v", got, err)
	}
	committed := probe(t)
	ownershipExec(t, external, "INSERT INTO external_writer VALUES(4)")
	if ownershipCount(t, base, "SELECT count(*) FROM external_writer") != committed+2 || ownershipCount(t, base, "SELECT count(*) FROM external_writer WHERE value=3") != committed || ownershipCount(t, base, "SELECT count(*) FROM external_writer WHERE value IN (1,4)") != 2 {
		t.Fatal("unexpected committed writes")
	}
	checkI3Events(t, base, "", "1")
}

func TestI3DeferredCancelDuringSettlement(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	d := &settleDriver{}
	s, base, _ := openSettleFixture(t, d)
	s.DB.SetMaxOpenConns(1)
	i3Inventory(t, base)
	i3Pending(t, base, "1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	inserted := false
	// Observe the actual uncommitted event, independent of INSERT spelling.
	d.afterWrite = func(c driver.QueryerContext) {
		if inserted {
			return
		}
		rows, err := c.QueryContext(ctx, "SELECT count(*) FROM usage_events WHERE event_key='otel:1'", nil)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]driver.Value, 1)
		err = rows.Next(out)
		closeErr := rows.Close()
		if err != nil || closeErr != nil {
			t.Fatalf("read uncommitted event: %v, close: %v", err, closeErr)
		}
		if out[0] == int64(1) {
			inserted = true
			cancel()
		}
	}
	_, err := s.SettleTelemetry(ctx, i3Now, time.Minute)
	if !inserted || !errors.Is(err, context.Canceled) {
		t.Fatalf("inserted=%v err=%v", inserted, err)
	}
	d.afterWrite = nil
	if ownershipCount(t, s.DB, "PRAGMA busy_timeout") != 5000 || ownershipCount(t, base, "SELECT count(*) FROM telemetry_observations WHERE observation_key='1' AND state='pending'") != 1 || ownershipCount(t, base, "SELECT (SELECT count(*) FROM usage_events)+(SELECT count(*) FROM telemetry_contributions)+(SELECT count(*) FROM telemetry_sessions)+(SELECT count(*) FROM usage_sessions)") != 0 {
		t.Fatal("canceled settlement changed ledger or timeout")
	}
	ownershipExec(t, base, "INSERT INTO external_writer VALUES(1)")
	for _, want := range []TelemetrySettleResult{{Owned: 1, Restored: 1, Changed: true}, {}} {
		got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
		if err != nil || got != want {
			t.Fatalf("retry=%+v err=%v want %+v", got, err, want)
		}
		checkI3Events(t, base, "", "1")
	}
}

// Release the competing writer only after SQLite actually reported BUSY.
// A zero budget must return that error, a positive one must retry.
func TestI3DeferredWriterBudget(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	d := &settleDriver{}
	s, base, _ := openSettleFixture(t, d)
	s.DB.SetMaxOpenConns(1)
	i3Inventory(t, base)
	i3Pending(t, base, "1")
	for _, budget := range []int{0, 5000} {
		ownershipExec(t, s.DB, fmt.Sprintf("PRAGMA busy_timeout=%d", budget))
		holder, err := base.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer holder.Rollback()
		if _, err = holder.Exec("INSERT INTO external_writer VALUES(?)", budget); err != nil {
			t.Fatal(err)
		}
		attempts := 0
		d.onBusy = func() {
			attempts++
			if err := holder.Commit(); err != nil {
				t.Fatal(err)
			}
		}
		got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
		if attempts != 1 || ownershipCount(t, s.DB, "PRAGMA busy_timeout") != budget || ownershipCount(t, base, "SELECT count(*) FROM external_writer WHERE value=?", budget) != 1 {
			t.Fatalf("budget=%d attempts=%d err=%v", budget, attempts, err)
		}
		if budget == 0 {
			var coded *sqlite.Error
			if !errors.As(err, &coded) || coded.Code() != 5 || got != (TelemetrySettleResult{}) {
				t.Fatalf("zero budget: %+v err=%v", got, err)
			}
			checkI3Events(t, base, "")
		} else {
			if err != nil || got != (TelemetrySettleResult{Owned: 1, Restored: 1, Changed: true}) {
				t.Fatalf("retry: %+v err=%v", got, err)
			}
			checkI3Events(t, base, "", "1")
		}
	}
}

func TestI3DeferredFailedPublication(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	_, s := originTestStore(t)
	db := s.DB
	i3Inventory(t, db)
	i3Pending(t, db, "1")
	// Fail the marker write after promotion and event creation. No part of
	// the failed publication may become visible to a subsequent settlement.
	ownershipExec(t, db, `CREATE TRIGGER fail_marker BEFORE INSERT ON telemetry_sessions
 BEGIN SELECT RAISE(ABORT,'marker rejected'); END`)
	_, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
	var coded *sqlite.Error
	if !errors.As(err, &coded) || coded.Code() != 1811 {
		t.Fatalf("want SQLITE_CONSTRAINT_TRIGGER, got %v", err)
	}
	checkI3Events(t, db, "")
	if ownershipCount(t, db, `SELECT count(*) FROM telemetry_observations WHERE observation_key='1' AND state='pending'`) != 1 ||
		ownershipCount(t, db, "SELECT (SELECT count(*) FROM telemetry_sessions)+(SELECT count(*) FROM usage_sessions)") != 0 {
		t.Fatal("failed marker write left partial ownership")
	}
	ownershipExec(t, db, "DROP TRIGGER fail_marker")
	for _, want := range []TelemetrySettleResult{{Owned: 1, Restored: 1, Changed: true}, {}} {
		got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
		if err != nil || got != want {
			t.Fatalf("retry: %+v err=%v want %+v", got, err, want)
		}
		checkI3Events(t, db, "", "1")
	}
}

func TestI3DeferredSingleWriter(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	d := &settleDriver{}
	s, base, path := openSettleFixture(t, d)
	i3Inventory(t, base)
	i3Pending(t, base, "1")
	i3PendingFor(t, base, "2", i3Other)
	i3PendingFor(t, base, "3", i3Other)
	ownershipExec(t, base, "UPDATE telemetry_observations SET input_tokens=NULL WHERE observation_key='3'")
	// Observation 2 repeats a published execution, so evidence is read too.
	native := i3PublishNative(t, base, "plain", i3Other, i3Other, "2")
	external, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer external.Close()
	probe := probeSettlementWriter(d, external)
	inspect, err := (&sqlite.Driver{}).Open(path + "?_pragma=query_only(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer inspect.Close()
	a := &settlementAudit{inspect: inspect.(driver.QueryerContext), t: t}
	d.audit = a
	defer func() { d.audit = nil }()
	before := a.inspectionTimeout()
	got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
	if a.begins.Load() != 1 || a.commits.Load() != 1 || a.rollbacks.Load() != 0 || a.snapshots.Load() != 0 || a.writer.Load() == nil || a.reads.Load() == 0 {
		t.Fatalf("begins=%d commits=%d rollbacks=%d busy517=%d writer=%p reads=%d err=%v", a.begins.Load(), a.commits.Load(), a.rollbacks.Load(), a.snapshots.Load(), a.writer.Load(), a.reads.Load(), err)
	}
	if err != nil || got != (TelemetrySettleResult{Owned: 1, Restored: 1, Changed: true}) ||
		ownershipCount(t, base, "SELECT count(*) FROM telemetry_observations WHERE observation_key='2' AND state='jsonl_owned' AND reason='jsonl_equivalent_execution'") != 1 {
		t.Fatalf("settlement=%+v err=%v", got, err)
	}
	if after := a.inspectionTimeout(); after != before {
		t.Fatalf("settlement audit changed inspection busy_timeout: before=%d after=%d", before, after)
	}
	probe(t)
	checkI3Ledger(t, base, []string{native}, map[string]string{"1": i3Thread})
}

// i3PublishNative writes the source row and the counted native execution that
// equals the i3Pending observation with the same response ID.
func i3PublishNative(t *testing.T, db i3Execer, path, session, thread, response string) string {
	t.Helper()
	key := "codex:response:" + telemetryResponseDigest(response) + ":execution:" + thread
	i3Run(t, db, i3SourceRow, path, session, thread, "codex", "transcript")
	i3Run(t, db, i3EventRow, key, "codex", session, response, 13, path)
	i3Run(t, db, `INSERT INTO usage_request_facts(event_key,facts_json) VALUES(?,'{"codex_rollout":{"scope":"execution","measured":true}}')`, key)
	return key
}

// The execution thread identifies the source; the session only bills it
// (replacement rule 1). A publication that commits while settlement waits for
// the writer is counted once, whichever session it bills.
func TestI3DeferredSourcePublicationBeforeReservation(t *testing.T) {
	for _, tc := range []struct{ name, session string }{{"parent", i3Other}, {"direct", i3Thread}} {
		t.Run(tc.name, func(t *testing.T) { checkI3ConcurrentPublication(t, tc.session) })
	}
}

func checkI3ConcurrentPublication(t *testing.T, session string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	d := &settleDriver{}
	s, base, _ := openSettleFixture(t, d)
	i3Inventory(t, base)
	i3Pending(t, base, "1")
	publisher, err := base.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer publisher.Rollback()
	native := i3PublishNative(t, publisher, "plain.jsonl", session, i3Thread, "1")
	committed := false
	d.onBusy = func() {
		if err := publisher.Commit(); err != nil {
			t.Fatal(err)
		}
		committed = true
	}
	// The observation was never counted, so the settlement changes no usage.
	for range 2 {
		got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
		if err != nil || !committed {
			t.Fatalf("published=%t settle=%+v err=%v", committed, got, err)
		}
		var rows int
		var net [8]int
		err = base.QueryRow(`SELECT count(*),sum(input_tokens),sum(cached_input_tokens),sum(output_tokens),sum(cache_read_tokens),sum(cache_creation_tokens),sum(cache_write_tokens),sum(cache_write_5m_tokens),sum(cache_write_1h_tokens) FROM usage_events`).Scan(&rows, &net[0], &net[1], &net[2], &net[3], &net[4], &net[5], &net[6], &net[7])
		if err != nil || rows != 1 || net != ([8]int{13, 3, 7, 0, 0, 2, 0, 0}) {
			t.Fatalf("published JSONL and settled child: rows=%d net=%v err=%v", rows, net, err)
		}
		if got != (TelemetrySettleResult{}) || ownershipCount(t, base, `SELECT count(*) FROM usage_events e JOIN usage_source_files f ON f.path=e.source_path
 WHERE e.event_key=? AND e.event_id='1' AND e.client='codex' AND e.session_id=? AND f.thread_id=?`, native, session, i3Thread) != 1 ||
			ownershipCount(t, base, `SELECT count(*) FROM telemetry_observations WHERE observation_key='1' AND thread_id=? AND state='jsonl_owned' AND reason='jsonl_equivalent_execution'`, i3Thread) != 1 ||
			ownershipCount(t, base, "SELECT (SELECT count(*) FROM telemetry_contributions)+(SELECT count(*) FROM telemetry_sessions)") != 0 {
			t.Fatalf("unexpected ownership after publication: %+v", got)
		}
	}
}

func TestI3DeferredUnpublishedBeforeReservation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	d := &settleDriver{}
	s, base, _ := openSettleFixture(t, d)
	i3Inventory(t, base)
	i3Pending(t, base, "1")
	publisher, err := base.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer publisher.Rollback()
	if _, err := publisher.Exec(`INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES('next',2,'2026-10-02T01:00:00Z',1,'partial');
 INSERT INTO domain_coverage_heads(singleton,inventory_id) VALUES(1,'next');
 INSERT INTO source_domain_checkpoints(inventory_id,source_path,identity,captured_end,state) VALUES('next',?,'i',0,'failed')`, "rollout-2026-10-01T12-13-14-"+i3Thread+".jsonl"); err != nil {
		t.Fatal(err)
	}
	d.onBusy = func() {
		if err := publisher.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
		if err != nil || got != (TelemetrySettleResult{}) || ownershipCount(t, base, "SELECT count(*) FROM domain_coverage_heads WHERE inventory_id='next'") != 1 ||
			ownershipCount(t, base, "SELECT count(*) FROM telemetry_observations WHERE observation_key='1' AND state='pending'") != 1 ||
			ownershipCount(t, base, "SELECT count(*) FROM telemetry_sessions") != 0 {
			t.Fatalf("unpublished head: %+v err=%v", got, err)
		}
		checkI3Events(t, base, "")
	}
}

// The A6 measurement of settlement and of the second writer's wait. Skipped
// unless I3_MEASURE=1; i3_measure_test.go describes the inputs and the gates.
func TestI3MeasureSettlement(t *testing.T) { i3mMeasureSettlement(t) }

// The A6 measurement of migration, space and source row writes.
func TestI3MeasureMigration(t *testing.T) { i3mMeasureMigration(t) }
