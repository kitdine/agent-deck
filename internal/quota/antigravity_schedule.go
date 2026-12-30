package quota

import (
	"context"
	"database/sql"
	"time"
)

func readAntigravitySchedule(ctx context.Context, conn quotaSQL) (attempted time.Time, backoff EnvelopeRecord, err error) {
	var attempt, failure, until string
	err = conn.QueryRowContext(ctx, `SELECT usage_attempted_at,failure_at,backoff_until
		FROM quota_envelopes_v2 WHERE client='antigravity'`).Scan(&attempt, &failure, &until)
	if err != nil {
		return
	}
	if attempted, err = parseOptionalQuotaTime(attempt); err != nil {
		return
	}
	if backoff.FailureAt, err = parseOptionalQuotaTime(failure); err != nil {
		return
	}
	backoff.BackoffUntil, err = parseOptionalQuotaTime(until)
	return
}

func newestAntigravityWindow(ctx context.Context, conn quotaSQL, generation Generation) (time.Time, error) {
	rows, err := conn.QueryContext(ctx, `SELECT observed_at FROM quota_windows_v2
		WHERE client='antigravity' AND account_id='' AND context_generation=? AND disabled=0
		AND source IN (?,?)`, generation, SourceAntigravityStatusLine, SourceAntigravityQuota)
	if err != nil {
		return time.Time{}, err
	}
	defer rows.Close()
	var newest time.Time
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return time.Time{}, err
		}
		at, err := parseOptionalQuotaTime(value)
		if err != nil {
			return time.Time{}, err
		}
		if at.After(newest) {
			newest = at
		}
	}
	return newest, rows.Err()
}

// antigravityUsageDue says whether a periodic query is due. With attempt set
// it also records the attempt, which is what makes the next one wait.
func (s Scheduler) antigravityUsageDue(ctx context.Context, g *QuotaDeliveryGuard, attempt bool) (ticket antigravityRefreshInput, due bool, reason Reason, err error) {
	err = g.locked(ctx, func(lock heldDeliveryGuard) error {
		outcome, err := s.Store.cycleWrite(ctx, g.cycle, func(ctx context.Context, conn *sql.Conn) (bool, error) {
			var err error
			ticket, err = s.antigravityRefreshInput(ctx, conn, g, lock)
			if err != nil {
				return false, err
			}
			reason = ticket.probeDenial(TriggerBackground)
			if reason != "" {
				return false, nil
			}
			attempted, backoff, err := readAntigravitySchedule(ctx, conn)
			if err != nil {
				return false, err
			}
			now, interval := s.now().UTC(), ticket.settings.ProbeInterval
			if now.Before(attempted.Add(interval)) || now.Before(backoff.BackoffUntil) {
				return false, nil
			}
			newest, err := newestAntigravityWindow(ctx, conn, ticket.state.Generation)
			if err != nil || !newest.Before(now.Add(-interval)) {
				return false, err
			}
			if due = !attempt; due {
				return false, nil
			}
			_, err = conn.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET usage_attempted_at=? WHERE client='antigravity'`, timeValue(now))
			return err == nil, err
		})
		due = due || outcome == WriteCommitted
		return err
	})
	return
}

func (s Scheduler) recordAntigravityUsageBackoff(ctx context.Context, conn quotaSQL, current antigravityRefreshInput, result antigravityRefreshResult) (bool, error) {
	state := current.state
	if result.trigger != TriggerBackground || result.reason != ReasonProbeFailed && result.reason != ReasonParseFailed ||
		state.framesAt.After(result.startedAt) || !result.at.After(state.failureAt) {
		return false, nil
	}
	_, backoff, err := readAntigravitySchedule(ctx, conn)
	if err != nil {
		return false, err
	}
	s.Interval = current.settings.ProbeInterval
	until := result.at.Add(s.nextBackoff(backoff, true))
	_, err = conn.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET failure_at=?,backoff_until=? WHERE client='antigravity'`,
		timeValue(result.at), timeValue(until))
	return err == nil, err
}
