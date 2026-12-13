package usage

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

type proofReadCount struct {
	opens int
	bytes int64
}

func countProofReads(s *Service) map[string]*proofReadCount {
	reads := make(map[string]*proofReadCount)
	s.Open = func(path string) (SourceFile, error) {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		if reads[path] == nil {
			reads[path] = &proofReadCount{}
		}
		reads[path].opens++
		return countingSourceFile{File: f, bytes: &reads[path].bytes}, nil
	}
	return reads
}

func proofInventory(t *testing.T, s *Service) (Inventory, *codexProofPlan) {
	t.Helper()
	inv, err := s.Inventory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.planCodexProof(t.Context(), inv, s.Failures, 0)
	if err != nil {
		t.Fatal(err)
	}
	return inv, plan
}

func proofCheckpoint(t *testing.T, s *Service, path string) usageCheckpoint {
	t.Helper()
	cp, err := loadUsageCheckpoint(t.Context(), s.Store.DB, path)
	if err != nil || !cp.found {
		t.Fatalf("checkpoint %s: %v", path, err)
	}
	return cp
}

func checkProofSupplement(t *testing.T, s *Service, item *preparedSource) {
	t.Helper()
	ctx := t.Context()
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err = item.validateSupplement(ctx, tx); err != nil {
		t.Fatal(err)
	}
	cp := item.checkpoint
	if item.cursor != cp.cursor || item.anchorHash != cp.hash || item.reset || item.sourceMutated ||
		item.r["source_resets"] != 0 || item.r["replaced"] != 0 || len(item.events)+len(item.tools)+len(item.facts) != 0 ||
		item.proofBytes <= int64(len(item.proofTurn)) || item.weight() <= item.readBytes+int64(item.rows())*512 {
		t.Fatal("proof-only read advanced source state, emitted events or hid admission cost")
	}
	state := parseState{turn: item.proofTurn}
	ok, decoded, err := restoreCodexSignalWithEvidence(&state)
	if !ok || err != nil || decoded.Generation == "" || decoded.Generation != item.proof.generation ||
		storedCodexTurn(state) != storedCodexTurn(item.state) {
		t.Fatalf("lost original signal or generation: %v", err)
	}
}

func proofPair(t *testing.T, s *Service) (string, string) {
	t.Helper()
	parent, child := treePath(s, "parent"), treePath(s, "child")
	writeSource(t, parent, treeMeta(t, treeParent, treeParent, nil), treeGuardian(t, "response", "root", "gpt-5.4", 100))
	writeSource(t, child, guardianChildLines(t, treeChild, treeParent, "response", "root", 100)...)
	return parent, child
}

func writeLegacyRawRequests(t *testing.T, s *Service) string {
	t.Helper()
	a, b := treeTokens(100, 10, 20), treeTokens(200, 10, 20)
	a["cache_write_input_tokens"] = 1
	a["reasoning_output_tokens"], b["reasoning_output_tokens"] = 2, 2
	native := func(id string, counts map[string]any) string {
		return treeUsage(t, treeChild, treeParent, "execution-turn", "origin", id, "gpt-5.4", counts, nil)
	}
	raw := func(counts map[string]any) string {
		return treeJSON(t, treeAt, "event_msg", map[string]any{"type": "raw_response_completed", "response_id": "response", "token_usage": counts})
	}
	copy200 := native("response", b)
	lines := guardianChildLines(t, treeChild, treeParent, "response", "origin", 200)[:3]
	lines = append(lines, copy200, native("response", a), raw(a), native("another", treeTokens(42, 1, 1)), raw(b))
	writeSource(t, treePath(s, "executor"), lines...)
	b["cache_write_input_tokens"] = nil
	request := treeJSON(t, treeAt, "event_msg", map[string]any{"type": "raw_response_completed", "response_id": "response",
		"guardian": map[string]any{"parent_turn_id": "origin", "model": "gpt-5.4"}, "token_usage": b})
	writeSource(t, treePath(s, "requester"), treeMeta(t, treeParent, treeParent, nil), request)
	return copy200
}

func scanLegacyRawRun(t *testing.T, s *Service) int64 {
	t.Helper()
	ctx := t.Context()
	at, err := time.Parse(time.RFC3339, treeAt)
	if err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return at }
	s.ClientProcesses = func(string) ([]int, error) { return nil, nil }
	provider, err := s.Store.CreateProvider(ctx, store.Provider{Name: "test", Endpoint: "https://fixture.invalid", CredentialRef: "ref", Multiplier: "1"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Store.RecordSelection(ctx, store.Selection{ProviderID: provider.ID, Client: "codex", SelectedAt: at, MultiplierSnapshot: "1"}); err != nil {
		t.Fatal(err)
	}
	id, start, err := s.StartRun(ctx, "codex", os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	legacyFixture(t, s)
	if err = s.EndRun(ctx, id, "codex", start); err != nil {
		t.Fatal(err)
	}
	return id
}

// Use the same record order as TestGuardianRawBeforeNextCopyAcrossAppend,
// with the pre-evidence unit fixture. The historical process is tested separately.
func TestGuardianUnchangedLegacyRawUpgrade(t *testing.T) {
	root := t.TempDir()
	s := openIdentityService(t, root)
	copy200 := writeLegacyRawRequests(t, s)
	run := scanLegacyRawRun(t, s)
	if err := s.Store.Close(); err != nil {
		t.Fatal(err)
	}
	checkLegacyRawUpgrade(t, root, copy200, run)
}

func checkPreEvidenceRaw(t *testing.T, cp usageCheckpoint) {
	t.Helper()
	state := parseState{turn: cp.turn}
	ok, signal, err := restoreCodexSignalWithEvidence(&state)
	if err != nil || !ok || signal.Generation != "" || cp.parserVersion != 16 || cp.cursor != 2520 || len(state.codexRollout.RawProofs) != 0 || state.codexRollout.ProofOverflow {
		t.Fatalf("expected the parser 16 checkpoint before evidence and raw wait recovery: %v", err)
	}
}

func TestGuardianLegacyRawCompression(t *testing.T) {
	s := identityService(t)
	writeLegacyRawRequests(t, s)
	legacyFixture(t, s)
	path := treePath(s, "executor")
	checkPreEvidenceRaw(t, proofCheckpoint(t, s, path))
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	frame := rolloutEncoder(t).EncodeAll(raw, nil)
	writeRolloutBytes(t, path+".zst", frame)
	removeRollout(t, path)
	reads := countProofReads(s)
	if _, err = s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := reads[path+".zst"]
	if got == nil || got.opens != 1 || got.bytes != int64(len(frame)) {
		t.Fatalf("compressed replay=%+v want one frame of %d", got, len(frame))
	}
	t.Logf("opens=%d physical=%d decoded=%d", got.opens, got.bytes, len(raw))
}

func TestGuardianLegacyRawCompressedGrowth(t *testing.T) {
	for _, mode := range []string{"other execution", "matching execution", "other then copy", "copy then new raw"} {
		t.Run(mode, func(t *testing.T) {
			s := identityService(t)
			copy200 := writeLegacyRawRequests(t, s)
			legacyFixture(t, s)
			same := mode == "matching execution" || mode == "copy then new raw"
			next := treeUsage(t, treeChild, treeParent, "execution-turn", "origin", "later", "gpt-5.4", treeTokens(73, 1, 1), nil)
			if same {
				next = copy200
			}
			var pending []string
			if mode == "other then copy" {
				next += "\n" + copy200
			}
			if mode == "copy then new raw" {
				next += "\n" + treeJSON(t, treeAt, "event_msg", map[string]any{"type": "raw_response_completed", "response_id": "later", "token_usage": treeTokens(73, 1, 1)})
				pending = []string{codexDigest("later")}
			}
			checkRawCompressedGrowth(t, s, next, same, pending...)
		})
	}
}

// The first execution in the suffix determines whether raw200 can bind.
func checkRawCompressedGrowth(t *testing.T, s *Service, appendLine string, same bool, pending ...string) {
	t.Helper()
	ctx := t.Context()
	child := treePath(s, "executor")
	before := proofCheckpoint(t, s, child)
	checkPreEvidenceRaw(t, before)
	appendSource(t, child, appendLine)
	raw, err := os.ReadFile(child)
	if err != nil {
		t.Fatal(err)
	}
	frame := rolloutEncoder(t).EncodeAll(raw, nil)
	writeRolloutBytes(t, child+".zst", frame)
	removeRollout(t, child)
	reads := countProofReads(s)
	inv, err := s.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := s.ScanInventory(ctx, inv)
	if err != nil {
		t.Fatal(err)
	}
	count := reads[child+".zst"]
	if count == nil || count.opens != 1 || count.bytes != int64(len(frame)) {
		t.Fatalf("want one capture of %d bytes, got %+v", len(frame), count)
	}
	cp := proofCheckpoint(t, s, child)
	state := parseState{turn: cp.turn}
	ok, signal, err := restoreCodexSignalWithEvidence(&state)
	if err != nil || !ok {
		t.Fatal("lost signal")
	}
	d := codexDigest("response")
	plan, err := s.planCodexProof(ctx, Inventory{}, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	sw, err := loadCodexLedgerSwap(ctx, tx, d, plan.origin)
	tx.Rollback()
	if err != nil {
		t.Fatal(err)
	}
	offsets := map[string]int64{}
	var raws []int64
	for _, g := range sw.Snapshot.Groups {
		for _, m := range g.Members {
			offsets[m.ID] = m.Candidate.Offset
			if m.Candidate.Kind == codexRawProof {
				raws = append(raws, m.Candidate.Offset)
				if m.Generation != signal.Generation || m.Unverified || (m.Boundary == "") != (m.Usage.Value.Input == 200 && !same) {
					t.Errorf("unexpected raw boundary offset=%d", m.Candidate.Offset)
				}
			}
		}
	}
	slices.Sort(raws)
	votes := map[int64]int64{}
	for _, g := range sw.Snapshot.Groups {
		for _, edge := range g.Relations {
			if edge.State == codexConfirmed && edge.Kind == codexRawVote {
				if (edge.Value.Input == 100 && offsets[edge.To] != 1516) || (edge.Value.Input == 200 && offsets[edge.To] != 2240) {
					t.Fatal("wrong raw partner")
				}
				votes[edge.Value.Input] = offsets[edge.From]
			}
		}
	}
	out := codexSettlement{Groups: sw.Snapshot.Groups}
	projected, err := s.PriceInvocations(ctx, InvocationPricingFilter{Client: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	var inputs []int64
	for _, call := range projected.Invocations {
		inputs = append(inputs, call.Legacy.Tokens["input_tokens"])
	}
	slices.Sort(inputs)
	want, n := []int64{42, 73, 100}, 1
	if same {
		want, n = []int64{42}, 2
	}
	t.Logf("before=%d cursor=%d decoded per frame=%d final=%+v pending=%v overflow=%t resets=%d raw=%v votes=%v projected=%v", before.cursor, cp.cursor, len(raw), count, state.codexRollout.RawProofs, state.codexRollout.ProofOverflow, changes["source_resets"], raws, votes, inputs)
	if cp.cursor != int64(len(raw)) || changes["source_resets"] != 0 || !slices.Equal(state.codexRollout.RawProofs, pending) || state.codexRollout.ProofOverflow ||
		!slices.Equal(raws, []int64{1516, 2240}) || votes[100] != 1067 || same && votes[200] != before.cursor || settlementVotes(out, codexRawVote, codexConfirmed) != n ||
		settlementVotes(out, codexGuardianVote, codexConfirmed) != 0 || !slices.Equal(inputs, want) {
		t.Error("incorrect settlement")
	}

}

// Inspect the internal capture separately so that the lifecycle cases
// above exercise the same entry point as ordinary inventory ingestion.
func TestGuardianRawPrefixCapture(t *testing.T) {
	for _, same := range []bool{false, true} {
		t.Run(map[bool]string{true: "matching", false: "other"}[same], func(t *testing.T) {
			ctx := t.Context()
			s := identityService(t)
			line := writeLegacyRawRequests(t, s)
			legacyFixture(t, s)
			child := treePath(s, "executor")
			if !same {
				line = treeUsage(t, treeChild, treeParent, "execution-turn", "origin", "later", "gpt-5.4", treeTokens(73, 1, 1), nil)
			}
			appendSource(t, child, line)
			raw, err := os.ReadFile(child)
			if err != nil {
				t.Fatal(err)
			}
			frame := rolloutEncoder(t).EncodeAll(raw, nil)
			writeRolloutBytes(t, child+".zst", frame)
			removeRollout(t, child)
			reads := countProofReads(s)
			inv, err := s.Inventory(ctx)
			if err != nil {
				t.Fatal(err)
			}
			round, err := s.BeginGuardianRound(ctx, inv)
			if err != nil || len(reads) != 0 {
				t.Fatalf("census reads=%v err=%v", reads, err)
			}
			src := round.plan.sources[child]
			if len(src.targets) != 4 {
				t.Fatalf("targets=%d", len(src.targets))
			}
			if err = round.ScanBatch(ctx, s, inv); err != nil {
				t.Fatal(err)
			}
			count := reads[child+".zst"]
			if count == nil {
				t.Fatal("compressed source never opened")
			}
			batch := *count
			cached := src.captured.Load()
			covers := cached != nil && cached.covers(src.targets)
			var selected []int64
			if cached != nil {
				for _, ms := range cached.proof.Members {
					for _, m := range ms {
						selected = append(selected, m.Candidate.Offset)
					}
				}
				slices.Sort(selected)
			}
			t.Logf("batch=%+v selected=%v covers=%t rawTail=%t", batch, selected, covers, cached != nil && cached.rawTail != nil)
			_, err = round.FinalizeInventory(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !covers || cached.rawTail != nil || batch.opens != 1 || batch.bytes != int64(len(frame)) || *count != batch {
				t.Errorf("want one capture, frame=%d batch=%+v total=%+v", len(frame), batch, count)
			}
		})
	}
}

func checkLegacyRawUpgrade(t *testing.T, root, copy200 string, run int64) {
	t.Helper()
	ctx := t.Context()
	s := openIdentityService(t, root)
	child := treePath(s, "executor")
	d := codexDigest("response")
	before := proofCheckpoint(t, s, child)
	inv, err := s.Inventory(ctx)
	if err != nil || len(inv.Mutated)+len(inv.Added)+len(inv.Removed)+len(inv.Appended) != 0 {
		t.Fatalf("expected unchanged inventory: %v %v", inv, err)
	}
	checkPreEvidenceRaw(t, before)
	if _, err = s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	check := func(stage string, appended bool) {
		t.Helper()
		cp := proofCheckpoint(t, s, child)
		state := parseState{turn: cp.turn}
		ok, signal, err := restoreCodexSignalWithEvidence(&state)
		if err != nil || !ok || signal.Generation == "" {
			t.Fatal("lost signal cursor")
		}
		pending := slices.Contains(state.codexRollout.RawProofs, d)
		plan, err := s.planCodexProof(ctx, Inventory{}, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		tx, err := s.Store.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		sw, err := loadCodexLedgerSwap(ctx, tx, d, plan.origin)
		tx.Rollback()
		if err != nil {
			t.Fatal(err)
		}
		offsets := map[string]int64{}
		raw := map[int64]int64{}
		for _, g := range sw.Snapshot.Groups {
			for _, m := range g.Members {
				offsets[m.ID] = m.Candidate.Offset
				if m.Candidate.Kind == codexRawProof {
					if m.Candidate.Source != child || m.Generation != signal.Generation || m.Unverified ||
						(m.Boundary == "") != (m.Usage.Value.Input == 200 && !appended) {
						t.Fatalf("%s: invalid raw identity or boundary at %d", stage, m.Candidate.Offset)
					}
					raw[m.Usage.Value.Input] = m.Candidate.Offset
				}
			}
		}
		votes := map[int64]int64{}
		for _, g := range sw.Snapshot.Groups {
			for _, edge := range g.Relations {
				if edge.State == codexConfirmed && edge.Kind == codexRawVote {
					if offsets[edge.To] != raw[edge.Value.Input] {
						t.Fatal("raw endpoint changed")
					}
					votes[edge.Value.Input] = offsets[edge.From]
				}
			}
		}
		out := codexSettlement{Groups: sw.Snapshot.Groups}
		projected, err := s.PriceInvocations(ctx, InvocationPricingFilter{Client: "codex"})
		if err != nil {
			t.Fatal(err)
		}
		var inputs []int64
		for _, call := range projected.Invocations {
			inputs = append(inputs, call.Legacy.Tokens["input_tokens"])
		}
		slices.Sort(inputs)
		rows := treeLedger(t, s)
		index := slices.IndexFunc(rows, func(row treeReadRow) bool { return row.key == codexLedgerKey(d, codexGuardian, treeParent) })
		wantCursor, wantInputs, wantVotes := before.cursor, []int64{42, 100}, 1
		if appended {
			wantCursor += int64(len(copy200) + 1)
			wantInputs = []int64{42}
			wantVotes = 2
		}
		bound := identityCount(t, s, `SELECT count(*) FROM usage_run_bindings b JOIN usage_events e USING(event_key)
WHERE b.run_id=? AND e.source_path=? AND e.source_offset<? AND e.input_tokens IN (42,100)`, run, child, before.cursor)
		t.Logf("%s cursor=%d pending=%t raw=%v votes=%v projected=%v original run bindings=%d", stage, cp.cursor, pending, raw, votes, inputs, bound)
		if cp.cursor != wantCursor || cp.size != cp.cursor || pending == appended || state.codexRollout.ProofOverflow ||
			len(raw) != 2 || raw[100] != 1516 || raw[200] != 2240 || votes[100] != 1067 || appended && votes[200] != before.cursor ||
			settlementVotes(out, codexRawVote, codexConfirmed) != wantVotes || settlementVotes(out, codexGuardianVote, codexConfirmed) != 0 ||
			!slices.Equal(wantInputs, inputs) || bound != len(wantInputs) || len(rows) != 2 || index < 0 || rows[index].measured == appended || (rows[index].warning == codexResponseConflict) != appended {
			t.Fatalf("%s inconsistent upgrade: %+v", stage, rows)
		}
	}
	check("upgrade", false)
	reads := countProofReads(s)
	if _, err = s.Scan(ctx); err != nil || len(reads) != 0 {
		t.Fatalf("unchanged scan: reads=%v err=%v", reads, err)
	}
	check("stable", false)
	if err := s.Store.Close(); err != nil {
		t.Fatal(err)
	}
	s = openIdentityService(t, root)
	reads = countProofReads(s)
	if _, err = s.Scan(ctx); err != nil || len(reads) != 0 {
		t.Fatalf("unchanged reopen: reads=%v err=%v", reads, err)
	}
	check("reopen", false)
	s.Open = nil
	appendSource(t, child, copy200)
	if changes, err := s.Scan(ctx); err != nil || changes["source_resets"] != 0 {
		t.Fatalf("append: %v err=%v", changes, err)
	}
	check("append", true)
	if _, warnings, err := s.Rebuild(ctx); err != nil || len(warnings) != 0 {
		t.Fatalf("rebuild: %v %v", warnings, err)
	}
	check("rebuild", true)
}

func TestGuardianProofReadBudget(t *testing.T) {
	ctx := t.Context()
	t.Run("compressed reset with partial tail", func(t *testing.T) {
		s := identityService(t)
		path := treePath(s, "mutated")
		original := rolloutMeta(childThread) + rolloutUsage(childThread, 1, 10, "obsoleteprompt")
		writeRolloutBytes(t, path, []byte(original))
		scanFacts(t, s)
		prior := proofCheckpoint(t, s, path).cursor

		// As in the compressed rollout reset and partial-record tests,
		// change the old usage and stop partway through the next message.
		replacement := rolloutMeta(childThread) + rolloutUsage(childThread, 1, 25, "currentpromptx")
		next := rolloutUsage(childThread, 2, 20, "nextprompt")
		raw := replacement + next[:strings.IndexByte(next, '\n')+5]
		frame := rolloutEncoder(t).EncodeAll([]byte(raw), nil)
		writeRolloutBytes(t, path+".zst", frame)
		removeRollout(t, path)
		reads := countProofReads(s)
		_, plan := proofInventory(t, s)
		item, err := s.prepareSourceForPlan(ctx, plan.sources[path].entry, false, nil, codexReplayEvidence{}, plan)
		if err != nil {
			t.Fatal(err)
		}
		defer item.close()
		count := reads[path+".zst"]
		cursor := int64(strings.LastIndexByte(raw, '\n') + 1)
		if !item.sourceMutated || item.r["source_resets"] != 1 || item.cursor != cursor || len(item.events) != 1 || item.events[0].Tokens["input_tokens"] != 25 {
			t.Fatalf("reset: cursor=%d events=%d stats=%v", item.cursor, len(item.events), item.r)
		}
		// This small frame fits in a single buffered read. The failed
		// prefix check already received the tail before the reset replay.
		if count == nil || count.opens != 2 || count.bytes != 2*int64(len(frame)) || item.readBytes != 2*int64(len(raw)) {
			t.Fatalf("prior=%d cursor=%d decoded per pass=%d charged=%d reads=%+v", prior, cursor, len(raw), item.readBytes, count)
		}
		t.Logf("prior=%d cursor=%d decoded per pass=%d charged=%d opens=%d physical=%d", prior, cursor, len(raw), item.readBytes, count.opens, count.bytes)
	})
	for _, kind := range []string{"plain", "compressed"} {
		t.Run(kind, func(t *testing.T) {
			s := codexTreeService(t)
			parent, child := proofPair(t, s)
			other := treePath(s, "unrelated")
			writeSource(t, other, treeMeta(t, treeParent, treeParent, nil), treeGuardian(t, "alone", "root", "", 42))
			padding := strings.Repeat("{\"type\":\"world_state\"}\n", 600)
			appendSource(t, parent, treeGuardian(t, "retry", "root", "gpt-5.4", 200), padding)
			appendSource(t, child, treeUsage(t, treeChild, treeParent, "execution-turn", "root", "retry", "gpt-5.4", treeTokens(200, 10, 10), nil), padding)
			var tail string
			if kind == "compressed" {
				tail = treeGuardian(t, "later", "root", "gpt-5.4", 100)
				encoder := rolloutEncoder(t)
				for _, path := range []string{child, parent} {
					raw, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					if path == parent {
						raw = append(raw, tail...)
					} // No newline, so no additional endpoint.
					writeRolloutBytes(t, path+".zst", encoder.EncodeAll(raw, nil))
					removeRollout(t, path)
				}
			}
			legacyFixture(t, s)
			before := treeLedger(t, s)
			reads := countProofReads(s)
			inv, p := proofInventory(t, s)
			if len(inv.Added)+len(inv.Mutated)+len(inv.Appended) != 0 || len(reads) != 0 || len(before) != 3 {
				t.Fatalf("expected three legacy rows and no file reads: %d %v", len(before), reads)
			}
			coordinator := ingest.NewCoordinator(inv.sources(), ingest.Options{RequirePlans: true})
			defer coordinator.Close()
			if _, err := s.planUsageInventory(ctx, coordinator, inv, p); err != nil {
				t.Fatal(err)
			}
			decisions := classifyUsageSources(inv, nil, s.Failures, p)
			for _, entry := range inv.Entries {
				skipped, err := coordinator.SkippedSource(entry.Path, ingest.ConsumerUsage)
				d := decisions[entry.Path]
				if err != nil || !skipped || d.body || d.reuse != (entry.Path == other) || d.supplement == d.reuse {
					t.Fatalf("shared plan %s: %+v skipped=%v err=%v", entry.Path, d, skipped, err)
				}
			}
			if len(p.byPath[child]) != 2 || len(p.byPath[parent]) != 2 || !p.pending[codexDigest("alone")] {
				t.Fatal("missed a non-winner or a single representation")
			}
			coordinator.ConsumerDone(ingest.ConsumerUsage)
			var calls int
			err := p.prepareSupplements(ctx, s, nil, s.Failures, func(item *preparedSource) error {
				calls++
				checkProofSupplement(t, s, item)
				if len(item.proof.Members) != 2 {
					t.Fatalf("got %d responses", len(item.proof.Members))
				}
				for _, ms := range item.proof.Members {
					if len(ms) != 1 || !ms[0].Usage.complete() || !codexIdentified(ms[0]) {
						t.Fatalf("missing explicit zeros: %+v", ms)
					}
				}
				physical := item.entry.source().PhysicalPath()
				count := reads[physical]
				decoded := item.cursor
				if item.entry.Path == parent {
					decoded += int64(len(tail))
				}
				if count == nil || count.opens != 1 || count.bytes <= 0 || kind == "plain" && (count.bytes >= item.cursor/2 || count.bytes != item.readBytes) ||
					kind == "compressed" && (count.bytes != item.entry.Size || item.readBytes != decoded) {
					t.Fatalf("%s count=%+v cursor=%d size=%d decoded=%d charged=%d", kind, count, item.cursor, item.entry.Size, decoded, item.readBytes)
				}
				t.Logf("%s %s opens=%d physical=%d cursor=%d logical charge=%d", kind, item.proof.Members[codexDigest("response")][0].Candidate.Kind, count.opens, count.bytes, item.cursor, item.readBytes)
				return nil
			})
			if err != nil || calls != 2 || len(reads) != 2 || !slices.Equal(treeLedger(t, s), before) {
				t.Fatalf("calls=%d reads=%v err=%v", calls, reads, err)
			}
		})
	}

	t.Run("known complete with native cumulative", func(t *testing.T) {
		// Nonzero fields survive the old encoding, including a cumulative
		// tail. Tagging that tail must not require either body.
		s := codexTreeService(t)
		parent, child := treePath(s, "parent"), treePath(s, "child")
		v := chunkUsage(100)
		writeSource(t, parent, treeMeta(t, treeParent, treeParent, nil), treeJSON(t, treeAt, "event_msg", map[string]any{
			"type": "raw_response_completed", "response_id": "response",
			"guardian": map[string]any{"parent_turn_id": "root"}, "token_usage": v}))
		lines := guardianChildLines(t, treeChild, treeParent, "response", "root", 100)
		lines[3] = treeUsage(t, treeChild, treeParent, "execution-turn", "root", "response", "gpt-5.4", v, v)
		writeSource(t, child, lines...)
		legacyFixture(t, s)
		reads := countProofReads(s)
		scanFacts(t, s)
		guardianGroup(t, s, false, 1)
		if len(reads) != 0 {
			t.Fatal("read complete original fields")
		}
		appendSource(t, child, treeLegacy(t, v, v))
		_, next := proofInventory(t, s)
		p, err := s.prepareSourceForPlan(ctx, next.sources[child].entry, false, nil, codexReplayEvidence{}, next)
		if err != nil {
			t.Fatal(err)
		}
		defer p.close()
		d := codexDigest("response")
		if p.codexReread || p.sourceMutated || p.proof.prefix == 0 || len(codexLocalEligibility(d, p.proof.Members[d])) != 1 {
			t.Fatal("failed to reuse the verified native tail")
		}
	})
	t.Run("missing reasoning", func(t *testing.T) {
		s := codexTreeService(t)
		parent, _ := proofPair(t, s)
		g := treeTokens(100, 10, 10)
		delete(g, "reasoning_output_tokens")
		writeSource(t, parent, treeMeta(t, treeParent, treeParent, nil), treeJSON(t, treeAt, "event_msg", map[string]any{
			"type": "raw_response_completed", "response_id": "response", "guardian": map[string]any{"parent_turn_id": "root"}, "token_usage": g}))
		legacyFixture(t, s)
		_, plan := proofInventory(t, s)
		item, err := plan.prepareSupplement(t.Context(), s, plan.sources[parent])
		if err != nil {
			t.Fatal(err)
		}
		defer item.close()
		checkProofSupplement(t, s, item)
		m := item.proof.Members[codexDigest("response")][0]
		if m.Usage.Known != codexAllBits || m.Usage.possible() {
			t.Fatal("omitted reasoning was treated as an explicit zero")
		}
	})

	t.Run("ineligible", func(t *testing.T) {
		for _, reason := range []string{"unequal", "other-turn", "known-omission", "joint-null"} {
			t.Run(reason, func(t *testing.T) {
				s := codexTreeService(t)
				parent, child := proofPair(t, s)
				g, b := treeTokens(100, 10, 10), treeTokens(100, 10, 10)
				turn := "root"
				switch reason {
				case "unequal":
					g = treeTokens(200, 10, 10)
				case "other-turn":
					turn = "other"
				case "known-omission":
					delete(g, "cache_write_input_tokens")
				case "joint-null":
					g["cached_input_tokens"] = nil
					b["cached_input_tokens"] = 0
				}
				writeSource(t, parent, treeMeta(t, treeParent, treeParent, nil), treeJSON(t, treeAt, "event_msg", map[string]any{
					"type": "raw_response_completed", "response_id": "response", "guardian": map[string]any{"parent_turn_id": turn}, "token_usage": g}))
				lines := guardianChildLines(t, treeChild, treeParent, "response", "root", 100)
				lines[3] = treeUsage(t, treeChild, treeParent, "execution-turn", "root", "response", "gpt-5.4", b, nil)
				writeSource(t, child, lines...)
				legacyFixture(t, s)
				reads := countProofReads(s)
				_, p := proofInventory(t, s)
				if len(p.byPath[child]) != 1 || len(p.byPath[parent]) != 1 {
					t.Fatal("missing committed candidates")
				}
				err := p.prepareSupplements(ctx, s, nil, nil, func(*preparedSource) error { return errors.New("ineligible pair") })
				if err != nil || len(reads) != 0 {
					t.Fatalf("reads=%v err=%v", reads, err)
				}
			})
		}
	})

	t.Run("late requester", func(t *testing.T) {
		s := codexTreeService(t)
		child, parent := treePath(s, "child"), treePath(s, "parent")
		writeSource(t, child, guardianChildLines(t, treeChild, treeParent, "response", "root", 100)...)
		legacyFixture(t, s)
		writeSource(t, parent, treeMeta(t, treeParent, treeParent, nil), treeGuardian(t, "response", "root", "", 100))
		inv, p := proofInventory(t, s)
		decisions := classifyUsageSources(inv, nil, nil, p)
		if !decisions[child].reuse || !decisions[parent].body {
			t.Fatalf("early plan: %+v", decisions)
		}
		// A late pre-evidence source needs both masks. No new shared
		// stream is available at this point.
		legacyFixture(t, s)
		reads := countProofReads(s)
		commit := codexProofCommit{path: parent, checkpoint: proofCheckpoint(t, s, parent), digests: []string{codexDigest("response")}}
		err := p.prepareSupplements(ctx, s, []codexProofCommit{commit}, nil, func(item *preparedSource) error {
			checkProofSupplement(t, s, item)
			return nil
		})
		if err != nil || len(reads) != 2 || reads[child].opens != 1 || reads[parent].opens != 1 {
			t.Fatalf("late plan: reads=%v err=%v", reads, err)
		}
	})

	t.Run("unknown until retry", func(t *testing.T) {
		s := codexTreeService(t)
		parent, child := proofPair(t, s)
		legacyFixture(t, s)
		checkpoint := proofCheckpoint(t, s, parent)
		s.Failures = ingest.NewFailureCache(nil)
		_, p := proofInventory(t, s)
		removeRollout(t, parent)
		err := p.prepareSupplements(ctx, s, nil, s.Failures, func(item *preparedSource) error {
			if item.entry.Path != child {
				t.Fatal("a vanished source was accepted")
			}
			return nil
		})
		if !ingest.NeedsRetry(err) || !s.Failures.NeedsRetry() || checkpoint != proofCheckpoint(t, s, parent) {
			t.Fatalf("read failure did not remain retryable: %v", err)
		}
		removeRollout(t, child)
		scanFacts(t, s)
		reads := countProofReads(s)
		inv, empty := proofInventory(t, s)
		if len(inv.Entries) != 0 || len(empty.byPath[parent]) == 0 || len(empty.byPath[child]) == 0 || !empty.pending[codexDigest("response")] || len(reads) != 0 {
			t.Fatal("lost retained digest with no active source")
		}
	})

	t.Run("old writer appends an independent response", func(t *testing.T) {
		s := codexTreeService(t)
		_, child := proofPair(t, s)
		legacyFixture(t, s)
		scanFacts(t, s)
		_, plan := proofInventory(t, s)
		before := plan.sources[child].cursor.Generation
		if before == "" {
			t.Fatal("missing original generation")
		}
		// The pre-evidence parser 16 format drops just this cursor binding.
		appendSource(t, child, treeUsage(t, treeChild, treeParent, "execution-turn", "root", "other", "gpt-5.4", treeTokens(200, 10, 10), nil))
		legacyFixture(t, s)
		_, mixed := proofInventory(t, s)
		if !mixed.pending[codexDigest("response")] || mixed.sources[child].cursor.Generation != "" {
			t.Fatal("missed a same-version legacy rewrite")
		}
		var verified bool
		err := mixed.prepareSupplements(ctx, s, nil, nil, func(item *preparedSource) error {
			checkProofSupplement(t, s, item)
			if item.entry.Path == child {
				ms := item.proof.Members[codexDigest("response")]
				verified = len(ms) == 1 && codexIdentified(ms[0]) && ms[0].Generation != before
			}
			return nil
		})
		if err != nil || !verified {
			t.Fatalf("mixed writer verification=%v err=%v", verified, err)
		}
	})

	t.Run("old dual requires local replay", func(t *testing.T) {
		s := scannedProofDual(t)
		path := treePath(s, "dual")
		reads := countProofReads(s)
		_, p := proofInventory(t, s)
		var calls int
		err := p.prepareSupplements(ctx, s, nil, nil, func(item *preparedSource) error {
			checkProofSupplement(t, s, item)
			calls++
			d := codexDigest("response")
			if got := codexLocalEligibility(d, item.proof.Members[d]); len(got) != 1 || got[0].Kind != codexDualVote {
				t.Fatalf("dual endpoints: %+v", got)
			}
			return nil
		})
		if err != nil || calls != 1 || reads[path].opens != 1 || reads[path].bytes != p.sources[path].entry.Size {
			t.Fatalf("calls=%d reads=%v err=%v", calls, reads, err)
		}
	})
	t.Run("old dual equivalent compression", func(t *testing.T) {
		checkProofDualCompression(t, scannedProofDual(t))
	})
	t.Run("old dual compressed with appended request", checkProofDualCompressedAppend)
}

func checkProofDualCompressedAppend(t *testing.T) {
	ctx := t.Context()
	s := openIdentityService(t, t.TempDir())
	path := treePath(s, "dual")
	// The same native, legacy and independent request sequence as
	// TestCodexRolloutAttributionAppendedPairCountsOneReplacedEvent.
	u := treeTokens(100, 10, 5)
	writeSource(t, path, treeMeta(t, treeParent, treeParent, nil), treeContext(t, "turn", "turn", "gpt-5.4"),
		treeUsage(t, treeParent, treeParent, "turn", "turn", "paired", "", u, u))
	legacyFixture(t, s)
	appendSource(t, path, treeLegacy(t, u, u))
	legacyFixture(t, s)
	before := proofCheckpoint(t, s, path)
	ledger := treeLedger(t, s)
	if len(ledger) != 1 || ledger[0].pair != "dual" || ledger[0].input != 100 {
		t.Fatalf("expected one dual request: %+v", ledger)
	}
	appendSource(t, path, treeUsage(t, treeParent, treeParent, "turn", "turn", "later", "", u, treeTokens(200, 20, 10)))
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	frame := rolloutEncoder(t).EncodeAll(raw, nil)
	writeRolloutBytes(t, path+".zst", frame)
	removeRollout(t, path)
	reads := countProofReads(s)
	inv, plan := proofInventory(t, s)
	decision := classifyUsageSources(inv, nil, s.Failures, plan)[path]
	if !decision.body || decision.reuse || decision.replay || len(reads) != 0 {
		t.Fatalf("unexpected initial plan: %+v reads=%v", decision, reads)
	}
	item, err := s.prepareSourceForPlan(ctx, plan.sources[path].entry, decision.replay, nil, codexReplayEvidence{}, plan)
	if err != nil {
		t.Fatal(err)
	}
	defer item.close()
	if item.checkpointOnly || item.codexReread || item.sourceMutated || item.reset || item.r["source_resets"] != 0 ||
		item.proof == nil || item.proof.prefix != before.cursor || item.cursor != int64(len(raw)) || item.readBytes != item.cursor {
		t.Fatalf("expected append from %d to %d, got cursor=%d charge=%d stats=%v", before.cursor, len(raw), item.cursor, item.readBytes, item.r)
	}
	later := codexDigest("later")
	added := item.proof.Members[later]
	if len(item.proof.Members) != 1 || len(added) != 1 || added[0].Candidate.Offset != before.cursor ||
		added[0].Usage.Value.Input != 100 || added[0].Cumulative == nil || added[0].Cumulative.Value.Input != 200 {
		t.Fatalf("expected only the appended request: %+v", item.proof.Members)
	}
	if !ingest.MatchPrefix(before.hash, ingest.PrefixProof{Digest: hash(raw[:before.cursor])}, false) ||
		!ingest.MatchPrefix(item.anchorHash, ingest.PrefixProof{Digest: hash(raw)}, false) {
		t.Fatal("checkpoint does not cover the exact raw prefix and appended bytes")
	}
	count := reads[path+".zst"]
	if len(reads) != 1 || count == nil || count.opens != 1 || count.bytes != int64(len(frame)) {
		t.Fatalf("prefix=%d decoded=%d charge=%d frame=%d reads=%+v", before.cursor, len(raw), item.readBytes, len(frame), count)
	}
	suffix := preparedSource{proof: item.proof}
	if err := suffix.encodeProof(ctx, item.state, plan.limit); err != nil {
		t.Fatal(err)
	}
	if item.proofBytes <= suffix.proofBytes || item.weight() < item.readBytes+item.proofBytes {
		t.Fatalf("uncharged prefix evidence: proof=%d suffix=%d weight=%d", item.proofBytes, suffix.proofBytes, item.weight())
	}
	round, err := s.BeginGuardianRound(ctx, inv)
	if err != nil {
		t.Fatal(err)
	}
	round.plan = plan
	writer := usageWriter{s: s, ctx: ctx, round: round}
	defer writer.abort()
	if committed, err := writer.write(item, false); err != nil || !committed {
		t.Fatalf("append committed=%v err=%v", committed, err)
	}
	after := proofCheckpoint(t, s, path)
	got := treeLedger(t, s)
	if !ingest.CompressedIdentity(after.identity) || after.cursor != item.cursor || after.hash != item.anchorHash ||
		len(got) != 2 || !slices.Contains(got, ledger[0]) || item.r["imported"] != 0 || item.r["replaced"] != 0 || len(round.before) != 1 {
		t.Fatalf("expected one new request: ledger=%+v stats=%v", got, item.r)
	}
	calls := 0
	commit := codexProofCommit{path: path, checkpoint: after, digests: []string{later}}
	err = plan.prepareSupplements(ctx, s, []codexProofCommit{commit}, s.Failures, func(supplement *preparedSource) error {
		checkProofSupplement(t, s, supplement)
		calls++
		d := codexDigest("paired")
		votes := codexLocalEligibility(d, supplement.proof.Members[d])
		if supplement.readBytes != 0 || supplement.proof.generation != item.proof.generation ||
			len(votes) != 1 || votes[0].Kind != codexDualVote || votes[0].Value.Input != 100 {
			t.Fatalf("prefix supplement charge=%d votes=%+v", supplement.readBytes, votes)
		}
		return nil
	})
	if err != nil || calls != 1 || len(reads) != 1 || count.opens != 1 || count.bytes != int64(len(frame)) ||
		proofCheckpoint(t, s, path) != after || !slices.Equal(treeLedger(t, s), got) {
		t.Fatalf("supplements=%d reads=%+v err=%v", calls, count, err)
	}
	// This unit consumes the prefix supplement above. Whole-round
	// publication and final counts are covered by TestGuardianRoundCommitBoundaries.
	t.Logf("prefix=%d opens=%d physical=%d decoded=%d proof=%d suffixProof=%d new=1 dual=100",
		before.cursor, count.opens, count.bytes, item.readBytes, item.proofBytes, suffix.proofBytes)
}

func scannedProofDual(t *testing.T) *Service {
	t.Helper()
	s := openIdentityService(t, t.TempDir())
	path := treePath(s, "dual")
	v := treeTokens(100, 10, 10)
	writeSource(t, path, treeMeta(t, treeParent, treeParent, nil), treeContext(t, "root", "root", "gpt-5.4"),
		treeUsage(t, treeParent, treeParent, "root", "root", "response", "gpt-5.4", v, v), treeLegacy(t, v, v))
	legacyFixture(t, s)
	return s
}

func checkProofDualCompression(t *testing.T, s *Service) {
	t.Helper()
	ctx := t.Context()
	path := treePath(s, "dual")
	before := proofCheckpoint(t, s, path)
	ledger := treeLedger(t, s)
	if len(ledger) != 1 || ledger[0].pair != "dual" || ledger[0].input != 100 {
		t.Fatalf("expected one dual request: %+v", ledger)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	frame := rolloutEncoder(t).EncodeAll(raw, nil)
	writeRolloutBytes(t, path+".zst", frame)
	removeRollout(t, path)
	reads := countProofReads(s)
	inv, plan := proofInventory(t, s)
	decision := classifyUsageSources(inv, nil, s.Failures, plan)[path]
	if !decision.body || decision.reuse || decision.replay || len(reads) != 0 {
		t.Fatalf("unexpected initial plan: %+v reads=%v", decision, reads)
	}
	item, err := s.prepareSourceForPlan(ctx, plan.sources[path].entry, decision.replay, nil, codexReplayEvidence{}, plan)
	if err != nil {
		t.Fatal(err)
	}
	defer item.close()
	if !item.checkpointOnly || item.sourceMutated || item.reset || item.r["source_resets"] != 0 ||
		item.proof == nil || len(item.proof.Members) != 0 || item.readBytes != int64(len(raw)) {
		t.Fatal("physical conversion must only update checkpoint metadata")
	}
	round, err := s.BeginGuardianRound(ctx, inv)
	if err != nil {
		t.Fatal(err)
	}
	round.plan = plan
	writer := usageWriter{s: s, ctx: ctx, round: round}
	defer writer.abort()
	if committed, err := writer.write(item, false); err != nil || !committed {
		t.Fatalf("checkpoint committed=%v err=%v", committed, err)
	}
	after := proofCheckpoint(t, s, path)
	if !ingest.CompressedIdentity(after.identity) || after.cursor != before.cursor || after.hash != before.hash ||
		after.turn != before.turn || after.cumulative != before.cumulative || !slices.Equal(treeLedger(t, s), ledger) {
		t.Fatal("metadata commit changed the logical checkpoint or request")
	}
	var calls int
	commit := codexProofCommit{path: path, checkpoint: after}
	err = plan.prepareSupplements(ctx, s, []codexProofCommit{commit}, s.Failures, func(supplement *preparedSource) error {
		checkProofSupplement(t, s, supplement)
		calls++
		if supplement.readBytes != 0 {
			t.Errorf("charged %d decoded bytes again after checkpoint commit", supplement.readBytes)
		}
		d := codexDigest("response")
		got := codexLocalEligibility(d, supplement.proof.Members[d])
		if len(got) != 1 || got[0].Kind != codexDualVote || got[0].Value.Input != 100 {
			t.Fatalf("lost dual evidence: %+v", got)
		}
		return nil
	})
	if err != nil || calls != 1 {
		t.Fatalf("supplements=%d err=%v", calls, err)
	}
	count := reads[path+".zst"]
	if len(reads) != 1 || count == nil || count.opens != 1 || count.bytes != int64(len(frame)) {
		t.Fatalf("compressed reads=%+v, want one open and %d bytes", count, len(frame))
	}
	t.Logf("opens=%d physical=%d decoded=%d dual=100", count.opens, count.bytes, item.readBytes)
}

func TestGuardianGenerationContinuity(t *testing.T) {
	for _, change := range []string{"rebuild", "append", "compress", "truncate", "missing then same", "missing then reused"} {
		t.Run(change, func(t *testing.T) {
			s := codexTreeService(t)
			_, child := proofPair(t, s)
			scanFacts(t, s)
			_, prior := proofInventory(t, s)
			generation := prior.sources[child].cursor.Generation
			if generation == "" {
				t.Fatal("scan did not bind the source generation")
			}
			reads := countProofReads(s)
			_, stable := proofInventory(t, s)
			err := stable.prepareSupplements(t.Context(), s, nil, nil, func(*preparedSource) error { return errors.New("reopened verified pair") })
			if err != nil || len(reads) != 0 {
				t.Fatalf("unchanged pair reads=%v err=%v", reads, err)
			}
			s.Open = nil
			raw, err := os.ReadFile(child)
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "append":
				appendSource(t, child, treeUsage(t, treeChild, treeParent, "execution-turn", "root", "next", "gpt-5.4", treeTokens(200, 10, 10), nil))
			case "compress":
				writeRolloutBytes(t, child+".zst", rolloutEncoder(t).EncodeAll(raw, nil))
				removeRollout(t, child)
			case "truncate":
				lines := guardianChildLines(t, treeChild, treeParent, "response", "root", 100)
				writeSource(t, child, lines[:3]...)
			case "missing then same", "missing then reused":
				removeRollout(t, child)
				scanFacts(t, s)
				if cp := proofCheckpoint(t, s, child); cp.changed >= 0 {
					t.Fatal("missing source still active")
				}
				if change == "missing then same" {
					writeRolloutBytes(t, child, raw)
				} else {
					writeSource(t, child, guardianChildLines(t, treeChild, treeParent, "response", "root", 200)...)
				}
			}
			_, next := proofInventory(t, s)
			src := next.sources[child]
			p, err := s.prepareSourceForPlan(t.Context(), src.entry, change == "rebuild", nil, codexReplayEvidence{}, next)
			if err != nil {
				t.Fatal(err)
			}
			defer p.close()
			if err := p.validate(); err != nil {
				t.Fatal(err)
			}
			reset := change == "truncate" || change == "missing then reused"
			if p.proof == nil || p.proof.generation == "" || (p.proof.generation != generation) != reset ||
				p.sourceMutated != reset || (p.r["source_resets"] != 0) != reset {
				t.Fatalf("generation after %s: old=%s new=%+v mutated=%v stats=%v", change, generation, p.proof, p.sourceMutated, p.r)
			}
			if change == "append" && (p.proof.prefix != src.checkpoint.cursor || len(p.proof.Members) != 1 || len(p.proof.Members[codexDigest("next")]) != 1) {
				t.Fatal("append did not reuse verified prefix")
			}
			if change == "compress" && (p.cursor != int64(len(raw)) || len(p.proof.Members) != 0) {
				t.Fatal("equivalent compression replayed prior records")
			}
			if reset && len(p.proof.Members[codexDigest("response")]) != 0 && change == "truncate" {
				t.Fatal("truncated request survived replay")
			}
		})
	}

	t.Run("validate after a subsequent scan", func(t *testing.T) {
		s := codexTreeService(t)
		_, child := proofPair(t, s)
		legacyFixture(t, s)
		_, p := proofInventory(t, s)
		item, err := p.prepareSupplement(t.Context(), s, p.sources[child])
		if err != nil {
			t.Fatal(err)
		}
		defer item.close()
		appendSource(t, child, treeContext(t, "another", "root", "gpt-5.4"))
		scanFacts(t, s)
		tx, err := s.Store.DB.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err := item.validateSupplement(t.Context(), tx); !ingest.NeedsRetry(err) {
			t.Fatalf("stale checkpoint accepted: %v", err)
		}
	})

	t.Run("legacy tail and covered interval", func(t *testing.T) {
		s := codexTreeService(t)
		path := treePath(s, "review")
		lines := chunkReview(t)
		writeSource(t, path, lines...)
		_, p := proofInventory(t, s)
		item, err := s.prepareSourceForPlan(t.Context(), p.sources[path].entry, false, nil, codexReplayEvidence{}, p)
		if err != nil {
			t.Fatal(err)
		}
		defer item.close()
		if ParserVersion != 16 || item.proof == nil || len(item.proof.Covered) != 1 || len(item.proof.Members) != 2 || len(item.events) != 1 {
			t.Fatalf("lost cumulative interval: %+v events=%d", item.proof, len(item.events))
		}
	})
}
