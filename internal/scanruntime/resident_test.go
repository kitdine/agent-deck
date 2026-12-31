package scanruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/store"
)

const residentDrainWait = 45 * time.Second

// Use real Unix subscriptions: closing the client must reach handle's owner
// release path even while the reader has a scan blocked at a page boundary.
func connectResidentDrain(t *testing.T, endpoint string, request wireRequest) (net.Conn, *json.Decoder, wireResponse) {
	t.Helper()
	conn, err := net.DialTimeout("unix", endpoint, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(residentDrainWait)); err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(conn)
	var reply wireResponse
	if err := decoder.Decode(&reply); err != nil {
		t.Fatal(err)
	}
	return conn, decoder, reply
}

func residentDrainTerminal(t *testing.T, decoder *json.Decoder, roundID string) Result {
	t.Helper()
	for {
		var frame wireResponse
		if err := decoder.Decode(&frame); err != nil {
			t.Fatalf("read terminal: %v", err)
		}
		switch frame.Type {
		case "publication", "progress":
			continue
		case "terminal":
			if frame.RoundID == roundID && frame.Result != nil && frame.Result.RoundID == roundID {
				return *frame.Result
			}
		}
		t.Fatalf("unexpected terminal frame: %s", frame.Type)
	}
}

func residentDrainWorker(t *testing.T, root, mode string) (string, string, *recoveryProcess) {
	t.Helper()
	root, stateID, err := prepareStateRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := socketPath(root, stateID)
	if err != nil {
		t.Fatal(err)
	}
	p := startRecoveryProcess(t, root, mode)
	p.waitUntil(t, func() bool { _, err := os.Stat(endpoint); return err == nil })
	return endpoint, stateID, p
}

func TestResidentDrainExclusiveOwnerCheckpointsAndReplays(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".agentdeck")
	core, sessions := changeStores(t, root)
	endpoint, stateID, worker := residentDrainWorker(t, root, "cancel")
	request := wireRequest{Protocol: ProtocolVersion, StateID: stateID, Home: home,
		Request: "app", Scope: ScopeBoth, AppOwned: true, Serving: true, Events: true}
	conn, _, accepted := connectResidentDrain(t, endpoint, request)
	if accepted.Type != "accepted" {
		t.Fatal("App subscription was not accepted")
	}
	worker.waitUntil(t, func() bool { _, err := os.Stat(filepath.Join(root, "blocked")); return err == nil })
	if lock, err := store.AcquireScanLock(t.Context(), root, 0); !errors.Is(err, store.ErrStateBusy) {
		if lock != nil {
			lock.Release()
		}
		t.Fatalf("second scan entered while first held the lock: %v", err)
	}

	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-worker.done:
		worker.finish(t)
	case <-time.After(residentDrainWait):
		t.Fatal("exclusive worker did not release after the App disconnected")
	}
	if got := count(t, core.DB, "SELECT count(*) FROM usage_events WHERE client='opencode'"); got != 2 {
		t.Fatalf("disconnect did not retain exactly the committed page: %d", got)
	}
	for _, db := range []*store.Store{core, sessions} {
		if got := count(t, db.DB, "SELECT count(*) FROM inventory_runs WHERE state='paused'"); got != 1 {
			t.Fatalf("expected a paused inventory checkpoint, got %d", got)
		}
	}

	endpoint, _, restarted := residentDrainWorker(t, root, "restart")
	_, stream, replay := connectResidentDrain(t, endpoint, request)
	if replay.Type != "accepted" || replay.RoundID != accepted.RoundID || replay.WorkerID == accepted.WorkerID {
		t.Fatal("retry did not attach to the original receipt on the replacement worker")
	}
	result := residentDrainTerminal(t, stream, accepted.RoundID)
	if result.Usage.ErrorCode != "cancelled" || (result.Session.State != "completed" && result.Session.ErrorCode != "cancelled") ||
		result.FinalPublication == nil || result.FinalPublication.State != FinalPublicationNotAttempted || result.FinalPublication.PublicationID != "" {
		t.Fatal("the replay did not preserve the cancelled round with no publication attempt")
	}
	writeResidentDrainFixture(t, "cancelled", nil, nil, result)
	restarted.finish(t)
}

func TestResidentDrainJoinedCLIAndMaintenance(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".agentdeck")
	endpoint, stateID, worker := residentDrainWorker(t, root, "growth")
	request := wireRequest{Protocol: ProtocolVersion, StateID: stateID, Home: home, Request: "active", Scope: ScopeBoth}
	_, runningStream, running := connectResidentDrain(t, endpoint, request)
	if running.Type != "accepted" {
		t.Fatal("active CLI was not accepted")
	}
	worker.waitUntil(t, func() bool { _, err := os.Stat(filepath.Join(root, "captured")); return err == nil })

	// The active inventory is already observed. Both requests must attach
	// to the same queued successor before it observes its own inventory.
	app := request
	app.Request, app.AppOwned, app.Serving = "app", true, true
	appConn, _, queued := connectResidentDrain(t, endpoint, app)
	request.Request = "joined-cli"
	_, joinedStream, joined := connectResidentDrain(t, endpoint, request)
	if queued.Type != "accepted" || queued.RoundID == running.RoundID || joined.Type != "accepted" || joined.RoundID != queued.RoundID {
		t.Fatal("CLI did not join the App's queued scan")
	}
	// Reading through EOF acknowledges the server saw the detach while the
	// active inventory is still blocked. Merely closing locally can race
	// the terminal and hide a broken CLI obligation.
	if err := appConn.(*net.UnixConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, appConn); err != nil {
		t.Fatalf("worker did not observe App detach: %v", err)
	}
	appConn.Close()

	ctx, cancel := context.WithTimeout(t.Context(), residentDrainWait)
	defer cancel()
	type acquisition struct {
		release func() error
		err     error
	}
	acquired := make(chan acquisition)
	go func() {
		release, err := AcquireMaintenance(ctx, root, residentDrainWait)
		select {
		case acquired <- acquisition{release, err}:
		case <-ctx.Done():
			if release != nil {
				release()
			}
		}
	}()
	waitForMaintenanceIntent(t, root)

	rejectSuccessor := func(requestID string) {
		successor := app
		successor.Request = requestID
		conn, _, reply := connectResidentDrain(t, endpoint, successor)
		conn.Close()
		if reply.Type != "rejected" || reply.Error != errMaintenance.Error() {
			t.Fatal("a new App successor was admitted during maintenance intent")
		}
	}
	for i := range 8 {
		rejectSuccessor(fmt.Sprintf("successor-%d", i))
	}
	// Already accepted CLI work is still allowed to reattach while admission
	// is closed. The maintenance lease must outlast both accepted terminals.
	_, replayStream, again := connectResidentDrain(t, endpoint, request)
	if again.Type != "accepted" || again.RoundID != joined.RoundID {
		t.Fatal("maintenance discarded a previously accepted CLI request")
	}
	signalRecovery(t, root, "continue")
	for _, sub := range []struct {
		decoder *json.Decoder
		roundID string
	}{{runningStream, running.RoundID}, {joinedStream, joined.RoundID}, {replayStream, joined.RoundID}} {
		result := residentDrainTerminal(t, sub.decoder, sub.roundID)
		if result.ErrorFor(ScopeBoth) != nil || result.Usage.State != "completed" || result.Session.State != "completed" || result.FinalPublication != nil {
			t.Fatal("App disconnect or maintenance changed an accepted CLI obligation")
		}
	}
	select {
	case lease := <-acquired:
		if lease.err != nil {
			t.Fatal(lease.err)
		}
		defer lease.release()
		if lock, err := store.AcquireScanLock(t.Context(), root, 0); !errors.Is(err, store.ErrStateBusy) {
			if lock != nil {
				lock.Release()
			}
			t.Fatalf("scan entered while maintenance held the lock: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("maintenance did not take the lock after the accepted work drained")
	}
	worker.finish(t)
	journal, err := openReceiptJournal(root)
	if err != nil {
		t.Fatal(err)
	}
	receipt, found := journal.get("app")
	if !found || !receipt.RoundTerminal || receipt.Result == nil || receipt.Result.ErrorFor(ScopeBoth) != nil {
		t.Fatal("the App receipt did not retain the shared round result")
	}
	if len(journal.entries) != 3 || len(journal.recoverable()) != 0 {
		t.Fatal("maintenance left a new successor or unfinished obligation")
	}
}

func TestResidentDrainLostWorker(t *testing.T) {
	for _, joined := range []bool{false, true} {
		name := "app-only"
		if joined {
			name = "cli-joined"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			root := filepath.Join(home, ".agentdeck")
			var previous desktop.ServingSnapshot
			if joined {
				if _, _, err := prepareStateRoot(root); err != nil {
					t.Fatal(err)
				}
				writeServingSource(t, home, "today", time.Now(), 7)
				original := newRound(home)
				original.serving = true
				original.execute(t.Context(), root, false)
				var err error
				previous, err = budgeted(func() (desktop.ServingSnapshot, error) {
					return (desktop.Service{StateRoot: root, Home: home}).ReadServingSnapshot(t.Context())
				})
				if err != nil {
					t.Fatalf("seed the original committed publication: %v", err)
				}
				writeResidentDrainFixture(t, "before-recovery", &previous, nil, original.receiptResult("previous", ScopeBoth, true, original.snapshot()))
			}
			endpoint, stateID, worker := residentDrainWorker(t, root, "growth")
			active := wireRequest{Protocol: ProtocolVersion, StateID: stateID, Home: home, Request: "active", Scope: ScopeBoth}
			_, _, running := connectResidentDrain(t, endpoint, active)
			if running.Type != "accepted" {
				t.Fatal("active CLI was not accepted")
			}
			worker.waitUntil(t, func() bool { _, err := os.Stat(filepath.Join(root, "captured")); return err == nil })
			app := active
			app.Request, app.AppOwned, app.Serving = "app", true, true
			_, _, queued := connectResidentDrain(t, endpoint, app)
			if queued.Type != "accepted" || queued.RoundID == running.RoundID {
				t.Fatal("App did not have an accepted successor at the crash boundary")
			}
			cli := active
			cli.Request = "shared"
			if joined {
				_, _, reply := connectResidentDrain(t, endpoint, cli)
				if reply.Type != "accepted" || reply.RoundID != queued.RoundID {
					t.Fatal("CLI did not join the queued App before the crash")
				}
			}
			if err := worker.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			<-worker.done
			prepareCrashReplay(t, home, worker.Process.Pid)

			// Wait for a new owner to accept a real connection. The killed
			// process can leave a stale socket path behind.
			restarted := startRecoveryProcess(t, root, "restart")
			restarted.waitUntil(t, func() bool {
				conn, err := net.DialTimeout("unix", endpoint, time.Millisecond*50)
				if err != nil {
					return false
				}
				conn.Close()
				return true
			})
			_, stream, replay := connectResidentDrain(t, endpoint, app)
			if replay.Type != "accepted" || replay.RoundID != queued.RoundID || replay.WorkerID == queued.WorkerID {
				t.Fatal("same request ID did not reattach on the recovered worker")
			}
			result := residentDrainTerminal(t, stream, queued.RoundID)
			if !joined {
				if result.Usage.ErrorCode != "cancelled" || result.Session.ErrorCode != "cancelled" || result.FinalPublication != nil {
					t.Fatal("lost App-only round was rerun or supplied invented publication evidence")
				}
				writeResidentDrainFixture(t, "lost", nil, nil, result)
			} else {
				if result.ErrorFor(ScopeBoth) != nil || result.FinalPublication == nil || result.FinalPublication.State != FinalPublicationSucceeded {
					t.Fatal("recovered CLI obligation did not produce its own final App publication")
				}
				snapshot, err := budgeted(func() (desktop.ServingSnapshot, error) {
					return (desktop.Service{StateRoot: root, Home: home}).ReadServingSnapshot(t.Context())
				})
				if err != nil || snapshot.Header.PublicationID != result.FinalPublication.PublicationID {
					t.Fatalf("recovered terminal does not name the installed snapshot: %v", err)
				}
				if snapshot.Header.PublicationID == previous.Header.PublicationID ||
					snapshot.Header.Generation.StateIdentity != previous.Header.Generation.StateIdentity {
					t.Fatal("recovery did not install a distinct publication in the same state root")
				}
				_, cliStream, cliReply := connectResidentDrain(t, endpoint, cli)
				if cliReply.Type != "accepted" || cliReply.RoundID != queued.RoundID {
					t.Fatal("CLI's accepted request was lost")
				}
				if cliResult := residentDrainTerminal(t, cliStream, queued.RoundID); cliResult.ErrorFor(ScopeBoth) != nil || cliResult.FinalPublication != nil {
					t.Fatal("recovering App publication evidence changed the CLI terminal")
				}
				writeResidentDrainFixture(t, "recovered", &snapshot, nil, result)
			}
			restarted.finish(t)
		})
	}
}

func TestResidentDrainRejectsObsoletePublication(t *testing.T) {
	f := newBatchRounds(t)
	f.file("today", 7, true)
	f.file("history", 11, false)
	var importing Progress
	r := f.complete(true, func(r *round) {
		r.beforeServingBatch = func(int) { importing = r.progressSnapshot() }
	})
	snapshot := f.published()
	result := r.receiptResult("app", ScopeBoth, true, r.snapshot())
	if result.FinalPublication == nil || result.FinalPublication.State != FinalPublicationSucceeded ||
		result.FinalPublication.PublicationID != snapshot.Header.PublicationID {
		t.Fatal("successful final publication did not match the verified read")
	}
	writeResidentDrainFixture(t, "committed", &snapshot, []Progress{importing, r.progressSnapshot()}, result)
	if _, err := store.MintSessionIndexEpoch(t.Context(), f.sessions.DB); err != nil {
		t.Fatal(err)
	}
	service := desktop.Service{StateRoot: f.root, Home: f.home, Now: func() time.Time { return f.now }}
	if _, err := budgeted(func() (desktop.ServingSnapshot, error) { return service.ReadServingSnapshot(t.Context()) }); !errors.Is(err, desktop.ErrServingInvalid) {
		t.Fatalf("old publication remained readable after session generation changed: %v", err)
	}

	// The two completed domains can survive an exhausted final publish.
	r = f.complete(true, func(r *round) {
		r.publishFullServing = func(context.Context, string) (desktop.ServingSnapshot, bool, error) {
			return desktop.ServingSnapshot{}, false, desktop.ErrServingChanged
		}
	})
	result = r.receiptResult("app-failed", ScopeBoth, true, r.snapshot())
	if result.FinalPublication == nil || result.FinalPublication.State != FinalPublicationFailed || result.FinalPublication.PublicationID != "" {
		t.Fatal("failed final publication borrowed evidence from a preview")
	}
	writeResidentDrainFixture(t, "failed", nil, nil, result)
}

// Opt-in capture for the Swift contract fixture. Go writes the real result,
// progress and publication structures. Routine runs never export or log them.
func writeResidentDrainFixture(t *testing.T, name string, snapshot *desktop.ServingSnapshot, progress []Progress, result Result) {
	t.Helper()
	directory := os.Getenv("AGENTDECK_RESIDENT_DRAIN_FIXTURES")
	if directory == "" {
		return
	}
	bytes, err := json.Marshal(struct {
		Snapshot *desktop.ServingSnapshot `json:"snapshot,omitempty"`
		Progress []Progress               `json:"progress,omitempty"`
		Terminal Result                   `json:"terminal"`
	}{snapshot, progress, result})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, name+".json"), bytes, 0600); err != nil {
		t.Fatal(err)
	}
}
