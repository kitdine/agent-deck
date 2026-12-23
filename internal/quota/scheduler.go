package quota

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Trigger selects the refresh policy. Antigravity uses the same eligibility
// checks for local projection, explicit manual queries, and planned usage.
type Trigger int

const (
	// TriggerBackground is a periodic snapshot refresh: quota is not probed
	// unless its own interval has elapsed since the last successful probe.
	TriggerBackground Trigger = iota
	// TriggerManual is an explicit user-initiated refresh.
	TriggerManual
	// TriggerLocalOnly consumes Claude's local config without running probes.
	TriggerLocalOnly
	// TriggerLegacyManual applies the original Codex and Claude manual policy.
	TriggerLegacyManual
)

func (t Trigger) legacyProbeTrigger() Trigger {
	if t == TriggerLegacyManual {
		return TriggerManual
	}
	return t
}

// Scheduler runs Codex and Claude's existing schedules and the guarded
// Antigravity refresh cycle. StatusLine capture is a separate producer.
//
// A Scheduler value carries no state of its own beyond configuration: every
// decision is read fresh from Store on each call, so it is safe to construct
// a new one per request (as desktop.Build does, since each `agentdeck
// desktop snapshot` invocation is a distinct process) rather than needing one
// long-lived instance.
type Scheduler struct {
	Store *Store
	// Interval is C9's configured background cadence (5m/15m/30m) and also
	// the starting step for geometric backoff.
	Interval time.Duration
	// MaxBackoff bounds how far backoff can grow. Zero means unbounded, which
	// no caller should actually configure; desktop.go always supplies one.
	MaxBackoff time.Duration
	// Now defaults to time.Now when nil; tests inject a controlled clock.
	Now func() time.Time
	// QuotaBootStamp pairs with Now at the point a Claude failure is observed.
	QuotaBootStamp func() *BootStamp
	// ClaudeHome is the caller's home for local identity. An empty value
	// disables the file source without consulting the process's home.
	ClaudeHome          string
	AntigravityHome     string
	NewAntigravityProbe func(home string) (AntigravityManualProbe, error)
	antigravityProfiles *antigravityProfileRegistry
	// SampleUsagePending rechecks the selected session at endpoint publication.
	SampleUsagePending SampleUsagePending
	// ProbeCodex and ProbeClaudeProse default to this package's own
	// ProbeCodex and ProbeClaudeProse. They exist as fields — rather than
	// requiring a caller to override this package's unexported
	// codexCommandArgs/claudeProseCommandArgs — so a caller outside this
	// package (internal/desktop's own tests, which drive Scheduler through
	// desktop.Service.RefreshQuota) can inject a fake without needing access
	// to those internal seams.
	ProbeCodex          func(ctx context.Context, observedAt time.Time, timeout time.Duration) (CodexResult, error)
	ProbeCodexCycle     func(ctx context.Context, observedAt time.Time, identityDue, usageDue bool) CodexCycleResult
	ProbeClaudeIdentity func(context.Context, string) IdentityObservation
	ProbeClaudeProse    func(ctx context.Context, observedAt time.Time, timeout time.Duration) (ClaudeProseResult, error)
	runClaudeUsage      func(context.Context, time.Duration) (string, error)
}

func (s Scheduler) probeCodex(ctx context.Context, observedAt time.Time) (CodexResult, error) {
	if s.ProbeCodex != nil {
		return s.ProbeCodex(ctx, observedAt, DefaultCodexTimeout)
	}
	return ProbeCodex(ctx, observedAt, DefaultCodexTimeout)
}

func (s Scheduler) probeClaudeProse(ctx context.Context, observedAt time.Time) (ClaudeProseResult, error) {
	if s.ProbeClaudeProse != nil {
		return s.ProbeClaudeProse(ctx, observedAt, DefaultClaudeProseTimeout)
	}
	return ProbeClaudeProse(ctx, observedAt, DefaultClaudeProseTimeout)
}

func (s Scheduler) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// quotaProbeInFlight is single-flight's guard, and it is deliberately only
// in-process best-effort, not the full "a refresh arriving while a probe is
// running joins the running probe" guarantee C9's prose describes
// (GS-R1-F3). A call that finds its client already in flight does not start
// a second subprocess, but it also does not wait for the in-flight one and
// does not join its result — it returns immediately, having read whatever
// was stored before either call started; its own caller sees that
// unrefreshed state rather than the fresher figure the in-flight call will
// produce moments later. A package-level Go value cannot protect distinct OS
// processes; the production `desktop quota-refresh` command closes that
// boundary with store.AcquireQuotaRefreshLock across the complete two-client
// cycle. This guard remains a defensive backstop for direct/future callers
// inside one process and is exercised by this package's tests. It is a
// package-level set rather than
// per-Scheduler state because Scheduler values are deliberately cheap and
// stateless (see the type doc) — two Scheduler values in the same process
// must still agree on what is in flight.
var quotaProbeInFlight sync.Map

var errProbeAuthentication = errors.New("quota probe requires login")

func probeAuthenticationFailed(err error) bool {
	return errors.Is(err, errProbeAuthentication)
}

// Run executes C9's schedule for one client. allowed is C1's already-computed
// gate result (see Allowed) — Run does not compute it itself, so its own
// tests never need to fake provider or usage services. With allowed false,
// Run does nothing at all: no store read beyond nothing, no subprocess, and
// no change to any stored state, matching C9's first table row exactly.
//
// Run is fail-open throughout: a Store error reading the current envelope,
// or from persisting a probe's result, is swallowed rather than returned,
// because a snapshot refresh must never fail on quota's account.
func (s Scheduler) Run(ctx context.Context, client Client, trigger Trigger, allowed bool) {
	if !allowed || trigger == TriggerLocalOnly || client == ClientAntigravity {
		return
	}
	trigger = trigger.legacyProbeTrigger()
	rec, hasRecord, err := s.Store.Envelope(ctx, client)
	if err != nil {
		return
	}
	now := s.now()
	if !s.due(trigger, rec, hasRecord, now) {
		return
	}
	if _, alreadyRunning := quotaProbeInFlight.LoadOrStore(client, struct{}{}); alreadyRunning {
		return
	}
	defer quotaProbeInFlight.Delete(client)

	switch client {
	case ClientCodex:
		s.runCodex(ctx, now, rec, hasRecord, trigger)
	case ClientClaude:
		s.runClaudeProse(ctx, now, rec, hasRecord, trigger)
	}
}

// due decides whether trigger may run right now, given the client's current
// envelope record. A manual trigger bypasses both the plain interval and
// backoff — architecture.md C9 names only the reading switch and the
// provider gate as still applying to a user-initiated refresh (GS-R1-F2: an
// earlier version also applied backoff to manual, an unrecorded narrowing of
// that contract that could lock a user-requested retry out for up to an
// hour after one transient failure; single-flight still applies regardless,
// via Run's own check). The plain interval otherwise applies only to a
// background trigger.
func (s Scheduler) due(trigger Trigger, rec EnvelopeRecord, hasRecord bool, now time.Time) bool {
	if trigger == TriggerManual {
		return true
	}
	if hasRecord && !rec.BackoffUntil.IsZero() && now.Before(rec.BackoffUntil) {
		return false
	}
	if !hasRecord || rec.ObservedAt.IsZero() {
		return true
	}
	return !now.Before(rec.ObservedAt.Add(s.Interval))
}

func (s Scheduler) runCodex(ctx context.Context, observedAt time.Time, rec EnvelopeRecord, hasRecord bool, trigger Trigger) {
	result, err := s.probeCodex(ctx, observedAt)
	if err != nil {
		s.recordFailure(ctx, ClientCodex, codexFailureReason(err), observedAt, rec, hasRecord, trigger, probeAuthenticationFailed(err))
		return
	}
	if s.staleAgainstCurrent(ctx, ClientCodex, observedAt) {
		return
	}
	// Codex PR #5 seventh review, P2: a Record failure for one window (for
	// example a corrupt stored observed_reset_at) was silently discarded,
	// and the cycle still pruned and wrote a successful envelope -- the
	// corrupt row is kept (its key is still in the probe's own keep-set)
	// but never refreshed, while PutEnvelope advances ObservedAt and clears
	// Failure/backoff, so every later snapshot keeps reading that client as
	// healthy. Abort the success path on the first persistence failure
	// instead.
	for _, obs := range result.Windows {
		if _, _, _, err := s.Store.Record(ctx, obs); err != nil {
			s.recordFailure(ctx, ClientCodex, ReasonProbeFailed, observedAt, rec, hasRecord, trigger, false)
			return
		}
	}
	// Codex PR #5 eighth review, P2: PruneWindows is a separate persistence
	// step from Record above and was not covered by that check -- if it
	// fails (for example another writer briefly held the database through
	// its busy timeout), a bucket the successful response actually omitted
	// stays visible under its stale values while PutEnvelope still records
	// the cycle as a clean success.
	if err := s.Store.PruneWindows(ctx, ClientCodex, result.AccountID, observedWindowKeys(result.Windows)); err != nil {
		s.recordFailure(ctx, ClientCodex, ReasonProbeFailed, observedAt, rec, hasRecord, trigger, false)
		return
	}
	// Codex PR #5 ninth review, P2: unlike Record/PruneWindows above, the
	// windows are already committed by the time this runs -- a failure here
	// cannot be treated as "nothing happened." Retain an explicit failure
	// state rather than silently leaving the prior envelope's Failure,
	// Source, and Plan in place beside the freshly written windows (which
	// could otherwise read, for example, as a stale parse_failed
	// suppressing the new valid figures).
	if err := s.Store.PutEnvelope(ctx, EnvelopeRecord{
		Client: ClientCodex, AccountID: result.AccountID, Applicable: true,
		Source: SourceCodex, ObservedAt: observedAt,
		Plan: result.Plan, PlanReason: result.PlanReason,
		ResetAllowance: result.ResetAllowance,
		Billing:        result.Billing,
	}); err != nil {
		s.recordFailure(ctx, ClientCodex, ReasonProbeFailed, observedAt, rec, hasRecord, trigger, false)
	}
}

// staleAgainstCurrent reports whether a newer probe cycle has already
// completed for client since this one started. quotaProbeInFlight's
// single-flight guard is process-local (Scheduler's own doc: a new instance
// per `agentdeck desktop ...` invocation, a distinct OS process each time),
// so two such processes can probe the same client concurrently. Without this
// check, an earlier-started slow probe finishing after a newer one would
// prune windows the newer response just added and move ObservedAt, plan,
// and account state backward -- Codex PR #5 third review, P1. A failed or
// empty Store read is treated as "not stale": Run already tolerates a Store
// failure by doing nothing (fail-open), and refusing to persist a
// successful probe over an unreadable or absent envelope would only
// compound that.
func (s Scheduler) staleAgainstCurrent(ctx context.Context, client Client, observedAt time.Time) bool {
	current, has, err := s.Store.Envelope(ctx, client)
	if err != nil || !has {
		return false
	}
	return current.ObservedAt.After(observedAt)
}

// observedWindowKeys extracts the window keys a successful probe actually
// returned, for PruneWindows to keep; everything else stored for that
// account is stale.
func observedWindowKeys(windows []Observation) []string {
	keys := make([]string, len(windows))
	for i, obs := range windows {
		keys[i] = obs.WindowKey
	}
	return keys
}

func (s Scheduler) runClaudeProse(ctx context.Context, observedAt time.Time, rec EnvelopeRecord, hasRecord bool, trigger Trigger) {
	result, err := s.probeClaudeProse(ctx, observedAt)
	if err != nil {
		s.recordFailure(ctx, ClientClaude, claudeFailureReason(err), observedAt, rec, hasRecord, trigger, probeAuthenticationFailed(err))
		return
	}
	if s.staleAgainstCurrent(ctx, ClientClaude, observedAt) {
		return
	}
	// See runCodex's matching comment: a discarded Record error here has the
	// same false-success effect.
	for _, obs := range result.Windows {
		if _, _, _, err := s.Store.Record(ctx, obs); err != nil {
			s.recordFailure(ctx, ClientClaude, ReasonProbeFailed, observedAt, rec, hasRecord, trigger, false)
			return
		}
	}
	// See runCodex's matching comment: PruneWindows is a separate
	// persistence step Record's own check does not cover.
	if err := s.Store.PruneWindows(ctx, ClientClaude, "", result.reportedWindowKeys()); err != nil {
		s.recordFailure(ctx, ClientClaude, ReasonProbeFailed, observedAt, rec, hasRecord, trigger, false)
		return
	}
	// Claude has neither Plan nor Billing nor ResetAllowance (C6: the reset
	// allowance is Codex-only) — the envelope carries only source and instant.
	// See runCodex's matching comment: this failing after windows are
	// already committed needs an explicit failure state, not silence.
	if err := s.Store.PutEnvelope(ctx, EnvelopeRecord{
		Client: ClientClaude, Applicable: true,
		Source: SourceClaudeProse, ObservedAt: observedAt,
	}); err != nil {
		s.recordFailure(ctx, ClientClaude, ReasonProbeFailed, observedAt, rec, hasRecord, trigger, false)
	}
}

// recordFailure persists a failed probe attempt. attemptedAt is the real
// instant of this attempt, background or manual alike, and is always written
// to FailureObservedAt (WC-R2-F1) so a manual failure has an attempt instant
// to show even though it leaves the background backoff chain alone. A manual
// failure records the failure itself (the Reason) but leaves that chain —
// both BackoffUntil and FailureAt — exactly as it already was, whether zero
// or already advanced by an earlier background failure: manual is neither
// consumer nor producer of that chain (GS-R2-F1, GS-R3-F1). Manual already
// bypasses backoff as a consumer (due, above); as a producer, both halves of
// the pair nextBackoff derives the prior step's length from
// (BackoffUntil.Sub(FailureAt)) must move together or not at all — moving
// FailureAt alone, as an earlier version of this fix did, shrinks or
// inverts that derived step and corrupts every later background failure's
// doubling. Only a background failure advances the chain.
func (s Scheduler) recordFailure(ctx context.Context, client Client, reason Reason, attemptedAt time.Time, rec EnvelopeRecord, hasRecord bool, trigger Trigger, authenticationFailed bool) {
	failureAt := attemptedAt
	backoffUntil := rec.BackoffUntil
	if trigger != TriggerManual {
		backoffUntil = attemptedAt.Add(s.nextBackoff(rec, hasRecord))
	} else {
		// GS-R3-F1: nextBackoff derives the prior step's length from
		// BackoffUntil and FailureAt together (BackoffUntil.Sub(FailureAt)).
		// A manual failure already leaves BackoffUntil untouched (above); it
		// must leave FailureAt untouched too, or that pairing is broken —
		// moving FailureAt forward while BackoffUntil stays put shrinks, and
		// can even invert, the derived step, corrupting every subsequent
		// background failure's doubling. Only Failure (the reason) and
		// FailureObservedAt (below) reflect this manual attempt; the pair
		// that anchors the background chain is exclusively a background
		// failure's to move.
		failureAt = rec.FailureAt
	}
	_ = s.Store.putEnvelopeFailure(ctx, client, reason, failureAt, backoffUntil, attemptedAt, authenticationFailed)
}

// nextBackoff computes C9's next backoff step: the interval on the first
// failure of a streak, doubling on each consecutive failure thereafter, and
// bounded by MaxBackoff. A streak is "consecutive" exactly when the prior
// write was itself a failure with a backoff already in effect — recorded as
// rec.FailureAt and rec.BackoffUntil both being non-zero; a success clears
// both together (see PutEnvelope), so their presence here means nothing
// succeeded in between. The prior step's own duration is derived from those
// two fields (BackoffUntil.Sub(FailureAt)) rather than from a separate
// consecutive-failure counter, which the schema does not carry.
func (s Scheduler) nextBackoff(rec EnvelopeRecord, hasRecord bool) time.Duration {
	base := s.Interval
	if !hasRecord || rec.FailureAt.IsZero() || rec.BackoffUntil.IsZero() {
		return base
	}
	prev := rec.BackoffUntil.Sub(rec.FailureAt)
	if prev <= 0 {
		return base
	}
	next := prev * 2
	if s.MaxBackoff > 0 && next > s.MaxBackoff {
		next = s.MaxBackoff
	}
	if next < base {
		next = base
	}
	return next
}

func codexFailureReason(err error) Reason {
	var codexErr *CodexFailureError
	if errors.As(err, &codexErr) {
		return codexErr.Kind.Reason()
	}
	return ReasonProbeFailed
}

func claudeFailureReason(err error) Reason {
	var claudeErr *ClaudeFailureError
	if errors.As(err, &claudeErr) {
		return claudeErr.Kind.Reason()
	}
	return ReasonProbeFailed
}
