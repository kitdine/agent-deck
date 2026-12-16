package session

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
)

type sessionProofFixture struct {
	home, root, path string
	stateDir         string
	core, index      *store.Store
	summary          *sql.DB
	options          ScanOptions
	usageFailures    *ingest.FailureCache
}

func proofStep(step int, text string) string {
	return fixture.Planner(step, step+10, `,"text":"`+text+`"`)
}

// physicalTempDir is t.TempDir without symlinked ancestors, such as macOS
// /var. A proof lease accepts only the physical state root that production
// callers pass.
func physicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func newSessionProofFixture(t *testing.T, name string) *sessionProofFixture {
	t.Helper()
	return newSessionProofFixtureInHome(t, name, t.TempDir())
}

func newSessionProofFixtureInHome(t *testing.T, name, home string) *sessionProofFixture {
	t.Helper()
	ctx := t.Context()
	dir := physicalTempDir(t)
	lock, err := store.AcquireScanLock(ctx, dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Release() })
	core, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = core.Close() })
	index, err := store.OpenSessions(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = index.Close() })
	failures := ingest.NewFailureCache(nil)
	usageFailures := ingest.NewFailureCache(nil)
	round := store.NewAntigravityProofRound(ctx, dir, store.AntigravityProofAccess{
		Usage: core, Session: index, UsageFailures: usageFailures, SessionFailures: failures, AllWriters: true,
	})
	if round == nil {
		t.Fatal("round refused")
	}
	t.Cleanup(round.Close)
	root := fixture.Roots(t, home)[0]
	summary := fixture.Summary(t, root, false)
	fixture.Row(t, summary, "proof", root, "")
	path := fixture.Log(t, root, "proof", name, proofStep(1, "Alpha"))
	f := &sessionProofFixture{
		home: home, root: root, path: path, stateDir: dir, core: core, index: index, summary: summary,
		usageFailures: usageFailures, options: ScanOptions{ProofRound: round, Failures: failures},
	}
	f.scan(t, false)
	return f
}

func (f *sessionProofFixture) scan(t *testing.T, rebuild bool) ScanResult {
	t.Helper()
	run := ScanWithOptions
	if rebuild {
		run = RebuildWithOptions
	}
	result, err := run(t.Context(), f.index.DB, f.home, f.options)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func (f *sessionProofFixture) source(t *testing.T) ingest.Source {
	t.Helper()
	sources, err := ingest.Discover(f.home)
	if err != nil || len(sources) != 1 {
		t.Fatalf("discovered %d sources: %v", len(sources), err)
	}
	return sources[0]
}

func (f *sessionProofFixture) search(t *testing.T, text string, count int) {
	t.Helper()
	docs, err := Search(t.Context(), f.index.DB, text)
	if err != nil || len(docs) != count {
		t.Fatalf("search %q returned %d, want %d: %v", text, len(docs), count, err)
	}
}

func (f *sessionProofFixture) proof(t *testing.T) []byte {
	t.Helper()
	src := f.source(t)
	var raw any
	var identity, prefix, parser string
	var size, cursor int64
	err := f.index.DB.QueryRow("SELECT antigravity_proof,identity,size,cursor,prefix_hash,parser_context FROM session_sources WHERE source_path=?", src.Path).Scan(&raw, &identity, &size, &cursor, &prefix, &parser)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := antigravityContext(parser); !ok {
		t.Fatal("local parser context lost")
	}
	row, ok := f.options.ProofRound.Store(ingest.AntigravityProofSession).Row(src, identity, size, cursor, prefix)
	record, err := ingest.DecodeAntigravityProofRecord(raw, row)
	if !ok || err != nil || record == nil || len(raw.([]byte)) != 159 {
		t.Fatalf("expected a bound P only at %d: %v", cursor, err)
	}
	return raw.([]byte)
}

func TestAntigravityProofSessionLifecycle(t *testing.T) {
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	first := f.proof(t)
	if result := f.scan(t, false); result.Skipped != 1 || !bytes.Equal(first, f.proof(t)) {
		t.Fatal("unchanged publication rotated")
	}
	next := proofStep(2, "Beta")
	fixture.Append(t, f.path, next[:len(next)-1])
	f.scan(t, false)
	if !bytes.Equal(first, f.proof(t)) {
		t.Fatal("open line rotated P")
	}
	f.search(t, "Beta", 0)
	fixture.Append(t, f.path, "\n")
	f.scan(t, false)
	advanced := f.proof(t)
	if bytes.Equal(first[103:119], advanced[103:119]) {
		t.Fatal("closed line reused ID")
	}
	f.search(t, "Beta", 1)
	f.scan(t, true)
	if bytes.Equal(advanced, f.proof(t)) {
		t.Fatal("explicit rebuild reused P")
	}
	f.search(t, "Alpha", 1)
	f.search(t, "Beta", 1)
}

func TestAntigravityProofSessionRebuildFailures(t *testing.T) {
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	original := f.proof(t)
	step := proofStep(5, "Missing")
	torn := step[len(step)/2:]
	fixture.Log(t, f.root, "proof", platform.AntigravityPrimaryLog, proofStep(4, "Fourth")+torn)
	for range 2 {
		_, err := ScanWithOptions(t.Context(), f.index.DB, f.home, f.options)
		if issues := ingest.SourceIssues(err, f.home); len(issues) != 1 || issues[0].Reason != "source_unreadable" || !ingest.NeedsRetry(err) {
			t.Fatalf("rewrite was not retryable: %v", err)
		}
		if !bytes.Equal(original, f.proof(t)) {
			t.Fatal("rejection changed P")
		}
		candidate := f.options.ProofRound.Prepare(t.Context(), ingest.AntigravityProofUsage, f.source(t))
		if candidate.Target() == nil || candidate.Lender() != nil {
			t.Fatal("failed P must remain a target only")
		}
		f.search(t, "Alpha", 1)
		f.search(t, "Fourth", 0)
		fixture.Append(t, f.path, proofStep(6, "Sixth"))
	}
	f.scan(t, true)
	f.search(t, "Alpha", 0)
	f.search(t, "Fourth", 1)
	f.search(t, "Sixth", 1)
	f.search(t, "Missing", 0)
	if bytes.Equal(original, f.proof(t)) {
		t.Fatal("rebuild did not create new publication")
	}
	snapshot := func() [][]string {
		return [][]string{
			snapshotSessionRows(t, f.index.DB, "SELECT source_path,identity,size,cursor,prefix_hash,parser_context,scanned_at FROM session_sources"),
			snapshotSessionRows(t, f.index.DB, "SELECT * FROM session_metadata"),
			snapshotSessionRows(t, f.index.DB, "SELECT * FROM session_documents"),
		}
	}
	before := snapshot()
	fixture.Log(t, f.root, "proof", platform.AntigravityPrimaryLog, torn)
	if _, err := RebuildWithOptions(t.Context(), f.index.DB, f.home, f.options); !ingest.IsSourceReadError(err) {
		t.Fatalf("torn-only rebuild: %v", err)
	}
	if !reflect.DeepEqual(before, snapshot()) {
		t.Fatal("failed rebuild lost checkpoint or projection")
	}
	var absent bool
	if err := f.index.DB.QueryRow("SELECT antigravity_proof IS NULL FROM session_sources").Scan(&absent); err != nil || !absent {
		t.Fatalf("retained source still authorizes lending: %v", err)
	}
	f.search(t, "Fourth", 1)
	f.search(t, "Sixth", 1)
}

func TestAntigravityProofHandoff(t *testing.T) {
	const primary, full = platform.AntigravityPrimaryLog, platform.AntigravityFullLog
	fourth, fifth, sixth := proofStep(4, "Fourth"), proofStep(5, "Fifth"), proofStep(6, "Sixth")
	next := fourth + fifth[len(fifth)/2:] + sixth
	for _, tc := range []struct {
		name, from, to string
		recover        bool
	}{
		{"replacement", primary, primary, false},
		{"fallback_to_primary", full, primary, false},
		{"primary_to_fallback", primary, full, false},
		{"recovery", primary, primary, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSessionProofFixture(t, tc.from)
			first := f.proof(t)
			old, err := os.Stat(f.path)
			if err != nil {
				t.Fatal(err)
			}
			if tc.from == primary {
				// Keep the original inode alive throughout the handoff.
				if err = os.Rename(f.path, f.path+".old"); err != nil {
					t.Fatal(err)
				}
			}
			if tc.recover {
				fixture.Log(t, f.root, "proof", full, proofStep(1, "BackupOnly")+fourth+fifth+sixth)
			}
			newPath := fixture.Log(t, f.root, "proof", tc.to, next)
			current, err := os.Stat(newPath)
			if err != nil || os.SameFile(old, current) {
				t.Fatalf("expected another physical log: %v", err)
			}
			assertSearch := func() {
				t.Helper()
				f.search(t, "Alpha", 0)
				f.search(t, "BackupOnly", 0)
				f.search(t, "Fourth", 1)
				f.search(t, "Sixth", 1)
				if tc.recover {
					f.search(t, "Fifth", 1)
				} else {
					f.search(t, "Fifth", 0)
				}
			}
			f.scan(t, false)
			second := f.proof(t)
			if bytes.Equal(first[103:119], second[103:119]) {
				t.Fatal("new physical log reused ID")
			}
			assertSearch()
			if got := f.scan(t, false); got.Skipped != 1 || !bytes.Equal(second, f.proof(t)) {
				t.Fatal("handoff not stable")
			}
			f.scan(t, true)
			assertSearch()
			if tc.recover {
				fixture.Log(t, f.root, "proof", full, fourth+proofStep(5, "Updated")+sixth)
				f.scan(t, false)
				f.search(t, "Fifth", 0)
				f.search(t, "Updated", 1)
				f.search(t, "Fourth", 1)
				f.search(t, "Sixth", 1)
			}
		})
	}
}

func TestAntigravityProofHandoffRejectsDamage(t *testing.T) {
	const primary, full = platform.AntigravityPrimaryLog, platform.AntigravityFullLog
	f := newSessionProofFixture(t, primary)
	old := f.proof(t)
	fifth := proofStep(5, "Fifth")
	// A good backup cannot replace the selected damaged primary, even when
	// every torn record would have been recoverable.
	fixture.Log(t, f.root, "proof", full, proofStep(4, "BackupOnly")+fifth+proofStep(6, "Sixth"))
	fixture.Log(t, f.root, "proof", primary, proofStep(4, "Fourth")+fifth[len(fifth)/2:]+proofStep(6, "Sixth"))
	_, err := ScanWithOptions(t.Context(), f.index.DB, f.home, f.options)
	if !ingest.IsSourceReadError(err) || !bytes.Equal(old, f.proof(t)) {
		t.Fatalf("damaged rewrite changed checkpoint: %v", err)
	}
	f.search(t, "Alpha", 1)
	f.search(t, "BackupOnly", 0)
	f.search(t, "Fourth", 0)
	// Moving the same inode to the fallback name is not a fresh file.
	if err = os.Rename(f.path, platform.AntigravityLogPath(f.root, "proof", full)); err != nil {
		t.Fatal(err)
	}
	if _, err = ScanWithOptions(t.Context(), f.index.DB, f.home, f.options); !ingest.IsSourceReadError(err) {
		t.Fatalf("renamed rewrite: %v", err)
	}
	f.search(t, "Alpha", 1)
	f.search(t, "Sixth", 0)
}

func beginProofUsageTest(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, nil, err
	}
	tx, err := conn.BeginTx(ctx, nil)
	return tx, func() { _ = conn.Close() }, err
}

func (f *sessionProofFixture) reserve(t *testing.T) *store.AntigravityPublication {
	t.Helper()
	ctx := t.Context()
	candidate := f.options.ProofRound.Prepare(ctx, ingest.AntigravityProofUsage, f.source(t))
	guard, err := candidate.Begin(ctx, f.core.DB, beginProofUsageTest)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = guard.Rollback() })
	return guard
}

func TestAntigravityProofSessionDeletion(t *testing.T) {
	for _, mode := range []string{"finalize", "direct", "rebuild"} {
		t.Run(mode, func(t *testing.T) {
			f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
			src := f.source(t)
			reserved := f.reserve(t)
			if _, err := f.summary.Exec("DELETE FROM conversation_summaries"); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(f.path); err != nil {
				t.Fatal(err)
			}
			run := func() error {
				ctx, db, round := t.Context(), f.index.DB, f.options.ProofRound
				switch mode {
				case "finalize":
					return FinalizeInventoryWithRound(ctx, db, f.home, nil, round, nil)
				case "direct":
					_, removed, gone, err := DeleteAntigravitySourceWithRound(ctx, db, src.Path, ingest.CaptureAntigravityDeletion(f.home), round)
					if err == nil && (!gone || removed != 1) {
						t.Fatalf("deletion result gone=%v removed=%d", gone, removed)
					}
					return err
				default:
					_, err := RebuildWithOptions(ctx, db, f.home, f.options)
					return err
				}
			}
			if err := run(); !errors.Is(err, store.ErrAntigravityProofBusy) {
				t.Fatalf("uncoordinated deletion: %v", err)
			}
			f.search(t, "Alpha", 1)
			if err := reserved.Rollback(); err != nil {
				t.Fatal(err)
			}
			if err := run(); err != nil {
				t.Fatal(err)
			}
			f.search(t, "Alpha", 0)
			var n int
			if err := f.index.DB.QueryRow("SELECT count(*) FROM session_sources").Scan(&n); err != nil || n != 0 {
				t.Fatalf("%d sources remain: %v", n, err)
			}
		})
	}
}

func TestAntigravityProofSessionAdmission(t *testing.T) {
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	before := f.proof(t)
	fixture.Append(t, f.path, proofStep(2, "Beta"))
	ctx := t.Context()
	other, err := store.OpenSessions(ctx, physicalTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err = ScanWithOptions(ctx, other.DB, f.home, f.options); !errors.Is(err, store.ErrAntigravityProofUnavailable) {
		t.Fatalf("accepted mismatched local DB: %v", err)
	}
	var n int
	if err = other.DB.QueryRow("SELECT count(*) FROM session_sources").Scan(&n); err != nil || n != 0 {
		t.Fatalf("mutated unbound DB: %d %v", n, err)
	}
	reserved := f.reserve(t)
	if _, err = ScanWithOptions(ctx, f.index.DB, f.home, f.options); !errors.Is(err, store.ErrAntigravityProofBusy) || !bytes.Equal(before, f.proof(t)) {
		t.Fatalf("wrote through exclusive lease: %v", err)
	}
	f.search(t, "Beta", 0)
	if err = reserved.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err = f.core.Close(); err != nil {
		t.Fatal(err)
	}
	f.scan(t, false)
	if bytes.Equal(before, f.proof(t)) {
		t.Fatal("lost independently valid append")
	}
	f.search(t, "Beta", 1)
	f.options.ProofRound.Close()
	fixture.Append(t, f.path, proofStep(3, "Gamma"))
	if _, err = ScanWithOptions(ctx, f.index.DB, f.home, f.options); !errors.Is(err, store.ErrAntigravityProofUnavailable) {
		t.Fatalf("bypassed revoked round: %v", err)
	}
	f.search(t, "Gamma", 0)
}

func TestAntigravityProofSessionRollback(t *testing.T) {
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	first := f.proof(t)
	fixture.Log(t, f.root, "proof", platform.AntigravityPrimaryLog, proofStep(4, "Fourth"))
	if _, err := f.index.DB.Exec("CREATE TRIGGER fail_projection BEFORE INSERT ON session_metadata BEGIN SELECT RAISE(ABORT,'fixture'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := ScanWithOptions(t.Context(), f.index.DB, f.home, f.options); err == nil || !bytes.Equal(first, f.proof(t)) {
		t.Fatalf("failed projection replaced checkpoint: %v", err)
	}
	f.search(t, "Alpha", 1)
	f.search(t, "Fourth", 0)
	peer := f.options.ProofRound.Prepare(t.Context(), ingest.AntigravityProofUsage, f.source(t))
	if peer.Target() == nil || peer.Lender() != nil {
		t.Fatal("rolled-back publication still lends")
	}
	if _, err := f.index.DB.Exec("DROP TRIGGER fail_projection"); err != nil {
		t.Fatal(err)
	}
	f.scan(t, false)
	f.search(t, "Alpha", 0)
	f.search(t, "Fourth", 1)
	if f.options.ProofRound.Prepare(t.Context(), ingest.AntigravityProofUsage, f.source(t)).Lender() == nil {
		t.Fatal("successful retry still marked failed")
	}
	state, found, err := loadSource(t.Context(), f.index.DB, f.source(t).Path)
	if err != nil || !found {
		t.Fatalf("checkpoint: %v", err)
	}
	f.scan(t, true)
	current, err := checkpointCurrent(t.Context(), f.index.DB, sourceUpdate{path: state.path, precondition: sourcePrecondition{state: state, found: true}})
	if err != nil || current {
		t.Fatalf("same-content rebuild did not invalidate preparation: %v", err)
	}
	if err = Exclude(t.Context(), f.index.DB, "session", "proof"); err != nil {
		t.Fatal(err)
	}
	f.search(t, "Fourth", 0)
	after, found, err := loadSource(t.Context(), f.index.DB, state.path)
	if err != nil || !found || after.antigravityProof != nil || after.prefixHash != state.prefixHash {
		t.Fatalf("exclusion did not revoke only the proof: %v", err)
	}
}

func TestAntigravityProofSessionLegacy(t *testing.T) {
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	fixture.Append(t, f.path, proofStep(2, "Beta"))
	if _, err := Scan(t.Context(), f.index.DB, f.home); err != nil {
		t.Fatal(err)
	}
	f.search(t, "Beta", 1)
	if result := f.scan(t, false); result.Skipped != 1 {
		t.Fatal("unnecessary reread")
	}
	var absent bool
	if err := f.index.DB.QueryRow("SELECT antigravity_proof IS NULL FROM session_sources").Scan(&absent); err != nil || !absent {
		t.Fatalf("skip backfilled missing P: %v", err)
	}
	fixture.Log(t, f.root, "proof", platform.AntigravityPrimaryLog, proofStep(3, "Gamma")+"fragment\n")
	if _, err := ScanWithOptions(t.Context(), f.index.DB, f.home, f.options); !ingest.IsSourceReadError(err) {
		t.Fatalf("legacy prefix discarded: %v", err)
	}
	f.search(t, "Beta", 1)
	f.search(t, "Gamma", 0)
	fixture.Log(t, f.root, "proof", platform.AntigravityPrimaryLog, proofStep(1, "Alpha")+proofStep(2, "Beta")+proofStep(3, "Gamma"))
	f.scan(t, false)
	f.proof(t)
	f.search(t, "Gamma", 1)
}

type proofRebuildProgress struct {
	sessionProgressRecorder
	afterWrite func()
}

func (r *proofRebuildProgress) Update(p ScanProgress) {
	if p.Processed > 0 && r.afterWrite != nil {
		r.afterWrite()
		r.afterWrite = nil
	}
}

func TestAntigravityProofSessionFinalObservation(t *testing.T) {
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	original := f.proof(t)
	fourth, fifth, sixth := proofStep(4, "Fourth"), proofStep(5, "Fifth"), proofStep(6, "Sixth")
	fixture.Log(t, f.root, "proof", platform.AntigravityPrimaryLog, fourth+fifth[len(fifth)/2:]+sixth)
	full := fixture.Log(t, f.root, "proof", platform.AntigravityFullLog, fourth+fifth+sixth)
	// Stage the rebuilt projection, then change only the file that supplied
	// step 5. The final validation must undo the entire rebuild.
	captured := f.source(t)
	f.options.Progress = &proofRebuildProgress{afterWrite: func() { fixture.Append(t, full, proofStep(7, "Seventh")) }}
	if _, err := RebuildWithOptions(t.Context(), f.index.DB, f.home, f.options); !errors.Is(err, ingest.ErrSourceChanged) || !bytes.Equal(original, f.proof(t)) {
		t.Fatalf("stale recovery committed: %v", err)
	}
	if failure := f.options.Failures.Snapshot([]ingest.Source{captured})[captured.Path]; failure.Issue.Reason != "source_changed" || !failure.Retry {
		t.Fatalf("lost rebuild failure: reason=%q retry=%v", failure.Issue.Reason, failure.Retry)
	}
	f.search(t, "Alpha", 1)
	f.search(t, "Fifth", 0)
	f.scan(t, true)
	if f.options.Failures.NeedsRetry() {
		t.Fatal("successful rebuild retained a stale failure")
	}
	f.search(t, "Alpha", 0)
	f.search(t, "Fifth", 1)
	f.search(t, "Seventh", 0)
}

func TestAntigravityProofSessionNoBoundary(t *testing.T) {
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	if err := os.Rename(f.path, f.path+".old"); err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"summary", "open_line"} {
		if phase == "open_line" {
			line := proofStep(2, "Beta")
			fixture.Log(t, f.root, "proof", platform.AntigravityPrimaryLog, line[:len(line)-1])
		}
		f.scan(t, false)
		var empty bool
		if err := f.index.DB.QueryRow("SELECT cursor=0 AND antigravity_proof IS NULL FROM session_sources").Scan(&empty); err != nil || !empty {
			t.Fatalf("%s authorized a peer: %v", phase, err)
		}
		f.search(t, "Alpha", 0)
		f.search(t, "Beta", 0)
	}
	fixture.Append(t, f.path, "\n")
	f.scan(t, false)
	f.search(t, "Beta", 1)
	f.proof(t)
}

func TestAntigravityProofHandoffUnrecognizedFallback(t *testing.T) {
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	if err := os.Rename(f.path, f.path+".old"); err != nil {
		t.Fatal(err)
	}
	fixture.Log(t, f.root, "proof", platform.AntigravityFullLog, `{"unknown":"Untrusted"}`+"\n")
	if _, err := ScanWithOptions(t.Context(), f.index.DB, f.home, f.options); !ingest.IsSourceReadError(err) {
		t.Fatalf("unrecognized backup accepted: %v", err)
	}
	f.search(t, "Alpha", 1)
	f.search(t, "Untrusted", 0)
}

// Bound the unit test to the session writer. Use the shared native reader,
// codec and guarded usage transaction for a committed target or clean
// replacement. The usage service itself belongs to the combined tests.
func (f *sessionProofFixture) publishUsageProof(t *testing.T, src ingest.Source, checkpoint ingest.AntigravityCheckpoint) ingest.AntigravityCheckpoint {
	t.Helper()
	ctx, round := t.Context(), f.options.ProofRound
	var target *store.AntigravityProofCandidate
	var prior *ingest.AntigravityProofRecord
	if checkpoint.Proof != nil {
		prior = checkpoint.Proof.Local
		checkpoint.Proof.LookupPeer = func(ctx context.Context) *ingest.AntigravityProofRecord {
			target = round.Prepare(ctx, ingest.AntigravityProofUsage, src)
			return target.Target()
		}
	}
	capture, err := ingest.ReadAntigravity(ctx, src, checkpoint, func(ingest.AntigravityRecord) {})
	if err != nil {
		t.Fatal(err)
	}
	row, ok := round.Store(ingest.AntigravityProofUsage).Row(src, src.Identity, src.Size, capture.Cursor, capture.Prefix)
	if !ok {
		t.Fatal("cannot bind target")
	}
	var pub *store.AntigravityPublication
	if prior != nil {
		pub, err = target.Begin(ctx, f.core.DB, beginProofUsageTest)
	} else {
		pub, err = round.Begin(ctx, ingest.AntigravityProofUsage, f.core.DB, beginProofUsageTest)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Rollback()
	record, err := capture.ProofChange.Apply(row, prior, target.Target())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := record.Replaces(target.Target()); prior != nil && !ok {
		t.Fatal("clean usage rewrite did not replace the session proof")
	}
	raw, err := record.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	if err = pub.Mark(src.Path); err != nil {
		t.Fatal(err)
	}
	if _, err = pub.Tx.ExecContext(ctx, `INSERT OR REPLACE INTO usage_source_files(path,identity,size,cursor,prefix_hash,session_id,modified_at,changed_at,antigravity_proof)
	VALUES (?,?,?,?,?,?,?,?,?)`, row.SourceKey, row.Identity, row.Size, row.Cursor, row.Prefix, row.SessionID, src.ModifiedAt, src.ChangedAt, raw); err != nil {
		t.Fatal(err)
	}
	if err = capture.Validate(); err != nil {
		t.Fatal(err)
	}
	if err = pub.Commit(); err != nil {
		t.Fatal(err)
	}
	return ingest.AntigravityCheckpoint{
		Identity: src.Identity, CursorKey: capture.CursorKey, Cursor: capture.Cursor, Prefix: capture.Prefix,
		CommittedCursor: capture.Cursor, CommittedPrefix: capture.Prefix, Proof: &ingest.AntigravityProofInput{Local: record},
	}
}

type proofBatchProgress struct {
	sessionProgressRecorder
	observe func(ScanProgress)
}

func (r *proofBatchProgress) Update(p ScanProgress) {
	r.sessionProgressRecorder.Update(p)
	r.observe(p)
}

func TestAntigravityProofSessionBatchSettlement(t *testing.T) {
	for _, mode := range []string{"before_exclusive", "ordinary_tail", "ordinary_first", "reduce_failure", "healthy"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
			fixture.Row(t, f.summary, "z-next", f.root, "")
			beta := proofStep(1, "Beta")
			pathB := fixture.Log(t, f.root, "z-next", platform.AntigravityPrimaryLog, beta)
			f.scan(t, false)
			paths := []string{f.path, pathB}
			states := func() [2]sourceState {
				t.Helper()
				var out [2]sourceState
				for i, path := range paths {
					s, found, err := loadSource(ctx, f.index.DB, path)
					if err != nil || !found || s.antigravityProof == nil {
						t.Fatalf("source %d checkpoint missing: %v", i, err)
					}
					out[i] = s
				}
				return out
			}
			before := states()
			exclusive := mode == "before_exclusive"
			if exclusive {
				sources, err := ingest.Discover(f.home)
				if err != nil || len(sources) != 2 || sources[1].Path != pathB {
					t.Fatalf("inventory: %v", err)
				}
				f.publishUsageProof(t, sources[1], ingest.AntigravityCheckpoint{})
				fixture.Log(t, f.root, "z-next", platform.AntigravityPrimaryLog, `{"type":"CHECKPOINT","step_index":0}`+"\n"+beta)
			}
			added := []string{"AlphaNext", "BetaNext"}
			for i, path := range paths {
				fixture.Append(t, path, proofStep(2, added[i]))
			}
			sources, err := ingest.Discover(f.home)
			if err != nil || len(sources) != 2 || sources[0].Path != f.path || sources[1].Path != pathB {
				t.Fatalf("ordered sources: %v", err)
			}
			failed := 0
			switch mode {
			case "ordinary_tail":
				failed = 1
			case "reduce_failure":
				// The second reduce fails before reaching the writer. Its
				// callback still follows the delayed commit of the first.
				failed = 1
				fixture.Append(t, pathB, proofStep(3, "Late"))
			case "healthy":
				failed = -1
			}
			// Force the same batch regardless of worker timing. Change the file
			// after its savepoint, with both updates still subject to validation.
			const budget = 4096
			coordinator := ingest.NewCoordinator(sources, ingest.Options{Budget: budget})
			defer coordinator.Close()
			// A full-budget reservation needs the head exemption only while
			// Ordered still holds weight for a reduced source.
			checkBudget := func(wantHeld bool) {
				t.Helper()
				held := false
				if err := coordinator.Reserve(ctx, budget, func() bool { held = true; return true }); err != nil {
					t.Fatal(err)
				}
				coordinator.Release(budget)
				if held != wantHeld {
					t.Fatalf("budget held = %v, want %v", held, wantHeld)
				}
			}
			original := continueSessionBatch
			t.Cleanup(func() { continueSessionBatch = original })
			var starts []time.Time
			continueSessionBatch = func(start time.Time, _ bool) bool {
				checkBudget(true)
				starts = append(starts, start)
				if len(starts) == 1 && exclusive || len(starts) == 2 && !exclusive && failed >= 0 {
					fixture.Append(t, paths[failed], proofStep(3, "Late"))
				}
				return len(starts) == 1
			}
			progress := &proofBatchProgress{observe: func(p ScanProgress) {
				if p.Processed == 0 {
					return
				}
				for i := 0; i < p.Processed; i++ {
					want := 1
					if failed == i {
						want = 0
					}
					docs, err := Search(ctx, f.index.DB, added[i])
					if err != nil || len(docs) != want {
						t.Errorf("at progress %+v, search %q returned %d, want %d: %v", p, added[i], len(docs), want, err)
					}
				}
			}}
			options := f.options
			options.Coordinator = coordinator
			options.Progress, options.PreparedSources, options.Batch, options.ReduceWorkers = progress, sources, true, 2
			result, err := ScanWithOptions(ctx, f.index.DB, f.home, options)
			continueSessionBatch = original
			checkBudget(false)
			single := exclusive || mode == "reduce_failure"
			if !single && (len(starts) < 2 || starts[0] != starts[1]) || single && len(starts) != 1 {
				t.Fatalf("wrong batch boundaries: %v", starts)
			}
			want := ScanResult{Sources: 2, Documents: 2}
			if failed >= 0 {
				want = ScanResult{Sources: 1, Documents: 1, Skipped: 1}
			}
			if result != want {
				t.Errorf("result = %+v, want %+v", result, want)
			}
			failures := ingest.SourceFailures(err)
			cache := options.Failures.Snapshot(sources)
			if failed < 0 {
				if err != nil || len(cache) != 0 {
					t.Fatalf("healthy: %v, cache %v", err, cache)
				}
			} else if len(failures) != 1 || failures[0].Path != paths[failed] || !errors.Is(err, ingest.ErrSourceChanged) || len(cache) != 1 || !cache[paths[failed]].Retry || cache[paths[failed]].Issue.Reason != "source_changed" {
				t.Errorf("failure misplaced: %v, cache %v", err, cache)
			}
			if progress.starts != 1 || progress.stops != 1 || len(progress.updates) != 4 {
				t.Fatalf("progress lifecycle: %+v", progress)
			}
			middle := ScanProgress{Processed: 1, Total: 2, Documents: 1}
			if failed == 0 {
				middle.Documents, middle.Skipped = 0, 1
			}
			end := ScanProgress{Processed: 2, Total: 2, Documents: want.Documents, Skipped: want.Skipped}
			if exclusive {
				// Progress counts both committed insertions. Beta was
				// already visible, so only BetaNext contributes to the delta.
				end.Documents = 2
			}
			if !reflect.DeepEqual(progress.updates, []ScanProgress{{Total: 2}, middle, end, end}) {
				t.Errorf("progress: %+v", progress.updates)
			}
			f.search(t, "Alpha", 1)
			f.search(t, "Beta", 1)
			f.search(t, "Late", 0)
			after := states()
			for i, s := range after {
				if i == failed {
					if !sameSourceState(before[i], s) {
						t.Errorf("source %d did not retain prior publication", i)
					}
					f.search(t, added[i], 0)
					continue
				}
				f.search(t, added[i], 1)
				size := 159
				if exclusive && i == 1 {
					size = 288
				}
				if s.cursor != sources[i].Size || len(s.antigravityProof.([]byte)) != size || reflect.DeepEqual(s.antigravityProof, before[i].antigravityProof) {
					t.Errorf("source %d was not published independently", i)
				}
			}
			if failed < 0 {
				return
			}
			if retry := f.scan(t, false); retry != (ScanResult{Sources: 1, Documents: 2, Skipped: 1}) || options.Failures.NeedsRetry() {
				t.Fatalf("retry %+v", retry)
			}
			final := states()
			if !sameSourceState(after[1-failed], final[1-failed]) || final[failed].cursor <= sources[failed].Size || reflect.DeepEqual(final[failed].antigravityProof, before[failed].antigravityProof) {
				t.Fatal("retry changed the wrong checkpoint")
			}
			for _, term := range []string{"Alpha", "Beta", "AlphaNext", "BetaNext", "Late"} {
				f.search(t, term, 1)
			}
		})
	}
}

func TestAntigravityProofSessionBatchAbort(t *testing.T) {
	for _, mode := range []string{"cancel_after_both", "flush_with_prior_failure", "before_next", "pending_write", "cancel_only", "commit_error"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
			fixture.Row(t, f.summary, "z-next", f.root, "")
			pathB := fixture.Log(t, f.root, "z-next", platform.AntigravityPrimaryLog, proofStep(1, "Beta"))
			f.scan(t, false)
			fixture.Append(t, f.path, proofStep(2, "AlphaNext"))
			changeB := mode == "before_next" || mode == "pending_write"
			if changeB {
				fixture.Append(t, pathB, proofStep(2, "BetaNext"))
			}
			sources, err := ingest.Discover(f.home)
			if err != nil || len(sources) != 2 || sources[0].Path != f.path || sources[1].Path != pathB {
				t.Fatalf("ordered sources: %v", err)
			}
			if mode == "flush_with_prior_failure" {
				f.options.ProofRound.RememberFailure(f.options.Failures, sources[1], ingest.SourceFailure(sources[1], os.ErrPermission), f.home, true)
			}
			prior := f.options.Failures.Snapshot(sources)[pathB]
			if mode == "flush_with_prior_failure" && (!prior.Retry || !prior.Replay || prior.Issue.Reason != "source_permission_denied") {
				t.Fatal("expected an unresolved permission failure for B")
			}
			const budget = 4096
			coordinator := ingest.NewCoordinator(sources, ingest.Options{Budget: budget})
			defer coordinator.Close()
			scanCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			wantErr, wantReason := context.Canceled, "source_changed"
			wantRetry := ScanResult{Sources: 1, Documents: 2, Skipped: 1}
			if changeB {
				wantRetry = ScanResult{Sources: 2, Documents: 3}
			}
			appendLate := mode != "cancel_only" && mode != "commit_error"
			if !appendLate {
				wantReason = "source_unreadable"
				wantRetry.Documents = 1
			}
			begin := beginSessionPublication
			var active *sql.Tx
			if mode == "commit_error" {
				wantErr = sql.ErrTxDone
				beginSessionPublication = func(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
					tx, release, err := begin(ctx, db)
					active = tx
					return tx, release, err
				}
				t.Cleanup(func() { beginSessionPublication = begin })
			}
			original := continueSessionBatch
			t.Cleanup(func() { continueSessionBatch = original })
			var starts []time.Time
			// This hook runs after RELEASE. Force a single batch regardless of
			// worker timing, including a delayed commit by Ordered's final flush.
			continueSessionBatch = func(start time.Time, _ bool) bool {
				starts = append(starts, start)
				if len(starts) == 1 && mode != "before_next" {
					return true
				}
				if mode == "commit_error" {
					if err := active.Rollback(); err != nil {
						t.Fatal(err)
					}
					return false
				}
				if appendLate {
					fixture.Append(t, f.path, proofStep(3, "Late"))
				}
				cancel()
				return mode == "before_next" || mode == "flush_with_prior_failure"
			}
			progress := &sessionProgressRecorder{}
			options := f.options
			options.Progress, options.Coordinator = progress, coordinator
			options.PreparedSources, options.Batch, options.ReduceWorkers = sources, true, 2
			result, err := ScanWithOptions(scanCtx, f.index.DB, f.home, options)
			continueSessionBatch = original
			beginSessionPublication = begin
			wantStarts := 2
			if mode == "before_next" {
				wantStarts = 1
			}
			if len(starts) != wantStarts || starts[0] != starts[len(starts)-1] || !errors.Is(err, wantErr) || result != (ScanResult{}) {
				t.Fatalf("aborted batch: starts %v, result %+v, err %v", starts, result, err)
			}
			if progress.starts != 1 || progress.stops != 1 || !reflect.DeepEqual(progress.updates, []ScanProgress{{Total: 2}}) {
				t.Errorf("aborted progress: %+v", progress)
			}
			held := false
			if err := coordinator.Reserve(ctx, budget, func() bool { held = true; return true }); err != nil {
				t.Fatal(err)
			}
			coordinator.Release(budget)
			if held {
				t.Error("aborted batch retained budget")
			}
			checkLending := func(src ingest.Source, want bool) {
				t.Helper()
				peer := options.ProofRound.Prepare(ctx, ingest.AntigravityProofUsage, src)
				if peer.Target() == nil || (peer.Lender() != nil) != want {
					t.Errorf("retained proof %q: want lender %v", src.Path, want)
				}
			}
			cache := options.Failures.Snapshot(sources)
			if !cache[f.path].Retry || cache[f.path].Issue.Reason != wantReason {
				t.Errorf("A failure = %q, want %q with retry", cache[f.path].Issue.Reason, wantReason)
			}
			if mode == "pending_write" {
				if !cache[pathB].Retry || cache[pathB].Issue.Reason != "source_unreadable" {
					t.Errorf("rolled-back B failure = %q", cache[pathB].Issue.Reason)
				}
			} else if cache[pathB] != prior {
				t.Errorf("B failure changed from %q to %q", prior.Issue.Reason, cache[pathB].Issue.Reason)
			}
			checkLending(sources[0], false)
			checkLending(sources[1], !prior.Retry && mode != "pending_write")
			f.search(t, "Alpha", 1)
			f.search(t, "Beta", 1)
			f.search(t, "AlphaNext", 0)
			f.search(t, "BetaNext", 0)
			f.search(t, "Late", 0)
			if retry := f.scan(t, false); retry != wantRetry || options.Failures.NeedsRetry() != prior.Retry || options.Failures.Snapshot(sources)[pathB] != prior {
				t.Errorf("retry %+v, NeedsRetry=%v", retry, options.Failures.NeedsRetry())
			}
			checkLending(sources[0], true)
			checkLending(sources[1], !prior.Retry)
			f.search(t, "AlphaNext", 1)
			if appendLate {
				f.search(t, "Late", 1)
			}
			if changeB {
				f.search(t, "BetaNext", 1)
			}
			f.search(t, "Beta", 1)
		})
	}
}

func TestAntigravityProofSessionLoanCommit(t *testing.T) {
	for _, mode := range []string{"borrow", "independent"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
			round := f.options.ProofRound
			state := func() sourceState {
				t.Helper()
				s, found, err := loadSource(ctx, f.index.DB, f.path)
				if err != nil || !found {
					t.Fatalf("session checkpoint: %v", err)
				}
				return s
			}
			before := state()
			initial := f.publishUsageProof(t, f.source(t), ingest.AntigravityCheckpoint{})
			fixture.Log(t, f.root, "proof", platform.AntigravityPrimaryLog, proofStep(4, "Fourth"))
			wantAction := ingest.AntigravityProofPublish
			if mode == "borrow" {
				f.publishUsageProof(t, f.source(t), initial)
				fifth := proofStep(5, "Fifth")
				fixture.Append(t, f.path, fifth[len(fifth)/2:]+proofStep(6, "Sixth"))
				wantAction = ingest.AntigravityProofBorrow
			}
			src := f.source(t)
			paths, err := sessionSources(f.home, []ingest.Source{src})
			if err != nil {
				t.Fatal(err)
			}
			paths[0].proofRound = round
			update, changed, err := prepareSourceUpdate(ctx, f.index.DB, paths[0], nil)
			proof := update.publication
			if err != nil || !changed || proof == nil || proof.change.Action != wantAction || proof.candidate.Lender() == nil {
				t.Fatalf("expected eligible preparation for %s: %v", mode, err)
			}
			// The second validation is after bind, RELEASE and the second
			// observation. Simulate the idle peer reporting a failure there.
			validate, calls := update.validateRollout, 0
			update.validateRollout = func() error {
				if err := validate(); err != nil {
					return err
				}
				calls++
				if calls == 2 {
					round.RememberFailure(f.usageFailures, src, ingest.SourceFailure(src, store.ErrAntigravityProofBusy), f.home, false)
					if proof.candidate.Target() == nil || proof.candidate.Lender() != nil {
						t.Error("peer failure must revoke lending only")
					}
				}
				return nil
			}
			var success, docs int
			w := sessionWriter{ctx: ctx, db: f.index.DB, round: round, failures: f.options.Failures, home: f.home,
				report: func(changed bool, n int, err error) {
					if changed && err == nil {
						success++
					}
					docs += n
				}}
			defer w.abort()
			_, err = w.write(&preparedUpdate{src: paths[0], update: update, changed: changed}, false)
			if calls != 2 || w.tx != nil || !f.usageFailures.NeedsRetry() {
				t.Fatalf("missed commit boundary: calls=%d, err=%v", calls, err)
			}
			after := state()
			if mode == "independent" {
				if err != nil || success != 1 || docs != 1 || len(after.antigravityProof.([]byte)) != 288 {
					t.Fatalf("independent rewrite: success=%d docs=%d err=%v", success, docs, err)
				}
				f.search(t, "Fourth", 1)
				f.search(t, "Alpha", 0)
				return
			}
			if !errors.Is(err, store.ErrAntigravityProofUnavailable) || !ingest.NeedsRetry(err) ||
				success != 0 || docs != 0 || !sameSourceState(before, after) || !f.options.Failures.NeedsRetry() {
				t.Fatalf("revoked loan: err=%v success=%d docs=%d cursor=%d -> %d", err, success, docs, before.cursor, after.cursor)
			}
			assertBorrowReason := func(err error) {
				t.Helper()
				if issues := ingest.SourceIssues(err, f.home); len(issues) != 1 || issues[0].Reason != "source_unreadable" {
					t.Fatalf("unavailable session loan: issues=%+v, want one source_unreadable issue", issues)
				}
			}
			assertBorrowReason(err)
			f.search(t, "Alpha", 1)
			f.search(t, "Fourth", 0)
			f.search(t, "Sixth", 0)
			// A new preparation still sees a target, but cannot turn a
			// rejected loan into an independent rewrite.
			rejected, err := ScanWithOptions(ctx, f.index.DB, f.home, f.options)
			if !ingest.NeedsRetry(err) || rejected != (ScanResult{Skipped: 1}) || !sameSourceState(before, state()) {
				t.Fatalf("reused failed lender: result=%+v err=%v", rejected, err)
			}
			assertBorrowReason(err)
			f.usageFailures.Clear(src.Path)
			retry := f.scan(t, false)
			if retry.Sources != 1 || retry.Documents != 2 || retry.Skipped != 0 || f.options.Failures.NeedsRetry() ||
				state().cursor != src.Size || bytes.Equal(before.antigravityProof.([]byte), f.proof(t)) {
				t.Fatalf("retry did not settle a fresh publication: %+v", retry)
			}
			f.search(t, "Alpha", 0)
			f.search(t, "Fourth", 1)
			f.search(t, "Fifth", 0)
			f.search(t, "Sixth", 1)
		})
	}
}

func TestAntigravityProofSessionFailureRegistration(t *testing.T) {
	for _, mode := range []string{"validation", "savepoint", "rebuild"} {
		t.Run(mode, func(t *testing.T) {
			f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
			scan := ScanWithOptions
			reason := "source_unreadable"
			fixture.Append(t, f.path, proofStep(2, "Beta"))
			switch mode {
			case "validation":
				reason = "source_changed"
				original := continueSessionBatch
				t.Cleanup(func() { continueSessionBatch = original })
				continueSessionBatch = func(time.Time, bool) bool {
					fixture.Append(t, f.path, proofStep(3, "Late"))
					return false
				}
			case "savepoint":
				if _, err := f.index.DB.Exec("CREATE TRIGGER fail_projection BEFORE INSERT ON session_metadata BEGIN SELECT RAISE(ABORT,'fixture'); END"); err != nil {
					t.Fatal(err)
				}
			case "rebuild":
				scan = RebuildWithOptions
				line := proofStep(3, "Gamma")
				fixture.Log(t, f.root, "proof", platform.AntigravityPrimaryLog, line[len(line)/2:])
			}
			src := f.source(t)
			options := f.options
			options.PreparedSources, options.Batch = []ingest.Source{src}, true
			begin := beginSessionPublication
			t.Cleanup(func() { beginSessionPublication = begin })
			released := 0
			beginSessionPublication = func(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
				tx, release, err := begin(ctx, db)
				if err != nil {
					return nil, nil, err
				}
				return tx, func() {
					if !options.Failures.CanLendAntigravity(src.Path) {
						t.Error("failure registered before releasing the writer")
					}
					release()
					released++
				}, nil
			}
			result, err := scan(t.Context(), f.index.DB, f.home, options)
			beginSessionPublication = begin
			failure := options.Failures.Snapshot(options.PreparedSources)[src.Path]
			if err == nil || result.Sources != 0 || released != 1 || failure.Issue.Reason != reason || !failure.Retry {
				t.Fatalf("result=%+v err=%v releases=%d failure=%q retry=%v", result, err, released, failure.Issue.Reason, failure.Retry)
			}
			f.search(t, "Alpha", 1)
			f.search(t, "Beta", 0)
		})
	}
}

func TestAntigravityProofSessionFailureCacheBinding(t *testing.T) {
	ctx := t.Context()
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	before := f.proof(t)
	fixture.Append(t, f.path, proofStep(2, "Beta"))
	f.options.Failures = nil
	for _, run := range []func(context.Context, *sql.DB, string, ScanOptions) (ScanResult, error){ScanWithOptions, RebuildWithOptions} {
		if got, err := run(ctx, f.index.DB, f.home, f.options); !errors.Is(err, store.ErrAntigravityProofUnavailable) || got != (ScanResult{}) {
			t.Errorf("dual round without session failure cache: result=%+v err=%v", got, err)
		}
	}
	if !bytes.Equal(before, f.proof(t)) {
		t.Fatal("invalid dual call mutated the checkpoint")
	}
	f.options.ProofRound.Close()
	local := store.ReserveLocalAntigravityProofRound(ctx, f.stateDir, ingest.AntigravityProofSession)
	defer local.Close()
	if !local.BindLocal(ctx, f.index) {
		t.Fatal("local round refused")
	}
	f.options.ProofRound = local
	if got := f.scan(t, false); got.Sources != 1 || got.Documents != 1 || bytes.Equal(before, f.proof(t)) {
		t.Fatalf("local append without peer caches: %+v", got)
	}
	f.search(t, "Beta", 1)
}

// onProofAwait stands in for the wait: the holder's progress during it is fn.
func onProofAwait(t *testing.T, fn func(path string)) {
	t.Helper()
	original := awaitProof
	t.Cleanup(func() { awaitProof = original })
	awaitProof = func(_ *store.AntigravityProofRound, _ context.Context, path string) bool {
		fn(path)
		return true
	}
}

// A source the other domain still holds is waited for with nothing held, and
// the reduction is prepared again once it is released.
func TestAntigravityProofSessionAwaitsHolder(t *testing.T) {
	for _, mode := range []string{"borrow", "append", "direct deletion", "finalize deletion"} {
		t.Run(mode, func(t *testing.T) {
			f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
			src := f.source(t)
			var holder *store.AntigravityPublication
			switch mode {
			case "borrow":
				// The peer published the replacement this torn rewrite needs,
				// and its batch still marks the source.
				published := f.publishUsageProof(t, src, ingest.AntigravityCheckpoint{})
				fixture.Log(t, f.root, "proof", platform.AntigravityPrimaryLog, proofStep(4, "Fourth"))
				f.publishUsageProof(t, f.source(t), published)
				fixture.Append(t, f.path, "torn\n"+proofStep(6, "Sixth"))
				var err error
				holder, err = f.options.ProofRound.Begin(t.Context(), ingest.AntigravityProofUsage, f.core.DB, beginProofUsageTest)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = holder.Rollback() })
				if err = holder.Mark(src.Path); err != nil {
					t.Fatal(err)
				}
			case "append":
				holder = f.reserve(t)
				fixture.Append(t, f.path, proofStep(2, "Beta"))
			default:
				holder = f.reserve(t)
				if _, err := f.summary.Exec("DELETE FROM conversation_summaries"); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(f.path); err != nil {
					t.Fatal(err)
				}
			}
			waits := 0
			onProofAwait(t, func(path string) {
				waits++
				if path != src.Path {
					t.Errorf("waited for %q", path)
				}
				if err := holder.Rollback(); err != nil {
					t.Error(err)
				}
			})
			switch mode {
			case "borrow":
				f.scan(t, false)
				f.search(t, "Sixth", 1)
				f.search(t, "Alpha", 0)
			case "append":
				f.scan(t, false)
				f.search(t, "Beta", 1)
			case "direct deletion":
				_, removed, gone, err := DeleteAntigravitySourceWithRound(t.Context(), f.index.DB, src.Path, ingest.CaptureAntigravityDeletion(f.home), f.options.ProofRound)
				if err != nil || !gone || removed != 1 {
					t.Fatalf("deletion gone=%v removed=%d: %v", gone, removed, err)
				}
				f.search(t, "Alpha", 0)
			case "finalize deletion":
				if err := FinalizeInventoryWithRound(t.Context(), f.index.DB, f.home, nil, f.options.ProofRound, f.options.Failures); err != nil {
					t.Fatal(err)
				}
				f.search(t, "Alpha", 0)
			}
			if waits != 1 {
				t.Fatalf("waited %d times", waits)
			}
		})
	}
}

// A holder outlasting the wait refuses this source alone, as a source failure
// the next scan reads again.
func TestAntigravityProofSessionHeldSourceRefusedAlone(t *testing.T) {
	// With a published peer the rewrite first seeks the source exclusively to
	// issue its replacement, then retries as an ordinary write.
	for _, peer := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary write", true: "after exclusive"}[peer], func(t *testing.T) {
			testHeldSessionSource(t, peer)
		})
	}
}

func testHeldSessionSource(t *testing.T, peer bool) {
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	if peer {
		f.publishUsageProof(t, f.source(t), ingest.AntigravityCheckpoint{})
	}
	fixture.Log(t, f.root, "proof", platform.AntigravityPrimaryLog, proofStep(4, "Fourth"))
	holder := f.reserve(t)
	fixture.Row(t, f.summary, "other", f.root, "")
	fixture.Log(t, f.root, "other", platform.AntigravityPrimaryLog, proofStep(1, "Other"))
	waits := 0
	onProofAwait(t, func(string) { waits++ })
	_, err := ScanWithOptions(t.Context(), f.index.DB, f.home, f.options)
	if !errors.Is(err, store.ErrAntigravityProofBusy) || !ingest.IsSourceReadError(err) || len(ingest.SourceFailures(err)) != 1 {
		t.Fatalf("held source: %v", err)
	}
	if want := map[bool]int{false: 1, true: 2}[peer]; waits < 1 || waits > want {
		t.Fatalf("waited %d times", waits)
	}
	f.search(t, "Alpha", 1)
	f.search(t, "Fourth", 0)
	f.search(t, "Other", 1)
	if err = holder.Rollback(); err != nil {
		t.Fatal(err)
	}
	f.scan(t, false)
	f.search(t, "Fourth", 1)
	f.search(t, "Alpha", 0)
}

// unverifiedBatches makes every batch one whose connection proves nothing.
func unverifiedBatches(t *testing.T) (restore func()) {
	t.Helper()
	original := unverifiedBatch
	restore = func() { unverifiedBatch = original }
	t.Cleanup(restore)
	unverifiedBatch = func(*store.AntigravityPublication) bool { return true }
	return restore
}

// Such a batch refuses Antigravity sources one by one, leaves their rows, and
// writes and removes everything else.
func TestAntigravityProofSessionUnverifiedBatch(t *testing.T) {
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	src := f.source(t)
	row := func() (checkpoint string) {
		t.Helper()
		if err := f.index.DB.QueryRow("SELECT cursor||' '||prefix_hash||' '||coalesce(hex(antigravity_proof),'') FROM session_sources WHERE source_path=?", src.Path).Scan(&checkpoint); err != nil {
			t.Fatal(err)
		}
		return checkpoint
	}
	before := row()
	codex := filepath.Join(f.home, ".codex", "sessions", "plain.jsonl")
	writeSessionSource(t, codex, `{"type":"session_meta","payload":{"session_id":"plain"}}`,
		`{"type":"visible_user_prompt","timestamp":"2026-02-01T10:00:00Z","payload":{"text":"Unrelated"}}`)
	fixture.Row(t, f.summary, "unreadable", f.root, "")
	unreadable := fixture.Log(t, f.root, "unreadable", platform.AntigravityPrimaryLog, "not a transcript\n")
	fixture.Append(t, f.path, proofStep(2, "Beta"))
	restore := unverifiedBatches(t)
	_, err := ScanWithOptions(t.Context(), f.index.DB, f.home, f.options)
	if !errors.Is(err, store.ErrAntigravityProofUnavailable) {
		t.Fatalf("unverified batch: %v", err)
	}
	want := []ingest.SourceIssue{
		{Path: "transcript.jsonl", Category: "transcript", Reason: "source_proof_unverifiable"},
		{Path: "transcript.jsonl", Category: "transcript", Reason: "source_unreadable"},
	}
	if issues := ingest.SourceIssues(err, f.home); !reflect.DeepEqual(issues, want) {
		t.Fatalf("source issues = %+v, want %+v", issues, want)
	}
	f.search(t, "Unrelated", 1)
	f.search(t, "Beta", 0)
	if got := row(); got != before {
		t.Fatalf("refused source changed its row: %s -> %s", before, got)
	}
	if _, err = f.summary.Exec("DELETE FROM conversation_summaries WHERE conversation_id='unreadable'"); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(unreadable); err != nil {
		t.Fatal(err)
	}
	restore()
	f.scan(t, false)
	f.search(t, "Beta", 1)

	if _, err = f.summary.Exec("DELETE FROM conversation_summaries"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{f.path, codex} {
		if err = os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	restore = unverifiedBatches(t)
	_, removed, gone, err := DeleteAntigravitySourceWithRound(t.Context(), f.index.DB, src.Path, ingest.CaptureAntigravityDeletion(f.home), f.options.ProofRound)
	if err != nil || gone || removed != 0 {
		t.Fatalf("unverified deletion: gone=%v removed=%d: %v", gone, removed, err)
	}
	if err = FinalizeInventoryWithRound(t.Context(), f.index.DB, f.home, nil, f.options.ProofRound, f.options.Failures); err != nil {
		t.Fatal(err)
	}
	f.search(t, "Alpha", 1)
	f.search(t, "Unrelated", 0)
	restore()
	if err = FinalizeInventoryWithRound(t.Context(), f.index.DB, f.home, nil, f.options.ProofRound, f.options.Failures); err != nil {
		t.Fatal(err)
	}
	f.search(t, "Alpha", 0)
}

func TestAntigravityProofSessionUnverifiedRebuild(t *testing.T) {
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	initial := f.proof(t)
	fixture.Log(t, f.root, "proof", platform.AntigravityPrimaryLog, proofStep(2, "Replacement"))
	src := f.source(t)
	failures := f.options.Failures
	failures.Remember(src, ingest.SourceFailure(src, ingest.ErrSourceChanged), f.home, true)
	beforeFailures := failures.SnapshotForSave([]ingest.Source{src})
	snapshot := func() [][]string {
		return [][]string{
			snapshotSessionRows(t, f.index.DB, "SELECT * FROM session_sources ORDER BY source_path"),
			snapshotSessionRows(t, f.index.DB, "SELECT * FROM session_documents ORDER BY rowid"),
			snapshotSessionRows(t, f.index.DB, "SELECT * FROM session_metadata ORDER BY source_path,client,session_id"),
		}
	}
	before := snapshot()
	restore := unverifiedBatches(t)
	_, err := RebuildWithOptions(t.Context(), f.index.DB, f.home, f.options)
	if issues := ingest.SourceIssues(err, f.home); !errors.Is(err, store.ErrAntigravityProofUnavailable) ||
		len(issues) != 1 || issues[0].Reason != ingest.ReasonSourceProofUnverifiable {
		t.Errorf("unverified rebuild did not report source_proof_unverifiable: %v", err)
	}
	if got := snapshot(); !reflect.DeepEqual(before, got) {
		t.Error("unverified rebuild changed committed checkpoint, proof bytes, or projections")
	}
	if got := failures.SnapshotForSave([]ingest.Source{src}); len(beforeFailures) != 1 || !reflect.DeepEqual(beforeFailures, got) {
		t.Errorf("unverified rebuild changed failure records: before=%v after=%v", beforeFailures, got)
	}
	restore()
	f.scan(t, true)
	f.search(t, "Alpha", 0)
	f.search(t, "Replacement", 1)
	if bytes.Equal(initial, f.proof(t)) || len(failures.SnapshotForSave([]ingest.Source{src})) != 0 {
		t.Fatal("verified retry did not publish a fresh proof and settle the failure")
	}
}

func TestAntigravityProofSessionUnverifiedRebuildBoundaries(t *testing.T) {
	t.Run("undiscovered native checkpoint", func(t *testing.T) {
		f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
		if _, err := f.index.DB.Exec(`UPDATE session_sources SET antigravity_proof=NULL;
			CREATE TRIGGER block_checkpoint_delete BEFORE DELETE ON session_sources
			BEGIN SELECT RAISE(ABORT, 'rebuild attempted DELETE'); END`); err != nil {
			t.Fatal(err)
		}
		f.options.PreparedSources = []ingest.Source{}
		unverifiedBatches(t)
		_, err := RebuildWithOptions(t.Context(), f.index.DB, f.home, f.options)
		if issues := ingest.SourceIssues(err, f.home); len(issues) != 1 || issues[0].Reason != ingest.ReasonSourceProofUnverifiable {
			t.Fatalf("undiscovered native checkpoint must refuse rebuild before DELETE: %v", err)
		}
	})
	t.Run("new native source", func(t *testing.T) {
		f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
		if _, err := f.index.DB.Exec("DELETE FROM session_documents; DELETE FROM session_metadata; DELETE FROM session_sources"); err != nil {
			t.Fatal(err)
		}
		unverifiedBatches(t)
		_, err := RebuildWithOptions(t.Context(), f.index.DB, f.home, f.options)
		if issues := ingest.SourceIssues(err, f.home); len(issues) != 1 || issues[0].Reason != ingest.ReasonSourceProofUnverifiable {
			t.Fatalf("new native source must refuse rebuild: %v", err)
		}
		f.search(t, "Alpha", 0)
	})
	t.Run("codex only", func(t *testing.T) {
		f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
		if _, err := f.index.DB.Exec("DELETE FROM session_documents; DELETE FROM session_metadata; DELETE FROM session_sources"); err != nil {
			t.Fatal(err)
		}
		if _, err := f.summary.Exec("DELETE FROM conversation_summaries"); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(f.path); err != nil {
			t.Fatal(err)
		}
		codex := filepath.Join(f.home, ".codex", "sessions", "plain.jsonl")
		writeSessionSource(t, codex, `{"type":"session_meta","payload":{"session_id":"plain"}}`,
			`{"type":"visible_user_prompt","timestamp":"2026-02-01T10:00:00Z","payload":{"text":"Independent"}}`)
		unverifiedBatches(t)
		f.scan(t, true)
		f.search(t, "Independent", 1)
	})
}

func TestAntigravityProofSessionUnverifiedRemovalFromOtherHome(t *testing.T) {
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	src, before := f.source(t), f.proof(t)
	if err := os.Remove(f.path); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if ingest.SourceClient(home, src.Path) != "" {
		t.Fatal("fixture path must be outside the current home")
	}
	unverifiedBatches(t)
	if err := FinalizeInventoryWithRound(t.Context(), f.index.DB, home, nil, f.options.ProofRound, f.options.Failures); err != nil {
		t.Fatal(err)
	}
	var got []byte
	if err := f.index.DB.QueryRow("SELECT antigravity_proof FROM session_sources WHERE source_path=?", src.Path).Scan(&got); err != nil || !bytes.Equal(got, before) {
		t.Fatalf("unverified removal changed a native checkpoint from another home: %v", err)
	}
	f.search(t, "Alpha", 1)
}

func TestAntigravityProofSessionUnverifiedReclassifiedSource(t *testing.T) {
	for _, scenario := range []string{"initial reservation", "range reproof", "stale checkpoint", "shared batch"} {
		t.Run(scenario, func(t *testing.T) {
			home := physicalTempDir(t)
			oldHome := filepath.Join(home, ".codex", "sessions", "previous-home")
			if err := os.MkdirAll(oldHome, 0o700); err != nil {
				t.Fatal(err)
			}
			f := newSessionProofFixtureInHome(t, platform.AntigravityPrimaryLog, oldHome)
			f.proof(t)
			writeSessionSource(t, f.path, `{"type":"session_meta","payload":{"session_id":"plain"}}`,
				`{"type":"visible_user_prompt","timestamp":"2026-02-01T10:00:00Z","payload":{"text":"Replacement"}}`)
			const ordinaryName = "ordinary-batch.jsonl"
			ordinaryPath := filepath.Join(home, ".codex", "sessions", ordinaryName)
			wantSources, where := 1, ""
			if scenario == "shared batch" {
				writeSessionSource(t, ordinaryPath, `{"type":"session_meta","payload":{"session_id":"ordinary"}}`,
					`{"type":"visible_user_prompt","timestamp":"2026-02-01T10:00:00Z","payload":{"text":"Sharedbatchretained"}}`)
				wantSources++
				where = " WHERE source_path NOT LIKE '%/" + ordinaryName + "'"
			}
			sources, err := ingest.Discover(home)
			if err != nil || len(sources) != wantSources || sources[wantSources-1].Client != "codex" || sources[wantSources-1].Path != f.path {
				t.Fatalf("existing Antigravity path not rediscovered as Codex: %v", err)
			}
			if scenario == "shared batch" && sources[0].Path != ordinaryPath {
				t.Fatal("ordinary source must precede the reclassified source")
			}
			snapshot := func() sessionIndexSnapshot {
				return sessionIndexSnapshot{
					sources:   snapshotSessionRows(t, f.index.DB, "SELECT * FROM session_sources"+where+" ORDER BY source_path"),
					metadata:  snapshotSessionRows(t, f.index.DB, "SELECT * FROM session_metadata"+where+" ORDER BY source_path,client,session_id"),
					documents: snapshotSessionRows(t, f.index.DB, "SELECT * FROM session_documents"+where+" ORDER BY rowid"),
				}
			}
			before := snapshot()

			begin, unverified, reprove := beginSessionPublication, unverifiedBatch, beforeRangeReprove
			continueBatch := continueSessionBatch
			restore := func() {
				beginSessionPublication, unverifiedBatch, beforeRangeReprove = begin, unverified, reprove
				continueSessionBatch = continueBatch
			}
			t.Cleanup(restore)
			reservations, rangeReads := 0, 0
			beginSessionPublication = func(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
				reservations++
				if reservations == 1 {
					switch scenario {
					case "range reproof":
						fixture.Append(t, f.path, `{"type":"visible_user_prompt","timestamp":"2026-02-01T10:01:00Z","payload":{"text":"Lateappend"}}`+"\n")
					case "stale checkpoint":
						if _, err := db.ExecContext(ctx, "UPDATE session_sources SET priority=priority+1 WHERE source_path=?", f.path); err != nil {
							t.Fatal(err)
						}
						before = snapshot()
					}
				}
				return begin(ctx, db)
			}
			beforeRangeReprove = func() { rangeReads++ }
			wantReservations, wantRangeReads := 2, 0
			switch scenario {
			case "initial reservation":
				wantReservations = 1
			case "range reproof":
				wantRangeReads = 1
			case "shared batch":
				wantReservations = 1
				continueSessionBatch = func(time.Time, bool) bool { return true }
			}
			unverifiedBatch = func(*store.AntigravityPublication) bool { return reservations == wantReservations }
			const inventoryID = "reclassified"
			var epoch int64
			if err := f.index.DB.QueryRow("SELECT epoch FROM session_index_generation WHERE singleton=1").Scan(&epoch); err != nil {
				t.Fatal(err)
			}
			inventory := make([]store.InventorySource, 0, len(sources))
			for _, source := range sources {
				inventory = append(inventory, store.InventorySource{Path: source.Path, Identity: source.Identity, End: source.Size})
			}
			if err := f.index.AcceptInventory(t.Context(), inventoryID, epoch, inventory, time.Now()); err != nil {
				t.Fatal(err)
			}
			options := f.options
			options.Batch, options.PreparedSources, options.CoverageInventoryID = true, sources, inventoryID
			_, err = ScanWithOptions(t.Context(), f.index.DB, home, options)
			if issues := ingest.SourceIssues(err, home); len(issues) != 1 || issues[0].Reason != ingest.ReasonSourceProofUnverifiable ||
				!ingest.NeedsRetry(err) {
				t.Errorf("unverified reclassified source did not report a retryable source_proof_unverifiable: %v", err)
			}
			if reservations != wantReservations || rangeReads != wantRangeReads {
				t.Errorf("reservations=%d range reads=%d, want %d and %d", reservations, rangeReads, wantReservations, wantRangeReads)
			}
			if got := snapshot(); !reflect.DeepEqual(got, before) {
				t.Error("unverified reclassified source changed documents, metadata or checkpoint/proof bytes")
			}
			var coverage string
			if err := f.index.DB.QueryRow("SELECT state FROM source_domain_checkpoints WHERE inventory_id=? AND source_path=?", inventoryID, f.path).
				Scan(&coverage); err != nil || coverage != "pending" {
				t.Errorf("unverified reclassified source advanced coverage: state=%q err=%v", coverage, err)
			}

			if scenario == "shared batch" {
				docs, err := Search(t.Context(), f.index.DB, "Sharedbatchretained")
				if err != nil || len(docs) != 1 {
					t.Errorf("ordinary source in the rejected source's batch did not commit: %d documents, err=%v", len(docs), err)
				}
			}

			restore()
			if _, err := ScanWithOptions(t.Context(), f.index.DB, home, f.options); err != nil {
				t.Fatalf("verified retry did not converge: %v", err)
			}
			f.search(t, "Alpha", 0)
			f.search(t, "Replacement", 1)
			if scenario == "range reproof" {
				f.search(t, "Lateappend", 1)
			}
			var identity string
			var proof []byte
			if err := f.index.DB.QueryRow("SELECT identity,antigravity_proof FROM session_sources WHERE source_path=?", f.path).Scan(&identity, &proof); err != nil || ingest.IsAntigravitySourceIdentity(identity) || proof != nil {
				t.Fatalf("verified retry did not replace the native checkpoint: identity=%q proof=%x err=%v", identity, proof, err)
			}
		})
	}
}

func TestAntigravityProofSessionLargeNativeFirstPublication(t *testing.T) {
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	fixture.Row(t, f.summary, "large", f.root, "")
	var log bytes.Buffer
	for i := range writeTxRows + 1 {
		log.WriteString(proofStep(i+1, "Large"))
	}
	path := fixture.Log(t, f.root, "large", platform.AntigravityPrimaryLog, log.String())
	sources, err := ingest.Discover(f.home)
	if err != nil {
		t.Fatal(err)
	}
	options := f.options
	options.Batch = true
	for _, source := range sources {
		if source.Path == path {
			options.PreparedSources = []ingest.Source{source}
			break
		}
	}
	if len(options.PreparedSources) != 1 {
		t.Fatal("large native source was not discovered")
	}
	begin, unverified := beginSessionPublication, unverifiedBatch
	t.Cleanup(func() { beginSessionPublication, unverifiedBatch = begin, unverified })
	reservations := 0
	beginSessionPublication = func(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
		reservations++
		return begin(ctx, db)
	}
	unverifiedBatch = func(*store.AntigravityPublication) bool { return reservations > 1 }
	if _, err = ScanWithOptions(t.Context(), f.index.DB, f.home, options); err != nil {
		t.Fatal(err)
	}
	if reservations != 1 {
		t.Fatalf("large native first publication opened %d writers", reservations)
	}
	f.search(t, "Large", writeTxRows+1)
}
