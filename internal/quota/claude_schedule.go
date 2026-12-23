package quota

import (
	"context"
	"database/sql"
	"maps"
	"time"
)

const (
	claudeResetRetryInterval = 2 * time.Minute
	claudeMaxIdleInterval    = time.Hour
)

type claudeWindowFact struct {
	usedPercent float64
	resetsAt    time.Time
}

type claudeWindowFacts map[string]claudeWindowFact

func readClaudeWindowFacts(ctx context.Context, q quotaSQL) (claudeWindowFacts, error) {
	rows, err := q.QueryContext(ctx, `SELECT window_key,used_percent,resets_at FROM quota_windows_v2 WHERE client='claude'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	facts := make(claudeWindowFacts)
	for rows.Next() {
		var key, reset string
		var fact claudeWindowFact
		if err := rows.Scan(&key, &fact.usedPercent, &reset); err != nil {
			return nil, err
		}
		fact.resetsAt, err = parseOptionalQuotaTime(reset)
		if err != nil {
			return nil, err
		}
		facts[key] = fact
	}
	return facts, rows.Err()
}

func (facts claudeWindowFacts) equal(other claudeWindowFacts) bool {
	return maps.EqualFunc(facts, other, func(a, b claudeWindowFact) bool {
		delta := a.resetsAt.Sub(b.resetsAt)
		return a.usedPercent == b.usedPercent && a.resetsAt.IsZero() == b.resetsAt.IsZero() &&
			delta >= -alertInstanceTolerance && delta <= alertInstanceTolerance
	})
}

func (facts claudeWindowFacts) crossedReset(since, now time.Time) bool {
	for _, fact := range facts {
		if fact.resetsAt.After(since) && !fact.resetsAt.After(now) {
			return true
		}
	}
	return false
}

func (facts claudeWindowFacts) resetRetryDue(lastAttempt, now time.Time) bool {
	recent := now.Add(-alertInstanceTolerance)
	for _, fact := range facts {
		reset := fact.resetsAt
		if !reset.IsZero() && !reset.After(now) && (reset.After(lastAttempt) || !reset.Before(recent)) {
			return true
		}
	}
	return false
}

func (s Scheduler) claudeUsageDue(trigger Trigger, confirmed bool, usage UsageRecord, local claudeLocalWindows, windows claudeWindowFacts, now time.Time) bool {
	if !confirmed || trigger == TriggerLocalOnly {
		return false
	}
	if trigger == TriggerManual {
		return true
	}
	if now.Before(usage.Envelope.BackoffUntil) {
		return false
	}
	lastAttempt := usage.claudeSchedule.AttemptedAt
	sinceAttempt := now.Sub(lastAttempt)
	noUsableAttempt := lastAttempt.IsZero() || sinceAttempt < 0
	if (noUsableAttempt || sinceAttempt >= claudeResetRetryInterval) && windows.resetRetryDue(lastAttempt, now) {
		return true
	}
	crossedReset := windows.crossedReset(lastAttempt, now)
	schedule := usage.claudeSchedule
	if crossedReset {
		schedule.IntervalSeconds = 0
	}
	interval := schedule.interval(s.Interval)
	return (noUsableAttempt || sinceAttempt >= interval) &&
		(len(local.windows) == 0 || now.Sub(local.windows[0].ObservedAt) > interval)
}

func (s ClaudeUsageSchedule) interval(base time.Duration) time.Duration {
	if s.IntervalSeconds <= 0 {
		return base
	}
	return max(base, time.Duration(s.IntervalSeconds)*time.Second)
}

func (s ClaudeUsageSchedule) next(base time.Duration, at time.Time, changed, success bool) ClaudeUsageSchedule {
	s.AttemptedAt = at
	if changed {
		s.UnchangedRuns, s.IntervalSeconds = 0, 0
	} else if !success {
		s.UnchangedRuns = 0
	} else {
		s.UnchangedRuns++
		if s.UnchangedRuns >= 2 {
			s.IntervalSeconds = int(min(2*s.interval(base), claudeMaxIdleInterval) / time.Second)
			s.UnchangedRuns = 0
		}
	}
	return s
}

// The scheduler supplies the new cadence as a function of material change.
// Resolve it in the window write transaction so StatusLine can neither lose
// a concurrent reset nor turn an observation-time advance into a change.
type claudeScheduleUpdate struct {
	atAttempt claudeWindowFacts
	prior     ClaudeUsageSchedule
	next      func(changed bool) ClaudeUsageSchedule
}

func (update *claudeScheduleUpdate) write(ctx context.Context, q quotaSQL, before claudeWindowFacts) error {
	after, err := readClaudeWindowFacts(ctx, q)
	if err != nil {
		return err
	}
	return update.persist(ctx, q, before, !before.equal(after))
}

func (update *claudeScheduleUpdate) persist(ctx context.Context, q quotaSQL, before claudeWindowFacts, changed bool) error {
	var runs, interval int
	if err := q.QueryRowContext(ctx, `SELECT usage_unchanged_runs,usage_interval_seconds
		FROM quota_envelopes_v2 WHERE client='claude'`).Scan(&runs, &interval); err != nil {
		return err
	}
	changed = changed || !update.atAttempt.equal(before) ||
		runs != update.prior.UnchangedRuns || interval != update.prior.IntervalSeconds
	next := update.next(changed)
	if err := writeClaudeUsageSchedule(ctx, q, next); err != nil {
		return err
	}
	if next.IntervalSeconds == interval {
		return nil
	}
	return replanClaude(ctx, q, next.AttemptedAt)
}

func writeClaudeUsageSchedule(ctx context.Context, q quotaSQL, schedule ClaudeUsageSchedule) error {
	_, err := q.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET
		usage_attempted_at=?,usage_unchanged_runs=?,usage_interval_seconds=? WHERE client='claude'`,
		timeValue(schedule.AttemptedAt), schedule.UnchangedRuns, schedule.IntervalSeconds)
	return err
}

func resetClaudeIdleSchedule(ctx context.Context, q quotaSQL, before claudeWindowFacts, crossedReset bool) error {
	if !crossedReset {
		after, err := readClaudeWindowFacts(ctx, q)
		if err != nil || before.equal(after) {
			return err
		}
	}
	_, err := q.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET usage_unchanged_runs=0,usage_interval_seconds=0
		WHERE client='claude' AND (usage_unchanged_runs<>0 OR usage_interval_seconds<>0)`)
	return err
}

func (s *Store) resetClaudeScheduleForCycle(ctx context.Context, cycle RefreshCycle, expected Generation) (WriteOutcome, error) {
	return s.cycleWrite(ctx, cycle, func(ctx context.Context, conn *sql.Conn) (bool, error) {
		state, seq, err := readClaudeContext(ctx, conn)
		if err != nil || expected != state.Generation || cycle.seq < seq {
			return false, err
		}
		err = resetClaudeIdleSchedule(ctx, conn, nil, true)
		if err == nil {
			err = replanClaude(ctx, conn, cycle.at)
		}
		return err == nil, err
	})
}

func replanClaude(ctx context.Context, q quotaSQL, at time.Time) error {
	base, err := retentionInterval(ctx, q)
	if err != nil {
		return err
	}
	return replanWindows(ctx, q, ClientClaude, base, at)
}
