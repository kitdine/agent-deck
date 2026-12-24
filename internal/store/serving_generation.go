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

const ServingStorageVersion = 1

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

func initializeServingStorage(ctx context.Context, tx *sql.Tx) error {
	if err := createServingStorage(ctx, tx); err != nil {
		return err
	}
	tables := append(append([]string{}, derivedSnapshotGenerationTables...), "settings", "quota_envelopes", "domain_coverage_heads", "source_domain_checkpoints")
	return installServingRevisionTriggers(ctx, tx, tables)
}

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
	if err = createServingStorage(ctx, tx); err != nil {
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
	if err = installServingRevisionTriggers(ctx, tx, []string{"session_sources", "session_metadata", "session_exclusions", "domain_coverage_heads", "source_domain_checkpoints"}); err != nil {
		return err
	}
	return tx.Commit()
}

func createServingStorage(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS serving_generation (singleton INTEGER PRIMARY KEY CHECK(singleton=1), schema_version INTEGER NOT NULL, revision INTEGER NOT NULL DEFAULT 0 CHECK(revision>=0))`,
		`INSERT OR IGNORE INTO serving_generation(singleton,schema_version,revision) VALUES (1,1,0)`,
		`CREATE TABLE IF NOT EXISTS inventory_runs (inventory_id TEXT PRIMARY KEY, epoch INTEGER NOT NULL, captured_at TEXT NOT NULL, source_count INTEGER NOT NULL CHECK(source_count>=0), state TEXT NOT NULL CHECK(state IN ('pending','complete','partial','paused','failed','update_pending')))`,
		`CREATE TABLE IF NOT EXISTS source_domain_checkpoints (inventory_id TEXT NOT NULL REFERENCES inventory_runs(inventory_id), source_path TEXT NOT NULL, identity TEXT NOT NULL, captured_end INTEGER NOT NULL CHECK(captured_end>=0), committed_end INTEGER NOT NULL DEFAULT 0 CHECK(committed_end>=0), state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','complete','failed')), PRIMARY KEY(inventory_id,source_path))`,
		`CREATE TABLE IF NOT EXISTS domain_coverage_heads (singleton INTEGER PRIMARY KEY CHECK(singleton=1), inventory_id TEXT NOT NULL REFERENCES inventory_runs(inventory_id))`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	var version int
	if err := tx.QueryRowContext(ctx, `SELECT schema_version FROM serving_generation WHERE singleton=1`).Scan(&version); err != nil {
		return err
	}
	if version != ServingStorageVersion {
		return errors.New("unsupported serving storage version")
	}
	return nil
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
	err = r.core.QueryRowContext(ctx, `SELECT d.epoch,s.version,g.revision FROM derived_snapshot_generation d JOIN schema_metadata s ON s.singleton=d.singleton JOIN serving_generation g ON g.singleton=d.singleton WHERE d.singleton=1`).Scan(&result.CoreEpoch, &result.CoreSchema, &result.UsageRevision)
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
	if result.CoreEpoch <= 0 || result.SessionEpoch <= 0 || result.SessionSchema != ServingStorageVersion {
		return ServingGeneration{}, errors.New("invalid serving generation")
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
