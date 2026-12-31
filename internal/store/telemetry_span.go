package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// settlementSpans belongs to one ordinary transaction or one review attempt.
// A nil receiver keeps the original SQL for publication and takeover.
type settlementSpans struct {
	checked, legacy bool
	early           *appendSpan
}

type appendSpan struct {
	session     string
	keys        []string
	first, last any
}

// A BEFORE INSERT trigger would observe even the conflict arm of the old
// upsert. Keep that statement intact for nonstandard trigger layouts.
func (s *settlementSpans) check(ctx context.Context, tx *sql.Tx) error {
	if s.checked {
		return nil
	}
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM temp.sqlite_schema WHERE type='trigger')
 OR EXISTS(SELECT 1 FROM main.sqlite_schema WHERE type='trigger' AND tbl_name='usage_sessions'
   AND instr(sql,'CREATE TRIGGER '||name||' AFTER ')<>1)`).Scan(&s.legacy)
	s.checked = err == nil
	return err
}

// The review writes observations, links and evidence, never native request
// facts. Check for triggers that could change the counted set as a side effect.
// The standard event triggers only invalidate projections. References to the
// event table in their declaration are harmless; body references are not.
func appendSpanSafe(ctx context.Context, tx *sql.Tx) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT tbl_name,sql FROM main.sqlite_schema
 WHERE type='trigger' AND tbl_name<>'usage_request_facts'
 AND (instr(lower(sql),'usage_events') OR instr(lower(sql),'usage_request_facts'))`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var table, ddl string
		if err := rows.Scan(&table, &ddl); err != nil {
			return false, err
		}
		_, body, ok := strings.Cut(ddl, " ON usage_events ")
		body = strings.ToLower(body)
		if table != "usage_events" || !ok || strings.Contains(body, "usage_events") || strings.Contains(body, "usage_request_facts") {
			return false, nil
		}
	}
	return true, rows.Err()
}

const countedSpanSQL = `SELECT min(e.event_at),max(e.event_at)` + codexCountedScope

// prepare runs only for an optimistic append-only review. An unsuccessful
// lock upgrade discards this object together with its SQLite snapshot.
func (s *settlementSpans) prepare(ctx context.Context, tx *sql.Tx, session string, keys []string) error {
	if err := s.check(ctx, tx); err != nil || s.legacy {
		return err
	}
	if safe, err := appendSpanSafe(ctx, tx); err != nil || !safe {
		return err
	}
	early := &appendSpan{session: session, keys: keys}
	if err := tx.QueryRowContext(ctx, countedSpanSQL, session).Scan(&early.first, &early.last); err != nil {
		return err
	}
	s.early = early
	return nil
}

type sessionSpan struct {
	first, last  any
	exists, same bool
}

// The aggregate always has one row. Two NULL extrema mean no counted
// events, a different case from an unchanged existing session.
const currentSpanSQL = `
 SELECT span.lo,span.hi,s.session_id IS NOT NULL,(s.first_at,s.last_at) IS (span.lo,span.hi),span.n
 FROM span LEFT JOIN usage_sessions s ON s.client='codex' AND s.session_id=?1`

func (s *settlementSpans) read(ctx context.Context, tx *sql.Tx, session string) (sessionSpan, error) {
	var span sessionSpan
	var n int
	scan := func(row *sql.Row) error { return row.Scan(&span.first, &span.last, &span.exists, &span.same, &n) }
	if old := s.early; old != nil && old.session == session {
		// Use actual linked rows, not planned timestamps. ON CONFLICT may have
		// preserved an older event. A wrong key or spelling requires the full read.
		// Keep contribution keys first so larger batches cannot scan the session.
		s.early = nil
		args := append([]any{session, old.first, old.last}, codexBatchArgs(old.keys)...)
		err := scan(tx.QueryRowContext(ctx, `WITH times(at) AS (
   SELECT ?2 UNION ALL SELECT ?3 UNION ALL
   SELECT e.event_at FROM telemetry_contributions c CROSS JOIN usage_events e USING(event_key)
   WHERE c.observation_key IN (`+codexBatchValues(len(old.keys), "?")+`)
    AND e.event_key='otel:'||c.observation_key AND e.event_id=c.observation_key
    AND e.client='codex' AND e.session_id=?1
  ), span(lo,hi,n) AS (SELECT min(at),max(at),count(*)-2 FROM times)`+currentSpanSQL, args...))
		if err != nil || n == len(old.keys) {
			return span, err
		}
	}
	err := scan(tx.QueryRowContext(ctx, `WITH span(lo,hi,n) AS (SELECT min(e.event_at),max(e.event_at),0`+codexCountedScope+`)`+currentSpanSQL, session))
	return span, err
}

func (s *settlementSpans) sync(ctx context.Context, tx *sql.Tx, session string) error {
	if s == nil {
		return syncCodexSessionSpan(ctx, tx, session)
	}
	if err := s.check(ctx, tx); err != nil {
		return err
	}
	if s.legacy {
		return syncCodexSessionSpan(ctx, tx, session)
	}
	span, err := s.read(ctx, tx, session)
	if err != nil {
		return err
	}
	var result sql.Result
	switch {
	case span.first == nil && !span.exists, span.same:
		return nil
	case span.first == nil:
		result, err = tx.ExecContext(ctx, `DELETE FROM usage_sessions WHERE client='codex' AND session_id=?`, session)
	case span.exists:
		result, err = tx.ExecContext(ctx, `UPDATE usage_sessions SET first_at=?2,last_at=?3
    WHERE client='codex' AND session_id=?1 AND (first_at,last_at) IS NOT (?2,?3)`, session, span.first, span.last)
	default:
		// Initial source time is deliberately read only for a new row.
		result, err = tx.ExecContext(ctx, `INSERT INTO usage_sessions(client,session_id,first_at,last_at,started_at)
    VALUES('codex',?1,?2,?3,COALESCE((SELECT min(s.session_started_at)
    FROM usage_source_files s WHERE s.client='codex' AND s.session_id=?1 AND s.session_started_at<>''),''))`, session, span.first, span.last)
	}
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("%w: session span changed %d rows", ErrUsageEvidenceChanged, n)
	}
	return nil
}
