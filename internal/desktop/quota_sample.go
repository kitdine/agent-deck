package desktop

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/provider"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

func (s Service) SampleQuota(ctx context.Context, core *store.Store, lockTimeout time.Duration, action quota.SampleAction, client quota.Client, sessionID string) (quota.SampleResult, error) {
	var root *quota.RefreshCore
	stateRoot := s.StateRoot
	if client == quota.ClientAntigravity {
		var err error
		root, err = quota.OpenRefreshCore(ctx, stateRoot)
		if err != nil {
			return quota.SampleResult{}, err
		}
		defer root.Close()
		core, stateRoot = root.Core(), root.Root()
	}
	sampler := s.quotaSampler(core, stateRoot)
	sampler.AntigravityRoot, sampler.LockTimeout = root, lockTimeout
	result, err := sampler.Run(ctx, action, client, sessionID)
	if err != nil {
		return result, err
	}
	return result, s.valueCompletedSample(ctx, core, client, sessionID, &result)
}

// CheckQuotaSample answers a request from a core that is open for reading; see
// quota.Sampler.Check.
func (s Service) CheckQuotaSample(ctx context.Context, core *store.Store, action quota.SampleAction, client quota.Client, sessionID string) (quota.SampleResult, bool, error) {
	result, done, err := s.quotaSampler(core, s.StateRoot).Check(ctx, action, client, sessionID)
	if err != nil || !done {
		return result, false, err
	}
	return result, true, s.valueCompletedSample(ctx, core, client, sessionID, &result)
}

func (s Service) quotaSampler(core *store.Store, stateRoot string) quota.Sampler {
	return quota.Sampler{
		StateRoot: stateRoot,
		Scheduler: quota.Scheduler{
			Store: quota.NewWritableStore(core), Now: s.now, ClaudeHome: s.Home, AntigravityHome: s.Home,
			ProbeCodex: s.QuotaProbeCodex, ProbeClaudeProse: s.QuotaProbeClaudeProse,
		},
		Gate:         quotaSampleGate,
		UsagePending: usage.QuotaSampleUsagePending,
	}
}

func (s Service) valueCompletedSample(ctx context.Context, core *store.Store, client quota.Client, sessionID string, result *quota.SampleResult) (err error) {
	if result.Completion() != nil {
		report := usage.New(core, s.Home)
		report.Now = s.Now
		result.Valuation, err = report.CompletedSampleValuation(ctx, client, sessionID, result.Completion())
	}
	return err
}

func quotaSampleGate(ctx context.Context, tx *sql.Tx, client quota.Client, probeStartedAt time.Time) (quota.SampleGate, error) {
	settings, err := quota.LoadSettings(ctx, store.TransactionSettings{Tx: tx})
	if err != nil {
		return quota.SampleGate{}, err
	}
	gate := quota.SampleGate{ProbeEnabled: settings.ProbeEnabled && settings.ClientEnabled(client)}
	selection, err := store.CurrentProviderSnapshotTx(ctx, tx, string(client))
	if errors.Is(err, sql.ErrNoRows) {
		return gate, nil
	}
	if err != nil {
		return gate, err
	}
	gate.RecordedOfficial = !selection.SelectedAt.IsZero() && strings.EqualFold(selection.Name, provider.OfficialProviderName)
	gate.SelectedAt = selection.SelectedAt
	gate.RouteChanged = selection.Name != "" && !gate.RecordedOfficial && !gate.SelectedAt.IsZero()
	if gate.RouteChanged || !gate.RecordedOfficial || gate.SelectedAt.IsZero() {
		return gate, nil
	}

	observed, observedAt, ok, err := usage.LatestObservedProviderTx(ctx, tx, string(client))
	if err != nil {
		return gate, err
	}
	if ok && !observedAt.IsZero() && !observedAt.Before(gate.SelectedAt) {
		gate.ObservedKnown = true
		gate.ObservedOfficial = strings.EqualFold(observed, provider.OfficialProviderName)
	}
	if !probeStartedAt.IsZero() && (!gate.ObservedKnown || gate.ObservedOfficial) {
		// A later official observation does not erase affirmative evidence
		// that routing was non-official during this probe.
		gate.RouteChanged, err = usage.ObservedNonOfficialSinceTx(ctx, tx, string(client), probeStartedAt)
	}
	return gate, err
}
