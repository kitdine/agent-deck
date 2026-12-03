package session

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Observe real contention at the SQLite call boundary. Release or cancel
// after the first BUSY, independent of scan scheduling and CPU speed.
type sessionBusyConnector struct {
	driver driver.Driver
	dsn    string
	onBusy func()
}

func (c sessionBusyConnector) Driver() driver.Driver { return c.driver }

func (c sessionBusyConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.driver.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return sessionBusyConn{Conn: conn, onBusy: c.onBusy}, nil
}

type sessionBusyConn struct {
	driver.Conn
	onBusy func()
}

func (c sessionBusyConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	return c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
}

func (c sessionBusyConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
}

func (c sessionBusyConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	result, err := c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_BUSY {
		c.onBusy()
	}
	return result, err
}

func openSessionBusyProbe(t *testing.T, base *sql.DB, state string, budget int, onBusy func()) *sql.DB {
	t.Helper()
	db := sql.OpenDB(sessionBusyConnector{
		driver: base.Driver(),
		dsn:    fmt.Sprintf("%s?_pragma=busy_timeout(%d)&_pragma=foreign_keys(1)", filepath.Join(state, "sessions.sqlite3"), budget),
		onBusy: onBusy,
	})
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func TestSessionPublicationWriterContention(t *testing.T) {
	for _, mode := range []string{"short", "persistent", "canceled", "vanished"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			root := t.TempDir()
			state, home := filepath.Join(root, "state"), filepath.Join(root, "home")
			base, err := store.OpenSessions(ctx, state)
			if err != nil {
				t.Fatal(err)
			}
			defer base.Close()
			path := func(name string) string {
				return filepath.Join(home, ".codex", "sessions", name+".jsonl")
			}
			source := func(name string) {
				writeSessionSource(t, path(name),
					fmt.Sprintf(`{"type":"session_meta","payload":{"session_id":%q}}`, name),
					fmt.Sprintf(`{"type":"visible_user_prompt","payload":{"text":%q}}`, name))
			}
			scalar := func(db *sql.DB, query string, args ...any) int64 {
				t.Helper()
				var got int64
				if err := db.QueryRow(query, args...).Scan(&got); err != nil {
					t.Fatal(err)
				}
				return got
			}
			source("committed")
			if _, err = Scan(ctx, base.DB, home); err != nil {
				t.Fatal(err)
			}
			prior := scalar(base.DB, "SELECT cursor FROM session_sources WHERE source_path=?", path("committed"))
			source("pending")

			holder, err := base.DB.BeginTx(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer holder.Rollback()
			if _, err = holder.Exec("INSERT INTO session_exclusions(kind,value) VALUES('session','external-writer')"); err != nil {
				t.Fatal(err)
			}
			busyCount := 0
			var releaseErr error
			budget := 100
			if mode == "canceled" {
				budget = 5000
			}
			db := openSessionBusyProbe(t, base.DB, state, budget, func() {
				busyCount++
				if busyCount != 1 {
					return
				}
				switch mode {
				case "short":
					releaseErr = holder.Commit()
				case "canceled":
					cancel()
				case "vanished":
					releaseErr = errors.Join(os.Remove(path("pending")), holder.Commit())
				}
			})
			started := time.Now()
			_, scanErr := ScanWithOptions(ctx, db, home, ScanOptions{Batch: true})
			elapsed := time.Since(started)
			var sqliteErr *sqlite.Error
			if releaseErr != nil || busyCount == 0 {
				t.Fatalf("contention probe busy=%d, release=%v, scan=%v", busyCount, releaseErr, scanErr)
			}
			t.Logf("scan err=%v, BUSY attempts=%d, elapsed=%v", scanErr, busyCount, elapsed)
			switch mode {
			case "short":
				if scanErr != nil {
					t.Fatalf("released writer should allow publication: %v", scanErr)
				}
			case "persistent":
				if !errors.As(scanErr, &sqliteErr) || sqliteErr.Code() != sqlite3.SQLITE_BUSY || elapsed < time.Duration(budget)*time.Millisecond || elapsed >= time.Second {
					t.Fatalf("expected bounded retries ending in SQLITE_BUSY(5): %v", scanErr)
				}
			case "canceled":
				if !errors.Is(scanErr, context.Canceled) || elapsed >= time.Second {
					t.Fatalf("canceled writer wait returned %v after %v", scanErr, elapsed)
				}
			case "vanished":
				if !errors.Is(scanErr, fs.ErrNotExist) || !ingest.IsSourceReadError(scanErr) || errors.As(scanErr, &sqliteErr) {
					t.Fatalf("vanished source after writer wait returned %v", scanErr)
				}
			}
			if timeout := scalar(db, "PRAGMA busy_timeout"); timeout != int64(budget) {
				t.Fatalf("connection timeout=%d, want %d", timeout, budget)
			}
			if mode != "short" {
				if got := scalar(db, "SELECT COUNT(*) FROM session_sources WHERE source_path=?", path("pending")); got != 0 {
					t.Fatalf("unfinished source has %d checkpoints", got)
				}
				if got := scalar(db, "SELECT COUNT(*) FROM session_documents WHERE source_path=?", path("pending")); got != 0 {
					t.Fatalf("unfinished source has %d documents", got)
				}
				if mode == "vanished" {
					source("pending")
				} else if err = holder.Rollback(); err != nil {
					t.Fatal(err)
				}
				if _, err = Scan(context.Background(), db, home); err != nil {
					t.Fatalf("resume after releasing writer: %v", err)
				}
			}
			if got := scalar(db, "SELECT cursor FROM session_sources WHERE source_path=?", path("committed")); got != prior || prior <= 0 {
				t.Fatalf("committed cursor changed from %d to %d", prior, got)
			}
			if got := scalar(db, "SELECT cursor FROM session_sources WHERE source_path=?", path("pending")); got <= 0 {
				t.Fatalf("pending cursor did not commit: %d", got)
			}
			for _, name := range []string{"committed", "pending"} {
				if got := scalar(db, "SELECT COUNT(*) FROM session_documents WHERE source_path=?", path(name)); got != 1 {
					t.Fatalf("source %q has %d documents, want 1", name, got)
				}
			}
		})
	}
}

func TestSessionUnchangedCoverageWriterContention(t *testing.T) {
	for _, mode := range []string{"short", "persistent", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			state, home := t.TempDir(), t.TempDir()
			path := filepath.Join(home, ".codex", "sessions", "unchanged.jsonl")
			writeSessionSource(t, path,
				`{"type":"session_meta","payload":{"session_id":"unchanged"}}`,
				`{"type":"visible_user_prompt","payload":{"text":"unchanged content"}}`)
			index, err := store.OpenSessions(ctx, state)
			if err != nil {
				t.Fatal(err)
			}
			defer index.Close()
			if _, err = Scan(ctx, index.DB, home); err != nil {
				t.Fatal(err)
			}
			sources, err := ingest.Discover(home)
			if err != nil || len(sources) != 1 {
				t.Fatalf("discovery found %d sources: %v", len(sources), err)
			}
			epoch, err := index.SessionIndexEpoch(ctx)
			if err != nil {
				t.Fatal(err)
			}
			const inventoryID = "unchanged-probe"
			if err = index.AcceptInventory(ctx, inventoryID, epoch, []store.InventorySource{
				{Path: path, Identity: sources[0].Identity, End: sources[0].Size},
			}, time.Now()); err != nil {
				t.Fatal(err)
			}
			original := sessionPipelineRows(t, index)
			holder, err := index.DB.BeginTx(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer holder.Rollback()
			if _, err = holder.Exec("UPDATE session_sources SET cursor=cursor WHERE 0"); err != nil {
				t.Fatal(err)
			}
			budget := 100
			if mode == "canceled" {
				budget = 5000
			}
			busy := 0
			var releaseErr error
			db := openSessionBusyProbe(t, index.DB, state, budget, func() {
				busy++
				if busy == 1 && mode == "short" {
					releaseErr = holder.Commit()
				}
				if busy == 1 && mode == "canceled" {
					cancel()
				}
			})
			options := ScanOptions{PreparedSources: sources, CoverageInventoryID: inventoryID, Batch: true}
			start := time.Now()
			result, scanErr := ScanWithOptions(ctx, db, home, options)
			t.Logf("unchanged coverage: BUSY attempts=%d, err=%v, elapsed=%v", busy, scanErr, time.Since(start))
			if busy == 0 || releaseErr != nil {
				t.Fatalf("expected real writer contention: err=%v release=%v", scanErr, releaseErr)
			}
			if mode != "short" {
				var code *sqlite.Error
				if mode == "persistent" && (!errors.As(scanErr, &code) || code.Code() != sqlite3.SQLITE_BUSY) {
					t.Fatalf("persistent unchanged coverage write returned %v", scanErr)
				}
				if mode == "canceled" && (!errors.Is(scanErr, context.Canceled) || time.Since(start) >= time.Second) {
					t.Fatalf("canceled unchanged coverage write returned %v", scanErr)
				}
				coverage, err := index.ReadSourceCoverage(context.Background())
				if err != nil || coverage.Committed != 0 {
					t.Fatalf("unfinished coverage advanced to %+v: %v", coverage, err)
				}
				if err = holder.Rollback(); err != nil {
					t.Fatal(err)
				}
				result, scanErr = ScanWithOptions(context.Background(), db, home, options)
			}
			if scanErr != nil || result.Skipped != 1 {
				t.Fatalf("unchanged scan result=%+v err=%v", result, scanErr)
			}
			if err = index.FinishInventory(context.Background(), inventoryID, "complete"); err != nil {
				t.Fatal(err)
			}
			coverage, err := index.ReadSourceCoverage(context.Background())
			if err != nil || coverage.Committed != 1 || coverage.State != "complete" {
				t.Fatalf("resumed coverage=%+v err=%v", coverage, err)
			}
			if got := sessionPipelineRows(t, index); !reflect.DeepEqual(got, original) {
				t.Fatalf("unchanged retry modified session index: got %+v want %+v", got, original)
			}
		})
	}
}

func TestSessionFinalizeMissingSourceWriterContention(t *testing.T) {
	for _, mode := range []string{"uncontended", "short", "persistent", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			state, home := t.TempDir(), t.TempDir()
			write := func(name string) string {
				path := filepath.Join(home, ".codex", "sessions", name+".jsonl")
				writeSessionSource(t, path,
					fmt.Sprintf(`{"type":"session_meta","payload":{"session_id":%q}}`, name),
					fmt.Sprintf(`{"type":"visible_user_prompt","payload":{"text":%q}}`, name))
				return path
			}
			index, err := store.OpenSessions(ctx, state)
			if err != nil {
				t.Fatal(err)
			}
			defer index.Close()

			keptPath := write("kept")
			if _, err = Scan(ctx, index.DB, home); err != nil {
				t.Fatal(err)
			}
			kept := sessionPipelineRows(t, index)
			if len(kept.sources) != 1 || len(kept.metadata) != 1 || len(kept.documents) != 1 {
				t.Fatalf("invalid retained-source fixture: %+v", kept)
			}
			missingPath := write("missing")
			if _, err = Scan(ctx, index.DB, home); err != nil {
				t.Fatal(err)
			}
			original := sessionPipelineRows(t, index)
			if len(original.sources) != 2 || len(original.metadata) != 2 || len(original.documents) != 2 {
				t.Fatalf("invalid two-source fixture: %+v", original)
			}
			originalRevision := servingRevision(t, index.DB)
			if err = os.Remove(missingPath); err != nil {
				t.Fatal(err)
			}
			sources, err := ingest.Discover(home)
			if err != nil || len(sources) != 1 || sources[0].Path != keptPath {
				t.Fatalf("discovery did not find exactly the retained source: %v %v", sources, err)
			}

			var holder *sql.Tx
			if mode != "uncontended" {
				holder, err = index.DB.BeginTx(context.Background(), nil)
				if err != nil {
					t.Fatal(err)
				}
				defer holder.Rollback()
				if _, err = holder.Exec("UPDATE session_sources SET cursor=cursor WHERE 0"); err != nil {
					t.Fatal(err)
				}
			}
			budget := 100
			if mode == "canceled" {
				budget = 5000
			}
			var releaseErr error
			busy := 0
			db := openSessionBusyProbe(t, index.DB, state, budget, func() {
				busy++
				if busy != 1 {
					return
				}
				switch mode {
				case "short":
					releaseErr = holder.Commit()
				case "canceled":
					cancel()
				}
			})
			start := time.Now()
			finalizeErr := FinalizeInventory(ctx, db, home, sources)
			elapsed := time.Since(start)
			t.Logf("missing source cleanup: BUSY attempts=%d, err=%v, elapsed=%v", busy, finalizeErr, elapsed)
			if releaseErr != nil || (busy != 0) != (holder != nil) {
				t.Fatalf("unexpected contention count=%d, external release=%v", busy, releaseErr)
			}
			switch mode {
			case "uncontended", "short":
				if finalizeErr != nil {
					t.Fatalf("cleanup should complete: %v", finalizeErr)
				}
			case "persistent":
				var code *sqlite.Error
				if !errors.As(finalizeErr, &code) || code.Code() != sqlite3.SQLITE_BUSY || elapsed < time.Duration(budget)*time.Millisecond {
					t.Fatalf("expected bounded SQLITE_BUSY(5), got %v after %v", finalizeErr, elapsed)
				}
			case "canceled":
				if !errors.Is(finalizeErr, context.Canceled) || elapsed >= time.Second {
					t.Fatalf("canceled cleanup returned %v after %v", finalizeErr, elapsed)
				}
			}
			if finalizeErr != nil {
				if got := sessionPipelineRows(t, index); !reflect.DeepEqual(got, original) || servingRevision(t, index.DB) != originalRevision {
					t.Fatalf("failed cleanup changed indexed rows, cursors or revision: %+v", got)
				}
				if err = holder.Rollback(); err != nil {
					t.Fatal(err)
				}
				if err = FinalizeInventory(context.Background(), db, home, sources); err != nil {
					t.Fatalf("cleanup retry after writer release: %v", err)
				}
			}
			if got := sessionPipelineRows(t, index); !reflect.DeepEqual(got, kept) {
				t.Fatalf("cleanup changed retained rows or left missing-source rows: %+v", got)
			}
			settledRevision := servingRevision(t, index.DB)
			if settledRevision <= originalRevision {
				t.Fatal("removal did not advance the serving revision")
			}
			if err = FinalizeInventory(context.Background(), db, home, sources); err != nil {
				t.Fatal(err)
			}
			if after := servingRevision(t, index.DB); after != settledRevision {
				t.Fatalf("repeated cleanup changed the revision: %d -> %d", settledRevision, after)
			}
		})
	}
}

func TestSessionScanKeepsPlanMismatchDistinct(t *testing.T) {
	ctx := context.Background()
	root, home := t.TempDir(), t.TempDir()
	path := filepath.Join(home, ".codex", "sessions", "absent-from-plan.jsonl")
	writeSessionSource(t, path, `{"type":"session_meta","payload":{"session_id":"synthetic"}}`)
	index, err := store.OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	coordinator := ingest.NewCoordinator(nil, ingest.Options{RequirePlans: true})
	defer coordinator.Close()
	_, err = ScanWithOptions(ctx, index.DB, home, ScanOptions{Batch: true, Coordinator: coordinator})
	var sqliteErr *sqlite.Error
	if !errors.Is(err, ingest.ErrPlanMismatch) || ingest.IsSourceReadError(err) || errors.As(err, &sqliteErr) {
		t.Fatalf("source missing from plan returned %v", err)
	}
}
