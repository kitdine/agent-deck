package quota

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"os"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"golang.org/x/sys/unix"
)

func (s Sampler) runAntigravitySample(ctx context.Context, lock *store.Lock, result SampleResult, sessionID string) (SampleResult, error) {
	root := s.AntigravityRoot
	writer := s.Scheduler.Store
	if root == nil || root.Root() != s.StateRoot || root.Core() != writer.core || root.checkCore() != nil {
		return result, ErrQuotaDeliveryUnavailable
	}
	checkRoot := func() error {
		if err := root.checkCore(); err != nil {
			return err
		}
		return writer.core.CheckQuotaRefreshLock(lock)
	}
	if result.Action == SampleCancel {
		_, err := writer.refreshWrite(ctx, func(ctx context.Context, conn *sql.Conn) (bool, error) {
			if _, err := selectedSession(ctx, conn, ClientAntigravity, sessionID); err != nil {
				return false, err
			}
			n, err := conn.ExecContext(ctx, `DELETE FROM quota_antigravity_samples WHERE slot='active' AND session_id=?`, sessionID)
			if err != nil {
				return false, err
			}
			removed, err := n.RowsAffected()
			if err != nil {
				return false, err
			}
			result.cleared = removed != 0
			return result.cleared, checkRoot()
		})
		return result, err
	}

	var refusal *SampleError
	guard := QuotaDeliveryGuard{
		client: ClientAntigravity, root: root.Root(), id: root.StateRootID(), syncFD: unix.Fsync,
		refreshCore: writer.core, refreshLock: lock,
	}
	err := guard.acquire(ctx, time.Now().Add(refreshGuardWait), true, func(held heldDeliveryGuard) error {
		_, err := writer.refreshWrite(ctx, func(ctx context.Context, conn *sql.Conn) (bool, error) {
			last, err := selectedSession(ctx, conn, ClientAntigravity, sessionID)
			if err != nil {
				return false, err
			}
			settings, err := LoadSettings(ctx, antigravityCaptureSettings{conn})
			if err != nil {
				return false, err
			}
			if refusal = antigravitySampleSelection(settings); refusal != nil {
				return false, nil
			}
			state, err := readAntigravityCaptureState(ctx, conn)
			if err != nil {
				return false, err
			}
			if err := checkRoot(); err != nil {
				return false, err
			}
			route := readAntigravityRoute(s.Scheduler.AntigravityHome)
			keyID := localAntigravityKeyID(held.dir)
			initial := state.Generation
			changed, next, refused, err := s.applyAntigravitySample(ctx, conn, &result, sessionID, last, state, route.reason, keyID)
			refusal = refused
			if err != nil {
				return false, err
			}
			if err := checkRoot(); err != nil {
				return false, err
			}
			if guard.verify(held) != nil || !route.matches(readAntigravityRoute(s.Scheduler.AntigravityHome)) ||
				keyID != localAntigravityKeyID(held.dir) {
				return false, ErrQuotaDeliveryUnavailable
			}
			mirror, valid := guard.layout().readEpoch(held.dir)
			if !valid || mirror != initial || next != initial {
				if err := guard.publish(held, next); err != nil {
					return false, err
				}
			}
			return changed, nil
		})
		return err
	})
	if err == nil && refusal != nil {
		err = refusal
	}
	return result, err
}

// applyAntigravitySample decides one request against the state read so far.
func (s Sampler) applyAntigravitySample(ctx context.Context, conn *sql.Conn, result *SampleResult, sessionID string, last time.Time, state antigravityCaptureState, route Reason, keyID string) (changed bool, next Generation, refusal *SampleError, err error) {
	next = state.Generation
	switch {
	case route != "":
		refusal = antigravitySampleNotOfficial()
		if route == ReasonNonSubscription || route == ReasonRouteConflict {
			changed, next, err = applyAntigravityBlockedRoute(ctx, conn, state, route, s.Scheduler.now().UTC())
		}
	case state.signedOut():
		refusal = antigravitySampleNotOfficial()
	case state.baseline.keyID != "" && keyID == "":
		// The previous comparison key is temporarily unavailable.
		refusal = &SampleError{Code: SampleProbeFailed}
	default:
		if state.baseline.keyID != "" && keyID != "" && keyID != state.baseline.keyID {
			next++
			err = invalidateAntigravity(ctx, conn, next, s.Scheduler.now().UTC(), InvalidatedIdentityKeyReset, !state.framesAt.IsZero())
			state.Generation = next
			state.Invalidation = InvalidatedIdentityKeyReset
			changed = true
		}
		if err == nil {
			var sampleChanged bool
			sampleChanged, refusal, err = s.updateAntigravitySample(ctx, conn, result, sessionID, last, state)
			changed = changed || sampleChanged
		}
	}
	return changed, next, refusal, err
}

// checkAntigravitySample is runAntigravitySample without the delivery guard,
// which only a write needs.
func (s Sampler) checkAntigravitySample(ctx context.Context, result SampleResult, sessionID string) (SampleResult, bool, error) {
	conn, err := s.Scheduler.Store.db.Conn(ctx)
	if err != nil {
		return result, false, err
	}
	defer conn.Close()
	last, err := selectedSession(ctx, conn, ClientAntigravity, sessionID)
	if err != nil {
		return result, false, err
	}
	if result.Action == SampleCancel {
		active, err := readAntigravitySample(ctx, conn, sampleActive)
		return result, err == nil && (active == nil || active.sessionID != sessionID), err
	}
	settings, err := LoadSettings(ctx, antigravityCaptureSettings{conn})
	if err != nil {
		return result, false, err
	}
	if refusal := antigravitySampleSelection(settings); refusal != nil {
		return result, false, refusal
	}
	state, err := readAntigravityCaptureState(ctx, conn)
	if err != nil {
		return result, false, err
	}
	dir, err := os.Open(s.StateRoot)
	if err != nil {
		return result, false, err
	}
	defer dir.Close()
	route := readAntigravityRoute(s.Scheduler.AntigravityHome)
	_, _, refusal, err := s.applyAntigravitySample(ctx, conn, &result, sessionID, last, state, route.reason, localAntigravityKeyID(int(dir.Fd())))
	if err == nil && refusal != nil {
		err = refusal
	}
	return result, err == nil, err
}

func antigravitySampleSelection(settings Settings) *SampleError {
	if !settings.ProbeEnabled {
		return &SampleError{Code: SampleProbeDisabled}
	}
	if !settings.ClientEnabled(ClientAntigravity) {
		return &SampleError{Code: SampleProbeDisabled, message: "Antigravity is not selected for quota reading"}
	}
	return nil
}

func antigravitySampleNotOfficial() *SampleError {
	return &SampleError{Code: SampleNotOfficial, message: "A verified personal subscription route is required for quota sampling"}
}

func (s Sampler) updateAntigravitySample(ctx context.Context, conn *sql.Conn, result *SampleResult, sessionID string, last time.Time, state antigravityCaptureState) (bool, *SampleError, error) {
	active, err := readAntigravitySample(ctx, conn, sampleActive)
	if err != nil {
		return false, nil, err
	}
	var stale *antigravitySample
	if active != nil && active.generation != state.Generation {
		stale = active
		active = nil
	}
	now := s.Scheduler.now
	if active != nil && active.sessionID == sessionID {
		if result.Action == SampleStart || active.status == MeasurementPendingFinish {
			active.setResult(result)
			return false, nil, nil
		}
		if active.status == MeasurementPendingStart || s.UsagePending == nil {
			return false, &SampleError{Code: SampleUnsettled}, nil
		}
		last, err = antigravityLastCall(ctx, conn, sessionID, last)
		if err != nil {
			return false, nil, err
		}
		pending, err := s.UsagePending(ctx, conn, string(ClientAntigravity), sessionID, last)
		if err != nil {
			return false, nil, err
		}
		if pending {
			return false, &SampleError{Code: SampleUnsettled}, nil
		}
		err = registerAntigravityFinish(ctx, conn, active, now)
		result.Status, result.StartedAt = active.status, active.startedAt
		return err == nil, nil, err
	}

	if result.Action == SampleFinish {
		latest, err := readAntigravitySample(ctx, conn, sampleLatest)
		if err != nil {
			return false, nil, err
		}
		if latest != nil && latest.generation == state.Generation && latest.sessionID == sessionID {
			latest.setResult(result)
			return false, nil, nil
		}
		if active != nil {
			return false, &SampleError{Code: SampleConflict}, nil
		}
		refusal, err := antigravityMissingSample(ctx, conn, state.Generation, sessionID, nil)
		return false, refusal, err
	}
	if active != nil {
		return false, &SampleError{Code: SampleConflict}, nil
	}
	if stale != nil {
		if err := deleteAntigravitySample(ctx, conn, stale.antigravitySampleBinding); err != nil {
			return false, nil, err
		}
	}
	if err := registerAntigravityStart(ctx, conn, sessionID, state.Generation, now); err != nil {
		return false, nil, err
	}
	result.Status = MeasurementPendingStart
	return true, nil, nil
}

func antigravitySampleNonce() (string, error) {
	var bytes [16]byte
	_, err := rand.Read(bytes[:])
	return hex.EncodeToString(bytes[:]), err
}

// antigravityLastCall also reads admitted rows: the session aggregate can be
// older than a call published since finish was registered. The scanner stores
// UTC, and stripping Z orders a whole second before its fractional suffixes.
func antigravityLastCall(ctx context.Context, q SampleUsageReader, sessionID string, last time.Time) (time.Time, error) {
	var latest sql.NullString
	err := q.QueryRowContext(ctx, `SELECT MAX(rtrim(event_at,'Z')) FROM usage_events WHERE client='antigravity' AND session_id=?`,
		sessionID).Scan(&latest)
	if err != nil || !latest.Valid {
		return last, err
	}
	at, err := time.Parse(timeLayout, latest.String+"Z")
	if err == nil && at.After(last) {
		last = at
	}
	return last, err
}
