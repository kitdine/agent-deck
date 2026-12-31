package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

const codexResponsePrefix = "codex:response:"
const codexResponseConflict = "session_tree_response_conflict"

const codexMeasuredSQL = `(e.event_key NOT GLOB 'codex:response:*' OR
	COALESCE(json_extract(f.facts_json,'$.codex_rollout.measured'),1)=1)`
const codexExecutionSQL = `(e.event_key NOT GLOB 'codex:response:*' OR
	COALESCE(json_extract(f.facts_json,'$.codex_rollout.scope'),'execution')='execution')`

func invocationReadClauses(supported, own bool) []string {
	if !supported {
		return nil
	}
	if own {
		return []string{codexMeasuredSQL, codexExecutionSQL}
	}
	return []string{codexMeasuredSQL}
}

// Only allowlisted facts from a captured source generation enter this
// evidence. The response digest is part of the event key. Source and
// location are needed to retract just the superseded representation.
type codexResponseCandidate struct {
	Source, Thread, Turn, At, Role, Kind string
	Requester, RootTurn, Model, Pair     string
	LegacyKey                            string `json:",omitempty"`
	LegacyOffset                         int64  `json:",omitempty"`
	Offset                               int64
	LocalStart                           int64 `json:",omitempty"`
	Index                                int
	Usage                                *codexTokenVector
	Facts                                *RequestFacts
	Compaction, Corroborated             bool
}

type codexResponseEvidence struct {
	Scope    string `json:"scope"`
	Measured bool   `json:"measured"`
	Warning  string `json:"warning,omitempty"`
	// CountedBy names the telemetry observation that stands for the response
	// in the totals, and Held keeps the response as pending. In both states it
	// has no tokens of its own. The store package reads and edits this
	// encoding, so its fields and their order are fixed.
	CountedBy       string                   `json:"counted_by,omitempty"`
	Held            bool                     `json:"held,omitempty"`
	Representations []codexResponseCandidate `json:"representations"`
	// When the charged row survives a conflict, its original evidence stays
	// intact. Votes from the latest verified capture are kept separately.
	Active *[]codexResponseCandidate `json:"active_representations,omitempty"`
}

// unpaid reports a measured response whose row holds no tokens.
func (e codexResponseEvidence) unpaid() bool { return e.CountedBy != "" || e.Held }

// proven reports a response with established usage, whoever holds its tokens.
// It decides whose history a row is. Only Measured says that the row counts.
func (e codexResponseEvidence) proven() bool { return e.Measured || e.unpaid() }

// hasProjection reports a parent projection among the representations.
func (e codexResponseEvidence) hasProjection() bool {
	return slices.ContainsFunc(e.Representations, func(r codexResponseCandidate) bool { return r.Kind == codexGuardian })
}

// withholdCodexTokens returns the event as the row of a response that holds no
// tokens. Everything needed to count it later stays in its evidence.
func withholdCodexTokens(e Event, countedBy string, held bool) Event {
	facts, evidence := *e.Facts, *e.Facts.codexResponse
	evidence.Measured, evidence.CountedBy, evidence.Held, evidence.Warning = false, countedBy, held, ""
	if held {
		evidence.Warning = store.CodexRecountAmbiguous
	}
	facts.codexResponse = &evidence
	e.Facts, e.Model, e.Tokens = &facts, "", (&codexTokenVector{}).tokens()
	return e
}

// codexLedgerRow is a stored response. The model and vector are its proven
// usage, also when the row itself holds no tokens.
type codexLedgerRow struct {
	key, session, turn, path, at string
	offset                       int64
	run                          sql.NullInt64
	evidence                     codexResponseEvidence
	facts                        RequestFacts
	model                        string
	vector                       store.UsageEvidenceVector
}

func (r codexLedgerRow) activeRepresentations() []codexResponseCandidate {
	if r.evidence.Active != nil {
		return *r.evidence.Active
	}
	if strings.HasPrefix(r.path, "detached:") {
		return nil
	}
	return r.evidence.Representations
}

func codexResponseDigest(key string) string {
	s, ok := strings.CutPrefix(key, codexResponsePrefix)
	if !ok {
		return ""
	}
	digest, _, _ := strings.Cut(s, ":")
	return digest
}

// Keep the digest first so all its independently scoped representations can
// be looked up in the event_key index. A verified Guardian transfer uses the
// requester key in either arrival order.
func codexLedgerKey(digest, scope, thread string) string {
	return codexResponsePrefix + digest + ":" + scope + ":" + thread
}

func codexCandidateOrder(a, b codexResponseCandidate) int {
	if a.Source != b.Source {
		return strings.Compare(b.Source, a.Source)
	}
	if a.Offset < b.Offset {
		return -1
	}
	if a.Offset > b.Offset {
		return 1
	}
	return strings.Compare(a.Kind, b.Kind)
}

func compactCodexCandidates(rows []codexResponseCandidate) []codexResponseCandidate {
	slices.SortFunc(rows, codexCandidateOrder)
	return slices.CompactFunc(rows, func(a, b codexResponseCandidate) bool {
		return a.Source == b.Source && a.Offset == b.Offset && a.Kind == b.Kind
	})
}

func codexMatchingRequester(execution, guardian codexResponseCandidate) bool {
	return execution.Requester != "" && execution.Requester == guardian.Thread &&
		execution.RootTurn != "" && execution.RootTurn == guardian.Turn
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

func codexLedgerEvent(key, scope string, r codexResponseCandidate, measured, warn bool, all []codexResponseCandidate) Event {
	facts := RequestFacts{Source: "codex_jsonl", Association: "rollout_response", ObservedAt: r.At}
	if measured && r.Facts != nil {
		facts = *r.Facts
	}
	e := Event{Key: key, Client: "codex", SessionID: r.Thread, EventID: r.Turn, EventAt: r.At,
		SourcePath: r.Source, SourceOffset: r.Offset, TurnIndex: r.Index, Facts: &facts}
	if measured {
		e.Model, e.Tokens = r.Model, r.Usage.tokens()
	}
	facts.codexResponse = &codexResponseEvidence{Scope: scope, Measured: measured, Representations: all}
	if warn {
		facts.codexResponse.Warning = codexResponseConflict
	}
	return e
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
	rows, err := tx.QueryContext(ctx, `SELECT e.event_key,e.session_id,e.event_id,e.source_path,e.event_at,e.source_offset,p.facts_json,b.run_id,
e.model,e.input_tokens,e.cached_input_tokens,e.output_tokens,e.cache_read_tokens,e.cache_creation_tokens,e.cache_write_5m_tokens,e.cache_write_1h_tokens,e.cache_write_tokens,
COALESCE(c.input_tokens,0),COALESCE(c.output_tokens,0)
FROM json_each(?) d
CROSS JOIN usage_events e ON e.event_key >= 'codex:response:'||d.value||':' AND e.event_key < 'codex:response:'||d.value||':~'
JOIN usage_request_facts p ON p.event_key=e.event_key
LEFT JOIN usage_run_bindings b ON b.event_key=e.event_key
LEFT JOIN codex_recount_seats c ON c.digest=d.value
ORDER BY e.event_key`, string(encoded))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	existing := make(map[string][]codexLedgerRow)
	for rows.Next() {
		var r codexLedgerRow
		var raw string
		var input, output int64
		if err = rows.Scan(&r.key, &r.session, &r.turn, &r.path, &r.at, &r.offset, &raw, &r.run, &r.model, &r.vector.Input, &r.vector.CachedInput, &r.vector.Output,
			&r.vector.Read, &r.vector.Creation, &r.vector.Write5m, &r.vector.Write1h, &r.vector.Write, &input, &output); err != nil {
			return nil, err
		}
		var facts RequestFacts
		if err = facts.Scan(raw); err != nil {
			return nil, err
		}
		if facts.codexResponse == nil {
			continue
		}
		r.evidence, r.facts = *facts.codexResponse, facts
		if r.evidence.unpaid() {
			if r.vector, err = store.CodexStoredCharge(raw, r.path, r.offset, input, output); err != nil {
				return nil, err
			}
			r.model, r.vector.Model = r.vector.Model, ""
		}
		digest := codexResponseDigest(r.key)
		existing[digest] = append(existing[digest], r)
	}
	return existing, rows.Err()
}

func codexDigestsForSource(ctx context.Context, tx *sql.Tx, path string, alternatives bool) ([]string, error) {
	// The usual ownership lookup uses the source index. In a replacement a
	// losing representation can live in the surviving winner's facts.
	query := `SELECT event_key FROM usage_events WHERE source_path IN (?,?) AND event_key GLOB 'codex:response:*'`
	args := []any{path, sourceid.Detached(sourceid.Key{Client: sourceid.Codex, Stored: path}).Stored}
	if alternatives {
		query += `
UNION SELECT p.event_key FROM usage_request_facts p
WHERE p.event_key GLOB 'codex:response:*'
AND (EXISTS(SELECT 1 FROM json_each(p.facts_json,'$.codex_rollout.representations')
		WHERE json_extract(value,'$.Source')=?)
  OR EXISTS(SELECT 1 FROM json_each(p.facts_json,'$.codex_rollout.active_representations')
		WHERE json_extract(value,'$.Source')=?))`
		args = append(args, path, path)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			return nil, err
		}
		out = append(out, codexResponseDigest(key))
	}
	return out, rows.Err()
}

// Once the cursor has dropped pending turn digests, use committed execution
// representations to confirm a match before replaying the source. A response
// can be stored under another source's ledger row.
func (c *codexSourceReducer) checkPendingContextOverflow(ctx context.Context, q usageQueryer, prefix int64) error {
	if !c.fromCursor || c.revisit || !c.state.codexRollout.PendingContextOverflow || len(c.contexts) == 0 {
		return nil
	}
	turns, err := json.Marshal(slices.Sorted(maps.Keys(c.contexts)))
	if err != nil {
		return err
	}
	source, err := json.Marshal(c.path)
	if err != nil {
		return err
	}
	return q.QueryRowContext(ctx, `SELECT EXISTS(
SELECT 1 FROM usage_request_facts p
CROSS JOIN json_each(p.facts_json,'$.codex_rollout.representations') r
WHERE p.event_key GLOB 'codex:response:*' AND instr(p.facts_json,?)>0
AND json_extract(r.value,'$.Source')=? AND json_extract(r.value,'$.Offset')<?
AND json_extract(r.value,'$.Kind')='execution'
AND json_extract(r.value,'$.Turn') IN (SELECT value FROM json_each(?))
AND (json_extract(r.value,'$.Index')=0
  OR (json_extract(r.value,'$.Model')='' AND NOT json_extract(r.value,'$.Compaction')))
)`, string(source), c.path, prefix, string(turns)).Scan(&c.revisit)
}

func publishCodexResponses(ctx context.Context, tx *sql.Tx, p *preparedSource, affected map[string][2]string) error {
	responses := p.codexResponses
	if p.reset && p.checkpoint.parserVersion >= codexRolloutOwnershipVersion {
		// A whole reread replaces everything this source published. A response
		// the reread no longer yields has to be settled again without it, for
		// an in-place reread (a boundary found on append, a parser upgrade, a
		// rebuild) as much as for a rewritten source. The rows this source
		// owns are found by its path. A representation it lost to another
		// source's row takes a scan of every response, done only where one
		// source changes what it yields: a rewrite, a parser upgrade, or
		// a replay with newly captured evidence.
		recheckCopies := p.sourceMutated || p.codexReread || p.pendingReplay.Pending() ||
			p.checkpoint.parserVersion != currentUsageRevision(p.entry.Client)
		digests, err := codexDigestsForSource(ctx, tx, p.entry.Path, recheckCopies)
		if err != nil {
			return err
		}
		for _, digest := range digests {
			if _, present := responses[digest]; !present {
				responses[digest] = nil
			}
		}
	}
	if len(responses) == 0 {
		return nil
	}
	digests := slices.Sorted(maps.Keys(responses))
	groups, err := codexLedgerGroups(ctx, tx, digests)
	if err != nil {
		return err
	}
	legacyClaims := make(map[string]int)
	for _, candidates := range responses {
		for _, candidate := range candidates {
			if candidate.LegacyKey != "" {
				legacyClaims[candidate.LegacyKey]++
			}
		}
	}
	var fresh []Event
	var freshAliases []codexLedgerAlias
	booked, err := bookedLegacyKeys(ctx, tx, legacyClaims)
	if err != nil {
		return err
	}
	var bound, boundKnown bool
	// Nothing outside this loop can add pending evidence before it ends, and
	// what the loop itself adds is in held.
	var pendingEvidence bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_correction_evidence
	  WHERE client='codex' AND kind='pending' AND record_family='codex_response')`).Scan(&pendingEvidence); err != nil {
		return err
	}
	peers := make(codexPeerSources)
	for _, digest := range digests {
		if p.recount.Rewritten(digest) {
			// An earlier response of this source made it certain.
			current, err := codexLedgerGroups(ctx, tx, []string{digest})
			if err != nil {
				return err
			}
			groups[digest] = current[digest]
		}
		existing, pending := groups[digest], responses[digest]
		tailPair := p.codexTailPair
		tailApplied := false
		for _, row := range existing {
			for _, prior := range row.activeRepresentations() {
				if prior.Source != p.entry.Path {
					verified, err := peers.add(ctx, tx, prior.Source)
					if err != nil {
						return err
					}
					if !verified {
						continue
					}
				}
				if !p.reset || prior.Source != p.entry.Path {
					if tailPair != nil && tailPair.Digest == digest && prior.Source == p.entry.Path &&
						prior.Offset == tailPair.Offset && prior.Kind == codexExecution {
						prior.Pair, prior.Corroborated = "dual", tailPair.Corroborated
						prior.LegacyKey, prior.LegacyOffset = tailPair.LegacyKey, tailPair.LegacyOffset
						if prior.Model == "" {
							prior.Model = tailPair.Model
						}
						tailApplied = true
					}
					pending = append(pending, prior)
				}
			}
		}
		if tailPair != nil && tailPair.Digest == digest && !tailApplied {
			// Never suppress a legacy measurement if its committed companion
			// disappeared since that source checkpoint was published.
			return ingest.SourceFailure(p.entry.source(), errUsageSourceChanged)
		}
		plan, err := mergeCodexHistory(ctx, tx, digest, existing, pending,
			func(old codexLedgerRow) bool {
				return p.replayComplete() && p.reset && old.path == p.entry.Path
			}, p.entry.Path, p.anchorHash)
		if err != nil {
			return err
		}
		settled := plan.events
		existing = plan.existing
		var rebindPending map[string]bool
		if p.sourceMutated {
			rebindPending = uniqueRolloutCandidateKeys(settled)
		}
		admitted := make([]Event, 0, len(settled))
		direct, contested := true, plan.contested()
		var dualWrites []codexLedgerAlias
		for _, event := range settled {
			alias, hold, err := p.matchCommittedDualWrite(ctx, tx, event, legacyClaims, booked)
			if err != nil {
				return err
			}
			if hold {
				plan.held[replayPosition(event, "codex_response")] = true
				if prior, unpaid := plan.unpaid[event.Key]; unpaid {
					admitted = append(admitted, withholdCodexTokens(event, prior.CountedBy, prior.Held))
					direct = false
					continue
				}
				if !plan.booked[event.Key] {
					continue
				}
			}
			if alias.old.key != "" {
				dualWrites = append(dualWrites, alias)
				if alias.recorded {
					plan.booked[event.Key] = true
				}
			}
			_, unpaid := plan.unpaid[event.Key]
			if event.Facts.codexResponse.Measured && !plan.booked[event.Key] && !unpaid {
				prior := p.legacyReplayOldKeys[[2]string{event.SessionID, event.EventID}]
				if len(prior) == 0 {
					prior = p.unprovedLegacyKeys(event)
				}
				if len(prior) > 0 && event.SourcePath == p.entry.Path {
					if err := plan.hold(ctx, tx, digest, event, prior); err != nil {
						return err
					}
					continue
				}
				var start int64
				for _, proof := range event.Facts.codexResponse.Representations {
					if proof.Kind == codexExecution && proof.Source == event.SourcePath && proof.Offset == event.SourceOffset {
						start = proof.LocalStart
						break
					}
				}
				fact := p.rolloutExecution(event, digest, "codex_response", start)
				// A Guardian or an unplaced measurement can overlap a counted
				// observation without proving execution identity.
				fact.Projected = event.Facts.codexResponse.Scope != codexExecution
				fact.Contested, fact.RebindPending = contested, rebindPending[event.Key]
				admit, err := reconcilePreparedRollout(ctx, tx, p, event, fact, affected)
				if err != nil {
					return err
				}
				if !admit {
					plan.held[replayPosition(event, "codex_response")] = true
					continue
				}
			}
			if event.Facts.codexResponse.Measured && (unpaid || !contested) {
				paid := plan.booked[event.Key]
				if !paid || unpaid || event.Facts.codexResponse.hasProjection() {
					var state store.CodexLogState
					if event, state, err = p.settleCodexLog(ctx, tx, digest, event, paid, affected); err != nil {
						return err
					}
					direct = direct && state.Direct
				}
			}
			admitted = append(admitted, event)
		}
		settled = admitted
		completeSource := ""
		if p.reset && p.replayComplete() {
			completeSource = p.entry.Path
		}
		if pendingEvidence = pendingEvidence || len(plan.held) != 0; pendingEvidence {
			if err := plan.clearResolved(ctx, tx, digest, completeSource, p.coverageInventoryID, settled); err != nil {
				return err
			}
		}
		// A response no row holds yet, with nothing booked under its legacy
		// key, is only inserted. Its rows and aliases go in one batch below,
		// unless the source has run ranges, which bind each execution as it is
		// stored. A new source without double writes is always a batch.
		// One that telemetry can stand for is written at once, because the next
		// response with the same counts is decided against it.
		batch := direct && len(groups[digest]) == 0 &&
			!slices.ContainsFunc(dualWrites, func(alias codexLedgerAlias) bool { return alias.recorded })
		if batch && (p.found || len(dualWrites) != 0) {
			if !boundKnown {
				if bound, err = sourceHasRunRanges(ctx, tx, p.entry.Path); err != nil {
					return err
				}
				boundKnown = true
			}
			batch = !bound
		}
		if batch {
			fresh = append(fresh, settled...)
			for _, alias := range dualWrites {
				// A response held back for review records no alias yet.
				if slices.ContainsFunc(settled, func(e Event) bool { return e.Key == alias.next }) {
					freshAliases = append(freshAliases, alias)
				}
			}
			continue
		}
		if err := plan.keepHistory(ctx, tx, affected); err != nil {
			return err
		}
		if err = publishCodexLedger(ctx, tx, existing, settled, affected, p.r); err != nil {
			return err
		}
		for _, alias := range dualWrites {
			if err := alias.finishDualWrite(ctx, tx, affected, p.entry.Path); err != nil {
				return err
			}
		}
		plan.aliases = append(plan.aliases, dualWrites...)
		if err := plan.publishAliases(ctx, tx, settled); err != nil {
			return err
		}
	}
	p.codexPeers = peers
	if len(fresh) > 0 {
		handled, imported, updated, err := publishColdSource(ctx, tx, p.entry.Path, fresh, nil)
		if err != nil {
			return err
		}
		if !handled {
			if err := publishCodexLedger(ctx, tx, nil, fresh, affected, p.r); err != nil {
				return err
			}
			return publishFreshAliases(ctx, tx, freshAliases)
		}
		p.r["imported"] += imported
		p.r["updated"] += updated
		p.r["replaced"] += updated
		for _, e := range fresh {
			affected["codex\x00"+e.SessionID] = [2]string{"codex", e.SessionID}
		}
	}
	return publishFreshAliases(ctx, tx, freshAliases)
}

// sourceHasRunRanges looks path up under each run. The ranges are keyed by run
// first, so a search by path alone would read those of every source.
func sourceHasRunRanges(ctx context.Context, tx *sql.Tx, path string) (found bool, err error) {
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_runs r
	  CROSS JOIN usage_run_sources s ON s.run_id=r.id AND s.path=?)`, path).Scan(&found)
	return found, err
}

// bookedLegacyKeys reports for each claimed legacy key whether the ledger holds
// it. Publishing responses can remove such a row but never adds one.
func bookedLegacyKeys(ctx context.Context, tx *sql.Tx, claims map[string]int) (map[string]bool, error) {
	if len(claims) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(slices.Collect(maps.Keys(claims)))
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT e.event_key FROM json_each(?) j CROSS JOIN usage_events e ON e.event_key=j.value`, string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	booked := make(map[string]bool, len(claims))
	for key := range claims {
		booked[key] = false
	}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		booked[key] = true
	}
	return booked, rows.Err()
}

// Once discovery confirms a missing source, use a surviving representation
// if it can independently carry the same response. Keep already collected
// history when no alternative exists, as for other rollout records.
func retireMissingCodexRepresentations(ctx context.Context, tx *sql.Tx, inventoryID string, now time.Time) error {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT substr(p.event_key,?,64)
FROM usage_source_files s CROSS JOIN usage_request_facts p
WHERE s.changed_at=-1 AND p.event_key GLOB 'codex:response:*'
AND EXISTS (SELECT 1 FROM json_each(COALESCE(
	json_extract(p.facts_json,'$.codex_rollout.active_representations'),
	json_extract(p.facts_json,'$.codex_rollout.representations')))
	WHERE json_extract(value,'$.Source')=s.path)`, len(codexResponsePrefix)+1)
	if err != nil {
		return err
	}
	var digests []string
	for rows.Next() {
		var digest string
		if err = rows.Scan(&digest); err != nil {
			rows.Close()
			return err
		}
		digests = append(digests, digest)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if len(digests) == 0 {
		return nil
	}
	groups, err := codexLedgerGroups(ctx, tx, digests)
	if err != nil {
		return err
	}
	affected := map[string][2]string{}
	removed, err := queryRemovedResponseSources(ctx, tx)
	if err != nil {
		return err
	}
	peers := make(codexPeerSources)
	recount := store.NewCodexRecount(now)
	for _, digest := range digests {
		if recount.Rewritten(digest) {
			current, err := codexLedgerGroups(ctx, tx, []string{digest})
			if err != nil {
				return err
			}
			groups[digest] = current[digest]
		}
		existing := groups[digest]
		var active []codexResponseCandidate
		for _, row := range existing {
			for _, candidate := range row.activeRepresentations() {
				if removed[candidate.Source] {
					continue
				}
				verified, err := peers.add(ctx, tx, candidate.Source)
				if err != nil {
					return err
				}
				if verified {
					active = append(active, candidate)
				}
			}
		}
		plan, err := mergeCodexHistory(ctx, tx, digest, existing, active,
			func(old codexLedgerRow) bool { return removed[old.path] }, "", "")
		if err != nil {
			return err
		}
		contested := plan.contested()
		for i, event := range plan.events {
			if !event.Facts.codexResponse.Measured {
				continue
			}
			if prior, unpaid := plan.unpaid[event.Key]; unpaid {
				plan.events[i] = withholdCodexTokens(event, prior.CountedBy, prior.Held)
			} else if !plan.booked[event.Key] && !contested {
				// Another source now carries a response this ledger did not hold.
				state, err := recount.SettleLog(ctx, tx, codexRecountLog(digest, event, event.SessionID))
				if err != nil {
					return err
				}
				if !state.Paid() {
					plan.events[i] = withholdCodexTokens(event, state.CountedBy, state.Held)
				}
			}
		}
		if err := plan.clearResolved(ctx, tx, digest, "", inventoryID, plan.events); err != nil {
			return err
		}
		if err := plan.keepHistory(ctx, tx, affected); err != nil {
			return err
		}
		if err := publishCodexLedger(ctx, tx, plan.existing, plan.events, affected, map[string]int{}); err != nil {
			return err
		}
		if err := plan.publishAliases(ctx, tx, plan.events); err != nil {
			return err
		}
	}
	if err := peers.validate(); err != nil {
		return err
	}
	if err := recount.Finish(ctx, tx, ""); err != nil {
		return err
	}
	for _, session := range recount.Sessions() {
		affected["codex\x00"+session] = [2]string{"codex", session}
	}
	return rebuildSessions(ctx, tx, affected)
}

// codexRecountLog describes a measured response to the recount. thread is the
// one that executed it; a parent projection has none.
func codexRecountLog(digest string, event Event, thread string) store.CodexLog {
	evidence := event.Facts.codexResponse
	log := store.CodexLog{Digest: digest, Thread: thread, Usage: replayUsageVector(event), Linked: evidence.hasProjection(), Foreign: true}
	if evidence.Scope != codexExecution {
		log.Thread, log.Projected = "", true
	}
	return log
}

// settleCodexLog decides whether the response holds its tokens or telemetry
// already does, and returns the event to store.
func (p *preparedSource) settleCodexLog(ctx context.Context, tx *sql.Tx, digest string, event Event, paid bool,
	affected map[string][2]string) (Event, store.CodexLogState, error) {
	thread, own := event.SessionID, event.SourcePath == p.entry.Path
	if own {
		thread = p.thread.String
	}
	log := codexRecountLog(digest, event, thread)
	log.Foreign, log.Booked = !own, paid
	state, err := p.recount.SettleLog(ctx, tx, log)
	if err != nil {
		return event, state, err
	}
	if state.TakeOver != "" {
		fact := p.rolloutExecution(event, digest, "codex_response", 0)
		if err := p.takeOverTelemetry(ctx, tx, state.TakeOver, fact, affected); err != nil {
			return event, state, err
		}
	}
	if !state.Paid() {
		event = withholdCodexTokens(event, state.CountedBy, state.Held)
	}
	return event, state, nil
}

func queryRemovedResponseSources(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT path FROM usage_source_files WHERE changed_at<0 AND client='codex'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	removed := make(map[string]bool)
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		removed[path] = true
	}
	return removed, rows.Err()
}

func publishCodexLedger(ctx context.Context, tx *sql.Tx, existing []codexLedgerRow, events []Event, affected map[string][2]string, stats map[string]int) error {
	old := make(map[string]codexLedgerRow, len(existing))
	for _, row := range existing {
		old[row.key] = row
		affected["codex\x00"+row.session] = [2]string{"codex", row.session}
		if !slices.ContainsFunc(events, func(e Event) bool { return e.Key == row.key }) {
			if _, err := tx.ExecContext(ctx, `DELETE FROM usage_correction_evidence
			  WHERE client='codex' AND kind='detached' AND evidence_key=?`, row.key); err != nil {
				return err
			}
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
		ownerChanged := exists && (prior.session != e.SessionID || prior.turn != e.EventID ||
			prior.evidence.Scope != e.Facts.codexResponse.Scope || prior.evidence.Measured != e.Facts.codexResponse.Measured)
		if ownerChanged {
			// Only an unchanged executor keeps its established run.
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
