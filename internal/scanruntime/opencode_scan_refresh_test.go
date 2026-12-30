package scanruntime

import (
	"context"
	"encoding/json"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/usage"
)

// refreshWorker is a worker that reads a synthetic OpenCode database under a
// clock that stands still, so that no retry comes due by itself.
type refreshWorker struct {
	worker *sweepWorker
	*scheduledOpenCode
}

func newRefreshWorker(t *testing.T) *refreshWorker {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("requires Darwin birth time")
	}
	w := newSweepWorker(t)
	f := &openCodeScanFixture{t: t, home: w.home, root: w.root, core: w.core, clock: 10000}
	r := &refreshWorker{w, &scheduledOpenCode{batchRounds: w.batchRounds, fixture: f, db: f.create(true)}}
	r.seed(1, 2)
	r.open()
	return r
}

// open gives the worker a new process's memory of the database.
func (w *refreshWorker) open() {
	w.attach()
	w.worker.server.registry = w.registry
	w.worker.server.databases = map[string][]*databaseSource{w.worker.home: w.databases}
	w.databases[0].schedule.now = w.worker.clock.read
	w.adapter.viewBudget = 0
}

func explicit(request *wireRequest) { request.Refresh = true }

// ask runs a request and the rounds that follow it.
func (w *refreshWorker) ask(id string, configure ...func(*wireRequest)) Result {
	w.worker.t.Helper()
	result := w.worker.send(id, ScopeUsage, configure...).result()
	w.worker.idle()
	return result
}

func (s *scheduledOpenCode) currentRetry() usage.LogicalCurrentRetry {
	s.t.Helper()
	var retry usage.LogicalCurrentRetry
	if err := json.Unmarshal([]byte(s.fixture.query("SELECT current_retry FROM opencode_session_state")), &retry); err != nil {
		s.t.Fatal(err)
	}
	return retry
}

func (w *refreshWorker) attempts(when string, attempts int, request string) {
	w.worker.t.Helper()
	if retry := w.currentRetry(); retry.Attempts != attempts || retry.Request != request {
		w.worker.t.Fatalf("%s: %d attempts for %q, want %d for %q", when, retry.Attempts, retry.Request, attempts, request)
	}
}

// Each rescan of the user gives a session that waits for its retry one attempt
// at once. A report never does, and neither does the same rescan again.
func TestOpenCodeScanRefreshRetriesOnce(t *testing.T) {
	w := newRefreshWorker(t)
	w.ask("first")
	w.appendRow(3)
	w.adapter.viewBudget = time.Nanosecond
	w.ask("report")
	w.attempts("a report's own failure", 1, "")
	w.ask("report-again")
	w.attempts("another report", 1, "")

	w.ask("rescan", explicit)
	w.attempts("a rescan", 1, "rescan")
	w.ask("report-after")
	w.attempts("a report after the rescan", 1, "rescan")
	w.ask("rescan", explicit)
	w.attempts("the same rescan reconnected", 1, "rescan")
	w.ask("rescan-2", explicit)
	w.attempts("another rescan", 1, "rescan-2")

	// The rescans that failed still read what they could: all of the history.
	if w.input() != 3 || w.coverage(w.core) != "complete" {
		t.Fatalf("input %d coverage %s", w.input(), w.coverage(w.core))
	}
	w.adapter.viewBudget = 0
	w.ask("report-last")
	if state := w.fixture.query("SELECT current_status FROM opencode_session_state"); state != "pending" {
		t.Fatalf("a report went around the delay: %s", state)
	}
	w.ask("rescan-3", explicit)
	if state := w.fixture.query("SELECT current_status FROM opencode_session_state"); state != "finalized" {
		t.Fatalf("a rescan did not retry: %s", state)
	}
}

// A rescan reads no session body that did not change: it is not a rebuild.
func TestOpenCodeScanRefreshStaysIncremental(t *testing.T) {
	w := newRefreshWorker(t)
	w.ask("first")
	w.units = nil
	w.ask("rescan", explicit)
	if w.rows("head") == 0 || w.rows("page") != 0 || w.rows("view") != 0 {
		t.Fatalf("read %d heads, %d history rows, %d view rows", w.rows("head"), w.rows("page"), w.rows("view"))
	}
}

// A worker that stopped after the attempt and before the result knows from the
// journal that the request is a rescan, and from the ledger that it had its
// attempt.
func TestOpenCodeScanRefreshSurvivesARestart(t *testing.T) {
	for _, tried := range []bool{true, false} {
		w := newRefreshWorker(t)
		w.ask("first")
		w.appendRow(3)
		w.adapter.viewBudget = time.Nanosecond
		w.ask("report")
		if tried {
			w.ask("rescan", explicit)
			w.attempts("before the stop", 1, "rescan")
		}
		sweep := ""
		if tried {
			sweep = w.fixture.query("SELECT history_sweep_id FROM logical_container_registrations")
		}

		journal := w.worker.server.journal
		journal.entries["rescan"] = scanReceipt{ID: "rescan", StateID: "state", Home: w.worker.home, Scope: ScopeUsage, RoundID: "stopped",
			Observation: 99, State: receiptAccepted, AcceptedAt: time.Now().UTC(), Sweep: sweep, Refresh: true}
		if _, err := journal.save(); err != nil {
			t.Fatal(err)
		}
		reopened, err := openReceiptJournal(w.worker.root)
		if err != nil {
			t.Fatal(err)
		}
		w.worker.server = &server{ctx: w.worker.server.ctx, stateRoot: w.worker.root, stateID: "state", nonce: "next", journal: reopened, rounds: map[string]*round{}}
		w.open()
		w.adapter.viewBudget = time.Nanosecond
		if err := w.worker.server.recoverReceipts(); err != nil {
			t.Fatal(err)
		}
		w.worker.idle()
		if receipt, _ := reopened.get("rescan"); receipt.State != receiptTerminal {
			t.Fatalf("tried=%t: the recovered rescan did not end: %+v", tried, receipt)
		}
		w.attempts("after the restart", 1, "rescan")
		// A report under the new process does not repeat it either.
		w.ask("report-after")
		w.attempts("a report after the restart", 1, "rescan")
	}
}

type failingOpenCodeList struct {
	historyPages
	fails *bool
	lists *int
}

func (p failingOpenCodeList) List(ctx context.Context) error {
	*p.lists++
	if *p.fails {
		return context.DeadlineExceeded
	}
	return p.historyPages.List(ctx)
}

func TestOpenCodeScanRefreshListsOnce(t *testing.T) {
	w := newRefreshWorker(t)
	fails, lists := true, 0
	source := w.databases[0]
	source.pages = failingOpenCodeList{source.pages, &fails, &lists}
	for _, step := range []struct {
		id        string
		configure []func(*wireRequest)
		lists     int
	}{{"report", nil, 1}, {"report-2", nil, 1}, {"rescan", []func(*wireRequest){explicit}, 2}, {"report-3", nil, 2}} {
		if result := w.ask(step.id, step.configure...); lists != step.lists || len(result.Usage.Issues) != 1 {
			t.Fatalf("%s: %d lists, want %d, issues %+v", step.id, lists, step.lists, result.Usage.Issues)
		}
	}
	fails = false
	if result := w.ask("rescan-2", explicit); len(result.Usage.Issues) != 0 || w.input() != 2 {
		t.Fatalf("issues %+v input %d", result.Usage.Issues, w.input())
	}

	// A rescan that is still open when its list fails gets no second try.
	schedule := &databaseSchedule{retries: map[string]databaseRetry{}}
	for _, step := range []struct {
		id    string
		waits bool
	}{{"", true}, {"rescan", false}, {"rescan", true}, {"", true}, {"rescan", true}, {"rescan-2", false}} {
		schedule.retries[databaseListUnit] = databaseRetry{failures: 1}
		schedule.relist(step.id)
		if _, waits := schedule.retries[databaseListUnit]; waits != step.waits {
			t.Fatalf("list after %q waits %v, want %v", step.id, waits, step.waits)
		}
	}
}

// A new process knows the delay of a session from the ledger only. A head that
// cannot be read is no attempt while the session waits, and is one when the
// session is due or the user asks.
func TestOpenCodeScanHeadTimeoutKeepsPersistedDelay(t *testing.T) {
	w := newRefreshWorker(t)
	w.ask("first")
	w.appendRow(3)
	w.adapter.viewBudget = time.Nanosecond
	w.ask("report")
	w.attempts("before the restart", 1, "")
	before := w.currentRetry()

	w.open()
	schedule := &w.databases[0].schedule
	heads := 0
	schedule.readContext = func(ctx context.Context) (context.Context, context.CancelFunc) {
		if schedule.exclusive != nil {
			heads++
			return context.WithDeadline(ctx, time.Now().Add(-time.Second))
		}
		return context.WithTimeout(ctx, databaseReadLimit)
	}
	w.ask("report-after")
	if after := w.currentRetry(); heads == 0 || after.Attempts != 1 || !after.Next.Equal(*before.Next) {
		t.Fatalf("%d heads read, delay %+v, want %+v", heads, after, before)
	}
	w.ask("rescan", explicit)
	w.attempts("a rescan", 1, "rescan")

	w.worker.clock.advance(w.currentRetry().Next.Sub(w.worker.clock.read()))
	w.ask("report-due")
	w.attempts("a due session", 2, "rescan")
}

// The same holds for a head that can be read: a report after a restart is no
// attempt before the session is due, although its projection would succeed.
func TestOpenCodeScanReadHeadKeepsPersistedDelay(t *testing.T) {
	w := newRefreshWorker(t)
	w.ask("first")
	w.appendRow(3)
	w.adapter.viewBudget = time.Nanosecond
	w.ask("report")
	w.attempts("before the restart", 1, "")

	w.open()
	w.ask("report-after")
	w.attempts("a report after the restart", 1, "")
	if state := w.fixture.query("SELECT current_status FROM opencode_session_state"); state != "pending" {
		t.Fatalf("a report went around the delay: %s", state)
	}
}

// A global scan reads usage whatever domain its caller waits for, so the usage
// is rescanned as well. The caller's own wait still ends with the sessions.
func TestOpenCodeScanRefreshOfASessionScope(t *testing.T) {
	w := newRefreshWorker(t)
	w.ask("first")
	w.appendRow(3)
	w.adapter.viewBudget = time.Nanosecond
	w.ask("report")
	w.attempts("a report", 1, "")
	ask := func(id string, configure ...func(*wireRequest)) Result {
		result := w.worker.send(id, ScopeSession, configure...).result()
		w.worker.idle()
		return result
	}
	ask("sessions")
	w.attempts("a session scan", 1, "")

	result := ask("global", explicit)
	w.attempts("a global scan", 1, "global.usage")
	caller, rescan := w.worker.server.journal.entries["global"], w.worker.server.journal.entries["global.usage"]
	if caller.Scope != ScopeSession || caller.RoundID != result.RoundID || caller.State != receiptTerminal ||
		rescan.Scope != ScopeUsage || !rescan.Refresh || rescan.State != receiptTerminal || !rescan.AcceptedAt.Before(*rescan.TerminalAt) {
		t.Fatalf("receipts %+v and %+v", caller, rescan)
	}
	if path, _ := w.worker.path("global"); slices.ContainsFunc(path, func(receipt scanReceipt) bool { return receipt.Sweep != "" || receipt.RoundID != caller.RoundID }) {
		t.Fatalf("the caller waited for usage: %+v", path)
	}
	bound, _ := w.worker.path("global.usage")
	if !slices.ContainsFunc(bound, func(receipt scanReceipt) bool { return receipt.Sweep != "" }) {
		t.Fatalf("the usage was bound to no sweep: %+v", bound)
	}
	ask("global", explicit)
	w.attempts("the same scan reconnected", 1, "global.usage")
	if len(w.worker.server.journal.entries) != 5 {
		t.Fatalf("receipts %v", w.worker.server.journal.entries)
	}

	w.adapter.viewBudget = 0
	ask("global-2", explicit)
	if state := w.fixture.query("SELECT current_status FROM opencode_session_state"); state != "finalized" {
		t.Fatalf("a global scan did not retry: %s", state)
	}
}

// Both receipts are installed at once or neither: a restarted worker must not
// find a rescan that lost its usage.
func TestOpenCodeScanRefreshOfASessionScopeIsDurable(t *testing.T) {
	w := newRefreshWorker(t)
	w.ask("first")
	w.worker.send("global", ScopeSession, explicit).result()
	w.worker.idle()
	w.worker.mu.Lock()
	defer w.worker.mu.Unlock()
	for _, save := range w.worker.saves {
		_, caller := save.receipts["global"]
		if _, rescan := save.receipts["global.usage"]; caller != rescan {
			t.Fatalf("a journal has the caller %t and the rescan %t", caller, rescan)
		}
	}
}

// The ID of a request says once whether it is a rescan.
func TestOpenCodeScanRefreshIsPartOfTheRequest(t *testing.T) {
	w := newRefreshWorker(t)
	w.ask("rescan", explicit)
	if answer := w.worker.send("rescan", ScopeUsage).answer(); answer.Type != "rejected" {
		t.Fatalf("the same ID was accepted as a report: %+v", answer)
	}
}

// Only the scheduler can prove that a view had the machine to itself, and only
// proven attempts count towards the limit of a session.
func TestOpenCodeScanExclusiveAttempt(t *testing.T) {
	for _, tc := range []struct {
		name      string
		cpu       time.Duration // of the ten seconds that the view takes
		configure func(*round)
		during    func(*round)
		want      int
	}{
		{name: "alone", cpu: 9 * time.Second, want: 1},
		{name: "starved", cpu: 5 * time.Second},
		{name: "other work", cpu: 9 * time.Second, configure: func(r *round) { r.work.begin() }},
		{name: "work in between", cpu: 9 * time.Second, during: func(r *round) { r.work.begin()() }},
		{name: "work before", cpu: 9 * time.Second, configure: func(r *round) { r.work.begin()() }, want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bothPaths(t, func(t *testing.T, serving bool) {
				s := scheduledFixture(t)
				s.seed(1, 2)
				s.done()
				s.appendRow(3)
				s.file("file", 100, true)
				s.adapter.viewBudget = time.Nanosecond
				clock, cpu := &batchClock{now: time.Now()}, time.Duration(0)
				schedule := &s.databases[0].schedule
				var running *round
				schedule.now = clock.read
				schedule.cpu = func() time.Duration { return cpu }
				schedule.readContext = func(ctx context.Context) (context.Context, context.CancelFunc) {
					if schedule.exclusive != nil {
						clock.advance(10 * time.Second)
						cpu += tc.cpu
						if tc.during != nil {
							tc.during(running)
						}
					}
					return context.WithTimeout(ctx, databaseReadLimit)
				}
				configure := func(r *round) {
					r.registry, running = s.registry, r
					if tc.configure != nil {
						tc.configure(r)
					}
				}
				s.run(t.Context(), serving, configure)
				// Without the turn that it is owed after a list, the view comes
				// after the files. The next test covers that turn.
				schedule.owed = false
				s.run(t.Context(), serving, configure)
				if retry := s.currentRetry(); retry.Attempts != 1 || retry.Exclusive != tc.want {
					t.Fatalf("%d attempts, %d exclusive, want %d", retry.Attempts, retry.Exclusive, tc.want)
				}
			})
		})
	}
}

// Between two batches of files a database only gets the turn that it is owed,
// here after its list. Such a view shares its round.
func TestOpenCodeScanOwedAttemptIsShared(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(1, 2)
	s.done()
	s.appendRow(3)
	s.adapter.viewBudget = time.Nanosecond
	s.roundOnly(t.Context())
	schedule := &s.databases[0].schedule
	if retry := s.currentRetry(); !schedule.owed || retry.Attempts != 0 {
		t.Fatalf("no turn is owed after a list: %+v", retry)
	}
	schedule.currentTurn = true
	clock := &batchClock{now: time.Now()}
	schedule.now, schedule.cpu = clock.read, func() time.Duration { return 0 }
	s.file("today", 100, true)
	for i := range 70 {
		s.file("old"+string(rune('a'+i%26))+string(rune('a'+i/26)), 1, false)
	}
	batches, during := 0, -1
	s.roundOnly(t.Context(), func(r *round) {
		r.beforeServingBatch = func(int) {
			if batches++; during < 0 && s.currentRetry().Attempts == 1 {
				during = s.currentRetry().Exclusive
			}
		}
	})
	if retry := s.currentRetry(); during != 0 || retry.Attempts != 1 || retry.Exclusive != 0 {
		t.Fatalf("attempt between %d batches: exclusive %d, %+v", batches, during, retry)
	}
}
