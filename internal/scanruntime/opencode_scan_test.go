package scanruntime

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

const openCodeScanSchema = `
CREATE TABLE project (id TEXT PRIMARY KEY, name TEXT, worktree TEXT);
CREATE TABLE session_v2 (
	id TEXT PRIMARY KEY, project_id TEXT REFERENCES project(id) ON DELETE CASCADE,
	time_created INTEGER, fork_session_id TEXT, fork_boundary TEXT,
	tokens_input INTEGER, tokens_output INTEGER, tokens_reasoning INTEGER,
	tokens_cache_read INTEGER, tokens_cache_write INTEGER, title TEXT, time_updated INTEGER
);
CREATE TABLE session_message (
	id TEXT PRIMARY KEY, session_id TEXT REFERENCES session_v2(id) ON DELETE CASCADE,
	time_created INTEGER, seq INTEGER, type TEXT, data TEXT, time_updated INTEGER, UNIQUE(session_id,seq)
);`

type openCodeScanFixture struct {
	t          *testing.T
	home, root string
	core       *store.Store
	clock      int
}

func (f *openCodeScanFixture) exec(db *sql.DB, query string, args ...any) {
	f.t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
}

func (f *openCodeScanFixture) path() string {
	return filepath.Join(f.home, ".local", "share", "opencode", "opencode.db")
}

func (f *openCodeScanFixture) connect(wal bool) *sql.DB {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(f.path()), 0o700); err != nil {
		f.t.Fatal(err)
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: f.path(), RawQuery: "_pragma=foreign_keys(ON)"}).String())
	if err != nil {
		f.t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	f.t.Cleanup(func() { db.Close() })
	if wal {
		f.exec(db, "PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0")
	}
	return db
}

func (f *openCodeScanFixture) create(wal bool) *sql.DB {
	f.t.Helper()
	db := f.connect(wal)
	f.exec(db, openCodeScanSchema)
	return db
}

func (f *openCodeScanFixture) session(db *sql.DB, id string, created int) {
	f.t.Helper()
	f.exec(db, "INSERT OR IGNORE INTO project VALUES ('p', 'Project', '/private/source')")
	f.exec(db, `INSERT INTO session_v2(id,project_id,time_created,tokens_input,tokens_output,tokens_reasoning,tokens_cache_read,tokens_cache_write,title,time_updated)
		VALUES (?,'p',?,0,0,0,0,0,'private title',?)`, id, created, created)
}

func (f *openCodeScanFixture) message(db *sql.DB, session, id string, seq, created, tokens int) {
	f.t.Helper()
	f.exec(db, "INSERT INTO session_message(id,session_id,time_created,time_updated,seq,type,data) VALUES (?,?,?,?,?,'assistant',?)", id, session, created, created, seq,
		fmt.Sprintf(`{"time":{"created":%d,"completed":%d},"model":{"providerID":"provider","id":"model"},"finish":"stop",
		"tokens":{"input":%d,"output":2,"reasoning":0,"cache":{"read":0,"write":0}}}`, created, created+1, tokens))
}

func (f *openCodeScanFixture) setTokens(db *sql.DB, id string, tokens int) {
	f.t.Helper()
	f.clock++
	f.exec(db, `UPDATE session_message SET data=json_set(data,'$.tokens.input',?),time_updated=? WHERE id=?`, tokens, f.clock, id)
}

func (f *openCodeScanFixture) query(query string, args ...any) string {
	f.t.Helper()
	var value sql.NullString
	if err := f.core.DB.QueryRow(query, args...).Scan(&value); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
	return value.String
}

func (f *openCodeScanFixture) move(from, to string) {
	f.t.Helper()
	if err := os.Rename(from, to); err != nil {
		f.t.Fatal(err)
	}
}

func (f *openCodeScanFixture) copyDatabase() []byte {
	f.t.Helper()
	data, err := os.ReadFile(f.path())
	if err != nil {
		f.t.Fatal(err)
	}
	return data
}

func (f *openCodeScanFixture) copyFile(saved string) {
	f.t.Helper()
	data, err := os.ReadFile(saved)
	if err != nil {
		f.t.Fatal(err)
	}
	f.writeDatabase(data)
}

func (f *openCodeScanFixture) writeDatabase(data []byte) {
	f.t.Helper()
	if err := os.WriteFile(f.path(), data, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *openCodeScanFixture) assign(db *sql.DB, session, project string, at int) {
	f.t.Helper()
	f.exec(db, "INSERT OR IGNORE INTO project VALUES (?,?,'/private/source')", project, "Project "+project)
	f.exec(db, "UPDATE session_v2 SET project_id=?,time_updated=? WHERE id=?", project, at, session)
}

func (f *openCodeScanFixture) setAside(db *sql.DB, name string) string {
	f.t.Helper()
	if err := db.Close(); err != nil {
		f.t.Fatal(err)
	}
	saved := filepath.Join(filepath.Dir(f.path()), name)
	f.move(f.path(), saved)
	return saved
}

func TestOpenCodeScanProductionLedger(t *testing.T) {
	t.Run("scheduled", scheduledOpenCodeLedger)
}

// Run through T2's real inventory, page scheduler and serving publication.
// The shared worker factory has not yet enabled this client by default.
type scheduledOpenCode struct {
	*batchRounds
	fixture  *openCodeScanFixture
	db       *sql.DB
	adapter  *openCodeDatabase
	registry *ingest.Registry
	units    []openCodeUnit
}

func scheduledFixture(t *testing.T) *scheduledOpenCode {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("requires Darwin birth time")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	f := openBatchRounds(t, home)
	fixture := &openCodeScanFixture{t: t, home: home, root: f.root, core: f.core, clock: 10000}
	s := &scheduledOpenCode{batchRounds: f, fixture: fixture, db: fixture.create(true)}
	s.attach()
	return s
}

func (s *scheduledOpenCode) attach() {
	s.registry = ingest.DefaultRegistry()
	source := newOpenCodeDatabase(s.home, s.root)
	s.databases = []*databaseSource{source}
	s.adapter = source.adapter.(*openCodeDatabase)
	s.adapter.observe = func(u openCodeUnit) { s.units = append(s.units, u) }
}

func (s *scheduledOpenCode) execute(configure ...func(*round)) *round {
	s.t.Helper()
	s.units = nil
	r := s.roundOnly(s.t.Context(), configure...)
	// Mimic the automatic successor only for the roster unit. Worker tests
	// exercise the actual server handover without this convenience.
	if r.databaseOutcome.More && r.databaseOutcome.RetryAt.IsZero() && s.adapter.staged {
		return s.roundOnly(s.t.Context(), configure...)
	}
	return r
}
func (s *scheduledOpenCode) roundOnly(ctx context.Context, configure ...func(*round)) *round {
	return s.run(ctx, true, append(configure, func(r *round) { r.registry = s.registry })...)
}

func (s *scheduledOpenCode) done() *round {
	s.t.Helper()
	r := s.execute()
	if res := r.snapshot(); res.ErrorFor(ScopeBoth) != nil || r.databaseOutcome.More || s.coverage(s.core) != "complete" || r.publication == nil || r.publication.Header.UsageCoverage.State != "complete" {
		s.t.Fatalf("outcome=%+v coverage=%s issues=%v error=%v units=%v", r.databaseOutcome, s.coverage(s.core), res.Usage.Issues, res.ErrorFor(ScopeBoth), s.units[:min(len(s.units), 8)])
	}
	return r
}
func (s *scheduledOpenCode) rows(kind string) int64 {
	var n int64
	for _, unit := range s.units {
		if unit.Kind == kind {
			n += unit.Rows
		}
	}
	return n
}

func scheduledOpenCodeLedger(t *testing.T) {
	s := scheduledFixture(t)
	f := s.fixture
	f.session(s.db, "s", 1)
	f.message(s.db, "s", "a", 1, 2, 10)
	f.exec(s.db, `UPDATE session_message SET data=json_set(data,'$.tokens.reasoning',3,'$.tokens.cache.read',4,'$.tokens.cache.write',5)`)
	s.done()
	lineage := f.query("SELECT lineage FROM logical_container_registrations WHERE container_slot='local-db'")
	if len(lineage) != 32 {
		t.Fatal("wrong slot")
	}
	check := func(want string, n int) {
		t.Helper()
		key := "opencode:" + lineage + ":YQ"
		if got := f.query(`SELECT json_array(json_extract(facts_json,'$.opencode.input'),json_extract(facts_json,'$.opencode.output'),json_extract(facts_json,'$.opencode.reasoning'),json_extract(facts_json,'$.opencode.cache_read'),json_extract(facts_json,'$.opencode.cache_write')) FROM usage_request_facts JOIN usage_events USING(event_key) WHERE event_key=?`, key); got != want || f.query("SELECT count(*) FROM usage_events") != strconv.Itoa(n) {
			t.Fatalf("%s %s", key, got)
		}
	}
	check("[10,2,3,4,5]", 1)
	s.done()
	if s.rows("page")+s.rows("view") != 0 {
		t.Fatal("unmodified body read")
	}
	s.adapter.replayFromStart("force", false)
	s.done()
	check("[10,2,3,4,5]", 1)
	if s.rows("page") != 1 || s.rows("publish") != 1 {
		t.Fatal("replay skipped")
	}
	original := f.setAside(s.db, "original")
	f.copyFile(original)
	s.db = f.connect(true)
	s.done()
	check("[10,2,3,4,5]", 1)
	if s.rows("page") != 1 || s.rows("view") != 1 {
		t.Fatal("same-content replacement reused receipt")
	}
	f.message(s.db, "s", "b", 2, 3, 8)
	f.exec(s.db, `UPDATE session_message SET data=json_set(data,'$.tokens.cache.write',9),time_updated=8 WHERE id='a'`)
	s.done()
	check("[10,2,3,4,9]", 2)
	if f.query("SELECT cache_write_tokens FROM usage_events WHERE event_id='a'") != "9" {
		t.Fatal("raw contribution")
	}
	f.setAside(s.db, "replacement")
	f.move(original, f.path())
	s.db = f.connect(true)
	s.done()
	check("[10,2,3,4,9]", 2)
	if f.query("SELECT tokens_cache_write FROM opencode_record_state WHERE record_kind='current'") != "5" {
		t.Fatal("current borrowed history")
	}
	f.exec(s.db, "DELETE FROM session_v2")
	s.done()
	check("[10,2,3,4,9]", 2)
	if f.query("SELECT current_status FROM opencode_session_state") != "absent" {
		t.Fatal("absence")
	}
	f.session(s.db, "s", 10)
	f.message(s.db, "s", "c", 0, 11, 6)
	s.done()
	check("[10,2,3,4,9]", 3)
}

func TestOpenCodeScanNeverEmptySource(t *testing.T) {
	s := scheduledFixture(t)
	f := s.fixture
	f.session(s.db, "a", 1)
	f.message(s.db, "a", "old", 1, 2, 1)
	s.done()
	f.message(s.db, "a", "tail", 2, 3, 2)
	once := false
	s.adapter.observe = func(u openCodeUnit) {
		if u.Kind == "page" && !once {
			once = true
			f.session(s.db, "b", 4)
			f.message(s.db, "b", "new", 1, 5, 3)
			f.exec(s.db, "DELETE FROM session_v2 WHERE id='a'")
		}
	}
	r := s.execute()
	if !once || s.input() != 3 || s.coverage(s.core) != "partial" || !r.databaseOutcome.More || f.query("SELECT current_status FROM opencode_session_state") == "absent" {
		t.Fatalf("old sweep %v input %d coverage %s", r.databaseOutcome, s.input(), s.coverage(s.core))
	}
	s.done()
	if s.input() != 6 || f.query("SELECT count(*) FROM opencode_session_state WHERE current_status='absent'") != "1" {
		t.Fatal("new roster")
	}
	f.exec(s.db, "DELETE FROM session_v2")
	s.done()
	if s.input() != 6 || f.query("SELECT count(*) FROM opencode_session_state WHERE current_status='absent'") != "2" {
		t.Fatal("real empty")
	}
}

// Each row has a unique native ID. No source JSON is copied into expectations.
func (s *scheduledOpenCode) seed(sessions, each int) {
	f := s.fixture
	f.exec(s.db, "INSERT INTO project VALUES ('p','Project','unused')")
	f.exec(s.db, `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<?)
 INSERT INTO session_v2(id,project_id,time_created,time_updated,tokens_input,tokens_output,tokens_reasoning,tokens_cache_read,tokens_cache_write)
 SELECT printf('s%06d',i),'p',1,2,?,2*?,3*?,4*?,5*? FROM n`, sessions, each, each, each, each, each)
	f.exec(s.db, `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<?)
 INSERT INTO session_message(id,session_id,time_created,time_updated,seq,type,data)
 SELECT printf('m%09d',(cast(substr(id,2) AS integer)-1)*?+i),id,i,i,i,'assistant',
 '{"time":{"completed":42},"model":{"providerID":"provider","id":"model"},"tokens":{"input":1,"output":2,"reasoning":3,"cache":{"read":4,"write":5}}}' FROM session_v2 CROSS JOIN n`, each, each)
}

func (s *scheduledOpenCode) checkKeys(n int) {
	s.t.Helper()
	lineage := s.fixture.query("SELECT lineage FROM logical_container_registrations WHERE container_slot='local-db'")
	rows, err := s.core.DB.Query(`SELECT e.event_id,e.event_key,json_array(
 f.facts_json->>'$.opencode.input',f.facts_json->>'$.opencode.output',f.facts_json->>'$.opencode.reasoning',f.facts_json->>'$.opencode.cache_read',f.facts_json->>'$.opencode.cache_write'),
 json_array(e.input_tokens,e.output_tokens,e.cache_read_tokens,e.cache_write_tokens)
 FROM usage_events e LEFT JOIN usage_request_facts f USING(event_key) WHERE e.client='opencode' ORDER BY e.event_id`)
	if err != nil {
		s.t.Fatal(err)
	}
	defer rows.Close()
	i := 0
	for rows.Next() {
		i++
		var id, key, columns, combined string
		if err := rows.Scan(&id, &key, &columns, &combined); err != nil {
			s.t.Fatal(err)
		}
		want := fmt.Sprintf("m%09d", i)
		if id != want || key != "opencode:"+lineage+":"+base64.RawURLEncoding.EncodeToString([]byte(want)) || columns != "[1,2,3,4,5]" || combined != "[1,5,4,5]" {
			s.t.Fatalf("row %d got %s %s %s %s", i, id, key, columns, combined)
		}
	}
	if err := rows.Err(); err != nil || i != n {
		s.t.Fatalf("rows=%d want=%d %v", i, n, err)
	}
}

func (s *scheduledOpenCode) appendRow(seq int) {
	s.fixture.exec(s.db, `INSERT INTO session_message(id,session_id,time_created,time_updated,seq,type,data)
 SELECT printf('m%09d',?),'s000001',?,?,?,'assistant',data FROM session_message WHERE id='m000000001'`, seq, seq, seq, seq)
}

func TestOpenCodeScanResumeAndColdRead(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(1, 1001)
	f := s.fixture
	clock := &batchClock{now: time.Now()}
	s.databases[0].schedule.now = clock.read
	s.adapter.observe = func(u openCodeUnit) {
		if u.Kind == "page" {
			clock.advance(databaseSlice)
		}
	}
	r := s.execute(waitingRound)
	sweep := s.adapter.sweep
	if !r.databaseOutcome.More || r.databaseOutcome.Yielded != "waiting" || s.input() != 1000 || f.query("SELECT changed_at FROM usage_source_files") != "-2" {
		t.Fatalf("first %+v input=%d", r.databaseOutcome, s.input())
	}
	h, err := budgeted(func() (store.OpenCodeHistory, error) {
		return store.ReadOpenCodeHistory(t.Context(), s.root, s.databases[0].container)
	})
	if err != nil || h.State != store.ContainerUnconfirmed || h.History != store.OpenCodeHistoryPartial || h.HistoryObservedAt != "" {
		t.Fatalf("cold %+v %v", h, err)
	}
	if r.publication == nil || r.publication.Header.UsageCoverage.State == "complete" {
		t.Fatal("false complete")
	}
	var prior ingest.LogicalMark
	for _, m := range s.adapter.marks {
		prior = m
	}
	if err := s.core.Close(); err != nil {
		t.Fatal(err)
	}
	s.core, err = store.Open(t.Context(), s.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.core.Close() })
	f.core = s.core
	s.attach()
	s.done()
	if s.rows("page") != 1 || s.adapter.sweep != sweep || s.adapter.marks[prior.Key.Stored].CapturedToken == prior.CapturedToken {
		t.Fatalf("resume %+v %s %s", s.units, s.adapter.sweep, sweep)
	}
	// This process cannot tell what the database was like before the earlier
	// one read the list. Only a list of its own settles the watch checkpoint.
	settled := "SELECT count(*) FROM settings WHERE key='" + usage.OpenCodeWatchFingerprint + "'"
	if f.query(settled) != "0" {
		t.Fatal("a resumed list settled the watch checkpoint")
	}
	if s.done(); f.query(settled) != "1" {
		t.Fatal("a new list did not settle the watch checkpoint")
	}
	s.checkKeys(1001)
	if f.query("SELECT current_status FROM opencode_session_state") != "finalized" {
		t.Fatal("current missing")
	}
}

func TestOpenCodeScanYieldsToOtherClients(t *testing.T) {
	for _, mode := range []string{"waiting", "append", "new"} {
		t.Run(mode, func(t *testing.T) {
			s := scheduledFixture(t)
			s.seed(1, 2001)
			path := s.file("one", 100, true)
			clock := &batchClock{now: time.Now()}
			s.databases[0].schedule.now = clock.read
			pages := 0
			var active *round
			listed := false
			s.adapter.observe = func(u openCodeUnit) {
				if u.Kind == "head" && pages == 0 {
					s.databases[0].schedule.rows[u.Key] = 400
				}
				if u.Kind == "list" {
					listed = true
					if active.publication == nil || s.input() != 100 {
						t.Fatal("list before files and publication")
					}
				}
				if u.Kind != "page" {
					return
				}
				pages++
				clock.advance(databaseSlice)
				if pages == 1 {
					if !listed {
						t.Fatal("page before list")
					}
					switch mode {
					case "append":
						appendServingRecord(t, path, s.now, 30)
					case "new":
						s.file("two", 30, true)
					}
				}
			}
			r := s.execute(func(r *round) {
				active = r
				if mode == "waiting" {
					waitingRound(r)
				}
			})
			want := "sources"
			if mode == "waiting" {
				want = "waiting"
			}
			// The first admission used its entire slice on the owed page.
			// The second call in this inventory must not commit another one.
			if r.databaseOutcome.Yielded != want || pages != 1 || s.input() != 500 || s.coverage(s.core) != "partial" ||
				r.duty.sweep != s.adapter.sweep || s.fixture.query(`SELECT count(*) FROM opencode_session_state
 WHERE history_after='400' AND history_done=0 AND current_generation=0 AND current_status='pending'`) != "1" {
				t.Fatalf("yield: %+v pages=%d tokens=%d", r.databaseOutcome, pages, s.input())
			}
			id := s.adapter.sweep
			r = s.execute(waitingRound)
			fileInput := int64(130)
			if mode == "waiting" {
				fileInput = 100
			}
			if got := count(t, s.core.DB, "SELECT sum(input_tokens) FROM usage_events WHERE client!='opencode'"); got != fileInput || s.adapter.sweep != id || !r.databaseOutcome.More || s.input() >= fileInput+2001 {
				t.Fatalf("file got %d total %d pages=%d outcome=%+v", got, s.input(), pages, r.databaseOutcome)
			}
			for i := 0; i < 5 && r.databaseOutcome.More; i++ {
				r = s.execute(waitingRound)
			}
			if r.databaseOutcome.More || s.input() != fileInput+2001 || s.coverage(s.core) != "complete" {
				t.Fatalf("stalled %+v pages=%d total=%d", r.databaseOutcome, pages, s.input())
			}
		})
	}
	t.Run("receipts", func(t *testing.T) {
		if runtime.GOOS != "darwin" {
			t.Skip("requires Darwin birth time")
		}
		w := newSweepWorker(t)
		f := &openCodeScanFixture{t: t, root: w.root, home: w.home, core: w.core}
		s := &scheduledOpenCode{batchRounds: w.batchRounds, fixture: f, db: f.create(true)}
		s.seed(1, 1001)
		s.attach()
		w.server.registry = s.registry
		w.server.databases[w.home] = s.databases
		s.databases[0].schedule.now = w.clock.read
		arrived, release := make(chan struct{}), make(chan struct{})
		open := sync.OnceFunc(func() { close(release) })
		defer open()
		var gate sync.Once
		s.adapter.observe = func(u openCodeUnit) {
			if u.Kind != "page" {
				return
			}
			w.clock.advance(databaseSlice)
			gate.Do(func() { close(arrived); <-release })
		}
		serve := func(req *wireRequest) { req.Serving = true }
		first := w.send("one", ScopeUsage, serve)
		select {
		case <-arrived:
		case <-time.After(time.Minute):
			t.Fatal("no page")
		}
		second := w.send("two", ScopeBoth, serve)
		open()
		a, b := first.result(), second.result()
		w.idle()
		one, two := w.sweepsOf("one"), w.sweepsOf("two")
		if len(one) != 1 || len(two) != 1 || one[0] == two[0] || a.RoundID == b.RoundID || a.ErrorFor(ScopeUsage) != nil || b.ErrorFor(ScopeBoth) != nil {
			t.Fatalf("receipts %v %v results %+v %+v", one, two, a, b)
		}
		first.mu.Lock()
		var seq uint64
		seenProgress := false
		terminal := 0
		for i, frame := range first.frames {
			if frame.Type == "progress" {
				if seenProgress && uint64(frame.Progress.Sequence) <= seq {
					t.Errorf("non-increasing sequence: %d", frame.Progress.Sequence)
				}
				seq = uint64(frame.Progress.Sequence)
				seenProgress = true
			}
			if frame.Type == "terminal" {
				terminal++
				if i != len(first.frames)-1 {
					t.Error("frame after terminal")
				}
			}
		}
		first.mu.Unlock()
		if terminal != 1 || seq == 0 || a.Usage.State != "completed" {
			t.Fatalf("usage result: %+v", a)
		}
		second.checkStream()
		if again := w.send("one", ScopeUsage, serve).result(); again.RoundID != a.RoundID {
			t.Fatal("reconnect changed receipt")
		}
		s.checkKeys(1001)
	})
}

func TestOpenCodeScanActiveSessionProgress(t *testing.T) {
	for _, step := range []int{1, 12} {
		t.Run(strconv.Itoa(step), func(t *testing.T) {
			s := scheduledFixture(t)
			s.seed(1, 5001)
			n := 5001
			s.adapter.observe = func(u openCodeUnit) {
				if u.Kind == "page" {
					for range step {
						n++
						s.appendRow(n)
					}
				}
			}
			for gen := 1; gen <= 3; gen++ {
				upper := n
				r := s.execute()
				if !r.databaseOutcome.More || n != upper+step*((upper+999)/1000) || s.fixture.query("SELECT history_upper FROM opencode_session_state") != strconv.Itoa(upper) || s.coverage(s.core) != "partial" {
					t.Fatalf("generation %d upper=%d appended=%d outcome=%+v", gen, upper, n-upper, r.databaseOutcome)
				}
				s.checkKeys(upper)
			}
			s.adapter.observe = nil
			// The final history range must finish immediately even if a
			// previous current view timed out under instrumentation. Only
			// the independent current axis may wait for its persisted retry.
			stable := s.execute()
			if result := stable.snapshot(); result.ErrorFor(ScopeBoth) != nil || s.coverage(s.core) != "complete" || stable.publication == nil || stable.publication.Header.UsageCoverage.State != "complete" {
				t.Fatalf("history not complete: %+v %v", stable.databaseOutcome, result.ErrorFor(ScopeBoth))
			}
			s.checkKeys(n)
			if outcome := stable.databaseOutcome; outcome.More {
				if outcome.RetryAt.IsZero() || outcome.Yielded != "" || s.fixture.query("SELECT current_status||':'||current_reason FROM opencode_session_state") != "pending:view_timeout_retry" {
					t.Fatalf("unexpected unfinished work: %+v", outcome)
				}
				var retry usage.LogicalCurrentRetry
				if err := json.Unmarshal([]byte(s.fixture.query("SELECT current_retry FROM opencode_session_state")), &retry); err != nil || retry.Next == nil || retry.Attempts == 0 || retry.Exclusive != 0 || outcome.RetryAt.Before(*retry.Next) {
					t.Fatalf("unproven timeout %+v %v", retry, err)
				}
				t.Logf("history complete, retrying current at %s", outcome.RetryAt)
				s.databases[0].schedule.now = func() time.Time { return outcome.RetryAt }
				s.done()
				s.checkKeys(n)
			}
			if s.fixture.query("SELECT current_status FROM opencode_session_state") != "finalized" || s.fixture.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='current'") != strconv.Itoa(n) {
				t.Fatal("current did not catch up")
			}
		})
	}
}

func TestOpenCodeScanChangesBetweenPages(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(1, 1500)
	f := s.fixture
	edited := false
	s.adapter.observe = func(u openCodeUnit) {
		if !edited && u.Kind == "head" {
			s.databases[0].schedule.rows[u.Key] = 768
		}
		if !edited && u.Kind == "page" {
			edited = true
			f.exec(s.db, `INSERT INTO project VALUES ('q','Other','unused');
 UPDATE session_v2 SET project_id='q',time_updated=30,tokens_input=100;
 DELETE FROM session_message WHERE seq>100`)
		}
	}
	r := s.execute()
	if !edited || !r.databaseOutcome.More || s.coverage(s.core) != "partial" {
		t.Fatalf("range %v", r.databaseOutcome)
	}
	s.checkKeys(768)
	if f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='current'") != "100" || f.query("SELECT current_project_id FROM opencode_session_state") != "q" {
		t.Fatal("current did not see shortened source")
	}
	s.done()
	s.checkKeys(768)
	if f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='retained'") != "668" {
		t.Fatal("deleted tail not retained")
	}
	f.exec(s.db, `UPDATE session_message SET seq=seq+2000;UPDATE session_message SET seq=2101-seq;
 UPDATE session_v2 SET project_id='p',time_updated=30`)
	s.adapter.replayFromStart("restored", true)
	s.done()
	s.checkKeys(768)
	if f.query("SELECT current_project_id FROM opencode_session_state") != "p" {
		t.Fatal("current project")
	}
}

func TestOpenCodeScanHistoryAndReconciliation(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(2, 1)
	f := s.fixture
	s.done()
	before := f.query("SELECT current_generation FROM opencode_session_state WHERE source_key=(SELECT path FROM usage_source_files WHERE session_id='s000001')")
	f.exec(s.db, `UPDATE session_message SET time_updated=10,data=json_set(data,'$.tokens.input',9)`)
	f.exec(s.core.DB, `CREATE TRIGGER reject_current BEFORE UPDATE OF current_generation ON opencode_session_state
 WHEN NEW.source_key=(SELECT path FROM usage_source_files WHERE session_id='s000001')
 BEGIN SELECT RAISE(ABORT,'no switch');END`)
	r := s.execute()
	if s.input() != 18 || s.coverage(s.core) != "complete" || !r.databaseOutcome.More || r.databaseOutcome.RetryAt.IsZero() || f.query("SELECT count(*) FROM opencode_session_state WHERE current_status='pending' AND current_generation=?", before) != "1" {
		t.Fatalf("projection blocked ledger %+v %d", r.databaseOutcome, s.input())
	}
	if f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='current' AND tokens_input=9") != "1" {
		t.Fatal("stage leaked or healthy member failed")
	}
	f.exec(s.core.DB, "DROP TRIGGER reject_current")
	s.adapter.replayFromStart("manual", false)
	s.done()
	if f.query("SELECT count(*) FROM opencode_session_state WHERE current_status='finalized'") != "2" {
		t.Fatal("manual recovery")
	}
}

func TestOpenCodeScanRetainedAndRetryStates(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(1, 2)
	s.done()
	f := s.fixture
	before := f.query("SELECT current_generation||':'||current_observed_at FROM opencode_session_state")
	clock := &batchClock{now: time.Now()}
	s.databases[0].schedule.now = clock.read
	s.appendRow(3)
	s.adapter.viewBudget = time.Nanosecond
	r := s.execute()
	if !r.databaseOutcome.More || r.databaseOutcome.RetryAt.IsZero() || s.input() != 3 || s.coverage(s.core) != "complete" || f.query("SELECT current_status||':'||current_reason FROM opencode_session_state") != "pending:view_timeout_retry" ||
		f.query("SELECT current_generation||':'||current_observed_at FROM opencode_session_state") != before || f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='retained'") != "0" {
		t.Fatalf("timeout %+v input %d", r.databaseOutcome, s.input())
	}
	s.adapter.viewBudget = 0
	clock.advance(time.Minute)
	s.done()
	f.exec(s.db, "DELETE FROM session_message WHERE seq=3")
	s.done()
	if s.input() != 3 || f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='retained'") != "1" {
		t.Fatal("retained not frozen at next successful view")
	}
	f.exec(s.db, "DELETE FROM session_v2")
	s.done()
	if s.input() != 3 || f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='retained' AND generation=0") != "3" {
		t.Fatal("absence lost history")
	}
}

func TestOpenCodeScanContract(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(1, 3)
	a := s.adapter
	a.bind(s.core, s.registry, nil, nil)
	defer a.bind(nil, nil, nil, nil)
	ctx := t.Context()
	slot := a.source.container
	if _, _, err := a.Capture(ctx, slot, ingest.CommittedRegistration{}); !errors.Is(err, errDatabaseListPending) {
		t.Fatalf("premature roster: %v", err)
	}
	if err := a.List(ctx); err != nil {
		t.Fatal(err)
	}
	snap, c, err := a.Capture(ctx, slot, ingest.CommittedRegistration{})
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	var m ingest.LogicalMark
	manifest, err := snap.Enumerate(ctx, ingest.DomainUsage, func(mark ingest.LogicalMark) error { m = mark; return nil })
	if err != nil || manifest.MemberCount != 1 || c.State != ingest.FirstAdmission || c.ContainerKey != "local-db" {
		t.Fatal("capture", err)
	}
	if _, err = snap.Read(ctx, m, ingest.Cursor{}); !errors.Is(err, ingest.ErrPlanMismatch) {
		t.Fatal("whole read admitted")
	}
	if err = snap.Revalidate(ctx, m, ingest.Prepared{}); !errors.Is(err, ingest.ErrPlanMismatch) {
		t.Fatal("whole result admitted")
	}
	bad := m
	bad.CapturedToken = "old"
	if _, err = a.Page(ctx, bad, "", "", 1); !errors.Is(err, ingest.ErrPlanMismatch) {
		t.Fatal("foreign mark")
	}
	wrong := c
	wrong.RegistrationVersion++
	if a.Sweep(wrong) != "" || snap.RevalidateContainer(ctx, wrong, manifest) == nil {
		t.Fatal("wrong version")
	}
	generation, err := s.core.DerivedSnapshotGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	container := store.InventoryContainer{Capture: c, Manifest: manifest}
	round := usage.LogicalRound{InventoryID: "contract", Container: container, Snapshot: snap}
	err = s.core.AcceptInventoryWithContainers(ctx, round.InventoryID, generation.Epoch, []store.InventorySource{{Client: m.Key.Client, Container: slot.Slot, Identity: m.Lineage, Path: m.Key.Stored, Token: m.CapturedToken}}, []store.InventoryContainer{container}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	h, err := a.Head(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	history := usage.LogicalHistoryRound{LogicalRound: round, Sweep: store.HistorySweep{ID: a.Sweep(c), Object: c.ObjectProof}}
	first, err := a.Page(ctx, m, "", h.Upper, 1)
	if err != nil {
		t.Fatal(err)
	}
	first.FirstHead = h.Digest
	if _, err = a.ledger.CommitHistoryPage(ctx, history, first); err != nil {
		t.Fatal(err)
	}
	confirm := usage.LogicalHistoryConfirm{Mark: m, Upper: h.Upper, ResumeDigest: h.Resume, VerifiedToken: m.CapturedToken}
	if err = a.ledger.ConfirmHistoryMember(ctx, history, confirm); !errors.Is(err, store.ErrHistoryConflict) {
		t.Fatalf("incomplete range confirmed: %v", err)
	}
	last, err := a.Page(ctx, m, first.Through, h.Upper, 2)
	if err != nil {
		t.Fatal(err)
	}
	last.LastHead = h.Digest
	for _, change := range []func(*usage.LogicalHistoryPage){
		func(p *usage.LogicalHistoryPage) { p.After = "0" },
		func(p *usage.LogicalHistoryPage) { p.VerifiedToken = "old" },
		func(p *usage.LogicalHistoryPage) { p.ResumeDigest = "other" },
		func(p *usage.LogicalHistoryPage) { p.Upper = "4"; p.Through = "4" },
	} {
		invalid := last
		change(&invalid)
		if _, err = a.ledger.CommitHistoryPage(ctx, history, invalid); err == nil || s.input() != 1 {
			t.Fatal("stale range accepted")
		}
	}
	f := s.fixture
	f.exec(s.core.DB, `CREATE TRIGGER fail_tail BEFORE UPDATE OF history_after ON opencode_session_state WHEN NEW.history_after='3' BEGIN SELECT RAISE(ABORT,'tail fault'); END`)
	if _, err = a.ledger.CommitHistoryPage(ctx, history, last); err == nil || !strings.Contains(err.Error(), "tail fault") || s.input() != 1 || f.query("SELECT history_after FROM opencode_session_state") != "1" {
		t.Fatalf("failed page leaked %v", err)
	}
	f.exec(s.core.DB, "DROP TRIGGER fail_tail")
	if _, err = a.ledger.CommitHistoryPage(ctx, history, last); err != nil || s.input() != 3 || f.query("SELECT current_generation FROM opencode_session_state") != "0" {
		t.Fatalf("history wrote current %v", err)
	}
	confirm.VerifiedToken = "stale"
	if err = a.ledger.ConfirmHistoryMember(ctx, history, confirm); err == nil {
		t.Fatal("old confirmation accepted")
	}
	if _, err = a.Pending(ctx, round); err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		commit, err := a.Read(ctx, round, m.Key.Stored)
		if err != nil {
			t.Fatal(err)
		}
		if f.query("SELECT current_generation FROM opencode_session_state") != "0" {
			t.Fatal("published before commit")
		}
		err = commit(ctx)
		if errors.Is(err, store.ErrCurrentConflict) && attempt == 0 {
			if f.query("SELECT count(*) FROM opencode_session_state WHERE json_extract(head_evidence,'$.stage') IS NOT NULL") != "1" {
				t.Fatal("retained freeze consumed source budget")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		break
	}
	if f.query("SELECT current_generation FROM opencode_session_state") != "1" || s.input() != 3 || f.query("SELECT state FROM inventory_runs WHERE inventory_id='contract'") != "pending" {
		t.Fatal("mixed axis results")
	}
	if held, err := a.ledger.FinishHistorySweep(ctx, round); err != nil || held {
		t.Fatalf("held %t %v", held, err)
	}
	if err = s.core.FinishInventory(ctx, round.InventoryID, "complete"); err != nil {
		t.Fatal(err)
	}
}

func TestOpenCodeScanReusesUnchangedMembers(t *testing.T) {
	for _, tc := range []struct {
		name    string
		n, each int
	}{{"regression", 12, 3}, {"full", 2400, 50}} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "full" && os.Getenv("AGENTDECK_OC_SCALE") != "1" && os.Getenv("AGENTDECK_OC_SCALE") != "verify" {
				t.Skip("exclusive 120000-row run")
			}
			s := scheduledFixture(t)
			s.seed(tc.n, tc.each)
			s.done()
			n := tc.n * tc.each
			s.checkKeys(n)
			previous := s.adapter.sweep
			s.fixture.exec(s.db, `INSERT INTO session_message(id,session_id,time_created,time_updated,seq,type,data)
 SELECT printf('m%09d',?),'s000001',?,?,?,'assistant',data FROM session_message WHERE id='m000000001'`, n+1, n+1, n+1, tc.each+1)
			s.done()
			if previous == s.adapter.sweep || s.rows("page") != int64(tc.each+1) || s.rows("publish") != int64(tc.each+1) {
				t.Fatalf("changed rows %d %d", s.rows("page"), s.rows("publish"))
			}
			s.checkKeys(n + 1)
			s.done()
			if s.rows("page") != 0 || s.rows("view") != 0 || s.rows("publish") != 0 || s.rows("head") != int64(n+1) {
				t.Fatal("unchanged member decode or missing head")
			}
			s.checkKeys(n + 1)
		})
	}
}

func TestOpenCodeSegmentedScale(t *testing.T) {
	if os.Getenv("AGENTDECK_OC_SCALE") != "1" && os.Getenv("AGENTDECK_OC_SCALE") != "verify" {
		t.Skip("run each shape separately under heavy --all with AGENTDECK_OC_SCALE=1")
	}
	for _, shape := range []struct {
		name           string
		sessions, each int
	}{{"distributed", 2100, 100}, {"single", 1, 60000}, {"short", 20000, 1}} {
		t.Run(shape.name, func(t *testing.T) { measureOpenCode(t, shape.sessions, shape.each) })
	}
	t.Run("extreme", func(t *testing.T) {
		s := scheduledFixture(t)
		s.seed(1, 500000)
		f := s.fixture
		// A real 500k-key head, with only the last row billable. No injected
		// counts or receipts. Only the single-view budget is shortened.
		f.exec(s.db, "UPDATE session_message SET type='user',data='{}' WHERE seq<500000")
		// The scheduler proves the exclusive attempts: its clock and processor
		// time stand still, and nothing else runs in these rounds.
		s.databases[0].schedule.cpu = func() time.Duration { return 0 }
		s.adapter.viewBudget = time.Nanosecond
		clock := &batchClock{now: time.Now()}
		s.databases[0].schedule.now = clock.read
		for i, delay := range []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute} {
			r := s.execute()
			if !r.databaseOutcome.More || !r.databaseOutcome.RetryAt.Equal(clock.read().Add(delay)) || s.coverage(s.core) != "complete" || s.input() != 1 || f.query("SELECT history_after FROM opencode_session_state") != "500000" {
				t.Fatalf("attempt %d %+v history=%s input=%d", i, r.databaseOutcome, s.coverage(s.core), s.input())
			}
			reason := usage.CurrentViewTimeout
			if i == 2 {
				reason = usage.CurrentViewLimit
			}
			if f.query("SELECT current_reason FROM opencode_session_state") != reason {
				t.Fatal("wrong limit evidence", i)
			}
			clock.advance(delay)
		}
		s.adapter.viewBudget = 0
		f.exec(s.db, "DELETE FROM session_message WHERE seq<500000")
		s.done()
		if s.input() != 1 || f.query("SELECT current_status FROM opencode_session_state") != "finalized" {
			t.Fatal("shortened member not restored")
		}
	})
}

// This is a test of the scale harness, not one of the acceptance sizes.
func TestOpenCodeScanScaleInstrumentation(t *testing.T) {
	if os.Getenv("AGENTDECK_OC_SCALE") != "1" {
		t.Skip("requires exclusive timing")
	}
	measureOpenCode(t, 2, 3)
}

func measureOpenCode(t *testing.T, sessions, each int) {
	t.Helper()
	var s *scheduledOpenCode
	var elapsed, wait time.Duration
	var records []traceRecord
	var peak atomic.Uint64
	if os.Getenv("AGENTDECK_OC_SCALE") == "verify" {
		s = scheduledFixture(t)
		s.seed(sessions, each)
		s.done()
	} else {

		stop, stopped := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(stopped)
			ticker := time.NewTicker(50 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-stop:
					return
				case <-ticker.C:
					var m runtime.MemStats
					runtime.ReadMemStats(&m)
					if m.HeapAlloc > peak.Load() {
						peak.Store(m.HeapAlloc)
					}
				}
			}
		}()
		defer func() { close(stop); <-stopped }()

		records = traced(t, func() {
			s = scheduledFixture(t)
			s.seed(sessions, each)
			before := s.core.DB.Stats()
			start := time.Now()
			s.done()
			elapsed = time.Since(start)
			wait = s.core.DB.Stats().WaitDuration - before.WaitDuration
		})
	}
	n := sessions * each
	if s.rows("page") != int64(n) || s.rows("publish") != int64(n) || s.rows("view") != int64(n) {
		t.Fatalf("partial import history=%d view=%d published=%d", s.rows("page"), s.rows("view"), s.rows("publish"))
	}
	s.checkKeys(n)
	f := s.fixture
	if f.query(`SELECT count(*) FROM opencode_record_state r JOIN opencode_session_state s USING(source_key)
 WHERE r.record_kind='current' AND r.generation=s.current_generation AND s.current_status='finalized' AND r.classification='attributed'
 AND (tokens_input,tokens_output,tokens_reasoning,tokens_cache_read,tokens_cache_write)=(1,2,3,4,5)
 AND EXISTS(SELECT 1 FROM usage_events e WHERE e.event_key=r.record_key AND e.source_path=r.source_key)`) != strconv.Itoa(n) {
		t.Fatal("current rows or values")
	}
	if f.query("SELECT count(*) FROM opencode_session_state WHERE current_status='finalized' AND history_done=1 AND current_observed_at IS NOT NULL") != strconv.Itoa(sessions) {
		t.Fatal("missing finalization")
	}
	if records != nil {
		var spool int64
		times := map[string][]time.Duration{}
		for _, u := range s.units {
			times[u.Kind] = append(times[u.Kind], u.Duration)
			spool = max(spool, u.Spool)
		}
		for _, kind := range []string{"page", "view", "publish"} {
			values := times[kind]
			slices.Sort(values)
			t.Logf("%s count=%d p95=%s max=%s", kind, len(values), values[(len(values)*95+99)/100-1], values[len(values)-1])
		}
		var coreNS int64
		var tx int
		for _, r := range records {
			if strings.HasPrefix(r.Stage, "tx.core.") {
				tx++
				coreNS += r.Dur
			}
		}
		t.Logf("sessions=%d keys=%d oldProjectionMinimum=%d elapsed=%s sampledHeapPeak=%d spoolPeak=%d coreTx=%d coreTxDuration=%s adapterPoolWait=%s historyObserved=%s lastCurrentObserved=%s", sessions, n, n*18*48, elapsed, peak.Load(), spool, tx, time.Duration(coreNS), wait, f.query("SELECT history_observed_at FROM logical_container_registrations"), f.query("SELECT max(current_observed_at) FROM opencode_session_state"))
	} else {
		t.Logf("verified initial sessions=%d keys=%d projectionLowerBound=%d", sessions, n, n*18*48)
	}
	if err := s.core.Close(); err != nil {
		t.Fatal(err)
	}
	core, err := store.Open(t.Context(), s.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { core.Close() })
	s.core, f.core = core, core
	s.attach()
	s.done()
	if s.rows("page")+s.rows("publish") != 0 {
		t.Fatal("unchanged restart rewrote bodies")
	}
	s.checkKeys(n)
	f.exec(s.db, `INSERT INTO session_message(id,session_id,time_created,time_updated,seq,type,data)
 SELECT printf('m%09d',?),'s000001',?,?,?,'assistant',data FROM session_message WHERE id='m000000001'`, n+1, n+1, n+1, each+1)
	s.done()
	if s.rows("page") != int64(each+1) || s.rows("publish") != int64(each+1) {
		t.Fatal("append rewrote unrelated sessions")
	}
	s.checkKeys(n + 1)
}

// An injected transaction deadline exercises T2's own shrinking and
// postponement. Successful calls always use the real source and ledger.
type openCodeTimedPages struct {
	historyPages
	sizes []int
	fail  bool
}

func (p *openCodeTimedPages) Page(ctx context.Context, m ingest.LogicalMark, after, upper string, rows int) (usage.LogicalHistoryPage, error) {
	if p.fail && strings.HasSuffix(m.Key.Stored, ":YQ") {
		p.sizes = append(p.sizes, rows)
		return usage.LogicalHistoryPage{}, context.DeadlineExceeded
	}
	return p.historyPages.Page(ctx, m, after, upper, rows)
}

func TestOpenCodeScanMinimumPage(t *testing.T) {
	s := scheduledFixture(t)
	f := s.fixture
	for _, id := range []string{"a", "b"} {
		f.session(s.db, id, 1)
		f.message(s.db, id, id, 0, 2, 3)
	}
	clock := &batchClock{now: time.Now()}
	src := s.databases[0]
	src.schedule.now = clock.read
	p := &openCodeTimedPages{historyPages: src.pages, fail: true}
	src.pages = p
	r := s.execute()
	if !slices.Equal(p.sizes, []int{1000, 500, 250, 125, 62, 31, 15, 7, 3, 1}) || !r.databaseOutcome.More || r.databaseOutcome.RetryAt.IsZero() || s.input() != 3 || s.coverage(s.core) != "partial" {
		t.Fatalf("sizes=%v outcome=%+v input=%d", p.sizes, r.databaseOutcome, s.input())
	}
	p.fail = false
	s.adapter.replayFromStart("force", false)
	s.done()
	if s.input() != 6 {
		t.Fatal("healthy member lost or counted twice")
	}
}

func TestOpenCodeScanCancelAndResume(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(1, 1001)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	pages := 0
	s.adapter.observe = func(u openCodeUnit) {
		if u.Kind == "page" {
			pages++
			if pages == 2 {
				cancel()
			}
		}
	}
	s.roundOnly(ctx)
	s.roundOnly(ctx)
	if ctx.Err() == nil || s.input() != 1000 || s.fixture.query("SELECT history_after FROM opencode_session_state") != "1000" {
		t.Fatal("cancelled page committed or earlier progress lost")
	}
	s.attach()
	s.done()
	if s.rows("page") != 1 {
		t.Fatal("cursor lost across restart")
	}
	s.checkKeys(1001)
}

func TestOpenCodeScanAutomaticSuccessor(t *testing.T) {
	for _, mode := range []string{"growth", "maintenance", "app-leaves"} {
		t.Run(mode, func(t *testing.T) {
			if runtime.GOOS != "darwin" {
				t.Skip("requires Darwin birth time")
			}
			w := newSweepWorker(t)
			f := &openCodeScanFixture{t: t, root: w.root, home: w.home, core: w.core}
			s := &scheduledOpenCode{batchRounds: w.batchRounds, fixture: f, db: f.create(true)}
			s.seed(1, 1001)
			s.attach()
			w.server.registry = s.registry
			w.server.databases[w.home] = s.databases
			s.databases[0].schedule.now = w.clock.read
			var once sync.Once
			arrived, release := make(chan struct{}), make(chan struct{})
			open := sync.OnceFunc(func() { close(release) })
			defer open()
			s.adapter.observe = func(u openCodeUnit) {
				if u.Kind != "page" {
					return
				}
				w.clock.advance(databaseSlice)
				once.Do(func() { close(arrived); <-release })
			}
			if mode == "maintenance" {
				w.server.maintenance = func() bool {
					select {
					case <-arrived:
						return true
					default:
						return false
					}
				}
			}
			start := func(req *wireRequest) { req.Serving = true; req.AppOwned = mode == "app-leaves" }
			first := w.send("first", ScopeBoth, start)
			select {
			case <-arrived:
			case <-time.After(time.Minute):
				t.Fatal("no source page")
			}
			switch mode {
			case "growth":
				s.appendRow(1002)
				open()
				result := first.result()
				w.idle()
				if result.Usage.State != "completed" || len(w.sweepsOf("first")) != 1 || w.sweepsOf("first")[0] == s.adapter.sweep {
					t.Fatalf("request moved past target %+v", result)
				}
				s.checkKeys(1002)
			case "maintenance":
				open()
				first.result()
				if w.idle() != 2 || s.input() != 1000 || w.coverage(w.core) != "partial" {
					t.Fatalf("maintenance crossed handoff input=%d", s.input())
				}
				w.server.maintenance = nil
				w.send("resume", ScopeUsage).result()
				w.idle()
				s.checkKeys(1001)
			case "app-leaves":
				cli := w.send("cli", ScopeUsage)
				first.conn.Close()
				open()
				if result := cli.result(); result.ErrorFor(ScopeUsage) != nil {
					t.Fatalf("CLI lost %+v", result)
				}
				w.idle()
				s.checkKeys(1001)
			}
		})
	}
}

func TestOpenCodeScanRebind(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(1, 2)
	a := s.adapter
	a.bind(s.core, s.registry, nil, nil)
	defer a.bind(nil, nil, nil, nil)
	ctx := t.Context()
	if err := a.List(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Capture(ctx, a.source.container, ingest.CommittedRegistration{Version: 1}); !errors.Is(err, store.ErrCoverageConflict) || !errors.Is(err, ingest.ErrSourceChanged) {
		t.Fatalf("stale staged roster: %v", err)
	}
	if err := a.List(ctx); err != nil {
		t.Fatal(err)
	}
	frozen := a.sweep
	snap, c, err := a.Capture(ctx, a.source.container, ingest.CommittedRegistration{})
	if err != nil {
		t.Fatal(err)
	}
	var m ingest.LogicalMark
	for _, mark := range a.marks {
		m = mark
	}
	h, err := a.Head(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	s.appendRow(3)
	page, err := a.Page(ctx, m, "", h.Upper, 1000)
	if err != nil || page.Through != "2" || len(page.Records) != 2 || !page.Done {
		t.Fatalf("expanded head %v %+v", err, page)
	}
	if err = snap.Close(); err != nil {
		t.Fatal(err)
	}
	s.fixture.session(s.db, "new", 3)
	next, c2, err := a.Capture(ctx, a.source.container, ingest.CommittedRegistration{})
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	fresh := a.marks[m.Key.Stored]
	if len(a.marks) != 1 || a.Sweep(c2) != frozen || c.Generation == c2.Generation || fresh.CapturedToken == m.CapturedToken || a.Sweep(c) != "" {
		t.Fatal("identity or roster changed incorrectly")
	}
	if _, err = a.Head(ctx, m); !errors.Is(err, ingest.ErrPlanMismatch) {
		t.Fatal("stale token")
	}
	if more, err := a.grown(ctx, c2); err != nil || !more {
		t.Fatal("WAL growth", err)
	}
	a.Renew()
	if err = a.List(ctx); err != nil || a.sweep == frozen || len(a.marks) != 2 {
		t.Fatal("list not renewed", err)
	}
}

func TestOpenCodeScanFailureAndReplacement(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(1, 3)
	s.done()
	f := s.fixture
	original := f.setAside(s.db, "old")
	r := s.execute()
	if s.input() != 3 || s.coverage(s.core) != "partial" || r.publication == nil || r.publication.Header.UsageCoverage.State == "complete" {
		t.Fatalf("missing: %v", r.databaseOutcome)
	}
	broken := f.connect(false)
	f.exec(broken, "CREATE TABLE session_v2(id TEXT PRIMARY KEY)")
	s.execute()
	if s.input() != 3 || s.coverage(s.core) != "partial" {
		t.Fatal("unreadable became empty")
	}
	f.setAside(broken, "unsupported")
	f.move(original, f.path())
	s.db = f.connect(true)
	s.done()
	s.checkKeys(3)
	// Replace the file after the terminal source transaction, before the
	// round checks the head and commits its page.
	s.appendRow(4)
	swapped := false
	s.adapter.observe = func(u openCodeUnit) {
		if !swapped && u.Kind == "page" {
			swapped = true
			f.setAside(s.db, "discarded")
			s.db = f.create(true)
			s.seed(1, 5)
		}
	}
	s.execute()
	if !swapped || s.input() != 3 || s.coverage(s.core) == "complete" {
		t.Fatal("stale candidate committed")
	}
	s.done()
	s.checkKeys(5)
}

func TestOpenCodeScanStagingConflict(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(2, 1)
	f := s.fixture
	f.exec(s.core.DB, `CREATE TRIGGER lose_stage AFTER UPDATE OF head_evidence ON opencode_session_state
 WHEN json_extract(NEW.head_evidence,'$.stage') IS NOT NULL AND NEW.source_key=(SELECT path FROM usage_source_files WHERE session_id='s000001')
 BEGIN UPDATE opencode_session_state SET head_evidence=json_remove(head_evidence,'$.stage') WHERE source_key=NEW.source_key; END`)
	r := s.execute()
	if s.input() != 2 || s.coverage(s.core) != "complete" || !r.databaseOutcome.More || f.query("SELECT count(*) FROM opencode_session_state WHERE current_status='finalized'") != "1" {
		t.Fatalf("stage conflict affected container %+v", r.databaseOutcome)
	}
	f.exec(s.core.DB, "DROP TRIGGER lose_stage")
	s.adapter.replayFromStart("retry", false)
	s.done()
	s.checkKeys(2)
}

func TestOpenCodeScanRelist(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(1, 1001)
	f := s.fixture
	f.session(s.db, "parent", 1)
	f.exec(s.db, `INSERT INTO session_message(id,session_id,seq,time_created,time_updated,type,data) VALUES ('edge','parent',0,1,1,'user','{}');
 UPDATE session_v2 SET fork_session_id='parent',fork_boundary='{"type":"through","messageID":"edge"}' WHERE id='s000001'`)
	changed := false
	s.adapter.observe = func(u openCodeUnit) {
		if u.Kind == "page" && u.Rows == 1000 && !changed {
			changed = true
			f.exec(s.db, `UPDATE session_v2 SET fork_boundary='{"type":"before","messageID":"edge"}' WHERE id='s000001'`)
		}
	}
	r := s.execute()
	if !changed || !s.databases[0].schedule.restart || !r.databaseOutcome.More || !r.databaseOutcome.RetryAt.IsZero() || s.input() != 1000 {
		t.Fatalf("expected immediate relist %+v input %d", r.databaseOutcome, s.input())
	}
	old := s.adapter.sweep
	r = s.roundOnly(t.Context())
	if !r.databaseOutcome.More || s.adapter.sweep == old || !s.databases[0].schedule.relisted {
		t.Fatalf("missing replacement list %+v", r.databaseOutcome)
	}
	s.done()
	s.checkKeys(1001)
}

func TestOpenCodeScanTwoMemberResume(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(1, 1001)
	f := s.fixture
	f.session(s.db, "a", 1)
	f.message(s.db, "a", "a1", 0, 2, 7)
	clock := &batchClock{now: time.Now()}
	s.databases[0].schedule.now = clock.read
	s.adapter.observe = func(u openCodeUnit) {
		if u.Kind == "page" && u.Rows == 1000 {
			clock.advance(databaseSlice)
		}
	}
	r := s.execute(waitingRound)
	if !r.databaseOutcome.More || s.input() != 1007 || f.query("SELECT count(*) FROM opencode_session_state WHERE history_done=1") != "1" {
		t.Fatalf("first %+v input=%d", r.databaseOutcome, s.input())
	}
	old := s.adapter.sweep
	var token string
	for k, m := range s.adapter.marks {
		if strings.HasSuffix(k, ":YQ") {
			token = m.CapturedToken
		}
	}
	s.attach()
	s.done()
	if token == "" || s.adapter.sweep != old || s.rows("page") != 1 || s.input() != 1008 {
		t.Fatalf("resume %v %d", s.units, s.input())
	}
	if got := f.query(`SELECT committed_token FROM source_domain_checkpoints WHERE inventory_id=(SELECT inventory_id FROM domain_coverage_heads WHERE singleton=1) AND source_path LIKE '%:YQ'`); got == "" || got == token {
		t.Fatal("old inventory token reused")
	}
}

func TestOpenCodeScanShortActive(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(1, 1)
	s.adapter.observe = func(u openCodeUnit) {
		switch u.Kind {
		case "list":
			s.appendRow(2)
		case "head":
			if u.Rows == 2 {
				s.appendRow(3)
			}
		}
	}
	r := s.execute()
	if !r.databaseOutcome.More || s.fixture.query("SELECT history_upper FROM opencode_session_state") != "2" {
		t.Fatalf("expanded frozen range %+v", r.databaseOutcome)
	}
	s.checkKeys(2)
	s.adapter.observe = nil
	s.done()
	s.checkKeys(3)
}

type cancelAfterOpenCodeList struct {
	historyPages
	cancel context.CancelFunc
}

func (p cancelAfterOpenCodeList) List(ctx context.Context) error {
	err := p.historyPages.List(ctx)
	if err == nil {
		p.cancel()
	}
	return err
}

type cancelAtOpenCodeFreeze struct {
	localRequests
	cancel context.CancelFunc
}

func (cancelAtOpenCodeFreeze) waiting() bool         { return false }
func (q cancelAtOpenCodeFreeze) freeze(string) error { q.cancel(); return nil }

func TestOpenCodeScanCanceledRoster(t *testing.T) {
	for _, point := range []string{"listed", "returned", "frozen", "empty", "replacement"} {
		t.Run(point, func(t *testing.T) {
			s := scheduledFixture(t)
			f := s.fixture
			f.session(s.db, "reopened", 1)
			f.message(s.db, "reopened", "a", 1, 2, 7)
			s.done()
			const state = `SELECT json_array(current_status,current_generation,current_observed_at,current_verified_at,history_sweep_id,history_after,history_upper,history_done) FROM opencode_session_state`
			before := f.query(state)
			f.exec(s.db, "DELETE FROM session_v2")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			src := s.databases[0]
			switch point {
			case "listed":
				s.adapter.observe = func(u openCodeUnit) {
					if u.Kind == "list" && u.Rows == 0 {
						cancel()
					}
				}
				s.roundOnly(ctx)
				s.adapter.observe = nil
				if s.adapter.staged {
					t.Fatal("cancelled list still staged")
				}
			case "returned", "empty", "replacement":
				src.pages = cancelAfterOpenCodeList{src.pages, cancel}
				s.roundOnly(ctx)
				src.pages = s.adapter
			case "frozen":
				s.roundOnly(ctx)
				s.roundOnly(ctx, func(r *round) { r.requests = cancelAtOpenCodeFreeze{cancel: cancel} })
			}
			if ctx.Err() != context.Canceled || f.query(state) != before || s.input() != 7 {
				t.Fatal("did not reach cancellation with intact prior state")
			}
			if point == "empty" {
				s.done()
				if f.query("SELECT current_status FROM opencode_session_state") != "absent" || s.input() != 7 || f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='retained' AND generation=0") != "1" {
					t.Fatal("real empty roster not confirmed")
				}
				return
			}
			if point == "replacement" {
				f.setAside(s.db, "old")
				s.db = f.create(true)
				f.session(s.db, "replacement", 3)
				f.message(s.db, "replacement", "b", 1, 4, 11)
				s.roundOnly(t.Context())
				if s.adapter.staged || f.query(state) != before {
					t.Fatal("kept rejected roster or wrote absence")
				}
				s.done()
				if s.input() != 18 {
					t.Fatal("replacement did not resume")
				}
				return
			}
			f.session(s.db, "reopened", 3)
			var present int
			if err := s.db.QueryRow("SELECT count(*) FROM session_v2").Scan(&present); err != nil || present != 1 {
				t.Fatalf("source member count %d: %v", present, err)
			}
			r := s.roundOnly(t.Context())
			if f.query(state) != before || s.input() != 7 || !r.databaseOutcome.More || !s.adapter.staged || len(s.adapter.marks) != 1 {
				t.Fatalf("stale absence or missing relist: %s -> %s, %+v", before, f.query(state), r.databaseOutcome)
			}
			s.done()
			if f.query("SELECT current_status FROM opencode_session_state") != "finalized" || s.input() != 7 {
				t.Fatal("fresh roster failed to settle")
			}
		})
	}
}

func TestOpenCodeScanAcceptedRosterSurvivesYield(t *testing.T) {
	s := scheduledFixture(t)
	f := s.fixture
	f.session(s.db, "a", 1)
	f.message(s.db, "a", "first", 1, 2, 7)
	s.done()
	f.message(s.db, "a", "second", 2, 3, 5)
	clock := &batchClock{now: time.Now()}
	schedule := &s.databases[0].schedule
	schedule.now = clock.read
	s.adapter.observe = func(u openCodeUnit) {
		if u.Kind == "head" {
			schedule.rows[u.Key] = 1
		}
		if u.Kind == "page" {
			clock.advance(databaseSlice)
		}
	}
	first := s.execute(waitingRound)
	sweep := s.adapter.sweep
	if first.databaseOutcome.Yielded != "waiting" || s.adapter.staged || schedule.open != sweep || f.query("SELECT history_after FROM opencode_session_state") != "1" {
		t.Fatalf("not paused at first page: %+v", first.databaseOutcome)
	}
	f.session(s.db, "b", 4)
	f.message(s.db, "b", "later", 1, 5, 11)
	s.adapter.observe = nil
	next := s.roundOnly(t.Context())
	if !next.databaseOutcome.More || s.adapter.sweep != sweep || s.input() != 12 || f.query("SELECT history_done FROM opencode_session_state") != "1" {
		t.Fatalf("lost accepted range or widened it: %+v input=%d", next.databaseOutcome, s.input())
	}
	s.done()
	if s.input() != 23 || s.adapter.sweep == sweep {
		t.Fatal("successor lost the new session")
	}
}

func TestOpenCodeScanRosterChurn(t *testing.T) {
	s := scheduledFixture(t)
	f := s.fixture
	f.session(s.db, "stable", 1)
	f.message(s.db, "stable", "old", 1, 2, 7)
	s.done()
	f.message(s.db, "stable", "waiting", 2, 4, 5)
	s.units = nil
	first := s.roundOnly(t.Context())
	if !first.databaseOutcome.More || !s.adapter.staged || s.rows("list") != 1 {
		t.Fatalf("missing staged list: %+v", first.databaseOutcome)
	}
	for i := 1; i <= 4; i++ {
		id := fmt.Sprintf("other-%d", i)
		f.session(s.db, id, 10+i)
		f.message(s.db, id, id, 1, 20+i, i)
		s.units = nil
		r := s.roundOnly(t.Context())
		if err := r.snapshot().ErrorFor(ScopeBoth); err != nil || !r.databaseOutcome.More || !r.databaseOutcome.RetryAt.IsZero() {
			t.Fatalf("round %d: err=%v outcome=%+v", i, err, r.databaseOutcome)
		}
		t.Logf("round %d list=%d pages=%d input=%d", i, s.rows("list"), s.rows("page"), s.input())
		if i == 1 && (s.input() != 12 || f.query("SELECT count(*) FROM usage_events WHERE event_id='waiting' AND input_tokens=5") != "1") {
			t.Fatal("unrelated addition blocked the staged member or widened its sweep")
		}
		if i == 3 && (s.input() != 15 || f.query("SELECT count(*) FROM usage_events WHERE event_id IN ('other-1','other-2')") != "2") {
			t.Fatal("new members not served by the next sweep during churn")
		}
	}
	s.done()
	if s.input() != 22 || f.query("SELECT count(*) FROM opencode_session_state WHERE current_status='finalized'") != "5" {
		t.Fatal("did not settle all new members")
	}
}

// A reappearance after capture but before the database slice must not be
// hidden by the historical inventory. Force a real file batch in the gap.
func TestOpenCodeScanRosterAtDatabaseUnit(t *testing.T) {
	s := scheduledFixture(t)
	f := s.fixture
	f.session(s.db, "stable", 1)
	f.message(s.db, "stable", "old", 1, 2, 7)
	f.session(s.db, "returning", 2)
	f.message(s.db, "returning", "kept", 1, 3, 8)
	s.done()
	const state = `SELECT json_array(current_status,current_generation,current_observed_at,current_verified_at)
 FROM opencode_session_state s JOIN usage_source_files f ON f.path=s.source_key WHERE f.session_id='returning'`
	before := f.query(state)
	f.exec(s.db, "DELETE FROM session_v2 WHERE id='returning'")
	f.message(s.db, "stable", "waiting", 2, 4, 5)
	first := s.roundOnly(t.Context())
	if !first.databaseOutcome.More || !s.adapter.staged || len(s.adapter.marks) != 1 {
		t.Fatal("expected stable alone")
	}
	s.file("between", 10, true)
	reopened := false
	sweep := s.adapter.sweep
	checks := 0
	r := s.roundOnly(t.Context(), func(r *round) {
		s.adapter.observe = func(u openCodeUnit) {
			if u.Kind == "roster" {
				checks++
				if !reopened || r.publication == nil || s.input() != 25 {
					t.Fatal("roster check outside the file publication / first history write boundary")
				}
			}
		}
		r.beforeServingBatch = func(int) {
			if !reopened {
				reopened = true
				f.session(s.db, "returning", 5)
			}
		}
	})
	if err := r.snapshot().ErrorFor(ScopeBoth); err != nil || !reopened || !r.databaseOutcome.More ||
		f.query("SELECT count(*) FROM usage_events WHERE event_id='waiting'") != "1" || s.input() != 30 {
		t.Fatalf("file or history did not progress: err=%v reopened=%v input=%d outcome=%+v", err, reopened, s.input(), r.databaseOutcome)
	}
	s.adapter.observe = nil
	if checks != 1 || r.duty.done != sweep || f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='current' AND tokens_input=5") != "1" {
		t.Fatalf("missing roster check, frozen duty or current publication: checks=%d duty=%+v", checks, r.duty)
	}
	if after := f.query(state); after != before {
		t.Fatalf("pre-file list confirmed absence after reappearance: %s -> %s", before, after)
	}
	s.done()
	if f.query("SELECT count(*) FROM opencode_session_state WHERE current_status='finalized'") != "2" {
		t.Fatal("successor did not observe both members")
	}
}

func TestOpenCodeScanRosterBudget(t *testing.T) {
	for _, mode := range []string{"timeout", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			s := scheduledFixture(t)
			f := s.fixture
			f.session(s.db, "stable", 1)
			f.message(s.db, "stable", "old", 1, 2, 7)
			f.session(s.db, "gone", 2)
			f.message(s.db, "gone", "kept", 1, 3, 8)
			s.done()
			f.exec(s.db, "DELETE FROM session_v2 WHERE id='gone'")
			f.message(s.db, "stable", "waiting", 2, 4, 5)
			const state = `SELECT json_array(current_status,current_generation,current_verified_at)
 FROM opencode_session_state s JOIN usage_source_files f ON f.path=s.source_key WHERE f.session_id='gone'`
			before := f.query(state)
			first := s.roundOnly(t.Context())
			sweep := s.adapter.sweep
			if !first.databaseOutcome.More || !s.adapter.staged || len(s.adapter.marks) != 1 {
				t.Fatal("missing staged member")
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			schedule := &s.databases[0].schedule
			clock := &batchClock{now: time.Now()}
			schedule.now = clock.read
			reads, checks := 0, 0
			schedule.readContext = func(ctx context.Context) (context.Context, context.CancelFunc) {
				reads++
				if mode == "timeout" && reads == 2 { // Capture, then CurrentRoster
					return context.WithDeadline(ctx, time.Time{})
				}
				return context.WithTimeout(ctx, databaseReadLimit)
			}
			s.adapter.observe = func(u openCodeUnit) {
				if u.Kind == "roster" {
					checks++
					if mode == "cancel" {
						cancel()
					}
				}
			}
			r := s.roundOnly(ctx)
			schedule.readContext = nil
			s.adapter.observe = nil
			if checks != 1 || f.query(state) != before {
				t.Fatalf("unproven absence: checks=%d state=%s", checks, f.query(state))
			}
			if mode == "cancel" {
				if r.snapshot().Usage.ErrorCode != "cancelled" || s.input() != 15 {
					t.Fatalf("cancelled roster proceeded: %+v input=%d", r.snapshot().Usage, s.input())
				}
				return
			}
			if r.duty.done != sweep || s.input() != 20 || !r.databaseOutcome.More || !r.databaseOutcome.RetryAt.After(clock.read()) ||
				f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='current' AND tokens_input=5") != "1" {
				t.Fatalf("lost member work or retry: duty=%+v outcome=%+v input=%d", r.duty, r.databaseOutcome, s.input())
			}
			clock.advance(databaseRetryDelays[0])
			s.done()
			if f.query("SELECT count(*) FROM opencode_session_state WHERE current_status='absent'") != "1" || s.input() != 20 {
				t.Fatal("fresh observation did not settle absence")
			}
		})
	}
}

// Spend simulated seconds in the actual roster check or first page. The
// initial file publication can split the database slice into two calls.
func TestOpenCodeScanRosterSlice(t *testing.T) {
	for _, tc := range []struct {
		name         string
		roster, page int
		file, waits  bool
		yield        string
	}{
		{"roster", 11, 0, false, true, "waiting"},
		{"page", 0, 11, false, true, "waiting"},
		{"append", 11, 0, true, false, "sources"},
		{"new", 11, 0, false, false, "sources"},
		{"shared", 6, 4, true, true, "waiting"},
		{"below", 9, 0, true, true, ""},
		{"quiet", 11, 0, true, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := scheduledFixture(t)
			f := s.fixture
			ids := []string{"a", "b", "c"}
			for i, id := range ids {
				f.session(s.db, id, 1+i)
				f.message(s.db, id, "old-"+id, 1, 10+i, 7)
			}
			s.done()
			for i, id := range ids {
				f.message(s.db, id, "later-"+id, 2, 20+i, 5)
			}
			ctx := t.Context()
			first := s.roundOnly(ctx)
			sweep := s.adapter.sweep
			if !first.databaseOutcome.More || !s.adapter.staged || len(s.adapter.marks) != 3 {
				t.Fatal("expected three staged members")
			}
			// A mismatch defers absence but does not buy a second slice.
			f.session(s.db, "unrelated", 30)
			f.message(s.db, "unrelated", "next-sweep", 1, 31, 3)
			var path string
			var files int64
			if tc.file {
				path = s.file("today", 10, true)
				files = 10
			}
			clock := &batchClock{now: time.Now()}
			s.databases[0].schedule.now = clock.read
			var active *round
			checks, pages := 0, 0
			s.adapter.observe = func(u openCodeUnit) {
				switch u.Kind {
				case "roster":
					checks++
					if tc.file && (active.publication == nil || s.input() != 21+files) {
						t.Fatal("roster preceded file publication")
					}
					switch tc.name {
					case "append":
						appendServingRecord(t, path, s.now, 30)
						files += 30
					case "new":
						s.file("new", 30, true)
						files += 30
					}
					clock.advance(time.Duration(tc.roster) * time.Second)
				case "page":
					pages++
					if pages == 1 {
						clock.advance(time.Duration(tc.page) * time.Second)
					}
				}
			}
			r := s.roundOnly(ctx, func(r *round) {
				active = r
				if tc.waits {
					waitingRound(r)
				}
			})
			history := func() int64 {
				return count(t, s.core.DB, "SELECT count(*) FROM usage_events WHERE event_id IN ('later-a','later-b','later-c') AND input_tokens=5")
			}
			current := count(t, s.core.DB, "SELECT count(*) FROM opencode_record_state WHERE record_kind='current' AND tokens_input=5")
			got := history()
			t.Logf("roster=%ds page=%ds checks=%d pages=%d history=%d current=%d coverage=%s outcome=%+v",
				tc.roster, tc.page, checks, pages, got, current, s.coverage(s.core), r.databaseOutcome)
			if err := r.snapshot().ErrorFor(ScopeBoth); err != nil || checks != 1 || !r.databaseOutcome.More ||
				!r.databaseOutcome.RetryAt.IsZero() || r.databaseOutcome.Yielded != tc.yield || int64(pages) != got {
				t.Fatalf("unexpected slice: %v %+v", err, r.databaseOutcome)
			}
			if tc.yield != "" {
				if s.coverage(s.core) != "partial" || r.duty.sweep != sweep ||
					tc.page == 0 && got+current != 1 || tc.page != 0 && got != 1 {
					t.Fatalf("missed the first useful boundary: duty=%+v", r.duty)
				}
				r = s.roundOnly(ctx, waitingRound)
			}
			if r.duty.done != sweep || !r.databaseOutcome.More || checks != 1 || history() != 3 || s.input() != 36+files {
				t.Fatalf("lost or widened sweep: duty=%+v checks=%d input=%d", r.duty, checks, s.input())
			}
			s.adapter.observe = nil
			s.done()
			if s.input() != 39+files || f.query("SELECT count(*) FROM usage_events WHERE event_id='next-sweep'") != "1" {
				t.Fatal("successor failed to settle the new member")
			}
		})
	}
}

// The first file publication lends the database one turn. The later call
// must remember both its cost and whether it actually committed a unit.
func TestOpenCodeScanOwedHeadBoundary(t *testing.T) {
	for _, tc := range []struct {
		name         string
		roster, head int
		yield        string
		failed       bool
	}{
		{"below", 6, 3, "", false},
		{"at", 6, 4, "waiting", false},
		{"instant", 0, 10, "waiting", false},
		{"quiet", 6, 4, "", false},
		{"append", 6, 4, "sources", false},
		{"failed", 6, 4, "waiting", true},
		{"failed-full", 10, 0, "waiting", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := scheduledFixture(t)
			f, ctx := s.fixture, t.Context()
			ids := []string{"a", "b", "c"}
			for i, id := range ids {
				f.session(s.db, id, i+1)
				f.message(s.db, id, "old-"+id, 1, i+10, 7)
			}
			s.done()
			for i, id := range ids {
				f.message(s.db, id, "later-"+id, 2, i+20, 5)
			}
			s.roundOnly(ctx)
			sweep := s.adapter.sweep
			if tc.failed {
				// The first three attempts (current a, history a, current b)
				// fail. No unit succeeded before returning to the files.
				f.exec(s.db, "DELETE FROM session_v2 WHERE id IN ('a','b')")
			} else {
				f.session(s.db, "unrelated", 30)
			}
			today := s.file("today", 10, true)
			s.file("older", 20, false)
			clock := &batchClock{now: time.Now()}
			schedule := &s.databases[0].schedule
			schedule.now = clock.read
			current := func() int64 {
				return count(t, s.core.DB, "SELECT count(*) FROM opencode_record_state WHERE record_kind='current' AND tokens_input=5")
			}
			history := func() int64 {
				return count(t, s.core.DB, "SELECT count(*) FROM usage_events WHERE event_id IN ('later-a','later-b','later-c')")
			}
			var active *round
			var firstHead string
			checks, gaps, pages := 0, 0, 0
			s.adapter.observe = func(u openCodeUnit) {
				switch u.Kind {
				case "roster":
					checks++
					if active.publication == nil || s.input() != 31 || current() != 0 {
						t.Fatal("roster outside first file publication boundary")
					}
					clock.advance(time.Duration(tc.roster) * time.Second)
				case "head":
					if firstHead == "" {
						firstHead = u.Key
						if gaps != 1 || pages != 0 || history() != 0 || s.input() != 51 {
							t.Fatal("expected read-only head after remaining files")
						}
						if tc.name == "append" {
							appendServingRecord(t, today, s.now, 30)
						}
						clock.advance(time.Duration(tc.head) * time.Second)
					}
				case "page":
					pages++
				}
			}
			r := s.roundOnly(ctx, func(r *round) {
				active = r
				if tc.name != "quiet" && tc.name != "append" {
					waitingRound(r)
				}
				r.beforeServingBatch = func(int) {
					if checks == 1 && gaps == 0 {
						gaps++
						if tc.failed {
							if current() != 0 || len(schedule.retries) != fruitlessUnits {
								t.Fatalf("missing unsuccessful turn: current=%d retries=%v", current(), schedule.retries)
							}
							f.session(s.db, "b", 32)
						} else if current() != 1 {
							t.Fatal("owed turn did not finalize exactly one member")
						}
						clock.advance(11 * time.Second) // file work is not database time
					}
				}
			})
			t.Logf("database=%d+%d file=11 failed=%t checks=%d gaps=%d pages=%d current=%d history=%d outcome=%+v",
				tc.roster, tc.head, tc.failed, checks, gaps, pages, current(), history(), r.databaseOutcome)
			if checks != 1 || firstHead == "" || r.databaseOutcome.Yielded != tc.yield || !r.databaseOutcome.More || !r.databaseOutcome.RetryAt.IsZero() {
				t.Fatal("missed head boundary or immediate successor")
			}
			if tc.yield == "" {
				if current() != 3 || history() != 3 || s.coverage(s.core) != "complete" || r.duty.done != sweep {
					t.Fatal("early yield or lost member")
				}
				return
			}
			if current() != 1 || history() != 0 || pages != 0 || s.coverage(s.core) != "partial" || r.duty.sweep != sweep {
				t.Fatal("wanted exactly one useful commit across both turns")
			}
			if tc.name == "at" {
				// Start the next inventory with a different, uncached head
				// in the same sweep. It still needs its own first commit.
				schedule.currentTurn, schedule.lastHistory = false, firstHead
				read := false
				s.adapter.observe = func(u openCodeUnit) {
					if u.Kind == "head" && !read {
						read = true
						if u.Key == firstHead || current() != 1 || history() != 0 {
							t.Fatal("not a fresh read-only turn")
						}
						clock.advance(databaseSlice)
					}
				}
				s.file("next-today", 11, true)
				s.file("next-older", 22, false)
				resumedFiles := false
				next := s.roundOnly(ctx, waitingRound, func(r *round) {
					r.beforeServingBatch = func(int) {
						if read && !resumedFiles {
							resumedFiles = true
							if current()+history() != 2 {
								t.Fatal("new inventory returned to files without its own commit")
							}
						}
					}
				})
				if !read || !resumedFiles || next.inventoryID == r.inventoryID || next.duty.sweep != sweep ||
					next.databaseOutcome.Yielded != "waiting" || current()+history() != 2 {
					t.Fatalf("progress leaked across inventories: current=%d history=%d outcome=%+v", current(), history(), next.databaseOutcome)
				}
				s.adapter.observe = nil
				last := s.roundOnly(ctx, waitingRound)
				if last.duty.done != sweep || history() != 3 || current() != 3 {
					t.Fatal("frozen sweep did not finish")
				}
			}
		})
	}
}

// The first page admits the slot. Even without a roster to confirm, its
// time and progress belong to this inventory when the files hand back.
func TestOpenCodeScanFirstAdmissionSlice(t *testing.T) {
	for _, tc := range []struct {
		name       string
		page, head int
		yield      string
	}{
		{"below", 6, 3, ""},
		{"split", 6, 4, "waiting"},
		{"spent", 10, 0, "waiting"},
		{"instant", 0, 10, "waiting"},
		{"quiet", 10, 0, ""},
		{"append", 6, 4, "sources"},
		{"after-empty", 6, 4, "waiting"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := scheduledFixture(t)
			f, ctx := s.fixture, t.Context()
			if tc.name == "after-empty" {
				s.done()
				if s.adapter.capture.State != ingest.ObservedEmpty {
					t.Fatal("expected an empty observation")
				}
			}
			for i, id := range []string{"a", "b", "c"} {
				f.session(s.db, id, i+1)
				f.message(s.db, id, "msg-"+id, 1, i+10, 5)
			}
			history := func() int64 {
				return count(t, s.core.DB, "SELECT count(*) FROM usage_events WHERE client='opencode' AND input_tokens=5")
			}
			registered := func() int64 {
				return count(t, s.core.DB, "SELECT count(*) FROM logical_container_registrations WHERE container_slot='local-db' AND lineage<>''")
			}
			unverified := func() int64 {
				return count(t, s.core.DB, "SELECT count(*) FROM opencode_session_state WHERE current_status='pending' AND current_generation=0 AND current_verified_at IS NULL")
			}
			first := s.roundOnly(ctx)
			sweep := s.adapter.sweep
			if !first.databaseOutcome.More || !s.adapter.staged || s.adapter.capture.State != ingest.FirstAdmission || registered() != 0 {
				t.Fatal("expected a staged first admission without a lineage")
			}
			today := s.file("today", 10, true)
			s.file("older", 20, false)
			clock := &batchClock{now: time.Now()}
			s.databases[0].schedule.now = clock.read
			var active *round
			pages, tail := 0, 0
			gap := false
			s.adapter.observe = func(u openCodeUnit) {
				if u.Kind == "roster" {
					t.Fatal("first admission attempted to confirm absences")
				}
				if gap {
					tail++
					if tail == 1 {
						if u.Kind != "head" || history() != 1 || unverified() != 1 || s.input() != 35 {
							t.Fatalf("unexpected reentry: %s input=%d", u.Kind, s.input())
						}
						if tc.name == "append" {
							appendServingRecord(t, today, s.now, 30)
						}
						clock.advance(time.Duration(tc.head) * time.Second)
					}
				}
				if u.Kind == "page" {
					pages++
					if pages == 1 {
						if active.publication == nil || s.input() != 10 || registered() != 0 || history() != 0 {
							t.Fatal("files not published first or premature registration")
						}
						clock.advance(time.Duration(tc.page) * time.Second)
					}
				}
			}
			r := s.roundOnly(ctx, func(r *round) {
				active = r
				if tc.yield == "waiting" || tc.name == "below" {
					waitingRound(r)
				}
				r.beforeServingBatch = func(int) {
					if pages != 0 && !gap {
						gap = true
						if pages != 1 || history() != 1 || registered() != 1 || unverified() != 1 || s.input() != 15 {
							t.Fatal("first page did not admit exactly one pending member")
						}
						clock.advance(11 * time.Second)
					}
				}
			})
			s.adapter.observe = nil
			t.Logf("db=%d+%d file=11 tail=%d history=%d unverified=%d coverage=%s outcome=%+v",
				tc.page, tc.head, tail, history(), unverified(), s.coverage(s.core), r.databaseOutcome)
			if err := r.snapshot().ErrorFor(ScopeBoth); err != nil || !gap || r.databaseOutcome.Yielded != tc.yield {
				t.Fatalf("first admission slice: err=%v outcome=%+v", err, r.databaseOutcome)
			}
			total := int64(45)
			if tc.yield != "" {
				if !r.databaseOutcome.More || !r.databaseOutcome.RetryAt.IsZero() || r.duty.sweep != sweep ||
					s.coverage(s.core) != "partial" || history() != 1 || pages != 1 || unverified() != 1 ||
					tail > 1 || (tail == 0) != (tc.page == 10) {
					t.Fatal("missed first safe boundary")
				}
				if tc.name == "append" {
					total += 30
				}
				next := s.roundOnly(ctx, waitingRound)
				if next.inventoryID == r.inventoryID {
					t.Fatal("expected a fresh inventory")
				}
				r = next
			}
			if r.duty.done != sweep || r.databaseOutcome.More || s.coverage(s.core) != "complete" || registered() != 1 ||
				history() != 3 || s.input() != total || f.query("SELECT count(*) FROM opencode_session_state WHERE current_status='finalized'") != "3" {
				t.Fatalf("did not complete original sweep: duty=%+v input=%d outcome=%+v", r.duty, s.input(), r.databaseOutcome)
			}
		})
	}
}
