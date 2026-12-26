package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/backup"
	"github.com/kitdine/agent-deck/internal/credentialvault"
	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

// claudeCall is a compact call with the model and prompt of claudeLine. Its
// String is the sent record and its return.
type claudeCall struct {
	session, request string
	output           int
	at               string
}

func (c claudeCall) String() string { return c.prompt(10) }

func (c claudeCall) prompt(input int) string {
	at := c.at
	if at == "" {
		at = "2026-12-20T13:00:00Z"
	}
	sent := fmt.Sprintf("sent-%s-%d-%d", c.request, c.output, input)
	return fmt.Sprintf(`{"type":"attachment","uuid":%q,"sessionId":%q,"timestamp":%q,"version":"2.1.340","attachment":{"type":"model_call","source":"compact","sent":{"model":"claude-opus-5-5"}}}`+"\n",
		sent, c.session, at) + fmt.Sprintf(`{"type":"attachment","parentUuid":%q,"sessionId":%q,"timestamp":%q,"version":"2.1.340","attachment":{"type":"model_call","source":"compact","came":{"requestId":%q,"isAnswered":true,"usage":{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":3,"cache_creation_input_tokens":2}}}}`,
		sent, c.session, at, c.request, input, c.output)
}

func (c claudeCall) key(t *testing.T) string {
	t.Helper()
	key, ok := ingest.ClaudeCallKey(c.session, c.request)
	if !ok {
		t.Fatal("no call key")
	}
	return key
}

func claudeRecordPath(s *Service, session string) string {
	return claudeProjectPath(s, session+"/subagents/model-calls/calls.jsonl.record")
}

func reopenIdentityService(t *testing.T, s *Service) *Service {
	t.Helper()
	root := filepath.Dir(s.Home)
	if err := s.Store.Close(); err != nil {
		t.Fatal(err)
	}
	return openIdentityService(t, root)
}

func claudeEventCount(t *testing.T, s *Service, key string) int {
	t.Helper()
	return identityCount(t, s, `SELECT count(*) FROM usage_events WHERE event_key=?`, key)
}

const claudeEventRows = `SELECT event_key,session_id,event_at,model,turn_index,input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens FROM usage_events ORDER BY 1`

// checkClaudeLedger verifies what every committed state must satisfy.
func checkClaudeLedger(t *testing.T, s *Service) {
	t.Helper()
	assertCounts(t, s, map[string]int{
		// The session table follows the events, also of other paths.
		`SELECT count(*) FROM (SELECT client,session_id,min(event_at) f,max(event_at) l FROM usage_events GROUP BY 1,2) e
		  FULL JOIN usage_sessions u ON u.client=e.client AND u.session_id=e.session_id WHERE (u.first_at,u.last_at) IS NOT (e.f,e.l)`: 0,
		// An alias leads to a counted event and is not counted itself.
		`SELECT count(*) FROM usage_correction_evidence a WHERE a.kind='alias' AND (EXISTS(SELECT 1 FROM usage_events WHERE event_key=a.evidence_key)
		  OR NOT EXISTS(SELECT 1 FROM usage_events WHERE event_key=a.canonical_key))`: 0,
		`SELECT count(*) FROM usage_correction_evidence d WHERE d.kind='detached' AND NOT EXISTS(SELECT 1 FROM usage_events WHERE event_key=d.evidence_key)`: 0,
		`SELECT count(*) FROM usage_claude_requests r WHERE NOT EXISTS(SELECT 1 FROM usage_events e WHERE e.event_key=r.event_key AND e.session_id=r.session_id)
		  OR (r.owner='compact')<>(r.event_key GLOB 'claude-call:*')`: 0,
		`SELECT count(*) FROM usage_request_facts WHERE event_key NOT IN (SELECT event_key FROM usage_events)`:                     0,
		`SELECT count(*) FROM usage_events WHERE event_key GLOB 'claude-call:*' AND turn_index IS NOT NULL`:                        0,
		`SELECT count(*) FROM usage_events WHERE client='claude' AND event_key NOT IN (SELECT event_key FROM usage_request_facts)`: 0,
	})
}

// assertClaudeStable verifies that neither a scan, a restart nor a replay of
// all sources changes what is counted, and that an unchanged scan reads none.
func assertClaudeStable(t *testing.T, s *Service) *Service {
	t.Helper()
	checkClaudeLedger(t, s)
	want := tableRows(t, s, claudeEventRows)
	s = reopenIdentityService(t, s)
	reads := countBodyReads(s)
	assertNoUsageChange(t, scanFacts(t, s))
	if paths := reads.take(); len(paths) != 0 {
		t.Fatalf("an unchanged scan read %v", paths)
	}
	assertNoUsageChange(t, rebuildUsage(t, s))
	checkClaudeLedger(t, s)
	if got := tableRows(t, s, claudeEventRows); !reflect.DeepEqual(got, want) {
		t.Fatalf("a replay changed the events:\n%v\nwant\n%v", got, want)
	}
	return s
}

// One request is counted once, under its message, whichever record comes
// first and whatever path publishes it.
func TestClaudeCompactCountsARequestOnceInEitherOrder(t *testing.T) {
	call, message := claudeCall{session: "s", request: "r1", output: 5}, claudeLine{"s", "m1", "r1", 5, 1}
	other := claudeLine{"s", "m9", "r9", 1, 3}
	filler := func(n int) (lines []string) {
		for i := range n {
			lines = append(lines, claudeLine{"s", fmt.Sprintf("f%d", i), fmt.Sprintf("fr%d", i), 1, i % 3000}.String())
		}
		return lines
	}
	record := func(t *testing.T, s *Service) { writeSource(t, claudeRecordPath(s, "s"), call.String()) }
	transcript := func(lines ...string) func(*testing.T, *Service) {
		return func(t *testing.T, s *Service) { writeSource(t, claudeProjectPath(s, "s.jsonl"), lines...) }
	}
	grow := func(lines ...string) func(*testing.T, *Service) {
		return func(t *testing.T, s *Service) { appendSource(t, claudeProjectPath(s, "s.jsonl"), lines...) }
	}
	for name, tc := range map[string]struct {
		steps  []func(*testing.T, *Service)
		events int
	}{
		"call, then a new transcript":        {[]func(*testing.T, *Service){record, transcript(message.String(), other.String())}, 2},
		"call, then an append":               {[]func(*testing.T, *Service){transcript(other.String()), record, grow(message.String())}, 2},
		"call, then two messages":            {[]func(*testing.T, *Service){record, transcript(message.String(), claudeLine{"s", "m2", "r1", 5, 2}.String(), other.String())}, 2},
		"call, then the end of large source": {[]func(*testing.T, *Service){record, transcript(append(filler(writeTxRows+40), message.String())...)}, writeTxRows + 41},
		"call, then the head of large source": {[]func(*testing.T, *Service){record,
			transcript(append([]string{message.String()}, filler(writeTxRows+40)...)...)}, writeTxRows + 41},
		"message, then a new record": {[]func(*testing.T, *Service){transcript(message.String(), other.String()), record}, 2},
		"message, then a grown record": {[]func(*testing.T, *Service){transcript(message.String()), func(t *testing.T, s *Service) {
			writeSource(t, claudeRecordPath(s, "s"), claudeCall{session: "s", request: "r7", output: 9}.String())
		}, func(t *testing.T, s *Service) { appendSource(t, claudeRecordPath(s, "s"), call.String()) }}, 2},
		"one round": {[]func(*testing.T, *Service){func(t *testing.T, s *Service) {
			record(t, s)
			transcript(message.String(), other.String())(t, s)
		}}, 2},
	} {
		for _, replay := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, rebuild=%t", name, replay), func(t *testing.T) {
				s := identityService(t)
				imported := 0
				for _, step := range tc.steps {
					step(t, s)
					if replay {
						imported += rebuildUsage(t, s)["imported"]
					} else {
						changes := scanFacts(t, s)
						imported += changes["imported"]
						if changes["removed"] != 0 || changes["unsupported"] != 0 {
							t.Fatalf("changes = %v", changes)
						}
					}
					checkClaudeLedger(t, s)
				}
				check := func() {
					t.Helper()
					assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: tc.events, claudePendingTotal: 0,
						`SELECT count(*) FROM usage_events WHERE event_key='claude:s:m1'`: 1})
					if n := claudeEventCount(t, s, call.key(t)); n != 0 {
						t.Fatal("the call is counted beside its message")
					}
					if got := tableRows(t, s, `SELECT canonical_key FROM usage_correction_evidence WHERE kind='alias' AND record_family='claude-call'`); len(got) != 1 || !strings.Contains(got[0], "claude:s:m1") {
						t.Fatalf("the call leads to %v", got)
					}
					if n := identityCount(t, s, `SELECT count(*) FROM usage_claude_requests WHERE request_digest=? AND owner='assistant' AND event_key='claude:s:m1'`, claudeRequestDigest("r1")); n != 1 {
						t.Fatal("the message does not own its request")
					}
				}
				check()
				if imported < tc.events || imported > tc.events+1 {
					t.Fatalf("imported %d for %d events", imported, tc.events)
				}
				s = assertClaudeStable(t, s)
				check()
			})
		}
	}
}

// The transaction that changes a session refreshes it, although the event it
// replaces was counted from another path and on another day.
func TestClaudeCompactRefreshesTheSessionOfTheOtherPath(t *testing.T) {
	const days = `SELECT substr(first_at,1,10),substr(last_at,1,10) FROM usage_sessions WHERE client='claude' AND session_id='s'`
	late := claudeCall{session: "s", request: "r1", output: 5, at: "2026-12-21T00:00:01Z"}
	message := claudeLine{"s", "m1", "r1", 5, 1}
	t.Run("message last", func(t *testing.T) {
		s := identityService(t)
		writeSource(t, claudeRecordPath(s, "s"), late.String())
		scanFacts(t, s)
		if got := tableRows(t, s, days); len(got) != 1 || strings.Count(got[0], "2026-12-21") != 2 {
			t.Fatalf("session days = %v", got)
		}
		writeSource(t, claudeProjectPath(s, "s.jsonl"), message.String())
		if changes := scanFacts(t, s); changes["imported"] != 1 || changes["updated"] != 0 || changes["removed"] != 0 {
			t.Fatalf("takeover changes = %v", changes)
		}
		if got := tableRows(t, s, days); len(got) != 1 || strings.Count(got[0], "2026-12-20") != 2 {
			t.Fatalf("session days = %v", got)
		}
		assertClaudeStable(t, s)
	})
	t.Run("call last", func(t *testing.T) {
		s := identityService(t)
		writeSource(t, claudeProjectPath(s, "s.jsonl"), message.String())
		scanFacts(t, s)
		late := late
		late.request = "r2"
		writeSource(t, claudeRecordPath(s, "s"), late.String())
		scanFacts(t, s)
		if got := tableRows(t, s, days); len(got) != 1 || !strings.Contains(got[0], "2026-12-20") || !strings.Contains(got[0], "2026-12-21") {
			t.Fatalf("session days = %v", got)
		}
		assertClaudeStable(t, s)
	})
}

// A message that is still being written shows fewer tokens than the call. The
// counted amount stays until the message is complete, and no older copy of
// the message lowers it later.
func TestClaudeCompactKeepsTheCountUntilTheMessageIsComplete(t *testing.T) {
	call := claudeCall{session: "s", request: "r1", output: 20}
	counted := func(t *testing.T, s *Service, key string, pending int) {
		t.Helper()
		checkClaudeLedger(t, s)
		if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE event_key=? AND session_id='s' AND model='claude-opus-5-5' AND substr(event_at,1,10)='2026-12-20'
		  AND (input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens)=(10,20,3,2)`, key); n != 1 {
			t.Fatalf("events = %v", tableRows(t, s, claudeEventRows))
		}
		assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: 1, claudePendingTotal: pending})
	}
	for _, removed := range []bool{false, true} {
		t.Run(fmt.Sprintf("record removed=%t", removed), func(t *testing.T) {
			s := identityService(t)
			record, transcript := claudeRecordPath(s, "s"), claudeProjectPath(s, "s.jsonl")
			writeSource(t, record, call.String())
			scanFacts(t, s)
			if removed {
				if err := os.Remove(record); err != nil {
					t.Fatal(err)
				}
				scanFacts(t, s)
			}
			writeSource(t, transcript, claudeLine{"s", "m1", "r1", 10, 1}.String())
			if changes := scanFacts(t, s); changes["imported"]+changes["updated"] != 0 || changes["unsupported"] != 1 || changes["unsupported_usage"] != 1 {
				t.Fatalf("first publication = %v", changes)
			}
			counted(t, s, call.key(t), 1)
			s = assertClaudeStable(t, s)
			counted(t, s, call.key(t), 1)

			appendSource(t, transcript, claudeLine{"s", "m1", "r1", 20, 4}.String())
			if changes := scanFacts(t, s); changes["imported"] != 1 || changes["updated"] != 0 {
				t.Fatalf("takeover = %v", changes)
			}
			counted(t, s, "claude:s:m1", 0)
			s = assertClaudeStable(t, s)

			// The original leaves and an old copy appears.
			if err := os.Remove(transcript); err != nil {
				t.Fatal(err)
			}
			scanFacts(t, s)
			counted(t, s, "claude:s:m1", 0)
			copied := filepath.Join(s.Home, ".claude", "projects", "z", "s.jsonl")
			writeSource(t, copied, claudeLine{"s", "m1", "r1", 10, 1}.String())
			assertNoUsageChange(t, scanFacts(t, s))
			counted(t, s, "claude:s:m1", identityCount(t, s, claudePendingTotal))
			assertNoUsageChange(t, rebuildUsage(t, s))
			counted(t, s, "claude:s:m1", identityCount(t, s, claudePendingTotal))

			restored := restoreClaudeBackup(t, s)
			counted(t, restored, "claude:s:m1", 0)
			scanFacts(t, restored)
			rebuildUsage(t, restored)
			counted(t, restored, "claude:s:m1", identityCount(t, restored, claudePendingTotal))
		})
	}
}

// restoreClaudeBackup restores a portable backup of s beside its sources.
func restoreClaudeBackup(t *testing.T, s *Service) *Service {
	t.Helper()
	root := t.TempDir()
	machine := func(context.Context) (string, error) { return "compact-fixture", nil }
	archive, state := filepath.Join(root, "compact.adb"), filepath.Join(root, "state")
	from := filepath.Join(filepath.Dir(s.Home), "state")
	b := backup.Service{Core: s.Store, StateRoot: from, Vault: credentialvault.New(from, machine), Version: "fixture"}
	const passphrase = "fixture passphrase"
	if _, err := b.Create(t.Context(), archive, passphrase, false); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Restore(t.Context(), archive, state, passphrase, machine); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return New(db, s.Home)
}

// A restored backup has the same events, facts and associations, and reading
// the sources again adds nothing.
func TestClaudeCompactSurvivesABackup(t *testing.T) {
	s := identityService(t)
	writeSource(t, claudeRecordPath(s, "s"), claudeCall{session: "s", request: "r1", output: 5}.String(),
		claudeCall{session: "s", request: "r2", output: 6}.String(), claudeCall{session: "s", request: "r3", output: 7}.String())
	scanFacts(t, s)
	// r1 is taken over, r2 disputed and r3 leaves its file.
	writeSource(t, claudeProjectPath(s, "s.jsonl"), claudeLine{"s", "m1", "r1", 5, 1}.String(), claudeLine{"s", "m2", "r2", 1, 2}.String())
	scanFacts(t, s)
	writeSource(t, claudeRecordPath(s, "s"), claudeCall{session: "s", request: "r1", output: 5}.String(), claudeCall{session: "s", request: "r2", output: 6}.String())
	scanFacts(t, s)
	s = assertClaudeStable(t, s)
	assertCounts(t, s, map[string]int{claudeUsageTotal: 45 + 18, claudePendingTotal: 1})
	restored := restoreClaudeBackup(t, s)
	checkClaudeLedger(t, restored)
	evidence := `SELECT kind,evidence_key,canonical_key,record_family FROM usage_correction_evidence WHERE kind<>'pending' ORDER BY 1,2`
	for _, query := range []string{claudeEventRows, evidence, claudeRequestRows, "SELECT * FROM usage_request_facts ORDER BY 1"} {
		if got, want := tableRows(t, restored, query), tableRows(t, s, query); !reflect.DeepEqual(got, want) {
			t.Fatalf("restored %s:\n%v\nwant\n%v", query, got, want)
		}
	}
	scanFacts(t, restored)
	rebuildUsage(t, restored)
	checkClaudeLedger(t, restored)
	assertCounts(t, restored, map[string]int{claudeUsageTotal: 45 + 18, claudePendingTotal: 1, `SELECT count(*) FROM usage_events`: 3})
}

// Reading the same bytes with a newer parser corrects a call once. Without
// that proof a different reading changes nothing.
func TestClaudeCompactCorrectsAProvenParserErrorOnce(t *testing.T) {
	call := claudeCall{session: "s", request: "r1", output: 20}
	for name, tc := range map[string]struct {
		change func(t *testing.T, s *Service, record string)
		output int
	}{
		"same bytes, newer parser": {func(t *testing.T, s *Service, record string) {
			identityExec(t, s, `UPDATE usage_source_files SET parser_version=0 WHERE path=?`, record)
		}, 20},
		"grown file, newer parser": {func(t *testing.T, s *Service, record string) {
			identityExec(t, s, `UPDATE usage_source_files SET parser_version=0 WHERE path=?`, record)
			appendSource(t, record, `{"type":"system"}`)
		}, 20},
		"same parser": {func(t *testing.T, s *Service, record string) { appendSource(t, record, `{"type":"system"}`) }, 99},
		"rewritten file, newer parser": {func(t *testing.T, s *Service, record string) {
			identityExec(t, s, `UPDATE usage_source_files SET parser_version=0 WHERE path=?`, record)
			writeSource(t, record, call.String(), `{"type":"system"}`)
			appended, err := os.ReadFile(record)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(record, []byte(strings.Replace(string(appended), "2.1.340", "2.1.341", 1)), 0o600); err != nil {
				t.Fatal(err)
			}
		}, 99},
	} {
		t.Run(name, func(t *testing.T) {
			s := identityService(t)
			record := claudeRecordPath(s, "s")
			writeSource(t, record, call.String())
			scanFacts(t, s)
			identityExec(t, s, `UPDATE usage_events SET input_tokens=19, output_tokens=99, cache_read_tokens=8,
			  cache_creation_tokens=4, model='old-model', event_at='2026-12-19T13:00:00Z'`)
			var checkpoint string
			var end, offset int64
			if err := s.Store.DB.QueryRow(`SELECT prefix_hash,cursor,(SELECT source_offset FROM usage_events) FROM usage_source_files WHERE path=?`, record).
				Scan(&checkpoint, &end, &offset); err != nil {
				t.Fatal(err)
			}
			_, prefix, _ := ingest.UnpackPrefix(checkpoint)
			digest, _, _ := strings.Cut(prefix, ".")
			old := store.UsageEvidenceVector{Session: "s", Model: "old-model", EventAt: "2026-12-19T13:00:00Z", Input: 19, Output: 99, Read: 8, Creation: 4}
			next := store.UsageEvidenceVector{Session: "s", Model: "claude-opus-5-5", EventAt: "2026-12-20T13:00:00Z", Input: 10, Output: 20, Read: 3, Creation: 2}
			assertVector := func(s *Service, want store.UsageEvidenceVector) {
				t.Helper()
				var got store.UsageEvidenceVector
				err := s.Store.DB.QueryRow(`SELECT session_id,`+claudeVectorColumns+` FROM usage_events e WHERE event_key=?`, call.key(t)).
					Scan(append([]any{&got.Session}, claudeVectorTargets(&got)...)...)
				if err != nil || got != want {
					t.Fatalf("usage = %+v, %v; want %+v", got, err, want)
				}
			}
			assertVector(s, old)
			tc.change(t, s, record)
			changes := scanFacts(t, s)
			corrected := 0
			if tc.output == 20 {
				corrected = 1
			}
			if changes["updated"] != corrected || changes["imported"] != 0 {
				t.Fatalf("changes = %v", changes)
			}
			assertCounts(t, s, map[string]int{`SELECT sum(output_tokens) FROM usage_events`: tc.output, claudePendingTotal: 1 - corrected})
			want := old
			var proofs []claudeCallCorrection
			if corrected == 1 {
				want = next
				proofs = []claudeCallCorrection{{
					EventKey: call.key(t), PrefixDigest: digest, PrefixEnd: end, SourceOffset: offset, FromRevision: 0, ToRevision: 1,
					Before: old, After: next, Delta: map[string]int64{"input_tokens": -9, "output_tokens": -79, "cache_read_tokens": -5,
						"cache_creation_tokens": -2, "cached_input_tokens": 0, "cache_write_tokens": 0, "cache_write_5m_tokens": 0, "cache_write_1h_tokens": 0},
				}}
			}
			assertProofs := func(s *Service) {
				t.Helper()
				var raw string
				if err := s.Store.DB.QueryRow(`SELECT corrections_json FROM usage_claude_requests WHERE session_id='s' AND request_digest=?`,
					claudeRequestDigest("r1")).Scan(&raw); err != nil {
					t.Fatal(err)
				}
				var got []claudeCallCorrection
				if err := json.Unmarshal([]byte(raw), &got); err != nil || len(got) != len(proofs) ||
					len(got) > 0 && !reflect.DeepEqual(got, proofs) {
					t.Fatalf("corrections = %s, %v; want %+v", raw, err, proofs)
				}
			}
			assertVector(s, want)
			assertProofs(s)
			s = assertClaudeStable(t, s)
			assertVector(s, want)
			assertProofs(s)
			if n := identityCount(t, s, `SELECT parser_version FROM usage_source_files WHERE path=?`, record); n != 1 {
				t.Fatalf("record revision = %d", n)
			}
		})
	}
}

func TestClaudeCompactCorrectionRollsBackWithItsEvidence(t *testing.T) {
	s := identityService(t)
	record := claudeRecordPath(s, "s")
	writeSource(t, record, claudeCall{session: "s", request: "r1", output: 20}.String())
	scanFacts(t, s)
	identityExec(t, s, `UPDATE usage_events SET output_tokens=99; UPDATE usage_source_files SET parser_version=0;
	  CREATE TRIGGER reject_correction BEFORE UPDATE OF corrections_json ON usage_claude_requests
	  BEGIN SELECT RAISE(ABORT,'correction evidence failed'); END`)
	if _, err := s.Scan(t.Context()); err == nil || !strings.Contains(err.Error(), "correction evidence failed") {
		t.Fatalf("scan error = %v", err)
	}
	correctionCount := `SELECT json_array_length(corrections_json) FROM usage_claude_requests`
	assertCounts(t, s, map[string]int{`SELECT output_tokens FROM usage_events`: 99,
		`SELECT parser_version FROM usage_source_files`: 0, correctionCount: 0})
	identityExec(t, s, `DROP TRIGGER reject_correction`)
	if changes := scanFacts(t, s); changes["updated"] != 1 {
		t.Fatalf("retry = %v", changes)
	}
	assertCounts(t, s, map[string]int{`SELECT output_tokens FROM usage_events`: 20,
		`SELECT parser_version FROM usage_source_files`: 1, correctionCount: 1})
}

// acceptClaudeRound scans with a coverage inventory and returns its state.
func acceptClaudeRound(t *testing.T, s *Service) string {
	t.Helper()
	inventory, err := s.Inventory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var sources []store.InventorySource
	for _, entry := range inventory.Entries {
		sources = append(sources, store.InventorySource{Path: entry.Path, Identity: entry.Identity, End: entry.Size})
	}
	id := fmt.Sprint("round-", identityCount(t, s, `SELECT count(*) FROM inventory_runs`), "-", time.Now().UnixNano())
	epoch := int64(identityCount(t, s, `SELECT epoch FROM derived_snapshot_generation`))
	if err := s.Store.AcceptInventory(t.Context(), id, epoch, sources, s.now()); err != nil {
		t.Fatal(err)
	}
	s.CoverageInventoryID = id
	defer func() { s.CoverageInventoryID = "" }()
	if _, err := s.ScanInventory(t.Context(), inventory); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.FinishInventory(t.Context(), id, "complete"); err != nil {
		if !errors.Is(err, store.ErrCoverageIncomplete) {
			t.Fatal(err)
		}
		if err := s.Store.FinishInventory(t.Context(), id, "partial"); err != nil {
			t.Fatal(err)
		}
	}
	coverage, err := s.Store.ReadSourceCoverage(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return coverage.State
}

// A message without a request may be the counted call. The first of the two
// stays alone until the request is known. Everything else is counted.
func TestClaudeCompactHoldsAnUnnumberedOverlap(t *testing.T) {
	call, bare := claudeCall{session: "s", request: "r1", output: 5}, claudeLine{"s", "m1", "", 4, 1}
	unrelated := []string{claudeLine{"s", "m8", "r8", 5, 5}.String(), claudeLine{"s", "m9", "r9", 1, 6}.String()}
	differentPrompt := claudeCall{session: "s", request: "r7", output: 5}.prompt(11)
	for _, callFirst := range []bool{true, false} {
		for request, events := range map[string]int{"": 4, "r1": 4, "r2": 5} {
			t.Run(fmt.Sprintf("call first=%t, request %q", callFirst, request), func(t *testing.T) {
				s := identityService(t)
				record, transcript := claudeRecordPath(s, "s"), claudeProjectPath(s, "s.jsonl")
				held := "claude:s:m1"
				if callFirst {
					writeSource(t, record, call.String(), differentPrompt)
					scanFacts(t, s)
					writeSource(t, transcript, append([]string{bare.String()}, unrelated...)...)
				} else {
					held = call.key(t)
					writeSource(t, transcript, append([]string{bare.String()}, unrelated...)...)
					scanFacts(t, s)
					writeSource(t, record, call.String(), differentPrompt)
				}
				inventory, err := s.Inventory(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				changes, err := s.ScanInventory(t.Context(), inventory)
				waiting, counted := 2, 3 // Different prompt values still lack independent identity.
				if callFirst {
					waiting, counted = 1, 4
				}
				if err != nil || changes["unsupported"] != waiting || changes["unsupported_usage"] != waiting {
					t.Fatalf("changes = %v, %v", changes, err)
				}
				checkClaudeLedger(t, s)
				assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: counted, claudePendingTotal: waiting})
				if claudeEventCount(t, s, held) != 0 {
					t.Fatal("both sides of an open overlap are counted")
				}
				if state := acceptClaudeRound(t, s); state != "partial" {
					t.Fatalf("coverage = %s", state)
				}
				s = assertClaudeStable(t, s)
				if changes := rebuildUsage(t, s); changes["unsupported"] != 0 {
					t.Fatalf("the open overlap was reported again: %v", changes)
				}
				if request == "" {
					return
				}
				// The end of the message brings its request.
				const replacements = "SELECT replaced FROM usage_source_files WHERE path=?"
				before := identityCount(t, s, replacements, record)
				appendSource(t, transcript, claudeLine{"s", "m1", request, 5, 7}.String())
				scanFacts(t, s)
				if after := identityCount(t, s, replacements, record); after != before {
					t.Fatalf("targeted decision changed the companion's replacements from %d to %d", before, after)
				}
				assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: events, claudePendingTotal: 0,
					claudeUsageTotal: 20*(events-1) + 21 - 4})
				if state := acceptClaudeRound(t, s); state != "complete" {
					t.Fatalf("coverage = %s", state)
				}
				assertClaudeStable(t, s)
			})
		}
	}
}

func withClaudeCacheSplit(line string) string {
	return strings.Replace(line, `"cache_creation_input_tokens":2`,
		`"cache_creation_input_tokens":2,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":2}`, 1)
}

// The two formats may not supply the same optional usage fields. The call
// and message can be joined only after their identity and split agree.
func TestClaudeCompactHoldsIncomparableCacheSplit(t *testing.T) {
	for _, callFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("call first=%t", callFirst), func(t *testing.T) {
			s := identityService(t)
			call, bare := claudeCall{session: "s", request: "r1", output: 20}, claudeLine{"s", "m1", "", 20, 1}
			record, transcript := claudeRecordPath(s, "s"), claudeProjectPath(s, "s.jsonl")
			first, second := transcript, record
			firstLine, secondLine := bare.String(), withClaudeCacheSplit(call.String())
			held := "claude:s:m1"
			if callFirst {
				first, second, firstLine, secondLine = second, first, secondLine, firstLine
				held = call.key(t)
			}
			writeSource(t, first, firstLine)
			scanFacts(t, s)
			writeSource(t, second, secondLine)
			assertHeld := func(s *Service) {
				t.Helper()
				assertCounts(t, s, map[string]int{claudeUsageTotal: 35, claudePendingTotal: 1,
					claudeEventRowsCount: 1})
				if claudeEventCount(t, s, held) != 1 {
					t.Fatal("the original holder no longer counts")
				}
			}
			if state := acceptClaudeRound(t, s); state != "partial" {
				t.Fatalf("cache split made the records independent: coverage=%s", state)
			}
			assertHeld(s)
			s = assertClaudeStable(t, s)
			bare.request, bare.second = "r1", 2
			appendSource(t, transcript, bare.String())
			if state := acceptClaudeRound(t, s); state != "partial" {
				t.Fatalf("the request number alone made the splits comparable: coverage=%s", state)
			}
			assertHeld(s)
			s = assertClaudeStable(t, s)
			bare.second = 3
			appendSource(t, transcript, withClaudeCacheSplit(bare.String()))
			state := acceptClaudeRound(t, s)
			if callFirst && state != "complete" {
				t.Fatalf("a complete message did not take over in the same round: coverage=%s", state)
			}
			if !callFirst && state != "complete" && acceptClaudeRound(t, s) != "complete" {
				t.Fatalf("the targeted sidecar reread did not resolve the split: events=%v facts=%v pending=%v coverage=%v",
					tableRows(t, s, `SELECT event_key,event_at,cache_write_5m_tokens,cache_write_1h_tokens FROM usage_events`),
					storedFacts(t, s), tableRows(t, s, `SELECT candidate_key,source_evidence,candidate_json FROM usage_correction_evidence WHERE kind='pending'`),
					tableRows(t, s, `SELECT inventory_id,state,committed_end,captured_end FROM source_domain_checkpoints ORDER BY inventory_id`))
			}
			assertCounts(t, s, map[string]int{claudeUsageTotal: 35, claudePendingTotal: 0, claudeEventRowsCount: 1,
				`SELECT cache_write_1h_tokens FROM usage_events WHERE event_key='claude:s:m1'`:                      2,
				`SELECT count(*) FROM usage_correction_evidence WHERE kind='alias' AND canonical_key='claude:s:m1'`: 1})
			assertClaudeStable(t, s)
		})
	}
}

func TestClaudeCompactDoesNotEquateMissingAndZeroSplit(t *testing.T) {
	s := identityService(t)
	call := claudeCall{session: "s", request: "r1", output: 20}
	record := strings.Replace(withClaudeCacheSplit(call.String()), `"cache_creation_input_tokens":2`, `"cache_creation_input_tokens":0`, 1)
	record = strings.Replace(record, `"ephemeral_1h_input_tokens":2`, `"ephemeral_1h_input_tokens":0`, 1)
	writeSource(t, claudeRecordPath(s, "s"), record)
	scanFacts(t, s)

	transcript := claudeProjectPath(s, "s.jsonl")
	message := claudeLine{"s", "m1", "r1", 20, 1}
	writeSource(t, transcript, strings.Replace(message.String(), `"cache_creation_input_tokens":2`, `"cache_creation_input_tokens":0`, 1))
	if state := acceptClaudeRound(t, s); state != "partial" {
		t.Fatalf("missing and explicit-zero splits were treated as equal: %s", state)
	}
	assertCounts(t, s, map[string]int{claudeUsageTotal: 33, claudePendingTotal: 1, claudeEventRowsCount: 1})
	if claudeEventCount(t, s, call.key(t)) != 1 {
		t.Fatal("the call was replaced by an assistant with an unknown split")
	}
	assertClaudeStable(t, s)
}

const claudeEventRowsCount = `SELECT count(*) FROM usage_events`

func TestClaudeCompactRebuildCountsCheckpointedSourceOnce(t *testing.T) {
	s := identityService(t)
	record := claudeRecordPath(s, "s")
	call := claudeCall{session: "s", request: "r1", output: 20}
	writeSource(t, record, call.String())
	if changes := rebuildUsage(t, s); changes["replaced"] != 0 || changes["imported"] != 1 {
		t.Fatalf("first rebuild = %v", changes)
	}
	check := func(changes map[string]int, replaced, resets int) {
		t.Helper()
		assertNoUsageChange(t, changes)
		if changes["files"] != 1 || changes["replaced"] != replaced || changes["source_resets"] != resets || changes["removed"] != 0 {
			t.Fatalf("changes = %v, want replaced=%d, source_resets=%d", changes, replaced, resets)
		}
	}
	check(scanFacts(t, s), 0, 0)
	check(rebuildUsage(t, s), 1, 0)
	appendSource(t, record, `{"type":"system"}`)
	check(scanFacts(t, s), 0, 0)

	// A changed prefix, a revision upgrade and a rebuild name one source.
	identityExec(t, s, `UPDATE usage_source_files SET parser_version=0 WHERE path=?`, record)
	writeSource(t, record, strings.Replace(call.String(), "2.1.340", "2.1.341", 1))
	check(rebuildUsage(t, s), 1, 1)
	assertCounts(t, s, map[string]int{claudeUsageTotal: 35, claudeEventRowsCount: 1})
}

// A held call asks for another round until it was decided, and a watch that
// sees no changed file still makes that round.
func TestClaudeCompactUpgradeSettlesBeforeWatchFingerprint(t *testing.T) {
	s := identityService(t)
	record, transcript := claudeRecordPath(s, "s"), claudeProjectPath(s, "s.jsonl")
	writeSource(t, transcript, claudeLine{"s", "m1", "", 5, 1}.String())
	scanFacts(t, s)
	writeSource(t, record, claudeCall{session: "s", request: "r1", output: 5}.String())
	settled := func() bool {
		t.Helper()
		fingerprint, err := s.InventoryFingerprint()
		if err != nil {
			t.Fatal(err)
		}
		return identityCount(t, s, `SELECT count(*) FROM settings WHERE key='watch.fingerprint.usage' AND value=?`, fingerprint) == 1
	}
	scanFacts(t, s)
	if !settled() {
		t.Fatal("an open overlap keeps the watch busy")
	}
	appendSource(t, transcript, claudeLine{"s", "m1", "r2", 5, 2}.String())
	reads := countBodyReads(s)
	scanFacts(t, s)
	if paths := reads.take(); countPath(paths, record) != 1 || countPath(paths, transcript) != 1 || !settled() {
		t.Fatalf("the deciding round read %v", paths)
	}
	scanFacts(t, s)
	if paths := reads.take(); len(paths) != 0 {
		t.Fatalf("the settled successor round read %v", paths)
	}
	assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: 2, claudePendingTotal: 0})
	assertClaudeStable(t, s)
}

// The record file is read in full at every change and merged by key. What it
// no longer has stays counted.
func TestClaudeCompactRecordChangesNeverWithdraw(t *testing.T) {
	calls := []claudeCall{{session: "s", request: "r1", output: 5}, {session: "s", request: "r2", output: 6}, {session: "s", request: "r3", output: 7}}
	detached := func(record string) string {
		return sourceid.Detached(sourceid.PathKey(sourceid.Claude, sourceid.Sidecar, record)).Stored
	}
	const untouched = `SELECT 'tool',activity_key,status FROM usage_tool_calls UNION ALL SELECT 'signal',turn_index,state FROM usage_work_signals ORDER BY 1,2`
	for name, tc := range map[string]struct {
		change   func(t *testing.T, record string)
		detached int
		resets   int
	}{
		"append": {func(t *testing.T, record string) { appendSource(t, record, `{"type":"system"}`) }, 0, 0},
		"removed file": {func(t *testing.T, record string) {
			if err := os.Remove(record); err != nil {
				t.Fatal(err)
			}
		}, 0, 0}, // A missing source keeps its events under its path.
		"cut end":      {func(t *testing.T, record string) { writeSource(t, record, calls[0].String()) }, 2, 1},
		"removed line": {func(t *testing.T, record string) { writeSource(t, record, calls[0].String(), calls[2].String()) }, 1, 1},
		"rewritten": {func(t *testing.T, record string) {
			writeSource(t, record, calls[2].String(), calls[1].String(), `{"type":"system"}`)
		}, 1, 1},
	} {
		t.Run(name, func(t *testing.T) {
			s := identityService(t)
			record := claudeRecordPath(s, "s")
			writeSource(t, claudeProjectPath(s, "s.jsonl"),
				`{"type":"user","sessionId":"s","timestamp":"2026-12-20T12:00:00Z","message":{"role":"user","content":"fix the failing test"}}`,
				`{"type":"assistant","requestId":"q","sessionId":"s","timestamp":"2026-12-20T12:00:01Z","message":{"id":"t","role":"assistant","model":"claude-opus-5-5","content":[{"type":"tool_use","id":"tool-1","name":"Read","input":{"file_path":"/synthetic/a.go"}}],"usage":{"input_tokens":1,"output_tokens":1,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}}`)
			scanFacts(t, s)
			activity := tableRows(t, s, untouched)
			if len(activity) < 2 {
				t.Fatalf("fixture activity = %v", activity)
			}
			writeSource(t, record, calls[0].String(), calls[1].String())
			if changes := scanFacts(t, s); changes["imported"] != 2 {
				t.Fatalf("first read = %v", changes)
			}
			appendSource(t, record, calls[2].String())
			if changes := scanFacts(t, s); changes["imported"] != 1 || changes["updated"]+changes["replaced"]+changes["source_resets"] != 0 {
				t.Fatalf("append = %v", changes)
			}
			want := tableRows(t, s, claudeEventRows)
			facts := storedFacts(t, s)
			tc.change(t, record)
			changes := scanFacts(t, s)
			if changes["imported"]+changes["updated"]+changes["removed"]+changes["unsupported"] != 0 || changes["source_resets"] != tc.resets || changes["replaced"] != tc.resets {
				t.Fatalf("changes = %v", changes)
			}
			verify := func(gone int) {
				t.Helper()
				checkClaudeLedger(t, s)
				if got := tableRows(t, s, claudeEventRows); !reflect.DeepEqual(got, want) {
					t.Fatalf("events:\n%v\nwant\n%v", got, want)
				}
				if got := storedFacts(t, s); !reflect.DeepEqual(got, facts) {
					t.Fatalf("facts = %v, want %v", got, facts)
				}
				if got := tableRows(t, s, untouched); !reflect.DeepEqual(got, activity) {
					t.Fatalf("activity = %v, want %v", got, activity)
				}
				if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE source_path=?`, detached(record)); n != gone {
					t.Fatalf("%d detached calls, want %d", n, gone)
				}
				assertCounts(t, s, map[string]int{claudePendingTotal: 0})
			}
			verify(tc.detached)
			for range 2 {
				s = assertClaudeStable(t, s)
				verify(tc.detached)
			}
			// The whole file returns.
			writeSource(t, record, calls[0].String(), calls[1].String(), calls[2].String())
			assertNoUsageChange(t, scanFacts(t, s))
			verify(0)
			tx, err := s.Store.DB.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(ingest.MarkReplay(t.Context(), tx, sourceid.PathKey(sourceid.Claude, sourceid.Sidecar, record), ingest.DomainUsage, ingest.ReasonEvidence), tx.Commit()); err != nil {
				t.Fatal(err)
			}
			reads := countBodyReads(s)
			assertNoUsageChange(t, scanFacts(t, s))
			if paths := reads.take(); countPath(paths, record) != 1 || len(paths) != 1 {
				t.Fatalf("a requested replay read %v", paths)
			}
			verify(0)
			assertNoUsageChange(t, scanFacts(t, s))
			if n := identityCount(t, s, `SELECT count(*) FROM usage_replay_pending`); n != 0 {
				t.Fatal("the replay is still due")
			}
		})
	}
}

// A different return of a counted request changes nothing. Whether the file
// or a copy of it has it, the dispute is kept and reported once.
func TestClaudeCompactHoldsADisagreeingReturn(t *testing.T) {
	first, other := claudeCall{session: "s", request: "r1", output: 5}, claudeCall{session: "s", request: "r1", output: 8}
	for name, change := range map[string]func(t *testing.T, s *Service, record string){
		"another return": func(t *testing.T, s *Service, record string) { appendSource(t, record, other.String()) },
		"rewritten":      func(t *testing.T, s *Service, record string) { writeSource(t, record, other.String()) },
		"a copy": func(t *testing.T, s *Service, record string) {
			writeSource(t, strings.Replace(record, "projects/p", "projects/z", 1), other.String())
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := identityService(t)
			record := claudeRecordPath(s, "s")
			writeSource(t, record, first.String())
			scanFacts(t, s)
			change(t, s, record)
			if changes := scanFacts(t, s); changes["imported"]+changes["updated"] != 0 || changes["unsupported"] != 1 || changes["unsupported_usage"] != 1 {
				t.Fatalf("changes = %v", changes)
			}
			assertCounts(t, s, map[string]int{claudeUsageTotal: 20, claudePendingTotal: 1})
			s = assertClaudeStable(t, s)
			assertCounts(t, s, map[string]int{claudeUsageTotal: 20, claudePendingTotal: 1})
			writeSource(t, record, first.String())
			if name == "a copy" {
				writeSource(t, strings.Replace(record, "projects/p", "projects/z", 1), first.String())
			}
			scanFacts(t, s)
			assertCounts(t, s, map[string]int{claudeUsageTotal: 20, claudePendingTotal: 0})
			assertClaudeStable(t, s)
		})
	}
	t.Run("never counted", func(t *testing.T) {
		s := identityService(t)
		writeSource(t, claudeRecordPath(s, "s"), first.String(), other.String(), claudeCall{session: "s", request: "r2", output: 1}.String())
		if changes := scanFacts(t, s); changes["imported"] != 1 || changes["unsupported"] != 1 {
			t.Fatalf("changes = %v", changes)
		}
		assertCounts(t, s, map[string]int{claudeUsageTotal: 16, claudePendingTotal: 0})
		assertClaudeStable(t, s)
	})
}

// The record reports what it did not count once for each record.
func TestClaudeCompactReportsWhatItDoesNotCount(t *testing.T) {
	s := identityService(t)
	record := claudeRecordPath(s, "s")
	unproven := strings.Replace(claudeCall{session: "s", request: "r2", output: 3}.String(), `"isAnswered":true`, `"isAnswered":false`, 1)
	writeSource(t, record, claudeCall{session: "s", request: "r1", output: 5}.String(), unproven, `{"type":"system"}`)
	changes := scanFacts(t, s)
	if changes["imported"] != 1 || changes["unsupported"] != 1 || changes["unsupported_usage"] != 1 || changes["ignored_non_usage"] != 1 || changes["malformed"] != 0 {
		t.Fatalf("first read = %v", changes)
	}
	appendSource(t, record, "{", strings.ReplaceAll(unproven, "r2", "r3"))
	changes = scanFacts(t, s)
	if changes["imported"] != 0 || changes["unsupported"] != 1 || changes["ignored_non_usage"] != 0 || changes["malformed"] != 1 {
		t.Fatalf("append = %v", changes)
	}
	assertClaudeStable(t, s)
}

// The transaction that takes a call over verifies both events again. Nothing
// is deleted when either is not what the decision was based on.
func TestClaudeCompactTakeoverVerifiesTheHolder(t *testing.T) {
	call := claudeCall{session: "s", request: "r1", output: 5}
	for name, change := range map[string]string{
		"unchanged":     ``,
		"other output":  `UPDATE usage_events SET output_tokens=6 WHERE event_key GLOB 'claude-call:*'`,
		"other cache":   `UPDATE usage_events SET cache_write_1h_tokens=1 WHERE event_key GLOB 'claude-call:*'`,
		"unknown split": `UPDATE usage_request_facts SET facts_json=json_set(facts_json,'$.cache_write_5m_tokens',0) WHERE event_key GLOB 'claude-call:*'`,
		"other model":   `UPDATE usage_events SET model='m' WHERE event_key GLOB 'claude-call:*'`,
		"other session": `UPDATE usage_events SET session_id='t' WHERE event_key GLOB 'claude-call:*'`,
		"no message":    `DELETE FROM usage_events WHERE event_key='claude:s:m1'`,
	} {
		t.Run(name, func(t *testing.T) {
			s := identityService(t)
			writeSource(t, claudeRecordPath(s, "s"), call.String())
			scanFacts(t, s)
			identityExec(t, s, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,source_path,source_offset)
			  VALUES('claude:s:m1','claude','s','m1','2026-12-20T12:00:30Z','claude-opus-5-5',10,5,3,2,'/s',1)`)
			identityExec(t, s, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at) VALUES(7,'claude','relay','1','2026-12-20T00:00:00Z')`)
			identityExec(t, s, `INSERT INTO usage_run_bindings VALUES(?,7)`, call.key(t))
			if change != "" {
				identityExec(t, s, change)
			}
			before := tableRows(t, s, claudeEventRows)
			tx, err := s.Store.DB.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			err = takeOverClaudeCall(t.Context(), tx, Event{Key: "claude:s:m1", SessionID: "s"}, call.key(t))
			if name == "unchanged" {
				if err := errors.Join(err, tx.Commit()); err != nil {
					t.Fatal(err)
				}
				// The message keeps the provider the call was routed to.
				assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: 1,
					`SELECT run_id FROM usage_run_bindings WHERE event_key='claude:s:m1'`: 7, `SELECT count(*) FROM usage_run_bindings`: 1})
				return
			}
			if !errors.Is(err, store.ErrUsageEvidenceChanged) {
				t.Fatalf("takeover = %v", err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			if got := tableRows(t, s, claudeEventRows); !reflect.DeepEqual(got, before) {
				t.Fatalf("events:\n%v\nwant\n%v", got, before)
			}
		})
	}
}

// A takeover that fails at any step leaves the call and everything about it as
// it was. The next scan makes it.
func TestClaudeCompactFailedTakeoverKeepsTheCall(t *testing.T) {
	for name, trigger := range map[string]string{
		"alias":      `BEFORE INSERT ON usage_correction_evidence`,
		"request":    `BEFORE UPDATE ON usage_claude_requests`,
		"deletion":   `BEFORE DELETE ON usage_events`,
		"session":    `BEFORE INSERT ON usage_sessions`,
		"checkpoint": `BEFORE INSERT ON usage_source_files`,
		"binding":    `BEFORE INSERT ON usage_run_bindings`,
		"coverage":   `BEFORE UPDATE ON source_domain_checkpoints`,
	} {
		t.Run(name, func(t *testing.T) {
			s := identityService(t)
			call := claudeCall{session: "s", request: "r1", output: 5}
			writeSource(t, claudeRecordPath(s, "s"), call.String())
			scanFacts(t, s)
			identityExec(t, s, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at) VALUES(7,'claude','relay','1','2026-12-20T00:00:00Z')`)
			identityExec(t, s, `INSERT INTO usage_run_bindings VALUES(?,7)`, call.key(t))
			transcript := claudeProjectPath(s, "s.jsonl")
			writeSource(t, transcript, claudeLine{"s", "m1", "r1", 5, 1}.String())
			inventory, err := s.Inventory(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			var sources []store.InventorySource
			var changed, unchanged InventoryEntry
			for _, entry := range inventory.Entries {
				sources = append(sources, store.InventorySource{Path: entry.Path, Identity: entry.Identity, End: entry.Size})
				if entry.Path == transcript {
					changed = entry
				} else {
					unchanged = entry
				}
			}
			epoch := int64(identityCount(t, s, `SELECT epoch FROM derived_snapshot_generation`))
			if err := s.Store.AcceptInventory(t.Context(), "takeover", epoch, sources, s.now()); err != nil {
				t.Fatal(err)
			}
			s.CoverageInventoryID = "takeover"
			if err := s.commitUnchangedSourceCoverage(t.Context(), unchanged); err != nil {
				t.Fatal(err)
			}
			state := func() (rows [][]string) {
				for _, table := range []string{"usage_events", "usage_request_facts", "usage_claude_requests", "usage_correction_evidence", "usage_sessions", "usage_source_files", "usage_run_bindings", "source_domain_checkpoints"} {
					rows = append(rows, tableRows(t, s, "SELECT * FROM "+table+" ORDER BY 1,2"))
				}
				return rows
			}
			before := state()
			identityExec(t, s, `CREATE TRIGGER fail_takeover `+trigger+` BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`)
			// Publish only the changed transcript so a coverage failure is
			// injected after the attempted takeover.
			if _, err := s.scanFileMode(t.Context(), changed, false); err == nil || !strings.Contains(err.Error(), "synthetic failure") {
				t.Fatalf("scan = %v", err)
			}
			if after := state(); !reflect.DeepEqual(after, before) {
				t.Fatalf("a failed takeover changed the store:\n%v\nwant\n%v", after, before)
			}
			identityExec(t, s, `DROP TRIGGER fail_takeover`)
			s.CoverageInventoryID = ""
			if changes := scanFacts(t, s); changes["imported"] != 1 {
				t.Fatalf("retry = %v", changes)
			}
			assertCounts(t, s, map[string]int{claudeUsageTotal: 20, `SELECT count(*) FROM usage_events WHERE event_key='claude:s:m1'`: 1, `SELECT count(*) FROM usage_events`: 1})
			assertClaudeStable(t, s)
		})
	}
}

// Two processes publish the two records of a request at the same time.
func TestClaudeCompactConcurrentArrivalCountsOnce(t *testing.T) {
	message, call := claudeLine{"s", "m1", "r1", 5, 1}, claudeCall{session: "s", request: "r1", output: 5}
	check := func(t *testing.T, s *Service) {
		t.Helper()
		scanFacts(t, s)
		assertCounts(t, s, map[string]int{claudeUsageTotal: 20, claudePendingTotal: 0,
			`SELECT count(*) FROM usage_events WHERE event_key='claude:s:m1'`: 1, `SELECT count(*) FROM usage_events`: 1})
		assertClaudeStable(t, s)
	}
	for _, recordFirst := range []bool{true, false} {
		// One process has read a source when the other publishes the second.
		t.Run(fmt.Sprintf("record read first=%t", recordFirst), func(t *testing.T) {
			root := t.TempDir()
			s, other := openIdentityService(t, root), openIdentityService(t, root)
			read, published := claudeRecordPath(s, "s"), claudeProjectPath(s, "s.jsonl")
			writeSource(t, read, call.String())
			if !recordFirst {
				read, published = published, read
				writeSource(t, read, message.String())
				if err := os.Remove(published); err != nil {
					t.Fatal(err)
				}
			}
			var once sync.Once
			s.Open = func(path string) (SourceFile, error) {
				file, err := os.Open(path)
				once.Do(func() {
					if recordFirst {
						writeSource(t, published, message.String())
					} else {
						writeSource(t, published, call.String())
					}
					if _, err := other.Scan(context.Background()); err != nil {
						t.Error(err)
					}
				})
				return file, err
			}
			if _, err := s.Scan(t.Context()); err != nil && !ingest.IsSourceReadError(err) {
				t.Fatal(err)
			}
			s.Open = nil
			check(t, s)
		})
	}
	t.Run("many", func(t *testing.T) {
		root := t.TempDir()
		s := openIdentityService(t, root)
		var services []*Service
		for range 3 {
			services = append(services, openIdentityService(t, root))
		}
		writeSource(t, claudeProjectPath(s, "s.jsonl"), message.String())
		writeSource(t, claudeRecordPath(s, "s"), call.String())
		var group sync.WaitGroup
		for _, service := range services {
			group.Go(func() {
				// A round that lost a race reports it. Its sources stay due.
				_, _ = service.Scan(context.Background())
			})
		}
		group.Wait()
		check(t, s)
	})
}

// The key of a call is one encoding of session and request in every place.
func TestClaudeCompactKeysKeepSessionsAndClientsApart(t *testing.T) {
	s := identityService(t)
	sessions := []string{"会话:一", "会话", childThread}
	requests := []string{"r:1", "一:r", "r1"}
	var calls []claudeCall
	for _, session := range sessions {
		var lines []string
		for i, request := range requests {
			call := claudeCall{session: session, request: request, output: i + 1}
			calls, lines = append(calls, call), append(lines, call.String())
		}
		writeSource(t, claudeRecordPath(s, session), lines...)
	}
	// Codex counts a session of the same ID, and message IDs may have colons.
	writeRolloutBytes(t, filepath.Join(s.Home, ".codex", "sessions", "source.jsonl"), []byte(rolloutMeta(childThread)+rolloutUsage(childThread, 1, 10, "row")))
	writeSource(t, claudeProjectPath(s, "会话.jsonl"), claudeLine{"会话", "x:a:b", "r9", 1, 1}.String())
	scanFacts(t, s)
	codex := tableRows(t, s, `SELECT * FROM usage_events WHERE client='codex'`)
	assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events WHERE client='claude'`: 10, claudePendingTotal: 0, `SELECT count(*) FROM usage_events WHERE client='codex'`: 1})
	for _, call := range calls {
		if claudeEventCount(t, s, call.key(t)) != 1 || claudeCallRequest(call.key(t)) != call.request {
			t.Fatalf("%q %q is not counted under its key", call.session, call.request)
		}
	}
	// Only the message of the same session takes a call over.
	writeSource(t, claudeProjectPath(s, "late.jsonl"), claudeLine{"会话:一", "a:b", "r:1", 1, 2}.String())
	if changes := scanFacts(t, s); changes["imported"] != 1 {
		t.Fatalf("takeover = %v", changes)
	}
	assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events WHERE client='claude'`: 10,
		`SELECT count(*) FROM usage_events WHERE event_key='claude:会话:一:a:b'`: 1})
	for i, call := range calls {
		want := 1
		if i == 0 {
			want = 0
			if n := identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence WHERE kind='alias' AND evidence_key=? AND canonical_key='claude:会话:一:a:b'`, call.key(t)); n != 1 {
				t.Fatal("the call is not associated under its key")
			}
		}
		if claudeEventCount(t, s, call.key(t)) != want {
			t.Fatalf("%q %q is counted %d times", call.session, call.request, 1-want)
		}
	}
	// Detached and returned calls keep their keys.
	record := claudeRecordPath(s, "会话")
	body, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	writeSource(t, record, claudeCall{session: "会话", request: "其他", output: 4}.String())
	scanFacts(t, s)
	for _, call := range calls[3:6] {
		if n := identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence d JOIN usage_events e ON e.event_key=d.evidence_key WHERE d.kind='detached' AND d.evidence_key=? AND e.source_path GLOB 'detached:claude:*'`, call.key(t)); n != 1 {
			t.Fatalf("%q is not detached under its key", call.request)
		}
	}
	if err := os.WriteFile(record, body, 0o600); err != nil {
		t.Fatal(err)
	}
	assertNoUsageChange(t, scanFacts(t, s))
	assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events WHERE client='claude'`: 11, `SELECT count(*) FROM usage_events WHERE source_path GLOB 'detached:*'`: 1})
	if got := tableRows(t, s, `SELECT * FROM usage_events WHERE client='codex'`); !reflect.DeepEqual(got, codex) {
		t.Fatalf("Codex events = %v, want %v", got, codex)
	}
	assertClaudeStable(t, s)
}

// A call costs what its message costs.
func TestClaudeCompactPricingSurvivesTheTakeover(t *testing.T) {
	s := identityService(t)
	if err := s.ImportBundledCatalog(t.Context()); err != nil {
		t.Fatal(err)
	}
	price := func() InvocationPricing {
		t.Helper()
		read, err := s.PriceInvocations(t.Context(), InvocationPricingFilter{Client: "claude", SessionID: "s"})
		if err != nil || len(read.Invocations) != 1 || read.Invocations[0].LegacyError != "" {
			t.Fatalf("pricing = %+v, %v", read, err)
		}
		return read.Invocations[0]
	}
	writeSource(t, claudeRecordPath(s, "s"), claudeCall{session: "s", request: "r1", output: 5, at: "2026-12-20T12:00:01Z"}.String())
	scanFacts(t, s)
	call := price()
	writeSource(t, claudeProjectPath(s, "s.jsonl"), claudeLine{"s", "m1", "r1", 5, 1}.String())
	scanFacts(t, s)
	message := price()
	if message.EventKey == call.EventKey || !reflect.DeepEqual(message.APIEquivalent, call.APIEquivalent) || !reflect.DeepEqual(message.Legacy, call.Legacy) ||
		!reflect.DeepEqual(message.Subscription, call.Subscription) || message.PricedModel != call.PricedModel {
		t.Fatalf("message price %+v, call price %+v", message, call)
	}
	if got := tableRows(t, s, `SELECT json_extract(facts_json,'$.source') FROM usage_request_facts`); len(got) != 1 || !strings.Contains(got[0], "claude_jsonl") {
		t.Fatalf("facts source = %v", got)
	}
}

// A call that only an unreadable old transcript could tell apart waits for it.
func TestClaudeCompactWaitsForMissingProof(t *testing.T) {
	for request, events := range map[string]int{"r1": 1, "r2": 2} {
		t.Run(request, func(t *testing.T) {
			s := identityService(t)
			old, record := claudeProjectPath(s, "old.jsonl"), claudeRecordPath(s, "s")
			writeSource(t, old, withClaudeCacheSplit(claudeLine{"s", "m1", request, 5, 1}.String()))
			scanFacts(t, s)
			forgetClaudeRequests(t, s)
			identityExec(t, s, `UPDATE usage_source_files SET parser_version=17`)
			writeSource(t, record, claudeCall{session: "s", request: "r1", output: 5}.String())
			if err := os.Chmod(old, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(old, 0o600) })
			_, err := s.Scan(t.Context())
			if err != nil && !ingest.IsSourceReadError(err) {
				t.Fatal(err)
			}
			assertCounts(t, s, map[string]int{claudeUsageTotal: 20, claudePendingTotal: 0})
			if n := identityCount(t, s, `SELECT count(*) FROM usage_replay_pending WHERE target_kind='source' AND target_key=?`, record); n != 1 {
				t.Fatal("the companion lost its replay obligation")
			}
			if n := identityCount(t, s, `SELECT count(*) FROM usage_source_files WHERE path=?`, record); n != 0 {
				t.Fatal("the companion consumed its checkpoint before the old evidence was readable")
			}
			if err := os.Chmod(old, 0o600); err != nil {
				t.Fatal(err)
			}
			if request == "r1" {
				// Once the old request is found, its known split cannot be
				// compared to an absent split in the sidecar.
				scanFacts(t, s)
				assertCounts(t, s, map[string]int{claudeUsageTotal: 20, claudePendingTotal: 1})
				writeSource(t, record, withClaudeCacheSplit(claudeCall{session: "s", request: "r1", output: 5}.String()))
			}
			scanFacts(t, s)
			scanFacts(t, s)
			assertCounts(t, s, map[string]int{claudeUsageTotal: 20 * events, claudePendingTotal: 0, `SELECT count(*) FROM usage_events`: events})
			assertClaudeStable(t, s)
		})
	}
}

// A message that is counted before it is complete keeps its request. The call
// adds nothing to it, and is settled once both show the same counts.
func TestClaudeCompactJoinsAMessageCountedBeforeItsEnd(t *testing.T) {
	s := identityService(t)
	record, transcript := claudeRecordPath(s, "s"), claudeProjectPath(s, "s.jsonl")
	writeSource(t, transcript, claudeLine{"s", "m1", "r1", 10, 1}.String())
	scanFacts(t, s)
	writeSource(t, record, claudeCall{session: "s", request: "r1", output: 20}.String())
	if changes := scanFacts(t, s); changes["imported"]+changes["updated"] != 0 || changes["unsupported"] != 1 {
		t.Fatalf("the call of a partial message = %v", changes)
	}
	assertCounts(t, s, map[string]int{claudeUsageTotal: 25, claudePendingTotal: 1})
	s = assertClaudeStable(t, s)
	appendSource(t, transcript, claudeLine{"s", "m1", "r1", 20, 2}.String())
	if changes := scanFacts(t, s); changes["imported"] != 0 || changes["updated"] != 1 {
		t.Fatalf("the end of the message = %v", changes)
	}
	assertNoUsageChange(t, scanFacts(t, s))
	assertCounts(t, s, map[string]int{claudeUsageTotal: 35, claudePendingTotal: 0,
		`SELECT count(*) FROM usage_events WHERE event_key='claude:s:m1'`: 1, `SELECT count(*) FROM usage_events`: 1})
	assertClaudeStable(t, s)
}
