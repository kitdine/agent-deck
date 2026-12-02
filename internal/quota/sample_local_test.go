package quota

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

const (
	sampleAccountUUID = "5a3f7d10-1111-4000-8000-0000000000aa"
	sampleOrgUUID     = "5a3f7d10-2222-4000-8000-0000000000bb"
	sampleEmail       = "sample-sentinel@example.test"
	sampleModelKey    = "seven_day_model:fable"
)

type localSampleFixture struct {
	*sampleFixture
	home string
	// usage runs inside each fake /usage, after its virtual duration.
	usage func()
	prose []Observation
}

// localCache is one written .claude.json. An empty field omits that part.
type localCache struct {
	account, cacheAccount, email, org string
	fetchedAt                         time.Time
	utilization                       string
}

func sampleCache(fetchedAt time.Time, used int, reset time.Time) localCache {
	return localCache{
		account: sampleAccountUUID, cacheAccount: sampleAccountUUID, email: sampleEmail, org: sampleOrgUUID, fetchedAt: fetchedAt,
		utilization: fmt.Sprintf(`{"five_hour":{"utilization":%d,"resets_at":%q},"seven_day":{"utilization":%d,"resets_at":%q},
			"limits":[{"kind":"weekly_scoped","percent":%d,"resets_at":%q,"scope":{"model":{"display_name":"Fable"}}}]}`,
			used, timeValue(reset), used+10, timeValue(reset.Add(48*time.Hour)), used+20, timeValue(reset.Add(48*time.Hour))),
	}
}

func (c localCache) withLogin(account string) localCache {
	switch account {
	case "b":
		c.account, c.cacheAccount, c.org = "account-b", "account-b", "org-b"
	case "invalid email":
		c.email = "not-an-address"
	case "missing email":
		c.email = ""
	case "missing organization":
		c.org = ""
	case "invalid organization":
		c.org = " "
	}
	return c
}

func (f *localSampleFixture) write(t *testing.T, c localCache) {
	t.Helper()
	writeClaudeConfig(t, f.home, []byte(fmt.Sprintf(`{"oauthAccount":{"accountUuid":%q,"emailAddress":%q,"organizationUuid":%q},
		"cachedUsageUtilization":{"accountUuid":%q,"fetchedAtMs":%d,"utilization":%s}}`,
		c.account, c.email, c.org, c.cacheAccount, c.fetchedAt.UnixMilli(), c.utilization)))
}

func newLocalSampleFixture(t *testing.T) *localSampleFixture {
	t.Helper()
	useDefaultClaudeConfigDir(t)
	f := &localSampleFixture{sampleFixture: newSampleFixture(t), home: t.TempDir()}
	if _, err := loadClaudeIdentityKey(f.sampler.StateRoot); err != nil {
		t.Fatal(err)
	}
	f.now = time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	reset := f.now.Add(3 * time.Hour)
	f.prose = []Observation{
		{Client: ClientClaude, Source: SourceClaudeProse, WindowKey: ClaudeWindowFiveHour, Pool: "claude", Slot: ClaudeWindowFiveHour,
			UsedPercent: 40, WindowMinutes: 300, ResetsAt: reset},
		{Client: ClientClaude, Source: SourceClaudeProse, WindowKey: sampleModelKey, Pool: "claude", Slot: sampleModelKey,
			Label: "Fable", UsedPercent: 60, WindowMinutes: 10080, ResetsAt: reset.Add(48 * time.Hour), VendorOrder: 2},
	}
	f.sampler.Scheduler.ClaudeHome = f.home
	f.sampler.Scheduler.ProbeClaudeProse = func(_ context.Context, at time.Time, _ time.Duration) (ClaudeProseResult, error) {
		f.calls++
		f.now = f.now.Add(2 * time.Second)
		if f.usage != nil {
			f.usage()
		}
		return ClaudeProseResult{Windows: slices.Clone(f.prose)}, f.failure
	}
	return f
}

// refreshCache makes the next /usage write back an advanced cache.
func (f *localSampleFixture) refreshCache(t *testing.T, used int) {
	f.usage = func() { f.write(t, sampleCache(f.now.Add(-time.Second), used, f.reset())) }
}

func (f *localSampleFixture) reset() time.Time {
	return time.Date(2026, 11, 19, 15, 0, 0, 0, time.UTC)
}

func (f *localSampleFixture) endpoint(t *testing.T, slot sampleSlot, finish bool) sampleEndpoint {
	t.Helper()
	_, raw, after := f.row(t, ClientClaude, slot)
	if finish {
		raw = after
	}
	var endpoint sampleEndpoint
	if err := json.Unmarshal([]byte(raw), &endpoint); err != nil {
		t.Fatalf("decode %q: %v", raw, err)
	}
	return endpoint
}

// evaluate values the sample with one six-dollar call inside its interval.
func (f *localSampleFixture) evaluate(t *testing.T, between time.Time) map[string]WindowValuation {
	t.Helper()
	tx, err := f.core.DB.BeginTx(f.ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	input, err := ReadSessionMeasurement(f.ctx, tx, ClientClaude, "selected", nil)
	if err != nil {
		t.Fatal(err)
	}
	input.Calls = []ValuationCall{{Client: ClientClaude, SessionID: "selected", OccurredAt: between, Pool: "claude",
		Eligibility: EligibilityIncluded, Currency: "USD", Amount: "6.00", PriceComplete: true}}
	rows := make(map[string]WindowValuation)
	for _, row := range EvaluateValuation(input).Windows {
		rows[row.WindowKey] = row
	}
	return rows
}

// measure takes both endpoints twenty minutes apart.
func (f *localSampleFixture) measure(t *testing.T, start, finish func()) time.Time {
	t.Helper()
	start()
	f.run(t, SampleStart, ClientClaude, "selected", "")
	between := f.now.Add(10 * time.Minute)
	f.now = f.now.Add(20 * time.Minute)
	finish()
	f.run(t, SampleFinish, ClientClaude, "selected", "")
	return between
}

func (f *localSampleFixture) applyIdentity(t *testing.T) ClaudeIdentityResult {
	t.Helper()
	config, err := readClaudeLocalConfig(f.home)
	if err != nil {
		t.Fatal(err)
	}
	writer := f.sampler.Scheduler.Store
	lock, err := store.AcquireQuotaRefreshLock(f.ctx, f.sampler.StateRoot, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	cycle := startIdentityCycle(t, f.ctx, writer, lock, f.now)
	guard, err := writer.ReconcileQuotaDelivery(f.ctx, cycle)
	if err != nil {
		t.Fatal(err)
	}
	result, err := guard.ApplyClaudeIdentity(f.ctx, config.identity(f.sampler.StateRoot, f.now), time.Time{}, time.Time{})
	if err != nil || result.Outcome != WriteCommitted {
		t.Fatalf("identity = %+v, %v", result, err)
	}
	return result
}

func (f *localSampleFixture) establishBaseline(t *testing.T) {
	t.Helper()
	f.write(t, sampleCache(f.now.Add(-time.Minute), 30, f.reset()))
	f.applyIdentity(t)
}

func (f *localSampleFixture) resetIdentityKey(t *testing.T) {
	t.Helper()
	if err := os.Remove(filepath.Join(f.sampler.StateRoot, claudeIdentityKeyName)); err != nil {
		t.Fatal(err)
	}
}

func TestSampleClaudeFileEndpoints(t *testing.T) {
	f := newLocalSampleFixture(t)
	f.write(t, sampleCache(f.now.Add(-time.Minute), 30, f.reset()))
	f.applyIdentity(t)
	attempted := timeValue(f.now.Add(-time.Hour))
	f.exec(t, `INSERT INTO quota_envelopes_v2(client) VALUES('claude') ON CONFLICT(client) DO NOTHING`)
	f.exec(t, `UPDATE quota_envelopes_v2 SET failure='probe_failed',failure_at=?,failure_observed_at=?,backoff_until=?,
		usage_attempted_at=?,usage_unchanged_runs=1,usage_interval_seconds=1200 WHERE client='claude'`,
		attempted, attempted, attempted, attempted)

	var fetched time.Time
	f.usage = func() {
		fetched = f.now.Add(-time.Second)
		f.write(t, sampleCache(fetched, 40, f.reset()))
	}
	started := f.now
	f.run(t, SampleStart, ClientClaude, "selected", "")
	key, err := loadClaudeIdentityKey(f.sampler.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	want := deriveClaudeComparison(key, claudeSubscriptionKind, sampleEmail, "org:"+sampleOrgUUID)
	start := f.endpoint(t, sampleActive, false)
	if start.ObservedAt == nil || !start.ObservedAt.Equal(fetched) {
		t.Fatalf("start observation = %v, want %v", start.ObservedAt, fetched)
	}
	if start.Source != SourceClaudeLocalCache || start.AccountDigest != hex.EncodeToString(want.correlation[:]) ||
		start.AccountKeyID != hex.EncodeToString(want.keyID[:]) || !start.ProbeStartedAt.Equal(started) || !start.ProbeCompletedAt.Equal(f.now) {
		t.Fatalf("start endpoint = %+v", start)
	}
	var identities [][4]any
	for _, w := range start.Windows {
		identities = append(identities, [4]any{w.WindowKey, w.Pool, w.Slot, w.UsedPercent})
		if w.PrecisionPP != nil || w.ResetsAt == nil {
			t.Fatalf("window precision or reset = %+v", w)
		}
	}
	if !reflect.DeepEqual(identities, [][4]any{
		{ClaudeWindowFiveHour, "claude", ClaudeWindowFiveHour, 40.0},
		{ClaudeWindowSevenDay, "claude", ClaudeWindowSevenDay, 50.0},
		{sampleModelKey, "claude:fable", sampleModelKey, 60.0},
	}) {
		t.Fatalf("start windows = %v", identities)
	}

	windows, err := f.sampler.Scheduler.Store.Windows(f.ctx, ClientClaude)
	if err != nil || len(windows) != 3 {
		t.Fatalf("rolling windows = %+v, %v", windows, err)
	}
	for _, w := range windows {
		if w.Source != SourceClaudeLocalCache || !w.ObservedAt.Equal(fetched) || w.AccountEvidence != 1 {
			t.Fatalf("rolling window = %+v, want fetched at %v with evidence", w, fetched)
		}
	}
	var accountID int
	if err := f.core.DB.QueryRow(`SELECT count(*) FROM quota_windows_v2 WHERE client='claude' AND account_id<>''`).Scan(&accountID); err != nil || accountID != 0 {
		t.Fatalf("windows with a Claude account ID = %d, %v", accountID, err)
	}
	var source, observed, failure, backoff, storedAttempt string
	var runs, interval int
	if err := f.core.DB.QueryRow(`SELECT source,observed_at,failure||failure_at||failure_observed_at,backoff_until,usage_attempted_at,
		usage_unchanged_runs,usage_interval_seconds FROM quota_envelopes_v2 WHERE client='claude'`).
		Scan(&source, &observed, &failure, &backoff, &storedAttempt, &runs, &interval); err != nil {
		t.Fatal(err)
	}
	if source != string(SourceClaudeLocalCache) || observed != timeValue(fetched) || failure != "" || backoff != "" {
		t.Fatalf("envelope source=%s observed=%s failure=%q backoff=%q", source, observed, failure, backoff)
	}
	if storedAttempt != attempted || runs != 0 || interval != 0 {
		t.Fatalf("schedule attempt=%s runs=%d interval=%d; a material change restores only the cadence", storedAttempt, runs, interval)
	}

	between := f.now.Add(10 * time.Minute)
	f.now = f.now.Add(20 * time.Minute)
	f.refreshCache(t, 44)
	f.run(t, SampleFinish, ClientClaude, "selected", "")
	if finish := f.endpoint(t, sampleLatest, true); finish.Source != start.Source ||
		finish.AccountDigest != start.AccountDigest || finish.AccountKeyID != start.AccountKeyID {
		t.Fatalf("finish endpoint = %+v", finish)
	}
	rows := f.evaluate(t, between)
	assumptions := []ValuationAssumption{AssumeSessionUsesSampledAccount, AssumeAllChangeFromSelectedUsage,
		AssumeReportedUsageSettled, AssumeReportedPrecisionUnknown}
	for _, key := range []string{ClaudeWindowFiveHour, ClaudeWindowSevenDay} {
		row := rows[key]
		assertObservedDelta(t, row, 4)
		if row.Estimate == nil || row.Estimate.Amount != "150.000000000" || row.Reason != "" ||
			row.Pool != "claude" || row.Before.Source != SourceClaudeLocalCache || !reflect.DeepEqual(row.Assumptions, assumptions) {
			t.Fatalf("%s = %+v", key, row)
		}
	}
	model := rows[sampleModelKey]
	assertObservedDelta(t, model, 4)
	if model.Reason != ValuationPoolUnresolved || model.Pool != "claude:fable" || model.Estimate != nil || model.KnownBasis != nil {
		t.Fatalf("model window = %+v", model)
	}
}

func TestSampleClaudeEndpointSourceSelection(t *testing.T) {
	const local, text = SourceClaudeLocalCache, SourceClaudeProse
	parseFailure := &ClaudeFailureError{Kind: ClaudeFailureParse, Err: &ProseParseError{Detail: DetailMissingLine}}
	for _, tc := range []struct {
		name     string
		baseline bool
		// fetched is relative to the start of the run; nil leaves the file as it was.
		fetched   *time.Duration
		mutate    func(*localCache)
		customDir bool
		failure   error
		want      Source
		code      SampleErrorCode
	}{
		{name: "advanced past baseline", baseline: true, fetched: ptr(time.Second), want: local},
		{name: "advanced but fetched before the run", baseline: true, fetched: ptr(-time.Millisecond), want: local},
		{name: "unchanged", baseline: true, fetched: ptr(-time.Minute), want: text},
		{name: "moved back", baseline: true, fetched: ptr(-time.Hour), want: text},
		{name: "no baseline at run start", fetched: ptr(time.Duration(0)), want: local},
		{name: "no baseline before run start", fetched: ptr(-time.Millisecond), want: text},
		{name: "no file", want: text},
		{name: "void cache", baseline: true, fetched: ptr(time.Second), mutate: func(c *localCache) { c.cacheAccount = "another" }, want: text},
		{name: "no windows", baseline: true, fetched: ptr(time.Second), mutate: func(c *localCache) { c.utilization = `{"limits":[]}` }, want: text},
		{name: "unverified config directory", baseline: true, fetched: ptr(time.Second), customDir: true, want: text},
		{name: "parse failure with advanced cache", baseline: true, fetched: ptr(time.Second), failure: parseFailure, want: local},
		{name: "parse failure without advance", baseline: true, fetched: ptr(-time.Minute), failure: parseFailure, code: SampleProbeFailed},
		{name: "failed run with advanced cache", baseline: true, fetched: ptr(time.Second),
			failure: &ClaudeFailureError{Kind: ClaudeFailureExit}, code: SampleProbeFailed},
		{name: "timed out run with advanced cache", baseline: true, fetched: ptr(time.Second),
			failure: &ClaudeFailureError{Kind: ClaudeFailureDeadline}, code: SampleProbeFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLocalSampleFixture(t)
			if tc.customDir {
				t.Setenv("CLAUDE_CONFIG_DIR", f.home)
			}
			if tc.baseline {
				f.write(t, sampleCache(f.now.Add(-time.Minute), 30, f.reset()))
			}
			run := f.now
			f.failure = tc.failure
			f.usage = func() {
				if tc.fetched == nil {
					return
				}
				cache := sampleCache(run.Add(*tc.fetched), 40, f.reset())
				if tc.mutate != nil {
					tc.mutate(&cache)
				}
				f.write(t, cache)
			}
			f.run(t, SampleStart, ClientClaude, "selected", tc.code)
			if tc.code != "" {
				if generation, _, _ := f.row(t, ClientClaude, sampleActive); generation != "" {
					t.Fatal("failed probe published an endpoint")
				}
				return
			}
			got := f.endpoint(t, sampleActive, false)
			if (got.ObservedAt != nil) != (tc.want == local) {
				t.Fatalf("observation = %v from %s", got.ObservedAt, got.Source)
			}
			if got.Source != tc.want || (got.AccountDigest != "") != (tc.want == local) || (got.AccountKeyID != "") != (tc.want == local) {
				t.Fatalf("endpoint = %+v, want source %s", got, tc.want)
			}
			for _, w := range got.Windows {
				if w.WindowKey == sampleModelKey && w.Pool != "claude:fable" {
					t.Fatalf("model pool = %q", w.Pool)
				}
			}
		})
	}
}

func TestSampleClaudeSourceDifferenceKeepsSample(t *testing.T) {
	for _, structuredFirst := range []bool{true, false} {
		t.Run(fmt.Sprintf("structured first %t", structuredFirst), func(t *testing.T) {
			f := newLocalSampleFixture(t)
			structured := func() { f.refreshCache(t, 40) }
			text := func() { f.usage = nil }
			start, finish := structured, text
			if !structuredFirst {
				start, finish = text, structured
			}
			between := f.measure(t, start, finish)
			if a, b := f.endpoint(t, sampleLatest, false).Source, f.endpoint(t, sampleLatest, true).Source; a == b {
				t.Fatalf("both endpoints came from %s", a)
			}
			for key, row := range f.evaluate(t, between) {
				want := ValuationWindowUnverified
				if key == ClaudeWindowSevenDay {
					want = ValuationWindowMissing
				}
				if row.Reason != want || row.Estimate != nil || row.ObservedDeltaPP != nil {
					t.Fatalf("%s = %+v, want %s", key, row, want)
				}
			}
		})
	}
}

func TestSampleClaudeTextEndpointsStayUnverified(t *testing.T) {
	f := newLocalSampleFixture(t)
	between := f.measure(t, func() {}, func() { f.prose[0].UsedPercent, f.prose[1].UsedPercent = 44, 63 })
	rows := f.evaluate(t, between)
	row := rows[ClaudeWindowFiveHour]
	assertObservedDelta(t, row, 4)
	if row.Estimate == nil || row.Estimate.Amount != "150.000000000" || row.Assumptions[0] != AssumeAccountUnverified ||
		slices.Contains(row.Assumptions, AssumeSessionUsesSampledAccount) {
		t.Fatalf("text valuation = %+v", row)
	}
	model := rows[sampleModelKey]
	assertObservedDelta(t, model, 3)
	if model.Reason != ValuationPoolUnresolved || model.Pool != "claude:fable" || model.Estimate != nil {
		t.Fatalf("text model window = %+v", model)
	}
}

func TestSampleClaudeMissingDigestIsUnverified(t *testing.T) {
	anonymous := func(f *localSampleFixture, t *testing.T, used int) func() {
		return func() {
			f.usage = func() {
				cache := sampleCache(f.now.Add(-time.Second), used, f.reset())
				cache.email = "not-an-address"
				f.write(t, cache)
			}
		}
	}
	known := func(f *localSampleFixture, t *testing.T, used int) func() {
		return func() { f.refreshCache(t, used) }
	}
	type write func(*localSampleFixture, *testing.T, int) func()
	for _, tc := range []struct {
		name          string
		start, finish write
	}{{"start", anonymous, known}, {"finish", known, anonymous}, {"both", anonymous, anonymous}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLocalSampleFixture(t)
			between := f.measure(t, tc.start(f, t, 40), tc.finish(f, t, 44))
			row := f.evaluate(t, between)[ClaudeWindowFiveHour]
			assertObservedDelta(t, row, 4)
			if row.Estimate == nil || row.Reason != "" || row.Before.Source != SourceClaudeLocalCache ||
				!reflect.DeepEqual(row.Assumptions, []ValuationAssumption{AssumeAccountUnverified, AssumeAllChangeFromSelectedUsage,
					AssumeReportedUsageSettled, AssumeReportedPrecisionUnknown}) {
				t.Fatalf("valuation = %+v", row)
			}
		})
	}
}

func TestSampleClaudeAccountChangeDropsSample(t *testing.T) {
	f := newLocalSampleFixture(t)
	f.refreshCache(t, 40)
	f.run(t, SampleStart, ClientCodex, "selected", "")
	f.run(t, SampleStart, ClientClaude, "selected", "")
	f.now = f.now.Add(20 * time.Minute)
	f.usage = func() {
		cache := sampleCache(f.now.Add(-time.Second), 5, f.reset())
		cache.account, cache.cacheAccount, cache.org = "account-b", "account-b", "org-b"
		f.write(t, cache)
	}
	f.run(t, SampleFinish, ClientClaude, "selected", SampleAccountChanged)
	for _, slot := range []sampleSlot{sampleActive, sampleLatest} {
		if generation, _, _ := f.row(t, ClientClaude, slot); generation != "" {
			t.Fatalf("account change kept %s", slot)
		}
	}
	if generation, _, _ := f.row(t, ClientCodex, sampleActive); generation == "" {
		t.Fatal("Claude account change dropped the Codex sample")
	}
}

func TestSampleClaudeOlderLatestDoesNotDropActiveStart(t *testing.T) {
	f := newLocalSampleFixture(t)
	f.measure(t, func() { f.refreshCache(t, 40) }, func() { f.refreshCache(t, 41) })
	f.now = f.now.Add(time.Minute)
	f.usage = nil
	f.run(t, SampleStart, ClientClaude, "selected", "")
	if generation, _, _ := f.row(t, ClientClaude, sampleLatest); generation == "" {
		t.Fatal("a text start dropped the completed sample")
	}
	f.now = f.now.Add(time.Minute)
	other := func() {
		cache := sampleCache(f.now.Add(-time.Second), 5, f.reset())
		cache.account, cache.cacheAccount, cache.org = "account-b", "account-b", "org-b"
		f.write(t, cache)
	}
	f.usage = other
	f.run(t, SampleFinish, ClientClaude, "selected", "")
	if got := f.endpoint(t, sampleLatest, false); got.Source != SourceClaudeProse {
		t.Fatalf("completed start = %+v", got)
	}

	// A start that identifies another account drops the older completed one.
	f.now = f.now.Add(time.Minute)
	f.refreshCache(t, 42)
	f.run(t, SampleStart, ClientClaude, "selected", "")
	if generation, _, _ := f.row(t, ClientClaude, sampleLatest); generation != "" {
		t.Fatal("a known new account kept the older completed sample")
	}
}

func TestSampleClaudeIdentityKeyReset(t *testing.T) {
	t.Run("refresh invalidates", func(t *testing.T) {
		f := newLocalSampleFixture(t)
		f.refreshCache(t, 40)
		f.write(t, sampleCache(f.now.Add(-time.Minute), 30, f.reset()))
		f.applyIdentity(t)
		f.measure(t, func() {}, func() {})
		f.now = f.now.Add(time.Minute)
		f.run(t, SampleStart, ClientClaude, "selected", "")
		f.resetIdentityKey(t)
		if result := f.applyIdentity(t); result.Invalidation != InvalidatedIdentityKeyReset {
			t.Fatalf("identity = %+v", result)
		}
		for _, slot := range []sampleSlot{sampleActive, sampleLatest} {
			if generation, _, _ := f.row(t, ClientClaude, slot); generation != "" {
				t.Fatalf("key reset kept %s", slot)
			}
		}
		f.run(t, SampleFinish, ClientClaude, "selected", SampleMissing)
	})
	t.Run("finish before refresh", func(t *testing.T) {
		f := newLocalSampleFixture(t)
		f.refreshCache(t, 40)
		f.run(t, SampleStart, ClientClaude, "selected", "")
		f.resetIdentityKey(t)
		if _, err := loadClaudeIdentityKey(f.sampler.StateRoot); err != nil {
			t.Fatal(err)
		}
		f.now = f.now.Add(20 * time.Minute)
		f.run(t, SampleFinish, ClientClaude, "selected", SampleAccountChanged)
		if generation, _, _ := f.row(t, ClientClaude, sampleActive); generation != "" {
			t.Fatal("endpoints under different keys were kept")
		}
	})
}

func TestSampleClaudeAccountEvidenceRequiresBaseline(t *testing.T) {
	for _, tc := range []struct {
		name     string
		baseline string
		want     int
		windows  int
	}{{"none", "", 0, 0}, {"same", sampleOrgUUID, 1, 3}, {"other", "org-b", 0, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLocalSampleFixture(t)
			if tc.baseline != "" {
				cache := sampleCache(f.now.Add(-time.Minute), 30, f.reset())
				cache.org = tc.baseline
				f.write(t, cache)
				f.applyIdentity(t)
			}
			f.refreshCache(t, 40)
			f.run(t, SampleStart, ClientClaude, "selected", "")
			windows, err := f.sampler.Scheduler.Store.Windows(f.ctx, ClientClaude)
			if err != nil || len(windows) != tc.windows {
				t.Fatalf("windows = %+v, %v", windows, err)
			}
			for _, w := range windows {
				if w.AccountEvidence != tc.want {
					t.Fatalf("evidence = %+v, want %d", w, tc.want)
				}
			}
		})
	}
}

func TestSampleClaudeCadenceFollowsOnlyMaterialFileChange(t *testing.T) {
	for _, structured := range []bool{true, false} {
		t.Run(fmt.Sprintf("structured %t", structured), func(t *testing.T) {
			f := newLocalSampleFixture(t)
			if structured {
				f.establishBaseline(t)
			}
			attempted := timeValue(f.now.Add(-time.Hour))
			sample := func(used, runs, interval int) {
				t.Helper()
				f.now = f.now.Add(time.Minute)
				if structured {
					f.refreshCache(t, used)
				}
				f.prose[0].UsedPercent = float64(used)
				f.exec(t, `INSERT INTO quota_envelopes_v2(client) VALUES('claude') ON CONFLICT(client) DO NOTHING`)
				f.exec(t, `UPDATE quota_envelopes_v2 SET usage_unchanged_runs=1,usage_interval_seconds=1200,usage_attempted_at=? WHERE client='claude'`, attempted)
				f.run(t, SampleStart, ClientClaude, "selected", "")
				want := SourceClaudeProse
				if structured {
					want = SourceClaudeLocalCache
				}
				if got := f.endpoint(t, sampleActive, false).Source; got != want {
					t.Fatalf("source = %s, want %s", got, want)
				}
				f.run(t, SampleCancel, ClientClaude, "selected", "")
				state := readLocalEnvelopeState(t, f.sampler.Scheduler.Store)
				if state.runs != runs || state.interval != interval || state.usageAt != attempted {
					t.Fatalf("used %d: cadence = %+v, want %d runs at %d seconds", used, state, runs, interval)
				}
				windows, err := f.sampler.Scheduler.Store.Windows(f.ctx, ClientClaude)
				if err != nil || len(windows) == 0 || windows[0].UsedPercent != float64(used) {
					t.Fatalf("sample did not reach the rolling windows: %+v, %v", windows, err)
				}
			}
			changedRuns, changedInterval := 0, 0
			if !structured {
				changedRuns, changedInterval = 1, 1200
			}
			sample(40, changedRuns, changedInterval)
			sample(40, 1, 1200)
			sample(41, changedRuns, changedInterval)
		})
	}
}

func TestSampleClaudePruningAndNewerWindows(t *testing.T) {
	for _, tc := range []struct {
		name, utilization string
		text              bool
		want              []string
	}{
		{name: "limits listed", utilization: `{"five_hour":{"utilization":40,"resets_at":"2026-11-19T15:00:00Z"},
			"limits":[{"kind":"weekly_scoped","percent":7,"resets_at":"2026-11-21T15:00:00Z","scope":{"model":{"display_name":"Fable"}}}]}`,
			want: []string{ClaudeWindowFiveHour, ClaudeWindowSevenDay, sampleModelKey, "seven_day_model:newer"}},
		{name: "limits absent", utilization: `{"five_hour":{"utilization":40,"resets_at":"2026-11-19T15:00:00Z"}}`,
			want: []string{ClaudeWindowFiveHour, ClaudeWindowSevenDay, "seven_day_model:newer", "seven_day_model:old"}},
		{name: "text", text: true,
			want: []string{ClaudeWindowFiveHour, ClaudeWindowSevenDay, sampleModelKey, "seven_day_model:newer"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLocalSampleFixture(t)
			if !tc.text {
				f.establishBaseline(t)
			}
			seeded := map[string]time.Time{
				ClaudeWindowFiveHour: f.now.Add(time.Minute), ClaudeWindowSevenDay: f.now.Add(-time.Hour),
				"seven_day_model:old": f.now.Add(-time.Hour), "seven_day_model:newer": f.now.Add(time.Minute),
			}
			for key, at := range seeded {
				if accepted, _, _, err := f.sampler.Scheduler.Store.Record(f.ctx, Observation{Client: ClientClaude,
					Source: SourceClaudeStatusLine, WindowKey: key, ObservedAt: at, UsedPercent: 21}); err != nil || !accepted {
					t.Fatalf("seed %s: %t, %v", key, accepted, err)
				}
			}
			if !tc.text {
				f.usage = func() {
					cache := sampleCache(f.now.Add(-time.Second), 40, f.reset())
					cache.utilization = tc.utilization
					f.write(t, cache)
				}
			}
			f.run(t, SampleStart, ClientClaude, "selected", "")
			windows, err := f.sampler.Scheduler.Store.Windows(f.ctx, ClientClaude)
			if err != nil {
				t.Fatal(err)
			}
			var keys []string
			for _, w := range windows {
				keys = append(keys, w.WindowKey)
				if w.WindowKey == ClaudeWindowFiveHour && (w.UsedPercent != 21 || w.Source != SourceClaudeStatusLine) {
					t.Fatalf("older sample replaced a newer window: %+v", w)
				}
			}
			slices.Sort(keys)
			if !slices.Equal(keys, tc.want) {
				t.Fatalf("windows = %v, want %v", keys, tc.want)
			}
			if got := f.endpoint(t, sampleActive, false).Windows[0]; got.UsedPercent != 40 {
				t.Fatalf("endpoint lost its own reading: %+v", got)
			}
		})
	}
}

// A sample written before file endpoints existed has no digest or key ID.
func TestSampleClaudeOldSampleIsText(t *testing.T) {
	for _, structured := range []bool{false, true} {
		t.Run(fmt.Sprintf("finish structured %t", structured), func(t *testing.T) {
			f := newLocalSampleFixture(t)
			at := f.now
			f.exec(t, `INSERT INTO quota_session_samples(client,slot,generation,session_id,started_at,start_json) VALUES('claude','active','old','selected',?,?)`,
				timeValue(at), fmt.Sprintf(`{"version":1,"probe_started_at":%q,"probe_completed_at":%q,"source":"claude_prose","windows":[
					{"window_key":"five_hour","pool":"claude","slot":"five_hour","window_minutes":300,"used_percent":36,"resets_at":%q}]}`,
					timeValue(at), timeValue(at.Add(time.Second)), timeValue(f.reset())))
			f.now = at.Add(20 * time.Minute)
			if structured {
				f.refreshCache(t, 40)
			}
			f.run(t, SampleFinish, ClientClaude, "selected", "")
			row := f.evaluate(t, at.Add(10*time.Minute))[ClaudeWindowFiveHour]
			if structured {
				if row.Reason != ValuationWindowUnverified || row.Estimate != nil {
					t.Fatalf("old text start with a file finish = %+v", row)
				}
				return
			}
			assertObservedDelta(t, row, 4)
			if row.Estimate == nil || row.Assumptions[0] != AssumeAccountUnverified {
				t.Fatalf("old text sample = %+v", row)
			}
		})
	}
}

func TestSampleClaudePersistsNoRawIdentity(t *testing.T) {
	f := newLocalSampleFixture(t)
	f.write(t, sampleCache(f.now.Add(-time.Minute), 30, f.reset()))
	f.measure(t, func() { f.refreshCache(t, 40) }, func() { f.refreshCache(t, 44) })
	f.now = f.now.Add(time.Minute)
	f.run(t, SampleStart, ClientClaude, "selected", "")
	_, active, _ := f.row(t, ClientClaude, sampleActive)
	_, before, after := f.row(t, ClientClaude, sampleLatest)
	for _, raw := range []string{active, before, after} {
		var fields map[string]any
		if err := json.Unmarshal([]byte(raw), &fields); err != nil || len(fields) != 8 {
			t.Fatalf("stored endpoint fields = %v, %v", fields, err)
		}
		if d, _ := fields["account_digest"].(string); len(d) != 64 {
			t.Fatalf("digest = %q", d)
		}
		if id, _ := fields["account_key_id"].(string); len(id) != 16 {
			t.Fatalf("key ID = %q", id)
		}
	}
	files, err := filepath.Glob(filepath.Join(f.sampler.StateRoot, "*"))
	if err != nil || len(files) == 0 {
		t.Fatalf("state files = %v, %v", files, err)
	}
	inspected := false
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		inspected = inspected || bytes.Contains(data, []byte(`"account_digest":"`))
		for _, private := range []string{sampleEmail, strings.Split(sampleEmail, "@")[0], sampleAccountUUID, sampleOrgUUID} {
			if bytes.Contains(bytes.ToLower(data), []byte(private)) {
				t.Fatalf("%s retained %q", filepath.Base(path), private)
			}
		}
	}
	if !inspected {
		t.Fatal("inspected files do not hold the sample")
	}
}

func TestSampleClaudeBusyLockReadsNothing(t *testing.T) {
	f := newLocalSampleFixture(t)
	f.resetIdentityKey(t)
	f.refreshCache(t, 40)
	f.write(t, sampleCache(f.now.Add(-time.Minute), 30, f.reset()))
	lock, err := store.AcquireQuotaRefreshLock(f.ctx, f.sampler.StateRoot, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	if _, err := f.sampler.Run(f.ctx, SampleStart, ClientClaude, "selected"); !errors.Is(err, store.ErrStateBusy) || f.calls != 0 {
		t.Fatalf("held refresh lock allowed sampling: calls=%d, error=%v", f.calls, err)
	}
	if _, err := os.Lstat(filepath.Join(f.sampler.StateRoot, claudeIdentityKeyName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("identity key before the lock: %v", err)
	}
}

func ptr[T any](v T) *T { return &v }

func TestSampleClaudeCallAfterFinishReadingIsNotValued(t *testing.T) {
	f := newLocalSampleFixture(t)
	f.refreshCache(t, 40)
	f.run(t, SampleStart, ClientClaude, "selected", "")
	// A session refreshes the cache after the sampler reads it but before its
	// own probe, so the finish reading predates the run.
	f.now = f.now.Add(20 * time.Minute)
	finishProbe := f.now
	fetched := finishProbe.Add(-2 * time.Minute)
	f.usage = func() { f.write(t, sampleCache(fetched, 44, f.reset())) }
	f.run(t, SampleFinish, ClientClaude, "selected", "")
	if got := f.endpoint(t, sampleLatest, true).ObservedAt; got == nil || !got.Equal(fetched) {
		t.Fatalf("finish observation = %v, want %v", got, fetched)
	}

	late := f.evaluate(t, fetched.Add(time.Minute))[ClaudeWindowFiveHour]
	assertObservedDelta(t, late, 4)
	if late.Estimate != nil || late.Reason != ValuationNoReliableDelta || late.KnownBasis != nil {
		t.Fatalf("call after the finish reading = %+v", late)
	}
	if !late.After.ObservedAt.Equal(fetched) {
		t.Fatalf("finish reading time = %v, want %v", late.After.ObservedAt, fetched)
	}
	before := f.evaluate(t, fetched.Add(-time.Minute))[ClaudeWindowFiveHour]
	if before.Estimate == nil || before.Estimate.Amount != "150.000000000" {
		t.Fatalf("call before the finish reading = %+v", before)
	}
}

func TestSampleClaudeFirstBaselineDropsOldKeySamples(t *testing.T) {
	for _, tc := range []struct {
		name              string
		reset, structured bool
		wantLate, wantA   bool
	}{
		{name: "new key, structured", reset: true, structured: true},
		{name: "same key, structured", structured: true, wantLate: true, wantA: true},
		{name: "new key, text", reset: true, wantLate: true, wantA: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLocalSampleFixture(t)
			f.write(t, sampleCache(f.now.Add(-time.Minute), 30, f.reset()))
			if _, err := loadClaudeIdentityKey(f.sampler.StateRoot); err != nil {
				t.Fatal(err)
			}
			source := func() {
				if tc.structured {
					f.refreshCache(t, 40)
				}
			}
			f.measure(t, source, source)
			f.now = f.now.Add(time.Minute)
			f.run(t, SampleStart, ClientClaude, "selected", "")
			f.run(t, SampleStart, ClientCodex, "selected", "")
			if tc.reset {
				f.resetIdentityKey(t)
			}
			f.now = f.now.Add(time.Minute)
			if result := f.applyIdentity(t); result.Invalidation != "" {
				t.Fatalf("first baseline = %+v", result)
			}
			active, _, _ := f.row(t, ClientClaude, sampleActive)
			latest, _, _ := f.row(t, ClientClaude, sampleLatest)
			if (active != "") != tc.wantA || (latest != "") != tc.wantLate {
				t.Fatalf("active kept=%t latest kept=%t", active != "", latest != "")
			}
			if codex, _, _ := f.row(t, ClientCodex, sampleActive); codex == "" {
				t.Fatal("Claude key reset dropped the Codex sample")
			}
		})
	}
}

func TestSampleClaudeKeyCleanupRunsOnlyForFirstBaseline(t *testing.T) {
	f := newLocalSampleFixture(t)
	f.write(t, sampleCache(f.now.Add(-time.Minute), 30, f.reset()))
	f.refreshCache(t, 40)
	seed := func() {
		t.Helper()
		f.run(t, SampleStart, ClientClaude, "selected", "")
		// Only a sample that still names another key shows whether cleanup ran.
		f.exec(t, `UPDATE quota_session_samples SET start_json=json_set(start_json,'$.account_key_id','00000000000000ff') WHERE client='claude'`)
	}
	kept := func() bool {
		generation, _, _ := f.row(t, ClientClaude, sampleActive)
		return generation != ""
	}
	apply := func() {
		t.Helper()
		f.now = f.now.Add(time.Minute)
		if result := f.applyIdentity(t); result.Invalidation != "" {
			t.Fatalf("identity = %+v", result)
		}
	}
	seed()
	apply()
	if kept() {
		t.Fatal("the first baseline did not run the cleanup")
	}
	f.now = f.now.Add(time.Minute)
	seed()
	apply()
	if !kept() {
		t.Fatal("an ordinary refresh ran the cleanup")
	}
}

// With a baseline, a rotation keeps the existing flow: every Claude sample
// goes, whatever its source.
func TestSampleClaudeRotationWithBaselineDropsTextSamples(t *testing.T) {
	f := newLocalSampleFixture(t)
	f.write(t, sampleCache(f.now.Add(-time.Minute), 30, f.reset()))
	f.applyIdentity(t)
	f.measure(t, func() {}, func() {})
	f.now = f.now.Add(time.Minute)
	f.run(t, SampleStart, ClientClaude, "selected", "")
	f.resetIdentityKey(t)
	f.now = f.now.Add(time.Minute)
	if result := f.applyIdentity(t); result.Invalidation != InvalidatedIdentityKeyReset {
		t.Fatalf("identity = %+v", result)
	}
	for _, slot := range []sampleSlot{sampleActive, sampleLatest} {
		if generation, _, _ := f.row(t, ClientClaude, slot); generation != "" {
			t.Fatalf("rotation kept the %s text sample", slot)
		}
	}
}

// Each slot is judged by its own endpoints, on either side.
func TestSampleClaudeFirstBaselineJudgesEachSlot(t *testing.T) {
	f := newLocalSampleFixture(t)
	f.write(t, sampleCache(f.now.Add(-time.Minute), 30, f.reset()))
	f.measure(t, func() {}, func() { f.refreshCache(t, 40) }) // Only the finish has a key.
	f.usage = nil
	f.now = f.now.Add(time.Minute)
	f.run(t, SampleStart, ClientClaude, "selected", "")
	f.resetIdentityKey(t)
	f.now = f.now.Add(time.Minute)
	f.applyIdentity(t)
	if latest, _, _ := f.row(t, ClientClaude, sampleLatest); latest != "" {
		t.Fatal("a finish under the old key was kept")
	}
	if active, _, _ := f.row(t, ClientClaude, sampleActive); active == "" {
		t.Fatal("a text start was dropped")
	}
}

func TestSampleClaudePruningIgnoresEnvelopeFreshness(t *testing.T) {
	for _, structured := range []bool{false, true} {
		t.Run(fmt.Sprintf("structured %t", structured), func(t *testing.T) {
			f := newLocalSampleFixture(t)
			if structured {
				f.establishBaseline(t)
			}
			quotaStore := f.sampler.Scheduler.Store
			newer := f.now.Add(time.Hour)
			for key, at := range map[string]time.Time{
				ClaudeWindowFiveHour: f.now.Add(-time.Hour), ClaudeWindowSevenDay: newer,
				"seven_day_model:old":   f.now.Add(-time.Hour),
				"seven_day_model:newer": newer,
				// Text order differs from time order across offsets.
				"seven_day_model:zoned": f.now.Add(-time.Minute).In(time.FixedZone("fixture", 5*3600)),
			} {
				if accepted, _, _, err := quotaStore.Record(f.ctx, Observation{Client: ClientClaude, Source: SourceClaudeProse,
					WindowKey: key, ObservedAt: at, UsedPercent: 21}); err != nil || !accepted {
					t.Fatalf("seed %s: %t, %v", key, accepted, err)
				}
			}
			if err := quotaStore.PutEnvelope(f.ctx, EnvelopeRecord{Client: ClientClaude, Applicable: true,
				Source: SourceClaudeProse, ObservedAt: newer}); err != nil {
				t.Fatal(err)
			}
			if structured {
				f.refreshCache(t, 40)
			}
			f.run(t, SampleStart, ClientClaude, "selected", "")
			windows, err := quotaStore.Windows(f.ctx, ClientClaude)
			if err != nil {
				t.Fatal(err)
			}
			var keys []string
			for _, w := range windows {
				keys = append(keys, w.WindowKey)
				if w.WindowKey == ClaudeWindowSevenDay && w.UsedPercent != 21 {
					t.Fatalf("newer shared window changed: %+v", w)
				}
			}
			slices.Sort(keys)
			want := []string{ClaudeWindowFiveHour, ClaudeWindowSevenDay, "seven_day_model:newer"}
			if structured {
				want = []string{ClaudeWindowFiveHour, ClaudeWindowSevenDay, sampleModelKey, "seven_day_model:newer"}
			}
			if !slices.Equal(keys, want) {
				t.Fatalf("windows = %v, want %v", keys, want)
			}
			rec, _, err := quotaStore.Envelope(f.ctx, ClientClaude)
			if err != nil || rec.Source != SourceClaudeProse || !rec.ObservedAt.Equal(newer) {
				t.Fatalf("newer envelope = %+v, %v", rec, err)
			}
		})
	}
}

func TestSampleClaudeResetAfterFinishReadingKeepsEstimate(t *testing.T) {
	f := newLocalSampleFixture(t)
	f.establishBaseline(t)
	f.refreshCache(t, 40)
	f.run(t, SampleStart, ClientClaude, "selected", "")
	between := f.now.Add(10 * time.Minute)
	f.now = f.now.Add(20 * time.Minute)
	fetched := f.now.Add(-2 * time.Minute)
	for _, reading := range []struct {
		at   time.Time
		used float64
	}{{fetched.Add(80 * time.Second), 60}, {fetched.Add(90 * time.Second), 2}} {
		out, err := f.sampler.Scheduler.Store.RecordStatusLineCapture(f.ctx, reading.at, nil, []Observation{{
			WindowKey: ClaudeWindowFiveHour, UsedPercent: reading.used, WindowMinutes: 300, ResetsAt: f.reset()}}, nil)
		requireQuotaOutcome(t, out, err, WriteCommitted)
	}
	f.usage = func() { f.write(t, sampleCache(fetched, 44, f.reset())) }
	f.run(t, SampleFinish, ClientClaude, "selected", "")
	if at := f.endpoint(t, sampleLatest, true).Windows[0].ObservedResetAt; at == nil || !at.Equal(fetched.Add(90*time.Second)) {
		t.Fatalf("stored reset = %v", at)
	}
	row := f.evaluate(t, between)[ClaudeWindowFiveHour]
	assertObservedDelta(t, row, 4)
	if row.Reason != "" || row.Estimate == nil || row.Estimate.Amount != "150.000000000" {
		t.Fatalf("reset after the finish reading = %+v", row)
	}
}

func TestSampleClaudeStoredCacheEndpointWithoutObservationTime(t *testing.T) {
	f := newLocalSampleFixture(t)
	between := f.measure(t, func() { f.refreshCache(t, 40) }, func() { f.refreshCache(t, 44) })
	if row := f.evaluate(t, between)[ClaudeWindowFiveHour]; row.Estimate == nil {
		t.Fatalf("valued sample = %+v", row)
	}
	f.exec(t, `UPDATE quota_session_samples SET start_json=json_remove(start_json,'$.observed_at') WHERE client='claude'`)
	if row := f.evaluate(t, between)[ClaudeWindowFiveHour]; row.Reason != ValuationWindowUnverified || row.Estimate != nil {
		t.Fatalf("cache endpoint without an observation time = %+v", row)
	}
}

func TestSampleClaudeResetInFinishMillisecond(t *testing.T) {
	f := newLocalSampleFixture(t)
	f.establishBaseline(t)
	f.refreshCache(t, 40)
	f.run(t, SampleStart, ClientClaude, "selected", "")
	between := f.now.Add(10 * time.Minute)
	f.now = f.now.Add(20 * time.Minute)
	fetched := f.now.Add(-2 * time.Minute)
	for _, reading := range []struct {
		at   time.Time
		used float64
	}{{fetched.Add(-time.Minute), 60}, {fetched.Add(400 * time.Microsecond), 2}} {
		out, err := f.sampler.Scheduler.Store.RecordStatusLineCapture(f.ctx, reading.at, nil, []Observation{{
			WindowKey: ClaudeWindowFiveHour, UsedPercent: reading.used, WindowMinutes: 300, ResetsAt: f.reset()}}, nil)
		requireQuotaOutcome(t, out, err, WriteCommitted)
	}
	f.usage = func() { f.write(t, sampleCache(fetched.Add(800*time.Microsecond), 44, f.reset())) }
	f.run(t, SampleFinish, ClientClaude, "selected", "")
	if at := f.endpoint(t, sampleLatest, true).ObservedAt; !at.Equal(fetched) {
		t.Fatalf("finish observation = %v, want the millisecond %v", at, fetched)
	}
	row := f.evaluate(t, between)[ClaudeWindowFiveHour]
	if row.Reason != ValuationResetDetected || row.Estimate != nil || row.ObservedDeltaPP != nil {
		t.Fatalf("reset in the finish millisecond = %+v", row)
	}
}

// commitModel writes one ordinary Claude observation; a negative percentage
// reports no model windows and so prunes them.
func (f *localSampleFixture) commitModel(t *testing.T, prose bool, at time.Time, used float64) {
	t.Helper()
	writer := f.sampler.Scheduler.Store
	lock, err := store.AcquireQuotaRefreshLock(f.ctx, f.sampler.StateRoot, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	cycle := startIdentityCycle(t, f.ctx, writer, lock, at)
	state, err := writer.CommittedClaudeContext(f.ctx, cycle)
	if err != nil {
		t.Fatal(err)
	}
	var out WriteOutcome
	if prose {
		windows := []Observation{{WindowKey: ClaudeWindowFiveHour, UsedPercent: 41, WindowMinutes: 300, ResetsAt: f.reset()}}
		if used >= 0 {
			windows = append(windows, Observation{WindowKey: sampleModelKey, UsedPercent: used, WindowMinutes: 10080, ResetsAt: f.reset().Add(48 * time.Hour)})
		}
		out, err = writer.CommitClaudeUsage(f.ctx, cycle, state.Generation, ClaudeProseResult{Windows: windows}, ClaudeIdentityResult{})
	} else {
		limits := "[]"
		if used >= 0 {
			limits = fmt.Sprintf(`[{"kind":"weekly_scoped","percent":%d,"resets_at":%q,"scope":{"model":{"display_name":"Fable"}}}]`,
				int(used), timeValue(f.reset().Add(48*time.Hour)))
		}
		config := localWindowsFixture(t, at, fmt.Sprintf(`{"five_hour":{"utilization":41,"resets_at":%q},"limits":%s}`, timeValue(f.reset()), limits))
		out, err = writer.CommitClaudeLocal(f.ctx, cycle, state.Generation, config.localWindows(nil), ClaudeLocalPassive, ClaudeIdentityResult{}, ClaudeUsageSchedule{})
	}
	requireQuotaOutcome(t, out, err, WriteCommitted)
}

func TestSampleClaudePrunedResetReachesFinish(t *testing.T) {
	type step struct {
		at   time.Duration // after the start reading
		used float64       // negative prunes
	}
	for _, tc := range []struct {
		name   string
		before []step // before the start reading
		steps  []step
		finish time.Duration // finish reading; the probe runs at 20 minutes
		reset  bool
	}{
		{"reset, pruned, returned", nil, []step{{5 * time.Minute, 25}, {6 * time.Minute, -1}}, 20 * time.Minute, true},
		{"returned before finish", nil, []step{{5 * time.Minute, 25}, {6 * time.Minute, -1}, {7 * time.Minute, 30}}, 20 * time.Minute, true},
		{"pruned without a reset", nil, []step{{6 * time.Minute, -1}}, 20 * time.Minute, false},
		{"reset before the start", []step{{-20 * time.Minute, 70}, {-10 * time.Minute, 50}}, []step{{6 * time.Minute, -1}}, 20 * time.Minute, false},
		{"reset after the finish reading", nil, []step{{19 * time.Minute, 25}, {19*time.Minute + 30*time.Second, -1}}, 18 * time.Minute, false},
		{"reset within the finish millisecond", nil, []step{{18*time.Minute + 400*time.Microsecond, 25}, {19 * time.Minute, -1}}, 18 * time.Minute, true},
		{"later round after the finish reading", nil, []step{{5 * time.Minute, 25}, {6 * time.Minute, -1}, {7 * time.Minute, 30},
			{19 * time.Minute, 10}, {19*time.Minute + 30*time.Second, -1}}, 18 * time.Minute, true},
		{"only the second round resets", nil, []step{{5 * time.Minute, -1}, {7 * time.Minute, 62}, {8 * time.Minute, 20}, {9 * time.Minute, -1}}, 20 * time.Minute, true},
		{"older observations return after the prune", nil, []step{{5 * time.Minute, 25}, {6 * time.Minute, -1},
			{-10 * time.Minute, 50}, {-5 * time.Minute, 20}, {7 * time.Minute, -1}}, 20 * time.Minute, true},
		{"three rounds", nil, []step{{2 * time.Minute, 25}, {3 * time.Minute, -1}, {4 * time.Minute, 50}, {5 * time.Minute, 20}, {6 * time.Minute, -1},
			{7 * time.Minute, 50}, {8 * time.Minute, 20}, {9 * time.Minute, -1}}, 20 * time.Minute, true},
	} {
		for _, prose := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, text %t", tc.name, prose), func(t *testing.T) {
				f := newLocalSampleFixture(t)
				f.establishBaseline(t)
				f.refreshCache(t, 40)
				reading := f.now.Add(time.Second) // refreshCache fetches one second before the probe ends.
				apply := func(steps []step) {
					for _, s := range steps {
						if !prose && s.at%time.Millisecond != 0 {
							// A cache cannot report a sub-millisecond time; a capture can.
							f.commitModel(t, true, reading.Add(s.at), s.used)
							continue
						}
						f.commitModel(t, prose, reading.Add(s.at), s.used)
					}
				}
				apply(tc.before)
				f.run(t, SampleStart, ClientClaude, "selected", "")
				apply(tc.steps)
				f.now = reading.Add(20 * time.Minute)
				f.usage = func() { f.write(t, sampleCache(reading.Add(tc.finish), 44, f.reset())) }
				f.run(t, SampleFinish, ClientClaude, "selected", "")
				model := f.evaluate(t, reading.Add(time.Minute))[sampleModelKey]
				if model.Reason != ValuationPoolUnresolved || (model.ObservedDeltaPP == nil) != tc.reset {
					t.Fatalf("model = %+v, want reset %t", model, tc.reset)
				}
				if !tc.reset {
					assertObservedDelta(t, model, 4)
				}
			})
		}
	}
}

func TestSampleClaudePruneTouchesOnlyTheActiveStart(t *testing.T) {
	f := newLocalSampleFixture(t)
	f.establishBaseline(t)
	f.measure(t, func() { f.refreshCache(t, 40) }, func() { f.refreshCache(t, 44) })
	f.now = f.now.Add(time.Minute)
	f.run(t, SampleStart, ClientCodex, "selected", "")
	rows := func() [4]string {
		_, a, _ := f.row(t, ClientClaude, sampleActive)
		_, b, c := f.row(t, ClientClaude, sampleLatest)
		_, d, _ := f.row(t, ClientCodex, sampleActive)
		return [4]string{a, b, c, d}
	}
	resetAndPrune := func() {
		f.now = f.now.Add(time.Minute)
		f.commitModel(t, false, f.now, 25)
		f.now = f.now.Add(time.Minute)
		f.commitModel(t, false, f.now, -1)
		windows, err := f.sampler.Scheduler.Store.Windows(f.ctx, ClientClaude)
		if err != nil || slices.ContainsFunc(windows, func(w Window) bool { return w.WindowKey == sampleModelKey }) {
			t.Fatalf("model window was not pruned: %+v, %v", windows, err)
		}
	}
	before := rows()
	resetAndPrune()
	if rows() != before {
		t.Fatal("pruning without an active Claude sample changed a sample")
	}

	f.now = f.now.Add(time.Minute)
	f.refreshCache(t, 46)
	f.run(t, SampleStart, ClientClaude, "selected", "")
	before = rows()
	resetAndPrune()
	after := rows()
	if after[0] == before[0] || after[1] != before[1] || after[2] != before[2] || after[3] != before[3] {
		t.Fatal("pruning must change only the active Claude start")
	}
	var old, changed sampleEndpoint
	if json.Unmarshal([]byte(before[0]), &old) != nil || json.Unmarshal([]byte(after[0]), &changed) != nil {
		t.Fatal("invalid endpoint")
	}
	last := len(changed.Windows) - 1
	if changed.Windows[last].WindowKey != sampleModelKey || changed.Windows[last].ObservedResetAt == nil {
		t.Fatalf("retained reset = %+v", changed.Windows)
	}
	changed.Windows[last].ObservedResetAt = old.Windows[last].ObservedResetAt
	if !reflect.DeepEqual(old, changed) {
		t.Fatalf("pruning changed more than the reset: %+v, want %+v", changed, old)
	}

	// The retained reset belongs to the sample and goes with it.
	f.resetIdentityKey(t)
	f.now = f.now.Add(time.Minute)
	if result := f.applyIdentity(t); result.Invalidation != InvalidatedIdentityKeyReset || rows()[0] != "" || rows()[1] != "" {
		t.Fatalf("key reset = %+v, rows = %v", result, rows())
	}
	f.now = f.now.Add(time.Minute)
	f.refreshCache(t, 47)
	f.run(t, SampleStart, ClientClaude, "selected", "")
	for _, w := range f.endpoint(t, sampleActive, false).Windows {
		if w.ObservedResetAt != nil {
			t.Fatalf("new sample inherited a reset: %+v", w)
		}
	}
	// An unreadable sample must not stop the ordinary cache.
	f.exec(t, `UPDATE quota_session_samples SET start_json='{' WHERE client='claude'`)
	f.now = f.now.Add(time.Minute)
	f.commitModel(t, false, f.now, 25)
	f.commitModel(t, false, f.now.Add(time.Second), -1)
}

// The unguarded store entry point can run before any cycle is recorded.
func TestSampleClaudeLegacyPruneRetainsReset(t *testing.T) {
	f := newLocalSampleFixture(t)
	start := f.now
	quotaStore := f.sampler.Scheduler.Store
	f.exec(t, `INSERT INTO quota_session_samples(client,slot,generation,session_id,started_at,start_json) VALUES('claude','active','old','selected',?,?)`,
		timeValue(start), fmt.Sprintf(`{"version":1,"probe_started_at":%q,"probe_completed_at":%q,"source":"claude_prose","windows":[
			{"window_key":%q,"pool":"claude:fable","slot":"x","window_minutes":10080,"used_percent":60,"resets_at":%q}]}`,
			timeValue(start), timeValue(start), sampleModelKey, timeValue(f.reset())))
	for i, used := range []float64{60, 25} {
		if accepted, _, _, err := quotaStore.Record(f.ctx, Observation{Client: ClientClaude, Source: SourceClaudeProse, WindowKey: sampleModelKey,
			ObservedAt: start.Add(time.Duration(i+1) * time.Minute), UsedPercent: used}); err != nil || !accepted {
			t.Fatalf("record = %t, %v", accepted, err)
		}
	}
	if err := quotaStore.PruneWindows(f.ctx, ClientClaude, "", []string{ClaudeWindowFiveHour}); err != nil {
		t.Fatal(err)
	}
	if at := f.endpoint(t, sampleActive, false).Windows[0].ObservedResetAt; at == nil || !at.Equal(start.Add(2*time.Minute)) {
		t.Fatalf("retained reset = %v", at)
	}
}

// The captured 2.1.332 file has microseconds and an offset on the shared
// windows, none on the model window, and "percent" inside limits[].
func TestSampleClaudeRealFileShape(t *testing.T) {
	raw, err := os.ReadFile("testdata/claude-config-2.1.332.sample.json")
	if err != nil {
		t.Fatal(err)
	}
	f := newLocalSampleFixture(t)
	f.now = time.UnixMilli(1795708800000).UTC()
	session := f.now.Add(-time.Minute)
	f.exec(t, `UPDATE usage_sessions SET first_at=?,last_at=? WHERE client='claude'`, timeValue(session), timeValue(session))
	write := func(fetched time.Time, replacements ...string) func() {
		return func() {
			text := strings.NewReplacer(append([]string{"1795708800000", fmt.Sprint(fetched.UnixMilli())}, replacements...)...).Replace(string(raw))
			writeClaudeConfig(t, f.home, []byte(text))
		}
	}
	started := f.now
	f.usage = write(started.Add(time.Second))
	f.run(t, SampleStart, ClientClaude, "selected", "")
	f.now = started.Add(20 * time.Minute)
	f.usage = write(f.now.Add(time.Second), `"utilization": 13`, `"utilization": 17`, `"utilization": 24`, `"utilization": 26`,
		`"percent": 7`, `"percent": 9`, "17:00:00.439222", "16:59:59.870113", "17:00:00.439240", "16:59:59.870190")
	f.run(t, SampleFinish, ClientClaude, "selected", "")
	if got := f.endpoint(t, sampleLatest, false).Windows; len(got) != 3 || got[0].ResetsAt.Nanosecond() != 439222000 || got[2].ResetsAt.Nanosecond() != 0 {
		t.Fatalf("stored windows = %+v", got)
	}
	rows := f.evaluate(t, started.Add(10*time.Minute))
	for key, want := range map[string]struct {
		delta  float64
		amount string
	}{ClaudeWindowFiveHour: {4, "150.000000000"}, ClaudeWindowSevenDay: {2, "300.000000000"}} {
		row := rows[key]
		assertObservedDelta(t, row, want.delta)
		if row.Reason != "" || row.Estimate == nil || row.Estimate.Amount != want.amount {
			t.Fatalf("%s = %+v", key, row)
		}
	}
	model := rows[sampleModelKey]
	assertObservedDelta(t, model, 2)
	if model.Reason != ValuationPoolUnresolved || model.Pool != "claude:fable" {
		t.Fatalf("model = %+v", model)
	}
}

func TestSampleClaudeTextReadingHasNoAccountEvidence(t *testing.T) {
	f := newLocalSampleFixture(t)
	f.write(t, sampleCache(f.now.Add(-time.Minute), 30, f.reset()))
	f.applyIdentity(t) // The signed-in account matches, but text cannot show it.
	f.run(t, SampleStart, ClientClaude, "selected", "")
	if got := f.endpoint(t, sampleActive, false); got.Source != SourceClaudeProse || got.AccountDigest != "" || got.AccountKeyID != "" {
		t.Fatalf("endpoint = %+v", got)
	}
	windows, err := f.sampler.Scheduler.Store.Windows(f.ctx, ClientClaude)
	if err != nil || len(windows) != len(f.prose) {
		t.Fatalf("windows = %+v, %v", windows, err)
	}
	for _, w := range windows {
		if w.AccountEvidence != 0 {
			t.Fatalf("text window has evidence: %+v", w)
		}
	}
}

// cacheState captures all columns of the ordinary rows a sample can touch.
func (f *localSampleFixture) cacheState(t *testing.T) map[string][][]any {
	t.Helper()
	queries := map[string]string{
		"windows":  "SELECT * FROM quota_windows_v2 WHERE client='claude' ORDER BY window_key",
		"envelope": "SELECT * FROM quota_envelopes_v2 WHERE client='claude'",
		"alerts":   "SELECT * FROM quota_alert_notices_v2 WHERE client='claude' ORDER BY window_key, kind, threshold, instance_unix, context_generation",
	}
	state := make(map[string][][]any, len(queries))
	for name, query := range queries {
		rows, err := f.core.DB.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		columns, err := rows.Columns()
		if err != nil {
			rows.Close()
			t.Fatal(err)
		}
		for rows.Next() {
			row := make([]any, len(columns))
			dest := make([]any, len(columns))
			for i := range row {
				dest[i] = &row[i]
			}
			if err := rows.Scan(dest...); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			state[name] = append(state[name], row)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	return state
}

func (f *localSampleFixture) assertCacheState(t *testing.T, want map[string][][]any) {
	t.Helper()
	if len(want) == 0 {
		t.Fatal("ordinary cache comparison requires a seeded row")
	}
	if got := f.cacheState(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("ordinary cache changed: got %+v, want %+v", got, want)
	}
}

func (f *localSampleFixture) seedOrdinaryCache(t *testing.T, at time.Time, weekly float64) {
	t.Helper()
	writer := f.sampler.Scheduler.Store
	for i, used := range []float64{80, 20} {
		capturedAt := at.Add(time.Duration(i-2) * time.Second)
		out, err := writer.RecordStatusLineCapture(f.ctx, capturedAt, nil, []Observation{{
			WindowKey: ClaudeWindowFiveHour, UsedPercent: used, WindowMinutes: 300, ResetsAt: f.reset(),
		}}, nil)
		requireQuotaOutcome(t, out, err, WriteCommitted)
	}
	out, err := writer.RecordStatusLineCapture(f.ctx, at, nil, []Observation{
		{WindowKey: ClaudeWindowSevenDay, UsedPercent: weekly, WindowMinutes: 10080, ResetsAt: f.reset()},
		{WindowKey: "seven_day_model:old", UsedPercent: 55, WindowMinutes: 10080, ResetsAt: f.reset()},
	}, nil)
	requireQuotaOutcome(t, out, err, WriteCommitted)
	f.seedOrdinaryCacheMetadata(t, at)
}

func (f *localSampleFixture) seedAccountWriteGateCache(t *testing.T, at time.Time) {
	t.Helper()
	// Seed the finished StatusLine rows directly. This test exercises sampling
	// against an existing cache, so capture's write budget is unrelated to it.
	fiveHourAt := timeValue(at.Add(-time.Second))
	reset := timeValue(f.reset())
	observedAt := timeValue(at)
	f.exec(t, `INSERT OR REPLACE INTO quota_windows_v2 (
		client, window_key, source, observed_at, window_minutes, used_percent, resets_at,
		observed_reset_at, prior_used_percent, prior_observed_at
	) VALUES
		('claude', ?, 'claude_status_line', ?, 300, 20, ?, ?, 80, ?),
		('claude', ?, 'claude_status_line', ?, 10080, 72, ?, '', NULL, NULL),
		('claude', 'seven_day_model:old', 'claude_status_line', ?, 10080, 55, ?, '', NULL, NULL)`,
		ClaudeWindowFiveHour, fiveHourAt, reset, fiveHourAt, timeValue(at.Add(-2*time.Second)),
		ClaudeWindowSevenDay, observedAt, reset, observedAt, reset)
	f.seedOrdinaryCacheMetadata(t, at)
}

func (f *localSampleFixture) seedOrdinaryCacheMetadata(t *testing.T, at time.Time) {
	t.Helper()
	timeText := timeValue(at)
	backoff := timeValue(at.Add(time.Hour))
	f.exec(t, `INSERT INTO quota_envelopes_v2(client) VALUES('claude') ON CONFLICT(client) DO NOTHING`)
	f.exec(t, `UPDATE quota_envelopes_v2 SET applicable=1,source='claude_status_line',observed_at=?,
		failure='probe_failed',failure_detail='fixture',
		failure_at=?,failure_observed_at=?,backoff_until=?,usage_attempted_at=?,usage_unchanged_runs=1,
		usage_interval_seconds=1200,invalidated_at=?,invalidated_reason='context_changed' WHERE client='claude'`,
		timeText, timeText, timeText, backoff, timeText, timeText)
	var seeded bool
	err := f.core.DB.QueryRow(`SELECT applicable=1 AND source='claude_status_line' AND observed_at=?
		AND failure='probe_failed' AND failure_detail='fixture' AND failure_at=? AND failure_observed_at=?
		AND backoff_until=? AND usage_attempted_at=? AND usage_unchanged_runs=1 AND usage_interval_seconds=1200
		AND invalidated_at=? AND invalidated_reason='context_changed' FROM quota_envelopes_v2 WHERE client='claude'`,
		timeText, timeText, timeText, backoff, timeText, timeText).Scan(&seeded)
	if err != nil || !seeded {
		t.Fatalf("ordinary envelope fixture seeded=%t: %v", seeded, err)
	}
	f.exec(t, `INSERT INTO quota_alert_notices_v2(client,window_key,kind,instance_unix,notified_at)
		VALUES('claude','seven_day','reset',?,?)`, f.reset().Unix(), timeText)
}

func (f *localSampleFixture) writeSampleLogin(t *testing.T, cache localCache, login string) {
	t.Helper()
	switch login {
	case "unavailable":
		// Parsing succeeds, but there is no oauthAccount and the cache alone
		// cannot provide a structured endpoint.
		writeClaudeConfig(t, f.home, []byte(`{"cachedUsageUtilization":{}}`))
	case "missing file":
		if err := os.Remove(filepath.Join(f.home, ".claude.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	case "unparsable file":
		writeClaudeConfig(t, f.home, []byte(`{"oauthAccount":`))
	default:
		f.write(t, cache)
	}
}

// sampleLoginUnavailable reports the logins that leave no local source, either
// because the file cannot be read or because it names no account.
func sampleLoginUnavailable(login string) bool {
	return login == "unavailable" || login == "missing file" || login == "unparsable file"
}

// sampleAccountReading makes /usage leave a configurable login and five-hour
// reading. For text endpoints it changes the login without a usable cache.
func (f *localSampleFixture) sampleAccountReading(t *testing.T, account string, source Source, fetchedAt time.Time, used int) {
	t.Helper()
	f.prose = []Observation{{Client: ClientClaude, Source: SourceClaudeProse, WindowKey: ClaudeWindowFiveHour,
		Pool: "claude", Slot: ClaudeWindowFiveHour, UsedPercent: float64(used), WindowMinutes: 300, ResetsAt: f.reset()}}
	f.usage = func() {
		at := fetchedAt
		if at.IsZero() {
			at = f.now.Add(-time.Second)
		}
		cache := sampleCache(at, used, f.reset()).withLogin(account)
		cache.utilization = fmt.Sprintf(`{"five_hour":{"utilization":%d,"resets_at":%q},"limits":[]}`, used, timeValue(f.reset()))
		if source == SourceClaudeProse {
			cache.cacheAccount += "-previous"
		}
		f.writeSampleLogin(t, cache, account)
	}
}

// A fake /usage can change key availability between the two config reads.
// Preserve the fixture's key when switching back to a comparable reading.
func (f *localSampleFixture) setSampleLoginKeys(t *testing.T, before, after string) {
	t.Helper()
	hasKeyFault := func(login string) bool { return login == "missing key" || login == "unreadable key" }
	if !hasKeyFault(before) && !hasKeyFault(after) {
		return
	}
	path := filepath.Join(f.sampler.StateRoot, claudeIdentityKeyName)
	key, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	set := func(login string) {
		t.Helper()
		switch login {
		case "missing key":
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
		case "unreadable key":
			if err := os.WriteFile(path, []byte("invalid key"), 0600); err != nil {
				t.Fatal(err)
			}
		default:
			if err := os.WriteFile(path, key, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	set(before)
	usage := f.usage
	f.usage = func() {
		usage()
		set(after)
	}
}

func TestSampleClaudeAccountWriteGate(t *testing.T) {
	for _, tc := range []struct {
		name, before, after  string
		writeFile, writeText bool // with an existing subscription baseline for A
	}{
		{name: "matching baseline", before: "a", after: "a", writeFile: true, writeText: true},
		{name: "different baseline", before: "b", after: "b"},
		{name: "B to A", before: "b", after: "a", writeFile: true},
		{name: "A to B", before: "a", after: "b"},
		{name: "both unavailable", before: "unavailable", after: "unavailable", writeFile: true, writeText: true},
		{name: "before unavailable", before: "unavailable", after: "a", writeFile: true},
		{name: "after unavailable", before: "a", after: "unavailable"},
		{name: "both uncomparable", before: "missing email", after: "missing organization"},
		{name: "before missing file", before: "missing file", after: "a", writeFile: true},
		{name: "after missing file", before: "a", after: "missing file"},
		{name: "before unparsable file", before: "unparsable file", after: "a", writeFile: true},
		{name: "after unparsable file", before: "a", after: "unparsable file"},
		{name: "both files unreadable", before: "missing file", after: "unparsable file", writeFile: true, writeText: true},
		{name: "unavailable to uncomparable", before: "unavailable", after: "missing email"},
		{name: "uncomparable to unavailable", before: "missing organization", after: "unavailable"},
		{name: "before missing email", before: "missing email", after: "a", writeFile: true},
		{name: "after missing email", before: "a", after: "missing email"},
		{name: "before missing organization", before: "missing organization", after: "a", writeFile: true},
		{name: "after missing organization", before: "a", after: "missing organization"},
		{name: "after invalid email", before: "a", after: "invalid email"},
		{name: "after invalid organization", before: "a", after: "invalid organization"},
		{name: "before missing key", before: "missing key", after: "a", writeFile: true},
		{name: "after missing key", before: "a", after: "missing key"},
		{name: "both missing key", before: "missing key", after: "missing key"},
		{name: "before unreadable key", before: "unreadable key", after: "a", writeFile: true},
		{name: "after unreadable key", before: "a", after: "unreadable key"},
	} {
		for _, baseline := range []bool{false, true} {
			for _, action := range []SampleAction{SampleStart, SampleFinish} {
				for _, source := range []Source{SourceClaudeLocalCache, SourceClaudeProse} {
					name := fmt.Sprintf("%s/baseline_%t/%s/%s", tc.name, baseline, action, source)
					t.Run(name, func(t *testing.T) {
						f := newLocalSampleFixture(t)
						if baseline {
							f.establishBaseline(t)
						}
						slot := sampleActive
						if action == SampleFinish {
							// Use a text start so a file digest at finish
							// never removes the endpoints before inspection.
							f.run(t, SampleStart, ClientClaude, "selected", "")
							f.now = f.now.Add(10 * time.Minute)
							slot = sampleLatest
						}
						at := f.now.Add(-time.Minute)
						f.seedAccountWriteGateCache(t, at)
						before := f.cacheState(t)
						f.writeSampleLogin(t, sampleCache(at, 30, f.reset()).withLogin(tc.before), tc.before)
						f.sampleAccountReading(t, tc.after, source, time.Time{}, 48)
						f.setSampleLoginKeys(t, tc.before, tc.after)
						f.run(t, action, ClientClaude, "selected", "")

						wantSource := source
						write := tc.writeText
						if sampleLoginUnavailable(tc.after) {
							wantSource = SourceClaudeProse
						}
						if wantSource == SourceClaudeLocalCache {
							write = tc.writeFile
						}
						if !baseline && !sampleLoginUnavailable(tc.after) {
							write = false
						}
						endpoint := f.endpoint(t, slot, action == SampleFinish)
						knownFile := wantSource == SourceClaudeLocalCache && (tc.after == "a" || tc.after == "b")
						if endpoint.Source != wantSource || (endpoint.AccountDigest != "") != knownFile ||
							(endpoint.AccountKeyID != "") != knownFile || len(endpoint.Windows) != 1 || endpoint.Windows[0].UsedPercent != 48 {
							t.Fatalf("endpoint = %+v, want source %s", endpoint, wantSource)
						}
						if tc.after == "missing key" {
							path := filepath.Join(f.sampler.StateRoot, claudeIdentityKeyName)
							if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
								t.Fatalf("sampling recreated the identity key: %v", err)
							}
						}
						reset := endpoint.Windows[0].ObservedResetAt
						if !write {
							f.assertCacheState(t, before)
							if reset != nil {
								t.Fatalf("endpoint inherited an ordinary reset at %v", reset)
							}
							return
						}
						if reset == nil || !reset.Equal(at.Add(-time.Second)) {
							t.Fatalf("writable endpoint lost its reset: %v", reset)
						}
						windows, err := f.sampler.Scheduler.Store.Windows(f.ctx, ClientClaude)
						evidence := 0
						if knownFile {
							evidence = 1
						}
						if err != nil || len(windows) != 2 || windows[0].WindowKey != ClaudeWindowFiveHour ||
							windows[0].UsedPercent != 48 || windows[0].Source != wantSource || windows[0].AccountEvidence != evidence ||
							windows[1].WindowKey != ClaudeWindowSevenDay || windows[1].UsedPercent != 72 {
							t.Fatalf("ordinary windows = %+v, %v", windows, err)
						}
						after := f.cacheState(t)
						if !reflect.DeepEqual(after["alerts"], before["alerts"]) || reflect.DeepEqual(after["envelope"], before["envelope"]) {
							t.Fatalf("writable sample should update the envelope and keep the alerts: %+v", after)
						}
					})
				}
			}
		}
	}
}

// A stale structured endpoint can be valid for sampling while a newer
// ordinary envelope and StatusLine windows remain untouched.
func TestSampleClaudeOlderFileWithoutBaselineKeepsNewerOrdinaryCache(t *testing.T) {
	f := newLocalSampleFixture(t)
	f.measure(t, func() { f.refreshCache(t, 40) }, func() { f.refreshCache(t, 44) })
	f.now = f.now.Add(10 * time.Minute)
	f.seedOrdinaryCache(t, f.now.Add(time.Hour), 83)
	before := f.cacheState(t)

	f.sampleAccountReading(t, "b", SourceClaudeLocalCache, f.now.Add(time.Second), 5)
	f.run(t, SampleStart, ClientClaude, "selected", "")
	f.assertCacheState(t, before)
	start := f.endpoint(t, sampleActive, false)
	if start.Source != SourceClaudeLocalCache || start.Windows[0].UsedPercent != 5 || start.Windows[0].ObservedResetAt != nil {
		t.Fatalf("start endpoint = %+v", start)
	}

	f.now = f.now.Add(10 * time.Minute)
	f.sampleAccountReading(t, "b", SourceClaudeLocalCache, f.now.Add(-time.Minute), 9)
	f.run(t, SampleFinish, ClientClaude, "selected", "")
	f.assertCacheState(t, before)
	finish := f.endpoint(t, sampleLatest, true)
	if finish.AccountDigest != start.AccountDigest || finish.Windows[0].ObservedResetAt != nil {
		t.Fatalf("finish endpoint = %+v", finish)
	}
	between := start.ProbeCompletedAt.Add(time.Minute)
	row := f.evaluate(t, between)[ClaudeWindowFiveHour]
	assertObservedDelta(t, row, 4)
	if row.Estimate == nil || row.Estimate.Amount != "150.000000000" ||
		!slices.Contains(row.Assumptions, AssumeSessionUsesSampledAccount) {
		t.Fatalf("sample without ordinary writes = %+v", row)
	}
}

func TestSampleClaudeSwitchBackWithoutBaselineDoesNotMixCache(t *testing.T) {
	f := newLocalSampleFixture(t)
	f.seedOrdinaryCache(t, f.now.Add(-time.Minute), 83)
	before := f.cacheState(t)
	f.refreshCache(t, 40)
	f.run(t, SampleStart, ClientClaude, "selected", "")
	start := f.endpoint(t, sampleActive, false)
	f.assertCacheState(t, before)

	f.now = f.now.Add(10 * time.Minute)
	f.sampleAccountReading(t, "b", SourceClaudeProse, time.Time{}, 5)
	f.prose = []Observation{{Client: ClientClaude, Source: SourceClaudeProse, WindowKey: ClaudeWindowSevenDay,
		Pool: "claude", Slot: ClaudeWindowSevenDay, UsedPercent: 87, WindowMinutes: 10080, ResetsAt: f.reset()}}
	f.run(t, SampleFinish, ClientClaude, "selected", "")
	f.assertCacheState(t, before)
	finish := f.endpoint(t, sampleLatest, true)
	if finish.Source != SourceClaudeProse || finish.AccountDigest != "" || finish.AccountKeyID != "" ||
		finish.Windows[0].WindowKey != ClaudeWindowSevenDay || finish.Windows[0].UsedPercent != 87 {
		t.Fatalf("B's text endpoint = %+v", finish)
	}

	f.now = f.now.Add(10 * time.Minute)
	f.sampleAccountReading(t, "a", SourceClaudeLocalCache, time.Time{}, 48)
	f.run(t, SampleStart, ClientClaude, "selected", "")
	f.assertCacheState(t, before)
	again := f.endpoint(t, sampleActive, false)
	if again.AccountDigest == "" || again.AccountDigest != start.AccountDigest ||
		len(again.Windows) != 1 || again.Windows[0].UsedPercent != 48 {
		t.Fatalf("A's new endpoint = %+v", again)
	}
}

func TestSampleClaudeOtherAccountEndpointDoesNotOwnMatchingCache(t *testing.T) {
	for _, source := range []Source{SourceClaudeLocalCache, SourceClaudeProse} {
		t.Run(string(source), func(t *testing.T) {
			f := newLocalSampleFixture(t)
			f.establishBaseline(t)
			f.seedOrdinaryCache(t, f.now.Add(-time.Minute), 72)
			before := f.cacheState(t)
			f.sampleAccountReading(t, "b", SourceClaudeLocalCache, time.Time{}, 5)
			f.run(t, SampleStart, ClientClaude, "selected", "")
			f.assertCacheState(t, before)

			f.now = f.now.Add(10 * time.Minute)
			// A returns before the next probe, which reads A throughout.
			f.write(t, sampleCache(f.now.Add(-time.Minute), 30, f.reset()))
			f.sampleAccountReading(t, "a", source, time.Time{}, 48)
			code := SampleErrorCode("")
			if source == SourceClaudeLocalCache {
				code = SampleAccountChanged
			}
			f.run(t, SampleFinish, ClientClaude, "selected", code)
			windows, err := f.sampler.Scheduler.Store.Windows(f.ctx, ClientClaude)
			if err != nil || len(windows) != 2 || windows[0].UsedPercent != 48 ||
				windows[1].WindowKey != ClaudeWindowSevenDay || windows[1].UsedPercent != 72 ||
				windows[1].Source != SourceClaudeStatusLine || windows[1].AccountEvidence != 0 {
				t.Fatalf("matching account ordinary windows = %+v, %v", windows, err)
			}
			if got := f.cacheState(t)["alerts"]; !reflect.DeepEqual(got, before["alerts"]) {
				t.Fatalf("matching account alerts = %+v, want %+v", got, before["alerts"])
			}
		})
	}
}

func TestSampleClaudeNextOrdinaryRefreshWritesIdentifiedAccount(t *testing.T) {
	for _, tc := range []struct {
		baseline   bool
		source     Source
		missingKey bool
	}{
		{source: SourceClaudeLocalCache},
		{source: SourceClaudeProse},
		{baseline: true, source: SourceClaudeLocalCache},
		{baseline: true, source: SourceClaudeProse},
		{source: SourceClaudeLocalCache, missingKey: true},
		{baseline: true, source: SourceClaudeProse, missingKey: true},
	} {
		t.Run(fmt.Sprintf("existing baseline %t/%s/missing key %t", tc.baseline, tc.source, tc.missingKey), func(t *testing.T) {
			f := newLocalSampleFixture(t)
			var wantGeneration Generation
			if tc.baseline {
				f.establishBaseline(t)
				f.seedOrdinaryCache(t, f.now.Add(-time.Minute), 72)
				wantGeneration = 1
			} else {
				out, err := f.sampler.Scheduler.Store.RecordStatusLineCapture(f.ctx, f.now.Add(-time.Minute), nil, []Observation{{
					WindowKey: ClaudeWindowFiveHour, UsedPercent: 2, WindowMinutes: 300, ResetsAt: f.reset(),
				}}, nil)
				requireQuotaOutcome(t, out, err, WriteCommitted)
			}
			before := f.cacheState(t)
			f.sampleAccountReading(t, "b", tc.source, time.Time{}, 5)
			if tc.missingKey {
				f.resetIdentityKey(t)
			}
			f.run(t, SampleStart, ClientClaude, "selected", "")
			f.assertCacheState(t, before)
			if endpoint := f.endpoint(t, sampleActive, false); endpoint.Source != tc.source {
				t.Fatalf("start endpoint = %+v, want %s", endpoint, tc.source)
			}

			root, err := OpenRefreshCore(f.ctx, f.sampler.StateRoot)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			lock, err := store.AcquireQuotaRefreshLock(f.ctx, root.Root(), 0)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Release()
			scheduler := f.sampler.Scheduler
			scheduler.Store = root.Store()
			trigger, wantCalls := TriggerLocalOnly, f.calls
			if tc.source == SourceClaudeProse {
				// The sampled text left no usable file reading. The next
				// ordinary /usage produces a cache for the newly read login.
				trigger, wantCalls = TriggerManual, wantCalls+1
				f.sampleAccountReading(t, "b", SourceClaudeLocalCache, time.Time{}, 5)
			}
			ctx, cancel := context.WithTimeout(f.ctx, 2*time.Minute)
			defer cancel()
			cycle, guard, err := scheduler.RunRefresh(ctx, root, lock, trigger, map[Client]Reason{ClientClaude: ""})
			if err != nil || guard == nil || f.calls != wantCalls {
				t.Fatalf("ordinary refresh: guard=%v calls=%d, want %d: %v", guard, f.calls, wantCalls, err)
			}
			state, err := scheduler.Store.CommittedClaudeContext(f.ctx, cycle)
			if err != nil || state.Generation != wantGeneration || state.Invalidation != "" {
				t.Fatalf("refreshed identity context = %+v, %v", state, err)
			}
			windows, err := scheduler.Store.Windows(f.ctx, ClientClaude)
			if err != nil || len(windows) != 1 || windows[0].WindowKey != ClaudeWindowFiveHour ||
				windows[0].UsedPercent != 5 || windows[0].Source != SourceClaudeLocalCache || windows[0].AccountEvidence != 1 ||
				len(f.cacheState(t)["alerts"]) != 0 {
				t.Fatalf("refreshed cache = %+v, %v", windows, err)
			}
		})
	}
}
