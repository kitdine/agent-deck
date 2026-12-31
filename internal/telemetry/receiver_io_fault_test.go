//go:build darwin || linux

package telemetry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/sessionorigin"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/store/storetest"
	"github.com/kitdine/agent-deck/internal/usage"
)

func primeFaultWAL(t *testing.T, db *sql.DB) {
	t.Helper()
	requireCheckpoint(t, db, "TRUNCATE")
	faultExec(t, db, "CREATE TABLE io_fault_wal_prefix (value INTEGER PRIMARY KEY)")
	faultExec(t, db, "INSERT INTO io_fault_wal_prefix VALUES (1)")
}

// Finish on phase boundaries. Tickers drive production passes; elapsed
// time is not evidence that recovery or an unchanged follow-up occurred.
func serveFaultRounds(t *testing.T, core *store.Store, root, home string, now func() time.Time,
	prepare func(context.Context, int) (bool, error),
) (passes int, classified, published []int) {
	t.Helper()
	if err := SaveConfig(root, Config{Enabled: true, Port: freePort(t), RetentionDays: 7}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	options := ServeOptions{StateRoot: root, Home: home, Store: core, Now: now, SettleEvery: 3 * time.Millisecond,
		PrepareSources: func(ctx context.Context) (bool, error) {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			passes++
			if passes == 5 {
				cancel()
				return false, ctx.Err()
			}
			return prepare(ctx, passes)
		},
		Published: func() { published = append(published, passes) },
		ClassifySessions: func(ctx context.Context, index *store.Store) error {
			classified = append(classified, passes)
			_, err := sessionorigin.Reconcile(ctx, core, index, sessionorigin.ReconcileOptions{StateRoot: root, Home: home, Now: now})
			return err
		},
	}
	if err := Serve(ctx, options); err != nil || passes != 5 {
		t.Fatalf("Serve finished on pass %d: %v (%v)", passes, err, ctx.Err())
	}
	return passes, classified, published
}

// The pending-identity fixture is shared with the receiver repair candidate.
func pendingFaultFixture(t *testing.T) (deferredRecountFixture, *storetest.VFS) {
	t.Helper()
	f := newDeferredRecountFixture(t)
	faultExec(t, f.core.DB, "DROP TRIGGER receiver_constraint_wait") // Reach the production wait write without the fixture's constraint.
	_, err := f.core.SettleReceiverTelemetry(t.Context(), f.now.Add(-time.Hour), SettleAfter, true)
	if err != nil && !errors.Is(err, store.ErrTelemetrySourceIdentityPending) {
		t.Fatal(err)
	}
	primeFaultWAL(t, f.core.DB)
	return f, connectFaultCore(t, f.core, f.root)
}

func checkPendingFaultError(t *testing.T, got store.TelemetrySettleResult, err error, rule storetest.Rule) {
	t.Helper()
	requireFaultCode(t, err, rule.Code)
	if !errors.Is(err, store.ErrTelemetrySourceIdentityPending) || got != (store.TelemetrySettleResult{}) {
		t.Fatalf("want empty settlement and both I/O error and pending identity, got %+v: %v", got, err)
	}
}

func requirePendingOrder(t *testing.T, db *sql.DB, want deferredRecountState) {
	t.Helper()
	const query = `SELECT json_array(due_ms,tries,wait_inventory,wanted,done,voted,more,wait_bucket,wait_votes,hold,detail_differences)
		FROM codex_recount_threads WHERE thread=?`
	head := fmt.Sprintf("[%d,%d,%d", want.due, want.tries, want.waitInventory)
	requireFaultValue(t, db, head+","+want.order[1:], query, deferredThread)
}

func pendingAfter(before deferredRecountState, now time.Time) deferredRecountState {
	want := before.deferred(now)
	want.parents, want.children = before.parents, before.children
	return want
}

func TestTelemetryIOM1PendingWrite(t *testing.T) {
	for _, fault := range walWriteFaults {
		t.Run(fault.name, func(t *testing.T) {
			f, v := pendingFaultFixture(t)
			before := f.readState(t)
			v.Arm(fault.rule)
			previousSize := faultWALSize(t, f.root)
			result, err := f.core.SettleReceiverTelemetry(t.Context(), f.now, SettleAfter, true)
			checkPendingFaultError(t, result, err, fault.rule)
			storetest.RequireAutocommit(t, f.core.DB)
			events := requireFaultHit(t, v, fault.rule)
			if got := faultWALSize(t, f.root); fault.rule.ShortBytes > 0 {
				hit := slices.IndexFunc(events, func(e storetest.Event) bool { return e.Injected })
				if got != events[hit].Offset+int64(fault.rule.ShortBytes) || got <= previousSize {
					t.Fatalf("short write did not leave the expected torn WAL: %d -> %d, hit %+v", previousSize, got, events[hit])
				}
			} else if got != previousSize {
				t.Fatalf("write-before-bytes failure grew WAL: %d -> %d", previousSize, got)
			}
			checkDeferredState(t, "live disk after write failure", f.readState(t), before)
			crash := reopenFaultCore(t, crashFaultCopy(t, f.root))
			requirePendingOrder(t, crash.DB, before)
			requireFaultValue(t, crash.DB, "ok", "PRAGMA integrity_check")
			want := pendingAfter(before, f.now)
			faultNow := func() time.Time { return f.now }
			_, classified, published := serveFaultRounds(t, f.core, f.root, f.home, faultNow, func(ctx context.Context, pass int) (bool, error) {
				if pass == 1 {
					v.Arm(fault.rule)
				}
				if pass == 2 {
					requireFaultHit(t, v, fault.rule)
					checkDeferredState(t, "after failed startup", f.readState(t), before)
				}
				return usage.New(f.core, f.home).PrepareSourceIdentities(ctx)
			})
			if !slices.Equal(classified, []int{2}) || !slices.Equal(published, []int{2}) {
				t.Fatalf("want one classification/notification on recovery, got %v/%v", classified, published)
			}
			checkDeferredState(t, "recovered and idle", f.readState(t), want.classified())
			// Recover the pre-clean-close copy independently of the live connection.
			got, err := faultSettle(t, crash, f.now).Settle(t.Context())
			if !isSourceIdentityPendingOnly(err) || got != (store.TelemetrySettleResult{}) {
				t.Fatalf("crash recovery settlement %+v: %v", got, err)
			}
			requirePendingOrder(t, crash.DB, want)
		})
	}
}

func TestTelemetryIOM1InventoryExit(t *testing.T) {
	for _, fault := range walWriteFaults {
		t.Run(fault.name, func(t *testing.T) {
			f, v := pendingFaultFixture(t)
			due := f.now.Add(time.Second)
			faultExec(t, f.core.DB, "UPDATE codex_recount_threads SET due_ms=? WHERE thread=?", due.UnixMilli(), deferredThread)
			records, err := Decode([]byte(exportBody(codexResource, completed("fault-inventory", "10", "2"))))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Import(t.Context(), f.core, records, f.now.Add(-SettleAfter)); err != nil {
				t.Fatal(err)
			}
			before := f.readState(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if err := SaveConfig(f.root, Config{Enabled: true, Port: freePort(t), RetentionDays: 7}); err != nil {
				t.Fatal(err)
			}
			var inventory atomic.Int32
			inventoryFinished := make(chan error, 1)
			var pass int
			now := f.now
			var notifications []int
			prepare := usage.New(f.core, f.home).PrepareSourceIdentities
			err = Serve(ctx, ServeOptions{StateRoot: f.root, Home: f.home, Store: f.core, SettleEvery: 150 * time.Millisecond,
				Inventory: func(ctx context.Context) (err error) {
					if inventory.Add(1) == 1 {
						defer func() { inventoryFinished <- err }()
					}
					if err = f.core.AcceptInventory(ctx, "io-fault-inventory", 1, nil, f.now); err != nil {
						return err
					}
					return f.core.FinishInventory(ctx, "io-fault-inventory", "complete")
				},
				PrepareSources: func(ctx context.Context) (bool, error) {
					if err := ctx.Err(); err != nil {
						return false, err
					}
					pass++
					switch pass {
					case 1:
						// The startup drain starts inventory before settling.
						// Queue the completed result before the live ticker starts.
						select {
						case err := <-inventoryFinished:
							if err != nil {
								t.Errorf("fixture inventory failed: %v", err)
							}
						case <-ctx.Done():
							return false, ctx.Err()
						}
					case 2:
						v.Arm(fault.rule)
						now = due
					case 3:
						requireFaultHit(t, v, fault.rule)
						checkDeferredState(t, "after hard inventory pass", f.readState(t), before)
					case 5:
						cancel()
						return false, ctx.Err()
					}
					return prepare(ctx)
				},
				Now:       func() time.Time { return now },
				Published: func() { notifications = append(notifications, pass) },
			})
			if err != nil || inventory.Load() != 1 || pass != 5 ||
				!slices.Equal(notifications, []int{3}) {
				t.Fatalf("inventory completion: passes=%d scans=%d notifications=%v err=%v", pass, inventory.Load(), notifications, err)
			}
			checkDeferredState(t, "inventory recovery", f.readState(t), pendingAfter(before, due))
		})
	}
}

func requireLivePendingSyncPublication(t *testing.T, f deferredRecountFixture, before deferredRecountState) {
	t.Helper()
	root := crashFaultCopy(t, f.root)
	core := reopenFaultCore(t, root)
	v := connectFaultCore(t, core, root)
	reader := readFaultCore(t, root)
	prepare := usage.New(core, f.home).PrepareSourceIdentities
	_, classified, published := serveFaultRounds(t, core, root, f.home, func() time.Time { return f.now },
		func(ctx context.Context, pass int) (bool, error) {
			switch pass {
			case 1:
				v.Arm(walSyncFault.rule)
			case 2:
				requireFaultHit(t, v, walSyncFault.rule)
				requirePendingOrder(t, reader, before)
			case 3:
				requirePendingOrder(t, reader, pendingAfter(before, f.now))
			}
			return prepare(ctx)
		})
	if !slices.Equal(classified, []int{2}) || !slices.Equal(published, []int{2}) {
		t.Fatalf("live sync error notified on the wrong pass: %v/%v", classified, published)
	}
}

func TestTelemetryIOM2PendingSync(t *testing.T) {
	for _, crash := range []bool{false, true} {
		t.Run(fmt.Sprintf("crash_%t", crash), func(t *testing.T) {
			f, v := pendingFaultFixture(t)
			before := f.readState(t)
			if !crash {
				requireLivePendingSyncPublication(t, f, before)
			}
			reconciler := faultSettle(t, f.core, f.now)
			reconciler.RefreshSessions = true
			callbacks := 0
			reconciler.SessionsChanged = func(ctx context.Context) error {
				callbacks++
				return ProjectSessionIndex(ctx, f.core, f.index)
			}
			v.Arm(walSyncFault.rule)
			size := faultWALSize(t, f.root)
			result, err := reconciler.Settle(t.Context())
			requireFaultCode(t, err, walSyncFault.rule.Code)
			storetest.RequireAutocommit(t, f.core.DB)
			if !errors.Is(err, store.ErrTelemetrySourceIdentityPending) || callbacks != 0 || !reconciler.projectionPending ||
				result.Owned != 0 || result.Restored != 0 || result.Retracted != 0 {
				t.Fatalf("failed sync %+v error=%v pending=%t callbacks=%d", result, err, reconciler.projectionPending, callbacks)
			}
			events := requireFaultHit(t, v, walSyncFault.rule)
			requireWALCommitFrame(t, f.root, size, events)
			checkDeferredState(t, "live before WAL-index recovery", f.readState(t), before)
			want := pendingAfter(before, f.now)
			if crash {
				root := crashFaultCopy(t, f.root)
				core := reopenFaultCore(t, root)
				requirePendingOrder(t, core.DB, want)
				_, classified, published := serveFaultRounds(t, core, root, f.home, reconciler.Now,
					func(ctx context.Context, _ int) (bool, error) {
						return usage.New(core, f.home).PrepareSourceIdentities(ctx)
					})
				if !slices.Equal(classified, []int{1}) || !slices.Equal(published, []int{1}) {
					t.Fatalf("startup classification/notification %v/%v, want [1]/[1]", classified, published)
				}
				requirePendingOrder(t, core.DB, want)
				requireFaultValue(t, core.DB, "ok", "PRAGMA integrity_check")
				return
			}
			for pass := 1; pass <= 2; pass++ {
				got, err := reconciler.Settle(t.Context())
				if !isSourceIdentityPendingOnly(err) || got != (store.TelemetrySettleResult{Changed: pass == 1}) || callbacks != 1 {
					t.Fatalf("retry %d result=%+v err=%v callbacks=%d", pass, got, err, callbacks)
				}
			}
			requirePendingOrder(t, reopenFaultCore(t, crashFaultCopy(t, f.root)).DB, want)
		})
	}
}

func stageFaultPayments(t *testing.T, core *store.Store, home string, count int) []string {
	t.Helper()
	const prefix = "019a1234-abcd-7000-8000-"
	var threads []string
	dir := filepath.Join(home, ".codex", "sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= count; i++ {
		thread := fmt.Sprintf("%s%012d", prefix, i)
		threads = append(threads, thread)
		raw := fmt.Sprintf(`{"timestamp":"2026-10-29T07:00:00Z","type":"session_meta","payload":{"id":%q,"session_id":%q,"cwd":"/fixture"}}
{"timestamp":"2026-10-29T07:00:00Z","type":"turn_context","payload":{"turn_id":"t","model":"gpt-5"}}
{"timestamp":"2026-10-29T08:00:00Z","type":"token_usage_record","payload":{"thread_id":%q,"session_id":%q,"turn_id":"t","response_id":"logged","model":"gpt-5","usage":{"input_tokens":500,"output_tokens":5,"total_tokens":505}}}
`, thread, thread, thread, thread)
		if err := os.WriteFile(filepath.Join(dir, "rollout-2026-10-29T07-00-00-"+thread+".jsonl"), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := usage.New(core, home).Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	for i, thread := range threads {
		input, output := int64(1000+i), int64(1)
		rec := Record{Producer: "codex_exec", ProducerVersion: "0.169.0", Originator: "codex_exec", RequestID: fmt.Sprintf("io-payment-%d", i),
			Transport: "sse", EventName: "codex.sse_event", EventKind: "response.completed", ThreadID: thread, Model: "gpt-5",
			RecordAt: "2026-10-29T11:00:00Z", ObservedAt: "2026-10-29T11:00:00Z", InputTokens: &input, OutputTokens: &output}
		got, err := core.ApplyTelemetryObservations(t.Context(), []store.TelemetryObservation{Observation(rec, "receiver", receivedAt)}, nil, nil)
		if err != nil || got.Pending != 1 {
			t.Fatalf("apply payment observation: %+v: %v", got, err)
		}
	}
	recordInventory(t, core, "io-fault-after", receivedAt.Add(time.Minute))
	return threads
}

func requireFaultPayment(t *testing.T, db *sql.DB, thread string, paid bool, amount int) {
	t.Helper()
	input, output, contribution := 500, 5, 0
	if paid {
		input, output, contribution = 500+amount, 6, 1
	}
	requireFaultValue(t, db, fmt.Sprintf("[%d,%d,%d]", input, output, contribution), `SELECT json_array(
		(SELECT sum(input_tokens) FROM usage_events WHERE session_id=?1),
		(SELECT sum(output_tokens) FROM usage_events WHERE session_id=?1),
		(SELECT count(*) FROM telemetry_contributions JOIN telemetry_observations USING(observation_key) WHERE thread_id=?1))`, thread)
	requireFaultValue(t, db, "1", "SELECT count(*) FROM telemetry_observations WHERE thread_id=?", thread)
	if paid {
		requireFaultValue(t, db, "1", `SELECT count(*) FROM telemetry_contributions c
			JOIN telemetry_observations o USING(observation_key) JOIN usage_events u ON u.event_key=c.event_key
			WHERE o.thread_id=? AND u.input_tokens=? AND u.output_tokens=1`, thread, amount)
	}
}

func requireLivePaymentPublication(t *testing.T, root, home, thread string, fault walFault) {
	t.Helper()
	root = crashFaultCopy(t, root)
	core := reopenFaultCore(t, root)
	v := connectFaultCore(t, core, root)
	now := receivedAt.Add(2 * time.Minute)
	live := readFaultCore(t, root)
	_, classified, published := serveFaultRounds(t, core, root, home, func() time.Time { return now },
		func(_ context.Context, pass int) (bool, error) {
			switch pass {
			case 2:
				now = receivedAt.Add(time.Hour)
				v.Arm(fault.rule)
			case 3:
				requireFaultHit(t, v, fault.rule)
				requireFaultPayment(t, live, thread, false, 1000)
			case 4:
				requireFaultPayment(t, live, thread, true, 1000)
			}
			return false, nil
		})
	if !slices.Equal(classified, []int{1, 3}) || !slices.Equal(published, []int{1, 3}) {
		t.Fatalf("want startup and recovery classification/publication, got %v/%v", classified, published)
	}
	requireFaultPayment(t, live, thread, true, 1000)
}

const recountReviewOrderSQL = "SELECT wanted,done,voted,due_ms,tries FROM codex_recount_threads WHERE thread=?"

func TestTelemetryIOM3PaidRecount(t *testing.T) {
	for _, fault := range append(slices.Clone(walWriteFaults), walSyncFault) {
		for _, crash := range []bool{false, true} {
			if crash && fault.rule.Op != "xSync" {
				continue
			}
			t.Run(fmt.Sprintf("%s_crash_%t", fault.name, crash), func(t *testing.T) {
				core, root := openStore(t)
				home := t.TempDir()
				thread := stageFaultPayments(t, core, home, 1)[0]
				now := receivedAt.Add(2 * time.Minute)
				r := faultSettle(t, core, now)
				callbacks := 0
				r.RefreshSessions = true
				r.SessionsChanged = func(context.Context) error { callbacks++; return nil }
				if got, err := r.Settle(t.Context()); got != (store.TelemetrySettleResult{Changed: true}) || err != nil || callbacks != 1 || r.projectionPending {
					t.Fatalf("prime startup refresh %+v: %v, callbacks=%d", got, err, callbacks)
				}
				primeFaultWAL(t, core.DB)
				if !crash {
					requireLivePaymentPublication(t, root, home, thread, fault)
				}
				v := connectFaultCore(t, core, root)
				reviews := storetest.CountStatements(t, core.DB, recountReviewOrderSQL)
				live := readFaultCore(t, root)
				before := faultTableState(t, live)
				requireFaultPayment(t, live, thread, false, 1000)
				now = receivedAt.Add(time.Hour)
				r.Now = func() time.Time { return now }
				v.Arm(fault.rule)
				size := faultWALSize(t, root)
				got, err := r.Settle(t.Context())
				requireFaultCode(t, err, fault.rule.Code)
				storetest.RequireAutocommit(t, core.DB)
				if n := reviews.Load(); n != 1 {
					t.Fatalf("non-BUSY commit error executed %d recount reviews, want 1", n)
				}
				if got != (store.TelemetrySettleResult{}) || callbacks != 1 || !r.projectionPending {
					t.Fatalf("failed payment %+v callbacks=%d pending=%t", got, callbacks, r.projectionPending)
				}
				events := requireFaultHit(t, v, fault.rule)
				requireFaultSnapshot(t, live, before)
				if fault.rule.Op == "xSync" {
					requireWALCommitFrame(t, root, size, events)
				}
				if crash {
					root := crashFaultCopy(t, root)
					core := reopenFaultCore(t, root)
					requireFaultPayment(t, core.DB, thread, true, 1000)
					// A re-picked paid thread can leave the totals unchanged
					// while preventing the receiver from becoming idle.
					requireFaultValue(t, core.DB, "1", `SELECT count(*) FROM codex_recount_threads
                     WHERE thread=? AND done=wanted AND more=0 AND due_ms IS NULL`, thread)
					recovered := faultTableState(t, core.DB)
					_, classified, published := serveFaultRounds(t, core, root, home, r.Now,
						func(context.Context, int) (bool, error) { return false, nil })
					if !slices.Equal(classified, []int{1}) || !slices.Equal(published, []int{1}) {
						t.Fatalf("startup duplicated projection or notification: %v/%v", classified, published)
					}
					requireFaultPayment(t, core.DB, thread, true, 1000)
					afterStartup := faultTableState(t, core.DB)
					for _, name := range []string{"codex_recount_threads", "codex_recount_state", "telemetry_observations", "telemetry_contributions", "usage_events", "settings"} {
						if !slices.Equal(recovered[name], afterStartup[name]) {
							t.Fatalf("startup changed recovered table %s: %v -> %v", name, recovered[name], afterStartup[name])
						}
					}
					// Serve records its own startup/shutdown interval. The
					// crash copy had not run a listener before this startup.
					if len(recovered["telemetry_coverage"]) != 0 || len(afterStartup["telemetry_coverage"]) != 1 {
						t.Fatalf("coverage should gain just the startup's interval: %v -> %v", recovered["telemetry_coverage"], afterStartup["telemetry_coverage"])
					}
					requireFaultValue(t, core.DB, "[\"listening\",\"stopped\"]",
						"SELECT json_array(kind,reason) FROM telemetry_coverage")
					requireFaultValue(t, core.DB, "ok", "PRAGMA integrity_check")
					return
				}
				if fault.rule.Op == "xWrite" {
					rolledBack := reopenFaultCore(t, crashFaultCopy(t, root))
					requireFaultSnapshot(t, rolledBack.DB, before)
				}
				got, err = r.Settle(t.Context())
				if got != (store.TelemetrySettleResult{Owned: 1, Changed: true}) || err != nil || callbacks != 2 {
					t.Fatalf("payment retry %+v: %v callbacks=%d", got, err, callbacks)
				}
				got, err = r.Settle(t.Context())
				if got != (store.TelemetrySettleResult{}) || err != nil || callbacks != 2 {
					t.Fatalf("payment replay %+v: %v callbacks=%d", got, err, callbacks)
				}
				requireFaultPayment(t, reopenFaultCore(t, crashFaultCopy(t, root)).DB, thread, true, 1000)
			})
		}
	}
}

func TestTelemetryIOM4CommittedPrefix(t *testing.T) {
	for _, fault := range []walFault{walWriteFaults[0], walSyncFault} {
		t.Run(fault.name, func(t *testing.T) {
			core, root := openStore(t)
			threads := stageFaultPayments(t, core, t.TempDir(), 2)
			stageFaultOrdinary(t, core)
			now := receivedAt.Add(time.Hour)
			if _, err := core.SettleReceiverTelemetry(t.Context(), receivedAt.Add(2*time.Minute), SettleAfter, true); err != nil {
				t.Fatal(err)
			}
			primeFaultWAL(t, core.DB)
			v := connectFaultCore(t, core, root)
			rule := fault.rule
			rule.AfterSyncs = 2
			v.Arm(rule)
			r := faultSettle(t, core, now)
			callbacks := 0
			r.SessionsChanged = func(context.Context) error { callbacks++; return nil }
			got, err := r.Settle(t.Context())
			requireFaultCode(t, err, rule.Code)
			requireFaultHit(t, v, rule)
			if got != (store.TelemetrySettleResult{Owned: 2, Restored: 1, Changed: true}) || callbacks != 0 || !r.projectionPending {
				t.Fatalf("want confirmed O + R1 only, got %+v callbacks=%d pending=%t", got, callbacks, r.projectionPending)
			}
			live := readFaultCore(t, root)
			requireFaultOrdinary(t, live, true)
			requireFaultPayment(t, live, threads[0], true, 1000)
			requireFaultPayment(t, live, threads[1], false, 1001)
			got, err = r.Settle(t.Context())
			if got != (store.TelemetrySettleResult{Owned: 1, Changed: true}) || err != nil || callbacks != 1 {
				t.Fatalf("second batch retry %+v: %v callbacks=%d", got, err, callbacks)
			}
			got, err = r.Settle(t.Context())
			if got != (store.TelemetrySettleResult{}) || err != nil || callbacks != 1 {
				t.Fatalf("prefix replay %+v: %v callbacks=%d", got, err, callbacks)
			}
			reopened := reopenFaultCore(t, crashFaultCopy(t, root))
			requireFaultOrdinary(t, reopened.DB, true)
			requireFaultPayment(t, reopened.DB, threads[0], true, 1000)
			requireFaultPayment(t, reopened.DB, threads[1], true, 1001)
			requireFaultValue(t, reopened.DB, "3", "SELECT count(DISTINCT event_key) FROM telemetry_contributions")
		})
	}
}

func TestTelemetryIOM5Ordinary(t *testing.T) {
	for _, fault := range []walFault{walWriteFaults[0], walWriteFaults[1], walSyncFault} {
		t.Run(fault.name, func(t *testing.T) {
			core, root := openStore(t)
			stageFaultOrdinary(t, core)
			primeFaultWAL(t, core.DB)
			v := connectFaultCore(t, core, root)
			live := readFaultCore(t, root)
			before := faultTableState(t, live)
			now := receivedAt.Add(time.Hour)
			v.Arm(fault.rule)
			size := faultWALSize(t, root)
			got, err := core.SettleReceiverTelemetry(t.Context(), now, SettleAfter, true)
			requireFaultCode(t, err, fault.rule.Code)
			storetest.RequireAutocommit(t, core.DB)
			if got != (store.TelemetrySettleResult{}) {
				t.Fatalf("failed O exposed tentative counts %+v", got)
			}
			events := requireFaultHit(t, v, fault.rule)
			requireFaultSnapshot(t, live, before)
			recoversPaid := fault.rule.Op == "xSync"
			if recoversPaid {
				requireWALCommitFrame(t, root, size, events)
			}
			reopened := reopenFaultCore(t, crashFaultCopy(t, root))
			if !recoversPaid {
				requireFaultSnapshot(t, reopened.DB, before)
			}
			requireFaultOrdinary(t, reopened.DB, recoversPaid)
			for _, pair := range []struct {
				core *store.Store
				paid bool
			}{{core, false}, {reopened, recoversPaid}} {
				r := faultSettle(t, pair.core, now)
				got, err := r.Settle(t.Context())
				want := store.TelemetrySettleResult{}
				if !pair.paid {
					want = store.TelemetrySettleResult{Owned: 1, Restored: 1, Changed: true}
				}
				if got != want || err != nil {
					t.Fatalf("recover O: got %+v want %+v: %v", got, want, err)
				}
				requireFaultOrdinary(t, pair.core.DB, true)
				got, err = r.Settle(t.Context())
				if got != (store.TelemetrySettleResult{}) || err != nil {
					t.Fatalf("repeat O %+v: %v", got, err)
				}
			}
		})
	}
}
