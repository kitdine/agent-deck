package telemetry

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
	"sync/atomic"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
	"modernc.org/sqlite"
)

// Lose one acknowledgement at the database/sql boundary. SQLite still
// performs a real commit or rejects a real deferred constraint. The independent
// observer records that outcome; the application sees only the missing reply.
var errReceiptLost = errors.New("test: commit reply not delivered")

type receiptConnector struct {
	drv          sqlite.Driver
	path         string
	armed        atomic.Bool
	observed     chan error
	statement    string
	skip         int
	beforeCommit func()
	afterCommit  func()
	busyReply    bool
}
type receiptConnection struct {
	driver.Conn
	owner  *receiptConnector
	marked bool
}
type receiptTx struct {
	driver.Tx
	conn *receiptConnection
}

func (c *receiptConnector) Driver() driver.Driver { return &c.drv }
func (c *receiptConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.drv.Open(c.path)
	if err != nil {
		return nil, err
	}
	return &receiptConnection{Conn: conn, owner: c}, nil
}
func (c *receiptConnection) Begin() (driver.Tx, error) {
	tx, err := c.Conn.Begin()
	if err != nil {
		return nil, err
	}
	c.marked = false
	return &receiptTx{Tx: tx, conn: c}, nil
}
func (c *receiptConnection) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	res, err := c.Conn.(driver.ExecerContext).ExecContext(ctx, q, args)
	matches := strings.Contains(q, "INSERT INTO telemetry_contributions") || strings.Contains(q, "UPDATE codex_recount_threads SET wait_inventory=1")
	if c.owner.statement != "" {
		matches = strings.Contains(q, c.owner.statement)
	}
	if err == nil && matches {
		c.marked = true
	}
	return res, err
}
func (tx *receiptTx) Commit() error {
	if c := tx.conn; c.marked && c.owner.skip == 0 && c.owner.beforeCommit != nil {
		c.owner.beforeCommit()
	}
	err := tx.Tx.Commit()
	if tx.conn.marked && tx.conn.owner.skip > 0 {
		tx.conn.owner.skip--
		return err
	}
	if tx.conn.marked && tx.conn.owner.armed.CompareAndSwap(true, false) {
		if err == nil && tx.conn.owner.afterCommit != nil {
			tx.conn.owner.afterCommit()
		}
		tx.conn.owner.observed <- err
		if tx.conn.owner.busyReply {
			return busyReceiptError{errReceiptLost}
		}
		return errReceiptLost
	}
	return err
}

func loseCommitReply(t *testing.T, core *store.Store, root string) *receiptConnector {
	t.Helper()
	c := &receiptConnector{path: filepath.Join(root, "agentdeck.sqlite3") + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(FULL)", observed: make(chan error, 1)}
	saved := core.DB
	db := sql.OpenDB(c)
	db.SetMaxOpenConns(1)
	core.DB = db
	t.Cleanup(func() { core.DB = saved; db.Close() })
	c.armed.Store(true)
	return c
}
func (c *receiptConnector) check(t *testing.T, rejected bool) {
	t.Helper()
	select {
	case err := <-c.observed:
		var code *sqlite.Error
		if rejected && (!errors.As(err, &code) || code.Code() != 787) || !rejected && err != nil {
			t.Fatalf("unexpected commit outcome: %v", err)
		}
		t.Logf("SQLite commit=%v, application receipt withheld", err)
	default:
		t.Fatal("commit was not intercepted")
	}
}

func stageReceiptPayment(t *testing.T, core *store.Store, home string, ordinary bool) {
	t.Helper()
	if ordinary {
		importRecords(t, core, exportBody(codexResource, completed("ordinary-receipt", "1000", "1")))
	} else {
		const thread = "019a1234-abcd-7000-8000-000000000009"
		path := filepath.Join(home, ".codex", "sessions", "rollout-2026-10-29T07-00-00-"+thread+".jsonl")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		content := fmt.Sprintf(`{"timestamp":"2026-10-29T07:00:00Z","type":"session_meta","payload":{"id":%q,"session_id":%q,"cwd":"/fixture"}}
{"timestamp":"2026-10-29T07:00:00Z","type":"turn_context","payload":{"turn_id":"t","model":"gpt-5"}}
{"timestamp":"2026-10-29T08:00:00Z","type":"token_usage_record","payload":{"thread_id":%q,"session_id":%q,"turn_id":"t","response_id":"logged","model":"gpt-5","usage":{"input_tokens":500,"output_tokens":5,"total_tokens":505}}}
`, thread, thread, thread, thread)
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := usage.New(core, home).Scan(t.Context()); err != nil {
			t.Fatal(err)
		}
		input, output := int64(1000), int64(1)
		rec := Record{Producer: "codex_exec", ProducerVersion: "0.169.0", Originator: "codex_exec", RequestID: "recount-payment", Transport: "sse", EventName: "codex.sse_event", EventKind: "response.completed", ThreadID: thread, Model: "gpt-5", RecordAt: "2026-10-29T11:00:00Z", ObservedAt: "2026-10-29T11:00:00Z", InputTokens: &input, OutputTokens: &output}
		if got, err := core.ApplyTelemetryObservations(t.Context(), []store.TelemetryObservation{Observation(rec, "receiver", receivedAt)}, nil, nil); err != nil || got.Pending != 1 {
			t.Fatalf("apply %+v: %v", got, err)
		}
	}
	recordInventory(t, core, "receipt-after", receivedAt.Add(time.Minute))
}

func TestReceiverConfirmsPayment(t *testing.T) {
	for _, mode := range []string{"paid", "unpaid", "epoch_changed", "other_writer", "ordinary", "retry_projection", "read_canceled", "busy_reply"} {
		t.Run(mode, func(t *testing.T) {
			core, root := openStore(t)
			home := t.TempDir()
			ordinary := mode == "ordinary"
			stageReceiptPayment(t, core, home, ordinary)
			now := receivedAt.Add(2 * time.Minute)
			callbacks, prepares := 0, 0
			retry := errors.New("projection unavailable")
			r := &Reconciler{Store: core, Journal: &Journal{}, Now: func() time.Time { return now }, RefreshSessions: true,
				PrepareSources: func(context.Context) (bool, error) { prepares++; return false, nil },
				SessionsChanged: func(context.Context) error {
					callbacks++
					if mode == "retry_projection" && callbacks == 2 {
						return retry
					}
					return nil
				}}
			if got, err := r.Settle(t.Context()); err != nil || got != (store.TelemetrySettleResult{Changed: true}) || callbacks != 1 || r.projectionPending || r.RefreshSessions {
				t.Fatalf("startup %+v %v", got, err)
			}
			rejected := mode == "unpaid"
			if rejected {
				execReceiverFixture(t, core, `CREATE TABLE receipt_parent(id INTEGER PRIMARY KEY);
    CREATE TABLE receipt_child(id INTEGER REFERENCES receipt_parent DEFERRABLE INITIALLY DEFERRED);
    CREATE TRIGGER receipt_rejection AFTER INSERT ON telemetry_contributions BEGIN INSERT INTO receipt_child VALUES(1); END;`)
			}
			check := func(want int) {
				t.Helper()
				db, err := store.OpenReadOnly(t.Context(), root)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				var links, n, amount, added int
				err = db.DB.QueryRow(`SELECT (SELECT count(*) FROM telemetry_contributions),
    (SELECT count(*) FROM telemetry_contributions c JOIN usage_events u USING(event_key) WHERE u.input_tokens=1000 AND u.output_tokens=1),
    COALESCE((SELECT sum(input_tokens) FROM usage_events),0),(SELECT added FROM codex_recount_state)`).Scan(&links, &n, &amount, &added)
				base, wantAdded := 500, want
				if ordinary {
					base, wantAdded = 0, 0
				}
				t.Logf("independent links=%d paid=%d input=%d added=%d prepares=%d callbacks=%d pending=%t", links, n, amount, added, prepares, callbacks, r.projectionPending)
				if err != nil || links != want || n != want || amount != base+1000*want || added != wantAdded {
					t.Fatalf("expected %d paid: %v", want, err)
				}
			}
			check(0)
			now = receivedAt.Add(time.Hour)
			c := loseCommitReply(t, core, root)
			c.busyReply = mode == "busy_reply"
			got, err := r.Settle(t.Context())
			c.check(t, rejected)
			if !errors.Is(err, errReceiptLost) || got != (store.TelemetrySettleResult{}) || r.unconfirmed == nil || !r.projectionPending || callbacks != 1 {
				t.Fatalf("failure %+v err=%v pending=%v callbacks=%d", got, err, r.projectionPending, callbacks)
			}
			if rejected {
				check(0)
				execReceiverFixture(t, core, "INSERT INTO receipt_parent VALUES(1)")
			} else {
				check(1)
			}
			switch mode {
			case "read_canceled":
				canceled, cancel := context.WithCancel(t.Context())
				cancel()
				got, err = r.Settle(canceled)
				if !errors.Is(err, context.Canceled) || !errors.Is(err, errReceiptLost) || prepares != 2 || callbacks != 1 || !r.projectionPending || r.unconfirmed == nil {
					t.Fatalf("unavailable confirmation result=%+v err=%v prepares=%d calls=%d", got, err, prepares, callbacks)
				}
			case "epoch_changed", "other_writer":
				if mode == "epoch_changed" {
					if err := core.MintDerivedSnapshotEpoch(t.Context()); err != nil {
						t.Fatal(err)
					}
				} else {
					// A second receiver legitimately advances the same slot for another key.
					importRecords(t, core, exportBody(codexResource, completed("separate-writer", "12", "2")))
					other := Reconciler{Store: core, Journal: &Journal{}, Now: r.Now}
					if got, err := other.Settle(t.Context()); err != nil || got.Owned != 1 {
						t.Fatalf("second writer %+v: %v", got, err)
					}
				}
				got, err = r.Settle(t.Context())
				if got != (store.TelemetrySettleResult{}) || !errors.Is(err, errReceiptLost) || !errors.Is(err, store.ErrTelemetryReceiptSuperseded) ||
					r.unconfirmed != nil || !r.projectionPending || !r.RefreshSessions || callbacks != 1 || prepares != 2 {
					t.Fatalf("superseded result=%+v err=%v callbacks=%d prepares=%d", got, err, callbacks, prepares)
				}
				if got, err = r.Settle(t.Context()); err != nil || got != (store.TelemetrySettleResult{Changed: true}) || callbacks != 2 || prepares != 3 || r.projectionPending || r.RefreshSessions {
					t.Fatalf("fresh projection %+v err=%v callbacks=%d prepares=%d", got, err, callbacks, prepares)
				}
				if got, err = r.Settle(t.Context()); err != nil || got != (store.TelemetrySettleResult{}) || callbacks != 2 || prepares != 4 {
					t.Fatalf("repeated projection %+v err=%v callbacks=%d prepares=%d", got, err, callbacks, prepares)
				}
				return
			}
			got, err = r.Settle(t.Context())
			want := store.TelemetrySettleResult{Changed: true}
			if rejected {
				want.Owned = 1
			}
			if got != want || callbacks != 2 {
				t.Fatalf("recovery %+v: %v calls=%d", got, err, callbacks)
			}
			if mode == "retry_projection" {
				if !errors.Is(err, retry) || !r.projectionPending {
					t.Fatal("missing projection retry")
				}
				got, err = r.Settle(t.Context())
				if got != want || callbacks != 3 {
					t.Fatalf("retry %+v: %v calls=%d", got, err, callbacks)
				}
			}
			if err != nil || r.projectionPending || r.unconfirmed != nil {
				t.Fatalf("recovery did not settle: %v", err)
			}
			check(1)
			before := callbacks
			if got, err = r.Settle(t.Context()); err != nil || got != (store.TelemetrySettleResult{}) || callbacks != before {
				t.Fatalf("duplicate: %+v %v calls=%d", got, err, callbacks)
			}
			check(1)
		})
	}
}

// A successful inventory carries a publication obligation even when the
// accompanying identity wait changes no accounting. No startup refresh here.
func TestReceiverInventoryLostReceipt(t *testing.T) {
	f := newDeferredRecountFixture(t)
	f.addParent(t)
	due := f.now.Add(time.Second)
	execReceiverFixture(t, f.core, "UPDATE codex_recount_threads SET due_ms=? WHERE thread=?", due.UnixMilli(), deferredThread)
	records, err := Decode([]byte(exportBody(codexResource, completed("inventory-receipt", "10", "2"))))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Import(t.Context(), f.core, records, f.now.Add(-SettleAfter)); err != nil {
		t.Fatal(err)
	}
	if err := SaveConfig(f.root, Config{Enabled: true, Port: freePort(t), RetentionDays: 7}); err != nil {
		t.Fatal(err)
	}
	before := f.readState(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	c := loseCommitReply(t, f.core, f.root)
	var published []int
	var inventories atomic.Int32
	var pass int
	var entering bool
	prepare := usage.New(f.core, f.home).PrepareSourceIdentities
	err = Serve(ctx, ServeOptions{
		StateRoot: f.root, Home: f.home, Store: f.core, SettleEvery: time.Second,
		Inventory: func(ctx context.Context) error {
			inventories.Add(1)
			if err := f.core.AcceptInventory(ctx, "receiver-receipt", 1, nil, f.now); err != nil {
				return err
			}
			return f.core.FinishInventory(ctx, "receiver-receipt", "complete")
		},
		PrepareSources: func(ctx context.Context) (bool, error) {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			pass++
			if pass == 3 {
				c.check(t, false)
				checkDeferredState(t, "committed before retry", f.readState(t), before.deferred(due))
				if len(published) != 0 {
					t.Errorf("hard pass notified %v", published)
				}
			}
			if pass == 5 {
				cancel()
				return false, ctx.Err()
			}
			entering = true
			return prepare(ctx)
		},
		Now: func() time.Time {
			if entering {
				entering = false
				if pass == 1 {
					return f.now
				}
			}
			return due
		},
		Published: func() { published = append(published, pass) },
	})
	t.Logf("inventories=%d passes=%d Published=%v", inventories.Load(), pass, published)
	if err != nil || inventories.Load() != 1 || pass != 5 || !slices.Equal(published, []int{3}) {
		t.Fatalf("inventory recovery: %v", err)
	}
	checkDeferredState(t, "after retry", f.readState(t), before.deferred(due))
}

// Exercise the error-code branch at the application boundary, without
// requiring SQLite to return BUSY for a transaction already holding the writer.
type busyReceiptError struct{ error }

func (busyReceiptError) Code() int       { return 5 }
func (e busyReceiptError) Unwrap() error { return e.error }

// The second payment rolls back. A scan pays it before the receiver retries.
// Only the confirmed prefix of the original pass can cause the refresh.
func TestReceiverKeepsEarlierDebt(t *testing.T) {
	core, root := openStore(t)
	stageReceiptPayment(t, core, t.TempDir(), false)
	importRecords(t, core, exportBody(codexResource, completed("paid-prefix", "40", "4")))
	now := receivedAt.Add(2 * time.Minute)
	calls := 0
	r := &Reconciler{Store: core, Journal: &Journal{}, Now: func() time.Time { return now }, RefreshSessions: true,
		SessionsChanged: func(context.Context) error { calls++; return nil }}
	if _, err := r.Settle(t.Context()); err != nil || calls != 1 {
		t.Fatalf("startup %v refreshes=%d", err, calls)
	}
	execReceiverFixture(t, core, `CREATE TABLE prefix_parent(id INTEGER PRIMARY KEY);
  CREATE TABLE prefix_child(id INTEGER REFERENCES prefix_parent DEFERRABLE INITIALLY DEFERRED);
  CREATE TRIGGER prefix_rejection AFTER INSERT ON telemetry_contributions
  WHEN (SELECT count(*) FROM telemetry_contributions)=2 BEGIN INSERT INTO prefix_child VALUES(1); END;`)
	now = receivedAt.Add(time.Hour)
	c := loseCommitReply(t, core, root)
	c.skip = 1
	got, err := r.Settle(t.Context())
	c.check(t, true)
	if !errors.Is(err, errReceiptLost) || got != (store.TelemetrySettleResult{Owned: 1, Restored: 1, Changed: true}) || calls != 1 {
		t.Fatalf("confirmed prefix %+v err=%v callbacks=%d", got, err, calls)
	}
	execReceiverFixture(t, core, "INSERT INTO prefix_parent VALUES(1)")
	if paid := settle(t, core, now); paid.Owned != 1 {
		t.Fatalf("scan did not finish the rejected order: %+v", paid)
	}
	for _, want := range []bool{true, false} {
		got, err = r.Settle(t.Context())
		if err != nil || got != (store.TelemetrySettleResult{Changed: want}) || calls != 2 {
			t.Fatalf("prefix lost or repeated: %+v err=%v refreshes=%d", got, err, calls)
		}
	}
	var total, links int
	if err := core.DB.QueryRow(`SELECT sum(input_tokens),(SELECT count(*) FROM telemetry_contributions) FROM usage_events`).Scan(&total, &links); err != nil || total != 1540 || links != 2 {
		t.Fatalf("input=%d links=%d: %v", total, links, err)
	}
}

// A refresh can itself report incomplete identity. Even though source
// preparation would permit projection, publishing a failed refresh is unsafe.
func TestReceiverDoesNotPublishPendingClassification(t *testing.T) {
	core, root := openStore(t)
	if err := SaveConfig(root, Config{Enabled: true, Port: freePort(t), RetentionDays: 7}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var classified, published []int
	pass := 0
	err := Serve(ctx, ServeOptions{Store: core, StateRoot: root, Home: t.TempDir(), SettleEvery: time.Second,
		PrepareSources: func(ctx context.Context) (bool, error) {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			pass++
			if pass == 4 {
				cancel()
				return false, ctx.Err()
			}
			return false, nil
		},
		ClassifySessions: func(context.Context, *store.Store) error {
			classified = append(classified, pass)
			if pass == 1 {
				return store.ErrTelemetrySourceIdentityPending
			}
			return nil
		},
		Published: func() { published = append(published, pass) },
	})
	if err != nil || !slices.Equal(classified, []int{1, 2}) || !slices.Equal(published, []int{2}) {
		t.Fatalf("classified=%v Published=%v err=%v", classified, published, err)
	}
}
