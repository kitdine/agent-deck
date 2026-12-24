package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
)

func factsMeta(id, session string) string {
	return fmt.Sprintf("{\"type\":\"session_meta\",\"payload\":{\"id\":%q,\"session_id\":%q,\"cli_version\":\"0.169.0\"}}\n", id, session)
}

func tableRows(t *testing.T, s *Service, query string) []string {
	t.Helper()
	rows, err := s.Store.DB.Query(query)
	if err != nil {
		t.Fatal(query, err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for rows.Next() {
		values, pointers := make([]any, len(columns)), make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprint(values...))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// storedUsage is everything but the pricing facts that a backfill must keep.
func storedUsage(t *testing.T, s *Service) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, table := range []string{
		"usage_events", "usage_tool_calls", "usage_tool_files", "usage_work_signals", "usage_sessions",
		"usage_run_bindings", "usage_run_sources", "telemetry_observations", "telemetry_contributions", "quota_session_samples",
	} {
		out[table] = tableRows(t, s, "SELECT * FROM "+table)
	}
	out["sources"] = tableRows(t, s, "SELECT path,identity,size,cursor,session_id,session_started_at,changed_at,thread_id FROM usage_source_files ORDER BY path")
	return out
}

func storedFacts(t *testing.T, s *Service) []string {
	t.Helper()
	return tableRows(t, s, "SELECT event_key,facts_json FROM usage_request_facts ORDER BY event_key")
}

// forgetFacts returns the store to what v0.7.5 left: no facts, the older
// parser versions, no producer version in the Codex cursor and a checkpoint
// proof of the last decoded bytes only.
func forgetFacts(t *testing.T, s *Service, claude int) {
	t.Helper()
	identityExec(t, s, `DELETE FROM usage_request_facts;
UPDATE usage_source_files SET prefix_hash=substr(prefix_hash,1,instr(prefix_hash||':',':')-1),parser_version=8,
turn_id=replace(turn_id,',"producer_version":"0.169.0"','')`)
	identityExec(t, s, `UPDATE usage_source_files SET parser_version=? WHERE path LIKE '%/.claude/%'`, claude)
}

func scanFacts(t *testing.T, s *Service) map[string]int {
	t.Helper()
	changes, err := s.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return changes
}

func assertStableUsageScan(t *testing.T, s *Service) {
	t.Helper()
	open := s.Open
	defer func() { s.Open = open }()
	s.Open = func(path string) (SourceFile, error) {
		t.Errorf("stable source reopened: %s", path)
		return nil, errors.New("unexpected stable source read")
	}
	changes := scanFacts(t, s)
	for _, counter := range []string{"imported", "updated", "replaced", "source_resets"} {
		if changes[counter] != 0 {
			t.Fatalf("stable scan changed usage: %v", changes)
		}
	}
}

func summaryJSON(t *testing.T, s *Service) string {
	t.Helper()
	summary, err := s.Summary(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(summary)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestUpgradeBackfillsRequestFactsOnce(t *testing.T) {
	for _, claude := range []int{7, 8} {
		t.Run(fmt.Sprint("claude ", claude), func(t *testing.T) {
			s := identityService(t)
			identityInventory(t, s)
			codex := filepath.Join(s.Home, ".codex", "sessions", "2026", "10", "01")
			archived := filepath.Join(s.Home, ".codex", "archived_sessions")
			projects := filepath.Join(s.Home, ".claude", "projects", "p")
			active := filepath.Join(codex, "rollout-2026-10-01T00-00-00-"+childThread+".jsonl")
			pressed := filepath.Join(codex, "pressed.jsonl")
			gone := filepath.Join(codex, "gone.jsonl")
			compressed := filepath.Join(archived, "rollout-2026-10-01T00-00-00-"+otherThread+".jsonl")
			// The archived copy of the active session loses to it; the copy that
			// follows both is a sub-agent accounted under the same session.
			first := factsMeta(childThread, childThread) + rolloutUsage(childThread, 1, 10, "first")
			writeRolloutBytes(t, active, []byte(first))
			writeRolloutBytes(t, filepath.Join(archived, "copy.jsonl"), []byte(first))
			writeRolloutBytes(t, filepath.Join(codex, "sub.jsonl"), []byte(factsMeta("019a1234-abcd-7000-8000-000000000003", childThread)+rolloutUsage("sub", 4, 40, "sub")))
			pressedBody := factsMeta("pressed", "pressed") + rolloutUsage("pressed", 5, 50, "pressed")
			writeRolloutBytes(t, pressed, []byte(pressedBody))
			writeRolloutBytes(t, gone, []byte(factsMeta("gone", "gone")+rolloutUsage("gone", 6, 60, "gone")))
			writeRolloutBytes(t, compressed+".zst", rolloutEncoder(t).EncodeAll([]byte(factsMeta(otherThread, otherThread)+rolloutUsage(otherThread, 7, 70, "compressed")), nil))
			main := filepath.Join(projects, "main.jsonl")
			writeSource(t, main, claudeUser("own", "2026-10-01T01:00:00Z", "fix the crash"))
			writeSource(t, filepath.Join(projects, "main", "subagents", "agent.jsonl"),
				claudeUser("own", "2026-10-01T01:00:01Z", "look"), claudeAssistant("own", "side", "2026-10-01T01:00:02Z", claudeEdit("side-edit", "/fixture/side.go")))
			scanFacts(t, s)
			appendSource(t, main, claudeAssistant("own", "m1", "2026-10-01T01:00:03Z", claudeEdit("edit", "/fixture/main.go")))
			appendSource(t, active, strings.TrimSuffix(rolloutUsage(childThread, 2, 20, "second"), "\n"))
			removeRollout(t, gone)
			scanFacts(t, s)
			identityObservation(t, s, "fileless", "019a1234-abcd-7000-8000-000000000009")
			identityObservation(t, s, "rollout", childThread)
			if settled, err := identitySettle(s); err != nil || settled.Owned != 1 {
				t.Fatalf("settled=%+v err=%v", settled, err)
			}
			identityExec(t, s, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact,ambiguity_reason)
VALUES(80,'codex','official','1','2026-10-01T00:00:00Z','2026-10-01T00:09:00Z',1,'');
INSERT INTO usage_run_bindings(event_key,run_id) SELECT event_key,80 FROM usage_events WHERE session_id='pressed' OR source_path LIKE '%/rollout-%' OR source_path LIKE '%/gone.jsonl';
INSERT INTO usage_run_sources(run_id,path,start_offset,end_offset,start_hash,end_hash) SELECT 80,path,0,cursor,'','' FROM usage_source_files WHERE path LIKE '%/pressed.jsonl'`)

			// Every request but the vanished one regains exactly what a first
			// import of its source records.
			facts := slices.DeleteFunc(storedFacts(t, s), func(row string) bool { return strings.HasPrefix(row, "codex:gone:") })
			if len(facts) != 7 {
				t.Fatalf("fixture facts=%v", facts)
			}
			if claude == 8 {
				// Codex compressed this session between the two versions' scans.
				writeRolloutBytes(t, pressed+".zst", rolloutEncoder(t).EncodeAll([]byte(pressedBody), nil))
				removeRollout(t, pressed)
			}
			forgetFacts(t, s, claude)
			before := storedUsage(t, s)
			sources := before["sources"]
			delete(before, "sources")
			progress := &scanProgressRecorder{}
			s.Progress = progress
			changes := scanFacts(t, s)
			s.Progress = nil
			if changes["source_resets"] != 0 || changes["replaced"] == 0 || progress.updates[0].Reason != ParserVersionRereadReason && claude == 7 {
				t.Fatalf("backfill=%v progress=%v", changes, progress.updates)
			}
			after := storedUsage(t, s)
			if claude == 7 && !reflect.DeepEqual(after["sources"], sources) {
				t.Fatalf("sources %v -> %v", sources, after["sources"])
			}
			delete(after, "sources")
			for table := range before {
				if len(before[table]) == 0 && table != "quota_session_samples" {
					t.Fatalf("fixture has no %s", table)
				}
				if !reflect.DeepEqual(after[table], before[table]) {
					t.Errorf("%s changed:\n%v\n%v", table, before[table], after[table])
				}
			}
			if got := storedFacts(t, s); !reflect.DeepEqual(got, facts) {
				t.Fatalf("facts:\n%v\nwant:\n%v", got, facts)
			}
			backfilled := summaryJSON(t, s)

			// Nothing is read again, by the plan or by the scan.
			s.Open = func(path string) (SourceFile, error) {
				t.Errorf("read again: %s", path)
				return os.Open(path)
			}
			inventory, err := s.Inventory(context.Background())
			if err != nil || len(inventory.Added)+len(inventory.Appended)+len(inventory.Mutated)+len(inventory.Removed) != 0 {
				t.Fatalf("inventory=%+v err=%v", inventory, err)
			}
			if changes := scanFacts(t, s); changes["imported"]+changes["updated"]+changes["replaced"] != 0 {
				t.Fatalf("second scan=%v", changes)
			}
			s.Open = nil
			if _, warnings, err := s.Rebuild(context.Background()); err != nil || len(warnings) != 0 {
				t.Fatalf("rebuild=%v %v", warnings, err)
			}
			if rebuilt := summaryJSON(t, s); rebuilt != backfilled {
				t.Fatalf("summary\nbackfill %s\nrebuild %s", backfilled, rebuilt)
			}
		})
	}
}

func TestUpgradeBackfillDoesNotChangeStandardCost(t *testing.T) {
	s := identityService(t)
	writeRolloutBytes(t, filepath.Join(s.Home, ".codex", "sessions", "a.jsonl"), []byte(strings.NewReplacer("gpt-5", "gpt-5.4", "03Z", "03.100Z").Replace(factsMeta("a", "a")+rolloutUsage("a", 1, 10, "x"))))
	writeRolloutBytes(t, filepath.Join(s.Home, ".claude", "projects", "a.jsonl"), []byte(claudeUsageLine))
	scanFacts(t, s)
	want := summaryJSON(t, s)
	forgetFacts(t, s, 7)
	before := summaryJSON(t, s)
	scanFacts(t, s)
	backfilled := summaryJSON(t, s)
	if _, _, err := s.Rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	if rebuilt := summaryJSON(t, s); before != want || backfilled != want || rebuilt != want {
		t.Fatalf("summary\nbefore %s\nbackfill %s\nrebuild %s", before, backfilled, rebuilt)
	}
}

func TestUpgradeBackfillKeepsUnprovenRequests(t *testing.T) {
	t.Run("codex reclassification", func(t *testing.T) {
		s := identityService(t)
		path := filepath.Join(s.Home, ".codex", "archived_sessions", "a.jsonl")
		owner := filepath.Join(s.Home, ".codex", "sessions", "a.jsonl")
		meta, duplicate := factsMeta("a", "a"), rolloutUsage("a", 2, 20, "duplicate")
		measured := strings.Replace(rolloutUsage("a", 3, 30, "measured"),
			`"last_token_usage":{"input_tokens":30,"output_tokens":1}`,
			`"last_token_usage":{"input_tokens":30,"output_tokens":1},"total_token_usage":{"input_tokens":30,"output_tokens":1}`, 1)
		// Cumulative evidence proves a 40-token delta, but supplies no
		// per-request last-usage facts.
		cumulative := `{"type":"event_msg","timestamp":"2026-10-01T00:04:03Z","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":70,"output_tokens":2}}}}
`
		writeRolloutBytes(t, path, []byte(meta+rolloutUsage("a", 1, 10, "corrected")+duplicate+measured+cumulative))
		writeRolloutBytes(t, owner, []byte(meta+duplicate))
		scanFacts(t, s)
		const duplicateRow = `SELECT e.*,f.facts_json FROM usage_events e JOIN usage_request_facts f USING(event_key) WHERE event_id='turn-2'`
		beforeCopy := tableRows(t, s, duplicateRow)
		if len(beforeCopy) != 1 || !strings.Contains(beforeCopy[0], owner) {
			t.Fatalf("live duplicate did not own the request: %v", beforeCopy)
		}
		beforeMeasured := tableRows(t, s, `SELECT * FROM usage_events WHERE input_tokens=30`)
		identityExec(t, s, `UPDATE usage_events SET input_tokens=11 WHERE event_id='turn-1';
DELETE FROM usage_request_facts WHERE event_key IN (SELECT event_key FROM usage_events WHERE source_path=?)`, path)
		identityExec(t, s, `UPDATE usage_source_files SET parser_version=8 WHERE path=?`, path)
		changes := scanFacts(t, s)
		if changes["replaced"] != 3 || changes["updated"] != 2 || changes["source_resets"] != 0 {
			t.Fatalf("expected one parser replay of the same generation: %v", changes)
		}
		if after := tableRows(t, s, duplicateRow); !reflect.DeepEqual(after, beforeCopy) {
			t.Fatalf("replay changed the other source's owned row or evidence: %v -> %v", beforeCopy, after)
		}
		if after := tableRows(t, s, `SELECT * FROM usage_events WHERE input_tokens=30`); len(beforeMeasured) != 1 || !reflect.DeepEqual(after, beforeMeasured) {
			t.Fatalf("replay changed the unchanged owner's measured row: %v -> %v", beforeMeasured, after)
		}
		for query, want := range map[string]int{
			`SELECT count(*) FROM usage_events`: 4,
			`SELECT count(*) FROM usage_events e JOIN usage_request_facts f USING(event_key)
WHERE event_id='turn-1' AND e.input_tokens=10 AND json_extract(f.facts_json,'$.input_tokens')=10`: 1,
			`SELECT count(*) FROM usage_events e LEFT JOIN usage_request_facts f USING(event_key)
WHERE e.input_tokens=40 AND f.event_key IS NULL`: 1,
		} {
			if got := identityCount(t, s, query); got != want {
				t.Errorf("%s = %d, want %d", query, got, want)
			}
		}
		assertStableUsageScan(t, s)
	})

	for _, oldVersion := range []int{7, 8} {
		t.Run(fmt.Sprintf("claude v%d facts only", oldVersion), func(t *testing.T) {
			s := identityService(t)
			path := filepath.Join(s.Home, ".claude", "projects", "a.jsonl")
			owner := filepath.Join(s.Home, ".claude", "projects", "z.jsonl")
			call := func(id string, tokens int) string {
				return fmt.Sprintf(`{"type":"assistant","timestamp":"2026-10-01T00:00:00Z","sessionId":"s","message":{"id":%q,"model":"claude-sonnet-4-5","usage":{"input_tokens":%d,"output_tokens":1}}}
`, id, tokens)
			}
			duplicate := call("other", 20)
			writeRolloutBytes(t, path, []byte(call("unproven", 10)+duplicate+call("proven", 30)))
			writeRolloutBytes(t, owner, []byte(duplicate))
			scanFacts(t, s)
			const otherFact = `SELECT source_path,f.facts_json FROM usage_events JOIN usage_request_facts f USING(event_key) WHERE event_id='other'`
			beforeCopy := tableRows(t, s, otherFact)
			if len(beforeCopy) != 1 || !strings.Contains(beforeCopy[0], owner) {
				t.Fatalf("invalid live Claude owner fixture: %v", beforeCopy)
			}
			identityExec(t, s, `UPDATE usage_events SET input_tokens=11 WHERE event_id='unproven';
DELETE FROM usage_request_facts WHERE event_key IN (SELECT event_key FROM usage_events WHERE source_path=?)`, path)
			identityExec(t, s, `UPDATE usage_source_files SET parser_version=? WHERE path=?`, oldVersion, path)
			before := storedUsage(t, s)
			changes := scanFacts(t, s)
			if changes["imported"] != 0 || changes["updated"] != 1 || changes["source_resets"] != 0 ||
				!reflect.DeepEqual(storedUsage(t, s), before) || !reflect.DeepEqual(tableRows(t, s, otherFact), beforeCopy) {
				t.Fatalf("facts-only backfill did not preserve existing usage, checkpoint and owner: %v", changes)
			}
			const facts = `SELECT event_id FROM usage_events JOIN usage_request_facts USING(event_key) ORDER BY event_id`
			if got := tableRows(t, s, facts); !slices.Equal(got, []string{"other", "proven"}) {
				t.Fatalf("facts-only backfill attached unproven facts: %v", got)
			}
			assertStableUsageScan(t, s)
		})
	}
}

// A source that grew or whose stored proof no longer matches is read from its
// beginning like any other; only the second one is a replacement.
func TestUpgradeBackfillReadsChangedSources(t *testing.T) {
	for _, form := range []string{"plain", "compressed"} {
		for _, change := range []string{"grown", "replaced"} {
			t.Run(form+" "+change, func(t *testing.T) {
				s := identityService(t)
				path := filepath.Join(s.Home, ".codex", "sessions", "a.jsonl")
				first := factsMeta(childThread, childThread) + rolloutUsage(childThread, 1, 10, "x")
				write := func(body string) {
					if form == "plain" {
						writeRolloutBytes(t, path, []byte(body))
						return
					}
					writeRolloutBytes(t, path+".zst", rolloutEncoder(t).EncodeAll([]byte(body), nil))
				}
				write(first)
				scanFacts(t, s)
				identityExec(t, s, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact,ambiguity_reason)
VALUES(80,'codex','official','1','2026-10-01T00:00:00Z','2026-10-01T00:09:00Z',1,'');
INSERT INTO usage_run_bindings(event_key,run_id) SELECT event_key,80 FROM usage_events`)
				forgetFacts(t, s, 8)
				resets, events := 0, 2
				if change == "grown" {
					write(first + rolloutUsage(childThread, 2, 20, "y"))
				} else {
					resets, events = 1, 3
					write(factsMeta(childThread, childThread) + rolloutUsage(childThread, 3, 1000, "other") + rolloutUsage(childThread, 4, 2000, "other"))
				}
				if changes := scanFacts(t, s); changes["source_resets"] != resets {
					t.Fatalf("changes=%v", changes)
				}
				for _, facts := range storedFacts(t, s) {
					if !strings.Contains(facts, `"producer_version":"0.169.0"`) {
						t.Errorf("facts=%s", facts)
					}
				}
				for query, want := range map[string]int{
					`SELECT count(*) FROM usage_events`:                                             events,
					`SELECT count(*) FROM usage_request_facts`:                                      2,
					`SELECT count(*) FROM usage_run_bindings`:                                       1,
					fmt.Sprint(`SELECT parser_version=`, ParserVersion, ` FROM usage_source_files`): 1,
				} {
					if got := identityCount(t, s, query); got != want {
						t.Errorf("%s=%d want %d", query, got, want)
					}
				}
			})
		}
	}
}

// A checkpoint with a digest of its whole prefix does not vouch for a prefix
// rewritten in place ahead of the last committed bytes.
func TestUpgradeBackfillRejectsRewrittenPrefix(t *testing.T) {
	for _, rewritten := range []bool{false, true} {
		t.Run(fmt.Sprintf("rewritten=%t", rewritten), func(t *testing.T) {
			s := identityService(t)
			path := filepath.Join(s.Home, ".codex", "sessions", "a.jsonl")
			body := factsMeta(childThread, childThread) + strings.Repeat("{\"type\":\"event_msg\",\"payload\":{}}\n", 200) + rolloutUsage(childThread, 1, 10, "x")
			writeRolloutBytes(t, path, []byte(body))
			scanFacts(t, s)
			identityExec(t, s, `DELETE FROM usage_request_facts; UPDATE usage_source_files SET parser_version=8`)
			identityExec(t, s, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact,ambiguity_reason)
VALUES(80,'codex','official','1','2026-10-01T00:00:00Z','2026-10-01T00:09:00Z',1,'');
INSERT INTO usage_run_bindings(event_key,run_id) SELECT event_key,80 FROM usage_events;
INSERT INTO usage_run_sources(run_id,path,start_offset,end_offset,start_hash,end_hash)
SELECT 80,path,0,cursor,'',prefix_hash FROM usage_source_files`)
			resets, sourceBindings, version := 0, 1, "0.169.0"
			if rewritten {
				resets, sourceBindings, version = 1, 0, "0.170.0"
				body = strings.Replace(body, "0.169.0", "0.170.0", 1)
			}
			writeRolloutBytes(t, path, []byte(body+rolloutUsage(childThread, 2, 20, "y")))
			if changes := scanFacts(t, s); changes["source_resets"] != resets {
				t.Fatalf("changes=%v want resets %d", changes, resets)
			}
			if facts := storedFacts(t, s); len(facts) != 2 || identityCount(t, s, `SELECT count(*) FROM usage_events`) != 2 ||
				identityCount(t, s, `SELECT COUNT(*) FROM usage_request_facts WHERE json_extract(facts_json,'$.producer_version')=?`, version) != 2 {
				t.Fatalf("facts=%v", facts)
			}
			if got := identityCount(t, s, `SELECT count(*) FROM usage_run_bindings WHERE run_id=80`); got != 1 ||
				identityCount(t, s, `SELECT count(*) FROM usage_run_sources WHERE run_id=80`) != sourceBindings {
				t.Fatalf("historical binding count=%d, want 1, source binding count should be %d", got, sourceBindings)
			}
			assertStableUsageScan(t, s)
		})
	}
}

// A vanished source that returns still has the older checkpoint; its request
// gains facts without losing its run.
func TestUpgradeBackfillReadsReturningSource(t *testing.T) {
	s := identityService(t)
	path := filepath.Join(s.Home, ".codex", "sessions", "a.jsonl")
	body := []byte(factsMeta(childThread, childThread) + rolloutUsage(childThread, 1, 10, "x"))
	writeRolloutBytes(t, path, body)
	scanFacts(t, s)
	removeRollout(t, path)
	scanFacts(t, s)
	identityExec(t, s, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact,ambiguity_reason)
VALUES(80,'codex','official','1','2026-10-01T00:00:00Z','2026-10-01T00:09:00Z',1,'');
INSERT INTO usage_run_bindings(event_key,run_id) SELECT event_key,80 FROM usage_events`)
	forgetFacts(t, s, 8)
	before := storedUsage(t, s)["usage_events"]
	for range 2 {
		scanFacts(t, s)
		if facts := storedFacts(t, s); len(facts) != 0 || !reflect.DeepEqual(storedUsage(t, s)["usage_events"], before) {
			t.Fatalf("vanished source gained %v", facts)
		}
	}
	writeRolloutBytes(t, path+".zst", rolloutEncoder(t).EncodeAll(body, nil))
	if changes := scanFacts(t, s); changes["source_resets"] != 0 {
		t.Fatalf("returning source=%v", changes)
	}
	if facts := storedFacts(t, s); len(facts) != 1 || !reflect.DeepEqual(storedUsage(t, s)["usage_events"], before) || identityCount(t, s, `SELECT count(*) FROM usage_run_bindings`) != 1 {
		t.Fatalf("returning source facts=%v", facts)
	}
}

// Copies follow their own rules at an older version: one takes over the
// request of an owner that vanished, and the owner takes it back on return.
func TestUpgradeBackfillMovesRequestsBetweenCopies(t *testing.T) {
	s := identityService(t)
	copied := filepath.Join(s.Home, ".codex", "archived_sessions", "a.jsonl")
	owner := filepath.Join(s.Home, ".codex", "sessions", "a.jsonl")
	frame := rolloutEncoder(t).EncodeAll([]byte(factsMeta(childThread, childThread)+rolloutUsage(childThread, 1, 10, "x")), nil)
	writeRolloutBytes(t, copied+".zst", frame)
	writeRolloutBytes(t, owner+".zst", frame)
	scanFacts(t, s)
	for _, want := range []string{copied, owner} {
		forgetFacts(t, s, 8)
		if want == copied {
			removeRollout(t, owner+".zst")
		} else {
			writeRolloutBytes(t, owner+".zst", frame)
		}
		scanFacts(t, s)
		if n := identityCount(t, s, `SELECT count(*) FROM usage_events e JOIN usage_request_facts f USING(event_key) WHERE source_path=?`, want); n != 1 || identityCount(t, s, `SELECT count(*) FROM usage_events`) != 1 {
			t.Fatalf("%s does not own the request with facts", want)
		}
	}
}

type cancelBackfill struct {
	cancel context.CancelFunc
	at     int
}

func (p cancelBackfill) Start() {}
func (p cancelBackfill) Stop()  {}
func (p cancelBackfill) Update(progress ScanProgress) {
	if progress.Processed == p.at {
		p.cancel()
	}
}

func TestUpgradeBackfillResumes(t *testing.T) {
	const count = 60
	s := identityService(t)
	s.ReduceWorkers = 2
	createCompressedHistory(t, s.Home, count/3, 0)
	for i := range count / 3 {
		id := fmt.Sprint("plain-", i)
		writeRolloutBytes(t, filepath.Join(s.Home, ".codex", "sessions", id+".jsonl"), []byte(factsMeta(id, id)+rolloutUsage(id, 1, i+1, "x")))
		writeSource(t, filepath.Join(s.Home, ".claude", "projects", fmt.Sprint(i, ".jsonl")), claudeAssistant(fmt.Sprint("claude-", i), "m", "2026-10-01T01:00:00Z", ""))
	}
	scanFacts(t, s)
	facts := storedFacts(t, s)
	if len(facts) != count {
		t.Fatalf("fixture facts=%d", len(facts))
	}
	forgetFacts(t, s, 7)
	before := storedUsage(t, s)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Progress = cancelBackfill{cancel, count / 2}
	if _, err := s.Scan(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("backfill did not stop: %v", err)
	}
	s.Progress = nil
	current := fmt.Sprintf(`SELECT count(*) FROM usage_source_files WHERE parser_version=CASE client WHEN 'claude' THEN %d ELSE %d END`,
		currentUsageRevision("claude"), ParserVersion)
	done := identityCount(t, s, current)
	if done == 0 || done == count || len(storedFacts(t, s)) != done || !reflect.DeepEqual(storedUsage(t, s), before) {
		t.Fatalf("stopped after %d sources with %d facts", done, len(storedFacts(t, s)))
	}

	// A failed publication rolls back its transaction and keeps the request.
	identityExec(t, s, `CREATE TRIGGER reject_facts BEFORE INSERT ON usage_request_facts WHEN (SELECT count(*) FROM usage_request_facts)>=`+fmt.Sprint(done+5)+` BEGIN SELECT RAISE(ABORT,'injected fact failure'); END`)
	if _, err := s.Scan(context.Background()); err == nil || !strings.Contains(err.Error(), "injected fact failure") {
		t.Fatalf("injected failure: %v", err)
	}
	identityExec(t, s, `DROP TRIGGER reject_facts`)
	if failed := identityCount(t, s, current); failed < done || len(storedFacts(t, s)) != failed || !reflect.DeepEqual(storedUsage(t, s), before) {
		t.Fatalf("failure kept %d sources with %d facts", failed, len(storedFacts(t, s)))
	}
	done = identityCount(t, s, current)

	var opens atomic.Int64
	s.Open = func(path string) (SourceFile, error) {
		opens.Add(1)
		return os.Open(path)
	}
	scanFacts(t, s)
	if opens.Load() != int64(count-done) || !reflect.DeepEqual(storedFacts(t, s), facts) || !reflect.DeepEqual(storedUsage(t, s), before) {
		t.Fatalf("resume opened %d of %d", opens.Load(), count-done)
	}
	scanFacts(t, s)
	if opens.Load() != int64(count-done) {
		t.Fatal("a finished source was opened again")
	}
}

// A source that cannot be read keeps its request without facts and delays
// only itself.
func TestUpgradeBackfillRetriesFailedSource(t *testing.T) {
	s := identityService(t)
	bad := filepath.Join(s.Home, ".codex", "sessions", "bad.jsonl")
	body := rolloutEncoder(t).EncodeAll([]byte(factsMeta(childThread, childThread)+rolloutUsage(childThread, 1, 10, "x")), nil)
	writeRolloutBytes(t, bad+".zst", body)
	writeRolloutBytes(t, filepath.Join(s.Home, ".codex", "sessions", "good.jsonl"), []byte(factsMeta(otherThread, otherThread)+rolloutUsage(otherThread, 2, 20, "y")))
	scanFacts(t, s)
	forgetFacts(t, s, 8)
	before := storedUsage(t, s)["usage_events"]
	writeRolloutBytes(t, bad+".zst", []byte("not a frame"))
	for range 2 {
		if _, err := s.Scan(context.Background()); !ingest.IsSourceReadError(err) {
			t.Fatalf("unreadable source: %v", err)
		}
		if facts := storedFacts(t, s); len(facts) != 1 || !reflect.DeepEqual(storedUsage(t, s)["usage_events"], before) {
			t.Fatalf("facts=%v", facts)
		}
	}
	writeRolloutBytes(t, bad+".zst", body)
	if changes := scanFacts(t, s); changes["source_resets"] != 0 || len(storedFacts(t, s)) != 2 || !reflect.DeepEqual(storedUsage(t, s)["usage_events"], before) {
		t.Fatalf("recovered source=%v facts=%v", changes, storedFacts(t, s))
	}
}
