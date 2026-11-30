package quota

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"
)

// ClaudeLocalProjection contains only display-safe identity and window data.
type ClaudeLocalProjection struct {
	Display        IdentityDisplay
	ReadAt         time.Time
	Windows        []Window
	SameAccount    bool
	ChangedAccount bool
	HasFileWindows bool
}

// ReadClaudeLocalProjection overlays the file on the caller's stored snapshot.
// A nil result means the stored projection should be used unchanged.
func (r *SnapshotReader) ReadClaudeLocalProjection(ctx context.Context, home, stateRoot string, stored []Window, now func() time.Time) (*ClaudeLocalProjection, error) {
	config, err := readClaudeLocalConfig(home)
	if err != nil || config.account == nil {
		return nil, nil
	}
	readAt := now()
	account := config.account
	email, local, masked, comparable := maskedIdentityEmail(account.email)
	if !comparable || account.organizationUUID == "" {
		return nil, nil
	}
	var comparison *claudeComparison
	if r.version.Schema >= identitySchemaVersion {
		comparison = existingClaudeComparison(stateRoot, email, account.organizationUUID)
	}
	evidence, changed, err := claudeBaselineEvidence(ctx, r.tx, comparison)
	if err != nil {
		return nil, err
	}
	if r.version.Schema >= identitySchemaVersion && evidence == 0 && !changed {
		var state IdentityState
		err := r.tx.QueryRowContext(ctx, `SELECT success_state FROM quota_identities WHERE client='claude'`).Scan(&state)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		changed = state == IdentitySignedOut || state == IdentityNonSubscription
	}
	file := config.localWindows(comparison)
	out := &ClaudeLocalProjection{
		Display: account.identityDisplay(local, masked), ReadAt: readAt,
		SameAccount: evidence == 1, ChangedAccount: changed, HasFileWindows: len(file.windows) > 0,
	}
	if out.SameAccount {
		out.Windows = slices.Clone(stored)
		if out.HasFileWindows && file.limitKeys != nil {
			at := file.windows[0].ObservedAt
			keep := make(map[string]bool, len(file.limitKeys))
			for _, key := range file.limitKeys {
				keep[key] = true
			}
			out.Windows = slices.DeleteFunc(out.Windows, func(w Window) bool {
				return isClaudeModelWindow(w.WindowKey) && !w.ObservedAt.After(at) && !keep[w.WindowKey]
			})
		}
	}
	byKey := make(map[string]int, len(out.Windows))
	for i, window := range out.Windows {
		byKey[window.WindowKey] = i
	}
	for _, observation := range file.windows {
		window := Window{
			WindowKey: observation.WindowKey, Label: observation.Label, VendorOrder: observation.VendorOrder,
			Source: observation.Source, ObservedAt: observation.ObservedAt, AccountEvidence: evidence,
			WindowMinutes: observation.WindowMinutes, WindowMinutesReason: observation.WindowMinutesReason,
			UsedPercent: observation.UsedPercent, ResetsAt: observation.ResetsAt,
		}
		if i, ok := byKey[window.WindowKey]; ok {
			prior := out.Windows[i]
			latest := Observation{ObservedAt: prior.ObservedAt, Source: prior.Source, UsedPercent: prior.UsedPercent}
			if !Accept(latest, observation) {
				continue
			}
			window.ObservedResetAt, window.HasObservedResetAt = prior.ObservedResetAt, prior.HasObservedResetAt
			if _, at, reset := ApplyObservation(&Stored{Latest: latest}, observation); reset {
				window.ObservedResetAt, window.HasObservedResetAt = at, true
			}
			out.Windows[i] = window
		} else {
			out.Windows = append(out.Windows, window)
		}
	}
	slices.SortFunc(out.Windows, func(a, b Window) int {
		if order := cmp.Compare(a.VendorOrder, b.VendorOrder); order != 0 {
			return order
		}
		return cmp.Compare(a.WindowKey, b.WindowKey)
	})
	return out, nil
}
