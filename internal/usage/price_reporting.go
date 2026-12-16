package usage

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"
)

// PriceTariff reports a date-supported rule and its selectors. It does not
// assert that a request meets those selectors or resolve overlapping rules.
type PriceTariff struct {
	PriceRule
	RuleSet       string          `json:"rule_set"`
	Source        PriceRuleSource `json:"source"`
	Applicability string          `json:"applicability"`
}

type ModelIdentitySummary struct {
	SchemaVersion   int    `json:"schema_version"`
	Digest          string `json:"sha256"`
	Entries         int    `json:"entries"`
	Intervals       int    `json:"intervals"`
	UnpricedTargets int    `json:"unpriced_targets"`
}

type IdentityNotes struct {
	ID               string                   `json:"id"`
	Client           string                   `json:"client"`
	Label            string                   `json:"label"`
	State            string                   `json:"state"`
	UsedForPricing   bool                     `json:"used_for_pricing"`
	Intervals        []IdentityIntervalNote   `json:"intervals"`
	PublicStatements []ModelIdentityStatement `json:"public_statements"`
}

type IdentityIntervalNote struct {
	ID             string                   `json:"id"`
	ResolvesTo     string                   `json:"resolves_to"`
	TargetPriced   bool                     `json:"target_priced"`
	EffectiveFrom  string                   `json:"effective_from"`
	EffectiveUntil string                   `json:"effective_until"`
	Scope          ModelIdentityScope       `json:"scope"`
	Sources        []IdentityEvidenceSource `json:"sources"`
}

func priceIdentitySummary(ctx context.Context, tx *sql.Tx, at time.Time, prices []EffectivePrice) (ModelIdentitySummary, error) {
	table, err := CurrentModelIdentities()
	if err != nil {
		return ModelIdentitySummary{}, err
	}
	out := ModelIdentitySummary{SchemaVersion: table.SchemaVersion, Digest: table.Digest, Entries: len(table.Entries), Intervals: table.IntervalCount()}
	targets := make(map[string]bool)
	for _, price := range prices {
		targets[price.Model] = len(price.Prices) > 0
	}
	for _, entry := range table.Entries {
		for _, interval := range entry.Intervals {
			priced, found := targets[interval.ResolvesTo]
			if !found {
				rows, _, _, err := priceListAt(ctx, tx, "", interval.ResolvesTo, at)
				if err != nil {
					return ModelIdentitySummary{}, err
				}
				priced = hasIdentityTargetRates(rows)
				targets[interval.ResolvesTo] = priced
			}
			if !priced {
				out.UnpricedTargets++
			}
		}
	}
	return out, nil
}

func hasIdentityTargetRates(prices []EffectivePrice) bool {
	return slices.ContainsFunc(prices, func(p EffectivePrice) bool { return len(p.Prices) > 0 })
}

func (s *Service) PriceListAt(ctx context.Context, provider, model string, at time.Time) ([]EffectivePrice, error) {
	prices, _, err := s.reportPriceList(ctx, provider, model, at, s.now())
	return prices, err
}

// PriceListWithIdentities returns the rates and optional notes from the same
// pricing read. An omitted at selects the service clock, like PriceList.
func (s *Service) PriceListWithIdentities(ctx context.Context, provider, model string, at *time.Time) ([]EffectivePrice, []IdentityNotes, error) {
	now := s.now()
	if at == nil {
		at = &now
	}
	return s.reportPriceList(ctx, provider, model, *at, now)
}

func (s *Service) reportPriceList(ctx context.Context, provider, model string, at, cutoff time.Time) ([]EffectivePrice, []IdentityNotes, error) {
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	out, _, layers, err := priceListAt(ctx, tx, provider, model, at)
	if err != nil {
		return nil, nil, err
	}
	models, notes, targets, err := priceListIdentities(ctx, tx, model, at)
	if err != nil {
		return nil, nil, err
	}
	for _, price := range targets {
		if provider == "" || price.Provider == provider {
			out = append(out, price)
		}
	}
	supported, err := pricingRulesSupported(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	rules, err := loadInvocationRules(ctx, tx, cutoff, supported, layers)
	if err != nil {
		return nil, nil, err
	}
	byKey := make(map[ruleModel]int, len(out))
	for index, item := range out {
		byKey[ruleModel{item.Provider, item.Model}] = index
	}
	for key, entries := range rules.models {
		_, target := models[key.model]
		if provider != "" && key.provider != provider || model != "" && key.model != model && !target {
			continue
		}
		var tariffs []PriceTariff
		for _, rule := range entries {
			if !globalTariff(rule.Selector) || !rule.isHistoricalRate() && rule.Selector.Channel != "chatgpt_subscription" && (rule.Policy == nil || rule.Policy.Kind != "speed_multiplier") {
				continue
			}
			field := tariffField{}
			if rule.Policy != nil {
				field.policy = rule.Policy.Kind
			}
			if !rule.temporalMatch(at, field, tariffSelection{channel: rule.Selector.Channel, asOf: true}) {
				continue
			}
			projected := rule.PriceRule
			projected.Selector.Endpoints, projected.Selector.Regions = []string{}, nil
			tariffs = append(tariffs, PriceTariff{PriceRule: projected, RuleSet: rule.setDigest, Source: rule.source, Applicability: rule.Validity.Basis})
		}
		if len(tariffs) == 0 {
			continue
		}
		slices.SortFunc(tariffs, func(a, b PriceTariff) int { return strings.Compare(a.ID+"\x00"+a.RuleSet, b.ID+"\x00"+b.RuleSet) })
		index, exists := byKey[key]
		if !exists {
			index = len(out)
			out = append(out, EffectivePrice{Provider: key.provider, Model: key.model, Unit: "USD / 1M tokens", Prices: map[string]string{}, Provenance: map[string]PriceProvenance{}})
		}
		out[index].Tariffs = tariffs
	}
	slices.SortFunc(out, func(a, b EffectivePrice) int {
		return strings.Compare(a.Provider+"\x00"+a.Model, b.Provider+"\x00"+b.Model)
	})
	return out, notes, tx.Commit()
}

func priceListIdentities(ctx context.Context, tx *sql.Tx, model string, at time.Time) (map[string]bool, []IdentityNotes, []EffectivePrice, error) {
	if model == "" {
		return nil, nil, nil, nil
	}
	table, err := CurrentModelIdentities()
	if err != nil {
		return nil, nil, nil, err
	}
	var notes []IdentityNotes
	var prices []EffectivePrice
	targets := make(map[string]bool)
	for _, entry := range table.Entries {
		if entry.Label != model {
			continue
		}
		note := IdentityNotes{ID: entry.ID, Client: entry.Client, Label: entry.Label, State: entry.State,
			UsedForPricing: len(entry.Intervals) > 0, Intervals: make([]IdentityIntervalNote, 0, len(entry.Intervals)),
			PublicStatements: append([]ModelIdentityStatement{}, entry.PublicStatements...)}
		for _, interval := range entry.Intervals {
			priced, seen := targets[interval.ResolvesTo]
			if !seen {
				rows, _, _, err := priceListAt(ctx, tx, "", interval.ResolvesTo, at)
				if err != nil {
					return nil, nil, nil, err
				}
				priced = hasIdentityTargetRates(rows)
				targets[interval.ResolvesTo] = priced
				if interval.ResolvesTo != model {
					prices = append(prices, rows...)
				}
			}
			scope := *interval.Scope
			scope.IncludeChannels = slices.Clone(scope.IncludeChannels)
			note.Intervals = append(note.Intervals, IdentityIntervalNote{ID: interval.ID, ResolvesTo: interval.ResolvesTo,
				TargetPriced: priced, EffectiveFrom: interval.From, EffectiveUntil: interval.To, Scope: scope,
				Sources: identityEvidenceSources(interval.Sources)})
		}
		notes = append(notes, note)
	}
	return targets, notes, prices, nil
}
