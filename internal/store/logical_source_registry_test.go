package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
)

const registrySlot = "opencode"

var registryContainer = ingest.Container{Client: sourceid.OpenCode, Slot: registrySlot}

// revalidation is a snapshot whose container check returns err.
type revalidation struct {
	err   error
	calls int
}

func (r *revalidation) RevalidateContainer(context.Context, ingest.ContainerCapture, ingest.DomainManifest) error {
	r.calls++
	return r.err
}

type containerRound struct {
	id      string
	item    InventoryContainer
	sources []InventorySource
	marks   []ingest.LogicalMark
}

// newContainerRound describes one captured container with the given sessions,
// as an adapter and T1's manifest would.
func newContainerRound(t *testing.T, s *Store, id, lineage, generation string, version uint64, sessions ...string) containerRound {
	t.Helper()
	return newClientRound(t, s, registryContainer, id, lineage, generation, version, sessions...)
}

// newClientRound describes a captured container of any database client.
func newClientRound(t *testing.T, s *Store, container ingest.Container, id, lineage, generation string, version uint64, sessions ...string) containerRound {
	t.Helper()
	state := ingest.KnownLineage
	if version == 0 && len(sessions) > 0 {
		state = ingest.FirstAdmission
	} else if lineage == "" {
		state = ingest.ObservedEmpty
	}
	round := containerRound{id: id}
	for _, session := range sessions {
		key, err := sourceid.LogicalKey(container.Client, sourceid.DBSession, lineage, session)
		if err != nil {
			t.Fatal(err)
		}
		token := generation + ":" + session
		round.marks = append(round.marks, ingest.LogicalMark{Key: key, Domain: s.coverageDomain(), Lineage: lineage, Generation: generation, CapturedToken: token})
		round.sources = append(round.sources, InventorySource{Path: key.Stored, Identity: lineage, Token: token, Client: container.Client, Container: container.Slot})
	}
	round.item = InventoryContainer{Capture: ingest.ContainerCapture{Client: container.Client, ContainerKey: container.Slot, FormatID: string(container.Client) + "-v1", FormatRevision: 1,
		Generation: generation, ProjectionDigest: "projection", State: state, Lineage: lineage, RegistrationVersion: version, ObjectProof: []byte("object"), AdapterProof: []byte("adapter")},
		Manifest: ingest.NewDomainManifest(s.coverageDomain(), round.marks)}
	return round
}

func registryEpoch(t *testing.T, s *Store) int64 {
	t.Helper()
	return int64(ownershipCount(t, s.DB, "SELECT epoch FROM "+s.epochTable()))
}

func (r containerRound) accept(t *testing.T, s *Store) error {
	t.Helper()
	return s.AcceptInventoryWithContainers(t.Context(), r.id, registryEpoch(t, s), r.sources, []InventoryContainer{r.item}, time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC))
}

func inTransaction(t *testing.T, s *Store, run func(*sql.Tx) error) error {
	t.Helper()
	tx, err := s.DB.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := run(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (r containerRound) admit(t *testing.T, s *Store, count int) error {
	return inTransaction(t, s, func(tx *sql.Tx) error {
		if err := s.AdmitContainer(t.Context(), tx, r.id, r.item, &revalidation{}); err != nil {
			return err
		}
		for _, mark := range r.marks[:count] {
			if err := s.CommitLogicalCoverage(t.Context(), tx, r.id, r.item.Capture.ContainerKey, mark, mark.CapturedToken); err != nil {
				return err
			}
		}
		return nil
	})
}

func (r containerRound) complete(t *testing.T, s *Store) error {
	return inTransaction(t, s, func(tx *sql.Tx) error {
		return s.CompleteContainer(t.Context(), tx, r.id, r.item, &revalidation{})
	})
}

func (r containerRound) commit(t *testing.T, s *Store) {
	t.Helper()
	if err := r.accept(t, s); err != nil {
		t.Fatal(err)
	}
	if len(r.marks) > 0 {
		if err := r.admit(t, s, len(r.marks)); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.complete(t, s); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishInventory(t.Context(), r.id, "complete"); err != nil {
		t.Fatal(err)
	}
}

// coverageTestBudget keeps a loaded machine from turning an answer into a
// timeout. Only "slow read" is about the budget of the product.
const coverageTestBudget = time.Minute

func wantCoverage(t *testing.T, root string, state ContainerCoverageState, failure ContainerFailureKind, members int) ContainerCoverage {
	t.Helper()
	got, err := readContainerCoverageWithin(t.Context(), root, registryContainer, coverageTestBudget)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != state || got.Failure != failure || state == ContainerCovered && got.Members != members {
		t.Fatalf("container coverage %+v, want state %d, failure %q and %d members", got, state, failure, members)
	}
	return got
}

func TestContainerCoverageLifecycle(t *testing.T) {
	root, core, sessions := servingTestStores(t)
	wantCoverage(t, root, ContainerUnregistered, "", 0)

	first := newContainerRound(t, core, "r1", "lineage", "g1", 0, "a", "b")
	if err := first.accept(t, core); err != nil {
		t.Fatal(err)
	}
	// An accepted inventory alone registers nothing.
	wantCoverage(t, root, ContainerUnregistered, "", 0)
	if err := first.admit(t, core, 1); err != nil {
		t.Fatal(err)
	}
	// The first batch proves neither the whole container nor its absence.
	wantCoverage(t, root, ContainerUnconfirmed, "", 0)
	if err := first.complete(t, core); !errors.Is(err, ErrCoverageIncomplete) {
		t.Fatalf("completed with an uncommitted member: %v", err)
	}
	if err := core.FinishInventory(t.Context(), "r1", "complete"); !errors.Is(err, ErrCoverageIncomplete) {
		t.Fatalf("finished with an uncommitted member: %v", err)
	}
	if err := inTransaction(t, core, func(tx *sql.Tx) error {
		return core.CommitLogicalCoverage(t.Context(), tx, "r1", registrySlot, first.marks[1], first.marks[1].CapturedToken)
	}); err != nil {
		t.Fatal(err)
	}
	// Every member is committed, but nothing revalidated the container yet.
	if err := core.FinishInventory(t.Context(), "r1", "complete"); !errors.Is(err, ErrCoverageIncomplete) {
		t.Fatalf("finished without the container: %v", err)
	}
	if err := first.complete(t, core); err != nil {
		t.Fatal(err)
	}
	if err := core.FinishInventory(t.Context(), "r1", "complete"); err != nil {
		t.Fatal(err)
	}
	covered := wantCoverage(t, root, ContainerCovered, "", 2)
	if covered.Lineage != "lineage" || covered.Version != 1 || covered.Revision == 0 || covered.Epoch != registryEpoch(t, core) || covered.ObservedAt != "2026-12-23T01:00:00Z" {
		t.Fatalf("covered container: %+v", covered)
	}
	if coverage, err := core.ReadSourceCoverage(t.Context()); err != nil || coverage.State != "complete" || coverage.Sources != 2 || coverage.Committed != 2 {
		t.Fatalf("inventory coverage: %+v, %v", coverage, err)
	}
	registration, err := core.ReadContainerRegistration(t.Context(), registryContainer)
	if err != nil || registration.Version != 1 || registration.Lineage != "lineage" || string(registration.Proof) != "adapter" || string(registration.ObjectProof) != "object" ||
		len(registration.History) != 1 || registration.History[0].Lineage != "lineage" || registration.History[0].Slot != registrySlot {
		t.Fatalf("registration %+v, %v", registration, err)
	}

	// Unrelated commits, another client's slot and the session index change
	// revisions, not this answer.
	ownershipExec(t, core.DB, `UPDATE serving_generation SET revision=revision+5`)
	ownershipExec(t, sessions.DB, `UPDATE serving_generation SET revision=revision+5`)
	if again := wantCoverage(t, root, ContainerCovered, "", 2); again != covered {
		t.Fatalf("unrelated commits changed the answer: %+v, want %+v", again, covered)
	}
	if got, err := readContainerCoverageWithin(t.Context(), root, ingest.Container{Client: sourceid.Codex, Slot: registrySlot}, coverageTestBudget); err != nil || got.State != ContainerUnregistered {
		t.Fatalf("another client: %+v, %v", got, err)
	}

	// The database disappears: the slot is unavailable, its history stays.
	for _, kind := range []ContainerFailureKind{ContainerMissing, ContainerUnreadable, ContainerUnproven} {
		version, err := core.ReadContainerRegistration(t.Context(), registryContainer)
		if err != nil {
			t.Fatal(err)
		}
		id := "failure-" + string(kind)
		if err := core.AcceptInventory(t.Context(), id, registryEpoch(t, core), nil, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := core.InvalidateContainer(t.Context(), id, ContainerFailure{Container: registryContainer, RegistrationVersion: version.Version, Kind: kind}); err != nil {
			t.Fatal(err)
		}
		state := ContainerUnavailable
		if kind == ContainerUnproven {
			state = ContainerUnconfirmed
		}
		if got := wantCoverage(t, root, state, kind, 0); got.Lineage != "lineage" || got.ObservedAt != covered.ObservedAt {
			t.Fatalf("%s lost the history: %+v", kind, got)
		}
		if err := core.FinishInventory(t.Context(), id, "complete"); !errors.Is(err, ErrCoverageIncomplete) {
			t.Fatalf("finished with a %s container: %v", kind, err)
		}
		if err := core.FinishInventory(t.Context(), id, "partial"); err != nil {
			t.Fatal(err)
		}
	}

	// It comes back empty with its proven lineage.
	registration, err = core.ReadContainerRegistration(t.Context(), registryContainer)
	if err != nil {
		t.Fatal(err)
	}
	empty := newContainerRound(t, core, "r3", "lineage", "g3", registration.Version)
	empty.commit(t, core)
	wantCoverage(t, root, ContainerCovered, "", 0)
	// Later rounds reclaim the inventory; the registration still answers.
	for _, id := range []string{"r4", "r5"} {
		if err := core.AcceptInventory(t.Context(), id, registryEpoch(t, core), nil, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := core.FinishInventory(t.Context(), id, "complete"); err != nil {
			t.Fatal(err)
		}
	}
	if ownershipCount(t, core.DB, `SELECT count(*) FROM inventory_containers`) != 0 {
		t.Fatal("obsolete container rows were not reclaimed")
	}
	wantCoverage(t, root, ContainerCovered, "", 0)
	// A restored or replaced database proves nothing on this root.
	if err := core.MintDerivedSnapshotEpoch(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantCoverage(t, root, ContainerUnconfirmed, "", 0)
}

func TestContainerObservedEmptyIsCoveredWithoutLineage(t *testing.T) {
	root, core, sessions := servingTestStores(t)
	for _, domain := range []*Store{core, sessions} {
		newContainerRound(t, domain, "empty", "", "g1", 0).commit(t, domain)
	}
	got := wantCoverage(t, root, ContainerCovered, "", 0)
	if got.Lineage != "" || got.Version != 1 {
		t.Fatalf("empty container: %+v", got)
	}
	if ownershipCount(t, core.DB, `SELECT count(*) FROM logical_container_lineages`) != 0 {
		t.Fatal("an empty container invented a lineage")
	}
	if coverage, err := sessions.ReadSourceCoverage(t.Context()); err != nil || coverage.State != "complete" {
		t.Fatalf("session coverage of an empty container: %+v, %v", coverage, err)
	}
	// Its first members are admitted with a lineage afterwards.
	first := newContainerRound(t, core, "first", "lineage", "g2", 1, "a")
	first.item.Capture.State = ingest.FirstAdmission
	first.commit(t, core)
	wantCoverage(t, root, ContainerCovered, "", 1)
	// The same slot can no longer pass as a first empty database.
	again := newContainerRound(t, core, "again", "", "g3", 2)
	if err := again.accept(t, core); err != nil {
		t.Fatal(err)
	}
	if err := again.complete(t, core); !errors.Is(err, ErrContainerEvidence) {
		t.Fatalf("a used slot was accepted as empty: %v", err)
	}
	wantCoverage(t, root, ContainerCovered, "", 1)
}

func TestContainerInventoryRejectsInconsistentEvidence(t *testing.T) {
	_, core, _ := servingTestStores(t)
	for name, change := range map[string]func(*containerRound){
		"members without container": func(r *containerRound) { r.item.Capture.ContainerKey = "other" },
		"missing members digest":    func(r *containerRound) { r.item.Manifest.MembersDigest = "" },
		"understated members":       func(r *containerRound) { r.item.Manifest = ingest.NewDomainManifest(ingest.DomainUsage, r.marks[:1]) },
		"zero members without the empty digest": func(r *containerRound) {
			r.sources, r.item.Capture.State = nil, ingest.KnownLineage
			r.item.Manifest.MemberCount = 0
		},
		"wrong domain":               func(r *containerRound) { r.item.Manifest.Domain = ingest.DomainSession },
		"empty state with members":   func(r *containerRound) { r.item.Capture.State = ingest.ObservedEmpty },
		"known without lineage":      func(r *containerRound) { r.item.Capture.State, r.item.Capture.Lineage = ingest.KnownLineage, "" },
		"no state":                   func(r *containerRound) { r.item.Capture.State = 0 },
		"no generation":              func(r *containerRound) { r.item.Capture.Generation = "" },
		"path as slot":               func(r *containerRound) { r.item.Capture.ContainerKey = "/tmp/opencode.db" },
		"oversized proof":            func(r *containerRound) { r.item.Capture.AdapterProof = make([]byte, maxContainerProofBytes+1) },
		"member of another lineage":  func(r *containerRound) { r.sources[0].Identity = "other" },
		"member without a token":     func(r *containerRound) { r.sources[0].Token = "" },
		"member with a byte bound":   func(r *containerRound) { r.sources[0].End = 3 },
		"member of another client":   func(r *containerRound) { r.sources[0].Client = sourceid.Codex },
		"token differs from the set": func(r *containerRound) { r.sources[0].Token = "later" },
	} {
		t.Run(name, func(t *testing.T) {
			round := newContainerRound(t, core, "bad", "lineage", "g1", 0, "a", "b")
			change(&round)
			if err := round.accept(t, core); err == nil {
				t.Fatal("accepted inconsistent evidence")
			}
			if ownershipCount(t, core.DB, `SELECT (SELECT count(*) FROM inventory_runs)+(SELECT count(*) FROM inventory_containers)+(SELECT count(*) FROM source_domain_checkpoints)`) != 0 {
				t.Fatal("rejected evidence left rows behind")
			}
		})
	}
}

// Every write names its round, registration version, container generation and
// token. A stale or foreign one changes nothing.
func TestContainerCommitRejectsStaleClaims(t *testing.T) {
	root, core, _ := servingTestStores(t)
	newContainerRound(t, core, "r1", "lineage", "g1", 0, "a").commit(t, core)
	round := newContainerRound(t, core, "r2", "lineage", "g2", 1, "a", "b")
	if err := round.accept(t, core); err != nil {
		t.Fatal(err)
	}
	unchanged := func(t *testing.T, before string) {
		t.Helper()
		if databaseState(t, core.DB) != before {
			t.Fatal("a refused commit changed the database")
		}
	}
	admission := func(change func(*containerRound)) error {
		stale := round
		change(&stale)
		return stale.admit(t, core, 0)
	}
	for name, change := range map[string]func(*containerRound){
		"older version":     func(r *containerRound) { r.item.Capture.RegistrationVersion = 0 },
		"other generation":  func(r *containerRound) { r.item.Capture.Generation = "g1" },
		"other lineage":     func(r *containerRound) { r.item.Capture.Lineage = "other" },
		"other projection":  func(r *containerRound) { r.item.Capture.ProjectionDigest = "changed" },
		"finished round":    func(r *containerRound) { r.id = "r1" },
		"unknown round":     func(r *containerRound) { r.id = "absent" },
		"other format":      func(r *containerRound) { r.item.Capture.FormatRevision++ },
		"other enumeration": func(r *containerRound) { r.item.Manifest = ingest.NewDomainManifest(ingest.DomainUsage, r.marks[:1]) },
	} {
		t.Run("admit "+name, func(t *testing.T) {
			before := databaseState(t, core.DB)
			if err := admission(change); !errors.Is(err, ErrCoverageConflict) {
				t.Fatalf("admission error %v", err)
			}
			unchanged(t, before)
		})
	}
	t.Run("admit after the registration moved", func(t *testing.T) {
		ownershipExec(t, core.DB, `UPDATE logical_container_registrations SET version=version+1`)
		before := databaseState(t, core.DB)
		if err := round.admit(t, core, 0); !errors.Is(err, ErrCoverageConflict) {
			t.Fatalf("admission error %v", err)
		}
		unchanged(t, before)
		ownershipExec(t, core.DB, `UPDATE logical_container_registrations SET version=version-1`)
	})
	t.Run("changed container", func(t *testing.T) {
		before, moved := databaseState(t, core.DB), errors.New("moved")
		for _, commit := range []func(*sql.Tx, ContainerRevalidator) error{
			func(tx *sql.Tx, snapshot ContainerRevalidator) error {
				return core.AdmitContainer(t.Context(), tx, "r2", round.item, snapshot)
			},
			func(tx *sql.Tx, snapshot ContainerRevalidator) error {
				return core.CompleteContainer(t.Context(), tx, "r2", round.item, snapshot)
			},
		} {
			snapshot := &revalidation{err: moved}
			if err := inTransaction(t, core, func(tx *sql.Tx) error { return commit(tx, snapshot) }); !errors.Is(err, moved) || snapshot.calls != 1 {
				t.Fatalf("revalidation error %v after %d calls", err, snapshot.calls)
			}
			if err := inTransaction(t, core, func(tx *sql.Tx) error { return commit(tx, nil) }); err == nil {
				t.Fatal("committed without revalidation")
			}
		}
		unchanged(t, before)
	})
	member := func(change func(*string, *ingest.LogicalMark, *string)) error {
		id, mark, token := "r2", round.marks[0], round.marks[0].CapturedToken
		change(&id, &mark, &token)
		return inTransaction(t, core, func(tx *sql.Tx) error {
			return core.CommitLogicalCoverage(t.Context(), tx, id, registrySlot, mark, token)
		})
	}
	t.Run("member before admission", func(t *testing.T) {
		before := databaseState(t, core.DB)
		if err := member(func(*string, *ingest.LogicalMark, *string) {}); !errors.Is(err, ErrCoverageConflict) {
			t.Fatalf("member error %v", err)
		}
		unchanged(t, before)
	})
	if err := round.admit(t, core, 0); err != nil {
		t.Fatal(err)
	}
	if err := round.admit(t, core, 0); !errors.Is(err, ErrCoverageConflict) {
		t.Fatalf("second admission of one round: %v", err)
	}
	for name, change := range map[string]func(*string, *ingest.LogicalMark, *string){
		"old generation": func(_ *string, m *ingest.LogicalMark, _ *string) { m.Generation = "g1" },
		"old token":      func(_ *string, m *ingest.LogicalMark, token *string) { m.CapturedToken, *token = "g1:a", "g1:a" },
		"moved token":    func(_ *string, _ *ingest.LogicalMark, token *string) { *token = "g2:later" },
		"other lineage":  func(_ *string, m *ingest.LogicalMark, _ *string) { m.Lineage = "other" },
		"other domain":   func(_ *string, m *ingest.LogicalMark, _ *string) { m.Domain = ingest.DomainSession },
		"other round":    func(id *string, _ *ingest.LogicalMark, _ *string) { *id = "r1" },
	} {
		t.Run("member "+name, func(t *testing.T) {
			before := databaseState(t, core.DB)
			if err := member(change); !errors.Is(err, ErrCoverageConflict) {
				t.Fatalf("member error %v", err)
			}
			unchanged(t, before)
		})
	}
	// Another round takes over the head: the old one can no longer write.
	if err := core.AcceptInventory(t.Context(), "r3", registryEpoch(t, core), nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	before := databaseState(t, core.DB)
	if err := member(func(*string, *ingest.LogicalMark, *string) {}); !errors.Is(err, ErrCoverageConflict) {
		t.Fatalf("a superseded round committed a member: %v", err)
	}
	if err := core.InvalidateContainer(t.Context(), "r2", ContainerFailure{Container: registryContainer, RegistrationVersion: 1, Kind: ContainerMissing}); !errors.Is(err, ErrCoverageConflict) {
		t.Fatalf("a superseded round invalidated the slot: %v", err)
	}
	// r2 advanced the registration when it was admitted, so a failure that
	// still names version 1 is stale too.
	if err := core.InvalidateContainer(t.Context(), "r3", ContainerFailure{Container: registryContainer, RegistrationVersion: 1, Kind: ContainerMissing}); !errors.Is(err, ErrCoverageConflict) {
		t.Fatalf("a stale failure was recorded: %v", err)
	}
	unchanged(t, before)
	// The interrupted round keeps the evidence of the last complete one, but
	// the slot is not covered by it.
	if got, err := readContainerCoverageWithin(t.Context(), root, registryContainer, coverageTestBudget); err != nil || got.ObservedAt == "" {
		t.Fatalf("interrupted round: %+v, %v", got, err)
	}
}

// A container is held only when its whole current round was read and at least
// one member waits for accounting evidence.
func TestContainerHeldNeedsACompleteRead(t *testing.T) {
	_, core, _ := servingTestStores(t)
	round := newContainerRound(t, core, "r1", "lineage", "g1", 0, "a", "b")
	if err := round.accept(t, core); err != nil {
		t.Fatal(err)
	}
	held := func(change func(*InventoryContainer), want bool) {
		t.Helper()
		item := round.item
		change(&item)
		if err := inTransaction(t, core, func(tx *sql.Tx) error {
			got, err := core.ContainerHeld(t.Context(), tx, round.id, item)
			if err == nil && got != want {
				t.Errorf("held = %t, want %t", got, want)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	same := func(*InventoryContainer) {}
	held(same, false)
	ownershipExec(t, core.DB, `INSERT INTO usage_correction_evidence(client,kind,evidence_key,thread_id,range_start,range_end,source_path,candidate_key,record_family)
	  VALUES('opencode','pending','wait','a',0,1,?,'new','record')`, round.marks[0].Key.Stored)
	if err := round.admit(t, core, 1); err != nil {
		t.Fatal(err)
	}
	held(same, false) // "b" was not read yet.
	if err := inTransaction(t, core, func(tx *sql.Tx) error {
		return core.CommitLogicalCoverage(t.Context(), tx, round.id, registrySlot, round.marks[1], round.marks[1].CapturedToken)
	}); err != nil {
		t.Fatal(err)
	}
	held(same, true)
	held(func(item *InventoryContainer) { item.Capture.RegistrationVersion++ }, false)
	held(func(item *InventoryContainer) { item.Capture.Generation = "g0" }, false)
	held(func(item *InventoryContainer) { item.Manifest.MemberCount++ }, false)
	if err := round.complete(t, core); !errors.Is(err, ErrCoverageIncomplete) {
		t.Fatalf("completed a held container: %v", err)
	}
	if err := core.FinishInventory(t.Context(), round.id, "partial"); err != nil {
		t.Fatal(err)
	}
	held(same, false)
}

// A client whose replacement database gets a lineage of its own. OpenCode
// keeps one lineage per slot; TestOpenCodeSlotKeepsOneLineage covers it.
var multiLineageContainer = ingest.Container{Client: sourceid.Codex, Slot: "codex-fixture"}

func TestContainerLineageHistoryIsNeverReused(t *testing.T) {
	_, core, _ := servingTestStores(t)
	round := func(id, lineage string, version uint64, sessions ...string) containerRound {
		return newClientRound(t, core, multiLineageContainer, id, lineage, "g1", version, sessions...)
	}
	round("r1", "lineage", 0, "a").commit(t, core)
	// The slot now holds another database. Its lineage was never admitted.
	unknown := round("r2", "unknown", 1)
	if err := unknown.accept(t, core); err != nil {
		t.Fatal(err)
	}
	if err := unknown.complete(t, core); !errors.Is(err, ErrContainerEvidence) {
		t.Fatalf("an unknown lineage passed as known: %v", err)
	}
	// Admitting a recorded lineage a second time would count it twice.
	repeated := round("r3", "lineage", 1, "a")
	repeated.item.Capture.State = ingest.FirstAdmission
	if err := repeated.accept(t, core); err != nil {
		t.Fatal(err)
	}
	if err := repeated.admit(t, core, 1); !errors.Is(err, ErrCoverageConflict) {
		t.Fatalf("a recorded lineage was admitted again: %v", err)
	}
	// A replacement database gets its own lineage, and the old one stays.
	replaced := round("r4", "second", 1, "a")
	replaced.item.Capture.State = ingest.FirstAdmission
	replaced.commit(t, core)
	registration, err := core.ReadContainerRegistration(t.Context(), multiLineageContainer)
	if err != nil || registration.Lineage != "second" || len(registration.History) != 2 {
		t.Fatalf("lineage history: %+v, %v", registration, err)
	}
}

func TestContainerCoverageReadFailuresProveNothing(t *testing.T) {
	covered := func(t *testing.T) (string, *Store) {
		root, core, _ := servingTestStores(t)
		newContainerRound(t, core, "r1", "lineage", "g1", 0, "a").commit(t, core)
		return root, core
	}
	fails := func(t *testing.T, ctx context.Context, root string) error {
		t.Helper()
		got, err := readContainerCoverageWithin(ctx, root, registryContainer, coverageTestBudget)
		if err == nil || got != (ContainerCoverage{}) {
			t.Fatalf("failed read returned %+v, %v", got, err)
		}
		return err
	}
	t.Run("missing state", func(t *testing.T) { fails(t, t.Context(), filepath.Join(t.TempDir(), "absent")) })
	t.Run("canceled", func(t *testing.T) {
		root, _ := covered(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := fails(t, ctx, root); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
	t.Run("old schema", func(t *testing.T) {
		root, _, _ := oldServingPair(t)
		if err := fails(t, t.Context(), root); !errors.Is(err, ErrMigrationRequired) {
			t.Fatal(err)
		}
	})
	t.Run("newer schema", func(t *testing.T) {
		root, core := covered(t)
		ownershipExec(t, core.DB, `UPDATE schema_metadata SET version=99`)
		if err := fails(t, t.Context(), root); !errors.Is(err, ErrSchemaAhead) {
			t.Fatal(err)
		}
	})
	t.Run("registry missing", func(t *testing.T) {
		root, core := covered(t)
		ownershipExec(t, core.DB, `DROP TABLE logical_container_registrations`)
		fails(t, t.Context(), root)
	})
	t.Run("changed during the read", func(t *testing.T) {
		root, core := covered(t)
		containerCoverageRead = func() {
			ownershipExec(t, core.DB, `UPDATE logical_container_registrations SET availability='missing',version=version+1`)
		}
		t.Cleanup(func() { containerCoverageRead = func() {} })
		if err := fails(t, t.Context(), root); !strings.Contains(err.Error(), "changed during the read") {
			t.Fatal(err)
		}
	})
	t.Run("slow read", func(t *testing.T) {
		root, _ := covered(t)
		containerCoverageRead = func() { time.Sleep(servingIdentityBudget + 50*time.Millisecond) }
		t.Cleanup(func() { containerCoverageRead = func() {} })
		got, err := ReadContainerCoverage(t.Context(), root, registryContainer)
		if !errors.Is(err, context.DeadlineExceeded) || got != (ContainerCoverage{}) {
			t.Fatalf("read beyond the budget: %+v, %v", got, err)
		}
	})
	// Damaged or incomplete evidence is readable, and must not prove coverage.
	for name, statement := range map[string]string{
		"no digest":             `UPDATE logical_container_registrations SET coverage_digest=''`,
		"no observation":        `UPDATE logical_container_registrations SET observed_at=''`,
		"no coverage":           `UPDATE logical_container_registrations SET coverage_version=0`,
		"other lineage":         `UPDATE logical_container_registrations SET coverage_lineage='other'`,
		"zero with a digest":    `UPDATE logical_container_registrations SET coverage_members=0; UPDATE inventory_containers SET member_count=0`,
		"zero without a digest": `UPDATE logical_container_registrations SET coverage_members=0,coverage_digest=''; UPDATE inventory_containers SET member_count=0,members_digest=''`,
		"future coverage":       `UPDATE logical_container_registrations SET coverage_version=9`,
		"future revision":       `UPDATE logical_container_registrations SET availability_revision=1000000`,
		"inventory disagrees":   `UPDATE inventory_containers SET generation='other'`,
		"inventory incomplete":  `UPDATE inventory_containers SET state='admitted'`,
		"coverage of old epoch": `UPDATE logical_container_registrations SET coverage_epoch=coverage_epoch-1`,
	} {
		t.Run(name, func(t *testing.T) {
			root, core := covered(t)
			ownershipExec(t, core.DB, statement)
			wantCoverage(t, root, ContainerUnconfirmed, "", 0)
		})
	}
}

// Another program reads the registry while a round of this one still writes.
func TestContainerCoverageFromAnotherProcess(t *testing.T) {
	const marker = "AGENTDECK_TEST_CONTAINER_ROOT"
	if root := os.Getenv(marker); root != "" {
		got, err := readContainerCoverageWithin(t.Context(), root, registryContainer, coverageTestBudget)
		fmt.Printf("answer state=%d members=%d failure=%q error=%t\n", got.State, got.Members, got.Failure, err != nil)
		return
	}
	root, core, _ := servingTestStores(t)
	ask := func(want string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestContainerCoverageFromAnotherProcess$")
		cmd.Env = append(os.Environ(), marker+"="+root)
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "answer "+want+"\n") {
			t.Fatalf("other process: %v, want %s\n%s", err, want, out)
		}
	}
	covered := fmt.Sprintf(`state=%d members=2 failure="" error=false`, ContainerCovered)
	ask(fmt.Sprintf(`state=%d members=0 failure="" error=false`, ContainerUnregistered))
	newContainerRound(t, core, "r1", "lineage", "g1", 0, "a", "b").commit(t, core)
	if info, err := os.Stat(filepath.Join(root, "agentdeck.sqlite3-wal")); err != nil || info.Size() == 0 {
		t.Fatalf("the round is not in a live WAL: %v", err)
	}
	ask(covered)
	tx, err := core.DB.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE logical_container_registrations SET availability='missing',availability_revision=(SELECT revision FROM serving_generation)`); err != nil {
		t.Fatal(err)
	}
	ask(covered)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	ask(fmt.Sprintf(`state=%d members=2 failure="missing" error=false`, ContainerUnavailable))
	path := filepath.Join(root, "agentdeck.sqlite3")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	ask(`state=0 members=0 failure="" error=true`)
}

func TestMemberCoverageRejectsMixedBounds(t *testing.T) {
	_, core, _ := servingTestStores(t)
	newContainerRound(t, core, "r1", "lineage", "g1", 0, "a").commit(t, core)
	for name, values := range map[string]string{
		"bytes with a token":        `'r1','x','i',1,0,'pending','bytes','t',NULL,NULL,NULL`,
		"bytes in a container":      `'r1','x','i',1,0,'pending','bytes',NULL,NULL,'opencode','opencode'`,
		"logical with an offset":    `'r1','x','i',1,NULL,'pending','logical','t',NULL,'opencode','opencode'`,
		"logical without a token":   `'r1','x','i',NULL,NULL,'pending','logical',NULL,NULL,'opencode','opencode'`,
		"logical without container": `'r1','x','i',NULL,NULL,'pending','logical','t',NULL,NULL,NULL`,
		"logical foreign container": `'r1','x','i',NULL,NULL,'pending','logical','t',NULL,'opencode','other'`,
		"complete without a commit": `'r1','x','i',NULL,NULL,'complete','logical','t',NULL,'opencode','opencode'`,
		"committed another token":   `'r1','x','i',NULL,NULL,'pending','logical','t','u','opencode','opencode'`,
	} {
		if _, err := core.DB.Exec(`INSERT INTO source_domain_checkpoints(inventory_id,source_path,identity,captured_end,committed_end,state,bound_kind,captured_token,committed_token,container_client,container_slot) VALUES(` + values + `)`); err == nil || !strings.Contains(err.Error(), "constraint") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSessionLogicalCursorKeepsItsOwner(t *testing.T) {
	_, core, sessions := servingTestStores(t)
	key, err := sourceid.LogicalKey(sourceid.OpenCode, sourceid.DBSession, "lineage", "a")
	if err != nil {
		t.Fatal(err)
	}
	save := func(s *Store, cursor SessionLogicalCursor) error {
		return inTransaction(t, s, func(tx *sql.Tx) error { return s.SaveSessionLogicalCursor(t.Context(), tx, cursor) })
	}
	cursor := SessionLogicalCursor{Key: key, FormatID: "opencode-v1", Revision: 1, Lineage: "lineage", Generation: "g1", AdapterCursor: "one"}
	if _, found, err := sessions.SessionLogicalCursor(t.Context(), key); err != nil || found {
		t.Fatalf("cursor before a commit: %t, %v", found, err)
	}
	for _, next := range []SessionLogicalCursor{cursor, func() SessionLogicalCursor { c := cursor; c.Generation, c.AdapterCursor = "g2", "two"; return c }()} {
		if err := save(sessions, next); err != nil {
			t.Fatal(err)
		}
		if got, found, err := sessions.SessionLogicalCursor(t.Context(), key); err != nil || !found || got != next {
			t.Fatalf("cursor %+v, want %+v: %v", got, next, err)
		}
	}
	other := cursor
	other.Lineage = "other"
	if err := save(sessions, other); !errors.Is(err, ErrCoverageConflict) {
		t.Fatalf("another lineage took the key: %v", err)
	}
	oversized := cursor
	oversized.AdapterCursor = strings.Repeat("x", 65537)
	if err := save(sessions, oversized); err == nil {
		t.Fatal("stored an oversized cursor")
	}
	if err := save(core, cursor); err == nil {
		t.Fatal("stored a session cursor in the core")
	}
	if got, _, err := sessions.SessionLogicalCursor(t.Context(), key); err != nil || got.AdapterCursor != "two" {
		t.Fatalf("refused writes changed the cursor: %+v, %v", got, err)
	}
	if ownershipCount(t, sessions.DB, `SELECT count(*) FROM session_sources`) != 0 {
		t.Fatal("a logical cursor used a file row")
	}
}

func TestLargeLogicalInventoryIsStagedCompletely(t *testing.T) {
	_, core, _ := servingTestStores(t)
	names := make([]string, 2*inventoryInsertBatch+1)
	for i := range names {
		names[i] = fmt.Sprintf("session-%04d", i)
	}
	round := newContainerRound(t, core, "large", "lineage", "g1", 0, names...)
	round.sources = append(round.sources, InventorySource{Path: "/file", Identity: "i", End: 7})
	if err := round.accept(t, core); err != nil {
		t.Fatal(err)
	}
	if got := ownershipCount(t, core.DB, `SELECT count(*) FROM source_domain_checkpoints WHERE bound_kind='logical'`); got != len(names) {
		t.Fatalf("staged %d logical members, want %d", got, len(names))
	}
	if ownershipCount(t, core.DB, `SELECT source_count FROM inventory_runs WHERE inventory_id='large'`) != len(names)+1 ||
		ownershipCount(t, core.DB, `SELECT count(*) FROM source_domain_checkpoints WHERE bound_kind='bytes' AND captured_end=7`) != 1 {
		t.Fatal("the file member was not staged beside the logical ones")
	}
}

// registryLedger is every row a refused OpenCode admission must leave alone:
// the registration and lineages, the round's inventory, sources and facts.
func registryLedger(t *testing.T, s *Store) string {
	t.Helper()
	var out []string
	for _, table := range []string{"logical_container_registrations", "logical_container_lineages", "inventory_containers", "source_domain_checkpoints",
		"usage_source_files", "usage_events", "opencode_session_state"} {
		rows, err := s.DB.QueryContext(t.Context(), `SELECT * FROM `+table)
		if err != nil {
			t.Fatal(err)
		}
		columns, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for rows.Next() {
			values := make([]any, len(columns))
			pointers := make([]any, len(columns))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				t.Fatal(err)
			}
			lines = append(lines, fmt.Sprintf("%q", values))
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			t.Fatal(err)
		}
		slices.Sort(lines)
		out = append(append(out, table), lines...)
	}
	return strings.Join(out, "\n")
}

// OpenCode's lineage names a slot's accounts. Each refusal leaves the
// registration, the lineage history, the round's inventory and the counted
// usage as they were.
func TestOpenCodeSlotKeepsOneLineage(t *testing.T) {
	registered := func(t *testing.T) (string, *Store) {
		root, core, _ := servingTestStores(t)
		newContainerRound(t, core, "r1", "lineage", "g1", 0, "a").commit(t, core)
		return root, core
	}
	refuse := func(t *testing.T, core *Store, round containerRound, want error, run func(containerRound) error) {
		t.Helper()
		if err := round.accept(t, core); err != nil {
			t.Fatal(err)
		}
		before := registryLedger(t, core)
		if err := run(round); !errors.Is(err, want) {
			t.Fatalf("admission: %v, want %v", err, want)
		}
		if after := registryLedger(t, core); after != before {
			t.Fatalf("a refused admission changed state:\n%s\nwant\n%s", after, before)
		}
	}
	admit := func(t *testing.T, core *Store) func(containerRound) error {
		return func(r containerRound) error { return r.admit(t, core, len(r.marks)) }
	}
	complete := func(t *testing.T, core *Store) func(containerRound) error {
		return func(r containerRound) error { return r.complete(t, core) }
	}
	wantLineage := func(t *testing.T, core *Store, container ingest.Container, lineage string, history int) {
		t.Helper()
		registration, err := core.ReadContainerRegistration(t.Context(), container)
		if err != nil || registration.Lineage != lineage || len(registration.History) != history {
			t.Fatalf("registration %+v, %v; want lineage %q and %d in history", registration, err, lineage, history)
		}
	}

	t.Run("registered then first admission", func(t *testing.T) {
		_, core := registered(t)
		another := newContainerRound(t, core, "r2", "second", "g2", 1, "a")
		another.item.Capture.State = ingest.FirstAdmission
		refuse(t, core, another, ErrContainerEvidence, admit(t, core))
		again := newContainerRound(t, core, "r3", "lineage", "g3", 1, "b")
		again.item.Capture.State = ingest.FirstAdmission
		refuse(t, core, again, ErrContainerEvidence, admit(t, core))
		wantLineage(t, core, registryContainer, "lineage", 1)
	})
	t.Run("new file in the slot keeps its lineage", func(t *testing.T) {
		root, core := registered(t)
		moved := newContainerRound(t, core, "r2", "lineage", "g2", 1, "a", "b")
		moved.item.Capture.ObjectProof = []byte("another file")
		moved.commit(t, core)
		wantLineage(t, core, registryContainer, "lineage", 1)
		wantCoverage(t, root, ContainerCovered, "", 2)
	})
	t.Run("empty replacement", func(t *testing.T) {
		root, core := registered(t)
		// An empty database in a slot with a lineage is no first observation.
		observed := newContainerRound(t, core, "r2", "", "g2", 1)
		refuse(t, core, observed, ErrContainerEvidence, complete(t, core))
		empty := newContainerRound(t, core, "r3", "lineage", "g3", 1)
		empty.commit(t, core)
		if got := wantCoverage(t, root, ContainerCovered, "", 0); got.Lineage != "lineage" {
			t.Fatalf("the empty replacement lost the lineage: %+v", got)
		}
		wantLineage(t, core, registryContainer, "lineage", 1)
	})
	t.Run("another lineage", func(t *testing.T) {
		_, core := registered(t)
		other := ingest.Container{Client: sourceid.OpenCode, Slot: "other"}
		newClientRound(t, core, other, "r2", "foreign", "g2", 0, "x").commit(t, core)
		// A known lineage of another slot books nowhere else, with or without
		// members, and the slot's own lineage stays its only one.
		foreign := newContainerRound(t, core, "r3", "foreign", "g3", 1, "a")
		refuse(t, core, foreign, ErrContainerEvidence, admit(t, core))
		empty := newContainerRound(t, core, "r4", "foreign", "g4", 1)
		refuse(t, core, empty, ErrContainerEvidence, complete(t, core))
		third := newClientRound(t, core, ingest.Container{Client: sourceid.OpenCode, Slot: "third"}, "r5", "lineage", "g5", 0, "a")
		third.item.Capture.State = ingest.KnownLineage
		refuse(t, core, third, ErrContainerEvidence, admit(t, core))
		wantLineage(t, core, registryContainer, "lineage", 2)
		wantLineage(t, core, other, "foreign", 2)
	})
	t.Run("competing first admissions", func(t *testing.T) {
		_, core, _ := servingTestStores(t)
		winner := newContainerRound(t, core, "r1", "winner", "g1", 0, "a")
		loser := newContainerRound(t, core, "r2", "loser", "g1", 0, "a")
		// Both read version 0. The later round takes the coverage head, so the
		// first can no longer commit, and a proposal from the same read fails
		// once another one committed.
		if err := winner.accept(t, core); err != nil {
			t.Fatal(err)
		}
		if err := loser.accept(t, core); err != nil {
			t.Fatal(err)
		}
		if err := winner.admit(t, core, 1); !errors.Is(err, ErrCoverageConflict) {
			t.Fatalf("a superseded round admitted: %v", err)
		}
		if err := loser.admit(t, core, 1); err != nil {
			t.Fatal(err)
		}
		late := newContainerRound(t, core, "r3", "late", "g1", 0, "b")
		refuse(t, core, late, ErrCoverageConflict, admit(t, core))
		staleEmpty := newContainerRound(t, core, "r4", "", "g4", 0)
		refuse(t, core, staleEmpty, ErrCoverageConflict, complete(t, core))
		staleKnown := newContainerRound(t, core, "r5", "loser", "g5", 1, "a")
		newContainerRound(t, core, "winner2", "loser", "g6", 1, "a").commit(t, core)
		refuse(t, core, staleKnown, ErrCoverageConflict, admit(t, core))
		wantLineage(t, core, registryContainer, "loser", 1)
	})
	t.Run("object changes within the round", func(t *testing.T) {
		_, core := registered(t)
		round := newContainerRound(t, core, "r2", "lineage", "g2", 1, "a")
		changed := errors.New("object changed")
		refuse(t, core, round, changed, func(r containerRound) error {
			return inTransaction(t, core, func(tx *sql.Tx) error {
				return core.AdmitContainer(t.Context(), tx, r.id, r.item, &revalidation{err: changed})
			})
		})
		wantLineage(t, core, registryContainer, "lineage", 1)
	})
	t.Run("first admission without an empty observation", func(t *testing.T) {
		root, core, _ := servingTestStores(t)
		newContainerRound(t, core, "r1", "lineage", "g1", 0, "a", "b").commit(t, core)
		wantCoverage(t, root, ContainerCovered, "", 2)
	})
}

// A round takes back that it completed a container, before or after its
// inventory ended. The slot answers as if the round had stopped before: with
// the observation it had when the round captured it, or with none. What was
// registered and counted stays, and the inventory can end in any other way.
func TestWithdrawContainerRestoresTheObservation(t *testing.T) {
	for _, prior := range []string{"", "covered", "missing"} {
		for _, ended := range []string{"", "complete", "partial"} {
			for _, client := range []sourceid.Client{sourceid.OpenCode, sourceid.Claude} {
				t.Run(fmt.Sprintf("%s/%s/%s", prior, ended, client), func(t *testing.T) {
					root, core, sessions := servingTestStores(t)
					container := ingest.Container{Client: client, Slot: registrySlot}
					read := func() ContainerCoverage {
						t.Helper()
						got, err := readContainerCoverageWithin(t.Context(), root, container, coverageTestBudget)
						if err != nil {
							t.Fatal(err)
						}
						return got
					}
					registration := func() ContainerRegistration {
						t.Helper()
						got, err := core.ReadContainerRegistration(t.Context(), container)
						if err != nil {
							t.Fatal(err)
						}
						return got
					}
					if prior != "" {
						newClientRound(t, core, container, "r1", "lineage", "g1", 0, "a").commit(t, core)
					}
					if prior == "missing" {
						if err := core.AcceptInventory(t.Context(), "gone", registryEpoch(t, core), nil, time.Now()); err != nil {
							t.Fatal(err)
						}
						if err := core.InvalidateContainer(t.Context(), "gone", ContainerFailure{Container: container, RegistrationVersion: 1, Kind: ContainerMissing}); err != nil {
							t.Fatal(err)
						}
						if err := core.FinishInventory(t.Context(), "gone", "partial"); err != nil {
							t.Fatal(err)
						}
					}
					before, was := registration(), read()
					for _, db := range []*Store{core, sessions} {
						round := newClientRound(t, db, container, "r2", "lineage", "g2", before.Version, "a", "b")
						at := time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)
						if err := db.AcceptInventoryWithContainers(t.Context(), round.id, registryEpoch(t, db), round.sources, []InventoryContainer{round.item}, at); err != nil {
							t.Fatal(err)
						}
						// Not completed yet: there is nothing to take back.
						if err := db.WithdrawContainer(t.Context(), "r2", container, before); !errors.Is(err, ErrCoverageConflict) {
							t.Fatalf("withdrew an open container: %v", err)
						}
						if err := errors.Join(round.admit(t, db, 2), round.complete(t, db)); err != nil {
							t.Fatal(err)
						}
						if ended != "" {
							if err := db.FinishInventory(t.Context(), "r2", ended); err != nil {
								t.Fatal(err)
							}
						}
					}
					if got := read(); got.State != ContainerCovered || got.Members != 2 || got.ObservedAt == was.ObservedAt {
						t.Fatalf("completed %+v", got)
					}
					revision := ownershipCount(t, core.DB, `SELECT revision FROM serving_generation`)
					for _, refused := range []struct {
						id     string
						before ContainerRegistration
					}{{"r1", before}, {"r2", ContainerRegistration{CommittedRegistration: ingest.CommittedRegistration{Version: before.Version + 1}}}} {
						for _, db := range []*Store{core, sessions} {
							if err := db.WithdrawContainer(t.Context(), refused.id, container, refused.before); !errors.Is(err, ErrCoverageConflict) {
								t.Fatalf("withdrew %s at version %d: %v", refused.id, refused.before.Version, err)
							}
						}
					}
					// The registration is not the one this round committed any more.
					for change, back := range map[string]string{
						`version=version+1`:             `version=version-1`,
						`coverage_version=version-1`:    `coverage_version=version`,
						`coverage_inventory_id='other'`: `coverage_inventory_id='r2'`,
					} {
						ownershipExec(t, core.DB, `UPDATE logical_container_registrations SET `+change)
						if err := core.WithdrawContainer(t.Context(), "r2", container, before); !errors.Is(err, ErrCoverageConflict) {
							t.Fatalf("withdrew after %s: %v", change, err)
						}
						ownershipExec(t, core.DB, `UPDATE logical_container_registrations SET `+back)
					}
					for _, db := range []*Store{core, sessions} {
						if err := db.WithdrawContainer(t.Context(), "r2", container, before); err != nil {
							t.Fatal(err)
						}
						if coverage, err := db.ReadSourceCoverage(t.Context()); err != nil || coverage.State == "complete" || coverage.InventoryID != "r2" {
							t.Fatalf("inventory %+v, %v", coverage, err)
						}
						if err := db.FinishInventory(t.Context(), "r2", "complete"); !errors.Is(err, ErrCoverageIncomplete) {
							t.Fatalf("finished without its container: %v", err)
						}
						if err := db.FinishInventory(t.Context(), "r2", "partial"); err != nil {
							t.Fatal(err)
						}
					}
					want := was
					want.Version, want.Lineage = before.Version+1, "lineage"
					if prior == "" {
						want = ContainerCoverage{State: ContainerUnconfirmed, Lineage: "lineage", Version: 1, Epoch: registryEpoch(t, core)}
					}
					if got := read(); got != want {
						t.Fatalf("withdrawn to %+v, want %+v", got, want)
					}
					if again := registration(); again.Version != before.Version+1 || len(again.History) != 1 || ownershipCount(t, core.DB, `SELECT revision FROM serving_generation`) <= revision {
						t.Fatalf("registration %+v", again)
					}
					if err := core.WithdrawContainer(t.Context(), "r2", container, before); !errors.Is(err, ErrCoverageConflict) {
						t.Fatalf("withdrew twice: %v", err)
					}
					// The next round completes the slot again.
					next := newClientRound(t, core, container, "r3", "lineage", "g3", before.Version+1, "a")
					next.commit(t, core)
					if got := read(); got.State != ContainerCovered || got.Members != 1 {
						t.Fatalf("next round %+v", got)
					}
					// A slot that a later round holds is not the earlier one's.
					if err := core.WithdrawContainer(t.Context(), "r2", container, before); !errors.Is(err, ErrCoverageConflict) {
						t.Fatalf("withdrew a later round's container: %v", err)
					}
				})
			}
		}
	}
}

func TestRegisteredEvidenceRespectsStartupBudget(t *testing.T) {
	root, _, _ := servingTestStores(t)
	reader, err := OpenServingGenerationReader(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	// Occupy the identity pool's only connection, without changing its settings.
	conn, err := reader.core.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, limit := range []time.Duration{650 * time.Millisecond, 40 * time.Millisecond} {
		ctx, cancel := context.WithTimeout(t.Context(), limit)
		start := time.Now()
		got, err := ReadRegisteredCoverage(ctx, root)
		elapsed := time.Since(start)
		callerErr := ctx.Err()
		cancel()
		t.Logf("caller=%v elapsed=%v err=%v", limit, elapsed, err)
		if !errors.Is(err, context.DeadlineExceeded) || got.Epoch != 0 || got.Revision != 0 || got.Slots != nil ||
			(limit > servingIdentityBudget && (callerErr != nil || elapsed >= 500*time.Millisecond)) ||
			(limit < servingIdentityBudget && (callerErr == nil || elapsed >= servingIdentityBudget)) {
			t.Fatalf("waiting for identity connection: %+v, %v after %v", got, err, elapsed)
		}
	}
}

func TestRegisteredCoverageExclusiveWAL(t *testing.T) {
	root, core, _ := servingTestStores(t)
	newContainerRound(t, core, "r1", "lineage", "g1", 0, "a").commit(t, core)
	if err := CloseReadPools(); err != nil {
		t.Fatal(err)
	}
	if err := core.Close(); err != nil {
		t.Fatal(err)
	}
	blocker, err := sql.Open("sqlite", filepath.Join(root, "agentdeck.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	conn, err := blocker.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var mode string
	if err := conn.QueryRowContext(t.Context(), "PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal=%q err=%v", mode, err)
	}
	for _, statement := range []string{"PRAGMA locking_mode=EXCLUSIVE", "BEGIN EXCLUSIVE", "UPDATE serving_generation SET revision=revision WHERE singleton=1"} {
		if _, err := conn.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	// No ordinary OpenReadOnly here: it would hit the lock before the probe.
	start := time.Now()
	got, err := ReadRegisteredCoverage(t.Context(), root)
	elapsed := time.Since(start)
	t.Logf("exclusive WAL elapsed=%v err=%v", elapsed, err)
	if elapsed >= 200*time.Millisecond || err == nil || !strings.Contains(err.Error(), "SQLITE_BUSY") ||
		got.Epoch != 0 || got.Revision != 0 || got.Slots != nil {
		t.Fatalf("exclusive WAL coverage: %+v, %v after %v", got, err, elapsed)
	}
}
