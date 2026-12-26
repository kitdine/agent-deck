// Package adaptertest provides a shared black-box contract for ingestion tests.
package adaptertest

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

const (
	sessionID   = "01968abc-1234-7000-8000-000000000001"
	skipSidecar = "等待 T8（claude-compact-usage）任务 2 model-call-discovery 与任务 4 compact-admission：本分支的 ingest.Discover 不发现 Sidecar 来源、用量不读其记录；接入后夹具改用真实布局 <project>/<session>/subagents/model-calls/<name>.jsonl.record"
	SearchTerm  = "fixtureconformance*"
)

func Clock() time.Time {
	return time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
}

// Row is one observable usage event or visible search document.
type Row struct {
	Client, Session, Key, Source, Text string
	Input, Output                      int64
}

type Changes struct {
	Imported, Updated, Replaced, Removed int
}

// Scanner invokes the public domain entry points and observes committed data.
type Scanner struct {
	Scan          func(context.Context, bool) (Changes, error)
	Rows          func(context.Context) ([]Row, error)
	SessionExists func(context.Context, sourceid.Client, string) (bool, error)
	PendingUsage  func(context.Context, sourceid.Client, string) ([]store.PendingUsageEvidence, error)
}

type OpenScanner func(t *testing.T, home, state string) Scanner

type Record struct {
	Number, Revision int
	Text             string
	Input, Output    int64
}

var (
	first  = Record{Number: 1, Revision: 1, Text: "fixtureconformancefirst", Input: 11, Output: 3}
	second = Record{Number: 2, Revision: 1, Text: "fixtureconformancesecond", Input: 22, Output: 6}
)

// Copy represents a physical fixture and the logical key each scanner exposes.
type Copy struct {
	Write   func(*testing.T, ...Record)
	Append  func(*testing.T, ...Record)
	Unknown func(*testing.T)
	Remove  func(*testing.T)
	Key     string
}

type Fixture struct {
	Name         string
	Client       sourceid.Client
	Install      func(*testing.T, string, string) (primary, replica Copy)
	OtherClient  sourceid.Client
	UsageReplica bool // replica wins when both copies exist (usage domain)
	IndexReplica bool // replica wins when both copies exist (session domain)
	// Correction contains the original, amended representation and the usage
	// the adapter can prove. A differing amount may lack revision evidence.
	Correction func(Record) (original, amended Record, input, output int64)
	Skip       string
}

type scenario struct {
	name string
	run  func(*caseRun)
}

// Run runs the same independently isolated scenarios against each adapter.
func Run(t *testing.T, domain ingest.Domain, open OpenScanner, fixtures ...Fixture) {
	t.Helper()
	for _, fixture := range fixtures {
		t.Run(fixture.Name, func(t *testing.T) {
			for _, entry := range []scenario{
				{"UnchangedReplay", (*caseRun).unchangedReplay},
				{"IncrementalEqualsReplay", (*caseRun).incrementalEqualsReplay},
				{"DuplicateOwnerTransfers", (*caseRun).duplicateOwnerTransfers},
				{"MissingThenRestored", (*caseRun).missingThenRestored},
				{"RewritePreservesHistoryAndChecksCorrection", (*caseRun).rewrite},
				{"SameSessionIDAcrossClients", (*caseRun).sameSessionID},
				{"UnrecognizedRetainsPublishedState", (*caseRun).unrecognized},
			} {
				t.Run(entry.name, func(t *testing.T) {
					if fixture.Skip != "" {
						t.Skip(fixture.Skip)
					}
					home, state := isolated(t)
					primary, replica := fixture.Install(t, home, sessionID)
					entry.run(&caseRun{t: t, home: home, scanner: open(t, home, state), domain: domain,
						fixture: fixture, primary: primary, replica: replica})
				})
			}
		})
	}
}

func isolated(t *testing.T) (home, state string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home = filepath.Join(root, "home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	return home, filepath.Join(root, "state")
}

type caseRun struct {
	t                *testing.T
	home             string
	scanner          Scanner
	domain           ingest.Domain
	fixture          Fixture
	primary, replica Copy
}

func (r *caseRun) scan(rebuild bool) Changes {
	r.t.Helper()
	changes, err := r.scanner.Scan(r.t.Context(), rebuild)
	if err != nil {
		r.t.Fatalf("scan (rebuild=%t): %v", rebuild, err)
	}
	return changes
}

func (r *caseRun) rows() []Row {
	r.t.Helper()
	rows, err := r.scanner.Rows(r.t.Context())
	if err != nil {
		r.t.Fatal(err)
	}
	slices.SortFunc(rows, func(a, b Row) int {
		return cmp.Or(cmp.Compare(a.Client, b.Client), cmp.Compare(a.Key, b.Key), cmp.Compare(a.Text, b.Text))
	})
	return rows
}

func (r *caseRun) equal(want []Row) {
	r.t.Helper()
	if got := r.rows(); !slices.Equal(got, want) {
		r.t.Fatalf("published rows = %+v, want %+v", got, want)
	}
}

func (r *caseRun) expect(owner string, records ...Record) []Row {
	r.t.Helper()
	rows := r.rows()
	want := make(map[string]int, len(records))
	for _, record := range records {
		if r.domain == ingest.DomainUsage {
			want[fmt.Sprintf("%d/%d", record.Input, record.Output)]++
		} else {
			want[record.Text]++
		}
	}
	keys := make(map[string]bool)
	for _, row := range rows {
		if row.Client != string(r.fixture.Client) || row.Session != sessionID || owner != "" && row.Source != owner {
			r.t.Fatalf("unexpected client, session or owner: %+v; want %s/%s at %q", row, r.fixture.Client, sessionID, owner)
		}
		if r.domain == ingest.DomainUsage {
			if row.Key == "" || keys[row.Key] {
				r.t.Fatalf("missing or repeated record key: %+v", rows)
			}
			keys[row.Key] = true
			want[fmt.Sprintf("%d/%d", row.Input, row.Output)]--
		} else {
			want[row.Text]--
		}
	}
	for value, balance := range want {
		if balance != 0 {
			r.t.Fatalf("published rows = %+v; mismatch %q (missing=%d) for records %+v", rows, value, balance, records)
		}
	}
	return rows
}

func (r *caseRun) noReplayChanges(changes Changes) {
	r.t.Helper()
	if r.domain == ingest.DomainUsage && changes != (Changes{}) {
		r.t.Fatalf("unchanged forced replay changed usage: %+v", changes)
	}
	// Session rebuild may count the reinsertion of unchanged documents. The
	// visible rows are compared instead of equating that count with a change.
}

func (r *caseRun) unchangedReplay() {
	r.primary.Write(r.t, first, second)
	r.scan(false)
	before := r.expect(r.primary.Key, first, second)
	for range 2 {
		r.noReplayChanges(r.scan(true))
		r.equal(before)
	}
}

func (r *caseRun) incrementalEqualsReplay() {
	r.primary.Write(r.t, first)
	r.scan(false)
	r.expect(r.primary.Key, first)
	r.primary.Append(r.t, second)
	r.scan(false)
	before := r.expect(r.primary.Key, first, second)
	r.noReplayChanges(r.scan(true))
	r.equal(before)
}

func (r *caseRun) duplicateOwnerTransfers() {
	r.primary.Write(r.t, first)
	r.replica.Write(r.t, first)
	r.scan(false)
	owner, survivor := r.primary, r.replica
	if r.domain == ingest.DomainUsage && r.fixture.UsageReplica || r.domain == ingest.DomainSession && r.fixture.IndexReplica {
		owner, survivor = survivor, owner
	}
	before := r.expect(owner.Key, first)
	owner.Remove(r.t)
	r.scan(false)
	after := r.expect(survivor.Key, first)
	if before[0].Key != after[0].Key {
		r.t.Fatalf("replica changed key: %q -> %q", before[0].Key, after[0].Key)
	}
	// Antigravity shares the same logical key across roots. A new record in
	// the surviving file proves the scanner actually switched physical roots.
	survivor.Append(r.t, second)
	r.scan(false)
	r.expect(survivor.Key, first, second)
}

func (r *caseRun) missingThenRestored() {
	r.primary.Write(r.t, first)
	r.scan(false)
	before := r.expect(r.primary.Key, first)
	r.primary.Remove(r.t)
	if changes := r.scan(false); r.domain == ingest.DomainUsage {
		if changes.Removed != 0 {
			r.t.Fatalf("missing usage reported withdrawal: %+v", changes)
		}
		r.expect("", first)
	} else {
		r.expect("")
		found, err := r.scanner.SessionExists(r.t.Context(), r.fixture.Client, sessionID)
		if err != nil || found {
			r.t.Fatalf("removed last copy left visible session metadata: found=%t, error=%v", found, err)
		}
	}
	r.primary.Write(r.t, first)
	r.scan(false)
	r.equal(before)
}

func (r *caseRun) rewrite() {
	original, amended, input, output := r.fixture.Correction(first)
	r.primary.Write(r.t, original, second)
	r.scan(false)
	before := r.expect(r.primary.Key, original, second)
	r.primary.Write(r.t, amended)
	r.scan(true)
	if r.domain == ingest.DomainSession {
		r.expect(r.primary.Key, amended)
		return
	}
	booked := amended
	booked.Input, booked.Output = input, output
	after := r.expect("", booked, second)
	if !slices.EqualFunc(before, after, func(a, b Row) bool { return a.Key == b.Key }) {
		r.t.Fatalf("rewrite replaced historical record keys: %+v -> %+v", before, after)
	}
	detached := sourceid.Detached(sourceid.Key{Client: r.fixture.Client, Stored: r.primary.Key}).Stored
	if !slices.ContainsFunc(after, func(row Row) bool {
		return row.Input == second.Input && row.Output == second.Output && row.Source == detached
	}) {
		r.t.Fatalf("missing record did not detach from its original owner: %+v", after)
	}
}

func (r *caseRun) sameSessionID() {
	foreign := fixtureFor(r.fixture.OtherClient)
	other, _ := foreign.Install(r.t, r.home, sessionID)
	other.Write(r.t, second)
	r.primary.Write(r.t, first)
	r.scan(false)
	initial := r.rows()
	clients := make(map[string]Row)
	for _, row := range initial {
		clients[row.Client] = row
	}
	ours, theirs := clients[string(r.fixture.Client)], clients[string(foreign.Client)]
	if len(initial) != 2 || len(clients) != 2 || ours.Session != sessionID || theirs.Session != sessionID ||
		ours.Source != r.primary.Key || theirs.Source != other.Key {
		r.t.Fatalf("colliding session IDs were not kept separate: %+v", initial)
	}
	r.primary.Remove(r.t)
	r.scan(false)
	after := r.rows()
	want := 1
	if r.domain == ingest.DomainUsage {
		want = 2
	}
	if len(after) != want || !slices.Contains(after, theirs) {
		r.t.Fatalf("removing one client's source changed another client's session: %+v -> %+v", initial, after)
	}
}

func (r *caseRun) unrecognized() {
	r.primary.Write(r.t, first)
	r.scan(false)
	before := r.expect(r.primary.Key, first)
	r.primary.Unknown(r.t)
	for range 2 {
		_, err := r.scanner.Scan(r.t.Context(), false)
		issues := ingest.SourceIssues(err, r.home)
		if len(issues) != 1 || issues[0].Reason != ingest.ReasonSourceFormatUnrecognized || ingest.NeedsRetry(err) {
			r.t.Fatalf("unrecognized generation: issues=%+v, error=%v", issues, err)
		}
		r.equal(before)
	}
	r.primary.Write(r.t, first)
	r.scan(false)
	r.equal(before)
}

// RunCodexRepresentations exercises the native 0.165+ double-write fixture
// through the same scanner while swapping the physical representation.
func RunCodexRepresentations(t *testing.T, domain ingest.Domain, open OpenScanner) {
	t.Helper()
	home, state := isolated(t)
	fixture := fixtureFor(sourceid.Codex)
	primary, _ := fixture.Install(t, home, sessionID)
	run := caseRun{t: t, home: home, domain: domain, fixture: fixture, primary: primary, scanner: open(t, home, state)}
	primary.Write(t, first)
	run.scan(false)
	before := run.expect(primary.Key, first)
	if domain == ingest.DomainUsage && !strings.HasPrefix(before[0].Key, "codex:response:") {
		t.Fatalf("dual write did not retain the native response key: %+v", before)
	}
	compressed := primary.Key + ".zst"
	writeCompressed(t, compressed, read(t, primary.Key))
	primary.Remove(t)
	run.scan(false)
	run.equal(before)
	primary.Write(t, first)
	remove(t, compressed)
	run.scan(false)
	run.equal(before)
}

// RunCodexCorrectionConflict checks that an unresolved correction is retained
// while the public scanner retries the same bytes and admits a later turn.
func RunCodexCorrectionConflict(t *testing.T, open OpenScanner) {
	t.Helper()
	home, state := isolated(t)
	fixture := fixtureFor(sourceid.Codex)
	primary, _ := fixture.Install(t, home, sessionID)
	run := caseRun{t: t, home: home, domain: ingest.DomainUsage, fixture: fixture, primary: primary, scanner: open(t, home, state)}
	pending := func() []store.PendingUsageEvidence {
		t.Helper()
		got, err := run.scanner.PendingUsage(t.Context(), sourceid.Codex, sessionID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	original, amended, _, _ := fixture.Correction(first)
	primary.Write(t, original)
	run.scan(false)
	before := run.expect(primary.Key, original)
	if got := pending(); len(got) != 0 {
		t.Fatalf("original response already has pending evidence: %+v", got)
	}

	primary.Write(t, amended)
	run.scan(true)
	booked := run.expect("", original)
	if booked[0].Key != before[0].Key {
		t.Fatalf("unproved correction changed the original booked key: %+v -> %+v", before, booked)
	}
	run.scanner = open(t, home, state)
	conflicts := pending()
	if len(conflicts) != 1 {
		t.Fatalf("reopening the store found %d pending Codex corrections, want 1", len(conflicts))
	}
	conflict := conflicts[0]
	if conflict.Key == "" || conflict.CandidateKey != before[0].Key || conflict.SourcePath != primary.Key ||
		conflict.RecordFamily != "codex_response" || !slices.Equal(conflict.OldKeys, []string{before[0].Key}) ||
		conflict.Candidate.Input != amended.Input || conflict.Candidate.Output != amended.Output {
		t.Fatalf("pending Codex evidence does not describe the conflicting response: %+v", conflict)
	}
	checkConflict := func() store.PendingUsageEvidence {
		t.Helper()
		got := pending()
		if len(got) != 1 || got[0].Key != conflict.Key || got[0].Candidate != conflict.Candidate {
			t.Fatalf("pending Codex correction = %+v, want the original conflict %+v", got, conflict)
		}
		return got[0]
	}

	run.noReplayChanges(run.scan(true))
	run.equal(booked)
	if retried := checkConflict(); retried.Version != conflict.Version {
		t.Fatalf("same evidence changed the pending revision: %d -> %d", conflict.Version, retried.Version)
	}

	primary.Append(t, second)
	run.scan(false)
	after := run.expect("", original, second)
	if !slices.ContainsFunc(after, func(row Row) bool {
		return row.Key == booked[0].Key && row.Input == original.Input && row.Output == original.Output
	}) {
		t.Fatalf("later turn changed the original booked response: %+v -> %+v", booked, after)
	}
	checkConflict()
}

func fixtureClients() []sourceid.Client {
	return slices.Sorted(maps.Keys(builtinFixtures))
}

func Builtins() []Fixture {
	var fixtures []Fixture
	for _, client := range fixtureClients() {
		fixtures = append(fixtures, fixtureFor(client))
	}
	return fixtures
}

func remove(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	// A fixed mtime allows equal-size rewrites without relying on wall clocks.
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, Clock(), Clock()); err != nil {
		t.Fatal(err)
	}
}

func joinRecords(records []Record, encode func(Record) string) string {
	var out strings.Builder
	for _, record := range records {
		out.WriteString(encode(record))
	}
	return out.String()
}
