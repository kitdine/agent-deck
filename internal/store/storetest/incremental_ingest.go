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

// logicalRecordPages undoes core migration 45; its reserved predecessor 44
// changed nothing.
const logicalRecordPages = `
DROP TABLE opencode_record_state;
DROP TABLE opencode_session_state;
ALTER TABLE logical_container_registrations DROP COLUMN history_sweep_id;
ALTER TABLE logical_container_registrations DROP COLUMN history_source_object;
ALTER TABLE logical_container_registrations DROP COLUMN history_observed_at;
`

// CoreSchema43 undoes core migrations 44 and 45.
const CoreSchema43 = logicalRecordPages + `
UPDATE schema_metadata SET version=43;
`

// CoreSchema42 undoes core migrations 43 to 45.
const CoreSchema42 = logicalRecordPages + coverageStorageV1 + `
DROP TABLE logical_container_registrations;
DROP TABLE logical_container_lineages;
UPDATE schema_metadata SET version=42;
`

// SessionStorage1 undoes the coverage storage upgrade of a session index.
const SessionStorage1 = coverageStorageV1 + `
DROP TABLE session_logical_cursors;
DROP TABLE session_replay_pending;
`
