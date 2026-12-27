package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store/storetest"
)

// oldServingPair returns a root as the release before core schema 43 left it:
// one finished inventory with counted usage and one that was still pending.
func oldServingPair(t *testing.T) (root string, core, sessions *sql.DB) {
	t.Helper()
	root = filepath.Join(t.TempDir(), "state")
	core = openCoreAtVersion(t, root, SourceRowIdentitySchemaVersion).DB
	index, err := OpenSessions(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { index.Close() })
	sessions = index.DB
	ownershipExec(t, sessions, storetest.SessionStorage1)
	ownershipExec(t, sessions, `INSERT INTO session_sources(source_path,identity,cursor,size,modified_at,prefix_hash,priority,parser_version,scanned_at) VALUES('/a','i',10,10,0,'',1,1,'');
		INSERT INTO session_metadata(source_path,client,session_id,parser_version,first_at,last_at) VALUES('/a','codex','s',1,'a','b')`)
	ownershipExec(t, core, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset)
		VALUES('k','codex','s','e','2026-12-20T12:00:00Z','model',37,'/a',2)`)
	for table, db := range map[string]*sql.DB{"derived_snapshot_generation": core, "session_index_generation": sessions} {
		ownershipExec(t, db, `INSERT INTO inventory_runs SELECT 'done',epoch,'2026-12-20T12:00:00Z',2,'complete' FROM `+table+`;
			INSERT INTO inventory_runs SELECT 'staged',epoch,'2026-12-20T13:00:00Z',2,'pending' FROM `+table+`;
			INSERT INTO domain_coverage_heads VALUES(1,'done');
			INSERT INTO source_domain_checkpoints VALUES('done','/a','i',10,10,'complete'),('done','/b','j',0,0,'complete'),
				('staged','/a','i',12,10,'pending'),('staged','/c','k',9,4,'failed')`)
	}
	return root, core, sessions
}

// databaseState is every table definition and row outside SQLite's own tables.
func databaseState(t *testing.T, db *sql.DB) string {
	t.Helper()
	names := []string{}
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'session_documents%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	rows.Close()
	var out strings.Builder
	queries := []string{`SELECT type,name,tbl_name,sql FROM sqlite_master ORDER BY type,name`}
	for _, name := range names {
		queries = append(queries, `SELECT '`+name+`',* FROM "`+name+`"`)
	}
	for _, query := range queries {
		rows, err := db.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		columns, _ := rows.Columns()
		for rows.Next() {
			values, targets := make([]any, len(columns)), make([]any, len(columns))
			for i := range values {
				targets[i] = &values[i]
			}
			if err := rows.Scan(targets...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&out, "%v\n", values)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			t.Fatal(err)
		}
	}
	return out.String()
}

func coverageRows(t *testing.T, db *sql.DB) string {
	t.Helper()
	var rows string
	if err := db.QueryRow(`SELECT (SELECT group_concat(inventory_id||epoch||captured_at||source_count||state,';') FROM inventory_runs)||'/'||
		(SELECT group_concat(inventory_id) FROM domain_coverage_heads)||'/'||
		(SELECT group_concat(inventory_id||source_path||identity||captured_end||'-'||committed_end||state,';') FROM (SELECT * FROM source_domain_checkpoints ORDER BY inventory_id,source_path))`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

// layout maps every table and trigger to its definition, ignoring how the
// statement was written.
func layout(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	rows, err := db.Query(`SELECT name,sql FROM sqlite_master WHERE sql IS NOT NULL`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var name, definition string
		if err := rows.Scan(&name, &definition); err != nil {
			t.Fatal(err)
		}
		result[name] = strings.Join(strings.Fields(strings.ReplaceAll(definition, `"`, "")), " ")
	}
	return result
}

func TestIncrementalIngestMigrationKeepsCoverageAndUsage(t *testing.T) {
	ctx := t.Context()
	root, core, sessions := oldServingPair(t)
	type snapshot struct {
		coverage string
		revision int
		epoch    int
	}
	read := func() map[string]snapshot {
		return map[string]snapshot{
			"core":     {coverageRows(t, core), ownershipCount(t, core, "SELECT revision FROM serving_generation"), ownershipCount(t, core, "SELECT epoch FROM derived_snapshot_generation")},
			"sessions": {coverageRows(t, sessions), ownershipCount(t, sessions, "SELECT revision FROM serving_generation"), ownershipCount(t, sessions, "SELECT epoch FROM session_index_generation")},
		}
	}
	before := read()
	if pending, err := StateMigrationPending(ctx, root); err != nil || !pending {
		t.Fatalf("old pair pending=%t: %v", pending, err)
	}
	if err := MigrateState(ctx, root); err != nil {
		t.Fatal(err)
	}
	after := read()
	// The core also counts the note of the session upgrade and its removal.
	advance := map[string]int{"core": 3, "sessions": 1}
	for name, old := range before {
		if after[name].coverage != old.coverage || after[name].epoch != old.epoch || after[name].revision != old.revision+advance[name] {
			t.Errorf("%s changed from %+v to %+v", name, old, after[name])
		}
	}
	for _, db := range []*sql.DB{core, sessions} {
		if ownershipCount(t, db, `SELECT count(*) FROM source_domain_checkpoints WHERE bound_kind='bytes' AND captured_token IS NULL AND committed_token IS NULL AND container_client IS NULL AND container_slot IS NULL`) != 4 ||
			ownershipCount(t, db, `SELECT count(*) FROM inventory_containers`) != 0 || ownershipCount(t, db, `SELECT schema_version FROM serving_generation`) != 2 ||
			ownershipCount(t, db, `SELECT count(*) FROM pragma_foreign_key_check`) != 0 {
			t.Fatal("upgraded rows are not plain byte coverage")
		}
		revision := ownershipCount(t, db, "SELECT revision FROM serving_generation")
		ownershipExec(t, db, `UPDATE source_domain_checkpoints SET state=state WHERE source_path='/c'`)
		if got := ownershipCount(t, db, "SELECT revision FROM serving_generation"); got != revision+1 {
			t.Fatalf("coverage writes no longer advance the revision: %d after %d", got, revision)
		}
	}
	if ownershipCount(t, core, `SELECT version FROM schema_metadata`) != CurrentSchemaVersion || ownershipCount(t, core, `SELECT sum(input_tokens) FROM usage_events`) != 37 {
		t.Fatal("the upgrade changed counted usage or the schema version")
	}
	// Another run is a no-op.
	settled := read()
	if err := MigrateState(ctx, root); err != nil {
		t.Fatal(err)
	}
	if again := read(); !reflect.DeepEqual(again, settled) {
		t.Fatalf("second migration changed the state: %+v, want %+v", again, settled)
	}
	if pending, err := StateMigrationPending(ctx, root); err != nil || pending {
		t.Fatalf("upgraded pair pending=%t: %v", pending, err)
	}
	if generation, err := readServingGeneration(ctx, root, time.Minute); err != nil || generation.CoreSchema != CurrentSchemaVersion || generation.SessionSchema != 2 {
		t.Fatalf("upgraded generation: %+v, %v", generation, err)
	}
}

func TestIncrementalIngestMigrationMatchesFreshDatabase(t *testing.T) {
	_, freshCore, freshSessions := servingTestStores(t)
	root, core, sessions := oldServingPair(t)
	if err := MigrateState(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	for name, pair := range map[string][2]*sql.DB{"core": {freshCore.DB, core}, "sessions": {freshSessions.DB, sessions}} {
		fresh, upgraded := layout(t, pair[0]), layout(t, pair[1])
		for object, want := range fresh {
			if upgraded[object] != want {
				t.Errorf("%s %s differs after an upgrade:\n%s\nwant\n%s", name, object, upgraded[object], want)
			}
		}
		if len(fresh) != len(upgraded) {
			t.Errorf("%s has %d objects after an upgrade, want %d", name, len(upgraded), len(fresh))
		}
	}
	if version := ownershipCount(t, freshCore.DB, `SELECT version FROM schema_metadata`); version != CurrentSchemaVersion {
		t.Fatalf("fresh core schema %d", version)
	}
}

func TestIncrementalIngestMigrationRollsBackAndRetries(t *testing.T) {
	ctx := t.Context()
	for _, name := range []string{"core", "sessions"} {
		t.Run(name, func(t *testing.T) {
			root, core, sessions := oldServingPair(t)
			db, trigger := core, `CREATE TRIGGER interrupt_upgrade BEFORE UPDATE OF version ON schema_metadata WHEN NEW.version=43 BEGIN SELECT RAISE(ABORT,'interrupted'); END`
			if name == "sessions" {
				db, trigger = sessions, `CREATE TRIGGER interrupt_upgrade BEFORE UPDATE OF schema_version ON serving_generation WHEN NEW.schema_version=2 BEGIN SELECT RAISE(ABORT,'interrupted'); END`
			}
			ownershipExec(t, db, trigger)
			before := databaseState(t, db)
			if err := MigrateState(ctx, root); err == nil || !strings.Contains(err.Error(), "interrupted") {
				t.Fatalf("migration error = %v", err)
			}
			if after := databaseState(t, db); after != before {
				t.Fatalf("a failed upgrade left changes behind:\n%s", after)
			}
			// Only the core commits before a session failure.
			if version := ownershipCount(t, core, `SELECT version FROM schema_metadata`); version != map[string]int{"core": 42, "sessions": CurrentSchemaVersion}[name] {
				t.Fatalf("core version after the failure: %d", version)
			}
			if pending, err := StateMigrationPending(ctx, root); err != nil || !pending {
				t.Fatalf("pending=%t: %v", pending, err)
			}
			ownershipExec(t, db, `DROP TRIGGER interrupt_upgrade`)
			if err := MigrateState(ctx, root); err != nil {
				t.Fatal(err)
			}
			if ownershipCount(t, core, `SELECT sum(input_tokens) FROM usage_events`) != 37 || ownershipCount(t, sessions, `SELECT schema_version FROM serving_generation`) != 2 {
				t.Fatal("retry did not finish the upgrade")
			}
		})
	}
}

// The generation reads here check the answer, not the startup identity budget,
// which a loaded race run can miss.
func TestIncrementalIngestMigrationResumesEitherHalf(t *testing.T) {
	ctx := t.Context()
	for _, first := range []string{"core", "sessions"} {
		t.Run(first, func(t *testing.T) {
			root, core, sessions := oldServingPair(t)
			if first == "core" {
				stopped := errors.New("stopped between the databases")
				migratedCore = func() error { return stopped }
				t.Cleanup(func() { migratedCore = func() error { return nil } })
				if err := MigrateState(ctx, root); !errors.Is(err, stopped) {
					t.Fatalf("interrupted migration: %v", err)
				}
				migratedCore = func() error { return nil }
			} else {
				index, err := OpenSessions(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				index.Close()
			}
			want := map[string][2]int{"core": {2, 1}, "sessions": {1, 2}}[first]
			if got := [2]int{ownershipCount(t, core, `SELECT schema_version FROM serving_generation`), ownershipCount(t, sessions, `SELECT schema_version FROM serving_generation`)}; got != want {
				t.Fatalf("half upgraded storage %v, want %v", got, want)
			}
			if _, err := readServingGeneration(ctx, root, time.Minute); !errors.Is(err, ErrMigrationRequired) {
				t.Fatalf("mixed pair is readable: %v", err)
			}
			if pending, err := StateMigrationPending(ctx, root); err != nil || !pending {
				t.Fatalf("mixed pair pending=%t: %v", pending, err)
			}
			// A command that must not open the session database learns it from
			// the core. Only the core's own upgrade can leave the note.
			if pending, err := CoreMigrationPending(ctx, root); err != nil || !pending {
				t.Fatalf("mixed pair pending for the core=%t: %v", pending, err)
			}
			if noted := ownershipCount(t, core, `SELECT count(*) FROM settings WHERE key='state.session_storage_upgrade'`); noted != map[string]int{"core": 1, "sessions": 0}[first] {
				t.Fatalf("%d notes of an unfinished session upgrade", noted)
			}
			var note string
			if err := core.QueryRow(`SELECT coalesce((SELECT value FROM settings WHERE key='state.session_storage_upgrade'),'')`).Scan(&note); err != nil {
				t.Fatal(err)
			}
			finished := map[string]*sql.DB{"core": core, "sessions": sessions}[first]
			settled := databaseState(t, finished)
			coverage := coverageRows(t, core) + coverageRows(t, sessions)
			if err := MigrateState(ctx, root); err != nil {
				t.Fatal(err)
			}
			if first == "core" {
				// Removing the note is the only change, which its trigger counts.
				if ownershipCount(t, core, `SELECT count(*) FROM settings WHERE key='state.session_storage_upgrade'`) != 0 {
					t.Fatal("the note outlived the upgrade")
				}
				ownershipExec(t, core, `INSERT INTO settings(key,value) VALUES('state.session_storage_upgrade','`+note+`'); UPDATE serving_generation SET revision=revision-2; UPDATE quota_projection_revision SET revision=revision-2`)
			}
			if databaseState(t, finished) != settled {
				t.Fatalf("continuing changed the finished %s database", first)
			}
			if coverageRows(t, core)+coverageRows(t, sessions) != coverage || ownershipCount(t, core, `SELECT sum(input_tokens) FROM usage_events`) != 37 {
				t.Fatal("continuing changed coverage or usage")
			}
			if _, err := readServingGeneration(ctx, root, time.Minute); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestIncrementalIngestMigrationRefusesDamagedAndNewerStorage(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		name, core, sessions string
		want                 error
	}{
		{"newer sessions", "", `UPDATE serving_generation SET schema_version=3`, ErrSchemaAhead},
		{"unknown sessions version", "", `UPDATE serving_generation SET schema_version=0`, ErrUnknownSchema},
		{"sessions without the version row", "", `DELETE FROM serving_generation`, ErrUnknownSchema},
		{"sessions without checkpoints", "", `DROP TABLE source_domain_checkpoints`, ErrUnknownSchema},
		{"foreign sessions column", "", `ALTER TABLE source_domain_checkpoints ADD COLUMN extra TEXT`, ErrUnknownSchema},
		{"premature sessions layout", "", `CREATE TABLE inventory_containers(id TEXT)`, ErrUnknownSchema},
		{"core coverage without its version", `DELETE FROM serving_generation`, "", ErrUnknownSchema},
		{"core coverage already newer", `UPDATE serving_generation SET schema_version=2`, "", ErrUnknownSchema},
		{"newer core", `UPDATE schema_metadata SET version=99`, "", ErrSchemaAhead},
		{"sessions without a file format", "", "", ErrSessionStorageRefused},
		{"dangling head", `PRAGMA foreign_keys=OFF; UPDATE domain_coverage_heads SET inventory_id='absent'`, "", ErrUnknownSchema},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, core, sessions := oldServingPair(t)
			read := func() string { return databaseState(t, core) + databaseState(t, sessions) }
			if tc.core+tc.sessions == "" {
				sessions.Close()
				index := filepath.Join(root, "sessions.sqlite3")
				for _, suffix := range []string{"-wal", "-shm"} {
					_ = os.Remove(index + suffix)
				}
				if err := os.WriteFile(index, []byte("not a database"), 0o600); err != nil {
					t.Fatal(err)
				}
				read = func() string {
					data, err := os.ReadFile(index)
					if err != nil {
						t.Fatal(err)
					}
					return databaseState(t, core) + string(data)
				}
			}
			if tc.core != "" {
				ownershipExec(t, core, tc.core)
			}
			if tc.sessions != "" {
				ownershipExec(t, sessions, tc.sessions)
			}
			// Neither the damaged database nor the healthy one may change,
			// whichever is opened for writing.
			before := read()
			for name, open := range map[string]func() error{
				"migration": func() error { return MigrateState(ctx, root) },
				"core":      func() error { return closed(Open(ctx, root)) },
				"check":     func() error { return CheckStatePair(ctx, root) },
				"sessions": func() error {
					if tc.core != "" && tc.want != ErrSchemaAhead {
						return tc.want // Only its version makes a core refuse its peer.
					}
					return closed(OpenSessions(ctx, root))
				},
			} {
				err := open()
				if name == "check" && tc.name == "dangling head" {
					continue // Only the upgrade reads the rows.
				}
				if name == "sessions" && tc.core+tc.sessions == "" {
					if err == nil {
						t.Fatal("opened a session database without a file format")
					}
				} else if !errors.Is(err, tc.want) {
					t.Fatalf("%s: error %v, want %v", name, err, tc.want)
				}
				if read() != before {
					t.Fatalf("%s: a refused pair was changed", name)
				}
			}
		})
	}
}

func closed(db *Store, err error) error {
	if err != nil {
		return err
	}
	return db.Close()
}

// A current core says nothing about its layout until something asks. It must
// not let the session database follow it into half an upgrade.
func TestIncrementalIngestMigrationRefusesADamagedCurrentCore(t *testing.T) {
	root, core, sessions := servingTestStores(t)
	ownershipExec(t, sessions.DB, storetest.SessionStorage1)
	ownershipExec(t, core.DB, `UPDATE serving_generation SET schema_version=1`)
	before := databaseState(t, core.DB) + databaseState(t, sessions.DB)
	if err := MigrateState(t.Context(), root); !errors.Is(err, ErrUnknownSchema) {
		t.Fatalf("migration error %v", err)
	}
	if databaseState(t, core.DB)+databaseState(t, sessions.DB) != before {
		t.Fatal("a refused pair was changed")
	}
}

// A caller with a deadline waits for no lock beyond it, and each lock is still
// tried once after it.
func TestDeadlineBoundsEveryLockOfAnUpgrade(t *testing.T) {
	ctx := t.Context()
	usual := lockWait
	lockWait = time.Hour
	defer func() { lockWait = usual }()
	root, core, sessions := oldServingPair(t)
	before := databaseState(t, core) + databaseState(t, sessions)
	for name, acquire := range map[string]func(context.Context, string, time.Duration) (*Lock, error){"scan": AcquireScanLock, "state": AcquireLock} {
		lock, err := acquire(ctx, root, 0)
		if err != nil {
			t.Fatal(err)
		}
		for operation, run := range map[string]func(time.Time) error{
			"upgrade": func(deadline time.Time) error { return MigrateStateBefore(ctx, root, deadline) },
			"open":    func(deadline time.Time) error { return closed(OpenBefore(ctx, root, deadline)) },
		} {
			if name == "scan" && operation == "open" {
				continue // Opening takes the state lock only.
			}
			done := make(chan error, 1)
			go func() { done <- run(time.Now().Add(50 * time.Millisecond)) }()
			select {
			case err := <-done:
				if !errors.Is(err, ErrStateBusy) {
					t.Fatalf("%s with the %s lock held: %v", operation, name, err)
				}
			case <-time.After(time.Minute):
				t.Fatalf("the %s waited for the %s lock beyond its deadline", operation, name)
			}
		}
		if err := lock.Release(); err != nil {
			t.Fatal(err)
		}
	}
	if databaseState(t, core)+databaseState(t, sessions) != before {
		t.Fatal("an upgrade without its locks changed a database")
	}
	past := time.Now().Add(-time.Hour)
	if err := MigrateStateBefore(ctx, root, past); err != nil {
		t.Fatalf("upgrade with free locks after the deadline: %v", err)
	}
	db, err := OpenBefore(ctx, root, past)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if ownershipCount(t, db.DB, `PRAGMA busy_timeout`) != 0 {
		t.Fatal("the connection waits for other writers after the deadline")
	}
}

// Old states are upgraded only by an opener that may migrate the root. The
// generation read checks the answer, not the startup identity budget.
func TestIncrementalIngestMigrationNeverStartsFromReadsOrBackgroundOpens(t *testing.T) {
	ctx := t.Context()
	root, core, sessions := oldServingPair(t)
	before := databaseState(t, core) + databaseState(t, sessions)
	for name, open := range map[string]func(context.Context, string) (*Store, error){"core": OpenReadOnly, "sessions": OpenSessionsReadOnly} {
		reader, err := open(ctx, root)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		coverage, err := reader.ReadSourceCoverage(ctx)
		if err != nil || coverage.State != "complete" || coverage.Sources != 2 || coverage.Committed != 2 {
			t.Fatalf("%s: old coverage %+v, %v", name, coverage, err)
		}
		if storage, err := reader.StorageVersion(ctx); err != nil || storage != 1 {
			t.Fatalf("%s: storage %d, %v", name, storage, err)
		}
		reader.Close()
	}
	if existing, err := OpenExisting(ctx, root); !errors.Is(err, ErrMigrationRequired) || !errors.Is(err, ErrStateBusy) {
		if existing != nil {
			existing.Close()
		}
		t.Fatalf("background open: %v", err)
	}
	if generation, err := readServingGeneration(ctx, root, time.Minute); err != nil || generation.CoreSchema != 42 || generation.SessionSchema != 1 {
		t.Fatalf("old pair: %+v, %v", generation, err)
	}
	if after := databaseState(t, core) + databaseState(t, sessions); after != before {
		t.Fatal("a read changed the old state")
	}
}

// On a protected root a shared ownership session is not enough to upgrade the
// session index, whichever path opens it.
func TestSessionStorageUpgradeNeedsAdmission(t *testing.T) {
	ctx := t.Context()
	root, _, sessions := oldServingPair(t)
	// TestMain points the account home at a temporary directory.
	account := os.Getenv("AGENTDECK_ACCEPTANCE_ACCOUNT_HOME")
	if account == "" {
		t.Fatal("no isolated account")
	}
	protected := filepath.Join(account, ".agentdeck")
	if platform.StateMigrationAdmitted(protected) || !platform.StateMigrationAdmitted(root) {
		t.Fatal("the fixture does not tell the roots apart")
	}
	if err := admitSessionStorage(ctx, sessions, protected); !errors.Is(err, ErrMigrationRequired) {
		t.Fatalf("old index on a protected root: %v", err)
	}
	if err := admitSessionStorage(ctx, sessions, root); err != nil {
		t.Fatalf("old index on a custom root: %v", err)
	}
	if err := MigrateState(ctx, root); err != nil {
		t.Fatal(err)
	}
	if err := admitSessionStorage(ctx, sessions, protected); err != nil {
		t.Fatalf("current index on a protected root: %v", err)
	}
}

func TestNewerSessionStorageIsRefusedWithItsVersion(t *testing.T) {
	root, _, sessions := servingTestStores(t)
	ownershipExec(t, sessions.DB, `UPDATE serving_generation SET schema_version=3`)
	for name, open := range map[string]func(context.Context, string) (*Store, error){"read": OpenSessionsReadOnly, "write": OpenSessions} {
		index, err := open(t.Context(), root)
		if index != nil {
			index.Close()
		}
		var ahead *SchemaAhead
		if !errors.As(err, &ahead) || ahead.Stored != 3 || ahead.Supported != 2 {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

// A core that states schema 43 or a later one must have all of schema 43.
func TestIncrementalIngestSchemaRequiresItsTables(t *testing.T) {
	for name, statement := range map[string]string{
		"old coverage storage": `UPDATE schema_metadata SET version=44`,
		"no registrations":     `DROP TABLE logical_container_registrations`,
		"no lineage history":   `DROP TABLE logical_container_lineages`,
		"old storage version":  `UPDATE serving_generation SET schema_version=1`,
	} {
		t.Run(name, func(t *testing.T) {
			root, core, _ := oldServingPair(t)
			if name != "old coverage storage" {
				if err := MigrateState(t.Context(), root); err != nil {
					t.Fatal(err)
				}
			}
			ownershipExec(t, core, statement)
			for _, open := range []func(context.Context, string) (*Store, error){Open, OpenReadOnly} {
				if db, err := open(t.Context(), root); !errors.Is(err, ErrUnknownSchema) {
					if db != nil {
						db.Close()
					}
					t.Fatalf("damaged coverage schema: %v", err)
				}
			}
		})
	}
}

func TestStateMigrationPending(t *testing.T) {
	ctx := t.Context()
	check := func(t *testing.T, root string, want bool, ahead ...bool) {
		t.Helper()
		list := func() []string {
			entries, _ := os.ReadDir(root)
			names := []string{}
			for _, entry := range entries {
				names = append(names, entry.Name())
			}
			return names
		}
		before := list()
		start := time.Now()
		if got, err := StateMigrationPending(ctx, root); errors.Is(err, ErrSchemaAhead) != (len(ahead) != 0) || err != nil && len(ahead) == 0 || got != want {
			t.Fatalf("pending=%t, want %t: %v", got, want, err)
		}
		if after := list(); !reflect.DeepEqual(after, before) {
			t.Fatalf("the check changed the directory after %v: %v, want %v", time.Since(start), after, before)
		}
	}
	missing := filepath.Join(t.TempDir(), "missing")
	check(t, missing, false)
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("the check created the root: %v", err)
	}
	t.Run("current", func(t *testing.T) {
		root, core, sessions := servingTestStores(t)
		check(t, root, false)
		core.Close()
		sessions.Close()
		check(t, root, false)
	})
	for _, tc := range []struct {
		name, core, sessions string
		want                 bool
		ahead                []bool
	}{
		{"core only", storetest.CoreSchema42, "", true, nil},
		{"sessions only", "", storetest.SessionStorage1, true, nil},
		{"index before coverage", "", storetest.SessionStorage1 + `DROP TABLE source_domain_checkpoints; DROP TABLE domain_coverage_heads; DROP TABLE inventory_runs; DROP TABLE serving_generation`, true, nil},
		{"newer core", `UPDATE schema_metadata SET version=99`, storetest.SessionStorage1, false, []bool{true}},
		{"newer sessions", storetest.CoreSchema42, `UPDATE serving_generation SET schema_version=3`, false, []bool{true}},
		{"newer sessions beside a current core", "", `UPDATE serving_generation SET schema_version=3`, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, core, sessions := servingTestStores(t)
			for db, statement := range map[*Store]string{core: tc.core, sessions: tc.sessions} {
				if statement != "" {
					ownershipExec(t, db.DB, statement)
				}
			}
			check(t, root, tc.want, tc.ahead...)
			// The answer must not depend on a live WAL.
			core.Close()
			sessions.Close()
			check(t, root, tc.want, tc.ahead...)
		})
	}
	t.Run("absent index", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "state")
		openCoreAtVersion(t, root, SourceRowIdentitySchemaVersion)
		check(t, root, true)
		if err := MigrateState(ctx, root); err != nil {
			t.Fatal(err)
		}
		check(t, root, false)
		if _, err := os.Stat(filepath.Join(root, "sessions.sqlite3")); !os.IsNotExist(err) {
			t.Fatalf("the migration created a session index: %v", err)
		}
	})
}

// A watcher without the session domain must not open the session database of
// an upgraded pair, not even when the note of the upgrade was left behind.
func TestCoreMigrationPendingLeavesTheSessionDatabaseAlone(t *testing.T) {
	ctx := t.Context()
	pending := func(root string, want bool) {
		t.Helper()
		if got, err := CoreMigrationPending(ctx, root); err != nil || got != want {
			t.Fatalf("pending=%t, want %t: %v", got, want, err)
		}
	}
	root, _, _ := oldServingPair(t)
	pending(root, true)
	stopped := errors.New("stopped between the databases")
	migratedCore = func() error { return stopped }
	defer func() { migratedCore = func() error { return nil } }()
	if err := MigrateState(ctx, root); !errors.Is(err, stopped) {
		t.Fatal(err)
	}
	migratedCore = func() error { return nil }
	pending(root, true)
	// Files that changed are no proof: an interrupted upgrade changes them too.
	path := filepath.Join(root, "sessions.sqlite3")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime().Add(time.Hour), info.ModTime().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	pending(root, true)
	// The session upgrade commits and the program stops before it can remove
	// the note.
	if err := closed(OpenSessions(ctx, root)); err != nil {
		t.Fatal(err)
	}
	if note, err := sessionUpgradeNote(ctx, root); err != nil || note == "" {
		t.Fatalf("no note was left behind: %q, %v", note, err)
	}
	pending(root, false)
	if ready, err := StateMigrationPending(ctx, root); err != nil || ready {
		t.Fatalf("the finished pair is pending=%t: %v", ready, err)
	}

	current, core, sessions := servingTestStores(t)
	core.Close()
	sessions.Close()
	index := filepath.Join(current, "sessions.sqlite3")
	if err := os.WriteFile(index, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	pending(current, false)
	// With the note, an index that cannot be read leaves the question open.
	db, err := Open(ctx, current)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(db.SetSetting(ctx, sessionUpgradeSetting, "pending"), db.Close()); err != nil {
		t.Fatal(err)
	}
	if unknown, err := CoreMigrationPending(ctx, current); unknown || !errors.Is(err, ErrSessionStorageRefused) {
		t.Fatalf("an unreadable index is pending=%t: %v", unknown, err)
	}
	if err := os.Remove(index); err != nil {
		t.Fatal(err)
	}
	pending(current, false)

	old := filepath.Join(t.TempDir(), "state")
	openCoreAtVersion(t, old, SourceRowIdentitySchemaVersion)
	pending(old, true)
	if err := MigrateState(ctx, old); err != nil {
		t.Fatal(err)
	}
	if note, err := sessionUpgradeNote(ctx, old); err != nil || note != "" {
		t.Fatalf("an upgrade without a session index left a note: %q, %v", note, err)
	}
}

// A session index can be there before any core: older versions create it alone
// when a session command is the first one to run.
func TestCoreMigrationPendingWithoutACore(t *testing.T) {
	ctx := t.Context()
	files := func(root string) string {
		t.Helper()
		entries, err := os.ReadDir(root)
		if err != nil {
			t.Fatal(err)
		}
		var all string
		for _, entry := range entries {
			data, err := os.ReadFile(filepath.Join(root, entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			all += fmt.Sprintf("%s %x\n", entry.Name(), sha256.Sum256(data))
		}
		return all
	}
	// The first page of a core whose creation ended before its schema.
	header := filepath.Join(t.TempDir(), "header")
	db, err := sql.Open("sqlite", "file:"+header)
	if err != nil {
		t.Fatal(err)
	}
	ownershipExec(t, db, "PRAGMA journal_mode=WAL")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile(header)
	if err != nil || len(page) == 0 {
		t.Fatalf("%d bytes: %v", len(page), err)
	}
	for name, tc := range map[string]struct {
		index   string
		core    []byte
		want    bool
		refused error
	}{
		"older index":                  {index: storetest.SessionStorage1, want: true},
		"older index, empty core":      {index: storetest.SessionStorage1, core: []byte{}, want: true},
		"older index, unfinished core": {index: storetest.SessionStorage1, core: page, want: true},
		"older index, unreadable core": {index: storetest.SessionStorage1, core: []byte("not a database")},
		"current index":                {index: "SELECT 1"},
		"newer index":                  {index: "UPDATE serving_generation SET schema_version=3"},
		"damaged index":                {index: "DELETE FROM serving_generation", refused: ErrSessionStorageRefused},
		"no index":                     {},
		"no index, empty core":         {core: []byte{}},
	} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "state")
			if err := os.Mkdir(root, 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.index != "" {
				index, err := OpenSessions(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				ownershipExec(t, index.DB, tc.index)
				if err := index.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if tc.core != nil {
				if err := os.WriteFile(filepath.Join(root, "agentdeck.sqlite3"), tc.core, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			before := files(root)
			if got, err := CoreMigrationPending(ctx, root); got != tc.want || !errors.Is(err, tc.refused) {
				t.Fatalf("pending=%t, want %t: %v", got, tc.want, err)
			}
			if after := files(root); after != before {
				t.Fatalf("the look changed the state root:\n%s\nwas\n%s", after, before)
			}
			if !tc.want {
				return
			}
			// The upgrade creates the core first. If it ends there, the core
			// tells that the index still has to follow.
			stopped := errors.New("stopped between the databases")
			migratedCore = func() error { return stopped }
			defer func() { migratedCore = func() error { return nil } }()
			if err := MigrateState(ctx, root); !errors.Is(err, stopped) {
				t.Fatal(err)
			}
			if got, err := CoreMigrationPending(ctx, root); err != nil || !got {
				t.Fatalf("half an upgrade is pending=%t: %v", got, err)
			}
			migratedCore = func() error { return nil }
			if err := MigrateState(ctx, root); err != nil {
				t.Fatal(err)
			}
			if note, err := sessionUpgradeNote(ctx, root); err != nil || note != "" {
				t.Fatalf("the finished upgrade left a note: %q, %v", note, err)
			}
			if got, err := StateMigrationPending(ctx, root); err != nil || got {
				t.Fatalf("the finished pair is pending=%t: %v", got, err)
			}
		})
	}
}
