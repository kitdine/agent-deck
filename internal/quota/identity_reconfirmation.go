package quota

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

func (s *Store) CommitClaudeUsage(ctx context.Context, cycle RefreshCycle, expected Generation, usage ClaudeProseResult, identity ClaudeIdentityResult) (WriteOutcome, error) {
	return s.commitClaudeUsage(ctx, cycle, expected, usage, identity, nil)
}

func (s *Store) commitClaudeUsage(ctx context.Context, cycle RefreshCycle, expected Generation, usage ClaudeProseResult, identity ClaudeIdentityResult, schedule *claudeScheduleUpdate) (WriteOutcome, error) {
	if len(usage.Windows) == 0 {
		return WriteUnresolved, errors.New("missing Claude usage windows")
	}
	return s.cycleWrite(ctx, cycle, func(ctx context.Context, conn *sql.Conn) (bool, error) {
		state, seq, err := readClaudeContext(ctx, conn)
		if err != nil || expected != state.Generation || cycle.seq < seq {
			return false, err
		}
		var before claudeWindowFacts
		if schedule != nil {
			before, err = readClaudeWindowFacts(ctx, conn)
			if err != nil {
				return false, err
			}
		}
		stamp, _ := refreshBootStamp()
		frame, err := newClaudeFrame(ctx, conn, expected, ObservationClock{cycle.at, stamp}, 0)
		if err != nil {
			return false, err
		}
		for _, window := range usage.Windows {
			window.Client, window.Source, window.ObservedAt = ClientClaude, SourceClaudeProse, cycle.at
			window.AccountEvidence = 0
			if _, _, _, err := frame.write(ctx, conn, window, cycle.seq); err != nil {
				return false, err
			}
		}
		if err := frame.finish(ctx, conn, cycle.at, usage.reportedWindowKeys()); err != nil {
			return false, err
		}
		if err := pruneClaudeModelWindows(ctx, conn, cycle.at, usage.reportedWindowKeys()); err != nil {
			return false, err
		}
		if err := putEnvelope(ctx, conn, EnvelopeRecord{
			Client: ClientClaude, Applicable: true, Source: SourceClaudeProse, ObservedAt: cycle.at,
		}, false, expected, cycle.seq); err != nil {
			return false, err
		}
		if schedule != nil {
			if err := schedule.write(ctx, conn, before); err != nil {
				return false, err
			}
		}
		confirmed, err := s.claudeUsageConfirmedGeneration(ctx, conn, cycle, state, identity)
		if err != nil {
			return false, err
		}
		err = finishClaudeUsage(ctx, conn, confirmed)
		return err == nil, err
	})
}

func (s *Store) claudeUsageConfirmedGeneration(ctx context.Context, q quotaSQL, cycle RefreshCycle, state ClaudeContext, identity ClaudeIdentityResult) (Generation, error) {
	proof := identity.proof
	if state.Gate != CaptureBlocked || identity.Outcome != WriteCommitted || identity.Generation != state.Generation ||
		proof == nil || proof.owner != s || proof.seq != cycle.seq {
		return state.ConfirmedGeneration, nil
	}
	var matches bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM quota_identities WHERE client='claude'
		AND baseline_kind='subscription' AND baseline_correlation=? AND success_cycle_seq=?)`,
		hex.EncodeToString(proof.correlation[:]), proof.seq).Scan(&matches)
	if matches {
		return state.Generation, err
	}
	return state.ConfirmedGeneration, err
}

// A comparable account with a different subscription baseline is a mismatch.
// Missing comparison or a missing subscription baseline yields no evidence.
func claudeBaselineEvidence(ctx context.Context, q quotaSQL, comparison *claudeComparison) (evidence int, mismatch bool, err error) {
	if comparison == nil {
		return 0, false, nil
	}
	var matches bool
	err = q.QueryRowContext(ctx, `SELECT baseline_correlation=? AND baseline_key_id=? FROM quota_identities
		WHERE client='claude' AND baseline_kind='subscription'`, hex.EncodeToString(comparison.correlation[:]),
		hex.EncodeToString(comparison.keyID[:])).Scan(&matches)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if matches {
		return 1, false, nil
	}
	return 0, true, nil
}

// Usage alone clears the invalidation notice but never confirms a generation.
func finishClaudeUsage(ctx context.Context, q quotaSQL, confirmed Generation) error {
	_, err := q.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET invalidated_at='',invalidated_reason='',
		confirmed_generation=? WHERE client='claude'`, confirmed)
	return err
}

func (s *Store) CommitClaudeUsageFailure(ctx context.Context, cycle RefreshCycle, expected Generation, failure UsageFailure) (WriteOutcome, error) {
	if err := validateUsageFailure(ClientClaude, failure); err != nil {
		return WriteUnresolved, err
	}
	boundary := ObservationClock{failure.FailureObservedAt, failure.FailureStamp}
	return s.cycleWrite(ctx, cycle, func(ctx context.Context, conn *sql.Conn) (bool, error) {
		state, seq, err := readClaudeContext(ctx, conn)
		if err != nil || expected != state.Generation || cycle.seq < seq {
			return false, err
		}
		if err = bindSuspendedClaudeFailure(ctx, conn, expected, boundary); err != nil {
			return false, err
		}
		err = bindRetentionFailure(ctx, conn, ClientClaude, expected, boundary)
		if err == nil {
			err = writeUsageFailure(ctx, conn, ClientClaude, cycle.seq, expected, failure)
		}
		if err == nil && failure.claudeSchedule != nil {
			var current claudeWindowFacts
			current, err = readClaudeWindowFacts(ctx, conn)
			if err == nil {
				err = failure.claudeSchedule.persist(ctx, conn, current, false)
			}
		}
		return err == nil, err
	})
}

func validateUsageFailure(client Client, f UsageFailure) error {
	if (f.Trigger != TriggerBackground && f.Trigger != TriggerManual) ||
		(f.Reason != ReasonProbeFailed && f.Reason != ReasonParseFailed) || f.FailureObservedAt.IsZero() {
		return errors.New("invalid quota usage failure")
	}
	switch f.Detail {
	case "":
		return nil
	case DetailMissingLine, DetailShapeInvalid, DetailTimezoneUnresolved:
		if client == ClientClaude && f.Reason == ReasonParseFailed {
			return nil
		}
	}
	return errors.New("invalid quota usage failure detail")
}

func writeUsageFailure(ctx context.Context, q quotaSQL, client Client, seq CycleSeq, gen Generation, f UsageFailure) error {
	if f.authenticationFailed {
		if err := invalidateSamplesIfInstalled(ctx, q, client); err != nil {
			return err
		}
	}
	background := f.Trigger == TriggerBackground
	if !background {
		f.FailureAt, f.BackoffUntil = time.Time{}, time.Time{}
	}
	_, err := q.ExecContext(ctx, `INSERT INTO quota_envelopes_v2(client,cycle_seq,context_generation,failure,failure_detail,
		failure_observed_at,failure_at,backoff_until) VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(client) DO UPDATE SET cycle_seq=excluded.cycle_seq,failure=excluded.failure,
		failure_detail=excluded.failure_detail,failure_observed_at=excluded.failure_observed_at,
		failure_at=CASE WHEN ? THEN excluded.failure_at ELSE failure_at END,
		backoff_until=CASE WHEN ? THEN excluded.backoff_until ELSE backoff_until END`,
		client, seq, gen, f.Reason, f.Detail, timeValue(f.FailureObservedAt), timeValue(f.FailureAt),
		timeValue(f.BackoffUntil), background, background)
	return err
}

func (s *Store) PublishClaudeCaptureGate(ctx context.Context, cycle RefreshCycle, expected Generation, stamp BootStamp) (WriteOutcome, error) {
	if stamp.Boot == "" || stamp.Mono < 0 {
		return WriteDropped, nil
	}
	return s.cycleWrite(ctx, cycle, func(ctx context.Context, conn *sql.Conn) (bool, error) {
		res, err := conn.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET capture_gate='open',
			capture_open_boot=?,capture_open_mono=? WHERE client='claude' AND context_generation=?
			AND confirmed_generation=context_generation AND (capture_gate='blocked' OR
			(capture_gate='open' AND capture_open_boot<>?))`, stamp.Boot, stamp.Mono, expected, stamp.Boot)
		if err != nil {
			return false, err
		}
		n, err := res.RowsAffected()
		return n != 0, err
	})
}

func (s *Store) RecordStatusLineCapture(ctx context.Context, entryAt time.Time, stamp *BootStamp, windows []Observation, comparison *claudeComparison) (WriteOutcome, error) {
	if entryAt.IsZero() {
		return WriteUnresolved, errors.New("missing capture observation time")
	}
	return s.quotaWrite(ctx, 200*time.Millisecond, func(ctx context.Context, conn *sql.Conn) (bool, error) {
		state, _, err := readClaudeContext(ctx, conn)
		if err != nil {
			return false, err
		}
		// The command checks eligibility after chaining. Consent can still
		// be revoked while the capture waits for this writer.
		var consent string
		err = conn.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", settingStatusLineConsent).Scan(&consent)
		if err == nil {
			enabled, err := ParseSwitch(consent)
			if err != nil || !enabled {
				return false, err
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
		switch state.Gate {
		case CaptureOpenInitial:
		case CaptureOpen:
			if stamp == nil || stamp.Boot == "" || stamp.Boot != state.OpenedAt.Boot ||
				stamp.Mono <= state.OpenedAt.Mono || state.ConfirmedGeneration != state.Generation {
				return false, nil
			}
		default:
			return false, nil
		}
		evidence, mismatch, err := claudeBaselineEvidence(ctx, conn, comparison)
		if err != nil || mismatch {
			return false, err
		}
		before, err := readClaudeWindowFacts(ctx, conn)
		if err != nil {
			return false, err
		}
		clock := ObservationClock{Wall: entryAt}
		if stamp != nil {
			clock.Stamp = *stamp
		}
		frame, err := newClaudeFrame(ctx, conn, state.Generation, clock, evidence)
		if err != nil {
			return false, err
		}
		// The captured comparison proves this frame's binding even when
		// the login is stale. Display still requires a current matching login.
		if frame.modern && evidence == 1 && !frame.evidence.Proof.current(entryAt) {
			frame.deferredBinding = hex.EncodeToString(comparison.keyID[:]) + ":" + hex.EncodeToString(comparison.correlation[:])
		}
		changed := false
		for _, window := range windows {
			window.Client, window.Source, window.ObservedAt = ClientClaude, SourceClaudeStatusLine, entryAt
			window.AccountEvidence = evidence
			accepted, _, _, err := frame.write(ctx, conn, window, 0)
			if err != nil {
				return false, err
			}
			changed = changed || accepted
		}
		if changed {
			if err = frame.finish(ctx, conn, entryAt, nil); err == nil {
				err = resetClaudeIdleSchedule(ctx, conn, before, false)
			}
			if err == nil {
				err = replanClaude(ctx, conn, entryAt)
			}
		}
		return changed, err
	})
}

func (s *Store) CommitCodexCycle(ctx context.Context, cycle RefreshCycle, result CodexCycleResult, backoffBaseAt, backoffUntil time.Time) (WriteOutcome, error) {
	if result.Usage != nil && result.Failure != nil {
		return WriteUnresolved, errors.New("Codex usage success and failure are mutually exclusive")
	}
	if result.Identity != nil {
		if err := validateIdentity(ClientCodex, *result.Identity); err != nil {
			return WriteUnresolved, err
		}
	}
	if result.Failure != nil {
		if err := validateUsageFailure(ClientCodex, *result.Failure); err != nil {
			return WriteUnresolved, err
		}
	}
	return s.cycleWrite(ctx, cycle, func(ctx context.Context, conn *sql.Conn) (bool, error) {
		var seq, prior, rejected CycleSeq
		var observedAt, digest string
		schema, err := readQuotaSchemaVersion(ctx, conn)
		if err != nil {
			return false, err
		}
		modern := schema >= store.QuotaRetentionSchemaVersion
		col := "0"
		if modern {
			col = "rejected_through_seq"
		}
		err = conn.QueryRowContext(ctx, "SELECT cycle_seq,observed_at,account_id,"+col+" FROM quota_envelopes_v2 WHERE client='codex'").Scan(&seq, &observedAt, &digest, &rejected)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
		err = conn.QueryRowContext(ctx, "SELECT attempt_cycle_seq FROM quota_identities WHERE client='codex'").Scan(&prior)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
		if cycle.seq <= seq || cycle.seq <= prior {
			return false, nil
		}
		if observedAt != "" && result.Usage != nil {
			previous, err := time.Parse(timeLayout, observedAt)
			if err != nil {
				return false, errors.New("invalid Codex quota observation time")
			}
			if cycle.at.Before(previous) || cycle.at.Equal(previous) && seq > 0 {
				result.Usage = nil
			}
		}
		identityWritten := result.Identity != nil
		if identityWritten {
			if err := writeIdentity(ctx, conn, ClientCodex, cycle, *result.Identity, backoffBaseAt, backoffUntil); err != nil {
				return false, err
			}
		}
		// A successful account-only result may reject the previous reading. Keep
		// that fence even when discardOnAccountChange replaces the envelope.
		different := func(a, b string) bool { return a != "" && b != "" && a != b }
		id := result.proof.identityDigest
		var usageID string
		if result.Usage != nil {
			usageID = accountDigest(ClientCodex, result.Usage.AccountID)
		}
		if modern && (different(id, digest) || different(usageID, digest) || different(id, usageID) || identityWritten && result.Identity.State == IdentitySignedOut) {
			rejected = rejectCodexReading(rejected, seq, observedAt)
			if _, err = conn.ExecContext(ctx, "UPDATE quota_envelopes_v2 SET rejected_through_seq=? WHERE client='codex'", rejected); err != nil {
				return false, err
			}
		}
		if result.Failure != nil {
			if err := bindRetentionFailure(ctx, conn, ClientCodex, 0, ObservationClock{result.Failure.FailureObservedAt, result.Failure.FailureStamp}); err != nil {
				return false, err
			}
			err := writeUsageFailure(ctx, conn, ClientCodex, cycle.seq, 0, *result.Failure)
			return err == nil, err
		}
		if result.Usage == nil {
			return identityWritten, nil
		}
		if err := writeCodexUsage(ctx, conn, cycle, result); err != nil {
			return false, err
		}
		if modern && rejected != 0 {
			if _, err = conn.ExecContext(ctx, "UPDATE quota_envelopes_v2 SET rejected_through_seq=? WHERE client='codex'", rejected); err != nil {
				return false, err
			}
		}
		if identityWritten && result.Identity.State == IdentityIdentified && result.proof.matched {
			_, err := conn.ExecContext(ctx, "UPDATE quota_identities SET association='confirmed',association_cycle_seq=? WHERE client='codex'", cycle.seq)
			return err == nil, err
		}
		return true, nil
	})
}

// rejectCodexReading moves the fence past the stored reading. It never moves
// back, and a reading older than sequences keeps its own marker.
func rejectCodexReading(rejected, seq CycleSeq, observedAt string) CycleSeq {
	if seq == 0 && observedAt != "" && rejected == 0 {
		return rejectedLegacyZero
	}
	if seq > 0 {
		return max(rejected, seq)
	}
	return rejected
}

func writeCodexUsage(ctx context.Context, conn *sql.Conn, cycle RefreshCycle, result CodexCycleResult) error {
	usage := result.Usage
	if _, err := invalidateSamplesForAccount(ctx, conn, ClientCodex, accountDigest(ClientCodex, usage.AccountID)); err != nil {
		return err
	}
	for _, window := range usage.Windows {
		window.Client, window.Source, window.ObservedAt = ClientCodex, SourceCodex, cycle.at
		window.AccountID = usage.AccountID
		kind := anonymousEvidence
		if result.proof.matched {
			kind = directEvidence
		}
		evidence := windowEvidence{Kind: kind, Receipt: ObservationClock{Wall: cycle.at}}
		if _, _, _, err := writeQuotaWindowWithEvidence(ctx, conn, window, 0, cycle.seq, &evidence); err != nil {
			return err
		}
	}
	if err := pruneWindows(ctx, conn, ClientCodex, usage.AccountID, observedWindowKeys(usage.Windows)); err != nil {
		return err
	}
	return putEnvelope(ctx, conn, EnvelopeRecord{
		Client: ClientCodex, AccountID: usage.AccountID, Applicable: true,
		Source: SourceCodex, ObservedAt: cycle.at, Plan: usage.Plan, PlanReason: usage.PlanReason,
		Billing: usage.Billing, ResetAllowance: usage.ResetAllowance,
	}, usage.planUnsafe, 0, cycle.seq)
}
