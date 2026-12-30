package usage

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// PricingPresentation serves the application. The Widget also reads the compatible fields in PresentationReport.
type PricingPresentation struct {
	Version    int            `json:"version"`
	ValidUntil string         `json:"valid_until"`
	Scopes     []PricingScope `json:"scopes"`
}

type PricingScope struct {
	Client  string              `json:"client"`
	Periods []PricingPeriod     `json:"periods"`
	Daily   []PricingTimeBucket `json:"daily"`
	Hourly  []PricingTimeBucket `json:"hourly"`
	Rhythm  []PricingTimeBucket `json:"rhythm,omitempty"`
}

type PricingPeriod struct {
	Period    string             `json:"period"`
	Pricing   *PricingReport     `json:"pricing"`
	Models    []PricingRow       `json:"models"`
	Providers []PricingRow       `json:"providers"`
	Tiers     []PricingRow       `json:"tiers"`
	Quality   []PricingRow       `json:"quality"`
	Peak      *PricingTimeBucket `json:"peak"`
}

type PricingRow struct {
	Model                 string              `json:"model,omitempty"`
	Cost                  *PricingAmount      `json:"cost"`
	Calls                 int                 `json:"calls"`
	UnpricedReasons       []string            `json:"unpriced_reasons,omitempty"`
	Mappings              []PricingRowMapping `json:"mappings,omitempty"`
	UnmappedUnpricedCalls int64               `json:"unmapped_unpriced_calls,omitempty"`
	UnmappedReasons       []string            `json:"unmapped_reasons,omitempty"`
	Key                   string              `json:"key"`
	Client                string              `json:"client,omitempty"`
	Provider              string              `json:"provider,omitempty"`
	ProviderID            string              `json:"provider_id,omitempty"`
	Tokens                int64               `json:"tokens"`
	Share                 *string             `json:"share"`
	Pricing               *PricingReport      `json:"pricing"`
}

// PresentationMappingGroup is the common mapping projection for a model
// hover and a Widget pricing note. These fields are already resolved in Go.
type PresentationMappingGroup struct {
	EvidenceClass    string              `json:"evidence_class"`
	ResolvedModel    string              `json:"resolved_model"`
	RuleID           *string             `json:"rule_id"`
	EffectiveFrom    *string             `json:"effective_from"`
	Scope            *ModelIdentityScope `json:"scope"`
	Calls            int64               `json:"calls"`
	PricedCalls      int64               `json:"priced_calls"`
	RateMissingCalls int64               `json:"rate_missing_calls"`
}

type PricingRowMapping struct {
	PresentationMappingGroup
	FromDate  *string `json:"from_date"`
	UntilDate *string `json:"until_date"`
}

func mappingProjection(group MappedModel) PresentationMappingGroup {
	return PresentationMappingGroup{EvidenceClass: group.EvidenceClass, ResolvedModel: group.ResolvedModel,
		RuleID: group.RuleID, EffectiveFrom: group.EffectiveFrom, Scope: group.Scope,
		Calls: group.Calls, PricedCalls: group.PricedCalls, RateMissingCalls: group.RateMissingCalls}
}

func mappingDay(instant *string, adjustment time.Duration) *string {
	if instant == nil {
		return nil
	}
	at, err := time.Parse(time.RFC3339Nano, *instant)
	if err != nil {
		return nil
	}
	day := at.UTC().Add(adjustment).Format(time.DateOnly)
	return &day
}

type presentationModelIdentity struct {
	groups   []MappedModel
	unpriced StatsUnpricedModel
}

func presentationModelIdentities(fold *identityReportFold) map[reportModelKey]presentationModelIdentity {
	mapped, unpriced := fold.result()
	rows := make(map[reportModelKey]presentationModelIdentity)
	for _, group := range mapped {
		key := reportModelKey{group.Client, group.Model, group.ProviderID}
		row := rows[key]
		row.groups = append(row.groups, group)
		rows[key] = row
	}
	for _, unpricedRow := range unpriced {
		key := reportModelKey{unpricedRow.Client, unpricedRow.Model, unpricedRow.ProviderID}
		row := rows[key]
		row.unpriced = unpricedRow
		rows[key] = row
	}
	return rows
}

type PricingTimeBucket struct {
	Key     string         `json:"key"`
	Pricing *PricingReport `json:"pricing"`
}

func buildPricingPresentation(clients []string, scopes map[string]*presentationScopeAccumulator, periods []presentationPeriodDefinition, window presentationPricingWindow) *PricingPresentation {
	out := &PricingPresentation{Version: RequestPricingVersion, ValidUntil: window.End.Format(time.RFC3339Nano), Scopes: []PricingScope{}}
	for _, client := range clients {
		value := scopes[client]
		scope := PricingScope{Client: client, Periods: []PricingPeriod{}, Daily: []PricingTimeBucket{}, Hourly: []PricingTimeBucket{}}
		for date, day := range value.daily {
			scope.Daily = append(scope.Daily, PricingTimeBucket{Key: date, Pricing: compactPricing(&day.stats.pricing, window.RuleSet)})
		}
		for hour, value := range value.hourly {
			scope.Hourly = append(scope.Hourly, PricingTimeBucket{Key: strconv.Itoa(hour), Pricing: compactPricing(&value.stats.pricing, window.RuleSet)})
		}
		byKey := func(a, b PricingTimeBucket) int { return strings.Compare(a.Key, b.Key) }
		slices.SortFunc(scope.Daily, byKey)
		slices.SortFunc(scope.Hourly, func(a, b PricingTimeBucket) int {
			left, _ := strconv.Atoi(a.Key)
			right, _ := strconv.Atoi(b.Key)
			return left - right
		})
		if client == "all" {
			for cell := range 7 * 24 {
				if bucket := value.rhythm[[2]int{cell / 24, cell % 24}]; bucket != nil {
					scope.Rhythm = append(scope.Rhythm, PricingTimeBucket{Key: strconv.Itoa(cell), Pricing: compactPricing(&bucket.stats.pricing, window.RuleSet)})
				}
			}
		}
		for _, period := range periods {
			scope.Periods = append(scope.Periods, buildPricingPeriod(value, scope, period, window.RuleSet))
		}
		out.Scopes = append(out.Scopes, scope)
	}
	return out
}

func buildPricingPeriod(value *presentationScopeAccumulator, scope PricingScope, period presentationPeriodDefinition, ruleSet string) PricingPeriod {
	p := value.periods[period.name]
	total := &p.total.stats.pricing
	out := PricingPeriod{Period: period.name, Pricing: total.result(ruleSet), Models: []PricingRow{}, Tiers: []PricingRow{}, Providers: []PricingRow{}, Quality: []PricingRow{}}
	identities := presentationModelIdentities(&p.identities)
	for key, model := range p.models {
		row := pricingRow(key.model, key.client, "", model.stats, total, ruleSet)
		row.Model, row.ProviderID = key.model, key.provider
		identity := identities[key]
		row.UnmappedUnpricedCalls, row.UnmappedReasons = identity.unpriced.UnmappedUnpricedCalls, identity.unpriced.UnmappedReasons
		for _, group := range identity.groups {
			row.Mappings = append(row.Mappings, PricingRowMapping{PresentationMappingGroup: mappingProjection(group),
				FromDate: mappingDay(group.EffectiveFrom, 0), UntilDate: mappingDay(group.EffectiveUntil, -time.Nanosecond)})
		}
		out.Models = append(out.Models, row)
	}
	for key, tier := range p.tiers {
		out.Tiers = append(out.Tiers, pricingRow(key, "", "", tier, total, ruleSet))
	}
	for key, provider := range p.providers {
		client, name := cmp.Or(key[0], scope.Client), key[1]
		row := pricingRow(name, client, name, provider, total, ruleSet)
		if key[0] == openCodeUsageClient {
			row.ProviderID = name
		}
		out.Providers = append(out.Providers, row)
	}
	byProvider := value.quality[period.name]
	providers := make([]string, 0, len(byProvider)+1)
	providers = append(providers, "")
	for provider := range byProvider {
		if provider != "" {
			providers = append(providers, provider)
		}
	}
	for _, provider := range providers {
		for _, key := range []string{"determinable", "inferred", "unattributed"} {
			tier := byProvider[provider][key]
			if tier == nil {
				pricing := (&pricingReportFold{}).result(ruleSet)
				out.Quality = append(out.Quality, PricingRow{Key: key, Provider: provider, Pricing: pricing, Cost: pricing.Cost})
				continue
			}
			out.Quality = append(out.Quality, pricingRow(key, "", provider, tier.stats, total, ruleSet))
		}
	}
	order := func(a, b PricingRow) int {
		if costComparable(total.api, total.api) {
			_, _, aa := a.Pricing.DisplayAPI()
			_, _, bb := b.Pricing.DisplayAPI()
			if cmp := statsKnownMetricRat(bb).Cmp(statsKnownMetricRat(aa)); cmp != 0 {
				return cmp
			}
		}
		if a.Tokens > b.Tokens {
			return -1
		}
		if a.Tokens < b.Tokens {
			return 1
		}
		return cmp.Or(cmp.Compare(a.Client, b.Client), cmp.Compare(a.Key, b.Key), cmp.Compare(a.ProviderID, b.ProviderID))
	}
	slices.SortFunc(out.Models, order)
	slices.SortFunc(out.Tiers, order)
	slices.SortFunc(out.Providers, order)
	slices.SortFunc(out.Quality, func(a, b PricingRow) int {
		if a.Provider != b.Provider {
			return strings.Compare(a.Provider, b.Provider)
		}
		return order(a, b)
	})
	if status, _, _ := out.Pricing.DisplayAPI(); status == pricingUnavailable {
		return out
	}
	buckets := scope.Daily
	start := period.start.Format("2006-01-02")
	if period.name == "today" {
		buckets, start = scope.Hourly, ""
	}
	for _, candidate := range buckets {
		if candidate.Key < start {
			continue
		}
		status, currency, amount := candidate.Pricing.DisplayAPI()
		if status == pricingUnavailable || currency != out.Pricing.APIEquivalent.Currency {
			continue
		}
		if out.Peak != nil {
			_, _, previous := out.Peak.Pricing.DisplayAPI()
			if statsKnownMetricRat(amount).Cmp(statsKnownMetricRat(previous)) <= 0 {
				continue
			}
		}
		out.Peak = &candidate
	}
	return out
}

func pricingRow(key, client, provider string, part *statsAccumulator, total *pricingReportFold, ruleSet string) PricingRow {
	pricing := compactPricing(&part.pricing, ruleSet)
	row := PricingRow{Key: key, Client: client, Provider: provider, Tokens: part.tokens, Pricing: pricing,
		Cost: pricing.Cost, Calls: part.pricing.events, UnpricedReasons: append([]string(nil), pricing.Reasons...)}
	if costComparable(total.api, part.pricing.api) {
		row.Share = percentRat(&part.pricing.api.sum, &total.api.sum)
	}
	return row
}

func compactPricing(fold *pricingReportFold, ruleSet string) *PricingReport {
	pricing := fold.result(ruleSet)
	pricing.Sources = nil
	return pricing
}

// ValidAt is used by both desktop publication layers for cutoff-dependent
// references. The optional projection is absent from older snapshots.
func (p *PricingPresentation) ValidAt(at time.Time) (bool, error) {
	if p == nil {
		return true, nil
	}
	end, err := time.Parse(time.RFC3339Nano, p.ValidUntil)
	if err != nil {
		return false, fmt.Errorf("pricing valid_until: %w", err)
	}
	return at.Before(end), nil
}
