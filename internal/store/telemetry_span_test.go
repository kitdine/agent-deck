package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"modernc.org/sqlite"
)

// Use the unscheduled publication SQL as an independent oracle, including
// the side effects of session deletion and of a guarded no-op.
func TestSettlementSpanEquivalence(t *testing.T) {
	for _, mode := range []string{"empty", "new", "existing", "unchanged", "before_insert", "malformed"} {
		t.Run(mode, func(t *testing.T) {
			w := newRecountStore(t)
			const id = "Bill"
			w.exec(`INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,client,session_id,session_started_at) VALUES
    ('a','a',1,1,'','codex',?1,'02'),('b','b',1,1,'','codex',?1,'01'),
    ('c','c',1,1,'','codex',?1,''),('d','d',1,1,'','claude',?1,'00')`, id)
			w.exec(`INSERT INTO usage_sessions(client,session_id,first_at,last_at,started_at) VALUES
    ('claude',?1,'a','z','other'),('codex','bill','a','z','alias')`, id)
			if mode != "new" {
				w.exec(`INSERT INTO usage_sessions(client,session_id,first_at,last_at,started_at) VALUES('codex',?,'a','z','original')`, id)
			}
			w.exec(`INSERT INTO quota_session_samples(client,slot,generation,session_id,started_at,start_json) VALUES('codex','active','fixture',?,'a','{}')`, id)
			w.exec(`INSERT INTO quota_antigravity_samples(slot,sample_id,session_id,status,context_generation,endpoint_token,registered_at,registered_boot,registered_mono)
    VALUES('active','sample',?,'pending_start',1,'endpoint','start','boot',1)`, id)
			w.exec(`CREATE TABLE span_observer(n INTEGER)`)
			if mode == "before_insert" {
				w.exec(`CREATE TRIGGER observe_span BEFORE INSERT ON usage_sessions BEGIN INSERT INTO span_observer VALUES(1); END`)
			}
			add := func(key, at, facts string) {
				w.exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,source_path,source_offset)
     VALUES(?1,'codex',?2,?1,?3,'m','fixture',0)`, key, id, at)
				if facts != "" {
					w.exec(`INSERT INTO usage_request_facts(event_key,facts_json) VALUES(?,?)`, key, facts)
				}
			}
			add("codex:response:missing", "0", "")
			add("codex:response:unpaid", "1", `{"codex_rollout":{"measured":false,"scope":"execution"}}`)
			add("codex:response:guardian", "~", `{"codex_rollout":{"measured":true,"scope":"guardian"}}`)
			if mode != "empty" {
				add("ordinary", "b", "")
				add("codex:response:real", "y", `{"codex_rollout":{"measured":true,"scope":"execution"}}`)
			}
			if mode == "malformed" {
				add("codex:response:bad", "f", "{")
			}
			if mode == "unchanged" {
				w.exec(`UPDATE usage_sessions SET first_at='b',last_at='y' WHERE client='codex' AND session_id=?`, id)
			}
			tx, err := w.db.DB.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			snapshot := func() string {
				t.Helper()
				var got string
				err := tx.QueryRow(`SELECT json_array(
     (SELECT json_group_array(json_array(client,session_id,first_at,last_at,started_at) ORDER BY client,session_id) FROM usage_sessions),
     (SELECT count(*) FROM quota_session_samples),(SELECT count(*) FROM quota_antigravity_samples),
     (SELECT revision FROM serving_generation),(SELECT revision FROM usage_derived_metadata),
     (SELECT count(*) FROM usage_derived_invalidations),(SELECT count(*) FROM span_observer))`).Scan(&got)
				if err != nil {
					t.Fatal(err)
				}
				return got
			}
			before := snapshot()
			if _, err := tx.Exec("SAVEPOINT original"); err != nil {
				t.Fatal(err)
			}
			original := syncCodexSessionSpan(t.Context(), tx, id)
			want := snapshot()
			if _, err := tx.Exec("ROLLBACK TO original"); err != nil {
				t.Fatal(err)
			}
			var scheduler settlementSpans
			err = scheduler.sync(t.Context(), tx, id)
			if mode == "malformed" {
				if err == nil || original == nil || !strings.Contains(err.Error(), "malformed JSON") || snapshot() != before {
					t.Fatalf("original=%v scheduled=%v", original, err)
				}
				return
			}
			if err != nil || original != nil || snapshot() != want {
				t.Fatalf("original=%s (%v) scheduled=%s (%v)", want, original, snapshot(), err)
			}
			if scheduler.legacy != (mode == "before_insert") {
				t.Fatalf("original statement fallback=%v", scheduler.legacy)
			}
			if mode == "unchanged" && snapshot() != before {
				t.Fatal("unchanged session advanced revisions")
			}
			var n int
			if mode == "empty" {
				if err := tx.QueryRow("SELECT (SELECT count(*) FROM usage_sessions WHERE client='codex' AND session_id=?)+(SELECT count(*) FROM quota_session_samples)", id).Scan(&n); err != nil || n != 0 {
					t.Fatalf("empty session retained samples: %v", err)
				}
			} else {
				start := "original"
				if mode == "new" {
					start = "01"
				}
				if err := tx.QueryRow("SELECT count(*) FROM usage_sessions WHERE client='codex' AND session_id=? AND first_at='b' AND last_at='y' AND started_at=?", id, start).Scan(&n); err != nil || n != 1 {
					t.Fatalf("wrong span or start: %s", want)
				}
			}
		})
	}
}

func TestSettlementSpanUsesLinkedRows(t *testing.T) {
	for _, mode := range []string{"no_history", "before", "inside", "equal", "after", "conflict", "alias", "trigger"} {
		t.Run(mode, func(t *testing.T) {
			w := newRecountStore(t)
			const id = "bill"
			i3PendingFor(t, w.db.DB, "1", id)
			event := func(key, session, at string) {
				w.exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,source_path,source_offset)
      VALUES(?1,'codex',?2,'1',?3,'m',?1,0)`, key, session, at)
			}
			first, last := "b", "m"
			if mode != "no_history" {
				event("old", id, "b")
				event("later", id, "m")
			}
			at := "g"
			switch mode {
			case "no_history":
				first, last = at, at
			case "before":
				at, first = "a", "a"
			case "equal":
				at = "m"
			case "after":
				at, last = "x", "x"
			case "conflict":
				event("otel:1", id, "z")
				last = "z"
				at = "a"
			case "alias":
				event("otel:1", "BILL", "z")
				at = "a"
			case "trigger":
				w.exec(`CREATE TRIGGER move_old AFTER INSERT ON telemetry_contributions BEGIN UPDATE usage_events SET event_at='a' WHERE event_key='old'; END`)
				first = "a"
			}
			w.exec(`UPDATE telemetry_observations SET record_at=?,state='otel_owned' WHERE observation_key='1'`, at)
			tx, err := w.db.DB.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			var scheduler settlementSpans
			if err := scheduler.prepare(t.Context(), tx, id, []string{"1"}); err != nil {
				t.Fatal(err)
			}
			if (scheduler.early == nil) != (mode == "trigger") {
				t.Fatalf("unexpected early span eligibility: %t", scheduler.early != nil)
			}
			if err := countCodexContributions(t.Context(), tx, id, []string{"1"}); err != nil {
				t.Fatal(err)
			}
			if err := syncTelemetrySessionWithSpans(t.Context(), tx, &rolloutSources{}, id, i3Now, &scheduler); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			w.want(`SELECT count(*) FROM usage_sessions WHERE client='codex' AND session_id=? AND first_at=? AND last_at=? AND started_at=''`, 1, id, first, last)
			if mode == "alias" {
				w.want(`SELECT count(*) FROM usage_sessions WHERE client='codex' AND session_id='BILL' AND first_at='z' AND last_at='z'`, 1)
			}
		})
	}
}

const (
	earlyMergeContributionByObservation = "SEARCH c USING INDEX sqlite_autoindex_telemetry_contributions_1 (observation_key=?)"
	earlyMergeContributionByEvent       = "SEARCH c USING INDEX sqlite_autoindex_telemetry_contributions_2 (event_key=?)"
	earlyMergeEventLookup               = "SEARCH e USING INDEX sqlite_autoindex_usage_events_1 (event_key=?)"
)

func TestSettlementEarlyMergePlans(t *testing.T) {
	for _, n := range []int{1, 5, 6, 11, 64, 256} {
		t.Run(fmt.Sprintf("keys_%d", n), func(t *testing.T) {
			w := newRecountStore(t)
			w.quiet = true
			thread := recountThreadID(1)
			history := make([]recountResponse, 400)
			for i := range history {
				history[i] = recountResponse{name: fmt.Sprintf("native-%d", i), input: int64(10_000 + i), output: 5, at: w.now.Add(-time.Hour)}
			}
			w.publish(thread, history...)
			seen := make([]recountSeen, n)
			for i := range seen {
				seen[i] = recountSeen{key: fmt.Sprintf("peer-%d", i), thread: thread, input: int64(1000 + i), output: 1,
					at: w.now.Add(time.Duration(i-n) * time.Second)}
			}
			w.observe(seen...)
			w.now = w.now.Add(recountSettleAfter + time.Second)
			w.inventory()
			log := &i3StatementLog{on: true, seen: map[string][]any{}, count: map[string]int{}}
			name := fmt.Sprintf("merge-plan-%p", log)
			sql.Register(name, log)
			db, err := sql.Open(name, w.db.path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var result TelemetrySettleResult
			if err := (&Store{DB: db}).recountCodexThread(t.Context(), thread, w.now, recountSettleAfter, &codexSourceView{}, &result); err != nil ||
				result != (TelemetrySettleResult{Owned: n, Changed: true}) {
				t.Fatalf("review = %+v, err=%v", result, err)
			}
			var merge string
			var merges, fullAggregates int
			for query, calls := range log.count {
				switch {
				case strings.HasPrefix(query, "WITH times(at)"):
					merge = query
					merges += calls
				case strings.HasPrefix(query, "WITH span(lo,hi,n)"):
					fullAggregates += calls
				}
			}
			if early := log.count[countedSpanSQL]; early != 1 || merges != 1 || fullAggregates != 0 {
				t.Fatalf("append review span calls: early aggregate=%d merge=%d full aggregate=%d, want 1/1/0", early, merges, fullAggregates)
			}
			args := log.seen[merge]
			if len(args) != n+3 {
				t.Fatalf("expected a merge with %d selected keys, got arguments %v", n, args)
			}
			plan := i3QueryPlan(t, w.db.DB, merge, args...)
			t.Logf("%d keys, merge plan:\n%s", n, plan)
			contributionByKey := strings.Contains(plan, earlyMergeContributionByObservation) || strings.Contains(plan, earlyMergeContributionByEvent)
			if !contributionByKey || !strings.Contains(plan, earlyMergeEventLookup) ||
				strings.Contains(plan, "usage_events_client_session") || i3TableScan.MatchString(plan) {
				t.Errorf("%d keys, merge must look up selected contributions and events by key:\n%s", n, plan)
			}
			// Compare all timestamp inputs, including duplicate bounds, rather than
			// comparing only the final extrema, which can hide a lost row.
			times, _, ok := strings.Cut(merge, "), span(lo,hi,n)")
			if !ok {
				t.Fatal("merge has no times CTE")
			}
			rowsSQL := times + `) SELECT quote(at) FROM times ORDER BY at`
			originalSQL := strings.Replace(rowsSQL, "CROSS JOIN usage_events e", "JOIN usage_events e", 1)
			want, err := queryStrings(t.Context(), w.db.DB, originalSQL, args...)
			if err != nil {
				t.Fatal(err)
			}
			got, err := queryStrings(t.Context(), w.db.DB, rowsSQL, args...)
			if err != nil || len(want) != n+2 || !slices.Equal(got, want) {
				t.Fatalf("merge input rows differ: fixed=%v original=%v err=%v", got, want, err)
			}
		})
	}
}

// Observe actual driver calls without adding timing or fault hooks to Store.
type spanDriver struct {
	sqlite.Driver
	trace     []string
	before    func(string) error
	afterExec func(string, error)
	commitErr error
}
type spanConn struct {
	driver.Conn
	owner *spanDriver
}

func (d *spanDriver) Open(name string) (driver.Conn, error) {
	c, err := d.Driver.Open(name)
	if err != nil {
		return nil, err
	}
	return &spanConn{c, d}, nil
}

type spanTx struct {
	driver.Tx
	owner *spanDriver
}

func (c *spanConn) Begin() (driver.Tx, error) {
	tx, err := c.Conn.Begin()
	if err != nil {
		return nil, err
	}
	return &spanTx{tx, c.owner}, nil
}
func (tx *spanTx) Commit() error {
	if err := tx.Tx.Commit(); err != nil {
		return err
	}
	return tx.owner.commitErr
}

func (c *spanConn) observe(query string) error {
	d := c.owner
	d.trace = append(d.trace, query)
	if d.before != nil {
		return d.before(query)
	}
	return nil
}

func (c *spanConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if err := c.observe(q); err != nil {
		return nil, err
	}
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, q, args)
}

func (c *spanConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	if err := c.observe(q); err != nil {
		return nil, err
	}
	result, err := c.Conn.(driver.ExecerContext).ExecContext(ctx, q, args)
	if c.owner.afterExec != nil {
		c.owner.afterExec(q, err)
	}
	return result, err
}

func (d *spanDriver) open(t *testing.T, w *recountStore) *Store {
	t.Helper()
	name := fmt.Sprintf("span-%p", d)
	sql.Register(name, d)
	db, err := sql.Open(name, w.db.path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return &Store{DB: db}
}

func (d *spanDriver) hits(part string) int {
	n := 0
	for _, q := range d.trace {
		if strings.Contains(q, part) {
			n++
		}
	}
	return n
}

func TestSettlementOrdinarySchedule(t *testing.T) {
	w := newRecountStore(t)
	i3Inventory(t, w.db.DB)
	i3Pending(t, w.db.DB, "1")
	d := new(spanDriver)
	s := d.open(t, w)
	for pass := 0; pass < 3; pass++ {
		if pass == 2 {
			w.exec("DELETE FROM usage_events WHERE event_key='otel:1'")
		}
		d.trace = nil
		got, err := s.SettleTelemetry(t.Context(), i3Now, time.Minute)
		want := []TelemetrySettleResult{{Owned: 1, Restored: 1, Changed: true}, {}, {Restored: 1, Changed: true}}[pass]
		initializations := d.hits("min(s.session_started_at)")
		if err != nil || got != want || initializations != []int{1, 0, 0}[pass] || d.hits("WITH span(lo,hi,n)") != 1 {
			t.Fatalf("pass %d result=%+v err=%v initializations=%d", pass, got, err, initializations)
		}
		checkI3Events(t, w.db.DB, "", "1")
	}
}

func TestSettlementOrdinaryRollback(t *testing.T) {
	for _, phase := range []string{"promoted", "restored"} {
		t.Run(phase, func(t *testing.T) {
			w := newRecountStore(t)
			i3Inventory(t, w.db.DB)
			i3Pending(t, w.db.DB, "1")
			w.exec("INSERT INTO domain_coverage_heads(singleton,inventory_id) VALUES(1,'inv')")
			d := new(spanDriver)
			s := d.open(t, w)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			match := "SELECT o.observation_key, o.thread_id, o.record_at"
			if phase == "restored" {
				match = "UPDATE inventory_runs SET state='complete'"
			}
			d.before = func(q string) error {
				if strings.Contains(q, match) {
					cancel()
					return ctx.Err()
				}
				return nil
			}
			got, err := s.SettleTelemetry(ctx, i3Now, time.Minute)
			if !errors.Is(err, context.Canceled) || got != (TelemetrySettleResult{}) || d.hits(match) != 1 || d.hits(codexRecountNextSQL) != 0 {
				t.Fatalf("unconfirmed ordinary counts %+v err=%v hit=%d", got, err, d.hits(match))
			}
			d.before = nil
			w.want("SELECT count(*) FROM telemetry_observations WHERE state='pending'", 1)
			w.want("SELECT (SELECT count(*) FROM usage_events)+(SELECT count(*) FROM telemetry_contributions)+(SELECT count(*) FROM usage_sessions)+(SELECT count(*) FROM telemetry_sessions)", 0)
			w.want("SELECT count(*) FROM inventory_runs WHERE state='complete'", 1)
			for _, want := range []TelemetrySettleResult{{Owned: 1, Restored: 1, Changed: true}, {}} {
				if got, err := s.SettleTelemetry(t.Context(), i3Now, time.Minute); err != nil || got != want {
					t.Fatalf("retry %+v: %v", got, err)
				}
			}
		})
	}
}

func TestSettlementReviewSchedule(t *testing.T) {
	for _, mode := range []string{"append", "mixed", "trigger", "locked", "new_snapshot", "read_busy", "already_done"} {
		t.Run(mode, func(t *testing.T) {
			w := newRecountStore(t)
			w.quiet = true
			id := recountThreadID(4)
			logs := []recountResponse{{name: "old", input: 500, output: 5, at: w.now.Add(-time.Hour)}}
			seen := []recountSeen{{key: "first", thread: id, input: 1000, output: 1}}
			if mode == "mixed" {
				for i := 0; i < 245; i++ {
					amount := int64(2000 + i)
					logs = append(logs, recountResponse{name: fmt.Sprint("event-", i), input: amount, output: 2, at: w.now.Add(-time.Hour)})
					seen = append(seen, recountSeen{thread: id, key: fmt.Sprint("cover-", i), input: amount, output: 2})
				}
				for i := 0; i < 10; i++ {
					seen = append(seen, recountSeen{thread: id, key: fmt.Sprint("extra-", i), input: int64(1200 + i), output: 1})
				}
			}
			w.publish(id, logs...)
			w.observe(seen...)
			w.now = w.now.Add(recountSettleAfter + time.Second)
			w.inventory()
			if mode == "trigger" {
				w.exec(`CREATE TRIGGER move_prior AFTER INSERT ON telemetry_contributions BEGIN UPDATE usage_events SET event_at='0001' WHERE source_path NOT LIKE 'otel:%'; END`)
			}
			if mode == "already_done" {
				w.exec("UPDATE codex_recount_threads SET done=wanted,due_ms=NULL WHERE thread=?", id)
			}
			d := new(spanDriver)
			s := d.open(t, w)
			if mode == "read_busy" {
				const orderRead = "SELECT wanted,done,voted,due_ms,tries FROM codex_recount_threads"
				d.before = func(q string) error {
					if strings.Contains(q, orderRead) && d.hits(orderRead) == 1 {
						return spanBusyError{}
					}
					return nil
				}
			}
			if mode == "new_snapshot" {
				d.before = func(q string) error {
					if q == codexRecountReserve && d.hits(codexRecountReserve) == 1 {
						w.exec(`UPDATE usage_events SET event_at='0001' WHERE client='codex' AND session_id=?`, id)
					}
					return nil
				}
			}
			var got TelemetrySettleResult
			view := new(codexSourceView)
			if mode == "locked" {
				if _, err := s.reviewCodexThread(t.Context(), id, w.now, recountSettleAfter, view, &got, true); err != nil {
					t.Fatal(err)
				}
			} else if err := s.recountCodexThread(t.Context(), id, w.now, recountSettleAfter, view, &got); err != nil {
				t.Fatal(err)
			}
			if mode == "read_busy" && d.hits("SELECT wanted,done,voted,due_ms,tries FROM codex_recount_threads") != 2 {
				t.Fatal("expected a fresh order read after a pre-write conflict")
			}
			early := d.hits(countedSpanSQL)
			merged := d.hits("WITH times(at)")
			t.Logf("early=%d merged=%d reserved=%d counted=%d", early, merged, d.hits(codexRecountReserve), got.Owned)
			if mode == "already_done" {
				if d.hits(codexRecountReserve) != 0 || got != (TelemetrySettleResult{}) {
					t.Fatal("reopened a completed work order")
				}
				return
			}
			n := 1
			if mode == "mixed" {
				n = 11
				w.want("SELECT count(*) FROM telemetry_observations WHERE state='jsonl_owned'", 245)
			}
			if got != (TelemetrySettleResult{Changed: true, Owned: n}) {
				t.Fatalf("unexpected review %+v", got)
			}
			wantEarly := 1
			if mode == "trigger" || mode == "locked" {
				wantEarly = 0
			}
			if mode == "new_snapshot" {
				wantEarly = 2
				if walks := d.hits(orphanCodexFactPathsSQL); walks != 2 {
					t.Fatalf("source walks=%d, want 2 after a serving revision change", walks)
				}
			}
			if early != wantEarly || merged != min(1, wantEarly) {
				t.Fatal("incorrect span work placement")
			}
			if wantEarly > 0 && slices.Index(d.trace, countedSpanSQL) >= slices.Index(d.trace, codexRecountReserve) {
				t.Fatal("old span queried after reservation")
			}
			if mode == "trigger" || mode == "new_snapshot" {
				w.want(`SELECT count(*) FROM usage_sessions WHERE session_id=? AND first_at='0001'`, 1, id)
			}
			w.want("SELECT count(*) FROM telemetry_contributions", n)
			coverage := "complete"
			if mode == "new_snapshot" {
				// The competing correction invalidated coverage before the second
				// attempt's snapshot. Never promote that pending head to complete.
				coverage = "update_pending"
			}
			w.want("SELECT count(*) FROM inventory_runs WHERE state=?", 1, coverage)
			got = TelemetrySettleResult{}
			if err := s.recountCodexThread(t.Context(), id, w.now, recountSettleAfter, view, &got); err != nil || got != (TelemetrySettleResult{}) {
				t.Fatalf("same order replayed: %+v %v", got, err)
			}
		})
	}
}

func TestSettlementRetrySourceView(t *testing.T) {
	for _, mode := range []string{"unrelated_reception", "orphan_reappears"} {
		t.Run(mode, func(t *testing.T) {
			w := newRecountStore(t)
			w.quiet = true
			first, second, peer := recountThreadID(1), recountThreadID(2), recountThreadID(3)
			for _, thread := range []string{first, second} {
				w.publish(thread, recountResponse{name: thread, input: 500, output: 5, at: w.now.Add(-time.Hour)})
				w.observe(recountSeen{key: thread, thread: thread, input: 1000, output: 1})
			}
			orphan := filepath.Join(t.TempDir(), "without-checkpoint.jsonl")
			w.exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset)
				VALUES('orphan','codex','other','orphan','2026-12-01T01:02:01Z','gpt-5',10,1,?,0)`, orphan)
			w.now = w.now.Add(recountSettleAfter + time.Second)
			w.inventory()
			d := new(spanDriver)
			s := d.open(t, w)
			view := new(codexSourceView)
			var got TelemetrySettleResult
			if err := s.recountCodexThread(t.Context(), first, w.now, recountSettleAfter, view, &got); err != nil || got.Owned != 1 {
				t.Fatalf("first review: %+v, %v", got, err)
			}
			if walks := d.hits(orphanCodexFactPathsSQL); walks != 1 {
				t.Fatalf("first review source walks=%d, want 1", walks)
			}
			d.trace = nil
			wantConflicts := 3
			if mode == "orphan_reappears" {
				wantConflicts = 1
			}
			commits, conflicts := 0, 0
			const revisionSQL = "SELECT revision FROM serving_generation"
			d.before = func(q string) error {
				if q != codexRecountReserve || commits == wantConflicts {
					return nil
				}
				if mode == "orphan_reappears" {
					if err := os.WriteFile(orphan, nil, 0600); err != nil {
						return err
					}
				}
				revision := w.int(revisionSQL)
				observation := w.record(recountSeen{key: fmt.Sprintf("peer-%d", commits), thread: peer,
					input: 7, output: 7, at: w.now.Add(time.Duration(commits) * time.Second)})
				applied, err := w.db.ApplyTelemetryObservations(t.Context(), []TelemetryObservation{observation}, nil, nil)
				if err != nil || applied.Inserted != 1 {
					t.Fatalf("competing receiver commit: %+v, %v", applied, err)
				}
				w.want(revisionSQL, revision)
				commits++
				return nil
			}
			d.afterExec = func(q string, err error) {
				var code *sqlite.Error
				if q == codexRecountReserve && errors.As(err, &code) && code.Code() == 517 {
					conflicts++
				}
			}
			got = TelemetrySettleResult{}
			err := s.recountCodexThread(t.Context(), second, w.now, recountSettleAfter, view, &got)
			if commits != wantConflicts || conflicts != wantConflicts {
				t.Fatalf("receiver commits=%d snapshot conflicts=%d, want %d each", commits, conflicts, wantConflicts)
			}
			walks := d.hits(orphanCodexFactPathsSQL)
			if mode == "orphan_reappears" {
				if walks != 1 || !errors.Is(err, ErrTelemetrySourceIdentityPending) || got != (TelemetrySettleResult{}) {
					t.Fatalf("reappearing source: walks=%d result=%+v err=%v", walks, got, err)
				}
				w.want("SELECT count(*) FROM telemetry_contributions", 1)
				return
			}
			attempts := d.hits("SELECT wanted,done,voted,due_ms,tries FROM codex_recount_threads")
			if walks != 0 || attempts != 4 || err != nil || got != (TelemetrySettleResult{Owned: 1, Changed: true}) {
				t.Fatalf("unrelated reception: walks=%d attempts=%d result=%+v err=%v", walks, attempts, got, err)
			}
			w.want("SELECT count(*) FROM telemetry_contributions", 2)
		})
	}
}

func TestSettlementSkipsEarlySpanForReleaseAndCount(t *testing.T) {
	w, thread, other := newCodexBatchReleaseFixture(t, 1)
	w.observe(recountSeen{key: "batch-extra", thread: thread, input: 888, output: 2, at: w.now.Add(-recountSettleAfter - time.Second)})
	w.inventory()
	w.exec(`UPDATE codex_recount_threads SET due_ms=0 WHERE thread=?`, thread)
	d := new(spanDriver)
	s := d.open(t, w)
	var got TelemetrySettleResult
	if err := s.recountCodexThread(t.Context(), thread, w.now, recountSettleAfter, &codexSourceView{}, &got); err != nil ||
		got != (TelemetrySettleResult{Owned: 1, Changed: true}) {
		t.Fatalf("release and count: %+v, %v", got, err)
	}
	w.want(`SELECT count(*) FROM codex_recount_seats WHERE thread=? AND (held=1 OR counted_by<>'')`, 0, other)
	w.want(`SELECT count(*) FROM telemetry_contributions WHERE observation_key='batch-extra'`, 1)
	if early := d.hits(countedSpanSQL); early != 0 {
		t.Fatalf("release and count prepared %d early spans, want 0", early)
	}
}

func TestSettlementSkipsEarlySpanAfterStopWrite(t *testing.T) {
	w := newRecountStore(t)
	w.quiet = true
	thread := recountThreadID(1)
	w.publish(thread, recountResponse{name: "prior", input: 100, output: 10, at: w.now.Add(-time.Hour)})
	w.observe(recountSeen{key: "mismatch", thread: thread, response: "prior", input: 101, output: 10},
		recountSeen{key: "extra", thread: thread, input: 500, output: 5, at: w.now.Add(-time.Second)})
	w.now = w.now.Add(recountSettleAfter + time.Second)
	w.inventory()
	// Simulate a stop the review must rediscover. Ignore the insert after SQLite
	// acquires its writer, so the plan still has Count and exercises the guard.
	w.exec(`DELETE FROM codex_recount_stops`)
	w.exec(`CREATE TRIGGER ignore_stop BEFORE INSERT ON codex_recount_stops BEGIN SELECT RAISE(IGNORE); END`)
	w.exec(`UPDATE codex_recount_threads SET due_ms=0 WHERE thread=?`, thread)
	d := new(spanDriver)
	s := d.open(t, w)
	d.before = func(q string) error {
		if q == codexRecountReserve {
			return spanBusyError{}
		}
		return nil
	}
	var got TelemetrySettleResult
	err := s.recountCodexThread(t.Context(), thread, w.now, recountSettleAfter, &codexSourceView{}, &got)
	stopWrites := d.hits("INSERT INTO codex_recount_stops")
	reserves, early := d.hits(codexRecountReserve), d.hits(countedSpanSQL)
	if !errors.Is(err, spanBusyError{}) || stopWrites != 1 || reserves != 1 || early != 0 || got != (TelemetrySettleResult{}) {
		t.Fatalf("post-stop busy: stop writes=%d reservations=%d early spans=%d result=%+v err=%v", stopWrites, reserves, early, got, err)
	}
	w.want(`SELECT count(*) FROM telemetry_contributions`, 0)
	d.before = nil
	if err := s.recountCodexThread(t.Context(), thread, w.now, recountSettleAfter, &codexSourceView{}, &got); err != nil ||
		got != (TelemetrySettleResult{Owned: 1, Changed: true}) || d.hits(countedSpanSQL) != 0 {
		t.Fatalf("next review: %+v, err=%v, early spans=%d", got, err, d.hits(countedSpanSQL))
	}
}

// The competing process actually obtains a writer between the optimistic
// read and reservation. After three such commits the same writer must lose.
func TestSettlementCrossProcessUpgrade(t *testing.T) {
	if os.Getenv("AGENTDECK_SETTLE_WRITER") == "yes" {
		db, err := sql.Open("sqlite", filepath.Join(os.TempDir(), "state", "agentdeck.sqlite3")+"?_pragma=busy_timeout(0)&mode=rw")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		_, err = db.Exec("INSERT INTO schedule_conflicts DEFAULT VALUES")
		var code *sqlite.Error
		if errors.As(err, &code) && code.Code() == 5 {
			fmt.Println("writer-blocked")
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		fmt.Println("writer-committed")
		return
	}
	root := t.TempDir()
	w := &recountStore{t: t, root: filepath.Join(root, "state"), now: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC), quiet: true}
	w.reopen()
	id := recountThreadID(4)
	w.publish(id, recountResponse{name: "prior", input: 500, output: 5, at: w.now.Add(-time.Hour)})
	w.observe(recountSeen{key: "one", thread: id, input: 1000, output: 1})
	w.now = w.now.Add(recountSettleAfter + time.Second)
	w.inventory()
	w.exec("CREATE TABLE schedule_conflicts(id INTEGER PRIMARY KEY)")
	var events []string
	d := &settleDriver{match: "FROM codex_recount_threads WHERE thread=?", afterRead: func() {
		if len(events) >= 4 {
			return
		}
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSettlementCrossProcessUpgrade$", "-test.timeout=1m")
		cmd.Env = append(os.Environ(), "AGENTDECK_SETTLE_WRITER=yes", "TMPDIR="+root, "TMP="+root, "TEMP="+root)
		raw, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("writer %v: %s", err, raw)
		}
		switch {
		case strings.Contains(string(raw), "writer-committed"):
			events = append(events, "commit")
		case strings.Contains(string(raw), "writer-blocked"):
			events = append(events, "busy")
		default:
			t.Fatalf("writer did not report: %s", raw)
		}
	}}
	name := fmt.Sprintf("schedule-peer-%p", d)
	sql.Register(name, d)
	db, err := sql.Open(name, w.db.path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var got TelemetrySettleResult
	if err := (&Store{DB: db}).recountCodexThread(t.Context(), id, w.now, recountSettleAfter, &codexSourceView{}, &got); err != nil {
		t.Fatal(err)
	}
	t.Logf("independent writer: %v", events)
	if !slices.Equal(events, []string{"commit", "commit", "commit", "busy"}) || got != (TelemetrySettleResult{Owned: 1, Changed: true}) {
		t.Fatalf("peer=%v settlement=%+v", events, got)
	}
	w.want("SELECT count(*) FROM schedule_conflicts", 3)
	w.want("SELECT count(*) FROM telemetry_contributions", 1)
}

type spanBusyError struct{}

func (spanBusyError) Error() string { return "test: missing confirmation" }
func (spanBusyError) Code() int     { return 5 }

func TestSettlementNoRetryAfterWrite(t *testing.T) {
	for _, mode := range []string{"commit", "write", "release"} {
		t.Run(mode, func(t *testing.T) {
			var w *recountStore
			var thread string
			if mode == "release" {
				w, thread, _ = newCodexBatchReleaseFixture(t, 1)
			} else {
				w = newRecountStore(t)
				thread = recountThreadID(2)
				w.publish(thread, recountResponse{name: "old", input: 500, output: 5, at: w.now.Add(-time.Hour)})
				w.observe(recountSeen{key: "missing", thread: thread, input: 1000, output: 1})
				w.now = w.now.Add(recountSettleAfter + time.Second)
				w.inventory()
			}
			d := new(spanDriver)
			s := d.open(t, w)
			switch mode {
			case "commit":
				d.commitErr = spanBusyError{}
			case "write":
				d.before = func(q string) error {
					if strings.Contains(q, "INSERT INTO telemetry_contributions") {
						return spanBusyError{}
					}
					return nil
				}
			}
			var got TelemetrySettleResult
			err := s.recountCodexThread(t.Context(), thread, w.now, recountSettleAfter, &codexSourceView{}, &got)
			if mode == "release" {
				if err != nil || got != (TelemetrySettleResult{Changed: true}) || d.hits(countedSpanSQL) != 0 || d.hits("WITH times(at)") != 0 {
					t.Fatalf("release used append span: %+v %v", got, err)
				}
				return
			}
			if !errors.Is(err, spanBusyError{}) || got != (TelemetrySettleResult{}) || d.hits(codexRecountReserve) != 1 {
				t.Fatalf("unconfirmed review replayed: %+v err=%v attempts=%d", got, err, d.hits(codexRecountReserve))
			}
			committed := 0
			if mode == "commit" {
				committed = 1
			}
			w.want("SELECT count(*) FROM telemetry_contributions", committed)
			if err := w.db.recountCodexThread(t.Context(), thread, w.now, recountSettleAfter, &codexSourceView{}, &got); err != nil || got.Owned != 1-committed {
				t.Fatalf("recovery %+v %v", got, err)
			}
			w.want("SELECT count(*) FROM telemetry_contributions", 1)
		})
	}
}
