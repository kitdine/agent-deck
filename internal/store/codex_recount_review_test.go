package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// mismatch records one request with different input counts on the two sides, as
// the first pair in its thread that nothing else matches.
func (w *recountStore) mismatch(n int, at time.Time, version string) {
	w.t.Helper()
	w.observe(recountSeen{key: fmt.Sprintf("s%02d", n), thread: recountThreadID(n), input: 100, output: 10, at: at, version: version})
	w.publish(recountThreadID(n), recountResponse{name: fmt.Sprint("s", n), input: 120, output: 10, at: at.Add(30 * time.Second)})
}

func (w *recountStore) passes(n int, d time.Duration) {
	w.t.Helper()
	for range n {
		w.pass(d)
	}
}

func TestCodexRecountStoredSuspects(t *testing.T) {
	thread := recountThreadID(1)
	t.Run("window", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			gap     time.Duration
			model   string
			suspect bool
		}{
			{"a minute later", time.Minute, "gpt-5", true},
			{"more than a minute later", time.Minute + time.Second, "gpt-5", false},
			{"a second before", -time.Second, "gpt-5", true},
			{"more than a second before", -2 * time.Second, "gpt-5", false},
			{"another model", 0, "gpt-6", false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				w := newRecountStore(t)
				w.observe(recountSeen{key: "a", thread: thread, input: 100, output: 10})
				w.publish(thread, recountResponse{name: "r", input: 120, output: 10, model: tc.model, at: w.now.Add(tc.gap)})
				if s := w.status(); s.HeldRequests["suspect"] != 0 {
					t.Fatal("a pair was formed before the record was old enough")
				}
				w.ripen()
				if w.counted("a") == tc.suspect || w.status().HeldRequests["suspect"] != int64(boolInt(tc.suspect)) {
					t.Fatalf("suspect = %t, want %t\n%s", !w.counted("a"), tc.suspect, w.dump())
				}
			})
		}
	})
	t.Run("all in the window", func(t *testing.T) {
		w := newRecountStore(t)
		w.listen(w.now.Add(-time.Hour), time.Time{})
		w.observe(recountSeen{key: "a", thread: thread, input: 100, output: 10}, recountSeen{key: "b", thread: thread, input: 101, output: 10, at: w.now.Add(10 * time.Second)})
		w.publish(thread, recountResponse{name: "r", input: 120, output: 10, at: w.now.Add(30 * time.Second)})
		w.now = w.now.Add(10 * time.Second)
		w.ripen()
		check := func() {
			t.Helper()
			w.want(`SELECT count(*) FROM codex_recount_suspects`, 2)
			w.want(`SELECT count(*) FROM codex_recount_suspects WHERE recorded_at IS NOT NULL`, 1)
			if s := w.state("waiting"); s.HeldRequests["suspect"] != 2 || w.counted("a") || w.counted("b") {
				t.Fatalf("status %+v\n%s", s, w.dump())
			}
		}
		check()
		w.reopen()
		w.exec(`UPDATE codex_recount_threads SET due_ms=0`)
		w.settle()
		check()
		// The response of one arrives. The other can still be the mismatch.
		w.publish(thread, recountResponse{name: "match", input: 100, output: 10})
		w.settle()
		if w.counted("b") || w.int(`SELECT count(*) FROM codex_recount_suspects WHERE observation_key='b' AND recorded_at IS NOT NULL`) != 1 {
			t.Fatalf("the remaining suspect was not kept\n%s", w.dump())
		}
		w.want(`SELECT count(*) FROM telemetry_observations WHERE observation_key='a' AND reason='jsonl_count_matched'`, 1)
	})
	t.Run("open listener", func(t *testing.T) {
		// Ten minutes after the response its telemetry would have arrived. The
		// review for that comes by itself.
		w := newRecountStore(t)
		at := w.now
		w.listen(at.Add(-time.Hour), time.Time{})
		w.mismatch(1, at, recountVersion)
		w.ripen()
		w.want(`SELECT due_ms FROM codex_recount_threads`, int(at.Add(30*time.Second+recountSettleAfter).UnixMilli()))
	})
	stops := func(t *testing.T, pairs int, setup func(w *recountStore, n int) (time.Time, string)) *recountStore {
		w := newRecountStore(t)
		w.listen(w.now.Add(-30*24*time.Hour), time.Time{})
		for n := range pairs {
			at, version := setup(w, n)
			w.mismatch(n, at, version)
		}
		w.ripen()
		w.passes(12, time.Minute)
		return w
	}
	together := func(w *recountStore, n int) (time.Time, string) { return w.now, recountVersion }
	t.Run("nine", func(t *testing.T) {
		w := stops(t, 9, together)
		if s := w.state("waiting"); s.HeldRequests["suspect"] != 9 {
			t.Fatalf("suspects below the limit are not visible: %+v", s)
		}
	})
	t.Run("ten", func(t *testing.T) {
		w := stops(t, 10, together)
		if s := w.state("stopped"); len(s.Stops) != 1 || s.Stops[0].Scope != recountVersion || s.Stops[0].Reason != "repeated_mismatch" {
			t.Fatalf("stops %+v\n%s", s.Stops, w.dump())
		}
		// Only this version. The stop stays when the coverage changes later.
		w.exec(`UPDATE telemetry_coverage SET ended_at='unknown'`)
		w.reopen()
		w.publish(recountThreadID(50), recountResponse{name: "other", input: 50, output: 5, at: w.now.Add(-time.Hour)})
		w.observe(recountSeen{key: "same", thread: recountThreadID(50), input: 100, output: 10},
			recountSeen{key: "next", thread: recountThreadID(50), input: 200, output: 10, version: "0.170.0"})
		w.ripen()
		if w.counted("same") || !w.counted("next") {
			t.Fatalf("a stop of one version\n%s", w.dump())
		}
		w.state("stopped")
	})
	t.Run("another version", func(t *testing.T) {
		w := stops(t, 10, func(w *recountStore, n int) (time.Time, string) {
			return w.now, map[bool]string{true: "0.170.0", false: recountVersion}[n == 0]
		})
		w.state("waiting")
	})
	t.Run("over nine days", func(t *testing.T) {
		w := stops(t, 10, func(w *recountStore, n int) (time.Time, string) {
			return w.now.Add(-time.Duration(n) * 24 * time.Hour), recountVersion
		})
		w.state("waiting")
	})
	t.Run("within seven days long ago", func(t *testing.T) {
		w := stops(t, 10, func(w *recountStore, n int) (time.Time, string) {
			return w.now.Add(-20*24*time.Hour + time.Duration(n)*168*time.Hour/9), recountVersion
		})
		w.state("stopped")
	})
	t.Run("listener lost", func(t *testing.T) {
		// One response fell into a listener whose end nobody recorded, so its
		// telemetry can be lost.
		w := newRecountStore(t)
		start := w.now
		w.listen(start.Add(-time.Hour), start.Add(time.Hour))
		for n := range 9 {
			w.mismatch(n, start, recountVersion)
		}
		w.now = start.Add(3 * time.Hour)
		w.exec(`INSERT INTO telemetry_coverage(kind,started_at,ended_at,reason) VALUES('listening',?,'unknown','')`, formatTelemetryTime(w.now.Add(-time.Hour)))
		w.mismatch(9, w.now, recountVersion)
		w.ripen()
		w.passes(12, time.Minute)
		if s := w.state("waiting"); s.HeldRequests["suspect"] != 10 {
			t.Fatalf("status %+v\n%s", s, w.dump())
		}
		// A known loss covers every pair near it.
		w.exec(`UPDATE telemetry_coverage SET ended_at=? WHERE ended_at='unknown'`, formatTelemetryTime(w.now))
		w.exec(`INSERT INTO telemetry_coverage(kind,started_at,ended_at,reason) VALUES('gap',?,?,'')`, formatTelemetryTime(start.Add(10*time.Minute)), formatTelemetryTime(start.Add(11*time.Minute)))
		w.exec(`UPDATE codex_recount_threads SET due_ms=0`)
		w.settle()
		w.state("waiting")
		w.exec(`DELETE FROM telemetry_coverage WHERE kind='gap'`)
		w.exec(`UPDATE codex_recount_threads SET due_ms=0`)
		w.settle()
		w.state("stopped")
	})
	for _, hints := range []bool{true, false} {
		t.Run(fmt.Sprintf("projection arrives/hints=%t", hints), func(t *testing.T) {
			if !hints {
				withoutHints(t)
			}
			// Once a projection was seen with these counts, the pair is no sign
			// of a mismatch any more.
			w := newRecountStore(t)
			a, b, parent := recountThreadID(2), recountThreadID(1), recountThreadID(3)
			w.mismatch(1, w.now, recountVersion)
			w.ripen()
			w.pass(time.Minute)
			w.want(`SELECT count(*) FROM codex_recount_threads WHERE thread=? AND done=wanted AND wait_inventory+wait_bucket+wait_votes=0 AND due_ms>?`, 1, b, w.now.UnixMilli())
			if s := w.state("waiting"); s.HeldRequests["suspect"] != 1 {
				t.Fatalf("setup %+v", s)
			}
			w.publish(parent, recountResponse{name: "g", input: 100, output: 10, projection: true})
			w.publish(a, recountResponse{name: "g", input: 100, output: 10})
			before := w.sum()
			w.settle()
			if w.counted("s01") != hints {
				t.Fatalf("counted at once = %t, want %t\n%s", w.counted("s01"), hints, w.dump())
			}
			w.passes(10, time.Minute)
			if !w.counted("s01") || w.sum() != before+110 {
				t.Fatalf("not settled within ten minutes\n%s", w.dump())
			}
			w.want(`SELECT count(*) FROM codex_recount_suspects`, 0)
			w.state("complete")
		})
	}
}

func TestCodexRecountStoredStops(t *testing.T) {
	thread := recountThreadID(1)
	stopped := func(w *recountStore, want int) {
		w.t.Helper()
		if n := w.int(`SELECT count(*) FROM codex_recount_stops WHERE scope='*' AND reason='response_mismatch'`); n != want {
			w.t.Fatalf("%d stops, want %d\n%s", n, want, w.dump())
		}
	}
	for _, tc := range []struct {
		name string
		seen recountSeen
		want int
	}{
		{"input", recountSeen{input: 101, output: 10}, 1},
		{"output", recountSeen{input: 100, output: 11}, 1},
		{"without record time", recountSeen{input: 101, output: 10, unrecorded: true}, 1},
		{"equal", recountSeen{input: 100, output: 10}, 0},
		{"cache only", recountSeen{input: 100, output: 10, cached: 1}, 0},
		{"imported", recountSeen{input: 101, output: 10, source: "import"}, 0},
		{"another response", recountSeen{input: 101, output: 10, response: "else"}, 0},
	} {
		seen := tc.seen
		seen.key, seen.thread = "o", thread
		if seen.response == "" {
			seen.response = "r"
		}
		response := recountResponse{name: "r", input: 100, output: 10}
		t.Run("received/"+tc.name, func(t *testing.T) {
			w := newRecountStore(t)
			w.publish(thread, response)
			w.observe(seen)
			stopped(w, tc.want)
			w.observe(seen)
			stopped(w, tc.want)
		})
		t.Run("published/"+tc.name, func(t *testing.T) {
			w := newRecountStore(t)
			w.observe(seen)
			stopped(w, 0)
			w.publish(thread, response)
			stopped(w, tc.want)
		})
		t.Run("reviewed/"+tc.name, func(t *testing.T) {
			w := newRecountStore(t)
			w.publish(thread, response)
			w.observe(seen, recountSeen{key: "due", thread: thread, input: 7, output: 7})
			w.exec(`DELETE FROM codex_recount_stops`)
			w.exec(`UPDATE codex_recount_threads SET due_ms=0`)
			w.settle()
			stopped(w, tc.want)
		})
	}
	t.Run("nothing committed", func(t *testing.T) {
		w := newRecountStore(t)
		w.publish(thread, recountResponse{name: "r", input: 100, output: 10})
		record := w.record(recountSeen{key: "o", thread: thread, response: "r", input: 101, output: 10})
		if _, err := w.db.ApplyTelemetryObservations(t.Context(), []TelemetryObservation{record}, &TelemetryCursor{Segment: 7}, &TelemetryCursor{Segment: 8}); !errors.Is(err, ErrTelemetryCursorMoved) {
			t.Fatalf("err %v", err)
		}
		stopped(w, 0)
		w.exec(`CREATE TRIGGER fail BEFORE UPDATE ON telemetry_journal_cursor BEGIN SELECT RAISE(ABORT,'late failure'); END`)
		if _, err := w.db.ApplyTelemetryObservations(t.Context(), []TelemetryObservation{record}, &TelemetryCursor{}, &TelemetryCursor{Segment: 1}); err == nil {
			t.Fatal("the batch did not fail")
		}
		stopped(w, 0)
		w.want(`SELECT count(*) FROM telemetry_observations`, 0)
		w.exec(`DROP TRIGGER fail`)
		incomplete := record
		incomplete.Key, incomplete.OutputTokens = "partial", nil
		if _, err := w.db.ApplyTelemetryObservations(t.Context(), []TelemetryObservation{incomplete}, nil, nil); err != nil {
			t.Fatal(err)
		}
		stopped(w, 0)
	})
	t.Run("what a stop covers", func(t *testing.T) {
		w := newRecountStore(t)
		background, sticky, parent := recountThreadID(2), recountThreadID(3), recountThreadID(4)
		w.publish(thread, recountResponse{name: "r", input: 100, output: 10, at: w.now.Add(-time.Hour)})
		w.publish(parent, recountResponse{name: "g", input: 300, output: 10, projection: true, at: w.now.Add(-time.Hour)})
		w.observe(recountSeen{key: "mismatch", thread: thread, response: "r", input: 101, output: 10},
			recountSeen{key: "short", thread: thread, input: 200, output: 10},
			recountSeen{key: "alone", thread: background, input: 200, output: 10},
			recountSeen{key: "shared", thread: sticky, input: 300, output: 10}, recountSeen{key: "shared2", thread: sticky, input: 300, output: 10, at: w.now.Add(time.Second)})
		w.now = w.now.Add(time.Second)
		w.ripen()
		if w.counted("short") || w.counted("shared") || w.counted("shared2") {
			t.Fatalf("counted after a stop\n%s", w.dump())
		}
		if !w.counted("alone") {
			t.Fatalf("a thread without a transcript is not counted by comparison\n%s", w.dump())
		}
		if s := w.state("stopped"); s.Stops[0].Scope != "all" {
			t.Fatalf("status %+v", s)
		}
		// Transcripts are not affected.
		before := w.sum()
		w.publish(background, recountResponse{name: "late", input: 200, output: 10, at: w.now.Add(-48 * time.Hour)})
		if w.sum() != before {
			t.Fatalf("a covered response added usage\n%s", w.dump())
		}
		w.want(`SELECT count(*) FROM codex_recount_seats WHERE counted_by='alone'`, 1)
		w.publish(background, recountResponse{name: "equal", input: 200, output: 10, at: w.now.Add(-recountSettleAfter - time.Second)})
		if w.sum() != before+210 {
			t.Fatalf("a takeover and a release did not work after a stop: %d\n%s", w.sum()-before, w.dump())
		}
		w.want(`SELECT count(*) FROM codex_recount_seats WHERE counted_by<>'' OR held=1`, 0)
		w.reopen()
		w.pass(time.Hour)
		w.state("stopped")
	})
	t.Run("rule revision", func(t *testing.T) {
		w := newRecountStore(t)
		w.publish(thread, recountResponse{name: "other", input: 50, output: 5, at: w.now.Add(-time.Hour)})
		w.observe(recountSeen{key: "a", thread: thread, input: 100, output: 10})
		w.exec(`INSERT INTO codex_recount_stops(scope,reason,rule,stopped_at,evidence) VALUES('*','response_mismatch',1,'2026-12-01T00:00:00Z','[]')`)
		w.exec(`INSERT INTO codex_recount_suspects(observation_key,thread,version,observed_at) VALUES('a',?,?,?)`, thread, recountVersion, formatTelemetryTime(w.now))
		w.ripen()
		w.reopen()
		if w.settle(); w.counted("a") {
			t.Fatal("a restart cleared the stop")
		}
		w.exec(`UPDATE codex_recount_state SET rule=0`)
		if w.settle(); !w.counted("a") {
			t.Fatalf("new rules did not review the thread again\n%s", w.dump())
		}
		w.want(`SELECT rule FROM codex_recount_state`, codexRecountRule)
		w.state("complete")
	})
	t.Run("newer program", func(t *testing.T) {
		w := newRecountStore(t)
		w.exec(`UPDATE codex_recount_state SET rule=?`, codexRecountRule+1)
		w.listen(w.now.Add(-time.Hour), time.Time{})
		for n := range 10 {
			w.mismatch(n, w.now, recountVersion)
		}
		w.publish(recountThreadID(20), recountResponse{name: "r", input: 100, output: 10})
		w.observe(recountSeen{key: "o", thread: recountThreadID(20), response: "r", input: 101, output: 10})
		w.ripen()
		w.passes(12, time.Minute)
		w.want(`SELECT (SELECT count(*) FROM codex_recount_suspects)+(SELECT count(*) FROM codex_recount_stops)+(SELECT count(*) FROM codex_recount_threads WHERE voted<>0)`, 0)
		w.want(`SELECT count(*) FROM telemetry_observations WHERE state='otel_owned'`, 0)
		w.state("stopped")
	})
}

func TestSettleTelemetryRecountsWithoutPending(t *testing.T) {
	thread := recountThreadID(1)
	// An earlier version settled the record because its thread has a
	// transcript, and never compared the counts.
	setup := func(t *testing.T) *recountStore {
		w := newRecountStore(t)
		w.publish(thread, recountResponse{name: "other", input: 50, output: 5, at: w.now.Add(-time.Hour)})
		w.observe(recountSeen{key: "a", thread: thread, input: 100, output: 10})
		w.exec(`UPDATE telemetry_observations SET state='jsonl_owned',reason='jsonl_overlap_suppressed'`)
		w.exec(`DELETE FROM codex_recount_threads`)
		w.exec(`UPDATE codex_recount_state SET seeded=0,seed_cursor=0,seed_bound=NULL`)
		w.now = w.now.Add(recountSettleAfter + time.Second)
		return w
	}
	t.Run("inventory requested", func(t *testing.T) {
		w := setup(t)
		w.settle()
		needed, err := w.db.TelemetryNeedsInventory(t.Context(), w.now, recountSettleAfter)
		if err != nil || !needed || w.counted("a") {
			t.Fatalf("needs an inventory = %t (%v)\n%s", needed, err, w.dump())
		}
		w.inventory()
		if needed, err := w.db.TelemetryNeedsInventory(t.Context(), w.now, recountSettleAfter); err != nil || needed {
			t.Fatalf("asks for another inventory: %t %v", needed, err)
		}
		if result := w.settle(); !w.counted("a") || result.Owned != 1 || !result.Changed {
			t.Fatalf("result %+v\n%s", result, w.dump())
		}
		if needed, err := w.db.TelemetryNeedsInventory(t.Context(), w.now.Add(time.Hour), recountSettleAfter); err != nil || needed {
			t.Fatalf("a settled database asks for an inventory: %t %v", needed, err)
		}
	})
	t.Run("legacy", func(t *testing.T) {
		w := setup(t)
		w.legacy(thread, "legacy", 300)
		w.inventory()
		if w.settle(); w.counted("a") || w.status().HeldRequests["legacy"] != 1 {
			t.Fatalf("counted\n%s", w.dump())
		}
	})
	t.Run("identity", func(t *testing.T) {
		w := setup(t)
		w.inventory()
		w.exec(`UPDATE usage_source_files SET thread_id=NULL`)
		if _, err := w.db.SettleTelemetry(t.Context(), w.now, recountSettleAfter); !errors.Is(err, ErrTelemetrySourceIdentityPending) || w.counted("a") {
			t.Fatalf("err %v\n%s", err, w.dump())
		}
		w.state("waiting")
	})
}

// Imported records never take part. After a transcript they end at once, and no
// order is kept for them.
func TestCodexRecountLeavesImportsAlone(t *testing.T) {
	thread := recountThreadID(1)
	w := newRecountStore(t)
	w.publish(thread, recountResponse{name: "logged", input: 50, output: 5, at: w.now.Add(-time.Hour)})
	w.observe(recountSeen{key: "imported", source: "import", thread: thread, input: 100, output: 10})
	w.ripen()
	w.want(`SELECT count(*) FROM telemetry_observations WHERE state='jsonl_owned' AND reason=?`, 1, telemetryOverlapReason)
	w.want(`SELECT count(*) FROM codex_recount_threads WHERE due_ms IS NOT NULL`, 0)
	w.state("complete")
}

// Telemetry that an earlier version left to a transcript is counted like that
// of any telemetry-only session once the thread has none, also after a stop.
func TestCodexRecountWithoutTranscriptIgnoresStops(t *testing.T) {
	w := newRecountStore(t)
	w.observe(recountSeen{key: "a", thread: recountThreadID(1), input: 100, output: 10})
	w.exec(`UPDATE telemetry_observations SET state='jsonl_owned',reason='jsonl_evidence'`)
	w.exec(`INSERT INTO codex_recount_stops(scope,reason,rule,stopped_at,evidence) VALUES('*','response_mismatch',1,'2026-12-01T00:00:00Z','[]')`)
	w.ripen()
	w.want(`SELECT count(*) FROM telemetry_observations WHERE state='otel_owned' AND reason=?`, 1, telemetryBackgroundReason)
	w.want(`SELECT count(*) FROM codex_recount_state WHERE added=0`, 1)
	w.want(`SELECT count(*) FROM telemetry_sessions`, 1)
}

func TestCodexRecountResume(t *testing.T) {
	x, y := recountThreadID(1), recountThreadID(2)
	stepwise := func(t *testing.T) {
		budget := codexRecountBudget
		codexRecountBudget = 0
		t.Cleanup(func() { codexRecountBudget = budget })
	}
	t.Run("600 changes", func(t *testing.T) {
		stepwise(t)
		w := newRecountStore(t)
		w.quiet = true
		old := w.now.Add(-time.Hour)
		var first, late []recountSeen
		var logs, others []recountResponse
		seen := func(key string, input int64) recountSeen {
			return recountSeen{key: key, thread: x, input: input, output: 1}
		}
		for i := range int64(60) { // released: an earlier version counted a request twice, which left no place
			first = append(first, seen(fmt.Sprint("r", i), 10_000+i))
			logs = append(logs, recountResponse{name: fmt.Sprint("double", i), input: 10_000 + i, output: 1, at: old, counted: true})
			others = append(others, recountResponse{name: fmt.Sprint("released", i), input: 10_000 + i, output: 1, at: old})
			late = append(late, seen(fmt.Sprint("R", i), 10_000+i))
		}
		for i := range int64(40) { // placed: the second of two responses gets its own record late
			first = append(first, seen(fmt.Sprint("p", i), 20_000+i))
			logs = append(logs, recountResponse{name: fmt.Sprint("one", i), input: 20_000 + i, output: 1, cached: 1, at: old},
				recountResponse{name: fmt.Sprint("two", i), input: 20_000 + i, output: 1, cached: 2, at: old})
			late = append(late, seen(fmt.Sprint("P", i), 20_000+i))
		}
		for i := range int64(250) {
			logs = append(logs, recountResponse{name: fmt.Sprint("covered", i), input: 30_000 + i, output: 1, at: old})
			late = append(late, seen(fmt.Sprint("c", i), 30_000+i), seen(fmt.Sprint("m", i), 40_000+i))
		}
		w.observe(first...)
		w.ripen()
		w.want(`SELECT count(*) FROM telemetry_observations WHERE state='otel_owned'`, 100)
		w.publish(x, logs...)
		w.exec(`INSERT INTO codex_recount_seats(digest,thread,input_tokens,output_tokens,projected)
			SELECT substr(event_key,16,64),session_id,input_tokens,output_tokens,1 FROM usage_events WHERE event_key GLOB 'codex:response:*' AND input_tokens BETWEEN 10000 AND 10059`)
		w.publish(y, others...)
		w.want(`SELECT count(*) FROM codex_recount_seats WHERE held=1`, 40)
		w.want(`SELECT count(*) FROM codex_recount_seats WHERE counted_by<>''`, 100)
		w.quiet = false
		for w.status().State == "running" {
			w.settle()
		}
		for i := range late {
			late[i].at = w.now
		}
		w.observe(late...)
		w.now = w.now.Add(recountSettleAfter + time.Second)
		w.inventory()
		// A record that is still too young must not delay the rest.
		w.observe(recountSeen{key: "young", thread: x, input: 9, output: 9})
		w.exec(`UPDATE codex_recount_threads SET due_ms=NULL,done=wanted,more=0 WHERE thread<>?`, x)
		w.exec(`UPDATE codex_recount_threads SET due_ms=0 WHERE thread=?`, x)
		before := w.sum()
		w.quiet = true // the other thread has no order on purpose
		var steps []string
		for n := range 3 {
			w.settle()
			steps = append(steps, i3Dump(t, w.db.DB, `SELECT (SELECT 60-count(*) FROM codex_recount_seats WHERE thread='`+y+`' AND counted_by<>'')||' '||
				(SELECT count(*) FROM telemetry_observations WHERE reason='jsonl_request_missing')||' '||
				(SELECT count(*) FROM codex_recount_seats WHERE thread='`+x+`' AND counted_by<>'')||' '||
				(SELECT count(*) FROM telemetry_observations WHERE reason='jsonl_count_matched')`))
			w.want(`SELECT more FROM codex_recount_threads WHERE thread=?`, boolInt(n < 2), x)
			if n < 2 {
				w.want(`SELECT due_ms FROM codex_recount_threads WHERE thread=?`, int(w.now.UnixMilli()), x)
				w.want(`SELECT count(*) FROM codex_recount_threads WHERE thread=? AND done<wanted`, 1, x)
				w.state("running")
			}
			w.reopen()
		}
		// Released first, then counted, then placed, then the bookkeeping.
		if got, want := strings.Join(steps, "; "), "60 196 40 0; 60 290 80 122; 60 290 80 310"; got != want {
			t.Fatalf("batches %s, want %s", got, want)
		}
		if added := w.sum() - before; added != 60*10_001+59*30+250*40_001+249*125+40*20_001+39*20 {
			t.Fatalf("added %d", added)
		}
		w.want(`SELECT count(*) FROM codex_recount_seats WHERE held=1`, 0)
		w.quiet = false
		w.state("waiting") // for the young record
	})
	for _, other := range []bool{false, true} {
		t.Run(fmt.Sprintf("without new evidence/other stop=%t", other), func(t *testing.T) {
			stepwise(t)
			w := newRecountStore(t)
			w.publish(x, recountResponse{name: "other", input: 50, output: 5, at: w.now.Add(-time.Hour)})
			var seen []recountSeen
			for i := range int64(257) {
				seen = append(seen, recountSeen{key: fmt.Sprintf("m%03d", i), thread: x, input: 1000 + i, output: 1})
			}
			w.observe(seen...)
			w.now = w.now.Add(time.Minute)
			w.inventory()
			w.exec(`UPDATE codex_recount_threads SET due_ms=0`)
			w.settle()
			w.want(`SELECT done=wanted FROM codex_recount_threads`, 1)
			state := "running"
			if other {
				w.exec(`INSERT INTO codex_recount_stops(scope,reason,rule,stopped_at,evidence) VALUES('0.1.0','repeated_mismatch',1,'2026-12-01T00:00:00Z','[]')`)
				state = "stopped"
			}
			w.now = w.now.Add(recountSettleAfter)
			w.settle()
			w.want(`SELECT count(*) FROM telemetry_observations WHERE state='otel_owned'`, 256)
			w.want(`SELECT count(*) FROM codex_recount_threads WHERE more=1 AND done=wanted`, 1)
			w.state(state)
			w.reopen()
			w.settle()
			w.want(`SELECT count(*) FROM telemetry_observations WHERE state='otel_owned'`, 257)
			w.want(`SELECT count(*) FROM codex_recount_threads WHERE more=0 AND due_ms IS NULL`, 1)
			if !other {
				w.state("complete")
			}
		})
	}
	t.Run("two processes", func(t *testing.T) {
		w := newRecountStore(t)
		for n := range 20 {
			w.publish(recountThreadID(n), recountResponse{name: fmt.Sprint("other", n), input: 50, output: 5, at: w.now.Add(-time.Hour)})
			w.observe(recountSeen{key: fmt.Sprint("o", n), thread: recountThreadID(n), input: 100, output: 10})
		}
		w.now = w.now.Add(recountSettleAfter + time.Second)
		w.inventory()
		second, err := Open(t.Context(), w.root)
		if err != nil {
			t.Fatal(err)
		}
		defer second.Close()
		var wait sync.WaitGroup
		owned := make([]int, 2)
		for i, db := range []*Store{w.db, second} {
			wait.Go(func() {
				result, err := db.SettleTelemetry(context.Background(), w.now, recountSettleAfter)
				if err != nil {
					t.Error(err)
				}
				owned[i] = result.Owned
			})
		}
		wait.Wait()
		if owned[0]+owned[1] != 20 || w.sum() != 20*(55+110) {
			t.Fatalf("counted %v, total %d\n%s", owned, w.sum(), w.dump())
		}
		w.state("complete")
	})
	t.Run("spelling", func(t *testing.T) {
		w := newRecountStore(t)
		w.publish(x, recountResponse{name: "other", input: 50, output: 5, at: w.now.Add(-time.Hour)}, recountResponse{name: "match", input: 1, output: 1, at: w.now})
		mixed := strings.Replace(strings.ToUpper(x), "ABCD", "aBcD", 1)
		w.observe(recountSeen{key: "lower", thread: x, input: 100, output: 1}, recountSeen{key: "upper", thread: strings.ToUpper(x), input: 200, output: 1},
			recountSeen{key: "mixed", thread: mixed, input: 300, output: 1}, recountSeen{key: "covered", thread: mixed, input: 1, output: 1})
		w.want(`SELECT count(*) FROM codex_recount_threads`, 1)
		w.ripen()
		w.want(`SELECT count(*) FROM telemetry_observations WHERE state='otel_owned'`, 3)
		w.want(`SELECT count(*) FROM usage_events WHERE event_key GLOB 'otel:*' AND session_id=?`, 3, x)
		w.want(`SELECT count(*) FROM telemetry_sessions`, 0)
		w.want(`SELECT count(*) FROM usage_sessions`, 1)
		w.state("complete")
	})
}

func TestCodexRecountStoredSeed(t *testing.T) {
	w := newRecountStore(t)
	const rows = 700 // three pages
	wanted := map[string]bool{}
	for i := range rows {
		thread := recountThreadID(i % 97)
		reason, source, response, metered := codexReviewedReasons[i%3], "receiver", "", 1
		switch i % 7 {
		case 1:
			reason = telemetryMatchedReason
		case 2:
			reason = telemetryEquivalentReason
		case 3:
			source = "import"
		case 4:
			response = fmt.Sprint("r", i)
		case 5:
			thread = "not a thread"
		case 6:
			if i%2 == 0 {
				metered = 0
			}
		}
		if ok := i%7 == 0 || i%7 == 6 && i%2 != 0; ok {
			wanted[thread] = true
		}
		w.exec(`INSERT INTO telemetry_observations(observation_key,source,producer,producer_version,originator,event_name,event_kind,transport,record_at,observed_at,received_at,model,response_id,request_id,attempt_id,thread_id,source_class,input_tokens,output_tokens,metered,support_entry,state,reason)
			VALUES(?,?,'codex_exec','0.169.0','codex_exec','codex.sse_event','response.completed','sse','2026-12-01T00:00:00Z','2026-12-01T00:00:00Z','2026-12-01T00:00:00Z','gpt-5',?,'','',?,'',1,1,?,'','jsonl_owned',?)`,
			fmt.Sprintf("k%04d", i), source, response, strings.ToUpper(thread), metered, reason)
	}
	w.exec(`UPDATE codex_recount_state SET seeded=0,seed_cursor=0,seed_bound=NULL`)
	for page := 1; page <= 3; page++ {
		w.quiet = true
		w.want(`SELECT seeded FROM codex_recount_state`, 0)
		w.state("running")
		if err := w.db.seedCodexPage(t.Context()); err != nil {
			t.Fatal(err)
		}
		if page == 1 {
			w.want(`SELECT seed_cursor FROM codex_recount_state`, codexSeedPage)
			// A page that fails moves neither the position nor the list.
			w.exec(`CREATE TRIGGER fail BEFORE UPDATE ON codex_recount_state BEGIN SELECT RAISE(ABORT,'interrupted'); END`)
			before := w.dump()
			if err := w.db.seedCodexPage(t.Context()); err == nil || w.dump() != before {
				t.Fatalf("an interrupted page left something: %v", err)
			}
			w.exec(`DROP TRIGGER fail`)
			w.exec(`UPDATE telemetry_observations SET observation_key='later',rowid=5000 WHERE observation_key='k0699'`) // settled after the start
			w.reopen()
		}
	}
	w.want(`SELECT seeded FROM codex_recount_state`, 1)
	w.want(`SELECT count(*) FROM codex_recount_threads`, len(wanted))
	for thread := range wanted {
		w.want(`SELECT count(*) FROM codex_recount_threads WHERE thread=? AND due_ms=0`, 1, thread)
	}
}

func TestCodexRecountInventoryAndVotesIndependent(t *testing.T) {
	thread := recountThreadID(1)
	for _, votesFirst := range []bool{true, false} {
		t.Run(fmt.Sprintf("votes first=%t", votesFirst), func(t *testing.T) {
			budget := codexRecountBudget
			codexRecountBudget = 0
			t.Cleanup(func() { codexRecountBudget = budget })
			w := newRecountStore(t)
			start := w.now
			w.listen(start.Add(-time.Hour), start.Add(time.Hour))
			w.publish(thread, recountResponse{name: "other", input: 50, output: 5, at: start.Add(-time.Hour)})
			w.observe(recountSeen{key: "votes", thread: thread, input: 100, output: 10})
			w.now = start.Add(time.Minute)
			w.inventory()
			w.now = start.Add(2 * time.Minute)
			w.observe(recountSeen{key: "inventory", thread: thread, input: 200, output: 10})
			// Ten suspects of other threads, all of them out of date.
			for n := 10; n < 20; n++ {
				id := recountThreadID(n)
				w.exec(`INSERT INTO codex_recount_threads(thread,wanted,done,voted,due_ms) VALUES(?,2,1,1,?)`, id, start.Add(20*time.Minute).UnixMilli())
				w.exec(`INSERT INTO codex_recount_suspects(observation_key,thread,version,observed_at,recorded_at) VALUES(?,?,?,?,?)`,
					"gone"+id, id, recountVersion, formatTelemetryTime(start), formatTelemetryTime(start))
			}
			w.now = start.Add(15 * time.Minute)
			w.settle()
			w.want(`SELECT wait_inventory*10+wait_votes FROM codex_recount_threads WHERE thread=?`, 11, thread)
			w.want(`SELECT count(*) FROM codex_recount_threads WHERE thread<>? AND due_ms=? AND wanted=2`, 10, thread, w.now.UnixMilli())
			if w.counted("votes") || w.counted("inventory") {
				t.Fatalf("setup\n%s", w.dump())
			}
			votes := func() {
				// Every vote also brings the waiting thread forward.
				for range 25 {
					w.settle()
				}
				if w.int(`SELECT wait_votes FROM codex_recount_threads WHERE thread=?`, thread) != 0 {
					t.Fatalf("still waiting for votes\n%s", w.dump())
				}
			}
			if votesFirst {
				votes()
				if !w.counted("votes") || w.counted("inventory") {
					t.Fatalf("after the votes\n%s", w.dump())
				}
			}
			w.inventory()
			if !votesFirst {
				w.settle()
				w.want(`SELECT wait_inventory*10+wait_votes FROM codex_recount_threads WHERE thread=?`, 1, thread)
				votes()
			} else {
				w.settle()
			}
			if !w.counted("votes") || !w.counted("inventory") {
				t.Fatalf("a wait was lost\n%s", w.dump())
			}
			w.state("complete")
		})
	}
	t.Run("waiting for each other", func(t *testing.T) {
		w := newRecountStore(t)
		w.listen(w.now.Add(-time.Hour), w.now.Add(24*time.Hour))
		wanted := map[int]int{}
		for n := range 10 {
			id := 1 + n%3
			w.observe(recountSeen{key: fmt.Sprint("o", n), thread: recountThreadID(id), input: int64(100 + n), output: 10})
			w.publish(recountThreadID(id), recountResponse{name: fmt.Sprint("r", n), input: int64(500 + n), output: 10, at: w.now})
			wanted[id] = w.int(`SELECT wanted FROM codex_recount_threads WHERE thread=?`, recountThreadID(id))
		}
		w.exec(`INSERT INTO codex_recount_suspects(observation_key,thread,version,observed_at,recorded_at) SELECT observation_key,thread_id,producer_version,observed_at,observed_at FROM telemetry_observations`)
		w.now = w.now.Add(recountSettleAfter + time.Second)
		w.inventory()
		w.settle()
		if s := w.state("stopped"); s.HeldRequests["suspect"] != 10 {
			t.Fatalf("%+v\n%s", s, w.dump())
		}
		for id, n := range wanted {
			w.want(`SELECT wanted FROM codex_recount_threads WHERE thread=?`, n, recountThreadID(id))
		}
	})
}

func TestCodexRecountHeldLogLifecycle(t *testing.T) {
	thread := recountThreadID(1)
	// One counted record and two responses that differ from it: the first is
	// covered, the second is held.
	setup := func(t *testing.T) *recountStore {
		w := newRecountStore(t)
		w.observe(recountSeen{key: "a", thread: thread, input: 100, output: 10})
		w.ripen()
		w.publish(thread, recountResponse{name: "early", input: 100, output: 10, cached: 1}, recountResponse{name: "late", input: 100, output: 10, cached: 2})
		w.want(`SELECT count(*) FROM codex_recount_seats WHERE held=1`, 1)
		w.want(`SELECT count(*) FROM usage_request_facts WHERE json_extract(facts_json,'$.codex_rollout.warning')=? AND json_extract(facts_json,'$.codex_rollout.measured')=0`, 1, CodexRecountAmbiguous)
		w.pass(time.Second)
		if s := w.state("waiting"); s.HeldRequests["ambiguous"] != 1 || s.AmbiguousShortfall != 1 || w.sum() != 110 {
			t.Fatalf("status %+v\n%s", s, w.dump())
		}
		return w
	}
	t.Run("placed", func(t *testing.T) {
		w := setup(t)
		w.observe(recountSeen{key: "b", thread: thread, input: 100, output: 10})
		w.ripen()
		w.want(`SELECT count(*) FROM codex_recount_seats WHERE counted_by<>'' AND held=0`, 2)
		w.want(`SELECT count(*) FROM usage_request_facts WHERE json_extract(facts_json,'$.codex_rollout.warning') IS NOT NULL`, 0)
		w.want(`SELECT count(*) FROM usage_events WHERE event_key GLOB 'codex:response:*' AND input_tokens<>0`, 0)
		if w.state("complete"); w.sum() != 220 {
			t.Fatalf("total %d", w.sum())
		}
	})
	t.Run("released", func(t *testing.T) {
		w := setup(t)
		w.publish(thread, recountResponse{name: "equal", input: 100, output: 10, at: w.now.Add(-recountSettleAfter - 2*time.Second)})
		w.want(`SELECT count(*) FROM codex_recount_seats`, 0)
		w.want(`SELECT count(*) FROM usage_events WHERE event_key GLOB 'codex:response:*' AND input_tokens=100 AND model='gpt-5'`, 3)
		w.want(`SELECT count(*) FROM usage_events WHERE cached_input_tokens IN (1,2)`, 2)
		w.settle()
		if w.state("complete"); w.sum() != 330 {
			t.Fatalf("total %d", w.sum())
		}
	})
	t.Run("read again", func(t *testing.T) {
		w := setup(t)
		before := i3Dump(t, w.db.DB, `SELECT event_key||facts_json FROM usage_request_facts`)
		w.publish(thread, recountResponse{name: "late", input: 100, output: 10, cached: 2}, recountResponse{name: "early", input: 100, output: 10, cached: 1})
		if after := i3Dump(t, w.db.DB, `SELECT event_key||facts_json FROM usage_request_facts`); after != before || w.sum() != 110 {
			t.Fatalf("reading the same transcript again changed\n%s\nto\n%s", before, after)
		}
		w.settle()
		w.state("waiting")
	})
	t.Run("released by a review", func(t *testing.T) {
		// An earlier version counted a request of X twice, so nothing is missing
		// when Y's response arrives. Another record of X shows that it is.
		w := newRecountStore(t)
		x, y := recountThreadID(1), recountThreadID(2)
		w.observe(recountSeen{key: "x1", thread: x, input: 100, output: 10})
		w.ripen()
		w.publish(x, recountResponse{name: "x", input: 100, output: 10, counted: true})
		w.exec(`INSERT INTO codex_recount_seats(digest,thread,input_tokens,output_tokens,projected) VALUES(?,?,100,10,1)`, telemetryResponseDigest("x"), x)
		w.publish(y, recountResponse{name: "y", input: 100, output: 10, cached: 7})
		w.want(`SELECT count(*) FROM codex_recount_seats WHERE counted_by='x1'`, 1)
		w.observe(recountSeen{key: "x2", thread: x, input: 100, output: 10})
		if result := w.ripen(); !result.Changed || result.Owned != 0 || w.sum() != 330 {
			t.Fatalf("result %+v\n%s", result, w.dump())
		}
		w.want(`SELECT cached_input_tokens FROM usage_events WHERE session_id=? AND event_key GLOB 'codex:response:*'`, 7, y)
	})
	t.Run("released after its source is gone", func(t *testing.T) {
		// The booked response is the first measured execution of a source without
		// a row. It keeps the marker of telemetry-only sessions off the thread.
		w := newRecountStore(t)
		x, y := recountThreadID(1), recountThreadID(2)
		w.observe(recountSeen{key: "x1", thread: x, input: 100, output: 10}, recountSeen{key: "own", thread: y, input: 200, output: 10})
		w.ripen()
		w.publish(x, recountResponse{name: "x", input: 100, output: 10, counted: true})
		w.exec(`INSERT INTO codex_recount_seats(digest,thread,input_tokens,output_tokens,projected) VALUES(?,?,100,10,1)`, telemetryResponseDigest("x"), x)
		w.publish(y, recountResponse{name: "y", input: 100, output: 10, cached: 7})
		w.want(`SELECT count(*) FROM codex_recount_seats WHERE counted_by='x1'`, 1)
		w.exec(`DELETE FROM usage_source_files WHERE thread_id=?`, y)
		w.observe(recountSeen{key: "x2", thread: x, input: 100, output: 10})
		w.now = w.now.Add(recountSettleAfter + time.Second)
		w.inventory()
		var view codexSourceView
		w.exec(`UPDATE codex_recount_threads SET due_ms=0`)
		if err := w.db.recountCodexThread(t.Context(), y, w.now, recountSettleAfter, &view, &TelemetrySettleResult{}); err != nil {
			t.Fatal(err)
		}
		if w.sum() != 3*110+210 || !slices.Contains(view.rollouts.stored[y], recountSourcePath(y)) {
			t.Fatalf("total %d, the view knows %v\n%s", w.sum(), view.rollouts.stored, w.dump())
		}
		w.want(`SELECT count(*) FROM telemetry_sessions WHERE session_id=?`, 0, y)
	})
	t.Run("nothing held", func(t *testing.T) {
		// Every response has its place, and one request is still missing.
		w := newRecountStore(t)
		a, b, c, parent := recountThreadID(1), recountThreadID(2), recountThreadID(3), recountThreadID(4)
		w.observe(recountSeen{key: "oa", thread: a, input: 100, output: 10}, recountSeen{key: "ob", thread: b, input: 100, output: 10})
		w.ripen()
		w.publish(parent, recountResponse{name: "g", input: 100, output: 10, cached: 5, projection: true})
		w.want(`SELECT count(*) FROM codex_recount_seats WHERE counted_by='oa'`, 1)
		w.publish(a, recountResponse{name: "a1", input: 100, output: 10, cached: 1})
		w.publish(c, recountResponse{name: "g", input: 100, output: 10, cached: 5})
		w.publish(a, recountResponse{name: "a2", input: 100, output: 10, cached: 2})
		w.want(`SELECT count(*) FROM codex_recount_seats WHERE held=1`, 0)
		if w.sum() != 330 {
			t.Fatalf("total %d\n%s", w.sum(), w.dump())
		}
		for range 5 {
			w.passes(1, time.Minute)
			if s := w.state("waiting"); s.AmbiguousShortfall != 1 || s.HeldRequests["ambiguous"] != 0 {
				t.Fatalf("status %+v\n%s", s, w.dump())
			}
			w.want(`SELECT count(*) FROM codex_recount_threads WHERE wait_bucket=1 AND thread=?`, 1, a)
		}
	})
	t.Run("shortfall survives a repeated publication", func(t *testing.T) {
		w := newRecountStore(t)
		paid := recountResponse{name: "paid", input: 100, output: 10, at: w.now}
		w.publish(thread, paid)
		w.observe(recountSeen{key: "a", thread: thread, input: 100, output: 10}, recountSeen{key: "b", thread: thread, input: 100, output: 10, at: w.now.Add(time.Second)})
		w.now = w.now.Add(time.Second)
		w.ripen()
		for range 3 {
			if s := w.status(); s.AmbiguousShortfall != 1 || s.State == "complete" {
				t.Fatalf("status %+v\n%s", s, w.dump())
			}
			w.publish(thread, paid)
			if s := w.status(); s.AmbiguousShortfall != 1 || s.State == "complete" {
				t.Fatalf("a repeated publication cleared the shortfall: %+v\n%s", s, w.dump())
			}
			w.settle()
			w.state("waiting")
		}
	})
	t.Run("projection without a thread is held", func(t *testing.T) {
		// The records of two threads stand for two projections. The third has no
		// place, no thread, and is reviewed by one of the two.
		w := newRecountStore(t)
		w.observe(recountSeen{key: "o1", thread: recountThreadID(1), input: 100, output: 10}, recountSeen{key: "o2", thread: recountThreadID(2), input: 100, output: 10})
		w.ripen()
		for _, name := range []string{"g1", "g2", "g3"} {
			w.publish(recountThreadID(3), recountResponse{name: name, input: 100, output: 10, cached: 1, projection: true})
		}
		w.want(`SELECT count(*) FROM codex_recount_seats WHERE held=1 AND thread=''`, 1)
		w.exec(`UPDATE codex_recount_threads SET due_ms=0 WHERE due_ms IS NOT NULL`)
		w.reopen()
		w.settle()
		w.want(`SELECT count(*) FROM codex_recount_threads WHERE thread=? AND due_ms>?`, 1, recountThreadID(1), w.now.UnixMilli())
		w.state("waiting")
		w.observe(recountSeen{key: "o3", thread: recountThreadID(2), input: 100, output: 10})
		w.ripen()
		if w.counted("o3") != true || w.sum() != 330 {
			t.Fatalf("the third request\n%s", w.dump())
		}
		w.want(`SELECT count(*) FROM codex_recount_seats WHERE held=1`, 0)
		// The projection makes it a recount, although the thread has no transcript.
		w.want(`SELECT count(*) FROM telemetry_observations WHERE observation_key='o3' AND reason=?`, 1, telemetryMissingReason)
		w.want(`SELECT added FROM codex_recount_state`, 1)
		w.state("complete")
	})
	t.Run("a thread without a transcript shares the counts", func(t *testing.T) {
		w := newRecountStore(t)
		w.publish(recountThreadID(3), recountResponse{name: "g", input: 100, output: 10, projection: true})
		w.observe(recountSeen{key: "o", thread: thread, input: 100, output: 10})
		w.ripen()
		if s := w.state("waiting"); w.counted("o") || s.HeldRequests["guardian"] != 1 {
			t.Fatalf("status %+v\n%s", s, w.dump())
		}
		w.publish(thread, recountResponse{name: "g", input: 100, output: 10})
		w.settle()
		if w.state("complete"); w.sum() != 110 {
			t.Fatalf("one request counted %d\n%s", w.sum(), w.dump())
		}
	})
}

func TestCodexRecountSameTxMultipleExecutionsTakeOver(t *testing.T) {
	thread := recountThreadID(1)
	for _, tc := range []struct {
		name             string
		first, second    recountResponse
		total            int64
		covered, held    int
		equivalent, want int
	}{
		{"equal", recountResponse{}, recountResponse{}, 220, 0, 0, 1, 2},
		{"another cache", recountResponse{cached: 1}, recountResponse{cached: 2}, 110, 1, 1, 0, 0},
		{"another day", recountResponse{at: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)}, recountResponse{at: time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)}, 110, 1, 1, 0, 0},
		{"released with the takeover", recountResponse{cached: 1}, recountResponse{}, 220, 0, 0, 1, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newRecountStore(t)
			w.observe(recountSeen{key: "a", thread: thread, input: 100, output: 10})
			w.ripen()
			publish := func() {
				a, b := tc.first, tc.second
				a.name, a.input, a.output = "one", 100, 10
				b.name, b.input, b.output = "two", 100, 10
				w.publish(thread, a, b)
			}
			publish()
			check := func() {
				t.Helper()
				if w.sum() != tc.total {
					t.Fatalf("total %d, want %d\n%s", w.sum(), tc.total, w.dump())
				}
				w.want(`SELECT count(*) FROM codex_recount_seats WHERE counted_by='a'`, tc.covered)
				w.want(`SELECT count(*) FROM codex_recount_seats WHERE held=1`, tc.held)
				w.want(`SELECT count(*) FROM telemetry_observations WHERE reason='jsonl_equivalent_execution'`, tc.equivalent)
				w.want(`SELECT count(*) FROM usage_events WHERE event_key GLOB 'codex:response:*' AND input_tokens>0`, tc.want)
			}
			check()
			before := i3Dump(t, w.db.DB, `SELECT event_key||' '||input_tokens||COALESCE(facts_json,'') FROM usage_events LEFT JOIN usage_request_facts USING(event_key)`)
			publish()
			check()
			if after := i3Dump(t, w.db.DB, `SELECT event_key||' '||input_tokens||COALESCE(facts_json,'') FROM usage_events LEFT JOIN usage_request_facts USING(event_key)`); after != before {
				t.Fatalf("a repeated publication changed\n%s\nto\n%s", before, after)
			}
		})
	}
}
