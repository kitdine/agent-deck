package usage

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/watch"
)

func loadUsageFailures(t *testing.T, db *store.Store) *ingest.FailureCache {
	t.Helper()
	cache, err := db.LoadSourceFailures(t.Context(), ingest.ConsumerUsage)
	if err != nil {
		t.Fatal(err)
	}
	return cache
}

func requireNoUsageSourceIssues(t *testing.T, db *store.Store) {
	t.Helper()
	issues, err := db.SourceIssues(t.Context())
	if err != nil || len(issues) != 0 {
		t.Fatalf("source issues = %v, err = %v", issues, err)
	}
}

func rebindUsageProofRound(t *testing.T, log usageProofLog, usePeer bool) {
	t.Helper()
	s := log.s
	s.ProofRound.Close()
	var file string
	if err := s.Store.DB.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&file); err != nil {
		t.Fatal(err)
	}
	ctx, root := t.Context(), filepath.Dir(file)
	if usePeer {
		s.Failures = loadUsageFailures(t, s.Store)
		s.ProofRound = store.NewAntigravityProofRound(ctx, root, store.AntigravityProofAccess{
			Usage: s.Store, Session: log.peer, UsageFailures: s.Failures, SessionFailures: log.peerFailures, AllWriters: true,
		})
	} else {
		s.Failures = nil
		s.ProofRound = store.ReserveLocalAntigravityProofRound(ctx, root, ingest.AntigravityProofUsage)
	}
	if s.ProofRound == nil {
		t.Fatal("cannot reserve scan round")
	}
	t.Cleanup(s.ProofRound.Close)
	if !usePeer && !s.ProofRound.BindLocal(ctx, s.Store) {
		t.Fatal("cannot bind local usage round")
	}
}

func TestWatchDelayedInventoryConfirmsNativeRetry(t *testing.T) {
	ctx := t.Context()
	log := newUsageProofLog(t, fixture.Planner(1, 11, ""))
	s := log.s
	var inventory Inventory
	var before usageCheckpoint
	scans := 0
	poll := watch.Service{Sources: watch.SourceSet{{
		Domain: "usage",
		Snapshot: func(ctx context.Context) (string, error) {
			var err error
			inventory, err = s.Inventory(ctx)
			return inventory.Fingerprint, err
		},
		Scan: func(ctx context.Context) (int, error) {
			scans++
			result, err := s.ScanInventory(ctx, inventory)
			if err != nil || result["imported"] != 0 || result["updated"] != 0 {
				t.Fatalf("watch changes = %v, err = %v", result, err)
			}
			if s.Failures.NeedsRetry() {
				t.Fatal("watch confirmation left the same-generation retry in memory")
			}
			return 0, s.Store.SaveSourceFailures(ctx, ingest.ConsumerUsage, s.Failures, inventory.sources())
		},
	}}}
	// The fixture holds the actual lock. Run the intervening writers in the
	// lock callback to fix their order relative to watch discovery and binding.
	poll.Lock = func(ctx context.Context) (func() error, error) {
		if !slices.Equal(inventory.Added, []string{log.path}) {
			t.Fatalf("pre-lock inventory added = %v", inventory.Added)
		}
		log.scan(t)
		before = log.checkpoint(t)
		current, err := s.Inventory(ctx)
		if err != nil {
			t.Fatal(err)
		}
		acceptUsageCoverage(t, s, "intervening", current)
		dir := filepath.Dir(log.path)
		away := filepath.Join(t.TempDir(), "transcript")
		if err := os.Rename(dir, away); err != nil {
			t.Fatal(err)
		}
		_, scanErr := s.ScanInventory(ctx, current)
		if err := os.Rename(away, dir); err != nil {
			t.Fatal(err)
		}
		if !ingest.NeedsRetry(scanErr) {
			t.Fatalf("intervening coverage should fail retryably: %v", scanErr)
		}
		if err := s.Store.SaveSourceFailures(ctx, ingest.ConsumerUsage, s.Failures, current.sources()); err != nil {
			t.Fatal(err)
		}
		s.CoverageInventoryID = ""
		rebindUsageProofRound(t, log, true)
		if got := s.Failures.Snapshot(inventory.sources())[log.path]; !got.Retry || got.Replay {
			t.Fatalf("watch did not reload the same-generation retry: %+v", got)
		}
		return func() error { return nil }, nil
	}

	if events, err := poll.Poll(ctx); err != nil || len(events) != 1 || events[0].Type != "scan_completed" {
		t.Fatalf("watch events = %v, err = %v", events, err)
	}
	if after := log.checkpoint(t); after != before {
		t.Fatalf("unchanged watch altered checkpoint: before %+v, after %+v", before, after)
	}
	if events, err := poll.Poll(ctx); err != nil || len(events) != 0 || scans != 1 {
		t.Fatalf("next poll events = %v, scans = %d, err = %v", events, scans, err)
	}
	if cache := loadUsageFailures(t, s.Store); cache.NeedsRetry() || !cache.CanLendAntigravity(log.path) {
		t.Fatal("successful watch left a failure after reload")
	}
	requireNoUsageSourceIssues(t, s.Store)
}

func TestNativeRemovalSettlesExistingFailure(t *testing.T) {
	for _, mode := range []string{"external", "internal", "rebuild", "confirmed"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			body := fixture.Planner(1, 11, "")
			log := newUsageProofLog(t, body)
			s := log.s
			other := filepath.Join(s.Home, ".codex", "sessions", "other.jsonl")
			writeRolloutBytes(t, other, []byte(rolloutMeta(childThread)+rolloutUsage(childThread, 1, 10, "x")))
			log.scan(t)
			before := log.checkpoint(t)
			present, err := s.Inventory(ctx)
			if err != nil || len(present.Entries) != 2 {
				t.Fatalf("initial entries = %v, err = %v", present.Entries, err)
			}
			var original ingest.Source
			for _, entry := range present.Entries {
				if entry.Path == log.path {
					original = entry.source()
				}
			}
			if _, err := s.Store.DB.Exec(`
CREATE TRIGGER fail_rebuild_insert BEFORE INSERT ON usage_source_files BEGIN SELECT RAISE(ABORT,'test rebuild'); END;
CREATE TRIGGER fail_rebuild_update BEFORE UPDATE ON usage_source_files BEGIN SELECT RAISE(ABORT,'test rebuild'); END;`); err != nil {
				t.Fatal(err)
			}
			s.Open = func(path string) (SourceFile, error) {
				if path == other {
					return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrPermission}
				}
				return os.Open(path)
			}
			if _, warnings, err := s.Rebuild(ctx); err != nil || len(warnings) != 1 {
				t.Fatalf("seed failed rebuild: warnings = %v, err = %v", warnings, err)
			}
			s.Open = nil
			if _, err := s.Store.DB.Exec("DROP TRIGGER fail_rebuild_insert; DROP TRIGGER fail_rebuild_update"); err != nil {
				t.Fatal(err)
			}
			failures := loadUsageFailures(t, s.Store).Snapshot(present.sources())
			prior := failures[log.path]
			if !prior.Replay || !prior.Retry || !failures[other].Replay {
				t.Fatalf("expected two prior replay requirements: %+v", failures)
			}
			if s.ProofRound.Prepare(ctx, ingest.AntigravityProofSession, original).Lender() != nil {
				t.Fatal("peer was offered a proof before removal")
			}

			away := filepath.Join(t.TempDir(), "away")
			if err := os.Rename(log.root, away); err != nil {
				t.Fatal(err)
			}
			restore := func() {
				t.Helper()
				if err := os.Rename(away, log.root); err != nil {
					t.Fatal(err)
				}
			}
			missing, err := s.Inventory(ctx)
			if err != nil || !slices.Equal(missing.Removed, []string{log.path}) || len(missing.Entries) != 1 {
				t.Fatalf("removal inventory = %+v, err = %v", missing, err)
			}
			if mode == "rebuild" {
				s.Progress = churnProgress{update: func(progress ScanProgress) {
					if progress.Processed == 0 {
						restore()
					}
				}}
				if _, warnings, err := s.Rebuild(ctx); err != nil || !slices.Equal(warnings, []string{"usage_source_rebuild_failed"}) {
					t.Fatalf("rejected rebuild removal: warnings = %v, err = %v", warnings, err)
				}
				s.Progress = nil
			} else {
				if mode != "confirmed" {
					restore()
				}
				if mode == "internal" {
					rebindUsageProofRound(t, log, false)
				}
				_, err := s.ScanInventory(ctx, missing)
				if mode == "confirmed" && err != nil || mode != "confirmed" && !ingest.NeedsRetry(err) {
					t.Fatalf("removal result = %v", err)
				}
				if s.Failures != nil {
					if err := s.Store.SaveSourceFailures(ctx, ingest.ConsumerUsage, s.Failures, missing.sources()); err != nil {
						t.Fatal(err)
					}
				}
			}
			rebindUsageProofRound(t, log, true)
			got := s.Failures.Snapshot(present.sources())
			if _, ok := got[other]; ok || s.Failures.NeedsReplay(other) {
				t.Fatalf("recovered source still has a failure: %+v", got[other])
			}
			if mode == "confirmed" {
				if s.Failures.NeedsReplay(log.path) || !s.Failures.CanLendAntigravity(log.path) || log.checkpoint(t).changed >= 0 {
					t.Fatalf("confirmed removal retained a failure or live checkpoint: %+v", got)
				}
				requireNoUsageSourceIssues(t, s.Store)
				return
			}
			if got[log.path] != prior {
				t.Fatalf("rejected removal changed the saved failure: got %+v, want %+v", got[log.path], prior)
			}
			if after := log.checkpoint(t); after != before || s.ProofRound.Prepare(ctx, ingest.AntigravityProofSession, original).Lender() != nil {
				t.Fatal("rejected removal altered the checkpoint or restored peer lending")
			}

			var metrics ingest.Metrics
			s.Coordinator = ingest.NewCoordinator(nil, ingest.Options{AntigravityMetrics: &metrics})
			defer s.Coordinator.Close()
			if _, err := s.Scan(ctx); err != nil {
				t.Fatal(err)
			}
			budgetProofReads(t, &metrics, "replay after rejected removal", len(body), 2)
			if err := s.Store.SaveSourceFailures(ctx, ingest.ConsumerUsage, s.Failures, present.sources()); err != nil {
				t.Fatal(err)
			}
			cache := loadUsageFailures(t, s.Store)
			if cache.NeedsReplay(log.path) || !cache.CanLendAntigravity(log.path) || s.ProofRound.Prepare(ctx, ingest.AntigravityProofSession, original).Lender() == nil {
				t.Fatal("successful reread did not clear failure and restore lending")
			}
			requireNoUsageSourceIssues(t, s.Store)
		})
	}
}
