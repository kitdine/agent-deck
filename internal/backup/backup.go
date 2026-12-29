// Package backup creates and restores encrypted portable AgentDeck archives.
package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"time"

	"filippo.io/age"

	"github.com/kitdine/agent-deck/internal/credentialvault"
	"github.com/kitdine/agent-deck/internal/errdefs"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
)

const (
	ManifestSchemaVersion = 1
	CodeArchiveNotFound   = "backup_not_found"
	CodeArchiveUnreadable = "backup_unreadable"
	manifestName          = "manifest.json"
	coreName              = "agentdeck.sqlite3"
	credentialsName       = "credentials.json"
	sessionsName          = "sessions.sqlite3"
)

var (
	ErrInvalidArchive    = errors.New("invalid_backup")
	ErrTargetNotEmpty    = errors.New("restore_target_not_empty")
	ErrDestinationExists = errors.New("backup_exists")

	initializeRestoreCredentialKey = func(ctx context.Context, vault *credentialvault.Vault) (bool, error) {
		return vault.InitializeNew(ctx)
	}
)

type Entry struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type Manifest struct {
	SchemaVersion    int            `json:"schema_version"`
	AgentDeckVersion string         `json:"agentdeck_version"`
	CreatedAt        time.Time      `json:"created_at"`
	SourcePlatform   string         `json:"source_platform"`
	DatabaseSchemas  map[string]int `json:"database_schemas"`
	Included         []string       `json:"included"`
	Entries          []Entry        `json:"entries"`
}

type FileInfo struct {
	Path       string    `json:"path"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
}

type Credential struct {
	Reference string `json:"reference"`
	Value     string `json:"value"`
}

type Service struct {
	Core              *store.Store
	StateRoot         string
	Vault             CredentialVault
	Version           string
	Now               func() time.Time
	AfterCoreSnapshot func()
}

type CredentialVault interface {
	Seal(context.Context, string, string) (credentialvault.Sealed, error)
	Open(context.Context, string, credentialvault.Sealed) (string, error)
}

func (s Service) Create(ctx context.Context, destination, passphrase string, includeSessions bool) (Manifest, error) {
	root, err := platform.GuardStateRoot(s.StateRoot)
	if err != nil {
		return Manifest{}, err
	}
	s.StateRoot = root
	if s.Core == nil || s.Vault == nil || passphrase == "" {
		return Manifest{}, fmt.Errorf("%w: missing backup input", ErrInvalidArchive)
	}
	staging, err := os.MkdirTemp("", "agentdeck-backup-")
	if err != nil {
		return Manifest{}, err
	}
	defer os.RemoveAll(staging)
	if err = os.Chmod(staging, platform.DirectoryMode); err != nil {
		return Manifest{}, err
	}
	coreSnapshot := filepath.Join(staging, coreName)
	if err = s.Core.Backup(ctx, coreSnapshot); err != nil {
		return Manifest{}, fmt.Errorf("snapshot core database: %w", err)
	}
	if s.AfterCoreSnapshot != nil {
		s.AfterCoreSnapshot()
	}
	// Only the private snapshot is cleaned; the live core is never written.
	entries := make(map[string][]byte)
	if entries[coreName], err = portableSnapshot(ctx, coreSnapshot, dropLocalCoreFacts); err != nil {
		return Manifest{}, fmt.Errorf("prepare core snapshot: %w", err)
	}
	snapshot, err := store.OpenReadOnly(ctx, staging)
	if err != nil {
		return Manifest{}, fmt.Errorf("open core snapshot: %w", err)
	}
	credentials, credentialErr := s.credentials(ctx, snapshot)
	version, versionErr := snapshot.SchemaVersion(ctx)
	closeErr := snapshot.Close()
	if credentialErr != nil {
		return Manifest{}, credentialErr
	}
	if versionErr != nil {
		return Manifest{}, versionErr
	}
	if closeErr != nil {
		return Manifest{}, closeErr
	}
	entries[credentialsName] = credentials
	var sessionVersion int
	if includeSessions {
		source := filepath.Join(s.StateRoot, sessionsName)
		if _, statErr := os.Stat(source); statErr == nil {
			snapshot := filepath.Join(staging, sessionsName)
			if err = store.BackupSQLiteFile(ctx, source, snapshot); err != nil {
				return Manifest{}, fmt.Errorf("snapshot session database: %w", err)
			}
			if sessionVersion, err = validateDatabasePair(ctx, staging); err != nil {
				return Manifest{}, fmt.Errorf("snapshot session database: %w", err)
			}
			if entries[sessionsName], err = portableSnapshot(ctx, snapshot, session.DropLocalFacts); err != nil {
				return Manifest{}, fmt.Errorf("snapshot session database: %w", err)
			}
		} else if !errors.Is(statErr, fs.ErrNotExist) {
			return Manifest{}, statErr
		}
	}

	manifest := Manifest{
		SchemaVersion:    ManifestSchemaVersion,
		AgentDeckVersion: s.Version,
		CreatedAt:        s.now(),
		SourcePlatform:   runtime.GOOS + "/" + runtime.GOARCH,
		DatabaseSchemas:  map[string]int{coreName: version},
		Included:         sortedKeys(entries),
	}
	if _, included := entries[sessionsName]; included {
		manifest.DatabaseSchemas[sessionsName] = sessionVersion
	}
	for _, name := range manifest.Included {
		digest := sha256.Sum256(entries[name])
		manifest.Entries = append(manifest.Entries, Entry{Name: name, Size: int64(len(entries[name])), SHA256: hex.EncodeToString(digest[:])})
	}
	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		return Manifest{}, err
	}
	entries[manifestName] = manifestBytes
	if err = writeEncrypted(destination, passphrase, entries, manifest.CreatedAt); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

// originNonPortableTables hold session-origin state that is not a portable
// fact: automatic classifications, adapter evidence and run summaries are
// rebuilt from local sources, and mutation receipts only answer retries of
// requests made against the source machine. origin_preferences and
// origin_overrides are the user's own choices and are the only origin tables an
// archive carries.
var originNonPortableTables = []string{"origin_mutations", "session_origins", "origin_evidence", "origin_adapter_runs"}

const quotaSampleTable = "quota_session_samples"

var localQuotaTables = []string{
	"quota_windows_v2", "quota_envelopes_v2", "quota_identities", "quota_alert_notices_v2",
	quotaSampleTable, "quota_antigravity_samples", "quota_display_state",
	"quota_windows", "quota_envelopes", "quota_alert_notices",
}

const localQuotaSetting = "key GLOB 'quota.statusline*'"

func portableTableExists(ctx context.Context, conn *sql.Conn, table string) (bool, error) {
	var present bool
	err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name=?)`, table).Scan(&present)
	return present, err
}

func deleteExistingTableRows(ctx context.Context, conn *sql.Conn, tables []string) ([]string, error) {
	var cleared []string
	for _, table := range tables {
		present, err := portableTableExists(ctx, conn, table)
		if err != nil {
			return nil, err
		}
		if present {
			if _, err := conn.ExecContext(ctx, "DELETE FROM "+table); err != nil {
				return nil, err
			}
			cleared = append(cleared, table)
		}
	}
	return cleared, nil
}

// clearLocalQuotaState runs inside the cleanup transaction on either side of
// the archive. The same rules apply to live quota and legacy table names.
func clearLocalQuotaState(ctx context.Context, conn *sql.Conn) error {
	tables, err := deleteExistingTableRows(ctx, conn, localQuotaTables)
	if err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, "DELETE FROM settings WHERE "+localQuotaSetting); err != nil {
		return err
	}
	if present, err := portableTableExists(ctx, conn, "quota_cycle"); err != nil {
		return err
	} else if present {
		if _, err := conn.ExecContext(ctx, "UPDATE quota_cycle SET seq=0,revalidate_seq=0"); err != nil {
			return err
		}
	}
	for _, table := range tables {
		var remains bool
		if err := conn.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+table+")").Scan(&remains); err != nil {
			return err
		}
		if remains {
			return fmt.Errorf("incomplete local quota cleanup: %s", table)
		}
	}
	var consentRemains bool
	if err := conn.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM settings WHERE "+localQuotaSetting+")").Scan(&consentRemains); err != nil {
		return err
	}
	if consentRemains {
		return errors.New("incomplete local quota cleanup: StatusLine settings")
	}
	return nil
}

// portableSnapshot runs only on private copies.
func portableSnapshot(ctx context.Context, path string, exportCleanup func(context.Context, *sql.DB) error) ([]byte, error) {
	if err := cleanSnapshot(ctx, path, exportCleanup); err != nil {
		return nil, err
	}
	return compactSnapshot(ctx, path)
}

func withSnapshot(path string, use func(*sql.DB) error) (err error) {
	database, err := sql.Open("sqlite", "file:"+path+"?mode=rw")
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := database.Close(); err == nil {
			err = closeErr
		}
	}()
	database.SetMaxOpenConns(1)
	return use(database)
}

// cleanSnapshot removes machine-local evidence from a private copy. Restore
// must do its own scrub: an authenticated archive can still carry live proofs.
func cleanSnapshot(ctx context.Context, path string, exportCleanup func(context.Context, *sql.DB) error) error {
	return withSnapshot(path, func(database *sql.DB) error {
		// Check before rewriting any pages. SQLite's read-only integrity_check
		// can miss CHECK violations that the writable private copy reports.
		var integrity string
		if err := database.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
			return fmt.Errorf("%w: database integrity", ErrInvalidArchive)
		}
		if _, err := database.ExecContext(ctx, "PRAGMA secure_delete=ON"); err != nil {
			return err
		}
		if exportCleanup != nil {
			if err := exportCleanup(ctx, database); err != nil {
				return err
			}
		}
		if filepath.Base(path) == sessionsName {
			return clearSnapshotProofs(ctx, database, "session_sources")
		}
		if err := clearSnapshotProofs(ctx, database, "usage_source_files"); err != nil {
			return err
		}
		if err := clearContainerProofs(ctx, database); err != nil {
			return err
		}
		if err := clearHistorySweeps(ctx, database); err != nil {
			return err
		}
		return validatePortableUsageEvidence(ctx, database)
	})
}

// compactSnapshot returns the live pages of a private copy, so an archive or
// a new state root never carries obsolete page bytes.
func compactSnapshot(ctx context.Context, path string) ([]byte, error) {
	compactPath := path + ".compact"
	defer os.Remove(compactPath)
	if err := withSnapshot(path, func(database *sql.DB) error {
		var busy, logFrames, checkpointed int
		if err := database.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &checkpointed); err != nil {
			return err
		}
		if busy != 0 {
			return errors.New("snapshot checkpoint did not complete")
		}
		_, err := database.ExecContext(ctx, "VACUUM INTO ?", compactPath)
		return err
	}); err != nil {
		return nil, err
	}
	if err := validateCompactedSnapshot(ctx, compactPath); err != nil {
		return nil, err
	}
	return os.ReadFile(compactPath)
}

// clearContainerProofs drops the file identities that proved logical
// containers on the source machine. The registrations, the lineage history,
// the adapters' own evidence and the last observation stay, so a restored
// container is recognized once it has been proven again.
func clearContainerProofs(ctx context.Context, database *sql.DB) error {
	var present bool
	if err := database.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='logical_container_registrations')`).Scan(&present); err != nil || !present {
		return err
	}
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, statement := range []string{
		`UPDATE logical_container_registrations SET object_proof=X'',availability='unproven'`,
		`UPDATE logical_container_lineages SET object_proof=X''`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	// Both rows are written by one transaction, so a difference is damage.
	var unknown bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM logical_container_registrations r WHERE r.lineage<>''
	  AND NOT EXISTS(SELECT 1 FROM logical_container_lineages l WHERE l.client=r.client AND l.lineage=r.lineage))`).Scan(&unknown); err != nil {
		return err
	}
	if unknown {
		return fmt.Errorf("%w: container lineage", ErrInvalidArchive)
	}
	return tx.Commit()
}

// clearHistorySweeps drops what only a scan on the source machine can go on
// with: the slot's sweep and its object, every member's position and receipts,
// and staged rows no current pointer published. The state root that gets the
// snapshot starts a new sweep without a prior and reads each member from the
// start. That also protects the pending evidence, whose sweep is cleared as
// well: a range continued from an archived position would take every wait for
// one that its own sweep did not find again. What stays is a cache: counted
// facts, undated records, projects with their times, the last published
// projection and the times of the last observations.
func clearHistorySweeps(ctx context.Context, database *sql.DB) error {
	var present bool
	if err := database.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='opencode_session_state')`).Scan(&present); err != nil || !present {
		return err
	}
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A page commits a session's state with its lineage, and a record with its
	// session's state, so a difference is damage.
	var unknown bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM opencode_session_state s WHERE NOT EXISTS(
	    SELECT 1 FROM logical_container_lineages l WHERE l.client='opencode'
	      AND substr(s.source_key,1,length(l.lineage)+21)='opencode:db-session:'||l.lineage||':'))
	  OR EXISTS(SELECT 1 FROM opencode_record_state r WHERE NOT EXISTS(SELECT 1 FROM opencode_session_state s WHERE s.source_key=r.source_key))`).Scan(&unknown); err != nil {
		return err
	}
	if unknown {
		return fmt.Errorf("%w: session history state", ErrInvalidArchive)
	}
	for _, statement := range []string{
		`UPDATE logical_container_registrations SET history_sweep_id=NULL,history_source_object=NULL`,
		`UPDATE opencode_session_state SET history_sweep_id='',history_after='',history_upper='',history_done=0,history_resume_digest='',head_evidence='{}'`,
		`DELETE FROM opencode_record_state WHERE generation>0
		   AND generation<>(SELECT s.current_generation FROM opencode_session_state s WHERE s.source_key=opencode_record_state.source_key)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Portable snapshots keep usage facts and confirmed mappings. A local
// capture generation cannot certify a pending candidate on another machine.
func validatePortableUsageEvidence(ctx context.Context, database *sql.DB) error {
	var present bool
	if err := database.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master
	  WHERE type='table' AND name='usage_correction_evidence')`).Scan(&present); err != nil || !present {
		return err
	}
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var invalid bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
	  SELECT 1 FROM usage_correction_evidence p WHERE
	    p.client NOT IN ('codex','claude','antigravity','opencode')
	    OR (p.kind='alias' AND (p.evidence_key='' OR p.canonical_key='' OR p.evidence_key=p.canonical_key
	      OR NOT EXISTS(SELECT 1 FROM usage_events e WHERE e.event_key=p.canonical_key AND e.client=p.client)
	      OR EXISTS(SELECT 1 FROM usage_correction_evidence a
	        WHERE a.client=p.client AND a.kind='alias' AND a.evidence_key=p.canonical_key)))
	    OR (p.kind='detached' AND NOT EXISTS(
	      SELECT 1 FROM usage_events e WHERE e.event_key=p.evidence_key AND e.client=p.client))
	    OR (p.kind='pending' AND (json_type(p.old_keys) IS NOT 'array' OR json_type(p.candidate_json) IS NOT 'object'
	      OR EXISTS(SELECT 1 FROM json_each(p.old_keys) k WHERE k.type<>'text' OR k.value='' OR NOT EXISTS(
	        SELECT 1 FROM usage_events e WHERE e.event_key=k.value AND e.client=p.client
	        UNION ALL SELECT 1 FROM usage_correction_evidence a
	          WHERE a.client=p.client AND a.kind='alias' AND a.evidence_key=k.value))))
	)`).Scan(&invalid); err != nil {
		return fmt.Errorf("%w: invalid usage evidence: %v", ErrInvalidArchive, err)
	}
	if invalid {
		return fmt.Errorf("%w: usage evidence references", ErrInvalidArchive)
	}
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
	  SELECT 1 FROM usage_replay_pending p WHERE
	    typeof(p.client)<>'text' OR p.client NOT IN ('codex','claude','antigravity','opencode')
	    OR p.domain<>'usage' OR p.target_kind NOT IN ('source','session')
	    OR typeof(p.target_key)<>'text' OR p.target_key=''
	    OR json_type(p.reasons) IS NOT 'array' OR json_array_length(p.reasons)=0
	    OR json_type(p.completed_sources) IS NOT 'array'
	    OR EXISTS(SELECT 1 FROM json_each(p.reasons) r
	        WHERE r.type<>'text' OR r.value NOT IN ('forced','recovery','mutation','revision','evidence','takeover'))
	    OR EXISTS(SELECT 1 FROM json_each(p.completed_sources) s WHERE s.type<>'text' OR s.value='')
	)`).Scan(&invalid); err != nil || invalid {
		return fmt.Errorf("%w: usage replay state", ErrInvalidArchive)
	}
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
	  SELECT 1 FROM usage_source_files s WHERE
	    (s.client IS NOT NULL AND (typeof(s.client)<>'text' OR s.client NOT IN ('','codex','claude','antigravity','opencode')))
	    OR typeof(s.source_kind)<>'text' OR s.source_kind NOT IN ('','transcript','conversation','telemetry','db-session','sidecar')
	    OR (NULLIF(s.client,'') IS NOT NULL AND
	      ((s.identity GLOB 'agy:?*' AND (s.client<>'antigravity' OR s.source_kind NOT IN ('','conversation')))
	        OR EXISTS(SELECT 1 FROM usage_events e WHERE e.source_path=s.path AND e.client<>s.client)))
	)`).Scan(&invalid); err != nil || invalid {
		return fmt.Errorf("%w: usage source identity", ErrInvalidArchive)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE usage_correction_evidence SET read_generation='',
	  evidence_version=evidence_version+1 WHERE kind='pending' AND read_generation<>''`); err != nil {
		return err
	}
	return tx.Commit()
}

func clearSnapshotProofs(ctx context.Context, database *sql.DB, table string) error {
	// The store's read-only openers check the actual column contract. Legacy
	// snapshots have no column, including some session indexes at version 1.
	var present bool
	if err := database.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_xinfo(?)
		WHERE name='antigravity_proof' COLLATE NOCASE)`, table).Scan(&present); err != nil || !present {
		return err
	}
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Clearing a machine-local proof does not change any captured file facts.
	restoreCoverage, err := store.PreserveSourceCoverage(ctx, tx)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE "+table+" SET antigravity_proof=NULL WHERE antigravity_proof IS NOT NULL"); err != nil {
		return err
	}
	if err = restoreCoverage(); err != nil {
		return err
	}
	var remains bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+table+" WHERE antigravity_proof IS NOT NULL)").Scan(&remains); err != nil {
		return err
	}
	if remains {
		return errors.New("incomplete Antigravity proof cleanup")
	}
	return tx.Commit()
}

func dropLocalCoreFacts(ctx context.Context, database *sql.DB) (err error) {
	conn, err := database.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := conn.Close(); err == nil {
			err = closeErr
		}
	}()
	if _, err = conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
		}
	}()
	if _, err = deleteExistingTableRows(ctx, conn, originNonPortableTables); err != nil {
		return err
	}
	if err = clearLocalQuotaState(ctx, conn); err != nil {
		return err
	}
	if _, err = conn.ExecContext(ctx, "COMMIT"); err != nil {
		return err
	}
	committed = true
	return nil
}

func validateCompactedSnapshot(ctx context.Context, path string) error {
	if _, err := os.Lstat(path + "-wal"); !errors.Is(err, fs.ErrNotExist) {
		return errors.New("unexpected portable database WAL")
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var integrity string
	var free int
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil {
		return err
	}
	if err := db.QueryRowContext(ctx, "PRAGMA freelist_count").Scan(&free); err != nil {
		return err
	}
	if integrity != "ok" || free != 0 {
		return errors.New("portable database did not pass compaction checks")
	}
	return nil
}

// validateOriginState rejects an archive whose portable origin tables could
// not have been written by AgentDeck: more than one default, a value outside
// the closed enumerations, a non-integer or non-positive revision, or two
// overrides for one session. SQLite column types are advisory, so every
// type is checked on the stored value. Derived rows and receipts are not
// validated: Restore discards them.
func validateOriginState(ctx context.Context, database *store.Store) error {
	// Values are not enough: the write path upserts on these keys, so a table
	// that lost its key would restore cleanly and then refuse every explicit set.
	for table, columns := range map[string][]string{"origin_preferences": {"singleton"}, "origin_overrides": {"client", "session_id"}} {
		if err := requireUniqueKey(ctx, database.DB, table, columns); err != nil {
			return err
		}
	}
	var defaults int
	if err := database.DB.QueryRowContext(ctx, `SELECT count(*) FROM origin_preferences`).Scan(&defaults); err != nil || defaults > 1 {
		return fmt.Errorf("%w: origin preference", ErrInvalidArchive)
	}
	var invalid int
	if err := database.DB.QueryRowContext(ctx, `SELECT count(*) FROM origin_preferences WHERE typeof(singleton)!='integer' OR singleton!=1
 OR typeof(scope)!='text' OR scope NOT IN ('work','auxiliary','all')
 OR typeof(revision)!='integer' OR revision<=0 OR typeof(updated_at)!='text'`).Scan(&invalid); err != nil || invalid != 0 {
		return fmt.Errorf("%w: origin preference", ErrInvalidArchive)
	}
	if err := database.DB.QueryRowContext(ctx, `SELECT count(*) FROM origin_overrides WHERE typeof(client)!='text' OR client NOT IN ('codex','claude','antigravity')
 OR typeof(session_id)!='text' OR session_id='' OR length(session_id)>256
 OR instr(session_id,char(10))>0 OR instr(session_id,char(13))>0 OR instr(session_id,'/')>0
 OR typeof(binding_digest)!='text' OR binding_digest='' OR length(binding_digest)>256
 OR typeof(binding_limited)!='integer' OR binding_limited NOT IN (0,1)
 OR typeof(binding_state)!='text' OR binding_state NOT IN ('matched','unmatched')
 OR (value IS NOT NULL AND (typeof(value)!='text' OR value NOT IN ('work','auxiliary')))
 OR typeof(revision)!='integer' OR revision<=0 OR typeof(updated_at)!='text'`).Scan(&invalid); err != nil || invalid != 0 {
		return fmt.Errorf("%w: origin override", ErrInvalidArchive)
	}
	var duplicates int
	if err := database.DB.QueryRowContext(ctx, `SELECT count(*) FROM (SELECT 1 FROM origin_overrides GROUP BY client,session_id HAVING count(*)>1)`).Scan(&duplicates); err != nil || duplicates != 0 {
		return fmt.Errorf("%w: origin override identity", ErrInvalidArchive)
	}
	return nil
}

// requireUniqueKey confirms the table enforces uniqueness over exactly the
// given columns, through its primary key or a full (non-partial) unique index,
// which is what an ON CONFLICT upsert on those columns needs.
func requireUniqueKey(ctx context.Context, db *sql.DB, table string, columns []string) error {
	invalid := fmt.Errorf("%w: %s key", ErrInvalidArchive, table)
	matches := func(found []string) bool { return reflect.DeepEqual(found, columns) }
	rows, err := db.QueryContext(ctx, `SELECT name FROM pragma_table_info(?) WHERE pk>0 ORDER BY pk`, table)
	if err != nil {
		return invalid
	}
	var primary []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			rows.Close()
			return invalid
		}
		primary = append(primary, name)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return invalid
	}
	if matches(primary) {
		return nil
	}
	indexRows, err := db.QueryContext(ctx, `SELECT name FROM pragma_index_list(?) WHERE "unique"=1 AND partial=0`, table)
	if err != nil {
		return invalid
	}
	var indexes []string
	for indexRows.Next() {
		var name string
		if err = indexRows.Scan(&name); err != nil {
			indexRows.Close()
			return invalid
		}
		indexes = append(indexes, name)
	}
	if err = errors.Join(indexRows.Err(), indexRows.Close()); err != nil {
		return invalid
	}
	for _, index := range indexes {
		keyRows, queryErr := db.QueryContext(ctx, `SELECT name FROM pragma_index_info(?) ORDER BY seqno`, index)
		if queryErr != nil {
			return invalid
		}
		var found []string
		for keyRows.Next() {
			var name string
			if err = keyRows.Scan(&name); err != nil {
				keyRows.Close()
				return invalid
			}
			found = append(found, name)
		}
		if err = errors.Join(keyRows.Err(), keyRows.Close()); err != nil {
			return invalid
		}
		if matches(found) {
			return nil
		}
	}
	return invalid
}

// resetRestoredOriginState makes the origin tables of a restored core describe
// only this state root: automatic classifications, evidence, adapter summaries
// and the source machine's request receipts are dropped, and every override is
// left unmatched. An override applies again only when a later scan confirms the
// same stable birth in this root's own session index, so a restore never attaches
// a choice to another device's session by key or path alone. Preferences and the
// overrides' values, bindings and revisions are kept.
func resetRestoredOriginState(ctx context.Context, database *store.Store) (err error) {
	tx, err := database.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	for _, table := range originNonPortableTables {
		if _, err = tx.ExecContext(ctx, "DELETE FROM "+table); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE origin_overrides SET binding_state='unmatched' WHERE binding_state!='unmatched'`); err != nil {
		return err
	}
	return tx.Commit()
}

func (s Service) credentials(ctx context.Context, core *store.Store) ([]byte, error) {
	providers, err := core.ListProviders(ctx)
	if err != nil {
		return nil, err
	}
	credentials := make([]Credential, 0)
	for _, provider := range providers {
		for _, item := range provider.Credentials {
			if !item.SecretPresent {
				continue
			}
			secret, secretErr := core.CredentialSecret(ctx, item.ID)
			if secretErr != nil {
				return nil, secretErr
			}
			value, openErr := s.Vault.Open(ctx, item.CredentialRef, credentialvault.Sealed{Algorithm: secret.Algorithm, KeyVersion: secret.KeyVersion, KeyID: secret.KeyID, Nonce: secret.Nonce, Ciphertext: secret.Ciphertext})
			if openErr != nil {
				return nil, fmt.Errorf("read credential reference: %w", openErr)
			}
			credentials = append(credentials, Credential{Reference: item.CredentialRef, Value: value})
		}
	}
	sort.Slice(credentials, func(i, j int) bool { return credentials[i].Reference < credentials[j].Reference })
	return json.Marshal(credentials)
}

func (s Service) Inspect(path, passphrase string) (Manifest, error) {
	manifest, _, err := readEncrypted(path, passphrase)
	return manifest, err
}

func List(directory string) ([]FileInfo, error) {
	entries, err := os.ReadDir(directory)
	if errors.Is(err, fs.ErrNotExist) {
		return []FileInfo{}, nil
	}
	if err != nil {
		return nil, err
	}
	result := make([]FileInfo, 0)
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".adb" {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		result = append(result, FileInfo{Path: filepath.Join(directory, entry.Name()), Size: info.Size(), ModifiedAt: info.ModTime().UTC()})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Path < result[j].Path })
	return result, nil
}

func Restore(ctx context.Context, archivePath, targetRoot, passphrase string, machineIdentity credentialvault.MachineIdentity) (manifest Manifest, err error) {
	if machineIdentity == nil || passphrase == "" {
		return Manifest{}, fmt.Errorf("%w: missing restore input", ErrInvalidArchive)
	}
	manifest, entries, err := readEncrypted(archivePath, passphrase)
	if err != nil {
		return Manifest{}, err
	}
	// Refuse an occupied target before the archive is staged and upgraded.
	targetRoot, err = platform.GuardStateRoot(targetRoot)
	if err != nil {
		return Manifest{}, err
	}
	if _, err = checkEmptyTarget(targetRoot); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Manifest{}, err
	}
	var credentials []Credential
	if err = json.Unmarshal(entries[credentialsName], &credentials); err != nil {
		return Manifest{}, fmt.Errorf("%w: credentials", ErrInvalidArchive)
	}
	referenceOwners, compact, err := prepareRestoredDatabases(ctx, entries, manifest.DatabaseSchemas)
	if err != nil {
		return Manifest{}, err
	}
	if err = validateCredentials(credentials, sortedReferenceOwners(referenceOwners)); err != nil {
		return Manifest{}, err
	}

	createdRoot, originalMode, err := reserveEmptyTarget(targetRoot)
	if err != nil {
		return Manifest{}, err
	}
	var lock *store.Lock
	ownedPaths := make([]string, 0, 8)
	defer func() {
		failed := err != nil
		var rollbackErrs []error
		if failed {
			for index := len(ownedPaths) - 1; index >= 0; index-- {
				if removeErr := os.Remove(ownedPaths[index]); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
					rollbackErrs = append(rollbackErrs, fmt.Errorf("rollback file %q: %w", ownedPaths[index], removeErr))
				}
			}
			if !createdRoot && originalMode.Perm() != platform.DirectoryMode {
				if chmodErr := os.Chmod(targetRoot, originalMode.Perm()); chmodErr != nil {
					rollbackErrs = append(rollbackErrs, fmt.Errorf("rollback state root permissions: %w", chmodErr))
				}
			}
		}
		if lock != nil {
			if releaseErr := lock.Release(); releaseErr != nil {
				rollbackErrs = append(rollbackErrs, fmt.Errorf("release restore state lock: %w", releaseErr))
			}
		}
		if failed && createdRoot {
			if removeErr := removeEmptyRestoreRoot(targetRoot); removeErr != nil {
				rollbackErrs = append(rollbackErrs, fmt.Errorf("rollback state root: %w", removeErr))
			}
		}
		if len(rollbackErrs) > 0 {
			err = errors.Join(append([]error{err}, rollbackErrs...)...)
		}
	}()
	if !createdRoot && originalMode.Perm() != platform.DirectoryMode {
		if err = os.Chmod(targetRoot, platform.DirectoryMode); err != nil {
			return Manifest{}, err
		}
	}
	lock, err = store.AcquireLock(ctx, targetRoot, 5*time.Second)
	if err != nil {
		return Manifest{}, err
	}
	if err = validateReservedTarget(targetRoot); err != nil {
		return Manifest{}, err
	}
	for _, name := range []string{coreName, sessionsName} {
		data, ok := entries[name]
		if !ok {
			continue
		}
		path := filepath.Join(targetRoot, name)
		created, writeErr := writeNewPrivateFile(path, data)
		if created {
			ownedPaths = append(ownedPaths, path)
		}
		if writeErr != nil {
			err = writeErr
			return Manifest{}, err
		}
	}
	corePath := filepath.Join(targetRoot, coreName)
	databasePaths := []string{corePath}
	if _, included := entries[sessionsName]; included {
		databasePaths = append(databasePaths, filepath.Join(targetRoot, sessionsName))
	}
	for _, databasePath := range databasePaths {
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			path := databasePath + suffix
			created, reserveErr := writeNewPrivateFile(path, nil)
			if created {
				ownedPaths = append(ownedPaths, path)
			}
			if reserveErr != nil {
				err = reserveErr
				return Manifest{}, err
			}
		}
	}
	database, openErr := store.OpenWithLockHeld(ctx, targetRoot)
	if openErr != nil {
		err = openErr
		return Manifest{}, err
	}
	vault := credentialvault.New(targetRoot, machineIdentity)
	if len(credentials) > 0 {
		keyCreated, keyErr := initializeRestoreCredentialKey(ctx, vault)
		if keyCreated {
			ownedPaths = append(ownedPaths, vault.KeyPath())
		}
		if keyErr != nil {
			_ = database.Close()
			if errors.Is(keyErr, fs.ErrExist) {
				err = fmt.Errorf("%w: credential key already exists", ErrTargetNotEmpty)
			} else {
				err = keyErr
			}
			return Manifest{}, err
		}
	}
	targetOwners := make(map[string]int64)
	targetProviders, listErr := database.ListProviders(ctx)
	if listErr != nil {
		_ = database.Close()
		err = listErr
		return Manifest{}, err
	}
	for _, provider := range targetProviders {
		for _, credential := range provider.Credentials {
			targetOwners[credential.CredentialRef] = credential.ID
		}
	}
	sealed := make([]store.CredentialSecret, 0, len(credentials))
	for _, credential := range credentials {
		credentialID, ok := targetOwners[credential.Reference]
		if !ok {
			_ = database.Close()
			err = fmt.Errorf("%w: credential ownership", ErrInvalidArchive)
			return Manifest{}, err
		}
		payload, sealErr := vault.SealExisting(ctx, credential.Reference, credential.Value)
		if sealErr != nil {
			_ = database.Close()
			err = sealErr
			return Manifest{}, err
		}
		sealed = append(sealed, store.CredentialSecret{CredentialID: credentialID, Algorithm: payload.Algorithm, KeyVersion: payload.KeyVersion, KeyID: payload.KeyID, Nonce: payload.Nonce, Ciphertext: payload.Ciphertext})
	}
	if err = database.ReplaceCredentialSecrets(ctx, sealed); err != nil {
		_ = database.Close()
		return Manifest{}, err
	}
	if err = resetRestoredOriginState(ctx, database); err != nil {
		_ = database.Close()
		return Manifest{}, err
	}
	if err = database.MintDerivedSnapshotEpoch(ctx); err != nil {
		_ = database.Close()
		return Manifest{}, err
	}
	// The target rediscovers local quota and asks for capture consent itself.
	if err = clearRestoredQuotaState(ctx, database.DB, compact); err != nil {
		_ = database.Close()
		return Manifest{}, err
	}
	if err = database.Close(); err != nil {
		return Manifest{}, err
	}
	if _, included := entries[sessionsName]; included {
		sessions, openErr := sql.Open("sqlite", "file:"+filepath.Join(targetRoot, sessionsName)+"?mode=rw")
		if openErr != nil {
			return Manifest{}, openErr
		}
		_, mintErr := store.MintSessionIndexEpoch(ctx, sessions)
		closeErr := sessions.Close()
		if mintErr != nil {
			return Manifest{}, mintErr
		}
		if closeErr != nil {
			return Manifest{}, closeErr
		}
	}
	return manifest, nil
}

func writeEncrypted(destination, passphrase string, entries map[string][]byte, createdAt time.Time) (err error) {
	if err = ensurePrivateParent(filepath.Dir(destination)); err != nil {
		return err
	}
	recipient, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(destination), ".agentdeck-*.adb.tmp")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer func() {
		_ = temporary.Close()
		if err != nil {
			_ = os.Remove(temporaryPath)
		}
	}()
	if err = temporary.Chmod(platform.FileMode); err != nil {
		return err
	}
	encrypted, err := age.Encrypt(temporary, recipient)
	if err != nil {
		return err
	}
	archive := tar.NewWriter(encrypted)
	ordered := sortedKeys(entries)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i] == manifestName {
			return true
		}
		if ordered[j] == manifestName {
			return false
		}
		return ordered[i] < ordered[j]
	})
	for _, name := range ordered {
		data := entries[name]
		header := &tar.Header{Name: name, Mode: int64(platform.FileMode), Size: int64(len(data)), ModTime: createdAt}
		if err = archive.WriteHeader(header); err != nil {
			return err
		}
		if _, err = archive.Write(data); err != nil {
			return err
		}
	}
	if err = archive.Close(); err != nil {
		return err
	}
	if err = encrypted.Close(); err != nil {
		return err
	}
	if err = temporary.Sync(); err != nil {
		return err
	}
	if err = temporary.Close(); err != nil {
		return err
	}
	if err = os.Link(temporaryPath, destination); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return ErrDestinationExists
		}
		return err
	}
	if err = os.Remove(temporaryPath); err != nil {
		return errors.Join(err, os.Remove(destination))
	}
	return nil
}

func readEncrypted(path, passphrase string) (Manifest, map[string][]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Manifest{}, nil, errdefs.NewNotFound(CodeArchiveNotFound, "backup archive not found", err)
		}
		return Manifest{}, nil, errdefs.NewNotFound(CodeArchiveUnreadable, "backup archive is unreadable", err)
	}
	defer file.Close()
	identity, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return Manifest{}, nil, fmt.Errorf("%w: passphrase", ErrInvalidArchive)
	}
	decrypted, err := age.Decrypt(file, identity)
	if err != nil {
		return Manifest{}, nil, fmt.Errorf("%w: authentication", ErrInvalidArchive)
	}
	archive := tar.NewReader(decrypted)
	entries := make(map[string][]byte)
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Manifest{}, nil, fmt.Errorf("%w: archive", ErrInvalidArchive)
		}
		if header.Typeflag != tar.TypeReg || filepath.Base(header.Name) != header.Name {
			return Manifest{}, nil, fmt.Errorf("%w: entry name", ErrInvalidArchive)
		}
		if _, duplicate := entries[header.Name]; duplicate {
			return Manifest{}, nil, fmt.Errorf("%w: duplicate entry", ErrInvalidArchive)
		}
		data, err := io.ReadAll(archive)
		if err != nil {
			return Manifest{}, nil, fmt.Errorf("%w: entry authentication", ErrInvalidArchive)
		}
		entries[header.Name] = data
	}
	var manifest Manifest
	if err = json.Unmarshal(entries[manifestName], &manifest); err != nil || manifest.SchemaVersion != ManifestSchemaVersion {
		return Manifest{}, nil, fmt.Errorf("%w: manifest", ErrInvalidArchive)
	}
	allowed := map[string]bool{manifestName: true}
	for _, name := range manifest.Included {
		if name != coreName && name != credentialsName && name != sessionsName {
			return Manifest{}, nil, fmt.Errorf("%w: unknown component", ErrInvalidArchive)
		}
		allowed[name] = true
	}
	for name := range entries {
		if !allowed[name] {
			return Manifest{}, nil, fmt.Errorf("%w: unexpected entry", ErrInvalidArchive)
		}
	}
	if entries[coreName] == nil || entries[credentialsName] == nil {
		return Manifest{}, nil, fmt.Errorf("%w: required entry", ErrInvalidArchive)
	}
	if len(manifest.Entries) != len(manifest.Included) {
		return Manifest{}, nil, fmt.Errorf("%w: entry manifest", ErrInvalidArchive)
	}
	seen := make(map[string]bool)
	for _, entry := range manifest.Entries {
		data, ok := entries[entry.Name]
		if !ok || seen[entry.Name] || int64(len(data)) != entry.Size {
			return Manifest{}, nil, fmt.Errorf("%w: entry metadata", ErrInvalidArchive)
		}
		digest := sha256.Sum256(data)
		if !strings.EqualFold(entry.SHA256, hex.EncodeToString(digest[:])) {
			return Manifest{}, nil, fmt.Errorf("%w: entry hash", ErrInvalidArchive)
		}
		seen[entry.Name] = true
	}
	return manifest, entries, nil
}

func clearRestoredQuotaState(ctx context.Context, db *sql.DB, compact bool) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if compact {
		if _, err := conn.ExecContext(ctx, "PRAGMA secure_delete=ON"); err != nil {
			return err
		}
	}
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
		}
	}()
	if err := clearLocalQuotaState(ctx, conn); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return err
	}
	committed = true
	if !compact {
		return nil
	}
	if _, err := conn.ExecContext(ctx, "VACUUM"); err != nil {
		return err
	}
	var busy, frames, written int
	if err := conn.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &written); err != nil {
		return err
	}
	if busy != 0 {
		return errors.New("restored core checkpoint did not complete")
	}
	return nil
}

// Some external archives carry the identity table before advertising its
// schema. Recreate it through the ordered migration and compact afterward.
func dropPrematureQuotaIdentityTable(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=rw")
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, "DROP TABLE quota_identities")
	return err
}

// prepareRestoredDatabases validates the archived databases as one pair and
// upgrades both in private staging, so the target never holds an upgraded core
// beside an older session index. It replaces the entries with the upgraded
// databases and returns the owners of the stored credentials, and whether the
// target must rewrite the core after it clears the local quota state.
func prepareRestoredDatabases(ctx context.Context, entries map[string][]byte, expected map[string]int) (map[string]int64, bool, error) {
	root, err := os.MkdirTemp("", "agentdeck-restore-validate-")
	if err != nil {
		return nil, false, err
	}
	defer os.RemoveAll(root)
	if err = os.Chmod(root, platform.DirectoryMode); err != nil {
		return nil, false, err
	}
	names := []string{coreName}
	if _, included := entries[sessionsName]; included {
		names = append(names, sessionsName)
	}
	for _, name := range names {
		if err = os.WriteFile(filepath.Join(root, name), entries[name], platform.FileMode); err != nil {
			return nil, false, err
		}
	}
	corePath := filepath.Join(root, coreName)
	compact, premature, err := validateRestoredCore(ctx, root, expected[coreName])
	if err != nil {
		return nil, false, err
	}
	if len(names) > 1 {
		version, err := validateDatabasePair(ctx, root)
		if err != nil {
			return nil, false, err
		}
		if version != expected[sessionsName] {
			return nil, false, fmt.Errorf("%w: session database schema", ErrInvalidArchive)
		}
	}
	// Remove the source machine's evidence before the ordered migrations read
	// the databases.
	for _, name := range names {
		if err = cleanSnapshot(ctx, filepath.Join(root, name), nil); err != nil {
			return nil, false, fmt.Errorf("%w: %s cleanup: %w", ErrInvalidArchive, name, err)
		}
	}
	if premature {
		if err = dropPrematureQuotaIdentityTable(ctx, corePath); err != nil {
			return nil, false, err
		}
	}
	references, err := upgradeRestoredCore(ctx, root)
	if err != nil {
		return nil, false, err
	}
	if len(names) > 1 {
		if err = upgradeRestoredSessions(ctx, root); err != nil {
			return nil, false, err
		}
	}
	for _, name := range names {
		if entries[name], err = compactSnapshot(ctx, filepath.Join(root, name)); err != nil {
			return nil, false, fmt.Errorf("%w: %s compaction: %w", ErrInvalidArchive, name, err)
		}
	}
	return references, compact, nil
}

func validateRestoredCore(ctx context.Context, root string, expected int) (compact, premature bool, err error) {
	database, err := store.OpenReadOnly(ctx, root)
	if err != nil {
		if errors.Is(err, store.ErrSchemaAhead) {
			return false, false, fmt.Errorf("%w: %w", ErrInvalidArchive, err)
		}
		return false, false, fmt.Errorf("%w: core database", ErrInvalidArchive)
	}
	defer database.Close()
	version, err := database.SchemaVersion(ctx)
	if err != nil || version != expected || version > store.CurrentSchemaVersion {
		return false, false, fmt.Errorf("%w: database schema", ErrInvalidArchive)
	}
	if _, err = database.StorageVersion(ctx); err != nil {
		return false, false, fmt.Errorf("%w: core coverage storage: %w", ErrInvalidArchive, err)
	}
	var hasIdentityTable bool
	if err = database.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master
        WHERE type='table' AND name='quota_identities')`).Scan(&hasIdentityTable); err != nil {
		return false, false, err
	}
	return version >= quota.MinSchemaVersion || hasIdentityTable, version < store.QuotaIdentitySchemaVersion && hasIdentityTable, nil
}

func upgradeRestoredCore(ctx context.Context, root string) (map[string]int64, error) {
	database, err := store.Open(ctx, root)
	if err != nil {
		return nil, fmt.Errorf("%w: core database migration", ErrInvalidArchive)
	}
	defer database.Close()
	if err = validateOriginState(ctx, database); err != nil {
		return nil, err
	}
	providers, err := database.ListProviders(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: provider records", ErrInvalidArchive)
	}
	referenceSet := make(map[string]int64, len(providers))
	for _, provider := range providers {
		for _, credential := range provider.Credentials {
			if credential.SecretPresent {
				referenceSet[credential.CredentialRef] = credential.ID
			}
		}
	}
	return referenceSet, nil
}

// upgradeRestoredSessions upgrades the staged session index and checks the
// resulting pair.
func upgradeRestoredSessions(ctx context.Context, root string) error {
	database, err := store.OpenSessions(ctx, root)
	if err != nil {
		return fmt.Errorf("%w: session database migration", ErrInvalidArchive)
	}
	dropErr := dropForeignSessionCursors(ctx, database.DB, filepath.Join(root, coreName))
	if err = errors.Join(dropErr, database.Close()); err != nil {
		return err
	}
	if version, err := validateDatabasePair(ctx, root); err != nil || version != store.ServingStorageVersion {
		return errors.Join(fmt.Errorf("%w: session database migration", ErrInvalidArchive), err)
	}
	return store.ClearSessionUpgrade(ctx, root)
}

// dropForeignSessionCursors removes the read positions of logical sources
// whose lineage the archived core does not know. The core snapshot is taken
// first, so a scan during the backup can leave such a position; without it
// the source is read again.
func dropForeignSessionCursors(ctx context.Context, sessions *sql.DB, corePath string) error {
	rows, err := sessions.QueryContext(ctx, `SELECT DISTINCT client,lineage FROM session_logical_cursors`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var cursors [][2]string
	for rows.Next() {
		var item [2]string
		if err := rows.Scan(&item[0], &item[1]); err != nil {
			return err
		}
		cursors = append(cursors, item)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil || len(cursors) == 0 {
		return err
	}
	return withSnapshot(corePath, func(core *sql.DB) error {
		for _, item := range cursors {
			var known bool
			if err := core.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM logical_container_lineages WHERE client=? AND lineage=?)`, item[0], item[1]).Scan(&known); err != nil {
				return err
			}
			if known {
				continue
			}
			if _, err := sessions.ExecContext(ctx, `DELETE FROM session_logical_cursors WHERE client=? AND lineage=?`, item[0], item[1]); err != nil {
				return err
			}
		}
		return nil
	})
}

func sortedReferenceOwners(values map[string]int64) []string {
	references := make([]string, 0, len(values))
	for reference := range values {
		references = append(references, reference)
	}
	sort.Strings(references)
	return references
}

// validateDatabasePair requires that the core and the session index in root
// have the same recognized coverage storage and returns the version a manifest
// states for the session index. A half-upgraded pair is refused. An index that
// predates coverage counts as version 1, as every release before storage
// version 2 stated it.
func validateDatabasePair(ctx context.Context, root string) (int, error) {
	core, err := store.OpenReadOnly(ctx, root)
	if err != nil {
		return 0, fmt.Errorf("%w: core database", ErrInvalidArchive)
	}
	defer core.Close()
	coreStorage, err := core.StorageVersion(ctx)
	if err != nil {
		return 0, fmt.Errorf("%w: core coverage storage: %w", ErrInvalidArchive, err)
	}
	sessions, err := store.OpenSessionsReadOnly(ctx, root)
	if err != nil {
		if errors.Is(err, store.ErrSchemaAhead) {
			return 0, fmt.Errorf("%w: %w", ErrInvalidArchive, err)
		}
		return 0, fmt.Errorf("%w: session database", ErrInvalidArchive)
	}
	defer sessions.Close()
	sessionStorage, err := sessions.StorageVersion(ctx)
	if err != nil {
		return 0, fmt.Errorf("%w: session coverage storage: %w", ErrInvalidArchive, err)
	}
	var count int
	if err = sessions.DB.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name='session_documents'").Scan(&count); err != nil || count != 1 {
		return 0, fmt.Errorf("%w: session database schema", ErrInvalidArchive)
	}
	if (coreStorage == store.ServingStorageVersion) != (sessionStorage == store.ServingStorageVersion) {
		return 0, fmt.Errorf("%w: only one database is upgraded: %w", ErrInvalidArchive, store.ErrMigrationRequired)
	}
	return max(sessionStorage, 1), nil
}

func validateCredentials(credentials []Credential, references []string) error {
	seen := make(map[string]bool, len(credentials))
	actual := make([]string, 0, len(credentials))
	for _, credential := range credentials {
		if credential.Reference == "" || credential.Value == "" || seen[credential.Reference] {
			return fmt.Errorf("%w: credential entry", ErrInvalidArchive)
		}
		seen[credential.Reference] = true
		actual = append(actual, credential.Reference)
	}
	sort.Strings(actual)
	if len(actual) != len(references) {
		return fmt.Errorf("%w: credential references", ErrInvalidArchive)
	}
	for index := range actual {
		if actual[index] != references[index] {
			return fmt.Errorf("%w: credential references", ErrInvalidArchive)
		}
	}
	return nil
}

func reserveEmptyTarget(path string) (bool, os.FileMode, error) {
	if err := os.Mkdir(path, platform.DirectoryMode); err == nil {
		return true, 0, nil
	} else if !errors.Is(err, fs.ErrExist) {
		return false, 0, err
	}
	mode, err := checkEmptyTarget(path)
	return false, mode, err
}

func checkEmptyTarget(path string) (os.FileMode, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return 0, ErrTargetNotEmpty
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return 0, err
	}
	if len(entries) != 0 {
		return 0, ErrTargetNotEmpty
	}
	return info.Mode(), nil
}

func validateReservedTarget(path string) error {
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != "state.lock" {
			return ErrTargetNotEmpty
		}
	}
	return nil
}

func removeEmptyRestoreRoot(path string) error {
	if err := os.Remove(path); err == nil || errors.Is(err, fs.ErrNotExist) {
		return nil
	} else {
		entries, readErr := os.ReadDir(path)
		if readErr == nil && len(entries) > 0 {
			return nil
		}
		if readErr != nil {
			return errors.Join(err, readErr)
		}
		return err
	}
}

func writeNewPrivateFile(path string, data []byte) (bool, error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, platform.FileMode)
	if err != nil {
		return false, err
	}
	defer file.Close()
	if _, err = file.Write(data); err != nil {
		return true, err
	}
	return true, file.Sync()
}

func ensurePrivateParent(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(path, platform.DirectoryMode); err != nil {
		return err
	}
	return os.Chmod(path, platform.DirectoryMode)
}

func sortedKeys(values map[string][]byte) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func (s Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// EncodeManifest is retained as a small deterministic contract helper.
func EncodeManifest(manifest Manifest) ([]byte, error) {
	var output bytes.Buffer
	encoder := json.NewEncoder(&output)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(manifest); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}
