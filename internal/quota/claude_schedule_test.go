package quota

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestClaudeUsageDueRules(t *testing.T) {
	now := time.Date(2026, 9, 8, 12, 0, 0, 0, time.UTC)
	s := Scheduler{Interval: 5 * time.Minute}
	for _, tc := range []struct {
		name                      string
		age, sinceAttempt         time.Duration
		resetAge                  time.Duration
		missing, backoff          bool
		unconfirmed, manual, want bool
	}{
		{name: "fresh"},
		{name: "at cache age boundary", age: 5 * time.Minute},
		{name: "old cache", age: 5*time.Minute + time.Millisecond, want: true},
		{name: "old cache before attempt interval", age: time.Hour, sinceAttempt: 5*time.Minute - time.Millisecond},
		{name: "old cache at attempt interval", age: time.Hour, sinceAttempt: 5 * time.Minute, want: true},
		{name: "absent or invalid cache", missing: true, want: true},
		{name: "missing cache before attempt interval", missing: true, sinceAttempt: time.Minute},
		{name: "reset within throttle", missing: true, resetAge: time.Second, sinceAttempt: 119 * time.Second},
		{name: "reset at throttle boundary", resetAge: time.Second, sinceAttempt: 2 * time.Minute, want: true},
		{name: "already tried reset at grace boundary", resetAge: 15 * time.Minute, sinceAttempt: 2 * time.Minute, want: true},
		{name: "already tried reset outside grace", resetAge: 15*time.Minute + time.Millisecond, sinceAttempt: 2 * time.Minute},
		{name: "untried reset outside grace", resetAge: 20 * time.Minute, sinceAttempt: 21 * time.Minute, want: true},
		{name: "clock rollback with old cache", age: time.Hour, sinceAttempt: -24 * time.Hour, want: true},
		{name: "clock rollback with missing cache", missing: true, sinceAttempt: -24 * time.Hour, want: true},
		{name: "clock rollback with recent reset", resetAge: time.Minute, sinceAttempt: -24 * time.Hour, want: true},
		{name: "clock rollback with fresh cache", sinceAttempt: -24 * time.Hour},
		{name: "clock rollback still respects backoff", missing: true, backoff: true, sinceAttempt: -24 * time.Hour},
		{name: "identity gate", missing: true, unconfirmed: true},
		{name: "backoff gate", missing: true, backoff: true},
		{name: "manual bypasses interval and backoff", manual: true, backoff: true, want: true},
		{name: "manual still requires identity", manual: true, unconfirmed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trigger := TriggerBackground
			if tc.manual {
				trigger = TriggerManual
			}
			usage := UsageRecord{
				Envelope: EnvelopeRecord{ObservedAt: now.Add(24 * time.Hour)}, // irrelevant
			}
			if tc.sinceAttempt != 0 {
				usage.claudeSchedule.AttemptedAt = now.Add(-tc.sinceAttempt)
			}
			if tc.backoff {
				usage.Envelope.BackoffUntil = now.Add(time.Minute)
			}
			local := claudeLocalWindows{}
			if !tc.missing {
				local.windows = []Observation{{ObservedAt: now.Add(-tc.age)}}
			}
			windows := claudeWindowFacts{}
			if tc.resetAge > 0 {
				windows[ClaudeWindowFiveHour] = claudeWindowFact{resetsAt: now.Add(-tc.resetAge)}
			}
			if got := s.claudeUsageDue(trigger, !tc.unconfirmed, usage, local, windows, now); got != tc.want {
				t.Fatalf("due=%t, want %t", got, tc.want)
			}
		})
	}
}

func TestClaudeScheduleMissingCachePersistsAttemptsAndBackoffAcrossRefreshes(t *testing.T) {
	useDefaultClaudeConfigDir(t)
	_, root, lock := refreshFixture(t)
	home := t.TempDir()
	start := time.Date(2026, 9, 8, 12, 0, 0, 0, time.UTC)
	now := start
	reset := start.Add(time.Hour)
	writeAccount := func(account string) {
		t.Helper()
		writeClaudeConfig(t, home, []byte(fmt.Sprintf(`{"oauthAccount":{"accountUuid":%q,"emailAddress":"quota@example.test","organizationUuid":%q}}`, account, account)))
	}
	writeAccount("starting-account")
	calls := 0
	fail := false
	s := Scheduler{ClaudeHome: home, Interval: 15 * time.Minute, MaxBackoff: 15 * time.Minute,
		Now: func() time.Time { return now },
		ProbeClaudeProse: func(context.Context, time.Time, time.Duration) (ClaudeProseResult, error) {
			calls++
			if fail {
				return ClaudeProseResult{}, &ClaudeFailureError{Kind: ClaudeFailureExit}
			}
			return ClaudeProseResult{Windows: []Observation{{WindowKey: ClaudeWindowFiveHour, UsedPercent: 12, ResetsAt: reset}}}, nil
		}}
	run := func(at time.Time, trigger Trigger, wantCalls int, wantAttempt time.Time) localEnvelopeState {
		t.Helper()
		now = at
		ctx, cancel := context.WithTimeout(t.Context(), RefreshTimeout)
		defer cancel()
		// Use a fresh core and Scheduler on every cycle, as separate helpers do.
		opened, err := OpenRefreshCore(ctx, root.Root())
		if err != nil {
			t.Fatal(err)
		}
		defer opened.Close()
		s.Store = opened.Store()
		_, guard, err := s.RunRefresh(ctx, opened, lock, trigger, map[Client]Reason{ClientClaude: ""})
		if err != nil || guard == nil {
			t.Fatalf("refresh at %v: guard=%v err=%v", at, guard, err)
		}
		got := readLocalEnvelopeState(t, s.Store)
		if calls != wantCalls || got.usageAt != timeValue(wantAttempt) {
			t.Fatalf("at %v: calls=%d want=%d; attempt=%q want=%q", at, calls, wantCalls, got.usageAt, timeValue(wantAttempt))
		}
		return got
	}
	run(start, TriggerBackground, 1, start)
	for age := 30 * time.Second; age < s.Interval; age += 30 * time.Second {
		run(start.Add(age), TriggerBackground, 1, start)
	}
	failed := start.Add(s.Interval)
	fail = true
	state := run(failed, TriggerBackground, 2, failed)
	if state.failure != string(ReasonProbeFailed) || state.backoff != timeValue(failed.Add(s.Interval)) {
		t.Fatalf("failed attempt did not set backoff: %+v", state)
	}
	run(failed.Add(time.Minute), TriggerBackground, 2, failed)

	manual := failed.Add(2 * time.Minute)
	state = run(manual, TriggerManual, 3, manual)
	if state.backoff != timeValue(failed.Add(s.Interval)) {
		t.Fatalf("manual failure changed background backoff: %+v", state)
	}
	// Background backoff has elapsed, but the later manual attempt still
	// defers the next background attempt.
	run(failed.Add(s.Interval), TriggerBackground, 3, manual)
	fail = false
	run(manual.Add(s.Interval), TriggerBackground, 4, manual.Add(s.Interval))

	changed := now.Add(30 * time.Second)
	writeAccount("replacement-account")
	reset = changed.Add(time.Minute)
	state = run(changed, TriggerBackground, 5, changed)
	if state.gen != 1 {
		t.Fatalf("replacement account did not advance the generation: %+v", state)
	}
	run(changed.Add(119*time.Second), TriggerBackground, 5, changed)
	afterReset := changed.Add(2 * time.Minute)
	run(afterReset, TriggerBackground, 6, afterReset)
	run(afterReset.Add(30*time.Second), TriggerBackground, 6, afterReset)
}

type claudeScheduleFixture struct {
	now, fetched, reset time.Time
	percent             int
	model               bool
}

func (f claudeScheduleFixture) write(t *testing.T, home string) {
	t.Helper()
	models := "[]"
	if f.model {
		models = `[{"kind":"weekly_scoped","scope":{"model":{"display_name":"Fable"}},"percent":8}]`
	}
	writeClaudeConfig(t, home, []byte(fmt.Sprintf(`{"oauthAccount":{"accountUuid":"test-account",`+
		`"emailAddress":"quota@example.test","organizationUuid":"test-org"},`+
		`"cachedUsageUtilization":{"accountUuid":"test-account","fetchedAtMs":%d,`+
		`"utilization":{"five_hour":{"utilization":%d,"resets_at":%q},"limits":%s}}}`,
		f.fetched.UnixMilli(), f.percent, f.reset.Format(time.RFC3339Nano), models)))
}

func writeClaudeScheduleWindows(t *testing.T, home string, fetched time.Time, session, week, models string) {
	t.Helper()
	writeClaudeConfig(t, home, []byte(fmt.Sprintf(`{"oauthAccount":{"accountUuid":"test-account",`+
		`"emailAddress":"quota@example.test","organizationUuid":"test-org"},`+
		`"cachedUsageUtilization":{"accountUuid":"test-account","fetchedAtMs":%d,`+
		`"utilization":{"five_hour":%s,"seven_day":%s,"limits":%s}}}`,
		fetched.UnixMilli(), session, week, models)))
}

func TestClaudeScheduleExpiredRetainedWindowsStopFastRetries(t *testing.T) {
	const sharedProse = "Current session: 22% used · resets Sep 9 at 8am (UTC)\n" +
		"Current week (all models): 3% used · resets Sep 15 at 8pm (UTC)\n"
	for _, tc := range []struct {
		name         string
		duration     time.Duration
		advanceFile  bool
		retainedKey  string
		regularCalls []int
	}{
		{name: "advancing cache with null five_hour", duration: 6 * time.Hour, advanceFile: true,
			retainedKey: ClaudeWindowFiveHour},
		{name: "prose with unparsed Fable", duration: 3 * time.Hour,
			retainedKey: "seven_day_model:fable", regularCalls: []int{76, 136}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useDefaultClaudeConfigDir(t)
			_, root, lock := refreshFixture(t)
			home := t.TempDir()
			start := time.Date(2026, 9, 8, 12, 0, 0, 0, time.UTC)
			reset := start.Add(time.Minute)
			now := start.Add(-30 * time.Second)
			session := `{"utilization":22,"resets_at":"2026-09-09T08:00:00Z"}`
			week := `{"utilization":3,"resets_at":"2026-09-15T20:00:00Z"}`
			models := fmt.Sprintf(`[{"kind":"weekly_scoped","scope":{"model":{"display_name":"Fable"}},`+
				`"percent":8,"resets_at":%q}]`, reset.Format(time.RFC3339Nano))
			if tc.advanceFile {
				session = fmt.Sprintf(`{"utilization":22,"resets_at":%q}`, reset.Format(time.RFC3339Nano))
				models = "[]"
			}
			writeClaudeScheduleWindows(t, home, now, session, week, models)

			var calls []time.Duration
			s := Scheduler{Store: root.store, ClaudeHome: home, Interval: 30 * time.Minute,
				Now: func() time.Time { return now },
				runClaudeUsage: func(context.Context, time.Duration) (string, error) {
					calls = append(calls, now.Sub(start))
					if tc.advanceFile {
						writeClaudeScheduleWindows(t, home, now.Add(time.Millisecond), "null", week, "[]")
						return "", nil
					}
					return sharedProse + "Current week (Fable) • limit reached\n", nil
				}}
			run := func(trigger Trigger) {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), RefreshTimeout)
				defer cancel()
				if _, guard, err := s.RunRefresh(ctx, root, lock, trigger, map[Client]Reason{ClientClaude: ""}); err != nil || guard == nil {
					t.Fatalf("refresh at %s: guard=%v err=%v", now.Sub(start), guard, err)
				}
			}
			run(TriggerLocalOnly)
			now = start
			run(TriggerManual)

			// The first reset is one minute after the last run. The first retry
			// is at +2m, with a last retry exactly 15m after the reset.
			want := []time.Duration{0, 2, 4, 6, 8, 10, 12, 14, 16}
			for _, minute := range tc.regularCalls {
				want = append(want, time.Duration(minute))
			}
			for i := range want {
				want[i] *= time.Minute
			}
			for now = start.Add(30 * time.Second); !now.After(start.Add(tc.duration)); now = now.Add(30 * time.Second) {
				if tc.advanceFile {
					writeClaudeScheduleWindows(t, home, now, "null", week, "[]")
				}
				run(TriggerBackground)
				if len(calls) > len(want) || !slices.Equal(calls, want[:len(calls)]) {
					t.Fatalf("unexpected /usage at %s; got attempts %v, want %v", now.Sub(start), calls, want)
				}
			}
			if !slices.Equal(calls, want) {
				t.Fatalf("attempts %v, want %v", calls, want)
			}
			ctx := t.Context()
			windows, err := root.store.Windows(ctx, ClientClaude)
			if err != nil || !slices.ContainsFunc(windows, func(w Window) bool {
				return w.WindowKey == tc.retainedKey && w.ResetsAt.Equal(reset)
			}) {
				t.Fatalf("expired %s was not retained: %+v, %v", tc.retainedKey, windows, err)
			}
		})
	}
}

func TestClaudeScheduleResetPrecisionDriftKeepsIdleCadence(t *testing.T) {
	const prose = "Current session: 22% used · resets Sep 9 at 8am (UTC)\n" +
		"Current week (all models): 3% used · resets Sep 15 at 8pm (UTC)\n"
	for _, crossSource := range []bool{true, false} {
		name := "sub-second file drift"
		if crossSource {
			name = "alternating file and prose precision"
		}
		t.Run(name, func(t *testing.T) {
			useDefaultClaudeConfigDir(t)
			_, root, lock := refreshFixture(t)
			home := t.TempDir()
			start := time.Date(2026, 9, 8, 12, 0, 0, 0, time.UTC)
			reset := time.Date(2026, 9, 9, 8, 0, 41, 250000000, time.UTC)
			now := start
			writeFile := func(fetched, sessionReset time.Time) {
				session := fmt.Sprintf(`{"utilization":22,"resets_at":%q}`, sessionReset.Format(time.RFC3339Nano))
				writeClaudeScheduleWindows(t, home, fetched, session,
					`{"utilization":3,"resets_at":"2026-09-15T20:00:00Z"}`, "[]")
			}
			writeFile(start.Add(-time.Hour), reset)
			var calls []time.Duration
			s := Scheduler{Store: root.store, ClaudeHome: home, Interval: 30 * time.Minute,
				Now: func() time.Time { return now },
				runClaudeUsage: func(context.Context, time.Duration) (string, error) {
					calls = append(calls, now.Sub(start))
					if crossSource && len(calls)%2 == 1 {
						return prose, nil
					}
					reset = reset.Add(125 * time.Millisecond)
					writeFile(now, reset)
					return "", nil
				}}
			want := []time.Duration{0, 30 * time.Minute, 90*time.Minute + 30*time.Second, 150*time.Minute + 30*time.Second, 210*time.Minute + time.Minute}
			if !crossSource {
				want = []time.Duration{0, 30*time.Minute + 30*time.Second, 90*time.Minute + time.Minute,
					150*time.Minute + 90*time.Second, 210*time.Minute + 2*time.Minute}
			}
			for ; !now.After(start.Add(4 * time.Hour)); now = now.Add(30 * time.Second) {
				ctx, cancel := context.WithTimeout(t.Context(), RefreshTimeout)
				_, guard, err := s.RunRefresh(ctx, root, lock, TriggerBackground, map[Client]Reason{ClientClaude: ""})
				cancel()
				if err != nil || guard == nil {
					t.Fatalf("refresh at %s: guard=%v err=%v", now.Sub(start), guard, err)
				}
				if len(calls) > len(want) || !slices.Equal(calls, want[:len(calls)]) {
					t.Fatalf("unexpected /usage at %s; got attempts %v, want %v", now.Sub(start), calls, want)
				}
			}
			if cadence := readLocalEnvelopeState(t, root.store); cadence.interval != 3600 || !slices.Equal(calls, want) {
				t.Fatalf("attempts=%v interval=%ds, want %v at 1h cadence", calls, cadence.interval, want)
			}
		})
	}
}

func TestClaudeSchedulePostUsageBranches(t *testing.T) {
	for _, tc := range []struct {
		name, expectedFailure, expectedDetail string
		advance, badProse, fail               bool
		source                                Source
	}{
		{name: "advancing cache wins before invalid prose", advance: true, badProse: true, source: SourceClaudeLocalCache},
		{name: "unchanged cache uses prose", source: SourceClaudeProse},
		{name: "unchanged cache and missing shared line", badProse: true, source: SourceClaudeLocalCache,
			expectedFailure: string(ReasonParseFailed), expectedDetail: string(DetailMissingLine)},
		{name: "failed subprocess despite advancing file", advance: true, fail: true, source: SourceClaudeLocalCache,
			expectedFailure: string(ReasonProbeFailed)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useDefaultClaudeConfigDir(t)
			_, root, lock := refreshFixture(t)
			ctx := t.Context()
			home := t.TempDir()
			now := time.Date(2026, 9, 8, 12, 0, 0, 0, time.UTC)
			fixture := claudeScheduleFixture{now: now, fetched: now.Add(-time.Hour), reset: now.Add(time.Hour), percent: 11}
			fixture.write(t, home)
			configPath := filepath.Join(home, ".claude.json")
			info, err := os.Stat(configPath)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			s := Scheduler{Store: root.store, ClaudeHome: home, Interval: 5 * time.Minute,
				Now: func() time.Time { return now },
				runClaudeUsage: func(_ context.Context, timeout time.Duration) (string, error) {
					calls++
					if timeout != 25*time.Second {
						t.Fatalf("probe budget: %s", timeout)
					}
					if tc.advance {
						fixture.fetched, fixture.percent = now, 29
						fixture.write(t, home)
						// An advanced payload can keep the same size and mtime.
						if err := os.Chtimes(configPath, info.ModTime(), info.ModTime()); err != nil {
							t.Fatal(err)
						}
					}
					if tc.fail {
						return "", &ClaudeFailureError{Kind: ClaudeFailureExit}
					}
					if tc.badProse {
						return claudeSonnetWeekLine, nil
					}
					return claudeProseSample, nil
				}}
			gates := map[Client]Reason{ClientClaude: ""}
			if _, _, err := s.RunRefresh(refreshContext(t), root, lock, TriggerBackground, gates); err != nil {
				t.Fatal(err)
			}
			rec := readLocalEnvelopeState(t, root.store)
			if calls != 1 || rec.usageAt != timeValue(now) || rec.failure != tc.expectedFailure ||
				rec.detail != tc.expectedDetail || rec.source != string(tc.source) {
				t.Fatalf("calls=%d, envelope=%+v", calls, rec)
			}
			if tc.expectedFailure == "" && tc.advance {
				windows, err := root.store.Windows(ctx, ClientClaude)
				if err != nil || len(windows) != 1 || windows[0].UsedPercent != 29 || windows[0].AccountEvidence != 1 {
					t.Fatalf("advancing cache was not committed: %+v, %v", windows, err)
				}
			}
			if tc.fail {
				// The failed attempt does not adopt its file observation; passive
				// refresh and StatusLine can still publish through the backoff.
				now = now.Add(time.Second)
				if _, _, err := s.RunRefresh(refreshContext(t), root, lock, TriggerLocalOnly, gates); err != nil {
					t.Fatal(err)
				}
				if _, err := root.store.RecordStatusLineCapture(ctx, now, nil,
					[]Observation{{WindowKey: ClaudeWindowSevenDay, UsedPercent: 60}}, nil); err != nil {
					t.Fatal(err)
				}
				windows, err := root.store.Windows(ctx, ClientClaude)
				if calls != 1 || rec.backoff == "" || err != nil || len(windows) != 2 || windows[0].UsedPercent != 29 {
					t.Fatalf("backoff blocked local observations: %+v, %v, calls=%d", windows, err, calls)
				}
			}
		})
	}
}

func TestClaudeSchedulePostUsageWithoutUsableBaseline(t *testing.T) {
	for _, tc := range []struct {
		name       string
		emptyCache bool
		fetched    time.Duration
		wantSource Source
	}{
		{name: "file appeared with two-hour-old cache", fetched: -2 * time.Hour, wantSource: SourceClaudeProse},
		{name: "file appeared with attempt-start cache", wantSource: SourceClaudeLocalCache},
		{name: "unusable cache replaced with two-hour-old windows", emptyCache: true, fetched: -2 * time.Hour, wantSource: SourceClaudeProse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useDefaultClaudeConfigDir(t)
			_, root, lock := refreshFixture(t)
			ctx := t.Context()
			home := t.TempDir()
			start := time.Date(2026, 9, 8, 12, 0, 0, 0, time.UTC)
			if tc.emptyCache {
				writeClaudeScheduleWindows(t, home, start.Add(-3*time.Hour), "null", "null", "[]")
			}
			calls := 0
			s := Scheduler{Store: root.store, ClaudeHome: home, Interval: 5 * time.Minute,
				Now: func() time.Time { return start },
				ProbeClaudeIdentity: func(context.Context, string) IdentityObservation {
					return IdentityObservation{Failure: IdentityIncomparable}
				},
				runClaudeUsage: func(context.Context, time.Duration) (string, error) {
					calls++
					cache := claudeScheduleFixture{fetched: start.Add(tc.fetched), reset: start.Add(time.Hour), percent: 29}
					cache.write(t, home)
					return claudeProseSample, nil
				}}
			if _, _, err := s.RunRefresh(refreshContext(t), root, lock, TriggerBackground, map[Client]Reason{ClientClaude: ""}); err != nil {
				t.Fatal(err)
			}
			windows, err := root.store.Windows(ctx, ClientClaude)
			if err != nil || calls != 1 || len(windows) == 0 || windows[0].Source != tc.wantSource ||
				!windows[0].ObservedAt.Equal(start) {
				t.Fatalf("calls=%d windows=%+v err=%v; want source %s at attempt start", calls, windows, err, tc.wantSource)
			}
		})
	}
}

func TestClaudeScheduleDoublesAfterTwoUnchangedUsageRuns(t *testing.T) {
	useDefaultClaudeConfigDir(t)
	_, root, lock := refreshFixture(t)
	ctx := t.Context()
	home := t.TempDir()
	anchor := time.Date(2026, 9, 8, 12, 0, 0, 0, time.UTC)
	fixture := claudeScheduleFixture{now: anchor, fetched: anchor, reset: anchor.Add(24 * time.Hour), percent: 42, model: true}
	fixture.write(t, home)
	probeCalls := 0
	s := Scheduler{Store: root.store, ClaudeHome: home, Interval: 15 * time.Minute, Now: func() time.Time { return fixture.now },
		runClaudeUsage: func(context.Context, time.Duration) (string, error) {
			probeCalls++
			fixture.fetched = fixture.now
			fixture.write(t, home)
			return "", nil // the post-probe cache advances on each call
		}}
	run := func(trigger Trigger) {
		t.Helper()
		if _, _, err := s.RunRefresh(refreshContext(t), root, lock, trigger, map[Client]Reason{ClientClaude: ""}); err != nil {
			t.Fatal(err)
		}
	}
	assertCadence := func(runs int, interval time.Duration) {
		t.Helper()
		got := readLocalEnvelopeState(t, root.store)
		if got.runs != runs || got.interval != int(interval/time.Second) {
			t.Fatalf("cadence=(%d,%ds), want (%d,%s)", got.runs, got.interval, runs, interval)
		}
	}
	run(TriggerBackground)
	if probeCalls != 0 {
		t.Fatal("fresh initial cache probed")
	}
	for i, want := range []time.Duration{0, 30, 30, 60, 60, 60} {
		fixture.now = fixture.now.Add(time.Minute)
		run(TriggerManual)
		assertCadence((i+1)%2, want*time.Minute)
	}

	fixture.now = fixture.now.Add(25 * time.Minute)
	run(TriggerBackground)
	if probeCalls != 6 {
		t.Fatal("the idle interval did not suppress an older-than-base cache")
	}
	// A one-minute reset move by itself does not change the cadence.
	fixture.now = fixture.now.Add(time.Minute)
	fixture.fetched = fixture.now
	fixture.reset = fixture.reset.Add(time.Minute)
	fixture.write(t, home)
	run(TriggerLocalOnly)
	assertCadence(0, time.Hour)

	// Remove a model, change the percentage, then move only the reset
	// beyond the tolerance. Each is material on its own.
	for _, change := range []func(){
		func() { fixture.model = false },
		func() { fixture.percent++ },
		func() { fixture.reset = fixture.reset.Add(alertInstanceTolerance + time.Millisecond) },
	} {
		change()
		fixture.now = fixture.now.Add(time.Minute)
		run(TriggerManual)
		assertCadence(0, 0)
		fixture.now = fixture.now.Add(time.Minute)
		run(TriggerManual)
		assertCadence(1, 0)
	}

	fixture.now = fixture.now.Add(time.Minute)
	run(TriggerManual)
	assertCadence(0, 30*time.Minute)
	if _, err := root.store.RecordStatusLineCapture(ctx, fixture.now.Add(time.Second), nil, []Observation{{
		WindowKey: ClaudeWindowFiveHour, UsedPercent: float64(fixture.percent), ResetsAt: fixture.reset.Add(-alertInstanceTolerance),
	}}, nil); err != nil {
		t.Fatal(err)
	}
	assertCadence(0, 30*time.Minute)
	if _, err := root.store.RecordStatusLineCapture(ctx, fixture.now.Add(2*time.Second), nil, []Observation{{
		WindowKey: ClaudeWindowFiveHour, UsedPercent: 77, ResetsAt: fixture.reset,
	}}, nil); err != nil {
		t.Fatal(err)
	}
	assertCadence(0, 0)

	// Two matching structured attempts reestablish idle cadence. Refreshing
	// locally just after the reset clears it without spending a usage attempt.
	for range 3 {
		fixture.now = fixture.now.Add(time.Minute)
		run(TriggerManual)
	}
	assertCadence(0, 30*time.Minute)
	lastAttempt := readLocalEnvelopeState(t, root.store).usageAt
	fixture.now = fixture.reset.Add(time.Second)
	run(TriggerLocalOnly)
	assertCadence(0, 0)
	if got := readLocalEnvelopeState(t, root.store).usageAt; got != lastAttempt {
		t.Fatalf("passive refresh spent an attempt: %s / %s", got, lastAttempt)
	}
}

func TestClaudeScheduleDegradedKeepsOriginalAuthAndUsageCadence(t *testing.T) {
	_, root, lock := refreshFixture(t)
	now := time.Date(2026, 9, 8, 12, 0, 0, 0, time.UTC)
	idCalls, usageCalls := 0, 0
	s := Scheduler{Store: root.store, ClaudeHome: t.TempDir(), Interval: 15 * time.Minute,
		Now: func() time.Time { return now },
		ProbeClaudeIdentity: func(context.Context, string) IdentityObservation {
			idCalls++
			return syntheticClaudeIdentity(1, 1)
		},
		ProbeClaudeProse: func(context.Context, time.Time, time.Duration) (ClaudeProseResult, error) {
			usageCalls++
			return ClaudeProseResult{Windows: []Observation{{
				WindowKey: ClaudeWindowFiveHour, UsedPercent: 33, ResetsAt: now.Add(time.Minute),
			}}}, nil
		}}
	run := func() {
		t.Helper()
		if _, _, err := s.RunRefresh(refreshContext(t), root, lock, TriggerBackground, map[Client]Reason{ClientClaude: ""}); err != nil {
			t.Fatal(err)
		}
	}
	run()
	if _, err := root.core.DB.Exec(`UPDATE quota_envelopes_v2 SET usage_interval_seconds=3600 WHERE client='claude'`); err != nil {
		t.Fatal(err)
	}
	now = now.Add(14 * time.Minute)
	run()
	if idCalls != 1 || usageCalls != 1 {
		t.Fatalf("local reset or cache rules leaked into degraded scheduling: auth=%d usage=%d", idCalls, usageCalls)
	}
	now = now.Add(time.Minute)
	run()
	if idCalls != 2 || usageCalls != 2 {
		t.Fatalf("degraded interval should admit both probes: auth=%d usage=%d", idCalls, usageCalls)
	}
}

func TestClaudeScheduleManualDoesNotBypassSingleFlight(t *testing.T) {
	useDefaultClaudeConfigDir(t)
	_, root, lock := refreshFixture(t)
	home := t.TempDir()
	now := time.Date(2026, 9, 8, 12, 0, 0, 0, time.UTC)
	claudeScheduleFixture{fetched: now, reset: now.Add(time.Hour), percent: 10}.write(t, home)
	calls := 0
	s := Scheduler{Store: root.store, ClaudeHome: home, Interval: time.Minute,
		Now: func() time.Time { return now },
		runClaudeUsage: func(context.Context, time.Duration) (string, error) {
			calls++
			return claudeProseSample, nil
		}}
	gates := map[Client]Reason{ClientClaude: ""}
	finish, err := beginQuotaQuery(refreshContext(t), root.dir, ClientClaude)
	if err != nil {
		t.Fatal(err)
	}
	defer finish.release()
	if _, _, err := s.RunRefresh(refreshContext(t), root, lock, TriggerManual, gates); err != nil || calls != 0 || gates[ClientClaude] != RefreshQueryBusy {
		t.Fatalf("concurrent manual probe: calls=%d gate=%q err=%v", calls, gates[ClientClaude], err)
	}
	finish.release()
	gates[ClientClaude] = ""
	if _, _, err := s.RunRefresh(refreshContext(t), root, lock, TriggerManual, gates); err != nil || calls != 1 {
		t.Fatalf("manual without contention: calls=%d err=%v", calls, err)
	}
}
