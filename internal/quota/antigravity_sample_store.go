package quota

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

// The quota.statusline namespace is scrubbed on portable export and restore.
const settingAntigravitySampleAccountChange = "quota.statusline.antigravity.sample_account_change"

type antigravitySampleAccountChange struct {
	Generation Generation                     `json:"generation"`
	Samples    []antigravityInvalidatedSample `json:"samples"`
}

type antigravityInvalidatedSample struct {
	SessionDigest string `json:"session_digest"`
	SampleDigest  string `json:"sample_digest"`
}

func antigravitySampleDigest(kind, value string) string {
	digest := sha256.Sum256([]byte("agentdeck/antigravity/quota-sample-" + kind + "/v1\x00" + value))
	return hex.EncodeToString(digest[:])
}

func readAntigravitySampleAccountChange(ctx context.Context, q SampleUsageReader, generation Generation) (antigravitySampleAccountChange, error) {
	var value string
	err := q.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, settingAntigravitySampleAccountChange).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return antigravitySampleAccountChange{}, nil
	}
	if err != nil {
		return antigravitySampleAccountChange{}, err
	}
	var change antigravitySampleAccountChange
	if len(value) > 512 || json.Unmarshal([]byte(value), &change) != nil ||
		change.Generation <= 0 || change.Generation != generation || len(change.Samples) > 2 {
		return antigravitySampleAccountChange{}, nil
	}
	return change, nil
}

func writeAntigravitySampleAccountChange(ctx context.Context, conn quotaSQL, change antigravitySampleAccountChange) error {
	if len(change.Samples) == 0 {
		_, err := conn.ExecContext(ctx, `DELETE FROM settings WHERE key=?`, settingAntigravitySampleAccountChange)
		return err
	}
	value, err := json.Marshal(change)
	if err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, settingAntigravitySampleAccountChange, string(value))
	return err
}

// Keep only digests for the slots in the generation being cleared.
func recordAntigravitySampleInvalidation(ctx context.Context, conn quotaSQL, next Generation, reason ContextInvalidation) error {
	change := antigravitySampleAccountChange{Generation: next}
	if reason == InvalidatedContextChanged {
		rows, err := conn.QueryContext(ctx, `SELECT session_id, sample_id FROM quota_antigravity_samples
			WHERE context_generation=? ORDER BY slot`, next-1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var sessionID, sampleID string
			if err := rows.Scan(&sessionID, &sampleID); err != nil {
				return err
			}
			change.Samples = append(change.Samples, antigravityInvalidatedSample{
				SessionDigest: antigravitySampleDigest("session", sessionID),
				SampleDigest:  antigravitySampleDigest("id", sampleID),
			})
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return writeAntigravitySampleAccountChange(ctx, conn, change)
}

func antigravityMissingSample(ctx context.Context, q SampleUsageReader, generation Generation, sessionID string, completion *SampleCompletion) (*SampleError, error) {
	if completion != nil && completion.antigravityGeneration != generation-1 {
		return &SampleError{Code: SampleMissing}, nil
	}
	change, err := readAntigravitySampleAccountChange(ctx, q, generation)
	if err != nil {
		return nil, err
	}
	sessionDigest := antigravitySampleDigest("session", sessionID)
	var sampleDigest string
	if completion != nil {
		sampleDigest = antigravitySampleDigest("id", completion.generation)
	}
	for _, sample := range change.Samples {
		if sample.SessionDigest == sessionDigest && (completion == nil || sample.SampleDigest == sampleDigest) {
			return &SampleError{Code: SampleAccountChanged}, nil
		}
	}
	return &SampleError{Code: SampleMissing}, nil
}

func forgetAntigravitySampleAccountChange(ctx context.Context, conn quotaSQL, generation Generation, sessionID string) error {
	change, err := readAntigravitySampleAccountChange(ctx, conn, generation)
	if err != nil {
		return err
	}
	sessionDigest := antigravitySampleDigest("session", sessionID)
	count := len(change.Samples)
	change.Samples = slices.DeleteFunc(change.Samples, func(sample antigravityInvalidatedSample) bool {
		return sample.SessionDigest == sessionDigest
	})
	if len(change.Samples) == count {
		return nil
	}
	return writeAntigravitySampleAccountChange(ctx, conn, change)
}

// A binding identifies exactly one endpoint in the current guarded core.
// Neither a replay nor a late producer can consume a replacement token.
type antigravitySampleBinding struct {
	sampleID, token, sessionID string
	generation                 Generation
	status                     MeasurementStatus
	registeredAt               time.Time
	registeredStamp            BootStamp
}

type antigravitySample struct {
	antigravitySampleBinding
	startedAt, finishedAt *time.Time
	startJSON, finishJSON sql.NullString
}

func readAntigravitySample(ctx context.Context, conn SampleUsageReader, slot sampleSlot) (*antigravitySample, error) {
	var row antigravitySample
	var registered string
	var started, finished sql.NullString
	err := conn.QueryRowContext(ctx, `SELECT sample_id, endpoint_token, session_id, context_generation, status,
		registered_at, registered_boot, registered_mono, started_at, finished_at, start_json, finish_json
		FROM quota_antigravity_samples WHERE slot=?`, slot).Scan(
		&row.sampleID, &row.token, &row.sessionID, &row.generation, &row.status,
		&registered, &row.registeredStamp.Boot, &row.registeredStamp.Mono, &started, &finished, &row.startJSON, &row.finishJSON,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if row.registeredAt, err = time.Parse(timeLayout, registered); err != nil || row.registeredAt.IsZero() {
		return nil, errInvalidStoredSample
	}
	for _, field := range []struct {
		raw sql.NullString
		to  **time.Time
	}{{started, &row.startedAt}, {finished, &row.finishedAt}} {
		if field.raw.Valid {
			at, err := time.Parse(timeLayout, field.raw.String)
			if err != nil || at.IsZero() {
				return nil, errInvalidStoredSample
			}
			*field.to = observedTime(at)
		}
	}
	return &row, nil
}

func (r antigravitySample) setResult(result *SampleResult) {
	result.Status, result.StartedAt, result.FinishedAt = r.status, r.startedAt, r.finishedAt
	if r.status == MeasurementComplete {
		result.completion = &SampleCompletion{generation: r.sampleID, antigravityGeneration: r.generation}
	}
}

func (b antigravitySampleBinding) waiting() bool {
	return b.status == MeasurementPendingStart || b.status == MeasurementPendingFinish
}

const antigravityBoundActive = `slot='active' AND sample_id=? AND endpoint_token=? AND session_id=? AND context_generation=? AND status=?`

func (b antigravitySampleBinding) matchArgs() []any {
	return []any{b.sampleID, b.token, b.sessionID, b.generation, b.status}
}

func deleteAntigravitySample(ctx context.Context, conn quotaSQL, b antigravitySampleBinding) error {
	deleted, err := conn.ExecContext(ctx, `DELETE FROM quota_antigravity_samples WHERE `+antigravityBoundActive, b.matchArgs()...)
	return requireSampleChange(deleted, err)
}

func registerAntigravityStart(ctx context.Context, conn quotaSQL, sessionID string, generation Generation, now func() time.Time) error {
	id, err := antigravitySampleNonce()
	if err != nil {
		return err
	}
	token, err := antigravitySampleNonce()
	if err != nil {
		return err
	}
	// A manual-only installation may have no context row yet.
	if _, err := conn.ExecContext(ctx, `INSERT INTO quota_envelopes_v2(client,capture_gate)
		VALUES('antigravity','blocked') ON CONFLICT(client) DO NOTHING`); err != nil {
		return err
	}
	at := now().UTC()
	stamp, _ := refreshBootStamp()
	_, err = conn.ExecContext(ctx, `INSERT INTO quota_antigravity_samples(
		slot, sample_id, session_id, status, context_generation, endpoint_token, registered_at, registered_boot, registered_mono)
		VALUES('active',?,?,'pending_start',?,?,?,?,?)`, id, sessionID, generation, token, timeValue(at), stamp.Boot, stamp.Mono)
	if err != nil {
		return err
	}
	return forgetAntigravitySampleAccountChange(ctx, conn, generation, sessionID)
}

func registerAntigravityFinish(ctx context.Context, conn quotaSQL, row *antigravitySample, now func() time.Time) error {
	token, err := antigravitySampleNonce()
	if err != nil {
		return err
	}
	at := now().UTC()
	stamp, _ := refreshBootStamp()
	args := append([]any{token, timeValue(at), stamp.Boot, stamp.Mono}, row.matchArgs()...)
	updated, err := conn.ExecContext(ctx, `UPDATE quota_antigravity_samples SET status='pending_finish', endpoint_token=?,
		registered_at=?, registered_boot=?, registered_mono=? WHERE `+antigravityBoundActive, args...)
	if err := requireSampleChange(updated, err); err != nil {
		return err
	}
	row.status = MeasurementPendingFinish
	return nil
}

// antigravitySampleObservation carries the ordering proof supplied by one
// publication. Only the manual producer binds a token before doing its work.
type antigravitySampleObservation struct {
	source               Source
	sessionID            string
	stamp                BootStamp
	ticket               *antigravitySampleBinding
	from, to, observedAt time.Time
	accountDigest, keyID string
	pending              SampleUsagePending
}

func (o antigravitySampleObservation) follows(b antigravitySampleBinding) bool {
	if !b.waiting() || o.observedAt.Before(b.registeredAt) {
		return false
	}
	switch o.source {
	case SourceAntigravityStatusLine:
		// Entry does not read the core before chaining the prior command.
		// It has no independent post-registration witness across boots.
		return o.sessionID == b.sessionID && b.registeredStamp.Boot != "" && b.registeredStamp.Boot == o.stamp.Boot &&
			b.registeredStamp.Mono > 0 && o.stamp.Mono > b.registeredStamp.Mono
	case SourceAntigravityQuota:
		return o.ticket != nil && *o.ticket == b && o.from.After(b.registeredAt)
	default:
		return false
	}
}

func publishAntigravitySample(ctx context.Context, conn quotaSQL, state antigravityCaptureState, writes []antigravityWindowWrite, observation *antigravitySampleObservation) error {
	var resets map[string]time.Time
	for _, write := range writes {
		if !write.reset.IsZero() {
			if resets == nil {
				resets = make(map[string]time.Time)
			}
			if prior := resets[write.window.WindowKey]; prior.IsZero() || write.reset.Before(prior) {
				resets[write.window.WindowKey] = write.reset
			}
		}
	}
	eligible := observation != nil && !observation.observedAt.Before(state.framesAt)
	if len(writes) == 0 || !eligible && len(resets) == 0 {
		return nil
	}
	active, err := readAntigravitySample(ctx, conn, sampleActive)
	if errors.Is(err, errInvalidStoredSample) {
		return nil
	}
	if err != nil || active == nil || active.generation != state.Generation {
		return err
	}
	if err := retainAntigravitySampleResets(ctx, conn, active, resets); err != nil {
		return err
	}
	if !eligible || !observation.follows(active.antigravitySampleBinding) {
		return nil
	}

	var windows []sampleWindow
	for _, write := range writes {
		w := write.window
		if w.Disabled || w.WindowKey == "" || !w.UsedPercentKnown || !validPercent(w.UsedPercent) ||
			w.Source != observation.source || !w.ObservedAt.Equal(observation.observedAt) {
			continue
		}
		reading := sampleWindow{
			WindowKey: w.WindowKey, WindowMinutes: w.WindowMinutes, UsedPercent: w.UsedPercent,
			ResetsAt: observedTime(w.ResetsAt), ObservedResetAt: observedTime(write.reset),
		}
		if w.WindowMinutesReason != "" {
			reading.WindowMinutes = 0
		}
		if w.PoolKey != nil {
			reading.Pool = *w.PoolKey
		}
		if validPrecision(w.PrecisionPP) {
			reading.PrecisionPP = w.PrecisionPP
		}
		windows = append(windows, reading)
	}
	return settleAntigravitySample(ctx, conn, active, *observation, windows)
}

func settleAntigravitySample(ctx context.Context, conn quotaSQL, active *antigravitySample, o antigravitySampleObservation, windows []sampleWindow) error {
	if len(windows) == 0 {
		return nil
	}
	endpoint := sampleEndpoint{
		Version: 1, Source: o.source, ProbeStartedAt: o.from, ProbeCompletedAt: o.to, ObservedAt: observedTime(o.observedAt),
		AccountDigest: o.accountDigest, AccountKeyID: o.keyID, Windows: windows,
	}
	if !validAntigravityReading(endpoint.Source, endpoint.ProbeStartedAt, endpoint.ProbeCompletedAt, o.observedAt) {
		return nil
	}
	if active.status == MeasurementPendingFinish {
		start, err := decodeValuationEndpoint(active.startJSON.String)
		if err != nil || !o.from.After(start.ProbeCompletedAt) || o.pending == nil ||
			start.AccountKeyID != "" && start.AccountKeyID == endpoint.AccountKeyID &&
				start.AccountDigest != "" && endpoint.AccountDigest != "" && start.AccountDigest != endpoint.AccountDigest {
			return nil
		}
		last, err := selectedSession(ctx, conn, ClientAntigravity, active.sessionID)
		if err != nil {
			return nil
		}
		last, err = antigravityLastCall(ctx, conn, active.sessionID, last)
		if err != nil || !last.Before(o.from) {
			return nil
		}
		if pending, err := o.pending(ctx, conn, string(ClientAntigravity), active.sessionID, last); err != nil || pending {
			return nil
		}
	}

	payload, err := json.Marshal(endpoint)
	if err != nil {
		return err
	}
	args := append([]any{timeValue(o.observedAt), string(payload)}, active.matchArgs()...)
	statement := `UPDATE quota_antigravity_samples SET status='active', started_at=?, start_json=? WHERE `
	if active.status == MeasurementPendingFinish {
		if _, err := conn.ExecContext(ctx, `DELETE FROM quota_antigravity_samples WHERE slot='latest'`); err != nil {
			return err
		}
		statement = `UPDATE quota_antigravity_samples SET slot='latest', status='complete', finished_at=?, finish_json=? WHERE `
	}
	updated, err := conn.ExecContext(ctx, statement+antigravityBoundActive, args...)
	return requireSampleChange(updated, err)
}

// Preserve the earliest proved reset before a later reset or tombstone can
// obscure it. The start JSON receives only a safe timestamp for its own key.
func retainAntigravitySampleResets(ctx context.Context, conn quotaSQL, active *antigravitySample, resets map[string]time.Time) error {
	if len(resets) == 0 || active.status == MeasurementPendingStart {
		return nil
	}
	var saved sampleEndpoint
	if err := json.Unmarshal([]byte(active.startJSON.String), &saved); err != nil || saved.Version != 1 ||
		saved.ObservedAt == nil || !validAntigravityReading(saved.Source, saved.ProbeStartedAt, saved.ProbeCompletedAt, *saved.ObservedAt) {
		return nil
	}
	from := saved.ProbeStartedAt
	changed := false
	for i, window := range saved.Windows {
		reset := resets[window.WindowKey]
		if reset.IsZero() || reset.Before(from) ||
			window.ObservedResetAt != nil && !window.ObservedResetAt.Before(from) && !reset.Before(*window.ObservedResetAt) {
			continue
		}
		saved.Windows[i].ObservedResetAt = observedTime(reset)
		changed = true
	}
	if !changed {
		return nil
	}
	payload, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	args := append([]any{string(payload)}, active.matchArgs()...)
	updated, err := conn.ExecContext(ctx, `UPDATE quota_antigravity_samples SET start_json=? WHERE `+antigravityBoundActive, args...)
	return requireSampleChange(updated, err)
}
