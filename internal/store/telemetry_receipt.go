package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"path/filepath"
	"time"
)

type telemetrySettlementMode uint8

const (
	settleDirect telemetrySettlementMode = iota
	settleImport
	settleReceiver
)

// Only the long-lived receiver can consume a later receipt. Its single slot
// identifies a committed transaction, even after JSONL has taken over its rows.
const receiverReceipt = "telemetry.receiver.last_commit"

// SettleReceiverTelemetry reports only confirmed changes. A one-shot import
// also needs this accounting rule but leaves no receipt for the next process.
func (s *Store) SettleReceiverTelemetry(ctx context.Context, now time.Time, settleAfter time.Duration, journal bool) (TelemetrySettleResult, error) {
	mode := settleImport
	if journal {
		mode = settleReceiver
	}
	return s.settleTelemetry(ctx, now, settleAfter, mode)
}

// TelemetryCommitError identifies one uncertain batch. Unwrap retains the
// original error, including when it is joined with another settlement error.
type TelemetryCommitError struct {
	cause           error
	previous, batch string
	epoch           int64
}

func (e *TelemetryCommitError) Error() string {
	return "telemetry commit unconfirmed: " + e.cause.Error()
}
func (e *TelemetryCommitError) Unwrap() error { return e.cause }

// Store the marker atomically with a change that will require publication.
// Even an otherwise empty settings update would invalidate serving snapshots.
func prepareTelemetryReceipt(ctx context.Context, tx *sql.Tx, receiver, changed bool) (*TelemetryCommitError, error) {
	if !receiver || !changed {
		return nil, nil
	}
	e := &TelemetryCommitError{batch: rand.Text()}
	if err := readTelemetryReceipt(ctx, tx, &e.epoch, &e.previous); err != nil {
		return nil, err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?)
  ON CONFLICT(key) DO UPDATE SET value=excluded.value`, receiverReceipt, e.batch)
	if err != nil {
		return nil, err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return nil, errors.Join(err, errors.New("cannot record telemetry receipt"))
	}
	return e, nil
}

func readTelemetryReceipt(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, epoch *int64, marker *string) error {
	return q.QueryRowContext(ctx, `SELECT epoch,coalesce((SELECT value FROM settings WHERE key=?),'')
  FROM derived_snapshot_generation WHERE singleton=1`, receiverReceipt).Scan(epoch, marker)
}

func (e *TelemetryCommitError) outcome(err error) error {
	if err == nil || e == nil {
		return err
	}
	e.cause = err
	return e
}

// ErrTelemetryReceiptSuperseded means no later read can establish this
// batch's outcome. The owner must start a new projection from current facts.
var ErrTelemetryReceiptSuperseded = errors.New("telemetry commit receipt superseded")

// ConfirmTelemetryCommit reads both fields in one independent snapshot. The
// returned bool is a refresh obligation, never a retrospective ownership count.
// Subsequent delivery, re-queueing and equivalent takeover can all replace the
// original business rows. None can change what this transaction committed.
func (s *Store) ConfirmTelemetryCommit(ctx context.Context, e *TelemetryCommitError) (bool, error) {
	if s.path == "" || e == nil {
		return false, errors.New("missing telemetry receipt identity")
	}
	reader, err := OpenReadOnly(ctx, filepath.Dir(s.path))
	if err != nil {
		return false, err
	}
	defer reader.Close()
	var epoch int64
	var marker string
	if err := readTelemetryReceipt(ctx, reader.DB, &epoch, &marker); err != nil {
		return false, err
	}
	if epoch != e.epoch {
		return false, ErrTelemetryReceiptSuperseded
	}
	if marker == e.previous {
		return false, nil
	}
	if marker != e.batch {
		return false, ErrTelemetryReceiptSuperseded
	}
	return true, nil
}
