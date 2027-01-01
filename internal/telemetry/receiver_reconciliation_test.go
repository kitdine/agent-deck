package telemetry

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

// New background usage is counted once after the inventory that the receiver
// asked for, and a delivery with other counts does not take it back.
func TestServeReconcilesNewBackgroundUsageAndRetainsItAfterConflictingDelivery(t *testing.T) {
	database, root := openStore(t)
	if err := SaveConfig(root, Config{Enabled: true, Port: freePort(t), RetentionDays: 7}); err != nil {
		t.Fatal(err)
	}
	var clock atomic.Int64
	clock.Store(receivedAt.UnixNano())
	inventories := &inventoryRuns{database: database}
	// Publications before and after the usage is counted.
	var announced, counted atomic.Int32
	ready := make(chan string, 1)
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		done <- Serve(ctx, ServeOptions{
			StateRoot: root, Home: t.TempDir(), Store: database,
			Now: func() time.Time { return time.Unix(0, clock.Load()).UTC() }, SettleEvery: 10 * time.Millisecond,
			Ready: func(addr string) { ready <- addr },
			Published: func() {
				var owned int
				if err := database.DB.QueryRow(`SELECT count(*) FROM telemetry_observations WHERE thread_id='finite-background' AND state='otel_owned'`).Scan(&owned); err != nil {
					t.Errorf("read at publication: %v", err)
				} else if owned == 0 {
					announced.Add(1)
				} else {
					counted.Add(1)
				}
			},
			Inventory: inventories.run,
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("receiver did not stop")
		}
	})
	var addr string
	select {
	case addr = <-ready:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("receiver did not start")
	}
	token, err := ReadToken(root)
	if err != nil {
		t.Fatal(err)
	}
	post := func(output string) {
		t.Helper()
		request, _ := http.NewRequest(http.MethodPost, "http://"+addr+LogsPath, strings.NewReader(exportBody(codexResource, completed("finite-background", "1000", output))))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set(TokenHeader, token)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("receipt status %d", response.StatusCode)
		}
	}
	post("10")
	covered := inventories.waitCovered(t, "new usage was not covered by an inventory")
	// Each completed inventory requests a publication before the grace period;
	// one that reports an error, even after its coverage was committed, does not.
	// Advance the business clock only after that, so that it cannot race the
	// settlement ticker.
	inventories.waitFor(t, "completed inventory was not published", func() bool {
		return inventories.returned() == covered && announced.Load() == inventories.completed.Load()
	})
	assertOwnership(t, database, "finite-background", ownership{states: map[string]int{"pending": 1}})
	clock.Store(receivedAt.Add(SettleAfter + time.Second).UnixNano())
	inventories.waitFor(t, "counted change was not published", func() bool { return counted.Load() > 0 })
	assertOwnership(t, database, "finite-background", ownership{otelEvents: 1, otelTokens: 1010, usageSessions: 1, markers: 1, states: map[string]int{"otel_owned": 1}})
	inventories.assertFinite(t, covered)
	index, err := store.OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	var projected int
	if err := index.DB.QueryRow(`SELECT count(*) FROM session_sources WHERE substr(source_path,1,5)='otel:'`).Scan(&projected); err != nil || projected != 1 {
		t.Fatalf("background projection=%d err=%v", projected, err)
	}
	post("11")
	inventories.waitFor(t, "conflicting delivery was not processed", func() bool {
		return ownershipOf(t, database, "finite-background").states["conflict"] > 0
	})
	assertOwnership(t, database, "finite-background", ownership{otelEvents: 1, otelTokens: 1010, usageSessions: 1,
		markers: 1, states: map[string]int{"conflict": 1, "otel_owned": 1}})
	if err := index.DB.QueryRow(`SELECT count(*) FROM session_sources WHERE substr(source_path,1,5)='otel:'`).Scan(&projected); err != nil || projected != 1 {
		t.Fatalf("unchanged session projection=%d err=%v", projected, err)
	}
	inventories.assertFinite(t, covered)
}

func TestReconcilerDoesNotProjectConflictingNormalizationWithoutCountedChange(t *testing.T) {
	database, _ := openStore(t)
	ownedConversation(t, database, "conflict-projection")
	journal := &Journal{Dir: t.TempDir(), SegmentBytes: DefaultSegmentBytes, Cap: DefaultJournalCap, Now: func() time.Time { return receivedAt }}
	records, err := Decode([]byte(exportBody(codexResource, completed("conflict-projection", "1000", "11"))))
	if err != nil {
		t.Fatal(err)
	}
	if err := journal.Append(records); err != nil {
		t.Fatal(err)
	}
	calls := 0
	r := &Reconciler{Store: database, Journal: journal, Now: func() time.Time { return receivedAt.Add(time.Hour) }, Batch: 10,
		SessionsChanged: func(context.Context) error {
			calls++
			return nil
		}}
	if result, err := r.Drain(context.Background()); err != nil || result.Changed || result.Conflict != 1 {
		t.Fatalf("drain conflict=%+v err=%v", result, err)
	}
	for range 2 {
		if result, err := r.Settle(context.Background()); err != nil || result.Changed || calls != 0 {
			t.Fatalf("unchanged usage was reprojected: %+v calls=%d err=%v", result, calls, err)
		}
	}
}
