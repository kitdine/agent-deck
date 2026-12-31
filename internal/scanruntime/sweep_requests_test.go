package scanruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

// sweepWorker is a worker over a home with one paged database. Its requests
// arrive over real connections, and every journal it installs is kept.
type sweepWorker struct {
	*batchRounds
	d       *batchDatabase
	current *batchCurrent
	clock   *batchClock
	server  *server

	// patience is how long a wait may take before the test gives up.
	patience time.Duration

	mu    sync.Mutex
	saves []journalSave
}

// journalSave is one installed journal and what the slot held at that moment.
type journalSave struct {
	receipts map[string]scanReceipt
	version  int
	sweep    string
	history  store.OpenCodeHistoryState
}

func newSweepWorker(t *testing.T) *sweepWorker { return openSweepWorker(t, t.TempDir()) }

func openSweepWorker(t *testing.T, home string) *sweepWorker {
	t.Helper()
	f, d, current, clock := slicedRoundsAt(t, home)
	w := &sweepWorker{batchRounds: f, d: d, current: current, clock: clock, patience: time.Minute}
	holdScanLock(t, f.root)
	journal, err := openReceiptJournal(f.root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.server = &server{ctx: ctx, stateRoot: f.root, stateID: "state", nonce: "worker", journal: journal, rounds: map[string]*round{},
		registry: batchRegistry(), databases: map[string][]*databaseSource{f.home: f.databases}}
	original := syncReceiptDirectory
	syncReceiptDirectory = func(path string) error {
		w.keepJournal()
		return original(path)
	}
	t.Cleanup(func() {
		cancel()
		w.server.waitForLaunchedRounds()
		syncReceiptDirectory = original
	})
	return w
}

func (w *sweepWorker) keepJournal() {
	contents, err := os.ReadFile(filepath.Join(w.root, receiptJournalFilename))
	var document receiptJournalDocument
	if err = errors.Join(err, json.Unmarshal(contents, &document)); err != nil {
		w.t.Error(err)
		return
	}
	save := journalSave{receipts: map[string]scanReceipt{}, version: document.Version}
	for _, receipt := range document.Entries {
		save.receipts[receipt.ID] = receipt
	}
	history, err := budgeted(func() (store.OpenCodeHistory, error) {
		return store.ReadOpenCodeHistory(context.Background(), w.root, w.slotKey())
	})
	if err != nil {
		w.t.Error(err)
	}
	save.history = history.History
	if err := w.core.DB.QueryRow(`SELECT coalesce(max(history_sweep_id),'') FROM logical_container_registrations`).Scan(&save.sweep); err != nil {
		w.t.Error(err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.saves = append(w.saves, save)
}

func (w *sweepWorker) slotKey() ingest.Container {
	return ingest.Container{Client: sourceid.OpenCode, Slot: batchSlot}
}

// path lists the changes of one request in the installed journals: its state,
// the round and the sweep it is bound to.
func (w *sweepWorker) path(id string) (path []scanReceipt, saves []journalSave) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, save := range w.saves {
		receipt, ok := save.receipts[id]
		if !ok {
			continue
		}
		if last := len(path) - 1; last < 0 || path[last].State != receipt.State || path[last].RoundID != receipt.RoundID || path[last].Sweep != receipt.Sweep || path[last].RoundTerminal != receipt.RoundTerminal {
			path, saves = append(path, receipt), append(saves, save)
		}
	}
	return path, saves
}

// sweepsOf are the sweeps a request was ever bound to.
func (w *sweepWorker) sweepsOf(id string) (sweeps []string) {
	path, _ := w.path(id)
	for _, receipt := range path {
		if receipt.Sweep != "" && !slices.Contains(sweeps, receipt.Sweep) {
			sweeps = append(sweeps, receipt.Sweep)
		}
	}
	return sweeps
}

func (w *sweepWorker) roundID() string {
	w.server.mu.Lock()
	defer w.server.mu.Unlock()
	return w.server.round.id
}

// on adds a callback to the database's calls. It must run between rounds.
func (w *sweepWorker) on(call func(ctx context.Context, point, name string) error) {
	before := w.d.at
	w.d.at = func(ctx context.Context, point, name string) error {
		if err := call(ctx, point, name); err != nil {
			return err
		}
		return before(ctx, point, name)
	}
}

// gate stops the round at the first call of a point. The round also goes on
// when it is cancelled.
type gate struct {
	t                *testing.T
	arrived, release chan struct{}
	open             func()
}

func (w *sweepWorker) gate(point string, skip int) *gate {
	g := &gate{t: w.t, arrived: make(chan struct{}), release: make(chan struct{})}
	g.open = sync.OnceFunc(func() { close(g.release) })
	w.t.Cleanup(g.open)
	calls := 0
	w.on(func(ctx context.Context, at, _ string) error {
		if at != point {
			return nil
		}
		if calls++; calls != skip+1 {
			return nil
		}
		close(g.arrived)
		select {
		case <-g.release:
		case <-ctx.Done():
		}
		return nil
	})
	return g
}

func (g *gate) wait() {
	g.t.Helper()
	select {
	case <-g.arrived:
	case <-time.After(time.Minute):
		g.t.Fatal("the round never got here")
	}
}

// idle waits until no round is left and returns how many ran.
func (w *sweepWorker) idle() int {
	w.t.Helper()
	deadline := time.After(w.patience)
	for {
		w.server.mu.Lock()
		last := w.server.round
		if w.server.pending != nil {
			last = w.server.pending
		}
		ran := int(w.server.nextObservation)
		w.server.mu.Unlock()
		if last == nil {
			return ran
		}
		select {
		case <-last.done:
		case <-deadline:
			w.t.Fatal("the worker does not come to rest")
		}
		w.server.mu.Lock()
		rest := w.server.round == last && w.server.pending == nil
		w.server.mu.Unlock()
		if rest {
			return ran
		}
	}
}

// sweepRequest is one subscription. Its frames are kept in order.
type sweepRequest struct {
	w      *sweepWorker
	id     string
	conn   *net.UnixConn
	mu     sync.Mutex
	frames []wireResponse
	closed bool
	change chan struct{}
}

func socketPair(t *testing.T) (*net.UnixConn, *net.UnixConn) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	var conns [2]*net.UnixConn
	for i, fd := range fds {
		file := os.NewFile(uintptr(fd), "pair")
		conn, err := net.FileConn(file)
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
		conns[i] = conn.(*net.UnixConn)
	}
	return conns[0], conns[1]
}

func (w *sweepWorker) wire(id string, scope Scope) wireRequest {
	return wireRequest{Protocol: ProtocolVersion, Request: id, StateID: "state", Home: w.home, Scope: scope, Events: true,
		CacheNow: w.now.UTC().Format(time.RFC3339Nano)}
}

func (w *sweepWorker) send(id string, scope Scope, configure ...func(*wireRequest)) *sweepRequest {
	w.t.Helper()
	ours, theirs := socketPair(w.t)
	w.t.Cleanup(func() { ours.Close() })
	request := w.wire(id, scope)
	for _, apply := range configure {
		apply(&request)
	}
	go w.server.handle(theirs)
	if err := json.NewEncoder(ours).Encode(request); err != nil {
		w.t.Fatal(err)
	}
	r := &sweepRequest{w: w, id: id, conn: ours, change: make(chan struct{})}
	go func() {
		decoder := json.NewDecoder(ours)
		for {
			var frame wireResponse
			err := decoder.Decode(&frame)
			r.mu.Lock()
			if err == nil {
				r.frames = append(r.frames, frame)
			}
			r.closed = err != nil
			close(r.change)
			r.change = make(chan struct{})
			r.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	r.until("an answer", func(frames []wireResponse, closed bool) bool { return len(frames) > 0 || closed })
	return r
}

// answer is the first frame.
func (r *sweepRequest) answer() wireResponse {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.frames[0]
}

func appRequest(request *wireRequest) { request.AppOwned, request.Serving = true, true }

func (r *sweepRequest) until(what string, done func(frames []wireResponse, closed bool) bool) {
	r.w.t.Helper()
	deadline := time.After(r.w.patience)
	for {
		r.mu.Lock()
		ok, change := done(r.frames, r.closed), r.change
		r.mu.Unlock()
		if ok {
			return
		}
		select {
		case <-change:
		case <-deadline:
			r.w.t.Errorf("%s: no %s", r.id, what)
			return
		}
	}
}

func terminalFrame(frames []wireResponse) *Result {
	if n := len(frames); n > 0 && frames[n-1].Type == "terminal" {
		return frames[n-1].Result
	}
	return nil
}

func (r *sweepRequest) pending() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return terminalFrame(r.frames) == nil && !r.closed
}

func (r *sweepRequest) result() Result {
	r.w.t.Helper()
	r.until("result", func(frames []wireResponse, closed bool) bool { return terminalFrame(frames) != nil || closed })
	r.mu.Lock()
	defer r.mu.Unlock()
	result := terminalFrame(r.frames)
	if result == nil {
		r.w.t.Fatalf("%s ended without a result: %+v", r.id, r.frames)
	}
	return *result
}

// checkStream applies the rules of the public event stream, which the App
// decodes with the same ones: a strictly growing sequence, one completed stage
// and nothing after it, and one final result.
func (r *sweepRequest) checkStream() (rounds []string) {
	r.w.t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	var last *Progress
	for i, frame := range r.frames {
		switch frame.Type {
		case "progress":
			if last != nil && (frame.Progress.Sequence <= last.Sequence || last.Stage == "completed" || frame.Progress.Stage == "waiting") {
				r.w.t.Errorf("%s: frame %d %+v follows %+v", r.id, i, *frame.Progress, *last)
			}
			last = frame.Progress
			if len(rounds) == 0 || rounds[len(rounds)-1] != frame.RoundID {
				rounds = append(rounds, frame.RoundID)
			}
		case "terminal":
			if i != len(r.frames)-1 || last == nil || last.Stage != "completed" || last.Usage.State != "completed" || last.Session.State != "completed" {
				r.w.t.Errorf("%s: result at frame %d of %d after %+v", r.id, i, len(r.frames), last)
			}
		}
	}
	return rounds
}

func (w *sweepWorker) opencode() int64 {
	return count(w.t, w.core.DB, `SELECT sum(input_tokens) FROM usage_events WHERE client='opencode'`)
}

// A request waits for the first sweep frozen after its acceptance: not for the
// one that is being read, and not for what is written later, however much that
// is. A new sweep follows also when nothing was written.
func TestSweepRequestWaitsForItsOwnSweep(t *testing.T) {
	for _, scope := range []Scope{ScopeUsage, ScopeBoth} {
		for _, writes := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/writes=%t", scope, writes), func(t *testing.T) {
				w := newSweepWorker(t)
				w.d.sessions["a"] = values(20, 1)
				held := w.gate("page", 0)
				written := 0
				w.on(func(_ context.Context, point, _ string) error {
					if point == "page" && writes && written < 40 {
						written++
						w.d.sessions[fmt.Sprintf("n%02d", written)] = []int64{1}
					}
					return nil
				})
				first := w.send("first", scope)
				held.wait()
				second := w.send("second", scope)
				held.open()
				firstResult, secondResult := first.result(), second.result()
				if firstResult.ErrorFor(scope) != nil || secondResult.ErrorFor(scope) != nil || firstResult.RoundID == secondResult.RoundID {
					t.Fatalf("results %+v and %+v", firstResult, secondResult)
				}
				w.idle()
				for id, want := range map[string]string{"first": "sweep-1", "second": "sweep-2"} {
					path, saves := w.path(id)
					last := slices.IndexFunc(path, func(receipt scanReceipt) bool { return receipt.State == receiptTerminal })
					if got := w.sweepsOf(id); !slices.Equal(got, []string{want}) || last < 0 {
						t.Fatalf("%s was bound to %v, path %+v", id, got, path)
					}
					if saves[last].sweep != want || saves[last].history != store.OpenCodeHistoryComplete {
						t.Fatalf("%s ended at sweep %q in state %d", id, saves[last].sweep, saves[last].history)
					}
				}
				// What was written after the last request's list holds up no
				// request, and the worker still reads all of it before it rests.
				if (w.d.sweeps > 2) != writes || w.opencode() != int64(20+written) || writes && written != 40 || w.coverage(w.core) != "complete" {
					t.Fatalf("%d sweeps, input %d with %d later sessions, coverage %s", w.d.sweeps, w.opencode(), written, w.coverage(w.core))
				}
				if got := count(t, w.core.DB, `SELECT count(*) FROM usage_events WHERE session_id='a'`); got != 20 {
					t.Fatalf("session a counts %d", got)
				}
			})
		}
	}
}

// A round yields with a usage and a session request. The usage request alone
// moves, in one write that is installed before the round's usage is done. The
// session request returns from its own round, and that round ends after its
// publication. Neither waits for the other.
func TestSweepHandOverLeavesTheSessionRequest(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		w := newSweepWorker(t)
		w.file("file", 1000, true)
		w.d.sessions["a"] = values(20, 1)
		var from *round
		type atSave struct{ usageDone, sessionDone, published bool }
		states := []atSave{}
		keep := syncReceiptDirectory
		syncReceiptDirectory = func(path string) error {
			if from != nil {
				from.mu.RLock()
				published := from.publication != nil
				from.mu.RUnlock()
				states = append(states, atSave{!from.covers(ScopeUsage), !from.covers(ScopeSession), published})
			}
			return keep(path)
		}
		// Both requests queue behind a round that is only there to end.
		running := newRoundWithID(w.home, "running", 1)
		close(running.inventoryObserved)
		w.server.round, w.server.nextObservation = running, 1
		t.Cleanup(func() { running.finishDone(nil) })
		served := func(request *wireRequest) { request.Serving = serving }
		usageRequest, sessionRequest := w.send("usage", ScopeUsage, served), w.send("session", ScopeSession, served)
		w.server.mu.Lock()
		w.mu.Lock()
		from, w.saves = w.server.pending, nil
		w.mu.Unlock()
		w.server.mu.Unlock()
		if err := w.server.completeRound(running, Result{RoundID: running.id}); err != nil {
			t.Fatal(err)
		}
		sessionResult := sessionRequest.result()
		usageResult := usageRequest.result()
		w.idle()
		if sessionResult.RoundID != from.id || sessionResult.Session.State != "completed" || usageResult.RoundID == from.id || usageResult.Usage.State != "completed" {
			t.Fatalf("results %+v and %+v", sessionResult, usageResult)
		}
		path, _ := w.path("session")
		for _, receipt := range path {
			if receipt.RoundID != from.id || receipt.Sweep != "" {
				t.Fatalf("the session request moved: %+v", receipt)
			}
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		moved, ended := -1, -1
		for i, save := range w.saves {
			if moved < 0 && save.receipts["usage"].RoundID != from.id {
				moved = i
				if got := save.receipts["usage"]; got.State != receiptAccepted || got.Sweep != "sweep-1" || got.Observation != from.observation+1 || save.receipts["session"].State != receiptAccepted || save.receipts["session"].RoundTerminal {
					t.Fatalf("the hand-over wrote %+v", save.receipts)
				}
			}
			if ended < 0 && save.receipts["session"].RoundTerminal {
				ended = i
			}
			if usage := save.receipts["usage"]; usage.State == receiptTerminal && usage.RoundID == from.id {
				t.Fatalf("the usage request got its old round's result: %+v", usage)
			}
		}
		if moved < 0 || ended <= moved {
			t.Fatalf("moved at %d, round ended at %d of %d", moved, ended, len(w.saves))
		}
		if states[moved].usageDone || states[moved].sessionDone {
			t.Fatal("the round's outcome was visible before the hand-over")
		}
		if end := states[ended]; !end.usageDone || !end.sessionDone || !end.published {
			t.Fatalf("the round ended early: %+v", end)
		}
		if w.opencode() != 20 || w.d.sweeps != 1 {
			t.Fatalf("input %d after %d sweeps", w.opencode(), w.d.sweeps)
		}
	})
}

// seedRound writes the receipts that a worker accepted for one round before it
// stopped.
func (w *sweepWorker) seedRound(requests map[string]Scope) {
	w.t.Helper()
	for id, scope := range requests {
		if err := w.server.journal.accept(scanReceipt{ID: id, StateID: "state", Home: w.home, Scope: scope, RoundID: "seeded", Observation: 1}); err != nil {
			w.t.Fatal(err)
		}
	}
}

// One subscription crosses several rounds as one stream. Every round shows its
// own numbers over the whole inventory.
func TestSweepRequestStreamsOverRounds(t *testing.T) {
	w := newSweepWorker(t)
	w.file("one", 1000, true)
	w.file("two", 1000, false)
	w.d.sessions["a"] = values(20, 1)
	var request *sweepRequest
	ready := make(chan struct{})
	w.on(func(_ context.Context, point, _ string) error {
		if point != "page" {
			return nil
		}
		<-ready
		id := w.roundID()
		request.until("frame of "+id, func(frames []wireResponse, closed bool) bool {
			return closed || slices.ContainsFunc(frames, func(frame wireResponse) bool { return frame.Type == "progress" && frame.RoundID == id })
		})
		return nil
	})
	request = w.send("app", ScopeBoth, appRequest)
	close(ready)
	result := request.result()
	rounds := request.checkStream()
	if len(rounds) < 3 || rounds[len(rounds)-1] != result.RoundID {
		t.Fatalf("frames of %v, result of %s", rounds, result.RoundID)
	}
	request.mu.Lock()
	defer request.mu.Unlock()
	publications := map[string]bool{}
	for _, frame := range request.frames {
		if frame.Type == "publication" {
			if id := frame.Publication.Header.PublicationID; publications[id] {
				t.Fatalf("publication %s was sent twice", id)
			} else {
				publications[id] = true
			}
		}
		if frame.Type != "progress" || frame.Progress.Stage == "checking" || frame.Progress.Stage == "waiting" {
			continue
		}
		if total := frame.Progress.Usage.Total; total == nil || *total != 3 {
			t.Fatalf("progress %+v does not count the whole inventory", frame.Progress)
		}
		if frame.RoundID != result.RoundID && frame.Progress.Usage.State == "completed" {
			t.Fatalf("usage completed in a round that handed it over: %+v", frame.Progress)
		}
	}
	if len(publications) < len(rounds) {
		t.Fatalf("%d publications of %d rounds", len(publications), len(rounds))
	}
	if w.opencode() != 20 || w.coverage(w.core) != "complete" {
		t.Fatalf("input %d coverage %s", w.opencode(), w.coverage(w.core))
	}
}

// The two rounds are driven by hand, so that every frame of the seam is seen.
func TestAwaitJoinsTheStreamsOfTwoRounds(t *testing.T) {
	first, second := newRoundWithID("home", "first", 1), newRoundWithID("home", "second", 2)
	s := &server{nonce: "worker"}
	total := 7
	first.setProgressStage("checking")
	first.setDomainProgress(true, DomainProgress{State: "processing", Committed: 7, Total: &total})
	var frames []Progress
	sent := make(chan struct{}, 64)
	type outcome struct {
		r      *round
		result Result
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		r, result, err := s.await(t.Context(), first, wireRequest{Request: "request", Scope: ScopeUsage, Events: true}, func(value any) error {
			frames = append(frames, *value.(wireResponse).Progress)
			sent <- struct{}{}
			return nil
		})
		done <- outcome{r, result, err}
	}()
	next := func() {
		t.Helper()
		select {
		case <-sent:
		case <-time.After(time.Minute):
			t.Fatal("no frame")
		}
	}
	next()
	s.mu.Lock()
	first.handed = map[string]handOver{"request": {to: second}}
	s.mu.Unlock()
	first.setUsage(UsageResult{State: "completed"})
	next()
	first.setSession(SessionResult{State: "completed"})
	first.complete()
	// The next round shows itself only once it works.
	second.setProgressStage("checking")
	next()
	second.setResult(Result{RoundID: "second"})
	second.setUsage(UsageResult{State: "completed"})
	got := <-done
	if got.err != nil || got.r != second || got.result.RoundID != "second" {
		t.Fatalf("outcome %+v", got)
	}
	for i, frame := range frames {
		if i > 0 && frame.Sequence <= frames[i-1].Sequence || frame.Stage != "checking" {
			t.Fatalf("frame %d of %+v", i, frames)
		}
	}
	if frames[1].Usage.State != "processing" || frames[len(frames)-1].Usage.State != "completed" || frames[len(frames)-1].Usage.Total != nil {
		t.Fatalf("frames %+v", frames)
	}
}

// A list that cannot be read ends the request that asked for it. Nothing is
// frozen, no further round is queued for the failure, and the last successful
// observation stays. The files of the round are still published.
func TestSweepRequestEndsWhenNoListIsRead(t *testing.T) {
	missing := fmt.Errorf("fixture: %w", fs.ErrNotExist)
	for _, tc := range []struct {
		name string
		fail func(*batchDatabase)
		kind store.ContainerFailureKind
	}{
		{"missing", func(d *batchDatabase) { d.err = missing }, store.ContainerMissing},
		{"unsupported", func(d *batchDatabase) { d.err = errors.New("unsupported schema") }, store.ContainerUnreadable},
		{"capture timeout", func(d *batchDatabase) { d.err = context.DeadlineExceeded }, ""},
		{"list timeout", func(d *batchDatabase) {
			d.deferList = true
			at := d.at
			d.at = func(ctx context.Context, point, name string) error {
				if point == "list" {
					return context.DeadlineExceeded
				}
				return at(ctx, point, name)
			}
		}, ""},
		{"same list", func(d *batchDatabase) { d.keepList = true }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newSweepWorker(t)
			w.d.sessions["a"] = values(3, 1)
			w.send("before", ScopeUsage).result()
			rounds := w.idle()
			covered, err := budgeted(func() (store.OpenCodeHistory, error) {
				return store.ReadOpenCodeHistory(t.Context(), w.root, w.slotKey())
			})
			if err != nil || covered.State != store.ContainerCovered || covered.ObservedAt == "" {
				t.Fatalf("coverage %+v err %v", covered, err)
			}
			w.file("file", 1000, true)
			at := w.d.at
			tc.fail(w.d)
			w.d.sessions["a"] = values(5, 1)
			result := w.send("request", ScopeUsage).result()
			if ran := w.idle(); ran != rounds+1 || result.Usage.State != "completed" {
				t.Fatalf("%d rounds after the failure, result %+v", ran-rounds, result)
			}
			if got := w.sweepsOf("request"); len(got) != 0 || w.d.sweeps != 1 {
				t.Fatalf("bound to %v after %d sweeps", got, w.d.sweeps)
			}
			failed, err := budgeted(func() (store.OpenCodeHistory, error) {
				return store.ReadOpenCodeHistory(t.Context(), w.root, w.slotKey())
			})
			if err != nil || failed.ObservedAt != covered.ObservedAt && tc.name != "same list" || failed.HistoryObservedAt != covered.HistoryObservedAt && tc.name != "same list" {
				t.Fatalf("observation moved from %+v to %+v, err %v", covered, failed, err)
			}
			if tc.kind != "" && (failed.State != store.ContainerUnavailable || failed.Failure != tc.kind) {
				t.Fatalf("state %+v", failed)
			}
			if w.input() != 1003 || w.published().Header.UsageCoverage.State != w.coverage(w.core) {
				t.Fatalf("input %d, published %+v", w.input(), w.published().Header.UsageCoverage)
			}
			if tc.name != "same list" && w.coverage(w.core) != "partial" {
				t.Fatalf("coverage %s", w.coverage(w.core))
			}
			// The next request finds the database again.
			w.d.err, w.d.at, w.d.deferList, w.d.keepList = nil, at, false, false
			w.clock.advance(time.Hour)
			w.send("after", ScopeUsage).result()
			w.idle()
			if w.input() != 1005 || !slices.Equal(w.sweepsOf("after"), []string{"sweep-2"}) || w.coverage(w.core) != "complete" {
				t.Fatalf("input %d, bound to %v, coverage %s", w.input(), w.sweepsOf("after"), w.coverage(w.core))
			}
		})
	}
}

// A frozen sweep that cannot be finished ends its request with what was read.
// The committed pages stay, and nothing is confirmed absent.
func TestSweepRequestEndsWithAFailedSweep(t *testing.T) {
	for _, tc := range []struct {
		name        string
		fail        func(w *sweepWorker) error
		input, last int64
	}{
		{"unread member", func(*sweepWorker) error { return errors.New("unreadable page") }, 4, 5},
		{"replaced database", func(w *sweepWorker) error {
			w.d.object, w.d.sessions = "object-2", map[string][]int64{"a": values(6, 1), "b": {1}}
			return nil
		}, 2, 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newSweepWorker(t)
			w.d.sessions = map[string][]int64{"a": values(4, 1), "b": {1}}
			// No read takes time, so the slice does not end.
			w.d.at = func(context.Context, string, string) error { return nil }
			failed, at := false, w.d.at
			w.on(func(_ context.Context, point, name string) error {
				if tc.name == "unread member" && point == "page" && strings.HasPrefix(name, "b/") && !failed {
					return tc.fail(w)
				}
				if tc.name != "unread member" && point == "page" && len(w.d.pages) == 2 && !failed {
					failed = true
					return tc.fail(w)
				}
				return nil
			})
			result := w.send("request", ScopeUsage).result()
			if result.Usage.State != "completed" || !slices.Equal(w.sweepsOf("request"), []string{"sweep-1"}) {
				t.Fatalf("result %+v, bound to %v", result, w.sweepsOf("request"))
			}
			path, _ := w.path("request")
			for _, receipt := range path {
				if receipt.RoundID != path[0].RoundID {
					t.Fatalf("a failed sweep was handed over: %+v", path)
				}
			}
			w.idle()
			if tc.name == "unread member" {
				if w.input() != tc.input || w.coverage(w.core) != "partial" {
					t.Fatalf("input %d coverage %s", w.input(), w.coverage(w.core))
				}
				// The session still waits for its retry. That holds up no request.
				if again := w.send("again", ScopeUsage).result(); again.Usage.State != "completed" || !slices.Equal(w.sweepsOf("again"), []string{"sweep-2"}) {
					t.Fatalf("result %+v, bound to %v", again, w.sweepsOf("again"))
				}
				w.idle()
				w.d.at = at
			}
			if absent := count(t, w.core.DB, `SELECT count(*) FROM opencode_session_state WHERE current_status='absent'`); absent != 0 {
				t.Fatalf("%d sessions are absent", absent)
			}
			w.clock.advance(time.Hour)
			w.send("after", ScopeUsage).result()
			w.idle()
			if w.input() != tc.last || w.coverage(w.core) != "complete" || slices.Contains(w.sweepsOf("after"), "sweep-1") {
				t.Fatalf("input %d coverage %s, bound to %v", w.input(), w.coverage(w.core), w.sweepsOf("after"))
			}
		})
	}
}

// An import goes on without a request until it is done, and at once. What was
// written meanwhile gets a round of its own, and then the worker rests.
func TestSweepContinuesWithoutARequest(t *testing.T) {
	w := newSweepWorker(t)
	w.d.sessions["a"] = values(20, 1)
	w.on(func(_ context.Context, point, _ string) error {
		if point == "page" {
			w.d.sessions["new"] = []int64{100}
		}
		return nil
	})
	result := w.send("session", ScopeSession).result()
	path, _ := w.path("session")
	if rounds := w.idle(); rounds != 3 || w.d.sweeps != 2 {
		t.Fatalf("%d rounds, %d sweeps", rounds, w.d.sweeps)
	}
	if result.RoundID != path[0].RoundID || w.opencode() != 120 || w.coverage(w.core) != "complete" || len(w.sweepsOf("session")) != 0 {
		t.Fatalf("result %+v input %d coverage %s", result, w.opencode(), w.coverage(w.core))
	}
	for _, id := range []string{"next", "last"} {
		w.send(id, ScopeSession).result()
		if w.idle(); w.opencode() != 120 || w.d.sweeps != 2 {
			t.Fatalf("%s: input %d after %d sweeps", id, w.opencode(), w.d.sweeps)
		}
	}
}

// A request that arrives after the round's plan is queued. What the round
// hands over joins that queued round, and a session request joined there
// returns with it.
func TestSweepHandOverJoinsTheQueuedRound(t *testing.T) {
	w := newSweepWorker(t)
	w.d.sessions["a"] = values(20, 1)
	held := w.gate("page", 0)
	first := w.send("first", ScopeUsage)
	held.wait()
	queued := w.send("queued", ScopeSession)
	held.open()
	queuedResult := queued.result()
	first.result()
	w.idle()
	path, _ := w.path("first")
	var rounds []string
	for _, receipt := range path {
		if len(rounds) == 0 || rounds[len(rounds)-1] != receipt.RoundID {
			rounds = append(rounds, receipt.RoundID)
		}
	}
	if len(rounds) < 3 || rounds[1] != queuedResult.RoundID {
		t.Fatalf("first moved over %v, queued round %s", rounds, queuedResult.RoundID)
	}
}

// The client reconnects with the same request. It finds the round that has the
// request now, a different requirement is refused, and a finished request
// replays its result.
func TestSweepRequestReconnects(t *testing.T) {
	w := newSweepWorker(t)
	w.d.sessions["a"] = values(20, 1)
	held := w.gate("page", 2)
	first := w.send("request", ScopeUsage)
	held.wait()
	first.conn.Close()
	again := w.send("request", ScopeUsage)
	path, _ := w.path("request")
	if last := path[len(path)-1]; last.RoundID == path[0].RoundID || again.answer().RoundID != last.RoundID {
		t.Fatalf("reconnected to %+v, the request went %+v", again.answer(), path)
	}
	for _, conflict := range []func(*wireRequest){
		func(r *wireRequest) { r.Scope = ScopeBoth },
		func(r *wireRequest) { r.AppOwned = true },
	} {
		refused := w.send("request", ScopeUsage, conflict)
		if refused.answer().Type != "rejected" {
			t.Fatalf("a different requirement was accepted: %+v", refused.answer())
		}
	}
	held.open()
	result := again.result()
	replay := w.send("request", ScopeUsage).result()
	if replay.RoundID != result.RoundID || result.Usage.State != "completed" {
		t.Fatalf("result %+v replayed as %+v", result, replay)
	}
	w.idle()
	path, _ = w.path("request")
	terminals := 0
	for _, receipt := range path {
		if receipt.State == receiptTerminal && !receipt.RoundTerminal {
			terminals++
		}
	}
	if terminals > 1 {
		t.Fatalf("the request ended %d times: %+v", terminals, path)
	}
}

// The App leaves after its request was handed over. Without a CLI request the
// round is cancelled and nothing goes on; with one it finishes.
func TestSweepRequestOfAnAppIsCancelled(t *testing.T) {
	for _, cli := range []bool{false, true} {
		t.Run(fmt.Sprintf("cli=%t", cli), func(t *testing.T) {
			w := newSweepWorker(t)
			w.d.sessions["a"] = values(20, 1)
			start := w.gate("page", 0)
			held := w.gate("page", 2)
			app := w.send("app", ScopeBoth, appRequest)
			start.wait()
			var other *sweepRequest
			if cli {
				other = w.send("cli", ScopeUsage)
			}
			start.open()
			held.wait()
			counted := w.opencode()
			w.server.mu.Lock()
			current := w.server.round
			w.server.mu.Unlock()
			app.conn.Close()
			if cli {
				left := time.Now().Add(time.Minute)
				for owned := true; owned; runtime.Gosched() {
					current.mu.RLock()
					owned = current.appOwners["app"] > 0
					current.mu.RUnlock()
					if owned && time.Now().After(left) {
						t.Fatal("the App still owns the round")
					}
				}
				held.open()
				if other.result().Usage.State != "completed" {
					t.Fatal("the CLI request failed")
				}
				w.idle()
				if w.opencode() != 20 {
					t.Fatalf("input %d", w.opencode())
				}
				// Only the CLI request went on. The other one ends where it was left.
				path, _ := w.path("app")
				if last := path[len(path)-1]; last.RoundID != current.id || last.State != receiptTerminal || w.roundID() == current.id {
					t.Fatalf("left in %s, the request went %+v", current.id, path)
				}
				return
			}
			select {
			case <-current.done:
			case <-time.After(time.Minute):
				t.Fatal("the round is not cancelled")
			}
			rounds := w.idle()
			path, _ := w.path("app")
			if last := path[len(path)-1]; rounds != 2 || last.State != receiptTerminal || last.Result.Usage.State != "failed" || last.RoundID != current.id {
				t.Fatalf("%d rounds, request %+v", rounds, last)
			}
			if w.opencode() != counted || counted == 0 {
				t.Fatalf("input %d, was %d", w.opencode(), counted)
			}
			// The next scan goes on with the same sweep.
			w.send("after", ScopeSession).result()
			w.idle()
			if w.opencode() != 20 || w.d.sweeps != 1 {
				t.Fatalf("input %d after %d sweeps", w.opencode(), w.d.sweeps)
			}
		})
	}
}

// A result of the round that handed a request over never reaches it.
func TestSweepReceiptRefusesItsOldRound(t *testing.T) {
	journal, err := openReceiptJournal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := journal.accept(scanReceipt{ID: "request", StateID: "state", Home: "home", Scope: ScopeUsage, RoundID: "old", Observation: 1, Sweep: "sweep"}); err != nil {
		t.Fatal(err)
	}
	if _, err := journal.amend(func(receipt *scanReceipt) bool { receipt.RoundID, receipt.Observation = "new", 2; return true }); err != nil {
		t.Fatal(err)
	}
	late := Result{RoundID: "old", Usage: UsageResult{State: "completed"}}
	if err := journal.terminalReceipt("request", late); err == nil {
		t.Fatal("a late result was recorded")
	}
	if err := journal.terminal("old", late); err != nil {
		t.Fatal(err)
	}
	reopened, err := openReceiptJournal(filepath.Dir(journal.path))
	if err != nil {
		t.Fatal(err)
	}
	if receipt, _ := reopened.get("request"); receipt.State != receiptAccepted || receipt.RoundID != "new" || receipt.Sweep != "sweep" || receipt.RoundTerminal {
		t.Fatalf("receipt %+v", receipt)
	}
}

// A journal without a bound request keeps its version, so that an older worker
// still reads it. One with a bound request is refused by that worker.
func TestReceiptJournalVersionFollowsTheBinding(t *testing.T) {
	root := t.TempDir()
	journal, err := openReceiptJournal(root)
	if err != nil {
		t.Fatal(err)
	}
	version := func() int {
		t.Helper()
		var document receiptJournalDocument
		contents, err := os.ReadFile(journal.path)
		if err = errors.Join(err, json.Unmarshal(contents, &document)); err != nil {
			t.Fatal(err)
		}
		return document.Version
	}
	accepted := func(id string, observation uint64, at int) {
		t.Helper()
		if err := journal.accept(scanReceipt{ID: id, StateID: "state", Home: "home", Scope: ScopeBoth, RoundID: "round-" + id, Observation: observation,
			AcceptedAt: time.Date(2026, 10, 1, 0, at, 0, 0, time.UTC)}); err != nil {
			t.Fatal(err)
		}
	}
	accepted("late", 2, 1)
	accepted("early", 1, 2)
	if version() != 1 {
		t.Fatalf("version %d", version())
	}
	if _, err := journal.amend(func(receipt *scanReceipt) bool { receipt.Sweep = "sweep"; return receipt.ID == "late" }); err != nil || version() != 2 {
		t.Fatalf("version %d err %v", version(), err)
	}
	if reopened, err := openReceiptJournal(root); err != nil || reopened.entries["late"].Sweep != "sweep" {
		t.Fatalf("reopened %+v err %v", reopened, err)
	}
	// Rounds recover in the order they were observed, whatever the acceptance.
	if order := journal.recoverable(); order[0].ID != "early" || order[1].ID != "late" {
		t.Fatalf("order %+v", order)
	}
	if err := journal.terminalReceipt("late", Result{RoundID: "round-late"}); err != nil || version() != 1 {
		t.Fatalf("version %d err %v", version(), err)
	}
}

// Every journal write of the hand-over can fail, before or after the new
// journal is installed.
func TestSweepJournalFailures(t *testing.T) {
	broken := errors.New("injected journal failure")
	binds := func(before, after scanReceipt) bool { return before.Sweep == "" && after.Sweep != "" }
	moves := func(before, after scanReceipt) bool { return before.RoundID != after.RoundID }
	for _, tc := range []struct {
		name      string
		write     func(before, after scanReceipt) bool
		installed bool
	}{{"binding refused", binds, false}, {"binding unsynchronized", binds, true}, {"hand-over refused", moves, false}, {"hand-over unsynchronized", moves, true}} {
		t.Run(tc.name, func(t *testing.T) {
			w := newSweepWorker(t)
			w.d.sessions["a"] = values(20, 1)
			injected := false
			fail := func(document string) error {
				var next receiptJournalDocument
				contents, err := os.ReadFile(document)
				if err = errors.Join(err, json.Unmarshal(contents, &next)); err != nil {
					t.Error(err)
				}
				w.mu.Lock()
				defer w.mu.Unlock()
				for _, receipt := range next.Entries {
					if len(w.saves) > 0 && !injected && tc.write(w.saves[len(w.saves)-1].receipts[receipt.ID], receipt) {
						injected = true
						return broken
					}
				}
				return nil
			}
			keep := syncReceiptDirectory
			if tc.installed {
				syncReceiptDirectory = func(path string) error {
					err := fail(filepath.Join(path, receiptJournalFilename))
					return errors.Join(keep(path), err)
				}
			} else {
				installReceiptJournal = func(from, to string) error {
					if err := fail(from); err != nil {
						return err
					}
					return os.Rename(from, to)
				}
				t.Cleanup(func() { installReceiptJournal = os.Rename })
			}
			request := w.send("request", ScopeUsage)
			switch tc.name {
			case "binding refused":
				if request.result().Usage.State != "completed" || w.idle() != 1 || len(w.d.pages) != 0 || len(w.sweepsOf("request")) != 0 || w.coverage(w.core) != "partial" {
					t.Fatalf("pages %v, bound to %v, coverage %s", w.d.pages, w.sweepsOf("request"), w.coverage(w.core))
				}
			case "binding unsynchronized":
				request.result()
				if w.idle(); !slices.Equal(w.sweepsOf("request"), []string{"sweep-1"}) || w.opencode() != 20 {
					t.Fatalf("bound to %v, input %d", w.sweepsOf("request"), w.opencode())
				}
			case "hand-over refused":
				// The request ends with what its own round reached.
				result := request.result()
				path, _ := w.path("request")
				w.idle()
				if result.RoundID != path[0].RoundID || w.roundID() != result.RoundID || w.opencode() != 4 || w.coverage(w.core) != "partial" {
					t.Fatalf("result %+v, path %+v, input %d", result, path, w.opencode())
				}
			default:
				// Nothing is answered. The client comes back to the later round.
				request.until("disconnect", func(_ []wireResponse, closed bool) bool { return closed })
				if !slices.ContainsFunc(request.frames, func(f wireResponse) bool { return f.Type != "terminal" }) || terminalFrame(request.frames) != nil {
					t.Fatalf("frames %+v", request.frames)
				}
				result := w.send("request", ScopeUsage).result()
				w.idle()
				if path, _ := w.path("request"); result.RoundID == path[0].RoundID || w.opencode() != 20 {
					t.Fatalf("result %+v, path %+v, input %d", result, path, w.opencode())
				}
			}
			if w.mu.Lock(); !injected {
				t.Error("the write never happened")
			}
			w.mu.Unlock()
			// Whatever happened, the next request completes and counts once.
			w.clock.advance(time.Hour)
			w.send("after", ScopeUsage).result()
			if w.idle(); w.opencode() != 20 || w.coverage(w.core) != "complete" {
				t.Fatalf("input %d coverage %s", w.opencode(), w.coverage(w.core))
			}
		})
	}
}

// A maintenance that waits before the hand-over keeps the request in its round
// and queues none. One that comes later only lets the queued round finish. The
// coverage never claims more than was read.
func TestSweepHandOverStopsForMaintenance(t *testing.T) {
	for _, rounds := range []int{1, 2} {
		t.Run(fmt.Sprintf("rounds=%d", rounds), func(t *testing.T) {
			w := newSweepWorker(t)
			w.d.sessions["a"] = values(40, 1)
			// The first call is that of the request itself.
			calls := 0
			w.server.maintenance = func() bool { calls++; return calls > rounds }
			result := w.send("request", ScopeUsage).result()
			if ran := w.idle(); ran != rounds || result.RoundID != w.roundID() {
				t.Fatalf("%d rounds, result %+v", ran, result)
			}
			history, err := budgeted(func() (store.OpenCodeHistory, error) {
				return store.ReadOpenCodeHistory(t.Context(), w.root, w.slotKey())
			})
			if err != nil || w.coverage(w.core) != "partial" || history.History != store.OpenCodeHistoryPartial || w.published().Header.UsageCoverage.State != "partial" {
				t.Fatalf("coverage %s history %+v err %v", w.coverage(w.core), history, err)
			}
			counted := w.opencode()
			w.server.maintenance = nil
			w.send("after", ScopeUsage).result()
			if w.idle(); counted == 0 || counted == 40 || w.opencode() != 40 {
				t.Fatalf("input %d then %d", counted, w.opencode())
			}
		})
	}
}

const sweepHelperEnv = "AGENTDECK_SWEEP_HELPER"

// TestSweepWorkerHelper is the process of the crash cases. It recovers the
// seeded round and exits at the named point.
func TestSweepWorkerHelper(t *testing.T) {
	home, point, ok := strings.Cut(os.Getenv(sweepHelperEnv), "|")
	if !ok {
		return
	}
	w := openSweepWorker(t, home)
	w.d.sessions["a"] = values(20, 1)
	if point == "page" {
		w.on(func(_ context.Context, at, _ string) error {
			if at == "page" && len(w.d.pages) == 2 {
				os.Exit(3)
			}
			return nil
		})
	}
	bound, moved, ended := false, false, false
	step := func(document, when string) {
		var next receiptJournalDocument
		contents, err := os.ReadFile(document)
		if err = errors.Join(err, json.Unmarshal(contents, &next)); err != nil {
			t.Fatal(err)
		}
		for _, receipt := range next.Entries {
			for name, reached := range map[string]bool{"bind": receipt.Sweep != "" && !bound, "move": receipt.ID == "usage" && receipt.RoundID != "seeded" && !moved,
				"end": receipt.ID == "session" && receipt.RoundTerminal && !ended} {
				if reached && point == when+" "+name {
					os.Exit(3)
				}
			}
			if when == "after" {
				bound = bound || receipt.Sweep != ""
				moved = moved || receipt.ID == "usage" && receipt.RoundID != "seeded"
				ended = ended || receipt.ID == "session" && receipt.RoundTerminal
			}
		}
	}
	installReceiptJournal = func(from, to string) error { step(from, "before"); return os.Rename(from, to) }
	keep := syncReceiptDirectory
	syncReceiptDirectory = func(path string) error {
		step(filepath.Join(path, receiptJournalFilename), "after")
		err := keep(path)
		if err == nil && moved && !ended && (point == "durable move" || point == "move only") {
			os.Exit(3)
		}
		return err
	}
	if err := w.server.recoverReceipts(); err != nil {
		t.Fatal(err)
	}
	w.idle()
	t.Fatalf("the worker never reached %q", point)
}

// The worker dies between every two durable steps of a hand-over. The next one
// goes on with the same list for the requests that were bound to it, recovers
// each round once and in order, and counts nothing twice.
func TestSweepHandOverSurvivesACrash(t *testing.T) {
	for _, point := range []string{"before bind", "after bind", "page", "before move", "after move", "durable move", "move only", "before end", "after end"} {
		t.Run(point, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			seedSweepRound(t, home, point)
			command := exec.Command(os.Args[0], "-test.run=^TestSweepWorkerHelper$")
			command.Env = append(os.Environ(), sweepHelperEnv+"="+home+"|"+point)
			if out, err := command.CombinedOutput(); command.ProcessState.ExitCode() != 3 {
				t.Fatalf("worker: %v\n%s", err, out)
			}
			prepareCrashReplay(t, home, command.Process.Pid)
			command = exec.Command(os.Args[0], "-test.v", "-test.run=^TestSweepRecoveryHelper$")
			command.Env = append(os.Environ(), sweepHelperEnv+"="+home+"|"+point)
			if out, err := command.CombinedOutput(); err != nil || !strings.Contains(string(out), "--- PASS: TestSweepRecoveryHelper") {
				t.Fatalf("recovery: %v\n%s", err, out)
			}
		})
	}
}

func seedSweepRound(t *testing.T, home, point string) {
	t.Helper()
	root, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
	if err != nil {
		t.Fatal(err)
	}
	journal, err := openReceiptJournal(root)
	if err != nil {
		t.Fatal(err)
	}
	// The earlier acceptance moves to the later Observation. Ordering
	// recovery by AcceptedAt would incorrectly run its successor first.
	for _, id := range []string{"usage", "session"} {
		scope := map[string]Scope{"usage": ScopeUsage, "session": ScopeSession}[id]
		if err := journal.accept(scanReceipt{ID: id, StateID: "state", Home: home, Scope: scope, RoundID: "seeded", Observation: 1, AppOwned: point == "move only" && id == "session"}); err != nil {
			t.Fatal(err)
		}
	}
}

// TestSweepRecoveryHelper is the process after the crash.
func TestSweepRecoveryHelper(t *testing.T) {
	home, point, ok := strings.Cut(os.Getenv(sweepHelperEnv), "|")
	if !ok {
		return
	}
	w := openSweepWorker(t, home)
	// The client's list is durable. New sessions are not part of it.
	w.d.sessions = map[string][]int64{"a": values(20, 1), "late": {100}}
	w.d.staged, w.d.sweeps = []string{"a"}, 1
	before := w.server.journal.recoverable()
	receipts := map[string]scanReceipt{}
	for _, receipt := range before {
		receipts[receipt.ID] = receipt
	}
	moved := receipts["usage"].RoundID != "seeded"
	if wantBound, wantMoved := point != "before bind", slices.Contains([]string{"after move", "durable move", "move only", "before end", "after end"}, point); (receipts["usage"].Sweep != "") != wantBound || moved != wantMoved {
		t.Fatalf("receipts %+v", receipts)
	}
	if moved && point != "after end" {
		u, session := receipts["usage"], receipts["session"]
		if !u.AcceptedAt.Before(session.AcceptedAt) || session.Observation >= u.Observation || session.RoundID != "seeded" {
			t.Fatalf("incorrect transfer window: %+v", receipts)
		}
	}
	var executed []string
	w.on(func(_ context.Context, at, _ string) error {
		if at == "capture" {
			executed = append(executed, w.roundID())
		}
		return nil
	})
	held := w.gate("capture", 0)
	if err := w.server.recoverReceipts(); err != nil {
		t.Fatal(err)
	}
	held.wait()
	usageRequest, sessionRequest := w.send("usage", ScopeUsage), w.send("session", ScopeSession, func(req *wireRequest) { req.AppOwned = point == "move only" })
	held.open()
	usageResult, sessionResult := usageRequest.result(), sessionRequest.result()
	w.idle()
	if sessionResult.RoundID != "seeded" || (sessionResult.Session.State == "completed") == (point == "move only") || usageResult.Usage.State != "completed" {
		t.Fatalf("results %+v and %+v", usageResult, sessionResult)
	}
	wantFirst := "seeded"
	if point == "after end" || point == "move only" {
		wantFirst = receipts["usage"].RoundID
		if slices.Contains(executed, "seeded") {
			t.Fatalf("reopened abandoned original: %v", executed)
		}
	}
	if moved && (len(executed) == 0 || !slices.Contains(executed, receipts["usage"].RoundID)) {
		t.Fatalf("missed transferred request: %v", executed)
	}
	seen := map[string]bool{}
	for _, id := range executed {
		if seen[id] {
			t.Fatalf("repeated round %s in %v", id, executed)
		}
		seen[id] = true
	}
	if len(executed) == 0 || executed[0] != wantFirst {
		t.Fatalf("rounds %v, want %s first and each once", executed, wantFirst)
	}
	path, saves := w.path("usage")
	last := slices.IndexFunc(path, func(receipt scanReceipt) bool { return receipt.State == receiptTerminal })
	if got := w.sweepsOf("usage"); len(got) > 1 || len(got) == 1 && got[0] != "sweep-1" || last < 0 || saves[last].sweep != "sweep-1" || saves[last].history != store.OpenCodeHistoryComplete {
		t.Fatalf("bound to %v, path %+v", got, path)
	}
	if got := count(t, w.core.DB, `SELECT count(*) FROM usage_events WHERE session_id='a'`); got != 20 {
		t.Fatalf("session a counts %d", got)
	}
}

// The list that a recovered request was bound to is gone. The request ends
// with its round and is bound to no other list, while one without a binding
// gets the list that is there.
func TestSweepRequestEndsWithItsLostList(t *testing.T) {
	w := newSweepWorker(t)
	w.d.sessions["a"] = values(20, 1)
	w.seedRound(map[string]Scope{"bound": ScopeUsage, "free": ScopeUsage})
	if _, err := w.server.journal.amend(func(receipt *scanReceipt) bool { receipt.Sweep = "lost"; return receipt.ID == "bound" }); err != nil {
		t.Fatal(err)
	}
	held := w.gate("capture", 0)
	if err := w.server.recoverReceipts(); err != nil {
		t.Fatal(err)
	}
	held.wait()
	bound, free := w.send("bound", ScopeUsage), w.send("free", ScopeUsage)
	held.open()
	boundResult, freeResult := bound.result(), free.result()
	w.idle()
	if boundResult.RoundID != "seeded" || freeResult.RoundID == "seeded" || !slices.Equal(w.sweepsOf("bound"), []string{"lost"}) || !slices.Equal(w.sweepsOf("free"), []string{"sweep-1"}) || w.opencode() != 20 {
		t.Fatalf("results %+v and %+v, bound to %v and %v", boundResult, freeResult, w.sweepsOf("bound"), w.sweepsOf("free"))
	}
}

const sweepImportEnv = "AGENTDECK_SWEEP_IMPORT_ROWS"

// A first import with real commits and a real clock. The request waits for one
// sweep. The import yields between units only, so a slice is the limit and at
// most one unit longer. AGENTDECK_SWEEP_IMPORT_ROWS measures a larger one.
func TestSweepFirstImportWait(t *testing.T) {
	rows := 4000
	w := newSweepWorker(t)
	if value := os.Getenv(sweepImportEnv); value != "" {
		if _, err := fmt.Sscan(value, &rows); err != nil {
			t.Fatal(err)
		}
	}
	// The slices are what is measured. This only ends a test that hangs, also
	// on a loaded machine and with the race detector.
	w.patience = 10 * time.Minute
	w.d.pageRows, w.databases[0].schedule.now = historyPageRows, time.Now
	const sessions = 10
	for i := range sessions {
		w.d.sessions[fmt.Sprintf("s%02d", i)] = values(rows/sessions, 1)
	}
	var units, longest time.Duration
	var last time.Time
	count, rounds := 0, []time.Duration{}
	w.d.at = func(_ context.Context, point, _ string) error {
		now := time.Now()
		switch point {
		case "capture":
			rounds = append(rounds, 0)
			last = time.Time{}
		case "head", "page":
			if !last.IsZero() {
				unit := now.Sub(last)
				units, count, longest = units+unit, count+1, max(longest, unit)
				rounds[len(rounds)-1] += unit
			}
			last = now
		}
		return nil
	}
	started := time.Now()
	w.send("request", ScopeUsage).result()
	waited := time.Since(started)
	w.idle()
	if w.opencode() != int64(rows) || w.d.sweeps != 1 {
		t.Fatalf("input %d of %d after %d sweeps", w.opencode(), rows, w.d.sweeps)
	}
	for i, slice := range rounds[:len(rounds)-1] {
		if slice < databaseSlice-longest || slice > databaseSlice+2*longest {
			t.Errorf("slice %d took %s, the longest unit %s", i, slice, longest)
		}
	}
	t.Logf("first import of %d records: waited %s over %d rounds, %d units of %s on average and %s at most, slices %v", rows, waited, len(rounds), count, units/time.Duration(max(count, 1)), longest, rounds)
}

// The slots of a home are opened once. Later rounds of the same process find
// the same schedule, in a worker and in-process.
func TestRoundsKeepTheirDatabases(t *testing.T) {
	original := clientDatabases
	t.Cleanup(func() { clientDatabases = original })
	for _, local := range []bool{false, true} {
		t.Run(fmt.Sprintf("local=%t", local), func(t *testing.T) {
			var f *batchRounds
			var d *batchDatabase
			var request func(id string) Result
			if local {
				f, d, _, _ = slicedRounds(t)
				request = func(string) Result {
					result, err := localRequest(t.Context(), f.root, f.home, ScopeBoth, nil, nil)
					if err != nil {
						t.Fatal(err)
					}
					return result
				}
			} else {
				w := newSweepWorker(t)
				f, d, w.server.databases = w.batchRounds, w.d, nil
				request = func(id string) Result { defer w.idle(); return w.send(id, ScopeBoth).result() }
			}
			opened, captured := 0, 0
			clientDatabases = func(home string) []*databaseSource {
				if opened++; home != f.home {
					t.Errorf("opened for %s", home)
				}
				return f.databases
			}
			// A slot that was never there is asked for in every round.
			d.err = fs.ErrNotExist
			d.at = func(_ context.Context, point, _ string) error {
				if point == "capture" {
					captured++
				}
				return nil
			}
			for i := range 2 {
				if result := request(fmt.Sprint(i)); result.ErrorFor(ScopeBoth) != nil {
					t.Fatalf("result %+v", result)
				}
			}
			if opened != 1 || captured != 2 {
				t.Fatalf("opened %d times for %d captures", opened, captured)
			}
		})
	}
}

// Nobody asked for the round that a hand-over without a request queued. Its
// first request brings the clock; the next one must agree with it.
func TestQueuedRoundTakesTheClockOfItsFirstRequest(t *testing.T) {
	w := newSweepWorker(t)
	w.d.sessions["a"] = values(20, 1)
	from := newRoundWithID(w.home, "running", 1)
	from.cacheNow = func() time.Time { return w.now }
	w.server.round, w.server.nextObservation = from, 1
	t.Cleanup(func() { from.finishDone(nil) })
	requests := roundRequests{server: w.server, round: from}
	close(from.inventoryObserved)
	requests.handOver(sweepDuty{})
	if w.server.pending != nil {
		t.Fatal("a round was queued for nothing")
	}
	// Its last owner left after the round's work was done.
	from.pausing = true
	requests.handOver(sweepDuty{next: true, again: true})
	if w.server.pending != nil {
		t.Fatal("a cancelled round queued another one")
	}
	from.pausing = false
	requests.handOver(sweepDuty{next: true, again: true})
	if w.server.pending == nil {
		t.Fatal("no round was queued")
	}
	later := func(minutes int) func(*wireRequest) {
		return func(request *wireRequest) {
			request.CacheNow = w.now.Add(time.Duration(minutes) * time.Minute).UTC().Format(time.RFC3339Nano)
		}
	}
	first := w.send("first", ScopeBoth, later(1))
	if other := w.send("other", ScopeBoth, later(2)); first.answer().Type != "accepted" || other.answer().Type != "rejected" {
		t.Fatalf("answers %+v and %+v", first.answer(), other.answer())
	}
	if err := w.server.completeRound(from, Result{RoundID: from.id}); err != nil {
		t.Fatal(err)
	}
	if result := first.result(); result.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("result %+v", result)
	}
	w.idle()
}

// A worker stopped after it had bound a request to a list and before it read
// it. A request accepted since then is not bound to that older list.
func TestSweepRequestJoinsNoBoundList(t *testing.T) {
	w := newSweepWorker(t)
	w.d.sessions = map[string][]int64{"a": values(3, 1), "late": {100}}
	w.d.staged, w.d.sweeps = []string{"a"}, 1
	w.seedRound(map[string]Scope{"bound": ScopeUsage, "free": ScopeUsage})
	if _, err := w.server.journal.amend(func(receipt *scanReceipt) bool { receipt.Sweep = "sweep-1"; return receipt.ID == "bound" }); err != nil {
		t.Fatal(err)
	}
	held := w.gate("capture", 0)
	if err := w.server.recoverReceipts(); err != nil {
		t.Fatal(err)
	}
	held.wait()
	bound, free := w.send("bound", ScopeUsage), w.send("free", ScopeUsage)
	held.open()
	boundResult, freeResult := bound.result(), free.result()
	w.idle()
	if boundResult.RoundID != "seeded" || freeResult.RoundID == "seeded" || !slices.Equal(w.sweepsOf("bound"), []string{"sweep-1"}) || !slices.Equal(w.sweepsOf("free"), []string{"sweep-2"}) || w.opencode() != 103 {
		t.Fatalf("results %+v and %+v, bound to %v and %v, input %d", boundResult, freeResult, w.sweepsOf("bound"), w.sweepsOf("free"), w.opencode())
	}
}

// An earlier process read a part of a list that no request was bound to. The
// new process finishes that list first, and the request gets the next one.
func TestSweepRequestJoinsNoCommittedList(t *testing.T) {
	w := newSweepWorker(t)
	w.d.sessions["a"] = values(20, 1)
	calls := 0
	w.server.maintenance = func() bool { calls++; return calls > 1 }
	w.send("session", ScopeSession).result()
	w.idle()
	if counted := w.opencode(); counted == 0 || counted == 20 {
		t.Fatalf("input %d", counted)
	}
	w.server.maintenance = nil
	w.databases[0].schedule = databaseSchedule{now: w.clock.read}
	result := w.send("request", ScopeUsage).result()
	w.idle()
	if got := w.sweepsOf("request"); result.Usage.State != "completed" || !slices.Equal(got, []string{"sweep-2"}) || w.opencode() != 20 || w.coverage(w.core) != "complete" {
		t.Fatalf("result %+v, bound to %v, input %d", result, got, w.opencode())
	}
}

// Two requests of one business day carry different clocks. The first hands its
// open sweep over to the round of the second. A round of another day describes
// other totals: the request stays where it is, ends with what was read, and
// says that this is not all.
func TestSweepHandOverJoinsTheSameBusinessDay(t *testing.T) {
	for _, tc := range []struct {
		name  string
		later time.Duration
		joins bool
	}{{"same day", time.Minute, true}, {"another day", 24 * time.Hour, false}} {
		t.Run(tc.name, func(t *testing.T) {
			w := newSweepWorker(t)
			w.d.sessions["a"] = values(20, 1)
			at := func(offset time.Duration) func(*wireRequest) {
				return func(r *wireRequest) { r.CacheNow = w.now.Add(offset).UTC().Format(time.RFC3339Nano) }
			}
			held := w.gate("page", 0)
			first := w.send("cli-usage", ScopeUsage, at(tc.later))
			held.wait()
			queued := w.send("desktop", ScopeBoth, appRequest, at(0))
			if queued.answer().Type != "accepted" {
				t.Fatalf("the queued request: %+v", queued.answer())
			}
			held.open()
			got := first.result()
			queued.result()
			w.idle()
			path, _ := w.path("cli-usage")
			if moved := got.RoundID != path[0].RoundID; moved != tc.joins || (len(got.Usage.Issues) == 0) != tc.joins {
				t.Fatalf("result %+v of %s, path %+v", got.Usage, got.RoundID, path)
			}
			if tc.joins && path[1].RoundID != path[0].RoundID && !slices.ContainsFunc(path, func(r scanReceipt) bool { return r.RoundID == queued.answer().RoundID }) {
				t.Fatalf("moved over %+v, not to the queued round %s", path, queued.answer().RoundID)
			}
			if w.opencode() != 20 || w.coverage(w.core) != "complete" {
				t.Fatalf("input %d coverage %s", w.opencode(), w.coverage(w.core))
			}
		})
	}
}

// The App joins a round that is queued but does not run yet. Both cancel it
// once, and it ends once.
func TestQueuedRoundIsLaunchedOnce(t *testing.T) {
	w := newSweepWorker(t)
	from := newRoundWithID(w.home, "running", 1)
	from.cacheNow = func() time.Time { return w.now }
	w.server.round, w.server.nextObservation = from, 1
	t.Cleanup(func() { from.finishDone(nil) })
	close(from.inventoryObserved)
	roundRequests{server: w.server, round: from}.handOver(sweepDuty{next: true, again: true})
	next := w.server.pending
	if next == nil {
		t.Fatal("no round was queued")
	}
	cancel := next.cancelWork
	ends := make(chan struct{}, 2)
	next.afterTerminal = func() { ends <- struct{}{} }
	claim := w.send("app-claim", ScopeBoth, appRequest, func(r *wireRequest) { r.CacheNow = w.now.Add(time.Minute).UTC().Format(time.RFC3339Nano) })
	if claim.answer().Type != "accepted" {
		t.Fatalf("claim: %+v", claim.answer())
	}
	cancel()
	next.cancelWork()
	if err := w.server.completeRound(from, Result{RoundID: from.id}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ends:
	case <-time.After(w.patience):
		t.Fatal("the queued round did not end")
	}
	select {
	case <-ends:
		t.Fatal("the queued round ended twice")
	case <-time.After(time.Second):
	}
}

// The first request of a queued round cannot be written down. The round stays
// the only one that follows, and the next request joins it.
func TestQueuedRoundSurvivesARefusedRequest(t *testing.T) {
	w := newSweepWorker(t)
	from := newRoundWithID(w.home, "running", 1)
	from.cacheNow = func() time.Time { return w.now }
	w.server.round, w.server.nextObservation = from, 1
	ran := make(chan string, 3)
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(func() { from.finishDone(nil); unblock() })
	w.server.run = func(_ context.Context, _, _, id string, lockHeld bool) Result {
		if !lockHeld {
			t.Error("the writer must hold scan.lock")
		}
		ran <- id
		<-release
		return Result{RoundID: id, Usage: UsageResult{State: "completed"}, Session: SessionResult{State: "completed"}}
	}
	close(from.inventoryObserved)
	roundRequests{server: w.server, round: from}.handOver(sweepDuty{next: true, again: true})
	original := w.server.pending
	if original == nil {
		t.Fatal("no round was queued")
	}
	rename := installReceiptJournal
	installReceiptJournal = func(string, string) error { return errors.New("injected journal failure") }
	refused := w.send("refused", ScopeBoth).answer()
	installReceiptJournal = rename
	accepted := w.send("retry", ScopeBoth)
	if refused.Type != "rejected" || accepted.answer().Type != "accepted" || accepted.answer().RoundID != original.id {
		t.Fatalf("answers %+v and %+v, queued %s", refused, accepted.answer(), original.id)
	}
	if err := w.server.completeRound(from, Result{RoundID: from.id}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ran:
	case <-time.After(w.patience):
		t.Fatal("no writer started")
	}
	select {
	case second := <-ran:
		t.Fatalf("a second writer %s runs beside %s", second, original.id)
	case <-time.After(time.Second):
	}
	unblock()
	accepted.result()
	w.idle()
}

// A maintenance that waits lets the worker finish what it accepted. A new
// request is refused in every state of the worker, while the same request may
// still come back for its round and for its result.
func TestMaintenanceRefusesNewRequests(t *testing.T) {
	w := newSweepWorker(t)
	w.d.sessions["a"] = values(20, 1)
	w.server.maintenance = func() bool { return true }
	refused := func(id string) {
		t.Helper()
		if answer := w.send(id, ScopeSession).answer(); answer.Type != "rejected" {
			t.Fatalf("%s was accepted into %s", id, answer.RoundID)
		}
		if _, err := w.server.startOrJoin(w.home); err == nil {
			t.Fatalf("%s: a round was started without a request", id)
		}
	}
	refused("before any round")
	held := w.gate("page", 0)
	w.seedRound(map[string]Scope{"existing": ScopeUsage})
	if err := w.server.recoverReceipts(); err != nil {
		t.Fatal(err)
	}
	held.wait()
	existing := w.send("existing", ScopeUsage)
	refused("beside a round")
	held.open()
	result := existing.result()
	if ran := w.idle(); ran != 1 || result.RoundID != "seeded" || w.opencode() == 0 || w.coverage(w.core) != "partial" {
		t.Fatalf("%d rounds, result %+v, input %d", ran, result, w.opencode())
	}
	// It was stopped, and says so.
	if len(result.Usage.Issues) == 0 {
		t.Fatalf("result %+v", result)
	}
	if replay := w.send("existing", ScopeUsage).result(); replay.RoundID != result.RoundID {
		t.Fatalf("replayed %+v", replay)
	}
	refused("after the round")
}

func TestImportingProgressBeforeFirstBatch(t *testing.T) {
	for _, tc := range []struct {
		name          string
		failUsagePlan bool
	}{
		{name: "both plans ready"},
		{name: "usage plan failed", failUsagePlan: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBatchRounds(t)
			f.file("physical", 1000, true)
			d, source := newBatchDatabase(t, sourceid.OpenCode)
			d.sessions["database-member"] = []int64{5}
			f.databases = []*databaseSource{source}
			if tc.failUsagePlan {
				f.companions = &companionSource{
					plan: func(context.Context, *store.Store, []ingest.Source) (companionPlan, error) {
						return companionPlan{}, errors.New("usage companion planning failed")
					},
				}
			}

			var checkingSequence uint64
			var progress Progress
			f.run(t.Context(), false, func(r *round) {
				r.afterDiscovery = func([]ingest.Source) { checkingSequence = r.progressSnapshot().Sequence }
				r.beforeImport = func() { progress = r.progressSnapshot() }
			})
			if progress.Stage != "importing" {
				t.Fatalf("before first batch: stage = %q, want importing", progress.Stage)
			}
			if session := progress.Session; session.State != "processing" || session.Total == nil || *session.Total != 1 {
				t.Errorf("before first batch: session = %+v, want processing with total 1", session)
			}
			if tc.failUsagePlan {
				if progress.Usage.State != "failed" {
					t.Errorf("before first batch: usage = %+v, want failed", progress.Usage)
				}
				return
			}
			if usage := progress.Usage; usage.State != "processing" || usage.Total == nil || *usage.Total != 2 {
				t.Errorf("before first batch: usage = %+v, want processing with total 2", usage)
			}
			if progress.Sequence != checkingSequence+1 {
				t.Errorf("before first batch: progress sequence advanced from %d to %d, want one update", checkingSequence, progress.Sequence)
			}
		})
	}

	t.Run("session plan failed", func(t *testing.T) {
		f := newBatchRounds(t)
		f.file("physical", 1000, true)
		var progress Progress
		f.run(t.Context(), false, func(r *round) {
			r.openSessions = func(context.Context, string) (*store.Store, error) {
				return nil, errors.New("session store unavailable")
			}
			r.beforeImport = func() { progress = r.progressSnapshot() }
		})
		if progress.Stage != "importing" {
			t.Fatalf("before first batch: stage = %q, want importing", progress.Stage)
		}
		if session := progress.Session; session.State != "failed" {
			t.Errorf("before first batch: session = %+v, want failed", session)
		}
		if usage := progress.Usage; usage.State != "processing" || usage.Total == nil || *usage.Total != 1 {
			t.Errorf("before first batch: usage = %+v, want processing with total 1", usage)
		}
	})
}

// The usage count goes towards what the round's inventory accepted: files and
// members of the databases alike, whether they are read or only confirmed, and
// towards what was accepted before a member failed.
func TestProgressCountsTheAcceptedMembers(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		for _, client := range []sourceid.Client{sourceid.OpenCode, sourceid.Claude} {
			t.Run(string(client), func(t *testing.T) {
				f := newBatchRounds(t)
				d, source := newBatchDatabase(t, client)
				f.databases = []*databaseSource{source}
				f.file("physical", 1000, true)
				d.sessions = map[string][]int64{"a": values(3, 1), "b": {5}}
				check := func(name string, read, confirmed int) {
					t.Helper()
					r := f.complete(serving)
					progress := r.progressSnapshot()
					for domain, db := range map[*DomainProgress]*store.Store{&progress.Usage: f.core, &progress.Session: f.sessions} {
						accepted := count(t, db.DB, "SELECT source_count FROM inventory_runs WHERE inventory_id=?", r.inventoryID)
						if db == f.sessions && client == sourceid.OpenCode {
							if domain.Total == nil || int64(*domain.Total) != accepted || accepted != 1 {
								t.Fatalf("%s: session progress %+v of %d", name, *domain, accepted)
							}
							continue
						}
						if domain.Total == nil || int64(*domain.Total) != accepted || accepted != 3 || domain.Committed != read || domain.Skipped != confirmed {
							t.Fatalf("%s: progress %+v of %d", name, *domain, accepted)
						}
					}
				}
				check("first", 3, 0)
				d.staged = nil
				check("unchanged", 0, 3)
				d.sessions["b"], d.staged = []int64{5, 6}, nil
				slow := d.at
				d.at = func(ctx context.Context, point, name string) error {
					if (point == "page" || point == "read") && strings.HasPrefix(name, "b") {
						return errors.New("unreadable member")
					}
					if slow != nil {
						return slow(ctx, point, name)
					}
					return nil
				}
				check("unread member", 0, 2)
			})
		}
	})
}

// A member that the round's owed unit finished is met again by its full scan.
func TestProgressCountsAnOwedMemberOnce(t *testing.T) {
	f, d, _, _ := slicedRounds(t)
	d.sessions = map[string][]int64{"a": values(20, 1), "b": {5}}
	f.complete(true, waitingRound)
	f.file("today", 1000, true)
	f.file("older", 1000, false)
	d.pages = nil
	r := f.complete(true)
	progress := r.progressSnapshot().Usage
	if len(d.pages) == 0 || !strings.HasPrefix(d.pages[0], "b@") || f.coverage(f.core) != "complete" {
		t.Fatalf("pages %v coverage %s", d.pages, f.coverage(f.core))
	}
	if progress.Total == nil || *progress.Total != 4 || progress.Committed != 4 || progress.Skipped != 0 {
		t.Fatalf("progress %+v", progress)
	}
}

// Whatever keeps a round from reading the database reaches the request that
// waited for it, in both paths. The healthy file beside it still counts, the
// domain is completed, and a later good round has nothing left to report.
func TestDatabaseFailureIsVisibleToTheRequest(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		fail         func(d *batchDatabase, point, name string) error
	}{
		{"missing", "source_disappeared", func(_ *batchDatabase, point, _ string) error {
			if point == "capture" {
				return fmt.Errorf("fixture: %w", fs.ErrNotExist)
			}
			return nil
		}},
		{"no permission", "source_permission_denied", func(_ *batchDatabase, point, _ string) error {
			if point == "capture" {
				return fmt.Errorf("fixture: %w", fs.ErrPermission)
			}
			return nil
		}},
		{"unproven", "source_unreadable", func(_ *batchDatabase, point, _ string) error {
			if point == "capture" {
				return fmt.Errorf("fixture: %w", store.ErrContainerEvidence)
			}
			return nil
		}},
		{"unread member", "source_unreadable", func(_ *batchDatabase, point, name string) error {
			if (point == "page" || point == "read") && strings.HasPrefix(name, "a") {
				return errors.New("unreadable member")
			}
			return nil
		}},
		{"unread list", "source_unreadable", func(d *batchDatabase, point, _ string) error {
			if d.deferList = d.paged(); !d.paged() && point == "capture" || point == "list" {
				return errors.New("unreadable list")
			}
			return nil
		}},
		{"replaced", "source_changed", func(d *batchDatabase, point, _ string) error {
			if point == "page" || point == "read" {
				d.object = "object-2"
			}
			return nil
		}},
	} {
		for _, client := range []sourceid.Client{sourceid.OpenCode, sourceid.Claude} {
			if client == sourceid.Claude && (tc.name == "no permission" || tc.name == "unread list") {
				continue // the same as a missing database there
			}
			t.Run(tc.name+"/"+string(client), func(t *testing.T) {
				bothPaths(t, func(t *testing.T, serving bool) {
					f := newBatchRounds(t)
					d, source := newBatchDatabase(t, client)
					f.databases = []*databaseSource{source}
					d.sessions["a"] = values(3, 1)
					clean := func(r *round) {
						t.Helper()
						if issues := slices.Concat(r.result.Usage.Issues, r.result.Session.Issues); len(issues) != 0 {
							t.Fatalf("issues %+v", issues)
						}
					}
					clean(f.complete(serving))
					f.file("healthy", 1000, true)
					d.sessions["a"], d.staged = values(4, 1), nil
					d.at = func(_ context.Context, point, name string) error { return tc.fail(d, point, name) }
					r := f.complete(serving)
					want := []ingest.SourceIssue{{Path: batchSlot, Category: "transcript", Reason: tc.reason}}
					if !slices.Equal(r.result.Usage.Issues, want) || r.result.ErrorFor(ScopeBoth) != nil || f.input() < 1003 || f.coverage(f.core) != "partial" {
						t.Fatalf("usage %+v, input %d, coverage %s", r.result.Usage, f.input(), f.coverage(f.core))
					}
					// OpenCode has no session documents to miss.
					if client == sourceid.Claude && !slices.Equal(r.result.Session.Issues, want) || client == sourceid.OpenCode && len(r.result.Session.Issues) != 0 {
						t.Fatalf("session %+v", r.result.Session)
					}
					// A failure that waits for its retry is still one.
					if tc.name == "unread member" || tc.name == "unread list" {
						d.at = nil
						if client == sourceid.OpenCode {
							if r := f.complete(serving); !slices.Equal(r.result.Usage.Issues, want) {
								t.Fatalf("while it waits: %+v", r.result.Usage)
							}
						}
					}
					d.at, d.object, d.deferList, source.schedule.retries = nil, "object-1", false, nil
					r = f.complete(serving)
					for rounds := 0; f.coverage(f.core) != "complete" && rounds < 3; rounds++ {
						r = f.complete(serving)
					}
					if clean(r); f.input() != 1004 || f.coverage(f.core) != "complete" {
						t.Fatalf("input %d coverage %s", f.input(), f.coverage(f.core))
					}
				})
			})
		}
	}
}

// The request that waited for the database gets the issue over the wire. One
// that yielded normally on its way does not.
func TestSweepFailureIsVisibleToTheRequest(t *testing.T) {
	w := newSweepWorker(t)
	w.d.sessions["a"] = values(20, 1)
	if result := w.send("initial", ScopeUsage).result(); len(result.Usage.Issues) != 0 {
		t.Fatalf("result %+v", result.Usage)
	}
	if w.idle() < 2 {
		t.Fatal("the import never yielded")
	}
	w.d.err = fmt.Errorf("OpenCode source missing: %w", fs.ErrNotExist)
	result := w.send("missing", ScopeUsage).result()
	w.idle()
	slot, err := budgeted(func() (store.OpenCodeHistory, error) {
		return store.ReadOpenCodeHistory(t.Context(), w.root, w.slotKey())
	})
	if err != nil || slot.State != store.ContainerUnavailable || w.coverage(w.core) != "partial" {
		t.Fatalf("slot %+v, err %v, coverage %s", slot, err, w.coverage(w.core))
	}
	if want := []ingest.SourceIssue{{Path: batchSlot, Category: "transcript", Reason: "source_disappeared"}}; result.ErrorFor(ScopeUsage) != nil || !slices.Equal(result.Usage.Issues, want) {
		t.Fatalf("result %+v", result.Usage)
	}
	if replay := w.send("missing", ScopeUsage).result(); !slices.Equal(replay.Usage.Issues, result.Usage.Issues) {
		t.Fatalf("replayed %+v", replay.Usage)
	}
}

// A session that was written after the list gets its round at once, also while
// the current axis of another session waits for its retry. That retry does not
// ask for rounds of its own.
func TestSweepGrowthDoesNotWaitForARetry(t *testing.T) {
	w := newSweepWorker(t)
	w.d.sessions["a"] = values(3, 1)
	w.current.pending = []string{"a"}
	w.current.read = func(context.Context, string) error { return store.ErrCurrentConflict }
	appended := false
	w.on(func(_ context.Context, point, _ string) error {
		if point == "page" && !appended {
			w.d.sessions["appended"], appended = []int64{100}, true
		}
		return nil
	})
	w.send("session", ScopeSession).result()
	if rounds := w.idle(); rounds != 2 || w.opencode() != 103 || len(w.current.attempts) == 0 || w.coverage(w.core) != "complete" {
		t.Fatalf("%d rounds, input %d, current attempts %v, coverage %s", rounds, w.opencode(), w.current.attempts, w.coverage(w.core))
	}
	if retry := w.databases[0].schedule.retries[currentUnit+"a"]; retry.failures == 0 {
		t.Fatal("the current axis does not wait")
	}
}

// A source that cannot tell whether it grew is asked again later, not in one
// round after another.
func TestSweepUnknownGrowthIsNoLoop(t *testing.T) {
	w := newSweepWorker(t)
	w.d.sessions["a"] = values(3, 1)
	w.databases[0].grown = func(context.Context, ingest.ContainerCapture) (bool, error) { return false, errors.New("no answer") }
	w.send("session", ScopeSession).result()
	if rounds := w.idle(); rounds != 1 || w.opencode() != 3 {
		t.Fatalf("%d rounds, input %d", rounds, w.opencode())
	}
	if retry := w.databases[0].schedule.retries[growthUnit]; retry.failures != 1 {
		t.Fatalf("retry %+v", retry)
	}
}

// The binding of a request to its list is in place, but its directory was not
// synchronized. No page is read before a later write proves it durable, in the
// worker that wrote it and in one that finds it. If nothing can prove it, the
// request ends without a page and with an issue.
func TestSweepReadsNothingBeforeItsBindingIsDurable(t *testing.T) {
	for _, recovered := range []bool{false, true} {
		for _, lasting := range []bool{false, true} {
			t.Run(fmt.Sprintf("recovered=%t/lasting=%t", recovered, lasting), func(t *testing.T) {
				w := newSweepWorker(t)
				w.d.sessions["a"] = values(3, 1)
				if recovered {
					w.seedRound(map[string]Scope{"request": ScopeUsage})
					if _, err := w.server.journal.amend(func(receipt *scanReceipt) bool { receipt.Sweep = "sweep-1"; return true }); err != nil {
						t.Fatal(err)
					}
					journal, err := openReceiptJournal(w.root)
					if err != nil {
						t.Fatal(err)
					}
					w.server.journal = journal
				}
				keep := syncReceiptDirectory
				refused, durable, early := 0, false, false
				syncReceiptDirectory = func(path string) error {
					raw, err := os.ReadFile(filepath.Join(path, receiptJournalFilename))
					var document receiptJournalDocument
					if err = errors.Join(err, json.Unmarshal(raw, &document)); err != nil {
						return err
					}
					if document.Version == boundReceiptJournalVersion && (refused == 0 || lasting) {
						refused++
						return errors.New("directory sync refused")
					}
					if err = keep(path); err == nil && document.Version == boundReceiptJournalVersion {
						durable = true
					}
					return err
				}
				w.on(func(_ context.Context, point, _ string) error {
					early = early || point == "page" && !durable
					return nil
				})
				if recovered {
					if err := w.server.recoverReceipts(); err != nil {
						t.Fatal(err)
					}
				}
				result := w.send("request", ScopeUsage).result()
				w.idle()
				if refused == 0 || early {
					t.Fatalf("refused %d times, a page was read before the binding was durable: %t", refused, early)
				}
				// A recovered binding whose first confirmation fails ends the round's
				// candidate like any other failure of it, and its request with it.
				read := !lasting && !recovered
				if (len(result.Usage.Issues) == 0) != read || read && w.opencode() != 3 || lasting && len(w.d.pages) != 0 {
					t.Fatalf("result %+v, input %d, pages %v", result.Usage, w.opencode(), w.d.pages)
				}
				lasting, refused = false, 1
				w.clock.advance(time.Hour)
				w.send("after", ScopeUsage).result()
				if w.idle(); w.opencode() != 3 || w.coverage(w.core) != "complete" {
					t.Fatalf("input %d coverage %s", w.opencode(), w.coverage(w.core))
				}
			})
		}
	}
}

func TestSweepCompletedReceiptDoesNotInheritAnotherRequestsUnmetIssue(t *testing.T) {
	w := newSweepWorker(t)
	w.d.sessions["a"] = values(20, 1)
	maintenance := false
	w.server.maintenance = func() bool { return maintenance }
	w.on(func(_ context.Context, point, _ string) error {
		if point == "page" && len(w.d.pages) == 10 {
			// Maintenance begins just before the original generation's last
			// member commits. The earlier request reaches its own target.
			w.server.mu.Lock()
			maintenance = true
			w.server.mu.Unlock()
		}
		return nil
	})
	held := w.gate("page", 0)
	earlier := w.send("earlier", ScopeUsage)
	held.wait()
	later := w.send("later", ScopeBoth)
	if later.answer().Type != "accepted" {
		t.Fatalf("later request not accepted: %+v", later.answer())
	}
	held.open()
	firstResult, secondResult := earlier.result(), later.result()
	w.idle()
	firstPath, firstJournal := w.path("earlier")
	if last := firstPath[len(firstPath)-1]; last.State != receiptTerminal ||
		firstJournal[len(firstJournal)-1].history != store.OpenCodeHistoryComplete ||
		w.opencode() != 20 || len(w.sweepsOf("later")) != 0 || len(secondResult.Usage.Issues) != 1 || secondResult.Usage.Issues[0].Reason != "source_unreadable" {
		t.Fatalf("did not reach the two-obligation boundary: first=%+v second=%+v", firstResult.Usage, secondResult.Usage)
	}
	if firstResult.RoundID != secondResult.RoundID || len(firstResult.Usage.Issues) != 0 {
		t.Fatalf("completed scanner receipt inherited an unmet receipt's issue: first=%+v second=%+v rounds=%s/%s",
			firstResult.Usage.Issues, secondResult.Usage.Issues, firstResult.RoundID, secondResult.RoundID)
	}
	for id, want := range map[string]Result{"earlier": firstResult, "later": secondResult} {
		scope := ScopeUsage
		if id == "later" {
			scope = ScopeBoth
		}
		path, _ := w.path(id)
		saved := path[len(path)-1].Result
		replay := w.send(id, scope).result()
		if saved == nil || !slices.Equal(saved.Usage.Issues, want.Usage.Issues) || !slices.Equal(replay.Usage.Issues, want.Usage.Issues) || replay.RoundID != want.RoundID {
			t.Fatalf("%s saved=%+v replay=%+v", id, saved, replay)
		}
	}
}

func TestMaintenanceAtGrowthSuccessorBarrier(t *testing.T) {
	for _, claim := range []bool{false, true} {
		t.Run(fmt.Sprintf("claimed=%t", claim), func(t *testing.T) {
			var successor *round
			w := newSweepWorker(t)
			w.d.sessions["a"] = values(3, 1)
			reached, release := make(chan struct{}), make(chan struct{})
			open := sync.OnceFunc(func() { close(release) })
			t.Cleanup(open)
			var appended, blocked bool
			w.on(func(ctx context.Context, point, _ string) error {
				if point == "page" && !appended {
					w.d.sessions["late"], appended = []int64{100}, true
				}
				if point == "container" && !blocked {
					w.server.mu.Lock()
					pending := w.server.pending
					stop := pending != nil && pending.unclaimed
					if stop {
						successor = pending
					}
					w.server.mu.Unlock()
					if stop {
						blocked = true
						close(reached)
						select {
						case <-release:
						case <-ctx.Done():
							return ctx.Err()
						}
					}
				}
				return nil
			})
			first := w.send("session-only", ScopeSession)
			select {
			case <-reached:
			case <-time.After(20 * time.Second):
				t.Fatal("growth successor was not pending at publication")
			}
			var accepted *sweepRequest
			if claim {
				accepted = w.send("claim", ScopeUsage)
				if answer := accepted.answer(); answer.Type != "accepted" || answer.RoundID != successor.id {
					t.Fatalf("claim: %+v", answer)
				}
			}
			waitForMaintenanceIntent(t, w.root)
			refused := w.send("during-maintenance", ScopeSession)
			if answer := refused.answer(); answer.Type != "rejected" {
				t.Fatalf("worker missed the maintenance intent: %+v", answer)
			}
			open()
			first.result()
			// nextObservation counts allocations, including cancelled successors.
			if allocated := w.idle(); allocated != 2 {
				t.Fatalf("allocated %d rounds", allocated)
			}
			if claim {
				// This slice commits the growth but yields before closing the
				// sweep. Maintenance permits draining it, not a third round.
				got := accepted.result()
				if got.Usage.State != "completed" || got.RoundID != successor.id ||
					!slices.Equal(w.sweepsOf("claim"), []string{"sweep-2"}) || successor.duty.sweep != "sweep-2" ||
					len(got.Usage.Issues) != 1 || got.Usage.Issues[0].Reason != "source_unreadable" {
					t.Fatalf("accepted: %+v duty=%+v", got, successor.duty)
				}
			}
			if ran := !successor.snapshot().StartedAt.IsZero(); ran != claim || w.opencode() != map[bool]int64{false: 3, true: 103}[claim] {
				t.Fatalf("claimed=%t ran=%t tokens=%d", claim, ran, w.opencode())
			}
		})
	}
}
