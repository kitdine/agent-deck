package quota

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
)

// Rule 1. An observation is later than a failure when its ObservedAt is after
// the failure's wall time and its receipt order is proven:
//
//	failure stamp   proof
//	same boot       the receipt's monotonic clock is strictly greater
//	another boot    the failure was already committed when the observation was
//	                written: the writer took the receipt itself, and no process
//	                outlives its boot
//	missing         already committed likewise, and the observation is from a
//	                later refresh cycle or was received more than clockTolerance
//	                after the failure
//
// The last two depend on write order, so the writer records the verdict.
const clockTolerance = 2 * time.Second

// ObservationClock pairs the receipt wall time with a continuous nanosecond
// clock. Neither source timestamps nor revision changes establish a new boot.
type ObservationClock struct {
	Wall  time.Time
	Stamp BootStamp
}

func (c ObservationClock) valid() bool {
	return !c.Wall.IsZero() && c.Stamp.Boot != "" && c.Stamp.Mono >= 0
}

type evidenceKind string

const (
	directEvidence    evidenceKind = "direct"
	inheritedEvidence evidenceKind = "inherited"
	anonymousEvidence evidenceKind = "anonymous"
)

// Kept in the core only. Never send the comparison reference to a surface.
type retentionProof struct {
	Ref        string
	Generation Generation
	Seq        CycleSeq
	At, Until  time.Time
}

func (p retentionProof) current(at time.Time) bool {
	return p.Ref != "" && !at.Before(p.At) && !at.After(p.Until)
}

func readRetentionProof(ctx context.Context, q quotaSQL, client Client, interval time.Duration) (retentionProof, error) {
	var p retentionProof
	var key, correlation, at string
	err := q.QueryRowContext(ctx, `SELECT baseline_key_id,baseline_correlation,success_observed_at,success_cycle_seq,
 COALESCE((SELECT context_generation FROM quota_envelopes_v2 WHERE client=i.client),0)
 FROM quota_identities i WHERE client=? AND baseline_kind='subscription' AND success_state='identified'
 AND failure_cycle_seq<=success_cycle_seq AND (client='antigravity' OR success_cycle_seq>(SELECT revalidate_seq FROM quota_cycle WHERE singleton=1))`, client).Scan(&key, &correlation, &at, &p.Seq, &p.Generation)
	if errors.Is(err, sql.ErrNoRows) {
		return retentionProof{}, nil
	}
	if err != nil {
		return retentionProof{}, err
	}
	if key == "" || correlation == "" || at == "" {
		return retentionProof{}, nil
	}
	p.At, err = time.Parse(timeLayout, at)
	if err != nil {
		return retentionProof{}, err
	}
	p.Ref = key + ":" + correlation
	p.Until = p.At.Add(2 * interval)
	return p, nil
}

// The producer classifies an admitted frame, never reconstructing provenance
// from account_evidence. A nil evidence value is an unclassified legacy write.
type windowEvidence struct {
	Kind     evidenceKind
	Receipt  ObservationClock
	Interval time.Duration
	Proof    retentionProof
}

type observationEvidence struct {
	windowEvidence
	Epoch      int64
	Generation Generation
	Cycle      CycleSeq
	Client     Client
	Key        string
	Source     Source
	ObservedAt time.Time
	Minutes    int
	Reset      time.Time
	Boundary   ObservationClock
	Later      bool
}

func encodeWindowEvidence(ctx context.Context, q quotaSQL, o Observation, g Generation, seq CycleSeq, in *windowEvidence) (any, error) {
	if o.Client == ClientCodex && (seq == 0 || in == nil) {
		return nil, nil
	}
	version, err := readQuotaSchemaVersion(ctx, q)
	if err != nil || version < store.QuotaRetentionSchemaVersion {
		return nil, err
	}
	e := observationEvidence{Client: o.Client, Key: o.WindowKey, Source: o.Source, Generation: g, Cycle: seq, ObservedAt: o.ObservedAt, Minutes: o.WindowMinutes, Reset: o.ResetsAt}
	if in != nil {
		e.windowEvidence = *in
		valid := o.Client == ClientCodex && o.Source == SourceCodex && seq > 0
		if o.Client != ClientCodex {
			valid, err = admitWindowEvidence(ctx, q, o, g, &e.windowEvidence)
		}
		if err != nil {
			return nil, err
		}
		if !valid {
			e.windowEvidence = windowEvidence{}
		}
	}
	if err = q.QueryRowContext(ctx, "SELECT epoch FROM derived_snapshot_generation WHERE singleton=1").Scan(&e.Epoch); err != nil {
		return nil, err
	}
	prior, err := retentionEntries(ctx, q, o.Client, g)
	if err != nil {
		return nil, err
	}
	boundary, pending := failureBoundary(prior, e.Epoch, o.Client)
	if e.Kind == "" {
		// An unclassified overwrite may replace a reading, but cannot erase
		// the last copy of an outstanding failure in the same generation.
		if !pending && o.Client != ClientCodex {
			return nil, nil
		}
		e.Boundary = boundary
	} else if err = e.orderAfterFailure(ctx, q, boundary); err != nil {
		return nil, err
	}
	b, err := json.Marshal(e)
	return string(b), err
}

// orderAfterFailure applies rule 1 to an observation being written. The
// failure is read in the writing transaction, so it is already committed.
func (e *observationEvidence) orderAfterFailure(ctx context.Context, q quotaSQL, boundary ObservationClock) error {
	var failure, at string
	var cycle CycleSeq
	err := q.QueryRowContext(ctx, "SELECT failure,failure_observed_at,cycle_seq FROM quota_envelopes_v2 WHERE client=?", e.Client).Scan(&failure, &at, &cycle)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	laterCycle := false
	if failure != "" && at != "" {
		wall, err := time.Parse(timeLayout, at)
		if err != nil {
			return err
		}
		// No row existed to carry this failure's stamp.
		if wall.After(boundary.Wall) {
			boundary = ObservationClock{Wall: wall}
		}
		laterCycle = wall.Equal(boundary.Wall) && e.Cycle > cycle
	}
	if e.Client == ClientClaude && e.Generation > 0 && !boundary.valid() {
		// Before the first replacement, only suspended rows may know the
		// monotonic stamp. Record the verdict against that same boundary.
		saved, err := loadSuspendedDisplay(ctx, q, e.Client, e.Generation)
		if err != nil {
			return err
		}
		for _, sw := range saved.windows {
			b := sw.Evidence.Boundary
			if b.valid() && !b.Wall.Before(boundary.Wall) {
				boundary = b
			}
		}
	}
	if boundary.Wall.IsZero() {
		return nil
	}
	e.Boundary = boundary
	switch boundary.Stamp.Boot {
	case "":
		e.Later = laterCycle || e.Receipt.Wall.After(boundary.Wall.Add(clockTolerance))
	case e.Receipt.Stamp.Boot:
		e.Later = e.Receipt.after(boundary)
	default:
		e.Later = e.Receipt.valid() || laterCycle
	}
	e.Later = e.Later && e.ObservedAt.After(boundary.Wall)
	return nil
}

func admitWindowEvidence(ctx context.Context, q quotaSQL, o Observation, g Generation, in *windowEvidence) (bool, error) {
	if o.Disabled || !in.Receipt.valid() || o.ObservedAt.IsZero() || o.ObservedAt.After(in.Receipt.Wall) || in.Interval <= 0 {
		return false, nil
	}
	switch o.Client {
	case ClientCodex:
		if o.Source != SourceCodex {
			return false, nil
		}
	case ClientClaude:
		if o.Source != SourceClaudeProse && o.Source != SourceClaudeStatusLine && o.Source != SourceClaudeLocalCache {
			return false, nil
		}
		if o.Source == SourceClaudeLocalCache && in.Kind != directEvidence {
			return false, nil
		}
	case ClientAntigravity:
		if o.Source != SourceAntigravityQuota && o.Source != SourceAntigravityStatusLine {
			return false, nil
		}
	default:
		return false, nil
	}
	switch in.Kind {
	case anonymousEvidence:
		in.Proof = retentionProof{}
	case directEvidence, inheritedEvidence:
		if o.Source == SourceClaudeProse || in.Kind == inheritedEvidence && o.Client != ClientAntigravity {
			return false, nil
		}
		current, err := readRetentionProof(ctx, q, o.Client, in.Interval)
		if err != nil {
			return false, err
		}
		if !current.current(in.Receipt.Wall) || current.Generation != g || current.Ref != in.Proof.Ref || in.Proof.Generation != g || !in.Proof.current(in.Receipt.Wall) {
			return false, nil
		}
		if in.Kind == inheritedEvidence && !in.Proof.current(o.ObservedAt) {
			return false, nil
		}
	default:
		return false, nil
	}
	return true, nil
}

// failureBoundary returns the latest failure any row carries. It survives a
// cleared envelope, a partial replacement and a reboot. It is pending until
// every row is a proven later observation.
func failureBoundary(entries map[string]observationEvidence, epoch int64, client Client) (boundary ObservationClock, pending bool) {
	for _, e := range entries {
		b := e.Boundary

		if e.Epoch != epoch || b.Wall.IsZero() {
			continue
		}
		if b.Stamp.Boot != "" && b.Stamp.Boot == boundary.Stamp.Boot {
			if b.after(boundary) {
				boundary = b
			}
		} else if b.Wall.After(boundary.Wall) || b.Wall.Equal(boundary.Wall) && b.valid() && !boundary.valid() {
			boundary = b
		}
	}
	if boundary.Wall.IsZero() {
		return boundary, false
	}
	if client == ClientClaude && (entries[ClaudeWindowFiveHour].Epoch != epoch || entries[ClaudeWindowSevenDay].Epoch != epoch) {
		return boundary, true
	}
	for _, e := range entries {
		if e.Epoch == epoch && (e.Kind == "" || !e.laterThan(boundary)) {
			return boundary, true
		}
	}
	return boundary, false
}

func (c ObservationClock) after(other ObservationClock) bool {
	return c.valid() && other.valid() && c.Stamp.Boot == other.Stamp.Boot && c.Stamp.Mono > other.Stamp.Mono
}

// laterThan is rule 1 for a stored row: the writer's verdict on this same
// failure, or the stamps alone.
func (e observationEvidence) laterThan(failure ObservationClock) bool {
	if e.Later && e.Boundary.Wall.Equal(failure.Wall) && e.Boundary.Stamp == failure.Stamp {
		return true
	}
	return e.Receipt.after(failure) && e.ObservedAt.After(failure.Wall)
}

func retentionEntries(ctx context.Context, q quotaSQL, client Client, g Generation) (map[string]observationEvidence, error) {
	rows, err := q.QueryContext(ctx, `SELECT window_key,cycle_seq,presentation_evidence FROM quota_windows_v2
 WHERE client=? AND context_generation=? AND disabled=0`, client, g)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := map[string]observationEvidence{}
	for rows.Next() {
		var key string
		var data sql.NullString
		var seq CycleSeq
		if err := rows.Scan(&key, &seq, &data); err != nil {
			return nil, err
		}
		if !data.Valid {
			continue
		}
		var e observationEvidence
		if err := json.Unmarshal([]byte(data.String), &e); err != nil {
			return nil, err
		}
		if e.Client != client || e.Generation != g || e.Key != key || e.Cycle != seq {
			return nil, errors.New("quota evidence does not belong to this window")
		}
		entries[key] = e
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}

func bindRetentionFailure(ctx context.Context, q quotaSQL, client Client, g Generation, boundary ObservationClock) error {
	v, err := readQuotaSchemaVersion(ctx, q)
	if err != nil || v < store.QuotaRetentionSchemaVersion {
		return err
	}
	entries, err := retentionEntries(ctx, q, client, g)
	if err != nil {
		return err
	}
	if err = addUnclassifiedEntries(ctx, q, client, g, entries); err != nil {
		return err
	}
	for _, e := range entries {
		if !e.bindFailure(boundary) {
			continue
		}
		if err = storeEvidence(ctx, q, e); err != nil {
			return err
		}
	}
	return nil
}

// bindFailure records a failure unless this evidence already carries it or a
// later one.
func (e *observationEvidence) bindFailure(boundary ObservationClock) bool {
	if e.Boundary.valid() && (e.Boundary.after(boundary) || e.Boundary.Stamp == boundary.Stamp) || e.Boundary.Stamp.Boot != boundary.Stamp.Boot && e.Boundary.Wall.After(boundary.Wall) {
		return false
	}
	e.Boundary, e.Later = boundary, false
	e.Later = e.laterThan(boundary)
	return true
}

// A row without evidence can still carry the failure, so that its stamp
// outlives the envelope. It stays unclassified.
func addUnclassifiedEntries(ctx context.Context, q quotaSQL, client Client, g Generation, entries map[string]observationEvidence) error {
	var epoch int64
	if err := q.QueryRowContext(ctx, "SELECT epoch FROM derived_snapshot_generation WHERE singleton=1").Scan(&epoch); err != nil {
		return err
	}
	rows, err := q.QueryContext(ctx, `SELECT window_key,cycle_seq FROM quota_windows_v2
 WHERE client=? AND context_generation=? AND disabled=0 AND presentation_evidence IS NULL`, client, g)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		e := observationEvidence{Epoch: epoch, Client: client, Generation: g}
		if err := rows.Scan(&e.Key, &e.Cycle); err != nil {
			return err
		}
		entries[e.Key] = e
	}
	return rows.Err()
}

func storeEvidence(ctx context.Context, q quotaSQL, e observationEvidence) error {
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, `UPDATE quota_windows_v2 SET presentation_evidence=? WHERE client=? AND context_generation=? AND window_key=?`, string(data), e.Client, e.Generation, e.Key)
	return err
}
func retentionInterval(ctx context.Context, q quotaSQL) (time.Duration, error) {
	var raw string
	err := q.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", settingProbeInterval).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultSettings().ProbeInterval, nil
	}
	if err != nil {
		return 0, err
	}
	return ParseProbeInterval(raw)
}

// Keep the legacy upsert valid on older cores. Only the transaction that
// actually won the window may replace (or clear) its private evidence.
func persistWindowEvidence(ctx context.Context, q quotaSQL, o Observation, digest string, encoded any) error {
	v, err := readQuotaSchemaVersion(ctx, q)
	if err != nil || v < store.QuotaRetentionSchemaVersion {
		return err
	}
	var due, seconds any
	if !o.Disabled && encoded != nil {
		base, err := retentionInterval(ctx, q)
		if err != nil {
			return err
		}
		plan, err := displaySchedule(ctx, q, o.Client, base, o.ObservedAt)
		if err != nil {
			return err
		}
		due, seconds = timeValue(plan.ExpectedUpdateAt.UTC()), int64(plan.Interval/time.Second)
	}
	_, err = q.ExecContext(ctx, `UPDATE quota_windows_v2 SET presentation_evidence=?, expected_update_at=?,effective_interval_seconds=? WHERE client=? AND account_id=? AND window_key=? AND (presentation_evidence IS NOT NULL OR ? IS NOT NULL OR expected_update_at IS NOT NULL)`, encoded, due, seconds, o.Client, digest, o.WindowKey, encoded)
	return err
}

type displayPlan struct {
	ExpectedUpdateAt time.Time
	Interval         time.Duration
}

func displaySchedule(ctx context.Context, q quotaSQL, c Client, base time.Duration, observed time.Time) (displayPlan, error) {
	anchor := observed
	if c != ClientCodex {
		var at, failure string
		var idle int
		err := q.QueryRowContext(ctx, `SELECT usage_attempted_at,usage_interval_seconds,failure FROM quota_envelopes_v2 WHERE client=?`, c).Scan(&at, &idle, &failure)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return displayPlan{}, err
		}
		if c == ClientClaude {
			base = (ClaudeUsageSchedule{IntervalSeconds: idle}).interval(base)
		}
		attempt, err := parseOptionalQuotaTime(at)
		if err != nil {
			return displayPlan{}, err
		}
		if failure == "" && attempt.After(anchor) {
			anchor = attempt
		}
	}
	return displayPlan{anchor.Add(base), base}, nil
}

// Replan in the transaction changing the effective cadence. Retries and
// unchanged settings must not slide an outstanding promise forward.
func replanWindows(ctx context.Context, q quotaSQL, c Client, base time.Duration, at time.Time) error {
	v, err := readQuotaSchemaVersion(ctx, q)
	if err != nil || v < store.QuotaRetentionSchemaVersion {
		return err
	}
	rows, err := q.QueryContext(ctx, `SELECT window_key,observed_at,expected_update_at,effective_interval_seconds FROM quota_windows_v2 WHERE client=? AND expected_update_at IS NOT NULL AND disabled=0`, c)
	if err != nil {
		return err
	}
	defer rows.Close()
	type update struct {
		key      string
		observed time.Time
		old      displayPlan
	}
	var changes []update
	for rows.Next() {
		var key, obs, d string
		var sec int64
		if err = rows.Scan(&key, &obs, &d, &sec); err != nil {
			return err
		}
		o, err := time.Parse(timeLayout, obs)
		if err != nil {
			return err
		}
		due, err := time.Parse(timeLayout, d)
		if err != nil {
			return err
		}
		interval := time.Duration(sec) * time.Second
		if at.Before(due.Add(interval)) {
			changes = append(changes, update{key, o, displayPlan{due, interval}})
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, u := range changes {
		plan, err := displaySchedule(ctx, q, c, base, u.observed)
		if err != nil {
			return err
		}
		if plan.Interval == u.old.Interval {
			continue
		}
		if at.After(plan.ExpectedUpdateAt) {
			plan.ExpectedUpdateAt = at
		}
		if _, err = q.ExecContext(ctx, `UPDATE quota_windows_v2 SET expected_update_at=?,effective_interval_seconds=? WHERE client=? AND window_key=?`, timeValue(plan.ExpectedUpdateAt.UTC()), int64(plan.Interval/time.Second), c, u.key); err != nil {
			return err
		}
	}
	return nil
}

type KeyComparison uint8

const (
	KeyUnknown KeyComparison = iota
	KeyMatched
	KeyReplaced
)

func displayKeyID(root string, c Client) string {
	if root == "" {
		return ""
	}
	if c == ClientClaude {
		if current := existingClaudeComparison(root, "", ""); current != nil {
			return hex.EncodeToString(current.keyID[:])
		}
	} else if c == ClientAntigravity {
		guarded, err := platform.GuardStateRoot(root)
		if err != nil {
			return ""
		}
		dir, err := openClaudeIdentityDir(guarded)
		if err != nil {
			return ""
		}
		defer dir.Close()
		return localAntigravityKeyID(int(dir.Fd()))
	}
	return ""
}

func compareDisplayKey(live, id string) KeyComparison {
	if live == "" || len(id) != len(live) {
		return KeyUnknown
	}
	if _, err := hex.DecodeString(id); err != nil {
		return KeyUnknown
	}
	if id != live {
		return KeyReplaced
	}
	return KeyMatched
}

type WindowPresentation struct {
	Key     string
	Reading *Window
	Receipt ObservationClock
	displayPlan
	PreviousPeriod, Retained, Expired, Confirmed bool
}

// The existing column defaults to zero (no rejection). A pre-cycle
// observation can itself have sequence zero, so encode its rejection
// separately from both the default and all positive cycle numbers.
const rejectedLegacyZero CycleSeq = -1

// AccountComparison is the outcome of comparing the account a client reports
// now with the committed baseline during one read. It is empty when the read
// compared nothing.
type AccountComparison string

const (
	AccountSame         AccountComparison = "same"
	AccountDifferent    AccountComparison = "different"
	AccountIncomparable AccountComparison = "incomparable"
)

type RetentionProjection struct {
	HasRejection                                  bool
	Windows                                       []WindowPresentation
	KeyState                                      KeyComparison
	Confirmed, Partial, Failed, Withdrawn, Paused bool
	FailureAt                                     time.Time
	Generation                                    Generation
	Sequence, RejectedThrough                     CycleSeq
	Comparison                                    AccountComparison
	// Invalidation is why Withdrawn is set.
	Invalidation ContextInvalidation
}

func presentationTime(now, receipt ObservationClock) time.Time {
	if receipt.valid() && now.valid() && receipt.Stamp.Boot == now.Stamp.Boot && now.Stamp.Mono >= receipt.Stamp.Mono {
		floor := receipt.Wall.Add(time.Duration(now.Stamp.Mono - receipt.Stamp.Mono))
		if floor.After(now.Wall) {
			return floor
		}
	}
	return now.Wall
}

func (w *WindowPresentation) classify(now ObservationClock, failed, partial, recovered bool) {
	at := presentationTime(now, w.Receipt)
	w.PreviousPeriod = !w.Reading.ResetsAt.IsZero() && !at.Before(w.Reading.ResetsAt)
	w.Retained = !w.PreviousPeriod && partial && !recovered
	w.Expired = !w.PreviousPeriod && !w.Retained && (!failed || partial) && w.Interval > 0 && !at.Before(w.ExpectedUpdateAt.Add(w.Interval))
}

type windowBinding struct {
	seq    CycleSeq
	digest string
	plan   displayPlan
}

func (r *SnapshotReader) windowBindings(ctx context.Context, c Client, g Generation) (map[string]windowBinding, error) {
	cols := "NULL,NULL"
	if r.version.Schema >= store.QuotaRetentionSchemaVersion {
		cols = "expected_update_at,effective_interval_seconds"
	}
	rows, err := r.tx.QueryContext(ctx, "SELECT window_key,cycle_seq,account_id,"+cols+" FROM quota_windows_v2 WHERE client=? AND context_generation=?", c, g)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	bindings := map[string]windowBinding{}
	for rows.Next() {
		var key string
		var b windowBinding
		var due sql.NullString
		var seconds sql.NullInt64
		if err := rows.Scan(&key, &b.seq, &b.digest, &due, &seconds); err != nil {
			return nil, err
		}
		if due.Valid {
			b.plan.ExpectedUpdateAt, err = time.Parse(timeLayout, due.String)
			if err != nil {
				return nil, err
			}
			b.plan.Interval = time.Duration(seconds.Int64) * time.Second
		}
		bindings[key] = b
	}
	return bindings, rows.Err()
}

func (r *SnapshotReader) DesktopRetention(ctx context.Context, root string, c Client, now ObservationClock, interval time.Duration) (RetentionProjection, error) {
	var out RetentionProjection
	if r.version.Schema < identitySchemaVersion {
		return out, nil
	}
	if root != "" {
		var db string
		if err := r.tx.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&db); err != nil {
			return out, err
		}
		a, err := os.Stat(root)
		if err != nil {
			return out, err
		}
		b, err := os.Stat(filepath.Dir(db))
		if err != nil {
			return out, err
		}
		if !os.SameFile(a, b) {
			out.Withdrawn = true
			return out, nil
		}
	}
	u, _, err := r.Usage(ctx, c)
	if err != nil {
		return out, err
	}
	state := u.Claude
	if c == ClientAntigravity {
		state = u.Antigravity
	}
	out.Generation, out.Sequence = state.Generation, u.Seq
	modern := r.version.Schema >= store.QuotaRetentionSchemaVersion
	var proof retentionProof
	var digest string
	var codexConfirmed, resumed bool
	var saved suspendedDisplay
	if c != ClientCodex {
		var id, savedID string
		err = r.tx.QueryRowContext(ctx, "SELECT baseline_key_id FROM quota_identities WHERE client=?", c).Scan(&id)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
		if modern {
			err = r.tx.QueryRowContext(ctx, "SELECT baseline_key_id FROM quota_display_state WHERE client=? AND epoch=? AND successor_generation=? AND suspended_windows IS NOT NULL", c, r.version.CoreEpoch, state.Generation).Scan(&savedID)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return out, err
			}
		}
		if id != "" || savedID != "" {
			live := displayKeyID(root, c)
			out.KeyState = compareDisplayKey(live, id)
			savedKey := compareDisplayKey(live, savedID)
			if savedKey == KeyReplaced {
				out.KeyState = KeyReplaced
			}
			if c == ClientAntigravity && out.KeyState != KeyReplaced &&
				(id != "" && out.KeyState == KeyUnknown || savedID != "" && savedKey == KeyUnknown) {
				// The account binding cannot be compared if its key is unavailable.
				// Keep the anonymous reading eligible unless the consumer already
				// observed a reset of this generation.
				out.Comparison = AccountIncomparable
			}
		}
		if c == ClientClaude {
			id, ok, err := r.Identity(ctx, c)
			if err != nil {
				return out, err
			}
			if ok && id.SuccessState == IdentitySignedOut {
				out.Withdrawn, out.Invalidation = true, InvalidatedSignedOut
				return out, nil
			}
			if ok && id.SuccessState == IdentityNonSubscription && out.KeyState != KeyReplaced {
				out.Paused = true
				return out, nil
			}
		}
		if c == ClientAntigravity {
			if saved, resumed, err = r.resumedAntigravity(ctx, u); err != nil {
				return out, err
			}
		}
		if state.Invalidation == InvalidatedNonSubscription && out.KeyState != KeyReplaced && !resumed {
			out.Paused = true
			return out, nil
		}
		if out.KeyState == KeyReplaced || !resumed && (state.Invalidation != "" || !state.InvalidatedAt.IsZero()) {
			out.Withdrawn, out.Invalidation = true, state.Invalidation
			if out.KeyState == KeyReplaced {
				out.Invalidation = InvalidatedIdentityKeyReset
			}
			return out, nil
		}
		if out.KeyState == KeyMatched {
			proof, err = readRetentionProof(ctx, r.tx, c, interval)
			if err != nil {
				return out, err
			}
		}
	} else {
		col := "0"
		if modern {
			col = "rejected_through_seq"
		}
		err = r.tx.QueryRowContext(ctx, "SELECT account_id,"+col+" FROM quota_envelopes_v2 WHERE client='codex'").Scan(&digest, &out.RejectedThrough)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
		out.HasRejection = out.RejectedThrough != 0
		if out.RejectedThrough == rejectedLegacyZero {
			out.RejectedThrough = 0
		}
		id, ok, err := r.Identity(ctx, c)
		if err != nil {
			return out, err
		}
		if ok && id.SuccessState == IdentityNonSubscription {
			out.Paused = true
			return out, nil
		}
		if ok && id.SuccessState == IdentitySignedOut && id.SuccessSeq >= u.Seq {
			out.Withdrawn, out.Invalidation = true, InvalidatedSignedOut
			return out, nil
		}
		codexConfirmed = ok && id.SuccessState == IdentityIdentified && id.SuccessSeq > r.version.RevalidateSeq && id.SuccessSeq == id.AssociationSeq && id.SuccessSeq == u.Seq && id.FailureSeq <= id.SuccessSeq && !now.Wall.Before(id.ObservedAt) && !now.Wall.After(id.ObservedAt.Add(2*interval))
		if codexConfirmed {
			if err = r.tx.QueryRowContext(ctx, "SELECT association='confirmed' FROM quota_identities WHERE client='codex'").Scan(&codexConfirmed); err != nil {
				return out, err
			}
		}
	}
	entries := map[string]observationEvidence{}
	if modern {
		entries, err = retentionEntries(ctx, r.tx, c, state.Generation)
		if err != nil {
			return out, err
		}
	}
	bindings, err := r.windowBindings(ctx, c, state.Generation)
	if err != nil {
		return out, err
	}
	windows, err := r.Windows(ctx, c)
	if err != nil {
		return out, err
	}
	if resumed {
		windows = overlaySuspended(saved.windows, windows, bindings, entries)
	}
	boundary, pending := failureBoundary(entries, r.version.CoreEpoch, c)
	if u.Envelope.Failure != "" && u.Envelope.FailureObservedAt.After(boundary.Wall) {
		boundary = ObservationClock{Wall: u.Envelope.FailureObservedAt}
		pending = true
	}
	recovered := map[string]bool{}
	all := true
	for i := range windows {
		w := &windows[i]
		b, ok := bindings[w.WindowKey]
		if !ok || w.Disabled {
			continue
		}
		e, has := entries[w.WindowKey]
		if has && (e.Epoch != r.version.CoreEpoch || e.Kind != "" && (e.Source != w.Source || !e.ObservedAt.Equal(w.ObservedAt) || e.Minutes != w.WindowMinutes || !e.Reset.Equal(w.ResetsAt))) {
			continue
		}
		confirmed := e.Kind == directEvidence && proof.current(now.Wall) && proof.Ref == e.Proof.Ref && proof.Generation == state.Generation
		if c == ClientCodex {
			if b.digest != digest || !w.ObservedAt.Equal(u.Envelope.ObservedAt) || (b.seq <= out.RejectedThrough && (out.HasRejection || digest == "")) || b.seq > u.Seq || b.seq != u.Seq && u.Envelope.Failure == "" {
				continue
			}
			confirmed = codexConfirmed && b.seq == u.Seq && digest != "" && e.Kind == directEvidence
		}
		if pending && e.Kind != "" && e.laterThan(boundary) {
			recovered[w.WindowKey] = true
		}
		all = all && confirmed
		out.Windows = append(out.Windows, WindowPresentation{Key: w.WindowKey, Reading: w, Receipt: e.Receipt, displayPlan: b.plan, Confirmed: confirmed})
	}
	out.Confirmed = all && len(out.Windows) > 0
	if pending || u.Envelope.Failure != "" && boundary.Wall.IsZero() {
		out.Failed = len(recovered) < len(out.Windows) || len(out.Windows) == 0 || c == ClientClaude && (!recovered[ClaudeWindowFiveHour] || !recovered[ClaudeWindowSevenDay])
		out.Partial = out.Failed && len(recovered) > 0
		if out.Failed {
			out.FailureAt = boundary.Wall
		}
	}
	for i := range out.Windows {
		w := &out.Windows[i]
		w.classify(now, out.Failed, out.Partial, recovered[w.Key])
	}
	return out, nil
}

// suspendedDisplay is private to the core. Callers capture it before clearing
// the ordinary identity and windows, under the same generation guard.
type suspendedDisplay struct {
	generation, successor Generation
	baseline              identityBaseline
	windows               []suspendedWindow
}

type suspendedWindow struct {
	Window   Window
	Evidence observationEvidence
	Plan     displayPlan
	Seq      CycleSeq
}

func suspendDisplay(ctx context.Context, q quotaSQL, c Client, g, next Generation, prior identityBaseline) error {
	v, err := readQuotaSchemaVersion(ctx, q)
	if err != nil || v < store.QuotaRetentionSchemaVersion {
		return err
	}
	var epoch int64
	if err = q.QueryRowContext(ctx, "SELECT epoch FROM derived_snapshot_generation WHERE singleton=1").Scan(&epoch); err != nil {
		return err
	}
	rows, err := q.QueryContext(ctx, `SELECT window_key,source,observed_at,vendor_order,window_minutes,window_minutes_reason,label,used_percent,resets_at,observed_reset_at,used_percent_known,remaining_amount,pool_key,precision_pp,cycle_seq,presentation_evidence,expected_update_at,effective_interval_seconds FROM quota_windows_v2 WHERE client=? AND context_generation=? AND disabled=0 ORDER BY vendor_order,window_key`, c, g)
	if err != nil {
		return err
	}
	defer rows.Close()
	var windows []suspendedWindow
	for rows.Next() {
		var sw suspendedWindow
		w := &sw.Window
		var observed, reset, sticky string
		var evidence, due sql.NullString
		var seconds sql.NullInt64
		if err = rows.Scan(&w.WindowKey, &w.Source, &observed, &w.VendorOrder, &w.WindowMinutes, &w.WindowMinutesReason, &w.Label, &w.UsedPercent, &reset, &sticky, &w.UsedPercentKnown, &w.RemainingAmount, &w.PoolKey, &w.PrecisionPP, &sw.Seq, &evidence, &due, &seconds); err != nil {
			return err
		}
		if w.ObservedAt, err = time.Parse(timeLayout, observed); err != nil {
			return err
		}
		if w.ResetsAt, err = parseOptionalQuotaTime(reset); err != nil {
			return err
		}
		if w.ObservedResetAt, err = parseOptionalQuotaTime(sticky); err != nil {
			return err
		}
		w.HasObservedResetAt = sticky != ""
		if evidence.Valid {
			if err = json.Unmarshal([]byte(evidence.String), &sw.Evidence); err != nil {
				return err
			}
			if sw.Evidence.Epoch != epoch || sw.Evidence.Generation != g || sw.Evidence.Cycle != sw.Seq || sw.Evidence.Key != w.WindowKey || sw.Evidence.Client != c {
				continue
			}
		}
		if sw.Plan.ExpectedUpdateAt, err = parseOptionalQuotaTime(due.String); err != nil {
			return err
		}
		sw.Plan.Interval = time.Duration(seconds.Int64) * time.Second
		windows = append(windows, sw)
	}
	if err = rows.Err(); err != nil || len(windows) == 0 {
		return err
	}
	raw, err := json.Marshal(windows)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, `INSERT INTO quota_display_state(client,epoch,generation,successor_generation,baseline_correlation,baseline_key_id,suspended_windows) VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(client) DO UPDATE SET epoch=excluded.epoch,generation=excluded.generation,successor_generation=excluded.successor_generation,baseline_correlation=excluded.baseline_correlation,baseline_key_id=excluded.baseline_key_id,suspended_windows=excluded.suspended_windows,
 rejected_caches=CASE WHEN epoch=excluded.epoch THEN rejected_caches ELSE '[]' END`, c, epoch, g, next, prior.correlation, prior.keyID, string(raw))
	return err
}

func loadSuspendedDisplay(ctx context.Context, q quotaSQL, c Client, successor Generation) (suspendedDisplay, error) {
	var saved suspendedDisplay
	var raw string
	err := q.QueryRowContext(ctx, `SELECT generation,successor_generation,baseline_correlation,baseline_key_id,suspended_windows FROM quota_display_state WHERE client=? AND successor_generation=? AND epoch=(SELECT epoch FROM derived_snapshot_generation WHERE singleton=1) AND suspended_windows IS NOT NULL`, c, successor).Scan(&saved.generation, &saved.successor, &saved.baseline.correlation, &saved.baseline.keyID, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return saved, nil
	}
	if err != nil {
		return saved, err
	}
	err = json.Unmarshal([]byte(raw), &saved.windows)
	return saved, err
}

func clearSuspendedDisplay(ctx context.Context, q quotaSQL, c Client, successor Generation) error {
	_, err := q.ExecContext(ctx, `UPDATE quota_display_state SET suspended_windows=NULL,baseline_correlation='',baseline_key_id='' WHERE client=? AND successor_generation=? AND epoch=(SELECT epoch FROM derived_snapshot_generation WHERE singleton=1)`, c, successor)
	return err
}

// Reject only file versions actually observed under the invalidated binding.
// Neither a re-read nor a different account sharing the timestamp is a match.
func rejectClaudeCaches(ctx context.Context, q quotaSQL, g Generation, prior identityBaseline) error {
	v, err := readQuotaSchemaVersion(ctx, q)
	if err != nil || v < store.QuotaRetentionSchemaVersion || prior.correlation == "" {
		return err
	}
	_, err = q.ExecContext(ctx, `INSERT INTO quota_display_state(client,epoch,generation,successor_generation,baseline_correlation,baseline_key_id,rejected_caches)
 SELECT 'claude',(SELECT epoch FROM derived_snapshot_generation WHERE singleton=1),?,?,'','',
 json_group_array(DISTINCT json_object('ref',?,'at',observed_at,'source',source))
 FROM quota_windows_v2 WHERE client='claude' AND context_generation=? AND source=? HAVING count(*)>0
 ON CONFLICT(client) DO UPDATE SET rejected_caches=(SELECT json_group_array(json(value)) FROM
 (SELECT value FROM json_each(quota_display_state.rejected_caches) WHERE quota_display_state.epoch=excluded.epoch UNION SELECT value FROM json_each(excluded.rejected_caches))),
 epoch=excluded.epoch,generation=excluded.generation,successor_generation=excluded.successor_generation,
 baseline_correlation='',baseline_key_id='',suspended_windows=NULL`, g, g+1, prior.keyID+":"+prior.correlation, g, SourceClaudeLocalCache)
	return err
}

func rejectedClaudeCache(ctx context.Context, q quotaSQL, ref string, observed time.Time) (bool, error) {
	var rejected bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM quota_display_state d,json_each(d.rejected_caches) j
 WHERE d.client='claude' AND d.epoch=(SELECT epoch FROM derived_snapshot_generation WHERE singleton=1)
 AND json_extract(j.value,'$.source')=? AND json_extract(j.value,'$.ref')=? AND json_extract(j.value,'$.at')=?)`, SourceClaudeLocalCache, ref, timeValue(observed)).Scan(&rejected)
	return rejected, err
}
