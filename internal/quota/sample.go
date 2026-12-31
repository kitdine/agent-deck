package quota

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
)

type SampleAction string

const (
	SampleStart  SampleAction = "start"
	SampleFinish SampleAction = "finish"
	SampleCancel SampleAction = "cancel"
)

type SampleErrorCode string

const (
	SampleConflict        SampleErrorCode = "measurement_conflict"
	SampleMissing         SampleErrorCode = "measurement_missing"
	SampleUnsettled       SampleErrorCode = "unsettled"
	SampleProbeDisabled   SampleErrorCode = "probe_disabled"
	SampleNotOfficial     SampleErrorCode = "not_official"
	SampleProbeFailed     SampleErrorCode = "probe_failed"
	SampleAccountChanged  SampleErrorCode = "account_changed"
	SampleSessionNotFound SampleErrorCode = "session_not_found"
)

type SampleError struct {
	Code    SampleErrorCode
	message string
}

func (e *SampleError) Error() string {
	if e.message != "" {
		return e.message
	}
	switch e.Code {
	case SampleConflict:
		return "Another measurement is active"
	case SampleMissing:
		return "Start a measurement first"
	case SampleUnsettled:
		return "Usage is still settling"
	case SampleProbeDisabled:
		return "Quota reading is off"
	case SampleNotOfficial:
		return "The official provider is required for quota sampling"
	case SampleProbeFailed:
		return "Quota probe failed"
	case SampleAccountChanged:
		return "The sampled account changed"
	case SampleSessionNotFound:
		return "The selected usage session is unknown"
	default:
		return "Quota sample failed"
	}
}

// SampleResult publishes the outcome and keeps the completed sample identity local.
type SampleResult struct {
	Action     SampleAction      `json:"action"`
	Status     MeasurementStatus `json:"status"`
	StartedAt  *time.Time        `json:"started_at,omitempty"`
	FinishedAt *time.Time        `json:"finished_at,omitempty"`
	Valuation  *ValuationResult  `json:"quota_valuation,omitempty"`

	completion *SampleCompletion
	cleared    bool
}

// Cleared reports whether a cancel removed the selected session's active slot.
func (r SampleResult) Cleared() bool { return r.cleared }

// SampleGate supplies the current quota gate facts for the selected client.
// RouteChanged requires positive evidence that the sampled official route has
// been superseded. A missing or unreadable provider selection alone is insufficient.
// AuthenticationFailed likewise requires a positive authentication result,
// independently of the probe adapter's generic exit or parse errors.
type SampleGate struct {
	ProbeEnabled         bool
	RecordedOfficial     bool
	SelectedAt           time.Time
	ObservedKnown        bool
	ObservedOfficial     bool
	RouteChanged         bool
	AuthenticationFailed bool
}

// SampleUsageReader is the read-only part shared by snapshot transactions and
// the connection holding the quota publication write transaction.
type SampleUsageReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type SampleUsagePending func(context.Context, SampleUsageReader, string, string, time.Time) (bool, error)

// Sampler runs explicit probes or registers Antigravity endpoints under the
// same state-root lock as quota refresh.
// Gate rechecks routing inside the transaction, including changes since the
// nonzero probe start on publication. UsagePending reads outstanding usage in
// the same transaction.
type Sampler struct {
	Scheduler       Scheduler
	StateRoot       string
	AntigravityRoot *RefreshCore
	LockTimeout     time.Duration
	Gate            func(context.Context, *sql.Tx, Client, time.Time) (SampleGate, error)
	UsagePending    SampleUsagePending
}

func (s Sampler) Run(ctx context.Context, action SampleAction, client Client, sessionID string) (result SampleResult, err error) {
	if (action != SampleStart && action != SampleFinish && action != SampleCancel) ||
		(client != ClientCodex && client != ClientClaude && client != ClientAntigravity) || sessionID == "" {
		return result, errors.New("invalid quota sample selection")
	}
	writer := s.Scheduler.Store
	if writer == nil || writer.core == nil {
		return result, errors.New("quota sampling requires a writable core")
	}
	lock, err := store.AcquireQuotaRefreshLock(ctx, s.StateRoot, s.LockTimeout)
	if err != nil {
		return result, err
	}
	defer func() {
		if releaseErr := lock.Release(); err == nil {
			err = releaseErr
		}
	}()
	if err := writer.core.CheckQuotaRefreshLock(lock); err != nil {
		return result, err
	}

	result = SampleResult{Action: action, Status: MeasurementMissing}
	if client == ClientAntigravity {
		return s.runAntigravitySample(ctx, lock, result, sessionID)
	}
	active, beforeUsage, done, err := s.prepare(ctx, action, client, sessionID, &result)
	if err != nil || done {
		return result, err
	}

	started := s.Scheduler.now().UTC()
	if action == SampleFinish && !beforeUsage.lastCallAt.Before(started) {
		return result, &SampleError{Code: SampleUnsettled}
	}
	cycle, err := writer.BeginRefreshCycle(ctx, lock, started)
	if err != nil {
		return result, err
	}
	var generation Generation
	var identityRoot string
	if client == ClientClaude {
		// An explicit sample is a usage-only cycle. Reconcile the delivery
		// epoch and pin the generation before probing, as for ordinary prose.
		guard, err := writer.ReconcileQuotaDelivery(ctx, cycle)
		if err != nil {
			return result, err
		}
		identityRoot = guard.root
		state, err := writer.CommittedClaudeContext(ctx, cycle)
		if err != nil {
			return result, err
		}
		generation = state.Generation
	}
	readings, err := s.probe(ctx, cycle, client, started, identityRoot)
	if errors.Is(err, errQuotaQueryInFlight) {
		return result, store.ErrStateBusy
	}
	if errors.Is(err, errQuotaQueryMarker) {
		return result, err
	}
	if err != nil {
		if probeAuthenticationFailed(err) {
			if invalidateErr := writer.invalidateSampleCycle(ctx, cycle, client, generation); invalidateErr != nil {
				return result, invalidateErr
			}
		}
		return result, &SampleError{Code: SampleProbeFailed}
	}
	return s.publish(ctx, cycle, generation, action, client, sessionID, active, beforeUsage, readings)
}

// Check answers a request from a core that is open for reading. done reports
// that nothing is left to do. A request that has to write, or a layout too old
// for the question, ends in an SQLite error or leaves the request undone.
func (s Sampler) Check(ctx context.Context, action SampleAction, client Client, sessionID string) (result SampleResult, done bool, err error) {
	result = SampleResult{Action: action, Status: MeasurementMissing}
	if client == ClientAntigravity {
		return s.checkAntigravitySample(ctx, result, sessionID)
	}
	_, state, done, err := s.prepare(ctx, action, client, sessionID, &result)
	if err == nil && !done && action == SampleFinish && !state.lastCallAt.Before(s.Scheduler.now().UTC()) {
		err = &SampleError{Code: SampleUnsettled}
	}
	return result, done, err
}

func (s Sampler) prepare(ctx context.Context, action SampleAction, client Client, sessionID string, result *SampleResult) (*sampleRow, sampleUsageState, bool, error) {
	tx, err := s.Scheduler.Store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, sampleUsageState{}, false, err
	}
	defer tx.Rollback()
	lastCallAt, err := selectedSession(ctx, tx, client, sessionID)
	if err != nil {
		return nil, sampleUsageState{}, false, err
	}
	active, err := readSample(ctx, tx, client, sampleActive)
	if err != nil {
		return nil, sampleUsageState{}, false, err
	}
	sameSession := active != nil && active.sessionID == sessionID
	switch action {
	case SampleCancel:
		if sameSession {
			if err := deleteActiveSample(ctx, tx, client, active); err != nil {
				return nil, sampleUsageState{}, false, err
			}
			result.cleared = true
			return nil, sampleUsageState{}, true, tx.Commit()
		}
		return nil, sampleUsageState{}, true, nil
	case SampleStart:
		if sameSession {
			if err := s.checkGate(ctx, tx, client, true, time.Time{}); err != nil {
				return nil, sampleUsageState{}, false, err
			}
			result.Status, result.StartedAt = MeasurementActive, &active.startedAt
			return nil, sampleUsageState{}, true, nil
		}
	case SampleFinish:
		if !sameSession {
			latest, err := readSample(ctx, tx, client, sampleLatest)
			if err != nil {
				return nil, sampleUsageState{}, false, err
			}
			if latest != nil && latest.sessionID == sessionID {
				if err := s.checkGate(ctx, tx, client, true, time.Time{}); err != nil {
					return nil, sampleUsageState{}, false, err
				}
				result.Status, result.StartedAt, result.FinishedAt = MeasurementComplete, &latest.startedAt, latest.finishedAt
				result.completion = &SampleCompletion{generation: latest.generation}
				return nil, sampleUsageState{}, true, nil
			}
			if active == nil {
				return nil, sampleUsageState{}, false, &SampleError{Code: SampleMissing}
			}
		}
	}
	if active != nil && !sameSession {
		return nil, sampleUsageState{}, false, &SampleError{Code: SampleConflict}
	}
	if err := s.checkGate(ctx, tx, client, false, time.Time{}); err != nil {
		return nil, sampleUsageState{}, false, err
	}
	var usageState sampleUsageState
	if action == SampleFinish {
		usageState, err = readSampleUsage(ctx, tx, client, sessionID, lastCallAt)
		if err != nil {
			return nil, sampleUsageState{}, false, err
		}
		if err := s.checkPending(ctx, tx, client, sessionID, usageState.lastCallAt); err != nil {
			return nil, sampleUsageState{}, false, err
		}
	}
	return active, usageState, false, nil
}

func selectedSession(ctx context.Context, tx SampleUsageReader, client Client, sessionID string) (time.Time, error) {
	var last string
	err := tx.QueryRowContext(ctx, `SELECT last_at FROM usage_sessions WHERE client=? AND session_id=?`, client, sessionID).Scan(&last)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return time.Time{}, &SampleError{Code: SampleSessionNotFound}
	case err != nil:
		return time.Time{}, err
	}
	at, err := time.Parse(timeLayout, last)
	if err != nil {
		return time.Time{}, errors.New("selected session usage time is invalid")
	}
	return at, nil
}

type sampleUsageState struct {
	lastCallAt  time.Time
	fingerprint [sha256.Size]byte
}

// Read the admitted calls under the same transaction as the sample and gate.
// The session aggregate alone cannot detect an older call arriving while the
// probe runs, and RFC3339Nano text ordering can pick the wrong last call.
func readSampleUsage(ctx context.Context, tx *sql.Tx, client Client, sessionID string, lastCallAt time.Time) (sampleUsageState, error) {
	state := sampleUsageState{lastCallAt: lastCallAt}
	rows, err := tx.QueryContext(ctx, `SELECT event_at, json_array(event_key,event_at,model,input_tokens,cached_input_tokens,
		output_tokens,cache_read_tokens,cache_creation_tokens,cache_write_5m_tokens,cache_write_1h_tokens,cache_write_tokens)
		FROM usage_events WHERE client=? AND session_id=? ORDER BY event_key`, client, sessionID)
	if err != nil {
		return state, err
	}
	defer rows.Close()
	hash := sha256.New()
	for rows.Next() {
		var atText, event string
		if err := rows.Scan(&atText, &event); err != nil {
			return state, err
		}
		at, err := time.Parse(timeLayout, atText)
		if err != nil {
			return state, errors.New("selected session event time is invalid")
		}
		if at.After(state.lastCallAt) {
			state.lastCallAt = at
		}
		hash.Write([]byte(event))
		hash.Write([]byte{'\n'})
	}
	hash.Sum(state.fingerprint[:0])
	return state, rows.Err()
}

func (s Sampler) checkGate(ctx context.Context, tx *sql.Tx, client Client, replay bool, probeStartedAt time.Time) error {
	var gate SampleGate
	if s.Gate != nil {
		var err error
		gate, err = s.Gate(ctx, tx, client, probeStartedAt)
		if err != nil {
			if replay {
				return nil
			}
			return &SampleError{Code: SampleProbeFailed}
		}
	}
	allowed, reason := Allowed(gate.ProbeEnabled, gate.RecordedOfficial, gate.ObservedKnown, gate.ObservedOfficial)
	routeChanged := gate.RouteChanged || (gate.ObservedKnown && !gate.ObservedOfficial)
	if routeChanged || gate.AuthenticationFailed {
		if err := deleteClientSamples(ctx, tx, client); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		if allowed || replay {
			reason = ReasonProbeFailed
			if routeChanged {
				reason = ReasonNotOfficial
			}
		}
		return &SampleError{Code: SampleErrorCode(reason)}
	}
	if !replay && !allowed {
		return &SampleError{Code: SampleErrorCode(reason)}
	}
	if !probeStartedAt.IsZero() && gate.SelectedAt.After(probeStartedAt) {
		return &SampleError{Code: SampleProbeFailed}
	}
	return nil
}

func (s Sampler) checkPending(ctx context.Context, tx SampleUsageReader, client Client, sessionID string, lastCallAt time.Time) error {
	if s.UsagePending == nil {
		return nil
	}
	pending, err := s.UsagePending(ctx, tx, string(client), sessionID, lastCallAt)
	if err != nil {
		return err
	}
	if pending {
		return &SampleError{Code: SampleUnsettled}
	}
	return nil
}

// sampleProbe is one explicit reading. Its envelope's ObservedAt is when the
// windows were observed: the cache's fetch time for a Claude file endpoint,
// otherwise the start of the probe.
type sampleProbe struct {
	started    time.Time
	completed  time.Time
	envelope   EnvelopeRecord
	windows    []Observation
	planUnsafe bool

	accountDigest string

	// Claude only. The key ID describes the file endpoint's account. The
	// before and after comparisons stay in memory and gate ordinary writes.
	// A nil modelKeys means the source did not list its model windows.
	accountKeyID string
	beforeLogin  sampleClaudeLogin
	afterLogin   sampleClaudeLogin
	modelKeys    []string
}

func (s Sampler) beginQuery(ctx context.Context, cycle RefreshCycle, client Client) (*quotaQuery, error) {
	root, err := platform.GuardStateRoot(s.StateRoot)
	if err != nil {
		return nil, errors.Join(errQuotaQueryMarker, err)
	}
	// A sampler may be called without a deadline. Keep marker admission
	// bounded even when a separate checker stalls.
	admission, cancel := context.WithTimeout(ctx, refreshGuardWait)
	defer cancel()
	return beginCycleQuotaQuery(admission, cycle, root, "", client)
}

func (s Sampler) probe(ctx context.Context, cycle RefreshCycle, client Client, started time.Time, identityRoot string) (sampleProbe, error) {
	probe := sampleProbe{started: started, envelope: EnvelopeRecord{Client: client, Applicable: true, ObservedAt: started}}
	switch client {
	case ClientCodex:
		query, err := s.beginQuery(ctx, cycle, client)
		if err != nil {
			return sampleProbe{}, err
		}
		defer query.release()
		result, err := s.Scheduler.probeCodex(query.running(ctx), started)
		query.release()
		if query.failure != nil {
			return sampleProbe{}, query.failure
		}
		if err != nil {
			return sampleProbe{}, err
		}
		probe.envelope.Source, probe.envelope.AccountID = SourceCodex, result.AccountID
		probe.envelope.Plan, probe.envelope.PlanReason = result.Plan, result.PlanReason
		probe.envelope.ResetAllowance, probe.envelope.Billing = result.ResetAllowance, result.Billing
		probe.windows = result.Windows
		probe.planUnsafe = result.planUnsafe
		probe.accountDigest = accountDigest(client, result.AccountID)
	case ClientClaude:
		if err := s.probeClaude(ctx, cycle, &probe, identityRoot); err != nil {
			return sampleProbe{}, err
		}
		for i := range probe.windows {
			probe.windows[i].Pool = claudeSamplePool(probe.windows[i])
		}
	}
	probe.completed = s.Scheduler.now().UTC()
	if probe.completed.Before(probe.started) {
		return sampleProbe{}, &SampleError{Code: SampleProbeFailed}
	}
	return probe, nil
}

// probeClaude runs /usage once, then uses the cache that run refreshed. Only
// a cache that advanced past the one read beforehand belongs to this probe.
func (s Sampler) probeClaude(ctx context.Context, cycle RefreshCycle, probe *sampleProbe, identityRoot string) error {
	var before claudeLocalWindows
	if config, err := readClaudeLocalConfig(s.Scheduler.ClaudeHome); err == nil {
		probe.beforeLogin = classifySampleClaudeLogin(config, identityRoot)
		before = config.localWindows(nil)
	}
	query, err := s.beginQuery(ctx, cycle, ClientClaude)
	if err != nil {
		return err
	}
	defer query.release()
	attemptedAt := s.Scheduler.now()
	prose, err := s.Scheduler.probeClaudeProse(query.running(ctx), probe.started)
	query.release()
	if query.failure != nil {
		return query.failure
	}
	var failure *ClaudeFailureError
	if err != nil && !(errors.As(err, &failure) && failure.Kind == ClaudeFailureParse) {
		return err
	}
	if config, readErr := rereadClaudeLocalConfig(s.Scheduler.ClaudeHome); readErr == nil {
		probe.afterLogin = classifySampleClaudeLogin(config, identityRoot)
		local := config.localWindows(probe.afterLogin.comparison)
		if len(local.windows) != 0 {
			fetchedAt := local.windows[0].ObservedAt
			advanced := !fetchedAt.Before(attemptedAt)
			if len(before.windows) != 0 {
				advanced = fetchedAt.After(before.windows[0].ObservedAt)
			}
			if advanced {
				probe.useClaudeLocal(local, fetchedAt)
				return nil
			}
		}
	}
	if err != nil {
		return err
	}
	probe.envelope.Source, probe.windows = SourceClaudeProse, prose.Windows
	probe.modelKeys = prose.reportedWindowKeys()
	return nil
}

type sampleClaudeLogin struct {
	localAvailable bool
	comparison     *claudeComparison
}

func classifySampleClaudeLogin(config *claudeLocalConfig, stateRoot string) sampleClaudeLogin {
	if config == nil || config.account == nil {
		return sampleClaudeLogin{}
	}
	account := config.account
	login := sampleClaudeLogin{localAvailable: true}
	email, _, _, ok := maskedIdentityEmail(account.email)
	org := account.organizationUUID
	if ok && org != "" && !strings.ContainsFunc(org, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		// Ordinary identity refresh owns key creation.
		login.comparison = existingClaudeComparison(stateRoot, email, org)
	}
	return login
}

func (probe sampleProbe) claudeCacheLoginAllowsWrite() bool {
	before, after := probe.beforeLogin, probe.afterLogin
	if probe.envelope.Source == SourceClaudeLocalCache {
		return after.comparison != nil
	}
	// Text carries no account of its own. The legacy path applies only
	// when neither file read supplied a local account object.
	if !before.localAvailable && !after.localAvailable {
		return true
	}
	return before.comparison != nil && after.comparison != nil && *before.comparison == *after.comparison
}

func (probe *sampleProbe) useClaudeLocal(local claudeLocalWindows, fetchedAt time.Time) {
	probe.envelope.Source, probe.envelope.ObservedAt = SourceClaudeLocalCache, fetchedAt
	probe.windows, probe.modelKeys = local.windows, local.limitKeys
	for i := range probe.windows {
		probe.windows[i].Slot = probe.windows[i].WindowKey
	}
	if c := local.comparison; c != nil {
		probe.accountDigest = hex.EncodeToString(c.correlation[:])
		probe.accountKeyID = hex.EncodeToString(c.keyID[:])
	}
}

// A model window shares the account but not the pool that local calls are
// assigned to, so it never takes part in the shared windows' valuation.
func claudeSamplePool(window Observation) string {
	if isClaudeModelWindow(window.WindowKey) {
		return "claude:" + window.WindowKey[len(claudeModelPrefix):]
	}
	if window.Source == SourceClaudeLocalCache {
		return "claude"
	}
	return window.Pool
}

func (s Sampler) publish(ctx context.Context, cycle RefreshCycle, contextGeneration Generation, action SampleAction, client Client, sessionID string, active *sampleRow, beforeUsage sampleUsageState, probe sampleProbe) (SampleResult, error) {
	result := SampleResult{Action: action, Status: MeasurementActive, StartedAt: &probe.started}
	if err := s.Scheduler.Store.checkCycle(cycle); err != nil {
		return result, err
	}
	tx, err := s.Scheduler.Store.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if current, err := currentQuotaCycle(ctx, tx, cycle); err != nil {
		return result, err
	} else if !current {
		return result, &SampleError{Code: SampleConflict}
	}
	lastCallAt, err := selectedSession(ctx, tx, client, sessionID)
	if err != nil {
		return result, err
	}
	current, err := readSample(ctx, tx, client, sampleActive)
	if err != nil {
		return result, err
	}
	if err := s.checkGate(ctx, tx, client, false, probe.started); err != nil {
		return result, err
	}
	if !sameSampleGeneration(active, current) {
		return result, &SampleError{Code: SampleConflict}
	}

	endpoint, err := recordSampleEndpoint(ctx, tx, cycle, contextGeneration, probe)
	if err != nil {
		return result, err
	}
	changed, err := sampleAccountChanged(ctx, tx, client, active, endpoint)
	if err != nil {
		return result, err
	}
	if changed {
		if err := deleteClientSamples(ctx, tx, client); err != nil {
			return result, err
		}
		if err := tx.Commit(); err != nil {
			return result, err
		}
		return result, &SampleError{Code: SampleAccountChanged}
	}

	var generation string
	if action == SampleFinish {
		usageState, err := readSampleUsage(ctx, tx, client, sessionID, lastCallAt)
		if err != nil {
			return result, err
		}
		if !usageState.lastCallAt.Before(probe.started) || !usageState.lastCallAt.Equal(beforeUsage.lastCallAt) ||
			usageState.fingerprint != beforeUsage.fingerprint || probe.started.Before(active.start.ProbeCompletedAt) {
			return result, &SampleError{Code: SampleUnsettled}
		}
		if err := s.checkPending(ctx, tx, client, sessionID, usageState.lastCallAt); err != nil {
			return result, err
		}
		result.Status, result.StartedAt, result.FinishedAt = MeasurementComplete, &active.startedAt, &probe.completed
		result.completion = &SampleCompletion{generation: active.generation}
	} else {
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return result, err
		}
		generation = hex.EncodeToString(nonce[:])
	}

	if err := saveSample(ctx, tx, client, sessionID, generation, active, endpoint); err != nil {
		return result, err
	}
	return result, tx.Commit()
}

// sampleAccountChanged reports whether the endpoint contradicts the active
// start. Without an active start, a known account drops an older one's sample.
func sampleAccountChanged(ctx context.Context, tx *sql.Tx, client Client, active *sampleRow, endpoint sampleEndpoint) (bool, error) {
	if client == ClientClaude && active != nil {
		// Claude's two sources may alternate on one account. Only a pair of
		// digests can tell accounts apart; valuation rejects mixed sources.
		return active.start.AccountDigest != "" && endpoint.AccountDigest != "" &&
			active.start.AccountDigest != endpoint.AccountDigest, nil
	}
	invalidated, err := invalidateSamplesForAccount(ctx, tx, client, endpoint.AccountDigest)
	return active != nil && (invalidated || active.start.Source != endpoint.Source), err
}

func sameSampleGeneration(before, after *sampleRow) bool {
	if before == nil || after == nil {
		return before == after
	}
	return before.generation == after.generation && before.sessionID == after.sessionID
}

func recordSampleEndpoint(ctx context.Context, tx *sql.Tx, cycle RefreshCycle, expected Generation, probe sampleProbe) (sampleEndpoint, error) {
	client := probe.envelope.Client
	local := probe.envelope.Source == SourceClaudeLocalCache
	endpoint := sampleEndpoint{
		Version: 1, ProbeStartedAt: probe.started, ProbeCompletedAt: probe.completed,
		Source: probe.envelope.Source, AccountDigest: probe.accountDigest, AccountKeyID: probe.accountKeyID,
		Windows: make([]sampleWindow, 0, len(probe.windows)),
	}
	if local {
		endpoint.ObservedAt = observedTime(probe.envelope.ObservedAt)
	}
	var previousAt string
	var previousSource Source
	var previousSeq CycleSeq
	var previousDigest string
	var generation Generation
	confirmed := Generation(-1)
	err := tx.QueryRowContext(ctx, `SELECT observed_at, source, cycle_seq, context_generation, confirmed_generation, account_id
		FROM quota_envelopes_v2 WHERE client=?`, client).
		Scan(&previousAt, &previousSource, &previousSeq, &generation, &confirmed, &previousDigest)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return sampleEndpoint{}, err
	}
	if generation != expected || cycle.seq <= previousSeq {
		return sampleEndpoint{}, &SampleError{Code: SampleConflict}
	}
	writeCache := client != ClientClaude || probe.claudeCacheLoginAllowsWrite()
	var evidence int
	if writeCache && client == ClientClaude && probe.afterLogin.comparison != nil {
		evidence, _, err = claudeBaselineEvidence(ctx, tx, probe.afterLogin.comparison)
		if err != nil {
			return sampleEndpoint{}, err
		}
		// Ordinary refresh establishes or changes the subscription baseline.
		writeCache = evidence == 1
		if !local {
			evidence = 0
		}
	}
	var frame claudeFrame
	if writeCache && client == ClientClaude {
		stamp, _ := refreshBootStamp()
		if frame, err = newClaudeFrame(ctx, tx, generation, ObservationClock{cycle.at, stamp}, evidence); err != nil {
			return sampleEndpoint{}, err
		}
		if local {
			rejected, err := frame.bindLocal(ctx, tx, probe.afterLogin.comparison, probe.envelope.ObservedAt, probe.envelope.ObservedAt)
			if err != nil {
				return sampleEndpoint{}, err
			}
			// The endpoint keeps its own figures. A vetoed file version must
			// not renew the ordinary envelope, schedule or model list either.
			writeCache = !rejected
		}
	}
	// Read before the first window write, which discards another account's
	// envelope together with its fence.
	var rejected CycleSeq
	if client == ClientCodex {
		if rejected, err = codexSampleFence(ctx, tx, probe.accountDigest, previousDigest, previousSeq, previousAt); err != nil {
			return sampleEndpoint{}, err
		}
	}
	codex := windowEvidence{Kind: anonymousEvidence, Receipt: ObservationClock{Wall: probe.started}}
	cacheCurrent := true
	// A file reading carries the cache's own time. Each window and the
	// envelope reject an older one, so it needs no probe-wide check.
	if writeCache && previousAt != "" && !local {
		at, err := time.Parse(timeLayout, previousAt)
		if err != nil {
			return sampleEndpoint{}, errors.New("stored quota observation time is invalid")
		}
		cacheCurrent = !at.After(probe.started) && !(at.Equal(probe.started) && previousSource == SourceClaudeStatusLine)
	}
	var before claudeWindowFacts
	if writeCache && local {
		if before, err = readClaudeWindowFacts(ctx, tx); err != nil {
			return sampleEndpoint{}, err
		}
	}
	for _, obs := range probe.windows {
		if obs.Client != client || obs.Source != endpoint.Source || obs.WindowKey == "" || !validPercent(obs.UsedPercent) {
			return sampleEndpoint{}, &SampleError{Code: SampleProbeFailed}
		}
		window := sampleWindow{
			WindowKey: obs.WindowKey, Pool: obs.Pool, Slot: obs.Slot,
			WindowMinutes: obs.WindowMinutes, UsedPercent: obs.UsedPercent, ResetsAt: observedTime(obs.ResetsAt),
		}
		switch {
		case !writeCache:
			// The ordinary rows cannot supply reset evidence for this account.
		case cacheCurrent:
			obs.AccountID, obs.ObservedAt = probe.envelope.AccountID, probe.envelope.ObservedAt
			obs.AccountEvidence = evidence
			var resetAt time.Time
			if client == ClientClaude {
				_, _, resetAt, err = frame.write(ctx, tx, obs, cycle.seq)
			} else {
				_, _, resetAt, err = writeQuotaWindowWithEvidence(ctx, tx, obs, generation, cycle.seq, &codex)
			}
			if err != nil {
				return sampleEndpoint{}, err
			}
			window.ObservedResetAt = observedTime(resetAt)
		default:
			_, resetAt, err := queryStored(ctx, tx, client, accountDigest(client, probe.envelope.AccountID), obs.WindowKey)
			if err != nil {
				return sampleEndpoint{}, err
			}
			window.ObservedResetAt = observedTime(resetAt)
		}
		endpoint.Windows = append(endpoint.Windows, window)
	}
	if !writeCache {
		return endpoint, nil
	}
	if client == ClientClaude {
		if err := frame.finish(ctx, tx, probe.envelope.ObservedAt, probe.modelKeys); err != nil {
			return sampleEndpoint{}, err
		}
	}
	if probe.modelKeys != nil {
		// Each key is judged by its own time, whatever the envelope holds.
		if err := pruneClaudeModelWindows(ctx, tx, probe.envelope.ObservedAt, probe.modelKeys); err != nil {
			return sampleEndpoint{}, err
		}
	}
	if !cacheCurrent {
		return endpoint, nil
	}
	if client == ClientCodex {
		if err := pruneWindows(ctx, tx, client, probe.envelope.AccountID, observedWindowKeys(probe.windows)); err != nil {
			return sampleEndpoint{}, err
		}
	}
	if local {
		err = putSampledClaudeLocalEnvelope(ctx, tx, probe.envelope.ObservedAt, generation, cycle.seq)
		if err == nil {
			// A later file read sees these windows as already stored, so their
			// material change must restore the background cadence here.
			err = resetClaudeIdleSchedule(ctx, tx, before, false)
		}
		if err == nil {
			err = replanClaude(ctx, tx, frame.evidence.Receipt.Wall)
		}
	} else {
		err = putEnvelope(ctx, tx, probe.envelope, probe.planUnsafe, generation, cycle.seq)
		if err == nil && rejected != 0 {
			_, err = tx.ExecContext(ctx, "UPDATE quota_envelopes_v2 SET rejected_through_seq=? WHERE client='codex'", rejected)
		}
	}
	if err != nil {
		return sampleEndpoint{}, err
	}
	if client == ClientClaude {
		if err := finishClaudeUsage(ctx, tx, confirmed); err != nil {
			return sampleEndpoint{}, err
		}
	}
	return endpoint, nil
}

// codexSampleFence keeps the committed fence across the envelope a sample
// replaces, and moves it when the sample reports a different account.
func codexSampleFence(ctx context.Context, q quotaSQL, digest, previous string, seq CycleSeq, observedAt string) (CycleSeq, error) {
	v, err := readQuotaSchemaVersion(ctx, q)
	if err != nil || v < store.QuotaRetentionSchemaVersion {
		return 0, err
	}
	var rejected CycleSeq
	err = q.QueryRowContext(ctx, "SELECT rejected_through_seq FROM quota_envelopes_v2 WHERE client='codex'").Scan(&rejected)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err == nil && digest != "" && previous != "" && digest != previous {
		rejected = rejectCodexReading(rejected, seq, observedAt)
	}
	return rejected, err
}

// A sample's /usage succeeded, so it clears a previous failure. Unlike a
// scheduled run it leaves the background attempt time alone.
func putSampledClaudeLocalEnvelope(ctx context.Context, tx *sql.Tx, at time.Time, generation Generation, seq CycleSeq) error {
	if err := putClaudeLocalEnvelope(ctx, tx, at, generation, seq, ClaudeLocalPassive, ClaudeUsageSchedule{}); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET failure='',failure_detail='',failure_at='',
		failure_observed_at='',backoff_until='' WHERE client='claude'`)
	return err
}
