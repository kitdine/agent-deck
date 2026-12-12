package usage

import (
	"errors"
	"math/big"
	"slices"
	"strings"
	"time"
)

const ActivityCoverageUnavailable = reasonCoverage

// PricingReport is the additive reporting projection. Its amounts are
// independent of every legacy cost and coverage field.
type PricingReport struct {
	Version          int                  `json:"version"`
	RuleSet          string               `json:"rule_set"`
	Cost             *PricingAmount       `json:"cost,omitempty"`
	UnpricedModels   []string             `json:"unpriced_models,omitempty"`
	APIEquivalent    PricingAmount        `json:"api_equivalent"`
	ProviderEstimate *PricingAmount       `json:"provider_estimate"`
	Reference        *PricingReference    `json:"reference"`
	Reasons          []string             `json:"reasons"`
	ReferenceDetails []PricingReference   `json:"reference_details,omitempty"`
	Sources          []PricingRuleSource  `json:"sources,omitempty"`
	ObservedModel    string               `json:"observed_model,omitempty"`
	PricedModel      string               `json:"priced_model,omitempty"`
	RequestedTier    string               `json:"requested_tier,omitempty"`
	ExecutedTier     string               `json:"executed_tier,omitempty"`
	ContextTier      string               `json:"context_tier,omitempty"`
	Components       []PricingComponent   `json:"components,omitempty"`
	Subscription     *PricingSubscription `json:"subscription,omitempty"`
	Attribution      string               `json:"attribution,omitempty"`
}

type PricingRuleSource struct {
	RuleID         string             `json:"rule_id"`
	SourceURL      string             `json:"source_url"`
	EffectiveFrom  *PriceRuleBoundary `json:"effective_from,omitempty"`
	EffectiveUntil *PriceRuleBoundary `json:"effective_until,omitempty"`
}

func invocationReport(p InvocationPricing, attribution eventAttribution) *PricingReport {
	r := &PricingReport{
		Version: p.Version, RuleSet: p.RuleSet, APIEquivalent: p.APIEquivalent,
		Reasons:       append([]string{}, p.Reasons...),
		ObservedModel: p.ObservedModel, PricedModel: p.PricedModel, RequestedTier: p.RequestedTier,
		ExecutedTier: p.ExecutedTier, ContextTier: p.ContextTier, Components: p.Components,
		Subscription: &p.Subscription, Attribution: attribution.quality,
	}
	r.APIEquivalent.value = nil
	r.setCost(p)
	return r
}

// In a group, compare only complete amounts sharing the same currency.
func (p *PricingReport) CompleteAPI() (currency, amount string, ok bool) {
	if p == nil || p.APIEquivalent.Status != pricingComplete || p.APIEquivalent.Amount == nil {
		return "", "", false
	}
	return p.APIEquivalent.Currency, *p.APIEquivalent.Amount, true
}

// DisplayAPI returns the single reported cost and its display status.
func (p *PricingReport) DisplayAPI() (status, currency, amount string) {
	if currency, amount, ok := p.CompleteAPI(); ok {
		return pricingComplete, currency, amount
	}
	if p != nil && p.APIEquivalent.KnownAmount != nil {
		return pricingPartial, p.APIEquivalent.Currency, *p.APIEquivalent.KnownAmount
	}
	return pricingUnavailable, "", ""
}

func (r *PricingReport) setCost(p InvocationPricing) {
	r.Cost = &r.APIEquivalent
	if p.APIEquivalent.Status != pricingComplete && p.ObservedModel != "" {
		r.UnpricedModels = []string{p.ObservedModel}
	}
}

type pricingAmountFold struct {
	currency        string
	conflict        bool
	known, complete int
	sum             big.Rat
}

var zeroPricingAmount big.Rat

func knownPricingAmount(amount *PricingAmount) *big.Rat {
	if amount != nil {
		if amount.value != nil {
			return amount.value
		}
		if amount.KnownAmount != nil {
			if value, err := decimal(*amount.KnownAmount); err == nil {
				return value
			}
		}
	}
	return &zeroPricingAmount
}

func (f *pricingAmountFold) add(value *PricingAmount) {
	if value == nil {
		return
	}
	raw := value.KnownAmount
	if value.Status == pricingComplete && value.Amount != nil {
		raw = value.Amount
		f.complete++
	}
	if raw == nil {
		return
	}
	if f.currency == "" {
		f.currency = value.Currency
	}
	if value.Currency != f.currency {
		f.conflict = true
		return
	}
	if value.value != nil {
		f.known++
		f.sum.Add(&f.sum, value.value)
	} else if amount, err := decimal(*raw); err == nil {
		f.known++
		f.sum.Add(&f.sum, amount)
	}
}

func (f *pricingAmountFold) result(events int) PricingAmount {
	if events == 0 {
		zero := "0.000000000"
		return PricingAmount{Currency: pricingCurrency, Status: pricingComplete, Amount: &zero, KnownAmount: &zero}
	}
	value := PricingAmount{Currency: pricingCurrency, Status: pricingUnavailable}
	if f.known == 0 || f.conflict {
		return value
	}
	value.Currency = f.currency
	known := exactPrice(&f.sum, 9)
	value.KnownAmount = &known
	value.Status = pricingPartial
	if f.known == events && f.complete == events {
		value.Status = pricingComplete
		value.Amount = &known
	}
	return value
}

type pricingReportFold struct {
	events         int
	api            pricingAmountFold
	reasons        map[string]struct{}
	sources        map[string]PricingRuleSource
	unpricedModels map[string]struct{}
}

func (f *pricingReportFold) add(priced *PricingReport) {
	f.events++
	f.api.add(&priced.APIEquivalent)
	if len(priced.UnpricedModels) > 0 && f.unpricedModels == nil {
		f.unpricedModels = make(map[string]struct{}, len(priced.UnpricedModels))
	}
	for _, model := range priced.UnpricedModels {
		f.unpricedModels[model] = struct{}{}
	}
	if len(priced.Reasons) > 0 && f.reasons == nil {
		f.reasons = make(map[string]struct{}, len(priced.Reasons))
	}
	for _, reason := range priced.Reasons {
		f.reasons[reason] = struct{}{}
	}
	for _, source := range priced.Sources {
		if f.sources == nil {
			f.sources = map[string]PricingRuleSource{}
		}
		f.sources[pricingSourceKey(source)] = source
	}
}

func (f *pricingReportFold) merge(other *pricingReportFold) {
	f.events += other.events
	f.api.conflict = f.api.conflict || other.api.conflict
	f.api.complete += other.api.complete
	if other.api.known > 0 {
		if f.api.currency == "" {
			f.api.currency = other.api.currency
		}
		if f.api.currency != other.api.currency {
			f.api.conflict = true
		} else {
			f.api.known += other.api.known
			f.api.sum.Add(&f.api.sum, &other.api.sum)
		}
	}
	for name := range other.unpricedModels {
		if f.unpricedModels == nil {
			f.unpricedModels = map[string]struct{}{}
		}
		f.unpricedModels[name] = struct{}{}
	}
	for reason := range other.reasons {
		if f.reasons == nil {
			f.reasons = map[string]struct{}{}
		}
		f.reasons[reason] = struct{}{}
	}
	for key, source := range other.sources {
		if f.sources == nil {
			f.sources = map[string]PricingRuleSource{}
		}
		f.sources[key] = source
	}
}

func (f *pricingReportFold) result(ruleSet string) *PricingReport {
	out := &PricingReport{Version: RequestPricingVersion, RuleSet: ruleSet, APIEquivalent: f.api.result(f.events), Reasons: []string{}}
	out.Cost = &out.APIEquivalent
	if f.events == 0 {
		return out
	}
	for model := range f.unpricedModels {
		out.UnpricedModels = append(out.UnpricedModels, model)
	}
	slices.Sort(out.UnpricedModels)
	for reason := range f.reasons {
		out.Reasons = append(out.Reasons, reason)
	}
	slices.Sort(out.Reasons)
	out.Reasons = slices.Compact(out.Reasons)
	for _, source := range f.sources {
		out.Sources = append(out.Sources, source)
	}
	slices.SortFunc(out.Sources, func(a, b PricingRuleSource) int {
		return strings.Compare(pricingSourceKey(a), pricingSourceKey(b))
	})
	return out
}

func pricingContribution(p InvocationPricing) *PricingReport {
	out := &PricingReport{
		Version: p.Version, RuleSet: p.RuleSet, APIEquivalent: p.APIEquivalent,
		Reasons: append([]string{}, p.Reasons...), ExecutedTier: p.ExecutedTier,
	}
	out.setCost(p)
	out.Sources = pricingSources(p.Components)
	return out
}

func pricingSourceKey(source PricingRuleSource) string {
	boundary := func(value *PriceRuleBoundary) string {
		if value == nil {
			return ""
		}
		return strings.Join([]string{value.Value, value.Precision, value.TimeZone}, "\x00")
	}
	return strings.Join([]string{source.RuleID, source.SourceURL, boundary(source.EffectiveFrom), boundary(source.EffectiveUntil)}, "\x00")
}

func pricingSources(components []PricingComponent) []PricingRuleSource {
	var sources []PricingRuleSource
	for _, c := range components {
		if c.RuleID != "" && c.SourceURL != "" {
			sources = append(sources, PricingRuleSource{
				RuleID: c.RuleID, SourceURL: c.SourceURL, EffectiveFrom: c.EffectiveFrom, EffectiveUntil: c.EffectiveUntil,
			})
		}
	}
	return sources
}

func legacyPricingError(p InvocationPricing) error {
	if p.LegacyError != "" {
		return errors.New(p.LegacyError)
	}
	return nil
}

func costComparable(total, part pricingAmountFold) bool {
	return total.known > 0 && !total.conflict && total.sum.Sign() > 0 &&
		part.known > 0 && !part.conflict && total.currency == part.currency
}

func statsReportOrder(left, right StatsDimension, metric string, total *PricingReport) (*big.Rat, *big.Rat) {
	if metric == "cost" {
		if status, _, _ := total.DisplayAPI(); status != pricingUnavailable {
			_, _, leftCost := left.Pricing.DisplayAPI()
			_, _, rightCost := right.Pricing.DisplayAPI()
			return statsKnownMetricRat(leftCost), statsKnownMetricRat(rightCost)
		}
		return big.NewRat(left.Tokens, 1), big.NewRat(right.Tokens, 1)
	}
	return statsKnownMetricRat(left.KnownMetricValue), statsKnownMetricRat(right.KnownMetricValue)
}

// As-of references can change during a UTC day at any warranted tariff
// boundary. A partition or publication is reusable only within this window.
func (r invocationRules) presentationWindow() presentationPricingWindow {
	day := r.cutoff.UTC().Truncate(24 * time.Hour)
	out := presentationPricingWindow{RuleSet: r.digest, Start: day, End: day.AddDate(0, 0, 1)}
	for _, rules := range r.models {
		for _, rule := range rules {
			for _, boundary := range []time.Time{rule.earliest, rule.start, rule.end, rule.latestEnd} {
				if boundary.After(r.cutoff) && boundary.Before(out.End) {
					out.End = boundary
				} else if !boundary.After(r.cutoff) && boundary.After(out.Start) {
					out.Start = boundary
				}
			}
		}
	}
	return out
}
