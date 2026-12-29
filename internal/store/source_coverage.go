package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"strings"
	"sync/atomic"
	"time"
)

var ErrCoverageIncomplete = errors.New("inventory has uncommitted sources")

// PreserveSourceCoverage snapshots complete JSONL coverage in the caller's
// transaction. Call the returned function after synthetic OTel writes only:
// these never change captured file facts or checkpoints. A pre-existing pending
// head remains pending; a concurrent file writer cannot commit inside this tx.
func PreserveSourceCoverage(ctx context.Context, tx *sql.Tx) (func() error, error) {
	noop := func() error { return nil }
	var present bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='domain_coverage_heads')`).Scan(&present); err != nil {
		return nil, err
	}
	if !present {
		return noop, nil
	}
	var id string
	err := tx.QueryRowContext(ctx, `SELECT h.inventory_id FROM domain_coverage_heads h JOIN inventory_runs i USING(inventory_id) WHERE h.singleton=1 AND i.state='complete'`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return noop, nil
	}
	if err != nil {
		return nil, err
	}
	return func() error {
		_, err := tx.ExecContext(ctx, `UPDATE inventory_runs SET state='complete' WHERE inventory_id=? AND state='update_pending' AND EXISTS(SELECT 1 FROM domain_coverage_heads h WHERE h.singleton=1 AND h.inventory_id=?)`, id, id)
		return err
	}, nil
}

// InventorySource is one accepted source. A file is bound by End. A logical
// member of a database container is bound by Token instead, names its
// container, and uses the container's lineage as its identity.
type InventorySource struct {
	Path     string
	Identity string
	End      int64

	Token     string
	Client    sourceid.Client
	Container string
}

func (s InventorySource) logical() bool {
	return s.Token != "" || s.Client != "" || s.Container != ""
}

type SourceCoverage struct {
	State       string `json:"state"`
	InventoryID string `json:"inventory_id,omitempty"`
	ObservedAt  string `json:"observed_at,omitempty"`
	Sources     int    `json:"sources"`
	Committed   int    `json:"committed"`
}

const inventoryInsertBatch = 128 // 512 parameters, below SQLite's legacy 999 limit.

// AcceptInventory freezes all discovered sources, including low-priority
// history. Acceptance is durable before the first body is read.
//
// The inventory is staged in short transactions of inventoryInsertBatch rows
// and becomes visible only through the final transaction, which moves the
// coverage head. Staged rows are reached through no head: a failure removes
// them, and rows a crash leaves behind stay unreachable like every superseded
// inventory.
func (s *Store) AcceptInventory(ctx context.Context, id string, epoch int64, sources []InventorySource, capturedAt time.Time) error {
	return s.AcceptInventoryWithContainers(ctx, id, epoch, sources, nil, capturedAt)
}

// AcceptInventoryWithContainers also freezes the database containers this
// domain enumerated completely. Every logical source belongs to one of them,
// and a container without members still has to be completed.
func (s *Store) AcceptInventoryWithContainers(ctx context.Context, id string, epoch int64, sources []InventorySource, containers []InventoryContainer, capturedAt time.Time) error {
	if s.readOnly || id == "" || epoch <= 0 {
		return errors.New("invalid inventory acceptance")
	}
	for _, source := range sources {
		if source.Path == "" || source.Identity == "" || source.End < 0 {
			return errors.New("invalid inventory source")
		}
	}
	if err := validateLogicalInventory(s.coverageDomain(), sources, containers); err != nil {
		return err
	}
	if err := s.stageInventory(ctx, id, epoch, sources, capturedAt, containers...); err != nil {
		return errors.Join(err, s.discardInventory(ctx, id))
	}
	if err := s.switchCoverageHead(ctx, id); err != nil {
		return errors.Join(err, s.discardInventory(ctx, id))
	}
	return nil
}

func (s *Store) stageInventory(ctx context.Context, id string, epoch int64, sources []InventorySource, capturedAt time.Time, containers ...InventoryContainer) error {
	insertSQL := func(rows int) string {
		return `INSERT INTO source_domain_checkpoints(inventory_id,source_path,identity,captured_end) VALUES ` + strings.Repeat("(?,?,?,?),", rows-1) + "(?,?,?,?)"
	}
	const insertLogical = `INSERT INTO source_domain_checkpoints(inventory_id,source_path,identity,captured_end,committed_end,bound_kind,captured_token,container_client,container_slot)
		SELECT ?1,json_extract(value,'$[0]'),json_extract(value,'$[1]'),NULL,NULL,'logical',json_extract(value,'$[2]'),json_extract(value,'$[3]'),json_extract(value,'$[4]') FROM json_each(?2)`
	var logical [][5]string
	if len(containers) > 0 {
		files := make([]InventorySource, 0, len(sources))
		for _, source := range sources {
			if source.logical() {
				logical = append(logical, [5]string{source.Path, source.Identity, source.Token, string(source.Client), source.Container})
			} else {
				files = append(files, source)
			}
		}
		sources = files
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES (?,?,?,?,'pending')`, id, epoch, capturedAt.UTC().Format(time.RFC3339Nano), len(sources)+len(logical)); err != nil {
		return err
	}
	for _, item := range containers {
		capture, manifest := item.Capture, item.Manifest
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO inventory_containers(inventory_id,client,container_slot,format_id,format_revision,registration_version,lineage_state,lineage,generation,projection_digest,member_count,members_digest)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, id, capture.Client, capture.ContainerKey, capture.FormatID, capture.FormatRevision, int64(capture.RegistrationVersion),
			lineageStateName(capture.State), capture.Lineage, capture.Generation, capture.ProjectionDigest, manifest.MemberCount, manifest.MembersDigest); err != nil {
			return err
		}
	}
	args := make([]any, 0, inventoryInsertBatch*4)
	for start := 0; start < len(sources); start += inventoryInsertBatch {
		end := min(start+inventoryInsertBatch, len(sources))
		args = args[:0]
		for _, source := range sources[start:end] {
			args = append(args, id, source.Path, source.Identity, source.End)
		}
		if _, err := s.DB.ExecContext(ctx, insertSQL(end-start), args...); err != nil {
			return err
		}
	}
	for start := 0; start < len(logical); start += inventoryInsertBatch {
		batch, err := json.Marshal(logical[start:min(start+inventoryInsertBatch, len(logical))])
		if err != nil {
			return err
		}
		if _, err := s.DB.ExecContext(ctx, insertLogical, id, string(batch)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) switchCoverageHead(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO domain_coverage_heads(singleton,inventory_id) VALUES (1,?) ON CONFLICT(singleton) DO UPDATE SET inventory_id=excluded.inventory_id`, id)
	return err
}

// AbandonRoundInventories pauses the inventories that earlier executions of
// one scan round accepted and never finished because their worker stopped. A
// round's acceptances use the round id itself or roundID+"."+suffix. The
// caller holds the state root's scan lock while it replays the round, so no
// execution of that round is still running; inventories of other rounds,
// including another acceptance's pending staging, are never touched. Paused
// attempts follow ordinary reclamation once a newer inventory finishes.
//
// It reports whether any inventory of the round exists, finished or not: the
// replay must then accept under a new attempt id, because inventory ids are
// unique and the existing coverage rows remain until reclaimed.
func (s *Store) AbandonRoundInventories(ctx context.Context, roundID string) (bool, error) {
	return s.abandonInventories(ctx, roundID, false)
}

// AbandonScanInventories pauses all earlier pending acceptances. The caller
// holds scan.lock for this state root and has not started the new acceptance.
// Reclaim abandoned non-head rows before accepting again. The current head and
// latest complete inventory remain available. Report whether the incoming round
// needs a fresh attempt ID.
func (s *Store) AbandonScanInventories(ctx context.Context, roundID string) (bool, error) {
	return s.abandonInventories(ctx, roundID, true)
}

func (s *Store) abandonInventories(ctx context.Context, roundID string, exclusiveScan bool) (bool, error) {
	if s.readOnly || roundID == "" {
		return false, errors.New("invalid round inventory abandonment")
	}
	const round = `(inventory_id=? OR substr(inventory_id,1,?)=?)`
	args := []any{roundID, len(roundID) + 1, roundID + "."}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	update := `UPDATE inventory_runs SET state='paused' WHERE state='pending'`
	var updateArgs []any
	if !exclusiveScan {
		update += " AND " + round
		updateArgs = args
	}
	result, err := tx.ExecContext(ctx, update, updateArgs...)
	if err != nil {
		return false, err
	}
	paused, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if paused > 0 {
		// A paused head is terminal coverage, as in FinishInventory.
		if _, err = tx.ExecContext(ctx, `UPDATE serving_generation SET revision=revision+1 WHERE singleton=1`); err != nil {
			return false, err
		}
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM inventory_runs WHERE `+round+`)`, args...).Scan(&exists); err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	if exclusiveScan && paused > 0 {
		if err = s.reclaimInventories(ctx, !s.isSessionIndex()); err != nil {
			return false, err
		}
	}
	return exists, nil
}

// discardInventory removes one staged inventory that never became the head.
func (s *Store) discardInventory(ctx context.Context, id string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var head int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM domain_coverage_heads WHERE inventory_id=?`, id).Scan(&head); err != nil || head != 0 {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM source_domain_checkpoints WHERE inventory_id=?`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM inventory_containers WHERE inventory_id=?`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM inventory_runs WHERE inventory_id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// CommitSourceCoverage belongs in the same transaction as the source facts and
// parser checkpoint. A rollback must not advance either watermark.
func CommitSourceCoverage(ctx context.Context, tx *sql.Tx, inventoryID, path, identity string, capturedEnd, committedEnd int64) error {
	return commitSourceCoverage(inventoryID, path, identity, capturedEnd, committedEnd, func(args ...any) (sql.Result, error) {
		return tx.ExecContext(ctx, commitSourceCoverageSQL, args...)
	})
}

// CommitUsageSourceCoverage records the read watermark even when the source
// has unresolved accounting evidence. Its inventory can finish partially
// and telemetry may still settle unrelated executions.
func CommitUsageSourceCoverage(ctx context.Context, tx *sql.Tx, inventoryID, path, identity, client string, capturedEnd, committedEnd int64) error {
	return commitSourceCoverage(inventoryID, path, identity, capturedEnd, committedEnd, func(args ...any) (sql.Result, error) {
		return tx.ExecContext(ctx, `UPDATE source_domain_checkpoints
SET committed_end=?1,state=CASE
 WHEN captured_end<>?2 THEN 'pending'
 WHEN EXISTS(SELECT 1 FROM usage_correction_evidence
   WHERE client=?7 AND kind='pending' AND source_path=?4) THEN 'failed'
 ELSE 'complete' END
WHERE inventory_id=?3 AND source_path=?4 AND identity=?5 AND captured_end=?6`, append(args, client)...)
	})
}

// RefreshUsageEvidenceCoverage updates a fully read source when a later
// source resolves or introduces one of its accounting conflicts in the same
// inventory. It leaves an unfinished read and every terminal inventory alone.
func RefreshUsageEvidenceCoverage(ctx context.Context, tx *sql.Tx, inventoryID string, client sourceid.Client, path string) error {
	if inventoryID == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE source_domain_checkpoints
	  SET state=CASE WHEN EXISTS (SELECT 1 FROM usage_correction_evidence WHERE client=? AND kind='pending' AND source_path=?)
	    THEN 'failed' ELSE 'complete' END
	  WHERE inventory_id=? AND source_path=? AND (committed_end=captured_end OR committed_token=captured_token) AND state IN ('complete','failed')
	    AND EXISTS (SELECT 1 FROM inventory_runs i WHERE i.inventory_id=? AND i.state='pending')`,
		client, path, inventoryID, path, inventoryID)
	return err
}

const commitSourceCoverageSQL = `UPDATE source_domain_checkpoints SET committed_end=?,state=CASE WHEN captured_end=? THEN 'complete' ELSE 'pending' END WHERE inventory_id=? AND source_path=? AND identity=? AND captured_end=?`

// SourceCoverageCommitter reuses SQL preparation within one existing source
// transaction. It neither owns nor changes the transaction's terminal boundary.
type SourceCoverageCommitter struct{ statement *sql.Stmt }

func PrepareSourceCoverage(ctx context.Context, tx *sql.Tx) (*SourceCoverageCommitter, error) {
	statement, err := tx.PrepareContext(ctx, commitSourceCoverageSQL)
	if err != nil {
		return nil, err
	}
	return &SourceCoverageCommitter{statement: statement}, nil
}

func (c *SourceCoverageCommitter) Close() error { return c.statement.Close() }

func (c *SourceCoverageCommitter) Commit(ctx context.Context, inventoryID, path, identity string, capturedEnd, committedEnd int64) error {
	return commitSourceCoverage(inventoryID, path, identity, capturedEnd, committedEnd, func(args ...any) (sql.Result, error) {
		return c.statement.ExecContext(ctx, args...)
	})
}

func commitSourceCoverage(inventoryID, path, identity string, capturedEnd, committedEnd int64, execute func(...any) (sql.Result, error)) error {
	if inventoryID == "" {
		return nil
	}
	if committedEnd < 0 || committedEnd > capturedEnd {
		return errors.New("invalid committed source offset")
	}
	result, err := execute(committedEnd, committedEnd, inventoryID, path, identity, capturedEnd)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrCoverageConflict
	}
	return nil
}

func (s *Store) FinishInventory(ctx context.Context, id, state string) error {
	return s.finishInventory(ctx, id, state, nil)
}

// UsageSettlement is single-use proof for the inventory owner. Until the
// owner resolves it, the durable head stays pending, including across a crash.
type UsageSettlement struct {
	core            *Store
	id              string
	epoch, revision int64
	partial         bool
	used            atomic.Bool
	confirmed       string
}

const currentUsageInventory = `inventory_id=? AND inventory_id=(SELECT inventory_id FROM domain_coverage_heads WHERE singleton=1)
	AND epoch=(SELECT epoch FROM derived_snapshot_generation WHERE singleton=1)`

// FinishUsageForSettlement checks the same endpoints and containers as
// FinishInventory without publishing a boundary to other connections.
func (s *Store) FinishUsageForSettlement(ctx context.Context, id string, partial bool) (*UsageSettlement, error) {
	if s.readOnly || s.isSessionIndex() || id == "" {
		return nil, ErrCoverageConflict
	}
	seal := &UsageSettlement{core: s, id: id, partial: partial}
	if !partial {
		err := s.finishInventory(ctx, id, "complete", seal)
		if err == nil {
			return seal, nil
		}
		if !errors.Is(err, ErrCoverageIncomplete) {
			return nil, err
		}
		seal.partial = true
	}
	if err := s.finishInventory(ctx, id, "partial", seal); err != nil {
		return nil, err
	}
	return seal, nil
}

// Recheck the head inside the settlement writer. Apply the same boundary
// predicate as the independent reader, substituting only the verified state
// of this inventory. In particular, a partial file set is not a complete one.
func (u *UsageSettlement) readBoundary(ctx context.Context, tx *sql.Tx, at *sql.NullString) error {
	state := "complete"
	if u.partial {
		state = "partial"
	}
	var captured string
	var eligible bool
	err := tx.QueryRowContext(ctx, `SELECT i.captured_at,`+telemetryInventoryBoundary+` AND (SELECT revision FROM serving_generation WHERE singleton=1)=?
 FROM (SELECT inventory_id,captured_at,source_count,? AS state FROM inventory_runs
 WHERE `+currentUsageInventory+` AND epoch=? AND inventory_runs.state='pending') i`, u.revision, state, u.id, u.epoch).Scan(&captured, &eligible)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrCoverageConflict
	}
	if err != nil {
		return err
	}
	// A partial seal cannot promote the head. If evidence changed, settle
	// only against a previous boundary. Complete proof must still be current.
	if !eligible && !u.partial {
		return ErrCoverageConflict
	}
	if eligible && (!at.Valid || captured > at.String) {
		*at = sql.NullString{String: captured, Valid: true}
	}
	return nil
}

// SettleUsageInventory reports the two commit outcomes separately. Never
// promote on a rollback, a cancelled resolution, or a replaced head.
func (s *Store) SettleUsageInventory(ctx context.Context, u *UsageSettlement, now time.Time, after time.Duration) (TelemetrySettleResult, error, error) {
	if u == nil || u.core != s || !u.used.CompareAndSwap(false, true) {
		return TelemetrySettleResult{}, ErrCoverageConflict, nil
	}
	result, err := s.settleTelemetry(ctx, now, after, u)
	if err != nil && err != ErrTelemetrySourceIdentityPending {
		return TelemetrySettleResult{}, err, nil
	}
	return result, err, s.resolveUsageSettlement(ctx, u, err != nil)
}

func (s *Store) resolveUsageSettlement(ctx context.Context, u *UsageSettlement, pending bool) error {
	if u == nil || u.core != s || s.isSessionIndex() || s.readOnly {
		return ErrCoverageConflict
	}
	state := "complete"
	if pending || u.partial {
		state = "partial"
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A later source write may have invalidated the evidence. Match the
	// revision including our own settlement writes, observed before COMMIT.
	result, err := tx.ExecContext(ctx, `UPDATE inventory_runs SET state=? WHERE `+currentUsageInventory+`
 AND epoch=? AND state='pending' AND (SELECT revision FROM serving_generation WHERE singleton=1)=?`, state, u.id, u.epoch, u.revision)
	if err != nil {
		return err
	}
	if err = requireOneRow(result, nil); errors.Is(err, ErrCoverageConflict) && u.confirmed == state {
		// A duplicate confirmation is a no-op, never another settlement.
		var confirmed bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM inventory_runs WHERE `+currentUsageInventory+`
 AND epoch=? AND state=?)`, u.id, u.epoch, state).Scan(&confirmed); err != nil {
			return err
		}
		if !confirmed {
			return ErrCoverageConflict
		}
		return nil
	} else if err != nil {
		return err
	}
	if err = requireOneRow(tx.ExecContext(ctx, `UPDATE serving_generation SET revision=revision+1 WHERE singleton=1`)); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	u.confirmed = state
	return s.reclaimInventories(ctx, state == "partial")
}

func (s *Store) finishInventory(ctx context.Context, id, state string, seal *UsageSettlement) error {
	if state != "complete" && state != "partial" && state != "paused" && state != "failed" {
		return errors.New("invalid inventory terminal state")
	}
	var tx *sql.Tx
	var release func()
	var err error
	if state == "complete" {
		// Completion reads coverage before writing the terminal state, so it
		// reserves the writer first; see beginReservedWrite.
		tx, release, err = beginReservedWrite(ctx, s.DB, "UPDATE inventory_runs SET state=state WHERE 0")
	} else {
		tx, err = s.DB.BeginTx(ctx, nil)
		release = func() { _ = tx.Rollback() }
	}
	if err != nil {
		return err
	}
	defer func() { release() }()
	if state == "complete" {
		var total, committed, expected int
		if err = tx.QueryRowContext(ctx, `SELECT i.source_count,count(c.source_path),coalesce(sum(c.state='complete' AND (c.committed_end=c.captured_end OR c.committed_token=c.captured_token)),0) FROM inventory_runs i LEFT JOIN source_domain_checkpoints c ON c.inventory_id=i.inventory_id WHERE i.inventory_id=? GROUP BY i.inventory_id`, id).Scan(&expected, &total, &committed); err != nil {
			return err
		}
		if expected != total || total != committed {
			return ErrCoverageIncomplete
		}
		// Containers bind their own round and registration; checking them here
		// also covers a run without any member.
		if err = s.verifyContainers(ctx, tx, id, nil); err != nil {
			return err
		}
	}
	condition := "inventory_id=?"
	if seal != nil {
		// Claim only this pending head and record the verified generation
		// under the same writer reservation. No terminal revision yet.
		state = "pending"
		condition = currentUsageInventory
	}
	result, err := tx.ExecContext(ctx, `UPDATE inventory_runs SET state=? WHERE `+condition+` AND state='pending'`, state, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		if seal != nil {
			return ErrCoverageConflict
		}
		return errors.New("inventory is not pending")
	}
	if seal != nil {
		if err = tx.QueryRowContext(ctx, `SELECT epoch,(SELECT revision FROM serving_generation WHERE singleton=1) FROM inventory_runs WHERE `+currentUsageInventory+` AND state='pending'`, id).Scan(&seal.epoch, &seal.revision); err != nil {
			return err
		}
		return tx.Commit()
	}
	// Advance the revision for terminal coverage, including a zero-source run.
	if _, err = tx.ExecContext(ctx, `UPDATE serving_generation SET revision=revision+1 WHERE singleton=1`); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// Return the connection before reclaim needs one from the pool.
	release()
	release = func() {}
	if state != "complete" && !s.isSessionIndex() {
		return s.reclaimInventories(ctx, true)
	}
	return s.reclaimSupersededInventories(ctx)
}

// Reclaim in bounded transactions. Keep the head and the most recent
// complete inventory. An interrupted or partial usage round must instead
// retain the previous eligible telemetry boundary, even if update_pending.
// Never remove another acceptance's staged, pending inventory.
func (s *Store) reclaimSupersededInventories(ctx context.Context) error {
	return s.reclaimInventories(ctx, false)
}

func (s *Store) reclaimInventories(ctx context.Context, retainPriorBoundary bool) error {
	boundary := "i.state='complete'"
	if retainPriorBoundary {
		boundary = telemetryInventoryBoundary + " AND i.inventory_id NOT IN (SELECT inventory_id FROM domain_coverage_heads)"
	}
	obsolete := `state<>'pending' AND inventory_id NOT IN (SELECT inventory_id FROM domain_coverage_heads)
 AND inventory_id<>coalesce((SELECT i.inventory_id FROM inventory_runs i WHERE ` + boundary + ` ORDER BY i.captured_at DESC,i.inventory_id DESC LIMIT 1),'')`
	for {
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		checkpoints, err := tx.ExecContext(ctx, `DELETE FROM source_domain_checkpoints WHERE rowid IN (SELECT rowid FROM source_domain_checkpoints WHERE inventory_id IN (SELECT inventory_id FROM inventory_runs WHERE `+obsolete+`) LIMIT ?)`, inventoryInsertBatch)
		if err != nil {
			tx.Rollback()
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM inventory_containers WHERE inventory_id IN (SELECT inventory_id FROM inventory_runs WHERE `+obsolete+`)
			AND NOT EXISTS(SELECT 1 FROM source_domain_checkpoints c WHERE c.inventory_id=inventory_containers.inventory_id)`); err != nil {
			tx.Rollback()
			return err
		}
		runs, err := tx.ExecContext(ctx, `DELETE FROM inventory_runs WHERE inventory_id IN (SELECT inventory_id FROM inventory_runs WHERE `+obsolete+` AND NOT EXISTS(SELECT 1 FROM source_domain_checkpoints c WHERE c.inventory_id=inventory_runs.inventory_id) LIMIT ?)`, inventoryInsertBatch)
		if err != nil {
			tx.Rollback()
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		removedCheckpoints, _ := checkpoints.RowsAffected()
		removedRuns, _ := runs.RowsAffected()
		if removedCheckpoints+removedRuns == 0 {
			return nil
		}
	}
}

// ReadSourceCoverage is stored-only. Legacy absence is unknown; SQL failures
// are errors, never manufactured complete coverage.
func (s *Store) ReadSourceCoverage(ctx context.Context) (SourceCoverage, error) {
	var present, containers bool
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='domain_coverage_heads'),
	  EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='inventory_containers')`).Scan(&present, &containers); err != nil {
		return SourceCoverage{}, err
	}
	if !present {
		return SourceCoverage{State: "unknown"}, nil
	}
	// Coverage storage version 1, read without upgrading it, has neither
	// containers nor tokens.
	bound, containerCount := `c.committed_end=c.captured_end`, `0`
	if containers {
		bound = `(c.committed_end=c.captured_end OR c.committed_token=c.captured_token)`
		containerCount = `(SELECT count(*) FROM inventory_containers k WHERE k.inventory_id=i.inventory_id)`
	}
	var coverage SourceCoverage
	var runState string
	var slots int
	epochTable := s.epochTable()
	query := fmt.Sprintf(`SELECT i.inventory_id,i.captured_at,i.source_count,i.state,(SELECT count(*) FROM source_domain_checkpoints c WHERE c.inventory_id=i.inventory_id AND c.state='complete' AND %s),%s FROM domain_coverage_heads h JOIN inventory_runs i ON i.inventory_id=h.inventory_id JOIN %s g ON g.singleton=h.singleton AND g.epoch=i.epoch WHERE h.singleton=1`, bound, containerCount, epochTable)
	err := s.DB.QueryRowContext(ctx, query).Scan(&coverage.InventoryID, &coverage.ObservedAt, &coverage.Sources, &runState, &coverage.Committed, &slots)
	if errors.Is(err, sql.ErrNoRows) {
		return SourceCoverage{State: "unknown"}, nil
	}
	if err != nil {
		return SourceCoverage{}, err
	}
	if slots > 0 && runState == "complete" {
		if err := s.verifyCompleteRun(ctx, coverage.InventoryID); errors.Is(err, ErrCoverageIncomplete) {
			runState = "partial"
		} else if err != nil {
			return SourceCoverage{}, err
		}
	}
	coverage.State = "partial"
	if runState == "complete" && coverage.Committed == coverage.Sources {
		coverage.State = "complete"
	} else if runState == "update_pending" || (runState == "pending" && coverage.Committed == 0) {
		coverage.State = "update_pending"
	}
	if coverage.State == "complete" && epochTable == "derived_snapshot_generation" {
		var present, pending bool
		if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master
		  WHERE type='table' AND name='usage_correction_evidence')`).Scan(&present); err != nil {
			return SourceCoverage{}, err
		}
		if present {
			if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_correction_evidence WHERE kind='pending')`).Scan(&pending); err != nil {
				return SourceCoverage{}, err
			}
			if pending {
				coverage.State = "partial"
			}
		}
	}
	return coverage, nil
}
