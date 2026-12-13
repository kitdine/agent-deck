package usage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// The source writer calls this once for an actual replacement, before
// loading any affected digest, inside the same usage_source savepoint.
// An unchanged replay, a missing file and a transfer leave ranges intact.
// A replacement can also remove the last native record from a file.
func revokeCodexSourceRuns(ctx context.Context, tx *sql.Tx, path string) error {
	for _, statement := range []string{
		"DELETE FROM usage_run_sources WHERE path=?",
		`DELETE FROM usage_run_bindings WHERE event_key IN
(SELECT event_key FROM usage_events WHERE source_path=? AND event_key GLOB 'codex:response:*')`,
		`UPDATE usage_events SET run_id=NULL
WHERE source_path=? AND event_key GLOB 'codex:response:*' AND run_id IS NOT NULL`,
	} {
		if _, err := tx.ExecContext(ctx, statement, path); err != nil {
			return err
		}
	}
	return nil
}

type codexLedgerImage struct {
	Event
	raw               string
	binding, fallback sql.NullInt64
	verifiedLegacy    bool
}

func (r codexLedgerImage) sameEvent(other codexLedgerImage) bool {
	return r.SessionID == other.SessionID && r.EventID == other.EventID &&
		r.SourcePath == other.SourcePath && r.SourceOffset == other.SourceOffset &&
		sameColdEvent(r.Event, other.Event) && r.binding == other.binding && r.fallback == other.fallback
}

func codexLedgerCarrier(e Event, c codexResponseCandidate) bool {
	return e.Client == "codex" && e.SourcePath == c.Source && e.SourceOffset == c.Offset &&
		e.SessionID == c.Thread && e.EventID == c.Turn && e.EventAt == c.At
}

// One transaction-local input to settleCodexEvidence. Resolve all group
// references before reconciling any source. Never reuse this snapshot after
// a successful apply or take Before from a previous inventory batch.
type codexLedgerSwap struct {
	tx       *sql.Tx
	digest   string
	Before   []codexLedgerRow
	Snapshot codexEvidenceSnapshot
	old      map[string]codexLedgerImage
	held     map[string]string // verified execution member ID -> prior physical key
	// spans, when set, receives the sessions of every released swap instead
	// of a rebuild inside the swap savepoint. Its owner rebuilds the due ones
	// once in the same transaction, after its last swap and before any commit.
	// One rebuild per digest would scan the session once per response.
	spans *codexSessionSpans
}

// codexSessionSpans collects the sessions of the swaps of one transaction.
// The stored row of a fresh session matched its inputs when the transaction
// began. Changed marks a fresh session whose span inputs a swap changed: it
// removed or added an event, or a rewritten fact changed whether a kept event
// counts in the span. A kept event row itself is never rewritten.
//
// The transaction rebuilds each due session once before it commits, however
// many swaps touched it. Price charges that rebuild to the transaction's row
// budget as soon as a session becomes due, so the rebuild is not left outside
// the 512-row target the swaps are bounded by.
type codexSessionSpans struct {
	fresh    map[string]bool
	touched  map[string][2]string
	changed  map[string]bool
	queued   map[string]bool // due sessions already queued for pricing
	unpriced []string
	rows     int // events the due sessions scan when rebuilt
}

func newCodexSessionSpans(fresh map[string]bool) *codexSessionSpans {
	return &codexSessionSpans{fresh: fresh, touched: make(map[string][2]string), changed: make(map[string]bool), queued: make(map[string]bool)}
}

// record adds the sessions of one released swap and the ones among them whose
// span inputs it changed.
func (s *codexSessionSpans) record(affected map[string][2]string, changed map[string]bool) {
	for key, pair := range affected {
		s.touched[key] = pair
		if !s.fresh[key] {
			s.queue(key)
		}
	}
	for key, flipped := range changed {
		if flipped {
			s.changed[key] = true
			s.queue(key)
		}
	}
}

func (s *codexSessionSpans) queue(key string) {
	if !s.queued[key] {
		s.queued[key] = true
		s.unpriced = append(s.unpriced, key)
	}
}

// price returns the events the rebuild of the due sessions scans, counting
// each session once when it first becomes due. A later swap can add events
// to it; the caller charges those as written rows.
func (s *codexSessionSpans) price(ctx context.Context, tx *sql.Tx) (int, error) {
	for _, key := range s.unpriced {
		pair := s.touched[key]
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM usage_events WHERE client=? AND session_id=?`, pair[0], pair[1]).Scan(&n); err != nil {
			return 0, err
		}
		s.rows += n
	}
	s.unpriced = s.unpriced[:0]
	return s.rows, nil
}

// due lists the touched sessions whose stored row may no longer match.
func (s *codexSessionSpans) due() map[string][2]string {
	out := make(map[string][2]string, len(s.touched))
	for key, pair := range s.touched {
		if !s.fresh[key] || s.changed[key] {
			out[key] = pair
		}
	}
	return out
}

// codexSpanStatusChangedSQL evaluates the rebuildSessions predicate for one
// event key on its old and its new facts document.
const codexSpanStatusChangedSQL = `SELECT EXISTS(SELECT 1 FROM (SELECT ?1 AS event_key) e, (SELECT ?2 AS facts_json) f WHERE ` +
	codexMeasuredSQL + ` AND ` + codexExecutionSQL + `) IS NOT EXISTS(SELECT 1 FROM (SELECT ?1 AS event_key) e, (SELECT ?3 AS facts_json) f WHERE ` +
	codexMeasuredSQL + ` AND ` + codexExecutionSQL + `)`

// spanChanges names the sessions whose span inputs this swap changes. A
// session that is not fresh is rebuilt anyway and needs no fact comparison.
func (sw *codexLedgerSwap) spanChanges(ctx context.Context, remove []string, next []codexLedgerImage, keep map[string]bool) (map[string]bool, error) {
	changed := make(map[string]bool)
	for _, key := range remove {
		changed["codex\x00"+sw.old[key].SessionID] = true
	}
	for _, r := range next {
		id := "codex\x00" + r.SessionID
		if !keep[r.Key] {
			changed[id] = true
			continue
		}
		// An earlier swap of this transaction already made the session due.
		if changed[id] || sw.spans.changed[id] || !sw.spans.fresh[id] || r.raw == sw.old[r.Key].raw {
			continue
		}
		var flipped bool
		if err := sw.tx.QueryRowContext(ctx, codexSpanStatusChangedSQL, r.Key, sw.old[r.Key].raw, r.raw).Scan(&flipped); err != nil {
			return nil, err
		}
		changed[id] = flipped
	}
	return changed, nil
}

type codexLedgerChanges struct {
	Imported, Updated int // Updated contributes to both updated and replaced.
	Affected          map[string][2]string
}

func loadCodexLedgerSwap(ctx context.Context, tx *sql.Tx, digest string, verify func(codexResponseCandidate) codexEvidenceOrigin) (*codexLedgerSwap, error) {
	if !codexHex(digest, 32) {
		return nil, errCodexEvidence
	}
	prefix := codexResponsePrefix + digest + ":"
	rows, err := tx.QueryContext(ctx, `SELECT e.event_key,e.client,e.session_id,e.event_id,e.event_at,e.model,
COALESCE(e.turn_index,0),e.input_tokens,e.cached_input_tokens,e.output_tokens,e.cache_read_tokens,
e.cache_creation_tokens,e.cache_write_5m_tokens,e.cache_write_1h_tokens,e.cache_write_tokens,
e.source_path,e.source_offset,b.run_id,e.run_id,f.facts_json
FROM usage_events e
LEFT JOIN usage_request_facts f USING(event_key)
LEFT JOIN usage_run_bindings b USING(event_key)
WHERE e.event_key>=? AND e.event_key<? ORDER BY e.event_key`, prefix, prefix+"~")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sw := &codexLedgerSwap{tx: tx, digest: digest, old: make(map[string]codexLedgerImage), held: make(map[string]string)}
	var raw []codexEvidenceRow
	for rows.Next() {
		var r codexLedgerImage
		var counts [8]int64
		var data []byte
		if err := rows.Scan(&r.Key, &r.Client, &r.SessionID, &r.EventID, &r.EventAt, &r.Model, &r.TurnIndex,
			&counts[0], &counts[1], &counts[2], &counts[3], &counts[4], &counts[5], &counts[6], &counts[7],
			&r.SourcePath, &r.SourceOffset, &r.binding, &r.fallback, &data); err != nil {
			return nil, err
		}
		// A missing original must not disappear from the digest via an
		// inner join, or be treated as a measured execution by default.
		if r.Client != "codex" || len(data) == 0 {
			return nil, errCodexEvidence
		}
		r.Tokens = make(map[string]int64, len(counts))
		for i, key := range tokenNames {
			r.Tokens[key] = counts[i]
		}
		r.raw = string(data)
		raw = append(raw, codexEvidenceRow{Key: r.Key, Raw: data})
		sw.old[r.Key] = r
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return sw, nil
	}
	// A first replay can independently verify a legacy execution without
	// proving any of its historical links. Keep this input separate from
	// the generation-less members passed to settlement.
	origins := make(map[string]codexEvidenceOrigin)
	if verify != nil {
		check := verify
		verify = func(c codexResponseCandidate) codexEvidenceOrigin {
			o := check(c)
			if c.Kind == codexExecution && o.Original && !o.Revoked && codexHex(o.Generation, 16) && codexHex(o.Boundary, 32) {
				origins[codexEvidenceSlot(digest, c)] = o
			}
			return o
		}
	}
	sw.Snapshot, err = decodeCodexEvidence(digest, raw, verify)
	if err != nil {
		return nil, err
	}
	for _, row := range raw {
		var facts RequestFacts
		if err := facts.Scan(row.Raw); err != nil {
			return nil, err
		}
		if facts.codexResponse == nil {
			return nil, errCodexEvidence
		}
		r := sw.old[row.Key]
		r.Facts = &facts
		sw.old[row.Key] = r
		sw.Before = append(sw.Before, codexLedgerRow{key: r.Key, session: r.SessionID, turn: r.EventID,
			path: r.SourcePath, offset: r.SourceOffset, at: r.EventAt, evidence: *facts.codexResponse})
	}
	if err := sw.indexExecutions(origins); err != nil {
		return nil, err
	}
	return sw, nil
}

// Freeze the old carrier before the caller reconciles generations.
// Membership alone is insufficient: each row repeats the entire list.
func (sw *codexLedgerSwap) indexExecutions(origins map[string]codexEvidenceOrigin) error {
	type owner struct {
		member codexEvidenceMember
		group  *codexEvidenceGroup
	}
	bySlot := make(map[string]owner)
	byKey := make(map[string]*codexEvidenceGroup)
	for i := range sw.Snapshot.Groups {
		g := &sw.Snapshot.Groups[i]
		for _, m := range g.Members {
			if codexIdentified(m) && m.Candidate.Kind == codexExecution && !m.GroupOnly {
				bySlot[m.Slot] = owner{m, g}
			}
		}
		for _, key := range g.Keys {
			byKey[key] = g
		}
	}
	for _, m := range sw.Snapshot.Unassigned {
		if o, ok := origins[m.Slot]; ok && !m.Unverified {
			bySlot[m.Slot] = owner{member: newCodexMember(sw.digest, m.Candidate, o.Generation, o.Boundary, m.Usage)}
		}
	}
	for key, r := range sw.old {
		proof := r.Facts.codexResponse
		slot := codexEvidenceSlot(sw.digest, codexResponseCandidate{Source: r.SourcePath, Offset: r.SourceOffset})
		o, ok := bySlot[slot]
		if !ok || o.group != byKey[key] || proof.Scope != codexExecution || !codexLedgerCarrier(r.Event, o.member.Candidate) {
			continue
		}
		if proof.Measured && !o.member.Usage.Value.matchesAdmitted(r.Tokens) || !proof.Measured && (o.group == nil || !o.group.Pending) {
			continue
		}
		if sw.held[o.member.ID] != "" {
			return errCodexEvidence
		}
		sw.held[o.member.ID] = key
		r.verifiedLegacy = o.group == nil
		sw.old[key] = r
	}
	return nil
}

// Previous is the settlement's one-to-one correspondence, never a lookup
// by the target key. The same location in a different generation can have
// exactly the same time, session, turn and six counts.
func (sw *codexLedgerSwap) stage(ctx context.Context, out codexSettlement) ([]codexLedgerImage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(out.Events) == 0 {
		if len(out.Groups) != 0 {
			return nil, errCodexEvidence
		}
		return nil, nil
	}
	// Also rejects duplicate targets and checks the complete partition.
	encoded, err := encodeCodexEvidence(sw.digest, out.Events, out.Groups)
	if err != nil {
		return nil, err
	}
	facts := make(map[string]string, len(encoded))
	for _, row := range encoded {
		facts[row.Key] = string(row.Raw)
	}
	current := make(map[string]codexEvidenceMember)
	pending := make(map[string]bool)
	for _, g := range out.Groups {
		for _, m := range g.Members {
			current[m.ID] = m
			pending[m.ID] = g.Pending
		}
	}
	used := map[string]bool{}
	next := make([]codexLedgerImage, 0, len(out.Events))
	for _, e := range out.Events {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r := codexLedgerImage{Event: e, raw: facts[e.Key]}
		m, ok := current[out.Carrier[e.Key]]
		c := m.Candidate
		if !ok || !codexLedgerCarrier(e, c) {
			return nil, errCodexEvidence
		}
		proof := e.Facts.codexResponse
		old, held := sw.old[sw.held[m.ID]]
		// A pending conflict may hide this very execution and change
		// its key before final settlement. Keep only its dormant fallback
		// on that physical member. It is excluded from measurement and
		// has no binding. A final conflict or different owner drops it.
		if held && codexIdentified(m) && proof.Scope == codexExecution &&
			(!proof.Measured && pending[m.ID] || proof.Measured && !old.Facts.codexResponse.Measured) {
			r.fallback = old.fallback
		}
		if proof.Measured && proof.Scope == codexExecution {
			value, ok := out.Values[e.Key]
			if !ok || c.Kind != codexExecution || c.Usage == nil || *c.Usage != value || !value.matchesAdmitted(e.Tokens) {
				return nil, errCodexEvidence
			}
			var preferred sql.NullInt64
			key := out.Previous[e.Key]
			if key == "" && old.verifiedLegacy && codexIdentified(m) {
				// Replayed legacy members are Added, hence have no Previous.
				// Only the exact, independently reidentified execution qualifies.
				key = old.Key
			}
			if key != "" {
				if !held || old.Key != key || used[key] || !codexIdentified(m) || !old.Facts.codexResponse.Measured {
					return nil, errCodexEvidence
				}
				used[key] = true
				preferred, r.fallback = old.binding, old.fallback
			}
			r.binding, err = codexLedgerRunForExecution(ctx, sw.tx, e, preferred)
			if err != nil {
				return nil, err
			}
		}
		next = append(next, r)
	}
	return next, nil
}

// A legacy rewrite could withdraw the range but leave its binding on a
// same-position execution. Even a verified carrier only gives that run
// priority among ranges that still satisfy EndRun. Keep the event's
// independent fallback separate from the range-backed binding.
func codexLedgerRunForExecution(ctx context.Context, tx *sql.Tx, e Event, preferred sql.NullInt64) (sql.NullInt64, error) {
	var binding sql.NullInt64
	err := tx.QueryRowContext(ctx, `WITH eligible AS NOT MATERIALIZED (
SELECT s.run_id FROM usage_run_sources s JOIN usage_runs u ON u.id=s.run_id AND u.client=?
WHERE s.path=? AND ? >= s.start_offset AND ? < s.end_offset
AND (s.start_hash<>'' OR rtrim(?,'Z')>=rtrim(u.started_at,'Z'))
)
SELECT COALESCE((SELECT run_id FROM eligible WHERE run_id=?), (SELECT MIN(run_id) FROM eligible))`,
		e.Client, e.SourcePath, e.SourceOffset, e.SourceOffset, e.EventAt, preferred).Scan(&binding)
	return binding, err
}

// apply never commits the source transaction. The inner savepoint also
// protects a digest settled in isolation at the end of a round.
func (sw *codexLedgerSwap) apply(ctx context.Context, out codexSettlement) (codexLedgerChanges, error) {
	next, err := sw.stage(ctx, out)
	if err != nil {
		return codexLedgerChanges{}, err
	}
	delta := codexLedgerChanges{Affected: map[string][2]string{}}
	affect := func(id string) { delta.Affected["codex\x00"+id] = [2]string{"codex", id} }
	keep := map[string]bool{}
	for _, r := range next {
		affect(r.SessionID)
		old, ok := sw.old[r.Key]
		if !ok {
			delta.Imported++
			continue
		}
		keep[r.Key] = r.sameEvent(old)
		if !keep[r.Key] || old.raw != r.raw {
			delta.Updated++
		}
	}
	var remove []string
	for _, row := range sw.Before {
		affect(row.session)
		if !keep[row.key] {
			remove = append(remove, row.key)
		}
	}
	if len(remove) == 0 && delta.Imported+delta.Updated == 0 {
		return delta, nil
	}
	var changed map[string]bool
	if sw.spans != nil {
		if changed, err = sw.spanChanges(ctx, remove, next, keep); err != nil {
			return codexLedgerChanges{}, err
		}
	}
	if _, err := sw.tx.ExecContext(ctx, "SAVEPOINT codex_ledger_swap"); err != nil {
		return codexLedgerChanges{}, err
	}
	err = sw.replace(ctx, remove, next, keep, delta.Affected)
	if err == nil {
		_, err = sw.tx.ExecContext(ctx, "RELEASE codex_ledger_swap")
	}
	if err == nil && sw.spans != nil {
		sw.spans.record(delta.Affected, changed)
	}
	if err != nil {
		_, rollback := sw.tx.ExecContext(context.WithoutCancel(ctx), "ROLLBACK TO codex_ledger_swap")
		if rollback != nil {
			return codexLedgerChanges{}, errors.Join(err, rollback)
		}
		_, release := sw.tx.ExecContext(context.WithoutCancel(ctx), "RELEASE codex_ledger_swap")
		return codexLedgerChanges{}, errors.Join(err, release)
	}
	return delta, nil
}

func (sw *codexLedgerSwap) replace(ctx context.Context, remove []string, next []codexLedgerImage, keep map[string]bool, affected map[string][2]string) error {
	// Vacate every changed slot first, including keys about to be reused
	// by a different execution. Facts and bindings cascade with the event.
	for _, key := range remove {
		if _, err := sw.tx.ExecContext(ctx, "DELETE FROM usage_events WHERE event_key=?", key); err != nil {
			return err
		}
	}
	insert, _, _ := strings.Cut(upsertUsageEventSQL, " ON CONFLICT")
	for _, r := range next {
		if !keep[r.Key] {
			if _, err := sw.tx.ExecContext(ctx, insert, usageEventValues(r.Event)...); err != nil {
				return err
			}
		}
		if !keep[r.Key] || r.raw != sw.old[r.Key].raw {
			if _, err := sw.tx.ExecContext(ctx, upsertRequestFactsSQL, r.Key, r.raw); err != nil {
				return err
			}
		}
		if keep[r.Key] {
			continue
		}
		if r.fallback.Valid {
			if _, err := sw.tx.ExecContext(ctx, "UPDATE usage_events SET run_id=? WHERE event_key=?", r.fallback.Int64, r.Key); err != nil {
				return err
			}
		}
		if r.binding.Valid {
			if _, err := sw.tx.ExecContext(ctx, "INSERT INTO usage_run_bindings(event_key,run_id) VALUES(?,?)", r.Key, r.binding.Int64); err != nil {
				return err
			}
		}
	}
	if sw.spans != nil {
		return nil
	}
	return rebuildSessions(ctx, sw.tx, affected)
}
