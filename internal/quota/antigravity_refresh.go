package quota

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/platform"
	"golang.org/x/sys/unix"
)

type antigravityRefreshInput struct {
	state    antigravityCaptureState
	settings Settings
	route    antigravityRouteState
	keyID    string
	sample   *antigravitySampleBinding
}

var errAntigravityRefreshInputsChanged = errors.New("Antigravity refresh inputs changed")

func currentAlertCycle(ctx context.Context, conn quotaSQL, cycle RefreshCycle) (bool, error) {
	var current, revalidate CycleSeq
	err := conn.QueryRowContext(ctx, `SELECT seq,revalidate_seq FROM quota_cycle WHERE singleton=1`).Scan(&current, &revalidate)
	return err == nil && current == cycle.seq && revalidate < cycle.seq, err
}

func (s Scheduler) antigravityRefreshInput(ctx context.Context, conn quotaSQL, g *QuotaDeliveryGuard, lock heldDeliveryGuard) (antigravityRefreshInput, error) {
	var v antigravityRefreshInput
	if g.anchor == nil || g.anchor.checkCore() != nil || g.verify(lock) != nil {
		return v, ErrQuotaDeliveryUnavailable
	}
	if ok, err := currentAlertCycle(ctx, conn, g.cycle); err != nil || !ok {
		return v, errors.Join(ErrQuotaDeliveryUnavailable, err)
	}
	settings, err := LoadSettings(ctx, antigravityCaptureSettings{conn})
	if err != nil {
		return v, err
	}
	v.settings = settings
	v.state, err = readAntigravityCaptureState(ctx, conn)
	if err != nil {
		return v, err
	}
	if epoch, ok := g.layout().readEpoch(lock.dir); !ok || epoch != v.state.Generation {
		return v, ErrQuotaDeliveryUnavailable
	}
	v.route.reason = ReasonProbeDisabled
	if settings.ProbeEnabled && settings.ClientEnabled(ClientAntigravity) {
		v.route = readAntigravityRoute(s.AntigravityHome)
		v.keyID = localAntigravityKeyID(lock.dir)
	}
	return v, nil
}

func localAntigravityKeyID(dir int) string {
	key, err := readIdentityKey(dir, antigravityIdentityKeyName)
	if err != nil {
		return ""
	}
	return antigravityKeyID(key)
}

func (v antigravityRefreshInput) comparableIdentity(now time.Time) bool {
	return v.state.identity == IdentityIdentified && v.keyID != "" && v.state.baseline.keyID == v.keyID &&
		v.state.baseline.correlation != "" && !now.Before(v.state.identityAt) &&
		!now.After(v.state.identityAt.Add(2*v.settings.ProbeInterval))
}

func (s Scheduler) revalidateAntigravityLocal(ctx context.Context, g *QuotaDeliveryGuard) (Reason, error) {
	reason := ReasonProbeFailed
	err := g.locked(ctx, func(lock heldDeliveryGuard) error {
		_, err := s.Store.cycleWrite(ctx, g.cycle, func(ctx context.Context, conn *sql.Conn) (bool, error) {
			v, err := s.antigravityRefreshInput(ctx, conn, g, lock)
			if err != nil {
				return false, err
			}
			reason = v.route.reason
			if reason == ReasonProbeDisabled {
				if v.state.Gate == CaptureBlocked {
					return false, nil
				}
				return true, setAntigravityCaptureGate(ctx, conn, false, BootStamp{})
			}
			next := v.state.Generation
			var changed bool
			at := s.now().UTC()
			if reason != "" {
				changed, next, err = applyAntigravityBlockedRoute(ctx, conn, v.state, reason, at)
			} else {
				changed, next, err = revalidateAntigravityPersonalRoute(ctx, conn, v, at)
				if v.state.signedOut() {
					reason = ReasonSignedOut
				}
			}
			if err != nil || !changed {
				return false, err
			}
			if !v.route.matches(readAntigravityRoute(s.AntigravityHome)) ||
				g.anchor.checkCore() != nil || g.verify(lock) != nil ||
				v.route.reason == "" && v.keyID != localAntigravityKeyID(lock.dir) {
				return false, ErrQuotaDeliveryUnavailable
			}
			if next != v.state.Generation {
				err = g.publish(lock, next)
			}
			return true, err
		})
		return err
	})
	return reason, err
}

func revalidateAntigravityPersonalRoute(ctx context.Context, conn quotaSQL, v antigravityRefreshInput, at time.Time) (bool, Generation, error) {
	state := v.state
	next := state.Generation
	if v.keyID != "" && state.baseline.keyID != "" && v.keyID != state.baseline.keyID {
		next++
		err := invalidateAntigravity(ctx, conn, next, at, InvalidatedIdentityKeyReset, !state.framesAt.IsZero() || state.Invalidation != "")
		return err == nil, next, err
	}
	result, err := conn.ExecContext(ctx, `INSERT INTO quota_envelopes_v2(client,applicable,capture_gate) VALUES('antigravity',1,'blocked')
		ON CONFLICT(client) DO UPDATE SET applicable=1,applicable_reason=''
		WHERE applicable<>1 OR applicable_reason<>''`)
	if err != nil {
		return false, next, err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return false, next, err
	}
	stamp, stamped := refreshBootStamp()
	open := antigravityCaptureSelected(v.settings) && !v.state.signedOut()
	if open && state.Gate == CaptureOpen && stamped && state.OpenedAt.Boot == stamp.Boot && state.ConfirmedGeneration == next {
		return changed > 0, next, nil
	}
	if open && stamped && v.comparableIdentity(at) {
		return true, next, setAntigravityCaptureGate(ctx, conn, true, stamp)
	}
	if state.Gate != CaptureBlocked {
		return true, next, setAntigravityCaptureGate(ctx, conn, false, BootStamp{})
	}
	return changed > 0, next, nil
}

type antigravityManualResult struct {
	reading       AntigravityQuotaReading
	reason        Reason
	creditsReason Reason
	startedAt, at time.Time
	creditsAt     time.Time
	sample        *antigravitySampleBinding
}

func (s Scheduler) runAntigravityManual(ctx context.Context, g *QuotaDeliveryGuard) (Reason, bool, error) {
	d, ok := ctx.Deadline()
	if !ok {
		return ReasonProbeFailed, false, nil
	}
	probeCtx, cancel := context.WithDeadline(ctx, d.Add(-RefreshReportBudget-refreshWriteAndCleanup-refreshGuardWait-refreshProcessExit))
	defer cancel()
	if probeCtx.Err() != nil {
		return ReasonProbeFailed, false, nil
	}
	probeFactory := s.NewAntigravityProbe
	if probeFactory == nil {
		probeFactory = func(home string) (AntigravityManualProbe, error) { return newAntigravityExecutor(home) }
	}
	ticket, denied, err := s.readAntigravityTicket(probeCtx, g, false)
	if err != nil || denied != "" {
		return denied, false, err
	}
	probe, probeErr := probeFactory(filepath.Dir(filepath.Dir(filepath.Dir(ticket.route.path))))
	current, denied, err := s.readAntigravityTicket(probeCtx, g, true)
	if err != nil || denied != "" {
		return denied, false, err
	}
	if !ticket.matches(current) {
		return ReasonProbeFailed, false, errAntigravityRefreshInputsChanged
	}
	result := antigravityManualResult{startedAt: s.now().UTC(), reason: ReasonProbeFailed}
	if probeErr == nil && probe != nil && probeCtx.Err() == nil {
		start, startOK := captureMonotonic()
		result.reading, result.reason = probe.Quota(probeCtx, result.startedAt)
		end, endOK := captureMonotonic()
		if startOK && endOK && start > 0 && end >= start {
			result.sample = current.sample
		}
	}
	if probeCtx.Err() != nil && result.reason != ReasonSignedOut {
		result.reason = ReasonProbeFailed
	}
	result.at = s.now().UTC()
	if result.at.Before(result.startedAt) {
		return ReasonProbeFailed, false, nil
	}
	if result.reason == "" && probeCtx.Err() == nil {
		credits, denied, err := s.antigravityCreditsEligible(probeCtx, g, ticket, result.reading)
		if err != nil || denied != "" {
			if probeCtx.Err() == nil {
				return denied, false, err
			}
			// The primary reading can still use the reserved commit budget.
			credits = false
		}
		if credits && probeCtx.Err() == nil {
			switch reason := probe.Credits(probeCtx); reason {
			case ReasonSignedOut:
				result.reason, result.at = ReasonSignedOut, s.now().UTC()
			case "":
				if at := s.now().UTC(); !at.Before(result.at) && probeCtx.Err() == nil {
					result.creditsAt = at
				} else {
					result.creditsReason = ReasonProbeFailed
				}
			default:
				result.creditsReason = reason
			}
		}
		if result.reason == "" && !hasAntigravityWindow(result.reading.Windows) {
			result.reason = ReasonNotReported
		}
	}
	if !hasRefreshBudget(ctx, refreshGuardWait+refreshWriteAndCleanup) || result.at.Before(result.startedAt) {
		return ReasonProbeFailed, false, nil
	}
	return s.commitAntigravityManual(ctx, g, ticket, result)
}

func (v antigravityRefreshInput) matches(current antigravityRefreshInput) bool {
	return v.route.matches(current.route) && v.settings.AntigravityStatusLineConsent == current.settings.AntigravityStatusLineConsent &&
		v.state.ClaudeContext == current.state.ClaudeContext && v.state.baseline == current.state.baseline &&
		v.state.identity == current.state.identity && v.keyID == current.keyID
}

func (v antigravityRefreshInput) manualDenial() Reason {
	if v.route.reason != "" {
		return v.route.reason
	}
	if guarded, err := platform.GuardClientWrite(v.route.path); err != nil || guarded != v.route.path {
		return ReasonProbeFailed
	}
	return ""
}

func (s Scheduler) readAntigravityTicket(ctx context.Context, g *QuotaDeliveryGuard, bindSample bool) (v antigravityRefreshInput, denied Reason, err error) {
	err = g.locked(ctx, func(lock heldDeliveryGuard) error {
		var err error
		v, err = readQuota(s.Store.db, ctx, func(r *SnapshotReader) (antigravityRefreshInput, error) {
			current, err := s.antigravityRefreshInput(ctx, r.tx, g, lock)
			if err != nil || !bindSample || current.state.signedOut() {
				return current, err
			}
			active, err := readAntigravitySample(ctx, r.tx, sampleActive)
			if errors.Is(err, errInvalidStoredSample) {
				return current, nil
			}
			if err == nil && active != nil && active.waiting() && active.generation == current.state.Generation {
				binding := active.antigravitySampleBinding
				current.sample = &binding
			}
			return current, err
		})
		if err == nil {
			denied = v.manualDenial()
		}
		return err
	})
	return v, denied, err
}

func (s Scheduler) antigravityCreditsEligible(ctx context.Context, g *QuotaDeliveryGuard, ticket antigravityRefreshInput, reading AntigravityQuotaReading) (eligible bool, denied Reason, err error) {
	err = g.locked(ctx, func(lock heldDeliveryGuard) error {
		eligible, err = readQuota(s.Store.db, ctx, func(r *SnapshotReader) (bool, error) {
			current, err := s.antigravityRefreshInput(ctx, r.tx, g, lock)
			if err != nil {
				return false, err
			}
			if denied = current.manualDenial(); denied != "" {
				return false, nil
			}
			if !ticket.matches(current) {
				denied = ReasonProbeFailed
				return false, errAntigravityRefreshInputsChanged
			}
			if reading.CreditsApplicable != nil {
				return *reading.CreditsApplicable, nil
			}
			now := s.now().UTC()
			if !current.comparableIdentity(now) {
				return false, nil
			}
			email, _, _, ok := maskedIdentityEmail(reading.Email)
			key, keyErr := readIdentityKey(lock.dir, antigravityIdentityKeyName)
			if !ok || keyErr != nil || antigravityKeyID(key) != current.keyID ||
				antigravityIdentityMAC(key, "email\x00"+strings.ToLower(email)) != current.state.baseline.correlation {
				return false, nil
			}
			usage, _, err := r.Usage(ctx, ClientAntigravity)
			at := usage.Envelope.CreditsObservedAt
			return err == nil && usage.Envelope.CreditsAccountEvidence == 1 && !at.IsZero() &&
				!now.Before(at) && !now.After(at.Add(2*current.settings.ProbeInterval)), err
		})
		return err
	})
	return eligible, denied, err
}

func hasAntigravityWindow(windows []Observation) bool {
	for _, window := range windows {
		if !window.Disabled {
			return true
		}
	}
	return false
}

func (s Scheduler) commitAntigravityManual(ctx context.Context, g *QuotaDeliveryGuard, ticket antigravityRefreshInput, result antigravityManualResult) (Reason, bool, error) {
	reason := ReasonProbeFailed
	quotaCommitted := false
	err := g.locked(ctx, func(lock heldDeliveryGuard) error {
		var windowPublished bool
		outcome, err := s.Store.cycleWrite(ctx, g.cycle, func(ctx context.Context, conn *sql.Conn) (bool, error) {
			current, err := s.antigravityRefreshInput(ctx, conn, g, lock)
			if err != nil {
				return false, err
			}
			if denied := current.manualDenial(); denied != "" {
				reason = denied
				return false, nil
			}
			state := current.state
			if !ticket.matches(current) {
				return false, errAntigravityRefreshInputsChanged
			}
			if (state.identityAt.After(result.startedAt) || state.framesAt.After(result.startedAt)) && result.reason == ReasonSignedOut ||
				!state.InvalidatedAt.IsZero() && !result.at.After(state.InvalidatedAt) {
				return false, nil
			}
			changed, published, next, keyID, err := applyAntigravityManual(ctx, conn, lock.dir, current, result, s.SampleUsagePending)
			if err != nil {
				return false, err
			}
			current.route = readAntigravityRoute(s.AntigravityHome)
			if current.manualDenial() != "" || !ticket.route.matches(current.route) || keyID != localAntigravityKeyID(lock.dir) {
				return false, errAntigravityRefreshInputsChanged
			}
			if g.anchor.checkCore() != nil || g.verify(lock) != nil {
				return false, ErrQuotaDeliveryUnavailable
			}
			if next != state.Generation {
				if err := g.publish(lock, next); err != nil {
					return false, err
				}
			}
			reason = result.reason
			if current.state.signedOut() && (!changed || reason != "") {
				reason = ReasonSignedOut
			} else if result.creditsReason != "" {
				reason = result.creditsReason
			}
			windowPublished = published
			return changed, nil
		})
		quotaCommitted = outcome == WriteCommitted && windowPublished
		return err
	})
	return reason, quotaCommitted && err == nil, err
}

func applyAntigravityManual(ctx context.Context, conn quotaSQL, dir int, input antigravityRefreshInput, result antigravityManualResult, pending SampleUsagePending) (changed, windowPublished bool, generation Generation, keyID string, err error) {
	state := input.state
	next, keyID := state.Generation, input.keyID
	at := result.at
	priorQuota := !state.framesAt.IsZero() || state.Invalidation != ""
	if result.reason == ReasonSignedOut {
		if state.signedOut() {
			return false, false, next, keyID, nil
		}
		next++
		if err := invalidateAntigravity(ctx, conn, next, at, InvalidatedSignedOut, priorQuota); err != nil {
			return false, false, next, keyID, err
		}
		_, err := conn.ExecContext(ctx, `INSERT INTO quota_identities(client,attempted_at,success_state,success_observed_at,identity_source)
			VALUES('antigravity',?,'signed_out',?,?)`, timeValue(at), timeValue(at), PlanSourceAntigravityQuota)
		if err == nil && !priorQuota {
			_, err = conn.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET failure='signed_out',failure_observed_at=? WHERE client='antigravity'`, timeValue(at))
		}
		return true, false, next, keyID, err
	}
	if result.reason != "" && result.reason != ReasonNotReported {
		if state.signedOut() {
			return false, false, next, keyID, nil
		}
		changed, _, err := writeAntigravityReading(ctx, conn, state, at, SourceAntigravityQuota, nil, result.reason, 0, nil)
		return changed, false, next, keyID, err
	}

	email, local, masked, comparable := maskedIdentityEmail(result.reading.Email)
	var correlation string
	if comparable {
		key, err := readIdentityKey(dir, antigravityIdentityKeyName)
		if errors.Is(err, unix.ENOENT) {
			if err = createIdentityKey(dir, antigravityIdentityKeyName); err == nil {
				key, err = readIdentityKey(dir, antigravityIdentityKeyName)
			}
		}
		if err != nil {
			return false, false, next, keyID, err
		}
		keyID = antigravityKeyID(key)
		correlation = antigravityIdentityMAC(key, "email\x00"+strings.ToLower(email))
	}
	var invalidation ContextInvalidation
	if correlation != "" {
		if state.baseline.keyID != "" && state.baseline.keyID != keyID {
			invalidation = InvalidatedIdentityKeyReset
		} else if state.baseline.correlation != "" && state.baseline.correlation != correlation {
			invalidation = InvalidatedContextChanged
		}
	}
	if invalidation != "" {
		if !at.After(state.identityAt) || state.framesAt.After(result.startedAt) {
			return false, false, next, keyID, nil
		}
		next++
		if err := invalidateAntigravity(ctx, conn, next, at, invalidation, priorQuota); err != nil {
			return false, false, next, keyID, err
		}
		var err error
		state, err = readAntigravityCaptureState(ctx, conn)
		if err != nil {
			return false, false, next, keyID, err
		}
	}

	identityChanged := correlation != "" && !at.Before(state.identityAt)
	if identityChanged {
		safe := sanitizeIdentityPlan(result.reading.PlanTier, newIdentityForbiddenSet(local, email))
		plan := ""
		if safe.value != "" {
			var err error
			plan, err = encodePlanSources(PlanSourceAntigravityQuota, PlanSources{planTier: safe})
			if err != nil {
				return false, false, next, keyID, err
			}
		}
		if err := writeAntigravityIdentity(ctx, conn, at, masked, correlation, keyID, PlanSourceAntigravityQuota, plan); err != nil {
			return false, false, next, keyID, err
		}
	}
	if input.state.signedOut() && !identityChanged {
		return false, false, next, keyID, nil
	}
	evidence := boolToInt(identityChanged || correlation != "" && correlation == state.baseline.correlation && keyID == state.baseline.keyID)
	if antigravityCaptureSelected(input.settings) && identityChanged && (invalidation != "" || input.state.signedOut() || state.Gate != CaptureOpen) {
		if stamp, ok := refreshBootStamp(); ok {
			if err := setAntigravityCaptureGate(ctx, conn, true, stamp); err != nil {
				return false, false, next, keyID, err
			}
		}
	}
	for i := range result.reading.Windows {
		window := &result.reading.Windows[i]
		window.Client, window.Source, window.ObservedAt, window.AccountID = ClientAntigravity, SourceAntigravityQuota, at, ""
	}
	var sample *antigravitySampleObservation
	if result.sample != nil && invalidation == "" {
		sample = &antigravitySampleObservation{
			source: SourceAntigravityQuota, ticket: result.sample, from: result.startedAt, to: at, observedAt: at, pending: pending,
		}
		if evidence == 1 {
			sample.accountDigest, sample.keyID = correlation, keyID
		}
	}
	changed, windowPublished, err = writeAntigravityReading(ctx, conn, state, at, SourceAntigravityQuota, result.reading.Windows, ReasonNotReported, evidence, sample)
	if err != nil {
		return false, false, next, keyID, err
	}
	if !result.creditsAt.IsZero() {
		_, err = conn.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET credits_observed_at=?,credits_account_evidence=? WHERE client='antigravity'`,
			timeValue(result.creditsAt), evidence)
		return true, windowPublished, next, keyID, err
	}
	if result.reading.CreditsApplicable != nil && !*result.reading.CreditsApplicable {
		r, err := conn.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET credits_observed_at='',credits_account_evidence=0
			WHERE client='antigravity' AND credits_observed_at<>''`)
		if err != nil {
			return false, false, next, keyID, err
		}
		n, err := r.RowsAffected()
		return changed || identityChanged || n > 0, windowPublished, next, keyID, err
	}
	return changed || identityChanged, windowPublished, next, keyID, nil
}
