package quota

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
	"golang.org/x/sys/unix"
)

// PrepareAntigravityDelivery prepares only this client's mirror under the
// control-plane refresh lock. SQLite remains authoritative after interruption.
func PrepareAntigravityDelivery(ctx context.Context, core *store.Store, lock *store.Lock, root string) error {
	var path string
	if err := core.DB.QueryRowContext(ctx, `SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&path); err != nil {
		return err
	}
	if filepath.Dir(path) != root || core.CheckQuotaRefreshLock(lock) != nil {
		return ErrQuotaDeliveryUnavailable
	}
	g := QuotaDeliveryGuard{client: ClientAntigravity, root: root, syncFD: unix.Fsync, refreshCore: core, refreshLock: lock}
	return g.acquire(ctx, time.Now().Add(refreshGuardWait), true, func(held heldDeliveryGuard) error {
		state, _, err := readClientQuotaContext(ctx, core.DB, ClientAntigravity)
		if err != nil {
			return err
		}
		if current, ok := g.layout().readEpoch(held.dir); !ok || current != state.Generation {
			return g.publish(held, state.Generation)
		}
		return nil
	})
}

// AntigravityCaptureEntry binds the entry clocks to the guarded native route.
type AntigravityCaptureEntry struct {
	clock         CaptureEntry
	home          string
	personalRoute bool
}

// BeginAntigravityStatusLineCapture checks the native route before reading stdin.
func BeginAntigravityStatusLineCapture(home string) AntigravityCaptureEntry {
	clock := BeginStatusLineCapture()
	return AntigravityCaptureEntry{clock: clock, home: home, personalRoute: antigravityRoute(home) == ""}
}

// CaptureAntigravityStatusLine is called after the prior command has finished.
// managed checks the current installed status line and its recovery binding.
func CaptureAntigravityStatusLine(ctx context.Context, root string, entry AntigravityCaptureEntry, raw []byte, managed func() bool, pending SampleUsagePending) (out WriteOutcome, err error) {
	deadline, bounded := ctx.Deadline()
	at := entry.clock.ObservedAt.UTC()
	if !bounded || at.IsZero() || len(raw) > MaxStatusLinePayloadBytes || managed == nil {
		return WriteDropped, nil
	}
	root, err = platform.GuardStateRoot(root)
	if err != nil {
		return WriteUnresolved, err
	}
	stamp := entry.clock.BootStamp()
	if stamp == nil {
		return WriteDropped, nil
	}
	core, err := store.OpenExistingCurrent(ctx, root)
	if err != nil {
		return WriteUnresolved, err
	}
	defer core.Close()
	settings, err := LoadSettings(ctx, core)
	if err != nil || !antigravityCaptureSelected(settings) || !managed() {
		return WriteDropped, err
	}
	route := AntigravityGate(entry.home, settings)
	var frame antigravityStatusLineV1
	var parseErr error
	if route == "" {
		frame, parseErr = parseAntigravityStatusLineV1(raw, at)
	}

	out = WriteDropped
	g := QuotaDeliveryGuard{client: ClientAntigravity, root: root, syncFD: unix.Fsync, tryOnly: true}
	err = g.acquire(ctx, deadline, false, func(held heldDeliveryGuard) error {
		checkNative := func(settings Settings) bool {
			return ctx.Err() == nil && g.verify(held) == nil && core.CheckExistingCore() == nil &&
				managed() && AntigravityGate(entry.home, settings) == route
		}
		if !checkNative(settings) {
			return nil
		}
		out, err = NewWritableStore(core).quotaWrite(ctx, time.Until(deadline), func(ctx context.Context, conn *sql.Conn) (bool, error) {
			current, err := LoadSettings(ctx, antigravityCaptureSettings{conn})
			if err != nil || !antigravityCaptureSelected(current) {
				return false, err
			}
			state, err := readAntigravityCaptureState(ctx, conn)
			if err != nil {
				return false, err
			}
			if mirrored, ok := g.layout().readEpoch(held.dir); !ok || mirrored != state.Generation {
				return false, ErrQuotaDeliveryUnavailable
			}
			var changed bool
			var next = state.Generation
			var keyID string
			if route != "" {
				changed, next, err = applyAntigravityBlockedRoute(ctx, conn, state, route, time.Now().UTC())
			} else {
				changed, next, keyID, err = applyAntigravityFrame(ctx, conn, state, *stamp, at, entry.personalRoute, frame, parseErr, held.dir, pending)
			}
			if err != nil || !changed || !checkNative(current) {
				return false, err
			}
			if keyID != "" {
				key, err := readIdentityKey(held.dir, antigravityIdentityKeyName)
				if err != nil || antigravityKeyID(key) != keyID {
					return false, err
				}
			}
			if next != state.Generation {
				if err := g.publish(held, next); err != nil {
					return false, err
				}
			}
			return true, nil
		})
		return err
	})
	return out, err
}

func antigravityCaptureSelected(settings Settings) bool {
	return settings.ProbeEnabled && settings.ClientEnabled(ClientAntigravity) && settings.AntigravityStatusLineConsent
}

type antigravityCaptureSettings struct{ quotaSQL }

func (s antigravityCaptureSettings) Setting(ctx context.Context, key string) (string, bool, error) {
	var value string
	err := s.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return value, err == nil, err
}

type antigravityCaptureState struct {
	ClaudeContext
	baseline             identityBaseline
	identityAt, framesAt time.Time
	creditsObserved      bool
	failureAt            time.Time
	failure              Reason
	identity             IdentityState
}

func (s antigravityCaptureState) signedOut() bool {
	return s.identity == IdentitySignedOut || s.Invalidation == InvalidatedSignedOut || s.failure == ReasonSignedOut
}

// carriesProvenAccount reports whether windows read without an account keep
// the one this generation's identity proved. The identity must be identified
// under the installation's current key, and the client must not be signed out.
func (s antigravityCaptureState) carriesProvenAccount(localKeyID string, signedOut bool) bool {
	return !signedOut && s.identity == IdentityIdentified && s.baseline.correlation != "" &&
		localKeyID != "" && s.baseline.keyID == localKeyID
}

func readAntigravityCaptureState(ctx context.Context, conn quotaSQL) (antigravityCaptureState, error) {
	contextState, _, err := readClientQuotaContext(ctx, conn, ClientAntigravity)
	s := antigravityCaptureState{ClaudeContext: contextState}
	if err != nil {
		return s, err
	}
	var observed, failure string
	err = conn.QueryRowContext(ctx, `SELECT observed_at,credits_observed_at<>'',failure_observed_at,failure FROM quota_envelopes_v2 WHERE client='antigravity'`).
		Scan(&observed, &s.creditsObserved, &failure, &s.failure)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return s, err
	}
	if s.framesAt, err = parseOptionalQuotaTime(observed); err != nil {
		return s, err
	}
	if s.failureAt, err = parseOptionalQuotaTime(failure); err != nil {
		return s, err
	}
	var identityAt string
	err = conn.QueryRowContext(ctx, `SELECT baseline_kind,baseline_correlation,baseline_key_id,baseline_observed_at,success_state
		FROM quota_identities WHERE client='antigravity'`).Scan(&s.baseline.kind, &s.baseline.correlation, &s.baseline.keyID, &identityAt, &s.identity)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return s, err
	}
	s.identityAt, err = parseOptionalQuotaTime(identityAt)
	return s, err
}

func applyAntigravityBlockedRoute(ctx context.Context, conn quotaSQL, s antigravityCaptureState, route Reason, at time.Time) (bool, Generation, error) {
	next := s.Generation
	if route == ReasonNonSubscription || route == ReasonRouteConflict {
		var hasSamples bool
		if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM quota_antigravity_samples)`).Scan(&hasSamples); err != nil {
			return false, next, err
		}
		if s.baseline.kind == "subscription" || !s.framesAt.IsZero() || s.creditsObserved || hasSamples {
			next++
			if err := invalidateAntigravity(ctx, conn, next, at, InvalidatedNonSubscription, !s.framesAt.IsZero() || s.Invalidation != ""); err != nil {
				return false, next, err
			}
		}
	}
	result, err := conn.ExecContext(ctx, `INSERT INTO quota_envelopes_v2(client,capture_gate,applicable_reason)
		VALUES('antigravity','blocked',?) ON CONFLICT(client) DO UPDATE SET
		capture_gate='blocked',capture_open_boot='',capture_open_mono=0,confirmed_generation=-1,applicable_reason=excluded.applicable_reason
		WHERE capture_gate<>'blocked' OR applicable_reason<>excluded.applicable_reason`, route)
	if err != nil {
		return false, next, err
	}
	rows, err := result.RowsAffected()
	return rows != 0 || next != s.Generation, next, err
}

func applyAntigravityFrame(ctx context.Context, conn quotaSQL, s antigravityCaptureState, stamp BootStamp, at time.Time, personalAtEntry bool, frame antigravityStatusLineV1, parseErr error, dir int, pending SampleUsagePending) (bool, Generation, string, error) {
	gen := s.Generation
	sameBoot := s.OpenedAt.Boot == stamp.Boot
	if sameBoot && stamp.Mono <= s.OpenedAt.Mono || !s.InvalidatedAt.IsZero() && !at.After(s.InvalidatedAt) {
		return false, gen, "", nil
	}
	open := s.Gate == CaptureOpen && sameBoot && s.ConfirmedGeneration == gen
	// Route recovery can happen without a capture persisting the pause.
	// A frame from that pause may only rearm a closed gate with an existing key.
	if !personalAtEntry && open {
		return false, gen, "", nil
	}
	key, keyErr := readIdentityKey(dir, antigravityIdentityKeyName)
	if errors.Is(keyErr, unix.ENOENT) {
		if !personalAtEntry {
			return false, gen, "", nil
		}
		if frame.email != "" && at.After(s.identityAt) && at.After(s.framesAt) {
			if err := createIdentityKey(dir, antigravityIdentityKeyName); err != nil {
				return false, gen, "", err
			}
			key, keyErr = readIdentityKey(dir, antigravityIdentityKeyName)
		}
	}
	var keyID, correlation string
	if keyErr == nil {
		keyID = antigravityKeyID(key)
		if frame.email != "" {
			correlation = antigravityIdentityMAC(key, "email\x00"+strings.ToLower(frame.email))
		}
	} else if s.baseline.keyID != "" || frame.email != "" || !errors.Is(keyErr, unix.ENOENT) {
		return false, gen, "", keyErr
	}
	reopenGate := func() (bool, Generation, string, error) {
		fresh, found := refreshBootStamp()
		if !found || fresh.Boot != stamp.Boot || fresh.Mono < stamp.Mono {
			return false, gen, keyID, nil
		}
		err := setAntigravityCaptureGate(ctx, conn, true, fresh)
		return err == nil, gen, keyID, err
	}
	// A frame can rearm a closed gate. Account changes require an entry
	// captured after the new watermark.
	if !open {
		if correlation == "" {
			return false, gen, keyID, nil
		}
		return reopenGate()
	}
	var invalidation ContextInvalidation
	if s.baseline.keyID != "" && s.baseline.keyID != keyID {
		invalidation = InvalidatedIdentityKeyReset
	} else if correlation != "" && s.baseline.correlation != "" && correlation != s.baseline.correlation {
		invalidation = InvalidatedContextChanged
	}
	if invalidation != "" {
		if !at.After(s.identityAt) || !at.After(s.framesAt) {
			return false, gen, keyID, nil
		}
		gen++
		if err := invalidateAntigravity(ctx, conn, gen, at, invalidation, !s.framesAt.IsZero() || s.Invalidation != ""); err != nil {
			return false, gen, keyID, err
		}
	}
	identityChanged := correlation != "" && at.After(s.identityAt)
	if identityChanged {
		// A rejected name is stored as rejected, as for the other clients.
		plan := ""
		if frame.plan != (planField{}) {
			var err error
			if plan, err = encodePlanSources(PlanSourceAntigravityStatusLine, PlanSources{planTier: frame.plan}); err != nil {
				return false, gen, keyID, err
			}
		}
		if err := writeAntigravityIdentity(ctx, conn, at, frame.maskedEmail, correlation, keyID, PlanSourceAntigravityStatusLine, plan); err != nil {
			return false, gen, keyID, err
		}
	}
	if invalidation != "" {
		return reopenGate()
	}
	evidence := 0
	if correlation != "" && (identityChanged || correlation == s.baseline.correlation && keyID == s.baseline.keyID) {
		evidence = 1
	}
	// A frame without an e-mail keeps the account proven for this generation,
	// as a usage read does; samples still need evidence of their own.
	windowEvidence := evidence
	if correlation == "" && s.carriesProvenAccount(keyID, s.signedOut()) {
		windowEvidence = 1
	}
	var sample *antigravitySampleObservation
	if frame.conversationID != "" && parseErr == nil {
		sample = &antigravitySampleObservation{
			source: SourceAntigravityStatusLine, sessionID: frame.conversationID, stamp: stamp,
			from: at, to: at, observedAt: at, pending: pending,
		}
		if evidence == 1 {
			sample.accountDigest, sample.keyID = correlation, keyID
		}
	}
	changed, err := writeAntigravityFrame(ctx, conn, s, at, frame.windows, parseErr, windowEvidence, sample)
	return changed || identityChanged, gen, keyID, err
}

func writeAntigravityFrame(ctx context.Context, conn quotaSQL, s antigravityCaptureState, at time.Time, windows []Observation, parseErr error, evidence int, sample *antigravitySampleObservation) (bool, error) {
	reason := ReasonNotReported
	if parseErr != nil {
		reason = ReasonParseFailed
	}
	changed, _, err := writeAntigravityReading(ctx, conn, s, at, SourceAntigravityStatusLine, windows, reason, evidence, sample)
	return changed, err
}

func writeAntigravityReading(ctx context.Context, conn quotaSQL, s antigravityCaptureState, at time.Time, source Source, windows []Observation, reason Reason, evidence int, sample *antigravitySampleObservation) (changed, published bool, err error) {
	written, err := writeAntigravityWindows(ctx, conn, s.Generation, windows, evidence)
	if err != nil {
		return false, false, err
	}
	for _, write := range written {
		published = published || !write.window.Disabled
	}
	// A window can carry reset evidence even without a sample endpoint.
	if err := publishAntigravitySample(ctx, conn, s, written, sample); err != nil {
		return false, false, err
	}
	accepted := len(written) != 0
	if published && (at.After(s.framesAt) || at.Equal(s.framesAt) && source == SourceAntigravityQuota) {
		if _, err := conn.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET applicable=1,applicable_reason='',source=?,observed_at=?
			WHERE client='antigravity'`, source, timeValue(at)); err != nil {
			return false, false, err
		}
	}
	if published {
		newer := at.After(s.failureAt)
		_, err := conn.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET invalidated_at='',invalidated_reason='',
			failure=CASE WHEN ? THEN '' ELSE failure END,failure_detail=CASE WHEN ? THEN '' ELSE failure_detail END,
			failure_at=CASE WHEN ? THEN '' ELSE failure_at END,backoff_until=CASE WHEN ? THEN '' ELSE backoff_until END,
			failure_observed_at=CASE WHEN ? THEN '' ELSE failure_observed_at END WHERE client='antigravity'`,
			newer, newer, newer, newer, newer)
		return true, true, err
	}
	if (len(windows) == 0 || accepted) && at.After(s.framesAt) && at.After(s.failureAt) && s.Invalidation == "" {
		detail := FailureDetail("")
		if reason == ReasonParseFailed {
			detail = DetailShapeInvalid
		}
		_, err := conn.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET failure=?,failure_detail=?,failure_observed_at=?
			WHERE client='antigravity'`, reason, detail, timeValue(at))
		return true, false, err
	}
	return accepted, false, nil
}

type antigravityWindowPosition struct {
	key   string
	order int
}

type antigravityWindowWrite struct {
	window Observation
	reset  time.Time
}

func readAntigravityWindowPositions(ctx context.Context, conn quotaSQL, generation Generation) ([]antigravityWindowPosition, error) {
	rows, err := conn.QueryContext(ctx, `SELECT window_key, vendor_order FROM quota_windows_v2
		WHERE client='antigravity' AND account_id='' AND context_generation=? ORDER BY vendor_order, window_key`, generation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var positions []antigravityWindowPosition
	for rows.Next() {
		var position antigravityWindowPosition
		if err := rows.Scan(&position.key, &position.order); err != nil {
			return nil, err
		}
		positions = append(positions, position)
	}
	return positions, rows.Err()
}

func writeAntigravityWindows(ctx context.Context, conn quotaSQL, generation Generation, windows []Observation, evidence int) ([]antigravityWindowWrite, error) {
	if len(windows) == 0 {
		return nil, nil
	}
	positions, err := readAntigravityWindowPositions(ctx, conn, generation)
	if err != nil {
		return nil, err
	}
	orders := make(map[string]int, len(positions))
	for _, position := range positions {
		orders[position.key] = position.order
	}
	firstAppend := 0
	if len(positions) > 0 {
		firstAppend = min(positions[len(positions)-1].order, math.MaxInt-len(windows)) + 1
	}
	keys := make([]string, 0, len(windows))
	written := make(map[string]bool, len(windows))
	var writes []antigravityWindowWrite
	for _, window := range windows {
		order, found := orders[window.WindowKey]
		if !found {
			order = firstAppend + (len(orders) - len(positions))
		}
		window.VendorOrder = order
		if !window.Disabled {
			window.AccountEvidence = evidence
		}
		ok, _, reset, err := writeQuotaWindow(ctx, conn, window, generation, 0)
		if err != nil {
			return nil, err
		}
		if ok {
			keys = append(keys, window.WindowKey)
			written[window.WindowKey] = true
			orders[window.WindowKey] = order
			writes = append(writes, antigravityWindowWrite{window, reset})
		}
	}
	if len(keys) == 0 {
		return nil, nil
	}
	// Fill the previous slots of accepted windows in frame order. Any extra
	// accepted keys follow those slots and all unchanged windows.
	next := 0
	for i, position := range positions {
		if written[position.key] {
			positions[i].key = keys[next]
			next++
		}
	}
	for i, key := range keys[next:] {
		positions = append(positions, antigravityWindowPosition{key: key, order: firstAppend + i})
	}
	return writes, publishAntigravityWindowOrder(ctx, conn, generation, positions, orders)
}

func publishAntigravityWindowOrder(ctx context.Context, conn quotaSQL, generation Generation, positions []antigravityWindowPosition, orders map[string]int) error {
	// Old ties or exhausted ordinal space can prevent the assigned positions
	// from expressing this order. In that case use consecutive ordinals.
	dense := false
	for i := 1; i < len(positions); i++ {
		a, b := positions[i-1], positions[i]
		if a.order > b.order || a.order == b.order && a.key > b.key {
			dense = true
			break
		}
	}
	for i, position := range positions {
		order := position.order
		if dense {
			order = i
		}
		if orders[position.key] == order {
			continue
		}
		if _, err := conn.ExecContext(ctx, `UPDATE quota_windows_v2 SET vendor_order=?
			WHERE client='antigravity' AND account_id='' AND context_generation=? AND window_key=?`, order, generation, position.key); err != nil {
			return err
		}
	}
	return nil
}

func setAntigravityCaptureGate(ctx context.Context, conn quotaSQL, open bool, stamp BootStamp) error {
	gate := CaptureBlocked
	if open {
		gate = CaptureOpen
	}
	_, err := conn.ExecContext(ctx, `INSERT INTO quota_envelopes_v2(client,capture_gate,capture_open_boot,capture_open_mono,confirmed_generation)
		VALUES('antigravity',?,?,?,?) ON CONFLICT(client) DO UPDATE SET
		capture_gate=excluded.capture_gate,capture_open_boot=excluded.capture_open_boot,capture_open_mono=excluded.capture_open_mono,
		confirmed_generation=CASE WHEN excluded.capture_gate='open' THEN context_generation ELSE -1 END,
		applicable_reason=CASE WHEN excluded.capture_gate='open' THEN '' ELSE applicable_reason END`,
		gate, stamp.Boot, stamp.Mono, boolToInt(open)-1)
	return err
}

func writeAntigravityIdentity(ctx context.Context, conn quotaSQL, at time.Time, masked, correlation, keyID string, source PlanSource, plan string) error {
	_, err := conn.ExecContext(ctx, `INSERT INTO quota_identities(client,attempted_at,success_state,success_observed_at,account_kind,
		email_masked,identity_source,baseline_kind,baseline_correlation,baseline_key_id,baseline_observed_at,plan_sources_json)
		VALUES('antigravity',?,'identified',?,'subscription',?,?,'subscription',?,?,?,?)
		ON CONFLICT(client) DO UPDATE SET attempted_at=excluded.attempted_at,success_state=excluded.success_state,
		success_observed_at=excluded.success_observed_at,account_kind=excluded.account_kind,email_masked=excluded.email_masked,
		identity_source=excluded.identity_source,baseline_kind=excluded.baseline_kind,baseline_correlation=excluded.baseline_correlation,
		baseline_key_id=excluded.baseline_key_id,baseline_observed_at=excluded.baseline_observed_at,association='',association_cycle_seq=0,
		plan_sources_json=excluded.plan_sources_json`,
		timeValue(at), timeValue(at), masked, source, correlation, keyID, timeValue(at), plan)
	return err
}

func invalidateAntigravity(ctx context.Context, conn quotaSQL, next Generation, at time.Time, reason ContextInvalidation, hadQuota bool) error {
	if err := recordAntigravitySampleInvalidation(ctx, conn, next, reason); err != nil {
		return err
	}
	samples, err := conn.ExecContext(ctx, "DELETE FROM quota_antigravity_samples")
	if err != nil {
		return err
	}
	if n, err := samples.RowsAffected(); err != nil {
		return err
	} else if n > 0 && reason == InvalidatedContextChanged {
		hadQuota = true
	}
	for _, statement := range []string{
		"DELETE FROM quota_windows_v2 WHERE client='antigravity'",
		"DELETE FROM quota_alert_notices_v2 WHERE client='antigravity'",
		"DELETE FROM quota_identities WHERE client='antigravity'",
	} {
		if _, err := conn.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	var invalidatedAt string
	if hadQuota {
		invalidatedAt = timeValue(at)
	} else {
		reason = ""
	}
	_, err = conn.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET context_generation=?,invalidated_at=?,invalidated_reason=?,
		applicable=?,applicable_reason='',capture_gate='blocked',confirmed_generation=-1,capture_open_boot='',capture_open_mono=0,
		account_id='',source='',observed_at='',cycle_seq=0,failure='',failure_at='',backoff_until='',failure_observed_at='',failure_detail='',
		plan='',plan_reason='',plan_unsafe=0,reset_allowance_reason='',reset_total=0,reset_total_reason='',reset_remaining=0,
		reset_has_remaining=0,reset_credits_json='[]',billing_balance=0,billing_has_balance=0,credits_observed_at='',credits_account_evidence=0
		WHERE client='antigravity'`, next, invalidatedAt, reason, boolToInt(hadQuota))
	return err
}
