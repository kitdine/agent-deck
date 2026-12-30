package usage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestCodexResponseNoWithdrawalAfterTruncateAndLateGuardian(t *testing.T) {
	for _, variant := range []string{"equal Guardian", "zero Guardian", "conflicting Guardian", "unlinked Guardian", "raw proof", "invalid Guardian"} {
		t.Run(variant, func(t *testing.T) {
			root := t.TempDir()
			s := openIdentityService(t, root)
			child, parent := treePath(s, "child"), treePath(s, "parent")
			const response, turn = "historical-response", "requesting-turn"
			full := guardianChildLines(t, treeChild, treeParent, response, turn, 100)
			if variant == "raw proof" {
				full[0] = treeMeta(t, treeChild, treeChild, nil)
				full[3] = treeUsage(t, treeChild, treeChild, "execution-turn", turn, response, "gpt-5.4", treeTokens(100, 10, 10), nil)
			}
			writeSource(t, child, full...)
			scanFacts(t, s)
			before := treeLedger(t, s)
			if len(before) != 1 || !before[0].measured || before[0].input != 100 {
				t.Fatalf("initial ledger: %+v", before)
			}
			key := before[0].key
			identityExec(t, s, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact,ambiguity_reason)
			  VALUES(81,'codex','official','1','2026-11-12T02:59:00Z','2026-11-12T03:01:00Z',1,'');
			  INSERT INTO usage_run_bindings(event_key,run_id) VALUES(?,81)`, key)
			source := sourceid.PathKey(sourceid.Codex, sourceid.Transcript, child)
			history := sourceid.Detached(source).Stored
			assertHistorical := func() {
				t.Helper()
				rows := treeLedger(t, s)
				if len(rows) != 1 || rows[0].key != key || !rows[0].measured ||
					rows[0].input != 100 || rows[0].output != 10 || rows[0].owner != treeChild ||
					rows[0].model != "gpt-5.4" || rows[0].scope != codexExecution {
					t.Fatalf("lost or duplicated execution: %+v", rows)
				}
				if n := identityCount(t, s, "SELECT count(*) FROM usage_events WHERE event_key=? AND source_path=?", key, history); n != 1 {
					t.Fatalf("detached execution count = %d", n)
				}
				if n := identityCount(t, s, "SELECT count(*) FROM usage_run_bindings WHERE event_key=? AND run_id=81", key); n != 1 {
					t.Fatalf("detaching changed the verified run binding: %d", n)
				}
			}
			// A parser upgrade and a physical truncation can arrive together.
			identityExec(t, s, "UPDATE usage_source_files SET parser_version=? WHERE path=?", ParserVersion-1, child)
			prefix := slices.Clone(full[:3])
			if variant == "raw proof" {
				prefix = append(prefix, treeJSON(t, treeAt, "event_msg", map[string]any{
					"type": "raw_response_completed", "response_id": response, "token_usage": treeTokens(100, 10, 10),
				}))
			}
			writeSource(t, child, prefix...)
			scanFacts(t, s)
			assertHistorical()

			tx, err := s.Store.DB.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, lookup := range []struct {
				path         string
				alternatives bool
			}{{child, false}, {child, true}, {history, true}} {
				digests, err := codexDigestsForSource(t.Context(), tx, lookup.path, lookup.alternatives)
				if err != nil || !slices.Contains(digests, codexDigest(response)) {
					tx.Rollback()
					t.Fatalf("digest lookup from %q (alternatives=%t): %v %v", lookup.path, lookup.alternatives, digests, err)
				}
			}
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}

			wantedPending := 1
			if variant != "raw proof" {
				at, vector := turn, treeTokens(100, 10, 10)
				switch variant {
				case "zero Guardian":
					vector = treeTokens(0, 0, 0)
				case "conflicting Guardian":
					vector = treeTokens(120, 10, 10)
				case "unlinked Guardian":
					at = "other-turn"
				case "equal Guardian":
					wantedPending = 0
				case "invalid Guardian":
					delete(vector, "output_tokens")
					wantedPending = 0
				}
				writeSource(t, parent, treeMeta(t, treeParent, treeParent, nil),
					treeJSON(t, treeAt, "event_msg", map[string]any{"type": "raw_response_completed", "response_id": response,
						"guardian": map[string]any{"parent_turn_id": at, "incomplete_error": true}, "token_usage": vector}))
				scanFacts(t, s)
				assertHistorical()
			}
			if n := identityCount(t, s, "SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'"); n != wantedPending {
				t.Fatalf("%s recorded %d pending observations, want %d", variant, n, wantedPending)
			}
			if variant == "raw proof" {
				if n := identityCount(t, s, `SELECT count(*) FROM usage_request_facts f, json_each(f.facts_json,
				    '$.codex_rollout.active_representations') r WHERE json_extract(r.value,'$.Kind')='raw_proof'`); n != 1 {
					t.Fatalf("active raw proof count = %d", n)
				}
			}

			if err := s.Store.Close(); err != nil {
				t.Fatal(err)
			}
			s = openIdentityService(t, root)
			reads := 0
			open := s.Open
			s.Open = func(path string) (SourceFile, error) {
				reads++
				return open(path)
			}
			if result := scanFacts(t, s); reads != 0 || result["imported"]+result["updated"]+result["replaced"] != 0 {
				t.Fatalf("unchanged replay read %d bodies, counters %v", reads, result)
			}

			// An equal copy can claim the same event even after the executor's
			// old path disappeared. The raw or Guardian observation adds no usage.
			copy := treePath(s, "restored-copy")
			writeSource(t, copy, full...)
			scanFacts(t, s)
			rows := treeLedger(t, s)
			if len(rows) == 0 || !slices.ContainsFunc(rows, func(r treeReadRow) bool {
				return r.key == key && r.measured && r.owner == treeChild && r.input == 100
			}) || identityCount(t, s, "SELECT sum(input_tokens) FROM usage_events") != 100 {
				t.Fatalf("restored copy changed the counted execution: %+v", rows)
			}
			if n := identityCount(t, s, "SELECT count(*) FROM usage_events WHERE event_key=? AND source_path=?", key, copy); n != 1 {
				t.Fatalf("restored copy did not take the existing key: %d", n)
			}
			if n := identityCount(t, s, "SELECT count(*) FROM usage_run_bindings WHERE event_key=? AND run_id=81", key); n != 1 {
				t.Fatalf("restoring an equivalent copy changed the verified run binding: %d", n)
			}
			if variant == "raw proof" {
				if n := identityCount(t, s, "SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'"); n != 0 {
					t.Fatalf("equivalent execution left %d raw proof candidates pending", n)
				}
			}
		})
	}
}

func TestNativeNoWithdrawalTruncationKeepsTelemetryAndCountedSuffix(t *testing.T) {
	root := t.TempDir()
	s := openIdentityService(t, root)
	seedCountedRolloutOverlap(t, s)
	path := treePath(s, "rollout-2026-10-01T00-00-00-"+childThread)
	lines := []string{strings.TrimSpace(rolloutMeta(childThread))}
	for _, turn := range []struct {
		id     string
		second int
		input  int64
	}{{"a", 1, 10}, {"b", 6, 4}, {"c", 7, 3}} {
		lines = append(lines, legacyReplayStart(t, turn.id, turn.second), legacyReplayContext(t, turn.id),
			treeJSON(t, fmt.Sprintf("2026-10-01T00:00:%02dZ", turn.second), "token_usage_record", map[string]any{
				"thread_id": childThread, "session_id": childThread, "turn_id": turn.id,
				"response_id": "native-" + turn.id, "model": "gpt-5", "usage": treeTokens(turn.input, 0, 0),
			}))
	}
	writeSource(t, path, lines...)
	scanFacts(t, s)
	readKeys := func() []string {
		t.Helper()
		if got := identityCount(t, s, "SELECT sum(input_tokens) FROM usage_events"); got != 17 {
			t.Fatalf("counted telemetry and native usage = %d, want 17", got)
		}
		return tableRows(t, s, "SELECT event_key FROM usage_events ORDER BY event_key")
	}
	keys := readKeys()
	if len(keys) != 3 {
		t.Fatalf("want telemetry plus two native facts: %v", keys)
	}
	writeSource(t, path, lines[:len(lines)-3]...)
	scanFacts(t, s)
	if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE source_path GLOB 'detached:codex:*' AND input_tokens=3`); n != 1 {
		t.Fatalf("truncated suffix detached %d facts", n)
	}
	if err := s.Store.Close(); err != nil {
		t.Fatal(err)
	}
	s = openIdentityService(t, root)
	scanFacts(t, s)
	if got := readKeys(); !slices.Equal(got, keys) {
		t.Fatalf("truncation changed counted keys: %v -> %v", keys, got)
	}
	writeSource(t, path, lines...)
	scanFacts(t, s)
	if got := readKeys(); !slices.Equal(got, keys) {
		t.Fatalf("restoration changed counted keys: %v -> %v", keys, got)
	}
}

func TestClaudeNoWithdrawalReplayPreservesHistoryAndOriginalKey(t *testing.T) {
	s := identityService(t)
	path := filepath.Join(s.Home, ".claude", "projects", "active.jsonl")
	first := strings.TrimSuffix(claudeUsageLine, "\n")
	second := strings.Replace(claudeOtherCall(first, "m2"), "input_tokens\":10", "input_tokens\":20", 1)
	writeSource(t, path, first, second)
	scanFacts(t, s)
	before := tableRows(t, s, "SELECT event_key FROM usage_events ORDER BY event_key")
	writeSource(t, path, first)
	scanFacts(t, s)
	if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE source_path GLOB 'detached:claude:*'`); n != 1 {
		t.Fatalf("Claude truncation detached %d records", n)
	}
	if n := identityCount(t, s, "SELECT sum(input_tokens) FROM usage_events"); n != 30 {
		t.Fatalf("Claude truncation left %d input tokens", n)
	}
	writeSource(t, path, strings.Replace(first, "input_tokens\":10", "input_tokens\":1", 1))
	scanFacts(t, s)
	if n := identityCount(t, s, "SELECT sum(input_tokens) FROM usage_events"); n != 30 {
		t.Fatalf("older rewrite replaced confirmed usage with %d input tokens", n)
	}
	if n := identityCount(t, s, "SELECT count(*) FROM usage_correction_evidence WHERE kind='pending' AND client='claude'"); n != 1 {
		t.Fatalf("Claude conflict evidence count = %d", n)
	}
	if changes, warnings, err := s.Rebuild(t.Context()); err != nil || len(warnings) != 0 ||
		changes["imported"]+changes["updated"] != 0 || changes["replaced"] != 1 {
		t.Fatalf("forced replay changed the pending source: %v, %v, %v", changes, warnings, err)
	}
	if n := identityCount(t, s, "SELECT sum(input_tokens) FROM usage_events"); n != 30 {
		t.Fatalf("forced replay accepted the same unproved change: %d", n)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	scanFacts(t, s)
	copy := filepath.Join(s.Home, ".claude", "projects", "restored.jsonl")
	writeSource(t, copy, first, second)
	scanFacts(t, s)
	if got := tableRows(t, s, "SELECT event_key FROM usage_events ORDER BY event_key"); !slices.Equal(got, before) {
		t.Fatalf("restored Claude keys = %v, want %v", got, before)
	}
	for query, want := range map[string]int{
		"SELECT sum(input_tokens) FROM usage_events":                          30,
		"SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'": 0,
	} {
		if n := identityCount(t, s, query); n != want {
			t.Fatalf("%s = %d, want %d", query, n, want)
		}
	}
	if result, warnings, err := s.Rebuild(t.Context()); err != nil || len(warnings) > 0 ||
		result["imported"]+result["updated"] != 0 || result["replaced"] != 1 {
		t.Fatalf("identical forced replay: %v %v %v", result, warnings, err)
	}
}

func TestUsageReplayPendingClearsOnlyTheCapturedCandidate(t *testing.T) {
	s := identityService(t)
	ctx := t.Context()
	const inventory, path = "pending-evidence", "/fixture"
	var epoch int64
	if err := s.Store.DB.QueryRowContext(ctx, "SELECT epoch FROM derived_snapshot_generation WHERE singleton=1").Scan(&epoch); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.AcceptInventory(ctx, inventory, epoch, []store.InventorySource{
		{Path: path, Identity: "verified", End: 3},
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	scope := store.UsageEvidenceScope{Client: sourceid.Codex, Thread: childThread, RangeEnd: 3}
	pending := store.PendingUsageEvidence{UsageEvidenceScope: scope, SourcePath: path, RecordFamily: "codex_legacy",
		CandidateKey: "one", OldKeys: []string{"already-counted"}, ProofRevision: 1}
	if err := store.PutPendingUsageEvidence(ctx, tx, pending); err != nil {
		t.Fatal(err)
	}
	pending.CandidateKey, pending.RangeStart = "two", 1
	if err := store.PutPendingUsageEvidence(ctx, tx, pending); err != nil {
		t.Fatal(err)
	}
	entries, err := store.FindPendingUsageEvidence(ctx, tx, scope, "already-counted")
	if err != nil || len(entries) != 2 {
		t.Fatalf("candidates by old key: %v, %v", entries, err)
	}
	if err := store.CommitUsageSourceCoverage(ctx, tx, inventory, path, "verified", "codex", 3, 3); err != nil {
		t.Fatal(err)
	}
	if err := clearReplayEvidence(ctx, tx, "codex", inventory, "source_path=?", []any{pending.SourcePath},
		func(pos pendingReplayPosition) bool { return pos.candidate != "one" }); err != nil {
		t.Fatal(err)
	}
	pending.ProofRevision++
	if err := store.PutPendingUsageEvidence(ctx, tx, pending); err != nil {
		t.Fatal(err)
	}
	if err := store.ClearPendingUsageEvidence(ctx, tx, "codex", entries[1].Key, entries[1].Version); !errors.Is(err, store.ErrUsageEvidenceChanged) {
		t.Fatalf("stale evidence version cleared the candidate: %v", err)
	}
	left, err := store.FindPendingUsageEvidence(ctx, tx, scope, "already-counted")
	if err != nil || len(left) != 1 || left[0].CandidateKey != "two" {
		t.Fatalf("evidence after one resolution: %v, %v", left, err)
	}
	assertCoverage := func(want string) {
		t.Helper()
		var offset int
		var state string
		err := tx.QueryRowContext(ctx, "SELECT committed_end,state FROM source_domain_checkpoints WHERE inventory_id=?", inventory).
			Scan(&offset, &state)
		if err != nil || offset != 3 || state != want {
			t.Fatalf("coverage after proof = %d/%s, want 3/%s: %v", offset, state, want, err)
		}
	}
	assertCoverage("failed")
	if err := clearReplayEvidence(ctx, tx, "codex", inventory, "source_path=?", []any{path},
		func(pendingReplayPosition) bool { return false }); err != nil {
		t.Fatal(err)
	}
	assertCoverage("complete")
}

func TestLegacyReplayOverlapUsesUnchangedAnchors(t *testing.T) {
	prior := []replayUsageFact{
		{key: "a", session: "s", turn: "t", source: "p", offset: 2},
		{key: "missing", session: "s", turn: "t", source: "p", offset: 4},
		{key: "b", session: "s", turn: "t", source: "p", offset: 6},
		{key: "c", session: "s", turn: "t", source: "p", offset: 8},
	}
	event := func(key string, offset int64) Event {
		return Event{Key: key, SessionID: "s", EventID: "t", SourcePath: "p", SourceOffset: offset}
	}
	inside, outside := event("inside", 15), event("outside", 25)
	events := []Event{event("a", 10), inside, event("b", 20), outside, event("c", 30)}
	got := replayOverlapByTurn(prior, events, "p")
	if old := got[replayPosition(inside, "codex_legacy")]; !slices.Equal(old, []string{"missing"}) {
		t.Fatalf("affected range refers to %v", old)
	}
	if old := got[replayPosition(outside, "codex_legacy")]; len(old) != 0 {
		t.Fatalf("independently anchored range was held with %v", old)
	}
}

func TestLegacyNoWithdrawalReplayHoldsOnlyUnprovedUsage(t *testing.T) {
	s := identityService(t)
	path := treePath(s, "legacy-rewrite")
	a, b := treeContext(t, "a", "a", "gpt-5.4"), treeContext(t, "b", "b", "gpt-5.4")
	c, d := treeContext(t, "c", "c", "gpt-5.4"), treeContext(t, "d", "d", "gpt-5.4")
	meta := treeMeta(t, treeParent, treeParent, nil)
	writeSource(t, path, meta, a, treeLegacy(t, treeTokens(10, 0, 0), treeTokens(10, 0, 0)),
		b, treeLegacy(t, treeTokens(4, 0, 0), treeTokens(14, 0, 0)))
	scanFacts(t, s)
	before := tableRows(t, s, "SELECT event_key FROM usage_events ORDER BY event_key")
	writeSource(t, path, meta, a, treeLegacy(t, treeTokens(12, 0, 0), treeTokens(12, 0, 0)),
		c, treeLegacy(t, treeTokens(3, 0, 0), treeTokens(15, 0, 0)),
		d, treeLegacy(t, nil, treeTokens(18, 0, 0)))
	scanFacts(t, s)
	if n := identityCount(t, s, "SELECT sum(input_tokens) FROM usage_events"); n != 17 {
		t.Fatalf("rewrite left %d tokens, want the original 14 and independent 3", n)
	}
	if n := identityCount(t, s, "SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'"); n != 2 {
		t.Fatalf("wanted pending candidates for the affected turn and unproved cumulative gap, got %d", n)
	}
	for _, key := range before {
		if n := identityCount(t, s, "SELECT count(*) FROM usage_events WHERE event_key=? AND source_path GLOB 'detached:codex:*'", key); n != 1 {
			t.Fatalf("lost detached record %q", key)
		}
	}
	appendSource(t, path, treeContext(t, "e", "e", "gpt-5.4"), treeLegacy(t, treeTokens(2, 0, 0), treeTokens(20, 0, 0)))
	if changes := scanFacts(t, s); changes["imported"] != 1 || identityCount(t, s, "SELECT sum(input_tokens) FROM usage_events") != 19 {
		t.Fatalf("independent append after semantic conflict: %v", changes)
	}
}

func TestReplayLateDualWriteProofResolvesWithoutRecounting(t *testing.T) {
	s := identityService(t)
	path := treePath(s, "late-dual")
	meta, turn := treeMeta(t, treeParent, treeParent, nil), treeContext(t, "turn", "turn", "gpt-5.4")
	u := treeTokens(10, 0, 1)
	legacy := treeLegacy(t, u, u)
	native := treeUsage(t, treeParent, treeParent, "turn", "turn", "dual", "gpt-5.4", u, u)
	writeSource(t, path, meta, turn, legacy)
	scanFacts(t, s)
	before := tableRows(t, s, "SELECT event_key FROM usage_events")
	if len(before) != 1 {
		t.Fatalf("initial keys: %v", before)
	}
	writeSource(t, path, meta, turn, native)
	scanFacts(t, s)
	if n := identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence WHERE kind='pending' AND record_family='codex_response'`); n != 1 {
		t.Fatalf("unproved replacement recorded %d pending observations", n)
	}
	if got := tableRows(t, s, "SELECT event_key FROM usage_events"); !slices.Equal(got, before) {
		t.Fatalf("unproved native observation changed the booked key: %v", got)
	}
	appendSource(t, path, legacy)
	scanFacts(t, s)
	key := codexLedgerKey(codexDigest("dual"), codexExecution, treeParent)
	if got := tableRows(t, s, "SELECT event_key FROM usage_events"); !slices.Equal(got, []string{key}) {
		t.Fatalf("late double-write proof failed to reuse the charge: %v", got)
	}
	if n := identityCount(t, s, "SELECT sum(input_tokens) FROM usage_events"); n != 10 {
		t.Fatalf("proved replacement counted %d tokens", n)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence WHERE kind='alias' AND evidence_key=? AND canonical_key=?`, before[0], key); n != 1 {
		t.Fatalf("proved pair recorded %d aliases", n)
	}
	if n := identityCount(t, s, "SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'"); n != 0 {
		t.Fatalf("proof left %d stale pending candidates", n)
	}
	writeSource(t, path, meta, turn, legacy)
	scanFacts(t, s)
	if got := tableRows(t, s, "SELECT event_key FROM usage_events"); !slices.Equal(got, []string{key}) {
		t.Fatalf("old alias was counted again: %v", got)
	}
}

func TestClaudeReplayUsesFinalMessageRevision(t *testing.T) {
	s := identityService(t)
	path := filepath.Join(s.Home, ".claude", "projects", "revision.jsonl")
	first := strings.TrimSpace(claudeUsageLine)
	final := strings.NewReplacer("00:00:00Z", "00:00:01Z", `"output_tokens":1`, `"output_tokens":3`).Replace(first)
	writeSource(t, path, first)
	scanFacts(t, s)
	appendSource(t, path, final)
	if changes := scanFacts(t, s); changes["updated"] != 1 || changes["imported"] != 0 {
		t.Fatalf("append did not revise the one message: %v", changes)
	}
	if n := identityCount(t, s, "SELECT sum(output_tokens) FROM usage_events"); n != 3 {
		t.Fatalf("revised output = %d", n)
	}
	if changes, warnings, err := s.Rebuild(t.Context()); err != nil || len(warnings) != 0 ||
		changes["imported"]+changes["updated"] != 0 || changes["replaced"] != 1 {
		t.Fatalf("identical replay changed its final message: %v, %v, %v", changes, warnings, err)
	}
}

func TestClaudeReplayReducesStreamedRevisionsBeforeComparison(t *testing.T) {
	first := strings.TrimSpace(claudeUsageLine)
	final := strings.NewReplacer("00:00:00Z", "00:00:01Z", `"output_tokens":1`, `"output_tokens":3`).Replace(first)
	m0 := claudeOtherCall(first, "m0")
	m9 := claudeOtherCall(first, "m9")
	for _, tc := range []struct {
		name           string
		initial, next  []string
		move, truncate bool
		input, output  int64
	}{
		{"rewrite existing message", []string{m0, first, final}, []string{first, final}, false, false, 20, 4},
		{"rewrite new message", []string{m0, m9}, []string{m0, first, final}, false, false, 30, 5},
		{"restore copy", []string{first, final}, []string{first, final}, true, false, 10, 3},
		{"restore detached suffix", []string{m0, first, final}, []string{first, final}, false, true, 20, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identityService(t)
			path := filepath.Join(s.Home, ".claude", "projects", "original.jsonl")
			writeSource(t, path, tc.initial...)
			scanFacts(t, s)
			switch {
			case tc.move:
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				scanFacts(t, s)
				path = filepath.Join(filepath.Dir(path), "restored.jsonl")
				writeSource(t, path, tc.next...)
			case tc.truncate:
				writeSource(t, path, m0)
				scanFacts(t, s)
				if got := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE event_id='m1' AND source_path GLOB 'detached:claude:*'`); got != 1 {
					t.Fatalf("truncation left %d detached m1 events, want 1", got)
				}
				appendSource(t, path, tc.next...)
			default:
				writeSource(t, path, tc.next...)
			}

			assertLedger := func(stage string) {
				t.Helper()
				var got store.UsageEvidenceVector
				err := s.Store.DB.QueryRow(`SELECT sum(input_tokens),sum(cached_input_tokens),sum(output_tokens),
				    sum(cache_read_tokens),sum(cache_creation_tokens),sum(cache_write_5m_tokens),sum(cache_write_1h_tokens),sum(cache_write_tokens)
				    FROM usage_events WHERE client='claude'`).Scan(&got.Input, &got.CachedInput, &got.Output,
					&got.Read, &got.Creation, &got.Write5m, &got.Write1h, &got.Write)
				want := store.UsageEvidenceVector{Input: tc.input, Output: tc.output}
				var output int
				eventErr := s.Store.DB.QueryRow(`SELECT output_tokens FROM usage_events WHERE client='claude' AND event_id='m1'`).Scan(&output)
				pending := identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence WHERE kind='pending' AND client='claude'`)
				if err != nil || eventErr != nil || got != want || output != 3 || pending != 0 {
					t.Errorf("%s: vector=%+v want %+v, m1 output=%d want 3, pending=%d want 0, errors=%v/%v",
						stage, got, want, output, pending, err, eventErr)
				}
			}
			scanFacts(t, s)
			assertLedger("scan")
			if _, warnings, err := s.Rebuild(t.Context()); err != nil || len(warnings) != 0 {
				t.Fatalf("rebuild: %v %v", warnings, err)
			}
			scanFacts(t, s)
			assertLedger("after rebuild")
		})
	}
}

func TestClaudeRebuildResolvesPreviouslyMisclassifiedRevision(t *testing.T) {
	for _, tc := range []struct {
		name           string
		earlyCommitted bool
		priorOffset    int
	}{
		{"final already committed", false, 0},
		{"intermediate previously committed", true, 0},
		{"intermediate moved by rewrite", true, len(claudeUsageLine)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identityService(t)
			path := filepath.Join(s.Home, ".claude", "projects", "rebuild.jsonl")
			first := strings.TrimSpace(claudeUsageLine)
			final := strings.NewReplacer("00:00:00Z", "00:00:01Z", `"output_tokens":1`, `"output_tokens":3`).Replace(first)
			writeSource(t, path, first, final)
			scanFacts(t, s)

			// Recreate the stored state left by publishing these revisions
			// separately during a rewrite.
			key := "claude:s1:m1"
			var checkpointHash string
			if err := s.Store.DB.QueryRow(`SELECT prefix_hash FROM usage_source_files WHERE path=?`, path).Scan(&checkpointHash); err != nil {
				t.Fatal(err)
			}
			candidateAt, candidateOutput, candidateOffset := "2026-10-01T00:00:00Z", int64(1), int64(0)
			if tc.earlyCommitted {
				identityExec(t, s, `UPDATE usage_events SET output_tokens=1,event_at=?,source_offset=? WHERE event_key=?`, candidateAt, tc.priorOffset, key)
				candidateAt, candidateOutput, candidateOffset = "2026-10-01T00:00:01Z", 3, int64(len(claudeUsageLine))
			}
			ctx := t.Context()
			tx, err := s.Store.DB.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if err := store.PutPendingUsageEvidence(ctx, tx, store.PendingUsageEvidence{
				UsageEvidenceScope: store.UsageEvidenceScope{Client: sourceid.Claude, Thread: "s1",
					RangeStart: candidateOffset, RangeEnd: candidateOffset + 1},
				CandidateKey: key, SourcePath: path, RecordFamily: "claude-message", OldKeys: []string{key},
				ReadGeneration: checkpointHash, ProofRevision: 1,
				Candidate: store.UsageEvidenceVector{
					Session: "s1", EventAt: candidateAt, Model: "claude-sonnet-4-5", Input: 10, Output: candidateOutput,
				},
			}); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}

			if _, warnings, err := s.Rebuild(ctx); err != nil || len(warnings) != 0 {
				t.Fatalf("rebuild: %v %v", warnings, err)
			}
			scanFacts(t, s)
			output := identityCount(t, s, "SELECT sum(output_tokens) FROM usage_events")
			pending := identityCount(t, s, "SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'")
			if output != 3 || pending != 0 {
				t.Fatalf("recovered output=%d want 3, pending=%d want 0", output, pending)
			}
		})
	}
}

func TestClaudeReplayReducesRevisionsBeforeFirstImportBlocks(t *testing.T) {
	s := identityService(t)
	path := filepath.Join(s.Home, ".claude", "projects", "original.jsonl")
	first := strings.TrimSpace(claudeUsageLine)
	final := strings.NewReplacer("00:00:00Z", "00:00:01Z", `"output_tokens":1`, `"output_tokens":3`).Replace(first)
	writeSource(t, path, first, final)
	scanFacts(t, s)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	scanFacts(t, s)

	lines := []string{first}
	for i := 0; i < writeTxRows; i++ {
		lines = append(lines, claudeOtherCall(first, fmt.Sprintf("other-%d", i)))
	}
	lines = append(lines, final)
	writeSource(t, filepath.Join(filepath.Dir(path), "restored.jsonl"), lines...)
	scanFacts(t, s)
	output := identityCount(t, s, "SELECT sum(output_tokens) FROM usage_events")
	pending := identityCount(t, s, "SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'")
	if output != writeTxRows+3 || pending != 0 {
		t.Fatalf("blocked publication output=%d want %d, pending=%d want 0", output, writeTxRows+3, pending)
	}
}

func TestClaudeReplayCompletesPreviouslyBookedStream(t *testing.T) {
	first, final := claudeStreamToolRecords()
	m0 := strings.Replace(claudeOtherCall(first, "m0"), `"content":[`, `"ignored_content":[`, 1)
	for _, tc := range []struct {
		name          string
		move, rewrite bool
		detach, split bool
		sameOutput    bool
		input, output int
	}{
		{name: "move partial charge", move: true, input: 10, output: 3},
		{name: "rewrite past partial charge", rewrite: true, input: 20, output: 4},
		{name: "restore detached partial charge", detach: true, input: 20, output: 4},
		{name: "move timestamp only", move: true, sameOutput: true, input: 10, output: 1},
		{name: "rewrite timestamp only", rewrite: true, sameOutput: true, input: 20, output: 2},
		{name: "truncate between snapshots then restore final", split: true, input: 20, output: 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identityService(t)
			path := filepath.Join(s.Home, ".claude", "projects", "a-original.jsonl")
			end := final
			if tc.sameOutput {
				end = strings.Replace(final, `"output_tokens":3`, `"output_tokens":1`, 1)
			}
			prefix := []string{m0, first}
			if tc.move {
				prefix = []string{first}
			}
			initial := prefix
			if tc.split {
				initial = append(slices.Clone(prefix), end)
			}
			writeSource(t, path, initial...)
			scanFacts(t, s)

			switch {
			case tc.move:
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				scanFacts(t, s)
				path = filepath.Join(filepath.Dir(path), "b-restored.jsonl")
				writeSource(t, path, first, end)
			case tc.rewrite:
				writeSource(t, path, first, end)
			case tc.detach:
				writeSource(t, path, m0)
				scanFacts(t, s)
				appendSource(t, path, first, end)
			case tc.split:
				writeSource(t, path, prefix...)
				scanFacts(t, s)
				appendSource(t, path, end)
			}

			assertState := func(stage string) {
				t.Helper()
				var input, output int
				var at string
				err := s.Store.DB.QueryRow(`SELECT sum(input_tokens),sum(output_tokens),max(event_at)
				    FROM usage_events WHERE client='claude'`).Scan(&input, &output, &at)
				pending := identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence WHERE client='claude' AND kind='pending'`)
				tools := identityCount(t, s, `SELECT count(*) FROM usage_tool_calls WHERE client='claude'`)
				if err != nil || input != tc.input || output != tc.output || at != "2026-10-01T00:00:01Z" || pending != 0 || tools != 2 {
					t.Errorf("%s: input/output=%d/%d want %d/%d, time=%s, pending=%d want 0, tools=%d want 2, err=%v",
						stage, input, output, tc.input, tc.output, at, pending, tools, err)
				}
			}
			scanFacts(t, s)
			assertState("scan")
			if _, warnings, err := s.Rebuild(t.Context()); err != nil || len(warnings) != 0 {
				t.Fatalf("rebuild: warnings=%v err=%v", warnings, err)
			}
			scanFacts(t, s)
			assertState("after rebuild")
		})
	}
}

// claudeOtherCall turns a record of message m1 into another call, which has a
// message and a request of its own.
func claudeOtherCall(line, message string) string {
	return strings.NewReplacer(`"id":"m1"`, `"id":"`+message+`"`, `"requestId":"r1"`, `"requestId":"r-`+message+`"`).Replace(line)
}

func claudeStreamToolRecords() (first, final string) {
	const firstTool = `{"type":"tool_use","id":"stream-first","name":"Read","input":{"file_path":"/synthetic/first.go"}}`
	const finalTool = `{"type":"tool_use","id":"stream-final","name":"Read","input":{"file_path":"/synthetic/final.go"}}`
	first = strings.Replace(strings.TrimSpace(claudeUsageLine), `"usage":`, `"content":[`+firstTool+`],"usage":`, 1)
	final = strings.NewReplacer("00:00:00Z", "00:00:01Z", `"output_tokens":1`, `"output_tokens":3`,
		firstTool, firstTool+","+finalTool).Replace(first)
	return first, final
}

func TestClaudeReplayConflictKeepsPublishedUsageAndCapturesTools(t *testing.T) {
	s := identityService(t)
	path := filepath.Join(s.Home, ".claude", "projects", "conflict.jsonl")
	first, final := claudeStreamToolRecords()
	writeSource(t, path, first)
	scanFacts(t, s)

	// Neither captured snapshot matches the booked input vector.
	writeSource(t, path,
		strings.Replace(first, `"input_tokens":10`, `"input_tokens":11`, 1),
		strings.Replace(final, `"input_tokens":10`, `"input_tokens":11`, 1))
	assertState := func(stage string) {
		t.Helper()
		input := identityCount(t, s, `SELECT sum(input_tokens) FROM usage_events`)
		output := identityCount(t, s, `SELECT sum(output_tokens) FROM usage_events`)
		pending := identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'`)
		tools := identityCount(t, s, `SELECT count(*) FROM usage_tool_calls`)
		if input != 10 || output != 1 || pending != 1 || tools != 2 {
			t.Errorf("%s: input/output=%d/%d want 10/1, pending=%d want 1, tools=%d want 2",
				stage, input, output, pending, tools)
		}
	}
	scanFacts(t, s)
	assertState("scan")
	if _, warnings, err := s.Rebuild(t.Context()); err != nil || len(warnings) != 0 {
		t.Fatalf("rebuild: warnings=%v err=%v", warnings, err)
	}
	scanFacts(t, s)
	assertState("after rebuild")
}

func TestClaudeReplaySupersededStreamRevision(t *testing.T) {
	first, _ := claudeStreamToolRecords()
	first = strings.Replace(first, `"output_tokens":1`, `"output_tokens":5`, 1)
	final := strings.Replace(first, "00:00:00Z", "00:00:01Z", 1)
	m0 := claudeOtherCall(strings.TrimSpace(claudeUsageLine), "m0")
	for _, test := range []string{"A_rollback_source", "B_rebuild_completed_copy_then_earlier_copy", "C_add_earlier_copy"} {
		t.Run(test, func(t *testing.T) {
			s := identityService(t)
			path := filepath.Join(s.Home, ".claude", "projects", "a-original.jsonl")
			switch test {
			case "A_rollback_source":
				writeSource(t, path, m0, first, final)
				scanFacts(t, s)
				writeSource(t, path, m0, first)
			case "B_rebuild_completed_copy_then_earlier_copy":
				writeSource(t, path, m0, first)
				scanFacts(t, s)
				writeSource(t, filepath.Join(filepath.Dir(path), "z-copy.jsonl"), m0, first, final)
			case "C_add_earlier_copy":
				writeSource(t, path, m0, first, final)
				scanFacts(t, s)
				writeSource(t, filepath.Join(filepath.Dir(path), "z-older-copy.jsonl"), m0, first)
			}
			scanFacts(t, s)
			assertClaudeRevisionLedger(t, s, "scan", 20, 6, 0, 1, "2026-10-01T00:00:01Z")
			if _, warnings, err := s.Rebuild(t.Context()); err != nil || len(warnings) != 0 {
				t.Fatalf("rebuild: %v / %v", warnings, err)
			}
			scanFacts(t, s)
			assertClaudeRevisionLedger(t, s, "after rebuild", 20, 6, 0, 1, "2026-10-01T00:00:01Z")
		})
	}
}

func TestClaudeReplayOrdersNewerRevisionWithoutPredecessor(t *testing.T) {
	s := identityService(t)
	path := filepath.Join(s.Home, ".claude", "projects", "a-original.jsonl")
	first, final := claudeStreamToolRecords()
	writeSource(t, path, first)
	scanFacts(t, s)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	writeSource(t, filepath.Join(filepath.Dir(path), "z-copy.jsonl"), final)
	scanFacts(t, s)
	assertClaudeRevisionLedger(t, s, "scan", 10, 3, 0, 2, "2026-10-01T00:00:01Z")
}

func assertClaudeRevisionLedger(t *testing.T, s *Service, stage string, wantInput, wantOutput, wantPending, wantTools int, wantTime string) {
	t.Helper()
	var input, output int
	var at string
	err := s.Store.DB.QueryRow(`SELECT sum(input_tokens),sum(output_tokens),max(event_at)
	    FROM usage_events WHERE client='claude'`).Scan(&input, &output, &at)
	pending := identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence WHERE client='claude' AND kind='pending'`)
	tools := identityCount(t, s, `SELECT count(*) FROM usage_tool_calls WHERE client='claude'`)
	if err != nil || input != wantInput || output != wantOutput || at != wantTime || pending != wantPending || tools != wantTools {
		t.Errorf("%s: input/output=%d/%d want %d/%d, time=%s want %s, pending=%d want %d, tools=%d want %d, err=%v",
			stage, input, output, wantInput, wantOutput, at, wantTime, pending, wantPending, tools, wantTools, err)
	}
}

func TestClaudeReplayKeepsConflictingRevisionsPending(t *testing.T) {
	first, _ := claudeStreamToolRecords()
	booked := strings.NewReplacer("00:00:00Z", "00:00:01Z", `"output_tokens":1`, `"output_tokens":6`).Replace(first)
	later := strings.Replace(booked, "00:00:01Z", "00:00:02Z", 1)
	const output = `"output_tokens":6`
	for _, tc := range []struct{ name, line string }{
		{"later changed input", strings.Replace(later, `"input_tokens":10`, `"input_tokens":11`, 1)},
		{"earlier changed input", strings.Replace(first, `"input_tokens":10`, `"input_tokens":11`, 1)},
		{"later changed cache read", strings.Replace(later, output, output+`,"cache_read_input_tokens":1`, 1)},
		{"later changed cache creation", strings.Replace(later, output, output+`,"cache_creation_input_tokens":1`, 1)},
		{"later changed short cache write", strings.Replace(later, output, output+`,"cache_creation":{"ephemeral_5m_input_tokens":1}`, 1)},
		{"later changed long cache write", strings.Replace(later, output, output+`,"cache_creation":{"ephemeral_1h_input_tokens":1}`, 1)},
		{"later smaller output", strings.Replace(later, output, `"output_tokens":1`, 1)},
		{"earlier larger output", strings.Replace(first, `"output_tokens":1`, `"output_tokens":7`, 1)},
	} {
		for _, form := range []string{"rewrite", "move", "earlier_path_copy", "later_path_copy"} {
			t.Run(tc.name+"/"+form, func(t *testing.T) {
				s := identityService(t)
				path := filepath.Join(s.Home, ".claude", "projects", "m-original.jsonl")
				writeSource(t, path, booked)
				scanFacts(t, s)
				writeClaudeRevisionReplay(t, form, path, tc.line)
				scanFacts(t, s)
				check := func(stage string) {
					t.Helper()
					assertClaudeRevisionLedger(t, s, stage, 10, 6, 1, 1, "2026-10-01T00:00:01Z")
					if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE
					    cache_read_tokens<>0 OR cache_creation_tokens<>0 OR cache_write_5m_tokens<>0 OR cache_write_1h_tokens<>0`); n != 0 {
						t.Errorf("%s: changed the booked cache vector on %d events", stage, n)
					}
				}
				check("scan")
				if _, warnings, err := s.Rebuild(t.Context()); err != nil || len(warnings) != 0 {
					t.Fatalf("rebuild: %v / %v", warnings, err)
				}
				check("after rebuild")
			})
		}
	}
}

func TestClaudeReplayExactSnapshotCannotWithdrawLargerOutput(t *testing.T) {
	first, final := claudeStreamToolRecords()
	booked := strings.Replace(first, `"output_tokens":1`, `"output_tokens":6`, 1)
	for _, form := range []string{"rewrite", "move", "later_path_copy"} {
		for _, at := range []string{"same_time", "later_time"} {
			t.Run(form+"/"+at, func(t *testing.T) {
				s := identityService(t)
				path := filepath.Join(s.Home, ".claude", "projects", "m-original.jsonl")
				writeSource(t, path, booked)
				scanFacts(t, s)
				small := strings.Replace(final, `"output_tokens":3`, `"output_tokens":1`, 1)
				wantAt := "2026-10-01T00:00:00Z"
				if at == "same_time" {
					small = strings.Replace(small, "00:00:01Z", "00:00:00Z", 1)
				}
				writeClaudeRevisionReplay(t, form, path, booked, small)
				scanFacts(t, s)
				assertClaudeRevisionLedger(t, s, "scan", 10, 6, 1, 2, wantAt)
				if _, warnings, err := s.Rebuild(t.Context()); err != nil || len(warnings) != 0 {
					t.Fatalf("rebuild: %v / %v", warnings, err)
				}
				assertClaudeRevisionLedger(t, s, "after rebuild", 10, 6, 1, 2, wantAt)
			})
		}
	}
}

func TestClaudeReplayEqualTimeRequiresExactSnapshotEvidence(t *testing.T) {
	first, final := claudeStreamToolRecords()
	final = strings.Replace(final, "00:00:01Z", "00:00:00Z", 1)
	for _, tc := range []struct {
		name, snapshot  string
		output, pending int
	}{
		{"matching snapshot", first, 3, 0},
		{"different snapshot time", strings.Replace(first, "2026-10-01T00:00:00Z", "2026-09-30T23:59:59Z", 1), 1, 1},
		{"different snapshot model", strings.Replace(first, "claude-sonnet-4-5", "claude-opus-4-5", 1), 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identityService(t)
			path := filepath.Join(s.Home, ".claude", "projects", "m-original.jsonl")
			writeSource(t, path, first)
			scanFacts(t, s)
			writeClaudeRevisionReplay(t, "move", path, tc.snapshot, final)
			scanFacts(t, s)
			assertClaudeRevisionLedger(t, s, "scan", 10, tc.output, tc.pending, 2, "2026-10-01T00:00:00Z")
		})
	}
}

func writeClaudeRevisionReplay(t *testing.T, form, path string, lines ...string) {
	t.Helper()
	switch form {
	case "rewrite":
		writeSource(t, path, lines...)
	case "move", "later_path_copy":
		if form == "move" {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}
		writeSource(t, filepath.Join(filepath.Dir(path), "z-copy.jsonl"), lines...)
	case "earlier_path_copy":
		writeSource(t, filepath.Join(filepath.Dir(path), "a-copy.jsonl"), lines...)
	}
}

func TestClaudeRebuildClearsSupersededRevisionEvidence(t *testing.T) {
	s := identityService(t)
	path := filepath.Join(s.Home, ".claude", "projects", "rollback.jsonl")
	first, final := claudeStreamToolRecords()
	writeSource(t, path, first, final)
	scanFacts(t, s)
	writeSource(t, path, first)
	scanFacts(t, s)

	// Recreate an older pending row that the previous writer left behind.
	ctx := t.Context()
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := store.PutPendingUsageEvidence(ctx, tx, store.PendingUsageEvidence{
		UsageEvidenceScope: store.UsageEvidenceScope{Client: sourceid.Claude, Thread: "s1", RangeEnd: 1},
		CandidateKey:       "claude:s1:m1", SourcePath: path, RecordFamily: "claude-message", OldKeys: []string{"claude:s1:m1"},
		ProofRevision: 1,
		Candidate:     store.UsageEvidenceVector{Session: "s1", EventAt: "2026-10-01T00:00:00Z", Model: "claude-sonnet-4-5", Input: 10, Output: 1},
	}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, warnings, err := s.Rebuild(ctx); err != nil || len(warnings) != 0 {
		t.Fatalf("rebuild: %v / %v", warnings, err)
	}
	assertClaudeRevisionLedger(t, s, "after rebuild", 10, 3, 0, 1, "2026-10-01T00:00:01Z")
}
