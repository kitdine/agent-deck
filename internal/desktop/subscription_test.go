package desktop

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
)

func openSubscriptionStore(t *testing.T) *store.Store {
	t.Helper()
	core, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { core.Close() })
	return core
}

func recordOfficial(t *testing.T, core *store.Store, clients ...string) {
	t.Helper()
	for _, client := range clients {
		if err := core.RecordSelection(context.Background(), store.Selection{
			Client: client, ProviderName: "official", MultiplierSnapshot: "1",
			SelectedAt: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
		}); err != nil {
			t.Fatalf("RecordSelection: %v", err)
		}
	}
}

func saveQuotaSettings(t *testing.T, core *store.Store, mutate func(*quota.Settings)) {
	t.Helper()
	settings := quota.DefaultSettings()
	mutate(&settings)
	if err := quota.SaveSettings(context.Background(), core, settings); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
}

func recordQuotaWindow(t *testing.T, core *store.Store, obs quota.Observation) {
	t.Helper()
	if _, _, _, err := quota.NewStore(core.DB).Record(context.Background(), obs); err != nil {
		t.Fatalf("Record: %v", err)
	}
}

func subscriptionFor(t *testing.T, subscription SubscriptionSnapshot, client string) SubscriptionClient {
	t.Helper()
	for _, entry := range subscription.Clients {
		if entry.Client == client {
			return entry
		}
	}
	t.Fatalf("no %s client in %+v", client, subscription)
	return SubscriptionClient{}
}

func reasonIs(value *string, want quota.Reason) bool {
	return value != nil && *value == string(want)
}

func TestBuildSubscriptionReadingOffByDefaultKeepsStoredObservations(t *testing.T) {
	core := openSubscriptionStore(t)
	recordOfficial(t, core, "codex", "claude")
	now := time.Date(2026, 9, 10, 10, 0, 0, 0, time.UTC)
	recordQuotaWindow(t, core, quota.Observation{
		Client: quota.ClientClaude, WindowKey: quota.ClaudeWindowFiveHour, Source: quota.SourceClaudeStatusLine,
		ObservedAt: now.Add(-time.Minute), WindowMinutes: 300, UsedPercent: 40, ResetsAt: now.Add(3 * time.Hour),
	})

	subscription, err := Service{Home: t.TempDir()}.BuildSubscription(context.Background(), core, now)
	if err != nil {
		t.Fatalf("BuildSubscription: %v", err)
	}
	if !subscription.Available || len(subscription.Clients) != 2 {
		t.Fatalf("subscription = %+v, want both clients present, not an absent section", subscription)
	}
	for _, name := range []string{"codex", "claude"} {
		client := subscriptionFor(t, subscription, name)
		if !client.Applicable || !reasonIs(client.Failure, quota.ReasonProbeDisabled) || len(client.Windows) != 0 || client.ObservedAt != nil || !reasonIs(client.ResetAllowanceReason, quota.ReasonProbeDisabled) {
			t.Fatalf("%s = %+v, want reading off reported as probe_disabled with no figure", name, client)
		}
	}
	if !reasonIs(subscriptionFor(t, subscription, "codex").PlanReason, quota.ReasonProbeDisabled) {
		t.Fatal("codex plan_reason must be probe_disabled while reading is off")
	}
	windows, err := quota.NewStore(core.DB).Windows(context.Background(), quota.ClientClaude)
	if err != nil || len(windows) != 1 {
		t.Fatalf("stored windows = (%+v, %v), want the observation retained (requirements.md clause 2)", windows, err)
	}
}

func TestBuildSubscriptionReportsTheGateAndNeverProbedAsClientStates(t *testing.T) {
	core := openSubscriptionStore(t)
	saveQuotaSettings(t, core, func(s *quota.Settings) { s.ProbeEnabled = true })
	recordOfficial(t, core, "claude")

	subscription, err := Service{Home: t.TempDir()}.BuildSubscription(context.Background(), core, time.Now())
	if err != nil {
		t.Fatalf("BuildSubscription: %v", err)
	}
	codex := subscriptionFor(t, subscription, "codex")
	if codex.Applicable || !reasonIs(codex.ApplicableReason, quota.ReasonNotOfficial) || codex.Failure != nil || !reasonIs(codex.PlanReason, quota.ReasonNotOfficial) {
		t.Fatalf("codex = %+v, want not applicable with not_official", codex)
	}
	claude := subscriptionFor(t, subscription, "claude")
	if !claude.Applicable || !reasonIs(claude.Failure, quota.ReasonNeverProbed) || !reasonIs(claude.PlanReason, quota.ReasonNotReported) {
		t.Fatalf("claude = %+v, want applicable and never_probed", claude)
	}
}

func TestBuildSubscriptionIncludesOnlySelectedClientsAndReadingState(t *testing.T) {
	core := openSubscriptionStore(t)
	saveQuotaSettings(t, core, func(s *quota.Settings) {
		s.ProbeEnabled = true
		s.ProbeClients = []quota.Client{quota.ClientCodex}
	})
	recordOfficial(t, core, "codex", "claude")

	subscription, err := Service{Home: t.TempDir()}.BuildSubscription(context.Background(), core, time.Now())
	if err != nil {
		t.Fatalf("BuildSubscription: %v", err)
	}
	if !subscription.Reading || len(subscription.Clients) != 1 || subscription.Clients[0].Client != "codex" {
		t.Fatalf("subscription = %+v, want reading on with Codex only", subscription)
	}
}

func TestQuotaCommandSubscriptionCarriesFiguresInVendorOrderWithTheTightestWindow(t *testing.T) {
	core := openSubscriptionStore(t)
	saveQuotaSettings(t, core, func(s *quota.Settings) { s.ProbeEnabled = true })
	recordOfficial(t, core, "codex", "claude")
	now := time.Date(2026, 9, 10, 10, 0, 0, 0, time.UTC)
	observed := now.Add(-time.Minute)
	const account = "acct-secret-4711"

	recordQuotaWindow(t, core, quota.Observation{
		Client: quota.ClientCodex, AccountID: account, WindowKey: "codex", Source: quota.SourceCodex,
		ObservedAt: observed, VendorOrder: 0, WindowMinutes: 10080, UsedPercent: 40, ResetsAt: now.Add(48 * time.Hour),
	})
	recordQuotaWindow(t, core, quota.Observation{
		Client: quota.ClientCodex, AccountID: account, WindowKey: "codex_bengalfox", Source: quota.SourceCodex, Label: "GPT-5.3-Codex-Spark",
		ObservedAt: observed, VendorOrder: 1, WindowMinutes: 300, UsedPercent: 70, ResetsAt: now.Add(2 * time.Hour),
	})
	if err := quota.NewStore(core.DB).PutEnvelope(context.Background(), quota.EnvelopeRecord{
		Client: quota.ClientCodex, AccountID: account, Applicable: true, Source: quota.SourceCodex, ObservedAt: observed, Plan: "pro",
		ResetAllowance: quota.ResetAllowance{TotalReason: quota.ReasonNotReported, Remaining: 2, HasRemaining: true,
			Credits: []quota.ResetCredit{{Title: "Full reset", Status: "available", GrantedAt: now.Add(-24 * time.Hour), ExpiresAt: now.Add(24 * time.Hour)}}},
		Billing: quota.Billing{Balance: 12.5, HasBalance: true},
	}); err != nil {
		t.Fatalf("PutEnvelope: %v", err)
	}
	recordQuotaWindow(t, core, quota.Observation{
		Client: quota.ClientClaude, WindowKey: quota.ClaudeWindowFiveHour, Source: quota.SourceClaudeStatusLine,
		ObservedAt: observed, WindowMinutes: 300, UsedPercent: 22, ResetsAt: now.Add(3 * time.Hour),
	})

	subscription, err := Service{Home: t.TempDir(), Now: func() time.Time { return now }}.BuildQuotaCommandSubscription(context.Background(), core, nil)
	if err != nil {
		t.Fatalf("BuildSubscription: %v", err)
	}
	codex := subscriptionFor(t, subscription, "codex")
	if len(codex.Windows) != 2 || codex.Windows[0].Key != "codex" || codex.Windows[1].Key != "codex_bengalfox" {
		t.Fatalf("codex windows = %+v, want vendor order, not sorted by used share", codex.Windows)
	}
	if codex.TightestWindowKey == nil || *codex.TightestWindowKey != "codex_bengalfox" {
		t.Fatalf("tightest_window_key = %v, want codex_bengalfox", codex.TightestWindowKey)
	}
	if codex.Plan == nil || *codex.Plan != "pro" || !reasonIs(codex.Source, "codex_app_server") || !codex.AttributionConfirmed || codex.Stale {
		t.Fatalf("codex = %+v", codex)
	}
	allowance := codex.ResetAllowance
	if allowance == nil || allowance.Remaining == nil || *allowance.Remaining != 2 || allowance.Total != nil || !reasonIs(allowance.TotalReason, quota.ReasonNotReported) || len(allowance.Credits) != 1 || allowance.Credits[0].Key != "c1" {
		t.Fatalf("reset allowance = %+v", allowance)
	}
	claude := subscriptionFor(t, subscription, "claude")
	if !reasonIs(claude.Source, "claude_statusline") || claude.AttributionConfirmed || claude.ResetAllowance != nil || !reasonIs(claude.ResetAllowanceReason, quota.ReasonNotReported) {
		t.Fatalf("claude = %+v", claude)
	}

	encoded, err := json.Marshal(subscription)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	for _, forbidden := range []string{"account_id", account, "balance", "billing"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("subscription JSON carries %q (C11 excludes account_id and billing.balance): %s", forbidden, encoded)
		}
	}
}

// Codex PR #5 second review, P1: BuildSubscription derives the client-level
// observed_at from the newest window or envelope, so a widget dating the
// windows it actually displays needs each window's own observation instant,
// not the client's aggregate one -- especially after a partial update leaves
// the client's windows at different ages.
func TestBuildSubscriptionCarriesEachWindowsOwnObservedAt(t *testing.T) {
	core := openSubscriptionStore(t)
	saveQuotaSettings(t, core, func(s *quota.Settings) { s.ProbeEnabled = true })
	recordOfficial(t, core, "claude")
	older := time.Date(2026, 9, 10, 8, 0, 0, 0, time.UTC)
	newer := older.Add(time.Hour)

	recordQuotaWindow(t, core, quota.Observation{
		Client: quota.ClientClaude, WindowKey: quota.ClaudeWindowFiveHour, Source: quota.SourceClaudeStatusLine,
		ObservedAt: older, WindowMinutes: 300, UsedPercent: 80, ResetsAt: newer.Add(3 * time.Hour),
	})
	recordQuotaWindow(t, core, quota.Observation{
		Client: quota.ClientClaude, WindowKey: quota.ClaudeWindowSevenDay, Source: quota.SourceClaudeStatusLine,
		ObservedAt: newer, WindowMinutes: 10080, UsedPercent: 3, ResetsAt: newer.Add(6 * 24 * time.Hour),
	})

	subscription, err := Service{Home: t.TempDir()}.BuildSubscription(context.Background(), core, newer)
	if err != nil {
		t.Fatalf("BuildSubscription: %v", err)
	}
	claude := subscriptionFor(t, subscription, "claude")
	if len(claude.Windows) != 2 {
		t.Fatalf("windows = %+v, want both five_hour and seven_day", claude.Windows)
	}
	five, seven := claude.Windows[0], claude.Windows[1]
	if five.Key != quota.ClaudeWindowFiveHour || five.ObservedAt == nil || *five.ObservedAt != older.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("five_hour.ObservedAt = %v, want its own %v, not the client's newer aggregate", five.ObservedAt, older)
	}
	if seven.Key != quota.ClaudeWindowSevenDay || seven.ObservedAt == nil || *seven.ObservedAt != newer.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("seven_day.ObservedAt = %v, want its own %v", seven.ObservedAt, newer)
	}
	// The client-level field stays the newest-across-windows aggregate
	// (existing contract); it must not collapse to match either window.
	if claude.ObservedAt == nil || *claude.ObservedAt != newer.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("client.ObservedAt = %v, want the newest aggregate %v", claude.ObservedAt, newer)
	}
}

func TestBuildSubscriptionTightestWindowIsNullWithoutWindows(t *testing.T) {
	core := openSubscriptionStore(t)
	saveQuotaSettings(t, core, func(s *quota.Settings) { s.ProbeEnabled = true })
	recordOfficial(t, core, "codex")
	now := time.Date(2026, 9, 10, 10, 0, 0, 0, time.UTC)
	if err := quota.NewStore(core.DB).PutEnvelope(context.Background(), quota.EnvelopeRecord{
		Client: quota.ClientCodex, Applicable: true, Source: quota.SourceCodex, ObservedAt: now, PlanReason: quota.ReasonNotReported,
	}); err != nil {
		t.Fatalf("PutEnvelope: %v", err)
	}
	subscription, err := Service{Home: t.TempDir()}.BuildSubscription(context.Background(), core, now)
	if err != nil {
		t.Fatalf("BuildSubscription: %v", err)
	}
	codex := subscriptionFor(t, subscription, "codex")
	if codex.TightestWindowKey != nil || codex.Windows == nil || len(codex.Windows) != 0 {
		t.Fatalf("codex = %+v, want an empty windows array and a null tightest_window_key", codex)
	}
}

// Codex PR #5 ninth review, P2: provider.Service.Current already treats "no
// selection recorded" (sql.ErrNoRows) as a normal, errorless empty result,
// so a non-nil error from it is a genuine read failure. Swallowing it
// treated both clients as recordedOfficial=false, so agentdeck quota
// falsely reported "provider is not official" instead of surfacing the
// real read failure.
func TestQuotaCommandSubscriptionPropagatesProviderSelectionReadFailures(t *testing.T) {
	core := openSubscriptionStore(t)
	saveQuotaSettings(t, core, func(s *quota.Settings) { s.ProbeEnabled = true })
	if _, err := core.DB.ExecContext(context.Background(), "DROP TABLE operations"); err != nil {
		t.Fatalf("DROP TABLE operations: %v", err)
	}

	_, err := Service{Home: t.TempDir(), Now: func() time.Time { return time.Now() }}.BuildQuotaCommandSubscription(context.Background(), core, nil)
	if err == nil {
		t.Fatal("BuildSubscription succeeded despite an unreadable provider-selection table, want the read failure propagated instead of a false not_official gate result")
	}
}

func TestQuotaCommandSubscriptionFailureOnlyProjectionNamesAttemptSource(t *testing.T) {
	for _, tc := range []struct {
		name       string
		client     quota.Client
		retained   bool
		failure    quota.Reason
		wantSource string
	}{
		{"claude parse after statusline", quota.ClientClaude, true, quota.ReasonParseFailed, "claude_usage_prose"},
		{"claude first parse", quota.ClientClaude, false, quota.ReasonParseFailed, "claude_usage_prose"},
		{"claude first probe", quota.ClientClaude, false, quota.ReasonProbeFailed, "claude_usage_prose"},
		{"codex first parse", quota.ClientCodex, false, quota.ReasonParseFailed, "codex_app_server"},
		{"codex first probe", quota.ClientCodex, false, quota.ReasonProbeFailed, "codex_app_server"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			core := openSubscriptionStore(t)
			saveQuotaSettings(t, core, func(s *quota.Settings) { s.ProbeEnabled = true })
			recordOfficial(t, core, string(tc.client))
			failureAt := time.Date(2026, 9, 10, 11, 0, 0, 0, time.UTC)
			if tc.retained {
				recordQuotaWindow(t, core, quota.Observation{
					Client: tc.client, WindowKey: quota.ClaudeWindowFiveHour, Source: quota.SourceClaudeStatusLine,
					ObservedAt: failureAt.Add(-time.Minute), WindowMinutes: 300, UsedPercent: 30,
				})
			}
			qs := quota.NewStore(core.DB)
			if err := qs.PutEnvelopeFailure(context.Background(), tc.client, tc.failure, time.Time{}, time.Time{}, failureAt); err != nil {
				t.Fatalf("PutEnvelopeFailure: %v", err)
			}
			subscription, err := Service{Home: t.TempDir(), Now: func() time.Time { return failureAt }}.BuildQuotaCommandSubscription(context.Background(), core, nil)
			if err != nil {
				t.Fatalf("BuildSubscription: %v", err)
			}
			client := subscriptionFor(t, subscription, string(tc.client))
			if client.Source == nil || *client.Source != tc.wantSource {
				t.Errorf("source = %v, want failed attempt route %s", client.Source, tc.wantSource)
			}
			if client.ObservedAt == nil || *client.ObservedAt != failureAt.Format(time.RFC3339Nano) || !reasonIs(client.Failure, tc.failure) || len(client.Windows) != 0 {
				t.Fatalf("client = %+v, want failure-only projection at attempt instant", client)
			}
		})
	}
}

func TestQuotaCommandSubscriptionFailureStates(t *testing.T) {
	core := openSubscriptionStore(t)
	saveQuotaSettings(t, core, func(s *quota.Settings) { s.ProbeEnabled = true })
	recordOfficial(t, core, "codex", "claude")
	t1 := time.Date(2026, 9, 10, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	qs := quota.NewStore(core.DB)

	// Codex: a probe failure after a success keeps the last figure, with its
	// real age (C9).
	recordQuotaWindow(t, core, quota.Observation{
		Client: quota.ClientCodex, AccountID: "acct", WindowKey: "codex", Source: quota.SourceCodex,
		ObservedAt: t1, WindowMinutes: 300, UsedPercent: 55, ResetsAt: t1.Add(4 * time.Hour),
	})
	if err := qs.PutEnvelope(context.Background(), quota.EnvelopeRecord{Client: quota.ClientCodex, AccountID: "acct", Applicable: true, Source: quota.SourceCodex, ObservedAt: t1, Plan: "pro"}); err != nil {
		t.Fatalf("PutEnvelope: %v", err)
	}
	if err := qs.PutEnvelopeFailure(context.Background(), quota.ClientCodex, quota.ReasonProbeFailed, t2, t2.Add(5*time.Minute), t2); err != nil {
		t.Fatalf("PutEnvelopeFailure: %v", err)
	}
	// Claude: a parse failure after a success presents no figure
	// (requirements.md clause 6).
	recordQuotaWindow(t, core, quota.Observation{
		Client: quota.ClientClaude, WindowKey: quota.ClaudeWindowFiveHour, Source: quota.SourceClaudeProse,
		ObservedAt: t1, WindowMinutes: 300, UsedPercent: 30, ResetsAt: t1.Add(4 * time.Hour),
	})
	if err := qs.PutEnvelopeFailure(context.Background(), quota.ClientClaude, quota.ReasonParseFailed, t2, time.Time{}, t2); err != nil {
		t.Fatalf("PutEnvelopeFailure: %v", err)
	}

	subscription, err := Service{Home: t.TempDir(), Now: func() time.Time { return t2.Add(time.Hour) }}.BuildQuotaCommandSubscription(context.Background(), core, nil)
	if err != nil {
		t.Fatalf("BuildSubscription: %v", err)
	}
	codex := subscriptionFor(t, subscription, "codex")
	if len(codex.Windows) != 1 || !reasonIs(codex.Failure, quota.ReasonProbeFailed) || codex.ObservedAt == nil || *codex.ObservedAt != t1.Format(time.RFC3339Nano) || !codex.Stale {
		t.Fatalf("codex = %+v, want the last figure kept, observed at %v, stale, failure probe_failed", codex, t1)
	}
	claude := subscriptionFor(t, subscription, "claude")
	if len(claude.Windows) != 0 || !reasonIs(claude.Failure, quota.ReasonParseFailed) || claude.ObservedAt == nil || *claude.ObservedAt != t2.Format(time.RFC3339Nano) {
		t.Fatalf("claude = %+v, want no figure, failure parse_failed, observed at the failed attempt %v", claude, t2)
	}
}

// Codex PR #5 seventh review, P2: a status-line window observed after the
// envelope's last *success* but before a *later* prose failure was wrongly
// read as superseding that failure -- the comparison used rec.ObservedAt
// (the last success) instead of rec.FailureObservedAt (the failed attempt's
// own instant), hiding a genuinely newer failure.
func TestBuildSubscriptionStatusLineOlderThanALaterProseFailureDoesNotSupersedeIt(t *testing.T) {
	core := openSubscriptionStore(t)
	saveQuotaSettings(t, core, func(s *quota.Settings) { s.ProbeEnabled = true })
	recordOfficial(t, core, "claude")
	qs := quota.NewStore(core.DB)
	t1 := time.Date(2026, 9, 10, 10, 0, 0, 0, time.UTC)
	statusLineAt := t1.Add(30 * time.Minute)
	failureAt := t1.Add(time.Hour)

	// t1: prose succeeds.
	recordQuotaWindow(t, core, quota.Observation{
		Client: quota.ClientClaude, WindowKey: quota.ClaudeWindowFiveHour, Source: quota.SourceClaudeProse,
		ObservedAt: t1, WindowMinutes: 300, UsedPercent: 30, ResetsAt: t1.Add(4 * time.Hour),
	})
	if err := qs.PutEnvelope(context.Background(), quota.EnvelopeRecord{Client: quota.ClientClaude, Applicable: true, Source: quota.SourceClaudeProse, ObservedAt: t1}); err != nil {
		t.Fatalf("PutEnvelope: %v", err)
	}
	// statusLineAt (between t1 and failureAt): a status-line reading arrives.
	// It bypasses the envelope entirely, so rec.ObservedAt stays at t1.
	recordQuotaWindow(t, core, quota.Observation{
		Client: quota.ClientClaude, WindowKey: quota.ClaudeWindowFiveHour, Source: quota.SourceClaudeStatusLine,
		ObservedAt: statusLineAt, WindowMinutes: 300, UsedPercent: 35, ResetsAt: statusLineAt.Add(4 * time.Hour),
	})
	// failureAt: a later prose probe fails.
	if err := qs.PutEnvelopeFailure(context.Background(), quota.ClientClaude, quota.ReasonProbeFailed, failureAt, failureAt.Add(5*time.Minute), failureAt); err != nil {
		t.Fatalf("PutEnvelopeFailure: %v", err)
	}

	subscription, err := Service{Home: t.TempDir()}.BuildSubscription(context.Background(), core, failureAt.Add(time.Hour))
	if err != nil {
		t.Fatalf("BuildSubscription: %v", err)
	}
	claude := subscriptionFor(t, subscription, "claude")
	if !reasonIs(claude.Failure, quota.ReasonProbeFailed) {
		t.Fatalf("claude.Failure = %v, want probe_failed: the status-line reading at %v is older than the prose failure at %v and must not hide it", claude.Failure, statusLineAt, failureAt)
	}
}

func TestReadingOffSubscriptionReportsBothClients(t *testing.T) {
	subscription := ReadingOffSubscription()
	if !subscription.Available || len(subscription.Clients) != 2 {
		t.Fatalf("subscription = %+v", subscription)
	}
	for _, client := range subscription.Clients {
		if !reasonIs(client.Failure, quota.ReasonProbeDisabled) {
			t.Fatalf("%s = %+v, want probe_disabled", client.Client, client)
		}
	}
}

// seedQuota gives the complete canonical fixture a populated subscription
// section, so the decoders are exercised on every field and not only on two
// reading-off records.
func seedQuota(t *testing.T, root string) {
	t.Helper()
	ctx := context.Background()
	core, err := store.Open(ctx, root)
	if err != nil {
		t.Fatalf("Open core: %v", err)
	}
	defer func() {
		if closeErr := core.Close(); closeErr != nil {
			t.Fatalf("close core: %v", closeErr)
		}
	}()
	saveQuotaSettings(t, core, func(s *quota.Settings) { s.ProbeEnabled = true })
	observed := fixtureNow.Add(-2 * time.Minute)
	qs := quota.NewStore(core.DB)
	for _, obs := range []quota.Observation{
		{Client: quota.ClientCodex, AccountID: "fixture-account", WindowKey: "codex", Source: quota.SourceCodex,
			ObservedAt: observed, VendorOrder: 0, WindowMinutes: 10080, UsedPercent: 79, ResetsAt: fixtureNow.Add(5*24*time.Hour + 3*time.Hour)},
		{Client: quota.ClientCodex, AccountID: "fixture-account", WindowKey: "codex_bengalfox", Source: quota.SourceCodex, Label: "GPT-5.3-Codex-Spark",
			ObservedAt: observed, VendorOrder: 1, WindowMinutes: 300, UsedPercent: 12, ResetsAt: fixtureNow.Add(2*time.Hour + 40*time.Minute)},
		{Client: quota.ClientClaude, WindowKey: quota.ClaudeWindowFiveHour, Source: quota.SourceClaudeStatusLine,
			ObservedAt: observed, WindowMinutes: 300, UsedPercent: 22, ResetsAt: fixtureNow.Add(3*time.Hour + 20*time.Minute)},
		{Client: quota.ClientClaude, WindowKey: quota.ClaudeWindowSevenDay, Source: quota.SourceClaudeStatusLine,
			ObservedAt: observed, VendorOrder: 1, WindowMinutes: 10080, UsedPercent: 3, ResetsAt: fixtureNow.Add(6*24*time.Hour + 5*time.Hour)},
	} {
		if _, _, _, err := qs.Record(ctx, obs); err != nil {
			t.Fatalf("Record: %v", err)
		}
	}
	if err := qs.PutEnvelope(ctx, quota.EnvelopeRecord{
		Client: quota.ClientCodex, AccountID: "fixture-account", Applicable: true, Source: quota.SourceCodex, ObservedAt: observed, Plan: "prolite",
		ResetAllowance: quota.ResetAllowance{TotalReason: quota.ReasonNotReported, Remaining: 3, HasRemaining: true,
			Credits: []quota.ResetCredit{{Title: "Full reset", Status: "available", GrantedAt: fixtureNow.Add(-5 * 24 * time.Hour), ExpiresAt: fixtureNow.Add(25 * 24 * time.Hour)}}},
	}); err != nil {
		t.Fatalf("PutEnvelope: %v", err)
	}
}
