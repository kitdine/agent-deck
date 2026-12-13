package usage

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/telemetry"
)

func guardianSnapshot(t *testing.T, s *Service) codexEvidenceSnapshot {
	t.Helper()
	snap, err := s.planCodexProof(t.Context(), Inventory{}, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.Store.DB.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	sw, err := loadCodexLedgerSwap(t.Context(), tx, codexDigest("response"), snap.origin)
	if err != nil {
		t.Fatal(err)
	}
	return sw.Snapshot
}

func guardianGroup(t *testing.T, s *Service, pending bool, votes int) {
	t.Helper()
	groups := guardianSnapshot(t, s).Groups
	if len(groups) != 1 || groups[0].Pending != pending || settlementVotes(codexSettlement{Groups: groups}, codexGuardianVote, codexConfirmed) != votes {
		t.Fatalf("want pending=%t confirmed=%d, got %+v", pending, votes, groups)
	}
}

// As in TestScanAcceptsContinuousAppendAfterInventorySnapshot, the
// inventory is finite even though the same rollout keeps growing.
func TestGuardianCapturedAppend(t *testing.T) {
	for _, mode := range []string{"ordinary", "round", "round reuse"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			s := identityService(t)
			path := treePath(s, "continuous")
			body := rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "x")
			writeRolloutBytes(t, path, []byte(body))
			wantImported := 1
			if mode == "round reuse" {
				// TestStableInventoryCheckpointDoesNotSwallowConcurrentAppend
				// also captures an already indexed, unchanged source.
				if _, err := s.scanGuardian(ctx); err != nil {
					t.Fatal(err)
				}
				wantImported = 0
			}
			inv, err := s.Inventory(ctx)
			if err != nil {
				t.Fatal(err)
			}
			appendSource(t, path, strings.TrimSuffix(rolloutUsage(childThread, 2, 20, "y"), "\n"))
			scan, again := s.ScanInventory, s.Scan
			if mode != "ordinary" {
				scan, again = s.scanGuardianInventory, s.scanGuardian
			}
			changes, scanErr := scan(ctx, inv)
			cp := proofCheckpoint(t, s, path)
			fingerprint, found, err := s.Store.Setting(ctx, "watch.fingerprint.usage")
			issues, issueErr := s.Store.SourceIssues(ctx)
			if scanErr != nil || ingest.NeedsRetry(scanErr) || changes["imported"] != wantImported || cp.cursor != int64(len(body)) || cp.size != cp.cursor ||
				err != nil || !found || fingerprint != inv.Fingerprint || issueErr != nil || len(issues) != 0 {
				t.Fatalf("first scan: cursor=%d changes=%v err=%v retry=%t fingerprint=%t (%v) issues=%v (%v)", cp.cursor, changes, scanErr, ingest.NeedsRetry(scanErr), found && fingerprint == inv.Fingerprint, err, issues, issueErr)
			}
			changes, err = again(ctx)
			if err != nil || changes["imported"] != 1 || changes["source_resets"] != 0 || identityCount(t, s, "SELECT count(*) FROM usage_events") != 2 {
				t.Fatalf("next scan: %v %v", changes, err)
			}
			t.Logf("captured=%d suffix imported once", cp.cursor)
		})
	}
	t.Run("verified native endpoint", func(t *testing.T) {
		s := codexTreeService(t)
		_, child := proofPair(t, s)
		inv, err := s.Inventory(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		appendSource(t, child, treeUsage(t, treeChild, treeParent, "execution-turn", "root", "later", "gpt-5.4", treeTokens(200, 10, 10), nil))
		if _, err = s.scanGuardianInventory(t.Context(), inv); err != nil {
			t.Fatal(err)
		}
		guardianGroup(t, s, false, 1)
		if got := treeLedger(t, s); len(got) != 1 || got[0].input != 100 {
			t.Fatalf("uncaptured endpoint admitted: %+v", got)
		}
		if changes, err := s.scanGuardian(t.Context()); err != nil || changes["imported"] != 1 || len(treeLedger(t, s)) != 2 {
			t.Fatalf("suffix=%v err=%v", changes, err)
		}
	})
}

// A producer can finish the last token_count after the unchanged file
// has entered the inventory. Only the next snapshot includes its newline.
func TestGuardianFinishLineAfterInventory(t *testing.T) {
	for _, mode := range []string{"ordinary", "round"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			s := identityService(t)
			path := treePath(s, "continuous")
			body := rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "x") + strings.TrimSuffix(rolloutUsage(childThread, 2, 20, "y"), "\n")
			writeRolloutBytes(t, path, []byte(body))
			if changes, err := s.Scan(ctx); err != nil || changes["imported"] != 1 {
				t.Fatalf("seed=%v err=%v", changes, err)
			}
			before := proofCheckpoint(t, s, path)
			if before.size != int64(len(body)) || before.cursor != int64(strings.LastIndexByte(body, '\n')+1) || before.cursor >= before.size {
				t.Fatalf("expected unfinished line: cursor=%d size=%d", before.cursor, before.size)
			}
			inv, err := s.Inventory(ctx)
			if err != nil {
				t.Fatal(err)
			}
			appendSource(t, path, "") // O_APPEND, one LF
			scan, again := s.ScanInventory, s.Scan
			if mode == "round" {
				scan, again = s.scanGuardianInventory, s.scanGuardian
			}
			changes, scanErr := scan(ctx, inv)
			issues, issueErr := s.Store.SourceIssues(ctx)
			fingerprint, found, err := s.Store.Setting(ctx, "watch.fingerprint.usage")
			if scanErr != nil || ingest.NeedsRetry(scanErr) || changes["imported"] != 0 || changes["source_resets"] != 0 ||
				issueErr != nil || len(issues) != 0 || err != nil || !found || fingerprint != inv.Fingerprint || proofCheckpoint(t, s, path) != before {
				t.Errorf("reuse=%v err=%v retry=%t issues=%v (%v) fingerprint matches=%t (%v)", changes, scanErr, ingest.NeedsRetry(scanErr), issues, issueErr, found && fingerprint == inv.Fingerprint, err)
			}
			changes, err = again(ctx)
			after := proofCheckpoint(t, s, path)
			events := identityCount(t, s, "SELECT count(*) FROM usage_events")
			if err != nil || changes["imported"] != 1 || changes["source_resets"] != 0 || events != 2 || after.cursor != before.size+1 {
				t.Fatalf("next scan=%v events=%d cursor=%d err=%v", changes, events, after.cursor, err)
			}
			t.Logf("cursor=%d size=%d after LF=%d next imported=%d resets=%d events=%d", before.cursor, before.size, after.cursor, changes["imported"], changes["source_resets"], events)
		})
	}
}

// The ordinary writer has both endpoints but no Guardian evidence yet.
// Completing the next record must not prevent upgrading the committed pair.
func TestGuardianFinishLineOnLegacyPair(t *testing.T) {
	for _, mode := range []string{"ordinary", "round unchanged", "round append"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			s := codexTreeService(t)
			parent, child := treePath(s, "parent"), treePath(s, "child")
			writeSource(t, parent, treeMeta(t, treeParent, treeParent, nil), treeGuardian(t, "response", "root", "gpt-5.4", 100))
			prefix := strings.Join(guardianChildLines(t, treeChild, treeParent, "response", "root", 100), "\n") + "\n"
			tail := treeUsage(t, treeChild, treeParent, "execution-turn", "root", "later", "gpt-5.4", treeTokens(200, 10, 10), nil)
			writeRolloutBytes(t, child, []byte(prefix+tail))
			if _, err := s.Scan(ctx); err != nil {
				t.Fatal(err)
			}
			before := proofCheckpoint(t, s, child)
			if _, _, partial := ingest.UnpackPrefix(before.hash); !partial || before.cursor != int64(len(prefix)) || before.size != int64(len(prefix)+len(tail)) {
				t.Fatalf("want incomplete tail: cursor=%d size=%d partial=%t", before.cursor, before.size, partial)
			}
			inv, err := s.Inventory(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if mode != "round unchanged" {
				appendSource(t, child, "") // O_APPEND, just the missing LF
			}
			scan, again := s.scanGuardianInventory, s.scanGuardian
			if mode == "ordinary" {
				scan, again = s.ScanInventory, s.Scan
			}
			changes, scanErr := scan(ctx, inv)
			issues, issueErr := s.Store.SourceIssues(ctx)
			cp := proofCheckpoint(t, s, child)
			// Only the proof embedded in the signal cursor may change.
			cp.turn = before.turn
			if scanErr != nil || ingest.NeedsRetry(scanErr) || issueErr != nil || len(issues) != 0 || changes["imported"] != 0 ||
				changes["source_resets"] != 0 || cp != before || len(treeLedger(t, s)) != 1 {
				t.Errorf("supplement=%v err=%v retry=%t issues=%v (%v) cursor=%d size=%d", changes, scanErr, ingest.NeedsRetry(scanErr), issues, issueErr, cp.cursor, cp.size)
			}
			if mode != "ordinary" && scanErr == nil {
				guardianGroup(t, s, false, 1)
			}
			if mode == "round unchanged" {
				appendSource(t, child, "")
			}
			changes, err = again(ctx)
			after := proofCheckpoint(t, s, child)
			events := len(treeLedger(t, s))
			if err != nil || changes["imported"] != 1 || changes["source_resets"] != 0 || events != 2 || after.cursor != before.size+1 {
				t.Fatalf("next scan=%v events=%d cursor=%d err=%v", changes, events, after.cursor, err)
			}
			t.Logf("cursor=%d size=%d after LF=%d next imported=%d resets=%d events=%d", before.cursor, before.size, after.cursor, changes["imported"], changes["source_resets"], events)
		})
	}
}

func TestGuardianRejectsTelemetryRevisionBeforeReprepare(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	s, receiver := openIdentityService(t, root), openIdentityService(t, root)
	lock, err := store.AcquireScanLock(ctx, filepath.Join(root, "state"), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()

	// An unfinished first session_meta leaves the thread unassessed.
	path := treePath(s, "partial-head")
	meta := rolloutMeta(childThread)
	writeRolloutBytes(t, path, []byte(strings.TrimSuffix(meta, "\n")))
	if _, err = s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	before := proofCheckpoint(t, s, path)
	if before.thread.Valid || before.cursor != 0 || before.size != int64(len(meta)-1) {
		t.Fatalf("unexpected first checkpoint: thread=%v cursor=%d size=%d", before.thread, before.cursor, before.size)
	}
	usage := rolloutUsage(childThread, 1, 10, "x")
	appendSource(t, path, "", strings.TrimSuffix(usage, "\n"))
	inv, err := s.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.BeginGuardianRound(ctx, inv)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.prepareSourceForPlan(ctx, r.entries[path], false, nil, codexReplayEvidence{}, r.plan)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	if p.checkpoint.thread.Valid || p.cursor != int64(len(meta)+len(usage)) {
		t.Fatalf("unexpected reduction: prior thread=%v cursor=%d", p.checkpoint.thread, p.cursor)
	}

	// Hand off between reduction and publication. Telemetry can assess
	// the completed head on a separate connection while scan.lock is held.
	start := r.revision
	reconciler := telemetry.Reconciler{Store: receiver.Store, Now: receiver.now, PrepareSources: receiver.PrepareSourceIdentities}
	if _, err = reconciler.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	assessed := proofCheckpoint(t, s, path)
	revision, err := guardianRevision(ctx, s.Store.DB)
	if err != nil || revision <= start || !assessed.thread.Valid || assessed.thread.String != childThread ||
		assessed.cursor != before.cursor || assessed.size != before.size {
		t.Fatalf("settle: revision=%d->%d thread=%v cursor=%d size=%d err=%v", start, revision, assessed.thread, assessed.cursor, assessed.size, err)
	}
	if err = r.checkHead(ctx, s.Store.DB); err != nil {
		t.Fatal(err)
	}
	writer := usageWriter{s: s, ctx: ctx, round: r}
	defer writer.abort()
	committed, err := writer.write(p, false)
	if writer.tx != nil || writer.release != nil || s.Store.DB.Stats().InUse != 0 {
		t.Fatal("stale publication retained the write transaction or connection")
	}
	after := proofCheckpoint(t, s, path)
	if !errors.Is(err, errUsageSourceChanged) || committed || len(r.accepted) != 0 || len(writer.pending) != 0 || r.revision != start || after != assessed {
		t.Fatalf("stale publication: revision=%d->%d round=%d committed=%t receipts=%d cursor=%d/%d err=%v",
			start, revision, r.revision, committed, len(r.accepted), after.cursor, after.size, err)
	}
	changes, err := s.scanGuardian(ctx)
	fresh := proofCheckpoint(t, s, path)
	if err != nil || changes["imported"] != 1 || fresh.cursor != int64(len(meta)+len(usage)) || fresh.size != fresh.cursor || fresh.thread != assessed.thread {
		t.Fatalf("fresh scan: changes=%v cursor=%d/%d thread=%v err=%v", changes, fresh.cursor, fresh.size, fresh.thread, err)
	}
	t.Logf("revision=%d->%d rejected at %d/%d, fresh scan=%d/%d imported=%d", start, revision, after.cursor, after.size, fresh.cursor, fresh.size, changes["imported"])
}

// Deleting both files must preserve the same admissible histories the
// snapshot reader saw, regardless of which writer produced the ledger.
func TestGuardianMissingLocalProof(t *testing.T) {
	for _, tc := range []struct {
		name          string
		write         any
		order         string
		guardian      bool
		zeroReasoning bool
		want          []int64
	}{
		{name: "incomplete requester", want: []int64{100}},
		{name: "competing requester", write: 0},
		{name: "different request before raw", order: "42 first", want: []int64{42}},
		{name: "legacy adjacent", order: "200 before 42", want: []int64{42}},
		{name: "legacy separated", order: "200 after 42", want: []int64{42, 100}},
		{name: "guardian separated", order: "200 after 42", guardian: true, want: []int64{42, 100}},
		{name: "raw before next copy", order: "200 before copy", want: []int64{42}},
		{name: "repeated execution", order: "100 twice", want: []int64{42, 100}},
		{name: "possible same request", order: "200 before 42", zeroReasoning: true, want: []int64{42}},
		{name: "possible but separated", order: "200 after 42", zeroReasoning: true, want: []int64{42, 100}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s := codexTreeService(t)
			parent, child := treePath(s, "requester"), treePath(s, "executor")
			a, b := treeTokens(100, 10, 20), treeTokens(200, 10, 20)
			a["cache_write_input_tokens"] = 1
			a["reasoning_output_tokens"], b["reasoning_output_tokens"] = 2, 2
			if tc.zeroReasoning {
				// The old representation cannot establish the presence of
				// this zero. It still preserves the execution's location.
				b["reasoning_output_tokens"] = 0
			}
			lines := guardianChildLines(t, treeChild, treeParent, "response", "origin", 200)[:3]
			for _, counts := range []map[string]any{b, a} {
				lines = append(lines, treeUsage(t, treeChild, treeParent, "execution-turn", "origin", "response", "gpt-5.4", counts, nil))
			}
			raw := func(counts map[string]any) string {
				return treeJSON(t, treeAt, "event_msg", map[string]any{"type": "raw_response_completed", "response_id": "response", "token_usage": counts})
			}
			other := treeUsage(t, treeChild, treeParent, "execution-turn", "origin", "another", "gpt-5.4", treeTokens(42, 1, 1), nil)
			switch tc.order {
			case "42 first":
				lines = append(lines, other, raw(a))
			case "200 before 42":
				lines = append(lines, raw(a), raw(b), other)
			case "200 after 42":
				lines = append(lines, raw(a), other, raw(b))
			case "200 before copy":
				lines = append(lines, raw(a), other, raw(b), lines[3])
			case "100 twice":
				lines = append(lines, lines[4], raw(a), other, raw(b))
			default:
				lines = append(lines, raw(a))
			}
			writeSource(t, child, lines...)
			b["cache_write_input_tokens"] = tc.write
			writeSource(t, parent, treeMeta(t, treeParent, treeParent, nil), treeJSON(t, treeAt, "event_msg", map[string]any{
				"type": "raw_response_completed", "response_id": "response", "guardian": map[string]any{"parent_turn_id": "origin", "model": "gpt-5.4"}, "token_usage": b}))
			if tc.guardian {
				if _, err := s.scanGuardian(ctx); err != nil {
					t.Fatal(err)
				}
			} else {
				scanFacts(t, s)
			}
			removeRollout(t, child)
			removeRollout(t, parent)
			// Grouping may change, but disappearance cannot create a vote
			// or erase an original, including the separated raw.
			history := func() []string {
				t.Helper()
				snapshot := guardianSnapshot(t, s)
				var ids []string
				snapshot.eachMember(func(m *codexEvidenceMember) { ids = append(ids, m.ID) })
				for _, g := range snapshot.Groups {
					for _, r := range g.Relations {
						if (r.Kind == codexRawVote || r.Kind == codexGuardianVote) && r.State == codexConfirmed {
							ids = append(ids, r.key())
						}
					}
				}
				slices.Sort(ids)
				return ids
			}
			before := history()
			check := func(stage string) {
				t.Helper()
				got, err := s.projectedReader().priceInvocations(ctx, InvocationPricingFilter{Client: "codex"})
				var inputs []int64
				for _, call := range got.Invocations {
					inputs = append(inputs, call.Legacy.Tokens["input_tokens"])
				}
				slices.Sort(inputs)
				if err != nil || !slices.Equal(inputs, tc.want) {
					t.Errorf("%s: want input=%v, projected=%v err=%v", stage, tc.want, inputs, err)
				}
				if stage != "before" {
					if !slices.Equal(before, history()) {
						t.Errorf("%s: changed original members or confirmed votes after removal", stage)
					}
					rows := treeLedger(t, s)
					i := slices.IndexFunc(rows, func(row treeReadRow) bool {
						return row.turn == "execution-turn" && row.key == codexLedgerKey(codexDigest("response"), codexGuardian, treeParent)
					})
					measured := slices.Contains(tc.want, 100)
					if i < 0 || rows[i].measured != measured || (rows[i].warning == codexResponseConflict) == measured ||
						measured && rows[i].input != 100 || !measured && rows[i].input != 0 {
						t.Errorf("%s: ledger=%+v", stage, rows)
					}
				}
			}
			check("before")
			if _, err := s.scanGuardian(ctx); err != nil {
				t.Fatal(err)
			}
			check("scan")
			if _, warnings, err := s.rebuildGuardian(ctx); err != nil || len(warnings) != 0 {
				t.Fatalf("rebuild: %v %v", warnings, err)
			}
			check("rebuild")
		})
	}
}

func TestGuardianRoundCommitBoundaries(t *testing.T) {
	ctx := t.Context()
	t.Run("covered review interval across scans", func(t *testing.T) {
		s := codexTreeService(t)
		path := treePath(s, "review")
		lines := chunkReview(t)
		writeSource(t, path, lines[:5]...)
		if _, err := s.scanGuardian(ctx); err != nil {
			t.Fatal(err)
		}
		appendSource(t, path, lines[5:]...)
		if _, err := s.scanGuardian(ctx); err != nil {
			t.Fatal(err)
		}
		if got := treeInputs(treeLedger(t, s)); !slices.Equal(got, []int64{100, 200, 300}) {
			t.Fatalf("covered legacy delta billed again: %v", got)
		}
	})
	t.Run("fresh execution and unavailable requester", func(t *testing.T) {
		s := codexTreeService(t)
		parent, _ := proofPair(t, s)
		// Use the transient open failure from TestTransientReadFailureRetriesEveryScan.
		s.Open = func(path string) (SourceFile, error) {
			if path == parent {
				return nil, &os.PathError{Op: "open", Path: path, Err: syscall.EMFILE}
			}
			return os.Open(path)
		}
		changes, err := s.scanGuardian(ctx)
		if !ingest.IsSourceReadError(err) || !ingest.NeedsRetry(err) || changes["imported"] != 1 {
			t.Fatalf("missing partial result or retry: %v %v", changes, err)
		}
		if _, found, err := s.Store.Setting(ctx, "watch.fingerprint.usage"); err != nil || found {
			t.Fatalf("premature fingerprint: %v %v", found, err)
		}
		if got := treeLedger(t, s); len(got) != 1 || got[0].owner != treeChild || got[0].input != 100 {
			t.Fatalf("independent execution lost: %+v", got)
		}
		s.Open = nil
		if _, err = s.scanGuardian(ctx); err != nil {
			t.Fatal(err)
		}
		guardianGroup(t, s, false, 1)
	})
	t.Run("replacement revokes before finalization", func(t *testing.T) {
		s := codexTreeService(t)
		_, child := proofPair(t, s)
		if _, err := s.scanGuardian(ctx); err != nil {
			t.Fatal(err)
		}
		guardianGroup(t, s, false, 1)
		writeSource(t, child, guardianChildLines(t, treeChild, treeParent, "response", "root", 200)...)
		inv, err := s.Inventory(ctx)
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.BeginGuardianRound(ctx, inv)
		if err != nil {
			t.Fatal(err)
		}
		if err = r.ScanBatch(ctx, s, inv); err != nil {
			t.Fatal(err)
		}
		guardianGroup(t, s, true, 0)
		if changes, err := r.FinalizeInventory(ctx); err != nil || changes["source_resets"] != 1 {
			t.Fatalf("reset=%v err=%v", changes, err)
		}
		guardianGroup(t, s, false, 0)
	})
	t.Run("missing execution and late guardian", func(t *testing.T) {
		s := codexTreeService(t)
		child := treePath(s, "executor")
		writeSource(t, child, guardianChildLines(t, treeChild, treeParent, "response", "origin", 100)...)
		if _, err := s.scanGuardian(ctx); err != nil {
			t.Fatal(err)
		}
		removeRollout(t, child)
		if _, err := s.scanGuardian(ctx); err != nil {
			t.Fatal(err)
		}
		writeSource(t, treePath(s, "requester"), treeMeta(t, treeParent, treeParent, nil), treeGuardian(t, "response", "origin", "gpt-5.4", 100))
		if _, err := s.scanGuardian(ctx); err != nil {
			t.Fatal(err)
		}
		if got := treeLedger(t, s); len(got) != 1 || got[0].owner != treeParent || got[0].scope != codexGuardian || got[0].input != 100 {
			t.Fatalf("transfer: %+v", got)
		}
		guardianGroup(t, s, false, 0)
	})
	t.Run("committed prefix and resumed observation", func(t *testing.T) {
		s := codexTreeService(t)
		parent, child := proofPair(t, s)
		inv, err := s.Inventory(ctx)
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.BeginGuardianRound(ctx, inv)
		if err != nil {
			t.Fatal(err)
		}
		writer := usageWriter{s: s, ctx: ctx, round: r}
		defer writer.abort()
		// The source writer may hold several reduced files in one transaction.
		// Releasing a savepoint is not a positive receipt.
		for i, path := range []string{child, parent} {
			p, err := s.prepareSourceForPlan(ctx, r.entries[path], false, nil, codexReplayEvidence{}, r.plan)
			if err != nil {
				t.Fatal(err)
			}
			committed, err := writer.write(p, true)
			if err != nil {
				t.Fatal(err)
			}
			if !committed && len(r.accepted) != i {
				t.Fatal("uncommitted observation escaped")
			}
			if err = writer.commit(); err != nil {
				t.Fatal(err)
			}
			if len(r.accepted) != i+1 {
				t.Fatal("lost durable observation")
			}
			guardianGroup(t, s, true, 0)
		}
		// Abandon this observation after its last source commit. A new ordinary
		// scan must close the pending group without rereading either transcript.
		reads := countProofReads(s)
		if _, err = s.scanGuardian(ctx); err != nil {
			t.Fatal(err)
		}
		guardianGroup(t, s, false, 1)
		first := treeLedgerState(t, s)
		if len(treeLedger(t, s)) != 1 {
			t.Fatal("double billing after restart")
		}
		if changes, err := s.scanGuardian(ctx); err != nil || len(reads) != 0 || changes["updated"]+changes["imported"] != 0 || !slices.Equal(first, treeLedgerState(t, s)) {
			t.Fatalf("stable scan: %v reads=%v err=%v", changes, reads, err)
		}
		if out, warnings, err := s.rebuildGuardian(ctx); err != nil || len(warnings) != 0 || out["source_resets"] != 0 {
			t.Fatalf("rebuild: %v %v %v", out, warnings, err)
		}
		guardianGroup(t, s, false, 1)
		removeRollout(t, parent)
		removeRollout(t, child)
		if _, err = s.scanGuardian(ctx); err != nil {
			t.Fatal(err)
		}
		guardianGroup(t, s, false, 1)
		if got := treeLedger(t, s); len(got) != 1 || got[0].input != 100 {
			t.Fatalf("lost established usage: %+v", got)
		}
	})
	t.Run("old writer and compressed append", func(t *testing.T) {
		s := scannedProofDual(t)
		path := treePath(s, "dual")
		add := treeTokens(100, 10, 10)
		appendSource(t, path, treeUsage(t, treeParent, treeParent, "root", "root", "later", "gpt-5.4", add, treeTokens(200, 20, 20)))
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		frame := rolloutEncoder(t).EncodeAll(raw, nil)
		writeRolloutBytes(t, path+".zst", frame)
		removeRollout(t, path)
		reads := countProofReads(s)
		changes, err := s.scanGuardian(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got := treeLedger(t, s)
		count := reads[path+".zst"]
		if len(got) != 2 || changes["imported"] != 1 || changes["source_resets"] != 0 || count == nil || count.opens != 1 || count.bytes != int64(len(frame)) {
			t.Fatalf("append: %+v changes=%v reads=%+v", got, changes, count)
		}
		cp := proofCheckpoint(t, s, path)
		if !ingest.CompressedIdentity(cp.identity) || cp.cursor != int64(len(raw)) {
			t.Fatal("decoded cursor not committed")
		}
	})
	t.Run("same version legacy pair", func(t *testing.T) {
		s := codexTreeService(t)
		proofPair(t, s)
		scanFacts(t, s)
		if changes, err := s.scanGuardian(ctx); err != nil || changes["source_resets"] != 0 {
			t.Fatalf("upgrade %v: %v", changes, err)
		}
		guardianGroup(t, s, false, 1)
	})
}
