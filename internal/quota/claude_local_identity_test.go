package quota

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestClaudeLocalIdentityKeepsLegacyBaseline(t *testing.T) {
	useDefaultClaudeConfigDir(t)
	_, root, lock := refreshFixture(t)
	ctx := t.Context()
	home := t.TempDir()
	sample, err := os.ReadFile(sampleClaudeConfig)
	if err != nil {
		t.Fatal(err)
	}
	path := writeClaudeConfig(t, home, sample)
	mtime := time.Unix(123456789, 0)
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	config, err := readClaudeLocalConfig(home)
	if err != nil {
		t.Fatal(err)
	}
	status := fmt.Appendf(nil, `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":%q,"orgId":%q}`,
		config.account.email, config.account.organizationUUID)
	legacy := classifyClaudeIdentity(status, func(email, org string) (*claudeComparison, error) {
		return compareClaudeIdentity(root.root, email, org)
	})
	now := time.UnixMilli(config.usage.FetchedAtMS).UTC().Add(3 * time.Second)
	local := config.identity(root.root, now)
	if legacy.claude == nil || local.claude == nil || *local.claude != *legacy.claude {
		t.Fatal("the same identity derives a different comparison value")
	}

	auth, idCalls, usageCalls := IdentityObservation{State: IdentitySignedOut}, 0, 0
	s := Scheduler{Store: root.store, Interval: time.Minute, Now: func() time.Time { return now },
		ProbeClaudeIdentity: func(context.Context, string) IdentityObservation { idCalls++; return auth },
		ProbeClaudeProse: func(_ context.Context, at time.Time, _ time.Duration) (ClaudeProseResult, error) {
			usageCalls++
			return ClaudeProseResult{Windows: []Observation{{WindowKey: "five_hour", WindowMinutes: 300, UsedPercent: 71, ResetsAt: at.Add(time.Hour)}}}, nil
		},
	}
	run := func(trigger Trigger) ClaudeContext {
		t.Helper()
		cycle, guard, err := s.RunRefresh(refreshContext(t), root, lock, trigger, map[Client]Reason{ClientClaude: ""})
		if err != nil || guard == nil {
			t.Fatal("refresh failed", err)
		}
		state, err := s.Store.CommittedClaudeContext(ctx, cycle)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	run(TriggerManual)
	auth = legacy
	now = now.Add(time.Second)
	confirmed := run(TriggerManual)
	if confirmed.Gate != CaptureOpen || confirmed.Generation == 0 || confirmed.Generation != confirmed.ConfirmedGeneration {
		t.Fatal("legacy baseline was not confirmed", confirmed)
	}
	var legacyCorrelation string
	if err := root.core.DB.QueryRow(`SELECT baseline_correlation FROM quota_identities WHERE client='claude'`).Scan(&legacyCorrelation); err != nil {
		t.Fatal(err)
	}
	// Migration 39 leaves a pre-existing identity's source empty.
	if _, err := root.core.DB.Exec(`UPDATE quota_identities SET identity_source='' WHERE client='claude'`); err != nil {
		t.Fatal(err)
	}
	s.ClaudeHome = home
	for range 2 {
		now = now.Add(10 * time.Second)
		clockCalls := 0
		s.Now = func() time.Time {
			clockCalls++
			if clockCalls == 1 {
				return now
			}
			return now.Add(time.Millisecond)
		}
		if actual := run(TriggerBackground); actual != confirmed {
			t.Fatal("reading the local baseline triggered reconfirmation", actual, confirmed)
		}
		row, err := s.scheduleState(ctx, ClientClaude)
		if err != nil || row.identity.Source != PlanSourceClaudeLocalConfig ||
			!row.identity.ObservedAt.Equal(now.Add(time.Millisecond)) || row.identity.SuccessState != IdentityIdentified {
			t.Fatal("identity wasn't observed at the read time", row.identity.ObservedAt, row.identity.Source, err)
		}
	}
	var source, storedCorrelation string
	var windows int
	if err := root.core.DB.QueryRow(`SELECT identity_source,baseline_correlation,(SELECT count(*) FROM quota_windows_v2)
		FROM quota_identities WHERE client='claude'`).Scan(&source, &storedCorrelation, &windows); err != nil {
		t.Fatal(err)
	}
	if legacyCorrelation == "" || storedCorrelation != legacyCorrelation || source != "claude_local_config" || windows != 3 || idCalls != 2 || usageCalls != 2 {
		t.Fatal("local refresh spent a subprocess interval, changed the legacy baseline, or failed to merge cache windows")
	}
}

func TestClaudeLocalIdentityFallbackClassification(t *testing.T) {
	useDefaultClaudeConfigDir(t)
	for _, tc := range []struct {
		name, config, status string
		state                IdentityState
		failure              IdentityFailure
		invalidated          ContextInvalidation
		custom               bool
	}{
		{name: "oauth-absent", config: `{"cachedUsageUtilization":{}}`, status: `{"loggedIn":false}`,
			state: IdentitySignedOut, invalidated: InvalidatedSignedOut},
		{name: "comparison-unavailable", config: `{"oauthAccount":{"emailAddress":"fixture@example.test"}}`,
			status: `{"loggedIn":true,"authMethod":"api_key","apiProvider":"firstParty"}`,
			state:  IdentityNonSubscription, invalidated: InvalidatedNonSubscription},
		{name: "malformed", config: `{"oauthAccount":`, status: `{"loggedIn":null}`, failure: IdentityParseFailed},
		{name: "G2-disabled", config: `{"oauthAccount":{"emailAddress":"fixture@example.test","organizationUuid":"fixture-org"}}`,
			status: `{"loggedIn":false}`, state: IdentitySignedOut, invalidated: InvalidatedSignedOut, custom: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, root, lock := refreshFixture(t)
			ctx := t.Context()
			home := t.TempDir()
			writeClaudeConfig(t, home, []byte(tc.config))
			if tc.custom {
				t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
			}
			now := time.Now().UTC()
			calls := 0
			s := Scheduler{Store: root.store, ClaudeHome: home, Interval: time.Minute, MaxBackoff: time.Hour, Now: func() time.Time { return now },
				ProbeClaudeIdentity: func(_ context.Context, path string) IdentityObservation {
					calls++
					return classifyClaudeIdentity([]byte(tc.status), func(email, org string) (*claudeComparison, error) {
						return compareClaudeIdentity(path, email, org)
					})
				},
				ProbeClaudeProse: func(_ context.Context, _ time.Time, _ time.Duration) (ClaudeProseResult, error) {
					return ClaudeProseResult{}, &ClaudeFailureError{Kind: ClaudeFailureParse}
				},
			}
			run := func(trigger Trigger) ClaudeContext {
				t.Helper()
				cycle, guard, err := s.RunRefresh(refreshContext(t), root, lock, trigger, map[Client]Reason{ClientClaude: ""})
				if err != nil || guard == nil {
					t.Fatal("refresh failed", err)
				}
				state, err := root.store.CommittedClaudeContext(ctx, cycle)
				if err != nil {
					t.Fatal(err)
				}
				return state
			}
			state := run(TriggerBackground)
			row, err := s.scheduleState(ctx, ClientClaude)
			if err != nil || calls != 1 || state.Invalidation != tc.invalidated ||
				row.identity.SuccessState != tc.state || row.identity.Failure != tc.failure || row.identity.Source != PlanSourceClaudeAuthStatus {
				t.Fatalf("wrong fallback: calls=%d state=%+v failure=%q source=%q err=%v", calls, state, row.identity.Failure, row.identity.Source, err)
			}
			if tc.failure == "" {
				now = now.Add(time.Second)
				run(TriggerBackground)
				if calls != 1 {
					t.Fatal("degraded identity ran outside the original cadence")
				}
				return
			}
			if !row.identity.BackoffUntil.Equal(now.Add(time.Minute)) {
				t.Fatal("fallback failure did not retain the original backoff")
			}
			now = now.Add(time.Second)
			run(TriggerManual)
			if calls != 1 {
				t.Fatal("fallback retried despite backoff")
			}
			writeClaudeConfig(t, home, []byte(`{"oauthAccount":{"emailAddress":"fixture@example.test","organizationUuid":"fixture-org"}}`))
			run(TriggerBackground)
			row, err = s.scheduleState(ctx, ClientClaude)
			if err != nil || row.identity.Source != PlanSourceClaudeLocalConfig || !row.identity.BackoffUntil.IsZero() || calls != 1 {
				t.Fatal("a valid local observation did not recover the failed fallback", calls, err)
			}
		})
	}
}
