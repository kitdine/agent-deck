package usage

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestUsagePlanVerifiedEmptyCheckpoint(t *testing.T) {
	s := identityService(t)
	ctx := t.Context()
	path := treePath(s, "empty")
	writeRolloutBytes(t, path, nil)
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	identityExec(t, s, "UPDATE usage_source_files SET client=NULL,source_kind='',adapter_cursor='preserve'")
	identityExec(t, s, "UPDATE usage_source_files SET thread_id=NULL, source_kind='transcript'")
	if rows, err := s.Store.UnassessedSources(ctx, "", path, 1); err != nil || len(rows) != 0 {
		t.Fatalf("null client treated as Codex: %+v %v", rows, err)
	}
	identityExec(t, s, "UPDATE usage_source_files SET source_kind=''")
	t.Setenv("HOME", s.Home)
	// No discovery is available to an identity migration, even when the
	// process HOME happens to match the stored path.
	if key, ok := sourceid.ParseStored(path, sourceid.RowIdentity{}); ok || key.Client != "" {
		t.Fatalf("unproven legacy key: %+v", key)
	}
	sources, err := s.Sources(ctx)
	if err != nil || len(sources) != 1 {
		t.Fatalf("sources %v: %v", sources, err)
	}
	s.PreparedSources = sources
	s.Open = func(string) (SourceFile, error) { t.Error("opened unchanged body"); return nil, os.ErrPermission }
	home := s.Home
	s.Home = filepath.Join(t.TempDir(), "other")
	plan, err := s.PlanSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Inventory.hidden) != 1 || plan.Inventory.Entries[0].readError == nil {
		t.Fatal("unverified root authorized a legacy checkpoint")
	}
	s.Home = home
	sources[0].Client = "claude"
	plan, err = s.PlanSources(ctx)
	if err != nil || len(plan.Inventory.hidden) != 1 {
		t.Fatalf("wrong client admitted: %v", err)
	}
	sources[0].Client = "codex"
	t.Setenv("HOME", "")
	plan, err = s.PlanSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if plan.NeedsBody(path) || !plan.Inventory.Entries[0].needsSourceIdentity {
		t.Fatal("expected identity-only plan")
	}
	acceptUsageCoverage(t, s, "empty", plan.Inventory)
	c := ingest.NewCoordinator(sources, ingest.Options{RequirePlans: true})
	defer c.Close()
	inv, err := plan.PlanForCoordinator(ctx, c, []string{path}, true)
	if err != nil {
		t.Fatal(err)
	}
	if skipped, err := c.SkippedSource(path, ingest.ConsumerUsage); err != nil || !skipped {
		t.Fatalf("not skipped: %v", err)
	}
	s.CoverageBatch = true
	if _, err := s.ScanInventory(ctx, inv); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.FinishInventory(ctx, "empty", "complete"); err != nil {
		t.Fatal(err)
	}
	coverage, err := s.Store.ReadSourceCoverage(ctx)
	if err != nil || coverage.State != "complete" || coverage.Sources != 1 || coverage.Committed != 1 {
		t.Fatalf("coverage %+v %v", coverage, err)
	}
	if identityCount(t, s, "SELECT count(*) FROM usage_source_files WHERE path=? AND client='codex' AND source_kind='transcript' AND adapter_cursor='preserve' AND format_id='' AND cursor=0 AND size=0 AND parser_version=?", path, ParserVersion) != 1 {
		t.Fatal("identity-only update changed checkpoint")
	}
}

func TestUsagePlanBatchMembershipAndReplay(t *testing.T) {
	s := identityService(t)
	ctx := t.Context()
	a, b, gone := treePath(s, "a"), treePath(s, "b"), treePath(s, "gone")
	for _, path := range []string{a, b, gone} {
		writeRolloutBytes(t, path, []byte(rolloutMeta(childThread)))
	}
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	identityExec(t, s, "UPDATE usage_source_files SET parser_version=? WHERE path=?", ingest.ReplayMarker, a)
	plan, err := s.PlanSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.NeedsBody(a) || plan.NeedsBody(b) || !slices.Equal(plan.Inventory.Removed, []string{gone}) {
		t.Fatalf("inventory %+v", plan.Inventory)
	}
	// A later discovery would classify b as missing and drop a's replay.
	identityExec(t, s, "UPDATE usage_source_files SET parser_version=? WHERE path=?", ParserVersion, a)
	if err := os.Remove(b); err != nil {
		t.Fatal(err)
	}
	first, err := plan.Batch([]string{b}, true)
	if err != nil || len(first.Entries) != 1 || first.Entries[0].Path != b || len(first.Mutated) != 0 || !slices.Equal(first.Removed, []string{gone}) {
		t.Fatalf("first %+v %v", first, err)
	}
	last, err := plan.Batch([]string{a}, false)
	if err != nil || len(last.Removed) != 0 || !last.PendingMissing || !slices.Equal(last.Mutated, []string{a}) {
		t.Fatalf("last %+v %v", last, err)
	}
	for _, paths := range [][]string{{a, a}, {gone}} {
		if _, err := plan.Batch(paths, false); err == nil {
			t.Fatal("invalid membership accepted")
		}
	}
	acceptUsageCoverage(t, s, "late", plan.Inventory)
	if err := s.commitUnchangedSourcesCoverage(ctx, first.Entries, nil); !ingest.IsSourceReadError(err) {
		t.Fatalf("lost late change: %v", err)
	}
}

func TestUsagePlanAppendAnchor(t *testing.T) {
	s := identityService(t)
	ctx := t.Context()
	path := treePath(s, "append")
	body := rolloutMeta(childThread)
	writeRolloutBytes(t, path, []byte(body))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(rolloutUsage(childThread, 1, 10, "x"))
	if err = errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
	plan, err := s.PlanSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	d := plan.sources[path]
	entry := plan.Inventory.Entries[0]
	if !plan.NeedsBody(path) || d.change != appended || s.plannedAppendStart(entry, d) != int64(len(body)) {
		t.Fatalf("append %+v", d)
	}
	f, err = os.OpenFile(path, os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteAt([]byte("!"), 0)
	if err = errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
	if got := s.plannedAppendStart(entry, d); got != 0 {
		t.Fatalf("bad anchor admitted at %d", got)
	}
}

func TestUsagePlanForcedReplayAndDomainRevision(t *testing.T) {
	s := identityService(t)
	ctx := t.Context()
	path := filepath.Join(s.Home, ".claude", "projects", "fixture", "plain.jsonl")
	writeRolloutBytes(t, path, []byte(claudeUsageLine))
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	identityExec(t, s, "UPDATE usage_source_files SET parser_version=9")
	p, err := s.PlanSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if p.NeedsBody(path) {
		t.Fatal("compatible Claude checkpoint was replayed")
	}
	s.Failures = ingest.NewFailureCache(map[string]ingest.FailedGeneration{path: {Replay: true}})
	p, err = s.PlanSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !p.NeedsBody(path) || !p.Inventory.Entries[0].forceReplay {
		t.Fatal("forced reread lost")
	}
	s.Failures.Clear(path)
	identityExec(t, s, "UPDATE usage_source_files SET format_id='unknown-format'")
	p, err = s.PlanSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !p.NeedsBody(path) || !p.Inventory.Entries[0].forceReplay {
		t.Fatal("unresolved format reused")
	}
	if _, err := s.ScanInventory(ctx, p.Inventory); err != nil {
		t.Fatal(err)
	}
	if identityCount(t, s, "SELECT count(*) FROM usage_source_files WHERE format_id=? AND parser_version=?", ingest.FormatClaudeProjectJSONL, currentUsageRevision("claude")) != 1 {
		t.Fatal("recognition did not replace unresolved format")
	}
}

func usageReplayFixture(t *testing.T) (*Service, string) {
	t.Helper()
	s := identityService(t)
	path := filepath.Join(s.Home, ".claude", "projects", "fixture", "replay.jsonl")
	writeRolloutBytes(t, path, []byte(claudeUsageLine))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Failures = ingest.NewFailureCache(nil)
	return s, path
}

func markUsagePlanReplay(t *testing.T, s *Service, path string, reason ingest.ReplayReason) {
	t.Helper()
	ctx := t.Context()
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Error(err)
		return
	}
	defer tx.Rollback()
	if path == "" {
		err = ingest.MarkSessionReplay(ctx, tx, sourceid.Codex, childThread, ingest.DomainUsage, reason)
	} else {
		key := sourceid.PathKey(sourceid.Claude, sourceid.Transcript, path)
		err = ingest.MarkReplay(ctx, tx, key, ingest.DomainUsage, reason)
	}
	if err != nil {
		t.Error(err)
		return
	}
	if err := tx.Commit(); err != nil {
		t.Error(err)
		return
	}
}

func usagePlanCoordinator(t *testing.T, s *Service, metrics *ingest.Metrics) *ingest.Coordinator {
	t.Helper()
	sources, err := s.Sources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	c := ingest.NewCoordinator(sources, ingest.Options{RequirePlans: true, Metrics: metrics})
	t.Cleanup(c.Close)
	if err := c.AbandonPlan(ingest.ConsumerSession); err != nil {
		t.Fatal(err)
	}
	s.PreparedSources, s.Coordinator = sources, c
	return c
}

func TestUsagePlanLateReplayRefusesCoverage(t *testing.T) {
	for _, mode := range []string{"batch", "legacy", "session-only"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			var s *Service
			var path string
			if mode == "session-only" {
				// No event can identify the client of this legacy session row.
				s = identityService(t)
				path = treePath(s, "meta")
				writeRolloutBytes(t, path, []byte(rolloutMeta(childThread)))
				if _, err := s.Scan(ctx); err != nil {
					t.Fatal(err)
				}
				identityExec(t, s, "UPDATE usage_source_files SET client=NULL,source_kind=''")
				s.Failures = ingest.NewFailureCache(nil)
			} else {
				s, path = usageReplayFixture(t)
			}
			paths := []string{path}
			if mode == "batch" {
				other := treePath(s, "unrelated")
				writeRolloutBytes(t, other, []byte(rolloutMeta(childThread)))
				if _, err := s.Scan(ctx); err != nil {
					t.Fatal(err)
				}
				paths = append(paths, other)
			}
			c := usagePlanCoordinator(t, s, nil)
			var inv Inventory
			var err error
			if mode == "legacy" {
				inv, err = s.PlanForCoordinator(ctx, c)
			} else {
				s.CoverageBatch = true
				p, planErr := s.PlanSources(ctx)
				if planErr != nil {
					t.Fatal(planErr)
				}
				inv, err = p.PlanForCoordinator(ctx, c, paths, true)
			}
			if err != nil {
				t.Fatal(err)
			}
			if skipped, err := c.SkippedSource(path, ingest.ConsumerUsage); err != nil || !skipped {
				t.Fatalf("expected reuse before late mark: %v", err)
			}
			acceptUsageCoverage(t, s, "late", inv)
			if mode == "session-only" {
				markUsagePlanReplay(t, s, "", ingest.ReasonEvidence)
				if identityCount(t, s, "SELECT count(*) FROM usage_replay_pending WHERE target_kind='source'") != 0 {
					t.Fatal("session-only fixture marked a source")
				}
			} else {
				markUsagePlanReplay(t, s, path, ingest.ReasonEvidence)
			}
			c.Start(ctx)
			_, err = s.ScanInventory(ctx, inv)
			if !ingest.NeedsRetry(err) || !errors.Is(err, ingest.ErrSourceChanged) {
				t.Fatalf("late replay did not request retry: %v", err)
			}
			if err := s.Store.FinishInventory(ctx, "late", "complete"); !errors.Is(err, store.ErrCoverageIncomplete) {
				t.Fatalf("stale completion: %v", err)
			}
			coverage, err := s.Store.ReadSourceCoverage(ctx)
			wantState := "update_pending"
			if mode == "batch" {
				wantState = "partial"
			}
			if err != nil || coverage.State != wantState || coverage.Committed != len(paths)-1 || coverage.Sources != len(paths) || identityCount(t, s, "SELECT count(*) FROM usage_replay_pending") != 1 {
				t.Fatalf("late coverage %+v: %v", coverage, err)
			}
		})
	}
}

func TestUsagePlanRemovalOnlyBatch(t *testing.T) {
	ctx := t.Context()
	s, path := usageReplayFixture(t)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	s.CoverageBatch = true
	s.PreparedSources = []ingest.Source{}
	c := ingest.NewCoordinator(nil, ingest.Options{RequirePlans: true})
	defer c.Close()
	legacy, err := s.PlanForCoordinator(ctx, c)
	if err != nil || len(legacy.Removed) != 0 {
		t.Fatalf("subset inferred removal: %+v %v", legacy, err)
	}
	p, err := s.PlanSources(ctx)
	if err != nil || !slices.Equal(p.Inventory.Removed, []string{path}) {
		t.Fatalf("missing removal from full plan: %+v %v", p, err)
	}
	acceptUsageCoverage(t, s, "removed", p.Inventory)
	first, err := p.Batch(nil, true)
	if err != nil || len(first.Entries) != 0 || !slices.Equal(first.Removed, []string{path}) {
		t.Fatalf("removal batch %+v %v", first, err)
	}
	later, err := p.Batch(nil, false)
	if err != nil || len(later.Removed) != 0 || !later.PendingMissing {
		t.Fatalf("later batch %+v %v", later, err)
	}
	if _, err = s.ScanInventory(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err = s.FinalizeInventory(ctx, p.Inventory, nil); err != nil {
		t.Fatal(err)
	}
	if err = s.Store.FinishInventory(ctx, "removed", "complete"); err != nil {
		t.Fatal(err)
	}
	if identityCount(t, s, "SELECT count(*) FROM usage_source_files WHERE path=? AND changed_at=-2", path) != 1 ||
		identityCount(t, s, "SELECT count(*) FROM usage_events WHERE input_tokens=10 AND output_tokens=1") != 1 {
		t.Fatal("source was not retired with counted usage intact")
	}
}

func TestUsagePlanRejectsBatchBeforeWrites(t *testing.T) {
	ctx := t.Context()
	s, gone := usageReplayFixture(t)
	kept := treePath(s, "kept")
	writeRolloutBytes(t, kept, []byte(rolloutMeta(childThread)))
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	p, err := s.PlanSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := p.Batch([]string{kept}, true)
	if err != nil || !slices.Equal(inv.Removed, []string{gone}) {
		t.Fatalf("fixture %+v %v", inv, err)
	}
	acceptUsageCoverage(t, s, "guard", p.Inventory)
	before, ok, err := s.Store.Setting(ctx, "watch.fingerprint.usage")
	if err != nil || !ok || before == inv.Fingerprint {
		t.Fatalf("invalid original fingerprint %q %v", before, err)
	}
	if _, err = s.ScanInventory(ctx, inv); err == nil {
		t.Error("standalone scan accepted a batch")
	}
	if n := identityCount(t, s, "SELECT count(*) FROM usage_source_files WHERE path=? AND changed_at>=0", gone); n != 1 {
		t.Error("removed a source before rejecting batch")
	}
	if after, ok, err := s.Store.Setting(ctx, "watch.fingerprint.usage"); err != nil || !ok || after != before {
		t.Errorf("changed fingerprint to %q: %v", after, err)
	}
	if got, err := s.Store.ReadSourceCoverage(ctx); err != nil || got.InventoryID != "guard" || got.Committed != 0 || got.Sources != 1 {
		t.Errorf("changed coverage %+v: %v", got, err)
	}
}

func TestUsagePlanPromoteReplay(t *testing.T) {
	for _, scenario := range []string{"reusable", "append", "newer-before-read", "newer-before-commit"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			s, path := usageReplayFixture(t)
			if scenario == "append" {
				f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				_, err = f.WriteString(claudeUsageLine)
				if err = errors.Join(err, f.Close()); err != nil {
					t.Fatal(err)
				}
			}
			s.CoverageBatch = true
			metrics := new(ingest.Metrics)
			c := usagePlanCoordinator(t, s, metrics)
			p, err := s.PlanSources(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if p.NeedsBody(path) != (scenario == "append") || (scenario == "append" && !slices.Equal(p.Inventory.Appended, []string{path})) {
				t.Fatalf("initial inventory %+v", p.Inventory)
			}
			acceptUsageCoverage(t, s, "promote", p.Inventory)
			if _, err := p.PromoteReplay(ctx, path); err == nil {
				t.Fatal("accepted absent replay")
			}
			if _, err := p.PromoteReplay(ctx, path+".unknown"); err == nil {
				t.Fatal("accepted unobserved member")
			}
			markUsagePlanReplay(t, s, path, ingest.ReasonEvidence)
			generation, err := p.PromoteReplay(ctx, path)
			if err != nil || generation.SourceGeneration == 0 || !p.NeedsBody(path) {
				t.Fatalf("promotion %+v: %v", generation, err)
			}
			if again, err := p.PromoteReplay(ctx, path); err != nil || again != generation {
				t.Fatalf("repeat %+v: %v", again, err)
			}
			inv, err := p.PlanForCoordinator(ctx, c, []string{path}, true)
			if err != nil {
				t.Fatal(err)
			}
			if skipped, err := c.SkippedSource(path, ingest.ConsumerUsage); err != nil || skipped {
				t.Fatalf("promoted plan skipped: %v", err)
			}
			switch scenario {
			case "newer-before-read":
				markUsagePlanReplay(t, s, path, ingest.ReasonTakeover)
			case "newer-before-commit":
				s.afterSourceReduced = func(string) { markUsagePlanReplay(t, s, path, ingest.ReasonTakeover) }
			}
			c.Start(ctx)
			_, err = s.ScanInventory(ctx, inv)
			if scenario == "newer-before-read" || scenario == "newer-before-commit" {
				if !ingest.NeedsRetry(err) || identityCount(t, s, "SELECT count(*) FROM usage_replay_pending WHERE generation>?", generation.SourceGeneration) != 1 {
					t.Fatalf("lost newer replay: %v", err)
				}
				if err := s.Store.FinishInventory(ctx, "promote", "complete"); !errors.Is(err, store.ErrCoverageIncomplete) {
					t.Fatalf("stale replay certified: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var bytes int64
			for _, count := range metrics.Counts() {
				if count.Key == "read_bytes" {
					bytes = count.Value
				}
			}
			if bytes != inv.Entries[0].Size || bytes == 0 {
				t.Fatalf("shared replay read %d of %d", bytes, inv.Entries[0].Size)
			}
			if err = s.FinalizeInventory(ctx, p.Inventory, nil); err != nil {
				t.Fatal(err)
			}
			if err = s.Store.FinishInventory(ctx, "promote", "complete"); err != nil {
				t.Fatal(err)
			}
			got, err := s.Store.ReadSourceCoverage(ctx)
			if err != nil || got.State != "complete" || got.Sources != 1 || got.Committed != 1 || identityCount(t, s, "SELECT count(*) FROM usage_replay_pending") != 0 || identityCount(t, s, "SELECT count(*) FROM usage_events") != 1 {
				t.Fatalf("replay coverage %+v: %v", got, err)
			}
		})
	}
}
