package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/kitdine/agent-deck/internal/sourceid"
)

var sourceRowIdentityStatements = []string{
	`ALTER TABLE usage_source_files ADD COLUMN client TEXT`,
	`ALTER TABLE usage_source_files ADD COLUMN source_kind TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE usage_source_files ADD COLUMN format_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE usage_source_files ADD COLUMN adapter_cursor TEXT NOT NULL DEFAULT ''`,
	`CREATE TABLE usage_correction_evidence (
		client TEXT NOT NULL,
		kind TEXT NOT NULL CHECK(kind IN ('alias','detached','pending')),
		evidence_key TEXT NOT NULL,
		evidence_version INTEGER NOT NULL DEFAULT 1 CHECK(evidence_version > 0),
		thread_id TEXT NOT NULL,
		range_start INTEGER NOT NULL,
		range_end INTEGER NOT NULL CHECK(range_end > range_start),
		source_path TEXT NOT NULL,
		candidate_key TEXT NOT NULL DEFAULT '',
		canonical_key TEXT NOT NULL DEFAULT '',
		record_family TEXT NOT NULL,
		candidate_json TEXT NOT NULL DEFAULT '{}',
		old_keys TEXT NOT NULL DEFAULT '[]',
		source_evidence TEXT NOT NULL DEFAULT '',
		read_generation TEXT NOT NULL DEFAULT '',
		proof_revision INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY(client,kind,evidence_key)
	)`,
	`CREATE TABLE usage_replay_pending (
		generation INTEGER PRIMARY KEY AUTOINCREMENT,
		client TEXT NOT NULL,
		domain TEXT NOT NULL CHECK(domain='usage'),
		target_kind TEXT NOT NULL CHECK(target_kind IN ('source','session')),
		target_key TEXT NOT NULL,
		reasons TEXT NOT NULL,
		evidence_digest TEXT NOT NULL,
		completed_sources TEXT NOT NULL DEFAULT '[]',
		UNIQUE(client,domain,target_kind,target_key)
	)`,
}

// backfillSourceRowIdentity uses only committed database evidence. In
// particular, a transcript without events waits for a verified discovery.
func backfillSourceRowIdentity(ctx context.Context, tx *sql.Tx) error {
	restoreCoverage, err := PreserveSourceCoverage(ctx, tx)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT s.path,s.identity,
		(SELECT json_group_array(client) FROM (SELECT DISTINCT e.client FROM usage_events e WHERE e.source_path=s.path))
		FROM usage_source_files s`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var keys []sourceid.Key
	for rows.Next() {
		var path, identity, clientsJSON string
		if err := rows.Scan(&path, &identity, &clientsJSON); err != nil {
			return err
		}
		var clients []sourceid.Client
		if err := json.Unmarshal([]byte(clientsJSON), &clients); err != nil {
			return err
		}
		if key, ok := sourceid.ParseStored(path, sourceid.RowIdentity{Identity: identity, EventClients: clients}); ok {
			keys = append(keys, key)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	update, err := tx.PrepareContext(ctx, `UPDATE usage_source_files SET client=?,source_kind=? WHERE path=?`)
	if err != nil {
		return err
	}
	defer update.Close()
	for _, key := range keys {
		if _, err := update.ExecContext(ctx, key.Client, key.Kind, key.Stored); err != nil {
			return err
		}
	}
	if err := installServingRevisionTriggers(ctx, tx, []string{"usage_correction_evidence"}); err != nil {
		return err
	}
	return restoreCoverage()
}

// FillUsageSourceIdentity labels a reused checkpoint without changing its
// revision, format or cursor. Contradictory facts leave the row unresolved.
// The caller has verified that this discovery still owns the checkpoint.
func FillUsageSourceIdentity(ctx context.Context, tx *sql.Tx, key sourceid.Key) error {
	if key == (sourceid.Key{}) {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE usage_source_files SET client=?,source_kind=?
		WHERE path=? AND (NULLIF(client,'') IS NULL OR client=?)
		  AND (source_kind='' OR source_kind=?)
		  AND (NULLIF(client,'') IS NULL OR source_kind='')
		  AND (identity NOT GLOB 'agy:*' OR ?='antigravity')
		  AND NOT EXISTS (SELECT 1 FROM usage_events AS e WHERE e.source_path=usage_source_files.path AND e.client<>?)`,
		key.Client, key.Kind, key.Stored, key.Client, key.Kind, key.Client, key.Client)
	return err
}
