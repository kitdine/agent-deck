package usage

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest/adaptertest"
	"github.com/kitdine/agent-deck/internal/store"
)

const combinedCatalogModel = "catalog-x"

func combinedRecord(id, provider string, at time.Time, input, output, reasoning, read, write int64) LogicalHistoryRecord {
	record := historyRecord(id, input, 1, id+"-first")
	record.Model, record.At, record.Provider = "model-x", at, provider
	record.Native = reconcileVector(input, output, reasoning, read, write)
	record.Tokens = map[string]int64{"input_tokens": input, "output_tokens": output + reasoning, "cache_read_tokens": read, "cache_write_tokens": write}
	if provider == "provider-a" {
		record.Facts = &RequestFacts{Pricing: &RequestPricingEvidence{ActualModel: combinedCatalogModel}}
	}
	return record
}

func combinedService(t *testing.T, f *pagesFixture) *Service {
	t.Helper()
	s := New(f.core, f.root)
	s.Now = func() time.Time { return adaptertest.Clock().Add(8 * time.Hour) }
	addIdentityPricingRates(t, s, combinedCatalogModel, "2026-10-01T00:00:00Z",
		map[string]string{"input": "2000", "output": "2000", "cache_read": "2000", "cache_write": "2000"})
	return s
}

func combinedBookProject(f *pagesFixture, r pagesRound, session, project, label string, updated time.Time) {
	f.t.Helper()
	p := f.page(r, session, 0, len(f.sessions[session]))
	if project != "" {
		p.Project = &LogicalHistoryProject{ID: project, Label: label, UpdatedAt: updated}
	}
	f.commit(r, p)
}

func combinedOptions(s *Service, client, provider string) StatsOptions {
	today := localDateStart(s.now(), time.UTC)
	return StatsOptions{Client: client, Provider: provider, From: today.AddDate(0, 0, -1), To: today.AddDate(0, 0, 1),
		GroupBy: "day", Metric: "tokens", Location: time.UTC}
}

func combinedScope(t *testing.T, report PresentationReport, client string) (PresentationScope, PricingScope) {
	t.Helper()
	for _, scope := range report.Scopes {
		if scope.Client == client {
			for _, pricing := range report.RequestPricing.Scopes {
				if pricing.Client == client {
					return scope, pricing
				}
			}
		}
	}
	t.Fatalf("missing %s presentation scope", client)
	return PresentationScope{}, PricingScope{}
}

func combinedAssertCost(t *testing.T, label string, got *PricingReport, display, status string) {
	t.Helper()
	if got == nil || got.Cost == nil || !reflect.DeepEqual(*got.Cost, got.APIEquivalent) {
		t.Fatalf("%s: missing API-equivalent display cost: %+v", label, got)
	}
	state, currency, value := got.DisplayAPI()
	if state != status || value != display || display != "" && currency != "USD" ||
		status != pricingComplete && got.APIEquivalent.Amount != nil {
		t.Fatalf("%s: cost=%+v, want %s %q", label, got.APIEquivalent, status, display)
	}
}

func TestOpenCodeCombinedUsageHistoricalPricingAndPartitions(t *testing.T) {
	ctx := t.Context()
	clock := adaptertest.Clock()
	current := combinedRecord("current", "provider-a", clock, 17, 19, 7, 13, 20)
	retained := combinedRecord("retained", "provider-a", clock.AddDate(0, 0, -1), 3, 11, 6, 7, 12)
	unpriced := combinedRecord("unpriced", "provider-b", clock.Add(time.Second), 27, 29, 9, 23, 27)
	undated := undatedRecord("compression", 700, 1, "undated")
	f := reconcileFixture(t, map[string][]LogicalHistoryRecord{"shared": {current, retained, undated}, "second": {unpriced}})
	s := combinedService(t, f)
	first := f.round("first", "")
	combinedBookProject(f, first, "shared", "one", "Same Project", clock)
	combinedBookProject(f, first, "second", "two", "Same Project", clock)
	f.finish(first)

	// A later complete sweep sees the same current message and a missing
	// message. Only the current view changes, including its project and date.
	f.sessions["shared"] = []LogicalHistoryRecord{current, undated}
	next := f.round("after-deletion", "first")
	combinedBookProject(f, next, "shared", "one", "Same Project", clock)
	combinedBookProject(f, next, "second", "two", "Same Project", clock)
	currentTokens := reconcileVector(17, 19, 7, 13, 20)
	currentProjection := reconcileRecord("current", "other-provider", "other-model", clock.AddDate(0, 0, -3), currentTokens)
	reconcileFinalize(f, next, "shared", reconcileVector(9000, 5, 1, 6, 9), &LogicalHistoryProject{ID: "current-only"}, currentProjection)
	f.finish(next)
	if rows := f.count("SELECT count(*) FROM opencode_record_state WHERE record_kind='undated_history'"); rows != 1 {
		t.Fatalf("fixture must publish one undated history row, got %d", rows)
	}

	execPricingSQL(t, f.core, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,exact) VALUES
	    (810,'codex','official','1','2026-11-19T00:00:00Z',1),(811,'claude','official','1','2026-11-19T00:00:00Z',1)`)
	for i, client := range []string{"codex", "codex", "claude", "claude", "antigravity"} {
		at := clock.Add(time.Duration(i+1) * time.Minute).Format(time.RFC3339Nano)
		seedReportEvent(t, f.core, "shared", storedEvent{Event: Event{Client: client, EventAt: at, Model: combinedCatalogModel,
			Tokens: map[string]int64{"input_tokens": 60},
			Facts:  &RequestFacts{Source: client, InputTokens: testCombinedCount(60), CachedReadTokens: testCombinedCount(0), OutputTokens: testCombinedCount(0)}}})
	}
	execPricingSQL(t, f.core, `UPDATE usage_events SET run_id=810 WHERE client='codex';
	  UPDATE usage_events SET run_id=811 WHERE client='claude'`)
	seedVerifiedCodexRoots(t, f.core, "shared")

	t.Run("summary and session rows", func(t *testing.T) {
		summary, err := s.Summary(ctx)
		if err != nil {
			t.Fatal(err)
		}
		combinedAssertCost(t, "All summary", summary.Pricing, "0.830000000", pricingPartial)
		if summary.Counts["events"] != 8 || summary.Counts["priced"] != 7 ||
			summary.Tokens["input_tokens"] != 347 || summary.Tokens["output_tokens"] != 81 ||
			summary.Tokens["cache_read_tokens"] != 43 || summary.Tokens["cache_write_tokens"] != 59 ||
			summary.ProviderCost != nil || summary.KnownProviderCost == nil || *summary.KnownProviderCost != "0.600000000" ||
			!slices.Equal(summary.Pricing.UnpricedModels, []string{"provider-b/model-x"}) {
			t.Fatalf("summary did not consume the dated ledger once: %+v", summary)
		}
		if summary.OpenCodeHistory == nil || summary.OpenCodeHistory.State != "complete" || summary.OpenCodeHistory.AsOf == nil {
			t.Fatalf("missing complete history coverage: %+v", summary.OpenCodeHistory)
		}
		if len(summary.Models) != 5 || len(summary.MappedModels) != 1 || summary.MappedModels[0].ProviderID != "provider-a" ||
			len(summary.UnpricedModels) != 1 || summary.UnpricedModels[0].ProviderID != "provider-b" ||
			!slices.Equal(summary.UnpricedModels[0].UnmappedReasons, []string{reasonModel}) {
			t.Fatalf("summary lost the model identity: %+v %+v %+v", summary.Models, summary.MappedModels, summary.UnpricedModels)
		}
		rows, err := s.ReadSessionRows(ctx, SessionRowsOptions{Client: openCodeUsageClient})
		if err != nil || len(rows.Sessions) != 2 || rows.Sessions[1].SessionID != "shared" {
			t.Fatalf("OpenCode session rows: %+v, %v", rows, err)
		}
		row, invocations, page, err := s.SessionUsagePage(ctx, openCodeUsageClient, "shared", 1, 1, false)
		if err != nil {
			t.Fatal(err)
		}
		combinedAssertCost(t, "shared session", row.Pricing, "0.230000000", pricingComplete)
		if row.Tokens["output_tokens"] != 43 || row.Tokens["cache_write_tokens"] != 32 || row.FirstAt != retained.At.Format(time.RFC3339Nano) ||
			row.LastAt != current.At.Format(time.RFC3339Nano) || row.ProviderCost != nil || row.QuotaValuation != nil ||
			page.Total != 2 || page.Shown != 1 || !page.HasMore || len(invocations) != 1 ||
			invocations[0].ProviderID != "provider-a" || invocations[0].Tokens["output_tokens"] != 17 {
			t.Fatalf("session summary or history page: %+v %+v %+v", row, invocations, page)
		}
		invocations, page, err = s.SessionInvocations(ctx, openCodeUsageClient, "shared", 2, 1, false)
		if err != nil || page.Total != 2 || len(invocations) != 1 || invocations[0].Sequence != 2 || invocations[0].EventAt != row.LastAt {
			t.Fatalf("invocation-only second page: %+v %+v %v", invocations, page, err)
		}
	})

	t.Run("periods filters and price rows", func(t *testing.T) {
		all, err := s.Stats(ctx, combinedOptions(s, "", ""))
		if err != nil {
			t.Fatal(err)
		}
		single, err := s.Stats(ctx, combinedOptions(s, openCodeUsageClient, ""))
		if err != nil {
			t.Fatal(err)
		}
		combinedAssertCost(t, "All stats", all.Totals.Pricing, "0.830000000", pricingPartial)
		combinedAssertCost(t, "OpenCode stats", single.Totals.Pricing, "0.230000000", pricingPartial)
		if all.Totals.Tokens != 530 || all.Totals.KnownProviderCost != "0.600000000" || all.Totals.ProviderCost != nil ||
			all.Totals.Sessions != 5 || all.Coverage.PricedEvents != 7 || all.Coverage.TotalEvents != 8 ||
			single.Totals.Tokens != 230 || single.Totals.OutputTokens != 81 || single.Totals.CacheWriteTokens != 59 ||
			single.Totals.ProviderCost != nil || single.Totals.KnownProviderCost != "0.000000000" || single.Totals.Sessions != 2 ||
			single.Coverage.PricedEvents != 2 || single.Coverage.TotalEvents != 3 {
			t.Fatalf("wrong counts or spend coverage: All=%+v OpenCode=%+v", all.Totals, single.Totals)
		}
		if len(single.Buckets) != 2 || single.Buckets[0].Tokens != 39 || single.Buckets[1].Tokens != 191 {
			t.Fatalf("old/new token buckets: %+v", single.Buckets)
		}
		if len(single.CacheSessions) != 2 || single.CacheSessions[0].DetailCommand != "" || single.CacheSessions[1].DetailCommand != "" {
			t.Fatalf("OpenCode cache sessions expose unsupported tool details: %+v", single.CacheSessions)
		}
		if len(single.Models) != 2 || len(single.Providers) != 2 || single.Models[0].ProviderID != "provider-a" ||
			single.Models[0].Tokens != 115 || single.Models[1].ProviderID != "provider-b" || single.Models[1].Tokens != 115 ||
			single.Models[0].Activity != nil || single.Models[1].Activity != nil ||
			len(single.MappedModels) != 1 || single.MappedModels[0].ProviderID != "provider-a" ||
			single.MappedModels[0].PricedCalls != 2 || single.MappedModels[0].ResolvedModel != combinedCatalogModel ||
			len(single.UnpricedModels) != 1 || single.UnpricedModels[0].ProviderID != "provider-b" ||
			single.UnpricedModels[0].UnmappedUnpricedCalls != 1 || !slices.Equal(single.UnpricedModels[0].UnmappedReasons, []string{reasonModel}) {
			t.Fatalf("stats model identity: models=%+v, mapped=%+v, unpriced=%+v", single.Models, single.MappedModels, single.UnpricedModels)
		}
		options := combinedOptions(s, openCodeUsageClient, "provider-b")
		options.Sessions = IncludeSessions(nil)
		onlyB, err := s.Stats(ctx, options)
		if err != nil || onlyB.Totals.Tokens != 115 || len(onlyB.MappedModels) != 0 || onlyB.Coverage.PricedEvents != 0 {
			t.Fatalf("native provider filter: %+v, %v", onlyB, err)
		}
		combinedAssertCost(t, "missing price", onlyB.Totals.Pricing, "", pricingUnavailable)
		for _, model := range all.Models {
			if model.Client != openCodeUsageClient && model.ProviderID != "" {
				t.Fatalf("existing client model acquired a provider key: %+v", model)
			}
		}
	})

	t.Run("presentation full cold and warm", func(t *testing.T) {
		full, err := s.Presentation(ctx, s.now(), time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		scoped, pricing := combinedScope(t, full, openCodeUsageClient)
		all, allPricing := combinedScope(t, full, "all")
		if len(scoped.Periods.Items) != 3 || scoped.Periods.Items[0].Totals.Tokens != 191 || scoped.Periods.Items[1].Totals.Tokens != 230 ||
			scoped.Periods.Items[2].Totals.Tokens != 230 || all.Periods.Items[1].Totals.Tokens != 530 ||
			scoped.OpenCodeHistory == nil || scoped.OpenCodeHistory.State != "complete" || !reflect.DeepEqual(scoped.OpenCodeHistory, all.OpenCodeHistory) {
			t.Fatalf("presentation periods or coverage: OpenCode=%+v All=%+v", scoped.Periods, all.Periods)
		}
		projects := scoped.Periods.Items[0].UsageProjects
		if projects == nil || projects.Count == nil || *projects.Count != 2 || !slices.Equal(projects.Labels, []string{"Same Project"}) {
			t.Fatalf("project keys must use identifiers, labels must be deduplicated: %+v", projects)
		}
		combinedAssertCost(t, "OpenCode 7d", pricing.Periods[1].Pricing, "0.230000000", pricingPartial)
		combinedAssertCost(t, "All 7d", allPricing.Periods[1].Pricing, "0.830000000", pricingPartial)
		if value := scoped.Periods.Items[1].Totals; value.ProviderCost != nil || value.KnownProviderCost != "0.000000000" {
			t.Fatalf("OpenCode actual spend: %+v", value)
		}
		if value := all.Periods.Items[1].Totals; value.ProviderCost != nil || value.KnownProviderCost != "0.600000000" {
			t.Fatalf("All actual spend: %+v", value)
		}
		for _, period := range []PricingPeriod{pricing.Periods[1], allPricing.Periods[1]} {
			var providers []string
			for _, row := range period.Providers {
				if row.Client == openCodeUsageClient {
					if row.ProviderID != row.Key || row.Provider != row.Key || row.Tokens != 115 {
						t.Fatalf("wrong native provider pricing row: %+v", row)
					}
					providers = append(providers, row.ProviderID)
				}
			}
			if !slices.Equal(providers, []string{"provider-a", "provider-b"}) {
				t.Fatalf("provider pricing lost native identity: %v", providers)
			}
			var native []PricingRow
			for _, row := range period.Models {
				if row.Client == openCodeUsageClient {
					native = append(native, row)
				}
			}
			if len(native) != 2 || native[0].ProviderID != "provider-a" || native[1].ProviderID != "provider-b" ||
				native[0].Model != "model-x" || native[1].Model != "model-x" || native[0].Tokens != 115 || native[1].Tokens != 115 ||
				len(native[0].Mappings) != 1 || native[0].Mappings[0].PricedCalls != 2 || len(native[1].Mappings) != 0 ||
				native[1].UnmappedUnpricedCalls != 1 || !slices.Equal(native[1].UnmappedReasons, []string{reasonModel}) {
				t.Fatalf("presentation lost CLI/desktop pricing identity: %+v", native)
			}
		}
		if !slices.Equal(scoped.Pricing.Items[1].UnpricedIdentifiers, []string{"provider-b/model-x"}) ||
			!slices.Equal(all.Pricing.Items[1].UnpricedIdentifiers, []string{"opencode/provider-b/model-x"}) {
			t.Fatalf("unpriced string identifiers: %+v %+v", scoped.Pricing.Items[1], all.Pricing.Items[1])
		}
		if scoped.Daily.Items[len(scoped.Daily.Items)-2].Value.Tokens != 39 || scoped.Daily.Items[len(scoped.Daily.Items)-1].Value.Tokens != 191 {
			t.Fatalf("presentation did not preserve the old and new date buckets")
		}
		today, err := s.TodayPresentation(ctx, s.now(), time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		todayScope, todayPricing := combinedScope(t, today, openCodeUsageClient)
		if !reflect.DeepEqual(todayScope.Periods.Items, scoped.Periods.Items[:1]) ||
			!reflect.DeepEqual(todayPricing.Periods, pricing.Periods[:1]) {
			t.Fatal("Today did not use the same measured ledger and prices")
		}
		for _, phase := range []string{"cold", "warm"} {
			before := s.eventsRangeReads.Load()
			got, err := s.ProjectedPresentation(ctx, s.now(), time.UTC)
			if err != nil || !reflect.DeepEqual(got, full) {
				t.Fatalf("%s partition projection differs from full oracle: %v", phase, err)
			}
			if reads := s.eventsRangeReads.Load() - before; phase == "cold" && reads != 5 || phase == "warm" && reads != 0 {
				t.Fatalf("%s partition projection read %d partitions", phase, reads)
			}
		}
	})
}

func TestOpenCodeCombinedUsageProviderAndSessionFilters(t *testing.T) {
	at := adaptertest.Clock()
	f := reconcileFixture(t, map[string][]LogicalHistoryRecord{
		"native":    {combinedRecord("native", "provider-b", at, 1, 2, 3, 4, 5)},
		"collision": {combinedRecord("collision", "official", at, 1, 2, 3, 4, 5)},
	})
	s := combinedService(t, f)
	round := f.round("filters", "")
	f.sweepMember(round, "native", 1)
	f.sweepMember(round, "collision", 1)
	f.finish(round)
	seedReportEvent(t, f.core, "selected", storedEvent{Event: Event{Client: "claude", EventAt: at.Format(time.RFC3339Nano),
		Model: combinedCatalogModel, Tokens: map[string]int64{"input_tokens": 60}}})
	f.exec(`INSERT INTO usage_runs(id,client,provider,multiplier,started_at,exact) VALUES(810,'claude','official','1','2026-11-19T00:00:00Z',1);
		UPDATE usage_events SET run_id=810 WHERE client='claude'`)
	for _, provider := range []string{"provider-b", "official"} {
		stats, err := s.Stats(t.Context(), combinedOptions(s, "", provider))
		if err != nil {
			t.Fatal(err)
		}
		want := int64(0)
		if provider == "official" {
			want = 60
		}
		if stats.Totals.Tokens != want || slices.ContainsFunc(stats.Models, func(row StatsDimension) bool { return row.Client == openCodeUsageClient }) {
			t.Fatalf("All runtime provider %q matched native OpenCode: tokens=%d models=%+v", provider, stats.Totals.Tokens, stats.Models)
		}
	}
	options := combinedOptions(s, "", "")
	options.Sessions = IncludeSessions([]SessionKey{{Client: "claude", SessionID: "selected"}})
	stats, err := s.Stats(t.Context(), options)
	if err != nil || stats.Totals.Tokens != 60 || stats.Totals.Events != 1 {
		t.Fatalf("All ignored the caller's exact session selection: totals=%+v err=%v", stats.Totals, err)
	}
	options.Sessions = IncludeSessions([]SessionKey{{Client: openCodeUsageClient, SessionID: "native"}})
	stats, err = s.Stats(t.Context(), options)
	if err != nil || stats.Totals.Tokens != 15 || stats.Totals.Sessions != 1 || len(stats.Models) != 1 || stats.Models[0].ProviderID != "provider-b" {
		t.Fatalf("All lost the explicitly selected OpenCode session: totals=%+v models=%+v err=%v", stats.Totals, stats.Models, err)
	}
}

func TestOpenCodeCombinedUsageEmptyCoverageInOneSnapshot(t *testing.T) {
	f := newPagesFixture(t)
	s := combinedService(t, f)
	f.finish(f.round("empty", ""))
	ctx := t.Context()
	wantCoverage := func(state string, rawState store.OpenCodeHistoryState) *OpenCodeHistoryCoverage {
		t.Helper()
		raw, err := store.ReadOpenCodeHistory(ctx, f.root, f.container)
		if err != nil || raw.History != rawState {
			t.Fatalf("T2 history = %+v, err=%v, want %v", raw, err, rawState)
		}
		expected := &OpenCodeHistoryCoverage{State: state}
		if raw.HistoryObservedAt != "" {
			expected.AsOf = &raw.HistoryObservedAt
		}
		summary, err := s.Summary(ctx)
		if err != nil || !reflect.DeepEqual(summary.OpenCodeHistory, expected) {
			t.Fatalf("combined history = %+v, err=%v, want %+v", summary.OpenCodeHistory, err, expected)
		}
		return expected
	}
	wantToday := func(coverage *OpenCodeHistoryCoverage, available bool) {
		t.Helper()
		report, err := s.TodayPresentation(ctx, s.now(), time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		scope, pricing := combinedScope(t, report, openCodeUsageClient)
		if !reflect.DeepEqual(scope.OpenCodeHistory, coverage) || scope.Periods.Available != available {
			t.Fatalf("empty scope available=%t history=%+v, want %t %+v", scope.Periods.Available, scope.OpenCodeHistory, available, coverage)
		}
		if available {
			if len(scope.Periods.Items) != 1 || len(pricing.Periods) != 1 ||
				scope.Periods.Items[0].Totals.Tokens != 0 || scope.Periods.Items[0].Totals.Events != 0 {
				t.Fatalf("complete empty scope should expose a measured zero: %+v", scope.Periods)
			}
			combinedAssertCost(t, "measured empty period", pricing.Periods[0].Pricing, "0.000000000", pricingComplete)
		} else if len(scope.Periods.Items) != 0 {
			t.Fatalf("incomplete empty scope exposed a measured period: %+v", scope.Periods)
		}
	}
	complete := wantCoverage("complete", store.OpenCodeHistoryComplete)
	wantToday(complete, true)
	f.core.DB.SetMaxOpenConns(1)
	deadline, cancel := context.WithTimeout(ctx, 3*time.Second)
	summary, err := s.Summary(deadline)
	cancel()
	f.core.DB.SetMaxOpenConns(0)
	if err != nil || !reflect.DeepEqual(summary.OpenCodeHistory, complete) {
		t.Fatalf("coverage read must fit inside the report's one connection: %+v %v", summary.OpenCodeHistory, err)
	}
	fail := func(kind store.ContainerFailureKind) {
		t.Helper()
		round := f.round("failure", "")
		err := f.core.InvalidateContainer(ctx, round.InventoryID, store.ContainerFailure{
			Container: f.container, Kind: kind, RegistrationVersion: round.Container.Capture.RegistrationVersion})
		if err != nil {
			t.Fatal(err)
		}
		f.partial(round)
	}

	// Publish loss after opening the pricing snapshot. Coverage in that
	// snapshot must still pair with its original view of the ledger.
	read, err := s.openPricingRead(ctx, s.now())
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	fail(store.ContainerMissing)
	old, err := read.openCodeHistoryCoverage(ctx, "")
	if err != nil || !reflect.DeepEqual(old, complete) {
		t.Fatalf("read crossed a concurrent publication: %+v, %v", old, err)
	}
	if err := read.tx.Commit(); err != nil {
		t.Fatal(err)
	}
	wantToday(wantCoverage("unavailable", store.OpenCodeHistoryUnproven), false)
	fail(store.ContainerUnreadable)
	wantToday(wantCoverage("unavailable", store.OpenCodeHistoryUnproven), false)

	yesterday := adaptertest.Clock().AddDate(0, 0, -1)
	f.sessions["first"] = []LogicalHistoryRecord{combinedRecord("a", "provider-a", yesterday, 1, 2, 3, 4, 5)}
	f.sessions["waiting"] = []LogicalHistoryRecord{combinedRecord("b", "provider-b", yesterday, 1, 2, 3, 4, 5)}
	recovering := f.round("recovery", "")
	f.sweepMember(recovering, "first", 1)
	wantToday(wantCoverage("partial", store.OpenCodeHistoryPartial), false)
	f.sweepMember(recovering, "waiting", 1)
	f.finish(recovering)
	wantToday(wantCoverage("complete", store.OpenCodeHistoryComplete), true)
	if err := f.core.MintDerivedSnapshotEpoch(ctx); err != nil {
		t.Fatal(err)
	}
	wantToday(wantCoverage("unavailable", store.OpenCodeHistoryUnproven), false)
}

func testCombinedCount(value int64) *int64 { return &value }

func TestOpenCodeCombinedUsageHistoryWatermarkAndCurrentLimit(t *testing.T) {
	clock := adaptertest.Clock()
	at := clock.AddDate(0, 0, -1)
	rec := combinedRecord("one", "provider-a", at, 5, 6, 7, 8, 9)
	f := reconcileFixture(t, map[string][]LogicalHistoryRecord{"one": {rec}})
	s := combinedService(t, f)
	first := f.round("first", "")
	combinedBookProject(f, first, "one", "original", "Original", clock)
	f.finish(first)

	// The same observation advances the revision watermark without booking
	// another fact. The following stale copy therefore cannot change price,
	// date, provider, or the project assigned by the later session watermark.
	same := rec
	same.Source.UpdatedAt = rec.Source.UpdatedAt.Add(time.Hour)
	second := f.round("advance-watermark", "first")
	f.sessions["one"] = []LogicalHistoryRecord{same}
	combinedBookProject(f, second, "one", "original", "Original", clock.Add(time.Hour))
	f.finish(second)
	stale := combinedRecord("one", "provider-b", clock, 12, 11, 10, 9, 8)
	stale.Source.Digest = "stale-copy"
	stale.Source.UpdatedAt = rec.Source.UpdatedAt.Add(time.Minute)
	f.sessions["one"] = []LogicalHistoryRecord{stale}
	old := f.round("stale-copy", "advance-watermark")
	combinedBookProject(f, old, "one", "stale", "Stale", clock.Add(time.Minute))
	f.finish(old)
	for i := range 3 {
		round := f.round("current-limited", "stale-copy")
		failure := LogicalCurrentFailure{Mark: round.marks["one"], Reason: CurrentViewTimeout, Head: "large",
			Records: 500_000, Exclusive: true, ResumeDigest: "resume-1", At: clock.Add(time.Duration(i) * time.Minute)}
		if _, err := f.usage.RecordCurrentUnavailable(t.Context(), round.current(), failure); err != nil {
			t.Fatal(err)
		}
		if i < 2 {
			f.partial(round)
		} else {
			combinedBookProject(f, round, "one", "stale", "Stale", clock.Add(time.Minute))
			f.finish(round)
		}
	}
	current := reconcileSession(t, reconcileRead(t, f, OpenCodeReconcileOptions{}), "one")
	if current.Status != LogicalCurrentUnavailable || current.Reason != CurrentViewLimit {
		t.Fatalf("fixture did not reach session_view_limit: %+v", current)
	}
	before, err := s.ProjectedPresentation(t.Context(), s.now(), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	scope, prices := combinedScope(t, before, openCodeUsageClient)
	if scope.OpenCodeHistory == nil || scope.OpenCodeHistory.State != "complete" || scope.OpenCodeHistory.AsOf == nil {
		t.Fatalf("current limit degraded complete history: %+v", scope.OpenCodeHistory)
	}
	if got := scope.Periods.Items[0].Totals.Tokens; got != 0 {
		t.Fatalf("stale copy migrated the old bucket to today: %d", got)
	}
	item := scope.Periods.Items[1]
	if item.Totals.Tokens != 35 || len(item.Models) != 1 || item.Models[0].ProviderID != "provider-a" ||
		item.UsageProjects == nil || item.UsageProjects.Count == nil || *item.UsageProjects.Count != 1 ||
		!slices.Equal(item.UsageProjects.Labels, []string{"Original"}) {
		t.Fatalf("stale source overwrote dated facts or history project: %+v", item)
	}
	combinedAssertCost(t, "history under current limit", prices.Periods[1].Pricing, "0.070000000", pricingComplete)

	// A strictly later correction moves the historic price, project and bucket
	// on the same key. Both affected day partitions must be invalidated.
	newer := stale
	newer.Source.Digest = "newer"
	newer.Source.UpdatedAt = same.Source.UpdatedAt.Add(time.Hour)
	f.sessions["one"] = []LogicalHistoryRecord{newer}
	next := f.round("newer", "current-limited")
	combinedBookProject(f, next, "one", "new", "/private/source-path", clock.Add(2*time.Hour))
	f.finish(next)
	projected, err := s.ProjectedPresentation(t.Context(), s.now(), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	full, err := s.Presentation(t.Context(), s.now(), time.UTC)
	if err != nil || !reflect.DeepEqual(projected, full) {
		t.Fatalf("corrected partitions differ from full history: %v", err)
	}
	newScope, newPrices := combinedScope(t, projected, openCodeUsageClient)
	corrected := newScope.Periods.Items[1]
	if corrected.Totals.Tokens != 50 || newScope.Periods.Items[0].Totals.Tokens != 50 ||
		newScope.Daily.Items[len(newScope.Daily.Items)-2].Value.Tokens != 0 ||
		len(corrected.Models) != 1 || corrected.Models[0].ProviderID != "provider-b" ||
		corrected.UsageProjects == nil || corrected.UsageProjects.Count == nil ||
		*corrected.UsageProjects.Count != 1 || len(corrected.UsageProjects.Labels) != 0 ||
		newScope.OpenCodeHistory == nil || newScope.OpenCodeHistory.AsOf == nil || *scope.OpenCodeHistory.AsOf == *newScope.OpenCodeHistory.AsOf {
		t.Fatalf("corrected history, project or coverage did not follow watermark: %+v", corrected)
	}
	combinedAssertCost(t, "new provider removes priced contribution", newPrices.Periods[1].Pricing, "", pricingUnavailable)
}

func TestOpenCodeCombinedUsageUndatedAndPartialHistory(t *testing.T) {
	clock := adaptertest.Clock()
	dated := combinedRecord("dated", "provider-a", clock, 1, 2, 3, 4, 5)
	undated := undatedRecord("undated", 7000, 1, "undated")
	f := reconcileFixture(t, map[string][]LogicalHistoryRecord{"first": {dated, undated}, "waiting": {historyRecord("waiting", 250, 1, "w")}})
	s := combinedService(t, f)
	initial, err := s.Presentation(t.Context(), s.now(), time.UTC)
	if err != nil || len(initial.Scopes) != 4 || initial.Scopes[0].OpenCodeHistory != nil {
		t.Fatalf("unregistered OpenCode changed existing scopes: %v %+v", err, initial.Scopes)
	}
	round := f.round("partial", "")
	combinedBookProject(f, round, "first", "one", "Example", clock)
	f.partial(round)
	if got := f.count(`SELECT count(*) FROM opencode_record_state WHERE record_kind='undated_history'`); got != 1 {
		t.Fatalf("fixture has %d undated records", got)
	}
	stats, err := s.Stats(t.Context(), combinedOptions(s, openCodeUsageClient, ""))
	if err != nil {
		t.Fatal(err)
	}
	if stats.OpenCodeHistory == nil || stats.OpenCodeHistory.State != "partial" || stats.OpenCodeHistory.AsOf != nil ||
		stats.Totals.Tokens != 15 || stats.Totals.Events != 1 || stats.Buckets[0].Events != 0 || stats.Buckets[1].Events != 1 ||
		len(stats.Models) != 1 || len(stats.MappedModels) != 1 || stats.MappedModels[0].Calls != 1 {
		t.Fatalf("partial historical scope included an undated, uncovered or current fact: %+v", stats)
	}
	combinedAssertCost(t, "partial published facts", stats.Totals.Pricing, "0.030000000", pricingComplete)
	summary, err := s.Summary(t.Context())
	if err != nil || !reflect.DeepEqual(summary.OpenCodeHistory, stats.OpenCodeHistory) || summary.Counts["events"] != 1 {
		t.Fatalf("All did not expose the same partial history: %+v %v", summary, err)
	}
	report, err := s.ProjectedPresentation(t.Context(), s.now(), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	scope, _ := combinedScope(t, report, openCodeUsageClient)
	all, _ := combinedScope(t, report, "all")
	projects := scope.Periods.Items[0].UsageProjects
	if projects.Count != nil || !slices.Equal(projects.Labels, []string{"Example"}) ||
		!reflect.DeepEqual(all.OpenCodeHistory, scope.OpenCodeHistory) || all.Periods.Items[0].Totals.Tokens != 15 {
		t.Fatalf("partial period lost proved data or supplied a complete count: %+v, history=%+v", projects, all.OpenCodeHistory)
	}
}

func TestOpenCodeCombinedUsageInvocationIdentityAndQualification(t *testing.T) {
	clock := adaptertest.Clock()
	f := reconcileFixture(t, map[string][]LogicalHistoryRecord{
		"known": {combinedRecord("known", "provider-a", clock, 1, 2, 3, 4, 5)},
		"a":     {combinedRecord("a", "provider-a/model", clock, 1, 2, 3, 4, 5)},
		"b":     {combinedRecord("b1", "provider-b", clock, 1, 2, 3, 4, 5), combinedRecord("b2", "provider-b", clock.Add(time.Nanosecond), 1, 2, 3, 4, 5)},
	})
	s := combinedService(t, f)
	round := f.round("first", "")
	for _, session := range []string{"a", "b", "known"} {
		f.sweepMember(round, session, len(f.sessions[session]))
	}
	f.finish(round)
	got, err := s.PriceInvocations(t.Context(), InvocationPricingFilter{Client: openCodeUsageClient})
	if err != nil || len(got.Invocations) != 4 {
		t.Fatalf("invocation read: %+v, %v", got, err)
	}
	for _, call := range got.Invocations {
		if call.ProviderID == "" || call.ObservedModel != "model-x" || call.Subscription.Channel != "unknown" ||
			call.Legacy.ProviderCost != nil || call.Legacy.KnownProviderCost != "0.000000000" {
			t.Fatalf("invocation misplaced native identity or assigned actual spend: %+v", call)
		}
		if call.ProviderID == "provider-a" {
			if call.ModelResolution == nil || call.PricedModel != combinedCatalogModel || call.APIEquivalent.Amount == nil ||
				*call.APIEquivalent.Amount != "0.030000000" || len(call.Components) != 4 {
				t.Fatalf("proved model identity or full component pricing missing: %+v", call)
			}
		} else if call.APIEquivalent.KnownAmount != nil || !slices.Equal(call.Reasons, []string{reasonModel}) {
			t.Fatalf("unresolved invocation appears priced: %+v", call)
		}
	}
	summary, err := s.Summary(t.Context())
	if err != nil || !slices.Equal(summary.Pricing.UnpricedModels, []string{"provider-a%2Fmodel/model-x", "provider-b/model-x"}) {
		t.Fatalf("unpriced model strings were not qualified and deduplicated: %+v, %v", summary.Pricing, err)
	}
	encoded, err := json.Marshal(summary.UnpricedModels)
	if err != nil || !strings.Contains(string(encoded), `"provider_id":"provider-b"`) {
		t.Fatalf("CLI unpriced model identities absent from JSON: %s, %v", encoded, err)
	}
	stats, err := s.Stats(t.Context(), combinedOptions(s, openCodeUsageClient, "provider-b"))
	if err != nil || len(stats.CacheSessions) != 1 || stats.CacheSessions[0].FirstAt != clock.Format(time.RFC3339Nano) ||
		stats.CacheSessions[0].LastAt != clock.Add(time.Nanosecond).Format(time.RFC3339Nano) {
		t.Fatalf("session span was not ordered across fractional seconds: %+v, %v", stats.CacheSessions, err)
	}
	for _, client := range []string{"codex", "claude", "antigravity", openCodeUsageClient} {
		if !KnownUsageClient(client) {
			t.Fatalf("combined usage rejected client %q", client)
		}
	}
	if KnownUsageClient("unknown") {
		t.Fatal("combined usage admitted an unknown client")
	}
}

func TestOpenCodeCombinedUsageCoverageAndProjectBounds(t *testing.T) {
	history := foldOpenCodeHistoryCoverage([]store.OpenCodeHistory{
		{History: store.OpenCodeHistoryComplete, HistoryObservedAt: "2026-11-21T12:00:00.001Z"},
		{History: store.OpenCodeHistoryPartial, HistoryObservedAt: "2026-11-21T12:00:00Z"},
	})
	if history.State != "partial" || history.AsOf == nil || *history.AsOf != "2026-11-21T12:00:00Z" {
		t.Fatalf("history watermark is not ordered by time: %+v", history)
	}
	complete := &OpenCodeHistoryCoverage{State: "complete"}
	var projects usageProjectFold
	projects.add(reportOpenCodeProject("opencode:db-session:a:x", "shared", "First"))
	projects.add(reportOpenCodeProject("opencode:db-session:a:y", "shared", "First"))
	projects.add(reportOpenCodeProject("opencode:db-session:b:x", "shared", "Second"))
	projects.add(reportOpenCodeProject("opencode:db-session:b:y", "other", "hidden\u202e"))
	projects.add(reportOpenCodeProject("opencode:db-session:b:z", "last", strings.Repeat("x", 129)))
	if got := projects.result(complete); got.Count == nil || *got.Count != 4 || !slices.Equal(got.Labels, []string{"First", "Second"}) {
		t.Fatalf("project identity or label security lost: %+v", got)
	}
	projects.add(nil)
	if got := projects.result(complete); got.Count != nil || !slices.Equal(got.Labels, []string{"First", "Second"}) {
		t.Fatalf("missing project relation was guessed: %+v", got)
	}
	projects = usageProjectFold{}
	for i := range 40 {
		label := time.Date(2026, 1, i+1, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
		projects.add(&openCodeProject{Lineage: "lineage", ID: label, Label: label})
	}
	if got := projects.result(complete); got.Count == nil || *got.Count != 40 || len(got.Labels) != 32 {
		t.Fatalf("bounded labels changed the deduped project count: %+v", got)
	}
}
