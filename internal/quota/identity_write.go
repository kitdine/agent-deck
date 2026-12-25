package quota

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func (s *Store) refreshWrite(ctx context.Context, write func(context.Context, *sql.Conn) (bool, error)) (WriteOutcome, error) {
	return s.writeImmediate(ctx, time.Second, true, write)
}

func (s *Store) quotaWrite(ctx context.Context, limit time.Duration, write func(context.Context, *sql.Conn) (bool, error)) (WriteOutcome, error) {
	return s.writeImmediate(ctx, limit, false, write)
}

// writeImmediate pins the busy limit and the transaction to one connection.
func (s *Store) writeImmediate(ctx context.Context, limit time.Duration, refresh bool, write func(context.Context, *sql.Conn) (bool, error)) (out WriteOutcome, err error) {
	entry := time.Now()
	ctx, cancel := context.WithDeadline(ctx, entry.Add(limit))
	defer cancel()
	deadline, _ := ctx.Deadline()
	// Anchor a parent deadline supplied as wall time to the monotonic entry.
	deadline = entry.Add(deadline.Sub(entry))
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return WriteUnresolved, err
	}
	defer conn.Close()
	if !refresh && !time.Now().Before(deadline) {
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		return WriteUnresolved, context.DeadlineExceeded
	}
	var oldBusy int
	if err := conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&oldBusy); err != nil {
		return WriteUnresolved, err
	}
	open := false
	defer func() {
		cleanupDeadline := deadline
		if refresh {
			// A refresh writer that reaches its cutoff still rolls back and
			// keeps its connection. Only the limit-bound writers share one
			// deadline between the write and its cleanup.
			cleanupDeadline = time.Now().Add(limit)
		}
		cleanup, cancel := context.WithDeadline(context.WithoutCancel(ctx), cleanupDeadline)
		defer cancel()
		cleanupImmediate(cleanup, conn, oldBusy, open, refresh)
	}()
	var busy int64
	if !refresh {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return WriteUnresolved, context.DeadlineExceeded
		}
		busy = remaining.Milliseconds()
	}
	if _, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA busy_timeout=%d", busy)); err != nil {
		return WriteUnresolved, err
	}
	if refresh {
		open, err = beginRefreshWrite(ctx, conn, deadline)
	} else {
		if !time.Now().Before(deadline) {
			return WriteUnresolved, context.DeadlineExceeded
		}
		_, err = conn.ExecContext(ctx, "BEGIN IMMEDIATE")
		open = err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
	}
	if err != nil {
		return WriteUnresolved, err
	}
	if !refresh && !time.Now().Before(deadline) {
		return WriteUnresolved, context.DeadlineExceeded
	}
	changed, err := write(ctx, conn)
	if err != nil {
		return WriteUnresolved, err
	}
	if !changed {
		return WriteDropped, nil
	}
	if err := ctx.Err(); err != nil {
		return WriteUnresolved, err
	}
	var witness commitWitness
	if !refresh {
		// Keep COMMIT cancellable so its automatic checkpoint respects the
		// cutoff. Only a SQLite witness can recover a result masked by
		// cancellation.
		if witness.attach(conn) {
			defer witness.detach(conn)
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return WriteUnresolved, context.DeadlineExceeded
		}
		if _, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA busy_timeout=%d", remaining.Milliseconds())); err != nil {
			return WriteUnresolved, err
		}
		// The clock can reach the cutoff before context cancellation is visible.
		if !time.Now().Before(deadline) {
			return WriteUnresolved, context.DeadlineExceeded
		}
		if err := ctx.Err(); err != nil {
			return WriteUnresolved, err
		}
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil && !witness.committed(err) {
		return WriteUnresolved, err
	}
	open = false
	return WriteCommitted, nil
}

// commitWitness records SQLite's own commit and rollback callbacks for one
// COMMIT. SQLite calls the commit callback once the transaction holds every
// lock it needs, and rolls the transaction back, calling the rollback
// callback, if anything after that point fails.
type commitWitness struct {
	attached, began, undone bool
}

func (w *commitWitness) attach(conn *sql.Conn) bool {
	_ = conn.Raw(func(driverConn any) error {
		hooks, ok := driverConn.(sqlite.HookRegisterer)
		if !ok {
			return nil
		}
		hooks.RegisterCommitHook(func() int32 { w.began = true; return 0 })
		hooks.RegisterRollbackHook(func() { w.undone = true })
		w.attached = true
		return nil
	})
	return w.attached
}

func (w *commitWitness) detach(conn *sql.Conn) {
	_ = conn.Raw(func(driverConn any) error {
		if hooks, ok := driverConn.(sqlite.HookRegisterer); ok {
			hooks.RegisterCommitHook(nil)
			hooks.RegisterRollbackHook(nil)
		}
		return nil
	})
}

// committed reports whether a COMMIT whose result the driver replaced with
// the context error was nevertheless completed by SQLite. Every other error
// stands as returned.
func (w *commitWitness) committed(err error) bool {
	return w.began && !w.undone && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded))
}

func cleanupImmediate(ctx context.Context, conn *sql.Conn, oldBusy int, open, refresh bool) {
	deadline, _ := ctx.Deadline()
	run := func(statement string) bool {
		// A driver call can consume the remaining budget while cancellation
		// is still pending. Stop at the deadline even after the final restore.
		if refresh || time.Now().Before(deadline) {
			if _, err := conn.ExecContext(ctx, statement); err == nil && (refresh || time.Now().Before(deadline)) {
				return true
			}
		}
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		return false
	}
	if open {
		if !refresh {
			remaining := max(0, time.Until(deadline).Milliseconds())
			if !run(fmt.Sprintf("PRAGMA busy_timeout=%d", remaining)) {
				return
			}
		}
		if !run("ROLLBACK") {
			return
		}
	}
	run(fmt.Sprintf("PRAGMA busy_timeout=%d", oldBusy))
}

// beginRefreshWrite returns whether cleanup must roll back. Only a native
// BUSY from BEGIN is retryable. No transaction body has run at that point.
func beginRefreshWrite(ctx context.Context, conn *sql.Conn, deadline time.Time) (bool, error) {
	var lastBusy error
	for {
		if err := refreshWriteCutoff(ctx, deadline, lastBusy); err != nil {
			return false, err
		}
		_, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE")
		if err == nil {
			return true, refreshWriteCutoff(ctx, deadline, lastBusy)
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			// modernc can replace the native result with the context error.
			// Roll back a possible acquisition, or discard the connection if
			// rollback cannot confirm that it is clean.
			if stop := refreshWriteCutoff(ctx, deadline, lastBusy); stop != nil {
				err = stop
			}
			return true, err
		}
		var native *sqlite.Error
		if !errors.As(err, &native) || native.Code()&255 != sqlite3.SQLITE_BUSY {
			return false, err
		}
		lastBusy = err
		select {
		case <-ctx.Done():
		case <-time.After(min(5*time.Millisecond, time.Until(deadline))):
		}
	}
}

func refreshWriteCutoff(ctx context.Context, deadline time.Time, lastBusy error) error {
	err := ctx.Err()
	if err == context.Canceled {
		return err
	}
	if err == context.DeadlineExceeded || !time.Now().Before(deadline) {
		if lastBusy != nil {
			return lastBusy
		}
		return context.DeadlineExceeded
	}
	return nil
}

func (s *Store) BeginRefreshCycle(ctx context.Context, lock *store.Lock, at time.Time) (RefreshCycle, error) {
	if s.core == nil || at.IsZero() {
		return RefreshCycle{}, errors.New("invalid quota refresh store or observation time")
	}
	if err := s.core.CheckQuotaRefreshLock(lock); err != nil {
		return RefreshCycle{}, err
	}
	cycle := RefreshCycle{owner: s, lock: lock, at: at}
	_, err := s.refreshWrite(ctx, func(ctx context.Context, conn *sql.Conn) (bool, error) {
		err := conn.QueryRowContext(ctx, "UPDATE quota_cycle SET seq=seq+1 WHERE singleton=1 RETURNING seq").Scan(&cycle.seq)
		return err == nil, err
	})
	if err != nil {
		return RefreshCycle{}, err
	}
	return cycle, nil
}

func (s *Store) checkCycle(cycle RefreshCycle) error {
	if s.core == nil || cycle.owner != s || cycle.seq <= 0 {
		return errors.New("invalid quota refresh cycle")
	}
	return s.core.CheckQuotaRefreshLock(cycle.lock)
}

func (s *Store) cycleWrite(ctx context.Context, cycle RefreshCycle, write func(context.Context, *sql.Conn) (bool, error)) (WriteOutcome, error) {
	if err := s.checkCycle(cycle); err != nil {
		return WriteUnresolved, err
	}
	return s.refreshWrite(ctx, func(ctx context.Context, conn *sql.Conn) (bool, error) {
		if current, err := currentQuotaCycle(ctx, conn, cycle); !current || err != nil {
			return false, err
		}
		return write(ctx, conn)
	})
}

func currentQuotaCycle(ctx context.Context, q quotaSQL, cycle RefreshCycle) (bool, error) {
	var latest CycleSeq
	err := q.QueryRowContext(ctx, "SELECT seq FROM quota_cycle WHERE singleton=1").Scan(&latest)
	return latest == cycle.seq, err
}

// Legacy producers still operate on fresh state during the staged rollout.
// Once guarded state exists an unguarded Claude writer cannot replace it.
func legacyQuotaWriteAllowed(ctx context.Context, tx quotaSQL, client Client) (bool, error) {
	if client == ClientCodex {
		v, err := readQuotaSchemaVersion(ctx, tx)
		if err != nil || v < store.QuotaRetentionSchemaVersion {
			return true, err
		}
		// Plan-only envelopes also carry cycle numbers. A protected
		// observation or a rejection, not the number alone, fences legacy
		// writers. A Codex sample writes protected observations.
		var guarded bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM quota_envelopes_v2 WHERE client='codex' AND rejected_through_seq<>0)
 OR EXISTS(SELECT 1 FROM quota_windows_v2 WHERE client='codex' AND presentation_evidence IS NOT NULL AND cycle_seq>0)`).Scan(&guarded)
		return !guarded, err
	}
	if client == ClientAntigravity {
		var guarded bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM quota_envelopes_v2
			WHERE client='antigravity' AND (capture_gate<>'open_initial' OR context_generation<>0))`).Scan(&guarded)
		return !guarded, err
	}
	if client != ClientClaude {
		return true, nil
	}
	var guarded bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM quota_envelopes_v2
		WHERE client='claude' AND (context_generation<>0 OR cycle_seq<>0))`).Scan(&guarded)
	return !guarded, err
}

func timeValue(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format(timeLayout)
}
