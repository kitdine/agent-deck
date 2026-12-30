package scanruntime

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
	"golang.org/x/sys/unix"
)

const (
	openCodeWorkerMode = "AGENTDECK_OPENCODE_S4_MODE"
	openCodeWorkerDir  = "AGENTDECK_OPENCODE_S4_DIR"
	openCodeWorkerCLI  = "s4-cli"
	openCodeWorkerRows = 5
	openCodeWorkerWait = 45 * time.Second // Deadlock guard for the fixture's IPC.
)

func TestOpenCodeScanWorkerProcess(t *testing.T) {
	mode := os.Getenv(openCodeWorkerMode)
	if mode == "" {
		return
	}
	base := os.Getenv(openCodeWorkerDir)
	home, tmp := filepath.Join(base, "home"), filepath.Join(base, "tmp")
	if !filepath.IsAbs(base) || os.Getenv("TMPDIR") != tmp {
		t.Fatal("invalid private OpenCode worker environment")
	}
	if err := openCodeWorkerMarker(base, "fixture"); err != nil {
		t.Fatal(err)
	}
	// TestMain gives even subprocesses their own home before running a test.
	// This worker needs the marked parent's synthetic source and no other home.
	t.Setenv("HOME", home)
	root := filepath.Join(base, "state")
	if mode == "restored" {
		root = filepath.Join(base, "restored")
	}
	switch mode {
	case "default":
		if err := Serve(t.Context(), root); err != nil {
			t.Fatal(err)
		}
	case "maintain":
		release, err := AcquireMaintenance(t.Context(), root, openCodeWorkerWait)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := release(); err != nil {
				t.Error(err)
			}
		}()
		receipt, err := readOpenCodeWorkerReceipt(root, openCodeWorkerCLI)
		if err != nil || receipt.State != receiptTerminal || receipt.Result == nil {
			t.Fatalf("maintenance entered before the CLI receipt was terminal: %+v, %v", receipt, err)
		}
		signalRecovery(t, base, "maintenance-held")
		if err := waitOpenCodeWorkerFile(t.Context(), base, "maintenance-release"); err != nil {
			t.Fatal(err)
		}
	case "grow", "drain", "drain-yield", "unclaimed", "resume", "before-freeze", "before-page", "after-page", "after-handover", "after-history", "recover-pages", "recover-app", "restored", "cancel-view", "cancel-page":
		serveOpenCodeWorkerFixture(t, base, home, root, mode)
	default:
		t.Fatalf("unexpected OpenCode worker fixture mode %q", mode)
	}
}

func serveOpenCodeWorkerFixture(t *testing.T, base, home, root, mode string) {
	t.Helper()
	if ProtocolVersion != 4 {
		t.Fatalf("S4 fixture expects Protocol v4, got %d", ProtocolVersion)
	}
	registry, err := ingest.RegisterOpenCodeFormat(ingest.DefaultRegistry())
	if err != nil {
		t.Fatal(err)
	}
	source := newOpenCodeDatabase(home, root)
	adapter := source.adapter.(*openCodeDatabase)
	// Clamp real SQLite pages to three records so a small WAL fixture can
	// exercise the real head, page, commit, and hand-over paths.
	source.pages = ledgerRollbackPages{historyPages: source.pages, beforeTail: func() {}}
	clock := &batchClock{now: time.Now()}
	source.schedule.now = clock.read

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var failure error
	var failOnce sync.Once
	fail := func(err error) {
		failOnce.Do(func() { failure = err; cancel() })
	}
	mark := func(name string) error {
		return os.WriteFile(filepath.Join(base, name), nil, 0600)
	}
	gate := func(name string) error {
		if err := mark(name); err != nil {
			return err
		}
		return waitOpenCodeWorkerFile(ctx, base, name+"-release")
	}
	var prior *store.Store
	bindings := 0
	targetSweep := ""
	targetPages := 0
	pausedInitialList := false
	pausedLaterList := false
	bind := source.bind
	source.bind = func(core *store.Store, registry *ingest.Registry, metrics *ingest.Metrics, awaitsSweep func(string) bool) {
		bind(core, registry, metrics, awaitsSweep)
		if core != nil {
			if prior != nil && prior.DB.PingContext(ctx) == nil {
				fail(errors.New("previous round core is still open"))
				return
			}
			prior = core
			bindings++
			if err := mark(fmt.Sprintf("%s-core-%d", mode, bindings)); err != nil {
				fail(err)
			}
		}
	}
	hold := func(name string) {
		if err := gate(name); err != nil {
			fail(err)
		}
	}
	if mode == "after-history" {
		grown := source.grown
		source.grown = func(ctx context.Context, capture ingest.ContainerCapture) (bool, error) {
			more, err := grown(ctx, capture)
			hold("after-history")
			return more, err
		}
	}
	adapter.observe = func(unit openCodeUnit) {
		if ctx.Err() != nil {
			return
		}
		if adapter.core == nil {
			fail(errors.New("OpenCode source operation without a round core"))
			return
		}
		switch mode {
		case "resume", "restored", "recover-app", "after-history":
			return
		case "recover-pages":
			if unit.Kind == "page" {
				targetPages++
				data := fmt.Sprintf("%s\n%s\n%d\n", adapter.sweep, unit.Key, unit.Rows)
				if err := os.WriteFile(filepath.Join(base, fmt.Sprintf("recovered-page-%d", targetPages)), []byte(data), 0600); err != nil {
					fail(err)
				}
			}
			return
		case "before-freeze":
			if unit.Kind == "list" {
				hold("before-freeze")
			}
			return
		case "before-page", "after-page", "after-handover":
			if unit.Kind == "page" {
				targetPages++
				if mode == "after-handover" && targetPages == 1 {
					receipt, err := readOpenCodeWorkerReceipt(root, openCodeWorkerCLI)
					if err != nil || receipt.RoundID == "" {
						fail(fmt.Errorf("missing first page receipt: %v", err))
						return
					}
					if err := os.WriteFile(filepath.Join(base, "first-page-round"), []byte(receipt.RoundID), 0600); err != nil {
						fail(err)
						return
					}
					clock.advance(databaseSlice)
				}
				if (mode == "before-page" && targetPages == 1) || (mode != "before-page" && targetPages == 2) {
					hold(mode)
				}
			}
			return
		case "cancel-view", "cancel-page":
			if mode == "cancel-"+unit.Kind {
				hold(mode)
			}
			return
		}
		if mode == "grow" && unit.Kind == "list" && !pausedInitialList {
			pausedInitialList = true
			hold("initial-list")
			return
		}
		if unit.Kind == "list" && targetSweep != "" && adapter.sweep != targetSweep &&
			(mode == "grow" || mode == "unclaimed") && !pausedLaterList {
			pausedLaterList = true
			hold("later-list")
			return
		}
		if unit.Kind != "page" {
			return
		}
		if targetSweep == "" {
			targetSweep = adapter.sweep
		}
		if adapter.sweep != targetSweep {
			if err := mark("later-page"); err != nil {
				fail(err)
			}
			return
		}
		targetPages++
		switch {
		case targetPages == 1:
			if mode != "drain" {
				clock.advance(databaseSlice)
			}
			hold("first-page")
		case targetPages == 2 && mode == "grow":
			hold("tail-page")
		}
	}

	// This override is confined to the isolated test binary and exact home.
	clientDatabases = func(requestRoot, requestHome string) []*databaseSource {
		if requestRoot == root && requestHome == home {
			return []*databaseSource{source}
		}
		return nil
	}
	if err := serve(ctx, root, registry); err != nil {
		t.Fatal(err)
	}
	if failure != nil {
		t.Fatal(failure)
	}
	if adapter.core != nil || adapter.ledger != nil {
		t.Fatal("OpenCode retained its round store or ledger after worker exit")
	}
	if mode == "recover-app" {
		if prior != nil {
			t.Fatal("worker reopened a scan for a crashed App-only request")
		}
	} else if prior == nil || prior.DB.PingContext(t.Context()) == nil {
		t.Fatal("worker did not close its last round core")
	}
}

type openCodeWorkerFixture struct {
	t                       *testing.T
	base, home, root, state string
	endpoint                string
	native                  *openCodeScanFixture
	wal                     *sql.DB
}

func newOpenCodeWorkerFixture(t *testing.T) *openCodeWorkerFixture {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("requires Darwin OpenCode object birth times")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, tmp := filepath.Join(base, "home"), filepath.Join(base, "tmp")
	for _, path := range []string{home, tmp} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", tmp)
	signalRecovery(t, base, "fixture")
	root, state, err := prepareStateRoot(filepath.Join(base, "state"))
	if err != nil {
		t.Fatal(err)
	}
	endpoint := openCodeFixtureSocket(t, root, state)
	f := &openCodeWorkerFixture{t: t, base: base, home: home, root: root, state: state, endpoint: endpoint}
	f.native = &openCodeScanFixture{t: t, home: home, root: root}
	f.wal = f.native.create(true)
	f.native.session(f.wal, "worker-session", 1)
	for i := 1; i <= openCodeWorkerRows; i++ {
		f.appendMessage(i)
	}
	return f
}

func openCodeFixtureSocket(t *testing.T, root, state string) string {
	t.Helper()
	endpoint, err := socketPath(root, state)
	if err != nil {
		t.Fatal(err)
	}
	locator := filepath.Join(root, runtimeParentLocator)
	parent, found, err := readRuntimeParentLocator(locator)
	if err != nil {
		t.Fatal(err)
	}
	if found {
		if parent != filepath.Dir(filepath.Dir(endpoint)) {
			t.Fatalf("runtime directory does not match the private state's locator: %q", parent)
		}
		t.Logf("owned scan runtime directory: %s", parent)
		t.Cleanup(func() {
			current, found, err := readRuntimeParentLocator(locator)
			if err != nil || !found || current != parent {
				t.Errorf("runtime directory locator changed before cleanup: %q %v", current, err)
			} else if err := os.RemoveAll(parent); err != nil {
				t.Error(err)
			} else {
				t.Logf("removed owned scan runtime directory: %s", parent)
			}
		})
	}
	return endpoint
}

func (f *openCodeWorkerFixture) appendMessage(i int) {
	id := fmt.Sprintf("m%02d", i)
	f.native.message(f.wal, "worker-session", id, i, i*10, i)
	f.native.exec(f.wal, `UPDATE session_message
		SET data=json_set(data,'$.tokens.reasoning',3,'$.tokens.cache.read',4,'$.tokens.cache.write',5)
		WHERE id=?`, id)
}

func (f *openCodeWorkerFixture) start(mode string) *recoveryProcess {
	f.t.Helper()
	binary, err := os.Executable()
	if err != nil {
		f.t.Fatal(err)
	}
	p := &recoveryProcess{
		Cmd:  exec.Command(binary, "-test.run=^TestOpenCodeScanWorkerProcess$", "-test.timeout=4m"),
		done: make(chan struct{}),
	}
	p.Dir = f.base
	p.Env = []string{
		openCodeWorkerMode + "=" + mode,
		openCodeWorkerDir + "=" + f.base,
		"HOME=" + f.home,
		"TMPDIR=" + filepath.Join(f.base, "tmp"),
		"PATH=/usr/bin:/bin:/usr/sbin:/sbin",
	}
	p.Stdout, p.Stderr = &p.out, &p.out
	if err := p.Start(); err != nil {
		f.t.Fatal(err)
	}
	f.t.Logf("started private OpenCode %s process PID %d", mode, p.Process.Pid)
	go func() {
		p.err = p.Wait()
		close(p.done)
	}()
	f.t.Cleanup(func() {
		select {
		case <-p.done:
		default:
			_ = p.Process.Kill()
			<-p.done
		}
		if f.t.Failed() {
			f.t.Logf("%s child: %s", mode, p.out.String())
		}
	})
	if mode != "maintain" {
		p.waitUntil(f.t, func() bool {
			conn, err := net.DialTimeout("unix", f.endpoint, 100*time.Millisecond)
			if err != nil {
				return false
			}
			conn.Close()
			return true
		})
	}
	return p
}

func openCodeWorkerMarker(base, name string) error {
	_, err := os.Stat(filepath.Join(base, name))
	return err
}

func waitOpenCodeWorkerFile(ctx context.Context, base, name string) error {
	ctx, cancel := context.WithTimeout(ctx, openCodeWorkerWait)
	defer cancel()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		if err := openCodeWorkerMarker(base, name); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for %s: %w", name, ctx.Err())
		case <-tick.C:
		}
	}
}

func (f *openCodeWorkerFixture) wait(p *recoveryProcess, name string) {
	f.t.Helper()
	p.waitUntil(f.t, func() bool { return openCodeWorkerMarker(f.base, name) == nil })
}

func (f *openCodeWorkerFixture) release(name string) {
	f.t.Helper()
	signalRecovery(f.t, f.base, name+"-release")
}

func (f *openCodeWorkerFixture) client(id string) Client {
	return Client{
		StateRoot: f.root, Home: f.home, RequestID: id,
		OnPublication: func(desktop.ServingSnapshot) {}, // Request the serving path.
		Launch: func(context.Context, string) error {
			return errors.New("fixture unexpectedly tried to launch another worker")
		},
	}
}

type openCodeWorkerReply struct {
	result Result
	err    error
}

type openCodeWorkerRequest struct {
	cancel   context.CancelFunc
	reply    chan openCodeWorkerReply
	progress chan struct{}
}

func (f *openCodeWorkerFixture) request(id string, scope Scope) openCodeWorkerRequest {
	return f.makeRequest(f.client(id), scope)
}

func (f *openCodeWorkerFixture) appRequest(id string, scope Scope) openCodeWorkerRequest {
	client := f.client(id)
	client.AppOwned = true
	return f.makeRequest(client, scope)
}

func (f *openCodeWorkerFixture) makeRequest(client Client, scope Scope) openCodeWorkerRequest {
	ctx, cancel := context.WithTimeout(f.t.Context(), 3*openCodeWorkerWait)
	f.t.Cleanup(cancel)
	r := openCodeWorkerRequest{
		cancel: cancel, reply: make(chan openCodeWorkerReply, 1), progress: make(chan struct{}),
	}
	connected := sync.OnceFunc(func() { close(r.progress) })
	go func() {
		result, err := client.RequestWithProgress(ctx, scope, func(Progress) { connected() })
		r.reply <- openCodeWorkerReply{result: result, err: err}
	}()
	return r
}

// The Client has validated the accepted frame before reporting progress.
// Keep the worker gated until the reconnect is subscribed.
func (r openCodeWorkerRequest) waitProgress(t *testing.T) {
	t.Helper()
	select {
	case <-r.progress:
	case reply := <-r.reply:
		t.Fatalf("Client completed before progress: %+v", reply)
	case <-time.After(openCodeWorkerWait):
		t.Fatal("the Client did not reach its accepted subscription")
	}
}

func (r openCodeWorkerRequest) await(t *testing.T) openCodeWorkerReply {
	t.Helper()
	select {
	case reply := <-r.reply:
		return reply
	case <-time.After(openCodeWorkerWait):
		t.Fatal("the Client did not finish")
		return openCodeWorkerReply{}
	}
}

func readOpenCodeWorkerReceipt(root, id string) (scanReceipt, error) {
	data, err := os.ReadFile(filepath.Join(root, receiptJournalFilename))
	if err != nil {
		return scanReceipt{}, err
	}
	var document receiptJournalDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return scanReceipt{}, err
	}
	var found scanReceipt
	for _, receipt := range document.Entries {
		if receipt.ID != id {
			continue
		}
		if found.ID != "" {
			return scanReceipt{}, fmt.Errorf("duplicate receipt %s", id)
		}
		found = receipt
	}
	return found, nil
}

func (f *openCodeWorkerFixture) bound(scope Scope) scanReceipt {
	f.t.Helper()
	r, err := readOpenCodeWorkerReceipt(f.root, openCodeWorkerCLI)
	if err != nil || r.State != receiptAccepted || r.Sweep == "" || r.RoundID == "" ||
		r.AcceptedAt.IsZero() || r.AppOwned || r.Scope != scope || r.StateID != f.state || r.Home != f.home {
		f.t.Fatalf("expected a bound CLI receipt: %+v, %v", r, err)
	}
	return r
}

func (f *openCodeWorkerFixture) terminal(accepted scanReceipt, reply openCodeWorkerReply) {
	f.t.Helper()
	if reply.err != nil || reply.result.ErrorFor(accepted.Scope) != nil ||
		reply.result.Usage.State != "completed" || len(reply.result.Usage.Issues) != 0 {
		f.t.Fatalf("CLI result %+v, %v", reply.result, reply.err)
	}
	r, err := readOpenCodeWorkerReceipt(f.root, accepted.ID)
	if err != nil || r.State != receiptTerminal || r.Sweep != "" || r.TerminalAt == nil ||
		r.Result == nil || r.Result.ErrorFor(accepted.Scope) != nil ||
		r.RoundID != reply.result.RoundID || r.Result.RoundID != reply.result.RoundID ||
		!r.AcceptedAt.Equal(accepted.AcceptedAt) || r.Scope != accepted.Scope {
		f.t.Fatalf("durable CLI receipt %+v, %v, result %+v", r, err, reply.result)
	}
}

func (f *openCodeWorkerFixture) cancelWait(r openCodeWorkerRequest) {
	f.t.Helper()
	r.cancel()
	if reply := r.await(f.t); !errors.Is(reply.err, context.Canceled) {
		f.t.Fatalf("disconnect returned %+v, want context cancellation", reply)
	}
}

func (f *openCodeWorkerFixture) checkLedger(n int, finalized bool) {
	f.t.Helper()
	core, err := store.OpenReadOnly(f.t.Context(), f.root)
	if err != nil {
		f.t.Fatal(err)
	}
	defer core.Close()
	var lineage string
	if err := core.DB.QueryRow(`SELECT lineage FROM logical_container_registrations
		WHERE container_slot='local-db'`).Scan(&lineage); err != nil || lineage == "" {
		f.t.Fatalf("lineage %q, %v", lineage, err)
	}
	want := make(map[string][5]int, n)
	for i := 1; i <= n; i++ {
		id := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("m%02d", i)))
		want["opencode:"+lineage+":"+id] = [5]int{i, 2, 3, 4, 5}
	}
	checkOpenCodeWorkerFacts(f.t, core.DB, want, `SELECT event_key,
		json_extract(facts_json,'$.opencode.input'),json_extract(facts_json,'$.opencode.output'),
		json_extract(facts_json,'$.opencode.reasoning'),json_extract(facts_json,'$.opencode.cache_read'),
		json_extract(facts_json,'$.opencode.cache_write')
		FROM usage_events JOIN usage_request_facts USING(event_key)`)
	if finalized {
		checkOpenCodeWorkerFacts(f.t, core.DB, want, `SELECT record_key,tokens_input,tokens_output,
			tokens_reasoning,tokens_cache_read,tokens_cache_write FROM opencode_record_state
			JOIN opencode_session_state USING(source_key)
			WHERE record_kind='current' AND generation=current_generation`)
		var done int
		var state string
		if err := core.DB.QueryRow("SELECT history_done,current_status FROM opencode_session_state").
			Scan(&done, &state); err != nil || done != 1 || state != "finalized" {
			f.t.Fatalf("history_done=%d current_status=%s, %v", done, state, err)
		}
	}
}

func checkOpenCodeWorkerFacts(t *testing.T, db *sql.DB, want map[string][5]int, query string) {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := make(map[string]bool, len(want))
	for rows.Next() {
		var key string
		var counts [5]int
		if err := rows.Scan(&key, &counts[0], &counts[1], &counts[2], &counts[3], &counts[4]); err != nil {
			t.Fatal(err)
		}
		expected, found := want[key]
		if !found || seen[key] || counts != expected {
			t.Fatalf("ledger key %q counts=%v want=%v found=%v repeated=%v", key, counts, expected, found, seen[key])
		}
		seen[key] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(seen) != len(want) {
		t.Fatalf("observed %d keys, want %d", len(seen), len(want))
	}
}

func (f *openCodeWorkerFixture) startMaintenance() *recoveryProcess {
	f.t.Helper()
	p := f.start("maintain")
	p.waitUntil(f.t, func() bool {
		lock, err := tryIntent(f.root, unix.LOCK_SH)
		if lock != nil {
			lock.Close()
		}
		return errors.Is(err, errMaintenance)
	})
	if err := openCodeWorkerMarker(f.base, "maintenance-held"); !errors.Is(err, os.ErrNotExist) {
		f.t.Fatalf("maintenance was already inside the worker's barrier: %v", err)
	}
	f.assertScanLockBusy()
	refused := f.request("s4-refused", ScopeUsage).await(f.t)
	if refused.err == nil || refused.err.Error() != errMaintenance.Error() {
		f.t.Fatalf("new request during maintenance: %+v", refused)
	}
	if r, err := readOpenCodeWorkerReceipt(f.root, "s4-refused"); err != nil || r.ID != "" {
		f.t.Fatalf("rejected request has a durable receipt: %+v, %v", r, err)
	}
	return p
}

func (f *openCodeWorkerFixture) assertScanLockBusy() {
	f.t.Helper()
	lock, err := store.AcquireScanLock(f.t.Context(), f.root, 0)
	if lock != nil {
		lock.Release()
	}
	if !errors.Is(err, store.ErrStateBusy) {
		f.t.Fatalf("second writer should be excluded: %v", err)
	}
}

func (f *openCodeWorkerFixture) assertMaintenanceHeld(maint, worker *recoveryProcess) {
	f.t.Helper()
	f.wait(maint, "maintenance-held")
	worker.finish(f.t)
	f.assertScanLockBusy()
	ctx, cancel := context.WithTimeout(f.t.Context(), openCodeWorkerWait)
	defer cancel()
	if err := Serve(ctx, f.root); !errors.Is(err, errMaintenance) {
		f.t.Fatalf("competing Serve during maintenance: %v", err)
	}
}

func TestOpenCodeScanWorkerSuccessor(t *testing.T) {
	f := newOpenCodeWorkerFixture(t)
	p := f.start("grow")
	first := f.request(openCodeWorkerCLI, ScopeUsage)
	f.wait(p, "initial-list")
	app := f.appRequest("s4-grow-app", ScopeUsage)
	app.waitProgress(t)
	queuedCLI := f.request("s4-grow-queued-cli", ScopeUsage)
	queuedCLI.waitProgress(t)
	queued := f.receipt("s4-grow-queued-cli")
	if got := f.receipt("s4-grow-app"); !got.AppOwned || got.RoundID != queued.RoundID ||
		queued.RoundID == f.receipt(openCodeWorkerCLI).RoundID {
		t.Fatalf("App and CLI did not share the pending round: App=%+v CLI=%+v", got, queued)
	}
	f.cancelWait(app)
	f.release("initial-list")
	f.wait(p, "first-page")
	accepted := f.bound(ScopeUsage)
	f.appendMessage(openCodeWorkerRows + 1)
	first.waitProgress(t)
	f.cancelWait(first)
	reconnected := f.request(openCodeWorkerCLI, ScopeUsage)
	reconnected.waitProgress(t)
	f.release("first-page")

	f.wait(p, "tail-page")
	moved := f.bound(ScopeUsage)
	if moved.Sweep != accepted.Sweep || moved.RoundID == accepted.RoundID ||
		!moved.AcceptedAt.Equal(accepted.AcceptedAt) {
		t.Fatalf("same request did not hand over the original frozen sweep: before=%+v after=%+v", accepted, moved)
	}
	select {
	case reply := <-reconnected.reply:
		t.Fatalf("CLI returned before the tail page committed: %+v", reply)
	default:
	}
	f.release("tail-page")

	f.wait(p, "later-list")
	f.terminal(accepted, reconnected.await(t))
	f.checkLedger(openCodeWorkerRows, false)
	// No new request offers the later sweep a round. It must finish on this
	// worker, using a later live binding on the same source slot.
	f.release("later-list")
	p.finish(t)
	f.terminal(queued, queuedCLI.await(t))
	if err := openCodeWorkerMarker(f.base, "grow-core-3"); err != nil {
		t.Fatalf("worker did not observe three distinct round cores: %v", err)
	}
	f.checkLedger(openCodeWorkerRows+1, true)
}

func TestOpenCodeScanWorkerDefaultIsDisabled(t *testing.T) {
	f := newOpenCodeWorkerFixture(t)
	p := f.start("default")
	reply := f.request("s4-default", ScopeBoth).await(t)
	if reply.err != nil || reply.result.ErrorFor(ScopeBoth) != nil {
		t.Fatalf("default worker: %+v", reply)
	}
	p.finish(t)
	if _, ok := ingest.DefaultRegistry().DefaultFormat(sourceid.OpenCode); ok {
		t.Fatal("default format admits OpenCode")
	}
	if rows := f.scalar("SELECT count(*) FROM logical_container_registrations"); rows != "0" {
		t.Fatalf("default worker registered a synthetic database: %s slots", rows)
	}
}

func TestOpenCodeScanWorkerMaintenance(t *testing.T) {
	t.Run("accepted-cli-drains", func(t *testing.T) {
		f := newOpenCodeWorkerFixture(t)
		p := f.start("drain")
		first := f.request(openCodeWorkerCLI, ScopeBoth)
		f.wait(p, "first-page")
		accepted := f.bound(ScopeBoth)
		first.waitProgress(t)
		f.cancelWait(first)
		maint := f.startMaintenance()
		reconnected := f.request(openCodeWorkerCLI, ScopeBoth)
		reconnected.waitProgress(t)
		f.release("first-page")

		f.terminal(accepted, reconnected.await(t))
		f.assertMaintenanceHeld(maint, p)
		f.checkLedger(openCodeWorkerRows, true)
		f.release("maintenance")
		maint.finish(t)
	})

	t.Run("maintenance-before-handover", func(t *testing.T) {
		f := newOpenCodeWorkerFixture(t)
		p := f.start("drain-yield")
		first := f.request(openCodeWorkerCLI, ScopeBoth)
		f.wait(p, "first-page")
		accepted := f.bound(ScopeBoth)
		maint := f.startMaintenance()
		f.release("first-page")

		reply := first.await(t)
		durable := f.receipt(openCodeWorkerCLI)
		if reply.err != nil || len(reply.result.Usage.Issues) == 0 || reply.result.RoundID != accepted.RoundID ||
			durable.State != receiptTerminal || durable.Result == nil || len(durable.Result.Usage.Issues) == 0 ||
			durable.RoundID != accepted.RoundID || !durable.AcceptedAt.Equal(accepted.AcceptedAt) {
			t.Fatalf("maintenance did not end the old round with its actual partial coverage: %+v, %+v", reply, durable)
		}
		f.assertMaintenanceHeld(maint, p)
		f.checkLedger(3, false)
		f.release("maintenance")
		maint.finish(t)
		resumed := f.start("resume")
		reply = f.request("s4-after-maintenance", ScopeBoth).await(t)
		if reply.err != nil || reply.result.ErrorFor(ScopeBoth) != nil || len(reply.result.Usage.Issues) != 0 {
			t.Fatalf("resume after maintenance: %+v", reply)
		}
		resumed.finish(t)
		f.checkLedger(openCodeWorkerRows, true)
	})

	t.Run("unclaimed-successor-pauses", func(t *testing.T) {
		f := newOpenCodeWorkerFixture(t)
		p := f.start("unclaimed")
		first := f.request(openCodeWorkerCLI, ScopeBoth)
		f.wait(p, "first-page")
		accepted := f.bound(ScopeBoth)
		f.appendMessage(openCodeWorkerRows + 1)
		f.release("first-page")

		// The accepted CLI's sweep is over. With no other request, the
		// observed later list belongs to an automatic unclaimed successor.
		f.wait(p, "later-list")
		f.terminal(accepted, first.await(t))
		f.checkLedger(openCodeWorkerRows, false)
		maint := f.startMaintenance()
		f.release("later-list")
		f.assertMaintenanceHeld(maint, p)
		if err := openCodeWorkerMarker(f.base, "later-page"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unclaimed successor started a page after maintenance intent: %v", err)
		}
		f.checkLedger(openCodeWorkerRows, false)
		f.release("maintenance")
		maint.finish(t)

		resumed := f.start("resume")
		reply := f.request("s4-resume", ScopeBoth).await(t)
		if reply.err != nil || reply.result.ErrorFor(ScopeBoth) != nil {
			t.Fatalf("resumed CLI result %+v, %v", reply.result, reply.err)
		}
		resumed.finish(t)
		f.checkLedger(openCodeWorkerRows+1, true)
	})
}
