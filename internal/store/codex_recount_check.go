package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// errCodexRecountDamaged reports a response without tokens whose usage nothing
// holds, or cannot be given back.
var errCodexRecountDamaged = errors.New("codex recount references are damaged")

// ValidateCodexRecount checks that no response without tokens has lost the
// request it stands for: it names a counted observation that no other response
// names or it is held, and its row still proves the usage it would get back.
// A database from before the recount has nothing to check.
func ValidateCodexRecount(ctx context.Context, tx *sql.Tx) error {
	var present bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='codex_recount_seats')`).Scan(&present); err != nil || !present {
		return err
	}
	// Check the stored references even if an archive has lost the unique index.
	// The usual partial index lets SQLite group just the nonempty keys.
	var damaged bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
	  SELECT 1 FROM codex_recount_seats WHERE counted_by<>''
	  GROUP BY counted_by HAVING count(*)>1
	  UNION ALL
	  SELECT 1 FROM codex_recount_seats s WHERE s.counted_by<>'' AND (s.held<>0
	    OR NOT EXISTS(SELECT 1 FROM telemetry_observations o JOIN telemetry_contributions c USING(observation_key) JOIN usage_events e ON e.event_key=c.event_key
	      WHERE o.observation_key=s.counted_by AND o.state='otel_owned' AND o.input_tokens=s.input_tokens AND o.output_tokens=s.output_tokens)))`).Scan(&damaged); err != nil {
		return err
	}
	if damaged {
		return errCodexRecountDamaged
	}
	// Every row without tokens on one side, every registration of one on the
	// other. A row of another kind has neither.
	rows, err := tx.QueryContext(ctx, `SELECT s.digest,s.input_tokens,s.output_tokens,s.counted_by,s.held,
	    e.source_path,e.source_offset,e.input_tokens+e.cached_input_tokens+e.output_tokens+e.cache_write_tokens,f.facts_json
	  FROM codex_recount_seats s
	  LEFT JOIN usage_events e ON e.event_key>='codex:response:'||s.digest||':' AND e.event_key<'codex:response:'||s.digest||':~'
	  LEFT JOIN usage_request_facts f ON f.event_key=e.event_key
	  WHERE s.held=1 OR s.counted_by<>''
	  UNION ALL
	  SELECT NULL,0,0,'',0,e.source_path,e.source_offset,0,f.facts_json
	  FROM usage_events e JOIN usage_request_facts f ON f.event_key=e.event_key
	  WHERE e.event_key>='codex:response:' AND e.event_key<'codex:response:~'
	    AND (json_extract(f.facts_json,'$.codex_rollout.held')=1 OR json_extract(f.facts_json,'$.codex_rollout.counted_by')<>'')
	    AND NOT EXISTS(SELECT 1 FROM codex_recount_seats s WHERE s.digest=substr(e.event_key,length('codex:response:')+1,64) AND (s.held=1 OR s.counted_by<>''))`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var digest, path, facts sql.NullString
		var offset, tokens sql.NullInt64
		var counts codexCounts
		var countedBy string
		var held bool
		if err := rows.Scan(&digest, &counts.input, &counts.output, &countedBy, &held, &path, &offset, &tokens, &facts); err != nil {
			return err
		}
		if !digest.Valid || !facts.Valid || tokens.Int64 != 0 {
			return errCodexRecountDamaged
		}
		rollout, _, err := readCodexRollout(facts.String)
		if err != nil {
			return fmt.Errorf("%w: %w", errCodexRecountDamaged, err)
		}
		warning := ""
		if held {
			warning = CodexRecountAmbiguous
		}
		if rollout.Measured || rollout.CountedBy != countedBy || rollout.Held != held || rollout.Warning != warning {
			return errCodexRecountDamaged
		}
		if _, err := codexStoredCharge(facts.String, path.String, offset.Int64, counts.input, counts.output); err != nil {
			return fmt.Errorf("%w: %w", errCodexRecountDamaged, err)
		}
	}
	return rows.Err()
}
