package scanruntime

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/perftrace"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
	"golang.org/x/sys/unix"
)

const recoveryMode = "AGENTDECK_TEST_RECOVERY_MODE"

// Seed a whole-round terminal using the same write path the worker uses.
func (j *receiptJournal) terminal(roundID string, result Result) error {
	return j.terminalResults(roundID, func(scanReceipt) Result { return result })
}

func TestRecoveryWorkerProcess(t *testing.T) {
	mode, root, ok := strings.Cut(os.Getenv(recoveryMode), "|")
	if !ok {
		return
	}
	if mode == "refuse" {
		installReceiptJournal = func(from, to string) error {
			var doc receiptJournalDocument
			data, err := os.ReadFile(from)
			if err != nil {
				return err
			}
			if err = json.Unmarshal(data, &doc); err != nil {
				return err
			}
			for _, r := range doc.Entries {
				if r.State == receiptTerminal {
					signalRecovery(t, root, "refused")
					return errors.New("injected terminal install failure")
				}
			}
			return os.Rename(from, to)
		}
	}
	if mode == "waiting" {
		release, err := AcquireMaintenance(t.Context(), root, time.Minute)
		if err == nil {
			release()
			t.Fatal("maintenance entered during a scan")
		}
		t.Fatal(err)
	}
	if mode == "maintenance" {
		release, err := AcquireMaintenance(t.Context(), root, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		signalRecovery(t, root, "held")
		select {}
	}
	if strings.HasPrefix(mode, "cancel") {
		if strings.HasSuffix(mode, "trace") {
			out := filepath.Join(root, "trace")
			if err := os.Mkdir(out, 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv(perftrace.EnvOut, out)
			if !perftrace.Start(perftrace.RoleCLI) {
				t.Fatal("trace not started")
			}
			defer perftrace.Close()
		}
		d, source := newBatchDatabase(t, sourceid.OpenCode)
		d.sessions["a"] = values(8, 1)
		d.at = func(ctx context.Context, point, name string) error {
			if point == "page" && len(d.pages) == 2 {
				signalRecovery(t, root, "blocked")
				<-ctx.Done()
			}
			return ctx.Err()
		}
		clientDatabases = func(string) []*databaseSource { return []*databaseSource{source} }
		if err := serve(t.Context(), root, batchRegistry()); err != nil {
			t.Fatal(err)
		}
		return
	}
	if mode == "growth" {
		d, source := newBatchDatabase(t, sourceid.OpenCode)
		d.sessions["a"] = values(3, 1)
		var once sync.Once
		d.at = func(ctx context.Context, point, name string) error {
			if point == "capture" {
				once.Do(func() {
					signalRecovery(t, root, "captured")
					for {
						if _, err := os.Stat(filepath.Join(root, "continue")); err == nil {
							return
						}
						select {
						case <-ctx.Done():
							return
						case <-time.After(5 * time.Millisecond):
						}
					}
				})
			}
			return ctx.Err()
		}
		source.grown = func(context.Context, ingest.ContainerCapture) (bool, error) { return true, nil }
		clientDatabases = func(string) []*databaseSource { return []*databaseSource{source} }
		if err := serve(t.Context(), root, batchRegistry()); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := Serve(t.Context(), root); err != nil {
		t.Fatal(err)
	}
}

func signalRecovery(t *testing.T, root, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), nil, 0600); err != nil {
		t.Fatal(err)
	}
}

type recoveryProcess struct {
	*exec.Cmd
	out  bytes.Buffer
	done chan struct{}
	err  error
}

func startRecoveryProcess(t *testing.T, root, mode string) *recoveryProcess {
	t.Helper()
	p := &recoveryProcess{Cmd: exec.Command(os.Args[0], "-test.run=^TestRecoveryWorkerProcess$", "-test.timeout=90s"), done: make(chan struct{})}
	p.Env = append(os.Environ(), recoveryMode+"="+mode+"|"+root)
	p.Stdout, p.Stderr = &p.out, &p.out
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { p.err = p.Wait(); close(p.done) }()
	t.Cleanup(func() {
		select {
		case <-p.done:
		default:
			_ = p.Process.Kill()
			<-p.done
		}
		if t.Failed() {
			t.Log(p.out.String())
		}
	})
	return p
}

func (p *recoveryProcess) waitUntil(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.After(45 * time.Second)
	for !ready() {
		select {
		case <-p.done:
			if ready() {
				return
			}
			t.Fatalf("worker exited before barrier: %v %s", p.err, p.out.String())
		case <-deadline:
			t.Fatal("worker did not reach barrier")
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// waitListening returns once a dial can succeed. The socket's path alone is
// too early: bind creates it, and until listen every dial is refused. Tests
// dial once, so that a worker that wrongly refuses a client still fails them.
func (p *recoveryProcess) waitListening(t *testing.T, endpoint string) {
	t.Helper()
	p.waitUntil(t, func() bool { return socketListening(endpoint) })
}

// Serve restricts the socket to its owner only after listen has returned, and
// bind creates it with execute permission.
func socketListening(endpoint string) bool {
	info, err := os.Stat(endpoint)
	return err == nil && info.Mode().Perm() == 0o600
}

func TestSocketIsReadyOnlyOnceItListens(t *testing.T) {
	t.Chdir(t.TempDir()) // a socket path must be short
	const endpoint = "w"
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if err := unix.Bind(fd, &unix.SockaddrUnix{Name: endpoint}); err != nil {
		t.Fatal(err)
	}
	if conn, err := dial(endpoint); !errors.Is(err, unix.ECONNREFUSED) {
		if conn != nil {
			conn.Close()
		}
		t.Fatalf("dial of a bound socket: %v", err)
	}
	if socketListening(endpoint) {
		t.Fatal("a socket that refuses every dial counts as ready")
	}
	if err := unix.Listen(fd, 1); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(endpoint, 0o600); err != nil {
		t.Fatal(err)
	}
	if !socketListening(endpoint) {
		t.Fatal("a listening worker socket does not count as ready")
	}
	conn, err := dial(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
}

func (p *recoveryProcess) finish(t *testing.T) {
	t.Helper()
	select {
	case <-p.done:
		if p.err != nil {
			t.Fatalf("worker: %v %s", p.err, p.out.String())
		}
	case <-time.After(45 * time.Second):
		t.Fatal("worker did not exit")
	}
}

func recoveryWire(t *testing.T, endpoint string, request wireRequest) (wireResponse, *json.Decoder) {
	t.Helper()
	c, err := net.DialTimeout("unix", endpoint, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if err = c.SetDeadline(time.Now().Add(45 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err = json.NewEncoder(c).Encode(request); err != nil {
		t.Fatal(err)
	}
	var reply wireResponse
	decoder := json.NewDecoder(c)
	if err = decoder.Decode(&reply); err != nil {
		t.Fatal(err)
	}
	return reply, decoder
}

func TestPhysicalMaintenanceDrainsWorker(t *testing.T) {
	home := t.TempDir()
	root, id, err := prepareStateRoot(filepath.Join(home, "state"))
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := socketPath(root, id)
	if err != nil {
		t.Fatal(err)
	}
	p := startRecoveryProcess(t, root, "growth")
	p.waitListening(t, endpoint)
	req := wireRequest{Protocol: ProtocolVersion, Request: "first", StateID: id, Home: home, Scope: ScopeBoth}
	first, firstRead := recoveryWire(t, endpoint, req)
	if first.Type != "accepted" {
		t.Fatal(first)
	}
	p.waitUntil(t, func() bool { _, err := os.Stat(filepath.Join(root, "captured")); return err == nil })
	req.Request = "queued"
	second, secondRead := recoveryWire(t, endpoint, req)
	if second.Type != "accepted" || second.RoundID == first.RoundID {
		t.Fatal(second)
	}
	if release, err := AcquireMaintenance(t.Context(), root, 80*time.Millisecond); !errors.Is(err, store.ErrStateBusy) {
		if release != nil {
			release()
		}
		t.Fatalf("maintenance stole a live scan: %v", err)
	}
	probe, err := tryIntent(root, unix.LOCK_SH)
	if err != nil {
		t.Fatal(err)
	}
	probe.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	type acquisition struct {
		release func() error
		err     error
	}
	acquired := make(chan acquisition, 1)
	go func() {
		release, err := AcquireMaintenance(ctx, root, 40*time.Second)
		acquired <- acquisition{release, err}
	}()
	p.waitUntil(t, func() bool {
		f, err := tryIntent(root, unix.LOCK_SH)
		if f != nil {
			f.Close()
		}
		return errors.Is(err, errMaintenance)
	})
	again, replay := recoveryWire(t, endpoint, req)
	if again.Type != "accepted" || again.RoundID != second.RoundID {
		t.Fatal(again)
	}
	for i := range 10 {
		req.Request = fmt.Sprintf("refresh-%d", i)
		reply, _ := recoveryWire(t, endpoint, req)
		if reply.Type != "rejected" || reply.Error != errMaintenance.Error() {
			t.Fatalf("admitted during maintenance: %+v", reply)
		}
	}
	if lock, err := store.AcquireScanLock(ctx, root, 0); err == nil {
		lock.Release()
		t.Fatal("second writer entered during drain")
	}
	signalRecovery(t, root, "continue")
	for i, decoder := range []*json.Decoder{firstRead, secondRead, replay} {
		var reply wireResponse
		if err := decoder.Decode(&reply); err != nil || reply.Type != "terminal" || reply.Result == nil || reply.Result.ErrorFor(ScopeBoth) != nil || reply.RoundID != []string{first.RoundID, second.RoundID, second.RoundID}[i] {
			t.Fatalf("drain reply %d %+v err=%v", i, reply, err)
		}
	}
	result := <-acquired
	if result.err != nil {
		t.Fatal(result.err)
	}
	defer result.release()
	if lock, err := store.AcquireScanLock(ctx, root, 0); err == nil {
		lock.Release()
		t.Fatal("second writer entered during maintenance")
	}
	if err := Serve(ctx, root); !errors.Is(err, errMaintenance) {
		t.Fatalf("worker during maintenance: %v", err)
	}
	p.finish(t)
	j, err := openReceiptJournal(root)
	if err != nil || len(j.entries) != 2 || len(j.recoverable()) != 0 {
		t.Fatalf("journal %+v %v", j, err)
	}
}

// The child has been reaped, but its scan lock must still be present.
// Only Darwin can establish that this owner is dead.
func checkCrashedScanLock(t *testing.T, root string, pid int, acquire func() error) {
	t.Helper()
	path := filepath.Join(root, "scan.lock")
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() {
		t.Fatalf("expected regular scan lock after exit: %v", err)
	}
	token, err := os.ReadFile(path)
	if err != nil || !bytes.HasPrefix(token, []byte(fmt.Sprintf("v1:%d:", pid))) {
		t.Fatalf("expected scan lock from child %d: %v", pid, err)
	}
	err = acquire()
	if runtime.GOOS == "darwin" {
		if err != nil {
			t.Fatalf("reclaim dead child's scan lock: %v", err)
		}
		return
	}
	var busy *store.ErrLockContention
	if !errors.Is(err, store.ErrStateBusy) || !errors.As(err, &busy) ||
		busy.Resource != "scan" || busy.Reason != string(store.LockReasonOwnerUnknown) {
		t.Fatalf("expected scan contention with unknown owner, got %#v", err)
	}
	if after, err := os.Lstat(path); err != nil || !os.SameFile(before, after) {
		t.Fatalf("unknown owner's scan lock replaced: %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(token, got) {
		t.Fatalf("unknown owner's scan lock changed: %v", err)
	}
}

// Only the parent of a reaped test child can set its private lock aside.
// Exercise receipt and inventory recovery separately from owner detection.
func prepareCrashReplay(t *testing.T, home string, pid int) {
	t.Helper()
	if runtime.GOOS == "darwin" {
		return // The next scanner must reclaim the dead child's lock itself.
	}
	root := filepath.Join(home, ".agentdeck")
	checkCrashedScanLock(t, root, pid, func() error {
		lock, err := store.AcquireScanLock(t.Context(), root, 0)
		if err != nil {
			return err
		}
		return lock.Release()
	})
	path := filepath.Join(root, "scan.lock")
	if err := os.Rename(path, path+".exited"); err != nil {
		t.Fatal(err)
	}
}

func TestPhysicalMaintenanceCrashAndPrivateIntent(t *testing.T) {
	root, _, err := prepareStateRoot(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	p := startRecoveryProcess(t, root, "maintenance")
	p.waitUntil(t, func() bool { _, err := os.Stat(filepath.Join(root, "held")); return err == nil })
	path := filepath.Join(root, maintenanceFile)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if f, err := tryIntent(root, unix.LOCK_SH); err == nil {
		f.Close()
		t.Fatal("shared lock while held")
	} else if !errors.Is(err, errMaintenance) {
		t.Fatal(err)
	}
	if err = p.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-p.done
	intent, err := tryIntent(root, unix.LOCK_EX)
	if err != nil {
		t.Fatalf("intent not released after exit: %v", err)
	}
	if err = intent.Close(); err != nil {
		t.Fatal(err)
	}
	checkCrashedScanLock(t, root, p.Process.Pid, func() error {
		release, err := AcquireCoreMaintenance(t.Context(), root, time.Second)
		if err != nil {
			return err
		}
		return release()
	})
	if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
		t.Fatalf("intent replaced: %v", err)
	}
	other, _, err := prepareStateRoot(filepath.Join(t.TempDir(), "other"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(path, filepath.Join(other, maintenanceFile)); err != nil {
		t.Fatal(err)
	}
	if release, err := AcquireCoreMaintenance(t.Context(), other, 0); err == nil {
		release()
		t.Fatal("followed intent symlink")
	}
}

func TestFiniteWorkerIdleAndProtocol(t *testing.T) {
	home := t.TempDir()
	root, id, err := prepareStateRoot(filepath.Join(home, "state"))
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := socketPath(root, id)
	if err != nil {
		t.Fatal(err)
	}
	p := startRecoveryProcess(t, root, "idle")
	p.waitListening(t, endpoint)
	start := time.Now()
	for _, version := range []int{3, ProtocolVersion + 1} {
		req := wireRequest{Protocol: version, Request: "foreign", StateID: id, Home: home, Scope: ScopeBoth}
		reply, _ := recoveryWire(t, endpoint, req)
		if reply.Type != "rejected" || reply.Error != "incompatible scan worker request" {
			t.Fatal(reply)
		}
	}
	p.waitUntil(t, func() bool {
		_, err := os.Stat(filepath.Join(root, "scan.lock"))
		return errors.Is(err, os.ErrNotExist)
	})
	elapsed := time.Since(start)
	t.Logf("idle release after socket ready %v", elapsed)
	if elapsed < 900*time.Millisecond || elapsed > 2*time.Second {
		t.Fatalf("idle release %v", elapsed)
	}
	p.finish(t)
	if _, err = os.Stat(filepath.Join(root, receiptJournalFilename)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("incompatible request wrote receipts: %v", err)
	}
}

// Stop an App at a real page boundary, after the first page committed. The
// parent holds both writers until the child has actually given up scan.lock.
func TestWorkerCancelToRelease(t *testing.T) {
	for _, mode := range []string{"cancel", "cancel-trace"} {
		t.Run(mode, func(t *testing.T) {
			home := t.TempDir()
			root, id, err := prepareStateRoot(filepath.Join(home, "state"))
			if err != nil {
				t.Fatal(err)
			}
			core, sessions := changeStores(t, root)
			endpoint, err := socketPath(root, id)
			if err != nil {
				t.Fatal(err)
			}
			p := startRecoveryProcess(t, root, mode)
			p.waitListening(t, endpoint)
			c, err := net.Dial("unix", endpoint)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if err = c.SetDeadline(time.Now().Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			req := wireRequest{Protocol: ProtocolVersion, Request: "app", StateID: id, Home: home, Scope: ScopeBoth, Serving: true, AppOwned: true}
			if err = json.NewEncoder(c).Encode(req); err != nil {
				t.Fatal(err)
			}
			var reply wireResponse
			if err = json.NewDecoder(c).Decode(&reply); err != nil || reply.Type != "accepted" {
				t.Fatalf("accept: %+v %v", reply, err)
			}
			p.waitUntil(t, func() bool { _, err := os.Stat(filepath.Join(root, "blocked")); return err == nil })
			var locks []*sql.Conn
			for _, db := range []*store.Store{core, sessions} {
				conn, err := db.DB.Conn(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				if _, err = conn.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
					t.Fatal(err)
				}
				defer conn.ExecContext(context.Background(), "ROLLBACK")
				locks = append(locks, conn)
			}
			start := time.Now()
			if err = c.Close(); err != nil {
				t.Fatal(err)
			}
			p.waitUntil(t, func() bool {
				_, err := os.Stat(filepath.Join(root, "scan.lock"))
				return errors.Is(err, os.ErrNotExist)
			})
			elapsed := time.Since(start)
			t.Logf("last App disconnect to release %v", elapsed)
			if elapsed > 2*time.Second || elapsed < 1400*time.Millisecond {
				t.Fatalf("shared cancellation budget %v", elapsed)
			}
			journal, err := openReceiptJournal(root)
			if err != nil {
				t.Fatal(err)
			}
			receipt := journal.entries["app"]
			if !receipt.RoundTerminal || receipt.Result == nil || receipt.Result.Usage.State == "completed" {
				t.Fatalf("cancelled receipt %+v", receipt)
			}
			p.finish(t)
			for _, conn := range locks {
				if _, err = conn.ExecContext(t.Context(), "ROLLBACK"); err != nil {
					t.Fatal(err)
				}
			}
			for _, db := range []*store.Store{core, sessions} {
				if got := count(t, db.DB, "SELECT count(*) FROM inventory_runs WHERE state='pending'"); got != 1 {
					t.Fatalf("unreclaimed inventory %d", got)
				}
			}
			if got := count(t, core.DB, "SELECT count(*) FROM usage_events WHERE client='opencode'"); got != 2 {
				t.Fatalf("committed page contains %d events", got)
			}
			next := newRound(home)
			next.execute(t.Context(), root, false)
			if err := next.snapshot().ErrorFor(ScopeBoth); err != nil {
				t.Fatal(err)
			}
			for _, db := range []*store.Store{core, sessions} {
				if got := count(t, db.DB, "SELECT count(*) FROM inventory_runs WHERE state='pending'"); got != 0 {
					t.Fatalf("pending after restart: %d", got)
				}
			}
			if got := count(t, core.DB, "SELECT count(*) FROM usage_events WHERE client='opencode'"); got != 2 {
				t.Fatalf("restart changed history: %d", got)
			}
		})
	}
}

func TestLatePauseIsSkipped(t *testing.T) {
	f := newBatchRounds(t)
	g, err := f.core.DerivedSnapshotGeneration(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err = f.core.AcceptInventory(t.Context(), "old", g.Epoch, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	pauseCancelledInventories(time.Now().Add(-1501*time.Millisecond), "old", f.core)
	if n := count(t, f.core.DB, "SELECT count(*) FROM inventory_runs WHERE state='pending'"); n != 1 {
		t.Fatal("late cancellation wrote paused")
	}
	pauseCancelledInventories(time.Now(), "old", f.core)
	if n := count(t, f.core.DB, "SELECT count(*) FROM inventory_runs WHERE state='paused'"); n != 1 {
		t.Fatal("fresh cancellation failed to pause")
	}
}

func TestCancellationBetweenServingBatches(t *testing.T) {
	f := newBatchRounds(t)
	f.file("recent", 7, true)
	f.file("history", 11, false)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var batches int
	r := f.run(ctx, true, func(r *round) {
		r.beforeServingBatch = func(index int) {
			batches++
			if index > 0 {
				cancel()
			}
		}
	})
	if batches < 2 || ctx.Err() == nil || r.snapshot().Usage.State == "completed" || f.input() != 7 {
		t.Fatalf("batches=%d result=%+v counted=%d", batches, r.snapshot(), f.input())
	}
	for _, db := range []*store.Store{f.core, f.sessions} {
		if n := count(t, db.DB, "SELECT count(*) FROM inventory_runs WHERE state='paused'"); n != 1 {
			t.Fatalf("paused heads: %d", n)
		}
	}
}

// An installation failure must be visible to the client. A successful reply
// must already have an installed result, even when the peer domain is busy.
func TestWorkerScopePublicationOrder(t *testing.T) {
	for _, scope := range []Scope{ScopeUsage, ScopeSession, ScopeBoth} {
		for _, fail := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/fail=%t", scope, fail), func(t *testing.T) {
				home := t.TempDir()
				root, id, err := prepareStateRoot(filepath.Join(home, "state"))
				if err != nil {
					t.Fatal(err)
				}
				endpoint, err := socketPath(root, id)
				if err != nil {
					t.Fatal(err)
				}
				writeServingSource(t, home, "journal", time.Now(), 7)
				mode := "ordered"
				if fail {
					mode = "refuse"
				}
				p := startRecoveryProcess(t, root, mode)
				p.waitListening(t, endpoint)
				req := wireRequest{Protocol: ProtocolVersion, Request: "scope", StateID: id, Home: home, Scope: scope}
				ack, decoder := recoveryWire(t, endpoint, req)
				if ack.Type != "accepted" {
					t.Fatal(ack)
				}
				var response wireResponse
				err = decoder.Decode(&response)
				j, openErr := openReceiptJournal(root)
				if openErr != nil {
					t.Fatal(openErr)
				}
				receipt := j.entries[req.Request]
				if fail {
					if err != nil || response.Type != "rejected" || response.Error != "scan worker could not persist the terminal receipt" || receipt.State != receiptAccepted {
						t.Fatalf("success after refused receipt: %+v %+v", response, receipt)
					}
				} else {
					if err != nil || response.Type != "terminal" || response.Result == nil || response.Result.ErrorFor(scope) != nil || receipt.State != receiptTerminal || receipt.Result == nil || receipt.RoundID != ack.RoundID || receipt.Result.RoundID != response.Result.RoundID {
						t.Fatalf("reply=%+v receipt=%+v err=%v", response, receipt, err)
					}
					if scope == ScopeBoth {
						if !receipt.RoundTerminal {
							t.Fatal("both replied before round terminal")
						}
						if _, err := os.Stat(filepath.Join(root, "desktop-serving-snapshot.json")); err != nil {
							t.Fatal(err)
						}
					}
					if _, err := os.Stat(filepath.Join(root, "scan.lock")); err != nil {
						t.Fatal("scan lock lost before reply")
					}
				}
				p.finish(t)
				if _, err := os.Stat(filepath.Join(root, "scan.lock")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("scan lock after exit: %v", err)
				}
				if fail {
					if _, err := os.Stat(filepath.Join(root, "refused")); err != nil {
						t.Fatal("terminal install not attempted")
					}
				} else {
					final, err := openReceiptJournal(root)
					if err != nil || !final.entries[req.Request].RoundTerminal {
						t.Fatalf("round terminal missing: %v", err)
					}
				}
				if data, err := os.ReadFile(filepath.Join(root, "events")); err == nil {
					t.Logf("ordered events %s", strings.Join(strings.Fields(string(data)), ","))
				}
			})
		}
	}
}

func TestWorkerRestartsOnlyCLI(t *testing.T) {
	home := t.TempDir()
	root, id, err := prepareStateRoot(filepath.Join(home, "state"))
	if err != nil {
		t.Fatal(err)
	}
	j, err := openReceiptJournal(root)
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"cli", "app", "replay"} {
		r := scanReceipt{ID: name, StateID: id, Scope: ScopeUsage, Home: home, RoundID: name, AppOwned: name == "app", Observation: uint64(i + 1)}
		if err := j.accept(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := j.terminal("replay", Result{RoundID: "replay", Usage: UsageResult{State: "completed", Changes: map[string]int{"imported": 42}}}); err != nil {
		t.Fatal(err)
	}
	endpoint, err := socketPath(root, id)
	if err != nil {
		t.Fatal(err)
	}
	p := startRecoveryProcess(t, root, "restart")
	p.waitListening(t, endpoint)
	req := wireRequest{Protocol: ProtocolVersion, Request: "replay", StateID: id, Home: home, Scope: ScopeUsage}
	for _, field := range []string{"StateID", "Home", "Scope", "AppOwned"} {
		conflict := req
		switch field {
		case "StateID":
			conflict.StateID = "other"
		case "Home":
			conflict.Home += ".other"
		case "Scope":
			conflict.Scope = ScopeBoth
		case "AppOwned":
			conflict.AppOwned = true
		}
		if ack, _ := recoveryWire(t, endpoint, conflict); ack.Type != "rejected" {
			t.Fatalf("%s conflict accepted %+v", field, ack)
		}
	}
	for range 2 {
		ack, decoder := recoveryWire(t, endpoint, req)
		var got wireResponse
		if err := decoder.Decode(&got); err != nil || ack.RoundID != "replay" || got.Result == nil || got.Result.Usage.Changes["imported"] != 42 {
			t.Fatalf("replay %+v %v", got, err)
		}
	}
	p.finish(t)
	j, err = openReceiptJournal(root)
	if err != nil {
		t.Fatal(err)
	}
	cli, app := j.entries["cli"], j.entries["app"]
	if !cli.RoundTerminal || !app.RoundTerminal || cli.Result == nil || app.Result == nil || cli.Result.Usage.State != "completed" || app.Result.Usage.State != "failed" || len(j.recoverable()) != 0 {
		t.Fatalf("cli=%+v app=%+v", cli, app)
	}
	db, err := store.OpenReadOnly(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	coverage, err := db.ReadSourceCoverage(t.Context())
	if err != nil || coverage.InventoryID != "cli" {
		t.Fatalf("unexpected restarted head %+v %v", coverage, err)
	}
}

func TestReceiptActiveLimitAndExpiry(t *testing.T) {
	root := t.TempDir()
	j, err := openReceiptJournal(root)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Add(-20 * time.Minute)
	for i := range 256 {
		id := fmt.Sprintf("request-%03d", i)
		j.entries[id] = scanReceipt{ID: id, Home: "home", Scope: ScopeUsage, StateID: "state", RoundID: id, State: receiptAccepted, AcceptedAt: start.Add(time.Duration(i) * time.Millisecond)}
	}
	if _, err = j.save(); err != nil {
		t.Fatal(err)
	}
	if err = j.accept(scanReceipt{ID: "overflow", Home: "home", Scope: ScopeSession, StateID: "state", RoundID: "extra"}); !errors.Is(err, ErrReceiptJournalFull) {
		t.Fatalf("full: %v", err)
	}
	id := "request-000"
	if err = j.terminalReceipt(id, Result{RoundID: id}); err != nil {
		t.Fatal(err)
	}
	now := *j.entries[id].TerminalAt
	if err = j.prune(now.Add(16 * time.Minute)); err != nil || j.entries[id].State != receiptTerminal {
		t.Fatal("prematurely expired one domain")
	}
	if err = j.terminal(id, Result{RoundID: id}); err != nil {
		t.Fatal(err)
	}
	if err = j.prune(now.Add(15 * time.Minute)); err != nil || j.entries[id].State != receiptTerminal {
		t.Fatal("expired at boundary")
	}
	if err = j.prune(now.Add(15*time.Minute + time.Nanosecond)); err != nil || j.entries[id].State != receiptExpired {
		t.Fatal("did not expire")
	}
	for i := range 256 {
		key := fmt.Sprintf("expired-%03d", i)
		j.entries[key] = scanReceipt{ID: key, State: receiptExpired, RoundTerminal: true, AcceptedAt: now.Add(time.Duration(i) * time.Second)}
	}
	j.trimExpired()
	if _, ok := j.entries[id]; ok || len(j.entries) != 511 {
		t.Fatalf("tombstone bound %d oldest=%t", len(j.entries), ok)
	}
}

func TestReceiptVersionRejectsWithoutReplacement(t *testing.T) {
	root := t.TempDir()
	for _, version := range []int{0, 1, 3} {
		doc := receiptJournalDocument{Version: version, Entries: []scanReceipt{{ID: "usage", Home: "home", StateID: "state", RoundID: "cli", Scope: ScopeUsage, State: receiptAccepted, Sweep: "bound"}}}
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, receiptJournalFilename)
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = openReceiptJournal(root); err == nil {
			t.Fatalf("read invalid version %d", version)
		}
		if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, data) {
			t.Fatalf("changed version %d: %v", version, err)
		}
	}
}

// The test owns the election lock. A separate maintenance process can
// announce intent but cannot enter until the accepted work drains.
func waitForMaintenanceIntent(t *testing.T, root string) {
	t.Helper()
	p := startRecoveryProcess(t, root, "waiting")
	p.waitUntil(t, func() bool {
		f, err := tryIntent(root, unix.LOCK_SH)
		if f != nil {
			f.Close()
		}
		return errors.Is(err, errMaintenance)
	})
}

func TestMaintenanceAtBatchBoundary(t *testing.T) {
	root, _, err := prepareStateRoot(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	intent, err := tryIntent(root, unix.LOCK_EX)
	if err != nil {
		t.Fatal(err)
	}
	defer intent.Close()
	for _, unclaimed := range []bool{false, true} {
		r := newRound(t.TempDir())
		r.unclaimed = unclaimed
		if !unclaimed {
			r.registerOwner("cli", false)
		}
		s := &server{stateRoot: root, round: r}
		ctx, cancel := context.WithCancel(t.Context())
		r.requests, r.cancelWork = roundRequests{server: s, round: r}, cancel
		err := r.batchBoundary(ctx)
		cancel()
		if errors.Is(err, context.Canceled) != unclaimed || r.pausing != unclaimed {
			t.Fatalf("unclaimed=%t pausing=%t error=%v", unclaimed, r.pausing, err)
		}
	}
}
