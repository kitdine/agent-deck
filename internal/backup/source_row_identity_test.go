package backup

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/store"
)

func TestBackupRestoreUsageEvidenceKeepsFactsAndScrubsLocalGeneration(t *testing.T) {
	source := newProofSource(t)
	execAll(t, source.service.Core.DB, `INSERT INTO usage_correction_evidence(
	  client,kind,evidence_key,thread_id,range_start,range_end,source_path,canonical_key,record_family,
	  old_keys,read_generation) VALUES
	  ('antigravity','alias','old','s',0,1,'log','fact','step','[]',''),
	  ('antigravity','detached','fact','s',0,1,'log','','step','[]',''),
	  ('antigravity','pending','p','s',0,1,'log','','step','["old"]','local-capture')`)
	path := filepath.Join(t.TempDir(), "evidence.adb")
	if _, err := source.service.Create(t.Context(), path, "passphrase", false); err != nil {
		t.Fatal(err)
	}
	manifest, entries, err := readEncrypted(path, "passphrase")
	if err != nil {
		t.Fatal(err)
	}
	if manifest.DatabaseSchemas[coreName] != store.CurrentSchemaVersion {
		t.Fatalf("archive schema: %+v", manifest)
	}
	assertPortable := func(core *store.Store) {
		t.Helper()
		defer core.Close()
		if sum := scalar[int](t, core.DB, `SELECT sum(input_tokens) FROM usage_events`); sum != 42 {
			t.Fatalf("portable input: %d", sum)
		}
		if count := scalar[int](t, core.DB, `SELECT count(*) FROM usage_correction_evidence
		  WHERE kind='alias' AND canonical_key='fact' OR kind='detached' AND evidence_key='fact'
		  OR kind='pending' AND old_keys='["old"]' AND read_generation='' AND evidence_version>1`); count != 3 {
			t.Fatalf("portable mapping and evidence count: %d", count)
		}
	}
	assertPortable(openCoreBytes(t, entries[coreName]))
	execAll(t, source.service.Core.DB, "PRAGMA wal_checkpoint(TRUNCATE)")
	restored := restoreInto(t, proofArchive(t, source.entries(t, false), store.CurrentSchemaVersion))
	core, err := store.OpenReadOnly(t.Context(), restored)
	if err != nil {
		t.Fatal(err)
	}
	assertPortable(core)
	if count := scalar[int](t, source.service.Core.DB, `SELECT count(*) FROM usage_correction_evidence WHERE read_generation='local-capture'`); count != 1 {
		t.Fatal("export changed the source evidence")
	}
}

func TestBackupRejectsCrossClientUsageEvidence(t *testing.T) {
	source := newProofSource(t)
	execAll(t, source.service.Core.DB, `INSERT INTO usage_correction_evidence(
	  client,kind,evidence_key,thread_id,range_start,range_end,source_path,canonical_key,record_family)
	  VALUES('claude','alias','old','s',0,1,'log','fact','step')`)
	path := filepath.Join(t.TempDir(), "evidence.adb")
	if _, err := source.service.Create(t.Context(), path, "passphrase", false); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("cross-client mapping export: %v", err)
	}
}

func TestBackupRestoreUpgradesSchema41SourceIdentity(t *testing.T) {
	source := newProofSource(t)
	db := source.service.Core.DB
	removeSourceRowIdentityFixture(t, db)
	execAll(t, db, `UPDATE schema_metadata SET version=41;
		UPDATE usage_source_files SET path='/fixture/positive',identity='agy:observed' WHERE path='log';
		UPDATE usage_events SET source_path='/fixture/positive' WHERE event_key='fact';
		INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash)
		  VALUES('/fixture/.claude/projects/empty.jsonl','local-file',0,0,'')`, "PRAGMA wal_checkpoint(TRUNCATE)")
	root := restoreInto(t, proofArchive(t, source.entries(t, false), 41))
	restored, err := store.OpenReadOnly(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if v, err := restored.SchemaVersion(t.Context()); err != nil || v != store.CurrentSchemaVersion {
		t.Fatalf("schema=%d: %v", v, err)
	}
	if n := scalar[int](t, restored.DB, `SELECT count(*) FROM usage_source_files
	  WHERE (path='/fixture/positive' AND client='antigravity' AND source_kind='conversation')
	     OR (path='/fixture/.claude/projects/empty.jsonl' AND client IS NULL AND source_kind='')`); n != 2 {
		t.Fatalf("restored %d labelled or conservative checkpoints, want 2", n)
	}
	if n := scalar[int](t, restored.DB, `SELECT coalesce(sum(input_tokens),0) FROM usage_events`); n != 42 {
		t.Fatalf("restored %d tokens, want 42", n)
	}
	if n := scalar[int](t, restored.DB, `SELECT count(*) FROM usage_correction_evidence`); n != 0 {
		t.Fatalf("invented %d mappings during migration", n)
	}
}

func TestBackupRestoreRejectsInvalidSourceRowEvidence(t *testing.T) {
	const evidence = `INSERT INTO usage_correction_evidence(
	  client,kind,evidence_key,thread_id,range_start,range_end,source_path,record_family,canonical_key,old_keys)
	  VALUES`
	const replay = `INSERT INTO usage_replay_pending(client,domain,target_kind,target_key,reasons,evidence_digest,completed_sources) VALUES`
	for _, tc := range []struct {
		name, statement string
	}{
		{"alias_self", evidence + `('antigravity','alias','fact','s',0,1,'log','step','fact','[]')`},
		{"alias_empty", evidence + `('antigravity','alias','','s',0,1,'log','step','fact','[]')`},
		{"alias_chain", evidence + `('antigravity','alias','old','s',0,1,'log','step','fact','[]'),
		                            ('antigravity','alias','fact','s',0,1,'log','step','second','[]');
		  INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
		    VALUES('second','antigravity','s','e','2026-12-20T07:00:00Z','fixture',1,'log',1)`},
		{"alias_cross_client", evidence + `('claude','alias','old','s',0,1,'log','step','fact','[]')`},
		{"detached_missing", evidence + `('antigravity','detached','missing','s',0,1,'log','step','','[]')`},
		{"pending_dangling", evidence + `('antigravity','pending','pending','s',0,1,'log','step','','["missing"]')`},
		{"pending_non_array", evidence + `('antigravity','pending','pending','s',0,1,'log','step','','{}')`},
		{"replay_client", replay + `('invalid','usage','source','log','["evidence"]','','[]')`},
		{"replay_reasons", replay + `('codex','usage','source','log','["invalid"]','','[]')`},
		{"replay_completed", replay + `('codex','usage','session','s','["evidence"]','','["", 5]')`},
		{"source_client", `UPDATE usage_source_files SET client='codex',source_kind='transcript' WHERE path='log'`},
		{"source_kind", `UPDATE usage_source_files SET client='antigravity',source_kind='invalid' WHERE path='log'`},
		{"source_native_identity", `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,client,source_kind)
		  VALUES('/fixture/empty','agy:live',0,0,'','codex','transcript')`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := newProofSource(t)
			execAll(t, source.service.Core.DB, tc.statement, "PRAGMA wal_checkpoint(TRUNCATE)")
			path := proofArchive(t, source.entries(t, false), store.CurrentSchemaVersion)
			target := filepath.Join(t.TempDir(), "target")
			if _, err := Restore(t.Context(), path, target, "passphrase", syntheticMachineIdentity("target")); !errors.Is(err, ErrInvalidArchive) {
				t.Fatalf("restored malformed portable usage evidence: %v", err)
			}
			if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("invalid archive changed its target: %v", err)
			}
		})
	}
}
