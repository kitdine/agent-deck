package sessionorigin

import (
	"context"
	"slices"
	"time"

	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
)

// indexEvidence applies the rules that the session index alone decides. Every
// copy must agree, so one unread or contradicting copy keeps Work.
func indexEvidence(copies []store.SessionOriginSource, observers session.ObserverPaths) []Evidence {
	observer, local, guardian := true, true, false
	for _, item := range copies {
		facts := session.RecordFacts(item.RecordFacts)
		observer = observer && observers.Match(item.Project)
		local = local && item.Client == "claude" && facts.BackgroundCommands(item.Project)
		guardian = guardian || item.Client == "codex" && facts&session.FactGuardian != 0
	}
	if len(copies) == 0 {
		return nil
	}
	var out []Evidence
	add := func(rule string) {
		out = append(out, Evidence{Adapter: adapterFor(copies[0].Client), RuleVersion: rule, Purpose: PurposeAuxiliary, SourceToken: rule})
	}
	if observer {
		add(RuleClaudeMemObserverPathV1)
	}
	if local {
		add(RuleClaudeLocalCommandV2)
	}
	if guardian {
		add(RuleCodexGuardianReviewV1)
	}
	return out
}

// repairIndexFacts completes index rows that predate record facts and reports
// whether readable sources are left for a later pass.
func repairIndexFacts(ctx context.Context, sessions *store.Store) (bool, error) {
	repairs, err := session.PlanFactRepairs(ctx, sessions.DB)
	if err != nil || repairs.Empty() {
		return repairs.Pending, err
	}
	err = session.ApplyFactRepairs(ctx, sessions.DB, &repairs)
	return repairs.Pending, err
}

// rebindCorrectedBirths normalizes an active alias without consuming the
// history. A concurrent user write wins the revision check in core.
func rebindCorrectedBirths(ctx context.Context, core *store.Store, copies map[originKey][]store.SessionOriginSource) error {
	overrides, err := core.MatchedOriginOverrides(ctx)
	if err != nil {
		return err
	}
	var rebindings []store.OriginRebinding
	for _, override := range overrides {
		sources := copies[originKey{override.Client, override.SessionID}]
		to := BindingFor(override.Client, override.SessionID, BirthOf(sources))
		if override.BindingDigest != to.Digest && matchesSourceBirth(override, sources) {
			rebindings = append(rebindings, store.OriginRebinding{Client: override.Client, SessionID: override.SessionID,
				From: override.BindingDigest, Revision: override.Revision, To: to})
		}
	}
	return core.RebindOriginOverrides(ctx, rebindings)
}

func matchesSourceBirth(override store.OriginOverride, sources []store.SessionOriginSource) bool {
	return slices.ContainsFunc(sources, func(source store.SessionOriginSource) bool {
		return matchesCopyBirth(override, source.FirstAt, source.BirthAliases)
	})
}

func matchesCopyBirth(override store.OriginOverride, current, history string) bool {
	matches := func(value string) bool {
		if value == "" {
			return override.BindingDigest == BindingFor(override.Client, override.SessionID, Birth{}).Digest
		}
		at, err := time.Parse(time.RFC3339Nano, value)
		return err == nil && override.BindingDigest == BindingFor(override.Client, override.SessionID, Birth{StartedAt: at.UTC().Format(time.RFC3339Nano)}).Digest
	}
	return matches(current) || slices.ContainsFunc(session.BirthAliases(history), matches)
}
