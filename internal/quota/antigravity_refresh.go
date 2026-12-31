package quota

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/platform"
	"golang.org/x/sys/unix"
)

type antigravityRefreshInput struct {
	state        antigravityCaptureState
	settings     Settings
	route        antigravityRouteState
	keyID        string
	sample       *antigravitySampleBinding
	newestWindow time.Time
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

func (v antigravityRefreshInput) keyReplaced() bool {
	return v.keyID != "" && v.state.baseline.keyID != "" && v.keyID != v.state.baseline.keyID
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
			if v.keyReplaced() {
				// A replaced key withdraws the account whatever the route says,
				// including readings kept while that route is paused.
				next++
				err = invalidateAntigravity(ctx, conn, next, at, InvalidatedIdentityKeyReset, !v.state.framesAt.IsZero() || v.state.Invalidation != "")
				changed = err == nil
			} else if reason != "" {
				changed, next, err = applyAntigravityBlockedRoute(ctx, conn, v.state, reason, at)
			} else {
				changed, next, err = revalidateAntigravityPersonalRoute(ctx, conn, v, at)
			}
			if reason == "" && v.state.signedOut() {
				reason = ReasonSignedOut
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
	replanned, err := replanSuspended(ctx, conn, state, v.settings.ProbeInterval, at)
	if err != nil {
		return false, next, err
	}
	result, err := conn.ExecContext(ctx, `INSERT INTO quota_envelopes_v2(client,applicable,capture_gate) VALUES('antigravity',1,'blocked')
		ON CONFLICT(client) DO UPDATE SET applicable=1,applicable_reason=''
		WHERE applicable<>1 OR applicable_reason<>''`)
	if err != nil {
		return false, next, err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return false, next, err
	}
	changed := replanned || updated > 0
	stamp, stamped := refreshBootStamp()
	open := antigravityCaptureSelected(v.settings) && !v.state.signedOut()
	if open && state.Gate == CaptureOpen && stamped && state.OpenedAt.Boot == stamp.Boot && state.ConfirmedGeneration == next {
		return changed, next, nil
	}
	if open && stamped && v.comparableIdentity(at) {
		return true, next, setAntigravityCaptureGate(ctx, conn, true, stamp)
	}
	if state.Gate != CaptureBlocked {
		return true, next, setAntigravityCaptureGate(ctx, conn, false, BootStamp{})
	}
	return changed, next, nil
}

type antigravityRefreshResult struct {
	trigger       Trigger
	reading       AntigravityQuotaReading
	reason        Reason
	creditsReason Reason
	startedAt, at time.Time
	stamp         BootStamp // pairs with at for a quota reading or failure
	creditsAt     time.Time
	sample        *antigravitySampleBinding
}

type antigravityProbePlan struct {
	quota   func(context.Context, time.Time) (AntigravityQuotaReading, Reason)
	credits func(context.Context) Reason
}

func (s Scheduler) prepareAntigravityProbe(ctx context.Context, g *QuotaDeliveryGuard, ticket antigravityRefreshInput, trigger Trigger, admit func(context.Context) (context.Context, error)) antigravityProbePlan {
	home := filepath.Dir(filepath.Dir(filepath.Dir(ticket.route.path)))
	if s.NewAntigravityProbe != nil {
		probe, err := s.NewAntigravityProbe(home)
		if err != nil || probe == nil {
			return antigravityProbePlan{}
		}
		query := probe.Quota
		var credits func(context.Context) Reason
		if trigger == TriggerManual {
			credits = probe.Credits
		} else if usage, ok := probe.(antigravityUsageProbe); ok {
			query = usage.Usage
		} else {
			return antigravityProbePlan{}
		}
		return antigravityProbePlan{quota: func(ctx context.Context, at time.Time) (AntigravityQuotaReading, Reason) {
			ctx, err := admit(ctx)
			if err != nil {
				return AntigravityQuotaReading{}, ReasonProbeFailed
			}
			return query(ctx, at)
		}, credits: credits}
	}
	registry := registeredAntigravityProfiles
	if s.antigravityProfiles != nil {
		registry = *s.antigravityProfiles
	} else if testing.Testing() {
		// A test that injects no registry must never reach an agy on PATH.
		registry = antigravityProfileRegistry{}
	}
	if !registry.permitsDiscovery(trigger) {
		return antigravityProbePlan{}
	}
	probe, err := newAntigravityExecutor(home)
	if err != nil {
		return antigravityProbePlan{}
	}
	probe.cache = antigravityCapabilityCache{root: g.root, cycle: g.cycle}
	probe.admit = admit
	s.Interval = ticket.settings.ProbeInterval
	probe.resolveCapability(ctx, s, registry)
	switch probe.capability {
	case antigravityUsage:
		if probe.shapes.usage == nil {
			return antigravityProbePlan{}
		}
	case antigravityLegacyQuota:
		if trigger != TriggerManual || probe.shapes.quota == nil {
			return antigravityProbePlan{}
		}
	default:
		return antigravityProbePlan{}
	}
	plan := antigravityProbePlan{quota: probe.Quota}
	if trigger == TriggerManual && probe.shapes.credits != nil {
		plan.credits = probe.Credits
	}
	return plan
}

func (s Scheduler) runAntigravityProbe(ctx context.Context, g *QuotaDeliveryGuard, trigger Trigger) (Reason, bool, error) {
	d, ok := ctx.Deadline()
	if !ok {
		return ReasonProbeFailed, false, nil
	}
	probeDeadline := d.Add(-RefreshReportBudget - refreshWriteAndCleanup - refreshGuardWait - refreshProcessExit)
	probeCtx, cancel := context.WithDeadline(ctx, probeDeadline)
	defer cancel()
	if probeCtx.Err() != nil {
		return ReasonProbeFailed, false, nil
	}
	var ticket antigravityRefreshInput
	var denied Reason
	var err error
	if trigger == TriggerBackground {
		// A query that a leftover keeps from starting is no attempt, and only
		// one that is due may end a leftover.
		var due bool
		_, due, denied, err = s.antigravityUsageDue(probeCtx, g, false)
		if err == nil && due {
			err = endCycleLeftover(probeCtx, g.cycle, g.root, g.id, ClientAntigravity)
		}
		if err == nil && due {
			ticket, due, denied, err = s.antigravityUsageDue(probeCtx, g, true)
		}
		if err != nil || !due {
			return denied, false, err
		}
	} else {
		ticket, denied, err = s.readAntigravityTicket(probeCtx, g, trigger, false)
	}
	if err != nil || denied != "" {
		return denied, false, err
	}
	var query *quotaQuery
	var admissionErr error
	admit := func(ctx context.Context) (context.Context, error) {
		if query == nil && admissionErr == nil {
			query, admissionErr = beginCycleQuotaQuery(ctx, g.cycle, g.root, g.id, ClientAntigravity)
		}
		if admissionErr != nil {
			return nil, admissionErr
		}
		return query.running(ctx), nil
	}
	refusal := func() error {
		if admissionErr == nil && query != nil {
			return query.failure
		}
		return admissionErr
	}
	defer func() {
		if query != nil {
			query.release()
		}
	}()
	plan := s.prepareAntigravityProbe(probeCtx, g, ticket, trigger, admit)
	if err := refusal(); err != nil {
		return ReasonProbeFailed, false, err
	}
	if plan.quota == nil && trigger == TriggerBackground {
		return "", false, nil
	}
	current, denied, err := s.readAntigravityTicket(probeCtx, g, trigger, trigger == TriggerManual && plan.quota != nil)
	if err != nil || denied != "" {
		return denied, false, err
	}
	if !ticket.matches(current) || trigger == TriggerBackground && ticket.settings.ProbeInterval != current.settings.ProbeInterval {
		return ReasonProbeFailed, false, errAntigravityRefreshInputsChanged
	}
	result := antigravityRefreshResult{trigger: trigger, startedAt: s.now().UTC(), reason: ReasonProbeFailed}
	if trigger == TriggerBackground && !current.newestWindow.Before(result.startedAt.Add(-current.settings.ProbeInterval)) {
		return "", false, nil
	}
	if plan.quota != nil && time.Until(probeDeadline) >= refreshProcessExit && probeCtx.Err() == nil {
		var start int64
		var startOK bool
		if current.sample != nil {
			start, startOK = captureMonotonic()
		}
		result.reading, result.reason = plan.quota(probeCtx, result.startedAt)
		if err := refusal(); err != nil {
			return ReasonProbeFailed, false, err
		}
		if startOK {
			end, endOK := captureMonotonic()
			if endOK && start > 0 && end >= start {
				result.sample = current.sample
			}
		}
	}
	if probeCtx.Err() != nil && result.reason != ReasonSignedOut {
		result.reason = ReasonProbeFailed
	}
	observed := s.observeClaudeFailure()
	result.at, result.stamp = observed.Wall.UTC(), observed.Stamp
	if result.at.Before(result.startedAt) {
		return ReasonProbeFailed, false, nil
	}
	if result.reason == "" && plan.credits != nil && probeCtx.Err() == nil {
		credits, denied, err := s.antigravityCreditsEligible(probeCtx, g, ticket, result.reading)
		if err != nil || denied != "" {
			if probeCtx.Err() == nil {
				return denied, false, err
			}
			// The primary reading can still use the reserved commit budget.
			credits = false
		}
		if credits && time.Until(probeDeadline) >= refreshProcessExit && probeCtx.Err() == nil {
			switch reason := plan.credits(probeCtx); reason {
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
	}
	if query != nil {
		query.release()
	}
	if result.reason == "" && !hasAntigravityWindow(result.reading.Windows) {
		result.reason = ReasonNotReported
	}
	if !hasRefreshBudget(ctx, refreshGuardWait+refreshWriteAndCleanup) || result.at.Before(result.startedAt) {
		return ReasonProbeFailed, false, nil
	}
	return s.commitAntigravityProbe(ctx, g, ticket, result)
}

func (v antigravityRefreshInput) matches(current antigravityRefreshInput) bool {
	return v.route.matches(current.route) && v.settings.AntigravityStatusLineConsent == current.settings.AntigravityStatusLineConsent &&
		v.state.ClaudeContext == current.state.ClaudeContext && v.state.baseline == current.state.baseline &&
		v.state.identity == current.state.identity && v.keyID == current.keyID
}

func (v antigravityRefreshInput) probeDenial(trigger Trigger) Reason {
	if v.route.reason != "" {
		return v.route.reason
	}
	if trigger == TriggerBackground && v.state.signedOut() {
		return ReasonSignedOut
	}
	if v.state.resuming && v.keyID == "" {
		// The key that saved readings are compared under is known and cannot be
		// read now. A client without any earlier key is not held back.
		return ReasonProbeFailed
	}
	if guarded, err := platform.GuardClientWrite(v.route.path); err != nil || guarded != v.route.path {
		return ReasonProbeFailed
	}
	return ""
}

func (s Scheduler) readAntigravityTicket(ctx context.Context, g *QuotaDeliveryGuard, trigger Trigger, bindSample bool) (v antigravityRefreshInput, denied Reason, err error) {
	err = g.locked(ctx, func(lock heldDeliveryGuard) error {
		var err error
		v, err = readQuota(s.Store.db, ctx, func(r *SnapshotReader) (antigravityRefreshInput, error) {
			current, err := s.antigravityRefreshInput(ctx, r.tx, g, lock)
			if err != nil {
				return current, err
			}
			denied = current.probeDenial(trigger)
			if denied != "" {
				return current, nil
			}
			if trigger == TriggerBackground {
				current.newestWindow, err = newestAntigravityWindow(ctx, r.tx, current.state.Generation)
				return current, err
			}
			if !bindSample || current.state.signedOut() {
				return current, nil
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
			if denied = current.probeDenial(TriggerManual); denied != "" {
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

func (s Scheduler) commitAntigravityProbe(ctx context.Context, g *QuotaDeliveryGuard, ticket antigravityRefreshInput, result antigravityRefreshResult) (Reason, bool, error) {
	reason := ReasonProbeFailed
	quotaCommitted := false
	err := g.locked(ctx, func(lock heldDeliveryGuard) error {
		var windowPublished bool
		outcome, err := s.Store.cycleWrite(ctx, g.cycle, func(ctx context.Context, conn *sql.Conn) (bool, error) {
			current, err := s.antigravityRefreshInput(ctx, conn, g, lock)
			if err != nil {
				return false, err
			}
			if denied := current.probeDenial(result.trigger); denied != "" {
				reason = denied
				return false, nil
			}
			state := current.state
			if !ticket.matches(current) || result.trigger == TriggerBackground && ticket.settings.ProbeInterval != current.settings.ProbeInterval {
				return false, errAntigravityRefreshInputsChanged
			}
			if (state.identityAt.After(result.startedAt) || state.framesAt.After(result.startedAt)) && result.reason == ReasonSignedOut ||
				!state.InvalidatedAt.IsZero() && !result.at.After(state.InvalidatedAt) {
				return false, nil
			}
			if result.trigger == TriggerBackground && state.framesAt.After(result.startedAt) &&
				(result.reason == ReasonProbeFailed || result.reason == ReasonParseFailed) {
				reason = ""
				return false, nil
			}
			changed, published, next, keyID, err := applyAntigravityProbe(ctx, conn, lock.dir, current, result, s.SampleUsagePending)
			if err != nil {
				return false, err
			}
			backedOff, err := s.recordAntigravityUsageBackoff(ctx, conn, current, result)
			if err != nil {
				return false, err
			}
			current.route = readAntigravityRoute(s.AntigravityHome)
			if current.probeDenial(result.trigger) != "" || !ticket.route.matches(current.route) || keyID != localAntigravityKeyID(lock.dir) {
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
			return changed || backedOff, nil
		})
		quotaCommitted = outcome == WriteCommitted && windowPublished
		return err
	})
	return reason, quotaCommitted && err == nil, err
}

func applyAntigravityProbe(ctx context.Context, conn quotaSQL, dir int, input antigravityRefreshInput, result antigravityRefreshResult, pending SampleUsagePending) (changed, windowPublished bool, generation Generation, keyID string, err error) {
	state := input.state
	next, keyID := state.Generation, input.keyID
	at := result.at
	receipt := ObservationClock{at, result.stamp}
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
		changed, _, err := writeAntigravityReading(ctx, conn, state, receipt, SourceAntigravityQuota, nil, result.reason, anonymousEvidence, nil)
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
		safe := sanitizeAntigravityPlan(result.reading.PlanTier, newIdentityForbiddenSet(local, email))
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
		// A usage response names no account. A manual read that returns a usable
		// window still shows that someone signed in again, so the signed-out
		// record is dropped and the figures are stored as unconfirmed.
		usable := false
		for _, window := range result.reading.Windows {
			usable = usable || !window.Disabled
		}
		if result.trigger != TriggerManual || !usable {
			return false, false, next, keyID, nil
		}
		if _, err := conn.ExecContext(ctx, `DELETE FROM quota_identities WHERE client='antigravity' AND success_state='signed_out'`); err != nil {
			return false, false, next, keyID, err
		}
		if _, err := conn.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET failure='',failure_detail='',failure_observed_at=''
			WHERE client='antigravity' AND failure='signed_out'`); err != nil {
			return false, false, next, keyID, err
		}
	}
	evidence := boolToInt(identityChanged || correlation != "" && correlation == state.baseline.correlation && keyID == state.baseline.keyID)
	// A usage response names no account. Within one context generation the
	// account is the one the last status-line frame proved: a different account
	// starts a new generation and discards these windows. The windows therefore
	// keep that account, so that attribution and the plan do not vanish after
	// every read. Samples and Credits still need evidence of their own.
	kind := anonymousEvidence
	if evidence == 1 {
		kind = directEvidence
	} else if correlation == "" && invalidation == "" && state.carriesProvenAccount(keyID, input.state.signedOut()) {
		kind = inheritedEvidence
	}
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
	manual := result.trigger == TriggerManual
	if manual && result.sample != nil && invalidation == "" {
		sample = &antigravitySampleObservation{
			source: SourceAntigravityQuota, ticket: result.sample, from: result.startedAt, to: at, observedAt: at, pending: pending,
		}
		if evidence == 1 {
			sample.accountDigest, sample.keyID = correlation, keyID
		}
	}
	changed, windowPublished, err = writeAntigravityReading(ctx, conn, state, receipt, SourceAntigravityQuota, result.reading.Windows, ReasonNotReported, kind, sample)
	if err != nil {
		return false, false, next, keyID, err
	}
	if !manual {
		return changed || identityChanged, windowPublished, next, keyID, nil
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
