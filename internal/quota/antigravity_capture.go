package quota

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"slices"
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
	// suspended holds the readings of a paused route. Until an identity is
	// established again, baseline is the account and key they were read under,
	// and resuming is set.
	suspended suspendedDisplay
	resuming  bool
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
	if s.identityAt, err = parseOptionalQuotaTime(identityAt); err != nil {
		return s, err
	}
	if s.suspended, err = loadSuspendedDisplay(ctx, conn, ClientAntigravity, s.Generation); err != nil {
		return s, err
	}
	if s.baseline.correlation == "" && s.baseline.keyID == "" {
		s.baseline.correlation, s.baseline.keyID = s.suspended.baseline.correlation, s.suspended.baseline.keyID
		s.resuming = s.baseline.keyID != ""
	}
	return s, nil
}

// suspendAntigravity saves the readings a non-personal route is about to
// clear, with the account and key they were read under. They are kept apart
// from the stored windows for good: only DesktopRetention overlays them after
// the route returns, so sampling, alerts, the planned read and the quota
// command keep working from admitted observations alone. Readings saved by an
// earlier pause and not reported since move on with the new ones. The saved
// list is in display order, and a disabled window keeps its slot there without
// any figure, so that it returns to the same place when it is enabled again.
func suspendAntigravity(ctx context.Context, conn quotaSQL, s antigravityCaptureState, next Generation) error {
	if err := suspendDisplay(ctx, conn, ClientAntigravity, s.Generation, next, s.baseline); err != nil {
		return err
	}
	saved, err := loadSuspendedDisplay(ctx, conn, ClientAntigravity, next)
	if err != nil {
		return err
	}
	stored, err := readAntigravityWindowPositions(ctx, conn, s.Generation)
	if err != nil {
		return err
	}
	// Without a reading to save, a stored window is disabled.
	reported := make(map[string]suspendedWindow, len(stored))
	for _, w := range stored {
		reported[w.key] = suspendedWindow{Window: Window{WindowKey: w.key, Disabled: true}}
	}
	for _, w := range saved.windows {
		reported[w.Window.WindowKey] = w
	}
	windows := make([]suspendedWindow, 0, len(stored)+len(s.suspended.windows))
	for _, w := range s.suspended.windows {
		if newer, ok := reported[w.Window.WindowKey]; ok {
			delete(reported, w.Window.WindowKey)
			w = newer
		}
		windows = append(windows, w)
	}
	for _, position := range stored {
		if w, ok := reported[position.key]; ok {
			windows = append(windows, w)
		}
	}
	baseline := s.baseline
	if !hasSavedReading(windows) {
		baseline = identityBaseline{}
	}
	return storeSuspendedWindows(ctx, conn, s.Generation, next, baseline, windows)
}

func hasSavedReading(windows []suspendedWindow) bool {
	return slices.ContainsFunc(windows, func(w suspendedWindow) bool { return !w.Window.Disabled })
}

// orderSuspended keeps the display order while a resumed route is reported in
// parts. The stored windows start empty then, so their own order does not know
// the readings still saved. As for any partial frame, the accepted keys fill
// their previous slots in frame order and extra keys follow all others. A key
// without a saved reading only holds its slot.
func orderSuspended(windows []suspendedWindow, written []antigravityWindowWrite) []suspendedWindow {
	byKey := make(map[string]suspendedWindow, len(windows))
	for _, w := range windows {
		byKey[w.Window.WindowKey] = w
	}
	accepted := make(map[string]bool, len(written))
	frame := make([]suspendedWindow, 0, len(written))
	for _, write := range written {
		key := write.window.WindowKey
		if accepted[key] {
			continue
		}
		w, ok := byKey[key]
		if !ok {
			w.Window.WindowKey = key
		}
		accepted[key] = true
		frame = append(frame, w)
	}
	ordered := make([]suspendedWindow, 0, len(windows)+len(frame))
	for _, w := range windows {
		if accepted[w.Window.WindowKey] {
			w, frame = frame[0], frame[1:]
		}
		ordered = append(ordered, w)
	}
	return append(ordered, frame...)
}

// overlaySuspended merges the saved readings into the stored windows in the
// saved display order. A window stored since the pause, including a disabled
// one, replaces its saved reading.
func overlaySuspended(saved []suspendedWindow, stored []Window, bindings map[string]windowBinding, entries map[string]observationEvidence) []Window {
	rows := make(map[string]Window, len(stored))
	for _, w := range stored {
		rows[w.WindowKey] = w
	}
	windows := make([]Window, 0, len(saved)+len(stored))
	for _, w := range saved {
		key := w.Window.WindowKey
		if row, ok := rows[key]; ok {
			windows = append(windows, row)
			delete(rows, key)
			continue
		}
		windows = append(windows, w.Window)
		bindings[key] = windowBinding{seq: w.Seq, plan: w.Plan}
		if w.Evidence.Client != "" {
			entries[key] = w.Evidence
		}
	}
	for _, w := range stored {
		if _, ok := rows[w.WindowKey]; ok {
			windows = append(windows, w)
		}
	}
	return windows
}

// bindSuspendedFailure keeps the complete clock of a failed read with the
// saved readings, as bindRetentionFailure does with the stored windows. Right
// after a route returns there is no stored window to carry it.
func bindSuspendedFailure(ctx context.Context, conn quotaSQL, s antigravityCaptureState, failure ObservationClock) error {
	if len(s.suspended.windows) == 0 {
		return nil
	}
	var epoch int64
	if err := conn.QueryRowContext(ctx, "SELECT epoch FROM derived_snapshot_generation WHERE singleton=1").Scan(&epoch); err != nil {
		return err
	}
	changed := false
	for i := range s.suspended.windows {
		w := &s.suspended.windows[i]
		if w.Evidence.Client == "" {
			w.Evidence = observationEvidence{Epoch: epoch, Client: ClientAntigravity, Generation: s.Generation, Key: w.Window.WindowKey, Cycle: w.Seq}
		}
		changed = w.Evidence.bindFailure(failure) || changed
	}
	if !changed {
		return nil
	}
	saved := s.suspended
	return storeSuspendedWindows(ctx, conn, saved.generation, saved.successor, saved.baseline, saved.windows)
}

// carrySuspendedFailure orders the windows just written after a failure that
// only the saved readings know the complete clock of. The envelope still holds
// that failure here, without its boot stamp.
func carrySuspendedFailure(ctx context.Context, conn quotaSQL, s antigravityCaptureState, written []antigravityWindowWrite) error {
	saved := make(map[string]observationEvidence, len(s.suspended.windows))
	var epoch int64
	for _, w := range s.suspended.windows {
		if w.Evidence.Client != "" {
			saved[w.Window.WindowKey], epoch = w.Evidence, w.Evidence.Epoch
		}
	}
	failure, _ := failureBoundary(saved, epoch, ClientAntigravity)
	if !failure.valid() {
		return nil
	}
	entries, err := retentionEntries(ctx, conn, ClientAntigravity, s.Generation)
	if err != nil {
		return err
	}
	if err := addUnclassifiedEntries(ctx, conn, ClientAntigravity, s.Generation, entries); err != nil {
		return err
	}
	for _, write := range written {
		e, ok := entries[write.window.WindowKey]
		if !ok || e.Boundary.valid() || e.Boundary.Wall.After(failure.Wall) {
			continue
		}
		if e.Kind == "" {
			e.Boundary = failure
		} else if err := e.orderAfterFailure(ctx, conn, failure); err != nil {
			return err
		}
		if err := storeEvidence(ctx, conn, e); err != nil {
			return err
		}
	}
	return nil
}

func storeSuspendedWindows(ctx context.Context, conn quotaSQL, generation, successor Generation, baseline identityBaseline, windows []suspendedWindow) error {
	if len(windows) == 0 {
		return nil
	}
	raw, err := json.Marshal(windows)
	if err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, `INSERT INTO quota_display_state(client,epoch,generation,successor_generation,baseline_correlation,baseline_key_id,suspended_windows)
		VALUES('antigravity',(SELECT epoch FROM derived_snapshot_generation WHERE singleton=1),?,?,?,?,?)
		ON CONFLICT(client) DO UPDATE SET epoch=excluded.epoch,generation=excluded.generation,successor_generation=excluded.successor_generation,
		baseline_correlation=excluded.baseline_correlation,baseline_key_id=excluded.baseline_key_id,suspended_windows=excluded.suspended_windows`,
		generation, successor, baseline.correlation, baseline.keyID, string(raw))
	return err
}

// replanSuspended applies an interval changed while readings were saved. As
// for stored windows, the new plan never starts before the change takes
// effect, and a plan already missed by a whole round stays missed.
func replanSuspended(ctx context.Context, conn quotaSQL, s antigravityCaptureState, interval time.Duration, at time.Time) (bool, error) {
	changed := false
	for i := range s.suspended.windows {
		w := &s.suspended.windows[i]
		if w.Plan.ExpectedUpdateAt.IsZero() || w.Plan.Interval == interval || !at.Before(w.Plan.ExpectedUpdateAt.Add(w.Plan.Interval)) {
			continue
		}
		w.Plan = displayPlan{w.Window.ObservedAt.Add(interval), interval}
		if at.After(w.Plan.ExpectedUpdateAt) {
			w.Plan.ExpectedUpdateAt = at.UTC()
		}
		changed = true
	}
	if !changed {
		return false, nil
	}
	saved := s.suspended
	return true, storeSuspendedWindows(ctx, conn, saved.generation, saved.successor, saved.baseline, saved.windows)
}

// resumedAntigravity returns the saved readings the desktop may show again. A
// writer must first have confirmed the personal route, which clears the
// envelope's route reason while the invalidation itself stays on record until
// a new observation is published. A route that cannot be read afterwards does
// not take that back: the envelope stays applicable until another route is
// proven.
func (r *SnapshotReader) resumedAntigravity(ctx context.Context, u UsageRecord) (suspendedDisplay, bool, error) {
	confirmed := u.Envelope.ApplicableReason == "" || u.Envelope.ApplicableReason == ReasonRouteUnknown && u.Envelope.Applicable
	if r.version.Schema < store.QuotaRetentionSchemaVersion || !confirmed ||
		u.Antigravity.Invalidation != "" && u.Antigravity.Invalidation != InvalidatedNonSubscription {
		return suspendedDisplay{}, false, nil
	}
	saved, err := loadSuspendedDisplay(ctx, r.tx, ClientAntigravity, u.Antigravity.Generation)
	// Slots of disabled windows alone bring nothing back. They only order the
	// windows published since.
	resumed := hasSavedReading(saved.windows) || len(saved.windows) > 0 && u.Antigravity.Invalidation == ""
	return saved, err == nil && resumed, err
}

// AntigravityResumed reports whether DesktopRetention shows readings from
// before a paused route.
func (r *SnapshotReader) AntigravityResumed(ctx context.Context, u UsageRecord) (bool, error) {
	_, resumed, err := r.resumedAntigravity(ctx, u)
	return resumed, err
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
			if err := suspendAntigravity(ctx, conn, s, next); err != nil {
				return false, next, err
			}
			if err := invalidateAntigravity(ctx, conn, next, at, InvalidatedNonSubscription, !s.framesAt.IsZero() || s.Invalidation != ""); err != nil {
				return false, next, err
			}
		}
	}
	result, err := conn.ExecContext(ctx, `INSERT INTO quota_envelopes_v2(client,capture_gate,applicable_reason)
		VALUES('antigravity','blocked',?) ON CONFLICT(client) DO UPDATE SET
		capture_gate='blocked',capture_open_boot='',capture_open_mono=0,confirmed_generation=-1,applicable_reason=excluded.applicable_reason,
		applicable=applicable AND excluded.applicable_reason=?
		WHERE capture_gate<>'blocked' OR applicable_reason<>excluded.applicable_reason`, route, ReasonRouteUnknown)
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
	if !open && correlation == "" {
		return false, gen, keyID, nil
	}
	var invalidation ContextInvalidation
	if s.baseline.keyID != "" && s.baseline.keyID != keyID {
		invalidation = InvalidatedIdentityKeyReset
	} else if correlation != "" && s.baseline.correlation != "" && correlation != s.baseline.correlation {
		invalidation = InvalidatedContextChanged
	}
	// A frame can rearm a closed gate. Account changes require an entry
	// captured after the new watermark. The exception is the first personal
	// frame after a paused route: saved readings of another account or key
	// must not stay visible while the next frame is awaited.
	if !open && !(invalidation != "" && s.resuming && personalAtEntry) {
		return reopenGate()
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
	kind := anonymousEvidence
	if evidence == 1 {
		kind = directEvidence
	} else if correlation == "" && s.carriesProvenAccount(keyID, s.signedOut()) {
		kind = inheritedEvidence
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
	changed, err := writeAntigravityFrame(ctx, conn, s, ObservationClock{at, stamp}, frame.windows, parseErr, kind, sample)
	return changed || identityChanged, gen, keyID, err
}

func writeAntigravityFrame(ctx context.Context, conn quotaSQL, s antigravityCaptureState, receipt ObservationClock, windows []Observation, parseErr error, kind evidenceKind, sample *antigravitySampleObservation) (bool, error) {
	reason := ReasonNotReported
	if parseErr != nil {
		reason = ReasonParseFailed
	}
	changed, _, err := writeAntigravityReading(ctx, conn, s, receipt, SourceAntigravityStatusLine, windows, reason, kind, sample)
	return changed, err
}

func writeAntigravityReading(ctx context.Context, conn quotaSQL, s antigravityCaptureState, receipt ObservationClock, source Source, windows []Observation, reason Reason, kind evidenceKind, sample *antigravitySampleObservation) (changed, published bool, err error) {
	at := receipt.Wall
	written, err := writeAntigravityWindows(ctx, conn, s.Generation, windows, receipt, kind)
	if err != nil {
		return false, false, err
	}
	for _, write := range written {
		published = published || !write.window.Disabled
	}
	if saved := s.suspended; len(saved.windows) > 0 && len(written) > 0 {
		s.suspended.windows = orderSuspended(saved.windows, written)
		if err := storeSuspendedWindows(ctx, conn, saved.generation, saved.successor, saved.baseline, s.suspended.windows); err != nil {
			return false, false, err
		}
		if err := carrySuspendedFailure(ctx, conn, s, written); err != nil {
			return false, false, err
		}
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
		if err := deferAntigravityPlans(ctx, conn, s, at); err != nil {
			return false, false, err
		}
		newer := at.After(s.failureAt)
		_, err := conn.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET invalidated_at='',invalidated_reason='',
			failure=CASE WHEN ? THEN '' ELSE failure END,failure_detail=CASE WHEN ? THEN '' ELSE failure_detail END,
			failure_at=CASE WHEN ? THEN '' ELSE failure_at END,backoff_until=CASE WHEN ? THEN '' ELSE backoff_until END,
			failure_observed_at=CASE WHEN ? THEN '' ELSE failure_observed_at END WHERE client='antigravity'`,
			newer, newer, newer, newer, newer)
		return true, true, err
	}
	if (len(windows) == 0 || accepted) && at.After(s.framesAt) && at.After(s.failureAt) &&
		(s.Invalidation == "" || s.Invalidation == InvalidatedNonSubscription && hasSavedReading(s.suspended.windows)) {
		detail := FailureDetail("")
		if reason == ReasonParseFailed {
			detail = DetailShapeInvalid
		}
		if err := bindRetentionFailure(ctx, conn, ClientAntigravity, s.Generation, receipt); err != nil {
			return false, false, err
		}
		if err := bindSuspendedFailure(ctx, conn, s, receipt); err != nil {
			return false, false, err
		}
		_, err := conn.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET failure=?,failure_detail=?,failure_observed_at=?
			WHERE client='antigravity'`, reason, detail, timeValue(at))
		return true, false, err
	}
	return accepted, false, nil
}

// antigravityEvidence classifies one admitted reading for the desktop. The
// account is attached only while the identity that proves it is still current
// at the receipt; after that the reading is stored as anonymous.
func antigravityEvidence(ctx context.Context, conn quotaSQL, receipt ObservationClock, kind evidenceKind) (*windowEvidence, error) {
	interval, err := retentionInterval(ctx, conn)
	if err != nil {
		return nil, err
	}
	evidence := &windowEvidence{Kind: anonymousEvidence, Receipt: receipt, Interval: interval}
	if kind == anonymousEvidence {
		return evidence, nil
	}
	proof, err := readRetentionProof(ctx, conn, ClientAntigravity, interval)
	if err != nil {
		return nil, err
	}
	if proof.current(receipt.Wall) {
		evidence.Kind, evidence.Proof = kind, proof
	}
	return evidence, nil
}

// deferAntigravityPlans follows the planned read, which waits one interval
// after the newest window. A window this reading did not report keeps its own
// reading time. A plan already missed by a whole round is left as missed.
func deferAntigravityPlans(ctx context.Context, conn quotaSQL, s antigravityCaptureState, at time.Time) error {
	later := func(plan displayPlan) (time.Time, bool) {
		next := at.Add(plan.Interval)
		return next, at.Before(plan.ExpectedUpdateAt.Add(plan.Interval)) && next.After(plan.ExpectedUpdateAt)
	}
	rows, err := conn.QueryContext(ctx, `SELECT window_key,expected_update_at,effective_interval_seconds FROM quota_windows_v2
		WHERE client='antigravity' AND account_id='' AND context_generation=? AND disabled=0 AND expected_update_at IS NOT NULL`, s.Generation)
	if err != nil {
		return err
	}
	defer rows.Close()
	deferred := map[string]time.Time{}
	for rows.Next() {
		var key, text string
		var seconds int64
		if err := rows.Scan(&key, &text, &seconds); err != nil {
			return err
		}
		due, err := time.Parse(timeLayout, text)
		if err != nil {
			return err
		}
		if next, ok := later(displayPlan{due, time.Duration(seconds) * time.Second}); ok {
			deferred[key] = next
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for key, due := range deferred {
		if _, err := conn.ExecContext(ctx, `UPDATE quota_windows_v2 SET expected_update_at=?
			WHERE client='antigravity' AND account_id='' AND context_generation=? AND window_key=?`, timeValue(due), s.Generation, key); err != nil {
			return err
		}
	}
	changed := false
	for i := range s.suspended.windows {
		plan := &s.suspended.windows[i].Plan
		if next, ok := later(*plan); ok {
			plan.ExpectedUpdateAt, changed = next, true
		}
	}
	if !changed {
		return nil
	}
	saved := s.suspended
	return storeSuspendedWindows(ctx, conn, saved.generation, saved.successor, saved.baseline, saved.windows)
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

func writeAntigravityWindows(ctx context.Context, conn quotaSQL, generation Generation, windows []Observation, receipt ObservationClock, kind evidenceKind) ([]antigravityWindowWrite, error) {
	if len(windows) == 0 {
		return nil, nil
	}
	evidence, err := antigravityEvidence(ctx, conn, receipt, kind)
	if err != nil {
		return nil, err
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
		var proven *windowEvidence
		if !window.Disabled {
			window.AccountEvidence, proven = boolToInt(kind != anonymousEvidence), evidence
		}
		ok, _, reset, err := writeQuotaWindowWithEvidence(ctx, conn, window, generation, 0, proven)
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
		applicable=CASE WHEN excluded.capture_gate='open' THEN 1 ELSE applicable END,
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
	// A pause has already saved this generation's readings for its successor.
	// Anything saved for this generation itself is withdrawn with it.
	if err := clearSuspendedDisplay(ctx, conn, ClientAntigravity, next-1); err != nil {
		return err
	}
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
