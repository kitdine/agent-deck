package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/kitdine/agent-deck/internal/platform"
)

// ServingStorageVersion is the layout of the coverage tables that both the
// core and the session database carry. Version 2 adds logical members and
// their containers; a version 1 writer cannot express either.
const ServingStorageVersion = 2

const (
	servingStorageV1 = 1
	// servingSchemaVersion is the migration that created the coverage tables.
	servingSchemaVersion = 31
)

var (
	// ErrMigrationRequired reports a state root whose databases must be
	// upgraded together before an ordinary writer may use them.
	ErrMigrationRequired = fmt.Errorf("%w: the state databases need an upgrade; close other AgentDeck programs and run agentdeck state migrate", ErrStateBusy)
	// errServingStorageMixed reports a pair where only one database was upgraded.
	errServingStorageMixed = fmt.Errorf("%w: only one state database is upgraded", ErrMigrationRequired)
)

// ServingGeneration is a committed vector, not a source cursor or a derived
// cache dirty bit. Revisions advance even while the computation cache is dirty.
type ServingGeneration struct {
	StateIdentity   string `json:"state_identity"`
	CoreEpoch       int64  `json:"core_epoch"`
	SessionEpoch    int64  `json:"session_epoch"`
	CoreSchema      int    `json:"core_schema"`
	SessionSchema   int    `json:"session_schema"`
	UsageRevision   int64  `json:"usage_revision"`
	SessionRevision int64  `json:"session_revision"`
}

// initializeServingStorage is migration 31. Its layout is fixed: migration 43
// upgrades it, also while a new database runs through every step.
func initializeServingStorage(ctx context.Context, tx *sql.Tx) error {
	if err := execStatements(ctx, tx, servingStorageV1Statements); err != nil {
		return err
	}
	return installServingRevisionTriggers(ctx, tx, coreServingRevisionTables())
}

func coreServingRevisionTables() []string {
	return append(append([]string{}, derivedSnapshotGenerationTables...), "settings", "quota_envelopes", "domain_coverage_heads", "source_domain_checkpoints")
}

var sessionServingRevisionTables = []string{"session_sources", "session_metadata", "session_exclusions", "domain_coverage_heads", "source_domain_checkpoints", "inventory_containers"}

func ensureSessionServingStorage(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Start with a write: a transaction that reads first cannot wait for
	// another opener's commit.
	if _, err = tx.ExecContext(ctx, `DELETE FROM session_sources WHERE 0`); err != nil {
		return err
	}
	version, err := servingStorageVersion(ctx, tx)
	if err != nil {
		return err
	}
	switch version {
	case 0:
		statements := append([]string{servingGenerationTable, `INSERT INTO serving_generation(singleton,schema_version,revision) VALUES (1,2,0)`, inventoryRunsTable, coverageHeadsTable}, servingStorageV2Statements...)
		err = execStatements(ctx, tx, append(statements, sessionLogicalStatements...))
	case servingStorageV1:
		if err = upgradeServingStorage(ctx, tx); err == nil {
			err = execStatements(ctx, tx, sessionLogicalStatements)
		}
	default:
		err = validateSessionLogicalStorage(ctx, tx)
	}
	if err != nil {
		return err
	}
	// session_documents is FTS5. Its content shadow table must carry no
	// trigger: any trigger there makes SQLite open a statement savepoint for
	// every FTS5 content write, and FTS5 then flushes its in-memory index and
	// merges segments on each one. The session package advances the revision
	// itself wherever it writes searchable text (session.MarkSearchTextChanged).
	for _, operation := range []string{"INSERT", "UPDATE", "DELETE"} {
		if _, err = tx.ExecContext(ctx, `DROP TRIGGER IF EXISTS serving_revision_session_documents_content_`+operation); err != nil {
			return err
		}
	}
	if err = installServingRevisionTriggers(ctx, tx, sessionServingRevisionTables); err != nil {
		return err
	}
	return tx.Commit()
}

const (
	servingGenerationTable = `CREATE TABLE serving_generation (singleton INTEGER PRIMARY KEY CHECK(singleton=1), schema_version INTEGER NOT NULL, revision INTEGER NOT NULL DEFAULT 0 CHECK(revision>=0))`
	inventoryRunsTable     = `CREATE TABLE inventory_runs (inventory_id TEXT PRIMARY KEY, epoch INTEGER NOT NULL, captured_at TEXT NOT NULL, source_count INTEGER NOT NULL CHECK(source_count>=0), state TEXT NOT NULL CHECK(state IN ('pending','complete','partial','paused','failed','update_pending')))`
	coverageHeadsTable     = `CREATE TABLE domain_coverage_heads (singleton INTEGER PRIMARY KEY CHECK(singleton=1), inventory_id TEXT NOT NULL REFERENCES inventory_runs(inventory_id))`
)

var servingStorageV1Statements = []string{
	servingGenerationTable,
	`INSERT INTO serving_generation(singleton,schema_version,revision) VALUES (1,1,0)`,
	inventoryRunsTable,
	`CREATE TABLE source_domain_checkpoints (inventory_id TEXT NOT NULL REFERENCES inventory_runs(inventory_id), source_path TEXT NOT NULL, identity TEXT NOT NULL, captured_end INTEGER NOT NULL CHECK(captured_end>=0), committed_end INTEGER NOT NULL DEFAULT 0 CHECK(committed_end>=0), state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','complete','failed')), PRIMARY KEY(inventory_id,source_path))`,
	coverageHeadsTable,
}

// servingStorageV2Statements adds the version 2 tables beside the unchanged
// run and head tables. A file member is bound by byte offsets, a logical
// member by a token that is only compared for equality; neither kind may
// carry the other's bound. A logical member belongs to one accepted container.
var servingStorageV2Statements = []string{
	`CREATE TABLE inventory_containers (
		inventory_id TEXT NOT NULL REFERENCES inventory_runs(inventory_id),
		client TEXT NOT NULL CHECK(client<>''),
		container_slot TEXT NOT NULL CHECK(container_slot<>''),
		format_id TEXT NOT NULL DEFAULT '',
		format_revision INTEGER NOT NULL DEFAULT 0,
		registration_version INTEGER NOT NULL CHECK(registration_version>=0),
		committed_version INTEGER NOT NULL DEFAULT 0 CHECK(committed_version>=0),
		lineage_state TEXT NOT NULL DEFAULT '' CHECK(lineage_state IN ('','observed_empty','first_admission','known_lineage')),
		lineage TEXT NOT NULL DEFAULT '',
		generation TEXT NOT NULL DEFAULT '',
		projection_digest TEXT NOT NULL DEFAULT '',
		member_count INTEGER NOT NULL DEFAULT 0 CHECK(member_count>=0),
		members_digest TEXT NOT NULL DEFAULT '',
		state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','admitted','complete','missing','unreadable','unproven')),
		PRIMARY KEY(inventory_id,client,container_slot))`,
	`CREATE TABLE source_domain_checkpoints (
		inventory_id TEXT NOT NULL REFERENCES inventory_runs(inventory_id),
		source_path TEXT NOT NULL,
		identity TEXT NOT NULL,
		captured_end INTEGER,
		committed_end INTEGER DEFAULT 0,
		state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','complete','failed')),
		bound_kind TEXT NOT NULL DEFAULT 'bytes' CHECK(bound_kind IN ('bytes','logical')),
		captured_token TEXT,
		committed_token TEXT,
		container_client TEXT,
		container_slot TEXT,
		PRIMARY KEY(inventory_id,source_path),
		FOREIGN KEY(inventory_id,container_client,container_slot) REFERENCES inventory_containers(inventory_id,client,container_slot),
		CHECK(CASE bound_kind
			WHEN 'bytes' THEN captured_end IS NOT NULL AND captured_end>=0 AND committed_end IS NOT NULL AND committed_end>=0
				AND captured_token IS NULL AND committed_token IS NULL AND container_client IS NULL AND container_slot IS NULL
			ELSE captured_end IS NULL AND committed_end IS NULL AND captured_token IS NOT NULL AND captured_token<>''
				AND (committed_token IS NULL OR committed_token=captured_token) AND (state<>'complete' OR committed_token IS NOT NULL)
				AND container_client IS NOT NULL AND container_slot IS NOT NULL END))`,
}

// sessionLogicalStatements exist only in the session database. Cursors of
// logical sources never share the file rows of session_sources, whose cleanup
// goes by path.
var sessionLogicalStatements = []string{
	`CREATE TABLE session_logical_cursors (
		source_key TEXT PRIMARY KEY,
		client TEXT NOT NULL CHECK(client<>''),
		source_kind TEXT NOT NULL CHECK(source_kind<>''),
		format_id TEXT NOT NULL CHECK(format_id<>''),
		revision INTEGER NOT NULL CHECK(revision>0),
		lineage TEXT NOT NULL CHECK(lineage<>''),
		committed_generation TEXT NOT NULL CHECK(committed_generation<>''),
		adapter_cursor TEXT NOT NULL CHECK(length(CAST(adapter_cursor AS BLOB))<=65536))`,
	`CREATE TABLE session_replay_pending (
		generation INTEGER PRIMARY KEY AUTOINCREMENT,
		client TEXT NOT NULL,
		domain TEXT NOT NULL CHECK(domain='session'),
		target_kind TEXT NOT NULL CHECK(target_kind IN ('source','session')),
		target_key TEXT NOT NULL,
		reasons TEXT NOT NULL,
		evidence_digest TEXT NOT NULL,
		completed_sources TEXT NOT NULL DEFAULT '[]',
		UNIQUE(client,domain,target_kind,target_key))`,
}

func execStatements(ctx context.Context, tx *sql.Tx, statements []string) error {
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

// The recognized layouts, as name, type, NOT NULL and primary key position.
var (
	servingSharedColumns = map[string]string{
		"serving_generation":    "singleton INTEGER 0 1,schema_version INTEGER 1 0,revision INTEGER 1 0",
		"inventory_runs":        "inventory_id TEXT 0 1,epoch INTEGER 1 0,captured_at TEXT 1 0,source_count INTEGER 1 0,state TEXT 1 0",
		"domain_coverage_heads": "singleton INTEGER 0 1,inventory_id TEXT 1 0",
	}
	servingCheckpointColumns = map[int]string{
		servingStorageV1: "inventory_id TEXT 1 1,source_path TEXT 1 2,identity TEXT 1 0,captured_end INTEGER 1 0,committed_end INTEGER 1 0,state TEXT 1 0",
		ServingStorageVersion: "inventory_id TEXT 1 1,source_path TEXT 1 2,identity TEXT 1 0,captured_end INTEGER 0 0,committed_end INTEGER 0 0,state TEXT 1 0," +
			"bound_kind TEXT 1 0,captured_token TEXT 0 0,committed_token TEXT 0 0,container_client TEXT 0 0,container_slot TEXT 0 0",
	}
	servingContainerColumns = "inventory_id TEXT 1 1,client TEXT 1 2,container_slot TEXT 1 3,format_id TEXT 1 0,format_revision INTEGER 1 0," +
		"registration_version INTEGER 1 0,committed_version INTEGER 1 0,lineage_state TEXT 1 0,lineage TEXT 1 0,generation TEXT 1 0," +
		"projection_digest TEXT 1 0,member_count INTEGER 1 0,members_digest TEXT 1 0,state TEXT 1 0"
	sessionLogicalColumns = map[string]string{
		"session_logical_cursors": "source_key TEXT 0 1,client TEXT 1 0,source_kind TEXT 1 0,format_id TEXT 1 0,revision INTEGER 1 0,lineage TEXT 1 0,committed_generation TEXT 1 0,adapter_cursor TEXT 1 0",
		"session_replay_pending":  "generation INTEGER 0 1,client TEXT 1 0,domain TEXT 1 0,target_kind TEXT 1 0,target_key TEXT 1 0,reasons TEXT 1 0,evidence_digest TEXT 1 0,completed_sources TEXT 1 0",
	}
)

func requireColumns(ctx context.Context, db sqliteRowQueryer, table, want string) error {
	var got string
	err := db.QueryRowContext(ctx, `SELECT coalesce(group_concat(name||' '||upper(type)||' '||[notnull]||' '||pk,','),'')
	  FROM (SELECT * FROM pragma_table_xinfo(?) ORDER BY cid)`, table).Scan(&got)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("%w: unrecognized %s layout", ErrUnknownSchema, table)
	}
	return nil
}

type snapshotBeginner interface {
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
}

// inReadSnapshot runs several reads on one state of the database, so an upgrade
// that another process commits meanwhile is seen entirely or not at all. Reads
// outside a transaction can take the version from before it and the layout from
// after it. The snapshot is released before it returns.
func inReadSnapshot(ctx context.Context, db snapshotBeginner, read func(sqliteRowQueryer) error) error {
	return inReadTransaction(ctx, db, func(tx *sql.Tx) error { return read(tx) })
}

// inReadTransaction also supports readers that iterate multiple rows.
func inReadTransaction(ctx context.Context, db snapshotBeginner, read func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return read(tx)
}

// servingStorageVersion returns the recorded version after checking that the
// tables have that version's layout. It returns 0 only when none of the tables
// exists, so a damaged database is never taken for one that predates them. The
// caller supplies a transaction: the version and the layout are separate reads.
func servingStorageVersion(ctx context.Context, db sqliteRowQueryer) (int, error) {
	var tables int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table'
	  AND name IN ('serving_generation','inventory_runs','source_domain_checkpoints','domain_coverage_heads','inventory_containers')`).Scan(&tables); err != nil || tables == 0 {
		return 0, err
	}
	if err := requireColumns(ctx, db, "serving_generation", servingSharedColumns["serving_generation"]); err != nil {
		return 0, err
	}
	var version sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT (SELECT schema_version FROM serving_generation WHERE singleton=1)`).Scan(&version); err != nil {
		return 0, err
	}
	if version.Int64 > ServingStorageVersion {
		return 0, &SchemaAhead{Stored: int(version.Int64), Supported: ServingStorageVersion}
	}
	checkpoints, known := servingCheckpointColumns[int(version.Int64)]
	if !known {
		return 0, fmt.Errorf("%w: serving storage version", ErrUnknownSchema)
	}
	for _, table := range []string{"inventory_runs", "domain_coverage_heads"} {
		if err := requireColumns(ctx, db, table, servingSharedColumns[table]); err != nil {
			return 0, err
		}
	}
	if err := requireColumns(ctx, db, "source_domain_checkpoints", checkpoints); err != nil {
		return 0, err
	}
	containers := ""
	if version.Int64 == ServingStorageVersion {
		containers = servingContainerColumns
	}
	return int(version.Int64), requireColumns(ctx, db, "inventory_containers", containers)
}

func validateSessionLogicalStorage(ctx context.Context, db sqliteRowQueryer) error {
	for table, columns := range sessionLogicalColumns {
		if err := requireColumns(ctx, db, table, columns); err != nil {
			return err
		}
	}
	return nil
}

// StorageVersion returns the coverage storage version of an open database, or 0
// for one that predates coverage. It fails for a damaged layout, for a core
// whose coverage storage contradicts its schema version, and with SchemaAhead
// for a newer layout.
func (s *Store) StorageVersion(ctx context.Context) (int, error) {
	var version, schema int
	err := inReadSnapshot(ctx, s.DB, func(db sqliteRowQueryer) (err error) {
		if version, err = servingStorageVersion(ctx, db); err != nil {
			return err
		}
		if !s.isSessionIndex() {
			return db.QueryRowContext(ctx, "SELECT version FROM schema_metadata").Scan(&schema)
		}
		if version == ServingStorageVersion {
			err = validateSessionLogicalStorage(ctx, db)
		}
		return err
	})
	if s.isSessionIndex() {
		return version, err
	}
	if err != nil {
		return 0, err
	}
	want := 0
	switch {
	case schema >= IncrementalIngestSchemaVersion:
		want = ServingStorageVersion
	case schema >= servingSchemaVersion:
		want = servingStorageV1
	}
	if version != want {
		return 0, fmt.Errorf("%w: core schema %d with serving storage %d", ErrUnknownSchema, schema, version)
	}
	return version, nil
}

// upgradeServingStorage moves version 1 rows into the byte branch of version 2
// inside the caller's transaction. Runs that an earlier process left pending
// keep their state, so the next scan reclaims them as before. The caller
// installs the revision triggers afterwards; the copy itself advances the
// revision once.
func upgradeServingStorage(ctx context.Context, tx *sql.Tx) error {
	version, err := servingStorageVersion(ctx, tx)
	if err != nil {
		return err
	}
	if version != servingStorageV1 {
		return fmt.Errorf("%w: serving storage version %d cannot be upgraded", ErrUnknownSchema, version)
	}
	const previous = "source_domain_checkpoints_v1"
	if _, err := tx.ExecContext(ctx, `ALTER TABLE source_domain_checkpoints RENAME TO `+previous); err != nil {
		return err
	}
	if err := execStatements(ctx, tx, servingStorageV2Statements); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO source_domain_checkpoints(inventory_id,source_path,identity,captured_end,committed_end,state)
	  SELECT inventory_id,source_path,identity,captured_end,committed_end,state FROM `+previous+` ORDER BY rowid`); err != nil {
		return err
	}
	var intact bool
	if err := tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM source_domain_checkpoints)=(SELECT count(*) FROM `+previous+`)
	  AND NOT EXISTS(SELECT 1 FROM `+previous+` o LEFT JOIN source_domain_checkpoints n USING(inventory_id,source_path)
	    WHERE n.bound_kind IS NOT 'bytes' OR n.identity IS NOT o.identity OR n.captured_end IS NOT o.captured_end
	      OR n.committed_end IS NOT o.committed_end OR n.state IS NOT o.state)`).Scan(&intact); err != nil {
		return err
	}
	if !intact {
		return errors.New("coverage rows changed during the serving storage upgrade")
	}
	// The table's version 1 triggers go with it.
	if _, err := tx.ExecContext(ctx, `DROP TABLE `+previous); err != nil {
		return err
	}
	for _, table := range []string{"source_domain_checkpoints", "domain_coverage_heads"} {
		var broken bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_foreign_key_check(?))`, table).Scan(&broken); err != nil {
			return err
		}
		if broken {
			return fmt.Errorf("%w: %s refers to a missing inventory", ErrUnknownSchema, table)
		}
	}
	return requireOneRow(tx.ExecContext(ctx, `UPDATE serving_generation SET schema_version=?,revision=revision+1 WHERE singleton=1 AND schema_version=?`, ServingStorageVersion, servingStorageV1))
}

// requireOneRow turns a conditional write that did not hit exactly one row
// into an error, so the caller's transaction rolls back.
func requireOneRow(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed != 1 {
		return ErrCoverageConflict
	}
	return nil
}

// migrateIncrementalIngest is migration 43. It upgrades the core coverage
// storage and adds the registry of logical containers.
func migrateIncrementalIngest(ctx context.Context, tx *sql.Tx) error {
	if err := upgradeServingStorage(ctx, tx); err != nil {
		return err
	}
	if err := execStatements(ctx, tx, containerRegistryStatements); err != nil {
		return err
	}
	return installServingRevisionTriggers(ctx, tx, []string{"source_domain_checkpoints", "inventory_containers"})
}

// sessionUpgradeSetting is stored when a core is upgraded or created beside a
// session index, and removed once both databases are known current. A command
// that must not open the session database, such as "watch --domains usage",
// learns from it that it has to look once; see CoreMigrationPending.
const sessionUpgradeSetting = "state.session_storage_upgrade"

func noteSessionUpgrade(ctx context.Context, tx *sql.Tx) error {
	var path string
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(file,'') FROM pragma_database_list WHERE name='main'`).Scan(&path); err != nil {
		return err
	}
	if path == "" || !hasContent(filepath.Join(filepath.Dir(path), "sessions.sqlite3")) {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,'pending') ON CONFLICT(key) DO UPDATE SET value=excluded.value`, sessionUpgradeSetting)
	return err
}

func installServingRevisionTriggers(ctx context.Context, tx *sql.Tx, tables []string) error {
	for _, table := range tables {
		for _, operation := range []string{"INSERT", "UPDATE", "DELETE"} {
			statement := fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS serving_revision_%s_%s AFTER %s ON %s BEGIN UPDATE serving_generation SET revision=revision+1 WHERE singleton=1; END`, table, operation, operation, table)
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
			if table == "usage_source_files" || table == "usage_events" || table == "usage_work_signals" || table == "session_sources" || table == "session_metadata" {
				statement = fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS source_coverage_pending_%s_%s AFTER %s ON %s BEGIN UPDATE inventory_runs SET state='update_pending' WHERE inventory_id=(SELECT inventory_id FROM domain_coverage_heads WHERE singleton=1) AND state='complete'; END`, table, operation, operation, table)
				if _, err := tx.ExecContext(ctx, statement); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// servingIdentityBudget is the global startup identity deadline: App restore
// and serving publication treat an identity check that misses it as identity
// unknown.
const servingIdentityBudget = 200 * time.Millisecond

type servingIdentityBudgetKey struct{}

// WithServingIdentityBudget overrides the startup identity budget for reads
// within ctx. Tests use it to exercise real reads independently of host load.
// A caller's earlier deadline still takes precedence.
func WithServingIdentityBudget(ctx context.Context, budget time.Duration) context.Context {
	return context.WithValue(ctx, servingIdentityBudgetKey{}, budget)
}

func servingIdentityReadBudget(ctx context.Context) time.Duration {
	if budget, ok := ctx.Value(servingIdentityBudgetKey{}).(time.Duration); ok {
		return budget
	}
	return servingIdentityBudget
}

// ServingGenerationReader borrows process-owned read-only pools for the two
// identity observations. Generation values are never cached. The reader itself
// is request-local, not shared concurrently, and owns one deadline fixed when
// it is opened.
type ServingGenerationReader struct {
	ctx                          context.Context
	cancel                       context.CancelFunc
	root, identity               string
	paths                        map[string]*syscall.Stat_t
	core, sessions               *sql.DB
	releaseCore, releaseSessions func() error
}

// OpenServingGenerationReader opens a reader under the startup identity budget.
func OpenServingGenerationReader(ctx context.Context, stateRoot string) (*ServingGenerationReader, error) {
	return openServingGenerationReader(ctx, stateRoot, servingIdentityReadBudget(ctx))
}

// budget never extends the caller's deadline or outlives its cancellation.
func openServingGenerationReader(ctx context.Context, stateRoot string, budget time.Duration) (*ServingGenerationReader, error) {
	stateRoot, err := platform.GuardStateRoot(stateRoot)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	success := false
	defer func() {
		if !success {
			cancel()
		}
	}()
	root := stateRoot
	rootInfo, err := privateServingPath(root, true)
	if err != nil {
		return nil, err
	}
	corePath, sessionPath := filepath.Join(root, "agentdeck.sqlite3"), filepath.Join(root, "sessions.sqlite3")
	coreInfo, err := privateServingPath(corePath, false)
	if err != nil {
		return nil, err
	}
	sessionInfo, err := privateServingPath(sessionPath, false)
	if err != nil {
		return nil, err
	}
	identity := fmt.Sprintf("%s:%d:%d:%d:%d:%d:%d", root, rootInfo.Dev, rootInfo.Ino, coreInfo.Dev, coreInfo.Ino, sessionInfo.Dev, sessionInfo.Ino)
	digest := sha256.Sum256([]byte(identity))
	identityValue := hex.EncodeToString(digest[:])
	core, release, err := acquireReadOnlySQL(ctx, corePath, "identity")
	if err != nil {
		return nil, err
	}

	success = true
	return &ServingGenerationReader{ctx: ctx, cancel: cancel, root: root, identity: identityValue,
		paths: map[string]*syscall.Stat_t{root: rootInfo, corePath: coreInfo, sessionPath: sessionInfo}, core: core, releaseCore: release}, nil
}

func (r *ServingGenerationReader) Close() {
	r.cancel()
	if r.releaseSessions != nil {
		_ = r.releaseSessions()
	}
	_ = r.releaseCore()
}

func (r *ServingGenerationReader) Read() (ServingGeneration, error) {
	ctx := r.ctx
	if err := ctx.Err(); err != nil {
		return ServingGeneration{}, err
	}
	result := ServingGeneration{StateIdentity: r.identity}
	var err error
	var coreStorage int
	err = r.core.QueryRowContext(ctx, `SELECT d.epoch,s.version,g.schema_version,g.revision FROM derived_snapshot_generation d JOIN schema_metadata s ON s.singleton=d.singleton JOIN serving_generation g ON g.singleton=d.singleton WHERE d.singleton=1`).Scan(&result.CoreEpoch, &result.CoreSchema, &coreStorage, &result.UsageRevision)
	if err != nil {
		return ServingGeneration{}, err
	}
	if result.CoreSchema > CurrentSchemaVersion {
		return ServingGeneration{}, &SchemaAhead{Stored: result.CoreSchema, Supported: CurrentSchemaVersion}
	}
	if r.sessions == nil {
		r.sessions, r.releaseSessions, err = acquireReadOnlySQL(ctx, filepath.Join(r.root, "sessions.sqlite3"), "identity")
		if err != nil {
			return ServingGeneration{}, err
		}
	}
	err = r.sessions.QueryRowContext(ctx, `SELECT e.epoch,g.schema_version,g.revision FROM session_index_generation e JOIN serving_generation g ON g.singleton=e.singleton WHERE e.singleton=1`).Scan(&result.SessionEpoch, &result.SessionSchema, &result.SessionRevision)
	if err != nil {
		return ServingGeneration{}, err
	}
	if err := checkSchemaAhead(max(coreStorage, result.SessionSchema), ServingStorageVersion); err != nil {
		return ServingGeneration{}, err
	}
	wantStorage := servingStorageV1
	if result.CoreSchema >= IncrementalIngestSchemaVersion {
		wantStorage = ServingStorageVersion
	}
	if result.CoreEpoch <= 0 || result.SessionEpoch <= 0 || coreStorage != wantStorage || result.SessionSchema < servingStorageV1 {
		return ServingGeneration{}, errors.New("invalid serving generation")
	}
	// A matching version 1 pair stays readable for inspection. Its callers
	// must compare SessionSchema before they publish or reuse a snapshot.
	if result.SessionSchema != coreStorage {
		return ServingGeneration{}, errServingStorageMixed
	}
	// A replacement during the read must not validate a file from the old DB.
	for path, original := range r.paths {
		current, checkErr := privateServingPath(path, path == r.root)
		if checkErr != nil || current.Dev != original.Dev || current.Ino != original.Ino {
			return ServingGeneration{}, errors.New("serving state changed during identity read")
		}
	}

	return result, nil
}

// ReadServingGeneration never creates, migrates, scans, or takes a writer lock.
// It is the identity check, bounded by the startup identity budget.
func ReadServingGeneration(ctx context.Context, stateRoot string) (ServingGeneration, error) {
	return readServingGeneration(ctx, stateRoot, servingIdentityReadBudget(ctx))
}

// VerifyServingGenerationBudget bounds one VerifyServingGeneration call: the
// ordinary read-only busy timeout of the reads it verifies.
const VerifyServingGenerationBudget = readOnlyBusyTimeout

// VerifyServingGeneration is ReadServingGeneration for a request that has
// already read its data through ordinary read-only stores and now checks that
// the vector did not move. It is one more read of that request, so it is
// bounded like the reads it verifies (VerifyServingGenerationBudget) rather
// than by the startup identity budget, and never longer than the caller's own
// deadline. Lock waits keep the identity profile's short busy timeout;
// missing, unsafe, replaced, corrupt or newer state fails exactly as
// ReadServingGeneration does.
func VerifyServingGeneration(ctx context.Context, stateRoot string) (ServingGeneration, error) {
	return readServingGeneration(ctx, stateRoot, VerifyServingGenerationBudget)
}

func readServingGeneration(ctx context.Context, stateRoot string, budget time.Duration) (ServingGeneration, error) {
	reader, err := openServingGenerationReader(ctx, stateRoot, budget)
	if err != nil {
		return ServingGeneration{}, err
	}
	defer reader.Close()
	return reader.Read()
}

func privateServingPath(path string, directory bool) (*syscall.Stat_t, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	mode := os.FileMode(0600)
	if directory {
		mode = 0700
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Getuid()) || info.Mode().Perm() != mode || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || info.IsDir() != directory || (!directory && !info.Mode().IsRegular()) {
		return nil, errors.New("invalid private serving path")
	}
	return stat, nil
}
