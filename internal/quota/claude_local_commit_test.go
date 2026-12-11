package quota

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

func localWindowsFixture(t *testing.T, at time.Time, utilization string) *claudeLocalConfig {
	t.Helper()
	input := fmt.Sprintf(`{"oauthAccount":{"accountUuid":"fixture","emailAddress":"fixture@example.test","organizationUuid":"org-fixture"},
		"cachedUsageUtilization":{"accountUuid":"fixture","fetchedAtMs":%d,"utilization":%s}}`, at.UnixMilli(), utilization)
	config, err := decodeClaudeLocalConfig(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	return config
}

func TestClaudeLocalWindowMapping(t *testing.T) {
	at := time.UnixMilli(1795708800123).UTC()
	config := localWindowsFixture(t, at, `{
		"five_hour":{"utilization":0,"resets_at":"2026-11-26T17:00:00Z"},
		"limits":[
			{"kind":"session","percent":99},
			{"kind":"weekly_scoped","percent":18.5,"scope":{"model":{"display_name":"Opus 5.5 (1M context)"}}},
			{"kind":"weekly_scoped","percent":99,"scope":{"model":{"display_name":" OPUS_5.5---1m CONTEXT "}}},
			{"kind":"weekly_scoped","percent":8,"scope":{"model":{"display_name":" [模型] "}}},
			{"kind":"weekly_scoped","percent":31,"scope":{"model":{"display_name":"Fable"}}},
			{"kind":"weekly_scoped","percent":1e309,"scope":{"model":{"display_name":"Overflow"}}},
			{"kind":"weekly_scoped","utilization":55,"scope":{"model":{"display_name":"Top-level field"}}}
		]}`)
	local := config.localWindows(nil)
	if len(local.limitKeys) != 4 || len(local.windows) != 3 {
		t.Fatalf("model mapping = %+v", local)
	}
	for idx, want := range []struct {
		key, label     string
		order, minutes int
		used           float64
	}{
		{ClaudeWindowFiveHour, "", 0, 300, 0},
		{"seven_day_model:opus-5-5-1m-context", "Opus 5.5 (1M context)", 2, 10080, 18.5},
		{"seven_day_model:fable", "Fable", 3, 10080, 31},
	} {
		got := local.windows[idx]
		if got.WindowKey != want.key || got.Label != want.label || got.VendorOrder != want.order ||
			got.WindowMinutes != want.minutes || got.WindowMinutesReason != "" || got.UsedPercent != want.used ||
			got.Source != SourceClaudeLocalCache || !got.ObservedAt.Equal(at) {
			t.Errorf("window %d = %+v, expected %+v at %v", idx, got, want, at)
		}
	}
	if w := local.windows[0]; !w.ResetsAt.Equal(time.Date(2026, 11, 26, 17, 0, 0, 0, time.UTC)) {
		t.Fatalf("reset time = %v", w.ResetsAt)
	}
}

func TestClaudeLocalRepeatDoesNotRewriteWindowOrNotifyReset(t *testing.T) {
	ctx, s, lock, _ := newIdentityStore(t)
	at := time.Now().UTC().Truncate(time.Millisecond)
	first := startIdentityCycle(t, ctx, s, lock, at)
	resetAt := at.Add(3 * time.Hour).Format(time.RFC3339Nano)
	config := localWindowsFixture(t, at, fmt.Sprintf(`{"five_hour":{"utilization":90,"resets_at":%q}}`, resetAt))
	out, err := s.CommitClaudeLocal(ctx, first, 0, config.localWindows(nil), ClaudeLocalPassive, ClaudeIdentityResult{}, ClaudeUsageSchedule{})
	requireQuotaOutcome(t, out, err, WriteCommitted)
	repeated := startIdentityCycle(t, ctx, s, lock, at.Add(time.Second))
	config = localWindowsFixture(t, at, fmt.Sprintf(`{"five_hour":{"utilization":10,"resets_at":%q}}`, resetAt))
	out, err = s.CommitClaudeLocal(ctx, repeated, 0, config.localWindows(nil), ClaudeLocalPassive, ClaudeIdentityResult{}, ClaudeUsageSchedule{})
	requireQuotaOutcome(t, out, err, WriteCommitted)

	var windowSeq CycleSeq
	var used float64
	var reset string
	err = s.db.QueryRow(`SELECT cycle_seq,used_percent,observed_reset_at FROM quota_windows_v2 WHERE client='claude'`).
		Scan(&windowSeq, &used, &reset)
	if err != nil || windowSeq != first.seq || used != 90 || reset != "" {
		t.Fatalf("repeat rewrote a window: seq=%d used=%v reset=%q err=%v", windowSeq, used, reset, err)
	}
	alerts, err := DueAlerts(ctx, s, true, map[Client]bool{ClientClaude: true}, AlertConfig{Enabled: true, ResetNotice: true}, at.Add(time.Second))
	if err != nil || len(alerts) != 0 {
		t.Fatalf("repeat generated alerts: %+v, %v", alerts, err)
	}
}

func TestClaudeModelPruningBySourceAndObservationTime(t *testing.T) {
	for _, test := range []struct {
		name, utilization    string
		pruneOld, pruneEqual bool
	}{
		{"cache_limit_list_empty", `{"seven_day":{"utilization":42},"limits":[]}`, true, true},
		{"cache_limit_list_absent", `{"seven_day":{"utilization":42}}`, false, false},
		{"cache_limit_list_null", `{"seven_day":{"utilization":42},"limits":null}`, false, false},
		{"cache_limit_list_retains_listed_key", `{"seven_day":{"utilization":42},"limits":[{"kind":"weekly_scoped","scope":{"model":{"display_name":"Old"}}}]}`, false, true},
		{"prose", "", true, true},
		{"status_line", "", false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, s, lock, _ := newIdentityStore(t)
			at := time.Unix(1795708800, 0).UTC()
			for key, obsAt := range map[string]time.Time{
				ClaudeWindowFiveHour:    at.Add(-time.Hour),
				"seven_day_model:old":   at.Add(-time.Second),
				"seven_day_model:equal": at.In(time.FixedZone("fixture", -3600)),
				"seven_day_model:new":   at.Add(time.Millisecond),
			} {
				accepted, _, _, err := s.Record(ctx, Observation{Client: ClientClaude, Source: SourceClaudeStatusLine, WindowKey: key, ObservedAt: obsAt, UsedPercent: 21})
				if !accepted || err != nil {
					t.Fatalf("seed %s: accepted=%v, %v", key, accepted, err)
				}
			}
			cycle := startIdentityCycle(t, ctx, s, lock, at)
			written := []Observation{{WindowKey: ClaudeWindowSevenDay, UsedPercent: 42, VendorOrder: 1}}
			var out WriteOutcome
			var err error
			switch test.name {
			case "prose":
				written[0].AccountEvidence = 1 // Prose must not persist even caller-supplied evidence.
				out, err = s.CommitClaudeUsage(ctx, cycle, 0, ClaudeProseResult{Windows: written}, ClaudeIdentityResult{})
			case "status_line":
				out, err = s.RecordStatusLineCapture(ctx, at, nil, written, nil)
			default:
				config := localWindowsFixture(t, at, test.utilization)
				out, err = s.CommitClaudeLocal(ctx, cycle, 0, config.localWindows(nil), ClaudeLocalPassive, ClaudeIdentityResult{}, ClaudeUsageSchedule{})
			}
			requireQuotaOutcome(t, out, err, WriteCommitted)
			have, err := s.Windows(ctx, ClientClaude)
			if err != nil {
				t.Fatal(err)
			}
			keys := make(map[string]Window)
			for _, w := range have {
				keys[w.WindowKey] = w
			}
			for _, key := range []string{ClaudeWindowFiveHour, ClaudeWindowSevenDay, "seven_day_model:new"} {
				if _, ok := keys[key]; !ok {
					t.Errorf("lost %s: %+v", key, have)
				}
			}
			for key, prune := range map[string]bool{"seven_day_model:old": test.pruneOld, "seven_day_model:equal": test.pruneEqual} {
				if _, ok := keys[key]; ok == prune {
					t.Errorf("%s present=%t, want %t", key, ok, !prune)
				}
			}
			if keys[ClaudeWindowFiveHour].Source != SourceClaudeStatusLine || keys[ClaudeWindowSevenDay].AccountEvidence != 0 {
				t.Fatalf("lost retained shared source or assigned unproved evidence: %+v", have)
			}
		})
	}
}

type localEnvelopeState struct {
	source, observedAt                          string
	applicable                                  bool
	gen                                         Generation
	seq                                         CycleSeq
	failure, detail, failedAt, attempt, backoff string
	usageAt                                     string
	runs, interval                              int
}

func readLocalEnvelopeState(t *testing.T, s *Store) localEnvelopeState {
	t.Helper()
	var v localEnvelopeState
	err := s.db.QueryRow(`SELECT source,observed_at,applicable,context_generation,cycle_seq,failure,failure_detail,
		failure_at,failure_observed_at,backoff_until,usage_attempted_at,usage_unchanged_runs,usage_interval_seconds
		FROM quota_envelopes_v2 WHERE client='claude'`).Scan(
		&v.source, &v.observedAt, &v.applicable, &v.gen, &v.seq, &v.failure, &v.detail,
		&v.failedAt, &v.attempt, &v.backoff, &v.usageAt, &v.runs, &v.interval)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestCommitClaudeLocalModesAndCycleOrdering(t *testing.T) {
	ctx, s, lock, _ := newIdentityStore(t)
	at := time.Now().UTC().Truncate(time.Millisecond)
	cycle := startIdentityCycle(t, ctx, s, lock, at)
	failure := UsageFailure{Trigger: TriggerBackground, Reason: ReasonParseFailed, Detail: DetailMissingLine,
		FailureAt: at.Add(-3 * time.Second), FailureObservedAt: at.Add(-2 * time.Second), BackoffUntil: at.Add(time.Minute)}
	out, err := s.CommitClaudeUsageFailure(ctx, cycle, 0, failure)
	requireQuotaOutcome(t, out, err, WriteCommitted)
	if _, err := s.db.Exec(`UPDATE quota_envelopes_v2 SET usage_attempted_at=?,usage_unchanged_runs=2,usage_interval_seconds=120 WHERE client='claude'`, timeValue(at.Add(-time.Minute))); err != nil {
		t.Fatal(err)
	}
	before := readLocalEnvelopeState(t, s)
	local := localWindowsFixture(t, at, `{"five_hour":{"utilization":42}}`).localWindows(nil)
	out, err = s.CommitClaudeLocal(ctx, cycle, 0, local, ClaudeLocalPassive, ClaudeIdentityResult{}, ClaudeUsageSchedule{})
	requireQuotaOutcome(t, out, err, WriteCommitted)
	want := before
	want.applicable, want.source, want.observedAt = true, string(SourceClaudeLocalCache), timeValue(at)
	want.runs, want.interval = 0, 0
	if got := readLocalEnvelopeState(t, s); got != want {
		t.Fatalf("passive did not preserve failure and reset cadence: got %+v, want %+v", got, want)
	}

	windows, err := s.Windows(ctx, ClientClaude)
	if err != nil || len(windows) != 1 || windows[0].UsedPercent != 42 {
		t.Fatalf("missing passive window: %+v, %v", windows, err)
	}
	schedule := ClaudeUsageSchedule{AttemptedAt: at.Add(time.Second), UnchangedRuns: 1, IntervalSeconds: 300}
	out, err = s.CommitClaudeLocal(ctx, cycle, 0, claudeLocalWindows{}, ClaudeLocalUsageSuccess, ClaudeIdentityResult{}, schedule)
	requireQuotaOutcome(t, out, err, WriteDropped)
	out, err = s.CommitClaudeLocal(ctx, cycle, 1, local, ClaudeLocalUsageSuccess, ClaudeIdentityResult{}, schedule)
	requireQuotaOutcome(t, out, err, WriteDropped)
	if got := readLocalEnvelopeState(t, s); got != want {
		t.Fatalf("empty or wrong-generation write changed the envelope: %+v", got)
	}

	// Both prose and failure must also accept subsequent writes in this cycle.
	prose := ClaudeProseResult{Windows: []Observation{{WindowKey: ClaudeWindowSevenDay, UsedPercent: 18}}}
	out, err = s.CommitClaudeUsage(ctx, cycle, 0, prose, ClaudeIdentityResult{})
	requireQuotaOutcome(t, out, err, WriteCommitted)
	out, err = s.CommitClaudeUsageFailure(ctx, cycle, 0, failure)
	requireQuotaOutcome(t, out, err, WriteCommitted)
	out, err = s.CommitClaudeLocal(ctx, cycle, 0, local, ClaudeLocalUsageSuccess, ClaudeIdentityResult{}, schedule)
	requireQuotaOutcome(t, out, err, WriteCommitted)
	want.failure, want.detail, want.failedAt, want.attempt, want.backoff = "", "", "", "", ""
	want.usageAt, want.runs, want.interval = timeValue(schedule.AttemptedAt), schedule.UnchangedRuns, schedule.IntervalSeconds
	if got := readLocalEnvelopeState(t, s); got != want {
		t.Fatalf("usage success did not clear failure and set scheduling: got %+v, want %+v", got, want)
	}
	newCycle := startIdentityCycle(t, ctx, s, lock, at.Add(time.Second))
	// Isolate the envelope check from the global cycle check.
	if _, err := s.db.Exec(`UPDATE quota_envelopes_v2 SET cycle_seq=? WHERE client='claude'`, newCycle.seq+1); err != nil {
		t.Fatal(err)
	}
	before = readLocalEnvelopeState(t, s)
	windows, err = s.Windows(ctx, ClientClaude)
	if err != nil {
		t.Fatal(err)
	}
	for _, old := range []RefreshCycle{cycle, newCycle} {
		out, err = s.CommitClaudeLocal(ctx, old, 0, local, ClaudeLocalPassive, ClaudeIdentityResult{}, ClaudeUsageSchedule{})
		requireQuotaOutcome(t, out, err, WriteDropped)
		out, err = s.CommitClaudeUsage(ctx, old, 0, prose, ClaudeIdentityResult{})
		requireQuotaOutcome(t, out, err, WriteDropped)
		out, err = s.CommitClaudeUsageFailure(ctx, old, 0, failure)
		requireQuotaOutcome(t, out, err, WriteDropped)
	}
	if got := readLocalEnvelopeState(t, s); got != before {
		t.Fatalf("earlier cycle altered envelope: %+v", got)
	}
	if got, err := s.Windows(ctx, ClientClaude); err != nil || !reflect.DeepEqual(got, windows) {
		t.Fatalf("earlier cycle altered windows: %+v, %v", got, err)
	}
}

func TestClaudeLocalRefreshConfirmsCurrentAccountBeforeUsage(t *testing.T) {
	useDefaultClaudeConfigDir(t)
	_, root, lock := refreshFixture(t)
	ctx := t.Context()
	home := t.TempDir()
	at := time.Now().UTC().Truncate(time.Millisecond)
	writeAccount := func(account string) {
		writeClaudeConfig(t, home, []byte(fmt.Sprintf(`{"oauthAccount":{"accountUuid":%q,"emailAddress":"fixture@example.test","organizationUuid":%q},
			"cachedUsageUtilization":{"accountUuid":%q,"fetchedAtMs":%d,"utilization":{"five_hour":{"utilization":42}}}}`,
			account, account, account, at.UnixMilli())))
	}
	probeCalls := 0
	s := Scheduler{Store: root.store, ClaudeHome: home, Interval: time.Minute, Now: func() time.Time { return at },
		ProbeClaudeIdentity: func(context.Context, string) IdentityObservation {
			t.Fatal("local identity unexpectedly fell back")
			return IdentityObservation{}
		},
		ProbeClaudeProse: func(_ context.Context, _ time.Time, _ time.Duration) (ClaudeProseResult, error) {
			probeCalls++
			windows, err := root.store.Windows(ctx, ClientClaude)
			if err != nil || len(windows) != 1 || windows[0].Source != SourceClaudeLocalCache || windows[0].AccountEvidence != 1 {
				t.Fatalf("passive commit not visible before usage: %+v, %v", windows, err)
			}
			return ClaudeProseResult{}, &ClaudeFailureError{Kind: ClaudeFailureExit}
		},
	}
	run := func() ClaudeContext {
		t.Helper()
		cycle, guard, err := s.RunRefresh(refreshContext(t), root, lock, TriggerBackground, map[Client]Reason{ClientClaude: ""})
		if err != nil || guard == nil {
			t.Fatalf("refresh: guard=%v, %v", guard, err)
		}
		state, err := root.store.CommittedClaudeContext(ctx, cycle)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	writeAccount("old-test-account")
	run()
	if _, err := root.core.DB.Exec(`UPDATE quota_envelopes_v2 SET usage_attempted_at=?,usage_unchanged_runs=2,usage_interval_seconds=900 WHERE client='claude'`, timeValue(at)); err != nil {
		t.Fatal(err)
	}
	at = at.Add(time.Second)
	writeAccount("new-test-account-longer")
	state := run()
	if state.Generation != 1 || state.ConfirmedGeneration != 1 || state.Gate != CaptureOpen || !state.InvalidatedAt.IsZero() || state.Invalidation != "" {
		t.Fatalf("same-cycle account change was not confirmed by the local cache: %+v", state)
	}
	rec := readLocalEnvelopeState(t, root.store)
	if rec.usageAt != "" || rec.runs != 0 || rec.interval != 0 || rec.failure != "" || probeCalls != 0 {
		t.Fatalf("account change inherited scheduling or probed despite a fresh cache: %+v; calls=%d", rec, probeCalls)
	}
}

func TestClaudeLocalUsageSuccessDoesNotConfirmDifferentFileAccount(t *testing.T) {
	ctx, s, lock, _ := newIdentityStore(t)
	at := time.Now().UTC().Truncate(time.Millisecond)
	guard := func(context.Context, Generation) error { return nil }
	first := startIdentityCycle(t, ctx, s, lock, at)
	identity, err := s.ApplyClaudeIdentity(ctx, first, syntheticClaudeIdentity(1, 1), time.Time{}, time.Time{}, guard)
	requireQuotaOutcome(t, identity.Outcome, err, WriteCommitted)
	second := startIdentityCycle(t, ctx, s, lock, at.Add(time.Second))
	identity, err = s.ApplyClaudeIdentity(ctx, second, syntheticClaudeIdentity(1, 2), time.Time{}, time.Time{}, guard)
	requireQuotaOutcome(t, identity.Outcome, err, WriteCommitted)
	local := localWindowsFixture(t, at.Add(time.Second), `{"five_hour":{"utilization":42}}`).
		localWindows(syntheticClaudeIdentity(1, 3).claude)
	out, err := s.CommitClaudeLocal(ctx, second, identity.Generation, local, ClaudeLocalUsageSuccess, identity,
		ClaudeUsageSchedule{AttemptedAt: at.Add(time.Second), IntervalSeconds: 300})
	requireQuotaOutcome(t, out, err, WriteCommitted)
	state, err := s.CommittedClaudeContext(ctx, second)
	if err != nil || state.ConfirmedGeneration != -1 || state.Invalidation != InvalidatedContextChanged || state.Gate != CaptureBlocked {
		t.Fatalf("mismatched file account confirmed the generation: %+v, %v", state, err)
	}
	windows, err := s.Windows(ctx, ClientClaude)
	if err != nil || len(windows) != 1 || windows[0].AccountEvidence != 0 {
		t.Fatalf("mismatched file account gained evidence: %+v, %v", windows, err)
	}
}

func TestStatusLineCaptureComparesCurrentSubscriptionBaseline(t *testing.T) {
	for _, test := range []struct {
		name       string
		baseline   bool
		comparison *claudeComparison
		outcome    WriteOutcome
		evidence   int
	}{
		{"same", true, syntheticClaudeIdentity(1, 2).claude, WriteCommitted, 1},
		{"different_account", true, syntheticClaudeIdentity(1, 3).claude, WriteDropped, 0},
		{"different_key", true, syntheticClaudeIdentity(9, 2).claude, WriteDropped, 0},
		{"missing_comparison", true, nil, WriteCommitted, 0},
		{"missing_subscription_baseline", false, syntheticClaudeIdentity(1, 3).claude, WriteCommitted, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, s, lock, _ := newIdentityStore(t)
			at := time.Now().UTC()
			if test.baseline {
				cycle := startIdentityCycle(t, ctx, s, lock, at)
				identity, err := s.ApplyClaudeIdentity(ctx, cycle, syntheticClaudeIdentity(1, 2), time.Time{}, time.Time{}, func(context.Context, Generation) error { return nil })
				requireQuotaOutcome(t, identity.Outcome, err, WriteCommitted)
			}
			windows := []Observation{{WindowKey: ClaudeWindowFiveHour, UsedPercent: 30}}
			out, err := s.RecordStatusLineCapture(ctx, at, nil, windows, test.comparison)
			requireQuotaOutcome(t, out, err, test.outcome)
			got, err := s.Windows(ctx, ClientClaude)
			if err != nil || (test.outcome == WriteDropped && len(got) != 0) ||
				(test.outcome == WriteCommitted && (len(got) != 1 || got[0].AccountEvidence != test.evidence)) {
				t.Fatalf("unexpected captured evidence: %+v, %v", got, err)
			}
		})
	}
}

func TestStatusLineCaptureContendsWithClaudeIdentityRefresh(t *testing.T) {
	// Run under a virtual clock so -race and host CPU load cannot exhaust
	// RecordStatusLineCapture's 200ms write budget (or ApplyClaudeIdentity's
	// 1s refresh budget) during connection reopen or uncontended SQL work.
	// Drain process-wide read pools at the bubble boundary because store.Open
	// primes the serving read pool inside the bubble.
	if err := store.CloseReadPools(); err != nil {
		t.Fatalf("close previous read pools: %v", err)
	}
	synctest.Test(t, func(t *testing.T) {
		defer func() {
			if err := store.CloseReadPools(); err != nil {
				t.Errorf("close capture read pools: %v", err)
			}
		}()
		ctx, s, lock, root := newIdentityStore(t)
		captureCore, err := store.Open(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		defer captureCore.Close()
		capture := NewStore(captureCore.DB)
		at := time.Now().UTC()
		first := startIdentityCycle(t, ctx, s, lock, at)
		oldAccount := syntheticClaudeIdentity(1, 2)
		identity, err := s.ApplyClaudeIdentity(ctx, first, oldAccount, time.Time{}, time.Time{}, func(context.Context, Generation) error { return nil })
		requireQuotaOutcome(t, identity.Outcome, err, WriteCommitted)
		second := startIdentityCycle(t, ctx, s, lock, at.Add(time.Second))
		invalidating := make(chan struct{})
		captureDone := make(chan struct{})
		type result struct {
			out WriteOutcome
			err error
		}
		refreshed := make(chan result, 1)
		go func() {
			id, err := s.ApplyClaudeIdentity(ctx, second, syntheticClaudeIdentity(1, 3), time.Time{}, time.Time{}, func(context.Context, Generation) error {
				close(invalidating)
				// Hold the actual refresh transaction until the independently
				// opened capture connection has reached its write deadline.
				<-captureDone
				return nil
			})
			refreshed <- result{id.Outcome, err}
		}()
		select {
		case id := <-refreshed:
			t.Fatalf("refresh finished without opening its invalidation transaction: %+v", id)
		case <-invalidating:
		}
		windows := []Observation{{WindowKey: ClaudeWindowFiveHour, UsedPercent: 30}}
		out, captureErr := capture.RecordStatusLineCapture(ctx, at, nil, windows, oldAccount.claude)
		close(captureDone)
		id := <-refreshed
		requireQuotaOutcome(t, id.out, id.err, WriteCommitted)
		if out != WriteUnresolved || captureErr == nil {
			t.Fatalf("capture unexpectedly wrote through refresh transaction: %v, %v", out, captureErr)
		}
		out, err = capture.RecordStatusLineCapture(ctx, at, nil, windows, oldAccount.claude)
		requireQuotaOutcome(t, out, err, WriteDropped)
		if got, err := capture.Windows(ctx, ClientClaude); err != nil || len(got) != 0 {
			t.Fatalf("old account crossed the generation boundary: %+v, %v", got, err)
		}
	})
}

// CLQ-T3-R1-F1: repeatedly reading an old cache must not rewind the envelope
// or re-run /usage before its interval, even when the cache never advances.
func TestClaudeLocalPassiveCommitDoesNotRewindUsageSchedule(t *testing.T) {
	useDefaultClaudeConfigDir(t)
	_, root, lock := refreshFixture(t)
	ctx := t.Context()
	home := t.TempDir()
	at := time.Now().UTC().Truncate(time.Millisecond)
	started := at
	fetched := at.Add(-2 * time.Hour)
	writeClaudeConfig(t, home, []byte(fmt.Sprintf(`{"oauthAccount":{"accountUuid":"stale-cache-account","emailAddress":"fixture@example.test","organizationUuid":"stale-cache-org"},
		"cachedUsageUtilization":{"accountUuid":"stale-cache-account","fetchedAtMs":%d,"utilization":{"five_hour":{"utilization":42}}}}`, fetched.UnixMilli())))
	probeCalls := 0
	s := Scheduler{Store: root.store, ClaudeHome: home, Interval: 15 * time.Minute, Now: func() time.Time { return at },
		ProbeClaudeIdentity: func(context.Context, string) IdentityObservation {
			t.Fatal("local identity unexpectedly fell back")
			return IdentityObservation{}
		},
		ProbeClaudeProse: func(context.Context, time.Time, time.Duration) (ClaudeProseResult, error) {
			probeCalls++
			return ClaudeProseResult{Windows: []Observation{
				{WindowKey: "five_hour", WindowMinutes: 300, UsedPercent: 43, ResetsAt: started.Add(3 * time.Hour)},
				{WindowKey: "seven_day", WindowMinutes: 10080, UsedPercent: 20, ResetsAt: started.Add(48 * time.Hour)},
			}}, nil
		},
	}
	run := func(trigger Trigger) {
		t.Helper()
		if _, guard, err := s.RunRefresh(refreshContext(t), root, lock, trigger, map[Client]Reason{ClientClaude: ""}); err != nil || guard == nil {
			t.Fatalf("refresh: guard=%v, %v", guard, err)
		}
	}
	run(TriggerBackground)
	if probeCalls != 1 {
		t.Fatalf("first background cycle did not run /usage: calls=%d", probeCalls)
	}
	rec, ok, err := root.store.Envelope(ctx, ClientClaude)
	if err != nil || !ok {
		t.Fatal("no envelope after /usage", err)
	}
	afterUsage := rec.ObservedAt
	at = at.Add(30 * time.Second)
	run(TriggerLocalOnly)
	for ; at.Before(started.Add(15 * time.Minute)); at = at.Add(30 * time.Second) {
		run(TriggerBackground)
	}
	if probeCalls != 1 {
		t.Fatalf("30-second ticks within the interval ran /usage %d times, want 1", probeCalls)
	}
	rec, ok, err = root.store.Envelope(ctx, ClientClaude)
	if err != nil || !ok {
		t.Fatal("no envelope", err)
	}
	if !rec.ObservedAt.Equal(afterUsage) || rec.ObservedAt.Before(fetched.Add(time.Hour)) {
		t.Fatalf("envelope observed_at moved backward: after usage %v, now %v", afterUsage, rec.ObservedAt)
	}
	run(TriggerBackground)
	if probeCalls != 2 {
		t.Fatalf("expected a second attempt at the interval boundary, calls=%d", probeCalls)
	}
	at = at.Add(15 * time.Minute)
	run(TriggerBackground)
	if got := readLocalEnvelopeState(t, root.store); probeCalls != 3 || got.interval != 1800 {
		t.Fatalf("two unchanged attempts should double the interval: calls=%d state=%+v", probeCalls, got)
	}
	at = at.Add(15 * time.Minute)
	run(TriggerBackground)
	if probeCalls != 3 {
		t.Fatalf("the base interval elapsed but the effective interval did not: calls=%d", probeCalls)
	}
	at = at.Add(15 * time.Minute)
	run(TriggerBackground)
	if probeCalls != 4 {
		t.Fatalf("expected another attempt when the effective interval elapsed, calls=%d", probeCalls)
	}
}
