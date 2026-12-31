package store

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

const recountTables = `SELECT count(*) FROM sqlite_master WHERE type='table' AND name GLOB 'codex_recount_*'`

// seedBeforeCodexRecount is a root as the previous schema left it: counted and
// uncounted telemetry, and two parent projections, one of them already given
// to the thread that executed it.
func seedBeforeCodexRecount(t *testing.T) (string, *Store) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	core := openCoreAtVersion(t, root, CodexRecountSchemaVersion-1)
	thread := recountThreadID(1)
	observation := `INSERT INTO telemetry_observations(observation_key,source,producer,producer_version,originator,event_name,event_kind,transport,record_at,observed_at,received_at,model,response_id,request_id,attempt_id,thread_id,source_class,input_tokens,output_tokens,metered,support_entry,state,reason)
		VALUES(?,'receiver','codex_exec','0.169.0','codex_exec','codex.sse_event','response.completed','sse','2026-12-01T00:00:00Z','2026-12-01T00:00:00Z','2026-12-01T00:00:00Z','gpt-5','','','',?,'',?,10,1,'',?,?)`
	ownershipExec(t, core.DB, observation, "pending", strings.ToUpper(thread), 100, "pending", "ownership_not_settled")
	ownershipExec(t, core.DB, observation, "older", recountThreadID(2), 200, "jsonl_owned", "jsonl_overlap_suppressed")
	ownershipExec(t, core.DB, observation, "equal", recountThreadID(3), 200, "jsonl_owned", "jsonl_equivalent_execution")
	for _, row := range []struct {
		name, scope, session string
		input, measured      int
	}{
		{"linked", "execution", strings.ToUpper(recountThreadID(4)), 300, 1},
		{"unlinked", "guardian", recountThreadID(5), 400, 1},
		{"unmeasured", "guardian", recountThreadID(5), 0, 0},
	} {
		key := codexResponseKeyPrefix + telemetryResponseDigest(row.name) + ":guardian:" + row.session
		facts, err := json.Marshal(map[string]any{"codex_rollout": map[string]any{"scope": row.scope, "measured": row.measured == 1, "representations": []any{}}})
		if err != nil {
			t.Fatal(err)
		}
		ownershipExec(t, core.DB, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset) VALUES(?,'codex',?,'e','2026-12-01T00:00:00Z','gpt-5',?,?,0)`, key, row.session, row.input, "/"+row.name)
		ownershipExec(t, core.DB, `INSERT INTO usage_request_facts(event_key,facts_json) VALUES(?,?)`, key, string(facts))
	}
	return root, core
}

func TestCodexRecountMigration(t *testing.T) {
	root, old := seedBeforeCodexRecount(t)
	reader, err := OpenReadOnly(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if status, err := reader.CodexRecountStatus(t.Context(), i3Now); err != nil || status != nil {
		t.Fatalf("status of an older database: %+v %v", status, err)
	}
	reader.Close()
	ownershipExec(t, old.DB, `CREATE TRIGGER interrupt_upgrade BEFORE UPDATE OF version ON schema_metadata WHEN NEW.version=45 BEGIN SELECT RAISE(ABORT,'interrupted'); END`)
	before := databaseState(t, old.DB)
	if core, err := Open(t.Context(), root); err == nil || !strings.Contains(err.Error(), "interrupted") {
		if core != nil {
			core.Close()
		}
		t.Fatalf("interrupted upgrade: %v", err)
	}
	if after := databaseState(t, old.DB); after != before || ownershipCount(t, old.DB, recountTables) != 0 {
		t.Fatal("an interrupted upgrade left changes behind")
	}
	ownershipExec(t, old.DB, `DROP TRIGGER interrupt_upgrade`)
	for range 2 { // A second open finds nothing left to do.
		core, err := Open(t.Context(), root)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := i3Dump(t, core.DB, `SELECT substr(digest,1,8)||' '||thread||' '||input_tokens||'/'||output_tokens||' '||projected||counted_by||held FROM codex_recount_seats`),
			telemetryResponseDigest("linked")[:8]+" "+recountThreadID(4)+" 300/0 10\n"+telemetryResponseDigest("unlinked")[:8]+"  400/0 10"; got != want && got != want[strings.Index(want, "\n")+1:]+"\n"+want[:strings.Index(want, "\n")] {
			t.Fatalf("registered projections:\n%s\nwant\n%s", got, want)
		}
		if got := i3Dump(t, core.DB, `SELECT thread||' '||wanted||' '||done||' '||due_ms FROM codex_recount_threads`); got != recountThreadID(1)+" 1 0 0" {
			t.Fatalf("orders %q", got)
		}
		if ownershipCount(t, core.DB, `SELECT count(*) FROM codex_recount_state WHERE seeded=0 AND rule=?`, codexRecountRule) != 1 {
			t.Fatal("the older observations are not queued for a review")
		}
		status, err := core.CodexRecountStatus(t.Context(), i3Now)
		if err != nil || status.State != "running" {
			t.Fatalf("status %+v %v", status, err)
		}
		core.Close()
	}
	for _, damage := range []string{`DROP TABLE codex_recount_seats`, `DROP INDEX codex_recount_seats_counted_by`, `DROP INDEX telemetry_observations_execution`} {
		damaged, core, _ := servingTestStores(t)
		ownershipExec(t, core.DB, damage)
		if db, err := Open(t.Context(), damaged); !errors.Is(err, ErrUnknownSchema) {
			if db != nil {
				db.Close()
			}
			t.Fatalf("%s: %v", damage, err)
		}
	}
}

// Every lookup of the recount follows an index. A scan would read all
// telemetry for each thread.
func TestCodexRecountPlansUseIndexes(t *testing.T) {
	w := newRecountStore(t)
	tx, err := w.db.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, tc := range []struct{ query, index string }{
		{`SELECT 1` + telemetryExecutionTables + codexAnonymousObservations + `lower(o.thread_id)=?`, "telemetry_observations_execution"},
		{`SELECT 1` + telemetryExecutionTables + codexAnonymousObservations + `o.response_id='' AND o.input_tokens=? AND o.output_tokens=?`, "telemetry_observations_counts"},
		{`SELECT 1 FROM telemetry_observations o WHERE o.metered=1 AND o.response_id>'' AND o.source='receiver' AND lower(o.thread_id)=?`, "telemetry_observations_execution"},
		{`SELECT 1 FROM telemetry_observations o WHERE o.metered=1 AND o.response_id>'' AND o.source='receiver'`, "telemetry_observations_counts"},
		{`SELECT 1 FROM codex_recount_seats s WHERE s.input_tokens=? AND s.output_tokens=?`, "codex_recount_seats_counts"},
		{`SELECT 1 FROM codex_recount_seats s WHERE s.thread=?`, "codex_recount_seats_thread"},
	} {
		if plan := i3QueryPlan(t, w.db.DB, tc.query, []any{"a", "b"}[:strings.Count(tc.query, "?")]...); !strings.Contains(plan, tc.index) || i3TableScan.MatchString(plan) {
			t.Errorf("%s does not use %s:\n%s", tc.query, tc.index, plan)
		}
	}
}
