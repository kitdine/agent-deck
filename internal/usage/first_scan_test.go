package usage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"modernc.org/sqlite"
)

// recordStatements reopens the store of s so that every statement is recorded.
func recordStatements(t *testing.T, s *Service) *[]string {
	t.Helper()
	var path string
	if err := s.Store.DB.QueryRow(`SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&path); err != nil {
		t.Fatal(err)
	}
	seen := new([]string)
	name := fmt.Sprintf("agentdeck-first-scan-%p", seen)
	sql.Register(name, &statementDriver{seen: seen})
	db, err := sql.Open(name, "file:"+path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	s.Store.DB = db
	return seen
}

type statementDriver struct{ seen *[]string }

func (d *statementDriver) Open(name string) (driver.Conn, error) {
	conn, err := (&sqlite.Driver{}).Open(name)
	return &statementConn{conn, d.seen}, err
}

type statementConn struct {
	driver.Conn
	seen *[]string
}

func (c *statementConn) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	return c.Conn.(driver.ConnBeginTx).BeginTx(ctx, options)
}

func (c *statementConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	*c.seen = append(*c.seen, query)
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
}

func (c *statementConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	*c.seen = append(*c.seen, query)
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
}

func countStatements(seen []string, prefix string) int {
	return len(slices.DeleteFunc(slices.Clone(seen), func(q string) bool { return !strings.HasPrefix(q, prefix) }))
}

const firstScanAliases = `SELECT evidence_key,thread_id,range_start,range_end,source_path,canonical_key,record_family,source_evidence
  FROM usage_correction_evidence WHERE client='codex' AND kind='alias'`

// A source of double writes is stored in batches, on its first scan and when it
// grows. A run range over the source, here of another client's run, makes the
// ledger store the same responses one at a time; both must give the same rows.
func TestI3FirstScanStoresDoubleWritesInBatches(t *testing.T) {
	const first, more = 130, 60
	home := t.TempDir()
	open := func(perResponse bool) *Service {
		s := openIdentityService(t, t.TempDir())
		s.Home = home
		if perResponse {
			identityExec(t, s, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at) VALUES(1,'claude','relay','1','2026-10-01T00:00:00Z')`)
			identityExec(t, s, `INSERT INTO usage_run_sources(run_id,path,start_offset,start_hash) VALUES(1,?,0,'')`, treePath(s, "dual"))
		}
		return s
	}
	batched, single := open(false), open(true)
	seen := recordStatements(t, batched)
	path := treePath(batched, "dual")
	total := int64(0)
	records := func(from, to int) []string {
		var out []string
		for i := from; i < to; i++ {
			total += int64(i + 1)
			one, sum := treeTokens(int64(i+1), 0, 0), treeTokens(total, 0, 0)
			out = append(out, treeUsage(t, treeParent, treeParent, "turn", "turn", fmt.Sprintf("r%03d", i), "gpt-5.4", one, sum), treeLegacy(t, one, sum))
		}
		return out
	}
	check := func(responses int) {
		t.Helper()
		// Digests and counts are computed here, not read from the ledger.
		var events, want []string
		for i := range responses {
			digest := fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "r%03d", i)))
			want = append(want, fmt.Sprintf("%s%s:execution:%s %s turn %d %s", codexResponsePrefix, digest, treeParent, treeParent, i+1, path))
		}
		slices.Sort(want)
		for _, s := range []*Service{batched, single} {
			events = tableRows(t, s, `SELECT event_key||' '||session_id||' '||event_id||' '||input_tokens||' '||source_path FROM usage_events`)
			if !slices.Equal(events, want) {
				t.Fatalf("events %v\nwant %v", events, want)
			}
		}
		for _, query := range []string{firstScanAliases,
			`SELECT * FROM usage_request_facts ORDER BY event_key`,
			`SELECT client,session_id,first_at,last_at FROM usage_sessions ORDER BY 1,2`,
			`SELECT * FROM usage_run_bindings`} {
			got, slow := tableRows(t, batched, query), tableRows(t, single, query)
			if !slices.Equal(got, slow) {
				t.Fatalf("batched %v\none at a time %v", got, slow)
			}
			if query == firstScanAliases && len(got) != responses {
				t.Fatalf("%d aliases, want %d", len(got), responses)
			}
		}
	}
	scan := func(responses, added int) {
		t.Helper()
		*seen = nil
		if a, b := scanFacts(t, batched), scanFacts(t, single); a["imported"] != added || b["imported"] != added || a["updated"] != b["updated"] {
			t.Fatalf("batched %v, one at a time %v, want %d imported", a, b, added)
		}
		for _, table := range []string{"usage_events", "usage_request_facts", "usage_correction_evidence"} {
			if n, limit := countStatements(*seen, "INSERT INTO "+table+"("), (added+47)/48; n != limit {
				t.Errorf("%s took %d inserts for %d responses, want %d", table, n, added, limit)
			}
		}
		check(responses)
	}
	writeSource(t, path, append([]string{treeMeta(t, treeParent, treeParent, nil), treeContext(t, "turn", "turn", "gpt-5.4")}, records(0, first)...)...)
	scan(first, first)
	appendSource(t, path, records(first, first+more)...)
	scan(first+more, more)
}

// A run over part of a source it has not been scanned for yet owns exactly the
// double writes in its range.
func TestI3FirstScanDoubleWritesKeepTheirRun(t *testing.T) {
	s := identityService(t)
	lines := []string{treeMeta(t, treeParent, treeParent, nil), treeContext(t, "turn", "turn", "gpt-5.4")}
	total, end := int64(0), 0
	for i := range 4 {
		if i == 2 {
			end = len(strings.Join(lines, "\n")) + 1
		}
		total += int64(i + 1)
		one, sum := treeTokens(int64(i+1), 0, 0), treeTokens(total, 0, 0)
		lines = append(lines, treeUsage(t, treeParent, treeParent, "turn", "turn", fmt.Sprintf("r%d", i), "gpt-5.4", one, sum), treeLegacy(t, one, sum))
	}
	writeSource(t, treePath(s, "dual"), lines...)
	identityExec(t, s, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at) VALUES
	  (3,'codex','relay','1','2026-10-01T00:00:00Z'),(5,'claude','relay','1','2026-10-01T00:00:00Z'),(7,'codex','relay','1','2026-10-01T00:00:00Z')`)
	// Run 3 knows another source only, and run 5 is another client's.
	identityExec(t, s, `INSERT INTO usage_run_sources(run_id,path,start_offset,start_hash) VALUES(3,'other',0,'start')`)
	identityExec(t, s, `INSERT INTO usage_run_sources(run_id,path,start_offset,start_hash) VALUES(5,?,0,'start')`, treePath(s, "dual"))
	identityExec(t, s, `INSERT INTO usage_run_sources(run_id,path,start_offset,start_hash,end_offset,end_hash) VALUES(7,?,0,'start',?,'end')`, treePath(s, "dual"), end)
	scanFacts(t, s)
	if got, want := tableRows(t, s, `SELECT e.input_tokens||' '||b.run_id FROM usage_run_bindings b JOIN usage_events e USING(event_key)`),
		[]string{"1 7", "2 7"}; !slices.Equal(got, want) {
		t.Fatalf("run bindings %v, want %v", got, want)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence WHERE kind='alias'`); n != 4 {
		t.Fatalf("%d aliases, want 4", n)
	}
}

// Responses without a legacy record that are appended during a run belong to it,
// and those from before it do not.
func TestI3FirstScanAppendedResponsesKeepTheirRun(t *testing.T) {
	s := identityService(t)
	path := treePath(s, "native")
	response := func(id string, input, total int64) string {
		return treeUsage(t, treeParent, treeParent, "turn", "turn", id, "gpt-5.4", treeTokens(input, 0, 0), treeTokens(total, 0, 0))
	}
	writeSource(t, path, treeMeta(t, treeParent, treeParent, nil), treeContext(t, "turn", "turn", "gpt-5.4"), response("r1", 1, 1))
	scanFacts(t, s)
	identityExec(t, s, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at) VALUES(7,'codex','relay','1','2026-10-01T00:00:00Z')`)
	identityExec(t, s, `INSERT INTO usage_run_sources(run_id,path,start_offset,start_hash,end_offset,end_hash)
	  SELECT 7,path,cursor,'start',1000000,'end' FROM usage_source_files WHERE path=?`, path)
	appendSource(t, path, response("r2", 2, 3), response("r3", 3, 6))
	scanFacts(t, s)
	if got, want := tableRows(t, s, `SELECT e.input_tokens||' '||b.run_id FROM usage_run_bindings b JOIN usage_events e USING(event_key)`),
		[]string{"2 7", "3 7"}; !slices.Equal(got, want) {
		t.Fatalf("run bindings %v, want %v", got, want)
	}
}

// A managed run records a range for every known source. A source added later has
// none, which is looked up once under each run and not among all ranges. Only a
// source that has to choose between a batch and its run ranges asks at all.
func TestI3FirstScanLooksUpRunRangesByRun(t *testing.T) {
	s := identityService(t)
	s.Now = func() time.Time { return time.Now().UTC() }
	s.ClientProcesses = func(string) ([]int, error) { return nil, nil }
	one, two, three := treeTokens(1, 0, 0), treeTokens(2, 0, 0), treeTokens(3, 0, 0)
	write := func(name, thread string, records ...string) {
		writeSource(t, treePath(s, name), append([]string{treeMeta(t, thread, thread, nil), treeContext(t, "turn", "turn", "gpt-5.4")}, records...)...)
	}
	response := func(thread, id string, usage, total map[string]any) string {
		return treeUsage(t, thread, thread, "turn", "turn", id, "gpt-5.4", usage, total)
	}
	write("known", treeParent, treeLegacy(t, one, one))
	scanFacts(t, s)
	identityExec(t, s, `INSERT INTO providers(id,name,endpoint,credential_ref,multiplier,created_at,updated_at)
	  VALUES(1,'fixture','https://fixture.invalid','ref','1','2026-12-24T00:00:00Z','2026-12-24T00:00:00Z');
	 INSERT INTO provider_selections(provider_id,client,provider_name_snapshot,endpoint_snapshot,multiplier_snapshot,selected_at)
	  VALUES(1,'codex','fixture','https://fixture.invalid','1','2026-12-24T00:00:00Z')`)
	run, started, err := s.StartRun(t.Context(), "codex", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EndRun(t.Context(), run, "codex", started); err != nil {
		t.Fatal(err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_run_sources WHERE run_id=? AND path=?`, run, treePath(s, "known")); n != 1 {
		t.Fatalf("the run recorded %d ranges of the known source", n)
	}
	seen := recordStatements(t, s)
	lookups := func(events int) []string {
		t.Helper()
		*seen = nil
		if got := scanFacts(t, s); got["imported"] != events {
			t.Fatalf("scan %v, want %d imported", got, events)
		}
		return slices.DeleteFunc(slices.Clone(*seen), func(q string) bool {
			return !strings.HasPrefix(q, "SELECT EXISTS") || !strings.Contains(q, "usage_run_sources")
		})
	}
	write("legacy", treeOther, treeLegacy(t, one, one), treeLegacy(t, two, three))
	if got := lookups(2); len(got) != 0 {
		t.Fatalf("a legacy source looked up run ranges: %q", got)
	}
	const native = "8199b283-4635-4e6a-acb0-be35e3af2604"
	write("native", native, response(native, "n1", one, one), response(native, "n2", two, three))
	if got := lookups(2); len(got) != 0 {
		t.Fatalf("a new source without double writes looked up run ranges: %q", got)
	}
	write("dual", treeChild, response(treeChild, "d1", one, one), treeLegacy(t, one, one), response(treeChild, "d2", two, three), treeLegacy(t, two, three))
	got := lookups(2)
	if len(got) != 1 {
		t.Fatalf("%d lookups for one source: %q", len(got), got)
	}
	if n := countStatements(*seen, "INSERT INTO usage_correction_evidence("); n != 1 {
		t.Errorf("%d alias inserts for a source without run ranges, want one batch", n)
	}
	var plan []string
	rows, err := s.Store.DB.Query("EXPLAIN QUERY PLAN "+got[0], treePath(s, "dual"))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if !slices.ContainsFunc(plan, func(step string) bool {
		return strings.HasPrefix(step, "SEARCH s ") && strings.HasSuffix(step, "(run_id=? AND path=?)")
	}) {
		t.Fatalf("run ranges are not looked up by run: %q", plan)
	}
}

// One response of the source may repeat a counted observation. It is held for
// review and records no alias; the others are stored with theirs.
func TestI3FirstScanHeldDoubleWriteRecordsNoAlias(t *testing.T) {
	s := identityService(t)
	identityInventory(t, s)
	identityObservation(t, s, "counted", childThread)
	identityExec(t, s, `UPDATE telemetry_observations SET response_id='r1',input_tokens=5,output_tokens=0,record_at='2026-11-12T01:00:00Z',received_at='2026-10-01T01:00:01Z'`)
	if got, err := identitySettle(s); err != nil || got.Owned != 1 {
		t.Fatalf("seed settlement: %+v %v", got, err)
	}
	lines := []string{treeMeta(t, childThread, childThread, nil), treeContext(t, "turn", "", "gpt-5")}
	total := int64(0)
	for i := range 3 {
		total += int64(20 + i)
		one, sum := treeTokens(int64(20+i), 0, 0), treeTokens(total, 0, 0)
		lines = append(lines, treeUsage(t, childThread, childThread, "turn", "", fmt.Sprintf("r%d", i), "gpt-5", one, sum), treeLegacy(t, one, sum))
	}
	writeSource(t, treePath(s, "dual"), lines...)
	key := func(i int) string {
		return fmt.Sprintf("codex:response:%x:execution:%s", sha256.Sum256(fmt.Appendf(nil, "r%d", i)), childThread)
	}
	for range 2 {
		scanFacts(t, s)
		if got, want := tableRows(t, s, `SELECT input_tokens||' '||event_key FROM usage_events`),
			[]string{"20 " + key(0), "22 " + key(2), "5 otel:counted"}; !slices.Equal(got, want) {
			t.Fatalf("events %v, want %v", got, want)
		}
		if got, want := tableRows(t, s, `SELECT canonical_key FROM usage_correction_evidence WHERE kind='alias'`),
			slices.Sorted(slices.Values([]string{key(0), key(2)})); !slices.Equal(got, want) {
			t.Fatalf("aliases %v, want %v", got, want)
		}
		if got, want := tableRows(t, s, `SELECT candidate_key||' '||old_keys FROM usage_correction_evidence WHERE kind='pending'`),
			[]string{key(1) + ` ["otel:counted"]`}; !slices.Equal(got, want) {
			t.Fatalf("pending %v, want %v", got, want)
		}
	}
}

// A day partition is found by time, and holds exactly its client, model and day.
func TestI3FirstScanPartitionReadsOneDay(t *testing.T) {
	s := identityService(t)
	add := func(key, client, model, at string) {
		identityExec(t, s, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
		  VALUES(?,?,'session','turn',?,?,1,'source',0)`, key, client, at, model)
	}
	add("in", "codex", "gpt-5", "2026-10-02T00:00:00Z")
	add("late", "codex", "gpt-5", "2026-10-02T23:59:59.9Z")
	add("before", "codex", "gpt-5", "2026-10-01T23:59:59.9Z")
	add("after", "codex", "gpt-5", "2026-10-03T00:00:00Z")
	add("model", "codex", "gpt-6", "2026-10-02T01:00:00Z")
	add("client", "claude", "gpt-5", "2026-10-02T01:00:00Z")
	seen := recordStatements(t, s)
	read, err := s.openPricingRead(t.Context(), time.Date(2026, 10, 4, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	day := time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)
	var got []string
	*seen = nil
	if err := read.visitPage(t.Context(), InvocationPricingFilter{Client: "codex", Model: "gpt-5", From: day, To: day.AddDate(0, 0, 1)}, 0, 0, true,
		func(event storedEvent, _ time.Time) error { got = append(got, event.Key); return nil }); err != nil {
		t.Fatal(err)
	}
	if want := []string{"in", "late"}; !slices.Equal(got, want) || len(*seen) != 1 {
		t.Fatalf("partition %v, want %v (%d statements)", got, want, len(*seen))
	}
	rows, err := read.tx.Query("EXPLAIN QUERY PLAN "+(*seen)[0], "codex", "gpt-5", "2026-10-02T00:00:00", "2026-10-03T00:00:01")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if !strings.Contains(plan[0], "usage_events_event_at (event_at>? AND event_at<?)") {
		t.Fatalf("partition plan %v", plan)
	}
}

// A source that fails on its last statement leaves nothing behind, and what was
// published before it stays. A large one takes a transaction of its own and so
// needs no savepoint, which would charge every row for the size of the source.
func TestI3FirstScanFailedSourceRollsBackAlone(t *testing.T) {
	for name, responses := range map[string]int{"small": 3, "large": writeTxRows + 88} {
		t.Run(name, func(t *testing.T) {
			s := identityService(t)
			source := func(file, thread string, n int) {
				lines := []string{treeMeta(t, thread, thread, nil), treeContext(t, "turn", "turn", "gpt-5.4")}
				total := int64(0)
				for i := range n {
					total += int64(i + 1)
					one, sum := treeTokens(int64(i+1), 0, 0), treeTokens(total, 0, 0)
					lines = append(lines, treeUsage(t, thread, thread, "turn", "turn", fmt.Sprintf("%s-%d", file, i), "gpt-5.4", one, sum), treeLegacy(t, one, sum))
				}
				writeSource(t, treePath(s, file), lines...)
			}
			source("a", treeParent, 2)
			source("b", treeChild, responses)
			source("c", treeOther, 2)
			identityExec(t, s, `CREATE TRIGGER fail_b BEFORE INSERT ON usage_source_files WHEN NEW.path='`+treePath(s, "b")+`' BEGIN SELECT RAISE(ABORT,'fixture'); END`)
			seen := recordStatements(t, s)
			inventory, err := s.Inventory(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			prepared := map[string]*preparedSource{}
			for _, entry := range inventory.Entries {
				if prepared[filepath.Base(entry.Path)], err = s.prepareSource(t.Context(), entry, false, nil); err != nil {
					t.Fatal(err)
				}
			}
			// Hold the batch open, so that a is still uncommitted when b starts.
			w := &usageWriter{s: s, ctx: t.Context()}
			if err := w.begin(); err != nil {
				t.Fatal(err)
			}
			w.started = time.Now().Add(time.Hour)
			if committed, err := w.write(prepared["a.jsonl"], true); committed || err != nil {
				t.Fatalf("first source: committed=%t err=%v", committed, err)
			}
			*seen = nil
			if committed, err := w.write(prepared["b.jsonl"], true); committed || err == nil || !strings.Contains(err.Error(), "fixture") {
				t.Fatalf("failing source: committed=%t err=%v", committed, err)
			}
			if n, want := countStatements(*seen, "SAVEPOINT usage_source"), map[string]int{"small": 1}[name]; n != want {
				t.Errorf("%d savepoints, want %d", n, want)
			}
			if err := w.commit(); err != nil {
				t.Fatal(err)
			}
			stored := func(want ...string) {
				t.Helper()
				for _, query := range []string{
					`SELECT session_id||' '||count(*)||' '||sum(input_tokens) FROM usage_events GROUP BY session_id`,
					`SELECT e.session_id||' '||count(*)||' '||sum(e.input_tokens) FROM usage_events e JOIN usage_request_facts USING(event_key) GROUP BY e.session_id`,
					`SELECT a.thread_id||' '||count(*)||' '||sum(e.input_tokens) FROM usage_correction_evidence a JOIN usage_events e ON e.event_key=a.canonical_key WHERE a.kind='alias' GROUP BY a.thread_id`,
				} {
					if got := tableRows(t, s, query); !slices.Equal(got, want) {
						t.Fatalf("%s: %v, want %v", query, got, want)
					}
				}
				if n := identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence`); n != identityCount(t, s, `SELECT count(*) FROM usage_events`) {
					t.Fatalf("%d evidence rows", n)
				}
			}
			small, failed := " 2 3", fmt.Sprintf("%s %d %d", treeChild, responses, responses*(responses+1)/2)
			stored(treeParent + small)
			identityExec(t, s, `DROP TRIGGER fail_b`)
			scanFacts(t, s)
			stored(treeParent+small, failed, treeOther+small)
		})
	}
}
