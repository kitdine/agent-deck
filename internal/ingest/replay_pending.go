package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/kitdine/agent-deck/internal/sourceid"
)

func MarkReplay(ctx context.Context, tx *sql.Tx, key sourceid.Key, domain Domain, reason ReplayReason) error {
	return MarkReplayWithEvidence(ctx, tx, key, domain, reason, "")
}

// MarkReplayWithEvidence schedules a usage replay for a known source, even
// if discovery has not yet committed its first checkpoint.
func MarkReplayWithEvidence(ctx context.Context, tx *sql.Tx, key sourceid.Key, domain Domain, reason ReplayReason, evidenceDigest string) error {
	if err := markableReplay(tx, key.Client, key.Stored, domain, reason); err != nil {
		return err
	}
	_, err := markReplayTarget(ctx, tx, key.Client, "source", key.Stored, reason, evidenceDigest)
	return err
}

func MarkSessionReplay(ctx context.Context, tx *sql.Tx, client sourceid.Client, sessionID string, domain Domain, reason ReplayReason) error {
	return defaultRegistry.MarkSessionReplay(ctx, tx, client, sessionID, domain, reason)
}

func (r *Registry) MarkSessionReplay(ctx context.Context, tx *sql.Tx, client sourceid.Client, sessionID string, domain Domain, reason ReplayReason) error {
	return r.MarkSessionReplayWithEvidence(ctx, tx, client, sessionID, domain, reason, "")
}

// MarkSessionReplayWithEvidence records the closure even if it is still empty.
func (r *Registry) MarkSessionReplayWithEvidence(ctx context.Context, tx *sql.Tx, client sourceid.Client, sessionID string, domain Domain, reason ReplayReason, evidenceDigest string) error {
	if err := markableReplay(tx, client, sessionID, domain, reason); err != nil {
		return err
	}
	rows, err := committedSessionRows(ctx, tx, sessionID)
	if err != nil {
		return err
	}
	changed, err := markReplayTarget(ctx, tx, client, "session", sessionID, reason, evidenceDigest)
	if err != nil {
		return err
	}
	for _, key := range r.Dependencies(client, sessionID, domain, rows).Members {
		// A retry of the same session mark must leave completed sources done.
		var done bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_replay_pending, json_each(completed_sources)
		  WHERE client=? AND domain='usage' AND target_kind='session' AND target_key=? AND value=?)`,
			client, sessionID, key.Stored).Scan(&done)
		if err != nil {
			return err
		}
		if done {
			continue
		}
		if !changed {
			// An old session retry can discover a missing member, but it
			// cannot replace evidence independently recorded for that source.
			reasons, err := json.Marshal([]ReplayReason{reason})
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO usage_replay_pending(client,domain,target_kind,target_key,reasons,evidence_digest)
			  SELECT ?,'usage','source',?,?,? WHERE NOT EXISTS(
			    SELECT 1 FROM usage_replay_pending WHERE client=? AND domain='usage' AND target_kind='source' AND target_key=?)`,
				client, key.Stored, string(reasons), evidenceDigest, client, key.Stored); err != nil {
				return err
			}
			continue
		}
		if _, err := markReplayTarget(ctx, tx, client, "source", key.Stored, reason, evidenceDigest); err != nil {
			return err
		}
	}
	return nil
}

func markableReplay(tx *sql.Tx, client sourceid.Client, key string, domain Domain, reason ReplayReason) error {
	if domain != DomainUsage {
		return ErrReplayDomainUnsupported
	}
	if tx == nil {
		return errors.New("replay marker requires a core database transaction")
	}
	if _, known := sourceid.LookupClient(string(client)); !known || key == "" {
		return errors.New("replay marker requires a known client and target")
	}
	if !reason.valid() {
		return errors.New("invalid replay reason")
	}
	return nil
}

func markReplayTarget(ctx context.Context, tx *sql.Tx, client sourceid.Client, kind, key string, reason ReplayReason, digest string) (bool, error) {
	var encoded, previousDigest string
	err := tx.QueryRowContext(ctx, `SELECT reasons,evidence_digest FROM usage_replay_pending
	  WHERE client=? AND domain='usage' AND target_kind=? AND target_key=?`, client, kind, key).Scan(&encoded, &previousDigest)
	var reasons []ReplayReason
	switch {
	case err == nil:
		if err := json.Unmarshal([]byte(encoded), &reasons); err != nil {
			return false, err
		}
	case errors.Is(err, sql.ErrNoRows):
	default:
		return false, err
	}
	if digest == "" {
		digest = previousDigest
	}
	if slices.Contains(reasons, reason) {
		if digest == previousDigest {
			return false, nil
		}
	} else {
		reasons = append(reasons, reason)
		slices.SortFunc(reasons, func(a, b ReplayReason) int { return reasonOrder[a] - reasonOrder[b] })
	}
	merged, err := json.Marshal(reasons)
	if err != nil {
		return false, err
	}
	// A newly allocated generation cannot equal an older capture, even if
	// another successful scan deleted that target in the meantime.
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_replay_pending(client,domain,target_kind,target_key,reasons,evidence_digest)
	  VALUES(?,'usage',?,?,?,?)
	  ON CONFLICT(client,domain,target_kind,target_key) DO UPDATE SET
	  generation=excluded.generation,reasons=excluded.reasons,evidence_digest=excluded.evidence_digest,completed_sources='[]'`,
		client, kind, key, string(merged), digest)
	return err == nil, err
}

func committedSessionRows(ctx context.Context, tx *sql.Tx, sessionID string) ([]SourceRow, error) {
	result, err := tx.QueryContext(ctx, `SELECT s.path,s.identity,s.parser_version,COALESCE(s.client,''),s.source_kind,s.format_id,
	  (SELECT json_group_array(client) FROM (SELECT DISTINCT e.client FROM usage_events e WHERE e.source_path=s.path))
	  FROM usage_source_files s WHERE s.session_id=? ORDER BY s.path`, sessionID)
	if err != nil {
		return nil, err
	}
	defer result.Close()
	var rows []SourceRow
	for result.Next() {
		var path, identity, clients string
		var client sourceid.Client
		var kind sourceid.Kind
		row := SourceRow{Session: sessionID}
		if err := result.Scan(&path, &identity, &row.Revision, &client, &kind, &row.FormatID, &clients); err != nil {
			return nil, err
		}
		row.Key = sourceid.Key{Stored: path}
		if key, ok := sourceid.ParseStored(path, sourceid.RowIdentity{
			Client: client, Kind: kind, Identity: identity, EventClients: decodeClients(clients),
		}); ok {
			row.Key = key
		}
		rows = append(rows, row)
	}
	return rows, result.Err()
}

// UsageReplayCapture binds completion to the requests known before opening
// a source. A session discovered only by reading its body is eligible next
// time if its newly identified closure already has a pending request.
type UsageReplayCapture struct {
	SourceGeneration, SessionGeneration uint64
	Session                             string
}

func (c UsageReplayCapture) Pending() bool {
	return c.SourceGeneration != 0 || c.SessionGeneration != 0
}

type replayQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func CaptureUsageReplay(ctx context.Context, q replayQueryer, key sourceid.Key, session string) (UsageReplayCapture, error) {
	capture := UsageReplayCapture{Session: session}
	err := q.QueryRowContext(ctx, `SELECT
	  COALESCE((SELECT generation FROM usage_replay_pending
	    WHERE client=? AND domain='usage' AND target_kind='source' AND target_key=?),0),
	  COALESCE((SELECT generation FROM usage_replay_pending
	    WHERE client=? AND domain='usage' AND target_kind='session' AND target_key=?
	      AND NOT EXISTS(SELECT 1 FROM json_each(completed_sources) WHERE value=?)),0)`,
		key.Client, key.Stored, key.Client, session, key.Stored).Scan(&capture.SourceGeneration, &capture.SessionGeneration)
	return capture, err
}

// CompleteUsageReplay clears only the captured generation. A session
// request remains pending until all its known dependencies have completed.
func CompleteUsageReplay(ctx context.Context, tx *sql.Tx, key sourceid.Key, capture UsageReplayCapture) error {
	return defaultRegistry.CompleteUsageReplay(ctx, tx, key, capture)
}

// CompleteUsageReplay uses the registry that scheduled the replay to resolve
// session dependencies before clearing the captured generation.
func (r *Registry) CompleteUsageReplay(ctx context.Context, tx *sql.Tx, key sourceid.Key, capture UsageReplayCapture) error {
	if capture.SourceGeneration != 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM usage_replay_pending
		  WHERE client=? AND domain='usage' AND target_kind='source' AND target_key=? AND generation=?`,
			key.Client, key.Stored, capture.SourceGeneration); err != nil {
			return err
		}
	}
	if capture.SessionGeneration == 0 {
		return nil
	}
	row := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_replay_pending
	  WHERE client=? AND domain='usage' AND target_kind='source' AND target_key=?)`, key.Client, key.Stored)
	var newer bool
	if err := row.Scan(&newer); err != nil || newer {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE usage_replay_pending SET completed_sources=json_insert(completed_sources,'$[#]',?)
	  WHERE client=? AND domain='usage' AND target_kind='session' AND target_key=? AND generation=?
	    AND NOT EXISTS(SELECT 1 FROM json_each(completed_sources) WHERE value=?)`,
		key.Stored, key.Client, capture.Session, capture.SessionGeneration, key.Stored)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed == 0 {
		return err
	}
	rows, err := committedSessionRows(ctx, tx, capture.Session)
	if err != nil {
		return err
	}
	deps := r.Dependencies(key.Client, capture.Session, DomainUsage, rows)
	if !deps.Complete || len(deps.Members) == 0 {
		return nil
	}
	var completedJSON string
	if err := tx.QueryRowContext(ctx, `SELECT completed_sources FROM usage_replay_pending WHERE generation=?`,
		capture.SessionGeneration).Scan(&completedJSON); err != nil {
		return err
	}
	var completed []string
	if err := json.Unmarshal([]byte(completedJSON), &completed); err != nil {
		return err
	}
	for _, member := range deps.Members {
		if !slices.Contains(completed, member.Stored) {
			return nil
		}
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM usage_replay_pending WHERE generation=?`, capture.SessionGeneration)
	return err
}
