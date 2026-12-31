package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

func codexBatchValues(n int, value string) string {
	return strings.Repeat(value+",", n-1) + value
}

func codexBatchArgs(keys []string) []any {
	args := make([]any, len(keys))
	for i, key := range keys {
		args[i] = key
	}
	return args
}

func writeCodexBatch(ctx context.Context, tx *sql.Tx, want int, query string, args ...any) error {
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != int64(want) {
		return errors.Join(err, ErrUsageEvidenceChanged)
	}
	return nil
}

type codexReleaseRow struct {
	codexBookedRow
	at  string
	run sql.NullInt64
}

func readCodexReleaseBatch(ctx context.Context, tx *sql.Tx, digests []string, seats map[string]codexSeat) ([]codexReleaseRow, error) {
	if len(digests) == 0 {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx, `WITH selected(digest) AS (VALUES `+codexBatchValues(len(digests), "(?)")+`)
	  SELECT d.digest,e.event_key,e.source_path,e.session_id,e.source_offset,f.facts_json,e.event_at FROM selected d
	  CROSS JOIN usage_events e ON e.event_key>='codex:response:'||d.digest||':' AND e.event_key<'codex:response:'||d.digest||':~'
	  CROSS JOIN usage_request_facts f ON f.event_key=e.event_key WHERE `+codexZeroFacts, codexBatchArgs(digests)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []codexReleaseRow
	found := make(map[string]bool, len(digests))
	for rows.Next() {
		var digest, at string
		var row codexZeroRow
		if err := rows.Scan(&digest, &row.key, &row.path, &row.session, &row.offset, &row.facts, &at); err != nil {
			return nil, err
		}
		booked, err := restoreCodexRow(row, seats[digest].counts)
		if err != nil {
			return nil, err
		}
		out = append(out, codexReleaseRow{codexBookedRow: booked, at: strings.TrimRight(at, "Z")})
		found[digest] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(found) != len(digests) {
		return nil, fmt.Errorf("%w: registered response has no row", ErrUsageEvidenceChanged)
	}
	return out, findCodexReleaseRuns(ctx, tx, out)
}

// findCodexReleaseRuns reads each original path's ranges once per batch.
// A detached row retains the representation's original path for this lookup.
func findCodexReleaseRuns(ctx context.Context, tx *sql.Tx, releases []codexReleaseRow) error {
	type runRange struct {
		id, start, end int64
		hasStartHash   bool
		startedAt      string
	}
	ranges := map[string][]runRange{}
	for _, row := range releases {
		if row.execution {
			ranges[row.charge.source] = nil
		}
	}
	for paths := range slices.Chunk(slices.Sorted(maps.Keys(ranges)), codexRecountBatchSize) {
		rows, err := tx.QueryContext(ctx, `SELECT s.path,s.run_id,s.start_offset,s.end_offset,s.start_hash<>'',rtrim(r.started_at,'Z')
		  FROM usage_run_sources s JOIN usage_runs r ON r.id=s.run_id AND r.client='codex'
		  WHERE s.end_offset IS NOT NULL AND s.path IN (`+codexBatchValues(len(paths), "?")+`) ORDER BY s.run_id`, codexBatchArgs(paths)...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var path string
			var run runRange
			if err := rows.Scan(&path, &run.id, &run.start, &run.end, &run.hasStartHash, &run.startedAt); err != nil {
				rows.Close()
				return err
			}
			ranges[path] = append(ranges[path], run)
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	for i := range releases {
		row := &releases[i]
		if !row.execution {
			continue
		}
		for _, run := range ranges[row.charge.source] {
			if row.offset >= run.start && row.offset < run.end && (run.hasStartHash || row.at >= run.startedAt) {
				row.run = sql.NullInt64{Int64: run.id, Valid: true}
				break // the lowest eligible run ID
			}
		}
	}
	return nil
}

func writeCodexReleases(ctx context.Context, tx *sql.Tx, seats []codexSeat, rows []codexReleaseRow) error {
	var remove, keep []any
	for _, seat := range seats {
		if seat.projected {
			keep = append(keep, seat.digest, codexThreadKey(seat.thread), seat.counts.input, seat.counts.output)
		} else {
			remove = append(remove, seat.digest)
		}
	}
	if len(remove) != 0 {
		if err := writeCodexBatch(ctx, tx, len(remove), `DELETE FROM codex_recount_seats WHERE digest IN (`+codexBatchValues(len(remove), "?")+`)`, remove...); err != nil {
			return err
		}
	}
	if n := len(keep) / 4; n != 0 {
		if err := writeCodexBatch(ctx, tx, n, putCodexSeat+codexBatchValues(n, "(?,?,?,?,1,'',0)")+updateCodexSeat, keep...); err != nil {
			return err
		}
	}
	// A selected digest can have several physical rows. Bound the SQL size
	// independently of the logical batch limit.
	for part := range slices.Chunk(rows, codexRecountBatchSize) {
		events, facts, runs := make([]any, 0, 6*len(part)), make([]any, 0, 2*len(part)), make([]any, 0, 2*len(part))
		for _, row := range part {
			v := row.charge.usage
			events = append(events, row.key, v.Model, v.Input, v.CachedInput, v.Output, v.Write)
			facts = append(facts, row.key, row.facts)
			if row.run.Valid {
				runs = append(runs, row.key, row.run.Int64)
			}
		}
		if err := writeCodexBatch(ctx, tx, len(part), `WITH restored(key,model,input,cached,output,write) AS (VALUES `+codexBatchValues(len(part), "(?,?,?,?,?,?)")+`)
		  UPDATE usage_events AS e SET model=r.model,input_tokens=r.input,cached_input_tokens=r.cached,output_tokens=r.output,cache_write_tokens=r.write
		  FROM restored r WHERE e.event_key=r.key`, events...); err != nil {
			return err
		}
		if err := writeCodexBatch(ctx, tx, len(part), `WITH restored(key,facts) AS (VALUES `+codexBatchValues(len(part), "(?,?)")+`)
		  UPDATE usage_request_facts AS f SET facts_json=r.facts FROM restored r WHERE f.event_key=r.key`, facts...); err != nil {
			return err
		}
		if n := len(runs) / 2; n != 0 {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO usage_run_bindings(event_key,run_id) VALUES `+codexBatchValues(n, "(?,?)"), runs...); err != nil {
				return err
			}
		}
	}
	return nil
}

func settleCodexObservations(ctx context.Context, tx *sql.Tx, thread string, keys []string, state, reason string) error {
	if err := clearCodexBatchEvidence(ctx, tx, thread, keys); err != nil {
		return err
	}
	args := append([]any{state, reason, thread}, codexBatchArgs(keys)...)
	return writeCodexBatch(ctx, tx, len(keys), `UPDATE telemetry_observations SET state=?,reason=? WHERE lower(thread_id)=?
	  AND metered=1 AND input_tokens IS NOT NULL AND output_tokens IS NOT NULL
	  AND observation_key IN (`+codexBatchValues(len(keys), "?")+`) AND state IN ('pending','jsonl_owned')
	  AND NOT EXISTS(SELECT 1 FROM telemetry_contributions c WHERE c.observation_key=telemetry_observations.observation_key)`, args...)
}

func clearCodexBatchEvidence(ctx context.Context, tx *sql.Tx, thread string, keys []string) error {
	evidence := make([]any, 0, len(keys))
	for _, key := range keys {
		evidence = append(evidence, telemetryPendingEvidenceKey(thread, key))
	}
	rows, err := tx.QueryContext(ctx, `SELECT evidence_key,evidence_version FROM usage_correction_evidence
	  WHERE client='codex' AND kind='pending' AND evidence_key IN (`+codexBatchValues(len(evidence), "?")+`)`, evidence...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var versioned []any
	for rows.Next() {
		var key string
		var version int64
		if err := rows.Scan(&key, &version); err != nil {
			return err
		}
		versioned = append(versioned, key, version)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if n := len(versioned) / 2; n != 0 {
		return writeCodexBatch(ctx, tx, n, `DELETE FROM usage_correction_evidence WHERE client='codex' AND kind='pending'
		  AND (evidence_key,evidence_version) IN (VALUES `+codexBatchValues(n, "(?,?)")+`)`, versioned...)
	}
	return nil
}

// countCodexContributions writes exactly the observations this batch just
// promoted. Historical contribution repair has its own selection and scope.
// Both SELECTs seek by the selected keys; the state guards must not drive
// a scan of previously owned observations outside this batch.
func countCodexContributions(ctx context.Context, tx *sql.Tx, thread string, keys []string) error {
	values := codexBatchValues(len(keys), "?")
	args := append([]any{TelemetrySourcePrefix, thread}, codexBatchArgs(keys)...)
	if _, err := tx.ExecContext(ctx, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,cache_write_tokens,source_path,source_offset)
	  SELECT ?1||o.observation_key,'codex',?2,o.observation_key,COALESCE(NULLIF(o.record_at,''),o.received_at),o.model,
	    o.input_tokens,COALESCE(o.cached_tokens,0),o.output_tokens,COALESCE(o.cache_write_tokens,0),?1||o.observation_key,0
	  FROM telemetry_observations o WHERE o.observation_key IN (`+values+`) AND +o.state='otel_owned'
	  ON CONFLICT(event_key) DO NOTHING`, args...); err != nil {
		return err
	}
	args = append([]any{TelemetrySourcePrefix}, codexBatchArgs(keys)...)
	return writeCodexBatch(ctx, tx, len(keys), `INSERT INTO telemetry_contributions(observation_key,event_key)
	  SELECT o.observation_key,e.event_key FROM telemetry_observations o
	  JOIN usage_events e ON e.event_key=?1||o.observation_key WHERE o.observation_key IN (`+values+`) AND +o.state='otel_owned'
	  ON CONFLICT(observation_key) DO UPDATE SET event_key=excluded.event_key`, args...)
}
