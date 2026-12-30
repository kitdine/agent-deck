package usage

import (
	"cmp"
	"encoding/json"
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
	Version          int                    `json:"version"`
	RuleSet          string                 `json:"rule_set"`
	Cost             *PricingAmount         `json:"cost,omitempty"`
	UnpricedModels   []string               `json:"unpriced_models,omitempty"`
	APIEquivalent    PricingAmount          `json:"api_equivalent"`
	ProviderEstimate *PricingAmount         `json:"provider_estimate"`
	Reference        *PricingReference      `json:"reference"`
	Reasons          []string               `json:"reasons"`
	ReferenceDetails []PricingReference     `json:"reference_details,omitempty"`
	Sources          []PricingRuleSource    `json:"sources,omitempty"`
	ObservedModel    string                 `json:"observed_model,omitempty"`
	PricedModel      string                 `json:"priced_model,omitempty"`
	RequestedTier    string                 `json:"requested_tier,omitempty"`
	ExecutedTier     string                 `json:"executed_tier,omitempty"`
	ContextTier      string                 `json:"context_tier,omitempty"`
	Components       []PricingComponent     `json:"components,omitempty"`
	Subscription     *PricingSubscription   `json:"subscription,omitempty"`
	Attribution      string                 `json:"attribution,omitempty"`
	ModelResolution  *ModelResolutionReport `json:"model_resolution,omitempty"`
}

type ModelResolutionReport struct {
	State            string                     `json:"state"`
	EvidenceClass    string                     `json:"evidence_class"`
	ObservedModel    string                     `json:"observed_model"`
	ResolvedModel    *string                    `json:"resolved_model"`
	RateMissing      *bool                      `json:"rate_missing,omitempty"`
	RuleID           *string                    `json:"rule_id"`
	EffectiveFrom    *string                    `json:"effective_from"`
	EffectiveUntil   *string                    `json:"effective_until"`
	Route            ModelResolutionRouteReport `json:"route"`
	Scope            *ModelIdentityScope        `json:"scope,omitempty"`
	UnprovenDetail   string                     `json:"unproven_detail,omitempty"`
	Sources          []IdentityEvidenceSource   `json:"sources,omitempty"`
	PublicStatements []ModelIdentityStatement   `json:"public_statements,omitempty"`
}

type ModelResolutionRouteReport struct {
	Endpoint    *string `json:"endpoint"`
	Channel     *string `json:"channel"`
	Attribution string  `json:"attribution"`
}

// IdentityEvidenceSource identifies the fixed evidence revision for a mapping.
type IdentityEvidenceSource struct {
	URL        string `json:"url"`
	Revision   string `json:"revision"`
	VerifiedOn string `json:"verified_on"`
	Kind       string `json:"kind"`
}

func identityEvidenceSources(sources []ModelIdentitySource) []IdentityEvidenceSource {
	out := make([]IdentityEvidenceSource, 0, len(sources))
	for _, source := range sources {
		out = append(out, IdentityEvidenceSource{URL: source.URL, Revision: source.Revision, VerifiedOn: source.VerifiedOn, Kind: source.Kind})
	}
	return out
}

func identityOptionalText(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func modelResolutionReport(m *ModelResolution) *ModelResolutionReport {
	if m == nil {
		return nil
	}
	out := &ModelResolutionReport{
		State: m.State, EvidenceClass: m.EvidenceClass, ObservedModel: m.ObservedModel,
		ResolvedModel: identityOptionalText(m.ResolvedModel), RuleID: identityOptionalText(m.RuleID),
		EffectiveFrom: identityOptionalText(m.EffectiveFrom), EffectiveUntil: identityOptionalText(m.EffectiveUntil),
		Scope: m.Scope, UnprovenDetail: m.UnprovenDetail, Sources: identityEvidenceSources(m.Sources), PublicStatements: m.PublicStatements,
		Route: ModelResolutionRouteReport{Endpoint: identityOptionalText(m.Route.Endpoint), Channel: identityOptionalText(m.Route.Channel), Attribution: m.Route.Attribution},
	}
	if m.State == resolutionConfirmedAlias || m.State == resolutionResponseFact {
		out.RateMissing = &m.RateMissing
	}
	return out
}

// An unresolved identity explicitly has no priced model. Reports without
// identity evidence retain the existing omission of a missing priced model.
func (p PricingReport) MarshalJSON() ([]byte, error) {
	type report PricingReport
	if p.ModelResolution == nil || p.PricedModel != "" {
		return json.Marshal(report(p))
	}
	return json.Marshal(struct {
		report
		PricedModel *string `json:"priced_model"`
	}{report: report(p)})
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
		ModelResolution: modelResolutionReport(p.ModelResolution),
	}
	if m := p.ModelResolution; m != nil && m.State == resolutionConfirmedAlias {
		for _, source := range m.Sources {
			if source.Kind == modelIdentitySourceVendorDated {
				r.Sources = []PricingRuleSource{{RuleID: m.RuleID, SourceURL: source.URL}}
				break
			}
		}
	}
	r.APIEquivalent.value = nil
	r.setCost(p)
	return r
}

type MappedModel struct {
	Client           string              `json:"client"`
	ProviderID       string              `json:"provider_id,omitempty"`
	Model            string              `json:"model"`
	EvidenceClass    string              `json:"evidence_class"`
	ResolvedModel    string              `json:"resolved_model"`
	RuleID           *string             `json:"rule_id"`
	EffectiveFrom    *string             `json:"effective_from"`
	EffectiveUntil   *string             `json:"effective_until"`
	Scope            *ModelIdentityScope `json:"scope"`
	Calls            int64               `json:"calls"`
	PricedCalls      int64               `json:"priced_calls"`
	RateMissingCalls int64               `json:"rate_missing_calls"`
}

type reportModelKey struct{ client, model, provider string }
type mappingGroupKey struct {
	reportModelKey
	ruleID, responseModel string
}

// identityReportFold counts the invocations admitted by each report. Legacy
// missing components cover the whole row; remaining reasons only cover calls
// that belong to no mapping group.
type identityReportFold struct {
	groups   map[mappingGroupKey]MappedModel
	unpriced map[reportModelKey]StatsUnpricedModel
}

func (f *identityReportFold) add(p InvocationPricing) {
	f.addProjection(reportModelKey{p.Client, p.ObservedModel, p.ProviderID}, mappedInvocation(p), p.Legacy.Unpriced, p.Reasons)
}

// mappedInvocation retains only the group and count data needed to aggregate
// an invocation. The projected event cache needs neither its route nor sources.
func mappedInvocation(p InvocationPricing) *MappedModel {
	m := p.ModelResolution
	if m == nil || (m.State != resolutionConfirmedAlias && m.State != resolutionResponseFact) {
		return nil
	}
	group := &MappedModel{Client: p.Client, Model: p.ObservedModel, ProviderID: p.ProviderID, EvidenceClass: m.EvidenceClass, ResolvedModel: m.ResolvedModel,
		RuleID: identityOptionalText(m.RuleID), EffectiveFrom: identityOptionalText(m.EffectiveFrom),
		EffectiveUntil: identityOptionalText(m.EffectiveUntil), Scope: m.Scope, Calls: 1}
	if p.APIEquivalent.Status == pricingComplete {
		group.PricedCalls = 1
	} else if m.RateMissing {
		group.RateMissingCalls = 1
	}
	return group
}

func (f *identityReportFold) addProjection(key reportModelKey, mapping *MappedModel, components, reasons []string) {
	if mapping != nil {
		f.addMapping(key, *mapping)
	}
	if len(components) == 0 {
		return
	}
	if f.unpriced == nil {
		f.unpriced = make(map[reportModelKey]StatsUnpricedModel)
	}
	row, exists := f.unpriced[key]
	if !exists {
		row = StatsUnpricedModel{Client: key.client, Model: key.model, ProviderID: key.provider, UnmappedReasons: []string{}}
	}
	for _, component := range components {
		if !slices.Contains(row.Components, component) {
			row.Components = append(row.Components, component)
		}
	}
	if mapping == nil {
		row.UnmappedUnpricedCalls++
		if key.model != "" {
			for _, reason := range reasons {
				if !slices.Contains(row.UnmappedReasons, reason) {
					row.UnmappedReasons = append(row.UnmappedReasons, reason)
				}
			}
		}
	}
	f.unpriced[key] = row
}

func (f *identityReportFold) addMapping(model reportModelKey, mapping MappedModel) {
	if f.groups == nil {
		f.groups = make(map[mappingGroupKey]MappedModel)
	}
	key := mappingGroupKey{reportModelKey: model}
	if mapping.RuleID != nil {
		key.ruleID = *mapping.RuleID
	} else {
		key.responseModel = mapping.ResolvedModel
	}
	if existing, found := f.groups[key]; found {
		mapping.Calls += existing.Calls
		mapping.PricedCalls += existing.PricedCalls
		mapping.RateMissingCalls += existing.RateMissingCalls
	}
	f.groups[key] = mapping
}

func (f *identityReportFold) result() ([]MappedModel, []StatsUnpricedModel) {
	mapped := make([]MappedModel, 0, len(f.groups))
	for _, group := range f.groups {
		mapped = append(mapped, group)
	}
	slices.SortFunc(mapped, func(a, b MappedModel) int {
		if order := cmp.Compare(a.Model, b.Model); order != 0 {
			return order
		}
		if a.EffectiveFrom == nil && b.EffectiveFrom != nil {
			return 1
		}
		if a.EffectiveFrom != nil && b.EffectiveFrom == nil {
			return -1
		}
		if a.EffectiveFrom != nil {
			left, _ := time.Parse(time.RFC3339Nano, *a.EffectiveFrom)
			right, _ := time.Parse(time.RFC3339Nano, *b.EffectiveFrom)
			if order := left.Compare(right); order != 0 {
				return order
			}
		}
		return cmp.Or(cmp.Compare(a.ResolvedModel, b.ResolvedModel), cmp.Compare(a.Client, b.Client), cmp.Compare(a.ProviderID, b.ProviderID))
	})
	unpriced := make([]StatsUnpricedModel, 0, len(f.unpriced))
	for _, row := range f.unpriced {
		slices.Sort(row.Components)
		slices.SortFunc(row.UnmappedReasons, func(a, b string) int {
			return cmp.Or(cmp.Compare(unmappedReasonRank(a), unmappedReasonRank(b)), cmp.Compare(a, b))
		})
		unpriced = append(unpriced, row)
	}
	slices.SortFunc(unpriced, func(a, b StatsUnpricedModel) int {
		return cmp.Or(cmp.Compare(a.Client, b.Client), cmp.Compare(a.Model, b.Model), cmp.Compare(a.ProviderID, b.ProviderID))
	})
	return mapped, unpriced
}

func unmappedReasonRank(reason string) int {
	switch reason {
	case reasonExperimental:
		return 0
	case reasonMappingUnproven:
		return 1
	case reasonModel:
		return 2
	default:
		return 3
	}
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
		model := p.ObservedModel
		if p.Client == openCodeUsageClient {
			model = qualifiedOpenCodeModel(p.ProviderID, model)
		}
		r.UnpricedModels = []string{model}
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
