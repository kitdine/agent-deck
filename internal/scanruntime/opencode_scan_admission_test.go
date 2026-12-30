package scanruntime

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

// Admission and ordering use actual inventory, history, and current writers.
func TestOpenCodeScanAdmissionAndOrdering(t *testing.T) {
	const registrations = "SELECT count(*) FROM logical_container_registrations WHERE client='opencode'"
	settle := func(t *testing.T, s *scheduledOpenCode) {
		t.Helper()
		for range 6 {
			if r := s.execute(); !r.databaseOutcome.More && s.coverage(s.core) == "complete" {
				return
			}
		}
		t.Fatalf("not settled: %s", s.coverage(s.core))
	}
	t.Run("missing first", func(t *testing.T) {
		s := scheduledFixture(t)
		f := s.fixture
		f.session(s.db, "s", 1)
		f.message(s.db, "s", "m", 1, 2, 10)
		saved := f.setAside(s.db, "gone")
		r := s.execute()
		if f.query(registrations) != "0" || s.input() != 0 || r.snapshot().ErrorFor(ScopeBoth) != nil {
			t.Fatalf("registrations=%s result=%+v", f.query(registrations), r.snapshot())
		}
		f.move(saved, f.path())
		s.db = f.connect(true)
		settle(t, s)
		if s.input() != 10 {
			t.Fatal(s.input())
		}
	})
	t.Run("unreadable first", func(t *testing.T) {
		s := scheduledFixture(t)
		f := s.fixture
		f.setAside(s.db, "gone")
		f.writeDatabase([]byte(strings.Repeat("not a database ", 1000)))
		r := s.execute()
		if f.query(registrations) != "0" || s.input() != 0 || r.publication != nil && r.publication.Header.UsageCoverage.State == "complete" {
			t.Fatalf("registrations=%s outcome=%+v", f.query(registrations), r.databaseOutcome)
		}
	})
	t.Run("same native IDs as Codex", func(t *testing.T) {
		s := scheduledFixture(t)
		f := s.fixture
		writeServingSource(t, s.home, "same", time.Now(), 19)
		settle(t, s)
		nativeID := f.query("SELECT event_id FROM usage_events WHERE client='codex'")
		if nativeID == "" {
			t.Fatal("Codex has no native event ID to share with the database fixture")
		}
		f.session(s.db, "same", 1)
		f.message(s.db, "same", nativeID, 1, 2, 10)
		settle(t, s)
		const codex = `SELECT group_concat(event_key||session_id||input_tokens||output_tokens||source_path||event_at,'|') FROM usage_events WHERE client='codex'`
		before := f.query(codex)
		if before == "" {
			t.Fatal("no Codex usage")
		}
		f.setTokens(s.db, nativeID, 20)
		settle(t, s)
		f.exec(s.db, "DELETE FROM session_v2")
		settle(t, s)
		if got := f.query(codex); got != before || f.query("SELECT sum(input_tokens) FROM usage_events WHERE client='opencode'") != "20" {
			t.Fatalf("codex %s, was %s", got, before)
		}
		var got string
		if err := s.sessions.DB.QueryRow(`SELECT (SELECT count(*) FROM session_logical_cursors)||'/'||(SELECT count(*) FROM session_sources)`).Scan(&got); err != nil || got != "0/1" {
			t.Fatalf("session index holds %s %v", got, err)
		}
	})
	t.Run("clock set back", func(t *testing.T) {
		s := scheduledFixture(t)
		f := s.fixture
		f.session(s.db, "s", 100)
		f.message(s.db, "s", "m", 1, 101, 10)
		settle(t, s)
		f.exec(s.db, `UPDATE session_message SET data=json_set(data,'$.tokens.input',9),time_updated=50`)
		f.exec(s.db, `UPDATE session_v2 SET time_updated=50`)
		settle(t, s)
		if s.input() != 10 {
			t.Fatal("older evidence replaced a counted value", s.input())
		}
		f.message(s.db, "s", "second", 2, 51, 5)
		settle(t, s)
		if s.input() != 15 {
			t.Fatal(s.input())
		}
	})
	t.Run("moved to another session", func(t *testing.T) {
		s := scheduledFixture(t)
		f := s.fixture
		f.session(s.db, "s", 1)
		f.message(s.db, "s", "m", 1, 2, 10)
		settle(t, s)
		f.session(s.db, "other", 200)
		f.exec(s.db, "UPDATE session_message SET session_id='other',time_updated=201")
		settle(t, s)
		if got := f.query("SELECT count(*)||'/'||sum(input_tokens)||'/'||max(session_id) FROM usage_events"); got != "1/10/other" {
			t.Fatal(got)
		}
	})
}

// A finished member grows while no worker runs. The reopened sweep has no
// sample from before, so it has to ask for a successor itself.
func TestOpenCodeScanGrowthBeforeRestart(t *testing.T) {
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
	if !r.databaseOutcome.More || s.input() != 1007 {
		t.Fatalf("first %+v input=%d", r.databaseOutcome, s.input())
	}
	old := s.adapter.sweep
	f.message(s.db, "a", "a2", 1, 3, 100)
	s.attach()
	r = s.execute()
	t.Logf("resumed the sweep: %t, outcome=%+v input=%d coverage=%s", s.adapter.sweep == old, r.databaseOutcome, s.input(), s.coverage(s.core))
	if s.adapter.sweep != old {
		t.Fatal("did not resume")
	}
	if !r.databaseOutcome.More {
		t.Fatalf("no successor for a change before the restart; input=%d coverage=%s", s.input(), s.coverage(s.core))
	}
	for range 4 {
		if r = s.execute(); !r.databaseOutcome.More {
			break
		}
	}
	if s.input() != 1108 {
		t.Fatal(s.input())
	}
}

func TestOpenCodeScanDamagedRegistrationIsNoFirstAdmission(t *testing.T) {
	for name, damage := range map[string]string{
		"registration": "DELETE FROM logical_container_registrations",
		"lineage":      "UPDATE logical_container_registrations SET lineage=''",
		"history":      "DELETE FROM logical_container_lineages",
	} {
		t.Run("damaged "+name, func(t *testing.T) {
			s := scheduledFixture(t)
			f := s.fixture
			f.session(s.db, "s", 1)
			f.message(s.db, "s", "m", 1, 2, 10)
			s.done()
			f.message(s.db, "s", "next", 2, 3, 5)
			f.exec(s.core.DB, damage)
			s.attach()
			reg, err := s.core.ReadContainerRegistration(t.Context(), s.adapter.source.container)
			if err != nil {
				t.Fatal(err)
			}
			checkRegistrationError := func() {
				t.Helper()
				s.adapter.bind(s.core, s.registry, nil, nil)
				defer s.adapter.bind(nil, nil, nil, nil)
				if err := s.adapter.List(t.Context()); !errors.Is(err, ingest.ErrOpenCodeRegistration) {
					t.Errorf("list registration error: %v", err)
				}
				snapshot, _, err := s.adapter.Capture(t.Context(), s.adapter.source.container, reg.CommittedRegistration)
				if snapshot != nil {
					snapshot.Close()
				}
				if !errors.Is(err, ingest.ErrOpenCodeRegistration) {
					t.Errorf("capture registration error: %v", err)
				}
			}
			checkRegistrationError()
			lineages := f.query("SELECT count(*) FROM logical_container_lineages")
			for range 3 {
				r := s.execute()
				if s.input() != 10 || f.query("SELECT count(*) FROM usage_events") != "1" || f.query("SELECT count(*) FROM logical_container_lineages") != lineages ||
					r.publication != nil && r.publication.Header.UsageCoverage.State == "complete" {
					t.Fatalf("input=%d lineages=%s coverage=%s", s.input(), f.query("SELECT count(*) FROM logical_container_lineages"), s.coverage(s.core))
				}
			}
		})
	}
}

func TestOpenCodeScanMissingRevision(t *testing.T) {
	s := scheduledFixture(t)
	f, db := s.fixture, s.db
	f.session(db, "s", 1)
	for i, id := range []string{"x", "healthy", "undated"} {
		f.message(db, "s", id, i, 5, 3)
	}
	f.exec(db, `UPDATE session_message SET time_updated=NULL WHERE id='x';
 UPDATE session_message SET time_updated=0,type='compaction',data=json_set(data,'$.status','completed') WHERE id='undated'`)
	step := func(id string, updated any, value, want int, partial bool) {
		t.Helper()
		f.exec(db, "UPDATE session_message SET time_updated=?,data=json_set(data,'$.tokens.input',?) WHERE id='x'", updated, value)
		round := s.execute()
		if err := round.snapshot().ErrorFor(ScopeBoth); err != nil || (s.coverage(s.core) == "partial") != partial {
			t.Fatalf("%s coverage=%s err=%v", id, s.coverage(s.core), err)
		}
		if f.query("SELECT count(*) FROM usage_events") != "2" || f.query("SELECT input_tokens FROM usage_events WHERE event_id='x'") != strconv.Itoa(want) ||
			f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='undated_history' AND revision_at IS NULL") != "1" {
			t.Fatalf("lost or misordered facts: %s", id)
		}
		if f.query("SELECT count(*) FROM usage_correction_evidence WHERE kind='pending' AND client='opencode'") != map[bool]string{true: "1", false: "0"}[partial] {
			t.Fatal("missing diagnosis", id)
		}
	}
	step("first", nil, 3, 3, false)
	step("unproven", 7, 9, 3, true)
	step("confirm", 8, 3, 3, false)
	step("zero", 0, 9, 3, true)
	step("older", 6, 9, 3, false)
	step("later", 9, 9, 9, false)
}

func TestOpenCodeScanSegmentedKinds(t *testing.T) {
	s := scheduledFixture(t)
	f, db := s.fixture, s.db
	s.done()
	if f.query("SELECT lineage FROM logical_container_registrations") != "" {
		t.Fatal("empty slot acquired lineage")
	}
	f.session(db, "s", 1)
	for i, id := range []string{"a", "b", "c", "d"} {
		f.message(db, "s", id, i, 5, 9)
	}
	f.exec(db, `UPDATE session_message SET type='compaction',data=json_set(data,'$.status','completed') WHERE id='a';
 UPDATE session_message SET type='user' WHERE id='b';
 UPDATE session_message SET data=json_remove(data,'$.tokens.output') WHERE id='c';
 UPDATE session_message SET data=json_set(data,'$.tokens.cache.read',NULL) WHERE id='d'`)
	if err := s.execute().snapshot().ErrorFor(ScopeBoth); err != nil {
		t.Fatal(err)
	}
	if f.query("SELECT count(*) FROM usage_events") != "0" || f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='undated_history'") != "1" ||
		f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='current'") != "4" ||
		f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='current' AND tokens_output IS NULL AND tokens_input=9") != "1" ||
		f.query("SELECT count(*) FROM opencode_record_state WHERE record_kind='current' AND tokens_cache_read IS NULL AND tokens_input=9") != "1" {
		t.Fatal("undated, absent or null was conflated with zero")
	}
}

func TestOpenCodeScanAdmitsUnfinishedFirstSession(t *testing.T) {
	s := scheduledFixture(t)
	f := s.fixture
	s.done()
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
	if f.query("SELECT lineage FROM logical_container_registrations") != "" ||
		f.query("SELECT count(*) FROM logical_container_lineages") != "0" {
		t.Fatal("reopened empty observation admitted a lineage")
	}
	f.session(s.db, "s", 1)
	f.message(s.db, "s", "m", 1, 2, 10)
	f.exec(s.db, "UPDATE session_message SET data=json_remove(data,'$.time.completed')")
	s.done()
	if s.input() != 0 || f.query("SELECT count(*) FROM logical_container_lineages") != "1" {
		t.Fatal("the unfinished member counted or failed to admit its slot")
	}
	lineage := f.query("SELECT lineage FROM logical_container_registrations")
	s.attach()
	f.exec(s.db, "UPDATE session_message SET data=json_set(data,'$.time.completed',3),time_updated=3")
	s.done()
	s.done()
	if s.input() != 10 || f.query("SELECT lineage FROM logical_container_registrations") != lineage ||
		f.query("SELECT count(*) FROM usage_events") != "1" || s.rows("page")+s.rows("view") != 0 {
		t.Fatal("completion after reopening did not count once on the admitted lineage")
	}
}

func (s *scheduledOpenCode) checkSourceChange(facts, tokens int, absent string) {
	s.t.Helper()
	settled := false
	for range 8 {
		r := s.execute()
		if settled = !r.databaseOutcome.More && s.coverage(s.core) == "complete"; settled {
			break
		}
	}
	f := s.fixture
	got := f.query(`SELECT count(*)||'/'||coalesce(sum(input_tokens),0) FROM usage_events WHERE client='opencode'`)
	gone := f.query(`SELECT coalesce(group_concat(session_id),'') FROM (SELECT f.session_id FROM opencode_session_state s JOIN usage_source_files f ON f.path=s.source_key WHERE s.current_status='absent' ORDER BY 1)`)
	if want := fmt.Sprintf("%d/%d", facts, tokens); !settled || got != want || gone != absent || f.query("SELECT count(*) FROM logical_container_lineages") != "1" {
		s.t.Fatalf("settled=%t ledger=%s want %s, absent=%q want %q, lineages=%s", settled, got, want, gone, absent, f.query("SELECT count(*) FROM logical_container_lineages"))
	}
}

func (s *scheduledOpenCode) checkSourceSettled(facts, tokens int, absent string) {
	s.t.Helper()
	s.attach()
	s.checkSourceChange(facts, tokens, absent)
	s.adapter.replayFromStart("source-change-replay", false)
	s.checkSourceChange(facts, tokens, absent)
}

func TestOpenCodeScanSourceChanges(t *testing.T) {
	const childHome = "AGENTDECK_TEST_OC_SOURCE_CHANGE_HOME"
	if home := os.Getenv(childHome); home != "" {
		t.Setenv("HOME", home)
		rounds := openBatchRounds(t, home)
		f := &openCodeScanFixture{t: t, home: home, root: rounds.root, core: rounds.core, clock: 10000}
		s := &scheduledOpenCode{batchRounds: rounds, fixture: f, db: f.connect(false)}
		s.attach()
		f.session(s.db, "b", 21)
		f.message(s.db, "b", "next", 5, 22, 300)
		s.checkSourceChange(2, 310, "a")
		f.message(s.db, "b", "last", 6, 23, 7)
		s.checkSourceChange(3, 317, "a")
		return
	}

	for _, test := range []struct {
		name, absent string
		change       func(s *scheduledOpenCode, f *openCodeScanFixture, a *sql.DB) (*sql.DB, string)
	}{
		{"emptied between scans", "a", func(s *scheduledOpenCode, f *openCodeScanFixture, a *sql.DB) (*sql.DB, string) {
			f.exec(a, "DELETE FROM session_v2")
			f.session(a, "b", 21)
			return a, "b"
		}},
		{"migrated in place", "", func(s *scheduledOpenCode, f *openCodeScanFixture, a *sql.DB) (*sql.DB, string) {
			f.exec(a, "ALTER TABLE session_message ADD COLUMN cost REAL; CREATE TABLE event (id TEXT PRIMARY KEY); VACUUM")
			return a, "a"
		}},
		{"new empty", "a", func(s *scheduledOpenCode, f *openCodeScanFixture, a *sql.DB) (*sql.DB, string) {
			f.setAside(a, "a.db")
			b := f.create(true)
			s.checkSourceChange(1, 10, "a")
			if f.query("SELECT count(*) FROM opencode_session_state WHERE current_status='finalized'") != "0" ||
				f.query("SELECT coalesce(sum(tokens_input),0) FROM opencode_record_state WHERE record_kind='retained' AND generation=0") != "10" {
				t.Fatal("empty replacement did not confirm current empty and retain history")
			}
			s.attach()
			f.session(b, "b", 21)
			return b, "b"
		}},
		{"new with only a project", "a", func(s *scheduledOpenCode, f *openCodeScanFixture, a *sql.DB) (*sql.DB, string) {
			f.setAside(a, "a.db")
			b := f.create(false)
			f.exec(b, "INSERT INTO project VALUES ('p','Project','/private/source')")
			s.checkSourceChange(1, 10, "a")
			if f.query("SELECT count(*) FROM opencode_session_state WHERE current_status='finalized'") != "0" {
				t.Fatal("project-only database did not confirm current empty")
			}
			f.session(b, "b", 21)
			return b, "b"
		}},
		{"new and used before the first scan", "a", func(s *scheduledOpenCode, f *openCodeScanFixture, a *sql.DB) (*sql.DB, string) {
			f.setAside(a, "a.db")
			b := f.create(false)
			f.session(b, "b", 21)
			return b, "b"
		}},
		{"complete copy", "", func(s *scheduledOpenCode, f *openCodeScanFixture, a *sql.DB) (*sql.DB, string) {
			f.copyFile(f.setAside(a, "a.db"))
			s.checkSourceChange(1, 10, "")
			return f.connect(false), "a"
		}},
		{"copy used before the first scan", "", func(s *scheduledOpenCode, f *openCodeScanFixture, a *sql.DB) (*sql.DB, string) {
			f.copyFile(f.setAside(a, "a.db"))
			return f.connect(false), "a"
		}},
		{"copy written into the same file", "", func(s *scheduledOpenCode, f *openCodeScanFixture, a *sql.DB) (*sql.DB, string) {
			if err := a.Close(); err != nil {
				s.t.Fatal(err)
			}
			f.writeDatabase(f.copyDatabase())
			return f.connect(false), "a"
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := scheduledFixture(t)
			f, a := s.fixture, s.db
			f.session(a, "a", 1)
			f.message(a, "a", "m", 1, 2, 10)
			s.checkSourceChange(1, 10, "")
			db, session := test.change(s, f, a)
			f.message(db, session, "next", 5, 22, 300)
			s.checkSourceChange(2, 310, test.absent)
			f.message(db, session, "last", 6, 23, 7)
			s.checkSourceChange(3, 317, test.absent)
			s.checkSourceSettled(3, 317, test.absent)
		})
	}

	t.Run("new empty, used in another process", func(t *testing.T) {
		s := scheduledFixture(t)
		f, a := s.fixture, s.db
		f.session(a, "a", 1)
		f.message(a, "a", "m", 1, 2, 10)
		s.checkSourceChange(1, 10, "")
		f.setAside(a, "a.db")
		b := f.create(false)
		s.checkSourceChange(1, 10, "a")
		if err := b.Close(); err != nil {
			t.Fatal(err)
		}
		if err := s.core.Close(); err != nil {
			t.Fatal(err)
		}
		if err := s.sessions.Close(); err != nil {
			t.Fatal(err)
		}
		process := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestOpenCodeScanSourceChanges$")
		process.Env = append(os.Environ(), childHome+"="+s.home)
		if output, err := process.CombinedOutput(); err != nil {
			t.Fatalf("child process: %v\n%s", err, output)
		}
		core, sessions := changeStores(t, s.root)
		s.core, f.core, s.sessions = core, core, sessions
		s.checkSourceSettled(3, 317, "a")
	})

	t.Run("back and forth", func(t *testing.T) {
		s := scheduledFixture(t)
		f, a := s.fixture, s.db
		f.session(a, "a", 1)
		f.message(a, "a", "m", 1, 2, 10)
		s.checkSourceChange(1, 10, "")
		savedA := f.setAside(a, "a.db")
		b := f.create(false)
		f.session(b, "b", 21)
		f.message(b, "b", "next", 1, 22, 300)
		f.message(b, "b", "last", 2, 23, 7)
		s.checkSourceChange(3, 317, "a")
		if f.query("SELECT coalesce(sum(tokens_input),0) FROM opencode_record_state WHERE record_kind='retained' AND generation=0") != "10" {
			t.Fatal("absent A was not retained at generation 0")
		}
		savedB := f.setAside(b, "b.db")
		s.attach()
		f.move(savedA, f.path())
		s.checkSourceChange(3, 317, "b")
		if f.query("SELECT count(*) FROM opencode_session_state s JOIN usage_source_files f ON f.path=s.source_key WHERE f.session_id='a' AND s.current_status='finalized'") != "1" ||
			f.query("SELECT coalesce(sum(tokens_input),0) FROM opencode_record_state WHERE record_kind='retained' AND generation=0") != "307" {
			t.Fatal("restoring A did not restore its visibility and retain B")
		}
		facts, tokens := 3, 317
		for i := range 2 {
			for _, side := range []struct{ here, there, session, other string }{{savedA, savedB, "a", "b"}, {savedB, savedA, "b", "a"}} {
				db := f.connect(false)
				f.message(db, side.session, fmt.Sprintf("%s-%d", side.session, i), 10+i, 100+i, 5)
				facts, tokens = facts+1, tokens+5
				s.checkSourceChange(facts, tokens, side.other)
				f.setAside(db, filepath.Base(side.here))
				f.move(side.there, f.path())
				s.checkSourceChange(facts, tokens, side.session)
			}
		}
		s.checkSourceSettled(facts, tokens, "b")
	})

	for _, newerFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("same IDs with other content, newerFirst=%v", newerFirst), func(t *testing.T) {
			s := scheduledFixture(t)
			f := s.fixture
			for i, created := range map[bool][]int{false: {2, 22}, true: {22, 2}}[newerFirst] {
				db := s.db
				if i == 1 {
					db = f.create(false)
				}
				f.session(db, "same", created)
				f.message(db, "same", "same-message", 1, created, created*10)
				s.checkSourceChange(1, []int{created * 10, 220}[i], "")
				if i == 0 {
					f.setAside(db, "first.db")
				}
			}
			s.checkSourceSettled(1, 220, "")
		})
	}
}

func TestOpenCodeScanNewerRecordWins(t *testing.T) {
	t.Run("watermark and project replacement", func(t *testing.T) {
		s := scheduledFixture(t)
		f := s.fixture
		f.session(s.db, "s", 100)
		f.assign(s.db, "s", "P", 100)
		f.message(s.db, "s", "m", 1, 101, 10)
		s.done()
		f.assign(s.db, "s", "P", 300)
		f.exec(s.db, "UPDATE session_message SET time_updated=300")
		s.done()
		watermark := f.query("SELECT json_extract(facts_json,'$.opencode.revision_at') FROM usage_request_facts")
		if !strings.HasPrefix(watermark, "1970-01-01T00:00:00.300") {
			t.Fatalf("equal-value observation did not advance the watermark: %s", watermark)
		}
		f.assign(s.db, "s", "Q", 250)
		f.exec(s.db, "UPDATE session_message SET time_updated=250,data=json_set(data,'$.tokens.input',9)")
		s.done()
		if s.input() != 10 || f.query("SELECT history_project_id||'/'||current_project_id FROM opencode_session_state") != "P/Q" {
			t.Fatal("an intermediate source snapshot changed the historical fact or project")
		}
		f.assign(s.db, "s", "Q", 400)
		f.exec(s.db, "UPDATE session_message SET time_updated=400,data=json_set(data,'$.tokens.input',12,'$.model.id','new-model','$.time.completed',150)")
		s.done()
		if s.input() != 12 || f.query("SELECT count(*) FROM usage_events") != "1" ||
			f.query("SELECT model FROM usage_events") != "new-model" ||
			f.query("SELECT history_project_id||'/'||current_project_id FROM opencode_session_state") != "Q/Q" {
			t.Fatal("newer evidence did not replace the fact and project in place")
		}
	})

	t.Run("first counted after a move", func(t *testing.T) {
		s := scheduledFixture(t)
		f := s.fixture
		f.session(s.db, "s", 100)
		f.assign(s.db, "s", "P", 100)
		f.message(s.db, "s", "m", 1, 101, 10)
		if err := s.db.Close(); err != nil {
			t.Fatal(err)
		}
		backup := f.copyDatabase()
		s.db = f.connect(true)
		f.assign(s.db, "s", "Q", 200)
		f.message(s.db, "s", "second", 2, 201, 5)
		s.checkSourceChange(2, 15, "")
		if got := f.query("SELECT history_project_id||'/'||current_project_id FROM opencode_session_state"); got != "Q/Q" {
			t.Fatal(got)
		}
		latest := f.setAside(s.db, "latest.db")
		f.writeDatabase(backup)
		s.checkSourceChange(2, 15, "")
		if got := f.query("SELECT history_project_id||'/'||current_project_id FROM opencode_session_state"); got != "Q/P" {
			t.Fatal(got)
		}
		s.checkSourceSettled(2, 15, "")
		f.move(latest, f.path())
		s.checkSourceChange(2, 15, "")
		db := f.connect(false)
		f.assign(db, "s", "P", 300)
		s.checkSourceChange(2, 15, "")
		if got := f.query("SELECT history_project_id||'/'||current_project_id||'/'||history_project_updated_at FROM opencode_session_state"); got != "P/P/1970-01-01T00:00:00.300000000Z" {
			t.Fatal(got)
		}
	})

	t.Run("moved away and back unseen", func(t *testing.T) {
		s := scheduledFixture(t)
		f := s.fixture
		f.session(s.db, "s", 100)
		f.assign(s.db, "s", "P", 100)
		f.message(s.db, "s", "m", 1, 101, 10)
		s.checkSourceChange(1, 10, "")
		f.assign(s.db, "s", "Q", 200)
		if err := s.db.Close(); err != nil {
			t.Fatal(err)
		}
		between := f.copyDatabase()
		s.db = f.connect(true)
		f.assign(s.db, "s", "P", 300)
		s.checkSourceChange(1, 10, "")
		if got := f.query("SELECT history_project_id||'/'||current_project_id FROM opencode_session_state"); got != "P/P" {
			t.Fatal(got)
		}
		f.setAside(s.db, "latest.db")
		f.writeDatabase(between)
		s.checkSourceChange(1, 10, "")
		if got := f.query("SELECT history_project_id||'/'||current_project_id FROM opencode_session_state"); got != "P/Q" {
			t.Fatal(got)
		}
	})

	const version = `SELECT concat_ws('/',f.facts_json->>'$.opencode.provider_id',e.model,e.event_at,f.facts_json->>'$.opencode.input',f.facts_json->>'$.opencode.output',
 f.facts_json->>'$.opencode.reasoning',f.facts_json->>'$.opencode.cache_read',f.facts_json->>'$.opencode.cache_write',
 e.input_tokens,e.output_tokens,e.cache_read_tokens,e.cache_write_tokens,s.replaced)
 FROM usage_events e JOIN usage_request_facts f USING(event_key) JOIN usage_source_files s ON s.path=e.source_path`
	for _, test := range []struct {
		field string
		value any
		at    any
		want  string
	}{
		{"tokens.output", 7, 200, "provider/model/1970-01-01T00:00:00.102Z/10/7/0/0/0/10/7/0/0/1"},
		{"tokens.reasoning", 7, 200, "provider/model/1970-01-01T00:00:00.102Z/10/2/7/0/0/10/9/0/0/1"},
		{"tokens.cache.read", 7, 200, "provider/model/1970-01-01T00:00:00.102Z/10/2/0/7/0/10/2/7/0/1"},
		{"tokens.cache.write", 7, 200, "provider/model/1970-01-01T00:00:00.102Z/10/2/0/0/7/10/2/0/7/1"},
		{"time.completed", 150, 200, "provider/model/1970-01-01T00:00:00.15Z/10/2/0/0/0/10/2/0/0/1"},
		{"model.id", "other", 200, "provider/other/1970-01-01T00:00:00.102Z/10/2/0/0/0/10/2/0/0/1"},
		{"model.providerID", "other", 200, "other/model/1970-01-01T00:00:00.102Z/10/2/0/0/0/10/2/0/0/1"},
		{"tokens.input", 9, 100, "provider/model/1970-01-01T00:00:00.102Z/10/2/0/0/0/10/2/0/0/0"},
	} {
		t.Run(fmt.Sprintf("%s at %v", test.field, test.at), func(t *testing.T) {
			s := scheduledFixture(t)
			f := s.fixture
			f.session(s.db, "s", 100)
			f.message(s.db, "s", "m", 1, 101, 10)
			s.checkSourceChange(1, 10, "")
			f.exec(s.db, `UPDATE session_message SET data=json_set(data,?,?),time_updated=?`, "$."+test.field, test.value, test.at)
			s.attach()
			s.checkSourceChange(1, 10, "")
			if got := f.query(version); got != test.want {
				t.Fatalf("counts %s, want %s", got, test.want)
			}
		})
	}

	t.Run("other value at the same time", func(t *testing.T) {
		s := scheduledFixture(t)
		f := s.fixture
		f.session(s.db, "s", 100)
		f.message(s.db, "s", "m", 1, 101, 10)
		s.checkSourceChange(1, 10, "")
		f.exec(s.db, `UPDATE session_message SET data=json_set(data,'$.tokens.input',9)`)
		s.execute()
		if s.input() != 10 || s.coverage(s.core) != "partial" || f.query("SELECT count(*) FROM usage_correction_evidence WHERE kind='pending' AND client='opencode'") != "1" {
			t.Fatalf("undecided value: input=%d coverage=%s", s.input(), s.coverage(s.core))
		}
	})

	t.Run("project renamed and removed", func(t *testing.T) {
		s := scheduledFixture(t)
		f := s.fixture
		f.session(s.db, "s", 100)
		f.assign(s.db, "s", "P", 100)
		f.message(s.db, "s", "m", 1, 101, 10)
		s.checkSourceChange(1, 10, "")
		f.exec(s.db, "UPDATE project SET name='Renamed' WHERE id='P'")
		s.checkSourceChange(1, 10, "")
		if got := f.query("SELECT current_project_label FROM opencode_session_state"); got != "Renamed" {
			t.Fatalf("renamed current label: %q", got)
		}
		f.exec(s.db, "UPDATE session_v2 SET project_id=NULL,time_updated=200")
		s.checkSourceChange(1, 10, "")
		if got := f.query("SELECT json_array(history_project_id,current_project_id) FROM opencode_session_state"); got != `["P",null]` {
			t.Fatal(got)
		}
	})

	t.Run("correction outlives its session", func(t *testing.T) {
		s := scheduledFixture(t)
		f := s.fixture
		f.session(s.db, "first", 1)
		f.session(s.db, "last", 2)
		f.message(s.db, "first", "m", 1, 100, 100)
		s.checkSourceChange(1, 100, "")
		if err := s.db.Close(); err != nil {
			t.Fatal(err)
		}
		old := f.copyDatabase()
		s.db = f.connect(true)
		f.exec(s.db, "UPDATE session_message SET session_id='last' WHERE id='m'")
		f.setTokens(s.db, "m", 90)
		s.checkSourceChange(1, 90, "")
		f.exec(s.db, "DELETE FROM session_v2 WHERE id='first'")
		s.checkSourceChange(1, 90, "first")
		s.adapter.replayFromStart("outlives-replay", false)
		s.checkSourceChange(1, 90, "first")
		if err := s.db.Close(); err != nil {
			t.Fatal(err)
		}
		f.writeDatabase(old)
		s.db = f.connect(true)
		f.message(s.db, "first", "later", 2, 200, 5)
		s.checkSourceChange(2, 95, "")
		if got := f.query("SELECT session_id||'/'||input_tokens FROM usage_events WHERE event_id='m'"); got != "last/90" {
			t.Fatalf("old backup reverted moved correction: %s", got)
		}
		f.setTokens(s.db, "m", 80)
		s.checkSourceChange(2, 85, "")
		if got := f.query("SELECT session_id||'/'||input_tokens FROM usage_events WHERE event_id='m'"); got != "first/80" {
			t.Fatalf("newer correction did not move and replace: %s", got)
		}
	})
}

func TestOpenCodeScanFailureRecordedOnce(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(2, 1)
	f := s.fixture
	f.exec(s.core.DB, `CREATE TRIGGER lose_stage AFTER UPDATE OF head_evidence ON opencode_session_state
 WHEN json_extract(NEW.head_evidence,'$.stage') IS NOT NULL AND NEW.source_key=(SELECT path FROM usage_source_files WHERE session_id='s000001')
 BEGIN UPDATE opencode_session_state SET head_evidence=json_remove(head_evidence,'$.stage') WHERE source_key=NEW.source_key; END;
 CREATE TRIGGER fail_deferred BEFORE UPDATE OF current_reason ON opencode_session_state
 WHEN NEW.current_reason='deferred' BEGIN SELECT RAISE(ABORT,'deferred write failed'); END`)
	r := s.execute()
	key := f.query("SELECT path FROM usage_source_files WHERE session_id='s000001'")
	cause := s.databases[0].schedule.retries[currentUnit+key].err
	if !errors.Is(cause, errOpenCodeDeferred) || !strings.Contains(cause.Error(), "deferred write failed") {
		t.Fatalf("lost the failed deferred attempt: %v", cause)
	}
	if s.input() != 2 || s.coverage(s.core) != "complete" || !r.databaseOutcome.More ||
		f.query("SELECT current_reason FROM opencode_session_state WHERE source_key=?", key) == "current_read_failed" ||
		f.query("SELECT count(*) FROM opencode_session_state WHERE current_status='finalized'") != "1" {
		t.Fatal("a failed current member affected history, the healthy member, or its own diagnosis")
	}
}

func TestOpenCodeScanLostRoundDuringFinalize(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(1, 1)
	s.done()
	f := s.fixture
	before := f.query("SELECT current_generation FROM opencode_session_state")
	s.appendRow(2)
	superseded := false
	s.adapter.observe = func(u openCodeUnit) {
		if u.Kind == "view" && !superseded {
			epoch, err := s.core.DerivedSnapshotGeneration(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if err := s.core.AcceptInventory(t.Context(), "successor", epoch.Epoch, nil, time.Now()); err != nil {
				t.Fatal(err)
			}
			superseded = true
		}
	}
	s.execute()
	if !superseded || f.query("SELECT current_generation FROM opencode_session_state") != before {
		t.Fatal("a projection replaced the pointer after its inventory lost ownership")
	}
	if f.query("SELECT count(*) FROM usage_events WHERE client='opencode' AND input_tokens=1") == "0" {
		t.Fatal("takeover lost an earlier committed fact")
	}
	s.attach()
	s.done()
	s.checkKeys(2)
}

func TestOpenCodeScanGoneBeforeHistory(t *testing.T) {
	s := scheduledFixture(t)
	f := s.fixture
	for _, id := range []string{"a", "b"} {
		f.session(s.db, id, 1)
		f.message(s.db, id, id, 1, 2, 3)
	}
	s.done()
	first := f.query("SELECT path FROM usage_source_files WHERE session_id='a'")
	missing := f.query("SELECT path FROM usage_source_files WHERE session_id='b'")
	before := f.query("SELECT current_generation FROM opencode_session_state WHERE source_key=?", missing)
	f.session(s.db, "c", 1)
	f.message(s.db, "c", "c", 1, 2, 7)
	f.message(s.db, "a", "a2", 2, 3, 5)

	deleted := false
	s.adapter.observe = func(unit openCodeUnit) {
		if !deleted && unit.Kind == "page" && unit.Key == first {
			f.exec(s.db, "DELETE FROM session_v2 WHERE id='b'")
			deleted = true
		}
	}
	s.execute()
	if !deleted || s.coverage(s.core) == "complete" ||
		f.query("SELECT current_generation FROM opencode_session_state WHERE source_key=?", missing) != before ||
		f.query("SELECT current_status FROM opencode_session_state WHERE source_key=?", missing) == "absent" {
		t.Fatal("the frozen roster published complete or inferred absence")
	}
	if got := f.query("SELECT group_concat(event_id,',' ORDER BY event_id) FROM usage_events WHERE client='opencode'"); got != "a,a2,b,c" {
		t.Fatalf("lost earlier or healthy facts: %s", got)
	}
	if got := f.query(`SELECT count(*) FROM opencode_session_state s JOIN usage_source_files f ON s.source_key=f.path
 WHERE f.session_id IN ('a','c') AND s.history_done=1 AND s.current_status='finalized'`); got != "2" {
		t.Fatalf("settled healthy members: %s", got)
	}
}
