package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kitdine/agent-deck/internal/hookrefusal"
	"github.com/kitdine/agent-deck/internal/platform"
	"modernc.org/sqlite"
)

func TestDriverFoundation(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "state")
	s, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if _, err := s.Exec(ctx, "CREATE VIRTUAL TABLE session_search USING fts5(text)"); err != nil {
		t.Fatalf("FTS5 unavailable: %v", err)
	}
	if _, err := s.Exec(ctx, "INSERT INTO session_search(text) VALUES ('approved visible response')"); err != nil {
		t.Fatal(err)
	}
	var matches int
	if err := s.DB.QueryRowContext(ctx, "SELECT count(*) FROM session_search WHERE session_search MATCH 'visible'").Scan(&matches); err != nil {
		t.Fatal(err)
	}
	if matches != 1 {
		t.Fatalf("FTS5 matches = %d, want 1", matches)
	}

	var journalMode string
	if err := s.DB.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatal(err)
	}
	if journalMode != "wal" {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}

	destination := filepath.Join(root, "snapshot.sqlite3")
	if err := s.Backup(ctx, destination); err != nil {
		t.Fatalf("online backup: %v", err)
	}
	backupDB, err := sql.Open("sqlite", destination)
	if err != nil {
		t.Fatal(err)
	}
	defer backupDB.Close()
	if err := backupDB.QueryRowContext(ctx, "SELECT count(*) FROM session_search WHERE session_search MATCH 'response'").Scan(&matches); err != nil {
		t.Fatalf("backup contents: %v", err)
	}
	if matches != 1 {
		t.Fatalf("backup FTS5 matches = %d, want 1", matches)
	}

	assertMode(t, root, platform.DirectoryMode)
	for _, path := range []string{filepath.Join(root, "agentdeck.sqlite3"), filepath.Join(root, "agentdeck.sqlite3-wal"), filepath.Join(root, "agentdeck.sqlite3-shm"), destination} {
		assertMode(t, path, platform.FileMode)
	}
}

func TestPreparePrivateSQLiteFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.sqlite3")
	if err := preparePrivateSQLiteFiles(path); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []string{path, path + "-wal", path + "-shm", path + "-journal"} {
		assertMode(t, candidate, platform.FileMode)
	}
}

func TestOpenReadOnlyCompatibleDBSkipsMigrationAndDoesNotCreateWriteSidecars(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(state, platform.DirectoryMode); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(state, "agentdeck.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "agentdeck-v6.sql"))
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, string(fixture)); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(state, "agentdeck.sqlite3")
	if err = os.Chmod(dbPath, 0644); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	originalMode := before.Mode().Perm()

	store, err := OpenReadOnly(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	version, err := store.SchemaVersion(ctx)
	if err != nil || version != 6 {
		t.Fatalf("schema version = %d, %v", version, err)
	}
	var hasToolCalls int
	if err = store.DB.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name='usage_tool_calls'").Scan(&hasToolCalls); err != nil {
		t.Fatal(err)
	}
	if hasToolCalls != 0 {
		t.Fatalf("usage_tool_calls table = %d, want 0 (no migration expected)", hasToolCalls)
	}
	for _, path := range []string{
		filepath.Join(state, "agentdeck.sqlite3-wal"),
		filepath.Join(state, "agentdeck.sqlite3-shm"),
		filepath.Join(state, "agentdeck.sqlite3-journal"),
	} {
		assertNotExist(t, path)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := after.Mode().Perm(); got != originalMode {
		t.Fatalf("%s mode changed: %#o, want %#o", dbPath, got, originalMode)
	}
}

func TestOpenReadOnlyDoesNotCreateMissingDatabase(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(state, platform.DirectoryMode); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenReadOnly(ctx, state); err == nil {
		t.Fatal("OpenReadOnly unexpectedly succeeded")
	}
	for _, path := range []string{
		filepath.Join(state, "agentdeck.sqlite3"),
		filepath.Join(state, "agentdeck.sqlite3-wal"),
		filepath.Join(state, "agentdeck.sqlite3-shm"),
		filepath.Join(state, "agentdeck.sqlite3-journal"),
	} {
		assertNotExist(t, path)
	}
}

func TestOpenSessionsReadOnlyDoesNotCreateMissingDatabase(t *testing.T) {
	root := t.TempDir()
	if _, err := OpenSessionsReadOnly(context.Background(), root); err == nil {
		t.Fatal("OpenSessionsReadOnly unexpectedly succeeded")
	}
	if _, err := os.Stat(filepath.Join(root, "sessions.sqlite3")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("sessions.sqlite3 after read-only open: %v", err)
	}
}

func TestOpenSessionsReadOnlyReadsExistingIndex(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writable, err := OpenSessions(ctx, root)
	if err != nil {
		t.Fatalf("OpenSessions: %v", err)
	}
	defer writable.Close()

	readOnly, err := OpenSessionsReadOnly(ctx, root)
	if err != nil {
		t.Fatalf("OpenSessionsReadOnly: %v", err)
	}
	defer readOnly.Close()
	var sources int
	if err = readOnly.DB.QueryRowContext(ctx, "SELECT count(*) FROM session_sources").Scan(&sources); err != nil {
		t.Fatalf("read live WAL session index: %v", err)
	}
	if _, err = readOnly.DB.ExecContext(ctx, "DELETE FROM session_metadata"); err == nil {
		t.Fatal("read-only session index accepted a write")
	}
}

// A CI-observed "database is locked (5) (SQLITE_BUSY)" failure inside
// `agentdeck doctor --full` traced to OpenReadOnly and OpenSessionsReadOnly
// omitting busy_timeout, unlike every write-path opener (Open,
// openAtExistingRoot, OpenSessions) which already sets it: a concurrent
// detached scanner briefly holding a real cross-process SQLite lock made an
// unretried read fail immediately instead of waiting the same way a write
// would. These assert the pragma is actually in effect, not just present in
// the DSN string.
func TestOpenReadOnlySetsBusyTimeout(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	writable, err := Open(ctx, state)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	writable.Close()

	readOnly, err := OpenReadOnly(ctx, state)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	defer readOnly.Close()
	var timeoutMS int
	if err = readOnly.DB.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeoutMS); err != nil {
		t.Fatalf("PRAGMA busy_timeout: %v", err)
	}
	if timeoutMS != 5000 {
		t.Fatalf("busy_timeout = %d, want 5000 so a concurrent writer's brief lock is retried rather than failing immediately", timeoutMS)
	}
}

func TestOpenSessionsReadOnlySetsBusyTimeout(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writable, err := OpenSessions(ctx, root)
	if err != nil {
		t.Fatalf("OpenSessions: %v", err)
	}
	writable.Close()

	readOnly, err := OpenSessionsReadOnly(ctx, root)
	if err != nil {
		t.Fatalf("OpenSessionsReadOnly: %v", err)
	}
	defer readOnly.Close()
	var timeoutMS int
	if err = readOnly.DB.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeoutMS); err != nil {
		t.Fatalf("PRAGMA busy_timeout: %v", err)
	}
	if timeoutMS != 5000 {
		t.Fatalf("busy_timeout = %d, want 5000 so a concurrent writer's brief lock is retried rather than failing immediately", timeoutMS)
	}
}

func TestOpenReadOnlyRejectsFutureSchema(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(state, platform.DirectoryMode); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(state, "agentdeck.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "CREATE TABLE schema_metadata (singleton INTEGER PRIMARY KEY CHECK(singleton = 1), version INTEGER NOT NULL CHECK(version >= 0)); INSERT INTO schema_metadata(singleton, version) VALUES (1, ?)", CurrentSchemaVersion+1); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = OpenReadOnly(ctx, state)
	assertSchemaAhead(t, err, CurrentSchemaVersion+1)
	for _, path := range []string{
		filepath.Join(state, "agentdeck.sqlite3-wal"),
		filepath.Join(state, "agentdeck.sqlite3-shm"),
		filepath.Join(state, "agentdeck.sqlite3-journal"),
	} {
		assertNotExist(t, path)
	}
}

func assertSchemaAhead(t *testing.T, err error, stored int) {
	t.Helper()
	wrapped := fmt.Errorf("open core store: %w", err)
	if !errors.Is(wrapped, ErrSchemaAhead) {
		t.Fatalf("error = %v, want schema_ahead", err)
	}
	if errors.Is(wrapped, ErrUnknownSchema) {
		t.Fatalf("schema_ahead also matched unknown_schema: %v", err)
	}
	var ahead *SchemaAhead
	if !errors.As(wrapped, &ahead) || ahead.Stored != stored || ahead.Supported != CurrentSchemaVersion {
		t.Fatalf("SchemaAhead = %#v from %v, want stored=%d supported=%d", ahead, err, stored, CurrentSchemaVersion)
	}
	wantMessage := fmt.Sprintf("schema_ahead: database version %d exceeds supported version %d; upgrade AgentDeck to open it", stored, CurrentSchemaVersion)
	if ahead.Error() != wantMessage {
		t.Fatalf("SchemaAhead.Error() = %q, want %q", ahead.Error(), wantMessage)
	}
}

func TestBackupSQLiteFileCopiesWALCommittedDataAndCanReopen(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(state, platform.DirectoryMode); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(state, "source.sqlite3")
	sourceDB, err := sql.Open("sqlite", source+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer sourceDB.Close()
	if _, err = sourceDB.ExecContext(ctx, "CREATE TABLE records(id INTEGER PRIMARY KEY, value TEXT);"); err != nil {
		t.Fatal(err)
	}
	if _, err = sourceDB.ExecContext(ctx, "INSERT INTO records(value) VALUES ('value')"); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(source + "-wal"); err != nil {
		t.Fatalf("WAL file: %v", err)
	}
	if err = BackupSQLiteFile(ctx, source, filepath.Join(state, "snapshot.sqlite3")); err != nil {
		t.Fatal(err)
	}

	snapshot, err := sql.Open("sqlite", filepath.Join(state, "snapshot.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	var count int
	if err = snapshot.QueryRowContext(ctx, "SELECT count(*) FROM records").Scan(&count); err != nil {
		t.Fatalf("snapshot query: %v", err)
	}
	if count != 1 {
		t.Fatalf("snapshot count = %d, want 1", count)
	}
	assertMode(t, filepath.Join(state, "snapshot.sqlite3"), platform.FileMode)
}

func TestBackupSQLiteFileLiteralSourceWithWAL(t *testing.T) {
	ctx := t.Context()
	root := filepath.Join(t.TempDir(), "run%41 ?#")
	if err := os.Mkdir(root, platform.DirectoryMode); err != nil {
		t.Fatal(err)
	}
	// Seed by basename so the driver's DSN parser never sees the reserved characters.
	t.Chdir(root)
	db, err := sql.Open("sqlite", "agentdeck.sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, query := range []string{
		"PRAGMA journal_mode=WAL",
		"CREATE TABLE records(value TEXT)",
		"PRAGMA wal_checkpoint(TRUNCATE)",
		"INSERT INTO records VALUES ('committed')",
	} {
		if _, err := db.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	before := probeSourceFiles(t, root)
	if len(before["agentdeck.sqlite3-wal"]) == 0 {
		t.Fatal("fixture lacks committed WAL")
	}
	t.Chdir(filepath.Dir(root))
	source := filepath.Join(filepath.Base(root), "agentdeck.sqlite3")
	destination := filepath.Join(t.TempDir(), "snapshot.sqlite3")
	if err := BackupSQLiteFile(ctx, source, destination); err != nil {
		t.Fatal(err)
	}
	after := probeSourceFiles(t, root)
	for _, file := range []string{"agentdeck.sqlite3", "agentdeck.sqlite3-wal"} {
		if before[file] != after[file] {
			t.Fatalf("backup changed source %s", file)
		}
	}
	snapshot, err := sql.Open("sqlite", destination)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	var value string
	if err := snapshot.QueryRowContext(ctx, "SELECT value FROM records").Scan(&value); err != nil || value != "committed" {
		t.Fatalf("snapshot value = %q, err = %v", value, err)
	}
}

func TestBackupSQLiteFileDoesNotCreateMissingSource(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"missing.sqlite3", "missing?mode=rwc#literal"} {
		destination := filepath.Join(t.TempDir(), "snapshot.sqlite3")
		if err := BackupSQLiteFile(t.Context(), filepath.Join(root, name), destination); err == nil {
			t.Errorf("backup of missing %q succeeded", name)
		}
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Fatalf("missing source directory contents = %v, err = %v", files, err)
	}
}

func TestIntegrityCheckForHealthyAndCorruptDatabases(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(state, platform.DirectoryMode); err != nil {
		t.Fatal(err)
	}
	store, err := Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := store.Exec(ctx, "CREATE TABLE checks(id INTEGER PRIMARY KEY, value TEXT);"); err != nil {
		t.Fatal(err)
	}
	if result, err := store.IntegrityCheck(ctx); err != nil || result != "ok" {
		t.Fatalf("IntegrityCheck healthy = %q, %v", result, err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(state, "agentdeck.sqlite3")
	raw, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) <= 20 {
		t.Fatal("database file too small to corrupt")
	}
	corruptState := filepath.Join(t.TempDir(), "corrupt")
	if err := os.MkdirAll(corruptState, platform.DirectoryMode); err != nil {
		t.Fatal(err)
	}
	corruptPath := filepath.Join(corruptState, "agentdeck.sqlite3")
	corruptRaw := append([]byte(nil), raw...)
	corruptRaw[20] ^= 0xff
	if err := os.WriteFile(corruptPath, corruptRaw, platform.FileMode); err != nil {
		t.Fatal(err)
	}
	corrupt, openErr := OpenReadOnly(ctx, corruptState)
	if openErr != nil {
		t.Fatalf("OpenReadOnly on corrupted DB: %v", openErr)
	}
	result, checkErr := corrupt.IntegrityCheck(ctx)
	if closeErr := corrupt.Close(); closeErr != nil && err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	if checkErr != nil {
		t.Fatalf("IntegrityCheck unexpectedly failed: %v", checkErr)
	}
	if result == "ok" {
		t.Fatalf("IntegrityCheck result on corrupted database = %q", result)
	}
}

func TestAdoptExtensionReturnsMatchingFingerprint(t *testing.T) {
	ctx := context.Background()
	state, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	value := Extension{
		ID:           "codex:skill:user:sample",
		Client:       "codex",
		Kind:         "skill",
		Scope:        "user",
		NativeID:     "sample",
		SourcePath:   "/synthetic/sample",
		Version:      "unknown",
		Enabled:      "unknown",
		Capabilities: []string{"read_only"},
		Diagnostics:  []string{},
		Fingerprint:  "synthetic-fingerprint",
	}
	if err = state.ReplaceExtensions(ctx, []Extension{value}); err != nil {
		t.Fatal(err)
	}
	adopted, err := state.AdoptExtension(ctx, value.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !adopted.Managed || adopted.AdoptedFingerprint != adopted.Fingerprint {
		t.Fatalf("AdoptExtension = %#v", adopted)
	}
}

func TestAdoptExtensionRejectsUnavailableFingerprint(t *testing.T) {
	ctx := context.Background()
	state, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	id := "codex:skill:user:unavailable"
	if err := state.ReplaceExtensions(ctx, []Extension{{
		ID: id, Client: "codex", Kind: "skill", Scope: "user", NativeID: "unavailable",
		Fingerprint: "", Diagnostics: []string{"source_unavailable"},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := state.AdoptExtension(ctx, id); !errors.Is(err, ErrExtensionFingerprintUnavailable) {
		t.Fatalf("adopt without fingerprint = %v, want ErrExtensionFingerprintUnavailable", err)
	}
	stored, err := state.ExtensionByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Managed || stored.AdoptedFingerprint != "" {
		t.Fatalf("unavailable extension became managed: %#v", stored)
	}
}

func TestReplaceExtensionsDoesNotRefreshUnchangedInventory(t *testing.T) {
	ctx := context.Background()
	state, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	value := Extension{ID: "codex:skill:user:sample", Client: "codex", Kind: "skill", Scope: "user", NativeID: "sample", SourcePath: "/synthetic/sample", Version: "unknown", Enabled: "unknown", Capabilities: []string{"read_only"}, Diagnostics: []string{}, Fingerprint: "stable"}
	if err = state.ReplaceExtensions(ctx, []Extension{value}); err != nil {
		t.Fatal(err)
	}
	var before string
	if err = state.DB.QueryRowContext(ctx, "SELECT updated_at FROM extensions WHERE id=?", value.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Millisecond)
	if err = state.ReplaceExtensions(ctx, []Extension{value}); err != nil {
		t.Fatal(err)
	}
	var after string
	if err = state.DB.QueryRowContext(ctx, "SELECT updated_at FROM extensions WHERE id=?", value.ID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("unchanged extension updated_at changed: %q -> %q", before, after)
	}
}

func TestOpenSessionsAddsSourceCursorColumnsToExistingIndex(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(root, platform.DirectoryMode); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sessions.sqlite3")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec("CREATE TABLE session_sources (path TEXT PRIMARY KEY, content_hash TEXT NOT NULL, parser_version INTEGER NOT NULL, scanned_at TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, column := range []string{"identity", "cursor", "modified_at", "partial_line"} {
		var count int
		if err := s.DB.QueryRowContext(ctx, "SELECT count(*) FROM pragma_table_info('session_sources') WHERE name = ?", column).Scan(&count); err != nil || count != 1 {
			t.Fatalf("column %q count=%d err=%v", column, count, err)
		}
	}
}

func TestOpenSessionsRebuildsDocumentsWithoutEventAt(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(root, platform.DirectoryMode); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sessions.sqlite3")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`CREATE VIRTUAL TABLE session_documents USING fts5(source_path UNINDEXED, client UNINDEXED, session_id UNINDEXED, kind UNINDEXED, text)`); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := OpenSessions(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var columns int
	if err := s.DB.QueryRowContext(ctx, "SELECT count(*) FROM pragma_table_info('session_documents') WHERE name='event_at'").Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if columns != 1 {
		t.Fatalf("event_at columns = %d, want 1", columns)
	}
}

func TestMigrationsRejectUnknownNewerSchema(t *testing.T) {
	const nextSchema = CurrentSchemaVersion + 1
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "state.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "CREATE TABLE schema_metadata (version INTEGER NOT NULL); INSERT INTO schema_metadata VALUES (?)", nextSchema); err != nil {
		t.Fatal(err)
	}
	err = migrate(ctx, db, migrations)
	assertSchemaAhead(t, err, nextSchema)
}

func seedPreassemblyQuotaState(t *testing.T, tableSQL string) string {
	t.Helper()
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(state, platform.DirectoryMode); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(state, "agentdeck.sqlite3")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	legacyMigrations := make([]migration, 0, 26)
	for _, item := range migrations {
		if item.version <= 26 {
			legacyMigrations = append(legacyMigrations, item)
		}
	}
	if err = migrate(ctx, db, legacyMigrations); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, tableSQL); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	return state
}

func TestMigrationsAdoptExactPreassemblyQuotaAlertTable(t *testing.T) {
	ctx := context.Background()
	state := seedPreassemblyQuotaState(t, `CREATE TABLE quota_alert_notices (
		client TEXT NOT NULL,
		window_key TEXT NOT NULL,
		kind TEXT NOT NULL,
		threshold REAL NOT NULL DEFAULT 0,
		instance_unix INTEGER NOT NULL,
		notified_at TEXT NOT NULL,
		PRIMARY KEY (client, window_key, kind, threshold, instance_unix)
	); INSERT INTO quota_alert_notices(client,window_key,kind,threshold,instance_unix,notified_at)
	VALUES ('codex','five-hour','threshold',80,123,'2026-09-28T00:00:00Z')`)

	migrated, err := Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	if version, versionErr := migrated.SchemaVersion(ctx); versionErr != nil || version != CurrentSchemaVersion {
		t.Fatalf("schema version = %d, %v, want %d", version, versionErr, CurrentSchemaVersion)
	}
	var notices int
	if err = migrated.DB.QueryRowContext(ctx, `SELECT count(*) FROM quota_alert_notices_v2 WHERE client='codex' AND window_key='five-hour' AND kind='threshold' AND threshold=80 AND instance_unix=123`).Scan(&notices); err != nil || notices != 1 {
		t.Fatalf("preserved notices = %d, %v, want 1", notices, err)
	}
	var failureObservedAtColumns int
	if err = migrated.DB.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_info('quota_envelopes_v2') WHERE name='failure_observed_at'`).Scan(&failureObservedAtColumns); err != nil || failureObservedAtColumns != 1 {
		t.Fatalf("failure_observed_at columns = %d, %v, want 1", failureObservedAtColumns, err)
	}
}

func TestMigrationsRejectMismatchedPreassemblyQuotaAlertTable(t *testing.T) {
	tests := []struct {
		name     string
		tableSQL string
	}{
		{name: "missing columns", tableSQL: `CREATE TABLE quota_alert_notices (client TEXT PRIMARY KEY)`},
		{name: "extra check", tableSQL: `CREATE TABLE quota_alert_notices (
			client TEXT NOT NULL,
			window_key TEXT NOT NULL,
			kind TEXT NOT NULL,
			threshold REAL NOT NULL DEFAULT 0,
			instance_unix INTEGER NOT NULL,
			notified_at TEXT NOT NULL,
			PRIMARY KEY (client, window_key, kind, threshold, instance_unix),
			CHECK (client = 'claude')
		)`},
		{name: "extra unique", tableSQL: `CREATE TABLE quota_alert_notices (
			client TEXT NOT NULL,
			window_key TEXT NOT NULL,
			kind TEXT NOT NULL,
			threshold REAL NOT NULL DEFAULT 0,
			instance_unix INTEGER NOT NULL,
			notified_at TEXT NOT NULL,
			PRIMARY KEY (client, window_key, kind, threshold, instance_unix),
			UNIQUE (notified_at)
		)`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			state := seedPreassemblyQuotaState(t, test.tableSQL)
			migrated, err := Open(context.Background(), state)
			if migrated != nil {
				migrated.Close()
			}
			if !errors.Is(err, errIncompatibleQuotaAlertNoticesSchema) {
				t.Fatalf("Open error = %v, want incompatible legacy quota alert schema", err)
			}
		})
	}
}

func TestV10MigrationCanonicalizesUsageEventAndSessionTimes(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(state, platform.DirectoryMode); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(state, "agentdeck.sqlite3")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "agentdeck-v6.sql"))
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, string(fixture)); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,source_path,source_offset) VALUES
('positive','codex','offsets','positive','2026-07-01T01:00:00+08:00','missing','fixture',1),
('negative','codex','offsets','negative','2026-06-30T20:00:00-05:00','missing','fixture',2);
INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES('codex','offsets','2026-06-30T20:00:00-05:00','2026-07-01T01:00:00+08:00')`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	migrated, err := Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	var first, last string
	if err = migrated.DB.QueryRowContext(ctx, `SELECT first_at,last_at FROM usage_sessions WHERE client='codex' AND session_id='offsets'`).Scan(&first, &last); err != nil {
		t.Fatal(err)
	}
	if first != "2026-06-30T17:00:00Z" || last != "2026-07-01T01:00:00Z" {
		t.Fatalf("migrated session range = %q to %q", first, last)
	}
	var canonical int
	if err = migrated.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM usage_events WHERE event_at IN ('2026-06-30T17:00:00Z','2026-07-01T01:00:00Z')`).Scan(&canonical); err != nil || canonical != 2 {
		t.Fatalf("canonical event times = %d, %v", canonical, err)
	}
}

func TestV13MigrationAddsSafeToolActivityStorage(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(state, platform.DirectoryMode); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(state, "agentdeck.sqlite3")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "agentdeck-v6.sql"))
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, string(fixture)); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash) VALUES('fixture','identity',10,10,'hash')`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	migrated, err := Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	var parserVersion int
	var cumulativeJSON string
	if err = migrated.DB.QueryRowContext(ctx, `SELECT parser_version,codex_cumulative_json FROM usage_source_files WHERE path='fixture'`).Scan(&parserVersion, &cumulativeJSON); err != nil {
		t.Fatal(err)
	}
	if parserVersion != 0 || cumulativeJSON != "{}" {
		t.Fatalf("parser version = %d cumulative cursor = %q", parserVersion, cumulativeJSON)
	}
	if _, err = migrated.DB.ExecContext(ctx, `INSERT INTO usage_tool_calls(activity_key,client,session_id,model,tool_name,started_at,status,source_path,source_offset) VALUES('call','codex','session','gpt-5.4','exec_command','2026-07-20T00:00:00Z','started','fixture',1)`); err != nil {
		t.Fatal(err)
	}
	var toolName, status string
	if err = migrated.DB.QueryRowContext(ctx, `SELECT tool_name,status FROM usage_tool_calls WHERE activity_key='call'`).Scan(&toolName, &status); err != nil || toolName != "exec_command" || status != "started" {
		t.Fatalf("tool activity = %q %q, %v", toolName, status, err)
	}
	version, err := migrated.SchemaVersion(ctx)
	if err != nil || version != CurrentSchemaVersion {
		t.Fatalf("schema version = %d, %v", version, err)
	}
}

// The rebuildSessions query in internal/usage groups usage_events by
// (client, session_id) once per affected session per scanned file; without an
// index matching that pair, SQLite falls back to a full table scan that grows
// with the table's size on every scan. This confirms schema v14 adds the
// index and that the planner actually uses it.
func TestV14MigrationAddsUsageEventsClientSessionIndex(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(state, platform.DirectoryMode); err != nil {
		t.Fatal(err)
	}
	migrated, err := Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	version, err := migrated.SchemaVersion(ctx)
	if err != nil || version != CurrentSchemaVersion {
		t.Fatalf("schema version = %d, %v", version, err)
	}
	// Insert enough rows across enough distinct sessions that the planner's
	// choice of index is unambiguous — a two-row table could plausibly still
	// get scanned under some future SQLite cost-estimation heuristic even
	// with the index present, which would make this test fragile without
	// actually losing coverage of the index itself.
	insert := `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,source_path,source_offset) VALUES(?,?,?,?,?,?,?,0)`
	for i := 0; i < 60; i++ {
		session := fmt.Sprintf("session-%02d", i)
		key := fmt.Sprintf("e%02d", i)
		if _, err = migrated.DB.ExecContext(ctx, insert, key, "codex", session, key, "2026-07-22T00:00:00Z", "gpt-5.4", "fixture"); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := migrated.DB.QueryContext(ctx, `EXPLAIN QUERY PLAN SELECT client,session_id,MIN(event_at),MAX(event_at) FROM usage_events WHERE client=? AND session_id=? GROUP BY client,session_id`, "codex", "session-00")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var usesIndex bool
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err = rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(detail, "SCAN usage_events") {
			t.Fatalf("rebuildSessions query plan still scans usage_events: %q", detail)
		}
		if strings.Contains(detail, "usage_events_client_session") {
			usesIndex = true
		}
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !usesIndex {
		t.Fatal("rebuildSessions query plan does not report using usage_events_client_session")
	}
}

// wrapper-schema: an existing pre-v15 database must open with every provider
// reading back with no wrapper and unchanged snapshot behavior, and the new
// provider/official wrapper storage must never create a credential,
// ciphertext row, or the vault key file.
func TestV15MigrationAddsProviderWrapperURLAndSelectionRouteWithoutSideEffects(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(state, platform.DirectoryMode); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(state, "agentdeck.sqlite3")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "agentdeck-v6.sql"))
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, string(fixture)); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}

	migrated, err := Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	if version, err := migrated.SchemaVersion(ctx); err != nil || version != CurrentSchemaVersion {
		t.Fatalf("schema version = %d, %v", version, err)
	}

	providers, err := migrated.ListProviders(ctx)
	if err != nil || len(providers) != 1 || providers[0].Name != "legacy" || providers[0].WrapperURL != "" {
		t.Fatalf("providers = %#v, %v", providers, err)
	}
	// The migration must add via_wrapper without disturbing any other
	// snapshot field already covered by the v6 fixture's completed selection.
	snapshot, err := migrated.CurrentProviderSnapshot(ctx, "codex")
	if err != nil || snapshot.ViaWrapper || snapshot.Name != "legacy" || snapshot.Endpoint != "https://legacy.example" || snapshot.Multiplier != "1.5" || snapshot.Credential != "default" {
		t.Fatalf("pre-existing selection route = %#v, %v", snapshot, err)
	}

	// SetProviderWrapper is pure storage; normalization is a service-layer
	// concern (provider.NormalizeWrapperURL), so the stored value round-trips
	// exactly as given.
	updated, err := migrated.SetProviderWrapper(ctx, "legacy", "https://proxy.example", "")
	if err != nil || updated.WrapperURL != "https://proxy.example" {
		t.Fatalf("SetProviderWrapper = %#v, %v", updated, err)
	}
	reread, err := migrated.ProviderByName(ctx, "legacy")
	if err != nil || reread.WrapperURL != "https://proxy.example" {
		t.Fatalf("reread wrapper = %#v, %v", reread, err)
	}
	cleared, err := migrated.SetProviderWrapper(ctx, "legacy", "", "")
	if err != nil || cleared.WrapperURL != "" {
		t.Fatalf("cleared wrapper = %#v, %v", cleared, err)
	}
	if _, err = migrated.SetProviderWrapper(ctx, "does-not-exist", "https://proxy.example", ""); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("SetProviderWrapper on unknown provider error = %v, want sql.ErrNoRows", err)
	}

	if url, err := migrated.OfficialWrapperURL(ctx); err != nil || url != "" {
		t.Fatalf("official wrapper before set = %q, %v", url, err)
	}
	if err = migrated.SetOfficialWrapperURL(ctx, "https://proxy.example", ""); err != nil {
		t.Fatal(err)
	}
	if url, err := migrated.OfficialWrapperURL(ctx); err != nil || url != "https://proxy.example" {
		t.Fatalf("official wrapper after set = %q, %v", url, err)
	}
	if err = migrated.SetOfficialWrapperURL(ctx, "", ""); err != nil {
		t.Fatal(err)
	}
	if url, err := migrated.OfficialWrapperURL(ctx); err != nil || url != "" {
		t.Fatalf("official wrapper after clear = %q, %v", url, err)
	}

	var credentialCount, secretCount int
	if err = migrated.DB.QueryRowContext(ctx, `SELECT count(*) FROM provider_credentials`).Scan(&credentialCount); err != nil {
		t.Fatal(err)
	}
	if err = migrated.DB.QueryRowContext(ctx, `SELECT count(*) FROM credential_secrets`).Scan(&secretCount); err != nil {
		t.Fatal(err)
	}
	if credentialCount != 1 || secretCount != 0 {
		t.Fatalf("credential rows = %d, secret rows = %d, want unchanged 1 and 0", credentialCount, secretCount)
	}
	if _, err = os.Stat(filepath.Join(state, "credential.key")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("credential.key stat error = %v, want not-exist", err)
	}
}

func TestV19MigrationAddsHookDeliveryObservationLedger(t *testing.T) {
	ctx := context.Background()
	type columnSpec struct {
		columnType   string
		notNull      bool
		hasDefault   bool
		defaultValue string
		primaryKey   bool
	}
	// Mirrors the exact Stream 1 DDL in architecture.md, not just column
	// name/type: notnull, default, and primary-key must all match, or a
	// weakened constraint (e.g. a nullable route_effect) would still pass.
	observationColumns := map[string]columnSpec{
		"id":                   {"INTEGER", false, false, "", true},
		"client":               {"TEXT", true, false, "", false},
		"session_id":           {"TEXT", true, false, "", false},
		"observed_at":          {"TEXT", true, false, "", false},
		"hook_event":           {"TEXT", true, false, "", false},
		"source":               {"TEXT", true, true, "''", false},
		"config_matched":       {"INTEGER", false, false, "", false},
		"observed_provider":    {"TEXT", false, false, "", false},
		"observed_multiplier":  {"TEXT", false, false, "", false},
		"observed_via_wrapper": {"INTEGER", false, false, "", false},
		"prior_state":          {"TEXT", false, false, "", false},
		"conflict_scan":        {"TEXT", false, false, "", false},
		"conflict_sources":     {"TEXT", true, true, "''", false},
		"route_effect":         {"TEXT", true, false, "", false},
		"settings_changed_at":  {"TEXT", true, true, "''", false},
		"delivery_id":          {"TEXT", true, false, "", false},
	}
	type indexSpec struct {
		unique  bool
		columns []string
	}
	observationIndexes := map[string]indexSpec{
		"usage_session_observations_lookup":   {unique: false, columns: []string{"client", "session_id", "observed_at"}},
		"usage_session_observations_delivery": {unique: true, columns: []string{"delivery_id"}},
	}
	assertObservationShape := func(t *testing.T, db *sql.DB) {
		t.Helper()
		rows, err := db.QueryContext(ctx, `SELECT name,type,"notnull",dflt_value,pk FROM pragma_table_info('usage_session_observations')`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		got := map[string]columnSpec{}
		for rows.Next() {
			var name, columnType string
			var notNull, pk int
			var dfltValue sql.NullString
			if err := rows.Scan(&name, &columnType, &notNull, &dfltValue, &pk); err != nil {
				t.Fatal(err)
			}
			got[name] = columnSpec{columnType: columnType, notNull: notNull != 0, hasDefault: dfltValue.Valid, defaultValue: dfltValue.String, primaryKey: pk != 0}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if len(got) != len(observationColumns) {
			t.Fatalf("usage_session_observations columns = %#v, want %#v", got, observationColumns)
		}
		for name, want := range observationColumns {
			if got[name] != want {
				t.Fatalf("usage_session_observations.%s = %#v, want %#v", name, got[name], want)
			}
		}

		indexRows, err := db.QueryContext(ctx, `SELECT name,"unique" FROM pragma_index_list('usage_session_observations')`)
		if err != nil {
			t.Fatal(err)
		}
		defer indexRows.Close()
		foundIndexes := map[string]bool{}
		for indexRows.Next() {
			var name string
			var unique int
			if err := indexRows.Scan(&name, &unique); err != nil {
				t.Fatal(err)
			}
			want, ok := observationIndexes[name]
			if !ok {
				continue
			}
			foundIndexes[name] = true
			if (unique != 0) != want.unique {
				t.Fatalf("index %s unique = %v, want %v", name, unique != 0, want.unique)
			}
			columnRows, err := db.QueryContext(ctx, `SELECT name FROM pragma_index_info(?) ORDER BY seqno`, name)
			if err != nil {
				t.Fatal(err)
			}
			var columns []string
			for columnRows.Next() {
				var column string
				if err := columnRows.Scan(&column); err != nil {
					columnRows.Close()
					t.Fatal(err)
				}
				columns = append(columns, column)
			}
			if err := columnRows.Close(); err != nil {
				t.Fatal(err)
			}
			if len(columns) != len(want.columns) {
				t.Fatalf("index %s columns = %#v, want %#v", name, columns, want.columns)
			}
			for i, column := range want.columns {
				if columns[i] != column {
					t.Fatalf("index %s columns = %#v, want %#v", name, columns, want.columns)
				}
			}
		}
		if err := indexRows.Err(); err != nil {
			t.Fatal(err)
		}
		if len(foundIndexes) != len(observationIndexes) {
			t.Fatalf("usage_session_observations indexes found = %#v, want %#v", foundIndexes, observationIndexes)
		}
	}
	readRow := func(t *testing.T, db *sql.DB, query string, args ...any) map[string]any {
		t.Helper()
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		columns, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		if !rows.Next() {
			t.Fatalf("no row for query %q", query)
		}
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			t.Fatal(err)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		result := map[string]any{}
		for i, column := range columns {
			if raw, ok := values[i].([]byte); ok {
				result[column] = string(raw)
			} else {
				result[column] = values[i]
			}
		}
		return result
	}

	t.Run("fresh database", func(t *testing.T) {
		db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "state.sqlite3"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := migrate(ctx, db, migrations[:19]); err != nil {
			t.Fatal(err)
		}
		if version, err := schemaVersion(ctx, db); err != nil || version != 19 {
			t.Fatalf("schema version = %d, %v, want 19", version, err)
		}
		assertObservationShape(t, db)
	})

	t.Run("upgrade from version 18", func(t *testing.T) {
		db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "state.sqlite3"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := migrate(ctx, db, migrations[:18]); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `
			INSERT INTO providers(id,name,endpoint,credential_ref,multiplier,created_at,updated_at)
			VALUES(1,'official','x','','1','2026-08-04T00:00:00Z','2026-08-04T00:00:00Z');
			INSERT INTO usage_session_routes(client,session_id,observed_at,provider,multiplier,via_wrapper,hook_event,source,quality,semantic_key)
			VALUES('codex','session','2026-08-04T00:00:00Z','official','1',0,'SessionStart','resume','estimated','key-1');
			INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,source_path,source_offset)
			VALUES('event-1','codex','session','evt','2026-08-04T00:00:00Z','fixture','path',0);
		`); err != nil {
			t.Fatal(err)
		}
		beforeRoutes, err := db.QueryContext(ctx, `SELECT id,client,session_id,observed_at,provider,multiplier,via_wrapper,hook_event,source,quality,semantic_key FROM usage_session_routes ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		type routeRow struct {
			id                   int64
			client, sessionID    string
			observedAt           string
			provider, multiplier string
			viaWrapper           int
			hookEvent, source    string
			quality, semanticKey string
		}
		var wantRoutes []routeRow
		for beforeRoutes.Next() {
			var row routeRow
			if err := beforeRoutes.Scan(&row.id, &row.client, &row.sessionID, &row.observedAt, &row.provider, &row.multiplier, &row.viaWrapper, &row.hookEvent, &row.source, &row.quality, &row.semanticKey); err != nil {
				t.Fatal(err)
			}
			wantRoutes = append(wantRoutes, row)
		}
		if err := beforeRoutes.Close(); err != nil {
			t.Fatal(err)
		}
		wantEvent := readRow(t, db, `SELECT * FROM usage_events WHERE event_key='event-1'`)

		if err := migrate(ctx, db, migrations[18:19]); err != nil {
			t.Fatal(err)
		}
		if version, err := schemaVersion(ctx, db); err != nil || version != 19 {
			t.Fatalf("schema version = %d, %v, want 19", version, err)
		}
		assertObservationShape(t, db)

		routeColumns := map[string]string{}
		routeRows, err := db.QueryContext(ctx, `SELECT name,type FROM pragma_table_info('usage_session_routes')`)
		if err != nil {
			t.Fatal(err)
		}
		for routeRows.Next() {
			var name, columnType string
			if err := routeRows.Scan(&name, &columnType); err != nil {
				t.Fatal(err)
			}
			routeColumns[name] = columnType
		}
		if err := routeRows.Close(); err != nil {
			t.Fatal(err)
		}
		wantRouteColumns := map[string]string{"id": "INTEGER", "client": "TEXT", "session_id": "TEXT", "observed_at": "TEXT", "provider": "TEXT", "multiplier": "TEXT", "via_wrapper": "INTEGER", "hook_event": "TEXT", "source": "TEXT", "quality": "TEXT", "semantic_key": "TEXT"}
		if len(routeColumns) != len(wantRouteColumns) {
			t.Fatalf("usage_session_routes columns = %#v, want %#v", routeColumns, wantRouteColumns)
		}
		for name, columnType := range wantRouteColumns {
			if routeColumns[name] != columnType {
				t.Fatalf("usage_session_routes.%s type = %q, want %q", name, routeColumns[name], columnType)
			}
		}

		afterRoutes, err := db.QueryContext(ctx, `SELECT id,client,session_id,observed_at,provider,multiplier,via_wrapper,hook_event,source,quality,semantic_key FROM usage_session_routes ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		var gotRoutes []routeRow
		for afterRoutes.Next() {
			var row routeRow
			if err := afterRoutes.Scan(&row.id, &row.client, &row.sessionID, &row.observedAt, &row.provider, &row.multiplier, &row.viaWrapper, &row.hookEvent, &row.source, &row.quality, &row.semanticKey); err != nil {
				t.Fatal(err)
			}
			gotRoutes = append(gotRoutes, row)
		}
		if err := afterRoutes.Close(); err != nil {
			t.Fatal(err)
		}
		if len(gotRoutes) != len(wantRoutes) || len(gotRoutes) != 1 || gotRoutes[0] != wantRoutes[0] {
			t.Fatalf("usage_session_routes rows = %#v, want %#v", gotRoutes, wantRoutes)
		}

		gotEvent := readRow(t, db, `SELECT * FROM usage_events WHERE event_key='event-1'`)
		if !reflect.DeepEqual(gotEvent, wantEvent) {
			t.Fatalf("usage_events row = %#v, want %#v (byte-identical to the pre-migration row)", gotEvent, wantEvent)
		}

		var observationCount int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM usage_session_observations`).Scan(&observationCount); err != nil {
			t.Fatal(err)
		}
		if observationCount != 0 {
			t.Fatalf("usage_session_observations count = %d, want 0 after a purely additive migration", observationCount)
		}
	})
}

func TestV20AndV21MigrationsAddWorkSignalStorage(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "state.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = migrate(ctx, db, migrations[:19]); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, `
		INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,source_path,source_offset)
		VALUES('event','codex','session','turn','2026-08-27T00:00:00Z','gpt','source',1);
		INSERT INTO usage_tool_calls(activity_key,client,session_id,model,tool_name,started_at,status,source_path,source_offset)
		VALUES('call','codex','session','gpt','apply_patch','2026-08-27T00:00:01Z','started','source',2);
	`); err != nil {
		t.Fatal(err)
	}
	if err = migrate(ctx, db, migrations[19:]); err != nil {
		t.Fatal(err)
	}
	if version, versionErr := schemaVersion(ctx, db); versionErr != nil || version != CurrentSchemaVersion || CurrentSchemaVersion < 20 {
		t.Fatalf("schema version = %d, %v, current=%d", version, versionErr, CurrentSchemaVersion)
	}
	var eventTurn, callTurn sql.NullInt64
	var toolKind string
	var mcpServer sql.NullString
	var commandRead int
	if err = db.QueryRowContext(ctx, `SELECT turn_index FROM usage_events WHERE event_key='event'`).Scan(&eventTurn); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRowContext(ctx, `SELECT turn_index,tool_kind,mcp_server,command_read FROM usage_tool_calls WHERE activity_key='call'`).Scan(&callTurn, &toolKind, &mcpServer, &commandRead); err != nil {
		t.Fatal(err)
	}
	if eventTurn.Valid || callTurn.Valid || toolKind != "other" || mcpServer.Valid || commandRead != 0 {
		t.Fatalf("migrated defaults event_turn=%v call_turn=%v kind=%q mcp=%v command_read=%d", eventTurn, callTurn, toolKind, mcpServer, commandRead)
	}
	if _, err = db.ExecContext(ctx, `INSERT INTO usage_tool_files(activity_key,path_digest,base_name,wrote) VALUES('call','digest','main.go',1); INSERT INTO usage_work_signals(client,session_id,turn_index,started_at,state,message_class,intent_sub,activity_kind,activity_sub,source_path) VALUES('codex','session',1,'2026-08-27T00:00:00Z','classified','build','feature','coding','feature','/tmp/source.jsonl')`); err != nil {
		t.Fatal(err)
	}
	var fileRows, signalRows, digestIndexes int
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM usage_tool_files`).Scan(&fileRows); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM usage_work_signals`).Scan(&signalRows); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM pragma_index_list('usage_tool_files') WHERE name='usage_tool_files_digest'`).Scan(&digestIndexes); err != nil {
		t.Fatal(err)
	}
	if fileRows != 1 || signalRows != 1 || digestIndexes != 1 {
		t.Fatalf("file_rows=%d signal_rows=%d digest_indexes=%d", fileRows, signalRows, digestIndexes)
	}
}

func TestMigrationsRejectExistingDatabaseWithoutMetadata(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "state.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "CREATE TABLE unrecognized (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db, migrations); !errors.Is(err, ErrUnknownSchema) {
		t.Fatalf("migrate error = %v, want unknown schema", err)
	}
}

func TestMigrationFailurePreservesLastUsableSchema(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "state.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "CREATE TABLE schema_metadata (singleton INTEGER PRIMARY KEY CHECK(singleton = 1), version INTEGER NOT NULL); INSERT INTO schema_metadata VALUES (1, 1); CREATE TABLE preserved (id INTEGER PRIMARY KEY, value TEXT NOT NULL); INSERT INTO preserved VALUES (1, 'committed')"); err != nil {
		t.Fatal(err)
	}
	broken := []migration{
		{version: 2, statements: []string{
			"CREATE TABLE committed_v2 (id INTEGER PRIMARY KEY, value TEXT NOT NULL)",
			"INSERT INTO committed_v2 VALUES (1, 'migration-2')",
		}},
		{version: 3, statements: []string{
			"CREATE TABLE should_not_exist (id INTEGER PRIMARY KEY)",
			"CREATE TABLE invalid (",
		}},
	}
	if err := migrate(ctx, db, broken); err == nil {
		t.Fatal("migrate succeeded with broken migration")
	}
	version, err := schemaVersion(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if version != 2 {
		t.Fatalf("schema version = %d, want 2", version)
	}
	for _, table := range []string{"preserved", "committed_v2", "should_not_exist"} {
		var count int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?", table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		want := 0
		if table == "preserved" || table == "committed_v2" {
			want = 1
		}
		if count != want {
			t.Fatalf("table %s count = %d, want %d", table, count, want)
		}
	}
	var value string
	if err := db.QueryRowContext(ctx, "SELECT value FROM preserved WHERE id = 1").Scan(&value); err != nil || value != "committed" {
		t.Fatalf("preserved committed value = %q, %v", value, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT value FROM committed_v2 WHERE id = 1").Scan(&value); err != nil || value != "migration-2" {
		t.Fatalf("committed v2 value = %q, %v", value, err)
	}
}

func TestBootstrapMigrationFailureLeavesNoPartialSchema(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "state.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	broken := []migration{
		{version: 1, statements: []string{"CREATE TABLE first_bootstrap_table (id INTEGER PRIMARY KEY)"}},
		{version: 2, statements: []string{"CREATE TABLE second_bootstrap_table (id INTEGER PRIMARY KEY)", "CREATE TABLE invalid ("}},
	}
	if err := migrate(ctx, db, broken); err == nil {
		t.Fatal("migrate succeeded with broken bootstrap migration")
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type = 'table'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("bootstrap left %d tables, want 0", count)
	}
}

func TestMigrationApplyFailureRollsBackDDLAndPreservesCommittedSchema(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "state.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "CREATE TABLE schema_metadata (singleton INTEGER PRIMARY KEY CHECK(singleton = 1), version INTEGER NOT NULL); INSERT INTO schema_metadata VALUES (1, 1); CREATE TABLE preserved (id INTEGER PRIMARY KEY, value TEXT NOT NULL); INSERT INTO preserved VALUES (1, 'committed')"); err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("apply failed")
	broken := []migration{{
		version:    2,
		statements: []string{"CREATE TABLE apply_rolled_back (id INTEGER PRIMARY KEY)"},
		apply: func(context.Context, *sql.Tx) error {
			return sentinel
		},
	}}
	if err := migrate(ctx, db, broken); !errors.Is(err, sentinel) {
		t.Fatalf("migrate error = %v, want apply sentinel", err)
	}
	version, err := schemaVersion(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if version != 1 {
		t.Fatalf("schema version = %d, want 1", version)
	}
	var tableCount int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'apply_rolled_back'").Scan(&tableCount); err != nil {
		t.Fatal(err)
	}
	if tableCount != 0 {
		t.Fatalf("apply failure left %d apply_rolled_back tables, want 0", tableCount)
	}
	var value string
	if err := db.QueryRowContext(ctx, "SELECT value FROM preserved WHERE id = 1").Scan(&value); err != nil || value != "committed" {
		t.Fatalf("preserved committed value = %q, %v", value, err)
	}
}

func TestSchemaVersionRejectsMultipleRows(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "state.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "CREATE TABLE schema_metadata (version INTEGER NOT NULL); INSERT INTO schema_metadata VALUES (1), (1)"); err != nil {
		t.Fatal(err)
	}
	if _, err := schemaVersion(ctx, db); !errors.Is(err, ErrUnknownSchema) {
		t.Fatalf("schemaVersion error = %v, want unknown schema", err)
	}
}

func TestLockIsExclusiveAndPrivate(t *testing.T) {
	root := t.TempDir()
	first, err := AcquireLock(context.Background(), root, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertMode(t, filepath.Join(root, "state.lock"), platform.FileMode)
	if _, err := AcquireLock(context.Background(), root, 0); !errors.Is(err, ErrStateBusy) {
		t.Fatalf("second lock error = %v, want state_busy", err)
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestAcquireNamedLockReclaimsDeadOwner(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("process liveness is currently supported on macOS")
	}
	command := exec.Command(os.Args[0], "-test.run=^$")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	deadPID := command.Process.Pid
	if err := command.Wait(); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name     string
		lockName string
		acquire  func(context.Context, string, time.Duration) (*Lock, error)
	}{
		{name: "state lock", lockName: "state.lock", acquire: AcquireLock},
		{name: "scan lock", lockName: "scan.lock", acquire: AcquireScanLock},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, test.lockName)
			staleToken := fmt.Sprintf("v1:%d:%s", deadPID, strings.Repeat("a", 32))
			if err := os.WriteFile(path, []byte(staleToken), platform.FileMode); err != nil {
				t.Fatal(err)
			}

			lock, err := test.acquire(context.Background(), root, 0)
			if err != nil {
				t.Fatalf("acquire after owner exit: %v", err)
			}
			defer lock.Release()
			contents, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(contents) == staleToken {
				t.Fatal("dead owner's lock token was not replaced")
			}
			wantPrefix := fmt.Sprintf("v1:%d:", os.Getpid())
			if !strings.HasPrefix(string(contents), wantPrefix) {
				t.Fatalf("lock token = %q, want prefix %q", contents, wantPrefix)
			}
		})
	}
}

func TestAcquireNamedLockKeepsLiveAndUnverifiableOwners(t *testing.T) {
	for _, test := range []struct {
		name          string
		token         string
		alive         bool
		known         bool
		wantPIDChecks int
	}{
		{name: "live owner", token: "v1:4242:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", alive: true, known: true, wantPIDChecks: 1},
		{name: "unknown owner", token: "v1:4242:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", known: false, wantPIDChecks: 1},
		{name: "legacy token", token: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", wantPIDChecks: 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "state.lock")
			if err := os.WriteFile(path, []byte(test.token), platform.FileMode); err != nil {
				t.Fatal(err)
			}
			pidChecks := 0
			_, err := acquireNamedLockWithProcessCheck(context.Background(), root, "state.lock", 0, func(pid int) (bool, bool) {
				pidChecks++
				if pid != 4242 {
					t.Fatalf("checked PID = %d, want 4242", pid)
				}
				return test.alive, test.known
			})
			if !errors.Is(err, ErrStateBusy) {
				t.Fatalf("acquire error = %v, want state_busy", err)
			}
			if pidChecks != test.wantPIDChecks {
				t.Fatalf("PID checks = %d, want %d", pidChecks, test.wantPIDChecks)
			}
			contents, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if string(contents) != test.token {
				t.Fatalf("lock token = %q, want unchanged %q", contents, test.token)
			}
		})
	}
}

func TestAcquireNamedLockDoesNotDeleteReplacementDuringReclaim(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "state.lock")
	staleToken := "v1:4242:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	replacementToken := "v1:4343:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if err := os.WriteFile(path, []byte(staleToken), platform.FileMode); err != nil {
		t.Fatal(err)
	}

	_, err := acquireNamedLockWithProcessCheck(context.Background(), root, "state.lock", 0, func(pid int) (bool, bool) {
		if pid != 4242 {
			t.Fatalf("checked PID = %d, want 4242", pid)
		}
		if err := os.WriteFile(path, []byte(replacementToken), platform.FileMode); err != nil {
			t.Fatal(err)
		}
		return false, true
	})
	if !errors.Is(err, ErrStateBusy) {
		t.Fatalf("acquire error = %v, want state_busy", err)
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != replacementToken {
		t.Fatalf("lock token = %q, want replacement %q", contents, replacementToken)
	}
}

func TestAcquireNamedLockTreatsReclaimGuardFailureAsBusy(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "state.lock")
	token := "v1:4242:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := os.WriteFile(path, []byte(token), platform.FileMode); err != nil {
		t.Fatal(err)
	}
	guardErr := errors.New("reclaim guard unavailable")
	processChecks := 0
	_, err := acquireNamedLockWithChecks(
		context.Background(),
		root,
		"state.lock",
		0,
		func(int) (bool, bool) {
			processChecks++
			return false, true
		},
		func(*os.File) (bool, error) {
			return false, guardErr
		},
	)
	if !errors.Is(err, ErrStateBusy) {
		t.Fatalf("acquire error = %v, want state_busy", err)
	}
	if errors.Is(err, guardErr) {
		t.Fatalf("acquire exposed reclaim guard error: %v", err)
	}
	if processChecks != 0 {
		t.Fatalf("process checks = %d, want 0", processChecks)
	}
	contents, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(contents) != token {
		t.Fatalf("lock token = %q, want unchanged %q", contents, token)
	}
}

func TestReclaimLockFileGuardSerializesReclaimers(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("reclaim serialization is currently supported on macOS")
	}
	path := filepath.Join(t.TempDir(), "state.lock")
	if err := os.WriteFile(path, []byte("v1:4242:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), platform.FileMode); err != nil {
		t.Fatal(err)
	}
	first, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		_ = first.Close()
		t.Fatal(err)
	}
	defer second.Close()
	if guarded, err := tryLockReclaimFile(first); err != nil || !guarded {
		_ = first.Close()
		t.Fatalf("first reclaim guard = %v, %v; want true, nil", guarded, err)
	}
	if guarded, err := tryLockReclaimFile(second); err != nil || guarded {
		_ = first.Close()
		t.Fatalf("second reclaim guard = %v, %v; want false, nil", guarded, err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if guarded, err := tryLockReclaimFile(second); err != nil || !guarded {
		t.Fatalf("second reclaim guard after release = %v, %v; want true, nil", guarded, err)
	}
}

func TestLockReleaseDoesNotDeleteNewOwner(t *testing.T) {
	root := t.TempDir()
	first, err := AcquireLock(context.Background(), root, 0)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "state.lock")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	second, err := AcquireLock(context.Background(), root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Release()
	if err := first.Release(); !errors.Is(err, ErrLockLost) {
		t.Fatalf("first release error = %v, want lock_lost", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("new owner's lock was removed: %v", err)
	}
}

func TestAcquireScanLockIsIndependentFromStateLock(t *testing.T) {
	root := t.TempDir()
	stateLock, err := AcquireLock(context.Background(), root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer stateLock.Release()
	scanLock, err := AcquireScanLock(context.Background(), root, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := scanLock.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestAcquireScanLockBusyAndContextHandling(t *testing.T) {
	root := t.TempDir()
	owner, err := AcquireScanLock(context.Background(), root, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireScanLock(context.Background(), root, 0); !errors.Is(err, ErrStateBusy) {
		t.Fatalf("AcquireScanLock error = %v, want state_busy", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := AcquireScanLock(ctx, root, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("AcquireScanLock context cancel error = %v, want context.Canceled", err)
	}
	deadlineCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := AcquireScanLock(deadlineCtx, root, time.Second); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("AcquireScanLock context deadline error = %v, want context.DeadlineExceeded", err)
	}
	if err := owner.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestAcquireScanLockReleaseOwnsOnlyCurrentLock(t *testing.T) {
	root := t.TempDir()
	first, err := AcquireScanLock(context.Background(), root, 0)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "scan.lock")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	second, err := AcquireScanLock(context.Background(), root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Release()
	if err := first.Release(); !errors.Is(err, ErrLockLost) {
		t.Fatalf("first release error = %v, want lock_lost", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("new owner's lock was removed: %v", err)
	}
}

func TestSchemaAheadAtRestHonorsCanceledContext(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "agentdeck.sqlite3")
	database, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec("CREATE TABLE schema_metadata (singleton INTEGER PRIMARY KEY CHECK(singleton = 1), version INTEGER NOT NULL CHECK(version >= 0)); INSERT INTO schema_metadata(singleton, version) VALUES (1, ?)", CurrentSchemaVersion+1); err != nil {
		database.Close()
		t.Fatal(err)
	}
	if err = database.Close(); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan *SchemaAhead, 1)
	go func() { done <- schemaAheadAtRest(ctx, root, CurrentSchemaVersion) }()
	select {
	case ahead := <-done:
		if ahead != nil {
			t.Fatalf("canceled probe returned %#v", ahead)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled schema probe did not return promptly")
	}
}

func TestOpenReportsFutureSchemaAheadWhileStateLockIsHeld(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	path := filepath.Join(root, "agentdeck.sqlite3")
	database, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = database.ExecContext(ctx, "CREATE TABLE schema_metadata (singleton INTEGER PRIMARY KEY CHECK(singleton = 1), version INTEGER NOT NULL CHECK(version >= 0)); INSERT INTO schema_metadata(singleton, version) VALUES (1, ?)", CurrentSchemaVersion+1); err != nil {
		database.Close()
		t.Fatal(err)
	}
	if err = database.Close(); err != nil {
		t.Fatal(err)
	}

	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		assertNotExist(t, path+suffix)
	}

	lock, err := AcquireLock(ctx, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	previousWait := lockWait
	lockWait = 0
	defer func() { lockWait = previousWait }()

	_, err = Open(ctx, root)
	assertSchemaAhead(t, err, CurrentSchemaVersion+1)
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	afterInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after, before) || afterInfo.Mode().Perm() != beforeInfo.Mode().Perm() || !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatal("schema-ahead lock probe modified the database bytes, mode, or modification time")
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		assertNotExist(t, path+suffix)
	}
}

func TestOpenPreservesStateBusyWhenSchemaAheadProbeIsInconclusive(t *testing.T) {
	ctx := context.Background()
	previousWait := lockWait
	lockWait = 0
	defer func() { lockWait = previousWait }()

	for _, test := range []struct {
		name  string
		setup func(t *testing.T, root string)
	}{
		{
			name: "supported",
			setup: func(t *testing.T, root string) {
				if err := os.MkdirAll(root, platform.DirectoryMode); err != nil {
					t.Fatal(err)
				}
				database, err := sql.Open("sqlite", filepath.Join(root, "agentdeck.sqlite3"))
				if err != nil {
					t.Fatal(err)
				}
				if _, err = database.ExecContext(ctx, "CREATE TABLE schema_metadata (singleton INTEGER PRIMARY KEY CHECK(singleton = 1), version INTEGER NOT NULL CHECK(version >= 0)); INSERT INTO schema_metadata(singleton, version) VALUES (1, ?)", CurrentSchemaVersion); err != nil {
					database.Close()
					t.Fatal(err)
				}
				if err = database.Close(); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "missing",
			setup: func(t *testing.T, root string) {
				if err := os.MkdirAll(root, platform.DirectoryMode); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "malformed",
			setup: func(t *testing.T, root string) {
				if err := os.MkdirAll(root, platform.DirectoryMode); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, "agentdeck.sqlite3"), []byte("not sqlite"), platform.FileMode); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "damaged_metadata",
			setup: func(t *testing.T, root string) {
				if err := os.MkdirAll(root, platform.DirectoryMode); err != nil {
					t.Fatal(err)
				}
				db, err := sql.Open("sqlite", filepath.Join(root, "agentdeck.sqlite3"))
				if err != nil {
					t.Fatal(err)
				}
				if _, err = db.ExecContext(ctx, "CREATE TABLE unrelated (id INTEGER)"); err != nil {
					db.Close()
					t.Fatal(err)
				}
				if err = db.Close(); err != nil {
					t.Fatal(err)
				}
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "state")
			test.setup(t, root)
			path := filepath.Join(root, "agentdeck.sqlite3")
			before, readErr := os.ReadFile(path)
			lock, err := AcquireLock(ctx, root, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Release()

			_, err = Open(ctx, root)
			if !errors.Is(err, ErrStateBusy) || errors.Is(err, ErrSchemaAhead) {
				t.Fatalf("Open error = %v, want state_busy", err)
			}
			after, afterErr := os.ReadFile(path)
			if readErr == nil {
				if afterErr != nil || !reflect.DeepEqual(after, before) {
					t.Fatalf("schema probe changed database: before=%v after=%v", readErr, afterErr)
				}
			} else if !errors.Is(readErr, os.ErrNotExist) || !errors.Is(afterErr, os.ErrNotExist) {
				t.Fatalf("missing database probe state: before=%v after=%v", readErr, afterErr)
			}
			for _, suffix := range []string{"-wal", "-shm", "-journal"} {
				assertNotExist(t, path+suffix)
			}
		})
	}
}

func TestOpenRespectsMigrationLock(t *testing.T) {
	root := t.TempDir()
	if err := platform.EnsureStateRoot(root); err != nil {
		t.Fatal(err)
	}
	lock, err := AcquireLock(context.Background(), root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	previousWait := lockWait
	lockWait = 0
	defer func() { lockWait = previousWait }()
	if _, err := Open(context.Background(), root); !errors.Is(err, ErrStateBusy) {
		t.Fatalf("Open error = %v, want state_busy", err)
	}
}

func TestOpenReturnsLockReleaseFailure(t *testing.T) {
	root := t.TempDir()
	_, err := open(context.Background(), root, func(context.Context, string, time.Duration) (stateLock, error) {
		return failingLock{err: ErrLockLost}, nil
	})
	if !errors.Is(err, ErrLockLost) {
		t.Fatalf("Open error = %v, want lock_lost", err)
	}
}

type failingLock struct{ err error }

func (l failingLock) Release() error { return l.err }

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want.Perm() {
		t.Fatalf("%s mode = %#o, want %#o", path, got, want)
	}
}

func assertNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err == nil {
		t.Fatalf("expected %s to not exist", path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestHookRefusalClearedOnlyAfterSuccessfulOpen(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := hookrefusal.Write(root, 99, CurrentSchemaVersion); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, hookrefusal.Filename)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	readOnly, err := OpenReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	readOnly.Close()
	after, _ := os.ReadFile(path)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("read-only open changed diagnostic")
	}
	_, err = open(ctx, root, func(context.Context, string, time.Duration) (stateLock, error) { return failingLock{ErrLockLost}, nil })
	if !errors.Is(err, ErrLockLost) {
		t.Fatalf("release error = %v", err)
	}
	after, _ = os.ReadFile(path)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("failed final lock release cleared diagnostic")
	}
	_, err = open(ctx, root, func(context.Context, string, time.Duration) (stateLock, error) { return nil, ErrStateBusy })
	if !errors.Is(err, ErrStateBusy) {
		t.Fatalf("lock error = %v", err)
	}
	if _, ok := hookrefusal.Read(root); !ok {
		t.Fatal("failed acquisition cleared diagnostic")
	}
	db, err = Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	assertNotExist(t, path)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "keep"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, root)
	if err != nil {
		t.Fatalf("cleanup failure broke open: %v", err)
	}
	db.Close()
}

// execFailingDriver wraps modernc.org/sqlite so a test can make the Nth
// INSERT INTO settings statement fail deterministically, without racing a
// real timeout against however fast SQLite happens to run in this
// environment (see queryCountingDriver in internal/usage for the same
// pattern applied to queries instead of execs).
type execFailingDriver struct {
	inner   driver.Driver
	execs   *atomic.Int64
	failAt  int64
	failErr error
}

func (d *execFailingDriver) Open(name string) (driver.Conn, error) {
	connection, err := d.inner.Open(name)
	if err != nil {
		return nil, err
	}
	return &execFailingConn{Conn: connection, driver: d}, nil
}

type execFailingConn struct {
	driver.Conn
	driver *execFailingDriver
}

func (c *execFailingConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	execer, ok := c.Conn.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	if strings.Contains(query, "INSERT INTO settings") {
		if c.driver.execs.Add(1) == c.driver.failAt {
			return nil, c.driver.failErr
		}
	}
	return execer.ExecContext(ctx, query, args)
}

func (c *execFailingConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	preparer, ok := c.Conn.(driver.ConnPrepareContext)
	if !ok {
		return c.Conn.Prepare(query)
	}
	return preparer.PrepareContext(ctx, query)
}

// Codex PR #5 P1: SetSettings must write its whole batch in one transaction,
// so a caller grouping several keys into one logical change (quota's
// SaveSettings) never leaves the settings table with only some of them
// written when a later key's write fails.
func TestSetSettingsRollsBackTheWholeBatchWhenALaterKeyFails(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "state")
	db, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetSetting(ctx, "existing", "before"); err != nil {
		t.Fatalf("seed SetSetting: %v", err)
	}
	path := db.path
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	execs := &atomic.Int64{}
	failErr := errors.New("injected exec failure")
	driverName := fmt.Sprintf("agentdeck-settings-exec-fail-%p", execs)
	sql.Register(driverName, &execFailingDriver{inner: &sqlite.Driver{}, execs: execs, failAt: 2, failErr: failErr})
	rawDB, err := sql.Open(driverName, path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	faulty := &Store{DB: rawDB, path: path}
	defer faulty.Close()

	err = faulty.SetSettings(ctx, map[string]string{"aaa_first": "1", "existing": "after", "zzz_last": "2"})
	if !errors.Is(err, failErr) {
		t.Fatalf("SetSettings error = %v, want the injected failure", err)
	}

	value, ok, err := faulty.Setting(ctx, "existing")
	if err != nil || !ok || value != "before" {
		t.Fatalf("existing = (%q, %v, %v), want it untouched by the failed batch", value, ok, err)
	}
	for _, key := range []string{"aaa_first", "zzz_last"} {
		if _, ok, err := faulty.Setting(ctx, key); err != nil || ok {
			t.Fatalf("%s = (%v, %v), want it never committed by the failed batch", key, ok, err)
		}
	}
}

func TestClassifyLockMatrix(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "test.lock")
	modernToken := fmt.Sprintf("v1:%d:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", os.Getpid())

	// 1. Absent file
	reason, err := ClassifyLock(path, nil)
	if !errors.Is(err, fs.ErrNotExist) || reason != "" {
		t.Fatalf("absent file = (%v, %v), want ('', ErrNotExist)", reason, err)
	}

	// 2. Legacy / corrupted tokens
	for _, legacyToken := range []string{
		"",
		"legacy-nonce",
		"v0:1234:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"v1:notanint:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"v1:1234:shorthex",
		"v1:1234:nothex-zzzzzzzzzzzzzzzzzzzzzzzz",
	} {
		if err := os.WriteFile(path, []byte(legacyToken), 0o600); err != nil {
			t.Fatal(err)
		}
		// Ensure age is far in past - age must not change classification
		oldTime := time.Now().Add(-24 * time.Hour)
		_ = os.Chtimes(path, oldTime, oldTime)
		reason, err = ClassifyLock(path, nil)
		if err != nil || reason != LockReasonLegacy {
			t.Fatalf("token %q = (%v, %v), want (lock_legacy, nil)", legacyToken, reason, err)
		}
	}

	// 3. Modern token with injected processAlive
	if err := os.WriteFile(path, []byte(modernToken), 0o600); err != nil {
		t.Fatal(err)
	}

	// Live
	reason, err = ClassifyLock(path, func(int) (bool, bool) { return true, true })
	if err != nil || reason != LockReasonLive {
		t.Fatalf("live check = (%v, %v), want (lock_live, nil)", reason, err)
	}

	// Reclaimable
	reason, err = ClassifyLock(path, func(int) (bool, bool) { return false, true })
	if err != nil || reason != LockReasonReclaimable {
		t.Fatalf("dead check = (%v, %v), want (lock_reclaimable, nil)", reason, err)
	}

	// Unknown
	reason, err = ClassifyLock(path, func(int) (bool, bool) { return false, false })
	if err != nil || reason != LockReasonOwnerUnknown {
		t.Fatalf("unknown check = (%v, %v), want (lock_owner_unknown, nil)", reason, err)
	}

	// 4. Unreadable file (permission error)
	if err := os.Chmod(path, 0000); err == nil {
		reason, err = ClassifyLock(path, nil)
		_ = os.Chmod(path, 0o600)
		if err != nil || reason != LockReasonOwnerUnknown {
			t.Fatalf("unreadable file = (%v, %v), want (lock_owner_unknown, nil)", reason, err)
		}
	}
}

func TestClassifyLockRejectsNonRegularAndBoundsLargeTokens(t *testing.T) {
	root := t.TempDir()
	regular := filepath.Join(root, "regular.lock")
	if err := os.WriteFile(regular, []byte("v1:42:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), 0o600); err != nil {
		t.Fatal(err)
	}
	symlink := filepath.Join(root, "symlink.lock")
	if err := os.Symlink(regular, symlink); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{symlink, root} {
		if reason, err := ClassifyLock(path, nil); err != nil || reason != LockReasonOwnerUnknown {
			t.Fatalf("non-regular %s = (%q, %v), want owner unknown", path, reason, err)
		}
	}
	if err := os.WriteFile(regular, []byte(strings.Repeat("x", 1<<20)), 0o600); err != nil {
		t.Fatal(err)
	}
	if reason, err := ClassifyLock(regular, nil); err != nil || reason != LockReasonLegacy {
		t.Fatalf("oversized regular token = (%q, %v), want legacy", reason, err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	fifo := filepath.Join(root, "fifo.lock")
	if err := exec.Command("mkfifo", fifo).Run(); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	done := make(chan LockReason, 1)
	go func() {
		reason, _ := ClassifyLock(fifo, nil)
		done <- reason
	}()
	select {
	case reason := <-done:
		if reason != LockReasonOwnerUnknown {
			t.Fatalf("FIFO = %q, want owner unknown", reason)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("FIFO classification blocked")
	}
}

func TestAcquireLockReturnsErrLockContention(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	lock, err := AcquireLock(ctx, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()

	_, err = AcquireLock(ctx, root, 0)
	if err == nil {
		t.Fatal("expected error on busy lock, got nil")
	}
	if !errors.Is(err, ErrStateBusy) {
		t.Fatalf("expected errors.Is(err, ErrStateBusy), got %v", err)
	}
	var contention *ErrLockContention
	if !errors.As(err, &contention) {
		t.Fatalf("expected errors.As(err, &contention), got %v", err)
	}
	if contention.Resource != "state" {
		t.Fatalf("contention.Resource = %q, want 'state'", contention.Resource)
	}
	wantReason := LockReasonOwnerUnknown
	if runtime.GOOS == "darwin" {
		wantReason = LockReasonLive
	}
	if contention.Reason != string(wantReason) {
		t.Fatalf("contention.Reason = %q, want %q", contention.Reason, wantReason)
	}
	if wantReason == LockReasonLive {
		if contention.ActionKind == nil || *contention.ActionKind != "retry" {
			t.Fatalf("contention.ActionKind = %v, want 'retry'", contention.ActionKind)
		}
	} else if contention.ActionKind != nil {
		t.Fatalf("contention.ActionKind = %v, want nil for unknown owner", contention.ActionKind)
	}
	if contention.RecoveryCommand != nil {
		t.Fatalf("contention.RecoveryCommand = %v, want nil", contention.RecoveryCommand)
	}
}

func TestAcquireScanLockReturnsErrLockContention(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	scanPath := filepath.Join(root, "scan.lock")
	if err := os.WriteFile(scanPath, []byte("legacy-token"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := AcquireScanLock(ctx, root, 0)
	if err == nil {
		t.Fatal("expected error on busy scan lock, got nil")
	}
	if !errors.Is(err, ErrStateBusy) {
		t.Fatalf("expected errors.Is(err, ErrStateBusy), got %v", err)
	}
	var contention *ErrLockContention
	if !errors.As(err, &contention) {
		t.Fatalf("expected errors.As(err, &contention), got %v", err)
	}
	if contention.Resource != "scan" {
		t.Fatalf("contention.Resource = %q, want 'scan'", contention.Resource)
	}
	if contention.Reason != string(LockReasonLegacy) {
		t.Fatalf("contention.Reason = %q, want 'lock_legacy'", contention.Reason)
	}
	if contention.ActionKind == nil || *contention.ActionKind != "manual_prerequisite" {
		t.Fatalf("contention.ActionKind = %v, want 'manual_prerequisite'", contention.ActionKind)
	}
}

func TestAcquireQuotaRefreshLockReturnsPlainErrStateBusy(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	lock, err := AcquireQuotaRefreshLock(ctx, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()

	_, err = AcquireQuotaRefreshLock(ctx, root, 0)
	if err == nil {
		t.Fatal("expected error on busy quota-refresh lock, got nil")
	}
	if !errors.Is(err, ErrStateBusy) {
		t.Fatalf("expected errors.Is(err, ErrStateBusy), got %v", err)
	}
	var contention *ErrLockContention
	if errors.As(err, &contention) {
		t.Fatalf("AcquireQuotaRefreshLock must return plain ErrStateBusy, got %v", contention)
	}
}

func TestWrapLockContentionFallsBackToOwnerUnknownOnStatRace(t *testing.T) {
	root := t.TempDir()
	err := wrapLockContention(root, "state.lock", "state", ErrStateBusy)
	var contention *ErrLockContention
	if !errors.As(err, &contention) {
		t.Fatalf("expected ErrLockContention, got %v", err)
	}
	if contention.Resource != "state" {
		t.Fatalf("contention.Resource = %q, want 'state'", contention.Resource)
	}
	if contention.Reason != string(LockReasonOwnerUnknown) {
		t.Fatalf("contention.Reason = %q, want 'lock_owner_unknown'", contention.Reason)
	}
	if contention.ActionKind != nil {
		t.Fatalf("contention.ActionKind = %v, want nil", contention.ActionKind)
	}
}

func TestLockOwnedByCurrentProcessTracksRealAcquisitionAndIdentity(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	otherRoot := t.TempDir()
	scanPath := filepath.Join(root, "scan.lock")
	statePath := filepath.Join(root, "state.lock")
	otherScanPath := filepath.Join(otherRoot, "scan.lock")

	lock, err := AcquireScanLock(ctx, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !LockOwnedByCurrentProcess(scanPath) {
		t.Fatal("held scan.lock was not recognized as owned by current process")
	}
	if _, err := AcquireScanLock(ctx, root, 0); !errors.Is(err, ErrStateBusy) {
		t.Fatalf("expected ErrStateBusy while holding real lock, got %v", err)
	}

	tokenBytes, err := os.ReadFile(scanPath)
	if err != nil {
		t.Fatal(err)
	}

	// Copied token to another root or another lock name must not be owned.
	if err := os.WriteFile(otherScanPath, tokenBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if LockOwnedByCurrentProcess(otherScanPath) {
		t.Fatal("copied token in another root reported as owned")
	}
	if err := os.WriteFile(statePath, tokenBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if LockOwnedByCurrentProcess(statePath) {
		t.Fatal("copied token on state.lock reported as owned")
	}
	_ = os.Remove(statePath)

	// Hardlink of the held lock file to another path must not be owned.
	hardlinkPath := filepath.Join(otherRoot, "hardlink.lock")
	if err := os.Link(scanPath, hardlinkPath); err == nil {
		defer os.Remove(hardlinkPath)
		if LockOwnedByCurrentProcess(hardlinkPath) {
			t.Fatal("hardlinked token at another path reported as owned")
		}
	}

	// Concurrent Release calls must release only once and never delete a later lock.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = lock.Release()
		}()
	}
	wg.Wait()
	if LockOwnedByCurrentProcess(scanPath) {
		t.Fatal("released scan.lock still reported as owned")
	}

	// Replacing a released lock at the same path and releasing the old handle again
	// must not touch the replacement lock.
	nextLock, err := AcquireScanLock(ctx, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.Release(); err != nil {
		t.Fatalf("second Release on already-released lock returned error: %v", err)
	}
	if !LockOwnedByCurrentProcess(scanPath) {
		t.Fatal("stale Release removed or unregistered replacement lock")
	}

	// Allocate the replacement while the original still exists. Unlinking
	// first would allow the filesystem to give the replacement the same inode.
	nextToken, err := os.ReadFile(scanPath)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(scanPath)
	if err != nil {
		t.Fatal(err)
	}
	replacement := filepath.Join(root, "replacement.lock")
	if err := os.WriteFile(replacement, nextToken, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, scanPath); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(scanPath)
	if err != nil || os.SameFile(before, after) {
		t.Fatalf("fixture did not replace the lock inode: %v", err)
	}
	if LockOwnedByCurrentProcess(scanPath) {
		t.Fatal("replaced inode with copied token reported as owned")
	}
	if err := nextLock.Release(); !errors.Is(err, ErrLockLost) {
		t.Fatalf("Release after inode replacement = %v, want ErrLockLost", err)
	}
	if _, err := os.Stat(scanPath); err != nil {
		t.Fatalf("Release removed replaced file with different inode: %v", err)
	}
	_ = os.Remove(scanPath)

	// Unregistered same-PID nonce and foreign PID must both return false.
	unregistered := fmt.Sprintf("v1:%d:%032x", os.Getpid(), 99)
	if err := os.WriteFile(scanPath, []byte(unregistered), 0o600); err != nil {
		t.Fatal(err)
	}
	if LockOwnedByCurrentProcess(scanPath) {
		t.Fatal("unregistered same-PID token reported as owned")
	}
	foreign := fmt.Sprintf("v1:%d:%032x", os.Getpid()+100000, 99)
	if err := os.WriteFile(scanPath, []byte(foreign), 0o600); err != nil {
		t.Fatal(err)
	}
	if LockOwnedByCurrentProcess(scanPath) {
		t.Fatal("foreign PID token reported as owned")
	}
}

func TestQuotaRefreshLockCannotStartAfterCutoff(t *testing.T) {
	root := t.TempDir()
	cutoff := time.Now().Add(-time.Nanosecond)
	lock, err := AcquireQuotaRefreshLockBefore(context.Background(), root, cutoff)
	if lock != nil || !errors.Is(err, ErrStateBusy) {
		t.Fatalf("expired cutoff acquired %v: %v", lock, err)
	}
	if _, err := os.Stat(filepath.Join(root, "quota-refresh.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected lock file: %v", err)
	}
}

func TestQuotaRefreshLockCannotRetryAfterCutoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		root := t.TempDir()
		holder, err := AcquireQuotaRefreshLock(ctx, root, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer holder.Release()

		cutoff := time.Now().Add(time.Second)
		wakes := 0
		after := func(time.Duration) <-chan time.Time {
			wakes++
			if contents, err := os.ReadFile(holder.path); err != nil || string(contents) != holder.token {
				t.Fatalf("expected the original holder at the first retry: %v", err)
			}
			// Advance only the synctest clock, then make the lock available
			// before the delayed retry resumes.
			time.Sleep(time.Until(cutoff) + time.Nanosecond)
			if err := holder.Release(); err != nil {
				t.Fatal(err)
			}
			return time.After(0)
		}
		lock, err := acquireNamedLockBefore(ctx, root, "quota-refresh.lock", time.Until(cutoff),
			lockProcessAlive, tryLockReclaimFile, cutoff, after)
		if lock != nil {
			defer lock.Release()
		}
		if wakes != 1 || !time.Now().After(cutoff) {
			t.Fatalf("expected one retry wake after cutoff, got %d at %v relative to cutoff", wakes, time.Since(cutoff))
		}
		if lock != nil || !errors.Is(err, ErrStateBusy) {
			t.Errorf("retry after cutoff acquired %v: %v", lock != nil, err)
		}
		if _, err := os.Lstat(holder.path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("retry after cutoff left a lock file: %v", err)
		}
	})
}

func TestQuotaRefreshLockBeforeRecordsOwnership(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := t.TempDir()
		path := filepath.Join(root, "quota-refresh.lock")
		lock, err := AcquireQuotaRefreshLockBefore(t.Context(), root, time.Now().Add(time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if !LockOwnedByCurrentProcess(path) {
			t.Error("quota refresh lock acquired before the cutoff was not recognized as owned")
		}
		if err := lock.Release(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("quota refresh lock still exists or could not be checked after release: %v", err)
		}
	})
}

func TestQuotaRefreshProofRequiresOriginalLockEntry(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	core, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	lock, err := AcquireQuotaRefreshLock(ctx, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	if err := core.CheckQuotaRefreshLock(lock); err != nil {
		t.Fatalf("original quota lock: %v", err)
	}

	// Keep the acquired inode alive while replacing the entry at its old name.
	if err := os.Rename(lock.path, lock.path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lock.path, []byte(lock.token), 0600); err != nil {
		t.Fatal(err)
	}
	if err := core.CheckQuotaRefreshLock(lock); !errors.Is(err, ErrLockLost) {
		t.Fatalf("refresh proof for a replaced lock entry = %v, want ErrLockLost", err)
	}
}
