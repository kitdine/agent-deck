package quota

import (
	"reflect"
	"testing"
	"time"
)

func antigravityValuationFixture(source Source) ValuationInput {
	t0 := time.Date(2026, 8, 18, 14, 28, 0, 0, time.UTC)
	endpoint := func(at time.Time, used float64) *ValuationEndpoint {
		e := &ValuationEndpoint{
			Source: source, ProbeStartedAt: at, ProbeCompletedAt: at, ObservedAt: at,
			AccountDigest: "same-account", AccountKeyID: "same-key", ContextGeneration: 3,
			Windows: []SampleWindow{{
				Pool: "fixture-pool",
				Window: Window{WindowKey: "fixture:five-hour", Label: "5-hour window", WindowMinutes: 300,
					UsedPercent: used, ResetsAt: t0.Add(time.Hour), Source: source},
			}},
		}
		if source == SourceAntigravityQuota {
			e.ProbeCompletedAt = at.Add(2 * time.Second)
			e.ObservedAt = at.Add(time.Second)
		}
		return e
	}
	before, after := endpoint(t0, 40), endpoint(t0.Add(time.Minute), 46)
	return ValuationInput{
		Client: ClientAntigravity, SessionID: "selected", Before: before, After: after,
		Calls: []ValuationCall{{
			Client: ClientAntigravity, SessionID: "selected", Pool: "fixture-pool", OccurredAt: before.ProbeCompletedAt.Add(time.Nanosecond),
			Eligibility: EligibilityIncluded, Currency: "USD", Amount: "0.900000000", PriceComplete: true,
		}},
	}
}

func TestAntigravitySampleValuationUsesPointsAndClosedIntervals(t *testing.T) {
	for _, source := range []Source{SourceAntigravityStatusLine, SourceAntigravityQuota} {
		t.Run(string(source), func(t *testing.T) {
			input := antigravityValuationFixture(source)
			result := EvaluateValuation(input)
			window := result.Windows[0]
			if result.Status != MeasurementComplete || result.Coverage != CoverageFull ||
				!result.StartedAt.Equal(input.Before.ObservedAt) || !result.FinishedAt.Equal(input.After.ObservedAt) ||
				!window.Before.ObservedAt.Equal(input.Before.ObservedAt) || !window.After.ObservedAt.Equal(input.After.ObservedAt) {
				t.Fatalf("observation dates or coverage = %+v, %+v", result, window)
			}
			if window.Estimate == nil || window.Estimate.Amount != "15.000000000" ||
				window.Estimate.BasisAmount != "0.900000000" || !reflect.DeepEqual(window.Assumptions, []ValuationAssumption{
				AssumeSessionUsesSampledAccount, AssumeAllChangeFromSelectedUsage, AssumeReportedUsageSettled, AssumeReportedPrecisionUnknown,
			}) {
				t.Fatalf("wrong conditional amount or assumptions: %+v", window)
			}
			precision := 1.0
			input.Before.Windows[0].PrecisionPP, input.After.Windows[0].PrecisionPP = &precision, &precision
			if estimate := EvaluateValuation(input).Windows[0].Estimate; estimate == nil ||
				estimate.Lower != "12.857142857" || estimate.Upper != "18.000000000" || estimate.Amount != "" {
				t.Fatalf("wrong quantized amount: %+v", estimate)
			}
			for _, at := range []time.Time{input.Before.ProbeStartedAt, input.Before.ProbeCompletedAt,
				input.After.ProbeStartedAt, input.After.ProbeCompletedAt} {
				input.Calls[0].OccurredAt = at
				result := EvaluateValuation(input)
				if result.Coverage != CoveragePortion || result.Windows[0].Reason != ValuationUnsettled {
					t.Fatalf("call on %s was treated as ordered: %+v, %+v", at, result, result.Windows[0])
				}
			}
			input.Calls[0].OccurredAt = time.Time{}
			if result := EvaluateValuation(input); result.Coverage != CoverageUnknown || result.Windows[0].Estimate != nil {
				t.Fatalf("call with unknown time = %+v", result)
			}
			input.Calls = nil
			if result := EvaluateValuation(input); result.Coverage != CoverageUnknown {
				t.Fatalf("measurement without calls = %+v", result)
			}
		})
	}
}

func TestAntigravitySampleValuationRequiresComparableWindowsAndPoolEvidence(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*ValuationInput)
		reason ValuationReason
	}{
		{"source changed", func(i *ValuationInput) {
			i.After.Source, i.After.Windows[0].Source = SourceAntigravityQuota, SourceAntigravityQuota
		}, ValuationWindowUnverified},
		{"no finish window", func(i *ValuationInput) { i.After.Windows = nil }, ValuationWindowMissing},
		{"duration unknown", func(i *ValuationInput) { i.Before.Windows[0].WindowMinutes = 0 }, ValuationWindowUnverified},
		{"reset unknown", func(i *ValuationInput) { i.Before.Windows[0].ResetsAt = time.Time{} }, ValuationWindowUnverified},
		{"observed outside bounds", func(i *ValuationInput) { i.After.ObservedAt = i.After.ProbeCompletedAt.Add(time.Second) }, ValuationWindowUnverified},
		{"different generation", func(i *ValuationInput) { i.After.ContextGeneration++ }, ValuationWindowUnverified},
		{"account changed under same key", func(i *ValuationInput) { i.After.AccountDigest = "different" }, ValuationAccountChanged},
		{"window pool unknown", func(i *ValuationInput) { i.Before.Windows[0].Pool = "" }, ValuationPoolUnresolved},
		{"call pool unknown even with one window", func(i *ValuationInput) { i.Calls[0].Pool = "" }, ValuationPoolUnresolved},
		{"intervening reset", func(i *ValuationInput) {
			i.Before.Windows[0].HasObservedResetAt = true
			i.Before.Windows[0].ObservedResetAt = i.Before.ObservedAt.Add(time.Second)
		}, ValuationResetDetected},
		{"other local use", func(i *ValuationInput) {
			other := i.Calls[0]
			other.SessionID = "other"
			i.Calls = append(i.Calls, other)
		}, ValuationOtherLocalUsage},
		{"mixed billing", func(i *ValuationInput) { i.Calls[0].Eligibility = EligibilityMixed }, ValuationMixedBilling},
		{"unpriced", func(i *ValuationInput) { i.Calls[0].PriceComplete = false }, ValuationPricingIncomplete},
		{"flat change", func(i *ValuationInput) { i.After.Windows[0].UsedPercent = i.Before.Windows[0].UsedPercent }, ValuationNoReliableDelta},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			input := antigravityValuationFixture(SourceAntigravityStatusLine)
			tc.mutate(&input)
			result := EvaluateValuation(input)
			w := result.Windows[0]
			if result.Status != MeasurementComplete || w.Reason != tc.reason || w.Estimate != nil {
				t.Fatalf("valuation reason = %+v, want %s", w, tc.reason)
			}
			if tc.reason == ValuationWindowUnverified && (len(w.Assumptions) != 0 || w.ObservedDeltaPP != nil) {
				t.Fatalf("incomparable endpoints reported a difference: %+v", w)
			}
		})
	}
	for _, key := range []string{"", "other-key"} {
		input := antigravityValuationFixture(SourceAntigravityStatusLine)
		input.After.AccountKeyID, input.After.AccountDigest = key, "different-digest"
		foreign, paid := input.Calls[0], input.Calls[0]
		foreign.Client = ClientClaude
		paid.Eligibility = EligibilityExcluded
		input.Calls = append(input.Calls, foreign, paid)
		w := EvaluateValuation(input).Windows[0]
		if w.Estimate == nil || w.Estimate.BasisAmount != "0.900000000" || w.Assumptions[0] != AssumeAccountUnverified {
			t.Fatalf("non-comparable account key %q or excluded calls: %+v", key, w)
		}
	}
}
