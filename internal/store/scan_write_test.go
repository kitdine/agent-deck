package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/perftrace"
)

// The contenders own both WAL writers for every negative check. Use the
// same connection again after each cancellation, including after rollback.
func TestScanWriteCancellation(t *testing.T) {
	for _, trace := range []bool{false, true} {
		t.Run(fmt.Sprintf("trace=%t", trace), func(t *testing.T) {
			if trace {
				out := filepath.Join(t.TempDir(), "perf")
				if err := os.Mkdir(out, 0700); err != nil {
					t.Fatal(err)
				}
				t.Setenv(perftrace.EnvOut, out)
				if !perftrace.Start(perftrace.RoleCLI) {
					t.Fatal("trace not started")
				}
				defer perftrace.Close()
			}
			ctx := WithScanWrites(t.Context())
			root := filepath.Join(t.TempDir(), "state")
			var writers []*sql.Conn
			var stores []*Store
			for _, open := range []func(context.Context, string) (*Store, error){Open, OpenSessions} {
				db, err := open(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				stores = append(stores, db)
				db.DB.SetMaxOpenConns(1)
				var epoch int64
				if err = db.DB.QueryRow("SELECT epoch FROM " + db.epochTable()).Scan(&epoch); err != nil {
					t.Fatal(err)
				}
				if err = db.AcceptInventory(ctx, "pending", epoch, nil, time.Now()); err != nil {
					t.Fatal(err)
				}
				blocker, err := open(t.Context(), root)
				if err != nil {
					t.Fatal(err)
				}
				defer blocker.Close()
				conn, err := blocker.DB.Conn(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				var timeout int
				if err = conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 5000 {
					t.Fatalf("ordinary timeout=%d %v", timeout, err)
				}
				if _, err = conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
					t.Fatal(err)
				}
				defer conn.ExecContext(context.Background(), "ROLLBACK")
				writers = append(writers, conn)
			}
			for i, db := range stores {
				var epoch int64
				if err := db.DB.QueryRow("SELECT epoch FROM " + db.epochTable()).Scan(&epoch); err != nil {
					t.Fatal(err)
				}
				cases := map[string]func(context.Context) error{
					"stage":   func(c context.Context) error { return db.stageInventory(c, "new", epoch, nil, time.Now()) },
					"head":    func(c context.Context) error { return db.switchCoverageHead(c, "pending") },
					"abandon": func(c context.Context) error { _, err := db.AbandonScanInventories(c, "next"); return err },
					"reclaim": db.reclaimSupersededInventories,
					"mark": func(c context.Context) error {
						return db.MarkInventorySourceFailures(c, "pending", ingest.SourceFailure(ingest.Source{Path: "missing"}, os.ErrNotExist))
					},
				}
				cases["prepared"] = func(c context.Context) error {
					stmt, err := db.DB.PrepareContext(c, "UPDATE inventory_runs SET state='failed' WHERE inventory_id=?")
					if err != nil {
						return err
					}
					defer stmt.Close()
					_, err = stmt.ExecContext(c, "pending")
					return err
				}
				if i == 0 {
					cases["classify"] = func(c context.Context) error {
						return db.ReplaceOriginDerivation(c, OriginDerivation{Client: "codex", SessionIDs: []string{"s"}})
					}
					cases["publish"] = func(c context.Context) error { _, err := db.BeginDerivedSnapshotGenerationBuild(c); return err }
					cases["save"] = func(c context.Context) error {
						return db.SaveSourceFailures(c, ingest.ConsumerUsage, ingest.NewFailureCache(nil), nil)
					}
					cases["fingerprint"] = func(c context.Context) error { return db.SetSetting(c, "watch.fingerprint.session", "probe") }
					cases["settle"] = func(c context.Context) error { _, err := db.SettleTelemetry(c, time.Now(), time.Hour); return err }
				}
				for _, state := range []string{"complete", "failed", "partial", "paused"} {
					cases[state] = func(c context.Context) error { return db.FinishInventory(c, "pending", state) }
				}
				for name, write := range cases {
					t.Run(fmt.Sprintf("%d/%s", i, name), func(t *testing.T) {
						c, cancel := context.WithCancel(ctx)
						defer cancel()
						started := time.Now()
						timer := time.AfterFunc(40*time.Millisecond, cancel)
						defer timer.Stop()
						err := write(c)
						elapsed := time.Since(started)
						if !errors.Is(err, context.Canceled) || elapsed >= 200*time.Millisecond {
							t.Fatalf("writer returned %v after %v", err, elapsed)
						}
						var timeout int
						if err = db.DB.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 0 {
							t.Fatalf("scan connection timeout=%d %v", timeout, err)
						}
					})
				}
				var pending int
				if err := db.DB.QueryRow("SELECT count(*) FROM inventory_runs WHERE state='pending'").Scan(&pending); err != nil || pending != 1 {
					t.Fatalf("pending=%d %v", pending, err)
				}
			}
			for i, conn := range writers {
				done := make(chan error, 1)
				go func() { time.Sleep(120 * time.Millisecond); _, err := conn.ExecContext(ctx, "ROLLBACK"); done <- err }()
				_, err := stores[i].AbandonScanInventories(ctx, "next")
				if err = errors.Join(err, <-done); err != nil {
					t.Fatal(err)
				}
				var state string
				if err = stores[i].DB.QueryRow("SELECT state FROM inventory_runs WHERE inventory_id='pending'").Scan(&state); err != nil || state != "paused" {
					t.Fatalf("state=%s %v", state, err)
				}
			}
		})
	}
}
