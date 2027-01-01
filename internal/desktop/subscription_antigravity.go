package desktop

import (
	"context"
	"database/sql"
	"time"

	"github.com/kitdine/agent-deck/internal/quota"
)

func (s Service) subscriptionAntigravity(ctx context.Context, reader *quota.SnapshotReader, tx *sql.Tx, settings quota.Settings, reading quota.ObservationClock, projectRetention bool) (SubscriptionClient, bool, error) {
	const client = quota.ClientAntigravity
	now := reading.Wall
	out := SubscriptionClient{
		Client: string(client), Applicable: true, Windows: []SubscriptionWindow{},
		PlanReason: reasonText(quota.ReasonNotReported), ResetAllowanceReason: reasonText(quota.ReasonNotReported),
	}
	gate := quota.AntigravityGate(s.Home, settings)
	if gate == quota.ReasonProbeDisabled {
		out.Failure = reasonText(gate)
		return out, false, nil
	}
	usage, _, err := reader.Usage(ctx, client)
	if err != nil {
		return out, false, err
	}
	transient := gate != usage.Envelope.ApplicableReason
	currentKey := false
	if projectRetention {
		facts, err := reader.DesktopRetention(ctx, s.StateRoot, client, reading, settings.ProbeInterval)
		if err != nil {
			return out, false, err
		}
		out.Presentation = &facts
		if facts.KeyState == quota.KeyReplaced {
			// Even a blocked or unreadable route can have a suspended account
			// binding. Withdraw it before considering the route disposition.
			out.QuotaContext = &SubscriptionContext{now.UTC().Format(time.RFC3339Nano), string(quota.InvalidatedIdentityKeyReset)}
			return out, true, nil
		}
		currentKey = facts.KeyState == quota.KeyMatched
		transient = transient || facts.Comparison == quota.AccountIncomparable
	}
	// The invalidation stays on record until a new observation is published,
	// and the quota command reports it until then. The desktop already shows
	// the readings from before the pause again, and keeps them while the route
	// cannot be read.
	resumed := false
	if !s.QuotaCommand && (gate == "" || gate == quota.ReasonRouteUnknown) && usage.Antigravity.Invalidation == quota.InvalidatedNonSubscription {
		if resumed, err = reader.AntigravityResumed(ctx, usage); err != nil {
			return out, false, err
		}
	}
	if at := timeText(usage.Antigravity.InvalidatedAt); at != nil && !resumed {
		out.QuotaContext = &SubscriptionContext{*at, string(usage.Antigravity.Invalidation)}
	}
	if gate != "" {
		if out.QuotaContext == nil {
			if (gate == quota.ReasonNonSubscription || gate == quota.ReasonRouteConflict) && !usage.Envelope.ObservedAt.IsZero() {
				out.QuotaContext = &SubscriptionContext{now.UTC().Format(time.RFC3339Nano), string(quota.InvalidatedNonSubscription)}
			} else {
				out.Applicable = false
				out.ApplicableReason = reasonText(gate)
			}
		}
		return out, transient, nil
	}
	if err := projectSubscriptionFacts(ctx, &out, reader, tx, client, usage, now, settings.ProbeInterval); err != nil {
		return out, false, err
	}
	if !projectRetention {
		var replacedKey bool
		currentKey, replacedKey, err = reader.AntigravityKeyState(ctx, s.StateRoot)
		if err != nil {
			return out, false, err
		}
		if replacedKey {
			out.Identity = nil
			out.QuotaContext = &SubscriptionContext{now.UTC().Format(time.RFC3339Nano), string(quota.InvalidatedIdentityKeyReset)}
			return out, true, nil
		}
	}
	if !currentKey && out.Identity != nil && out.Identity.State == string(quota.IdentityIdentified) {
		out.Identity.Freshness = "last_read"
		out.Identity.CurrentUntil = nil
		transient = true
	}
	if resumed {
		out.QuotaContext = nil
	}
	rec := usage.Envelope
	// A generation change clears Credits. The window invalidation marker can
	// still be present after a new Credits read in the current generation.
	if !rec.CreditsObservedAt.IsZero() {
		if rec.CreditsAccountEvidence == 0 || currentKey {
			reported := true
			out.CreditsReported, out.CreditsSource = &reported, optional("antigravity_credits")
		} else {
			transient = true
		}
	}
	if out.QuotaContext != nil {
		return out, transient, nil
	}
	rows, err := reader.Windows(ctx, client)
	if err != nil {
		return out, false, err
	}
	windows := make([]quota.Window, 0, len(rows))
	for _, row := range rows {
		if !row.Disabled {
			windows = append(windows, row)
		}
	}
	if rec.Failure != "" {
		out.Failure = reasonText(rec.Failure)
		if rec.Failure == quota.ReasonParseFailed && usage.Detail == quota.DetailShapeInvalid {
			out.FailureDetail = optional(string(usage.Detail))
		}
	}
	if len(windows) == 0 {
		if out.Failure == nil {
			out.Failure = reasonText(quota.ReasonNeverProbed)
			// Selecting the client can create a blocked envelope before any route
			// is observed. Its empty reason cannot version a local personal-route read.
			state := usage.Antigravity
			confirmedRoute := state.Gate == quota.CaptureOpen && state.ConfirmedGeneration == state.Generation
			if !confirmedRoute && !rec.Applicable && rec.ObservedAt.IsZero() && out.Identity == nil && out.CreditsReported == nil {
				transient = true
			}
		}
		out.ObservedAt = timeText(rec.FailureObservedAt)
		return out, transient, nil
	}

	source, at := newestWindowSource(windows)
	out.Source, out.ObservedAt = sourceText(source), timeText(at)
	out.Stale = quota.Stale(now, windows, settings.ProbeInterval)
	var tightest *quota.Window
	var observedResetAt time.Time
	for i := range windows {
		window := &windows[i]
		projected := subscriptionWindow(client, *window)
		projected.antigravity = true
		projected.RemainingAmount, projected.PoolKey, projected.PrecisionPP = window.RemainingAmount, window.PoolKey, window.PrecisionPP
		if !window.UsedPercentKnown {
			projected.UsedPercent = nil
		} else if tightest == nil || window.UsedPercent > tightest.UsedPercent {
			tightest = window
		}
		if window.HasObservedResetAt && window.ObservedResetAt.After(observedResetAt) {
			observedResetAt = window.ObservedResetAt
		}
		out.Windows = append(out.Windows, projected)
	}
	if tightest != nil {
		out.TightestWindowKey = &tightest.WindowKey
	}
	out.ObservedResetAt = timeText(observedResetAt)
	if currentKey {
		projectWindowAttribution(&out, windows)
		if out.AttributionConfirmed && out.Identity.PlanDisplay != nil && out.Identity.PlanDisplay.Name != nil {
			out.PlanDisplay, out.Plan, out.PlanReason = out.Identity.PlanDisplay, out.Identity.PlanDisplay.Name, nil
		}
	}
	return out, transient, nil
}
