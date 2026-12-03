package session

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
)

// sealedCoordinator plans the session domain for captured as a round does;
// usage reads nothing here.
func (f *publicationFixture) sealedCoordinator(captured []ingest.Source) *ingest.Coordinator {
	f.t.Helper()
	coordinator := ingest.NewCoordinator(captured, ingest.Options{RequirePlans: true})
	f.t.Cleanup(coordinator.Close)
	if err := coordinator.AbandonPlan(ingest.ConsumerUsage); err != nil {
		f.t.Fatal(err)
	}
	coordinator.ConsumerDone(ingest.ConsumerUsage)
	if err := PlanForCoordinator(f.ctx, f.db.DB, f.home, captured, coordinator); err != nil {
		f.t.Fatal(err)
	}
	return coordinator
}

func (f *publicationFixture) times(path string) (int64, int64) {
	f.t.Helper()
	var modified, changed int64
	if err := f.db.DB.QueryRowContext(f.ctx, "SELECT modified_at,changed_at FROM session_sources WHERE source_path=?", path).Scan(&modified, &changed); err != nil {
		f.t.Fatal(err)
	}
	return modified, changed
}

func (f *publicationFixture) nextRoundReadsSuffix(text string) {
	f.t.Helper()
	fresh := f.accept("fresh")
	if _, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{PreparedSources: fresh, CoverageInventoryID: "fresh"}); err != nil {
		f.t.Fatalf("next round: %v", err)
	}
	info, err := os.Stat(f.a)
	if err != nil {
		f.t.Fatal(err)
	}
	if f.committed() != 2 || f.cursor(f.a) != info.Size() || !f.found(text) {
		f.t.Fatalf("next round committed=%d cursor=%d want=%d", f.committed(), f.cursor(f.a), info.Size())
	}
}

// An old inventory planned to read a from L0 to L1. Before reduction another
// scan committed a at exactly L1, and a grew to L2. The obsolete plan must not
// replace the committed index from its shorter stream: the old inventory only
// confirms its proven coverage, and the next round reads the suffix.
func TestSealedIncrementalPlanAfterCheckpointReachedCaptureConfirmsCoverage(t *testing.T) {
	f := newPublicationFixture(t)
	f.appendTo(f.a, "acaptured")
	captured := f.accept("old")
	coordinator := f.sealedCoordinator(captured)
	if skipped, err := coordinator.SkippedSource(f.a, ingest.ConsumerSession); skipped || err != nil {
		t.Fatalf("a was not planned for an incremental read: skipped=%t err=%v", skipped, err)
	}
	if _, err := Scan(f.ctx, f.db.DB, f.home); err != nil {
		t.Fatal(err)
	}
	l1 := f.cursor(f.a)
	f.appendTo(f.a, "adeferred")

	coordinator.Start(f.ctx)
	_, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{PreparedSources: captured, Coordinator: coordinator, CoverageInventoryID: "old"})
	coordinator.ConsumerDone(ingest.ConsumerSession)
	if err != nil {
		t.Fatalf("old inventory: %v", err)
	}
	if f.cursor(f.a) != l1 || !f.found("aoriginal") || !f.found("acaptured") || f.found("adeferred") || f.committed() != 2 {
		t.Fatalf("committed index replaced: cursor=%d want=%d original=%t captured=%t committed=%d",
			f.cursor(f.a), l1, f.found("aoriginal"), f.found("acaptured"), f.committed())
	}
	f.nextRoundReadsSuffix("adeferred")
}

// Without a coordinator, a newer scan committed a same-size rewrite of a,
// which then grew. The old inventory's checkpoint has the captured size but
// another generation: it defers a and keeps the newer checkpoint's times.
func TestBoundedInventoryDefersSameSizeNewerGeneration(t *testing.T) {
	f := newPublicationFixture(t)
	captured := f.accept("old")
	f.rewrite()
	if _, err := Scan(f.ctx, f.db.DB, f.home); err != nil {
		t.Fatal(err)
	}
	cursor := f.cursor(f.a)
	modified, changed := f.times(f.a)
	f.appendTo(f.a, "adeferred")

	_, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{PreparedSources: captured, CoverageInventoryID: "old"})
	if path := f.failedPath(err); path != f.a {
		t.Fatalf("failed source=%s want %s", path, f.a)
	}
	gotModified, gotChanged := f.times(f.a)
	if gotModified != modified || gotChanged != changed || f.cursor(f.a) != cursor {
		t.Fatalf("newer checkpoint rolled back: times=%d/%d want %d/%d cursor=%d want=%d", gotModified, gotChanged, modified, changed, f.cursor(f.a), cursor)
	}
	if !f.found("amodified") || f.found("aoriginal") || f.found("adeferred") || f.committed() != 1 {
		t.Fatalf("committed rows changed or b lost coverage: committed=%d", f.committed())
	}
	f.nextRoundReadsSuffix("adeferred")
}

// The whole-set fast path finds, under the writer, that a's checkpoint no
// longer matches its unchanged file. The set falls back instead of failing
// the round: a direct call re-confirms a from the file, and a sealed-skip
// coordinator defers a alone; b keeps its coverage either way.
func TestUnchangedSetFallsBackWhenCheckpointChangesWhileWriterAwaited(t *testing.T) {
	for _, withCoordinator := range []bool{false, true} {
		name := "direct"
		if withCoordinator {
			name = "sealed-coordinator"
		}
		t.Run(name, func(t *testing.T) {
			f := newPublicationFixture(t)
			captured := f.accept("inventory")
			cursor := f.cursor(f.a)
			modified, changed := f.times(f.a)
			options := ScanOptions{PreparedSources: captured, CoverageInventoryID: "inventory"}
			var coordinator *ingest.Coordinator
			if withCoordinator {
				coordinator = f.sealedCoordinator(captured)
				if skipped, err := coordinator.SkippedSource(f.a, ingest.ConsumerSession); !skipped || err != nil {
					t.Fatalf("a was not a sealed skip: %t %v", skipped, err)
				}
				coordinator.Start(f.ctx)
				options.Coordinator = coordinator
			}
			f.duringFirstReservation(func() {
				if _, err := f.db.DB.ExecContext(f.ctx, "UPDATE session_sources SET modified_at=modified_at+1 WHERE source_path=?", f.a); err != nil {
					t.Fatal(err)
				}
			})
			_, err := ScanWithOptions(f.ctx, f.db.DB, f.home, options)
			if coordinator != nil {
				coordinator.ConsumerDone(ingest.ConsumerSession)
			}
			if !f.found("aoriginal") || !f.found("boriginal") || f.cursor(f.a) != cursor {
				t.Fatalf("committed rows changed: cursor=%d want=%d", f.cursor(f.a), cursor)
			}
			if withCoordinator {
				if path := f.failedPath(err); path != f.a {
					t.Fatalf("failed source=%s want %s", path, f.a)
				}
				if f.committed() != 1 {
					t.Fatalf("committed=%d want 1", f.committed())
				}
				return
			}
			if err != nil {
				t.Fatalf("direct fallback: %v", err)
			}
			gotModified, gotChanged := f.times(f.a)
			if f.committed() != 2 || gotModified != modified || gotChanged != changed {
				t.Fatalf("a not re-confirmed from the file: committed=%d times=%d/%d want %d/%d", f.committed(), gotModified, gotChanged, modified, changed)
			}
		})
	}
}

func TestCurrentCheckpointReleasesSealedReadPlan(t *testing.T) {
	for _, tc := range []struct {
		name          string
		pendingSecond bool
		withUsage     bool
		workers       int
	}{
		{name: "all-unchanged", withUsage: true, workers: 2},
		{name: "mixed-two-consumers", pendingSecond: true, withUsage: true, workers: 2},
		{name: "mixed-single-worker", pendingSecond: true, workers: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPublicationFixture(t)
			f.appendTo(f.a, "acaptured")
			if tc.pendingSecond {
				f.appendTo(f.b, "bcaptured")
			}
			captured := f.accept("old")

			coordinator := ingest.NewCoordinator(captured, ingest.Options{RequirePlans: true, Workers: tc.workers})
			t.Cleanup(coordinator.Close)
			var first ingest.Source
			for _, src := range captured {
				if src.Path == f.a {
					first = src
				}
				if tc.withUsage {
					if err := coordinator.Plan(src.Path, ingest.ConsumerUsage, ingest.ReadRange{End: src.Size}); err != nil {
						t.Fatal(err)
					}
				}
			}
			if first.Path == "" {
				t.Fatal("capture omitted the first source")
			}
			if tc.withUsage {
				if err := coordinator.Seal(ingest.ConsumerUsage); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := coordinator.AbandonPlan(ingest.ConsumerUsage); err != nil {
					t.Fatal(err)
				}
				coordinator.ConsumerDone(ingest.ConsumerUsage)
			}
			if err := PlanForCoordinator(f.ctx, f.db.DB, f.home, captured, coordinator); err != nil {
				t.Fatal(err)
			}
			if skipped, err := coordinator.SkippedSource(f.a, ingest.ConsumerSession); skipped || err != nil {
				t.Fatalf("first source must have a sealed read plan: skipped=%t err=%v", skipped, err)
			}

			// The other scan makes the session read of a obsolete without
			// changing the accepted file. In mixed batches b still needs reading.
			if _, err := ScanWithOptions(f.ctx, f.db.DB, f.home, ScanOptions{
				PreparedSources: []ingest.Source{first}, Batch: true,
			}); err != nil {
				t.Fatalf("publish the first source separately: %v", err)
			}
			if f.cursor(f.a) != first.Size {
				t.Fatalf("new checkpoint=%d want=%d", f.cursor(f.a), first.Size)
			}

			ctx, cancel := context.WithTimeout(f.ctx, 5*time.Second)
			defer cancel()
			coordinator.Start(ctx)
			readUsage := func() error {
				defer coordinator.ConsumerDone(ingest.ConsumerUsage)
				for _, src := range captured {
					snap, shared, err := coordinator.Snapshot(ctx, src.Path, ingest.ConsumerUsage)
					if err != nil {
						return err
					}
					if !shared || len(snap.Records) == 0 {
						return fmt.Errorf("usage lost the planned read for %s", src.Path)
					}
				}
				return nil
			}
			var usageDone chan error
			if tc.pendingSecond && tc.withUsage {
				usageDone = make(chan error, 1)
				go func() { usageDone <- readUsage() }()
			}

			_, scanErr := ScanWithOptions(ctx, f.db.DB, f.home, ScanOptions{
				PreparedSources: captured, Coordinator: coordinator, CoverageInventoryID: "old",
			})
			coordinator.ConsumerDone(ingest.ConsumerSession)
			if tc.withUsage {
				var usageErr error
				if usageDone == nil {
					usageErr = readUsage()
				} else {
					usageErr = <-usageDone
				}
				if usageErr != nil {
					t.Fatalf("usage could not read its sealed plans: %v (session: %v)", usageErr, scanErr)
				}
			}
			if scanErr != nil {
				t.Fatalf("session batch did not complete: %v", scanErr)
			}
			if f.committed() != 2 || !f.found("aoriginal") || !f.found("acaptured") || f.found("bcaptured") != tc.pendingSecond {
				t.Fatalf("captured session index or coverage incomplete: committed=%d", f.committed())
			}
		})
	}
}
