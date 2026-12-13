package usage

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"
)

// These records follow the same path as prepareSourceWithReplay. The synthetic
// identity and single request boundary stand in for the caller's verified
// capture. Neither a source path nor an old ledger key establishes a vote.
func settlementSource(t *testing.T, path string, lines ...string) []codexEvidenceMember {
	t.Helper()
	state := parseState{codexCumulative: map[string]map[string]int64{}}
	reducer := codexSourceReducer{state: &state, path: path}
	records := map[int64]map[string]any{}
	var offset int64
	for _, line := range lines {
		var v map[string]any
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			t.Fatal(err)
		}
		records[offset] = codexPayload(v)
		reducer.accept(v, offset, func(v map[string]any, pos int64) {
			e, _ := parse("codex", v, &state, path, pos)
			reducer.observe(v, pos, e)
		})
		offset += int64(len(line) + 1)
	}
	_, byDigest := reducer.reduce()
	digest := codexDigest("response")
	if reducer.revisit || len(byDigest[digest]) == 0 {
		t.Fatalf("unresolved fixture %s", path)
	}
	observed := func(value any, exact bool) codexVectorEvidence {
		t.Helper()
		raw, _ := value.(map[string]any)
		v, ok := codexObservedVector(raw, exact)
		if !ok {
			t.Fatalf("missing original in %s", path)
		}
		return v
	}
	var out []codexEvidenceMember
	for _, c := range byDigest[digest] {
		p := records[c.Offset]
		raw := p["token_usage"]
		if c.Kind == codexExecution {
			raw = p["usage"]
		}
		// Rewrites change the first request, appends preserve it.
		generation := codexEvidenceHash("test generation", path, lines[min(3, len(lines)-1)])[:32]
		boundary := codexEvidenceHash("test request", path, digest, c.Turn)
		m := newCodexMember(digest, c, generation, boundary, observed(raw, true))
		if c.Pair == "dual" {
			if len(reducer.legacy) != 1 || !c.Corroborated {
				t.Fatal("expected one real paired cumulative endpoint")
			}
			old := reducer.legacy[0].event
			info := records[old.SourceOffset]["info"].(map[string]any)
			current, total := observed(p["thread_token_usage"], false), observed(info["total_token_usage"], false)
			m.Cumulative = &current
			m.Legacy = &codexDualEndpoint{At: old.EventAt, Offset: old.SourceOffset, Last: observed(info["last_token_usage"], false), Total: &total}
		}
		out = append(out, m)
	}
	return out
}

func settlementChild(t *testing.T, path, owner, turn string, counts ...int64) []codexEvidenceMember {
	t.Helper()
	lines := guardianChildLines(t, owner, treeParent, "response", turn, counts[0])
	for _, n := range counts[1:] {
		lines = append(lines, treeUsage(t, owner, treeParent, "execution-turn", turn, "response", "gpt-5.4", treeTokens(n, 10, 10), nil))
	}
	return settlementSource(t, path, lines...)
}

func settlementParent(t *testing.T, path, turn string, n int64) []codexEvidenceMember {
	t.Helper()
	return settlementSource(t, path, treeMeta(t, treeParent, treeParent, nil), treeGuardian(t, "response", turn, "gpt-5.4", n))
}

func settlementInput(prior codexSettlement, added ...[]codexEvidenceMember) codexSettlementInput {
	in := codexSettlementInput{
		Digest: codexDigest("response"), Mode: codexFinalObservation, Snapshot: codexEvidenceSnapshot{Groups: prior.Groups},
		State: map[string]codexObservationState{}, ByteLimit: 8 << 20, StepLimit: 100000,
	}
	for _, e := range prior.Events {
		in.Before = append(in.Before, codexLedgerRow{key: e.Key, session: e.SessionID, turn: e.EventID, path: e.SourcePath, offset: e.SourceOffset, at: e.EventAt, evidence: *e.Facts.codexResponse})
	}
	for _, g := range prior.Groups {
		for _, m := range g.Members {
			in.State[m.ID] = codexVerified
		}
	}
	for _, source := range added {
		in.Added = append(in.Added, source...)
		for _, m := range source {
			in.State[m.ID] = codexVerified
		}
	}
	return in
}

func settlementMissing(in *codexSettlementInput, sources ...[]codexEvidenceMember) {
	for _, source := range sources {
		for _, m := range source {
			in.State[m.ID] = codexMissing
		}
	}
}

func settlementRun(t *testing.T, in codexSettlementInput) codexSettlement {
	t.Helper()
	out, err := settleCodexEvidence(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func settlementCheck(t *testing.T, got codexSettlement, scope, path string, n int64) Event {
	t.Helper()
	if len(got.Events) != 1 {
		t.Fatalf("want one occurrence, got %+v", got.Events)
	}
	e := got.Events[0]
	r := e.Facts.codexResponse
	warn := ""
	if n == 0 || scope == "unplaced" {
		warn = codexResponseConflict
	}
	if r.Scope != scope || path != "" && e.SourcePath != path || r.Measured != (n != 0) ||
		r.Warning != warn || e.Tokens["input_tokens"] != n || n == 0 && (e.Tokens != nil || e.Model != "") ||
		n != 0 && (e.Tokens["cached_input_tokens"] != 10 || e.Tokens["output_tokens"] != 10) {
		t.Fatalf("want %s %q input %d, got %+v (%+v)", scope, path, n, e, r)
	}
	return e
}

func settlementVotes(out codexSettlement, kind, state string) int {
	total := 0
	for _, g := range out.Groups {
		for _, r := range g.Relations {
			if r.Kind == kind && r.State == state {
				total++
			}
		}
	}
	return total
}

func TestGuardianSettlementHistories(t *testing.T) {
	child := func(path string, ns ...int64) []codexEvidenceMember {
		return settlementChild(t, path, treeChild, "origin", ns...)
	}
	request := func(path string, n int64) []codexEvidenceMember { return settlementParent(t, path, "origin", n) }
	empty := codexSettlement{}
	t.Run("missing dual and independently proved successor", func(t *testing.T) {
		// pairTurnRequests verifies both counters. A plain copy may carry
		// matching usage without borrowing this vote.
		lines := guardianChildLines(t, treeChild, treeParent, "response", "origin", 100)
		usage := treeTokens(100, 10, 10)
		lines[3] = treeUsage(t, treeChild, treeParent, "execution-turn", "origin", "response", "gpt-5.4", usage, usage)
		a := settlementSource(t, "A", append(lines, treeLegacy(t, usage, usage))...)
		original := settlementRun(t, settlementInput(empty, a))
		if settlementVotes(original, codexDualVote, codexConfirmed) != 1 {
			t.Fatal("dual vote missing")
		}
		for _, ns := range [][]int64{{200}, {200, 300}, {100, 200}} {
			in := settlementInput(original, child("B", ns...))
			settlementMissing(&in, a)
			got := settlementRun(t, in)
			wantOwner := "A"
			if ns[0] == 100 {
				wantOwner = "B"
			}
			settlementCheck(t, got, codexExecution, wantOwner, 100)
			if len(ns) == 1 {
				next := settlementInput(got, child("B", 200, 300)[1:])
				settlementMissing(&next, a)
				settlementCheck(t, settlementRun(t, next), codexExecution, "A", 100)
			}
		}
		raw := treeJSON(t, treeAt, "event_msg", map[string]any{"type": "raw_response_completed", "response_id": "response", "token_usage": treeTokens(200, 10, 10)})
		b := settlementSource(t, "B", append(guardianChildLines(t, treeChild, treeParent, "response", "origin", 200), raw)...)
		in := settlementInput(original, b)
		// Both independent measurements are still live. Neither can
		// replace the other until the earlier source is actually missing.
		active := settlementRun(t, in)
		settlementCheck(t, active, codexExecution, "", 0)
		if settlementVotes(active, codexReplacement, codexConfirmed) != 0 {
			t.Fatal("replaced a live proof")
		}
		settlementMissing(&in, a)
		in.Mode = codexSourceObservation
		pending := settlementRun(t, in)
		settlementCheck(t, pending, codexExecution, "A", 100)
		if !pending.Groups[0].Pending || settlementVotes(pending, codexReplacement, codexConfirmed) != 0 {
			t.Fatal("temporary replacement escaped")
		}
		// A read between source commits uses the same pending decision.
		rows, err := encodeCodexEvidence(in.Digest, pending.Events, pending.Groups)
		if err != nil {
			t.Fatal(err)
		}
		snapshot, err := decodeCodexEvidence(in.Digest, rows, func(c codexResponseCandidate) codexEvidenceOrigin {
			for _, m := range pending.Groups[0].Members {
				if m.Candidate.Source == c.Source && m.Candidate.Offset == c.Offset {
					return codexEvidenceOrigin{Generation: m.Generation, Boundary: m.Boundary}
				}
			}
			t.Fatal("unknown source")
			return codexEvidenceOrigin{}
		})
		if err != nil {
			t.Fatal(err)
		}
		read := settlementInput(pending)
		read.Mode, read.Snapshot = codexSnapshotRead, snapshot
		settlementMissing(&read, a)
		settlementCheck(t, settlementRun(t, read), codexExecution, "A", 100)
		in = settlementInput(pending)
		settlementMissing(&in, a)
		final := settlementRun(t, in)
		settlementCheck(t, final, codexExecution, "B", 200)
		if settlementVotes(final, codexRawVote, codexConfirmed) != 1 || settlementVotes(final, codexReplacement, codexConfirmed) != 1 || settlementVotes(final, codexDualVote, codexConfirmed) != 0 {
			t.Fatal("wrong successor dependencies")
		}
		repeat := settlementInput(final)
		settlementMissing(&repeat, a, b)
		kept := settlementRun(t, repeat)
		settlementCheck(t, kept, codexExecution, "B", 200)
		if !reflect.DeepEqual(kept.Groups, final.Groups) {
			t.Fatal("mere absence changed the proof")
		}
	})
	t.Run("late transfer is not proof", func(t *testing.T) {
		b, g := child("B", 100), request("G", 100)
		start := settlementRun(t, settlementInput(empty, b))
		for _, separate := range []bool{false, true} {
			prior := start
			if separate {
				gone := settlementInput(prior)
				settlementMissing(&gone, b)
				prior = settlementRun(t, gone)
				if e := settlementCheck(t, prior, codexExecution, "B", 100); e.Key != codexLedgerKey(gone.Digest, codexExecution, treeChild) {
					t.Fatal(e.Key)
				}
			}
			in := settlementInput(prior, g)
			settlementMissing(&in, b)
			moved := settlementRun(t, in)
			e := settlementCheck(t, moved, codexGuardian, "G", 100)
			if e.Key != codexLedgerKey(in.Digest, codexGuardian, treeParent) || settlementVotes(moved, codexGuardianVote, codexConfirmed) != 0 {
				t.Fatal("late request acquired a vote or wrong key")
			}
			c := child("C", 100, 200)
			lost := settlementInput(moved, c)
			settlementMissing(&lost, b, g)
			settlementCheck(t, settlementRun(t, lost), codexExecution, "", 0)
			together := settlementInput(moved, c[:1])
			settlementMissing(&together, b)
			proved := settlementRun(t, together)
			after := settlementInput(proved, c[1:])
			settlementMissing(&after, b, g)
			settlementCheck(t, settlementRun(t, after), codexExecution, "C", 100)
		}
	})
	t.Run("no intermediate Guardian vote", func(t *testing.T) {
		// The Order replay changes C200 to C300 in the same inventory
		// that brings in G200. Earlier B100 has a local raw proof.
		lines := guardianChildLines(t, treeChild, treeParent, "response", "origin", 100)
		raw := treeJSON(t, treeAt, "event_msg", map[string]any{"type": "raw_response_completed", "response_id": "response", "token_usage": treeTokens(100, 10, 10)})
		b := settlementSource(t, "B", append(lines, raw)...)
		original := settlementRun(t, settlementInput(empty, b))
		c, g := child("C", 200), request("G", 200)
		in := settlementInput(original, c)
		settlementMissing(&in, b)
		first := settlementRun(t, in)
		in = settlementInput(first, g)
		settlementMissing(&in, b)
		in.Mode = codexSourceObservation
		phase := settlementRun(t, in)
		settlementCheck(t, phase, codexExecution, "B", 100)
		if settlementVotes(phase, codexGuardianVote, codexConfirmed) != 0 {
			t.Fatal("crossed observations")
		}
		next := settlementInput(phase, child("C", 300))
		settlementMissing(&next, b)
		next.Snapshot.Revoked = []string{c[0].ID}
		settlementCheck(t, settlementRun(t, next), codexExecution, "B", 100)
		in.Mode = codexFinalObservation
		settlementCheck(t, settlementRun(t, in), codexExecution, "C", 200)
	})

	t.Run("independent votes and old histories", func(t *testing.T) {
		// The two documented histories differ only in which append was
		// visible before G disappeared. No legacy key distinguishes them
		// from an unreadable directory and no meeting at all.
		b, c, g := child("B", 100, 200), child("C", 200), request("G", 200)
		for _, history := range []string{"B", "C", "both", "neither"} {
			in := settlementInput(empty, b[:1], g)
			var later [][]codexEvidenceMember
			for i, s := range [][]codexEvidenceMember{b[1:], c} {
				if history == "both" || history == []string{"B", "C"}[i] {
					in.Added = append(in.Added, s...)
					in.State[s[0].ID] = codexVerified
				} else {
					later = append(later, s)
				}
			}
			before := settlementRun(t, in)
			lost := settlementInput(before, later...)
			settlementMissing(&lost, g)
			after := settlementRun(t, lost)
			want := int64(200)
			if history == "neither" {
				want = 0
			}
			settlementCheck(t, after, codexExecution, "", want)
			if history == "both" && settlementVotes(after, codexGuardianVote, codexConfirmed) != 2 {
				t.Fatal("lost an independent vote")
			}
			next := settlementInput(after, child("B", 300))
			settlementMissing(&next, g)
			next.Snapshot.Revoked = []string{b[0].ID, b[1].ID}
			if history == "B" {
				want = 0
			}
			settlementCheck(t, settlementRun(t, next), codexExecution, "", want)
		}

		// A different root turn in another copy of the execution cannot
		// acquire B's parent match or keep its vote after a rewrite.
		original := settlementRun(t, settlementInput(empty, b, g))
		other := settlementChild(t, "C", treeChild, "other", 200)
		in := settlementInput(original, other)
		settlementMissing(&in, g)
		moved := settlementRun(t, in)
		settlementCheck(t, moved, codexExecution, "C", 200)
		next := settlementInput(moved, child("B", 300))
		next.Snapshot.Revoked = []string{b[0].ID, b[1].ID}
		settlementMissing(&next, g)
		settlementCheck(t, settlementRun(t, next), codexExecution, "", 0)

		// Use the actual pre-evidence reducer and facts writer. A read
		// never infers meetings from a winner, even with one match left.
		for _, source := range [][]codexEvidenceMember{b, child("B", 300), nil} {
			var all []codexResponseCandidate
			for _, s := range [][]codexEvidenceMember{source, c, g} {
				for _, m := range s {
					all = append(all, m.Candidate)
				}
			}
			old := settleCodexResponse(codexDigest("response"), all)
			var rows []codexEvidenceRow
			for _, e := range old {
				raw, err := encodeRequestFacts(e)
				if err != nil {
					t.Fatal(err)
				}
				rows = append(rows, codexEvidenceRow{Key: e.Key, Raw: []byte(raw.String)})
			}
			in := settlementInput(empty)
			in.Mode = codexSnapshotRead
			var err error
			in.Snapshot, err = decodeCodexEvidence(in.Digest, rows, guardianLegacyOrigin)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range in.Snapshot.Unassigned {
				if m.Candidate.Source == "G" {
					in.State[m.ID] = codexMissing
				}
			}
			out := settlementRun(t, in)
			want := int64(0)
			if len(source) == 0 {
				want = 200
			}
			settlementCheck(t, out, codexExecution, "", want)
			if settlementVotes(out, codexGuardianVote, codexConfirmed) != 0 || settlementVotes(out, codexGuardianVote, codexUnknown) == 0 {
				t.Fatal("lost historical uncertainty")
			}
		}
	})
	t.Run("complete vector and joint presence", func(t *testing.T) {
		// Cached and cache-write are the two optional billing fields.
		// Neither a missing value nor a different output can break a tie.
		for _, change := range []string{"cached", "output", "null", "omitted", "same"} {
			v := treeTokens(200, 10, 10)
			switch change {
			case "cached":
				v["cached_input_tokens"] = 9
			case "output":
				v["output_tokens"] = 9
			case "null":
				v["cache_write_input_tokens"] = nil
			case "omitted":
				delete(v, "cache_write_input_tokens")
			}
			line := treeJSON(t, treeAt, "event_msg", map[string]any{"type": "raw_response_completed", "response_id": "response", "guardian": map[string]any{"parent_turn_id": "origin", "model": "gpt-5.4"}, "token_usage": v})
			g := settlementSource(t, "G", treeMeta(t, treeParent, treeParent, nil), line)
			got := settlementRun(t, settlementInput(empty, child("B", 100, 200), g))
			want := int64(0)
			if change == "same" {
				want = 200
			}
			settlementCheck(t, got, codexExecution, "B", want)
		}
	})
	t.Run("original legacy null rules out the whole vote", testSettlementLegacyZero)
	t.Run("multiple locations remain one, independent execution remains separate", func(t *testing.T) {
		const independent = "8199b283-4635-4e6a-acb0-be35e3af2604"
		independentSource := settlementSource(t, "own", treeMeta(t, independent, independent, nil), treeUsage(t, independent, independent, "own", "own", "response", "gpt-5.4", treeTokens(42, 10, 10), nil))
		g := request("G", 200)
		in := settlementInput(empty, child("B", 200), settlementChild(t, "C", treeOther, "origin", 200), g, independentSource)
		for range 2 {
			got := settlementRun(t, in)
			if len(got.Events) != 2 || len(got.Groups) != 2 || settlementVotes(got, codexGuardianVote, codexConfirmed) != 0 {
				t.Fatal("wrong charge or double proof")
			}
			settlementCheck(t, codexSettlement{Events: got.Events[:1]}, codexExecution, "own", 42)
			e := settlementCheck(t, codexSettlement{Events: got.Events[1:]}, "unplaced", "G", 200)
			if e.Facts.Pricing != nil || e.Model != "gpt-5.4" {
				t.Fatal("unplaced request lost the shared model or borrowed pricing facts")
			}
			in = settlementInput(got)
			settlementMissing(&in, g)
		}
	})
	t.Run("caller can cancel or limit settlement", func(t *testing.T) {
		in := settlementInput(empty, child("B", 100), request("G", 100))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if out, err := settleCodexEvidence(ctx, in); !errors.Is(err, context.Canceled) || len(out.Events) != 0 {
			t.Fatal(err)
		}
		in.ByteLimit = 1
		if out, err := settleCodexEvidence(t.Context(), in); !errors.Is(err, errCodexSettlementLimit) || len(out.Events) != 0 {
			t.Fatal(err)
		}
	})
}

func TestGuardianSettlementUnplacedPricing(t *testing.T) {
	// Reuse TestCodexRolloutAttributionUnplacedResponseCountsOnce's
	// supported inputs and the facts that the normal scanner commits.
	s := codexTreeService(t)
	const independent = "8199b283-4635-4e6a-acb0-be35e3af2604"
	writeSource(t, treePath(s, "requester"), treeMeta(t, treeParent, treeParent, nil),
		treeGuardian(t, "contested", "origin-turn", "gpt-5.4", 100))
	writeSource(t, treePath(s, "possible-a"), guardianChildLines(t, treeChild, treeParent, "contested", "origin-turn", 100)...)
	writeSource(t, treePath(s, "possible-b"), guardianChildLines(t, treeOther, treeParent, "contested", "origin-turn", 100)...)
	writeSource(t, treePath(s, "unrelated"), treeMeta(t, independent, independent, nil),
		treeUsage(t, independent, independent, "own", "own", "contested", "gpt-5.4", treeTokens(42, 1, 1), nil))
	scanFacts(t, s)

	ctx := t.Context()
	read, err := s.openPricingRead(ctx, s.now())
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	digest := codexDigest("contested")
	guardian := codexLedgerKey(digest, codexGuardian, treeParent)
	own := codexLedgerKey(digest, codexExecution, independent)
	check := func(stage string, event storedEvent, at time.Time) {
		t.Helper()
		route, price, err := read.priceDetailed(event, at)
		if err != nil {
			t.Fatal(err)
		}
		r := event.Facts.codexResponse
		input, want := int64(42), "0.000117750"
		switch event.Key {
		case guardian:
			input, want = 100, "0.000377500"
			if r.Scope != "unplaced" || r.Warning != codexResponseConflict || event.Facts.Pricing != nil ||
				event.Facts.Association != "rollout_response" || !reflect.DeepEqual(route, unattributedPricingRoute()) {
				t.Fatalf("%s: unplaced response inherited attribution or lost its warning", stage)
			}
		case own:
			if r.Scope != codexExecution || event.SessionID != independent || r.Warning != "" {
				t.Fatalf("%s: independent execution changed", stage)
			}
		default:
			t.Fatalf("%s: unexpected event %s", stage, event.Key)
		}
		got := "unavailable"
		if price.APIEquivalent.Amount != nil {
			got = *price.APIEquivalent.Amount
		}
		if !r.Measured || event.Tokens["input_tokens"] != input || event.Model != "gpt-5.4" || got != want {
			t.Errorf("%s: want %d at gpt-5.4 for %s, got %d at %q for %s (%v)", stage, input, want, event.Tokens["input_tokens"], event.Model, got, price.Reasons)
		}
	}
	var rows []codexEvidenceRow
	err = read.visit(ctx, InvocationPricingFilter{Client: "codex"}, func(event storedEvent, at time.Time) error {
		check("committed", event, at)
		rows = append(rows, codexEvidenceRow{Key: event.Key})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("committed %d events", len(rows))
	}
	for i := range rows {
		if err := read.tx.QueryRowContext(ctx, "SELECT facts_json FROM usage_request_facts WHERE event_key=?", rows[i].Key).Scan(&rows[i].Raw); err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err := decodeCodexEvidence(digest, rows, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := settlementRun(t, codexSettlementInput{Digest: digest, Mode: codexSnapshotRead, Snapshot: snapshot, ByteLimit: 8 << 20, StepLimit: 100000})
	if len(out.Events) != 2 {
		t.Fatalf("projected %d events", len(out.Events))
	}
	for _, event := range out.Events {
		check("projected", storedEvent{Event: event}, pricingTime(event.EventAt))
	}
}

// Every order of the stored alternatives of one slot.
func candidateOrders(alternatives []codexResponseCandidate) [][]codexResponseCandidate {
	var orders [][]codexResponseCandidate
	var permute func([]codexResponseCandidate, int)
	permute = func(s []codexResponseCandidate, k int) {
		if k == len(s) {
			orders = append(orders, slices.Clone(s))
			return
		}
		for i := k; i < len(s); i++ {
			s[k], s[i] = s[i], s[k]
			permute(s, k+1)
			s[k], s[i] = s[i], s[k]
		}
	}
	permute(slices.Clone(alternatives), 0)
	return orders
}

// An execution response is written before its turn context can supply the
// model and turn index, an old serializer may drop the request facts, and a
// later proof may add pairing or pricing evidence. None of these fields is
// part of the member identity, so stored copies of one slot can agree on
// position, amount, owner and carrier while disagreeing on them alone. The
// decoder orders such alternatives by fingerprint; settlement must not.
//
// A copy that lacks a model, a turn or a fact says nothing against a copy
// that has it, so the known value stands. Only two present, different values
// are a conflict, and then no pricing basis is confirmed: the model is
// dropped and the request facts reset, which leaves the price missing rather
// than the price of one alternative. A turn conflict clears only the turn.
func TestGuardianSettlementConflictingCopiesPricingBasis(t *testing.T) {
	g := settlementParent(t, "G", "origin", 100)
	b := settlementChild(t, "B", treeChild, "origin", 100)
	c := settlementChild(t, "C", treeOther, "origin", 100)
	exec := b[0].Candidate
	if len(b) != 1 || exec.Kind != codexExecution || exec.Model != "gpt-5.4" || exec.Index != 1 || exec.Pair != "" ||
		exec.Facts == nil || exec.Facts.ExecutedTier != "" || exec.Facts.Pricing == nil || exec.Facts.Pricing.ActualModel != "" ||
		exec.Facts.ContextInputTokens != nil || exec.Facts.InputTokens == nil {
		t.Fatal("fixture lacks a priced, indexed execution")
	}
	// The request facts of exec with some fields changed. A nil count or an
	// empty string is an absent field.
	factsWith := func(changes ...func(*RequestFacts)) *RequestFacts {
		f := *exec.Facts
		pricing := *f.Pricing
		f.Pricing = &pricing
		for _, change := range changes {
			change(&f)
		}
		return &f
	}
	count := func(n int64) *int64 { return &n }
	actualModel := func(m string) func(*RequestFacts) { return func(f *RequestFacts) { f.Pricing.ActualModel = m } }
	tier := func(v string) func(*RequestFacts) { return func(f *RequestFacts) { f.ExecutedTier = v } }
	contextTokens := func(n int64) func(*RequestFacts) { return func(f *RequestFacts) { f.ContextInputTokens = count(n) } }
	inputTokens := func(n int64) func(*RequestFacts) { return func(f *RequestFacts) { f.InputTokens = count(n) } }
	alternative := func(change func(*codexResponseCandidate)) codexResponseCandidate {
		alt := exec
		change(&alt)
		return alt
	}
	withFacts := func(f *RequestFacts) codexResponseCandidate {
		return alternative(func(alt *codexResponseCandidate) { alt.Facts = f })
	}
	noModel := alternative(func(alt *codexResponseCandidate) { alt.Model = "" })
	otherModel := alternative(func(alt *codexResponseCandidate) { alt.Model = "gpt-5.5" })
	early := alternative(func(alt *codexResponseCandidate) { alt.Model, alt.Index = "", 0 })
	noFacts := withFacts(nil)
	// Each of these has just one of the model, the turn and the facts.
	onlyModel := alternative(func(alt *codexResponseCandidate) { alt.Facts, alt.Index = nil, 0 })
	onlyTurn := alternative(func(alt *codexResponseCandidate) { alt.Model, alt.Facts = "", nil })
	onlyFacts := alternative(func(alt *codexResponseCandidate) { alt.Model, alt.Index = "", 0 })
	unindexed := alternative(func(alt *codexResponseCandidate) { alt.Index = 0 })
	// A second real turn. Zero is the "no turn" value, covered by unindexed.
	reindexed := alternative(func(alt *codexResponseCandidate) { alt.Index = exec.Index + 1 })
	paired := alternative(func(alt *codexResponseCandidate) { alt.Pair, alt.Corroborated = "dual", true })
	pairedReindexed := alternative(func(alt *codexResponseCandidate) {
		alt.Pair, alt.Corroborated, alt.Index = "dual", true, exec.Index+1
	})
	actual, otherActual := withFacts(factsWith(actualModel("gpt-5.5"))), withFacts(factsWith(actualModel("gpt-5.6")))
	fast, slow := withFacts(factsWith(tier("priority"))), withFacts(factsWith(tier("flex")))
	// Codex selects the long-context price from these two counts alone
	// (catalog_pricing.go billingTokens), so each is a pricing input.
	longContext, longerContext := withFacts(factsWith(contextTokens(300000))), withFacts(factsWith(contextTokens(400000)))
	moreInput := withFacts(factsWith(inputTokens(*exec.Facts.InputTokens + 1)))
	// The other pricing evidence: a list that is empty or absent is missing,
	// and a flag has no missing value.
	eligibility := func(v ...string) func(*RequestFacts) { return func(f *RequestFacts) { f.Pricing.Eligibility = v } }
	chatgpt := func(f *RequestFacts) { f.Pricing.ChatGPT = true }
	eligible, otherEligible := withFacts(factsWith(eligibility("plus"))), withFacts(factsWith(eligibility("pro")))
	subscribed := withFacts(factsWith(chatgpt))
	// Independent of the helper under test: the request facts minus the
	// private settlement envelope.
	plain := func(f *RequestFacts) RequestFacts {
		v := *f
		v.codexResponse = nil
		return v
	}
	digest := codexDigest("response")
	// facts is the expected request facts, nil for the reset base facts.
	type want struct {
		scope, path, model string
		index              int
		facts              *RequestFacts
	}
	known := func(model string, index int, facts *RequestFacts) want {
		return want{codexExecution, "B", model, index, facts}
	}
	conflict := known("", exec.Index, nil)
	one := [][]codexEvidenceMember{g}
	for _, tc := range []struct {
		name         string
		others       [][]codexEvidenceMember
		alternatives []codexResponseCandidate
		want         want
	}{
		// A missing model, turn or fact takes the value of the other copy.
		{"execution model", one, []codexResponseCandidate{exec, noModel}, known("gpt-5.4", 1, exec.Facts)},
		{"execution before turn context", one, []codexResponseCandidate{exec, early}, known("gpt-5.4", 1, exec.Facts)},
		{"execution facts", one, []codexResponseCandidate{exec, noFacts}, known("gpt-5.4", 1, exec.Facts)},
		{"execution turn index", one, []codexResponseCandidate{exec, unindexed}, known("gpt-5.4", 1, exec.Facts)},
		{"execution pricing content", one, []codexResponseCandidate{exec, actual}, known("gpt-5.4", 1, factsWith(actualModel("gpt-5.5")))},
		{"execution tier", one, []codexResponseCandidate{exec, fast}, known("gpt-5.4", 1, factsWith(tier("priority")))},
		{"execution context input", one, []codexResponseCandidate{exec, longContext}, known("gpt-5.4", 1, factsWith(contextTokens(300000)))},
		{"execution eligibility", one, []codexResponseCandidate{exec, eligible}, known("gpt-5.4", 1, factsWith(eligibility("plus")))},
		{"control pairing only", one, []codexResponseCandidate{exec, paired}, known("gpt-5.4", 1, exec.Facts)},
		{"three agreeing on price", one, []codexResponseCandidate{exec, paired, unindexed}, known("gpt-5.4", 1, exec.Facts)},
		{"three copies with one field each", one, []codexResponseCandidate{onlyModel, onlyTurn, onlyFacts}, known("gpt-5.4", 1, exec.Facts)},
		{"three facts on different fields", one, []codexResponseCandidate{exec, fast, longContext},
			known("gpt-5.4", 1, factsWith(tier("priority"), contextTokens(300000)))},
		{"three missing and one value", one, []codexResponseCandidate{noModel, exec, paired}, known("gpt-5.4", 1, exec.Facts)},
		// Two present, different values.
		{"model conflict", one, []codexResponseCandidate{exec, otherModel}, conflict},
		{"model conflict beside a missing model", one, []codexResponseCandidate{noModel, exec, otherModel}, conflict},
		{"model conflict is final", one, []codexResponseCandidate{exec, otherModel, paired}, conflict},
		{"execution input tokens", one, []codexResponseCandidate{exec, moreInput}, conflict},
		{"input tokens conflict is final", one, []codexResponseCandidate{exec, moreInput, paired}, conflict},
		{"pricing content conflict", one, []codexResponseCandidate{actual, otherActual}, conflict},
		{"tier conflict", one, []codexResponseCandidate{fast, slow}, conflict},
		{"context input conflict", one, []codexResponseCandidate{longContext, longerContext}, conflict},
		{"eligibility conflict", one, []codexResponseCandidate{eligible, otherEligible}, conflict},
		{"channel flag conflict", one, []codexResponseCandidate{exec, subscribed}, conflict},
		// The turn is its own field. Two different turns confirm none and
		// leave the pricing basis alone.
		{"execution turn index distinct", one, []codexResponseCandidate{exec, reindexed}, known("gpt-5.4", 0, exec.Facts)},
		{"three turns, one missing", one, []codexResponseCandidate{unindexed, exec, reindexed}, known("gpt-5.4", 0, exec.Facts)},
		{"turn conflict is final", one, []codexResponseCandidate{exec, reindexed, pairedReindexed}, known("gpt-5.4", 0, exec.Facts)},
		// An unplaced response takes the model that all possible executions
		// share. An execution whose copy lacks it adds no counterexample,
		// while two executions with different models do.
		{"unplaced model", [][]codexEvidenceMember{g, c}, []codexResponseCandidate{exec, noModel}, want{"unplaced", "G", "gpt-5.4", 0, nil}},
		{"unplaced model conflict", [][]codexEvidenceMember{g, c}, []codexResponseCandidate{exec, otherModel}, want{"unplaced", "G", "", 0, nil}},
		{"unplaced model conflict beside a missing model", [][]codexEvidenceMember{g, c}, []codexResponseCandidate{noModel, exec, otherModel}, want{"unplaced", "G", "", 0, nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, alt := range tc.alternatives {
				if newCodexMember(digest, alt, "", "", b[0].Usage).ID != newCodexMember(digest, exec, "", "", b[0].Usage).ID {
					t.Fatal("alternatives no longer share one member")
				}
			}
			// The compatibility list is a settlement envelope. The read view
			// drops it before projecting, so compare what pricing consumes.
			priced := func(out codexSettlement) []Event {
				events := slices.Clone(out.Events)
				for i, e := range events {
					facts, r := *e.Facts, *e.Facts.codexResponse
					r.Representations = nil
					facts.codexResponse = &r
					events[i].Facts = &facts
				}
				return events
			}
			orders := candidateOrders(tc.alternatives)
			var first codexSettlement
			for i, alternatives := range orders {
				in := codexSettlementInput{Digest: digest, Mode: codexSnapshotRead, ByteLimit: 8 << 20, StepLimit: 100000}
				for _, source := range tc.others {
					in.Snapshot.Unassigned = append(in.Snapshot.Unassigned, source...)
				}
				in.Snapshot.Conflicts = map[string][]codexResponseCandidate{codexEvidenceSlot(digest, exec): alternatives}
				out := settlementRun(t, in)
				if len(out.Events) != 1 {
					t.Fatalf("order %d: want one occurrence, got %+v", i, out.Events)
				}
				e := out.Events[0]
				r := e.Facts.codexResponse
				if r.Scope != tc.want.scope || e.SourcePath != tc.want.path || !r.Measured || r.Warning != "" && tc.want.scope == codexExecution ||
					e.Tokens["input_tokens"] != 100 || out.Values[e.Key].Input != 100 || out.Carrier[e.Key] == "" {
					t.Fatalf("order %d: lost the agreed amount, position or carrier: %+v (%+v)", i, e, r)
				}
				if e.TurnIndex != tc.want.index {
					t.Fatalf("order %d: turn index %d, want %d", i, e.TurnIndex, tc.want.index)
				}
				wantFacts := RequestFacts{Source: "codex_jsonl", ObservedAt: e.EventAt, Association: "rollout_response"}
				if tc.want.facts != nil {
					wantFacts = plain(tc.want.facts)
				}
				if e.Model != tc.want.model || !reflect.DeepEqual(plain(e.Facts), wantFacts) {
					t.Fatalf("order %d: wrong pricing basis: model %q, facts %+v; want model %q, facts %+v", i, e.Model, plain(e.Facts), tc.want.model, wantFacts)
				}
				if i == 0 {
					first = out
				} else if !reflect.DeepEqual(priced(out), priced(first)) || !reflect.DeepEqual(out.Carrier, first.Carrier) || !reflect.DeepEqual(out.Values, first.Values) {
					t.Fatalf("order %d changed the projection", i)
				}
			}
			if len(orders) < 2 {
				t.Fatal("no alternative order was tried")
			}
		})
	}
}

// The turn index is reconciled for every pair of copies, not only when the
// copies agree on the amount, the owner and the carrier. A conflict in the
// amount or in the owner leaves the response without a confirmed price, but
// the turn is a separate result field: a copy without a turn takes the turn
// of the other, and copies that name different turns give no confirmed turn,
// whichever copy was read first.
func TestGuardianSettlementConflictingCopiesTurnIndexAcrossBranches(t *testing.T) {
	g := settlementParent(t, "G", "origin", 100)
	b := settlementChild(t, "B", treeChild, "origin", 100)
	exec := b[0].Candidate
	if len(b) != 1 || exec.Kind != codexExecution || exec.Index != 1 || exec.Usage == nil {
		t.Fatal("fixture lacks an indexed execution")
	}
	// Same slot and event key, but a different amount.
	moreTokens := func(index int) codexResponseCandidate {
		alt, usage := exec, *exec.Usage
		usage.Input++
		alt.Usage, alt.Index = &usage, index
		return alt
	}
	// Same slot and event key, but another owning thread, so the response is
	// no longer placed.
	otherOwner := func(index int) codexResponseCandidate {
		alt := exec
		alt.Thread, alt.Index = treeOther, index
		return alt
	}
	digest := codexDigest("response")
	for _, tc := range []struct {
		name         string
		alternatives []codexResponseCandidate
		scope        string
		measured     bool
		index        int
	}{
		{"amount conflict, different turns", []codexResponseCandidate{exec, moreTokens(exec.Index + 1)}, codexExecution, false, 0},
		{"amount conflict, no turn on one copy", []codexResponseCandidate{exec, moreTokens(0)}, codexExecution, false, exec.Index},
		{"amount conflict, same turn", []codexResponseCandidate{exec, moreTokens(exec.Index)}, codexExecution, false, exec.Index},
		{"owner conflict, different turns", []codexResponseCandidate{exec, otherOwner(exec.Index + 1)}, "unplaced", true, 0},
		{"owner conflict, no turn on one copy", []codexResponseCandidate{exec, otherOwner(0)}, "unplaced", true, exec.Index},
		{"owner conflict, same turn", []codexResponseCandidate{exec, otherOwner(exec.Index)}, "unplaced", true, exec.Index},
	} {
		t.Run(tc.name, func(t *testing.T) {
			orders := candidateOrders(tc.alternatives)
			if len(orders) < 2 {
				t.Fatal("no alternative order was tried")
			}
			var first codexSettlement
			for i, alternatives := range orders {
				in := codexSettlementInput{Digest: digest, Mode: codexSnapshotRead, ByteLimit: 8 << 20, StepLimit: 100000}
				in.Snapshot.Unassigned = slices.Clone(g)
				in.Snapshot.Conflicts = map[string][]codexResponseCandidate{codexEvidenceSlot(digest, exec): alternatives}
				out := settlementRun(t, in)
				if len(out.Events) != 1 {
					t.Fatalf("order %d: want one occurrence, got %+v", i, out.Events)
				}
				e := out.Events[0]
				r := e.Facts.codexResponse
				if r.Scope != tc.scope || r.Warning != codexResponseConflict || r.Measured != tc.measured || e.Model != "" {
					t.Fatalf("order %d: wrong conflict result: scope %q warning %q measured %v model %q", i, r.Scope, r.Warning, r.Measured, e.Model)
				}
				// The amount conflict removes the tokens, the owner conflict
				// keeps the agreed amount. Neither depends on the turn.
				if tc.measured && (e.Tokens["input_tokens"] != 100 || out.Values[e.Key].Input != 100) ||
					!tc.measured && (len(e.Tokens) != 0 || len(out.Values) != 0) {
					t.Fatalf("order %d: tokens %v values %v, want measured %v", i, e.Tokens, out.Values, tc.measured)
				}
				if e.TurnIndex != tc.index {
					t.Fatalf("order %d: turn index %d, want %d", i, e.TurnIndex, tc.index)
				}
				if i == 0 {
					first = out
				} else if !reflect.DeepEqual(out.Values, first.Values) || !reflect.DeepEqual(out.Carrier, first.Carrier) {
					// SessionID is not compared: an owner conflict keeps the
					// owner of the first copy read, which is a separate matter.
					t.Fatalf("order %d changed the projection", i)
				}
			}
		})
	}
}

func TestGuardianParentTurnKeys(t *testing.T) {
	b, c := settlementChild(t, "B", treeChild, "t1", 200), settlementChild(t, "C", treeOther, "t2", 42)
	first, second := settlementParent(t, "G1", "t1", 200), settlementParent(t, "G2", "t2", 42)
	initial := settlementInput(codexSettlement{}, b, first)
	short := codexLedgerKey(initial.Digest, codexGuardian, treeParent)
	one := settlementRun(t, initial)
	if e := settlementCheck(t, one, codexExecution, "B", 200); e.Key != short {
		t.Fatal(e.Key)
	}
	enc := base64.RawURLEncoding.EncodeToString
	key := func(turn string) string {
		return codexResponsePrefix + initial.Digest + ":guardian-turn-v1:" + enc([]byte(treeParent)) + ":" + enc([]byte(turn))
	}
	check := func(out codexSettlement, owner1, owner2, k1, k2 string) {
		t.Helper()
		if len(out.Events) != 2 || len(out.Groups) != 2 {
			t.Fatalf("lost occurrence: %+v", out.Events)
		}
		for _, e := range out.Events {
			switch e.Key {
			case k1:
				if e.SourcePath != owner1 || e.Tokens["input_tokens"] != 200 {
					t.Fatalf("first owner %+v", e)
				}
			case k2:
				if e.SourcePath != owner2 || e.Tokens["input_tokens"] != 42 {
					t.Fatalf("second owner %+v", e)
				}
			default:
				t.Fatal(e.Key)
			}
		}
	}
	in := settlementInput(one, c, second)
	both := settlementRun(t, in)
	check(both, "B", "C", key("t1"), key("t2"))
	if both.Previous[key("t1")] != short || both.Previous[key("t2")] != "" || settlementVotes(both, codexGuardianVote, codexConfirmed) != 2 {
		t.Fatal("wrong owner or dependencies")
	}
	reversed := settlementInput(codexSettlement{}, b, c, first, second)
	slices.Reverse(reversed.Added)
	again := settlementRun(t, reversed)
	if !reflect.DeepEqual(again.Events, both.Events) || !reflect.DeepEqual(again.Groups, both.Groups) {
		t.Fatal("order changed settlement")
	}
	in = settlementInput(both)
	settlementMissing(&in, first)
	check(settlementRun(t, in), "B", "C", key("t1"), key("t2"))
	in = settlementInput(both)
	in.Snapshot.Revoked = []string{b[0].ID}
	changed := settlementRun(t, in)
	check(changed, "G1", "C", key("t1"), key("t2"))
	check(settlementRun(t, settlementInput(changed)), "G1", "C", key("t1"), key("t2"))
	if changed.Previous[key("t1")] != "" {
		t.Fatal("moved charge inherited execution")
	}

	// This shared response ID across turns comes solely from the interface
	// contract. Replay the same B-only revocation through a source commit.
	// Resume from serialized groups and surviving source identities.
	source := in
	source.Mode = codexSourceObservation
	partial := settlementRun(t, source)
	check(partial, "G1", "C", key("t1"), key("t2"))
	rows, err := encodeCodexEvidence(in.Digest, partial.Events, partial.Groups)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := decodeCodexEvidence(in.Digest, rows, func(candidate codexResponseCandidate) codexEvidenceOrigin {
		slot := codexEvidenceSlot(in.Digest, candidate)
		for _, m := range []codexEvidenceMember{first[0], c[0], second[0]} {
			if m.Slot == slot {
				return codexEvidenceOrigin{Generation: m.Generation, Boundary: m.Boundary}
			}
		}
		t.Fatalf("unexpected source after revocation: %s", candidate.Source)
		return codexEvidenceOrigin{}
	})
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Incomplete || !slices.ContainsFunc(snapshot.Groups, func(g codexEvidenceGroup) bool { return g.Pending }) {
		t.Fatal("source publication lost evidence or prematurely completed the digest")
	}
	finish := settlementInput(codexSettlement{Groups: snapshot.Groups})
	finish.Snapshot = snapshot
	resumed := settlementRun(t, finish)
	check(resumed, "G1", "C", key("t1"), key("t2"))
	for _, e := range resumed.Events {
		r := e.Facts.codexResponse
		if !r.Measured || r.Warning != "" || (r.Scope == codexGuardian) != (e.SourcePath == "G1") {
			t.Fatalf("wrong attribution after finalization: %s %s %s", e.SourcePath, r.Scope, r.Warning)
		}
	}
	if settlementVotes(resumed, codexGuardianVote, codexConfirmed) != 1 ||
		!reflect.DeepEqual(resumed.Groups, changed.Groups) || !reflect.DeepEqual(resumed.Events, changed.Events) {
		t.Fatal("source finalization changed the independent partition, proof or event")
	}
	in.Snapshot.Revoked = []string{first[0].ID}
	split := settlementRun(t, in)
	check(split, "B", "C", codexLedgerKey(in.Digest, codexExecution, treeChild), short)
	if split.Previous[short] != key("t2") {
		t.Fatal("short key inherited wrong execution")
	}
	in.Snapshot.Revoked = append(in.Snapshot.Revoked, b[0].ID)
	if e := settlementCheck(t, settlementRun(t, in), codexExecution, "C", 42); e.Key != short {
		t.Fatal(e.Key)
	}
}

func testSettlementLegacyZero(t *testing.T) {
	// The pre-upgrade writer stores nil Facts when one of two zero-valued
	// counters was null. It does not say which one. The newly observed
	// local raw100 is independent of the old pair.
	lines := guardianChildLines(t, treeChild, treeParent, "response", "origin", 200)
	lines[3] = treeUsage(t, treeChild, treeParent, "execution-turn", "origin", "response", "gpt-5.4", treeTokens(200, 0, 10), nil)
	c := settlementSource(t, "C", lines...)
	raw := treeJSON(t, treeAt, "event_msg", map[string]any{"type": "raw_response_completed", "response_id": "response", "token_usage": treeTokens(100, 10, 10)})
	b := settlementSource(t, "B", append(guardianChildLines(t, treeChild, treeParent, "response", "origin", 100), raw)...)
	for _, nullKey := range []string{"cached_input_tokens", "cache_write_input_tokens", ""} {
		usage := treeTokens(200, 0, 10)
		if nullKey != "" {
			usage[nullKey] = nil
		}
		line := treeJSON(t, treeAt, "event_msg", map[string]any{"type": "raw_response_completed", "response_id": "response", "guardian": map[string]any{"parent_turn_id": "origin", "model": "gpt-5.4"}, "token_usage": usage})
		g := settlementSource(t, "G", treeMeta(t, treeParent, treeParent, nil), line)
		in := settlementInput(codexSettlement{}, b)
		old := settleCodexResponse(in.Digest, []codexResponseCandidate{c[0].Candidate, g[0].Candidate})
		if len(old) != 1 {
			t.Fatal("old pair not admitted")
		}
		facts, err := encodeRequestFacts(old[0])
		if err != nil {
			t.Fatal(err)
		}
		in.Snapshot, err = decodeCodexEvidence(in.Digest, []codexEvidenceRow{{Key: old[0].Key, Raw: []byte(facts.String)}}, guardianLegacyOrigin)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range in.Snapshot.Unassigned {
			if m.Candidate.Kind == codexGuardian {
				if nullKey != "" && m.Usage.NullOneOf != codexCacheBits {
					t.Fatalf("missing joint constraint %+v", m.Usage)
				}
				in.State[m.ID] = codexMissing
			}
		}
		out := settlementRun(t, in)
		want := int64(100)
		if nullKey == "" {
			want = 0
		}
		settlementCheck(t, out, codexExecution, "", want)
	}
}
