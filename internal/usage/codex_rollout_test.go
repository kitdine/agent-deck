package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/telemetry"
)

const (
	treeAt     = "2026-11-12T03:00:00Z"
	treeLater  = "2026-11-12T03:00:01Z"
	treeParent = "8199b283-4635-4e6a-acb0-be35e3af2601"
	treeChild  = "8199b283-4635-4e6a-acb0-be35e3af2602"
	treeOther  = "8199b283-4635-4e6a-acb0-be35e3af2603"
)

func treeJSON(t *testing.T, at, kind string, p map[string]any) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"timestamp": at, "type": kind, "payload": p})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func treeMeta(t *testing.T, owner, root string, extra map[string]any) string {
	t.Helper()
	p := map[string]any{"id": owner, "session_id": root, "timestamp": treeAt, "cli_version": "0.220.0"}
	for k, v := range extra {
		p[k] = v
	}
	return treeJSON(t, treeAt, "session_meta", p)
}

func treeContext(t *testing.T, turn, rootTurn, model string) string {
	return treeJSON(t, treeAt, "turn_context", map[string]any{"turn_id": turn, "root_turn_id": rootTurn, "model": model})
}

func treeTokens(input, cached, output int64) map[string]any {
	return map[string]any{"input_tokens": input, "cached_input_tokens": cached, "output_tokens": output,
		"cache_write_input_tokens": 0, "reasoning_output_tokens": 0, "total_tokens": input + output}
}

func treeLegacy(t *testing.T, usage, total map[string]any) string {
	return treeJSON(t, treeAt, "event_msg", map[string]any{"type": "token_count",
		"info": map[string]any{"last_token_usage": usage, "total_token_usage": total}})
}

func treeUsage(t *testing.T, owner, root, turn, rootTurn, response, model string, usage, total map[string]any) string {
	return treeJSON(t, treeAt, "token_usage_record", map[string]any{"thread_id": owner, "session_id": root, "turn_id": turn,
		"root_turn_id": rootTurn, "response_id": response, "model": model, "usage": usage, "thread_token_usage": total})
}

func treeGuardian(t *testing.T, response, turn, model string, input int64) string {
	return treeJSON(t, treeAt, "event_msg", map[string]any{"type": "raw_response_completed", "response_id": response,
		"guardian":    map[string]any{"parent_turn_id": turn, "model": model, "incomplete_error": true},
		"token_usage": treeTokens(input, 10, 10)})
}

// treeRequest is one completed Codex request with every count both sides
// record, and the times at which telemetry saw it and a rollout logged it.
type treeRequest struct {
	response, turn, model                   string
	input, cached, output, write, reasoning int64
	observed, received, logged              string
}

func (r treeRequest) usage() map[string]any {
	return map[string]any{"input_tokens": r.input, "cached_input_tokens": r.cached, "output_tokens": r.output,
		"cache_write_input_tokens": r.write, "reasoning_output_tokens": r.reasoning, "total_tokens": r.input + r.output}
}

// treeReviewProjection is a finished review as its parent records it. Unlike
// treeGuardian, the response completed without an error.
func treeReviewProjection(t *testing.T, r treeRequest) string {
	return treeJSON(t, r.logged, "event_msg", map[string]any{"type": "raw_response_completed", "response_id": r.response,
		"guardian":    map[string]any{"parent_turn_id": r.turn, "model": r.model, "incomplete_error": false},
		"token_usage": r.usage()})
}

// treeReviewExecution is the same review in the rollout of the thread that ran it.
func treeReviewExecution(t *testing.T, owner, root string, r treeRequest) []string {
	turn := "review-" + r.response
	return []string{treeJSON(t, r.logged, "event_msg", map[string]any{"type": "task_started", "turn_id": turn}),
		treeJSON(t, r.logged, "turn_context", map[string]any{"turn_id": turn, "root_turn_id": r.turn, "model": r.model}),
		treeJSON(t, r.logged, "token_usage_record", map[string]any{"thread_id": owner, "session_id": root, "turn_id": turn,
			"root_turn_id": r.turn, "response_id": r.response, "model": r.model, "usage": r.usage()})}
}

func treeReviewMeta(t *testing.T, owner, root string) string {
	return treeMeta(t, owner, root, map[string]any{"parent_thread_id": root, "thread_source": "guardian_review",
		"source": map[string]any{"subagent": map[string]any{"other": "guardian"}}})
}

// treeObserve delivers the completion as Codex exports it: an OTLP request
// without a response ID, stored through the receiver's own decoder.
func treeObserve(t *testing.T, s *Service, thread string, r treeRequest) store.TelemetryObservation {
	t.Helper()
	observed, err := time.Parse(time.RFC3339Nano, r.observed)
	if err != nil {
		t.Fatal(err)
	}
	received, err := time.Parse(time.RFC3339Nano, r.received)
	if err != nil {
		t.Fatal(err)
	}
	text := func(key, value string) map[string]any {
		return map[string]any{"key": key, "value": map[string]any{"stringValue": value}}
	}
	count := func(key string, value int64) map[string]any {
		return map[string]any{"key": key, "value": map[string]any{"intValue": fmt.Sprint(value)}}
	}
	body, err := json.Marshal(map[string]any{"resourceLogs": []any{map[string]any{
		"resource": map[string]any{"attributes": []any{text("service.name", "codex_exec"), text("service.version", "0.220.0")}},
		"scopeLogs": []any{map[string]any{"logRecords": []any{map[string]any{
			"observedTimeUnixNano": fmt.Sprint(observed.UnixNano()),
			"attributes": []any{text("event.name", "codex.sse_event"), text("event.kind", "response.completed"),
				text("originator", "codex_exec"), text("model", r.model), text("conversation.id", thread),
				count("input_token_count", r.input), count("output_token_count", r.output), count("cached_token_count", r.cached),
				count("cache_write_token_count", r.write), count("reasoning_token_count", r.reasoning)}}}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	records, err := telemetry.Decode(body)
	if err != nil || len(records) != 1 {
		t.Fatalf("records=%+v err=%v", records, err)
	}
	o := telemetry.Observation(records[0], "receiver", received)
	if _, err := s.Store.ApplyTelemetryObservations(t.Context(), []store.TelemetryObservation{o}, nil, nil); err != nil {
		t.Fatal(err)
	}
	return o
}

func treePath(s *Service, name string) string {
	return filepath.Join(s.Home, ".codex", "sessions", name+".jsonl")
}

type treeReadRow struct {
	key, owner, turn, scope, model, warning, pair string
	tier, representationTier                      string
	input, cached, output                         int64
	measured                                      bool
}

func treeLedger(t *testing.T, s *Service) []treeReadRow {
	t.Helper()
	rows, err := s.Store.DB.Query(`SELECT e.event_key,e.session_id,e.event_id,e.model,
e.input_tokens,e.cached_input_tokens,e.output_tokens,p.facts_json FROM usage_events e
LEFT JOIN usage_request_facts p ON p.event_key=e.event_key WHERE e.client='codex' ORDER BY e.event_key`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []treeReadRow
	for rows.Next() {
		r := treeReadRow{scope: codexExecution, measured: true}
		var raw any
		if err := rows.Scan(&r.key, &r.owner, &r.turn, &r.model, &r.input, &r.cached, &r.output, &raw); err != nil {
			t.Fatal(err)
		}
		var facts RequestFacts
		if err = facts.Scan(raw); err != nil {
			t.Fatal(err)
		}
		r.tier = facts.ExecutedTier
		if a := facts.codexResponse; a != nil {
			r.scope, r.measured, r.warning = a.Scope, a.Measured, a.Warning
			for _, rep := range a.Representations {
				if rep.Thread == r.owner && rep.Kind == codexExecution {
					r.pair = rep.Pair
					if rep.Facts != nil {
						r.representationTier = rep.Facts.ExecutedTier
					}
				}
			}
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func rebuildTreeLedger(t *testing.T, s *Service) {
	t.Helper()
	before := treeLedger(t, s)
	if _, warnings, err := s.Rebuild(context.Background()); err != nil || len(warnings) != 0 {
		t.Fatalf("rebuild warnings=%v err=%v", warnings, err)
	}
	if after := treeLedger(t, s); !slices.Equal(after, before) {
		t.Fatalf("rebuild changed ledger: before=%+v after=%+v", before, after)
	}
}

func TestCodexRolloutAttributionOneRequestPerRepresentation(t *testing.T) {
	s := codexTreeService(t)
	path := treePath(s, "mixed")
	one, two, three := treeTokens(100, 10, 10), treeTokens(200, 20, 20), treeTokens(300, 30, 30)
	start := []string{treeMeta(t, treeChild, treeParent, nil), treeContext(t, "turn", "turn", "gpt-5.4"),
		treeLegacy(t, one, one), treeUsage(t, treeChild, treeParent, "turn", "turn", "dual", "gpt-5.4", two, three)}
	for i := 0; i < 45; i++ {
		start = append(start, treeJSON(t, treeAt, "response_item", map[string]any{"type": "message", "role": "assistant"}))
	}
	writeSource(t, path, start...)
	scanFacts(t, s)
	appendSource(t, path, treeLegacy(t, two, three),
		treeUsage(t, treeChild, treeParent, "turn", "turn", "new-only", "", three, nil),
		treeJSON(t, treeAt, "thread_token_usage", map[string]any{"usage": treeTokens(9000, 90, 90)}))
	scanFacts(t, s)
	got := treeLedger(t, s)
	var counts, paired int64
	for _, row := range got {
		if !row.measured || row.owner != treeChild || row.turn != "turn" || row.model != "gpt-5.4" {
			t.Fatalf("row=%+v", row)
		}
		counts += row.input
		if row.pair == "dual" {
			paired++
		}
	}
	if len(got) != 3 || counts != 600 || paired != 1 {
		t.Fatalf("mixed ledger=%+v", got)
	}
	rebuildTreeLedger(t, s)
}

func TestCodexRolloutAttributionLegacyAccountingIsSeparateFromThreadProof(t *testing.T) {
	for _, tc := range []struct {
		name, field, owner string
	}{
		{"opaque owner", "id", "archive grouping/2000/01/01"},
		{"session fallback", "session_id", treeChild},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := codexTreeService(t)
			path := treePath(s, "legacy")
			writeSource(t, path, treeJSON(t, treeAt, "session_meta", map[string]any{tc.field: tc.owner}),
				treeContext(t, "turn", "turn", "gpt-5.4"), treeLegacy(t, treeTokens(100, 10, 5), nil))
			scanFacts(t, s)
			if got := treeLedger(t, s); len(got) != 1 || got[0].owner != tc.owner || got[0].input != 100 {
				t.Fatalf("legacy accounting row: %+v", got)
			}
			var session, thread string
			if err := s.Store.DB.QueryRow(`SELECT session_id,thread_id FROM usage_source_files WHERE path=?`, path).Scan(&session, &thread); err != nil ||
				session != tc.owner || thread != "" {
				t.Fatalf("checkpoint accounting owner=%q telemetry thread=%q err=%v", session, thread, err)
			}
			rebuildTreeLedger(t, s)
		})
	}
}

func TestCodexRolloutAttributionOldFirstUsesCumulativeProof(t *testing.T) {
	s := codexTreeService(t)
	path := treePath(s, "old-first")
	whole := treeTokens(100, 10, 5)
	writeSource(t, path, treeMeta(t, treeParent, treeParent, nil),
		treeContext(t, "turn", "turn", "gpt-5.4"), treeLegacy(t, whole, whole))
	scanFacts(t, s)
	appendSource(t, path, treeUsage(t, treeParent, treeParent, "turn", "turn", "paired", "", whole, whole),
		treeUsage(t, treeParent, treeParent, "turn", "turn", "distinct", "", whole, treeTokens(200, 20, 10)))
	scanFacts(t, s)
	got := treeLedger(t, s)
	if len(got) != 2 || !slices.ContainsFunc(got, func(r treeReadRow) bool {
		return r.key == codexLedgerKey(codexDigest("paired"), codexExecution, treeParent) && r.pair == "dual" && r.input == 100
	}) || !slices.ContainsFunc(got, func(r treeReadRow) bool {
		return r.key == codexLedgerKey(codexDigest("distinct"), codexExecution, treeParent) && r.pair == "" && r.input == 100
	}) {
		t.Fatalf("one request with proof and one independent equal vector: %+v", got)
	}
	rebuildTreeLedger(t, s)
}

// A legacy token_count appended after its committed native record completes
// the same stored request: it gains dual evidence, keeps its tokens, and is
// reported as one updated event that replaced also counts. Appending is not a
// reset, so no source is read again from its start.
func TestCodexRolloutAttributionAppendedPairCountsOneReplacedEvent(t *testing.T) {
	s := codexTreeService(t)
	path := treePath(s, "appended-pair")
	u := treeTokens(100, 10, 5)
	key := codexLedgerKey(codexDigest("paired"), codexExecution, treeParent)
	writeSource(t, path, treeMeta(t, treeParent, treeParent, nil), treeContext(t, "turn", "turn", "gpt-5.4"),
		treeUsage(t, treeParent, treeParent, "turn", "turn", "paired", "", u, u))
	counts := func(label string, got map[string]int, imported, updated, replaced int) {
		t.Helper()
		if got["imported"] != imported || got["updated"] != updated || got["replaced"] != replaced || got["source_resets"] != 0 {
			t.Fatalf("%s: imported=%d updated=%d replaced=%d source_resets=%d, want %d/%d/%d/0 (%v)", label,
				got["imported"], got["updated"], got["replaced"], got["source_resets"], imported, updated, replaced, got)
		}
	}
	one := func(label, pair string) {
		t.Helper()
		got := treeLedger(t, s)
		if len(got) != 1 || got[0].key != key || got[0].pair != pair || got[0].input != 100 || got[0].cached != 10 || got[0].output != 5 {
			t.Fatalf("%s ledger=%+v, want one %q request of 100 input tokens", label, got, pair)
		}
	}
	counts("native", scanFacts(t, s), 1, 0, 0)
	one("native", "")
	appendSource(t, path, treeLegacy(t, u, u))
	counts("appended legacy", scanFacts(t, s), 0, 1, 1)
	one("appended legacy", "dual")
	counts("unchanged", scanFacts(t, s), 0, 0, 0)
	// An independent request appended later is imported, not replaced.
	appendSource(t, path, treeUsage(t, treeParent, treeParent, "turn", "turn", "later", "", u, treeTokens(200, 20, 10)))
	counts("appended request", scanFacts(t, s), 1, 0, 0)
	if got := treeLedger(t, s); len(got) != 2 {
		t.Fatalf("appended request ledger=%+v", got)
	}
	rebuildTreeLedger(t, s)
}

func TestCodexRolloutAttributionNativePricingUsesSettingsAtResponse(t *testing.T) {
	// The turn opens without a tier. Owner settings arrive during the turn,
	// first before the dual-write and then before a second native request.
	lines := guardianChildLines(t, treeChild, treeParent, "first", "origin-turn", 100)[:3]
	settings := func(tier string) string {
		return treeJSON(t, treeAt, "event_msg", map[string]any{"type": "thread_settings_applied",
			"thread_id": treeChild, "thread_settings": map[string]any{"service_tier": tier}})
	}
	first, second := treeTokens(100, 10, 10), treeTokens(200, 20, 20)
	lines = append(lines, settings("default"),
		treeUsage(t, treeChild, treeParent, "execution-turn", "origin-turn", "first", "gpt-5.4", first, first),
		treeLegacy(t, first, first), settings("priority"),
		treeUsage(t, treeChild, treeParent, "execution-turn", "origin-turn", "second", "gpt-5.4", second, nil),
		settings("flex"))

	rows := treeConverges(t, "guardian-pricing", lines)
	for _, want := range []struct {
		input      int64
		tier, pair string
	}{{100, "standard", "dual"}, {200, "fast", ""}} {
		if len(rows) != 2 || !slices.ContainsFunc(rows, func(r treeReadRow) bool {
			return r.input == want.input && r.pair == want.pair && r.tier == want.tier && r.representationTier == want.tier
		}) {
			t.Fatalf("request with input %d should have pair %q and tier %q on the row and its representation: %+v",
				want.input, want.pair, want.tier, rows)
		}
	}
}

// Check the published row and its stored execution representation against the
// fixture's expected facts, including when both are missing the same tier.
func checkTreePricing(t *testing.T, s *Service, wantRole, wantPair, wantTier string) {
	t.Helper()
	rows, err := s.Store.DB.Query(`SELECT e.event_key,e.session_id,e.event_id,e.input_tokens,e.model,COALESCE(e.turn_index,0),p.facts_json
FROM usage_events e LEFT JOIN usage_request_facts p ON p.event_key=e.event_key WHERE e.client='codex'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatalf("missing execution: %v", rows.Err())
	}
	var key, thread, turn, model string
	var input, index int
	var facts RequestFacts
	if err := rows.Scan(&key, &thread, &turn, &input, &model, &index, &facts); err != nil {
		t.Fatal(err)
	}
	if key != codexLedgerKey(codexDigest("response-a"), codexExecution, treeParent) || thread != treeParent || turn != "a" ||
		input != 100 || model != "model-a" || index != 1 || facts.ExecutedTier != wantTier {
		t.Fatalf("row: owner=%q turn=%q input=%d model=%q index=%d tier=%q, want %q", thread, turn, input, model, index, facts.ExecutedTier, wantTier)
	}
	ev := facts.codexResponse
	if ev == nil || !ev.Measured || len(ev.Representations) != 1 {
		t.Fatalf("want one measured execution representation: %+v", ev)
	}
	rep := ev.Representations[0]
	if rep.Kind != codexExecution || rep.Thread != treeParent || rep.Role != wantRole || rep.Turn != "a" || rep.Pair != wantPair || rep.Facts == nil ||
		rep.Facts.ExecutedTier != wantTier || rep.Model != model || rep.Index != index {
		t.Fatalf("representation: %+v facts=%+v, want pair=%q tier=%q", rep, rep.Facts, wantPair, wantTier)
	}
	if rows.Next() || rows.Err() != nil {
		t.Fatalf("expected exactly one request: %v", rows.Err())
	}
}

func treeOwnerSettings(t *testing.T, owner, tier string) string {
	return treeJSON(t, treeAt, "event_msg", map[string]any{"type": "thread_settings_applied",
		"thread_id": owner, "thread_settings": map[string]any{"service_tier": tier}})
}

func TestCodexRolloutAttributionDualPricingEvidenceOrder(t *testing.T) {
	for _, role := range []string{"root", "guardian"} {
		for _, first := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/setting-first=%t", role, first), func(t *testing.T) {
				var meta map[string]any
				if role == "guardian" {
					meta = map[string]any{"thread_source": "guardian_review", "source": map[string]any{"subagent": map[string]any{"other": "guardian"}}}
				}
				u := treeTokens(100, 10, 1)
				lines := []string{treeMeta(t, treeParent, treeParent, meta), treeContext(t, "a", "a", "model-a")}
				native := treeUsage(t, treeParent, treeParent, "a", "a", "response-a", "", u, u)
				settings := treeOwnerSettings(t, treeParent, "priority")
				wantTier := ""
				if first {
					wantTier = "fast"
					lines = append(lines, settings, native)
				} else {
					lines = append(lines, native, settings)
				}
				treeConverges(t, role, append(lines, treeLegacy(t, u, u)), func(s *Service) {
					checkTreePricing(t, s, role, "dual", wantTier)
				})
			})
		}
	}
}

func TestCodexRolloutAttributionLateTurnPricingEvidenceOrder(t *testing.T) {
	meta := treeMeta(t, treeParent, treeParent, nil)
	turnA := treeContext(t, "a", "a", "model-a")
	u := treeTokens(100, 10, 1)
	nativeA := treeUsage(t, treeParent, treeParent, "a", "a", "response-a", "", u, u)
	priority := treeOwnerSettings(t, treeParent, "priority")
	for _, tc := range []struct {
		name, tier string
		lines      []string
	}{
		{"later context supplies location only", "", []string{meta, nativeA, priority, turnA}},
		{"inactive turn retains its own settings", "standard", []string{meta, treeOwnerSettings(t, treeParent, "default"), turnA,
			treeContext(t, "b", "b", "model-b"), priority, nativeA}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			treeConverges(t, "late-turn", tc.lines, func(s *Service) { checkTreePricing(t, s, "root", "", tc.tier) })
		})
	}
}

func TestCodexRolloutAttributionPricingRereadsVersionThirteen(t *testing.T) {
	s := codexTreeService(t)
	path := treePath(s, "upgrade")
	u := treeTokens(100, 10, 1)
	writeSource(t, path, treeMeta(t, treeParent, treeParent, nil), treeContext(t, "a", "a", "model-a"),
		treeUsage(t, treeParent, treeParent, "a", "a", "response-a", "", u, u), treeOwnerSettings(t, treeParent, "priority"), treeLegacy(t, u, u))
	scanFacts(t, s)
	identityExec(t, s, `UPDATE usage_request_facts SET facts_json=json_set(facts_json,'$.executed_tier','fast',
'$.codex_rollout.representations[0].Facts.executed_tier','fast')`)
	identityExec(t, s, `UPDATE usage_source_files SET parser_version=13 WHERE path=?`, path)
	result := scanFacts(t, s)
	// The reread source adds one to replaced beside the one event whose
	// stale tier it corrects; content was not reset.
	if result["updated"] != 1 || result["replaced"]-result["updated"] != 1 || result["source_resets"] != 0 {
		t.Fatalf("stale version 13 facts require a source reread: %v", result)
	}
	checkTreePricing(t, s, "root", "dual", "")
	if result := scanFacts(t, s); result["replaced"] != 0 {
		t.Fatalf("unchanged upgraded source was reread: %v", result)
	}
}

func TestCodexRolloutAttributionInterleavedLateContext(t *testing.T) {
	for _, role := range []string{"root", "guardian"} {
		t.Run(role, func(t *testing.T) {
			var meta map[string]any
			if role == "guardian" {
				meta = map[string]any{"thread_source": "guardian_review", "source": map[string]any{"subagent": map[string]any{"other": "guardian"}}}
			}
			lines := []string{treeMeta(t, treeParent, treeParent, meta),
				treeUsage(t, treeParent, treeParent, "a", "a", "response-a", "", treeTokens(100, 10, 1), nil),
				treeUsage(t, treeParent, treeParent, "b", "b", "response-b", "", treeTokens(200, 20, 2), nil),
				treeOwnerSettings(t, treeParent, "priority"), treeContext(t, "a", "a", "model-a")}
			treeConverges(t, "late-context", lines, func(s *Service) {
				assertTreeExecution(t, s, "response-a", "a", role, "model-a", 100, 1)
				assertTreeExecution(t, s, "response-b", "b", role, "", 200, 0)
				if got := treeLedger(t, s); len(got) != 2 {
					t.Fatalf("want two requests, got %d", len(got))
				}
			})
		})
	}
}

func assertTreeExecution(t *testing.T, s *Service, response, turn, role, model string, input, index int) {
	t.Helper()
	key := codexLedgerKey(codexDigest(response), codexExecution, treeParent)
	var gotModel string
	var gotInput, gotIndex int
	var facts RequestFacts
	err := s.Store.DB.QueryRow(`SELECT e.model,e.input_tokens,COALESCE(e.turn_index,0),p.facts_json
FROM usage_events e JOIN usage_request_facts p ON p.event_key=e.event_key
WHERE e.event_key=? AND e.session_id=? AND e.event_id=?`, key, treeParent, turn).Scan(&gotModel, &gotInput, &gotIndex, &facts)
	if err != nil {
		t.Fatal(err)
	}
	if gotModel != model || gotInput != input || gotIndex != index || facts.ExecutedTier != "" {
		t.Fatalf("%s row model=%q input=%d index=%d tier=%q, want %q/%d/%d/unknown", response, gotModel, gotInput, gotIndex, facts.ExecutedTier, model, input, index)
	}
	ev := facts.codexResponse
	if ev == nil || !ev.Measured || len(ev.Representations) != 1 {
		t.Fatalf("%s: expected one measured execution representation", response)
	}
	rep := ev.Representations[0]
	if rep.Kind != codexExecution || rep.Thread != treeParent || rep.Turn != turn || rep.Role != role || rep.Model != model ||
		rep.Index != index || rep.Usage == nil || rep.Usage.Input != int64(input) || rep.Facts == nil || rep.Facts.ExecutedTier != "" {
		t.Fatalf("%s representation does not match the expected execution: %+v", response, rep)
	}
}

func TestCodexRolloutAttributionPendingContextsResolveInReverseOrder(t *testing.T) {
	request := func(turn, response string, input int64) string {
		return treeUsage(t, treeParent, treeParent, turn, turn, response, "", treeTokens(input, 10, 1), nil)
	}
	lines := []string{treeMeta(t, treeParent, treeParent, nil), request("a", "a-first", 100), request("b", "b-first", 200),
		request("a", "a-second", 300), treeContext(t, "unrelated", "unrelated", "unrelated-model"),
		treeContext(t, "b", "b", "model-b"), treeContext(t, "a", "a", "model-a")}
	treeConverges(t, "reverse-context", lines, func(s *Service) {
		assertTreeExecution(t, s, "a-first", "a", "root", "model-a", 100, 3)
		assertTreeExecution(t, s, "a-second", "a", "root", "model-a", 300, 3)
		assertTreeExecution(t, s, "b-first", "b", "root", "model-b", 200, 2)
		if got := treeLedger(t, s); len(got) != 3 {
			t.Fatalf("want three requests, got %d", len(got))
		}
	})
}

func TestCodexRolloutAttributionContextSuppliesMissingLocationOrModel(t *testing.T) {
	for _, missing := range []string{"location", "location-after-overflow", "model", "model-after-overflow"} {
		t.Run(missing, func(t *testing.T) {
			s := codexTreeService(t)
			path := treePath(s, "incomplete-execution")
			lines := []string{treeMeta(t, treeParent, treeParent, nil)}
			model, position := "native-model", 0
			needsModel := strings.HasPrefix(missing, "model")
			if strings.HasSuffix(missing, "-after-overflow") {
				pendingModel := ""
				if !needsModel {
					// A charged incomplete compaction can record its model
					// and exit before writing the turn context.
					pendingModel = model
				}
				for i := range maxCodexPendingContexts {
					turn := fmt.Sprintf("pending-%d", i)
					lines = append(lines, treeUsage(t, treeParent, treeParent, turn, turn, turn, pendingModel, treeTokens(100, 10, 1), nil))
				}
			}
			if needsModel {
				// TurnContextItem carries a string model. An empty value is
				// admitted for context and supplies position but no model.
				model, position = "", 1
				lines = append(lines, treeContext(t, "target", "target", ""))
			}
			lines = append(lines, treeUsage(t, treeParent, treeParent, "target", "target", "execution", model, treeTokens(100, 10, 1), nil))
			if missing == "location-after-overflow" {
				// Compaction writes its anchor before its matching context.
				// The committed prefix already contains the anchor.
				lines = append(lines, treeJSON(t, treeAt, "compacted", map[string]any{"compaction_response_id": "execution"}))
			}
			writeSource(t, path, lines...)
			scanFacts(t, s)
			assertTreeExecution(t, s, "execution", "target", "root", model, 100, position)
			appendSource(t, path, treeContext(t, "target", "target", "context-model"))
			if result := scanFacts(t, s); result["replaced"] == 0 {
				t.Fatalf("the incomplete %s needs source replay: %v", missing, result)
			}
			if needsModel {
				model = "context-model"
			}
			assertTreeExecution(t, s, "execution", "target", "root", model, 100, 1)
			rebuildTreeLedger(t, s)
			assertTreeExecution(t, s, "execution", "target", "root", model, 100, 1)
		})
	}
}

func TestCodexRolloutAttributionOverflowIgnoresUnrelatedRepresentations(t *testing.T) {
	for _, reason := range []string{"resolved", "other-source", "guardian-only"} {
		t.Run(reason, func(t *testing.T) {
			s := codexTreeService(t)
			path := treePath(s, "pending")
			target := "target"
			u := treeTokens(100, 10, 1)
			lines := []string{treeMeta(t, treeParent, treeParent, nil)}
			switch reason {
			case "resolved":
				lines = append(lines, treeContext(t, target, target, "target-model"),
					treeUsage(t, treeParent, treeParent, target, target, "settled", "target-model", u, nil))
			case "other-source":
				// Same response digest but independent scope. The ledger
				// retains both representations in its request facts.
				writeSource(t, treePath(s, "other"), treeMeta(t, treeOther, treeOther, nil),
					treeUsage(t, treeOther, treeOther, target, target, "shared-digest", "", u, nil))
				lines = append(lines, treeUsage(t, treeParent, treeParent, "distinct-turn", "distinct-turn", "shared-digest", "", u, nil))
			case "guardian-only":
				lines = append(lines, treeGuardian(t, "parent-observation", target, "", 100))
			}
			for i := 0; i <= maxCodexPendingContexts; i++ {
				turn := fmt.Sprintf("pending-%d", i)
				lines = append(lines, treeUsage(t, treeParent, treeParent, turn, turn, turn, "", u, nil))
			}
			writeSource(t, path, lines...)
			scanFacts(t, s)
			want := treeLedgerState(t, s)
			appendSource(t, path, treeContext(t, target, target, "target-model"))
			if result := scanFacts(t, s); result["replaced"] != 0 {
				t.Fatalf("%s triggered unrelated source replay: %v", reason, result)
			}
			if got := treeLedgerState(t, s); !slices.Equal(got, want) {
				t.Fatal("unrelated context changed the published executions")
			}
		})
	}
}

func TestCodexRolloutAttributionPendingContextOverflow(t *testing.T) {
	s := codexTreeService(t)
	// Include a character that the Go request-facts encoder escapes in JSON.
	path := treePath(s, "overflow&context")
	request := func(turn, response string) string {
		return treeUsage(t, treeParent, treeParent, turn, turn, response, "", treeTokens(100, 10, 1), nil)
	}
	lines := []string{treeMeta(t, treeParent, treeParent, nil)}
	for i := range maxCodexPendingContexts {
		turn := fmt.Sprintf("turn-%d", i)
		lines = append(lines, request(turn, turn))
	}
	lines = append(lines, request("turn-0", "another-request"))
	writeSource(t, path, lines...)
	scanFacts(t, s)
	checkPending := func(wantCount int, wantOverflow bool) {
		t.Helper()
		var stored string
		if err := s.Store.DB.QueryRow(`SELECT turn_id FROM usage_source_files WHERE path=?`, path).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		state := parseState{turn: stored}
		if ok, err := restoreCodexSignalCursor(&state); err != nil || !ok {
			t.Fatalf("pending context cursor: restored=%v err=%v", ok, err)
		}
		cursor := state.codexRollout
		if len(cursor.PendingContext) != wantCount || cursor.PendingContextOverflow != wantOverflow {
			t.Fatalf("pending count=%d overflow=%v, want %d/%v", len(cursor.PendingContext), cursor.PendingContextOverflow, wantCount, wantOverflow)
		}
	}
	appendAndCheck := func(line string, wantReread bool) {
		t.Helper()
		appendSource(t, path, line)
		if result := scanFacts(t, s); (result["replaced"] > 0) != wantReread {
			t.Fatalf("want reread=%v: %v", wantReread, result)
		}
	}
	checkPending(maxCodexPendingContexts, false)
	appendAndCheck(request("overflow", "overflow"), false)
	checkPending(maxCodexPendingContexts, true)
	appendAndCheck(treeContext(t, "unrelated", "unrelated", "unrelated-model"), false)
	checkPending(maxCodexPendingContexts, true)
	appendAndCheck(treeContext(t, "overflow", "overflow", "overflow-model"), true)
	checkPending(maxCodexPendingContexts, false)
	assertTreeExecution(t, s, "overflow", "overflow", "root", "overflow-model", 100, 2)
	firstContext := treeContext(t, "turn-0", "turn-0", "first-model")
	appendAndCheck(firstContext, true)
	checkPending(maxCodexPendingContexts-1, false)
	appendAndCheck(firstContext, false)
	assertTreeExecution(t, s, "turn-0", "turn-0", "root", "first-model", 100, 3)
	assertTreeExecution(t, s, "another-request", "turn-0", "root", "first-model", 100, 3)
	if got := treeLedger(t, s); len(got) != maxCodexPendingContexts+2 {
		t.Fatalf("pending or recovered requests lost: %d", len(got))
	}
	rebuildTreeLedger(t, s)
	checkPending(maxCodexPendingContexts-1, false)
	assertTreeExecution(t, s, "overflow", "overflow", "root", "overflow-model", 100, 2)
	assertTreeExecution(t, s, "another-request", "turn-0", "root", "first-model", 100, 3)
}

func TestCodexRolloutAttributionContextRereadsVersionFourteen(t *testing.T) {
	s := codexTreeService(t)
	path := treePath(s, "old-context")
	writeSource(t, path, treeMeta(t, treeParent, treeParent, nil),
		treeUsage(t, treeParent, treeParent, "a", "a", "response-a", "", treeTokens(100, 10, 1), nil),
		treeUsage(t, treeParent, treeParent, "b", "b", "response-b", "", treeTokens(200, 20, 2), nil),
		treeOwnerSettings(t, treeParent, "priority"), treeContext(t, "a", "a", "model-a"))
	u := treeTokens(10, 0, 1)
	writeSource(t, treePath(s, "current"), treeMeta(t, treeOther, treeOther, nil),
		treeContext(t, "current", "current", "gpt-5.4"), treeLegacy(t, u, u))
	scanFacts(t, s)

	// Version 14 could publish A before its context and remember only B.
	key := codexLedgerKey(codexDigest("response-a"), codexExecution, treeParent)
	identityExec(t, s, `UPDATE usage_events SET model='',turn_index=NULL WHERE event_key=?`, key)
	identityExec(t, s, `UPDATE usage_request_facts SET facts_json=json_set(facts_json,
'$.codex_rollout.representations[0].Model','','$.codex_rollout.representations[0].Index',0) WHERE event_key=?`, key)
	identityExec(t, s, `UPDATE usage_source_files SET parser_version=14,
turn_id=substr(turn_id,1,20)||json_set(json_remove(substr(turn_id,21),'$.rollout.pending_context_digests'),
'$.rollout.native_tail.AwaitingTurn',json('true')) WHERE path=?`, path)
	var opened atomic.Int32
	s.Open = func(source string) (SourceFile, error) {
		if source == path {
			opened.Add(1)
		} else {
			t.Error("current source was reopened during the upgrade")
		}
		return os.Open(source)
	}
	if result := scanFacts(t, s); result["replaced"] == 0 || opened.Load() != 1 {
		t.Fatalf("want one read of the older source: opened=%d stats=%v", opened.Load(), result)
	}
	s.Open = nil
	assertTreeExecution(t, s, "response-a", "a", "root", "model-a", 100, 1)
	if result := scanFacts(t, s); result["replaced"] != 0 {
		t.Fatalf("stable scan replayed an already upgraded source: %v", result)
	}
	appendSource(t, path, treeContext(t, "b", "b", "model-b"))
	if result := scanFacts(t, s); result["replaced"] == 0 {
		t.Fatalf("want the recovered pending turn to trigger a reread: %v", result)
	}
	assertTreeExecution(t, s, "response-b", "b", "root", "model-b", 200, 2)
}

func TestCodexRolloutAttributionTailReadBound(t *testing.T) {
	for _, pairs := range []int64{850, 1700} {
		t.Run(fmt.Sprint("pairs=", pairs), func(t *testing.T) {
			s := codexTreeService(t)
			path := treePath(s, "many-in-one-turn")
			last := treeTokens(100, 10, 5)
			pair := func(turn string, n int64) (string, string) {
				total := treeTokens(100*n, 10*n, 5*n)
				return treeUsage(t, treeParent, treeParent, turn, turn, fmt.Sprintf("resp-%d", n), "gpt-5.4", last, total),
					treeLegacy(t, last, total)
			}
			padding := treeJSON(t, treeAt, "response_item", map[string]any{
				"type": "message", "role": "assistant", "content": strings.Repeat("synthetic ", 115),
			})
			lines := []string{treeMeta(t, treeParent, treeParent, nil), treeContext(t, "turn", "turn", "gpt-5.4")}
			for n := int64(1); n <= pairs; n++ {
				exact, old := pair("turn", n)
				lines = append(lines, exact, padding, old)
			}
			writeSource(t, path, lines...)
			info, err := os.Stat(path)
			if err != nil || info.Size() < 1<<20 {
				t.Fatalf("fixture must exceed 1 MiB: %v %v", info, err)
			}
			scanFacts(t, s)
			var read int64
			s.Open = func(path string) (SourceFile, error) {
				file, err := os.Open(path)
				if err != nil {
					return nil, err
				}
				return countingSourceFile{File: file, bytes: &read}, nil
			}
			// updated is the number of stored requests the append completes;
			// replaced counts only those, as no source is read again from
			// its start.
			step := func(label string, expected int64, updated int, lines ...string) {
				t.Helper()
				read = 0
				appendSource(t, path, lines...)
				result := scanFacts(t, s)
				suffix := int64(len(strings.Join(lines, "\n")) + 1)
				t.Logf("%s source=%d suffix=%d read=%d updated=%d replaced=%d", label, info.Size(), suffix, read, result["updated"], result["replaced"])
				if read == 0 || read > 16<<10+3*suffix || result["updated"] != updated || result["replaced"] != updated || result["source_resets"] != 0 {
					t.Errorf("%s read=%d updated=%d replaced=%d source_resets=%d, want a bounded append updating %d", label, read,
						result["updated"], result["replaced"], result["source_resets"], updated)
				}
				var count, input, cached, output int64
				err := s.Store.DB.QueryRow(`SELECT COUNT(*),SUM(input_tokens),SUM(cached_input_tokens),SUM(output_tokens)
FROM usage_events WHERE client='codex'`).Scan(&count, &input, &cached, &output)
				if err != nil || count != expected || input != 100*expected || cached != 10*expected || output != 5*expected {
					t.Fatalf("%s requests=%d tokens=%d/%d/%d, want %d requests: %v", label, count, input, cached, output, expected, err)
				}
			}
			exact, old := pair("turn", pairs+1)
			step("same_turn_pair", pairs+1, 0, exact, old)
			exact, old = pair("turn", pairs+2)
			step("split_exact", pairs+2, 0, exact)
			step("split_legacy", pairs+2, 1, old)
			exact, old = pair("next", pairs+3)
			step("new_turn_pair", pairs+3, 0, treeContext(t, "next", "next", "gpt-5.4"), exact, old)
			exact, old = pair("next", pairs+4)
			step("same_next_turn_pair", pairs+4, 0, exact, old)
			s.Open = nil
			rebuildTreeLedger(t, s)
		})
	}
}

func TestCodexRolloutAttributionSpawnOpeningCoverage(t *testing.T) {
	for _, hasStartedAt := range []bool{true, false} {
		t.Run(fmt.Sprint("started-at=", hasStartedAt), func(t *testing.T) {
			s := codexTreeService(t)
			path := treePath(s, "spawn-legacy")
			meta := map[string]any{"source": map[string]any{
				"subagent": map[string]any{"thread_spawn": map[string]any{"parent_thread_id": treeParent}},
			}}
			start := func(at, turn string, input, total int64) []string {
				timeAt, err := time.Parse(time.RFC3339Nano, at)
				if err != nil {
					t.Fatal(err)
				}
				p := map[string]any{"type": "task_started", "turn_id": turn}
				if hasStartedAt {
					p["started_at"] = timeAt.Unix()
				}
				return []string{treeJSON(t, at, "event_msg", p),
					treeJSON(t, at, "turn_context", map[string]any{"turn_id": turn, "model": "gpt-5.4"}),
					treeJSON(t, at, "event_msg", map[string]any{"type": "token_count", "info": map[string]any{
						"last_token_usage": treeTokens(input, input/10, input/20), "total_token_usage": treeTokens(total, total/10, total/20),
					}})}
			}
			// A startup older than the thread carries no proof of local work.
			// One in the creation second is local, see
			// TestCodexRolloutAttributionRewrittenChildKeepsLocalRequests.
			first := start("2026-11-12T02:59:59Z", "one", 100, 100)
			second := start("2026-11-12T03:01:00Z", "two", 200, 300)
			type coverage struct {
				inherited, records, input, cached, output int64
			}
			assert := func(label string, calls int, measured int64, want coverage) {
				t.Helper()
				rows := treeLedger(t, s)
				var tokens int64
				for _, r := range rows {
					if r.owner != treeChild {
						t.Errorf("%s wrong owner: %+v", label, r)
					}
					tokens += r.input
				}
				var got coverage
				if err := s.Store.DB.QueryRow(`SELECT
COALESCE(json_extract(substr(turn_id,21),'$.rollout.counts.InheritedLegacy'),0),
COALESCE(json_extract(substr(turn_id,21),'$.rollout.opening_gap.records'),0),
COALESCE(json_extract(substr(turn_id,21),'$.rollout.opening_gap.input'),0),
COALESCE(json_extract(substr(turn_id,21),'$.rollout.opening_gap.cached'),0),
COALESCE(json_extract(substr(turn_id,21),'$.rollout.opening_gap.output'),0)
FROM usage_source_files WHERE path=?`, path).Scan(&got.inherited, &got.records, &got.input, &got.cached, &got.output); err != nil {
					t.Fatal(err)
				}
				t.Logf("%s invocations=%d input=%d coverage=%+v", label, len(rows), tokens, got)
				if len(rows) != calls || tokens != measured || got != want {
					t.Errorf("%s got calls=%d input=%d coverage=%+v, want calls=%d input=%d coverage=%+v", label, len(rows), tokens, got, calls, measured, want)
				}
			}
			writeSource(t, path, append([]string{treeMeta(t, treeChild, treeParent, meta)}, first...)...)
			scanFacts(t, s)
			assert("initial", 0, 0, coverage{records: 1, input: 100, cached: 10, output: 5})
			// Reopening a v11 checkpoint must reconstruct the withheld
			// records even when the rollout's identity and bytes match.
			identityExec(t, s, `UPDATE usage_source_files SET parser_version=11,
turn_id=substr(turn_id,1,20)||json_remove(json_set(substr(turn_id,21),
'$.rollout.counts.InheritedLegacy',1),'$.rollout.opening_gap') WHERE path=?`, path)
			scanFacts(t, s)
			assert("reopened_v11", 0, 0, coverage{records: 1, input: 100, cached: 10, output: 5})
			appendSource(t, path, second...)
			scanFacts(t, s)
			calls, measured, gap := 0, int64(0), coverage{records: 2, input: 300, cached: 30, output: 15}
			if hasStartedAt {
				calls, measured, gap = 1, 200, coverage{records: 1, input: 100, cached: 10, output: 5}
			}
			assert("append", calls, measured, gap)
			rebuildTreeLedger(t, s)
			assert("rebuild", calls, measured, gap)
			usage := treeTokens(100, 10, 5)
			appendSource(t, path, treeUsage(t, treeChild, treeParent, "one", "one", "late-local", "gpt-5.4", usage, usage))
			scanFacts(t, s)
			assert("late_owner_proof", 2, 300, coverage{})
			if got := treeLedger(t, s); !slices.ContainsFunc(got, func(r treeReadRow) bool {
				return r.turn == "one" && r.pair == "dual" && r.input == 100
			}) {
				t.Fatalf("late proof did not replace the old representation: %+v", got)
			}
			rebuildTreeLedger(t, s)
			// A newer source generation can supply the producer's explicit
			// local-history ordinal. Both earlier requests become verifiable.
			meta["subagent_history_start_ordinal"] = 1
			lines := append([]string{treeMeta(t, treeChild, treeParent, meta)}, first...)
			writeSource(t, path, append(lines, second...)...)
			scanFacts(t, s)
			assert("proven_boundary", 2, 300, coverage{})
			rebuildTreeLedger(t, s)
		})
	}
}

func TestCodexRolloutAttributionNineteenCrossTurnCompactions(t *testing.T) {
	s := codexTreeService(t)
	path := treePath(s, "compact")
	lines := []string{treeMeta(t, treeParent, treeParent, nil)}
	var in, cached, out int64
	for i := 0; i < 19; i++ {
		// Exact fixture totals from the approved duplicate-count example.
		input, cache, output := int64(371009), int64(110477), int64(1523)
		if i == 18 {
			input, cache, output = 7049168-in, 2099080-cached, 28941-out
		}
		in, cached, out = in+input, cached+cache, out+output
		response := fmt.Sprintf("compact-%d", i)
		usage := treeTokens(input, cache, output)
		lines = append(lines,
			treeUsage(t, treeParent, treeParent, fmt.Sprintf("compact-turn-%d", i), "root-turn", response, "gpt-5.4", usage, nil),
			treeJSON(t, treeAt, "compacted", map[string]any{"compaction_response_id": response, "latest_token_usage_record": map[string]any{"usage": treeTokens(900000000, 90, 90)}}),
			treeContext(t, fmt.Sprintf("following-%d", i), "root-turn", "other-model"),
			treeLegacy(t, usage, treeTokens(in, cached, out)))
	}
	writeSource(t, path, lines[:len(lines)-1]...)
	scanFacts(t, s)
	appendSource(t, path, lines[len(lines)-1])
	scanFacts(t, s)
	got := treeLedger(t, s)
	var actual [3]int64
	for _, row := range got {
		if row.pair != "compaction" || !row.measured || !strings.HasPrefix(row.turn, "compact-turn-") || row.model != "gpt-5.4" {
			t.Fatalf("incorrect compaction attribution: %+v", row)
		}
		actual[0] += row.input
		actual[1] += row.cached
		actual[2] += row.output
	}
	if len(got) != 19 || actual != [3]int64{7049168, 2099080, 28941} {
		t.Fatalf("requests=%d tokens=%v", len(got), actual)
	}
	rebuildTreeLedger(t, s)
}

func TestCodexRolloutAttributionForkExcludesInheritedWithOrWithoutOriginal(t *testing.T) {
	for _, secondMeta := range []bool{false, true} {
		t.Run(fmt.Sprint("second-meta=", secondMeta), func(t *testing.T) {
			s := codexTreeService(t)
			path := treePath(s, "fork")
			local := treeTokens(70, 7, 2)
			copied := treeTokens(10, 1, 1)
			start := func(turn string) string {
				return treeJSON(t, treeAt, "event_msg", map[string]any{"type": "task_started", "turn_id": turn})
			}
			lines := []string{treeMeta(t, treeChild, treeParent, map[string]any{"forked_from_id": treeParent})}
			if secondMeta {
				lines = append(lines, treeMeta(t, treeParent, treeParent, nil))
			}
			lines = append(lines, start("parent-turn"), treeContext(t, "parent-turn", "parent-turn", "gpt-5.4"))
			for i := int64(1); i <= 339; i++ {
				lines = append(lines, treeLegacy(t, copied, treeTokens(i*10, i, i)))
			}
			lines = append(lines, treeUsage(t, treeParent, treeParent, "parent-turn", "parent-turn", "copied", "gpt-5.4", copied, nil),
				treeJSON(t, treeAt, "response_item", map[string]any{"type": "function_call", "name": "read", "call_id": "prior"}),
				start("my-turn"), treeContext(t, "my-turn", "my-turn", "gpt-5.4"), treeLegacy(t, local, treeTokens(3460, 346, 341)))
			writeSource(t, path, lines...)
			scanFacts(t, s)
			if got := treeLedger(t, s); len(got) != 0 {
				t.Fatalf("unresolved opening published: %+v", got)
			}
			appendSource(t, path, treeJSON(t, treeLater, "response_item", map[string]any{"type": "function_call", "name": "read", "call_id": "local"}))
			scanFacts(t, s)
			got := treeLedger(t, s)
			if len(got) != 1 || got[0].owner != treeChild || got[0].turn != "my-turn" || got[0].input != 70 || got[0].cached != 7 || got[0].output != 2 {
				t.Fatalf("missing-original fork: %+v", got)
			}
			if rows := tableRows(t, s, "SELECT activity_key FROM usage_tool_calls"); len(rows) != 1 || !strings.Contains(rows[0], treeChild+":local") {
				t.Fatalf("activity escaped canonical owner/fork gate: %v", rows)
			}
			writeSource(t, treePath(s, "original"), treeMeta(t, treeParent, treeParent, nil),
				treeContext(t, "parent-turn", "parent-turn", "gpt-5.4"), treeLegacy(t, copied, copied))
			scanFacts(t, s)
			if after := treeLedger(t, s); len(after) != 2 || !slices.Contains(after, got[0]) {
				t.Fatalf("fork changed upon finding original: %+v", after)
			}
			rebuildTreeLedger(t, s)
		})
	}
}

func TestCodexRolloutAttributionForkUsesExplicitBoundaryOrFreshStartup(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(fmt.Sprint("explicit=", explicit), func(t *testing.T) {
			s := codexTreeService(t)
			path := treePath(s, "fork")
			old := treeTokens(59, 5, 1)
			body := []string{
				treeJSON(t, treeAt, "event_msg", map[string]any{"type": "task_started", "turn_id": "inherited"}),
				treeContext(t, "inherited", "inherited", "gpt-5.4"),
				treeJSON(t, treeLater, "event_msg", map[string]any{"type": "token_count",
					"info": map[string]any{"last_token_usage": old, "total_token_usage": old}}),
			}
			meta := map[string]any{"forked_from_id": treeParent}
			if explicit {
				meta["subagent_history_start_ordinal"] = 1 + len(body)
			}
			writeSource(t, path, append([]string{treeMeta(t, treeChild, treeParent, meta)}, body...)...)
			scanFacts(t, s)
			if got := treeLedger(t, s); len(got) != 0 {
				t.Fatalf("timestamp movement in inherited history admitted copied usage: %+v", got)
			}
			tstamp, err := time.Parse(time.RFC3339, treeLater)
			if err != nil {
				t.Fatal(err)
			}
			appendSource(t, path, treeJSON(t, treeLater, "event_msg", map[string]any{"type": "task_started",
				"turn_id": "fresh", "started_at": tstamp.Unix()}),
				treeContext(t, "fresh", "fresh", "gpt-5.4"),
				treeLegacy(t, treeTokens(80, 10, 3), treeTokens(139, 15, 4)))
			scanFacts(t, s)
			if got := treeLedger(t, s); len(got) != 1 || got[0].owner != treeChild || got[0].turn != "fresh" || got[0].input != 80 {
				t.Fatalf("local request after fork boundary: %+v", got)
			}
			rebuildTreeLedger(t, s)
		})
	}
}

func guardianChildLines(t *testing.T, owner, parent, response, requesterTurn string, input int64) []string {
	return []string{
		treeMeta(t, owner, parent, map[string]any{"parent_thread_id": parent, "thread_source": "guardian_review",
			"source": map[string]any{"subagent": map[string]any{"other": "guardian"}}}),
		treeJSON(t, treeAt, "event_msg", map[string]any{"type": "task_started", "turn_id": "execution-turn"}),
		treeContext(t, "execution-turn", requesterTurn, "gpt-5.4"),
		treeUsage(t, owner, parent, "execution-turn", requesterTurn, response, "gpt-5.4", treeTokens(input, 10, 10), nil),
	}
}

func TestCodexRolloutAttributionGuardianTransferRewriteAndOrder(t *testing.T) {
	for _, childFirst := range []bool{false, true} {
		t.Run(fmt.Sprint("child-first=", childFirst), func(t *testing.T) {
			s := codexTreeService(t)
			s.Now = func() time.Time { return time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC) }
			parent, child := treePath(s, "requester"), treePath(s, "executor")
			parentLines := []string{treeMeta(t, treeParent, treeParent, nil),
				treeGuardian(t, "same-response", "origin-turn", "", 100)}
			childLines := guardianChildLines(t, treeChild, treeParent, "same-response", "origin-turn", 100)
			if childFirst {
				writeSource(t, child, childLines...)
				scanFacts(t, s)
				if row := treeLedger(t, s); len(row) != 1 || row[0].owner != treeChild ||
					!row[0].measured || row[0].model != "gpt-5.4" {
					t.Fatalf("child-only facts: %+v", row)
				}
				identityExec(t, s, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact,ambiguity_reason)
				  VALUES(82,'codex','official','1','2026-11-12T02:59:00Z','2026-11-12T03:01:00Z',1,'');
				  INSERT INTO usage_run_bindings(event_key,run_id) SELECT event_key,82 FROM usage_events`)
				writeSource(t, parent, parentLines...)
			} else {
				writeSource(t, parent, parentLines...)
				scanFacts(t, s)
				if row := treeLedger(t, s); len(row) != 1 || row[0].scope != codexGuardian ||
					row[0].owner != treeParent || row[0].input != 100 || row[0].model != "" {
					t.Fatalf("parent-only facts: %+v", row)
				}
				own, paging, err := s.SessionInvocations(context.Background(), "codex", treeParent, 1, 20, false)
				if err != nil || len(own) != 0 || paging.Total != 0 {
					t.Fatalf("parent-only usage showed as own: %v %+v %v", own, paging, err)
				}
				prices, err := s.PriceInvocations(context.Background(), InvocationPricingFilter{Client: "codex"})
				if err != nil || len(prices.Invocations) != 1 || prices.Invocations[0].APIEquivalent.Amount != nil ||
					prices.Invocations[0].ObservedModel != "" {
					t.Fatalf("parent-only unknown pricing: %+v %v", prices, err)
				}
				writeSource(t, child, childLines...)
			}
			scanFacts(t, s)
			row := treeLedger(t, s)
			if len(row) != 1 || row[0].key != codexLedgerKey(codexDigest("same-response"), codexGuardian, treeParent) ||
				row[0].scope != codexExecution || row[0].owner != treeChild || row[0].turn != "execution-turn" ||
				row[0].input != 100 || row[0].output != 10 || row[0].model != "gpt-5.4" {
				t.Fatalf("transferred ledger: %+v", row)
			}
			if childFirst {
				if n := identityCount(t, s, "SELECT count(*) FROM usage_run_bindings WHERE event_key=? AND run_id=82", row[0].key); n != 1 {
					t.Fatalf("equivalent canonical key did not inherit the run binding: %d", n)
				}
			}
			prices, err := s.PriceInvocations(context.Background(), InvocationPricingFilter{Client: "codex"})
			if err != nil || len(prices.Invocations) != 1 || prices.Invocations[0].APIEquivalent.Amount == nil ||
				prices.Invocations[0].ObservedModel != "gpt-5.4" {
				t.Fatalf("observed execution model did not complete pricing: %+v %v", prices, err)
			}
			rebuildTreeLedger(t, s)
			writeSource(t, child, childLines[:1]...)
			scanFacts(t, s)
			charged := row
			if row = treeLedger(t, s); !slices.Equal(row, charged) {
				t.Fatalf("truncation changed the charged execution: %+v -> %+v", charged, row)
			}
			if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE source_path GLOB 'detached:codex:*'`); n != 1 {
				t.Fatalf("truncation detached %d executions", n)
			}
			writeSource(t, child, childLines...)
			scanFacts(t, s)
			if err := os.Remove(child); err != nil {
				t.Fatal(err)
			}
			scanFacts(t, s)
			if row = treeLedger(t, s); !slices.Equal(row, charged) {
				t.Fatalf("removal changed the charged execution: %+v -> %+v", charged, row)
			}
		})
	}
}

func TestCodexRolloutAttributionConflictsRetainOccurrenceAndIndependentExecutions(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		t.Run(fmt.Sprint("reverse=", reverse), func(t *testing.T) {
			s := codexTreeService(t)
			path := treePath(s, "conflict")
			newUse := func(n int64) string {
				return treeUsage(t, treeParent, treeParent, "p-turn", "p-turn", "same", "gpt-5.4", treeTokens(n, 10, 1), nil)
			}
			first, second := int64(100), int64(120)
			if reverse {
				first, second = second, first
			}
			writeSource(t, path, treeMeta(t, treeParent, treeParent, nil), treeContext(t, "p-turn", "p-turn", "gpt-5.4"), newUse(first))
			scanFacts(t, s)
			appendSource(t, path, newUse(second))
			scanFacts(t, s)
			got := treeLedger(t, s)
			if len(got) != 1 || !got[0].measured || got[0].input != first || got[0].warning != codexResponseConflict {
				t.Fatalf("conflict changed the charged invocation: %+v", got)
			}
			ctx := context.Background()
			if global, err := s.events(ctx, "codex", ""); err != nil || len(global) != 1 {
				t.Fatalf("global total lost its charged invocation: %v %v", global, err)
			}
			if own, pg, err := s.SessionInvocations(ctx, "codex", treeParent, 1, 10, false); err != nil || len(own) != 1 || pg.Total != 1 {
				t.Fatalf("own total lost its charged invocation: %v %+v %v", own, pg, err)
			}
			if n := identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'`); n != 1 {
				t.Fatalf("conflict has %d pending candidates", n)
			}
			rebuildTreeLedger(t, s)
			appendSource(t, path, treeJSON(t, treeAt, "event_msg", map[string]any{
				"type": "raw_response_completed", "response_id": "same", "token_usage": treeTokens(120, 10, 1),
			}))
			scanFacts(t, s)
			wantPending := 1
			if reverse {
				wantPending = 0
			}
			if n := identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'`); n != wantPending {
				t.Fatalf("raw proof resolved %d pending candidates, want %d remaining", n, wantPending)
			}
			other := treePath(s, "independent")
			writeSource(t, other, treeMeta(t, treeOther, treeOther, nil),
				treeUsage(t, treeOther, treeOther, "z-turn", "z-turn", "same", "gpt-5.4", treeTokens(50, 2, 1), nil))
			requester := treePath(s, "unlinked-requester")
			writeSource(t, requester, treeMeta(t, treeChild, treeChild, nil), treeGuardian(t, "same", "unknown-turn", "gpt-5.4", 200))
			scanFacts(t, s)
			byOwner := map[string]treeReadRow{}
			for _, row := range treeLedger(t, s) {
				byOwner[row.owner] = row
			}
			if len(byOwner) != 3 || byOwner[treeParent].input != first ||
				(byOwner[treeParent].warning != "") != !reverse ||
				byOwner[treeOther].input != 50 || byOwner[treeOther].scope != codexExecution ||
				byOwner[treeChild].measured || byOwner[treeChild].warning != codexResponseConflict {
				t.Fatalf("proof or cross-root settlement incorrect: %+v", byOwner)
			}
			rebuildTreeLedger(t, s)
		})
	}
}

func TestCodexRolloutAttributionUnplacedResponseCountsOnce(t *testing.T) {
	s := codexTreeService(t)
	const independent = "8199b283-4635-4e6a-acb0-be35e3af2604"
	writeSource(t, treePath(s, "requester"), treeMeta(t, treeParent, treeParent, nil),
		treeGuardian(t, "contested", "origin-turn", "gpt-5.4", 100))
	writeSource(t, treePath(s, "possible-a"), guardianChildLines(t, treeChild, treeParent, "contested", "origin-turn", 100)...)
	writeSource(t, treePath(s, "possible-b"), guardianChildLines(t, treeOther, treeParent, "contested", "origin-turn", 100)...)
	writeSource(t, treePath(s, "unrelated"), treeMeta(t, independent, independent, nil),
		treeUsage(t, independent, independent, "own", "own", "contested", "gpt-5.4", treeTokens(42, 1, 1), nil))
	scanFacts(t, s)
	rows := treeLedger(t, s)
	if len(rows) != 2 || !slices.ContainsFunc(rows, func(r treeReadRow) bool {
		return r.owner == treeChild && r.scope == codexExecution && r.input == 100 && r.measured && r.warning == codexResponseConflict
	}) || !slices.ContainsFunc(rows, func(r treeReadRow) bool {
		return r.owner == independent && r.scope == codexExecution && r.input == 42 && r.measured
	}) {
		t.Fatalf("contested response changed its charged execution or blocked the independent one: %+v", rows)
	}
	rebuildTreeLedger(t, s)
}

func TestCodexRolloutAttributionCompressedAndInterruptedPublication(t *testing.T) {
	s := codexTreeService(t)
	ctx := context.Background()
	path := treePath(s, "replace")
	first := treeUsage(t, treeParent, treeParent, "turn", "turn", "first", "gpt-5.4", treeTokens(900, 90, 9), nil)
	writeSource(t, path, treeMeta(t, treeParent, treeParent, nil), first)
	scanFacts(t, s)
	before := treeLedger(t, s)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	frame := rolloutEncoder(t).EncodeAll(raw, nil)
	writeRolloutBytes(t, path+".zst", frame)
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if changes := scanFacts(t, s); changes["source_resets"] != 0 || !slices.Equal(treeLedger(t, s), before) {
		t.Fatalf("equivalent compression: %+v %+v", changes, treeLedger(t, s))
	}
	second := treeUsage(t, treeParent, treeParent, "turn", "turn", "second", "gpt-5.4", treeTokens(100, 1, 1), nil)
	partial := append(slices.Clone(raw), []byte(second)...)
	if err = os.WriteFile(path+".zst", rolloutEncoder(t).EncodeAll(partial, nil), 0600); err != nil {
		t.Fatal(err)
	}
	scanFacts(t, s)
	if !slices.Equal(treeLedger(t, s), before) {
		t.Fatal("incomplete record changed the committed ledger")
	}
	if err = os.WriteFile(path+".zst", rolloutEncoder(t).EncodeAll(append(partial, '\n'), nil), 0600); err != nil {
		t.Fatal(err)
	}
	s.Open = func(string) (SourceFile, error) { return nil, fs.ErrPermission }
	if _, err = s.Scan(ctx); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("unreadable source error=%v", err)
	}
	if !slices.Equal(treeLedger(t, s), before) {
		t.Fatal("unreadable generation replaced committed data")
	}
	s.Open = nil
	if _, err = s.Store.DB.Exec(`CREATE TRIGGER reject_codex_checkpoint BEFORE UPDATE ON usage_source_files
		BEGIN SELECT RAISE(ABORT, 'synthetic checkpoint interruption'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Scan(ctx); err == nil || !strings.Contains(err.Error(), "synthetic checkpoint interruption") {
		t.Fatalf("expected failed publication: %v", err)
	}
	if !slices.Equal(treeLedger(t, s), before) {
		t.Fatal("checkpoint failure left half of a source published")
	}
	if _, err = s.Store.DB.Exec("DROP TRIGGER reject_codex_checkpoint"); err != nil {
		t.Fatal(err)
	}
	scanFacts(t, s)
	if after := treeLedger(t, s); len(after) != 2 || !slices.Contains(after, before[0]) {
		t.Fatalf("retry result: %+v", after)
	}
	s.Open = func(string) (SourceFile, error) {
		t.Error("unchanged scan opened source")
		return nil, fs.ErrPermission
	}
	scanFacts(t, s)
	s.Open = nil
	rebuildTreeLedger(t, s)
}

func TestCodexRolloutAttributionLegacyExceptionsRemainHistorical(t *testing.T) {
	s := codexTreeService(t)
	path := treePath(s, "legacy")
	lines := []string{treeMeta(t, treeParent, treeParent, nil)}
	for i := 0; i < 42; i++ {
		lines = append(lines, treeLegacy(t, treeTokens(100, 0, 1), nil))
	}
	lines = append(lines, treeContext(t, "legacy-turn", "legacy-turn", "gpt-5.4"),
		treeLegacy(t, treeTokens(200, 20, 10), treeTokens(200, 20, 10)))
	for i := int64(0); i < 6; i++ {
		lines = append(lines, treeLegacy(t, treeTokens(10, 1, 1), treeTokens(180-i*10, 18-i, 9-i)))
	}
	writeSource(t, path, lines...)
	scanFacts(t, s)
	got := treeLedger(t, s)
	var input int64
	for _, row := range got {
		input += row.input
	}
	if len(got) != 7 || input != 260 {
		t.Fatalf("legacy fallback changed: %+v", got)
	}
	var state parseState
	if err := s.Store.DB.QueryRow("SELECT turn_id FROM usage_source_files WHERE path=?", path).Scan(&state.turn); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreCodexSignalCursor(&state); err != nil || state.codexRollout.Counts.LegacyWithoutTurn != 42 {
		t.Fatalf("missing turn coverage = %+v err=%v", state.codexRollout.Counts, err)
	}
	rebuildTreeLedger(t, s)
}

// The helpers below build the shapes an isolated replay found in real
// rollouts. Every value is synthetic.
func treeStart(t *testing.T, at, turn string, startedAt any) string {
	p := map[string]any{"type": "task_started", "turn_id": turn}
	if startedAt != nil {
		p["started_at"] = startedAt
	}
	return treeJSON(t, at, "event_msg", p)
}

func treeLegacyAt(t *testing.T, at string, usage, total map[string]any) string {
	return treeJSON(t, at, "event_msg", map[string]any{"type": "token_count",
		"info": map[string]any{"last_token_usage": usage, "total_token_usage": total}})
}

func treeSourceCounts(t *testing.T, s *Service, path string) (inherited, withheld int64) {
	t.Helper()
	if err := s.Store.DB.QueryRow(`SELECT
COALESCE(json_extract(substr(turn_id,21),'$.rollout.counts.InheritedLegacy'),0),
COALESCE(json_extract(substr(turn_id,21),'$.rollout.opening_gap.records'),0)
FROM usage_source_files WHERE path=?`, path).Scan(&inherited, &withheld); err != nil {
		t.Fatal(err)
	}
	return inherited, withheld
}

func treeInputs(rows []treeReadRow) []int64 {
	out := make([]int64, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.input)
	}
	slices.Sort(out)
	return out
}

func TestCodexRolloutAttributionRewrittenChildKeepsLocalRequests(t *testing.T) {
	created, err := time.Parse(time.RFC3339, treeAt)
	if err != nil {
		t.Fatal(err)
	}
	const batch, later, muchLater = "2026-11-12T03:00:00.180Z", "2026-11-12T03:00:05Z", "2026-11-12T03:10:00Z"
	spawn := map[string]any{"subagent": map[string]any{"thread_spawn": map[string]any{"parent_thread_id": treeParent}}}
	// One local turn in the old single-representation format.
	localTurn := func(at string, turn string, startedAt int64, base int64, inputs ...int64) []string {
		lines := []string{treeStart(t, at, turn, startedAt), treeJSON(t, at, "turn_context", map[string]any{"turn_id": turn, "model": "gpt-5.4"})}
		for _, input := range inputs {
			base += input
			lines = append(lines, treeLegacyAt(t, at, treeTokens(input, 0, 1), treeTokens(base, 0, base/100)))
		}
		return lines
	}
	// The old fork writer wraps the copied requests in a startup that has
	// the copy time and no turn context.
	copied := []string{treeStart(t, batch, "ut-1", created.Unix()),
		treeLegacyAt(t, batch, treeTokens(1000, 0, 1), treeTokens(1000, 0, 10)),
		treeLegacyAt(t, batch, treeTokens(2000, 0, 1), treeTokens(3000, 0, 30))}
	for _, tc := range []struct {
		name      string
		meta      map[string]any
		body      [][]string
		ordinal   func(records int) any
		want      []int64
		inherited int64
		withheld  int64
		bareMeta  bool
	}{
		{name: "spawn pointing at its parent, ordinal at the end",
			meta:    map[string]any{"source": spawn, "parent_thread_id": treeParent, "thread_source": "subagent"},
			body:    [][]string{localTurn(later, "own", created.Unix(), 0, 110, 120)},
			ordinal: func(records int) any { return records }, want: []int64{110, 120}},
		{name: "spawn in the creation second without an ordinal",
			meta: map[string]any{"source": spawn, "parent_thread_id": treeParent, "timestamp": "2026-11-12T03:00:00.400Z"},
			body: [][]string{localTurn("2026-11-12T03:00:00.600Z", "own", created.Unix(), 0, 130)}, want: []int64{130}},
		{name: "untyped helper, ordinal at the end",
			meta:    map[string]any{"source": map[string]any{"subagent": map[string]any{"other": "guardian"}}, "parent_thread_id": treeParent, "thread_source": "subagent"},
			body:    [][]string{localTurn(later, "own", created.Unix(), 0, 140)},
			ordinal: func(records int) any { return records }, want: []int64{140}},
		{name: "fork whose local turn runs on after the copy, ordinal at the end",
			meta: map[string]any{"source": spawn, "parent_thread_id": treeParent, "forked_from_id": treeParent},
			body: [][]string{copied, {treeStart(t, batch, "own", created.Unix()),
				treeJSON(t, later, "turn_context", map[string]any{"turn_id": "own", "model": "gpt-5.4"}),
				treeLegacyAt(t, later, treeTokens(150, 0, 1), treeTokens(3150, 0, 31)),
				treeLegacyAt(t, muchLater, treeTokens(160, 0, 1), treeTokens(3310, 0, 33))}},
			ordinal: func(records int) any { return records }, want: []int64{150, 160}, inherited: 2},
		// The wrapped copies stay out even though nothing else holds them.
		// Every turn with its own context and a start not older than the fork
		// is local, wherever the rewritten timestamps put it.
		{name: "fork rewritten at one instant keeps every turn with its own context",
			meta: map[string]any{"source": spawn, "parent_thread_id": treeParent, "forked_from_id": treeParent},
			body: [][]string{copied, localTurn(treeAt, "earlier", created.Unix(), 3000, 170),
				localTurn(treeAt, "last", created.Unix()+600, 3170, 180, 190)},
			ordinal: func(records int) any { return records }, want: []int64{170, 180, 190}, inherited: 2},
		{name: "fork with two local turns in the creation second",
			meta: map[string]any{"source": spawn, "parent_thread_id": treeParent, "forked_from_id": treeParent},
			body: [][]string{copied, localTurn(batch, "first", created.Unix(), 3000, 310),
				localTurn(batch, "second", created.Unix(), 3310, 320)},
			want: []int64{310, 320}, inherited: 2},
		{name: "fork whose first meta has no outer timestamp",
			meta: map[string]any{"source": spawn, "parent_thread_id": treeParent, "forked_from_id": treeParent}, bareMeta: true,
			body: [][]string{copied, localTurn(batch, "first", created.Unix(), 3000, 330),
				localTurn(later, "second", created.Unix()+5, 3330, 340)},
			want: []int64{330, 340}, inherited: 2},
		{name: "fork whose records are stamped before its meta",
			meta: map[string]any{"source": spawn, "parent_thread_id": treeParent, "forked_from_id": treeParent},
			body: [][]string{{treeStart(t, "2026-11-12T02:58:00Z", "ut-1", created.Unix()),
				treeLegacyAt(t, "2026-11-12T02:58:00Z", treeTokens(1000, 0, 1), treeTokens(1000, 0, 10))},
				localTurn("2026-11-12T02:58:00Z", "own", created.Unix(), 1000, 350)},
			want: []int64{350}, inherited: 1},
		// The second review round named this shape "fork with a true ordinal
		// behind a same-second parent turn" and expected the turn before the
		// ordinal to be excluded as a copy. These bytes cannot come from a
		// fork whose ordinal was written at creation. Codex writes that
		// ordinal only for a paginated child (openai/codex, codex-rs/
		// thread-store/src/live_thread.rs, create_with_inherited_model_context)
		// and drops every token count from the context such a child inherits
		// (codex-rs/core/src/agent/control/spawn.rs from rust-v0.145.0 to
		// rust-v0.165.0, codex-rs/core/src/agent/history.rs
		// sanitize_forked_rollout_item at rust-v0.169.0). A token count before
		// the ordinal therefore means the rollout migration stamped it
		// (codex-rs/thread-store/src/local/rollout_migration.rs
		// migrate_one_rollout, which calls rewrite_subagent_history_boundary
		// with the record count, since rust-v0.148.0). The stamp covers the
		// whole rollout as it stood, the fork's own turns included, and says
		// nothing about any one of them. The shape decides, and it reads a
		// turn of the fork's own second with its own context as local.
		{name: "fork with a stamped ordinal behind a same-second turn that counted tokens",
			meta: map[string]any{"source": spawn, "parent_thread_id": treeParent, "forked_from_id": treeParent},
			body: [][]string{localTurn(batch, "first", created.Unix(), 0, 1000),
				{treeJSON(t, batch, "event_msg", map[string]any{"type": "thread_settings_applied", "thread_id": treeChild})},
				localTurn(later, "own", created.Unix()+2, 1000, 360)},
			ordinal: func(int) any { return 4 }, want: []int64{360, 1000}},
		// A stamped ordinal settles nothing before it. What no startup or an
		// undated one opened stays a reported gap.
		{name: "fork with a stamped ordinal behind unresolved records",
			meta: map[string]any{"source": spawn, "parent_thread_id": treeParent, "forked_from_id": treeParent},
			body: [][]string{{treeLegacyAt(t, batch, treeTokens(1000, 0, 1), treeTokens(1000, 0, 10)),
				treeStart(t, batch, "undated", nil),
				treeLegacyAt(t, batch, treeTokens(2000, 0, 1), treeTokens(3000, 0, 30))},
				localTurn(later, "own", created.Unix()+2, 3000, 370)},
			ordinal: func(int) any { return 4 }, want: []int64{370}, withheld: 2},
		// The wrapped copies of a stamped fork are still copies when the
		// ordinal arrives before any turn of its own.
		{name: "fork with a stamped ordinal behind only wrapped copies",
			meta:    map[string]any{"source": spawn, "parent_thread_id": treeParent, "forked_from_id": treeParent},
			body:    [][]string{copied, localTurn(later, "own", created.Unix()+2, 3000, 375)},
			ordinal: func(int) any { return 4 }, want: []int64{375}, inherited: 2},
		// A request of the thread itself before the ordinal shows the ordinal
		// was stamped later, with no token count there to show it.
		{name: "fork whose own request precedes its ordinal",
			meta: map[string]any{"source": spawn, "parent_thread_id": treeParent, "forked_from_id": treeParent},
			body: [][]string{{treeStart(t, batch, "first", created.Unix()),
				treeJSON(t, batch, "turn_context", map[string]any{"turn_id": "first", "model": "gpt-5.4"}),
				treeUsage(t, treeChild, treeParent, "first", "first", "own-before-ordinal", "gpt-5.4", treeTokens(480, 0, 1), nil),
				treeJSON(t, later, "event_msg", map[string]any{"type": "thread_settings_applied", "thread_id": treeChild})},
				localTurn(later, "second", created.Unix()+5, 0, 490)},
			ordinal: func(int) any { return 4 }, want: []int64{480, 490}},
		// An ordinal written after the thread's own later work does not turn
		// that work into history once the file grows past it.
		// The migration can stamp a rollout between two records of a turn.
		// The turn goes on after the ordinal and keeps its context.
		{name: "fork stamped in the middle of its first turn",
			meta: map[string]any{"source": spawn, "parent_thread_id": treeParent, "forked_from_id": treeParent},
			body: [][]string{copied, {treeStart(t, batch, "first", created.Unix()),
				treeJSON(t, batch, "turn_context", map[string]any{"turn_id": "first", "model": "gpt-5.4"})},
				{treeLegacyAt(t, later, treeTokens(380, 0, 1), treeTokens(3380, 0, 33))}},
			ordinal: func(int) any { return 6 }, want: []int64{380}, inherited: 2},
		// A startup still waiting for its context at the stamp ends there as
		// a wrapper would at the next startup.
		{name: "fork stamped between a startup and its context",
			meta: map[string]any{"source": spawn, "parent_thread_id": treeParent, "forked_from_id": treeParent},
			body: [][]string{{treeStart(t, batch, "first", created.Unix()),
				treeLegacyAt(t, batch, treeTokens(1000, 0, 1), treeTokens(1000, 0, 10)),
				treeLegacyAt(t, batch, treeTokens(2000, 0, 1), treeTokens(3000, 0, 30))},
				{treeJSON(t, later, "turn_context", map[string]any{"turn_id": "first", "model": "gpt-5.4"}),
					treeLegacyAt(t, later, treeTokens(395, 0, 1), treeTokens(3395, 0, 33))}},
			ordinal: func(int) any { return 4 }, want: []int64{395}, inherited: 2},
		// With no token count before the ordinal, a turn begun after the
		// creation second is what shows the stamp.
		{name: "fork stamped in the middle of a later turn",
			meta: map[string]any{"source": spawn, "parent_thread_id": treeParent, "forked_from_id": treeParent},
			body: [][]string{{treeStart(t, batch, "first", created.Unix()),
				treeJSON(t, batch, "turn_context", map[string]any{"turn_id": "first", "model": "gpt-5.4"})},
				{treeStart(t, later, "second", created.Unix()+5),
					treeJSON(t, later, "turn_context", map[string]any{"turn_id": "second", "model": "gpt-5.4"})},
				{treeLegacyAt(t, muchLater, treeTokens(385, 0, 1), treeTokens(385, 0, 3))}},
			ordinal: func(int) any { return 5 }, want: []int64{385}},
		{name: "fork whose ordinal was written after its own work",
			meta: map[string]any{"source": spawn, "parent_thread_id": treeParent, "forked_from_id": treeParent},
			body: [][]string{copied, localTurn(batch, "first", created.Unix(), 3000, 380),
				localTurn(later, "second", created.Unix()+5, 3380, 390),
				localTurn(muchLater, "third", created.Unix()+600, 3770, 400)},
			ordinal: func(records int) any { return records - 3 }, want: []int64{380, 390, 400}, inherited: 2},
		// A turn begun after the creation second cannot be a copy, so the
		// ordinal that follows it was written afterwards as well.
		{name: "fork whose ordinal follows a turn begun after its creation second",
			meta: map[string]any{"source": spawn, "parent_thread_id": treeParent, "forked_from_id": treeParent},
			body: [][]string{copied, localTurn(later, "first", created.Unix()+5, 3000, 450),
				localTurn(muchLater, "second", created.Unix()+600, 3450, 460)},
			ordinal: func(records int) any { return records - 3 }, want: []int64{450, 460}, inherited: 2},
		// A copied parent turn is history by its start time alone, whatever
		// timestamps its records carry.
		{name: "fork whose copied parent turn keeps differing timestamps",
			meta: map[string]any{"source": spawn, "parent_thread_id": treeParent, "forked_from_id": treeParent},
			body: [][]string{{treeStart(t, batch, "parent-turn", created.Unix()-900),
				treeJSON(t, batch, "turn_context", map[string]any{"turn_id": "parent-turn", "model": "gpt-5.4"}),
				treeLegacyAt(t, later, treeTokens(1000, 0, 1), treeTokens(1000, 0, 10))},
				localTurn(muchLater, "own", created.Unix()+600, 1000, 470)},
			want: []int64{470}, inherited: 1},
		{name: "helper whose ordinal was written after its own work",
			meta: map[string]any{"source": map[string]any{"subagent": map[string]any{"other": "guardian"}}, "parent_thread_id": treeParent, "thread_source": "guardian_review"},
			body: [][]string{localTurn(batch, "first", created.Unix(), 0, 410),
				localTurn(muchLater, "second", created.Unix()+600, 410, 420)},
			ordinal: func(records int) any { return records - 3 }, want: []int64{410, 420}},
		// A startup that cannot be dated is local only once the records leave
		// the replayed instant. Until then its requests are a reported gap.
		{name: "fork with an undated startup that never leaves the copy instant",
			meta: map[string]any{"source": spawn, "parent_thread_id": treeParent, "forked_from_id": treeParent},
			body: [][]string{{treeStart(t, treeAt, "parent-turn", nil),
				treeJSON(t, treeAt, "turn_context", map[string]any{"turn_id": "parent-turn", "model": "gpt-5.4"}),
				treeLegacyAt(t, treeAt, treeTokens(1000, 0, 1), treeTokens(1000, 0, 10)),
				treeStart(t, treeAt, "own", nil),
				treeJSON(t, treeAt, "turn_context", map[string]any{"turn_id": "own", "model": "gpt-5.4"}),
				treeLegacyAt(t, treeAt, treeTokens(430, 0, 1), treeTokens(1430, 0, 14))}},
			want: []int64{}, inherited: 1, withheld: 1},
		{name: "fork with an undated startup that runs on after the copy",
			meta: map[string]any{"source": spawn, "parent_thread_id": treeParent, "forked_from_id": treeParent},
			body: [][]string{{treeStart(t, treeAt, "parent-turn", nil),
				treeJSON(t, treeAt, "turn_context", map[string]any{"turn_id": "parent-turn", "model": "gpt-5.4"}),
				treeLegacyAt(t, treeAt, treeTokens(1000, 0, 1), treeTokens(1000, 0, 10)),
				treeStart(t, treeAt, "own", nil),
				treeJSON(t, treeAt, "turn_context", map[string]any{"turn_id": "own", "model": "gpt-5.4"}),
				treeLegacyAt(t, later, treeTokens(440, 0, 1), treeTokens(1440, 0, 14))}},
			want: []int64{440}, inherited: 1},
		// A token count before the ordinal marks a stamp here as well. The
		// startup older than the fork excludes the turn either way.
		{name: "fork with a stamped ordinal behind an older parent turn",
			meta: map[string]any{"source": spawn, "parent_thread_id": treeParent, "forked_from_id": treeParent},
			body: [][]string{{treeStart(t, batch, "parent-turn", created.Unix()-900),
				treeJSON(t, batch, "turn_context", map[string]any{"turn_id": "parent-turn", "model": "gpt-5.4"}),
				treeLegacyAt(t, batch, treeTokens(1000, 0, 1), treeTokens(1000, 0, 10))},
				{treeStart(t, batch, "own", created.Unix()),
					treeJSON(t, later, "turn_context", map[string]any{"turn_id": "own", "model": "gpt-5.4"}),
					treeLegacyAt(t, later, treeTokens(210, 0, 1), treeTokens(1210, 0, 12))}},
			ordinal: func(int) any { return 4 }, want: []int64{210}, inherited: 1},
		{name: "untyped helper with a true ordinal",
			meta: map[string]any{"source": map[string]any{"subagent": map[string]any{"other": "guardian"}}, "parent_thread_id": treeParent, "thread_source": "subagent"},
			body: [][]string{{treeJSON(t, batch, "turn_context", map[string]any{"turn_id": "parent-turn", "model": "gpt-5.4"}),
				treeLegacyAt(t, batch, treeTokens(1000, 0, 1), treeTokens(1000, 0, 10))},
				localTurn(later, "own", created.Unix(), 1000, 230)},
			ordinal: func(int) any { return 3 }, want: []int64{230}, inherited: 1},
		{name: "helper with a true ordinal and no fork marker",
			meta: map[string]any{"source": map[string]any{"subagent": map[string]any{"other": "guardian"}}, "parent_thread_id": treeParent, "thread_source": "guardian_review"},
			body: [][]string{{treeJSON(t, batch, "turn_context", map[string]any{"turn_id": "parent-turn", "model": "gpt-5.4"}),
				treeLegacyAt(t, batch, treeTokens(1000, 0, 1), treeTokens(1000, 0, 10))},
				localTurn(later, "own", created.Unix(), 1000, 220)},
			ordinal: func(int) any { return 3 }, want: []int64{220}, inherited: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var lines []string
			for _, part := range tc.body {
				lines = append(lines, part...)
			}
			meta := map[string]any{}
			for k, v := range tc.meta {
				meta[k] = v
			}
			if tc.ordinal != nil {
				meta["subagent_history_start_ordinal"] = tc.ordinal(1 + len(lines))
			}
			check := func(label string, s *Service, path string) {
				t.Helper()
				got := treeLedger(t, s)
				for _, r := range got {
					if r.owner != treeChild || !r.measured {
						t.Fatalf("%s: wrong owner or unmeasured row: %+v", label, r)
					}
				}
				inherited, withheld := treeSourceCounts(t, s, path)
				if !slices.Equal(treeInputs(got), tc.want) || inherited != tc.inherited || withheld != tc.withheld {
					t.Fatalf("%s: inputs=%v inherited=%d withheld=%d, want inputs=%v inherited=%d withheld=%d",
						label, treeInputs(got), inherited, withheld, tc.want, tc.inherited, tc.withheld)
				}
			}
			first := treeMeta(t, treeChild, treeParent, meta)
			if tc.bareMeta {
				var record map[string]any
				if err := json.Unmarshal([]byte(first), &record); err != nil {
					t.Fatal(err)
				}
				delete(record, "timestamp")
				raw, err := json.Marshal(record)
				if err != nil {
					t.Fatal(err)
				}
				first = string(raw)
			}
			s := codexTreeService(t)
			path := treePath(s, "child")
			writeSource(t, path, append([]string{first}, lines...)...)
			scanFacts(t, s)
			check("whole", s, path)
			rebuildTreeLedger(t, s)
			// The same source captured one record at a time settles on the
			// same requests.
			s = codexTreeService(t)
			path = treePath(s, "child")
			writeSource(t, path, first)
			scanFacts(t, s)
			for _, line := range lines {
				appendSource(t, path, line)
				scanFacts(t, s)
			}
			check("appended", s, path)
			rebuildTreeLedger(t, s)
		})
	}
}

func TestCodexRolloutAttributionDualWriteWithSeparateCounters(t *testing.T) {
	s := codexTreeService(t)
	path := treePath(s, "counters")
	// The thread counter restarts with the thread. The legacy counter here
	// carries 9000 from before, so the endpoints never agree.
	one, two, three := treeTokens(100, 10, 5), treeTokens(200, 20, 10), treeTokens(300, 30, 15)
	writeSource(t, path, treeMeta(t, treeParent, treeParent, nil), treeContext(t, "turn", "turn", "gpt-5.4"),
		treeUsage(t, treeParent, treeParent, "turn", "turn", "first", "gpt-5.4", one, treeTokens(100, 10, 5)),
		treeLegacy(t, one, treeTokens(9100, 910, 455)),
		treeUsage(t, treeParent, treeParent, "turn", "turn", "second", "gpt-5.4", two, treeTokens(300, 30, 15)),
		treeLegacy(t, two, treeTokens(9300, 930, 465)))
	scanFacts(t, s)
	// A split capture and a new-only request follow the same rule.
	appendSource(t, path, treeUsage(t, treeParent, treeParent, "turn", "turn", "third", "gpt-5.4", three, treeTokens(600, 60, 30)))
	scanFacts(t, s)
	appendSource(t, path, treeLegacy(t, three, treeTokens(9600, 960, 480)),
		treeUsage(t, treeParent, treeParent, "turn", "turn", "new-only", "gpt-5.4", three, treeTokens(900, 90, 45)))
	scanFacts(t, s)
	got := treeLedger(t, s)
	if !slices.Equal(treeInputs(got), []int64{100, 200, 300, 300}) {
		t.Fatalf("each request must be counted once: %+v", got)
	}
	for _, r := range got {
		want := "dual"
		if r.key == codexLedgerKey(codexDigest("new-only"), codexExecution, treeParent) {
			want = ""
		}
		if r.pair != want || r.owner != treeParent || !r.measured {
			t.Fatalf("pair=%q want %q: %+v", r.pair, want, r)
		}
	}
	rebuildTreeLedger(t, s)
}

// treeLedgerState is everything a capture order could change: each row's key,
// place, tokens and the representations behind it.
func treeLedgerState(t *testing.T, s *Service) []string {
	t.Helper()
	rows := tableRows(t, s, `SELECT e.event_key||' @'||e.source_offset||' '||e.session_id||'/'||e.event_id||' '||
e.input_tokens||'/'||e.cached_input_tokens||'/'||e.output_tokens||' '||
COALESCE(json_extract(p.facts_json,'$.codex_rollout.representations'),'')
FROM usage_events e LEFT JOIN usage_request_facts p ON p.event_key=e.event_key WHERE e.client='codex' ORDER BY e.event_key`)
	for i, row := range rows {
		// Each service has its own home. Only the place under it is compared.
		rows[i] = strings.ReplaceAll(row, s.Home, "")
	}
	return rows
}

// treeConverges reads the source whole, then again split at every record and
// once record by record. Each capture order and a rebuild must leave the
// ledger of the whole read.
func treeConverges(t *testing.T, name string, lines []string, checks ...func(*Service)) []treeReadRow {
	t.Helper()
	snapshot := func(s *Service) []string {
		t.Helper()
		for _, check := range checks {
			check(s)
		}
		return treeLedgerState(t, s)
	}
	s := codexTreeService(t)
	writeSource(t, treePath(s, name), lines...)
	scanFacts(t, s)
	rows, want := treeLedger(t, s), snapshot(s)
	rebuildTreeLedger(t, s)
	if got := snapshot(s); !slices.Equal(got, want) {
		t.Fatalf("rebuild moved the ledger:\n got %v\nwant %v", got, want)
	}
	for split := 1; split <= len(lines); split++ {
		s := codexTreeService(t)
		path := treePath(s, name)
		if split == len(lines) {
			writeSource(t, path, lines[0])
			scanFacts(t, s)
			for _, line := range lines[1:] {
				appendSource(t, path, line)
				scanFacts(t, s)
			}
		} else {
			writeSource(t, path, lines[:split]...)
			scanFacts(t, s)
			appendSource(t, path, lines[split:]...)
			scanFacts(t, s)
		}
		if got := snapshot(s); !slices.Equal(got, want) {
			t.Fatalf("capture split at record %d of %d differs from the whole read:\n got %v\nwant %v", split, len(lines), got, want)
		}
		if _, warnings, err := s.Rebuild(context.Background()); err != nil || len(warnings) != 0 {
			t.Fatalf("rebuild warnings=%v err=%v", warnings, err)
		}
		if got := snapshot(s); !slices.Equal(got, want) {
			t.Fatalf("rebuild after a split at record %d differs from the whole read:\n got %v\nwant %v", split, got, want)
		}
	}
	return rows
}

func TestCodexRolloutAttributionDualWritePairsFirstCompatibleAtEverySplit(t *testing.T) {
	usage, next := treeTokens(100, 10, 5), treeTokens(250, 25, 5)
	// Three old records carry the vector of one response. The one that
	// follows the response first is its other form, whatever its endpoint,
	// so no capture boundary can pick another.
	lines := []string{treeMeta(t, treeParent, treeParent, nil), treeContext(t, "turn", "turn", "gpt-5.4"),
		treeLegacy(t, usage, usage),
		treeUsage(t, treeParent, treeParent, "turn", "turn", "paired", "gpt-5.4", usage, treeTokens(300, 30, 15)),
		treeLegacy(t, usage, treeTokens(200, 20, 10)),
		treeLegacy(t, usage, treeTokens(300, 30, 15)),
		treeUsage(t, treeParent, treeParent, "turn", "turn", "next", "gpt-5.4", next, treeTokens(550, 55, 20)),
		treeLegacy(t, next, treeTokens(550, 55, 20))}
	got := treeConverges(t, "pairing", lines)
	if !slices.Equal(treeInputs(got), []int64{100, 100, 100, 250}) {
		t.Fatalf("one response, two independent old requests and the next response: %+v", got)
	}
	offset := func(n int) int64 { return int64(len(strings.Join(lines[:n], "\n")) + 1) }
	s := codexTreeService(t)
	writeSource(t, treePath(s, "pairing"), lines...)
	scanFacts(t, s)
	independent := tableRows(t, s, "SELECT source_offset FROM usage_events WHERE event_key NOT GLOB 'codex:response:*' ORDER BY source_offset")
	want := []string{fmt.Sprint(offset(2)), fmt.Sprint(offset(5))}
	slices.Sort(want)
	slices.Sort(independent)
	if !slices.Equal(independent, want) {
		t.Fatalf("independent old requests at %v, want the records at %v", independent, want)
	}
}

func TestCodexRolloutAttributionCompactionSearchStopsAtNextRequest(t *testing.T) {
	first, second, other := treeTokens(4000, 400, 40), treeTokens(6000, 600, 60), treeTokens(900, 90, 9)
	// The old form of the first compaction follows it at once. The second
	// compaction has none: another request comes before the equal old
	// record, which is therefore a request of its own.
	lines := []string{treeMeta(t, treeParent, treeParent, nil), treeContext(t, "turn", "turn", "gpt-5.4"),
		treeUsage(t, treeParent, treeParent, "turn", "turn", "compact-a", "gpt-5.4", first, nil),
		treeLegacy(t, first, treeTokens(4000, 400, 40)),
		treeUsage(t, treeParent, treeParent, "turn", "turn", "between-a", "gpt-5.4", other, nil),
		treeJSON(t, treeAt, "compacted", map[string]any{"compaction_response_id": "compact-a"}),
		treeUsage(t, treeParent, treeParent, "turn", "turn", "compact-b", "gpt-5.4", second, nil),
		treeUsage(t, treeParent, treeParent, "turn", "turn", "between-b", "gpt-5.4", other, nil),
		treeLegacy(t, second, treeTokens(10000, 1000, 100)),
		treeJSON(t, treeAt, "compacted", map[string]any{"compaction_response_id": "compact-b"})}
	got := treeConverges(t, "compact-stop", lines)
	pairs := map[string]string{}
	for _, r := range got {
		pairs[r.key] = r.pair
	}
	key := func(response string) string { return codexLedgerKey(codexDigest(response), codexExecution, treeParent) }
	if !slices.Equal(treeInputs(got), []int64{900, 900, 4000, 6000, 6000}) ||
		pairs[key("compact-a")] != "compaction" || pairs[key("compact-b")] != "" {
		t.Fatalf("compaction pairs=%v rows=%+v", pairs, got)
	}
}

// A capture that ends before the declared start of own history publishes what
// the records' shape shows. The later declaration changes active attribution
// and retains any already charged occurrence as historical usage.
func TestCodexRolloutAttributionReplayDetachesInheritedResponses(t *testing.T) {
	created, err := time.Parse(time.RFC3339, treeAt)
	if err != nil {
		t.Fatal(err)
	}
	const later = "2026-11-12T03:00:05Z"
	spawn := map[string]any{"subagent": map[string]any{"thread_spawn": map[string]any{"parent_thread_id": treeParent}}}
	meta := treeMeta(t, treeChild, treeParent, map[string]any{"source": spawn, "parent_thread_id": treeParent,
		"forked_from_id": treeParent, "subagent_history_start_ordinal": 4})
	// Nothing before the ordinal counts tokens, so the ordinal binds. Codex
	// also strips raw responses from inherited context. The one here stands
	// for any response row a reread stops yielding.
	prefix := []string{meta, treeStart(t, treeAt, "copied-turn", created.Unix()), treeContext(t, "copied-turn", "copied-turn", "gpt-5.4"),
		treeGuardian(t, "copied-review", "copied-turn", "gpt-5.4", 500)}
	own := []string{treeJSON(t, later, "event_msg", map[string]any{"type": "thread_settings_applied", "thread_id": treeChild}),
		treeStart(t, later, "own", created.Unix()+5), treeJSON(t, later, "turn_context", map[string]any{"turn_id": "own", "model": "gpt-5.4"}),
		treeLegacyAt(t, later, treeTokens(180, 0, 1), treeTokens(1180, 0, 11))}
	whole := codexTreeService(t)
	writeSource(t, treePath(whole, "child"), append(slices.Clone(prefix), own...)...)
	scanFacts(t, whole)
	if got := treeLedger(t, whole); len(got) != 1 || got[0].input != 180 || got[0].owner != treeChild {
		t.Fatalf("whole read: %+v", got)
	}
	rebuildTreeLedger(t, whole)
	for _, tc := range []struct {
		name    string
		upgrade bool
	}{{name: "append reaches the ordinal"}, {name: "parser 12 store reread by 13", upgrade: true}} {
		t.Run(tc.name, func(t *testing.T) {
			s := codexTreeService(t)
			path := treePath(s, "child")
			writeSource(t, path, prefix...)
			scanFacts(t, s)
			if got := treeLedger(t, s); !slices.Equal(treeInputs(got), []int64{500}) {
				t.Fatalf("before the ordinal the shape decides: %+v", got)
			}
			if tc.upgrade {
				identityExec(t, s, `UPDATE usage_source_files SET parser_version=12 WHERE path=?`, path)
			}
			appendSource(t, path, own...)
			scanFacts(t, s)
			if got := treeInputs(treeLedger(t, s)); !slices.Equal(got, []int64{180, 500}) {
				t.Fatalf("replay lost inherited history or local usage: %v", got)
			}
			if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE input_tokens=500 AND source_path GLOB 'detached:codex:*'`); n != 1 {
				t.Fatalf("inherited charge was not detached: %d", n)
			}
			if rows := tableRows(t, s, fmt.Sprint(`SELECT count(*) FROM usage_source_files WHERE parser_version=`, ParserVersion)); !slices.Equal(rows, []string{"1"}) {
				t.Fatalf("source not at the current parser version: %v", rows)
			}
			rebuildTreeLedger(t, s)
			if got := treeInputs(treeLedger(t, s)); !slices.Equal(got, []int64{180, 500}) {
				t.Fatalf("rebuild changed historical usage: %v", got)
			}
		})
	}
}

// treeToolCalls lists the published tool calls by their call IDs.
func treeToolCalls(t *testing.T, s *Service) []string {
	t.Helper()
	rows := tableRows(t, s, "SELECT activity_key FROM usage_tool_calls ORDER BY activity_key")
	for i, row := range rows {
		rows[i] = row[strings.LastIndex(row, ":")+1:]
	}
	slices.Sort(rows)
	return rows
}

// treeSplits reads lines whole, split once at every record, and record by
// record. check runs after each reading and after a rebuild of it.
func treeSplits(t *testing.T, name string, lines []string, check func(label string, s *Service, path string)) {
	t.Helper()
	for split := 0; split <= len(lines); split++ {
		s := codexTreeService(t)
		path := treePath(s, name)
		label := fmt.Sprintf("split at record %d", split)
		switch split {
		case 0:
			label = "whole"
			writeSource(t, path, lines...)
		case len(lines):
			label = "record by record"
			writeSource(t, path, lines[0])
			scanFacts(t, s)
			for _, line := range lines[1:] {
				appendSource(t, path, line)
				scanFacts(t, s)
			}
		default:
			writeSource(t, path, lines[:split]...)
			scanFacts(t, s)
			appendSource(t, path, lines[split:]...)
		}
		scanFacts(t, s)
		check(label, s, path)
		rebuildTreeLedger(t, s)
		check(label+", rebuilt", s, path)
	}
}

// The rollout migration stamps the record count as the ordinal of a fork that
// already holds its own work. When the fork is resumed the file grows past
// that ordinal. The turns it counted before must stay counted.
func TestCodexRolloutAttributionStampedForkKeepsItsTurnsWhenResumed(t *testing.T) {
	created, err := time.Parse(time.RFC3339, treeAt)
	if err != nil {
		t.Fatal(err)
	}
	const later = "2026-11-12T03:20:00Z"
	turn := func(at, id string, startedAt, base, input int64) []string {
		return []string{treeStart(t, at, id, startedAt), treeJSON(t, at, "turn_context", map[string]any{"turn_id": id, "model": "gpt-5.4"}),
			treeJSON(t, at, "response_item", map[string]any{"type": "function_call", "name": "read", "call_id": "call-" + id}),
			treeLegacyAt(t, at, treeTokens(input, 0, 1), treeTokens(base+input, 0, (base+input)/100))}
	}
	// Every timestamp before the ordinal is the fork instant and every
	// startup there is of the fork's own second, as in the rollouts the old
	// writer left. The wrapper holds two copied requests.
	stamped := []string{treeStart(t, treeAt, "ut-1", created.Unix()),
		treeLegacy(t, treeTokens(1000, 0, 1), treeTokens(1000, 0, 10)),
		treeLegacy(t, treeTokens(2000, 0, 1), treeTokens(3000, 0, 30))}
	stamped = append(stamped, turn(treeAt, "first", created.Unix(), 3000, 510)...)
	stamped = append(stamped, turn(treeAt, "second", created.Unix(), 3510, 520)...)
	spawn := map[string]any{"subagent": map[string]any{"thread_spawn": map[string]any{"parent_thread_id": treeParent}}}
	lines := []string{treeMeta(t, treeChild, treeParent, map[string]any{"source": spawn, "parent_thread_id": treeParent,
		"forked_from_id": treeParent, "subagent_history_start_ordinal": 1 + len(stamped)})}
	lines = append(lines, stamped...)
	resumed := len(lines)
	lines = append(lines, treeJSON(t, later, "event_msg", map[string]any{"type": "thread_settings_applied", "thread_id": treeChild}))
	lines = append(lines, turn(later, "resumed", created.Unix()+1200, 4030, 530)...)
	check := func(want []int64, calls []string) func(string, *Service, string) {
		return func(label string, s *Service, path string) {
			t.Helper()
			got := treeLedger(t, s)
			for _, r := range got {
				if r.owner != treeChild || !r.measured {
					t.Fatalf("%s: wrong owner or unmeasured row: %+v", label, r)
				}
			}
			inherited, withheld := treeSourceCounts(t, s, path)
			if !slices.Equal(treeInputs(got), want) || inherited != 2 || withheld != 0 || !slices.Equal(treeToolCalls(t, s), calls) {
				t.Fatalf("%s: inputs=%v inherited=%d withheld=%d calls=%v, want inputs=%v inherited=2 withheld=0 calls=%v",
					label, treeInputs(got), inherited, withheld, treeToolCalls(t, s), want, calls)
			}
		}
	}
	// The state the stamp leaves: the ordinal equals the record count.
	treeSplits(t, "stamped", lines[:resumed], check([]int64{510, 520}, []string{"call-first", "call-second"}))
	// Resumed: a split at the ordinal is the scan before the resume followed
	// by the scan after it.
	treeSplits(t, "stamped", lines, check([]int64{510, 520, 530}, []string{"call-first", "call-resumed", "call-second"}))
}

// A fork created with its ordinal holds only inherited context before it.
// That context has no token count, and the ordinal is the boundary even for a
// parent turn begun in the fork's own second and for the fork's first turn
// begun in that second too.
func TestCodexRolloutAttributionCreationOrdinalBoundsInheritedContext(t *testing.T) {
	created, err := time.Parse(time.RFC3339, treeAt)
	if err != nil {
		t.Fatal(err)
	}
	spawn := map[string]any{"subagent": map[string]any{"thread_spawn": map[string]any{"parent_thread_id": treeParent}}}
	call := func(id string) string {
		return treeJSON(t, treeAt, "response_item", map[string]any{"type": "function_call", "name": "read", "call_id": id})
	}
	lines := []string{treeMeta(t, treeChild, treeParent, map[string]any{"source": spawn, "parent_thread_id": treeParent,
		"forked_from_id": treeParent, "subagent_history_start_ordinal": 7}),
		treeStart(t, treeAt, "parent-old", created.Unix()-900), treeContext(t, "parent-old", "parent-old", "gpt-5.4"), call("call-parent-old"),
		treeStart(t, treeAt, "parent-same-second", created.Unix()), treeContext(t, "parent-same-second", "parent-same-second", "gpt-5.4"),
		call("call-parent-same-second"),
		treeJSON(t, treeAt, "event_msg", map[string]any{"type": "thread_settings_applied", "thread_id": treeChild}),
		treeStart(t, treeAt, "own", created.Unix()), treeContext(t, "own", "own", "gpt-5.4"), call("call-own"),
		treeLegacy(t, treeTokens(540, 0, 1), treeTokens(540, 0, 5))}
	treeSplits(t, "created", lines, func(label string, s *Service, path string) {
		t.Helper()
		got := treeLedger(t, s)
		_, withheld := treeSourceCounts(t, s, path)
		if !slices.Equal(treeInputs(got), []int64{540}) || got[0].turn != "own" || withheld != 0 ||
			!slices.Equal(treeToolCalls(t, s), []string{"call-own"}) {
			t.Fatalf("%s: rows=%+v withheld=%d calls=%v, want the one request and tool call after the ordinal",
				label, got, withheld, treeToolCalls(t, s))
		}
	})
	// Before the fork's own records arrive the ordinal equals the record
	// count and cannot bind yet. The parent turn of the fork's own second
	// reads as local until then, which the next scan corrects.
	s := codexTreeService(t)
	writeSource(t, treePath(s, "created"), lines[:7]...)
	scanFacts(t, s)
	if got := treeToolCalls(t, s); !slices.Equal(got, []string{"call-parent-same-second"}) {
		t.Fatalf("before its own records the shape decides: %v", got)
	}
}

// A response this source yielded can live in a row another source owns. A
// reread that the source's own records called for has to find it there.
func TestCodexRolloutAttributionRereadRetractsFromAnotherSourcesRow(t *testing.T) {
	created, err := time.Parse(time.RFC3339, treeAt)
	if err != nil {
		t.Fatal(err)
	}
	const later = "2026-11-12T03:00:05Z"
	spawn := map[string]any{"subagent": map[string]any{"thread_spawn": map[string]any{"parent_thread_id": treeParent}}}
	// The requester is a fork whose ordinal binds once its own records
	// arrive. Until then the raw response before the ordinal reads as its
	// own request for a Guardian review, which the executor's row absorbs.
	prefix := []string{treeMeta(t, treeOther, treeParent, map[string]any{"source": spawn, "parent_thread_id": treeParent,
		"forked_from_id": treeParent, "subagent_history_start_ordinal": 4}),
		treeStart(t, treeAt, "copied-turn", created.Unix()), treeContext(t, "copied-turn", "copied-turn", "gpt-5.4"),
		treeGuardian(t, "shared-review", "copied-turn", "", 100)}
	own := []string{treeJSON(t, later, "event_msg", map[string]any{"type": "thread_settings_applied", "thread_id": treeOther}),
		treeStart(t, later, "own", created.Unix()+5), treeJSON(t, later, "turn_context", map[string]any{"turn_id": "own", "model": "gpt-5.4"}),
		treeLegacyAt(t, later, treeTokens(180, 0, 1), treeTokens(180, 0, 1))}
	executor := guardianChildLines(t, treeChild, treeOther, "shared-review", "copied-turn", 100)
	whole := codexTreeService(t)
	writeSource(t, treePath(whole, "requester"), append(slices.Clone(prefix), own...)...)
	writeSource(t, treePath(whole, "executor"), executor...)
	scanFacts(t, whole)
	want := treeLedgerState(t, whole)
	if len(want) != 2 || strings.Contains(strings.Join(want, " "), "requester.jsonl\",\"Thread\":\""+treeOther+"\",\"Turn\":\"copied-turn") {
		t.Fatalf("whole read keeps the inherited raw response: %v", want)
	}
	s := codexTreeService(t)
	requester := treePath(s, "requester")
	writeSource(t, requester, prefix...)
	writeSource(t, treePath(s, "executor"), executor...)
	scanFacts(t, s)
	if rows := tableRows(t, s, `SELECT count(*) FROM usage_request_facts WHERE json_array_length(facts_json,'$.codex_rollout.representations')=2`); !slices.Equal(rows, []string{"1"}) {
		t.Fatalf("the executor's row must hold the requester's representation first: %v", treeLedgerState(t, s))
	}
	appendSource(t, requester, own...)
	scanFacts(t, s)
	digest := codexDigest("shared-review")
	for i, row := range want {
		want[i] = strings.Replace(row, codexLedgerKey(digest, codexExecution, treeChild),
			codexLedgerKey(digest, codexGuardian, treeOther), 1)
	}
	if got := treeLedgerState(t, s); !slices.Equal(got, want) {
		t.Fatalf("the reread left its representation in the other source's row:\n got %v\nwant %v", got, want)
	}
	rebuildTreeLedger(t, s)
	if got := treeLedgerState(t, s); !slices.Equal(got, want) {
		t.Fatalf("rebuild changed the settled rows:\n got %v\nwant %v", got, want)
	}
}

// Version 12 withheld the requests of a child whose meta was rewritten after
// its own work. A version 12 store gains them when version 13 reads it.
func TestCodexRolloutAttributionParserThirteenRereadsVersionTwelveStore(t *testing.T) {
	created, err := time.Parse(time.RFC3339, treeAt)
	if err != nil {
		t.Fatal(err)
	}
	s := codexTreeService(t)
	path := treePath(s, "child")
	spawn := map[string]any{"subagent": map[string]any{"thread_spawn": map[string]any{"parent_thread_id": treeParent}}}
	writeSource(t, path, treeMeta(t, treeChild, treeParent, map[string]any{"source": spawn, "parent_thread_id": treeParent,
		"thread_source": "subagent", "subagent_history_start_ordinal": 4}),
		treeStart(t, treeAt, "own", created.Unix()), treeContext(t, "own", "own", "gpt-5.4"),
		treeLegacy(t, treeTokens(110, 0, 1), treeTokens(110, 0, 1)))
	scanFacts(t, s)
	want := treeLedgerState(t, s)
	if len(want) != 1 {
		t.Fatalf("version 13 counts the child's own request: %v", want)
	}
	// What version 12 left behind: no request, the records held back as an
	// opening gap, and the older version on the source.
	identityExec(t, s, `DELETE FROM usage_events WHERE source_path=?`, path)
	identityExec(t, s, `UPDATE usage_source_files SET parser_version=12,
turn_id=substr(turn_id,1,20)||json_set(substr(turn_id,21),'$.rollout.opening',json('true'),
'$.rollout.opening_gap',json('{"records":1,"input":110,"cached":0,"output":1,"cache_write":0,"first_offset":1,"last_offset":1}'))
WHERE path=?`, path)
	if got := treeLedger(t, s); len(got) != 0 {
		t.Fatalf("version 12 state still has requests: %+v", got)
	}
	result := scanFacts(t, s)
	if got := treeLedgerState(t, s); !slices.Equal(got, want) {
		t.Fatalf("version 13 reread: result=%v\n got %v\nwant %v", result, got, want)
	}
	if inherited, withheld := treeSourceCounts(t, s, path); inherited != 0 || withheld != 0 {
		t.Fatalf("inherited=%d withheld=%d after the reread", inherited, withheld)
	}
	if rows := tableRows(t, s, fmt.Sprint(`SELECT count(*) FROM usage_source_files WHERE parser_version=`, ParserVersion)); !slices.Equal(rows, []string{"1"}) {
		t.Fatalf("source not at the current parser version: %v", rows)
	}
}

func TestCodexRolloutAttributionCompactionOldRecordBeforeCheckpoint(t *testing.T) {
	s := codexTreeService(t)
	path := treePath(s, "compact-real-order")
	lines := []string{treeMeta(t, treeParent, treeParent, nil), treeContext(t, "before", "before", "gpt-5.4")}
	var in, cached, out int64
	// Nineteen compactions run before their turn has a context, so the old
	// record lands on the previous turn. The counterexample totals apply.
	for i := 0; i < 19; i++ {
		input, cache, output := int64(371009), int64(110477), int64(1523)
		if i == 18 {
			input, cache, output = 7049168-in, 2099080-cached, 28941-out
		}
		in, cached, out = in+input, cached+cache, out+output
		response, turn := fmt.Sprintf("compact-%d", i), fmt.Sprintf("compact-turn-%d", i)
		usage := treeTokens(input, cache, output)
		lines = append(lines, treeStart(t, treeAt, turn, nil),
			treeUsage(t, treeParent, treeParent, turn, turn, response, "gpt-5.4", usage, treeTokens(in, cached, out)),
			treeLegacy(t, usage, treeTokens(5000000+in, cached, out)),
			treeJSON(t, treeAt, "compacted", map[string]any{"compaction_response_id": response}),
			treeLegacy(t, treeTokens(0, 0, 0), treeTokens(5000000+in, cached, out)),
			treeContext(t, turn, turn, "gpt-5.4"))
	}
	// A compaction inside a running turn has the same record order.
	inside := treeTokens(4000, 400, 40)
	lines = append(lines, treeUsage(t, treeParent, treeParent, "compact-turn-18", "compact-turn-18", "inside", "gpt-5.4", inside, nil),
		treeLegacy(t, inside, treeTokens(5000000+in+4000, cached+400, out+40)),
		treeJSON(t, treeAt, "compacted", map[string]any{"compaction_response_id": "inside"}))
	// Two old records with the vector of one compaction cannot both be it.
	twice := treeTokens(7000, 700, 70)
	lines = append(lines, treeUsage(t, treeParent, treeParent, "compact-turn-18", "compact-turn-18", "ambiguous", "gpt-5.4", twice, nil),
		treeLegacy(t, twice, treeTokens(5000000+in+11000, cached+1100, out+110)),
		treeLegacy(t, twice, treeTokens(5000000+in+18000, cached+1800, out+180)),
		treeJSON(t, treeAt, "compacted", map[string]any{"compaction_response_id": "ambiguous"}))
	writeSource(t, path, lines...)
	scanFacts(t, s)
	got := treeLedger(t, s)
	var actual [3]int64
	pairs := map[string]int{}
	for _, row := range got {
		pairs[row.pair]++
		if !row.measured || !strings.HasPrefix(row.turn, "compact-turn-") || row.model != "gpt-5.4" {
			t.Fatalf("incorrect compaction attribution: %+v", row)
		}
		if row.input != 4000 && row.input != 7000 {
			actual[0], actual[1], actual[2] = actual[0]+row.input, actual[1]+row.cached, actual[2]+row.output
		}
	}
	if len(got) != 21 || pairs["compaction"] != 20 || pairs["compaction_partial"] != 1 || actual != [3]int64{7049168, 2099080, 28941} {
		t.Fatalf("requests=%d pairs=%v tokens=%v", len(got), pairs, actual)
	}
	var state parseState
	if err := s.Store.DB.QueryRow("SELECT turn_id FROM usage_source_files WHERE path=?", path).Scan(&state.turn); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreCodexSignalCursor(&state); err != nil || state.codexRollout.Counts.AmbiguousCompaction != 1 {
		t.Fatalf("ambiguous compaction coverage = %+v err=%v", state.codexRollout.Counts, err)
	}
	rebuildTreeLedger(t, s)
}

func TestCodexRolloutAttributionEqualVectorsInTwoSessionsAreTwoRequests(t *testing.T) {
	s := codexTreeService(t)
	usage := treeTokens(25000, 8000, 5)
	for _, owner := range []string{treeParent, treeOther} {
		writeSource(t, treePath(s, "main-"+owner), treeMeta(t, owner, owner, nil),
			treeStart(t, treeAt, "turn-"+owner, nil), treeContext(t, "turn-"+owner, "turn-"+owner, "gpt-5.4"),
			treeLegacy(t, usage, usage))
	}
	scanFacts(t, s)
	got := treeLedger(t, s)
	if len(got) != 2 || got[0].owner == got[1].owner || got[0].input != 25000 || got[1].input != 25000 {
		t.Fatalf("two sessions each made this request: %+v", got)
	}
	rebuildTreeLedger(t, s)
}

// The three records of one finished review: its telemetry, its own rollout and
// the projection in its parent. The two rollout records are one request in
// either order, and the telemetry stored beside them is not counted again.
func TestCodexReviewRecordsOfOneRequest(t *testing.T) {
	request := treeRequest{response: "finished-review", turn: "origin-turn", model: "gpt-5.4",
		input: 74824, cached: 60160, output: 628, write: 512, reasoning: 96,
		observed: "2026-11-12T03:00:09.838395Z", received: "2026-11-12T03:00:10.158599Z", logged: "2026-11-12T03:00:09.84Z"}
	for _, parentFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("parent first %v", parentFirst), func(t *testing.T) {
			s := codexTreeService(t)
			identityExec(t, s, `INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES('later',1,'2026-11-13T00:00:00Z',0,'complete')`)
			o := treeObserve(t, s, treeChild, request)
			if o.State != "pending" || !o.Metered || o.ThreadID != treeChild || o.ResponseID != "" || o.RecordAt != "" ||
				o.ObservedAt != request.observed || o.ReceivedAt != request.received || o.ProducerVersion != "0.220.0" || o.Model != request.model ||
				*o.InputTokens != request.input || *o.CachedTokens != request.cached || *o.OutputTokens != request.output || *o.CacheWriteTokens != request.write {
				t.Fatalf("observation %+v", o)
			}
			if again := treeObserve(t, s, treeChild, request); again.Key != o.Key || identityCount(t, s, `SELECT count(*) FROM telemetry_observations WHERE source='receiver' AND observation_key=?`, o.Key) != 1 {
				t.Fatalf("a repeated delivery was stored as %+v", again)
			}
			parent := func() {
				writeSource(t, treePath(s, "rollout-2026-11-12T03-00-00-"+treeParent), treeMeta(t, treeParent, treeParent, nil), treeReviewProjection(t, request))
				scanFacts(t, s)
			}
			child := func() {
				writeSource(t, treePath(s, "rollout-2026-11-12T03-00-00-"+treeChild),
					append([]string{treeReviewMeta(t, treeChild, treeParent)}, treeReviewExecution(t, treeChild, treeParent, request)...)...)
				scanFacts(t, s)
			}
			if parentFirst {
				parent()
				if got := treeLedger(t, s); len(got) != 1 || got[0].scope != codexGuardian || got[0].owner != treeParent || !got[0].measured || got[0].warning != "" || got[0].input != request.input {
					t.Fatalf("projection alone: %+v", got)
				}
				child()
			} else {
				child()
				parent()
			}
			check := func(step string) {
				t.Helper()
				got := treeLedger(t, s)
				if len(got) != 1 || got[0].scope != codexExecution || got[0].owner != treeChild || !got[0].measured || got[0].warning != "" ||
					got[0].input != request.input || got[0].cached != request.cached || got[0].output != request.output {
					t.Fatalf("%s: %+v", step, got)
				}
			}
			check("both rollouts")
			if _, err := s.Store.SettleTelemetry(t.Context(), time.Date(2026, 11, 13, 1, 0, 0, 0, time.UTC), telemetry.SettleAfter); err != nil {
				t.Fatal(err)
			}
			check("settled")
			rebuildTreeLedger(t, s)
		})
	}
}
