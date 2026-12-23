package quota

type quotaDescriptor struct {
	shapes   map[Source]string
	failures []string
}

// Return fresh collections so callers cannot change the registry. For
// unversioned responses use the existing decoder's type, field or grammar.
func descriptorFor(client Client) (quotaDescriptor, bool) {
	switch client {
	case ClientCodex:
		return quotaDescriptor{
			shapes:   map[Source]string{SourceCodex: "codexRateLimitsResult"},
			failures: []string{CodexFailureMalformed.String()},
		}, true
	case ClientClaude:
		return quotaDescriptor{
			shapes: map[Source]string{
				SourceClaudeLocalCache: "cachedUsageUtilization",
				SourceClaudeProse:      claudeProseLinePattern.String(),
			},
			failures: []string{string(DetailShapeInvalid), string(DetailMissingLine)},
		}, true
	case ClientAntigravity:
		return quotaDescriptor{
			shapes: map[Source]string{
				SourceAntigravityQuota:      registeredAntigravityProfiles.usage.id,
				SourceAntigravityStatusLine: "antigravityStatusLineV1",
			},
			failures: []string{string(antigravityUnsupported), string(antigravityUnknown)},
		}, true
	default:
		return quotaDescriptor{}, false
	}
}
