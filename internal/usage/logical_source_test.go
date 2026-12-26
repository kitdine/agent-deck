package usage

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/ingest/adaptertest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

const (
	logicalSlot   = "fixture"
	logicalFormat = "opencode-fixture"
)

var logicalContainer = ingest.Container{Client: sourceid.OpenCode, Slot: logicalSlot}

// logicalDatabase is a synthetic database container. A capture freezes its
// sessions, so later edits need another round.
type logicalDatabase struct {
	lineage    string
	generation int
	sessions   map[string][]LogicalRecord
	// state overrides what the capture claims about the lineage.
	state                        ingest.LineageState
	containerErr, memberErr      error
	containerChecks, memberCheck int
}

type logicalSnapshot struct {
	*logicalDatabase
	generation string
	sessions   map[string][]LogicalRecord
}

func (d *logicalDatabase) Capture(_ context.Context, container ingest.Container, committed ingest.CommittedRegistration) (ingest.LogicalSnapshot, ingest.ContainerCapture, error) {
	d.generation++
	snapshot := &logicalSnapshot{logicalDatabase: d, generation: fmt.Sprintf("g%d", d.generation), sessions: maps.Clone(d.sessions)}
	state, lineage := d.state, d.lineage
	switch {
	case state != 0:
	case committed.Lineage == d.lineage:
		state = ingest.KnownLineage
	case len(d.sessions) == 0:
		state = ingest.ObservedEmpty
	default:
		state = ingest.FirstAdmission
	}
	if state == ingest.ObservedEmpty {
		lineage = ""
	}
	return snapshot, ingest.ContainerCapture{Client: container.Client, ContainerKey: container.Slot, FormatID: logicalFormat, FormatRevision: 1,
		Generation: snapshot.generation, ProjectionDigest: "projection", State: state, Lineage: lineage, RegistrationVersion: committed.Version,
		ObjectProof: []byte("object"), AdapterProof: []byte("adapter")}, nil
}

func logicalToken(records []LogicalRecord) string {
	token := "t"
	for _, record := range records {
		token += "|" + record.Key + "@" + record.Revision
	}
	return token
}

func (s *logicalSnapshot) Enumerate(_ context.Context, domain ingest.Domain, visit func(ingest.LogicalMark) error) (ingest.DomainManifest, error) {
	var marks []ingest.LogicalMark
	for _, session := range slices.Sorted(maps.Keys(s.sessions)) {
		key, err := sourceid.LogicalKey(sourceid.OpenCode, sourceid.DBSession, s.lineage, session)
		if err != nil {
			return ingest.DomainManifest{}, err
		}
		mark := ingest.LogicalMark{Key: key, Domain: domain, Lineage: s.lineage, Generation: s.generation, CapturedToken: logicalToken(s.sessions[session])}
		if err := visit(mark); err != nil {
			return ingest.DomainManifest{}, err
		}
		marks = append(marks, mark)
	}
	return ingest.NewDomainManifest(domain, marks), nil
}

func (s *logicalSnapshot) Read(_ context.Context, mark ingest.LogicalMark, _ ingest.Cursor) (ingest.Prepared, error) {
	return ingest.Prepared{Mark: mark, VerifiedToken: mark.CapturedToken}, nil
}

func (s *logicalSnapshot) Revalidate(context.Context, ingest.LogicalMark, ingest.Prepared) error {
	s.memberCheck++
	return s.memberErr
}

func (s *logicalSnapshot) RevalidateContainer(context.Context, ingest.ContainerCapture, ingest.DomainManifest) error {
	s.containerChecks++
	return s.containerErr
}

func (s *logicalSnapshot) Close() error { return nil }

// logicalFixture follows the published protocol over one state root: read the
// registration, capture, enumerate, accept, commit batches, complete, finish.
type logicalFixture struct {
	t        *testing.T
	root     string
	core     *store.Store
	usage    *LogicalUsage
	registry *ingest.Registry
	database *logicalDatabase
	// container is the slot captured, logicalContainer unless set. An
	// OpenCode slot keeps its lineage, so another database with a lineage of
	// its own is in another slot.
	container ingest.Container
	rounds    int
	// newer orders two revisions, as a caller whose format can. A record that
	// is newer than the counted one then says so.
	newer func(revision, counted string) bool
}

func newLogicalFixture(t *testing.T) *logicalFixture {
	f := &logicalFixture{t: t, root: t.TempDir(), database: &logicalDatabase{lineage: "lineage", sessions: map[string][]LogicalRecord{}}}
	f.registry = logicalRegistry()
	f.open()
	return f
}

// logicalRegistry adds a fixture format of a database client.
func logicalRegistry() *ingest.Registry {
	return ingest.MustRegistry(append(ingest.DefaultRegistry().Formats(), ingest.Format{
		ID: logicalFormat, Client: sourceid.OpenCode, Kind: sourceid.DBSession, Domains: []ingest.Domain{ingest.DomainUsage}, FullOnChange: true,
		Revisions: map[ingest.Domain]ingest.Revision{ingest.DomainUsage: {Current: 1, CompatibleSince: 1}},
		UsageFamily: func(ingest.FactIdentity) ingest.RecordFamily {
			return ingest.RecordFamily{Name: "fixture-record", Stability: ingest.StableKey}
		},
	})...)
}

func (f *logicalFixture) open() {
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
	f.core, f.usage = core, NewLogicalUsage(core, f.registry)
}

type logicalRound struct {
	LogicalRound
	members []LogicalMemberCommit
	sources []store.InventorySource
}

// prepare captures the database and accepts its inventory.
func (f *logicalFixture) prepare(rebuild bool) logicalRound {
	f.t.Helper()
	round := f.capture(rebuild)
	f.accept(round)
	return round
}

func (f *logicalFixture) capture(rebuild bool) logicalRound {
	f.t.Helper()
	ctx := f.t.Context()
	if f.container == (ingest.Container{}) {
		f.container = logicalContainer
	}
	registration, err := f.core.ReadContainerRegistration(ctx, f.container)
	if err != nil {
		f.t.Fatal(err)
	}
	snapshot, capture, err := f.database.Capture(ctx, f.container, registration.CommittedRegistration)
	if err != nil {
		f.t.Fatal(err)
	}
	f.rounds++
	round := logicalRound{LogicalRound: LogicalRound{InventoryID: fmt.Sprintf("round-%d-%d", os.Getpid(), f.rounds), Snapshot: snapshot}}
	committed, err := f.usage.Members(ctx, sourceid.OpenCode, capture.Lineage)
	if err != nil {
		f.t.Fatal(err)
	}
	manifest, err := snapshot.Enumerate(ctx, ingest.DomainUsage, func(mark ingest.LogicalMark) error {
		prepared, err := snapshot.Read(ctx, mark, ingest.Cursor{})
		if err != nil {
			return err
		}
		member := LogicalMemberCommit{Prepared: prepared}
		if previous, found := committed[mark.Key.Stored]; !rebuild && found && !previous.Absent && previous.Cursor == mark.CapturedToken {
			member.Unchanged = &previous
		} else {
			session := mark.Key.Stored[strings.LastIndex(mark.Key.Stored, ":")+1:]
			member.Write = &LogicalMemberWrite{Mark: mark, FormatID: logicalFormat, FormatRevision: 1, Cursor: mark.CapturedToken,
				Session: session, Records: f.ordered(snapshot.(*logicalSnapshot).sessions[session])}
			member.Write.Present = keysOf(member.Write.Records)
		}
		round.members = append(round.members, member)
		round.sources = append(round.sources, store.InventorySource{Path: mark.Key.Stored, Identity: mark.Lineage, Token: mark.CapturedToken,
			Client: mark.Key.Client, Container: f.container.Slot})
		return nil
	})
	if err != nil {
		f.t.Fatal(err)
	}
	round.Container = store.InventoryContainer{Capture: capture, Manifest: manifest}
	return round
}

func (f *logicalFixture) ordered(records []LogicalRecord) []LogicalRecord {
	f.t.Helper()
	if f.newer == nil {
		return records
	}
	tx, err := f.core.DB.BeginTx(f.t.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		f.t.Fatal(err)
	}
	defer tx.Rollback()
	records = slices.Clone(records)
	for i := range records {
		counted, _, err := f.usage.RecordRevision(f.t.Context(), tx, sourceid.OpenCode, records[i].Key, records[i].Revision)
		if err != nil {
			f.t.Fatal(err)
		}
		if counted != "" && f.newer(records[i].Revision, counted) {
			records[i].Corrects = counted
		}
	}
	return records
}

func (f *logicalFixture) accept(round logicalRound) {
	f.t.Helper()
	epoch := int64(f.count(`SELECT epoch FROM derived_snapshot_generation`))
	if err := f.core.AcceptInventoryWithContainers(f.t.Context(), round.InventoryID, epoch, round.sources, []store.InventoryContainer{round.Container},
		adaptertest.Clock().Add(time.Duration(f.rounds)*time.Minute)); err != nil {
		f.t.Fatal(err)
	}
}

func (f *logicalFixture) scanWith(rebuild bool) (result LogicalWriteResult, absent int, held bool, err error) {
	f.t.Helper()
	round := f.prepare(rebuild)
	if len(round.members) > 0 {
		if result, err = f.usage.CommitMembers(f.t.Context(), round.LogicalRound, true, round.members); err != nil {
			return result, 0, false, err
		}
	}
	if absent, held, err = f.usage.Complete(f.t.Context(), round.LogicalRound); err != nil {
		return result, 0, false, err
	}
	state := "complete"
	if held {
		if err := f.core.FinishInventory(f.t.Context(), round.InventoryID, state); !errors.Is(err, store.ErrCoverageIncomplete) {
			f.t.Fatalf("a held container completed its inventory: %v", err)
		}
		state = "partial"
	}
	return result, absent, held, f.core.FinishInventory(f.t.Context(), round.InventoryID, state)
}

func (f *logicalFixture) scan(want LogicalWriteResult, wantAbsent int, wantHeld bool) {
	f.t.Helper()
	got, absent, held, err := f.scanWith(false)
	if err != nil || got != want || absent != wantAbsent || held != wantHeld {
		f.t.Fatalf("scan: %+v, %d absent, held %t, %v; want %+v, %d, %t", got, absent, held, err, want, wantAbsent, wantHeld)
	}
}

func (f *logicalFixture) count(query string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.core.DB.QueryRowContext(f.t.Context(), query, args...).Scan(&n); err != nil {
		f.t.Fatal(query, err)
	}
	return n
}

func (f *logicalFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.core.DB.ExecContext(f.t.Context(), query, args...); err != nil {
		f.t.Fatal(query, err)
	}
}

func (f *logicalFixture) total(want int) {
	f.t.Helper()
	if got := f.count(`SELECT coalesce(sum(input_tokens),0) FROM usage_events`); got != want {
		f.t.Fatalf("counted %d input tokens, want %d: %v", got, want, f.rows(`SELECT event_key,session_id,input_tokens,source_path FROM usage_events ORDER BY event_key`))
	}
}

func (f *logicalFixture) rows(query string) []string {
	f.t.Helper()
	return tableRows(f.t, &Service{Store: f.core}, query)
}

// ledger is every row a refused transaction must leave alone.
func (f *logicalFixture) ledger() string {
	f.t.Helper()
	var state []string
	for _, table := range []string{"usage_events", "usage_request_facts", "usage_source_files", "usage_sessions", "usage_correction_evidence",
		"logical_container_registrations", "logical_container_lineages", "inventory_containers", "source_domain_checkpoints", "serving_generation"} {
		rows := f.rows("SELECT * FROM " + table)
		slices.Sort(rows)
		state = append(append(state, table), rows...)
	}
	return strings.Join(state, "\n")
}

func (f *logicalFixture) coverage(state store.ContainerCoverageState, failure store.ContainerFailureKind, members int) store.ContainerCoverage {
	f.t.Helper()
	var got store.ContainerCoverage
	var err error
	// The product budget is 200 ms. A loaded machine gets more attempts.
	for range 200 {
		if got, err = store.ReadContainerCoverage(f.t.Context(), f.root, logicalContainer); err == nil {
			break
		}
	}
	if err != nil || got.State != state || got.Failure != failure || got.Members != members {
		f.t.Fatalf("container coverage %+v, %v; want state %d, failure %q, %d members", got, err, state, failure, members)
	}
	return got
}

// failing aborts one kind of statement until the returned function runs.
func (f *logicalFixture) failing(event string) func() {
	f.t.Helper()
	f.exec(`CREATE TRIGGER synthetic_crash BEFORE ` + event + ` BEGIN SELECT RAISE(ABORT,'synthetic crash'); END`)
	return func() { f.t.Helper(); f.exec(`DROP TRIGGER synthetic_crash`) }
}

// nativeRecord is a record under an identity its client assigned.
func nativeRecord(id string, input int64) LogicalRecord {
	return LogicalRecord{Key: "opencode:" + id, NativeID: id, Revision: fmt.Sprintf("%s-%d", id, input), EventID: id, Model: "fixture-model", At: adaptertest.Clock(),
		Tokens: map[string]int64{"input_tokens": input}}
}

// keysOf is what a complete read of these records lists.
func keysOf(records []LogicalRecord) []string {
	keys := []string{}
	for _, record := range records {
		keys = append(keys, record.Key)
	}
	return keys
}

func superseded(id, revision string) LogicalSuperseded {
	return LogicalSuperseded{Key: "opencode:" + id, Revision: revision}
}

// newer is a record that its caller proved to be newer than a revision.
func newer(record LogicalRecord, than string) LogicalRecord {
	record.Corrects = than
	return record
}

func (f *logicalFixture) pending(thread string) []store.PendingUsageEvidence {
	f.t.Helper()
	tx, err := f.core.DB.BeginTx(f.t.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		f.t.Fatal(err)
	}
	defer tx.Rollback()
	found, err := store.FindPendingUsageEvidence(f.t.Context(), tx, store.UsageEvidenceScope{Client: sourceid.OpenCode, Thread: thread, RangeEnd: math.MaxInt64}, "")
	if err != nil {
		f.t.Fatal(err)
	}
	slices.SortFunc(found, func(a, b store.PendingUsageEvidence) int { return cmp.Compare(a.CandidateKey, b.CandidateKey) })
	return found
}

// The registration, facts, cursors and coverage of the first batch commit
// together, and the round stays incomplete until every member and the
// container are committed.
func TestLogicalUsageFirstBatchIsAtomic(t *testing.T) {
	f := newLogicalFixture(t)
	f.database.sessions = map[string][]LogicalRecord{"a": {nativeRecord("a1", 10), nativeRecord("a2", 20)}, "b": {nativeRecord("b1", 5)}}
	round := f.prepare(false)
	before := f.ledger()
	refuse := func(name string) {
		t.Helper()
		if _, err := f.usage.CommitMembers(t.Context(), round.LogicalRound, true, round.members[:1]); err == nil {
			t.Fatalf("%s: the batch committed", name)
		}
		if f.ledger() != before {
			t.Fatalf("%s: a failed first batch left rows behind", name)
		}
	}
	for _, event := range []string{"INSERT ON logical_container_lineages", "INSERT ON logical_container_registrations", "INSERT ON usage_events",
		"INSERT ON usage_source_files", "INSERT ON usage_sessions", "UPDATE ON source_domain_checkpoints"} {
		restore := f.failing(event)
		refuse(event)
		restore()
	}
	f.database.containerErr = ingest.ErrSourceChanged
	refuse("container revalidation")
	f.database.containerErr, f.database.memberErr = nil, ingest.ErrSourceChanged
	refuse("member revalidation")
	f.database.memberErr = nil

	if result, err := f.usage.CommitMembers(t.Context(), round.LogicalRound, true, round.members[:1]); err != nil || result != (LogicalWriteResult{New: 2}) {
		t.Fatalf("first batch: %+v, %v", result, err)
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM logical_container_registrations WHERE version=1 AND lineage='lineage' AND availability='unproven'`:          1,
		`SELECT count(*) FROM logical_container_lineages`:                                                                                 1,
		`SELECT count(*) FROM usage_events WHERE session_id='a' AND source_offset=-1`:                                                     2,
		`SELECT count(*) FROM usage_source_files WHERE client='opencode' AND source_kind='db-session' AND size=-1 AND adapter_cursor<>''`: 1,
		`SELECT count(*) FROM source_domain_checkpoints WHERE state='complete' AND committed_token=captured_token`:                        1,
		`SELECT count(*) FROM source_domain_checkpoints WHERE state='pending'`:                                                            1,
	} {
		if got := f.count(query); got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
	incomplete := func() {
		t.Helper()
		f.coverage(store.ContainerUnconfirmed, "", 0)
		if err := f.core.FinishInventory(t.Context(), round.InventoryID, "complete"); !errors.Is(err, store.ErrCoverageIncomplete) {
			t.Fatalf("an unfinished first round completed: %v", err)
		}
	}
	incomplete()
	if _, _, err := f.usage.Complete(t.Context(), round.LogicalRound); !errors.Is(err, store.ErrCoverageIncomplete) {
		t.Fatalf("completed without its second member: %v", err)
	}
	if _, err := f.usage.CommitMembers(t.Context(), round.LogicalRound, false, round.members[1:]); err != nil {
		t.Fatal(err)
	}
	incomplete()
	if absent, held, err := f.usage.Complete(t.Context(), round.LogicalRound); err != nil || absent != 0 || held {
		t.Fatalf("completion: %d, %t, %v", absent, held, err)
	}
	if err := f.core.FinishInventory(t.Context(), round.InventoryID, "complete"); err != nil {
		t.Fatal(err)
	}
	f.coverage(store.ContainerCovered, "", 2)
	f.total(35)
	// Another scan with the same content only commits coverage, and a forced
	// one compares every record: neither changes a fact.
	f.scan(LogicalWriteResult{}, 0, false)
	facts := f.rows(`SELECT * FROM usage_events ORDER BY event_key`)
	if result, _, _, err := f.scanWith(true); err != nil || result != (LogicalWriteResult{}) {
		t.Fatalf("replay changed usage: %+v, %v", result, err)
	}
	if got := f.rows(`SELECT * FROM usage_events ORDER BY event_key`); !slices.Equal(got, facts) {
		t.Fatalf("replay rewrote facts: %v -> %v", facts, got)
	}
}

// An empty database is covered without a source, checkpoint or lineage. A
// later process then admits the first members once.
func TestLogicalUsageEmptyDatabaseAdmittedByAnotherProcess(t *testing.T) {
	const marker = "AGENTDECK_TEST_LOGICAL_ROOT"
	first := map[string][]LogicalRecord{"a": {nativeRecord("a1", 10)}, "b": {nativeRecord("b1", 5)}}
	if root := os.Getenv(marker); root != "" {
		f := &logicalFixture{t: t, root: root, registry: logicalRegistry(), database: &logicalDatabase{lineage: "lineage", sessions: first, generation: 10}}
		f.open()
		result, absent, held, err := f.scanWith(false)
		fmt.Printf("answer new=%d corrected=%d absent=%d held=%t error=%v\n", result.New, result.Corrected, absent, held, err)
		return
	}
	f := newLogicalFixture(t)
	f.scan(LogicalWriteResult{}, 0, false)
	if f.database.containerChecks != 1 || f.database.memberCheck != 0 {
		t.Fatalf("empty container: %d container and %d member checks, want 1 and 0", f.database.containerChecks, f.database.memberCheck)
	}
	if n := f.count(`SELECT (SELECT count(*) FROM usage_source_files)+(SELECT count(*) FROM usage_events)+
	  (SELECT count(*) FROM source_domain_checkpoints)+(SELECT count(*) FROM logical_container_lineages)`); n != 0 {
		t.Fatalf("an empty container left %d placeholder rows", n)
	}
	f.coverage(store.ContainerCovered, "", 0)
	other := func(want string) {
		t.Helper()
		command := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLogicalUsageEmptyDatabaseAdmittedByAnotherProcess$")
		command.Env = append(os.Environ(), marker+"="+f.root)
		output, err := command.CombinedOutput()
		if err != nil || !strings.Contains(string(output), "answer "+want+"\n") {
			t.Fatalf("other process: %v, want %s\n%s", err, want, output)
		}
	}
	other("new=2 corrected=0 absent=0 held=false error=<nil>")
	f.total(15)
	f.coverage(store.ContainerCovered, "", 2)
	other("new=0 corrected=0 absent=0 held=false error=<nil>")
	f.total(15)
	if n := f.count(`SELECT count(*) FROM logical_container_lineages`); n != 1 {
		t.Fatalf("admission left %d lineages", n)
	}

	// The slot now has a history. Neither a new empty database nor a second
	// first admission can start it again.
	for name, change := range map[string]func(){
		"observed empty": func() { f.database.state, f.database.sessions = ingest.ObservedEmpty, nil },
		"unknown lineage": func() {
			f.database.state, f.database.sessions, f.database.lineage = ingest.KnownLineage, nil, "invented"
		},
		"admitted again": func() { f.database.state, f.database.sessions = ingest.FirstAdmission, first },
	} {
		t.Run(name, func(t *testing.T) {
			f.t, f.database = t, &logicalDatabase{lineage: "lineage", generation: 100 + f.rounds}
			change()
			round := f.prepare(true)
			before := f.ledger()
			var err error
			if len(round.members) > 0 {
				_, err = f.usage.CommitMembers(t.Context(), round.LogicalRound, true, round.members)
			} else {
				_, _, err = f.usage.Complete(t.Context(), round.LogicalRound)
			}
			if !errors.Is(err, store.ErrContainerEvidence) && !errors.Is(err, store.ErrCoverageConflict) {
				t.Fatalf("the slot started a second history: %v", err)
			}
			if f.ledger() != before {
				t.Fatal("a refused replacement changed the state")
			}
		})
	}
	f.t = t
	f.total(15)
}

// A database emptied by its owner still proves its lineage. The absences,
// proof and coverage commit together, and usage and cursors stay.
func TestLogicalUsageKnownLineageDeletedToZero(t *testing.T) {
	f := newLogicalFixture(t)
	sessions := map[string][]LogicalRecord{"a": {nativeRecord("a1", 10)}, "b": {nativeRecord("b1", 5)}}
	f.database.sessions = sessions
	f.scan(LogicalWriteResult{New: 2}, 0, false)
	counted := f.rows(`SELECT * FROM usage_events ORDER BY event_key`)

	f.database.sessions = nil
	f.database.containerChecks, f.database.memberCheck = 0, 0
	round := f.prepare(false)
	if round.Container.Capture.State != ingest.KnownLineage || len(round.members) != 0 {
		t.Fatalf("capture %+v with %d members", round.Container.Capture, len(round.members))
	}
	before := f.ledger()
	for _, event := range []string{"UPDATE ON usage_source_files", "UPDATE ON logical_container_lineages", "UPDATE ON logical_container_registrations"} {
		restore := f.failing(event)
		if _, _, err := f.usage.Complete(t.Context(), round.LogicalRound); err == nil {
			t.Fatalf("%s: completion succeeded", event)
		}
		restore()
		if f.ledger() != before {
			t.Fatalf("%s: a failed completion left rows behind", event)
		}
	}
	f.database.containerErr = ingest.ErrSourceChanged
	if _, _, err := f.usage.Complete(t.Context(), round.LogicalRound); !errors.Is(err, ingest.ErrSourceChanged) || f.ledger() != before {
		t.Fatalf("a replaced container emptied its lineage: %v", err)
	}
	f.database.containerErr, f.database.containerChecks = nil, 0

	// Each claim names one slot, version, round, epoch and generation.
	for name, change := range map[string]func(*LogicalRound){
		"slot":       func(r *LogicalRound) { r.Container.Capture.ContainerKey = "other" },
		"client":     func(r *LogicalRound) { r.Container.Capture.Client = sourceid.Codex },
		"version":    func(r *LogicalRound) { r.Container.Capture.RegistrationVersion++ },
		"round":      func(r *LogicalRound) { r.InventoryID = "round-0" },
		"generation": func(r *LogicalRound) { r.Container.Capture.Generation = "g0" },
	} {
		stale := round.LogicalRound
		change(&stale)
		if _, _, err := f.usage.Complete(t.Context(), stale); !errors.Is(err, store.ErrCoverageConflict) {
			t.Fatalf("another %s completed the container: %v", name, err)
		}
		if f.ledger() != before {
			t.Fatalf("another %s changed the state", name)
		}
	}
	f.database.containerChecks = 0
	if absent, held, err := f.usage.Complete(t.Context(), round.LogicalRound); err != nil || absent != 2 || held {
		t.Fatalf("completion: %d, %t, %v", absent, held, err)
	}
	if f.database.containerChecks != 1 || f.database.memberCheck != 0 {
		t.Fatalf("%d container and %d member checks, want 1 and 0", f.database.containerChecks, f.database.memberCheck)
	}
	if err := f.core.FinishInventory(t.Context(), round.InventoryID, "complete"); err != nil {
		t.Fatal(err)
	}
	if n := f.count(`SELECT count(*) FROM logical_container_registrations WHERE version=2`); n != 1 {
		t.Fatal("the registration did not advance exactly once")
	}
	f.coverage(store.ContainerCovered, "", 0)
	if got := f.rows(`SELECT * FROM usage_events ORDER BY event_key`); !slices.Equal(got, counted) {
		t.Fatalf("deleted sessions withdrew usage: %v -> %v", counted, got)
	}
	if n := f.count(`SELECT count(*) FROM usage_source_files WHERE changed_at=-2 AND adapter_cursor<>''`); n != 2 {
		t.Fatalf("%d hidden sources kept their cursor, want 2", n)
	}
	// Repeating the empty observation and restoring the sessions adds nothing.
	f.scan(LogicalWriteResult{}, 0, false)
	f.database.sessions = sessions
	f.scan(LogicalWriteResult{}, 0, false)
	if got := f.rows(`SELECT * FROM usage_events ORDER BY event_key`); !slices.Equal(got, counted) {
		t.Fatalf("restored sessions changed usage: %v -> %v", counted, got)
	}
	if n := f.count(`SELECT count(*) FROM usage_source_files WHERE changed_at=0`); n != 2 {
		t.Fatalf("%d restored sources are visible", n)
	}
}

// An epoch minted after acceptance makes the round's writes stale.
func TestLogicalUsageRejectsAnotherEpoch(t *testing.T) {
	f := newLogicalFixture(t)
	f.database.sessions = map[string][]LogicalRecord{"a": {nativeRecord("a1", 10)}}
	round := f.prepare(false)
	if err := f.core.MintDerivedSnapshotEpoch(t.Context()); err != nil {
		t.Fatal(err)
	}
	before := f.ledger()
	if _, err := f.usage.CommitMembers(t.Context(), round.LogicalRound, true, round.members); !errors.Is(err, store.ErrCoverageConflict) || f.ledger() != before {
		t.Fatalf("a round of the old epoch committed: %v", err)
	}
}

// Losing a registered database ends the slot's validity, the round's coverage
// and the revision in one commit. What was last observed and counted stays.
func TestLogicalUsageLostDatabaseKeepsLastObservation(t *testing.T) {
	for _, test := range []struct {
		kind  store.ContainerFailureKind
		state store.ContainerCoverageState
	}{{store.ContainerMissing, store.ContainerUnavailable}, {store.ContainerUnreadable, store.ContainerUnavailable}, {store.ContainerUnproven, store.ContainerUnconfirmed}} {
		t.Run(string(test.kind), func(t *testing.T) {
			f := newLogicalFixture(t)
			f.database.sessions = map[string][]LogicalRecord{"a": {nativeRecord("a1", 10)}, "b": {nativeRecord("b1", 5)}}
			f.scan(LogicalWriteResult{New: 2}, 0, false)
			observed := f.coverage(store.ContainerCovered, "", 2)
			counted := f.rows(`SELECT * FROM usage_events ORDER BY event_key`)

			// The next round admits the database and loses it after one batch.
			round := f.prepare(true)
			if _, err := f.usage.CommitMembers(t.Context(), round.LogicalRound, true, round.members[:1]); err != nil {
				t.Fatal(err)
			}
			failure := store.ContainerFailure{Container: logicalContainer, RegistrationVersion: round.Container.Capture.RegistrationVersion, Kind: test.kind}
			before := f.ledger()
			for _, event := range []string{"UPDATE ON inventory_containers", "UPDATE ON source_domain_checkpoints", "UPDATE ON serving_generation", "UPDATE ON logical_container_registrations"} {
				restore := f.failing(event)
				if err := f.core.InvalidateContainer(t.Context(), round.InventoryID, failure); err == nil {
					t.Fatalf("%s: invalidation succeeded", event)
				}
				restore()
				if f.ledger() != before {
					t.Fatalf("%s: a failed invalidation left rows behind", event)
				}
			}
			revision := f.count(`SELECT revision FROM serving_generation`)
			if err := f.core.InvalidateContainer(t.Context(), round.InventoryID, failure); err != nil {
				t.Fatal(err)
			}
			lost := f.coverage(test.state, test.kind, 2)
			if lost.ObservedAt == "" || lost.ObservedAt != observed.ObservedAt || lost.Lineage != observed.Lineage {
				t.Fatalf("the loss rewrote the last observation: %+v, want %+v", lost, observed)
			}
			if now := f.count(`SELECT revision FROM serving_generation`); lost.Revision <= int64(revision) || lost.Revision > int64(now) {
				t.Fatalf("invalidation is visible in revision %d of %d after %d", lost.Revision, now, revision)
			}
			if n := f.count(`SELECT count(*) FROM source_domain_checkpoints WHERE inventory_id=? AND state='failed'`, round.InventoryID); n != 1 {
				t.Fatalf("%d unfinished members ended, want 1", n)
			}
			if err := f.core.FinishInventory(t.Context(), round.InventoryID, "complete"); !errors.Is(err, store.ErrCoverageIncomplete) {
				t.Fatalf("a lost database completed its inventory: %v", err)
			}
			if err := f.core.FinishInventory(t.Context(), round.InventoryID, "partial"); err != nil {
				t.Fatal(err)
			}
			if got := f.rows(`SELECT * FROM usage_events ORDER BY event_key`); !slices.Equal(got, counted) {
				t.Fatalf("the loss changed usage: %v -> %v", counted, got)
			}
			// It comes back with the same content and counts nothing again.
			f.scan(LogicalWriteResult{}, 0, false)
			f.coverage(store.ContainerCovered, "", 2)
			f.total(15)
		})
	}
}

// A record this entry cannot identify is refused by name, and with it the
// whole member: nothing of it is counted, corrected, detached, held or
// covered. The order of the records makes no difference.
func TestLogicalUsageRefusesUnidentifiedRecords(t *testing.T) {
	unnamed := func(id string, input int64) LogicalRecord {
		record := nativeRecord(id, input)
		record.NativeID = ""
		return record
	}
	renamed, foreign, bare := nativeRecord("m3", 30), nativeRecord("m3", 30), nativeRecord("m3", 30)
	renamed.Key, foreign.Key, bare.Key = "opencode:other", "codex:response:m3", "opencode:"
	for name, test := range map[string]struct {
		records []LogicalRecord
		want    error
	}{
		"no native identity":       {[]LogicalRecord{unnamed("copy", 9)}, ErrLogicalNoNativeID},
		"two representations":      {[]LogicalRecord{unnamed("one", 20), unnamed("copy", 10)}, ErrLogicalNoNativeID},
		"one of them is known":     {[]LogicalRecord{nativeRecord("one", 20), unnamed("copy", 20)}, ErrLogicalNoNativeID},
		"unnamed under a counted":  {[]LogicalRecord{unnamed("m2", 20)}, ErrLogicalNoNativeID},
		"one key twice":            {[]LogicalRecord{nativeRecord("m3", 30), nativeRecord("m3", 30)}, ErrLogicalDuplicateKey},
		"one key, two amounts":     {[]LogicalRecord{nativeRecord("m3", 20), nativeRecord("m3", 10)}, ErrLogicalDuplicateKey},
		"two corrections of one":   {[]LogicalRecord{newer(nativeRecord("m2", 30), "m2-20"), newer(nativeRecord("m2", 40), "m2-20")}, ErrLogicalDuplicateKey},
		"one identity in two keys": {[]LogicalRecord{nativeRecord("m3", 30), renamed}, ErrLogicalDuplicateKey},
		"key of another client":    {[]LogicalRecord{foreign}, ErrLogicalForeignKey},
		"key without an identity":  {[]LogicalRecord{bare}, ErrLogicalForeignKey},
	} {
		for _, reverse := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, reversed %t", name, reverse), func(t *testing.T) {
				f := newLogicalFixture(t)
				f.database.sessions = map[string][]LogicalRecord{"a": {nativeRecord("m1", 10), nativeRecord("m2", 20), nativeRecord("gone", 5)}}
				f.scan(LogicalWriteResult{New: 3}, 0, false)
				// The same read has a new record and a proven correction too.
				read := append([]LogicalRecord{newer(nativeRecord("m1", 11), "m1-10"), nativeRecord("new", 7)}, test.records...)
				if reverse {
					slices.Reverse(read)
				}
				f.database.sessions["a"] = read
				round := f.prepare(false)
				before := f.ledger()
				result, err := f.usage.CommitMembers(t.Context(), round.LogicalRound, true, round.members)
				if !errors.Is(err, test.want) || !errors.Is(err, ErrLogicalWrite) || result != (LogicalWriteResult{}) {
					t.Fatalf("%+v, %v; want %v", result, err, test.want)
				}
				for _, other := range []error{ErrLogicalNoNativeID, ErrLogicalDuplicateKey, ErrLogicalForeignKey} {
					if other != test.want && errors.Is(err, other) {
						t.Fatalf("%v is also %v", err, other)
					}
				}
				if f.ledger() != before {
					t.Fatal("a refused member changed the ledger")
				}
				f.unfinished(round)
				if waits := f.count(`SELECT count(*) FROM usage_correction_evidence`); waits != 0 {
					t.Fatalf("%d refused records wait", waits)
				}
			})
		}
	}
}

// unfinished checks that a round with a refused member covers nothing.
func (f *logicalFixture) unfinished(round logicalRound) {
	f.t.Helper()
	// If nothing of the round committed, its container is not admitted either.
	if _, _, err := f.usage.Complete(f.t.Context(), round.LogicalRound); !errors.Is(err, store.ErrCoverageIncomplete) && !errors.Is(err, store.ErrCoverageConflict) {
		f.t.Fatalf("a round with a refused member completed: %v", err)
	}
	if err := f.core.FinishInventory(f.t.Context(), round.InventoryID, "complete"); !errors.Is(err, store.ErrCoverageIncomplete) {
		f.t.Fatalf("an inventory with a refused member completed: %v", err)
	}
	if err := f.core.FinishInventory(f.t.Context(), round.InventoryID, "partial"); err != nil {
		f.t.Fatal(err)
	}
}

// One view of a database has a native identity in one source. If two have it,
// the second one is refused, whichever is read first, whether they share a
// batch, and whether the counted one is new, unchanged, only has more, or was
// deleted for a while.
func TestLogicalUsageRefusesAnIdentityInTwoSources(t *testing.T) {
	for _, copied := range []string{"a", "z"} {
		for holder, more := range map[string][]LogicalRecord{"new": nil, "unchanged": {}, "appended": {nativeRecord("independent", 4)}, "restored": {}} {
			for _, separate := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s holder, copy in %s, separate %t", holder, copied, separate), func(t *testing.T) {
					f := newLogicalFixture(t)
					original := []LogicalRecord{nativeRecord("m", 9)}
					f.database.sessions["h"] = original
					total := 0
					if holder != "new" {
						f.scan(LogicalWriteResult{New: 1}, 0, false)
						total = 9
					}
					if holder == "restored" {
						delete(f.database.sessions, "h")
						f.scan(LogicalWriteResult{}, 1, false)
					}
					f.database.sessions["h"] = append(original, more...)
					f.database.sessions[copied] = []LogicalRecord{nativeRecord("m", 9), nativeRecord("own", 1)}
					round := f.prepare(false)
					if copied == "a" == (round.members[0].Prepared.Mark.Key.Stored == "opencode:db-session:lineage:h") {
						t.Fatal("the fixture does not read the sources in the intended order")
					}
					batches := [][]LogicalMemberCommit{round.members}
					if separate {
						batches = [][]LogicalMemberCommit{round.members[:1], round.members[1:]}
					}
					// The second source read is refused. An unchanged holder
					// also refuses a copy that is read before it.
					second, admitted, refused := len(batches)-1, false, []int{}
					if holder == "unchanged" && copied == "a" {
						second = 0
					}
					for i, batch := range batches {
						before := f.ledger()
						_, err := f.usage.CommitMembers(t.Context(), round.LogicalRound, !admitted, batch)
						if err == nil {
							admitted = true
							continue
						}
						if refused = append(refused, i); !errors.Is(err, ErrLogicalDuplicateKey) || f.ledger() != before {
							t.Fatalf("batch %d: %v", i, err)
						}
					}
					if !slices.Equal(refused, []int{second}) {
						t.Fatalf("batches %v were refused, want %d", refused, second)
					}
					if n := f.count(`SELECT count(*) FROM usage_events WHERE event_key='opencode:m'`); n > 1 || n == 0 && total != 0 {
						t.Fatalf("the identity is counted %d times", n)
					}
					if n := f.count(`SELECT coalesce(sum(input_tokens),0) FROM usage_events WHERE event_key='opencode:m'`); n != 0 && n != 9 {
						t.Fatalf("the identity counts %d", n)
					}
					f.unfinished(round)

					// The next view has it once, at the original source.
					f.database.sessions[copied] = []LogicalRecord{nativeRecord("own", 1)}
					if _, _, held, err := f.scanWith(false); err != nil || held {
						t.Fatalf("held %t, %v", held, err)
					}
					if got := f.holder("m"); got != "opencode:db-session:lineage:h" {
						t.Fatalf("held by %s", got)
					}
					f.total(9 + 1 + len(more)*4)
					f.coverage(store.ContainerCovered, "", 2)
				})
			}
		}
	}
}

// Identities, not amounts, tell records apart. A source that lost one record
// and has another counts it at once, and two counted ones stay two.
func TestLogicalUsageCountsEveryNativeIdentity(t *testing.T) {
	f := newLogicalFixture(t)
	f.database.sessions["a"] = []LogicalRecord{nativeRecord("old", 9)}
	f.scan(LogicalWriteResult{New: 1}, 0, false)
	f.database.sessions["a"] = []LogicalRecord{nativeRecord("one", 9), nativeRecord("two", 9)}
	f.scan(LogicalWriteResult{New: 2, Detached: 1}, 0, false)
	f.total(27)
	for range 2 {
		if result, _, held, err := f.scanWith(true); err != nil || held || result != (LogicalWriteResult{}) {
			t.Fatalf("replay: %+v, held %t, %v", result, held, err)
		}
	}
	f.total(27)
	f.coverage(store.ContainerCovered, "", 1)
}

// The independent records, the wait, the detached record and the cursor are
// one transaction.
func TestLogicalUsageIndependentRecordsCommitWithTheirCursor(t *testing.T) {
	f := newLogicalFixture(t)
	f.database.sessions = map[string][]LogicalRecord{"a": {nativeRecord("old", 10), nativeRecord("m", 20)}}
	f.scan(LogicalWriteResult{New: 2}, 0, false)
	f.database.sessions["a"] = []LogicalRecord{nativeRecord("m", 25), nativeRecord("free", 7)}
	round := f.prepare(false)
	before := f.ledger()
	for _, event := range []string{"INSERT ON usage_events", "INSERT ON usage_correction_evidence", "UPDATE ON usage_events", "UPDATE ON usage_source_files", "UPDATE ON source_domain_checkpoints"} {
		restore := f.failing(event)
		if _, err := f.usage.CommitMembers(t.Context(), round.LogicalRound, true, round.members); err == nil {
			t.Fatalf("%s: the batch committed", event)
		}
		restore()
		if f.ledger() != before {
			t.Fatalf("%s: a failed batch left rows behind", event)
		}
	}
	if result, err := f.usage.CommitMembers(t.Context(), round.LogicalRound, true, round.members); err != nil || result != (LogicalWriteResult{New: 1, Pending: 1, Detached: 1}) {
		t.Fatalf("batch: %+v, %v", result, err)
	}
	f.total(10 + 20 + 7)
}

// A held record blocks the container's coverage, not the sources a complete
// enumeration no longer lists.
func TestLogicalUsageHeldContainerStillSettlesAbsences(t *testing.T) {
	f := newLogicalFixture(t)
	f.database.sessions = map[string][]LogicalRecord{"a": {nativeRecord("m", 10)}, "b": {nativeRecord("b1", 5)}}
	f.scan(LogicalWriteResult{New: 2}, 0, false)
	observed := f.coverage(store.ContainerCovered, "", 2)
	f.database.sessions = map[string][]LogicalRecord{"a": {nativeRecord("m", 12)}}
	round := f.prepare(false)
	if _, err := f.usage.CommitMembers(t.Context(), round.LogicalRound, true, round.members); err != nil {
		t.Fatal(err)
	}
	before := f.ledger()
	f.database.containerErr = ingest.ErrSourceChanged
	if _, _, err := f.usage.Complete(t.Context(), round.LogicalRound); !errors.Is(err, ingest.ErrSourceChanged) || f.ledger() != before {
		t.Fatalf("a replaced container settled absences: %v", err)
	}
	f.database.containerErr = nil
	if absent, held, err := f.usage.Complete(t.Context(), round.LogicalRound); err != nil || absent != 1 || !held {
		t.Fatalf("completion: %d, %t, %v", absent, held, err)
	}
	f.total(15)
	if n := f.count(`SELECT count(*) FROM usage_source_files WHERE session_id='b' AND changed_at=-2`); n != 1 {
		t.Fatal("the deleted session is still visible")
	}
	if got := f.coverage(store.ContainerCovered, "", 2); got.ObservedAt != observed.ObservedAt {
		t.Fatalf("an unproven round renewed the observation: %+v", got)
	}
	// Once the held session is deleted too, its wait ends with it.
	if err := f.core.FinishInventory(t.Context(), round.InventoryID, "partial"); err != nil {
		t.Fatal(err)
	}
	f.database.sessions = nil
	f.scan(LogicalWriteResult{}, 1, false)
	if left := f.pending("a"); len(left) != 0 {
		t.Fatalf("a deleted session still waits: %+v", left)
	}
	f.total(15)
}

// An older copy of a database brings back values that were corrected since.
// None of them replaces the newer value, moves the record or turns its
// history around, in whichever session the copy holds it.
func TestLogicalUsageKeepsNewerRevisions(t *testing.T) {
	const newest = 40
	f := newLogicalFixture(t)
	f.database.sessions["a"] = []LogicalRecord{nativeRecord("m", 1), nativeRecord("kept", 100)}
	f.scan(LogicalWriteResult{New: 2}, 0, false)
	for i := int64(2); i <= newest; i++ {
		f.database.sessions["a"] = []LogicalRecord{newer(nativeRecord("m", i), fmt.Sprintf("m-%d", i-1)), nativeRecord("kept", 100)}
		f.scan(LogicalWriteResult{Corrected: 1}, 0, false)
	}
	facts := func() []string {
		return f.rows(`SELECT e.*,f.facts_json FROM usage_events e JOIN usage_request_facts f USING(event_key) ORDER BY event_key`)
	}
	spans := func() []string { return f.rows(`SELECT * FROM usage_sessions ORDER BY session_id`) }
	counted, sessions := facts(), spans()
	restore := func(stage string, absent int, result LogicalWriteResult) {
		t.Helper()
		f.scan(result, absent, false)
		if got := facts(); !slices.Equal(got, counted) {
			t.Fatalf("%s changed usage: %v -> %v", stage, counted, got)
		}
		if got := spans(); !slices.Equal(got, sessions) {
			t.Fatalf("%s changed the sessions: %v -> %v", stage, sessions, got)
		}
		f.revision("m", "m-1", fmt.Sprintf("m-%d", newest), true)
		f.revision("m", fmt.Sprintf("m-%d", newest), fmt.Sprintf("m-%d", newest), false)
	}
	for _, old := range []int64{1, newest / 2, newest - 1} {
		f.database.sessions["a"] = []LogicalRecord{nativeRecord("m", old), nativeRecord("kept", 100)}
		restore(fmt.Sprintf("revision %d", old), 0, LogicalWriteResult{})
	}
	// The older copy has it in another session.
	f.database.sessions["b"] = []LogicalRecord{nativeRecord("m", 7)}
	delete(f.database.sessions, "a")
	restore("a move with an older copy", 1, LogicalWriteResult{})
	f.open()
	if result, _, _, err := f.scanWith(true); err != nil || result != (LogicalWriteResult{}) || !slices.Equal(facts(), counted) {
		t.Fatalf("replay of an older copy: %+v, %v", result, err)
	}
	// A value that is proven newer is a correction, and moves the record.
	f.database.sessions["b"] = []LogicalRecord{newer(nativeRecord("m", newest+1), fmt.Sprintf("m-%d", newest))}
	f.scan(LogicalWriteResult{Corrected: 1}, 0, false)
	f.revision("m", fmt.Sprintf("m-%d", newest), fmt.Sprintf("m-%d", newest+1), true)
	f.total(newest + 1 + 100)
	if n := f.count(`SELECT count(*) FROM usage_events WHERE event_key='opencode:m' AND session_id='b' AND source_path LIKE '%:b'`); n != 1 {
		t.Fatal("the correction did not move the record")
	}
}

// What a record counts changes only by a caller's proof that names the counted
// revision. The same key, a proven repetition, an unknown revision and another
// container are no such proof.
func TestLogicalUsageChangesAmountsOnlyByProof(t *testing.T) {
	model := nativeRecord("m", 20)
	model.Model = "other-model"
	output := nativeRecord("m", 20)
	output.Tokens["output_tokens"] = 1
	later := nativeRecord("m", 20)
	later.At, later.EventID, later.TurnIndex = later.At.Add(48*time.Hour), "other", 9
	for name, test := range map[string]struct {
		next    LogicalRecord
		older   []LogicalSuperseded
		want    LogicalWriteResult
		total   int
		counted string
	}{
		"unknown lower amount":       {next: nativeRecord("m", 10), want: LogicalWriteResult{Pending: 1}, total: 20, counted: "m-20"},
		"unknown higher amount":      {next: nativeRecord("m", 30), want: LogicalWriteResult{Pending: 1}, total: 20, counted: "m-20"},
		"unknown amount of a column": {next: output, want: LogicalWriteResult{Pending: 1}, total: 20, counted: "m-20"},
		"unknown model":              {next: model, want: LogicalWriteResult{Pending: 1}, total: 20, counted: "m-20"},
		"the same amount later":      {next: later, total: 20, counted: "m-20"},
		"proof of another revision":  {next: newer(nativeRecord("m", 10), "m-15"), want: LogicalWriteResult{Pending: 1}, total: 20, counted: "m-20"},
		"proven lower":               {next: newer(nativeRecord("m", 10), "m-20"), want: LogicalWriteResult{Corrected: 1}, total: 10, counted: "m-10"},
		"proven higher":              {next: newer(nativeRecord("m", 30), "m-20"), want: LogicalWriteResult{Corrected: 1}, total: 30, counted: "m-30"},
		"known older":                {next: nativeRecord("m", 10), older: []LogicalSuperseded{superseded("m", "m-10")}, total: 20, counted: "m-20"},
	} {
		for place, move := range map[string]func(*logicalFixture) string{
			"in place":        func(*logicalFixture) string { return "a" },
			"another session": func(f *logicalFixture) string { delete(f.database.sessions, "a"); return "b" },
			"another container": func(f *logicalFixture) string {
				f.database.lineage, f.container.Slot = "restored", "restored"
				return "a"
			},
		} {
			t.Run(name+" "+place, func(t *testing.T) {
				f := newLogicalFixture(t)
				f.database.sessions["a"] = []LogicalRecord{nativeRecord("m", 20), nativeRecord("beside", 100)}
				f.scan(LogicalWriteResult{New: 2}, 0, false)
				facts := func() []string {
					return f.rows(`SELECT event_id,event_at,model,turn_index,input_tokens,output_tokens FROM usage_events WHERE event_key='opencode:m'`)
				}
				before := facts()
				session := move(f)
				write := func(next LogicalRecord) LogicalWriteResult {
					t.Helper()
					f.database.sessions[session] = []LogicalRecord{next, nativeRecord("beside", 100), nativeRecord("free", 1000)}
					round := f.prepare(true)
					for i := range round.members {
						round.members[i].Write.Superseded = test.older
					}
					result, err := f.usage.CommitMembers(t.Context(), round.LogicalRound, true, round.members)
					if err != nil {
						t.Fatal(err)
					}
					if _, held, err := f.usage.Complete(t.Context(), round.LogicalRound); err != nil || held != (result.Pending > 0) {
						t.Fatalf("held %t, %v", held, err)
					}
					if err := f.core.FinishInventory(t.Context(), round.InventoryID, map[bool]string{true: "partial", false: "complete"}[result.Pending > 0]); err != nil {
						t.Fatal(err)
					}
					return result
				}
				// Moving the two known records is not what this test counts.
				result := write(test.next)
				if result.New != 1 || result.Pending != test.want.Pending || place == "in place" && (result.Corrected != test.want.Corrected) {
					t.Fatalf("write: %+v, want %+v", result, test.want)
				}
				f.total(test.total + 1100)
				// Only a proof or the same amount in this database moves it.
				proven := test.want.Corrected > 0
				same := test.want.Pending == 0 && len(test.older) == 0
				home := "opencode:db-session:lineage:a"
				if want := map[bool]string{true: "opencode:db-session:" + f.database.lineage + ":" + session, false: home}[proven || same && place != "another container"]; f.holder("m") != want {
					t.Fatalf("held by %s, want %s", f.holder("m"), want)
				}
				f.revision("m", test.next.Revision, test.counted, test.counted != test.next.Revision && len(test.older) > 0)
				if changed := !slices.Equal(facts(), before); changed != (test.total != 20) {
					t.Fatalf("facts %v -> %v", before, facts())
				}
				waits := f.pending(session)
				if len(waits) != test.want.Pending || len(waits) == 1 && (waits[0].CandidateKey != test.next.Key || !slices.Equal(waits[0].OldKeys, []string{"opencode:m"})) {
					t.Fatalf("waits %+v", waits)
				}
				if len(waits) == 0 {
					return
				}
				// The same read decides nothing new. The proof ends the wait.
				f.open()
				if result := write(test.next); result != (LogicalWriteResult{Pending: 1}) {
					t.Fatalf("repeated: %+v", result)
				}
				f.total(1120)
				if again := f.pending(session); len(again) != 1 || again[0].Version != waits[0].Version {
					t.Fatalf("a replay changed the wait: %+v", again)
				}
				if result := write(newer(test.next, "m-20")); result.Corrected != 1 || result.Pending != 0 || len(f.pending(session)) != 0 {
					t.Fatalf("late proof: %+v, %+v", result, f.pending(session))
				}
				f.total(1100 + int(test.next.Tokens["input_tokens"]))
			})
		}
	}
}

// A record moves with its database only: to the source that has it now, once
// the one that held it no longer has it. What it counts stays the same, also
// if the new place is read first.
func TestLogicalUsageMovesWithinItsDatabase(t *testing.T) {
	for _, target := range []string{"a", "z"} {
		for name, leave := range map[string]func(*logicalFixture){
			"left behind": func(f *logicalFixture) { f.database.sessions["h"] = []LogicalRecord{nativeRecord("stays", 1)} },
			"deleted":     func(f *logicalFixture) { delete(f.database.sessions, "h") },
			"detached before": func(f *logicalFixture) {
				f.database.sessions["h"] = []LogicalRecord{nativeRecord("stays", 1)}
				f.scan(LogicalWriteResult{Detached: 1}, 0, false)
			},
			"hidden before": func(f *logicalFixture) {
				delete(f.database.sessions, "h")
				f.scan(LogicalWriteResult{}, 1, false)
			},
		} {
			t.Run(name+", now in "+target, func(t *testing.T) {
				f := newLogicalFixture(t)
				f.database.sessions["h"] = []LogicalRecord{nativeRecord("m", 9), nativeRecord("stays", 1)}
				f.scan(LogicalWriteResult{New: 2}, 0, false)
				leave(f)
				f.database.sessions[target] = []LogicalRecord{nativeRecord("m", 9)}
				for _, rebuild := range []bool{false, false, true, true} {
					if _, _, held, err := f.scanWith(rebuild); err != nil || held {
						t.Fatalf("held %t, %v", held, err)
					}
					if got := f.holder("m"); got != "opencode:db-session:lineage:"+target {
						t.Fatalf("held by %s, want %s", got, target)
					}
					if n := f.count(`SELECT count(*) FROM usage_correction_evidence`); n != 0 {
						t.Fatalf("%d records are detached or wait", n)
					}
					f.total(10)
				}
			})
		}
	}
}

// A source's facts keep the session they were booked to when the source is
// booked to another one. They still belong to it, and still stand for their
// execution thread.
func TestLogicalUsageFindsFactsOfEarlierSessions(t *testing.T) {
	f := newLogicalFixture(t)
	f.database.sessions["a"] = []LogicalRecord{nativeRecord("old", 9), nativeRecord("exec", 5)}
	f.scan(LogicalWriteResult{New: 2}, 0, false)
	write := func(session string, want LogicalWriteResult, present ...string) {
		t.Helper()
		round := f.prepare(true)
		member := &round.members[0]
		member.Write.Session, member.Write.Records, member.Write.Present = session, nil, append([]string{}, present...)
		if result, err := f.usage.CommitMembers(t.Context(), round.LogicalRound, true, round.members); err != nil || result != want {
			t.Fatalf("booked to %s: %+v, %v", session, result, err)
		}
		if _, _, err := f.usage.Complete(t.Context(), round.LogicalRound); err != nil {
			t.Fatal(err)
		}
		if err := f.core.FinishInventory(t.Context(), round.InventoryID, "complete"); err != nil {
			t.Fatal(err)
		}
		f.total(14)
	}
	at := func(attached int) {
		t.Helper()
		if n := f.count(`SELECT count(*) FROM usage_events WHERE session_id='a' AND source_path LIKE '%:a'`); n != attached {
			t.Fatalf("%d records are at their source, want %d", n, attached)
		}
	}
	write("parent1", LogicalWriteResult{Detached: 1}, "opencode:exec")
	at(1)
	write("parent2", LogicalWriteResult{Detached: 1})
	at(0)
	write("parent3", LogicalWriteResult{}, "opencode:old", "opencode:exec")
	at(2)
	write("parent4", LogicalWriteResult{Detached: 1}, "opencode:old")
	at(1)
	if plan := strings.Join(f.rows(`EXPLAIN QUERY PLAN `+strings.ReplaceAll(sourceFactsSQL, "?", "'x'")), "\n"); !strings.Contains(plan, "usage_events_source") {
		t.Fatalf("a source's facts are not found by its index: %s", plan)
	}
}

// A native key carries its contribution through corrections, deletions and a
// move to another session.
func TestLogicalUsageCorrectsUnderTheNativeKey(t *testing.T) {
	f := newLogicalFixture(t)
	f.database.sessions = map[string][]LogicalRecord{"a": {nativeRecord("m1", 10), nativeRecord("m2", 20)}, "b": {nativeRecord("b1", 5)}}
	f.scan(LogicalWriteResult{New: 3}, 0, false)

	f.database.sessions["a"] = []LogicalRecord{newer(nativeRecord("m1", 13), "m1-10")}
	f.scan(LogicalWriteResult{Corrected: 1, Detached: 1}, 0, false)
	f.total(13 + 20 + 5)
	detached := `SELECT count(*) FROM usage_events e JOIN usage_correction_evidence p ON p.client=e.client AND p.kind='detached' AND p.evidence_key=e.event_key
	  WHERE e.event_key='opencode:m2' AND e.source_path GLOB 'detached:opencode:*'`
	if f.count(detached) != 1 {
		t.Fatal("the deleted record was not detached")
	}
	// A complete read lists it again without repeating its values. That alone
	// returns it to its source.
	round := f.prepare(true)
	for i := range round.members {
		if write := round.members[i].Write; write.Session == "a" {
			write.Records, write.Present = nil, []string{"opencode:m1", "opencode:m2"}
		}
	}
	if result, err := f.usage.CommitMembers(t.Context(), round.LogicalRound, true, round.members); err != nil || result != (LogicalWriteResult{}) {
		t.Fatalf("listed record: %+v, %v", result, err)
	}
	if f.count(detached) != 0 || f.count(`SELECT count(*) FROM usage_correction_evidence`) != 0 ||
		f.count(`SELECT count(*) FROM usage_events WHERE event_key='opencode:m2' AND session_id='a' AND input_tokens=20 AND source_path LIKE '%:a'`) != 1 {
		t.Fatal("a record that is present again is still detached")
	}
	if result, _, _, err := f.scanWith(true); err != nil || result != (LogicalWriteResult{Detached: 1}) || f.count(detached) != 1 {
		t.Fatalf("deleted again: %+v, %v", result, err)
	}
	// It returns unchanged, then moves to another session.
	f.database.sessions["a"] = []LogicalRecord{newer(nativeRecord("m1", 13), "m1-10"), nativeRecord("m2", 20)}
	f.scan(LogicalWriteResult{}, 0, false)
	if f.count(detached) != 0 || f.count(`SELECT count(*) FROM usage_correction_evidence`) != 0 {
		t.Fatal("the restored record is still detached")
	}
	f.database.sessions = map[string][]LogicalRecord{"a": {newer(nativeRecord("m1", 13), "m1-10")}, "b": {nativeRecord("b1", 5), newer(nativeRecord("m2", 21), "m2-20")}}
	f.scan(LogicalWriteResult{Corrected: 1, Detached: 1}, 0, false)
	f.total(13 + 21 + 5)
	if got := f.rows(`SELECT session_id,count(*) FROM usage_events GROUP BY session_id ORDER BY session_id`); len(got) != 2 ||
		f.count(`SELECT count(*) FROM usage_events WHERE event_key='opencode:m2' AND session_id='b' AND source_path LIKE '%:b'`) != 1 {
		t.Fatalf("the moved record is counted in %v", got)
	}
	if f.count(`SELECT count(*) FROM usage_sessions WHERE client='opencode'`) != 2 {
		t.Fatal("session spans were not rebuilt")
	}
	// Emptying a session through a move removes its span.
	f.database.sessions = map[string][]LogicalRecord{"a": {}, "b": {nativeRecord("b1", 5), newer(nativeRecord("m1", 14), "m1-13"), newer(nativeRecord("m2", 21), "m2-20")}}
	f.scan(LogicalWriteResult{Corrected: 1, Detached: 1}, 0, false)
	if got := f.rows(`SELECT session_id FROM usage_sessions WHERE client='opencode'`); len(got) != 1 {
		t.Fatalf("session spans %v", got)
	}
}

func TestLogicalUsageWriteContract(t *testing.T) {
	f := newLogicalFixture(t)
	f.database.sessions = map[string][]LogicalRecord{"a": {nativeRecord("m1", 10), nativeRecord("m2", 20)}}
	f.scan(LogicalWriteResult{New: 2}, 0, false)
	f.exec(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
	  VALUES('opencode:codex-key','codex','a','t','2026-12-01T00:00:00Z','model',7,'/codex/a.jsonl',0)`)
	f.exec(`INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,client,source_kind) VALUES('/codex/a.jsonl','file',9,9,'hash','a','codex','transcript')`)
	mark := f.capture(true).members[0].Prepared.Mark
	write := func(change func(*LogicalMemberWrite)) (LogicalWriteResult, error) {
		t.Helper()
		w := LogicalMemberWrite{Mark: mark, FormatID: logicalFormat, FormatRevision: 1, Cursor: "cursor", Session: "a", Present: []string{"opencode:m1", "opencode:m2"}}
		change(&w)
		tx, err := f.core.DB.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		result, err := f.usage.WriteMember(t.Context(), tx, w)
		if err != nil {
			return result, err
		}
		return result, tx.Commit()
	}
	undated, negative, unnamed := nativeRecord("u", 1), nativeRecord("n", -1), nativeRecord("x", 1)
	undated.At, unnamed.Tokens = time.Time{}, map[string]int64{"reasoning_tokens": 1}
	with := func(records ...LogicalRecord) func(*LogicalMemberWrite) {
		return func(w *LogicalMemberWrite) { w.Records, w.Present = records, append(w.Present, keysOf(records)...) }
	}
	before := f.ledger()
	for name, change := range map[string]func(*LogicalMemberWrite){
		"oversized cursor": func(w *LogicalMemberWrite) { w.Cursor = strings.Repeat("c", maxLogicalCursorBytes+1) },
		"no session":       func(w *LogicalMemberWrite) { w.Session = "" },
		"no format":        func(w *LogicalMemberWrite) { w.FormatID = "" },
		"session domain":   func(w *LogicalMemberWrite) { w.Mark.Domain = ingest.DomainSession },
		"path key": func(w *LogicalMemberWrite) {
			w.Mark.Key = sourceid.PathKey(sourceid.OpenCode, sourceid.Transcript, "/x")
		},
		"another lineage":             func(w *LogicalMemberWrite) { w.Mark.Lineage = "other" },
		"negative count":              with(negative),
		"unknown count":               with(unnamed),
		"key another client counts":   with(nativeRecord("codex-key", 1)),
		"no revision":                 with(LogicalRecord{Key: "opencode:m3", NativeID: "m3", At: adaptertest.Clock()}),
		"superseded without a key":    func(w *LogicalMemberWrite) { w.Superseded = []LogicalSuperseded{{"", "old"}} },
		"superseded without its name": func(w *LogicalMemberWrite) { w.Superseded = []LogicalSuperseded{superseded("m1", "")} },
		"superseded but uncounted":    func(w *LogicalMemberWrite) { w.Superseded = []LogicalSuperseded{superseded("m3", "old")} },
		"superseded of a client":      func(w *LogicalMemberWrite) { w.Superseded = []LogicalSuperseded{superseded("codex-key", "old")} },
		"record outside its set":      func(w *LogicalMemberWrite) { w.Records = []LogicalRecord{nativeRecord("m3", 1)} },
		"no complete set":             func(w *LogicalMemberWrite) { w.Present = nil },
	} {
		if _, err := write(change); !errors.Is(err, ErrLogicalWrite) {
			t.Errorf("%s: %v", name, err)
		}
		if f.ledger() != before {
			t.Fatalf("%s changed the ledger", name)
		}
	}
	// Each list refuses a repetition on its own.
	for name, change := range map[string]func(*LogicalMemberWrite){
		"record": func(w *LogicalMemberWrite) {
			w.Records = []LogicalRecord{newer(nativeRecord("m1", 11), "m1-10"), newer(nativeRecord("m1", 12), "m1-10")}
		},
		"present key": func(w *LogicalMemberWrite) { w.Present = append(w.Present, "opencode:m1") },
	} {
		if _, err := write(change); !errors.Is(err, ErrLogicalDuplicateKey) || f.ledger() != before {
			t.Fatalf("repeated %s: %v", name, err)
		}
	}
	// A record that is present without being listed keeps what it counted. An
	// undated one is only reported.
	if result, err := write(func(w *LogicalMemberWrite) {
		w.Records, w.Present = []LogicalRecord{newer(nativeRecord("m1", 11), "m1-10"), undated}, append(w.Present, undated.Key)
	}); err != nil || result != (LogicalWriteResult{Corrected: 1, Undated: 1}) {
		t.Fatalf("changes only: %+v, %v", result, err)
	}
	if n := f.count(`SELECT sum(input_tokens) FROM usage_events WHERE client='opencode' AND source_path=?`, mark.Key.Stored); n != 31 {
		t.Fatalf("the write left %d tokens at the source", n)
	}
	// A counted record keeps its value when a later copy lost its date.
	lost := nativeRecord("m1", 99)
	lost.At = time.Time{}
	if result, err := write(func(w *LogicalMemberWrite) { w.Records = []LogicalRecord{lost} }); err != nil || result != (LogicalWriteResult{Undated: 1}) {
		t.Fatalf("lost date: %+v, %v", result, err)
	}
	f.total(31 + 7)

	tx, err := f.core.DB.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, test := range []struct {
		client       sourceid.Client
		key, counted string
		superseded   bool
	}{{sourceid.OpenCode, "opencode:m1", "m1-11", true}, {sourceid.OpenCode, "opencode:codex-key", "", false}, {sourceid.Codex, "opencode:codex-key", "", false}, {sourceid.OpenCode, "opencode:absent", "", false}} {
		if counted, superseded, err := f.usage.RecordRevision(t.Context(), tx, test.client, test.key, "m1-10"); err != nil || counted != test.counted || superseded != test.superseded {
			t.Errorf("revision of %s/%s: %q, %t, %v", test.client, test.key, counted, superseded, err)
		}
	}
	for _, key := range []string{"/codex/a.jsonl", "opencode:db-session:lineage:absent"} {
		if err := f.usage.MarkAbsent(t.Context(), tx, sourceid.OpenCode, []string{key}); !errors.Is(err, ErrLogicalWrite) {
			t.Errorf("marked %s absent: %v", key, err)
		}
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}

	// Coverage without a write needs the committed source the caller compared.
	f.database.sessions["never"] = nil
	round := f.prepare(true)
	committed, err := f.usage.Members(t.Context(), sourceid.OpenCode, "lineage")
	if err != nil {
		t.Fatal(err)
	}
	current := committed[mark.Key.Stored]
	absent, cursor, format, revision := current, current, current, current
	absent.Absent, cursor.Cursor, format.FormatID, revision.FormatRevision = true, "earlier", "earlier", 7
	before = f.ledger()
	for name, change := range map[string]func(a, never *LogicalMemberCommit){
		"a source nobody wrote":   func(_, never *LogicalMemberCommit) { never.Write, never.Unchanged = nil, &current },
		"neither":                 func(a, _ *LogicalMemberCommit) { a.Write = nil },
		"both":                    func(a, _ *LogicalMemberCommit) { a.Unchanged = &current },
		"an absent source":        func(a, _ *LogicalMemberCommit) { a.Write, a.Unchanged = nil, &absent },
		"another cursor":          func(a, _ *LogicalMemberCommit) { a.Write, a.Unchanged = nil, &cursor },
		"another format":          func(a, _ *LogicalMemberCommit) { a.Write, a.Unchanged = nil, &format },
		"another format revision": func(a, _ *LogicalMemberCommit) { a.Write, a.Unchanged = nil, &revision },
	} {
		members := slices.Clone(round.members)
		change(&members[0], &members[1])
		if _, err := f.usage.CommitMembers(t.Context(), round.LogicalRound, true, members); !errors.Is(err, ErrLogicalWrite) || f.ledger() != before {
			t.Fatalf("covered %s: %v", name, err)
		}
	}
	if _, err := f.usage.CommitMembers(t.Context(), round.LogicalRound, true, nil); !errors.Is(err, ErrLogicalWrite) {
		t.Fatalf("a batch without members: %v", err)
	}
}

// holder is the stored key of the source a record is counted at.
func (f *logicalFixture) holder(id string) string {
	f.t.Helper()
	var source string
	if err := f.core.DB.QueryRowContext(f.t.Context(), `SELECT source_path FROM usage_events WHERE event_key=?`, "opencode:"+id).Scan(&source); err != nil {
		f.t.Fatal(id, err)
	}
	return source
}

// revision checks both answers about a revision of a counted record.
func (f *logicalFixture) revision(key, revision, counted string, superseded bool) {
	f.t.Helper()
	tx, err := f.core.DB.BeginTx(f.t.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		f.t.Fatal(err)
	}
	defer tx.Rollback()
	if got, old, err := f.usage.RecordRevision(f.t.Context(), tx, sourceid.OpenCode, "opencode:"+key, revision); err != nil || got != counted || old != superseded {
		f.t.Fatalf("revision %s of %s: counted %q, superseded %t, %v; want %q, %t", revision, key, got, old, err, counted, superseded)
	}
}

// An older copy of a database can bring back any earlier revision of a
// record. Each one stays known as long as the record is counted.
func TestLogicalUsageRemembersSupersededRevisions(t *testing.T) {
	const corrections = 300
	f := newLogicalFixture(t)
	f.database.sessions = map[string][]LogicalRecord{"a": {nativeRecord("m1", 1), nativeRecord("m2", 5)}, "b": {nativeRecord("b1", 7)}}
	f.scan(LogicalWriteResult{New: 3}, 0, false)
	f.revision("m1", "m1-1", "m1-1", false)
	f.revision("absent", "m1-1", "", false)
	mark := f.capture(true).members[0].Prepared.Mark
	write := func(run func(*sql.Tx) error, records []LogicalRecord, older ...LogicalSuperseded) error {
		t.Helper()
		tx, err := f.core.DB.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err := f.usage.WriteMember(t.Context(), tx, LogicalMemberWrite{Mark: mark, FormatID: logicalFormat, FormatRevision: 1,
			Cursor: "cursor", Session: "a", Records: records, Present: []string{"opencode:m1", "opencode:m2"}, Superseded: older}); err != nil {
			return err
		}
		if run != nil {
			if err := run(tx); err != nil {
				return err
			}
		}
		return tx.Commit()
	}
	for i := int64(2); i <= corrections+1; i++ {
		// The caller names the revision it read. The writer adds it anyway.
		var named []LogicalSuperseded
		if i%2 == 0 {
			named = []LogicalSuperseded{superseded("m1", fmt.Sprintf("m1-%d", i-1)), superseded("m1", fmt.Sprintf("m1-%d", i-1))}
		}
		if err := write(nil, []LogicalRecord{newer(nativeRecord("m1", i), fmt.Sprintf("m1-%d", i-1))}, named...); err != nil {
			t.Fatal(err)
		}
	}
	current := fmt.Sprintf("m1-%d", corrections+1)
	check := func(stage string) {
		t.Helper()
		if n := f.count(`SELECT json_array_length(facts_json,'$.logical_superseded') FROM usage_request_facts WHERE event_key='opencode:m1'`); n != corrections {
			t.Fatalf("%s: %d revisions kept, want %d", stage, n, corrections)
		}
		for i := 1; i <= corrections; i += 23 {
			f.revision("m1", fmt.Sprintf("m1-%d", i), current, true)
		}
		f.revision("m1", fmt.Sprintf("m1-%d", corrections), current, true)
		f.revision("m1", current, current, false)
		f.revision("m1", "m1-unknown", current, false)
		f.revision("m2", "m1-1", "m2-5", false)
		f.total(corrections + 1 + 5 + 7)
	}
	check("corrections")

	// A restored value that is kept out is remembered without a new fact, also
	// for a record another session holds. An undated correction replaces
	// nothing, so what is still counted does not become an older revision.
	if err := write(nil, nil, superseded("m2", "m2-restored"), superseded("b1", "b1-restored")); err != nil {
		t.Fatal(err)
	}
	f.revision("m2", "m2-restored", "m2-5", true)
	f.revision("b1", "b1-restored", "b1-7", true)
	undated := nativeRecord("m2", 6)
	undated.At = time.Time{}
	if err := write(nil, []LogicalRecord{undated}, superseded("m2", "m2-5")); err != nil {
		t.Fatal(err)
	}
	f.revision("m2", "m2-5", "m2-5", false)
	check("restored values")

	// The revisions commit with the facts or not at all.
	before := f.ledger()
	crash := errors.New("synthetic crash")
	if err := write(func(*sql.Tx) error { return crash }, []LogicalRecord{newer(nativeRecord("m2", 9), "m2-5")}, superseded("m2", "m2-other")); !errors.Is(err, crash) || f.ledger() != before {
		t.Fatalf("a refused write changed the ledger: %v", err)
	}
	restore := f.failing(`UPDATE ON usage_request_facts WHEN NEW.facts_json LIKE '%m2-other%'`)
	if err := write(nil, []LogicalRecord{newer(nativeRecord("m2", 9), "m2-5")}, superseded("m2", "m2-other")); err == nil || f.ledger() != before {
		t.Fatalf("facts committed without their revisions: %v", err)
	}
	restore()

	// The record moves to another session, that session disappears, comes back
	// and is compared again from the start.
	last := nativeRecord("m1", corrections+1)
	f.database.sessions = map[string][]LogicalRecord{"a": {nativeRecord("m2", 5)}, "b": {nativeRecord("b1", 7), last}}
	if _, _, _, err := f.scanWith(true); err != nil {
		t.Fatal(err)
	}
	if f.count(`SELECT count(*) FROM usage_events WHERE event_key='opencode:m1' AND session_id='b'`) != 1 {
		t.Fatal("the record did not move")
	}
	check("another session")
	moved := f.database.sessions
	f.database.sessions = map[string][]LogicalRecord{"a": moved["a"]}
	f.scan(LogicalWriteResult{}, 1, false)
	check("absent session")
	f.database.sessions = moved
	for range 2 {
		if _, _, _, err := f.scanWith(true); err != nil {
			t.Fatal(err)
		}
	}
	f.open()
	check("forced replay")
}

// A caller that holds a source view writes through its own handle, which
// never waits. Nothing here falls back to the shared pool.
func TestLogicalUsageWritesThroughAnImpatientHandle(t *testing.T) {
	f := newLogicalFixture(t)
	f.database.sessions = map[string][]LogicalRecord{"a": {nativeRecord("m1", 1)}}
	round := f.prepare(false)
	bounded, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	writer, err := store.OpenExistingCurrent(bounded, f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	usage := NewLogicalUsage(writer, f.registry)
	other, err := f.core.DB.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Rollback()
	if _, err := other.ExecContext(t.Context(), `UPDATE inventory_runs SET state=state WHERE 0`); err != nil {
		t.Fatal(err)
	}
	before := f.ledger()
	busy := func(err error) bool {
		var coded interface{ Code() int }
		return errors.As(err, &coded) && coded.Code()&0xff == 5
	}
	if _, err := usage.Members(t.Context(), sourceid.OpenCode, "lineage"); err != nil {
		t.Fatalf("reading waits for a writer: %v", err)
	}
	if _, err := usage.CommitMembers(t.Context(), round.LogicalRound, true, round.members); !busy(err) || f.ledger() != before {
		t.Fatalf("a batch behind another writer: %v", err)
	}
	if err := other.Rollback(); err != nil {
		t.Fatal(err)
	}
	// The core handle stays usable for nothing else: the pool of the other
	// one is exhausted while the batch and the completion run.
	f.core.DB.SetMaxOpenConns(1)
	held, err := f.core.DB.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := usage.CommitMembers(t.Context(), round.LogicalRound, true, round.members); err != nil {
		t.Fatal(err)
	}
	if _, _, err := usage.Complete(t.Context(), round.LogicalRound); err != nil {
		t.Fatal(err)
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	f.total(1)
}

// The file inventory neither sees database sources nor treats them as missing
// files, and reads nothing at their keys.
func TestFileInventoryIgnoresDatabaseSources(t *testing.T) {
	f := newLogicalFixture(t)
	f.database.sessions = map[string][]LogicalRecord{"a": {nativeRecord("a1", 10)}, "b": {nativeRecord("b1", 5)}}
	f.scan(LogicalWriteResult{New: 2}, 0, false)
	f.database.sessions = map[string][]LogicalRecord{"a": f.database.sessions["a"]}
	f.scan(LogicalWriteResult{}, 1, false)
	s := New(f.core, t.TempDir())
	s.MachineIdentity = func(context.Context) (string, error) { return "test-machine", nil }
	inventory, err := s.Inventory(t.Context())
	if err != nil || len(inventory.Entries)+len(inventory.Removed)+len(inventory.hidden) != 0 || inventory.PendingMissing {
		t.Fatalf("file inventory %+v, %v", inventory, err)
	}
	before := f.ledger()
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, warnings, err := s.Rebuild(t.Context()); err != nil || len(warnings) != 0 {
		t.Fatalf("rebuild: %v, %v", warnings, err)
	}
	if n, err := s.CheckSourceReadability(t.Context()); err != nil || n != 0 {
		t.Fatalf("%d unreadable database sources, %v", n, err)
	}
	if after := f.ledger(); f.count(`SELECT count(*) FROM usage_source_files`) != 2 || strings.Split(before, "serving_generation")[0] != strings.Split(after, "serving_generation")[0] {
		t.Fatalf("a file scan changed database sources:\n%s\n%s", before, after)
	}
}
