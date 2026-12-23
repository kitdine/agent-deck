package desktop

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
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
	t.Run("guardedRecovery", testClaudeGuardedRecovery)
	core := openSubscriptionStore(t)
	at := time.Date(2034, 3, 2, 10, 0, 0, 0, time.UTC)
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

// Exercise the actual scheduler and read-only projection. The only subprocess
// adapters are injected failures, so an absent config cannot launch Claude.
func testClaudeGuardedRecovery(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if err := os.Unsetenv("CLAUDE_CONFIG_DIR"); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	root := filepath.Join(t.TempDir(), "state")
	ctx := t.Context()
	core, err := quota.OpenRefreshCore(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	recordOfficial(t, core.Core(), "claude")
	settings := quota.DefaultSettings()
	settings.ProbeEnabled = true
	settings.ProbeClients = []quota.Client{quota.ClientClaude}
	if err = quota.SaveSettings(ctx, core.Core(), settings); err != nil {
		t.Fatal(err)
	}
	lock, err := store.AcquireQuotaRefreshLock(ctx, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	base := time.Date(2034, 3, 2, 10, 0, 0, 0, time.UTC)
	now := base
	path := filepath.Join(home, ".claude.json")
	write := func(at time.Time, windows string) {
		t.Helper()
		body := fmt.Sprintf(`{"oauthAccount":{"accountUuid":"fixture","emailAddress":"fixture@example.test","organizationUuid":"org-fixture","organizationType":"claude_max"},"cachedUsageUtilization":{"accountUuid":"fixture","fetchedAtMs":%d,"utilization":%s}}`, at.UnixMilli(), windows)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	probes := 0
	service := Service{Home: home, StateRoot: root, Now: func() time.Time { return now },
		QuotaProbeClaudeIdentity: func(context.Context, string) quota.IdentityObservation {
			return quota.IdentityObservation{Failure: quota.IdentityProbeFailed}
		},
		QuotaProbeClaudeProse: func(context.Context, time.Time, time.Duration) (quota.ClaudeProseResult, error) {
			probes++
			if probes == 2 {
				return quota.ClaudeProseResult{}, &quota.ClaudeFailureError{Kind: quota.ClaudeFailureSpawn}
			}
			return quota.ClaudeProseResult{}, &quota.ClaudeFailureError{Kind: quota.ClaudeFailureParse, Err: &quota.ProseParseError{Detail: quota.DetailMissingLine}}
		}}
	read := func(trigger quota.Trigger, confirmed, failed, partial bool) SubscriptionClient {
		t.Helper()
		deadline, cancel := context.WithTimeout(ctx, quota.RefreshTimeout)
		defer cancel()
		if _, _, _, err := service.RefreshQuotaCycle(deadline, core, lock, home, trigger, settings, time.Hour); err != nil {
			t.Fatal(err)
		}
		snapshot, err := service.BuildSubscription(ctx, core.Core(), now)
		if err != nil {
			t.Fatal(err)
		}
		card := subscriptionFor(t, snapshot, "claude")
		p := card.Presentation
		if p == nil || len(card.Windows) != 2 || len(p.Windows) != 2 || p.Failed != failed || p.Partial != partial || (card.Failure != nil) != failed || card.AttributionConfirmed != confirmed || (card.Identity != nil) != confirmed {
			t.Fatalf("at %v card %+v projection %+v", now, card, p)
		}
		return card
	}
	const both = `{"five_hour":{"utilization":82},"seven_day":{"utilization":21}}`
	write(base, both)
	read(quota.TriggerLocalOnly, true, false, false)
	// A broken file during a read-only comparison must suppress identity
	// without changing the already accepted windows or creating a new cycle.
	if err := os.WriteFile(path, []byte(`{"oauthAccount":`), 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := service.BuildSubscription(ctx, core.Core(), now)
	if err != nil {
		t.Fatal(err)
	}
	unconfirmed := subscriptionFor(t, snap, "claude")
	if len(unconfirmed.Windows) != 2 || unconfirmed.Identity != nil || unconfirmed.AttributionConfirmed || unconfirmed.PlanDisplay != nil || unconfirmed.Presentation.Confirmed {
		t.Fatal(unconfirmed)
	}
	write(base, both)
	now = base.Add(time.Minute)
	card := read(quota.TriggerManual, true, true, false)
	if probes != 1 || !reasonIs(card.FailureDetail, quota.Reason(quota.DetailMissingLine)) || card.ObservedAt == nil || *card.ObservedAt != base.Format(time.RFC3339Nano) || !reasonIs(card.Failure, quota.ReasonParseFailed) {
		t.Fatalf("probe count %d card %+v", probes, card)
	}
	now = base.Add(2 * time.Minute)
	write(now, `{"five_hour":{"utilization":19}}`)
	card = read(quota.TriggerLocalOnly, true, true, true)
	if !card.Presentation.Windows[1].Retained || card.Presentation.Windows[0].Retained {
		t.Fatal(card.Presentation)
	}
	now = base.Add(3 * time.Minute)
	write(now, both)
	read(quota.TriggerLocalOnly, true, false, false)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	now = base.Add(4 * time.Minute)
	card = read(quota.TriggerManual, false, true, false)
	if probes != 2 || card.PlanDisplay != nil || card.ObservedAt == nil || *card.ObservedAt != base.Add(3*time.Minute).Format(time.RFC3339Nano) {
		t.Fatal(probes, card)
	}
	now = base.Add(5 * time.Minute)
	write(now, both)
	read(quota.TriggerLocalOnly, true, false, false)
}

func TestClaudeRefreshAfterIdentityTransition(t *testing.T) {
	for _, scenario := range []string{"signout", "switch", "incomparable", "missing-email", "invalid-key", "api-key"} {
		t.Run(scenario, func(t *testing.T) {
			t.Setenv("CLAUDE_CONFIG_DIR", "")
			if err := os.Unsetenv("CLAUDE_CONFIG_DIR"); err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			home, root := t.TempDir(), filepath.Join(t.TempDir(), "state")
			core, err := quota.OpenRefreshCore(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer core.Close()
			recordOfficial(t, core.Core(), "claude")
			settings := quota.DefaultSettings()
			settings.ProbeEnabled, settings.StatusLineConsent = true, true
			settings.ProbeClients = []quota.Client{quota.ClientClaude}
			if err = quota.SaveSettings(ctx, core.Core(), settings); err != nil {
				t.Fatal(err)
			}
			lock, err := store.AcquireQuotaRefreshLock(ctx, root, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Release()
			base := time.Date(2034, 3, 2, 10, 0, 0, 0, time.UTC)
			now := base
			write := func(data string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cache := func(at time.Time, percent int, comparable bool) {
				t.Helper()
				fields := `,"emailAddress":"fixture@example.test","organizationUuid":"org-a"`
				if !comparable {
					fields = `,"emailAddress":"fixture@example.test"`
				}
				if scenario == "missing-email" {
					fields = `,"organizationUuid":"org-a"`
				}
				write(fmt.Sprintf(`{"oauthAccount":{"accountUuid":"a"%s},"cachedUsageUtilization":{"accountUuid":"a","fetchedAtMs":%d,"utilization":{"five_hour":{"utilization":%d},"seven_day":{"utilization":21}}}}`, fields, at.UnixMilli(), percent))
			}
			var probes int
			auth := quota.IdentityObservation{Failure: quota.IdentityIncomparable}
			svc := Service{Home: home, StateRoot: root, Now: func() time.Time { return now },
				QuotaProbeClaudeIdentity: func(context.Context, string) quota.IdentityObservation { return auth },
				QuotaProbeClaudeProse: func(context.Context, time.Time, time.Duration) (quota.ClaudeProseResult, error) {
					probes++
					if auth.State == quota.IdentitySignedOut || scenario == "api-key" {
						return quota.ClaudeProseResult{}, &quota.ClaudeFailureError{Kind: quota.ClaudeFailureSpawn}
					}
					cache(now, 39, scenario != "incomparable")
					return quota.ClaudeProseResult{Windows: []quota.Observation{{WindowKey: "five_hour", UsedPercent: 14, WindowMinutes: 300}, {WindowKey: "seven_day", UsedPercent: 32, WindowMinutes: 10080}}}, nil
				}}
			tick := func(d time.Duration, tr quota.Trigger) SubscriptionClient {
				t.Helper()
				now = base.Add(d)
				deadline, cancel := context.WithTimeout(ctx, quota.RefreshTimeout)
				defer cancel()
				if _, _, _, err := svc.RefreshQuotaCycle(deadline, core, lock, home, tr, settings, time.Hour); err != nil {
					t.Fatal(err)
				}
				view, err := svc.BuildSubscription(ctx, core.Core(), now)
				if err != nil {
					t.Fatal(err)
				}
				return subscriptionFor(t, view, "claude")
			}
			if scenario == "incomparable" || scenario == "missing-email" || scenario == "invalid-key" {
				if scenario == "invalid-key" {
					if err := os.WriteFile(filepath.Join(root, "quota-identity.key"), []byte("unusable"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				for i := 0; i < 5; i++ {
					c := tick(time.Duration(i)*30*time.Second, quota.TriggerBackground)
					cli, err := svc.BuildQuotaCommandSubscription(ctx, core.Core(), func(ctx context.Context, q *quota.SnapshotReader, w []quota.Window) (*quota.ClaudeLocalProjection, error) {
						return q.ReadClaudeLocalProjection(ctx, home, root, w, svc.Now)
					})
					if err != nil {
						t.Fatal(err)
					}
					for idx, card := range []SubscriptionClient{c, subscriptionFor(t, cli, "claude")} {
						percent, source := 14.0, quota.Reason("claude_usage_prose")
						// The public CLI keeps its unsigned file preview when the file
						// account is readable but the private comparison key is not.
						if idx == 1 && scenario == "invalid-key" {
							percent, source = 39, "claude_local_cache"
						}
						if probes != 1 || card.AttributionConfirmed || card.Failure != nil || len(card.Windows) != 2 || card.Windows[0].UsedPercent == nil || *card.Windows[0].UsedPercent != percent || !reasonIs(card.Source, source) || card.ObservedAt == nil || *card.ObservedAt != base.Format(time.RFC3339Nano) {
							t.Fatalf("round %d probes=%d card=%+v", i, probes, card)
						}
					}
				}
				return
			}
			cache(base, 82, true)
			if c := tick(0, quota.TriggerLocalOnly); !c.AttributionConfirmed || len(c.Windows) != 2 {
				t.Fatal(c)
			}
			const m = time.Minute
			switch scenario {
			case "switch":
				write(`{"oauthAccount":{"accountUuid":"b","emailAddress":"other@example.test","organizationUuid":"org-b"}}`)
				if c := tick(m, quota.TriggerLocalOnly); len(c.Windows) != 0 {
					t.Fatal(c)
				}
			case "signout":
				write("{}")
				auth = quota.IdentityObservation{State: quota.IdentitySignedOut}
				if c := tick(6*m, quota.TriggerBackground); len(c.Windows) != 0 {
					t.Fatal(c)
				}
			case "api-key":
				write("{}")
				auth = quota.IdentityObservation{State: quota.IdentityNonSubscription}
				if c := tick(6*m, quota.TriggerBackground); len(c.Windows) != 0 || !c.Presentation.Paused {
					t.Fatal(c)
				}
				for i, failure := range []quota.IdentityFailure{quota.IdentityProbeFailed, quota.IdentityParseFailed} {
					auth = quota.IdentityObservation{Failure: failure}
					if c := tick(time.Duration(12+i*30)*m, quota.TriggerBackground); len(c.Windows) != 0 || !c.Presentation.Paused || c.Identity != nil {
						t.Fatal(failure, c)
					}
					var got string
					if err := core.Core().DB.QueryRow("SELECT attempt_failure FROM quota_identities WHERE client='claude'").Scan(&got); err != nil || got != string(failure) {
						t.Fatal("failure not exercised", got, err)
					}
				}
				write(`{"oauthAccount":{"accountUuid":"a","emailAddress":"fixture@example.test","organizationUuid":"org-a"}}`)
				c := tick(43*m, quota.TriggerLocalOnly)
				if c.QuotaContext != nil || len(c.Windows) != 2 || !c.AttributionConfirmed || c.ObservedAt == nil || *c.ObservedAt != base.Format(time.RFC3339Nano) {
					t.Fatal("old invalidation or lost reading", c)
				}
				return
			}
			auth = quota.IdentityObservation{}
			before := probes
			cache(base, 82, true)
			resume := 7 * m
			if scenario == "switch" {
				resume = 2 * m
			} // the rejected file still looks fresh
			if c := tick(resume, quota.TriggerLocalOnly); len(c.Windows) != 0 || probes != before {
				t.Fatal("replayed rejected version", c, probes)
			}
			c := tick(resume+m, quota.TriggerBackground)
			if probes != before+1 || len(c.Windows) != 2 || !c.AttributionConfirmed || c.QuotaContext != nil || *c.Windows[0].UsedPercent != 39 || c.ObservedAt == nil || *c.ObservedAt != now.Format(time.RFC3339Nano) {
				t.Fatalf("background recovery probes=%d card=%+v", probes, c)
			}
			var open bool
			if err := core.Core().DB.QueryRow("SELECT capture_gate='open' AND confirmed_generation=context_generation FROM quota_envelopes_v2 WHERE client='claude'").Scan(&open); err != nil || !open {
				t.Fatal("capture gate not open", err)
			}
			cache(base, 82, true)
			c = tick(resume+2*m, quota.TriggerManual)
			if probes != before+2 || len(c.Windows) != 2 || *c.Windows[0].UsedPercent != 39 {
				t.Fatal("manual recovery", probes, c)
			}
		})
	}
}
