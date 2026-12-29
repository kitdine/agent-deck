package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

const containerFormat = "opencode-db-fixture"

var containerSlot = ingest.Container{Client: sourceid.OpenCode, Slot: "fixture"}

// containerFixture commits rounds of one OpenCode slot through the write
// entries that a scan uses. Every session holds one record of last year.
type containerFixture struct {
	t        *testing.T
	service  Service
	core     *store.Store
	sessions *store.Store
	rounds   int
}

type provenContainer struct{ ingest.LogicalSnapshot }

func (provenContainer) RevalidateContainer(context.Context, ingest.ContainerCapture, ingest.DomainManifest) error {
	return nil
}

func containerRegistry() *ingest.Registry {
	return ingest.MustRegistry(append(ingest.DefaultRegistry().Formats(), ingest.Format{ID: containerFormat, Client: sourceid.OpenCode, Kind: sourceid.DBSession, FullOnChange: true,
		Domains: []ingest.Domain{ingest.DomainUsage}, Revisions: map[ingest.Domain]ingest.Revision{ingest.DomainUsage: {Current: 1, CompatibleSince: 1}},
		UsageFamily: func(ingest.FactIdentity) ingest.RecordFamily {
			return ingest.RecordFamily{Name: "fixture-record", Stability: ingest.StableKey}
		}})...)
}

func (f *containerFixture) accept(at time.Time, members []string) (string, usage.LogicalHistoryRound, map[string]ingest.LogicalMark) {
	f.t.Helper()
	ctx := f.t.Context()
	registration, err := f.core.ReadContainerRegistration(ctx, containerSlot)
	if err != nil {
		f.t.Fatal(err)
	}
	f.rounds++
	id := fmt.Sprintf("round-%d-%d", os.Getpid(), f.rounds)
	state, lineage := ingest.FirstAdmission, "lineage"
	if registration.Lineage == lineage {
		state = ingest.KnownLineage
	} else if len(members) == 0 {
		state, lineage = ingest.ObservedEmpty, ""
	}
	marks := map[string]ingest.LogicalMark{}
	var sources []store.InventorySource
	for _, name := range members {
		key, err := sourceid.LogicalKey(sourceid.OpenCode, sourceid.DBSession, lineage, name)
		if err != nil {
			f.t.Fatal(err)
		}
		marks[name] = ingest.LogicalMark{Key: key, Domain: ingest.DomainUsage, Lineage: lineage, Generation: id, CapturedToken: name}
		sources = append(sources, store.InventorySource{Path: key.Stored, Identity: lineage, Token: name, Client: sourceid.OpenCode, Container: containerSlot.Slot})
	}
	container := store.InventoryContainer{Manifest: ingest.NewDomainManifest(ingest.DomainUsage, slices.Collect(maps.Values(marks))),
		Capture: ingest.ContainerCapture{Client: sourceid.OpenCode, ContainerKey: containerSlot.Slot, FormatID: containerFormat, FormatRevision: 1, Generation: id,
			ProjectionDigest: "projection", State: state, Lineage: lineage, RegistrationVersion: registration.Version, ObjectProof: []byte("object"), AdapterProof: []byte("adapter")}}
	generation, err := f.core.DerivedSnapshotGeneration(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.core.AcceptInventoryWithContainers(ctx, id, generation.Epoch, sources, []store.InventoryContainer{container}, at); err != nil {
		f.t.Fatal(err)
	}
	epoch, err := f.sessions.SessionIndexEpoch(ctx)
	if err == nil {
		err = f.sessions.AcceptInventoryWithContainers(ctx, id, epoch, nil, nil, at)
	}
	if err == nil {
		err = f.sessions.FinishInventory(ctx, id, "complete")
	}
	var progress usage.LogicalHistoryProgress
	if err == nil {
		progress, err = usage.NewLogicalUsage(f.core, containerRegistry()).HistoryProgress(ctx, containerSlot)
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return id, usage.LogicalHistoryRound{LogicalRound: usage.LogicalRound{InventoryID: id, Container: container, Snapshot: provenContainer{}},
		Sweep: store.HistorySweep{ID: "sweep-" + id, Prior: progress.Sweep, Object: []byte("object")}}, marks
}

// page commits the first record of a session, or the whole session.
func (f *containerFixture) page(round usage.LogicalHistoryRound, mark ingest.LogicalMark, done bool) {
	f.t.Helper()
	name := mark.CapturedToken
	at := f.service.Now().AddDate(-1, 0, 0)
	page := usage.LogicalHistoryPage{Mark: mark, FormatID: containerFormat, FormatRevision: 1, Session: name, ResumeDigest: "resume", Upper: "2", Through: "1", FirstHead: name}
	if done {
		page.Through, page.Done, page.VerifiedToken, page.LastHead = "2", true, mark.CapturedToken, name
	}
	page.Records = []usage.LogicalHistoryRecord{{LogicalRecord: usage.LogicalRecord{Key: "opencode:" + name, NativeID: name, EventID: name, Model: "fixture-model", At: at, Tokens: map[string]int64{"input_tokens": 7}},
		Source: usage.LogicalSourceRevision{UpdatedAt: at, Digest: "digest"}}}
	if _, err := usage.NewLogicalUsage(f.core, containerRegistry()).CommitHistoryPage(f.t.Context(), round, page); err != nil {
		f.t.Fatal(err)
	}
}

// complete reads the whole slot in one round.
func (f *containerFixture) complete(at time.Time, members ...string) {
	f.t.Helper()
	id, round, marks := f.accept(at, members)
	for _, name := range members {
		f.page(round, marks[name], true)
	}
	if held, err := usage.NewLogicalUsage(f.core, containerRegistry()).FinishHistorySweep(f.t.Context(), round.LogicalRound); err != nil || held {
		f.t.Fatalf("finish held=%t: %v", held, err)
	}
	if err := f.core.FinishInventory(f.t.Context(), id, "complete"); err != nil {
		f.t.Fatal(err)
	}
}

// withoutSlot completes a round that found no database.
func (f *containerFixture) withoutSlot(at time.Time) {
	f.t.Helper()
	ctx := f.t.Context()
	generation, err := f.core.DerivedSnapshotGeneration(ctx)
	if err == nil {
		err = f.core.AcceptInventoryWithContainers(ctx, "no-slot", generation.Epoch, nil, nil, at)
	}
	var epoch int64
	if err == nil {
		epoch, err = f.sessions.SessionIndexEpoch(ctx)
	}
	if err == nil {
		err = f.sessions.AcceptInventoryWithContainers(ctx, "no-slot", epoch, nil, nil, at)
	}
	if err = errors.Join(err, f.core.FinishInventory(ctx, "no-slot", "complete"), f.sessions.FinishInventory(ctx, "no-slot", "complete")); err != nil {
		f.t.Fatal(err)
	}
}

func (f *containerFixture) publish() ServingSnapshot {
	f.t.Helper()
	snapshot, err := f.service.PublishServingSnapshot(f.t.Context(), Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}, false)
	if err != nil {
		f.t.Fatal(err)
	}
	return snapshot
}

func (f *containerFixture) counted() (total int64) {
	f.t.Helper()
	if err := f.core.DB.QueryRow(`SELECT coalesce(sum(input_tokens),0) FROM usage_events WHERE client='opencode'`).Scan(&total); err != nil {
		f.t.Fatal(err)
	}
	return total
}

// coldRead is what a process that never scanned answers.
type coldRead struct {
	Slot        store.OpenCodeHistory
	Generation  store.ServingGeneration
	Publication string
	// Any different publication ID would indicate an unintended fallback.
	Fallback  bool
	State     string
	Freshness string
	Available bool
	Warnings  []string
	Through   string
}

// publishedID is what the published file says, whether or not a reader can
// verify it now.
func publishedID(t *testing.T, service Service) string {
	t.Helper()
	contents, err := os.ReadFile(filepath.Join(service.StateRoot, servingFilename))
	var document servingDocument
	var snapshot ServingSnapshot
	if err = errors.Join(err, json.Unmarshal(contents, &document)); err == nil {
		err = json.Unmarshal(document.Body, &snapshot)
	}
	if err != nil {
		t.Fatal(err)
	}
	return snapshot.Header.PublicationID
}

const containerHelperEnv = "AGENTDECK_CONTAINER_HELPER"

// TestServingContainerHelper is another process on the same state root. It
// reads, or runs a round that ends before its publication.
func TestServingContainerHelper(t *testing.T) {
	step, home, ok := strings.Cut(os.Getenv(containerHelperEnv), "|")
	if !ok {
		return
	}
	f := openContainerFixture(t, home)
	at := f.service.Now().Add(time.Minute)
	switch step {
	case "read", "read-file":
		// Isolate the file/slot semantics from parsing the embedded price list
		// under race instrumentation. Never retry a read or fall back to bootstrap.
		if _, err := usage.CompiledPricingVersion(); err != nil {
			t.Fatal(err)
		}
		snapshot, err := f.service.ReadServingSnapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if snapshot.Header.UsageCoverage.State == "unknown" {
			checkUnknownCoverage(t, snapshot)
		}
		slot, err := store.ReadOpenCodeHistory(t.Context(), f.service.StateRoot, containerSlot)
		if err != nil {
			t.Fatal(err)
		}
		if coverage, err := store.ReadContainerCoverage(t.Context(), f.service.StateRoot, containerSlot); err != nil || coverage != slot.ContainerCoverage {
			t.Fatalf("coverage %+v differs from %+v: %v", coverage, slot.ContainerCoverage, err)
		}
		generation, err := store.ReadServingGeneration(t.Context(), f.service.StateRoot)
		if err != nil {
			t.Fatal(err)
		}
		out, err := json.Marshal(coldRead{slot, generation, snapshot.Header.PublicationID, snapshot.Header.PublicationID != publishedID(t, f.service), snapshot.Header.UsageCoverage.State, snapshot.Header.Freshness,
			snapshot.Payload.Data.Usage.Available, snapshot.Payload.Warnings, snapshot.Header.DataObservedThrough})
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("\ncold=%s\n", out)
	case "publish-proven-empty":
		f.complete(f.service.Now().Add(-time.Hour))
		f.publish()
		os.Exit(3)
	case "page":
		_, round, marks := f.accept(at, []string{"new"})
		f.page(round, marks["new"], false)
		os.Exit(3)
	default:
		id, round, _ := f.accept(at, nil)
		if err := f.core.InvalidateContainer(t.Context(), id, store.ContainerFailure{Container: containerSlot, RegistrationVersion: round.Container.Capture.RegistrationVersion, Kind: store.ContainerFailureKind(step)}); err != nil {
			t.Fatal(err)
		}
		os.Exit(3)
	}
}

func openContainerFixture(t *testing.T, home string) *containerFixture {
	t.Helper()
	root := filepath.Join(home, ".agentdeck")
	core, err := store.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { core.Close() })
	sessions, err := store.OpenSessions(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sessions.Close() })
	now := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	return &containerFixture{t: t, core: core, sessions: sessions, service: Service{StateRoot: root, Home: home, Now: func() time.Time { return now }, Location: time.UTC}}
}

func (f *containerFixture) process(step string) *coldRead {
	f.t.Helper()
	command := exec.Command(os.Args[0], "-test.run=^TestServingContainerHelper$")
	command.Env = append(os.Environ(), containerHelperEnv+"="+step+"|"+f.service.Home)
	out, err := command.Output()
	if step != "read" && step != "read-file" {
		if command.ProcessState.ExitCode() != 3 {
			f.t.Fatalf("%s: %v\n%s", step, err, out)
		}
		return nil
	}
	if err != nil {
		f.t.Fatalf("%s: %v\n%s", step, err, out)
	}
	_, line, _ := strings.Cut(string(out), "\ncold=")
	line, _, _ = strings.Cut(line, "\n")
	var read coldRead
	if err := json.Unmarshal([]byte(line), &read); err != nil {
		f.t.Fatalf("%v in %s", err, out)
	}
	return &read
}

// A process that published a proven zero is gone, and so is the one that then
// committed that the database is missing or unreadable, before it published.
// A new process still sees the failure, at one generation with its coverage,
// and does not read the old file as a zero of now. Nothing but the slot itself
// ends the failure.
func TestServingColdReadAfterAFailedObservation(t *testing.T) {
	for _, kind := range []store.ContainerFailureKind{store.ContainerMissing, store.ContainerUnreadable} {
		for _, members := range [][]string{nil, {"a"}} {
			t.Run(fmt.Sprintf("%s/%d", kind, len(members)), func(t *testing.T) {
				f := openContainerFixture(t, t.TempDir())
				at := f.service.Now().Add(-time.Hour)
				f.complete(at, members...)
				published := f.publish()
				if published.Header.UsageCoverage.State != "complete" || !published.Payload.Data.Usage.Available {
					t.Fatalf("no zero was published: %+v", published.Header)
				}
				before := f.process("read")
				if before.Slot.State != store.ContainerCovered || before.Slot.History != store.OpenCodeHistoryComplete || before.State != "complete" || !before.Available || before.Freshness != "current" {
					t.Fatalf("before the failure: %+v", before)
				}
				file := filepath.Join(f.service.StateRoot, servingFilename)
				contents, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				counted := f.counted()
				f.process(string(kind))
				failed := f.process("read")
				if failed.Slot.State != store.ContainerUnavailable || failed.Slot.Failure != kind || failed.Slot.Epoch != failed.Generation.CoreEpoch ||
					failed.Slot.Revision <= published.Header.Generation.UsageRevision || failed.Slot.Revision > failed.Generation.UsageRevision ||
					failed.Slot.ObservedAt != before.Slot.ObservedAt || failed.Slot.HistoryObservedAt != before.Slot.HistoryObservedAt {
					t.Fatalf("slot %+v at %+v, was %+v", failed.Slot, failed.Generation, before.Slot)
				}
				if failed.Publication != published.Header.PublicationID || failed.Fallback || failed.State != "partial" || failed.Available || failed.Freshness != "stale" ||
					failed.Through != published.Header.DataObservedThrough || !slices.Contains(failed.Warnings, "source_coverage_partial") {
					t.Fatalf("cold read %+v", failed)
				}
				if now, err := os.ReadFile(file); err != nil || string(now) != string(contents) || f.counted() != counted || counted != int64(7*len(members)) {
					t.Fatalf("the published file or the counted history changed: %v, %d of %d", err, f.counted(), counted)
				}

				// Another client's usage and any other revision change nothing here.
				seedServingUsage(t, f.service, f.core)
				if _, err := f.core.DB.Exec(`UPDATE serving_generation SET revision=revision+1`); err != nil {
					t.Fatal(err)
				}
				if still := f.process("read"); still.Slot != failed.Slot || still.State != "partial" || still.Generation == failed.Generation {
					t.Fatalf("slot %+v, was %+v; read %+v", still.Slot, failed.Slot, still)
				}

				// Only a new observation of the slot proves it again.
				f.complete(at.Add(2*time.Hour), members...)
				proven := f.process("read")
				if proven.Slot.State != store.ContainerCovered || proven.Slot.ObservedAt <= before.Slot.ObservedAt || proven.State != "complete" || f.counted() != counted {
					t.Fatalf("after a new observation: %+v", proven)
				}
				if snapshot := f.publish(); snapshot.Header.UsageCoverage.State != "complete" || snapshot.Header.DataObservedThrough <= published.Header.DataObservedThrough {
					t.Fatalf("published %+v", snapshot.Header)
				}
			})
		}
	}
}

func checkUnknownCoverage(t *testing.T, snapshot ServingSnapshot) {
	t.Helper()
	h, p := snapshot.Header, snapshot.Payload
	if h.UsageCoverage.State != "unknown" || h.Freshness != "stale" || h.DataObservedThrough != "" ||
		!p.Partial || p.Data.Usage.Available || !slices.Contains(p.Warnings, "source_coverage_unknown") ||
		slices.Contains(p.Warnings, "source_update_pending") != (h.SessionCoverage.State == "update_pending") ||
		slices.Contains(p.Warnings, "source_coverage_partial") != (h.SessionCoverage.State == "partial") {
		t.Fatalf("unsafe unknown coverage: %+v warnings=%v available=%t", h, p.Warnings, p.Data.Usage.Available)
	}
}

// Evidence that is not there, contradicts itself or cannot be read says
// nothing: neither that the slot is new nor that it is empty.
func TestServingColdReadWithoutEvidence(t *testing.T) {
	for name, damage := range map[string]string{
		"contradiction": `UPDATE logical_container_registrations SET coverage_digest='other'`,
		"no evidence":   `UPDATE logical_container_registrations SET coverage_inventory_id='',coverage_version=0`,
		"other epoch":   `UPDATE logical_container_registrations SET epoch=epoch+1`,
		"query failure": `ALTER TABLE logical_container_registrations RENAME COLUMN availability TO lost`,
	} {
		t.Run(name, func(t *testing.T) {
			f := openContainerFixture(t, t.TempDir())
			f.complete(f.service.Now().Add(-time.Hour))
			published := f.publish()
			for _, statement := range []string{damage, `UPDATE serving_generation SET revision=revision+1`} {
				if _, err := f.core.DB.Exec(statement); err != nil {
					t.Fatal(err)
				}
			}
			coverage, err := store.ReadContainerCoverage(t.Context(), f.service.StateRoot, containerSlot)
			if (err != nil) != (name == "query failure") || coverage.State != store.ContainerUnconfirmed {
				t.Fatalf("coverage %+v err %v", coverage, err)
			}
			snapshot, err := f.service.ReadServingSnapshot(t.Context())
			if err != nil || snapshot.Header.PublicationID != published.Header.PublicationID {
				t.Fatalf("read %+v err %v", snapshot.Header, err)
			}
			checkUnknownCoverage(t, snapshot)
		})
	}
}

// The first page of an import, or of the scan after a failure, is committed
// and its process is gone. The coverage state is what it was. A new process
// reads that a part of the history is counted, and that what is current still
// waits. A later failure ends that explanation.
func TestServingColdReadDuringAnImport(t *testing.T) {
	for _, kind := range []store.ContainerFailureKind{store.ContainerMissing, store.ContainerUnreadable} {
		for _, recovery := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/recovery=%t", kind, recovery), func(t *testing.T) {
				f := openContainerFixture(t, t.TempDir())
				state := store.ContainerUnconfirmed
				if recovery {
					f.complete(f.service.Now().Add(-time.Hour))
					f.publish()
					f.process(string(kind))
					state = store.ContainerUnavailable
				} else {
					f.withoutSlot(f.service.Now().Add(-time.Hour))
					if published := f.publish(); published.Header.UsageCoverage.State != "complete" || !published.Payload.Data.Usage.Available {
						t.Fatalf("no zero was published: %+v", published.Header)
					}
				}
				f.process("page")
				read := f.process("read")
				if read.Slot.State != state || read.Slot.History != store.OpenCodeHistoryPartial || read.State != "partial" || read.Available || f.counted() != 7 {
					t.Fatalf("cold read %+v, counted %d", read, f.counted())
				}
				tx, err := f.core.DB.BeginTx(t.Context(), nil)
				if err != nil {
					t.Fatal(err)
				}
				view, err := usage.ReadLogicalCurrent(t.Context(), tx, containerSlot)
				if err = errors.Join(err, tx.Rollback()); err != nil || len(view.Sessions) != 1 || view.Sessions[0].Status != usage.LogicalCurrentPending {
					t.Fatalf("current %+v err %v", view, err)
				}
				f.process(string(kind))
				failed := f.process("read")
				if failed.Slot.State != store.ContainerUnavailable || failed.Slot.History != store.OpenCodeHistoryUnproven || failed.State != "partial" || failed.Available || f.counted() != 7 {
					t.Fatalf("after the failure %+v", failed)
				}
			})
		}
	}
}

// Evidence is asked for after everything was read, and only a failure that is
// not the caller's own cancellation turns the publication partial.
func TestPublishObservedSnapshotAsksForEvidence(t *testing.T) {
	f := openContainerFixture(t, t.TempDir())
	f.complete(f.service.Now().Add(-time.Hour))
	request := Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}
	ctx, cancel := context.WithCancel(t.Context())
	if _, err := f.service.PublishObservedSnapshot(ctx, request, false, func(context.Context) error { cancel(); return errors.New("stopped") }); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled publication: %v", err)
	}
	if _, err := f.service.ReadServingSnapshot(t.Context()); err == nil {
		t.Fatal("a cancelled publication was written")
	}
	for _, evidence := range []error{errors.New("replaced"), nil} {
		if _, err := f.service.PublishObservedSnapshot(t.Context(), request, false, func(context.Context) error { return evidence }); err != nil {
			t.Fatal(err)
		}
		snapshot, err := f.service.ReadServingSnapshot(t.Context())
		if want := map[bool]string{true: "complete", false: "partial"}[evidence == nil]; err != nil || snapshot.Header.UsageCoverage.State != want || snapshot.Payload.Data.Usage.Available != (evidence == nil) {
			t.Fatalf("published %+v err %v", snapshot.Header, err)
		}
	}
}

// A process that published a proven zero is gone, and so is the one that then
// read a first page of a new database. The four states prove nothing about the
// slot any more, and the page still says what is known.
func TestServingColdReadAfterAProvenZero(t *testing.T) {
	f := openContainerFixture(t, t.TempDir())
	f.process("publish-proven-empty")
	if before := f.process("read"); before.State != "complete" || !before.Available {
		t.Fatalf("no zero was published: %+v", before)
	}
	f.process("page")
	read := f.process("read")
	if read.Slot.State != store.ContainerUnconfirmed || read.Slot.History != store.OpenCodeHistoryPartial || read.State != "partial" || read.Available || read.Freshness != "stale" || f.counted() != 7 {
		t.Fatalf("cold read %+v, counted %d", read, f.counted())
	}
	// The page explains nothing if the proof before it is not one.
	const reclaimed = `UPDATE logical_container_registrations SET coverage_inventory_id='reclaimed'`
	for name, statement := range map[string]string{
		"reclaimed":    reclaimed, // which is no contradiction
		"digest":       reclaimed + `,coverage_digest='other'`,
		"members":      reclaimed + `,coverage_members=1`,
		"lineage":      reclaimed + `,coverage_lineage='other'`,
		"epoch":        reclaimed + `,coverage_epoch=coverage_epoch+1`,
		"no version":   reclaimed + `,coverage_version=0`,
		"this version": reclaimed + `,coverage_version=version`,
		"no inventory": `UPDATE logical_container_registrations SET coverage_inventory_id=''`,
		"generation":   reclaimed + `,coverage_generation=''`,
		"observation":  reclaimed + `,observed_at=''`,
		"inventory":    `UPDATE inventory_containers SET state='admitted' WHERE inventory_id=(SELECT coverage_inventory_id FROM logical_container_registrations)`,
	} {
		tx, err := f.core.DB.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if result, err := tx.Exec(statement); err != nil {
			t.Fatal(err)
		} else if changed, err := result.RowsAffected(); err != nil || changed != 1 {
			t.Fatalf("%s changed %d rows: %v", name, changed, err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		slot, err := store.ReadRegisteredCoverage(t.Context(), f.service.StateRoot)
		history := store.OpenCodeHistoryUnproven
		if name == "reclaimed" {
			history = store.OpenCodeHistoryPartial
		}
		if err != nil || len(slot.Slots) != 1 || slot.Slots[0].State != store.ContainerUnconfirmed || slot.Slots[0].History != history {
			t.Fatalf("%s: %+v err %v", name, slot, err)
		}
		// Back to the page after the proven zero.
		g := openContainerFixture(t, t.TempDir())
		g.process("publish-proven-empty")
		g.process("page")
		f = g
	}
}

// The published file cannot be verified: it is damaged, gone or not private.
// What is built instead says about every slot what is committed, and keeps the
// time of the last observation. It is served, never written.
func TestServingBootstrapKeepsTheSlotsEvidence(t *testing.T) {
	for name, lose := range map[string]func(path string) error{
		"damaged":     func(path string) error { return os.WriteFile(path, []byte("{}"), 0o600) },
		"gone":        os.Remove,
		"not private": func(path string) error { return os.Chmod(path, 0o644) },
	} {
		for _, tc := range []struct {
			name, step, damage, state string
			observed                  bool
		}{
			{"covered", "", "", "complete", true},
			{"missing", string(store.ContainerMissing), "", "partial", true},
			{"unreadable", string(store.ContainerUnreadable), "", "partial", true},
			{"unproven", string(store.ContainerUnproven), "", "unknown", false},
			{"importing", "page", "", "partial", true},
			{"contradiction", "", `UPDATE logical_container_registrations SET coverage_digest='other'`, "unknown", false},
			{"other epoch", "", `UPDATE logical_container_registrations SET epoch=epoch+1`, "unknown", false},
		} {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				f := openContainerFixture(t, t.TempDir())
				f.complete(f.service.Now().Add(-time.Hour))
				published := f.publish()
				if tc.step != "" {
					f.process(tc.step)
				}
				if tc.damage != "" {
					if _, err := f.core.DB.Exec(tc.damage); err != nil {
						t.Fatal(err)
					}
				}
				path := filepath.Join(f.service.StateRoot, servingFilename)
				if err := lose(path); err != nil {
					t.Fatal(err)
				}
				before, _ := os.ReadFile(path)
				snapshot, err := f.service.ReadOrBootstrapServingSnapshot(t.Context(), Request{WireVersion: 1, RecentLimit: DefaultRecentLimit})
				if err != nil {
					t.Fatal(err)
				}
				header, complete := snapshot.Header, tc.state == "complete"
				freshness, through := map[bool]string{true: "current", false: "stale"}[complete], ""
				if tc.observed {
					through = published.Header.DataObservedThrough
				}
				if header.PublicationID == published.Header.PublicationID || header.UsageCoverage.State != tc.state || header.Freshness != freshness || header.DataObservedThrough != through {
					t.Fatalf("header %+v, published %+v", header, published.Header)
				}
				if warned := slices.Contains(snapshot.Payload.Warnings, "source_coverage_"+tc.state); warned == complete || snapshot.Payload.Data.Usage.Available != complete ||
					slices.Contains(snapshot.Payload.Warnings, "source_update_pending") != (header.SessionCoverage.State == "update_pending") {
					t.Fatalf("warnings %v, usage available %t", snapshot.Payload.Warnings, snapshot.Payload.Data.Usage.Available)
				}
				if after, _ := os.ReadFile(path); string(after) != string(before) {
					t.Fatal("the fallback was written")
				}
			})
		}
	}
}

// A reader that has to wait for each slot still answers for all of them: they
// are read together, within the caller's own time.
func TestContainerEvidenceCoversEverySlot(t *testing.T) {
	f := openContainerFixture(t, t.TempDir())
	generation := func() store.ServingGeneration {
		g, err := store.ReadServingGeneration(t.Context(), f.service.StateRoot)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	if got := readContainerEvidence(t.Context(), f.service.StateRoot, generation()); got != (containerEvidence{state: "complete"}) {
		t.Fatalf("without a slot: %+v", got)
	}
	f.complete(f.service.Now().Add(-time.Hour))
	observed := f.service.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	columns := `version,inventory_id,epoch,format_id,format_revision,lineage,generation,object_proof,adapter_proof,availability,availability_revision,coverage_version,coverage_inventory_id,coverage_epoch,coverage_lineage,coverage_generation,coverage_members,coverage_digest`
	for _, slot := range []string{"later", "earlier"} {
		at := map[string]string{"later": "2026-10-09T00:00:00Z", "earlier": "2026-10-01T00:00:00Z"}[slot]
		// The copies name an inventory that is reclaimed, so nothing contradicts them.
		if _, err := f.core.DB.Exec(`INSERT INTO logical_container_registrations(client,container_slot,observed_at,`+columns+`) SELECT client,?,?,`+
			strings.Replace(columns, "coverage_inventory_id", "'reclaimed'", 1)+` FROM logical_container_registrations WHERE container_slot=?`, slot, at, containerSlot.Slot); err != nil {
			t.Fatal(err)
		}
	}
	if got := readContainerEvidence(t.Context(), f.service.StateRoot, generation()); got != (containerEvidence{state: "complete"}) {
		t.Fatalf("covered slots: %+v, observed at %s", got, observed)
	}
	other := generation()
	other.UsageRevision++
	if got := readContainerEvidence(t.Context(), f.service.StateRoot, other); got.state != "unknown" {
		t.Fatalf("slots of another revision: %+v", got)
	}
	other = generation()
	other.CoreEpoch++
	if got := readContainerEvidence(t.Context(), f.service.StateRoot, other); got != (containerEvidence{state: "unknown"}) {
		t.Fatalf("slots of another epoch: %+v", got)
	}
	for _, step := range []struct{ slot, state, observed string }{{"later", "partial", "2026-10-09T00:00:00Z"}, {"earlier", "partial", "2026-10-01T00:00:00Z"}} {
		if _, err := f.core.DB.Exec(`UPDATE logical_container_registrations SET availability='missing' WHERE container_slot=?`, step.slot); err != nil {
			t.Fatal(err)
		}
		if got := readContainerEvidence(t.Context(), f.service.StateRoot, generation()); got != (containerEvidence{step.state, step.observed}) {
			t.Fatalf("%s is missing: %+v", step.slot, got)
		}
	}
}

func TestServingColdKeepsFailureAfterAnEarlyPendingPublication(t *testing.T) {
	f := openContainerFixture(t, t.TempDir())
	prior := f.service.Now().Add(-time.Hour)
	f.complete(prior, "a")
	later := prior.Add(500 * time.Millisecond)
	f.accept(later, []string{"a"})
	early := f.publish()
	if early.Header.UsageCoverage.State != "update_pending" || early.Header.DataObservedThrough != later.Format(time.RFC3339Nano) ||
		early.Header.SessionCoverage.State != "complete" || !slices.Contains(early.Payload.Warnings, "source_update_pending") {
		t.Fatalf("expected a persisted early publication: %+v", early.Header)
	}
	f.process(string(store.ContainerUnreadable))
	got := f.process("read-file")
	if got.Slot.State != store.ContainerUnavailable || got.Slot.ObservedAt != prior.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("committed slot failure not seen: %+v", got)
	}
	if f.counted() != 7 || publishedID(t, f.service) != early.Header.PublicationID || got.Fallback ||
		got.Slot.Revision <= early.Header.Generation.UsageRevision || got.Slot.Epoch != got.Generation.CoreEpoch ||
		slices.Contains(got.Warnings, "source_update_pending") && early.Header.SessionCoverage.State != "update_pending" ||
		got.State != "partial" || got.Freshness != "stale" || got.Through != got.Slot.ObservedAt ||
		!slices.Contains(got.Warnings, "source_coverage_partial") {
		t.Fatalf("early publication predates the slot failure: %+v", got)
	}
}

func TestRegisteredEvidenceSharesIdentityDeadline(t *testing.T) {
	f := openContainerFixture(t, t.TempDir())
	f.complete(f.service.Now().Add(-time.Hour))
	reader, err := store.OpenServingGenerationReader(t.Context(), f.service.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	generation, err := reader.Read()
	if err != nil {
		t.Fatal(err)
	}
	coverage, err := reader.ReadRegisteredCoverage()
	if got := summarizeContainers(generation, coverage, err); got.state != "complete" {
		t.Fatalf("before deadline: %+v %v", got, err)
	}
	time.Sleep(210 * time.Millisecond)
	coverage, err = reader.ReadRegisteredCoverage()
	if got := summarizeContainers(generation, coverage, err); got.state != "unknown" || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("after deadline: %+v %v", got, err)
	}
}

func TestServingUnknownPublicationSurvivesPartialPage(t *testing.T) {
	for _, session := range []string{"complete", "unknown"} {
		t.Run(session, func(t *testing.T) {
			f := openContainerFixture(t, t.TempDir())
			if session == "complete" {
				f.startSessionInventory("session-only")
				if err := f.sessions.FinishInventory(t.Context(), "session-only", "complete"); err != nil {
					t.Fatal(err)
				}
			}
			early := f.publish()
			if early.Header.UsageCoverage.State != "unknown" || early.Header.SessionCoverage.State != session ||
				!slices.Contains(early.Payload.Warnings, "source_coverage_unknown") {
				t.Fatalf("unexpected initial publication: %+v", early.Header)
			}
			f.process("page")
			got := f.process("read-file")
			if got.Fallback || got.Publication != early.Header.PublicationID || got.State != "unknown" ||
				got.Slot.History != store.OpenCodeHistoryPartial || got.Generation.UsageRevision <= early.Header.Generation.UsageRevision ||
				!slices.Contains(got.Warnings, "source_coverage_unknown") || f.counted() != 7 {
				t.Fatalf("unknown publication after page: %+v", got)
			}
		})
	}
}

func (f *containerFixture) startSessionInventory(id string) {
	f.t.Helper()
	ctx := f.t.Context()
	epoch, err := f.sessions.SessionIndexEpoch(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.sessions.AcceptInventoryWithContainers(ctx, id, epoch, nil, nil, f.service.Now().Add(-time.Minute)); err != nil {
		f.t.Fatal(err)
	}
}

func TestServingPendingWarningTracksBothDomains(t *testing.T) {
	for _, session := range []string{"complete", "update_pending"} {
		t.Run(session, func(t *testing.T) {
			f := openContainerFixture(t, t.TempDir())
			prior := f.service.Now().Add(-time.Hour + 100*time.Millisecond)
			f.complete(prior, "a")
			f.accept(prior.Add(50*time.Millisecond), []string{"a"})
			pending := session == "update_pending"
			if pending {
				f.startSessionInventory("early-session")
			}
			early := f.publish()
			if early.Header.UsageCoverage.State != "update_pending" || early.Header.SessionCoverage.State != session ||
				!slices.Contains(early.Payload.Warnings, "source_update_pending") {
				t.Fatalf("unexpected initial publication: %+v", early.Header)
			}
			f.process(string(store.ContainerUnreadable))
			file := f.process("read-file")
			if file.Fallback || file.State != "partial" || file.Through != prior.Format(time.RFC3339Nano) ||
				!slices.Contains(file.Warnings, "source_coverage_partial") || slices.Contains(file.Warnings, "source_update_pending") != pending {
				t.Fatalf("file: %+v", file)
			}
			// The process that invalidated the slot finished its session inventory.
			if pending {
				f.startSessionInventory("bootstrap-session")
			}
			if err := os.Remove(filepath.Join(f.service.StateRoot, servingFilename)); err != nil {
				t.Fatal(err)
			}
			got, err := f.service.ReadOrBootstrapServingSnapshot(t.Context(), Request{WireVersion: 1, RecentLimit: DefaultRecentLimit})
			if err != nil {
				t.Fatal(err)
			}
			h := got.Header
			if h.UsageCoverage.State != "partial" || h.SessionCoverage.State != session || h.Freshness != "stale" ||
				h.DataObservedThrough != prior.Format(time.RFC3339Nano) || f.counted() != 7 ||
				!slices.Contains(got.Payload.Warnings, "source_coverage_partial") || slices.Contains(got.Payload.Warnings, "source_update_pending") != pending {
				t.Fatalf("bootstrap: %+v warnings=%v", h, got.Payload.Warnings)
			}
		})
	}
}

func TestServingObservationBounds(t *testing.T) {
	const second = "2026-10-12T11:00:00"
	for _, tc := range []struct{ a, b, want string }{
		{second + "Z", second + ".5Z", second + "Z"},
		{second + ".15Z", second + ".1Z", second + ".1Z"},
		{second + ".1Z", second + ".10Z", second + ".1Z"},
		{second + "Z", "2026-10-12T12:00:00+01:00", second + "Z"},
		{"", second + "Z", ""},
		{second + "Z", "invalid", ""},
		{"invalid", second + "Z", ""},
	} {
		if got := earlierObservation(tc.a, tc.b); got != tc.want {
			t.Errorf("bounds %q and %q: got %q want %q", tc.a, tc.b, got, tc.want)
		}
		var coverage store.RegisteredCoverage
		for _, at := range []string{tc.a, tc.b} {
			var slot store.OpenCodeHistory
			slot.State, slot.ObservedAt = store.ContainerUnavailable, at
			coverage.Slots = append(coverage.Slots, slot)
		}
		if got := summarizeContainers(store.ServingGeneration{}, coverage, nil); got != (containerEvidence{"partial", tc.want}) {
			t.Errorf("slots %q and %q: %+v want %q", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestServingExpiredPendingEvidence(t *testing.T) {
	f := openContainerFixture(t, t.TempDir())
	f.complete(f.service.Now().Add(-time.Hour))
	f.accept(f.service.Now().Add(-time.Minute), nil)
	snapshot := f.publish()
	if snapshot.Header.UsageCoverage.State != "update_pending" || snapshot.Header.DataObservedThrough == "" ||
		!slices.Contains(snapshot.Payload.Warnings, "source_update_pending") {
		t.Fatalf("expected pending: %+v", snapshot.Header)
	}
	reader, err := store.OpenServingGenerationReader(t.Context(), f.service.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	time.Sleep(210 * time.Millisecond)
	coverage, err := reader.ReadRegisteredCoverage()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	snapshot.withdrawCoverage(summarizeContainers(snapshot.Header.Generation, coverage, err))
	checkUnknownCoverage(t, snapshot)
}

func TestBootstrapEvidenceSQLiteBusy(t *testing.T) {
	f := openContainerFixture(t, t.TempDir())
	root := f.service.StateRoot
	f.complete(f.service.Now().Add(-time.Hour))
	generation, err := store.ReadServingGeneration(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CloseReadPools(); err != nil {
		t.Fatal(err)
	}
	var mode string
	if err := f.core.DB.QueryRow("PRAGMA journal_mode=DELETE").Scan(&mode); err != nil || mode != "delete" {
		t.Fatalf("journal=%q err=%v", mode, err)
	}
	ordinary, err := store.OpenReadOnly(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer ordinary.Close()
	checkPool := func() {
		t.Helper()
		var busy, foreign int
		if err := ordinary.DB.QueryRow("SELECT * FROM pragma_busy_timeout, pragma_foreign_keys").Scan(&busy, &foreign); err != nil || busy != 5000 || foreign != 1 {
			t.Fatalf("ordinary pool busy_timeout=%d foreign_keys=%d err=%v", busy, foreign, err)
		}
	}
	checkPool()
	conn, err := f.core.DB.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(t.Context(), "BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	// The first evidence read is under the lock. Do not release it on a timer.
	start := time.Now()
	got := readContainerEvidence(t.Context(), root, generation)
	elapsed := time.Since(start)
	t.Logf("exclusive DELETE elapsed=%v result=%+v", elapsed, got)
	if _, err := conn.ExecContext(t.Context(), "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if elapsed >= 200*time.Millisecond || got != (containerEvidence{state: "unknown"}) {
		t.Fatalf("exclusive DELETE: %+v after %v", got, elapsed)
	}
	checkPool()
	if got := readContainerEvidence(t.Context(), root, generation); got != (containerEvidence{state: "complete"}) {
		t.Fatalf("after rollback: %+v", got)
	}
	checkPool()
}

func TestServingWithdrawalObservationBound(t *testing.T) {
	f := openContainerFixture(t, t.TempDir())
	prior := f.service.Now().Add(-time.Hour)
	f.complete(prior.Add(500 * time.Millisecond))
	request := Request{WireVersion: 1, RecentLimit: DefaultRecentLimit}
	for _, bound := range []string{prior.Format(time.RFC3339Nano), "invalid"} {
		got, err := f.service.PublishObservedSnapshot(t.Context(), request, false, func(context.Context) error {
			return &WithdrawnObservation{ObservedAt: bound}
		})
		want := bound
		if bound == "invalid" {
			want = ""
		}
		if err != nil || got.Header.UsageCoverage.State != "partial" || got.Header.Freshness != "stale" || got.Header.DataObservedThrough != want {
			t.Fatalf("withdrawn at %q: %+v, %v", bound, got.Header, err)
		}
	}
}

func TestFileEvidenceSQLiteBusy(t *testing.T) {
	f := openContainerFixture(t, t.TempDir())
	f.complete(f.service.Now().Add(-time.Hour))
	if err := store.CloseReadPools(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.core.DB.Exec("PRAGMA journal_mode=DELETE"); err != nil {
		t.Fatal(err)
	}
	reader, err := store.OpenServingGenerationReader(t.Context(), f.service.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	generation, err := reader.Read()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := f.core.DB.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(t.Context(), "BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	start := time.Now()
	coverage, err := reader.ReadRegisteredCoverage()
	elapsed := time.Since(start)
	t.Logf("file evidence elapsed=%v err=%v", elapsed, err)
	if elapsed >= 200*time.Millisecond || err == nil || !strings.Contains(err.Error(), "SQLITE_BUSY") ||
		summarizeContainers(generation, coverage, err) != (containerEvidence{state: "unknown"}) {
		t.Fatalf("file evidence: %+v, %v after %v", coverage, err, elapsed)
	}
}
