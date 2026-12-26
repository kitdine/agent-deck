package usage

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

// A source is a small part of its client, one of several alike, or nearly all
// of it. Each gives exactly its own facts, read through the source index.
func TestI3RebuildReadsOneSourceOfTheClient(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		own, others, perPath int
	}{
		{"sparse", 3, 60, 20},
		{"many sources", 12, 24, 12},
		{"dominant source", 400, 4, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identityService(t)
			path := treePath(s, "source")
			detached := sourceid.Detached(sourceid.Key{Client: sourceid.Codex, Stored: path}).Stored
			tx, err := s.Store.DB.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			n := int64(0)
			insert := func(client, stored string) replayUsageFact {
				t.Helper()
				n++
				// Every column holds a value no other column or row has.
				f := replayUsageFact{key: fmt.Sprintf("key-%04d", 9999-n), session: fmt.Sprintf("session-%d", n%3), turn: fmt.Sprintf("turn-%d", n),
					source: stored, offset: n*100 + 9, vector: store.UsageEvidenceVector{Model: fmt.Sprintf("model-%d", n), EventAt: fmt.Sprintf("2026-11-12T01:%02d:%02dZ", n/60, n%60),
						Input: n*100 + 1, CachedInput: n*100 + 2, Output: n*100 + 3, Read: n*100 + 4, Creation: n*100 + 5, Write5m: n*100 + 6, Write1h: n*100 + 7, Write: n*100 + 8}}
				if _, err := tx.ExecContext(t.Context(), `INSERT INTO usage_events(event_key,client,session_id,event_id,source_offset,source_path,event_at,model,
				  input_tokens,cached_input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,cache_write_5m_tokens,cache_write_1h_tokens,cache_write_tokens)
				  VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, f.key, client, f.session, f.turn, f.offset, f.source, f.vector.EventAt, f.vector.Model,
					f.vector.Input, f.vector.CachedInput, f.vector.Output, f.vector.Read, f.vector.Creation, f.vector.Write5m, f.vector.Write1h, f.vector.Write); err != nil {
					t.Fatal(err)
				}
				return f
			}
			var want []replayUsageFact
			for i := range max(tc.own, tc.others) {
				if i < tc.own {
					stored := path
					if i%3 == 1 {
						stored = detached
					}
					want = append(want, insert("codex", stored))
				}
				if i < tc.others {
					insert("codex", treePath(s, fmt.Sprintf("other-%d", i/tc.perPath)))
				}
			}
			for _, foreign := range [][2]string{{"claude", path}, {"Codex", path}, {"codex", strings.ToUpper(path)}} {
				insert(foreign[0], foreign[1])
			}
			got, err := replayFactsForSource(t.Context(), tx, InventoryEntry{Client: "codex", Path: path})
			if err != nil {
				t.Fatal(err)
			}
			for _, facts := range [][]replayUsageFact{got, want} {
				slices.SortFunc(facts, func(a, b replayUsageFact) int { return strings.Compare(a.key, b.key) })
			}
			if !slices.Equal(got, want) {
				t.Fatalf("read %d facts, want %d\ngot  %+v\nwant %+v", len(got), len(want), got, want)
			}

			plan, err := tx.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+replayFactsForSourceSQL, "codex", path, detached)
			if err != nil {
				t.Fatal(err)
			}
			defer plan.Close()
			var steps []string
			for plan.Next() {
				var id, parent, unused int
				var detail string
				if err := plan.Scan(&id, &parent, &unused, &detail); err != nil {
					t.Fatal(err)
				}
				steps = append(steps, detail)
			}
			if err := plan.Err(); err != nil {
				t.Fatal(err)
			}
			if want := []string{"SEARCH usage_events USING INDEX usage_events_source (source_path=?)"}; !slices.Equal(steps, want) {
				t.Fatalf("a source replay does more than look up its own events: %q", steps)
			}
		})
	}
}

// A rewrite is settled against the facts the source had. Neither the stored
// result nor the evidence it leaves depends on the order those rows come in.
func TestI3RebuildReplayIgnoresStoredOrder(t *testing.T) {
	run := func(reorder string) []string {
		t.Helper()
		s := identityService(t)
		path := treePath(s, "rewrite")
		meta := treeMeta(t, treeParent, treeParent, nil)
		legacy := func(input, total int64) string {
			return treeLegacy(t, treeTokens(input, 0, 0), treeTokens(total, 0, 0))
		}
		writeSource(t, path, meta, treeContext(t, "a", "a", "gpt-5.4"), legacy(10, 10), legacy(20, 30), legacy(40, 70),
			treeContext(t, "b", "b", "gpt-5.4"), legacy(4, 74), legacy(5, 79))
		scanFacts(t, s)
		before := tableRows(t, s, "SELECT input_tokens||'='||event_key FROM usage_events ORDER BY input_tokens")
		if len(before) != 5 {
			t.Fatalf("first read stored %v", before)
		}
		identityExec(t, s, reorder)
		writeSource(t, path, meta, treeContext(t, "a", "a", "gpt-5.4"), legacy(11, 11),
			treeContext(t, "c", "c", "gpt-5.4"), legacy(3, 14),
			treeContext(t, "d", "d", "gpt-5.4"), treeLegacy(t, nil, treeTokens(18, 0, 0)))
		scanFacts(t, s)
		// Names in place of generated keys, so that the lists below are fixed.
		name := func(text string) string {
			for _, row := range before {
				tokens, key, _ := strings.Cut(row, "=")
				text = strings.ReplaceAll(text, key, "old"+tokens)
			}
			return text
		}
		var got []string
		for _, row := range tableRows(t, s, `SELECT event_key||' '||input_tokens||' '||CASE WHEN source_path GLOB 'detached:*' THEN 'detached' ELSE 'source' END
		  FROM usage_events ORDER BY input_tokens`) {
			if row = name(row); !strings.HasPrefix(row, "old") {
				_, row, _ = strings.Cut(row, " ")
			}
			got = append(got, row)
		}
		for _, row := range tableRows(t, s, `SELECT json_extract(candidate_json,'$.Input')||' may repeat '||
		  (SELECT group_concat(value,',') FROM json_each(old_keys)) FROM usage_correction_evidence WHERE kind='pending' ORDER BY range_start`) {
			tokens, keys, _ := strings.Cut(name(row), " may repeat ")
			names := strings.Split(keys, ",")
			slices.Sort(names)
			got = append(got, tokens+" may repeat "+strings.Join(names, ","))
		}
		slices.Sort(got)
		return got
	}
	want := []string{"11 may repeat old10,old20,old40", "3 source", "4 may repeat old10,old20,old4,old40,old5",
		"old10 10 detached", "old20 20 detached", "old4 4 detached", "old40 40 detached", "old5 5 detached"}
	for name, reorder := range map[string]string{
		"written":  "SELECT 1",
		"reversed": "UPDATE usage_events SET rowid=-rowid",
		"shuffled": "UPDATE usage_events SET rowid=-(input_tokens*7919%101)",
	} {
		if got := run(reorder); !slices.Equal(got, want) {
			t.Errorf("%s:\ngot  %q\nwant %q", name, got, want)
		}
	}
}

func TestI3RebuildAliasesFollowAReplacedResponse(t *testing.T) {
	const (
		legacy, turned = "codex:legacy:one", "otel:turned"
		first, next    = codexResponsePrefix + "digest:execution:first", codexResponsePrefix + "digest:execution:next"
	)
	alias := func(old string) codexReplayMerge {
		return codexReplayMerge{aliases: []codexLedgerAlias{{next: next,
			old: codexLedgerRow{key: old, session: "session", path: "source"}}}}
	}
	for _, tc := range []struct {
		name, old, target string
		want              []string
	}{
		{"response", first, first, []string{first + ">" + next, turned + ">" + next, "unrelated>" + codexResponsePrefix + "other"}},
		{"legacy", legacy, first, []string{legacy + ">" + next, turned + ">" + first, "unrelated>" + codexResponsePrefix + "other"}},
		// No writer stores an alias to a legacy key. The row stands here
		// only to show that the alias table is not searched for one.
		{"legacy target", legacy, legacy, []string{legacy + ">" + next, turned + ">" + legacy, "unrelated>" + codexResponsePrefix + "other"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identityService(t)
			for key, target := range map[string]string{turned: tc.target, "unrelated": codexResponsePrefix + "other"} {
				identityExec(t, s, `INSERT INTO usage_correction_evidence(client,kind,evidence_key,thread_id,range_start,range_end,
				  source_path,canonical_key,record_family) VALUES('codex','alias',?,'thread',0,1,'source',?,'codex_response')`, key, target)
			}
			tx, err := s.Store.DB.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			event := Event{Key: next, Facts: &RequestFacts{codexResponse: &codexResponseEvidence{Scope: codexExecution}}}
			if err := alias(tc.old).publishAliases(t.Context(), tx, []Event{event}); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			got := tableRows(t, s, `SELECT evidence_key||'>'||canonical_key FROM usage_correction_evidence WHERE kind='alias' ORDER BY evidence_key`)
			slices.Sort(tc.want)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("aliases %v, want %v", got, tc.want)
			}
		})
	}
}

// publishAliases relies on this for both writers of a Codex alias.
func TestI3RebuildEveryCodexAliasNamesAResponse(t *testing.T) {
	s := identityService(t)
	identityInventory(t, s)
	for _, key := range []string{"response", "legacy"} {
		identityObservation(t, s, key, childThread)
	}
	identityExec(t, s, `UPDATE telemetry_observations SET response_id='response-'||observation_key,
	  input_tokens=CASE observation_key WHEN 'response' THEN 6 ELSE 4 END,output_tokens=0,
	  record_at='2026-11-12T01:00:00Z',received_at='2026-10-01T01:00:01Z'`)
	if got, err := identitySettle(s); err != nil || got.Owned != 2 {
		t.Fatalf("seed settlement: %+v %v", got, err)
	}
	response, legacy := treeTokens(6, 0, 0), treeTokens(4, 0, 0)
	writeSource(t, treePath(s, "execution"), treeMeta(t, childThread, childThread, nil), treeContext(t, "turn", "", "gpt-5"),
		treeUsage(t, childThread, childThread, "turn", "", "response-response", "gpt-5", response, response),
		treeLegacy(t, legacy, legacy))
	dual := treeTokens(10, 0, 1)
	writeSource(t, treePath(s, "dual"), treeMeta(t, treeParent, treeParent, nil), treeContext(t, "turn", "turn", "gpt-5.4"),
		treeUsage(t, treeParent, treeParent, "turn", "turn", "dual", "gpt-5.4", dual, dual), treeLegacy(t, dual, dual))
	check := func() {
		t.Helper()
		if n := identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence WHERE client='codex' AND kind='alias'`); n != 2 {
			t.Fatalf("recorded %d aliases, want a takeover and a double write", n)
		}
		if n := identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence WHERE client='codex' AND kind='alias'
		  AND canonical_key NOT GLOB 'codex:response:*'`); n != 0 {
			t.Fatalf("%d aliases name an event that is not a response", n)
		}
		if n := identityCount(t, s, `SELECT count(*) FROM telemetry_contributions WHERE observation_key='legacy'`); n != 1 {
			t.Fatal("a legacy event took over counted telemetry")
		}
	}
	scanFacts(t, s)
	check()
	if _, _, err := s.Rebuild(t.Context()); err != nil {
		t.Fatal(err)
	}
	check()
}
