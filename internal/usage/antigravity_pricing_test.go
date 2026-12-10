package usage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/quota"
)

func antigravityPricingEvent(model string, at time.Time, input, cached, output int64, channel string) storedEvent {
	return storedEvent{Event: Event{
		Client: "antigravity", Model: model, SessionID: "synthetic", EventAt: at.Format(time.RFC3339Nano),
		Tokens: map[string]int64{"input_tokens": input, "cache_read_tokens": cached, "output_tokens": output},
		Facts: &RequestFacts{
			Source: "antigravity_jsonl", ObservedAt: at.Format(time.RFC3339Nano), Association: "planner_response",
			InputTokens: &input, CachedReadTokens: &cached, OutputTokens: &output,
			ContextInputTokens: pricingInt(input + cached), CacheWriteTokens: pricingInt(0),
			Pricing: &RequestPricingEvidence{Channel: channel},
		},
	}}
}

func TestAntigravityPricingPrefersExactIDsAndAliasesThenOneReasoningSuffix(t *testing.T) {
	before := pricingTime("2026-11-20T00:00:00Z")
	after := before.Add(time.Hour)
	row := func(model, provider, rate string, aliases ...string) readPriceRow {
		return readPriceRow{model: model, price: modelPrice{
			Provider: provider, Aliases: aliases, Prices: map[string]string{"input": rate, "output": rate, "cache_read": rate},
		}}
	}
	currentLayer := row("gemini-layered", "google", "4")
	currentLayer.modelEffective = after
	rows := []readPriceRow{
		currentLayer,
		row("gemini-layered", "google", "1", "older-catalog-alias"),
		row("gemini-native", "google", "1", "gemini-explicit-high", "gemini-alias"),
		row("gemini-native-high", "google", "2"),
		row("gemini-native-high-high", "unverified-gateway", "99"),
		row("claude-native", "anthropic", "3", "ambiguous-high"),
		row("gpt-native", "openai", "4", "ambiguous-high"),
		row("ambiguous", "google", "5"),
		row("zero", "google", "0"),
	}
	dated := row("gemini-native", "google", "6")
	dated.modelEffective = after
	dated.order.sourceKind = "official"
	catalog := selectBillingCatalog(append([]readPriceRow{dated}, rows...))
	for _, test := range []struct {
		slug, priced, amount string
		at                   time.Time
	}{
		{"gemini-native-high", "gemini-native-high", "2.000000000", before},
		{"gemini-explicit-high", "gemini-native", "1.000000000", before},
		{"gemini-alias-medium", "gemini-native", "1.000000000", before},
		{"older-catalog-alias", "gemini-layered", "1.000000000", before},
		{"gemini-layered", "gemini-layered", "4.000000000", after},
		{"older-catalog-alias", "gemini-layered", "4.000000000", after},
		{"gemini-native-xhigh", "gemini-native", "6.000000000", after},
		{"claude-native-low", "claude-native", "3.000000000", before},
		{"gpt-native-max", "gpt-native", "4.000000000", before},
		{"zero", "zero", "0.000000000", before},
		{"gemini-alias-high-max", "", "", before},
		{"gemini-native-20261120", "", "", before},
		{"ambiguous-high", "", "", before},
		{"gemini-flash-worker-agy", "", "", before},
	} {
		t.Run(test.slug, func(t *testing.T) {
			event := antigravityPricingEvent(test.slug, test.at, 1_000_000, 0, 0, "")
			got := (invocationRules{}).catalogPrice(catalog, event, test.at, eventAttribution{})
			if got.ObservedModel != test.slug || got.PricedModel != test.priced || got.ExecutedTier != "standard" ||
				got.Subscription.Channel != "personal_subscription" {
				t.Fatalf("invocation = %+v", got)
			}
			if test.amount == "" {
				checkPriceAmount(t, got.APIEquivalent, pricingUnavailable, "", "")
				checkPricingReason(t, got, reasonModel)
			} else {
				checkPriceAmount(t, got.APIEquivalent, pricingComplete, test.amount, test.amount)
			}
		})
	}
}

func TestAntigravityPricingNamesFromLegacyGenerations(t *testing.T) {
	at := pricingTime("2026-11-20T00:00:00Z")
	// Exercise alias normalization as well as the catalog's suffix matching.
	fixture := validModelsDevFixture(t, `{
		"anthropic":{"models":{"claude-opus-4-6":{"cost":{"input":7,"output":7}}}},
		"google":{"models":{"gemini-3.1-pro-preview":{"cost":{"input":8,"output":8}}}}
	}`)
	catalog, err := modelsDevCatalog([]byte(fixture), at)
	if err != nil {
		t.Fatal(err)
	}
	prices := selectBillingCatalog([]readPriceRow{
		{model: "claude-opus-4-6", price: catalog.Models["claude-opus-4-6"]},
		{model: "gemini-3.1-pro-preview", price: catalog.Models["gemini-3.1-pro-preview"]},
	})
	for _, tt := range []struct{ slug, priced, amount string }{
		{"claude-opus-4-6-thinking", "claude-opus-4-6", "7.000000000"},
		{"gemini-3.1-pro-high", "gemini-3.1-pro-preview", "8.000000000"},
	} {
		t.Run(tt.slug, func(t *testing.T) {
			event := antigravityPricingEvent(tt.slug, at, 1_000_000, 0, 0, "")
			got := (invocationRules{}).catalogPrice(prices, event, at, eventAttribution{})
			if got.PricedModel != tt.priced || got.ObservedModel != tt.slug {
				t.Fatalf("pricing identified %q as %q (from %q), want %q", tt.slug, got.PricedModel, got.ObservedModel, tt.priced)
			}
			checkPriceAmount(t, got.APIEquivalent, pricingComplete, tt.amount, tt.amount)
		})
	}
}

func TestAntigravityPricingKeepsContextComponentsAndUnknownCounts(t *testing.T) {
	at := pricingTime("2026-11-29T10:00:00Z")
	catalog := selectBillingCatalog([]readPriceRow{{
		model: "gemini-context", price: modelPrice{Provider: "google", Prices: map[string]string{
			"input": "1", "cache_read": "0.1", "output": "5",
			"tier.standard.200000.input": "2", "tier.standard.200000.cache_read": "0.2",
		}},
	}})
	rules := invocationRules{}
	event := antigravityPricingEvent("gemini-context-high", at, 100_000, 150_000, 1_000, "")
	got := rules.catalogPrice(catalog, event, at, eventAttribution{})
	checkPriceAmount(t, got.APIEquivalent, pricingComplete, "0.235000000", "0.235000000")
	if got.ContextTier != "long" || len(got.Components) != 3 || got.Components[0].Quantity != 100_000 ||
		got.Components[1].Kind != "cache_read" || got.Components[1].Quantity != 150_000 {
		t.Fatalf("priced components = %+v", got)
	}
	event.Facts.CachedReadTokens = nil
	event.Facts.ContextInputTokens = nil
	delete(event.Tokens, "cache_read_tokens")
	got = rules.catalogPrice(catalog, event, at, eventAttribution{})
	checkPriceAmount(t, got.APIEquivalent, pricingPartial, "", "0.005000000")
	checkPricingReason(t, got, reasonCounts)
	if len(got.Components) != 1 || got.Components[0].Kind != "output" {
		t.Fatalf("guessed a context-dependent rate: %+v", got.Components)
	}
}

func TestAntigravityPricingUsesOnlyHistoricalChannelAndNoChatGPTPolicy(t *testing.T) {
	at := pricingTime("2026-11-30T10:00:00Z")
	service := New(openPricingTestStore(t, t.TempDir()), "")
	read, err := service.openPricingRead(context.Background(), at)
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()

	event := antigravityPricingEvent("gpt-6.1-sol-high", at, 250_000, 50_000, 0, "personal_subscription")
	event.Facts.ExecutedTier = "fast"
	event.Facts.Pricing.ChatGPT = true
	foreignRoute := eventAttribution{provider: "relay", quality: "exact", multiplier: "3", spendEligible: true}
	got := read.evaluate(event, at, foreignRoute)
	checkPriceAmount(t, got.APIEquivalent, pricingComplete, "1.010000000", "1.010000000")
	if got.Subscription.Channel != "personal_subscription" || got.Subscription.Status != "included" ||
		got.Subscription.PolicyID != "" || got.Subscription.SpeedPolicy != nil || got.Subscription.SubscriptionLongContext != "unknown" {
		t.Fatalf("subscription pricing = %+v", got.Subscription)
	}
	call := quotaCall(got, at, unattributedPricingRoute())
	if call.Pool != "" || call.Eligibility != quota.EligibilityIncluded || !call.PriceComplete {
		t.Fatalf("call = %+v", call)
	}

	event.Facts.Pricing.Channel = "api_key"
	got = read.evaluate(event, at, foreignRoute)
	if got.Subscription.Channel != "api_key" || got.Subscription.Status != "metered" ||
		quotaCall(got, at, unattributedPricingRoute()).Eligibility != quota.EligibilityExcluded {
		t.Fatalf("historical API key pricing = %+v", got.Subscription)
	}
	event.Facts.ObservedAt = at.Add(time.Minute).Format(time.RFC3339Nano)
	got = read.evaluate(event, at, foreignRoute)
	// Evidence that is not bound to the call proves no API key, so the call
	// keeps the native sign-in's subscription.
	if got.Subscription.Channel != "personal_subscription" || got.Subscription.Status != "included" || got.APIEquivalent.Amount == nil {
		t.Fatalf("unbound evidence changed the default channel: %+v", got)
	}
	event.Facts.Pricing = nil
	if got = read.evaluate(event, at, eventAttribution{}); got.Subscription.Channel != "personal_subscription" ||
		quotaCall(got, at, antigravityOfficialRoute()).Eligibility != quota.EligibilityIncluded {
		t.Fatalf("a call without channel evidence = %+v", got.Subscription)
	}
}

// Antigravity runs on its native sign-in, which the built-in official provider
// stands for, as it does for the other clients.
func TestAntigravityEventsAreAttributedToTheOfficialProvider(t *testing.T) {
	var event storedEvent
	event.Client = ingest.Antigravity
	attribution, err := readPriceResolver{}.priceForEvent(event)
	if err != nil {
		t.Fatal(err)
	}
	if attribution.provider != "official" || attribution.quality != "exact" || attribution.reason != attributionReasonEffectiveRoute || !attribution.spendEligible {
		t.Fatalf("antigravity attribution = %+v", attribution)
	}
}

func TestAntigravityRound10PricingDocsIncludeReasoningSuffix(t *testing.T) {
	for _, doc := range []struct {
		path, list string
	}{
		{"../../docs/specs/cli-design.md", "(`-low`, `-medium`, `-high`, `-xhigh`, `-max`, `-thinking`)"},
		{"../../docs/archive/topics/antigravity-support/architecture.md", "`-low`、`-medium`、`-high`、`-xhigh`、`-max`、`-thinking`"},
	} {
		t.Run(filepath.Base(doc.path), func(t *testing.T) {
			data, err := os.ReadFile(doc.path)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), doc.list) {
				t.Fatalf("%s omits a supported Antigravity pricing suffix from its pricing list", doc.path)
			}
		})
	}
}
