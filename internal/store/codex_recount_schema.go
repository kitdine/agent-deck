package store

import (
	"context"
	"database/sql"
)

// codexRecountStatements add the durable state of the Codex recount.
//
// codex_recount_seats registers only responses that need more than their
// ledger row: ones a parent projection was ever seen for, ones an observation
// stands for, and held ones. codex_recount_threads is the work list. Its
// due_ms is NULL only when the thread has nothing left to decide.
var codexRecountStatements = []string{
	`CREATE TABLE codex_recount_seats (
		digest TEXT NOT NULL PRIMARY KEY CHECK(digest<>''),
		thread TEXT NOT NULL DEFAULT '',
		input_tokens INTEGER NOT NULL,
		output_tokens INTEGER NOT NULL,
		projected INTEGER NOT NULL DEFAULT 0 CHECK(projected IN (0,1)),
		counted_by TEXT NOT NULL DEFAULT '',
		held INTEGER NOT NULL DEFAULT 0 CHECK(held IN (0,1)),
		CHECK(projected=1 OR held=1 OR counted_by<>''),
		CHECK(held=0 OR counted_by='')
	) WITHOUT ROWID`,
	`CREATE INDEX codex_recount_seats_counts ON codex_recount_seats(input_tokens,output_tokens)`,
	`CREATE INDEX codex_recount_seats_thread ON codex_recount_seats(thread)`,
	`CREATE UNIQUE INDEX codex_recount_seats_counted_by ON codex_recount_seats(counted_by) WHERE counted_by<>''`,
	`CREATE TABLE codex_recount_threads (
		thread TEXT NOT NULL PRIMARY KEY CHECK(thread<>''),
		wanted INTEGER NOT NULL DEFAULT 0,
		done INTEGER NOT NULL DEFAULT 0,
		voted INTEGER NOT NULL DEFAULT 0,
		more INTEGER NOT NULL DEFAULT 0 CHECK(more IN (0,1)),
		due_ms INTEGER,
		tries INTEGER NOT NULL DEFAULT 0 CHECK(tries BETWEEN 0 AND 4),
		wait_inventory INTEGER NOT NULL DEFAULT 0 CHECK(wait_inventory IN (0,1)),
		wait_bucket INTEGER NOT NULL DEFAULT 0 CHECK(wait_bucket IN (0,1)),
		wait_votes INTEGER NOT NULL DEFAULT 0 CHECK(wait_votes IN (0,1)),
		hold TEXT NOT NULL DEFAULT '{}' CHECK(json_valid(hold)),
		detail_differences INTEGER NOT NULL DEFAULT 0
	) WITHOUT ROWID`,
	`CREATE INDEX codex_recount_threads_due ON codex_recount_threads(due_ms,thread)`,
	`CREATE TABLE codex_recount_shortfalls (
		scope TEXT NOT NULL,
		input_tokens INTEGER NOT NULL,
		output_tokens INTEGER NOT NULL,
		shortfall INTEGER NOT NULL CHECK(shortfall>0),
		PRIMARY KEY(scope,input_tokens,output_tokens)
	) WITHOUT ROWID`,
	`CREATE TABLE codex_recount_suspects (
		observation_key TEXT NOT NULL PRIMARY KEY,
		thread TEXT NOT NULL,
		version TEXT NOT NULL,
		observed_at TEXT NOT NULL,
		recorded_at TEXT
	) WITHOUT ROWID`,
	`CREATE INDEX codex_recount_suspects_thread ON codex_recount_suspects(thread)`,
	`CREATE TABLE codex_recount_stops (
		scope TEXT NOT NULL PRIMARY KEY CHECK(scope<>''),
		reason TEXT NOT NULL,
		rule INTEGER NOT NULL,
		stopped_at TEXT NOT NULL,
		evidence TEXT NOT NULL CHECK(json_valid(evidence))
	) WITHOUT ROWID`,
	`CREATE TABLE codex_recount_state (
		singleton INTEGER PRIMARY KEY CHECK(singleton=1),
		rule INTEGER NOT NULL,
		seeded INTEGER NOT NULL DEFAULT 0 CHECK(seeded IN (0,1)),
		seed_cursor INTEGER NOT NULL DEFAULT 0,
		seed_bound INTEGER,
		added INTEGER NOT NULL DEFAULT 0
	)`,
	`INSERT INTO codex_recount_state(singleton,rule) VALUES(1,1)`,
	// Only metered rows can count, a small share of a table that also keeps
	// every reception without usage. A query has to say so to use an index.
	`CREATE INDEX telemetry_observations_execution ON telemetry_observations(lower(thread_id),state) WHERE metered=1`,
	`CREATE INDEX telemetry_observations_counts ON telemetry_observations(response_id,input_tokens,output_tokens) WHERE metered=1`,
	`INSERT OR IGNORE INTO codex_recount_seats(digest,thread,input_tokens,output_tokens,projected)
		SELECT substr(e.event_key,length('codex:response:')+1,64),
			CASE WHEN json_extract(f.facts_json,'$.codex_rollout.scope')='execution' THEN lower(e.session_id) ELSE '' END,
			e.input_tokens,e.output_tokens,1
		FROM usage_events e JOIN usage_request_facts f ON f.event_key=e.event_key
		WHERE e.event_key GLOB 'codex:response:*' AND e.event_key GLOB '*:guardian:*'
			AND json_extract(f.facts_json,'$.codex_rollout.measured')=1 AND e.input_tokens+e.output_tokens>0`,
}

func initializeCodexRecount(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range codexRecountStatements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE codex_recount_state SET seeded=1
		WHERE NOT EXISTS(SELECT 1 FROM telemetry_observations WHERE state='jsonl_owned')`); err != nil {
		return err
	}
	return enqueuePendingCodexThreads(ctx, tx)
}

// codexRecountPending selects the uncounted local observations that the
// recount decides and that no order exists for merely because of their state.
const codexRecountPending = `o.state='pending' AND o.source='receiver' AND o.metered=1 AND +o.response_id='' AND length(o.thread_id)=36
	AND o.input_tokens+o.output_tokens>0`

// enqueuePendingCodexThreads gives every thread that already has a pending
// observation its work order, due at once.
func enqueuePendingCodexThreads(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO codex_recount_threads(thread,wanted,due_ms)
		SELECT DISTINCT lower(o.thread_id),1,0 FROM telemetry_observations o WHERE `+codexRecountPending+`
		ON CONFLICT(thread) DO UPDATE SET wanted=wanted+1,tries=0,due_ms=0`)
	return err
}

// codexRecountReadySQL is false for a database that states the recount schema
// without all of it.
const codexRecountReadySQL = `SELECT (SELECT count(*)=6 FROM sqlite_master WHERE type='table' AND name IN
	  ('codex_recount_seats','codex_recount_threads','codex_recount_shortfalls','codex_recount_suspects','codex_recount_stops','codex_recount_state'))
	AND (SELECT count(*)=2 FROM sqlite_master WHERE type='index' AND name IN ('codex_recount_seats_counted_by','telemetry_observations_execution'))`
