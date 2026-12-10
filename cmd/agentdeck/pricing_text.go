package main

import (
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/kitdine/agent-deck/internal/output"
	"github.com/kitdine/agent-deck/internal/usage"
)

func costText(currency, amount string, symbol bool) string {
	money, ok := new(big.Rat).SetString(amount)
	if !ok {
		return "Unavailable"
	}
	if currency == "USD" && money.Sign() > 0 && money.Cmp(big.NewRat(1, 100)) < 0 {
		return "<$0.01"
	}
	if currency == "USD" && symbol {
		return "$" + money.FloatString(2)
	}
	return currency + " " + money.FloatString(2)
}

func apiReportText(p *usage.PricingReport) (string, string) {
	status, currency, amount := p.DisplayAPI()
	if status == "unavailable" {
		return "Unavailable", status
	}
	value := costText(currency, amount, false)
	if status == "partial" {
		value = "≈" + value
	}
	return value, status
}

func titlePricing(raw string) string {
	if raw == "" {
		return "Unknown"
	}
	return statsTitle(strings.ReplaceAll(raw, "_", " "))
}

type priceTextField struct{ label, value string }

// modelNotRecordedText stands for usage a client wrote without naming a model.
// It is short enough for the 80-column model coverage name column.
const modelNotRecordedText = "(no model)"

// shownModelName is the name a text surface prints for a model row: the
// recorded name, or the stand-in when the client recorded none.
func shownModelName(name string) string {
	if name == "" {
		return modelNotRecordedText
	}
	return name
}

func unpricedModelText(models []string) string {
	names := make([]string, len(models))
	for i, model := range models {
		names[i] = strings.TrimSpace(output.SanitizeTerminalCell(model))
	}
	return strings.Join(names, ", ")
}

func requestPricingFields(p *usage.PricingReport, details bool) []priceTextField {
	cost, _ := apiReportText(p)
	fields := []priceTextField{{"COST", cost}}
	if len(p.UnpricedModels) > 0 {
		fields = append(fields, priceTextField{"UNPRICED", unpricedModelText(p.UnpricedModels)})
	}
	if !details {
		return fields
	}
	if p.ObservedModel != "" {
		fields = append(fields, priceTextField{"OBSERVED MODEL", p.ObservedModel})
	}
	if p.PricedModel != "" {
		fields = append(fields, priceTextField{"PRICED MODEL", p.PricedModel})
	}
	if p.ExecutedTier != "" {
		fields = append(fields, priceTextField{"EXECUTED TIER", titlePricing(p.ExecutedTier)}, priceTextField{"CONTEXT TIER", titlePricing(p.ContextTier)})
	}
	if p.RequestedTier != "" {
		fields = append(fields, priceTextField{"REQUESTED TIER", titlePricing(p.RequestedTier)})
	}
	if p.Subscription != nil {
		billing := map[string]string{"api_key": "Official API key", "third_party": "Third-party route", "enterprise_usd": "Enterprise USD", "personal_subscription": "Personal subscription"}[p.Subscription.Channel]
		if billing == "" {
			billing = "Unverified"
		}
		if p.Attribution != "" {
			billing += " · " + titlePricing(p.Attribution) + " attribution"
		}
		fields = append(fields, priceTextField{"BILLING PATH", billing})
		status := titlePricing(p.Subscription.Status)
		if p.Subscription.Status == "free_activity" {
			status = "Auto-review · No extra charge · No quota used"
		} else if p.Subscription.SubscriptionLongContext == "exempt" {
			status += " · No subscription long-context surcharge"
		}
		if p.Subscription.PolicyID != "" {
			status += " · " + p.Subscription.PolicyID
		}
		fields = append(fields, priceTextField{"PLAN STATUS", status})
	}
	for _, component := range p.Components {
		fields = append(fields, priceTextField{strings.ToUpper(titlePricing(component.Kind)), pricingComponentText(component)})
	}
	for _, source := range p.Sources {
		fields = append(fields, priceTextField{"PRICE RULE", pricingSourceText(source.RuleID, source.SourceURL, source.EffectiveFrom, source.EffectiveUntil)})
	}
	return fields
}

func pricingComponentText(c usage.PricingComponent) string {
	text := fmt.Sprint(c.Quantity)
	if c.Rate != nil {
		text += " × " + *c.Rate
		if c.Unit == "token" || c.Unit == usage.PriceRuleUSDPerMillion {
			text += " / 1M"
		} else {
			text += " " + c.Unit
		}
	}
	if c.Amount != nil {
		text += " = " + costText(c.Currency, *c.Amount, false)
	}
	if c.Modifier != nil {
		text += " · multiplier " + c.Modifier.Multiplier + " · " + c.Modifier.RuleID + " · " + c.Modifier.SourceURL
	}
	if c.Treatment != nil {
		text += " · " + c.Treatment.ID + " · " + c.Treatment.RuleID + " · " + c.Treatment.SourceURL
	}
	return text + " · " + pricingSourceText(c.RuleID, c.SourceURL, c.EffectiveFrom, c.EffectiveUntil)
}

func pricingSourceText(id, source string, from, to *usage.PriceRuleBoundary) string {
	parts := []string{id}
	if from != nil {
		parts = append(parts, "from "+pricingBoundaryText(*from))
	}
	if to != nil {
		parts = append(parts, "until "+pricingBoundaryText(*to)+" (exclusive)")
	}
	if source != "" {
		parts = append(parts, source)
	}
	return strings.Join(parts, " · ")
}

func pricingBoundaryText(b usage.PriceRuleBoundary) string {
	out := b.Value + " (" + b.Precision
	if b.TimeZone != "" {
		out += ", " + b.TimeZone
	}
	return out + ")"
}

func priceTariffText(t usage.PriceTariff) string {
	s := t.Selector
	conditions := []string{s.Channel, s.ServiceTier}
	if s.Context != nil {
		conditions = append(conditions, fmt.Sprintf("%s %s %d · %s", s.Context.Axis, s.Context.Comparison, s.Context.Tokens, s.Context.Mode))
	}
	conditions = append(conditions, s.Activity, s.Eligibility)
	var values []string
	for kind, rate := range t.Rates {
		values = append(values, kind+" "+rate)
	}
	sort.Strings(values)
	if len(values) > 0 {
		conditions = append(conditions, strings.Join(values, ", ")+" "+t.Currency+" / 1M tokens")
	}
	if t.Policy != nil {
		conditions = append(conditions, t.Policy.ID, t.Policy.Multiplier)
	}
	if t.AliasTo != "" {
		conditions = append(conditions, "alias to "+t.AliasTo)
	}
	conditions = append(conditions, t.Applicability, pricingSourceText(t.ID, t.Source.URL, &t.Validity.From, t.Validity.To))
	text := conditions[:0]
	for _, field := range conditions {
		if field != "" {
			text = append(text, field)
		}
	}
	return strings.Join(text, " · ")
}

func compactAPICost(p *usage.PricingReport) string {
	status, currency, amount := p.DisplayAPI()
	if status == "unavailable" {
		return "unavailable"
	}
	value := costText(currency, amount, true)
	if status == "partial" {
		value = "≈" + value
	}
	return value
}

func statsReportedPeak(peak *usage.StatsPeak) string {
	if peak.Value != nil {
		return costText("USD", *peak.Value, true)
	}
	return "≈" + costText("USD", peak.KnownValue, true)
}

func statsAPIComparable(report usage.StatsReport) bool {
	return report.APIPeak != nil
}

func statsDimensionShare(item usage.StatsDimension, metric string) (float64, bool) {
	if item.Pricing != nil && strings.EqualFold(metric, "cost") {
		if item.APIShare == nil {
			return 0, false
		}
		share, err := strconv.ParseFloat(*item.APIShare, 64)
		return share, err == nil
	}
	share, err := strconv.ParseFloat(item.KnownShare, 64)
	return share, err == nil && (!strings.EqualFold(metric, "cost") || knownCostAvailable(item.MetricValue, item.KnownMetricValue, item.Coverage))
}

func statsDimensionCost(item usage.StatsDimension) string {
	if item.Pricing != nil {
		return compactAPICost(item.Pricing)
	}
	return compactCost(item.ProviderCost, item.KnownProviderCost, knownCostAvailable(item.ProviderCost, item.KnownProviderCost, item.Coverage))
}

func statsBucketCost(item usage.StatsBucket) string {
	if item.Pricing != nil {
		return compactAPICost(item.Pricing)
	}
	return compactCost(item.MetricValue, item.KnownMetricValue, knownCostAvailable(item.MetricValue, item.KnownMetricValue, item.Coverage))
}

func statsBucketMagnitude(item usage.StatsBucket, report usage.StatsReport) float64 {
	if report.Metric == "cost" && item.Pricing != nil {
		if !statsAPIComparable(report) {
			return float64(item.Tokens)
		}
		_, _, amount := item.Pricing.DisplayAPI()
		value, _ := strconv.ParseFloat(amount, 64)
		return value
	}
	return statsBucketMetric(item, report.Metric)
}

func statsActivityMagnitude(item usage.StatsActivity, report usage.StatsReport) float64 {
	raw := item.KnownMetricValue
	if report.Metric == "cost" && report.Totals.Pricing != nil {
		if !statsAPIComparable(report) {
			return float64(item.Tokens)
		}
		_, _, raw = item.Pricing.DisplayAPI()
	}
	value, _ := strconv.ParseFloat(raw, 64)
	return value
}
