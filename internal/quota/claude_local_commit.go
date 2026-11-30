package quota

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type claudeLocalWindows struct {
	windows    []Observation
	limitKeys  []string // nil when the cache did not report limits[].
	comparison *claudeComparison
}

// localWindows maps only a cache already validated against its oauthAccount.
// comparison must come from the account in this same config read.
func (c *claudeLocalConfig) localWindows(comparison *claudeComparison) claudeLocalWindows {
	if c == nil || c.usage == nil || c.usage.FetchedAtMS <= 0 {
		return claudeLocalWindows{}
	}
	at := time.UnixMilli(c.usage.FetchedAtMS).UTC()
	if at.Year() > 9999 {
		return claudeLocalWindows{}
	}
	local := claudeLocalWindows{comparison: comparison}
	if c.usage.Limits != nil {
		local.limitKeys = make([]string, 0, len(c.usage.Limits))
	}
	appendWindow := func(w *claudeLocalWindow, key, label string, order int) bool {
		if w == nil || w.Utilization == nil || *w.Utilization < 0 || *w.Utilization > 100 {
			return false
		}
		var reset time.Time
		if w.ResetsAt != "" {
			var err error
			reset, err = time.Parse(time.RFC3339Nano, w.ResetsAt)
			if err != nil {
				return false
			}
		}
		minutes, reason := ClaudeWindowMinutes(key)
		local.windows = append(local.windows, Observation{
			Client: ClientClaude, Source: SourceClaudeLocalCache, ObservedAt: at,
			WindowKey: key, Label: label, VendorOrder: order, WindowMinutes: minutes,
			WindowMinutesReason: reason, UsedPercent: float64(*w.Utilization), ResetsAt: reset.UTC(),
		})
		return true
	}
	appendWindow(c.usage.FiveHour, ClaudeWindowFiveHour, "", 0)
	appendWindow(c.usage.SevenDay, ClaudeWindowSevenDay, "", 1)
	seen := make(map[string]bool)
	order := 2
	for _, limit := range c.usage.Limits {
		if limit.Kind != "weekly_scoped" {
			continue
		}
		label := limit.Scope.Model.DisplayName
		key := claudeModelWindowKey(label)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		local.limitKeys = append(local.limitKeys, key)
		if appendWindow(&claudeLocalWindow{Utilization: limit.Percent, ResetsAt: limit.ResetsAt}, key, label, order) {
			order++
		}
	}
	return local
}

type ClaudeLocalCommitMode string

const (
	ClaudeLocalPassive      ClaudeLocalCommitMode = "passive"
	ClaudeLocalUsageSuccess ClaudeLocalCommitMode = "usage_success"
)

// ClaudeUsageSchedule is computed by the caller after a successful /usage.
type ClaudeUsageSchedule struct {
	AttemptedAt     time.Time
	UnchangedRuns   int
	IntervalSeconds int
	update          *claudeScheduleUpdate
	crossedReset    bool
}

func (s *Store) CommitClaudeLocal(ctx context.Context, cycle RefreshCycle, expected Generation, local claudeLocalWindows, mode ClaudeLocalCommitMode, identity ClaudeIdentityResult, schedule ClaudeUsageSchedule) (WriteOutcome, error) {
	if len(local.windows) == 0 {
		return WriteDropped, nil
	}
	if mode != ClaudeLocalPassive && mode != ClaudeLocalUsageSuccess {
		return WriteUnresolved, errors.New("invalid Claude local quota commit mode")
	}
	return s.cycleWrite(ctx, cycle, func(ctx context.Context, conn *sql.Conn) (bool, error) {
		state, seq, err := readClaudeContext(ctx, conn)
		if err != nil || expected != state.Generation || cycle.seq < seq {
			return false, err
		}
		before, err := readClaudeWindowFacts(ctx, conn)
		if err != nil {
			return false, err
		}
		evidence, _, err := claudeBaselineEvidence(ctx, conn, local.comparison)
		if err != nil {
			return false, err
		}

		var at time.Time
		for _, window := range local.windows {
			window.Client, window.Source, window.AccountEvidence = ClientClaude, SourceClaudeLocalCache, evidence
			if _, _, _, err := writeQuotaWindow(ctx, conn, window, expected, cycle.seq); err != nil {
				return false, err
			}
			if window.ObservedAt.After(at) {
				at = window.ObservedAt
			}
		}
		if local.limitKeys != nil {
			if err := pruneClaudeModelWindows(ctx, conn, at, local.limitKeys); err != nil {
				return false, err
			}
		}
		if err := putClaudeLocalEnvelope(ctx, conn, at, expected, cycle.seq, mode, schedule); err != nil {
			return false, err
		}
		if mode == ClaudeLocalPassive {
			err = resetClaudeIdleSchedule(ctx, conn, before, schedule.crossedReset)
		} else if schedule.update != nil {
			err = schedule.update.write(ctx, conn, before)
		}
		if err != nil {
			return false, err
		}
		if evidence == 1 && state.Gate == CaptureBlocked {
			confirmed, err := s.claudeUsageConfirmedGeneration(ctx, conn, cycle, state, identity)
			if err != nil {
				return false, err
			}
			if confirmed == expected {
				err = finishClaudeUsage(ctx, conn, confirmed)
				return err == nil, err
			}
		}
		return true, nil
	})
}

func putClaudeLocalEnvelope(ctx context.Context, q quotaSQL, at time.Time, gen Generation, seq CycleSeq, mode ClaudeLocalCommitMode, schedule ClaudeUsageSchedule) error {
	// The envelope's source and observed_at never move backward when a
	// passive read finds an older cache. Compare instants, not timestamp text.
	source, observed := SourceClaudeLocalCache, at
	var storedText string
	switch err := q.QueryRowContext(ctx, `SELECT observed_at FROM quota_envelopes_v2 WHERE client='claude'`).Scan(&storedText); {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	case storedText != "":
		stored, err := time.Parse(timeLayout, storedText)
		if err != nil {
			return err
		}
		if stored.After(at) {
			observed = time.Time{}
		}
	}
	var err error
	if observed.IsZero() {
		_, err = q.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET applicable=1,applicable_reason='',cycle_seq=?
			WHERE client='claude'`, seq)
	} else {
		_, err = q.ExecContext(ctx, `INSERT INTO quota_envelopes_v2(client,applicable,source,observed_at,context_generation,cycle_seq)
			VALUES('claude',1,?,?,?,?) ON CONFLICT(client) DO UPDATE SET
			applicable=excluded.applicable,applicable_reason='',source=excluded.source,
			observed_at=excluded.observed_at,cycle_seq=excluded.cycle_seq`,
			source, timeValue(observed), gen, seq)
	}
	if err != nil || mode == ClaudeLocalPassive {
		return err
	}
	_, err = q.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET failure='',failure_detail='',failure_at='',
		failure_observed_at='',backoff_until='' WHERE client='claude'`)
	if err != nil || schedule.update != nil {
		return err
	}
	return writeClaudeUsageSchedule(ctx, q, schedule)
}
