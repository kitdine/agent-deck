package quota

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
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
	return s.commitClaudeLocal(ctx, cycle, expected, &local, mode, identity, schedule)
}

// The scheduler also needs the admitted cache to decide whether usage is
// due. A rejected file version must not postpone or abort that read.
func (s *Store) commitClaudeLocal(ctx context.Context, cycle RefreshCycle, expected Generation, local *claudeLocalWindows, mode ClaudeLocalCommitMode, identity ClaudeIdentityResult, schedule ClaudeUsageSchedule) (WriteOutcome, error) {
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
		evidence, mismatch, err := claudeBaselineEvidence(ctx, conn, local.comparison)
		if err != nil || mismatch {
			return false, err
		}
		// /usage can create the first usable file after an inconclusive
		// auth probe. Remember its binding without changing the login verdict,
		// capture gate or public account_evidence bit.
		if evidence == 0 && mode == ClaudeLocalUsageSuccess && local.comparison != nil {
			result, err := conn.ExecContext(ctx, `UPDATE quota_identities SET baseline_kind='subscription',
 baseline_correlation=?,baseline_key_id=?,baseline_observed_at=?
 WHERE client='claude' AND baseline_kind='' AND success_cycle_seq=0 AND failure_cycle_seq>0`,
				hex.EncodeToString(local.comparison.correlation[:]), hex.EncodeToString(local.comparison.keyID[:]), timeValue(cycle.at))
			if err != nil {
				return false, err
			}
			if n, err := result.RowsAffected(); err != nil || n != 1 {
				return false, err
			}
		} else if evidence == 0 && (local.comparison != nil || identity.Outcome == WriteCommitted || schedule.update != nil) {
			return false, nil
		}

		stamp, _ := refreshBootStamp()
		frame, err := newClaudeFrame(ctx, conn, expected, ObservationClock{cycle.at, stamp}, evidence)
		if err != nil {
			return false, err
		}
		if local.comparison != nil {
			// Its source timestamp is never replaced by the later receipt or by
			// the identity check.
			var advanced time.Time
			if mode == ClaudeLocalUsageSuccess {
				advanced = local.windows[0].ObservedAt
			}
			rejected, err := frame.bindLocal(ctx, conn, local.comparison, local.windows[0].ObservedAt, advanced)
			if err != nil {
				return false, err
			}
			if rejected {
				// All file windows, including the model list, share fetchedAtMs.
				// Neither pruning nor confirming the gate is safe for this version.
				*local = claudeLocalWindows{}
				return mode == ClaudeLocalPassive, nil
			}
		}
		var at time.Time
		for _, window := range local.windows {
			window.Client, window.Source, window.AccountEvidence = ClientClaude, SourceClaudeLocalCache, evidence
			if _, _, _, err := frame.write(ctx, conn, window, cycle.seq); err != nil {
				return false, err
			}
			if window.ObservedAt.After(at) {
				at = window.ObservedAt
			}
		}
		if err := frame.finish(ctx, conn, at, local.limitKeys); err != nil {
			return false, err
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
		if err = replanClaude(ctx, conn, frame.evidence.Receipt.Wall); err != nil {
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

// A frame borrows the guarded write transaction. Only winners replace a
// suspended observation. A missing model list has no pruning authority.
type claudeFrame struct {
	generation      Generation
	evidence        windowEvidence
	suspended       suspendedDisplay
	modern          bool
	deferredBinding string
}

func newClaudeFrame(ctx context.Context, q quotaSQL, g Generation, clock ObservationClock, matched int) (claudeFrame, error) {
	f := claudeFrame{generation: g, evidence: windowEvidence{Kind: anonymousEvidence, Receipt: clock}}
	v, err := readQuotaSchemaVersion(ctx, q)
	if err != nil || v < store.QuotaRetentionSchemaVersion {
		return f, err
	}
	f.modern = true
	f.evidence.Interval, err = retentionInterval(ctx, q)
	if err != nil {
		return f, err
	}
	if matched == 1 {
		f.evidence.Kind = directEvidence
		f.evidence.Proof, err = readRetentionProof(ctx, q, ClientClaude, f.evidence.Interval)
		if err != nil {
			return f, err
		}
	}
	f.suspended, err = loadSuspendedDisplay(ctx, q, ClientClaude, g)
	return f, err
}

// bindLocal ties the frame to one version of the account's own file and
// reports whether that version was already vetoed. A file can advance during
// /usage; advanced is the source time a finished /usage vouches for.
func (f *claudeFrame) bindLocal(ctx context.Context, q quotaSQL, c *claudeComparison, observed, advanced time.Time) (bool, error) {
	receipt := &f.evidence.Receipt
	for _, at := range []time.Time{f.evidence.Proof.At, advanced} {
		if at.After(receipt.Wall) {
			receipt.Wall = at
		}
	}
	if !f.modern {
		return false, nil
	}
	ref := hex.EncodeToString(c.keyID[:]) + ":" + hex.EncodeToString(c.correlation[:])
	rejected, err := rejectedClaudeCache(ctx, q, ref, observed)
	if err == nil && !rejected && !f.evidence.Proof.current(receipt.Wall) {
		f.deferredBinding = ref
	}
	return rejected, err
}

func (f *claudeFrame) write(ctx context.Context, q quotaSQL, w Observation, seq CycleSeq) (bool, bool, time.Time, error) {
	for _, saved := range f.suspended.windows {
		if saved.Window.WindowKey == w.WindowKey && !Accept(Observation{Source: saved.Window.Source, ObservedAt: saved.Window.ObservedAt}, w) {
			return false, false, time.Time{}, nil
		}
	}
	ok, reset, at, err := writeQuotaWindowWithEvidence(ctx, q, w, f.generation, seq, &f.evidence)
	if ok && f.deferredBinding != "" {
		if err := f.bindDirectReading(ctx, q, w, seq); err != nil {
			return false, false, time.Time{}, err
		}
	}
	if ok {
		f.suspended.windows = slices.DeleteFunc(f.suspended.windows, func(s suspendedWindow) bool { return s.Window.WindowKey == w.WindowKey })
	}
	return ok, reset, at, err
}

func (f *claudeFrame) bindDirectReading(ctx context.Context, q quotaSQL, w Observation, seq CycleSeq) error {
	// The source account agrees with the guarded baseline, but
	// there is no current identity. Only a subsequent matching identity
	// may name this reading. Keep the observation's own plan and time.
	e := observationEvidence{windowEvidence: f.evidence, Generation: f.generation, Cycle: seq, Client: ClientClaude, Key: w.WindowKey, Source: w.Source, ObservedAt: w.ObservedAt, Minutes: w.WindowMinutes, Reset: w.ResetsAt}
	e.Kind = directEvidence
	e.Proof = retentionProof{Generation: f.generation, Ref: f.deferredBinding}
	if err := q.QueryRowContext(ctx, "SELECT epoch FROM derived_snapshot_generation WHERE singleton=1").Scan(&e.Epoch); err != nil {
		return err
	}
	entries, err := retentionEntries(ctx, q, ClientClaude, f.generation)
	if err != nil {
		return err
	}
	boundary, _ := failureBoundary(entries, e.Epoch, ClientClaude)
	if err = e.orderAfterFailure(ctx, q, boundary); err != nil {
		return err
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return persistWindowEvidence(ctx, q, w, "", string(data))
}

func (f *claudeFrame) finish(ctx context.Context, q quotaSQL, at time.Time, listed []string) error {
	if f.suspended.successor == 0 {
		return nil
	}
	if listed != nil {
		f.suspended.windows = slices.DeleteFunc(f.suspended.windows, func(s suspendedWindow) bool {
			return isClaudeModelWindow(s.Window.WindowKey) && !s.Window.ObservedAt.After(at) && !slices.Contains(listed, s.Window.WindowKey)
		})
	}
	if len(f.suspended.windows) == 0 {
		return clearSuspendedDisplay(ctx, q, ClientClaude, f.generation)
	}
	data, err := json.Marshal(f.suspended.windows)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, "UPDATE quota_display_state SET suspended_windows=? WHERE client='claude' AND successor_generation=?", string(data), f.generation)
	return err
}

// A failure may arrive after resuming a subscription but before the first
// replacement window. Ordinary rows cannot carry its order in that case.
func bindSuspendedClaudeFailure(ctx context.Context, q quotaSQL, g Generation, boundary ObservationClock) error {
	if g == 0 {
		return nil
	}
	v, err := readQuotaSchemaVersion(ctx, q)
	if err != nil || v < store.QuotaRetentionSchemaVersion {
		return err
	}
	saved, err := loadSuspendedDisplay(ctx, q, ClientClaude, g)
	if err != nil || len(saved.windows) == 0 {
		return err
	}
	for i := range saved.windows {
		e := &saved.windows[i].Evidence
		if e.Boundary.after(boundary) || e.Boundary.Wall.After(boundary.Wall) {
			continue
		}
		e.Boundary, e.Later = boundary, false
		e.Later = e.laterThan(boundary)
	}
	frame := claudeFrame{generation: g, suspended: saved}
	return frame.finish(ctx, q, boundary.Wall, nil)
}
