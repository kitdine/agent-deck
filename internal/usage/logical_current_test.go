package usage

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/ingest/adaptertest"
	"github.com/kitdine/agent-deck/internal/store"
)

// currentView is one read view of a session, as an adapter would stage it.
type currentView struct {
	name    string
	total   int64
	records []LogicalCurrentRecord
	project *LogicalHistoryProject
	head    string
	at      time.Time
}

func (r pagesRound) current() LogicalCurrentRound {
	return LogicalCurrentRound{LogicalRound: r.LogicalRound, Object: r.Sweep.Object}
}

// currentRecords are a view's attributed records.
func currentRecords(records ...LogicalHistoryRecord) []LogicalCurrentRecord {
	current := []LogicalCurrentRecord{}
	for _, record := range records {
		current = append(current, LogicalCurrentRecord{Key: record.Key, Classification: LogicalCurrentAttributed, At: record.At, Source: record.Source,
			Provider: record.Provider, Model: record.Model, Native: record.Native})
	}
	return current
}

func unsettled(id string) LogicalCurrentRecord {
	return LogicalCurrentRecord{Key: "opencode:" + id, Classification: "pending_completion"}
}

func (f *pagesFixture) begin(r pagesRound, session string) string {
	f.t.Helper()
	stage, err := f.usage.BeginCurrentProjection(f.t.Context(), r.current(), LogicalCurrentMember{Mark: r.marks[session], FormatID: logicalFormat, FormatRevision: 1,
		Session: session, ResumeDigest: "resume-1"})
	if err != nil {
		f.t.Fatalf("begin %s: %v", session, err)
	}
	return stage
}

func (f *pagesFixture) stage(r pagesRound, session, stage, view string, records ...LogicalCurrentRecord) {
	f.t.Helper()
	if err := f.usage.StageCurrentRecords(f.t.Context(), r.current(), r.marks[session], stage, view, records); err != nil {
		f.t.Fatalf("stage %s: %v", session, err)
	}
}

func (v currentView) projection(r pagesRound, session, stage string) LogicalCurrentProjection {
	at := v.at
	if at.IsZero() {
		at = adaptertest.Clock()
	}
	return LogicalCurrentProjection{Mark: r.marks[session], Stage: stage, View: v.name, Records: len(v.records), Cumulative: NativeTokens{Input: &v.total, Reasoning: new(int64)},
		Project: v.project, ObservedAt: at, Head: v.head}
}

func (f *pagesFixture) publish(r pagesRound, session, stage string, view currentView) {
	f.t.Helper()
	if repeated, err := f.usage.PublishCurrentProjection(f.t.Context(), r.current(), view.projection(r, session, stage)); err != nil || repeated {
		f.t.Fatalf("publish %s: repeated %t, %v", session, repeated, err)
	}
}

// finalize runs every step of a session's finalization, one record a batch.
func (f *pagesFixture) finalize(r pagesRound, session string, view currentView) {
	f.t.Helper()
	stage := f.begin(r, session)
	for _, record := range view.records {
		f.stage(r, session, stage, view.name, record)
	}
	f.publish(r, session, stage, view)
}

func (f *pagesFixture) roster(r pagesRound, want int) {
	f.t.Helper()
	if absent, err := f.usage.ConfirmCurrentRoster(f.t.Context(), r.current()); err != nil || absent != want {
		f.t.Fatalf("roster: %d absent, %v; want %d", absent, err, want)
	}
}

func (f *pagesFixture) partial(r pagesRound) {
	f.t.Helper()
	if err := f.core.FinishInventory(f.t.Context(), r.InventoryID, "partial"); err != nil {
		f.t.Fatal(err)
	}
}

func (f *pagesFixture) currentAxis() LogicalCurrentView {
	f.t.Helper()
	tx, err := f.core.DB.BeginTx(f.t.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		f.t.Fatal(err)
	}
	defer tx.Rollback()
	view, err := ReadLogicalCurrent(f.t.Context(), tx, f.container)
	if err != nil {
		f.t.Fatal(err)
	}
	return view
}

func count(value *int64) string {
	if value == nil {
		return "?"
	}
	return fmt.Sprint(*value)
}

func input(tokens *NativeTokens) string {
	if tokens == nil {
		return "?"
	}
	return count(tokens.Input)
}

// shown formats each session as status[/reason] C A retained and, if it is not
// current, the last snapshot's. "?" is unknown.
func (f *pagesFixture) shown() []string {
	f.t.Helper()
	var out []string
	for _, s := range f.currentAxis().Sessions {
		line := s.Key[strings.LastIndex(s.Key, ":")+1:] + " " + string(s.Status)
		if s.Reason != "" {
			line += "/" + s.Reason
		}
		line += " " + input(s.Cumulative) + " " + input(s.Attributed) + " " + input(s.Retained)
		if s.Last != nil {
			line += " last " + count(s.Last.Cumulative.Input) + " " + count(s.Last.Attributed.Input) + " " + count(s.Last.Retained.Input)
		}
		out = append(out, line)
	}
	return out
}

func (f *pagesFixture) shows(want ...string) {
	f.t.Helper()
	if got := f.shown(); !slices.Equal(got, want) {
		f.t.Fatalf("current axis\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func (f *pagesFixture) revision() int { return f.count(`SELECT revision FROM serving_generation`) }

// history is every row that belongs to counted usage and its axis.
func (f *pagesFixture) history() string {
	f.t.Helper()
	var state []string
	for _, query := range []string{`SELECT * FROM usage_events ORDER BY event_key`, `SELECT * FROM usage_request_facts ORDER BY event_key`, `SELECT * FROM usage_sessions ORDER BY session_id`,
		`SELECT * FROM usage_correction_evidence ORDER BY evidence_key`, `SELECT * FROM opencode_record_state WHERE record_kind='undated_history' ORDER BY record_key`,
		`SELECT * FROM logical_container_registrations`, `SELECT * FROM logical_container_lineages`, `SELECT * FROM inventory_containers ORDER BY inventory_id`,
		`SELECT * FROM source_domain_checkpoints ORDER BY inventory_id,source_path`,
		`SELECT source_key,history_sweep_id,history_after,history_upper,history_done,history_resume_digest,history_project_id,json_extract(head_evidence,'$.history') FROM opencode_session_state WHERE history_sweep_id<>'' ORDER BY source_key`} {
		state = append(append(state, query), f.rows(query)...)
	}
	return strings.Join(state, "\n")
}

func TestLogicalCurrentProjection(t *testing.T) {
	// covered is a slot whose sessions' history one sweep has covered.
	covered := func(t *testing.T, sessions map[string][]LogicalHistoryRecord) *pagesFixture {
		f := newPagesFixture(t)
		f.sessions = sessions
		r := f.round("sweep-1", "")
		for session := range r.marks {
			f.sweepMember(r, session, 1000)
		}
		f.finish(r)
		return f
	}
	a1, a2, a3 := historyRecord("a1", 10, 1, "a1"), historyRecord("a2", 2, 1, "a2"), historyRecord("a3", 5, 1, "a3")
	b1 := historyRecord("b1", 7, 1, "b1")

	t.Run("KeepsCurrentAttached", func(t *testing.T) {
		f := covered(t, map[string][]LogicalHistoryRecord{"a": {a1, a2}})
		// An older backup: the session has 10 now, and 12 were counted.
		f.sessions["a"] = []LogicalHistoryRecord{a1}
		r := f.round("sweep-2", "sweep-1")
		f.roster(r, 0)
		f.finalize(r, "a", currentView{name: "v1", total: 10, records: currentRecords(a1), project: &LogicalHistoryProject{ID: "p", Label: "P"}})
		f.shows("a current 10 10 2")
		f.total(12)
		before := f.currentAxis()
		visible := f.rows(`SELECT path,changed_at FROM usage_source_files`)

		// History being counted, corrected or completed changes no part of it.
		edited := historyRecord("a1", 11, 9, "a1-edited")
		f.sessions["a"] = []LogicalHistoryRecord{edited, a3, undatedRecord("u1", 4, 1, "u1")}
		page := f.page(r, "a", 0, 1)
		page.Project = &LogicalHistoryProject{ID: "history", Label: "history", UpdatedAt: adaptertest.Clock()}
		page.Upper = "3"
		f.commit(r, page)
		f.commit(r, f.page(r, "a", 1, 2))
		f.commit(r, f.page(r, "a", 2, 3))
		f.finish(r)
		f.total(18)
		if after := f.currentAxis(); fmt.Sprintf("%+v", dereference(after)) != fmt.Sprintf("%+v", dereference(before)) {
			t.Fatalf("history changed the current axis:\n%+v\nwant\n%+v", dereference(after), dereference(before))
		}
		if got := f.rows(`SELECT path,changed_at FROM usage_source_files`); !slices.Equal(got, visible) {
			t.Fatalf("history changed what is visible: %v, want %v", got, visible)
		}
		// The next finalization takes a whole other vector at once.
		r = f.round("sweep-3", "sweep-2")
		f.finalize(r, "a", currentView{name: "v2", total: 20, records: currentRecords(edited), at: adaptertest.Clock().Add(time.Hour)})
		f.shows("a current 20 11 11")
		if s := f.currentAxis().Sessions[0]; s.ProjectID != "" || s.ObservedAt != historyTime(adaptertest.Clock().Add(time.Hour)) || s.RetainedAt != s.ObservedAt {
			t.Fatalf("finalized session %+v", s)
		}
		f.total(18)
	})

	t.Run("PublishesCurrentOnly", func(t *testing.T) {
		f := covered(t, map[string][]LogicalHistoryRecord{"a": {a1, a2}})
		f.sessions["n"] = []LogicalHistoryRecord{b1}
		r := f.round("sweep-2", "sweep-1")
		if got := f.count(`SELECT count(*) FROM usage_source_files WHERE changed_at>=0`); got != 0 {
			t.Fatalf("history made %d sources visible", got)
		}
		before, revision := f.history(), f.revision()
		stage := f.begin(r, "a")
		f.stage(r, "a", stage, "v1", currentRecords(a1)...)
		f.shows("a pending/not_finalized ? ? ?", "n pending/not_finalized ? ? ?")
		if f.revision() != revision {
			t.Fatal("staging advanced the serving revision")
		}
		f.publish(r, "a", stage, currentView{name: "v1", total: 12, records: currentRecords(a1)})
		if f.revision() == revision {
			t.Fatal("a finalization did not advance the serving revision")
		}
		// A session no history page has seen becomes current on its own.
		f.finalize(r, "n", currentView{name: "v1", total: 7, records: currentRecords(b1)})
		f.shows("a current 12 10 2", "n current 7 7 0")
		if after := f.history(); after != before {
			t.Fatalf("a finalization changed history:\n%s\nwant\n%s", after, before)
		}
		if got := f.count(`SELECT count(*) FROM usage_source_files WHERE changed_at=0`); got != 2 {
			t.Fatalf("%d visible sources, want 2", got)
		}
		// Its history then counts once and leaves the finalization alone.
		f.sweepMember(r, "n", 1)
		f.sweepMember(r, "a", 1)
		f.finish(r)
		f.total(19)
		f.shows("a current 12 10 2", "n current 7 7 0")

		// A project proven later in the same view also books the history there;
		// one at the same time only shows as current.
		project := func(id string, updated int) *LogicalHistoryProject {
			return &LogicalHistoryProject{ID: id, Label: id, UpdatedAt: adaptertest.Clock().Add(time.Duration(updated) * time.Second)}
		}
		for _, step := range []struct {
			project *LogicalHistoryProject
			want    string
		}{{project("p1", 1), "p1|p1"}, {project("p2", 1), "p2|p1"}, {project("p3", 2), "p3|p3"}, {project("p1", 1), "p1|p3"}} {
			r = f.round("sweep-3", "sweep-2")
			f.finalize(r, "a", currentView{name: "v", total: 12, records: currentRecords(a1), project: step.project})
			if got := f.text(`SELECT current_project_id||'|'||history_project_id FROM opencode_session_state WHERE source_key=?`, r.marks["a"].Key.Stored); got != step.want {
				t.Fatalf("projects %s, want %s", got, step.want)
			}
		}
		// Only one generation is kept.
		if got := f.count(`SELECT count(DISTINCT generation) FROM opencode_record_state WHERE source_key=?`, r.marks["a"].Key.Stored); got != 1 {
			t.Fatalf("%d generations kept", got)
		}
	})

	t.Run("DiscardCurrentStaging", func(t *testing.T) {
		f := covered(t, map[string][]LogicalHistoryRecord{"a": {a1, a2}})
		r := f.round("sweep-2", "sweep-1")
		f.finalize(r, "a", currentView{name: "v1", total: 12, records: currentRecords(a1, a2), head: "h1"})
		published, state := f.shown(), f.rows(`SELECT * FROM opencode_record_state ORDER BY record_key`)
		staging := func() string {
			t.Helper()
			stage := f.begin(r, "a")
			f.stage(r, "a", stage, "v2", currentRecords(a1)...)
			f.shows(published...)
			return stage
		}
		kept := func() {
			t.Helper()
			f.shows(published...)
			if got := f.rows(`SELECT * FROM opencode_record_state ORDER BY record_key`); !slices.Equal(got, state) {
				t.Fatalf("records %v, want %v", got, state)
			}
			if got := f.count(`SELECT count(*) FROM opencode_session_state WHERE json_type(head_evidence,'$.stage') IS NOT NULL`); got != 0 {
				t.Fatal("a stage is left")
			}
		}
		revision := f.revision()
		stage := staging()
		if err := f.usage.DiscardCurrentStaging(t.Context(), r.marks["a"], "another"); err != nil || f.count(`SELECT count(*) FROM opencode_record_state WHERE generation=2`) == 0 {
			t.Fatalf("discarded another stage: %v", err)
		}
		if err := f.usage.DiscardCurrentStaging(t.Context(), r.marks["a"], stage); err != nil {
			t.Fatal(err)
		}
		kept()
		view := currentView{name: "v2", total: 12, records: currentRecords(a1)}
		f.refused(store.ErrCurrentConflict, func() error {
			_, err := f.usage.PublishCurrentProjection(t.Context(), r.current(), view.projection(r, "a", stage))
			return err
		})
		// A new stage replaces one a stopped process left, whose ID is dead.
		old := staging()
		f.open()
		f.shows(published...)
		stage = f.begin(r, "a")
		f.refused(store.ErrCurrentConflict, func() error {
			return f.usage.StageCurrentRecords(t.Context(), r.current(), r.marks["a"], old, "v2", currentRecords(a2))
		})
		f.stage(r, "a", stage, "v2", currentRecords(a1)...)
		// The next round's list drops what the earlier round staged, and a
		// stage never crosses rounds.
		if f.revision() != revision {
			t.Fatal("staging and discarding advanced the serving revision")
		}
		next := f.round("sweep-2", "sweep-1")
		revision = f.revision()
		for _, round := range []pagesRound{r, next} {
			f.refused(store.ErrCurrentConflict, func() error {
				_, err := f.usage.PublishCurrentProjection(t.Context(), round.current(), view.projection(round, "a", stage))
				return err
			})
		}
		f.roster(next, 0)
		kept()
		if f.revision() != revision {
			t.Fatal("dropping an abandoned stage advanced the serving revision")
		}
	})

	t.Run("CurrentRollback", func(t *testing.T) {
		f := covered(t, map[string][]LogicalHistoryRecord{"a": {a1, a2}})
		r := f.round("sweep-2", "sweep-1")
		f.finalize(r, "a", currentView{name: "v1", total: 12, records: currentRecords(a1, a2)})
		view := currentView{name: "v2", total: 10, records: currentRecords(a1), project: &LogicalHistoryProject{ID: "p", UpdatedAt: adaptertest.Clock()}}
		stage := f.begin(r, "a")
		// A crash leaves a batch out completely.
		for _, event := range []string{"INSERT ON opencode_record_state", "DELETE ON opencode_record_state"} {
			restore := f.failing(event)
			before := f.ledger()
			if err := f.usage.StageCurrentRecords(t.Context(), r.current(), r.marks["a"], stage, "v2", view.records); err == nil || f.ledger() != before {
				t.Fatalf("%s: a batch failed with %v and left state", event, err)
			}
			restore()
		}
		f.stage(r, "a", stage, "v2", view.records...)
		f.exec(`UPDATE usage_source_files SET changed_at=-2`)
		publish := func() (bool, error) {
			return f.usage.PublishCurrentProjection(t.Context(), r.current(), view.projection(r, "a", stage))
		}
		for _, event := range []string{"UPDATE ON opencode_session_state", "DELETE ON opencode_record_state", "UPDATE ON usage_source_files", "UPDATE OF history_project_id ON opencode_session_state",
			"UPDATE OF current_generation ON opencode_session_state", "UPDATE ON serving_generation"} {
			restore := f.failing(event)
			before := f.ledger()
			if _, err := publish(); err == nil || f.ledger() != before {
				t.Fatalf("%s: a finalization failed with %v and left state", event, err)
			}
			restore()
			f.shows("a current 12 12 0")
		}
		// So does a database that is no longer the captured one.
		r.snapshot.err = errors.New("object changed")
		f.refused(r.snapshot.err, func() error { _, err := publish(); return err })
		r.snapshot.err = nil
		f.open()
		if repeated, err := publish(); err != nil || repeated {
			t.Fatalf("publish after a restart: %t, %v", repeated, err)
		}
		f.shows("a current 10 10 2")
		// Publishing it again changes nothing and counts nothing.
		before := f.ledger()
		if repeated, err := publish(); err != nil || !repeated || f.ledger() != before {
			t.Fatalf("published again: %t, %v", repeated, err)
		}
		// It is only repeated while it is what is current, from this database.
		other := r.current()
		other.Object = []byte("object-2")
		f.refused(store.ErrCurrentConflict, func() error {
			_, err := f.usage.PublishCurrentProjection(t.Context(), other, view.projection(r, "a", stage))
			return err
		})
		if _, err := f.usage.RecordCurrentUnavailable(t.Context(), r.current(), LogicalCurrentFailure{Mark: r.marks["a"], Reason: CurrentDeferred, At: adaptertest.Clock()}); err != nil {
			t.Fatal(err)
		}
		f.refused(store.ErrCurrentConflict, func() error { _, err := publish(); return err })
		f.total(12)
	})

	t.Run("RetainedAtSnapshot", func(t *testing.T) {
		f := covered(t, map[string][]LogicalHistoryRecord{"a": {a1, a2}})
		r := f.round("sweep-2", "sweep-1")
		stage := f.begin(r, "a")
		// a3 exists and is counted while the session is being read. The view,
		// read before it, does not have it: it is not deleted usage. Neither is
		// a correction after Begin.
		f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a2", 3, 9, "a2-edited"), a3}
		page := f.page(r, "a", 0, 1)
		page.Upper = "2"
		f.commit(r, page)
		f.commit(r, f.page(r, "a", 1, 2))
		f.stage(r, "a", stage, "v1", currentRecords(a1)...)
		f.publish(r, "a", stage, currentView{name: "v1", total: 10, records: currentRecords(a1)})
		f.shows("a current 10 10 2")
		f.total(18)
		f.finish(r)

		// Whatever the view still has is not retained, whether it is settled,
		// dated or metered.
		f.sessions["a"] = []LogicalHistoryRecord{undatedRecord("u1", 40, 1, "u1"), undatedRecord("u2", 80, 1, "u2")}
		r = f.round("sweep-3", "sweep-2")
		f.sweepMember(r, "a", 2)
		f.finish(r)
		r = f.round("sweep-4", "sweep-3")
		view := currentView{name: "v2", total: 30, records: append(currentRecords(undatedRecord("u1", 40, 1, "u1")), unsettled("a1"), unsettled("a3"))}
		f.finalize(r, "a", view)
		f.shows("a current 30 40 83") // a2 as corrected, and u2
		if got := f.rows(`SELECT record_key,classification,tokens_input,event_at IS NULL,provider_id,model_id FROM opencode_record_state WHERE record_kind='retained' ORDER BY record_key`); !slices.Equal(got, []string{
			"opencode:a2|dated|3|0|fixture-provider|fixture-model", "opencode:u2|undated|80|1|fixture-provider|fixture-model"}) {
			t.Fatalf("retained %v", got)
		}
		f.total(18)

		// A record that moved to another session is that session's history.
		f.sessions["b"] = []LogicalHistoryRecord{historyRecord("a2", 3, 20, "a2-moved")}
		f.sessions["a"] = []LogicalHistoryRecord{a1}
		r = f.next()
		f.sweepMember(r, "b", 1)
		f.finalize(r, "a", currentView{name: "v3", total: 10, records: append(currentRecords(a1), unsettled("a3"), unsettled("u1"), unsettled("u2"))})
		f.finalize(r, "b", currentView{name: "v3", total: 3, records: currentRecords(f.sessions["b"]...)})
		f.shows("a current 10 10 0", "b current 3 3 0")
	})

	t.Run("RetainedOnAbsence", func(t *testing.T) {
		f := covered(t, map[string][]LogicalHistoryRecord{"a": {a1, a2}, "b": {b1, undatedRecord("u1", 4, 1, "u1")}, "c": {historyRecord("c1", 1, 1, "c1")}})
		all := f.sessions
		r := f.round("sweep-2", "sweep-1")
		f.finalize(r, "a", currentView{name: "v1", total: 12, records: currentRecords(a1, a2), head: "h1"})
		f.finalize(r, "c", currentView{name: "v1", total: 1, records: currentRecords(all["c"]...)})
		// a gets one more record after its finalization. b never had one.
		f.sessions["a"] = []LogicalHistoryRecord{a1, a2, a3}
		r = f.round("sweep-2", "sweep-1")
		f.sweepMember(r, "a", 3)
		f.partial(r)
		f.shows("a current 12 12 0", "b pending/not_finalized ? ? ?", "c current 1 1 0")

		f.sessions = map[string][]LogicalHistoryRecord{"c": all["c"]}
		r = f.round("sweep-3", "sweep-2")
		// Until the list is confirmed, nothing says that they are gone.
		f.shows("a pending/absence_unconfirmed ? ? ? last 12 12 0", "b pending/absence_unconfirmed ? ? ?", "c current 1 1 0")
		// A failed confirmation keeps no part of it.
		for _, event := range []string{"INSERT ON opencode_record_state", "UPDATE ON usage_source_files", "UPDATE OF current_status ON opencode_session_state", "UPDATE ON serving_generation"} {
			restore, before := f.failing(event), f.ledger()
			if _, err := f.usage.ConfirmCurrentRoster(t.Context(), r.current()); err == nil || f.ledger() != before {
				t.Fatalf("%s: a confirmation failed with %v and left state", event, err)
			}
			restore()
		}
		r.snapshot.err = errors.New("object changed")
		f.refused(r.snapshot.err, func() error { _, err := f.usage.ConfirmCurrentRoster(t.Context(), r.current()); return err })
		r.snapshot.err = nil
		history, revision := f.history(), f.revision()
		f.roster(r, 2)
		absent := []string{"a absent ? ? 17 last 12 12 0", "b absent ? ? 11", "c current 1 1 0"}
		f.shows(absent...)
		if f.history() != history || f.revision() == revision {
			t.Fatal("a confirmed absence changed history or was not published")
		}
		if s := f.currentAxis().Sessions[0]; s.RetainedAt != historyTime(adaptertest.Clock().Add(time.Duration(f.rounds)*time.Minute)) || s.ObservedAt != "" || s.Last.ObservedAt != historyTime(adaptertest.Clock()) {
			t.Fatalf("absent session %+v", s)
		}
		if got := f.rows(`SELECT session_id,changed_at<0 FROM usage_source_files ORDER BY session_id`); !slices.Equal(got, []string{"a|1", "b|1", "c|0"}) {
			t.Fatalf("visibility %v", got)
		}
		f.total(25)
		// Repeating it is no new observation.
		before := f.ledger()
		f.roster(r, 0)
		if f.ledger() != before {
			t.Fatal("a repeated confirmation changed state")
		}
		if totals := f.currentAxis().Totals(); *totals.Pending != 0 || *totals.Unavailable != 0 || totals.Status != LogicalCurrentReady || count(totals.Cumulative.Input) != "1" || count(totals.Retained.Input) != "28" {
			t.Fatalf("totals %+v", totals)
		}
		// Usage counted after the list was read must not be frozen with it.
		f.sweepMember(r, "c", 1)
		f.refused(store.ErrCurrentConflict, func() error { _, err := f.usage.ConfirmCurrentRoster(t.Context(), r.current()); return err })
		f.finish(r)

		// A session that is back needs a finalization, not only its old head,
		// and counts nothing again.
		f.sessions["a"] = []LogicalHistoryRecord{a1, a2}
		r = f.round("sweep-4", "sweep-3")
		f.shows("a pending/reappeared ? ? ? last 12 12 0", absent[1], absent[2])
		revision = f.revision()
		f.roster(r, 0)
		if f.revision() == revision {
			t.Fatal("a session that is listed again was not published")
		}
		f.shows("a pending/reappeared ? ? ? last 12 12 0", absent[1], absent[2])
		f.refused(store.ErrCurrentConflict, func() error {
			return f.usage.ConfirmCurrentMember(t.Context(), r.current(), LogicalCurrentCheck{Mark: r.marks["a"], Head: "h1", ResumeDigest: "resume-1", VerifiedAt: adaptertest.Clock()})
		})
		f.finalize(r, "a", currentView{name: "v2", total: 12, records: currentRecords(a1, a2)})
		f.sweepMember(r, "a", 2)
		f.shows("a current 12 12 5", absent[1], absent[2])
		if got := f.count(`SELECT count(*) FROM opencode_record_state WHERE source_key=? AND generation=0 AND record_kind='retained'`, r.marks["a"].Key.Stored); got != 0 {
			t.Fatalf("%d records of the ended absence are left", got)
		}
		f.total(25)

		// An emptied database makes every session absent, not the usage zero.
		f.sessions = map[string][]LogicalHistoryRecord{}
		r = f.round("sweep-5", "sweep-4")
		f.roster(r, 2)
		f.shows("a absent ? ? 17 last 12 12 5", "b absent ? ? 11", "c absent ? ? 1 last 1 1 0")
		if totals := f.currentAxis().Totals(); totals.Status != LogicalCurrentReady || count(totals.Cumulative.Input) != "0" || count(totals.Attributed.Input) != "0" || count(totals.Retained.Input) != "29" {
			t.Fatalf("totals %+v", totals)
		}
		f.finish(r)
		f.total(25)

		// One that is back and gone again without a finalization is frozen anew.
		f.sessions = map[string][]LogicalHistoryRecord{"b": all["b"]}
		r = f.next()
		f.roster(r, 0)
		f.shows("a absent ? ? 17 last 12 12 5", "b pending/reappeared ? ? ?", "c absent ? ? 1 last 1 1 0")
		f.partial(r)
		f.sessions = map[string][]LogicalHistoryRecord{}
		f.roster(f.next(), 1)
		f.shows("a absent ? ? 17 last 12 12 5", "b absent ? ? 11", "c absent ? ? 1 last 1 1 0")
	})

	t.Run("RechecksUnchanged", func(t *testing.T) {
		f := covered(t, map[string][]LogicalHistoryRecord{"a": {a1, a2}})
		r := f.round("sweep-2", "sweep-1")
		f.finalize(r, "a", currentView{name: "v1", total: 10, records: currentRecords(a1), head: "h1"})
		f.partial(r)
		later := adaptertest.Clock().Add(time.Hour)
		check := func(r pagesRound) LogicalCurrentCheck {
			return LogicalCurrentCheck{Mark: r.marks["a"], Head: "h1", ResumeDigest: "resume-1", VerifiedAt: later}
		}
		confirm := func(r pagesRound, check LogicalCurrentCheck) error {
			return f.usage.ConfirmCurrentMember(t.Context(), r.current(), check)
		}
		r = f.round("sweep-2", "sweep-1")
		records, revision := f.rows(`SELECT * FROM opencode_record_state ORDER BY record_kind,record_key`), f.revision()
		if err := confirm(r, check(r)); err != nil {
			t.Fatal(err)
		}
		f.shows("a current 10 10 2")
		if s := f.currentAxis().Sessions[0]; s.VerifiedAt != historyTime(later) || s.ObservedAt != historyTime(adaptertest.Clock()) || s.RetainedAt != s.ObservedAt {
			t.Fatalf("checked session %+v", s)
		}
		if f.revision() != revision || !slices.Equal(f.rows(`SELECT * FROM opencode_record_state ORDER BY record_kind,record_key`), records) {
			t.Fatal("an unchanged check rewrote or published something")
		}
		// An earlier check never moves the time back.
		earlier := check(r)
		earlier.VerifiedAt = adaptertest.Clock()
		if err := confirm(r, earlier); err != nil || f.currentAxis().Sessions[0].VerifiedAt != historyTime(later) {
			t.Fatalf("earlier check: %v", err)
		}
		// It also ends the retries of attempts that failed in between.
		if _, err := f.usage.RecordCurrentUnavailable(t.Context(), r.current(), LogicalCurrentFailure{Mark: r.marks["a"], Reason: CurrentViewTimeout, Head: "h1", At: later}); err != nil {
			t.Fatal(err)
		}
		if s := f.currentAxis().Sessions[0]; s.Retry.Next == nil || s.Status != LogicalCurrentPending {
			t.Fatalf("failed session %+v", s)
		}
		if err := confirm(r, check(r)); err != nil {
			t.Fatal(err)
		}
		if s := f.currentAxis().Sessions[0]; s.Retry != (LogicalCurrentRetry{}) || s.Status != LogicalCurrentReady {
			t.Fatalf("checked session %+v", s)
		}
		for name, change := range map[string]func(*LogicalCurrentCheck){
			"head": func(c *LogicalCurrentCheck) { c.Head = "h2" }, "format": func(c *LogicalCurrentCheck) { c.ResumeDigest = "resume-2" },
			"restored": func(c *LogicalCurrentCheck) { c.Restored = true }, "token": func(c *LogicalCurrentCheck) { c.Mark.CapturedToken = "old" },
		} {
			t.Run(name, func(t *testing.T) {
				bad := check(r)
				change(&bad)
				f.refused(store.ErrCurrentConflict, func() error { return confirm(r, bad) })
			})
		}
		other := r.current()
		other.Object = []byte("object-2")
		f.refused(store.ErrCurrentConflict, func() error { return f.usage.ConfirmCurrentMember(t.Context(), other, check(r)) })

		// A round that could not read the slot ends what is current; the same
		// head proves the same finalization again, and that is published.
		if err := f.core.InvalidateContainer(t.Context(), r.InventoryID, store.ContainerFailure{Container: f.container, RegistrationVersion: r.Container.Capture.RegistrationVersion, Kind: store.ContainerMissing}); err != nil {
			t.Fatal(err)
		}
		f.shows("a pending/source_unavailable ? ? ? last 10 10 2")
		if view := f.currentAxis(); view.RosterKnown || view.Totals().Pending != nil {
			t.Fatalf("roster of an unreadable slot %+v", view)
		}
		f.partial(r)
		r = f.round("sweep-3", "sweep-1")
		f.roster(r, 0)
		revision = f.revision()
		if err := confirm(r, check(r)); err != nil {
			t.Fatal(err)
		}
		f.shows("a current 10 10 2")
		if f.revision() == revision {
			t.Fatal("a session that is current again was not published")
		}
		f.partial(r)

		// Another database under the same head needs a new view.
		f.object = []byte("object-2")
		r = f.round("sweep-4", "sweep-1")
		f.roster(r, 0)
		f.shows("a pending/source_changed ? ? ? last 10 10 2")
		f.refused(store.ErrCurrentConflict, func() error { return confirm(r, check(r)) })
		f.finalize(r, "a", currentView{name: "v2", total: 9, records: currentRecords(a1), head: "h1"})
		f.shows("a current 9 10 2")
		// A restored state root keeps it only as the last finalization.
		f.exec(`UPDATE opencode_session_state SET head_evidence='{}'`)
		f.shows("a pending/unproven ? ? ? last 9 10 2")
		f.refused(store.ErrCurrentConflict, func() error { return confirm(r, check(r)) })
		f.total(12)
	})

	t.Run("RetryStatus", func(t *testing.T) {
		f := covered(t, map[string][]LogicalHistoryRecord{"a": {a1}})
		clock := adaptertest.Clock()
		attempt := func(r pagesRound, after time.Duration, change func(*LogicalCurrentFailure)) LogicalCurrentRetry {
			t.Helper()
			clock = clock.Add(after)
			failure := LogicalCurrentFailure{Mark: r.marks["a"], Reason: CurrentViewTimeout, Head: "h1", Records: 500_000, ResumeDigest: "resume-1", Exclusive: true, At: clock}
			if change != nil {
				change(&failure)
			}
			retry, err := f.usage.RecordCurrentUnavailable(t.Context(), r.current(), failure)
			if err != nil {
				t.Fatal(err)
			}
			if stored := f.currentAxis().Sessions[0].Retry; fmt.Sprint(dereference(stored)) != fmt.Sprint(dereference(retry)) {
				t.Fatalf("stored retry %+v, want %+v", stored, retry)
			}
			return retry
		}
		wants := func(retry LogicalCurrentRetry, exclusive int, delay time.Duration, status string) {
			t.Helper()
			if retry.Exclusive != exclusive || retry.Next == nil || retry.Next.Sub(clock) != delay {
				t.Fatalf("retry %+v at %s, want %d exclusive and %s", dereference(retry), clock, exclusive, delay)
			}
			f.shows(status)
		}
		shared := func(failure *LogicalCurrentFailure) { failure.Exclusive = false }
		pending, limited := "a pending/view_timeout_retry ? ? ? last 10 10 0", "a unavailable/session_view_limit ? ? ? last 10 10 0"

		r := f.next()
		round := func() pagesRound { t.Helper(); f.partial(r); return f.next() }
		f.finalize(r, "a", currentView{name: "v1", total: 10, records: currentRecords(a1), head: "h0"})
		history := f.history()
		// An attempt that was put off costs nothing.
		revision := f.revision()
		if retry := attempt(r, 0, func(failure *LogicalCurrentFailure) { failure.Reason = CurrentDeferred }); retry.Next != nil || retry.Attempts != 0 || retry.Exclusive != 0 {
			t.Fatalf("deferred: %+v", retry)
		}
		f.shows("a pending/deferred ? ? ? last 10 10 0")
		if f.revision() == revision {
			t.Fatal("a new status was not published")
		}
		// Timeouts of ordinary attempts wait 1, 5 and 15 minutes, and prove no
		// limit, however many there are.
		for _, delay := range []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 15 * time.Minute} {
			wants(attempt(r, time.Hour, shared), 0, delay, pending)
			r = round()
		}
		// Only exclusive ones of the same head count, once a round and a minute
		// apart. A repeated reason publishes nothing.
		revision = f.revision()
		wants(attempt(r, time.Hour, nil), 1, 15*time.Minute, pending)
		wants(attempt(r, time.Hour, nil), 1, 15*time.Minute, pending)
		if f.revision() != revision {
			t.Fatal("a repeated failure advanced the serving revision")
		}
		r = round()
		wants(attempt(r, -time.Hour+59*time.Second, nil), 1, 15*time.Minute, pending)
		wants(attempt(r, time.Second, nil), 2, 15*time.Minute, pending)
		r = round()
		wants(attempt(r, time.Hour, func(failure *LogicalCurrentFailure) { failure.Head = "h2" }), 1, 15*time.Minute, pending)
		for i := 2; i <= 3; i++ {
			r = round()
			status, delay := pending, 15*time.Minute
			if i == 3 {
				status, delay = limited, 30*time.Minute
			}
			wants(attempt(r, time.Hour, func(failure *LogicalCurrentFailure) { failure.Head = "h2" }), i, delay, status)
		}
		// The limit is this session's alone: history and its coverage stay.
		if f.count(`SELECT count(*) FROM logical_container_registrations WHERE availability='available'`) != 1 || strings.Split(f.history(), "SELECT")[1] != strings.Split(history, "SELECT")[1] {
			t.Fatal("a limit changed history")
		}
		// Another failure does not end it, and an append waits as well.
		limit := f.currentAxis().Sessions[0].Retry
		attempt(r, time.Minute, func(failure *LogicalCurrentFailure) {
			failure.Reason, failure.Head, failure.Exclusive = CurrentDeferred, "", false
		})
		f.shows(limited)
		for name, step := range map[string]struct {
			after   time.Duration
			object  string
			resume  string
			records int64
			request string
			want    bool
		}{
			"waiting": {time.Minute, "object-1", "resume-1", 500_000, "", false}, "append": {time.Minute, "object-1", "resume-1", 500_001, "", false},
			"unknown": {time.Minute, "object-1", "", 0, "", false}, "recheck": {30 * time.Minute, "object-1", "resume-1", 500_001, "", true},
			"truncated": {time.Minute, "object-1", "resume-1", 499_999, "", true}, "replaced": {time.Minute, "object-2", "resume-1", 500_000, "", true},
			"format": {time.Minute, "object-1", "resume-2", 500_000, "", true}, "request": {time.Minute, "object-1", "resume-1", 500_000, "scan-1", true},
		} {
			if got := limit.Due(limit.Next.Add(step.after-30*time.Minute), []byte(step.object), step.resume, step.records, step.request); got != step.want {
				t.Fatalf("%s: due %t, want %t", name, got, step.want)
			}
		}
		// A recheck whose head times out as well, or that fails otherwise,
		// proves nothing new: the limit and the time to its next recheck stay.
		for _, reason := range []string{CurrentViewTimeout, "read_failed"} {
			r = round()
			revision = f.revision()
			wants(attempt(r, 30*time.Minute, func(failure *LogicalCurrentFailure) {
				failure.Reason, failure.Head, failure.Records, failure.Exclusive = reason, "", 0, false
			}), 3, 30*time.Minute, limited)
			if f.revision() != revision {
				t.Fatalf("%s: an unchanged limit advanced the serving revision", reason)
			}
		}
		// The recheck judges a head that has grown by its own timeouts.
		r = round()
		wants(attempt(r, time.Hour, func(failure *LogicalCurrentFailure) { failure.Head, failure.Records = "h3", 500_001 }), 1, 15*time.Minute, pending)
		// A user's rescan starts over, and is one attempt.
		r = round()
		retry := attempt(r, time.Second, func(failure *LogicalCurrentFailure) {
			failure.Request, failure.Head, failure.Records = "scan-1", "h3", 500_001
		})
		wants(retry, 1, time.Minute, pending)
		if retry.Due(clock, f.object, "resume-1", 500_001, "scan-1") || !retry.Due(clock, f.object, "resume-1", 500_001, "scan-2") {
			t.Fatal("one rescan allows more than one attempt")
		}
		// Without a head that proves the size, timeouts confirm nothing.
		for range 4 {
			r = round()
			attempt(r, time.Hour, func(failure *LogicalCurrentFailure) { failure.Head, failure.Records = "", 0 })
			f.shows(pending)
		}
		for range 4 {
			r = round()
			attempt(r, time.Hour, func(failure *LogicalCurrentFailure) { failure.Head, failure.Records = "h4", 499_999 })
			f.shows(pending)
		}
		// Once the session is smaller, a view finishes, and it is current.
		r = round()
		f.finalize(r, "a", currentView{name: "v2", total: 6, records: currentRecords(a1)})
		f.shows("a current 6 10 0")
		if got := f.currentAxis().Sessions[0].Retry; got != (LogicalCurrentRetry{}) {
			t.Fatalf("retry after a finalization %+v", got)
		}

		// A limit is about one database: the list of a replacement ends it,
		// even if the round never comes to the session.
		for i := range 3 {
			r = round()
			attempt(r, time.Hour, nil)
			if i == 2 {
				f.shows("a unavailable/session_view_limit ? ? ? last 6 10 0")
			}
		}
		r = round()
		f.roster(r, 0)
		f.shows("a unavailable/session_view_limit ? ? ? last 6 10 0")
		f.object = []byte("object-2")
		r = round()
		revision = f.revision()
		f.roster(r, 0)
		f.shows("a pending/source_changed ? ? ? last 6 10 0")
		if view := f.currentAxis(); *view.Totals().Unavailable != 0 || *view.Totals().Pending != 1 || view.Sessions[0].Retry != (LogicalCurrentRetry{}) || f.revision() == revision {
			t.Fatalf("a replaced database keeps a limit: %+v", view)
		}
		// One confirmed in the replacement is its own, whatever the last
		// finalization was read from.
		for range 3 {
			attempt(r, time.Hour, nil)
			r = round()
		}
		f.roster(r, 0)
		f.shows("a unavailable/session_view_limit ? ? ? last 6 10 0")
		f.total(10)
	})

	t.Run("MixedRoster", func(t *testing.T) {
		f := covered(t, map[string][]LogicalHistoryRecord{"a": {a1}, "b": {b1}, "c": {historyRecord("c1", 1, 1, "c1")}})
		r := f.next()
		f.roster(r, 0)
		f.finalize(r, "a", currentView{name: "v1", total: 12, records: currentRecords(a1)})
		f.exec(`UPDATE opencode_session_state SET current_status='unavailable',current_reason='session_view_limit' WHERE source_key=?`, r.marks["c"].Key.Stored)
		sums := func(pending, unavailable string, status LogicalCurrentStatus, comparable, not int) {
			t.Helper()
			show := func(n *int) string {
				if n == nil {
					return "?"
				}
				return fmt.Sprint(*n)
			}
			got := f.currentAxis().Totals()
			if show(got.Pending) != pending || show(got.Unavailable) != unavailable || got.Status != status || got.Comparable != comparable || got.NotComparable != not ||
				count(got.Cumulative.Input) != "12" || count(got.Attributed.Input) != "10" || count(got.Cumulative.Output) != "?" || count(got.Attributed.Output) != "?" ||
				count(got.Cumulative.Reasoning) != "0" || count(got.Retained.Input) != "0" || got.VerifiedAt != historyTime(adaptertest.Clock()) {
				t.Fatalf("totals %+v", dereference(got))
			}
		}
		sums("1", "1", LogicalCurrentUnavailable, 1, 2)
		// The history of the slot is complete all the same.
		complete := func() {
			t.Helper()
			for range 200 {
				history, err := store.ReadOpenCodeHistory(t.Context(), f.root, f.container)
				if err == nil {
					if history.State != store.ContainerCovered || history.History != store.OpenCodeHistoryComplete {
						t.Fatalf("history %+v", history)
					}
					return
				}
			}
			t.Fatal("the history read never finished")
		}
		complete()
		f.partial(r)
		complete()
		// A listed session that nothing was read of waits as well.
		f.sessions["d"] = []LogicalHistoryRecord{historyRecord("d1", 1, 1, "d1")}
		r = f.next()
		f.shows("a current 12 10 0", "b pending/not_finalized ? ? ?", "c unavailable/session_view_limit ? ? ?", "d pending/not_finalized ? ? ?")
		sums("2", "1", LogicalCurrentUnavailable, 1, 3)
		f.partial(r)
		// Once that list is gone, no count is known, but the sum still is.
		if err := f.core.AcceptInventory(t.Context(), "other", int64(f.count(`SELECT epoch FROM derived_snapshot_generation`)), nil, adaptertest.Clock()); err != nil {
			t.Fatal(err)
		}
		sums("?", "?", LogicalCurrentUnavailable, 1, 2)
		f.exec(`UPDATE opencode_session_state SET current_status='finalized' WHERE 0; DELETE FROM opencode_session_state WHERE current_status<>'finalized'`)
		sums("?", "?", LogicalCurrentPending, 1, 0)
		// A session that knows no column on both sides compares nothing.
		one := int64(1)
		disjoint := []LogicalCurrentSession{{Status: LogicalCurrentReady, Cumulative: &NativeTokens{Input: &one}, Attributed: &NativeTokens{Output: &one}}}
		if got := SumLogicalCurrent(disjoint, true); got.Comparable != 0 || got.NotComparable != 1 || got.Cumulative != (NativeTokens{}) || got.Attributed != (NativeTokens{}) {
			t.Fatalf("disjoint columns: %s", dereference(got))
		}
		// Several sessions are as fresh as the one checked longest ago.
		tokens := NativeTokens{Input: &one}
		var checked []LogicalCurrentSession
		for _, at := range []string{"2", "1", "3"} {
			checked = append(checked, LogicalCurrentSession{Status: LogicalCurrentReady, Cumulative: &tokens, Attributed: &tokens, VerifiedAt: at})
		}
		if got := SumLogicalCurrent(checked, true); got.VerifiedAt != "1" || got.Comparable != 3 {
			t.Fatalf("checked sessions: %s", dereference(got))
		}
		// Only a known roster proves that there is nothing at all.
		if got := SumLogicalCurrent(nil, true); dereference(got.Retained) != dereference(zeroTokens()) || dereference(got.Cumulative) != dereference(zeroTokens()) {
			t.Fatalf("known empty roster: %s", dereference(got))
		}
		if got := SumLogicalCurrent(nil, false); got.Retained != (NativeTokens{}) || got.Cumulative != (NativeTokens{}) {
			t.Fatalf("unknown empty roster: %s", dereference(got))
		}
	})

	// The current axis of the contract in adaptertest's OpenCode conformance
	// suite, on the real ledger: a result of another kind, view, pointer, list
	// or object is refused, and the last publication stays.
	t.Run("Contract", func(t *testing.T) {
		f := newPagesFixture(t)
		f.sessions["a"] = []LogicalHistoryRecord{a1, a2}
		r := f.round("sweep-1", "")
		member := LogicalCurrentMember{Mark: r.marks["a"], FormatID: logicalFormat, FormatRevision: 1, Session: "a", ResumeDigest: "resume-1"}
		begin := func(r LogicalCurrentRound, member LogicalCurrentMember) error {
			_, err := f.usage.BeginCurrentProjection(t.Context(), r, member)
			return err
		}
		// Only the first history page gives the slot its lineage.
		f.refused(store.ErrCurrentConflict, func() error { return begin(r.current(), member) })
		f.refused(store.ErrCurrentConflict, func() error { _, err := f.usage.ConfirmCurrentRoster(t.Context(), r.current()); return err })
		f.commit(r, f.page(r, "a", 0, 1))
		prior := currentView{name: "prior", total: 12, records: currentRecords(a1, a2), head: "h1"}
		f.finalize(r, "a", prior)
		f.shows("a current 12 12 0")
		// A finalization completes no history.
		if f.committed(r, "a") {
			t.Fatal("a finalization covered the member")
		}
		f.commit(r, f.page(r, "a", 1, 2))
		f.finish(r)

		r = f.next()
		member.Mark = r.marks["a"]
		stage := f.begin(r, "a")
		f.stage(r, "a", stage, "live", currentRecords(a1)...)
		live := currentView{name: "live", total: 10, records: currentRecords(a1)}
		for name, change := range map[string]func(*LogicalCurrentRound, *LogicalCurrentProjection){
			"partial":        func(_ *LogicalCurrentRound, p *LogicalCurrentProjection) { p.Records++ },
			"wrongView":      func(_ *LogicalCurrentRound, p *LogicalCurrentProjection) { p.View = "prior" },
			"wrongStage":     func(_ *LogicalCurrentRound, p *LogicalCurrentProjection) { p.Stage = "stale" },
			"wrongInventory": func(r *LogicalCurrentRound, _ *LogicalCurrentProjection) { r.InventoryID = "pages-1" },
			"wrongManifest": func(r *LogicalCurrentRound, _ *LogicalCurrentProjection) {
				r.Container.Manifest = ingest.NewDomainManifest(ingest.DomainUsage, nil)
			},
			"wrongGeneration": func(r *LogicalCurrentRound, _ *LogicalCurrentProjection) { r.Container.Capture.Generation = "other" },
			"registration":    func(r *LogicalCurrentRound, _ *LogicalCurrentProjection) { r.Container.Capture.RegistrationVersion++ },
			"wrongToken":      func(_ *LogicalCurrentRound, p *LogicalCurrentProjection) { p.Mark.CapturedToken = "old" },
			"wrongObject":     func(r *LogicalCurrentRound, _ *LogicalCurrentProjection) { r.Object = []byte("object-2") },
		} {
			t.Run(name, func(t *testing.T) {
				round, projection := r.current(), live.projection(r, "a", stage)
				change(&round, &projection)
				f.refused(store.ErrCoverageConflict, func() error {
					_, err := f.usage.PublishCurrentProjection(t.Context(), round, projection)
					return err
				})
				f.shows("a current 12 12 0")
			})
		}
		for name, step := range map[string]struct {
			want    error
			view    string
			records []LogicalCurrentRecord
		}{
			"mixedDetail":    {store.ErrCurrentConflict, "prior", currentRecords(a2)},
			"duplicate":      {ErrLogicalDuplicateKey, "live", currentRecords(a1)},
			"foreign":        {ErrLogicalForeignKey, "live", []LogicalCurrentRecord{{Key: "codex:a", Classification: LogicalCurrentAttributed}}},
			"unclassified":   {ErrLogicalWrite, "live", []LogicalCurrentRecord{{Key: "opencode:x"}}},
			"negative count": {ErrLogicalWrite, "live", []LogicalCurrentRecord{{Key: "opencode:x", Classification: "x", Native: NativeTokens{Output: negative()}}}},
		} {
			t.Run(name, func(t *testing.T) {
				f.refused(step.want, func() error {
					return f.usage.StageCurrentRecords(t.Context(), r.current(), r.marks["a"], stage, step.view, step.records)
				})
			})
		}
		// The pointer moved since the stage began.
		f.exec(`UPDATE opencode_session_state SET current_generation=current_generation+1`)
		f.refused(store.ErrCurrentConflict, func() error {
			_, err := f.usage.PublishCurrentProjection(t.Context(), r.current(), live.projection(r, "a", stage))
			return err
		})
		f.exec(`UPDATE opencode_session_state SET current_generation=current_generation-1`)
		f.publish(r, "a", stage, live)
		f.shows("a current 10 10 2")

		// The same key in another session, and another client, are not this one.
		wrong := member
		wrong.Session = "other"
		f.refused(ErrLogicalWrite, func() error { return begin(r.current(), wrong) })
		f.container = ingest.Container{Client: "codex", Slot: "codex-fixture"}
		f.sessions = map[string][]LogicalHistoryRecord{"a": {a1}}
		codex := f.round("sweep-1", "")
		member.Mark = codex.marks["a"]
		f.refused(ErrLogicalWrite, func() error { return begin(codex.current(), member) })
		f.refused(ErrLogicalWrite, func() error { _, err := f.usage.ConfirmCurrentRoster(t.Context(), codex.current()); return err })
	})
}

func negative() *int64 { n := int64(-1); return &n }

// dereference formats a value with what its pointers point to.
func dereference(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err.Error()
	}
	return string(encoded)
}

// next accepts a round that continues the slot's committed sweep.
func (f *pagesFixture) next() pagesRound {
	f.t.Helper()
	progress, err := f.usage.HistoryProgress(f.t.Context(), f.container)
	if err != nil {
		f.t.Fatal(err)
	}
	return f.round(fmt.Sprintf("sweep-%d", f.rounds+1), progress.Sweep)
}
