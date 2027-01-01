package telemetry

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"modernc.org/sqlite"
)

// inventoryRuns answers a receiver's requests for an inventory and counts them.
// The receiver may ask again when one failed before it committed, for example
// on a busy database, so a test waits for the committed coverage and not for a
// number of attempts.
type inventoryRuns struct {
	database                   *store.Store
	started, completed, failed atomic.Int32
}

func (r *inventoryRuns) run(ctx context.Context) error {
	// Every scan has its own identity, as in production.
	id := fmt.Sprintf("after-receipt-%d", r.started.Add(1))
	err := r.database.AcceptInventory(ctx, id, 1, nil, receivedAt.Add(time.Second))
	if err == nil {
		err = r.database.FinishInventory(ctx, id, "complete")
	}
	if err != nil {
		r.failed.Add(1)
	} else {
		r.completed.Add(1)
	}
	return err
}

func (r *inventoryRuns) returned() int32 { return r.completed.Load() + r.failed.Load() }

func (r *inventoryRuns) waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	// A busy database holds one attempt for up to five seconds.
	for deadline := time.Now().Add(45 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s; inventories=%d completed=%d failed=%d", what, r.started.Load(), r.completed.Load(), r.failed.Load())
		}
	}
}

// waitCovered waits until an inventory has covered the pending usage, and
// returns how many were started for it.
func (r *inventoryRuns) waitCovered(t *testing.T, what string) int32 {
	t.Helper()
	var checked int32
	r.waitFor(t, what, func() bool {
		// Read the database once after each inventory. Constant reads slow the
		// receiver down until the inventory itself finds the database busy.
		returned := r.returned()
		if returned == checked {
			return false
		}
		checked = returned
		needed, err := r.database.TelemetryNeedsInventory(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return !needed
	})
	return r.started.Load()
}

// assertFinite fails when an inventory followed the covered ones, or one that
// had not failed.
func (r *inventoryRuns) assertFinite(t *testing.T, covered int32) {
	t.Helper()
	needed, err := r.database.TelemetryNeedsInventory(context.Background())
	if err != nil || needed || r.started.Load() != covered || covered > r.failed.Load()+1 {
		t.Fatalf("finite reconciliation needed=%v inventories=%d failed=%d, %d when the coverage was committed: %v",
			needed, r.started.Load(), r.failed.Load(), covered, err)
	}
}

var normalizationFaultSequence atomic.Uint64

// One delivery whose first normalization fails is normalized again without
// another delivery, and its usage is counted once.
func TestServeRetriesFailedNormalizationWithoutAnotherDelivery(t *testing.T) {
	const thread = "retried-background"
	var attempts atomic.Int32
	var fail atomic.Bool
	fail.Store(true)
	attempted := make(chan struct{}, 1)
	function := fmt.Sprintf("normalization_fault_%d", normalizationFaultSequence.Add(1))
	if err := sqlite.RegisterScalarFunction(function, 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		attempts.Add(1)
		if fail.Load() {
			select {
			case attempted <- struct{}{}:
			default:
			}
			return nil, errors.New("temporary normalization failure")
		}
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}

	database, root := openStore(t)
	home := t.TempDir()
	writeCodexConfig(t, home, "[features]\nmemories = true\n", 0600)
	if err := SaveConfig(root, Config{Enabled: true, Port: freePort(t), RetentionDays: 7}); err != nil {
		t.Fatal(err)
	}
	if _, err := database.DB.Exec("CREATE TRIGGER normalization_fault BEFORE INSERT ON telemetry_observations BEGIN SELECT " + function + "(); END"); err != nil {
		t.Fatal(err)
	}
	initialCursor, err := database.TelemetryCursorPosition(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	var clock atomic.Int64
	clock.Store(receivedAt.UnixNano())
	var clockReads atomic.Int32
	inventories := &inventoryRuns{database: database}
	initialSettled := make(chan struct{})
	ready := make(chan string, 1)
	published := make(chan struct{})
	var publishOwned sync.Once
	done := make(chan error, 1)
	stopped := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		defer close(stopped)
		done <- Serve(ctx, ServeOptions{
			StateRoot: root, Home: home, Store: database,
			Now: func() time.Time {
				if clockReads.Add(1) == 3 {
					close(initialSettled)
				}
				return time.Unix(0, clock.Load()).UTC()
			},
			SettleEvery: 10 * time.Millisecond,
			Ready:       func(addr string) { ready <- addr },
			Published: func() {
				var owned int
				if err := database.DB.QueryRow(`SELECT count(*) FROM telemetry_observations WHERE thread_id=? AND state='otel_owned'`, thread).Scan(&owned); err == nil && owned > 0 {
					publishOwned.Do(func() { close(published) })
				}
			},
			Inventory: inventories.run,
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-stopped:
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			default:
			}
		case <-time.After(10 * time.Second):
			t.Error("receiver did not stop")
		}
	})
	var addr string
	select {
	case addr = <-ready:
	case err := <-done:
		t.Fatalf("receiver before ready: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("receiver did not start")
	}
	// Ensure the initial drain has finished before the single HTTP delivery.
	select {
	case <-initialSettled:
	case <-time.After(10 * time.Second):
		t.Fatal("receiver did not finish initial recovery")
	}
	token, err := ReadToken(root)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPost, "http://"+addr+LogsPath,
		strings.NewReader(exportBody(codexResource, completed(thread, "1000", "10"))))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(TokenHeader, token)
	response, err := (&http.Client{Timeout: 5 * time.Second}).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("receipt status=%d", response.StatusCode)
	}
	select {
	case <-attempted:
	case <-time.After(10 * time.Second):
		t.Fatal("normalization did not encounter the injected fault")
	}
	// The fault still holds the cursor, so the journal shows the one delivery.
	journal := &Journal{Dir: JournalDir(root)}
	delivered, end, err := journal.ReadFrom(initialCursor, 10)
	if err != nil || len(delivered) != 1 {
		t.Fatalf("journal holds %d deliveries, want 1: %v", len(delivered), err)
	}
	// Remove the fault without sending another request or restarting the listener.
	fail.Store(false)
	// The receiver asks for an inventory only after it stored the observation.
	covered := inventories.waitCovered(t, "acknowledged journal record did not recover with a committed inventory")
	assertOwnership(t, database, thread, ownership{states: map[string]int{"pending": 1}})
	normalized := attempts.Load()
	if normalized < 2 {
		t.Fatalf("normalization attempts=%d, want the failure and a retry", normalized)
	}
	assertDelivery := func() {
		t.Helper()
		cursor, err := database.TelemetryCursorPosition(context.Background())
		if err != nil || cursor != end {
			t.Fatalf("cursor=%+v, want the end of the one delivery %+v: %v", cursor, end, err)
		}
		records, _, err := journal.ReadFrom(initialCursor, 10)
		if err != nil || len(records) != 1 {
			t.Fatalf("journal holds %d deliveries, want 1: %v", len(records), err)
		}
	}
	assertDelivery()
	clock.Store(receivedAt.Add(SettleAfter + time.Second).UnixNano())
	select {
	case <-published:
	case <-time.After(45 * time.Second):
		t.Fatal("counted usage was not published")
	}
	assertOwnership(t, database, thread, ownership{otelEvents: 1, otelTokens: 1010, usageSessions: 1, markers: 1, states: map[string]int{"otel_owned": 1}})
	assertDelivery()
	if attempts.Load() != normalized {
		t.Fatalf("normalization attempts=%d after recovery, want %d", attempts.Load(), normalized)
	}
	inventories.assertFinite(t, covered)
}
