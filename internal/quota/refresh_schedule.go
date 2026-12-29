package quota

import (
	"context"
	"errors"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

const (
	// RefreshTimeout is the total time budget for a quota refresh.
	RefreshTimeout = 50 * time.Second

	// Each scheduled write reserves one second for the transaction and one
	// for rollback and restoring the connection before it can be reused.
	refreshWriteAndCleanup = 2 * time.Second
	refreshGuardWait       = time.Second
	refreshReconcileBudget = refreshGuardWait + 100*time.Millisecond
	refreshProcessExit     = 500 * time.Millisecond
	claudeLocalReadBudget  = 500 * time.Millisecond
	refreshPreparation     = refreshWriteAndCleanup + refreshReconcileBudget
	claudeUsageBudget      = DefaultClaudeProseTimeout + refreshProcessExit + claudeLocalReadBudget + refreshWriteAndCleanup
	refreshProbes          = max(
		DefaultCodexTimeout+codexIdentityTimeout+refreshProcessExit+refreshWriteAndCleanup,
		claudeLocalReadBudget+DefaultClaudeAuthTimeout+refreshProcessExit+refreshGuardWait+2*refreshWriteAndCleanup+claudeUsageBudget,
	)

	// RefreshReportBudget reserves alert pruning, its connection cleanup, and output.
	RefreshReportBudget = refreshWriteAndCleanup + 500*time.Millisecond
)

// RefreshLockDeadline reserves time for preparation, probes and reporting.
// It returns zero if ctx has no deadline.
func RefreshLockDeadline(ctx context.Context) time.Time {
	deadline, ok := ctx.Deadline()
	if !ok {
		return time.Time{}
	}
	cutoff := deadline.Add(-refreshPreparation - refreshProbes - RefreshReportBudget)
	waitLimit := time.Now().Add(20 * time.Second)
	if waitLimit.Before(cutoff) {
		return waitLimit
	}
	return cutoff
}

// RefreshLockWait reports the time remaining before the lock cutoff.
func RefreshLockWait(ctx context.Context) time.Duration {
	cutoff := RefreshLockDeadline(ctx)
	if cutoff.IsZero() {
		return 0
	}
	return time.Until(cutoff)
}

func hasRefreshBudget(ctx context.Context, work time.Duration) bool {
	d, ok := ctx.Deadline()
	return ok && ctx.Err() == nil && time.Until(d) >= work+RefreshReportBudget
}

// RunRefresh retains the Claude-only guard interface for older callers.
func (s Scheduler) RunRefresh(ctx context.Context, root *RefreshCore, lock *store.Lock, trigger Trigger, gates map[Client]Reason) (RefreshCycle, *QuotaDeliveryGuard, error) {
	if trigger == TriggerManual {
		trigger = TriggerLegacyManual
	}
	cycle, guards, _, err := s.RunRefreshWithGuards(ctx, root, lock, trigger, gates)
	return cycle, guards[ClientClaude], err
}

type RefreshDeliveryGuards map[Client]*QuotaDeliveryGuard

type RefreshOutcome struct {
	GateReasons               map[Client]Reason
	antigravityQuotaCommitted bool
}

func (o RefreshOutcome) AllowsAlerts(client Client) bool {
	reason, present := o.GateReasons[client]
	// A Credits failure can accompany a committed primary quota result.
	return present && (reason == "" || client == ClientAntigravity && o.antigravityQuotaCommitted)
}

// RunRefreshWithGuards owns the scheduled branches until they settle. The
// caller retains the same refresh lock and open core through alert evaluation.
func (s Scheduler) RunRefreshWithGuards(ctx context.Context, root *RefreshCore, lock *store.Lock, trigger Trigger, gates map[Client]Reason) (RefreshCycle, RefreshDeliveryGuards, RefreshOutcome, error) {
	outcome := RefreshOutcome{GateReasons: gates}
	allowed := func(c Client) bool {
		r, ok := gates[c]
		return ok && r == "" && (trigger != TriggerLocalOnly || c == ClientClaude)
	}
	runCodex, runClaude := allowed(ClientCodex), allowed(ClientClaude)
	_, runAntigravity := gates[ClientAntigravity]
	if !runClaude && !runCodex && !runAntigravity {
		return RefreshCycle{}, nil, outcome, nil
	}
	if root == nil || root.store != s.Store || !hasRefreshBudget(ctx, refreshPreparation+refreshProbes) {
		return RefreshCycle{}, nil, outcome, store.ErrStateBusy
	}
	// The root name may have changed between opening the core and acquiring
	// the lock. Bind their directories before BeginRefreshCycle checks the entry.
	if !lock.AcquiredIn(root.dir) {
		return RefreshCycle{}, nil, outcome, store.ErrLockLost
	}
	cycle, err := s.Store.BeginRefreshCycle(ctx, lock, s.now())
	if err != nil {
		return RefreshCycle{}, nil, outcome, err
	}
	var antigravityGuard *QuotaDeliveryGuard
	var antigravityReason Reason
	var antigravityErr error
	antigravityDone := make(chan struct{})
	go func() {
		defer close(antigravityDone)
		if runAntigravity {
			antigravityGuard, antigravityReason, outcome.antigravityQuotaCommitted, antigravityErr = s.runScheduledAntigravity(ctx, cycle, root, trigger)
		}
	}()
	previousManualPolicy := trigger.legacyProbeTrigger()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if runCodex {
			s.runScheduledCodex(ctx, cycle, previousManualPolicy)
		}
	}()
	var claudeGuard *QuotaDeliveryGuard
	var guardErr error
	if runClaude {
		if hasRefreshBudget(ctx, refreshReconcileBudget+refreshProbes) {
			var e error
			claudeGuard, e = s.reconcileDelivery(ctx, cycle, root, ClientClaude, trigger)
			if errors.Is(e, ErrQuotaDeliveryUnavailable) || errors.Is(e, ErrQuotaDeliveryBusy) {
				guardErr = e
			}
		} else {
			guardErr = ErrQuotaDeliveryBusy
		}
	}
	if claudeGuard != nil {
		if _, busy := quotaProbeInFlight.LoadOrStore(ClientClaude, struct{}{}); !busy {
			defer quotaProbeInFlight.Delete(ClientClaude)
			var available bool
			available, guardErr = s.runGuardedClaude(ctx, cycle, claudeGuard, previousManualPolicy)
			if !available {
				claudeGuard = nil
			}
		} else {
			claudeGuard = nil
		}
	}
	<-done
	<-antigravityDone
	if runAntigravity {
		gates[ClientAntigravity] = antigravityReason
	}
	return cycle, RefreshDeliveryGuards{ClientClaude: claudeGuard, ClientAntigravity: antigravityGuard}, outcome, errors.Join(guardErr, antigravityErr)
}

// reconcileDelivery reconciles client's delivery guard. A guard whose files no
// longer match stays refused on every scheduled refresh; a refresh the person
// asked for removes those files once and sets the guard up again, since
// nothing else can. The caller holds the quota refresh lock.
func (s Scheduler) reconcileDelivery(ctx context.Context, cycle RefreshCycle, root *RefreshCore, client Client, trigger Trigger) (*QuotaDeliveryGuard, error) {
	guard, err := s.Store.reconcileClientQuotaDelivery(ctx, cycle, root, client)
	if trigger != TriggerManual || root == nil || !errors.Is(err, ErrQuotaDeliveryUnavailable) {
		return guard, err
	}
	// The files are removed only from the state root this cycle opened, and
	// only while the cycle still holds the refresh lock.
	if root.checkCore() != nil || s.Store.checkCycle(cycle) != nil {
		return guard, err
	}
	if present, usable := DeliveryGuardUsable(root.root, client); !present || usable || resetDeliveryGuard(int(root.dir.Fd()), client) != nil {
		return guard, err
	}
	return s.Store.reconcileClientQuotaDelivery(ctx, cycle, root, client)
}

func (s Scheduler) runScheduledAntigravity(ctx context.Context, cycle RefreshCycle, root *RefreshCore, trigger Trigger) (*QuotaDeliveryGuard, Reason, bool, error) {
	if !hasRefreshBudget(ctx, refreshReconcileBudget+refreshGuardWait+refreshWriteAndCleanup) {
		return nil, ReasonProbeFailed, false, ErrQuotaDeliveryBusy
	}
	guard, err := s.reconcileDelivery(ctx, cycle, root, ClientAntigravity, trigger)
	if err != nil {
		return nil, ReasonProbeFailed, false, errors.Join(ErrQuotaDeliveryUnavailable, err)
	}
	reason, err := s.revalidateAntigravityLocal(ctx, guard)
	if err != nil {
		return nil, ReasonProbeFailed, false, errors.Join(ErrQuotaDeliveryUnavailable, err)
	}
	manual := trigger == TriggerManual
	periodic := trigger == TriggerBackground
	if !(manual && (reason == "" || reason == ReasonSignedOut) || periodic && reason == "") {
		return guard, reason, false, nil
	}
	if _, busy := quotaProbeInFlight.LoadOrStore(ClientAntigravity, struct{}{}); busy {
		if periodic {
			return guard, reason, false, nil
		}
		return nil, ReasonProbeFailed, false, ErrQuotaDeliveryBusy
	}
	defer quotaProbeInFlight.Delete(ClientAntigravity)
	reason, quotaCommitted, err := s.runAntigravityProbe(ctx, guard, trigger)
	if errors.Is(err, errAntigravityRefreshInputsChanged) ||
		reason == ReasonNonSubscription || reason == ReasonRouteConflict || reason == ReasonRouteUnknown {
		// Publish a verified route or identity transition independently of the
		// stale response, using the remaining write and report budget.
		err = nil
		quotaCommitted = false
		if hasRefreshBudget(ctx, refreshGuardWait+refreshWriteAndCleanup) {
			var local Reason
			local, err = s.revalidateAntigravityLocal(ctx, guard)
			if local != "" {
				reason = local
			}
		}
	}
	if err != nil {
		return nil, ReasonProbeFailed, false, errors.Join(ErrQuotaDeliveryUnavailable, err)
	}
	return guard, reason, quotaCommitted, nil
}

// Codex's two sides share a transport, never a cadence. Read their inputs
// together, then commit the adapter result (including its private proof)
// once, even when only one side succeeded.
func (s Scheduler) runScheduledCodex(ctx context.Context, c RefreshCycle, trigger Trigger) {
	if _, busy := quotaProbeInFlight.LoadOrStore(ClientCodex, struct{}{}); busy {
		return
	}
	defer quotaProbeInFlight.Delete(ClientCodex)
	state, err := s.scheduleState(ctx, ClientCodex)
	if err != nil {
		return
	}
	i := state.identity
	idDue := !c.at.Before(i.BackoffUntil) && (trigger == TriggerManual || i.AttemptedAt.IsZero() || !c.at.Before(i.AttemptedAt.Add(s.Interval)))
	usageDue := s.due(trigger, state.usage.Envelope, state.hasUsage, c.at)
	// A legacy injected probe simulates usage only; it cannot report an
	// identity attempt and must never fall through to an installed binary.
	if s.ProbeCodexCycle == nil && s.ProbeCodex != nil {
		idDue = false
	}
	if !idDue && !usageDue {
		return
	}
	work := DefaultCodexTimeout + refreshProcessExit + refreshWriteAndCleanup
	if idDue && usageDue {
		work += codexIdentityTimeout
	}
	if !hasRefreshBudget(ctx, work) {
		return
	}
	var result CodexCycleResult
	if s.ProbeCodexCycle != nil {
		result = s.ProbeCodexCycle(ctx, c.at, idDue, usageDue)
	} else if s.ProbeCodex == nil {
		result = ProbeCodexCycle(ctx, c.at, idDue, usageDue)
	} else {
		usage, e := s.probeCodex(ctx, c.at)
		if e != nil {
			result.Failure = &UsageFailure{Reason: codexFailureReason(e), authenticationFailed: probeAuthenticationFailed(e)}
		} else {
			result.Usage = &usage
		}
	}
	if !hasRefreshBudget(ctx, refreshWriteAndCleanup) {
		return
	}
	at := s.now()
	var base, until time.Time
	if result.Identity != nil && result.Identity.Failure != "" {
		base = at
		until = base.Add(s.nextBackoff(EnvelopeRecord{FailureAt: i.BackoffBaseAt, BackoffUntil: i.BackoffUntil}, true))
	}
	if result.Failure != nil {
		f := result.Failure
		f.Trigger, f.FailureObservedAt = trigger, at
		if trigger == TriggerBackground {
			f.FailureAt = at
			f.BackoffUntil = at.Add(s.nextBackoff(state.usage.Envelope, state.hasUsage))
		}
	}
	_, _ = s.Store.CommitCodexCycle(ctx, c, result, base, until)
}

type clientScheduleState struct {
	identity IdentityRecord
	usage    UsageRecord
	hasUsage bool
	windows  claudeWindowFacts
}

func (s Scheduler) scheduleState(ctx context.Context, client Client) (clientScheduleState, error) {
	return readQuota(s.Store.db, ctx, func(r *SnapshotReader) (v clientScheduleState, err error) {
		v.identity, _, err = r.Identity(ctx, client)
		if err == nil {
			v.usage, v.hasUsage, err = r.Usage(ctx, client)
		}
		if err == nil && client == ClientClaude {
			v.windows, err = readClaudeWindowFacts(ctx, r.tx)
		}
		return
	})
}

func (s Scheduler) observeClaudeFailure() ObservationClock {
	if s.QuotaBootStamp != nil {
		stamp := s.QuotaBootStamp()
		clock := ObservationClock{Wall: s.now()}
		if stamp != nil {
			clock.Stamp = *stamp
		}
		return clock
	}
	entry := BeginStatusLineCapture()
	clock := ObservationClock{Wall: entry.ObservedAt}
	if s.Now != nil {
		clock.Wall = s.Now()
	}
	if stamp := entry.BootStamp(); stamp != nil {
		clock.Stamp = *stamp
	}
	return clock
}

func (s Scheduler) runGuardedClaude(ctx context.Context, c RefreshCycle, g *QuotaDeliveryGuard, trigger Trigger) (bool, error) {
	state, err := s.scheduleState(ctx, ClientClaude)
	if err != nil {
		return false, nil
	}
	now := c.at
	i, u := state.identity, state.usage
	// Recover a committed tx1 followed by interruption before tx2, or a
	// confirmed gate from a previous boot, even when neither probe is due.
	gatePublished := false
	if u.Claude.Generation == u.Claude.ConfirmedGeneration && (u.Claude.Gate == CaptureBlocked || u.Claude.Gate == CaptureOpen) {
		if stamp, ok := refreshBootStamp(); ok && (u.Claude.Gate == CaptureBlocked || u.Claude.OpenedAt.Boot != stamp.Boot) {
			if !hasRefreshBudget(ctx, refreshWriteAndCleanup) {
				return false, nil
			}
			out, err := s.Store.PublishClaudeCaptureGate(ctx, c, u.Claude.Generation, stamp)
			if err != nil || out != WriteCommitted {
				return false, nil
			}
			gatePublished = true
		}
	}
	var obs IdentityObservation
	config, configErr := readClaudeLocalConfig(s.ClaudeHome)
	if configErr == nil {
		obs = config.identity(g.root, s.now())
	}
	local := obs.State == IdentityIdentified
	idAllowed := !now.Before(i.BackoffUntil)
	// A local attempt did not spend the auth-status interval. Once it needs
	// fallback, the subprocess resumes its usual cadence and failure backoff.
	lastAttemptLocal := i.Source == PlanSourceClaudeLocalConfig && i.AttemptSeq == i.SuccessSeq
	fallbackDue := trigger != TriggerLocalOnly && !local && idAllowed && (lastAttemptLocal || trigger == TriggerManual ||
		i.AttemptedAt.IsZero() || !now.Before(i.AttemptedAt.Add(s.Interval)))
	// A10 preserves the envelope-based schedule only for degraded reads.
	usageDue := trigger != TriggerLocalOnly && !local && s.due(trigger, u.Envelope, state.hasUsage, now)
	if !usageDue && !fallbackDue && !local {
		return true, nil
	}
	blocked := u.Claude.Gate == CaptureBlocked && u.Claude.Generation != u.Claude.ConfirmedGeneration
	fallbackDue = fallbackDue || (trigger != TriggerLocalOnly && !local && blocked && idAllowed)
	// One executable resolution supplies both subprocesses, cwd and env.
	// Injected probes are also paired; never fall through to a real binary
	// when a caller has installed an isolated usage fixture.
	var probe *ClaudeProbe
	useRealProbe := s.ProbeClaudeProse == nil && s.ProbeClaudeIdentity == nil && s.runClaudeUsage == nil
	if fallbackDue {
		if !hasRefreshBudget(ctx, DefaultClaudeAuthTimeout+refreshProcessExit+refreshGuardWait+refreshWriteAndCleanup) {
			return false, nil
		}
		obs = IdentityObservation{Failure: IdentityProbeFailed}
		switch {
		case s.ProbeClaudeIdentity != nil:
			obs = s.ProbeClaudeIdentity(ctx, g.root)
		case useRealProbe:
			probe, _ = NewClaudeProbe()
			if probe != nil {
				obs = probe.ProbeIdentity(ctx, g.root)
			}
		}
	}
	var identity ClaudeIdentityResult
	if local || fallbackDue {
		if !hasRefreshBudget(ctx, refreshGuardWait+refreshWriteAndCleanup) {
			return false, nil
		}
		var base, until time.Time
		if obs.Failure != "" {
			base = s.now()
			until = base.Add(s.nextBackoff(EnvelopeRecord{FailureAt: i.BackoffBaseAt, BackoffUntil: i.BackoffUntil}, true))
		}
		var deliveryFailed bool
		identity, err, deliveryFailed = g.applyClaudeIdentity(ctx, obs, base, until)
		if deliveryFailed {
			return false, err
		}
		if err != nil || identity.Outcome != WriteCommitted {
			return false, nil
		}
	}
	current, err := s.Store.CommittedClaudeContext(ctx, c)
	if err != nil {
		return false, nil
	}
	var windows claudeLocalWindows
	if local {
		windows = config.localWindows(obs.claude)
		cadence := u.claudeSchedule
		crossedReset := state.windows.crossedReset(cadence.AttemptedAt, now)
		if len(windows.windows) > 0 {
			if !hasRefreshBudget(ctx, refreshWriteAndCleanup) {
				return false, nil
			}
			out, err := s.Store.commitClaudeLocal(ctx, c, current.Generation, &windows, ClaudeLocalPassive, identity, ClaudeUsageSchedule{crossedReset: crossedReset})
			if err != nil || out != WriteCommitted {
				return false, nil
			}
			if !gatePublished && current.Gate == CaptureBlocked {
				current, err = s.Store.CommittedClaudeContext(ctx, c)
				if err != nil {
					return false, nil
				}
				if stamp, ok := refreshBootStamp(); ok && current.Generation == current.ConfirmedGeneration {
					if !hasRefreshBudget(ctx, refreshWriteAndCleanup) {
						return false, nil
					}
					out, err := s.Store.PublishClaudeCaptureGate(ctx, c, current.Generation, stamp)
					if err != nil || out != WriteCommitted {
						return false, nil
					}
					gatePublished = true
					current.Gate = CaptureOpen
					current.OpenedAt = stamp
				}
			}
		} else if crossedReset && identity.Invalidation == "" && (cadence.UnchangedRuns != 0 || cadence.IntervalSeconds != 0) {
			// Retained windows (e.g. StatusLine) can reset even if the cache
			// has no usable windows to carry the cadence update.
			if !hasRefreshBudget(ctx, refreshWriteAndCleanup) {
				return false, nil
			}
			if out, err := s.Store.resetClaudeScheduleForCycle(ctx, c, current.Generation); err != nil || out != WriteCommitted {
				return false, nil
			}
		}
	}
	if trigger == TriggerLocalOnly {
		return true, nil
	}
	latest, err := s.scheduleState(ctx, ClientClaude)
	if err != nil {
		return false, nil
	}
	if local {
		// Confirmation here means this cycle wrote comparable subscription
		// identity. Usage may still be needed to reopen a blocked capture gate.
		usageDue = s.claudeUsageDue(trigger, identity.proof != nil, latest.usage, windows, latest.windows, now)
	} else if identity.Invalidation != "" {
		usageDue = true
	} else if blocked && identity.proof != nil && (trigger == TriggerManual || !now.Before(u.Envelope.BackoffUntil)) {
		usageDue = true
	}
	if !usageDue {
		return true, nil
	}
	// Recovery used this cycle's single gate write. A successful observation
	// of a changed subscription would require another after usage commits.
	// Leave the invalidated generation due for the next refresh.
	if gatePublished && current.Gate == CaptureBlocked && identity.proof != nil {
		return false, nil
	}
	canPublishGate := !gatePublished && current.Gate != CaptureOpenInitial &&
		(identity.proof != nil || current.ConfirmedGeneration == current.Generation)
	usageBudget := claudeUsageBudget
	if canPublishGate {
		usageBudget += refreshWriteAndCleanup
	}
	if !hasRefreshBudget(ctx, usageBudget) {
		return false, nil
	}
	if useRealProbe && !fallbackDue {
		probe, _ = NewClaudeProbe()
	}
	var usage ClaudeProseResult
	var output string
	attemptedAt := s.now()
	switch {
	case s.runClaudeUsage != nil:
		output, err = s.runClaudeUsage(ctx, DefaultClaudeProseTimeout)
	case s.ProbeClaudeProse != nil:
		usage, err = s.probeClaudeProse(ctx, now)
	case probe != nil:
		output, err = probe.runUsage(ctx, DefaultClaudeProseTimeout)
	default:
		err = &ClaudeFailureError{Kind: ClaudeFailureSpawn}
	}
	// Pair the failure clocks before a local reread, schedule update or
	// blocked writer can let a later StatusLine result enter the baseline.
	var failureClock ObservationClock
	if err != nil || s.ProbeClaudeProse != nil && len(usage.Windows) == 0 {
		failureClock = s.observeClaudeFailure()
	}
	after, readErr := rereadClaudeLocalConfig(s.ClaudeHome)
	var updated claudeLocalWindows
	var parseFailure *ClaudeFailureError
	ranUsage := err == nil || (errors.As(err, &parseFailure) && parseFailure.Kind == ClaudeFailureParse)
	if ranUsage && readErr == nil && after.usage != nil {
		fetchedAt := time.UnixMilli(after.usage.FetchedAtMS)
		advanced := !fetchedAt.Before(attemptedAt)
		if len(windows.windows) > 0 {
			advanced = fetchedAt.After(windows.windows[0].ObservedAt)
		}
		if advanced {
			// A file without an account comparison cannot supersede valid
			// prose. Keep the ordinary parse and success/backoff path.
			if comparison := after.identity(g.root, s.now()).claude; comparison != nil {
				updated = after.localWindows(comparison)
			}
		}
	}
	if ranUsage && len(updated.windows) == 0 && s.ProbeClaudeProse == nil {
		usage, err = parseClaudeUsage(output, now)
		if failureClock.Wall.IsZero() && (err != nil || len(usage.Windows) == 0) {
			failureClock = s.observeClaudeFailure()
		}
	}
	if !hasRefreshBudget(ctx, refreshWriteAndCleanup) {
		return false, nil
	}
	prior := latest.usage.claudeSchedule
	crossedReset := latest.windows.crossedReset(prior.AttemptedAt, s.now())
	success := len(updated.windows) != 0 || (err == nil && len(usage.Windows) != 0)
	schedule := &claudeScheduleUpdate{
		atAttempt: latest.windows,
		prior:     prior,
		next: func(changed bool) ClaudeUsageSchedule {
			return prior.next(s.Interval, attemptedAt, crossedReset || changed, success)
		},
	}
	if !success {
		at := failureClock.Wall
		f := UsageFailure{
			Trigger: trigger, Reason: claudeFailureReason(err), FailureObservedAt: at, FailureStamp: failureClock.Stamp,
			authenticationFailed: probeAuthenticationFailed(err),
			claudeSchedule:       schedule,
		}
		var parse *ProseParseError
		if errors.As(err, &parse) {
			f.Detail = parse.Detail
		}
		if trigger == TriggerBackground {
			f.FailureAt = at
			f.BackoffUntil = at.Add(s.nextBackoff(latest.usage.Envelope, latest.hasUsage))
		}
		out, err := s.Store.CommitClaudeUsageFailure(ctx, c, current.Generation, f)
		return err == nil && out == WriteCommitted, nil
	}
	var out WriteOutcome
	if len(updated.windows) != 0 {
		out, err = s.Store.CommitClaudeLocal(ctx, c, current.Generation, updated, ClaudeLocalUsageSuccess, identity, ClaudeUsageSchedule{update: schedule})
	} else {
		out, err = s.Store.commitClaudeUsage(ctx, c, current.Generation, usage, identity, schedule)
	}
	if err != nil || out != WriteCommitted {
		return false, nil
	}
	if canPublishGate && hasRefreshBudget(ctx, refreshWriteAndCleanup) {
		if stamp, ok := refreshBootStamp(); ok && (current.Gate == CaptureBlocked || stamp.Boot != current.OpenedAt.Boot) {
			_, err = s.Store.PublishClaudeCaptureGate(ctx, c, current.Generation, stamp)
			if err != nil {
				return false, nil
			}
		}
	}
	return true, nil
}
