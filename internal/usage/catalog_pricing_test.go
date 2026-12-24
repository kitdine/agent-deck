package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
)

func validModelsDevFixture(t *testing.T, body string) string {
	t.Helper()
	var providers map[string]struct {
		Models map[string]json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal([]byte(body), &providers); err != nil {
		t.Fatal(err)
	}
	for vendor, minimum := range map[string]int{"openai": 90, "anthropic": 12} {
		provider := providers[vendor]
		if provider.Models == nil {
			provider.Models = map[string]json.RawMessage{}
		}
		for i := 0; len(provider.Models) < minimum; i++ {
			provider.Models[fmt.Sprintf("%s-fixture-%02d", vendor, i)] = json.RawMessage(`{"cost":{"input":1,"output":2}}`)
		}
		providers[vendor] = provider
	}
	return string(mustMarshal(t, providers))
}

func TestModelsDevBillingSampleAndAggregation(t *testing.T) {
	ctx := context.Background()
	service := New(openPricingTestStore(t, filepath.Join(t.TempDir(), "state")), "")
	service.Now = func() time.Time { return pricingTime("2026-11-30T20:00:00Z") }
	if err := service.ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	const model = "gpt-6.2-sol"
	for i := range 112 {
		at := pricingTime("2026-11-30T10:00:00Z").Add(time.Duration(i) * time.Second)
		event := storedEvent{Event: Event{Client: "codex", Model: model, EventAt: at.Format(time.RFC3339Nano),
			Tokens: map[string]int64{"input_tokens": 1000, "cached_input_tokens": 200, "cache_write_tokens": 100, "output_tokens": 50}}}
		seedReportEvent(t, service.Store, "sample", event)
	}
	// 112 × (700×2 + 200×0.1 + 100×2.5 + 50×10) / 1M.
	const total = "0.243040000"
	get := func() Summary {
		t.Helper()
		summary, err := service.Summary(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return summary
	}
	checkPriceAmount(t, get().Pricing.APIEquivalent, pricingComplete, total, total)

	for _, model := range []string{"codex-auto-review", "unpublished-fixture"} {
		seedReportEvent(t, service.Store, model, storedEvent{Event: Event{Client: "codex", Model: model,
			EventAt: "2026-11-30T11:00:00Z", Tokens: map[string]int64{"input_tokens": 1_000_000}}})
	}
	summary := get()
	checkPriceAmount(t, summary.Pricing.APIEquivalent, pricingPartial, "", total)
	if summary.Pricing.Reference != nil || !reflect.DeepEqual(summary.Pricing.UnpricedModels, []string{"unpublished-fixture"}) ||
		summary.Counts["priced"] != 113 || valueString(summary.KnownProviderCost) != "0.000000000" {
		t.Fatalf("summary cost coverage = %+v, %+v", summary, summary.Pricing)
	}
	stats, err := service.Stats(ctx, StatsOptions{From: pricingTime("2026-11-30T00:00:00Z"), To: pricingTime("2026-12-01T00:00:00Z"),
		Location: time.UTC, Metric: "cost", GroupBy: "day"})
	if err != nil || stats.APIPeak == nil || stats.APIPeak.Value != nil || stats.APIPeak.KnownValue != total {
		t.Fatalf("partial peak = %+v, %v", stats.APIPeak, err)
	}
	for _, row := range stats.Models {
		want := map[string]string{model: "100.00", "codex-auto-review": "0.00"}[row.Name]
		if valueString(row.APIShare) != want {
			t.Errorf("%s share = %v, want %q", row.Name, row.APIShare, want)
		}
	}
	projected, err := service.ProjectedPresentation(ctx, service.now(), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	period := projected.RequestPricing.Scopes[0].Periods[0]
	if period.Peak == nil || period.Peak.Key != "10" {
		t.Fatalf("presentation peak = %+v", period.Peak)
	}
	checkPriceAmount(t, *period.Pricing.Cost, pricingPartial, "", total)
	idx := slices.IndexFunc(period.Models, func(row PricingRow) bool { return row.Model == model })
	if idx < 0 || period.Models[idx].Client != "codex" || period.Models[idx].Calls != 112 ||
		valueString(period.Models[idx].Share) != "100.00" || len(period.Providers) != 1 ||
		period.Providers[0].Calls != 114 || len(period.Tiers) != 1 {
		t.Fatalf("pricing dimensions = models:%+v providers:%+v tiers:%+v", period.Models, period.Providers, period.Tiers)
	}
	checkPriceAmount(t, *period.Models[idx].Cost, pricingComplete, total, total)
	if valueString(projected.Summary.KnownProviderCost) != "0.000000000" {
		t.Fatalf("Widget compatibility summary = %+v", projected.Summary)
	}
	wire, err := json.Marshal(period.Pricing)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Cost     PricingAmount `json:"cost"`
		Legacy   PricingAmount `json:"api_equivalent"`
		Unpriced []string      `json:"unpriced_models"`
	}
	if err := json.Unmarshal(wire, &decoded); err != nil || !reflect.DeepEqual(decoded.Cost, decoded.Legacy) ||
		!slices.Equal(decoded.Unpriced, []string{"unpublished-fixture"}) {
		t.Fatalf("wire cost = %+v, %v", decoded, err)
	}
	checkPriceAmount(t, decoded.Cost, pricingPartial, "", total)
	if invalid, missing, _, err := service.PriceDiagnostics(ctx); err != nil || invalid != 0 || missing != 1 {
		t.Fatalf("price diagnostics provenance=%d missing=%d, %v", invalid, missing, err)
	}
}

func TestModelsDevBillingRates(t *testing.T) {
	ctx := context.Background()
	service := New(openPricingTestStore(t, filepath.Join(t.TempDir(), "state")), "")
	service.Now = func() time.Time { return pricingTime("2026-11-30T20:00:00Z") }
	if err := service.ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	read, err := service.openPricingRead(ctx, service.now())
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	for _, test := range []struct {
		name, client, model, at, tier, channel, activity, want, priced string
		input, read, write, short, long, output                        int64
	}{
		{name: "272k inclusive", client: "codex", model: "gpt-6.2-sol", input: 272_000, want: "0.544000000"},
		{name: "272k over", client: "codex", model: "gpt-6.2-sol", input: 272_001, want: "1.088004000"},
		{name: "100k inclusive", client: "claude", model: "claude-haiku-5-5", input: 99_999, read: 1, want: "0.009999910"},
		{name: "100k over includes cache", client: "claude", model: "claude-haiku-5-5", input: 100_000, read: 1, want: "0.050000050"},
		{name: "fast mode", client: "codex", model: "gpt-6.2-sol", tier: "priority", input: 1000, output: 100, want: "0.006000000"},
		{name: "luna via Claude", client: "claude", model: "gpt-6-luna", input: 1000, want: "0.000100000"},
		{name: "hydrogen via Claude", client: "claude", model: "gemini-4-hydrogen", input: 1000, want: "0.001500000"},
		{name: "flash alias via Claude", client: "claude", model: "gemini-3.8-flash-n", input: 1000, want: "0.000750000"},
		{name: "flash worker alias", client: "antigravity", model: "gemini-flash-worker-agy", input: 1000, want: "0.000750000", priced: "gemini-flash-latest"},
		{name: "pro orchestrator alias", client: "antigravity", model: "gemini-pro-orchestrator-g1-pro", input: 1000, want: "0.002000000", priced: "gemini-pro-latest"},
		{name: "mixed cache ttl", client: "claude", model: "claude-opus-5-5", input: 1000, read: 1000, write: 3000, long: 2000, output: 500, want: "0.035200000"},
		{name: "cache ttl defaults to 5m", client: "claude", model: "claude-opus-5-5", write: 1000, want: "0.005000000"},
		{name: "cache ttl remainder defaults to 5m", client: "claude", model: "claude-opus-5-5", write: 300, short: 100, want: "0.001500000"},
		{name: "historical GPT launch", client: "codex", model: "gpt-5.6-sol", input: 1000, at: "2026-07-20T12:00:00Z", want: "0.005000000"},
		{name: "historical Claude cache cutover", client: "claude", model: "claude-sonnet-5-5", read: 1000, at: "2026-10-02T12:00:00Z", want: "0.000200000"},
		{name: "old Opus context", client: "claude", model: "claude-opus-4-6", input: 201_000, at: "2026-02-25T12:00:00Z", want: "2.010000000"},
		{name: "current Opus context", client: "claude", model: "claude-opus-4-6", input: 201_000, want: "1.005000000"},
		{name: "subscribed context", client: "codex", model: "gpt-6.1-sol", input: 300_000, channel: "personal_subscription", want: "0.600000000"},
		{name: "ordinary context", client: "codex", model: "gpt-6.1-sol", input: 300_000, want: "1.200000000"},
		{name: "subscription ultrafast", client: "codex", model: "gpt-6.2-sol", input: 1000, tier: "ultrafast", channel: "personal_subscription", want: "0.012000000"},
		{name: "explicit guardian", client: "codex", model: "different-review-model", activity: "guardian_approval", input: 1000, want: "0.000000000"},
	} {
		t.Run(test.name, func(t *testing.T) {
			at := test.at
			if at == "" {
				at = "2026-11-30T10:00:00Z"
			}
			tokens := map[string]int64{"input_tokens": test.input, "output_tokens": test.output}
			if test.client == "codex" {
				tokens["cached_input_tokens"], tokens["cache_write_tokens"] = test.read, test.write
			} else {
				tokens["cache_read_tokens"], tokens["cache_creation_tokens"] = test.read, test.write
				tokens["cache_write_5m_tokens"], tokens["cache_write_1h_tokens"] = test.short, test.long
			}
			event := storedEvent{Event: Event{Client: test.client, Model: test.model, EventAt: at, Tokens: tokens,
				Facts: &RequestFacts{InputTokens: &test.input, ExecutedTier: test.tier, Pricing: &RequestPricingEvidence{Channel: test.channel, Activity: test.activity}}}}
			if test.client == "antigravity" {
				event = antigravityPricingEvent(test.model, pricingTime(at), test.input, test.read, test.output, "")
			}
			for _, region := range []string{"", "us"} {
				event.Facts.Pricing.Region = region
				event.Facts.Pricing.APIEndpoint = "other"
				priced := read.evaluate(event, pricingTime(at), eventAttribution{})
				checkPriceAmount(t, priced.APIEquivalent, pricingComplete, test.want, test.want)
				if test.priced != "" && priced.PricedModel != test.priced {
					t.Fatalf("priced as %q, want %q", priced.PricedModel, test.priced)
				}
				if test.client == "claude" && test.write > test.short+test.long && len(priced.Legacy.Warnings) != 0 {
					t.Fatalf("defaulted cache TTL added warnings: %v", priced.Legacy.Warnings)
				}
			}
		})
	}
}

func TestAnthropicOneHourWriteDoublesOnlyInputRates(t *testing.T) {
	ctx := context.Background()
	service := New(openPricingTestStore(t, filepath.Join(t.TempDir(), "state")), "")
	at := pricingTime("2026-11-30T20:00:00Z")
	service.Now = func() time.Time { return at }
	if err := service.ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	// Fast Opus 5.5 publishes an input rate of 8 against a standard 4.
	dated := fixturePriceRule("dated-one-hour-write", "4")
	dated.Selector.Provider, dated.Selector.Models = "anthropic", []string{"claude-opus-5-5"}
	dated.Selector.Endpoints = []string{"v1/messages"}
	dated.Validity.To = &PriceRuleBoundary{Value: "2026-10-31T00:00:00Z", Precision: "instant"}
	dated.Sources[0].URL = "https://www.anthropic.com/news/fixture"
	dated.Rates = map[string]string{"cache_write_1h": "10"}
	level := dated
	level.ID, level.Rates = "dated-write-at-input-rate", map[string]string{"cache_write_1h": "4"}
	level.Validity.From = PriceRuleBoundary{Value: "2026-11-01T00:00:00Z", Precision: "instant"}
	level.Validity.To = &PriceRuleBoundary{Value: "2026-11-10T00:00:00Z", Precision: "instant"}
	free := level
	free.ID, free.Rates = "dated-free-write", map[string]string{"cache_write_1h": "0"}
	free.Validity.From = PriceRuleBoundary{Value: "2026-11-11T00:00:00Z", Precision: "instant"}
	free.Validity.To = &PriceRuleBoundary{Value: "2026-11-12T00:00:00Z", Precision: "instant"}
	set, err := DecodePriceRules(marshalPriceRules(t, dated, level, free))
	if err != nil {
		t.Fatal(err)
	}
	raw := mustMarshal(t, struct {
		catalog
		Rules PriceRuleSet `json:"pricing_rules"`
	}{catalog{Version: "dated-fixture", SchemaVersion: 1, Currency: "USD", Models: map[string]modelPrice{"unrelated": {
		Provider: "anthropic", EffectiveFrom: "2026-10-01T00:00:00Z", Prices: map[string]string{"input": "1"},
	}}}, set})
	if err := service.ImportOfficialCatalog(ctx, raw, "https://www.anthropic.com/pricing"); err != nil {
		t.Fatal(err)
	}
	read, err := service.openPricingRead(ctx, at)
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	for _, test := range []struct {
		name, model, tier, at, status, known, rule string
		input                                      int64
	}{
		{"dated standard rate", "claude-opus-4-6", "standard", "2026-02-25T12:00:00Z", pricingComplete, "2.030000000", "claude-opus-4-6.api.standard.long.beta", 201_000},
		{"dated rate without a fast price", "claude-opus-4-6", "fast", "2026-02-25T12:00:00Z", pricingPartial, "2.030000000", "claude-opus-4-6.api.standard.long.beta", 201_000},
		{"input rate without a fast price", "claude-opus-4-6", "fast", "2026-11-30T12:00:00Z", pricingPartial, "1.015000000", "anthropic.cache-write-1h", 201_000},
		{"dated rate scaled to fast", "claude-opus-5-5", "fast", "2026-10-15T00:00:00Z", pricingComplete, "0.020000000", "dated-one-hour-write", 0},
		{"dated rate equal to the input rate", "claude-opus-5-5", "fast", "2026-11-05T00:00:00Z", pricingComplete, "0.008000000", "dated-write-at-input-rate", 0},
		{"dated rate", "claude-opus-5-5", "standard", "2026-10-15T00:00:00Z", pricingComplete, "0.010000000", "dated-one-hour-write", 0},
		{"fast input rate", "claude-opus-5-5", "fast", "2026-11-15T00:00:00Z", pricingComplete, "0.016000000", "anthropic.cache-write-1h", 0},
		{"input rate", "claude-opus-5-5", "standard", "2026-11-15T00:00:00Z", pricingComplete, "0.008000000", "anthropic.cache-write-1h", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			event := claudePricingEvent(test.model, test.at, test.input, 0, 1000, 0, 1000, 0)
			event.Facts.ExecutedTier = test.tier
			got := read.evaluate(event, pricingTime(test.at), eventAttribution{})
			if got.APIEquivalent.Status != test.status || valueString(got.APIEquivalent.KnownAmount) != test.known {
				t.Fatalf("amount = %+v, want %s %s", got.APIEquivalent, test.status, test.known)
			}
			write := got.Components[len(got.Components)-1]
			if write.Kind != "cache_write_1h" || write.RuleID != test.rule {
				t.Fatalf("one-hour write component = %+v", write)
			}
			if dated := test.rule != "anthropic.cache-write-1h"; dated != (write.EffectiveFrom != nil) || dated != (write.EffectiveUntil != nil) ||
				dated == (write.SourceURL == anthropicPricingURL) {
				t.Fatalf("one-hour write source = %+v", write)
			}
		})
	}
	// Without a Standard input rate there is no ratio to scale the dated rate by.
	for _, prices := range []map[string]string{{"mode.fast.input": "8"}, {"input": "0", "mode.fast.input": "8"}} {
		model := newBillingModel("claude-opus-5-5", "anthropic", "fixture", prices)
		model.basis = read.resolver.billing.primary["claude-opus-5-5"].basis
		read.resolver.billing.primary["claude-opus-5-5"] = model
		for _, at := range []string{"2026-10-15T00:00:00Z", "2026-11-11T12:00:00Z"} {
			event := claudePricingEvent("claude-opus-5-5", at, 0, 0, 1000, 0, 1000, 0)
			event.Facts.ExecutedTier = "fast"
			got := read.evaluate(event, pricingTime(at), eventAttribution{})
			checkPriceAmount(t, got.APIEquivalent, pricingComplete, "0.016000000", "0.016000000")
			if got.Components[0].RuleID != "anthropic.cache-write-1h" || valueString(got.Components[0].Rate) != "16" {
				t.Fatalf("write without a Standard input rate = %+v", got.Components)
			}
		}
	}
}

func TestOneHourWriteFollowsAnInputOverride(t *testing.T) {
	ctx := context.Background()
	service := New(openPricingTestStore(t, filepath.Join(t.TempDir(), "state")), "")
	at := pricingTime("2026-11-30T20:00:00Z")
	service.Now = func() time.Time { return at }
	if err := service.ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	const source = "https://www.anthropic.com/pricing"
	raw := mustMarshal(t, catalog{Version: "input-only", SchemaVersion: 1, Currency: "USD", Models: map[string]modelPrice{
		"claude-contract": {Provider: "anthropic", EffectiveFrom: "2026-02-01T00:00:00Z", Prices: map[string]string{"input": "7"},
			Aliases: []string{"claude-opus-5-5", "claude-opus-4-6", "claude-gateway"}},
		"claude-explicit": {Provider: "anthropic", EffectiveFrom: "2026-02-01T00:00:00Z", Prices: map[string]string{"input": "7", "cache_write_1h": "20"}},
	}})
	if err := service.ImportOfficialCatalog(ctx, raw, source); err != nil {
		t.Fatal(err)
	}
	read, err := service.openPricingRead(ctx, at)
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	for _, test := range []struct{ model, tier, at, amount, rate, rule string }{
		{"claude-opus-5-5", "standard", "2026-11-30T12:00:00Z", "0.021000000", "14", "input-only"},
		{"claude-opus-5-5", "fast", "2026-11-30T12:00:00Z", "0.021000000", "14", "input-only"},
		{"claude-opus-5-5", "standard", "2026-01-31T23:59:59Z", "0.012000000", "8", "anthropic.cache-write-1h"},
		{"claude-gateway", "standard", "2026-11-30T12:00:00Z", "0.021000000", "14", "input-only"},
		{"claude-explicit", "standard", "2026-11-30T12:00:00Z", "0.027000000", "20", "input-only"},
		{"claude-opus-4-6", "standard", "2026-02-25T12:00:00Z", "1.427000000", "20", "claude-opus-4-6.api.standard.long.beta"},
	} {
		input := int64(1000)
		if test.model == "claude-opus-4-6" {
			input = 201_000
		}
		event := claudePricingEvent(test.model, test.at, input, 0, 1000, 0, 1000, 0)
		event.Facts.ExecutedTier = test.tier
		when := pricingTime(test.at)
		got := read.evaluate(event, when, eventAttribution{})
		write := got.Components[len(got.Components)-1]
		if got.APIEquivalent.Status != pricingComplete || valueString(got.APIEquivalent.Amount) != test.amount ||
			valueString(write.Rate) != test.rate || write.RuleID != test.rule || test.rule == "input-only" && write.SourceURL != source {
			t.Errorf("%s %s at %s = %+v with %+v (rate %s)", test.model, test.tier, test.at, got.APIEquivalent, write, valueString(write.Rate))
		}
		aggregate := read.rules.evaluateCatalog(read.resolver.billing, event, when, eventAttribution{}, catalogAggregate)
		covered := read.rules.evaluateCatalog(read.resolver.billing, event, when, eventAttribution{}, catalogCoverage)
		if valueString(aggregate.APIEquivalent.Amount) != test.amount || covered.APIEquivalent.Status != pricingComplete {
			t.Errorf("%s %s at %s aggregate = %+v, coverage = %+v", test.model, test.tier, test.at, aggregate.APIEquivalent, covered.APIEquivalent)
		}
	}
	// The dated rate cannot be scaled to Fast without a Standard input rate.
	for _, prices := range []map[string]string{{"mode.fast.input": "8"}, {"input": "0", "mode.fast.input": "8"},
		{"input": "5", "mode.fast.input": "8", "tier.fast.200000.input": "9"}} {
		model := newBillingModel("claude-opus-4-6", "anthropic", "fixture", prices)
		model.basis = read.resolver.billing.primary["claude-opus-4-6"].basis
		read.resolver.billing.primary["claude-opus-4-6"] = model
		event := claudePricingEvent("claude-opus-4-6", "2026-02-25T12:00:00Z", 201_000, 0, 1000, 0, 1000, 0)
		event.Facts.ExecutedTier = "fast"
		for _, evaluation := range []catalogEvaluation{catalogDetails, catalogAggregate} {
			got := read.rules.evaluateCatalog(read.resolver.billing, event, pricingTime("2026-02-25T12:00:00Z"), eventAttribution{}, evaluation)
			checkPriceAmount(t, got.APIEquivalent, pricingComplete, "1.421000000", "1.421000000")
			if write := got.Components[len(got.Components)-1]; write.RuleID != "input-only" || write.SourceURL != source {
				t.Fatalf("write from an overridden input rate = %+v", write)
			}
		}
	}
}

func TestPriceListPrefersCanonicalComponents(t *testing.T) {
	ctx := context.Background()
	service := New(openPricingTestStore(t, filepath.Join(t.TempDir(), "state")), "")
	at := pricingTime("2026-11-30T20:00:00Z")
	service.Now = func() time.Time { return at }
	raw := mustMarshal(t, catalog{Version: "synonyms", SchemaVersion: 1, Currency: "USD", Models: map[string]modelPrice{
		"synonym-model": {Provider: "openai", EffectiveFrom: "2026-11-01T00:00:00Z", Aliases: []string{"synonym-gateway"},
			Prices: map[string]string{"input": "7", "cache_read": "1", "cached_input": "9", "cache_write": "2", "cache_write_5m": "8"}},
		"synonym-only": {Provider: "openai", EffectiveFrom: "2026-11-01T00:00:00Z", Prices: map[string]string{"cached_input": "9", "cache_write_5m": "8"}},
	}})
	if err := service.ImportOfficialCatalog(ctx, raw, "https://developers.openai.com/api/docs/pricing"); err != nil {
		t.Fatal(err)
	}
	for range 16 {
		for model, want := range map[string][2]string{"synonym-model": {"1", "2"}, "synonym-gateway": {"1", "2"}, "synonym-only": {"9", "8"}} {
			prices, err := service.PriceListAt(ctx, "openai", model, at)
			if err != nil || len(prices) != 1 || prices[0].Prices["cache_read"] != want[0] || prices[0].Prices["cache_write"] != want[1] {
				t.Fatalf("%s = %+v, %v, want %v", model, prices, err, want)
			}
		}
	}
}

func TestOfficialOverrideAliasesStayWithTheirVendor(t *testing.T) {
	ctx := context.Background()
	service := New(openPricingTestStore(t, filepath.Join(t.TempDir(), "state")), "")
	at := pricingTime("2026-11-30T20:00:00Z")
	service.Now = func() time.Time { return at }
	if err := service.ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	override := func(version, model, vendor, source string, effective time.Time, rate string, aliases ...string) {
		t.Helper()
		raw := mustMarshal(t, catalog{Version: version, SchemaVersion: 1, Currency: "USD", Models: map[string]modelPrice{
			model: {Provider: vendor, EffectiveFrom: effective.Format(time.RFC3339), Prices: map[string]string{"input": rate}, Aliases: aliases},
		}})
		if err := service.ImportOfficialCatalog(ctx, raw, source); err != nil {
			t.Fatal(err)
		}
	}
	const openai, anthropic = "https://developers.openai.com/api/docs/pricing", "https://www.anthropic.com/pricing"
	override("foreign", "claude-contract", "anthropic", anthropic, at.Add(-time.Hour), "99", "anthropic/gpt-6.2-sol", "shared-alias", "gpt-6.2-sol-2026-11-17", "gpt-6.2-astra-2026-11-17")
	override("later", "gpt-contract", "openai", openai, at, "7", "shared-alias", "gpt-contract-gateway", "gpt-6.2-astra", "openai/gpt-6.2-sol", "gpt-6.2-sol-2026-11-18",
		"openai/first-spelling", "first-spelling", "second-spelling", "openai/second-spelling", "openai/openai/nested", "stacked[1m][200k]",
		"openai/gateway-only[1m]", "claude-contract.1", "claude-contract-1", "", "openai/", "[1m]", "gpt-6.2-sol-2026-11-19", "gpt-6.2-sol-2026-11-20")
	override("preferred-foreign", "claude-preferred", "anthropic", anthropic, at, "98", "gpt-6.2-sol-2026-11-19")
	override("future-exact", "gpt-6.2-sol-2026-11-20", "openai", openai, at.Add(time.Hour), "3")
	override("unnamed", "openai/", "openai", openai, at, "6")
	raw := mustMarshal(t, catalog{Version: "unnamed-foreign", SchemaVersion: 1, Currency: "USD", Models: map[string]modelPrice{
		"anthropic/": {Provider: "anthropic", EffectiveFrom: at.Format(time.RFC3339), Prices: map[string]string{"output": "99"}, Aliases: []string{"gpt-contract-gateway", "only-unnamed"}},
	}})
	if err := service.ImportOfficialCatalog(ctx, raw, anthropic); err != nil {
		t.Fatal(err)
	}
	override("other-vendor", "gemini-3.8-flash", "openai", openai, at, "5")
	read, err := service.openPricingRead(ctx, at)
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	for _, test := range []struct {
		model, amount, priced string
		at                    time.Time
	}{
		{"gpt-6.2-sol", "0.002000000", "gpt-6.2-sol", at.Add(-time.Second)},
		{"gpt-6.2-sol", "0.007000000", "gpt-6.2-sol", at},
		{"gpt-6.2-sol-2026-11-17", "0.002000000", "gpt-6.2-sol", at.Add(-time.Second)},
		{"gemini-3.8-flash-n", "0.005000000", "gemini-3.8-flash", at},
		{"gpt-6.2-sol-2026-11-18", "0.007000000", "gpt-6.2-sol", at},
		{"gpt-6.2-astra", "0.008000000", "gpt-6.2-astra", at.Add(-time.Second)},
		{"gpt-6.2-astra", "0.007000000", "gpt-6.2-astra", at},
		{"", "", "", at},
		{"openai/", "", "", at},
		{"[1m]", "", "", at},
		{"-2026-11-17", "", "", at},
		{"unrelated-model", "", "", at},
		{"only-unnamed", "", "", at},
		{"shared-alias", "0.099000000", "claude-contract", at.Add(-time.Second)},
	} {
		event := codexPricingEvent(test.model, test.at.Format(time.RFC3339), 1000, 0, 0, 0)
		got := read.evaluate(event, test.at, eventAttribution{})
		if valueString(got.APIEquivalent.Amount) != test.amount || got.PricedModel != test.priced {
			t.Errorf("%s at %s = %+v (%s), want %s (%s)", test.model, test.at, got.APIEquivalent, got.PricedModel, test.amount, test.priced)
		}
		covered := read.rules.evaluateCatalog(read.resolver.billing, event, test.at, eventAttribution{}, catalogCoverage)
		if (covered.APIEquivalent.Status == pricingComplete) != (test.amount != "") {
			t.Errorf("%s at %s coverage = %+v", test.model, test.at, covered.APIEquivalent)
		}
	}
	partial := read.evaluate(codexPricingEvent("gpt-contract-gateway", at.Format(time.RFC3339), 1000, 0, 0, 1000), at, eventAttribution{})
	checkPriceAmount(t, partial.APIEquivalent, pricingPartial, "", "0.007000000")
	if err := read.tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for _, when := range []time.Time{at.Add(-time.Second), at} {
		active := !when.Before(at)
		prices, err := service.PriceListAt(ctx, "openai", "", when)
		if err != nil {
			t.Fatal(err)
		}
		listed := map[string][]string{}
		for _, price := range prices {
			listed[price.Model] = append(listed[price.Model], price.Prices["input"])
		}
		want := map[string][]string{"gpt-6.2-sol": {"2"}, "gpt-6.2-sol-2026-11-17": nil, "gpt-6.2-astra-2026-11-17": nil,
			"openai/gpt-6.2-sol": nil, "gpt-6.2-astra": {"8"},
			"gpt-contract": nil, "gpt-contract-gateway": nil, "gpt-6.2-sol-2026-11-18": nil,
			"gpt-6.2-sol-2026-11-19": nil, "gpt-6.2-sol-2026-11-20": nil, "first-spelling": nil, "openai/first-spelling": nil,
			"openai/openai/nested": nil, "openai/nested": nil, "stacked[1m][200k]": nil, "stacked[1m]": nil, "openai/gateway-only[1m]": nil,
			"": nil, "openai/": nil, "[1m]": nil, "gateway-only": nil, "claude-contract.1": nil, "claude-contract-1": nil, "second-spelling": nil, "openai/second-spelling": nil}
		if active {
			want["gpt-6.2-sol"], want["gpt-6.2-astra"], want["gpt-contract"], want["gpt-contract-gateway"], want["gpt-6.2-sol-2026-11-18"] =
				[]string{"7"}, []string{"7"}, []string{"7"}, []string{"7"}, []string{"7"}
			for _, model := range []string{"gpt-6.2-sol-2026-11-19", "gpt-6.2-sol-2026-11-20", "first-spelling", "second-spelling",
				"openai/openai/nested", "stacked[1m][200k]", "openai/gateway-only[1m]", "claude-contract-1"} {
				want[model] = []string{"7"}
			}
		}
		for model, rates := range want {
			if !slices.Equal(listed[model], rates) {
				t.Errorf("complete list at %s has %s = %v, want %v", when, model, listed[model], rates)
			}
			named, err := service.PriceListAt(ctx, "openai", model, when)
			if err != nil || len(rates) == 1 && (len(named) != 1 || named[0].Prices["input"] != rates[0]) {
				t.Errorf("named list at %s of %s = %+v, %v", when, model, named, err)
			}
		}
	}
}

func TestOfficialOverrideAliasesPrice(t *testing.T) {
	ctx := context.Background()
	service := New(openPricingTestStore(t, filepath.Join(t.TempDir(), "state")), "")
	at := pricingTime("2026-11-30T20:00:00Z")
	service.Now = func() time.Time { return at }
	if err := service.ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	raw := mustMarshal(t, catalog{Version: "alias-fixture", SchemaVersion: 1, Currency: "USD", Models: map[string]modelPrice{
		"contract-model": {Provider: "openai", EffectiveFrom: "2026-11-01T00:00:00Z", Prices: map[string]string{"input": "7", "output": "70"},
			Aliases: []string{"gateway/contract-alias", "gpt-6.2-sol", "contract-model", "claude-contract-4.6"}},
	}})
	if err := service.ImportOfficialCatalog(ctx, raw, "https://developers.openai.com/api/docs/pricing"); err != nil {
		t.Fatal(err)
	}
	read, err := service.openPricingRead(ctx, at)
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	for _, test := range []struct{ model, at, status, amount, priced string }{
		{"contract-model", "2026-11-20T00:00:00Z", pricingComplete, "0.007000000", "contract-model"},
		{"gateway/contract-alias", "2026-11-20T00:00:00Z", pricingComplete, "0.007000000", "contract-model"},
		{"claude-contract-4-6", "2026-11-20T00:00:00Z", pricingComplete, "0.007000000", "contract-model"},
		{"gateway/contract-alias", "2026-10-31T23:59:59Z", pricingUnavailable, "", ""},
		{"gpt-6.2-sol", "2026-11-20T00:00:00Z", pricingComplete, "0.007000000", "gpt-6.2-sol"},
		{"gpt-6.2-sol", "2026-10-31T23:59:59Z", pricingComplete, "0.002000000", "gpt-6.2-sol"},
		{"gpt-6.2-astra", "2026-11-20T00:00:00Z", pricingComplete, "0.008000000", "gpt-6.2-astra"},
	} {
		got := read.evaluate(codexPricingEvent(test.model, test.at, 1000, 0, 0, 0), pricingTime(test.at), eventAttribution{})
		if got.APIEquivalent.Status != test.status || valueString(got.APIEquivalent.Amount) != test.amount || got.PricedModel != test.priced {
			t.Errorf("%s at %s = %+v (%s), want %s %s (%s)", test.model, test.at, got.APIEquivalent, got.PricedModel, test.status, test.amount, test.priced)
		}
	}
	if err := read.tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"gateway/contract-alias", "gpt-6.2-sol"} {
		prices, err := service.PriceList(ctx, "", model)
		if err != nil || len(prices) != 1 || prices[0].Model != model || prices[0].Prices["input"] != "7" || prices[0].Provenance["input"].SourceKind != "official" {
			t.Errorf("price list of %s = %+v, %v", model, prices, err)
		}
	}
}

type billingTransport func(*http.Request) (*http.Response, error)

func (f billingTransport) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func TestModelsDevUpdateKeepsHistoryAndSelectsOneSnapshot(t *testing.T) {
	ctx := context.Background()
	service := New(openPricingTestStore(t, filepath.Join(t.TempDir(), "state")), "")
	at := pricingTime("2026-11-30T20:00:00Z")
	service.Now = func() time.Time { return at }
	commit := strings.Repeat("a", 40)
	old := []byte("legacy fixture")
	stamp := at.Add(-time.Minute).Format(time.RFC3339Nano)
	legacy := catalog{Version: "litellm-fixture", SchemaVersion: 1, Currency: "USD", Models: map[string]modelPrice{
		"overlap": {Provider: "openai", EffectiveFrom: stamp, Prices: map[string]string{"input": "91"}},
		"legacy":  {Provider: "openai", EffectiveFrom: stamp, Prices: map[string]string{"input": "3"}},
	}}
	if _, err := service.importParsedCatalog(ctx, legacy, "litellm", liteLLMPriceURLPrefix+commit+liteLLMPriceURLSuffix, commit, at.Add(-time.Minute), hash(old)); err != nil {
		t.Fatal(err)
	}
	body := validModelsDevFixture(t, `{"openai":{"models":{"overlap":{"cost":{"input":2,"output":10}},"dropped":{"cost":{"input":1,"output":1}}}},"openrouter":{"models":{"resold":{"cost":{"input":1,"output":2}}}},"alibaba":{"models":{"resold":{"cost":{"input":1,"output":2}}}}}`)
	firstBody := body
	client := &http.Client{Transport: billingTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != ModelsDevURL {
			t.Fatalf("unexpected catalog URL %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	first, err := service.UpdateModelsDev(ctx, "", client)
	if err != nil || first["content_sha256"] != hash([]byte(body)) || first["source_url"] != ModelsDevURL || first["retrieved_at"] != at.Format(time.RFC3339Nano) || first["models"] != 102 {
		t.Fatalf("import = %v, %v", first, err)
	}
	at = at.Add(time.Minute)
	body = validModelsDevFixture(t, `{"openai":{"models":{"overlap":{"cost":{"input":4,"output":20}}}}}`)
	file := filepath.Join(t.TempDir(), "snapshot.json")
	if err := os.WriteFile(file, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	second, err := service.UpdateModelsDev(ctx, file, client)
	if err != nil {
		t.Fatal(err)
	}
	at = at.Add(time.Minute)
	if repeated, err := service.UpdateModelsDev(ctx, file, client); err != nil || !reflect.DeepEqual(repeated, second) {
		t.Fatalf("re-import changed immutable provenance: %v, %v", repeated, err)
	}
	body = `{"openai":{"models":{"overlap":{"cost":{"input":-1,"output":20}}}}}`
	if _, err := service.UpdateModelsDev(ctx, "", client); err == nil {
		t.Fatal("invalid published rate was accepted")
	}
	history, err := service.PriceHistory(ctx)
	if err != nil || len(history) != 3 || history[0].SourceKind != "litellm" {
		t.Fatalf("history = %v, %v", history, err)
	}
	status, err := service.PriceStatus(ctx)
	if err != nil || status["version"] != second["version"] {
		t.Fatalf("active snapshot = %v, %v", status, err)
	}
	options := InvocationPricingFilter{Client: "codex"}
	for _, model := range []string{"overlap", "legacy", "dropped", "resold"} {
		seedReportEvent(t, service.Store, model, storedEvent{Event: Event{Client: "codex", Model: model, EventAt: "2026-07-03T00:00:00Z", Tokens: map[string]int64{"input_tokens": 1_000_000}}})
	}
	calls, err := service.PriceInvocations(ctx, options)
	if err != nil || len(calls.Invocations) != 4 {
		t.Fatalf("calls = %v, %v", calls, err)
	}
	for _, call := range calls.Invocations {
		if want, ok := map[string]string{"overlap": "4.000000000", "legacy": "3.000000000"}[call.ObservedModel]; ok {
			checkPriceAmount(t, call.APIEquivalent, pricingComplete, want, want)
		} else {
			checkPriceAmount(t, call.APIEquivalent, pricingUnavailable, "", "")
		}
	}
	body = firstBody
	replayed, err := service.UpdateModelsDev(ctx, "", client)
	if err != nil || !reflect.DeepEqual(first, replayed) {
		t.Fatalf("A -> B -> A replay = %v, %v", replayed, err)
	}
	status, err = service.PriceStatus(ctx)
	if err != nil || status["version"] != first["version"] {
		t.Fatalf("replayed active snapshot = %v, %v", status, err)
	}
	replayedCalls, err := service.PriceInvocations(ctx, InvocationPricingFilter{Model: "overlap"})
	if err != nil || len(replayedCalls.Invocations) != 1 || replayedCalls.RuleSet == calls.RuleSet {
		t.Fatalf("replayed calls = %v, %v", replayedCalls, err)
	}
	checkPriceAmount(t, replayedCalls.Invocations[0].APIEquivalent, pricingComplete, "2.000000000", "2.000000000")
	listed, err := service.PriceList(ctx, "openai", "overlap")
	if err != nil || len(listed) != 1 || listed[0].Prices["input"] != "2" {
		t.Fatalf("replayed price list = %v, %v", listed, err)
	}
	body = validModelsDevFixture(t, `{"openai":{"models":{"overlap":{"cost":{"input":-1,"output":20}},"healthy":{"cost":{"input":3,"output":20}}}}}`)
	accepted, err := service.UpdateModelsDev(ctx, "", client)
	if err != nil || accepted["skipped"] != 1 {
		t.Fatalf("invalid individual row = %v, %v", accepted, err)
	}
}

func scanUsageWithSharedPlan(t *testing.T, s *Service) map[string]int {
	t.Helper()
	ctx := context.Background()
	sources, err := s.Sources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	coord := ingest.NewCoordinator(sources, ingest.Options{RequirePlans: true})
	defer coord.Close()
	if err := coord.AbandonPlan(ingest.ConsumerSession); err != nil {
		t.Fatal(err)
	}
	plan, err := s.PlanForCoordinator(ctx, coord)
	if err != nil {
		t.Fatal(err)
	}
	s.Coordinator = coord
	defer func() { s.Coordinator = nil }()
	coord.Start(ctx)
	got, err := s.ScanInventory(ctx, plan)
	if err != nil {
		t.Fatalf("shared scan = %v, %v", got, err)
	}
	return got
}

func TestModelsDevCodexSettingsOnCompressedAndLazyBackfill(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	dir := filepath.Join(home, ".codex", "sessions", "2026")
	db := openPricingTestStore(t, filepath.Join(root, "state"))
	service := New(db, home)
	service.Now = func() time.Time { return pricingTime("2026-11-30T20:00:00Z") }
	header := func(id, source string) string {
		return fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"cli_version":"0.172.0"%s}}
{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-6.2-sol"}}
`, id, source)
	}
	settings := func(tier string) string {
		return fmt.Sprintf(`{"type":"event_msg","payload":{"type":"thread_settings_applied","thread_settings":{"model":"gpt-6.2-sol","model_provider_id":"openai","requires_openai_auth":true,"service_tier":%q}}}
`, tier)
	}
	call := func(seconds int) string {
		return fmt.Sprintf(`{"type":"event_msg","timestamp":"2026-11-30T10:00:%02dZ","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":1000,"output_tokens":50},"total_token_usage":{"input_tokens":%d,"output_tokens":%d}}}}
`, seconds, seconds*1000, seconds*50)
	}
	plain := filepath.Join(dir, "a.jsonl")
	prefix := header("plain", "") + settings("priority") + call(1)
	writeFactsFixture(t, plain, prefix)
	const guardianID = "019adf85-c3cc-7000-8000-000000000004"
	zpath := filepath.Join(dir, "rollout-2026-11-30T10-00-00-"+guardianID+".jsonl.zst")
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	data := encoder.EncodeAll([]byte(header(guardianID, `,"thread_source":"guardian_review","source":{"subagent":{"other":"guardian"}}`)+call(1)), nil)
	if err := os.WriteFile(zpath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	guardian, err := service.PriceInvocations(ctx, InvocationPricingFilter{Client: "codex", SessionID: guardianID})
	if err != nil || len(guardian.Invocations) != 1 || guardian.Invocations[0].Subscription.QuotaReason != "guardian_free" {
		t.Fatalf("compressed guardian = %+v, %v", guardian, err)
	}
	checkPriceAmount(t, guardian.Invocations[0].APIEquivalent, pricingComplete, "0.000000000", "0.000000000")
	if _, err := db.Exec(ctx, `UPDATE usage_source_files SET parser_version=9,turn_id=substr(turn_id,1,instr(turn_id,':'))||json_remove(substr(turn_id,instr(turn_id,':')+1),'$.pricing','$.rollout') WHERE path=?`, plain); err != nil {
		t.Fatal(err)
	}
	execPricingSQL(t, db, `UPDATE usage_request_facts SET facts_json=json_remove(facts_json,'$.executed_tier','$.pricing_evidence')
WHERE event_key IN (SELECT event_key FROM usage_events WHERE session_id='plain')`)
	inventory, err := service.Inventory(ctx)
	// v9 could defer a pricing-only backfill. The attribution upgrade needs
	// the whole source once, even when its bytes have not changed.
	if err != nil || !slices.Equal(inventory.Mutated, []string{plain}) || !inventory.ParserVersionReread {
		t.Fatalf("stable v9 source needs exactly one upgrade replay: %+v, %v", inventory, err)
	}
	if got := scanUsageWithSharedPlan(t, service); got["replaced"] != 2 || got["updated"] != 1 || got["source_resets"] != 0 {
		t.Fatalf("shared v9 upgrade should replay the same generation once: %v", got)
	}
	assertPlainPricing := func(wants ...string) {
		t.Helper()
		result, err := service.PriceInvocations(ctx, InvocationPricingFilter{Client: "codex", SessionID: "plain"})
		if err != nil || len(result.Invocations) != len(wants) {
			t.Fatalf("replayed requests = %+v, %v", result, err)
		}
		for i, want := range wants {
			invocation := result.Invocations[i]
			checkPriceAmount(t, invocation.APIEquivalent, pricingComplete, want, want)
			if invocation.Subscription.Channel != "personal_subscription" {
				t.Fatalf("subscription signal dropped on call %d: %+v", i, invocation.Subscription)
			}
		}
	}
	assertPlainPricing("0.005000000")
	assertStableUsageScan(t, service)
	// An inherited meta inside the same rollout cannot reset the verified
	// owner's execution settings or move its next request.
	laterMeta := `{"type":"session_meta","payload":{"id":"inherited"}}` + "\n"
	appendSource(t, plain, strings.TrimSuffix(laterMeta+call(2)+settings("default")+call(3), "\n"))
	if got := scanUsageWithSharedPlan(t, service); got["imported"] != 2 || got["replaced"] != 0 {
		t.Fatalf("current checkpoint should import only the appended requests: %v", got)
	}
	var version int
	var cursor string
	if err := db.DB.QueryRowContext(ctx, `SELECT parser_version,turn_id FROM usage_source_files WHERE path=?`, plain).Scan(&version, &cursor); err != nil ||
		version != ParserVersion || !strings.Contains(cursor, `"pricing":{"tier":"standard","chatgpt":true}`) {
		t.Fatalf("shared scan checkpoint version=%d cursor=%q err=%v", version, cursor, err)
	}
	assertPlainPricing("0.005000000", "0.005000000", "0.002500000")
}

func TestModelsDevPolicyBoundariesAndChannels(t *testing.T) {
	ctx := context.Background()
	service := New(openPricingTestStore(t, filepath.Join(t.TempDir(), "state")), "")
	read, err := service.openPricingRead(ctx, pricingTime("2026-08-01T00:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	for _, tc := range []struct {
		name, model, date, tier, route, channel, want string
		activity                                      string
		in, out                                       int64
	}{
		{name: "guardian before", model: "codex-auto-review", date: "2026-10-06T07:12:59Z"},
		{name: "guardian announcement", model: "codex-auto-review", date: "2026-10-06T07:13:00Z", want: "0.000000000"},
		{name: "guardian paid relay", model: "codex-auto-review", date: "2026-10-06T07:13:00Z", route: "relay"},
		{name: "guardian API key", model: "codex-auto-review", date: "2026-10-06T07:13:00Z", channel: "api_key"},
		{name: "guardian Enterprise", model: "codex-auto-review", date: "2026-10-06T07:13:00Z", channel: "enterprise_usd", want: "0.000000000"},
		{name: "context before", model: "gpt-6.1-sol", date: "2026-10-11T23:47:59Z", route: "official", in: 300_000, want: "1.200000000"},
		{name: "context announcement", model: "gpt-6.1-sol", date: "2026-10-11T23:48:00Z", route: "official", in: 300_000, want: "0.600000000"},
		{name: "context relay", model: "gpt-6.1-sol", date: "2026-10-11T23:48:00Z", route: "relay", in: 300_000, want: "1.200000000"},
		{name: "Fast long official API", model: "gpt-6.2-sol", tier: "fast", in: 300_000, out: 1000, want: "2.430000000"},
		{name: "Fast long ratio", model: "gpt-6-astra", tier: "fast", in: 300_000, out: 1000, want: "12.150000000"},
		{name: "Fast subscription 6", model: "gpt-6-astra", tier: "fast", route: "official", in: 1000, want: "0.025000000"},
		{name: "Fast subscription 6.1", model: "gpt-6.1-sol", tier: "fast", route: "official", in: 1000, want: "0.005000000"},
		{name: "Fast subscription 6.2", model: "gpt-6.2-sol", tier: "fast", route: "official", in: 1000, want: "0.004000000"},
		{name: "Ultrafast subscription 6", model: "gpt-6-astra", tier: "ultrafast", route: "official", in: 1000, want: "0.080000000"},
		{name: "Ultrafast subscription 6.1", model: "gpt-6.1-sol", tier: "ultrafast", route: "official", in: 1000, want: "0.016000000"},
		{name: "Ultrafast subscription 6.2", model: "gpt-6.2-sol", tier: "ultrafast", route: "official", in: 1000, want: "0.012000000"},
		{name: "Ultrafast PAYG promo", model: "gpt-6.2-sol", tier: "ultrafast", in: 1000, want: "0.006000000"},
		{name: "Ultrafast PAYG list", model: "gpt-6.2-sol", date: "2027-03-01T08:00:00Z", tier: "ultrafast", in: 1000, want: "0.012000000"},
		{name: "published prior UTC day", model: "gpt-5.6-sol", date: "2026-08-20T23:59:59Z", in: 1000, want: "0.005000000"},
		{name: "published UTC cutover", model: "gpt-5.6-sol", date: "2026-08-21T00:00:00Z", in: 1000, want: "0.004000000"},
		{name: "normalized ID", model: "openai/gpt-6.2-sol-20261129[1m]", in: 1000, want: "0.002000000"},
		{name: "unknown mode", model: "gpt-6.2-sol", tier: "flex", in: 1000, want: "0.002000000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := tc.date
			if at == "" {
				at = "2026-11-30T10:00:00Z"
			}
			route := eventAttribution{provider: tc.route, quality: "exact", spendEligible: tc.route != "", multiplier: "1"}
			event := storedEvent{Event: Event{Client: "codex", Model: tc.model, EventAt: at,
				Tokens: map[string]int64{"input_tokens": tc.in, "output_tokens": tc.out},
				Facts:  &RequestFacts{InputTokens: &tc.in, ExecutedTier: tc.tier, Pricing: &RequestPricingEvidence{Channel: tc.channel, Activity: tc.activity}}}}
			if tc.channel == "enterprise_usd" {
				event.Facts.Pricing.Eligibility = []string{"enterprise_usd_codex_chatgpt_sign_in"}
			}
			got := read.evaluate(event, pricingTime(at), route)
			switch {
			case tc.want == "":
				checkPriceAmount(t, got.APIEquivalent, pricingUnavailable, "", "")
			case tc.tier == "flex":
				checkPriceAmount(t, got.APIEquivalent, pricingPartial, "", tc.want)
				checkPricingReason(t, got, reasonMode)
			default:
				checkPriceAmount(t, got.APIEquivalent, pricingComplete, tc.want, tc.want)
			}
			if tc.route == "relay" && got.Subscription.Channel != "third_party" {
				t.Fatalf("relay channel = %+v", got.Subscription)
			}
		})
	}
	input := int64(100_000)
	event := storedEvent{Event: Event{Client: "claude", Model: "claude-haiku-5-5",
		Tokens: map[string]int64{"input_tokens": input, "cache_creation_tokens": 1}}}
	got := read.evaluate(event, pricingTime("2026-11-30T10:00:00Z"), eventAttribution{})
	checkPriceAmount(t, got.APIEquivalent, pricingComplete, "0.050000625", "0.050000625")
}

const identityAcme = "acme-route-alias"
const identityRelay = "relay-pool-alias"
const identitySteady = "steady-alias"
const identitySplit = "split-alias"

func pricingIdentityInterval(label, model, from, until string, channels ...string) ModelIdentityInterval {
	interval := identityFixtureInterval("fixture."+label+"."+model, from, until)
	interval.ResolvesTo = model
	interval.Scope.IncludeChannels = channels
	return interval
}

func pricingIdentityEntry(label string, intervals ...ModelIdentityInterval) ModelIdentityEntry {
	if intervals == nil {
		intervals = []ModelIdentityInterval{}
	}
	return ModelIdentityEntry{ID: "fixture." + label, Client: "codex", Label: label, State: ModelIdentityStateDisplayName,
		Sources: []ModelIdentitySource{}, PublicStatements: []ModelIdentityStatement{}, Intervals: intervals}
}

func pricingIdentityAcme(target string) ModelIdentityEntry {
	return pricingIdentityEntry(identityAcme,
		pricingIdentityInterval(identityAcme, target, "2026-08-12T00:00:00Z", "2026-08-18T06:00:00Z", "api_key"))
}

func injectPricingIdentities(t *testing.T, entries ...ModelIdentityEntry) {
	t.Helper()
	table, err := builtinModelIdentities()
	if err != nil {
		t.Fatal(err)
	}
	table.Digest = ""
	table.Entries = append(slices.Clone(table.Entries), entries...)
	InjectModelIdentitiesForTest(t, marshalIdentityTable(t, table))
}

func newIdentityPricingService(t *testing.T, now string) *Service {
	t.Helper()
	s := New(openPricingTestStore(t, t.TempDir()), "")
	s.Now = func() time.Time { return pricingTime(now) }
	return s
}

type identityInvocationCase struct {
	name, session, at, label                    string
	route                                       ModelResolutionRoute
	activity, actual, tier                      string
	chatGPT                                     bool
	state, target, reason, detail, rule, amount string
	rateMissing                                 bool
}

func (tc identityInvocationCase) event() storedEvent {
	event := codexPricingEvent(tc.label, tc.at, 10_000, 8_000, 0, 500)
	event.Facts.Pricing.Channel = tc.route.Channel
	event.Facts.Pricing.Activity = tc.activity
	event.Facts.Pricing.ActualModel = tc.actual
	event.Facts.Pricing.ChatGPT = tc.chatGPT
	if tc.tier != "" {
		event.Facts.ExecutedTier = tc.tier
	}
	return event
}

func assertIdentityInvocation(t *testing.T, got InvocationPricing, tc identityInvocationCase) {
	t.Helper()
	if tc.amount == "" {
		checkPriceAmount(t, got.APIEquivalent, pricingUnavailable, "", "")
	} else {
		checkPriceAmount(t, got.APIEquivalent, pricingComplete, tc.amount, tc.amount)
	}
	if tc.reason == "" && len(got.Reasons) != 0 || tc.reason != "" && !slices.Equal(got.Reasons, []string{tc.reason}) {
		t.Fatalf("reasons = %v, want %q", got.Reasons, tc.reason)
	}
	if got.ObservedModel != tc.label || got.PricedModel != tc.target {
		t.Fatalf("observed/priced model = %q/%q, want %q/%q", got.ObservedModel, got.PricedModel, tc.label, tc.target)
	}
	mapping := got.ModelResolution
	if tc.state == "" {
		if mapping != nil {
			t.Fatalf("unexpected resolution: %+v", mapping)
		}
		return
	}
	wantEvidence, wantModel := "unverifiable", ""
	switch tc.state {
	case "confirmed_alias":
		wantEvidence, wantModel = "scoped_vendor_identity", tc.target
	case "response_fact":
		wantEvidence, wantModel = "response_fact", tc.target
	}
	if mapping == nil || mapping.State != tc.state || mapping.EvidenceClass != wantEvidence ||
		mapping.ObservedModel != tc.label || mapping.ResolvedModel != wantModel || mapping.RateMissing != tc.rateMissing ||
		mapping.RuleID != tc.rule || mapping.UnprovenDetail != tc.detail || mapping.Route != tc.route {
		t.Fatalf("resolution = %+v, want state=%q evidence=%q target=%q rateMissing=%t rule=%q detail=%q route=%+v",
			mapping, tc.state, wantEvidence, wantModel, tc.rateMissing, tc.rule, tc.detail, tc.route)
	}
	if tc.rule != "" {
		if mapping.Scope == nil || mapping.Scope.Endpoint != "official" || len(mapping.Scope.IncludeChannels) == 0 ||
			len(mapping.Sources) != 1 || mapping.Sources[0].URL != "https://example.invalid/fixture-vendor-statement" {
			t.Fatalf("missing interval evidence: %+v", mapping)
		}
	} else if mapping.Scope != nil || len(mapping.Sources) != 0 {
		t.Fatalf("unexpected interval evidence: %+v", mapping)
	}
	if tc.state == "confirmed_alias" {
		at := pricingTime(tc.at)
		if at.Before(pricingTime(mapping.EffectiveFrom)) || !at.Before(pricingTime(mapping.EffectiveUntil)) {
			t.Fatalf("call at %s is outside the reported interval: %+v", at, mapping)
		}
	} else if mapping.EffectiveFrom != "" || mapping.EffectiveUntil != "" {
		t.Fatalf("unexpected confirmed interval boundaries: %+v", mapping)
	}
	if tc.label == "codex-auto-review" && tc.state == "display_name" && len(mapping.PublicStatements) != 2 {
		t.Fatalf("public statements = %+v", mapping.PublicStatements)
	}
}

func assertIdentityEvaluation(t *testing.T, read *pricingRead, tc identityInvocationCase, attribution eventAttribution) InvocationPricing {
	t.Helper()
	event := tc.event()
	at := pricingTime(tc.at)
	detail := read.evaluate(event, at, attribution)
	assertIdentityInvocation(t, detail, tc)
	aggregate := read.rules.evaluateCatalog(read.resolver.billing, event, at, attribution, catalogAggregate)
	assertIdentityInvocation(t, aggregate, tc)
	coverage := read.rules.evaluateCatalog(read.resolver.billing, event, at, attribution, catalogCoverage)
	if coverage.APIEquivalent.Status != detail.APIEquivalent.Status ||
		!slices.Equal(coverage.Reasons, detail.Reasons) ||
		!reflect.DeepEqual(coverage.ModelResolution, detail.ModelResolution) ||
		coverage.PricedModel != detail.PricedModel || !reflect.DeepEqual(coverage.Subscription, detail.Subscription) {
		t.Fatalf("coverage/detail disagree: coverage=%+v, detail=%+v", coverage, detail)
	}
	return detail
}

var identityOfficialKey = ModelResolutionRoute{Endpoint: "official", Channel: "api_key", Attribution: "exact"}
var identityOfficialSubscription = ModelResolutionRoute{Endpoint: "official", Channel: "personal_subscription", Attribution: "exact"}
var identityUnknownRoute = ModelResolutionRoute{Attribution: "unattributed"}

func TestIdentityResolutionPricingFixtures(t *testing.T) {
	relayFirst := pricingIdentityInterval(identityRelay, "gpt-5.4", "2026-12-28T00:00:00Z", "2027-01-02T09:00:00Z", "api_key")
	relaySecond := pricingIdentityInterval(identityRelay, "gpt-5.6-luna", "2027-01-02T09:00:00Z", "2027-01-09T00:00:00Z", "personal_subscription", "api_key")
	steady := pricingIdentityInterval(identitySteady, "gpt-5.4", "2026-12-01T00:00:00Z", "2027-02-01T00:00:00Z", "api_key")
	splitFirst := pricingIdentityInterval(identitySplit, "gpt-5.4", "2027-01-02T00:00:00Z", "2027-01-02T09:00:00Z", "api_key")
	splitSecond := pricingIdentityInterval(identitySplit, "fixture-late-model", "2027-01-02T09:00:00Z", "2027-01-09T00:00:00Z", "api_key")
	acme := pricingIdentityAcme("gpt-5.4")
	const fullRate, lunaRate = "0.014500000", "0.001160000"
	apiKeyUnattributed := ModelResolutionRoute{Channel: "api_key", Attribution: "unattributed"}
	for _, fixture := range []struct {
		name, now string
		entries   []ModelIdentityEntry
		cases     []identityInvocationCase
	}{
		{"F-PRICING-1", "2026-08-18T12:00:00Z", []ModelIdentityEntry{acme}, []identityInvocationCase{
			{name: "E1", session: "019a0000-0000-7000-8000-00000000f001", at: "2026-08-18T02:00:00Z", label: identityAcme, route: identityOfficialKey, state: "confirmed_alias", target: "gpt-5.4", rule: acme.Intervals[0].ID, amount: fullRate},
			{name: "E2", session: "019a0000-0000-7000-8000-00000000f001", at: "2026-08-18T05:59:59Z", label: identityAcme, route: identityOfficialKey, state: "confirmed_alias", target: "gpt-5.4", rule: acme.Intervals[0].ID, amount: fullRate},
			{name: "E3", session: "019a0000-0000-7000-8000-00000000f001", at: "2026-08-18T06:00:00Z", label: identityAcme, route: identityOfficialKey, state: "display_name", reason: "model_mapping_unproven", detail: "outside_interval"},
			{name: "E4", session: "019a0000-0000-7000-8000-00000000f002", at: "2026-08-18T08:00:00Z", label: "codex-auto-review", route: identityOfficialKey, activity: "guardian_approval", state: "display_name", reason: "model_mapping_unproven", detail: "no_interval"},
			{name: "E5", session: "019a0000-0000-7000-8000-00000000f003", at: "2026-08-18T09:00:00Z", label: "gpt-5.4", route: identityUnknownRoute, target: "gpt-5.4", amount: fullRate},
		}},
		{"F-PRICING-3", "2027-01-02T12:00:00Z", []ModelIdentityEntry{
			pricingIdentityEntry(identityRelay, relaySecond, relayFirst), pricingIdentityEntry(identitySteady, steady),
		}, []identityInvocationCase{
			{name: "P1", at: "2027-01-02T01:00:00Z", label: "gpt-5.4", route: identityUnknownRoute, target: "gpt-5.4", amount: fullRate},
			{name: "P2", at: "2027-01-02T02:00:00Z", label: "gpt-5.4", route: identityUnknownRoute, target: "gpt-5.4", amount: fullRate},
			{name: "P3", at: "2027-01-02T03:00:00Z", label: identityRelay, route: identityOfficialKey, state: "confirmed_alias", target: "gpt-5.4", rule: relayFirst.ID, amount: fullRate},
			{name: "P4", at: "2027-01-02T08:59:59Z", label: identityRelay, route: identityOfficialKey, state: "confirmed_alias", target: "gpt-5.4", rule: relayFirst.ID, amount: fullRate},
			{name: "P5", at: "2027-01-02T04:00:00Z", label: identitySteady, route: identityOfficialKey, state: "confirmed_alias", target: "gpt-5.4", rule: steady.ID, amount: fullRate},
			{name: "P6", at: "2027-01-02T05:00:00Z", label: identitySteady, route: identityOfficialKey, state: "confirmed_alias", target: "gpt-5.4", rule: steady.ID, amount: fullRate},
			{name: "P7", at: "2027-01-02T06:00:00Z", label: "codex-auto-review", route: identityOfficialKey, state: "display_name", reason: "model_mapping_unproven", detail: "no_interval"},
			{name: "P8", at: "2027-01-02T07:00:00Z", label: "fixture-mystery-model", route: identityOfficialKey, reason: "model_unresolved"},
			{name: "P9", at: "2027-01-02T09:00:00Z", label: identityRelay, route: identityOfficialSubscription, state: "confirmed_alias", target: "gpt-5.6-luna", rule: relaySecond.ID, amount: lunaRate},
			{name: "P10", at: "2027-01-02T10:00:00Z", label: identityRelay, route: apiKeyUnattributed, state: "display_name", reason: "model_mapping_unproven", detail: "route_not_covered", rule: relaySecond.ID},
		}},
		{"A3-SPLIT", "2027-01-02T12:00:00Z", []ModelIdentityEntry{pricingIdentityEntry(identitySplit, splitSecond, splitFirst)}, []identityInvocationCase{
			{name: "S1 priced", at: "2027-01-02T02:00:00Z", label: identitySplit, route: identityOfficialKey, state: "confirmed_alias", target: "gpt-5.4", rule: splitFirst.ID, amount: fullRate},
			{name: "S2 missing rate", at: "2027-01-02T09:30:00Z", label: identitySplit, route: identityOfficialKey, state: "confirmed_alias", target: "fixture-late-model", rule: splitSecond.ID, reason: "model_unresolved", rateMissing: true},
			{name: "S2 priced", at: "2027-01-02T11:00:00Z", label: identitySplit, route: identityOfficialKey, state: "confirmed_alias", target: "fixture-late-model", rule: splitSecond.ID, amount: "0.004800000"},
			{name: "S2 endpoint unproven", at: "2027-01-02T11:30:00Z", label: identitySplit, route: apiKeyUnattributed, state: "display_name", reason: "model_mapping_unproven", detail: "route_not_covered", rule: splitSecond.ID},
		}},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			injectPricingIdentities(t, fixture.entries...)
			intervals := map[string]ModelIdentityInterval{}
			for _, entry := range fixture.entries {
				for _, interval := range entry.Intervals {
					intervals[interval.ID] = interval
				}
			}
			ctx := context.Background()
			s := newIdentityPricingService(t, fixture.now)
			if fixture.name == "A3-SPLIT" {
				addIdentityPricingRates(t, s, "fixture-late-model", "2027-01-02T10:00:00Z", map[string]string{"input": "1", "cache_read": "0.1", "output": "4"})
			}
			execPricingSQL(t, s.Store, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,exact)
VALUES(810,'codex','official','1','2026-08-12T00:00:00Z',1)`)
			for _, tc := range fixture.cases {
				session := tc.session
				if session == "" {
					session = "fixture-session"
				}
				seedReportEvent(t, s.Store, session, tc.event())
				if tc.route.Endpoint == "official" {
					if _, err := s.Store.Exec(ctx, `UPDATE usage_events SET run_id=810 WHERE session_id=? AND event_at=?`, session, tc.at); err != nil {
						t.Fatal(err)
					}
				}
			}
			got, err := s.PriceInvocations(ctx, InvocationPricingFilter{Client: "codex", To: s.now()})
			if err != nil || len(got.Invocations) != len(fixture.cases) {
				t.Fatalf("read %d calls, want %d: %v", len(got.Invocations), len(fixture.cases), err)
			}
			byTime := make(map[string]InvocationPricing, len(got.Invocations))
			for _, priced := range got.Invocations {
				byTime[priced.EventAt] = priced
			}
			for _, tc := range fixture.cases {
				t.Run(tc.name, func(t *testing.T) {
					priced := byTime[tc.at]
					assertIdentityInvocation(t, priced, tc)
					if tc.session != "" && priced.SessionID != tc.session {
						t.Fatalf("session = %q, want %q", priced.SessionID, tc.session)
					}
					if tc.state == "confirmed_alias" {
						interval := intervals[tc.rule]
						if priced.ModelResolution.EffectiveFrom != interval.From || priced.ModelResolution.EffectiveUntil != interval.To {
							t.Fatalf("wrong confirmed interval: %+v, want [%s, %s)", priced.ModelResolution, interval.From, interval.To)
						}
					}
					if tc.name == "P9" && !slices.Equal(priced.ModelResolution.Scope.IncludeChannels, []string{"api_key", "personal_subscription"}) {
						t.Fatalf("scope channels = %v", priced.ModelResolution.Scope.IncludeChannels)
					}
				})
			}
		})
	}
}

func addIdentityPricingRates(t *testing.T, s *Service, model, effective string, rates map[string]string) {
	t.Helper()
	raw := mustMarshal(t, catalog{Version: "fixture-price-" + model, SchemaVersion: 1, Currency: "USD", Models: map[string]modelPrice{
		model: {Provider: "openai", EffectiveFrom: effective, Prices: rates},
	}})
	if err := s.ImportOfficialCatalog(context.Background(), raw, "https://developers.openai.com/api/docs/pricing"); err != nil {
		t.Fatal(err)
	}
}

func TestIdentityResolutionRequiresPerResponseRouteEvidence(t *testing.T) {
	const at = "2026-08-18T03:00:00Z"
	acme := pricingIdentityAcme("gpt-5.4")
	// Also allow personal subscriptions for this second entry, so the tests
	// distinguish missing evidence from merely having the wrong channel.
	either := pricingIdentityEntry("fixture-either",
		pricingIdentityInterval("fixture-either", "gpt-5.4", acme.Intervals[0].From, acme.Intervals[0].To, "api_key", "personal_subscription"))
	injectPricingIdentities(t, acme, either)
	s := newIdentityPricingService(t, "2026-08-18T12:00:00Z")
	read, err := s.openPricingRead(context.Background(), s.now())
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	official := antigravityOfficialRoute()
	unattributed := unattributedPricingRoute()
	relay := eventAttribution{provider: "relay", quality: "exact", spendEligible: true, multiplier: "1"}
	for _, test := range []struct {
		name, label string
		attr        eventAttribution
		route       ModelResolutionRoute
		chatGPT     bool
		billing     PricingSubscription
	}{
		{"API key with endpoint unproven", identityAcme, unattributed, ModelResolutionRoute{Channel: "api_key", Attribution: "unattributed"}, false,
			PricingSubscription{Channel: "api_key", Status: "metered", QuotaEligibility: "excluded", QuotaReason: "paid_channel", SubscriptionLongContext: "not_applicable"}},
		{"third-party endpoint", identityAcme, relay, ModelResolutionRoute{Endpoint: "third_party", Channel: "api_key", Attribution: "exact"}, false,
			PricingSubscription{Channel: "third_party", Status: "metered", QuotaEligibility: "excluded", QuotaReason: "paid_channel", SubscriptionLongContext: "not_applicable"}},
		{"neither proven", identityAcme, unattributed, identityUnknownRoute, false,
			PricingSubscription{Channel: "unknown", Status: "unknown", QuotaEligibility: "unknown", QuotaReason: "policy_unverified", SubscriptionLongContext: "unknown"}},
		{"official subscription outside scope", identityAcme, official, identityOfficialSubscription, false,
			PricingSubscription{Channel: "personal_subscription", Status: "included", QuotaEligibility: "eligible", QuotaReason: "included_observed", SubscriptionLongContext: "unknown"}},
		{"official without credential", identityAcme, official, ModelResolutionRoute{Endpoint: "official", Attribution: "exact"}, false,
			PricingSubscription{Channel: "personal_subscription", Status: "included", QuotaEligibility: "eligible", QuotaReason: "included_observed", SubscriptionLongContext: "unknown"}},
		{"official inference does not match subscription scope", either.Label, official, ModelResolutionRoute{Endpoint: "official", Attribution: "exact"}, false,
			PricingSubscription{Channel: "personal_subscription", Status: "included", QuotaEligibility: "eligible", QuotaReason: "included_observed", SubscriptionLongContext: "unknown"}},
		{"ChatGPT marker does not match subscription scope", either.Label, official, ModelResolutionRoute{Endpoint: "official", Attribution: "exact"}, true,
			PricingSubscription{Channel: "personal_subscription", Status: "included", QuotaEligibility: "eligible", QuotaReason: "included_observed", SubscriptionLongContext: "unknown"}},
		{"ChatGPT marker alone still bills as subscription", either.Label, unattributed, identityUnknownRoute, true,
			PricingSubscription{Channel: "personal_subscription", Status: "included", QuotaEligibility: "eligible", QuotaReason: "included_observed", SubscriptionLongContext: "unknown"}},
		{"estimated official route", identityAcme, eventAttribution{provider: "official", quality: "estimated"}, ModelResolutionRoute{Channel: "api_key", Attribution: "estimated"}, false,
			PricingSubscription{Channel: "api_key", Status: "metered", QuotaEligibility: "excluded", QuotaReason: "paid_channel", SubscriptionLongContext: "not_applicable"}},
		{"untrusted relay", identityAcme, eventAttribution{provider: "relay", quality: "exact"}, ModelResolutionRoute{Channel: "api_key", Attribution: "exact"}, false,
			PricingSubscription{Channel: "api_key", Status: "metered", QuotaEligibility: "excluded", QuotaReason: "paid_channel", SubscriptionLongContext: "not_applicable"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			channels := []string{"api_key"}
			if test.label == either.Label {
				channels = append(channels, "personal_subscription")
			}
			got := assertIdentityEvaluation(t, read, identityInvocationCase{at: at, label: test.label, route: test.route, chatGPT: test.chatGPT,
				state: "display_name", reason: "model_mapping_unproven", detail: "route_not_covered", rule: "fixture." + test.label + ".gpt-5.4"}, test.attr)
			if !slices.Equal(got.ModelResolution.Scope.IncludeChannels, channels) || !reflect.DeepEqual(got.Subscription, test.billing) {
				t.Fatalf("scope=%+v subscription=%+v, want channels=%v subscription=%+v", got.ModelResolution.Scope, got.Subscription, channels, test.billing)
			}
		})
	}
}

func TestIdentityResolutionPrecedenceAndMissingRates(t *testing.T) {
	const unlisted = "fixture-unlisted-model"
	for _, group := range []struct {
		name, now string
		entries   []ModelIdentityEntry
		cases     []identityInvocationCase
	}{
		{"resolved target missing", "2026-08-18T12:00:00Z", []ModelIdentityEntry{pricingIdentityAcme(unlisted)}, []identityInvocationCase{
			{name: "confirmed alias missing price", at: "2026-08-18T04:00:00Z", label: identityAcme, route: identityOfficialKey, state: "confirmed_alias",
				target: unlisted, rule: "fixture.acme-route-alias.fixture-unlisted-model", reason: "model_unresolved", rateMissing: true},
			{name: "unknown label", at: "2026-08-18T04:30:00Z", label: "fixture-mystery-model", route: identityOfficialKey, reason: "model_unresolved"},
		}},
		{"response facts", "2026-08-18T12:00:00Z", []ModelIdentityEntry{pricingIdentityAcme("gpt-5.4")}, []identityInvocationCase{
			{name: "specific response", at: "2026-08-18T10:00:00Z", label: identityAcme, route: identityOfficialKey, actual: "gpt-5.4",
				state: "response_fact", target: "gpt-5.4", amount: "0.014500000"},
			{name: "next response does not inherit it", at: "2026-08-18T10:00:01Z", label: identityAcme, route: identityOfficialKey,
				state: "display_name", reason: "model_mapping_unproven", detail: "outside_interval"},
			{name: "specific response missing price", at: "2026-08-18T10:30:00Z", label: identityAcme, route: identityOfficialKey, actual: unlisted,
				state: "response_fact", target: unlisted, reason: "model_unresolved", rateMissing: true},
			{name: "specific response beats an applicable alias", at: "2026-08-18T04:00:01Z", label: identityAcme, route: identityOfficialKey, actual: unlisted,
				state: "response_fact", target: unlisted, reason: "model_unresolved", rateMissing: true},
			{name: "equal actual model is not mapped by label", at: "2026-08-18T04:00:02Z", label: identityAcme, route: identityOfficialKey, actual: identityAcme,
				reason: "model_unresolved"},
		}},
		{"production table", "2026-10-07T00:00:00Z", nil, []identityInvocationCase{
			{name: "production unproven", at: "2026-10-06T07:13:00Z", label: "codex-auto-review", route: identityOfficialKey,
				state: "display_name", reason: "model_mapping_unproven", detail: "no_interval"},
			{name: "free subscription", at: "2026-10-07T00:00:00Z", label: "codex-auto-review", activity: "guardian_approval", route: identityOfficialSubscription,
				target: "codex-auto-review", amount: "0.000000000"},
			{name: "free unknown route", at: "2026-10-07T00:00:00Z", label: "codex-auto-review", activity: "guardian_approval", route: identityUnknownRoute,
				target: "codex-auto-review", amount: "0.000000000"},
			{name: "free with response fact and no activity flag", at: "2026-10-07T00:00:00Z", label: "codex-auto-review", route: identityOfficialSubscription, actual: "gpt-5.4",
				target: "gpt-5.4", amount: "0.000000000"},
			{name: "response fact must not start free policy", at: "2026-10-07T00:00:00Z", label: "other-label", route: identityOfficialSubscription, actual: "codex-auto-review",
				state: "response_fact", target: "codex-auto-review", reason: "model_unresolved", rateMissing: true},
		}},
	} {
		t.Run(group.name, func(t *testing.T) {
			if len(group.entries) != 0 {
				injectPricingIdentities(t, group.entries...)
			}
			s := newIdentityPricingService(t, group.now)
			read, err := s.openPricingRead(context.Background(), s.now())
			if err != nil {
				t.Fatal(err)
			}
			defer read.tx.Rollback()
			for _, tc := range group.cases {
				t.Run(tc.name, func(t *testing.T) {
					route := unattributedPricingRoute()
					if tc.route.Endpoint == "official" {
						route = antigravityOfficialRoute()
					}
					got := assertIdentityEvaluation(t, read, tc, route)
					if tc.amount == "0.000000000" {
						channel := tc.route.Channel
						if channel == "" {
							channel = "unknown"
						}
						want := PricingSubscription{Channel: channel, Status: "free_activity", Activity: "guardian_approval",
							QuotaEligibility: "excluded", QuotaReason: "guardian_free", PolicyID: "openai.codex.guardian.free.2026-10-06", SubscriptionLongContext: "not_applicable"}
						if !reflect.DeepEqual(got.Subscription, want) || len(got.Components) != 0 {
							t.Fatalf("free pricing = %+v, want %+v without priced components", got, want)
						}
						call := quotaCall(got, pricingTime(tc.at), route)
						if call.Eligibility != quota.EligibilityExcluded || !call.PriceComplete || call.Amount != tc.amount {
							t.Fatalf("free pricing did not carry through to quota valuation: %+v", call)
						}
					}
				})
			}
		})
	}
}

func TestIdentityResolutionCatalogPrecedenceAndEntryValidation(t *testing.T) {
	const at = "2026-08-18T03:00:00Z"
	acme := pricingIdentityAcme("gpt-5.4")
	experimental := pricingIdentityEntry("fixture-experimental")
	experimental.State = ModelIdentityStateExperimental
	injectPricingIdentities(t, acme, experimental)
	s := newIdentityPricingService(t, "2026-08-18T12:00:00Z")
	addIdentityPricingRates(t, s, identityAcme, "2026-08-18T02:00:00Z", map[string]string{"input": "2", "cache_read": "0.5", "output": "4"})
	read, err := s.openPricingRead(context.Background(), s.now())
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	official := antigravityOfficialRoute()
	t.Run("direct price wins", func(t *testing.T) {
		assertIdentityEvaluation(t, read, identityInvocationCase{at: at, label: identityAcme,
			route: identityOfficialKey, amount: "0.010000000", target: identityAcme}, official)
	})
	t.Run("experimental", func(t *testing.T) {
		assertIdentityEvaluation(t, read, identityInvocationCase{at: at, label: experimental.Label,
			route: identityOfficialKey, state: "experimental", reason: "model_experimental"}, official)
	})
	t.Run("client must match", func(t *testing.T) {
		event := claudePricingEvent(experimental.Label, at, 1000, 0, 0, 0, 0, 0)
		got := read.evaluate(event, pricingTime(at), official)
		assertIdentityInvocation(t, got, identityInvocationCase{at: at, label: experimental.Label, reason: "model_unresolved"})
	})
	t.Run("overlapping intervals", func(t *testing.T) {
		acme.Intervals = append(acme.Intervals,
			pricingIdentityInterval(identityAcme, "gpt-5.6-luna", "2026-08-18T05:00:00Z", "2026-08-18T07:00:00Z", "api_key"))
		table := ModelIdentityTable{SchemaVersion: 1, Entries: []ModelIdentityEntry{acme}}
		if _, err := DecodeModelIdentities(marshalIdentityTable(t, table)); err == nil || !strings.Contains(err.Error(), "overlap") {
			t.Fatalf("overlapping identity intervals: %v", err)
		}
	})
}

func TestIdentityResolutionUsesTargetPricingPolicies(t *testing.T) {
	const at = "2026-11-30T10:00:00Z"
	const label = "fixture-policy-alias"
	const target = "gpt-6.1-sol"
	interval := pricingIdentityInterval(label, target, "2026-11-01T00:00:00Z", "2027-01-01T00:00:00Z", "personal_subscription", "api_key")
	injectPricingIdentities(t, pricingIdentityEntry(label, interval))
	s := newIdentityPricingService(t, "2026-11-30T20:00:00Z")
	read, err := s.openPricingRead(context.Background(), s.now())
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	for _, tc := range []struct {
		channel, tier, context, amount string
		relief                         bool
	}{
		{"personal_subscription", "standard", "standard", "0.600000000", true},
		{"personal_subscription", "fast", "standard", "1.500000000", true},
		{"api_key", "standard", "long", "1.200000000", false},
	} {
		t.Run(tc.channel+"/"+tc.tier, func(t *testing.T) {
			event := codexPricingEvent(label, at, 300_000, 0, 0, 0)
			event.Facts.ExecutedTier = tc.tier
			event.Facts.Pricing.Channel = tc.channel
			official := antigravityOfficialRoute()
			got := read.evaluate(event, pricingTime(at), official)
			assertIdentityInvocation(t, got, identityInvocationCase{at: at, label: label, state: "confirmed_alias", target: target,
				route: ModelResolutionRoute{Endpoint: "official", Channel: tc.channel, Attribution: "exact"}, rule: interval.ID, amount: tc.amount})
			if got.ContextTier != tc.context || (got.Subscription.SubscriptionLongContext == "exempt") != tc.relief ||
				(got.Subscription.SpeedPolicy != nil) != (tc.tier == "fast") {
				t.Fatalf("target policies: tier=%s context=%s subscription=%+v", tc.tier, got.ContextTier, got.Subscription)
			}
			if len(got.Components) != 1 || got.Components[0].SourceURL == "" || got.Components[0].RuleID == "" {
				t.Fatalf("target component provenance = %+v", got.Components)
			}
		})
	}
}

func TestIdentityResolutionDiagnosticsUsesTheSameReadRoute(t *testing.T) {
	acme := pricingIdentityAcme("gpt-5.4")
	injectPricingIdentities(t, acme)
	for _, tier := range []struct{ name, amount string }{{"standard", "0.014500000"}, {"fast", "0.029000000"}} {
		t.Run(tier.name, func(t *testing.T) {
			ctx := context.Background()
			s := newIdentityPricingService(t, "2026-08-18T12:00:00Z")
			tc := identityInvocationCase{at: "2026-08-18T02:00:00Z", label: identityAcme, tier: tier.name, route: identityOfficialKey,
				state: "confirmed_alias", rule: acme.Intervals[0].ID, target: "gpt-5.4", amount: tier.amount}
			seedReportEvent(t, s.Store, "alias", tc.event())
			blank := codexPricingEvent("", "2026-08-18T03:00:00Z", 1000, 0, 0, 0)
			blank.Facts.Pricing.ActualModel = "fixture-unlisted-model"
			seedReportEvent(t, s.Store, "no-model", blank)
			run := func(want identityInvocationCase, unpriced int) {
				t.Helper()
				detail, err := s.PriceInvocations(ctx, InvocationPricingFilter{SessionID: "alias"})
				if err != nil || len(detail.Invocations) != 1 {
					t.Fatalf("detail = %+v, %v", detail, err)
				}
				assertIdentityInvocation(t, detail.Invocations[0], want)
				if detail.Invocations[0].ExecutedTier != tier.name {
					t.Fatalf("executed tier = %q, want %q", detail.Invocations[0].ExecutedTier, tier.name)
				}
				bad, missing, notRecorded, err := s.PriceDiagnostics(ctx)
				if err != nil || bad != 0 || missing != unpriced || notRecorded != 1 {
					t.Fatalf("diagnostics provenance=%d unpriced=%d no-model=%d, want 0/%d/1: %v", bad, missing, notRecorded, unpriced, err)
				}
			}
			unproven := tc
			unproven.route = ModelResolutionRoute{Channel: "api_key", Attribution: "unattributed"}
			unproven.state, unproven.reason, unproven.detail = "display_name", "model_mapping_unproven", "route_not_covered"
			unproven.target, unproven.amount = "", ""
			run(unproven, 1)
			execPricingSQL(t, s.Store, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,exact)
VALUES(811,'codex','official','1','2026-08-18T01:00:00Z',1);
UPDATE usage_events SET run_id=811 WHERE session_id='alias'`)
			run(tc, 0)
		})
	}
}

func TestModelsDevContextAndCursorUseRequestFacts(t *testing.T) {
	early := pricingTime("2026-11-30T00:00:00Z")
	service := New(openPricingTestStore(t, t.TempDir()), "")
	read, err := service.openPricingRead(context.Background(), early)
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	state := parseState{session: "one", turn: "first", model: "gpt-6.2-sol", codexPricing: codexPricingCursor{Tier: "fast", ChatGPT: true}}
	state.turn = storedCodexTurn(state)
	state.codexPricing = codexPricingCursor{}
	if ok, err := restoreCodexSignalCursor(&state); err != nil || !ok || state.codexPricing.Tier != "fast" || !state.codexPricing.ChatGPT {
		t.Fatalf("cursor restored %+v, %t, %v", state, ok, err)
	}
	parse("codex", map[string]any{"type": "session_meta", "payload": map[string]any{"id": "different"}}, &state, "fixture", 0)
	if state.codexPricing != (codexPricingCursor{}) {
		t.Fatalf("pricing leaked across sessions: %+v", state.codexPricing)
	}
	tokens := map[string]int64{"input_tokens": 300_000, "output_tokens": 30}
	facts := codexRequestFacts(map[string]any{"input_tokens": float64(150_000), "output_tokens": float64(30)}, tokens, early.Format(time.RFC3339), "0.172.0")
	if facts == nil || valueOf(facts.ContextInputTokens) != 150_000 || facts.InputTokens != nil {
		t.Fatalf("last input is only context evidence: %+v", facts)
	}
	for _, request := range []*RequestFacts{facts, nil} {
		event := storedEvent{Event: Event{Client: "codex", Model: "gpt-6.2-sol", Tokens: tokens, Facts: request}}
		got := read.evaluate(event, early, eventAttribution{})
		checkPriceAmount(t, got.APIEquivalent, pricingComplete, "0.600300000", "0.600300000")
	}
}

func TestModelsDevUpgradeFallbackAndOverrides(t *testing.T) {
	ctx := context.Background()
	state := t.TempDir()
	db := openPricingTestStore(t, state)
	s := New(db, "")
	at := pricingTime("2026-11-30T12:00:00Z")
	for _, event := range []storedEvent{
		{Event: Event{Client: "codex", Model: "gpt-5.3-codex-spark", EventAt: at.Format(time.RFC3339), Tokens: map[string]int64{"input_tokens": 1_000_000}}},
		{Event: Event{Client: "codex", Model: "gpt-6.2-sol", EventAt: at.Format(time.RFC3339), Tokens: map[string]int64{"input_tokens": 100_000, "output_tokens": 100_000}}},
	} {
		seedReportEvent(t, db, event.Model, event)
	}
	ro, err := store.OpenReadOnly(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	result, err := New(ro, "").PriceInvocations(ctx, InvocationPricingFilter{Model: "gpt-5.3-codex-spark"})
	if err != nil || len(result.Invocations) != 1 {
		t.Fatalf("embedded read-only fallback = %+v, %v", result, err)
	}
	checkPriceAmount(t, result.Invocations[0].APIEquivalent, pricingComplete, "1.750000000", "1.750000000")
	if err := s.ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	execPricingSQL(t, db, `INSERT INTO price_catalogs VALUES('installed-legacy','bundled','bundled://agentdeck/model-prices.json','','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z','USD',1);
INSERT INTO model_prices VALUES('installed-legacy','gpt-installed-only','openai','2026-01-01T00:00:00Z','{"input":"7"}','[]')`)
	seedReportEvent(t, db, "installed-legacy", storedEvent{Event: Event{Client: "codex", Model: "gpt-installed-only", EventAt: at.Format(time.RFC3339), Tokens: map[string]int64{"input_tokens": 1_000_000}}})
	installed, err := s.PriceInvocations(ctx, InvocationPricingFilter{Model: "gpt-installed-only"})
	if err != nil || len(installed.Invocations) != 1 {
		t.Fatalf("installed model = %+v, %v", installed, err)
	}
	checkPriceAmount(t, installed.Invocations[0].APIEquivalent, pricingComplete, "7.000000000", "7.000000000")
	for _, model := range []string{"gpt-5.3-codex-spark", "gpt-6.2-sol"} {
		if err := s.ImportOfficialOverrides(ctx, []OfficialOverride{{Model: model, Provider: "openai", EffectiveFrom: at.Add(-time.Minute), SourceURL: "https://developers.openai.com/api/docs/pricing", Prices: map[string]string{"input": "4"}}}); err != nil {
			t.Fatal(err)
		}
		p, err := s.PriceList(ctx, "openai", model)
		if err != nil || len(p) != 1 || p[0].Prices["input"] != "4" || p[0].Prices["output"] == "" {
			t.Fatalf("component override = %+v, %v", p, err)
		}
	}
	listed, err := s.PriceListAt(ctx, "openai", "gpt-6.2-sol", at)
	if err != nil || len(listed) != 1 || len(listed[0].Tariffs) == 0 {
		t.Fatalf("listed tariffs = %+v, %v", listed, err)
	}
	for _, tariff := range listed[0].Tariffs {
		if tariff.Selector.Endpoints == nil || len(tariff.Selector.Endpoints) != 0 {
			t.Fatalf("endpoints must be an empty array: %+v", tariff.Selector)
		}
	}
	execPricingSQL(t, db, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,exact) VALUES(123,'codex','relay','0.4','2026-11-30T00:00:00Z',1);
UPDATE usage_events SET run_id=123 WHERE model='gpt-6.2-sol'`)
	got, err := s.PriceInvocations(ctx, InvocationPricingFilter{Model: "gpt-6.2-sol"})
	if err != nil || len(got.Invocations) != 1 {
		t.Fatalf("relay = %+v, %v", got, err)
	}
	price := got.Invocations[0]
	checkPriceAmount(t, price.APIEquivalent, pricingComplete, "0.560000000", "0.560000000")
	if valueString(price.Legacy.CatalogBaseCost) != "1.400000000" || valueString(price.Legacy.ProviderCost) != "0.560000000" || price.Subscription.Channel != "third_party" {
		t.Fatalf("legacy relay cost = %+v, %+v", price.Legacy, price.Subscription)
	}
}
