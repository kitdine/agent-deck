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
	"testing"
	"time"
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

func treePath(s *Service, name string) string {
	return filepath.Join(s.Home, ".codex", "sessions", name+".jsonl")
}

type treeReadRow struct {
	key, owner, turn, scope, model, warning, pair string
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
		if a := facts.codexResponse; a != nil {
			r.scope, r.measured, r.warning = a.Scope, a.Measured, a.Warning
			for _, rep := range a.Representations {
				if rep.Thread == r.owner && rep.Kind == codexExecution {
					r.pair = rep.Pair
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
	s := identityService(t)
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
			s := identityService(t)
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
	s := identityService(t)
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

func TestCodexRolloutAttributionTailReadBound(t *testing.T) {
	for _, pairs := range []int64{850, 1700} {
		t.Run(fmt.Sprint("pairs=", pairs), func(t *testing.T) {
			s := identityService(t)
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
			step := func(label string, expected int64, lines ...string) {
				t.Helper()
				read = 0
				appendSource(t, path, lines...)
				result := scanFacts(t, s)
				suffix := int64(len(strings.Join(lines, "\n")) + 1)
				t.Logf("%s source=%d suffix=%d read=%d replaced=%d", label, info.Size(), suffix, read, result["replaced"])
				if read == 0 || read > 16<<10+3*suffix || result["replaced"] != 0 {
					t.Errorf("%s read=%d replaced=%d, want a bounded append", label, read, result["replaced"])
				}
				var count, input, cached, output int64
				err := s.Store.DB.QueryRow(`SELECT COUNT(*),SUM(input_tokens),SUM(cached_input_tokens),SUM(output_tokens)
FROM usage_events WHERE client='codex'`).Scan(&count, &input, &cached, &output)
				if err != nil || count != expected || input != 100*expected || cached != 10*expected || output != 5*expected {
					t.Fatalf("%s requests=%d tokens=%d/%d/%d, want %d requests: %v", label, count, input, cached, output, expected, err)
				}
			}
			exact, old := pair("turn", pairs+1)
			step("same_turn_pair", pairs+1, exact, old)
			exact, old = pair("turn", pairs+2)
			step("split_exact", pairs+2, exact)
			step("split_legacy", pairs+2, old)
			exact, old = pair("next", pairs+3)
			step("new_turn_pair", pairs+3, treeContext(t, "next", "next", "gpt-5.4"), exact, old)
			exact, old = pair("next", pairs+4)
			step("same_next_turn_pair", pairs+4, exact, old)
			s.Open = nil
			rebuildTreeLedger(t, s)
		})
	}
}

func TestCodexRolloutAttributionSpawnOpeningCoverage(t *testing.T) {
	for _, hasStartedAt := range []bool{true, false} {
		t.Run(fmt.Sprint("started-at=", hasStartedAt), func(t *testing.T) {
			s := identityService(t)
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
			first := start(treeAt, "one", 100, 100)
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
	s := identityService(t)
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
			s := identityService(t)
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
			s := identityService(t)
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
			s := identityService(t)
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
			prices, err := s.PriceInvocations(context.Background(), InvocationPricingFilter{Client: "codex"})
			if err != nil || len(prices.Invocations) != 1 || prices.Invocations[0].APIEquivalent.Amount == nil ||
				prices.Invocations[0].ObservedModel != "gpt-5.4" {
				t.Fatalf("observed execution model did not complete pricing: %+v %v", prices, err)
			}
			rebuildTreeLedger(t, s)
			writeSource(t, child, childLines[:1]...)
			scanFacts(t, s)
			if row = treeLedger(t, s); len(row) != 1 || row[0].owner != treeParent || row[0].scope != codexGuardian || row[0].input != 100 {
				t.Fatalf("remaining parent evidence after rewrite: %+v", row)
			}
			writeSource(t, child, childLines...)
			scanFacts(t, s)
			if err := os.Remove(child); err != nil {
				t.Fatal(err)
			}
			scanFacts(t, s)
			if row = treeLedger(t, s); len(row) != 1 || row[0].owner != treeParent || row[0].scope != codexGuardian {
				t.Fatalf("remaining parent evidence after removal: %+v", row)
			}
		})
	}
}

func TestCodexRolloutAttributionConflictsRetainOccurrenceAndIndependentExecutions(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		t.Run(fmt.Sprint("reverse=", reverse), func(t *testing.T) {
			s := identityService(t)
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
			if len(got) != 1 || got[0].measured || got[0].input != 0 || got[0].warning != codexResponseConflict {
				t.Fatalf("conflict ledger: %+v", got)
			}
			ctx := context.Background()
			if global, err := s.events(ctx, "codex", ""); err != nil || len(global) != 0 {
				t.Fatalf("conflict was treated as a measured global invocation: %v %v", global, err)
			}
			if own, pg, err := s.SessionInvocations(ctx, "codex", treeParent, 1, 10, false); err != nil || len(own) != 0 || pg.Total != 0 {
				t.Fatalf("conflict was treated as an own invocation: %v %+v %v", own, pg, err)
			}
			rebuildTreeLedger(t, s)
			appendSource(t, path, treeJSON(t, treeAt, "event_msg", map[string]any{
				"type": "raw_response_completed", "response_id": "same", "token_usage": treeTokens(120, 10, 1),
			}))
			scanFacts(t, s)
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
			if len(byOwner) != 3 || byOwner[treeParent].input != 120 || byOwner[treeParent].warning != "" ||
				byOwner[treeOther].input != 50 || byOwner[treeOther].scope != codexExecution ||
				byOwner[treeChild].measured || byOwner[treeChild].warning != codexResponseConflict {
				t.Fatalf("proof or cross-root settlement incorrect: %+v", byOwner)
			}
			rebuildTreeLedger(t, s)
		})
	}
}

func TestCodexRolloutAttributionUnplacedResponseCountsOnce(t *testing.T) {
	s := identityService(t)
	const independent = "8199b283-4635-4e6a-acb0-be35e3af2604"
	writeSource(t, treePath(s, "requester"), treeMeta(t, treeParent, treeParent, nil),
		treeGuardian(t, "contested", "origin-turn", "gpt-5.4", 100))
	writeSource(t, treePath(s, "possible-a"), guardianChildLines(t, treeChild, treeParent, "contested", "origin-turn", 100)...)
	writeSource(t, treePath(s, "possible-b"), guardianChildLines(t, treeOther, treeParent, "contested", "origin-turn", 100)...)
	writeSource(t, treePath(s, "unrelated"), treeMeta(t, independent, independent, nil),
		treeUsage(t, independent, independent, "own", "own", "contested", "gpt-5.4", treeTokens(42, 1, 1), nil))
	scanFacts(t, s)
	byScope := map[string]treeReadRow{}
	for _, row := range treeLedger(t, s) {
		byScope[row.scope] = row
	}
	if len(treeLedger(t, s)) != 2 || byScope["unplaced"].input != 100 || !byScope["unplaced"].measured ||
		byScope["unplaced"].warning != codexResponseConflict || byScope[codexExecution].owner != independent ||
		byScope[codexExecution].input != 42 {
		t.Fatalf("unplaced and independent ledger: %+v", byScope)
	}
	rebuildTreeLedger(t, s)
}

func TestCodexRolloutAttributionCompressedAndInterruptedPublication(t *testing.T) {
	s := identityService(t)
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
	s := identityService(t)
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
