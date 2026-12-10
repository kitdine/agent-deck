package quota

const (
	PlanSourceClaudeAuthStatus      PlanSource = "claude_auth_status"
	PlanSourceClaudeLocalConfig     PlanSource = "claude_local_config"
	PlanSourceCodexAccountRead      PlanSource = "codex_account_read"
	PlanSourceCodexRateLimits       PlanSource = "codex_rate_limits"
	PlanSourceAntigravityStatusLine PlanSource = "antigravity_statusline"
	PlanSourceAntigravityQuota      PlanSource = "antigravity_quota"

	PlanKnown    PlanState = "known"
	PlanRawOnly  PlanState = "raw_only"
	PlanConflict PlanState = "conflict"
	PlanMissing  PlanState = "missing"

	PlanBasisMapping PlanBasis = "mapping"
	PlanBasisRaw     PlanBasis = "raw"

	claudeOrganizationTypeField          = "organizationType"
	claudeOrganizationRateLimitTierField = "organizationRateLimitTier"
)

type namedPlanField struct {
	name string
	planField
}

func (s PlanSources) localClaudeFields() [2]namedPlanField {
	return [2]namedPlanField{
		{claudeOrganizationTypeField, s.organizationType},
		{claudeOrganizationRateLimitTierField, s.organizationRateLimitTier},
	}
}

// ProjectPlan turns approved plan source facts into presentation values.
// Only safe vendor tokens appear in Raw.
func ProjectPlan(source PlanSource, sources PlanSources) PlanDisplay {
	result := PlanDisplay{Source: source, State: PlanMissing, Reason: PlanNotReported, Raw: []PlanRaw{}}
	fields := []namedPlanField{{"planType", sources.planType}}
	safe := safePlanToken
	switch source {
	case PlanSourceClaudeAuthStatus:
		fields = []namedPlanField{{"planTier", sources.planTier}, {"subscriptionType", sources.subscriptionType}}
	case PlanSourceClaudeLocalConfig:
		local := sources.localClaudeFields()
		fields = local[:]
	case PlanSourceAntigravityStatusLine, PlanSourceAntigravityQuota:
		fields = []namedPlanField{{"plan_tier", sources.planTier}}
		safe = safePlanName
	}
	for _, field := range fields {
		if field.rejected || (field.value != "" && !safe(field.value)) {
			result.Reason = PlanUnsafeValue
			result.Raw = []PlanRaw{}
			return result
		}
		if field.value != "" {
			result.Raw = append(result.Raw, PlanRaw{Field: field.name, Value: field.value})
		}
	}
	if len(result.Raw) == 0 {
		return result
	}
	result.Reason = ""
	raw := result.Raw[0].Value
	if source == PlanSourceClaudeAuthStatus && len(result.Raw) == 2 && raw != result.Raw[1].Value {
		result.State = PlanConflict
		return result
	}
	result.State, result.Basis, result.Name, result.ShortName = PlanRawOnly, PlanBasisRaw, raw, raw
	if source == PlanSourceClaudeAuthStatus && raw == "pro" {
		result.State, result.Basis, result.Name, result.ShortName = PlanKnown, PlanBasisMapping, "Claude Pro", "Pro"
	}
	if source == PlanSourceClaudeLocalConfig && len(result.Raw) == 2 && raw == "claude_max" && result.Raw[1].Value == "default_claude_max_5x" {
		result.State, result.Basis, result.Name, result.ShortName = PlanKnown, PlanBasisMapping, "Claude Max 5x", "Max 5x"
	}
	if (source == PlanSourceCodexAccountRead || source == PlanSourceCodexRateLimits) && raw == "prolite" {
		result.State, result.Basis, result.Name, result.ShortName = PlanKnown, PlanBasisMapping, "ChatGPT Pro 100", "Pro 100"
	}
	return result
}
