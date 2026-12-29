package usage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

func parityOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Compare individual charges. Equal sums can hide a duplicate and an omission.
func parityCharges(t *testing.T, s *Service, want ...int) {
	t.Helper()
	got := tableRows(t, s, "SELECT input_tokens FROM usage_events ORDER BY input_tokens")
	expected := make([]string, len(want))
	for i, v := range want {
		expected[i] = fmt.Sprint(v)
	}
	slices.Sort(expected)
	if !slices.Equal(got, expected) {
		t.Errorf("charges %v want %v; rows %v", got, want, tableRows(t, s, "SELECT printf('%s=%d',event_id,input_tokens) FROM usage_events"))
	}
}

func TestUpgradeParityRetention(t *testing.T) {
	for _, client := range []string{"codex", "claude", "antigravity"} {
		t.Run(client, func(t *testing.T) {
			s := identityService(t)
			var path, copyPath, body, prefix string
			switch client {
			case "codex":
				path = treePath(s, "original")
				copyPath = treePath(s, "copy")
				prefix = rolloutMeta(childThread)
				body = prefix + rolloutUsage(childThread, 1, 10, "one")
			case "claude":
				path = filepath.Join(s.Home, ".claude", "projects", "p", "original.jsonl")
				copyPath = filepath.Join(filepath.Dir(path), "copy.jsonl")
				prefix = `{"type":"user","sessionId":"s1","message":{"role":"user","content":"first"}}` + "\n"
				body = prefix + claudeUsageLine
			case "antigravity":
				parityOK(t, os.MkdirAll(s.Home, 0700))
				roots := fixture.Roots(t, s.Home)
				for _, root := range roots[:2] {
					fixture.Row(t, fixture.Summary(t, root, false), "same", "", "fixture")
				}
				prefix = `{"type":"CHECKPOINT","step_index":0}` + "\n"
				body = prefix + fixture.Planner(1, 10, "")
				path = fixture.Log(t, roots[0], "same", platform.AntigravityPrimaryLog, body)
				copyPath = filepath.Join(roots[1], strings.TrimPrefix(path, roots[0]))
			}
			writeRolloutBytes(t, path, []byte(body))
			scanFacts(t, s)
			parityCharges(t, s, 10)
			keys := tableRows(t, s, "SELECT event_key FROM usage_events")
			assertHistory := func() {
				t.Helper()
				parityCharges(t, s, 10)
				if got := tableRows(t, s, "SELECT event_key FROM usage_events"); !slices.Equal(got, keys) {
					t.Fatalf("keys %v -> %v", keys, got)
				}
			}
			verify := func() { t.Helper(); scanFacts(t, s); assertHistory() }
			if client == "codex" || client == "claude" {
				writeRolloutBytes(t, path, []byte("{}\n"))
				_, err := s.Scan(t.Context())
				issues := ingest.SourceIssues(err, s.Home)
				if len(issues) != 1 || issues[0].Reason != ingest.ReasonSourceFormatUnrecognized {
					t.Fatalf("unrecognized replacement: %v, issues %+v", err, issues)
				}
				assertHistory()
				parityOK(t, os.Remove(path))
				verify()
				writeRolloutBytes(t, path, []byte(body))
				verify()
			}

			writeRolloutBytes(t, path, []byte(prefix))
			verify()
			writeRolloutBytes(t, path, []byte(body))
			verify()
			away := filepath.Join(s.Home, "outside")
			parityOK(t, os.Rename(path, away))
			verify()
			parityOK(t, os.Rename(away, path))
			verify()
			writeRolloutBytes(t, copyPath, []byte(body))
			verify()
			parityOK(t, os.Remove(path))
			verify()
			parityOK(t, os.Remove(copyPath))
			verify()
			writeRolloutBytes(t, path, []byte(body))
			verify()
			verify()
		})
	}
}

// Scan through an accepted inventory so that the product, not the test,
// decides whether the accounting evidence permits complete coverage.
func parityGapScan(t *testing.T, s *Service, id, oldKey string, pendingInput int) {
	t.Helper()
	ctx := t.Context()
	inv, err := s.Inventory(ctx)
	parityOK(t, err)
	if len(inv.Entries) != 1 {
		t.Fatalf("inventory has %d sources", len(inv.Entries))
	}
	e := inv.Entries[0]
	generation, err := s.Store.DerivedSnapshotGeneration(ctx)
	parityOK(t, err)
	at := time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC)
	parityOK(t, s.Store.AcceptInventory(ctx, id, generation.Epoch, []store.InventorySource{{Path: e.Path, Identity: e.Identity, End: e.Size}}, at))
	s.CoverageInventoryID = id
	_, err = s.ScanInventory(ctx, inv)
	s.CoverageInventoryID = ""
	parityOK(t, err)
	seal, err := s.Store.FinishUsageForSettlement(ctx, id, false)
	parityOK(t, err)
	_, err, coverageErr := s.Store.SettleUsageInventory(ctx, seal, at, time.Minute)
	parityOK(t, err)
	parityOK(t, coverageErr)
	coverage, err := s.Store.ReadSourceCoverage(ctx)
	parityOK(t, err)
	diag, err := s.Diagnose(ctx)
	parityOK(t, err)
	conflicts := diag["usage_evidence_conflict"]
	want, committed := "complete", 1
	if pendingInput > 0 {
		want, committed = "partial", 0
		if conflicts != 1 || identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence
 WHERE kind='pending' AND client='codex' AND source_path=? AND json_extract(candidate_json,'$.Input')=?
 AND json_array_length(old_keys)=1 AND json_extract(old_keys,'$[0]')=?`, e.Path, pendingInput, oldKey) != 1 {
			t.Fatalf("%s: want one pending charge of %d linked only to K2, conflicts=%v", id, pendingInput, conflicts)
		}
	} else if conflicts != nil {
		t.Fatalf("%s: unexpected conflict diagnostic %v", id, conflicts)
	}
	if coverage.InventoryID != id || coverage.State != want || coverage.Sources != 1 || coverage.Committed != committed {
		t.Fatalf("%s: coverage %+v, want %s with %d committed", id, coverage, want, committed)
	}
}

func TestUpgradeParityGap(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		delay, withLast       bool
		k3, pendingInput, sum int
	}{
		{"delay=false", false, false, 3, 4, 19},
		// K3 reports 3 but the cumulative delta is 17-10=7. Hold all 7
		// against K2 and count only K1, retained K2 and K4 (10+4+2).
		{"same_round_with_last", false, true, 0, 7, 16},
		// Known limitation: after an intervening truncation scan the retained
		// K2=4 is counted again in 14-10 or in 17-10. Both end at 23, not 19.
		{"delay=true", true, false, 3, 0, 23},
		{"known_limit_with_last", true, true, 7, 0, 23},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identityService(t)
			p := treePath(s, "gap")
			pair := func(id string, last, total int64) []string {
				return []string{treeContext(t, id, id, "gpt-5.4"), treeLegacy(t, treeTokens(last, 0, 0), treeTokens(total, 0, 0))}
			}
			first := append([]string{treeMeta(t, treeParent, treeParent, nil)}, pair("k1", 10, 10)...)
			writeSource(t, p, append(slices.Clone(first), pair("k2", 4, 14)...)...)
			scanFacts(t, s)
			parityCharges(t, s, 4, 10)
			var old string
			parityOK(t, s.Store.DB.QueryRow("SELECT event_key FROM usage_events WHERE event_id='k2' AND input_tokens=4").Scan(&old))
			if tc.delay {
				writeSource(t, p, first...)
				scanFacts(t, s)
				parityCharges(t, s, 4, 10)
			}
			var suffix []string
			if !tc.withLast {
				suffix = []string{treeContext(t, "gap", "gap", "gpt-5.4"), treeJSON(t, treeAt, "event_msg", map[string]any{"type": "token_count", "info": map[string]any{"total_token_usage": treeTokens(14, 0, 0)}})}
			}
			suffix = append(suffix, pair("k3", 3, 17)...)
			if tc.delay {
				appendSource(t, p, suffix...)
			} else {
				writeSource(t, p, append(first, suffix...)...)
			}
			want := []int{10, 4}
			if tc.k3 != 0 {
				want = append(want, tc.k3)
			}
			if tc.delay && !tc.withLast {
				want = append(want, 4)
			}
			parityGapScan(t, s, "k3", old, tc.pendingInput)
			parityCharges(t, s, want...)
			appendSource(t, p, pair("k4", 2, 19)...)
			want = append(want, 2)
			for _, id := range []string{"k4", "unchanged"} {
				parityGapScan(t, s, id, old, tc.pendingInput)
				parityCharges(t, s, want...)
				if sum := identityCount(t, s, "SELECT sum(input_tokens) FROM usage_events"); sum != tc.sum {
					t.Fatalf("%s: got %d want %d", id, sum, tc.sum)
				}
			}
			for id, n := range map[string]int{"k1": 10, "k2": 4, "k3": tc.k3, "k4": 2} {
				if n == 0 {
					if identityCount(t, s, "SELECT count(*) FROM usage_events WHERE event_id=?", id) != 0 {
						t.Fatalf("pending %s was charged", id)
					}
					continue
				}
				if identityCount(t, s, "SELECT count(*) FROM usage_events WHERE event_id=? AND input_tokens=?", id, n) != 1 {
					t.Fatalf("want exactly one %s=%d", id, n)
				}
			}
			if tc.delay && !tc.withLast && identityCount(t, s, "SELECT count(*) FROM usage_events WHERE event_id='gap' AND input_tokens=4") != 1 {
				t.Fatal("missing known cross-round gap charge")
			}
		})
	}
}

func TestUpgradeParityProof(t *testing.T) {
	root := t.TempDir()
	s := openIdentityService(t, root)
	path := treePath(s, "proof")
	meta, turn := treeMeta(t, treeParent, treeParent, nil), treeContext(t, "a", "a", "gpt-5.4")
	u := treeTokens(10, 0, 1)
	legacy := treeLegacy(t, u, u)
	native := treeUsage(t, treeParent, treeParent, "a", "a", "proof-response", "gpt-5.4", u, u)
	writeSource(t, path, meta, turn, legacy)
	scanFacts(t, s)
	parityCharges(t, s, 10)
	old := tableRows(t, s, "SELECT event_key FROM usage_events")[0]
	writeSource(t, path, meta, turn, native)
	scanFacts(t, s)
	pending := func() {
		t.Helper()
		parityCharges(t, s, 10)
		if identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence WHERE kind='pending' AND source_path=?`, path) != 1 || identityCount(t, s, `SELECT count(*) FROM usage_events WHERE event_key=?`, old) != 1 {
			t.Fatal("unproved replacement changed ledger or lost pending")
		}
	}
	pending()
	for i := 0; i < 2; i++ {
		if i == 1 {
			parityOK(t, s.Store.Close())
			s = openIdentityService(t, root)
		}
		open := s.Open
		reads := 0
		s.Open = func(path string) (SourceFile, error) { reads++; return os.Open(path) }
		scanFacts(t, s)
		s.Open = open
		if reads != 0 {
			t.Fatalf("stable pending source opened %d times", reads)
		}
		pending()
	}
	appendSource(t, path, legacy)
	identityExec(t, s, `CREATE TRIGGER reject_mapping BEFORE INSERT ON usage_correction_evidence WHEN NEW.kind='alias' BEGIN SELECT RAISE(ABORT,'mapping refused'); END`)
	if _, err := s.Scan(t.Context()); err == nil || !strings.Contains(err.Error(), "mapping refused") {
		t.Fatalf("mapping error: %v", err)
	}
	pending()
	identityExec(t, s, "DROP TRIGGER reject_mapping")
	scanFacts(t, s)
	parityCharges(t, s, 10)
	if identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence a JOIN usage_events e ON e.event_key=a.canonical_key WHERE a.kind='alias' AND a.evidence_key=? AND e.event_key<>?`, old, old) != 1 || identityCount(t, s, "SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'") != 0 {
		t.Fatal("late double-write did not resolve to one new key")
	}
	writeSource(t, path, meta, turn, legacy)
	scanFacts(t, s)
	parityCharges(t, s, 10)
}

func TestUpgradeParityTransfer(t *testing.T) {
	for _, fault := range []string{"source_changed", "read", "cancel", "before_commit", "after_commit"} {
		t.Run(fault, func(t *testing.T) {
			root := t.TempDir()
			s := openIdentityService(t, root)
			a, b := treePath(s, "a"), filepath.Join(s.Home, ".codex", "archived_sessions", "b.jsonl")
			body := []byte(rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "one"))
			writeRolloutBytes(t, a, body)
			scanFacts(t, s)
			parityCharges(t, s, 10)
			key := tableRows(t, s, "SELECT event_key FROM usage_events")[0]
			writeRolloutBytes(t, b, body)
			parityOK(t, os.Remove(a))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			inventory, err := s.Inventory(ctx)
			parityOK(t, err)
			switch fault {
			case "source_changed":
				parityOK(t, os.Remove(b))
				writeRolloutBytes(t, b, []byte(rolloutMeta(childThread)))
			case "read":
				s.Open = func(string) (SourceFile, error) { return nil, os.ErrPermission }
			case "cancel":
				s.Open = func(path string) (SourceFile, error) { cancel(); return os.Open(path) }
			case "before_commit":
				identityExec(t, s, `CREATE TRIGGER stop_commit BEFORE INSERT ON usage_source_files BEGIN SELECT RAISE(ABORT,'stop commit'); END`)
			}
			_, err = s.ScanInventory(ctx, inventory)
			switch fault {
			case "after_commit":
				parityOK(t, err)
			case "before_commit":
				if err == nil || !strings.Contains(err.Error(), "stop commit") {
					t.Fatalf("checkpoint: %v", err)
				}
				identityExec(t, s, "DROP TRIGGER stop_commit")
			case "source_changed":
				if !errors.Is(err, errUsageSourceChanged) {
					t.Fatalf("generation: %v", err)
				}
			case "cancel":
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancel: %v", err)
				}
			case "read":
				if !ingest.IsSourceReadError(err) {
					t.Fatalf("read: %v", err)
				}
			}
			verify := func(owner bool) {
				t.Helper()
				parityCharges(t, s, 10)
				if identityCount(t, s, "SELECT count(*) FROM usage_events WHERE event_key=?", key) != 1 || (identityCount(t, s, "SELECT count(*) FROM usage_events WHERE source_path=?", b) == 1) != owner {
					t.Fatalf("unexpected owner or key: %v", tableRows(t, s, "SELECT event_key,source_path FROM usage_events"))
				}
			}
			verify(fault == "after_commit")
			if fault == "source_changed" {
				writeRolloutBytes(t, b, body)
			}
			parityOK(t, s.Store.Close())
			s = openIdentityService(t, root)
			scanFacts(t, s)
			verify(true)
			scanFacts(t, s)
			verify(true)
		})
	}
}

func TestUpgradeParityOpenCode(t *testing.T) {
	for _, size := range []int{1, 100} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			f := newPagesFixture(t)
			a, b := historyRecord("a", 10, 1, "a"), historyRecord("b", 4, 2, "b")
			f.sessions["s"] = []LogicalHistoryRecord{a, b}
			initial := f.round("initial", "")
			f.sweepMember(initial, "s", size)
			f.finish(initial)
			prior := "initial"
			for i, records := range [][]LogicalHistoryRecord{{a, b}, {a}, {a, b}, {a, b}} {
				sweep := fmt.Sprintf("sweep-%d", i+1)
				f.sessions["s"] = records
				r := f.round(sweep, prior)
				prior = sweep
				f.roster(r, 0)
				f.sweepMember(r, "s", size)
				total, retained := 14, 0
				if i == 1 {
					total, retained = 10, 4
				}
				f.finalize(r, "s", currentView{name: sweep, total: int64(total), records: currentRecords(records...)})
				f.finish(r)
				f.shows(fmt.Sprintf("s current %d %d %d", total, total, retained))
				f.total(14)
				if f.count("SELECT count(*) FROM usage_events WHERE (event_key='opencode:a' AND input_tokens=10 OR event_key='opencode:b' AND input_tokens=4) AND source_path NOT LIKE 'detached:%'") != 2 {
					t.Fatal("lost original message keys")
				}
				f.open()
			}
		})
	}
}

func TestUpgradeParityPending(t *testing.T) {
	s := identityService(t)
	ctx := t.Context()
	path := treePath(s, "pending")
	meta := treeMeta(t, treeParent, treeParent, nil)
	turn := func(id string) string { return treeContext(t, id, id, "gpt-5.4") }
	row := func(n, sum int64) string { return treeLegacy(t, treeTokens(n, 0, 0), treeTokens(sum, 0, 0)) }
	writeSource(t, path, meta, turn("a"), row(10, 10), turn("b"), row(4, 14))
	scanFacts(t, s)
	parityCharges(t, s, 4, 10)
	old := append(tableRows(t, s, "SELECT event_key FROM usage_events WHERE input_tokens=10"), tableRows(t, s, "SELECT event_key FROM usage_events WHERE input_tokens=4")...)
	prefix := []string{meta, turn("a"), row(11, 11), turn("c"), row(3, 14)}
	writeSource(t, path, append(slices.Clone(prefix), turn("a"), row(12, 26))...)
	scanFacts(t, s)
	parityCharges(t, s, 3, 4, 10)
	pending := func(n int) []store.PendingUsageEvidence {
		t.Helper()
		tx, err := s.Store.DB.BeginTx(ctx, nil)
		parityOK(t, err)
		defer tx.Rollback()
		rows, err := store.FindPendingUsageEvidence(ctx, tx, store.UsageEvidenceScope{Client: sourceid.Codex, Thread: treeParent, RangeEnd: 1 << 60}, old[0])
		parityOK(t, err)
		if len(rows) != n {
			t.Fatalf("shared candidates %+v, want %d", rows, n)
		}
		slices.SortFunc(rows, func(a, b store.PendingUsageEvidence) int { return int(a.Candidate.Input - b.Candidate.Input) })
		return rows
	}
	initial := pending(2)
	if initial[0].Candidate.Input != 11 || initial[1].Candidate.Input != 12 || !slices.Equal(initial[0].OldKeys, old[:1]) {
		t.Fatalf("wrong overlap: %+v", initial)
	}
	info, err := os.Stat(path)
	parityOK(t, err)
	if identityCount(t, s, "SELECT count(*) FROM usage_source_files WHERE path=? AND cursor=? AND size=?", path, info.Size(), info.Size()) != 1 {
		t.Fatal("independent charge and read boundary diverged")
	}
	// Exercise the evidence writer with a late association to the second
	// previously booked fact. An earlier reader still holds the old version.
	const inv = "parity-proof"
	var epoch int64
	parityOK(t, s.Store.DB.QueryRow("SELECT epoch FROM derived_snapshot_generation WHERE singleton=1").Scan(&epoch))
	parityOK(t, s.Store.AcceptInventory(ctx, inv, epoch, []store.InventorySource{{Path: path, Identity: "captured", End: info.Size()}}, time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)))
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	parityOK(t, err)
	defer tx.Rollback()
	late := initial[0]
	late.OldKeys = old
	parityOK(t, store.PutPendingUsageEvidence(ctx, tx, late))
	parityOK(t, store.CommitUsageSourceCoverage(ctx, tx, inv, path, "captured", "codex", info.Size(), info.Size()))
	parityOK(t, tx.Commit())
	coverage := func(state string) {
		t.Helper()
		if identityCount(t, s, "SELECT count(*) FROM source_domain_checkpoints WHERE inventory_id=? AND state=? AND committed_end=captured_end", inv, state) != 1 {
			t.Fatalf("expected %s coverage", state)
		}
	}
	coverage("failed")
	current := pending(2)
	if current[0].Version != initial[0].Version+1 || current[0].Key != initial[0].Key || !slices.Contains(current[0].OldKeys, old[1]) || current[1].Version != initial[1].Version {
		t.Fatalf("late association %+v", current)
	}
	tx, err = s.Store.DB.BeginTx(ctx, nil)
	parityOK(t, err)
	defer tx.Rollback()
	clear := func(p store.PendingUsageEvidence) error {
		return store.ClearPendingUsageEvidence(ctx, tx, sourceid.Codex, p.Key, p.Version)
	}
	parityOK(t, clear(current[1]))
	if err := clear(initial[0]); !errors.Is(err, store.ErrUsageEvidenceChanged) {
		t.Fatalf("stale delete: %v", err)
	}
	parityOK(t, tx.Rollback())
	pending(2)
	coverage("failed")
	tx, err = s.Store.DB.BeginTx(ctx, nil)
	parityOK(t, err)
	defer tx.Rollback()
	parityOK(t, clear(current[0]))
	parityOK(t, store.RefreshUsageEvidenceCoverage(ctx, tx, inv, sourceid.Codex, path))
	parityOK(t, tx.Commit())
	if left := pending(1)[0]; left.Key != initial[1].Key {
		t.Fatal("cleared wrong sibling")
	}
	coverage("failed")
	tx, err = s.Store.DB.BeginTx(ctx, nil)
	parityOK(t, err)
	defer tx.Rollback()
	parityOK(t, clear(current[1]))
	parityOK(t, tx.Commit())
	pending(0)
	coverage("failed")
	tx, err = s.Store.DB.BeginTx(ctx, nil)
	parityOK(t, err)
	defer tx.Rollback()
	parityOK(t, store.RefreshUsageEvidenceCoverage(ctx, tx, inv, sourceid.Codex, path))
	parityOK(t, tx.Commit())
	coverage("complete")
	parityCharges(t, s, 3, 4, 10)
}

func TestUpgradeParityTruncatedCandidate(t *testing.T) {
	s := identityService(t)
	ctx := t.Context()
	path := treePath(s, "truncated")
	meta := treeMeta(t, treeParent, treeParent, nil)
	a := treeContext(t, "a", "a", "gpt-5.4")
	row := func(n, sum int64) string { return treeLegacy(t, treeTokens(n, 0, 0), treeTokens(sum, 0, 0)) }
	writeSource(t, path, meta, a, row(10, 10))
	scanFacts(t, s)
	writeSource(t, path, meta, a, row(11, 11), a, row(12, 23))
	scanFacts(t, s)
	const q = "SELECT candidate_key,evidence_version FROM usage_correction_evidence WHERE kind='pending' ORDER BY range_start"
	before := tableRows(t, s, q)
	if len(before) != 2 {
		t.Fatalf("candidates %v", before)
	}
	check := func() {
		t.Helper()
		parityCharges(t, s, 10)
		if got := tableRows(t, s, q); !slices.Equal(got, before) {
			t.Fatalf("incomplete proof changed %v to %v", before, got)
		}
	}
	writeSource(t, path, meta, a, row(11, 11))
	plan, err := s.PlanSources(ctx)
	parityOK(t, err)
	batch, err := plan.Batch(nil, true)
	parityOK(t, err)
	s.CoverageBatch = true
	_, err = s.ScanInventory(ctx, batch)
	s.CoverageBatch = false
	parityOK(t, err)
	check()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = s.Scan(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	check()
	open := s.Open
	s.Open = func(string) (SourceFile, error) { return nil, os.ErrPermission }
	if _, err = s.Scan(ctx); !ingest.IsSourceReadError(err) {
		t.Fatalf("read failure: %v", err)
	}
	check()
	s.Open = open
	scanFacts(t, s)
	parityCharges(t, s, 10)
	if got := tableRows(t, s, q); len(got) != 1 || identityCount(t, s, `SELECT count(*) FROM usage_correction_evidence WHERE kind='pending' AND json_extract(candidate_json,'$.Input')=11`) != 1 {
		t.Fatalf("wrong candidate after truncation: %v", got)
	}
	writeSource(t, path, meta, a, row(10, 10))
	scanFacts(t, s)
	parityCharges(t, s, 10)
	if got := tableRows(t, s, q); len(got) != 0 {
		t.Fatalf("restored proof did not settle %v", got)
	}
}

func TestUpgradeParityConcurrentRevision(t *testing.T) {
	s := identityService(t)
	p := filepath.Join(s.Home, ".claude", "projects", "p", "stream.jsonl")
	first := strings.TrimSpace(claudeUsageLine)
	other := claudeOtherCall(first, "m2")
	writeSource(t, p, first, other)
	scanFacts(t, s)
	writeSource(t, p, first)
	inv, err := s.Inventory(t.Context())
	parityOK(t, err)
	revised := strings.NewReplacer("00:00:00Z", "00:00:02Z", `"output_tokens":1`, `"output_tokens":5`).Replace(first)
	// Revision arrives between capture and consumption of the shortened file.
	writeSource(t, p, revised)
	if _, err = s.ScanInventory(t.Context(), inv); !errors.Is(err, errUsageSourceChanged) {
		t.Fatalf("stale rewrite: %v", err)
	}
	parityCharges(t, s, 10, 10)
	if identityCount(t, s, "SELECT sum(output_tokens) FROM usage_events") != 2 {
		t.Fatal("stale plan published revision")
	}
	scanFacts(t, s)
	scanFacts(t, s)
	parityCharges(t, s, 10, 10)
	if identityCount(t, s, "SELECT sum(output_tokens) FROM usage_events") != 6 || identityCount(t, s, "SELECT count(*) FROM usage_events WHERE source_path GLOB 'detached:claude:*' AND output_tokens=1") != 1 {
		t.Fatal("revision and detached charge did not converge")
	}
}

// A mapping to a key which already redirects would form an alias chain.
// Use a real double-write to establish that redirect before testing refusal.
func TestUpgradeParityInvalidMapping(t *testing.T) {
	s := identityService(t)
	path := treePath(s, "alias")
	meta, turn := treeMeta(t, treeParent, treeParent, nil), treeContext(t, "a", "a", "gpt-5.4")
	u := treeTokens(10, 0, 1)
	legacy := treeLegacy(t, u, u)
	writeSource(t, path, meta, turn, legacy)
	scanFacts(t, s)
	parityCharges(t, s, 10)
	old := tableRows(t, s, "SELECT event_key FROM usage_events")[0]
	native := treeUsage(t, treeParent, treeParent, "a", "a", "alias-response", "gpt-5.4", u, u)
	writeSource(t, path, meta, turn, native, legacy)
	scanFacts(t, s)
	current := tableRows(t, s, "SELECT event_key FROM usage_events")[0]
	if old == current || identityCount(t, s, "SELECT count(*) FROM usage_correction_evidence WHERE kind='alias' AND evidence_key=? AND canonical_key=?", old, current) != 1 {
		t.Fatal("missing redirect")
	}
	tx, err := s.Store.DB.BeginTx(t.Context(), nil)
	parityOK(t, err)
	defer tx.Rollback()
	_, err = tx.Exec("DELETE FROM usage_events WHERE event_key=?", current)
	parityOK(t, err)
	reverse := codexReplayMerge{aliases: []codexLedgerAlias{{old: codexLedgerRow{key: current, session: treeParent, path: path}, next: old}}}
	if err := reverse.publishAliases(t.Context(), tx, []Event{{Key: old}}); !errors.Is(err, store.ErrUsageEvidenceChanged) {
		t.Fatalf("accepted reverse mapping: %v", err)
	}
	parityOK(t, tx.Rollback())
	parityCharges(t, s, 10)
	if identityCount(t, s, "SELECT count(*) FROM usage_events WHERE event_key=?", current) != 1 || identityCount(t, s, "SELECT count(*) FROM usage_correction_evidence WHERE kind='alias'") != 1 {
		t.Fatal("invalid mapping escaped rollback")
	}
}

// Unlike dropping one message, dropping a session changes the roster.
// Exercise both a nonempty roster and an empty known database.
func TestUpgradeParityOpenCodeRoster(t *testing.T) {
	f := newPagesFixture(t)
	a, b := historyRecord("a1", 10, 1, "a1"), historyRecord("b1", 4, 1, "b1")
	f.sessions["a"] = []LogicalHistoryRecord{a}
	f.sessions["b"] = []LogicalHistoryRecord{b}
	initial := f.round("initial", "")
	f.sweepMember(initial, "a", 1)
	f.sweepMember(initial, "b", 1)
	f.finish(initial)
	const (
		currentA = "a current 10 10 0"
		currentB = "b current 4 4 0"
		absentA  = "a absent ? ? 10 last 10 10 0"
		absentB  = "b absent ? ? 4 last 4 4 0"
	)
	verify := func(r pagesRound, wantA, wantB string) {
		t.Helper()
		f.finish(r)
		f.open()
		f.shows(wantA, wantB)
		f.total(14)
		if f.count(`SELECT count(*) FROM usage_events WHERE source_path NOT LIKE 'detached:%'
 AND ((event_key='opencode:a1' AND input_tokens=10) OR (event_key='opencode:b1' AND input_tokens=4))`) != 2 {
			t.Fatal("roster change lost a historical message or changed its key")
		}
	}
	finalize := func(r pagesRound, id string, record LogicalHistoryRecord, total int64) {
		t.Helper()
		f.finalize(r, id, currentView{name: r.Sweep.ID, total: total, records: currentRecords(record)})
	}
	both := f.round("both", "initial")
	f.roster(both, 0)
	for _, id := range []string{"a", "b"} {
		parityOK(t, f.usage.ConfirmHistoryMember(t.Context(), both.LogicalHistoryRound, f.confirmation(both, id, true)))
	}
	finalize(both, "a", a, 10)
	finalize(both, "b", b, 4)
	verify(both, currentA, currentB)

	delete(f.sessions, "a")
	one := f.round("one", "both")
	f.roster(one, 1)
	f.sweepMember(one, "b", 1)
	verify(one, absentA, currentB)

	delete(f.sessions, "b")
	empty := f.round("empty", "one")
	f.roster(empty, 1)
	verify(empty, absentA, absentB)

	f.sessions["a"] = []LogicalHistoryRecord{a}
	f.sessions["b"] = []LogicalHistoryRecord{b}
	// A completed zero-member inventory clears the prior history sweep.
	restored := f.round("restored", "")
	f.roster(restored, 0)
	f.sweepMember(restored, "a", 1)
	f.sweepMember(restored, "b", 1)
	finalize(restored, "a", a, 10)
	finalize(restored, "b", b, 4)
	verify(restored, currentA, currentB)
}
