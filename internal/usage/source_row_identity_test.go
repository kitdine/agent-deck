package usage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
)

func TestSourceRowDiscoveryLabelsUnchangedCheckpointWithoutOpeningBody(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := openIdentityService(t, filepath.Join(root, "nested", "test"))
	path := filepath.Join(s.Home, ".claude", "projects", "fixture", "empty.jsonl")
	writeSource(t, path, "")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	identityExec(t, s, `UPDATE usage_source_files SET client=NULL,source_kind='' WHERE path=?`, path)
	var opens atomic.Int64
	s.Open = func(path string) (SourceFile, error) {
		opens.Add(1)
		return os.Open(path)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := opens.Load(); got != 0 {
		t.Fatalf("identity backfill opened %d sources", got)
	}
	if got := identityCount(t, s, `SELECT count(*) FROM usage_source_files WHERE path=? AND client='claude'
	  AND source_kind='transcript' AND format_id='' AND adapter_cursor=''`, path); got != 1 {
		t.Fatal("verified discovery did not label the legacy source")
	}

	// The discovery record carries the client even when the native scan root
	// itself cannot be opened and has no transcript below it.
	for _, item := range []struct{ client, root string }{{"codex", ".codex/sessions"}, {"claude", ".claude/projects"}} {
		entry := inventoryEntry(ingest.Source{Path: filepath.Join(s.Home, item.root), Client: item.client, ReadError: os.ErrPermission})
		if key := entry.sourceKey(); key.Client != sourceid.Client(item.client) || key.Kind != sourceid.Transcript {
			t.Fatalf("root-level failure lost discovery identity: %+v", key)
		}
	}
}

func TestSourceRowTelemetryTakeoverMatchesOneResponseAndKeepsLedgerAcrossRemoval(t *testing.T) {
	s := identityService(t)
	ctx := t.Context()
	identityInventory(t, s)
	identityObservation(t, s, "a", strings.ToUpper(childThread))
	identityObservation(t, s, "b", childThread)
	identityExec(t, s, `UPDATE telemetry_observations SET
	  response_id=CASE observation_key WHEN 'a' THEN 'response-a' ELSE 'response-b' END,
	  input_tokens=CASE observation_key WHEN 'a' THEN 6 ELSE 4 END,output_tokens=0,
	  record_at='2026-11-12T01:00:00Z',received_at='2026-10-01T01:00:01Z'`)
	if got, err := identitySettle(s); err != nil || got.Owned != 2 {
		t.Fatalf("seed settlement: %+v %v", got, err)
	}
	path := treePath(s, "execution")
	a := treeTokens(6, 0, 0)
	writeSource(t, path, treeMeta(t, childThread, childThread, nil), treeContext(t, "turn-a", "", "gpt-5"),
		treeUsage(t, childThread, childThread, "turn-a", "", "response-a", "gpt-5", a, a))
	identityExec(t, s, `CREATE TRIGGER refuse_takeover BEFORE INSERT ON usage_correction_evidence
	  WHEN NEW.kind='alias' BEGIN SELECT RAISE(ABORT,'interrupt takeover'); END`)
	if _, err := s.Scan(ctx); err == nil {
		t.Fatal("takeover ignored its mapping failure")
	}
	if n := identityCount(t, s, `SELECT count(*) FROM telemetry_contributions`); n != 2 {
		t.Fatalf("failed takeover left %d contributions, want two", n)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE source_path=?`, path); n != 0 {
		t.Fatal("failed takeover committed its new owner")
	}
	identityExec(t, s, "DROP TRIGGER refuse_takeover")
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	check := func(query string, want int) {
		t.Helper()
		if got := identityCount(t, s, query); got != want {
			t.Fatalf("%s = %d, want %d", query, got, want)
		}
	}
	check(`SELECT COALESCE(sum(input_tokens),0) FROM usage_events`, 10)
	check(`SELECT count(*) FROM telemetry_contributions WHERE observation_key='b'`, 1)
	check(`SELECT count(*) FROM telemetry_observations WHERE observation_key='a' AND state='jsonl_owned' AND reason='jsonl_equivalent_execution'`, 1)
	check(`SELECT count(*) FROM usage_correction_evidence WHERE kind='alias' AND evidence_key='otel:a'`, 1)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := identitySettle(s); err != nil {
		t.Fatal(err)
	}
	check(`SELECT COALESCE(sum(input_tokens),0) FROM usage_events`, 10)
}

func TestSourceRowTelemetryIndependentLocalContinuationKeepsUnprovenPriorUsage(t *testing.T) {
	for _, tc := range []struct {
		name                                                           string
		known, sameSecond, imported, brokenSpan, native, clockConflict bool
		filename                                                       string
		first, appended                                                int
	}{
		{"local", true, false, false, false, false, false, "", 14, 17},
		{"same_second", true, true, false, false, false, false, "", 10, 13},
		{"without_start", false, false, false, false, false, false, "", 10, 13},
		{"imported_observation", true, false, true, false, false, false, "", 10, 10},
		{"unproved_cumulative_span", true, false, false, true, false, false, "", 10, 13},
		{"timebase_conflict", true, false, false, false, false, true, "", 10, 10},
		{"copy_without_local_identity", true, false, false, false, false, false, "copied", 10, 10},
		{"copy_thread_mismatch", true, false, false, false, false, false, "rollout-2026-10-01T00-00-00-" + otherThread, 10, 10},
		// A response is compared by its counts, so the start of its execution
		// does not matter. The telemetry stands for A or gives way to it.
		{"native_local", true, false, false, false, true, false, "", 14, 17},
		{"native_same_second", true, true, false, false, true, false, "", 14, 17},
		{"native_timebase_conflict", true, false, false, false, true, true, "", 14, 17},
		{"native_copy_without_local_identity", true, false, false, false, true, false, "copied", 14, 17},
		{"native_copy_thread_mismatch", true, false, false, false, true, false, "rollout-2026-10-01T00-00-00-" + otherThread, 14, 17},
		{"native_imported_observation", true, false, true, false, true, false, "", 10, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identityService(t)
			ctx := t.Context()
			identityInventory(t, s)
			identityObservation(t, s, "a", childThread)
			kind := "receiver"
			if tc.imported {
				kind = "import"
			}
			recordAt := ""
			if tc.clockConflict {
				recordAt = "2026-10-01T00:00:07Z"
			}
			identityExec(t, s, `UPDATE telemetry_observations SET source=?,input_tokens=10,output_tokens=0,
			  record_at=?,received_at='2026-10-01T00:00:05.500Z'`, kind, recordAt)
			if got, err := identitySettle(s); err != nil || got.Owned != 1 {
				t.Fatalf("seed: %+v %v", got, err)
			}
			path := treePath(s, "rollout-2026-10-01T00-00-00-"+childThread)
			if tc.filename != "" {
				path = treePath(s, tc.filename)
			}
			turn := func(id string, second, count int, start bool) []string {
				at := fmt.Sprintf("2026-10-01T00:00:%02dZ", second)
				var out []string
				if start {
					when, err := time.Parse(time.RFC3339Nano, at)
					if err != nil {
						t.Fatal(err)
					}
					out = append(out, treeJSON(t, at, "event_msg", map[string]any{"type": "task_started", "turn_id": id, "started_at": when.Unix()}))
				}
				out = append(out, treeJSON(t, at, "turn_context", map[string]any{"turn_id": id, "model": "gpt-5"}))
				if tc.native {
					return append(out, treeJSON(t, at, "token_usage_record", map[string]any{
						"thread_id": childThread, "session_id": childThread, "turn_id": id,
						"response_id": "resp-" + id, "model": "gpt-5", "usage": treeTokens(int64(count), 0, 0),
					}))
				}
				info := map[string]any{"last_token_usage": map[string]int{"input_tokens": count, "output_tokens": 0}}
				if tc.brokenSpan {
					total := map[string]int{"A": 10, "B": 24, "C": 27}[id]
					info["total_token_usage"] = map[string]int{"input_tokens": total, "output_tokens": 0}
				}
				out = append(out, treeJSON(t, at, "event_msg", map[string]any{"type": "token_count", "info": info}))
				return out
			}
			bAt := 6
			if tc.sameSecond {
				bAt = 5
			}
			body := []string{treeMeta(t, childThread, childThread, nil)}
			body = append(body, turn("A", 1, 10, true)...)
			body = append(body, turn("B", bAt, 4, tc.known)...)
			writeSource(t, path, body...)
			check := func(want int) {
				t.Helper()
				if _, err := s.Scan(ctx); err != nil {
					t.Fatal(err)
				}
				if got := identityCount(t, s, `SELECT sum(input_tokens) FROM usage_events`); got != want {
					t.Fatalf("counted input = %d, want %d", got, want)
				}
				per := identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'`)
				if tc.native && !tc.imported {
					if per != 0 {
						t.Fatalf("%d responses wait although their counts decide them", per)
					}
				} else if per == 0 {
					t.Fatal("uncertain A was not retained separately")
				}
			}
			check(tc.first)
			next := turn("C", 12, 3, true)
			appendSource(t, path, next[:2]...)
			check(tc.first)
			appendSource(t, path, next[2:]...)
			check(tc.appended)
			check(tc.appended)
		})
	}
}

func TestSourceRowTelemetrySameResponseWithDifferentVectorOrDateStaysPending(t *testing.T) {
	for _, tc := range []struct {
		name, model, day string
		input            int64
	}{
		{"vector", "gpt-5", "2026-11-12", 12},
		{"model", "gpt-6", "2026-11-12", 10},
		{"date", "gpt-5", "2026-11-11", 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identityService(t)
			identityInventory(t, s)
			identityObservation(t, s, "a", childThread)
			identityExec(t, s, `UPDATE telemetry_observations SET response_id='response-a',
			  input_tokens=10,output_tokens=0,record_at=?,received_at='2026-10-01T00:00:00Z'`, tc.day+"T00:00:00Z")
			if result, err := identitySettle(s); err != nil || result.Owned != 1 {
				t.Fatalf("seed: %+v %v", result, err)
			}
			path := treePath(s, "ambiguous")
			vector := treeTokens(tc.input, 0, 0)
			writeSource(t, path, treeMeta(t, childThread, childThread, nil), treeContext(t, "a", "", tc.model),
				treeUsage(t, childThread, childThread, "a", "", "response-a", tc.model, vector, vector))
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			for query, want := range map[string]int{
				`SELECT sum(input_tokens) FROM usage_events`:                             10,
				`SELECT count(*) FROM telemetry_contributions WHERE observation_key='a'`: 1,
				`SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'`:    1,
				`SELECT count(*) FROM usage_correction_evidence WHERE kind='alias'`:      0,
			} {
				if got := identityCount(t, s, query); got != want {
					t.Fatalf("%s = %d, want %d", query, got, want)
				}
			}
		})
	}
}

func TestSourceRowTelemetryOwnershipRequiresMeasuredCodexTranscriptOfExecutionThread(t *testing.T) {
	for _, tc := range []struct {
		name, rowClient, kind, eventClient, eventThread, scope string
		input                                                  int
		unmeasured, wantSuppressed                             bool
	}{
		{"measured_execution_billed_to_parent", "codex", "transcript", "codex", childThread, "execution", 6, false, true},
		{"claude_source", "claude", "transcript", "codex", childThread, "execution", 6, false, false},
		{"unknown_source", "", "transcript", "codex", childThread, "execution", 6, false, false},
		{"logical_source", "codex", "db-session", "codex", childThread, "execution", 6, false, false},
		{"other_client_event", "codex", "transcript", "claude", childThread, "execution", 6, false, false},
		{"guardian", "codex", "transcript", "codex", childThread, "guardian", 6, false, false},
		{"positive_unmeasured", "codex", "transcript", "codex", childThread, "execution", 6, true, false},
		{"zero", "codex", "transcript", "codex", childThread, "execution", 0, false, false},
		{"different_execution", "codex", "transcript", "codex", otherThread, "execution", 6, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identityService(t)
			identityInventory(t, s)
			path := "/fixture/.codex/sessions/rollout-2026-10-01T00-00-00-" + childThread + ".jsonl"
			identityExec(t, s, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,thread_id,client,source_kind)
			  VALUES(?,'id',1,1,'','parent',?,NULLIF(?,''),?)`, path, tc.eventThread, tc.rowClient, tc.kind)
			identityExec(t, s, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
			  VALUES('codex:response:abc:execution:child',?,'parent','turn','2026-10-01T00:00:00Z','gpt-5',?,?,0)`,
				tc.eventClient, tc.input, path)
			identityExec(t, s, `INSERT INTO usage_request_facts(event_key,facts_json)
			  VALUES('codex:response:abc:execution:child',json_object('codex_rollout',json_object('scope',?,'measured',?)))`, tc.scope, !tc.unmeasured)
			identityObservation(t, s, "observed", childThread)
			if _, err := identitySettle(s); err != nil {
				t.Fatal(err)
			}
			var state, reason string
			if err := s.Store.DB.QueryRow(`SELECT state,reason FROM telemetry_observations WHERE observation_key='observed'`).Scan(&state, &reason); err != nil {
				t.Fatal(err)
			}
			if tc.wantSuppressed {
				if state != "jsonl_owned" || reason != "jsonl_overlap_suppressed" {
					t.Fatalf("measured child did not suppress observation: %s/%s", state, reason)
				}
			} else if state != "otel_owned" {
				t.Fatalf("unproved overlap prevented usage from settling: %s/%s", state, reason)
			}
		})
	}
}

func TestSourceRowTelemetrySuppressedObservationStaysTerminalThroughAppendAndReopen(t *testing.T) {
	for _, native := range []bool{false, true} {
		t.Run(fmt.Sprintf("native=%t", native), func(t *testing.T) {
			root := t.TempDir()
			s := openIdentityService(t, root)
			ctx := t.Context()
			path := treePath(s, "jsonl-first")
			turn := func(minute, input int, id string) string {
				if !native {
					return rolloutUsage(childThread, minute, input, id)
				}
				return treeContext(t, id, id, "gpt-5") + "\n" +
					treeUsage(t, childThread, childThread, id, id, "resp-"+id, "gpt-5", treeTokens(int64(input), 0, 0), nil) + "\n"
			}
			body := rolloutMeta(childThread) + turn(1, 10, "a") + turn(2, 4, "b")
			writeRolloutBytes(t, path, []byte(body))
			if _, err := s.Scan(ctx); err != nil {
				t.Fatal(err)
			}
			identityInventory(t, s)
			identityObservation(t, s, "a", childThread)
			if _, err := identitySettle(s); err != nil {
				t.Fatal(err)
			}
			if got := identityCount(t, s, `SELECT count(*) FROM telemetry_observations
			  WHERE observation_key='a' AND state='jsonl_owned' AND reason='jsonl_overlap_suppressed'`); got != 1 {
				t.Fatal("OTel observation was not terminally suppressed")
			}
			if err := s.Store.Close(); err != nil {
				t.Fatal(err)
			}
			s = openIdentityService(t, root)
			f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			_, writeErr := f.WriteString(turn(3, 3, "c"))
			if closeErr := f.Close(); writeErr != nil || closeErr != nil {
				t.Fatalf("append: %v, %v", writeErr, closeErr)
			}
			for range 2 {
				if _, err := s.Scan(ctx); err != nil {
					t.Fatal(err)
				}
				if _, err := identitySettle(s); err != nil {
					t.Fatal(err)
				}
				if got := identityCount(t, s, `SELECT sum(input_tokens) FROM usage_events`); got != 17 {
					t.Fatalf("reopened count %d, want 17", got)
				}
				for _, table := range []string{"telemetry_contributions", "usage_correction_evidence"} {
					if n := identityCount(t, s, "SELECT count(*) FROM "+table); n != 0 {
						t.Fatalf("terminal observation left %d rows in %s", n, table)
					}
				}
			}
		})
	}
}

func TestSourceRowTelemetryGuardianAloneCannotTakeOverCountedExecution(t *testing.T) {
	s := identityService(t)
	identityInventory(t, s)
	identityObservation(t, s, "a", childThread)
	identityExec(t, s, `UPDATE telemetry_observations SET input_tokens=10,output_tokens=0 WHERE observation_key='a'`)
	if result, err := identitySettle(s); err != nil || result.Owned != 1 {
		t.Fatalf("seed: %+v %v", result, err)
	}
	path := treePath(s, "guardian")
	writeSource(t, path, treeMeta(t, childThread, childThread, nil), treeContext(t, "guarded", "", "gpt-5"),
		treeGuardian(t, "response-a", "guarded", "gpt-5", 10))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]int{
		`SELECT sum(input_tokens) FROM usage_events`:                             10,
		`SELECT count(*) FROM telemetry_contributions WHERE observation_key='a'`: 1,
		`SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'`:    1,
	} {
		if got := identityCount(t, s, query); got != want {
			t.Fatalf("%s = %d, want %d", query, got, want)
		}
	}
}

func TestSourceRowInventoryScopesLegacyRowsToDiscoveredClient(t *testing.T) {
	s := identityService(t)
	ctx := t.Context()
	path := treePath(s, "empty")
	writeSource(t, path, rolloutMeta(childThread))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	identityExec(t, s, "UPDATE usage_source_files SET client=NULL,source_kind='' WHERE path=?", path)
	if n := identityCount(t, s, "SELECT count(*) FROM usage_source_files WHERE path=? AND session_id=? AND client IS NULL", path, childThread); n != 1 {
		t.Fatal("fixture did not produce the empty legacy Codex checkpoint")
	}
	mark := func(client sourceid.Client) {
		t.Helper()
		tx, err := s.Store.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err := ingest.MarkSessionReplay(ctx, tx, client, childThread, ingest.DomainUsage, ingest.ReasonEvidence); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	mark(sourceid.Claude)
	result, err := s.Inventory(ctx)
	if err != nil || slices.Contains(result.Mutated, path) {
		t.Fatalf("Claude replay selected an unchanged Codex source: %v, %v", result.Mutated, err)
	}
	mark(sourceid.Codex)
	result, err = s.Inventory(ctx)
	if err != nil || !slices.Contains(result.Mutated, path) {
		t.Fatalf("Codex replay did not select the discovered Codex source: %v, %v", result.Mutated, err)
	}
}

func TestSourceRowScanReplaysOnlyMarkedClosureAndKeepsCountedFacts(t *testing.T) {
	s := identityService(t)
	ctx := t.Context()
	path := func(name string) string {
		return filepath.Join(s.Home, ".claude", "projects", "fixture", name+".jsonl")
	}
	record := func(session, id string, input int) string {
		return fmt.Sprintf(`{"type":"assistant","timestamp":"2026-10-01T00:00:01Z","sessionId":%q,"message":{"role":"assistant","id":%q,"model":"claude-opus","usage":{"input_tokens":%d,"output_tokens":1}}}`, session, id, input)
	}
	main, unaffected, late := path("main"), path("unaffected"), path("late")
	first := record("marked", "one", 10)
	writeSource(t, main, first, record("marked", "removed", 20))
	writeSource(t, unaffected, record("other", "other", 5))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	priorCursor := identityCount(t, s, "SELECT cursor FROM usage_source_files WHERE path=?", main)
	mark := func(session string) {
		t.Helper()
		tx, err := s.Store.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err := ingest.MarkSessionReplay(ctx, tx, sourceid.Claude, session, ingest.DomainUsage, ingest.ReasonEvidence); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	mark("marked")
	key := sourceid.PathKey(sourceid.Claude, sourceid.Transcript, main)
	before, err := ingest.CaptureUsageReplay(ctx, s.Store.DB, key, "marked")
	if err != nil || before.SourceGeneration == 0 || before.SessionGeneration == 0 {
		t.Fatalf("expected a marked closure, got %+v: %v", before, err)
	}
	writeSource(t, main, first)
	identityExec(t, s, `CREATE TRIGGER refuse_replay_clear BEFORE DELETE ON usage_replay_pending
	  WHEN OLD.target_kind='source' BEGIN SELECT RAISE(ABORT,'test replay rollback'); END`)
	if _, err := s.Scan(ctx); err == nil || !strings.Contains(err.Error(), "test replay rollback") {
		t.Fatalf("expected a failed replay publish, got %v", err)
	}
	after, err := ingest.CaptureUsageReplay(ctx, s.Store.DB, key, "marked")
	if err != nil || after != before {
		t.Fatalf("failed scan changed replay capture: %+v -> %+v: %v", before, after, err)
	}
	if n := identityCount(t, s, "SELECT cursor FROM usage_source_files WHERE path=?", main); n != priorCursor {
		t.Fatalf("failed scan changed cursor: %d != %d", n, priorCursor)
	}
	identityExec(t, s, "DROP TRIGGER refuse_replay_clear")
	var mainOpens, otherOpens atomic.Int64
	s.Open = func(name string) (SourceFile, error) {
		switch name {
		case main:
			mainOpens.Add(1)
		case unaffected:
			otherOpens.Add(1)
		}
		return os.Open(name)
	}
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if mainOpens.Load() == 0 || otherOpens.Load() != 0 {
		t.Fatalf("body reads marked=%d unmarked=%d", mainOpens.Load(), otherOpens.Load())
	}
	if input := identityCount(t, s, "SELECT sum(input_tokens) FROM usage_events WHERE session_id='marked'"); input != 30 {
		t.Fatalf("replay withdrew historical usage: %d", input)
	}
	if n := identityCount(t, s, "SELECT count(*) FROM usage_replay_pending"); n != 0 {
		t.Fatalf("successful scan left %d replay rows", n)
	}
	mainOpens.Store(0)
	if _, err := s.Scan(ctx); err != nil || mainOpens.Load() != 0 || otherOpens.Load() != 0 {
		t.Fatalf("no-change scan repeated the replay: %v", err)
	}
	mark("not-discovered")
	if n := identityCount(t, s, "SELECT count(*) FROM usage_replay_pending WHERE target_kind='session'"); n != 1 {
		t.Fatalf("empty closure did not retain its request: %d", n)
	}
	writeSource(t, late, record("not-discovered", "new", 3))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	// The first read discovers the session. The next scan can capture its
	// pending generation before opening the newly known source.
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, "SELECT count(*) FROM usage_replay_pending"); n != 0 {
		t.Fatalf("discovered closure left %d replay rows", n)
	}
}

func TestSourceRowBackfillStopsAfterFatalBlock(t *testing.T) {
	s := identityService(t)
	ctx := t.Context()
	identityExec(t, s, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,parser_version)
	  VALUES('/last','current',0,0,'',16)`)
	entries := make([]InventoryEntry, 0, writeTxRows+1)
	for i := range writeTxRows {
		entries = append(entries, InventoryEntry{Path: fmt.Sprintf("/moved-%d", i), Client: "codex", needsSourceIdentity: true})
	}
	entries = append(entries, InventoryEntry{Path: "/last", Client: "codex", Identity: "current", needsSourceIdentity: true})
	if err := s.commitUnchangedSourcesCoverage(ctx, entries, nil); !errors.Is(err, errUsageSourceChanged) {
		t.Fatalf("changed checkpoint: %v", err)
	}
	if n := identityCount(t, s, "SELECT count(*) FROM usage_source_files WHERE path='/last' AND client IS NULL"); n != 1 {
		t.Fatal("a later block committed after a fatal earlier block")
	}
}

func legacyReplayStart(t *testing.T, turn string, second int) string {
	t.Helper()
	at := time.Date(2026, 10, 1, 0, 0, second, 0, time.UTC)
	return treeJSON(t, at.Format(time.RFC3339Nano), "event_msg",
		map[string]any{"type": "task_started", "turn_id": turn, "started_at": at.Unix()})
}

func legacyReplayContext(t *testing.T, turn string) string {
	t.Helper()
	return treeJSON(t, "", "turn_context", map[string]any{"turn_id": turn, "model": "gpt-5"})
}

func legacyReplayCount(t *testing.T, second, input int) string {
	t.Helper()
	return treeJSON(t, fmt.Sprintf("2026-10-01T00:00:%02dZ", second), "event_msg", map[string]any{
		"type": "token_count", "info": map[string]any{"last_token_usage": map[string]int{"input_tokens": input, "output_tokens": 0}},
	})
}

func legacyReplayTurn(t *testing.T, turn string, second, input int) []string {
	t.Helper()
	return []string{legacyReplayStart(t, turn, second), legacyReplayContext(t, turn), legacyReplayCount(t, second, input)}
}

func seedCountedRolloutOverlap(t *testing.T, s *Service) {
	t.Helper()
	identityInventory(t, s)
	identityObservation(t, s, "a", childThread)
	identityExec(t, s, `UPDATE telemetry_observations SET source='receiver',input_tokens=10,output_tokens=0,
		record_at='',received_at='2026-10-01T00:00:05.500Z'`)
	if got, err := identitySettle(s); err != nil || got.Owned != 1 {
		t.Fatalf("seed telemetry: %+v, %v", got, err)
	}
}

func TestSourceRowTelemetryResetKeepsCountedLegacyAndRebindsPendingRange(t *testing.T) {
	for _, trim := range []bool{false, true} {
		t.Run(fmt.Sprintf("truncate=%t", trim), func(t *testing.T) {
			root := t.TempDir()
			s := openIdentityService(t, root)
			ctx := t.Context()
			seedCountedRolloutOverlap(t, s)
			path := treePath(s, "rollout-2026-10-01T00-00-00-"+childThread)
			a := legacyReplayTurn(t, "a", 1, 10)
			b := legacyReplayTurn(t, "b", 6, 4)
			c := legacyReplayTurn(t, "c", 7, 3)
			full := append(append(append([]string{rolloutMeta(childThread)}, a...), b...), c...)
			writeSource(t, path, full...)
			if _, err := s.Scan(ctx); err != nil {
				t.Fatal(err)
			}
			assertLedger := func() []string {
				t.Helper()
				if got := identityCount(t, s, `SELECT coalesce(sum(input_tokens),0) FROM usage_events`); got != 17 {
					t.Fatalf("accounted input = %d, want 17", got)
				}
				return tableRows(t, s, `SELECT event_key FROM usage_events ORDER BY event_key`)
			}
			readPending := func(want int) []string {
				t.Helper()
				pending := tableRows(t, s, `SELECT evidence_key FROM usage_correction_evidence WHERE kind='pending' ORDER BY evidence_key`)
				if len(pending) != want {
					t.Fatalf("pending candidates = %v, want %d", pending, want)
				}
				return pending
			}
			keys, oldPending := assertLedger(), readPending(1)
			if trim {
				// Remove a counted suffix from the source. It must remain in the ledger.
				writeSource(t, path, full[:len(full)-len(c)]...)
			} else {
				// Shift all offsets and append a new execution. The old keys
				// retain their quantities, but the new claim lacks continuation proof.
				full[0] = strings.Replace(full[0], "/synthetic", "/synthetic/rewritten", 1)
				full = append(full, legacyReplayTurn(t, "d", 8, 2)...)
				writeSource(t, path, full...)
			}
			result, err := s.Scan(ctx)
			if err != nil || result["source_resets"] != 1 {
				t.Fatalf("expected a source reset: %v, %v", result, err)
			}
			if got := assertLedger(); !slices.Equal(got, keys) {
				t.Fatalf("source reset changed accounted keys: %v -> %v", keys, got)
			}
			if trim {
				readPending(1)
			} else {
				if pending := readPending(2); slices.Contains(pending, oldPending[0]) {
					t.Fatalf("rewritten source kept A's superseded offset: %v", pending)
				}
			}
			if err := s.Store.Close(); err != nil {
				t.Fatal(err)
			}
			s = openIdentityService(t, root)
			if _, err := s.Scan(ctx); err != nil {
				t.Fatal(err)
			}
			if got := assertLedger(); !slices.Equal(got, keys) {
				t.Fatalf("repeated scan changed accounted keys: %v -> %v", keys, got)
			}
		})
	}
	t.Run("native_rewrites", func(t *testing.T) { testSourceRowNativeRewrites(t, false) })
	t.Run("native_rewrites_conflict", func(t *testing.T) { testSourceRowNativeRewrites(t, true) })
}

func TestSourceRowTelemetryRejectsUnprovenRolloutContinuation(t *testing.T) {
	for _, name := range []string{"rollout_clock_backwards", "conflicting_start_for_turn", "context_before_start", "archived_directory", "compressed_copy", "inherited_start"} {
		t.Run(name, func(t *testing.T) {
			s := identityService(t)
			seedCountedRolloutOverlap(t, s)
			directory := "sessions"
			if name == "archived_directory" {
				directory = "archived_sessions"
			}
			path := filepath.Join(s.Home, ".codex", directory, "rollout-2026-10-01T00-00-00-"+childThread+".jsonl")
			lines := []string{rolloutMeta(childThread)}
			switch name {
			case "rollout_clock_backwards":
				lines = append(lines, legacyReplayTurn(t, "b", 7, 4)...)
				lines = append(lines, legacyReplayTurn(t, "c", 6, 3)...)
			case "conflicting_start_for_turn":
				lines = append(lines, legacyReplayStart(t, "b", 6), legacyReplayStart(t, "b", 7),
					legacyReplayContext(t, "b"), legacyReplayCount(t, 8, 4))
			case "context_before_start":
				lines = append(lines, legacyReplayContext(t, "b"), legacyReplayStart(t, "b", 6), legacyReplayCount(t, 7, 4))
			case "inherited_start":
				// A fork's inherited rows have otherwise favorable local times.
				lines[0] = treeMeta(t, childThread, otherThread, map[string]any{
					"forked_from_id": otherThread, "subagent_history_start_ordinal": 4})
				lines = append(lines, legacyReplayTurn(t, "copied", 6, 4)...)
			default:
				lines = append(lines, legacyReplayTurn(t, "b", 6, 4)...)
			}
			if name == "compressed_copy" {
				encoder := rolloutEncoder(t)
				writeRolloutBytes(t, path+".zst", encoder.EncodeAll([]byte(strings.Join(lines, "\n")+"\n"), nil))
			} else {
				writeSource(t, path, lines...)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := identityCount(t, s, `SELECT coalesce(sum(input_tokens),0) FROM usage_events`); got != 10 {
				t.Fatalf("unproved continuation was counted: %d, want 10", got)
			}
			pending := identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'`)
			want := 1
			switch name {
			case "inherited_start":
				want = 0
			case "rollout_clock_backwards":
				want = 2
			}
			if pending != want {
				t.Fatalf("pending candidates = %d, want %d", pending, want)
			}
		})
	}
}

func TestSourceRowLegacyChronologyRequiresAnExecutionOwner(t *testing.T) {
	for _, owner := range []string{"", childThread} {
		t.Run(fmt.Sprintf("owner=%t", owner != ""), func(t *testing.T) {
			// Exercise the proof producer independently of the scan's later
			// validated-thread guard so a missing owner cannot be masked by it.
			state := parseState{turn: "b", model: "gpt-5"}
			state.codexRollout.Meta.Owner = owner
			reducer := codexSourceReducer{state: &state}
			reducer.observe(map[string]any{"type": "event_msg", "payload": map[string]any{
				"type": "task_started", "turn_id": "b", "started_at": float64(1_790_812_806),
			}}, 10, Event{})
			reducer.observe(map[string]any{"type": "turn_context", "payload": map[string]any{"turn_id": "b"}}, 20, Event{})
			reducer.observe(map[string]any{"type": "event_msg", "payload": map[string]any{
				"type": "token_count", "info": map[string]any{"last_token_usage": map[string]any{"input_tokens": float64(4), "output_tokens": float64(0)}},
			}}, 30, Event{Key: "codex:s:b:fact", EventID: "b", SourceOffset: 30, Tokens: map[string]int64{"input_tokens": 4}})
			events, _ := reducer.reduce()
			if len(events) != 1 {
				t.Fatalf("expected one reduced legacy event: %+v", events)
			}
			if got := reducer.legacyExecutionStarts[events[0].Key]; (got != 0) != (owner != "") {
				t.Fatalf("owner %q produced start proof %d", owner, got)
			}
		})
	}
}

// testSourceRowNativeRewrites rewrites the source of a response that counted
// telemetry already covers, except that it names another model. Without a
// response ID the telemetry keeps standing for it. With one the response stays
// pending, and that evidence follows every rewrite.
func testSourceRowNativeRewrites(t *testing.T, conflict bool) {
	root := t.TempDir()
	s := openIdentityService(t, root)
	ctx := t.Context()
	seedCountedRolloutOverlap(t, s)
	identityExec(t, s, `UPDATE telemetry_observations SET model='gpt-6'`)
	identityExec(t, s, `UPDATE usage_events SET model='gpt-6'`)
	if conflict {
		identityExec(t, s, `UPDATE telemetry_observations SET response_id='pending-a'`)
	}
	path := treePath(s, "rollout-2026-10-01T00-00-00-"+childThread)
	meta := func(cwd string) string {
		return treeJSON(t, "2026-10-01T00:00:00Z", "session_meta", map[string]any{
			"id": childThread, "session_id": childThread, "cwd": cwd,
		})
	}
	full := []string{meta("/fixture")}
	for _, turn := range []struct {
		id     string
		second int
		input  int64
	}{{"a", 1, 10}, {"b", 6, 4}, {"c", 7, 3}} {
		full = append(full, legacyReplayStart(t, turn.id, turn.second), legacyReplayContext(t, turn.id),
			treeJSON(t, fmt.Sprintf("2026-10-01T00:00:%02dZ", turn.second), "token_usage_record", map[string]any{
				"thread_id": childThread, "session_id": childThread, "turn_id": turn.id,
				"response_id": "pending-" + turn.id, "model": "gpt-5", "usage": treeTokens(turn.input, 0, 0),
			}))
	}
	writeSource(t, path, full...)
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	keys := tableRows(t, s, `SELECT event_key FROM usage_events ORDER BY event_key`)
	if want := map[bool]int{true: 3, false: 4}[conflict]; len(keys) != want {
		t.Fatalf("one counted observation and the native rows are %v, want %d", keys, want)
	}
	candidate := codexLedgerKey(codexDigest("pending-a"), codexExecution, childThread)
	check := func() string {
		t.Helper()
		if got := identityCount(t, s, `SELECT coalesce(sum(input_tokens),0) FROM usage_events`); got != 17 {
			t.Fatalf("accounted input = %d, want 17", got)
		}
		if got := tableRows(t, s, `SELECT event_key FROM usage_events ORDER BY event_key`); !slices.Equal(got, keys) {
			t.Fatalf("replacement changed accounted keys: %v -> %v", keys, got)
		}
		pending := identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'`)
		if !conflict {
			if n := identityCount(t, s, `SELECT count(*) FROM codex_recount_seats WHERE counted_by='a' AND digest=?`, codexDigest("pending-a")); n != 1 || pending != 0 {
				t.Fatalf("telemetry stands for %d responses with %d pending, want one and none", n, pending)
			}
			return ""
		}
		if pending != 1 {
			t.Fatalf("pending candidates = %d, want one", pending)
		}
		var key, gotCandidate string
		var start, end int
		if err := s.Store.DB.QueryRow(`SELECT evidence_key,candidate_key,range_start,range_end
			FROM usage_correction_evidence WHERE kind='pending' AND record_family='codex_response' AND source_path=?`, path).
			Scan(&key, &gotCandidate, &start, &end); err != nil {
			t.Fatal(err)
		}
		wantStart := len(strings.Join(full[:3], "\n") + "\n")
		if gotCandidate != candidate || start != wantStart || end != wantStart+1 {
			t.Fatalf("pending scope %q [%d,%d), want %q [%d,%d)", gotCandidate, start, end, candidate, wantStart, wantStart+1)
		}
		return key
	}
	prior := check()
	for _, cwd := range []string{"/fixture/first-rewrite", "/fixture/second-longer-rewrite"} {
		full[0] = meta(cwd)
		writeSource(t, path, full...)
		result, err := s.Scan(ctx)
		if err != nil || result["source_resets"] != 1 {
			t.Fatalf("expected a source reset: %v, %v", result, err)
		}
		replacement := check()
		if conflict && replacement == prior {
			t.Fatal("rewritten source kept its superseded evidence key")
		}
		if err := s.Store.Close(); err != nil {
			t.Fatal(err)
		}
		s = openIdentityService(t, root)
		if _, err := s.Scan(ctx); err != nil {
			t.Fatal(err)
		}
		if got := check(); got != replacement {
			t.Fatalf("reopen replaced evidence again: %q != %q", got, replacement)
		}
		prior = replacement
	}
}
