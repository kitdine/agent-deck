package usage

import (
	"cmp"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type billingCatalog struct {
	antigravityIDs     map[string][]*readPriceRow
	antigravityAliases map[string][]*readPriceRow
	primary            map[string]billingModel
	overrides          map[string][]readPriceRow
	layers             modelsDevLayers
	identities         ModelIdentityTable
}

type billingModel struct {
	id, provider, source string
	standard             map[string]string
	modes                map[string]map[string]string
	tiers                map[string][]billingTier
	legacy               []readPriceRow
	basis                *readPriceRow
	values               map[string]*big.Rat
}

type billingTier struct {
	over  int64
	rates map[string]string
}

func newBillingModel(id, provider, source string, prices map[string]string) billingModel {
	model := billingModel{id: id, provider: provider, source: source, standard: map[string]string{},
		modes: map[string]map[string]string{}, tiers: map[string][]billingTier{}, values: make(map[string]*big.Rat)}
	for key, rate := range prices {
		if model.values[rate] == nil {
			model.values[rate], _ = decimal(rate)
		}
		parts := strings.Split(key, ".")
		switch {
		case len(parts) == 3 && parts[0] == "mode":
			if model.modes[parts[1]] == nil {
				model.modes[parts[1]] = map[string]string{}
			}
			model.modes[parts[1]][parts[2]] = rate
		case len(parts) == 4 && parts[0] == "tier":
			over, err := strconv.ParseInt(parts[2], 10, 64)
			if err != nil {
				continue
			}
			mode := parts[1]
			idx := slices.IndexFunc(model.tiers[mode], func(t billingTier) bool { return t.over == over })
			if idx == -1 {
				idx = len(model.tiers[mode])
				model.tiers[mode] = append(model.tiers[mode], billingTier{over: over, rates: map[string]string{}})
			}
			model.tiers[mode][idx].rates[parts[3]] = rate
		default:
			model.standard[key] = rate
		}
	}
	for _, tiers := range model.tiers {
		slices.SortFunc(tiers, func(a, b billingTier) int {
			if a.over > b.over {
				return -1
			}
			if a.over < b.over {
				return 1
			}
			return 0
		})
	}
	return model
}

func (m billingModel) lookup(tier string, context int64, component string) string {
	for _, prices := range m.tiers[tier] {
		if context > prices.over {
			if rate := prices.rates[component]; rate != "" {
				return rate
			}
		}
	}
	if tier != "standard" {
		return m.modes[tier][component]
	}
	return m.standard[component]
}

func billingWithCompiled(rows []readPriceRow) (billingCatalog, error) {
	ordered, _, layers, err := currentCatalogRows(rows)
	if err != nil {
		return billingCatalog{}, err
	}
	identities, err := CurrentModelIdentities()
	if err != nil {
		return billingCatalog{}, err
	}
	catalog := selectBillingCatalog(ordered)
	catalog.layers = layers
	catalog.identities = identities
	return catalog, nil
}

func selectBillingCatalog(rows []readPriceRow) billingCatalog {
	out := billingCatalog{
		primary: make(map[string]billingModel), overrides: make(map[string][]readPriceRow),
		antigravityIDs: make(map[string][]*readPriceRow), antigravityAliases: make(map[string][]*readPriceRow),
	}
	type aliasRow struct{ key, id string }
	var aliases []aliasRow
	for i := range rows {
		row := &rows[i]
		if ValidModelProvider(row.price.Provider) && firstPartyModel(row.price.Provider, row.model) {
			out.antigravityIDs[row.model] = append(out.antigravityIDs[row.model], row)
			for _, alias := range row.price.Aliases {
				out.antigravityAliases[alias] = append(out.antigravityAliases[alias], row)
			}
		}
		key := normalizePriceModel(row.model)
		if key == "" {
			continue
		}
		if row.order.sourceKind == "official" {
			out.overrides[key] = append(out.overrides[key], *row)
			for _, alias := range row.price.Aliases {
				if alias = normalizePriceModel(alias); alias != key {
					out.overrides[alias] = append(out.overrides[alias], *row)
				}
			}
			continue
		}
		model := out.primary[key]
		if model.id == "" {
			model = newBillingModel(row.model, row.price.Provider, row.sourceURL, row.price.Prices)
			model.basis = row
		}
		if !isModelsDev(row.order.sourceKind) && !isModelsDev(model.basis.order.sourceKind) {
			model.legacy = append(model.legacy, *row)
		}
		out.primary[row.model], out.primary[key] = model, model
		for _, alias := range row.price.Aliases {
			aliases = append(aliases, aliasRow{normalizePriceModel(alias), key})
		}
	}
	for _, alias := range aliases {
		if out.primary[alias.key].id == "" {
			out.primary[alias.key] = out.primary[alias.id]
		}
	}
	return out
}

func firstBillingModel(first, fallback billingModel) billingModel {
	if first.id != "" {
		return first
	}
	return fallback
}

var datedPriceModel = regexp.MustCompile(`-(?:20[0-9]{6}|20[0-9]{2}-[0-9]{2}-[0-9]{2})$`)

func isModernBillingModel(model billingModel) bool {
	return model.basis != nil && isModelsDev(model.basis.order.sourceKind)
}

func (c billingCatalog) model(id string, at time.Time) (billingModel, []readPriceRow) {
	key := normalizePriceModel(id)
	if key == "" {
		return billingModel{}, nil
	}
	model := firstBillingModel(c.primary[id], c.primary[key])
	base := cmp.Or(datedPriceModel.ReplaceAllString(key, ""), key)
	baseModel := c.primary[base]
	if model.id == "" || base != key && isModernBillingModel(baseModel) && !isModernBillingModel(model) {
		model = baseModel
	}

	rows := c.overrides[key]
	if base != key {
		rows = slices.Concat(rows, c.overrides[base])
	}
	canonical := normalizePriceModel(model.id)
	if canonical != "" && canonical != key && canonical != base {
		rows = slices.Concat(rows, c.overrides[canonical])
	}
	if model.id == "" {
		for _, row := range rows {
			if !at.Before(row.modelEffective) {
				model = billingModel{id: row.model, provider: row.price.Provider}
				break
			}
		}
	}
	// An alias reaches only models of the vendor that declares it.
	if foreign := func(row readPriceRow) bool {
		name := normalizePriceModel(row.model)
		return name != key && name != base && name != canonical && row.price.Provider != model.provider
	}; slices.ContainsFunc(rows, foreign) {
		rows = slices.DeleteFunc(slices.Clone(rows), foreign)
	}
	return model, rows
}

// Antigravity slugs allow one reasoning suffix after exact IDs and declared
// aliases have been considered. The suffix is unrelated to processing speed.
func (c billingCatalog) antigravityModel(id string, at time.Time) (billingModel, []readPriceRow) {
	model, overrides, found := c.antigravityExactModel(id, at)
	if found {
		return model, overrides
	}
	for _, suffix := range []string{"-low", "-medium", "-high", "-xhigh", "-max", "-thinking"} {
		if base, ok := strings.CutSuffix(id, suffix); ok {
			model, overrides, _ = c.antigravityExactModel(base, at)
			break
		}
	}
	return model, overrides
}

func antigravityRateApplies(row *readPriceRow, at time.Time) bool {
	// models.dev timestamps identify snapshots. Historical tariff rules take
	// precedence over their fallback rates in catalogRate.
	return isModelsDev(row.order.sourceKind) ||
		!at.Before(row.modelEffective) && (row.order.sourceKind == "official" || !at.Before(row.catalogEffective))
}

func (c billingCatalog) antigravityExactModel(id string, at time.Time) (billingModel, []readPriceRow, bool) {
	if id == "" {
		return billingModel{}, nil, false
	}
	for _, matches := range [][]*readPriceRow{c.antigravityIDs[id], c.antigravityAliases[id]} {
		var first *readPriceRow
		for _, row := range matches {
			if !antigravityRateApplies(row, at) {
				continue
			}
			if first == nil {
				first = row
			} else if row.price.Provider != first.price.Provider || row.model != first.model {
				// Neither a foreign vendor nor an ambiguous alias can establish
				// a model. Never hide this conflict with the suffix fallback.
				return billingModel{}, nil, true
			}
		}
		if first == nil {
			if len(matches) > 0 {
				return billingModel{}, nil, true
			}
			continue
		}
		// Matched rows establish the model and vendor. The canonical model
		// determines the invocation's effective base and component rates.
		var base *readPriceRow
		var overrides []readPriceRow
		for _, row := range c.antigravityIDs[first.model] {
			if row.price.Provider != first.price.Provider || !antigravityRateApplies(row, at) {
				continue
			}
			if row.order.sourceKind == "official" {
				overrides = append(overrides, *row)
			} else if base == nil {
				base = row
			}
		}
		if base == nil {
			return newBillingModel(first.model, first.price.Provider, first.sourceURL, nil), overrides, true
		}
		model := c.primary[base.model]
		if model.basis != base {
			model = newBillingModel(base.model, base.price.Provider, base.sourceURL, base.price.Prices)
		}
		model.legacy = nil // The base row is already selected for this invocation.
		return model, overrides, true
	}
	return billingModel{}, nil, false
}

type billingToken struct {
	kind  string
	count int64
}

func negativeBillingToken(tokens map[string]int64) string {
	for _, key := range tokenNames {
		if tokens[key] < 0 {
			return key
		}
	}
	return ""
}

func billingTokens(event storedEvent) (int64, [5]billingToken, bool) {
	t := event.Tokens
	var input, read, write, long, output int64
	input, output = t["input_tokens"], t["output_tokens"]
	if negativeBillingToken(t) != "" {
		return 0, [5]billingToken{}, false
	}
	context := input
	if event.Client == "codex" {
		context = 0
		if event.Facts != nil {
			if event.Facts.ContextInputTokens != nil {
				context = *event.Facts.ContextInputTokens
			} else {
				context = valueOf(event.Facts.InputTokens)
			}
		}
		read, write = t["cached_input_tokens"], t["cache_write_tokens"]
		total, ok := countSum(read, write)
		if !ok || total > input {
			return 0, [5]billingToken{}, false
		}
		input -= total
	} else {
		read, write, long = t["cache_read_tokens"], t["cache_creation_tokens"], t["cache_write_1h_tokens"]
		if event.Client == openCodeUsageClient {
			write = t["cache_write_tokens"]
		}
		split, ok := countSum(t["cache_write_5m_tokens"], long)
		if !ok || write != 0 && split > write {
			return 0, [5]billingToken{}, false
		}
		write = max(write, split)
		if context, ok = countSum(input, read); !ok {
			return 0, [5]billingToken{}, false
		}
		if context, ok = countSum(context, write); !ok {
			return 0, [5]billingToken{}, false
		}
	}
	short := write - long
	return context, [5]billingToken{{"input", input}, {"cache_read", read}, {"cache_write", short}, {"cache_write_1h", long}, {"output", output}}, true
}

const reasonMode = "mode_price_unavailable"

const (
	resolutionResponseFact   = "response_fact"
	resolutionConfirmedAlias = "confirmed_alias"
	resolutionNoInterval     = "no_interval"
	resolutionOutside        = "outside_interval"
	resolutionRouteUncovered = "route_not_covered"
)

func (c billingCatalog) identityEntry(client, label string) *ModelIdentityEntry {
	for i := range c.identities.Entries {
		entry := &c.identities.Entries[i]
		if entry.Client == client && entry.Label == label {
			return entry
		}
	}
	return nil
}

func resolveCatalogIdentity(entry *ModelIdentityEntry, at time.Time, route ModelResolutionRoute) *ModelResolution {
	resolution := &ModelResolution{State: entry.State, EvidenceClass: "unverifiable", ObservedModel: entry.Label,
		Route: route, PublicStatements: slices.Clone(entry.PublicStatements)}
	if entry.State == ModelIdentityStateExperimental {
		return resolution
	}
	if len(entry.Intervals) == 0 {
		resolution.UnprovenDetail = resolutionNoInterval
		return resolution
	}
	resolution.UnprovenDetail = resolutionOutside
	for _, interval := range entry.Intervals {
		if !interval.Covers(at) {
			continue
		}
		scope := *interval.Scope
		scope.IncludeChannels = slices.Clone(scope.IncludeChannels)
		resolution.RuleID, resolution.Scope = interval.ID, &scope
		resolution.Sources = slices.Clone(interval.Sources)
		if route.Endpoint != scope.Endpoint || !slices.Contains(scope.IncludeChannels, route.Channel) {
			resolution.UnprovenDetail = resolutionRouteUncovered
			return resolution
		}
		resolution.State, resolution.EvidenceClass = resolutionConfirmedAlias, interval.EvidenceClass
		resolution.ResolvedModel = interval.ResolvesTo
		resolution.EffectiveFrom, resolution.EffectiveUntil = interval.From, interval.To
		resolution.UnprovenDetail = ""
		return resolution
	}
	return resolution
}

type catalogEvaluation uint8

const (
	catalogDetails catalogEvaluation = iota
	catalogAggregate
	catalogCoverage
)

func (r invocationRules) catalogPrice(models billingCatalog, event storedEvent, at time.Time, route eventAttribution) InvocationPricing {
	return r.evaluateCatalog(models, event, at, route, catalogDetails)
}

func (r invocationRules) evaluateCatalog(models billingCatalog, event storedEvent, at time.Time, route eventAttribution, evaluation catalogEvaluation) InvocationPricing {
	out := InvocationPricing{
		Client: event.Client, EventKey: event.Key, SessionID: event.SessionID, EventAt: event.EventAt,
		Version: RequestPricingVersion, RuleSet: r.digest, ObservedModel: event.Model,
		ExecutedTier: "standard", ContextTier: "standard",
		APIEquivalent: PricingAmount{Currency: pricingCurrency, Status: pricingUnavailable},
	}
	var evidence RequestPricingEvidence
	if event.Client == openCodeUsageClient {
		out.ProviderID = event.ProviderID
		route = unattributedPricingRoute()
		if event.Facts != nil && event.Facts.Pricing != nil {
			evidence.ActualModel = event.Facts.Pricing.ActualModel
		}
	} else if event.Client == "antigravity" {
		evidence = antigravityPricingEvidence(event)
		route = antigravityOfficialRoute()
	} else if event.Facts != nil {
		if tier := pricingTier(event.Facts.ExecutedTier); tier != "" {
			out.ExecutedTier = tier
		}
		if event.Facts.Pricing != nil {
			evidence = *event.Facts.Pricing
			out.RequestedTier = pricingTier(evidence.RequestedTier)
		}
	}
	modelID := event.Model
	if evidence.ActualModel != "" {
		modelID = evidence.ActualModel
	}
	out.Subscription = catalogSubscription(event.Client, evidence, route)
	subscription := tariffSelection{provider: "openai", channel: "chatgpt_subscription",
		tier:        out.ExecutedTier,
		eligibility: []string{"chatgpt_sign_in", "chatgpt_sign_in_included_usage"}}
	if event.Client == "codex" && (evidence.Activity == "guardian_approval" || event.Model == "codex-auto-review") &&
		out.Subscription.Channel != "api_key" && out.Subscription.Channel != "third_party" {
		guardian := subscription
		// Preserve the tariff selector for model-specific free policies using
		// only the original logged model, before resolving any identity.
		loggedModel, _ := models.model(event.Model, at)
		guardian.model = loggedModel.id
		guardian.activity = "approve_for_me_guardian"
		if out.Subscription.Channel == "enterprise_usd" && out.Subscription.Status == "metered" {
			guardian.channel = "enterprise_usd"
			guardian.eligibility = []string{"enterprise_usd_codex_chatgpt_sign_in"}
		}
		if free := tariffPolicy(r.selectTerm(guardian, at, tariffField{policy: "free_activity"})); free != nil {
			zero := "0.000000000"
			out.PricedModel = modelID
			out.APIEquivalent = PricingAmount{Currency: pricingCurrency, Status: pricingComplete, Amount: &zero, KnownAmount: &zero}
			out.Subscription.Status, out.Subscription.Activity = "free_activity", "guardian_approval"
			out.Subscription.QuotaEligibility, out.Subscription.QuotaReason = "excluded", "guardian_free"
			out.Subscription.SubscriptionLongContext = "not_applicable"
			out.Subscription.PolicyID = free.ID
			out.Legacy = billingLegacy(out.APIEquivalent, out.APIEquivalent, event, out.Reasons)
			return out
		}
	}

	var model billingModel
	var overrides []readPriceRow
	if event.Client == "antigravity" {
		model, overrides = models.antigravityModel(modelID, at)
	} else {
		model, overrides = models.model(modelID, at)
	}
	out.PricedModel = model.id
	unpricedReason := reasonModel
	if evidence.ActualModel != "" {
		if evidence.ActualModel != event.Model {
			out.ModelResolution = &ModelResolution{State: resolutionResponseFact, EvidenceClass: resolutionResponseFact,
				ObservedModel: event.Model, ResolvedModel: evidence.ActualModel, RateMissing: model.id == "",
				Route: provableRoute(route, evidence)}
			out.PricedModel = evidence.ActualModel
		}
	} else if event.Client != "antigravity" && model.id == "" {
		if entry := models.identityEntry(event.Client, modelID); entry != nil {
			out.ModelResolution = resolveCatalogIdentity(entry, at, provableRoute(route, evidence))
			switch out.ModelResolution.State {
			case resolutionConfirmedAlias:
				target := out.ModelResolution.ResolvedModel
				model, overrides = models.model(target, at)
				out.PricedModel = target
				out.ModelResolution.RateMissing = model.id == ""
			case ModelIdentityStateDisplayName:
				unpricedReason = reasonMappingUnproven
			case ModelIdentityStateExperimental:
				unpricedReason = reasonExperimental
			}
		}
	}
	if model.id == "" {
		out.Reasons = []string{unpricedReason}
		out.Legacy = billingLegacy(out.APIEquivalent, out.APIEquivalent, event, out.Reasons)
		return out
	}
	context, tokens, valid := billingTokens(event)
	if !valid {
		out.Reasons = []string{reasonCounts}
		out.Legacy = billingLegacy(out.APIEquivalent, out.APIEquivalent, event, out.Reasons)
		return out
	}
	tier := out.ExecutedTier
	subscription.model = model.id
	selection := tariffSelection{provider: model.provider, channel: "public_api", model: model.id,
		tier: tier, context: &context}
	mode, rateContext := tier, context
	var speed *PricingPolicy
	if event.Client == "codex" && out.Subscription.Channel == "personal_subscription" {
		if relief := tariffPolicy(r.selectTerm(subscription, at, tariffField{policy: "no_context_surcharge"})); relief != nil {
			rateContext = 0
			out.Subscription.SubscriptionLongContext = "exempt"
			out.Subscription.PolicyID = relief.ID
		}
		if tier == "ultrafast" {
			subscription.eligibility = append(subscription.eligibility, "chatgpt_sign_in_included_usage_ultrafast_eligible")
		}
		if tier != "standard" {
			speed = tariffPolicy(r.selectTerm(subscription, at, tariffField{policy: "speed_multiplier"}))
			out.Subscription.SpeedPolicy = speed
		}
	}
	if speed == nil && tier != "standard" && out.Subscription.Channel != "personal_subscription" {
		selection.eligibility = evidencedQualifications(evidence.Eligibility, tier)
		speed = tariffPolicy(r.selectTerm(selection, at, tariffField{policy: "speed_multiplier"}))
	}
	if speed != nil {
		mode = "standard"
	}
	selection.tier, selection.context = mode, &rateContext
	if alias := r.selectTerm(selection, at, tariffField{alias: true}); alias.rule != nil {
		selection.model = alias.value
	}
	contextKnown := true
	var reasons pricingReasons
	if event.Client == "antigravity" {
		facts := event.Facts
		contextKnown = facts != nil && facts.InputTokens != nil && facts.CachedReadTokens != nil
		if !contextKnown || facts.OutputTokens == nil {
			reasons.add(reasonCounts)
			if evaluation == catalogCoverage {
				return out
			}
		}
	}
	if contextKnown && model.hasLongTier(mode, rateContext) {
		out.ContextTier = "long"
	}
	var sum, contribution big.Rat
	rated := false
	for _, token := range tokens {
		if token.count == 0 {
			continue
		}
		if !contextKnown && model.contextDependent(token.kind) {
			continue
		}
		component, rate, downgraded := catalogRate(r, at, selection, model, token, speed, overrides, evaluation)
		if downgraded {
			reasons.add(reasonMode)
		}
		if rate == nil {
			reasons.add(reasonUnmetered)
		}
		if evaluation == catalogCoverage {
			if len(reasons) > 0 {
				return out
			}
			continue
		}
		if rate != nil {
			rated = true
			value := contribution.Mul(rate, contribution.SetInt64(token.count))
			sum.Add(&sum, value)
			if evaluation == catalogDetails {
				amount := exactPrice(value.Quo(value, pricePerMillion), 9)
				component.Amount = &amount
			}
		}
		if evaluation == catalogDetails || component.SourceURL != "" && component.RuleID != "" {
			out.Components = append(out.Components, component)
		}
	}
	if evaluation == catalogCoverage {
		out.APIEquivalent.Status = pricingComplete
		return out
	}
	out.Reasons = reasons
	if len(reasons) == 0 || rated {
		sum.Quo(&sum, pricePerMillion)
		out.APIEquivalent = catalogAmount(&sum, len(reasons) == 0)
	}
	base, provider := out.APIEquivalent, out.APIEquivalent
	if route.multiplier != "" && route.multiplier != "1" && route.spendEligible {
		scale, err := multiplier(route.multiplier)
		if err != nil {
			out.LegacyError = err.Error()
			return out
		}
		if base.KnownAmount != nil {
			provider = catalogAmount(new(big.Rat).Mul(base.value, scale), base.Amount != nil)
			if route.quality == "exact" {
				out.APIEquivalent = provider
				if evaluation == catalogDetails {
					_, out.Components = scaleEstimate(base, out.Components, route.multiplier)
				}
			}
		}
	}
	out.Legacy = billingLegacy(base, provider, event, out.Reasons)
	return out
}

var pricePerMillion = big.NewRat(1_000_000, 1)

func catalogAmount(value *big.Rat, complete bool) PricingAmount {
	raw := exactPrice(value, 9)
	if _, finite := value.FloatPrec(); !finite {
		value, _ = decimal(raw)
	}
	amount := PricingAmount{Currency: pricingCurrency, Status: pricingPartial, KnownAmount: &raw, value: value}
	if complete {
		amount.Amount, amount.Status = &raw, pricingComplete
	}
	return amount
}

func catalogSubscription(client string, evidence RequestPricingEvidence, route eventAttribution) PricingSubscription {
	channel := evidence.Channel
	if validThirdPartyRoute(route) {
		channel = "third_party"
	}
	if channel == "" {
		switch {
		case client == "codex" && (evidence.ChatGPT || route.provider == "official" && route.quality == "exact"):
			channel = "personal_subscription"
		case client == "antigravity" && route.provider == "official" && route.quality == "exact":
			// The native sign-in is the subscription unless the call carries
			// evidence of an API key.
			channel = "personal_subscription"
		default:
			channel = "unknown"
		}
	}
	out := PricingSubscription{Channel: channel, Activity: evidence.Activity, Status: "unknown",
		QuotaEligibility: "unknown", QuotaReason: "policy_unverified", SubscriptionLongContext: "unknown"}
	switch channel {
	case "api_key", "third_party":
		out.Status, out.QuotaEligibility, out.QuotaReason = "metered", "excluded", "paid_channel"
		out.SubscriptionLongContext = "not_applicable"
	case "enterprise_usd":
		if slices.Contains(evidence.Eligibility, "enterprise_usd_codex_chatgpt_sign_in") {
			out.Status, out.QuotaEligibility, out.QuotaReason = "metered", "excluded", "paid_channel"
			out.SubscriptionLongContext = "not_applicable"
		}
	case "personal_subscription":
		out.Status, out.QuotaEligibility, out.QuotaReason = "included", "eligible", "included_observed"
	}
	return out
}

func (m billingModel) contextDependent(key string) bool {
	return slices.ContainsFunc(m.tiers["standard"], func(t billingTier) bool {
		return t.rates[key] != ""
	})
}

func (m billingModel) hasLongTier(tier string, context int64) bool {
	return slices.ContainsFunc(m.tiers[tier], func(b billingTier) bool { return context > b.over }) ||
		tier != "standard" && slices.ContainsFunc(m.tiers["standard"], func(b billingTier) bool { return context > b.over })
}

func componentPrice(prices map[string]string, key string) string {
	if raw := prices[key]; raw != "" {
		return raw
	}
	switch key {
	case "cache_read":
		return prices["cached_input"]
	case "cache_write":
		return prices["cache_write_5m"]
	default:
		return ""
	}
}

func (m billingModel) standardRate(context int64, key string) string {
	if raw := m.lookup("standard", context, key); raw != "" {
		return raw
	}
	return componentPrice(m.standard, key)
}

func overridePrice(overrides []readPriceRow, at time.Time, key string) (string, *readPriceRow) {
	for i := range overrides {
		row := &overrides[i]
		if at.Before(row.modelEffective) {
			continue
		}
		if raw := componentPrice(row.price.Prices, key); raw != "" {
			return raw, row
		}
	}
	return "", nil
}

// doubledOverride prices a one-hour write from an overridden input rate.
func doubledOverride(component PricingComponent, input string, row *readPriceRow, evaluation catalogEvaluation) (PricingComponent, *big.Rat, bool) {
	component.SourceURL = row.sourceURL
	component.RuleID = row.order.version
	if evaluation == catalogCoverage {
		return component, &availableRate, false
	}
	rate, _ := decimal(input)
	rate.Add(rate, rate)
	if evaluation == catalogDetails {
		raw := displayUnitRate(rate)
		component.Rate = &raw
	}
	return component, rate, false
}

var availableRate big.Rat // identity used only by the coverage check

func catalogRate(r invocationRules, at time.Time, s tariffSelection, model billingModel, token billingToken, speed *PricingPolicy, overrides []readPriceRow, evaluation catalogEvaluation) (PricingComponent, *big.Rat, bool) {
	component := PricingComponent{Kind: token.kind, Quantity: token.count, Unit: "token", Currency: pricingCurrency, SourceURL: model.source}
	key := token.kind
	if model.provider != "anthropic" && key == "cache_write_1h" {
		key = "cache_write"
	}
	if raw, row := overridePrice(overrides, at, key); raw != "" {
		component.SourceURL = row.sourceURL
		component.RuleID = row.order.version
		component.Rate = &raw
		if evaluation == catalogCoverage {
			return component, &availableRate, false
		}
		rate, _ := decimal(raw)
		return component, rate, false
	}
	if model.provider == "anthropic" && key == "cache_write_1h" && model.standard[key] == "" {
		key = "input"
		component.RuleID, component.SourceURL = "anthropic.cache-write-1h", anthropicPricingURL
	}
	historicalKey := key
	if token.kind == "cache_write_1h" && model.provider == "anthropic" {
		historicalKey = "cache_write_1h"
	} else if key == "cache_write" {
		historicalKey = "cache_write_5m"
		if model.provider == "openai" {
			historicalKey = "cache_write_30m"
		}
	}
	standardSelection := s
	standardSelection.historicalOnly, standardSelection.tier = true, "standard"
	standard := model.standardRate(*s.context, key)
	if len(model.legacy) != 0 {
		standard = ""
		var current string
		var source string
		for _, row := range model.legacy {
			if raw := componentPrice(row.price.Prices, key); raw != "" {
				if current == "" {
					current, source = raw, row.sourceURL
				}
				if !at.Before(row.modelEffective) && !at.Before(row.catalogEffective) {
					standard, component.SourceURL = raw, row.sourceURL
					break
				}
			}
		}
		if standard == "" {
			standard, component.SourceURL = current, source
		}
	}
	historical := r.selectTerm(standardSelection, at, tariffField{rate: historicalKey})
	// A dated one-hour write rate is final; an input rate stands for half of it.
	doubled := token.kind == "cache_write_1h" && key == "input"
	var override string
	var source *readPriceRow
	if doubled {
		override, source = overridePrice(overrides, at, key)
	}
	if historical.rule != nil {
		standard = historical.value
	} else if override != "" {
		return doubledOverride(component, override, source, evaluation)
	}
	raw, downgraded, dated := standard, false, historical.rule != nil
	var rate *big.Rat
	if s.tier != "standard" {
		raw, dated = model.lookup(s.tier, *s.context, key), false
		if raw == "" {
			raw, downgraded, dated = standard, true, historical.rule != nil
		} else if evaluation != catalogCoverage && !slices.ContainsFunc(model.tiers[s.tier], func(t billingTier) bool { return *s.context > t.over && t.rates[key] != "" }) {
			if first := model.standardRate(0, key); standard == first {
				base := model.values[first]
				dated = historical.rule != nil && base != nil && base.Sign() > 0
			} else if base, baseErr := decimal(first); baseErr == nil && base.Sign() > 0 {
				long, longErr := decimal(standard)
				short, shortErr := decimal(raw)
				if longErr == nil && shortErr == nil {
					rate, dated = short.Mul(short.Quo(short, base), long), historical.rule != nil
				}
			}
		}
	}
	if evaluation == catalogCoverage {
		if raw != "" {
			return component, &availableRate, downgraded
		}
		return component, nil, downgraded
	}
	if rate == nil && raw != "" {
		rate = model.values[raw]
		if rate == nil {
			rate, _ = decimal(raw)
		}
	}
	if rate == nil {
		return component, nil, downgraded
	}
	if dated {
		component.RuleID, component.SourceURL = historical.rule.ID, historical.rule.source.URL
		component.EffectiveFrom, component.EffectiveUntil = &historical.rule.Validity.From, historical.rule.Validity.To
	} else if override != "" {
		return doubledOverride(component, override, source, evaluation)
	} else if doubled {
		rate = new(big.Rat).Mul(rate, big.NewRat(2, 1))
	}
	if speed != nil {
		scale, _ := decimal(speed.Multiplier)
		rate = new(big.Rat).Mul(rate, scale)
		component.Modifier = speed
	}
	if evaluation == catalogDetails {
		if speed != nil || s.tier != "standard" || component.RuleID == "anthropic.cache-write-1h" {
			raw = displayUnitRate(rate)
		}
		component.Rate = &raw
	}
	if component.RuleID == "" {
		component.RuleID = "catalog." + model.id
	}
	return component, rate, downgraded
}

func billingLegacy(base, provider PricingAmount, event storedEvent, reasons []string) Result {
	result := Result{Tokens: event.Tokens, CatalogBaseCost: base.Amount, ProviderCost: provider.Amount,
		KnownCatalogBaseCost: "0.000000000", KnownProviderCost: "0.000000000", Unpriced: []string{}}
	if base.KnownAmount != nil {
		result.KnownCatalogBaseCost = *base.KnownAmount
	}
	if event.Client == openCodeUsageClient {
		result.ProviderCost = nil
	} else if provider.KnownAmount != nil {
		result.KnownProviderCost = *provider.KnownAmount
	}
	if base.Status != pricingComplete {
		result.Unpriced = append(result.Unpriced, reasons...)
	}
	return result
}
