package usage

import (
	"database/sql"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// Inputs are normal rollout files. Reuse the proof reader on each capture.
// The fixture supplies the round's verified/missing/replaced paths, which
// will come from the scan coordinator when the new writer is wired in.
type ledgerSwapFixture struct {
	s       *Service
	digest  string
	sources map[string]*proofRollout
	missing map[string]bool
}

func newLedgerSwapFixture(t *testing.T) *ledgerSwapFixture {
	t.Helper()
	s := codexTreeService(t)
	s.ClientProcesses = func(string) ([]int, error) { return nil, nil }
	at, err := time.Parse(time.RFC3339, treeAt)
	if err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return at }
	return &ledgerSwapFixture{s: s, digest: codexDigest("response"), sources: map[string]*proofRollout{}, missing: map[string]bool{}}
}

func (f *ledgerSwapFixture) start(t *testing.T, id int, provider, multiplier string) int64 {
	t.Helper()
	identityExec(t, f.s, `INSERT INTO providers(id,name,endpoint,credential_ref,multiplier,created_at,updated_at)
VALUES(?,?,'https://fixture.invalid','ref',?,?,?)`, id, provider, multiplier, treeAt, treeAt)
	identityExec(t, f.s, `INSERT INTO provider_selections(provider_id,client,provider_name_snapshot,endpoint_snapshot,multiplier_snapshot,selected_at)
VALUES(?,'codex',?,'https://fixture.invalid',?,?)`, id, provider, multiplier, f.s.now().Add(time.Duration(id-10)*time.Second).Format(time.RFC3339))
	run, at, err := f.s.StartRun(t.Context(), "codex", os.Getpid())
	if err != nil || !at.Equal(f.s.now()) {
		t.Fatalf("StartRun: %v %v", at, err)
	}
	return run
}

func (f *ledgerSwapFixture) end(t *testing.T, run int64) {
	t.Helper()
	if err := f.s.EndRun(t.Context(), run, "codex", f.s.now()); err != nil {
		t.Fatal(err)
	}
}

func (f *ledgerSwapFixture) write(t *testing.T, name string, lines ...string) string {
	t.Helper()
	path := treePath(f.s, name)
	writeSource(t, path, lines...)
	delete(f.missing, path)
	p := &proofRollout{path: path, generation: newCodexGeneration()}
	p.read(t)
	f.sources[path] = p
	return path
}

func (f *ledgerSwapFixture) request(t *testing.T, name, turn string, n int64) string {
	t.Helper()
	return f.write(t, name, treeMeta(t, treeParent, treeParent, nil), treeGuardian(t, "response", turn, "gpt-5.4", n))
}

func (f *ledgerSwapFixture) remove(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	f.missing[path] = true
}

func (f *ledgerSwapFixture) begin(t *testing.T) *sql.Tx {
	t.Helper()
	tx, err := f.s.Store.DB.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	return tx
}

func (f *ledgerSwapFixture) load(t *testing.T, tx *sql.Tx) *codexLedgerSwap {
	t.Helper()
	sw, err := loadCodexLedgerSwap(t.Context(), tx, f.digest, func(c codexResponseCandidate) codexEvidenceOrigin {
		p := f.sources[c.Source]
		origin := codexEvidenceOrigin{Generation: p.generation}
		for _, m := range p.members[f.digest] {
			if m.Candidate.Offset == c.Offset && reflect.DeepEqual(m.Candidate, c) {
				origin.Original, origin.Boundary = true, m.Boundary
				break
			}
		}
		return origin
	})
	if err != nil {
		t.Fatal(err)
	}
	return sw
}

// Each fixture capture is complete. Revoke replaced members, never mint
// another copy of a surviving endpoint when replaying the same observation.
func (f *ledgerSwapFixture) settle(t *testing.T, sw *codexLedgerSwap, mode codexSettlementMode) codexSettlement {
	t.Helper()
	in := settlementInput(codexSettlement{})
	in.Mode, in.Before, in.Snapshot = mode, sw.Before, sw.Snapshot
	prior := map[string]bool{}
	for _, g := range in.Snapshot.Groups {
		for _, m := range g.Members {
			prior[m.ID] = true
		}
	}
	for _, m := range in.Snapshot.Unassigned {
		prior[m.ID] = true
	}
	for path, source := range f.sources {
		for _, m := range source.members[f.digest] {
			if !prior[m.ID] {
				in.Added = append(in.Added, m)
			}
			delete(prior, m.ID)
			in.State[m.ID] = codexVerified
			if f.missing[path] {
				in.State[m.ID] = codexMissing
			}
		}
	}
	in.Snapshot.Revoked = slices.Clone(in.Snapshot.Revoked)
	for id := range prior {
		in.Snapshot.Revoked = append(in.Snapshot.Revoked, id)
	}
	return settlementRun(t, in)
}

func (f *ledgerSwapFixture) publish(t *testing.T, mode codexSettlementMode, rewritten ...string) codexLedgerChanges {
	t.Helper()
	tx := f.begin(t)
	for _, path := range rewritten {
		if err := revokeCodexSourceRuns(t.Context(), tx, path); err != nil {
			t.Fatal(err)
		}
	}
	sw := f.load(t, tx)
	changes, err := sw.apply(t.Context(), f.settle(t, sw, mode))
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return changes
}

func (f *ledgerSwapFixture) checkGroups(t *testing.T, groups, votes int, pending bool) {
	t.Helper()
	tx := f.begin(t)
	defer tx.Rollback()
	sw := f.load(t, tx)
	snapshot := sw.Snapshot
	if snapshot.Incomplete || len(snapshot.Groups) != groups || len(snapshot.Unassigned) != 0 ||
		settlementVotes(codexSettlement{Groups: snapshot.Groups}, codexGuardianVote, codexConfirmed) != votes {
		t.Fatalf("incomplete=%t, groups=%d, unassigned=%d, want %d groups and %d votes", snapshot.Incomplete, len(snapshot.Groups), len(snapshot.Unassigned), groups, votes)
	}
	for _, group := range snapshot.Groups {
		if group.Pending != pending || group.Closed == pending {
			t.Fatalf("unexpected group state for %v: pending=%t closed=%t", group.Keys, group.Pending, group.Closed)
		}
	}
}

func ledgerSwapSnapshot(t *testing.T, tx *sql.Tx) string {
	t.Helper()
	var state string
	err := tx.QueryRow(`SELECT json_array(
 (SELECT json_group_array(json_array(event_key,session_id,event_id,event_at,model,source_path,source_offset,input_tokens,run_id) ORDER BY event_key) FROM usage_events),
 (SELECT json_group_array(json_array(event_key,facts_json) ORDER BY event_key) FROM usage_request_facts),
 (SELECT json_group_array(json_array(event_key,run_id) ORDER BY event_key) FROM usage_run_bindings),
 (SELECT json_group_array(json_array(run_id,path,start_offset,end_offset,start_hash,end_hash) ORDER BY run_id,path) FROM usage_run_sources),
 (SELECT json_group_array(json_array(client,session_id,first_at,last_at,started_at) ORDER BY client,session_id) FROM usage_sessions))`).Scan(&state)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func TestGuardianLedgerSwapAtomicity(t *testing.T) {
	f := newLedgerSwapFixture(t)
	run := f.start(t, 1, "first", "2")
	f.write(t, "child", guardianChildLines(t, treeChild, treeParent, "response", "origin", 200)...)
	scanFacts(t, f.s)
	f.end(t, run)
	f.publish(t, codexFinalObservation)
	f.request(t, "request", "origin", 200)
	key := codexLedgerKey(f.digest, codexGuardian, treeParent)

	// A pinned WAL reader keeps its old snapshot across the writer's commit.
	f.s.Store.DB.SetMaxOpenConns(2)
	reader := f.begin(t)
	defer reader.Rollback()
	before := ledgerSwapSnapshot(t, reader)
	tx := f.begin(t)
	sw := f.load(t, tx)
	result := f.settle(t, sw, codexFinalObservation)
	if len(result.Events) != 1 || result.Events[0].Key != key || result.Previous[key] != codexLedgerKey(f.digest, codexExecution, treeChild) {
		t.Fatal("fixture did not require a key migration")
	}

	// Contract rejection only: the real settlement never emits a duplicate.
	changes := func() int {
		t.Helper()
		var n int
		if err := tx.QueryRow("SELECT total_changes()").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	n := changes()
	duplicate := result
	duplicate.Events = append(slices.Clone(result.Events), result.Events[0])
	if _, err := sw.apply(t.Context(), duplicate); !errors.Is(err, errCodexEvidence) || changes() != n {
		t.Fatalf("duplicate target was not rejected before writing: %v", err)
	}

	// The contract calls for a SQL failure between withdrawal and rebinding.
	// A connection-local trigger observes that precise boundary, then aborts.
	if _, err := tx.Exec(`CREATE TEMP TRIGGER reject_rebind BEFORE INSERT ON usage_run_bindings
WHEN NOT EXISTS (SELECT 1 FROM usage_events WHERE event_key GLOB 'codex:response:*:execution:*')
 AND EXISTS (SELECT 1 FROM usage_request_facts WHERE event_key=NEW.event_key)
BEGIN SELECT RAISE(ABORT,'test interrupted rebind'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := sw.apply(t.Context(), result); err == nil || !strings.Contains(err.Error(), "test interrupted rebind") {
		t.Fatalf("expected interrupted rebind, got %v", err)
	}
	if ledgerSwapSnapshot(t, tx) != before || ledgerSwapSnapshot(t, reader) != before {
		t.Fatal("partial replacement survived a failed rebind")
	}
	if _, err := tx.Exec("DROP TRIGGER reject_rebind"); err != nil {
		t.Fatal(err)
	}
	delta, err := sw.apply(t.Context(), result)
	if err != nil || delta.Imported != 1 || delta.Updated != 0 {
		t.Fatalf("retry: %+v %v", delta, err)
	}
	after := ledgerSwapSnapshot(t, tx)
	if after == before || ledgerSwapSnapshot(t, reader) != before {
		t.Fatal("reader saw uncommitted replacement")
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if ledgerSwapSnapshot(t, reader) != before {
		t.Fatal("commit changed a pinned read")
	}
	if err := reader.Rollback(); err != nil {
		t.Fatal(err)
	}
	next := f.begin(t)
	if ledgerSwapSnapshot(t, next) != after {
		t.Fatal("new reader did not see the complete replacement")
	}
	if err := next.Rollback(); err != nil {
		t.Fatal(err)
	}
	f.checkGroups(t, 1, 1, false)
	if identityCount(t, f.s, "SELECT COUNT(*) FROM usage_run_bindings WHERE event_key=? AND run_id=?", key, run) != 1 ||
		identityCount(t, f.s, "SELECT COUNT(*) FROM usage_run_bindings") != 1 ||
		identityCount(t, f.s, "SELECT COUNT(*) FROM usage_request_facts") != 1 {
		t.Fatal("key migration failed to replace dependencies exactly once")
	}
}

// Check the route through the normal pricing reader as well as the two
// physical run fields. Independent callers can share a response digest.
func (f *ledgerSwapFixture) checkRun(t *testing.T, key, path string, input, run, fallback int64, provider, multiplier string) InvocationPricing {
	t.Helper()
	var gotRun, gotFallback int64
	err := f.s.Store.DB.QueryRow(`SELECT COALESCE(b.run_id,0), COALESCE(e.run_id,0)
FROM usage_events e LEFT JOIN usage_run_bindings b USING(event_key)
WHERE e.event_key=? AND e.source_path=? AND e.input_tokens=?`, key, path, input).Scan(&gotRun, &gotFallback)
	if err != nil || gotRun != run || gotFallback != fallback {
		t.Fatalf("%s: binding/fallback %d/%d, want %d/%d at %s with %d: %v", key, gotRun, gotFallback, run, fallback, path, input, err)
	}
	if run != 0 && identityCount(t, f.s, `SELECT COUNT(*) FROM usage_events e
JOIN usage_run_sources s ON s.path=e.source_path AND s.run_id=?
WHERE e.event_key=? AND s.start_offset<=e.source_offset AND e.source_offset<s.end_offset`, run, key) != 1 {
		t.Fatalf("%s: no surviving range for run %d", key, run)
	}
	read, err := f.s.openPricingRead(t.Context(), f.s.now())
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	var got InvocationPricing
	err = read.visit(t.Context(), InvocationPricingFilter{Client: "codex"}, func(event storedEvent, at time.Time) error {
		if event.Key != key {
			return nil
		}
		route, price, err := read.priceDetailed(event, at)
		if err != nil {
			return err
		}
		if provider != "" && (route.provider != provider || route.multiplier != multiplier || route.reason != attributionReasonExactRun) {
			t.Fatalf("%s: route %+v, want %s x%s", key, route, provider, multiplier)
		}
		if provider == "" && route.reason == attributionReasonExactRun {
			t.Fatalf("%s: borrowed exact run %+v", key, route)
		}
		if event.Facts.codexResponse.Scope != codexExecution && !reflect.DeepEqual(route, unattributedPricingRoute()) {
			t.Fatalf("%s: non-execution borrowed route %+v", key, route)
		}
		got = price
		return nil
	})
	if err != nil || got.EventKey != key || got.APIEquivalent.Amount == nil {
		t.Fatalf("%s: no priced invocation: %+v %v", key, got, err)
	}
	return got
}

func (f *ledgerSwapFixture) checkSessions(t *testing.T, sessions ...string) {
	t.Helper()
	if n := identityCount(t, f.s, "SELECT COUNT(*) FROM usage_sessions WHERE client='codex'"); n != len(sessions) {
		t.Fatalf("%d sessions, want %v", n, sessions)
	}
	for _, id := range sessions {
		if identityCount(t, f.s, "SELECT COUNT(*) FROM usage_sessions WHERE client='codex' AND session_id=? AND first_at=? AND last_at=?", id, treeAt, treeAt) != 1 {
			t.Fatalf("missing or stale span for %s", id)
		}
	}
}

func TestGuardianRunBindingMigration(t *testing.T) {
	digest := codexDigest("response")
	execution := codexLedgerKey(digest, codexExecution, treeChild)
	own := codexLedgerKey(digest, codexExecution, treeOther)
	short := codexLedgerKey(digest, codexGuardian, treeParent)
	t.Run("StartRun EndRun and independent execution", func(t *testing.T) {
		f := newLedgerSwapFixture(t)
		first := f.start(t, 1, "first", "2")
		b := f.write(t, "child", guardianChildLines(t, treeChild, treeParent, "response", "origin", 100)...)
		scanFacts(t, f.s)
		f.end(t, first)
		second := f.start(t, 2, "second", "3")
		c := f.write(t, "independent", treeMeta(t, treeOther, treeOther, nil),
			treeUsage(t, treeOther, treeOther, "own", "own", "response", "gpt-5.4", treeTokens(42, 1, 1), nil))
		scanFacts(t, f.s)
		f.end(t, second)
		offset := identityCount(t, f.s, "SELECT source_offset FROM usage_events WHERE event_key=?", execution)
		old := f.checkRun(t, execution, b, 100, first, 0, "first", "2")
		independent := f.checkRun(t, own, c, 42, second, 0, "second", "3")
		stable := func() {
			t.Helper()
			if got := f.checkRun(t, own, c, 42, second, 0, "second", "3"); !reflect.DeepEqual(got, independent) {
				t.Fatal("independent price changed")
			}
			f.checkSessions(t, treeChild, treeOther)
		}
		f.publish(t, codexFinalObservation)
		g := f.request(t, "requester", "origin", 100)
		f.publish(t, codexSourceObservation)
		f.checkGroups(t, 2, 0, true)
		f.publish(t, codexFinalObservation)
		old.EventKey = short
		if got := f.checkRun(t, short, b, 100, first, 0, "first", "2"); !reflect.DeepEqual(got, old) {
			t.Fatal("key change altered pricing")
		}
		f.remove(t, g)
		f.publish(t, codexFinalObservation)
		f.checkGroups(t, 2, 1, false)
		// Re-read the actual unchanged file from byte zero with its verified generation.
		replay := &proofRollout{path: b, generation: f.sources[b].generation}
		replay.read(t)
		f.sources[b] = replay
		if delta := f.publish(t, codexFinalObservation); delta.Imported != 0 || delta.Updated != 0 {
			t.Fatalf("unchanged rebuild rewrote rows: %+v", delta)
		}
		f.checkRun(t, short, b, 100, first, 0, "first", "2")
		stable()

		// A real replacement of the requester restores the execution key.
		f.write(t, "requester", treeMeta(t, treeParent, treeParent, nil))
		f.publish(t, codexFinalObservation, g)
		f.checkRun(t, execution, b, 100, first, 0, "first", "2")
		newRun := f.start(t, 3, "replacement", "4")
		f.write(t, "child", guardianChildLines(t, treeChild, treeParent, "response", "origin", 200)...)
		f.publish(t, codexSourceObservation, b)
		if identityCount(t, f.s, "SELECT COUNT(*) FROM usage_run_sources WHERE path=?", b) != 0 ||
			identityCount(t, f.s, "SELECT source_offset FROM usage_events WHERE event_key=?", execution) != offset {
			t.Fatal("same-position rewrite retained an old range or changed position")
		}
		f.checkRun(t, execution, b, 200, 0, 0, "", "")
		stable()
		// Let the current production scanner advance its own checkpoint
		// before ending the new run. No new scan integration is assumed here.
		scanFacts(t, f.s)
		f.end(t, newRun)
		f.publish(t, codexFinalObservation)
		f.checkRun(t, execution, b, 200, newRun, 0, "replacement", "4")
		stable()
	})

	t.Run("late requester has no execution channel", func(t *testing.T) {
		f := newLedgerSwapFixture(t)
		run := f.start(t, 1, "first", "2")
		b := f.write(t, "child", guardianChildLines(t, treeChild, treeParent, "response", "origin", 100)...)
		scanFacts(t, f.s)
		f.end(t, run)
		f.publish(t, codexFinalObservation)
		f.remove(t, b)
		f.publish(t, codexFinalObservation)
		f.checkRun(t, execution, b, 100, run, 0, "first", "2")
		g := f.request(t, "requester", "origin", 100)
		f.publish(t, codexFinalObservation)
		f.checkRun(t, short, g, 100, 0, 0, "", "")
		f.checkSessions(t)
		f.checkGroups(t, 1, 0, false)
		if rows := treeLedger(t, f.s); len(rows) != 1 || rows[0].scope != codexGuardian || rows[0].warning != "" ||
			identityCount(t, f.s, "SELECT COUNT(*) FROM usage_run_sources WHERE path=? AND run_id=?", b, run) != 1 {
			t.Fatalf("late transfer lost the original range or changed the subtotal: %+v", rows)
		}
	})

	t.Run("recovered history predates StartRun", func(t *testing.T) {
		// Same recovery path as TestRolloutRunDoesNotBindRecoveredHistory:
		// a file first discovered in the run contains an older event.
		f := newLedgerSwapFixture(t)
		start := f.s.now().Add(time.Second)
		f.s.Now = func() time.Time { return start }
		run := f.start(t, 1, "first", "2")
		b := f.write(t, "recovered", guardianChildLines(t, treeChild, treeParent, "response", "origin", 100)...)
		scanFacts(t, f.s)
		f.end(t, run)
		if identityCount(t, f.s, "SELECT COUNT(*) FROM usage_run_sources WHERE path=? AND run_id=? AND start_hash='' AND end_offset>0", b, run) != 1 {
			t.Fatal("expected a newly discovered range")
		}
		f.checkRun(t, execution, b, 100, 0, 0, "", "")
		f.request(t, "requester", "origin", 100)
		f.publish(t, codexFinalObservation)
		f.checkRun(t, short, b, 100, 0, 0, "", "")
	})

	t.Run("unplaced then new execution from its own range", func(t *testing.T) {
		f := newLedgerSwapFixture(t)
		first := f.start(t, 1, "first", "2")
		b := f.write(t, "child", guardianChildLines(t, treeChild, treeParent, "response", "origin", 200)...)
		scanFacts(t, f.s)
		f.end(t, first)
		second := f.start(t, 2, "second", "3")
		c := f.write(t, "other", guardianChildLines(t, treeOther, treeParent, "response", "origin", 200)...)
		scanFacts(t, f.s)
		f.end(t, second)
		f.publish(t, codexFinalObservation)
		f.checkRun(t, execution, b, 200, first, 0, "first", "2")
		f.checkRun(t, own, c, 200, second, 0, "second", "3")
		g := f.request(t, "requester", "origin", 200)
		f.publish(t, codexFinalObservation)
		f.checkRun(t, short, g, 200, 0, 0, "", "")
		f.checkSessions(t)
		if rows := treeLedger(t, f.s); len(rows) != 1 || rows[0].scope != "unplaced" || rows[0].warning != codexResponseConflict {
			t.Fatalf("ambiguous location: %+v", rows)
		}
		f.write(t, "child", treeMeta(t, treeChild, treeParent, nil))
		f.publish(t, codexFinalObservation, b)
		f.checkRun(t, short, c, 200, second, 0, "second", "3")
		f.checkSessions(t, treeOther)
	})

	t.Run("pending execution with separately injected fallback", func(t *testing.T) {
		f := newLedgerSwapFixture(t)
		run := f.start(t, 1, "first", "2")
		b := f.write(t, "child", guardianChildLines(t, treeChild, treeParent, "response", "origin", 100)...)
		legacyFixture(t, f.s)
		f.end(t, run)
		identityExec(t, f.s, "UPDATE usage_events SET run_id=? WHERE event_key=?", run, execution)
		// Start at the real pre-evidence writer with its source still
		// available for verification. Only the fallback is constructed.
		f.publish(t, codexFinalObservation)
		f.checkRun(t, execution, b, 100, run, run, "first", "2")

		// B100, B200 and G100 are the existing same-execution dispute.
		// Publish the append before the requester's observation is complete.
		appendSource(t, b, treeUsage(t, treeChild, treeParent, "execution-turn", "origin", "response", "gpt-5.4", treeTokens(200, 10, 10), nil))
		f.sources[b].read(t)
		f.publish(t, codexSourceObservation)
		unmeasured := func() {
			t.Helper()
			rows := treeLedger(t, f.s)
			if len(rows) != 1 || rows[0].measured || rows[0].input != 0 || rows[0].warning != codexResponseConflict ||
				identityCount(t, f.s, "SELECT COUNT(*) FROM usage_run_bindings") != 0 {
				t.Fatalf("dispute counted or bound: %+v", rows)
			}
			f.checkSessions(t)
			// This swap fixture supplies members outside a source transaction.
			// Its cursor still describes the prefix before the append, so check
			// the transaction's physical invocation set here. The integrated
			// lifecycle covers pricing after the actual checkpoint commits.
			read, err := f.s.openPricingRead(t.Context(), f.s.now())
			if err != nil {
				t.Fatal(err)
			}
			defer read.tx.Rollback()
			got, err := read.events(t.Context(), "codex", "")
			if err != nil || len(got) != 0 {
				t.Fatalf("dispute charged: %+v %v", got, err)
			}
		}
		unmeasured()
		g := f.request(t, "requester", "origin", 100)
		f.publish(t, codexSourceObservation)
		unmeasured()
		f.publish(t, codexFinalObservation)
		f.checkRun(t, short, b, 100, run, run, "first", "2")
		f.checkSessions(t, treeChild)
		f.write(t, "requester", treeMeta(t, treeParent, treeParent, nil))
		f.publish(t, codexFinalObservation, g)
		unmeasured()
		if identityCount(t, f.s, "SELECT COUNT(*) FROM usage_events WHERE run_id IS NOT NULL") != 0 {
			t.Fatal("settled conflict kept a provisional fallback")
		}
		f.write(t, "child", treeMeta(t, treeChild, treeParent, nil))
		f.publish(t, codexFinalObservation, b)
		if identityCount(t, f.s, "SELECT (SELECT COUNT(*) FROM usage_events)+(SELECT COUNT(*) FROM usage_request_facts)+(SELECT COUNT(*) FROM usage_run_bindings)") != 0 {
			t.Fatal("last revoked source left an event or dependent row")
		}
	})

	// The shared response ID across two parent turns is exclusively the
	// architecture's key-allocation contract. Non-NULL event fallbacks
	// below are a separate, explicit control, never attributed to EndRun.
	t.Run("two parent turns contract with injected fallbacks", func(t *testing.T) {
		f := newLedgerSwapFixture(t)
		first := f.start(t, 1, "first", "2")
		b := f.write(t, "child", guardianChildLines(t, treeChild, treeParent, "response", "t1", 200)...)
		scanFacts(t, f.s)
		f.end(t, first)
		second := f.start(t, 2, "second", "3")
		c := f.write(t, "other", guardianChildLines(t, treeOther, treeParent, "response", "t2", 42)...)
		scanFacts(t, f.s)
		f.end(t, second)
		f.publish(t, codexFinalObservation)
		identityExec(t, f.s, "UPDATE usage_events SET run_id=(SELECT run_id FROM usage_run_bindings b WHERE b.event_key=usage_events.event_key)")
		g1 := f.request(t, "first-request", "t1", 200)
		f.publish(t, codexFinalObservation)
		check := func(k1, k2 string, votes int) {
			t.Helper()
			f.checkRun(t, k1, b, 200, first, first, "first", "2")
			f.checkRun(t, k2, c, 42, second, second, "second", "3")
			f.checkGroups(t, 2, votes, false)
			f.checkSessions(t, treeChild, treeOther)
			if identityCount(t, f.s, "SELECT COUNT(*) FROM usage_events") != 2 || identityCount(t, f.s, "SELECT COUNT(*) FROM usage_run_bindings") != 2 {
				t.Fatal("incomplete key replacement")
			}
		}
		check(short, own, 1)
		// The occupied short key changes execution in one atomic swap.
		f.write(t, "first-request", treeMeta(t, treeParent, treeParent, nil))
		g2 := f.request(t, "second-request", "t2", 42)
		f.publish(t, codexFinalObservation, g1)
		check(execution, short, 1)
		f.request(t, "first-request", "t1", 200)
		f.publish(t, codexFinalObservation, g1)
		one, two := codexGuardianTurnKey(digest, treeParent, "t1"), codexGuardianTurnKey(digest, treeParent, "t2")
		check(one, two, 2)
		t.Run("mixed keys compatibility input", func(t *testing.T) {
			// Compose one legacy writer row with the other turn's existing
			// extended row in a private transaction. This is the mixed-format
			// contract, not a claim that a released binary emits both forms.
			tx := f.begin(t)
			defer tx.Rollback()
			ctx := t.Context()
			prior, err := codexLedgerGroups(ctx, tx, []string{digest})
			if err != nil || len(prior[digest]) != 2 {
				t.Fatalf("extended keys: %v", err)
			}
			legacy := settleCodexResponse(digest, []codexResponseCandidate{
				f.sources[b].members[digest][0].Candidate, f.sources[g1].members[digest][0].Candidate,
			})
			if len(legacy) != 1 || legacy[0].Key != short {
				t.Fatal("missing legacy short key")
			}
			firstRow := slices.DeleteFunc(prior[digest], func(r codexLedgerRow) bool { return r.key != one })
			if err := publishCodexLedger(ctx, tx, firstRow, legacy, map[string][2]string{}, map[string]int{}); err != nil {
				t.Fatal(err)
			}
			sw := f.load(t, tx)
			if len(sw.Before) != 2 || sw.old[short].SourcePath != b || sw.old[two].SourcePath != c {
				t.Fatal("mixed-key scan lost an owner")
			}
			if _, err := sw.apply(ctx, f.settle(t, sw, codexFinalObservation)); err != nil {
				t.Fatal(err)
			}
			rebuilt := f.load(t, tx)
			if rebuilt.Snapshot.Incomplete || len(rebuilt.Before) != 2 || len(rebuilt.Snapshot.Groups) != 2 ||
				rebuilt.old[one].binding.Int64 != first || rebuilt.old[two].binding.Int64 != second ||
				rebuilt.old[one].SourcePath != b || rebuilt.old[two].SourcePath != c {
				t.Fatal("mixed short/extended rows did not recover independent executions")
			}
		})
		f.remove(t, g1)
		f.publish(t, codexFinalObservation)
		check(one, two, 2)
		f.write(t, "second-request", treeMeta(t, treeParent, treeParent, nil))
		f.publish(t, codexFinalObservation, g2)
		check(short, own, 1)
		f.write(t, "child", guardianChildLines(t, treeChild, treeParent, "response", "t1", 300)...)
		f.publish(t, codexFinalObservation, b)
		f.checkRun(t, short, b, 300, 0, 0, "", "")
		f.checkRun(t, own, c, 42, second, second, "second", "3")
	})
}

func TestGuardianLedgerRevokedRunBinding(t *testing.T) {
	f := newLedgerSwapFixture(t)
	ctx := t.Context()
	run := f.start(t, 1, "first", "2")
	write := func(input int64) string {
		return f.write(t, "child", guardianChildLines(t, treeChild, treeParent, "response", "origin", input)...)
	}
	b := write(100)
	scanFacts(t, f.s)
	f.end(t, run)
	key := codexLedgerKey(f.digest, codexExecution, treeChild)
	f.checkRun(t, key, b, 100, run, 0, "first", "2")
	offset := identityCount(t, f.s, "SELECT source_offset FROM usage_events WHERE event_key=?", key)

	// Replay only the two relevant steps of 391f9d42's publishPrepared:
	// the reset withdrew the range and the same-owner update kept the
	// original binding made by EndRun. The current Scan clears both.
	write(200)
	inv, err := f.s.Inventory(ctx)
	if err != nil || len(inv.Entries) != 1 {
		t.Fatalf("rewrite inventory: %v %v", inv, err)
	}
	_, plan := proofInventory(t, f.s)
	p, err := f.s.prepareSourceForPlan(ctx, inv.Entries[0], false, nil, codexReplayEvidence{}, plan)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	if !p.reset || !p.sourceMutated {
		t.Fatal("rewrite was not a source reset")
	}
	tx := f.begin(t)
	if _, err := tx.ExecContext(ctx, "DELETE FROM usage_run_sources WHERE path=?", b); err != nil {
		t.Fatal(err)
	}
	before, err := codexLedgerGroups(ctx, tx, []string{f.digest})
	if err != nil {
		t.Fatal(err)
	}
	event := p.proof.Members[f.digest][0].Candidate
	if err := publishCodexLedger(ctx, tx, before[f.digest], settleCodexResponse(f.digest, []codexResponseCandidate{event}), map[string][2]string{}, p.r); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if identityCount(t, f.s, `SELECT COUNT(*) FROM usage_events e JOIN usage_run_bindings b USING(event_key)
WHERE e.event_key=? AND e.source_offset=? AND e.event_at=? AND e.input_tokens=200 AND e.run_id IS NULL
AND b.run_id=? AND NOT EXISTS (SELECT 1 FROM usage_run_sources WHERE path=e.source_path)`, key, offset, treeAt, run) != 1 {
		t.Fatal("legacy writer did not retain the binding after withdrawing the range")
	}
	f.request(t, "requester", "origin", 200)
	f.publish(t, codexSourceObservation)
	f.checkRewrittenRun(t, "source", b)
	f.publish(t, codexFinalObservation)
	f.checkRewrittenRun(t, "final", b)
}

func (f *ledgerSwapFixture) checkRewrittenRun(t *testing.T, stage, path string) {
	t.Helper()
	key := codexLedgerKey(f.digest, codexGuardian, treeParent)
	read, err := f.s.openPricingRead(t.Context(), f.s.now())
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	var binding, fallback sql.NullInt64
	if err := read.tx.QueryRow(`SELECT b.run_id,e.run_id FROM usage_events e LEFT JOIN usage_run_bindings b USING(event_key)
WHERE e.event_key=? AND e.source_path=? AND e.input_tokens=200`, key, path).Scan(&binding, &fallback); err != nil {
		t.Fatal(err)
	}
	seen := 0
	err = read.visit(t.Context(), InvocationPricingFilter{Client: "codex"}, func(e storedEvent, at time.Time) error {
		seen++
		route, price, err := read.priceDetailed(e, at)
		if err != nil {
			return err
		}
		t.Logf("%s binding=%v fallback=%v route=%s provider=%q multiplier=%s", stage, binding, fallback, route.reason, route.provider, route.multiplier)
		if e.Key != key || e.SessionID != treeChild || binding.Valid || fallback.Valid || route.reason != attributionReasonTimelineSnapshot || route.provider != "first" || route.multiplier != "2" || price.APIEquivalent.Amount == nil {
			t.Errorf("%s: rewritten B200 retained a withdrawn run or lost its price: binding=%v fallback=%v reason=%s", stage, binding, fallback, route.reason)
		}
		return nil
	})
	if err != nil || seen != 1 {
		t.Fatalf("%s: priced=%d err=%v", stage, seen, err)
	}
}
