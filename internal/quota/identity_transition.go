package quota

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

type identityBaseline struct {
	kind, correlation, keyID string
}

func nextClaudeBaseline(prev identityBaseline, obs IdentityObservation) (identityBaseline, ContextInvalidation) {
	switch obs.State {
	case IdentityIdentified:
		next := identityBaseline{
			kind:        "subscription",
			correlation: hex.EncodeToString(obs.claude.correlation[:]),
			keyID:       hex.EncodeToString(obs.claude.keyID[:]),
		}
		if prev.kind == "" || prev == next {
			return next, ""
		}
		if prev.kind == "subscription" && prev.keyID != next.keyID {
			return next, InvalidatedIdentityKeyReset
		}
		return next, InvalidatedContextChanged
	case IdentitySignedOut, IdentityNonSubscription:
		next := identityBaseline{kind: string(obs.State)}
		if next == prev {
			return next, ""
		}
		return next, ContextInvalidation(obs.State)
	default:
		return prev, ""
	}
}

func validateIdentity(client Client, obs IdentityObservation) error {
	switch obs.State {
	case IdentityIdentified:
		if obs.Failure == "" && obs.Display.EmailMasked != "" && ((client == ClientClaude) == (obs.claude != nil)) {
			return nil
		}
	case IdentitySignedOut, IdentityNonSubscription:
		if obs.Failure == "" && obs.claude == nil && obs.Display == (IdentityDisplay{}) {
			return nil
		}
	case "":
		if obs.claude == nil && obs.Display == (IdentityDisplay{}) {
			switch obs.Failure {
			case IdentityProbeFailed, IdentityParseFailed, IdentityIncomparable:
				return nil
			}
		}
	}
	return errors.New("invalid quota identity observation")
}

func (s *Store) CommittedClaudeContext(ctx context.Context, cycle RefreshCycle) (ClaudeContext, error) {
	if err := s.checkCycle(cycle); err != nil {
		return ClaudeContext{}, err
	}
	state, _, err := readClaudeContext(ctx, s.db)
	return state, err
}

func readClaudeContext(ctx context.Context, q quotaSQL) (state ClaudeContext, seq CycleSeq, err error) {
	return readClientQuotaContext(ctx, q, ClientClaude)
}

func readClientQuotaContext(ctx context.Context, q quotaSQL, client Client) (state ClaudeContext, seq CycleSeq, err error) {
	var at string
	err = q.QueryRowContext(ctx, `SELECT context_generation,confirmed_generation,capture_gate,capture_open_boot,
		capture_open_mono,invalidated_at,invalidated_reason,cycle_seq FROM quota_envelopes_v2 WHERE client=?`, client).
		Scan(&state.Generation, &state.ConfirmedGeneration, &state.Gate, &state.OpenedAt.Boot,
			&state.OpenedAt.Mono, &at, &state.Invalidation, &seq)
	if errors.Is(err, sql.ErrNoRows) {
		if client == ClientAntigravity {
			return ClaudeContext{Gate: CaptureBlocked, ConfirmedGeneration: -1}, 0, nil
		}
		return ClaudeContext{Gate: CaptureOpenInitial, ConfirmedGeneration: -1}, 0, nil
	}
	if err == nil && at != "" {
		state.InvalidatedAt, err = time.Parse(timeLayout, at)
	}
	return state, seq, err
}

func (s *Store) ApplyClaudeIdentity(ctx context.Context, cycle RefreshCycle, obs IdentityObservation, backoffBaseAt, backoffUntil time.Time, beforeCommit BeforeClaudeInvalidationCommit) (ClaudeIdentityResult, error) {
	if beforeCommit == nil {
		return ClaudeIdentityResult{}, errors.New("Claude identity requires a delivery guard")
	}
	if err := validateIdentity(ClientClaude, obs); err != nil {
		return ClaudeIdentityResult{}, err
	}
	var result ClaudeIdentityResult
	outcome, err := s.cycleWrite(ctx, cycle, func(ctx context.Context, conn *sql.Conn) (bool, error) {
		var priorSeq CycleSeq
		var prior identityBaseline
		err := conn.QueryRowContext(ctx, `SELECT attempt_cycle_seq,baseline_kind,baseline_correlation,baseline_key_id
			FROM quota_identities WHERE client='claude'`).Scan(&priorSeq, &prior.kind, &prior.correlation, &prior.keyID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
		if cycle.seq <= priorSeq {
			return false, nil
		}
		state, _, err := readClaudeContext(ctx, conn)
		if err != nil {
			return false, err
		}
		next, reason := nextClaudeBaseline(prior, obs)
		if reason != "" {
			if err := transitionClaudeDisplay(ctx, conn, state.Generation, prior, next, reason); err != nil {
				return false, err
			}
		}
		if err := writeIdentity(ctx, conn, ClientClaude, cycle, obs, backoffBaseAt, backoffUntil); err != nil {
			return false, err
		}
		result.Generation = state.Generation
		if obs.Failure != "" {
			return true, nil
		}
		if reason != "" && reason != InvalidatedNonSubscription {
			if err := rejectClaudeCaches(ctx, conn, state.Generation, prior); err != nil {
				return false, err
			}
		}
		if _, err := conn.ExecContext(ctx, `UPDATE quota_identities SET baseline_kind=?,baseline_correlation=?,
			baseline_key_id=?,baseline_observed_at=? WHERE client='claude'`, next.kind, next.correlation, next.keyID, timeValue(identityObservedAt(cycle, obs))); err != nil {
			return false, err
		}
		if reason != "" {
			result.Generation++
			result.Invalidation = reason
			if err := invalidateClaude(ctx, conn, result.Generation, cycle.at, reason); err != nil {
				return false, err
			}
			if err := beforeCommit(ctx, result.Generation); err != nil {
				return false, err
			}
		}
		if prior.kind == "" && next.keyID != "" {
			// The first baseline has no earlier key to report a reset against.
			if err := invalidateClaudeSamplesForKey(ctx, conn, next.keyID); err != nil {
				return false, err
			}
		}
		if obs.claude != nil {
			result.proof = &claudeReconfirmProof{owner: s, seq: cycle.seq, correlation: obs.claude.correlation}
		}
		return true, nil
	})
	if outcome != WriteCommitted {
		return ClaudeIdentityResult{Outcome: outcome}, err
	}
	result.Outcome = outcome
	return result, err
}

func identityObservedAt(cycle RefreshCycle, obs IdentityObservation) time.Time {
	if !obs.observedAt.IsZero() {
		return obs.observedAt
	}
	return cycle.at
}

func writeIdentity(ctx context.Context, q quotaSQL, client Client, cycle RefreshCycle, obs IdentityObservation, base, until time.Time) error {
	at := timeValue(identityObservedAt(cycle, obs))
	source := obs.source
	if source == "" {
		source = PlanSourceClaudeAuthStatus
		if client == ClientCodex {
			source = PlanSourceCodexAccountRead
		}
	}
	if obs.Failure != "" {
		_, err := q.ExecContext(ctx, `INSERT INTO quota_identities(client,attempt_cycle_seq,attempted_at,attempt_failure,
			failure_cycle_seq,backoff_base_at,backoff_until,identity_source) VALUES(?,?,?,?,?,?,?,?)
			ON CONFLICT(client) DO UPDATE SET attempt_cycle_seq=excluded.attempt_cycle_seq,attempted_at=excluded.attempted_at,
			attempt_failure=excluded.attempt_failure,failure_cycle_seq=excluded.failure_cycle_seq,
			backoff_base_at=excluded.backoff_base_at,backoff_until=excluded.backoff_until,
			identity_source=CASE WHEN success_cycle_seq=0 THEN excluded.identity_source ELSE identity_source END`,
			client, cycle.seq, at, obs.Failure, cycle.seq, timeValue(base), timeValue(until), source)
		return err
	}
	plans, err := encodePlanSources(source, obs.Display.Plan)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, `INSERT INTO quota_identities(client,attempt_cycle_seq,attempted_at,
		success_cycle_seq,success_state,success_observed_at,account_kind,email_masked,org_kind,org_name,plan_sources_json,identity_source)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(client) DO UPDATE SET attempt_cycle_seq=excluded.attempt_cycle_seq,attempted_at=excluded.attempted_at,
		attempt_failure='',failure_cycle_seq=0,backoff_base_at='',backoff_until='',success_cycle_seq=excluded.success_cycle_seq,
		success_state=excluded.success_state,success_observed_at=excluded.success_observed_at,account_kind=excluded.account_kind,
		email_masked=excluded.email_masked,org_kind=excluded.org_kind,org_name=excluded.org_name,plan_sources_json=excluded.plan_sources_json,
		identity_source=excluded.identity_source,association='',association_cycle_seq=0`,
		client, cycle.seq, at, cycle.seq, obs.State, at, obs.accountKind, obs.Display.EmailMasked,
		obs.Display.OrganizationKind, obs.Display.OrganizationName, plans, source)
	return err
}

func invalidateClaude(ctx context.Context, q quotaSQL, gen Generation, at time.Time, reason ContextInvalidation) error {
	if err := invalidateSamplesIfInstalled(ctx, q, ClientClaude); err != nil {
		return err
	}
	for _, statement := range []string{
		"DELETE FROM quota_windows_v2 WHERE client='claude'",
		"DELETE FROM quota_alert_notices_v2 WHERE client='claude'",
	} {
		if _, err := q.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	_, err := q.ExecContext(ctx, `INSERT INTO quota_envelopes_v2(client,context_generation,invalidated_at,invalidated_reason,capture_gate)
		VALUES('claude',?,?,?,'blocked') ON CONFLICT(client) DO UPDATE SET
		context_generation=excluded.context_generation,invalidated_at=excluded.invalidated_at,invalidated_reason=excluded.invalidated_reason,
		capture_gate='blocked',confirmed_generation=-1,capture_open_boot='',capture_open_mono=0,
		source='',observed_at='',cycle_seq=0,failure='',failure_at='',backoff_until='',failure_observed_at='',failure_detail='',
		usage_attempted_at='',usage_unchanged_runs=0,usage_interval_seconds=0`,
		gen, timeValue(at), reason)
	return err
}

// Route changes never put old readings back into the alert or sample tables.
// Carry their private binding across the two generation changes instead.
func transitionClaudeDisplay(ctx context.Context, q quotaSQL, g Generation, prior, next identityBaseline, reason ContextInvalidation) error {
	v, err := readQuotaSchemaVersion(ctx, q)
	if err != nil || v < store.QuotaRetentionSchemaVersion {
		return err
	}
	saved, err := loadSuspendedDisplay(ctx, q, ClientClaude, g)
	if err != nil {
		return err
	}
	if reason == InvalidatedNonSubscription {
		if err = suspendDisplay(ctx, q, ClientClaude, g, g+1, prior); err != nil {
			return err
		}
		if len(saved.windows) == 0 {
			return nil
		}
		// A second pause can happen before all the old windows were replaced.
		current, err := loadSuspendedDisplay(ctx, q, ClientClaude, g+1)
		if err != nil {
			return err
		}
		saved.windows = append(saved.windows, current.windows...)
	}
	if len(saved.windows) == 0 {
		return nil
	}
	matches := next.kind == "subscription" &&
		(saved.baseline.keyID == "" || saved.baseline.keyID == next.keyID) &&
		(saved.baseline.correlation == "" || saved.baseline.correlation == next.correlation)
	if reason == InvalidatedNonSubscription || matches {
		data, err := json.Marshal(saved.windows)
		if err != nil {
			return err
		}
		_, err = q.ExecContext(ctx, `UPDATE quota_display_state SET successor_generation=?,suspended_windows=? WHERE client='claude' AND epoch=(SELECT epoch FROM derived_snapshot_generation WHERE singleton=1)`, g+1, string(data))
		return err
	}
	// The paused account was invalidated while its ordinary rows were absent.
	for _, sw := range saved.windows {
		if sw.Window.Source != SourceClaudeLocalCache || saved.baseline.correlation == "" {
			continue
		}
		ref := saved.baseline.keyID + ":" + saved.baseline.correlation
		if _, err := q.ExecContext(ctx, `UPDATE quota_display_state SET rejected_caches=json_insert(rejected_caches,'$[#]',json_object('ref',?,'at',?,'source',?)) WHERE client='claude' AND successor_generation=?`, ref, timeValue(sw.Window.ObservedAt), sw.Window.Source, g); err != nil {
			return err
		}
	}
	return clearSuspendedDisplay(ctx, q, ClientClaude, g)
}

// ProjectClaudeDisplay completes the stored projection without publishing
// file previews. A missing comparison affects attribution, never generation.
func (r *SnapshotReader) ProjectClaudeDisplay(ctx context.Context, home, root string, now ObservationClock, interval time.Duration, out *RetentionProjection) error {
	if r.version.Schema < store.QuotaRetentionSchemaVersion || out.KeyState == KeyReplaced {
		return nil
	}
	state, _, err := readClaudeContext(ctx, r.tx)
	if err != nil {
		return err
	}
	if state.Generation != out.Generation || out.Withdrawn && state.Invalidation != InvalidatedContextChanged {
		return nil
	}
	saved, err := loadSuspendedDisplay(ctx, r.tx, ClientClaude, state.Generation)
	if err != nil {
		return err
	}
	if out.Paused {
		// Probe and parse failures tell us nothing about a route change.
		// Only a newer incomparable result permits an unnamed preview.
		id, ok, err := r.Identity(ctx, ClientClaude)
		if err != nil {
			return err
		}
		if !ok || id.Failure != IdentityIncomparable || id.FailureSeq <= id.SuccessSeq || len(saved.windows) == 0 {
			return nil
		}
		out.Paused = false
	}
	if out.Withdrawn && len(saved.windows) == 0 {
		return nil
	}
	comparable := out.KeyState == KeyMatched
	if home != "" {
		comparison := ReadStatusLineAccountEvidence(home, root).comparison
		match, changed, err := claudeBaselineEvidence(ctx, r.tx, comparison)
		if err != nil {
			return err
		}
		if comparison != nil && len(saved.windows) > 0 && saved.baseline.correlation != "" {
			changed = changed || saved.baseline.correlation != hex.EncodeToString(comparison.correlation[:]) || saved.baseline.keyID != hex.EncodeToString(comparison.keyID[:])
		}
		if changed {
			out.Comparison = AccountDifferent
			out.Withdrawn, out.Invalidation = true, InvalidatedContextChanged
			out.Confirmed = false
			out.Windows = nil
			return nil
		}
		out.Comparison = AccountIncomparable
		if match == 1 {
			out.Comparison = AccountSame
		}
		comparable = comparable && match == 1
	}
	if len(saved.windows) > 0 {
		if err := r.mergeClaudeSuspended(ctx, now, interval, saved, out); err != nil {
			return err
		}
	}
	out.Confirmed = len(out.Windows) > 0
	for i := range out.Windows {
		w := &out.Windows[i]
		w.Confirmed = w.Confirmed && comparable
		out.Confirmed = out.Confirmed && w.Confirmed
	}
	return nil
}

func (r *SnapshotReader) mergeClaudeSuspended(ctx context.Context, now ObservationClock, interval time.Duration, saved suspendedDisplay, out *RetentionProjection) error {
	out.Withdrawn = false
	proof, err := readRetentionProof(ctx, r.tx, ClientClaude, interval)
	if err != nil {
		return err
	}
	entries, err := retentionEntries(ctx, r.tx, ClientClaude, saved.successor)
	if err != nil {
		return err
	}
	for i := range saved.windows {
		sw := &saved.windows[i]
		e := sw.Evidence
		confirmed := e.Kind == directEvidence && proof.current(now.Wall) && e.Proof.Ref == proof.Ref
		out.Windows = append(out.Windows, WindowPresentation{Key: sw.Window.WindowKey, Reading: &sw.Window, Receipt: e.Receipt, displayPlan: sw.Plan, Confirmed: confirmed})
		entries[sw.Window.WindowKey] = e
	}
	slices.SortFunc(out.Windows, func(a, b WindowPresentation) int {
		if n := cmp.Compare(a.Reading.VendorOrder, b.Reading.VendorOrder); n != 0 {
			return n
		}
		return cmp.Compare(a.Key, b.Key)
	})
	boundary, pending := failureBoundary(entries, r.version.CoreEpoch, ClientClaude)
	if out.FailureAt.After(boundary.Wall) {
		boundary = ObservationClock{Wall: out.FailureAt}
		pending = true
	}
	out.Failed = pending
	out.Partial = false
	out.FailureAt = time.Time{}
	if pending {
		out.FailureAt = boundary.Wall
		for _, e := range entries {
			if e.Kind != "" && e.laterThan(boundary) {
				out.Partial = true
			}
		}
	}
	for i := range out.Windows {
		w := &out.Windows[i]
		w.classify(now, pending, out.Partial, entries[w.Key].laterThan(boundary))
	}
	return nil
}
