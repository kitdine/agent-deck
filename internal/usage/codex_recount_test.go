package usage

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/telemetry"
)

// recountScan publishes real transcripts and receives real telemetry, and
// checks after every step that usage never fell and that every response
// without tokens can still be restored.
type recountScan struct {
	t     *testing.T
	s     *Service
	lines map[string][]string
	total int
}

const recountCounted = `SELECT COALESCE(sum(input_tokens+output_tokens),0) FROM usage_events WHERE client='codex'`

var recountLater = time.Date(2026, 11, 13, 1, 0, 0, 0, time.UTC)

func newRecountScan(t *testing.T) *recountScan {
	t.Helper()
	r := &recountScan{t: t, s: codexTreeService(t), lines: map[string][]string{}}
	r.s.Now = func() time.Time { return recountLater }
	identityExec(t, r.s, `INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES('later',1,'2026-11-13T00:00:00Z',0,'complete')`)
	return r
}

func recountRollout(s *Service, thread string) string {
	return treePath(s, "rollout-2026-11-12T03-00-00-"+thread)
}

// recountRequest is a request whose output count is always the same, so its
// input count alone names the bucket.
func recountRequest(name string, input, cached int64, second int) treeRequest {
	at := time.Date(2026, 11, 12, 3, 0, second, 0, time.UTC)
	return treeRequest{response: name, turn: "origin", model: "gpt-5.4", input: input, cached: cached, output: 10,
		observed: at.Format(time.RFC3339Nano), received: at.Add(time.Second).Format(time.RFC3339Nano), logged: at.Format(time.RFC3339Nano)}
}

func (r *recountScan) write(thread string, meta string, lines ...string) {
	r.t.Helper()
	if len(r.lines[thread]) == 0 {
		r.lines[thread] = []string{meta}
	}
	r.lines[thread] = append(r.lines[thread], lines...)
	writeSource(r.t, recountRollout(r.s, thread), r.lines[thread]...)
	r.scan()
}

// bind opens a run that covers the transcripts of both threads.
func (r *recountScan) bind(threads ...string) {
	r.t.Helper()
	identityExec(r.t, r.s, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact,ambiguity_reason)
		VALUES(82,'codex','official','1','2026-11-10T00:00:00Z','2026-11-14T00:00:00Z',1,'')`)
	for _, thread := range threads {
		if thread == treeParent {
			r.write(thread, treeMeta(r.t, thread, thread, nil))
		} else {
			r.write(thread, treeReviewMeta(r.t, thread, treeParent))
		}
		identityExec(r.t, r.s, `INSERT INTO usage_run_sources(run_id,path,start_offset,start_hash,end_offset,end_hash) VALUES(82,?,0,'start',1000000,'end')`, recountRollout(r.s, thread))
	}
}

func (r *recountScan) execute(thread string, requests ...treeRequest) {
	r.t.Helper()
	var lines []string
	for _, request := range requests {
		lines = append(lines, treeReviewExecution(r.t, thread, treeParent, request)...)
	}
	r.write(thread, treeReviewMeta(r.t, thread, treeParent), lines...)
}

func (r *recountScan) project(requests ...treeRequest) {
	r.t.Helper()
	var lines []string
	for _, request := range requests {
		lines = append(lines, treeReviewProjection(r.t, request))
	}
	r.write(treeParent, treeMeta(r.t, treeParent, treeParent, nil), lines...)
}

func (r *recountScan) observe(thread string, requests ...treeRequest) {
	r.t.Helper()
	for _, request := range requests {
		treeObserve(r.t, r.s, thread, request)
	}
	r.settle()
}

func (r *recountScan) scan() {
	r.t.Helper()
	scanFacts(r.t, r.s)
	r.check()
}

func (r *recountScan) settle() store.TelemetrySettleResult {
	r.t.Helper()
	result, err := r.s.Store.SettleTelemetry(r.t.Context(), recountLater, telemetry.SettleAfter)
	if err != nil {
		r.t.Fatal(err)
	}
	r.check()
	return result
}

func (r *recountScan) dump() string {
	return strings.Join(slices.Concat(
		tableRows(r.t, r.s, `SELECT 'event',substr(event_key,1,30),session_id,input_tokens,cached_input_tokens,json_extract(facts_json,'$.codex_rollout.scope'),
			json_extract(facts_json,'$.codex_rollout.counted_by'),json_extract(facts_json,'$.codex_rollout.held'),json_extract(facts_json,'$.codex_rollout.warning')
			FROM usage_events LEFT JOIN usage_request_facts USING(event_key)`),
		tableRows(r.t, r.s, `SELECT 'seat',* FROM codex_recount_seats`),
		tableRows(r.t, r.s, `SELECT 'observation',observation_key,thread_id,input_tokens,cached_tokens,state,reason FROM telemetry_observations`),
		tableRows(r.t, r.s, `SELECT 'missing',* FROM codex_recount_shortfalls`),
		tableRows(r.t, r.s, `SELECT 'pending',candidate_key,source_path FROM usage_correction_evidence WHERE kind='pending'`),
		tableRows(r.t, r.s, `SELECT 'thread',* FROM codex_recount_threads`)), "\n")
}

func (r *recountScan) check() {
	r.t.Helper()
	total := identityCount(r.t, r.s, recountCounted)
	if total < r.total {
		r.t.Fatalf("usage fell from %d to %d\n%s", r.total, total, r.dump())
	}
	r.total = total
	tx, err := r.s.Store.DB.Begin()
	if err != nil {
		r.t.Fatal(err)
	}
	defer tx.Rollback()
	if err := store.ValidateCodexRecount(r.t.Context(), tx); err != nil {
		r.t.Fatalf("%v\n%s", err, r.dump())
	}
	if n := identityCount(r.t, r.s, `SELECT count(*) FROM usage_request_facts WHERE json_extract(facts_json,'$.codex_rollout.warning')='session_tree_response_conflict'`); n != 0 {
		r.t.Fatalf("%d responses conflict\n%s", n, r.dump())
	}
}

func (r *recountScan) want(total int, query string, count int) {
	r.t.Helper()
	if r.total != total {
		r.t.Fatalf("total %d, want %d\n%s", r.total, total, r.dump())
	}
	if n := identityCount(r.t, r.s, query); n != count {
		r.t.Fatalf("%s = %d, want %d\n%s", query, n, count, r.dump())
	}
}

const (
	recountCovered = `SELECT count(*) FROM codex_recount_seats WHERE counted_by<>''`
	recountHeld    = `SELECT count(*) FROM codex_recount_seats WHERE held=1`
	recountPending = `SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'`
)

// ledger is what a repeated scan has to leave alone.
func (r *recountScan) ledger() []string {
	return slices.Concat(tableRows(r.t, r.s, `SELECT event_key,session_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,cache_write_tokens,facts_json
		FROM usage_events LEFT JOIN usage_request_facts USING(event_key) WHERE client='codex' ORDER BY event_key`),
		tableRows(r.t, r.s, `SELECT event_key,run_id FROM usage_run_bindings ORDER BY event_key`),
		tableRows(r.t, r.s, `SELECT * FROM codex_recount_seats ORDER BY digest`),
		tableRows(r.t, r.s, `SELECT observation_key,state,reason FROM telemetry_observations ORDER BY observation_key`))
}

// again reads everything a second time, by a scan and by a rebuild.
func (r *recountScan) again() {
	r.t.Helper()
	before := r.ledger()
	r.scan()
	r.settle()
	if after := r.ledger(); !slices.Equal(after, before) {
		r.t.Fatalf("a repeated scan changed\n%s\nto\n%s", strings.Join(before, "\n"), strings.Join(after, "\n"))
	}
	if _, warnings, err := r.s.Rebuild(r.t.Context()); err != nil || len(warnings) != 0 {
		r.t.Fatalf("rebuild: %v %v", warnings, err)
	}
	r.settle()
	if after := r.ledger(); !slices.Equal(after, before) {
		r.t.Fatalf("a rebuild changed\n%s\nto\n%s", strings.Join(before, "\n"), strings.Join(after, "\n"))
	}
}

func recountOrders(events string) []string {
	if len(events) < 2 {
		return []string{events}
	}
	var out []string
	for i := range events {
		for _, rest := range recountOrders(events[:i] + events[i+1:]) {
			out = append(out, events[i:i+1]+rest)
		}
	}
	return out
}

// One request as telemetry, as its own execution and as the projection in its
// parent, in every order. It is counted once after every step.
func TestCodexLedgerRequestOrders(t *testing.T) {
	for _, otherDay := range []bool{false, true} {
		for _, events := range []string{"OEG", "OG", "OE"} {
			for _, order := range recountOrders(events) {
				t.Run(fmt.Sprintf("other day=%t/%s", otherDay, order), func(t *testing.T) {
					r := newRecountScan(t)
					r.bind(treeChild, treeParent)
					seen := recountRequest("one", 1000, 200, 5)
					logged := seen
					if otherDay {
						logged.logged = "2026-11-11T23:59:59Z"
					}
					for _, event := range order {
						switch event {
						case 'O':
							r.observe(treeChild, seen)
						case 'E':
							r.execute(treeChild, logged)
							r.settle()
						case 'G':
							r.project(logged)
							r.settle()
						}
						// The projection alone does not tell that the telemetry is of the
						// same request, so whatever came first keeps counting.
						if r.total != 1010 {
							t.Fatalf("after %c: %d\n%s", event, r.total, r.dump())
						}
						if status, err := r.s.Store.CodexRecountStatus(t.Context(), recountLater); err != nil || len(status.Stops) != 0 {
							t.Fatalf("status %+v %v", status, err)
						}
					}
					r.want(1010, recountPending, 0)
					// A response that was ever seen as a projection stays one.
					r.want(1010, `SELECT count(*) FROM codex_recount_seats WHERE projected=1`, strings.Count(order, "G"))
					// The rollout holds the usage unless the telemetry was first and
					// the next record was not an execution equal to it.
					byTelemetry := order[0] == 'O' && (otherDay || order[1] == 'G')
					r.want(1010, `SELECT count(*) FROM usage_events WHERE event_key GLOB 'otel:*'`, map[bool]int{true: 1}[byTelemetry])
					if strings.Contains(order, "E") {
						key := codexResponsePrefix + codexDigest("one") + ":"
						if n := identityCount(t, r.s, `SELECT count(*) FROM usage_events JOIN usage_request_facts USING(event_key)
							WHERE instr(event_key,?)=1 AND session_id=? AND json_extract(facts_json,'$.codex_rollout.scope')='execution'`, key, treeChild); n != 1 {
							t.Fatalf("the execution has no row\n%s", r.dump())
						}
						if !byTelemetry {
							if n := identityCount(t, r.s, `SELECT count(*) FROM usage_run_bindings WHERE instr(event_key,?)=1 AND run_id=82`, key); n != 1 {
								t.Fatalf("the execution is bound to %d runs", n)
							}
						}
					}
					r.again()
				})
			}
		}
	}
}

// A response that telemetry stands for gets its own tokens and its run back
// once it is certain that they are two requests.
func TestCodexLedgerReleasedResponseIsBoundToItsRun(t *testing.T) {
	r := newRecountScan(t)
	r.bind(treeChild)
	seen := recountRequest("equal", 1000, 200, 5)
	r.observe(treeChild, seen)
	other := recountRequest("other", 1000, 300, 6)
	r.execute(treeChild, other)
	r.want(1010, recountCovered, 1)
	if n := identityCount(t, r.s, `SELECT count(*) FROM usage_run_bindings`); n != 0 {
		t.Fatalf("a response without tokens is bound to %d runs", n)
	}
	r.execute(treeChild, seen)
	r.want(2020, `SELECT count(*) FROM codex_recount_seats`, 0)
	r.want(2020, `SELECT count(*) FROM usage_run_bindings JOIN usage_events USING(event_key) WHERE usage_run_bindings.run_id=82 AND input_tokens=1000`, 2)
	r.want(2020, `SELECT count(*) FROM usage_events WHERE cached_input_tokens=300 AND model='gpt-5.4'`, 1)
	r.again()
}

// Both records come in one publication, and the one that equals the telemetry
// releases the other. Responses are stored in the order of their digests, so
// the released one is either stored just before or still to come.
func TestCodexLedgerReleasedInTheSamePublication(t *testing.T) {
	for i := range 8 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			r := newRecountScan(t)
			seen := recountRequest(fmt.Sprintf("equal-%d", i), 1000, 200, 5)
			other := recountRequest(fmt.Sprintf("other-%d", i), 1000, 300, 6)
			r.observe(treeChild, seen)
			if i%2 == 0 {
				// The other one is in the ledger already. A second session header
				// changes the bytes, so the whole file is read again.
				r.execute(treeChild, other)
				r.want(1010, recountCovered, 1)
				r.lines[treeChild] = nil
				r.write(treeChild, treeReviewMeta(t, treeChild, treeParent)+" ", slices.Concat(treeReviewExecution(t, treeChild, treeParent, seen),
					treeReviewExecution(t, treeChild, treeParent, other))...)
			} else {
				r.execute(treeChild, other, seen)
			}
			r.want(2020, `SELECT count(*) FROM codex_recount_seats`, 0)
			r.want(2020, `SELECT count(*) FROM usage_events WHERE event_key GLOB 'codex:response:*' AND input_tokens=1000 AND cached_input_tokens IN (200,300)`, 2)
			r.again()
		})
	}
}

// The released response can at the same moment be in doubt for another reason:
// a record without an ID that is its other form, but was counted differently.
// It keeps the tokens it has just got.
func TestCodexLedgerReleasedWhileItsOtherFormIsInDoubt(t *testing.T) {
	for i := range 6 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			r := newRecountScan(t)
			seen := recountRequest(fmt.Sprintf("equal-%d", i), 1000, 200, 5)
			other := recountRequest(fmt.Sprintf("other-%d", i), 1000, 300, 6)
			usage := treeTokens(other.input, other.cached, other.output)
			dual := append(treeReviewExecution(t, treeChild, treeParent, other), treeLegacy(t, usage, usage))
			r.observe(treeChild, seen)
			r.write(treeChild, treeReviewMeta(t, treeChild, treeParent), dual...)
			r.want(1010, recountCovered, 1)
			keys := tableRows(t, r.s, `SELECT json_extract(p.value,'$.LegacyKey') FROM usage_request_facts f,json_each(f.facts_json,'$.codex_rollout.representations') p`)
			if len(keys) != 1 || keys[0] == "" {
				t.Fatalf("the two forms are not one response: %v\n%s", keys, r.dump())
			}
			identityExec(t, r.s, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,source_path,source_offset)
				SELECT ?,client,session_id,event_id,event_at,'gpt-5.4',500,0,5,source_path,0 FROM usage_events WHERE event_key GLOB 'codex:response:*'`, keys[0])
			r.lines[treeChild] = nil
			r.write(treeChild, treeReviewMeta(t, treeChild, treeParent)+" ", slices.Concat(treeReviewExecution(t, treeChild, treeParent, seen), dual)...)
			r.want(2020+505, `SELECT count(*) FROM codex_recount_seats`, 0)
			r.again()
		})
	}
}

// Several requests with the same counts in three threads, arriving in any
// order. There is never more usage than requests, and where every thread has
// both records of its requests, none is missing in the end.
func TestCodexLedgerCollidingRequests(t *testing.T) {
	threads := []string{treeChild, treeOther, "8199b283-4635-4e6a-acb0-be35e3af2604"}
	t.Run("random", func(t *testing.T) {
		for seed := range uint64(60) {
			rng := rand.New(rand.NewPCG(seed, 1))
			r := newRecountScan(t)
			type step struct {
				kind    byte
				thread  string
				request treeRequest
			}
			var steps []step
			recorded := map[string]bool{}
			complete := true
			for n := range 2 + rng.IntN(4) {
				thread := threads[rng.IntN(len(threads))]
				request := recountRequest(fmt.Sprintf("r%d", n), 1000, 10*int64(rng.IntN(3)), n)
				if rng.IntN(4) == 0 {
					request.logged = "2026-11-11T23:00:00Z"
				}
				kinds := []byte("OE")
				if rng.IntN(5) == 0 {
					kinds, complete = kinds[rng.IntN(2):][:1], false
				}
				if rng.IntN(3) == 0 {
					kinds, complete = append(slices.Clone(kinds), 'G'), complete && len(kinds) == 2
				}
				for _, kind := range kinds {
					steps = append(steps, step{kind, thread, request})
				}
			}
			rng.Shuffle(len(steps), func(i, j int) { steps[i], steps[j] = steps[j], steps[i] })
			var order []string
			for _, s := range steps {
				order = append(order, fmt.Sprintf("%c%s@%s", s.kind, s.request.response, s.thread[len(s.thread)-1:]))
				switch s.kind {
				case 'O':
					r.observe(s.thread, s.request)
				case 'E':
					r.execute(s.thread, s.request)
				case 'G':
					r.project(s.request)
				}
				if rng.IntN(2) == 0 {
					r.settle()
				}
				recorded[s.request.response] = true
				if r.total > 1010*len(recorded) {
					t.Fatalf("seed %d: %d requests counted as %d after %v\n%s", seed, len(recorded), r.total/1010, order, r.dump())
				}
			}
			for range 3 {
				identityExec(t, r.s, `UPDATE codex_recount_threads SET due_ms=0 WHERE due_ms IS NOT NULL`)
				r.settle()
			}
			status, err := r.s.Store.CodexRecountStatus(t.Context(), recountLater)
			if err != nil {
				t.Fatal(err)
			}
			if missing := 1010*len(recorded) - r.total; complete && missing != int(status.AmbiguousShortfall)*1010 {
				t.Fatalf("seed %d: %d tokens are missing, %d requests reported, after %v\n%s", seed, missing, status.AmbiguousShortfall, order, r.dump())
			}
			// While a request is missing, reading a transcript again can tell
			// more than it did in its first place in the order.
			for range 3 {
				if _, _, err := r.s.Rebuild(t.Context()); err != nil {
					t.Fatal(err)
				}
				r.settle()
			}
			if r.total > 1010*len(recorded) {
				t.Fatalf("seed %d: %d requests counted as %d by a rebuild after %v\n%s", seed, len(recorded), r.total/1010, order, r.dump())
			}
			r.again()
		}
	})
	t.Run("linked one after the other", func(t *testing.T) {
		// Telemetry of two threads, two projections, then their executions.
		one, two := recountRequest("one", 1000, 1, 1), recountRequest("two", 1000, 2, 2)
		seenOne, seenTwo := one, two
		seenOne.cached, seenTwo.cached = 11, 12
		for _, order := range recountOrders("ABGHEF") {
			if !strings.Contains(order, "G") || strings.Index(order, "G") > strings.Index(order, "H") || strings.Index(order, "A") > strings.Index(order, "B") {
				continue // the pairs are the same request either way
			}
			r := newRecountScan(t)
			seen := map[byte]bool{}
			for _, event := range []byte(order) {
				switch event {
				case 'A':
					r.observe(threads[0], seenOne)
				case 'B':
					r.observe(threads[1], seenTwo)
				case 'G':
					r.project(one)
				case 'H':
					r.project(two)
				case 'E':
					r.execute(threads[0], one)
				case 'F':
					r.execute(threads[1], two)
				}
				seen[map[byte]byte{'A': 1, 'G': 1, 'E': 1, 'B': 2, 'H': 2, 'F': 2}[event]] = true
				if r.total > 1010*len(seen) {
					t.Fatalf("%s after %c: %d\n%s", order, event, r.total, r.dump())
				}
			}
			r.settle()
			if r.total != 2020 {
				t.Fatalf("%s: total %d\n%s", order, r.total, r.dump())
			}
		}
	})
}

// A response that telemetry stands for and one that is held, through
// everything that can happen to their transcript.
func TestCodexCountedByNeverLowers(t *testing.T) {
	r := newRecountScan(t)
	seen := recountRequest("seen", 1000, 200, 5)
	r.observe(treeChild, seen)
	covered, held := recountRequest("covered", 1000, 1, 1), recountRequest("held", 1000, 2, 2)
	r.execute(treeChild, covered, held)
	r.settle()
	path := recountRollout(r.s, treeChild)
	full, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	check := func(step string) {
		t.Helper()
		r.settle()
		if r.total != 1010 {
			t.Fatalf("%s: total %d\n%s", step, r.total, r.dump())
		}
		r.want(1010, recountCovered, 1)
		r.want(1010, recountHeld, 1)
		r.want(1010, recountPending, 0)
		r.want(1010, `SELECT count(*) FROM usage_events JOIN usage_request_facts USING(event_key) WHERE event_key GLOB 'codex:response:*' AND input_tokens=0 AND model=''
			AND json_extract(facts_json,'$.codex_rollout.measured')=0`, 2)
		r.want(1010, `SELECT count(*) FROM usage_run_bindings`, 0)
		status, err := r.s.Store.CodexRecountStatus(t.Context(), recountLater)
		if err != nil || status.State != "waiting" || status.AmbiguousShortfall != 1 || status.HeldRequests["ambiguous"] != 1 {
			t.Fatalf("%s: status %+v %v\n%s", step, status, err, r.dump())
		}
	}
	check("first")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	r.scan()
	check("deleted")
	writeRolloutBytes(t, path, full)
	r.scan()
	check("back")
	archived := filepath.Join(r.s.Home, ".codex", "archived_sessions", filepath.Base(path))
	if err := os.MkdirAll(filepath.Dir(archived), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, archived); err != nil {
		t.Fatal(err)
	}
	r.scan()
	check("archived")
	if err := os.Rename(archived, path); err != nil {
		t.Fatal(err)
	}
	r.scan()
	check("restored")
	lines := strings.SplitAfter(strings.TrimSuffix(string(full), "\n"), "\n")
	writeRolloutBytes(t, path, []byte(strings.Join(lines[:len(lines)-3], "")))
	r.scan()
	check("truncated")
	writeRolloutBytes(t, path, full)
	r.scan()
	check("written again")
	identityExec(t, r.s, `UPDATE usage_source_files SET parser_version=10 WHERE path=?`, path)
	r.scan()
	check("read by a new revision")
	appendSource(t, path, treeLegacyAt(t, held.logged, held.usage(), nil))
	r.scan()
	check("written twice")
	r.project(held)
	check("projected")
	r.again()
	check("read again")
	// Telemetry of the second request settles both.
	r.observe(treeChild, recountRequest("late", 1000, 200, 50))
	r.want(2020, recountCovered, 2)
	r.want(2020, recountHeld, 0)
}

// After a request was added from telemetry, everything the transcript goes on
// to record is counted.
func TestCodexRecountLaterTranscript(t *testing.T) {
	r := newRecountScan(t)
	first := recountRequest("first", 500, 0, 1)
	first.logged = "2026-11-12T01:00:00Z"
	r.execute(treeChild, first)
	r.observe(treeChild, recountRequest("lost", 1000, 200, 5))
	r.want(510+1010, `SELECT count(*) FROM telemetry_observations WHERE reason='jsonl_request_missing'`, 1)
	total := r.total
	for n := range 5 {
		r.execute(treeChild, recountRequest(fmt.Sprint("later", n), int64(2000+n), 0, 20+n))
		if total += 2010 + n; r.total != total {
			t.Fatalf("total %d, want %d\n%s", r.total, total, r.dump())
		}
	}
	r.want(total, recountPending, 0)
	r.want(total, `SELECT count(*) FROM telemetry_sessions`, 0)
	r.again()
}

// One request whose two records differ only in what the counts do not cover.
func TestCodexRecountDetailDifference(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*treeRequest)
	}{
		{"cached", func(r *treeRequest) { r.cached++ }},
		{"cache write", func(r *treeRequest) { r.write++ }},
		{"model", func(r *treeRequest) { r.model = "gpt-5.5" }},
		{"day", func(r *treeRequest) { r.logged = "2026-11-11T23:59:59Z" }},
	} {
		for _, telemetryFirst := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/telemetry first=%t", tc.name, telemetryFirst), func(t *testing.T) {
				r := newRecountScan(t)
				seen := recountRequest("one", 1000, 200, 5)
				logged := seen
				tc.change(&logged)
				if telemetryFirst {
					r.observe(treeChild, seen)
					r.execute(treeChild, logged)
				} else {
					r.execute(treeChild, logged)
					r.observe(treeChild, seen)
				}
				r.settle()
				r.want(1010, `SELECT count(*) FROM usage_request_facts WHERE json_extract(facts_json,'$.codex_rollout.warning')<>''`, 0)
				r.want(1010, recountPending, 0)
				status, err := r.s.Store.CodexRecountStatus(t.Context(), recountLater)
				if err != nil || status.State != "complete" || status.DetailDifferences != 1 {
					t.Fatalf("status %+v %v\n%s", status, err, r.dump())
				}
			})
		}
	}
	t.Run("one of two requests", func(t *testing.T) {
		r := newRecountScan(t)
		r.execute(treeChild, recountRequest("c", 1000, 3, 7), recountRequest("d", 1000, 4, 8))
		r.observe(treeChild, recountRequest("a", 1000, 1, 5))
		r.settle()
		r.want(2020, `SELECT COALESCE(sum(detail_differences),0) FROM codex_recount_threads`, 0)
	})
	t.Run("two requests", func(t *testing.T) {
		// Nothing says which record belongs to which, so nothing is compared.
		r := newRecountScan(t)
		r.observe(treeChild, recountRequest("a", 1000, 1, 5), recountRequest("b", 1000, 2, 6))
		r.execute(treeChild, recountRequest("c", 1000, 3, 7), recountRequest("d", 1000, 4, 8))
		r.settle()
		r.want(2020, recountCovered, 2)
		if n := identityCount(t, r.s, `SELECT sum(detail_differences) FROM codex_recount_threads`); n != 0 {
			t.Fatalf("%d differences\n%s", n, r.dump())
		}
	})
}

// A source that is published without a settlement batch wakes its thread too,
// the one that executed it, whatever session it is billed to.
func TestPublishWakesRecountWithoutBatch(t *testing.T) {
	r := newRecountScan(t)
	first := recountRequest("first", 500, 0, 1)
	first.logged = "2026-11-12T01:00:00Z"
	r.execute(treeChild, first)
	r.observe(treeChild, recountRequest("same", 1000, 200, 5))
	if n := identityCount(t, r.s, `SELECT count(*) FROM codex_recount_threads WHERE due_ms IS NULL AND wanted=done AND thread=?`, treeChild); n != 1 {
		t.Fatalf("setup\n%s", r.dump())
	}
	generation := `SELECT wanted FROM codex_recount_threads WHERE thread='` + treeChild + `'`
	before := identityCount(t, r.s, generation)
	// The marker of a thread that has a transcript is wrong.
	identityExec(t, r.s, `INSERT INTO telemetry_sessions(client,session_id,source_kind,model,first_at,last_at,support_entry,settled_at) VALUES('codex',?,?,'','','','','')`,
		treeChild, store.TelemetrySessionSourceKind)
	r.write(treeChild, "", treeJSON(t, "2026-11-12T03:30:00Z", "response_item", map[string]any{"type": "message", "role": "assistant"}))
	if after := identityCount(t, r.s, generation); after <= before {
		t.Fatalf("the publication left the thread at %d\n%s", after, r.dump())
	}
	r.want(1520, `SELECT count(*) FROM telemetry_sessions`, 0)
	// A transcript without telemetry never enters the list.
	r.execute(treeOther, recountRequest("alone", 700, 0, 9))
	r.want(1520+710, `SELECT count(*) FROM codex_recount_threads`, 1)
}

// Imported telemetry that is counted leaves a later transcript pending, equal
// or not, as before. It also keeps its place among the requests of the thread.
func TestImportedAnonymousThenTranscript(t *testing.T) {
	for _, input := range []int64{1000, 1001} {
		t.Run(fmt.Sprint(input), func(t *testing.T) {
			r := newRecountScan(t)
			treeObserve(t, r.s, treeChild, recountRequest("imported", 1000, 200, 5))
			identityExec(t, r.s, `UPDATE telemetry_observations SET source='import'; DELETE FROM codex_recount_threads`)
			r.settle()
			r.execute(treeChild, recountRequest("logged", input, 100, 6))
			r.want(1010, recountPending, 1)
			r.observe(treeChild, recountRequest("local", 1000, 200, 5))
			r.want(1010, `SELECT count(*) FROM telemetry_observations WHERE state='otel_owned'`, 1)
		})
	}
	t.Run("thread without an ID", func(t *testing.T) {
		r := newRecountScan(t)
		r.observe(treeChild, recountRequest("seen", 1000, 200, 5))
		request := recountRequest("logged", 1000, 200, 5)
		writeSource(t, treePath(r.s, "short"), append([]string{treeMeta(t, "short", "short", nil)}, treeReviewExecution(t, "short", "short", request)...)...)
		r.scan()
		r.want(2020, `SELECT count(*) FROM codex_recount_seats`, 0)
	})
}
