package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/sourceid"
)

func TestCodexRecountBatchSelectsExactKeys(t *testing.T) {
	w := newRecountStore(t)
	thread := recountThreadID(201)
	receivedAt := w.now
	w.publish(thread, recountResponse{name: "unrelated-execution", input: 10, output: 1, at: receivedAt.Add(-time.Hour)})
	var seen []recountSeen
	for i := range 257 {
		seen = append(seen, recountSeen{key: fmt.Sprintf("selected-%03d", i), thread: thread,
			input: int64(1_000 + i), output: 2, cached: 3, unrecorded: i == 0})
	}
	w.observe(append(seen, recountSeen{key: "older-without-contribution", thread: thread, input: 31, output: 4})...)
	// A historical contribution repair is eligible by thread, but it is not
	// part of the new decisions. Older rows can also preserve upper-case IDs.
	w.exec(`UPDATE telemetry_observations SET state='otel_owned' WHERE observation_key='older-without-contribution'`)
	w.exec(`UPDATE telemetry_observations SET thread_id=? WHERE observation_key='selected-000'`, strings.ToUpper(thread))
	putCodexBatchTestEvidence(t, w, thread, "selected-000", "selected-256", "older-without-contribution")
	w.now = w.now.Add(recountSettleAfter + time.Second)
	w.inventory()
	w.exec(`UPDATE codex_recount_threads SET due_ms=0 WHERE thread=?`, thread)

	var result TelemetrySettleResult
	var view codexSourceView
	review := func() {
		t.Helper()
		if err := w.db.recountCodexThread(context.Background(), thread, w.now, recountSettleAfter, &view, &result); err != nil {
			t.Fatal(err)
		}
	}
	review()
	if result.Owned != 256 || !result.Changed {
		t.Fatalf("first batch = %+v", result)
	}
	w.want(`SELECT count(*) FROM telemetry_contributions WHERE observation_key GLOB 'selected-*' AND observation_key<>'selected-256'`, 256)
	w.want(`SELECT count(*) FROM usage_events WHERE event_key='otel:selected-000' AND session_id=? AND
	  event_at=? AND model='gpt-5' AND input_tokens=1000 AND cached_input_tokens=3 AND output_tokens=2`,
		1, thread, formatTelemetryTime(receivedAt))
	w.want(`SELECT count(*) FROM usage_events WHERE event_key IN ('otel:selected-256','otel:older-without-contribution')`, 0)
	w.want(`SELECT count(*) FROM usage_correction_evidence WHERE kind='pending' AND candidate_key='otel:selected-000'`, 0)
	w.want(`SELECT count(*) FROM usage_correction_evidence WHERE kind='pending' AND candidate_key IN
	  ('otel:selected-256','otel:older-without-contribution')`, 2)
	w.want(`SELECT count(*) FROM codex_recount_threads WHERE thread=? AND done<wanted AND more=1 AND tries=0 AND due_ms=?`,
		1, thread, w.now.UnixMilli())

	review()
	if result.Owned != 257 {
		t.Fatalf("total after continuation = %+v", result)
	}
	w.want(`SELECT count(*) FROM telemetry_contributions WHERE observation_key='selected-256'`, 1)
	w.want(`SELECT count(*) FROM usage_correction_evidence WHERE kind='pending' AND candidate_key='otel:selected-256'`, 0)
	w.want(`SELECT count(*) FROM usage_correction_evidence WHERE kind='pending' AND candidate_key='otel:older-without-contribution'`, 1)
	w.want(`SELECT count(*) FROM usage_events WHERE event_key='otel:older-without-contribution'`, 0)
	w.want(`SELECT count(*) FROM codex_recount_threads WHERE thread=? AND done=wanted AND more=0`, 1, thread)
}

func TestCodexRecountBatchRollsBackReleaseAndCount(t *testing.T) {
	w, thread, other := newCodexBatchReleaseFixture(t, 1)
	w.observe(recountSeen{key: "batch-extra", thread: thread, input: 888, output: 2, at: w.now.Add(-recountSettleAfter - time.Second)})
	putCodexBatchTestEvidence(t, w, thread, "batch-extra")
	w.inventory()
	w.exec(`UPDATE codex_recount_threads SET due_ms=0 WHERE thread=?`, thread)
	digest := telemetryResponseDigest("batch-held-000")
	key := codexResponseKeyPrefix + digest + ":execution:" + other
	copyKey := key + ":copy"
	original := recountSourcePath(other)
	detached := sourceid.Detached(sourceid.Key{Client: sourceid.Codex, Stored: original}).Stored
	w.exec(`UPDATE usage_events SET source_path=? WHERE event_key=?`, detached, key)
	w.exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,source_path,source_offset)
	  SELECT ?,client,session_id,event_id,event_at,model,source_path,source_offset FROM usage_events WHERE event_key=?`, copyKey, key)
	w.exec(`UPDATE usage_request_facts SET facts_json=json_set(facts_json,'$.codex_rollout.representations[0].Pair','compaction_partial',
	  '$.codex_rollout.representations[0].Usage.CacheWrite',4) WHERE event_key=?`, key)
	w.exec(`INSERT INTO usage_request_facts(event_key,facts_json) SELECT ?,facts_json FROM usage_request_facts WHERE event_key=?`, copyKey, key)
	for id := 1; id <= 5; id++ {
		client := "codex"
		if id == 1 {
			client = "opencode"
		}
		at := formatTelemetryTime(w.now)
		if id == 5 {
			at = formatTelemetryTime(w.now.Add(-24 * time.Hour))
		}
		w.exec(`INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at) VALUES(?,?,'fixture','1',?,?)`,
			id, client, at, formatTelemetryTime(w.now.Add(time.Hour)))
		w.exec(`INSERT INTO usage_run_sources(run_id,path,start_offset,end_offset,start_hash)
		  SELECT ?1,?2,source_offset,source_offset+(?1<>2),CASE WHEN ?1=3 THEN '' ELSE 'hash' END
		  FROM usage_events WHERE event_key=?3`, id, original, key)
	}
	w.exec(`INSERT INTO usage_run_bindings(event_key,run_id) VALUES(?,5)`, copyKey)

	// Force the final Covered update to affect zero rows. The trigger also
	// checks that the release and the supplement are already visible to it.
	w.exec(`CREATE TRIGGER reject_codex_batch_covered BEFORE UPDATE OF state ON telemetry_observations
	  WHEN NEW.observation_key='batch-cover-000' AND NEW.reason='jsonl_count_matched'
	  BEGIN
	    SELECT CASE WHEN (SELECT count(*) FROM usage_events WHERE cached_input_tokens=7 AND cache_write_tokens=4)<>2
	      OR NOT EXISTS(SELECT 1 FROM telemetry_contributions WHERE observation_key='batch-extra')
	      THEN RAISE(ABORT,'recount stages are out of order') END;
	    SELECT RAISE(IGNORE);
	  END`)
	var result TelemetrySettleResult
	var view codexSourceView
	ctx := context.Background()
	if err := w.db.recountCodexThread(ctx, thread, w.now, recountSettleAfter, &view, &result); !errors.Is(err, ErrUsageEvidenceChanged) {
		t.Fatalf("guard error = %v", err)
	}
	if result.Owned != 0 || result.Changed {
		t.Fatalf("rolled-back result = %+v", result)
	}
	w.want(`SELECT count(*) FROM usage_events WHERE event_key IN (?,?) AND input_tokens=0`, 2, key, copyKey)
	w.want(`SELECT count(*) FROM usage_run_bindings WHERE event_key IN (?,?) AND run_id=5`, 1, key, copyKey)
	w.want(`SELECT count(*) FROM usage_events WHERE event_key='otel:batch-extra'`, 0)
	w.want(`SELECT count(*) FROM telemetry_observations WHERE observation_key IN ('batch-cover-000','batch-extra') AND state='pending'`, 2)
	w.want(`SELECT count(*) FROM usage_correction_evidence WHERE candidate_key='otel:batch-extra' AND kind='pending'`, 1)
	w.want(`SELECT count(*) FROM codex_recount_seats WHERE digest=? AND (held=1 OR counted_by<>'')`, 1, digest)

	w.exec(`DROP TRIGGER reject_codex_batch_covered`)
	if err := w.db.recountCodexThread(ctx, thread, w.now, recountSettleAfter, &view, &result); err != nil {
		t.Fatal(err)
	}
	if result.Owned != 1 || !result.Changed {
		t.Fatalf("committed result = %+v", result)
	}
	w.want(`SELECT count(*) FROM usage_events e JOIN usage_request_facts f USING(event_key)
	  WHERE e.event_key IN (?,?) AND e.source_path=? AND e.input_tokens=7000000 AND e.cached_input_tokens=7 AND e.output_tokens=10
	  AND e.cache_write_tokens=4 AND e.model='gpt-5' AND json_extract(f.facts_json,'$.codex_rollout.measured')=1
	  AND json_extract(f.facts_json,'$.codex_rollout.warning')=?`, 2, key, copyKey, detached, codexConflictWarning)
	w.want(`SELECT run_id FROM usage_run_bindings WHERE event_key=?`, 4, key)
	w.want(`SELECT run_id FROM usage_run_bindings WHERE event_key=?`, 5, copyKey)
	w.want(`SELECT count(*) FROM telemetry_observations WHERE observation_key='batch-cover-000' AND reason='jsonl_count_matched'`, 1)
	w.want(`SELECT count(*) FROM telemetry_contributions WHERE observation_key IN ('batch-original-000','batch-extra')`, 2)
	w.want(`SELECT count(*) FROM usage_correction_evidence WHERE candidate_key='otel:batch-extra' AND kind='pending'`, 0)
}

func TestCodexRecountBatchRereadsReleaseAfterCommit(t *testing.T) {
	w, thread, other := newCodexBatchReleaseFixture(t, 1)
	key := codexResponseKeyPrefix + telemetryResponseDigest("batch-held-000") + ":execution:" + other
	attempts := 0
	d := &interruptedDriver{before: func() {
		attempts++
		if attempts == 1 {
			w.exec(`UPDATE usage_request_facts SET facts_json=json_set(facts_json,'$.codex_rollout.representations[0].Usage.Cached',9)
			  WHERE event_key=?`, key)
		}
	}}
	name := fmt.Sprintf("batch-reread-%p", d)
	sql.Register(name, d)
	db, err := sql.Open(name, w.db.path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var result TelemetrySettleResult
	s := &Store{DB: db}
	if err := s.recountCodexThread(t.Context(), thread, w.now, recountSettleAfter, &codexSourceView{}, &result); err != nil {
		t.Fatal(err)
	}
	if attempts != 2 || !result.Changed || result.Owned != 0 {
		t.Fatalf("reservations=%d, result=%+v", attempts, result)
	}
	w.want(`SELECT count(*) FROM usage_events WHERE event_key=? AND input_tokens=7000000 AND cached_input_tokens=9`, 1, key)
}

func putCodexBatchTestEvidence(t *testing.T, w *recountStore, thread string, keys ...string) {
	t.Helper()
	ctx := context.Background()
	tx, err := w.db.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, key := range keys {
		path := TelemetrySourcePrefix + key
		if err := PutPendingUsageEvidence(ctx, tx, PendingUsageEvidence{
			UsageEvidenceScope: UsageEvidenceScope{Client: "codex", Thread: thread, RangeEnd: 1},
			SourcePath:         path, CandidateKey: path, RecordFamily: "codex_otel",
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func newCodexBatchReleaseFixture(t *testing.T, n int) (*recountStore, string, string) {
	t.Helper()
	w := newRecountStore(t)
	w.quiet = true
	thread, other := recountThreadID(202), recountThreadID(203)
	var first, next []recountSeen
	var paid, held []recountResponse
	for i := range n {
		input := int64(7_000_000 + i)
		first = append(first, recountSeen{key: fmt.Sprintf("batch-original-%03d", i), thread: thread, input: input, output: 10})
		next = append(next, recountSeen{key: fmt.Sprintf("batch-cover-%03d", i), thread: thread, input: input, output: 10})
		paid = append(paid, recountResponse{name: fmt.Sprintf("batch-paid-%03d", i), input: input, output: 10, counted: true})
		held = append(held, recountResponse{name: fmt.Sprintf("batch-held-%03d", i), input: input, output: 10, cached: 7})
	}
	w.observe(first...)
	w.ripen()
	w.publish(thread, paid...)
	for _, r := range paid {
		w.exec(`INSERT INTO codex_recount_seats(digest,thread,input_tokens,output_tokens,projected) VALUES(?,?,?,10,1)`,
			telemetryResponseDigest(r.name), thread, r.input)
	}
	w.publish(other, held...)
	w.settle()
	w.want(`SELECT count(*) FROM codex_recount_seats WHERE thread=? AND (held=1 OR counted_by<>'')`, n, other)
	w.observe(next...)
	w.now = w.now.Add(recountSettleAfter + time.Second)
	w.inventory()
	w.exec(`UPDATE codex_recount_threads SET due_ms=0 WHERE thread IN (?,?)`, thread, other)
	return w, thread, other
}
