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

// replayStore is where one domain keeps its requests. The usage domain lives
// in the core database and the session domain in the session database, so a
// request is written in a transaction of its own domain's database.
type replayStore struct {
	domain Domain
	table  string
	rows   func(context.Context, *sql.Tx, string) ([]SourceRow, error)
}

func replayStoreFor(domain Domain) (replayStore, bool) {
	switch domain {
	case DomainUsage:
		return replayStore{domain, "usage_replay_pending", committedSessionRows}, true
	case DomainSession:
		return replayStore{domain, "session_replay_pending", committedIndexRows}, true
	}
	return replayStore{}, false
}

// MarkReplayWithEvidence schedules a replay for a known source, even if
// discovery has not yet committed its first checkpoint.
func MarkReplayWithEvidence(ctx context.Context, tx *sql.Tx, key sourceid.Key, domain Domain, reason ReplayReason, evidenceDigest string) error {
	target, err := markableReplay(ctx, tx, key.Client, key.Stored, domain, reason)
	if err != nil {
		return err
	}
	_, err = target.mark(ctx, tx, key.Client, "source", key.Stored, reason, evidenceDigest)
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
	target, err := markableReplay(ctx, tx, client, sessionID, domain, reason)
	if err != nil {
		return err
	}
	rows, err := target.rows(ctx, tx, sessionID)
	if err != nil {
		return err
	}
	changed, err := target.mark(ctx, tx, client, "session", sessionID, reason, evidenceDigest)
	if err != nil {
		return err
	}
	for _, key := range r.Dependencies(client, sessionID, domain, rows).Members {
		// A retry of the same session mark must leave completed sources done.
		var done bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM `+target.table+`, json_each(completed_sources)
		  WHERE client=? AND domain=? AND target_kind='session' AND target_key=? AND value=?)`,
			client, domain, sessionID, key.Stored).Scan(&done)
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
			if _, err := tx.ExecContext(ctx, `INSERT INTO `+target.table+`(client,domain,target_kind,target_key,reasons,evidence_digest)
			  SELECT ?1,?2,'source',?3,?4,?5 WHERE NOT EXISTS(
			    SELECT 1 FROM `+target.table+` WHERE client=?1 AND domain=?2 AND target_kind='source' AND target_key=?3)`,
				client, domain, key.Stored, string(reasons), evidenceDigest); err != nil {
				return err
			}
			continue
		}
		if _, err := target.mark(ctx, tx, client, "source", key.Stored, reason, evidenceDigest); err != nil {
			return err
		}
	}
	return nil
}

func markableReplay(ctx context.Context, tx *sql.Tx, client sourceid.Client, key string, domain Domain, reason ReplayReason) (replayStore, error) {
	target, known := replayStoreFor(domain)
	if !known {
		return target, ErrReplayDomainUnsupported
	}
	if tx == nil {
		return target, errors.New("replay marker requires a transaction of the domain's database")
	}
	if _, known := sourceid.LookupClient(string(client)); !known || key == "" {
		return target, errors.New("replay marker requires a known client and target")
	}
	if !reason.valid() {
		return target, errors.New("invalid replay reason")
	}
	var present bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name=?)`, target.table).Scan(&present); err != nil {
		return target, err
	}
	if !present {
		return target, ErrReplayDomainUnsupported
	}
	return target, nil
}

func (s replayStore) mark(ctx context.Context, tx *sql.Tx, client sourceid.Client, kind, key string, reason ReplayReason, digest string) (bool, error) {
	var encoded, previousDigest string
	var previousGeneration uint64
	err := tx.QueryRowContext(ctx, `SELECT reasons,evidence_digest,generation FROM `+s.table+`
	  WHERE client=? AND domain=? AND target_kind=? AND target_key=?`, client, s.domain, kind, key).Scan(&encoded, &previousDigest, &previousGeneration)
	var reasons []ReplayReason
	switch {
	case err == nil:
		if kind == "session" && s.domain == DomainSession {
			evidence, err := readSessionReplayEvidence(previousDigest)
			if err != nil {
				return false, err
			}
			previousDigest = evidence.Digest
		}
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
	_, err = tx.ExecContext(ctx, `INSERT INTO `+s.table+`(client,domain,target_kind,target_key,reasons,evidence_digest)
	  VALUES(?,?,?,?,?,?)
	  ON CONFLICT(client,domain,target_kind,target_key) DO UPDATE SET
	  generation=excluded.generation,reasons=excluded.reasons,evidence_digest=excluded.evidence_digest,completed_sources='[]'`,
		client, s.domain, kind, key, string(merged), digest)
	if err == nil && previousGeneration != 0 && s.domain == DomainUsage && kind == "session" {
		err = clearUsageReplayMembers(ctx, tx, previousGeneration)
	}
	return err == nil, err
}

// committedIndexRows is committedSessionRows for the session index, whose
// rows carry the client but no format: they keep the client's default.
func committedIndexRows(ctx context.Context, tx *sql.Tx, sessionID string) ([]SourceRow, error) {
	result, err := tx.QueryContext(ctx, `SELECT s.source_path,s.identity,s.parser_version,m.client
	  FROM session_metadata m JOIN session_sources s USING(source_path) WHERE m.session_id=? ORDER BY s.source_path,m.client`, sessionID)
	if err != nil {
		return nil, err
	}
	defer result.Close()
	var rows []SourceRow
	for result.Next() {
		var path, identity string
		var client sourceid.Client
		row := SourceRow{Session: sessionID}
		if err := result.Scan(&path, &identity, &row.Revision, &client); err != nil {
			return nil, err
		}
		row.Key = sourceid.Key{Stored: path}
		if key, ok := sourceid.ParseStored(path, sourceid.RowIdentity{Client: client, Identity: identity}); ok {
			row.Key = key
		}
		rows = append(rows, row)
	}
	return rows, result.Err()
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

// ReplayCapture binds completion to the requests known before opening
// a source. A session discovered only by reading its body is eligible next
// time if its newly identified closure already has a pending request.
type ReplayCapture struct {
	SourceGeneration, SessionGeneration uint64
	Session                             string
}

// UsageReplayCapture is a capture of the usage domain.
type UsageReplayCapture = ReplayCapture

func (c ReplayCapture) Pending() bool {
	return c.SourceGeneration != 0 || c.SessionGeneration != 0
}

type replayQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func CaptureUsageReplay(ctx context.Context, q replayQueryer, key sourceid.Key, session string) (UsageReplayCapture, error) {
	capture, err := CaptureReplay(ctx, q, key, session, DomainUsage)
	if err == nil && session == "" && capture.SourceGeneration != 0 {
		err = bindFirstUsageSession(ctx, q, key, &capture)
	}
	return capture, err
}

// CaptureReplay reads the requests of one domain from that domain's database.
func CaptureReplay(ctx context.Context, q replayQueryer, key sourceid.Key, session string, domain Domain) (ReplayCapture, error) {
	capture := ReplayCapture{Session: session}
	target, known := replayStoreFor(domain)
	if !known {
		return capture, ErrReplayDomainUnsupported
	}
	err := q.QueryRowContext(ctx, `SELECT
	  COALESCE((SELECT generation FROM `+target.table+`
	    WHERE client=?1 AND domain=?2 AND target_kind='source' AND target_key=?3),0),
	  COALESCE((SELECT generation FROM `+target.table+`
	    WHERE client=?1 AND domain=?2 AND target_kind='session' AND target_key=?4
	      AND NOT EXISTS(SELECT 1 FROM json_each(completed_sources) WHERE value=?3)),0)`,
		key.Client, domain, key.Stored, session).Scan(&capture.SourceGeneration, &capture.SessionGeneration)
	return capture, err
}

func CompleteUsageReplay(ctx context.Context, tx *sql.Tx, key sourceid.Key, capture UsageReplayCapture) error {
	return defaultRegistry.CompleteUsageReplay(ctx, tx, key, capture)
}

// CompleteUsageReplay is CompleteReplay for the usage domain.
func (r *Registry) CompleteUsageReplay(ctx context.Context, tx *sql.Tx, key sourceid.Key, capture UsageReplayCapture) error {
	return r.CompleteReplay(ctx, tx, key, capture, DomainUsage)
}

func CompleteReplay(ctx context.Context, tx *sql.Tx, key sourceid.Key, capture ReplayCapture, domain Domain) error {
	return defaultRegistry.CompleteReplay(ctx, tx, key, capture, domain)
}

// CompleteReplay clears only the captured generation. A session request
// remains pending until all its known dependencies in the domain have
// completed, and as long as none is known. It must be called on the registry
// that scheduled the replay, which resolves those dependencies.
func (r *Registry) CompleteReplay(ctx context.Context, tx *sql.Tx, key sourceid.Key, capture ReplayCapture, domain Domain) error {
	return r.completeReplay(ctx, tx, key, capture, domain, nil)
}

// CompleteUsageReplayWithMembers records completion with the group writer's
// explicit dependencies in the same transaction as the published source.
func CompleteUsageReplayWithMembers(ctx context.Context, tx *sql.Tx, key sourceid.Key, capture UsageReplayCapture, members []sourceid.Key) error {
	return defaultRegistry.completeReplay(ctx, tx, key, capture, DomainUsage, members)
}

func (r *Registry) completeReplay(ctx context.Context, tx *sql.Tx, key sourceid.Key, capture ReplayCapture, domain Domain, members []sourceid.Key) error {
	target, known := replayStoreFor(domain)
	if !known {
		return ErrReplayDomainUnsupported
	}
	if capture.SourceGeneration != 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+target.table+`
		  WHERE client=? AND domain=? AND target_kind='source' AND target_key=? AND generation=?`,
			key.Client, domain, key.Stored, capture.SourceGeneration); err != nil {
			return err
		}
	}
	if capture.SessionGeneration == 0 {
		return nil
	}
	row := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM `+target.table+`
	  WHERE client=? AND domain=? AND target_kind='source' AND target_key=?)`, key.Client, domain, key.Stored)
	var newer bool
	if err := row.Scan(&newer); err != nil || newer {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE `+target.table+` SET completed_sources=json_insert(completed_sources,'$[#]',?1)
	  WHERE client=?2 AND domain=?3 AND target_kind='session' AND target_key=?4 AND generation=?5
	    AND NOT EXISTS(SELECT 1 FROM json_each(completed_sources) WHERE value=?1)`,
		key.Stored, key.Client, domain, capture.Session, capture.SessionGeneration)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed == 0 {
		return err
	}
	deps, err := r.ReplayCompletionDependencies(ctx, tx, key, capture, domain, members)
	if err != nil || !deps.Complete || len(deps.Members) == 0 {
		return err
	}
	var completedJSON string
	if err := tx.QueryRowContext(ctx, "SELECT completed_sources FROM "+target.table+" WHERE generation=?", capture.SessionGeneration).Scan(&completedJSON); err != nil {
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
	_, err = tx.ExecContext(ctx, `DELETE FROM `+target.table+` WHERE generation=?`, capture.SessionGeneration)
	if err == nil && domain == DomainUsage {
		err = clearUsageReplayMembers(ctx, tx, capture.SessionGeneration)
	}
	return err
}
