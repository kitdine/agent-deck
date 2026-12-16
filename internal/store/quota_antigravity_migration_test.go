package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAntigravitySchemaUpgradePreservesSchema39Data(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	legacy := openCoreAtVersion(t, root, ClaudeLocalQuotaSchemaVersion)
	ownershipExec(t, legacy.DB, `
		INSERT INTO quota_windows_v2(client,window_key,source,observed_at,used_percent,resets_at,
			observed_reset_at,prior_used_percent,prior_observed_at,context_generation,cycle_seq,account_evidence)
		VALUES('claude','five_hour','claude_status_line','2026-11-27T00:00:00Z',25.0625,'2026-11-27T05:00:00Z',
			'2026-11-26T23:00:00Z',80,'2026-11-26T22:00:00Z',3,7,1);
		INSERT INTO quota_envelopes_v2(client,cycle_seq,context_generation,capture_gate,capture_open_boot,usage_unchanged_runs)
		VALUES('claude',7,3,'blocked','',2);
		INSERT INTO quota_session_samples(client,slot,generation,session_id,started_at,start_json)
		VALUES('claude','active','existing-sample','existing-session','2026-11-27T00:00:00Z','{}');
		INSERT INTO settings(key,value) VALUES('quota.probe','true');`)
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}

	core, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	for _, query := range []string{
		fmt.Sprintf(`SELECT count(*) FROM schema_metadata WHERE version=%d`, CurrentSchemaVersion),
		`SELECT count(*) FROM quota_windows_v2 WHERE client='claude' AND window_key='five_hour'
			AND used_percent=25.0625 AND resets_at='2026-11-27T05:00:00Z' AND observed_reset_at='2026-11-26T23:00:00Z'
			AND prior_used_percent=80 AND prior_observed_at='2026-11-26T22:00:00Z' AND context_generation=3 AND cycle_seq=7
			AND account_evidence=1 AND used_percent_known=1 AND remaining_amount IS NULL AND pool_key IS NULL
			AND precision_pp IS NULL AND disabled=0`,
		`SELECT count(*) FROM quota_envelopes_v2 WHERE client='claude' AND cycle_seq=7 AND context_generation=3
			AND capture_gate='blocked' AND capture_open_boot='' AND usage_unchanged_runs=2
			AND credits_observed_at='' AND credits_account_evidence=0`,
		`SELECT count(*) FROM quota_session_samples WHERE client='claude' AND generation='existing-sample' AND start_json='{}'`,
		`SELECT count(*) FROM settings WHERE key='quota.probe' AND value='true'`,
	} {
		if got := ownershipCount(t, core.DB, query); got != 1 {
			t.Errorf("%s = %d, want 1", query, got)
		}
	}
	if got := ownershipCount(t, core.DB, `SELECT count(*) FROM quota_antigravity_samples`); got != 0 {
		t.Fatalf("upgrade created %d samples, want none", got)
	}
}

func TestAntigravitySchemaMigrationRollsBackAndRetries(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	legacy := openCoreAtVersion(t, root, ClaudeLocalQuotaSchemaVersion)
	ownershipExec(t, legacy.DB, `CREATE TRIGGER quota_antigravity_samples_on_session_delete AFTER DELETE ON usage_sessions BEGIN SELECT 1; END`)
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	if core, err := Open(ctx, root); err == nil {
		core.Close()
		t.Fatal("schema 40 migration succeeded with a conflicting trigger")
	} else if !strings.Contains(err.Error(), "migration 40") || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("migration failed for an unexpected reason: %v", err)
	}
	path := filepath.Join(root, "agentdeck.sqlite3")
	db, err := sql.Open("sqlite", "file:"+path+"?mode=rw")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if version, err := schemaVersion(ctx, db); err != nil || version != 39 {
		t.Fatalf("version after failure = %d, want 39: %v", version, err)
	}
	for _, query := range []string{
		`SELECT count(*) FROM pragma_table_info('quota_windows_v2')
			WHERE name IN ('used_percent_known','remaining_amount','pool_key','precision_pp','disabled')`,
		`SELECT count(*) FROM pragma_table_info('quota_envelopes_v2') WHERE name IN ('credits_observed_at','credits_account_evidence')`,
		`SELECT count(*) FROM sqlite_schema WHERE type='table' AND name='quota_antigravity_samples'`,
	} {
		if got := ownershipCount(t, db, query); got != 0 {
			t.Errorf("failed migration left %d schema objects: %s", got, query)
		}
	}
	ownershipExec(t, db, `DROP TRIGGER quota_antigravity_samples_on_session_delete`)
	for _, attempt := range []string{"retry", "reopen"} {
		core, err := Open(ctx, root)
		if err != nil {
			t.Fatalf("%s: %v", attempt, err)
		}
		if version, err := core.SchemaVersion(ctx); err != nil || version != CurrentSchemaVersion {
			t.Errorf("%s schema = %d, want %d: %v", attempt, version, CurrentSchemaVersion, err)
		}
		if err := core.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAntigravityQuotaWindowAndCreditsConstraints(t *testing.T) {
	ctx := context.Background()
	core, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	ownershipExec(t, core.DB, `
		INSERT INTO quota_windows_v2(client,window_key,source,observed_at,used_percent,resets_at,
			used_percent_known,remaining_amount,pool_key,precision_pp,disabled)
		VALUES('antigravity','fixture','agy','2026-11-27T00:00:00Z',0,'',0,0,'shared',0.25,1),
			('claude','fixture','claude_status_line','2026-11-27T00:00:00Z',0,'',1,NULL,NULL,NULL,0);
		INSERT INTO quota_envelopes_v2(client,credits_observed_at,credits_account_evidence)
		VALUES('antigravity','2026-11-27T00:00:00Z',1),('codex','',0);`)
	for _, test := range []struct{ name, update string }{
		{"unknown_pct_nonzero", `UPDATE quota_windows_v2 SET used_percent=1 WHERE client='antigravity'`},
		{"unknown_pct_legacy", `UPDATE quota_windows_v2 SET used_percent_known=0 WHERE client='claude'`},
		{"unknown_pct_invalid_bit", `UPDATE quota_windows_v2 SET used_percent_known=2 WHERE client='antigravity'`},
		{"negative_remaining", `UPDATE quota_windows_v2 SET remaining_amount=-1 WHERE client='antigravity'`},
		{"fractional_remaining", `UPDATE quota_windows_v2 SET remaining_amount=0.5 WHERE client='antigravity'`},
		{"legacy_remaining", `UPDATE quota_windows_v2 SET remaining_amount=0 WHERE client='claude'`},
		{"empty_pool", `UPDATE quota_windows_v2 SET pool_key='' WHERE client='antigravity'`},
		{"legacy_pool", `UPDATE quota_windows_v2 SET pool_key='shared' WHERE client='claude'`},
		{"zero_precision", `UPDATE quota_windows_v2 SET precision_pp=0 WHERE client='antigravity'`},
		{"precision_over_100", `UPDATE quota_windows_v2 SET precision_pp=101 WHERE client='antigravity'`},
		{"legacy_precision", `UPDATE quota_windows_v2 SET precision_pp=1 WHERE client='claude'`},
		{"legacy_disabled", `UPDATE quota_windows_v2 SET disabled=1 WHERE client='claude'`},
		{"disabled_invalid_bit", `UPDATE quota_windows_v2 SET disabled=2 WHERE client='antigravity'`},
		{"credits_without_timestamp", `UPDATE quota_envelopes_v2 SET credits_observed_at='' WHERE client='antigravity'`},
		{"credits_invalid_bit", `UPDATE quota_envelopes_v2 SET credits_account_evidence=2 WHERE client='antigravity'`},
		{"legacy_credits", `UPDATE quota_envelopes_v2 SET credits_observed_at='2026-11-27T00:00:00Z' WHERE client='codex'`},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := core.DB.ExecContext(ctx, test.update); err == nil || !strings.Contains(err.Error(), "CHECK constraint failed") {
				t.Fatalf("expected a CHECK constraint failure: %v", err)
			}
		})
	}
}

func TestAntigravityQuotaSampleSlotsAndSessionDeletion(t *testing.T) {
	ctx := context.Background()
	core, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	const at = "2026-11-27T00:00:00Z"
	const insert = `INSERT INTO quota_antigravity_samples(slot,sample_id,session_id,status,context_generation,
		endpoint_token,registered_at,registered_mono,started_at,finished_at,start_json,finish_json)
		VALUES(?,?,?,?,0,?,?,0,?,?,?,?)`
	ownershipExec(t, core.DB, `INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES
		('antigravity','same','`+at+`','`+at+`'),('codex','same','`+at+`','`+at+`'),('antigravity','other','`+at+`','`+at+`')`)
	for _, values := range [][]any{
		{"active", "a", "same", "pending_start", "token-a", at, nil, nil, nil, nil},
		{"active", "a", "same", "active", "token-a", at, at, nil, "{}", nil},
		{"active", "a", "same", "pending_finish", "token-a", at, at, nil, "{}", nil},
	} {
		if _, err := core.DB.ExecContext(ctx, `DELETE FROM quota_antigravity_samples WHERE slot='active'`); err != nil {
			t.Fatal(err)
		}
		if _, err := core.DB.ExecContext(ctx, insert, values...); err != nil {
			t.Fatalf("valid %s sample: %v", values[3], err)
		}
	}
	for _, values := range [][]any{
		{"extra", "b", "other", "pending_start", "token-b", at, nil, nil, nil, nil},
		{"latest", "b", "other", "pending_start", "token-b", at, nil, nil, nil, nil},
		{"latest", "b", "other", "complete", "token-b", at, at, nil, "{}", nil},
		{"latest", "a", "other", "complete", "token-b", at, at, at, "{}", "{}"},
		{"latest", "b", "other", "complete", "token-a", at, at, at, "{}", "{}"},
		{"active", "b", "other", "pending_start", "token-b", at, nil, nil, nil, nil},
	} {
		if _, err := core.DB.ExecContext(ctx, insert, values...); err == nil || !strings.Contains(err.Error(), "constraint failed") {
			t.Fatalf("expected a constraint failure for %v: %v", values, err)
		}
	}
	if _, err := core.DB.ExecContext(ctx, insert, "latest", "b", "other", "complete", "token-b", at, at, at, "{}", "{}"); err != nil {
		t.Fatal(err)
	}
	if got := ownershipCount(t, core.DB, `SELECT count(*) FROM quota_antigravity_samples WHERE registered_boot='' AND registered_mono=0`); got != 2 {
		t.Fatalf("samples with no boot evidence = %d, want 2", got)
	}
	ownershipExec(t, core.DB, `DELETE FROM usage_sessions WHERE client='codex' AND session_id='same'`)
	if got := ownershipCount(t, core.DB, `SELECT count(*) FROM quota_antigravity_samples`); got != 2 {
		t.Fatalf("deleting a same-named Codex session left %d samples, want 2", got)
	}
	ownershipExec(t, core.DB, `DELETE FROM usage_sessions WHERE client='antigravity' AND session_id='same'`)
	if got := ownershipCount(t, core.DB, `SELECT count(*) FROM quota_antigravity_samples WHERE slot='latest' AND session_id='other'`); got != 1 {
		t.Fatalf("other session's measurement was removed: %d rows", got)
	}
	if got := ownershipCount(t, core.DB, `SELECT count(*) FROM quota_antigravity_samples WHERE session_id='same'`); got != 0 {
		t.Fatalf("deleted session retained %d measurements", got)
	}
	ownershipExec(t, core.DB, `DELETE FROM usage_sessions WHERE client='antigravity'`)
	if got := ownershipCount(t, core.DB, `SELECT count(*) FROM quota_antigravity_samples`); got != 0 {
		t.Fatalf("cleared sessions retained %d measurements", got)
	}
}

func TestAntigravitySchemaAheadRefusesBeforeWritingCore(t *testing.T) {
	ctx := context.Background()
	type entryPoint struct {
		name string
		open func(context.Context, string) (*Store, error)
	}
	for _, scenario := range []struct {
		name      string
		stored    int
		supported int
		entries   []entryPoint
	}{
		{
			name: "current", stored: CurrentSchemaVersion + 1, supported: CurrentSchemaVersion,
			entries: []entryPoint{
				{"Open", Open},
				{"OpenExisting", OpenExisting},
			},
		},
		{
			name: "version-39-limit", stored: 40, supported: 39,
			entries: []entryPoint{
				{"Open", func(ctx context.Context, root string) (*Store, error) {
					return openAtExistingRoot(ctx, root, func(ctx context.Context, root string, timeout time.Duration) (stateLock, error) {
						return AcquireLock(ctx, root, timeout)
					}, true, ClaudeLocalQuotaSchemaVersion)
				}},
			},
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			for _, mode := range []string{"delete", "wal"} {
				t.Run(mode, func(t *testing.T) {
					root := antigravitySchemaAheadFixture(t, mode, scenario.stored)
					before := antigravityCoreFileStates(t, root)
					for _, entry := range scenario.entries {
						t.Run(entry.name, func(t *testing.T) {
							core, err := entry.open(ctx, root)
							if core != nil {
								core.Close()
								t.Fatal("open returned a writable store")
							}
							var ahead *SchemaAhead
							if !errors.Is(err, ErrSchemaAhead) || !errors.As(err, &ahead) || ahead.Stored != scenario.stored || ahead.Supported != scenario.supported {
								t.Fatalf("schema refusal = %v, want schema_ahead (%d > %d)", err, scenario.stored, scenario.supported)
							}
							after := antigravityCoreFileStates(t, root)
							for suffix, want := range before {
								if got := after[suffix]; got != want {
									t.Errorf("database suffix %q changed: before %+v, after %+v", suffix, want, got)
								}
							}
						})
					}
				})
			}
		})
	}
}

func antigravitySchemaAheadFixture(t *testing.T, mode string, version int) string {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	path := filepath.Join(root, "agentdeck.sqlite3")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	if err := bootstrapAndMigrate(ctx, db, migrations[:ClaudeLocalQuotaSchemaVersion]); err != nil {
		t.Fatal(err)
	}
	ownershipExec(t, db, `INSERT INTO settings(key,value) VALUES('quota.probe','preserve')`)
	var journalMode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode="+mode).Scan(&journalMode); err != nil || journalMode != mode {
		t.Fatalf("journal mode = %q, want %q: %v", journalMode, mode, err)
	}
	if mode == "wal" {
		ownershipExec(t, db, "PRAGMA wal_autocheckpoint=0")
	}
	mainBefore := antigravityCoreFileStates(t, root)[""].digest
	if err := migrate(ctx, db, migrations[:min(version, CurrentSchemaVersion)]); err != nil {
		t.Fatal(err)
	}
	if version > CurrentSchemaVersion {
		if _, err := db.ExecContext(ctx, "UPDATE schema_metadata SET version = ?", version); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := schemaVersion(ctx, db); err != nil || got != version {
		t.Fatalf("fixture version = %d, want %d: %v", got, version, err)
	}
	if got := ownershipCount(t, db, `SELECT count(*) FROM sqlite_schema WHERE type='table' AND name='quota_antigravity_samples'`); got != 1 {
		t.Fatal("fixture lacks Schema 40 DDL")
	}
	if got := ownershipCount(t, db, `SELECT count(*) FROM settings WHERE key='quota.probe' AND value='preserve'`); got != 1 {
		t.Fatal("fixture lacks business data")
	}
	if mode == "delete" {
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	files := antigravityCoreFileStates(t, root)
	if mode == "wal" && (files[""].digest != mainBefore || !files["-wal"].exists || files["-wal"].digest == sha256.Sum256(nil) || !files["-shm"].exists) {
		t.Fatal("fixture must have a committed schema change in WAL with an unchanged main file")
	}
	if mode == "delete" && (files["-wal"].exists || files["-shm"].exists || files["-journal"].exists) {
		t.Fatal("DELETE fixture unexpectedly has sidecars")
	}
	for suffix, file := range files {
		if file.exists {
			if err := os.Chmod(path+suffix, 0640); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

type antigravityCoreFileState struct {
	exists bool
	digest [sha256.Size]byte
	mode   os.FileMode
}

func antigravityCoreFileStates(t *testing.T, root string) map[string]antigravityCoreFileState {
	t.Helper()
	states := make(map[string]antigravityCoreFileState, 4)
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		path := filepath.Join(root, "agentdeck.sqlite3"+suffix)
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			states[suffix] = antigravityCoreFileState{}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		states[suffix] = antigravityCoreFileState{exists: true, digest: sha256.Sum256(data), mode: info.Mode().Perm()}
	}
	return states
}

func TestSchemaProbeRollbackJournals(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{"persist", "delete"} {
		for _, version := range []int{CurrentSchemaVersion, CurrentSchemaVersion + 1} {
			for _, entry := range []struct {
				name string
				open func(context.Context, string) (*Store, error)
			}{{"Open", Open}, {"OpenExisting", OpenExisting}} {
				t.Run(fmt.Sprintf("%s/v%d/%s", mode, version, entry.name), func(t *testing.T) {
					root := rollbackJournalFixture(t, mode, version)
					path := filepath.Join(root, "agentdeck.sqlite3")
					if version > CurrentSchemaVersion {
						for _, suffix := range []string{"", "-journal"} {
							if err := os.Chmod(path+suffix, 0400); err != nil {
								t.Fatal(err)
							}
						}
					}
					before := antigravityCoreFileStates(t, root)
					assertSourceUnchanged := func() {
						t.Helper()
						if after := antigravityCoreFileStates(t, root); !maps.Equal(before, after) {
							t.Fatalf("probe changed source files: before %+v, after %+v", before, after)
						}
					}
					// Exercise the double-read contention path before the regular locked open.
					err := probeCoreSchema(ctx, root, CurrentSchemaVersion, true)
					if version > CurrentSchemaVersion {
						assertSchemaAhead(t, err, version)
					} else if err != nil {
						t.Fatal(err)
					}
					assertSourceUnchanged()

					core, err := entry.open(ctx, root)
					if core != nil {
						defer core.Close()
					}
					if version > CurrentSchemaVersion {
						assertSchemaAhead(t, err, version)
						if core != nil {
							t.Fatal("ahead schema returned an open store")
						}
						assertSourceUnchanged()
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					if got, err := schemaVersion(ctx, core.DB); err != nil || got != version {
						t.Fatalf("schema version = %d, want %d: %v", got, version, err)
					}
					if got := ownershipCount(t, core.DB, "PRAGMA user_version"); got != version {
						t.Fatalf("user_version = %d, want %d", got, version)
					}
					if got := ownershipCount(t, core.DB, `SELECT count(*) FROM settings WHERE key='quota.probe' AND value='committed'`); got != 1 {
						t.Fatal("lost committed setting")
					}
					var integrity string
					if err := core.DB.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
						t.Fatalf("integrity_check = %q: %v", integrity, err)
					}
				})
			}
		}
	}
}

func rollbackJournalFixture(t *testing.T, mode string, version int) string {
	t.Helper()
	root := antigravitySchemaAheadFixture(t, "delete", version)
	path := filepath.Join(root, "agentdeck.sqlite3")
	// OpenExisting requires a private source for a supported schema.
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	ownershipExec(t, db, "PRAGMA journal_mode="+mode)
	ownershipExec(t, db, fmt.Sprintf("PRAGMA user_version=%d", version))
	ownershipExec(t, db, `UPDATE settings SET value='committed' WHERE key='quota.probe'`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	wantHeader := [8]byte{}
	if mode == "delete" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperCrashRollbackWriter$")
		cmd.Env = append(os.Environ(), "AGENTDECK_TEST_CRASH_ROLLBACK_DB="+path)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("crash writer: %v\n%s", err, out)
		}
		wantHeader = [8]byte{0xd9, 0xd5, 0x05, 0xf9, 0x20, 0xa1, 0x63, 0xd7}

		// Ignore the journal to prove the uncommitted version actually reached
		// the main file. A probe that omits the journal would see this version.
		dsn := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&immutable=1"}
		raw, err := sql.Open("sqlite", dsn.String())
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		if got, err := schemaVersion(context.Background(), raw); err != nil || got == version {
			t.Fatalf("unrecovered main version = %d, want a spilled version different from %d: %v", got, version, err)
		}
	}
	journal, err := os.ReadFile(path + "-journal")
	if err != nil {
		t.Fatal(err)
	}
	if len(journal) <= 512 || [8]byte(journal[:8]) != wantHeader {
		t.Fatalf("%s journal size %d, header %x, want %x", mode, len(journal), journal[:min(8, len(journal))], wantHeader)
	}
	return root
}

func TestHelperCrashRollbackWriter(t *testing.T) {
	path := os.Getenv("AGENTDECK_TEST_CRASH_ROLLBACK_DB")
	if path == "" {
		t.Skip("crash writer subprocess only")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	ownershipExec(t, db, "PRAGMA synchronous=FULL")
	ownershipExec(t, db, "PRAGMA cache_size=4")
	ownershipExec(t, db, "BEGIN IMMEDIATE")
	if _, err := db.Exec("UPDATE schema_metadata SET version=CASE version WHEN ? THEN ? ELSE ? END",
		CurrentSchemaVersion, CurrentSchemaVersion+1, CurrentSchemaVersion); err != nil {
		t.Fatal(err)
	}
	ownershipExec(t, db, "PRAGMA user_version=1")
	ownershipExec(t, db, `UPDATE settings SET value='uncommitted' WHERE key='quota.probe'`)
	ownershipExec(t, db, `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<100)
		INSERT INTO settings(key,value) SELECT 'spill.'||i, zeroblob(4096) FROM n`)
	// Let the subprocess exit with its SQLite connection and transaction open.
}
