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

// logicalRecordPages undoes core migration 45.
const logicalRecordPages = `
DROP TABLE opencode_record_state;
DROP TABLE opencode_session_state;
ALTER TABLE logical_container_registrations DROP COLUMN history_sweep_id;
ALTER TABLE logical_container_registrations DROP COLUMN history_source_object;
ALTER TABLE logical_container_registrations DROP COLUMN history_observed_at;
DROP TRIGGER serving_revision_usage_request_facts_UPDATE;
CREATE TRIGGER serving_revision_usage_request_facts_UPDATE AFTER UPDATE ON usage_request_facts BEGIN UPDATE serving_generation SET revision=revision+1 WHERE singleton=1; END;
DROP TRIGGER derived_snapshot_generation_usage_request_facts_update;
CREATE TRIGGER derived_snapshot_generation_usage_request_facts_update AFTER UPDATE ON usage_request_facts BEGIN
 UPDATE derived_snapshot_generation SET revision=revision+1,dirty=1 WHERE singleton=1 AND dirty=0;
 UPDATE usage_derived_partitions SET revision=revision+1,dirty=1 WHERE dirty=0
AND (client,model,day) IN (SELECT client,model,substr(event_at,1,10) FROM usage_events WHERE event_key=NEW.event_key); END;
`

// CoreSchema45 undoes core migration 46. Drop the interval constraint
// before the expected update time it references.
const CoreSchema45 = `
DROP TABLE quota_display_state;
ALTER TABLE quota_envelopes_v2 DROP COLUMN rejected_through_seq;
ALTER TABLE quota_windows_v2 DROP COLUMN effective_interval_seconds;
ALTER TABLE quota_windows_v2 DROP COLUMN expected_update_at;
ALTER TABLE quota_windows_v2 DROP COLUMN presentation_evidence;
UPDATE schema_metadata SET version=45;
`

// CoreSchema44 undoes core migrations 45 and 46.
const CoreSchema44 = CoreSchema45 + logicalRecordPages + `
UPDATE schema_metadata SET version=44;
`

// CoreSchema43 undoes core migrations 44 to 46.
const CoreSchema43 = CoreSchema44 + `
DROP TABLE usage_claude_requests;
DROP TABLE usage_claude_request_sources;
UPDATE schema_metadata SET version=43;
`

// CoreSchema42 undoes core migrations 43 to 46.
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
