package scanruntime

import (
	"context"
	"encoding/base64"
	"errors"
	"maps"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/usage"
	"modernc.org/sqlite"
)

func pageChangeKey(s *scheduledOpenCode, id string) string {
	return "opencode:" + s.fixture.query("SELECT lineage FROM logical_container_registrations WHERE container_slot='local-db'") + ":" + base64.RawURLEncoding.EncodeToString([]byte(id))
}

func pageChangeVector(t *testing.T, got *usage.NativeTokens, want [5]int64) {
	t.Helper()
	if got == nil {
		t.Fatal("unknown vector")
	}
	for i, p := range []*int64{got.Input, got.Output, got.Reasoning, got.CacheRead, got.CacheWrite} {
		if p == nil || *p != want[i] {
			t.Fatalf("column %d got %v want %v", i, p, want)
		}
	}
}

// Match all published keys to their individual contributions. An absent
// session exposes retained generation zero, not its last live generation.
func pageChangeSet(t *testing.T, s *scheduledOpenCode, kind string, inputs map[string]int64) {
	t.Helper()
	want := make(map[string]int64, len(inputs))
	for id, input := range inputs {
		want[pageChangeKey(s, id)] = input
	}
	rows, err := s.core.DB.Query(`SELECT record_key,tokens_input FROM opencode_record_state
 JOIN opencode_session_state USING(source_key)
 WHERE record_kind=? AND generation=CASE WHEN current_status='absent' THEN 0 ELSE current_generation END`, kind)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]int64{}
	for rows.Next() {
		var key string
		var input int64
		if err := rows.Scan(&key, &input); err != nil {
			t.Fatal(err)
		}
		if _, duplicate := got[key]; duplicate {
			t.Fatalf("duplicate %s key %s", kind, key)
		}
		got[key] = input
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(got, want) {
		t.Fatalf("%s set %v, want %v", kind, got, want)
	}
}

func pageChangeObservation(t *testing.T, s *scheduledOpenCode) (int64, time.Time) {
	t.Helper()
	var gen int64
	var stamp string
	if err := s.core.DB.QueryRow("SELECT current_generation,current_observed_at FROM opencode_session_state WHERE current_status='finalized'").Scan(&gen, &stamp); err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil || at.IsZero() || gen <= 0 {
		t.Fatalf("invalid finalization %d %q: %v", gen, stamp, err)
	}
	return gen, at
}

// Gate a real SQLite index comparison, not a callback after Page returns.
// The collation compares exactly like BINARY. Its registration is confined
// to a child test process because the driver installs it process-wide.
type pageChangeGate struct {
	historyPages
	armed    atomic.Bool
	captured usage.LogicalHistoryPage
}

func (g *pageChangeGate) Page(ctx context.Context, m ingest.LogicalMark, after, upper string, rows int) (usage.LogicalHistoryPage, error) {
	g.armed.Store(true)
	defer g.armed.Store(false)
	p, err := g.historyPages.Page(ctx, m, after, upper, rows)
	g.captured = p
	return p, err
}

func TestOpenCodeScanPageChangePinnedWAL(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires Darwin birth time")
	}
	const child = "AGENTDECK_TEST_OC_PINNED_WAL"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestOpenCodeScanPageChangePinnedWAL$", "-test.v")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("pinned WAL child: %v\n%s", err, out)
		} else if !strings.Contains(string(out), "WAL committed inside page") {
			t.Fatalf("child missed interleaving: %s", out)
		}
		return
	}
	g := &pageChangeGate{}
	begin := make(chan struct{})
	done := make(chan error, 1)
	var committed atomic.Bool
	if err := sqlite.RegisterCollationUtf8("oc_page_gate", func(a, b string) int {
		if g.armed.CompareAndSwap(true, false) {
			close(begin)
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("source commit: %v", err)
				} else {
					committed.Store(true)
				}
			case <-time.After(10 * time.Second):
				t.Error("WAL write did not finish inside source read")
			}
		}
		return strings.Compare(a, b)
	}); err != nil {
		t.Fatal(err)
	}
	s := scheduledFixture(t)
	f := s.fixture
	schema := openCodeScanSchema[strings.Index(openCodeScanSchema, "CREATE TABLE session_message"):]
	f.exec(s.db, "DROP TABLE session_message;"+strings.Replace(schema, "session_id TEXT", "session_id TEXT COLLATE oc_page_gate", 1))
	f.session(s.db, "s", 1)
	f.message(s.db, "s", "x", 1, 2, 8)
	f.message(s.db, "s", "y", 2, 3, 2)
	f.exec(s.db, "UPDATE session_v2 SET tokens_input=10")
	g.historyPages = s.databases[0].pages
	s.databases[0].pages = g
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-begin:
		}
		_, err := s.db.ExecContext(ctx, `BEGIN IMMEDIATE;
 INSERT INTO project VALUES ('q','Other','unused');
 UPDATE session_v2 SET project_id='q',tokens_input=19,time_updated=20;
 UPDATE session_message SET data=json_set(data,'$.tokens.input',18),time_updated=20 WHERE id='x';
 DELETE FROM session_message WHERE id='y';
 INSERT INTO session_message SELECT 'z',session_id,4,2,type,json_set(data,'$.tokens.input',1),21 FROM session_message WHERE id='x';
 COMMIT`)
		done <- err
	}()
	r := s.execute()
	p := g.captured
	if !committed.Load() || !r.databaseOutcome.More || s.coverage(s.core) != "partial" || p.Project == nil || p.Project.ID != "p" || len(p.Records) != 2 ||
		p.Records[0].NativeID != "x" || p.Records[0].Tokens["input_tokens"] != 8 || p.Records[1].NativeID != "y" || p.Records[1].Tokens["input_tokens"] != 2 {
		t.Fatalf("mixed page: %+v outcome %+v", p, r.databaseOutcome)
	}
	if f.query("SELECT group_concat(event_id||input_tokens,',' ORDER BY event_id) FROM usage_events") != "x8,y2" ||
		f.query("SELECT current_project_id||':'||cumulative_input FROM opencode_session_state") != "q:19" ||
		f.query("SELECT group_concat(tokens_input,',' ORDER BY tokens_input) FROM opencode_record_state WHERE record_kind='current'") != "1,18" {
		t.Fatal("history or following current view mixed source versions")
	}
	checkSets := func() {
		t.Helper()
		pageChangeSet(t, s, "current", map[string]int64{"x": 18, "z": 1})
		pageChangeSet(t, s, "retained", map[string]int64{"y": 2})
	}
	checkSets()
	t.Log("WAL committed inside page")
	s.databases[0].pages = g.historyPages
	s.done()
	if s.input() != 21 || f.query("SELECT record_key FROM opencode_record_state WHERE record_kind='retained'") != pageChangeKey(s, "y") {
		t.Fatal("successor did not reconcile retired suffix")
	}
	checkSets()
}

func TestOpenCodeScanPageChangeProjectWatermark(t *testing.T) {
	s := scheduledFixture(t)
	f := s.fixture
	f.session(s.db, "s", 10)
	f.message(s.db, "s", "x", 1, 2, 7)
	f.exec(s.db, "INSERT INTO project VALUES('q','Other','unused')")
	for _, step := range []struct {
		project   string
		at        int
		owner     string
		watermark int
	}{
		{"p", 10, "p", 10}, {"q", 10, "p", 10}, {"q", 20, "q", 20}, {"p", 30, "p", 30}, {"p", 40, "p", 40}, {"q", 35, "p", 40}, {"q", 41, "q", 41},
	} {
		f.exec(s.db, "UPDATE session_v2 SET project_id=?,time_updated=?", step.project, step.at)
		s.done()
		want := step.owner + ":" + step.project + ":" + time.UnixMilli(int64(step.watermark)).UTC().Format("2006-01-02T15:04:05.000000000Z")
		got := f.query(`SELECT history_project_id||':'||current_project_id||':'||history_project_updated_at FROM opencode_session_state`)
		if got != want || s.input() != 7 || f.query(`SELECT history_project_id||':'||sum(input_tokens) FROM usage_events e JOIN opencode_session_state s ON s.source_key=e.source_path GROUP BY history_project_id`) != step.owner+":7" {
			t.Fatalf("step %+v got %s want %s", step, got, want)
		}
	}
}

func TestOpenCodeScanPageChangeUndatedAndEqualLength(t *testing.T) {
	s := scheduledFixture(t)
	f := s.fixture
	f.session(s.db, "s", 1)
	f.message(s.db, "s", "x", 1, 2, 10)
	f.message(s.db, "s", "compact", 2, 3, 4)
	f.exec(s.db, `UPDATE session_message SET type='compaction',data=json_set(json_remove(data,'$.time.completed'),'$.status','running','$.model.providerID','other') WHERE id='compact'`)
	s.done()
	if s.input() != 10 || f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='undated_history'") != "0" {
		t.Fatal("premature compaction")
	}
	runningGen, _ := pageChangeObservation(t, s)
	pageChangeVector(t, s.sessionsNow()["cw"].Attributed, [5]int64{10, 2, 0, 0, 0})
	f.exec(s.db, `UPDATE session_message SET data=json_set(data,'$.status','completed'),time_updated=9 WHERE id='compact'`)
	s.done()
	if f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='undated_history' AND event_at IS NULL AND provider_id='other' AND model_id='model' AND tokens_input=4") != "1" || s.input() != 10 {
		t.Fatal("undated compaction entered the dated ledger or lost its provider")
	}
	// Check this publication before the later edit of x could repair it.
	completedGen, _ := pageChangeObservation(t, s)
	if completedGen <= runningGen {
		t.Fatal("compaction did not publish a new generation")
	}
	completed := s.sessionsNow()["cw"]
	pageChangeVector(t, completed.Attributed, [5]int64{14, 4, 0, 0, 0})
	pageChangeVector(t, completed.Cumulative, [5]int64{})
	pageChangeSet(t, s, "current", map[string]int64{"x": 10, "compact": 4})
	for id, want := range map[string]string{"compact": "other", "x": "provider"} {
		if got := f.query(`SELECT provider_id FROM opencode_record_state JOIN opencode_session_state USING(source_key)
 WHERE generation=current_generation AND record_kind='current' AND record_key=? AND classification='attributed' AND model_id='model' AND (event_at IS NULL)=?`, pageChangeKey(s, id), id == "compact"); got != want {
			t.Fatalf("first publication provider for %s: %q want %q", id, got, want)
		}
	}
	if f.query("SELECT record_key FROM opencode_record_state WHERE record_kind='undated_history'") != pageChangeKey(s, "compact") {
		t.Fatal("wrong undated key")
	}
	var before, after int
	length := func(n *int) {
		t.Helper()
		if err := s.db.QueryRow("SELECT octet_length(data) FROM session_message WHERE id='x'").Scan(n); err != nil {
			t.Fatal(err)
		}
	}
	length(&before)
	f.exec(s.db, `UPDATE session_message SET data=replace(data,'"input":10','"input":12'),time_updated=10 WHERE id='x'`)
	length(&after)
	if before != after {
		t.Fatal("control changed byte length")
	}
	s.done()
	if s.input() != 12 || s.rows("page") != 2 || s.rows("publish") != 2 || f.query("SELECT count(*) FROM usage_events") != "1" || f.query("SELECT count(DISTINCT provider_id) FROM opencode_record_state WHERE record_kind='current' AND model_id='model'") != "2" {
		t.Fatal("equal-length edit missed or same model collapsed providers")
	}
	cur := s.sessionsNow()["cw"]
	pageChangeVector(t, cur.Attributed, [5]int64{16, 4, 0, 0, 0})
	pageChangeVector(t, cur.Cumulative, [5]int64{})
	s.done()
	if s.input() != 12 || s.rows("page") != 0 || f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='undated_history'") != "1" {
		t.Fatal("undated replay duplicated")
	}
}

func TestOpenCodeScanPageChangeSameObjectRestore(t *testing.T) {
	s := scheduledFixture(t)
	f := s.fixture
	f.session(s.db, "s", 1)
	f.message(s.db, "s", "x", 1, 2, 10)
	f.exec(s.db, `UPDATE session_v2 SET tokens_input=10,tokens_output=2,tokens_reasoning=3,tokens_cache_read=4,tokens_cache_write=5;
 UPDATE session_message SET data=json_set(data,'$.time.completed',1704067200123,'$.model.providerID','old','$.tokens.reasoning',3,'$.tokens.cache.read',4,'$.tokens.cache.write',5)`)
	s.done()
	if err := s.db.Close(); err != nil {
		t.Fatal(err)
	}
	backup := f.copyDatabase()
	prior, err := os.Stat(f.path())
	if err != nil {
		t.Fatal(err)
	}
	s.db = f.connect(true)
	f.exec(s.db, `UPDATE session_message SET time_updated=20,data=json_set(data,'$.time.completed',1704153600456,'$.model.providerID','new','$.tokens.input',12,'$.tokens.output',6,'$.tokens.reasoning',7,'$.tokens.cache.read',8,'$.tokens.cache.write',9)`)
	f.message(s.db, "s", "gone", 2, 3, 2)
	f.exec(s.db, `UPDATE session_message SET type='compaction',data=json_set(json_remove(data,'$.time.completed'),'$.status','completed') WHERE id='gone'`)
	s.done()
	if s.input() != 12 {
		t.Fatal("correction missing before restore")
	}
	priorGen, priorTime := pageChangeObservation(t, s)
	if err := s.db.Close(); err != nil {
		t.Fatal(err)
	}
	f.writeDatabase(backup)
	restored, err := os.Stat(f.path())
	if err != nil || !os.SameFile(prior, restored) {
		t.Fatal("fixture replaced inode")
	}
	s.db = f.connect(true)
	s.adapter.replayFromStart("known-restore", true)
	for round := 0; round < 2; round++ {
		s.done()
		if round == 0 && (s.rows("page") != 1 || s.rows("view") != 1) {
			t.Fatal("old receipt reused")
		}
		gen, observed := pageChangeObservation(t, s)
		if round == 0 {
			if gen <= priorGen || !observed.After(priorTime) {
				t.Fatalf("restore did not advance projection: %d %v -> %d %v", priorGen, priorTime, gen, observed)
			}
			priorGen, priorTime = gen, observed
		} else if gen != priorGen || !observed.Equal(priorTime) {
			t.Fatalf("unchanged restore republished %d %v -> %d %v", priorGen, priorTime, gen, observed)
		}
		pageChangeSet(t, s, "current", map[string]int64{"x": 10})
		pageChangeSet(t, s, "retained", map[string]int64{"gone": 2})
		cur := s.sessionsNow()["cw"]
		if cur.Status != usage.LogicalCurrentReady {
			t.Fatalf("current %v", cur.Status)
		}
		pageChangeVector(t, cur.Cumulative, [5]int64{10, 2, 3, 4, 5})
		pageChangeVector(t, cur.Attributed, [5]int64{10, 2, 3, 4, 5})
		pageChangeVector(t, cur.Retained, [5]int64{2, 2, 0, 0, 0})
		live := f.query(`SELECT json_array(provider_id,model_id,event_at,tokens_input,tokens_output,tokens_reasoning,tokens_cache_read,tokens_cache_write)
 FROM opencode_record_state JOIN opencode_session_state USING(source_key) WHERE record_kind='current' AND generation=current_generation AND record_key=?`, pageChangeKey(s, "x"))
		if live != `["old","model","2024-01-01T00:00:00.123Z",10,2,3,4,5]` {
			t.Fatalf("current row %s", live)
		}
		history := f.query(`SELECT json_array(facts_json->>'$.opencode.provider_id',model,event_at,
 facts_json->>'$.opencode.input',facts_json->>'$.opencode.output',facts_json->>'$.opencode.reasoning',facts_json->>'$.opencode.cache_read',facts_json->>'$.opencode.cache_write')
 FROM usage_events JOIN usage_request_facts USING(event_key) WHERE event_key=?`, pageChangeKey(s, "x"))
		if history != `["new","model","2024-01-02T00:00:00.456Z",12,6,7,8,9]` {
			t.Fatalf("counted revision %s", history)
		}
		if got := f.query(`SELECT json_array(count(*),sum(input_tokens),sum(output_tokens),sum(cache_read_tokens),sum(cache_write_tokens)) FROM usage_events WHERE client='opencode'`); got != "[1,12,13,8,9]" {
			t.Fatalf("aggregate %s", got)
		}
		if got := f.query(`SELECT json_array(first_at,last_at) FROM usage_sessions WHERE client='opencode' AND session_id='s'`); got != `["2024-01-02T00:00:00.456Z","2024-01-02T00:00:00.456Z"]` {
			t.Fatalf("session span %s", got)
		}
		if f.query(`SELECT group_concat(record_key) FROM opencode_record_state JOIN opencode_session_state USING(source_key) WHERE record_kind='retained' AND generation=current_generation AND event_at IS NULL`) != pageChangeKey(s, "gone") {
			t.Fatal("wrong retained key")
		}
	}
}

func TestOpenCodeScanPageChangeCancelBeforeFirstSwitch(t *testing.T) {
	s := scheduledFixture(t)
	f := s.fixture
	f.session(s.db, "s", 1)
	f.message(s.db, "s", "only", 1, 2, 7)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	seen := false
	s.adapter.observe = func(u openCodeUnit) {
		if u.Kind == "view" {
			seen = true
			cancel()
		}
	}
	s.roundOnly(ctx)
	s.roundOnly(ctx)
	if !seen || ctx.Err() != context.Canceled || s.input() != 7 || f.query("SELECT changed_at FROM usage_source_files") != "-2" ||
		f.query(`SELECT count(*) FROM opencode_session_state WHERE current_status='pending' AND current_generation=0 AND current_observed_at IS NULL AND history_done=1`) != "1" ||
		f.query(`SELECT count(*) FROM opencode_record_state WHERE record_kind='current' OR generation>0`) != "0" {
		t.Fatal("cancelled view published, lost history, or left a visible stage")
	}
	f.exec(s.db, "DELETE FROM session_v2")
	s.attach()
	s.done()
	if s.input() != 7 || f.query(`SELECT count(*) FROM opencode_session_state WHERE current_status='absent' AND current_generation=0 AND current_verified_at IS NOT NULL AND current_observed_at IS NULL`) != "1" ||
		f.query(`SELECT count(*) FROM opencode_record_state WHERE record_kind='retained' AND generation=0 AND record_key=? AND tokens_input=7`, pageChangeKey(s, "only")) != "1" {
		t.Fatal("no prior projection: roster did not freeze committed history")
	}
}

func TestOpenCodeScanPageChangeRetryAndReimport(t *testing.T) {
	s := scheduledFixture(t)
	f := s.fixture
	f.session(s.db, "s", 1)
	for i, id := range []string{"x", "middle", "z"} {
		f.message(s.db, "s", id, i+1, i+2, 3)
	}
	f.exec(s.db, `UPDATE session_message SET data=json_set(data,'$.finish','error','$.error.type','failed') WHERE id='x'`)
	s.done()
	if s.input() != 9 {
		t.Fatal("settled failure not counted")
	}
	f.exec(s.db, `DELETE FROM session_message WHERE id='middle';UPDATE session_message SET time_updated=20,data=json_remove(data,'$.time.completed','$.finish','$.error') WHERE id='x'`)
	s.done()
	if f.query("SELECT classification FROM opencode_record_state WHERE record_kind='current' AND record_key=?", pageChangeKey(s, "x")) != "pending_completion" ||
		f.query("SELECT group_concat(record_key) FROM opencode_record_state WHERE record_kind='retained'") != pageChangeKey(s, "middle") || s.input() != 9 {
		t.Fatal("unsettled retry or middle deletion retracted history")
	}
	pageChangeSet(t, s, "current", map[string]int64{"x": 3, "z": 3})
	pageChangeSet(t, s, "retained", map[string]int64{"middle": 3})
	pageChangeVector(t, s.sessionsNow()["cw"].Attributed, [5]int64{3, 2, 0, 0, 0})
	f.exec(s.db, `UPDATE session_message SET time_updated=21,data=json_set(data,'$.time.completed',22,'$.finish','stop','$.tokens.input',8) WHERE id='x'`)
	s.done()
	if s.input() != 14 {
		t.Fatal("new terminal revision")
	}
	oldSweep := f.query("SELECT history_sweep_id FROM opencode_session_state")
	oldGen, _ := pageChangeObservation(t, s)
	if oldSweep == "" || f.query("SELECT history_after FROM opencode_session_state") != "3" {
		t.Fatal("missing pre-deletion cursor")
	}
	f.exec(s.db, "DELETE FROM session_v2")
	s.done()
	absent := s.sessionsNow()["cw"]
	if absent.Status != usage.LogicalCurrentAbsent || absent.RetainedAt == "" || absent.Attributed != nil || absent.Cumulative != nil || s.input() != 14 ||
		f.query("SELECT count(*) FROM opencode_session_state WHERE current_status='absent' AND current_verified_at IS NOT NULL AND current_generation=?", oldGen) != "1" {
		t.Fatalf("missing confirmed absence: %+v", absent)
	}
	pageChangeSet(t, s, "retained", map[string]int64{"x": 8, "middle": 3, "z": 3})
	pageChangeVector(t, absent.Retained, [5]int64{14, 6, 0, 0, 0})
	f.session(s.db, "s", 30)
	f.exec(s.db, `INSERT INTO project VALUES ('q','Imported','unused'); UPDATE session_v2 SET project_id='q'`)
	f.message(s.db, "s", "z", 1, 4, 3)
	f.message(s.db, "s", "x", 2, 2, 3)
	f.message(s.db, "s", "fresh", 0, 31, 5)
	s.done()
	if s.input() != 19 || f.query("SELECT group_concat(event_id,',' ORDER BY event_id) FROM usage_events") != "fresh,middle,x,z" ||
		f.query("SELECT group_concat(record_key) FROM opencode_record_state WHERE record_kind='retained'") != pageChangeKey(s, "middle") {
		t.Fatal("reimport skipped low seq, counted twice or lost old fact")
	}
	pageChangeSet(t, s, "current", map[string]int64{"fresh": 5, "z": 3, "x": 3})
	pageChangeSet(t, s, "retained", map[string]int64{"middle": 3})
	imported := s.sessionsNow()["cw"]
	if imported.Status != usage.LogicalCurrentReady || imported.ProjectID != "q" || imported.ProjectLabel != "Imported" ||
		f.query(`SELECT count(*) FROM opencode_session_state WHERE current_generation>? AND history_sweep_id<>? AND history_sweep_id<>'' AND history_done=1 AND history_after='2' AND history_upper='2' AND current_project_id='q' AND history_project_id='q'`, oldGen, oldSweep) != "1" ||
		f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='retained' AND generation=0") != "0" {
		t.Fatalf("wrong reimport state: %+v", imported)
	}
	for id, want := range map[string]string{"fresh": "1970-01-01T00:00:00.032Z", "x": "1970-01-01T00:00:00.003Z", "z": "1970-01-01T00:00:00.005Z"} {
		got := f.query(`SELECT event_at FROM opencode_record_state JOIN opencode_session_state USING(source_key)
 WHERE record_kind='current' AND generation=current_generation AND record_key=?`, pageChangeKey(s, id))
		if got != want {
			t.Fatalf("imported event date for %s: %s want %s", id, got, want)
		}
	}
	if f.query("SELECT event_at FROM usage_events WHERE event_key=?", pageChangeKey(s, "x")) != "1970-01-01T00:00:00.022Z" {
		t.Fatal("historical date replaced by imported date")
	}
	pageChangeVector(t, s.sessionsNow()["cw"].Attributed, [5]int64{11, 6, 0, 0, 0})
}

func TestOpenCodeScanPageChangeForkBoundary(t *testing.T) {
	s := scheduledFixture(t)
	f := s.fixture
	for _, id := range []string{"p", "s"} {
		f.session(s.db, id, 1)
	}
	f.exec(s.db, `INSERT INTO session_message VALUES('edge','p',1,1,'user','{}',1);
 UPDATE session_v2 SET fork_session_id='p',fork_boundary='{"type":"through","messageID":"edge"}' WHERE id='s'`)
	f.message(s.db, "s", "copy", 1, 2, 60)
	f.message(s.db, "s", "own", 2, 3, 7)
	s.done()
	if s.input() != 7 {
		t.Fatal("copy admitted")
	}
	f.exec(s.db, "DELETE FROM session_message WHERE id='edge'")
	f.message(s.db, "s", "candidate", 3, 4, 11)
	for _, state := range []string{"missing boundary", "missing parent"} {
		if state == "missing parent" {
			f.exec(s.db, "DELETE FROM session_v2 WHERE id='p'")
		}
		s.done()
		if s.input() != 7 || f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='current' AND classification='unresolved_fork'") != "3" {
			t.Fatalf("%s was not isolated", state)
		}
		pageChangeVector(t, s.sessionsNow()["cw"].Attributed, [5]int64{})
	}
	f.session(s.db, "p", 1)
	f.exec(s.db, "INSERT INTO session_message VALUES('edge','p',1,1,'user','{}',1)")
	s.done()
	if s.input() != 18 || f.query("SELECT group_concat(event_id,',' ORDER BY event_id) FROM usage_events") != "candidate,own" || f.query("SELECT classification FROM opencode_record_state WHERE record_kind='current' AND record_key=?", pageChangeKey(s, "copy")) != "inherited" {
		t.Fatal("boundary restoration misclassified child")
	}
}

// Cancel the child page while SQLite resolves the specific parent key.
// A lookup error must not be converted into a successful empty range.
type pageChangeForkCancel struct {
	historyPages
	interrupt atomic.Pointer[context.CancelFunc]
	hit       atomic.Bool
	result    error
}

func (g *pageChangeForkCancel) Page(ctx context.Context, m ingest.LogicalMark, after, upper string, limit int) (usage.LogicalHistoryPage, error) {
	if !strings.HasSuffix(m.Key.Stored, ":cw") {
		return g.historyPages.Page(ctx, m, after, upper, limit)
	}
	inner, cancel := context.WithCancel(ctx)
	defer cancel()
	g.interrupt.Store(&cancel)
	defer g.interrupt.Store(nil)
	page, err := g.historyPages.Page(inner, m, after, upper, limit)
	g.result = err
	return page, err
}

func TestOpenCodeScanPageChangeForkReadError(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires Darwin birth time")
	}
	const child = "AGENTDECK_TEST_OC_FORK_READ"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestOpenCodeScanPageChangeForkReadError$", "-test.v")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fork lookup child: %v\n%s", err, out)
		} else if !strings.Contains(string(out), "cancelled parent key read") {
			t.Fatalf("missing cancellation: %s", out)
		}
		return
	}
	g := &pageChangeForkCancel{}
	if err := sqlite.RegisterCollationUtf8("oc_fork_gate", func(a, b string) int {
		if a == "edge" && b == "edge" {
			if cancel := g.interrupt.Swap(nil); cancel != nil {
				g.hit.Store(true)
				(*cancel)()
			}
		}
		return strings.Compare(a, b)
	}); err != nil {
		t.Fatal(err)
	}
	s := scheduledFixture(t)
	f := s.fixture
	schema := openCodeScanSchema[strings.Index(openCodeScanSchema, "CREATE TABLE session_message"):]
	f.exec(s.db, "DROP TABLE session_message;"+strings.Replace(schema, "id TEXT PRIMARY KEY", "id TEXT COLLATE oc_fork_gate PRIMARY KEY", 1))
	for _, id := range []string{"p", "s", "z"} {
		f.session(s.db, id, 1)
	}
	f.exec(s.db, `INSERT INTO session_message VALUES('edge','p',1,1,'user','{}',1);
 UPDATE session_v2 SET fork_session_id='p',fork_boundary='{"type":"through","messageID":"edge"}' WHERE id='s'`)
	f.message(s.db, "s", "own", 2, 3, 7)
	f.message(s.db, "z", "healthy", 1, 2, 5)
	g.historyPages = s.databases[0].pages
	s.databases[0].pages = g
	r := s.execute()
	if !g.hit.Load() || !errors.Is(g.result, context.Canceled) || s.coverage(s.core) != "partial" || !r.databaseOutcome.More || s.input() != 5 ||
		f.query("SELECT group_concat(event_id) FROM usage_events") != "healthy" {
		t.Fatalf("interrupted=%t page=%v outcome=%+v input=%d", g.hit.Load(), g.result, r.databaseOutcome, s.input())
	}
	s.databases[0].pages = g.historyPages
	s.adapter.replayFromStart("fork-recovery", false)
	s.done()
	if s.input() != 12 {
		t.Fatal("failed page did not recover")
	}
	t.Log("cancelled parent key read")
}

func TestOpenCodeScanPageChangeRequiredTimeColumn(t *testing.T) {
	for _, table := range []string{"session_message", "session_v2"} {
		t.Run(table, func(t *testing.T) {
			s := scheduledFixture(t)
			f := s.fixture
			f.session(s.db, "s", 1)
			f.message(s.db, "s", "x", 1, 2, 7)
			s.done()
			before := f.query("SELECT current_generation FROM opencode_session_state")
			f.exec(s.db, "ALTER TABLE "+table+" DROP COLUMN time_updated")
			s.execute()
			reason := s.databases[0].schedule.retries[containerUnit].err
			if !errors.Is(reason, ingest.ErrOpenCodeUnsupportedSchema) || s.coverage(s.core) != "partial" || s.input() != 7 ||
				f.query("SELECT current_generation FROM opencode_session_state") != before || f.query("SELECT current_status FROM opencode_session_state") == "absent" {
				t.Fatalf("missing column misread as empty source: %s coverage=%s err=%v", table, s.coverage(s.core), reason)
			}
		})
	}
}
