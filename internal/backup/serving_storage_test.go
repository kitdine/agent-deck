package backup

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/store/storetest"
)

const (
	pairCoverage = `SELECT (SELECT group_concat(inventory_id||source_path||identity||captured_end||'-'||committed_end||state) FROM source_domain_checkpoints)||(SELECT inventory_id FROM domain_coverage_heads)`
	flushWAL     = "PRAGMA wal_checkpoint(TRUNCATE)"
)

func pairArchive(t *testing.T, entries map[string][]byte, core, sessions int) string {
	t.Helper()
	manifest := Manifest{SchemaVersion: ManifestSchemaVersion, DatabaseSchemas: map[string]int{coreName: core}, Included: sortedKeys(entries)}
	if entries[sessionsName] != nil {
		manifest.DatabaseSchemas[sessionsName] = sessions
	}
	for _, name := range manifest.Included {
		manifest.Entries = append(manifest.Entries, Entry{Name: name, Size: int64(len(entries[name])), SHA256: sha256Hex(entries[name])})
	}
	data, err := EncodeManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	sealed := map[string][]byte{manifestName: data}
	for name, entry := range entries {
		sealed[name] = entry
	}
	archive := filepath.Join(t.TempDir(), "pair.adb")
	if err := writeEncrypted(archive, "passphrase", sealed, fixtureNow); err != nil {
		t.Fatal(err)
	}
	return archive
}

// dropServingStorage leaves an index as releases before coverage wrote it.
func dropServingStorage(t *testing.T, db *sql.DB) {
	t.Helper()
	triggers := scalar[string](t, db, `SELECT group_concat('DROP TRIGGER "'||name||'"',';') FROM sqlite_master WHERE type='trigger' AND (sql LIKE '%serving_generation%' OR sql LIKE '%inventory_runs%' OR sql LIKE '%source_domain_checkpoints%')`)
	execAll(t, db, triggers, `DROP TABLE source_domain_checkpoints; DROP TABLE domain_coverage_heads; DROP TABLE inventory_runs; DROP TABLE serving_generation`, flushWAL)
}

func openRaw(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestBackupStatesActualStorageAndRestoresUpgradedPair(t *testing.T) {
	for _, tc := range []struct {
		name, core, sessions string
		schema, claim        int
	}{
		{"current", "", "", store.CurrentSchemaVersion, 2},
		{"before quota retention", storetest.CoreSchema45, "", 45, 2},
		{"before logical pages", storetest.CoreSchema44, "", 44, 2},
		{"before the Claude request index", storetest.CoreSchema43, "", 43, 2},
		{"previous", storetest.CoreSchema42, storetest.SessionStorage1, 42, 1},
		{"index before coverage", storetest.CoreSchema42, storetest.SessionStorage1, 42, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := newProofSource(t)
			execAll(t, source.service.Core.DB, tc.core, flushWAL)
			execAll(t, source.sessions.DB, tc.sessions, flushWAL)
			if tc.name == "index before coverage" {
				dropServingStorage(t, source.sessions.DB)
			}
			coverage := scalar[string](t, source.service.Core.DB, pairCoverage)
			before := source.entries(t, true)
			archive := filepath.Join(t.TempDir(), "portable.adb")
			manifest, err := source.service.Create(t.Context(), archive, "passphrase", true)
			if err != nil {
				t.Fatal(err)
			}
			if manifest.DatabaseSchemas[coreName] != tc.schema || manifest.DatabaseSchemas[sessionsName] != tc.claim {
				t.Fatalf("manifest states %v, want core %d and sessions %d", manifest.DatabaseSchemas, tc.schema, tc.claim)
			}
			// An export never upgrades: neither the source nor its copies.
			if after := source.entries(t, true); !bytes.Equal(after[coreName], before[coreName]) || !bytes.Equal(after[sessionsName], before[sessionsName]) {
				t.Fatal("the export changed the source databases")
			}
			_, entries, err := readEncrypted(archive, "passphrase")
			if err != nil {
				t.Fatal(err)
			}
			exported := filepath.Join(t.TempDir(), "core")
			if err := os.WriteFile(exported, entries[coreName], 0600); err != nil {
				t.Fatal(err)
			}
			if version := scalar[int](t, openRaw(t, exported), `SELECT version FROM schema_metadata`); version != tc.schema {
				t.Fatalf("archived core schema %d, want %d", version, tc.schema)
			}

			target := restoreInto(t, archive)
			core, sessions := openRaw(t, filepath.Join(target, coreName)), openRaw(t, filepath.Join(target, sessionsName))
			if got := [3]int{scalar[int](t, core, `SELECT version FROM schema_metadata`), scalar[int](t, core, `SELECT schema_version FROM serving_generation`),
				scalar[int](t, sessions, `SELECT schema_version FROM serving_generation`)}; got != [3]int{store.CurrentSchemaVersion, 2, 2} {
				t.Fatalf("restored versions %v, want %d/2/2", got, store.CurrentSchemaVersion)
			}
			if scalar[int](t, core, `SELECT sum(input_tokens) FROM usage_events`) != 42 || scalar[string](t, core, pairCoverage) != coverage ||
				scalar[string](t, sessions, `SELECT text FROM session_documents`) != "portable text" {
				t.Fatal("the restore changed counted usage, coverage history or the index")
			}
			if tc.name != "index before coverage" && scalar[string](t, sessions, pairCoverage) != coverage {
				t.Fatal("the restore changed the session coverage history")
			}
			// The same read without the startup budget, which a loaded run can miss.
			if generation, err := store.VerifyServingGeneration(t.Context(), target); err != nil || generation.CoreSchema != store.CurrentSchemaVersion || generation.SessionSchema != 2 {
				t.Fatalf("restored generation %+v, %v", generation, err)
			}
		})
	}
}

func TestBackupRefusesHalfUpgradedPair(t *testing.T) {
	for name, half := range map[string]struct{ core, sessions string }{
		"sessions behind":       {"", storetest.SessionStorage1},
		"index before coverage": {"", storetest.SessionStorage1},
		"core behind":           {storetest.CoreSchema42, ""},
	} {
		t.Run(name, func(t *testing.T) {
			source := newProofSource(t)
			execAll(t, source.service.Core.DB, half.core, flushWAL)
			execAll(t, source.sessions.DB, half.sessions, flushWAL)
			if name == "index before coverage" {
				dropServingStorage(t, source.sessions.DB)
			}
			archive := filepath.Join(t.TempDir(), "half.adb")
			if _, err := source.service.Create(t.Context(), archive, "passphrase", true); !errors.Is(err, ErrInvalidArchive) || !errors.Is(err, store.ErrMigrationRequired) {
				t.Fatalf("export of a half upgraded pair: %v", err)
			}
			if _, err := os.Stat(archive); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("refused export left a file: %v", err)
			}
			// Without the index there is no pair to mismatch, and none appears.
			manifest, err := source.service.Create(t.Context(), archive, "passphrase", false)
			if err != nil {
				t.Fatal(err)
			}
			if _, stated := manifest.DatabaseSchemas[sessionsName]; stated || contains(manifest.Included, sessionsName) {
				t.Fatalf("core only archive mentions sessions: %+v", manifest)
			}
			target := restoreInto(t, archive)
			if _, err := os.Stat(filepath.Join(target, sessionsName)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("core only restore created an index: %v", err)
			}
			index, err := store.OpenSessions(t.Context(), target)
			if err != nil {
				t.Fatal(err)
			}
			defer index.Close()
			if version, err := index.StorageVersion(t.Context()); err != nil || version != 2 {
				t.Fatalf("first index after the restore: %d, %v", version, err)
			}
		})
	}
}

func TestRestoreRejectsMismatchedStorageClaims(t *testing.T) {
	current := newProofSource(t).entries(t, true)
	previousSource := newProofSource(t)
	execAll(t, previousSource.service.Core.DB, storetest.CoreSchema42, flushWAL)
	execAll(t, previousSource.sessions.DB, storetest.SessionStorage1, flushWAL)
	previous := previousSource.entries(t, true)
	changed := func(core, sessions string) map[string][]byte {
		source := newProofSource(t)
		if core != "" {
			execAll(t, source.service.Core.DB, core, flushWAL)
		}
		if sessions != "" {
			execAll(t, source.sessions.DB, sessions, flushWAL)
		}
		return source.entries(t, true)
	}
	pair := func(core, sessions map[string][]byte) map[string][]byte {
		return map[string][]byte{credentialsName: []byte("[]"), coreName: core[coreName], sessionsName: sessions[sessionsName]}
	}
	for _, tc := range []struct {
		name           string
		entries        map[string][]byte
		core, sessions int
		cause          error
	}{
		{"current stated as previous", current, store.CurrentSchemaVersion, 1, nil},
		{"previous stated as current", previous, 42, 2, nil},
		{"unknown statement", current, store.CurrentSchemaVersion, 3, nil},
		{"no statement", current, store.CurrentSchemaVersion, 0, nil},
		{"upgraded core only", pair(current, previous), store.CurrentSchemaVersion, 1, store.ErrMigrationRequired},
		{"upgraded core only, denied", pair(current, previous), store.CurrentSchemaVersion, 2, store.ErrMigrationRequired},
		{"upgraded sessions only", pair(previous, current), 42, 2, store.ErrMigrationRequired},
		{"upgraded sessions only, denied", pair(previous, current), 42, 1, store.ErrMigrationRequired},
		{"newer sessions", changed("", `UPDATE serving_generation SET schema_version=3`), store.CurrentSchemaVersion, 3, store.ErrSchemaAhead},
		{"damaged sessions", changed("", `DROP TABLE inventory_containers`), store.CurrentSchemaVersion, 2, store.ErrUnknownSchema},
		{"sessions without cursors", changed("", `DROP TABLE session_logical_cursors`), store.CurrentSchemaVersion, 2, store.ErrUnknownSchema},
		{"core storage contradicts its schema", changed(`UPDATE serving_generation SET schema_version=1`, ""), store.CurrentSchemaVersion, 2, nil},
		{"old core schema on new storage", changed(`UPDATE schema_metadata SET version=42`, ""), 42, 2, store.ErrUnknownSchema},
	} {
		t.Run(tc.name, func(t *testing.T) {
			archive := pairArchive(t, tc.entries, tc.core, tc.sessions)
			staging := t.TempDir()
			t.Setenv("TMPDIR", staging)
			for _, existing := range []bool{false, true} {
				target := filepath.Join(filepath.Dir(archive), "target")
				if existing {
					if err := errors.Join(os.Mkdir(target, 0o755), os.Chmod(target, 0o755)); err != nil {
						t.Fatal(err)
					}
				}
				_, err := Restore(t.Context(), archive, target, "passphrase", syntheticMachineIdentity("target"))
				if !errors.Is(err, ErrInvalidArchive) || tc.cause != nil && !errors.Is(err, tc.cause) {
					t.Fatalf("restore error %v, want invalid archive because of %v", err, tc.cause)
				}
				assertRestoreTargetUnchanged(t, target, existing)
			}
			if left, err := os.ReadDir(staging); err != nil || len(left) != 0 {
				t.Fatalf("staging was not removed: %v, %v", left, err)
			}
		})
	}
}

func TestRestoreFailuresKeepTheTargetAndRemoveStaging(t *testing.T) {
	source := newProofSource(t)
	execAll(t, source.service.Core.DB, storetest.CoreSchema42, flushWAL)
	execAll(t, source.sessions.DB, storetest.SessionStorage1, flushWAL)
	occupied := filepath.Join(t.TempDir(), "occupied")
	if err := os.Mkdir(occupied, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(occupied, "mine"), []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	good := pairArchive(t, source.entries(t, true), 42, 1)
	if _, err := Restore(t.Context(), good, occupied, "passphrase", syntheticMachineIdentity("target")); !errors.Is(err, ErrTargetNotEmpty) {
		t.Fatalf("restore into an occupied target: %v", err)
	}
	if entries, err := os.ReadDir(occupied); err != nil || len(entries) != 1 || string(proofFile(t, filepath.Join(occupied, "mine"))) != "mine" {
		t.Fatalf("the occupied target changed: %v, %v", entries, err)
	}
	// The upgrade of the second staged database fails.
	execAll(t, source.sessions.DB, `CREATE TRIGGER stop BEFORE UPDATE OF schema_version ON serving_generation BEGIN SELECT RAISE(ABORT,'stop'); END`, flushWAL)
	bad := pairArchive(t, source.entries(t, true), 42, 1)
	staging := t.TempDir()
	t.Setenv("TMPDIR", staging)
	// An occupied target is refused before anything is staged.
	if _, err := Restore(t.Context(), bad, occupied, "passphrase", syntheticMachineIdentity("target")); !errors.Is(err, ErrTargetNotEmpty) {
		t.Fatalf("the archive was staged for an occupied target: %v", err)
	}
	target := filepath.Join(filepath.Dir(bad), "target")
	if _, err := Restore(t.Context(), bad, target, "passphrase", syntheticMachineIdentity("target")); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("failed staged upgrade: %v", err)
	}
	assertRestoreTargetUnchanged(t, target, false)
	if left, err := os.ReadDir(staging); err != nil || len(left) != 0 {
		t.Fatalf("staging was not removed: %v, %v", left, err)
	}
}

// readContainerCoverage repeats a read that only missed its budget, which a
// loaded run can do. Every other result is final.
func readContainerCoverage(t *testing.T, root string, container ingest.Container) (store.ContainerCoverage, error) {
	t.Helper()
	for end := time.Now().Add(time.Minute); ; {
		got, err := store.ReadContainerCoverage(t.Context(), root, container)
		if !errors.Is(err, context.DeadlineExceeded) || time.Now().After(end) {
			return got, err
		}
	}
}

func TestBackupKeepsLineagesWithoutLocalProofs(t *testing.T) {
	const marker = "source-machine-object-proof"
	source := newProofSource(t)
	core := source.service.Core.DB
	execAll(t, core, `INSERT INTO logical_container_lineages VALUES('opencode','known','opencode','done','`+marker+`','adapter-proof');
		INSERT INTO logical_container_registrations(client,container_slot,version,inventory_id,epoch,lineage,generation,object_proof,adapter_proof,availability,availability_revision,
			coverage_version,coverage_inventory_id,coverage_epoch,coverage_lineage,coverage_generation,coverage_members,coverage_digest,observed_at)
		SELECT 'opencode','opencode',4,'done',epoch,'known','g','`+marker+`','adapter-proof','available',1,4,'done',epoch,'known','g',1,'digest','2026-12-23T01:00:00Z' FROM derived_snapshot_generation`)
	cursor := `INSERT INTO session_logical_cursors VALUES(?,'opencode','db-session','opencode-v1',1,?,'g','state')`
	for _, lineage := range []string{"known", "later"} {
		if _, err := source.sessions.DB.Exec(cursor, "opencode:db-session:"+lineage+":s", lineage); err != nil {
			t.Fatal(err)
		}
	}
	container := ingest.Container{Client: sourceid.OpenCode, Slot: "opencode"}
	if got, err := readContainerCoverage(t, source.service.StateRoot, container); err != nil || got.State != store.ContainerCovered {
		t.Fatalf("source container: %+v, %v", got, err)
	}
	archive := filepath.Join(t.TempDir(), "containers.adb")
	if _, err := source.service.Create(t.Context(), archive, "passphrase", true); err != nil {
		t.Fatal(err)
	}
	_, entries, err := readEncrypted(archive, "passphrase")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(entries[coreName], []byte(marker)) || !bytes.Contains(entries[coreName], []byte("adapter-proof")) {
		t.Fatal("the archive carries a local proof or lost the adapter's evidence")
	}
	if scalar[int](t, core, `SELECT count(*) FROM logical_container_registrations WHERE CAST(object_proof AS TEXT)=? AND availability='available'`, marker) != 1 {
		t.Fatal("the export changed the source registration")
	}
	// Restore scrubs on its own: this archive still has the source's proofs.
	execAll(t, core, flushWAL)
	execAll(t, source.sessions.DB, flushWAL)
	for name, path := range map[string]string{"exported": archive, "unscrubbed": pairArchive(t, source.entries(t, true), store.CurrentSchemaVersion, 2)} {
		t.Run(name, func(t *testing.T) {
			target := restoreInto(t, path)
			if bytes.Contains(proofFile(t, filepath.Join(target, coreName)), []byte(marker)) {
				t.Fatal("restored a proof of another machine")
			}
			restored := openRaw(t, filepath.Join(target, coreName))
			if scalar[int](t, restored, `SELECT count(*) FROM logical_container_lineages WHERE lineage='known' AND length(object_proof)=0 AND CAST(adapter_proof AS TEXT)='adapter-proof'`) != 1 ||
				scalar[int](t, restored, `SELECT count(*) FROM logical_container_registrations WHERE version=4 AND lineage='known' AND length(object_proof)=0 AND availability='unproven' AND observed_at='2026-12-23T01:00:00Z'`) != 1 {
				t.Fatal("the restore lost the lineage history")
			}
			if got, err := readContainerCoverage(t, target, container); err != nil || got.State != store.ContainerUnconfirmed {
				t.Fatalf("restored container: %+v, %v", got, err)
			}
			if keys := scalar[string](t, openRaw(t, filepath.Join(target, sessionsName)), `SELECT group_concat(lineage) FROM session_logical_cursors`); keys != "known" {
				t.Fatalf("restored cursors of lineages %q, want only the archived one", keys)
			}
		})
	}
	execAll(t, core, `DELETE FROM logical_container_lineages`, flushWAL)
	invalid := pairArchive(t, source.entries(t, true), store.CurrentSchemaVersion, 2)
	target := filepath.Join(filepath.Dir(invalid), "target")
	if _, err := Restore(t.Context(), invalid, target, "passphrase", syntheticMachineIdentity("target")); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("a registration without its lineage was restored: %v", err)
	}
	assertRestoreTargetUnchanged(t, target, false)
}
