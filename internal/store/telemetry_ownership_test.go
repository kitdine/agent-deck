package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func ownershipExec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}
func ownershipCount(t *testing.T, db *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRolloutThreadIdentity(t *testing.T) {
	id := "019a1234-abcd-7000-8000-000000000001"
	other := "019a1234-abcd-7000-8000-000000000002"
	for _, name := range []string{"rollout-2026-10-01T12-13-14-" + id + ".jsonl", "/archive/rollout-2026-10-01T12-13-14-" + strings.ToUpper(id) + "_" + other + ".jsonl", "rollout-2026-10-01T12-13-14-" + id + ".jsonl.zst"} {
		if got, ok := CodexRolloutThreadID(name); !ok || got != id {
			t.Fatalf("%s => %q %v", name, got, ok)
		}
	}
	for _, name := range []string{id + ".jsonl", "rollout-" + id + ".jsonl", "other-2026-10-01T12-13-14-" + id + ".jsonl", "rollout-2026-10-01T12-13-14-" + id + "_bad.jsonl", "rollout-2026-10-01T12-13-1x-" + id + ".jsonl"} {
		if got, ok := CodexRolloutThreadID(name); ok {
			t.Fatalf("accepted %s => %q", name, got)
		}
	}
}

func TestTelemetryAdmissionSQLEquivalence(t *testing.T) {
	_, s := originTestStore(t)
	predicate, args := telemetryAdmissionSQL()
	versions := []string{"", "0.169.0", "2-rc.1", "/", "v/x", strings.Repeat("v", 256), strings.Repeat("v", 257), strings.Repeat("é", 128), strings.Repeat("é", 129), "\x00", "a\x00/b"}
	for _, family := range [][2]string{{"codex_exec", "codex_exec"}, {"codex-app-server", "codex-tui"}, {"codex-app-server", "T3_Code"}, {"codex_exec", "codex-tui"}, {"other", "other"}} {
		for _, v := range versions {
			for _, transport := range []string{"sse", "websocket"} {
				var got bool
				err := s.DB.QueryRow(`SELECT `+predicate+` FROM (SELECT ? AS producer, ? AS producer_version, ? AS originator, ? AS transport, ? AS event_name, ? AS event_kind)`, append(args, []any{family[0], v, family[1], transport, "codex.sse_event", "response.completed"}...)...).Scan(&got)
				want := TelemetryAdmitted(family[0], v, family[1], transport, "codex.sse_event", "response.completed")
				if err != nil || got != want {
					t.Fatalf("family=%v version=%q transport=%s sql=%v go=%v err=%v", family, v, transport, got, want, err)
				}
			}
		}
	}
}

func TestHistoricalReadmissionBoundedWithoutStarvation(t *testing.T) {
	_, s := originTestStore(t)
	ctx := context.Background()
	at := "2026-10-01T01:02:03Z"
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	insert := `INSERT INTO telemetry_observations(observation_key,source,producer,producer_version,originator,event_name,event_kind,transport,record_at,observed_at,received_at,model,response_id,request_id,attempt_id,thread_id,source_class,input_tokens,output_tokens,metered,support_entry,state,reason) VALUES(?,'import','codex_exec',?,'codex_exec','codex.sse_event','response.completed','sse',?,'',?,'gpt-5','','','',?,'',100,10,1,'',?,'producer_unsupported')`
	for i := 0; i < 2001; i++ {
		if _, err = tx.Exec(insert, fmt.Sprintf("eligible-%04d", i), "0.169.0", at, at, fmt.Sprintf("t%d", i), "capture_only"); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2100; i++ {
		if _, err = tx.Exec(insert, fmt.Sprintf("a-reject-%04d", i), "", at, at, "rejected", "capture_only"); err != nil {
			t.Fatal(err)
		}
	}
	for _, state := range []string{"invalid", "conflict", "unmetered"} {
		if _, err = tx.Exec(insert, state, "0.169.0", at, at, state, state); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = tx.Exec(insert, "z-missing", "0.169.0", at, at, "", "capture_only"); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(insert, "z-incomplete", "0.169.0", at, at, "incomplete", "capture_only"); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`UPDATE telemetry_observations SET output_tokens=NULL WHERE observation_key='z-incomplete'`); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	ownershipExec(t, s.DB, `INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES('inv',1,'2026-10-02T00:00:00Z',0,'complete')`)
	now := time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)
	first, err := s.SettleTelemetry(ctx, now, time.Minute)
	if err != nil || first.Owned != 2000 {
		t.Fatalf("first %+v %v", first, err)
	}
	second, err := s.SettleTelemetry(ctx, now, time.Minute)
	if err != nil || second.Owned != 1 {
		t.Fatalf("second %+v %v", second, err)
	}
	third, err := s.SettleTelemetry(ctx, now, time.Minute)
	if err != nil || third.Changed {
		t.Fatalf("third %+v %v", third, err)
	}
	if n := ownershipCount(t, s.DB, `SELECT count(*) FROM usage_events WHERE event_at=? AND input_tokens=100 AND output_tokens=10`, at); n != 2001 {
		t.Fatalf("historical counts/date %d", n)
	}
	if n := ownershipCount(t, s.DB, `SELECT count(*) FROM telemetry_observations WHERE observation_key='z-missing' AND reason='conversation_missing' AND state='capture_only' AND record_at=? AND received_at=?`, at, at); n != 1 {
		t.Fatal("missing thread mutated incorrectly")
	}
	if n := ownershipCount(t, s.DB, `SELECT count(*) FROM telemetry_observations WHERE observation_key LIKE 'a-reject-%' AND state='capture_only'`); n != 2100 {
		t.Fatal("invalid versions readmitted")
	}
	if n := ownershipCount(t, s.DB, `SELECT count(*) FROM telemetry_observations WHERE observation_key IN ('invalid','conflict','unmetered') AND state=observation_key`); n != 3 {
		t.Fatal("terminal states changed")
	}
	if n := ownershipCount(t, s.DB, `SELECT count(*) FROM telemetry_contributions`); n != 2001 {
		t.Fatalf("contributions %d", n)
	}
}

func TestSchema35PreservesFactsAndRestoresInvalidationTriggers(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(root, "agentdeck.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	var old []migration
	for _, m := range migrations {
		if m.version <= 34 {
			old = append(old, m)
		}
	}
	if err = migrate(ctx, db, old); err != nil {
		t.Fatal(err)
	}
	ownershipExec(t, db, `INSERT INTO session_origins VALUES('codex','s','auxiliary','maintenance_origin','rule','input',1)`)
	ownershipExec(t, db, `INSERT INTO origin_overrides VALUES('codex','s','digest',0,'matched','work',1,'now')`)
	ownershipExec(t, db, `INSERT INTO origin_mutations VALUES('request','hash','override_set','codex','s','saved','work',1,'now')`)
	ownershipExec(t, db, `INSERT INTO origin_evidence VALUES('adapter','rule','codex','s','source','auxiliary','v','now')`)
	ownershipExec(t, db, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash) VALUES('source','identity',0,0,'')`)
	before := ownershipCount(t, db, `SELECT revision FROM serving_generation WHERE singleton=1`)
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if n := ownershipCount(t, ro.DB, `SELECT version FROM schema_metadata`); n != 34 {
		t.Fatal("read-only migrated")
	}
	if n := ownershipCount(t, ro.DB, `SELECT count(*) FROM session_origins`); n != 1 {
		t.Fatal("lost old classifications")
	}
	ro.Close()
	s, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if n := ownershipCount(t, s.DB, `SELECT count(*) FROM session_origins`); n != 0 {
		t.Fatal("kept derived origins")
	}
	for _, table := range []string{"origin_overrides", "origin_mutations", "origin_evidence", "usage_source_files"} {
		if n := ownershipCount(t, s.DB, `SELECT count(*) FROM `+table); n != 1 {
			t.Fatalf("lost %s", table)
		}
	}
	if n := ownershipCount(t, s.DB, `SELECT count(*) FROM usage_source_files WHERE thread_id IS NULL`); n != 1 {
		t.Fatal("not unassessed")
	}
	if n := ownershipCount(t, s.DB, `SELECT revision FROM serving_generation WHERE singleton=1`); n <= before {
		t.Fatal("stale serving generation")
	}
	for _, q := range []string{`INSERT INTO session_origins VALUES('codex','s','work','default_work','rule','input',1)`, `UPDATE session_origins SET input_token='new'`, `DELETE FROM session_origins`} {
		before = ownershipCount(t, s.DB, `SELECT revision FROM serving_generation WHERE singleton=1`)
		ownershipExec(t, s.DB, q)
		if after := ownershipCount(t, s.DB, `SELECT revision FROM serving_generation WHERE singleton=1`); after <= before {
			t.Fatal("missing invalidation trigger")
		}
	}
	backup := filepath.Join(t.TempDir(), "snapshot.sqlite3")
	if err = s.Backup(ctx, backup); err != nil {
		t.Fatal(err)
	}
	restoredRoot := t.TempDir()
	data, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(restoredRoot, "agentdeck.sqlite3"), data, 0600); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, restoredRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if n := ownershipCount(t, restored.DB, `SELECT count(*) FROM origin_overrides`); n != 1 {
		t.Fatal("backup lost override")
	}
	ownershipExec(t, restored.DB, `UPDATE schema_metadata SET version=?`, CurrentSchemaVersion+1)
	restored.Close()
	if ahead, err := Open(ctx, restoredRoot); err == nil {
		ahead.Close()
		t.Fatal("accepted newer schema")
	}
}

const i3Thread = "019a1234-abcd-7000-8000-000000000001"

var i3Now = time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)

const i3Other = "019a1234-abcd-7000-8000-000000000002"

func i3Pending(t *testing.T, db *sql.DB, key string) {
	t.Helper()
	i3PendingFor(t, db, key, i3Thread)
}

func i3PendingFor(t *testing.T, db *sql.DB, key, thread string) {
	t.Helper()
	ownershipExec(t, db, `INSERT INTO telemetry_observations(observation_key,source,producer,producer_version,originator,event_name,event_kind,transport,record_at,observed_at,received_at,model,response_id,request_id,attempt_id,thread_id,source_class,input_tokens,cached_tokens,output_tokens,cache_write_tokens,metered,support_entry,state,reason)
 VALUES(?,'import','codex_exec','0.169.0','codex_exec','codex.sse_event','response.completed','sse',?,'','2026-10-01T01:02:03Z','gpt-5',?,'','',?,'',13,3,7,2,1,'','pending','')`, key, "2026-10-01T01:02:0"+key+"Z", key, thread)
}

func i3Inventory(t *testing.T, db *sql.DB) {
	t.Helper()
	ownershipExec(t, db, `INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES('inv',1,'2026-10-02T00:00:00Z',0,'complete')`)
}

// The isolated store fixtures have at most one source fact, plus the
// explicitly listed OTel observations. Check exact cardinality as well as
// each association so an unlinked event cannot hide behind a missing join.
func checkI3Events(t *testing.T, db *sql.DB, fact string, observations ...string) {
	t.Helper()
	checkI3EventsFor(t, db, i3Thread, fact, observations...)
}

func checkI3EventsFor(t *testing.T, db *sql.DB, thread, fact string, observations ...string) {
	t.Helper()
	count := len(observations)
	if fact == "mixed" {
		count += 2
	} else if fact != "" {
		count++
	}
	if n := ownershipCount(t, db, "SELECT count(*) FROM usage_events"); n != count {
		t.Fatalf("events=%d want %d", n, count)
	}
	if n := ownershipCount(t, db, "SELECT count(*) FROM telemetry_contributions"); n != len(observations) {
		t.Fatalf("links=%d want %d", n, len(observations))
	}
	check := func(key string, want [8]int) {
		t.Helper()
		var got [8]int
		err := db.QueryRow(`SELECT input_tokens,cached_input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,cache_write_tokens,cache_write_5m_tokens,cache_write_1h_tokens FROM usage_events WHERE event_key=?`, key).Scan(&got[0], &got[1], &got[2], &got[3], &got[4], &got[5], &got[6], &got[7])
		if err != nil || got != want {
			t.Fatalf("event %q tokens=%v want %v err=%v", key, got, want, err)
		}
	}
	switch fact {
	case "fact":
		check(fact, [8]int{13, 0, 7})
	case "mixed":
		check("earlier", [8]int{4, 0, 2})
		check("orphan", [8]int{10, 0, 1})
	case "orphan":
		check(fact, [8]int{10, 0, 1})
	case "":
	default:
		t.Fatalf("unknown source fact %q", fact)
	}
	for _, key := range observations {
		checkI3Contribution(t, db, key, thread)
	}
}

// checkI3Ledger checks a ledger of several threads: exactly these source
// facts, and one linked OTel event for each listed observation.
func checkI3Ledger(t *testing.T, db *sql.DB, facts []string, observed map[string]string) {
	t.Helper()
	if n := ownershipCount(t, db, "SELECT count(*) FROM usage_events"); n != len(facts)+len(observed) {
		t.Fatalf("events=%d want %d", n, len(facts)+len(observed))
	}
	if n := ownershipCount(t, db, "SELECT count(*) FROM telemetry_contributions"); n != len(observed) {
		t.Fatalf("links=%d want %d", n, len(observed))
	}
	for _, key := range facts {
		if ownershipCount(t, db, "SELECT count(*) FROM usage_events WHERE event_key=?", key) != 1 {
			t.Fatalf("missing source fact %q", key)
		}
	}
	for key, thread := range observed {
		checkI3Contribution(t, db, key, thread)
	}
}

func checkI3Contribution(t *testing.T, db *sql.DB, key, thread string) {
	t.Helper()
	event := "otel:" + key
	if ownershipCount(t, db, `SELECT count(*) FROM usage_events WHERE event_key=? AND input_tokens=13 AND cached_input_tokens=3 AND output_tokens=7 AND cache_write_tokens=2
 AND cache_read_tokens=0 AND cache_creation_tokens=0 AND cache_write_5m_tokens=0 AND cache_write_1h_tokens=0`, event) != 1 {
		t.Fatalf("event %q is missing or has other tokens", event)
	}
	if ownershipCount(t, db, `SELECT count(*) FROM telemetry_contributions c JOIN telemetry_observations o USING(observation_key)
 JOIN usage_events e USING(event_key) WHERE c.observation_key=? AND c.event_key=? AND o.state='otel_owned' AND o.reason='no_jsonl_evidence' AND lower(o.thread_id)=lower(?) AND e.session_id=lower(o.thread_id) AND e.client='codex' AND e.source_path=e.event_key AND e.event_id=o.observation_key AND e.event_at=o.record_at AND e.model=o.model`, key, event, thread) != 1 {
		t.Fatalf("missing ownership or link %q -> %q", key, event)
	}
}

// checkI3Sessions compares every background marker and every Codex billing
// span, so that a stale bound or another thread's row cannot pass by count.
func checkI3Sessions(t *testing.T, db *sql.DB, markers, spans []string) {
	t.Helper()
	if got := i3Dump(t, db, `SELECT client||' '||session_id||' '||source_kind||' '||model||' '||first_at||' '||last_at||' '||support_entry FROM telemetry_sessions`); got != strings.Join(markers, "\n") {
		t.Fatalf("markers:\n%s\nwant:\n%s", got, strings.Join(markers, "\n"))
	}
	if got := i3Dump(t, db, `SELECT client||' '||session_id||' '||first_at||' '||last_at FROM usage_sessions`); got != strings.Join(spans, "\n") {
		t.Fatalf("billing spans:\n%s\nwant:\n%s", got, strings.Join(spans, "\n"))
	}
}

// Only a counted execution of a known Codex transcript, or a retained legacy
// fact under a canonical name, holds an observation back. A checkpoint, a file
// name, the billing session and an unknown client prove no counted execution
// (versioned-client-adapters architecture, replacement rules 1 and 5), so the
// observation is counted. Earlier versions gave those threads to JSONL.
func TestI3OwnershipLegacyEvidence(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const rollout = "rollout-2026-10-01T12-13-14-" + i3Thread + ".jsonl.zst"
	for _, tc := range []struct {
		name, path     string
		session, saved any
		client         string
		blocked        bool
	}{
		{"null", "plain", nil, "", "", false},
		{"empty", "plain", "", "", "", false},
		{"case", "plain", strings.ToUpper(i3Thread), "", "", false},
		{"otel", "otel:only", i3Thread, "", "", false},
		{"mixedPrefix", "OTEL:only", i3Thread, "", "", false},
		{"duplicate", "plain", i3Thread, "", "", false},
		{"saved", "plain", nil, strings.ToUpper(i3Thread), "", false},
		{"savedOther", "plain", nil, i3Other, "", false},
		{"savedOTel", "otel:source", nil, i3Thread, "", false},
		{"otherRollout", "rollout-2026-10-01T12-13-14-" + i3Other + ".jsonl", nil, "", "", false},
		{"nearPrefix", "otel", i3Thread, "", "", false},
		{"claudeUnassessed", "plain", i3Thread, nil, "claude", false},
		{"orphanClaude", rollout, i3Thread, nil, "claude", false},
		{"orphanOther", "rollout-2026-10-01T12-13-14-" + i3Other + ".jsonl", "different", nil, "codex", false},
		{"compressed", rollout, nil, "", "", false},
		{"claudeFact", "plain", i3Thread, "", "claude", false},
		{"codexFact", "plain", i3Thread, "", "codex", false},
		{"codexCase", "plain", strings.ToUpper(i3Thread), "", "codex", false},
		{"codexOTel", "otel:fact", i3Thread, "", "codex", false},
		{"codexMixedPrefix", "OTEL:fact", i3Thread, "", "codex", false},
		{"verifiedExecution", "plain", "different", i3Thread, "codex", true},
		{"verifiedCase", "plain", "different", strings.ToUpper(i3Thread), "codex", true},
		{"verifiedOther", "plain", i3Thread, i3Other, "codex", false},
		{"verifiedClaude", "plain", i3Thread, i3Thread, "claude", false},
		{"orphanRollout", rollout, "different", nil, "codex", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, s := originTestStore(t)
			db := s.DB
			i3Inventory(t, db)
			i3Pending(t, db, "1")
			path := tc.path
			if !strings.Contains(path, ":") && path != "otel" {
				path = filepath.Join(root, path)
			}
			const checkpoint = `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,thread_id) VALUES(?,'i',0,0,'',?,?)`
			if tc.name == "duplicate" {
				ownershipExec(t, db, checkpoint, "otel:duplicate", i3Thread, "")
			}
			fact := ""
			if tc.client == "" {
				ownershipExec(t, db, checkpoint, path, tc.session, tc.saved)
			} else {
				fact = "fact"
				if !strings.HasPrefix(tc.name, "orphan") {
					ownershipExec(t, db, checkpoint, path, nil, tc.saved)
				}
				if strings.HasPrefix(tc.name, "verified") {
					ownershipExec(t, db, `UPDATE usage_source_files SET client=?,source_kind='transcript'`, tc.client)
				}
				ownershipExec(t, db, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset) VALUES('fact',?,?,'1','2026-10-01T01:02:01Z','gpt-5',13,7,?,0)`, tc.client, tc.session, path)
			}
			want := TelemetrySettleResult{Owned: 1, Restored: 1, Changed: true}
			state, reason := "otel_owned", "no_jsonl_evidence"
			if tc.blocked {
				// The fact has no response ID to match, so the observation
				// waits: neither counted twice nor given up.
				want, state, reason = TelemetrySettleResult{}, "pending", ""
			}
			for _, expected := range []TelemetrySettleResult{want, {}} {
				got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
				if err != nil || got != expected {
					t.Fatalf("settle=%+v err=%v want %+v", got, err, expected)
				}
				if ownershipCount(t, db, `SELECT count(*) FROM telemetry_observations WHERE observation_key='1' AND state=? AND reason=?`, state, reason) != 1 {
					t.Fatalf("want %s/%s", state, reason)
				}
				if tc.blocked {
					checkI3Events(t, db, fact)
				} else {
					checkI3Events(t, db, fact, "1")
				}
			}
		})
	}
}

// A reused checkpoint never owned the thread it named before or after.
// Earlier versions gave the thread to JSONL here and kept it there after the
// checkpoint moved on (replacement rule 5 removed the thread-wide decision).
func TestI3OwnershipLegacyCheckpointRewrite(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	_, s := originTestStore(t)
	db := s.DB
	i3Inventory(t, db)
	i3Pending(t, db, "1")
	ownershipExec(t, db, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,thread_id) VALUES('reused.jsonl','i',0,0,'',?,'')`, i3Thread)
	check := func(want TelemetrySettleResult, observed map[string]string, markers, spans []string) {
		t.Helper()
		got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
		if err != nil || got != want {
			t.Fatalf("settle=%+v err=%v want %+v", got, err, want)
		}
		checkI3Ledger(t, db, nil, observed)
		checkI3Sessions(t, db, markers, spans)
	}
	const kind = " codex-otel-background gpt-5 "
	check(TelemetrySettleResult{Owned: 1, Restored: 1, Changed: true}, map[string]string{"1": i3Thread},
		[]string{"codex " + i3Thread + kind + "2026-10-01T01:02:01Z 2026-10-01T01:02:01Z "},
		[]string{"codex " + i3Thread + " 2026-10-01T01:02:01Z 2026-10-01T01:02:01Z"})
	ownershipExec(t, db, `UPDATE usage_source_files SET session_id='other' WHERE path='reused.jsonl'`)
	if ownershipCount(t, db, `SELECT count(*) FROM usage_source_files WHERE session_id='other' AND thread_id=''`) != 1 {
		t.Fatal("checkpoint was not rewritten")
	}
	i3Pending(t, db, "2")
	i3PendingFor(t, db, "3", i3Other)
	all := map[string]string{"1": i3Thread, "2": i3Thread, "3": i3Other}
	// The second observation of the thread is a second later and moves its end.
	markers := []string{
		"codex " + i3Thread + kind + "2026-10-01T01:02:01Z 2026-10-01T01:02:02Z ",
		"codex " + i3Other + kind + "2026-10-01T01:02:03Z 2026-10-01T01:02:03Z ",
	}
	spans := []string{
		"codex " + i3Thread + " 2026-10-01T01:02:01Z 2026-10-01T01:02:02Z",
		"codex " + i3Other + " 2026-10-01T01:02:03Z 2026-10-01T01:02:03Z",
	}
	check(TelemetrySettleResult{Owned: 2, Restored: 2, Changed: true}, all, markers, spans)
	check(TelemetrySettleResult{}, all, markers, spans)
	// An observation that arrives late but is a second earlier moves the start.
	i3Pending(t, db, "0")
	all["0"] = i3Thread
	markers[0] = "codex " + i3Thread + kind + "2026-10-01T01:02:00Z 2026-10-01T01:02:02Z "
	spans[0] = "codex " + i3Thread + " 2026-10-01T01:02:00Z 2026-10-01T01:02:02Z"
	check(TelemetrySettleResult{Owned: 1, Restored: 1, Changed: true}, all, markers, spans)
	check(TelemetrySettleResult{}, all, markers, spans)
}

func TestI3OwnershipLegacyUnpublishedRollout(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, s := originTestStore(t)
	db := s.DB
	i3Inventory(t, db)
	i3Pending(t, db, "1")
	check := func(want TelemetrySettleResult, keys ...string) {
		t.Helper()
		got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
		if err != nil || got != want {
			t.Fatalf("settle=%+v err=%v want %+v", got, err, want)
		}
		checkI3Events(t, db, "", keys...)
	}
	added := TelemetrySettleResult{Owned: 1, Restored: 1, Changed: true}
	check(added, "1")
	i3Pending(t, db, "2")
	ownershipExec(t, db, `INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES('partial',2,'2026-10-02T01:00:00Z',1,'partial');
 INSERT INTO domain_coverage_heads(singleton,inventory_id) VALUES(1,'partial');
 INSERT INTO source_domain_checkpoints(inventory_id,source_path,identity,captured_end,state) VALUES('partial',?,'',0,'failed')`, filepath.Join(root, "rollout-2026-10-01T12-13-14-"+i3Thread+".jsonl"))
	check(TelemetrySettleResult{}, "1")
	if ownershipCount(t, db, "SELECT count(*) FROM telemetry_observations WHERE observation_key='2' AND state='pending'") != 1 {
		t.Fatal("second observation must remain pending")
	}
	ownershipExec(t, db, `INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES('next',3,'2026-10-02T02:00:00Z',0,'complete'); UPDATE domain_coverage_heads SET inventory_id='next'`)
	check(added, "1", "2")
	check(TelemetrySettleResult{}, "1", "2")
}

func TestI3OwnershipOrphanSourceRemoved(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, s := originTestStore(t)
	db := s.DB
	i3Inventory(t, db)
	i3Pending(t, db, "1")
	path := filepath.Join(root, "unassessed.jsonl")
	if err := os.WriteFile(path, []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ownershipExec(t, db, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset)
 VALUES('orphan','codex','other','other','2026-10-01T01:02:01Z','gpt-5',10,1,?,0)`, path)
	// The first path has a live Claude fact only. The second, Codex path
	// must be visited independently; after removal Claude cannot block it.
	earlier := filepath.Join(root, "earlier.jsonl")
	if err := os.WriteFile(earlier, []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ownershipExec(t, db, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset)
 VALUES('earlier','claude','other','earlier','2026-10-01T01:02:00Z','claude',4,2,?,0)`, earlier)
	got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
	if !errors.Is(err, ErrTelemetrySourceIdentityPending) || got != (TelemetrySettleResult{}) {
		t.Fatalf("existing unassessed orphan: %+v err=%v", got, err)
	}
	checkI3Events(t, db, "mixed")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	for _, want := range []TelemetrySettleResult{{Owned: 1, Restored: 1, Changed: true}, {}} {
		got, err = s.SettleTelemetry(context.Background(), i3Now, time.Minute)
		if err != nil || got != want {
			t.Fatalf("removed orphan source: %+v err=%v want retained fact and %+v", got, err, want)
		}
		checkI3Events(t, db, "mixed", "1")
	}
}

// A partial inventory needs a failed source and a terminal checkpoint for
// every source in that very inventory. An older failure cannot qualify it.
func TestI3OwnershipInventoryBoundary(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	_, s := originTestStore(t)
	db := s.DB
	i3Pending(t, db, "1")
	ownershipExec(t, db, `INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES
 ('old',1,'2026-10-01T01:02:03Z',1,'partial'),
 ('current',2,'2026-10-01T01:02:04Z',2,'pending');
 INSERT INTO source_domain_checkpoints(inventory_id,source_path,identity,captured_end,state) VALUES
 ('old','prior','',0,'failed'),('current','one','',0,'complete'),('current','two','',0,'complete')`)
	pending := func() {
		t.Helper()
		got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
		if err != nil || got != (TelemetrySettleResult{}) || ownershipCount(t, db, "SELECT count(*) FROM telemetry_observations WHERE state='pending' AND observation_key='1'") != 1 {
			t.Fatalf("premature promotion: %+v err=%v", got, err)
		}
		checkI3Events(t, db, "")
	}
	for _, state := range []string{"pending", "paused", "failed", "partial"} {
		ownershipExec(t, db, "UPDATE inventory_runs SET state=? WHERE inventory_id='current'", state)
		pending()
	}
	ownershipExec(t, db, `UPDATE source_domain_checkpoints SET state='failed' WHERE source_path='one';
 UPDATE source_domain_checkpoints SET state='pending' WHERE source_path='two'`)
	pending()
	ownershipExec(t, db, "UPDATE source_domain_checkpoints SET state='complete' WHERE source_path='two'")
	added := TelemetrySettleResult{Owned: 1, Restored: 1, Changed: true}
	check := func(want TelemetrySettleResult, keys ...string) {
		t.Helper()
		got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
		if err != nil || got != want {
			t.Fatalf("boundary: %+v err=%v want %+v", got, err, want)
		}
		checkI3Events(t, db, "", keys...)
	}
	check(added, "1")
	i3Pending(t, db, "2")
	ownershipExec(t, db, `UPDATE inventory_runs SET state='update_pending' WHERE inventory_id='current'`)
	check(added, "1", "2")
	check(TelemetrySettleResult{}, "1", "2")
}

// Only an active head can block a thread. The canonical name is normalized,
// while the session and event keys in the ledger preserve the observed case.
func TestI3OwnershipUnpublishedIsolation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	_, s := originTestStore(t)
	db := s.DB
	i3Inventory(t, db)
	upper := strings.ToUpper(i3Thread)
	i3PendingFor(t, db, "1", upper)
	i3PendingFor(t, db, "2", i3Other)
	ownershipExec(t, db, `INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES('active',2,'2026-10-02T01:00:00Z',2,'pending');
 INSERT INTO domain_coverage_heads(singleton,inventory_id) VALUES(1,'active');
 INSERT INTO source_domain_checkpoints(inventory_id,source_path,identity,captured_end,state)
 VALUES ('active',?,'',0,'pending'),('active',?,'',0,'complete')`, "rollout-2026-10-01T12-13-14-"+i3Thread+".jsonl", "rollout-2026-10-01T12-13-14-"+i3Other+".jsonl")
	got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
	if err != nil || got != (TelemetrySettleResult{Owned: 1, Restored: 1, Changed: true}) || ownershipCount(t, db, "SELECT count(*) FROM telemetry_observations WHERE observation_key='1' AND state='pending'") != 1 {
		t.Fatalf("unpublished isolation: %+v err=%v", got, err)
	}
	checkI3EventsFor(t, db, i3Other, "", "2")
}

func TestI3OwnershipIdentityAndReadmission(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, s := originTestStore(t)
	db := s.DB
	i3Inventory(t, db)
	path := filepath.Join(root, "unassessed.jsonl")
	if err := os.WriteFile(path, []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// Only a known Codex transcript can leave an identity to assess.
	ownershipExec(t, db, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,thread_id,client,source_kind) VALUES(?,'i',0,0,'',NULL,'codex','transcript')`, path)
	ownershipExec(t, db, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset)
 VALUES('fact','codex','different','other','2026-10-01T01:02:01Z','gpt-5',13,7,?,0)`, path)
	// Neither an empty thread nor a rejected producer requires a source
	// lookup. An eligible historical observation does, even before admission.
	i3PendingFor(t, db, "2", "")
	i3Pending(t, db, "3")
	ownershipExec(t, db, `UPDATE telemetry_observations SET state='capture_only',reason='producer_unsupported',producer_version='' WHERE observation_key='3'`)
	if got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute); err != nil || got != (TelemetrySettleResult{}) {
		t.Fatalf("inactive observations required identity: %+v err=%v", got, err)
	}
	checkI3Events(t, db, "fact")
	i3Pending(t, db, "1")
	ownershipExec(t, db, "UPDATE telemetry_observations SET state='capture_only',reason='producer_unsupported' WHERE observation_key='1'")

	got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
	if !errors.Is(err, ErrTelemetrySourceIdentityPending) || got != (TelemetrySettleResult{}) || ownershipCount(t, db, "SELECT count(*) FROM telemetry_observations WHERE observation_key='1' AND state='capture_only' AND reason='producer_unsupported'") != 1 {
		t.Fatalf("identity unresolved: %+v err=%v", got, err)
	}
	checkI3Events(t, db, "fact")
	// A nonmatching NULL checkpoint must not inherit the other path's fact.
	ownershipExec(t, db, `UPDATE usage_source_files SET thread_id='';
 INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,thread_id,client,source_kind) VALUES('empty','i',0,0,'',NULL,'codex','transcript')`)
	got, err = s.SettleTelemetry(context.Background(), i3Now, time.Minute)
	if err != nil || got != (TelemetrySettleResult{Owned: 1, Restored: 1, Changed: true}) {
		t.Fatalf("readmission: %+v err=%v", got, err)
	}
	checkI3Events(t, db, "fact", "1")
	// A missing projection of an owned observation cannot be repaired until
	// the outstanding identity has been resolved.
	ownershipExec(t, db, `DELETE FROM usage_events WHERE event_key='otel:1';
 UPDATE usage_source_files SET thread_id=NULL WHERE path=?`, path)
	got, err = s.SettleTelemetry(context.Background(), i3Now, time.Minute)
	if !errors.Is(err, ErrTelemetrySourceIdentityPending) || got != (TelemetrySettleResult{}) || ownershipCount(t, db, "SELECT count(*) FROM usage_events WHERE event_key='otel:1'") != 0 {
		t.Fatalf("premature restore: %+v err=%v", got, err)
	}
	ownershipExec(t, db, "UPDATE usage_source_files SET thread_id='' WHERE path=?", path)
	got, err = s.SettleTelemetry(context.Background(), i3Now, time.Minute)
	if err != nil || got != (TelemetrySettleResult{Restored: 1, Changed: true}) {
		t.Fatalf("restore: %+v err=%v", got, err)
	}
	checkI3Events(t, db, "fact", "1")
}

// Pending and counted rows can coexist with a legacy incomplete row and
// terminal observations. An uncounted incomplete row is set aside; a counted
// one keeps its contribution, because missing components prove no correction
// (replacement rule 4). Earlier versions removed that usage.
func TestI3OwnershipMixedStates(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	_, s := originTestStore(t)
	db := s.DB
	i3Inventory(t, db)
	for _, key := range []string{"1", "2"} {
		i3Pending(t, db, key)
	}
	ownershipExec(t, db, "UPDATE telemetry_observations SET model='later',support_entry='second' WHERE observation_key='2'")
	check := func(want TelemetrySettleResult, keys ...string) {
		t.Helper()
		got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
		if err != nil || got != want {
			t.Fatalf("mixed states: %+v err=%v want %+v", got, err, want)
		}
		checkI3Events(t, db, "", keys...)
		if ownershipCount(t, db, `SELECT count(*) FROM telemetry_sessions t JOIN usage_sessions u USING(client,session_id)
 WHERE t.session_id=? AND t.model='later' AND t.support_entry='second' AND t.first_at=? AND t.last_at='2026-10-01T01:02:02Z' AND u.first_at=t.first_at AND u.last_at=t.last_at`, i3Thread, "2026-10-01T01:02:0"+keys[0]+"Z") != 1 {
			t.Fatal("incorrect session range, latest model or support entry")
		}
	}
	check(TelemetrySettleResult{Owned: 2, Restored: 2, Changed: true}, "1", "2")
	i3Pending(t, db, "3")
	ownershipExec(t, db, `UPDATE telemetry_observations SET input_tokens=NULL WHERE observation_key='1';
 UPDATE telemetry_observations SET output_tokens=NULL WHERE observation_key='3'`)
	for key, state := range map[string]string{"4": "conflict", "5": "invalid", "6": "unmetered", "7": "capture_only"} {
		i3Pending(t, db, key)
		ownershipExec(t, db, "UPDATE telemetry_observations SET state=?,reason='unchanged' WHERE observation_key=?", state, key)
	}
	i3PendingFor(t, db, "8", "")
	check(TelemetrySettleResult{}, "1", "2")
	check(TelemetrySettleResult{}, "1", "2")
	if ownershipCount(t, db, `SELECT count(*) FROM telemetry_observations WHERE observation_key='3' AND state='capture_only' AND reason='token_components_missing' AND metered=0 AND support_entry=''`) != 1 ||
		ownershipCount(t, db, `SELECT count(*) FROM telemetry_observations WHERE reason='unchanged' AND (observation_key,state) IN (('4','conflict'),('5','invalid'),('6','unmetered'),('7','capture_only'))`) != 4 ||
		ownershipCount(t, db, `SELECT count(*) FROM telemetry_observations WHERE observation_key='8' AND thread_id='' AND state='pending'`) != 1 {
		t.Fatal("unexpected cleanup or promotion of ineligible observations")
	}
}

// A late checkpoint without an execution takes nothing from the counted
// observation, whether or not an unrelated identity is pending. The
// independent observation waits and is promoted only on retry.
func TestI3OwnershipLateEvidenceWhilePending(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, s := originTestStore(t)
	db := s.DB
	i3Inventory(t, db)
	upper := strings.ToUpper(i3Thread)
	i3PendingFor(t, db, "1", upper)
	got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
	if err != nil || got != (TelemetrySettleResult{Owned: 1, Restored: 1, Changed: true}) {
		t.Fatalf("first: %+v err=%v", got, err)
	}
	// The usage is stored under the canonical spelling of the thread.
	checkI3EventsFor(t, db, i3Thread, "", "1")
	i3PendingFor(t, db, "2", i3Other)
	path := filepath.Join(root, "unassessed.jsonl")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	ownershipExec(t, db, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,thread_id,client,source_kind) VALUES('late','i',0,0,'',?,'codex','transcript')`, i3Thread)
	ownershipExec(t, db, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset)
 VALUES('orphan','codex','other','other','2026-10-01T01:02:01Z','gpt-5',10,1,?,0)`, path)
	if ownershipCount(t, db, "SELECT count(*) FROM usage_events WHERE event_key='orphan' AND source_path=?", path) != 1 {
		t.Fatal("orphan fact missing")
	}
	got, err = s.SettleTelemetry(context.Background(), i3Now, time.Minute)
	if !errors.Is(err, ErrTelemetrySourceIdentityPending) || got != (TelemetrySettleResult{}) ||
		ownershipCount(t, db, "SELECT count(*) FROM telemetry_observations WHERE observation_key='2' AND state='pending'") != 1 ||
		ownershipCount(t, db, "SELECT count(*) FROM telemetry_sessions t JOIN usage_sessions u USING(client,session_id) WHERE t.session_id=?", i3Thread) != 1 {
		t.Fatalf("pending transition: %+v err=%v", got, err)
	}
	checkI3EventsFor(t, db, i3Thread, "orphan", "1")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	got, err = s.SettleTelemetry(context.Background(), i3Now, time.Minute)
	if err != nil || got != (TelemetrySettleResult{Owned: 1, Restored: 1, Changed: true}) {
		t.Fatalf("retry: %+v err=%v", got, err)
	}
	checkI3Ledger(t, db, []string{"orphan"}, map[string]string{"1": i3Thread, "2": i3Other})
}

// Neither an unrelated client nor the other Codex thread may acquire or
// lose this execution. A rollout fact that may be the counted observation is
// held for proof instead of replacing it or being counted beside it
// (replacement rule 4), and a later observation of the thread still counts.
func TestI3OwnershipSessionIsolation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	_, s := originTestStore(t)
	db := s.DB
	i3Inventory(t, db)
	i3Pending(t, db, "1")
	i3PendingFor(t, db, "2", i3Other)
	ownershipExec(t, db, "UPDATE telemetry_observations SET model='second',support_entry='support-b' WHERE observation_key='2'")
	settle := func(want TelemetrySettleResult) {
		t.Helper()
		got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
		if err != nil || got != want {
			t.Fatalf("session isolation: %+v err=%v want %+v", got, err, want)
		}
	}
	settle(TelemetrySettleResult{Owned: 2, Restored: 2, Changed: true})
	const insert = `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,cache_write_tokens,source_path,source_offset)
 VALUES(?,?,?,'1','2026-10-01T01:02:01Z','gpt-5',13,3,7,2,?,0)`
	ownershipExec(t, db, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,thread_id,client,source_kind) VALUES ('claude','i',0,0,'',?,'claude','transcript')`, i3Thread)
	ownershipExec(t, db, insert, "claude", "claude", i3Thread, "claude")
	settle(TelemetrySettleResult{})
	check := func(keys string, links int) {
		t.Helper()
		var got string
		err := db.QueryRow(`SELECT group_concat(event_key,',') FROM (SELECT event_key FROM usage_events ORDER BY event_key)`).Scan(&got)
		if err != nil || got != keys || ownershipCount(t, db, `SELECT count(*) FROM usage_events WHERE input_tokens=13 AND cached_input_tokens=3 AND output_tokens=7 AND cache_read_tokens=0 AND cache_creation_tokens=0 AND cache_write_tokens=2 AND cache_write_5m_tokens=0 AND cache_write_1h_tokens=0`) != 3 {
			t.Fatalf("events=%q want %q err=%v", got, keys, err)
		}
		if ownershipCount(t, db, "SELECT count(*) FROM usage_sessions WHERE client='codex'") != 2 ||
			ownershipCount(t, db, "SELECT count(*) FROM telemetry_contributions") != links || ownershipCount(t, db, "SELECT count(*) FROM telemetry_sessions") != links ||
			ownershipCount(t, db, `SELECT count(*) FROM telemetry_contributions c JOIN telemetry_observations o USING(observation_key) JOIN usage_events e USING(event_key)
 JOIN telemetry_sessions t ON t.session_id=e.session_id AND t.client=e.client JOIN usage_sessions u USING(client,session_id)
 WHERE e.client='codex' AND o.state='otel_owned' AND e.session_id=o.thread_id AND c.event_key='otel:'||o.observation_key
 AND t.model=e.model AND t.support_entry=o.support_entry AND t.first_at=e.event_at AND t.last_at=e.event_at AND u.first_at=e.event_at AND u.last_at=e.event_at`) != links {
			t.Fatal("session or contribution crossed thread boundary")
		}
	}
	check("claude,otel:1,otel:2", 2)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	batch, err := BeginRolloutSettlement(context.Background(), tx, i3Thread)
	if err != nil {
		t.Fatal(err)
	}
	admit, previous, err := batch.Admit(context.Background(), tx, RolloutExecution{Thread: i3Thread, Source: "a", EventKey: "a", Offset: 5, Family: "f",
		UsageEvidenceVector: UsageEvidenceVector{Session: i3Thread, Model: "gpt-5", EventAt: "2026-10-01T01:02:01Z", Input: 13, CachedInput: 3, Output: 7, Write: 2}})
	if err != nil || admit || previous != "" {
		t.Fatalf("unproved execution: admitted=%t previous=%q err=%v", admit, previous, err)
	}
	if err := batch.Finalize(context.Background(), tx, i3Now); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	check("claude,otel:1,otel:2", 2)
	if ownershipCount(t, db, `SELECT count(*) FROM usage_correction_evidence WHERE client='codex' AND kind='pending' AND thread_id=? AND candidate_key='a' AND old_keys='["otel:1"]'`, i3Thread) != 1 {
		t.Fatal("unproved execution is not held for the observation it may repeat")
	}
	i3Pending(t, db, "3")
	// The later observation moves the end of its own thread only, and a repeated
	// settlement leaves every row as it is.
	for _, want := range []TelemetrySettleResult{{Owned: 1, Restored: 1, Changed: true}, {}} {
		settle(want)
		checkI3Ledger(t, db, []string{"claude"}, map[string]string{"1": i3Thread, "2": i3Other, "3": i3Thread})
		checkI3Sessions(t, db, []string{
			"codex " + i3Thread + " codex-otel-background gpt-5 2026-10-01T01:02:01Z 2026-10-01T01:02:03Z ",
			"codex " + i3Other + " codex-otel-background second 2026-10-01T01:02:02Z 2026-10-01T01:02:02Z support-b",
		}, []string{
			"codex " + i3Thread + " 2026-10-01T01:02:01Z 2026-10-01T01:02:03Z",
			"codex " + i3Other + " 2026-10-01T01:02:02Z 2026-10-01T01:02:02Z",
		})
	}
}

// TestI3Assembly* fixtures. Every expectation is written from the inputs and
// the pairing rule of the versioned-client-adapters replacement criteria; none
// is read back through a production projection.
const i3aAt = "2026-10-01T01:02:03Z"

func i3aThread(n int) string { return fmt.Sprintf("019a1234-abcd-7000-8000-%012d", 100+n) }

func i3aNativeKey(response, thread string) string {
	return fmt.Sprintf("codex:response:%x:execution:%s", sha256.Sum256([]byte(response)), thread)
}

// i3aObserve stores one admitted, pending OTel observation of 13/3/7/2.
func i3aObserve(t *testing.T, db *sql.DB, key, thread, response string) {
	t.Helper()
	ownershipExec(t, db, `INSERT INTO telemetry_observations(observation_key,source,producer,producer_version,originator,event_name,event_kind,transport,record_at,observed_at,received_at,model,response_id,request_id,attempt_id,thread_id,source_class,input_tokens,cached_tokens,output_tokens,cache_write_tokens,metered,support_entry,state,reason)
 VALUES(?,'import','codex_exec','0.169.0','codex_exec','codex.sse_event','response.completed','sse',?,'',?,'gpt-5',?,'','',?,'',13,3,7,2,1,'s','pending','ownership_not_settled')`, key, i3aAt, i3aAt, response, thread)
}

// i3aEvent stores a counted fact with input/3/7/2 in the eight token columns.
func i3aEvent(t *testing.T, db *sql.DB, key, client, session, path string, input int) {
	t.Helper()
	ownershipExec(t, db, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,cache_write_tokens,source_path,source_offset)
 VALUES(?,?,?,?,?,'gpt-5',?,3,7,2,?,5)`, key, client, session, key, i3aAt, input, path)
}

// i3aNative stores a measured rollout execution of thread at path.
func i3aNative(t *testing.T, db *sql.DB, path, session, response, thread string, input int) string {
	t.Helper()
	key := i3aNativeKey(response, thread)
	i3aEvent(t, db, key, "codex", session, path, input)
	i3NativeFacts(t, db, key, path, thread, "execution", 1)
	return key
}

type i3aRow struct {
	client, session string
	tokens          [8]int
}

// i3aMeter is 13/3/7/2 in the column order input, cached_input, output,
// cache_read, cache_creation, cache_write, cache_write_5m, cache_write_1h.
var i3aMeter = [8]int{13, 3, 7, 0, 0, 2, 0, 0}

type i3aEvidenceCase struct {
	name            string
	n               int
	setup           func(t *testing.T, db *sql.DB, root string, thread string) map[string]i3aRow
	state, reason   string
	pendingEvidence int
}

func i3aEvidenceCases() []i3aEvidenceCase {
	src := func(t *testing.T, db *sql.DB, path string, session, thread, client any) {
		ownershipExec(t, db, i3SourceRow, path, session, thread, client, "transcript")
	}
	owned, jsonl := "otel_owned", "jsonl_owned"
	return []i3aEvidenceCase{
		{"knownRollout", 1, func(t *testing.T, db *sql.DB, root, thread string) map[string]i3aRow {
			path := filepath.Join(root, "s1.jsonl")
			src(t, db, path, "parent1", thread, "codex")
			return map[string]i3aRow{i3aNative(t, db, path, "parent1", "r1", thread, 13): {"codex", "parent1", i3aMeter}}
		}, jsonl, "jsonl_equivalent_execution", 0},
		{"upperCaseSavedThread", 2, func(t *testing.T, db *sql.DB, root, thread string) map[string]i3aRow {
			path := filepath.Join(root, "s2.jsonl")
			src(t, db, path, "parent2", strings.ToUpper(thread), "codex")
			return map[string]i3aRow{i3aNative(t, db, path, "parent2", "r2", thread, 13): {"codex", "parent2", i3aMeter}}
		}, jsonl, "jsonl_equivalent_execution", 0},
		// Synthetic boundary, not an upgrade expectation: an unknown row is
		// never evidence, so both facts count. The source row migration fills
		// the client of every row with consistent Codex facts first; see
		// migrationBackfill for the upgraded form of the same input.
		{"unknownLegacyRow", 3, func(t *testing.T, db *sql.DB, root, thread string) map[string]i3aRow {
			path := filepath.Join(root, "s3.jsonl")
			src(t, db, path, "parent3", thread, nil)
			return map[string]i3aRow{i3aNative(t, db, path, "parent3", "r3", thread, 13): {"codex", "parent3", i3aMeter}}
		}, owned, "no_jsonl_evidence", 0},
		{"otherClientSameID", 4, func(t *testing.T, db *sql.DB, root, thread string) map[string]i3aRow {
			path := filepath.Join(root, "s4.jsonl")
			src(t, db, path, thread, thread, "claude")
			i3aEvent(t, db, "claude:r4", "claude", thread, path, 13)
			return map[string]i3aRow{"claude:r4": {"claude", thread, i3aMeter}}
		}, owned, "no_jsonl_evidence", 0},
		{"nullThreadMetadataOnly", 5, func(t *testing.T, db *sql.DB, root, thread string) map[string]i3aRow {
			src(t, db, filepath.Join(root, "s5.jsonl"), thread, nil, "codex")
			return nil
		}, owned, "no_jsonl_evidence", 0},
		{"emptyThread", 6, func(t *testing.T, db *sql.DB, root, thread string) map[string]i3aRow {
			path := filepath.Join(root, "s6.jsonl")
			src(t, db, path, thread, "", "codex")
			i3aEvent(t, db, "legacy6", "codex", thread, path, 13)
			return map[string]i3aRow{"legacy6": {"codex", thread, i3aMeter}}
		}, owned, "no_jsonl_evidence", 0},
		{"lowercaseOTelOnly", 7, func(t *testing.T, db *sql.DB, root, thread string) map[string]i3aRow {
			i3aEvent(t, db, "otel:foreign7", "codex", thread, "otel:foreign7", 13)
			return map[string]i3aRow{"otel:foreign7": {"codex", thread, i3aMeter}}
		}, owned, "no_jsonl_evidence", 0},
		{"canonicalStoredThread", 8, func(t *testing.T, db *sql.DB, root, thread string) map[string]i3aRow {
			path := filepath.Join(root, "gone8.jsonl")
			return map[string]i3aRow{i3aNative(t, db, path, "parent8", "r8", thread, 13): {"codex", "parent8", i3aMeter}}
		}, jsonl, "jsonl_equivalent_execution", 0},
		{"orphanDetachedEvent", 9, func(t *testing.T, db *sql.DB, root, thread string) map[string]i3aRow {
			path := filepath.Join(root, "gone9.jsonl")
			i3aEvent(t, db, "legacy9", "codex", "parent9", path, 13)
			ownershipExec(t, db, i3Detached, "legacy9", thread, path)
			return map[string]i3aRow{"legacy9": {"codex", "parent9", i3aMeter}}
		}, "pending", "ownership_not_settled", 1},
		{"mixedDuplicateKeys", 10, func(t *testing.T, db *sql.DB, root, thread string) map[string]i3aRow {
			a, b, c := filepath.Join(root, "s10a.jsonl"), filepath.Join(root, "s10b.jsonl"), filepath.Join(root, "s10c.jsonl")
			src(t, db, a, "parent10", thread, "codex")
			src(t, db, b, thread, thread, "claude")
			src(t, db, c, thread, "", "codex")
			i3aEvent(t, db, "claude:r10", "claude", thread, b, 13)
			i3aEvent(t, db, "legacy10", "codex", thread, c, 13)
			return map[string]i3aRow{
				i3aNative(t, db, a, "parent10", "r10", thread, 13): {"codex", "parent10", i3aMeter},
				"claude:r10": {"claude", thread, i3aMeter}, "legacy10": {"codex", thread, i3aMeter},
			}
		}, jsonl, "jsonl_equivalent_execution", 0},
		{"otherResponse", 11, func(t *testing.T, db *sql.DB, root, thread string) map[string]i3aRow {
			path := filepath.Join(root, "s11.jsonl")
			src(t, db, path, "parent11", thread, "codex")
			return map[string]i3aRow{i3aNative(t, db, path, "parent11", "r11-other", thread, 13): {"codex", "parent11", i3aMeter}}
		}, owned, "no_jsonl_evidence", 0},
		{"sameResponseOtherCount", 12, func(t *testing.T, db *sql.DB, root, thread string) map[string]i3aRow {
			path := filepath.Join(root, "s12.jsonl")
			src(t, db, path, "parent12", thread, "codex")
			return map[string]i3aRow{i3aNative(t, db, path, "parent12", "r12", thread, 12): {"codex", "parent12", [8]int{12, 3, 7, 0, 0, 2, 0, 0}}}
		}, "pending", "ownership_not_settled", 1},
		{"unpublishedRollout", 13, func(t *testing.T, db *sql.DB, root, thread string) map[string]i3aRow {
			ownershipExec(t, db, `INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES('active',2,'2026-10-02T01:00:00Z',1,'pending')
 ON CONFLICT(inventory_id) DO NOTHING`)
			ownershipExec(t, db, `INSERT INTO domain_coverage_heads(singleton,inventory_id) VALUES(1,'active') ON CONFLICT DO NOTHING`)
			ownershipExec(t, db, `INSERT INTO source_domain_checkpoints(inventory_id,source_path,identity,captured_end,state) VALUES('active',?,'',0,'pending')`,
				filepath.Join(root, "rollout-2026-10-01T12-13-14-"+thread+".jsonl"))
			return nil
		}, "pending", "ownership_not_settled", 0},
		{"independentBesideMetadataGap", 14, func(t *testing.T, db *sql.DB, root, thread string) map[string]i3aRow {
			src(t, db, filepath.Join(root, "rollout-2026-10-01T12-13-14-"+thread+".jsonl"), nil, nil, "codex")
			return nil
		}, owned, "no_jsonl_evidence", 0},
		// unknownLegacyRow's input after the source row migration's backfill:
		// the row's only facts are Codex, so it becomes a known transcript and
		// the response counts once.
		{"migrationBackfill", 15, func(t *testing.T, db *sql.DB, root, thread string) map[string]i3aRow {
			path := filepath.Join(root, "s15.jsonl")
			src(t, db, path, "parent15", thread, nil)
			key := i3aNative(t, db, path, "parent15", "r15", thread, 13)
			tx, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if err := backfillSourceRowIdentity(context.Background(), tx); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			if n := ownershipCount(t, db, `SELECT count(*) FROM usage_source_files WHERE path=? AND client='codex' AND source_kind='transcript'`, path); n != 1 {
				t.Fatalf("backfill left the row unknown")
			}
			return map[string]i3aRow{key: {"codex", "parent15", i3aMeter}}
		}, jsonl, "jsonl_equivalent_execution", 0},
	}
}

// TestI3AssemblyEvidence settles each candidate identity once alone and once
// in one shared ledger, where one pass resolves every thread through the same
// transaction view. Only a known Codex rollout, a stored execution thread, or
// detached evidence of the thread holds an observation back.
func TestI3AssemblyEvidence(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	run := func(t *testing.T, cases []i3aEvidenceCase) {
		root, s := originTestStore(t)
		db := s.DB
		i3Inventory(t, db)
		events := map[string]i3aRow{}
		var want TelemetrySettleResult
		for _, c := range cases {
			thread := i3aThread(c.n)
			key := fmt.Sprintf("a%d", c.n)
			i3aObserve(t, db, key, thread, fmt.Sprintf("r%d", c.n))
			for k, row := range c.setup(t, db, root, thread) {
				events[k] = row
			}
			if c.state == "otel_owned" {
				events["otel:"+key] = i3aRow{"codex", thread, i3aMeter}
				want.Owned++
				want.Restored++
				want.Changed = true
			}
		}
		for pass, expected := range []TelemetrySettleResult{want, {}} {
			got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
			if err != nil || got != expected {
				t.Fatalf("pass %d: settle=%+v err=%v want %+v", pass, got, err, expected)
			}
			i3aCheckEvents(t, db, events)
			for _, c := range cases {
				thread, key := i3aThread(c.n), fmt.Sprintf("a%d", c.n)
				if n := ownershipCount(t, db, `SELECT count(*) FROM telemetry_observations WHERE observation_key=? AND thread_id=? AND state=? AND reason=?`, key, thread, c.state, c.reason); n != 1 {
					t.Fatalf("%s: observation is not %s/%s", c.name, c.state, c.reason)
				}
				links, markers := 0, 0
				if c.state == "otel_owned" {
					links, markers = 1, 1
				}
				if c.name == "otherResponse" {
					// The transcript of the thread has a request of its own, so
					// this is not a session only telemetry knows.
					markers = 0
				}
				if n := ownershipCount(t, db, `SELECT count(*) FROM telemetry_contributions WHERE observation_key=? AND event_key=?`, key, "otel:"+key); n != links {
					t.Fatalf("%s: links=%d want %d", c.name, n, links)
				}
				if n := ownershipCount(t, db, `SELECT count(*) FROM telemetry_sessions WHERE client='codex' AND session_id=? AND source_kind='codex-otel-background'`, thread); n != markers {
					t.Fatalf("%s: markers=%d want %d", c.name, n, markers)
				}
				if n := ownershipCount(t, db, `SELECT count(*) FROM usage_correction_evidence WHERE client='codex' AND kind='pending' AND thread_id=? AND candidate_key=?`, thread, "otel:"+key); n != c.pendingEvidence {
					t.Fatalf("%s: pending evidence=%d want %d", c.name, n, c.pendingEvidence)
				}
			}
			if n := ownershipCount(t, db, `SELECT count(*) FROM usage_correction_evidence WHERE kind<>'detached'`); n != i3aPendingTotal(cases) {
				t.Fatalf("correction evidence rows=%d", n)
			}
		}
	}
	cases := i3aEvidenceCases()
	var shared []i3aEvidenceCase
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { run(t, []i3aEvidenceCase{c}) })
		// The backfill rewrites every row, so it stays out of the shared ledger
		// that keeps an unknown row.
		if c.name != "migrationBackfill" {
			shared = append(shared, c)
		}
	}
	t.Run("sharedLedger", func(t *testing.T) { run(t, shared) })
}

func i3aPendingTotal(cases []i3aEvidenceCase) int {
	n := 0
	for _, c := range cases {
		n += c.pendingEvidence
	}
	return n
}

// i3aCheckEvents compares the whole event table and each session's eight
// token columns with the fixture's own rows.
func i3aCheckEvents(t *testing.T, db *sql.DB, want map[string]i3aRow) {
	t.Helper()
	rows, err := db.Query(`SELECT event_key,client,session_id,input_tokens,cached_input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,cache_write_tokens,cache_write_5m_tokens,cache_write_1h_tokens FROM usage_events`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]i3aRow{}
	sessions := map[[2]string][8]int{}
	for rows.Next() {
		var key string
		var row i3aRow
		v := &row.tokens
		if err := rows.Scan(&key, &row.client, &row.session, &v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &v[6], &v[7]); err != nil {
			t.Fatal(err)
		}
		got[key] = row
		sum := sessions[[2]string{row.client, row.session}]
		for i := range sum {
			sum[i] += v[i]
		}
		sessions[[2]string{row.client, row.session}] = sum
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	wantSessions := map[[2]string][8]int{}
	for _, row := range want {
		sum := wantSessions[[2]string{row.client, row.session}]
		for i := range sum {
			sum[i] += row.tokens[i]
		}
		wantSessions[[2]string{row.client, row.session}] = sum
	}
	if len(got) != len(want) || len(sessions) != len(wantSessions) {
		t.Fatalf("events:\n%v\nwant:\n%v", got, want)
	}
	for key, row := range want {
		if got[key] != row {
			t.Fatalf("event %q = %+v want %+v", key, got[key], row)
		}
	}
	for session, sum := range wantSessions {
		if sessions[session] != sum {
			t.Fatalf("session %v tokens=%v want %v", session, sessions[session], sum)
		}
	}
}
