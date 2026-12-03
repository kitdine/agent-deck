package quota

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
)

// SampleCompletion identifies the exact completed measurement returned by an
// explicit finish. Its generation is local and never appears in a response.
type SampleCompletion struct {
	generation            string
	antigravityGeneration Generation
}

func (r SampleResult) Completion() *SampleCompletion {
	return r.completion
}

// ReadSessionMeasurement reads only matching samples from the caller's
// transaction. The Tokens report prefers a matching active sample. Finish
// and its replay require the exact latest generation returned by the action.
func ReadSessionMeasurement(ctx context.Context, tx *sql.Tx, client Client, sessionID string, completion *SampleCompletion) (ValuationInput, error) {
	input := ValuationInput{Client: client, SessionID: sessionID}
	installed, err := sampleTableExists(ctx, tx)
	if err != nil {
		return input, err
	}
	if !installed {
		if completion != nil {
			return input, &SampleError{Code: SampleMissing}
		}
		return input, nil
	}

	query := `SELECT slot, start_json, finish_json FROM quota_session_samples WHERE client=? AND session_id=?`
	args := []any{client, sessionID}
	if completion == nil {
		query += ` ORDER BY CASE slot WHEN 'active' THEN 0 ELSE 1 END LIMIT 1`
	} else {
		query += ` AND slot='latest' AND generation=?`
		args = append(args, completion.generation)
	}
	var slot sampleSlot
	var start string
	var finish sql.NullString
	err = tx.QueryRowContext(ctx, query, args...).Scan(&slot, &start, &finish)
	if errors.Is(err, sql.ErrNoRows) {
		if completion != nil {
			return input, &SampleError{Code: SampleMissing}
		}
		return input, nil
	}
	if err != nil {
		return input, err
	}
	input.Before, err = decodeValuationEndpoint(start)
	if err == nil && slot == sampleLatest {
		input.After, err = decodeValuationEndpoint(finish.String)
	}
	return input, err
}

// ReadAntigravitySessionMeasurement shares the caller's usage and pricing
// snapshot. It checks the local gate without reconciling or writing it.
func ReadAntigravitySessionMeasurement(ctx context.Context, tx *sql.Tx, home, sessionID string, completion *SampleCompletion) (ValuationInput, error) {
	input := ValuationInput{Client: ClientAntigravity, SessionID: sessionID}
	missing := func(code SampleErrorCode) (ValuationInput, error) {
		if completion != nil {
			return input, &SampleError{Code: code}
		}
		return input, nil
	}
	schema, err := readQuotaSchemaVersion(ctx, tx)
	if err != nil {
		return input, err
	}
	if schema < store.AntigravitySchemaVersion {
		return missing(SampleMissing)
	}
	state, err := readAntigravityCaptureState(ctx, tx)
	if err != nil {
		return input, err
	}

	var row *antigravitySample
	if completion == nil {
		row, err = readAntigravitySample(ctx, tx, sampleActive)
		if err != nil {
			return input, err
		}
	}
	if row == nil || row.generation != state.Generation || row.sessionID != sessionID {
		row, err = readAntigravitySample(ctx, tx, sampleLatest)
		if err != nil {
			return input, err
		}
	}
	if row == nil || row.generation != state.Generation || row.sessionID != sessionID ||
		completion != nil && (row.sampleID != completion.generation || row.generation != completion.antigravityGeneration) {
		if completion != nil && state.Generation != completion.antigravityGeneration {
			refusal, err := antigravityMissingSample(ctx, tx, state.Generation, sessionID, completion)
			if err != nil {
				return input, err
			}
			return input, refusal
		}
		return missing(SampleMissing)
	}
	settings, err := LoadSettings(ctx, store.TransactionSettings{Tx: tx})
	if err != nil {
		return input, err
	}
	if refusal := antigravitySampleSelection(settings); refusal != nil {
		if completion != nil {
			return input, refusal
		}
		return input, nil
	}
	if state.signedOut() || AntigravityGate(home, settings) != "" {
		if completion != nil {
			return input, antigravitySampleNotOfficial()
		}
		return input, nil
	}
	var path string
	if err := tx.QueryRowContext(ctx, `SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&path); err != nil {
		return input, err
	}
	if !antigravitySampleEpochCurrent(filepath.Dir(path), state) {
		return missing(SampleMissing)
	}

	input.Status = row.status
	if row.startJSON.Valid {
		input.Before, err = decodeValuationEndpoint(row.startJSON.String)
		if err != nil || row.startedAt == nil || !validStoredAntigravityEndpoint(input.Before) || !input.Before.ObservedAt.Equal(*row.startedAt) {
			return input, errInvalidStoredSample
		}
		input.Before.ContextGeneration = row.generation
	}
	if row.finishJSON.Valid {
		input.After, err = decodeValuationEndpoint(row.finishJSON.String)
		if err != nil || row.finishedAt == nil || !validStoredAntigravityEndpoint(input.After) || !input.After.ObservedAt.Equal(*row.finishedAt) ||
			input.Before == nil || !input.After.ProbeStartedAt.After(input.Before.ProbeCompletedAt) {
			return input, errInvalidStoredSample
		}
		input.After.ContextGeneration = row.generation
	}
	return input, nil
}

func validStoredAntigravityEndpoint(endpoint *ValuationEndpoint) bool {
	if endpoint == nil || len(endpoint.Windows) == 0 {
		return false
	}
	for _, at := range []time.Time{endpoint.ProbeStartedAt, endpoint.ProbeCompletedAt, endpoint.ObservedAt} {
		if _, offset := at.Zone(); offset != 0 {
			return false
		}
	}
	return validAntigravityReading(endpoint.Source, endpoint.ProbeStartedAt, endpoint.ProbeCompletedAt, endpoint.ObservedAt)
}

func antigravitySampleEpochCurrent(root string, state antigravityCaptureState) bool {
	physical, err := platform.GuardStateRoot(root)
	if err != nil || root != physical {
		return false
	}
	dir, err := openClaudeIdentityDir(physical)
	if err != nil {
		return false
	}
	defer dir.Close()
	guard := QuotaDeliveryGuard{client: ClientAntigravity, root: physical}
	fd := int(dir.Fd())
	if _, err := guard.checkDirectory(fd); err != nil {
		return false
	}
	generation, ok := guard.layout().readEpoch(fd)
	return ok && generation == state.Generation &&
		(state.baseline.keyID == "" || state.baseline.keyID == localAntigravityKeyID(fd))
}

func decodeValuationEndpoint(raw string) (*ValuationEndpoint, error) {
	var saved sampleEndpoint
	if err := json.Unmarshal([]byte(raw), &saved); err != nil || saved.Version != 1 {
		return nil, errInvalidStoredSample
	}
	endpoint := &ValuationEndpoint{
		ProbeStartedAt: saved.ProbeStartedAt, ProbeCompletedAt: saved.ProbeCompletedAt,
		Source: saved.Source, AccountDigest: saved.AccountDigest, AccountKeyID: saved.AccountKeyID,
		Windows: make([]SampleWindow, 0, len(saved.Windows)),
	}
	if saved.ObservedAt != nil {
		endpoint.ObservedAt = *saved.ObservedAt
	}
	for _, value := range saved.Windows {
		label := sampleWindowLabel(value.WindowMinutes)
		if antigravityMeasurementSource(saved.Source) && value.WindowMinutes > 0 {
			label += " window"
		}
		window := SampleWindow{
			Window: Window{
				WindowKey: value.WindowKey, Label: label,
				Source: saved.Source, WindowMinutes: value.WindowMinutes, UsedPercent: value.UsedPercent,
			},
			Pool: value.Pool, Slot: value.Slot, PrecisionPP: value.PrecisionPP,
		}
		if value.ResetsAt != nil {
			window.ResetsAt = *value.ResetsAt
		}
		if value.ObservedResetAt != nil {
			window.ObservedResetAt, window.HasObservedResetAt = *value.ObservedResetAt, true
		}
		endpoint.Windows = append(endpoint.Windows, window)
	}
	return endpoint, nil
}

func sampleWindowLabel(minutes int) string {
	switch {
	case minutes <= 0:
		return "Quota window"
	case minutes == 7*24*60:
		return "Weekly"
	case minutes%(24*60) == 0:
		return fmt.Sprintf("%d-day", minutes/(24*60))
	case minutes%60 == 0:
		return fmt.Sprintf("%d-hour", minutes/60)
	default:
		return fmt.Sprintf("%d-minute", minutes)
	}
}
