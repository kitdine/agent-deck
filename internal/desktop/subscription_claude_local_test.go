package desktop

import (
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/quota"
)

func TestClaudeLocalWindowProjectionAttribution(t *testing.T) {
	core := openSubscriptionStore(t)
	at := time.Now().UTC().Truncate(time.Millisecond)
	projectionSeed(t, core, at)
	seedClaudeProjectionIdentity(t, core, at)
	recordQuotaWindow(t, core, quota.Observation{
		Client: quota.ClientClaude, Source: quota.SourceClaudeLocalCache, WindowKey: "seven_day_model:fable",
		WindowMinutes: 10080, Label: "Fable", VendorOrder: 2, AccountEvidence: 1,
		ObservedAt: at.Add(time.Second), UsedPercent: 55, ResetsAt: at.Add(time.Hour),
	})
	read := func(now time.Time, confirmed bool, association *string) SubscriptionClient {
		t.Helper()
		snap, err := (Service{}).BuildSubscription(t.Context(), core, now)
		if err != nil {
			t.Fatal(err)
		}
		claude := subscriptionFor(t, snap, "claude")
		if len(claude.Windows) > 0 || association == nil {
			if claude.Identity != nil || claude.AttributionConfirmed || claude.PlanDisplay != nil {
				t.Fatal("unproven attribution", claude)
			}
			return claude
		}
		if claude.Identity == nil || claude.AttributionConfirmed != confirmed {
			t.Fatalf("incorrect identity or attribution: %+v", claude)
		}
		got := claude.Identity.QuotaAssociation
		if (association == nil && got != nil) || (association != nil && (got == nil || *got != *association)) {
			t.Fatalf("association=%v, want %v; identity=%+v", got, association, claude.Identity)
		}
		return claude
	}
	unconfirmed := optional("unconfirmed")
	now := at.Add(time.Minute)
	mixed := read(now, false, unconfirmed)
	if len(mixed.Windows) != 2 || !reasonIs(mixed.Windows[0].Source, "claude_statusline") ||
		!reasonIs(mixed.Windows[1].Source, "claude_local_cache") || !reasonIs(mixed.Windows[1].Label, "Fable") ||
		!reasonIs(mixed.Source, "claude_local_cache") || !reasonIs(mixed.ObservedAt, quota.Reason(at.Add(time.Second).Format(time.RFC3339Nano))) ||
		!reasonIs(mixed.TightestWindowKey, "seven_day_model:fable") {
		t.Fatalf("incorrect mixed-source presentation: %+v", mixed)
	}
	projectionSQL(t, core, `UPDATE quota_windows_v2 SET account_evidence=1 WHERE client='claude' AND window_key='five_hour'`)
	read(now, false, unconfirmed)
	cli, err := (Service{Now: func() time.Time { return now }}).BuildQuotaCommandSubscription(t.Context(), core, nil)
	if err != nil || !subscriptionFor(t, cli, "claude").AttributionConfirmed {
		t.Fatalf("legacy quota attribution changed: %v", err)
	}
	read(at.Add(11*time.Minute), false, unconfirmed)
	projectionSQL(t, core, `UPDATE quota_identities SET success_state='signed_out' WHERE client='claude'`)
	read(now, false, nil)
	projectionSQL(t, core, `UPDATE quota_identities SET success_state='identified' WHERE client='claude'`)
	projectionSQL(t, core, `DELETE FROM quota_windows_v2 WHERE client='claude'`)
	empty := read(now, false, unconfirmed)
	if len(empty.Windows) != 0 || !reasonIs(empty.Failure, quota.ReasonNeverProbed) || !reasonIs(empty.ResetAllowanceReason, quota.ReasonNeverProbed) {
		t.Fatalf("incorrect never-observed projection: %+v", empty)
	}
}

func TestClaudeLocalWindowProjectionAfterInvalidation(t *testing.T) {
	core := openSubscriptionStore(t)
	at := time.Now().UTC()
	recordOfficial(t, core, "claude")
	saveQuotaSettings(t, core, func(settings *quota.Settings) { settings.ProbeEnabled = true })
	seedClaudeProjectionIdentity(t, core, at)
	for _, reason := range []quota.ContextInvalidation{
		quota.InvalidatedContextChanged, quota.InvalidatedSignedOut, quota.InvalidatedNonSubscription, quota.InvalidatedIdentityKeyReset,
	} {
		t.Run(string(reason), func(t *testing.T) {
			projectionSQL(t, core, `INSERT INTO quota_envelopes_v2(client,context_generation,invalidated_at,invalidated_reason,
				capture_gate,failure,failure_detail,failure_observed_at) VALUES('claude',1,?,?,'blocked','parse_failed','missing_line',?)
				ON CONFLICT(client) DO UPDATE SET invalidated_reason=excluded.invalidated_reason`,
				at.Format(time.RFC3339Nano), reason, at.Add(time.Second).Format(time.RFC3339Nano))
			snap, err := (Service{}).BuildSubscription(t.Context(), core, at.Add(time.Second))
			if err != nil {
				t.Fatal(err)
			}
			claude := subscriptionFor(t, snap, "claude")
			if claude.QuotaContext == nil || claude.QuotaContext.Reason != string(reason) || claude.Failure != nil ||
				claude.FailureDetail != nil || claude.Source != nil || claude.ObservedAt != nil || claude.TightestWindowKey != nil ||
				claude.Windows == nil || len(claude.Windows) != 0 || claude.AttributionConfirmed ||
				!reasonIs(claude.ResetAllowanceReason, quota.ReasonNotReported) || !reasonIs(claude.PlanReason, quota.ReasonNotReported) {
				t.Fatalf("incorrect invalidated projection: %+v", claude)
			}
		})
	}
}

func TestClaudeLocalWindowSupersedesFailureInProjectionAndAlerts(t *testing.T) {
	core := openSubscriptionStore(t)
	at := time.Now().UTC().Truncate(time.Second)
	recordOfficial(t, core, "claude")
	saveQuotaSettings(t, core, func(settings *quota.Settings) { settings.ProbeEnabled = true })
	seedClaudeProjectionIdentity(t, core, at)
	projectionSQL(t, core, `INSERT INTO quota_envelopes_v2(client,source,observed_at,failure,failure_detail,failure_observed_at)
		VALUES('claude','claude_local_cache',?,'parse_failed','missing_line',?)`,
		at.Add(time.Minute).Format(time.RFC3339Nano), at.Format(time.RFC3339Nano))
	assertAt := func(observed time.Time, wantSuperseded bool) {
		t.Helper()
		recordQuotaWindow(t, core, quota.Observation{
			Client: quota.ClientClaude, Source: quota.SourceClaudeLocalCache, WindowKey: "five_hour",
			WindowMinutes: 300, UsedPercent: 85, ObservedAt: observed, ResetsAt: at.Add(time.Hour), AccountEvidence: 1,
		})
		now := at.Add(2 * time.Minute)
		snap, err := (Service{}).BuildSubscription(t.Context(), core, now)
		if err != nil {
			t.Fatal(err)
		}
		claude := subscriptionFor(t, snap, "claude")
		alerts, err := quota.DueAlerts(t.Context(), quota.NewStore(core.DB), true, map[quota.Client]bool{quota.ClientClaude: true},
			quota.AlertConfig{Enabled: true, Thresholds: []float64{80}}, now)
		if err != nil || (len(alerts) == 1) != wantSuperseded {
			t.Fatalf("incorrect alerts: %+v, %v, want one=%v", alerts, err, wantSuperseded)
		}
		if len(claude.Windows) != 1 || claude.Identity != nil || claude.AttributionConfirmed || claude.Presentation == nil || !claude.Presentation.Failed || !reasonIs(claude.Source, "claude_local_cache") || claude.ObservedAt == nil || *claude.ObservedAt != observed.Format(time.RFC3339Nano) {
			t.Fatalf("unclassified cache must keep the number and failure: %+v", claude)
		}
		cli, err := (Service{Now: func() time.Time { return now }}).BuildQuotaCommandSubscription(t.Context(), core, nil)
		if err != nil {
			t.Fatal(err)
		}
		legacy := subscriptionFor(t, cli, "claude")
		if (legacy.Failure == nil) != wantSuperseded || (len(legacy.Windows) == 1) != wantSuperseded {
			t.Fatal("CLI recovery changed", legacy)
		}
	}
	assertAt(at.Add(-time.Second), false)
	assertAt(at, false)
	assertAt(at.Add(time.Second), true)
}
