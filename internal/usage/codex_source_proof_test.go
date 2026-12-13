package usage

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
)

// Keep the same checkpoint fields as the source reader. Test inputs are
// serialized JSONL, never pre-filled candidates or invented cursor contents.
type proofRollout struct {
	path, generation, signal, prefix string
	cursor                           int64
	state                            parseState
	members                          map[string][]codexEvidenceMember
	rereads                          int
}

func (f *proofRollout) read(t *testing.T) *codexSourceProof {
	t.Helper()
	info, err := os.Stat(f.path)
	if err != nil {
		t.Fatal(err)
	}
	src := ingest.ObserveSource("codex", f.path, 0, info)
	var replay codexReplayEvidence
	for {
		state := parseState{codexCumulative: map[string]map[string]int64{}}
		var prior codexCursorEvidence
		var verify func(ingest.PrefixProof) bool
		start := int64(0)
		if !replay.reread && f.cursor > 0 {
			start = f.cursor
			verify = func(p ingest.PrefixProof) bool { return ingest.MatchPrefix(f.prefix, p, false) }
			state.session, state.model, state.turn = f.state.session, f.state.model, f.signal
			state.codexCumulative = f.state.codexCumulative
			_, prior, err = restoreCodexSignalWithEvidence(&state)
			if err != nil || prior.Generation != f.generation {
				t.Fatalf("restore checkpoint: %v", err)
			}
		}
		c, err := newCodexProofReducer(&state, src.Path, start, replay, f.generation, prior)
		if err != nil {
			t.Fatal(err)
		}
		emit := func(v map[string]any, offset int64) {
			event, _ := parse("codex", v, &state, src.Path, offset)
			c.observe(v, offset, event)
		}
		capture, err := ingest.ReadRollout(context.Background(), src, func(path string) (io.ReadCloser, error) {
			return os.Open(path)
		}, start, nil, verify, func(r ingest.Record) {
			if r.Malformed {
				t.Fatal("invalid fixture")
			}
			c.accept(r.Value, r.Offset, emit)
		})
		if err != nil {
			t.Fatal(err)
		}
		result, err := c.reduceWithProof(context.Background(), nil, func(digest, id string) (codexEvidenceMember, error) {
			for _, m := range f.members[digest] {
				if m.ID == id {
					return m, nil
				}
			}
			return codexEvidenceMember{}, errCodexEvidence
		})
		if err != nil {
			t.Fatal(err)
		}
		if c.revisit {
			if result != nil || f.rereads > 2 {
				t.Fatal("published an abandoned pass or failed to converge")
			}
			replay = c.replay
			replay.reread = true
			f.rereads++
			continue
		}
		f.signal, err = storedCodexTurnWithEvidence(state, f.generation, result.Vectors)
		if err != nil {
			t.Fatal(err)
		}
		f.state, f.cursor = state, capture.Cursor
		f.prefix = ingest.PackPrefix(capture.Complete.Anchor, capture.Complete.Digest, false)
		if f.members == nil {
			f.members = make(map[string][]codexEvidenceMember)
		}
		for digest := range f.members {
			f.members[digest], _ = result.reconcile(digest, f.members[digest])
		}
		for digest := range result.Members {
			if _, found := f.members[digest]; !found {
				f.members[digest], _ = result.reconcile(digest, nil)
			}
		}
		return result
	}
}

// The second raw can only match a later copy. The intervening execution
// closes the first request even though the same digest has already occurred.
func TestGuardianRawBeforeNextCopyAcrossAppend(t *testing.T) {
	ctx := t.Context()
	const response = "response"
	digest := codexDigest(response)
	a, b := treeTokens(100, 10, 20), treeTokens(200, 10, 20)
	a["cache_write_input_tokens"] = 1
	a["reasoning_output_tokens"], b["reasoning_output_tokens"] = 2, 2
	native := func(id string, counts map[string]any) string {
		return treeUsage(t, treeChild, treeParent, "execution-turn", "origin", id, "gpt-5.4", counts, nil)
	}
	raw := func(counts map[string]any) string {
		return treeJSON(t, treeAt, "event_msg", map[string]any{"type": "raw_response_completed", "response_id": response, "token_usage": counts})
	}
	copy200 := native(response, b)
	lines := guardianChildLines(t, treeChild, treeParent, response, "origin", 200)[:3]
	lines = append(lines, copy200, native(response, a), raw(a), native("another", treeTokens(42, 1, 1)), raw(b))
	b["cache_write_input_tokens"] = nil
	request := treeJSON(t, treeAt, "event_msg", map[string]any{"type": "raw_response_completed", "response_id": response,
		"guardian": map[string]any{"parent_turn_id": "origin", "model": "gpt-5.4"}, "token_usage": b})
	prefix := int64(len(strings.Join(lines, "\n")) + 1)
	for _, mode := range []string{"append", "one capture"} {
		t.Run(mode, func(t *testing.T) {
			s := codexTreeService(t)
			child := treePath(s, "executor")
			writeSource(t, treePath(s, "requester"), treeMeta(t, treeParent, treeParent, nil), request)
			check := func(stage string, complete bool) {
				t.Helper()
				cp := proofCheckpoint(t, s, child)
				state := parseState{turn: cp.turn}
				if ok, _, err := restoreCodexSignalWithEvidence(&state); err != nil || !ok {
					t.Fatalf("restore: %v", err)
				}
				pending := slices.Contains(state.codexRollout.RawProofs, digest)
				plan, err := s.planCodexProof(ctx, Inventory{}, nil, 0)
				if err != nil {
					t.Fatal(err)
				}
				tx, err := s.Store.DB.BeginTx(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				sw, err := loadCodexLedgerSwap(ctx, tx, digest, plan.origin)
				tx.Rollback()
				if err != nil {
					t.Fatal(err)
				}
				var executions, raws []int64
				var nextID string
				for _, g := range sw.Snapshot.Groups {
					for _, m := range g.Members {
						switch m.Candidate.Kind {
						case codexExecution:
							executions = append(executions, m.Usage.Value.Input)
							if m.Candidate.Offset == prefix {
								nextID = m.ID
							}
						case codexRawProof:
							raws = append(raws, m.Usage.Value.Input)
						}
					}
				}
				for _, g := range sw.Snapshot.Groups {
					for _, r := range g.Relations {
						if r.Kind == codexRawVote && r.State == codexConfirmed && r.Value.Input == 200 && r.From != nextID {
							t.Fatal("raw200 crossed the intervening execution")
						}
					}
				}
				slices.Sort(executions)
				slices.Sort(raws)
				out := codexSettlement{Groups: sw.Snapshot.Groups}
				votes := settlementVotes(out, codexRawVote, codexConfirmed)
				got, err := s.projectedReader().priceInvocations(ctx, InvocationPricingFilter{Client: "codex"})
				if err != nil {
					t.Fatal(err)
				}
				var inputs []int64
				for _, call := range got.Invocations {
					inputs = append(inputs, call.Legacy.Tokens["input_tokens"])
				}
				slices.Sort(inputs)
				rows := treeLedger(t, s)
				i := slices.IndexFunc(rows, func(row treeReadRow) bool {
					return row.key == codexLedgerKey(digest, codexGuardian, treeParent)
				})
				wantCursor := prefix
				wantExec, wantRaw, wantInputs := []int64{100, 200}, []int64{100}, []int64{42, 100}
				wantAmount := int64(100)
				if complete {
					wantCursor += int64(len(copy200) + 1)
					wantExec, wantRaw, wantInputs = append(wantExec, 200), append(wantRaw, 200), []int64{42}
					wantAmount = 0
				}
				t.Logf("%s cursor=%d pending=%t overflow=%t executions=%v raw=%v votes=%d inputs=%v", stage, cp.cursor, pending, state.codexRollout.ProofOverflow, executions, raws, votes, inputs)
				if cp.cursor != wantCursor || cp.size != cp.cursor || pending == complete || state.codexRollout.ProofOverflow ||
					!slices.Equal(executions, wantExec) || !slices.Equal(raws, wantRaw) || votes != len(wantRaw) ||
					settlementVotes(out, codexGuardianVote, codexConfirmed) != 0 || !slices.Equal(inputs, wantInputs) ||
					len(rows) != 2 || i < 0 || rows[i].measured == complete || rows[i].input != wantAmount || (rows[i].warning == codexResponseConflict) != complete {
					t.Errorf("%s: inconsistent cursor, proof or measurement: %+v", stage, rows)
				}
			}
			if mode == "append" {
				writeSource(t, child, lines...)
				if _, err := s.scanGuardian(ctx); err != nil {
					t.Fatal(err)
				}
				check("prefix", false)
				appendSource(t, child, copy200)
			} else {
				writeSource(t, child, append(slices.Clone(lines), copy200)...)
			}
			if changes, err := s.scanGuardian(ctx); err != nil || changes["source_resets"] != 0 {
				t.Fatalf("scan=%v err=%v", changes, err)
			}
			check("scan", true)
			if _, warnings, err := s.rebuildGuardian(ctx); err != nil || len(warnings) != 0 {
				t.Fatalf("rebuild warnings=%v err=%v", warnings, err)
			}
			check("rebuild", true)
		})
	}
}

func TestGuardianSourceProofEndpoints(t *testing.T) {
	meta := treeMeta(t, treeParent, treeParent, nil)
	turn := treeContext(t, "turn", "turn", "gpt-5.4")
	usage := treeTokens(100, 10, 10)
	native := func(v, total map[string]any) string {
		return treeUsage(t, treeParent, treeParent, "turn", "turn", "response", "gpt-5.4", v, total)
	}
	digest := codexDigest("response")

	// Reuse the recorded Guardian sampling-loop fixture from #139. Its
	// last snapshot covers two requests, not a dual write for the retry.
	t.Run("guardian reconsideration interval", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "review.jsonl")
		lines := chunkReview(t)
		writeSource(t, file, lines[:len(lines)-1]...)
		split := proofRollout{path: file, generation: newCodexGeneration()}
		split.read(t)
		appendSource(t, file, lines[len(lines)-1])
		tail := split.read(t)
		full := proofRollout{path: file, generation: split.generation}
		whole := full.read(t)
		if split.rereads == 0 || !reflect.DeepEqual(tail, whole) || !reflect.DeepEqual(split.members, full.members) {
			t.Fatal("interval replay and whole-source evidence differ")
		}
		if len(whole.Events) != 1 || whole.Events[0].Tokens["input_tokens"] != 100 ||
			len(whole.Members) != 2 || len(whole.Legacy) != 1 || len(whole.Covered) != 1 {
			t.Fatalf("events=%d, native groups=%d, legacy=%d, covered=%d", len(whole.Events), len(whole.Members), len(whole.Legacy), len(whole.Covered))
		}
		old := whole.Covered[0]
		if old.Partner != "" || !old.Last.complete() || !old.Total.complete() ||
			old.Last.Value.Input != 300 || old.Total.Value.Input != 600 {
			t.Fatal("covered snapshot lost its original components or became a dual endpoint")
		}
		for _, want := range []struct {
			id                string
			input, cumulative int64
		}{{"denied", 200, 300}, {"retry", 300, 600}} {
			key := codexDigest(want.id)
			ms := whole.Members[key]
			if len(ms) != 1 || !ms[0].valid(key) || !ms[0].Usage.complete() || !ms[0].Cumulative.complete() ||
				ms[0].Usage.Value.Input != want.input || ms[0].Cumulative.Value.Input != want.cumulative ||
				ms[0].Legacy != nil || len(codexLocalEligibility(key, ms)) != 0 {
				t.Fatalf("unexpected evidence for %s", want.id)
			}
		}
		if full.state.codexRollout.NativeTail.AwaitingOld || whole.Vectors.NativeID != whole.Members[codexDigest("retry")][0].ID {
			t.Fatal("closed interval left an open tail")
		}
	})

	// Codex rollout responses: new-first and old-first have distinct
	// pairing rules. A checkpoint can follow either complete JSONL line.
	t.Run("dual write in either order", func(t *testing.T) {
		exact, old := native(usage, usage), treeLegacy(t, usage, usage)
		for _, pair := range [][]string{{exact, old}, {old, exact}} {
			file := filepath.Join(t.TempDir(), "rollout.jsonl")
			gen := newCodexGeneration()
			writeSource(t, file, meta, turn, pair[0])
			split := proofRollout{path: file, generation: gen}
			head := split.read(t)
			if pair[0] == old {
				if head.Vectors.LegacyID == "" || !head.Vectors.LegacyLast.complete() || !head.Vectors.LegacyTotal.complete() {
					t.Fatal("legacy checkpoint lost its identity or masks")
				}
			} else if head.Vectors.NativeID == "" || !head.Vectors.NativeUsage.complete() || !head.Vectors.NativeCumulative.complete() {
				t.Fatal("native checkpoint lost its identity or masks")
			}
			appendSource(t, file, pair[1])
			tail := split.read(t)
			full := proofRollout{path: file, generation: gen}
			whole := full.read(t)
			if !reflect.DeepEqual(split.members, full.members) || !reflect.DeepEqual(tail.Vectors, whole.Vectors) ||
				!reflect.DeepEqual(tail.Legacy, whole.Legacy) || len(tail.Events) != 0 || len(whole.Events) != 0 {
				t.Fatal("split and whole-source pair differ")
			}
			if (split.rereads > 0) != (pair[0] == old) {
				t.Fatal("only the published old-first event requires replay")
			}
			ms := split.members[digest]
			if len(ms) != 1 || ms[0].Legacy == nil || !ms[0].valid(digest) || tail.Vectors.NativeID != ms[0].ID ||
				ms[0].Legacy.Offset == ms[0].Candidate.Offset || ms[0].Legacy.At != treeAt {
				t.Fatal("missing endpoints")
			}
			votes := codexLocalEligibility(digest, ms)
			if len(votes) != 1 || votes[0].Kind != codexDualVote || votes[0].From != ms[0].ID || votes[0].To != ms[0].dualID() {
				t.Fatal("dual endpoints did not independently confirm the same vector")
			}
		}
	})

	// Historical token_count can omit components. The accepted legacy
	// delta and the explicit zeroes on the native line cannot fill them.
	t.Run("paired fallback is not a complete witness", func(t *testing.T) {
		sparse := treeTokens(100, 10, 10)
		delete(sparse, "cache_write_input_tokens")
		file := filepath.Join(t.TempDir(), "rollout.jsonl")
		writeSource(t, file, meta, turn, treeOwnerSettings(t, treeParent, "fast"), native(usage, usage))
		f := proofRollout{path: file, generation: newCodexGeneration()}
		f.read(t)
		original := f.members[digest][0]
		appendSource(t, file, treeOwnerSettings(t, treeParent, "standard"), treeLegacy(t, sparse, usage))
		result := f.read(t)
		m := f.members[digest][0]
		if len(result.Events) != 0 || !m.Candidate.Corroborated || m.Candidate.Pair != "dual" || m.Legacy == nil ||
			m.Legacy.Last.Known != codexAllBits || m.Legacy.Last.Omitted != codexWriteBit || m.Legacy.Last.Present != codexAllBits&^codexWriteBit ||
			!m.Legacy.Total.complete() || !m.Usage.complete() || m.Usage.Value.CacheWrite != 0 || len(codexLocalEligibility(digest, f.members[digest])) != 0 {
			t.Fatal("normalized equality was promoted to a complete dual proof")
		}
		if m.ID != original.ID || m.Candidate.Facts.ExecutedTier != "fast" || f.state.codexPricing.Tier != "standard" {
			t.Fatal("tail fill changed the original identity or pricing facts")
		}
	})

	// The two cumulative series can have different baselines in one
	// rollout (session-tree attribution architecture, normal dual writes).
	t.Run("separate cumulative bases", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "rollout.jsonl")
		writeSource(t, file, meta, turn, native(usage, treeTokens(300, 30, 30)), treeLegacy(t, usage, usage))
		f := proofRollout{path: file, generation: newCodexGeneration()}
		result := f.read(t)
		m := f.members[digest][0]
		if m.Candidate.Pair != "dual" || m.Candidate.Corroborated || len(result.Events) != 0 ||
			m.Cumulative.Value.Input != 300 || m.Legacy.Total.Value.Input != 100 || len(codexLocalEligibility(digest, f.members[digest])) != 0 {
			t.Fatal("pairing lost the original cumulative endpoints")
		}
	})

	// raw_response_completed uses the local execution context. The normal
	// reader remembers a raw-first digest, then replays on its native line.
	t.Run("ordinary raw on either side and withdrawal", func(t *testing.T) {
		raw := treeJSON(t, treeAt, "event_msg", map[string]any{"type": "raw_response_completed", "response_id": "response", "token_usage": usage})
		exact := native(usage, usage)
		for _, pair := range [][]string{{exact, raw}, {raw, exact}} {
			file := filepath.Join(t.TempDir(), "rollout.jsonl")
			writeSource(t, file, meta, turn, pair[0])
			f := proofRollout{path: file, generation: newCodexGeneration()}
			head := f.read(t)
			if pair[0] == raw && (len(head.Events)+len(head.Members) != 0 || !slices.Contains(f.state.codexRollout.RawProofs, digest)) {
				t.Fatal("ordinary raw became an invocation or lost its replay marker")
			}
			appendSource(t, file, pair[1])
			f.read(t)
			full := proofRollout{path: file, generation: f.generation}
			result := full.read(t)
			ms := f.members[digest]
			votes := codexLocalEligibility(digest, ms)
			if len(ms) != 2 || !reflect.DeepEqual(f.members, full.members) || len(result.Events) != 0 || len(votes) != 1 ||
				votes[0].Kind != codexRawVote || votes[0].Value.Input != 100 || (f.rereads > 0) != (pair[0] == raw) {
				t.Fatal("raw association changed across a checkpoint")
			}
			// A full replacement no longer contains the raw observation.
			writeSource(t, file, meta, turn, exact)
			reset := proofRollout{path: file, generation: newCodexGeneration()}
			replacement := reset.read(t)
			kept, removed := replacement.reconcile(digest, ms)
			if len(kept) != 1 || len(removed) != 2 || !slices.Contains(removed, votes[0].From) || !slices.Contains(removed, votes[0].To) ||
				len(codexLocalEligibility(digest, kept)) != 0 || kept[0].Candidate.Usage.Input != 100 {
				t.Fatal("replacement retained the old proof or discarded the standalone measurement")
			}
		}
	})

	// The legacy format predates cache-write accounting. Keep its two
	// snapshots separate even if the admitted four counters match.
	t.Run("legacy snapshots retain their own presence", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "rollout.jsonl")
		last := map[string]any{"input_tokens": 100, "cached_input_tokens": 10, "output_tokens": 10}
		writeSource(t, file, meta, turn, treeLegacy(t, last, usage))
		f := proofRollout{path: file, generation: newCodexGeneration()}
		head := f.read(t)
		if len(head.Events) != 1 || head.Events[0].Tokens["input_tokens"] != 100 || len(head.Members) != 0 ||
			len(head.Legacy) != 1 || head.Legacy[0].ID != head.Vectors.LegacyID || head.Legacy[0].Partner != "" ||
			head.Vectors.LegacyLast.Omitted != codexWriteBit|codexReasoningBit|codexTotalBit ||
			!head.Vectors.LegacyTotal.complete() || head.Vectors.LegacyTotal.Value.CacheWrite != 0 {
			t.Fatal("legacy snapshots were reconstructed from the admitted event")
		}
	})

	// Local fork rollouts retain the original thread_id on copied native
	// records. No original file is needed for the owner check.
	t.Run("exclude copied execution", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "fork.jsonl")
		writeSource(t, file, treeMeta(t, treeChild, treeChild, map[string]any{"forked_from_id": treeParent}),
			native(usage, usage), treeStart(t, treeLater, "local", nil), treeContext(t, "local", "local", "gpt-5.4"),
			treeUsage(t, treeChild, treeChild, "local", "local", "local-response", "gpt-5.4", usage, usage))
		f := proofRollout{path: file, generation: newCodexGeneration()}
		result := f.read(t)
		local := result.Members[codexDigest("local-response")]
		if f.state.codexRollout.Counts.InheritedExact != 1 || len(result.Members) != 1 || len(local) != 1 ||
			local[0].Candidate.Thread != treeChild || result.Vectors.NativeID != local[0].ID {
			t.Fatal("copied parent response entered the child's evidence")
		}
	})

	// The upstream Guardian path supplies a parent turn independently of
	// the child's local turn. The owner response closes a withheld opening.
	t.Run("guardian and local owner", func(t *testing.T) {
		dir := t.TempDir()
		parent := proofRollout{path: filepath.Join(dir, "parent.jsonl"), generation: newCodexGeneration()}
		writeSource(t, parent.path, meta, treeGuardian(t, "response", "parent-turn", "gpt-5.4", 100))
		parent.read(t)
		child := proofRollout{path: filepath.Join(dir, "child.jsonl"), generation: newCodexGeneration()}
		lines := guardianChildLines(t, treeChild, treeParent, "response", "parent-turn", 100)
		writeSource(t, child.path, lines[:len(lines)-1]...)
		child.read(t)
		appendSource(t, child.path, lines[len(lines)-1])
		child.read(t)
		full := proofRollout{path: child.path, generation: child.generation}
		full.read(t)
		g, e := parent.members[digest][0], child.members[digest][0]
		if !reflect.DeepEqual(full.members, child.members) || child.rereads == 0 || !g.valid(digest) || !e.valid(digest) ||
			g.Candidate.Kind != codexGuardian || g.Candidate.Turn != "parent-turn" || e.Candidate.Turn != "execution-turn" ||
			!codexMatchingRequester(e.Candidate, g.Candidate) || !g.Usage.complete() || e.Usage != g.Usage || g.Cumulative != nil ||
			len(codexLocalEligibility(digest, []codexEvidenceMember{e, g})) != 0 {
			t.Fatal("lost the verified requester or created a local proof across sources")
		}
	})

	// The recorded 19 compactions had native and legacy forms in
	// different turns. A checkpoint before the old form triggers a replay.
	t.Run("cross-turn compaction", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "rollout.jsonl")
		writeSource(t, file, meta, native(usage, nil), treeJSON(t, treeAt, "compacted", map[string]any{"compaction_response_id": "response"}),
			treeContext(t, "following", "turn", "gpt-5.4"))
		f := proofRollout{path: file, generation: newCodexGeneration()}
		head := f.read(t)
		if !head.Vectors.Compact.complete() || head.Vectors.CompactID != f.members[digest][0].ID {
			t.Fatal("unresolved compaction lost its original locator")
		}
		appendSource(t, file, treeLegacy(t, usage, usage))
		tail := f.read(t)
		full := proofRollout{path: file, generation: f.generation}
		whole := full.read(t)
		m := f.members[digest][0]
		if !reflect.DeepEqual(f.members, full.members) || !reflect.DeepEqual(tail.Legacy, whole.Legacy) ||
			f.rereads == 0 || m.Candidate.Pair != "compaction" || m.Legacy != nil || len(tail.Events) != 0 ||
			len(tail.Legacy) != 1 || tail.Legacy[0].Partner != m.ID || tail.Legacy[0].Turn != "following" ||
			!tail.Legacy[0].Last.complete() || len(codexLocalEligibility(digest, f.members[digest])) != 0 {
			t.Fatal("compaction pairing confused with a cumulative vote")
		}
	})
}
