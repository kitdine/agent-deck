package quota

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kitdine/agent-deck/internal/perftrace"
	"github.com/kitdine/agent-deck/internal/store"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Tap the normal database/sql path immediately around the stock driver's
// execution. The holder uses a separate, unwrapped connection to the same WAL.
type refreshTestExec func(context.Context, driver.ExecerContext, string, []driver.NamedValue) (driver.Result, error)
type refreshTestConnector struct {
	d     driver.Driver
	path  string
	exec  refreshTestExec
	plain bool
}

func (c refreshTestConnector) Driver() driver.Driver { return c.d }
func (c refreshTestConnector) Connect(context.Context) (driver.Conn, error) {
	dc, err := c.d.Open(c.path)
	if err != nil {
		return nil, err
	}
	if c.plain {
		return &refreshPlainConn{dc.(refreshSQLiteConn), c.exec}, nil
	}
	return &refreshTestConn{refreshSQLiteConn: dc.(refreshSQLiteConn), exec: c.exec}, nil
}

type refreshSQLiteConn interface {
	driver.Conn
	driver.ExecerContext
	driver.QueryerContext
}
type refreshTestConn struct {
	refreshSQLiteConn
	exec refreshTestExec
	// commit wraps the commit callback the writer registers, so a test can
	// act inside SQLite's COMMIT.
	commit func(writer func() int32) int32
}

// The stock connection's hook registration stays reachable through the tap.
func (c *refreshTestConn) RegisterPreUpdateHook(fn sqlite.PreUpdateHookFn) {
	c.refreshSQLiteConn.(sqlite.HookRegisterer).RegisterPreUpdateHook(fn)
}
func (c *refreshTestConn) RegisterRollbackHook(fn sqlite.RollbackHookFn) {
	c.refreshSQLiteConn.(sqlite.HookRegisterer).RegisterRollbackHook(fn)
}
func (c *refreshTestConn) RegisterCommitHook(fn sqlite.CommitHookFn) {
	if writer := fn; writer != nil && c.commit != nil {
		fn = func() int32 { return c.commit(writer) }
	}
	c.refreshSQLiteConn.(sqlite.HookRegisterer).RegisterCommitHook(fn)
}

// refreshPlainConn is the same tap as any other driver wrapper would be: it
// does not pass the hook registration on.
type refreshPlainConn struct {
	refreshSQLiteConn
	exec refreshTestExec
}

func (c *refreshPlainConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	return c.exec(ctx, c.refreshSQLiteConn, q, args)
}

// refreshInsideCommit runs inside every COMMIT on the fixture's single target
// connection, around the writer's own callback where the tap passes one on.
func refreshInsideCommit(t *testing.T, s *Store, inside func(writer func() int32) int32) {
	t.Helper()
	conn, err := s.db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.Raw(func(dc any) error {
		if plain, ok := dc.(*refreshPlainConn); ok {
			plain.refreshSQLiteConn.(sqlite.HookRegisterer).RegisterCommitHook(func() int32 {
				return inside(func() int32 { return 0 })
			})
			return nil
		}
		dc.(*refreshTestConn).commit = inside
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func (c *refreshTestConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	return c.exec(ctx, c.refreshSQLiteConn, q, args)
}

type refreshTestDB interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func refreshTestSQL(t *testing.T, db refreshTestDB, q string) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), q); err != nil {
		t.Fatal(q, err)
	}
}
func refreshWriterFixture(t *testing.T, exec refreshTestExec) (*Store, *sql.Conn) {
	t.Helper()
	return refreshWriterFixtureFor(t, exec, false)
}

func refreshWriterFixtureFor(t *testing.T, exec refreshTestExec, plain bool) (*Store, *sql.Conn) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "quota.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	holder, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { holder.Close() })
	refreshTestSQL(t, holder, "PRAGMA journal_mode=WAL")
	// Match the original read-pin proposal so the liveness regression can be
	// run against exactly the same schema, with no missing-table shortcut.
	refreshTestSQL(t, holder, "CREATE TABLE quota_cycle(singleton INTEGER PRIMARY KEY, seq INTEGER)")
	refreshTestSQL(t, holder, "INSERT INTO quota_cycle VALUES (1,0)")
	target := sql.OpenDB(refreshTestConnector{db.Driver(), path, exec, plain})
	t.Cleanup(func() { target.Close() })
	target.SetMaxOpenConns(1)
	refreshTestSQL(t, target, "PRAGMA busy_timeout=731")
	refreshTestSQL(t, target, "CREATE TEMP TABLE connection_marker(n INTEGER)")
	return NewStore(target), holder
}

func checkRefreshReuse(t *testing.T, s *Store, rows int) {
	t.Helper()
	var busy, n int
	if err := s.db.QueryRow("PRAGMA busy_timeout").Scan(&busy); err != nil || busy != 731 {
		t.Fatal("restored timeout", busy, err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM connection_marker").Scan(&n); err != nil || n != rows {
		t.Fatal("same physical connection", n, err)
	}
	refreshTestSQL(t, s.db, "BEGIN IMMEDIATE")
	refreshTestSQL(t, s.db, "ROLLBACK")
}

func TestRefreshWriteShortRelease(t *testing.T) {
	for _, tc := range []struct{ release, parent time.Duration }{
		{0, 3 * time.Second}, {20 * time.Millisecond, 3 * time.Second}, {100 * time.Millisecond, 3 * time.Second},
		{400 * time.Millisecond, 3 * time.Second}, {40 * time.Millisecond, 150 * time.Millisecond},
	} {
		t.Run(tc.release.String(), func(t *testing.T) {
			var holder *sql.Conn
			var released chan error
			begins := 0
			exec := func(ctx context.Context, dc driver.ExecerContext, q string, args []driver.NamedValue) (driver.Result, error) {
				r, err := dc.ExecContext(ctx, q, args)
				if q == "BEGIN IMMEDIATE" {
					begins++
					if begins == 1 && tc.release > 0 {
						var native *sqlite.Error
						if !errors.As(err, &native) || native.Code()&255 != sqlite3.SQLITE_BUSY {
							t.Fatalf("first BEGIN: %v", err)
						}
						released = make(chan error, 1)
						time.AfterFunc(tc.release, func() {
							_, e := holder.ExecContext(context.Background(), "ROLLBACK")
							released <- e
						})
					}
				}
				return r, err
			}
			s, h := refreshWriterFixture(t, exec)
			holder = h
			if tc.release > 0 {
				refreshTestSQL(t, holder, "BEGIN IMMEDIATE")
			}
			ctx, cancel := context.WithTimeout(context.Background(), tc.parent)
			defer cancel()
			bodies := 0
			start := time.Now()
			out, err := s.refreshWrite(ctx, func(ctx context.Context, conn *sql.Conn) (bool, error) {
				bodies++
				var busy int
				if e := conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busy); e != nil || busy != 0 {
					return false, fmt.Errorf("busy_timeout=%d: %v", busy, e)
				}
				_, e := conn.ExecContext(ctx, "INSERT INTO connection_marker VALUES(1)")
				return true, e
			})
			elapsed := time.Since(start)
			if released != nil {
				if e := <-released; e != nil {
					t.Fatal(e)
				}
			}
			t.Logf("release=%v return_after_cleanup=%v BEGINs=%d bodies=%d", tc.release, elapsed, begins, bodies)
			if err != nil || out != WriteCommitted || bodies != 1 || (tc.release > 0 && begins < 2) || (tc.release == 0 && begins != 1) {
				t.Fatal(out, err, begins, bodies)
			}
			checkRefreshReuse(t, s, 1)
		})
	}
}

// Deadline notification may lag the monotonic deadline. The parent retains
// explicit cancellation while synctest controls the monotonic clock.
type refreshDeadline struct {
	context.Context
	cutoff time.Time
}

func (p refreshDeadline) Deadline() (time.Time, bool) { return p.cutoff, true }

func TestRefreshWriteCutoff(t *testing.T) {
	for _, mode := range []string{"wake-at-cutoff", "acquired-late", "busy-then-acquired-late", "cancel-after-busy", "masked-acquisition"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				base, cancel := context.WithCancel(context.Background())
				defer cancel()
				parent := refreshDeadline{base, time.Now().Add(20 * time.Millisecond)}
				var holder *sql.Conn
				var busy error
				var begins, rollbacks, bodies int
				var events []string
				armed := false
				exec := func(ctx context.Context, dc driver.ExecerContext, q string, args []driver.NamedValue) (driver.Result, error) {
					if !armed {
						return dc.ExecContext(ctx, q, args)
					}
					if q == "BEGIN IMMEDIATE" {
						begins++
						if !time.Now().Before(parent.cutoff) {
							t.Fatalf("authorized BEGIN at %v past cutoff", time.Since(parent.cutoff))
						}
					}
					r, err := dc.ExecContext(ctx, q, args)
					events = append(events, q)
					switch q {
					case "BEGIN IMMEDIATE":
						if err != nil {
							var native *sqlite.Error
							if !errors.As(err, &native) || native.Code()&255 != sqlite3.SQLITE_BUSY {
								t.Fatal(err)
							}
							busy = err
							switch mode {
							case "busy-then-acquired-late":
								refreshTestSQL(t, holder, "ROLLBACK")
							case "cancel-after-busy":
								time.AfterFunc(time.Millisecond, cancel)
							}
						} else if mode == "masked-acquisition" {
							cancel()
							return nil, ctx.Err()
						} else {
							time.Sleep(time.Until(parent.cutoff) + time.Millisecond)
						}
					case "ROLLBACK":
						rollbacks++
					}
					return r, err
				}
				s, h := refreshWriterFixture(t, exec)
				holder = h
				held := mode == "wake-at-cutoff" || mode == "cancel-after-busy" || mode == "busy-then-acquired-late"
				if held {
					refreshTestSQL(t, holder, "BEGIN IMMEDIATE")
				}
				armed = true
				out, err := s.refreshWrite(parent, func(context.Context, *sql.Conn) (bool, error) { bodies++; return true, nil })
				armed = false
				wantErr := error(context.DeadlineExceeded)
				wantRollback := 1
				switch mode {
				case "wake-at-cutoff":
					wantErr = busy
					wantRollback = 0
				case "busy-then-acquired-late":
					wantErr = busy
				case "cancel-after-busy":
					wantErr = context.Canceled
					wantRollback = 0
				case "masked-acquisition":
					wantErr = context.Canceled
				}
				if held && mode != "busy-then-acquired-late" {
					refreshTestSQL(t, holder, "ROLLBACK")
				}
				if begins == 0 || out != WriteUnresolved || bodies != 0 || wantErr == nil || err != wantErr || rollbacks != wantRollback {
					t.Fatal(out, err, wantErr, begins, bodies, rollbacks, events)
				}
				if mode == "cancel-after-busy" && begins != 1 {
					t.Fatal("retried explicit cancellation", begins)
				}
				if mode == "wake-at-cutoff" && begins < 2 {
					t.Fatal("skipped bounded retries", begins)
				}
				if events[len(events)-1] != "PRAGMA busy_timeout=731" || (wantRollback == 1 && events[len(events)-2] != "ROLLBACK") {
					t.Fatal("cleanup order", events)
				}
				checkRefreshReuse(t, s, 0)
			})
		})
	}
}

func TestRefreshSQLiteBusyIdentitySkipsUsage(t *testing.T) {
	ctx, r, lock := refreshFixture(t)
	holder, err := r.core.DB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	defer holder.ExecContext(ctx, "ROLLBACK")
	var identity, usage int
	s := Scheduler{Store: r.store, Interval: time.Minute, ProbeClaudeIdentity: func(context.Context, string) IdentityObservation {
		identity++
		refreshTestSQL(t, holder, "BEGIN IMMEDIATE")
		return IdentityObservation{State: IdentitySignedOut}
	}, ProbeClaudeProse: func(context.Context, time.Time, time.Duration) (ClaudeProseResult, error) {
		usage++
		return ClaudeProseResult{}, errors.New("unexpected usage")
	}}
	cycle, guard, err := s.RunRefresh(ctx, r, lock, TriggerManual, map[Client]Reason{ClientClaude: ""})
	var n int
	if dbErr := r.core.DB.QueryRow("SELECT count(*) FROM quota_identities").Scan(&n); dbErr != nil {
		t.Fatal(dbErr)
	}
	if err != nil || cycle.seq == 0 || guard != nil || identity != 1 || usage != 0 || n != 0 {
		t.Fatalf("cycle=%d guard=%v identity=%d usage=%d rows=%d err=%v", cycle.seq, guard != nil, identity, usage, n, err)
	}
}

func TestRefreshWriteOnlyRetriesBusyAtBegin(t *testing.T) {
	for _, stage := range []string{"begin-nonbusy", "body-busy", "commit-busy"} {
		t.Run(stage, func(t *testing.T) {
			var holder *sql.Conn
			var nativeErr error
			var begins, bodies int
			armed := true
			exec := func(ctx context.Context, dc driver.ExecerContext, q string, args []driver.NamedValue) (driver.Result, error) {
				if !armed {
					return dc.ExecContext(ctx, q, args)
				}
				switch q {
				case "BEGIN IMMEDIATE":
					begins++
					if stage == "begin-nonbusy" {
						_, nativeErr = dc.ExecContext(ctx, "SELECT missing_column", nil)
						return nil, nativeErr
					}
				case "COMMIT":
					if stage == "commit-busy" {
						// The target still owns the transaction. Let the other
						// SQLite connection supply a genuine BUSY to this seam.
						_, nativeErr = holder.ExecContext(ctx, "BEGIN IMMEDIATE")
						return nil, nativeErr
					}
				}
				return dc.ExecContext(ctx, q, args)
			}
			s, h := refreshWriterFixture(t, exec)
			holder = h
			out, err := s.refreshWrite(context.Background(), func(ctx context.Context, c *sql.Conn) (bool, error) {
				bodies++
				if _, err := c.ExecContext(ctx, "INSERT INTO connection_marker VALUES (1)"); err != nil {
					t.Fatal(err)
				}
				if stage == "body-busy" {
					_, nativeErr = holder.ExecContext(ctx, "BEGIN IMMEDIATE")
					return false, nativeErr
				}
				return true, nil
			})
			code := sqlite3.SQLITE_BUSY
			if stage == "begin-nonbusy" {
				code = sqlite3.SQLITE_ERROR
			}
			var native *sqlite.Error
			if out != WriteUnresolved || !errors.As(err, &native) || native.Code()&255 != code || err != nativeErr || begins != 1 || (stage == "begin-nonbusy" && bodies != 0) || (stage != "begin-nonbusy" && bodies != 1) {
				t.Fatal(out, err, begins, bodies)
			}
			armed = false
			checkRefreshReuse(t, s, 0)
		})
	}
}

func TestQuotaWriteRejectsExpiredMonotonicDeadline(t *testing.T) {
	const insert = "INSERT INTO quota_cycle VALUES (2,0)"
	for _, tc := range []struct {
		name       string
		statement  string
		occurrence int
		wantBegins int
		wantWrites int
	}{
		{"before-begin", "PRAGMA busy_timeout=", 1, 0, 0},
		{"after-begin", "BEGIN IMMEDIATE", 1, 1, 0},
		{"after-write", insert, 1, 1, 1},
		{"before-commit", "PRAGMA busy_timeout=", 2, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				parent := refreshDeadline{context.Background(), time.Now().Add(20 * time.Millisecond)}
				var matches, begins, writes, commits int
				armed := false
				s, holder := refreshWriterFixture(t, func(ctx context.Context, dc driver.ExecerContext, q string, args []driver.NamedValue) (driver.Result, error) {
					if armed {
						switch q {
						case "BEGIN IMMEDIATE":
							begins++
						case "COMMIT":
							commits++
						}
					}
					r, err := dc.ExecContext(ctx, q, args)
					if armed && err == nil && strings.HasPrefix(q, tc.statement) {
						matches++
						if matches == tc.occurrence {
							time.Sleep(time.Until(parent.cutoff) + time.Millisecond)
							if err := ctx.Err(); err != nil {
								t.Fatal("context cancellation must still be pending", err)
							}
						}
					}
					return r, err
				})
				armed = true
				out, err := s.quotaWrite(parent, 200*time.Millisecond, func(ctx context.Context, conn *sql.Conn) (bool, error) {
					writes++
					_, err := conn.ExecContext(ctx, insert)
					return err == nil, err
				})
				armed = false
				if out != WriteUnresolved || !errors.Is(err, context.DeadlineExceeded) || matches != tc.occurrence || begins != tc.wantBegins || writes != tc.wantWrites || commits != 0 {
					t.Fatalf("outcome %v, error %v, matched statements %d, begins %d, writes %d, commits %d", out, err, matches, begins, writes, commits)
				}
				refreshTestSQL(t, holder, "BEGIN IMMEDIATE")
				var rows int
				if err := holder.QueryRowContext(context.Background(), "SELECT count(*) FROM quota_cycle WHERE singleton=2").Scan(&rows); err != nil || rows != 0 {
					t.Fatal("persisted rows after cutoff", rows, err)
				}
				refreshTestSQL(t, holder, "ROLLBACK")
			})
		})
	}
}

// The limit-bound writers share one deadline between the write and its
// cleanup. Remaining budget bounds the rollback wait. An exhausted budget
// discards the connection without another round of waiting.
func TestQuotaWriteCleanupSharesWriteDeadline(t *testing.T) {
	const limit = 200 * time.Millisecond
	for _, tc := range []struct {
		name    string
		spend   time.Duration
		cleanup []string
	}{
		{"remaining", 50 * time.Millisecond, []string{"PRAGMA busy_timeout=150", "ROLLBACK", "PRAGMA busy_timeout=731"}},
		{"exhausted", limit + 50*time.Millisecond, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var events []string
				var wantDeadline time.Time
				armed := false
				checkingCleanup := false
				exec := func(ctx context.Context, dc driver.ExecerContext, q string, args []driver.NamedValue) (driver.Result, error) {
					if armed && checkingCleanup {
						deadline, ok := ctx.Deadline()
						if !ok || !deadline.Equal(wantDeadline) {
							t.Fatalf("cleanup %q deadline %v, want %v", q, deadline, wantDeadline)
						}
					}
					r, err := dc.ExecContext(ctx, q, args)
					if armed {
						events = append(events, q)
					}
					return r, err
				}
				s, holder := refreshWriterFixture(t, exec)
				failure := errors.New("isolated transaction failure")
				armed = true
				start := time.Now()
				wantDeadline = start.Add(limit)
				out, err := s.quotaWrite(context.Background(), limit, func(ctx context.Context, conn *sql.Conn) (bool, error) {
					if _, err := conn.ExecContext(ctx, "INSERT INTO quota_cycle VALUES (2,0)"); err != nil {
						t.Fatal(err)
					}
					events = events[:0]
					checkingCleanup = true
					time.Sleep(tc.spend)
					return false, failure
				})
				armed = false
				if out != WriteUnresolved || err != failure || time.Since(start) != tc.spend {
					t.Fatal(out, err, time.Since(start))
				}
				if fmt.Sprint(events) != fmt.Sprint(tc.cleanup) {
					t.Fatal("cleanup order", events)
				}
				// Either way the uncommitted row is gone and the write lock is free.
				refreshTestSQL(t, holder, "BEGIN IMMEDIATE")
				var rows int
				if err := holder.QueryRowContext(context.Background(), "SELECT count(*) FROM quota_cycle").Scan(&rows); err != nil || rows != 1 {
					t.Fatal("uncommitted rows", rows, err)
				}
				refreshTestSQL(t, holder, "ROLLBACK")
				if tc.cleanup != nil {
					checkRefreshReuse(t, s, 0)
					return
				}
				var n int
				if err := s.db.QueryRow("SELECT count(*) FROM connection_marker").Scan(&n); err == nil {
					t.Fatal("exhausted budget kept the physical connection", n)
				}
			})
		})
	}
}

func TestQuotaWriteCleanupStopsAtMonotonicDeadline(t *testing.T) {
	statements := []string{"PRAGMA busy_timeout=40", "ROLLBACK", "PRAGMA busy_timeout=731"}
	for index, statement := range statements {
		t.Run(statement, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var cutoff time.Time
				var executed []string
				armed := false
				s, holder := refreshWriterFixture(t, func(ctx context.Context, dc driver.ExecerContext, q string, args []driver.NamedValue) (driver.Result, error) {
					r, err := dc.ExecContext(ctx, q, args)
					if armed {
						executed = append(executed, q)
						if err == nil && q == statement {
							time.Sleep(time.Until(cutoff) + time.Millisecond)
							if err := ctx.Err(); err != nil {
								t.Fatal("context cancellation must still be pending", err)
							}
						}
					}
					return r, err
				})
				conn, err := s.db.Conn(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				refreshTestSQL(t, conn, "BEGIN IMMEDIATE")
				refreshTestSQL(t, conn, "INSERT INTO quota_cycle VALUES (2,0)")
				cutoff = time.Now().Add(40 * time.Millisecond)
				armed = true
				cleanupImmediate(refreshDeadline{context.Background(), cutoff}, conn, 731, true, false)
				armed = false
				if want := statements[:index+1]; !slices.Equal(executed, want) {
					t.Fatalf("cleanup statements %q, want %q", executed, want)
				}
				if err := conn.Raw(func(any) error { return nil }); !errors.Is(err, sql.ErrConnDone) {
					t.Fatalf("cleaned connection should be discarded, got %v", err)
				}
				refreshTestSQL(t, holder, "BEGIN IMMEDIATE")
				var rows int
				if err := holder.QueryRowContext(context.Background(), "SELECT count(*) FROM quota_cycle WHERE singleton=2").Scan(&rows); err != nil || rows != 0 {
					t.Fatal("persisted rows after cutoff", rows, err)
				}
				refreshTestSQL(t, holder, "ROLLBACK")
			})
		})
	}
}

// A limit-bound COMMIT dispatched inside the budget reports what SQLite did
// with it. Cancellation that arrives while SQLite is still inside the
// statement neither hides a durable commit nor turns a refusal into one.
func TestQuotaWriteReportsNativeCommitOutcome(t *testing.T) {
	const limit = 40 * time.Millisecond
	for _, tc := range []struct {
		name     string
		late     bool // SQLite's commit callback returns after the cutoff and its cancellation
		veto     int32
		orphan   bool // a deferred foreign key fails at COMMIT
		stall    bool // the cutoff passes after dispatch, before SQLite starts the COMMIT
		plain    bool // the connection offers no commit callbacks
		want     WriteOutcome
		native   int // the driver hides this code when cancellation arrived first
		rows     int
		cleanup  []string
		reusable bool
	}{
		{name: "late-result", late: true, want: WriteCommitted, rows: 1},
		{name: "late-result-unwitnessed", late: true, plain: true, want: WriteUnresolved, rows: 1},
		{name: "late-refusal", late: true, veto: 1, want: WriteUnresolved},
		{name: "late-dispatch", stall: true, want: WriteUnresolved},
		{name: "refusal", veto: 1, want: WriteUnresolved, native: sqlite3.SQLITE_CONSTRAINT_COMMITHOOK,
			cleanup: []string{"PRAGMA busy_timeout=40", "ROLLBACK"}},
		{name: "failed", orphan: true, want: WriteUnresolved, native: sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY,
			cleanup: []string{"PRAGMA busy_timeout=40", "ROLLBACK", "PRAGMA busy_timeout=731"}, reusable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var events []string
				var commits, hooks int
				var writeCtx context.Context
				var cutoff time.Time
				armed := false
				s, holder := refreshWriterFixtureFor(t, func(ctx context.Context, dc driver.ExecerContext, q string, args []driver.NamedValue) (driver.Result, error) {
					if armed && q == "COMMIT" {
						commits++
						if !time.Now().Before(cutoff) {
							t.Fatalf("COMMIT dispatched %v past the cutoff", time.Since(cutoff))
						}
						if tc.stall {
							time.Sleep(time.Until(cutoff) + time.Millisecond)
						}
					}
					r, err := dc.ExecContext(ctx, q, args)
					if armed && commits > 0 && q != "COMMIT" {
						events = append(events, q)
					}
					return r, err
				}, tc.plain)
				refreshTestSQL(t, holder, "CREATE TABLE commit_parent(id INTEGER PRIMARY KEY)")
				refreshTestSQL(t, holder, "CREATE TABLE commit_child(parent INTEGER REFERENCES commit_parent(id) DEFERRABLE INITIALLY DEFERRED)")
				refreshTestSQL(t, s.db, "PRAGMA foreign_keys=ON")
				refreshInsideCommit(t, s, func(writer func() int32) int32 {
					hooks++
					if tc.late {
						time.Sleep(time.Until(cutoff) + time.Millisecond)
						if writeCtx.Err() != context.DeadlineExceeded {
							t.Error("cancellation must be delivered before SQLite returns")
						}
					}
					return writer() | tc.veto
				})
				armed = true
				cutoff = time.Now().Add(limit)
				out, err := s.quotaWrite(context.Background(), limit, func(ctx context.Context, conn *sql.Conn) (bool, error) {
					writeCtx = ctx
					for _, q := range []string{"UPDATE quota_cycle SET seq=seq+1 WHERE singleton=1", "INSERT INTO quota_cycle VALUES (2,0)"} {
						if _, err := conn.ExecContext(ctx, q); err != nil {
							t.Fatal(q, err)
						}
					}
					if tc.orphan {
						if _, err := conn.ExecContext(ctx, "INSERT INTO commit_child VALUES (7)"); err != nil {
							t.Fatal(err)
						}
					}
					return true, nil
				})
				armed = false
				// Another connection takes the write lock at once and sees
				// exactly what SQLite made durable.
				refreshTestSQL(t, holder, "BEGIN IMMEDIATE")
				var rows, seq int
				if err := holder.QueryRowContext(context.Background(), "SELECT (SELECT count(*) FROM quota_cycle WHERE singleton=2), (SELECT seq FROM quota_cycle WHERE singleton=1)").Scan(&rows, &seq); err != nil {
					t.Fatal(err)
				}
				refreshTestSQL(t, holder, "ROLLBACK")
				var native *sqlite.Error
				switch {
				case out != tc.want || rows != tc.rows || seq != tc.rows || commits != 1 || hooks != 1-btoi(tc.orphan || tc.stall):
					t.Fatalf("outcome %v, error %v, durable rows %d, cycle %d, commits %d, hooks %d", out, err, rows, seq, commits, hooks)
				case tc.want == WriteCommitted && err != nil:
					t.Fatal("durable commit reported", err)
				case tc.want != WriteCommitted && tc.native == 0 && err != context.DeadlineExceeded:
					t.Fatal("refusal past the cutoff reported", err)
				case tc.native != 0 && (!errors.As(err, &native) || native.Code() != tc.native):
					t.Fatalf("COMMIT error %v, want native code %d", err, tc.native)
				}
				if (tc.late || tc.stall) != !time.Now().Before(cutoff) {
					t.Fatalf("returned %v from the cutoff", time.Since(cutoff))
				}
				if !slices.Equal(events, tc.cleanup) {
					t.Fatalf("statements after COMMIT %q, want %q", events, tc.cleanup)
				}
				if tc.reusable {
					checkRefreshReuse(t, s, 0)
					return
				}
				var n int
				if err := s.db.QueryRow("SELECT count(*) FROM connection_marker").Scan(&n); err == nil {
					t.Fatal("connection survived without a confirmed clean state", n)
				}
			})
		})
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// SQLite checkpoints as part of a COMMIT that leaves the WAL at its default
// 1000-frame threshold. Inside the budget the bounded writer keeps that
// maintenance. Once the cutoff has passed no checkpoint page reaches the
// database file, while the COMMIT itself still reports its durable result.
func TestQuotaWriteCheckpointStopsAtCutoff(t *testing.T) {
	const limit = 40 * time.Millisecond
	for _, tc := range []struct {
		name string
		late bool
	}{
		{name: "in-budget"},
		{name: "late", late: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var after []string
				var commits int
				var writeCtx context.Context
				var cutoff time.Time
				armed := false
				s, holder := refreshWriterFixture(t, func(ctx context.Context, dc driver.ExecerContext, q string, args []driver.NamedValue) (driver.Result, error) {
					if armed && q == "COMMIT" {
						commits++
					}
					r, err := dc.ExecContext(ctx, q, args)
					if armed && commits > 0 && q != "COMMIT" {
						after = append(after, q)
					}
					return r, err
				})
				var path string
				if err := holder.QueryRowContext(context.Background(), "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path); err != nil {
					t.Fatal(err)
				}
				size := func(suffix string) int64 {
					t.Helper()
					info, err := os.Stat(path + suffix)
					if err != nil {
						t.Fatal(err)
					}
					return info.Size()
				}
				// Another writer leaves more than the threshold in the WAL
				// without checkpointing any of it.
				refreshTestSQL(t, holder, "PRAGMA wal_autocheckpoint=0")
				refreshTestSQL(t, holder, "CREATE TABLE filler(x BLOB)")
				refreshTestSQL(t, holder, "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<1100) INSERT INTO filler SELECT zeroblob(4000) FROM n")
				database := size("")
				if frames := (size("-wal") - 32) / (4096 + 24); frames < 1000 || database > 16*4096 {
					t.Fatalf("fixture left %d WAL frames beside a %d byte database", frames, database)
				}
				refreshInsideCommit(t, s, func(writer func() int32) int32 {
					if tc.late {
						time.Sleep(time.Until(cutoff) + time.Millisecond)
						if writeCtx.Err() != context.DeadlineExceeded {
							t.Error("cancellation must be delivered before SQLite returns")
						}
					}
					return writer()
				})
				armed = true
				cutoff = time.Now().Add(limit)
				out, err := s.quotaWrite(context.Background(), limit, func(ctx context.Context, conn *sql.Conn) (bool, error) {
					writeCtx = ctx
					_, err := conn.ExecContext(ctx, "INSERT INTO quota_cycle VALUES (2,0)")
					return err == nil, err
				})
				armed = false
				written := size("") - database
				if out != WriteCommitted || err != nil || commits != 1 {
					t.Fatalf("outcome %v, error %v, commits %d, checkpoint bytes %d", out, err, commits, written)
				}
				if !tc.late {
					if written < 1000*4096 || !slices.Equal(after, []string{"PRAGMA busy_timeout=731"}) {
						t.Fatalf("in-budget COMMIT checkpointed %d bytes, then ran %q", written, after)
					}
					t.Logf("inside the budget: COMMIT checkpointed %d bytes", written)
					checkRefreshReuse(t, s, 0)
					return
				}
				if written != 0 || len(after) != 0 {
					t.Fatalf("after the cutoff %d checkpoint bytes reached the database and %q ran", written, after)
				}
				var n int
				if err := s.db.QueryRow("SELECT count(*) FROM connection_marker").Scan(&n); err == nil {
					t.Fatal("connection survived a result past the cutoff", n)
				}
				// The row is durable and the pending frames are still there
				// for an ordinary connection to checkpoint.
				refreshTestSQL(t, holder, "BEGIN IMMEDIATE")
				refreshTestSQL(t, holder, "ROLLBACK")
				var rows, busy, frames, moved int
				if err := holder.QueryRowContext(context.Background(), "SELECT count(*) FROM quota_cycle WHERE singleton=2").Scan(&rows); err != nil || rows != 1 {
					t.Fatal("durable rows", rows, err)
				}
				if err := holder.QueryRowContext(context.Background(), "PRAGMA wal_checkpoint(PASSIVE)").Scan(&busy, &frames, &moved); err != nil || frames < 1000 || moved != frames || size("")-database < 1000*4096 {
					t.Fatalf("ordinary checkpoint busy %d, frames %d, moved %d, database grew %d: %v", busy, frames, moved, size("")-database, err)
				}
				t.Logf("after the cutoff: 0 checkpoint bytes, %d frames pending; ordinary checkpoint moved %d", frames, moved)
			})
		})
	}
}

// Both passive capture clients write through a store opened with
// store.OpenExistingCurrent. Both the plain and traced connections must
// supply the native commit witness.
func TestQuotaWriteWitnessesCaptureStoreConnections(t *testing.T) {
	t.Run("plain", verifyCaptureStoreCommitWitness)
	t.Run("traced", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "perf")
		if err := os.Mkdir(out, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(perftrace.EnvOut, out)
		if !perftrace.Start(perftrace.RoleCLI) {
			t.Fatal("tracing did not start")
		}
		t.Cleanup(func() { _ = perftrace.Close() })
		verifyCaptureStoreCommitWitness(t)
	})
}

func verifyCaptureStoreCommitWitness(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	root := t.TempDir()
	created, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := created.Close(); err != nil {
		t.Fatal(err)
	}
	bounded, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	core, err := store.OpenExistingCurrent(bounded, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	for name, s := range map[string]*Store{"antigravity": NewWritableStore(core), "claude": NewStore(core.DB)} {
		for _, end := range []string{"COMMIT", "ROLLBACK"} {
			conn, err := s.db.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			refreshTestSQL(t, conn, "BEGIN IMMEDIATE")
			refreshTestSQL(t, conn, "UPDATE quota_cycle SET seq=seq WHERE singleton=1")
			var witness commitWitness
			if !witness.attach(conn) {
				t.Fatalf("%s capture connection supplies no commit witness", name)
			}
			refreshTestSQL(t, conn, end)
			witness.detach(conn)
			if witness.began != (end == "COMMIT") || witness.undone != (end == "ROLLBACK") {
				t.Fatalf("%s %s witnessed began=%v undone=%v", name, end, witness.began, witness.undone)
			}
			if witness.committed(context.DeadlineExceeded) != (end == "COMMIT") || witness.committed(errors.New("native failure")) {
				t.Fatalf("%s %s outcome misread", name, end)
			}
			// A later transaction on the pooled connection is not witnessed.
			refreshTestSQL(t, conn, "BEGIN IMMEDIATE")
			refreshTestSQL(t, conn, "ROLLBACK")
			if witness.undone != (end == "ROLLBACK") {
				t.Fatalf("%s witness stayed attached after %s", name, end)
			}
			if err := conn.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}
