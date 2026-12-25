package usage

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/ingest/adaptertest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

// pageSnapshot only revalidates the container: a history sweep holds no view
// of the database across pages.
type pageSnapshot struct {
	err    error
	checks int
}

func (s *pageSnapshot) Enumerate(context.Context, ingest.Domain, func(ingest.LogicalMark) error) (ingest.DomainManifest, error) {
	return ingest.DomainManifest{}, errors.New("not enumerated")
}

func (s *pageSnapshot) Read(context.Context, ingest.LogicalMark, ingest.Cursor) (ingest.Prepared, error) {
	return ingest.Prepared{}, errors.New("not read")
}

func (s *pageSnapshot) Revalidate(context.Context, ingest.LogicalMark, ingest.Prepared) error {
	return errors.New("history pages revalidate only the container")
}

func (s *pageSnapshot) RevalidateContainer(context.Context, ingest.ContainerCapture, ingest.DomainManifest) error {
	s.checks++
	return s.err
}

func (s *pageSnapshot) Close() error { return nil }

// pagesFixture is one OpenCode slot over one state root. Its sessions are what
// the next capture freezes; a member's upper bound is its record count.
type pagesFixture struct {
	t         *testing.T
	root      string
	core      *store.Store
	usage     *LogicalUsage
	container ingest.Container
	lineage   string
	object    []byte
	sessions  map[string][]LogicalHistoryRecord
	rounds    int
}

func newPagesFixture(t *testing.T) *pagesFixture {
	f := &pagesFixture{t: t, root: t.TempDir(), container: ingest.Container{Client: sourceid.OpenCode, Slot: logicalSlot}, lineage: "lineage",
		object: []byte("object-1"), sessions: map[string][]LogicalHistoryRecord{}}
	f.open()
	return f
}

func (f *pagesFixture) open() {
	f.t.Helper()
	if f.core != nil {
		if err := f.core.Close(); err != nil {
			f.t.Fatal(err)
		}
	}
	core, err := store.Open(f.t.Context(), f.root)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = core.Close() })
	f.core, f.usage = core, NewLogicalUsage(core, logicalRegistry())
}

type pagesRound struct {
	LogicalHistoryRound
	snapshot *pageSnapshot
	marks    map[string]ingest.LogicalMark
}

func (f *pagesFixture) mark(session, generation string) ingest.LogicalMark {
	f.t.Helper()
	key, err := sourceid.LogicalKey(f.container.Client, sourceid.DBSession, f.lineage, session)
	if err != nil {
		f.t.Fatal(err)
	}
	return ingest.LogicalMark{Key: key, Domain: ingest.DomainUsage, Lineage: f.lineage, Generation: generation,
		CapturedToken: fmt.Sprintf("%s#%d", session, len(f.sessions[session]))}
}

// round captures the slot and accepts the round's inventory for a sweep.
func (f *pagesFixture) round(sweep, prior string) pagesRound {
	f.t.Helper()
	ctx := f.t.Context()
	registration, err := f.core.ReadContainerRegistration(ctx, f.container)
	if err != nil {
		f.t.Fatal(err)
	}
	f.rounds++
	generation := fmt.Sprintf("g%d", f.rounds)
	state, lineage := ingest.FirstAdmission, f.lineage
	switch {
	case registration.Lineage == f.lineage:
		state = ingest.KnownLineage
	case len(f.sessions) == 0:
		state, lineage = ingest.ObservedEmpty, ""
	}
	round := pagesRound{snapshot: &pageSnapshot{}, marks: map[string]ingest.LogicalMark{}}
	var marks []ingest.LogicalMark
	var sources []store.InventorySource
	for _, session := range slices.Sorted(maps.Keys(f.sessions)) {
		mark := f.mark(session, generation)
		round.marks[session] = mark
		marks = append(marks, mark)
		sources = append(sources, store.InventorySource{Path: mark.Key.Stored, Identity: mark.Lineage, Token: mark.CapturedToken, Client: mark.Key.Client, Container: f.container.Slot})
	}
	capture := ingest.ContainerCapture{Client: f.container.Client, ContainerKey: f.container.Slot, FormatID: logicalFormat, FormatRevision: 1,
		Generation: generation, ProjectionDigest: "projection", State: state, Lineage: lineage, RegistrationVersion: registration.Version,
		ObjectProof: f.object, AdapterProof: []byte("adapter")}
	round.LogicalHistoryRound = LogicalHistoryRound{
		LogicalRound: LogicalRound{InventoryID: fmt.Sprintf("pages-%d", f.rounds), Snapshot: round.snapshot,
			Container: store.InventoryContainer{Capture: capture, Manifest: ingest.NewDomainManifest(ingest.DomainUsage, marks)}},
		Sweep: store.HistorySweep{ID: sweep, Prior: prior, Object: f.object},
	}
	epoch := int64(f.count(`SELECT epoch FROM derived_snapshot_generation`))
	if err := f.core.AcceptInventoryWithContainers(ctx, round.InventoryID, epoch, sources, []store.InventoryContainer{round.Container},
		adaptertest.Clock().Add(time.Duration(f.rounds)*time.Minute)); err != nil {
		f.t.Fatal(err)
	}
	return round
}

// head is a complete head of a session: its records and their revisions.
func (f *pagesFixture) head(session string) string {
	head := session
	for _, record := range f.sessions[session] {
		head += "|" + record.Key + "@" + record.Source.Digest
	}
	return head
}

// page reads records [from, to) of a session. A first page carries the head
// read before it, a last page the head read after it.
func (f *pagesFixture) page(r pagesRound, session string, from, to int) LogicalHistoryPage {
	records := f.sessions[session]
	page := LogicalHistoryPage{Mark: r.marks[session], FormatID: logicalFormat, FormatRevision: 1, Session: session, ResumeDigest: "resume-1",
		Upper: fmt.Sprint(len(records)), Through: fmt.Sprint(to), Records: slices.Clone(records[from:to]), Done: to == len(records)}
	if from > 0 {
		page.After = fmt.Sprint(from)
	} else {
		page.FirstHead = f.head(session)
	}
	if page.Done {
		page.VerifiedToken, page.LastHead = page.Mark.CapturedToken, f.head(session)
	}
	return page
}

func (f *pagesFixture) commit(r pagesRound, page LogicalHistoryPage) LogicalHistoryResult {
	f.t.Helper()
	result, err := f.usage.CommitHistoryPage(f.t.Context(), r.LogicalHistoryRound, page)
	if err != nil {
		f.t.Fatalf("page %s %q..%q: %v", page.Session, page.After, page.Through, err)
	}
	return result
}

// sweepMember commits a whole member in pages of size records.
func (f *pagesFixture) sweepMember(r pagesRound, session string, size int) {
	f.t.Helper()
	total := len(f.sessions[session])
	for from := 0; ; from += size {
		to := min(from+size, total)
		f.commit(r, f.page(r, session, from, to))
		if to == total {
			return
		}
	}
}

func (f *pagesFixture) confirmation(r pagesRound, session string, reuse bool) LogicalHistoryConfirm {
	mark := r.marks[session]
	confirm := LogicalHistoryConfirm{Mark: mark, VerifiedToken: mark.CapturedToken, ResumeDigest: "resume-1", Upper: fmt.Sprint(len(f.sessions[session])), Reuse: reuse}
	if reuse {
		confirm.Head = f.head(session)
	}
	return confirm
}

func (f *pagesFixture) finish(r pagesRound) {
	f.t.Helper()
	held, err := f.usage.FinishHistorySweep(f.t.Context(), r.LogicalRound)
	if err != nil || held {
		f.t.Fatalf("finish %s: held %t, %v", r.InventoryID, held, err)
	}
	if err := f.core.FinishInventory(f.t.Context(), r.InventoryID, "complete"); err != nil {
		f.t.Fatal(err)
	}
}

func (f *pagesFixture) count(query string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.core.DB.QueryRowContext(f.t.Context(), query, args...).Scan(&n); err != nil {
		f.t.Fatal(query, err)
	}
	return n
}

func (f *pagesFixture) text(query string, args ...any) string {
	f.t.Helper()
	var value string
	if err := f.core.DB.QueryRowContext(f.t.Context(), query, args...).Scan(&value); err != nil {
		f.t.Fatal(query, err)
	}
	return value
}

func (f *pagesFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.core.DB.ExecContext(f.t.Context(), query, args...); err != nil {
		f.t.Fatal(query, err)
	}
}

// rows formats each row as its values separated by "|", NULL as "NULL".
func (f *pagesFixture) rows(query string) []string {
	f.t.Helper()
	rows, err := f.core.DB.QueryContext(f.t.Context(), query)
	if err != nil {
		f.t.Fatal(query, err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		f.t.Fatal(err)
	}
	out := []string{}
	for rows.Next() {
		values, pointers := make([]any, len(columns)), make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			f.t.Fatal(err)
		}
		fields := make([]string, len(values))
		for i, value := range values {
			switch v := value.(type) {
			case nil:
				fields[i] = "NULL"
			case []byte:
				fields[i] = string(v)
			default:
				fields[i] = fmt.Sprint(v)
			}
		}
		out = append(out, strings.Join(fields, "|"))
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}
	return out
}

// ledger is every row a refused page or confirmation must leave alone.
func (f *pagesFixture) ledger() string {
	f.t.Helper()
	var state []string
	for _, table := range []string{"usage_events", "usage_request_facts", "usage_source_files", "usage_sessions", "usage_correction_evidence",
		"logical_container_registrations", "logical_container_lineages", "inventory_containers", "source_domain_checkpoints",
		"opencode_session_state", "opencode_record_state", "serving_generation"} {
		rows := f.rows("SELECT * FROM " + table)
		slices.Sort(rows)
		state = append(append(state, table), rows...)
	}
	return strings.Join(state, "\n")
}

// refused runs a write that must fail with want and change nothing.
func (f *pagesFixture) refused(want error, run func() error) {
	f.t.Helper()
	before := f.ledger()
	if err := run(); !errors.Is(err, want) {
		f.t.Fatalf("write: %v, want %v", err, want)
	}
	if after := f.ledger(); after != before {
		f.t.Fatalf("a refused write changed state:\n%s\nwant\n%s", after, before)
	}
}

func (f *pagesFixture) total(want int) {
	f.t.Helper()
	if got := f.count(`SELECT coalesce(sum(input_tokens),0) FROM usage_events`); got != want {
		f.t.Fatalf("counted %d input tokens, want %d: %v", got, want, f.rows(`SELECT event_key,session_id,input_tokens,source_path FROM usage_events ORDER BY event_key`))
	}
}

func (f *pagesFixture) coverage(state store.ContainerCoverageState, members int) store.ContainerCoverage {
	f.t.Helper()
	var got store.ContainerCoverage
	var err error
	// The product budget is 200 ms. A loaded machine gets more attempts.
	for range 200 {
		if got, err = store.ReadContainerCoverage(f.t.Context(), f.root, f.container); err == nil {
			break
		}
	}
	if err != nil || got.State != state || state == store.ContainerCovered && got.Members != members {
		f.t.Fatalf("container coverage %+v, %v; want state %d with %d members", got, err, state, members)
	}
	return got
}

// committed reports whether the round committed a member's coverage.
func (f *pagesFixture) committed(r pagesRound, session string) bool {
	f.t.Helper()
	return f.count(`SELECT count(*) FROM source_domain_checkpoints WHERE inventory_id=? AND source_path=? AND committed_token=captured_token`,
		r.InventoryID, r.marks[session].Key.Stored) == 1
}

func (f *pagesFixture) failing(event string) func() {
	f.t.Helper()
	f.exec(`CREATE TRIGGER synthetic_crash BEFORE ` + event + ` BEGIN SELECT RAISE(ABORT,'synthetic crash'); END`)
	return func() { f.t.Helper(); f.exec(`DROP TRIGGER synthetic_crash`) }
}

func historyRecord(id string, input int64, updated int, digest string) LogicalHistoryRecord {
	return LogicalHistoryRecord{
		LogicalRecord: LogicalRecord{Key: "opencode:" + id, NativeID: id, EventID: id, Model: "fixture-model", At: adaptertest.Clock(),
			Tokens: map[string]int64{"input_tokens": input}},
		Source: LogicalSourceRevision{UpdatedAt: adaptertest.Clock().Add(time.Duration(updated) * time.Second), Digest: digest},
	}
}

func undatedRecord(id string, input int64, updated int, digest string) LogicalHistoryRecord {
	record := historyRecord(id, input, updated, digest)
	record.At = time.Time{}
	return record
}

func TestLogicalRecordPages(t *testing.T) {
	t.Run("FirstAdmission", func(t *testing.T) {
		f := newPagesFixture(t)
		f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 3, 1, "a1"), historyRecord("a2", 5, 1, "a2")}
		f.sessions["b"] = []LogicalHistoryRecord{historyRecord("b1", 7, 1, "b1")}
		r := f.round("sweep-1", "")
		f.coverage(store.ContainerUnregistered, 0)
		// A failed first page leaves no registration, lineage, source, fact or
		// position: it commits all of them or nothing.
		r.snapshot.err = errors.New("object changed")
		f.refused(r.snapshot.err, func() error {
			_, err := f.usage.CommitHistoryPage(t.Context(), r.LogicalHistoryRound, f.page(r, "a", 0, 1))
			return err
		})
		r.snapshot.err = nil
		for _, event := range []string{"INSERT ON opencode_session_state", "INSERT ON usage_source_files", "INSERT ON logical_container_lineages"} {
			restore := f.failing(event)
			f.refused(errSynthetic, func() error {
				_, err := f.usage.CommitHistoryPage(t.Context(), r.LogicalHistoryRound, f.page(r, "a", 0, 1))
				if err != nil && strings.Contains(err.Error(), "synthetic crash") {
					return errSynthetic
				}
				return err
			})
			restore()
		}
		if result := f.commit(r, f.page(r, "a", 0, 1)); result.New != 1 || result.Repeated {
			t.Fatalf("first page: %+v", result)
		}
		registration, err := f.core.ReadContainerRegistration(t.Context(), f.container)
		if err != nil || registration.Version != 1 || registration.Lineage != "lineage" || len(registration.History) != 1 {
			t.Fatalf("the first page did not register the lineage: %+v, %v", registration, err)
		}
		key := r.marks["a"].Key.Stored
		if got := f.rows(`SELECT changed_at,identity,adapter_cursor,session_id FROM usage_source_files`); !slices.Equal(got, []string{"-2|lineage||a"}) {
			t.Fatalf("source placeholder: %v", got)
		}
		if got := f.rows(`SELECT history_sweep_id,history_after,history_upper,history_done,current_status,json_extract(head_evidence,'$.history.state') FROM opencode_session_state`); !slices.Equal(got, []string{"sweep-1|1|2|0|pending|pending"}) {
			t.Fatalf("member state: %v", got)
		}
		if got := f.text(`SELECT history_sweep_id||'|'||history_source_object FROM logical_container_registrations`); got != "sweep-1|object-1" {
			t.Fatalf("slot sweep: %q", got)
		}
		f.total(3)
		// The page commits no member coverage: the round is not complete, and
		// the four states still cannot confirm anything.
		if f.committed(r, "a") {
			t.Fatal("a first page committed the member's coverage")
		}
		f.coverage(store.ContainerUnconfirmed, 0)
		if f.text(`SELECT source_path FROM usage_events`) != key {
			t.Fatal("the fact is not booked to the member")
		}
	})

	t.Run("EmptyManifest", func(t *testing.T) {
		f := newPagesFixture(t)
		r := f.round("sweep-1", "")
		if r.Container.Capture.State != ingest.ObservedEmpty {
			t.Fatalf("capture %+v", r.Container.Capture)
		}
		f.finish(r)
		if got := f.coverage(store.ContainerCovered, 0); got.Lineage != "" {
			t.Fatalf("an empty observation claimed a lineage: %+v", got)
		}
		observed := f.text(`SELECT history_observed_at FROM logical_container_registrations`)
		f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 3, 1, "a1")}
		// An empty observation binds no sweep to the slot.
		r = f.round("sweep-2", "")
		f.sweepMember(r, "a", 1)
		f.finish(r)
		f.coverage(store.ContainerCovered, 1)
		// Every session is gone: a known lineage with an empty manifest is a
		// covered empty slot. History keeps its usage and hides no source.
		delete(f.sessions, "a")
		r = f.round("sweep-3", "sweep-2")
		f.finish(r)
		if got := f.coverage(store.ContainerCovered, 0); got.Lineage != "lineage" {
			t.Fatalf("the empty manifest lost the lineage: %+v", got)
		}
		f.total(3)
		if f.count(`SELECT changed_at FROM usage_source_files`) != -2 || f.text(`SELECT history_observed_at FROM logical_container_registrations`) == observed {
			t.Fatal("an empty history manifest changed visibility or kept the old observation")
		}
		// It ended sweep 2 for the slot. When the session comes back, neither
		// the emptied sweep nor its receipts continue: the next sweep has no
		// prior and reads the member from the start.
		if got := f.rows(`SELECT history_sweep_id,history_source_object FROM logical_container_registrations`); !slices.Equal(got, []string{"NULL|NULL"}) {
			t.Fatalf("an empty manifest left the slot bound to a sweep: %v", got)
		}
		f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 3, 1, "a1")}
		for _, prior := range []string{"sweep-2", ""} {
			r = f.round("sweep-4", prior)
			f.refused(store.ErrHistoryConflict, func() error {
				return f.usage.ConfirmHistoryMember(t.Context(), r.LogicalHistoryRound, f.confirmation(r, "a", true))
			})
		}
		if result := f.commit(r, f.page(r, "a", 0, 1)); result.New != 0 || !result.Reusable {
			t.Fatalf("the returned session: %+v", result)
		}
		f.finish(r)
		f.total(3)
		f.coverage(store.ContainerCovered, 1)
	})

	t.Run("EqualsWholeWrite", func(t *testing.T) {
		records := map[string][]LogicalHistoryRecord{
			"a": {historyRecord("a1", 3, 1, "a1"), historyRecord("a2", 5, 2, "a2"), historyRecord("a3", 7, 3, "a3")},
			"b": {historyRecord("b1", 11, 1, "b1"), historyRecord("b2", 13, 2, "b2")},
		}
		ledger := func(f *pagesFixture) []string {
			return f.rows(`SELECT e.event_key,e.client,e.session_id,e.event_id,e.event_at,e.model,e.input_tokens,e.source_path FROM usage_events e ORDER BY e.event_key`)
		}
		write := func(size int, reopen bool) (*pagesFixture, []string) {
			f := newPagesFixture(t)
			f.sessions = maps.Clone(records)
			r := f.round("sweep-1", "")
			for _, session := range []string{"a", "b"} {
				total := len(f.sessions[session])
				for from := 0; from < total; from += size {
					f.commit(r, f.page(r, session, from, min(from+size, total)))
					if reopen {
						f.open()
					}
				}
			}
			f.finish(r)
			return f, ledger(f)
		}
		paged, pages := write(1, true)
		whole, single := write(3, false)
		if !slices.Equal(pages, single) {
			t.Fatalf("pages counted %v, one page per member %v", pages, single)
		}
		for _, query := range []string{`SELECT event_key,facts_json FROM usage_request_facts ORDER BY event_key`,
			`SELECT path,identity,changed_at,session_id FROM usage_source_files ORDER BY path`,
			`SELECT source_key,history_after,history_upper,history_done,head_evidence FROM opencode_session_state ORDER BY source_key`} {
			if a, b := paged.rows(query), whole.rows(query); !slices.Equal(a, b) {
				t.Fatalf("%s: pages %v, whole %v", query, a, b)
			}
		}
		// The whole-member entry counts the same events from the same records.
		f := newPagesFixture(t)
		f.sessions = maps.Clone(records)
		r := f.round("unused", "")
		var members []LogicalMemberCommit
		for _, session := range []string{"a", "b"} {
			mark := r.marks[session]
			write := &LogicalMemberWrite{Mark: mark, FormatID: logicalFormat, FormatRevision: 1, Cursor: mark.CapturedToken, Session: session, Present: []string{}}
			for _, record := range records[session] {
				logical := record.LogicalRecord
				logical.Revision = record.Source.Digest
				write.Records, write.Present = append(write.Records, logical), append(write.Present, logical.Key)
			}
			members = append(members, LogicalMemberCommit{Prepared: ingest.Prepared{Mark: mark, VerifiedToken: mark.CapturedToken}, Write: write})
		}
		r.LogicalRound.Snapshot = &logicalSnapshot{logicalDatabase: &logicalDatabase{}}
		if _, err := f.usage.CommitMembers(t.Context(), r.LogicalRound, true, members); err != nil {
			t.Fatal(err)
		}
		if got := ledger(f); !slices.Equal(got, pages) {
			t.Fatalf("whole members counted %v, pages %v", got, pages)
		}
	})

	t.Run("PageRollback", func(t *testing.T) {
		f := newPagesFixture(t)
		f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 3, 1, "a1"), historyRecord("a2", 5, 1, "a2"), historyRecord("a3", 7, 1, "a3")}
		r := f.round("sweep-1", "")
		f.commit(r, f.page(r, "a", 0, 1))
		// The second page writes its fact and fails at its position: neither
		// stays, and the committed first page is kept across a restart.
		restore := f.failing("UPDATE ON opencode_session_state")
		f.refused(errSynthetic, func() error {
			_, err := f.usage.CommitHistoryPage(t.Context(), r.LogicalHistoryRound, f.page(r, "a", 1, 2))
			if err != nil && strings.Contains(err.Error(), "synthetic crash") {
				return errSynthetic
			}
			return err
		})
		restore()
		f.open()
		f.total(3)
		if f.text(`SELECT history_after FROM opencode_session_state`) != "1" {
			t.Fatal("a failed page moved the position")
		}
		// A page that was committed changes nothing when it comes again, and a
		// page from another position is refused.
		if again := f.commit(r, f.page(r, "a", 0, 1)); !again.Repeated || again.New != 0 {
			t.Fatalf("a repeated page: %+v", again)
		}
		f.refused(store.ErrHistoryConflict, func() error {
			_, err := f.usage.CommitHistoryPage(t.Context(), r.LogicalHistoryRound, f.page(r, "a", 2, 3))
			return err
		})
		f.commit(r, f.page(r, "a", 1, 2))
		f.commit(r, f.page(r, "a", 2, 3))
		f.finish(r)
		f.total(15)
		f.coverage(store.ContainerCovered, 1)
	})

	t.Run("ResumeSameSweep", func(t *testing.T) {
		f := newPagesFixture(t)
		f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 3, 1, "a1"), historyRecord("a2", 5, 1, "a2")}
		f.sessions["b"] = []LogicalHistoryRecord{historyRecord("b1", 7, 1, "b1"), historyRecord("b2", 11, 1, "b2"), historyRecord("b3", 13, 1, "b3")}
		// R1 completes A and writes half of B, then yields.
		r1 := f.round("sweep-1", "")
		f.sweepMember(r1, "a", 2)
		f.commit(r1, f.page(r1, "b", 0, 1))
		if held, err := f.usage.FinishHistorySweep(t.Context(), r1.LogicalRound); !errors.Is(err, store.ErrCoverageIncomplete) || held {
			t.Fatalf("finished a sweep with an unread range: %t, %v", held, err)
		}
		if err := f.core.FinishInventory(t.Context(), r1.InventoryID, "partial"); err != nil {
			t.Fatal(err)
		}
		f.open()
		facts := f.rows(`SELECT event_key,facts_json FROM usage_request_facts ORDER BY event_key`)
		// R2 has the same frozen manifest. A is confirmed from its receipt, B
		// continues after its committed position, and R2's tokens finish.
		r2 := f.round("sweep-1", "")
		// R1's last page of A does not cover A in R2, so R2 may not take it for
		// a page of its own.
		f.refused(store.ErrHistoryConflict, func() error {
			_, err := f.usage.CommitHistoryPage(t.Context(), r2.LogicalHistoryRound, f.page(r2, "a", 0, 2))
			return err
		})
		if err := f.usage.ConfirmHistoryMember(t.Context(), r2.LogicalHistoryRound, f.confirmation(r2, "a", false)); err != nil {
			t.Fatal(err)
		}
		if got := f.rows(`SELECT event_key,facts_json FROM usage_request_facts ORDER BY event_key`); !slices.Equal(got, facts) || !f.committed(r2, "a") {
			t.Fatalf("the confirmation wrote facts or no coverage: %v", got)
		}
		if result := f.commit(r2, f.page(r2, "b", 1, 3)); result.New != 2 {
			t.Fatalf("the continuation: %+v", result)
		}
		// R2's own last page is covered, and changes nothing when it comes again.
		if again := f.commit(r2, f.page(r2, "b", 1, 3)); !again.Repeated || !f.committed(r2, "b") {
			t.Fatalf("a repeated last page: %+v", again)
		}
		// Confirming again in the same round changes nothing.
		if err := f.usage.ConfirmHistoryMember(t.Context(), r2.LogicalHistoryRound, f.confirmation(r2, "a", false)); err != nil {
			t.Fatal(err)
		}
		f.finish(r2)
		f.total(39)
		f.coverage(store.ContainerCovered, 2)
		if got := f.rows(`SELECT history_sweep_id,history_done FROM opencode_session_state ORDER BY source_key`); !slices.Equal(got, []string{"sweep-1|1", "sweep-1|1"}) {
			t.Fatalf("receipts: %v", got)
		}
		// The same holds for the last of several pages.
		r3 := f.round("sweep-1", "")
		f.refused(store.ErrHistoryConflict, func() error {
			_, err := f.usage.CommitHistoryPage(t.Context(), r3.LogicalHistoryRound, f.page(r3, "b", 1, 3))
			return err
		})
	})

	t.Run("ReusePriorSweep", func(t *testing.T) {
		f := newPagesFixture(t)
		f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 3, 1, "a1"), historyRecord("a2", 5, 1, "a2")}
		f.sessions["b"] = []LogicalHistoryRecord{historyRecord("b1", 7, 1, "b1")}
		g := f.round("sweep-1", "")
		f.sweepMember(g, "a", 1)
		f.sweepMember(g, "b", 1)
		f.finish(g)
		// B gets a record. Sweep 2 reuses A without reading it and reads B
		// again from the start.
		f.sessions["b"] = append(f.sessions["b"], historyRecord("b2", 11, 2, "b2"))
		next := f.round("sweep-2", "sweep-1")
		facts := f.rows(`SELECT event_key,facts_json FROM usage_request_facts ORDER BY event_key`)
		if err := f.usage.ConfirmHistoryMember(t.Context(), next.LogicalHistoryRound, f.confirmation(next, "a", true)); err != nil {
			t.Fatal(err)
		}
		if got := f.rows(`SELECT event_key,facts_json FROM usage_request_facts ORDER BY event_key`); !slices.Equal(got, facts) {
			t.Fatalf("reuse read or wrote records: %v", got)
		}
		if got := f.text(`SELECT history_sweep_id||'|'||json_extract(head_evidence,'$.history.sweep')||'|'||json_extract(head_evidence,'$.history.state') FROM opencode_session_state WHERE source_key=?`,
			next.marks["a"].Key.Stored); got != "sweep-2|sweep-2|reusable" {
			t.Fatalf("the reused receipt was not issued for sweep 2: %q", got)
		}
		// B's receipt is from its old head.
		f.refused(store.ErrHistoryConflict, func() error {
			return f.usage.ConfirmHistoryMember(t.Context(), next.LogicalHistoryRound, f.confirmation(next, "b", true))
		})
		result := f.commit(next, f.page(next, "b", 0, 2))
		if result.New != 1 || result.Corrected != 0 || result.Pending != 0 || !result.Reusable {
			t.Fatalf("B read again: %+v", result)
		}
		f.finish(next)
		f.total(26)
		f.coverage(store.ContainerCovered, 2)
	})

	t.Run("RejectsStaleOrChanged", func(t *testing.T) {
		// complete is a slot whose sweep 1 covered A and B with reusable
		// receipts.
		complete := func(t *testing.T) *pagesFixture {
			f := newPagesFixture(t)
			f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 3, 1, "a1")}
			f.sessions["b"] = []LogicalHistoryRecord{historyRecord("b1", 7, 1, "b1")}
			r := f.round("sweep-1", "")
			f.sweepMember(r, "a", 1)
			f.sweepMember(r, "b", 1)
			f.finish(r)
			return f
		}
		confirm := func(f *pagesFixture, r pagesRound, c LogicalHistoryConfirm) func() error {
			return func() error { return f.usage.ConfirmHistoryMember(f.t.Context(), r.LogicalHistoryRound, c) }
		}
		t.Run("an older round's token", func(t *testing.T) {
			f := complete(t)
			old := f.round("sweep-1", "")
			current := f.round("sweep-1", "")
			f.refused(store.ErrHistoryConflict, confirm(f, old, f.confirmation(old, "a", false)))
			f.refused(store.ErrHistoryConflict, func() error {
				_, err := f.usage.CommitHistoryPage(t.Context(), old.LogicalHistoryRound, f.page(old, "a", 0, 1))
				return err
			})
			if err := confirm(f, current, f.confirmation(current, "a", false))(); err != nil {
				t.Fatal(err)
			}
		})
		t.Run("heads differ", func(t *testing.T) {
			f := newPagesFixture(t)
			f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 3, 1, "a1")}
			r := f.round("sweep-1", "")
			page := f.page(r, "a", 0, 1)
			page.LastHead = "changed while reading"
			if result := f.commit(r, page); result.Reusable {
				t.Fatal("a range read under two heads became reusable")
			}
			f.finish(r)
			// The range still confirms a later round of the same sweep.
			same := f.round("sweep-1", "")
			if err := confirm(f, same, f.confirmation(same, "a", false))(); err != nil {
				t.Fatal(err)
			}
			f.finish(same)
			next := f.round("sweep-2", "sweep-1")
			f.refused(store.ErrHistoryConflict, confirm(f, next, f.confirmation(next, "a", true)))
		})
		t.Run("no complete first head", func(t *testing.T) {
			f := newPagesFixture(t)
			f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 3, 1, "a1")}
			r := f.round("sweep-1", "")
			page := f.page(r, "a", 0, 1)
			page.FirstHead = ""
			if result := f.commit(r, page); result.Reusable {
				t.Fatal("a range without a first head became reusable")
			}
			f.finish(r)
			next := f.round("sweep-2", "sweep-1")
			f.refused(store.ErrHistoryConflict, confirm(f, next, f.confirmation(next, "a", true)))
		})
		t.Run("another file", func(t *testing.T) {
			f := complete(t)
			f.object = []byte("object-2")
			next := f.round("sweep-2", "sweep-1")
			f.refused(store.ErrHistoryConflict, confirm(f, next, f.confirmation(next, "a", true)))
			// Nor does the old sweep continue on the new object.
			same := f.round("sweep-1", "")
			f.refused(store.ErrHistoryConflict, confirm(f, same, f.confirmation(same, "a", false)))
		})
		t.Run("known restore", func(t *testing.T) {
			f := complete(t)
			next := f.round("sweep-2", "sweep-1")
			restored := f.confirmation(next, "a", true)
			restored.Restored = true
			f.refused(store.ErrHistoryConflict, confirm(f, next, restored))
		})
		t.Run("changed in place", func(t *testing.T) {
			f := complete(t)
			f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 4, 2, "a1-edited")}
			next := f.round("sweep-2", "sweep-1")
			f.refused(store.ErrHistoryConflict, confirm(f, next, f.confirmation(next, "a", true)))
			// Read again, the later revision corrects the counted record.
			if result := f.commit(next, f.page(next, "a", 0, 1)); result.Corrected != 1 {
				t.Fatalf("in-place change: %+v", result)
			}
			f.total(11)
		})
		t.Run("other values at the same time", func(t *testing.T) {
			f := complete(t)
			// Neither revision is provably newer: the count stays and waits,
			// and an older one changes nothing.
			f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 4, 1, "a1-same-time")}
			next := f.round("sweep-2", "sweep-1")
			if result := f.commit(next, f.page(next, "a", 0, 1)); result.Pending != 1 || result.Corrected != 0 {
				t.Fatalf("same time, other values: %+v", result)
			}
			f.total(10)
			f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 5, 0, "a1-older")}
			older := f.round("sweep-3", "sweep-2")
			if result := f.commit(older, f.page(older, "a", 0, 1)); result.Pending != 0 || result.Corrected != 0 || result.Compared != 0 {
				t.Fatalf("an older revision: %+v", result)
			}
			f.total(10)
			// The same values compared later advance only the comparison time.
			f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 3, 9, "a1")}
			later := f.round("sweep-4", "sweep-3")
			if result := f.commit(later, f.page(later, "a", 0, 1)); result.Compared != 1 || result.Corrected != 0 {
				t.Fatalf("the same values later: %+v", result)
			}
			if got := f.text(`SELECT json_extract(facts_json,'$.opencode.revision_at')||'|'||json_extract(facts_json,'$.logical_revision') FROM usage_request_facts WHERE event_key='opencode:a1'`); got != historyTime(adaptertest.Clock().Add(9*time.Second))+"|a1" {
				t.Fatalf("comparison material: %q", got)
			}
			f.total(10)
		})
		t.Run("held record", func(t *testing.T) {
			f := newPagesFixture(t)
			f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 3, 1, "a1"), historyRecord("a2", 5, 1, "a2")}
			r := f.round("sweep-1", "")
			f.sweepMember(r, "a", 2)
			f.finish(r)
			pending := func(want int) {
				t.Helper()
				if got := f.count(`SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'`); got != want {
					t.Fatalf("%d pending records, want %d", got, want)
				}
			}
			held := func(r pagesRound) {
				t.Helper()
				pending(1)
				if held, err := f.usage.FinishHistorySweep(t.Context(), r.LogicalRound); err != nil || !held {
					t.Fatalf("finish: held %t, %v", held, err)
				}
				if err := f.core.FinishInventory(t.Context(), r.InventoryID, "partial"); err != nil {
					t.Fatal(err)
				}
			}
			// The first page holds a1. The member's last page comes in the next
			// round of the sweep: the wait is this sweep's own and stays, and a
			// member that waits gets no receipt for a later sweep.
			f.sessions["a"][0] = historyRecord("a1", 4, 1, "a1-same-time")
			r = f.round("sweep-2", "sweep-1")
			if result := f.commit(r, f.page(r, "a", 0, 1)); result.Pending != 1 {
				t.Fatalf("same time, other values: %+v", result)
			}
			if err := f.core.FinishInventory(t.Context(), r.InventoryID, "partial"); err != nil {
				t.Fatal(err)
			}
			r = f.round("sweep-2", "")
			if result := f.commit(r, f.page(r, "a", 1, 2)); result.Reusable {
				t.Fatal("a member with a pending record became reusable")
			}
			if got := f.text(`SELECT json_extract(head_evidence,'$.history.state') FROM opencode_session_state`); got != "sweep" {
				t.Fatalf("receipt state %q", got)
			}
			held(r)
			r = f.round("sweep-2", "")
			if err := confirm(f, r, f.confirmation(r, "a", false))(); err != nil {
				t.Fatal(err)
			}
			held(r)
			r = f.round("sweep-3", "sweep-2")
			f.refused(store.ErrHistoryConflict, confirm(f, r, f.confirmation(r, "a", true)))
			// Read again with the same dispute, it waits again.
			f.sweepMember(r, "a", 1)
			held(r)
			// OpenCode deletes the messages of a committed revert. Only the last
			// page proves that a1 is gone; its wait ends, its usage stays.
			f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a2", 5, 1, "a2"), historyRecord("a3", 7, 2, "a3")}
			r = f.round("sweep-4", "sweep-3")
			f.commit(r, f.page(r, "a", 0, 1))
			pending(1)
			if result := f.commit(r, f.page(r, "a", 1, 2)); !result.Reusable {
				t.Fatalf("a settled member is not reusable: %+v", result)
			}
			pending(0)
			f.finish(r)
			f.total(15)
			f.coverage(store.ContainerCovered, 1)
		})
		t.Run("values that return", func(t *testing.T) {
			f := complete(t)
			sweep := 1
			read := func(record LogicalHistoryRecord) LogicalHistoryResult {
				t.Helper()
				f.sessions["a"] = []LogicalHistoryRecord{record}
				sweep++
				r := f.round(fmt.Sprintf("sweep-%d", sweep), fmt.Sprintf("sweep-%d", sweep-1))
				return f.commit(r, f.page(r, "a", 0, 1))
			}
			if result := read(historyRecord("a1", 4, 2, "a1-edited")); result.Corrected != 1 {
				t.Fatalf("the edit: %+v", result)
			}
			f.total(11)
			// A backup brings the first values back with their own time.
			if result := read(historyRecord("a1", 3, 1, "a1")); result.Corrected != 0 || result.Pending != 0 {
				t.Fatalf("an older revision: %+v", result)
			}
			f.total(11)
			// A strictly later revision with those values corrects the one
			// record again: it is not counted anew.
			if result := read(historyRecord("a1", 3, 3, "a1")); result.Corrected != 1 || result.New != 0 {
				t.Fatalf("the values that returned: %+v", result)
			}
			f.total(10)
			if got := f.rows(`SELECT count(*) FROM usage_events WHERE event_key='opencode:a1'`); !slices.Equal(got, []string{"1"}) {
				t.Fatalf("counted %v times", got)
			}
			if got := f.text(`SELECT json_extract(facts_json,'$.opencode.revision_at')||json_extract(facts_json,'$.logical_revision')||json_extract(facts_json,'$.logical_superseded')
			  FROM usage_request_facts WHERE event_key='opencode:a1'`); got != historyTime(adaptertest.Clock().Add(3*time.Second))+`a1["a1-edited"]` {
				t.Fatalf("comparison material: %q", got)
			}
		})
		t.Run("another sweep in the round", func(t *testing.T) {
			f := newPagesFixture(t)
			f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 3, 1, "a1")}
			f.sessions["b"] = []LogicalHistoryRecord{historyRecord("b1", 7, 1, "b1")}
			r := f.round("sweep-1", "")
			f.sweepMember(r, "a", 1)
			other := r
			other.Sweep.ID, other.Sweep.Prior = "sweep-2", "sweep-1"
			f.refused(store.ErrHistoryConflict, func() error {
				_, err := f.usage.CommitHistoryPage(t.Context(), other.LogicalHistoryRound, f.page(other, "b", 0, 1))
				return err
			})
			f.sweepMember(r, "b", 1)
			f.finish(r)
		})
		t.Run("deleted session", func(t *testing.T) {
			f := complete(t)
			deleted := f.mark("b", "g1")
			delete(f.sessions, "b")
			next := f.round("sweep-2", "sweep-1")
			gone := f.confirmation(next, "a", true)
			gone.Mark, gone.VerifiedToken, gone.Upper, gone.Head = deleted, deleted.CapturedToken, "1", "b|opencode:b1@b1"
			gone.Mark.Generation = next.Container.Capture.Generation
			f.refused(store.ErrHistoryConflict, confirm(f, next, gone))
			f.total(10)
		})
		t.Run("format fork or replay", func(t *testing.T) {
			f := complete(t)
			next := f.round("sweep-2", "sweep-1")
			replayed := f.confirmation(next, "a", true)
			replayed.ResumeDigest = "resume-2"
			f.refused(store.ErrHistoryConflict, confirm(f, next, replayed))
			// A page of an unfinished range does not continue under another
			// resume digest either.
			f.sessions["c"] = []LogicalHistoryRecord{historyRecord("c1", 1, 1, "c1"), historyRecord("c2", 1, 1, "c2")}
			r := f.round("sweep-3", "sweep-1")
			f.commit(r, f.page(r, "c", 0, 1))
			page := f.page(r, "c", 1, 2)
			page.ResumeDigest = "resume-2"
			f.refused(store.ErrHistoryConflict, func() error {
				_, err := f.usage.CommitHistoryPage(t.Context(), r.LogicalHistoryRound, page)
				return err
			})
		})
		t.Run("slot unavailable since", func(t *testing.T) {
			f := newPagesFixture(t)
			f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 3, 1, "a1"), historyRecord("a2", 5, 1, "a2")}
			r := f.round("sweep-1", "")
			f.commit(r, f.page(r, "a", 0, 1))
			if err := f.core.InvalidateContainer(t.Context(), r.InventoryID, store.ContainerFailure{Container: f.container,
				RegistrationVersion: r.Container.Capture.RegistrationVersion, Kind: store.ContainerUnreadable}); err != nil {
				t.Fatal(err)
			}
			if err := f.core.FinishInventory(t.Context(), r.InventoryID, "partial"); err != nil {
				t.Fatal(err)
			}
			next := f.round("sweep-1", "")
			f.refused(store.ErrHistoryConflict, func() error {
				_, err := f.usage.CommitHistoryPage(t.Context(), next.LogicalHistoryRound, f.page(next, "a", 1, 2))
				return err
			})
			// A new sweep reads the member again; the counted page stays counted once.
			again := f.round("sweep-2", "sweep-1")
			f.sweepMember(again, "a", 2)
			f.finish(again)
			f.total(8)
		})
	})

	t.Run("Undated", func(t *testing.T) {
		f := newPagesFixture(t)
		f.sessions["a"] = []LogicalHistoryRecord{undatedRecord("u1", 3, 1, "u1")}
		r := f.round("sweep-1", "")
		if result := f.commit(r, f.page(r, "a", 0, 1)); result.Undated != 1 || result.New != 0 {
			t.Fatalf("undated page: %+v", result)
		}
		f.finish(r)
		f.total(0)
		if got := f.rows(`SELECT record_key,record_kind,generation,tokens_input,event_at IS NULL FROM opencode_record_state`); !slices.Equal(got, []string{"opencode:u1|undated_history|0|3|1"}) {
			t.Fatalf("undated history: %v", got)
		}
		// Among undated revisions only a strictly later one replaces what is kept.
		for i, step := range []struct {
			input   int64
			updated int
			want    string
		}{{4, 0, "3|u1"}, {5, 1, "3|u1"}, {6, 2, "6|u1-2"}} {
			f.sessions["a"] = []LogicalHistoryRecord{undatedRecord("u1", step.input, step.updated, fmt.Sprintf("u1-%d", step.updated))}
			r = f.round(fmt.Sprintf("undated-%d", i), []string{"sweep-1", "undated-0", "undated-1"}[i])
			f.commit(r, f.page(r, "a", 0, 1))
			f.finish(r)
			if got := f.rows(`SELECT tokens_input,revision_digest FROM opencode_record_state`); !slices.Equal(got, []string{step.want}) {
				t.Fatalf("undated revision at %d: %v, want %s", step.updated, got, step.want)
			}
		}
		// The record gets a date: it counts with it and leaves undated history
		// in the same transaction.
		f.sessions["a"] = []LogicalHistoryRecord{historyRecord("u1", 3, 2, "u1-dated")}
		r = f.round("sweep-2", "undated-2")
		if result := f.commit(r, f.page(r, "a", 0, 1)); result.New != 1 || result.Promoted != 1 {
			t.Fatalf("dated page: %+v", result)
		}
		f.finish(r)
		f.total(3)
		if f.count(`SELECT count(*) FROM opencode_record_state`) != 0 {
			t.Fatal("the promoted record stayed undated")
		}
		// A restored undated revision never removes the date evidence.
		f.sessions["a"] = []LogicalHistoryRecord{undatedRecord("u1", 3, 3, "u1")}
		r = f.round("sweep-3", "sweep-2")
		f.commit(r, f.page(r, "a", 0, 1))
		f.finish(r)
		f.total(3)
		if f.count(`SELECT count(*) FROM opencode_record_state`) != 0 || f.text(`SELECT event_at FROM usage_events`) == "" {
			t.Fatal("an undated revision replaced a dated record")
		}
	})

	t.Run("Project", func(t *testing.T) {
		f := newPagesFixture(t)
		f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 3, 1, "a1")}
		prior := ""
		for i, step := range []struct {
			id      string
			updated int
			want    string
			at      int
		}{
			{"p1", 5, "p1", 5},
			{"older", 4, "p1", 5},
			{"claimed", 5, "p1", 5},
			// The same project later moves the time that blocks older copies.
			{"p1", 9, "p1", 9},
			{"between", 8, "p1", 9},
			{"p2", 10, "p2", 10},
		} {
			sweep := fmt.Sprintf("sweep-%d", i+1)
			r := f.round(sweep, prior)
			page := f.page(r, "a", 0, 1)
			page.Project = &LogicalHistoryProject{ID: step.id, Label: step.id + " label", UpdatedAt: adaptertest.Clock().Add(time.Duration(step.updated) * time.Second)}
			f.commit(r, page)
			f.finish(r)
			prior = sweep
			want := step.want + "|" + step.want + " label|" + historyTime(adaptertest.Clock().Add(time.Duration(step.at)*time.Second))
			if got := f.rows(`SELECT history_project_id,history_project_label,history_project_updated_at FROM opencode_session_state`); !slices.Equal(got, []string{want}) {
				t.Fatalf("project %s at %d: %v, want %s", step.id, step.updated, got, want)
			}
		}
		f.total(3)
	})

	t.Run("NeverCompletesCurrent", func(t *testing.T) {
		f := newPagesFixture(t)
		f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 3, 1, "a1"), historyRecord("a2", 5, 1, "a2")}
		f.sessions["b"] = []LogicalHistoryRecord{historyRecord("b1", 7, 1, "b1")}
		r := f.round("sweep-1", "")
		f.commit(r, f.page(r, "a", 0, 1))
		// A current projection made A visible meanwhile, and a session of the
		// lineage that the history manifest does not name is visible as well.
		visible := r.marks["a"].Key.Stored
		f.exec(`UPDATE usage_source_files SET changed_at=0 WHERE path=?`, visible)
		elsewhere := f.mark("elsewhere", "g0").Key.Stored
		f.exec(`INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,client,source_kind,format_id,adapter_cursor,changed_at)
		  VALUES(?,?,-1,-1,'','elsewhere','opencode','db-session',?, 'current', 0)`, elsewhere, f.lineage, logicalFormat)
		// A page that only moves its position publishes nothing.
		revision := f.count(`SELECT revision FROM serving_generation`)
		cursor := f.page(r, "a", 1, 1)
		cursor.Through = "1b"
		if result := f.commit(r, cursor); result != (LogicalHistoryResult{}) {
			t.Fatalf("a position-only page: %+v", result)
		}
		if f.count(`SELECT revision FROM serving_generation`) != revision {
			t.Fatal("a position-only page advanced the serving revision")
		}
		last := f.page(r, "a", 1, 2)
		last.After = "1b"
		f.commit(r, last)
		f.sweepMember(r, "b", 1)
		f.finish(r)
		f.coverage(store.ContainerCovered, 2)
		if got := f.rows(`SELECT path,changed_at,adapter_cursor FROM usage_source_files ORDER BY path`); !slices.Equal(got, []string{
			visible + "|0|", r.marks["b"].Key.Stored + "|-2|", elsewhere + "|0|current"}) {
			t.Fatalf("history changed what is current: %v", got)
		}
		if got := f.rows(`SELECT current_status,current_generation,current_observed_at IS NULL,current_verified_at IS NULL,json_extract(head_evidence,'$.current') IS NULL FROM opencode_session_state`); !slices.Equal(got, []string{"pending|0|1|1|1", "pending|0|1|1|1"}) {
			t.Fatalf("history completed the current axis: %v", got)
		}
		members, err := f.usage.Members(t.Context(), sourceid.OpenCode, f.lineage)
		if err != nil || !members[r.marks["b"].Key.Stored].Absent || members[visible].Absent {
			t.Fatalf("members %+v, %v", members, err)
		}
		if f.count(`SELECT count(*) FROM opencode_record_state`) != 0 {
			t.Fatal("history wrote a current or retained record")
		}
	})

	t.Run("OtherClients", func(t *testing.T) {
		f := newPagesFixture(t)
		f.container = ingest.Container{Client: sourceid.Codex, Slot: "codex-fixture"}
		f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 3, 1, "a1")}
		r := f.round("sweep-1", "")
		page := f.page(r, "a", 0, 1)
		f.refused(ErrLogicalWrite, func() error {
			_, err := f.usage.CommitHistoryPage(t.Context(), r.LogicalHistoryRound, page)
			return err
		})
		f.refused(ErrLogicalWrite, func() error {
			return f.usage.ConfirmHistoryMember(t.Context(), r.LogicalHistoryRound, f.confirmation(r, "a", false))
		})
		if _, err := f.usage.FinishHistorySweep(t.Context(), r.LogicalRound); !errors.Is(err, ErrLogicalWrite) {
			t.Fatalf("history finished another client: %v", err)
		}
		// The whole-member entry keeps serving it, and its replaced database
		// still gets a lineage of its own.
		mark := r.marks["a"]
		write := &LogicalMemberWrite{Mark: mark, FormatID: "codex-db", FormatRevision: 1, Cursor: "c", Session: "a",
			Records: []LogicalRecord{{Key: "codex:a1", NativeID: "a1", Revision: "1", EventID: "a1", Model: "m", At: adaptertest.Clock(), Tokens: map[string]int64{"input_tokens": 3}}},
			Present: []string{"codex:a1"}}
		r.LogicalRound.Snapshot = &logicalSnapshot{logicalDatabase: &logicalDatabase{}}
		if _, err := f.usage.CommitMembers(t.Context(), r.LogicalRound, true, []LogicalMemberCommit{{Prepared: ingest.Prepared{Mark: mark, VerifiedToken: mark.CapturedToken}, Write: write}}); err != nil {
			t.Fatal(err)
		}
		if _, held, err := f.usage.Complete(t.Context(), r.LogicalRound); err != nil || held {
			t.Fatalf("complete: %t, %v", held, err)
		}
		if err := f.core.FinishInventory(t.Context(), r.InventoryID, "complete"); err != nil {
			t.Fatal(err)
		}
		f.total(3)
		f.lineage = "replacement"
		f.sessions["a"] = []LogicalHistoryRecord{historyRecord("a1", 3, 1, "a1")}
		next := f.round("unused", "")
		if next.Container.Capture.State != ingest.FirstAdmission {
			t.Fatalf("capture %+v", next.Container.Capture)
		}
		mark = next.marks["a"]
		write.Mark, write.Records[0].Key, write.Present = mark, "codex:b1", []string{"codex:b1"}
		write.Records[0].NativeID, write.Records[0].EventID = "b1", "b1"
		next.LogicalRound.Snapshot = &logicalSnapshot{logicalDatabase: &logicalDatabase{}}
		if _, err := f.usage.CommitMembers(t.Context(), next.LogicalRound, true, []LogicalMemberCommit{{Prepared: ingest.Prepared{Mark: mark, VerifiedToken: mark.CapturedToken}, Write: write}}); err != nil {
			t.Fatal(err)
		}
		registration, err := f.core.ReadContainerRegistration(t.Context(), f.container)
		if err != nil || registration.Lineage != "replacement" || len(registration.History) != 2 {
			t.Fatalf("registration %+v, %v", registration, err)
		}
		f.total(6)
	})
}

var errSynthetic = errors.New("synthetic crash")
