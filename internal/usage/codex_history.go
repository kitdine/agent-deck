package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

type codexLedgerAlias struct {
	old      codexLedgerRow
	next     string
	recorded bool
}

type codexReplayMerge struct {
	existing []codexLedgerRow
	events   []Event
	booked   map[string]bool
	// unpaid holds the stored state of the events whose row has no tokens. The
	// publication decides them again; they never count merely as history.
	unpaid                   map[string]codexResponseEvidence
	aliases                  []codexLedgerAlias
	retained                 []codexLedgerRow
	active                   []codexResponseCandidate
	held                     map[pendingReplayPosition]bool
	resolved                 map[pendingReplayPosition]bool
	readPath, readGeneration string
}

// Reconcile measurements before OTel admission. An old counted row is only
// in the deletion set if it is still represented, or a unique and equivalent
// execution replaces it in this transaction.
func mergeCodexHistory(ctx context.Context, tx *sql.Tx, digest string, previous []codexLedgerRow, active []codexResponseCandidate,
	shouldDetach func(codexLedgerRow) bool, readPath, readGeneration string) (codexReplayMerge, error) {
	active = compactCodexCandidates(active)
	events := settleCodexResponse(digest, active)
	out := codexReplayMerge{booked: make(map[string]bool), unpaid: make(map[string]codexResponseEvidence), active: active, held: make(map[pendingReplayPosition]bool), resolved: make(map[pendingReplayPosition]bool),
		readPath: readPath, readGeneration: readGeneration}
	claimed := make(map[string]string)
	matched := make(map[string]codexLedgerRow)
	for _, event := range events {
		if !event.Facts.codexResponse.Measured {
			continue
		}
		var prior codexLedgerRow
		for _, row := range previous {
			if !row.evidence.proven() || !codexSameCharge(row, event) {
				continue
			}
			if prior.key != "" {
				prior.key = ""
				break
			}
			prior = row
		}
		if prior.key == "" {
			continue
		}
		if _, exists := claimed[prior.key]; exists {
			claimed[prior.key] = ""
			continue
		}
		claimed[prior.key], matched[event.Key] = event.Key, prior
	}
	for _, row := range previous {
		if !row.evidence.proven() || claimed[row.key] != "" {
			out.existing = append(out.existing, row)
			continue
		}
		if shouldDetach(row) && !strings.HasPrefix(row.path, "detached:") && !codexChargeStillPresent(row, active) {
			if err := detachUsageFact(ctx, tx, sourceid.Codex, row.key, row.path, row.session, "codex_response", row.offset, 0); err != nil {
				return codexReplayMerge{}, err
			}
		}
		out.retained = append(out.retained, row)
	}
	for _, event := range events {
		prior := matched[event.Key]
		if prior.key != "" && claimed[prior.key] == event.Key {
			if event.Key != prior.key {
				alias := codexLedgerAlias{old: prior, next: event.Key}
				var mapped string
				err := tx.QueryRowContext(ctx, `SELECT canonical_key FROM usage_correction_evidence
				  WHERE client='codex' AND kind='alias' AND evidence_key=?`, event.Key).Scan(&mapped)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return codexReplayMerge{}, err
				}
				if strings.HasPrefix(prior.path, "detached:") || mapped == prior.key {
					alias.old.key, alias.next, event.Key = event.Key, prior.key, prior.key
				}
				out.aliases = append(out.aliases, alias)
			}
			if event.Model == "" {
				event.Model = prior.model
			}
			if strings.HasPrefix(prior.path, "detached:") {
				event.EventAt = prior.at
				if event.Facts.codexResponse.Scope == prior.evidence.Scope {
					preserved := prior.facts
					preserved.codexResponse = event.Facts.codexResponse
					event.Facts = &preserved
				}
			}
			if prior.evidence.unpaid() {
				out.unpaid[event.Key] = prior.evidence
			} else {
				out.booked[event.Key] = true
			}
			out.resolveCompetingVotes(event, prior)
			out.events = append(out.events, event)
			continue
		}
		// With an independently proven but unmeasured projection, retain
		// the diagnostic occurrence if it cannot overwrite a charged key.
		canStoreProjection := !event.Facts.codexResponse.Measured &&
			!slices.ContainsFunc(out.retained, func(r codexLedgerRow) bool { return r.key == event.Key })
		var overlapping []string
		for _, row := range previous {
			if !row.evidence.proven() || codexSeparateExecutions(row, event) {
				continue
			}
			// An unmeasured projection cannot replace a measured occurrence.
			// It also cannot supply an independently counted execution.
			overlapping = append(overlapping, row.key)
		}
		if len(overlapping) == 0 {
			out.events = append(out.events, event)
			continue
		}
		if event.Facts.codexResponse.Measured {
			if codexDuplicateGuardian(previous, event) {
				out.resolved[replayPosition(event, "codex_response")] = true
			} else if err := out.hold(ctx, tx, digest, event, overlapping); err != nil {
				return codexReplayMerge{}, err
			}
			continue
		}
		if canStoreProjection {
			out.events = append(out.events, event)
		}
		for _, proof := range active {
			if proof.Usage == nil || proof.Kind != event.Facts.codexResponse.Scope || proof.Thread != event.SessionID {
				continue
			}
			candidate := codexLedgerEvent(event.Key, proof.Kind, proof, true, false, nil)
			candidate.Facts.codexResponse.Representations = active
			if codexDuplicateGuardian(previous, candidate) ||
				slices.ContainsFunc(previous, func(row codexLedgerRow) bool {
					return row.evidence.proven() && codexSameCharge(row, candidate)
				}) {
				continue
			}
			if err := out.hold(ctx, tx, digest, candidate, overlapping); err != nil {
				return codexReplayMerge{}, err
			}
		}
	}
	if len(out.retained) != 0 {
		for _, proof := range active {
			if proof.Kind != codexRawProof || proof.Usage == nil {
				continue
			}
			var oldKeys []string
			for _, row := range out.retained {
				if codexRawLink(row, proof) {
					oldKeys = append(oldKeys, row.key)
				}
			}
			if len(oldKeys) == 0 {
				continue
			}
			event := codexLedgerEvent(codexLedgerKey(digest, proof.Kind, proof.Thread), proof.Kind, proof, true, false, nil)
			if slices.ContainsFunc(active, func(r codexResponseCandidate) bool {
				return r.Kind == codexExecution && r.Source == proof.Source && r.Thread == proof.Thread &&
					r.Turn == proof.Turn && r.Usage != nil && *r.Usage == *proof.Usage
			}) {
				// The primary candidate already represents these tokens.
				out.resolved[replayPosition(event, "codex_response")] = true
				continue
			}
			if err := out.hold(ctx, tx, digest, event, oldKeys); err != nil {
				return codexReplayMerge{}, err
			}
		}
	}
	return out, nil
}

// contested reports a response that more than one execution claims. Telemetry
// has one request for each thread, so none of them can stand for the others.
func (p codexReplayMerge) contested() bool {
	n := 0
	for _, event := range p.events {
		if event.Facts.codexResponse.Measured {
			n++
		}
	}
	return n > 1
}

// Persist the active side of a conflict, including proof-only and Guardian
// records that never produce a measured event of their own.
func (p codexReplayMerge) keepHistory(ctx context.Context, tx *sql.Tx, affected map[string][2]string) error {
	if len(p.retained) == 0 {
		return nil
	}
	raw, err := json.Marshal(append([]codexResponseCandidate{}, p.active...))
	if err != nil {
		return err
	}
	for _, row := range p.retained {
		warning := row.evidence.Warning
		if len(p.held) != 0 && !row.evidence.unpaid() {
			warning = codexResponseConflict
		}
		if _, err := tx.ExecContext(ctx, `UPDATE usage_request_facts
		  SET facts_json=json_set(facts_json,'$.codex_rollout.active_representations',json(?),'$.codex_rollout.warning',?)
		  WHERE event_key=? AND (json_extract(facts_json,'$.codex_rollout.active_representations'),
		  COALESCE(json_extract(facts_json,'$.codex_rollout.warning'),'')) IS NOT (?,?)`,
			string(raw), warning, row.key, string(raw), warning); err != nil {
			return err
		}
		affected["codex\x00"+row.session] = [2]string{"codex", row.session}
	}
	return nil
}

// Reaching the charged vector through the active reducer resolves competing
// vectors of that execution only when the reducer could prove a unique vote.
func codexRawLink(row codexLedgerRow, proof codexResponseCandidate) bool {
	return row.evidence.Scope == codexExecution && row.session == proof.Thread && row.turn == proof.Turn &&
		slices.ContainsFunc(row.evidence.Representations, func(execution codexResponseCandidate) bool {
			return execution.Kind == codexExecution && execution.Thread == row.session && execution.Turn == row.turn &&
				execution.Source == proof.Source
		})
}

func (p codexReplayMerge) resolveCompetingVotes(event Event, prior codexLedgerRow) {
	for _, candidate := range p.active {
		if candidate.Kind == codexRawProof && codexRawLink(prior, candidate) {
			key := codexLedgerKey(codexResponseDigest(prior.key), candidate.Kind, candidate.Thread)
			proof := codexLedgerEvent(key, candidate.Kind, candidate, candidate.Usage != nil, false, nil)
			p.resolved[replayPosition(proof, "codex_response")] = true
			continue
		}
		if candidate.Usage == nil || candidate.Thread != event.SessionID || candidate.Turn != event.EventID ||
			candidate.Kind != event.Facts.codexResponse.Scope {
			continue
		}
		for _, key := range []string{event.Key, prior.key} {
			projection := codexLedgerEvent(key, candidate.Kind, candidate, true, false, nil)
			if !codexSameVector(prior, projection) {
				p.resolved[replayPosition(projection, "codex_response")] = true
			}
		}
	}
}

func (p codexReplayMerge) hold(ctx context.Context, tx *sql.Tx, digest string, event Event, old []string) error {
	generation := p.readGeneration
	if event.SourcePath != p.readPath {
		generation = ""
		err := tx.QueryRowContext(ctx, `SELECT prefix_hash FROM usage_source_files WHERE path=? AND client='codex'`,
			event.SourcePath).Scan(&generation)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	p.held[replayPosition(event, "codex_response")] = true
	return putCodexHistoryConflict(ctx, tx, digest, event, old, generation)
}

// Execution evidence remains usable for identity comparisons after detaching.
// It cannot cast a measurement vote or be replaced by the parent projection.
func codexDuplicateGuardian(previous []codexLedgerRow, e Event) bool {
	if e.Facts.codexResponse.Scope != codexGuardian {
		return false
	}
	var matches int
	for _, row := range previous {
		if !row.evidence.proven() || row.evidence.Scope != codexExecution || !codexSameVector(row, e) {
			continue
		}
		for _, guardian := range e.Facts.codexResponse.Representations {
			if guardian.Kind != codexGuardian || guardian.Source != e.SourcePath || guardian.Offset != e.SourceOffset {
				continue
			}
			if slices.ContainsFunc(row.evidence.Representations, func(execution codexResponseCandidate) bool {
				return execution.Kind == codexExecution && execution.Thread == row.session && execution.Turn == row.turn &&
					codexMatchingRequester(execution, guardian)
			}) {
				matches++
			}
		}
	}
	return matches == 1
}

func codexChargeStillPresent(row codexLedgerRow, active []codexResponseCandidate) bool {
	return slices.ContainsFunc(active, func(r codexResponseCandidate) bool {
		if r.Usage == nil || r.Source != row.path || r.Thread != row.session || r.Turn != row.turn || r.Kind != row.evidence.Scope {
			return false
		}
		return codexSameVector(row, codexLedgerEvent(row.key, r.Kind, r, true, false, nil))
	})
}

func codexSameVector(row codexLedgerRow, event Event) bool {
	if (row.model != "" && event.Model != "" && row.model != event.Model) ||
		len(row.at) < len("2006-01-02") || len(event.EventAt) < len("2006-01-02") ||
		row.at[:len("2006-01-02")] != event.EventAt[:len("2006-01-02")] {
		return false
	}
	vector := replayUsageVector(event)
	vector.EventAt, vector.Model, vector.Session = "", "", ""
	return row.vector == vector
}

func codexSameCharge(row codexLedgerRow, event Event) bool {
	if !codexSameVector(row, event) {
		return false
	}
	scope := event.Facts.codexResponse.Scope
	if row.evidence.Scope == scope {
		return row.session == event.SessionID && row.turn == event.EventID
	}
	if row.evidence.Scope != codexGuardian || scope != codexExecution {
		return false
	}
	// A previously counted parent projection can transfer only to the
	// executor whose selected representation links that exact parent turn.
	return slices.ContainsFunc(event.Facts.codexResponse.Representations, func(execution codexResponseCandidate) bool {
		if execution.Kind != codexExecution || execution.Source != event.SourcePath || execution.Offset != event.SourceOffset {
			return false
		}
		return slices.ContainsFunc(row.evidence.Representations, func(parent codexResponseCandidate) bool {
			return parent.Kind == codexGuardian && parent.Thread == row.session && parent.Turn == row.turn &&
				codexMatchingRequester(execution, parent)
		})
	})
}

func codexSeparateExecutions(row codexLedgerRow, event Event) bool {
	if row.evidence.Scope != codexExecution || event.Facts.codexResponse.Scope != codexExecution ||
		row.key == event.Key || row.session == event.SessionID {
		return false
	}
	for _, selected := range event.Facts.codexResponse.Representations {
		if selected.Kind != codexExecution || selected.Thread != event.SessionID || selected.Turn != event.EventID ||
			selected.Requester == "" || selected.RootTurn == "" {
			continue
		}
		for _, prior := range row.evidence.Representations {
			if prior.Kind == codexExecution && prior.Thread == row.session && prior.Turn == row.turn &&
				prior.Requester == selected.Requester && prior.RootTurn == selected.RootTurn {
				return false
			}
		}
	}
	return true
}

func putCodexHistoryConflict(ctx context.Context, tx *sql.Tx, digest string, event Event, old []string, generation string) error {
	if event.SourceOffset < 0 {
		return nil
	}
	next := store.PendingUsageEvidence{
		UsageEvidenceScope: store.UsageEvidenceScope{Client: sourceid.Codex, Thread: event.SessionID,
			RangeStart: event.SourceOffset, RangeEnd: event.SourceOffset + 1},
		CandidateKey: event.Key, SourcePath: event.SourcePath, RecordFamily: "codex_response",
		SourceEvidence: digest, ReadGeneration: generation, OldKeys: old,
		Candidate: replayUsageVector(event), ProofRevision: 1,
	}
	return putReplayPending(ctx, tx, next)
}

func (p codexReplayMerge) publishAliases(ctx context.Context, tx *sql.Tx, events []Event) error {
	for _, alias := range p.aliases {
		index := slices.IndexFunc(events, func(e Event) bool { return e.Key == alias.next })
		if index < 0 {
			continue
		}
		target := events[index]
		if alias.old.run.Valid && alias.old.evidence.Scope == codexExecution &&
			target.Facts.codexResponse.Scope == codexExecution && alias.old.session == target.SessionID && alias.old.turn == target.EventID {
			if _, err := tx.ExecContext(ctx, `INSERT INTO usage_run_bindings(event_key,run_id) VALUES(?,?)
			  ON CONFLICT(event_key) DO UPDATE SET run_id=excluded.run_id`, target.Key, alias.old.run.Int64); err != nil {
				return err
			}
		}
		var targetIsAlias bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_correction_evidence
		    WHERE client='codex' AND kind='alias' AND evidence_key=?)`, alias.next).Scan(&targetIsAlias); err != nil {
			return err
		}
		if alias.old.key == alias.next || targetIsAlias {
			return store.ErrUsageEvidenceChanged
		}
		// Aliases of a replaced response move to the response that replaces it.
		// Only a legacy key renamed by a parser upgrade is an alias of a
		// replaced legacy key, and finishDualWrite has already moved those
		// through their renamedKeyPrefix row. Looking for them here would read
		// the whole alias table for each response of a double write.
		if codexResponseDigest(alias.old.key) != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE usage_correction_evidence SET canonical_key=?
			  WHERE client='codex' AND kind='alias' AND canonical_key=? AND evidence_key<>?`, alias.next, alias.old.key, alias.next); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO usage_correction_evidence(
		  client,kind,evidence_key,thread_id,range_start,range_end,source_path,canonical_key,record_family,source_evidence)
		  VALUES('codex','alias',?,?,?,?,?,?,?,?) ON CONFLICT(client,kind,evidence_key) DO NOTHING`,
			alias.old.key, alias.old.session, alias.old.offset, alias.old.offset+1, alias.old.path,
			alias.next, "codex_response", codexResponseDigest(alias.next)); err != nil {
			return err
		}
	}
	return nil
}

// publishFreshAliases records the legacy keys of responses this source has
// just inserted, as publishAliases does for one response. Nothing was booked
// under those keys, so there is no run to move and no earlier alias to follow.
func publishFreshAliases(ctx context.Context, tx *sql.Tx, aliases []codexLedgerAlias) error {
	batch := coldSQLBatch{tx: tx, columns: 10, suffix: ` ON CONFLICT(client,kind,evidence_key) DO NOTHING`, prefix: `INSERT INTO usage_correction_evidence(
	  client,kind,evidence_key,thread_id,range_start,range_end,source_path,canonical_key,record_family,source_evidence) VALUES`}
	for part := range slices.Chunk(aliases, 128) {
		next := make([]string, len(part))
		for i, alias := range part {
			next[i] = alias.next
		}
		raw, err := json.Marshal(next)
		if err != nil {
			return err
		}
		var targetIsAlias bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM json_each(?) j CROSS JOIN usage_correction_evidence a
		  ON a.client='codex' AND a.kind='alias' AND a.evidence_key=j.value)`, string(raw)).Scan(&targetIsAlias); err != nil {
			return err
		}
		if targetIsAlias {
			return store.ErrUsageEvidenceChanged
		}
		for _, alias := range part {
			if err := batch.add(ctx, "codex", "alias", alias.old.key, alias.old.session, alias.old.offset, alias.old.offset+1,
				alias.old.path, alias.next, "codex_response", codexResponseDigest(alias.next)); err != nil {
				return err
			}
		}
	}
	return batch.flush(ctx)
}

// The reducer proves a one-to-one pairing between the legacy and native
// records of a double write. Only an already booked equivalent vector can
// change keys under that proof.
func (p *preparedSource) matchCommittedDualWrite(ctx context.Context, tx *sql.Tx, e Event, claims map[string]int, booked map[string]bool) (codexLedgerAlias, bool, error) {
	if !e.Facts.codexResponse.Measured || e.Facts.codexResponse.Scope != codexExecution || e.SourcePath != p.entry.Path {
		return codexLedgerAlias{}, false, nil
	}
	for _, proof := range e.Facts.codexResponse.Representations {
		key := proof.LegacyKey
		if key == "" || proof.Kind != codexExecution || proof.Source != e.SourcePath || proof.Offset != e.SourceOffset {
			continue
		}
		old := codexLedgerRow{key: key, evidence: codexResponseEvidence{Scope: codexExecution, Measured: true}}
		err := sql.ErrNoRows
		if exists, claimed := booked[key]; exists || !claimed {
			err = tx.QueryRowContext(ctx, `SELECT session_id,event_id,source_path,event_at,source_offset,model,
		  input_tokens,cached_input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,
		  cache_write_5m_tokens,cache_write_1h_tokens,cache_write_tokens
		  FROM usage_events WHERE client='codex' AND event_key=? AND event_key NOT GLOB 'codex:response:*'`, key).
				Scan(&old.session, &old.turn, &old.path, &old.at, &old.offset, &old.model, &old.vector.Input,
					&old.vector.CachedInput, &old.vector.Output, &old.vector.Read, &old.vector.Creation,
					&old.vector.Write5m, &old.vector.Write1h, &old.vector.Write)
		}
		if errors.Is(err, sql.ErrNoRows) {
			if claims[key] != 1 {
				continue
			}
			// The verified pair can precede the first occurrence of the
			// legacy form in the ledger. Remember it for a later restore.
			old.path, old.session, old.offset = proof.Source, proof.Thread, proof.LegacyOffset
			return codexLedgerAlias{old: old, next: e.Key}, false, nil
		}
		if err != nil {
			return codexLedgerAlias{}, false, err
		}
		if claims[key] == 1 && codexSameCharge(old, e) {
			return codexLedgerAlias{old: old, next: e.Key, recorded: true}, false, nil
		}
		return codexLedgerAlias{}, true, putCodexHistoryConflict(ctx, tx, codexResponseDigest(e.Key), e, []string{key}, p.anchorHash)
	}
	return codexLedgerAlias{}, false, nil
}

func (alias codexLedgerAlias) finishDualWrite(ctx context.Context, tx *sql.Tx, affected map[string][2]string, path string) error {
	if !alias.recorded {
		return nil
	}
	history := sourceid.Detached(sourceid.Key{Client: sourceid.Codex, Stored: path}).Stored
	if alias.old.path == path || alias.old.path == history {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO usage_run_bindings(event_key,run_id)
		  SELECT ?,run_id FROM usage_run_bindings WHERE event_key=?`, alias.next, alias.old.key); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM usage_correction_evidence
	  WHERE client='codex' AND kind='detached' AND evidence_key=?`, alias.old.key); err != nil {
		return err
	}
	if _, err := moveRenamedKeys(ctx, tx, alias.old.key, alias.next); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM usage_events WHERE event_key=?", alias.old.key); err != nil {
		return err
	}
	affected["codex\x00"+alias.old.session] = [2]string{"codex", alias.old.session}
	return nil
}

// The whole digest was reduced with its active copies, including the
// independently verified proof records. A retained measurement alone does
// not resolve a candidate.
func (p codexReplayMerge) clearResolved(ctx context.Context, tx *sql.Tx, digest, completeSource, inventoryID string, settled []Event) error {
	affected := make(map[string]bool)
	for position := range p.held {
		affected[position.path] = true
	}
	for path := range affected {
		if err := store.RefreshUsageEvidenceCoverage(ctx, tx, inventoryID, sourceid.Codex, path); err != nil {
			return err
		}
	}
	return clearReplayEvidence(ctx, tx, sourceid.Codex, inventoryID, `record_family='codex_response' AND
		(source_evidence=? OR (source_evidence='' AND candidate_key>=? AND candidate_key<?))`,
		[]any{digest, codexResponsePrefix + digest + ":", codexResponsePrefix + digest + ":~"},
		func(pos pendingReplayPosition) bool {
			if p.held[pos] {
				return true
			}
			if pos.path == completeSource || p.resolved[pos] {
				return false
			}
			return !slices.ContainsFunc(settled, func(e Event) bool {
				return e.Facts.codexResponse.proven() && (replayPosition(e, "codex_response") == pos ||
					e.SourcePath == pos.path && e.SourceOffset == pos.offset && p.booked[e.Key])
			})
		})
}

// Cross-source votes must still belong to the checkpoint whose bytes
// established them. An inaccessible or changing peer can never vote to
// replace a counted fact. It can participate after its next verified read.
type codexPeerSources map[string]ingest.Source

func (peers codexPeerSources) add(ctx context.Context, tx *sql.Tx, path string) (bool, error) {
	if peer, known := peers[path]; known {
		return peer.Stable, nil
	}
	src := ingest.Source{Path: path, Client: "codex", Stable: true}
	err := tx.QueryRowContext(ctx, `SELECT identity,size,modified_at,changed_at FROM usage_source_files
	  WHERE path=? AND client='codex' AND source_kind='transcript' AND changed_at>0`, path).
		Scan(&src.Identity, &src.Size, &src.ModifiedAt, &src.ChangedAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	src.Stable = err == nil && ingest.Validate(src) == nil
	peers[path] = src
	return src.Stable, nil
}

func (peers codexPeerSources) validate() error {
	for _, src := range peers {
		if src.Stable {
			if err := ingest.Validate(src); err != nil {
				return ingest.SourceFailure(src, err)
			}
		}
	}
	return nil
}
