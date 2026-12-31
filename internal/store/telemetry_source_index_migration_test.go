package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"modernc.org/sqlite"
)

// Settlement needs no index of its own for source evidence: it resolves the
// threads of all sources once and then reads events by path or key. These tests
// pin the existing indexes the statements rely on, the results no index may
// change, and how long the resolved sources may be used.

// i3StatementLog records the statements a settlement really executes.
type i3StatementLog struct {
	on    bool
	seen  map[string][]any
	count map[string]int
}

func (l *i3StatementLog) Open(name string) (driver.Conn, error) {
	conn, err := (&sqlite.Driver{}).Open(name)
	if err != nil {
		return nil, err
	}
	return &i3LoggedConn{conn, l}, nil
}

func (l *i3StatementLog) add(query string, args []driver.NamedValue) {
	if !l.on {
		return
	}
	values := make([]any, len(args))
	for i, arg := range args {
		values[i] = arg.Value
	}
	l.seen[query] = values
	l.count[query]++
}

type i3LoggedConn struct {
	driver.Conn
	log *i3StatementLog
}

func (c *i3LoggedConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.log.add(query, args)
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
}

func (c *i3LoggedConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.log.add(query, args)
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
}

func i3QueryPlan(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()
	rows, err := db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("%v\n%s", err, query)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(detail + "\n")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return plan.String()
}

func i3Dump(t *testing.T, db *sql.DB, query string) string {
	t.Helper()
	lines, err := queryStrings(context.Background(), db, query)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

func i3Codex(n int) string { return fmt.Sprintf("019a1234-abcd-7000-8000-%012d", n) }

const i3SourceRow = `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,thread_id,client,source_kind) VALUES(?,'i',0,0,'',?,?,?,?)`
const i3EventRow = `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,cache_write_tokens,source_path,source_offset) VALUES(?,?,?,?,'2026-10-01T01:02:01Z','gpt-5',?,3,7,2,?,5)`
const i3Detached = `INSERT INTO usage_correction_evidence(client,kind,evidence_key,thread_id,range_start,range_end,source_path,record_family) VALUES('codex','detached',?,?,5,6,?,'f')`

func i3NativeFacts(t *testing.T, db *sql.DB, key, source, thread, scope string, measured int) {
	t.Helper()
	ownershipExec(t, db, `INSERT INTO usage_request_facts(event_key,facts_json) VALUES(?,json_object('codex_rollout',json_object('measured',?,'scope',?,
 'representations',json_array(json_object('Source',?,'Offset',5,'Kind','execution','Thread',?)))))`, key, measured, scope, source, thread)
}

var i3TableScan = regexp.MustCompile(`SCAN (o|e|telemetry_observations|usage_events)\b`)

// The settlement of several threads, each reached by its own statements.
func TestI3SourceIndexSettlementPlans(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	base, err := Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	i3Inventory(t, base.DB)
	i3PendingFor(t, base.DB, "1", i3Codex(1))
	i3PendingFor(t, base.DB, "2", i3Codex(2))
	// Thread 3 has one unproved execution of each kind and stays pending.
	i3PendingFor(t, base.DB, "3", i3Codex(3))
	ownershipExec(t, base.DB, i3SourceRow, "three", "parent", i3Codex(3), "codex", "transcript")
	ownershipExec(t, base.DB, i3EventRow, "legacy", "codex", "parent", "three", 13, "three")
	ownershipExec(t, base.DB, i3EventRow, "codex:response:gone", "codex", "parent", "gone", 13, "gone")
	i3NativeFacts(t, base.DB, "codex:response:gone", "gone", i3Codex(3), "execution", 1)
	ownershipExec(t, base.DB, i3EventRow, "removed", "codex", "parent", "removed", 13, "removed")
	ownershipExec(t, base.DB, i3Detached, "removed", i3Codex(3), "removed")
	log := &i3StatementLog{seen: map[string][]any{}, count: map[string]int{}}
	name := fmt.Sprintf("i3-log-%p", log)
	sql.Register(name, log)
	db, err := sql.Open(name, base.path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	log.on = true
	s := &Store{DB: db}
	got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
	if err != nil || got != (TelemetrySettleResult{Owned: 2, Restored: 2, Changed: true}) {
		t.Fatalf("settle=%+v err=%v", got, err)
	}
	for _, query := range []string{rolloutSourceThreadsSQL, storedRolloutThreadsSQL, detachedRolloutThreadsSQL} {
		if log.count[query] != 1 {
			t.Errorf("three pending threads ran %d times: %s", log.count[query], query)
		}
	}
	// Receiving a disagreeing copy compares it and marks the uncounted one.
	eight := int64(8)
	applied, err := s.ApplyTelemetryObservations(context.Background(), []TelemetryObservation{{Key: "4", Source: "import", ThreadID: strings.ToUpper(i3Codex(3)),
		RecordAt: "2026-10-01T01:02:03Z", ReceivedAt: "2026-10-01T01:02:03Z", ResponseID: "3", Metered: true, InputTokens: &eight, OutputTokens: &eight, State: "pending"}}, nil, nil)
	if err != nil || applied.Conflict != 1 || ownershipCount(t, base.DB, `SELECT count(*) FROM telemetry_observations WHERE state='conflict'`) != 2 {
		t.Fatalf("apply=%+v err=%v", applied, err)
	}
	// A missing request on a transcript thread exercises the early aggregate
	// and the merge with the actual linked event after reservation.
	w := &recountStore{t: t, db: base, now: i3Now, quiet: true}
	thread := i3Codex(4)
	w.publish(thread, recountResponse{name: "prior", input: 500, output: 5, at: w.now.Add(-time.Hour)})
	w.observe(recountSeen{key: "supplement", thread: thread, input: 1000, output: 1})
	w.now = w.now.Add(recountSettleAfter + time.Second)
	w.inventory()
	var reviewed TelemetrySettleResult
	if err := s.recountCodexThread(t.Context(), thread, w.now, recountSettleAfter, &codexSourceView{}, &reviewed); err != nil ||
		reviewed != (TelemetrySettleResult{Owned: 1, Changed: true}) {
		t.Fatalf("append review = %+v, err=%v", reviewed, err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if batch, err := BeginRolloutSettlement(context.Background(), tx, i3Codex(1)); err != nil || !batch.HasCountedObservations() {
		t.Fatalf("publication batch=%+v err=%v", batch, err)
	}
	// Publication still uses the combined aggregate and upsert.
	if err := syncTelemetrySession(t.Context(), tx, &rolloutSources{}, i3Codex(1), i3Now); err != nil {
		t.Fatal(err)
	}
	log.on = false
	const (
		byState    = "telemetry_observations_state (state=?)"
		byPath     = "SEARCH e USING INDEX usage_events_source (source_path=?)"
		byThread   = "telemetry_observations_execution (<expr>=? AND state=?)"
		bySession  = "usage_events_client_session (client=? AND session_id=?)"
		byKey      = "(observation_key=?)"
		initSpan   = "VALUES('codex',?1,?2,?3,COALESCE((SELECT min(s.session_started_at)"
		earlyMerge = "WITH times(at)"
	)
	for _, want := range []struct{ name, fragment, lookup string }{
		{"pending observations", "WHERE lower(o.thread_id)=lower(?) AND o.state='pending'", byThread},
		{"missing contributions", "WHERE lower(o.thread_id)=lower(?) AND o.state = 'otel_owned'", byThread},
		{"support entry", "SELECT support_entry FROM telemetry_observations", byThread},
		{"promotion", "SET state='otel_owned'", byKey},
		{"marker span", "SELECT count(*), min(event_at)", bySession},
		{"ordinary billing aggregate", "WITH span(lo,hi,n) AS (SELECT min(e.event_at),max(e.event_at)", bySession},
		{"early billing aggregate", "SELECT min(e.event_at),max(e.event_at) FROM usage_events", bySession},
		{"legacy billing aggregate", "SELECT 'codex', e.session_id, min(e.event_at), max(e.event_at)", bySession},
		{"early billing merge events", earlyMerge, "SEARCH e USING INDEX sqlite_autoindex_usage_events_1 (event_key=?)"},
		{"early billing merge contributions", earlyMerge, "SEARCH c USING INDEX sqlite_autoindex_telemetry_contributions_2 (event_key=?)"},
		{"billing session initialization", initSpan, "SEARCH s"},
		{"active threads", "SELECT DISTINCT CASE WHEN length(thread_id)=36", byState},
		{"source executions", sourceRolloutFacts, byPath},
		{"stored executions", storedRolloutFacts, byPath},
		{"stored threads", storedRolloutThreadsSQL, byPath},
		{"stored paths", storedRolloutThreadsSQL, "USING COVERING INDEX usage_events_source (source_path>?)"},
		{"detached executions", detachedRolloutFacts, "SEARCH e USING INDEX sqlite_autoindex_usage_events_1 (event_key=?)"},
		{"conflict comparison", telemetryConflictsSQL, byThread},
		{"conflict marking", "SET state='conflict'", byThread},
		{"publication batch", "WHERE lower(o.thread_id)=?\n", byThread},
	} {
		matched := 0
		for query, args := range log.seen {
			if !strings.Contains(query, want.fragment) {
				continue
			}
			matched++
			plan := i3QueryPlan(t, base.DB, query, args...)
			if !strings.Contains(plan, want.lookup) {
				t.Errorf("%s does not use %s:\n%s", want.name, want.lookup, plan)
			}
			if i3TableScan.MatchString(plan) {
				t.Errorf("%s reads a whole table:\n%s", want.name, plan)
			}
			if want.fragment == initSpan && strings.Contains(strings.ToLower(query), "usage_events") {
				t.Errorf("%s reads usage events:\n%s\n%s", want.name, query, plan)
			}
		}
		if matched == 0 {
			t.Errorf("%s: %d executed statements match", want.name, matched)
		}
	}
}

// The single statement rolloutExecutions replaced. It read every Codex event
// for each thread and stays here only as the reference for equal results.
func i3SingleStatementExecutions(t *testing.T, tx *sql.Tx, thread string) []RolloutExecution {
	t.Helper()
	thread, valid := NormalizeThreadID(thread)
	if !valid {
		return nil
	}
	facts, err := appendRolloutFacts(context.Background(), tx, nil, thread, rolloutExecutionColumns+` FROM usage_events e
	LEFT JOIN usage_source_files s ON s.path=e.source_path
	LEFT JOIN usage_request_facts f ON f.event_key=e.event_key
	WHERE e.client='codex'
	  AND (e.input_tokens>0 OR e.cached_input_tokens>0 OR e.output_tokens>0 OR e.cache_write_tokens>0)
	  AND (e.event_key NOT GLOB 'codex:response:*' OR (`+measuredNativeExecution+`))
	  AND ((s.client='codex' AND s.source_kind='transcript' AND lower(s.thread_id)=?)
	    OR (s.path IS NULL AND (`+measuredNativeExecution+`) AND `+storedNativeExecutionThread+`)
	    OR (s.path IS NULL AND EXISTS(
	      SELECT 1 FROM usage_correction_evidence h
	      WHERE h.client='codex' AND h.kind='detached' AND h.evidence_key=e.event_key AND h.thread_id=?)))`, thread, thread, thread)
	if err != nil {
		t.Fatal(err)
	}
	return facts
}

func i3SortedFacts(facts []RolloutExecution) []RolloutExecution {
	facts = slices.Clone(facts)
	slices.SortFunc(facts, func(a, b RolloutExecution) int { return strings.Compare(a.EventKey, b.EventKey) })
	return facts
}

// Expected executions are listed by hand. The candidate layouts are the ones
// compared for usage_source_files; an index may only change the access path.
func TestI3SourceIndexKeepsRolloutEvidence(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s, err := Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db := s.DB
	upper := strings.ToUpper(i3Thread)
	for _, row := range []struct {
		path, session  string
		thread, client any
		kind           string
	}{
		{"lower", "parent", i3Thread, "codex", "transcript"},
		{"upper", "parent", upper, "codex", "transcript"},
		{"other-thread", i3Thread, i3Other, "codex", "transcript"},
		{"null-thread", i3Thread, nil, "codex", "transcript"},
		{"empty-thread", i3Thread, "", "codex", "transcript"},
		{"claude", i3Thread, i3Thread, "claude", "transcript"},
		{"unknown-client", i3Thread, i3Thread, nil, "transcript"},
		{"other-kind", i3Thread, i3Thread, "codex", ""},
		{"native", "parent", i3Thread, "codex", "transcript"},
		{"detached-with-source", i3Thread, i3Other, "codex", "transcript"},
	} {
		ownershipExec(t, db, i3SourceRow, row.path, row.session, row.thread, row.client, row.kind)
		client := "codex"
		if row.client == "claude" {
			client = "claude"
		}
		if row.path != "native" {
			ownershipExec(t, db, i3EventRow, "fact:"+row.path, client, row.session, "1", 13, row.path)
		}
	}
	// A second fact of one source, and one without any usage.
	ownershipExec(t, db, i3EventRow, "fact:lower-2", "codex", "parent", "2", 11, "lower")
	ownershipExec(t, db, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,source_path,source_offset) VALUES('fact:zero','codex','parent','3','2026-10-01T01:02:01Z','gpt-5','lower',9)`)
	ownershipExec(t, db, i3EventRow, "fact:orphan", "codex", i3Thread, "1", 13, "orphan")
	ownershipExec(t, db, i3EventRow, "otel:fact", "codex", i3Thread, "1", 13, "otel:fact")
	const native = "codex:response:"
	for _, row := range []struct {
		name, source, thread, scope string
		measured                    int
	}{
		{"measured", "native", i3Other, "execution", 1},
		{"unmeasured", "native", i3Thread, "execution", 0},
		{"projection", "native", i3Thread, "request", 1},
		{"named-by-other-source", "other-thread", i3Thread, "execution", 1},
		{"stored", "gone", upper, "execution", 1},
		{"stored-other", "gone", i3Other, "execution", 1},
		{"stored-unmeasured", "gone", i3Thread, "execution", 0},
		{"stored-projection", "gone", i3Thread, "request", 1},
		{"stored-empty", "gone", "", "execution", 1},
		{"stored-lower", "gone-2", i3Thread, "execution", 1},
		{"stored-upper", "gone-3", upper, "execution", 1},
	} {
		ownershipExec(t, db, i3EventRow, native+row.name, "codex", "parent", row.name, 13, row.source)
		i3NativeFacts(t, db, native+row.name, row.source, row.thread, row.scope, row.measured)
	}
	// Representations that name the thread for another place or kind, or no
	// thread at all, and one execution named twice.
	for name, representations := range map[string]string{
		"foreign":  `[{"Source":"elsewhere","Offset":5,"Kind":"execution","Thread":"` + i3Thread + `"},{"Source":"gone","Offset":6,"Kind":"execution","Thread":"` + i3Thread + `"},{"Source":"gone","Offset":5,"Kind":"request","Thread":"` + i3Thread + `"}]`,
		"null":     `[{"Source":"gone","Offset":5,"Kind":"execution","Thread":null},{"Source":"gone","Offset":5,"Kind":"execution"}]`,
		"repeated": `[{"Source":"gone","Offset":5,"Kind":"execution","Thread":"` + i3Thread + `"},{"Source":"gone","Offset":5,"Kind":"execution","Thread":"` + upper + `"}]`,
	} {
		ownershipExec(t, db, i3EventRow, native+name, "codex", "parent", name, 13, "gone")
		ownershipExec(t, db, `INSERT INTO usage_request_facts(event_key,facts_json) VALUES(?,json_object('codex_rollout',json_object('measured',1,'scope','execution','representations',json(?))))`, native+name, representations)
	}
	// Another client with the same thread, with and without a source row.
	ownershipExec(t, db, i3EventRow, native+"claude", "claude", "parent", "claude", 13, "gone")
	i3NativeFacts(t, db, native+"claude", "gone", i3Thread, "execution", 1)
	ownershipExec(t, db, i3EventRow, "fact:claude-codex", "codex", i3Thread, "2", 13, "claude")
	ownershipExec(t, db, i3EventRow, "fact:lower-claude", "claude", "parent", "2", 13, "lower")
	ownershipExec(t, db, i3EventRow, "fact:detached-claude", "claude", "parent", "2", 13, "detached-claude")
	ownershipExec(t, db, i3Detached, "fact:detached-claude", i3Thread, "detached-claude")
	ownershipExec(t, db, i3EventRow, "fact:detached-upper", "codex", "parent", "2", 13, "detached-upper")
	ownershipExec(t, db, i3Detached, "fact:detached-upper", upper, "detached-upper")
	ownershipExec(t, db, i3Detached, "fact:no-event", i3Thread, "no-event")
	ownershipExec(t, db, i3Detached, native+"stored-unmeasured", i3Thread, "gone")
	ownershipExec(t, db, i3EventRow, "fact:alias", "codex", "parent", "2", 13, "alias")
	ownershipExec(t, db, `INSERT INTO usage_correction_evidence(client,kind,evidence_key,thread_id,range_start,range_end,source_path,record_family) VALUES('codex','alias','fact:alias',?,5,6,'alias','f'),('claude','detached','fact:alias',?,5,6,'alias','f')`, i3Thread, i3Thread)
	for key, thread := range map[string]string{"detached": i3Thread, "detached-other": i3Other, "detached-with-source": i3Thread} {
		if key != "detached-with-source" {
			ownershipExec(t, db, i3EventRow, "fact:"+key, "codex", "parent", key, 13, key)
		}
		ownershipExec(t, db, i3Detached, "fact:"+key, thread, key)
	}
	// Both checkpoint-free arms can name one event; it is still one execution.
	ownershipExec(t, db, `INSERT INTO usage_correction_evidence(client,kind,evidence_key,thread_id,range_start,range_end,source_path,record_family) VALUES('codex','detached','codex:response:stored',?,5,6,'gone','f')`, i3Thread)

	want := []string{native + "measured", native + "repeated", native + "stored", native + "stored-lower", native + "stored-upper", "fact:detached", "fact:lower", "fact:lower-2", "fact:upper"}
	check := func(label, thread string, want []string) {
		t.Helper()
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		facts, err := rolloutExecutions(context.Background(), tx, &rolloutSources{}, thread)
		if err != nil {
			t.Fatal(err)
		}
		if old := i3SingleStatementExecutions(t, tx, thread); !slices.Equal(i3SortedFacts(facts), i3SortedFacts(old)) {
			t.Errorf("%s: executions=%+v single statement=%+v", label, facts, old)
		}
		var got []string
		for _, fact := range facts {
			got = append(got, fact.EventKey)
			input := int64(13)
			if fact.EventKey == "fact:lower-2" {
				input = 11
			}
			if fact.Thread != i3Thread && fact.Thread != i3Codex(9) || fact.Session != "parent" || fact.Offset != 5 || fact.Model != "gpt-5" || fact.EventAt != "2026-10-01T01:02:01Z" ||
				fact.Input != input || fact.CachedInput != 3 || fact.Output != 7 || fact.Write != 2 || fact.Read+fact.Creation+fact.Write5m+fact.Write1h != 0 {
				t.Errorf("%s: %+v", label, fact)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: executions=%q want %q", label, got, want)
		}
	}
	for _, layout := range []struct{ name, create, drop string }{
		{"current", "", ""},
		{"single", `CREATE INDEX i3_probe ON usage_source_files(lower(thread_id))`, `DROP INDEX i3_probe`},
		{"composite", `CREATE INDEX i3_probe ON usage_source_files(client,source_kind,lower(thread_id))`, `DROP INDEX i3_probe`},
		{"unindexed", `DROP INDEX usage_events_client_session; DROP INDEX usage_events_source`, ""},
	} {
		if layout.create != "" {
			ownershipExec(t, db, layout.create)
		}
		check(layout.name, i3Thread, want)
		check(layout.name+" upper", upper, want)
		check(layout.name+" miss", i3Codex(9), nil)
		check(layout.name+" invalid", "", nil)
		if layout.drop != "" {
			ownershipExec(t, db, layout.drop)
		}
	}
}

// i3ColumnsRow is a stored usage row with a value of its own in every column.
const i3ColumnsRow = `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,cache_write_5m_tokens,cache_write_1h_tokens,cache_write_tokens,source_path,source_offset)
 VALUES(?,'codex',?,?,?,?,?,?,?,?,?,?,?,?,?,?)`

// Each place that can hold an execution returns every column as stored. The
// expected values are written out, not read with the statements under test.
func TestI3SourceIndexReadsEveryColumn(t *testing.T) {
	s, err := Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db := s.DB
	ownershipExec(t, db, i3SourceRow, "present", "parent", i3Thread, "codex", "transcript")
	ownershipExec(t, db, i3ColumnsRow, "legacy", "session-1", "turn-1", "2026-10-01T01:02:01Z", "model-1", 101, 102, 103, 104, 105, 106, 107, 108, "present", 109)
	ownershipExec(t, db, i3ColumnsRow, "codex:response:digest-2:execution", "session-2", "turn-2", "2026-10-01T01:02:02Z", "model-2", 201, 202, 203, 204, 205, 206, 207, 208, "gone", 209)
	ownershipExec(t, db, `INSERT INTO usage_request_facts(event_key,facts_json) VALUES('codex:response:digest-2:execution',json_object('codex_rollout',json_object('measured',1,'scope','execution',
 'representations',json_array(json_object('Source','gone','Offset',209,'Kind','execution','Thread',?)))))`, i3Thread)
	ownershipExec(t, db, i3ColumnsRow, "removed", "session-3", "turn-3", "2026-10-01T01:02:03Z", "model-3", 301, 302, 303, 304, 305, 306, 307, 308, "detached", 309)
	ownershipExec(t, db, i3Detached, "removed", i3Thread, "detached")
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	got, err := rolloutExecutions(context.Background(), tx, &rolloutSources{}, i3Thread)
	if err != nil {
		t.Fatal(err)
	}
	want := []RolloutExecution{
		{Thread: i3Thread, ResponseDigest: "digest-2", Source: "gone", EventKey: "codex:response:digest-2:execution", Offset: 209, UsageEvidenceVector: UsageEvidenceVector{
			Session: "session-2", Model: "model-2", EventAt: "2026-10-01T01:02:02Z", Input: 201, CachedInput: 202, Output: 203, Read: 204, Creation: 205, Write5m: 206, Write1h: 207, Write: 208}},
		{Thread: i3Thread, Source: "present", EventKey: "legacy", Offset: 109, UsageEvidenceVector: UsageEvidenceVector{
			Session: "session-1", Model: "model-1", EventAt: "2026-10-01T01:02:01Z", Input: 101, CachedInput: 102, Output: 103, Read: 104, Creation: 105, Write5m: 106, Write1h: 107, Write: 108}},
		{Thread: i3Thread, Source: "detached", EventKey: "removed", Offset: 309, UsageEvidenceVector: UsageEvidenceVector{
			Session: "session-3", Model: "model-3", EventAt: "2026-10-01T01:02:03Z", Input: 301, CachedInput: 302, Output: 303, Read: 304, Creation: 305, Write5m: 306, Write1h: 307, Write: 308}},
	}
	if got = i3SortedFacts(got); !slices.Equal(got, want) {
		t.Fatalf("executions:\n%+v\nwant:\n%+v", got, want)
	}
}

// Every way an observation can meet rollout evidence, compared as whole rows.
// Threads 1 to 5: an equal response taken over, the same response with another
// count, an observation without a response ID, an equal response whose source is
// gone, and a detached execution that proves neither. Response digests and
// pending keys were computed outside this package.
func TestI3SourceIndexOutcomesKeepEveryRow(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s, err := Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db, ctx := s.DB, context.Background()
	i3Inventory(t, db)
	const (
		digestA = "7f1da183ec486d906e39f500b39e8244fa74ae68b26a776d5d158e325c65a4e7"
		digestB = "b1f6ffd73b945a309369c7d32f45c25ca96c32f4c87e6e5f9154f8f60ff4d731"
		digestD = "825aff137fdf0f884ed38f83438ae7b811a3fa717c3871e45e36510e886ffefd"
		eventA  = "codex:response:" + digestA + ":execution:019a1234-abcd-7000-8000-000000000001"
		eventB  = "codex:response:" + digestB + ":execution:019a1234-abcd-7000-8000-000000000002"
		eventD  = "codex:response:" + digestD + ":execution:019a1234-abcd-7000-8000-000000000004"
		observe = `INSERT INTO telemetry_observations(observation_key,source,producer,producer_version,originator,event_name,event_kind,transport,record_at,observed_at,received_at,model,response_id,request_id,attempt_id,thread_id,source_class,input_tokens,cached_tokens,output_tokens,cache_write_tokens,metered,support_entry,state,reason)
 VALUES(?,'import','codex_exec','0.169.0','codex_exec','codex.sse_event','response.completed','sse',?,'','2026-10-01T02:00:00Z',?,?,'','',?,'',?,?,?,?,1,'','pending','')`
	)
	settle := func(want TelemetrySettleResult) {
		t.Helper()
		if got, err := s.SettleTelemetry(ctx, i3Now, time.Minute); err != nil || got != want {
			t.Fatalf("settle=%+v err=%v want %+v", got, err, want)
		}
	}
	ownershipExec(t, db, observe, "a", "2026-10-01T01:00:01Z", "model-a", "resp-a", i3Codex(1), 11, 12, 13, 18)
	ownershipExec(t, db, observe, "b", "2026-10-01T01:00:02Z", "model-b", "resp-b", i3Codex(2), 21, 22, 23, 28)
	settle(TelemetrySettleResult{Owned: 2, Restored: 2, Changed: true})
	// Counted rows carry the components an observation cannot name as well.
	ownershipExec(t, db, `UPDATE usage_events SET cache_read_tokens=14,cache_creation_tokens=15,cache_write_5m_tokens=16,cache_write_1h_tokens=17 WHERE event_key='otel:a';
 UPDATE usage_events SET cache_read_tokens=24,cache_creation_tokens=25,cache_write_5m_tokens=26,cache_write_1h_tokens=27 WHERE event_key='otel:b'`)
	ownershipExec(t, db, observe, "c", "2026-10-01T01:00:03Z", "model-c", "", i3Codex(3), 31, 32, 33, 38)
	ownershipExec(t, db, observe, "d", "2026-10-01T01:00:04Z", "model-d", "resp-d", i3Codex(4), 41, 42, 43, 48)
	ownershipExec(t, db, observe, "e", "2026-10-01T01:00:05Z", "model-e", "resp-e", i3Codex(5), 51, 52, 53, 58)

	publish := func(thread string, admitted bool, session string, fact RolloutExecution) {
		t.Helper()
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		batch, err := BeginRolloutSettlement(ctx, tx, thread)
		if err != nil {
			t.Fatal(err)
		}
		admit, previous, err := batch.Admit(ctx, tx, fact)
		if err != nil || admit != admitted || previous != session {
			t.Fatalf("%s: admitted=%t previous=%q err=%v", fact.EventKey, admit, previous, err)
		}
		i3Run(t, tx, i3SourceRow, fact.Source, "parent", thread, "codex", "transcript")
		if admit {
			i3Run(t, tx, i3ColumnsRow, fact.EventKey, fact.Session, "turn", fact.EventAt, fact.Model, fact.Input, fact.CachedInput, fact.Output, fact.Read, fact.Creation, fact.Write5m, fact.Write1h, fact.Write, fact.Source, fact.Offset)
			i3Run(t, tx, `INSERT INTO usage_request_facts(event_key,facts_json) VALUES(?,'{"codex_rollout":{"scope":"execution","measured":true}}')`, fact.EventKey)
		}
		if err := batch.Finalize(ctx, tx, i3Now); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	publish(i3Codex(1), true, i3Codex(1), RolloutExecution{Thread: i3Codex(1), ResponseDigest: digestA, Source: "path-a", EventKey: eventA, Offset: 40, Family: "codex_response",
		UsageEvidenceVector: UsageEvidenceVector{Session: "billing-a", Model: "model-a", EventAt: "2026-10-01T03:00:01Z", Input: 11, CachedInput: 12, Output: 13, Read: 14, Creation: 15, Write5m: 16, Write1h: 17, Write: 18}})
	// Only cache creation differs from what was counted.
	publish(i3Codex(2), false, "", RolloutExecution{Thread: i3Codex(2), ResponseDigest: digestB, Source: "path-b", EventKey: eventB, Offset: 50, Family: "codex_response", ReadGeneration: "generation-b",
		UsageEvidenceVector: UsageEvidenceVector{Session: "billing-b", Model: "model-b", EventAt: "2026-10-01T03:00:02Z", Input: 21, CachedInput: 22, Output: 23, Read: 24, Creation: 29, Write5m: 26, Write1h: 27, Write: 28}})
	publish(i3Codex(3), true, "", RolloutExecution{Thread: i3Codex(3), ResponseDigest: "digest-c", Source: "path-c", EventKey: "codex:response:digest-c:execution", Offset: 60, Family: "codex_response",
		UsageEvidenceVector: UsageEvidenceVector{Session: "billing-c", Model: "other-c", EventAt: "2026-10-01T03:00:03Z", Input: 61, CachedInput: 62, Output: 63, Read: 64, Creation: 65, Write5m: 66, Write1h: 67, Write: 68}})
	// A pending observation names four components; the others must be absent.
	ownershipExec(t, db, i3ColumnsRow, eventD, "billing-d", "turn", "2026-10-01T03:00:04Z", "model-d", 41, 42, 43, 0, 0, 0, 0, 48, "path-d", 70)
	ownershipExec(t, db, `INSERT INTO usage_request_facts(event_key,facts_json) VALUES(?,json_object('codex_rollout',json_object('measured',1,'scope','execution',
 'representations',json_array(json_object('Source','path-d','Offset',70,'Kind','execution','Thread',?)))))`, eventD, i3Codex(4))
	ownershipExec(t, db, i3ColumnsRow, "legacy-e", "billing-e", "turn", "2026-10-01T03:00:05Z", "model-e", 71, 72, 73, 74, 75, 76, 77, 78, "path-e", 80)
	ownershipExec(t, db, i3Detached, "legacy-e", i3Codex(5), "path-e")

	want := strings.Join([]string{
		"contribution b otel:b",
		"event " + eventA + " billing-a turn 2026-10-01T03:00:01Z model-a 11 12 13 14 15 16 17 18 path-a 40",
		"event " + eventD + " billing-d turn 2026-10-01T03:00:04Z model-d 41 42 43 0 0 0 0 48 path-d 70",
		"event codex:response:digest-c:execution billing-c turn 2026-10-01T03:00:03Z other-c 61 62 63 64 65 66 67 68 path-c 60",
		"event legacy-e billing-e turn 2026-10-01T03:00:05Z model-e 71 72 73 74 75 76 77 78 path-e 80",
		"event otel:b 019a1234-abcd-7000-8000-000000000002 b 2026-10-01T01:00:02Z model-b 21 22 23 24 25 26 27 28 otel:b 0",
		"evidence alias otel:a v1 019a1234-abcd-7000-8000-000000000001 40-41 path-a >" + eventA + " codex_response " + digestA + " [] p0",
		"evidence detached legacy-e v1 019a1234-abcd-7000-8000-000000000005 5-6 path-e > f  [] p0",
		`evidence pending 9c3b7112342f360520feb691506b716d02f15f046078f16dce3ce675424bfa2b v1 019a1234-abcd-7000-8000-000000000005 0-1 otel:e otel:e> codex_otel c777b6afa1def2fa0335b2edac2c022c31054503b2b29912c1271a439013922d ["legacy-e"] p1`,
		`evidence pending ebcdf87cae789ee3a41ac6697fa608bb62718884e2836f26ebe42959a30158bf v1 019a1234-abcd-7000-8000-000000000002 50-51 path-b ` + eventB + `> codex_response ` + digestB + ` ["otel:b"] p1generation-b`,
		"marker codex 019a1234-abcd-7000-8000-000000000002 codex-otel-background model-b 2026-10-01T01:00:02Z 2026-10-01T01:00:02Z  2026-10-03T00:00:00Z",
		"observation a jsonl_owned jsonl_equivalent_execution",
		"observation b otel_owned no_jsonl_evidence",
		"observation c jsonl_owned jsonl_overlap_suppressed",
		"observation d jsonl_owned jsonl_equivalent_execution",
		"observation e pending ",
		"session codex 019a1234-abcd-7000-8000-000000000002 2026-10-01T01:00:02Z 2026-10-01T01:00:02Z",
	}, "\n")
	candidates := strings.Join([]string{
		`["2026-10-01T01:00:05Z","019a1234-abcd-7000-8000-000000000005","model-e",51,52,53,0,0,0,0,58]`,
		`["2026-10-01T03:00:02Z","billing-b","model-b",21,22,23,24,29,26,27,28]`,
	}, "\n")
	for range 2 {
		settle(TelemetrySettleResult{})
		if got := i3Dump(t, db, `SELECT 'observation '||observation_key||' '||state||' '||reason FROM telemetry_observations
 UNION ALL SELECT 'contribution '||observation_key||' '||event_key FROM telemetry_contributions
 UNION ALL SELECT 'event '||event_key||' '||session_id||' '||event_id||' '||event_at||' '||model||' '||input_tokens||' '||cached_input_tokens||' '||output_tokens||' '||cache_read_tokens||' '||cache_creation_tokens||' '||cache_write_5m_tokens||' '||cache_write_1h_tokens||' '||cache_write_tokens||' '||source_path||' '||source_offset FROM usage_events
 UNION ALL SELECT 'evidence '||kind||' '||evidence_key||' v'||evidence_version||' '||thread_id||' '||range_start||'-'||range_end||' '||source_path||' '||candidate_key||'>'||canonical_key||' '||record_family||' '||source_evidence||' '||old_keys||' p'||proof_revision||read_generation FROM usage_correction_evidence
 UNION ALL SELECT 'marker '||client||' '||session_id||' '||source_kind||' '||model||' '||first_at||' '||last_at||' '||support_entry||' '||settled_at FROM telemetry_sessions
 UNION ALL SELECT 'session '||client||' '||session_id||' '||first_at||' '||last_at FROM usage_sessions`); got != want {
			t.Fatalf("ledger:\n%s\nwant:\n%s", got, want)
		}
		if got := i3Dump(t, db, `SELECT json_array(json_extract(candidate_json,'$.EventAt'),json_extract(candidate_json,'$.Session'),json_extract(candidate_json,'$.Model'),json_extract(candidate_json,'$.Input'),json_extract(candidate_json,'$.CachedInput'),
 json_extract(candidate_json,'$.Output'),json_extract(candidate_json,'$.Read'),json_extract(candidate_json,'$.Creation'),json_extract(candidate_json,'$.Write5m'),json_extract(candidate_json,'$.Write1h'),json_extract(candidate_json,'$.Write'))
 FROM usage_correction_evidence WHERE kind='pending'`); got != candidates {
			t.Fatalf("candidates:\n%s\nwant:\n%s", got, candidates)
		}
	}
}

// The same input settles to the same ledger with and without the indexes the
// plans above rely on.
func TestI3SourceIndexSettlesLikeUnindexed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const ledger = `SELECT 'observation '||observation_key||' '||state||' '||reason FROM telemetry_observations
 UNION ALL SELECT 'contribution '||observation_key||' '||event_key FROM telemetry_contributions
 UNION ALL SELECT 'event '||event_key||' '||session_id||' '||event_at||' '||input_tokens||' '||cached_input_tokens||' '||output_tokens||' '||cache_write_tokens FROM usage_events
 UNION ALL SELECT 'marker '||session_id||' '||model||' '||first_at||' '||last_at FROM telemetry_sessions
 UNION ALL SELECT 'session '||client||' '||session_id||' '||first_at||' '||last_at FROM usage_sessions
 UNION ALL SELECT 'evidence '||kind||' '||thread_id||' '||candidate_key||' '||old_keys FROM usage_correction_evidence`
	run := func(drop bool) string {
		s, err := Open(context.Background(), t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		db := s.DB
		if drop {
			ownershipExec(t, db, `DROP INDEX telemetry_observations_thread; DROP INDEX telemetry_observations_state;
 DROP INDEX usage_events_client_session; DROP INDEX usage_events_source`)
		}
		i3Inventory(t, db)
		for n := 1; n <= 5; n++ {
			i3PendingFor(t, db, fmt.Sprint(n), i3Codex(n))
		}
		i3PendingFor(t, db, "6", i3Codex(1)) // a second observation of one thread
		// Thread 2 has the equal execution, thread 3 an unproved overlap. The
		// Claude and unknown rows of threads 4 and 5 are no Codex evidence.
		ownershipExec(t, db, i3SourceRow, "two", "parent", i3Codex(2), "codex", "transcript")
		key := "codex:response:" + telemetryResponseDigest("2") + ":execution"
		ownershipExec(t, db, i3EventRow, key, "codex", "parent", "two", 13, "two")
		i3NativeFacts(t, db, key, "two", i3Codex(2), "execution", 1)
		ownershipExec(t, db, i3SourceRow, "three", "parent", i3Codex(3), "codex", "transcript")
		ownershipExec(t, db, i3EventRow, "legacy", "codex", "parent", "three", 13, "three")
		ownershipExec(t, db, i3SourceRow, "four", i3Codex(4), i3Codex(4), "claude", "transcript")
		ownershipExec(t, db, i3EventRow, "claude", "claude", i3Codex(4), "four", 13, "four")
		ownershipExec(t, db, i3SourceRow, "five", i3Codex(5), i3Codex(5), nil, "")
		for _, want := range []TelemetrySettleResult{{Owned: 4, Restored: 4, Changed: true}, {}} {
			got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute)
			if err != nil || got != want {
				t.Fatalf("dropped=%t settle=%+v err=%v want %+v", drop, got, err, want)
			}
		}
		for key, state := range map[string]string{"1": "otel_owned", "2": "jsonl_owned", "3": "pending", "4": "otel_owned", "5": "otel_owned", "6": "otel_owned"} {
			if ownershipCount(t, db, `SELECT count(*) FROM telemetry_observations WHERE observation_key=? AND state=?`, key, state) != 1 {
				t.Errorf("dropped=%t: observation %s is not %s", drop, key, state)
			}
		}
		return i3Dump(t, db, ledger)
	}
	if indexed, plain := run(false), run(true); indexed != plain {
		t.Fatalf("indexed:\n%s\nunindexed:\n%s", indexed, plain)
	}
}

type i3Execer interface {
	Exec(string, ...any) (sql.Result, error)
}

func i3Run(t *testing.T, db i3Execer, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

const i3NoIDPending = `INSERT INTO telemetry_observations(observation_key,source,producer,producer_version,originator,event_name,event_kind,transport,record_at,observed_at,received_at,model,response_id,request_id,attempt_id,thread_id,source_class,input_tokens,cached_tokens,output_tokens,cache_write_tokens,metered,support_entry,state,reason)
 VALUES(?,'import','codex_exec','0.169.0','codex_exec','codex.sse_event','response.completed','sse','','','2026-10-01T01:02:03Z','gpt-5','','','',?,'',13,3,7,2,1,'','pending','')`

// i3EvidenceSteps move one execution of a thread through every place that can
// prove it. An observation without a response ID is suppressed exactly while
// one of them does.
var i3EvidenceSteps = []struct {
	name       string
	suppressed bool
	apply      func(*testing.T, i3Execer, string)
}{
	{"none", false, func(*testing.T, i3Execer, string) {}},
	{"source", true, func(t *testing.T, db i3Execer, thread string) {
		i3Run(t, db, i3SourceRow, "path:"+thread, "parent", thread, "codex", "transcript")
		i3Run(t, db, i3EventRow, "fact:"+thread, "codex", "parent", thread, 13, "path:"+thread)
	}},
	{"source of another client", false, func(t *testing.T, db i3Execer, thread string) {
		i3Run(t, db, `UPDATE usage_source_files SET client='claude' WHERE path=?`, "path:"+thread)
	}},
	{"orphan", false, func(t *testing.T, db i3Execer, thread string) {
		i3Run(t, db, `DELETE FROM usage_source_files WHERE path=?`, "path:"+thread)
	}},
	{"detached", true, func(t *testing.T, db i3Execer, thread string) {
		i3Run(t, db, i3Detached, "fact:"+thread, thread, "path:"+thread)
	}},
	{"evidence of another thread", false, func(t *testing.T, db i3Execer, thread string) {
		i3Run(t, db, `UPDATE usage_correction_evidence SET thread_id=? WHERE evidence_key=?`, i3Codex(99), "fact:"+thread)
	}},
	{"stored", true, func(t *testing.T, db i3Execer, thread string) {
		i3Run(t, db, i3EventRow, "codex:response:"+thread, "codex", "parent", "native", 13, "path:"+thread)
		i3Run(t, db, `INSERT INTO usage_request_facts(event_key,facts_json) VALUES(?,json_object('codex_rollout',json_object('measured',1,'scope','execution',
 'representations',json_array(json_object('Source',?,'Offset',5,'Kind','execution','Thread',?)))))`, "codex:response:"+thread, "path:"+thread, thread)
	}},
}

func i3CheckSuppressed(t *testing.T, db interface {
	QueryRow(string, ...any) *sql.Row
}, step, key string, suppressed bool) {
	t.Helper()
	var state, reason string
	if err := db.QueryRow(`SELECT state,reason FROM telemetry_observations WHERE observation_key=?`, key).Scan(&state, &reason); err != nil {
		t.Fatal(err)
	}
	if got := state == "jsonl_owned" && reason == "jsonl_overlap_suppressed"; got != suppressed {
		t.Errorf("%s: observation %s is %s/%s, suppressed want %t", step, key, state, reason, suppressed)
	}
}

// Publications of one transaction follow each other's writes: a source scan
// commits many sources together, and each resolves its evidence anew.
func TestI3SourceIndexPublicationSeesItsOwnWrites(t *testing.T) {
	s, err := Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i, step := range i3EvidenceSteps {
		key := fmt.Sprint("p", i)
		i3Run(t, tx, i3NoIDPending, key, i3Thread)
		batch, err := BeginRolloutSettlement(ctx, tx, i3Thread)
		if err != nil {
			t.Fatal(err)
		}
		step.apply(t, tx, i3Thread)
		if err := batch.Finalize(ctx, tx, i3Now); err != nil {
			t.Fatal(err)
		}
		i3CheckSuppressed(t, tx, step.name, key, step.suppressed)
		i3Run(t, tx, `DELETE FROM telemetry_observations`)
	}
}

// One batch covers several threads with one view; the next batch sees what was
// committed in between. Imported records are compared as they arrive, local
// ones only by the recount.
func TestI3SourceIndexReceptionFollowsCommittedEvidence(t *testing.T) {
	s, err := Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	one := int64(1)
	for i, step := range i3EvidenceSteps {
		var batch []TelemetryObservation
		for n := 1; n <= 3; n++ {
			// Thread 3 never has evidence and thread 2 is read after a miss.
			if n != 3 {
				step.apply(t, s.DB, i3Codex(n))
			}
			batch = append([]TelemetryObservation{{Key: fmt.Sprintf("r%d-%d", i, n), Source: "import", ThreadID: strings.ToUpper(i3Codex(n)), ReceivedAt: "2026-10-01T01:02:03Z",
				Model: "gpt-5", Metered: true, InputTokens: &one, OutputTokens: &one, State: "pending"}}, batch...)
		}
		if result, err := s.ApplyTelemetryObservations(context.Background(), batch, nil, nil); err != nil || result.Inserted != 3 {
			t.Fatalf("%s: %+v err=%v", step.name, result, err)
		}
		for n := 1; n <= 3; n++ {
			i3CheckSuppressed(t, s.DB, step.name, fmt.Sprintf("r%d-%d", i, n), step.suppressed && n != 3)
		}
	}
}

func TestI3SourceIndexSettlementFollowsCommittedEvidence(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s, err := Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// No inventory: an observation without evidence stays pending.
	for i, step := range i3EvidenceSteps {
		for n := 1; n <= 3; n++ {
			if n != 1 { // the first thread read has no evidence
				step.apply(t, s.DB, i3Codex(n))
			}
			i3Run(t, s.DB, i3NoIDPending, fmt.Sprintf("s%d-%d", i, n), i3Codex(n))
		}
		if got, err := s.SettleTelemetry(context.Background(), i3Now, time.Minute); err != nil || got != (TelemetrySettleResult{}) {
			t.Fatalf("%s: settle=%+v err=%v", step.name, got, err)
		}
		for n := 1; n <= 3; n++ {
			i3CheckSuppressed(t, s.DB, step.name, fmt.Sprintf("s%d-%d", i, n), step.suppressed && n != 1)
		}
		i3Run(t, s.DB, `DELETE FROM telemetry_observations`)
	}
}

// The comparison lists the states it reads. This takes the admitted states
// from the table itself, so a new one has to be placed on either side here.
func TestI3SourceIndexConflictStatesCoverTheTable(t *testing.T) {
	s, err := Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var table string
	if err := s.DB.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='telemetry_observations'`).Scan(&table); err != nil {
		t.Fatal(err)
	}
	check := regexp.MustCompile(`CHECK\(state IN \(([^)]*)\)\)`).FindStringSubmatch(table)
	if check == nil {
		t.Fatalf("no state constraint in %s", table)
	}
	var states []string
	for _, state := range strings.Split(check[1], ",") {
		states = append(states, strings.Trim(strings.TrimSpace(state), "'"))
	}
	compared := map[string]bool{"capture_only": true, "pending": true, "otel_owned": true, "conflict": true}
	skipped := map[string]bool{"invalid": true, "unmetered": true, "jsonl_owned": true}
	if len(states) != len(compared)+len(skipped) {
		t.Errorf("states %q: decide whether telemetryConflictsSQL compares the new one", states)
	}
	excluding := strings.Replace(telemetryConflictsSQL, "state IN ('capture_only','pending','otel_owned','conflict')", "state NOT IN ('invalid','unmetered','jsonl_owned')", 1)
	if excluding == telemetryConflictsSQL {
		t.Fatal("telemetryConflictsSQL has another state predicate")
	}
	seven, eight := int64(7), int64(8)
	for _, state := range states {
		if compared[state] == skipped[state] {
			t.Errorf("state %q is not decided", state)
		}
		i3PendingFor(t, s.DB, "1", strings.ToUpper(i3Thread))
		i3Run(t, s.DB, `UPDATE telemetry_observations SET state=?`, state)
		tx, err := s.DB.Begin()
		if err != nil {
			t.Fatal(err)
		}
		other := TelemetryObservation{ThreadID: i3Thread, RecordAt: "2026-10-01T01:02:01Z", ResponseID: "1", InputTokens: &eight, OutputTokens: &seven}
		if got, err := telemetryConflicts(context.Background(), tx, other); err != nil || got != compared[state] {
			t.Errorf("%s: conflict=%t want %t err=%v", state, got, compared[state], err)
		}
		args := []any{other.ThreadID, other.RecordAt, other.ResponseID, "", ""}
		var listed, rest int
		if err := tx.QueryRow(`SELECT (SELECT count(*) FROM (`+telemetryConflictsSQL+`)),(SELECT count(*) FROM (`+excluding+`))`, append(args, args...)...).Scan(&listed, &rest); err != nil || listed != rest {
			t.Errorf("%s: listed=%d excluding=%d err=%v", state, listed, rest, err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		i3Run(t, s.DB, `DELETE FROM telemetry_observations`)
	}
}
