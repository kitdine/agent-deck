package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"slices"
	"strings"
	"testing"
	"time"

	"modernc.org/sqlite"
)

// These cases run the recount against a real database. Observations arrive
// through ApplyTelemetryObservations, inventories through AcceptInventory and
// FinishInventory, and reviews through SettleTelemetry. Responses are written
// the way a publication writes them, with the ledger decision taken from
// CodexRecount; the usage package has the cases that read real transcripts.

const (
	recountVersion     = "0.169.0"
	recountSettleAfter = 10 * time.Minute
)

func recountThreadID(n int) string { return fmt.Sprintf("019a1234-abcd-7000-8000-%012d", n) }

type recountStore struct {
	t           *testing.T
	root        string
	db          *Store
	now         time.Time
	total       int64
	inventories int
	// quiet leaves the checks out while many threads are set up.
	quiet bool
}

func newRecountStore(t *testing.T) *recountStore {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	w := &recountStore{t: t, root: t.TempDir(), now: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)}
	w.reopen()
	return w
}

func (w *recountStore) reopen() {
	w.t.Helper()
	if w.db != nil {
		if err := w.db.Close(); err != nil {
			w.t.Fatal(err)
		}
	}
	db, err := Open(context.Background(), w.root)
	if err != nil {
		w.t.Fatal(err)
	}
	w.db = db
	w.t.Cleanup(func() { db.Close() })
}

// withoutHints turns off every early wake for the test.
func withoutHints(t *testing.T) {
	t.Helper()
	codexRecountHints = false
	t.Cleanup(func() { codexRecountHints = true })
}

func (w *recountStore) exec(query string, args ...any) {
	w.t.Helper()
	ownershipExec(w.t, w.db.DB, query, args...)
}

func (w *recountStore) int(query string, args ...any) int {
	w.t.Helper()
	return ownershipCount(w.t, w.db.DB, query, args...)
}

func (w *recountStore) want(query string, want int, args ...any) {
	w.t.Helper()
	if got := w.int(query, args...); got != want {
		w.t.Fatalf("%s %v = %d, want %d", query, args, got, want)
	}
}

// recountSeen is one telemetry record. The times default to now.
type recountSeen struct {
	key, thread   string
	input, output int64
	cached        int64
	model         string
	version       string
	source        string
	response      string
	at, received  time.Time
	unobserved    bool
	unrecorded    bool
}

func (w *recountStore) record(s recountSeen) TelemetryObservation {
	if s.at.IsZero() {
		s.at = w.now
	}
	if s.received.IsZero() {
		s.received = s.at
	}
	if s.model == "" {
		s.model = "gpt-5"
	}
	if s.version == "" {
		s.version = recountVersion
	}
	if s.source == "" {
		s.source = "receiver"
	}
	zero := int64(0)
	o := TelemetryObservation{Key: s.key, Source: s.source, Producer: "codex_exec", ProducerVersion: s.version, Originator: "codex_exec",
		EventName: TelemetryAdmittedEventName, EventKind: TelemetryAdmittedEventKind, Transport: TelemetryAdmittedTransport,
		RecordAt: formatTelemetryTime(s.at), ObservedAt: formatTelemetryTime(s.at), ReceivedAt: formatTelemetryTime(s.received),
		Model: s.model, ResponseID: s.response, RequestID: s.key, ThreadID: s.thread,
		InputTokens: &s.input, OutputTokens: &s.output, CachedTokens: &s.cached, CacheWriteTokens: &zero, Metered: true,
		SupportEntry: "codex_exec/" + s.version + "/codex_exec/sse", State: "pending", Reason: "ownership_not_settled"}
	if s.unobserved {
		o.ObservedAt = ""
	}
	if s.unrecorded {
		o.RecordAt = ""
	}
	return o
}

func (w *recountStore) observe(seen ...recountSeen) {
	w.t.Helper()
	var batch []TelemetryObservation
	for _, s := range seen {
		batch = append(batch, w.record(s))
	}
	if _, err := w.db.ApplyTelemetryObservations(context.Background(), batch, nil, nil); err != nil {
		w.t.Fatal(err)
	}
	w.check()
}

// recountResponse is one response of a transcript. A projection has no thread
// of its own; it is published by the source of the thread that reads it.
type recountResponse struct {
	name, thread  string
	input, output int64
	cached        int64
	model         string
	at            time.Time
	projection    bool
	// counted writes the row the way an earlier version did, without asking.
	counted bool
}

func recountSourcePath(thread string) string {
	return "/fixture/.codex/sessions/rollout-2026-12-01T08-00-00-" + strings.ToLower(thread) + ".jsonl"
}

// publish writes the responses of one source in one transaction.
func (w *recountStore) publish(reader string, responses ...recountResponse) {
	w.t.Helper()
	ctx := context.Background()
	tx, err := w.db.DB.BeginTx(ctx, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	defer tx.Rollback()
	path := recountSourcePath(reader)
	if _, err := tx.Exec(`INSERT OR IGNORE INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,thread_id,client,source_kind)
		VALUES(?,?,1,1,'',?,?,'codex','transcript')`, path, path, reader, reader); err != nil {
		w.t.Fatal(err)
	}
	batch, err := BeginRolloutSettlement(ctx, tx, reader)
	if err != nil {
		w.t.Fatal(err)
	}
	recount := NewCodexRecount(w.now)
	for _, r := range responses {
		if r.model == "" {
			r.model = "gpt-5"
		}
		if r.at.IsZero() {
			r.at = w.now
		}
		if r.thread == "" {
			r.thread = reader
		}
		digest, kind, thread := telemetryResponseDigest(r.name), "execution", r.thread
		if r.projection {
			kind, thread = "guardian", ""
		}
		offset := int64(crc32.ChecksumIEEE([]byte(r.name)))
		candidate := map[string]any{"Source": path, "Thread": thread, "Session": reader, "Turn": "t", "At": formatTelemetryTime(r.at), "Kind": kind, "Model": r.model, "Pair": "", "Offset": offset,
			"Usage": map[string]int64{"Input": r.input, "Cached": r.cached, "Output": r.output}}
		key := codexResponseKeyPrefix + digest + ":" + kind + ":" + strings.ToLower(thread)
		// What the ledger already knows about the response.
		var representations []any
		booked, known, linked := false, false, false
		var oldKey, oldFacts string
		if err := tx.QueryRow(`SELECT e.event_key,f.facts_json FROM usage_events e JOIN usage_request_facts f USING(event_key)
			WHERE e.event_key>=? AND e.event_key<?`, codexResponseKeyPrefix+digest+":", codexResponseKeyPrefix+digest+":~").Scan(&oldKey, &oldFacts); err == nil {
			rollout, _, err := readCodexRollout(oldFacts)
			if err != nil {
				w.t.Fatal(err)
			}
			known, booked, linked = true, rollout.Measured, rollout.Scope == "guardian"
			if err := json.Unmarshal(rollout.Representations, &representations); err != nil {
				w.t.Fatal(err)
			}
			if rollout.Scope == "execution" && r.projection {
				continue // the execution stays the row of the response
			}
		}
		if !slices.ContainsFunc(representations, func(c any) bool { return c.(map[string]any)["Kind"] == kind }) {
			representations = append(representations, candidate)
		}
		vector := UsageEvidenceVector{Session: reader, Model: r.model, EventAt: formatTelemetryTime(r.at), Input: r.input, CachedInput: r.cached, Output: r.output}
		var state CodexLogState
		if !r.counted {
			state, err = recount.SettleLog(ctx, tx, CodexLog{Digest: digest, Thread: thread, Usage: vector, Projected: r.projection, Linked: linked, Booked: booked})
		}
		if err != nil {
			w.t.Fatal(err)
		}
		if known {
			if _, err := tx.Exec(`DELETE FROM usage_events WHERE event_key=?`, oldKey); err != nil {
				w.t.Fatal(err)
			}
			if _, err := tx.Exec(`DELETE FROM usage_request_facts WHERE event_key=?`, oldKey); err != nil {
				w.t.Fatal(err)
			}
		}
		stored := vector
		encoded, err := json.Marshal(representations)
		if err != nil {
			w.t.Fatal(err)
		}
		rollout := codexStoredRollout{Scope: kind, Measured: state.Paid(), CountedBy: state.CountedBy, Held: state.Held, Representations: encoded}
		if !state.Paid() {
			stored.Model, stored.Input, stored.CachedInput, stored.Output = "", 0, 0, 0
			if state.Held {
				rollout.Warning = CodexRecountAmbiguous
			}
		}
		facts, err := json.Marshal(map[string]any{"codex_rollout": rollout})
		if err != nil {
			w.t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,source_path,source_offset)
			VALUES(?,'codex',?,'t',?,?,?,?,?,?,?)`, key, reader, vector.EventAt, stored.Model, stored.Input, stored.CachedInput, stored.Output, path, offset); err != nil {
			w.t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO usage_request_facts(event_key,facts_json) VALUES(?,?)`, key, string(facts)); err != nil {
			w.t.Fatal(err)
		}
		if state.TakeOver != "" {
			if _, err := batch.TakeOver(state.TakeOver, RolloutExecution{Thread: reader, ResponseDigest: digest, Source: path, EventKey: key, Offset: offset,
				Family: "codex_response", UsageEvidenceVector: vector}); err != nil {
				w.t.Fatal(err)
			}
		}
	}
	if err := batch.Finalize(ctx, tx, w.now); err != nil {
		w.t.Fatal(err)
	}
	if err := recount.Finish(ctx, tx, reader); err != nil {
		w.t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		w.t.Fatal(err)
	}
	w.check()
}

// legacy adds counted usage without a response identity.
func (w *recountStore) legacy(thread, key string, input int64) {
	w.t.Helper()
	path := recountSourcePath(thread)
	w.exec(`INSERT OR IGNORE INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,thread_id,client,source_kind)
		VALUES(?,?,1,1,'',?,?,'codex','transcript')`, path, path, thread, thread)
	w.exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset)
		VALUES(?,'codex',?,'l',?,'gpt-5',?,0,?,0)`, key, thread, formatTelemetryTime(w.now), input, path)
}

func (w *recountStore) inventory() {
	w.t.Helper()
	ctx := context.Background()
	w.inventories++
	id := fmt.Sprintf("inventory-%d", w.inventories)
	var epoch int64
	if err := w.db.DB.QueryRow(`SELECT epoch FROM derived_snapshot_generation WHERE singleton=1`).Scan(&epoch); err != nil {
		w.t.Fatal(err)
	}
	if err := w.db.AcceptInventory(ctx, id, epoch, nil, w.now); err != nil {
		w.t.Fatal(err)
	}
	if err := w.db.FinishInventory(ctx, id, "complete"); err != nil {
		w.t.Fatal(err)
	}
	w.check()
}

func (w *recountStore) listen(start, end time.Time) {
	w.t.Helper()
	ended := ""
	if !end.IsZero() {
		ended = formatTelemetryTime(end)
	}
	w.exec(`INSERT INTO telemetry_coverage(kind,started_at,ended_at,reason) VALUES('listening',?,?,'')`, formatTelemetryTime(start), ended)
}

func (w *recountStore) settle() TelemetrySettleResult {
	w.t.Helper()
	result, err := w.db.SettleTelemetry(context.Background(), w.now, recountSettleAfter)
	if err != nil {
		w.t.Fatal(err)
	}
	w.check()
	return result
}

// pass moves the clock and settles.
func (w *recountStore) pass(d time.Duration) TelemetrySettleResult {
	w.t.Helper()
	w.now = w.now.Add(d)
	return w.settle()
}

// ripen lets what was just recorded pass its waiting period and an inventory.
func (w *recountStore) ripen() TelemetrySettleResult {
	w.t.Helper()
	w.now = w.now.Add(recountSettleAfter + time.Second)
	w.inventory()
	return w.settle()
}

func (w *recountStore) status() *CodexRecountStatus {
	w.t.Helper()
	status, err := w.db.CodexRecountStatus(context.Background(), w.now)
	if err != nil {
		w.t.Fatal(err)
	}
	return status
}

func (w *recountStore) state(want string) *CodexRecountStatus {
	w.t.Helper()
	status := w.status()
	if status.State != want {
		w.t.Fatalf("state %+v, want %s\n%s", status, want, w.dump())
	}
	return status
}

func (w *recountStore) counted(key string) bool {
	w.t.Helper()
	return w.int(`SELECT count(*) FROM telemetry_observations WHERE observation_key=? AND state='otel_owned'`, key) == 1
}

func (w *recountStore) sum() int64 {
	return int64(w.int(`SELECT COALESCE(sum(input_tokens+output_tokens),0) FROM usage_events`))
}

func (w *recountStore) dump() string {
	return i3Dump(w.t, w.db.DB, `SELECT 'thread '||thread||' wanted='||wanted||' done='||done||' voted='||voted||' more='||more||' due='||COALESCE(due_ms,'-')||' tries='||tries
		||' waits='||wait_inventory||wait_bucket||wait_votes||' hold='||hold FROM codex_recount_threads
		UNION ALL SELECT 'seat '||substr(digest,1,8)||' '||thread||' projected='||projected||' by='||counted_by||' held='||held FROM codex_recount_seats
		UNION ALL SELECT 'missing '||scope||' '||input_tokens||'/'||output_tokens||' '||shortfall FROM codex_recount_shortfalls
		UNION ALL SELECT 'stop '||scope||' '||reason FROM codex_recount_stops
		UNION ALL SELECT 'suspect '||observation_key||' '||thread||' '||COALESCE(recorded_at,'-') FROM codex_recount_suspects
		UNION ALL SELECT 'observation '||observation_key||' '||thread_id||' '||input_tokens||'/'||output_tokens||' '||state||'/'||reason FROM telemetry_observations
		UNION ALL SELECT 'event '||substr(event_key,1,40)||' '||input_tokens||'/'||output_tokens FROM usage_events ORDER BY 1`)
}

// verdicts is everything a repeated review must leave alone: all but the
// schedule and the evidence generation.
func (w *recountStore) verdicts() string {
	return i3Dump(w.t, w.db.DB, `SELECT 'thread '||thread||' '||wanted||' '||done||' '||voted||' '||more||' '||wait_inventory||wait_bucket||wait_votes||' '||hold FROM codex_recount_threads
		UNION ALL SELECT 'seat '||digest||' '||thread||' '||projected||' '||counted_by||' '||held FROM codex_recount_seats
		UNION ALL SELECT 'missing '||scope||' '||input_tokens||'/'||output_tokens||' '||shortfall FROM codex_recount_shortfalls
		UNION ALL SELECT 'stop '||scope||' '||reason||' '||stopped_at FROM codex_recount_stops
		UNION ALL SELECT 'suspect '||observation_key||' '||COALESCE(recorded_at,'-') FROM codex_recount_suspects
		UNION ALL SELECT 'observation '||observation_key||' '||state||'/'||reason FROM telemetry_observations
		UNION ALL SELECT 'event '||event_key||' '||input_tokens||'/'||output_tokens||' '||facts_json FROM usage_events LEFT JOIN usage_request_facts USING(event_key) ORDER BY 1`)
}

// undecidedWithoutOrder is empty after every committed write: whatever is
// undecided has a review time, whether or not anything wakes its thread.
const undecidedWithoutOrder = `WITH pending_threads(thread) AS (
  SELECT thread FROM codex_recount_seats WHERE held = 1 AND thread <> ''
  UNION
  SELECT s.thread FROM codex_recount_suspects s
    WHERE NOT EXISTS (SELECT 1 FROM codex_recount_stops st WHERE st.scope IN ('*', s.version))
  UNION
  SELECT f.scope FROM codex_recount_shortfalls f
    WHERE f.scope <> '' AND f.shortfall > 0
      AND NOT EXISTS (SELECT 1 FROM codex_recount_stops st WHERE st.scope = '*')
      AND NOT (
        EXISTS (SELECT 1 FROM telemetry_observations o WHERE lower(o.thread_id) = f.scope AND o.source = 'receiver' AND o.metered = 1 AND o.response_id = '')
        AND NOT EXISTS (
          SELECT 1 FROM telemetry_observations o
          WHERE lower(o.thread_id) = f.scope AND o.source = 'receiver' AND o.metered = 1 AND o.response_id = '' AND o.observed_at <> ''
            AND NOT EXISTS (SELECT 1 FROM codex_recount_stops st WHERE st.scope = o.producer_version)))
  UNION
  SELECT s.thread FROM codex_recount_shortfalls f
    JOIN codex_recount_seats s ON f.scope = '' AND f.shortfall > 0
     AND s.input_tokens = f.input_tokens AND s.output_tokens = f.output_tokens AND s.thread <> ''
    WHERE NOT EXISTS (SELECT 1 FROM codex_recount_stops st WHERE st.scope = '*')
      AND NOT (
        EXISTS (SELECT 1 FROM telemetry_observations o WHERE lower(o.thread_id) = s.thread AND o.source = 'receiver' AND o.metered = 1 AND o.response_id = '')
        AND NOT EXISTS (
          SELECT 1 FROM telemetry_observations o
          WHERE lower(o.thread_id) = s.thread AND o.source = 'receiver' AND o.metered = 1 AND o.response_id = '' AND o.observed_at <> ''
            AND NOT EXISTS (SELECT 1 FROM codex_recount_stops st WHERE st.scope = o.producer_version)))
  UNION
  SELECT thread FROM codex_recount_threads WHERE wait_inventory = 1 OR wait_bucket = 1 OR wait_votes = 1 OR more = 1
  UNION
  SELECT lower(o.thread_id) FROM telemetry_observations o
    WHERE o.source = 'receiver' AND o.metered = 1 AND o.response_id = ''
      AND o.observed_at <> '' AND o.thread_id <> ''
      AND COALESCE(o.input_tokens, 0) + COALESCE(o.output_tokens, 0) > 0
      AND (o.state = 'pending'
           OR (o.state = 'jsonl_owned'
               AND o.reason IN ('jsonl_evidence', 'jsonl_overlap_suppressed', 'jsonl_retained_legacy_suppressed')
               AND EXISTS (SELECT 1 FROM codex_recount_state st WHERE st.seeded = 1)))
      AND NOT EXISTS (SELECT 1 FROM codex_recount_stops st WHERE st.scope IN ('*', o.producer_version))
)
SELECT p.thread FROM pending_threads p LEFT JOIN codex_recount_threads t ON t.thread = p.thread
WHERE t.thread IS NULL OR t.due_ms IS NULL
UNION ALL
-- What no thread owns is reviewed by a thread with telemetry in its bucket.
SELECT 'bucket '||b.i||'/'||b.o FROM (
    SELECT input_tokens i,output_tokens o FROM codex_recount_seats WHERE held=1 AND thread=''
    UNION SELECT input_tokens,output_tokens FROM codex_recount_shortfalls WHERE scope='') b
WHERE NOT EXISTS (SELECT 1 FROM telemetry_observations o JOIN codex_recount_threads t ON t.thread=lower(o.thread_id)
    WHERE o.input_tokens=b.i AND o.output_tokens=b.o AND o.metered=1 AND t.due_ms IS NOT NULL)`

// check holds after every committed write: usage never falls, nothing
// undecided is left without a review or reported as complete, and every
// response without tokens can still be restored.
func (w *recountStore) check() {
	w.t.Helper()
	if w.quiet {
		return
	}
	if total := w.sum(); total < w.total {
		w.t.Fatalf("usage fell from %d to %d\n%s", w.total, total, w.dump())
	} else {
		w.total = total
	}
	if lost := i3Dump(w.t, w.db.DB, undecidedWithoutOrder); lost != "" {
		w.t.Fatalf("undecided without a review time: %s\n%s", lost, w.dump())
	}
	tx, err := w.db.DB.BeginTx(context.Background(), nil)
	if err != nil {
		w.t.Fatal(err)
	}
	defer tx.Rollback()
	if err := ValidateCodexRecount(context.Background(), tx); err != nil {
		w.t.Fatalf("%v\n%s", err, w.dump())
	}
	status := w.status()
	open := status.AmbiguousShortfall
	for reason, n := range status.HeldRequests {
		if reason != string(codexHoldStopped) {
			open += n
		}
	}
	if late := w.int(`SELECT count(*) FROM codex_recount_threads WHERE due_ms>?`, w.now.Add(recountSettleAfter).UnixMilli()+1); late != 0 {
		w.t.Fatalf("%d reviews are more than ten minutes away\n%s", late, w.dump())
	}
	if (open != 0 || w.int(`SELECT count(*) FROM codex_recount_threads WHERE due_ms IS NOT NULL OR more=1`) != 0) && status.State == "complete" {
		w.t.Fatalf("open requests reported as complete: %+v\n%s", status, w.dump())
	}
}

func TestCodexRecountGates(t *testing.T) {
	thread := recountThreadID(1)
	// The thread has a transcript with another request, and telemetry of one
	// request that the transcript lacks.
	setup := func(t *testing.T, seen recountSeen) *recountStore {
		w := newRecountStore(t)
		w.publish(thread, recountResponse{name: "other", input: 50, output: 5, at: w.now.Add(-time.Hour)})
		seen.key, seen.thread, seen.input, seen.output = "a", thread, 100, 10
		w.observe(seen)
		return w
	}
	t.Run("age", func(t *testing.T) {
		start := time.Date(2026, 12, 1, 8, 0, 0, 500_000, time.UTC) // half a millisecond past
		w := setup(t, recountSeen{at: start})
		w.now = start.Add(time.Minute)
		w.inventory()
		for _, early := range []time.Duration{599_999 * time.Millisecond, recountSettleAfter - time.Nanosecond, recountSettleAfter} {
			w.now = start.Add(early)
			w.settle()
			if w.counted("a") {
				t.Fatalf("counted after %v", early)
			}
			if due := w.int(`SELECT due_ms FROM codex_recount_threads`); int64(due) != start.UnixMilli()+600_001 {
				t.Fatalf("due %d, want the first millisecond at or after ten minutes", due)
			}
		}
		w.state("waiting")
		w.now = start.Add(recountSettleAfter + time.Millisecond)
		w.state("running")
		if result := w.settle(); !w.counted("a") || result.Owned != 1 || !result.Changed {
			t.Fatalf("not counted in time: %+v\n%s", result, w.dump())
		}
		if s := w.state("complete"); s.AddedRequests != 1 {
			t.Fatalf("status %+v", s)
		}
		w.want(`SELECT count(*) FROM codex_recount_threads WHERE due_ms IS NOT NULL OR tries<>0 OR done<>wanted`, 0)
	})
	t.Run("inventory", func(t *testing.T) {
		w := setup(t, recountSeen{})
		w.inventory() // captured at the very moment of reception
		if w.pass(recountSettleAfter); w.counted("a") {
			t.Fatal("an inventory that is not newer than the record admitted it")
		}
		w.want(`SELECT wait_inventory FROM codex_recount_threads`, 1)
		w.now = w.now.Add(time.Second)
		w.inventory()
		w.state("running") // woken, not waiting for its next review
		if w.settle(); !w.counted("a") {
			t.Fatalf("a newer inventory did not admit the record\n%s", w.dump())
		}
	})
	t.Run("unpublished", func(t *testing.T) {
		w := setup(t, recountSeen{})
		w.now = w.now.Add(recountSettleAfter)
		w.inventory()
		w.exec(`INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES('active',9,?,1,'pending')`, formatTelemetryTime(w.now))
		w.exec(`INSERT INTO domain_coverage_heads(singleton,inventory_id) VALUES(1,'active') ON CONFLICT(singleton) DO UPDATE SET inventory_id='active'`)
		w.exec(`INSERT INTO source_domain_checkpoints(inventory_id,source_path,identity,captured_end,state) VALUES('active',?,'',0,'pending')`, recountSourcePath(thread))
		if w.settle(); w.counted("a") || w.status().HeldRequests["source"] != 1 {
			t.Fatalf("an unpublished source did not hold the record\n%s", w.dump())
		}
		w.exec(`UPDATE source_domain_checkpoints SET state='complete'`)
		w.publish(thread) // the source is read, without anything new in it
		if w.settle(); !w.counted("a") {
			t.Fatalf("the publication did not release the record\n%s", w.dump())
		}
	})
	t.Run("without observed time", func(t *testing.T) {
		w := setup(t, recountSeen{unobserved: true})
		w.ripen()
		if w.counted("a") {
			t.Fatal("a record without its time was counted")
		}
		w.state("complete")
		w.want(`SELECT count(*) FROM codex_recount_threads WHERE due_ms IS NOT NULL`, 0)
	})
}

func TestCodexRecountLegacyHold(t *testing.T) {
	thread, child := recountThreadID(1), recountThreadID(2)
	w := newRecountStore(t)
	w.publish(thread, recountResponse{name: "other", input: 50, output: 5, at: w.now.Add(-time.Hour)})
	w.legacy(thread, "legacy", 300)
	w.observe(recountSeen{key: "a", thread: strings.ToUpper(thread), input: 100, output: 10})
	w.ripen()
	if w.counted("a") || w.state("waiting").HeldRequests["legacy"] != 1 {
		t.Fatalf("usage that can cover several requests did not hold the record\n%s", w.dump())
	}
	// A child billed to its parent is legacy usage of the child only.
	w.exec(`UPDATE usage_source_files SET thread_id=? WHERE path=?`, child, recountSourcePath(thread))
	w.exec(`DELETE FROM usage_events WHERE event_key<>'legacy'; DELETE FROM usage_request_facts`)
	w.total = 0
	w.publish(child, recountResponse{name: "mine", input: 7, output: 1, at: w.now.Add(-time.Hour)})
	w.exec(`UPDATE codex_recount_threads SET due_ms=0`)
	if w.settle(); !w.counted("a") {
		t.Fatalf("the legacy usage of another thread held the record\n%s", w.dump())
	}
	w.observe(recountSeen{key: "b", thread: child, input: 100, output: 10})
	w.ripen()
	if w.counted("b") || w.status().HeldRequests["legacy"] != 1 {
		t.Fatalf("a child's own legacy usage was looked for under its billing session\n%s", w.dump())
	}
	// Once the usage is mapped to a response, the recount goes on by itself.
	w.exec(`DELETE FROM usage_events WHERE event_key='legacy'`)
	w.total = 0
	w.publish(child, recountResponse{name: "mapped", input: 300, at: w.now.Add(-time.Hour)})
	if w.settle(); !w.counted("b") {
		t.Fatalf("mapped usage still holds the record\n%s", w.dump())
	}
	w.state("complete")
}

// In a bucket that threads share, a record its own thread's legacy usage may
// cover competes for no response of another thread.
func TestCodexRecountLegacyBesideAnotherThread(t *testing.T) {
	// The thread without legacy usage is reviewed last, so its result stands.
	legacy, thread, parent := recountThreadID(1), recountThreadID(2), recountThreadID(3)
	for _, held := range []bool{true, false} {
		w := newRecountStore(t)
		w.publish(parent, recountResponse{name: "g", input: 100, output: 10, projection: true, at: w.now.Add(-time.Hour)})
		w.publish(thread, recountResponse{name: "other", input: 50, output: 5, at: w.now.Add(-time.Hour)})
		w.publish(legacy, recountResponse{name: "else", input: 60, output: 5, at: w.now.Add(-time.Hour)})
		if held {
			w.legacy(legacy, "legacy", 300)
		}
		w.observe(recountSeen{key: "a", thread: thread, input: 100, output: 10}, recountSeen{key: "b", thread: legacy, input: 100, output: 10})
		w.ripen()
		w.passes(3, time.Minute)
		// Two records for one response are a shortfall, one is not.
		if s := w.state("waiting"); s.AmbiguousShortfall+s.HeldRequests["legacy"] != 1 || held != (s.HeldRequests["legacy"] == 1) || w.counted("a") || w.counted("b") {
			t.Fatalf("legacy=%t: status %+v\n%s", held, s, w.dump())
		}
	}
}

// Knowing which thread a source belongs to is new evidence for that thread,
// also when it waited for nothing.
func TestCodexRecountMappedSource(t *testing.T) {
	thread := recountThreadID(1)
	w := newRecountStore(t)
	w.observe(recountSeen{key: "a", thread: thread, input: 100, output: 10})
	w.ripen()
	w.state("complete")
	w.want(`SELECT count(*) FROM telemetry_sessions`, 1)
	w.legacy(thread, "legacy", 300)
	w.exec(`UPDATE usage_source_files SET thread_id=NULL`)
	wanted := w.int(`SELECT wanted FROM codex_recount_threads`)
	if _, err := w.db.SaveSourceThreadIdentities(t.Context(), []SourceThreadIdentity{{Path: recountSourcePath(thread), Identity: recountSourcePath(thread), ThreadID: strings.ToUpper(thread)}}, w.now); err != nil {
		t.Fatal(err)
	}
	w.want(`SELECT count(*) FROM codex_recount_threads WHERE wanted>? AND due_ms<=?`, 1, wanted, w.now.UnixMilli())
	w.settle()
	w.want(`SELECT count(*) FROM telemetry_sessions`, 0)
	w.state("complete")
}

// Tokens a response already holds stay its own, also when its row cannot be
// found under the thread that is known by now.
func TestCodexRecountKeepsBookedResponse(t *testing.T) {
	thread := recountThreadID(1)
	w := newRecountStore(t)
	w.observe(recountSeen{key: "a", thread: thread, input: 100, output: 10})
	w.ripen()
	w.want(`SELECT count(*) FROM telemetry_contributions`, 1)
	for _, cached := range []int64{0, 50} {
		tx, err := w.db.DB.Begin()
		if err != nil {
			t.Fatal(err)
		}
		state, err := NewCodexRecount(w.now).SettleLog(t.Context(), tx, CodexLog{Digest: telemetryResponseDigest("b"), Thread: thread, Booked: true,
			Usage: UsageEvidenceVector{Session: thread, Model: "gpt-5", EventAt: formatTelemetryTime(w.now), Input: 100, CachedInput: cached, Output: 10}})
		if err != nil || !state.Paid() || state.TakeOver != "" {
			t.Errorf("cached=%d: a booked response lost its place: %+v %v", cached, state, err)
		}
		tx.Rollback()
	}
}

// A registration never forgets that a projection was seen, whatever a later
// write knows about it.
func TestCodexRecountSeatStaysProjected(t *testing.T) {
	w := newRecountStore(t)
	tx, err := w.db.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	seat := codexSeat{codexRecountLog{digest: "d", projected: true}, codexCounts{100, 10}}
	for _, held := range []bool{false, true} {
		seat.held, seat.projected = held, !held
		if err := seat.put(t.Context(), tx); err != nil {
			t.Fatal(err)
		}
		var projected bool
		if err := tx.QueryRow(`SELECT projected FROM codex_recount_seats WHERE held=?`, held).Scan(&projected); err != nil || !projected {
			t.Fatalf("held=%t: the registration is not a projection: %v", held, err)
		}
	}
}

// The queue reviews what is due in order of its time, and what is left over
// the next time any process settles.
func TestCodexRecountQueue(t *testing.T) {
	w := newRecountStore(t)
	const threads = 250
	w.quiet = true
	var seen []recountSeen
	for n := range threads {
		w.publish(recountThreadID(n), recountResponse{name: fmt.Sprint("other", n), input: 50, output: 5, at: w.now.Add(-time.Hour)})
		seen = append(seen, recountSeen{key: fmt.Sprintf("o%03d", n), thread: recountThreadID(n), input: 100, output: 10})
	}
	w.quiet = false
	w.observe(seen...)
	w.now = w.now.Add(recountSettleAfter + time.Second)
	w.inventory()
	w.exec(`UPDATE codex_recount_threads SET due_ms=1000`)
	rounds := 0
	for w.status().State != "complete" {
		if rounds++; rounds > threads {
			t.Fatalf("no progress\n%s", w.dump())
		}
		started := time.Now()
		w.settle()
		if elapsed := time.Since(started); elapsed > codexRecountBudget+5*time.Second {
			t.Fatalf("one pass took %v", elapsed)
		}
		// Whatever is left is later in the order than everything done.
		w.want(`SELECT count(*) FROM codex_recount_threads a JOIN codex_recount_threads b ON a.due_ms IS NULL AND b.due_ms IS NOT NULL AND a.thread>b.thread`, 0)
	}
	w.want(`SELECT count(*) FROM telemetry_observations WHERE state='otel_owned' AND reason='jsonl_request_missing'`, threads)
	// With nothing undecided a pass reviews no thread.
	before := w.dump()
	if result := w.pass(time.Hour); result != (TelemetrySettleResult{}) || w.dump() != before {
		t.Fatalf("an idle pass changed something: %+v", result)
	}
}

// The reviews of a pass share what they know about the sources, until anyone
// writes something that it depends on.
func TestCodexRecountSharedSourceView(t *testing.T) {
	w := newRecountStore(t)
	for n := 1; n <= 4; n++ {
		w.publish(recountThreadID(n), recountResponse{name: fmt.Sprint(n), input: int64(n), output: 1, at: w.now.Add(-time.Hour)})
		w.observe(recountSeen{key: fmt.Sprint("o", n), thread: recountThreadID(n), input: 100, output: 10})
	}
	w.now = w.now.Add(recountSettleAfter + time.Second)
	w.inventory()
	var view codexSourceView
	review := func(n int) {
		t.Helper()
		if err := w.db.recountCodexThread(t.Context(), recountThreadID(n), w.now, recountSettleAfter, &view, &TelemetrySettleResult{}); err != nil {
			t.Fatal(err)
		}
	}
	review(1)
	shared := view.rollouts
	review(2)
	if view.rollouts != shared || !w.counted("o1") || !w.counted("o2") {
		t.Fatalf("the sources were read again\n%s", w.dump())
	}
	// Another connection adds usage that can cover several requests.
	w.legacy(recountThreadID(3), "legacy", 300)
	review(3)
	if view.rollouts == shared || w.counted("o3") || w.status().HeldRequests["legacy"] != 1 {
		t.Fatalf("the change of a source went unnoticed\n%s", w.dump())
	}
	shared = view.rollouts
	w.exec(`INSERT INTO source_domain_checkpoints(inventory_id,source_path,identity,captured_end,state) SELECT inventory_id,?,'i',1,'pending' FROM domain_coverage_heads`, recountSourcePath(recountThreadID(4)))
	review(4)
	if view.rollouts == shared || w.counted("o4") || w.status().HeldRequests["source"] != 1 {
		t.Fatalf("the change of the coverage went unnoticed\n%s", w.dump())
	}
}

// interruptedDriver runs before ahead of every request for the writer lock of
// a review.
type interruptedDriver struct{ before func() }

type interruptedConn struct {
	driver.Conn
	d *interruptedDriver
}

func (d *interruptedDriver) Open(name string) (driver.Conn, error) {
	conn, err := (&sqlite.Driver{}).Open(name)
	return &interruptedConn{conn, d}, err
}

func (c *interruptedConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
}

func (c *interruptedConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if query == codexRecountReserve {
		c.d.before()
	}
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
}

// A review reads without the writer lock. Whatever is committed until it gets
// the lock is part of what it decides on, and it always gets it in the end.
func TestCodexRecountReadsBeforeItLocks(t *testing.T) {
	thread := recountThreadID(1)
	for _, tc := range []struct {
		name            string
		commits, starts int
		legacy, counted bool
	}{
		{"nobody writes", 0, 1, false, true},
		{"usage that can cover it", 1, 2, true, false},
		{"twice", 2, 3, false, true},
		{"every time", 4, 5, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newRecountStore(t)
			w.publish(thread, recountResponse{name: "other", input: 50, output: 5, at: w.now.Add(-time.Hour)})
			w.observe(recountSeen{key: "a", thread: thread, input: 100, output: 10})
			w.now = w.now.Add(recountSettleAfter + time.Second)
			w.inventory()
			starts := 0
			d := &interruptedDriver{before: func() {
				if starts++; starts > tc.commits {
					return
				}
				if tc.legacy {
					w.legacy(thread, "legacy", 300)
				} else {
					w.exec(`UPDATE codex_recount_state SET seed_cursor=seed_cursor+1`)
				}
			}}
			name := fmt.Sprintf("interrupted-%p", d)
			sql.Register(name, d)
			db, err := sql.Open(name, w.db.path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var result TelemetrySettleResult
			if err := (&Store{DB: db}).recountCodexThread(t.Context(), thread, w.now, recountSettleAfter, &codexSourceView{}, &result); err != nil {
				t.Fatal(err)
			}
			if starts != tc.starts || w.counted("a") != tc.counted || result.Changed != tc.counted {
				t.Fatalf("asked %d times for the lock, want %d, result %+v\n%s", starts, tc.starts, result, w.dump())
			}
			w.check()
		})
	}
}

func TestCodexRecountBudget(t *testing.T) {
	w := newRecountStore(t)
	for n := range 3 {
		w.publish(recountThreadID(n), recountResponse{name: fmt.Sprint("other", n), input: 50, output: 5, at: w.now.Add(-time.Hour)})
		w.observe(recountSeen{key: fmt.Sprint("o", n), thread: recountThreadID(n), input: 100, output: 10})
	}
	w.now = w.now.Add(recountSettleAfter + time.Second)
	w.inventory()
	budget := codexRecountBudget
	codexRecountBudget = 0
	t.Cleanup(func() { codexRecountBudget = budget })
	for n := range 3 {
		w.settle()
		w.want(`SELECT count(*) FROM telemetry_observations WHERE state='otel_owned'`, n+1)
	}
	w.state("complete")
}

func TestCodexRecountFallbackRecheck(t *testing.T) {
	thread := recountThreadID(1)
	// Two requests with the same counts and one response, whose telemetry can
	// be either: one request is missing, and nothing says which.
	ambiguous := func(t *testing.T) *recountStore {
		w := newRecountStore(t)
		w.publish(thread, recountResponse{name: "paid", input: 100, output: 10})
		w.observe(recountSeen{key: "a", thread: thread, input: 100, output: 10},
			recountSeen{key: "b", thread: thread, input: 100, output: 10, at: w.now.Add(time.Second)})
		return w
	}
	t.Run("delays", func(t *testing.T) {
		for tries, minutes := range map[int]int{-1: 1, 0: 1, 1: 2, 2: 4, 3: 8, 4: 10, 5: 10, 100: 10, 1 << 40: 10} {
			if got := codexRecountDelay(tries); got != time.Duration(minutes)*time.Minute {
				t.Errorf("after %d tries: %s, want %d minutes", tries, got, minutes)
			}
		}
	})
	t.Run("cold threads", func(t *testing.T) {
		withoutHints(t)
		w := newRecountStore(t)
		w.want(`SELECT seeded FROM codex_recount_state`, 1)
		// A new observation of a thread nothing knew.
		w.observe(recountSeen{key: "a", thread: thread, input: 100, output: 10})
		w.want(`SELECT count(*) FROM codex_recount_threads WHERE due_ms IS NOT NULL`, 1)
		w.publish(thread, recountResponse{name: "other", input: 50, output: 5, at: w.now.Add(-time.Hour)})
		w.reopen()
		if w.ripen(); !w.counted("a") {
			t.Fatalf("the ensured order alone did not settle the thread\n%s", w.dump())
		}
		// A held response and a shortfall, in a thread without an open order.
		w.exec(`DELETE FROM codex_recount_threads`)
		w.publish(thread, recountResponse{name: "early", input: 100, output: 10, at: w.now.Add(-48 * time.Hour)},
			recountResponse{name: "late", input: 100, cached: 1, output: 10})
		w.want(`SELECT count(*) FROM codex_recount_seats WHERE held=1`, 1)
		w.want(`SELECT count(*) FROM codex_recount_threads WHERE due_ms<=?`, 1, w.now.Add(time.Minute).UnixMilli())
		w.reopen()
		w.pass(time.Minute)
		if s := w.state("waiting"); s.AmbiguousShortfall != 1 || s.HeldRequests["ambiguous"] != 1 {
			t.Fatalf("the missing request is not visible: %+v\n%s", s, w.dump())
		}
		// New evidence settles it: the telemetry of the second request.
		w.observe(recountSeen{key: "c", thread: thread, input: 100, output: 10, at: w.now.Add(time.Second)})
		w.now = w.now.Add(time.Second)
		w.ripen()
		w.state("complete")
		w.want(`SELECT count(*) FROM codex_recount_seats WHERE counted_by<>''`, 2)
		if w.sum() != 55+220 {
			t.Fatalf("total %d\n%s", w.sum(), w.dump())
		}
	})
	t.Run("held beside another thread", func(t *testing.T) {
		// The bucket is shared, and its first member is not the thread of the
		// held response. That thread still gets an order of its own.
		withoutHints(t)
		w := newRecountStore(t)
		w.observe(recountSeen{key: "x", thread: thread, input: 100, output: 10}, recountSeen{key: "y", thread: recountThreadID(2), input: 100, output: 10})
		w.ripen()
		w.publish(recountThreadID(3), recountResponse{name: "g", input: 100, output: 10, cached: 5, projection: true})
		w.exec(`DELETE FROM codex_recount_threads`)
		w.publish(recountThreadID(2), recountResponse{name: "y1", input: 100, output: 10, cached: 1}, recountResponse{name: "y2", input: 100, output: 10, cached: 2})
		w.want(`SELECT count(*) FROM codex_recount_seats WHERE held=1 AND thread=?`, 1, recountThreadID(2))
		w.want(`SELECT count(*) FROM codex_recount_threads WHERE thread=? AND due_ms<=?`, 1, recountThreadID(2), w.now.Add(time.Minute).UnixMilli())
	})
	t.Run("a projection joins what is open", func(t *testing.T) {
		// What a thread reported alone is not reported beside the shared bucket.
		w := ambiguous(t)
		w.now = w.now.Add(2 * time.Second)
		w.ripen()
		w.want(`SELECT count(*) FROM codex_recount_shortfalls WHERE scope=?`, 1, thread)
		w.publish(recountThreadID(3), recountResponse{name: "g", input: 100, output: 10, cached: 5, projection: true})
		w.want(`SELECT count(*) FROM codex_recount_shortfalls WHERE scope<>''`, 0)
		if s := w.status(); s.State != "running" {
			t.Fatalf("state %+v", s)
		}
		w.settle()
		// The projection is counted and can be the request that was missing.
		if s := w.state("waiting"); s.AmbiguousShortfall != 0 || s.HeldRequests["guardian"] != 2 {
			t.Fatalf("status %+v\n%s", s, w.dump())
		}
	})
	t.Run("a disputed record", func(t *testing.T) {
		// A second delivery contradicts the first. Neither takes part any more,
		// and the thread is reviewed at once.
		w := ambiguous(t)
		w.now = w.now.Add(2 * time.Second)
		w.ripen()
		w.want(`SELECT count(*) FROM codex_recount_threads WHERE due_ms>?`, 1, w.now.UnixMilli())
		again := w.record(recountSeen{key: "b", thread: thread, input: 101, output: 10, at: w.now.Add(-recountSettleAfter - 2*time.Second)})
		again.Key = "b again"
		if _, err := w.db.ApplyTelemetryObservations(t.Context(), []TelemetryObservation{again}, nil, nil); err != nil {
			t.Fatal(err)
		}
		w.want(`SELECT count(*) FROM telemetry_observations WHERE state='conflict'`, 2)
		w.want(`SELECT count(*) FROM codex_recount_threads WHERE due_ms<=?`, 1, w.now.UnixMilli())
		if w.settle(); w.state("complete").AmbiguousShortfall != 0 {
			t.Fatal(w.dump())
		}
	})
	t.Run("repeated reviews", func(t *testing.T) {
		w := ambiguous(t)
		w.now = w.now.Add(2 * time.Second)
		w.ripen()
		if s := w.state("waiting"); s.AmbiguousShortfall != 1 || w.sum() != 110 {
			t.Fatalf("two instants and one response leave one request open: %+v\n%s", s, w.dump())
		}
		verdicts := w.verdicts()
		want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 10 * time.Minute}
		for n := range 100 {
			var due int64
			if err := w.db.DB.QueryRow(`SELECT due_ms FROM codex_recount_threads`).Scan(&due); err != nil {
				t.Fatal(err)
			}
			if wait := time.UnixMilli(due).Sub(w.now); wait != want[min(n, len(want)-1)] {
				t.Fatalf("review %d is due in %v, want %v", n, wait, want[min(n, len(want)-1)])
			}
			w.now = time.UnixMilli(due).UTC()
			w.settle()
			if got := w.verdicts(); got != verdicts {
				t.Fatalf("review %d changed\n%s\nto\n%s", n, verdicts, got)
			}
			w.state("waiting")
		}
	})
	t.Run("already reviewed", func(t *testing.T) {
		// Two processes read the same order. The second one finds that its turn
		// is over and leaves the delay as it is.
		w := ambiguous(t)
		w.now = w.now.Add(2 * time.Second)
		w.ripen()
		before := w.dump()
		if err := w.db.recountCodexThread(t.Context(), thread, w.now, recountSettleAfter, &codexSourceView{}, &TelemetrySettleResult{}); err != nil {
			t.Fatal(err)
		}
		if after := w.dump(); after != before {
			t.Fatalf("a second review changed\n%s\nto\n%s", before, after)
		}
	})
	t.Run("after a stop", func(t *testing.T) {
		// Nothing can admit an observation of a stopped version, so the thread
		// leaves the queue. A held response can still be booked, so it stays.
		w := newRecountStore(t)
		w.publish(thread, recountResponse{name: "other", input: 50, output: 5, at: w.now.Add(-time.Hour)})
		w.observe(recountSeen{key: "a", thread: thread, input: 100, output: 10}, recountSeen{key: "b", thread: thread, input: 200, output: 10, version: "0.170.0"})
		w.exec(`INSERT INTO codex_recount_stops(scope,reason,rule,stopped_at,evidence) VALUES(?,'repeated_mismatch',1,?,'[]')`, recountVersion, formatTelemetryTime(w.now))
		w.ripen()
		if w.counted("a") || !w.counted("b") {
			t.Fatalf("the stop of one version reached another, or not its own\n%s", w.dump())
		}
		if s := w.state("stopped"); s.HeldRequests["stopped"] != 1 {
			t.Fatalf("status %+v", s)
		}
		w.want(`SELECT count(*) FROM codex_recount_threads WHERE due_ms IS NOT NULL OR tries<>0`, 0)
	})
	t.Run("another thread becomes certain", func(t *testing.T) {
		for _, hints := range []bool{true, false} {
			t.Run(fmt.Sprintf("hints=%t", hints), func(t *testing.T) {
				if !hints {
					withoutHints(t)
				}
				// A projection was seen with these counts. B holds a response and
				// a counted record, and two records that are still too young. A has
				// one record, which can be counted once those two are.
				w := newRecountStore(t)
				a, b := recountThreadID(1), recountThreadID(2)
				w.observe(recountSeen{key: "b0", thread: b, input: 100, output: 10})
				w.ripen()
				w.publish(b, recountResponse{name: "b1", input: 100, output: 10, counted: true})
				w.exec(`INSERT INTO codex_recount_seats(digest,thread,input_tokens,output_tokens,projected) VALUES(?,?,100,10,1)`, telemetryResponseDigest("b1"), b)
				w.publish(a, recountResponse{name: "a other", input: 50, output: 5, at: w.now.Add(-time.Hour)})
				w.observe(recountSeen{key: "x", thread: a, input: 100, output: 10})
				w.pass(5 * time.Minute)
				w.observe(recountSeen{key: "b2", thread: b, input: 100, output: 10}, recountSeen{key: "b3", thread: b, input: 100, output: 10, at: w.now.Add(time.Second)})
				w.now = w.now.Add(5*time.Minute + time.Second)
				w.inventory()
				w.settle()
				w.want(`SELECT wait_bucket FROM codex_recount_threads WHERE thread=?`, 1, a)
				if s := w.state("waiting"); w.counted("x") || s.HeldRequests["guardian"] != 1 {
					t.Fatalf("setup: %+v\n%s", s, w.dump())
				}
				w.now = w.now.Add(5*time.Minute + time.Second)
				w.inventory()
				before := w.sum()
				w.exec(`UPDATE codex_recount_threads SET due_ms=? WHERE thread=? AND due_ms<=?`, w.now.Add(time.Minute).UnixMilli(), a, w.now.UnixMilli())
				w.settle()
				if w.counted("x") != hints {
					t.Fatalf("counted at once = %t, want %t\n%s", w.counted("x"), hints, w.dump())
				}
				for range 10 {
					w.pass(time.Minute)
				}
				if !w.counted("x") || w.sum() != before+110 {
					t.Fatalf("the certain request was added %d times\n%s", (w.sum()-before)/110, w.dump())
				}
			})
		}
	})
	t.Run("source identity", func(t *testing.T) {
		for _, more := range []bool{false, true} {
			t.Run(fmt.Sprintf("more=%t", more), func(t *testing.T) {
				w := newRecountStore(t)
				other := recountThreadID(2)
				for _, id := range []string{thread, other} {
					w.publish(id, recountResponse{name: "other" + id, input: 50, output: 5, at: w.now.Add(-time.Hour)})
					w.observe(recountSeen{key: "o" + id, thread: id, input: 100, output: 10})
				}
				w.now = w.now.Add(recountSettleAfter + time.Second)
				w.inventory()
				if more {
					w.exec(`UPDATE codex_recount_threads SET more=1 WHERE thread=?`, thread)
				}
				w.exec(`INSERT INTO codex_recount_shortfalls VALUES(?,7,7,1)`, thread)
				w.exec(`UPDATE codex_recount_threads SET due_ms=? WHERE thread=?`, w.now.UnixMilli(), other)
				w.exec(`UPDATE codex_recount_threads SET due_ms=1 WHERE thread=?`, thread)
				// A transcript that was never assessed blocks every thread.
				w.exec(`INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,client,source_kind) VALUES('/fixture/unknown.jsonl','u',1,1,'','codex','transcript');
					INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset) VALUES('unknown','codex','u','u','2026-12-01T00:00:00Z','gpt-5',1,'/fixture/unknown.jsonl',0)`)
				for n, wait := range []time.Duration{time.Minute, time.Minute, 2 * time.Minute, 2 * time.Minute} {
					if _, err := w.db.SettleTelemetry(t.Context(), w.now, recountSettleAfter); !errors.Is(err, ErrTelemetrySourceIdentityPending) {
						t.Fatalf("settled without the identities: %v", err)
					}
					w.check()
					id := []string{thread, other}[n%2]
					w.want(`SELECT due_ms-? FROM codex_recount_threads WHERE thread=?`, int(wait/time.Millisecond), w.now.UnixMilli(), id)
					w.want(`SELECT count(*) FROM codex_recount_threads WHERE done=0 AND voted=0`, 2)
					w.want(`SELECT more FROM codex_recount_threads WHERE thread=?`, boolInt(more), thread)
					w.want(`SELECT count(*) FROM codex_recount_shortfalls`, 1)
					w.want(`SELECT count(*) FROM telemetry_observations WHERE state='otel_owned'`, 0)
					if n%2 == 1 {
						w.state("waiting")
						// A pass before the next review checks nothing.
						before := w.dump()
						if _, err := w.db.SettleTelemetry(t.Context(), w.now, recountSettleAfter); w.dump() != before {
							t.Fatalf("a blocked thread was tried again at once: %v", err)
						}
						w.now = w.now.Add(time.Minute)
					}
				}
				if _, err := w.db.SaveSourceThreadIdentities(t.Context(), []SourceThreadIdentity{{Path: "/fixture/unknown.jsonl", Identity: "u", ThreadID: recountThreadID(9)}}, w.now); err != nil {
					t.Fatal(err)
				}
				w.settle() // woken, without waiting for the next review
				w.want(`SELECT count(*) FROM telemetry_observations WHERE state='otel_owned'`, 2)
				w.state("complete")
			})
		}
	})
}
