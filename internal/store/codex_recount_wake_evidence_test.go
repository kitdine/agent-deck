package store

import (
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

type recountWaitOrder struct {
	wanted, done int64
	due          sql.NullInt64
	tries        int
	waitBucket   bool
}

func recountWaitOrderFor(t *testing.T, w *recountStore, thread string) recountWaitOrder {
	t.Helper()
	var order recountWaitOrder
	if err := w.db.DB.QueryRowContext(t.Context(), `SELECT wanted,done,due_ms,tries,wait_bucket FROM codex_recount_threads WHERE thread=?`, thread).
		Scan(&order.wanted, &order.done, &order.due, &order.tries, &order.waitBucket); err != nil {
		t.Fatalf("read order for %s: %v", thread, err)
	}
	return order
}

// Two threads are waiting on an unlinked projection. A third thread is also
// waiting on a projection, but for a different pair of token counts.
func projectedRecountWaiters(t *testing.T, a, b, unrelated string) *recountStore {
	t.Helper()
	w := newRecountStore(t)
	w.publish(recountThreadID(4),
		recountResponse{name: "shared projection", input: 100, output: 10, projection: true},
		recountResponse{name: "other projection", input: 200, output: 20, projection: true})
	w.observe(
		recountSeen{key: "a", thread: a, input: 100, output: 10},
		recountSeen{key: "b1", thread: b, input: 100, output: 10, at: w.now.Add(-time.Second)},
		recountSeen{key: "b2", thread: b, input: 100, output: 10},
		recountSeen{key: "other", thread: unrelated, input: 200, output: 20},
	)
	w.ripen()
	for _, thread := range []string{a, b, unrelated} {
		order := recountWaitOrderFor(t, w, thread)
		if !order.waitBucket || order.wanted != order.done || !order.due.Valid || order.due.Int64 <= w.now.UnixMilli() {
			t.Fatalf("thread %s must already be waiting on its bucket: %+v\n%s", thread, order, w.dump())
		}
	}
	return w
}

func TestCodexRecountPublicationWakesBucketWaiter(t *testing.T) {
	for _, hints := range []bool{true, false} {
		t.Run(fmt.Sprintf("hints=%t", hints), func(t *testing.T) {
			a, b, unrelated := recountThreadID(1), recountThreadID(2), recountThreadID(3)
			w := projectedRecountWaiters(t, a, b, unrelated)
			w.pass(time.Minute) // a stable review backs off without new evidence
			before := recountWaitOrderFor(t, w, b)
			if before.tries == 0 || !before.due.Valid || before.due.Int64 <= w.now.UnixMilli() {
				t.Fatalf("the neighboring waiter never backed off: %+v", before)
			}
			other := recountWaitOrderFor(t, w, unrelated)
			total := w.sum()
			if !hints {
				withoutHints(t)
			}

			// Naming the executor of an existing projection changes the evidence
			// without adding tokens or publishing either of the neighbors.
			w.publish(a, recountResponse{name: "shared projection", input: 100, output: 10})
			w.want(`SELECT count(*) FROM codex_recount_seats WHERE thread=? AND projected=1 AND digest=?`, 1,
				a, telemetryResponseDigest("shared projection"))
			if w.sum() != total {
				t.Fatalf("linking the projection billed it again:\n%s", w.dump())
			}
			after := recountWaitOrderFor(t, w, b)
			if hints {
				if after.wanted != before.wanted+1 || after.done != before.done || after.tries != 0 ||
					!after.due.Valid || after.due.Int64 > w.now.UnixMilli() {
					t.Fatalf("publication did not wake the backed-off waiter: before=%+v after=%+v\n%s", before, after, w.dump())
				}
			} else if after != before {
				t.Fatalf("without a hint the waiter must keep its fallback order: before=%+v after=%+v", before, after)
			}
			if got := recountWaitOrderFor(t, w, unrelated); got != other {
				t.Fatalf("publication also woke a different bucket: before=%+v after=%+v", other, got)
			}

			w.settle()
			if w.counted("b1") != hints || w.counted("b2") != hints {
				t.Fatalf("neighboring observations settled before the fallback: hints=%t\n%s", hints, w.dump())
			}
			w.pass(time.UnixMilli(before.due.Int64).Sub(w.now))
			if !w.counted("b1") || !w.counted("b2") || w.counted("other") || w.sum() != total+220 {
				t.Fatalf("the fallback did not leave exactly the two neighboring contributions:\n%s", w.dump())
			}
		})
	}
}

func TestCodexRecountReviewWakesOnlyOtherBucketWaiters(t *testing.T) {
	for _, hints := range []bool{true, false} {
		t.Run(fmt.Sprintf("hints=%t", hints), func(t *testing.T) {
			b, a, unrelated := recountThreadID(1), recountThreadID(2), recountThreadID(3)
			w := projectedRecountWaiters(t, a, b, unrelated)
			budget := codexRecountBudget
			codexRecountBudget = 0 // observe the durable result of each due thread
			t.Cleanup(func() { codexRecountBudget = budget })

			w.publish(b, recountResponse{name: "shared projection", input: 100, output: 10})
			w.publish(a, recountResponse{name: "separate execution", input: 50, output: 5, at: w.now.Add(-time.Hour)})
			// B consumes its publication wakeup first. Its two observations and
			// one paid response still leave an ambiguity even after A gets paid.
			w.settle()
			neighbor := recountWaitOrderFor(t, w, b)
			local := recountWaitOrderFor(t, w, a)
			other := recountWaitOrderFor(t, w, unrelated)
			if !neighbor.waitBucket || neighbor.wanted != neighbor.done || !neighbor.due.Valid || neighbor.due.Int64 <= w.now.UnixMilli() ||
				!local.waitBucket || !local.due.Valid || local.due.Int64 > w.now.UnixMilli() || w.counted("a") {
				t.Fatalf("expected a due local waiter beside a backed-off neighbor:\n%s", w.dump())
			}
			total := w.sum()
			if !hints {
				withoutHints(t)
			}

			if result := w.settle(); !result.Changed || result.Owned != 1 || !w.counted("a") || w.sum() != total+110 {
				t.Fatalf("local review did not write the shared bucket: %+v\n%s", result, w.dump())
			}
			if got := recountWaitOrderFor(t, w, a); got.wanted != local.wanted || got.done != got.wanted ||
				!got.due.Valid || got.due.Int64 <= w.now.UnixMilli() {
				t.Fatalf("the review requeued its own evidence generation: before=%+v after=%+v\n%s", local, got, w.dump())
			}
			after := recountWaitOrderFor(t, w, b)
			if hints {
				if after.wanted != neighbor.wanted+1 || after.done != neighbor.done || after.tries != 0 ||
					!after.due.Valid || after.due.Int64 > w.now.UnixMilli() {
					t.Fatalf("bucket rewrite did not wake the neighboring waiter: before=%+v after=%+v\n%s", neighbor, after, w.dump())
				}
			} else if after != neighbor {
				t.Fatalf("without a hint the still-ambiguous neighbor should wait: before=%+v after=%+v", neighbor, after)
			}
			if got := recountWaitOrderFor(t, w, unrelated); got != other {
				t.Fatalf("review also woke a different bucket: before=%+v after=%+v", other, got)
			}
			if !hints {
				w.now = time.UnixMilli(neighbor.due.Int64)
			}
			w.settle()
			if got := recountWaitOrderFor(t, w, b); got.done != after.wanted || !got.waitBucket ||
				!got.due.Valid || got.due.Int64 <= w.now.UnixMilli() || w.sum() != total+110 {
				t.Fatalf("neighbor did not review and defer the remaining ambiguity: %+v\n%s", got, w.dump())
			}
		})
	}
}

func TestCodexRecountBoundsOptimisticConflicts(t *testing.T) {
	w := newRecountStore(t)
	thread := recountThreadID(1)
	w.publish(thread, recountResponse{name: "other response", input: 50, output: 5, at: w.now.Add(-time.Hour)})
	w.observe(recountSeen{key: "a", thread: thread, input: 100, output: 10})
	w.now = w.now.Add(recountSettleAfter + time.Second)
	w.inventory()
	w.exec(`CREATE TABLE recount_other_writer(id INTEGER PRIMARY KEY)`)

	ctx := t.Context()
	writer, err := sql.Open("sqlite", w.db.path+"?_pragma=busy_timeout(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()

	// Give the reviewer several chances to retry optimistically, then
	// require it to finish even though another connection keeps writing.
	const conflictBudget = 8
	committed, blocked := 0, false
	var unexpected error
	driver := &settleDriver{
		match: "FROM codex_recount_threads WHERE thread=?",
		afterRead: func() {
			// This independent SQLite connection can commit against a WAL
			// snapshot but not against a writer. Stop after enough commits to
			// detect a missing bound without making the test wait for timeouts.
			if blocked || unexpected != nil || committed >= conflictBudget {
				return
			}
			_, err := writer.ExecContext(ctx, `INSERT INTO recount_other_writer DEFAULT VALUES`)
			if err == nil {
				committed++
			} else if busy, ok := err.(*sqlite.Error); ok && busy.Code() == sqlite3.SQLITE_BUSY {
				blocked = true
			} else {
				unexpected = err
			}
		},
	}
	name := fmt.Sprintf("recount-conflicts-%p", driver)
	sql.Register(name, driver)
	reviewer, err := sql.Open(name, w.db.path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer reviewer.Close()

	var result TelemetrySettleResult
	if err := (&Store{DB: reviewer}).recountCodexThread(ctx, thread, w.now, recountSettleAfter, &codexSourceView{}, &result); err != nil {
		t.Fatalf("review failed under continuing writes: %v", err)
	}
	if unexpected != nil || committed == 0 || committed >= conflictBudget || !blocked {
		t.Fatalf("review did not reserve a writer after bounded conflicts: competing commits=%d (limit %d), writer blocked=%t, error=%v",
			committed, conflictBudget, blocked, unexpected)
	}
	t.Logf("competing commits before the reviewer reserved the writer: %d", committed)
	w.want(`SELECT count(*) FROM recount_other_writer`, committed)
	if !result.Changed || result.Owned != 1 || !w.counted("a") || w.sum() != 165 {
		t.Fatalf("stale attempts and reserved review did not settle once: %+v\n%s", result, w.dump())
	}
	w.check()
}

func TestCodexRecountSeatProtection(t *testing.T) {
	w := newRecountStore(t)
	thread := recountThreadID(1)
	w.observe(recountSeen{key: "owner", thread: thread, input: 100, output: 10})
	w.ripen()
	w.publish(thread,
		recountResponse{name: "represented", input: 100, output: 10, cached: 1},
		recountResponse{name: "held", input: 100, output: 10, cached: 2},
		recountResponse{name: "also held", input: 100, output: 10, cached: 3},
	)
	// The empty sentinel can be shared by held responses.
	w.want(`SELECT count(*) FROM codex_recount_seats WHERE counted_by='' AND held=1`, 2)
	w.want(`SELECT count(*) FROM codex_recount_seats WHERE counted_by='owner'`, 1)

	t.Run("unique_slot", func(t *testing.T) {
		_, err := w.db.DB.ExecContext(t.Context(), `UPDATE codex_recount_seats SET counted_by='owner',held=0 WHERE digest=?`,
			telemetryResponseDigest("held"))
		var constraint *sqlite.Error
		if !errors.As(err, &constraint) || constraint.Code() != sqlite3.SQLITE_CONSTRAINT_UNIQUE {
			t.Fatalf("second claim of the same counted observation: got %v, want SQLITE_CONSTRAINT_UNIQUE", err)
		}
	})
	t.Run("invalid_reference", func(t *testing.T) {
		ctx := t.Context()
		tx, err := w.db.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		// Keep the response facts and seat consistent and all nonempty
		// references unique. Only the named observation is missing.
		if _, err := tx.ExecContext(ctx, `UPDATE codex_recount_seats SET counted_by='missing' WHERE counted_by='owner'`); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE usage_request_facts SET facts_json=json_set(facts_json,'$.codex_rollout.counted_by','missing')
			WHERE json_extract(facts_json,'$.codex_rollout.counted_by')='owner'`); err != nil {
			t.Fatal(err)
		}
		if err := ValidateCodexRecount(ctx, tx); !errors.Is(err, errCodexRecountDamaged) {
			t.Fatalf("consistent but dangling reference was accepted: %v", err)
		}
	})
}

func TestCodexRecountPlacementsAcrossBatchBoundary(t *testing.T) {
	w := newRecountStore(t)
	thread := recountThreadID(1)
	w.observe(recountSeen{key: "first", thread: thread, input: 100, output: 10})
	w.ripen()

	old := w.now.Add(-time.Hour)
	w.publish(thread,
		recountResponse{name: "represented", input: 100, output: 10, cached: 1, at: old},
		recountResponse{name: "held first", input: 100, output: 10, cached: 2, at: old},
		recountResponse{name: "held second", input: 100, output: 10, cached: 3, at: old},
	)
	w.want(`SELECT count(*) FROM codex_recount_seats WHERE held=1`, 2)
	wantTotal := w.sum()

	// Fill the first batch with additions. At least one observation that
	// could resolve a held response will still lack a contribution.
	var late []recountSeen
	for i := range codexRecountBatchSize - 1 {
		late = append(late, recountSeen{key: fmt.Sprintf("earlier-%03d", i), thread: thread, input: 200 + int64(i), output: 10})
	}
	late = append(late,
		recountSeen{key: "late-a", thread: thread, input: 100, output: 10, at: w.now.Add(-time.Second)},
		recountSeen{key: "late-b", thread: thread, input: 100, output: 10},
	)
	w.observe(late...)
	w.now = w.now.Add(recountSettleAfter + time.Second)
	w.inventory()

	budget := codexRecountBudget
	codexRecountBudget = 0
	t.Cleanup(func() { codexRecountBudget = budget })
	if result := w.settle(); result.Owned != codexRecountBatchSize {
		t.Fatalf("first batch did not commit the additions before placing responses: %+v\n%s", result, w.dump())
	}
	w.want(`SELECT more FROM codex_recount_threads WHERE thread=?`, 1, thread)
	w.want(`SELECT count(*) FROM codex_recount_seats WHERE held=1`, 2)

	w.reopen()
	d := new(spanDriver)
	s := d.open(t, w)
	if result, err := s.SettleTelemetry(t.Context(), w.now, recountSettleAfter); err != nil || result.Owned != 1 || !result.Changed {
		t.Fatalf("resumed review did not finish the remaining addition and placements: %+v, %v\n%s", result, err, w.dump())
	}
	w.check()
	if early := d.hits(countedSpanSQL); early != 0 {
		t.Fatalf("placements and count prepared %d early spans, want 0", early)
	}
	w.want(`SELECT count(*) FROM codex_recount_seats WHERE held=1`, 0)
	for _, key := range []string{"first", "late-a", "late-b"} {
		if !w.counted(key) {
			t.Fatalf("observation %s was not counted", key)
		}
		w.want(`SELECT count(*) FROM codex_recount_seats WHERE counted_by=?`, 1, key)
	}
	w.want(`SELECT count(*) FROM usage_events WHERE event_key GLOB 'codex:response:*'
	  AND input_tokens=0 AND cached_input_tokens=0 AND output_tokens=0 AND cache_write_tokens=0`, 3)
	for _, seen := range late {
		wantTotal += seen.input + seen.output
	}
	if total := w.sum(); total != wantTotal {
		t.Fatalf("total after placing the responses = %d, want %d", total, wantTotal)
	}
	w.state("complete")
}
