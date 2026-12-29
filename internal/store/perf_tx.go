package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/kitdine/agent-deck/internal/perftrace"
	"modernc.org/sqlite"
)

// openWritableSQL opens a writable database. With measurement recording on,
// every write transaction is timed as tx.<domain>.<label> from driver Begin to
// the Commit or Rollback return: explicit transactions, transactions opened by
// a BEGIN statement, and autocommit Exec statements alike. The label is the
// calling function's code identifier, so it never carries SQL or data. With
// recording off the connector only binds the database file at physical open.
func openWritableSQL(dsn, domain string) (*sql.DB, error) {
	if !perftrace.Enabled() {
		domain = ""
	}
	return openStoreSQL(dsn, domain)
}

// Preserve the registered driver's hooks. This probe never opens a physical
// connection and is shared by all connectors, including short-lived readers.
var registeredSQLiteDriver = sync.OnceValues(func() (driver.Driver, error) {
	probe, err := sql.Open("sqlite", "")
	if err != nil {
		return nil, err
	}
	return probe.Driver(), probe.Close()
})

// WithScanWrites selects interruptible writer admission for the dedicated
// databases opened by a scan. Ordinary command and reader pools are unchanged.
func WithScanWrites(ctx context.Context) context.Context {
	return context.WithValue(ctx, scanWritesKey{}, true)
}

type scanWritesKey struct{}

func openScanOrWritableSQL(ctx context.Context, dsn, domain string) (*sql.DB, error) {
	if ctx.Value(scanWritesKey{}) != true || !strings.Contains(dsn, "busy_timeout(5000)") {
		return openWritableSQL(dsn, domain)
	}
	// Start every physical connection at zero, including replacement
	// connections. SQLite's builtin busy sleep ignores sqlite3_interrupt.
	dsn = strings.Replace(dsn, "busy_timeout(5000)", "busy_timeout(0)", 1)
	if !perftrace.Enabled() {
		domain = ""
	}
	return openConfiguredSQL(dsn, domain, true)
}

// Retry only plain SQLITE_BUSY on one statement, never a script, a stale
// snapshot or a transaction commit. The original five seconds now elapse in
// Go, including when a writer reservation explicitly sets busy_timeout=0.
func scanWait[T any](ctx context.Context, operation func() (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	deadline := time.Now().Add(5 * time.Second)
	value, err := operation()
	if err == nil {
		return value, nil
	}
	for {
		var coded interface{ Code() int }
		if !errors.As(err, &coded) || coded.Code() != 5 || time.Until(deadline) <= 0 {
			return value, err
		}
		timer := time.NewTimer(min(10*time.Millisecond, time.Until(deadline)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return zero, ctx.Err()
		case <-timer.C:
		}
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		value, err = operation()
		if err == nil {
			return value, nil
		}
	}
}

type scanConn struct{ sqliteDriverConn }

func singleScanStatement(query string) bool {
	if strings.Contains(strings.TrimSuffix(strings.TrimSpace(query), ";"), ";") {
		return false
	}
	// BEGIN IMMEDIATE is itself writer admission (e.g. classification).
	switch statementControl(query) {
	case controlCommit, controlRollback:
		return false
	}
	return true
}

func (c scanConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if !singleScanStatement(query) {
		return c.sqliteDriverConn.ExecContext(ctx, query, args)
	}
	return scanWait(ctx, func() (driver.Result, error) {
		return c.sqliteDriverConn.ExecContext(ctx, query, args)
	})
}

func (c scanConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if !singleScanStatement(query) {
		return c.sqliteDriverConn.QueryContext(ctx, query, args)
	}
	return scanWait(ctx, func() (driver.Rows, error) {
		return c.sqliteDriverConn.QueryContext(ctx, query, args)
	})
}

func (c scanConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	stmt, err := c.sqliteDriverConn.PrepareContext(ctx, query)
	if err != nil || !singleScanStatement(query) {
		return stmt, err
	}
	if prepared, ok := stmt.(scanStatement); ok {
		return scanStmt{prepared}, nil
	}
	return stmt, nil
}

// Preserve context-aware queries on prepared statements as well.
type scanStatement interface {
	driver.Stmt
	driver.StmtExecContext
	driver.StmtQueryContext
}

type scanStmt struct{ scanStatement }

func (s scanStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	return scanWait(ctx, func() (driver.Result, error) { return s.scanStatement.ExecContext(ctx, args) })
}

func openStoreSQL(dsn, domain string) (*sql.DB, error) {
	return openConfiguredSQL(dsn, domain, false)
}

func openConfiguredSQL(dsn, domain string, scan bool) (*sql.DB, error) {
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme != "file" || u.Path == "" {
		return sql.Open("sqlite", dsn)
	}
	base, err := registeredSQLiteDriver()
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(storeConnector{dsn: dsn, path: u.Path, base: base, domain: domain, scan: scan}), nil
}

type storeConnector struct {
	dsn    string
	path   string
	base   driver.Driver
	domain string
	scan   bool
}

func (c storeConnector) Connect(ctx context.Context) (driver.Conn, error) {
	var conn driver.Conn
	var err error
	if c.scan {
		conn, err = scanWait(ctx, func() (driver.Conn, error) { return openProofConn(c.base, c.dsn, c.path) })
		if proof, ok := conn.(*proofConn); ok {
			proof.sqliteDriverConn = scanConn{proof.sqliteDriverConn}
		}
	} else {
		conn, err = openProofConn(c.base, c.dsn, c.path)
	}
	if err != nil || c.domain == "" {
		return conn, err
	}
	traced := &tracedConn{Conn: conn, domain: c.domain}
	if hooks, ok := conn.(sqlite.HookRegisterer); ok {
		return &tracedHookConn{tracedConn: traced, HookRegisterer: hooks}, nil
	}
	return traced, nil
}

func (c storeConnector) Driver() driver.Driver { return c.base }

type tracedHookConn struct {
	*tracedConn
	sqlite.HookRegisterer
}

// tracedConn forwards every optional interface the SQLite driver implements,
// so database/sql takes the same code paths as without tracing.
type tracedConn struct {
	driver.Conn
	domain string
	mu     sync.Mutex
	// open is the explicit transaction in progress on this connection.
	open func(error)
}

func (c *tracedConn) begin(skip int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.open == nil {
		c.open = perftrace.Tx(c.domain, callerLabel(skip+1))
	}
}

func (c *tracedConn) end(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.open != nil {
		c.open(err)
		c.open = nil
	}
}

func (c *tracedConn) inTx() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.open != nil
}

func (c *tracedConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	beginner, ok := c.Conn.(driver.ConnBeginTx)
	if !ok {
		return nil, errors.New("store: SQLite driver lacks BeginTx")
	}
	c.begin(2)
	tx, err := beginner.BeginTx(ctx, opts)
	if err != nil {
		c.end(err)
		return nil, err
	}
	return &tracedTx{Tx: tx, conn: c}, nil
}

func (c *tracedConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	execer, ok := c.Conn.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	switch statementControl(query) {
	case controlBegin:
		c.begin(2)
		result, err := execer.ExecContext(ctx, query, args)
		if err != nil {
			c.end(err)
		}
		return result, err
	case controlCommit, controlRollback:
		result, err := execer.ExecContext(ctx, query, args)
		recorded := err
		if statementControl(query) == controlRollback && err == nil {
			recorded = errRolledBack
		}
		c.end(recorded)
		return result, err
	}
	if c.inTx() {
		return execer.ExecContext(ctx, query, args)
	}
	// An Exec outside a transaction is its own autocommit write transaction.
	done := perftrace.Tx(c.domain, callerLabel(2))
	result, err := execer.ExecContext(ctx, query, args)
	done(err)
	return result, err
}

var errRolledBack = errors.New("rolled back")

func (c *tracedConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if queryer, ok := c.Conn.(driver.QueryerContext); ok {
		return queryer.QueryContext(ctx, query, args)
	}
	return nil, driver.ErrSkip
}

func (c *tracedConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	if preparer, ok := c.Conn.(driver.ConnPrepareContext); ok {
		return preparer.PrepareContext(ctx, query)
	}
	return c.Conn.Prepare(query)
}

func (c *tracedConn) Ping(ctx context.Context) error {
	if pinger, ok := c.Conn.(driver.Pinger); ok {
		return pinger.Ping(ctx)
	}
	return nil
}

func (c *tracedConn) ResetSession(ctx context.Context) error {
	if resetter, ok := c.Conn.(driver.SessionResetter); ok {
		return resetter.ResetSession(ctx)
	}
	return nil
}

func (c *tracedConn) IsValid() bool {
	if validator, ok := c.Conn.(driver.Validator); ok {
		return validator.IsValid()
	}
	return true
}

func (c *tracedConn) CheckNamedValue(value *driver.NamedValue) error {
	if checker, ok := c.Conn.(driver.NamedValueChecker); ok {
		return checker.CheckNamedValue(value)
	}
	return driver.ErrSkip
}

func (c *tracedConn) Close() error {
	// A connection closed mid-transaction never committed.
	c.end(errRolledBack)
	return c.Conn.Close()
}

type tracedTx struct {
	driver.Tx
	conn *tracedConn
}

func (t *tracedTx) Commit() error {
	err := t.Tx.Commit()
	t.conn.end(err)
	return err
}

func (t *tracedTx) Rollback() error {
	err := t.Tx.Rollback()
	recorded := err
	if err == nil {
		recorded = errRolledBack
	}
	t.conn.end(recorded)
	return err
}

type control int

const (
	controlNone control = iota
	controlBegin
	controlCommit
	controlRollback
)

func statementControl(query string) control {
	fields := strings.Fields(query)
	if len(fields) == 0 {
		return controlNone
	}
	switch strings.ToUpper(strings.TrimSuffix(fields[0], ";")) {
	case "BEGIN":
		return controlBegin
	case "COMMIT", "END":
		return controlCommit
	case "ROLLBACK":
		// ROLLBACK TO <savepoint> keeps the transaction open.
		if len(fields) > 1 && strings.EqualFold(fields[1], "TO") {
			return controlNone
		}
		return controlRollback
	}
	return controlNone
}

const modulePrefix = "github.com/kitdine/agent-deck/internal/"

// callerLabel names the first caller outside database/sql and this file as a
// lowercase identifier, e.g. usage_service_scanfilemode.
func callerLabel(skip int) string {
	pcs := make([]uintptr, 24)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(skip+1, pcs)])
	for {
		frame, more := frames.Next()
		name := frame.Function
		if name != "" && !strings.HasPrefix(name, "database/sql") && !strings.Contains(name, "store.(*traced") &&
			!strings.HasPrefix(name, "modernc.org/") {
			return identifierLabel(strings.TrimPrefix(name, modulePrefix))
		}
		if !more {
			return "unknown"
		}
	}
}

func identifierLabel(name string) string {
	var b strings.Builder
	underscore := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if b.Len() == 0 && r >= '0' && r <= '9' {
				b.WriteByte('f')
			}
			b.WriteRune(r)
			underscore = false
		} else if b.Len() > 0 && !underscore {
			b.WriteByte('_')
			underscore = true
		}
	}
	label := strings.TrimSuffix(b.String(), "_")
	if len(label) > 48 {
		label = strings.TrimSuffix(label[len(label)-48:], "_")
		label = strings.TrimLeft(label, "_0123456789")
	}
	if label == "" {
		return "unknown"
	}
	return label
}
