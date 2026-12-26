package scanruntime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

var inventoryDomains = []struct {
	name     string
	open     func(context.Context, string) (*store.Store, error)
	sessions bool
}{{"core", store.Open, false}, {"sessions", store.OpenSessions, true}}

// abandonedAcceptance is crashedAcceptance over a chosen source set: both
// domains keep a pending inventory with that id as their coverage head.
func abandonedAcceptance(t *testing.T, root, id string, sources []ingest.Source) {
	t.Helper()
	ctx := context.Background()
	for _, domain := range inventoryDomains {
		db, err := domain.open(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		err = (&round{inventoryID: id}).acceptDomainInventory(ctx, db, sources, nil, domain.sessions, time.Now())
		if closeErr := db.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func inventoryCheckpoints(t *testing.T, db *store.Store, id string) (count int) {
	t.Helper()
	if err := db.DB.QueryRow(`SELECT count(*) FROM source_domain_checkpoints WHERE inventory_id=?`, id).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// Two workers died after accepting. The older acceptance is pending without
// being the head, as a staged inventory is; the newer one is the pending head.
// A later round of another id, entered either way, leaves only its own
// inventory in both stores.
func TestFreshRoundReclaimsOtherAbortedInventories(t *testing.T) {
	for _, mode := range []struct {
		name    string
		serving bool
	}{{"direct", false}, {"serving", true}} {
		t.Run(mode.name, func(t *testing.T) {
			testFreshRoundReclaimsAbortedInventories(t, mode.serving)
		})
	}
}

func testFreshRoundReclaimsAbortedInventories(t *testing.T, serving bool) {
	ctx := context.Background()
	home := t.TempDir()
	root, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
	if err != nil {
		t.Fatal(err)
	}
	source := writeServingSource(t, home, "2000/01/01", time.Now().Add(-time.Hour), 11)
	seed := newRoundWithID(home, "seed", 1)
	seed.executeWith(ctx, root, false, nil)
	if seed.result.Usage.State != "completed" || seed.result.Session.State != "completed" {
		t.Fatalf("seed did not complete: %+v", seed.result)
	}
	if serving {
		// The seed published today's full serving snapshot, and a settled state
		// runs a serving request as a direct round. Remove only this test's
		// generated cache so the round enters through the serving batches.
		if err := os.Remove(filepath.Join(root, "desktop-serving-snapshot.json")); err != nil {
			t.Fatal(err)
		}
		if servingSettled(ctx, root, home, nil) {
			t.Fatal("serving stayed settled without its publication")
		}
	}
	appendServingRecord(t, source, time.Now().Add(-time.Minute), 17)
	crashedAcceptance(t, home, root, "aborted-old")
	crashedAcceptance(t, home, root, "aborted-new")
	for _, domain := range inventoryDomains {
		db, err := domain.open(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		head, runs := inventoryRuns(t, db.DB)
		db.Close()
		if head != "aborted-new" || len(runs) != 3 ||
			runs[0] != (inventoryRun{"aborted-new", "pending"}) ||
			runs[1] != (inventoryRun{"aborted-old", "pending"}) ||
			runs[2] != (inventoryRun{"seed", "complete"}) {
			t.Fatalf("%s precondition: head=%q runs=%v", domain.name, head, runs)
		}
	}

	fresh := newRoundWithID(home, "fresh", 2)
	fresh.serving = serving
	servingBatches := 0
	fresh.beforeServingBatch = func(int) { servingBatches++ }
	fresh.executeWith(ctx, root, false, nil)
	if (servingBatches != 0) != serving {
		t.Fatalf("serving batches=%d, serving entry=%t", servingBatches, serving)
	}
	if fresh.result.Usage.State != "completed" || fresh.result.Session.State != "completed" {
		t.Fatalf("fresh round did not complete: %+v", fresh.result)
	}
	if imported := fresh.result.Usage.Changes["imported"]; imported != 1 {
		t.Fatalf("fresh round imported %d events, want the appended one", imported)
	}
	for _, domain := range inventoryDomains {
		t.Run(domain.name, func(t *testing.T) {
			db, err := domain.open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			head, runs := inventoryRuns(t, db.DB)
			if head != "fresh" || len(runs) != 1 || runs[0] != (inventoryRun{"fresh", "complete"}) {
				t.Fatalf("after newer complete scan: head=%q runs=%v", head, runs)
			}
			var checkpoints, foreign int
			if err := db.DB.QueryRow(`SELECT count(*),coalesce(sum(inventory_id<>'fresh'),0) FROM source_domain_checkpoints`).Scan(&checkpoints, &foreign); err != nil {
				t.Fatal(err)
			}
			if checkpoints != 1 || foreign != 0 {
				t.Fatalf("checkpoints=%d, of abandoned inventories=%d", checkpoints, foreign)
			}
			coverage, err := db.ReadSourceCoverage(ctx)
			if err != nil || coverage.State != "complete" || coverage.InventoryID != "fresh" || coverage.Sources != 1 || coverage.Committed != 1 {
				t.Fatalf("coverage=%+v err=%v", coverage, err)
			}
		})
	}
}

// The next worker can also die before publishing a new inventory. The cleanup
// that precedes its acceptance already reclaims older abandoned rows, in more
// than one reclaim transaction, and keeps the abandoned head and the latest
// complete inventory with their coverage rows. That head is the incoming
// round's own earlier acceptance: the round is told to accept under a new
// attempt id, again when the cleanup is repeated, and that acceptance succeeds.
func TestAbandonedInventoryReclaimPreservesHeadAndLatestComplete(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	root, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
	if err != nil {
		t.Fatal(err)
	}
	writeServingSource(t, home, "2000/01/01", time.Now().Add(-time.Hour), 11)
	seed := newRoundWithID(home, "seed", 1)
	seed.executeWith(ctx, root, false, nil)
	if seed.result.Usage.State != "completed" || seed.result.Session.State != "completed" {
		t.Fatalf("seed did not complete: %+v", seed.result)
	}
	// More rows than two reclaim transactions remove.
	abandoned := make([]ingest.Source, 300)
	for i := range abandoned {
		abandoned[i] = ingest.Source{Path: fmt.Sprintf("/synthetic/%03d.jsonl", i), Identity: "synthetic", Size: 10}
	}
	abandonedAcceptance(t, root, "old-abandoned", abandoned)
	crashedAcceptance(t, home, root, "replayed")

	lock, err := store.AcquireScanLock(ctx, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	for _, domain := range inventoryDomains {
		t.Run(domain.name, func(t *testing.T) {
			db, err := domain.open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if got := inventoryCheckpoints(t, db, "old-abandoned"); got != len(abandoned) {
				t.Fatalf("precondition: old checkpoints=%d", got)
			}
			// One connection: a reclaim started inside the pausing transaction
			// would wait for it until the deadline.
			db.DB.SetMaxOpenConns(1)
			bounded, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			kept := []inventoryRun{{"replayed", "paused"}, {"seed", "complete"}}
			// The repeats are a round retried after failing between the cleanup
			// and its acceptance, and a round of another id.
			for _, round := range []struct {
				id     string
				exists bool
			}{{"replayed", true}, {"replayed", true}, {"new-round", false}} {
				exists, err := db.AbandonScanInventories(bounded, round.id)
				if err != nil || exists != round.exists {
					t.Fatalf("round %q: exists=%t err=%v", round.id, exists, err)
				}
				head, runs := inventoryRuns(t, db.DB)
				if head != "replayed" || len(runs) != len(kept) || runs[0] != kept[0] || runs[1] != kept[1] {
					t.Fatalf("round %q before next acceptance: head=%q runs=%v", round.id, head, runs)
				}
				for id, want := range map[string]int{"old-abandoned": 0, "replayed": 1, "seed": 1} {
					if got := inventoryCheckpoints(t, db, id); got != want {
						t.Fatalf("round %q: %s checkpoints=%d, want %d", round.id, id, got, want)
					}
				}
			}
			attempt := roundInventoryID("replayed", true)
			if err := (&round{inventoryID: attempt}).acceptDomainInventory(bounded, db, abandoned[:3], nil, domain.sessions, time.Now()); err != nil {
				t.Fatalf("acceptance under the new attempt id: %v", err)
			}
			head, runs := inventoryRuns(t, db.DB)
			if head != attempt || len(runs) != 3 || runs[0] != kept[0] || runs[1] != (inventoryRun{attempt, "pending"}) || runs[2] != kept[1] {
				t.Fatalf("after next acceptance: head=%q runs=%v", head, runs)
			}
		})
	}
}

// Another scan owns scan.lock while its acceptance is still pending. A round
// that cannot take the lock, entered either way, fails before the cleanup and
// leaves that acceptance and its coverage rows alone.
func TestRoundWithoutScanLockLeavesPendingInventories(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	root, _, err := prepareStateRoot(filepath.Join(home, ".agentdeck"))
	if err != nil {
		t.Fatal(err)
	}
	writeServingSource(t, home, "2000/01/01", time.Now().Add(-time.Hour), 11)
	seed := newRoundWithID(home, "seed", 1)
	seed.executeWith(ctx, root, false, nil)
	if seed.result.Usage.State != "completed" || seed.result.Session.State != "completed" {
		t.Fatalf("seed did not complete: %+v", seed.result)
	}
	// Remove only this test's generated cache: the serving entry is not settled.
	if err := os.Remove(filepath.Join(root, "desktop-serving-snapshot.json")); err != nil {
		t.Fatal(err)
	}
	crashedAcceptance(t, home, root, "in-flight")
	lock, err := store.AcquireScanLock(ctx, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()

	for _, mode := range []struct {
		name    string
		serving bool
	}{{"direct", false}, {"serving", true}} {
		t.Run(mode.name, func(t *testing.T) {
			waiting, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
			defer cancel()
			blocked := newRoundWithID(home, "blocked-"+mode.name, 2)
			blocked.serving = mode.serving
			blocked.beforeServingBatch = func(int) { t.Error("serving batch ran without the scan lock") }
			blocked.executeWith(waiting, root, false, nil)
			if blocked.result.Usage.State != "failed" || blocked.result.Session.State != "failed" {
				t.Fatalf("round without the scan lock: %+v", blocked.result)
			}
			for _, domain := range inventoryDomains {
				db, err := domain.open(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				head, runs := inventoryRuns(t, db.DB)
				checkpoints := inventoryCheckpoints(t, db, "in-flight")
				db.Close()
				if head != "in-flight" || len(runs) != 2 ||
					runs[0] != (inventoryRun{"in-flight", "pending"}) ||
					runs[1] != (inventoryRun{"seed", "complete"}) || checkpoints != 1 {
					t.Fatalf("%s: head=%q runs=%v checkpoints=%d", domain.name, head, runs, checkpoints)
				}
			}
		})
	}
}
