package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// TelemetrySourcePrefix marks usage facts and session-index sources that the
// OTel reconciler owns. They are never files: inventory and orphan cleanup
// skip them, and they never count as JSONL evidence.
const TelemetrySourcePrefix = "otel:"

// TelemetrySessionSourceKind is the verifiable source marker of a session
// whose usage exists only in OTel (a Codex background request).
const TelemetrySessionSourceKind = "codex-otel-background"

// Telemetry storage keeps sanitized OTel observations beside the canonical
// usage facts. The historical trigger is removed by the source identity
// migration when per-execution settlement becomes available.
func initializeTelemetryStorage(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE telemetry_observations (
 observation_key TEXT PRIMARY KEY,
 source TEXT NOT NULL CHECK(source IN ('receiver','import')),
 producer TEXT NOT NULL, producer_version TEXT NOT NULL, originator TEXT NOT NULL,
 event_name TEXT NOT NULL, event_kind TEXT NOT NULL, transport TEXT NOT NULL,
 record_at TEXT NOT NULL, observed_at TEXT NOT NULL, received_at TEXT NOT NULL,
 model TEXT NOT NULL, response_id TEXT NOT NULL, request_id TEXT NOT NULL,
 attempt_id TEXT NOT NULL, thread_id TEXT NOT NULL, source_class TEXT NOT NULL,
 input_tokens INTEGER, output_tokens INTEGER, cached_tokens INTEGER,
 cache_write_tokens INTEGER, reasoning_tokens INTEGER, total_tokens INTEGER,
 metered INTEGER NOT NULL CHECK(metered IN (0,1)),
 support_entry TEXT NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('capture_only','pending','jsonl_owned','otel_owned','conflict','invalid','unmetered')),
 reason TEXT NOT NULL
);
CREATE INDEX telemetry_observations_thread ON telemetry_observations(thread_id, state);
CREATE INDEX telemetry_observations_state ON telemetry_observations(state);
CREATE TABLE telemetry_contributions (
 observation_key TEXT PRIMARY KEY REFERENCES telemetry_observations(observation_key),
 event_key TEXT NOT NULL UNIQUE
);
CREATE TABLE telemetry_sessions (
 client TEXT NOT NULL, session_id TEXT NOT NULL,
 source_kind TEXT NOT NULL, model TEXT NOT NULL,
 first_at TEXT NOT NULL, last_at TEXT NOT NULL,
 support_entry TEXT NOT NULL, settled_at TEXT NOT NULL,
 PRIMARY KEY(client, session_id)
);
CREATE TABLE telemetry_journal_cursor (
 singleton INTEGER PRIMARY KEY CHECK(singleton = 1),
 segment INTEGER NOT NULL, offset INTEGER NOT NULL
);
INSERT INTO telemetry_journal_cursor(singleton, segment, offset) VALUES (1, 0, 0);
CREATE TABLE telemetry_coverage (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 kind TEXT NOT NULL CHECK(kind IN ('listening','gap')),
 started_at TEXT NOT NULL, ended_at TEXT NOT NULL, reason TEXT NOT NULL
);
-- A late JSONL fact for an otel_owned conversation retracts every OTel
-- contribution, its session record and marker in the transaction that writes
-- the JSONL fact, so no committed state holds two contributions.
CREATE TRIGGER telemetry_jsonl_retracts_otel AFTER INSERT ON usage_events
WHEN NEW.client = 'codex' AND substr(NEW.source_path, 1, 5) <> 'otel:'
 AND EXISTS (SELECT 1 FROM telemetry_sessions WHERE client = 'codex' AND session_id = NEW.session_id)
BEGIN
 DELETE FROM telemetry_contributions WHERE observation_key IN
  (SELECT observation_key FROM telemetry_observations WHERE thread_id = NEW.session_id);
 UPDATE telemetry_observations SET state = 'jsonl_owned', reason = 'jsonl_evidence'
  WHERE thread_id = NEW.session_id AND state IN ('pending','otel_owned');
 DELETE FROM usage_events WHERE client = 'codex' AND session_id = NEW.session_id AND substr(source_path, 1, 5) = 'otel:';
 DELETE FROM telemetry_sessions WHERE client = 'codex' AND session_id = NEW.session_id;
 UPDATE usage_sessions SET
  first_at = (SELECT min(event_at) FROM usage_events WHERE client = 'codex' AND session_id = NEW.session_id),
  last_at = (SELECT max(event_at) FROM usage_events WHERE client = 'codex' AND session_id = NEW.session_id)
  WHERE client = 'codex' AND session_id = NEW.session_id;
END;`)
	return err
}

// TelemetryObservation is one sanitized, allowlisted record. Token counts are
// nil when the producer did not send them; nil is never read as zero.
type TelemetryObservation struct {
	Key              string
	Source           string
	Producer         string
	ProducerVersion  string
	Originator       string
	EventName        string
	EventKind        string
	Transport        string
	RecordAt         string
	ObservedAt       string
	ReceivedAt       string
	Model            string
	ResponseID       string
	RequestID        string
	AttemptID        string
	ThreadID         string
	SourceClass      string
	InputTokens      *int64
	OutputTokens     *int64
	CachedTokens     *int64
	CacheWriteTokens *int64
	ReasoningTokens  *int64
	TotalTokens      *int64
	Metered          bool
	// SupportEntry names the verified support-table entry, empty when the
	// producer, version, transport or event shape is not supported.
	SupportEntry string
	State        string
	Reason       string
}

// TelemetryCursor is the first journal byte not yet normalized.
type TelemetryCursor struct {
	Segment int64
	Offset  int64
}

// TelemetryApplyResult counts what one batch did to the observation table.
type TelemetryApplyResult struct {
	Inserted    int
	Duplicate   int
	Pending     int
	CaptureOnly int
	Conflict    int
	Invalid     int
	Unmetered   int
	// Changed reports a counted change made while normalizing observations.
	Changed bool
}

const TelemetryIncompleteCountsReason = "token_components_missing"

// ErrTelemetryCursorMoved reports that another consumer advanced the journal
// cursor first; the caller rereads the cursor instead of applying twice.
var ErrTelemetryCursorMoved = errors.New("telemetry journal cursor moved")

// ApplyTelemetryObservations stores a batch of observations idempotently and,
// when from is set, advances the journal cursor in the same transaction. A
// replayed observation key is a no-op. A receiver record without usage only
// proves reception, so at most one per telemetryReceptionInterval is stored;
// the others are counted as unmetered and add no row. A metered observation that disagrees
// with another metered observation of the same conversation and record time
// marks both as conflict; neither value is preferred or counted.
func (s *Store) ApplyTelemetryObservations(ctx context.Context, batch []TelemetryObservation, from, to *TelemetryCursor) (TelemetryApplyResult, error) {
	var result TelemetryApplyResult
	tx, release, err := beginTelemetryWrite(ctx, s.DB)
	if err != nil {
		var coded interface{ Code() int }
		if errors.As(err, &coded) && coded.Code() == 5 {
			return result, fmt.Errorf("%w: telemetry writer: %w", ErrStateBusy, err)
		}
		return result, err
	}
	defer release()
	restoreCoverage, err := PreserveSourceCoverage(ctx, tx)
	if err != nil {
		return result, err
	}
	if from != nil {
		var current TelemetryCursor
		if err := tx.QueryRowContext(ctx, `SELECT segment, offset FROM telemetry_journal_cursor WHERE singleton = 1`).Scan(&current.Segment, &current.Offset); err != nil {
			return result, err
		}
		if current != *from {
			return result, ErrTelemetryCursorMoved
		}
	}
	var evidence rolloutSources // this transaction writes observations only
	for _, observation := range batch {
		if (observation.Metered || observation.State == "pending" || observation.State == "otel_owned") && (observation.InputTokens == nil || observation.OutputTokens == nil) {
			observation.Metered, observation.SupportEntry = false, ""
			observation.State, observation.Reason = "capture_only", TelemetryIncompleteCountsReason
		}
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM telemetry_observations WHERE observation_key = ?`, observation.Key).Scan(&exists); err != nil {
			return result, err
		}
		if exists != 0 {
			result.Duplicate++
			continue
		}
		if observation.State == "unmetered" && observation.Source == "receiver" {
			recent, err := telemetryReceptionRecent(ctx, tx, observation.ReceivedAt)
			if err != nil {
				return result, err
			}
			if recent {
				result.Unmetered++
				continue
			}
		}
		if observation.Metered && observation.ThreadID != "" && observation.RecordAt != "" {
			conflict, err := telemetryConflicts(ctx, tx, observation)
			if err != nil {
				return result, err
			}
			if conflict {
				observation.State, observation.Reason = "conflict", "token_counts_disagree"
				if err := markUncountedTelemetryConflicts(ctx, tx, observation); err != nil {
					return result, err
				}
				// The disputed records leave the count of their thread.
				if thread := codexThreadKey(observation.ThreadID); thread != "" && observation.ResponseID == "" && codexRecountHints {
					if err := wakeCodexRecount(ctx, tx, thread, telemetryReceivedAt(observation).UnixMilli()); err != nil {
						return result, err
					}
				}
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO telemetry_observations(
 observation_key, source, producer, producer_version, originator, event_name, event_kind, transport,
 record_at, observed_at, received_at, model, response_id, request_id, attempt_id, thread_id, source_class,
 input_tokens, output_tokens, cached_tokens, cache_write_tokens, reasoning_tokens, total_tokens,
 metered, support_entry, state, reason) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			observation.Key, observation.Source, observation.Producer, observation.ProducerVersion, observation.Originator,
			observation.EventName, observation.EventKind, observation.Transport, observation.RecordAt, observation.ObservedAt,
			observation.ReceivedAt, observation.Model, observation.ResponseID, observation.RequestID, observation.AttemptID,
			observation.ThreadID, observation.SourceClass, nullableInt(observation.InputTokens), nullableInt(observation.OutputTokens),
			nullableInt(observation.CachedTokens), nullableInt(observation.CacheWriteTokens), nullableInt(observation.ReasoningTokens),
			nullableInt(observation.TotalTokens), boolInt(observation.Metered), observation.SupportEntry, observation.State, observation.Reason); err != nil {
			return result, err
		}
		result.Inserted++
		if err := stopOnIncomingMismatch(ctx, tx, observation); err != nil {
			return result, err
		}
		switch observation.State {
		case "pending":
			if err := suppressCoveredTelemetry(ctx, tx, &evidence, observation.Key); err != nil {
				return result, err
			}
			if err := orderCodexRecount(ctx, tx, observation); err != nil {
				return result, err
			}
			result.Pending++
		case "capture_only":
			result.CaptureOnly++
		case "conflict":
			result.Conflict++
		case "invalid":
			result.Invalid++
		default:
			result.Unmetered++
		}
	}
	if to != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE telemetry_journal_cursor SET segment = ?, offset = ? WHERE singleton = 1`, to.Segment, to.Offset); err != nil {
			return result, err
		}
	}
	if err := restoreCoverage(); err != nil {
		return result, err
	}
	return result, tx.Commit()
}

// telemetryReceptionInterval spaces the stored receiver records that carry no
// usage. They never reach ownership, conflict or contribution decisions.
const telemetryReceptionInterval = time.Minute

func telemetryReceptionRecent(ctx context.Context, tx *sql.Tx, receivedAt string) (bool, error) {
	var last sql.NullString
	err := tx.QueryRowContext(ctx, telemetryLastReceivedSQL, "unmetered", "unmetered", "unmetered").Scan(&last)
	if err != nil {
		return false, err
	}
	stored, storedErr := time.Parse(time.RFC3339Nano, last.String)
	received, receivedErr := time.Parse(time.RFC3339Nano, receivedAt)
	elapsed := received.Sub(stored)
	// A clock set back is not a burst: the record is stored.
	return storedErr == nil && receivedErr == nil && elapsed >= 0 && elapsed < telemetryReceptionInterval, nil
}

// orderCodexRecount guarantees that the thread of a new local observation
// without a response ID is reviewed once it is due.
func orderCodexRecount(ctx context.Context, tx *sql.Tx, observation TelemetryObservation) error {
	thread := codexThreadKey(observation.ThreadID)
	if thread == "" || observation.Source != "receiver" || observation.ResponseID != "" || *observation.InputTokens+*observation.OutputTokens == 0 {
		return nil
	}
	due := codexDueMS(telemetryReceivedAt(observation).Add(codexRecountMaxDelay))
	if err := ensureCodexRecountThread(ctx, tx, thread, due); err != nil {
		return err
	}
	if codexRecountHints {
		if err := wakeCodexRecount(ctx, tx, thread, due); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE codex_recount_threads SET hold=json_set(hold,'$.waiting',COALESCE(json_extract(hold,'$.waiting'),0)+1) WHERE thread=?`, thread)
	return err
}

func telemetryReceivedAt(observation TelemetryObservation) time.Time {
	at, err := time.Parse(time.RFC3339Nano, observation.ReceivedAt)
	if err != nil {
		return time.UnixMilli(0)
	}
	return at
}

// stopOnIncomingMismatch compares a new observation with the measured response
// of the same ID. It does not depend on the record time, which can be missing.
func stopOnIncomingMismatch(ctx context.Context, tx *sql.Tx, observation TelemetryObservation) error {
	if !observation.Metered || observation.ResponseID == "" {
		return nil
	}
	return stopOnMeasuredMismatch(ctx, tx, telemetryExecution{key: observation.Key, source: observation.Source, response: observation.ResponseID,
		vector: UsageEvidenceVector{Input: *observation.InputTokens, Output: *observation.OutputTokens}}, telemetryReceivedAt(observation))
}

// telemetryInventoryBoundary selects the inventories that prove what the
// transcripts held when they were captured.
// A finite inventory with individually failed sources still settles unrelated
// threads. Pending plain tails and interrupted/reclaimed inventories do not
// establish this boundary, and an unpublished source's name blocks its own thread.
const telemetryInventoryBoundary = `(i.state IN ('complete','update_pending') OR
(i.state='partial' AND EXISTS(SELECT 1 FROM source_domain_checkpoints c WHERE c.inventory_id=i.inventory_id AND c.state='failed') AND
 (SELECT count(*) FROM source_domain_checkpoints c WHERE c.inventory_id=i.inventory_id AND c.state IN ('complete','failed'))=i.source_count))`

// TelemetryNeedsInventory reports observations that have waited long enough,
// but that no completed finite inventory has checked yet: pending ones, and
// ones an earlier version settled that wait for their recount. It does not
// grant ownership or bypass settlement.
func (s *Store) TelemetryNeedsInventory(ctx context.Context, now time.Time, settleAfter time.Duration) (bool, error) {
	var needed bool
	err := s.DB.QueryRowContext(ctx, `WITH boundary(at) AS (SELECT COALESCE(max(rtrim(i.captured_at,'Z')),'') FROM inventory_runs i WHERE `+telemetryInventoryBoundary+`)
	 SELECT EXISTS(SELECT 1 FROM telemetry_observations o,boundary WHERE o.state='pending' AND rtrim(o.received_at,'Z')<=?1 AND rtrim(o.received_at,'Z')>=boundary.at)
	 OR EXISTS(SELECT 1 FROM codex_recount_threads t CROSS JOIN boundary CROSS JOIN telemetry_observations o ON lower(o.thread_id)=t.thread AND o.state='jsonl_owned'
	   WHERE t.due_ms IS NOT NULL AND o.source='receiver' AND o.metered=1 AND +o.response_id='' AND o.observed_at<>''
	     AND o.reason IN (?2,?3,?4) AND rtrim(o.received_at,'Z')<=?1 AND rtrim(o.received_at,'Z')>=boundary.at)`,
		strings.TrimSuffix(formatTelemetryTime(now.Add(-settleAfter)), "Z"), codexReviewedReasons[0], codexReviewedReasons[1], codexReviewedReasons[2]).Scan(&needed)
	return needed, err
}

// telemetryConflictsSQL names the compared states instead of excluding
// invalid, unmetered and jsonl_owned. Together they are every state the table
// admits, and only equality on state can use an index: the thread comparison
// ignores case, and unmetered rows are almost the whole table. The sign keeps
// it off the response ID, which nearly every metered row leaves empty.
const telemetryConflictsSQL = `SELECT input_tokens, output_tokens, cached_tokens, cache_write_tokens, reasoning_tokens, total_tokens
 FROM telemetry_observations WHERE lower(thread_id) = lower(?) AND record_at = ? AND +response_id=? AND request_id=? AND attempt_id=?
   AND metered = 1 AND state IN ('capture_only','pending','otel_owned','conflict')`

func telemetryConflicts(ctx context.Context, tx *sql.Tx, observation TelemetryObservation) (bool, error) {
	rows, err := tx.QueryContext(ctx, telemetryConflictsSQL,
		observation.ThreadID, observation.RecordAt, observation.ResponseID, observation.RequestID, observation.AttemptID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	mine := []*int64{observation.InputTokens, observation.OutputTokens, observation.CachedTokens, observation.CacheWriteTokens, observation.ReasoningTokens}
	for rows.Next() {
		var values [5]sql.NullInt64
		var total sql.NullInt64
		if err := rows.Scan(&values[0], &values[1], &values[2], &values[3], &values[4], &total); err != nil {
			return false, err
		}
		for i, value := range values {
			if value.Valid != (mine[i] != nil) || (value.Valid && value.Int64 != *mine[i]) {
				return true, nil
			}
		}
		// The total is redundant when the components are known. Older
		// journal rows can lack it even though the producer supplied it.
		if total.Valid && observation.TotalTokens != nil && total.Int64 != *observation.TotalTokens {
			return true, nil
		}
	}
	return false, rows.Err()
}

// A conflicting delivery is not proof that an already counted execution
// was wrong. Keep its contribution until an independently proved correction.
func markUncountedTelemetryConflicts(ctx context.Context, tx *sql.Tx, observation TelemetryObservation) error {
	_, err := tx.ExecContext(ctx, `UPDATE telemetry_observations SET state='conflict',reason='token_counts_disagree'
	  WHERE lower(thread_id)=lower(?) AND record_at=? AND +response_id=? AND request_id=? AND attempt_id=? AND metered=1
	  AND state IN ('pending','capture_only','conflict')
	  AND NOT EXISTS(SELECT 1 FROM telemetry_contributions c WHERE c.observation_key=telemetry_observations.observation_key)`,
		observation.ThreadID, observation.RecordAt, observation.ResponseID, observation.RequestID, observation.AttemptID)
	return err
}

func deleteContribution(ctx context.Context, tx *sql.Tx, observationKey string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM usage_events WHERE event_key = (SELECT event_key FROM telemetry_contributions WHERE observation_key = ?)`, observationKey); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM telemetry_contributions WHERE observation_key = ?`, observationKey)
	return err
}

// TelemetrySettleResult reports what one settle pass changed.
type TelemetrySettleResult struct {
	Owned     int
	Retracted int
	Restored  int
	Changed   bool
}

// beginTelemetryWrite reserves the core writer before ingestion or settlement
// reads its snapshot, including source coverage and the journal cursor.
func beginTelemetryWrite(ctx context.Context, db *sql.DB) (*sql.Tx, func(), error) {
	return beginReservedWrite(ctx, db, "UPDATE telemetry_observations SET state=state WHERE 0")
}

// beginReservedWrite takes the writer lock with reserve, a no-op write that
// changes no rows and fires no row triggers, before the transaction reads. A
// deferred transaction that reads first and a concurrent commit fail the later
// write with SQLITE_BUSY_SNAPSHOT, which the busy timeout cannot wait out.
// Only lock acquisition retries, within the connection's own busy timeout and
// honoring cancellation; the timeout is restored before the pinned connection
// returns to the pool. release rolls back an uncommitted transaction and
// returns the connection.
func beginReservedWrite(ctx context.Context, db *sql.DB, reserve string) (*sql.Tx, func(), error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, nil, err
	}
	var timeout int
	if err = conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeout); err != nil {
		conn.Close()
		return nil, nil, err
	}
	var tx *sql.Tx
	release := func() {
		if tx != nil {
			_ = tx.Rollback()
		}
		if _, restoreErr := conn.ExecContext(context.Background(), fmt.Sprintf("PRAGMA busy_timeout=%d", timeout)); restoreErr != nil {
			// Never leak an altered timeout into another pool user's transaction.
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
		_ = conn.Close()
	}
	if _, err = conn.ExecContext(ctx, "PRAGMA busy_timeout=0"); err != nil {
		release()
		return nil, nil, err
	}
	if tx, err = conn.BeginTx(ctx, nil); err != nil {
		release()
		return nil, nil, err
	}
	deadline := time.Now().Add(time.Duration(timeout) * time.Millisecond)
	for {
		if err = ctx.Err(); err != nil {
			break
		}
		_, err = tx.ExecContext(ctx, reserve)
		if err == nil {
			break
		}
		var coded interface{ Code() int }
		if !errors.As(err, &coded) || coded.Code() != 5 || time.Until(deadline) <= 0 {
			break
		}
		timer := time.NewTimer(min(10*time.Millisecond, time.Until(deadline)))
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
		if ctx.Err() != nil {
			err = ctx.Err()
			break
		}
	}
	if err == nil {
		_, err = conn.ExecContext(ctx, fmt.Sprintf("PRAGMA busy_timeout=%d", timeout))
	}
	if err != nil {
		release()
		return nil, nil, err
	}
	return tx, release, nil
}

// SettleTelemetry reconciles pending observations against reduced rollout
// executions, and then reviews the threads whose recount is due. Promotion
// still requires the waiting period and complete inventory. Existing counted
// contributions are restored after rebuild only while the observation still
// owns them.
func (s *Store) SettleTelemetry(ctx context.Context, now time.Time, settleAfter time.Duration) (TelemetrySettleResult, error) {
	return s.settleTelemetry(ctx, now, settleAfter, settleDirect)
}

func (s *Store) settleTelemetry(ctx context.Context, now time.Time, settleAfter time.Duration, mode telemetrySettlementMode) (result TelemetrySettleResult, err error) {
	// A later review may fail. Keep the ordinary transaction's provisional
	// counters separate until its commit has been acknowledged.
	var ordinary TelemetrySettleResult
	var spans settlementSpans
	tx, release, err := beginTelemetryWrite(ctx, s.DB)
	if err != nil {
		return result, err
	}
	defer release()
	restoreCoverage, err := PreserveSourceCoverage(ctx, tx)
	if err != nil {
		return result, err
	}
	if err := quarantineUncountedIncompleteTelemetry(ctx, tx); err != nil {
		return result, err
	}
	var inventoryAt sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT max(i.captured_at) FROM inventory_runs i WHERE `+telemetryInventoryBoundary).Scan(&inventoryAt); err != nil {
		return result, err
	}
	sources := telemetrySourceThreads{ready: true}
	needed, err := telemetrySettleNeedsSources(ctx, tx)
	if err != nil {
		return result, err
	}
	if needed {
		if sources, err = readTelemetrySourceThreads(ctx, tx); err != nil {
			return result, err
		}
	}
	ready := sources.ready
	if ready {
		if _, err := readmitTelemetry(ctx, tx, TelemetryReadmissionLimit); err != nil {
			return result, err
		}
	}
	threads, err := queryStrings(ctx, tx, `SELECT DISTINCT CASE WHEN length(thread_id)=36 THEN lower(thread_id) ELSE thread_id END
	  FROM telemetry_observations WHERE thread_id <> '' AND state IN ('pending','otel_owned')`)
	if err != nil {
		return result, err
	}
	cutoff := formatTelemetryTime(now.Add(-settleAfter))
	var evidence rolloutSources // settlement writes OTel contributions only
	for _, thread := range threads {
		if !ready {
			continue
		}
		pending, err := telemetryExecutions(ctx, tx, ` WHERE lower(o.thread_id)=lower(?) AND o.state='pending' AND o.metered=1 ORDER BY o.observation_key`, thread)
		if err != nil {
			return result, err
		}
		var executes bool
		if len(pending) > 0 {
			if executes, err = codexThreadExecutes(ctx, tx, &evidence, thread); err != nil {
				return result, err
			}
		}
		var facts []RolloutExecution
		if executes && slices.ContainsFunc(pending, func(o telemetryExecution) bool { return !o.recounted() }) {
			if facts, err = rolloutExecutions(ctx, tx, &evidence, thread); err != nil {
				return result, err
			}
		}
		for _, observation := range pending {
			blocked := executes
			if !observation.recounted() {
				if _, blocked, err = reconcilePendingTelemetry(ctx, tx, observation, facts); err != nil {
					return result, err
				}
			} else if !blocked {
				// Without an execution of its own the request can still be one
				// that a parent transcript shows.
				if blocked, err = codexCountsProjected(ctx, tx, observation.vector); err != nil {
					return result, err
				}
			}
			if blocked {
				continue
			}
			if sources.retainedLegacy[strings.ToLower(thread)] {
				// The old path reserves admission without supplying execution
				// proof to comparison or touching an owned contribution.
				if observation.response == "" {
					if err := suppressPendingTelemetry(ctx, tx, observation, telemetryRetainedReason); err != nil {
						return result, err
					}
				}
				continue
			}
			if !inventoryAt.Valid || sources.unpublished[strings.ToLower(thread)] {
				continue
			}
			settled, err := tx.ExecContext(ctx, `UPDATE telemetry_observations SET state='otel_owned',reason=?
			  WHERE observation_key=? AND state='pending' AND received_at<=? AND received_at<?`, telemetryBackgroundReason, observation.key, cutoff, inventoryAt.String)
			if err != nil {
				return result, err
			}
			if n, err := settled.RowsAffected(); err != nil {
				return result, err
			} else if n > 0 {
				ordinary.Owned += int(n)
				ordinary.Changed = true
			}
		}
		restored, err := ensureContributions(ctx, tx, `lower(o.thread_id)=lower(?)`, thread)
		if err != nil {
			return result, err
		}
		if restored > 0 {
			ordinary.Restored += restored
			ordinary.Changed = true
		}
		if err := syncTelemetrySessionWithSpans(ctx, tx, &evidence, thread, now, &spans); err != nil {
			return result, err
		}
	}
	if err := restoreCoverage(); err != nil {
		return result, err
	}
	receipt, err := prepareTelemetryReceipt(ctx, tx, mode == settleReceiver, ordinary.Changed)
	if err != nil {
		return result, err
	}
	if err := receipt.outcome(tx.Commit()); err != nil {
		return result, err
	}
	result = ordinary
	release()
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := s.recountCodexTelemetry(ctx, now, settleAfter, &result, mode == settleReceiver); err != nil {
		return result, err
	}
	if !ready {
		return result, ErrTelemetrySourceIdentityPending
	}
	return result, nil
}

// An older receiver could mark an incomplete candidate ready. Quarantine
// candidates without a contribution and leave already counted facts in place.
func quarantineUncountedIncompleteTelemetry(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `UPDATE telemetry_observations SET state='capture_only',reason=?,metered=0,support_entry=''
	  WHERE state IN ('pending','otel_owned') AND (input_tokens IS NULL OR output_tokens IS NULL)
	  AND NOT EXISTS(SELECT 1 FROM telemetry_contributions c WHERE c.observation_key=telemetry_observations.observation_key)`,
		TelemetryIncompleteCountsReason)
	return err
}

// ensureContributions writes the usage_events row of every otel_owned
// observation the clause selects that does not have one.
func ensureContributions(ctx context.Context, tx *sql.Tx, clause string, value any) (int, error) {
	rows, err := tx.QueryContext(ctx, `SELECT o.observation_key, o.thread_id, o.record_at, o.received_at, o.model, o.input_tokens, o.cached_tokens, o.output_tokens, o.cache_write_tokens
 FROM telemetry_observations o WHERE `+clause+` AND o.state = 'otel_owned' AND o.metered=1 AND o.input_tokens IS NOT NULL AND o.output_tokens IS NOT NULL
 AND NOT EXISTS (SELECT 1 FROM telemetry_contributions c JOIN usage_events e ON e.event_key = c.event_key WHERE c.observation_key = o.observation_key)`, value)
	if err != nil {
		return 0, err
	}
	type missingContribution struct {
		key, thread, recordAt, receivedAt, model string
		input, cached, output, cacheWrite        sql.NullInt64
	}
	var missing []missingContribution
	for rows.Next() {
		var item missingContribution
		if err := rows.Scan(&item.key, &item.thread, &item.recordAt, &item.receivedAt, &item.model, &item.input, &item.cached, &item.output, &item.cacheWrite); err != nil {
			rows.Close()
			return 0, err
		}
		missing = append(missing, item)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	for _, item := range missing {
		eventKey, thread := TelemetrySourcePrefix+item.key, item.thread
		if canonical, valid := NormalizeThreadID(thread); valid {
			thread = canonical
		}
		at := item.recordAt
		if at == "" {
			at = item.receivedAt
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,cache_write_tokens,source_path,source_offset)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,0) ON CONFLICT(event_key) DO NOTHING`,
			eventKey, "codex", thread, item.key, at, item.model, item.input.Int64, item.cached.Int64, item.output.Int64, item.cacheWrite.Int64, eventKey); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO telemetry_contributions(observation_key, event_key) VALUES(?, ?) ON CONFLICT(observation_key) DO UPDATE SET event_key = excluded.event_key`, item.key, eventKey); err != nil {
			return 0, err
		}
	}
	return len(missing), nil
}

// syncTelemetrySession updates the OTel marker and the billing session span
// after an individual contribution changes. A thread with any transcript
// execution is an ordinary session, whatever part of it telemetry counts.
func syncTelemetrySession(ctx context.Context, tx *sql.Tx, sources *rolloutSources, thread string, now time.Time) error {
	return syncTelemetrySessionWithSpans(ctx, tx, sources, thread, now, nil)
}

func syncTelemetrySessionWithSpans(ctx context.Context, tx *sql.Tx, sources *rolloutSources, thread string, now time.Time, spans *settlementSpans) error {
	executes, err := codexThreadExecutes(ctx, tx, sources, thread)
	if err != nil {
		return err
	}
	// Older contributions keep the spelling their observation came with.
	sessions, err := queryStrings(ctx, tx, `SELECT ?1 UNION SELECT e.session_id FROM telemetry_observations o
	  JOIN telemetry_contributions c USING(observation_key) JOIN usage_events e ON e.event_key=c.event_key
	  WHERE lower(o.thread_id)=lower(?1) AND o.state='otel_owned' AND o.metered=1`, thread)
	if err != nil {
		return err
	}
	for _, session := range sessions {
		if err := syncTelemetryMarker(ctx, tx, session, executes, now); err != nil {
			return err
		}
		if err := spans.sync(ctx, tx, session); err != nil {
			return err
		}
	}
	return nil
}

func syncTelemetryMarker(ctx context.Context, tx *sql.Tx, thread string, executes bool, now time.Time) error {
	var count int
	var first, last, model sql.NullString
	if !executes {
		if err := tx.QueryRowContext(ctx, `SELECT count(*), min(event_at), max(event_at),
 (SELECT model FROM usage_events WHERE client = 'codex' AND session_id = ? AND substr(source_path, 1, 5) = 'otel:' ORDER BY event_at DESC, event_key DESC LIMIT 1)
 FROM usage_events WHERE client = 'codex' AND session_id = ? AND substr(source_path, 1, 5) = 'otel:'`, thread, thread).Scan(&count, &first, &last, &model); err != nil {
			return err
		}
	}
	if count == 0 {
		_, err := tx.ExecContext(ctx, `DELETE FROM telemetry_sessions WHERE client='codex' AND session_id=?`, thread)
		return err
	}
	var support string
	if err := tx.QueryRowContext(ctx, `SELECT support_entry FROM telemetry_observations WHERE lower(thread_id) = lower(?) AND state = 'otel_owned' AND metered = 1 ORDER BY record_at DESC LIMIT 1`, thread).Scan(&support); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO telemetry_sessions(client, session_id, source_kind, model, first_at, last_at, support_entry, settled_at)
 VALUES('codex', ?, ?, ?, ?, ?, ?, ?)
 ON CONFLICT(client, session_id) DO UPDATE SET model=excluded.model,first_at=excluded.first_at,last_at=excluded.last_at,support_entry=excluded.support_entry
 WHERE (telemetry_sessions.model,telemetry_sessions.first_at,telemetry_sessions.last_at,telemetry_sessions.support_entry)
 IS NOT (excluded.model,excluded.first_at,excluded.last_at,excluded.support_entry)`,
		thread, TelemetrySessionSourceKind, model.String, first.String, last.String, support, formatTelemetryTime(now))
	return err
}

const codexCountedScope = ` FROM usage_events e LEFT JOIN usage_request_facts f USING(event_key)
	  WHERE e.client='codex' AND e.session_id=? AND (e.event_key NOT GLOB 'codex:response:*' OR (` + measuredNativeExecution + `))`

// syncCodexSessionSpan derives the span of a billing session from its counted
// events.
func syncCodexSessionSpan(ctx context.Context, tx *sql.Tx, session string) error {
	result, err := tx.ExecContext(ctx, `INSERT INTO usage_sessions(client,session_id,first_at,last_at,started_at)
	  SELECT 'codex', e.session_id, min(e.event_at), max(e.event_at),
	    COALESCE((SELECT min(s.session_started_at) FROM usage_source_files s WHERE s.client='codex' AND s.session_id=e.session_id AND s.session_started_at<>''),'')`+codexCountedScope+` GROUP BY e.session_id
	  ON CONFLICT(client,session_id) DO UPDATE SET first_at=excluded.first_at,last_at=excluded.last_at
	  WHERE (usage_sessions.first_at,usage_sessions.last_at) IS NOT (excluded.first_at,excluded.last_at)`, session)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed != 0 {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM usage_sessions WHERE client='codex' AND session_id=?
	  AND NOT EXISTS(SELECT 1`+codexCountedScope+`)`, session, session)
	return err
}

// TelemetrySession is one OTel-owned background conversation.
type TelemetrySession struct {
	Client     string
	SessionID  string
	SourceKind string
	Model      string
	FirstAt    string
	LastAt     string
}

// TelemetrySessions lists every OTel-owned conversation, the input of the
// session-index projection.
func (s *Store) TelemetrySessions(ctx context.Context) ([]TelemetrySession, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT client, session_id, source_kind, model, first_at, last_at FROM telemetry_sessions ORDER BY client, session_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TelemetrySession
	for rows.Next() {
		var item TelemetrySession
		if err := rows.Scan(&item.Client, &item.SessionID, &item.SourceKind, &item.Model, &item.FirstAt, &item.LastAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// TelemetrySessionSourceKinds is the classification interface for
// auxiliary-session-classification: the source marker of each requested
// session that has one. It is not a session read interface.
func (s *Store) TelemetrySessionSourceKinds(ctx context.Context, client string, sessionIDs []string) (map[string]string, error) {
	out := map[string]string{}
	for start := 0; start < len(sessionIDs); start += 200 {
		batch := sessionIDs[start:min(start+200, len(sessionIDs))]
		args := []any{client}
		for _, id := range batch {
			args = append(args, id)
		}
		rows, err := s.DB.QueryContext(ctx, `SELECT session_id, source_kind FROM telemetry_sessions WHERE client = ? AND session_id IN (?`+strings.Repeat(",?", len(batch)-1)+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, kind string
			if err := rows.Scan(&id, &kind); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = kind
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// TelemetrySessionOriginMarker is the part of a session's OTel marker that
// the codex-otel-background origin rule reads.
type TelemetrySessionOriginMarker struct {
	SourceKind   string
	SupportEntry string
	SettledAt    string
}

// TelemetrySessionOriginMarkers returns the marker of each requested session
// of client that has one, 200 IDs per parameterized query. It only reads: an
// empty candidate list issues no query, and no table or row is created.
func (s *Store) TelemetrySessionOriginMarkers(ctx context.Context, client string, sessionIDs []string) (map[string]TelemetrySessionOriginMarker, error) {
	out := map[string]TelemetrySessionOriginMarker{}
	for start := 0; start < len(sessionIDs); start += 200 {
		batch := sessionIDs[start:min(start+200, len(sessionIDs))]
		args := []any{client}
		for _, id := range batch {
			args = append(args, id)
		}
		rows, err := s.DB.QueryContext(ctx, `SELECT session_id, source_kind, support_entry, settled_at FROM telemetry_sessions WHERE client = ? AND session_id IN (?`+strings.Repeat(",?", len(batch)-1)+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			var marker TelemetrySessionOriginMarker
			if err := rows.Scan(&id, &marker.SourceKind, &marker.SupportEntry, &marker.SettledAt); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = marker
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// TelemetryBackgroundSessionCount counts the codex-otel-background markers.
func (s *Store) TelemetryBackgroundSessionCount(ctx context.Context) (int, error) {
	var count int
	err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM telemetry_sessions WHERE source_kind = ?`, TelemetrySessionSourceKind).Scan(&count)
	return count, err
}

// TelemetryCursorPosition reads the journal cursor.
func (s *Store) TelemetryCursorPosition(ctx context.Context) (TelemetryCursor, error) {
	var cursor TelemetryCursor
	err := s.DB.QueryRowContext(ctx, `SELECT segment, offset FROM telemetry_journal_cursor WHERE singleton = 1`).Scan(&cursor.Segment, &cursor.Offset)
	return cursor, err
}

// TelemetryCoverageInterval is one recorded listening interval or known gap.
// An open listening interval has an empty EndedAt.
type TelemetryCoverageInterval struct {
	ID        int64
	Kind      string
	StartedAt string
	EndedAt   string
	Reason    string
}

// BeginTelemetryListening opens a listening interval and closes any interval
// a crashed listener left open, recording that span's end as unknown.
func (s *Store) BeginTelemetryListening(ctx context.Context, now time.Time) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE telemetry_coverage SET ended_at = 'unknown', reason = 'listener_exit_unrecorded' WHERE kind = 'listening' AND ended_at = ''`); err != nil {
		return 0, err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO telemetry_coverage(kind, started_at, ended_at, reason) VALUES ('listening', ?, '', '')`, formatTelemetryTime(now))
	if err != nil {
		return 0, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// EndTelemetryListening closes a listening interval.
func (s *Store) EndTelemetryListening(ctx context.Context, id int64, now time.Time, reason string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE telemetry_coverage SET ended_at = ?, reason = ? WHERE id = ? AND kind = 'listening' AND ended_at = ''`, formatTelemetryTime(now), reason, id)
	return err
}

// RecordTelemetryGap records a known interval in which records may have been
// lost, such as a request refused because it could not be persisted.
func (s *Store) RecordTelemetryGap(ctx context.Context, started, ended time.Time, reason string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO telemetry_coverage(kind, started_at, ended_at, reason) VALUES ('gap', ?, ?, ?)`, formatTelemetryTime(started), formatTelemetryTime(ended), reason)
	return err
}

// TelemetrySummary is the stored part of telemetry status.
type TelemetrySummary struct {
	CaptureOnly      int
	Pending          int
	JSONLOwned       int
	OTelOwned        int
	Conflict         int
	Invalid          int
	OwnedSessions    int
	LastReceivedAt   string
	LastSupportEntry string
	Coverage         []TelemetryCoverageInterval
}

// The summary must stay fast while records without usage number in millions,
// so every query searches the state index. Owned, pending, conflicting and
// invalid rows are counted in the index alone; only capture_only mixes metered
// and other rows. Received times are compared, because a clock set back makes
// the last row older: exactly among rows with usage, and among the newest
// 4096 rows of the state that grows with every record.
const (
	telemetryCountsSQL = `SELECT state, count(*) FROM telemetry_observations WHERE state IN ('pending','jsonl_owned','otel_owned','conflict','invalid') GROUP BY state`
	// The sign keeps this on the state index: these rows are few among the metered ones.
	telemetryCaptureOnlySQL = `SELECT count(*) FROM telemetry_observations WHERE state = 'capture_only' AND +metered = 1`
	// Bound the state-index walk before filtering source. A history with no
	// receiver row in the window needs an exact fallback.
	telemetryReceiverWindowSQL = `WITH recent AS MATERIALIZED (
		SELECT received_at, source, rowid FROM telemetry_observations WHERE state = ? ORDER BY rowid DESC LIMIT 4096
	)`
	telemetryLastReceivedSQL = telemetryReceiverWindowSQL + `
	SELECT coalesce(
		(SELECT CASE WHEN source = 'receiver' THEN received_at END FROM telemetry_observations WHERE state = ? ORDER BY rowid DESC LIMIT 1),
		(SELECT received_at FROM recent WHERE rowid = (SELECT max(rowid) FROM recent WHERE source = 'receiver')),
		(SELECT received_at FROM telemetry_observations WHERE state = ? AND source = 'receiver' ORDER BY rowid DESC LIMIT 1))`
	telemetryUnmeteredSQL = telemetryReceiverWindowSQL + `
	SELECT coalesce((SELECT max(received_at) FROM recent WHERE source = 'receiver'),
		(SELECT max(received_at) FROM telemetry_observations WHERE state = ? AND source = 'receiver'))`
	telemetryReceivedSQL = `SELECT max(received_at) FROM telemetry_observations WHERE state IN ('capture_only','pending','jsonl_owned','otel_owned','conflict') AND source = 'receiver'`
	// The bare column is the one of the row that holds the maximum.
	telemetrySupportSQL = `SELECT max(received_at), support_entry FROM telemetry_observations WHERE state IN ('capture_only','pending','jsonl_owned','otel_owned','conflict') AND source = 'receiver' AND metered = 1`
)

// TelemetrySummary reads observation counts and the recorded coverage.
func (s *Store) TelemetrySummary(ctx context.Context) (TelemetrySummary, error) {
	var summary TelemetrySummary
	rows, err := s.DB.QueryContext(ctx, telemetryCountsSQL)
	if err != nil {
		return summary, err
	}
	for rows.Next() {
		var state string
		var count int
		if err := rows.Scan(&state, &count); err != nil {
			rows.Close()
			return summary, err
		}
		switch state {
		case "pending":
			summary.Pending = count
		case "jsonl_owned":
			summary.JSONLOwned = count
		case "otel_owned":
			summary.OTelOwned = count
		case "conflict":
			summary.Conflict = count
		case "invalid":
			summary.Invalid = count
		}
	}
	if err := rows.Close(); err != nil {
		return summary, err
	}
	if err := s.DB.QueryRowContext(ctx, telemetryCaptureOnlySQL).Scan(&summary.CaptureOnly); err != nil {
		return summary, err
	}
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM telemetry_sessions`).Scan(&summary.OwnedSessions); err != nil {
		return summary, err
	}
	// The last valid event proves reception; the metering verdict comes from
	// the last metered event, not from startup or stream events that carry no
	// usage and therefore no support entry.
	var unmetered, received, metered, support sql.NullString
	if err := s.DB.QueryRowContext(ctx, telemetryUnmeteredSQL, "unmetered", "unmetered").Scan(&unmetered); err != nil {
		return summary, err
	}
	if err := s.DB.QueryRowContext(ctx, telemetryReceivedSQL).Scan(&received); err != nil {
		return summary, err
	}
	if err := s.DB.QueryRowContext(ctx, telemetrySupportSQL).Scan(&metered, &support); err != nil {
		return summary, err
	}
	summary.LastReceivedAt, summary.LastSupportEntry = max(unmetered.String, received.String), support.String
	summary.Coverage, err = readTelemetryCoverage(ctx, s.DB)
	return summary, err
}

func queryStrings(ctx context.Context, tx telemetryQueryer, query string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, rows.Err()
}

func formatTelemetryTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func nullableInt(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// TelemetrySessionCountsBySupportEntry keeps numerical ownership separate from
// classification. The caller applies its rule to each entry, not a version max.
func (s *Store) TelemetrySessionCountsBySupportEntry(ctx context.Context) (map[string]int, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT support_entry,count(*) FROM telemetry_sessions WHERE source_kind=? GROUP BY support_entry`, TelemetrySessionSourceKind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var entry string
		var n int
		if err := rows.Scan(&entry, &n); err != nil {
			return nil, err
		}
		out[entry] = n
	}
	return out, rows.Err()
}
