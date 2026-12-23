package usage

import (
	"slices"
	"testing"
	"time"
)

func TestCodexChunkNativeUsageCounts(t *testing.T) {
	s := codexTreeService(t)
	path := treePath(s, "native-counts")
	writeSource(t, path, treeMeta(t, treeParent, treeParent, nil), treeContext(t, "turn", "turn", "gpt-5.4"))
	header := scanFacts(t, s)
	usage := treeTokens(100, 10, 5)
	appendSource(t, path, treeUsage(t, treeParent, treeParent, "turn", "turn", "response", "gpt-5.4", usage, usage))
	if got := scanFacts(t, s); got["imported"] != 1 || got["ignored_non_usage"] != 0 || got["unsupported_usage"] != 0 {
		t.Errorf("native-only append: %v", got)
	}
	if got, warnings, err := s.Rebuild(t.Context()); err != nil || len(warnings) > 0 || got["ignored_non_usage"] != header["ignored_non_usage"] {
		t.Errorf("rebuilt counts=%v warnings=%v err=%v, want only header ignored: %v", got, warnings, err, header)
	}
	appendSource(t, path, treeUsage(t, treeParent, treeParent, "turn", "turn", "", "gpt-5.4", usage, usage))
	if got := scanFacts(t, s); got["imported"] != 0 || got["ignored_non_usage"] != 1 || got["unsupported_usage"] != 0 {
		t.Errorf("changed diagnostics for unrecognized native record: %v", got)
	}
}

func TestCodexChunkGuardianUsageCounts(t *testing.T) {
	s := codexTreeService(t)
	path := treePath(s, "guardian-counts")
	writeSource(t, path, treeMeta(t, treeParent, treeParent, nil))
	header := scanFacts(t, s)
	appendSource(t, path, treeGuardian(t, "guardian-only", "p", "gpt-5.4", 100))
	if got := scanFacts(t, s); got["imported"] != 1 || got["ignored_non_usage"] != 0 || got["unsupported_usage"] != 0 {
		t.Errorf("guardian-only append: %v", got)
	}
	if got, warnings, err := s.Rebuild(t.Context()); err != nil || len(warnings) > 0 || got["ignored_non_usage"] != header["ignored_non_usage"] {
		t.Errorf("rebuilt counts=%v warnings=%v err=%v, want only header ignored: %v", got, warnings, err, header)
	}
}

func TestCodexChunkRawProofIsNotUsage(t *testing.T) {
	s := codexTreeService(t)
	path := treePath(s, "proof-counts")
	writeSource(t, path, treeMeta(t, treeParent, treeParent, nil), treeContext(t, "turn", "turn", "gpt-5.4"))
	scanFacts(t, s)
	appendSource(t, path, treeJSON(t, treeAt, "event_msg", map[string]any{
		"type": "raw_response_completed", "response_id": "proof-only", "token_usage": treeTokens(100, 10, 10),
	}))
	if got := scanFacts(t, s); got["imported"] != 0 || got["ignored_non_usage"] != 1 || got["unsupported_usage"] != 0 {
		t.Errorf("raw proof changed diagnostics: %v", got)
	}
}

// A rejected Guardian verdict and its reconsideration both persist native
// usage, but the sampling loop emits just one cumulative TokenCount at exit.
func chunkUsage(input int64) map[string]any {
	v := treeTokens(input, input/10, input/5)
	v["reasoning_output_tokens"] = input / 20
	v["cache_write_input_tokens"] = input / 25
	return v
}

func chunkReview(t *testing.T) []string {
	t.Helper()
	at, err := time.Parse(time.RFC3339, treeAt)
	if err != nil {
		t.Fatal(err)
	}
	return []string{
		treeMeta(t, treeChild, treeParent, map[string]any{"parent_thread_id": treeParent, "thread_source": "guardian_review",
			"source": map[string]any{"subagent": map[string]any{"other": "guardian"}}}),
		treeStart(t, treeAt, "execution-turn", at.Unix()),
		treeContext(t, "execution-turn", "root", "gpt-5.4"),
		treeLegacy(t, chunkUsage(100), chunkUsage(100)),
		treeUsage(t, treeChild, treeParent, "execution-turn", "root", "denied", "gpt-5.4", chunkUsage(200), chunkUsage(300)),
		treeUsage(t, treeChild, treeParent, "execution-turn", "root", "retry", "gpt-5.4", chunkUsage(300), chunkUsage(600)),
		treeLegacy(t, chunkUsage(300), chunkUsage(600)),
	}
}

func TestCodexChunkCoveredInterval(t *testing.T) {
	lines := chunkReview(t)
	treeSplits(t, "reconsider", lines, func(label string, s *Service, _ string) {
		rows := treeLedger(t, s)
		if got := treeInputs(rows); !slices.Equal(got, []int64{100, 200, 300}) {
			t.Errorf("%s inputs=%v, want 600 across three requests", label, got)
			return
		}
		for _, row := range rows {
			if !row.measured || row.owner != treeChild || row.turn != "execution-turn" || row.cached != row.input/10 || row.output != row.input/5 || row.warning != "" {
				t.Errorf("%s unexpected request %+v", label, row)
			}
		}
		for _, id := range []string{"denied", "retry"} {
			key := codexLedgerKey(codexDigest(id), codexExecution, treeChild)
			if !slices.ContainsFunc(rows, func(row treeReadRow) bool { return row.key == key }) {
				t.Errorf("%s missing native %s", label, id)
			}
		}
		if changes := scanFacts(t, s); changes["imported"] != 0 || changes["replaced"] != 0 || !slices.Equal(rows, treeLedger(t, s)) {
			t.Errorf("%s rescan changed ledger: %v", label, changes)
		}
	})
}

func TestCodexChunkPriorDualAndNextRequest(t *testing.T) {
	lines := chunkReview(t)
	native := func(id string, input, total int64) string {
		return treeUsage(t, treeChild, treeParent, "execution-turn", "root", id, "gpt-5.4", chunkUsage(input), chunkUsage(total))
	}
	lines = slices.Insert(lines, 3, native("baseline", 100, 100))
	// Another independent legacy request happens to equal the retry. It must
	// not be taken as the retry's dual representation after the interval closes.
	lines = append(lines, treeLegacy(t, chunkUsage(300), chunkUsage(900)))
	rows := treeConverges(t, "bracketed", lines)
	if got := treeInputs(rows); !slices.Equal(got, []int64{100, 200, 300, 300}) {
		t.Fatalf("missing or repeated request: %v", got)
	}
}

func TestCodexChunkUnprovenInterval(t *testing.T) {
	changed := func(input int64, key string, value any) map[string]any {
		v := chunkUsage(input)
		if value == nil {
			delete(v, key)
		} else {
			v[key] = value
		}
		return v
	}
	for _, tc := range []struct {
		name   string
		change func([]string) []string
	}{
		{"missing response", func(lines []string) []string { return slices.Delete(lines, 4, 5) }},
		{"intervening guardian", func(lines []string) []string {
			return slices.Insert(lines, 5, treeGuardian(t, "review", "execution-turn", "gpt-5.4", 50))
		}},
		{"intervening raw proof", func(lines []string) []string {
			return slices.Insert(lines, 5, treeJSON(t, treeAt, "event_msg", map[string]any{
				"type": "raw_response_completed", "response_id": "proof-only", "token_usage": treeTokens(50, 10, 10),
			}))
		}},
		{"missing endpoint", func(lines []string) []string {
			lines[4] = treeUsage(t, treeChild, treeParent, "execution-turn", "root", "denied", "gpt-5.4", chunkUsage(200), nil)
			return lines
		}},
		{"missing component", func(lines []string) []string {
			lines[4] = treeUsage(t, treeChild, treeParent, "execution-turn", "root", "denied", "gpt-5.4", changed(200, "reasoning_output_tokens", nil), chunkUsage(300))
			return lines
		}},
		{"cached mismatch", func(lines []string) []string {
			lines[4] = treeUsage(t, treeChild, treeParent, "execution-turn", "root", "denied", "gpt-5.4", changed(200, "cached_input_tokens", 19), chunkUsage(300))
			return lines
		}},
		{"reasoning mismatch", func(lines []string) []string {
			lines[6] = treeLegacy(t, chunkUsage(300), changed(600, "reasoning_output_tokens", 29))
			return lines
		}},
		{"intermediate counter", func(lines []string) []string {
			lines[4] = treeUsage(t, treeChild, treeParent, "execution-turn", "root", "denied", "gpt-5.4", chunkUsage(200), chunkUsage(400))
			return lines
		}},
		{"last mismatch", func(lines []string) []string {
			lines[6] = treeLegacy(t, changed(300, "cache_write_input_tokens", 11), chunkUsage(600))
			return lines
		}},
		{"foreign owner", func(lines []string) []string {
			lines[4] = treeUsage(t, treeOther, treeParent, "execution-turn", "root", "denied", "gpt-5.4", chunkUsage(200), chunkUsage(300))
			return lines
		}},
		{"different turn", func(lines []string) []string {
			lines[4] = treeUsage(t, treeChild, treeParent, "other-turn", "root", "denied", "gpt-5.4", chunkUsage(200), chunkUsage(300))
			return lines
		}},
		{"different root", func(lines []string) []string {
			lines[4] = treeUsage(t, treeChild, treeParent, "execution-turn", "different", "denied", "gpt-5.4", chunkUsage(200), chunkUsage(300))
			return lines
		}},
		{"different session", func(lines []string) []string {
			lines[4] = treeUsage(t, treeChild, treeOther, "execution-turn", "root", "denied", "gpt-5.4", chunkUsage(200), chunkUsage(300))
			return lines
		}},
		{"duplicate response", func(lines []string) []string {
			lines[4] = treeUsage(t, treeChild, treeParent, "execution-turn", "root", "retry", "gpt-5.4", chunkUsage(200), chunkUsage(300))
			return lines
		}},
		{"reused earlier response", func(lines []string) []string {
			return slices.Insert(lines, 3, treeUsage(t, treeChild, treeParent, "execution-turn", "root", "denied", "gpt-5.4", chunkUsage(100), chunkUsage(100)))
		}},
		{"compaction", func(lines []string) []string {
			return slices.Insert(lines, 5, treeJSON(t, treeAt, "compacted", map[string]any{"compaction_response_id": "denied"}))
		}},
		{"new context", func(lines []string) []string {
			return slices.Insert(lines, 5, treeContext(t, "other", "other", "gpt-5.4"), treeContext(t, "execution-turn", "root", "gpt-5.4"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := tc.change(chunkReview(t))
			s := codexTreeService(t)
			path := treePath(s, "unproven")
			writeSource(t, path, lines[:len(lines)-1]...)
			scanFacts(t, s)
			appendSource(t, path, lines[len(lines)-1])
			scanFacts(t, s)
			rows := treeLedger(t, s)
			if !slices.ContainsFunc(rows, func(r treeReadRow) bool { return r.measured && r.input == 500 && r.cached == 50 && r.output == 100 }) {
				t.Errorf("expected full unproven legacy delta, got %v", treeInputs(rows))
			}
			rebuildTreeLedger(t, s)
		})
	}
}

func TestCodexChunkUpgradeFifteen(t *testing.T) {
	s := codexTreeService(t)
	path := treePath(s, "old-interval")
	writeSource(t, path, chunkReview(t)...)
	scanFacts(t, s)
	identityExec(t, s, `UPDATE usage_source_files SET parser_version=15 WHERE path=?`, path)
	identityExec(t, s, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,source_path,source_offset,input_tokens)
SELECT 'old-duplicate',client,session_id,event_id,event_at,model,source_path,source_offset+1,500 FROM usage_events WHERE input_tokens=300`)
	if got := treeInputs(treeLedger(t, s)); !slices.Equal(got, []int64{100, 200, 300, 500}) {
		t.Fatal(got)
	}
	if changes := scanFacts(t, s); changes["replaced"] == 0 || changes["source_resets"] != 0 {
		t.Fatalf("upgrade scan: %v", changes)
	}
	if got := treeInputs(treeLedger(t, s)); !slices.Equal(got, []int64{100, 200, 300, 500}) {
		t.Fatalf("unmapped historical usage after upgrade: %v", got)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE event_key='old-duplicate' AND source_path GLOB 'detached:codex:*'`); n != 1 {
		t.Fatalf("upgrade did not detach the unproved old key: %d", n)
	}
	assertStableUsageScan(t, s)
}
