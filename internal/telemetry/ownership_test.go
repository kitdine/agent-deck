package telemetry

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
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
