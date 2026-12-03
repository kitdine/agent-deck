package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"modernc.org/sqlite"
)

// settleDriver observes a real read of the settlement transaction and runs an
// independent write at that read-to-write window. No production hooks are used.
type settleDriver struct {
	match     string
	afterRead func()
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
}

func (c *settleConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.Conn.(driver.QueryerContext).QueryContext(ctx, q, args)
	if err == nil && c.owner.afterRead != nil && strings.Contains(q, c.owner.match) {
		return &settleRows{Rows: rows, after: c.owner.afterRead}, nil
	}
	return rows, err
}

func (c *settleConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, q, args)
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

func TestSettleTelemetryReservesWriterBeforeReading(t *testing.T) {
	ctx := context.Background()
	d := &settleDriver{match: "SELECT max(i.captured_at) FROM inventory_runs"}
	settler, base, path := openSettleFixture(t, d)
	external, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer external.Close()
	attempted := 0
	var writerErr error
	d.afterRead = func() {
		attempted++
		_, writerErr = external.ExecContext(ctx, "INSERT INTO external_writer VALUES(1)")
	}
	if _, err = settler.SettleTelemetry(ctx, time.Now(), time.Minute); err != nil {
		t.Fatalf("settle during external write: %v (writer: %v)", err, writerErr)
	}
	if attempted != 1 {
		t.Fatalf("attempts=%d", attempted)
	}
	var busy *sqlite.Error
	if !errors.As(writerErr, &busy) || busy.Code() != 5 {
		t.Fatalf("external writer error = %v, want SQLITE_BUSY while settlement holds the writer", writerErr)
	}
	if _, err = external.ExecContext(ctx, "INSERT INTO external_writer VALUES(2)"); err != nil {
		t.Fatalf("writer retained after settlement: %v", err)
	}
	var rows int
	if err = base.QueryRowContext(ctx, "SELECT count(*) FROM external_writer").Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("external rows=%d err=%v", rows, err)
	}
}

func TestSettleTelemetryCancelsWriterWaitAndRestoresTimeout(t *testing.T) {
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
	_, err = settler.SettleTelemetry(ctx, time.Now(), time.Minute)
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
	if _, err = settler.SettleTelemetry(context.Background(), time.Now(), time.Minute); err != nil {
		t.Fatalf("settle after writer released: %v", err)
	}
}
