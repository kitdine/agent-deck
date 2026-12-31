package telemetry

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"modernc.org/sqlite"
)

// Release the competing writer only after SQLite actually rejects a write.
// This orders the collision without sleeps or manufacturing a driver error.
type importConnector struct {
	drv    sqlite.Driver
	path   string
	onBusy func()
}

func (c *importConnector) Driver() driver.Driver { return &c.drv }

func (c *importConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.drv.Open(c.path)
	if err != nil {
		return nil, err
	}
	return &importConn{Conn: conn, owner: c}, nil
}

type importConn struct {
	driver.Conn
	owner *importConnector
}

func (c *importConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	result, err := c.Conn.(driver.ExecerContext).ExecContext(ctx, q, args)
	var code *sqlite.Error
	if errors.As(err, &code) && code.Code() == 5 && c.owner.onBusy != nil {
		f := c.owner.onBusy
		c.owner.onBusy = nil
		f()
	}
	return result, err
}

func TestImportWriterContention(t *testing.T) {
	const thread = "019a1234-abcd-7000-8000-00000000b501"
	records, err := Decode([]byte(exportBody(codexResource, completed(thread, "1000", "10"))))
	if err != nil || len(records) != 1 {
		t.Fatalf("records=%d err=%v", len(records), err)
	}
	for _, mode := range []string{"release", "cancel", "timeout", "cursor"} {
		t.Run(mode, func(t *testing.T) {
			base, root := openStore(t)
			timeout := "5000"
			if mode == "timeout" {
				timeout = "25"
			}
			c := &importConnector{path: filepath.Join(root, "agentdeck.sqlite3") + "?_pragma=busy_timeout(" + timeout + ")&_pragma=foreign_keys(1)"}
			db := sql.OpenDB(c)
			defer db.Close()
			db.SetMaxOpenConns(1)
			r := Reconciler{Store: &store.Store{DB: db}}
			holder, err := base.DB.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer holder.Rollback()
			if _, err = holder.Exec("UPDATE codex_recount_threads SET wanted=wanted WHERE 0"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			c.onBusy = func() {
				switch mode {
				case "release", "cursor":
					if err := holder.Commit(); err != nil {
						t.Fatal(err)
					}
				case "cancel":
					cancel()
				}
			}
			if mode == "cursor" {
				from, err := base.TelemetryCursorPosition(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := holder.Exec("UPDATE telemetry_journal_cursor SET segment=1, offset=23 WHERE singleton=1"); err != nil {
					t.Fatal(err)
				}
				to := store.TelemetryCursor{Segment: 1, Offset: 42}
				batch := []store.TelemetryObservation{Observation(records[0], "receiver", receivedAt)}
				if _, err := r.Store.ApplyTelemetryObservations(ctx, batch, &from, &to); !errors.Is(err, store.ErrTelemetryCursorMoved) || c.onBusy != nil {
					t.Fatalf("concurrent cursor: %v", err)
				}
				if cur, err := base.TelemetryCursorPosition(ctx); err != nil || cur != (store.TelemetryCursor{Segment: 1, Offset: 23}) {
					t.Fatalf("overwrote cursor: %+v %v", cur, err)
				}
				return
			}
			got, err := r.Import(ctx, records, receivedAt)
			if c.onBusy != nil {
				t.Fatalf("no SQLite collision: %+v %v", got, err)
			}
			if mode != "release" {
				var code *sqlite.Error
				if mode == "cancel" && !errors.Is(err, context.Canceled) {
					t.Fatalf("cancel: %v", err)
				}
				if mode == "timeout" && (!errors.Is(err, store.ErrStateBusy) || !errors.As(err, &code) || code.Code() != 5) {
					t.Fatalf("timeout: %v", err)
				}
				var count int
				if err := base.DB.QueryRow("SELECT count(*) FROM telemetry_observations").Scan(&count); err != nil || count != 0 || got != (store.TelemetryApplyResult{}) {
					t.Fatalf("failed import: %+v rows=%d err=%v", got, count, err)
				}
				return
			}
			if err != nil || got.Inserted != 1 || got.Duplicate != 0 {
				t.Fatalf("first import: %+v %v", got, err)
			}
			recordInventory(t, base, "complete", receivedAt.Add(time.Second))
			now := receivedAt.Add(SettleAfter + time.Minute)
			settle(t, base, now)
			want := ownership{otelEvents: 1, otelTokens: 1010, usageSessions: 1, markers: 1, states: map[string]int{"otel_owned": 1}}
			assertOwnership(t, base, thread, want)
			replay, err := r.Import(ctx, records, receivedAt)
			if err != nil || replay.Inserted != 0 || replay.Duplicate != 1 || replay.Changed {
				t.Fatalf("replay: %+v %v", replay, err)
			}
			if result := settle(t, base, now); result.Retracted != 0 {
				t.Fatalf("retracted: %+v", result)
			}
			assertOwnership(t, base, thread, want)
			var n int
			if err := db.QueryRow("SELECT count(*) FROM telemetry_contributions WHERE observation_key=?", records[0].Key()).Scan(&n); err != nil || n != 1 {
				t.Fatalf("contributions=%d err=%v", n, err)
			}
		})
	}
}

func TestTelemetryBatchFailureRollsBackCursor(t *testing.T) {
	s, _ := openStore(t)
	ctx := t.Context()
	from, err := s.TelemetryCursorPosition(ctx)
	if err != nil {
		t.Fatal(err)
	}
	to := store.TelemetryCursor{Segment: 1, Offset: 42}
	if _, err := s.DB.Exec("CREATE TRIGGER reject_second BEFORE INSERT ON telemetry_observations WHEN NEW.observation_key='second' BEGIN SELECT RAISE(ABORT,'reject second'); END"); err != nil {
		t.Fatal(err)
	}
	batch := []store.TelemetryObservation{{Key: "first", State: "capture_only", Source: "receiver"}, {Key: "second", State: "capture_only", Source: "receiver"}}
	if _, err := s.ApplyTelemetryObservations(ctx, batch, &from, &to); err == nil || !strings.Contains(err.Error(), "reject second") || errors.Is(err, store.ErrStateBusy) {
		t.Fatalf("insert failure: %v", err)
	}
	var n int
	if err := s.DB.QueryRow("SELECT count(*) FROM telemetry_observations").Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows=%d err=%v", n, err)
	}
	if cur, err := s.TelemetryCursorPosition(ctx); err != nil || cur != from {
		t.Fatalf("cursor=%+v err=%v", cur, err)
	}
	if _, err := s.ApplyTelemetryObservations(ctx, batch[:1], &from, &to); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyTelemetryObservations(ctx, batch[1:], &from, &to); !errors.Is(err, store.ErrTelemetryCursorMoved) {
		t.Fatalf("stale cursor: %v", err)
	}
}
