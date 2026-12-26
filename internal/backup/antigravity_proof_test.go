package backup

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/store/storetest"
)

// These are byte markers, not evidence that a scan can publish or borrow a proof.
const (
	currentProof = "nonportable-proof-in-use"
	deletedProof = "nonportable-proof-in-free-pages"
)

type proofSource struct {
	service  Service
	sessions *store.Store
}

// physicalTempDir is t.TempDir without symlinked ancestors, such as macOS
// /var. A proof lease accepts only the physical state root that production
// callers pass.
func physicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func newProofSource(t *testing.T) proofSource {
	t.Helper()
	root := t.TempDir()
	core, err := store.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { core.Close() })
	index, err := store.OpenSessions(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { index.Close() })
	execAll(t, core.DB, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash,turn_id) VALUES('log','inode',93,91,'prefix','turn');
		INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
		VALUES('fact','antigravity','s','e','2026-10-29T10:00:00Z','fixture',42,'log',0)`)
	execAll(t, index.DB, `INSERT INTO session_sources(source_path,identity,size,cursor,prefix_hash,modified_at,priority,parser_version,scanned_at,parser_context)
		VALUES('log','inode',93,91,'prefix',1,1,1,'now','parser');
		INSERT INTO session_metadata(source_path,client,session_id,parser_version,first_at,last_at) VALUES('log','antigravity','s',1,'first','last');
		INSERT INTO session_documents(source_path,client,session_id,event_at,kind,text) VALUES('log','antigravity','s','first','user','portable text')`)
	for table, db := range map[string]*store.Store{"usage_source_files": core, "session_sources": index} {
		db.DB.SetMaxOpenConns(1)
		execAll(t, db.DB, "PRAGMA secure_delete=OFF")
		for _, proof := range [][]byte{bytes.Repeat([]byte(deletedProof), 1024), []byte(currentProof)} {
			if _, err := db.DB.Exec("UPDATE "+table+" SET antigravity_proof=?", proof); err != nil {
				t.Fatal(err)
			}
		}
		execAll(t, db.DB, `INSERT INTO inventory_runs VALUES('inventory',1,'now',1,'complete');
			INSERT INTO domain_coverage_heads VALUES(1,'inventory');
			INSERT INTO source_domain_checkpoints(inventory_id,source_path,identity,captured_end,committed_end,state) VALUES('inventory','log','inode',91,91,'complete')`,
			"PRAGMA wal_checkpoint(TRUNCATE)")
		if scalar[int](t, db.DB, "PRAGMA freelist_count") == 0 {
			t.Fatalf("%s has no free pages", table)
		}
		name := coreName
		if db == index {
			name = sessionsName
		}
		data := proofFile(t, filepath.Join(root, name))
		for _, marker := range []string{currentProof, deletedProof} {
			if !bytes.Contains(data, []byte(marker)) {
				t.Fatalf("%s missing fixture marker %s", name, marker)
			}
		}
	}
	return proofSource{Service{Core: core, StateRoot: root, Vault: testBackupVault(t, "source")}, index}
}

func proofFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (s proofSource) entries(t *testing.T, sessions bool) map[string][]byte {
	t.Helper()
	entries := map[string][]byte{credentialsName: []byte("[]")}
	for _, name := range []string{coreName, sessionsName} {
		if name == sessionsName && !sessions {
			continue
		}
		entries[name] = proofFile(t, filepath.Join(s.service.StateRoot, name))
	}
	return entries
}

// sessionClaim is the session version that belongs to a core schema.
func sessionClaim(coreSchema int) int {
	if coreSchema >= store.IncrementalIngestSchemaVersion {
		return store.ServingStorageVersion
	}
	return 1
}

// Build an independently authenticated archive directly from dirty databases.
// Passing Create's scrubbed output to Restore would not exercise its cleanup.
func proofArchive(t *testing.T, entries map[string][]byte, version int) string {
	t.Helper()
	manifest := Manifest{SchemaVersion: ManifestSchemaVersion, DatabaseSchemas: map[string]int{coreName: version}, Included: sortedKeys(entries)}
	if entries[sessionsName] != nil {
		manifest.DatabaseSchemas[sessionsName] = sessionClaim(version)
	}
	for _, name := range manifest.Included {
		data := entries[name]
		manifest.Entries = append(manifest.Entries, Entry{Name: name, Size: int64(len(data)), SHA256: sha256Hex(data)})
	}
	data, err := EncodeManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	entries[manifestName] = data
	archive := filepath.Join(t.TempDir(), "external.adb")
	if err := writeEncrypted(archive, "passphrase", entries, fixtureNow); err != nil {
		t.Fatal(err)
	}
	return archive
}

func assertProofFiles(t *testing.T, root string, sessions bool) {
	t.Helper()
	for _, name := range []string{coreName, sessionsName} {
		path := filepath.Join(root, name)
		if name == sessionsName && !sessions {
			if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("unexpected session file: %v", err)
			}
			continue
		}
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			data, err := os.ReadFile(path + suffix)
			if suffix != "" && errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, marker := range []string{currentProof, deletedProof} {
				if bytes.Contains(data, []byte(marker)) {
					t.Errorf("%s%s retained %s", name, suffix, marker)
				}
			}
		}
	}
}

func (s proofSource) checkSnapshot(t *testing.T, root string, withIndex, restored bool, version int) {
	t.Helper()
	assertProofFiles(t, root, withIndex)
	core, err := store.OpenReadOnly(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	if restored {
		version = store.CurrentSchemaVersion
	}
	if got, err := core.SchemaVersion(t.Context()); err != nil || got != version {
		t.Fatalf("core version %d, want %d: %v", got, version, err)
	}
	check := func(db, source *store.Store, table, generation, parserColumn, initial string) {
		t.Helper()
		if scalar[int](t, db.DB, "PRAGMA freelist_count") != 0 {
			t.Errorf("%s has free pages", table)
		}
		want := initial
		if !restored {
			want = scalar[string](t, source.DB, "SELECT "+parserColumn+" FROM "+table)
		}
		row := "SELECT count(*) FROM " + table + " WHERE " + db.AntigravityProofProjection() +
			" IS NULL AND identity='inode' AND cursor=91 AND size=93 AND prefix_hash='prefix' AND " + parserColumn + "=?"
		if scalar[int](t, db.DB, row, want) != 1 {
			t.Errorf("%s lost the checkpoint or retained a proof", table)
		}
		if scalar[int](t, db.DB, `SELECT count(*) FROM inventory_runs JOIN source_domain_checkpoints USING(inventory_id)
			WHERE inventory_runs.state='complete' AND source_path='log' AND committed_end=91`) != 1 {
			t.Errorf("%s lost source coverage", table)
		}
		epoch := "SELECT epoch FROM " + generation + " WHERE singleton=1"
		changed := scalar[int64](t, db.DB, epoch) != scalar[int64](t, source.DB, epoch)
		if changed != restored {
			t.Errorf("%s epoch change, restored=%t", table, restored)
		}
	}
	check(core, s.service.Core, "usage_source_files", "derived_snapshot_generation", "turn_id", "turn")
	if scalar[int](t, core.DB, `SELECT input_tokens FROM usage_events WHERE event_key='fact'`) != 42 {
		t.Fatal("usage fact changed")
	}
	if !withIndex {
		return
	}
	index, err := store.OpenSessionsReadOnly(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	check(index, s.sessions, "session_sources", "session_index_generation", "parser_context", "parser")
	if scalar[string](t, index.DB, `SELECT text FROM session_documents WHERE session_id='s'`) != "portable text" {
		t.Fatal("session document changed")
	}
}

func TestAntigravityProofPortable(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		withIndex, oldCore, oldIndex bool
	}{
		{"both", true, false, false},
		{"core_only", false, false, false},
		{"old_both", true, true, true},
		{"old_core", true, true, false},
		{"old_index", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := newProofSource(t)
			version := store.CurrentSchemaVersion
			// Synthesize the previous layouts. Only the core schema number changes.
			if tc.oldCore {
				version = store.AntigravitySchemaVersion
				removeSourceRowIdentityFixture(t, source.service.Core.DB)
				execAll(t, source.service.Core.DB, `ALTER TABLE usage_source_files DROP COLUMN antigravity_proof;
					UPDATE schema_metadata SET version=40`, "PRAGMA wal_checkpoint(TRUNCATE)")
				execAll(t, source.sessions.DB, storetest.SessionStorage1, "PRAGMA wal_checkpoint(TRUNCATE)")
			}
			if tc.oldIndex {
				execAll(t, source.sessions.DB, `ALTER TABLE session_sources DROP COLUMN antigravity_proof`, "PRAGMA wal_checkpoint(TRUNCATE)")
			}
			before := source.entries(t, tc.withIndex)
			// Keep the external restore fixture independent of the live WAL.
			// Both snapshots must include facts committed only to that WAL.
			wals := make(map[string][]byte)
			if tc.name == "both" {
				for name, db := range map[string]*store.Store{coreName: source.service.Core, sessionsName: source.sessions} {
					statement := "UPDATE usage_source_files SET antigravity_proof=?,turn_id='wal-turn'"
					if name == sessionsName {
						statement = "UPDATE session_sources SET antigravity_proof=?,parser_context='wal-parser'"
					}
					if _, err := db.DB.Exec(statement, []byte(currentProof+"-wal")); err != nil {
						t.Fatal(err)
					}
					execAll(t, db.DB, "UPDATE inventory_runs SET state='complete'")
					wals[name] = proofFile(t, filepath.Join(source.service.StateRoot, name+"-wal"))
					if !bytes.Contains(wals[name], []byte(currentProof+"-wal")) {
						t.Fatalf("missing %s WAL proof", name)
					}
				}
			}
			archive := filepath.Join(t.TempDir(), "portable.adb")
			if _, err := source.service.Create(t.Context(), archive, "passphrase", tc.withIndex); err != nil {
				t.Fatal(err)
			}
			manifest, entries, err := readEncrypted(archive, "passphrase")
			if err != nil {
				t.Fatal(err)
			}
			if manifest.DatabaseSchemas[coreName] != version || (tc.withIndex && manifest.DatabaseSchemas[sessionsName] != sessionClaim(version)) {
				t.Fatal(manifest.DatabaseSchemas)
			}
			root := t.TempDir()
			for _, name := range []string{coreName, sessionsName} {
				if data, ok := entries[name]; ok {
					if err := os.WriteFile(filepath.Join(root, name), data, 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			source.checkSnapshot(t, root, tc.withIndex, false, version)
			target := restoreInto(t, proofArchive(t, before, version))
			source.checkSnapshot(t, target, tc.withIndex, true, version)
			for _, name := range []string{coreName, sessionsName} {
				if before[name] == nil {
					continue
				}
				path := filepath.Join(source.service.StateRoot, name)
				if !bytes.Equal(before[name], proofFile(t, path)) {
					t.Errorf("changed live %s", name)
				}
				wal, err := os.ReadFile(path + "-wal")
				if err != nil && !errors.Is(err, fs.ErrNotExist) {
					t.Fatal(err)
				}
				if !bytes.Equal(wals[name], wal) {
					t.Errorf("wrote live %s WAL", name)
				}
			}
		})
	}
}

func TestAntigravityProofPortableRejectsInvalidSnapshots(t *testing.T) {
	const corrupt = "PRAGMA ignore_check_constraints=ON; UPDATE inventory_runs SET source_count=-1; PRAGMA ignore_check_constraints=OFF"
	for _, tc := range []struct {
		name                string
		version             int
		coreSQL, sessionSQL string
	}{
		{"manifest_mismatch", 40, "", ""},
		{"premature_column", 40, "UPDATE schema_metadata SET version=40", ""},
		{"missing_column", store.CurrentSchemaVersion, "ALTER TABLE usage_source_files DROP COLUMN antigravity_proof", ""},
		{"bad_session_column", store.CurrentSchemaVersion, "", "ALTER TABLE session_sources DROP COLUMN antigravity_proof; ALTER TABLE session_sources ADD COLUMN antigravity_proof TEXT"},
		{"corrupt_core", store.CurrentSchemaVersion, corrupt, ""},
		{"corrupt_sessions", store.CurrentSchemaVersion, "", corrupt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newProofSource(t)
			for db, mutation := range map[*store.Store]string{s.service.Core: tc.coreSQL, s.sessions: tc.sessionSQL} {
				if mutation == "" {
					continue
				}
				execAll(t, db.DB, mutation, "PRAGMA wal_checkpoint(TRUNCATE)")
				if mutation == corrupt && scalar[string](t, db.DB, "PRAGMA integrity_check") == "ok" {
					t.Fatal("fixture did not violate an integrity constraint")
				}
			}
			archive := proofArchive(t, s.entries(t, true), tc.version)
			target := filepath.Join(t.TempDir(), "target")
			if _, err := Restore(t.Context(), archive, target, "passphrase", syntheticMachineIdentity("fake")); !errors.Is(err, ErrInvalidArchive) {
				t.Fatalf("restore error = %v, want invalid archive", err)
			}
			if _, err := os.Stat(target); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("invalid archive touched target: %v", err)
			}
		})
	}
}

func TestAntigravityProofPortableInterruptedCleanup(t *testing.T) {
	t.Run("cancel_after_snapshot", func(t *testing.T) {
		s := newProofSource(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		s.service.AfterCoreSnapshot = cancel
		dest := filepath.Join(t.TempDir(), "canceled.adb")
		if _, err := s.service.Create(ctx, dest, "passphrase", true); err == nil || ctx.Err() == nil {
			t.Fatalf("canceled backup = %v", err)
		}
		if _, err := os.Stat(dest); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("canceled export left archive: %v", err)
		}
	})
	for _, tc := range []struct{ table, action string }{
		{"usage_source_files", "ABORT,'interrupted'"},
		{"session_sources", "IGNORE"},
	} {
		t.Run(tc.table, func(t *testing.T) {
			s := newProofSource(t)
			db := s.service.Core.DB
			if tc.table == "session_sources" {
				db = s.sessions.DB
			}
			execAll(t, db, "CREATE TRIGGER stop_cleanup BEFORE UPDATE OF antigravity_proof ON "+tc.table+" BEGIN SELECT RAISE("+tc.action+"); END", "PRAGMA wal_checkpoint(TRUNCATE)")
			before := s.entries(t, true)
			dest := filepath.Join(t.TempDir(), "interrupted.adb")
			if _, err := s.service.Create(t.Context(), dest, "passphrase", true); err == nil {
				t.Fatal("cleanup failure accepted on export")
			}
			if _, err := os.Stat(dest); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("export left archive: %v", err)
			}
			archive := proofArchive(t, before, store.CurrentSchemaVersion)
			target := filepath.Join(t.TempDir(), "target")
			if _, err := Restore(t.Context(), archive, target, "passphrase", syntheticMachineIdentity("fake")); !errors.Is(err, ErrInvalidArchive) {
				t.Fatalf("restore error = %v", err)
			}
			if _, err := os.Stat(target); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("interruption touched target: %v", err)
			}
			if proof := scalar[[]byte](t, db, "SELECT antigravity_proof FROM "+tc.table); string(proof) != currentProof {
				t.Fatal("changed source on failure")
			}
		})
	}
}
