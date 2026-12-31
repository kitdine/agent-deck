package telemetry

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"modernc.org/sqlite"
)

var receivedAt = time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)

func importRecords(t *testing.T, database *store.Store, body string) {
	t.Helper()
	records, err := Decode([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Import(context.Background(), database, records, receivedAt); err != nil {
		t.Fatal(err)
	}
}

func recordInventory(t *testing.T, database *store.Store, id string, captured time.Time) {
	t.Helper()
	if _, err := database.DB.Exec(`INSERT INTO inventory_runs(inventory_id, epoch, captured_at, source_count, state) VALUES(?, 1, ?, 0, 'complete')`, id, captured.UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
}

func settle(t *testing.T, database *store.Store, now time.Time) store.TelemetrySettleResult {
	t.Helper()
	result, err := database.SettleTelemetry(context.Background(), now, SettleAfter)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

type ownership struct {
	otelEvents, otelTokens, jsonlEvents, usageSessions, markers int
	states                                                      map[string]int
}

func ownershipOf(t *testing.T, database *store.Store, thread string) ownership {
	t.Helper()
	var o ownership
	db := database.DB
	_ = db.QueryRow(`SELECT count(*), coalesce(sum(input_tokens+output_tokens),0) FROM usage_events WHERE session_id=? AND source_path LIKE 'otel:%'`, thread).Scan(&o.otelEvents, &o.otelTokens)
	_ = db.QueryRow(`SELECT count(*) FROM usage_events WHERE session_id=? AND source_path NOT LIKE 'otel:%'`, thread).Scan(&o.jsonlEvents)
	_ = db.QueryRow(`SELECT count(*) FROM usage_sessions WHERE client='codex' AND session_id=?`, thread).Scan(&o.usageSessions)
	_ = db.QueryRow(`SELECT count(*) FROM telemetry_sessions WHERE client='codex' AND session_id=? AND source_kind='codex-otel-background'`, thread).Scan(&o.markers)
	o.states = map[string]int{}
	rows, err := db.Query(`SELECT state, count(*) FROM telemetry_observations WHERE thread_id=? GROUP BY state`, thread)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var state string
		var n int
		_ = rows.Scan(&state, &n)
		o.states[state] = n
	}
	return o
}

func insertJSONLEvent(t *testing.T, database *store.Store, thread, key string) {
	t.Helper()
	path := "/fixture/sessions/" + thread + ".jsonl"
	if _, err := database.DB.Exec(`INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,thread_id,client,source_kind)
	  VALUES(?,'i',1,1,'',?,'codex','transcript')`, path, thread); err != nil {
		t.Fatal(err)
	}
	if _, err := database.DB.Exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset)
	  VALUES(?,'codex',?,?,'2026-10-29T12:30:00Z','gpt-6-astra',100,5,?,0)`, key, thread, key, path); err != nil {
		t.Fatal(err)
	}
}

// replaceOwnedFixture publishes a proven equivalent raw response in a
// test transaction, so projection tests can check the same commit boundary.
func replaceOwnedFixture(ctx context.Context, tx *sql.Tx, thread string, now time.Time) (int, error) {
	const response = "resp-fixture-execution"
	if _, err := tx.ExecContext(ctx, `UPDATE telemetry_observations SET response_id=? WHERE thread_id=?`, response, thread); err != nil {
		return 0, err
	}
	var v store.UsageEvidenceVector
	if err := tx.QueryRowContext(ctx, `SELECT session_id,event_at,model,input_tokens,output_tokens,cached_input_tokens,cache_write_tokens
	  FROM usage_events WHERE session_id=? AND source_path GLOB 'otel:*'`, thread).
		Scan(&v.Session, &v.EventAt, &v.Model, &v.Input, &v.Output, &v.CachedInput, &v.Write); err != nil {
		return 0, err
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(response)))
	path, key := "/fixture/sessions/"+thread+".jsonl", "codex:response:"+digest+":execution:"+thread
	batch, err := store.BeginRolloutSettlement(ctx, tx, thread)
	if err != nil {
		return 0, err
	}
	admit, previous, err := batch.Admit(ctx, tx, store.RolloutExecution{
		Thread: thread, ResponseDigest: digest,
		Source: path, EventKey: key, Family: "codex_response", UsageEvidenceVector: v,
	})
	if err != nil || !admit || previous != thread {
		return 0, fmt.Errorf("equivalent response: admitted=%t previous=%q: %v", admit, previous, err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,thread_id,session_id,client,source_kind)
	  VALUES(?,'i',1,1,'',?,?,'codex','transcript')`, path, thread, thread); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,cache_write_tokens,source_path,source_offset)
	  VALUES(?,'codex',?,?,?,?,?,?,?,?,?,0)`, key, thread, key, v.EventAt, v.Model, v.Input, v.CachedInput, v.Output, v.Write, path); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO usage_request_facts(event_key,facts_json)
	  VALUES(?,'{"source":"codex_jsonl","association":"rollout_response","codex_rollout":{"scope":"execution","measured":true}}')`, key); err != nil {
		return 0, err
	}
	err = batch.Finalize(ctx, tx, now)
	return 1, err
}

func TestBackgroundConversationSettlesOnceAndSurvivesRepeatedPasses(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	database, _ := openStore(t)
	importRecords(t, database, exportBody(codexResource, completed("bg-1", "1000", "10"), completed("bg-1", "2000", "20")))
	if o := ownershipOf(t, database, "bg-1"); o.states["pending"] != 2 || o.otelEvents != 0 {
		t.Fatalf("supported observations not pending: %+v", o)
	}
	checkPending := func(now time.Time) {
		t.Helper()
		if got := settle(t, database, now); got != (store.TelemetrySettleResult{}) {
			t.Fatalf("premature settlement: %+v", got)
		}
		assertOwnership(t, database, "bg-1", ownership{states: map[string]int{"pending": 2}})
	}
	eligible := receivedAt.Add(SettleAfter)
	checkPending(eligible)
	recordInventory(t, database, "before", receivedAt.Add(-time.Second))
	checkPending(eligible)
	recordInventory(t, database, "same", receivedAt)
	checkPending(eligible)
	recordInventory(t, database, "after", receivedAt.Add(time.Second))
	checkPending(eligible.Add(-time.Second))
	if result := settle(t, database, eligible); result != (store.TelemetrySettleResult{Changed: true, Owned: 2, Restored: 2}) {
		t.Fatalf("settle result %+v", result)
	}
	want := ownership{otelEvents: 2, otelTokens: 3030, usageSessions: 1, markers: 1, states: map[string]int{"otel_owned": 2}}
	assertOwnership(t, database, "bg-1", want)
	// Its own usage_sessions, marker and otel: events are not JSONL evidence:
	// any number of further passes leaves exactly one contribution each.
	for pass := 0; pass < 3; pass++ {
		if result := settle(t, database, receivedAt.Add(time.Duration(pass+2)*time.Hour)); result.Changed {
			t.Fatalf("pass %d changed an owned conversation: %+v", pass, result)
		}
	}
	assertOwnership(t, database, "bg-1", want)
	// Replay and re-import are no-ops.
	importRecords(t, database, exportBody(codexResource, completed("bg-1", "1000", "10"), completed("bg-1", "2000", "20")))
	settle(t, database, receivedAt.Add(5*time.Hour))
	assertOwnership(t, database, "bg-1", want)
}

func assertOwnership(t *testing.T, database *store.Store, thread string, want ownership) {
	t.Helper()
	got := ownershipOf(t, database, thread)
	if got.otelEvents != want.otelEvents || got.otelTokens != want.otelTokens || got.jsonlEvents != want.jsonlEvents ||
		got.usageSessions != want.usageSessions || got.markers != want.markers || len(got.states) != len(want.states) {
		t.Fatalf("ownership = %+v, want %+v", got, want)
	}
	for state, n := range want.states {
		if got.states[state] != n {
			t.Fatalf("ownership = %+v, want %+v", got, want)
		}
	}
}

func ownedConversation(t *testing.T, database *store.Store, thread string) {
	t.Helper()
	importRecords(t, database, exportBody(codexResource, completed(thread, "1000", "10")))
	recordInventory(t, database, "inv-"+thread, receivedAt.Add(time.Minute))
	settle(t, database, receivedAt.Add(SettleAfter))
	if o := ownershipOf(t, database, thread); o.otelEvents != 1 || o.markers != 1 {
		t.Fatalf("conversation not owned: %+v", o)
	}
}

func TestJSONLExecutionSuppressesUncountedOTel(t *testing.T) {
	database, _ := openStore(t)
	thread := "019a1234-abcd-7000-8000-000000000011"
	insertJSONLEvent(t, database, thread, "jsonl-1")
	importRecords(t, database, exportBody(codexResource, completed(thread, "100", "5")))
	recordInventory(t, database, "inv", receivedAt.Add(time.Minute))
	settle(t, database, receivedAt.Add(SettleAfter))
	assertOwnership(t, database, thread, ownership{jsonlEvents: 1, states: map[string]int{"jsonl_owned": 1}})
	var reason string
	if err := database.DB.QueryRow(`SELECT reason FROM telemetry_observations WHERE thread_id=?`, thread).Scan(&reason); err != nil || reason != "jsonl_overlap_suppressed" {
		t.Fatalf("no-ID suppression = %q: %v", reason, err)
	}
}

func TestLateEquivalentJSONLTakesOverInTheSameTransaction(t *testing.T) {
	database, _ := openStore(t)
	thread := "019a1234-abcd-7000-8000-000000000012"
	ownedConversation(t, database, thread)
	tx, err := database.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := replaceOwnedFixture(t.Context(), tx, thread, receivedAt.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var otel, markers, amount int
	_ = tx.QueryRow(`SELECT count(*) FROM usage_events WHERE session_id=? AND source_path LIKE 'otel:%'`, thread).Scan(&otel)
	_ = tx.QueryRow(`SELECT count(*) FROM telemetry_sessions WHERE session_id=?`, thread).Scan(&markers)
	_ = tx.QueryRow(`SELECT sum(input_tokens+output_tokens) FROM usage_events WHERE session_id=?`, thread).Scan(&amount)
	if otel != 0 || markers != 0 || amount != 1010 {
		t.Fatalf("takeover events=%d markers=%d total=%d", otel, markers, amount)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	settle(t, database, receivedAt.Add(2*time.Hour))
	assertOwnership(t, database, thread, ownership{jsonlEvents: 1, usageSessions: 1, states: map[string]int{"jsonl_owned": 1}})
	var first, last string
	_ = database.DB.QueryRow(`SELECT first_at, last_at FROM usage_sessions WHERE session_id=?`, thread).Scan(&first, &last)
	if first == "" || last != first {
		t.Fatalf("invalid session span after takeover: %s..%s", first, last)
	}
}

func TestLateRolloutMetadataKeepsOTelContribution(t *testing.T) {
	database, _ := openStore(t)
	thread := "019a1234-abcd-7000-8000-000000000013"
	ownedConversation(t, database, thread)
	if _, err := database.DB.Exec(`INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,thread_id,client,source_kind)
	  VALUES('/fixture/sessions/metadata.jsonl','i',0,0,'',?,?,'codex','transcript')`, thread, thread); err != nil {
		t.Fatal(err)
	}
	if result := settle(t, database, receivedAt.Add(2*time.Hour)); result.Retracted != 0 {
		t.Fatalf("settle result %+v", result)
	}
	assertOwnership(t, database, thread, ownership{otelEvents: 1, otelTokens: 1010, usageSessions: 1, markers: 1, states: map[string]int{"otel_owned": 1}})
}

func TestRebuildLossIsRestoredExactlyOnce(t *testing.T) {
	database, _ := openStore(t)
	ownedConversation(t, database, "rb-1")
	// A full rebuild or lost facts: the otel: rows and sessions are gone.
	if _, err := database.DB.Exec(`DELETE FROM usage_events WHERE source_path LIKE 'otel:%'; DELETE FROM usage_sessions`); err != nil {
		t.Fatal(err)
	}
	if result := settle(t, database, receivedAt.Add(time.Hour)); result.Restored != 1 {
		t.Fatalf("settle result %+v", result)
	}
	settle(t, database, receivedAt.Add(2*time.Hour))
	assertOwnership(t, database, "rb-1", ownership{otelEvents: 1, otelTokens: 1010, usageSessions: 1, markers: 1, states: map[string]int{"otel_owned": 1}})
}

func TestConflictingDeliveryKeepsAlreadyCountedObservation(t *testing.T) {
	database, _ := openStore(t)
	ownedConversation(t, database, "cf-1")
	// The same conversation and record time with different counts.
	importRecords(t, database, exportBody(codexResource, completed("cf-1", "1000", "11")))
	settle(t, database, receivedAt.Add(time.Hour))
	assertOwnership(t, database, "cf-1", ownership{otelEvents: 1, otelTokens: 1010, usageSessions: 1, markers: 1, states: map[string]int{"conflict": 1, "otel_owned": 1}})
}

func TestUnsupportedProducerStaysCaptureOnly(t *testing.T) {
	database, _ := openStore(t)
	importRecords(t, database, exportBody([]attr{s("service.name", "codex-desktop"), s("service.version", "0.165.0")}, completed("u-1", "1000", "10")))
	importRecords(t, database, exportBody(codexResource, append(completed("u-2", "1000", "10")[:0], s("event.name", "codex.websocket_event"), s("event.kind", "response.completed"), s("conversation.id", "u-2"), i("input_token_count", "5"))))
	recordInventory(t, database, "inv", receivedAt.Add(time.Minute))
	settle(t, database, receivedAt.Add(time.Hour))
	assertOwnership(t, database, "u-1", ownership{states: map[string]int{"capture_only": 1}})
	assertOwnership(t, database, "u-2", ownership{states: map[string]int{"capture_only": 1}})
	if capability, reason := MeteringCapability(true, "", true); capability != CapabilityCaptureOnly || reason != ReasonProducerUnsupported {
		t.Fatalf("capability %s %s", capability, reason)
	}
	if capability, _ := MeteringCapability(true, "codex_exec/0.165.0/codex_exec/sse", true); capability != CapabilityReconciled {
		t.Fatalf("supported producer capability %s", capability)
	}
}

func TestSourceMarkerQueryIsTheClassificationInterface(t *testing.T) {
	database, _ := openStore(t)
	ownedConversation(t, database, "mk-1")
	insertJSONLEvent(t, database, "main-9", "jsonl-9")
	kinds, err := database.TelemetrySessionSourceKinds(context.Background(), "codex", []string{"mk-1", "main-9", "absent"})
	if err != nil {
		t.Fatal(err)
	}
	if len(kinds) != 1 || kinds["mk-1"] != store.TelemetrySessionSourceKind {
		t.Fatalf("markers = %v", kinds)
	}
}

// Settlement reads threads by one spelling. An ID of another shape has none.
func TestObservationNormalizesTheThread(t *testing.T) {
	const thread = "01A2B3C4-0000-7000-8000-00000000ABCD"
	for given, want := range map[string]string{thread: strings.ToLower(thread), "Conversation-A": "Conversation-A", "": ""} {
		if got := Observation(Record{ThreadID: given}, "receiver", time.Now()).ThreadID; got != want {
			t.Errorf("%q is kept as %q, want %q", given, got, want)
		}
	}
}

func TestAdmissionRequiresTheVerifiedOriginator(t *testing.T) {
	database, _ := openStore(t)
	tui := []attr{s("service.name", "codex-app-server"), s("service.version", "0.165.0")}
	withOriginator := func(conversation, originator string) []attr {
		fields := completed(conversation, "1000", "10")
		for i := range fields {
			if fields[i].key == "originator" {
				fields[i] = s("originator", originator)
			}
		}
		return fields
	}
	importRecords(t, database, exportBody(tui, withOriginator("tui-1", "codex-tui")))
	importRecords(t, database, exportBody(tui, withOriginator("desk-1", "Codex Desktop")))
	assertOwnership(t, database, "tui-1", ownership{states: map[string]int{"pending": 1}})
	assertOwnership(t, database, "desk-1", ownership{states: map[string]int{"capture_only": 1}})
}

func TestMeteringFollowsTheLastMeteredEventNotStreamEvents(t *testing.T) {
	database, _ := openStore(t)
	records, err := Decode([]byte(exportBody(codexResource, completed("m-1", "1000", "10"))))
	if err != nil {
		t.Fatal(err)
	}
	startup, _ := Decode([]byte(exportBody(codexResource, []attr{s("event.name", "codex.conversation_starts"), s("conversation.id", "m-1")})))
	for k, batch := range [][]Record{records, startup} {
		observations := []store.TelemetryObservation{Observation(batch[0], "receiver", receivedAt.Add(time.Duration(k)*time.Second))}
		if _, err := database.ApplyTelemetryObservations(context.Background(), observations, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	summary, _ := database.TelemetrySummary(context.Background())
	if capability, _ := MeteringCapability(true, summary.LastSupportEntry, summary.LastReceivedAt != ""); capability != CapabilityReconciled {
		t.Fatalf("a later unmetered startup event hid a supported producer: %s (%+v)", capability, summary)
	}
}

const i3Conversation = "019a1234-abcd-7000-8000-000000000001"

type i3Tokens struct {
	input, cached, output, read, creation, write, write5m, write1h int
}

var i3Meter = i3Tokens{input: 13, cached: 3, output: 7, write: 2}

type i3LedgerReader interface {
	QueryRow(string, ...any) *sql.Row
}

func checkI3Ledger(t *testing.T, db i3LedgerReader, key, state, reason, event string, want i3Tokens) {
	t.Helper()
	var observations, events, links, markers int
	if err := db.QueryRow(`SELECT
 (SELECT count(*) FROM telemetry_observations WHERE observation_key=? AND thread_id=? AND state=? AND reason=?),
 (SELECT count(*) FROM usage_events),(SELECT count(*) FROM telemetry_contributions),(SELECT count(*) FROM telemetry_sessions)`, key, i3Conversation, state, reason).Scan(&observations, &events, &links, &markers); err != nil {
		t.Fatal(err)
	}
	var got i3Tokens
	wantEvents, wantLinks := 0, 0
	if event != "" {
		wantEvents = 1
		if err := db.QueryRow(`SELECT input_tokens,cached_input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,cache_write_tokens,cache_write_5m_tokens,cache_write_1h_tokens
 FROM usage_events WHERE event_key=? AND client='codex' AND session_id=? AND model='gpt-5.6-terra' AND substr(event_at,1,10)='2026-10-29'`, event, i3Conversation).Scan(&got.input, &got.cached, &got.output, &got.read, &got.creation, &got.write, &got.write5m, &got.write1h); err != nil {
			t.Fatalf("event %q: %v", event, err)
		}
	}
	if state == "otel_owned" {
		wantLinks = 1
		var matched int
		if err := db.QueryRow(`SELECT count(*) FROM telemetry_contributions WHERE observation_key=? AND event_key=? AND EXISTS (SELECT 1 FROM telemetry_sessions WHERE client='codex' AND session_id=? AND source_kind='codex-otel-background')`, key, event, i3Conversation).Scan(&matched); err != nil || matched != 1 {
			t.Fatalf("link/marker match=%d err=%v", matched, err)
		}
	}
	if observations != 1 || events != wantEvents || links != wantLinks || markers != wantLinks || got != want {
		t.Fatalf("want %s/%s event=%q tokens=%+v; observations=%d events=%d links=%d markers=%d tokens=%+v", state, reason, event, want, observations, events, links, markers, got)
	}
	t.Logf("ledger: observation=%s %s/%s links=%d event=%q rows=%d net=%+v", key, state, reason, links, event, events, got)
}

func i3Counted(t *testing.T) (*store.Store, string, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	db, root := openStore(t)
	attrs := completed(i3Conversation, "13", "7")
	for j, a := range attrs {
		if a.key == "cached_token_count" {
			attrs[j] = i("cached_token_count", "3")
		}
	}
	attrs = append(attrs, s("response.id", "resp-i3"), i("cache_write_token_count", "2"))
	records, err := Decode([]byte(exportBody(codexResource, attrs)))
	if err != nil || len(records) != 1 {
		t.Fatalf("records=%d err=%v", len(records), err)
	}
	key := records[0].Key()
	if _, err := Import(context.Background(), db, records, receivedAt); err != nil {
		t.Fatal(err)
	}
	// Equality does not establish a post-reception inventory. Keep the
	// observation unlinked until the next completed inventory.
	recordInventory(t, db, "same", receivedAt)
	if got := settle(t, db, receivedAt.Add(SettleAfter)); got != (store.TelemetrySettleResult{}) {
		t.Fatalf("same instant: %+v", got)
	}
	checkI3Ledger(t, db.DB, key, "pending", "ownership_not_settled", "", i3Tokens{})
	recordInventory(t, db, "inv", receivedAt.Add(time.Minute))
	for _, want := range []store.TelemetrySettleResult{{Owned: 1, Restored: 1, Changed: true}, {}} {
		if got := settle(t, db, receivedAt.Add(SettleAfter)); got != want {
			t.Fatalf("settle=%+v want %+v", got, want)
		}
		checkI3Ledger(t, db.DB, key, "otel_owned", "no_jsonl_evidence", "otel:"+key, i3Meter)
	}
	return db, key, filepath.Join(root, "rollout-2026-10-29T11-23-10-"+i3Conversation+".jsonl")
}

func TestI3OwnershipCheckpointOnly(t *testing.T) {
	db, key, _ := i3Counted(t)
	// Counterexample of earlier versions: a client-blind session_id match let
	// this Claude checkpoint remove the usage without any replacement. No
	// checkpoint proves a counted execution (replacement rule 1).
	if _, err := db.DB.Exec(`INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,thread_id) VALUES('claude.jsonl','i',0,0,'',?,'')`, i3Conversation); err != nil {
		t.Fatal(err)
	}
	if got := settle(t, db, receivedAt.Add(2*time.Hour)); got != (store.TelemetrySettleResult{}) {
		t.Fatalf("unexpected checkpoint result %+v", got)
	}
	checkI3Ledger(t, db.DB, key, "otel_owned", "no_jsonl_evidence", "otel:"+key, i3Meter)
}

// i3TakeoverEvent is the rollout execution with the response the observation
// names, published the way a source scan publishes it.
var i3TakeoverEvent = fmt.Sprintf("codex:response:%x:execution:%s", sha256.Sum256([]byte("resp-i3")), i3Conversation)

func i3Takeover(t *testing.T) (*store.Store, string, string) {
	t.Helper()
	db, key, path := i3Counted(t)
	if err := os.WriteFile(path, []byte(`{"response_id":"resp-i3"}`), 0600); err != nil {
		t.Fatal(err)
	}
	tx, err := db.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	ctx := context.Background()
	batch, err := store.BeginRolloutSettlement(ctx, tx, i3Conversation)
	if err != nil {
		t.Fatal(err)
	}
	// Same response, execution, model, timestamp and all eight token columns.
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("resp-i3")))
	admit, previous, err := batch.Admit(ctx, tx, store.RolloutExecution{Thread: i3Conversation, ResponseDigest: digest, Source: path, EventKey: i3TakeoverEvent, Family: "codex_response",
		UsageEvidenceVector: store.UsageEvidenceVector{Session: i3Conversation, Model: "gpt-5.6-terra", EventAt: "2026-10-29T11:23:10Z", Input: 13, CachedInput: 3, Output: 7, Write: 2}})
	if err != nil || !admit || previous != i3Conversation {
		t.Fatalf("equal execution: admitted=%t previous=%q err=%v", admit, previous, err)
	}
	if _, err = tx.Exec(`INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,thread_id,client,source_kind) VALUES(?,'i',0,0,'',?,'codex','transcript')`, path, i3Conversation); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,cache_write_tokens,source_path,source_offset)
 VALUES(?,'codex',?,'resp-i3','2026-10-29T11:23:10Z','gpt-5.6-terra',13,3,7,2,?,0)`, i3TakeoverEvent, i3Conversation, path); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`INSERT INTO usage_request_facts(event_key,facts_json) VALUES(?,'{"codex_rollout":{"scope":"execution","measured":true}}')`, i3TakeoverEvent); err != nil {
		t.Fatal(err)
	}
	if err = batch.Finalize(ctx, tx, receivedAt); err != nil {
		t.Fatal(err)
	}
	checkI3Ledger(t, tx, key, "jsonl_owned", "jsonl_equivalent_execution", i3TakeoverEvent, i3Meter)
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return db, key, path
}
func TestI3OwnershipEqualTakeover(t *testing.T) {
	db, key, _ := i3Takeover(t)
	checkI3Ledger(t, db.DB, key, "jsonl_owned", "jsonl_equivalent_execution", i3TakeoverEvent, i3Meter)
	if got := settle(t, db, receivedAt.Add(2*time.Hour)); got != (store.TelemetrySettleResult{}) {
		t.Fatal(got)
	}
	checkI3Ledger(t, db.DB, key, "jsonl_owned", "jsonl_equivalent_execution", i3TakeoverEvent, i3Meter)
}

func TestI3OwnershipIncompleteCountsCorrection(t *testing.T) {
	db, key, _ := i3Counted(t)
	// Simulate a legacy contribution whose underlying observation lacks output.
	if _, err := db.DB.Exec("UPDATE telemetry_observations SET output_tokens=NULL WHERE observation_key=?", key); err != nil {
		t.Fatal(err)
	}
	// Counted usage stays without evidence that corrects it (replacement rule
	// 4). Earlier versions removed it here.
	for range 2 {
		if got := settle(t, db, receivedAt.Add(2*time.Hour)); got != (store.TelemetrySettleResult{}) {
			t.Fatalf("incomplete counted observation: %+v", got)
		}
		checkI3Ledger(t, db.DB, key, "otel_owned", "no_jsonl_evidence", "otel:"+key, i3Meter)
	}
}

func TestI3OwnershipMissingSourceRetainsUsage(t *testing.T) {
	db, key, path := i3Takeover(t)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	// Settlement sees the retained fact after the file disappears. The scan
	// that discovers missing sources is covered separately in internal/usage.
	for range 2 {
		if got := settle(t, db, receivedAt.Add(2*time.Hour)); got != (store.TelemetrySettleResult{}) {
			t.Fatal(got)
		}
		checkI3Ledger(t, db.DB, key, "jsonl_owned", "jsonl_equivalent_execution", i3TakeoverEvent, i3Meter)
	}
}

// TestI3AssemblyLedger fixtures. The writer below follows the T2 source
// publication order inside one transaction: begin the thread's settlement,
// admit each reduced execution, write only admitted facts with their source
// row and request facts, finalize, then commit. Every expected ledger is
// written from the inputs, not read through a production projection.
const i3aThread = "019a1234-abcd-7000-8000-0000000000a6"

const (
	i3aRecordAt = "2026-10-29T11:00:00Z"
	i3aModel    = "gpt-5.6-terra"
	i3aDay      = "2026-10-29"
)

type i3aExec struct {
	name, response string
	// input, cached_input, output, cache_read, cache_creation, cache_write,
	// cache_write_5m, cache_write_1h. OTel carries input, cached, output and
	// cache_write only.
	tokens [8]int
	// model and at override the rollout fact only; empty keeps the OTel values.
	model, at string
}

func (e i3aExec) nativeKey() string {
	return fmt.Sprintf("codex:response:%s:execution:%s", i3aDigest(e.response), i3aThread)
}

func i3aDigest(response string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(response))) }

func (e i3aExec) factModel() string {
	if e.model != "" {
		return e.model
	}
	return i3aModel
}

func (e i3aExec) factAt() string {
	if e.at != "" {
		return e.at
	}
	return i3aRecordAt
}

func i3aObserve(t *testing.T, db *store.Store, execs ...i3aExec) {
	t.Helper()
	batch := make([]store.TelemetryObservation, 0, len(execs))
	for _, e := range execs {
		v := e.tokens
		in, cached, out, write := int64(v[0]), int64(v[1]), int64(v[2]), int64(v[5])
		batch = append(batch, store.TelemetryObservation{Key: "obs-" + e.name, Source: "import", Producer: "codex_exec", ProducerVersion: "0.169.0",
			Originator: "codex_exec", EventName: "codex.sse_event", EventKind: "response.completed", Transport: "sse",
			RecordAt: i3aRecordAt, ReceivedAt: receivedAt.Format(time.RFC3339Nano), Model: i3aModel, ResponseID: e.response,
			ThreadID: i3aThread, InputTokens: &in, CachedTokens: &cached, OutputTokens: &out, CacheWriteTokens: &write,
			Metered: true, SupportEntry: "codex_exec/0.169.0/codex_exec/sse", State: "pending", Reason: "ownership_not_settled"})
	}
	if _, err := db.ApplyTelemetryObservations(context.Background(), batch, nil, nil); err != nil {
		t.Fatal(err)
	}
}

const i3aSource = "/fixture/sessions/rollout-2026-10-29T11-00-00-" + i3aThread + ".jsonl"

// i3aPublish publishes the executions of one rollout file. stop names an
// interruption after Finalize: "rollback" ends the transaction uncommitted.
// A non-empty inventory receives the source's coverage in the same
// transaction, as a source publication commits it.
func i3aPublish(t *testing.T, db *store.Store, stop, inventory string, execs ...i3aExec) []string {
	t.Helper()
	ctx := context.Background()
	tx, err := db.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	batch, err := store.BeginRolloutSettlement(ctx, tx, i3aThread)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,thread_id,session_id,client,source_kind)
	  VALUES(?,'i',1,1,'',?,?,'codex','transcript') ON CONFLICT(path) DO NOTHING`, i3aSource, i3aThread, i3aThread); err != nil {
		t.Fatal(err)
	}
	var admitted []string
	for offset, e := range execs {
		v := e.tokens
		fact := store.RolloutExecution{Thread: i3aThread, ResponseDigest: i3aDigest(e.response),
			Source: i3aSource, EventKey: e.nativeKey(), Family: "codex_response", Offset: int64(offset),
			UsageEvidenceVector: store.UsageEvidenceVector{Session: i3aThread, Model: e.factModel(), EventAt: e.factAt(),
				Input: int64(v[0]), CachedInput: int64(v[1]), Output: int64(v[2]), Read: int64(v[3]), Creation: int64(v[4]),
				Write: int64(v[5]), Write5m: int64(v[6]), Write1h: int64(v[7])}}
		admit, _, err := batch.Admit(ctx, tx, fact)
		if err != nil {
			t.Fatal(err)
		}
		if !admit {
			continue
		}
		admitted = append(admitted, e.name)
		if _, err := tx.Exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,
		  cache_read_tokens,cache_creation_tokens,cache_write_tokens,cache_write_5m_tokens,cache_write_1h_tokens,source_path,source_offset)
		  VALUES(?,'codex',?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(event_key) DO NOTHING`,
			fact.EventKey, i3aThread, e.response, e.factAt(), e.factModel(), v[0], v[1], v[2], v[3], v[4], v[5], v[6], v[7], i3aSource, offset); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO usage_request_facts(event_key,facts_json) VALUES(?,'{"codex_rollout":{"scope":"execution","measured":true}}')
		  ON CONFLICT(event_key) DO NOTHING`, fact.EventKey); err != nil {
			t.Fatal(err)
		}
	}
	if err := batch.Finalize(ctx, tx, receivedAt.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if inventory != "" {
		if err := store.CommitUsageSourceCoverage(ctx, tx, inventory, i3aSource, "i", "codex", 1, 1); err != nil {
			t.Fatal(err)
		}
	}
	if stop == "rollback" {
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		return admitted
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return admitted
}

type i3aLedgerWant struct {
	events  map[string][8]int // every usage event of the session
	meta    map[string]string // event -> "model UTC-day" when it is not the OTel default
	links   map[string]string // observation -> contribution event
	aliases map[string]string // removed contribution -> replacing execution, source and response digest
	states  map[string]string // observation -> state/reason
	pending map[string]string // pending candidate -> its full evidence payload
	total   [8]int            // the session's eight columns
}

// i3aPayload renders a pending candidate as the fixture writes it: old keys,
// source, family, response digest, model, UTC day and the eight columns.
func i3aPayload(old, source, family, response, model, day string, v [8]int) string {
	return fmt.Sprintf("%s|%s|%s|%s|%s|%s|%d,%d,%d,%d,%d,%d,%d,%d", old, source, family, i3aDigest(response), model, day, v[0], v[1], v[2], v[3], v[4], v[5], v[6], v[7])
}

func i3aCheckLedger(t *testing.T, db *store.Store, want i3aLedgerWant) {
	t.Helper()
	dump := func(query string, args ...any) map[string]string {
		t.Helper()
		rows, err := db.DB.Query(query, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]string{}
		for rows.Next() {
			var k, v string
			if err := rows.Scan(&k, &v); err != nil {
				t.Fatal(err)
			}
			out[k] = v
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	same := func(what string, got, want map[string]string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s = %v want %v", what, got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Fatalf("%s = %v want %v", what, got, want)
			}
		}
	}
	events := dump(`SELECT event_key, model||' '||substr(event_at,1,10)||' '||printf('%d,%d,%d,%d,%d,%d,%d,%d',input_tokens,cached_input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,cache_write_tokens,cache_write_5m_tokens,cache_write_1h_tokens)
	  FROM usage_events WHERE client='codex' AND session_id=?`, i3aThread)
	wantEvents := map[string]string{}
	for k, v := range want.events {
		meta := i3aModel + " " + i3aDay
		if m, ok := want.meta[k]; ok {
			meta = m
		}
		wantEvents[k] = fmt.Sprintf("%s %d,%d,%d,%d,%d,%d,%d,%d", meta, v[0], v[1], v[2], v[3], v[4], v[5], v[6], v[7])
	}
	same("events", events, wantEvents)
	if n := ownershipCount(t, db, `SELECT count(*) FROM usage_events`); n != len(want.events) {
		t.Fatalf("events outside the session: %d", n)
	}
	var total [8]int
	if err := db.DB.QueryRow(`SELECT COALESCE(sum(input_tokens),0),COALESCE(sum(cached_input_tokens),0),COALESCE(sum(output_tokens),0),COALESCE(sum(cache_read_tokens),0),
	  COALESCE(sum(cache_creation_tokens),0),COALESCE(sum(cache_write_tokens),0),COALESCE(sum(cache_write_5m_tokens),0),COALESCE(sum(cache_write_1h_tokens),0)
	  FROM usage_events WHERE client='codex' AND session_id=?`, i3aThread).Scan(&total[0], &total[1], &total[2], &total[3], &total[4], &total[5], &total[6], &total[7]); err != nil {
		t.Fatal(err)
	}
	if total != want.total {
		t.Fatalf("session columns %v want %v", total, want.total)
	}
	same("links", dump(`SELECT observation_key,event_key FROM telemetry_contributions`), want.links)
	same("aliases", dump(`SELECT evidence_key,canonical_key||'|'||source_path||'|'||source_evidence FROM usage_correction_evidence WHERE client='codex' AND kind='alias' AND thread_id=?`, i3aThread), want.aliases)
	same("states", dump(`SELECT observation_key,state||'/'||reason FROM telemetry_observations WHERE thread_id=?`, i3aThread), want.states)
	same("pending", dump(`SELECT candidate_key, old_keys||'|'||source_path||'|'||record_family||'|'||source_evidence||'|'||json_extract(candidate_json,'$.Model')||'|'||
	  substr(json_extract(candidate_json,'$.EventAt'),1,10)||'|'||printf('%d,%d,%d,%d,%d,%d,%d,%d',json_extract(candidate_json,'$.Input'),json_extract(candidate_json,'$.CachedInput'),
	  json_extract(candidate_json,'$.Output'),json_extract(candidate_json,'$.Read'),json_extract(candidate_json,'$.Creation'),json_extract(candidate_json,'$.Write'),
	  json_extract(candidate_json,'$.Write5m'),json_extract(candidate_json,'$.Write1h'))
	  FROM usage_correction_evidence WHERE client='codex' AND kind='pending' AND thread_id=?`, i3aThread), want.pending)
	// Only a thread without a counted transcript response has a marker.
	markers := 0
	if len(want.links) > 0 && !slices.ContainsFunc(slices.Collect(maps.Keys(want.events)), func(key string) bool { return strings.HasPrefix(key, "codex:response:") }) {
		markers = 1
	}
	if n := ownershipCount(t, db, `SELECT count(*) FROM telemetry_sessions WHERE client='codex' AND session_id=? AND source_kind='codex-otel-background'`, i3aThread); n != markers {
		t.Fatalf("markers=%d want %d", n, markers)
	}
}

func ownershipCount(t *testing.T, db *store.Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.DB.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func i3aSettle(t *testing.T, db *store.Store, want store.TelemetrySettleResult) {
	t.Helper()
	if got := settle(t, db, receivedAt.Add(SettleAfter)); got != want {
		t.Fatalf("settle=%+v want %+v", got, want)
	}
}

func i3aCounted(t *testing.T, execs ...i3aExec) *store.Store {
	t.Helper()
	db := i3aFresh(t)
	i3aObserve(t, db, execs...)
	i3aSettle(t, db, store.TelemetrySettleResult{Owned: len(execs), Restored: len(execs), Changed: true})
	return db
}

var i3aRoots sync.Map // *store.Store -> state root

func i3aFresh(t *testing.T) *store.Store {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	db, root := openStore(t)
	i3aRoots.Store(db, root)
	recordInventory(t, db, "inv", receivedAt.Add(time.Minute))
	return db
}

// i3aProjected projects the session index from the committed core and reports
// whether the thread is a projected OTel session.
func i3aProjected(t *testing.T, db *store.Store) int {
	t.Helper()
	root, _ := i3aRoots.Load(db)
	index, err := store.OpenSessions(context.Background(), root.(string))
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if err := ProjectSessionIndex(context.Background(), db, index); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := index.DB.QueryRow(`SELECT count(*) FROM session_metadata WHERE client='codex' AND session_id=? AND substr(source_path,1,5)='otel:'`, i3aThread).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// i3aCoverage finishes an empty inventory and reads the effective coverage.
func i3aCoverage(t *testing.T, db *store.Store, id string) string {
	t.Helper()
	ctx := context.Background()
	var epoch int64
	if err := db.DB.QueryRow(`SELECT epoch FROM derived_snapshot_generation WHERE singleton=1`).Scan(&epoch); err != nil {
		t.Fatal(err)
	}
	if err := db.AcceptInventory(ctx, id, epoch, nil, receivedAt.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishInventory(ctx, id, "complete"); err != nil {
		t.Fatal(err)
	}
	coverage, err := db.ReadSourceCoverage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return coverage.State
}

const (
	i3aOwned    = "otel_owned/no_jsonl_evidence"
	i3aReplaced = "jsonl_owned/jsonl_equivalent_execution"
	i3aWaiting  = "pending/ownership_not_settled"
)

// TestI3AssemblyLedger derives each A6 branch from the same counted OTel
// ledger and swaps the arrival order of OTel and rollout facts.
func TestI3AssemblyLedger(t *testing.T) {
	a := i3aExec{name: "A", response: "resp-A", tokens: [8]int{6, 1, 3, 0, 0, 1, 0, 0}}
	b := i3aExec{name: "B", response: "resp-B", tokens: [8]int{4, 0, 2, 0, 0, 1, 0, 0}}
	ten := [8]int{10, 1, 5, 0, 0, 2, 0, 0}
	alias := func(e i3aExec) string { return e.nativeKey() + "|" + i3aSource + "|" + i3aDigest(e.response) }
	t.Run("partialReplacement/otelFirst", func(t *testing.T) {
		db := i3aCounted(t, a, b)
		i3aCheckLedger(t, db, i3aLedgerWant{events: map[string][8]int{"otel:obs-A": a.tokens, "otel:obs-B": b.tokens},
			links: map[string]string{"obs-A": "otel:obs-A", "obs-B": "otel:obs-B"}, states: map[string]string{"obs-A": i3aOwned, "obs-B": i3aOwned}, total: ten})
		if n := i3aProjected(t, db); n != 1 {
			t.Fatalf("counted session projected %d times", n)
		}
		if got := i3aPublish(t, db, "", "", a); len(got) != 1 {
			t.Fatalf("admitted %v", got)
		}
		half := i3aLedgerWant{events: map[string][8]int{a.nativeKey(): a.tokens, "otel:obs-B": b.tokens},
			links: map[string]string{"obs-B": "otel:obs-B"}, aliases: map[string]string{"otel:obs-A": alias(a)},
			states: map[string]string{"obs-A": i3aReplaced, "obs-B": i3aOwned}, total: ten}
		i3aCheckLedger(t, db, half)
		// B still holds an OTel contribution, but with A the session has a
		// transcript and is listed for that.
		if n := i3aProjected(t, db); n != 0 {
			t.Fatalf("partially replaced session projected %d times", n)
		}
		i3aSettle(t, db, store.TelemetrySettleResult{})
		i3aCheckLedger(t, db, half)
		if got := i3aPublish(t, db, "", "", a, b); len(got) != 2 {
			t.Fatalf("admitted %v", got)
		}
		full := i3aLedgerWant{events: map[string][8]int{a.nativeKey(): a.tokens, b.nativeKey(): b.tokens},
			aliases: map[string]string{"otel:obs-A": alias(a), "otel:obs-B": alias(b)},
			states:  map[string]string{"obs-A": i3aReplaced, "obs-B": i3aReplaced}, total: ten}
		i3aCheckLedger(t, db, full)
		if n := i3aProjected(t, db); n != 0 {
			t.Fatalf("fully replaced session still projected %d times", n)
		}
		i3aSettle(t, db, store.TelemetrySettleResult{})
		i3aCheckLedger(t, db, full)
	})
	t.Run("partialReplacement/jsonlFirst", func(t *testing.T) {
		db := i3aFresh(t)
		i3aPublish(t, db, "", "", a)
		i3aCheckLedger(t, db, i3aLedgerWant{events: map[string][8]int{a.nativeKey(): a.tokens}, total: a.tokens})
		i3aObserve(t, db, a, b)
		i3aSettle(t, db, store.TelemetrySettleResult{Owned: 1, Restored: 1, Changed: true})
		i3aCheckLedger(t, db, i3aLedgerWant{events: map[string][8]int{a.nativeKey(): a.tokens, "otel:obs-B": b.tokens},
			links: map[string]string{"obs-B": "otel:obs-B"}, states: map[string]string{"obs-A": i3aReplaced, "obs-B": i3aOwned}, total: ten})
		if n := i3aProjected(t, db); n != 0 {
			t.Fatalf("session with B counted by OTel projected %d times", n)
		}
		i3aPublish(t, db, "", "", a, b)
		full := i3aLedgerWant{events: map[string][8]int{a.nativeKey(): a.tokens, b.nativeKey(): b.tokens},
			aliases: map[string]string{"otel:obs-B": alias(b)}, states: map[string]string{"obs-A": i3aReplaced, "obs-B": i3aReplaced}, total: ten}
		i3aCheckLedger(t, db, full)
		if n := i3aProjected(t, db); n != 0 {
			t.Fatalf("fully replaced session still projected %d times", n)
		}
		i3aSettle(t, db, store.TelemetrySettleResult{})
		i3aCheckLedger(t, db, full)
	})

	x := i3aExec{name: "X", response: "resp-X", tokens: [8]int{10, 2, 5, 0, 0, 1, 0, 0}}
	t.Run("equalTakeover/otelFirst", func(t *testing.T) {
		db := i3aFresh(t)
		i3aObserve(t, db, x)
		// A settlement stopped before its commit leaves no trace and reruns.
		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := db.SettleTelemetry(canceled, receivedAt.Add(SettleAfter), SettleAfter); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled settlement: %v", err)
		}
		i3aCheckLedger(t, db, i3aLedgerWant{states: map[string]string{"obs-X": i3aWaiting}})
		i3aSettle(t, db, store.TelemetrySettleResult{Owned: 1, Restored: 1, Changed: true})
		counted := i3aLedgerWant{events: map[string][8]int{"otel:obs-X": x.tokens}, links: map[string]string{"obs-X": "otel:obs-X"},
			states: map[string]string{"obs-X": i3aOwned}, total: x.tokens}
		i3aCheckLedger(t, db, counted)
		// A publication stopped before its commit removes nothing.
		i3aPublish(t, db, "rollback", "", x)
		i3aCheckLedger(t, db, counted)
		replaced := i3aLedgerWant{events: map[string][8]int{x.nativeKey(): x.tokens}, aliases: map[string]string{"otel:obs-X": alias(x)},
			states: map[string]string{"obs-X": i3aReplaced}, total: x.tokens}
		// The committed takeover and its replays after the commit add nothing.
		for range 2 {
			i3aPublish(t, db, "", "", x)
			i3aCheckLedger(t, db, replaced)
			i3aSettle(t, db, store.TelemetrySettleResult{})
			i3aCheckLedger(t, db, replaced)
		}
		i3aObserve(t, db, x)
		i3aSettle(t, db, store.TelemetrySettleResult{})
		i3aCheckLedger(t, db, replaced)
		if state := i3aCoverage(t, db, "cov"); state != "complete" {
			t.Fatalf("coverage after a proved takeover: %s", state)
		}
	})
	t.Run("equalTakeover/jsonlFirst", func(t *testing.T) {
		db := i3aFresh(t)
		i3aPublish(t, db, "rollback", "", x)
		i3aCheckLedger(t, db, i3aLedgerWant{})
		i3aPublish(t, db, "", "", x)
		i3aObserve(t, db, x)
		replaced := i3aLedgerWant{events: map[string][8]int{x.nativeKey(): x.tokens}, states: map[string]string{"obs-X": i3aReplaced}, total: x.tokens}
		i3aCheckLedger(t, db, replaced)
		i3aSettle(t, db, store.TelemetrySettleResult{})
		i3aCheckLedger(t, db, replaced)
		i3aPublish(t, db, "", "", x)
		i3aCheckLedger(t, db, replaced)
	})

	c10 := i3aExec{name: "C", response: "resp-C", tokens: [8]int{10, 0, 5, 0, 0, 0, 0, 0}}
	c12 := i3aExec{name: "C", response: "resp-C", tokens: [8]int{12, 0, 5, 0, 0, 0, 0, 0}}
	t.Run("unprovedConflict/otelFirst", func(t *testing.T) {
		db := i3aCounted(t, c10)
		if got := i3aPublish(t, db, "", "", c12); len(got) != 0 {
			t.Fatalf("an unproved count was published: %v", got)
		}
		kept := i3aLedgerWant{events: map[string][8]int{"otel:obs-C": c10.tokens}, links: map[string]string{"obs-C": "otel:obs-C"},
			states:  map[string]string{"obs-C": i3aOwned},
			pending: map[string]string{c12.nativeKey(): i3aPayload(`["otel:obs-C"]`, i3aSource, "codex_response", "resp-C", i3aModel, i3aDay, c12.tokens)}, total: c10.tokens}
		i3aCheckLedger(t, db, kept)
		i3aSettle(t, db, store.TelemetrySettleResult{})
		i3aCheckLedger(t, db, kept)
		if state := i3aCoverage(t, db, "cov"); state != "partial" {
			t.Fatalf("coverage with an unproved candidate: %s", state)
		}
	})
	t.Run("unprovedConflict/jsonlFirst", func(t *testing.T) {
		db := i3aFresh(t)
		i3aPublish(t, db, "", "", c12)
		i3aObserve(t, db, c10)
		kept := i3aLedgerWant{events: map[string][8]int{c12.nativeKey(): c12.tokens}, states: map[string]string{"obs-C": i3aWaiting},
			pending: map[string]string{"otel:obs-C": i3aPayload(fmt.Sprintf(`[%q]`, c12.nativeKey()), "otel:obs-C", "codex_otel", "resp-C", i3aModel, i3aDay, c10.tokens)}, total: c12.tokens}
		i3aCheckLedger(t, db, kept)
		i3aSettle(t, db, store.TelemetrySettleResult{})
		i3aCheckLedger(t, db, kept)
		if state := i3aCoverage(t, db, "cov"); state != "partial" {
			t.Fatalf("coverage with an unproved candidate: %s", state)
		}
	})

	// Same response and columns, another model or another UTC day: not the
	// same execution, so neither order replaces or suppresses anything.
	for _, other := range []struct {
		name, model, at, meta string
	}{
		{"modelMismatch", "gpt-5.6-sol", "", "gpt-5.6-sol " + i3aDay},
		{"dayMismatch", "", "2026-10-30T00:00:01Z", i3aModel + " 2026-10-30"},
	} {
		y := i3aExec{name: "Y", response: "resp-Y", tokens: [8]int{7, 1, 2, 0, 0, 1, 0, 0}}
		fact := y
		fact.model, fact.at = other.model, other.at
		day := other.meta[len(other.meta)-10:]
		t.Run(other.name+"/otelFirst", func(t *testing.T) {
			db := i3aCounted(t, y)
			if got := i3aPublish(t, db, "", "", fact); len(got) != 0 {
				t.Fatalf("a different execution replaced the counted one: %v", got)
			}
			kept := i3aLedgerWant{events: map[string][8]int{"otel:obs-Y": y.tokens}, links: map[string]string{"obs-Y": "otel:obs-Y"},
				states:  map[string]string{"obs-Y": i3aOwned},
				pending: map[string]string{fact.nativeKey(): i3aPayload(`["otel:obs-Y"]`, i3aSource, "codex_response", "resp-Y", fact.factModel(), day, y.tokens)}, total: y.tokens}
			i3aCheckLedger(t, db, kept)
			i3aSettle(t, db, store.TelemetrySettleResult{})
			i3aCheckLedger(t, db, kept)
		})
		t.Run(other.name+"/jsonlFirst", func(t *testing.T) {
			db := i3aFresh(t)
			i3aPublish(t, db, "", "", fact)
			i3aObserve(t, db, y)
			kept := i3aLedgerWant{events: map[string][8]int{fact.nativeKey(): y.tokens}, meta: map[string]string{fact.nativeKey(): other.meta},
				states:  map[string]string{"obs-Y": i3aWaiting},
				pending: map[string]string{"otel:obs-Y": i3aPayload(fmt.Sprintf(`[%q]`, fact.nativeKey()), "otel:obs-Y", "codex_otel", "resp-Y", i3aModel, i3aDay, y.tokens)}, total: y.tokens}
			i3aCheckLedger(t, db, kept)
			i3aSettle(t, db, store.TelemetrySettleResult{})
			i3aCheckLedger(t, db, kept)
		})
	}

	m := i3aExec{name: "M", response: "resp-M", tokens: [8]int{13, 3, 7, 0, 0, 2, 0, 0}}
	counted := i3aLedgerWant{events: map[string][8]int{"otel:obs-M": m.tokens}, links: map[string]string{"obs-M": "otel:obs-M"},
		states: map[string]string{"obs-M": i3aOwned}, total: m.tokens}
	t.Run("checkpointOnly/otelFirst", func(t *testing.T) {
		db := i3aCounted(t, m)
		for _, step := range []struct{ name, sql string }{
			{"checkpoint", `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,thread_id,session_id,client,source_kind) VALUES('` + i3aSource + `','i',1,1,'','` + i3aThread + `','` + i3aThread + `','codex','transcript')`},
			{"unfinished", `INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES('active',2,'2026-10-29T12:05:00Z',1,'pending');
 INSERT INTO domain_coverage_heads(singleton,inventory_id) VALUES(1,'active');
 INSERT INTO source_domain_checkpoints(inventory_id,source_path,identity,captured_end,state) VALUES('active','` + i3aSource + `','',0,'pending')`},
			{"removed", `DELETE FROM usage_source_files WHERE path='` + i3aSource + `'`},
		} {
			if _, err := db.DB.Exec(step.sql); err != nil {
				t.Fatalf("%s: %v", step.name, err)
			}
			i3aSettle(t, db, store.TelemetrySettleResult{})
			i3aCheckLedger(t, db, counted)
		}
		// An unassessed source with Codex facts leaves identity pending: the pass
		// commits nothing new and keeps every counted column.
		if _, err := db.DB.Exec(`INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,client,source_kind) VALUES('/fixture/unreadable.jsonl','i',1,1,'','codex','transcript');
 INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset) VALUES('other','codex','other','other',?,'m',1,1,'/fixture/unreadable.jsonl',0)`, i3aRecordAt); err != nil {
			t.Fatal(err)
		}
		if got, err := db.SettleTelemetry(context.Background(), receivedAt.Add(SettleAfter), SettleAfter); !errors.Is(err, store.ErrTelemetrySourceIdentityPending) || got != (store.TelemetrySettleResult{}) {
			t.Fatalf("unreadable identity: %+v %v", got, err)
		}
		if _, err := db.DB.Exec(`DELETE FROM usage_events WHERE event_key='other'`); err != nil {
			t.Fatal(err)
		}
		i3aCheckLedger(t, db, counted)
	})
	t.Run("checkpointOnly/checkpointFirst", func(t *testing.T) {
		db := i3aFresh(t)
		if _, err := db.DB.Exec(`INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,thread_id,session_id,client,source_kind) VALUES(?,'i',1,1,'',?,?,'codex','transcript')`, i3aSource, i3aThread, i3aThread); err != nil {
			t.Fatal(err)
		}
		i3aObserve(t, db, m)
		i3aSettle(t, db, store.TelemetrySettleResult{Owned: 1, Restored: 1, Changed: true})
		i3aCheckLedger(t, db, counted)
	})
}

// i3aTransactions pins the store's pool to one connection and counts every
// write transaction that connection commits or rolls back. It is the actual
// number of core transactions, observed by SQLite itself.
func i3aTransactions(t *testing.T, db *store.Store) (commits, rollbacks *atomic.Int32) {
	t.Helper()
	commits, rollbacks = new(atomic.Int32), new(atomic.Int32)
	db.DB.SetMaxOpenConns(1)
	conn, err := db.DB.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Raw(func(raw any) error {
		hooks := raw.(sqlite.HookRegisterer)
		hooks.RegisterCommitHook(func() int32 { commits.Add(1); return 0 })
		hooks.RegisterRollbackHook(func() { rollbacks.Add(1) })
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	// The probe proves later work runs on the hooked connection.
	if _, err := db.DB.Exec(`UPDATE telemetry_journal_cursor SET segment=segment WHERE singleton=1`); err != nil {
		t.Fatal(err)
	}
	if commits.Load() != 1 {
		t.Fatalf("transaction probe counted %d commits", commits.Load())
	}
	commits.Store(0)
	return commits, rollbacks
}

// TestI3WriterReconcilerEntries drives the import and receiver entries through
// their shared Reconciler: each call prepares once and commits exactly one core
// settlement transaction, even when it reuses one time, projects only when
// counted usage or a preparation changed, and keeps a failed projection for
// its retry.
func TestI3WriterReconcilerEntries(t *testing.T) {
	x := i3aExec{name: "X", response: "resp-X", tokens: [8]int{10, 2, 5, 0, 0, 1, 0, 0}}
	for _, entry := range []string{"import", "receiver"} {
		t.Run(entry, func(t *testing.T) {
			db := i3aFresh(t)
			i3aObserve(t, db, x)
			commits, rollbacks := i3aTransactions(t, db)
			var prepares, projections int
			var prepareErr error
			var prepared bool
			projectErr := errors.New("projection unavailable")
			failProjection := false
			r := &Reconciler{Store: db, RefreshSessions: entry == "import",
				Now: func() time.Time { return receivedAt.Add(SettleAfter) },
				PrepareSources: func(context.Context) (bool, error) {
					prepares++
					return prepared, prepareErr
				},
				SessionsChanged: func(context.Context) error {
					projections++
					if failProjection {
						return projectErr
					}
					return nil
				}}
			calls := 0
			call := func(wantErr error, wantChanged bool, wantProjections int) {
				t.Helper()
				calls++
				before := commits.Load()
				result, err := r.Settle(context.Background())
				if got := commits.Load() - before; got != 1 || rollbacks.Load() != 0 || prepares != calls {
					t.Fatalf("call %d committed %d core transactions (rollbacks %d), prepares=%d", calls, got, rollbacks.Load(), prepares)
				}
				if !errors.Is(err, wantErr) || (wantErr == nil) != (err == nil) || result.Changed != wantChanged || projections != wantProjections {
					t.Fatalf("err=%v want %v changed=%t want %t projections=%d want %d", err, wantErr, result.Changed, wantChanged, projections, wantProjections)
				}
			}
			if entry == "import" {
				// The import entry normalizes its records in one transaction first.
				// This record is from an unadmitted originator and is only captured.
				fields := completed("i3a-import", "5", "1")
				for i := range fields {
					if fields[i].key == "originator" {
						fields[i] = s("originator", "Codex Desktop")
					}
				}
				records, err := Decode([]byte(exportBody([]attr{s("service.name", "codex-app-server"), s("service.version", "0.165.0")}, fields)))
				if err != nil || len(records) != 1 {
					t.Fatalf("records=%d err=%v", len(records), err)
				}
				if applied, err := r.Import(context.Background(), records, receivedAt); err != nil || commits.Load() != 1 || applied.CaptureOnly != 1 {
					t.Fatalf("import committed %d transactions (%+v): %v", commits.Load(), applied, err)
				}
				commits.Store(0)
			}
			// A counted change projects once.
			call(nil, true, 1)
			// Nothing changed: no projection, still one settlement.
			call(nil, false, 1)
			// A prepared change with incomplete identities projects and reports
			// pending: callers publish it.
			prepared, prepareErr = true, store.ErrTelemetrySourceIdentityPending
			call(store.ErrTelemetrySourceIdentityPending, true, 2)
			// An ordinary preparation error without a change neither projects
			// nor reports a change.
			prepared, prepareErr = false, errors.New("source query failed")
			call(prepareErr, false, 2)
			// A failed projection keeps the change for the next call, which
			// projects it exactly once more and does not settle twice.
			prepared, prepareErr, failProjection = true, nil, true
			call(projectErr, true, 3)
			prepared, failProjection = false, false
			call(nil, true, 4)
			call(nil, false, 4)
			i3aCheckLedger(t, db, i3aLedgerWant{events: map[string][8]int{"otel:obs-X": x.tokens}, links: map[string]string{"obs-X": "otel:obs-X"},
				states: map[string]string{"obs-X": i3aOwned}, total: x.tokens})
		})
	}
}

// TestI3WriterReceiverPublishes runs the receiver and records its Published
// notifications against the settlement pass that made them. It notifies only
// for a pass that succeeded or left identities pending with a counted change,
// never for an unchanged pass or an ordinary error, and a change held back by
// an ordinary error is published exactly once by the next pass.
func TestI3WriterReceiverPublishes(t *testing.T) {
	db := i3aFresh(t)
	root, _ := i3aRoots.Load(db)
	x := i3aExec{name: "X", response: "resp-X", tokens: [8]int{10, 2, 5, 0, 0, 1, 0, 0}}
	i3aObserve(t, db, x)
	if err := SaveConfig(root.(string), Config{Enabled: true, Port: freePort(t), RetentionDays: 7}); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	var prepares atomic.Int32
	var mu sync.Mutex
	var published []int32
	enough := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	// Serve's result is read only after exited is closed.
	var serveErr error
	exited := make(chan struct{})
	// Registered after every temporary directory of this test, so it runs
	// before their removal: the receiver is cancelled and has returned before
	// any directory it uses goes away. A receiver that overstays the bound is
	// reported and still awaited, never left running beside the cleanup.
	t.Cleanup(func() {
		cancel()
		select {
		case <-exited:
		case <-time.After(10 * time.Second):
			t.Errorf("receiver did not stop within 10s of cancellation")
			<-exited
		}
	})
	go func() {
		defer close(exited)
		serveErr = Serve(ctx, ServeOptions{StateRoot: root.(string), Home: home, Store: db, SettleEvery: 10 * time.Millisecond,
			Now: func() time.Time { return receivedAt.Add(SettleAfter) },
			PrepareSources: func(context.Context) (bool, error) {
				switch n := prepares.Add(1); n {
				case 4:
					return true, store.ErrTelemetrySourceIdentityPending
				case 5:
					return true, errors.New("later source query failed")
				case 10:
					close(enough)
					return false, nil
				default:
					return false, nil
				}
			},
			Published: func() {
				mu.Lock()
				published = append(published, prepares.Load())
				mu.Unlock()
			}})
	}()
	select {
	case <-enough:
	case <-exited:
		t.Fatalf("receiver returned after %d settlement passes: %v", prepares.Load(), serveErr)
	case <-time.After(10 * time.Second):
		t.Fatalf("receiver made %d settlement passes in 10s", prepares.Load())
	}
	cancel()
	select {
	case <-exited:
		if serveErr != nil {
			t.Fatal(serveErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("receiver did not stop within 5s of cancellation")
	}
	mu.Lock()
	defer mu.Unlock()
	// Pass 1 counts X. Pass 4 projects a prepared change with identities
	// pending. Pass 5's change is held by its ordinary error and published by
	// pass 6. Every other pass changed nothing.
	if fmt.Sprint(published) != "[1 4 6]" {
		t.Fatalf("published after passes %v, want [1 4 6]", published)
	}
	i3aCheckLedger(t, db, i3aLedgerWant{events: map[string][8]int{"otel:obs-X": x.tokens}, links: map[string]string{"obs-X": "otel:obs-X"},
		states: map[string]string{"obs-X": i3aOwned}, total: x.tokens})
}
