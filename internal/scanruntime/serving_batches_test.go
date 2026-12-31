package scanruntime

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// batchRounds runs whole rounds over one home and state root. Each round is a
// day later, so that a serving round never finds the day already published.
type batchRounds struct {
	t          *testing.T
	home, root string
	now        time.Time
	databases  []*databaseSource
	companions *companionSource
	core       *store.Store
	sessions   *store.Store
}

func newBatchRounds(t *testing.T) *batchRounds {
	t.Helper()
	return openBatchRounds(t, t.TempDir())
}

func openBatchRounds(t *testing.T, home string) *batchRounds {
	t.Helper()
	f := &batchRounds{t: t, home: home, now: time.Date(2026, time.October, 20, 12, 0, 0, 0, time.Local)}
	root, _, err := prepareStateRoot(filepath.Join(f.home, ".agentdeck"))
	if err != nil {
		t.Fatal(err)
	}
	f.root = root
	f.core, f.sessions = changeStores(t, root)
	return f
}

// budgeted repeats a read that ran out of its fixed 200 ms, which only says
// that the machine is loaded. Every other answer is the caller's to judge.
func budgeted[T any](read func() (T, error)) (value T, err error) {
	for range 50 {
		if value, err = read(); !errors.Is(err, context.DeadlineExceeded) {
			break
		}
	}
	return value, err
}

// run executes one round to its end. It is served in batches with serving.
func (f *batchRounds) run(ctx context.Context, serving bool, configure ...func(*round)) *round {
	f.t.Helper()
	f.now = f.now.AddDate(0, 0, 1)
	now := f.now
	r := newRound(f.home)
	r.serving, r.registry, r.databases, r.companions = serving, batchRegistry(), f.databases, f.companions
	r.cacheNow = func() time.Time { return now }
	for _, apply := range configure {
		apply(r)
	}
	r.execute(ctx, f.root, false)
	return r
}

func (f *batchRounds) complete(serving bool, configure ...func(*round)) *round {
	f.t.Helper()
	r := f.run(f.t.Context(), serving, configure...)
	if result := r.snapshot(); result.ErrorFor(ScopeBoth) != nil || result.Usage.State != "completed" || result.Session.State != "completed" {
		f.t.Fatalf("round failed: %+v", result)
	}
	return r
}

// file writes a source with one counted record, last changed on the day that
// the next round serves, or long before it.
func (f *batchRounds) file(name string, tokens int, today bool) string {
	f.t.Helper()
	at := f.now.AddDate(0, 0, 1)
	path := writeServingSource(f.t, f.home, name, at, tokens)
	f.touch(path, today)
	return path
}

func (f *batchRounds) touch(path string, today bool) {
	f.t.Helper()
	at := f.now.AddDate(0, 0, 1)
	if !today {
		at = at.AddDate(-1, 0, 0)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		f.t.Fatal(err)
	}
}

func count(t *testing.T, db *sql.DB, query string, args ...any) int64 {
	t.Helper()
	var n sql.NullInt64
	if err := db.QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(query, err)
	}
	return n.Int64
}

func (f *batchRounds) input() int64 {
	return count(f.t, f.core.DB, `SELECT sum(input_tokens) FROM usage_events`)
}

func (f *batchRounds) coverage(db *store.Store) string {
	f.t.Helper()
	coverage, err := db.ReadSourceCoverage(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	return coverage.State
}

func (f *batchRounds) published() desktop.ServingSnapshot {
	f.t.Helper()
	snapshot, err := budgeted(func() (desktop.ServingSnapshot, error) {
		return (desktop.Service{StateRoot: f.root, Home: f.home, Now: func() time.Time { return f.now }}).ReadServingSnapshot(f.t.Context())
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return snapshot
}

// bothPaths runs a case on the ordinary and on the batched path.
func bothPaths(t *testing.T, run func(t *testing.T, serving bool)) {
	t.Helper()
	for _, serving := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary", true: "batched"}[serving], func(t *testing.T) { run(t, serving) })
	}
}

const (
	memberFormat = "claude-db-fixture"
	pagedFormat  = "opencode-db-fixture"
	batchSlot    = "fixture"
)

func batchRegistry() *ingest.Registry {
	formats := ingest.DefaultRegistry().Formats()
	for _, format := range []ingest.Format{
		{ID: memberFormat, Client: sourceid.Claude, Domains: []ingest.Domain{ingest.DomainUsage, ingest.DomainSession}},
		{ID: pagedFormat, Client: sourceid.OpenCode, Domains: []ingest.Domain{ingest.DomainUsage}},
	} {
		format.Kind, format.FullOnChange = sourceid.DBSession, true
		format.Revisions = map[ingest.Domain]ingest.Revision{}
		for _, domain := range format.Domains {
			format.Revisions[domain] = ingest.Revision{Current: 1, CompatibleSince: 1}
		}
		format.UsageFamily = func(ingest.FactIdentity) ingest.RecordFamily {
			return ingest.RecordFamily{Name: "fixture-record", Stability: ingest.StableKey}
		}
		formats = append(formats, format)
	}
	return ingest.MustRegistry(formats...)
}

// batchDatabase is a synthetic client database whose sessions hold token
// counts. A whole-member capture freezes them; pages read them live, within
// the bounds that a sweep froze.
type batchDatabase struct {
	t                    *testing.T
	client               sourceid.Client
	object               string
	sessions             map[string][]int64
	err                  error // the next capture fails
	generation, sweeps   int
	open                 int
	captured, listed     map[string][]int64 // the last capture, and that of the list
	reads, heads, pages  []string
	lists, renewals      int
	deferList, listReady bool
	keepList             bool     // the staged list survives a renewal
	pageRows             int      // most rows of a page, 2 if zero
	restored             bool     // heads report a database restored from a backup
	staged               []string // the paged list, kept until it is dropped
	// at is called at the named point with the call's context.
	at func(ctx context.Context, point, session string) error
}

func (d *batchDatabase) point(ctx context.Context, name, session string) error {
	if d.at != nil {
		if err := d.at(ctx, name, session); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (d *batchDatabase) paged() bool { return d.client == sourceid.OpenCode }

func newBatchDatabase(t *testing.T, client sourceid.Client) (*batchDatabase, *databaseSource) {
	d := &batchDatabase{t: t, client: client, object: "object-1", sessions: map[string][]int64{}}
	source := &databaseSource{container: ingest.Container{Client: client, Slot: batchSlot}, adapter: d, grown: func(context.Context, ingest.ContainerCapture) (bool, error) {
		if d.paged() {
			return !maps.EqualFunc(d.listed, d.sessions, slices.Equal), nil
		}
		return !maps.EqualFunc(d.captured, d.sessions, slices.Equal), nil
	}}
	if d.paged() {
		source.pages = d
	} else {
		source.usageWrite, source.sessionWrite = d.usageWrite, d.sessionWrite
	}
	return d, source
}

type batchSnapshot struct {
	*batchDatabase
	object, generation string
	sessions           map[string][]int64
	names              []string
}

func (d *batchDatabase) Capture(ctx context.Context, container ingest.Container, committed ingest.CommittedRegistration) (ingest.LogicalSnapshot, ingest.ContainerCapture, error) {
	if err := d.point(ctx, "capture", ""); err != nil {
		return nil, ingest.ContainerCapture{}, err
	}
	if d.err != nil {
		return nil, ingest.ContainerCapture{}, d.err
	}
	if d.deferList && !d.listReady {
		return nil, ingest.ContainerCapture{}, errDatabaseListPending
	}
	d.generation++
	d.captured = maps.Clone(d.sessions)
	snapshot := &batchSnapshot{batchDatabase: d, object: d.object, generation: fmt.Sprintf("g%d", d.generation), sessions: d.captured}
	snapshot.names = slices.Sorted(maps.Keys(d.sessions))
	format := memberFormat
	if d.paged() {
		format = pagedFormat
		if d.staged == nil {
			d.sweeps++
			d.listed = d.captured
			d.staged = append([]string{}, snapshot.names...)
		}
		snapshot.names = d.staged
	}
	state, lineage := ingest.FirstAdmission, "lineage"
	switch {
	case committed.Lineage == lineage:
		state = ingest.KnownLineage
	case len(snapshot.names) == 0:
		state, lineage = ingest.ObservedEmpty, ""
	}
	d.open++
	return snapshot, ingest.ContainerCapture{Client: d.client, ContainerKey: container.Slot, FormatID: format, FormatRevision: 1,
		Generation: snapshot.generation, ProjectionDigest: "projection", State: state, Lineage: lineage, RegistrationVersion: committed.Version,
		ObjectProof: []byte(d.object), AdapterProof: []byte("adapter")}, nil
}

func (s *batchSnapshot) Enumerate(ctx context.Context, domain ingest.Domain, visit func(ingest.LogicalMark) error) (ingest.DomainManifest, error) {
	var marks []ingest.LogicalMark
	for _, name := range s.names {
		key, err := sourceid.LogicalKey(s.client, sourceid.DBSession, "lineage", name)
		if err != nil {
			return ingest.DomainManifest{}, err
		}
		token := fmt.Sprint("t", s.sessions[name])
		if s.paged() {
			token = fmt.Sprintf("sweep-%d/%s", s.sweeps, name)
		}
		mark := ingest.LogicalMark{Key: key, Domain: domain, Lineage: "lineage", Generation: s.generation, CapturedToken: token}
		if err := visit(mark); err != nil {
			return ingest.DomainManifest{}, err
		}
		marks = append(marks, mark)
	}
	return ingest.NewDomainManifest(domain, marks), s.point(ctx, "enumerate", "")
}

func markSession(mark ingest.LogicalMark) string {
	return mark.Key.Stored[strings.LastIndex(mark.Key.Stored, ":")+1:]
}

func (s *batchSnapshot) Read(ctx context.Context, mark ingest.LogicalMark, _ ingest.Cursor) (ingest.Prepared, error) {
	s.reads = append(s.reads, markSession(mark))
	return ingest.Prepared{Mark: mark, VerifiedToken: mark.CapturedToken}, s.point(ctx, "read", markSession(mark))
}

func (s *batchSnapshot) Revalidate(ctx context.Context, mark ingest.LogicalMark, _ ingest.Prepared) error {
	return s.point(ctx, "member", markSession(mark))
}

func (s *batchSnapshot) RevalidateContainer(ctx context.Context, _ ingest.ContainerCapture, _ ingest.DomainManifest) error {
	if err := s.point(ctx, "container", ""); err != nil {
		return err
	}
	if s.batchDatabase.object != s.object {
		return ingest.ErrSourceChanged
	}
	return nil
}

func (s *batchSnapshot) Close() error {
	s.open--
	return nil
}

func (d *batchDatabase) records(name string, from, to int) []usage.LogicalRecord {
	records := []usage.LogicalRecord{}
	for i := from; i < to; i++ {
		id := fmt.Sprintf("%s-%d", name, i)
		records = append(records, usage.LogicalRecord{Key: string(d.client) + ":" + id, NativeID: id, Revision: "r1", EventID: id, Model: "fixture-model",
			At: time.Date(2026, time.October, 1, 0, 0, i, 0, time.UTC), Tokens: map[string]int64{"input_tokens": d.sessions[name][i]}})
	}
	return records
}

func (d *batchDatabase) usageWrite(prepared ingest.Prepared, committed *usage.LogicalMember) (*usage.LogicalMemberWrite, error) {
	if committed != nil && !committed.Absent && committed.Cursor == prepared.Mark.CapturedToken {
		return nil, nil
	}
	name := markSession(prepared.Mark)
	write := &usage.LogicalMemberWrite{Mark: prepared.Mark, FormatID: memberFormat, FormatRevision: 1, Cursor: prepared.Mark.CapturedToken, Session: name,
		Present: []string{}, Records: (&batchDatabase{client: d.client, sessions: d.captured}).records(name, 0, len(d.captured[name]))}
	for _, record := range write.Records {
		write.Present = append(write.Present, record.Key)
	}
	return write, nil
}

func (d *batchDatabase) sessionWrite(prepared ingest.Prepared, committed *store.SessionLogicalCursor) (*session.LogicalSessionWrite, error) {
	if committed != nil && committed.AdapterCursor == prepared.Mark.CapturedToken {
		return nil, nil
	}
	name, at := markSession(prepared.Mark), "2026-10-01T00:00:00Z"
	return &session.LogicalSessionWrite{Mark: prepared.Mark, FormatID: memberFormat, FormatRevision: 1, Cursor: prepared.Mark.CapturedToken, Results: []session.Result{{
		Metadata:  session.Metadata{Client: string(d.client), SessionID: name, FirstAt: at, LastAt: at},
		Documents: []session.Document{{Client: string(d.client), SessionID: name, Kind: "user_prompt", Text: "prompt of " + name, EventAt: at}},
	}}}, nil
}

func (d *batchDatabase) List(ctx context.Context) error {
	d.lists++
	if err := d.point(ctx, "list", ""); err != nil {
		return err
	}
	d.staged, d.listReady = nil, true
	return nil
}

func (d *batchDatabase) Renew() {
	d.renewals++
	if !d.keepList {
		d.staged, d.listReady = nil, false
	}
}

func (d *batchDatabase) Sweep(ingest.ContainerCapture) string {
	return fmt.Sprintf("sweep-%d", d.sweeps)
}

func (d *batchDatabase) Head(ctx context.Context, mark ingest.LogicalMark) (historyHead, error) {
	name := markSession(mark)
	d.heads = append(d.heads, name)
	if err := d.point(ctx, "head", name); err != nil {
		return historyHead{}, err
	}
	return historyHead{Digest: fmt.Sprint(name, d.sessions[name]), Upper: strconv.Itoa(len(d.sessions[name])), Resume: "resume", Restored: d.restored}, nil
}

func (d *batchDatabase) Page(ctx context.Context, mark ingest.LogicalMark, after, upper string, rows int) (usage.LogicalHistoryPage, error) {
	name := markSession(mark)
	from, _ := strconv.Atoi(after)
	d.pages = append(d.pages, fmt.Sprintf("%s@%d", name, from))
	if err := d.point(ctx, "page", fmt.Sprintf("%s/%d", name, rows)); err != nil {
		return usage.LogicalHistoryPage{}, err
	}
	if upper == "" {
		upper = strconv.Itoa(len(d.sessions[name]))
	}
	end, _ := strconv.Atoi(upper)
	to := min(from+min(rows, cmp.Or(d.pageRows, 2)), end)
	page := usage.LogicalHistoryPage{FormatID: pagedFormat, FormatRevision: 1, Session: name, ResumeDigest: "resume", After: after, Upper: upper,
		Through: strconv.Itoa(to), Done: to == end}
	if page.Done {
		page.VerifiedToken = mark.CapturedToken
	}
	for i, record := range d.records(name, from, to) {
		input := d.sessions[name][from+i]
		record.Revision = ""
		page.Records = append(page.Records, usage.LogicalHistoryRecord{LogicalRecord: record, Provider: "fixture-provider", Native: usage.NativeTokens{Input: &input},
			Source: usage.LogicalSourceRevision{UpdatedAt: record.At, Digest: "r1"}})
	}
	return page, nil
}

func values(n int, value int64) []int64 { return slices.Repeat([]int64{value}, n) }

// Whole members commit in batches. Both domains share one read of a member,
// and only a complete enumeration settles an absence.
func TestDatabaseMembersShareOneRead(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f := newBatchRounds(t)
		d, source := newBatchDatabase(t, sourceid.Claude)
		f.databases = []*databaseSource{source}
		f.file("file", 1000, true)
		const members = servingBatchSize + 6
		for i := range members {
			d.sessions[fmt.Sprintf("m%02d", i)] = []int64{1, 2}
		}
		r := f.complete(serving)
		if len(d.reads) != members || f.input() != 1000+3*members || r.databaseOutcome.More {
			t.Fatalf("reads %d input %d outcome %+v", len(d.reads), f.input(), r.databaseOutcome)
		}
		if f.coverage(f.core) != "complete" || f.coverage(f.sessions) != "complete" {
			t.Fatalf("coverage %s/%s", f.coverage(f.core), f.coverage(f.sessions))
		}
		documents := `SELECT count(*) FROM session_documents WHERE text LIKE 'prompt of m%'`
		if got := count(t, f.sessions.DB, documents); got != members {
			t.Fatalf("documents %d", got)
		}

		// Unchanged members only confirm their coverage. A failed enumeration
		// proves no absence; the complete one after it does, and hides the
		// member without taking back what it counted.
		delete(d.sessions, "m00")
		d.at = func(_ context.Context, point, _ string) error {
			if point == "enumerate" {
				return errors.New("enumeration broke off")
			}
			return nil
		}
		hidden := `SELECT count(*) FROM usage_source_files WHERE source_kind='db-session' AND changed_at<0`
		f.complete(serving)
		if count(t, f.core.DB, hidden) != 0 || count(t, f.sessions.DB, documents) != members || f.coverage(f.core) != "partial" || f.coverage(f.sessions) != "partial" {
			t.Fatal("an incomplete enumeration settled an absence or completed coverage")
		}
		d.at = nil
		f.complete(serving)
		if count(t, f.core.DB, hidden) != 1 || count(t, f.sessions.DB, documents) != members-1 || f.input() != 1000+3*members || f.coverage(f.core) != "complete" {
			t.Fatalf("absence: input %d coverage %s", f.input(), f.coverage(f.core))
		}
	})
}

// One changed member does not hold back the batch, and says nothing about
// the container or an absence.
func TestDatabaseMemberFailureKeepsOthers(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f := newBatchRounds(t)
		d, source := newBatchDatabase(t, sourceid.Claude)
		f.databases = []*databaseSource{source}
		d.sessions = map[string][]int64{"a": {1}, "b": {10}, "c": {100}}
		d.at = func(_ context.Context, point, name string) error {
			if point == "member" && name == "b" {
				return ingest.ErrSourceChanged
			}
			return nil
		}
		r := f.complete(serving)
		if f.input() != 101 || f.coverage(f.core) != "partial" || !r.databaseOutcome.More {
			t.Fatalf("input %d coverage %s outcome %+v", f.input(), f.coverage(f.core), r.databaseOutcome)
		}
		d.at = nil
		f.complete(serving)
		if f.input() != 111 || f.coverage(f.core) != "complete" || f.coverage(f.sessions) != "complete" {
			t.Fatalf("input %d coverage %s", f.input(), f.coverage(f.core))
		}
	})
}

// Every usage member commits, but one session member does not. The container
// is complete in neither domain, and the absence it would settle stays open.
func TestDatabaseSessionFailureKeepsTheContainerOpen(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f := newBatchRounds(t)
		d, source := newBatchDatabase(t, sourceid.Claude)
		f.databases = []*databaseSource{source}
		d.sessions = map[string][]int64{"a": {1}, "b": {10}, "gone": {100}}
		f.complete(serving)
		before, write := f.slot(), source.sessionWrite
		d.sessions = map[string][]int64{"a": {1, 2}, "b": {10, 20}}
		source.sessionWrite = func(prepared ingest.Prepared, committed *store.SessionLogicalCursor) (*session.LogicalSessionWrite, error) {
			if markSession(prepared.Mark) == "b" {
				return nil, errors.New("unreadable document")
			}
			return write(prepared, committed)
		}
		absent := func() int64 {
			return count(t, f.core.DB, `SELECT count(*) FROM usage_source_files WHERE changed_at<0`)
		}
		r := f.complete(serving)
		if f.input() != 133 || absent() != 0 || f.slot().coverage != before.coverage || !r.databaseOutcome.More {
			t.Fatalf("input %d absent %d slot %+v, was %+v, outcome %+v", f.input(), absent(), f.slot(), before, r.databaseOutcome)
		}
		if f.coverage(f.core) != "partial" || f.coverage(f.sessions) != "partial" {
			t.Fatalf("coverage %s/%s", f.coverage(f.core), f.coverage(f.sessions))
		}
		source.sessionWrite = write
		f.complete(serving)
		if f.input() != 133 || absent() != 1 || f.coverage(f.core) != "complete" || f.coverage(f.sessions) != "complete" {
			t.Fatalf("recovery: input %d absent %d coverage %s/%s", f.input(), absent(), f.coverage(f.core), f.coverage(f.sessions))
		}
	})
}

type registeredSlot struct {
	version, members                      int64
	availability, inventory, coverage, at string
}

func (f *batchRounds) slot() (slot registeredSlot) {
	f.t.Helper()
	err := f.core.DB.QueryRowContext(f.t.Context(), `SELECT version,coverage_members,availability,inventory_id,coverage_inventory_id,observed_at FROM logical_container_registrations`).
		Scan(&slot.version, &slot.members, &slot.availability, &slot.inventory, &slot.coverage, &slot.at)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		f.t.Fatal(err)
	}
	return slot
}

// The container changes between a complete enumeration without members and the
// commit. Neither the absences nor an empty coverage may commit. The next
// round takes the readable container as it is.
func TestDatabaseEmptyCandidateNeedsItsContainer(t *testing.T) {
	for _, client := range []sourceid.Client{sourceid.Claude, sourceid.OpenCode} {
		for _, change := range []string{"replaced", "view lost"} {
			for _, known := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/%s/known=%t", client, change, known), func(t *testing.T) {
					bothPaths(t, func(t *testing.T, serving bool) {
						f := newBatchRounds(t)
						d, source := newBatchDatabase(t, client)
						f.databases = []*databaseSource{source}
						if known {
							d.sessions["a"] = []int64{7}
							f.complete(serving)
							if f.coverage(f.core) != "complete" || f.input() != 7 {
								t.Fatalf("seed coverage %s input %d", f.coverage(f.core), f.input())
							}
						}
						// History pages keep their members hidden until the current
						// axis shows them.
						const hiddenMembers = `SELECT count(*) FROM usage_source_files WHERE changed_at<0`
						before, hiddenBefore := f.slot(), count(t, f.core.DB, hiddenMembers)
						d.sessions, d.staged = map[string][]int64{}, nil
						lost := false
						d.at = func(_ context.Context, point, _ string) error {
							switch {
							case point == "enumerate" && change == "replaced":
								d.object = "object-2"
							case point == "container" && change == "view lost":
								lost = true
								return ingest.ErrSourceChanged
							}
							return nil
						}
						r := f.complete(serving)
						if change == "view lost" && !lost {
							t.Fatal("the container was not checked again")
						}
						if after := f.slot(); after != before {
							t.Fatalf("a rejected candidate changed the registration: %+v, was %+v", after, before)
						}
						if hidden := count(t, f.core.DB, hiddenMembers); hidden != hiddenBefore || f.coverage(f.core) != "partial" || !r.databaseOutcome.More {
							t.Fatalf("hidden %d coverage %s outcome %+v", hidden, f.coverage(f.core), r.databaseOutcome)
						}
						d.at, d.staged = nil, nil
						f.complete(serving)
						if after := f.slot(); after.availability != "available" || after.members != 0 || after.coverage == before.coverage || f.coverage(f.core) != "complete" {
							t.Fatalf("the replacement was not admitted: %+v coverage %s", after, f.coverage(f.core))
						}
						if known && f.input() != 7 {
							t.Fatalf("counted usage was withdrawn: %d", f.input())
						}
					})
				})
			}
		}
	}
}

// Another writer moved the registration after this round read it.
func TestDatabaseRefusesAMovedRegistration(t *testing.T) {
	for _, client := range []sourceid.Client{sourceid.Claude, sourceid.OpenCode} {
		t.Run(string(client), func(t *testing.T) {
			bothPaths(t, func(t *testing.T, serving bool) {
				f := newBatchRounds(t)
				d, source := newBatchDatabase(t, client)
				f.databases = []*databaseSource{source}
				d.sessions["a"] = []int64{7}
				f.complete(serving)
				before := f.slot()
				d.sessions["a"], d.staged = []int64{7, 8}, nil
				d.at = func(_ context.Context, point, _ string) error {
					if point == "enumerate" {
						_, err := f.core.DB.Exec(`UPDATE logical_container_registrations SET version=version+1`)
						d.at = nil
						return err
					}
					return nil
				}
				f.complete(serving)
				before.version++
				if after := f.slot(); after != before || f.input() != 7 || f.coverage(f.core) != "partial" {
					t.Fatalf("stale registration committed: %+v, was %+v, input %d", after, before, f.input())
				}
				d.staged = nil
				f.complete(serving)
				if f.input() != 15 || f.coverage(f.core) != "complete" {
					t.Fatalf("input %d coverage %s", f.input(), f.coverage(f.core))
				}
			})
		})
	}
}

// The members committed, but the container changed before the round could
// complete it. What was counted stays, and so does the last complete
// observation; nothing is published as complete.
func TestDatabaseKeepsHistoryWhenTheCloseConflicts(t *testing.T) {
	for _, client := range []sourceid.Client{sourceid.Claude, sourceid.OpenCode} {
		t.Run(string(client), func(t *testing.T) {
			bothPaths(t, func(t *testing.T, serving bool) {
				f := newBatchRounds(t)
				d, source := newBatchDatabase(t, client)
				f.databases = []*databaseSource{source}
				f.file("file", 1000, true)
				d.sessions = map[string][]int64{"a": {1}, "gone": {2}}
				f.complete(serving)
				before, first := f.slot(), f.published()
				absent := func() int64 {
					return count(t, f.core.DB, `SELECT count(*) FROM usage_source_files WHERE changed_at<0 AND client='claude'`)
				}
				if before.availability != "available" || first.Header.UsageCoverage.State != "complete" {
					t.Fatalf("seed %+v %+v", before, first.Header.UsageCoverage)
				}
				delete(d.sessions, "gone")
				d.sessions["a"], d.sessions["b"], d.staged = []int64{1, 10}, []int64{100}, nil
				committed := func() int64 {
					return count(t, f.core.DB, `SELECT count(*) FROM source_domain_checkpoints c JOIN domain_coverage_heads h USING(inventory_id) WHERE c.container_slot<>'' AND c.committed_token=c.captured_token`)
				}
				d.at = func(_ context.Context, point, _ string) error {
					if point == "container" && committed() == 2 {
						return ingest.ErrSourceChanged
					}
					return nil
				}
				f.complete(serving)
				after := f.slot()
				if f.input() != 1113 || after.coverage != before.coverage || after.at != before.at {
					t.Fatalf("input %d slot %+v, was %+v", f.input(), after, before)
				}
				if absent() != 0 || f.coverage(f.core) != "partial" {
					t.Fatalf("absent %d coverage %s", absent(), f.coverage(f.core))
				}
				if last := f.published(); last.Header.UsageCoverage.State == "complete" && last.Header.PublicationID != first.Header.PublicationID {
					t.Fatalf("the conflict was published as complete: %+v", last.Header)
				}
				d.at, d.staged = nil, nil
				f.complete(serving)
				if f.input() != 1113 || f.coverage(f.core) != "complete" || f.slot().coverage == before.coverage {
					t.Fatalf("input %d coverage %s", f.input(), f.coverage(f.core))
				}
			})
		})
	}
}

// A member whose amount moved without proof of which one is newer keeps what
// it counted. Only its own coverage stays open: the other members commit, the
// absence settles, and no round is asked for until the member changes again.
func TestDatabaseUnresolvedMemberStaysOpen(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f := newBatchRounds(t)
		d, source := newBatchDatabase(t, sourceid.Claude)
		f.databases = []*databaseSource{source}
		d.sessions = map[string][]int64{"a": {7}, "gone": {2}}
		f.complete(serving)
		before := f.slot()
		d.sessions = map[string][]int64{"a": {5}, "b": {100}}
		for range 2 {
			r := f.complete(serving)
			if f.input() != 109 || f.coverage(f.core) != "partial" || f.coverage(f.sessions) != "complete" || r.databaseOutcome.More {
				t.Fatalf("input %d coverage %s/%s outcome %+v", f.input(), f.coverage(f.core), f.coverage(f.sessions), r.databaseOutcome)
			}
			if absent := count(t, f.core.DB, `SELECT count(*) FROM usage_source_files WHERE changed_at<0`); absent != 1 || f.slot().coverage != before.coverage {
				t.Fatalf("absent %d slot %+v, was %+v", absent, f.slot(), before)
			}
		}
		d.sessions["a"] = []int64{7}
		f.complete(serving)
		if f.input() != 109 || f.coverage(f.core) != "complete" {
			t.Fatalf("resolved: input %d coverage %s", f.input(), f.coverage(f.core))
		}
	})
}

// A commit after the capture leaves the captured view valid. The round commits
// up to its captured bound and asks for another round for the rest.
func TestDatabaseLaterCommitsWaitForTheNextRound(t *testing.T) {
	for _, client := range []sourceid.Client{sourceid.Claude, sourceid.OpenCode} {
		t.Run(string(client), func(t *testing.T) {
			bothPaths(t, func(t *testing.T, serving bool) {
				f := newBatchRounds(t)
				d, source := newBatchDatabase(t, client)
				f.databases = []*databaseSource{source}
				d.sessions["a"] = []int64{1, 2, 4}
				d.at = func(_ context.Context, point, name string) error {
					// The upper bound of a paged member is its first head.
					if point == "read" || point == "page" && name != "" {
						d.at = nil
						d.sessions = map[string][]int64{"a": {1, 2, 4, 8}, "new": {16}}
					}
					return nil
				}
				r := f.complete(serving)
				if f.input() != 7 || !r.databaseOutcome.More {
					t.Fatalf("input %d outcome %+v", f.input(), r.databaseOutcome)
				}
				d.staged = nil
				r = f.complete(serving)
				if f.input() != 31 || r.databaseOutcome.More || f.coverage(f.core) != "complete" {
					t.Fatalf("next round: input %d outcome %+v coverage %s", f.input(), r.databaseOutcome, f.coverage(f.core))
				}
			})
		})
	}
}

// Missing, unreadable and unproven containers end the slot's availability and
// nothing else. A slot that never existed is no source at all.
func TestDatabaseUnobservedContainerKeepsFilesAndHistory(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f := newBatchRounds(t)
		d, source := newBatchDatabase(t, sourceid.OpenCode)
		f.databases = []*databaseSource{source}
		f.file("file", 1000, true)
		d.err = fs.ErrNotExist
		f.complete(serving)
		if f.coverage(f.core) != "complete" || f.slot() != (registeredSlot{}) {
			t.Fatalf("a missing database left coverage %s slot %+v", f.coverage(f.core), f.slot())
		}
		d.err, d.sessions["a"] = nil, []int64{1}
		f.complete(serving)
		seen := f.slot()
		for want, err := range map[string]error{"missing": fs.ErrNotExist, "unreadable": errors.New("not a database"), "unproven": store.ErrContainerEvidence} {
			d.err = err
			f.complete(serving)
			if slot := f.slot(); slot.availability != want || slot.at != seen.at || slot.coverage != seen.coverage {
				t.Fatalf("%s: slot %+v, was %+v", want, slot, seen)
			}
			if f.coverage(f.core) != "partial" || f.coverage(f.sessions) != "complete" || f.input() != 1001 {
				t.Fatalf("%s: coverage %s/%s input %d", want, f.coverage(f.core), f.coverage(f.sessions), f.input())
			}
		}
		d.err, d.staged = nil, nil
		f.complete(serving)
		if f.slot().availability != "available" || f.coverage(f.core) != "complete" || f.input() != 1001 {
			t.Fatalf("recovered slot %+v input %d", f.slot(), f.input())
		}
	})
}

// Every database call carries the round's cancellation, and the round that was
// cancelled inside it closes its snapshot.
func TestDatabaseCallsAreCancelable(t *testing.T) {
	for client, points := range map[sourceid.Client][]string{
		sourceid.Claude:   {"capture", "enumerate", "read", "member", "container"},
		sourceid.OpenCode: {"capture", "enumerate", "head", "page", "container", "list", "projection"},
	} {
		for _, blocked := range points {
			t.Run(string(client)+"/"+blocked, func(t *testing.T) {
				bothPaths(t, func(t *testing.T, serving bool) {
					f := newBatchRounds(t)
					d, source := newBatchDatabase(t, client)
					f.databases = []*databaseSource{source}
					d.sessions["a"], d.deferList = []int64{1}, blocked == "list"
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					entered := false
					current := &batchCurrent{}
					if blocked == "projection" {
						current.pending = []string{"a"}
						source.current = current
					}
					d.at = func(ctx context.Context, point, _ string) error {
						if point != blocked {
							return nil
						}
						entered = true
						cancel()
						if ctx.Err() == nil {
							t.Errorf("the call at %s does not carry the round's cancellation", point)
						}
						return context.Canceled
					}
					current.read = func(ctx context.Context, name string) error { return d.at(ctx, "projection", name) }
					result := f.run(ctx, serving).snapshot()
					if !entered || result.Usage.State == "completed" || result.Usage.ErrorCode != "cancelled" {
						t.Fatalf("entered %t result %+v", entered, result.Usage)
					}
					if d.open != 0 {
						t.Fatalf("%d snapshots left open", d.open)
					}
					// The projection follows the first history page of its lineage.
					if counted := f.input(); counted != 0 && blocked != "projection" || len(current.done) != 0 {
						t.Fatalf("a cancelled round counted %d and finalized %v", counted, current.done)
					}
					d.at, current.read = nil, nil
					f.complete(serving)
					if d.deferList {
						f.complete(serving)
					}
					if f.input() != 1 || f.coverage(f.core) != "complete" {
						t.Fatalf("recovery: input %d coverage %s", f.input(), f.coverage(f.core))
					}
				})
			})
		}
	}
}

// batchClock is a clock that only the paged database's calls move.
type batchClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *batchClock) read() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *batchClock) advance(by time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(by)
}

// batchCurrent is a stand-in for the current axis. A member stays pending
// until a commit.
type batchCurrent struct {
	pending  []string
	attempts map[string]int
	done     []string
	read     func(ctx context.Context, member string) error
}

func (c *batchCurrent) Pending(context.Context, usage.LogicalRound) ([]string, error) {
	return slices.Clone(c.pending), nil
}

func (c *batchCurrent) Read(ctx context.Context, _ usage.LogicalRound, member string) (func(context.Context) error, error) {
	if c.attempts == nil {
		c.attempts = map[string]int{}
	}
	c.attempts[member]++
	if c.read != nil {
		if err := c.read(ctx, member); err != nil {
			return nil, err
		}
	}
	return func(context.Context) error {
		c.done = append(c.done, member)
		c.pending = slices.DeleteFunc(c.pending, func(name string) bool { return name == member })
		return nil
	}, nil
}

// slicedRounds is a paged database whose every read takes four seconds.
func slicedRounds(t *testing.T) (*batchRounds, *batchDatabase, *batchCurrent, *batchClock) {
	return slicedRoundsAt(t, t.TempDir())
}

func slicedRoundsAt(t *testing.T, home string) (*batchRounds, *batchDatabase, *batchCurrent, *batchClock) {
	f := openBatchRounds(t, home)
	d, source := newBatchDatabase(t, sourceid.OpenCode)
	clock := &batchClock{now: time.Date(2026, time.October, 20, 0, 0, 0, 0, time.UTC)}
	current := &batchCurrent{}
	source.current, source.schedule.now = current, clock.read
	d.at = func(_ context.Context, point, _ string) error {
		if point == "page" || point == "head" {
			clock.advance(4 * time.Second)
		}
		return nil
	}
	f.databases = []*databaseSource{source}
	return f, d, current, clock
}

func waitingRound(r *round) { r.waiting = func() bool { return true } }

// A slice ends after ten seconds only for something that waits: a request, a
// longer file, or a new one. Without either it runs until the work is done.
func TestDatabaseSliceYieldsToWhatWaits(t *testing.T) {
	for _, tc := range []struct{ name, yields string }{{"nothing waits", ""}, {"request", "waiting"}, {"app request", "waiting"}, {"append", "sources"}, {"new file", "sources"}} {
		t.Run(tc.name, func(t *testing.T) {
			bothPaths(t, func(t *testing.T, serving bool) {
				f, d, _, _ := slicedRounds(t)
				path := f.file("file", 1000, true)
				d.sessions["a"] = values(20, 1)
				slow, grown := d.at, false
				d.at = func(ctx context.Context, point, name string) error {
					if point == "page" && !grown {
						grown = true
						switch tc.name {
						case "append":
							appendServingRecord(t, path, f.now, 300)
						case "new file":
							f.file("new", 300, true)
						}
					}
					return slow(ctx, point, name)
				}
				r := f.complete(serving, func(r *round) {
					switch tc.name {
					case "request":
						waitingRound(r)
					case "app request":
						r.registerOwner("app", true)
					}
				})
				if r.databaseOutcome.Yielded != tc.yields {
					t.Fatalf("outcome %+v", r.databaseOutcome)
				}
				if tc.yields == "" {
					if f.input() != 1020 || f.coverage(f.core) != "complete" || r.databaseOutcome.More {
						t.Fatalf("input %d coverage %s outcome %+v", f.input(), f.coverage(f.core), r.databaseOutcome)
					}
					return
				}
				// Head and two pages take twelve seconds.
				if !slices.Equal(d.pages, []string{"a@0", "a@2"}) || f.input() != 1004 || !r.databaseOutcome.More || f.coverage(f.core) != "partial" {
					t.Fatalf("pages %v input %d outcome %+v coverage %s", d.pages, f.input(), r.databaseOutcome, f.coverage(f.core))
				}
				d.pages = nil
				r = f.complete(serving)
				want := int64(1020)
				if tc.yields == "sources" {
					want += 300
				}
				if d.pages[0] != "a@4" || f.input() != want || f.coverage(f.core) != "complete" {
					t.Fatalf("continued at %v input %d coverage %s", d.pages, f.input(), f.coverage(f.core))
				}
			})
		})
	}
}

// A session that was complete grows by many pages. Its import yields like a
// new one, a file that changes meanwhile is counted by the next round, and
// what the session had counted is not counted again.
func TestDatabaseSliceYieldsDuringABurst(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f, d, _, _ := slicedRounds(t)
		path := f.file("file", 1000, true)
		d.sessions["a"], d.sessions["b"] = []int64{1}, []int64{1}
		f.complete(serving)
		if f.input() != 1002 || f.coverage(f.core) != "complete" {
			t.Fatalf("input %d coverage %s", f.input(), f.coverage(f.core))
		}
		d.sessions["a"], d.staged = values(40, 1), nil
		rounds := 0
		for more := true; more; rounds++ {
			if rounds > 20 {
				t.Fatal("the import does not end")
			}
			r := f.complete(serving, waitingRound)
			if more = r.databaseOutcome.More; more && r.databaseOutcome.Yielded != "waiting" {
				t.Fatalf("round %d: outcome %+v", rounds, r.databaseOutcome)
			}
			if rounds == 0 {
				appendServingRecord(t, path, f.now, 300)
				f.touch(path, true)
			} else if got := count(t, f.core.DB, `SELECT sum(input_tokens) FROM usage_events WHERE client='codex'`); got != 1300 {
				t.Fatalf("round %d: the files wait for the burst: %d", rounds, got)
			}
		}
		if rounds < 3 || f.input() != 1341 || f.coverage(f.core) != "complete" {
			t.Fatalf("%d rounds, input %d coverage %s", rounds, f.input(), f.coverage(f.core))
		}
	})
}

// The files of a round are committed and published before its slice, and a
// later round serves files first and then at least one unit.
func TestDatabaseSliceFollowsTheFiles(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f, d, _, _ := slicedRounds(t)
		path := f.file("file", 1000, true)
		d.sessions["a"] = values(9, 1)
		slow := d.at
		files := int64(1000)
		for i := 0; ; i++ {
			checked := false
			var r *round
			d.at = func(ctx context.Context, point, name string) error {
				if point == "head" || point == "page" {
					if !checked && count(t, f.core.DB, `SELECT sum(input_tokens) FROM usage_events WHERE client='codex'`) != files {
						t.Error("the database was read before the files committed")
					}
					r.mu.RLock()
					published, final := r.publication, r.finalPublication
					r.mu.RUnlock()
					if published == nil {
						t.Error("the database was read before the files were published")
					}
					if final.State != "" {
						t.Error("intermediate file publication settled the final publication")
					}
					checked = true
				}
				return slow(ctx, point, name)
			}
			before := count(t, f.core.DB, `SELECT count(*) FROM usage_events WHERE client='opencode'`)
			r2 := f.complete(serving, waitingRound, func(next *round) { r = next })
			after := count(t, f.core.DB, `SELECT count(*) FROM usage_events WHERE client='opencode'`)
			if after == before {
				t.Fatalf("round %d made no progress on the database", i)
			}
			if !r2.databaseOutcome.More {
				break
			}
			if i > 9 {
				t.Fatal("the import does not end")
			}
			// The files change before every round.
			appendServingRecord(t, path, f.now.Add(time.Duration(i)*time.Second), 1)
			f.touch(path, true)
			files++
		}
		if f.input() != files+9 || f.coverage(f.core) != "complete" {
			t.Fatalf("input %d, want %d, coverage %s", f.input(), files+9, f.coverage(f.core))
		}
	})
}

// A database that an earlier round left waiting gets one unit after the first
// publication of a long import. Without such a debt the files come first.
func TestDatabaseOwedUnitPrecedesHistory(t *testing.T) {
	f, d, _, _ := slicedRounds(t)
	d.sessions["a"] = values(20, 1)
	slow, older, history := d.at, "", []bool{}
	d.at = func(ctx context.Context, point, name string) error {
		if point == "page" {
			history = append(history, count(t, f.core.DB, `SELECT count(*) FROM usage_source_files WHERE path=?`, older) != 0)
		}
		return slow(ctx, point, name)
	}
	for i, owed := range []bool{false, true} {
		f.file(fmt.Sprint("today", i), 1000, true)
		older, history = f.file(fmt.Sprint("older", i), 100, false), nil
		r := f.complete(true, waitingRound)
		if r.databaseOutcome.Yielded != "waiting" || len(history) < 2 || history[0] == owed || slices.Contains(history[1:], false) {
			t.Fatalf("round %d: outcome %+v, history committed at each page: %v", i, r.databaseOutcome, history)
		}
	}
}

// Members take turns, so a session that grew by many pages does not keep a
// short one waiting, and the two axes alternate.
func TestDatabaseSliceTakesTurns(t *testing.T) {
	f, d, current, _ := slicedRounds(t)
	d.sessions = map[string][]int64{"a": values(40, 1), "b": {5}}
	current.pending = []string{"x", "y"}
	// The first page commits the lineage that a projection needs. The head of
	// "b" takes the turn between the two projections.
	var order []string
	slow := d.at
	d.at = func(ctx context.Context, point, name string) error {
		if point == "page" {
			order = append(order, name[:1])
		}
		return slow(ctx, point, name)
	}
	current.read = func(_ context.Context, member string) error { order = append(order, member); return nil }
	f.complete(false)
	if len(order) < 5 || !slices.Equal(order[:5], []string{"a", "x", "y", "b", "a"}) {
		t.Fatalf("order %v", order)
	}
	if f.input() != 45 || len(current.done) != 2 {
		t.Fatalf("input %d finalized %v", f.input(), current.done)
	}

	// A short member is not behind the long one in the next slice either.
	f, d, _, _ = slicedRounds(t)
	d.sessions = map[string][]int64{"a": values(40, 1), "b": values(3, 1), "c": {5}}
	for range 3 {
		f.complete(false, waitingRound)
	}
	if got := count(t, f.core.DB, `SELECT count(*) FROM usage_events WHERE session_id='c'`); got != 1 {
		t.Fatalf("pages %v left the short member out", d.pages)
	}
}

// A used-up slice without a commit goes on to the next member, although a
// request waits.
func TestDatabaseSliceEndsWithProgress(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f, d, _, clock := slicedRounds(t)
		d.sessions["a"], d.sessions["b"], d.sessions["c"] = []int64{1}, []int64{10}, []int64{100}
		slow := d.at
		d.at = func(ctx context.Context, point, name string) error {
			if point == "page" && strings.HasPrefix(name, "a/") {
				clock.advance(databaseSlice)
				return errors.New("unreadable page")
			}
			return slow(ctx, point, name)
		}
		r := f.complete(serving, waitingRound)
		if f.input() != 10 || r.databaseOutcome.Yielded != "waiting" || !r.databaseOutcome.More {
			t.Fatalf("input %d outcome %+v", f.input(), r.databaseOutcome)
		}
	})
}

// A current projection that never finishes keeps neither the history nor the
// other projections waiting, and is retried after growing delays.
func TestDatabaseSlicePostponesAHardProjection(t *testing.T) {
	f, d, current, clock := slicedRounds(t)
	d.sessions["a"] = values(6, 1)
	current.pending = []string{"easy", "hard"}
	var failed time.Time
	current.read = func(_ context.Context, member string) error {
		clock.advance(time.Second)
		if member == "hard" {
			if failed = clock.read(); current.attempts[member] > 20 {
				t.Error("the projection is retried without end")
				return nil
			}
			return context.DeadlineExceeded
		}
		return nil
	}
	r := f.complete(false)
	if !slices.Equal(current.done, []string{"easy"}) || current.attempts["hard"] != 1 || f.input() != 6 || f.coverage(f.core) != "complete" {
		t.Fatalf("done %v attempts %v input %d coverage %s", current.done, current.attempts, f.input(), f.coverage(f.core))
	}
	for i, delay := range append(databaseRetryDelays, databaseRetryDelays[len(databaseRetryDelays)-1]) {
		if retry := r.databaseOutcome.RetryAt; !r.databaseOutcome.More || !retry.Equal(failed.Add(delay)) {
			t.Fatalf("outcome %+v after a failure at %s, want %s later", r.databaseOutcome, failed, delay)
		}
		clock.advance(r.databaseOutcome.RetryAt.Sub(clock.read()) - time.Second)
		if f.complete(false); current.attempts["hard"] != i+1 {
			t.Fatalf("retried before %s", delay)
		}
		clock.advance(time.Second)
		if r = f.complete(false); current.attempts["hard"] != i+2 {
			t.Fatalf("not retried after %s: %v", delay, current.attempts)
		}
	}
	clock.advance(databaseRetryDelays[len(databaseRetryDelays)-1])
	current.read = nil
	if r = f.complete(false); r.databaseOutcome.More || len(current.pending) != 0 {
		t.Fatalf("outcome %+v pending %v", r.databaseOutcome, current.pending)
	}
}

// A page that times out is halved down to one row. When even that fails, the
// member waits, the others finish, and the slice still ends for a request.
func TestDatabaseSlicePostponesTheSmallestPage(t *testing.T) {
	f, d, _, clock := slicedRounds(t)
	d.sessions = map[string][]int64{"bad": values(4, 1), "good": values(4, 10)}
	slow, rows, broken := d.at, []string{}, true
	d.at = func(ctx context.Context, point, name string) error {
		if point == "page" && strings.HasPrefix(name, "bad/") && broken {
			rows = append(rows, strings.TrimPrefix(name, "bad/"))
			clock.advance(databaseReadLimit)
			return context.DeadlineExceeded
		}
		return slow(ctx, point, name)
	}
	rounds := 0
	for {
		rounds++
		r := f.complete(false, waitingRound)
		if len(rows) > 0 && rows[len(rows)-1] == "1" && r.databaseOutcome.Yielded == "" {
			if !r.databaseOutcome.More || r.databaseOutcome.RetryAt.IsZero() {
				t.Fatalf("outcome %+v", r.databaseOutcome)
			}
			break
		}
		if rounds > 20 {
			t.Fatalf("rows %v", rows)
		}
	}
	if !slices.Equal(rows, []string{"1000", "500", "250", "125", "62", "31", "15", "7", "3", "1"}) {
		t.Fatalf("rows %v", rows)
	}
	if rounds < 3 {
		t.Fatalf("failing pages filled the slice: %d rounds", rounds)
	}
	if f.input() != 40 || f.coverage(f.core) != "partial" {
		t.Fatalf("input %d coverage %s", f.input(), f.coverage(f.core))
	}
	broken = false
	clock.advance(databaseRetryDelays[0])
	f.complete(false)
	if f.input() != 44 || f.coverage(f.core) != "complete" {
		t.Fatalf("input %d coverage %s", f.input(), f.coverage(f.core))
	}
}

// Reading the session list is a unit of its own. The files do not wait for
// it, and the round that follows reads the members.
func TestDatabaseListIsAUnit(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f, d, _, clock := slicedRounds(t)
		f.file("file", 1000, true)
		d.sessions["a"], d.deferList = values(3, 1), true
		fail := true
		d.at = func(_ context.Context, point, _ string) error {
			if point != "list" {
				return nil
			}
			if f.input() != 1000 {
				t.Error("the list was read before the files")
			}
			if fail {
				return context.DeadlineExceeded
			}
			return nil
		}
		r := f.complete(serving)
		if d.lists != 1 || f.coverage(f.core) != "partial" || !r.databaseOutcome.More || r.databaseOutcome.RetryAt.IsZero() {
			t.Fatalf("lists %d coverage %s outcome %+v", d.lists, f.coverage(f.core), r.databaseOutcome)
		}
		if f.complete(serving); d.lists != 1 {
			t.Fatal("the list was retried without a delay")
		}
		fail = false
		clock.advance(databaseRetryDelays[0])
		r = f.complete(serving)
		if d.lists != 2 || f.input() != 1000 || !r.databaseOutcome.More || !r.databaseOutcome.RetryAt.IsZero() {
			t.Fatalf("lists %d input %d outcome %+v", d.lists, f.input(), r.databaseOutcome)
		}
		r = f.complete(serving)
		if f.input() != 1003 || f.coverage(f.core) != "complete" || r.databaseOutcome.More {
			t.Fatalf("input %d coverage %s outcome %+v", f.input(), f.coverage(f.core), r.databaseOutcome)
		}
	})
}

// Every read has its own bound, and a new list over an unchanged database
// confirms its members from their heads.
func TestDatabasePagesAreBoundedAndReused(t *testing.T) {
	f, d, _, _ := slicedRounds(t)
	d.sessions = map[string][]int64{"a": values(5, 1), "b": {2}}
	d.at = func(ctx context.Context, point, _ string) error {
		if deadline, ok := ctx.Deadline(); (point == "head" || point == "page" || point == "capture") && (!ok || time.Until(deadline) > databaseReadLimit) {
			t.Errorf("%s has no read limit", point)
		}
		return nil
	}
	f.complete(false)
	pages := len(d.pages)
	if f.input() != 7 || pages != 4 {
		t.Fatalf("input %d pages %v", f.input(), d.pages)
	}
	d.staged, d.heads = nil, nil
	f.complete(false)
	if len(d.pages) != pages || len(d.heads) != 2 || f.coverage(f.core) != "complete" {
		t.Fatalf("an unchanged database was read again: %v heads %v", d.pages[pages:], d.heads)
	}
	d.staged, d.sessions["b"] = nil, []int64{2, 3}
	f.complete(false)
	if !slices.Equal(d.pages[pages:], []string{"b@0"}) || f.input() != 10 {
		t.Fatalf("pages %v input %d", d.pages[pages:], f.input())
	}
	// A restored database may hold other records under an equal head. It is
	// read again and counted once.
	pages, d.staged, d.restored = len(d.pages), nil, true
	f.complete(false)
	if len(d.pages) != pages+4 || f.input() != 10 {
		t.Fatalf("restored: pages %v input %d", d.pages[pages:], f.input())
	}
}

// The database is replaced in the middle of a sweep. The round stops, its
// committed pages stay counted, and the next one starts a new list on the
// replacement without counting anything twice.
func TestDatabaseReplacedDuringASweep(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f, d, _, _ := slicedRounds(t)
		d.sessions["a"] = values(6, 1)
		d.at = func(_ context.Context, point, name string) error {
			if point == "page" && len(d.pages) == 2 {
				d.object = "object-2"
				d.sessions = map[string][]int64{"a": values(8, 1), "b": {10}}
			}
			return nil
		}
		r := f.complete(serving)
		if f.input() != 2 || f.coverage(f.core) != "partial" || !r.databaseOutcome.More {
			t.Fatalf("input %d coverage %s outcome %+v", f.input(), f.coverage(f.core), r.databaseOutcome)
		}
		// The adapter still offers the old list, which cannot be continued on
		// another database. Its round says so, and the one that only reads the
		// new list has nothing to report.
		for _, issues := range [][]ingest.SourceIssue{{{Path: batchSlot, Category: "transcript", Reason: "source_changed"}}, nil} {
			r = f.complete(serving)
			if !slices.Equal(r.result.Usage.Issues, issues) {
				t.Fatalf("issues %+v, want %+v", r.result.Usage.Issues, issues)
			}
			if !r.databaseOutcome.More || !r.databaseOutcome.RetryAt.IsZero() || f.coverage(f.core) != "partial" {
				t.Fatalf("a readable replacement waits: outcome %+v coverage %s", r.databaseOutcome, f.coverage(f.core))
			}
		}
		r = f.complete(serving)
		if f.input() != 18 || f.coverage(f.core) != "complete" || r.databaseOutcome.More {
			t.Fatalf("input %d coverage %s outcome %+v", f.input(), f.coverage(f.core), r.databaseOutcome)
		}
	})
}

// The database is replaced between two rounds by one with the same sessions,
// also while a round could not find it. A receipt belongs to the file it was
// read from: the replacement is read again, once, and counts nothing twice.
func TestDatabaseReplacedByTheSameSessions(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		for _, missed := range []bool{false, true} {
			t.Run(fmt.Sprintf("missed=%t", missed), func(t *testing.T) {
				f, d, _, _ := slicedRounds(t)
				d.sessions["a"] = values(3, 1)
				f.complete(serving)
				if missed {
					d.err = fmt.Errorf("fixture: %w", fs.ErrNotExist)
					f.complete(serving)
					d.err = nil
				}
				d.object, d.staged = "object-2", nil
				pages := len(d.pages)
				r := f.complete(serving)
				for rounds := 0; r.databaseOutcome.More && rounds < 3; rounds++ {
					r = f.complete(serving)
				}
				if read := len(d.pages) - pages; f.input() != 3 || read != 2 || f.coverage(f.core) != "complete" || r.databaseOutcome.More {
					t.Fatalf("input %d after %d pages, coverage %s, outcome %+v", f.input(), read, f.coverage(f.core), r.databaseOutcome)
				}
				// Its own receipt is reused.
				pages, d.staged = len(d.pages), nil
				if f.complete(serving); len(d.pages) != pages || f.coverage(f.core) != "complete" {
					t.Fatalf("pages %v, coverage %s", d.pages[pages:], f.coverage(f.core))
				}
			})
		}
	})
}

// Unchanged sources never enter a body batch, whether today is published or
// not, and one changed source is one body batch of its own.
func TestServingBatchesAdmitOnlyBodies(t *testing.T) {
	const sources = 516
	f := newBatchRounds(t)
	for i := range sources {
		f.file(fmt.Sprintf("s%03d", i), 1, false)
	}
	f.complete(false)
	input := int64(sources)
	append300 := func() int64 {
		path := filepath.Join(f.home, ".codex", "sessions", "s100", "fixture.jsonl")
		appendServingRecord(t, path, f.now.Add(time.Duration(input)*time.Second), 300)
		f.touch(path, true)
		input += 300
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	round := func(ready bool) (map[string]int64, []traceRecord) {
		t.Helper()
		var r *round
		records := traced(t, func() {
			r = f.complete(true, func(r *round) {
				if ready {
					// The same day again: it is already published.
					f.now = f.now.AddDate(0, 0, -1)
					now := f.now
					r.cacheNow = func() time.Time { return now }
				}
			})
		})
		if f.input() != input || f.coverage(f.core) != "complete" || f.coverage(f.sessions) != "complete" {
			t.Fatalf("input %d want %d, coverage %s/%s", f.input(), input, f.coverage(f.core), f.coverage(f.sessions))
		}
		progress := r.progressSnapshot()
		for _, domain := range []DomainProgress{progress.Usage, progress.Session} {
			if domain.Total == nil || *domain.Total != sources || domain.Committed+domain.Skipped != sources {
				t.Fatalf("progress %+v", domain)
			}
		}
		return scanEnd(t, records), records
	}
	check := func(name string, counts map[string]int64, records []traceRecord, body, priority, confirmation int64, publications int) {
		t.Helper()
		if counts["body_batches"] != body || counts["priority_body_batches"] != priority || counts["confirmation_batches"] != confirmation {
			t.Fatalf("%s: batches %v", name, counts)
		}
		if got := len(stageRecords(records, "publication.commit")); got != publications {
			t.Fatalf("%s: %d publications, want %d", name, got, publications)
		}
		if counts["transactions"] <= 0 || counts["transaction_rollbacks"] < 0 {
			t.Fatalf("%s: transactions %v", name, counts)
		}
		t.Logf("%s: %v", name, counts)
	}
	none := func(name string, counts map[string]int64) {
		t.Helper()
		if counts["read_bytes"] != 0 || counts["plain_read_bytes"] != 0 || counts["decoded_records"] != 0 || counts["usage_imported"] != 0 {
			t.Fatalf("%s read bodies: %v", name, counts)
		}
	}
	counts, records := round(false)
	check("not ready, unchanged", counts, records, 0, 0, 1, 2)
	none("not ready, unchanged", counts)
	counts, records = round(true)
	check("ready, unchanged", counts, records, 0, 0, 1, 1)
	none("ready, unchanged", counts)

	size := append300()
	counts, records = round(true)
	check("ready, one source", counts, records, 1, 0, 0, 1)
	if counts["usage_imported"] != 1 || counts["plain_read_bytes"] <= 0 || counts["plain_read_bytes"] > size {
		t.Fatalf("ready, one source of %d bytes: %v", size, counts)
	}
	size = append300()
	counts, records = round(false)
	check("not ready, one source", counts, records, 1, 1, 1, 2)
	if counts["usage_imported"] != 1 || counts["plain_read_bytes"] <= 0 || counts["plain_read_bytes"] > size {
		t.Fatalf("not ready, one source of %d bytes: %v", size, counts)
	}
}

// A source that changes after the plan is not certified by the confirmation,
// which reads no body for it. What it counted stays, and an append counts in
// the next round.
func TestServingConfirmationLeavesLateChanges(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f := newBatchRounds(t)
		appended, rewritten := f.file("appended", 10, true), f.file("rewritten", 20, true)
		f.file("other", 40, false)
		f.complete(serving)
		late := func(change func()) func(*round) {
			return func(r *round) {
				r.beforeImport, r.beforeServingBatch = change, func(int) { change() }
			}
		}
		once := sync.OnceFunc(func() { appendServingRecord(t, appended, f.now, 100) })
		var counts map[string]int64
		counts = scanEnd(t, traced(t, func() { f.complete(serving, late(once)) }))
		if f.input() != 70 || counts["body_batches"] != 0 || counts["read_bytes"] != 0 || f.coverage(f.core) != "partial" {
			t.Fatalf("late append: input %d coverage %s %v", f.input(), f.coverage(f.core), counts)
		}
		f.complete(serving)
		if f.input() != 170 || f.coverage(f.core) != "complete" {
			t.Fatalf("after the late append: input %d coverage %s", f.input(), f.coverage(f.core))
		}
		once = sync.OnceFunc(func() {
			if err := os.WriteFile(rewritten, []byte("{}\n"), 0600); err != nil {
				t.Error(err)
			}
		})
		r := f.complete(serving, late(once))
		if f.input() != 170 || f.coverage(f.core) != "partial" || len(r.snapshot().Usage.Issues) == 0 {
			t.Fatalf("late rewrite: input %d coverage %s", f.input(), f.coverage(f.core))
		}
	})
}

// A removed source is settled once per round, however many steps the round
// has, also when nothing else is left, and its usage stays counted.
func TestServingRemovesASourceOnce(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f := newBatchRounds(t)
		gone, last := f.file("gone", 10, false), f.file("last", 20, true)
		f.complete(serving)
		if _, err := f.core.DB.Exec(`CREATE TRIGGER test_removed AFTER UPDATE OF changed_at ON usage_source_files WHEN NEW.changed_at<0 BEGIN
		  INSERT INTO settings(key,value) VALUES('test.removed.'||NEW.path||NEW.changed_at,'1') ON CONFLICT(key) DO UPDATE SET value=value+1; END`); err != nil {
			t.Fatal(err)
		}
		settled := func(path string) int64 {
			return count(t, f.core.DB, `SELECT max(CAST(value AS INTEGER)) FROM settings WHERE key LIKE 'test.removed.'||?||'%'`, path)
		}
		if err := os.Remove(gone); err != nil {
			t.Fatal(err)
		}
		f.file("new", 40, true)
		f.file("older", 80, false)
		f.complete(serving)
		if settled(gone) != 1 || f.input() != 150 || f.coverage(f.core) != "complete" {
			t.Fatalf("settled %d times, input %d coverage %s", settled(gone), f.input(), f.coverage(f.core))
		}
		if got := count(t, f.sessions.DB, `SELECT count(*) FROM session_sources WHERE source_path=?`, gone); got != 0 {
			t.Fatal("the removed source is still indexed")
		}
		if err := errors.Join(os.Remove(last), os.RemoveAll(filepath.Join(f.home, ".codex", "sessions", "new")), os.RemoveAll(filepath.Join(f.home, ".codex", "sessions", "older"))); err != nil {
			t.Fatal(err)
		}
		f.complete(serving)
		if settled(last) != 1 || settled(gone) != 1 || f.input() != 150 || f.coverage(f.core) != "complete" {
			t.Fatalf("removals only: settled %d, input %d coverage %s", settled(last), f.input(), f.coverage(f.core))
		}
	})
}

// dependentSource makes one source wait for the committed evidence of
// another, the way a compact record waits for its transcript.
type dependentSource struct {
	f                *batchRounds
	source, evidence string
	verdict          companionState
	// stale evidence was committed before it could answer for a dependent
	// source. Only another full read settles that.
	stale bool
	// silent evidence never answers, however often it is read.
	silent bool
	// versioned evidence is judged by its size, and judged is the last verdict.
	// The size is only known once the evidence committed when it is late.
	versioned, late bool
	judged          companionItem
	claims          []string
	onClaim         func(context.Context, string) error
}

func (d *dependentSource) committed(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, path string, size int64) (bool, error) {
	if path == d.evidence && (d.silent || d.stale && !slices.Contains(d.claims, path)) {
		return false, nil
	}
	var done bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_source_files WHERE path=? AND changed_at>=0 AND cursor=?)`, path, size).Scan(&done)
	return done, err
}

func (d *dependentSource) companions() *companionSource {
	key := func(path string) sourceid.Key { return sourceid.PathKey(sourceid.Codex, sourceid.Transcript, path) }
	return &companionSource{
		plan: func(ctx context.Context, core *store.Store, sources []ingest.Source) (companionPlan, error) {
			ordinary := map[sourceid.Key]ordinaryIndex{}
			var items, unresolved []companionItem
			proof := ""
			for _, source := range sources {
				if done, err := d.committed(ctx, core.DB, source.Path, source.Size); err != nil {
					return companionPlan{}, err
				} else if source.Path == d.evidence && d.versioned && (done || !d.late) {
					proof = fmt.Sprint(source.Size)
				}
			}
			for _, source := range sources {
				done, err := d.committed(ctx, core.DB, source.Path, source.Size)
				if err != nil {
					return companionPlan{}, err
				}
				switch source.Path {
				case d.evidence:
					ordinary[key(source.Path)] = ordinaryIndex{}
					if done {
						ordinary[key(source.Path)] = ordinaryIndex{sessions: []string{"dependent"}, committed: true}
					}
				case d.source:
					item := companionItem{key: key(source.Path), target: replayTarget{sourceid.Codex, "dependent"}, generation: fmt.Sprint(source.Size)}
					if item.proof = proof; done && d.versioned {
						unresolved = append(unresolved, d.judged)
						if d.judged.proof == proof {
							item.state = d.judged.state
						}
					} else if done {
						item.state = d.verdict
					}
					items = append(items, item)
				}
			}
			return planCompanions(ordinary, items, nil, unresolved), nil
		},
		admit: func(ctx context.Context, tx *sql.Tx, claim usage.SourceClaim) (usage.SourceAdmission, error) {
			if d.onClaim != nil {
				if err := d.onClaim(ctx, claim.Key.Stored); err != nil {
					return usage.HoldSource, err
				}
			}
			d.claims = append(d.claims, claim.Key.Stored)
			if claim.Key.Stored == d.source {
				info, err := os.Stat(d.evidence)
				if err != nil {
					return usage.HoldSource, nil
				}
				if done, err := d.committed(ctx, tx, d.evidence, info.Size()); err != nil || !done {
					return usage.HoldSource, err
				}
				if d.versioned {
					source, err := os.Stat(d.source)
					if err != nil {
						return usage.HoldSource, err
					}
					d.judged = companionItem{key: key(d.source), target: replayTarget{sourceid.Codex, "dependent"},
						generation: fmt.Sprint(source.Size()), state: d.verdict, proof: fmt.Sprint(info.Size())}
				}
			}
			return usage.AdmitSource, nil
		},
	}
}

func newDependentSource(t *testing.T) *dependentSource {
	f := newBatchRounds(t)
	d := &dependentSource{f: f, verdict: companionComplete}
	d.source, d.evidence = f.file("dependent", 1, true), f.file("evidence", 10, false)
	f.companions = d.companions()
	return d
}

func (d *dependentSource) pending() int64 {
	return count(d.f.t, d.f.core.DB, `SELECT count(*) FROM usage_replay_pending WHERE target_kind='source'`)
}

func (d *dependentSource) read(path string) bool {
	return count(d.f.t, d.f.core.DB, `SELECT count(*) FROM usage_source_files WHERE path=?`, path) != 0
}

// Evidence comes first, even when it is history and the dependent source is
// of today. Dates only order what is released, both paths release alike, and
// nothing is published between the evidence and its dependent.
func TestServingReadsEvidenceBeforeItsDependent(t *testing.T) {
	claims := map[bool][]string{}
	bothPaths(t, func(t *testing.T, serving bool) {
		d := newDependentSource(t)
		f := d.f
		today, history := f.file("today", 100, true), f.file("history", 1000, false)
		var steps [][]bool
		r := f.complete(serving, func(r *round) {
			r.beforeServingBatch = func(int) {
				if len(steps) > 8 {
					t.Fatal("the round hands out the same sources again")
				}
				r.mu.RLock()
				defer r.mu.RUnlock()
				steps = append(steps, []bool{d.read(d.evidence), d.read(d.source), d.read(today), d.read(history), r.publication != nil})
			}
		})
		if f.input() != 1111 || f.coverage(f.core) != "complete" || d.pending() != 0 {
			t.Fatalf("input %d coverage %s pending %d", f.input(), f.coverage(f.core), d.pending())
		}
		if len(d.claims) != 4 || slices.Index(d.claims, d.evidence) > slices.Index(d.claims, d.source) {
			t.Fatalf("claims %v", d.claims)
		}
		if serving && fmt.Sprint(steps) != fmt.Sprint([][]bool{{false, false, false, false, false}, {true, false, false, false, false}, {true, true, true, false, true}}) {
			t.Fatalf("steps %v", steps)
		}
		if progress := r.progressSnapshot().Usage; progress.Committed+progress.Skipped != 4 {
			t.Fatalf("progress %+v", progress)
		}
		for _, path := range d.claims {
			claims[serving] = append(claims[serving], strings.TrimPrefix(path, f.home))
		}
	})
	slices.Sort(claims[false])
	slices.Sort(claims[true])
	if !slices.Equal(claims[false], claims[true]) {
		t.Fatalf("the paths released different sources: %v", claims)
	}
}

// Evidence that an earlier version already counted is read once more for its
// dependent source and counted no second time.
func TestServingRereadsCommittedEvidence(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f := newBatchRounds(t)
		d := &dependentSource{f: f, verdict: companionComplete, stale: true}
		d.evidence = f.file("evidence", 10, false)
		f.complete(serving)
		d.source = f.file("dependent", 1, true)
		f.companions = d.companions()
		f.complete(serving)
		if f.input() != 11 || f.coverage(f.core) != "complete" || d.pending() != 0 {
			t.Fatalf("input %d coverage %s pending %d", f.input(), f.coverage(f.core), d.pending())
		}
		if !slices.Equal(d.claims, []string{d.evidence, d.source}) {
			t.Fatalf("claims %v", d.claims)
		}
	})
}

// The evidence of an unproven source grows while the source itself stays as it
// is. Both paths judge the source again in the same round, whether the new
// version is known at once or only after the evidence committed, and count
// nothing twice.
func TestServingJudgesAnUnchangedDependentAgain(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(fmt.Sprintf("late=%t", late), func(t *testing.T) {
			bothPaths(t, func(t *testing.T, serving bool) {
				d := newDependentSource(t)
				f := d.f
				d.versioned, d.late, d.verdict = true, late, companionUnproven
				f.complete(serving)
				if f.input() != 11 || f.coverage(f.core) != "partial" {
					t.Fatalf("input %d coverage %s", f.input(), f.coverage(f.core))
				}
				d.claims, d.verdict = nil, companionComplete
				appendServingRecord(t, d.evidence, f.now, 20)
				f.touch(d.evidence, false)
				r := f.complete(serving)
				if !slices.Equal(d.claims, []string{d.evidence, d.source}) {
					t.Fatalf("claims %v", d.claims)
				}
				if f.input() != 31 || f.coverage(f.core) != "complete" || d.pending() != 0 {
					t.Fatalf("input %d coverage %s pending %d", f.input(), f.coverage(f.core), d.pending())
				}
				if progress := r.progressSnapshot().Usage; progress.Committed != 2 || progress.Skipped != 0 {
					t.Fatalf("progress %+v", progress)
				}
			})
		})
	}
}

// The grown evidence does not answer. The unchanged source is not covered by
// its old verdict, and the next round plans again without a changed file.
func TestServingKeepsAnUnchangedDependentOfSilentEvidence(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		d := newDependentSource(t)
		f := d.f
		d.versioned, d.verdict = true, companionUnproven
		f.complete(serving)
		if _, err := f.core.DB.Exec(`DELETE FROM settings WHERE key='watch.fingerprint.usage'`); err != nil {
			t.Fatal(err)
		}
		d.claims, d.silent, d.verdict = nil, true, companionComplete
		appendServingRecord(t, d.evidence, f.now, 20)
		f.touch(d.evidence, false)
		r := f.complete(serving)
		if n := count(t, f.core.DB, `SELECT count(*) FROM settings WHERE key='watch.fingerprint.usage'`); n != 0 {
			t.Fatal("the watch fingerprint covers a source that still waits")
		}
		covered := count(t, f.core.DB, `SELECT count(*) FROM source_domain_checkpoints c JOIN domain_coverage_heads h USING(inventory_id) WHERE c.source_path=? AND c.state='complete'`, d.source)
		if slices.Contains(d.claims, d.source) || f.input() != 31 || f.coverage(f.core) != "partial" || covered != 0 {
			t.Fatalf("claims %v input %d coverage %s covered %d", d.claims, f.input(), f.coverage(f.core), covered)
		}
		progress := r.progressSnapshot()
		for _, domain := range []DomainProgress{progress.Usage, progress.Session} {
			if domain.Committed+domain.Skipped != 2 {
				t.Fatalf("progress %+v", domain)
			}
		}
		d.silent = false
		f.complete(serving)
		if f.input() != 31 || f.coverage(f.core) != "complete" || d.pending() != 0 {
			t.Fatalf("recovery: input %d coverage %s pending %d", f.input(), f.coverage(f.core), d.pending())
		}
	})
}

// A historical source is indexed in one batch and read for usage in a later
// one, after its evidence. Neither domain gets it twice, also when its session
// has to be read again in full.
func TestServingSplitsADependentBetweenBatches(t *testing.T) {
	for _, replay := range []bool{false, true} {
		t.Run(fmt.Sprintf("replay=%t", replay), func(t *testing.T) {
			f := newBatchRounds(t)
			d := &dependentSource{f: f, verdict: companionComplete}
			d.source = f.file("000", 1, false)
			for i := 1; i <= servingBatchSize; i++ {
				f.file(fmt.Sprintf("%03d", i), 1, false)
			}
			d.evidence = f.file("last", 10, false)
			total, input := servingBatchSize+2, int64(servingBatchSize+11)
			if replay {
				f.complete(false)
				tx, err := f.sessions.DB.BeginTx(t.Context(), nil)
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback()
				if err := ingest.MarkReplay(t.Context(), tx, sourceid.PathKey(sourceid.Codex, sourceid.Transcript, d.source), ingest.DomainSession, ingest.ReasonEvidence); err != nil {
					t.Fatal(err)
				}
				if err := tx.Commit(); err != nil {
					t.Fatal(err)
				}
				for _, path := range []string{d.source, d.evidence} {
					appendServingRecord(t, path, f.now, 100)
					f.touch(path, false)
				}
				input += 200
			}
			f.companions = d.companions()
			r := f.complete(true)
			if f.input() != input || f.coverage(f.core) != "complete" || f.coverage(f.sessions) != "complete" {
				t.Fatalf("input %d want %d, coverage %s/%s", f.input(), input, f.coverage(f.core), f.coverage(f.sessions))
			}
			if n := count(t, f.sessions.DB, `SELECT count(*) FROM session_replay_pending`); n != 0 {
				t.Fatalf("%d session requests left", n)
			}
			progress := r.progressSnapshot()
			for _, domain := range []DomainProgress{progress.Usage, progress.Session} {
				if domain.Total == nil || *domain.Total != total || domain.Committed+domain.Skipped != total {
					t.Fatalf("progress %+v, want %d", domain, total)
				}
			}
		})
	}
}

// Every domain gets a source once, whatever its plan still says afterwards.
func TestServingQueueHandsOutASourceOnce(t *testing.T) {
	source := ingest.Source{Path: "a"}
	queue := newServingQueue(&changeSet{captured: []ingest.Source{source}, sessions: session.SourcePlan{NeedsScan: map[string]bool{"a": true}}}, time.Now())
	step, ok := queue.next()
	if !ok || len(step.body) != 1 || len(step.sessions) != 1 || len(step.usage) != 1 {
		t.Fatalf("first step %+v", step)
	}
	if step, ok = queue.next(); ok {
		t.Fatalf("handed out again: %+v", step)
	}
}

// Without its evidence a dependent source is neither read nor covered. The
// request survives, and the round that can read the evidence finishes both.
func TestServingKeepsADependentWithoutEvidence(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		d := newDependentSource(t)
		f := d.f
		f.file("other", 100, true)
		if err := os.Chmod(d.evidence, 0); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			f.complete(serving)
			if d.read(d.source) || f.input() != 100 || f.coverage(f.core) != "partial" || d.pending() == 0 {
				t.Fatalf("read %t input %d coverage %s pending %d", d.read(d.source), f.input(), f.coverage(f.core), d.pending())
			}
			if n := count(t, f.core.DB, `SELECT count(*) FROM settings WHERE key='watch.fingerprint.usage'`); n != 0 {
				t.Fatal("the watch fingerprint covers a source that still waits")
			}
		}
		if slices.Contains(d.claims, d.source) {
			t.Fatalf("claims %v", d.claims)
		}
		if err := os.Chmod(d.evidence, 0600); err != nil {
			t.Fatal(err)
		}
		f.complete(serving)
		if f.input() != 111 || f.coverage(f.core) != "complete" || d.pending() != 0 {
			t.Fatalf("recovery: input %d coverage %s pending %d", f.input(), f.coverage(f.core), d.pending())
		}
	})
}

// Evidence that is read without a failure but does not answer leaves its
// dependent source waiting: the round is not complete, and the next one plans
// again although no file changed.
func TestServingKeepsADependentOfSilentEvidence(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		d := newDependentSource(t)
		f := d.f
		d.silent = true
		r := f.complete(serving)
		if d.read(d.source) || f.input() != 10 || f.coverage(f.core) != "partial" || len(r.snapshot().Usage.Issues) != 0 {
			t.Fatalf("read %t input %d coverage %s issues %v", d.read(d.source), f.input(), f.coverage(f.core), r.snapshot().Usage.Issues)
		}
		if n := count(t, f.core.DB, `SELECT count(*) FROM settings WHERE key='watch.fingerprint.usage'`); n != 0 {
			t.Fatal("the watch fingerprint covers a source that still waits")
		}
		d.silent = false
		f.complete(serving)
		if f.input() != 11 || f.coverage(f.core) != "complete" || d.pending() != 0 {
			t.Fatalf("recovery: input %d coverage %s pending %d", f.input(), f.coverage(f.core), d.pending())
		}
	})
}

// A cancellation between the evidence and its dependent keeps the evidence
// and nothing of the dependent. The next round continues with the latter.
func TestServingCancelsBeforeADependent(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		d := newDependentSource(t)
		f := d.f
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		d.onClaim = func(ctx context.Context, path string) error {
			if path == d.source {
				cancel()
			}
			return ctx.Err()
		}
		if result := f.run(ctx, serving).snapshot(); result.Usage.State == "completed" {
			t.Fatalf("result %+v", result.Usage)
		}
		if !d.read(d.evidence) || d.read(d.source) || f.input() != 10 {
			t.Fatalf("evidence %t dependent %t input %d", d.read(d.evidence), d.read(d.source), f.input())
		}
		d.onClaim = nil
		f.complete(serving)
		if f.input() != 11 || f.coverage(f.core) != "complete" {
			t.Fatalf("recovery: input %d coverage %s", f.input(), f.coverage(f.core))
		}
	})
}

// A dependent source that was read but stays unproven keeps the coverage
// partial, and the same generation is not read again.
func TestServingDoesNotRereadAnUnprovenDependent(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		d := newDependentSource(t)
		f := d.f
		d.verdict = companionUnproven
		f.complete(serving)
		if f.input() != 11 || f.coverage(f.core) != "partial" {
			t.Fatalf("input %d coverage %s", f.input(), f.coverage(f.core))
		}
		counts := scanEnd(t, traced(t, func() { f.complete(serving) }))
		if counts["body_batches"] != 0 || counts["read_bytes"] != 0 || f.input() != 11 || f.coverage(f.core) != "partial" {
			t.Fatalf("unproven source: %v input %d coverage %s", counts, f.input(), f.coverage(f.core))
		}
	})
}

// A unit that commits with the new list proves that list. Another replacement
// after it is a first conflict again: it adds no failure to the one that the
// round it interrupted already counted, and the next round is not delayed.
func TestDatabaseReplacedAgainAfterItsNewList(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f, d, _, _ := slicedRounds(t)
		schedule := &f.databases[0].schedule
		d.sessions["a"] = values(20, 1)
		f.complete(serving, waitingRound)
		slow := d.at
		d.object, d.sessions = "object-2", map[string][]int64{"a": values(20, 1)}
		for _, step := range []string{"conflict", "list", "replaced", "conflict", "list"} {
			if step == "replaced" {
				// The second page of the new list finds another database.
				pages := len(d.pages)
				d.at = func(ctx context.Context, point, name string) error {
					if point == "page" && len(d.pages) == pages+2 {
						d.object, d.sessions = "object-3", map[string][]int64{"a": values(20, 1), "b": {10}}
					}
					return slow(ctx, point, name)
				}
			}
			before := schedule.retries[containerUnit].failures
			r := f.complete(serving)
			failures := schedule.retries[containerUnit].failures - before
			if want := map[string]int{"replaced": 1}[step]; failures != want || !r.databaseOutcome.More || !r.databaseOutcome.RetryAt.IsZero() {
				t.Fatalf("%s: %d new failures, want %d, outcome %+v", step, failures, want, r.databaseOutcome)
			}
		}
		if r := f.complete(serving); f.input() != 30 || f.coverage(f.core) != "complete" || r.databaseOutcome.More || len(schedule.retries) != 0 {
			t.Fatalf("input %d coverage %s outcome %+v retries %v", f.input(), f.coverage(f.core), r.databaseOutcome, schedule.retries)
		}
	})
}

// The replacement turns out to be empty, so no unit commits with its list. The
// slot is bound to no sweep then: sessions of yet another database commit at
// once, and a conflict after that, or with the next list, is a first one.
func TestDatabaseReplacedAfterAnEmptyList(t *testing.T) {
	for _, change := range []string{"before a page", "after a page", "conflict with the next list"} {
		t.Run(change, func(t *testing.T) {
			f, d, _, _ := slicedRounds(t)
			schedule, slow := &f.databases[0].schedule, d.at
			round := func(step string, more bool, input int64, configure ...func(*round)) {
				t.Helper()
				r := f.complete(false, configure...)
				if r.databaseOutcome.More != more || !r.databaseOutcome.RetryAt.IsZero() || len(schedule.retries) != 0 || f.input() != input {
					t.Fatalf("%s: outcome %+v retries %v input %d, want %d", step, r.databaseOutcome, schedule.retries, f.input(), input)
				}
			}
			d.sessions["a"] = values(20, 1)
			round("first page", true, 4, waitingRound)
			d.object = "object-2"
			round("conflict", true, 4)
			d.at = func(ctx context.Context, point, name string) error {
				if point == "list" {
					d.sessions, d.at = map[string][]int64{}, slow
				}
				return slow(ctx, point, name)
			}
			round("list", true, 4)
			round("empty", false, 4)
			if f.coverage(f.core) != "complete" {
				t.Fatalf("coverage %s", f.coverage(f.core))
			}
			d.sessions, d.staged = map[string][]int64{"b": values(20, 1)}, nil
			input := int64(24)
			switch change {
			case "before a page":
				d.object = "object-3"
			case "after a page":
				round("page", true, 8, waitingRound)
				d.object = "object-3"
				round("second conflict", true, 8)
				round("second list", true, 8)
			default:
				// The adapter asks for its next list as a unit of work.
				d.deferList, d.listReady = true, false
				round("next list", true, 4)
				d.at = func(ctx context.Context, point, name string) error {
					if point == "page" {
						d.at = slow
						if _, err := f.core.DB.Exec(`UPDATE logical_container_registrations SET history_sweep_id='other'`); err != nil {
							t.Error(err)
						}
					}
					return slow(ctx, point, name)
				}
				round("second conflict", true, 4)
				round("second list", true, 4)
			}
			round("last", false, input)
			if f.coverage(f.core) != "complete" {
				t.Fatalf("coverage %s", f.coverage(f.core))
			}
		})
	}
}

// The new list is read by the unit that a long import owes the database. The
// round captured the old list and does not go on with it.
func TestDatabaseRelistsInAnOwedUnit(t *testing.T) {
	f, d, _, clock := slicedRounds(t)
	d.sessions["a"] = values(20, 1)
	f.complete(true, waitingRound)
	d.object, d.sessions = "object-2", map[string][]int64{"a": values(8, 1)}
	for i, want := range []struct{ lists, pages int }{{0, 1}, {1, 0}} {
		// The first of these rounds conflicts, the second one reads the list.
		f.file(fmt.Sprint("today", i), 1000, true)
		f.file(fmt.Sprint("older", i), 1000, false)
		d.pages, d.lists = nil, 0
		r := f.complete(true)
		if len(d.pages) != want.pages || d.lists != want.lists || f.coverage(f.core) != "partial" {
			t.Fatalf("round %d: pages %v lists %d coverage %s", i, d.pages, d.lists, f.coverage(f.core))
		}
		if !r.databaseOutcome.More || !r.databaseOutcome.RetryAt.IsZero() {
			t.Fatalf("round %d: outcome %+v at %s", i, r.databaseOutcome, clock.read())
		}
	}
	f.complete(true)
	if counted := count(t, f.core.DB, `SELECT count(*) FROM usage_events WHERE client='opencode'`); counted != 8 || f.coverage(f.core) != "complete" {
		t.Fatalf("%d events coverage %s", counted, f.coverage(f.core))
	}
}

// A list that cannot be continued either is a failure and has to wait.
func TestDatabasePostponesAListThatConflictsAgain(t *testing.T) {
	f, d, _, clock := slicedRounds(t)
	d.sessions["a"] = values(20, 1)
	f.complete(false, waitingRound)
	var delayed bool
	for i := 0; i < 8 && !delayed; i++ {
		d.at = func(_ context.Context, point, _ string) error {
			if point == "page" {
				// The slot is bound to another sweep before every commit.
				if _, err := f.core.DB.Exec(`UPDATE logical_container_registrations SET history_sweep_id=?`, fmt.Sprint("other-", i)); err != nil {
					t.Error(err)
				}
			}
			return nil
		}
		r := f.complete(false)
		if !r.databaseOutcome.More {
			t.Fatalf("round %d: outcome %+v", i, r.databaseOutcome)
		}
		delayed = r.databaseOutcome.RetryAt.After(clock.read())
	}
	if !delayed {
		t.Fatal("a list that never holds is read again without a delay")
	}
}

// What is committed meanwhile does not shorten the delay of a list that could
// not be read after the database was replaced.
func TestDatabaseGrowthDoesNotHurryAList(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		f, d, _, clock := slicedRounds(t)
		d.sessions["a"] = values(20, 1)
		f.complete(serving, waitingRound)
		f.databases[0].grown = func(context.Context, ingest.ContainerCapture) (bool, error) { return true, nil }
		d.object, d.sessions, d.lists = "object-2", map[string][]int64{"a": values(8, 1)}, 0
		if r := f.complete(serving); !r.databaseOutcome.More || !r.databaseOutcome.RetryAt.IsZero() || !f.databases[0].schedule.restart {
			t.Fatalf("no conflict: outcome %+v", r.databaseOutcome)
		}
		d.at = func(_ context.Context, point, _ string) error {
			if point == "list" {
				return context.DeadlineExceeded
			}
			return nil
		}
		if r := f.complete(serving); d.lists != 1 || !r.databaseOutcome.More || !r.databaseOutcome.RetryAt.After(clock.read()) {
			t.Fatalf("lists %d outcome %+v", d.lists, r.databaseOutcome)
		}
	})
}

func TestA5ServingBatchesFirstFullCallback(t *testing.T) {
	t.Run("subtotal_then_full", func(t *testing.T) {
		callback, expect := a5CallbackFixture()
		round := A5Round{Expectation: expect}
		subtotal := callback
		subtotal.Header.PublicationID = "priority-batch"
		subtotal.Header.UsageCoverage.State = "partial"
		subtotal.Header.UsageCoverage.Committed = 1
		subtotal.Payload.Data.Usage.Tokens = maps.Clone(callback.Payload.Data.Usage.Tokens)
		subtotal.Payload.Data.Usage.Tokens["input_tokens"] = 11
		if first, rejection := round.Observe(subtotal); first || rejection != A5WrongTokens {
			t.Errorf("subtotal first=%t rejection=%q, want wrong tokens", first, rejection)
		}
		if first, rejection := round.Observe(callback); !first || rejection != "" {
			t.Errorf("full callback first=%t rejection=%q, want first match", first, rejection)
		}
		callback.Header.PublicationID = "later"
		if first, rejection := round.Observe(callback); first || rejection != "" {
			t.Errorf("later full callback first=%t rejection=%q, want subsequent match", first, rejection)
		}
		if err := round.Finish(); err != nil {
			t.Errorf("completed match: %v", err)
		}
	})

	t.Run("subtotal_only", func(t *testing.T) {
		callback, expect := a5CallbackFixture()
		callback.Payload.Data.Usage.Tokens["input_tokens"] = 11
		round := A5Round{Expectation: expect}
		round.Observe(callback)
		if err := round.Finish(); err == nil {
			t.Error("round with only a subtotal succeeded")
		}
	})
}

func TestA5ServingBatchPublications(t *testing.T) {
	oldLocal := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = oldLocal })
	day := time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC)
	noon := day.Add(12 * time.Hour)
	yesterday := noon.AddDate(0, 0, -1)
	type callback struct {
		first     bool
		rejection A5Rejection
		coverage  string
	}
	for _, tc := range []struct {
		name       string
		lateEvent  time.Time
		input      int64
		output     int64
		wantPrefix []callback
	}{
		{"subtotal_then_full", noon, 40, 2, []callback{
			{false, A5WrongTokens, "partial"}, {true, "", "complete"},
		}},
		{"partial_with_full_tokens", yesterday, 17, 1, []callback{
			{true, "", "partial"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			writeServingSource(t, home, "today", noon, 17)
			late := writeServingSource(t, home, "late", tc.lateEvent, 23)
			if err := os.Chtimes(late, yesterday, yesterday); err != nil {
				t.Fatal(err)
			}
			round := A5Round{Expectation: A5Expectation{Day: day, Tokens: map[string]int64{
				"input_tokens": tc.input, "output_tokens": tc.output, "cached_input_tokens": 0,
				"cache_read_tokens": 0, "cache_creation_tokens": 0, "cache_write_5m_tokens": 0,
				"cache_write_1h_tokens": 0, "cache_write_tokens": 0,
			}}}
			root, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			attached, firstDelivered, workerDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
			r := newRound(home)
			r.cacheNow = func() time.Time { return noon }
			r.cancelWork = cancel
			var priorityMissing string
			r.beforeServingBatch = func(index int) {
				if index != 1 {
					return
				}
				r.mu.RLock()
				published := r.publication != nil
				r.mu.RUnlock()
				if !published {
					priorityMissing = "no priority publication before history"
					return
				}
				// Stop the history batch until the actual subscriber sees the
				// priority snapshot. Bound this wait independently so a broken
				// subscriber can still return its final callback for diagnosis.
				timer := time.NewTimer(3 * time.Second)
				defer timer.Stop()
				select {
				case <-firstDelivered:
				case <-timer.C:
					priorityMissing = "priority publication was not delivered"
				case <-ctx.Done():
				}
			}
			localRounds.Lock()
			localRounds.byState[root] = r
			localRounds.Unlock()
			defer func() {
				cancel()
				<-workerDone
				localRounds.Lock()
				delete(localRounds.byState, root)
				localRounds.Unlock()
			}()
			go func() {
				defer close(workerDone)
				select {
				case <-attached:
					r.execute(ctx, root, false)
				case <-ctx.Done():
				}
			}()

			var got []callback
			deliverFirst := sync.OnceFunc(func() { close(firstDelivered) })
			attach := sync.OnceFunc(func() { close(attached) })
			client := Client{
				ForceLocal: true, AppOwned: true, Home: home, StateRoot: root, Now: r.cacheNow,
				OnPublication: func(snapshot desktop.ServingSnapshot) {
					first, rejection := round.Observe(snapshot)
					got = append(got, callback{first, rejection, snapshot.Header.UsageCoverage.State})
					deliverFirst()
				},
			}
			if _, err := client.RequestWithProgress(ctx, ScopeBoth, func(Progress) { attach() }); err != nil {
				t.Fatalf("serving request: %v; observed callbacks = %+v", err, got)
			}
			if priorityMissing != "" {
				t.Fatalf("%s; observed callbacks = %+v, want prefix %+v", priorityMissing, got, tc.wantPrefix)
			}
			if len(got) < len(tc.wantPrefix) || !slices.Equal(got[:len(tc.wantPrefix)], tc.wantPrefix) {
				t.Fatalf("serving callbacks = %+v, want prefix %+v", got, tc.wantPrefix)
			}
		})
	}
}
