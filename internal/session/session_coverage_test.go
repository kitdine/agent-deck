package session

import (
	"context"
	"database/sql"
	"errors"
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

func classifiedCount(t *testing.T, metrics *ingest.Metrics, key string) int64 {
	t.Helper()
	for _, count := range metrics.ClassifiedCounts() {
		if count.Key == key {
			return count.Value
		}
	}
	t.Fatalf("no %s counter", key)
	return 0
}

func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

// acceptAll records every discovered source of f.home as the accepted inventory.
func (f *publicationFixture) acceptAll(id string) []ingest.Source {
	f.t.Helper()
	sources, err := ingest.Discover(f.home)
	if err != nil {
		f.t.Fatal(err)
	}
	var epoch int64
	if err = f.db.DB.QueryRowContext(f.ctx, `SELECT epoch FROM session_index_generation WHERE singleton=1`).Scan(&epoch); err != nil {
		f.t.Fatal(err)
	}
	var inventory []store.InventorySource
	for _, src := range sources {
		if !src.Stable {
			f.t.Skipf("stable file generations unavailable: %#v", src)
		}
		inventory = append(inventory, store.InventorySource{Path: src.Path, Identity: src.Identity, End: src.Size})
	}
	if err = f.db.AcceptInventory(f.ctx, id, epoch, inventory, f.acceptAt); err != nil {
		f.t.Fatal(err)
	}
	return sources
}

// The session domain counts the reads it opens itself by class, and a coverage
// batch only once its block committed.
func TestSessionCoverageMetricsCountOwnReadsAndCoverageBatches(t *testing.T) {
	f := newPublicationFixture(t)
	dir := filepath.Dir(f.a)

	plain := filepath.Join(dir, "c.jsonl")
	writeSessionSource(t, plain, `{"type":"session_meta","payload":{"session_id":"c"}}`, `{"type":"visible_user_prompt","payload":{"text":"cbody"}}`)
	metrics := &ingest.Metrics{}
	result, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{Metrics: metrics})
	if err != nil || result.Sources != 1 || result.Skipped != 2 {
		t.Fatalf("plain scan %+v err=%v", result, err)
	}
	size := fileSize(t, plain)
	// The body once, then the head anchor, the checkpoint digest and the
	// tail anchor of the same complete bytes as verification.
	if got := classifiedCount(t, metrics, "plain_read_bytes"); got != size {
		t.Fatalf("plain_read_bytes=%d, want %d", got, size)
	}
	if got := classifiedCount(t, metrics, "verification_read_bytes"); got != 3*size {
		t.Fatalf("verification_read_bytes=%d, want %d", got, 3*size)
	}
	if got := classifiedCount(t, metrics, "compressed_read_bytes"); got != 0 {
		t.Fatalf("compressed_read_bytes=%d for a plain source", got)
	}

	compressed := filepath.Join(dir, "d.jsonl")
	decoded := `{"type":"session_meta","payload":{"session_id":"d"}}` + "\n" + publicationLine("dbody")
	writeSessionRollout(t, compressed+".zst", decoded)
	metrics = &ingest.Metrics{}
	if result, err = ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{Metrics: metrics}); err != nil || result.Sources != 1 {
		t.Fatalf("compressed scan %+v err=%v", result, err)
	}
	if got, want := classifiedCount(t, metrics, "compressed_read_bytes"), fileSize(t, compressed+".zst"); got != want {
		t.Fatalf("compressed_read_bytes=%d, want %d", got, want)
	}
	if got := classifiedCount(t, metrics, "decompressed_bytes"); got != int64(len(decoded)) {
		t.Fatalf("decompressed_bytes=%d, want %d", got, len(decoded))
	}
	if got := classifiedCount(t, metrics, "plain_read_bytes"); got != 0 {
		t.Fatalf("unchanged plain sources read %d bytes", got)
	}
	if !f.found("dbody") {
		t.Fatal("compressed source not indexed")
	}

	sources := f.acceptAll("unchanged")
	metrics = &ingest.Metrics{}
	result, err = ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{Metrics: metrics, PreparedSources: sources, CoverageInventoryID: "unchanged"})
	if err != nil || result.Skipped != len(sources) {
		t.Fatalf("unchanged scan %+v err=%v", result, err)
	}
	if got := classifiedCount(t, metrics, "session_coverage_batches"); got != 1 {
		t.Fatalf("session_coverage_batches=%d, want 1", got)
	}
	if got := f.committed(); got != len(sources) {
		t.Fatalf("committed coverage %d of %d", got, len(sources))
	}

	// A block that no longer holds rolls back and is not a batch. The
	// per-source scan then confirms the sources instead.
	sources = f.acceptAll("changed")
	f.duringFirstReservation(f.rewrite)
	metrics = &ingest.Metrics{}
	_, err = ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{Metrics: metrics, PreparedSources: sources, CoverageInventoryID: "changed"})
	if err == nil {
		t.Fatal("a rewrite during confirmation was not reported")
	}
	if got := classifiedCount(t, metrics, "session_coverage_batches"); got != 0 {
		t.Fatalf("rolled back block counted: session_coverage_batches=%d", got)
	}
	if got := f.committed(); got != len(sources)-1 {
		t.Fatalf("fallback confirmed %d of %d", got, len(sources))
	}
}

func markSessionReplay(t *testing.T, db *sql.DB, key sourceid.Key, digest string) ingest.ReplayCapture {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err = ingest.MarkReplayWithEvidence(t.Context(), tx, key, ingest.DomainSession, ingest.ReasonEvidence, digest); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return captureSessionReplay(t, db, key)
}

func captureSessionReplay(t *testing.T, db *sql.DB, key sourceid.Key) ingest.ReplayCapture {
	t.Helper()
	capture, err := ingest.CaptureReplay(t.Context(), db, key, "", ingest.DomainSession)
	if err != nil {
		t.Fatal(err)
	}
	return capture
}

// A pending session replay rereads the whole source even when its checkpoint
// is unchanged or only appended to, and completes in the transaction that
// publishes that read. Only the captured generation completes.
func TestSessionReplayRereadsWholeSourceAndCompletesWithCoverage(t *testing.T) {
	f := newPublicationFixture(t)
	key := sourceid.Key{Client: sourceid.Codex, Kind: sourceid.Transcript, Stored: f.a}
	captured := markSessionReplay(t, f.db.DB, key, "one")
	if !captured.Pending() {
		t.Fatal("replay was not registered")
	}

	result, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{})
	if err != nil || result.Skipped != 2 {
		t.Fatalf("scan without replays %+v err=%v", result, err)
	}
	if captureSessionReplay(t, f.db.DB, key) != captured {
		t.Fatal("a scan without the request completed it")
	}

	// An append alone would be read from the cursor.
	f.appendTo(f.a, "aappended")
	metrics := &ingest.Metrics{}
	replays := map[string][]ingest.ReplayCapture{f.a: {captured}}
	result, err = ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{Metrics: metrics, Replays: replays})
	if err != nil || result.Sources != 1 || result.Skipped != 1 {
		t.Fatalf("replay scan %+v err=%v", result, err)
	}
	if got, want := classifiedCount(t, metrics, "plain_read_bytes"), fileSize(t, f.a); got != want {
		t.Fatalf("replay read %d bytes of %d", got, want)
	}
	if captureSessionReplay(t, f.db.DB, key).Pending() {
		t.Fatal("published replay stayed pending")
	}
	if !f.found("aoriginal") || !f.found("aappended") {
		t.Fatal("replay lost documents")
	}

	// A request registered after capture survives the stale capture.
	old := markSessionReplay(t, f.db.DB, key, "two")
	newer := markSessionReplay(t, f.db.DB, key, "three")
	if newer == old {
		t.Fatal("new evidence kept the old generation")
	}
	if _, err = ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{Replays: map[string][]ingest.ReplayCapture{f.a: {old}}}); err != nil {
		t.Fatal(err)
	}
	if got := captureSessionReplay(t, f.db.DB, key); got != newer {
		t.Fatalf("stale capture cleared the newer request: %+v", got)
	}
}

// An unchanged plain source and an unchanged compressed rollout are both read
// again from their start for a pending replay, which the unchanged set must
// not acknowledge either.
func TestSessionReplayRereadsUnchangedPlainAndCompressedSources(t *testing.T) {
	f := newPublicationFixture(t)
	compressed := filepath.Join(filepath.Dir(f.a), "d.jsonl")
	decoded := `{"type":"session_meta","payload":{"session_id":"d"}}` + "\n" + publicationLine("dbody")
	writeSessionRollout(t, compressed+".zst", decoded)
	if _, err := Scan(f.ctx, f.db.DB, f.home); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, path, counter string
		want                int64
	}{
		{"plain", f.b, "plain_read_bytes", fileSize(t, f.b)},
		{"compressed", compressed, "decompressed_bytes", int64(len(decoded))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := sourceid.Key{Client: sourceid.Codex, Kind: sourceid.Transcript, Stored: tc.path}
			captured := markSessionReplay(t, f.db.DB, key, "one")
			sources := f.acceptAll("replay-" + tc.name)
			metrics := &ingest.Metrics{}
			result, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{Metrics: metrics, PreparedSources: sources,
				CoverageInventoryID: "replay-" + tc.name, Replays: map[string][]ingest.ReplayCapture{tc.path: {captured}}})
			if err != nil || result.Sources != 1 || result.Skipped != len(sources)-1 {
				t.Fatalf("replay scan %+v err=%v", result, err)
			}
			if got := classifiedCount(t, metrics, tc.counter); got != tc.want {
				t.Fatalf("%s=%d, want %d", tc.counter, got, tc.want)
			}
			if captureSessionReplay(t, f.db.DB, key).Pending() {
				t.Fatal("replay stayed pending")
			}
			if err = f.db.FinishInventory(f.ctx, "replay-"+tc.name, "complete"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A source that changes inside the publishing batch rolls back alone: its
// replay stays pending with its old projection, and the next round reads it
// again and completes the request.
func TestSessionReplayRollsBackWithChangedBatchAndResumesNextRound(t *testing.T) {
	f := newPublicationFixture(t)
	key := sourceid.Key{Client: sourceid.Codex, Kind: sourceid.Transcript, Stored: f.a}
	captured := markSessionReplay(t, f.db.DB, key, "one")
	f.duringFirstReservation(f.rewrite)
	_, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{Replays: map[string][]ingest.ReplayCapture{f.a: {captured}}})
	if got := f.failedPath(err); got != f.a {
		t.Fatalf("failed %q", got)
	}
	if captureSessionReplay(t, f.db.DB, key) != captured {
		t.Fatal("a rolled back publication completed the replay")
	}
	if !f.found("aoriginal") || f.found("amodified") {
		t.Fatal("rolled back source changed its projection")
	}
	captured = captureSessionReplay(t, f.db.DB, key)
	if _, err = ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{Replays: map[string][]ingest.ReplayCapture{f.a: {captured}}}); err != nil {
		t.Fatal(err)
	}
	if captureSessionReplay(t, f.db.DB, key).Pending() || !f.found("amodified") || f.found("aoriginal") {
		t.Fatal("next round did not resume the replay")
	}
}

// Codex moves an archived rollout. The request of the old path stays pending,
// and neither forces a read of the new path nor keeps the round's coverage
// from completing.
func TestSessionReplayOfArchivedPathDoesNotHoldCoverage(t *testing.T) {
	f := newPublicationFixture(t)
	key := sourceid.Key{Client: sourceid.Codex, Kind: sourceid.Transcript, Stored: f.a}
	captured := markSessionReplay(t, f.db.DB, key, "one")
	archived := filepath.Join(f.home, ".codex", "archived_sessions", "a.jsonl")
	if err := os.MkdirAll(filepath.Dir(archived), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(f.a, archived); err != nil {
		t.Fatal(err)
	}
	sources := f.acceptAll("archived")
	metrics := &ingest.Metrics{}
	_, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{Metrics: metrics, PreparedSources: sources, CoverageInventoryID: "archived",
		Replays: map[string][]ingest.ReplayCapture{f.a: {captured}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := classifiedCount(t, metrics, "plain_read_bytes"); got != 0 {
		t.Fatalf("archived move read %d bytes", got)
	}
	if err = f.db.FinishInventory(f.ctx, "archived", "complete"); err != nil {
		t.Fatalf("leftover replay held coverage: %v", err)
	}
	if captureSessionReplay(t, f.db.DB, key) != captured {
		t.Fatal("the old path's request was completed without a read")
	}
	if !f.found("aoriginal") {
		t.Fatal("moved source lost its projection")
	}
}

// Planning a shared read gives a replayed source its whole range, while the
// unchanged set would otherwise skip every source.
func TestPlanForCoordinatorWithReplaysPlansWholeRange(t *testing.T) {
	f := newPublicationFixture(t)
	key := sourceid.Key{Client: sourceid.Codex, Kind: sourceid.Transcript, Stored: f.a}
	captured := markSessionReplay(t, f.db.DB, key, "one")
	sources, err := ingest.Discover(f.home)
	if err != nil {
		t.Fatal(err)
	}
	skipped := func(replays map[string][]ingest.ReplayCapture) (a, b bool) {
		t.Helper()
		coordinator := ingest.NewCoordinator(sources, ingest.Options{RequirePlans: true})
		defer coordinator.Close()
		if err := PlanForCoordinatorWithReplays(f.ctx, f.db.DB, f.home, sources, coordinator, nil, replays); err != nil {
			t.Fatal(err)
		}
		a, errA := coordinator.SkippedSource(f.a, ingest.ConsumerSession)
		b, errB := coordinator.SkippedSource(f.b, ingest.ConsumerSession)
		if err := errors.Join(errA, errB); err != nil {
			t.Fatal(err)
		}
		return a, b
	}
	if a, b := skipped(nil); !a || !b {
		t.Fatalf("unchanged sources planned: a=%v b=%v", !a, !b)
	}
	if a, b := skipped(map[string][]ingest.ReplayCapture{f.a: {captured}}); a || !b {
		t.Fatalf("replay plan: a skipped=%v b skipped=%v", a, b)
	}
}

const logicalSessionFormatID = "claude-db-fixture"

// logicalSessionRegistry adds a database format of a client the session index
// accepts, serving the given domains.
func logicalSessionRegistry(client sourceid.Client, id string, domains ...ingest.Domain) *ingest.Registry {
	revisions := map[ingest.Domain]ingest.Revision{}
	for _, domain := range domains {
		revisions[domain] = ingest.Revision{Current: 1, CompatibleSince: 1}
	}
	return ingest.MustRegistry(append(ingest.DefaultRegistry().Formats(), ingest.Format{
		ID: id, Client: client, Kind: sourceid.DBSession, Domains: domains, FullOnChange: true, Revisions: revisions,
		UsageFamily: func(ingest.FactIdentity) ingest.RecordFamily {
			return ingest.RecordFamily{Name: "fixture-record", Stability: ingest.StableKey}
		},
	})...)
}

// sessionDatabase is a synthetic database container whose sessions hold
// visible prompts. A capture freezes them.
type sessionDatabase struct {
	client, format, lineage string
	generation              int
	sessions                map[string][]string
	admitted                bool
	// memberErr fails the revalidation of the named session.
	memberErr map[string]error
}

type sessionSnapshot struct {
	*sessionDatabase
	generation string
	sessions   map[string][]string
}

func (d *sessionDatabase) capture() (*sessionSnapshot, ingest.ContainerCapture) {
	d.generation++
	snapshot := &sessionSnapshot{sessionDatabase: d, generation: fmt.Sprintf("g%d", d.generation), sessions: maps.Clone(d.sessions)}
	state, lineage := ingest.KnownLineage, d.lineage
	switch {
	case d.admitted:
	case len(d.sessions) == 0:
		state, lineage = ingest.ObservedEmpty, ""
	default:
		state = ingest.FirstAdmission
	}
	return snapshot, ingest.ContainerCapture{Client: sourceid.Client(d.client), ContainerKey: "fixture", FormatID: d.format, FormatRevision: 1,
		Generation: snapshot.generation, ProjectionDigest: "projection", State: state, Lineage: lineage,
		ObjectProof: []byte("object"), AdapterProof: []byte("adapter")}
}

func (s *sessionSnapshot) key(id string) sourceid.Key {
	key, err := sourceid.LogicalKey(sourceid.Client(s.client), sourceid.DBSession, s.lineage, id)
	if err != nil {
		panic(err)
	}
	return key
}

func (s *sessionSnapshot) Enumerate(_ context.Context, domain ingest.Domain, visit func(ingest.LogicalMark) error) (ingest.DomainManifest, error) {
	var marks []ingest.LogicalMark
	for _, id := range slices.Sorted(maps.Keys(s.sessions)) {
		mark := ingest.LogicalMark{Key: s.key(id), Domain: domain, Lineage: s.lineage, Generation: s.generation, CapturedToken: "t|" + strings.Join(s.sessions[id], "|")}
		if err := visit(mark); err != nil {
			return ingest.DomainManifest{}, err
		}
		marks = append(marks, mark)
	}
	return ingest.NewDomainManifest(domain, marks), nil
}

func (s *sessionSnapshot) Read(_ context.Context, mark ingest.LogicalMark, _ ingest.Cursor) (ingest.Prepared, error) {
	return ingest.Prepared{Mark: mark, VerifiedToken: mark.CapturedToken}, nil
}

func (s *sessionSnapshot) Revalidate(_ context.Context, mark ingest.LogicalMark, _ ingest.Prepared) error {
	return s.memberErr[mark.Key.Stored[strings.LastIndex(mark.Key.Stored, ":")+1:]]
}

func (s *sessionSnapshot) RevalidateContainer(context.Context, ingest.ContainerCapture, ingest.DomainManifest) error {
	return nil
}

func (s *sessionSnapshot) Close() error { return nil }

type logicalSessionFixture struct {
	t        *testing.T
	state    string
	index    *store.Store
	sessions *LogicalSessions
	registry *ingest.Registry
	database *sessionDatabase
	rounds   int
}

func newLogicalSessionFixture(t *testing.T, registry *ingest.Registry, client sourceid.Client, format string) *logicalSessionFixture {
	t.Helper()
	state := t.TempDir()
	index, err := store.OpenSessions(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { index.Close() })
	return &logicalSessionFixture{t: t, state: state, index: index, registry: registry, sessions: NewLogicalSessions(index, registry),
		database: &sessionDatabase{client: string(client), format: format, lineage: "lineage", sessions: map[string][]string{}}}
}

type logicalSessionPlan struct {
	round   LogicalSessionRound
	members []LogicalSessionCommit
	sources []store.InventorySource
}

// plan captures the database, compares each member with its committed cursor
// and accepts the round's inventory.
func (f *logicalSessionFixture) plan(replays map[string][]ingest.ReplayCapture) logicalSessionPlan {
	f.t.Helper()
	ctx := f.t.Context()
	snapshot, capture := f.database.capture()
	f.rounds++
	plan := logicalSessionPlan{round: LogicalSessionRound{InventoryID: fmt.Sprintf("logical-%d", f.rounds), Snapshot: snapshot, Replays: replays}}
	committed, err := f.sessions.Members(ctx, capture.Client, capture.Lineage)
	if err != nil {
		f.t.Fatal(err)
	}
	manifest, err := snapshot.Enumerate(ctx, ingest.DomainSession, func(mark ingest.LogicalMark) error {
		prepared, err := snapshot.Read(ctx, mark, ingest.Cursor{})
		if err != nil {
			return err
		}
		member := LogicalSessionCommit{Prepared: prepared}
		if previous, found := committed[mark.Key.Stored]; found && previous.AdapterCursor == mark.CapturedToken {
			member.Unchanged = &previous
		} else {
			id := mark.Key.Stored[strings.LastIndex(mark.Key.Stored, ":")+1:]
			result := Result{Metadata: Metadata{Client: f.database.client, SessionID: id, FirstAt: "2026-12-24T00:00:00Z", LastAt: "2026-12-24T00:00:01Z"}}
			for _, text := range snapshot.sessions[id] {
				result.Documents = append(result.Documents, Document{Client: f.database.client, SessionID: id, Kind: "user_prompt", Text: text, EventAt: "2026-12-24T00:00:00Z"})
			}
			member.Write = &LogicalSessionWrite{Mark: mark, FormatID: f.database.format, FormatRevision: 1, Cursor: mark.CapturedToken, Results: []Result{result}}
		}
		plan.members = append(plan.members, member)
		plan.sources = append(plan.sources, store.InventorySource{Path: mark.Key.Stored, Identity: mark.Lineage, Token: mark.CapturedToken,
			Client: mark.Key.Client, Container: capture.ContainerKey})
		return nil
	})
	if err != nil {
		f.t.Fatal(err)
	}
	plan.round.Container = store.InventoryContainer{Capture: capture, Manifest: manifest}
	var epoch int64
	if err = f.index.DB.QueryRowContext(ctx, `SELECT epoch FROM session_index_generation WHERE singleton=1`).Scan(&epoch); err != nil {
		f.t.Fatal(err)
	}
	if err = f.index.AcceptInventoryWithContainers(ctx, plan.round.InventoryID, epoch, plan.sources,
		[]store.InventoryContainer{plan.round.Container}, time.Now().Add(time.Duration(f.rounds)*time.Minute)); err != nil {
		f.t.Fatal(err)
	}
	return plan
}

// run commits a planned round and finishes its inventory.
func (f *logicalSessionFixture) run(plan logicalSessionPlan) (absent int, err error) {
	f.t.Helper()
	if len(plan.members) > 0 {
		if err = f.sessions.CommitMembers(f.t.Context(), plan.round, true, plan.members); err != nil {
			return 0, err
		}
	}
	if absent, err = f.sessions.Complete(f.t.Context(), plan.round); err != nil {
		return 0, err
	}
	f.database.admitted = f.database.admitted || plan.round.Container.Capture.State != ingest.ObservedEmpty
	return absent, f.index.FinishInventory(f.t.Context(), plan.round.InventoryID, "complete")
}

func (f *logicalSessionFixture) count(query string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.index.DB.QueryRowContext(f.t.Context(), query, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *logicalSessionFixture) found(query string) bool {
	f.t.Helper()
	docs, err := Search(f.t.Context(), f.index.DB, query)
	if err != nil {
		f.t.Fatal(err)
	}
	return len(docs) > 0
}

// A dual-domain database projects its sessions into search. The projection,
// cursor, coverage and replay completion of a member commit together, and a
// complete enumeration removes only what it no longer lists.
func TestLogicalSessionsCommitProjectionCursorAndCoverageTogether(t *testing.T) {
	registry := logicalSessionRegistry(sourceid.Claude, logicalSessionFormatID, ingest.DomainUsage, ingest.DomainSession)
	f := newLogicalSessionFixture(t, registry, sourceid.Claude, logicalSessionFormatID)
	f.database.sessions["s1"] = []string{"alphaprompt"}
	f.database.sessions["s2"] = []string{"betaprompt"}
	if _, err := f.run(f.plan(nil)); err != nil {
		t.Fatal(err)
	}
	if !f.found("alphaprompt") || !f.found("betaprompt") {
		t.Fatal("logical projection not searchable")
	}
	if got := f.count(`SELECT count(*) FROM session_logical_cursors WHERE client='claude' AND lineage='lineage'`); got != 2 {
		t.Fatalf("%d cursors", got)
	}
	if got := f.count(`SELECT count(*) FROM session_sources s JOIN session_logical_cursors c ON c.source_key=s.source_path AND c.lineage=s.identity WHERE s.identity='lineage'`); got != 2 {
		t.Fatalf("%d logical source rows", got)
	}
	coverage, err := f.index.ReadSourceCoverage(t.Context())
	if err != nil || coverage.State != "complete" || coverage.Committed != 2 {
		t.Fatalf("coverage %+v err=%v", coverage, err)
	}

	// s1 is unchanged and keeps its replay; s2 is rewritten and completes its
	// own; s3 is new.
	snapshot, _ := f.database.capture()
	s1, s2 := snapshot.key("s1"), snapshot.key("s2")
	pending1 := markSessionReplay(t, f.index.DB, s1, "one")
	pending2 := markSessionReplay(t, f.index.DB, s2, "one")
	f.database.sessions["s2"] = []string{"gammaprompt"}
	f.database.sessions["s3"] = []string{"deltaprompt"}
	plan := f.plan(map[string][]ingest.ReplayCapture{s1.Stored: {pending1}, s2.Stored: {pending2}})
	unchanged := 0
	for _, member := range plan.members {
		if member.Unchanged != nil {
			unchanged++
		}
	}
	if unchanged != 1 {
		t.Fatalf("%d unchanged members", unchanged)
	}
	if _, err := f.run(plan); err != nil {
		t.Fatal(err)
	}
	if f.found("betaprompt") || !f.found("gammaprompt") || !f.found("deltaprompt") || !f.found("alphaprompt") {
		t.Fatal("rewritten member kept its old projection")
	}
	if captureSessionReplay(t, f.index.DB, s2).Pending() {
		t.Fatal("written member left its replay pending")
	}
	if captureSessionReplay(t, f.index.DB, s1) != pending1 {
		t.Fatal("unchanged member completed a replay without a read")
	}

	delete(f.database.sessions, "s2")
	absent, err := f.run(f.plan(nil))
	if err != nil || absent != 1 {
		t.Fatalf("absent=%d err=%v", absent, err)
	}
	if f.found("gammaprompt") || !f.found("deltaprompt") {
		t.Fatal("absence removed the wrong projection")
	}
	if got := f.count(`SELECT count(*) FROM session_logical_cursors WHERE source_key=?`, s2.Stored); got != 0 {
		t.Fatal("absent member kept its cursor")
	}
	if got := f.count(`SELECT count(*) FROM session_sources WHERE source_path=?`, s2.Stored); got != 0 {
		t.Fatal("absent member kept its source row")
	}
}

// A member that changed after its capture fails its whole batch. Nothing of
// the batch is projected, covered or completed, and the next round continues
// from the cursor that was committed before.
func TestLogicalSessionsBatchRollsBackAndNextRoundResumes(t *testing.T) {
	registry := logicalSessionRegistry(sourceid.Claude, logicalSessionFormatID, ingest.DomainUsage, ingest.DomainSession)
	f := newLogicalSessionFixture(t, registry, sourceid.Claude, logicalSessionFormatID)
	f.database.sessions["s1"] = []string{"alphaprompt"}
	f.database.sessions["s2"] = []string{"betaprompt"}
	if _, err := f.run(f.plan(nil)); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := f.database.capture()
	s1 := snapshot.key("s1")
	before, err := f.sessions.Members(t.Context(), sourceid.Claude, "lineage")
	if err != nil {
		t.Fatal(err)
	}
	pending := markSessionReplay(t, f.index.DB, s1, "one")
	f.database.sessions["s1"] = []string{"alphaprompt", "epsilonprompt"}
	f.database.sessions["s2"] = []string{"zetaprompt"}
	f.database.memberErr = map[string]error{"s2": ingest.ErrSourceChanged}
	plan := f.plan(map[string][]ingest.ReplayCapture{s1.Stored: {pending}})
	if err := f.sessions.CommitMembers(t.Context(), plan.round, true, plan.members); !errors.Is(err, ingest.ErrSourceChanged) {
		t.Fatalf("changed member committed: %v", err)
	}
	if f.found("epsilonprompt") || f.found("zetaprompt") || !f.found("betaprompt") {
		t.Fatal("rolled back batch changed the projection")
	}
	if captureSessionReplay(t, f.index.DB, s1) != pending {
		t.Fatal("rolled back batch completed a replay")
	}
	after, err := f.sessions.Members(t.Context(), sourceid.Claude, "lineage")
	if err != nil || !maps.Equal(before, after) {
		t.Fatalf("rolled back batch moved cursors: %+v -> %+v err=%v", before, after, err)
	}
	if err := f.index.FinishInventory(t.Context(), plan.round.InventoryID, "complete"); !errors.Is(err, store.ErrCoverageIncomplete) {
		t.Fatalf("rolled back round finished complete: %v", err)
	}
	f.database.memberErr = nil
	if _, err := f.run(f.plan(map[string][]ingest.ReplayCapture{s1.Stored: {captureSessionReplay(t, f.index.DB, s1)}})); err != nil {
		t.Fatal(err)
	}
	if !f.found("epsilonprompt") || !f.found("zetaprompt") || f.found("betaprompt") || captureSessionReplay(t, f.index.DB, s1).Pending() {
		t.Fatal("next round did not resume")
	}
}

// The write entry keeps the privacy boundary and never takes over a key.
func TestLogicalSessionsRefuseUnapprovedAndForeignWrites(t *testing.T) {
	registry := logicalSessionRegistry(sourceid.Claude, logicalSessionFormatID, ingest.DomainUsage, ingest.DomainSession)
	f := newLogicalSessionFixture(t, registry, sourceid.Claude, logicalSessionFormatID)
	f.database.sessions["s1"] = []string{"alphaprompt"}
	plan := f.plan(nil)
	write := plan.members[0].Write
	write.Results[0].Documents[0].Kind = "tool_output"
	if err := f.sessions.CommitMembers(t.Context(), plan.round, true, plan.members); !errors.Is(err, ErrLogicalSessionWrite) {
		t.Fatalf("unapproved document: %v", err)
	}
	write.Results[0].Documents[0].Kind = "user_prompt"
	write.Results[0].Client = "codex"
	if err := f.sessions.CommitMembers(t.Context(), plan.round, true, plan.members); !errors.Is(err, ErrLogicalSessionWrite) {
		t.Fatalf("foreign result: %v", err)
	}
	write.Results[0].Client = "claude"
	if err := f.sessions.CommitMembers(t.Context(), plan.round, true, plan.members); err != nil {
		t.Fatal(err)
	}
	// Another lineage cannot rewrite the committed key.
	tx, err := f.index.DB.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	foreign := *write
	foreign.Mark.Lineage = "other"
	if err := f.sessions.writeMember(t.Context(), tx, foreign); !errors.Is(err, ErrLogicalSessionWrite) {
		t.Fatalf("foreign lineage: %v", err)
	}
	if got := f.count(`SELECT count(*) FROM session_documents`); got != 1 {
		t.Fatalf("%d documents after refused writes", got)
	}
}

// File inventory never treats a database projection as a missing file, and
// it does not keep the unchanged set or doctor from passing.
func TestLogicalSessionsSurviveFileInventory(t *testing.T) {
	registry := logicalSessionRegistry(sourceid.Claude, logicalSessionFormatID, ingest.DomainUsage, ingest.DomainSession)
	f := newLogicalSessionFixture(t, registry, sourceid.Claude, logicalSessionFormatID)
	f.database.sessions["s1"] = []string{"alphaprompt"}
	if _, err := f.run(f.plan(nil)); err != nil {
		t.Fatal(err)
	}
	// Fact repair reads files; a database source has none to read.
	if repairs, err := repairSources(t.Context(), f.index.DB); err != nil || len(repairs) != 0 {
		t.Fatalf("fact repair selected %d database sources: %v", len(repairs), err)
	}
	home := t.TempDir()
	path := filepath.Join(home, ".codex", "sessions", "a.jsonl")
	writeSessionSource(t, path, `{"type":"session_meta","payload":{"session_id":"a"}}`, `{"type":"visible_user_prompt","payload":{"text":"filebody"}}`)
	if _, err := Scan(t.Context(), f.index.DB, home); err != nil {
		t.Fatal(err)
	}
	if !f.found("alphaprompt") || !f.found("filebody") {
		t.Fatal("file scan removed the logical projection")
	}
	sources, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	if unchanged, err := PreparedSourcesUnchanged(t.Context(), f.index.DB, home, sources); err != nil || !unchanged {
		t.Fatalf("logical projection broke the unchanged set: %v %v", unchanged, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(t.Context(), f.index.DB, home); err != nil {
		t.Fatal(err)
	}
	if !f.found("alphaprompt") || f.found("filebody") {
		t.Fatal("removal of a file touched the logical projection")
	}
	health, err := CheckHealth(t.Context(), f.state, true)
	if err != nil || health.UnreadableSources != 0 {
		t.Fatalf("doctor %+v err=%v", health, err)
	}
}

// OpenCode and every other usage-only database have no session-domain
// container, member, coverage, cursor or projection.
func TestLogicalSessionsUsageOnlyDatabaseLeavesNoPlaceholder(t *testing.T) {
	const usageOnly = "opencode-usage-fixture"
	registry := logicalSessionRegistry(sourceid.OpenCode, usageOnly, ingest.DomainUsage)
	f := newLogicalSessionFixture(t, registry, sourceid.OpenCode, usageOnly)
	f.database.sessions["s1"] = []string{"alphaprompt"}
	snapshot, capture := f.database.capture()
	var marks []ingest.LogicalMark
	manifest, err := snapshot.Enumerate(t.Context(), ingest.DomainSession, func(mark ingest.LogicalMark) error {
		marks = append(marks, mark)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	container := store.InventoryContainer{Capture: capture, Manifest: manifest}
	if got := LogicalContainersFor(registry, []store.InventoryContainer{container}); len(got) != 0 {
		t.Fatalf("usage-only container kept: %+v", got)
	}
	dual := container
	dual.Capture.FormatID = logicalSessionFormatID
	both := logicalSessionRegistry(sourceid.Claude, logicalSessionFormatID, ingest.DomainUsage, ingest.DomainSession)
	if got := LogicalContainersFor(both, []store.InventoryContainer{container, dual}); len(got) != 1 || got[0].Capture.FormatID != logicalSessionFormatID {
		t.Fatalf("dual-domain filter %+v", got)
	}
	round := LogicalSessionRound{InventoryID: "usage-only", Container: container, Snapshot: snapshot}
	prepared, _ := snapshot.Read(t.Context(), marks[0], ingest.Cursor{})
	member := LogicalSessionCommit{Prepared: prepared, Write: &LogicalSessionWrite{Mark: marks[0], FormatID: usageOnly, FormatRevision: 1,
		Results: []Result{{Metadata: Metadata{Client: "opencode", SessionID: "s1"}}}}}
	if err := f.sessions.CommitMembers(t.Context(), round, true, []LogicalSessionCommit{member}); !errors.Is(err, ErrLogicalSessionUnserved) {
		t.Fatalf("usage-only commit: %v", err)
	}
	if _, err := f.sessions.Complete(t.Context(), round); !errors.Is(err, ErrLogicalSessionUnserved) {
		t.Fatalf("usage-only completion: %v", err)
	}
	// The session round accepts what the filter leaves: nothing of it.
	var epoch int64
	if err := f.index.DB.QueryRow(`SELECT epoch FROM session_index_generation WHERE singleton=1`).Scan(&epoch); err != nil {
		t.Fatal(err)
	}
	if err := f.index.AcceptInventoryWithContainers(t.Context(), "usage-only", epoch, nil,
		LogicalContainersFor(registry, []store.InventoryContainer{container}), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := f.index.FinishInventory(t.Context(), "usage-only", "complete"); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`SELECT count(*) FROM inventory_containers`,
		`SELECT count(*) FROM source_domain_checkpoints`,
		`SELECT count(*) FROM session_logical_cursors`,
		`SELECT count(*) FROM session_sources`,
		`SELECT count(*) FROM session_metadata`,
		`SELECT count(*) FROM session_documents`,
	} {
		if got := f.count(query); got != 0 {
			t.Fatalf("%s = %d", query, got)
		}
	}
}

// A database commit on another connection invalidates the deletion plan the
// file writer sampled; the writer falls back to the path delete.
func TestSessionRereadPlanInvalidatedByLogicalCommit(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	index := openRereadFixture(t, home, filepath.Join(root, "state"), 2)
	path := filepath.Join(home, ".codex", "sessions", "session-00.jsonl")
	other := filepath.Join(home, ".codex", "sessions", "session-01.jsonl")
	w := &sessionWriter{ctx: t.Context(), db: index.DB, home: home}
	w.rereads = capturedRereadFixture(w.ctx, w.db, []source{{path: path}, {path: other}}, 100)
	t.Cleanup(func() {
		w.abort()
		w.rereads.close()
	})
	if w.rereads.rows == nil {
		t.Fatal("no sampled plan")
	}
	registry := logicalSessionRegistry(sourceid.Claude, logicalSessionFormatID, ingest.DomainUsage, ingest.DomainSession)
	f := &logicalSessionFixture{t: t, index: index, registry: registry, sessions: NewLogicalSessions(index, registry),
		database: &sessionDatabase{client: "claude", format: logicalSessionFormatID, lineage: "lineage", sessions: map[string][]string{"s1": {"alphaprompt"}}}}
	if _, err := f.run(f.plan(nil)); err != nil {
		t.Fatal(err)
	}
	writeRereadFixture(t, path, "session-00", "replacement")
	w.testReread(t, path)
	if w.rereads.rows != nil {
		t.Fatal("plan survived a commit on another connection")
	}
	assertRereadDocuments(t, w.db, path, "replacement")
	if !f.found("alphaprompt") {
		t.Fatal("logical projection lost")
	}
}

// The anchors are at most 4096 bytes at each end. A new source reads its head
// anchor, its digest and its tail anchor; an append also proves the old tail,
// the old head below 4096 bytes, and digests from the last saved SHA block.
func TestSessionCoverageMetricsCountTailAnchorsByLength(t *testing.T) {
	anchor := func(n int64) int64 { return min(n, 4096) }
	lines := func(id string, count int) []string {
		out := []string{`{"type":"session_meta","payload":{"session_id":"` + id + `"}}`}
		for i := range count {
			out = append(out, fmt.Sprintf(`{"type":"visible_user_prompt","payload":{"text":"%s prompt %04d"}}`, id, i))
		}
		return out
	}
	for _, tc := range []struct {
		name  string
		count int
	}{{"short", 1}, {"long", 120}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPublicationFixture(t)
			path := filepath.Join(filepath.Dir(f.a), "c.jsonl")
			writeSessionSource(t, path, lines("c", tc.count)...)
			metrics := &ingest.Metrics{}
			if _, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{Metrics: metrics}); err != nil {
				t.Fatal(err)
			}
			size := fileSize(t, path)
			if tc.name == "long" && size <= 4096 {
				t.Fatalf("long fixture has %d bytes", size)
			}
			if got := classifiedCount(t, metrics, "plain_read_bytes"); got != size {
				t.Fatalf("plain_read_bytes=%d, want %d", got, size)
			}
			if got, want := classifiedCount(t, metrics, "verification_read_bytes"), 2*anchor(size)+size; got != want {
				t.Fatalf("verification_read_bytes=%d, want %d", got, want)
			}
		})
	}
	// Growth after capture leaves the accepted range to be proven. The
	// unchanged set first checks the captured head anchor and gives up; the
	// per-source scan then checks that anchor again and digests the accepted
	// bytes.
	t.Run("growth_after_capture", func(t *testing.T) {
		f := newPublicationFixture(t)
		captured := fileSize(t, f.a)
		sources := f.acceptAll("growth")
		f.appendTo(f.a, "alate")
		metrics := &ingest.Metrics{}
		if _, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{Metrics: metrics, PreparedSources: sources, CoverageInventoryID: "growth"}); err != nil {
			t.Fatal(err)
		}
		if got := classifiedCount(t, metrics, "plain_read_bytes"); got != 0 {
			t.Fatalf("growth after capture read %d body bytes", got)
		}
		if got, want := classifiedCount(t, metrics, "verification_read_bytes"), 2*anchor(captured)+captured; got != want {
			t.Fatalf("verification_read_bytes=%d, want %d", got, want)
		}
		if got := f.committed(); got != len(sources) {
			t.Fatalf("committed %d of %d", got, len(sources))
		}
	})
	t.Run("append", func(t *testing.T) {
		f := newPublicationFixture(t)
		before := fileSize(t, f.a)
		f.appendTo(f.a, "aappended")
		after := fileSize(t, f.a)
		metrics := &ingest.Metrics{}
		result, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{Metrics: metrics})
		if err != nil || result.Sources != 1 {
			t.Fatalf("append scan %+v err=%v", result, err)
		}
		if got := classifiedCount(t, metrics, "plain_read_bytes"); got != after-before {
			t.Fatalf("append read %d body bytes, want %d", got, after-before)
		}
		oldHead := int64(0)
		if before < 4096 || after < 4096 {
			oldHead = anchor(before)
		}
		want := anchor(after) + oldHead + anchor(before) + anchor(after) + after - (before - before%64)
		if got := classifiedCount(t, metrics, "verification_read_bytes"); got != want {
			t.Fatalf("verification_read_bytes=%d, want %d", got, want)
		}
	})
}

// The second block of an unchanged set is a batch of its own. When it no
// longer holds, only the first counts, and the per-source fallback that then
// confirms the other sources adds no batch.
func TestSessionCoverageBatchesCountEveryCommittedBlock(t *testing.T) {
	f := newPublicationFixture(t)
	dir := filepath.Dir(f.a)
	total := writeTxRows + 1
	for i := 2; i < total; i++ {
		id := fmt.Sprintf("s%04d", i)
		writeSessionSource(t, filepath.Join(dir, id+".jsonl"), `{"type":"session_meta","payload":{"session_id":"`+id+`"}}`, `{"type":"visible_user_prompt","payload":{"text":"`+id+`"}}`)
	}
	if _, err := Scan(f.ctx, f.db.DB, f.home); err != nil {
		t.Fatal(err)
	}
	sources := f.acceptAll("blocks")
	if len(sources) != total {
		t.Fatalf("%d sources, want %d", len(sources), total)
	}
	metrics := &ingest.Metrics{}
	result, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{Metrics: metrics, PreparedSources: sources, CoverageInventoryID: "blocks"})
	if err != nil || result.Skipped != total {
		t.Fatalf("unchanged scan %+v err=%v", result, err)
	}
	if got := classifiedCount(t, metrics, "session_coverage_batches"); got != 2 {
		t.Fatalf("session_coverage_batches=%d, want 2", got)
	}
	if got := f.committed(); got != total {
		t.Fatalf("committed %d of %d", got, total)
	}

	// The last source in order changes while the second block waits.
	sources = f.acceptAll("late")
	last := sources[len(sources)-1].Path
	original := beginSessionPublication
	t.Cleanup(func() { beginSessionPublication = original })
	calls := 0
	beginSessionPublication = func(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
		if calls++; calls == 2 {
			body, err := os.ReadFile(last)
			if err != nil {
				t.Fatal(err)
			}
			id := strings.TrimSuffix(filepath.Base(last), ".jsonl")
			if err = os.WriteFile(last, []byte(strings.Replace(string(body), `"text":"`+id, `"text":"`+strings.ToUpper(id), 1)), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return original(ctx, db)
	}
	metrics = &ingest.Metrics{}
	_, err = ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{Metrics: metrics, PreparedSources: sources, CoverageInventoryID: "late"})
	if got := f.failedPath(err); got != last {
		t.Fatalf("failed %q, want %q", got, last)
	}
	if got := classifiedCount(t, metrics, "session_coverage_batches"); got != 1 {
		t.Fatalf("session_coverage_batches=%d, want 1", got)
	}
	if got := f.committed(); got != writeTxRows {
		t.Fatalf("committed %d, want %d", got, writeTxRows)
	}
}

// Database sources are not file inventory: even more of them than the scoped
// view allows leave a file change on the scoped view comparison.
func TestScanModeSkipsLogicalSourcesForScopedView(t *testing.T) {
	registry := logicalSessionRegistry(sourceid.Claude, logicalSessionFormatID, ingest.DomainUsage, ingest.DomainSession)
	f := newLogicalSessionFixture(t, registry, sourceid.Claude, logicalSessionFormatID)
	for i := range 130 {
		f.database.sessions[fmt.Sprintf("s%03d", i)] = []string{fmt.Sprintf("logical%03d", i)}
	}
	if _, err := f.run(f.plan(nil)); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	path := filepath.Join(home, ".codex", "sessions", "a.jsonl")
	writeSessionSource(t, path, `{"type":"session_meta","payload":{"session_id":"a"}}`, `{"type":"visible_user_prompt","payload":{"text":"filebody"}}`)
	if _, err := Scan(t.Context(), f.index.DB, home); err != nil {
		t.Fatal(err)
	}
	writeSessionSource(t, path, `{"type":"session_meta","payload":{"session_id":"a"}}`, `{"type":"visible_user_prompt","payload":{"text":"filebody"}}`,
		`{"type":"visible_user_prompt","payload":{"text":"fileappend"}}`)
	var statements rereadStatements
	probe := openRereadStatementProbe(t, f.index.DB, f.state, &statements)
	result, err := Scan(t.Context(), probe, home)
	if err != nil || result.Sources != 1 || result.Documents != 1 {
		t.Fatalf("file scan %+v err=%v", result, err)
	}
	scoped, full := 0, 0
	for _, query := range statements.queries {
		switch {
		case strings.HasPrefix(query, "SELECT client,session_id FROM session_metadata WHERE source_path IN ("):
			scoped++
		case strings.HasPrefix(query, "WITH visible AS (SELECT m.source_path,m.client,m.session_id,row_number() OVER (PARTITION BY m.client,m.session_id ORDER BY s.priority DESC,m.source_path) AS n FROM session_metadata m JOIN session_sources s ON s.source_path=m.source_path) SELECT"):
			full++
		}
	}
	if scoped == 0 || full != 0 {
		t.Fatalf("logical sources widened the view: %d scoped key queries, %d full view queries", scoped, full)
	}
	if !f.found("logical129") || !f.found("fileappend") {
		t.Fatal("scan lost documents")
	}
}
