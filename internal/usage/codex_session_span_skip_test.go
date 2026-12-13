package usage

import (
	"fmt"
	"maps"
	"strings"
	"testing"
)

// The final settlement skips the aggregate of a session an earlier commit of
// the same loop left matching its inputs, unless a swap changes them. These
// tests check that decision against rebuildSessions itself.

// TestGuardianSessionSpanChanges checks the skip of a fresh session against
// rebuildSessions itself. A swap leaves a fresh session due exactly when an
// event leaves or enters it or a rewritten fact changes whether the event
// counts in the span; a session that is not fresh is always due.
func TestGuardianSessionSpanChanges(t *testing.T) {
	ctx := t.Context()
	s := codexTreeService(t)
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	docs := []string{
		`{"codex_rollout":{"measured":true,"scope":"execution"}}`,
		`{"codex_rollout":{"measured":true,"scope":"execution","pending":true}}`,
		`{"codex_rollout":{"measured":false,"scope":"execution"}}`,
		`{"codex_rollout":{"scope":"execution"}}`,
		`{"codex_rollout":{"measured":true,"scope":"request"}}`,
		`{"codex_rollout":{"measured":true}}`,
		`{"codex_rollout":{"measured":1,"scope":"execution"}}`,
		`{"codex_rollout":{"measured":"true","scope":"execution"}}`,
		`{"codex_rollout":null}`,
		`{}`,
	}
	insert, _, _ := strings.Cut(upsertUsageEventSQL, " ON CONFLICT")
	event := func(key, session string, offset int64) Event {
		return Event{Key: key, Client: "codex", SessionID: session, EventID: "turn", EventAt: treeAt, Model: "gpt-5.4",
			Tokens: map[string]int64{"input_tokens": 1}, SourcePath: "/span-oracle.jsonl", SourceOffset: offset}
	}
	// The oracle: does rebuildSessions give a session whose only event has
	// these facts a span?
	counts := make([]bool, len(docs))
	for i, doc := range docs {
		session := fmt.Sprintf("span-oracle-%d", i)
		key := fmt.Sprintf("%s%064x:execution:%s", codexResponsePrefix, i, session)
		if _, err := tx.ExecContext(ctx, insert, usageEventValues(event(key, session, int64(i)))...); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, upsertRequestFactsSQL, key, doc); err != nil {
			t.Fatal(err)
		}
		if err := rebuildSessions(ctx, tx, map[string][2]string{"codex\x00" + session: {"codex", session}}); err != nil {
			t.Fatal(err)
		}
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_sessions WHERE client='codex' AND session_id=?)`, session).Scan(&counts[i]); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("rebuildSessions spans per facts document: %v", counts)
	if !counts[0] || counts[2] || counts[4] {
		t.Fatalf("oracle spans %v: a measured execution must count, an unmeasured one or a request must not", counts)
	}
	const fresh = "codex\x00fresh"
	key := codexResponsePrefix + strings.Repeat("f", 64) + ":execution:fresh"
	swap := func(fresh map[string]bool, oldRaw string) *codexLedgerSwap {
		return &codexLedgerSwap{tx: tx, spans: newCodexSessionSpans(fresh),
			old: map[string]codexLedgerImage{key: {Event: event(key, "fresh", 0), raw: oldRaw}}}
	}
	for a := range docs {
		for b := range docs {
			sw := swap(map[string]bool{fresh: true}, docs[a])
			changed, err := sw.spanChanges(ctx, nil, []codexLedgerImage{{Event: event(key, "fresh", 0), raw: docs[b]}}, map[string]bool{key: true})
			if err != nil {
				t.Fatal(err)
			}
			if want := counts[a] != counts[b]; changed[fresh] != want {
				t.Errorf("kept event rewritten from %s to %s: span changed %v, rebuildSessions says %v", docs[a], docs[b], changed[fresh], want)
			}
		}
	}
	// Removing or adding an event changes the span even with the same facts.
	sw := swap(map[string]bool{fresh: true}, docs[1])
	if changed, err := sw.spanChanges(ctx, []string{key}, nil, nil); err != nil || !changed[fresh] {
		t.Fatalf("removed event: changed %v, err %v", changed, err)
	}
	if changed, err := sw.spanChanges(ctx, nil, []codexLedgerImage{{Event: event(key, "fresh", 0), raw: docs[1]}}, map[string]bool{}); err != nil || !changed[fresh] {
		t.Fatalf("added event: changed %v, err %v", changed, err)
	}
	// Facts of a session that is not fresh are not compared: it is due anyway.
	sw = swap(nil, docs[0])
	if changed, err := sw.spanChanges(ctx, nil, []codexLedgerImage{{Event: event(key, "fresh", 0), raw: docs[2]}}, map[string]bool{key: true}); err != nil || changed[fresh] {
		t.Fatalf("stale session: changed %v, err %v", changed, err)
	}
	// A session an earlier swap of the transaction already made due needs no
	// comparison either. The transaction below is finished, so any query of
	// the facts fails: only the skip leaves the rewrite without an error.
	finished, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := finished.Rollback(); err != nil {
		t.Fatal(err)
	}
	flip := []codexLedgerImage{{Event: event(key, "fresh", 0), raw: docs[2]}}
	for _, due := range []bool{true, false} {
		sw = swap(map[string]bool{fresh: true}, docs[0])
		sw.tx = finished
		sw.spans.changed[fresh] = due
		changed, err := sw.spanChanges(ctx, nil, flip, map[string]bool{key: true})
		switch {
		case due && (err != nil || changed[fresh]):
			t.Fatalf("session already due: changed %v, err %v: its facts were compared again", changed, err)
		case !due && err == nil:
			t.Fatalf("session not yet due: the facts were not compared, changed %v", changed)
		}
	}
	spans := newCodexSessionSpans(map[string]bool{"codex\x00same": true, "codex\x00moved": true})
	for _, id := range []string{"same", "moved", "stale"} {
		spans.touched["codex\x00"+id] = [2]string{"codex", id}
	}
	spans.changed["codex\x00moved"] = true
	if due := spans.due(); !maps.Equal(due, map[string][2]string{"codex\x00moved": {"codex", "moved"}, "codex\x00stale": {"codex", "stale"}}) {
		t.Fatalf("due sessions %v, want the moved fresh one and the stale one", due)
	}
}

// spanReplay commits real ledger swaps the way the final settlement does:
// the swaps of a transaction share one collector, its due sessions are
// rebuilt before the commit and every touched session is fresh for the next
// transaction.
type spanReplay struct {
	f     *ledgerSwapFixture
	fresh map[string]bool
}

// newSpanReplay starts from the committed state, in which every stored
// session matches its inputs.
func newSpanReplay(t *testing.T, f *ledgerSwapFixture) *spanReplay {
	t.Helper()
	assertSessionSpansMatchInputs(t, f.s)
	p := &spanReplay{f: f, fresh: map[string]bool{}}
	rows, err := f.s.Store.DB.QueryContext(t.Context(), `SELECT client,session_id FROM usage_sessions`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var client, session string
		if err := rows.Scan(&client, &session); err != nil {
			t.Fatal(err)
		}
		p.fresh[client+"\x00"+session] = true
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

// spanPublication is what one replayed transaction left.
type spanPublication struct {
	due      map[string][2]string
	wasFresh map[string]bool
	rebuilt  int  // sessions the transaction's one rebuild aggregated
	kept     bool // every event row of the swap stayed as it was
}

func (p *spanReplay) publish(t *testing.T, rewritten ...string) spanPublication {
	t.Helper()
	ctx := t.Context()
	out := spanPublication{wasFresh: maps.Clone(p.fresh)}
	tx := p.f.begin(t)
	for _, path := range rewritten {
		if err := revokeCodexSourceRuns(ctx, tx, path); err != nil {
			t.Fatal(err)
		}
	}
	sw := p.f.load(t, tx)
	sw.spans = newCodexSessionSpans(p.fresh)
	settled := p.f.settle(t, sw, codexFinalObservation)
	next, err := sw.stage(ctx, settled)
	if err != nil {
		t.Fatal(err)
	}
	out.kept = keptLedgerRows(next, sw.old, len(sw.Before))
	if _, err := sw.apply(ctx, settled); err != nil {
		t.Fatal(err)
	}
	out.due = sw.spans.due()
	out.rebuilt = len(out.due)
	if err := rebuildSessions(ctx, tx, out.due); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for key := range sw.spans.touched {
		p.fresh[key] = true
	}
	assertSessionSpansMatchInputs(t, p.f.s)
	return out
}

// TestGuardianSessionSpanFreshSessionsFollowSwaps replays real ledger swaps
// the way the final settlement commits them. A swap that moves the only
// measured execution out of a fresh session's span must make it due.
func TestGuardianSessionSpanFreshSessionsFollowSwaps(t *testing.T) {
	f := newLedgerSwapFixture(t)
	b := f.write(t, "child", guardianChildLines(t, treeChild, treeParent, "response", "origin", 200)...)
	scanFacts(t, f.s)
	f.write(t, "other", guardianChildLines(t, treeOther, treeParent, "response", "origin", 200)...)
	scanFacts(t, f.s)
	// A committed scan leaves every stored session matching its inputs.
	replay := newSpanReplay(t, f)
	replay.publish(t)
	f.checkSessions(t, treeChild, treeOther)
	// The requester leaves two possible executions: the 200 is unplaced and
	// counts in neither fresh span any more.
	f.request(t, "requester", "origin", 200)
	got := replay.publish(t)
	for _, id := range []string{treeChild, treeOther} {
		key := "codex\x00" + id
		if _, ok := got.due[key]; !ok || !got.wasFresh[key] {
			t.Fatalf("fresh %v, due %v: the fresh span of %s lost its execution without a rebuild", got.wasFresh, got.due, id)
		}
	}
	f.checkSessions(t)
	// The child's rewrite leaves the other copy as the only execution.
	f.write(t, "child", treeMeta(t, treeChild, treeParent, nil))
	got = replay.publish(t, b)
	if key := "codex\x00" + treeOther; !got.wasFresh[key] {
		t.Fatalf("fresh %v: %s was not fresh before its execution returned", got.wasFresh, treeOther)
	} else if _, ok := got.due[key]; !ok {
		t.Fatalf("due %v: the fresh span of %s regained its execution without a rebuild", got.due, treeOther)
	}
	f.checkSessions(t, treeOther)
}

// TestGuardianSessionSpanKeptRowFactsFlip replays the one swap that leaves a
// fresh session's span through a rewritten fact alone: an execution without
// usage or model keeps its event row when a conflicting record makes it
// unmeasured, since nothing else about the row differs. The span follows
// the fact in both directions, in a transaction of its own each time.
func TestGuardianSessionSpanKeptRowFactsFlip(t *testing.T) {
	f := newLedgerSwapFixture(t)
	lines := func(extra ...string) []string {
		meta := guardianChildLines(t, treeChild, treeParent, "response", "origin", 0)
		return append([]string{meta[0], meta[1], treeContext(t, "execution-turn", "origin", ""),
			treeUsage(t, treeChild, treeParent, "execution-turn", "origin", "response", "", treeTokens(0, 0, 0), nil)}, extra...)
	}
	b := f.write(t, "child", lines()...)
	scanFacts(t, f.s)
	f.checkSessions(t, treeChild)
	replay := newSpanReplay(t, f)
	got := replay.publish(t)
	if _, ok := got.due[codexSessionKey(treeChild)]; ok || !got.kept {
		t.Fatalf("an unchanged settlement left due %v, kept %v", got.due, got.kept)
	}
	// A second record of the same response with other usage disputes the
	// execution: it keeps its row and stops counting.
	appendSource(t, b, treeUsage(t, treeChild, treeParent, "execution-turn", "origin", "response", "", treeTokens(200, 10, 10), nil))
	f.sources[b].read(t)
	got = replay.publish(t)
	if _, ok := got.due[codexSessionKey(treeChild)]; !ok || !got.wasFresh[codexSessionKey(treeChild)] || !got.kept {
		t.Fatalf("fresh %v, due %v, kept %v: the fresh span lost its execution without a rebuild", got.wasFresh, got.due, got.kept)
	}
	f.checkSessions(t)
	// The rewrite drops the second record: the execution counts again.
	f.write(t, "child", lines()...)
	got = replay.publish(t, b)
	if _, ok := got.due[codexSessionKey(treeChild)]; !ok || !got.wasFresh[codexSessionKey(treeChild)] || !got.kept {
		t.Fatalf("fresh %v, due %v, kept %v: the fresh span regained its execution without a rebuild", got.wasFresh, got.due, got.kept)
	}
	if n := identityCount(t, f.s, "SELECT COUNT(*) FROM usage_sessions WHERE client='codex' AND session_id=?", treeChild); n != 1 {
		t.Fatalf("%d spans of the child, want its restored one", n)
	}
}

// Two copies of one execution hold two rows. Rewriting one copy to a bare
// header removes its row and leaves the other row exactly as it was, so the
// swap must not read as kept: the count of rows is part of what stays.
func TestGuardianSessionSpanRemovedRowIsNotKept(t *testing.T) {
	f := newLedgerSwapFixture(t)
	b := f.write(t, "child", guardianChildLines(t, treeChild, treeParent, "response", "origin", 200)...)
	scanFacts(t, f.s)
	f.write(t, "other", guardianChildLines(t, treeOther, treeParent, "response", "origin", 200)...)
	scanFacts(t, f.s)
	replay := newSpanReplay(t, f)
	if got := replay.publish(t); !got.kept || len(got.due) != 0 {
		t.Fatalf("an unchanged settlement left due %v, kept %v", got.due, got.kept)
	}
	f.write(t, "child", treeMeta(t, treeChild, treeParent, nil))
	got := replay.publish(t, b)
	if got.kept {
		t.Fatal("a swap that removed a row reads as kept while the remaining row stayed as it was")
	}
	if _, ok := got.due[codexSessionKey(treeChild)]; !ok {
		t.Fatalf("due %v: the session that lost its row was not rebuilt", got.due)
	}
	f.checkSessions(t, treeOther)
}

// keptLedgerRows reports whether a swap leaves exactly the prior rows of its
// digest: as many rows as before, each the same event as the row it keeps.
// A removed row is as much a change as a rewritten one.
func keptLedgerRows(next []codexLedgerImage, old map[string]codexLedgerImage, before int) bool {
	if len(next) != before {
		return false
	}
	for _, r := range next {
		if prior, ok := old[r.Key]; !ok || !r.sameEvent(prior) {
			return false
		}
	}
	return true
}

// The replay's kept flag must not survive a swap that removes a row while
// every remaining row stays as it was.
func TestSpanReplayKeptRowsCountsRemovedRows(t *testing.T) {
	image := func(key string, input int64) codexLedgerImage {
		return codexLedgerImage{Event: Event{Key: key, Client: "codex", SessionID: "s", EventID: key, Tokens: map[string]int64{"input_tokens": input}}}
	}
	old := map[string]codexLedgerImage{"a": image("a", 1), "b": image("b", 2)}
	for _, c := range []struct {
		name string
		next []codexLedgerImage
		want bool
	}{
		{name: "both rows kept", next: []codexLedgerImage{image("a", 1), image("b", 2)}, want: true},
		{name: "one row removed", next: []codexLedgerImage{image("a", 1)}},
		{name: "every row removed"},
		{name: "one row rewritten", next: []codexLedgerImage{image("a", 1), image("b", 3)}},
		{name: "one row replaced", next: []codexLedgerImage{image("a", 1), image("c", 2)}},
	} {
		if got := keptLedgerRows(c.next, old, len(old)); got != c.want {
			t.Errorf("%s: kept %v, want %v", c.name, got, c.want)
		}
	}
}

func codexSessionKey(id string) string { return "codex\x00" + id }
