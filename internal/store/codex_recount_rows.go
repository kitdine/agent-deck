package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/sourceid"
)

// This file reads and writes the rows the recount rules decide about. A
// response without tokens keeps its ledger row, its request facts and all its
// representations. Its usage is read back from those, never stored twice.

const (
	codexResponseKeyPrefix = "codex:response:"
	// codexConflictWarning marks a response whose evidence disagrees. The usage
	// package writes it; booking a response again restores it.
	codexConflictWarning = "session_tree_response_conflict"
	// CodexRecountAmbiguous is the warning of a held response.
	CodexRecountAmbiguous = "codex_recount_ambiguous"
)

type codexCounts struct{ input, output int64 }

func codexCountsOf(v UsageEvidenceVector) codexCounts { return codexCounts{v.Input, v.Output} }

type codexStoredCandidate struct {
	Source, Thread, Kind, Model, Pair string
	Offset                            int64
	Usage                             *struct{ Input, Cached, Output, CacheWrite, Reasoning, Total int64 }
	Corroborated                      bool
}

// codexStoredRollout has the fields and order of the stored evidence, so an
// edited row equals the one its next publication writes.
type codexStoredRollout struct {
	Scope           string          `json:"scope"`
	Measured        bool            `json:"measured"`
	Warning         string          `json:"warning,omitempty"`
	CountedBy       string          `json:"counted_by,omitempty"`
	Held            bool            `json:"held,omitempty"`
	Representations json.RawMessage `json:"representations"`
	Active          json.RawMessage `json:"active_representations,omitempty"`
}

func readCodexRollout(facts string) (rollout codexStoredRollout, raw json.RawMessage, err error) {
	var stored struct {
		Rollout json.RawMessage `json:"codex_rollout"`
	}
	if err = json.Unmarshal([]byte(facts), &stored); err != nil {
		return rollout, nil, err
	}
	if len(stored.Rollout) == 0 {
		return rollout, nil, fmt.Errorf("%w: response without rollout evidence", ErrUsageEvidenceChanged)
	}
	return rollout, stored.Rollout, json.Unmarshal(stored.Rollout, &rollout)
}

func editCodexRollout(facts string, edit func(*codexStoredRollout)) (string, error) {
	rollout, raw, err := readCodexRollout(facts)
	if err != nil {
		return "", err
	}
	edit(&rollout)
	return marshalCodexRollout(facts, raw, rollout)
}

func marshalCodexRollout(facts string, raw json.RawMessage, rollout codexStoredRollout) (string, error) {
	next, err := json.Marshal(rollout)
	if err != nil {
		return "", err
	}
	return strings.Replace(facts, string(raw), string(next), 1), nil
}

// CodexStoredCharge returns the model and usage of a response stored without
// tokens. The row names the selected representation by source and offset, and
// its registered counts tell which vector the reducer chose. The session and
// time stay those of the row.
func CodexStoredCharge(facts, path string, offset, input, output int64) (UsageEvidenceVector, error) {
	charge, err := codexStoredCharge(facts, path, offset, input, output)
	return charge.usage, err
}

type codexCharge struct {
	usage UsageEvidenceVector
	// source and pair are the locator and the pairing of the representation.
	source, pair string
}

func codexStoredCharge(facts, path string, offset, input, output int64) (codexCharge, error) {
	rollout, _, err := readCodexRollout(facts)
	if err != nil {
		return codexCharge{}, err
	}
	return rollout.charge(path, offset, input, output)
}

func (rollout codexStoredRollout) charge(path string, offset, input, output int64) (codexCharge, error) {
	var all []codexStoredCandidate
	if err := json.Unmarshal(rollout.Representations, &all); err != nil {
		return codexCharge{}, err
	}
	all = slices.DeleteFunc(all, func(c codexStoredCandidate) bool {
		return c.Usage == nil || c.Usage.Input != input || c.Usage.Output != output
	})
	var chosen *codexStoredCandidate
	model := ""
	if rollout.Scope == "unplaced" {
		// The owner is unknown, so the row is anchored at the projection and
		// takes the vector the possible executions agree on.
		owners := slices.DeleteFunc(all, func(c codexStoredCandidate) bool { return c.Kind != "execution" })
		if slices.ContainsFunc(owners, func(c codexStoredCandidate) bool { return *c.Usage != *owners[0].Usage }) {
			owners = slices.DeleteFunc(owners, func(c codexStoredCandidate) bool { return !c.Corroborated })
		}
		if len(owners) != 0 && !slices.ContainsFunc(owners, func(c codexStoredCandidate) bool { return *c.Usage != *owners[0].Usage }) {
			chosen = &owners[0]
			if model = chosen.Model; slices.ContainsFunc(owners, func(c codexStoredCandidate) bool { return c.Model != model }) {
				model = ""
			}
		}
	} else {
		for i := range all {
			c := &all[i]
			if c.Kind == rollout.Scope && c.Offset == offset &&
				(c.Source == path || sourceid.Detached(sourceid.Key{Client: sourceid.Codex, Stored: c.Source}).Stored == path) {
				chosen, model = c, c.Model
				break
			}
		}
		for _, c := range all {
			if chosen != nil && model == "" && c.Kind == chosen.Kind && c.Thread == chosen.Thread && *c.Usage == *chosen.Usage {
				model = c.Model
			}
		}
	}
	if chosen == nil {
		return codexCharge{}, fmt.Errorf("%w: response usage cannot be restored", ErrUsageEvidenceChanged)
	}
	u := chosen.Usage
	return codexCharge{UsageEvidenceVector{Model: model, Input: u.Input, CachedInput: u.Cached, Output: u.Output, Write: u.CacheWrite}, chosen.Source, chosen.Pair}, nil
}

const putCodexSeat = `INSERT INTO codex_recount_seats(digest,thread,input_tokens,output_tokens,projected,counted_by,held) VALUES `
const updateCodexSeat = ` ON CONFLICT(digest) DO UPDATE SET thread=excluded.thread,projected=max(projected,excluded.projected),
	  counted_by=excluded.counted_by,held=excluded.held`

// codexSeat is the registration of one response that needs more than its
// ledger row.
type codexSeat struct {
	codexRecountLog
	counts codexCounts
}

func (s codexSeat) put(ctx context.Context, tx *sql.Tx) error {
	if !s.projected && s.paid() {
		_, err := tx.ExecContext(ctx, `DELETE FROM codex_recount_seats WHERE digest=?`, s.digest)
		return err
	}
	// A response that was ever seen as a projection stays one.
	_, err := tx.ExecContext(ctx, putCodexSeat+`(?,?,?,?,?,?,?)`+updateCodexSeat,
		s.digest, codexThreadKey(s.thread), s.counts.input, s.counts.output, boolInt(s.projected), s.countedBy, boolInt(s.held))
	return err
}

// readCodexSeats returns registered responses with the usage their ledger rows
// still prove. A projection without an executor takes no part in anything that
// compares more than the counts.
func readCodexSeats(ctx context.Context, tx *sql.Tx, clause string, args ...any) ([]codexSeat, error) {
	rows, err := tx.QueryContext(ctx, `SELECT s.digest,s.thread,s.input_tokens,s.output_tokens,s.projected,s.counted_by,s.held,
	  COALESCE(e.source_path,''),COALESCE(e.source_offset,0),COALESCE(e.session_id,''),COALESCE(e.event_at,''),COALESCE(e.model,''),
	  COALESCE(e.input_tokens,0),COALESCE(e.cached_input_tokens,0),COALESCE(e.output_tokens,0),COALESCE(e.cache_write_tokens,0),COALESCE(f.facts_json,'')
	  FROM codex_recount_seats s
	  LEFT JOIN usage_events e ON e.event_key>='codex:response:'||s.digest||':' AND e.event_key<'codex:response:'||s.digest||':~'
	  LEFT JOIN usage_request_facts f ON f.event_key=e.event_key `+clause+` ORDER BY s.digest,e.event_key`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var seats []codexSeat
	for rows.Next() {
		var s codexSeat
		var path, facts string
		var offset int64
		v := &s.usage
		if err := rows.Scan(&s.digest, &s.thread, &s.counts.input, &s.counts.output, &s.projected, &s.countedBy, &s.held,
			&path, &offset, &v.Session, &v.EventAt, &v.Model, &v.Input, &v.CachedInput, &v.Output, &v.Write, &facts); err != nil {
			return nil, err
		}
		if codexCountsOf(*v) != s.counts {
			charge, err := CodexStoredCharge(facts, path, offset, s.counts.input, s.counts.output)
			if err != nil {
				charge = UsageEvidenceVector{Input: s.counts.input, Output: s.counts.output}
			}
			charge.Session, charge.EventAt = v.Session, v.EventAt
			*v = charge
		}
		if n := len(seats); n != 0 && seats[n-1].digest == s.digest {
			continue
		}
		seats = append(seats, s)
	}
	return seats, rows.Err()
}

type codexZeroRow struct {
	key, path, session, facts string
	offset                    int64
}

const codexZeroFacts = `json_extract(f.facts_json,'$.codex_rollout.measured')=0
	    AND (json_extract(f.facts_json,'$.codex_rollout.held')=1 OR json_extract(f.facts_json,'$.codex_rollout.counted_by')<>'')`

func codexZeroRows(ctx context.Context, tx *sql.Tx, digest string) ([]codexZeroRow, error) {
	prefix := codexResponseKeyPrefix + digest + ":"
	rows, err := tx.QueryContext(ctx, `SELECT e.event_key,e.source_path,e.session_id,e.source_offset,f.facts_json
	  FROM usage_events e JOIN usage_request_facts f ON f.event_key=e.event_key
	  WHERE e.event_key>=? AND e.event_key<? AND `+codexZeroFacts, prefix, prefix+"~")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []codexZeroRow
	for rows.Next() {
		var row codexZeroRow
		if err := rows.Scan(&row.key, &row.path, &row.session, &row.offset, &row.facts); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: registered response has no row", ErrUsageEvidenceChanged)
	}
	return out, nil
}

type codexBookedRow struct {
	codexZeroRow
	charge    codexCharge
	execution bool
}

func restoreCodexRow(row codexZeroRow, counts codexCounts) (codexBookedRow, error) {
	rollout, raw, err := readCodexRollout(row.facts)
	if err != nil {
		return codexBookedRow{}, err
	}
	charge, err := rollout.charge(row.path, row.offset, counts.input, counts.output)
	if err != nil {
		return codexBookedRow{}, err
	}
	rollout.Measured, rollout.CountedBy, rollout.Held, rollout.Warning = true, "", false, ""
	execution := rollout.Scope == "execution"
	if rollout.Scope == "unplaced" || execution && charge.pair == "compaction_partial" {
		rollout.Warning = codexConflictWarning
	}
	row.facts, err = marshalCodexRollout(row.facts, raw, rollout)
	return codexBookedRow{row, charge, execution}, err
}

// bookCodexLog gives a response back its own tokens and run, and returns the
// rows this changes.
func bookCodexLog(ctx context.Context, tx *sql.Tx, seat codexSeat) ([]codexZeroRow, error) {
	rows, err := codexZeroRows(ctx, tx, seat.digest)
	if err != nil {
		return nil, err
	}
	seat.countedBy, seat.held = "", false
	if err := seat.put(ctx, tx); err != nil {
		return nil, err
	}
	for _, row := range rows {
		booked, err := restoreCodexRow(row, seat.counts)
		if err != nil {
			return nil, err
		}
		v := booked.charge.usage
		if _, err := tx.ExecContext(ctx, `UPDATE usage_events SET model=?,input_tokens=?,cached_input_tokens=?,output_tokens=?,cache_write_tokens=? WHERE event_key=?`,
			v.Model, v.Input, v.CachedInput, v.Output, v.Write, row.key); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE usage_request_facts SET facts_json=? WHERE event_key=?`, booked.facts, row.key); err != nil {
			return nil, err
		}
		if booked.execution {
			if err := bindCodexRun(ctx, tx, row, booked.charge.source); err != nil {
				return nil, err
			}
		}
	}
	return rows, nil
}

// bindCodexRun binds a counted response to the run whose captured range of its
// source holds it, also after the source itself was detached.
func bindCodexRun(ctx context.Context, tx *sql.Tx, row codexZeroRow, source string) error {
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO usage_run_bindings(event_key,run_id)
	  SELECT e.event_key,s.run_id FROM usage_events e JOIN usage_run_sources s ON s.path=?
	  JOIN usage_runs r ON r.id=s.run_id AND r.client='codex'
	  WHERE e.event_key=? AND e.source_offset>=s.start_offset AND e.source_offset<s.end_offset
	    AND (s.start_hash<>'' OR rtrim(e.event_at,'Z')>=rtrim(r.started_at,'Z'))
	  ORDER BY s.run_id LIMIT 1`, source, row.key)
	return err
}

// placeCodexLog lets an observation stand for a held response. The response
// keeps no tokens and stops being reported as pending.
func placeCodexLog(ctx context.Context, tx *sql.Tx, seat codexSeat) error {
	rows, err := codexZeroRows(ctx, tx, seat.digest)
	if err != nil {
		return err
	}
	if err := seat.put(ctx, tx); err != nil {
		return err
	}
	for _, row := range rows {
		facts, err := editCodexRollout(row.facts, func(r *codexStoredRollout) {
			r.CountedBy, r.Held, r.Warning = seat.countedBy, false, ""
		})
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE usage_request_facts SET facts_json=? WHERE event_key=?`, facts, row.key); err != nil {
			return err
		}
	}
	return nil
}

// codexAnonymousObservations selects metered records without a response ID.
// The partial indexes need its first term. The sign keeps the planner off the
// one that starts with the response ID: nearly every record has none.
const codexAnonymousObservations = ` WHERE o.metered=1 AND +o.response_id='' AND o.state IN ('pending','otel_owned','jsonl_owned')
	AND o.input_tokens IS NOT NULL AND o.output_tokens IS NOT NULL AND o.input_tokens+o.output_tokens>0 AND `

func readCodexObservations(ctx context.Context, tx *sql.Tx, clause string, args ...any) ([]codexRecountObservation, error) {
	rows, err := tx.QueryContext(ctx, `SELECT `+telemetryExecutionColumns+`,o.producer_version,o.observed_at,o.reason`+
		telemetryExecutionTables+codexAnonymousObservations+clause+` ORDER BY o.observation_key`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []codexRecountObservation
	for rows.Next() {
		var o telemetryExecution
		var version, observed, reason string
		if err := rows.Scan(append(o.fields(), &version, &observed, &reason)...); err != nil {
			return nil, err
		}
		item := codexRecountObservation{key: o.key, thread: codexThreadKey(o.thread), source: o.source, version: version, usage: o.vector}
		// An unreadable time is the zero time, which no gate admits.
		item.observed, _ = time.Parse(time.RFC3339Nano, observed)
		item.received, _ = time.Parse(time.RFC3339Nano, o.received)
		switch {
		case item.thread == "":
			continue
		case o.state == "otel_owned":
			item.state = codexObservationCounted
		case reason == telemetryEquivalentReason:
			item.state = codexObservationTakenOver
		case o.state == "jsonl_owned":
			if item.settled = reason == telemetryMatchedReason; !item.settled && !slices.Contains(codexReviewedReasons, reason) {
				continue
			}
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

const (
	telemetryEquivalentReason = "jsonl_equivalent_execution"
	telemetryOverlapReason    = "jsonl_overlap_suppressed"
	telemetryRetainedReason   = "jsonl_retained_legacy_suppressed"
	// telemetryMatchedReason settles an observation because the transcript of
	// its thread holds as many requests with these counts.
	telemetryMatchedReason = "jsonl_count_matched"
	// telemetryMissingReason counts an observation whose request the transcript
	// certainly lacks.
	telemetryMissingReason = "jsonl_request_missing"
	// telemetryBackgroundReason counts an observation of a thread without any
	// transcript execution.
	telemetryBackgroundReason = "no_jsonl_evidence"
)

// codexReviewedReasons are earlier decisions that never compared counts. The
// recount reviews each of them once.
var codexReviewedReasons = []string{"jsonl_evidence", telemetryOverlapReason, telemetryRetainedReason}

// readCodexIdentified returns the metered observations of a thread that carry
// a response ID, or those of every thread when thread is empty.
func readCodexIdentified(ctx context.Context, tx *sql.Tx, thread string) ([]telemetryExecution, error) {
	// Few records have one, and the index holds them together.
	const identified = ` WHERE o.metered=1 AND o.response_id>'' AND o.source='receiver'`
	if thread == "" {
		return telemetryExecutions(ctx, tx, identified)
	}
	return telemetryExecutions(ctx, tx, identified+` AND lower(o.thread_id)=?`, thread)
}
