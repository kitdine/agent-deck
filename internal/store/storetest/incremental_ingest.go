// Package storetest holds statements that turn a current test database back
// into an older released layout.
package storetest

const coverageStorageV1 = `
ALTER TABLE source_domain_checkpoints RENAME TO source_domain_checkpoints_v2;
CREATE TABLE source_domain_checkpoints (inventory_id TEXT NOT NULL REFERENCES inventory_runs(inventory_id), source_path TEXT NOT NULL, identity TEXT NOT NULL, captured_end INTEGER NOT NULL CHECK(captured_end>=0), committed_end INTEGER NOT NULL DEFAULT 0 CHECK(committed_end>=0), state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','complete','failed')), PRIMARY KEY(inventory_id,source_path));
INSERT INTO source_domain_checkpoints SELECT inventory_id,source_path,identity,captured_end,committed_end,state FROM source_domain_checkpoints_v2;
DROP TABLE source_domain_checkpoints_v2;
DROP TABLE inventory_containers;
UPDATE serving_generation SET schema_version=1;
`

// CoreSchema44 undoes the Codex recount migration.
const CoreSchema44 = `
DROP TABLE codex_recount_seats;
DROP TABLE codex_recount_threads;
DROP TABLE codex_recount_shortfalls;
DROP TABLE codex_recount_suspects;
DROP TABLE codex_recount_stops;
DROP TABLE codex_recount_state;
DROP INDEX telemetry_observations_execution;
DROP INDEX telemetry_observations_counts;
UPDATE schema_metadata SET version=44;
`

// CoreSchema43 undoes core migration 44 as well.
const CoreSchema43 = CoreSchema44 + `
DROP TABLE usage_claude_requests;
DROP TABLE usage_claude_request_sources;
UPDATE schema_metadata SET version=43;
`

// CoreSchema42 also undoes core migration 43.
const CoreSchema42 = CoreSchema43 + coverageStorageV1 + `
DROP TABLE logical_container_registrations;
DROP TABLE logical_container_lineages;
UPDATE schema_metadata SET version=42;
`

// SessionStorage1 undoes the coverage storage upgrade of a session index.
const SessionStorage1 = coverageStorageV1 + `
DROP TABLE session_logical_cursors;
DROP TABLE session_replay_pending;
`
