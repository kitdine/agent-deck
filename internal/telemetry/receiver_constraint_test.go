package telemetry

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/sessionorigin"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	deferredThread       = "019a1234-abcd-7000-8000-000000000041"
	deferredConversation = "receiver-constraint-paid"
)

type deferredRecountFixture struct {
	core, index *store.Store
	root, home  string
	now         time.Time
}

func execReceiverFixture(t *testing.T, core *store.Store, query string, args ...any) {
	t.Helper()
	if _, err := core.DB.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func newDeferredRecountFixture(t *testing.T) deferredRecountFixture {
	t.Helper()
	core, root := openStore(t)
	home := t.TempDir()
	now := receivedAt.Add(SettleAfter + time.Minute)
	ownedConversation(t, core, deferredConversation)
	index, err := store.OpenSessions(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { index.Close() })

	// The synthetic file no longer matches the old, unassessed checkpoint.
	// Actual identity preparation and the core both leave it pending.
	path := filepath.Join(home, "unassessed.jsonl")
	data := []byte("{\"type\":\"event_msg\",\"payload\":{\"type\":\"token_count\"}}\n")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	execReceiverFixture(t, core, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,thread_id,client,source_kind)
		VALUES(?,'fixture-prior-generation',?,?,'',NULL,'codex','transcript')`, path, len(data), len(data))
	execReceiverFixture(t, core, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset)
		VALUES('fixture-old-usage','codex','unassessed','fixture-old-usage',?,'gpt-6-astra',100,5,?,0)`, receivedAt.Format(time.RFC3339), path)
	execReceiverFixture(t, core, `INSERT INTO codex_recount_threads(thread,wanted,done,voted,more,due_ms)
		VALUES(?,2,1,1,1,?)`, deferredThread, now.Add(-time.Second).UnixMilli())
	// Only the wait-for-identity transaction inserts a child. Without its
	// parent, the UPDATE succeeds but SQLite rejects the subsequent COMMIT.
	execReceiverFixture(t, core, `CREATE TABLE receiver_constraint_parent(thread TEXT PRIMARY KEY);
		CREATE TABLE receiver_constraint_child(
			thread TEXT PRIMARY KEY REFERENCES receiver_constraint_parent(thread) DEFERRABLE INITIALLY DEFERRED
		);
		CREATE TRIGGER receiver_constraint_wait AFTER UPDATE OF wait_inventory ON codex_recount_threads
		WHEN OLD.wait_inventory = 0 AND NEW.wait_inventory = 1
		BEGIN
			INSERT INTO receiver_constraint_child(thread) VALUES(NEW.thread);
		END;`)
	return deferredRecountFixture{core: core, index: index, root: root, home: home, now: now}
}

func (f deferredRecountFixture) addParent(t *testing.T) {
	t.Helper()
	execReceiverFixture(t, f.core, "INSERT INTO receiver_constraint_parent(thread) VALUES(?)", deferredThread)
}

func (f deferredRecountFixture) classify(ctx context.Context, index *store.Store) error {
	_, err := sessionorigin.Reconcile(ctx, f.core, index, sessionorigin.ReconcileOptions{
		StateRoot: f.root, Home: f.home, Now: func() time.Time { return f.now },
	})
	return err
}

type deferredRecountState struct {
	due                          int64
	tries, waitInventory         int
	parents, children, projected int
	order, usage, origin, rule   string
}

func (f deferredRecountFixture) readState(t *testing.T) deferredRecountState {
	t.Helper()
	dsn := url.URL{Scheme: "file", Path: filepath.Join(f.root, "agentdeck.sqlite3"), RawQuery: "mode=ro"}
	reader, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	read := func(db *sql.DB, query string, args []any, dest ...any) {
		t.Helper()
		if err := db.QueryRowContext(t.Context(), query, args...).Scan(dest...); err != nil {
			t.Fatal(err)
		}
	}
	var s deferredRecountState
	read(reader, `SELECT due_ms,tries,wait_inventory,json_array(wanted,done,voted,more,wait_bucket,wait_votes,hold,detail_differences)
		FROM codex_recount_threads WHERE thread=?`, []any{deferredThread}, &s.due, &s.tries, &s.waitInventory, &s.order)
	read(reader, `SELECT json_array(count(*),sum(input_tokens),sum(output_tokens),
			(SELECT count(*) FROM telemetry_contributions),
			(SELECT count(*) FROM telemetry_sessions),
			(SELECT count(*) FROM codex_recount_shortfalls),
			(SELECT added FROM codex_recount_state)),
		(SELECT count(*) FROM receiver_constraint_parent),
		(SELECT count(*) FROM receiver_constraint_child),
		coalesce((SELECT automatic FROM session_origins WHERE client='codex' AND session_id=?1),''),
		coalesce((SELECT rule_version FROM session_origins WHERE client='codex' AND session_id=?1),'')
		FROM usage_events`, []any{deferredConversation}, &s.usage, &s.parents, &s.children, &s.origin, &s.rule)
	read(f.index.DB, "SELECT count(*) FROM session_sources WHERE source_path=?", []any{"otel:codex/" + deferredConversation}, &s.projected)
	return s
}

func (s deferredRecountState) deferred(now time.Time) deferredRecountState {
	s.due, s.tries, s.waitInventory = now.Add(time.Minute).UnixMilli(), 1, 1
	s.parents, s.children = 1, 1
	return s
}

func (s deferredRecountState) classified() deferredRecountState {
	s.projected, s.origin, s.rule = 1, sessionorigin.ClassWork, sessionorigin.RuleCodexOTelExecWorkV1
	return s
}

func checkDeferredState(t *testing.T, phase string, got, want deferredRecountState) {
	t.Helper()
	t.Logf("%s: %+v", phase, got)
	if got != want {
		t.Errorf("%s: want %+v", phase, want)
	}
}

func TestReconcilerRecoversDeferredRecountCommit(t *testing.T) {
	f := newDeferredRecountFixture(t)
	before := f.readState(t)
	refreshes := 0
	r := Reconciler{
		Store: f.core, Now: func() time.Time { return f.now }, RefreshSessions: true,
		PrepareSources: usage.New(f.core, f.home).PrepareSourceIdentities,
		SessionsChanged: func(ctx context.Context) error {
			refreshes++
			if err := ProjectSessionIndex(ctx, f.core, f.index); err != nil {
				return err
			}
			return f.classify(ctx, f.index)
		},
	}
	changed := store.TelemetrySettleResult{Changed: true}
	result, err := r.Settle(t.Context())
	var constraint *sqlite.Error
	t.Logf("commit rejection: result=%+v refresh=%t pending=%t callbacks=%d error=%v",
		result, r.RefreshSessions, r.projectionPending, refreshes, err)
	if !errors.Is(err, store.ErrTelemetrySourceIdentityPending) ||
		!errors.As(err, &constraint) || constraint.Code() != sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY {
		t.Fatalf("want identity pending and SQLite deferred foreign-key rejection, got %v", err)
	}
	if result != changed || !r.RefreshSessions || !r.projectionPending || refreshes != 0 {
		t.Error("commit rejection must retain the refresh without projecting or counting a change")
	}
	checkDeferredState(t, "rollback", f.readState(t), before)

	f.addParent(t)
	result, err = r.Settle(t.Context())
	if !errors.Is(err, store.ErrTelemetrySourceIdentityPending) || errors.As(err, &constraint) ||
		result != changed || r.RefreshSessions || r.projectionPending || refreshes != 1 {
		t.Errorf("recovery: result=%+v refresh=%t pending=%t callbacks=%d error=%v",
			result, r.RefreshSessions, r.projectionPending, refreshes, err)
	}
	want := before.deferred(f.now).classified()
	checkDeferredState(t, "retry committed", f.readState(t), want)
	if result, err = r.Settle(t.Context()); result != (store.TelemetrySettleResult{}) || refreshes != 1 ||
		!errors.Is(err, store.ErrTelemetrySourceIdentityPending) || errors.As(err, &constraint) {
		t.Errorf("unchanged pass: result=%+v callbacks=%d error=%v", result, refreshes, err)
	}
	checkDeferredState(t, "unchanged", f.readState(t), want)
}

func TestReceiverDeferredRecountCommit(t *testing.T) {
	for _, name := range []string{"parent_present", "parent_missing"} {
		t.Run(name, func(t *testing.T) {
			f := newDeferredRecountFixture(t)
			parentPresent := name == "parent_present"
			if parentPresent {
				f.addParent(t)
			}
			before := f.readState(t)
			want := before.deferred(f.now).classified()
			if err := SaveConfig(f.root, Config{Enabled: true, Port: freePort(t), RetentionDays: 7}); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			var passes int
			var classified, published []int
			prepare := usage.New(f.core, f.home).PrepareSourceIdentities
			err := Serve(ctx, ServeOptions{
				StateRoot: f.root, Home: f.home, Store: f.core,
				Now: func() time.Time { return f.now }, SettleEvery: time.Millisecond,
				PrepareSources: func(ctx context.Context) (bool, error) {
					if err := ctx.Err(); err != nil {
						return false, err
					}
					passes++
					switch passes {
					case 2: // First live tick, after startup settled.
						state, err := ReadListenerState(f.root)
						wantCode, wantState := "", before
						if parentPresent {
							wantCode, wantState = ListenerErrorSourceIdentityPending, want
						}
						t.Logf("startup diagnostic=%q classifications=%v publications=%v", state.Error, classified, published)
						if err != nil || state.State != "running" || state.Error != wantCode {
							t.Errorf("startup state=%+v error=%v, want running with %q", state, err, wantCode)
						}
						checkDeferredState(t, "after startup", f.readState(t), wantState)
						if !parentPresent {
							f.addParent(t)
						}
					case 4: // The retry and an unchanged live tick have both finished.
						cancel()
						return false, ctx.Err()
					}
					return prepare(ctx)
				},
				ClassifySessions: func(ctx context.Context, index *store.Store) error {
					classified = append(classified, passes)
					return f.classify(ctx, index)
				},
				Published: func() {
					published = append(published, passes)
					checkDeferredState(t, "at publication", f.readState(t), want)
				},
			})
			wantPass := 2
			if parentPresent {
				wantPass = 1
			}
			t.Logf("live passes=%d classifications=%v publications=%v", passes, classified, published)
			if err != nil || passes != 4 || !slices.Equal(classified, []int{wantPass}) || !slices.Equal(published, []int{wantPass}) {
				t.Errorf("want classification and publication only on pass %d; Serve error=%v", wantPass, err)
			}
			checkDeferredState(t, "after unchanged tick and shutdown", f.readState(t), want)
		})
	}
}

func TestReceiverRetriesRejectedSessionProjection(t *testing.T) {
	f := newDeferredRecountFixture(t)
	f.addParent(t)
	wantDeferred := f.readState(t).deferred(f.now)
	execReceiverFixture(t, f.index, `CREATE TRIGGER reject_projection
		BEFORE INSERT ON session_sources WHEN substr(NEW.source_path,1,5)='otel:'
		BEGIN SELECT RAISE(ABORT,'session projection rejected'); END;`)
	var rejection *sqlite.Error
	if err := ProjectSessionIndex(t.Context(), f.core, f.index); !errors.As(err, &rejection) ||
		rejection.Code() != sqlite3.SQLITE_CONSTRAINT_TRIGGER {
		t.Fatalf("want SQLite trigger rejection from the session projection, got %v", err)
	}
	t.Logf("session projection rejected by SQLite with code %d", rejection.Code())

	if err := SaveConfig(f.root, Config{Enabled: true, Port: freePort(t), RetentionDays: 7}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	prepare := usage.New(f.core, f.home).PrepareSourceIdentities
	var pass int
	var classified, published []int
	err := Serve(ctx, ServeOptions{
		StateRoot: f.root, Home: f.home, Store: f.core,
		Now: func() time.Time { return f.now }, SettleEvery: time.Millisecond,
		PrepareSources: func(ctx context.Context) (bool, error) {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			pass++
			switch pass {
			case 2: // Startup committed the core deferral but could not project.
				checkDeferredState(t, "before retry", f.readState(t), wantDeferred)
				if len(classified) != 0 || len(published) != 0 {
					t.Errorf("rejected projection: classification passes=%v, publication passes=%v", classified, published)
				}
				execReceiverFixture(t, f.index, "DROP TRIGGER reject_projection")
			case 4: // Retry and an unchanged pass have both finished.
				cancel()
				return false, ctx.Err()
			}
			return prepare(ctx)
		},
		ClassifySessions: func(ctx context.Context, index *store.Store) error {
			classified = append(classified, pass)
			return f.classify(ctx, index)
		},
		Published: func() {
			published = append(published, pass)
			checkDeferredState(t, "at publication", f.readState(t), wantDeferred.classified())
		},
	})
	t.Logf("after unchanged pass and shutdown: passes=%d classifications=%v publications=%v", pass, classified, published)
	if err != nil || pass != 4 || !slices.Equal(classified, []int{2}) || !slices.Equal(published, []int{2}) {
		t.Fatalf("want exactly one classification and publication on pass 2; Serve error=%v", err)
	}
}

func TestReceiverDefersInventoryPublicationAfterHardSettlement(t *testing.T) {
	f := newDeferredRecountFixture(t)
	due := f.now.Add(time.Second)
	execReceiverFixture(t, f.core, "UPDATE codex_recount_threads SET due_ms=? WHERE thread=?", due.UnixMilli(), deferredThread)
	// This pending observation makes the receiver ask for one finite inventory.
	// It cannot promote while source identities are pending.
	records, err := Decode([]byte(exportBody(codexResource, completed("inventory-needed", "10", "2"))))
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
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var inventories atomic.Int32
	var pass, recoveryPass int
	var enteringSettle, inventoryHandled bool
	var published []int
	prepare := usage.New(f.core, f.home).PrepareSourceIdentities
	err = Serve(ctx, ServeOptions{
		StateRoot: f.root, Home: f.home, Store: f.core, SettleEvery: time.Millisecond,
		Inventory: func(ctx context.Context) error {
			inventories.Add(1)
			if err := f.core.AcceptInventory(ctx, "receiver-retry", 1, nil, f.now); err != nil {
				return err
			}
			return f.core.FinishInventory(ctx, "receiver-retry", "complete")
		},
		PrepareSources: func(ctx context.Context) (bool, error) {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			pass++
			if inventoryHandled && recoveryPass == 0 {
				recoveryPass = pass
				checkDeferredState(t, "after inventory settlement failed", f.readState(t), before)
				f.addParent(t)
			}
			if recoveryPass != 0 && pass == recoveryPass+2 {
				cancel()
				return false, ctx.Err()
			}
			enteringSettle = true
			return prepare(ctx)
		},
		Now: func() time.Time {
			if enteringSettle {
				enteringSettle = false
				if pass == 1 {
					return f.now // The order is not due at startup.
				}
			} else if pass > 1 {
				// A live tick calls the clock for an inventory request
				// only after inventoryDone cleared inventoryRunning.
				inventoryHandled = true
			}
			return due
		},
		Published: func() {
			published = append(published, pass)
			checkDeferredState(t, "at inventory publication", f.readState(t), before.deferred(due))
		},
	})
	t.Logf("inventories=%d recovery pass=%d publications=%v", inventories.Load(), recoveryPass, published)
	if err != nil || inventories.Load() != 1 || recoveryPass == 0 || pass != recoveryPass+2 ||
		!slices.Equal(published, []int{recoveryPass}) {
		t.Fatalf("successful inventory should notify only on recovery; final pass=%d error=%v", pass, err)
	}
	checkDeferredState(t, "after inventory recovery and unchanged tick", f.readState(t), before.deferred(due))
}

func TestReconcilerKeepsCommittedPrefixOnHardRecountError(t *testing.T) {
	core, _ := openStore(t)
	now := receivedAt.Add(SettleAfter)
	settle(t, core, now)
	const conversation = "ordinary-prefix"
	importRecords(t, core, exportBody(codexResource, completed(conversation, "10", "2")))
	recordInventory(t, core, "after-prefix-receipt", receivedAt.Add(time.Second))
	execReceiverFixture(t, core, "INSERT INTO codex_recount_threads(thread,wanted,due_ms) VALUES(?,1,?)", deferredThread, now.UnixMilli())
	execReceiverFixture(t, core, `CREATE TRIGGER reject_recount BEFORE UPDATE OF done ON codex_recount_threads
		BEGIN SELECT RAISE(ABORT,'recount rejected'); END;`)
	refreshes := 0
	r := Reconciler{Store: core, Now: func() time.Time { return now }, SessionsChanged: func(context.Context) error {
		refreshes++
		return nil
	}}
	result, err := r.Settle(t.Context())
	t.Logf("committed ordinary prefix: result=%+v pending=%t callbacks=%d error=%v", result, r.projectionPending, refreshes, err)
	var rejection *sqlite.Error
	if !errors.As(err, &rejection) || rejection.Code() != sqlite3.SQLITE_CONSTRAINT_TRIGGER ||
		errors.Is(err, store.ErrTelemetrySourceIdentityPending) ||
		result != (store.TelemetrySettleResult{Owned: 1, Restored: 1, Changed: true}) || !r.projectionPending || refreshes != 0 {
		t.Fatalf("expected the committed ordinary prefix and hard recount error")
	}
	want := ownership{otelEvents: 1, otelTokens: 12, usageSessions: 1, markers: 1, states: map[string]int{"otel_owned": 1}}
	assertOwnership(t, core, conversation, want)
	execReceiverFixture(t, core, "DROP TRIGGER reject_recount")
	if result, err = r.Settle(t.Context()); err != nil || result != (store.TelemetrySettleResult{Changed: true}) || refreshes != 1 {
		t.Errorf("retry: result=%+v callbacks=%d error=%v", result, refreshes, err)
	}
	if result, err = r.Settle(t.Context()); err != nil || result != (store.TelemetrySettleResult{}) || refreshes != 1 {
		t.Errorf("unchanged pass: result=%+v callbacks=%d error=%v", result, refreshes, err)
	}
	assertOwnership(t, core, conversation, want)
}
