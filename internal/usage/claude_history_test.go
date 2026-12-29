package usage

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/sourceid"
)

func TestClaudeCompactUpgradeClosesTheOrdinaryIndex(t *testing.T) {
	for _, scenario := range []string{"unchanged-v16", "append-v16", "late-sidecar-v17", "unknown-format", "empty-store", "rebuild"} {
		t.Run(scenario, func(t *testing.T) {
			s := identityService(t)
			archive := claudeProjectPath(s, "zz-imported.jsonl")
			unrelated := claudeProjectPath(s, "unrelated.jsonl")
			record := claudeRecordPath(s, "s")
			old := claudeLine{"s", "m1", "r1", 5, 1}
			writeSource(t, archive, old.String(), claudeLine{"other", "m0", "r0", 1, 1}.String())
			writeSource(t, unrelated, claudeLine{"unrelated", "m1", "r1", 2, 1}.String())
			prior := 0
			if scenario != "empty-store" && scenario != "rebuild" {
				scanFacts(t, s)
				prior = identityCount(t, s, claudeUsageTotal)
				forgetClaudeRequests(t, s)
			}
			if scenario == "append-v16" {
				appendSource(t, archive, claudeLine{"other", "m2", "r2", 3, 2}.String())
			}
			if scenario == "late-sidecar-v17" {
				identityExec(t, s, "UPDATE usage_source_files SET parser_version=17")
			}
			if scenario == "unknown-format" {
				identityExec(t, s, "UPDATE usage_source_files SET format_id='unknown-claude-format' WHERE path=?", archive)
			}
			call := claudeCall{session: "s", request: "r2", output: 7, at: "2026-12-21T01:00:00Z"}
			writeSource(t, record, claudeCall{session: "s", request: "r1", output: 5}.String(), call.String())
			reads := countBodyReads(s)
			s.ReduceWorkers = 4
			if scenario == "rebuild" {
				rebuildUsage(t, s)
			} else {
				inventory, err := s.Inventory(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if _, err := s.ScanInventory(t.Context(), inventory); err != nil {
					t.Fatal(err)
				}
				if scenario == "unchanged-v16" || scenario == "append-v16" || scenario == "late-sidecar-v17" {
					info, err := os.Stat(archive)
					if err != nil {
						t.Fatal(err)
					}
					if got := inventory.ClaudeDependencyBodyBytes(); got != info.Size() {
						t.Fatalf("targeted bytes = %d, want one archive body of %d", got, info.Size())
					}
				}
			}
			if paths := reads.take(); countPath(paths, archive) != 1 || countPath(paths, record) != 1 ||
				prior != 0 && slices.Contains(paths, unrelated) {
				t.Fatalf("body reads = %v", paths)
			}
			if scenario == "unchanged-v16" || scenario == "append-v16" {
				const revision = "SELECT parser_version FROM usage_source_files WHERE path=?"
				if got := identityCount(t, s, revision, archive); got != 17 {
					t.Fatalf("dependency checkpoint revision = %d, want 17", got)
				}
				if got := identityCount(t, s, revision, unrelated); got != 16 {
					t.Fatalf("unrelated checkpoint revision = %d, want 16", got)
				}
			}
			if sum := identityCount(t, s, claudeUsageTotal); sum <= prior {
				t.Fatalf("usage = %d, earlier %d", sum, prior)
			}
			assertCounts(t, s, map[string]int{
				claudePendingTotal: 0,
				`SELECT count(*) FROM usage_events WHERE client='claude' AND session_id='s'`:                        2,
				`SELECT count(*) FROM usage_events WHERE event_key='claude:s:m1'`:                                   1,
				`SELECT count(*) FROM usage_correction_evidence WHERE kind='alias' AND canonical_key='claude:s:m1'`: 1,
				`SELECT count(*) FROM usage_replay_pending WHERE client='claude'`:                                   0,
			})
			if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE event_key=? AND session_id='s' AND substr(event_at,1,10)='2026-12-21' AND model='claude-opus-5-5' AND output_tokens=7`, call.key(t)); n != 1 {
				t.Fatal("missing the independently expected next-day compact usage")
			}
			assertClaudeStable(t, s)
		})
	}
}

// The path now contains a third generation, so restoring A must not require
// restoring B. An unnumbered B still blocks only the ambiguous compact entry.
func TestClaudeCompactUpgradeRestoresOneDetachedGeneration(t *testing.T) {
	for _, scenario := range []struct {
		requestB    string
		interrupted bool
	}{{"rB", false}, {"", false}, {"rB", true}} {
		name := "B=" + scenario.requestB
		if scenario.interrupted {
			name += "/restart"
		}
		t.Run(name, func(t *testing.T) {
			requestB := scenario.requestB
			s := identityService(t)
			original := claudeProjectPath(s, "history.jsonl")
			record := claudeRecordPath(s, "s")
			writeSource(t, original, claudeLine{"s", "a", "", 5, 1}.String())
			scanFacts(t, s)
			forgetClaudeRequests(t, s)
			writeSource(t, original, claudeLine{"s", "b", requestB, 7, 2}.String())
			scanFacts(t, s)
			writeSource(t, original, claudeLine{"s", "c", "rC", 9, 3}.String())
			scanFacts(t, s)
			waiting := claudeCall{session: "s", request: "rX", output: 11}
			independent := claudeCall{session: "other", request: "rY", output: 4}
			writeSource(t, record, waiting.String(), claudeCall{session: "s", request: "rC", output: 9}.String())
			writeSource(t, claudeRecordPath(s, "other"), independent.String())
			scanFacts(t, s)
			assertCounts(t, s, map[string]int{claudeUsageTotal: 85, claudePendingTotal: 1})
			restore := claudeProjectPath(s, "renamed-only-a.jsonl")
			writeSource(t, restore, claudeLine{"s", "a", "rA", 5, 1}.String())
			if scenario.interrupted {
				plan, err := s.PlanSources(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if err := s.RegisterClaudeHistory(t.Context(), plan.Inventory); err != nil {
					t.Fatal(err)
				}
				prerequisite, err := plan.Batch([]string{restore}, true)
				if err != nil {
					t.Fatal(err)
				}
				s.CoverageBatch = true
				if _, err := s.ScanInventory(t.Context(), prerequisite); err != nil {
					t.Fatal(err)
				}
				assertCounts(t, s, map[string]int{claudeUsageTotal: 85, claudePendingTotal: 1})
				if n := identityCount(t, s, `SELECT count(*) FROM usage_replay_pending WHERE target_kind='source' AND target_key=?`, record); n != 1 {
					t.Fatal("ordinary commit consumed the companion obligation")
				}
				canceled, cancel := context.WithCancel(t.Context())
				cancel()
				batch, err := plan.Batch([]string{record}, false)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := s.ScanInventory(canceled, batch); !errors.Is(err, context.Canceled) {
					t.Fatalf("companion scan after cancellation: %v", err)
				}
				s = reopenIdentityService(t, s)
			}
			reads := countBodyReads(s)
			changes := scanFacts(t, s)
			if state := sessionEvidence(t, s, "s")["a"]; state.Request != claudeRequestKnown {
				t.Fatalf("restored evidence = %+v", state)
			}
			if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE event_key='claude:s:b' AND source_path GLOB 'detached:claude:*'`); n != 1 {
				t.Fatal("B did not stay detached")
			}
			if requestB == "" {
				assertCounts(t, s, map[string]int{claudeUsageTotal: 85, claudePendingTotal: 1})
				if changes["imported"] != 0 {
					t.Fatalf("the unnumbered B still overlaps: %v", changes)
				}
				reads.take()
				scanFacts(t, s)
				if paths := reads.take(); len(paths) != 0 {
					t.Fatalf("same-generation pending recheck repeated: %v", paths)
				}
			} else {
				assertCounts(t, s, map[string]int{claudeUsageTotal: 111, claudePendingTotal: 0})
				if paths := reads.take(); countPath(paths, record) != 1 || changes["imported"] != 1 {
					t.Fatalf("recovered source reads = %v, %v", paths, changes)
				}
			}
			checkClaudeLedger(t, s)
		})
	}
}

func TestClaudeCompactRebuildCommitsOrdinaryBeforeCompanion(t *testing.T) {
	s := identityService(t)
	record := claudeRecordPath(s, "s")
	transcript := claudeProjectPath(s, "A.jsonl") // A reverse path walk would see the companion first.
	writeSource(t, transcript, claudeLine{"s", "bare", "", 1, 1}.String())
	writeSource(t, record, claudeCall{session: "s", request: "r1", output: 5}.String())
	rebuildUsage(t, s)
	if got := tableRows(t, s, `SELECT event_key FROM usage_events`); len(got) != 1 || !strings.Contains(got[0], "claude:s:bare") {
		t.Fatalf("reverse rebuild booked %v", got)
	}
	assertCounts(t, s, map[string]int{claudeUsageTotal: 16, claudePendingTotal: 1})
}

func TestClaudeCompactUpgradeFourPathsAgreeByDaySessionAndModel(t *testing.T) {
	const totals = `SELECT printf('%s,%s,%s,%d,%d,%d,%d,%d',
	  substr(event_at,1,10),session_id,model,count(*),
	  sum(input_tokens),sum(output_tokens),sum(cache_read_tokens),sum(cache_creation_tokens))
	  FROM usage_events WHERE client='claude' GROUP BY substr(event_at,1,10),session_id,model`
	for _, path := range []string{"upgrade", "fresh", "append", "repeated-rebuild", "restored-upgrade"} {
		t.Run(path, func(t *testing.T) {
			s := identityService(t)
			ordinary := claudeProjectPath(s, "moved-transcript.jsonl")
			record := claudeRecordPath(s, "s")
			message := claudeLine{"s", "m", "r1", 5, 1}.String()
			message = strings.ReplaceAll(message, "claude-opus-5-5", "claude-sonnet-4-6")
			overlap := claudeCall{session: "s", request: "r1", output: 5}.String()
			overlap = strings.ReplaceAll(overlap, "claude-opus-5-5", "claude-sonnet-4-6")
			independent := claudeCall{session: "s", request: "r2", output: 7, at: "2026-12-21T00:01:00Z"}.String()
			writeSource(t, ordinary, message)
			switch path {
			case "upgrade", "restored-upgrade":
				scanFacts(t, s)
				forgetClaudeRequests(t, s)
				if path == "restored-upgrade" {
					s = restoreClaudeBackup(t, s)
					moved := filepath.Join(filepath.Dir(ordinary), "renamed-after-restore.jsonl")
					writeSource(t, moved, message)
					if err := os.Remove(ordinary); err != nil {
						t.Fatal(err)
					}
				}
				writeSource(t, record, overlap, independent)
				if delta := scanFacts(t, s); delta["imported"] != 1 {
					t.Fatalf("upgrade delta = %v", delta)
				}
			case "append":
				writeSource(t, record, overlap)
				scanFacts(t, s)
				appendSource(t, record, independent)
				if delta := scanFacts(t, s); delta["imported"] != 1 {
					t.Fatalf("append delta = %v", delta)
				}
			case "repeated-rebuild":
				writeSource(t, record, overlap, independent)
				rebuildUsage(t, s)
				assertNoUsageChange(t, rebuildUsage(t, s))
			default:
				writeSource(t, record, overlap, independent)
				scanFacts(t, s)
			}
			want := []string{"2026-12-20,s,claude-sonnet-4-6,1,10,5,3,2", "2026-12-21,s,claude-opus-5-5,1,10,7,3,2"}
			got := tableRows(t, s, totals)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("daily client usage = %v, want %v", got, want)
			}
			checkClaudeLedger(t, s)
		})
	}
}

func TestClaudeCompactUpgradeWaitsForOutOfOrderReducers(t *testing.T) {
	s := identityService(t)
	s.ReduceWorkers = 4
	first := claudeProjectPath(s, "A.jsonl")
	late := claudeProjectPath(s, "zz-imported.jsonl")
	record := claudeRecordPath(s, "s")
	writeSource(t, first, claudeLine{"unrelated", "a", "r", 1, 1}.String())
	writeSource(t, late, claudeLine{"s", "bare", "", 5, 1}.String())
	writeSource(t, record, claudeCall{session: "s", request: "r1", output: 5}.String())
	reducedLate := make(chan struct{})
	s.afterSourceReduced = func(path string) {
		switch path {
		case first:
			select {
			case <-reducedLate:
			case <-time.After(10 * time.Second):
				t.Error("later transcript did not finish reducing first")
			}
		case late:
			close(reducedLate)
		}
	}
	scanFacts(t, s)
	assertCounts(t, s, map[string]int{claudeUsageTotal: 36, claudePendingTotal: 1,
		`SELECT count(*) FROM usage_events WHERE event_key='claude:s:bare'`:      1,
		`SELECT count(*) FROM usage_events WHERE event_key GLOB 'claude-call:*'`: 0})
}

func TestClaudeCompactUpgradeKeepsHeldBatchInFinalizer(t *testing.T) {
	owner := identityService(t)
	record := claudeRecordPath(owner, "s")
	writeSource(t, record, claudeCall{session: "s", request: "r1", output: 5}.String())
	plan, err := owner.PlanSources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	batch, err := plan.Batch([]string{record}, true)
	if err != nil {
		t.Fatal(err)
	}
	writer := New(owner.Store, owner.Home)
	writer.CoverageBatch = true
	writer.Admission = func(_ context.Context, _ *sql.Tx, claim SourceClaim) (SourceAdmission, error) {
		if claim.Key.Kind != sourceid.Sidecar {
			t.Errorf("expected a companion claim, got %v", claim.Key)
		}
		return HoldSource, nil
	}
	if _, err := writer.ScanInventory(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	owner.MergeHeldSources(writer)
	if err := owner.FinalizeInventory(t.Context(), plan.Inventory, nil); err != nil {
		t.Fatal(err)
	}
	assertCounts(t, owner, map[string]int{
		`SELECT count(*) FROM settings WHERE key='watch.fingerprint.usage'`: 0,
		`SELECT count(*) FROM usage_source_files`:                           0,
	})
	if changes := scanFacts(t, owner); changes["imported"] != 1 {
		t.Fatalf("successor did not process the held companion: %v", changes)
	}
}

func TestClaudeCompactUpgradeKeepsAnUnrelatedLegacyAppendIncremental(t *testing.T) {
	s := identityService(t)
	ordinary := claudeProjectPath(s, "unrelated.jsonl")
	writeSource(t, ordinary, claudeLine{"other", "m1", "r1", 3, 1}.String())
	scanFacts(t, s)
	forgetClaudeRequests(t, s)
	appendSource(t, ordinary, claudeLine{"other", "m2", "", 4, 2}.String())
	record := claudeRecordPath(s, "s")
	writeSource(t, record, claudeCall{session: "s", request: "r1", output: 5}.String())
	inventory, err := s.Inventory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if changes, err := s.ScanInventory(t.Context(), inventory); err != nil || changes["imported"] != 2 {
		t.Fatalf("incremental changes = %v, %v", changes, err)
	}
	if bytes := inventory.ClaudeDependencyBodyBytes(); bytes != 0 {
		t.Fatalf("unrelated append caused %d targeted bytes", bytes)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_claude_requests WHERE event_key='claude:other:m1'`); n != 0 {
		t.Fatal("the old unrelated prefix was unexpectedly rebuilt")
	}
	assertCounts(t, s, map[string]int{claudeUsageTotal: 57, claudePendingTotal: 0})
}

// A listed ordinary transcript that only appends an unrelated session in this
// round still belongs to its prior target session. Mutating it on disk before
// the companion batch commits must hold the companion rather than admit it.
func TestClaudeCompactUpgradeObserveAppendInheritsPriorSessions(t *testing.T) {
	s := identityService(t)
	transcript := claudeProjectPath(s, "mixed.jsonl")
	record := claudeRecordPath(s, "s")
	writeSource(t, transcript, claudeLine{"s", "m1", "r1", 5, 1}.String())
	scanFacts(t, s)
	if n := identityCount(t, s, `SELECT count(*) FROM usage_claude_request_sources WHERE path=?`, transcript); n != 1 {
		t.Fatal("ordinary transcript was not listed after initial full scan")
	}

	// Append only an unrelated session so the transcript is read incrementally
	// (full == false), while a new companion arrives for the prior session "s".
	appendSource(t, transcript, claudeLine{"other", "m2", "r2", 3, 2}.String())
	call := claudeCall{session: "s", request: "rX", output: 7}
	writeSource(t, record, call.String())

	plan, err := s.PlanSources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RegisterClaudeHistory(t.Context(), plan.Inventory); err != nil {
		t.Fatal(err)
	}

	batch1, err := plan.Batch([]string{transcript}, true)
	if err != nil {
		t.Fatal(err)
	}
	s.CoverageBatch = true
	if changes, err := s.ScanInventory(t.Context(), batch1); err != nil || changes["imported"] != 1 {
		t.Fatalf("incremental transcript batch = %v, %v", changes, err)
	}
	if bytes := plan.Inventory.ClaudeDependencyBodyBytes(); bytes != 0 {
		t.Fatalf("listed incremental append caused %d targeted full-read bytes", bytes)
	}

	// Mutate the transcript on disk before the companion batch commits.
	appendSource(t, transcript, claudeLine{"s", "m3", "rX", 7, 3}.String())

	batch2, err := plan.Batch([]string{record}, false)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := s.ScanInventory(t.Context(), batch2)
	if err != nil {
		t.Fatalf("companion batch failed: %v", err)
	}
	if changes["imported"] != 0 {
		t.Fatalf("companion admitted despite disk mutation of prior-session transcript: %v", changes)
	}
	if claudeEventCount(t, s, call.key(t)) != 0 {
		t.Fatal("companion call was counted after its prior-session transcript mutated on disk")
	}
	if !slices.Contains(s.HeldSources(), record) {
		t.Fatalf("held sources = %v, want %q", s.HeldSources(), record)
	}
	if ready, err := s.CheckClaudeHistory(t.Context(), plan.Inventory); err != nil || ready {
		t.Fatalf("CheckClaudeHistory = %v, %v; want false after prior-session transcript mutated", ready, err)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_replay_pending WHERE target_kind='source' AND target_key=?`, record); n != 1 {
		t.Fatalf("companion replay obligation = %d, want 1", n)
	}
	if n := identityCount(t, s, `SELECT count(*) FROM usage_source_files WHERE path=?`, record); n != 0 {
		t.Fatalf("held companion unexpectedly committed a checkpoint (%d)", n)
	}

	// The next round sees the mutated transcript and settles the request under
	// the ordinary assistant message without duplicating usage.
	s.CoverageBatch = false
	s.held = nil
	scanFacts(t, s)
	assertCounts(t, s, map[string]int{
		`SELECT count(*) FROM usage_events`:                                      3,
		`SELECT count(*) FROM usage_events WHERE event_key='claude:s:m3'`:        1,
		`SELECT count(*) FROM usage_events WHERE event_key GLOB 'claude-call:*'`: 0,
		`SELECT count(*) FROM usage_replay_pending WHERE client='claude'`:        0,
		claudePendingTotal: 0,
		`SELECT count(*) FROM usage_claude_requests WHERE session_id='s' AND owner='assistant'`: 2,
	})
	assertClaudeStable(t, s)
}
