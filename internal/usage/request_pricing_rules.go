package usage

import (
	"slices"
	"time"
)

type ruleModel struct{ provider, model string }

type invocationRules struct {
	cutoff time.Time
	digest string
	models map[ruleModel][]*invocationRule
}

type invocationRule struct {
	PriceRule
	start, earliest, end, latestEnd time.Time
	utcStart, utcEnd                time.Time
	source                          PriceRuleSource
	sourceRank                      int
	setDigest                       string
	predecessors                    map[string]bool
}

func priceSourceRank(kind, basis string) int {
	switch basis {
	case PriceRuleEffective:
		switch kind {
		case "vendor_dated":
			return 4
		case "official_override":
			return 3
		case "pinned_catalog":
			return 1
		}
	case PriceRuleAnnouncement:
		if kind == "vendor_announcement" {
			return 4
		}
	case PriceRuleObserved, PriceRuleCurrentPolicy:
		if kind == "vendor_current" {
			return 2
		}
	}
	return 0
}

func (r *invocationRules) add(set PriceRuleSet) {
	byID := make(map[string]PriceRule, len(set.Rules))
	for _, rule := range set.Rules {
		byID[rule.ID] = rule
	}
	for _, rule := range set.Rules {
		entry := &invocationRule{PriceRule: rule, setDigest: set.Digest}
		for _, source := range rule.Sources {
			rank := priceSourceRank(source.Kind, rule.Validity.Basis)
			if rank > entry.sourceRank {
				entry.source, entry.sourceRank = source, rank
			}
		}
		if entry.sourceRank == 0 {
			continue
		}
		entry.start, _ = rule.Validity.supportedStart()
		entry.earliest, _, _ = rule.Validity.From.bounds()
		if rule.Validity.To != nil {
			entry.end, entry.latestEnd, _ = rule.Validity.To.bounds()
		}
		entry.utcStart, entry.utcEnd = entry.start, entry.end
		if rule.Validity.From.Precision == "date" {
			entry.utcStart, _ = time.Parse(time.DateOnly, rule.Validity.From.Value)
		} else if rule.Validity.From.Precision == "minute" {
			entry.utcStart, _ = time.Parse(time.RFC3339, rule.Validity.From.Value)
		}
		if rule.Validity.To != nil && rule.Validity.To.Precision == "date" {
			entry.utcEnd, _ = time.Parse(time.DateOnly, rule.Validity.To.Value)
		}
		if len(rule.Supersedes) > 0 {
			entry.predecessors = make(map[string]bool)
			for id := range byID {
				if hasPriceRulePredecessor(rule, id, byID) {
					entry.predecessors[id] = true
				}
			}
		}
		for _, model := range rule.Selector.Models {
			key := ruleModel{rule.Selector.Provider, model}
			r.models[key] = append(r.models[key], entry)
		}
	}
}

type tariffSelection struct {
	provider, channel, model, tier, activity string
	eligibility                              []string
	context                                  *int64
	asOf, historicalOnly                     bool
}

func globalTariff(selector PriceRuleSelector) bool {
	return len(selector.Regions) == 0 || slices.Contains(selector.Regions, "global")
}

func (s tariffSelection) matching(selector PriceRuleSelector) bool {
	if s.channel != selector.Channel || !globalTariff(selector) ||
		selector.ServiceTier != "" && pricingTier(selector.ServiceTier) != s.tier ||
		selector.Activity != "" && selector.Activity != s.activity ||
		selector.Eligibility != "" && !s.historicalOnly && !slices.Contains(s.eligibility, selector.Eligibility) {
		return false
	}
	c := selector.Context
	return c == nil || s.context != nil && c.Mode != "segmented" && contextContains(c, *s.context)
}

func contextContains(c *PriceRuleContext, count int64) bool {
	switch c.Comparison {
	case "lt":
		return count < c.Tokens
	case "lte":
		return count <= c.Tokens
	case "gt":
		return count > c.Tokens
	default: // gte, validated during import
		return count >= c.Tokens
	}
}

// pricingTiers are the speed modes pricingTier can return.
var pricingTiers = []string{"standard", "fast", "ultrafast", "batch", "flex", "background_2h", "background_8h"}

func pricingTier(tier string) string {
	switch tier {
	case "default":
		return "standard"
	case "priority":
		return "fast"
	}
	if slices.Contains(pricingTiers, tier) {
		return tier
	}
	return ""
}

type tariffTerm struct {
	value string
	rule  *invocationRule
}

type tariffField struct {
	rate, policy string
	alias        bool
}

func (field tariffField) value(r *invocationRule) string {
	switch {
	case field.alias:
		return r.AliasTo
	case field.rate != "":
		return r.Rates[field.rate]
	case r.Policy != nil && r.Policy.Kind == field.policy:
		if field.policy == "speed_multiplier" {
			return r.Policy.Multiplier
		}
		return r.Policy.ID
	}
	return ""
}

func (r *invocationRule) temporalMatch(at time.Time, field tariffField, selection tariffSelection) bool {
	if r.Validity.Basis == PriceRuleObserved && selection.channel != "enterprise_usd" && !selection.asOf {
		return false
	}
	if r.Validity.Basis == PriceRuleAnnouncement && field.policy == "" {
		return false
	}
	return !at.Before(r.utcStart) && (r.utcEnd.IsZero() || at.Before(r.utcEnd))
}

func (r *invocationRule) isHistoricalRate() bool {
	return r.Selector.Channel == "public_api" && len(r.Rates) != 0 &&
		r.Validity.Basis == PriceRuleEffective && r.Validity.To != nil && r.source.Kind == "vendor_dated"
}

func (r invocationRules) selectTerm(s tariffSelection, at time.Time, field tariffField) tariffTerm {
	exact := r.models[ruleModel{s.provider, s.model}]
	wildcard := r.models[ruleModel{s.provider, "*"}]
	// Historical rates and aliases require an exact model, so they never
	// need the wildcard bucket used by subscription policies.
	if field.policy == "" || s.model == "*" {
		wildcard = nil
	}
	var terms []tariffTerm
	var single tariffTerm
	for _, candidates := range [2][]*invocationRule{exact, wildcard} {
		for _, rule := range candidates {
			if s.historicalOnly && !rule.isHistoricalRate() {
				continue
			}
			value := field.value(rule)
			if value == "" || !s.matching(rule.Selector) || !rule.temporalMatch(at, field, s) {
				continue
			}
			term := tariffTerm{value: value, rule: rule}
			if single.rule == nil {
				single = term
			} else {
				if len(terms) == 0 {
					terms = append(terms, single)
				}
				terms = append(terms, term)
			}
		}
	}
	if len(terms) == 0 {
		return single
	}
	var winner tariffTerm
	for _, term := range terms {
		if slices.ContainsFunc(terms, func(other tariffTerm) bool {
			return term.rule != other.rule && compareTermPrecedence(other.rule, term.rule) > 0
		}) {
			continue
		}
		if winner.rule != nil && (winner.value != term.value || !sameContextMode(winner.rule, term.rule)) {
			return tariffTerm{}
		}
		if winner.rule == nil || term.rule.ID < winner.rule.ID || term.rule.ID == winner.rule.ID && term.rule.setDigest < winner.rule.setDigest {
			winner = term
		}
	}
	return winner
}

func sameContextMode(left, right *invocationRule) bool {
	l, r := left.Selector.Context, right.Selector.Context
	return l == nil || r == nil || l.Mode == r.Mode
}

func compareTermPrecedence(left, right *invocationRule) int {
	diff := boolRank(left.predecessors[right.ID]) - boolRank(right.predecessors[left.ID])
	if diff != 0 {
		return diff
	}
	if diff := left.sourceRank - right.sourceRank; diff != 0 {
		return diff
	}
	// A precise official interval can supersede a less precise official
	// account of the same selector. Import order never settles a conflict.
	if left.sourceRank >= 2 {
		return validityPrecision(left.Validity) - validityPrecision(right.Validity)
	}
	return 0
}

func boolRank(value bool) int {
	if value {
		return 1
	}
	return 0
}

func validityPrecision(v PriceRuleValidity) int {
	precision := func(b PriceRuleBoundary) int {
		switch b.Precision {
		case "instant", "calendar_day":
			return 3
		case "minute":
			return 2
		case "date":
			return boolRank(b.TimeZone != "")
		}
		return 0
	}
	result := precision(v.From)
	if v.To != nil {
		result = min(result, precision(*v.To))
	}
	return result
}

func tariffPolicy(term tariffTerm) *PricingPolicy {
	if term.rule == nil || term.rule.Policy == nil {
		return nil
	}
	return &PricingPolicy{ID: term.rule.Policy.ID, RuleID: term.rule.ID, SourceURL: term.rule.source.URL, Multiplier: term.rule.Policy.Multiplier}
}
