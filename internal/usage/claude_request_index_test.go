package usage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
)

type claudeLine struct {
	session, message, request string
	output, second            int
}

func (l claudeLine) String() string {
	request := ""
	if l.request != "" {
		request = fmt.Sprintf(`"requestId":%q,`, l.request)
	}
	return fmt.Sprintf(`{"type":"assistant",%s"timestamp":"2026-12-20T12:%02d:%02dZ","sessionId":%q,"version":"2.1.340","message":{"role":"assistant","id":%q,"model":"claude-opus-5-5","usage":{"input_tokens":10,"output_tokens":%d,"cache_read_input_tokens":3,"cache_creation_input_tokens":2}}}`,
		request, l.second/60, l.second%60, l.session, l.message, l.output)
}

func claudeProjectPath(s *Service, name string) string {
	return filepath.Join(s.Home, ".claude", "projects", "p", name)
}

const (
	claudeRequestRows   = `SELECT session_id,request_digest,owner,event_key FROM usage_claude_requests ORDER BY 1,2`
	claudeSourceRows    = `SELECT path FROM usage_claude_request_sources ORDER BY 1`
	claudeUsageTotal    = `SELECT COALESCE(sum(input_tokens+output_tokens+cache_read_tokens+cache_creation_tokens),0) FROM usage_events`
	claudePendingTotal  = `SELECT count(*) FROM usage_correction_evidence WHERE client='claude' AND kind='pending'`
	claudeCheckpointSQL = `SELECT count(*) FROM usage_source_files`
)

func requestRow(session, request, owner, key string) string {
	return fmt.Sprint([]any{session, claudeRequestDigest(request), owner, key})
}

func requestRows(t *testing.T, s *Service) []string {
	t.Helper()
	rows, err := s.Store.DB.Query(claudeRequestRows)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var row [4]any
		var text [4]string
		if err := rows.Scan(&text[0], &text[1], &text[2], &text[3]); err != nil {
			t.Fatal(err)
		}
		for i := range row {
			row[i] = text[i]
		}
		out = append(out, fmt.Sprint(row[:]))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func assertRequestRows(t *testing.T, s *Service, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := requestRows(t, s); !slices.Equal(got, want) {
		t.Fatalf("request index = %v, want %v", got, want)
	}
}

func assertCounts(t *testing.T, s *Service, want map[string]int) {
	t.Helper()
	for query, n := range want {
		if got := identityCount(t, s, query); got != n {
			t.Fatalf("%s = %d, want %d", query, got, n)
		}
	}
}

func assertNoUsageChange(t *testing.T, changes map[string]int) {
	t.Helper()
	if changes["imported"]+changes["updated"] != 0 {
		t.Fatalf("a replay changed usage: %v", changes)
	}
}

func rebuildUsage(t *testing.T, s *Service) map[string]int {
	t.Helper()
	changes, warnings, err := s.Rebuild(t.Context())
	if err != nil || len(warnings) != 0 {
		t.Fatalf("rebuild: %v / %v", warnings, err)
	}
	return changes
}

func sessionEvidence(t *testing.T, s *Service, session string) map[string]claudeRequestEvidence {
	t.Helper()
	tx, err := s.Store.DB.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	items, err := claudeSessionEvidence(t.Context(), tx, session)
	if err != nil {
		t.Fatal(err)
	}
	evidence := make(map[string]claudeRequestEvidence, len(items))
	for _, item := range items {
		evidence[strings.TrimPrefix(item.EventKey, "claude:"+session+":")] = item
	}
	return evidence
}

func assertEvidence(t *testing.T, s *Service, session string, want map[string]claudeRequestState) {
	t.Helper()
	got := sessionEvidence(t, s, session)
	if len(got) != len(want) {
		t.Fatalf("evidence = %v, want %v", got, want)
	}
	for message, state := range want {
		if got[message].Request != state {
			t.Fatalf("%s request evidence = %q, want %q (all %v)", message, got[message].Request, state, got)
		}
	}
}

// forgetClaudeRequests makes the store look like one upgraded from schema 43:
// every event is counted and nothing is known about requests.
func forgetClaudeRequests(t *testing.T, s *Service) {
	t.Helper()
	identityExec(t, s, `DELETE FROM usage_claude_requests`)
	identityExec(t, s, `DELETE FROM usage_claude_request_sources`)
	identityExec(t, s, `UPDATE usage_correction_evidence SET proof_revision=0 WHERE kind='detached'`)
	identityExec(t, s, `UPDATE usage_source_files SET parser_version=16 WHERE client='claude'`)
}

// bodyReads lists the transcripts a scan opened. Sources are read in
// parallel, so the opens are recorded under a lock.
type bodyReads struct {
	mu    sync.Mutex
	paths []string
}

func countBodyReads(s *Service) *bodyReads {
	reads, open := &bodyReads{}, s.Open
	s.Open = func(path string) (SourceFile, error) {
		reads.mu.Lock()
		reads.paths = append(reads.paths, path)
		reads.mu.Unlock()
		if open != nil {
			return open(path)
		}
		return os.Open(path)
	}
	return reads
}

// take returns the opens since the last call.
func (r *bodyReads) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	paths := r.paths
	r.paths = nil
	return paths
}

func countPath(paths []string, path string) (n int) {
	for _, read := range paths {
		if read == path {
			n++
		}
	}
	return n
}

func markClaudeReplay(t *testing.T, s *Service, path string) {
	t.Helper()
	tx, err := s.Store.DB.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	key := sourceid.PathKey(sourceid.Claude, sourceid.Transcript, path)
	if err := ingest.MarkReplay(t.Context(), tx, key, ingest.DomainUsage, ingest.ReasonEvidence); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeRequestIndexRegistersCountedRequests(t *testing.T) {
	s := identityService(t)
	path := claudeProjectPath(s, "s.jsonl")
	first, second := claudeLine{"s", "m1", "r1", 5, 1}, claudeLine{"s", "m2", "r2", 7, 2}
	// The request can be on an earlier line of a message only.
	streamed := []string{claudeLine{"s", "m3", "r3", 1, 3}.String(), claudeLine{"s", "m3", "", 9, 4}.String()}
	writeSource(t, path, first.String(), claudeLine{"s", "bare", "", 1, 0}.String())
	scanFacts(t, s) // The cold path.
	assertRequestRows(t, s, requestRow("s", "r1", "assistant", "claude:s:m1"))
	appendSource(t, path, append(streamed, second.String())...)
	scanFacts(t, s) // The ordinary path.
	want := []string{requestRow("s", "r1", "assistant", "claude:s:m1"), requestRow("s", "r2", "assistant", "claude:s:m2"),
		requestRow("s", "r3", "assistant", "claude:s:m3")}
	assertRequestRows(t, s, want...)
	if got := tableRows(t, s, claudeSourceRows); len(got) != 1 || !strings.Contains(got[0], path) {
		t.Fatalf("complete sources = %v", got)
	}
	for _, raw := range []string{"r1", "r2", "r3"} {
		if n := identityCount(t, s, `SELECT count(*) FROM usage_claude_requests WHERE instr(request_digest||event_key,?)>0`, raw); n != 0 {
			t.Fatalf("the index stores request %s in clear", raw)
		}
	}
	assertEvidence(t, s, "s", map[string]claudeRequestState{"m1": claudeRequestKnown, "m2": claudeRequestKnown,
		"m3": claudeRequestKnown, "bare": claudeRequestAbsent})
	total := identityCount(t, s, claudeUsageTotal)

	forgetClaudeRequests(t, s)
	assertNoUsageChange(t, rebuildUsage(t, s))
	assertRequestRows(t, s, want...)
	assertCounts(t, s, map[string]int{claudeUsageTotal: total, claudePendingTotal: 0, `SELECT count(*) FROM usage_events`: 4})
	assertNoUsageChange(t, scanFacts(t, s))
}

// One request is counted once whatever capture, file or path brings it again.
func TestClaudeRequestIndexCountsARepeatedRequestOnce(t *testing.T) {
	first, again := claudeLine{"s", "m1", "r1", 5, 1}, claudeLine{"s", "m2", "r1", 5, 2}
	other := claudeLine{"s", "m9", "r9", 1, 3}
	filler := func(n int) (lines []string) {
		for i := range n {
			lines = append(lines, claudeLine{"s", fmt.Sprintf("f%d", i), fmt.Sprintf("fr%d", i), 1, i % 3000}.String())
		}
		return lines
	}
	for name, write := range map[string]func(t *testing.T, s *Service) (events int){
		"one capture": func(t *testing.T, s *Service) int {
			writeSource(t, claudeProjectPath(s, "s.jsonl"), first.String(), again.String(), other.String())
			return 2
		},
		"an append": func(t *testing.T, s *Service) int {
			writeSource(t, claudeProjectPath(s, "s.jsonl"), first.String())
			scanFacts(t, s)
			appendSource(t, claudeProjectPath(s, "s.jsonl"), again.String(), other.String())
			return 2
		},
		"another new file": func(t *testing.T, s *Service) int {
			writeSource(t, claudeProjectPath(s, "s.jsonl"), first.String())
			scanFacts(t, s)
			writeSource(t, claudeProjectPath(s, "s/subagents/agent-1.jsonl"), again.String(), other.String())
			return 2
		},
		"a removed source": func(t *testing.T, s *Service) int {
			path := claudeProjectPath(s, "s.jsonl")
			writeSource(t, path, first.String())
			scanFacts(t, s)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			scanFacts(t, s)
			writeSource(t, claudeProjectPath(s, "copy.jsonl"), again.String(), other.String())
			return 2
		},
		"two blocks of one import": func(t *testing.T, s *Service) int {
			lines := append([]string{first.String()}, filler(writeTxRows+40)...)
			writeSource(t, claudeProjectPath(s, "s.jsonl"), append(lines, again.String(), other.String())...)
			return writeTxRows + 42
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := identityService(t)
			events := write(t, s)
			scanFacts(t, s)
			check := func() {
				t.Helper()
				assertCounts(t, s, map[string]int{
					`SELECT count(*) FROM usage_events`: events, claudePendingTotal: 0,
					`SELECT count(*) FROM usage_events WHERE event_key IN ('claude:s:m1','claude:s:m2')`:                          1,
					`SELECT count(*) FROM usage_claude_requests`:                                                                  events,
					`SELECT sum(output_tokens) FROM usage_events WHERE event_key IN ('claude:s:m1','claude:s:m2')`:                5,
					`SELECT count(*) FROM usage_claude_requests r JOIN usage_events e ON e.event_key=r.event_key`:                 events,
					`SELECT count(*) FROM usage_request_facts f LEFT JOIN usage_events e USING(event_key) WHERE e.client IS NULL`: 0,
				})
			}
			check()
			assertNoUsageChange(t, scanFacts(t, s))
			assertNoUsageChange(t, rebuildUsage(t, s))
			check()
		})
	}
}

// Sessions account for a request separately, as a forked transcript does.
func TestClaudeRequestIndexKeepsSessionsApart(t *testing.T) {
	s := identityService(t)
	writeSource(t, claudeProjectPath(s, "a.jsonl"), claudeLine{"a", "m1", "r1", 5, 1}.String())
	writeSource(t, claudeProjectPath(s, "b.jsonl"), claudeLine{"b", "m1", "r1", 5, 1}.String())
	scanFacts(t, s)
	assertRequestRows(t, s, requestRow("a", "r1", "assistant", "claude:a:m1"), requestRow("b", "r1", "assistant", "claude:b:m1"))
	assertCounts(t, s, map[string]int{claudeUsageTotal: 40})
}

// Different counts under one request are not merged, added or replaced. The
// first stays counted until the later message proves to be the same one.
func TestClaudeRequestIndexHoldsADisputedRepeat(t *testing.T) {
	s := identityService(t)
	s.CoverageInventoryID = ""
	path := claudeProjectPath(s, "s.jsonl")
	writeSource(t, path, claudeLine{"s", "m1", "r1", 20, 1}.String())
	scanFacts(t, s)
	appendSource(t, path, claudeLine{"s", "m2", "r1", 10, 2}.String(), claudeLine{"s", "m3", "r3", 1, 3}.String())
	scanFacts(t, s)
	// m3 is independent and counted beside the dispute.
	assertCounts(t, s, map[string]int{claudeUsageTotal: 35 + 16, claudePendingTotal: 1})
	if evidence := sessionEvidence(t, s, "s"); !evidence["m1"].Pending || evidence["m3"].Pending || len(evidence) != 2 {
		t.Fatalf("disputed evidence = %v", evidence)
	}
	reads := countBodyReads(s)
	assertNoUsageChange(t, scanFacts(t, s))
	if paths := reads.take(); len(paths) != 0 {
		t.Fatalf("an unchanged dispute was read again: %v", paths)
	}
	assertNoUsageChange(t, rebuildUsage(t, s))
	assertCounts(t, s, map[string]int{claudeUsageTotal: 51, claudePendingTotal: 1})
	// The rest of the message arrives and matches.
	appendSource(t, path, claudeLine{"s", "m2", "r1", 20, 4}.String())
	assertNoUsageChange(t, scanFacts(t, s))
	assertCounts(t, s, map[string]int{claudeUsageTotal: 51, claudePendingTotal: 0,
		`SELECT count(*) FROM usage_events WHERE event_key='claude:s:m2'`: 0})
}

// A counted model call and its message are never added. The message takes the
// place of a call with the same counts, and any other call stays.
func TestClaudeRequestIndexKeepsACountedModelCall(t *testing.T) {
	callKey, ok := ingest.ClaudeCallKey("s", "r1")
	if !ok {
		t.Fatal("no call key")
	}
	for name, tc := range map[string]struct {
		indexed        bool
		line           claudeLine
		total, pending int
	}{
		"same counts":            {true, claudeLine{"s", "m1", "r1", 5, 1}, 20, 0},
		"same counts, no row":    {false, claudeLine{"s", "m1", "r1", 5, 1}, 20, 0},
		"other counts":           {true, claudeLine{"s", "m1", "r1", 6, 1}, 20, 1},
		"another request":        {true, claudeLine{"s", "m1", "r2", 5, 1}, 40, 0},
		"another session":        {true, claudeLine{"t", "m1", "r1", 5, 1}, 40, 0},
		"message with no number": {true, claudeLine{"s", "m1", "", 5, 1}, 20, 1},
	} {
		t.Run(name, func(t *testing.T) {
			s := identityService(t)
			identityExec(t, s, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,source_path,source_offset)
			  VALUES(?,'claude','s','r1','2026-12-20T12:00:30Z','claude-opus-5-5',10,5,3,2,'/calls',1)`, callKey)
			if tc.indexed {
				identityExec(t, s, `INSERT INTO usage_claude_requests(session_id,request_digest,owner,event_key) VALUES('s',?,'compact',?)`, claudeRequestDigest("r1"), callKey)
			}
			writeSource(t, claudeProjectPath(s, "s.jsonl"), tc.line.String())
			for range 2 {
				scanFacts(t, s)
				assertCounts(t, s, map[string]int{claudeUsageTotal: tc.total, claudePendingTotal: tc.pending})
				rebuildUsage(t, s)
			}
			calls := 1
			if strings.HasPrefix(name, "same counts") {
				calls = 0
			}
			if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE event_key=?`, callKey); n != calls {
				t.Fatalf("the call is counted %d times, want %d", n, calls)
			}
		})
	}
}

// The bulk insert decides nothing about requests: any possible overlap goes
// to the ordinary path before a row is written.
func TestClaudeRequestIndexColdConflictUsesTheOrdinaryPath(t *testing.T) {
	event := func(session, message, request string) Event {
		return Event{Key: "claude:" + session + ":" + message, Client: "claude", SessionID: session, EventID: message, RequestID: request,
			EventAt: "2026-12-20T12:00:00Z", Model: "m", SourcePath: "source", Tokens: map[string]int64{"input_tokens": 1}}
	}
	callKey, _ := ingest.ClaudeCallKey("s", "r1")
	row := func(session, request, owner, key string) string {
		return fmt.Sprintf(`INSERT INTO usage_claude_requests(session_id,request_digest,owner,event_key) VALUES('%s','%s','%s','%s')`, session, claudeRequestDigest(request), owner, key)
	}
	storedCall := `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,source_path,source_offset) VALUES('` + callKey + `','claude','s','r1','2026-12-20T12:00:00Z','m','/calls',0)`
	for name, tc := range map[string]struct {
		setup   string
		events  []Event
		handled bool
	}{
		"no overlap":                       {"", []Event{event("s", "m1", "r1"), event("s", "m2", "r2"), event("s", "m3", "")}, true},
		"two messages of one request":      {"", []Event{event("s", "m1", "r1"), event("s", "m2", "r1")}, false},
		"request counted by a message":     {row("s", "r1", "assistant", "claude:s:m0"), []Event{event("s", "m1", "r1")}, false},
		"request counted by a call":        {row("s", "r1", "compact", callKey), []Event{event("s", "m1", "r1")}, false},
		"call key without a row":           {storedCall, []Event{event("s", "m1", "r1")}, false},
		"no number beside a counted call":  {row("s", "r1", "compact", callKey), []Event{event("s", "m1", "")}, false},
		"other request beside a call":      {row("s", "r1", "compact", callKey), []Event{event("s", "m1", "r2")}, true},
		"same request in another session":  {row("t", "r1", "assistant", "claude:t:m0"), []Event{event("s", "m1", "r1")}, true},
		"no number beside another session": {row("t", "r1", "compact", callKey), []Event{event("s", "m1", "")}, true},
	} {
		t.Run(name, func(t *testing.T) {
			s := identityService(t)
			if tc.setup != "" {
				identityExec(t, s, tc.setup)
			}
			tx, err := s.Store.DB.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			handled, imported, _, err := publishColdSource(t.Context(), tx, "source", tc.events, nil)
			if err != nil || handled != tc.handled || handled != (imported == len(tc.events)) {
				t.Fatalf("handled=%t imported=%d: %v", handled, imported, err)
			}
			var events, requests, numbered int
			for _, e := range tc.events {
				if e.RequestID != "" {
					numbered++
				}
			}
			if err := tx.QueryRow(`SELECT (SELECT count(*) FROM usage_events WHERE source_path='source'),
			  (SELECT count(*) FROM usage_claude_requests r JOIN usage_events e USING(event_key) WHERE e.source_path='source')`).Scan(&events, &requests); err != nil {
				t.Fatal(err)
			}
			if !handled {
				numbered = 0
			}
			if events != imported || requests != numbered {
				t.Fatalf("cold path stored %d events and %d requests", events, requests)
			}
		})
	}
}

// A source that may overlap must not show a part of itself, so a crash in its
// publication leaves nothing. Any other large source still commits blocks.
func TestClaudeRequestIndexOverlapIsNotPublishedInBlocks(t *testing.T) {
	for name, overlap := range map[string]bool{"independent": false, "overlapping": true} {
		t.Run(name, func(t *testing.T) {
			s := identityService(t)
			lines := []string{claudeLine{"s", "m1", "r1", 5, 1}.String()}
			for i := range writeTxRows + 40 {
				lines = append(lines, claudeLine{"s", fmt.Sprintf("f%d", i), fmt.Sprintf("fr%d", i), 1, i}.String())
			}
			if overlap {
				lines = append(lines, claudeLine{"s", "m2", "r1", 5, 2}.String())
			}
			writeSource(t, claudeProjectPath(s, "s.jsonl"), lines...)
			identityExec(t, s, `CREATE TRIGGER reject_checkpoint BEFORE INSERT ON usage_source_files BEGIN SELECT RAISE(ABORT,'synthetic crash'); END`)
			if _, err := s.Scan(t.Context()); err == nil {
				t.Fatal("scan succeeded without its checkpoint")
			}
			prefix := writeTxRows
			if overlap {
				prefix = 0
			}
			assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: prefix, `SELECT count(*) FROM usage_claude_requests`: prefix,
				`SELECT count(*) FROM usage_claude_request_sources`: 0, claudeCheckpointSQL: 0})
			identityExec(t, s, `DROP TRIGGER reject_checkpoint`)
			scanFacts(t, s)
			assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: writeTxRows + 41, `SELECT count(*) FROM usage_claude_requests`: writeTxRows + 41,
				`SELECT count(*) FROM usage_claude_request_sources`: 1, claudePendingTotal: 0})
		})
	}
}

const claudeListed = `SELECT count(*) FROM usage_claude_request_sources`

// Only a read from the start lists a source as complete.
func TestClaudeRequestIndexPartialReadProvesNothing(t *testing.T) {
	s := identityService(t)
	path := claudeProjectPath(s, "s.jsonl")
	writeSource(t, path, claudeLine{"s", "m1", "r1", 5, 1}.String(), claudeLine{"s", "bare", "", 1, 2}.String())
	scanFacts(t, s)
	forgetClaudeRequests(t, s)
	appendSource(t, path, claudeLine{"s", "bare2", "", 1, 4}.String())
	scanFacts(t, s)
	// The append records the revision but no proof.
	assertCounts(t, s, map[string]int{`SELECT parser_version FROM usage_source_files`: 17, claudeListed: 0})
	assertRequestRows(t, s)
	assertEvidence(t, s, "s", map[string]claudeRequestState{"m1": claudeRequestUnchecked, "bare": claudeRequestUnchecked, "bare2": claudeRequestUnchecked})
	total := identityCount(t, s, claudeUsageTotal)

	markClaudeReplay(t, s, path)
	assertNoUsageChange(t, scanFacts(t, s))
	assertCounts(t, s, map[string]int{claudeUsageTotal: total, claudeListed: 1})
	complete := map[string]claudeRequestState{"m1": claudeRequestKnown, "bare": claudeRequestAbsent, "bare2": claudeRequestAbsent}
	assertEvidence(t, s, "s", complete)
	// A verified append continues a complete source, also past a torn end.
	appendSource(t, path, claudeLine{"s", "bare3", "", 1, 5}.String())
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, `{"type":"assistant","unfin`...), 0o600); err != nil {
		t.Fatal(err)
	}
	scanFacts(t, s)
	complete["bare3"] = claudeRequestAbsent
	assertCounts(t, s, map[string]int{claudeListed: 1})
	assertEvidence(t, s, "s", complete)

	// A facts backfill reads the old part only for its pricing facts.
	forgetClaudeRequests(t, s)
	identityExec(t, s, `UPDATE usage_source_files SET parser_version=8`)
	scanFacts(t, s)
	assertCounts(t, s, map[string]int{`SELECT parser_version FROM usage_source_files`: 17, claudeListed: 0})
}

// The skipped part of a copy holds no event of its own while another
// transcript holds them, yet it was not read. A copy listed as complete would
// later vouch for events it takes over.
func TestClaudeRequestIndexPartialReadOfACopyProvesNothing(t *testing.T) {
	for name, revision := range map[string]int{"append": 16, "facts backfill": 8} {
		t.Run(name, func(t *testing.T) {
			s := identityService(t)
			owner, copied := claudeProjectPath(s, "z.jsonl"), claudeProjectPath(s, "b.jsonl")
			line := claudeLine{"s", "m1", "r1", 5, 1}
			// Of two equal records the greater path holds the event.
			writeSource(t, copied, line.String())
			scanFacts(t, s)
			writeSource(t, owner, line.String())
			scanFacts(t, s)
			forgetClaudeRequests(t, s)
			identityExec(t, s, fmt.Sprint(`UPDATE usage_source_files SET parser_version=`, revision))
			if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE source_path=?`, copied); n != 0 {
				t.Fatal("the copy holds the event itself")
			}
			listed := func() int {
				return identityCount(t, s, `SELECT count(*) FROM usage_claude_request_sources WHERE path=?`, copied)
			}
			appendSource(t, copied, claudeLine{"s", "m2", "r2", 5, 2}.String())
			scanFacts(t, s)
			if listed() != 0 {
				t.Fatal("a partly read copy is listed as complete")
			}
			assertCounts(t, s, map[string]int{claudeUsageTotal: 40})
			markClaudeReplay(t, s, copied)
			assertNoUsageChange(t, scanFacts(t, s))
			if listed() != 1 {
				t.Fatal("a fully read copy is not listed")
			}
			assertCounts(t, s, map[string]int{claudeUsageTotal: 40})
			assertEvidence(t, s, "s", map[string]claudeRequestState{"m1": claudeRequestKnown, "m2": claudeRequestKnown})
		})
	}
}

func writeTornSource(t *testing.T, path string, lines ...claudeLine) {
	t.Helper()
	var body strings.Builder
	for _, line := range lines {
		body.WriteString(line.String() + "\n")
	}
	body.WriteString(`{"type":"assistant","unfin`)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The listing of a path belongs to the generation of its checkpoint. Claude
// Code rewrites a transcript when it removes a message or compacts the file,
// and a scan can meet the new file before its last line is written.
func TestClaudeRequestIndexUnfinishedRewriteProvesNothing(t *testing.T) {
	kept, lost, next := claudeLine{"s", "m1", "", 5, 1}, claudeLine{"s", "bare", "", 1, 2}, claudeLine{"s", "m2", "", 5, 3}
	detached := `SELECT count(*) FROM usage_events WHERE source_path GLOB 'detached:claude:*'`
	for name, tc := range map[string]struct {
		upgraded bool
		// lost is what stays known about the event the rewrite removed.
		lost claudeRequestState
		left int
	}{
		"complete before": {false, claudeRequestAbsent, 1},
		"upgraded":        {true, claudeRequestUnchecked, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := identityService(t)
			path := claudeProjectPath(s, "s.jsonl")
			writeSource(t, path, kept.String(), lost.String())
			scanFacts(t, s)
			assertCounts(t, s, map[string]int{claudeListed: 1})
			if tc.upgraded {
				forgetClaudeRequests(t, s)
			}
			writeTornSource(t, path, kept)
			scanFacts(t, s)
			want := map[string]claudeRequestState{"m1": claudeRequestUnchecked, "bare": tc.lost}
			assertCounts(t, s, map[string]int{claudeListed: 0, claudeUsageTotal: 36, detached: tc.left})
			assertEvidence(t, s, "s", want)
			// The rest continues the prefix, which proves nothing either.
			writeSource(t, path, kept.String(), next.String())
			scanFacts(t, s)
			want["m2"] = claudeRequestUnchecked
			assertCounts(t, s, map[string]int{claudeListed: 0, claudeUsageTotal: 56, detached: tc.left})
			assertEvidence(t, s, "s", want)
			// A full read lists the path again. The removed event keeps its own evidence.
			markClaudeReplay(t, s, path)
			assertNoUsageChange(t, scanFacts(t, s))
			want["m1"], want["m2"] = claudeRequestAbsent, claudeRequestAbsent
			assertCounts(t, s, map[string]int{claudeListed: 1, claudeUsageTotal: 56, detached: 1})
			assertEvidence(t, s, "s", want)
		})
	}
}

func TestClaudeRequestIndexListingFollowsTheGeneration(t *testing.T) {
	first, second := claudeLine{"s", "a", "", 5, 1}, claudeLine{"s", "b", "", 1, 2}
	s := identityService(t)
	path := claudeProjectPath(s, "s.jsonl")
	writeTornSource(t, path, first)
	scanFacts(t, s)
	assertCounts(t, s, map[string]int{claudeListed: 0, claudeUsageTotal: 20})
	markClaudeReplay(t, s, path)
	scanFacts(t, s) // Still torn.
	assertCounts(t, s, map[string]int{claudeListed: 0})
	writeSource(t, path, first.String())
	markClaudeReplay(t, s, path)
	scanFacts(t, s)
	assertCounts(t, s, map[string]int{claudeListed: 1})

	// The listing and the rewritten generation commit together.
	identityExec(t, s, `CREATE TRIGGER reject BEFORE UPDATE ON usage_source_files WHEN NEW.cursor<>OLD.cursor BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`)
	writeTornSource(t, path, second, second)
	if _, err := s.Scan(t.Context()); err == nil {
		t.Fatal("scan hid the failure")
	}
	assertCounts(t, s, map[string]int{claudeListed: 1, claudeUsageTotal: 20, `SELECT count(*) FROM usage_correction_evidence`: 0})
	identityExec(t, s, `DROP TRIGGER reject`)
	scanFacts(t, s)
	assertCounts(t, s, map[string]int{claudeListed: 0, claudeUsageTotal: 36})
	assertEvidence(t, s, "s", map[string]claudeRequestState{"a": claudeRequestAbsent, "b": claudeRequestUnchecked})
	// An event the scan missed in the unfinished end returns by its key.
	writeSource(t, path, second.String(), second.String(), first.String())
	assertNoUsageCount(t, s, 36)
	if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE source_path=?`, path); n != 2 {
		t.Fatalf("%d events are at the path, want 2", n)
	}
}

// An event counted before the upgrade has no request. A new message of the
// session is therefore compared only after the transcripts of such events were
// read, whatever file, order or path brings it.
func TestClaudeRequestIndexUpgradeCountsARequestOnce(t *testing.T) {
	first := claudeLine{"s", "m1", "r1", 5, 1}
	filler := func(session string, n int) (lines []string) {
		for i := range n {
			lines = append(lines, claudeLine{session, fmt.Sprintf("f%d", i), fmt.Sprintf("fr%d", i), 1, i % 3000}.String())
		}
		return lines
	}
	for name, write := range map[string]func(t *testing.T, s *Service, again claudeLine) (extra int){
		"append": func(t *testing.T, s *Service, again claudeLine) int {
			appendSource(t, claudeProjectPath(s, "s.jsonl"), again.String())
			return 0
		},
		"another file": func(t *testing.T, s *Service, again claudeLine) int {
			writeSource(t, claudeProjectPath(s, "s/subagents/agent-1.jsonl"), again.String())
			return 0
		},
		"before it in the same file": func(t *testing.T, s *Service, again claudeLine) int {
			writeSource(t, claudeProjectPath(s, "s.jsonl"), again.String(), first.String())
			return 0
		},
		"before it in a copy": func(t *testing.T, s *Service, again claudeLine) int {
			if err := os.Remove(claudeProjectPath(s, "s.jsonl")); err != nil {
				t.Fatal(err)
			}
			writeSource(t, claudeProjectPath(s, "copy.jsonl"), again.String(), first.String())
			return 0
		},
		"a file of several blocks": func(t *testing.T, s *Service, again claudeLine) int {
			lines := append(filler("s", writeTxRows+40), again.String())
			writeSource(t, claudeProjectPath(s, "large.jsonl"), lines...)
			return writeTxRows + 40
		},
		"two files of one scan": func(t *testing.T, s *Service, again claudeLine) int {
			writeSource(t, claudeProjectPath(s, "x.jsonl"), again.String())
			again.message = "m3"
			writeSource(t, claudeProjectPath(s, "y.jsonl"), again.String())
			return 0
		},
	} {
		for output, disputed := range map[int]bool{5: false, 6: true} {
			t.Run(fmt.Sprint(name, " disputed=", disputed), func(t *testing.T) {
				s := identityService(t)
				writeSource(t, claudeProjectPath(s, "s.jsonl"), first.String())
				writeSource(t, claudeProjectPath(s, "other.jsonl"), claudeLine{"other", "m1", "r1", 5, 1}.String())
				scanFacts(t, s)
				forgetClaudeRequests(t, s)
				reads := countBodyReads(s)
				extra := write(t, s, claudeLine{"s", "m2", "r1", output, 2})
				scanFacts(t, s)
				if paths := reads.take(); slices.Contains(paths, claudeProjectPath(s, "other.jsonl")) {
					t.Fatalf("a session with nothing new was read: %v", paths)
				}
				want := map[string]int{
					`SELECT count(*) FROM usage_events WHERE session_id='s'`:                              1 + extra,
					`SELECT count(*) FROM usage_events WHERE event_key='claude:s:m1' AND output_tokens=5`: 1,
				}
				pending := 0
				if disputed {
					pending = 1
				}
				if name == "two files of one scan" {
					pending *= 2
				}
				want[claudePendingTotal] = pending
				assertCounts(t, s, want)
				if evidence := sessionEvidence(t, s, "s"); evidence["m1"].Request != claudeRequestKnown || evidence["m1"].Pending != disputed {
					t.Fatalf("m1 evidence = %+v", evidence["m1"])
				}
				assertNoUsageChange(t, scanFacts(t, s))
				if paths := reads.take(); len(paths) != 0 {
					t.Fatalf("an unchanged scan read %v", paths)
				}
				assertNoUsageChange(t, rebuildUsage(t, s))
				assertCounts(t, s, want)
			})
		}
	}
}

// A transcript is read once for this, and only when its session has a new
// message with a request.
func TestClaudeRequestIndexUpgradeReadsATranscriptOnce(t *testing.T) {
	s := identityService(t)
	own, sub := claudeProjectPath(s, "s.jsonl"), claudeProjectPath(s, "s/subagents/agent-1.jsonl")
	writeSource(t, own, claudeLine{"s", "m1", "r1", 5, 1}.String(), claudeLine{"s", "bare", "", 1, 2}.String())
	writeSource(t, sub, claudeLine{"s", "m2", "", 5, 1}.String())
	scanFacts(t, s)
	forgetClaudeRequests(t, s)
	reads := countBodyReads(s)
	appendSource(t, own, claudeLine{"s", "bare2", "", 1, 3}.String())
	scanFacts(t, s)
	if paths := reads.take(); countPath(paths, own) != 1 || countPath(paths, sub) != 0 {
		t.Fatalf("a message without a request caused reads: %v", paths)
	}
	appendSource(t, own, claudeLine{"s", "m3", "r3", 5, 4}.String())
	scanFacts(t, s)
	if paths := reads.take(); countPath(paths, own) != 2 || countPath(paths, sub) != 1 {
		t.Fatalf("reads = %v, want the append and one check of each transcript", paths)
	}
	assertCounts(t, s, map[string]int{claudeListed: 2, claudeUsageTotal: 20 + 16 + 20 + 16 + 20})
	assertEvidence(t, s, "s", map[string]claudeRequestState{"m1": claudeRequestKnown, "bare": claudeRequestAbsent, "bare2": claudeRequestAbsent,
		"m2": claudeRequestAbsent, "m3": claudeRequestKnown})
	appendSource(t, own, claudeLine{"s", "m4", "r4", 5, 5}.String())
	scanFacts(t, s)
	if paths := reads.take(); countPath(paths, own) != 1 || countPath(paths, sub) != 0 {
		t.Fatalf("a checked transcript was read again: %v", paths)
	}
}

// A transcript that is gone proves nothing and holds nothing back, and what
// a failed publication learned about older events goes with it.
func TestClaudeRequestIndexUpgradeWithoutTheOldTranscript(t *testing.T) {
	seed := func(t *testing.T) (*Service, string) {
		s := identityService(t)
		old := claudeProjectPath(s, "old.jsonl")
		writeSource(t, old, claudeLine{"s", "m1", "r1", 5, 1}.String())
		scanFacts(t, s)
		forgetClaudeRequests(t, s)
		return s, old
	}
	t.Run("gone", func(t *testing.T) {
		s, old := seed(t)
		if err := os.Remove(old); err != nil {
			t.Fatal(err)
		}
		scanFacts(t, s)
		writeSource(t, claudeProjectPath(s, "new.jsonl"), claudeLine{"s", "m3", "r3", 5, 3}.String())
		scanFacts(t, s)
		assertCounts(t, s, map[string]int{claudeUsageTotal: 40, claudePendingTotal: 0})
	})
	t.Run("rolled back", func(t *testing.T) {
		s, _ := seed(t)
		writeSource(t, claudeProjectPath(s, "new.jsonl"), claudeLine{"s", "m2", "r1", 5, 2}.String())
		identityExec(t, s, `CREATE TRIGGER reject BEFORE INSERT ON usage_source_files BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`)
		if _, err := s.Scan(t.Context()); err == nil {
			t.Fatal("scan hid the failure")
		}
		assertRequestRows(t, s)
		assertCounts(t, s, map[string]int{claudeListed: 0, claudeUsageTotal: 20, `SELECT count(*) FROM usage_correction_evidence`: 0})
		identityExec(t, s, `DROP TRIGGER reject`)
		scanFacts(t, s)
		assertCounts(t, s, map[string]int{claudeListed: 2, claudeUsageTotal: 20})
	})
}

// scanUnread scans while path cannot be read, and wants only that reported.
func scanUnread(t *testing.T, s *Service, path string) {
	t.Helper()
	_, err := s.Scan(t.Context())
	failures := ingest.SourceFailures(err)
	if len(failures) == 0 {
		t.Fatalf("scan = %v, want a source failure", err)
	}
	for _, failure := range failures {
		if failure.Path != path && !strings.HasPrefix(path, failure.Path+string(filepath.Separator)) {
			t.Fatalf("scan reported %s: %v", failure.Path, err)
		}
	}
}

// An old transcript that cannot be read holds back only a message which it
// alone could tell from a counted one: a message with the same measurement.
// That message is decided as soon as something can tell, in either order of
// the two sources, and its source is not read until then.
func TestClaudeRequestIndexUnreadableTranscriptHoldsOnlyWhatNeedsIt(t *testing.T) {
	const old = "m/sub/old.jsonl"
	type fixture struct {
		s         *Service
		old, main string
		unblock   func()
	}
	blocks := map[string]func(t *testing.T, f *fixture) func(){
		// The generation stays the same, so only another try shows a recovery.
		"open fails": func(t *testing.T, f *fixture) func() {
			blocked := true
			f.s.Open = func(path string) (SourceFile, error) {
				if blocked && path == f.old {
					return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrPermission}
				}
				return os.Open(path)
			}
			return func() { blocked = false }
		},
		"no permission": func(t *testing.T, f *fixture) func() {
			if err := os.Chmod(f.old, 0); err != nil {
				t.Fatal(err)
			}
			return func() {
				if err := os.Chmod(f.old, 0o600); err != nil {
					t.Fatal(err)
				}
			}
		},
		"no permission for its directory": func(t *testing.T, f *fixture) func() {
			directory := filepath.Dir(f.old)
			if err := os.Chmod(directory, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(directory, 0o700) })
			return func() {
				if err := os.Chmod(directory, 0o700); err != nil {
					t.Fatal(err)
				}
			}
		},
	}
	type outcome struct {
		resolve func(t *testing.T, f *fixture)
		request string // The request of the old message.
		counted int    // Whether the held message is counted in the end.
	}
	repeat := claudeLine{"s", "m2", "r1", 5, 2}
	outcomes := map[string]outcome{
		"it was the same request": {func(t *testing.T, f *fixture) { f.unblock() }, "r1", 0},
		"it was another request":  {func(t *testing.T, f *fixture) { f.unblock() }, "r0", 1},
		"it had no request":       {func(t *testing.T, f *fixture) { f.unblock() }, "", 1},
		"it is deleted": {func(t *testing.T, f *fixture) {
			f.unblock()
			if err := os.Remove(f.old); err != nil {
				t.Fatal(err)
			}
		}, "r1", 1},
		"a copy arrives": {func(t *testing.T, f *fixture) {
			writeSource(t, claudeProjectPath(f.s, "copy.jsonl"), claudeLine{"s", "m1", "r1", 5, 1}.String())
			scanUnread(t, f.s, f.old)
			// Nothing needs the old transcript any more.
			if _, err := f.s.Scan(t.Context()); err != nil && !ingest.IsSourceReadError(err) {
				t.Fatal(err)
			}
		}, "r1", 0},
	}
	for _, main := range []string{"a.jsonl", "z.jsonl"} {
		for how, block := range blocks {
			for name, end := range outcomes {
				if main == "a.jsonl" && how != "open fails" && name != "it was the same request" {
					continue
				}
				t.Run(main+"/"+how+"/"+name, func(t *testing.T) {
					s := identityService(t)
					f := &fixture{s: s, old: claudeProjectPath(s, old), main: claudeProjectPath(s, main)}
					writeSource(t, f.old, claudeLine{"s", "m1", end.request, 5, 1}.String())
					scanFacts(t, s)
					forgetClaudeRequests(t, s)
					f.unblock = block(t, f)
					writeSource(t, f.main, repeat.String())
					for round := range 3 {
						// New usage counts in the round that brings it.
						id := fmt.Sprint("n", round)
						appendSource(t, f.main, claudeLine{"s", id, id, 6 + round, 3}.String())
						scanUnread(t, s, f.old)
						assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: 2 + round, claudePendingTotal: 1,
							`SELECT count(*) FROM usage_events WHERE event_key='claude:s:m2'`: 0,
							`SELECT count(*) FROM usage_correction_evidence WHERE candidate_key='claude:s:m2' AND old_keys='["claude:s:m1"]' AND source_evidence='` + claudeUnread + f.old + `'`: 1})
					}
					reads := countBodyReads(s)
					scanUnread(t, s, f.old)
					if paths := reads.take(); countPath(paths, f.main) != 0 {
						t.Fatalf("a held message was read again for nothing: %v", paths)
					}
					end.resolve(t, f)
					if name != "a copy arrives" {
						scanFacts(t, s)
					}
					want := map[string]int{`SELECT count(*) FROM usage_events`: 4 + end.counted, claudePendingTotal: 0,
						`SELECT count(*) FROM usage_events WHERE event_key='claude:s:m2'`: end.counted}
					assertCounts(t, s, want)
					if name == "a copy arrives" {
						return
					}
					reads.take()
					assertNoUsageChange(t, scanFacts(t, s))
					if paths := reads.take(); len(paths) != 0 {
						t.Fatalf("an unchanged scan read %v", paths)
					}
					assertNoUsageChange(t, rebuildUsage(t, s))
					assertCounts(t, s, want)
				})
			}
		}
	}
}

// A capture that shows the old message itself needs no other transcript.
func TestClaudeRequestIndexReadableCopyReplacesAnUnreadableTranscript(t *testing.T) {
	s := identityService(t)
	old, main := claudeProjectPath(s, "s/subagents/agent-1.jsonl"), claudeProjectPath(s, "s.jsonl")
	first := claudeLine{"s", "m1", "r1", 5, 1}
	writeSource(t, old, first.String())
	scanFacts(t, s)
	forgetClaudeRequests(t, s)
	if err := os.Chmod(old, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(old, 0o600) })
	writeSource(t, main, first.String(), claudeLine{"s", "m2", "r1", 5, 2}.String(), claudeLine{"s", "m3", "r3", 5, 3}.String())
	want := map[string]int{`SELECT count(*) FROM usage_events`: 2, claudePendingTotal: 0,
		`SELECT count(*) FROM usage_events WHERE event_key='claude:s:m2'`: 0}
	scanUnread(t, s, old)
	assertCounts(t, s, want)
	scanUnread(t, s, old)
	assertCounts(t, s, want)
	if err := os.Chmod(old, 0o600); err != nil {
		t.Fatal(err)
	}
	assertNoUsageChange(t, scanFacts(t, s))
	assertCounts(t, s, want)
}

// Only transcripts of this discovery are opened. A stored path helps to find
// the same transcript in it, before a message of the session is counted.
func TestClaudeRequestIndexReadsOnlyDiscoveredTranscripts(t *testing.T) {
	first, again, other := claudeLine{"s", "m1", "r1", 5, 1}, claudeLine{"s", "m2", "r1", 5, 2}, claudeLine{"s", "m3", "r3", 6, 3}
	for name, tc := range map[string]struct {
		// move changes what is at the stored path and returns where it is now.
		move   func(t *testing.T, s *Service, old string) string
		events int
	}{
		"another home": {func(t *testing.T, s *Service, _ string) string {
			s.Home = t.TempDir()
			return ""
		}, 3},
		"another home with its files": {func(t *testing.T, s *Service, _ string) string {
			s.Home = t.TempDir()
			return claudeProjectPath(s, "q/old.jsonl")
		}, 2},
		"another home with a second file of its name": {func(t *testing.T, s *Service, _ string) string {
			s.Home = t.TempDir()
			writeSource(t, claudeProjectPath(s, "r/old.jsonl"), claudeLine{"other", "x", "rx", 1, 1}.String())
			return claudeProjectPath(s, "q/old.jsonl")
		}, 3},
		"a renamed project": {func(t *testing.T, s *Service, old string) string {
			if err := os.Remove(old); err != nil {
				t.Fatal(err)
			}
			return claudeProjectPath(s, "renamed/old.jsonl")
		}, 2},
		"two files of its name": {func(t *testing.T, s *Service, old string) string {
			if err := os.Remove(old); err != nil {
				t.Fatal(err)
			}
			writeSource(t, claudeProjectPath(s, "b/old.jsonl"), claudeLine{"other", "x", "rx", 1, 1}.String())
			writeSource(t, claudeProjectPath(s, "c/old.jsonl"), claudeLine{"other", "y", "ry", 2, 1}.String())
			return ""
		}, 5},
		"a directory": {func(t *testing.T, s *Service, old string) string {
			if err := os.Remove(old); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(old, 0o700); err != nil {
				t.Fatal(err)
			}
			return ""
		}, 3},
	} {
		t.Run(name, func(t *testing.T) {
			s := identityService(t)
			old := claudeProjectPath(s, "q/old.jsonl")
			writeSource(t, old, first.String())
			scanFacts(t, s)
			forgetClaudeRequests(t, s)
			if now := tc.move(t, s, old); now != "" {
				writeSource(t, now, first.String())
			}
			// It comes before every place of the old transcript.
			writeSource(t, claudeProjectPath(s, "a.jsonl"), again.String(), other.String())
			reads := countBodyReads(s)
			scan := func() {
				t.Helper()
				scanFacts(t, s)
				inventory, err := s.Inventory(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				for _, path := range reads.take() {
					if !slices.ContainsFunc(inventory.Entries, func(e InventoryEntry) bool { return e.Path == path }) {
						t.Fatalf("opened %s, which was not discovered", path)
					}
				}
			}
			for round := range 3 {
				scan()
				assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: tc.events + round, claudePendingTotal: 0})
				id := fmt.Sprint("n", round)
				appendSource(t, claudeProjectPath(s, "a.jsonl"), claudeLine{"s", id, id, 7 + round, 4}.String())
			}
		})
	}
}

// What is read must be the discovered file. One that is replaced meanwhile
// proves nothing, and the next scan decides.
func TestClaudeRequestIndexReplacedTranscriptProvesNothing(t *testing.T) {
	for _, when := range []string{"before it is opened", "while it is read"} {
		t.Run(when, func(t *testing.T) {
			s := identityService(t)
			old := claudeProjectPath(s, "old.jsonl")
			writeSource(t, old, claudeLine{"s", "m1", "r1", 5, 1}.String())
			scanFacts(t, s)
			forgetClaudeRequests(t, s)
			writeSource(t, claudeProjectPath(s, "new.jsonl"), claudeLine{"s", "m2", "r1", 5, 2}.String(), claudeLine{"s", "m3", "r3", 6, 3}.String())
			other := filepath.Join(t.TempDir(), "other")
			writeSource(t, other, claudeLine{"s", "m1", "r9", 5, 1}.String())
			replace := func() {
				if err := os.Rename(other, old); err != nil {
					t.Fatal(err)
				}
			}
			replaced, opened := false, 0
			if when == "before it is opened" {
				s.afterSourceReduced = func(string) {
					if !replaced {
						replaced = true
						replace()
					}
				}
			}
			s.Open = func(path string) (SourceFile, error) {
				file, err := os.Open(path)
				if path == old {
					opened++
					if !replaced {
						replaced = true
						replace()
					}
				}
				return file, err
			}
			scanUnread(t, s, old)
			if when == "before it is opened" && opened != 0 {
				t.Fatal("opened a file that was not discovered")
			}
			assertRequestRows(t, s, requestRow("s", "r3", "assistant", "claude:s:m3"))
			assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: 2, claudePendingTotal: 1,
				`SELECT count(*) FROM usage_claude_request_sources WHERE path LIKE '%old.jsonl'`: 0})
			scanFacts(t, s)
			assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: 3, claudePendingTotal: 0})
		})
	}
}

// tornReads is a file of which only the first bytes can be read.
type tornReads struct{ SourceFile }

func (f tornReads) ReadAt(p []byte, at int64) (int, error) {
	if at+int64(len(p)) <= 64 {
		return f.SourceFile.ReadAt(p, at)
	}
	return 0, &os.PathError{Op: "read", Path: "old", Err: syscall.EIO}
}

// An old transcript that cannot be read is reported by every scan until it is
// read, although no message waits for it, its metadata never changes, and the
// source that needed it gets nothing new. Only that transcript is tried.
func TestClaudeRequestIndexUnreadableTranscriptStaysReported(t *testing.T) {
	blocks := map[string]func(string) (SourceFile, error){
		"open fails": func(path string) (SourceFile, error) {
			return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrPermission}
		},
		"a later part fails": func(path string) (SourceFile, error) {
			file, err := os.Open(path)
			return tornReads{file}, err
		},
	}
	ends := []string{"it can be read", "it is deleted", "a copy arrives"}
	for how, block := range blocks {
		for _, end := range ends {
			t.Run(how+"/"+end, func(t *testing.T) {
				root := t.TempDir()
				s := openIdentityService(t, root)
				old, main := claudeProjectPath(s, "old.jsonl"), claudeProjectPath(s, "main.jsonl")
				first := claudeLine{"s", "m1", "r1", 5, 1}
				writeSource(t, old, first.String())
				writeSource(t, claudeProjectPath(s, "other.jsonl"), claudeLine{"other", "o1", "q1", 5, 1}.String())
				scanFacts(t, s)
				forgetClaudeRequests(t, s)
				blocked := true
				open := func(path string) (SourceFile, error) {
					if blocked && path == old {
						return block(path)
					}
					return os.Open(path)
				}
				s.Open = open
				reads := countBodyReads(s)
				// expect makes one scan, which opens only the given files.
				expect := func(events int, failed bool, opened ...string) {
					t.Helper()
					if failed {
						scanUnread(t, s, old)
					} else {
						scanFacts(t, s)
					}
					paths := reads.take()
					slices.Sort(paths)
					if !slices.Equal(slices.Compact(slices.Clone(paths)), opened) || countPath(paths, old) > 1 {
						t.Fatalf("opened %v, want %v", paths, opened)
					}
					assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: events, claudePendingTotal: 0})
					issues, err := s.Store.SourceIssues(t.Context())
					if err != nil || (len(issues) != 0) != failed {
						t.Fatalf("recorded issues = %v, %v", issues, err)
					}
				}
				writeSource(t, main, claudeLine{"s", "m2", "r2", 6, 2}.String())
				scanUnread(t, s, old)
				reads.take()
				expect(3, true, old)
				expect(3, true, old)
				appendSource(t, main, claudeLine{"s", "m3", "r3", 7, 3}.String())
				scanUnread(t, s, old)
				reads.take()
				expect(4, true, old)
				if err := s.Store.Close(); err != nil {
					t.Fatal(err)
				}
				s = openIdentityService(t, root)
				s.Open = open
				reads = countBodyReads(s)
				expect(4, true, old)
				expect(4, true, old)
				blocked = false
				switch end {
				case "it can be read":
					expect(4, false, old)
				case "it is deleted":
					if err := os.Remove(old); err != nil {
						t.Fatal(err)
					}
					scanFacts(t, s) // It looks for the lost events in the others.
					reads.take()
				case "a copy arrives":
					// It shows what the old transcript was needed for.
					blocked = true
					writeSource(t, claudeProjectPath(s, "copy.jsonl"), first.String())
					scanUnread(t, s, old)
					reads.take()
				}
				expect(4, false)
				if end == "it is deleted" {
					return // Nothing tells what it held.
				}
				blocked = false
				appendSource(t, main, claudeLine{"s", "m4", "r1", 5, 4}.String())
				scanFacts(t, s)
				assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: 4, claudePendingTotal: 0,
					`SELECT count(*) FROM usage_events WHERE event_key='claude:s:m4'`: 0})
			})
		}
	}
}

// A transcript whose content is not recognized is known to be so. It is not
// tried again although one of its events was never checked.
func TestClaudeRequestIndexUnrecognizedTranscriptIsNotRetried(t *testing.T) {
	s := identityService(t)
	old := claudeProjectPath(s, "old.jsonl")
	writeSource(t, old, claudeLine{"s", "m1", "r1", 5, 1}.String())
	scanFacts(t, s)
	forgetClaudeRequests(t, s)
	writeSource(t, old, "{}")
	scanUnread(t, s, old)
	reads := countBodyReads(s)
	scanUnread(t, s, old)
	if paths := reads.take(); len(paths) != 0 {
		t.Fatalf("read %v again", paths)
	}
}

// A transcript may grow while it is read. If it was also rewritten in place,
// it shows nothing about the events that were counted from it, until the next
// scan reads it for itself.
func TestClaudeRequestIndexGrowingTranscript(t *testing.T) {
	first, second := claudeLine{"s", "m1", "r1", 5, 1}.String(), claudeLine{"s", "m2", "r2", 8, 2}.String()
	third, fourth := claudeLine{"s", "m3", "r3", 9, 3}.String(), claudeLine{"s", "m4", "r4", 7, 4}.String()
	for name, test := range map[string]struct {
		change  func(t *testing.T, old string)
		failed  bool
		counted int // The events in the end.
	}{
		"it only grew": {func(t *testing.T, old string) { appendSource(t, old, third) }, false, 4},
		// Every line has one width, so the old range ends where a line does.
		"rewritten lines of one width": {func(t *testing.T, old string) { writeSource(t, old, third, first, fourth) }, true, 5},
		"rewritten without its end":    {func(t *testing.T, old string) { writeSource(t, old, first, third, fourth) }, true, 5},
	} {
		t.Run(name, func(t *testing.T) {
			s := identityService(t)
			old, main := claudeProjectPath(s, "old.jsonl"), claudeProjectPath(s, "main.jsonl")
			writeSource(t, old, first, second)
			scanFacts(t, s)
			forgetClaudeRequests(t, s)
			// m6 repeats m1, and only the old transcript can tell.
			writeSource(t, main, claudeLine{"s", "m5", "r5", 6, 5}.String(), claudeLine{"s", "m6", "r1", 5, 6}.String())
			before, err := os.Stat(old)
			if err != nil {
				t.Fatal(err)
			}
			var once sync.Once
			s.afterSourceReduced = func(path string) {
				if path == main {
					once.Do(func() { test.change(t, old) })
				}
			}
			reads := countBodyReads(s)
			held := 0
			if test.failed {
				scanUnread(t, s, old)
				held = 1
			} else {
				scanFacts(t, s)
			}
			after, err := os.Stat(old)
			if err != nil || !os.SameFile(before, after) || after.Size() <= before.Size() {
				t.Fatalf("the transcript did not grow in place: %v", err)
			}
			if n := countPath(reads.take(), old); n != 1 {
				t.Fatalf("read the old transcript %d times", n)
			}
			assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: 3, claudePendingTotal: held,
				`SELECT count(*) FROM usage_claude_requests WHERE event_key IN ('claude:s:m1','claude:s:m2')`: 2 - 2*held})
			for range 2 { // The rewrite is found by the first, and what waited is decided by the second.
				if _, err := s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: test.counted, claudePendingTotal: 0,
				`SELECT count(*) FROM usage_events WHERE event_key='claude:s:m6'`: 0})
			reads.take()
			assertNoUsageChange(t, scanFacts(t, s))
			if paths := reads.take(); len(paths) != 0 {
				t.Fatalf("an unchanged scan read %v", paths)
			}
		})
	}
}

// countedReads adds up the bytes that are read from a file.
type countedReads struct {
	SourceFile
	total *atomic.Int64
}

func (f countedReads) Read(p []byte) (int, error) {
	n, err := f.SourceFile.Read(p)
	f.total.Add(int64(n))
	return n, err
}

func (f countedReads) ReadAt(p []byte, at int64) (int, error) {
	n, err := f.SourceFile.ReadAt(p, at)
	f.total.Add(int64(n))
	return n, err
}

// The checkpoint of a transcript proves the end of what was counted only. If
// an earlier line was replaced by one of the same length, its message was
// never counted. Such a transcript shows nothing about the events counted from
// it. It is read from its start by the next scan, which counts the message
// once, although its request was seen elsewhere in the meantime. A transcript
// that only grew is read as before.
func TestClaudeRequestIndexReplacedLineBeforeTheAnchor(t *testing.T) {
	for _, when := range []string{"never", "while the scan runs", "before the scan", "before the upgrade"} {
		for _, main := range []string{"a.jsonl", "z.jsonl"} {
			t.Run(when+"/"+main, func(t *testing.T) {
				s := identityService(t)
				old, main := claudeProjectPath(s, "old.jsonl"), claudeProjectPath(s, main)
				var lines []string
				for i := range 32 {
					id := fmt.Sprintf("id%02d", i)
					lines = append(lines, claudeLine{"s", id, id, 5, i}.String())
				}
				next := claudeLine{"s", "next", "next", 7, 40}.String()
				change := func() {
					if when == "never" {
						appendSource(t, old, next)
						return
					}
					replaced := strings.ReplaceAll(lines[0], "id00", "zz00")
					writeSource(t, old, append([]string{replaced}, append(slices.Clone(lines[1:]), next)...)...)
				}
				writeSource(t, old, lines...)
				scanFacts(t, s)
				before, err := os.Stat(old)
				if err != nil || before.Size() < 2*4096 {
					t.Fatalf("size=%d err=%v", before.Size(), err)
				}
				if when == "before the upgrade" {
					// An ordinary append counts what follows the checkpoint.
					change()
					scanFacts(t, s)
				}
				forgetClaudeRequests(t, s)
				repeated := "zz00"
				if when == "never" {
					repeated = "id00"
				}
				writeSource(t, main, claudeLine{"s", "new", "new", 8, 50}.String(), claudeLine{"s", "again", repeated, 5, 51}.String())
				switch when {
				case "before the scan":
					change()
				case "never", "while the scan runs":
					var once sync.Once
					s.afterSourceReduced = func(path string) {
						if path == main {
							once.Do(change)
						}
					}
				}
				discovered, err := os.Stat(old)
				if err != nil {
					t.Fatal(err)
				}
				var size atomic.Int64
				s.Open = func(path string) (SourceFile, error) {
					file, err := os.Open(path)
					if err != nil || path != old {
						return file, err
					}
					return countedReads{file, &size}, nil
				}
				reads := countBodyReads(s)
				const oldRequests = `SELECT count(*) FROM usage_claude_requests WHERE event_key GLOB 'claude:s:id*'`
				const detached = `SELECT count(*) FROM usage_events WHERE source_path GLOB 'detached:*'`
				const replays = `SELECT count(*) FROM usage_replay_pending`
				const again = `SELECT count(*) FROM usage_events WHERE event_key='claude:s:again'`
				listed := `SELECT count(*) FROM usage_claude_request_sources WHERE path='` + old + `'`
				switch {
				case when == "never":
					scanFacts(t, s)
					assertCounts(t, s, map[string]int{oldRequests: 32, listed: 1, detached: 0, replays: 0, again: 0, claudePendingTotal: 0})
				case when == "before the scan" && filepath.Base(main) == "a.jsonl":
					// The replay may still be made in this scan, which has yet to
					// publish the old transcript.
					scanUnread(t, s, old)
				default:
					scanUnread(t, s, old)
					assertCounts(t, s, map[string]int{oldRequests: 0, listed: 0, detached: 0, replays: 1, again: 0, claudePendingTotal: 1,
						`SELECT count(*) FROM usage_events WHERE event_key='claude:s:new'`: 1})
				}
				if n := countPath(reads.take(), old); when != "before the scan" && (n != 1 || size.Load() != discovered.Size()) {
					t.Fatalf("read the old transcript %d times, %d bytes of %d", n, size.Load(), discovered.Size())
				}
				size.Store(0)
				// The source that waits is decided after the replay, so at most
				// one more scan reports the transcript.
				if _, err := s.Scan(t.Context()); err != nil {
					if when == "never" || filepath.Base(main) == "z.jsonl" {
						t.Fatal(err)
					}
					scanFacts(t, s)
				}
				counts := map[string]int{`SELECT count(*) FROM usage_events`: 34, listed: 1, detached: 0, replays: 0, again: 0, claudePendingTotal: 0}
				if when != "never" {
					counts[`SELECT count(*) FROM usage_events`], counts[detached] = 35, 1
					counts[`SELECT count(*) FROM usage_events WHERE event_key='claude:s:zz00'`] = 1
				}
				assertCounts(t, s, counts)
				total := identityCount(t, s, claudeUsageTotal)
				reads.take()
				assertNoUsageChange(t, scanFacts(t, s))
				if paths := reads.take(); len(paths) != 0 {
					t.Fatalf("an unchanged scan read %v", paths)
				}
				rebuildUsage(t, s)
				assertCounts(t, s, counts)
				if got := identityCount(t, s, claudeUsageTotal); got != total {
					t.Fatalf("total after a rebuild = %d, want %d", got, total)
				}
			})
		}
	}
}

// A message before the checkpoint that repeats a request or waits for a
// decision is in the ledger, and one behind the checkpoint is new. None of
// them asks for a replay.
func TestClaudeRequestIndexReplayIsNotNeededForKnownMessages(t *testing.T) {
	s := identityService(t)
	old := claudeProjectPath(s, "old.jsonl")
	writeSource(t, old, claudeLine{"s", "m1", "r1", 5, 1}.String(), claudeLine{"s", "alias", "r1", 5, 2}.String(), claudeLine{"s", "disputed", "r1", 9, 3}.String())
	scanFacts(t, s)
	assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: 1, claudePendingTotal: 1})
	forgetClaudeRequests(t, s)
	// A message that waits for an unreadable transcript has no alias.
	identityExec(t, s, `DELETE FROM usage_correction_evidence WHERE kind='alias' AND evidence_key='claude:s:disputed'`)
	appendSource(t, old, claudeLine{"s", "m4", "r4", 6, 4}.String())
	writeSource(t, claudeProjectPath(s, "a.jsonl"), claudeLine{"s", "m5", "r5", 7, 5}.String())
	scanFacts(t, s)
	assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: 3, claudePendingTotal: 1, claudeListed: 2,
		`SELECT count(*) FROM usage_replay_pending`: 0})
}

// The replay is the only read of the transcript in the round that makes it.
func TestClaudeRequestIndexReplayReadsOnce(t *testing.T) {
	s := identityService(t)
	old := claudeProjectPath(s, "old.jsonl")
	lines := []string{claudeLine{"s", "one", "one", 5, 1}.String()}
	for i := range 32 {
		id := fmt.Sprintf("id%02d", i)
		lines = append(lines, claudeLine{"s", id, id, 5, i}.String())
	}
	writeSource(t, old, lines...)
	scanFacts(t, s)
	lines[0] = strings.ReplaceAll(lines[0], "one", "two")
	writeSource(t, old, append(lines, claudeLine{"s", "end", "end", 5, 40}.String())...)
	scanFacts(t, s)
	forgetClaudeRequests(t, s)
	writeSource(t, claudeProjectPath(s, "new.jsonl"), claudeLine{"s", "new", "new", 6, 50}.String())
	scanUnread(t, s, old)
	reads := countBodyReads(s)
	scanFacts(t, s)
	if paths := reads.take(); !slices.Equal(paths, []string{old}) {
		t.Fatalf("read %v", paths)
	}
	assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: 36, claudeListed: 2})
}

// A replay that an earlier batch asked for is in the plan of the next batch,
// but not in the inventory of the round. The source stays unread, and the
// session index can still read it in that batch.
func TestClaudeRequestIndexReplayRequestedDuringTheRound(t *testing.T) {
	s := identityService(t)
	path := claudeProjectPath(s, "old.jsonl")
	writeSource(t, path, claudeLine{"s", "m1", "r1", 5, 1}.String())
	scanFacts(t, s)
	inventory, err := s.Inventory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	markClaudeReplay(t, s, path)
	batch := New(s.Store, s.Home)
	batch.CoverageBatch, batch.PreparedSources = true, inventory.sources()
	coordinator := ingest.NewCoordinator(batch.PreparedSources, ingest.Options{RequirePlans: true})
	defer coordinator.Close()
	batch.Coordinator = coordinator
	plan, err := batch.PlanForCoordinator(t.Context(), coordinator)
	if err != nil || !slices.Contains(plan.Mutated, path) || len(inventory.Mutated) != 0 {
		t.Fatalf("plan=%v inventory=%v err=%v", plan.Mutated, inventory.Mutated, err)
	}
	if err := coordinator.Plan(path, ingest.ConsumerSession, ingest.ReadRange{End: inventory.Entries[0].Size}); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.Seal(ingest.ConsumerSession); err != nil {
		t.Fatal(err)
	}
	if _, err := batch.ScanInventory(t.Context(), inventory); err != nil {
		t.Fatal(err)
	}
	coordinator.Start(t.Context())
	snapshot, shared, err := coordinator.Snapshot(t.Context(), path, ingest.ConsumerSession)
	if err != nil || !shared || len(snapshot.Records) != 1 {
		t.Fatalf("session read %d records, shared=%t: %v", len(snapshot.Records), shared, err)
	}
	const replays = `SELECT count(*) FROM usage_replay_pending`
	assertCounts(t, s, map[string]int{replays: 1})
	scanFacts(t, s)
	assertCounts(t, s, map[string]int{replays: 0, `SELECT count(*) FROM usage_events`: 1})
}

// The replay of a source can be asked for after its append was planned and
// before it is read. It is then read from its start in the same scan.
func TestClaudeRequestIndexReplayRequestedAfterThePlan(t *testing.T) {
	s := identityService(t)
	path := claudeProjectPath(s, "old.jsonl")
	writeSource(t, path, claudeLine{"s", "m1", "r1", 5, 1}.String())
	scanFacts(t, s)
	appendSource(t, path, claudeLine{"s", "m2", "r2", 6, 2}.String())
	sources, err := s.Sources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s.PreparedSources = sources
	s.Coordinator = ingest.NewCoordinator(sources, ingest.Options{RequirePlans: true})
	defer s.Coordinator.Close()
	inventory, err := s.PlanForCoordinator(t.Context(), s.Coordinator)
	if err != nil || !slices.Contains(inventory.Appended, path) {
		t.Fatalf("appended=%v err=%v", inventory.Appended, err)
	}
	s.Coordinator.Skip(path, ingest.ConsumerSession)
	if err := s.Coordinator.Seal(ingest.ConsumerSession); err != nil {
		t.Fatal(err)
	}
	markClaudeReplay(t, s, path)
	s.Coordinator.Start(t.Context())
	if _, err := s.ScanInventory(t.Context(), inventory); err != nil {
		t.Fatal(err)
	}
	assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: 2, `SELECT count(*) FROM usage_replay_pending`: 0, claudeListed: 1})
}

// A canceled check ends the scan. It is no unreadable transcript.
func TestClaudeRequestIndexCanceledCheckStoresNothing(t *testing.T) {
	s := identityService(t)
	old := claudeProjectPath(s, "old.jsonl")
	writeSource(t, old, claudeLine{"s", "m1", "r1", 5, 1}.String())
	scanFacts(t, s)
	forgetClaudeRequests(t, s)
	writeSource(t, claudeProjectPath(s, "new.jsonl"), claudeLine{"s", "m2", "r1", 5, 2}.String(), claudeLine{"s", "m3", "r3", 6, 3}.String())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.Open = func(path string) (SourceFile, error) {
		if path == old {
			cancel()
		}
		return os.Open(path)
	}
	if _, err := s.Scan(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("scan = %v", err)
	}
	assertRequestRows(t, s)
	assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: 1, claudePendingTotal: 0, claudeListed: 0})
	s.Open = nil
	scanFacts(t, s)
	assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: 2, claudePendingTotal: 0, claudeListed: 2})
}

// A large source is published in blocks unless one of its messages may repeat
// a request, at its end too. What it showed about older events commits with
// its checkpoint, whether or not there were blocks before.
func TestClaudeRequestIndexInterruptedLargeSource(t *testing.T) {
	invalid := strings.Replace(claudeLine{"s", "bad", "bad", 5, 3}.String(), "2026-12-20T", "invalidT", 1)
	for name, tc := range map[string]struct {
		last   claudeLine
		unread bool
		prefix int
	}{
		"independent":                     {claudeLine{"s", "last", "r-last", 5, 2}, false, writeTxRows},
		"the last repeats a request":      {claudeLine{"s", "last", "r", 5, 2}, false, 0},
		"the last is held":                {claudeLine{"s", "last", "r", 5, 2}, true, 0},
		"the last disputes the old event": {claudeLine{"s", "last", "r", 6, 2}, false, 0},
	} {
		for _, fault := range []string{"checkpoint", "record"} {
			t.Run(name+"/"+fault, func(t *testing.T) {
				s := identityService(t)
				old, large := claudeProjectPath(s, "old.jsonl"), claudeProjectPath(s, "z.jsonl")
				writeSource(t, old, claudeLine{"s", "m1", "r", 5, 1}.String(), claudeLine{"s", "bare", "", 8, 1}.String())
				scanFacts(t, s)
				forgetClaudeRequests(t, s)
				if tc.unread {
					s.Open = func(path string) (SourceFile, error) {
						if path == old {
							return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrPermission}
						}
						return os.Open(path)
					}
				}
				var lines []string
				for i := range writeTxRows + 3 {
					id := fmt.Sprint("f", i)
					lines = append(lines, claudeLine{"s", id, id, 1, i}.String())
				}
				lines = append(lines, tc.last.String())
				if fault == "record" {
					writeSource(t, large, append(slices.Clone(lines), invalid)...)
				} else {
					writeSource(t, large, lines...)
					identityExec(t, s, `CREATE TRIGGER reject BEFORE INSERT ON usage_source_files BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`)
				}
				if _, err := s.Scan(t.Context()); err == nil || ingest.IsSourceReadError(err) {
					t.Fatalf("scan = %v, want the synthetic failure", err)
				}
				assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: 2 + tc.prefix, claudeListed: 0, claudeCheckpointSQL: 1,
					`SELECT count(*) FROM usage_claude_requests WHERE event_key='claude:s:m1'`: 0,
					`SELECT count(*) FROM usage_claude_requests`:                               tc.prefix, `SELECT count(*) FROM usage_correction_evidence`: 0})
				if fault == "record" {
					writeSource(t, large, lines...)
				} else {
					identityExec(t, s, `DROP TRIGGER reject`)
				}
				s.Open = nil
				scanFacts(t, s)
				counted, pending := 0, 0
				if tc.last.request == "r-last" {
					counted = 1
				}
				if tc.last.output == 6 {
					pending = 1
				}
				assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: 2 + writeTxRows + 3 + counted, claudePendingTotal: pending, claudeListed: 2})
			})
		}
	}
}

// Reading an old transcript once must settle it, also when its checkpoint
// names no format, or when the path still has events of an older generation.
func TestClaudeRequestIndexOldTranscriptIsReadOnce(t *testing.T) {
	bare := claudeLine{"s", "bare", "", 5, 1}
	for name, tc := range map[string]struct {
		prepare  func(t *testing.T, s *Service, old string)
		listed   bool
		detached int
	}{
		// Its revision needs no replay, but its checkpoint is not one of a
		// transcript and proves nothing about it.
		"the format of model calls": {func(t *testing.T, s *Service, old string) {
			identityExec(t, s, `UPDATE usage_source_files SET format_id=?,parser_version=1 WHERE path=?`, ingest.FormatClaudeModelCalls, old)
		}, false, 0},
		"no format": {func(t *testing.T, s *Service, old string) {
			identityExec(t, s, `UPDATE usage_source_files SET format_id=''`)
		}, true, 0},
		"no format, a removed message": {func(t *testing.T, s *Service, old string) {
			identityExec(t, s, `UPDATE usage_source_files SET format_id=''`)
			identityExec(t, s, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,output_tokens,source_path,source_offset)
			  VALUES('claude:s:removed','claude','s','removed','2026-12-20T11:00:00Z','m',9,?,1)`, old)
		}, true, 1},
		// Its end is not read, so it stays unproven.
		"no format, an unfinished end": {func(t *testing.T, s *Service, old string) {
			writeTornSource(t, old, bare)
			scanFacts(t, s)
			forgetClaudeRequests(t, s)
			identityExec(t, s, `UPDATE usage_source_files SET format_id=''`)
		}, false, 0},
		// A format that no longer resolves replays its source, which reads it
		// from its start.
		"another format": {func(t *testing.T, s *Service, old string) {
			identityExec(t, s, `UPDATE usage_source_files SET format_id='synthetic'`)
		}, true, 0},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			s := openIdentityService(t, root)
			old, main := claudeProjectPath(s, "old.jsonl"), claudeProjectPath(s, "z.jsonl")
			writeSource(t, old, bare.String())
			scanFacts(t, s)
			forgetClaudeRequests(t, s)
			tc.prepare(t, s, old)
			before := identityCount(t, s, `SELECT count(*) FROM usage_events`)
			opens := 0
			writeSource(t, main)
			for round := range 3 {
				reads := countBodyReads(s)
				id := fmt.Sprint("n", round)
				appendSource(t, main, claudeLine{"s", id, id, 6 + round, 2}.String())
				scanFacts(t, s)
				opens += countPath(reads.take(), old)
				if err := s.Store.Close(); err != nil {
					t.Fatal(err)
				}
				s = openIdentityService(t, root)
			}
			listed := identityCount(t, s, `SELECT count(*) FROM usage_claude_request_sources WHERE path=?`, old) == 1
			if listed != tc.listed || listed && opens != 1 {
				t.Fatalf("listed=%t after %d reads", listed, opens)
			}
			assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: before + 3, claudePendingTotal: 0,
				`SELECT count(*) FROM usage_events WHERE source_path GLOB 'detached:claude:*'`: tc.detached})
			if tc.detached == 1 {
				assertEvidence(t, s, "s", map[string]claudeRequestState{"bare": claudeRequestAbsent, "removed": claudeRequestUnchecked,
					"n0": claudeRequestKnown, "n1": claudeRequestKnown, "n2": claudeRequestKnown})
			}
		})
	}
}

// The bytes read only to check older messages are measured.
func TestClaudeRequestIndexMeasuresTheCheckOfAnOldTranscript(t *testing.T) {
	s := identityService(t)
	old := claudeProjectPath(s, "old.jsonl")
	lines := make([]string, 0, 40)
	for i := range 40 {
		lines = append(lines, claudeLine{"s", fmt.Sprint("m", i), fmt.Sprint("r", i), i + 1, i}.String())
	}
	writeSource(t, old, lines...)
	scanFacts(t, s)
	forgetClaudeRequests(t, s)
	identityExec(t, s, `UPDATE usage_source_files SET parser_version=17`)
	info, err := os.Stat(old)
	if err != nil {
		t.Fatal(err)
	}
	s.Metrics = &ingest.Metrics{}
	writeSource(t, claudeProjectPath(s, "new.jsonl"), claudeLine{"s", "n", "new", 5, 50}.String())
	reads := countBodyReads(s)
	scanFacts(t, s)
	if n := countPath(reads.take(), old); n != 1 {
		t.Fatalf("the old transcript was read %d times", n)
	}
	first := ingestCounts(s.Metrics)
	if first["verification_read_bytes"] < info.Size() {
		t.Fatalf("checking %d bytes was measured as %v", info.Size(), first)
	}
	scanFacts(t, s)
	if again := ingestCounts(s.Metrics); !maps.Equal(again, first) {
		t.Fatalf("an unchanged scan read %v after %v", again, first)
	}
}

// A message whose request another event counts stays associated with it, so
// the result does not depend on how scans split its records.
func TestClaudeRequestIndexKeepsTheAssociationOfASkippedMessage(t *testing.T) {
	first, again := claudeLine{"s", "m1", "r1", 5, 1}, claudeLine{"s", "m2", "r1", 5, 2}
	for name, tc := range map[string]struct {
		output, pending int
	}{"same counts": {5, 0}, "other counts": {9, 1}} {
		late := claudeLine{"s", "m2", "", tc.output, 3} // The request is on an earlier record only.
		for split, run := range map[string]func(t *testing.T, s *Service, root string) *Service{
			"one capture": func(t *testing.T, s *Service, _ string) *Service {
				writeSource(t, claudeProjectPath(s, "s.jsonl"), first.String(), again.String(), late.String())
				return s
			},
			"appends": func(t *testing.T, s *Service, _ string) *Service {
				writeSource(t, claudeProjectPath(s, "s.jsonl"), first.String())
				for _, line := range []claudeLine{again, late} {
					scanFacts(t, s)
					appendSource(t, claudeProjectPath(s, "s.jsonl"), line.String())
				}
				return s
			},
			"a restart": func(t *testing.T, s *Service, root string) *Service {
				writeSource(t, claudeProjectPath(s, "s.jsonl"), first.String(), again.String())
				scanFacts(t, s)
				if err := s.Store.Close(); err != nil {
					t.Fatal(err)
				}
				s = openIdentityService(t, root)
				appendSource(t, claudeProjectPath(s, "s.jsonl"), late.String())
				return s
			},
			"another file": func(t *testing.T, s *Service, _ string) *Service {
				writeSource(t, claudeProjectPath(s, "s.jsonl"), first.String(), again.String())
				scanFacts(t, s)
				writeSource(t, claudeProjectPath(s, "z.jsonl"), late.String())
				return s
			},
		} {
			t.Run(name+"/"+split, func(t *testing.T) {
				root := t.TempDir()
				s := run(t, openIdentityService(t, root), root)
				scanFacts(t, s)
				want := map[string]int{claudeUsageTotal: 20, claudePendingTotal: tc.pending, `SELECT count(*) FROM usage_events`: 1,
					`SELECT count(*) FROM usage_correction_evidence WHERE kind='alias' AND evidence_key='claude:s:m2' AND canonical_key='claude:s:m1'`: 1}
				assertCounts(t, s, want)
				assertNoUsageChange(t, rebuildUsage(t, s))
				assertCounts(t, s, want)
				// A message that never had a request is counted on its own.
				appendSource(t, claudeProjectPath(s, "s.jsonl"), claudeLine{"s", "bare", "", 5, 4}.String())
				scanFacts(t, s)
				appendSource(t, claudeProjectPath(s, "s.jsonl"), claudeLine{"s", "bare", "", 6, 5}.String())
				scanFacts(t, s)
				want[claudeUsageTotal], want[`SELECT count(*) FROM usage_events`] = 41, 2
				assertCounts(t, s, want)
			})
		}
	}
}

// Events of two generations leave one path with their own evidence, and a
// recovered one updates only itself.
func TestClaudeRequestIndexDetachedGenerationsKeepTheirEvidence(t *testing.T) {
	s := identityService(t)
	path := claudeProjectPath(s, "s.jsonl")
	a, b, numbered := claudeLine{"s", "a", "", 1, 1}, claudeLine{"s", "b", "", 2, 2}, claudeLine{"s", "n", "rn", 3, 3}
	last := claudeLine{"s", "c", "rc", 4, 4}
	writeSource(t, path, a.String())
	scanFacts(t, s)
	forgetClaudeRequests(t, s) // a was counted before requests were recorded.
	writeSource(t, path, b.String(), numbered.String())
	scanFacts(t, s)
	writeSource(t, path, last.String())
	scanFacts(t, s)
	total := identityCount(t, s, claudeUsageTotal)
	if total != 4*15+10 {
		t.Fatalf("rewrites withdrew usage: %d", total)
	}
	want := map[string]claudeRequestState{"a": claudeRequestUnchecked, "b": claudeRequestAbsent, "n": claudeRequestKnown, "c": claudeRequestKnown}
	assertEvidence(t, s, "s", want)
	assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events WHERE source_path GLOB 'detached:claude:*'`: 3,
		`SELECT count(*) FROM usage_claude_request_sources WHERE path GLOB 'detached:*'`: 0})

	copy := claudeProjectPath(s, "copy.jsonl")
	writeSource(t, copy, a.String())
	assertNoUsageCount(t, s, total)
	want["a"] = claudeRequestAbsent
	assertEvidence(t, s, "s", want)
	assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events WHERE source_path GLOB 'detached:claude:*'`: 2})
	// Gone sources keep their usage and what was known about it.
	for _, gone := range []string{path, copy} {
		if err := os.Remove(gone); err != nil {
			t.Fatal(err)
		}
	}
	assertNoUsageCount(t, s, total)
	assertEvidence(t, s, "s", want)
	writeSource(t, path, a.String(), b.String(), numbered.String(), last.String())
	assertNoUsageCount(t, s, total)
	assertNoUsageChange(t, rebuildUsage(t, s))
	assertNoUsageCount(t, s, total)
	assertEvidence(t, s, "s", want)
}

func assertNoUsageCount(t *testing.T, s *Service, total int) {
	t.Helper()
	if changes := scanFacts(t, s); changes["imported"] != 0 {
		t.Fatalf("counted usage again: %v", changes)
	}
	assertCounts(t, s, map[string]int{claudeUsageTotal: total, claudePendingTotal: 0})
}

// The raised revision reads no source again by itself. A marked source is read
// in full once, alone, and counts nothing twice.
func TestClaudeRequestIndexUpgradeReplaysOnlyMarkedSources(t *testing.T) {
	s := identityService(t)
	var paths []string
	for _, session := range []string{"a", "b", "c"} {
		path := claudeProjectPath(s, session+".jsonl")
		writeSource(t, path, claudeLine{session, "m1", "r1", 5, 1}.String(), claudeLine{session, "m2", "r2", 6, 2}.String())
		paths = append(paths, path)
	}
	scanFacts(t, s)
	before := storedUsage(t, s)
	forgetClaudeRequests(t, s)
	reads := countBodyReads(s)
	assertNoUsageChange(t, scanFacts(t, s))
	if paths := reads.take(); len(paths) != 0 {
		t.Fatalf("the upgrade read %v", paths)
	}
	assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_claude_requests`: 0, `SELECT count(*) FROM usage_source_files WHERE parser_version=16`: 3})
	markClaudeReplay(t, s, paths[1])
	assertNoUsageChange(t, scanFacts(t, s))
	if read := reads.take(); len(read) == 0 || countPath(read, paths[1]) != len(read) {
		t.Fatalf("the replay read %v", read)
	}
	assertRequestRows(t, s, requestRow("b", "r1", "assistant", "claude:b:m1"), requestRow("b", "r2", "assistant", "claude:b:m2"))
	assertNoUsageChange(t, scanFacts(t, s))
	if read := reads.take(); len(read) != 0 {
		t.Fatalf("the finished replay was repeated: %v", read)
	}
	after := storedUsage(t, s)
	if !slices.Equal(after["usage_events"], before["usage_events"]) {
		t.Fatalf("the upgrade changed events:\n%v\n%v", before["usage_events"], after["usage_events"])
	}
}

// A failed publication leaves neither usage nor evidence of it.
func TestClaudeRequestIndexCommitsWithItsUsage(t *testing.T) {
	for _, table := range []string{"usage_claude_requests", "usage_claude_request_sources", "usage_source_files"} {
		t.Run(table, func(t *testing.T) {
			s := identityService(t)
			writeSource(t, claudeProjectPath(s, "s.jsonl"), claudeLine{"s", "m1", "r1", 5, 1}.String())
			identityExec(t, s, `CREATE TRIGGER reject BEFORE INSERT ON `+table+` BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`)
			if _, err := s.Scan(t.Context()); err == nil {
				t.Fatal("scan hid the failure")
			}
			none := map[string]int{`SELECT count(*) FROM usage_events`: 0, `SELECT count(*) FROM usage_claude_requests`: 0,
				`SELECT count(*) FROM usage_claude_request_sources`: 0, claudeCheckpointSQL: 0}
			assertCounts(t, s, none)
			identityExec(t, s, `DROP TRIGGER reject`)
			scanFacts(t, s)
			for query := range none {
				none[query] = 1
			}
			assertCounts(t, s, none)
		})
	}
}

func TestClaudeRequestIndexCallKeyEncoding(t *testing.T) {
	seen := map[string]bool{}
	for _, pair := range [][2]string{{"s", "r"}, {"s:r", "x"}, {"s", "r:x"}, {"会话", "请求"}, {"s", "claude-call:"}, {"a/b+c", "?>~"}} {
		key, ok := ingest.ClaudeCallKey(pair[0], pair[1])
		if !ok || seen[key] || strings.Count(key, ":") != 2 || strings.ContainsAny(key, "=+/") {
			t.Errorf("key of %q = %q, %t", pair, key, ok)
		}
		seen[key] = true
		family := ingest.DefaultRegistry().UsageFamily(ingest.FactIdentity{Client: sourceid.Claude, EventKey: key})
		if family.Name != "claude-call" || family.Stability != ingest.StableKey || claudeRequestOwner(key) != claudeCompactOwner {
			t.Errorf("%q belongs to %+v", key, family)
		}
	}
	if key, _ := ingest.ClaudeCallKey("s1", "req_1"); key != "claude-call:czE:cmVxXzE" {
		t.Errorf("encoding changed: %q", key)
	}
	for _, pair := range [][2]string{{"", "r"}, {"s", ""}, {"\xff", "r"}, {"s", "\xff"}} {
		if key, ok := ingest.ClaudeCallKey(pair[0], pair[1]); ok || key != "" {
			t.Errorf("accepted %q as %q", pair, key)
		}
	}
	// A message ID that looks like a call stays a message.
	if claudeRequestOwner("claude:s:claude-call:x") != claudeAssistantOwner {
		t.Error("a message key was taken for a call")
	}
}

// A held source records nothing about requests either, on both publication
// paths. Once admitted it is counted as if it had not been held.
func TestClaudeRequestIndexHeldSourceRecordsNothing(t *testing.T) {
	for name, filler := range map[string]int{"one transaction": 0, "blocks": writeTxRows + 40} {
		t.Run(name, func(t *testing.T) {
			s := identityService(t)
			old, main := claudeProjectPath(s, "old.jsonl"), claudeProjectPath(s, "z.jsonl")
			writeSource(t, old, claudeLine{"s", "m1", "r1", 5, 1}.String())
			scanFacts(t, s)
			forgetClaudeRequests(t, s)
			lines := []string{claudeLine{"s", "m2", "r1", 5, 2}.String(), claudeLine{"s", "m3", "r3", 6, 3}.String()}
			for i := range filler {
				lines = append(lines, claudeLine{"s", fmt.Sprintf("f%d", i), fmt.Sprintf("fr%d", i), 1, i}.String())
			}
			writeSource(t, main, lines...)
			decision := HoldSource
			s.Admission = func(_ context.Context, _ *sql.Tx, claim SourceClaim) (SourceAdmission, error) {
				if claim.Key.Stored != main {
					return AdmitSource, nil
				}
				return decision, nil
			}
			scanFacts(t, s)
			if !slices.Equal(s.HeldSources(), []string{main}) {
				t.Fatalf("held %v", s.HeldSources())
			}
			assertRequestRows(t, s)
			assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: 1, claudeListed: 0, claudeCheckpointSQL: 1,
				`SELECT count(*) FROM usage_correction_evidence`: 0})
			decision = AdmitSource
			scanFacts(t, s)
			assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: 2 + filler, claudeListed: 2, claudePendingTotal: 0,
				`SELECT count(*) FROM usage_events WHERE event_key='claude:s:m2'`: 0, `SELECT count(*) FROM usage_claude_requests`: 2 + filler})
		})
	}
}

// A message that can be decided now is in the plan of a round, and the batch
// cut from that plan decides it.
func TestClaudeRequestIndexDueReplayIsPartOfThePlan(t *testing.T) {
	s := identityService(t)
	old, main := claudeProjectPath(s, "old.jsonl"), claudeProjectPath(s, "z.jsonl")
	writeSource(t, old, claudeLine{"s", "m1", "r0", 5, 1}.String())
	scanFacts(t, s)
	forgetClaudeRequests(t, s)
	blocked := true
	s.Open = func(path string) (SourceFile, error) {
		if blocked && path == old {
			return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrPermission}
		}
		return os.Open(path)
	}
	writeSource(t, main, claudeLine{"s", "m2", "r1", 5, 2}.String())
	scanUnread(t, s, old)
	scanUnread(t, s, old)
	assertCounts(t, s, map[string]int{claudePendingTotal: 1, `SELECT count(*) FROM usage_events`: 1})
	blocked = false
	sources, err := s.Sources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s.PreparedSources, s.CoverageBatch = sources, true
	plan, err := s.PlanSources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !plan.NeedsBody(main) || !slices.Contains(plan.Inventory.Mutated, main) {
		t.Fatalf("the plan leaves out a due source: %v", plan.Inventory.Mutated)
	}
	s.Coordinator = ingest.NewCoordinator(sources, ingest.Options{RequirePlans: true})
	defer s.Coordinator.Close()
	batch, err := plan.PlanForCoordinator(t.Context(), s.Coordinator, []string{old, main}, true)
	if err != nil || !slices.Contains(batch.Mutated, main) {
		t.Fatalf("batch=%v err=%v", batch.Mutated, err)
	}
	for _, path := range []string{old, main} {
		s.Coordinator.Skip(path, ingest.ConsumerSession)
	}
	if err := s.Coordinator.Seal(ingest.ConsumerSession); err != nil {
		t.Fatal(err)
	}
	s.Coordinator.Start(t.Context())
	if _, err := s.ScanInventory(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	assertCounts(t, s, map[string]int{claudePendingTotal: 0, `SELECT count(*) FROM usage_events`: 2})
}

// A promoted replay was sealed with its whole source, so the usage consumer
// shares the read of the session consumer.
func TestClaudeRequestIndexPromotedReplaySharesItsRead(t *testing.T) {
	s := identityService(t)
	path := claudeProjectPath(s, "old.jsonl")
	writeSource(t, path, claudeLine{"s", "m1", "r1", 5, 1}.String())
	scanFacts(t, s)
	markClaudeReplay(t, s, path)
	sources, err := s.Sources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s.PreparedSources, s.CoverageBatch = sources, true
	plan, err := s.PlanSources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plan.PromoteReplay(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	s.Metrics = &ingest.Metrics{}
	s.Coordinator = ingest.NewCoordinator(sources, ingest.Options{RequirePlans: true})
	defer s.Coordinator.Close()
	batch, err := plan.PlanForCoordinator(t.Context(), s.Coordinator, []string{path}, true)
	if err != nil {
		t.Fatal(err)
	}
	s.Coordinator.Skip(path, ingest.ConsumerSession)
	if err := s.Coordinator.Seal(ingest.ConsumerSession); err != nil {
		t.Fatal(err)
	}
	s.Coordinator.Start(t.Context())
	if _, err := s.ScanInventory(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	if read := ingestCounts(s.Metrics)["plain_read_bytes"]; read != 0 {
		t.Fatalf("the usage consumer read %d bytes by itself", read)
	}
	assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_replay_pending`: 0, `SELECT count(*) FROM usage_events`: 1})
}
