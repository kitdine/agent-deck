package usage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
)

type usageProofLog struct {
	antigravityUsageLog
	round        *store.AntigravityProofRound
	peer         *store.Store
	peerFailures *ingest.FailureCache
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

func newUsageProofLog(t *testing.T, data string) usageProofLog {
	t.Helper()
	return newUsageProofLogInHome(t, data, t.TempDir())
}

func newUsageProofLogInHome(t *testing.T, data, home string) usageProofLog {
	t.Helper()
	ctx, state := t.Context(), physicalTempDir(t)
	lock, err := store.AcquireScanLock(ctx, state, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Release() })
	core, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = core.Close() })
	peer, err := store.OpenSessions(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	s := New(core, home)
	s.MachineIdentity = func(context.Context) (string, error) { return "synthetic", nil }
	s.Failures = ingest.NewFailureCache(nil)
	failures := ingest.NewFailureCache(nil)
	round := store.NewAntigravityProofRound(ctx, state, store.AntigravityProofAccess{
		Usage: core, Session: peer, UsageFailures: s.Failures, SessionFailures: failures, AllWriters: true,
	})
	if round == nil {
		t.Fatal("missing publication round")
	}
	t.Cleanup(round.Close)
	s.ProofRound = round
	root := fixture.Roots(t, home)[0]
	summary := fixture.Summary(t, root, true)
	fixture.Row(t, summary, "cursor", "", "")
	path := fixture.Log(t, root, "cursor", platform.AntigravityPrimaryLog, data)
	return usageProofLog{antigravityUsageLog{s, summary, root, path}, round, peer, failures}
}

func (l usageProofLog) source(t *testing.T) ingest.Source {
	t.Helper()
	inv, err := l.s.Inventory(t.Context())
	if err != nil || len(inv.Entries) != 1 {
		t.Fatalf("inventory %d: %v", len(inv.Entries), err)
	}
	return inv.Entries[0].source()
}

func (l usageProofLog) raw(t *testing.T) []byte {
	t.Helper()
	var b []byte
	if err := l.s.Store.DB.QueryRow("SELECT antigravity_proof FROM usage_source_files WHERE path=?", l.path).Scan(&b); err != nil {
		t.Fatal(err)
	}
	return b
}

func (l usageProofLog) turns(t *testing.T, want string) {
	t.Helper()
	var got sql.NullString
	if err := l.s.Store.DB.QueryRow("SELECT group_concat(turn_index) FROM (SELECT turn_index FROM usage_events ORDER BY turn_index)").Scan(&got); err != nil || got.String != want {
		t.Fatalf("turns = %q want %q: %v", got.String, want, err)
	}
}

func TestAntigravityProofUsageConflict(t *testing.T) {
	l := newUsageProofLog(t, fixture.Planner(1, 11, ""))
	l.scan(t)
	before := l.checkpoint(t)
	if len(l.raw(t)) != 159 {
		t.Fatal("missing first publication")
	}
	fixture.Log(t, l.root, "cursor", platform.AntigravityPrimaryLog, fixture.Planner(1, 22, "")+fixture.Planner(3, 33, ""))
	stats, err := l.s.Scan(t.Context())
	if err != nil || l.s.Failures.NeedsReplay(l.path) || stats["native_conflicts"] != 1 || stats["imported"] != 1 {
		t.Fatalf("conflict did not commit the independent step: %v: %v", stats, err)
	}
	l.turns(t, "2,4")
	after := l.checkpoint(t)
	if after.cursor <= before.cursor || after.hash == before.hash || l.raw(t) != nil {
		t.Fatal("conflict must advance the read watermark and revoke the old proof")
	}
	if n := identityCount(t, l.s, `SELECT count(*) FROM usage_correction_evidence WHERE kind='pending' AND client='antigravity'`); n != 1 {
		t.Fatalf("conflict recorded %d pending candidates", n)
	}
	l.prepare(t, 0)
	stats, err = l.s.Scan(t.Context())
	if err != nil || stats["native_conflicts"] != 0 || stats["imported"] != 0 || l.s.Failures.NeedsReplay(l.path) {
		t.Fatalf("unchanged conflict was retried: %v %v", stats, err)
	}
	if n := identityCount(t, l.s, `SELECT count(*) FROM usage_correction_evidence WHERE kind='pending' AND client='antigravity'`); n != 1 {
		t.Fatalf("unchanged pending=%d", n)
	}
}

func TestAntigravityRepeatedConflictCountsOneStep(t *testing.T) {
	l := newUsageProofLog(t, fixture.Planner(1, 11, ""))
	l.scan(t)
	conflict := fixture.Planner(1, 22, "")
	l.rewrite(t, conflict+conflict+fixture.Planner(3, 33, ""))
	stats, err := l.s.Scan(t.Context())
	if err != nil || stats["native_conflicts"] != 1 || stats["imported"] != 1 {
		t.Fatalf("one disputed and one independent step: %v %v", stats, err)
	}
	l.turns(t, "2,4")
	if n := identityCount(t, l.s, `SELECT count(DISTINCT range_start) FROM usage_correction_evidence WHERE kind='pending' AND client='antigravity'`); n != 2 {
		t.Fatalf("pending offsets=%d", n)
	}
	if n := identityCount(t, l.s, `SELECT sum(input_tokens) FROM usage_events`); n != 44 {
		t.Fatalf("input=%d, want 11+33", n)
	}
}

func (l usageProofLog) rewrite(t *testing.T, data string) {
	t.Helper()
	fixture.Log(t, l.root, "cursor", platform.AntigravityPrimaryLog, data)
}

func (l usageProofLog) publication(t *testing.T) *ingest.AntigravityProofRecord {
	t.Helper()
	record := l.round.Prepare(t.Context(), ingest.AntigravityProofSession, l.source(t)).Target()
	if record == nil {
		t.Fatal("missing usage publication")
	}
	return record
}

// Exercise the actual session scan for its metadata and local checkpoint.
// Supply just the peer proof column using the native reader and codec so
// these tests do not depend on session's production wiring.
func (l usageProofLog) publishPeer(t *testing.T) *ingest.AntigravityProofRecord {
	t.Helper()
	ctx, src := t.Context(), l.source(t)
	previous := l.round.Prepare(ctx, ingest.AntigravityProofUsage, src).Target()
	var prior ingest.AntigravityCheckpoint
	if previous != nil {
		if err := l.peer.DB.QueryRow("SELECT identity,cursor,prefix_hash FROM session_sources WHERE source_path=?", l.path).Scan(&prior.Identity, &prior.CommittedCursor, &prior.CommittedPrefix); err != nil {
			t.Fatal(err)
		}
		prior.Proof = &ingest.AntigravityProofInput{Local: previous, LookupPeer: func(context.Context) *ingest.AntigravityProofRecord { return l.publication(t) }}
	}
	capture, err := ingest.ReadAntigravity(ctx, src, prior, func(ingest.AntigravityRecord) {})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = session.Scan(ctx, l.peer.DB, l.s.Home); err != nil {
		t.Fatal(err)
	}
	row, ok := l.round.Store(ingest.AntigravityProofSession).Row(src, src.Identity, src.Size, capture.Cursor, capture.Prefix)
	if !ok {
		t.Fatal("unbound peer")
	}
	record, err := capture.ProofChange.Apply(row, previous, capture.ProofPeer)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := record.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	res, err := l.peer.DB.Exec("UPDATE session_sources SET antigravity_proof=? WHERE source_path=? AND identity=? AND cursor=? AND prefix_hash=?", raw, l.path, src.Identity, capture.Cursor, capture.Prefix)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		t.Fatalf("peer rows %d: %v", n, err)
	}
	return record
}

func (l usageProofLog) rebuild(t *testing.T, wantMalformed int) {
	t.Helper()
	stats, warnings, err := l.s.Rebuild(t.Context())
	if err != nil || len(warnings) != 0 || stats["malformed"] != wantMalformed {
		t.Fatalf("rebuild %v %v: %v", stats, warnings, err)
	}
}

func (l usageProofLog) refused(t *testing.T, before usageCheckpoint) {
	t.Helper()
	stats, err := l.s.Scan(t.Context())
	issues := ingest.SourceIssues(err, l.s.Home)
	if len(issues) != 1 || issues[0].Reason != "source_unreadable" || !ingest.NeedsRetry(err) || stats["malformed"] != 0 || l.checkpoint(t) != before {
		t.Fatalf("expected retry with old checkpoint, got %v %v: %v", stats, issues, err)
	}
}

func TestAntigravityProofUsageIssueAndExtend(t *testing.T) {
	ctx := t.Context()
	a, b := fixture.Planner(1, 11, ""), fixture.Planner(2, 12, "")
	const k = `{"type":"CHECKPOINT","step_index":0}` + "\n"
	for _, rebuild := range []bool{false, true} {
		name := "scan"
		if rebuild {
			name = "rebuild"
		}
		t.Run(name, func(t *testing.T) {
			l := newUsageProofLog(t, a)
			l.scan(t)
			first := l.raw(t)
			if len(first) != 159 {
				t.Fatal("first read should have P only")
			}
			target := l.publishPeer(t)
			l.rebuild(t, 0)
			if !bytes.Equal(first, l.raw(t)) {
				t.Fatal("same content rotated P")
			}
			// A failed peer may still be the target of an independent rewrite.
			src := l.source(t)
			l.round.RememberFailure(l.peerFailures, src, ingest.SourceFailure(src, errors.New("synthetic failure")), l.s.Home, true)
			l.rewrite(t, k+a)
			if rebuild {
				l.rebuild(t, 0)
			} else {
				l.scan(t)
			}
			replaced := l.publication(t)
			clean, ok := replaced.Replaces(target)
			if !ok || clean != replaced.Current() || clean.Cursor != int64(len(k+a)) {
				t.Fatal("missing E for failed target")
			}
			issued := l.raw(t)
			l.rebuild(t, 0)
			if !bytes.Equal(issued, l.raw(t)) {
				t.Fatal("same-content replay changed P/E")
			}
			if _, err := l.s.Store.DB.Exec("UPDATE usage_source_files SET parser_version=?", ParserVersion-1); err != nil {
				t.Fatal(err)
			}
			l.scan(t)
			if !bytes.Equal(issued, l.raw(t)) {
				t.Fatal("unrelated parser replay changed P/E")
			}
			fixture.Append(t, l.path, b[len(b)/2:])
			stats, err := l.s.Scan(ctx)
			if err != nil || stats["malformed"] != 1 {
				t.Fatalf("torn append: %v %v", stats, err)
			}
			extended := l.raw(t)
			if got, ok := l.publication(t).Replaces(target); !ok || got != clean || len(extended) != 288 || !bytes.Equal(issued[159:], extended[159:]) || bytes.Equal(issued[103:119], extended[103:119]) {
				t.Fatal("append must rotate P and retain the original E")
			}
			stats, err = l.s.Scan(ctx)
			if err != nil || stats["malformed"] != 0 || !bytes.Equal(extended, l.raw(t)) {
				t.Fatal("unchanged scan republished")
			}
			fixture.Append(t, l.path, "unfinished")
			l.scan(t)
			if !bytes.Equal(extended, l.raw(t)) {
				t.Fatal("unclosed tail changed P/E")
			}
			l.turns(t, "2")
		})
	}
}

func TestAntigravityProofUsageBorrow(t *testing.T) {
	for _, mode := range []string{"scan", "direct", "rebuild"} {
		t.Run(mode, func(t *testing.T) {
			a, b, c := fixture.Planner(1, 11, ""), fixture.Planner(4, 14, ""), fixture.Planner(6, 16, "")
			l := newUsageProofLog(t, a)
			l.scan(t)
			l.publishPeer(t)
			before, local := l.checkpoint(t), l.publication(t)
			l.rewrite(t, b)
			peer := l.publishPeer(t)
			if _, ok := peer.Replaces(local); !ok {
				t.Fatal("missing loan fixture")
			}
			fixture.Append(t, l.path, "torn\n"+c)
			src := l.source(t)
			l.round.RememberFailure(l.peerFailures, src, ingest.SourceFailure(src, errors.New("failed generation")), l.s.Home, false)
			l.refused(t, before)
			l.turns(t, "2")
			l.peerFailures.Clear(l.path)
			var stats map[string]int
			var err error
			switch mode {
			case "scan":
				stats, err = l.s.Scan(t.Context())
			case "direct":
				stats, err = l.s.scanFileMode(t.Context(), inventoryEntry(src), false)
			case "rebuild":
				l.rebuild(t, 1)
			}
			if mode != "rebuild" && (err != nil || stats["malformed"] != 1) {
				t.Fatalf("borrow: %v %v", stats, err)
			}
			if got := l.checkpoint(t); got.cursor != src.Size || len(l.raw(t)) != 159 || got.proofBytes == before.proofBytes {
				t.Fatal("borrow must commit a new P without E")
			}
			l.turns(t, "2,5,7")
			l.rebuild(t, 1)
			l.turns(t, "2,5,7")
		})
	}
}

func TestAntigravityProofUsageLocalProtection(t *testing.T) {
	l := newUsageProofLog(t, fixture.Planner(1, 11, ""))
	l.scan(t)
	if _, err := l.s.Store.DB.Exec("UPDATE usage_source_files SET antigravity_proof=NULL"); err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	if l.raw(t) != nil {
		t.Fatal("skip must not backfill legacy proof")
	}
	fixture.Append(t, l.path, fixture.Planner(2, 12, ""))
	l.scan(t)
	l.turns(t, "2,3")
	before := l.checkpoint(t)
	if len(l.raw(t)) != 159 {
		t.Fatal("legacy append should issue P")
	}
	l.rewrite(t, fixture.Planner(4, 14, "")+"torn\n")
	l.refused(t, before)
	stats, warnings, err := l.s.Rebuild(t.Context())
	if err != nil || !slices.Equal(warnings, []string{"usage_source_rebuild_failed"}) || stats["malformed"] != 0 || l.checkpoint(t) != before {
		t.Fatalf("rebuild should refuse: %v %v %v", stats, warnings, err)
	}
	fixture.Append(t, l.path, fixture.Planner(6, 16, ""))
	l.refused(t, before)
	l.turns(t, "2,3")
	l.rewrite(t, fixture.Planner(4, 14, "")+fixture.Planner(6, 16, ""))
	l.scan(t)
	l.turns(t, "2,3,5,7")
	if err := os.Remove(l.path); err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	if c := l.checkpoint(t); c.cursor != 0 || l.raw(t) != nil {
		t.Fatal("summary retained a log proof")
	}
	l.turns(t, "2,3,5,7")
}

func TestAntigravityProofUsagePublicationRaces(t *testing.T) {
	for _, mode := range []string{"expired issue", "expired loan", "failed loan", "closed peer", "closed round", "revoked local", "changed log", "rollback", "busy", "cancel loan"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			a, b := fixture.Planner(1, 11, ""), fixture.Planner(4, 14, "")
			l := newUsageProofLog(t, a)
			l.scan(t)
			l.publishPeer(t)
			before := l.checkpoint(t)
			l.rewrite(t, b)
			borrow := mode == "expired loan" || mode == "failed loan" || mode == "revoked local" || mode == "rollback" || mode == "busy" || mode == "cancel loan"
			if borrow {
				l.publishPeer(t)
				fixture.Append(t, l.path, "torn\n")
			}
			src := l.source(t)
			p, err := l.s.prepareSource(ctx, inventoryEntry(src), false, nil)
			if err != nil || p.proof.candidate == nil {
				t.Fatalf("no candidate: %v", err)
			}
			w := usageWriter{s: l.s, ctx: ctx}
			defer w.abort()
			applied := 0
			w.applied = func(usagePublication) { applied++ }
			switch mode {
			case "expired issue", "expired loan":
				_, err = l.peer.DB.Exec("UPDATE session_sources SET antigravity_proof=NULL")
			case "failed loan":
				l.round.RememberFailure(l.peerFailures, src, ingest.SourceFailure(src, errors.New("new failure")), l.s.Home, true)
			case "closed round":
				l.round.Close()
			case "revoked local":
				_, err = l.s.Store.DB.Exec("UPDATE usage_source_files SET antigravity_proof=NULL")
				before = l.checkpoint(t)
			case "closed peer", "changed log", "cancel loan":
				// Change the observation after staging SQL, just before COMMIT.
				writeCtx, cancel := context.WithCancel(ctx)
				defer cancel()
				w.ctx = writeCtx
				validate := p.validateCaptured
				validations := 0
				p.validateCaptured = func() error {
					validations++
					if validations == 2 {
						if mode == "cancel loan" {
							cancel()
						} else if mode == "closed peer" {
							if err := l.peer.Close(); err != nil {
								t.Fatal(err)
							}
						} else {
							fixture.Append(t, l.path, "changed\n")
						}
					}
					return validate()
				}
			case "rollback":
				_, err = l.s.Store.DB.Exec(`CREATE TRIGGER deny_proof AFTER UPDATE OF antigravity_proof ON usage_source_files BEGIN SELECT RAISE(ABORT,'synthetic'); END`)
			case "busy":
				peerWrite, e := l.round.Begin(ctx, ingest.AntigravityProofSession, l.peer.DB, func(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
					conn, e := db.Conn(ctx)
					if e != nil {
						return nil, nil, e
					}
					tx, e := conn.BeginTx(ctx, nil)
					return tx, func() { _ = conn.Close() }, e
				})
				if e != nil {
					t.Fatal(e)
				}
				defer peerWrite.Rollback()
				err = peerWrite.Mark(l.path)
			}
			if err != nil {
				t.Fatal(err)
			}
			_, err = w.write(p, true)
			if mode == "expired issue" || mode == "closed peer" {
				if err != nil || applied != 1 || len(l.raw(t)) != 159 || l.checkpoint(t).hash == before.hash {
					t.Fatalf("independent P not committed alone: applied=%d err=%v", applied, err)
				}
				l.turns(t, "2,5")
				return
			}
			if err == nil || applied != 0 || l.checkpoint(t) != before {
				t.Fatalf("invalid publication escaped: applied=%d err=%v", applied, err)
			}
			l.turns(t, "2")
			if mode == "cancel loan" {
				if w.tx != nil || l.s.Store.DB.Stats().InUse != 0 {
					t.Fatal("cancelled loan retained a transaction or connection")
				}
				l.scan(t)
				l.turns(t, "2,5")
			}
			if mode == "rollback" {
				if _, err := l.s.Store.DB.Exec("DROP TRIGGER deny_proof"); err != nil {
					t.Fatal(err)
				}
				l.scan(t)
				l.turns(t, "2,5")
			}
		})
	}
}

func TestAntigravityProofUsageBatchRollback(t *testing.T) {
	l := newUsageProofLog(t, fixture.Planner(1, 11, ""))
	l.scan(t)
	before := l.checkpoint(t)
	fixture.Append(t, l.path, "torn\n"+fixture.Planner(2, 12, ""))
	src := l.source(t)
	p, err := l.s.prepareSource(t.Context(), inventoryEntry(src), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	var applied int
	w := usageWriter{s: l.s, ctx: t.Context(), applied: func(usagePublication) { applied++ }}
	defer w.abort()
	validate := p.validateCaptured
	p.validateCaptured = func() error {
		if len(w.pending) == 1 {
			fixture.Append(t, l.path, "changed\n")
		} else {
			// Force the time side of the batch condition to remain open
			// even on slow or instrumented builders.
			w.started = w.started.Add(time.Hour)
		}
		return validate()
	}
	committed, err := w.write(p, true)
	if !committed || !ingest.IsSourceReadError(err) || applied != 0 || w.tx != nil || l.checkpoint(t) != before {
		t.Fatalf("inline commit validation failed to roll back: settled=%t %v", committed, err)
	}
	l.turns(t, "2")
	stats, err := l.s.Scan(t.Context())
	if err != nil || stats["malformed"] != 2 {
		t.Fatalf("retry %v: %v", stats, err)
	}
	l.turns(t, "2,3")
}

func TestAntigravityProofUsageRemovalAndReplay(t *testing.T) {
	ctx := t.Context()
	l := newUsageProofLog(t, fixture.Planner(1, 11, ""))
	l.scan(t)
	before := l.checkpoint(t)
	if err := l.s.retainMissingSource(ctx, l.path); err != nil {
		t.Fatal(err)
	}
	if got := l.checkpoint(t); got.changed != -1 || got.hash != before.hash || got.proofType != "null" {
		t.Fatal("pending removal should revoke P only")
	}
	if err := l.s.finishMissingSources(ctx, Inventory{PendingMissing: true}); err != nil {
		t.Fatal(err)
	}
	if got := l.checkpoint(t); got.changed != -2 || got.proofType != "null" {
		t.Fatal("retired checkpoint should stay revoked")
	}
	l.scan(t)
	reissued := l.checkpoint(t)
	if reissued.proofBytes == before.proofBytes || len(reissued.proofBytes) != 159 {
		t.Fatal("restored source reused revoked P")
	}
	// Synthetic missing owner for this session makes its hidden copy due for replay.
	if _, err := l.s.Store.DB.Exec(`INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,changed_at) VALUES('missing','old',0,0,'',-1);
	UPDATE usage_events SET source_path='missing' WHERE session_id='cursor'`); err != nil {
		t.Fatal(err)
	}
	if err := l.s.finishMissingSources(ctx, Inventory{hidden: []string{l.path}}); err != nil {
		t.Fatal(err)
	}
	if got := l.checkpoint(t); got.parserVersion != replayParserVersion || got.proofType != "null" || got.hash != before.hash {
		t.Fatal("pending replay retained proof or lost local prefix")
	}
	l.scan(t)
	l.turns(t, "2")
	if got := l.checkpoint(t); got.proofBytes == reissued.proofBytes || len(got.proofBytes) != 159 {
		t.Fatal("replay must publish new P")
	}
}

func TestAntigravityProofUsageFailedPublicationCannotLend(t *testing.T) {
	l := newUsageProofLog(t, fixture.Planner(1, 11, ""))
	l.scan(t)
	l.publishPeer(t)
	l.rewrite(t, fixture.Planner(2, 12, ""))
	l.scan(t)
	before := l.checkpoint(t)
	if len(before.proofBytes) != 288 {
		t.Fatal("expected E before failure")
	}
	fixture.Append(t, l.path, "torn\n"+fixture.Planner(3, 13, ""))
	src := l.source(t)
	if _, err := l.s.Store.DB.Exec(`CREATE TRIGGER deny_proof AFTER UPDATE OF antigravity_proof ON usage_source_files BEGIN SELECT RAISE(ABORT,'synthetic'); END`); err != nil {
		t.Fatal(err)
	}
	stats, err := l.s.Scan(t.Context())
	if err == nil || stats["malformed"] != 0 || l.checkpoint(t) != before {
		t.Fatalf("rollback: %v %v", stats, err)
	}
	l.turns(t, "2,3")
	candidate := l.round.Prepare(t.Context(), ingest.AntigravityProofSession, src)
	if candidate.Target() == nil || candidate.Lender() != nil {
		t.Fatal("rolled back source must be a target only")
	}
	if _, err := l.s.Store.DB.Exec("DROP TRIGGER deny_proof"); err != nil {
		t.Fatal(err)
	}
	stats, err = l.s.Scan(t.Context())
	if err != nil || stats["malformed"] != 1 || l.round.Prepare(t.Context(), ingest.AntigravityProofSession, src).Lender() == nil {
		t.Fatalf("retry failed to requalify: %v %v", stats, err)
	}
	l.turns(t, "2,3,4")
}

func TestAntigravityProofUsageHeldByRoot(t *testing.T) {
	for _, mode := range []string{"held", "deferred summary"} {
		t.Run(mode, func(t *testing.T) {
			l := newUsageProofLog(t, fixture.Planner(1, 11, ""))
			l.scan(t)
			before := l.checkpoint(t)
			if err := os.Remove(l.path); err != nil {
				t.Fatal(err)
			}
			if mode == "held" {
				if _, err := l.summary.Exec("DELETE FROM conversation_summaries"); err != nil {
					t.Fatal(err)
				}
			}
			container := fixture.ACPContainer(t, l.s.Home)
			if err := os.MkdirAll(filepath.Dir(container), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(container, []byte("synthetic non-directory"), 0600); err != nil {
				t.Fatal(err)
			}
			_, err := l.s.Scan(t.Context())
			var held bool
			for _, failure := range ingest.SourceFailures(err) {
				if failure.Path == l.path && failure.Remembered {
					held = true
				}
			}
			if !held {
				t.Fatalf("expected held transcript: %v", err)
			}
			got := l.checkpoint(t)
			if got.hash != before.hash || got.cursor != before.cursor || got.proofType != "null" {
				t.Fatal("restricted retention must revoke proof only")
			}
			l.turns(t, "2")
		})
	}
}

func TestAntigravityProofUsageReplacementAndZeroCursor(t *testing.T) {
	l := newUsageProofLog(t, "unfinished")
	l.scan(t)
	if got := l.checkpoint(t); got.cursor != 0 || got.proofType != "null" {
		t.Fatal("zero cursor issued a proof")
	}
	a := fixture.Planner(1, 11, "")
	l.rewrite(t, a)
	l.scan(t)
	before := l.checkpoint(t)
	l.publishPeer(t)
	// Hold the first file open under another name to exclude inode reuse.
	if err := os.Rename(l.path, filepath.Join(filepath.Dir(l.path), "held")); err != nil {
		t.Fatal(err)
	}
	l.rewrite(t, fixture.Planner(4, 14, "")+"torn\n"+fixture.Planner(6, 16, ""))
	src := l.source(t)
	key, ok := src.AntigravityProofSource()
	if !ok || key.Matches(before.identity) {
		t.Fatal("expected a different physical file")
	}
	stats, err := l.s.Scan(t.Context())
	if err != nil || stats["malformed"] != 1 || len(l.raw(t)) != 159 {
		t.Fatalf("first observation of replacement: %v %v", stats, err)
	}
	l.turns(t, "2,5,7")
	l.rebuild(t, 1)
	l.turns(t, "2,5,7")
}

func TestAntigravityProofUsageUnboundOrWrongStore(t *testing.T) {
	ctx := t.Context()
	l := newUsageProofLog(t, fixture.Planner(1, 11, ""))
	l.scan(t)
	l.publishPeer(t)
	before := l.checkpoint(t)
	l.rewrite(t, fixture.Planner(4, 14, ""))
	l.publishPeer(t)
	fixture.Append(t, l.path, "torn\n")
	l.s.ProofRound = nil
	l.refused(t, before)
	l.s.ProofRound = l.round
	l.scan(t)
	l.turns(t, "2,5")
	other, err := store.Open(ctx, physicalTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	unbound := New(other, l.s.Home)
	unbound.ProofRound = l.round
	unbound.Failures = ingest.NewFailureCache(nil)
	if _, err = unbound.scanFileMode(ctx, inventoryEntry(l.source(t)), false); !errors.Is(err, store.ErrAntigravityProofUnavailable) {
		t.Fatalf("wrong store accepted: %v", err)
	}
	if got, err := loadUsageCheckpoint(ctx, other.DB, l.path); err != nil || got.found {
		t.Fatal("wrong store received a checkpoint")
	}
	l.turns(t, "2,5")
}

// A committed WAL append between staging the checkpoint and COMMIT invalidates
// the capture only when the reader actually used the completion database.
func TestAntigravityProofUsageGenerationWAL(t *testing.T) {
	for _, name := range []string{"self-contained", "completed"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			first, second := fixture.Planner(1, 11, ""), fixture.Planner(2, 12, "")
			if name == "completed" {
				second = `{"type":"PLANNER_RESPONSE","step_index":2,"created_at":"` + fixture.At + `"}` + "\n"
			}
			l := newUsageProofLog(t, first)
			l.scan(t)
			before := l.checkpoint(t)
			path := fixture.Conversation(t, l.root, "cursor")
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.SetMaxOpenConns(1)
			const model = "gemini-4-carbon-high"
			if _, err := db.Exec("PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0"); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("INSERT INTO gen_metadata(data) VALUES (?)", fixture.Generation(2, model, 12, 7, 3)); err != nil {
				t.Fatal(err)
			}
			walSize := func() int64 {
				t.Helper()
				info, err := os.Stat(path + "-wal")
				if err != nil {
					t.Fatal(err)
				}
				return info.Size()
			}
			fixture.Append(t, l.path, second)
			p := l.prepare(t, len(second), len(first))
			if got := p.events[0].Tokens["input_tokens"]; got != 12 {
				t.Fatalf("prepared input = %d, want 12", got)
			}
			w := usageWriter{s: l.s, ctx: ctx}
			defer w.abort()
			validate := p.validateCaptured
			p.validateCaptured = func() error {
				if len(w.pending) == 1 {
					size := walSize()
					if _, err := db.Exec("UPDATE gen_metadata SET data=?", fixture.Generation(2, model, 19, 7, 3)); err != nil {
						t.Fatal(err)
					}
					if walSize() <= size {
						t.Fatal("expected a committed WAL append")
					}
				}
				return validate()
			}
			done, err := w.write(p, true)
			if !done || w.tx != nil {
				t.Fatalf("native publication did not settle inline: %t %v", done, err)
			}
			want := 12
			if name == "completed" {
				if !errors.Is(err, ingest.ErrSourceChanged) || !ingest.NeedsRetry(err) || l.checkpoint(t) != before {
					t.Fatalf("used completion changed: expected rollback and retry, got %v", err)
				}
				l.turns(t, "2")
				l.scan(t)
				want = 19
			} else if err != nil {
				t.Fatalf("unused WAL append rejected: cursor %d -> %d -> %d: %v", before.cursor, p.cursor, l.checkpoint(t).cursor, err)
			}
			after := l.checkpoint(t)
			if after.cursor != int64(len(first)+len(second)) || len(after.proofBytes) != 159 || after.proofBytes == before.proofBytes {
				t.Fatal("expected the advanced checkpoint and a fresh P")
			}
			l.turns(t, "2,3")
			var input int
			if err := l.s.Store.DB.QueryRow("SELECT input_tokens FROM usage_events WHERE turn_index=3").Scan(&input); err != nil || input != want {
				t.Fatalf("published input=%d want %d: %v", input, want, err)
			}
			t.Logf("WAL append: cursor %d -> %d, published input %d", before.cursor, after.cursor, input)
		})
	}
}

func TestAntigravityProofUsageLocalPrepared(t *testing.T) {
	ctx, state, home := t.Context(), physicalTempDir(t), t.TempDir()
	lock, err := store.AcquireScanLock(ctx, state, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	core, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	round := store.ReserveLocalAntigravityProofRound(ctx, state, ingest.AntigravityProofUsage)
	if round == nil {
		t.Fatal("cannot reserve local usage round")
	}
	defer round.Close()
	if !round.BindLocal(ctx, core) || round.Store(ingest.AntigravityProofSession) != nil {
		t.Fatal("expected a local usage binding only")
	}
	s := New(core, home)
	s.ProofRound, s.Failures = round, ingest.NewFailureCache(nil)
	s.MachineIdentity = func(context.Context) (string, error) { return "synthetic", nil }
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, false), "cursor", "", "")
	// The entry point supplies the authorized inventory, including on rebuild.
	publish := func(data string) usageCheckpoint {
		t.Helper()
		path := fixture.Log(t, root, "cursor", platform.AntigravityPrimaryLog, data)
		sources, err := ingest.Discover(home)
		if err != nil || len(sources) != 1 || sources[0].Path != path {
			t.Fatalf("discover: %d sources, %v", len(sources), err)
		}
		s.PreparedSources = sources
		if _, err := s.Scan(ctx); err != nil {
			t.Fatal(err)
		}
		c := (antigravityUsageLog{s: s, path: path}).checkpoint(t)
		row, ok := round.Store(ingest.AntigravityProofUsage).Row(sources[0], c.identity, c.size, c.cursor, c.hash)
		record, err := ingest.DecodeAntigravityProofRecord([]byte(c.proofBytes), row)
		if !ok || err != nil || record == nil || len(c.proofBytes) != 159 || c.cursor != int64(len(data)) {
			t.Fatalf("local publication cursor=%d proof=%d: %v", c.cursor, len(c.proofBytes), err)
		}
		return c
	}
	first := publish(fixture.Planner(1, 11, ""))
	next := publish(fixture.Planner(3, 13, ""))
	if first.proofBytes == next.proofBytes {
		t.Fatal("local rewrite retained old P")
	}
	if _, warnings, err := s.Rebuild(ctx); err != nil || len(warnings) != 0 {
		t.Fatalf("local rebuild: %v %v", warnings, err)
	}
	l := usageProofLog{antigravityUsageLog: antigravityUsageLog{s: s, path: s.PreparedSources[0].Path}}
	if l.checkpoint(t).proofBytes != next.proofBytes {
		t.Fatal("same-content local rebuild rotated P")
	}
	l.turns(t, "2,4")
	files, err := os.ReadDir(state)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		switch file.Name() {
		case "sessions.sqlite3", "sessions.sqlite3-wal", "sessions.sqlite3-shm", "sessions.sqlite3-journal":
			t.Fatalf("created peer file %s", file.Name())
		}
	}
}

func TestAntigravityProofUsageBatchAttribution(t *testing.T) {
	for _, exclusive := range []bool{false, true} {
		t.Run(fmt.Sprintf("exclusive_successor=%t", exclusive), func(t *testing.T) {
			ctx := t.Context()
			first := fixture.Planner(1, 11, "")
			l := newUsageProofLog(t, first)
			if exclusive {
				l.scan(t)
				l.publishPeer(t)
			}
			fixture.Row(t, l.summary, "a", "", "")
			path := fixture.Log(t, l.root, "a", platform.AntigravityPrimaryLog, first)
			l.scan(t)
			if exclusive {
				l.rewrite(t, fixture.Planner(3, 13, ""))
			} else {
				fixture.Append(t, l.path, "torn\n"+fixture.Planner(3, 13, ""))
			}
			fixture.Append(t, path, "torn\n"+fixture.Planner(3, 13, ""))
			inv, err := l.s.Inventory(ctx)
			if err != nil || len(inv.Entries) != 2 {
				t.Fatalf("inventory: %v", err)
			}
			prepare := func(entry InventoryEntry) *preparedSource {
				t.Helper()
				result, err := l.s.prepareSource(ctx, entry, false, nil)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(result.close)
				return result
			}
			firstEntry, nextEntry := inv.Entries[0], inv.Entries[1]
			if firstEntry.Path != path {
				firstEntry, nextEntry = nextEntry, firstEntry
			}
			if firstEntry.Path != path || nextEntry.Path != l.path {
				t.Fatalf("unexpected inventory paths: %v", inv.Entries)
			}
			a, next := prepare(firstEntry), prepare(nextEntry)
			if exclusive != (next.proof.candidate != nil) {
				t.Fatal("unexpected successor proof candidate")
			}
			var applied []string
			w := usageWriter{s: l.s, ctx: ctx, failures: l.s.Failures, applied: func(result usagePublication) {
				applied = append(applied, result.entry.Path)
			}}
			defer w.abort()
			validate := a.validateCaptured
			a.validateCaptured = func() error {
				if len(w.pending) == 1 {
					fixture.Append(t, path, fixture.Planner(4, 14, ""))
				} else {
					w.started = w.started.Add(time.Hour)
				}
				return validate()
			}
			done, err := w.writeReduced(0, a, true)
			issues := ingest.SourceFailures(err)
			if !done || len(issues) != 1 || issues[0].Path != path || !errors.Is(err, ingest.ErrSourceChanged) ||
				w.tx != nil || len(applied) != 0 || !l.s.Failures.NeedsReplay(path) {
				t.Fatalf("A did not settle alone: done=%t applied=%v err=%v", done, applied, err)
			}
			if done, err = w.writeReduced(1, next, true); !done || err != nil || !slices.Equal(applied, []string{l.path}) {
				t.Fatalf("successor did not settle separately: done=%t applied=%v err=%v", done, applied, err)
			}
			rejected, err := loadUsageCheckpoint(ctx, l.s.Store.DB, path)
			stored := l.checkpoint(t)
			wantProofLen := 159
			if exclusive {
				wantProofLen = 288
			}
			if err != nil || rejected != a.checkpoint || stored == next.checkpoint || len(stored.proofBytes) != wantProofLen ||
				l.round.Prepare(ctx, ingest.AntigravityProofSession, a.entry.source()).Lender() != nil ||
				l.round.Prepare(ctx, ingest.AntigravityProofSession, next.entry.source()).Lender() == nil {
				t.Fatalf("wrong checkpoint or lending eligibility after independent publication: %v", err)
			}
			failed := l.s.Failures.Snapshot(inv.sources())
			if len(failed) != 1 || failed[path].Issue.Reason != "source_changed" {
				t.Fatalf("unexpected failures: %v", failed)
			}
			stats, err := l.s.Scan(ctx)
			if err != nil || stats["malformed"] != 1 || l.s.Failures.NeedsRetry() ||
				l.round.Prepare(ctx, ingest.AntigravityProofSession, a.entry.source()).Lender() == nil {
				t.Fatalf("next round failed to requalify A: %v %v", stats, err)
			}
		})
	}
}

func TestAntigravityProofUsageLoanFailureBeforeCommit(t *testing.T) {
	ctx := t.Context()
	l := newUsageProofLog(t, fixture.Planner(1, 11, `,"text":"Alpha"`))
	l.scan(t)
	l.publishPeer(t)
	before := l.checkpoint(t)
	l.rewrite(t, fixture.Planner(4, 14, `,"text":"Delta"`))
	l.publishPeer(t)
	fixture.Append(t, l.path, "bad\n"+fixture.Planner(6, 16, `,"text":"Omega"`))
	src := l.source(t)
	p, err := l.s.prepareSource(ctx, inventoryEntry(src), false, nil)
	if err != nil || p.proof.change.Action != ingest.AntigravityProofBorrow || p.r["malformed"] != 1 {
		t.Fatalf("missing loan fixture: %v", err)
	}
	var applied, malformed int
	w := usageWriter{s: l.s, ctx: ctx, failures: l.s.Failures, applied: func(result usagePublication) {
		applied++
		malformed += result.stats["malformed"]
	}}
	defer w.abort()
	validate := p.validateCaptured
	checks := 0
	p.validateCaptured = func() error {
		checks++
		if checks == 2 {
			var staged int64
			if err := w.tx.QueryRow("SELECT cursor FROM usage_source_files WHERE path=?", l.path).Scan(&staged); err != nil || staged != src.Size {
				t.Fatalf("loan not staged: %d %v", staged, err)
			}
			// Model the peer reporting contention without a session transaction.
			l.round.RememberFailure(l.peerFailures, src, ingest.SourceFailure(src, store.ErrAntigravityProofBusy), l.s.Home, true)
			if p.proof.candidate.Target() == nil || p.proof.candidate.Lender() != nil {
				t.Fatal("expected a valid target that can no longer lend")
			}
		}
		return validate()
	}
	_, err = w.writeReduced(0, p, false)
	issues := ingest.SourceIssues(err, l.s.Home)
	after := l.checkpoint(t)
	if checks != 2 || !ingest.NeedsRetry(err) || !errors.Is(err, store.ErrAntigravityProofUnavailable) ||
		len(issues) != 1 || issues[0].Reason != "source_unreadable" || w.tx != nil || applied != 0 || malformed != 0 || after != before {
		t.Fatalf("loan cursor %d -> %d, applied=%d malformed=%d checks=%d: %v", before.cursor, after.cursor, applied, malformed, checks, err)
	}
	l.turns(t, "2")
	if !l.s.Failures.NeedsReplay(l.path) || l.round.Prepare(ctx, ingest.AntigravityProofSession, src).Lender() != nil {
		t.Fatal("failed borrower must replay before lending")
	}
	l.peerFailures.Clear(l.path)
	stats, err := l.s.Scan(ctx)
	retried := l.checkpoint(t)
	if err != nil || stats["malformed"] != 1 || retried.cursor != src.Size || len(retried.proofBytes) != 159 ||
		retried.proofBytes == before.proofBytes || l.s.Failures.NeedsReplay(l.path) || l.round.Prepare(ctx, ingest.AntigravityProofSession, src).Lender() == nil {
		t.Fatalf("healthy retry: cursor=%d stats=%v err=%v", retried.cursor, stats, err)
	}
	l.turns(t, "2,5,7")
	t.Logf("loan rollback %d -> %d; retry %d, malformed=%d", before.cursor, after.cursor, retried.cursor, stats["malformed"])
}

func TestAntigravityProofUsageSavepointFailure(t *testing.T) {
	for _, mode := range []string{"validation", "sql"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			first := fixture.Planner(1, 11, "")
			l := newUsageProofLog(t, first)
			fixture.Row(t, l.summary, "a", "", "")
			a := fixture.Log(t, l.root, "a", platform.AntigravityPrimaryLog, first)
			l.scan(t)
			before := l.checkpoint(t)
			for _, path := range []string{a, l.path} {
				fixture.Append(t, path, fixture.Planner(3, 13, ""))
			}
			inv, err := l.s.Inventory(ctx)
			if err != nil || len(inv.Entries) != 2 || inv.Entries[1].Path != l.path {
				t.Fatalf("inventory: %v", err)
			}
			prepare := func(i int) *preparedSource {
				t.Helper()
				p, err := l.s.prepareSource(ctx, inv.Entries[i], false, nil)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(p.close)
				return p
			}
			prior, bad := prepare(0), prepare(1)
			if mode == "validation" {
				fixture.Append(t, l.path, fixture.Planner(4, 14, ""))
			} else if _, err := l.s.Store.DB.Exec(`CREATE TRIGGER fail_second AFTER UPDATE OF antigravity_proof ON usage_source_files
				WHEN NEW.session_id='cursor' BEGIN SELECT RAISE(ABORT,'synthetic'); END`); err != nil {
				t.Fatal(err)
			}
			var applied []string
			w := usageWriter{s: l.s, ctx: ctx, failures: l.s.Failures, applied: func(result usagePublication) {
				applied = append(applied, result.entry.Path)
			}}
			defer w.abort()
			if done, err := w.writeReduced(0, prior, true); err != nil || !done || w.tx != nil ||
				!slices.Equal(applied, []string{a}) {
				t.Fatalf("first source did not commit independently: %t %v", done, err)
			}
			if _, err := w.writeReduced(1, bad, false); err == nil || w.tx == nil || !slices.Equal(applied, []string{a}) ||
				!l.s.Failures.CanLendAntigravity(l.path) || (mode == "validation") != errors.Is(err, ingest.ErrSourceChanged) {
				t.Fatalf("failure registered before ending the batch or wrong failure: %v", err)
			}
			if err := w.commit(); err != nil || w.tx != nil || !slices.Equal(applied, []string{a}) || l.checkpoint(t) != before {
				t.Fatalf("earlier source did not commit alone: %v %v", applied, err)
			}
			failed := l.s.Failures.Snapshot(inv.sources())
			if len(failed) != 1 || !failed[l.path].Retry || l.round.Prepare(ctx, ingest.AntigravityProofSession, bad.entry.source()).Lender() != nil {
				t.Fatalf("missing failure after ending the transaction: %+v", failed)
			}
			l.turns(t, "2,2,4")
		})
	}
}

func TestAntigravityProofUsageRoundCache(t *testing.T) {
	l := newUsageProofLog(t, fixture.Planner(1, 11, ""))
	ctx := t.Context()
	entry := inventoryEntry(l.source(t))
	if err := l.s.scanSources(ctx, []InventoryEntry{entry}, ingest.NewFailureCache(nil), func(InventoryEntry) bool { return false }, func(map[string]int) { t.Fatal("wrong cache published") }); !errors.Is(err, store.ErrAntigravityProofUnavailable) {
		t.Fatalf("accepted independent batch cache: %v", err)
	}
	l.s.Failures = nil
	if _, err := l.s.Scan(ctx); !errors.Is(err, store.ErrAntigravityProofUnavailable) {
		t.Fatalf("silently loaded another cache: %v", err)
	}
	if _, err := l.s.scanFileMode(ctx, entry, false); !errors.Is(err, store.ErrAntigravityProofUnavailable) {
		t.Fatalf("direct write without dual-round cache: %v", err)
	}
	l.turns(t, "")
}

// A source the other domain still holds is waited for with nothing held, and
// then prepared again, so the loan it needs is read.
func TestAntigravityProofUsageAwaitsHolder(t *testing.T) {
	a, b, c := fixture.Planner(1, 11, ""), fixture.Planner(4, 14, ""), fixture.Planner(6, 16, "")
	l := newUsageProofLog(t, a)
	l.scan(t)
	l.publishPeer(t)
	l.rewrite(t, b)
	l.publishPeer(t)
	fixture.Append(t, l.path, "torn\n"+c)
	holder, err := l.round.Begin(t.Context(), ingest.AntigravityProofSession, l.peer.DB, func(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
		tx, err := db.BeginTx(ctx, nil)
		return tx, func() {}, err
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Rollback() })
	if err = holder.Mark(l.path); err != nil {
		t.Fatal(err)
	}
	original := awaitProof
	t.Cleanup(func() { awaitProof = original })
	waits := 0
	awaitProof = func(_ *store.AntigravityProofRound, _ context.Context, path string) bool {
		waits++
		if path != l.path {
			t.Errorf("waited for %q", path)
		}
		if err := holder.Rollback(); err != nil {
			t.Error(err)
		}
		return true
	}
	stats, err := l.s.Scan(t.Context())
	if err != nil || stats["malformed"] != 1 || waits != 1 {
		t.Fatalf("waited %d times: %v %v", waits, stats, err)
	}
	l.turns(t, "2,5,7")
}

// A batch whose connection proves nothing refuses Antigravity sources one by
// one, leaves their rows, and writes and removes everything else.
func TestAntigravityProofUsageUnverifiedBatch(t *testing.T) {
	l := newUsageProofLog(t, fixture.Planner(1, 11, ""))
	l.scan(t)
	before, raw := l.checkpoint(t), l.raw(t)
	codex := filepath.Join(l.s.Home, ".codex", "sessions", "plain.jsonl")
	if err := os.MkdirAll(filepath.Dir(codex), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codex, []byte(`{"type":"session_meta","payload":{"session_id":"plain"}}`+"\n"+
		`{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5.4"}}`+"\n"+
		`{"type":"event_msg","timestamp":"2026-07-20T00:00:01Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":10,"output_tokens":1},"total_token_usage":{"input_tokens":10,"output_tokens":1}}}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fixture.Row(t, l.summary, "unreadable", "", "")
	unreadable := fixture.Log(t, l.root, "unreadable", platform.AntigravityPrimaryLog, "not a transcript\n")
	fixture.Append(t, l.path, fixture.Planner(2, 12, ""))
	count := func(query string) (n int) {
		t.Helper()
		if err := l.s.Store.DB.QueryRow(query).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	const events = "SELECT count(*) FROM usage_events WHERE client="
	original := unverifiedBatch
	t.Cleanup(func() { unverifiedBatch = original })
	unverified := func(*store.AntigravityPublication) bool { return true }
	unverifiedBatch = unverified
	native := count(events + "'antigravity'")
	_, err := l.s.Scan(t.Context())
	if !errors.Is(err, store.ErrAntigravityProofUnavailable) {
		t.Fatalf("unverified batch: %v", err)
	}
	want := []ingest.SourceIssue{
		{Path: "transcript.jsonl", Category: "transcript", Reason: "source_proof_unverifiable"},
		{Path: "transcript.jsonl", Category: "transcript", Reason: "source_unreadable"},
	}
	if issues := ingest.SourceIssues(err, l.s.Home); !slices.Equal(issues, want) {
		t.Fatalf("source issues = %+v, want %+v", issues, want)
	}
	if count(events+"'codex'") != 1 || count(events+"'antigravity'") != native || l.checkpoint(t) != before || !bytes.Equal(l.raw(t), raw) {
		t.Fatal("refused source changed, or the unrelated one was lost")
	}
	if _, err = l.summary.Exec("DELETE FROM conversation_summaries WHERE conversation_id='unreadable'"); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(unreadable); err != nil {
		t.Fatal(err)
	}
	unverifiedBatch = original
	l.scan(t)
	if count(events+"'antigravity'") != native+1 {
		t.Fatal("refused source was not read again")
	}

	if _, err = l.summary.Exec("DELETE FROM conversation_summaries"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{l.path, codex} {
		if err = os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	retired := func(path string) bool {
		return count("SELECT count(*) FROM usage_source_files WHERE changed_at=-2 AND path='"+path+"'") == 1
	}
	unverifiedBatch = unverified
	l.scan(t)
	untouched := count("SELECT count(*) FROM usage_source_files WHERE changed_at>=0 AND path='"+l.path+"'") == 1
	if !untouched || !retired(codex) || l.raw(t) == nil {
		t.Fatalf("unverified removal: native untouched=%v codex=%v", untouched, retired(codex))
	}
	// An interrupted round left the native row pending: finishing it on an
	// unverified batch leaves it pending.
	if _, err = l.s.Store.DB.Exec("UPDATE usage_source_files SET changed_at=-1 WHERE path=?", l.path); err != nil {
		t.Fatal(err)
	}
	if err = l.s.finishMissingSources(t.Context(), Inventory{}); err != nil {
		t.Fatal(err)
	}
	if count("SELECT count(*) FROM usage_source_files WHERE changed_at=-1 AND path='"+l.path+"'") != 1 || l.raw(t) == nil {
		t.Fatal("pending native row retired on an unverified batch")
	}
	unverifiedBatch = original
	l.scan(t)
	if !retired(l.path) || l.raw(t) != nil {
		t.Fatal("native source was not retired once its batch is proven")
	}
}

// Revoking a held proof writes a proof row, so it waits for a proven batch.
func TestAntigravityProofUsageUnverifiedRevocation(t *testing.T) {
	l := newUsageProofLog(t, fixture.Planner(1, 11, ""))
	l.scan(t)
	held := &ingest.SourceReadError{Client: ingest.Antigravity, Path: l.path, Remembered: true, Err: ingest.ErrSourceChanged}
	original := unverifiedBatch
	t.Cleanup(func() { unverifiedBatch = original })
	unverifiedBatch = func(*store.AntigravityPublication) bool { return true }
	if err := l.s.revokeHeldProofs(t.Context(), held); err != nil || l.raw(t) == nil {
		t.Fatalf("revoked on an unverified batch: %v", err)
	}
	unverifiedBatch = original
	if err := l.s.revokeHeldProofs(t.Context(), held); err != nil || l.raw(t) != nil {
		t.Fatalf("held proof kept: %v", err)
	}
}

func TestAntigravityProofUsageUnverifiedRemovalFromOtherHome(t *testing.T) {
	l := newUsageProofLog(t, fixture.Planner(1, 11, ""))
	l.scan(t)
	l.turns(t, "2")
	before, raw := l.checkpoint(t), l.raw(t)
	if err := os.Remove(l.path); err != nil {
		t.Fatal(err)
	}
	l.s.Home = t.TempDir()
	if ingest.SourceClient(l.s.Home, l.path) != "" {
		t.Fatal("fixture path must be outside the current home")
	}
	original := unverifiedBatch
	t.Cleanup(func() { unverifiedBatch = original })
	unverifiedBatch = func(*store.AntigravityPublication) bool { return true }
	l.scan(t)
	if l.checkpoint(t) != before || !bytes.Equal(l.raw(t), raw) {
		t.Fatal("unverified removal changed a native checkpoint from another home")
	}
	l.turns(t, "2")
}

func TestAntigravityProofUsageUnverifiedReclassifiedSource(t *testing.T) {
	for _, scenario := range []string{"initial reservation", "stale checkpoint", "shared batch"} {
		t.Run(scenario, func(t *testing.T) {
			home := physicalTempDir(t)
			oldHome := filepath.Join(home, ".codex", "sessions", "previous-home")
			if err := os.MkdirAll(oldHome, 0o700); err != nil {
				t.Fatal(err)
			}
			l := newUsageProofLogInHome(t, fixture.Planner(1, 11, ""), oldHome)
			l.scan(t)
			before, raw := l.checkpoint(t), l.raw(t)
			if err := os.WriteFile(l.path, []byte(`{"type":"session_meta","payload":{"session_id":"plain"}}`+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			l.s.Home = home
			ordinary := churnSources[1]
			ordinaryPath := ordinary.path(home, 0)
			wantSources := 1
			if scenario == "shared batch" {
				writeSource(t, ordinaryPath, ordinary.lines(0, 1)...)
				wantSources++
			}
			sources, err := l.s.Inventory(t.Context())
			if err != nil || len(sources.Entries) != wantSources || sources.Entries[wantSources-1].Client != "codex" ||
				sources.Entries[wantSources-1].Path != l.path {
				t.Fatalf("existing Antigravity path not rediscovered as Codex: %v", err)
			}
			original := unverifiedBatch
			restore := func() {
				unverifiedBatch = original
				l.s.afterSourceReduced, l.s.Open = nil, nil
			}
			t.Cleanup(restore)
			if scenario == "stale checkpoint" {
				changed, preparingAgain := false, false
				l.s.afterSourceReduced = func(path string) {
					if path != l.path {
						return
					}
					if _, err := l.s.Store.DB.Exec("UPDATE usage_source_files SET modified_at=modified_at+1 WHERE path=?", path); err != nil {
						t.Errorf("change the prepared checkpoint: %v", err)
						return
					}
					// The artificial checkpoint change is part of the committed baseline.
					before.modified++
					changed = true
				}
				l.s.Open = func(path string) (SourceFile, error) {
					if path == l.path && changed {
						preparingAgain = true
					}
					return os.Open(path)
				}
				unverifiedBatch = func(*store.AntigravityPublication) bool { return preparingAgain }
			} else {
				unverifiedBatch = func(*store.AntigravityPublication) bool { return true }
			}
			if scenario == "shared batch" {
				if sources.Entries[0].Path != ordinaryPath {
					t.Fatal("ordinary source must precede the reclassified source")
				}
				ctx := t.Context()
				first, prepareErr := l.s.prepareSource(ctx, sources.Entries[0], false, nil)
				if prepareErr != nil {
					t.Fatal(prepareErr)
				}
				defer first.close()
				second, prepareErr := l.s.prepareSource(ctx, sources.Entries[1], false, nil)
				if prepareErr != nil {
					t.Fatal(prepareErr)
				}
				defer second.close()
				w := usageWriter{s: l.s, ctx: ctx, failures: l.s.Failures}
				defer w.abort()
				if err := w.begin(); err != nil {
					t.Fatal(err)
				}
				batch := w.guard
				unverifiedBatch = func(publication *store.AntigravityPublication) bool {
					if publication == nil || publication != batch {
						t.Error("sources did not use the same publication")
					}
					return true
				}
				// Keep the ordinary write inside the batching window.
				w.started = w.started.Add(time.Hour)
				if done, err := w.writeReduced(0, first, true); err != nil || done || len(w.pending) != 1 {
					t.Fatalf("ordinary source was not staged: done=%t pending=%d err=%v", done, len(w.pending), err)
				}
				_, err = w.writeReduced(1, second, true)
				if commitErr := w.commit(); commitErr != nil {
					t.Fatal(commitErr)
				}
				var events int
				if err := l.s.Store.DB.QueryRowContext(ctx, "SELECT count(*) FROM usage_events WHERE source_path=?", ordinaryPath).Scan(&events); err != nil || events != 1 {
					t.Errorf("ordinary source in the rejected source's batch did not commit: %d events, err=%v", events, err)
				}
			} else {
				_, err = l.s.Scan(t.Context())
			}
			if issues := ingest.SourceIssues(err, home); len(issues) != 1 || issues[0].Reason != ingest.ReasonSourceProofUnverifiable || !ingest.NeedsRetry(err) {
				t.Errorf("unverified reclassified source was not refused: %v", err)
			}
			if l.checkpoint(t) != before || !bytes.Equal(l.raw(t), raw) {
				t.Fatal("unverified reclassified source changed its usage checkpoint or proof")
			}
			var nativeEvents, turn int
			if err := l.s.Store.DB.QueryRow("SELECT count(*), coalesce(max(turn_index),0) FROM usage_events WHERE source_path=?", l.path).
				Scan(&nativeEvents, &turn); err != nil || nativeEvents != 1 || turn != 2 {
				t.Errorf("unverified reclassified source changed its usage events: count=%d turn=%d err=%v", nativeEvents, turn, err)
			}
			restore()
			l.scan(t)
			if current := l.checkpoint(t); ingest.IsAntigravitySourceIdentity(current.identity) || l.raw(t) != nil {
				t.Fatalf("verified retry did not replace the native checkpoint: %s", current.identity)
			}
		})
	}
}

func TestAntigravityProofUsageLargeNativeFirstPublication(t *testing.T) {
	var log bytes.Buffer
	for i := range writeTxRows + 1 {
		log.WriteString(fixture.Planner(i+1, i+10, ""))
	}
	l := newUsageProofLog(t, log.String())
	inventory, err := l.s.Inventory(t.Context())
	if err != nil || len(inventory.Entries) != 1 {
		t.Fatalf("large native source not discovered: %v", err)
	}
	original := unverifiedBatch
	t.Cleanup(func() { unverifiedBatch = original })
	var first *store.AntigravityPublication
	unverifiedBatch = func(guard *store.AntigravityPublication) bool {
		if first == nil {
			first = guard
		}
		return guard != first
	}
	stats, err := l.s.scanFileMode(t.Context(), inventory.Entries[0], false)
	if err != nil || stats["imported"] != writeTxRows+1 || first == nil {
		t.Fatalf("large native first publication: stats=%v err=%v", stats, err)
	}
	if count := countUsageEvents(t, l.s.Store); count != writeTxRows+1 {
		t.Fatalf("large native publication committed %d events", count)
	}
	if len(l.raw(t)) == 0 {
		t.Fatal("large native publication did not commit its proof")
	}
}
