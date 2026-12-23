package telemetry

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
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
	database, _ := openStore(t)
	importRecords(t, database, exportBody(codexResource, completed("bg-1", "1000", "10"), completed("bg-1", "2000", "20")))
	if o := ownershipOf(t, database, "bg-1"); o.states["pending"] != 2 || o.otelEvents != 0 {
		t.Fatalf("supported observations not pending: %+v", o)
	}
	// Too young, and no inventory after receipt: nothing is counted.
	settle(t, database, receivedAt.Add(time.Minute))
	recordInventory(t, database, "before", receivedAt.Add(-time.Minute))
	settle(t, database, receivedAt.Add(time.Hour))
	if o := ownershipOf(t, database, "bg-1"); o.otelEvents != 0 || o.markers != 0 {
		t.Fatalf("counted before settle conditions held: %+v", o)
	}
	recordInventory(t, database, "after", receivedAt.Add(5*time.Minute))
	if result := settle(t, database, receivedAt.Add(SettleAfter)); !result.Changed || result.Owned != 2 {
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
