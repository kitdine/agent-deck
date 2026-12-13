package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/session"
)

// Keep the pre-evidence reducer and row operations from ec54229a only as
// unit controls for stored records, mixed keys and incomplete prior facts.
func compactCodexCandidates(rows []codexResponseCandidate) []codexResponseCandidate {
	slices.SortFunc(rows, codexCandidateOrder)
	return slices.CompactFunc(rows, func(a, b codexResponseCandidate) bool {
		return a.Source == b.Source && a.Offset == b.Offset && a.Kind == b.Kind
	})
}

// chooseCodexMeasurement distinguishes evidence of occurrence from evidence
// of an exact vector. Conflicting primary records need an independently
// associated vote for a unique vector. Source and order never select tokens.
func chooseCodexMeasurement(primary, proof []codexResponseCandidate) (codexResponseCandidate, bool) {
	vectors, votes := map[codexTokenVector]bool{}, map[codexTokenVector]bool{}
	for _, r := range primary {
		if r.Usage != nil {
			vectors[*r.Usage] = true
			if r.Corroborated {
				votes[*r.Usage] = true
			}
		}
	}
	if len(vectors) != 1 {
		for _, vote := range proof {
			if vote.Usage == nil || !vectors[*vote.Usage] {
				continue
			}
			for _, r := range primary {
				if r.Usage != nil && *r.Usage == *vote.Usage &&
					(vote.Kind == codexGuardian && codexMatchingRequester(r, vote) ||
						vote.Kind == codexRawProof && r.Source == vote.Source && r.Turn == vote.Turn) {
					votes[*vote.Usage] = true
				}
			}
		}
		if len(votes) != 1 {
			return primary[0], false
		}
		vectors = votes
	}
	var chosen codexResponseCandidate
	for _, r := range primary {
		if r.Usage != nil && vectors[*r.Usage] && (chosen.Usage == nil || chosen.Model == "" && r.Model != "") {
			chosen = r
		}
	}
	return chosen, chosen.Usage != nil
}

func settleCodexResponse(digest string, candidates []codexResponseCandidate) []Event {
	candidates = compactCodexCandidates(candidates)
	executions := make(map[string][]codexResponseCandidate)
	guardians := make(map[string][]codexResponseCandidate)
	var proof []codexResponseCandidate
	for _, r := range candidates {
		switch r.Kind {
		case codexExecution:
			executions[r.Thread] = append(executions[r.Thread], r)
		case codexGuardian:
			guardians[r.Thread] = append(guardians[r.Thread], r)
			proof = append(proof, r)
		case codexRawProof:
			proof = append(proof, r)
		}
	}

	// An unlinked parent representation cannot stand for a second request
	// when an execution of that response ID is already independently proven.
	matches := make(map[string]string)
	contested := make(map[string]bool)
	for requester, parent := range guardians {
		for thread, child := range executions {
			for _, r := range child {
				if !slices.ContainsFunc(parent, func(g codexResponseCandidate) bool { return codexMatchingRequester(r, g) }) {
					continue
				}
				if prior := matches[requester]; prior != "" && prior != thread {
					contested[requester] = true
				}
				matches[requester] = thread
			}
		}
	}
	var out []Event
	reconciled := make(map[string]bool)
	withoutOwner := make(map[string]bool)
	for _, requester := range slices.Sorted(maps.Keys(guardians)) {
		if !contested[requester] {
			continue
		}
		var possible []codexResponseCandidate
		var owners []string
		for thread, child := range executions {
			if withoutOwner[thread] {
				continue
			}
			if !slices.ContainsFunc(child, func(r codexResponseCandidate) bool {
				return slices.ContainsFunc(guardians[requester], func(g codexResponseCandidate) bool { return codexMatchingRequester(r, g) })
			}) {
				continue
			}
			owners = append(owners, thread)
			possible = append(possible, child...)
		}
		if len(owners) < 2 {
			continue
		}
		slices.SortFunc(possible, codexCandidateOrder)
		r, measured := chooseCodexMeasurement(possible, nil)
		// The requester is just a storage anchor. The scope tells readers
		// this occurrence has no verified tree position.
		anchor := guardians[requester][0]
		anchor.Usage, anchor.Facts, anchor.Model = r.Usage, nil, ""
		if measured && !slices.ContainsFunc(possible, func(other codexResponseCandidate) bool {
			return other.Model != r.Model
		}) {
			anchor.Model = r.Model
		}
		out = append(out, codexLedgerEvent(codexLedgerKey(digest, codexGuardian, requester),
			"unplaced", anchor, measured, true, candidates))
		reconciled[requester] = true
		for _, owner := range owners {
			withoutOwner[owner] = true
		}
	}
	for thread, rows := range executions {
		if withoutOwner[thread] {
			continue
		}
		r, measured := chooseCodexMeasurement(rows, proof)
		scope, anchor := codexExecution, thread
		for requester, matched := range matches {
			if !contested[requester] && matched == thread && r.Requester == requester &&
				slices.ContainsFunc(guardians[requester], func(g codexResponseCandidate) bool { return codexMatchingRequester(r, g) }) {
				scope, anchor = codexGuardian, requester
				reconciled[requester] = true
				break
			}
		}
		out = append(out, codexLedgerEvent(codexLedgerKey(digest, scope, anchor), codexExecution, r,
			measured, !measured || r.Pair == "compaction_partial", candidates))
	}
	for requester, rows := range guardians {
		if reconciled[requester] {
			continue
		}
		r, measured := chooseCodexMeasurement(rows, nil)
		measured = measured && len(executions) == 0 && len(guardians) == 1
		out = append(out, codexLedgerEvent(codexLedgerKey(digest, codexGuardian, requester), codexGuardian, r,
			measured, !measured, candidates))
	}
	slices.SortFunc(out, func(a, b Event) int { return strings.Compare(a.Key, b.Key) })
	return out
}

// codexLedgerGroups uses the event_key index for each touched digest, without
// querying separately for every response written to a busy rollout.
func codexLedgerGroups(ctx context.Context, tx *sql.Tx, digests []string) (map[string][]codexLedgerRow, error) {
	encoded, err := json.Marshal(digests)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT e.event_key,e.session_id,e.event_id,e.source_path,e.event_at,e.source_offset,p.facts_json
FROM json_each(?) d
CROSS JOIN usage_events e ON e.event_key >= 'codex:response:'||d.value||':' AND e.event_key < 'codex:response:'||d.value||':~'
JOIN usage_request_facts p ON p.event_key=e.event_key
ORDER BY e.event_key`, string(encoded))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	existing := make(map[string][]codexLedgerRow)
	for rows.Next() {
		var r codexLedgerRow
		var raw string
		if err = rows.Scan(&r.key, &r.session, &r.turn, &r.path, &r.at, &r.offset, &raw); err != nil {
			return nil, err
		}
		var facts RequestFacts
		if err = facts.Scan(raw); err != nil {
			return nil, err
		}
		if facts.codexResponse == nil {
			continue
		}
		r.evidence = *facts.codexResponse
		digest := codexResponseDigest(r.key)
		existing[digest] = append(existing[digest], r)
	}
	return existing, rows.Err()
}

func publishCodexLedger(ctx context.Context, tx *sql.Tx, existing []codexLedgerRow, events []Event, affected map[string][2]string, stats map[string]int) error {
	old := make(map[string]codexLedgerRow, len(existing))
	for _, row := range existing {
		old[row.key] = row
		affected["codex\x00"+row.session] = [2]string{"codex", row.session}
		if !slices.ContainsFunc(events, func(e Event) bool { return e.Key == row.key }) {
			if _, err := tx.ExecContext(ctx, "DELETE FROM usage_events WHERE event_key=?", row.key); err != nil {
				return err
			}
		}
	}
	for _, e := range events {
		prior, exists := old[e.Key]
		move := exists && (prior.path != e.SourcePath || prior.session != e.SessionID || prior.turn != e.EventID ||
			prior.at != e.EventAt || prior.offset != e.SourceOffset || prior.evidence.Scope != e.Facts.codexResponse.Scope ||
			prior.evidence.Measured != e.Facts.codexResponse.Measured)
		if move {
			// A source/owner move must not carry the old run's channel.
			if _, err := tx.ExecContext(ctx, "DELETE FROM usage_run_bindings WHERE event_key=?", e.Key); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE usage_events
SET session_id=?,event_id=?,run_id=NULL WHERE event_key=?`, e.SessionID, e.EventID, e.Key); err != nil {
				return err
			}
		}
		rowChanged, factsChanged, err := upsertCodexLedgerEvent(ctx, tx, e)
		if err != nil {
			return err
		}
		if !exists {
			stats["imported"]++
		} else if rowChanged || factsChanged || move {
			// replaced counts every event updated counts, a change that only
			// completes its facts included; whole-source rereads are added
			// once per source where the reread is decided.
			stats["updated"]++
			stats["replaced"]++
		}
		if (!exists || move) && e.Facts.codexResponse.Measured && e.Facts.codexResponse.Scope == codexExecution {
			if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO usage_run_bindings(event_key,run_id)
SELECT ?,s.run_id FROM usage_run_sources s JOIN usage_runs r ON r.id=s.run_id AND r.client='codex'
WHERE s.path=? AND ? >= s.start_offset AND ? < s.end_offset
AND (s.start_hash<>'' OR rtrim(?,'Z')>=rtrim(r.started_at,'Z'))
ORDER BY s.run_id LIMIT 1`, e.Key, e.SourcePath, e.SourceOffset, e.SourceOffset, e.EventAt); err != nil {
				return err
			}
		}
		affected["codex\x00"+e.SessionID] = [2]string{"codex", e.SessionID}
	}
	return nil
}

// The digest already has a settled owner. Generic upsert's physical-path
// priority applies to duplicate legacy files, not to response attribution.
func upsertCodexLedgerEvent(ctx context.Context, tx *sql.Tx, e Event) (rowChanged, factsChanged bool, err error) {
	raw, err := encodeRequestFacts(e)
	if err != nil {
		return false, false, err
	}
	result, err := tx.ExecContext(ctx, upsertUsageEventSQL, usageEventValues(e)...)
	if err != nil {
		return false, false, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, false, err
	}
	prior := sql.NullString{}
	err = tx.QueryRowContext(ctx, "SELECT facts_json FROM usage_request_facts WHERE event_key=?", e.Key).Scan(&prior)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, false, err
	}
	if prior != raw {
		_, err = tx.ExecContext(ctx, upsertRequestFactsSQL, e.Key, raw.String)
	}
	return n > 0, prior != raw, err
}

// The original reducer kept unbound ordinary raw records in the
// compatibility list. Its cursor omitted a wait if an execution of the
// same digest had appeared anywhere in this initial capture. The proof
// output alone cannot reproduce that input to a same-version upgrade.
func legacyCandidates(t *testing.T, p *preparedSource) map[string][]codexResponseCandidate {
	t.Helper()
	if !p.found && len(p.state.codexRollout.RawProofs) > 0 {
		state := parseState{codexCumulative: map[string]map[string]int64{}}
		c := codexSourceReducer{state: &state, path: p.entry.Path}
		consume := func(record ingest.Record) {
			if record.Malformed {
				t.Fatal("unexpected malformed raw fixture")
			}
			c.accept(record.Value, record.Offset, func(v map[string]any, offset int64) {
				event, _ := parse("codex", v, &state, p.entry.Path, offset)
				c.observe(v, offset, event)
			})
		}
		capture, err := ingest.ReadRollout(t.Context(), p.entry.source(), func(path string) (io.ReadCloser, error) { return os.Open(path) }, 0, nil, nil, consume)
		if err != nil || capture.Cursor != p.cursor || capture.Validate() != nil {
			t.Fatalf("invalid initial raw capture: %v", err)
		}
		_, candidates := c.reduce()
		if c.revisit || state.codexRollout.ProofOverflow {
			t.Fatal("expected one bounded legacy capture")
		}
		p.state.codexRollout.RawProofs = slices.DeleteFunc(state.codexRollout.RawProofs, func(d string) bool { return c.seenExecutions[d] })
		return candidates
	}
	out := make(map[string][]codexResponseCandidate)
	for d, members := range p.proof.Members {
		for _, m := range members {
			out[d] = append(out[d], m.Candidate)
		}
	}
	return out
}

// legacyFixture constructs old-format unit inputs. Upgrade acceptance uses
// a separate historical executable. Reuse the parser and transaction here and
// persist the pre-evidence members and turn with the frozen reducer above.
// Only these fixtures require a physical answer different from the read view.
func legacyFixture(t *testing.T, s *Service) {
	t.Helper()
	ctx := t.Context()
	if err := s.ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	inv, plan := proofInventory(t, s)
	for _, entry := range inv.Entries {
		p, err := s.prepareSourceForPlan(ctx, entry, false, nil, codexReplayEvidence{}, plan)
		if err != nil {
			t.Fatal(err)
		}
		defer p.close()
		if p.unchanged {
			continue
		}
		if err := p.validate(); err != nil {
			t.Fatal(err)
		}
		var candidates map[string][]codexResponseCandidate
		if p.proof != nil {
			candidates = legacyCandidates(t, p)
		}
		tx, err := s.Store.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if p.proof != nil {
			affected := make(map[string][2]string)
			for digest, all := range candidates {
				old, err := codexLedgerGroups(ctx, tx, []string{digest})
				if err != nil {
					t.Fatal(err)
				}
				for _, row := range old[digest] {
					for _, c := range row.evidence.Representations {
						if !p.reset || c.Source != entry.Path {
							all = append(all, c)
						}
					}
				}
				if err := publishCodexLedger(ctx, tx, old[digest], settleCodexResponse(digest, all), affected, p.r); err != nil {
					t.Fatal(err)
				}
			}
			if err := rebuildSessions(ctx, tx, affected); err != nil {
				t.Fatal(err)
			}
			p.state.turn, p.proof = storedCodexTurn(p.state), nil
		}
		if err := s.publishPrepared(ctx, tx, p, nil); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
}

func (f treeFixture) legacyFixture(t *testing.T) {
	t.Helper()
	if _, err := session.Scan(t.Context(), f.index.DB, f.service.Home); err != nil {
		t.Fatal(err)
	}
	legacyFixture(t, f.service)
}
