package store

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
)

func TestLogicalCurrentProjectionStore(t *testing.T) {
	require := func(t *testing.T, core *Store, round containerRound, snapshot ContainerRevalidator) (untouched bool, err error) {
		t.Helper()
		err = inTransaction(t, core, func(tx *sql.Tx) error {
			var err error
			untouched, err = core.RequireCurrentRound(t.Context(), tx, round.id, round.item, snapshot)
			return err
		})
		return untouched, err
	}

	t.Run("Round", func(t *testing.T) {
		_, core, sessions := servingTestStores(t)
		wants := func(round containerRound, want bool) {
			t.Helper()
			before := registryLedger(t, core)
			if untouched, err := require(t, core, round, &revalidation{}); err != nil || untouched != want {
				t.Fatalf("round %s: untouched %t, %v; want %t", round.id, untouched, err, want)
			}
			if registryLedger(t, core) != before {
				t.Fatal("checking a round changed state")
			}
		}
		refuses := func(round containerRound, want error) {
			t.Helper()
			if _, err := require(t, core, round, &revalidation{}); !errors.Is(err, want) {
				t.Fatalf("round %s: %v, want %v", round.id, err, want)
			}
		}
		first := newContainerRound(t, core, "r1", "lineage", "g1", 0, "a")
		if err := first.accept(t, core); err != nil {
			t.Fatal(err)
		}
		// Nothing registers a lineage but the first history write.
		refuses(first, ErrCurrentConflict)
		if err := first.admit(t, core, 1); err != nil {
			t.Fatal(err)
		}
		wants(first, false)
		if err := first.complete(t, core); err != nil {
			t.Fatal(err)
		}
		wants(first, false)
		if err := core.FinishInventory(t.Context(), "r1", "complete"); err != nil {
			t.Fatal(err)
		}
		refuses(first, ErrCurrentConflict)

		round := newContainerRound(t, core, "r2", "lineage", "g2", 1, "a")
		if err := round.accept(t, core); err != nil {
			t.Fatal(err)
		}
		wants(round, true)
		refuses(first, ErrCurrentConflict)
		for name, change := range map[string]func(*InventoryContainer){
			"registration": func(item *InventoryContainer) { item.Capture.RegistrationVersion++ },
			"generation":   func(item *InventoryContainer) { item.Capture.Generation = "g1" },
			"lineage":      func(item *InventoryContainer) { item.Capture.Lineage = "other" },
			"manifest": func(item *InventoryContainer) {
				item.Manifest = ingest.NewDomainManifest(ingest.DomainUsage, nil)
			},
		} {
			t.Run(name, func(t *testing.T) {
				other := round
				change(&other.item)
				refuses(other, ErrCurrentConflict)
			})
		}
		changed := errors.New("object changed")
		if _, err := require(t, core, round, &revalidation{err: changed}); !errors.Is(err, changed) {
			t.Fatalf("a changed container: %v", err)
		}
		if untouched, err := require(t, core, round, nil); err != nil || !untouched {
			t.Fatalf("without revalidation: %t, %v", untouched, err)
		}
		// A registration that moved, as another writer's would.
		ownershipExec(t, core.DB, `UPDATE logical_container_registrations SET version=version+1`)
		refuses(round, ErrCurrentConflict)
		ownershipExec(t, core.DB, `UPDATE logical_container_registrations SET version=version-1`)
		ownershipExec(t, core.DB, `UPDATE derived_snapshot_generation SET epoch=epoch+1`)
		refuses(round, ErrCurrentConflict)
		ownershipExec(t, core.DB, `UPDATE derived_snapshot_generation SET epoch=epoch-1`)
		if err := core.InvalidateContainer(t.Context(), "r2", ContainerFailure{Container: registryContainer, RegistrationVersion: 1, Kind: ContainerMissing}); err != nil {
			t.Fatal(err)
		}
		refuses(round, ErrCurrentConflict)
		if _, err := require(t, sessions, newContainerRound(t, sessions, "s", "lineage", "g", 1, "a"), nil); err == nil {
			t.Fatal("the session index accepted a current round")
		}
		other := newClientRound(t, core, multiLineageContainer, "c", "lineage", "g", 0, "a")
		if _, err := require(t, core, other, nil); err == nil {
			t.Fatal("another client has a current round")
		}
	})

	t.Run("Pointer", func(t *testing.T) {
		_, core, _ := servingTestStores(t)
		ownershipExec(t, core.DB, `INSERT INTO opencode_session_state(source_key,container_slot,current_generation) VALUES('opencode:db-session:l:a','opencode',1),('opencode:db-session:l:b','opencode',1);
		  INSERT INTO opencode_record_state(source_key,generation,record_key,record_kind) VALUES
		    ('opencode:db-session:l:a',0,'opencode:u','undated_history'),('opencode:db-session:l:a',0,'opencode:x','retained'),('opencode:db-session:l:a',1,'opencode:x','current'),
		    ('opencode:db-session:l:a',2,'opencode:x','current'),('opencode:db-session:l:a',2,'opencode:y','retained'),('opencode:db-session:l:b',1,'opencode:z','current');
		  UPDATE derived_snapshot_generation SET dirty=0`)
		change := func(run func(*sql.Tx) error) error { return inTransaction(t, core, run) }
		records := func() int { return ownershipCount(t, core.DB, `SELECT count(*) FROM opencode_record_state`) }
		revision := ownershipCount(t, core.DB, `SELECT revision FROM serving_generation`)
		for _, from := range []int64{0, 2} {
			if err := change(func(tx *sql.Tx) error { return SwitchOpenCodeCurrent(t.Context(), tx, "opencode:db-session:l:a", from) }); !errors.Is(err, ErrCurrentConflict) {
				t.Fatalf("switched from %d: %v", from, err)
			}
		}
		if records() != 6 || ownershipCount(t, core.DB, `SELECT revision FROM serving_generation`) != revision {
			t.Fatal("a refused switch changed state")
		}
		if err := change(func(tx *sql.Tx) error { return SwitchOpenCodeCurrent(t.Context(), tx, "opencode:db-session:l:a", 1) }); err != nil {
			t.Fatal(err)
		}
		// The other generations go, records without a date and other sessions stay.
		if records() != 4 || ownershipCount(t, core.DB, `SELECT count(*) FROM opencode_record_state WHERE generation=2 OR record_kind='undated_history' OR record_key='opencode:z'`) != 4 {
			t.Fatal("the switch kept or removed the wrong records")
		}
		if ownershipCount(t, core.DB, `SELECT revision FROM serving_generation`) != revision+1 || ownershipCount(t, core.DB, `SELECT dirty FROM derived_snapshot_generation`) != 1 {
			t.Fatal("the switch was not published")
		}
	})

	t.Run("Unreadable", func(t *testing.T) {
		root, core, _ := servingTestStores(t)
		newContainerRound(t, core, "r1", "lineage", "g1", 0, "a").commit(t, core)
		ownershipExec(t, core.DB, `INSERT INTO opencode_session_state(source_key,container_slot,current_status) VALUES('opencode:db-session:lineage:a','opencode','finalized'),
		  ('opencode:db-session:lineage:b','opencode','absent'),('opencode:db-session:lineage:c','opencode','unavailable'),('opencode:db-session:other:d','elsewhere','finalized')`)
		// Another client's slot of the same name is not this one.
		other := ingest.Container{Client: sourceid.Codex, Slot: registrySlot}
		newClientRound(t, core, other, "c1", "codex-lineage", "g1", 0, "x").commit(t, core)
		if err := newClientRound(t, core, other, "c2", "codex-lineage", "g2", 1, "x").accept(t, core); err != nil {
			t.Fatal(err)
		}
		if err := core.InvalidateContainer(t.Context(), "c2", ContainerFailure{Container: other, RegistrationVersion: 1, Kind: ContainerMissing}); err != nil {
			t.Fatal(err)
		}
		if got := ownershipCount(t, core.DB, `SELECT count(*) FROM opencode_session_state WHERE current_status='finalized'`); got != 2 {
			t.Fatalf("another client's failure left %d finalized sessions", got)
		}
		round := newContainerRound(t, core, "r2", "lineage", "g2", 1, "a")
		if err := round.accept(t, core); err != nil {
			t.Fatal(err)
		}
		if err := core.InvalidateContainer(t.Context(), "r2", ContainerFailure{Container: registryContainer, RegistrationVersion: 1, Kind: ContainerUnreadable}); err != nil {
			t.Fatal(err)
		}
		if got := ownershipCount(t, core.DB, `SELECT count(*) FROM opencode_session_state WHERE source_key||current_status||current_reason IN (
		  'opencode:db-session:lineage:apendingsource_unavailable','opencode:db-session:lineage:babsent','opencode:db-session:lineage:cunavailable','opencode:db-session:other:dfinalized')`); got != 4 {
			t.Fatalf("%d sessions have the expected status", got)
		}
		wantCoverage(t, root, ContainerUnavailable, ContainerUnreadable, 0)
	})
}

// A container whose admission stands while one member ended without a read:
// only the missing token tells that member from one that evidence holds.
func TestContainerHeldNeedsEveryToken(t *testing.T) {
	_, core, _ := servingTestStores(t)
	round := newContainerRound(t, core, "r1", "lineage", "g1", 0, "a", "b")
	if err := round.accept(t, core); err != nil {
		t.Fatal(err)
	}
	if err := round.admit(t, core, 1); err != nil {
		t.Fatal(err)
	}
	held := func() (held bool) {
		t.Helper()
		if err := inTransaction(t, core, func(tx *sql.Tx) (err error) {
			held, err = core.ContainerHeld(t.Context(), tx, round.id, round.item)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return held
	}
	ownershipExec(t, core.DB, `UPDATE source_domain_checkpoints SET state='failed' WHERE inventory_id='r1' AND source_path=?`, round.marks[1].Key.Stored)
	if ownershipCount(t, core.DB, `SELECT count(*) FROM inventory_containers WHERE state='admitted'`) != 1 ||
		ownershipCount(t, core.DB, `SELECT count(*) FROM source_domain_checkpoints WHERE state='failed' AND committed_token IS NULL`) != 1 {
		t.Fatal("the member did not fail unread in an admitted container")
	}
	if held() {
		t.Fatal("a member that was never read counts as held")
	}
	// Read to its token, the same failed member is held.
	ownershipExec(t, core.DB, `UPDATE source_domain_checkpoints SET committed_token=captured_token WHERE inventory_id='r1'`)
	if !held() {
		t.Fatal("a read member without coverage is not held")
	}
}
