package quota

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"
)

func valuationFixture() ValuationInput {
	start := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	reset := start.Add(4 * time.Hour)
	window := SampleWindow{
		Window: Window{
			WindowKey: "codex", Label: "Five hours", Source: SourceCodex, WindowMinutes: 300,
			UsedPercent: 40, ResetsAt: reset,
		},
		Pool: "codex", Slot: "primary",
	}
	before := &ValuationEndpoint{
		ProbeStartedAt: start, ProbeCompletedAt: start.Add(time.Minute),
		Source: SourceCodex, AccountDigest: "sampled-account", Windows: []SampleWindow{window},
	}
	window.UsedPercent = 44
	after := &ValuationEndpoint{
		ProbeStartedAt: start.Add(20 * time.Minute), ProbeCompletedAt: start.Add(21 * time.Minute),
		Source: SourceCodex, AccountDigest: "sampled-account", Windows: []SampleWindow{window},
	}
	return ValuationInput{Client: ClientCodex, SessionID: "selected", Before: before, After: after,
		Calls: []ValuationCall{{
			Client: ClientCodex, SessionID: "selected", OccurredAt: start.Add(10 * time.Minute),
			Pool: "codex", Eligibility: EligibilityIncluded, Currency: "USD", Amount: "6.00", PriceComplete: true,
		}},
	}
}

func valuationWeeklyWindow(input *ValuationInput) {
	before := input.Before.Windows[0]
	before.WindowKey, before.Label, before.Slot = "codex_secondary", "Weekly", "secondary"
	before.WindowMinutes = 10080
	before.ResetsAt = before.ResetsAt.Add(72 * time.Hour)
	after := before
	after.UsedPercent = 42
	input.Before.Windows = append(input.Before.Windows, before)
	input.After.Windows = append(input.After.Windows, after)
}

func valuationRow(t *testing.T, input ValuationInput) WindowValuation {
	t.Helper()
	result := EvaluateValuation(input)
	if len(result.Windows) != 1 {
		t.Fatalf("got %d windows, want 1", len(result.Windows))
	}
	return result.Windows[0]
}

func assertObservedDelta(t *testing.T, row WindowValuation, want float64) {
	t.Helper()
	if row.ObservedDeltaPP == nil || *row.ObservedDeltaPP != want {
		t.Fatalf("expected observation %v pp, got %+v", want, row)
	}
}

func TestEvaluateValuationIndependentWindows(t *testing.T) {
	input := valuationFixture()
	valuationWeeklyWindow(&input)
	result := EvaluateValuation(input)
	if result.Version != 1 || result.Status != MeasurementComplete || result.Coverage != CoverageFull ||
		result.StartedAt == nil || !result.StartedAt.Equal(input.Before.ProbeStartedAt) ||
		result.FinishedAt == nil || !result.FinishedAt.Equal(input.After.ProbeCompletedAt) ||
		result.Period == nil || !result.Period.Start.Equal(input.Before.ProbeCompletedAt) ||
		!result.Period.End.Equal(input.After.ProbeStartedAt) || len(result.Windows) != 2 {
		t.Fatalf("unexpected measurement %+v", result)
	}
	for i, want := range []struct {
		key, amount string
		delta       float64
	}{{"codex", "150.000000000", 4}, {"codex_secondary", "300.000000000", 2}} {
		row := result.Windows[i]
		assertObservedDelta(t, row, want.delta)
		estimate := WindowEstimate{Currency: "USD", Amount: want.amount, BasisAmount: "6.000000000"}
		assumptions := []ValuationAssumption{AssumeSessionUsesSampledAccount,
			AssumeAllChangeFromSelectedUsage, AssumeReportedUsageSettled, AssumeReportedPrecisionUnknown}
		if row.WindowKey != want.key || row.Estimate == nil || *row.Estimate != estimate ||
			row.Reason != "" || !reflect.DeepEqual(row.Assumptions, assumptions) {
			t.Fatalf("unexpected valued window %+v, estimate %+v", row, row.Estimate)
		}
		if row.Before.UsedPercent != 40 || row.After.UsedPercent != 40+want.delta ||
			row.Before.Source != SourceCodex || row.After.Source != SourceCodex ||
			!row.Before.ObservedAt.Equal(input.Before.ProbeCompletedAt) ||
			!row.After.ObservedAt.Equal(input.After.ProbeCompletedAt) {
			t.Fatalf("wrong reading provenance: before %+v after %+v", row.Before, row.After)
		}
	}
	if !reflect.DeepEqual(result, EvaluateValuation(input)) {
		t.Fatal("same input yielded a different result")
	}
}

func TestEvaluateValuationMeasurementStates(t *testing.T) {
	input := valuationFixture()
	missing := EvaluateValuation(ValuationInput{})
	if missing.Status != MeasurementMissing || missing.Coverage != CoverageUnknown ||
		missing.StartedAt != nil || missing.FinishedAt != nil || missing.Windows == nil || len(missing.Windows) != 0 {
		t.Fatalf("unexpected missing result %+v", missing)
	}

	finish := input.After
	input.After = nil
	active := EvaluateValuation(input)
	if active.Status != MeasurementActive || active.Coverage != CoverageUnknown ||
		active.StartedAt == nil || active.FinishedAt != nil || len(active.Windows) != 1 {
		t.Fatalf("unexpected active result %+v", active)
	}
	row := active.Windows[0]
	if row.Reason != ValuationMeasurementInProgress || row.Before == nil || row.After != nil ||
		row.Estimate != nil || row.ObservedDeltaPP != nil {
		t.Fatalf("unexpected active window %+v", row)
	}

	input.After = finish
	input.After.Windows[0].WindowKey = "finish_only"
	result := EvaluateValuation(input)
	if result.Status != MeasurementComplete || len(result.Windows) != 2 {
		t.Fatalf("unexpected complete result %+v", result)
	}
	first, second := result.Windows[0], result.Windows[1]
	if first.WindowKey != "codex" || first.Before == nil || first.After != nil ||
		second.WindowKey != "finish_only" || second.Before != nil || second.After == nil {
		t.Fatalf("expected before-only then after-only, got %+v", result.Windows)
	}
	for _, row := range result.Windows {
		if row.Reason != ValuationWindowMissing || row.ObservedDeltaPP != nil || row.Estimate != nil {
			t.Fatalf("unexpected unpaired window %+v", row)
		}
	}
}

func TestEvaluateValuationRejectsIncomparableObservations(t *testing.T) {
	tests := []struct {
		name   string
		change func(*ValuationInput)
		reason ValuationReason
	}{
		{"missing Codex account", func(in *ValuationInput) { in.Before.AccountDigest = "" }, ValuationWindowUnverified},
		{"different Codex account", func(in *ValuationInput) { in.After.AccountDigest = "different" }, ValuationAccountChanged},
		{"different pool", func(in *ValuationInput) { in.After.Windows[0].Pool = "review" }, ValuationPoolUnresolved},
		{"different slot", func(in *ValuationInput) { in.After.Windows[0].Slot = "secondary" }, ValuationWindowUnverified},
		{"different length", func(in *ValuationInput) { in.After.Windows[0].WindowMinutes *= 2 }, ValuationWindowUnverified},
		{"duplicate key", func(in *ValuationInput) { in.After.Windows = append(in.After.Windows, in.After.Windows[0]) }, ValuationWindowUnverified},
		{"probes reversed", func(in *ValuationInput) { in.Before, in.After = in.After, in.Before }, ValuationWindowUnverified},
		{"probes overlap", func(in *ValuationInput) { in.After.ProbeStartedAt = in.Before.ProbeStartedAt }, ValuationWindowUnverified},
		{"end before start", func(in *ValuationInput) { in.After.ProbeCompletedAt = in.Before.ProbeStartedAt }, ValuationWindowUnverified},
		{"missing reset", func(in *ValuationInput) { in.After.Windows[0].ResetsAt = time.Time{} }, ValuationWindowUnverified},
		{"known ambiguous reset time", func(in *ValuationInput) { in.After.Windows[0].ResetTimeAmbiguous = true }, ValuationWindowUnverified},
		{"known ambiguous chronology", func(in *ValuationInput) { in.Evidence.ClockAmbiguous = true }, ValuationWindowUnverified},
		{"observed at reset anchor", func(in *ValuationInput) {
			in.Before.Windows[0].ResetsAt = in.After.ProbeCompletedAt
			in.After.Windows[0].ResetsAt = in.After.ProbeCompletedAt
		}, ValuationWindowUnverified},
		{"probe starts before window", func(in *ValuationInput) {
			in.Before.Windows[0].ResetsAt = in.Before.ProbeCompletedAt.Add(5 * time.Hour)
		}, ValuationWindowUnverified},
		{"source changed and returned", func(in *ValuationInput) { in.Evidence.SourceChanged = true }, ValuationWindowUnverified},
		{"source replaced", func(in *ValuationInput) { in.After.Source = SourceClaudeStatusLine }, ValuationWindowUnverified},
		{"window source differs from its probe", func(in *ValuationInput) { in.After.Windows[0].Source = SourceClaudeProse }, ValuationWindowUnverified},
		{"nonfinite percentage", func(in *ValuationInput) { in.After.Windows[0].UsedPercent = math.NaN() }, ValuationWindowUnverified},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := valuationFixture()
			tt.change(&input)
			row := valuationRow(t, input)
			if row.Estimate != nil || row.ObservedDeltaPP != nil || row.Reason != tt.reason {
				t.Fatalf("unexpected unpaired window %+v, want %q", row, tt.reason)
			}
		})
	}
}

func TestEvaluateValuationRetainsDeltaForDifferentCallAccount(t *testing.T) {
	input := valuationFixture()
	input.Calls[0].AccountDigest = "different"
	row := valuationRow(t, input)
	assertObservedDelta(t, row, 4)
	if row.Reason != ValuationAccountChanged || row.Estimate != nil {
		t.Fatalf("unexpected valuation with a different call account: %+v", row)
	}
}

func TestEvaluateValuationClaudeAccountAndAnchor(t *testing.T) {
	input := valuationFixture()
	input.Client, input.Calls[0].Client = ClientClaude, ClientClaude
	input.Calls[0].Pool = "claude"
	for _, endpoint := range []*ValuationEndpoint{input.Before, input.After} {
		endpoint.AccountDigest = ""
		endpoint.Source, endpoint.Windows[0].Source = SourceClaudeProse, SourceClaudeProse
		endpoint.Windows[0].WindowKey = ClaudeWindowFiveHour
		endpoint.Windows[0].Pool = "claude"
	}
	input.After.Windows[0].ResetsAt = input.After.Windows[0].ResetsAt.In(time.FixedZone("offset", -5*3600))
	row := valuationRow(t, input)
	assertObservedDelta(t, row, 4)
	wantAssumptions := []ValuationAssumption{AssumeAccountUnverified, AssumeAllChangeFromSelectedUsage,
		AssumeReportedUsageSettled, AssumeReportedPrecisionUnknown}
	if row.Estimate == nil || row.Estimate.Amount != "150.000000000" ||
		row.Reason != "" || !reflect.DeepEqual(row.Assumptions, wantAssumptions) {
		t.Fatalf("unexpected Claude estimate %+v", row)
	}
	input.Evidence.AccountChanged = true
	row = valuationRow(t, input)
	if row.Estimate != nil || row.ObservedDeltaPP != nil || row.Reason != ValuationAccountChanged {
		t.Fatalf("known Claude account switch: %+v", row)
	}

	input.Evidence.AccountChanged = false
	anchor := input.After.Windows[0].ResetsAt
	input.After.Windows[0].ResetsAt = anchor.Add(time.Minute)
	row = valuationRow(t, input)
	if row.Estimate != nil || row.ObservedDeltaPP != nil || row.Reason != ValuationResetDetected {
		t.Fatalf("distinct Claude minute anchors: %+v", row)
	}

	input.After.Windows[0].ResetsAt = anchor.Add(time.Second)
	row = valuationRow(t, input)
	if row.Estimate != nil || row.ObservedDeltaPP != nil || row.Reason != ValuationWindowUnverified {
		t.Fatalf("invalid finer-grained Claude anchor: %+v", row)
	}

	input.After.Windows[0].ResetsAt = anchor
	input.After.Source, input.After.Windows[0].Source = SourceClaudeStatusLine, SourceClaudeStatusLine
	row = valuationRow(t, input)
	if row.Estimate != nil || row.ObservedDeltaPP != nil || row.Reason != ValuationWindowUnverified {
		t.Fatalf("Claude prose mixed with status line: %+v", row)
	}
	input.Before.Source, input.Before.Windows[0].Source = SourceClaudeStatusLine, SourceClaudeStatusLine
	row = valuationRow(t, input)
	if row.Estimate != nil || row.ObservedDeltaPP != nil || row.Reason != ValuationWindowUnverified {
		t.Fatalf("status line used as explicit Claude sample: %+v", row)
	}
}

func TestEvaluateValuationWindowResetIsScoped(t *testing.T) {
	for _, how := range []string{"scheduled anchor changed", "intervening reset", "start probe reset", "finish probe reset"} {
		t.Run(how, func(t *testing.T) {
			input := valuationFixture()
			valuationWeeklyWindow(&input)
			// The unchanged weekly window can use its own UTC second anchor.
			weekly := &input.After.Windows[1]
			weekly.ResetsAt = weekly.ResetsAt.In(time.FixedZone("offset", 3*3600)).Add(time.Nanosecond)
			switch how {
			case "scheduled anchor changed":
				input.Before.Windows[0].ResetsAt = input.Before.ProbeStartedAt.Add(12 * time.Minute)
				input.After.Windows[0].ResetsAt = input.Before.Windows[0].ResetsAt.Add(5 * time.Hour)
			case "intervening reset":
				input.After.Windows[0].ObservedResetAt = input.Calls[0].OccurredAt
				input.After.Windows[0].HasObservedResetAt = true
			case "start probe reset":
				input.Before.Windows[0].ResetObserved = true
			case "finish probe reset":
				input.After.Windows[0].ResetObserved = true
			}
			windows := EvaluateValuation(input).Windows
			short, week := windows[0], windows[1]
			if short.Reason != ValuationResetDetected || short.ObservedDeltaPP != nil || short.Estimate != nil ||
				short.Before == nil || short.After == nil {
				t.Fatalf("reset window %+v", short)
			}
			assertObservedDelta(t, week, 2)
			if week.Estimate == nil || week.Estimate.Amount != "300.000000000" || week.Reason != "" {
				t.Fatalf("reset affected unrelated weekly window %+v", week)
			}
		})
	}
	input := valuationFixture()
	input.After.Windows[0].ObservedResetAt = input.Before.ProbeStartedAt.Add(-time.Hour)
	input.After.Windows[0].HasObservedResetAt = true
	if row := valuationRow(t, input); row.Estimate == nil || row.Reason != "" {
		t.Fatalf("sticky reset from before observation blocked valuation: %+v", row)
	}
}

func TestEvaluateValuationPriceAndDenominator(t *testing.T) {
	one, tenth, invalid := 1.0, 0.1, math.Inf(1)
	tests := []struct {
		name     string
		change   func(*ValuationInput)
		delta    float64
		reason   ValuationReason
		estimate *WindowEstimate
	}{
		{"nearest one point", func(in *ValuationInput) {
			in.Before.Windows[0].PrecisionPP, in.After.Windows[0].PrecisionPP = &one, &one
		}, 4, "", &WindowEstimate{Currency: "USD", Lower: "120.000000000", Upper: "200.000000000", BasisAmount: "6.000000000"}},
		{"clipped range at zero", func(in *ValuationInput) {
			in.Before.Windows[0].UsedPercent, in.After.Windows[0].UsedPercent = 0, 4
			in.Before.Windows[0].PrecisionPP, in.After.Windows[0].PrecisionPP = &one, &one
		}, 4, "", &WindowEstimate{Currency: "USD", Lower: "133.333333333", Upper: "200.000000000", BasisAmount: "6.000000000"}},
		{"one unknown rounding increment", func(in *ValuationInput) {
			in.After.Windows[0].PrecisionPP = &one
		}, 4, "", &WindowEstimate{Currency: "USD", Amount: "150.000000000", BasisAmount: "6.000000000"}},
		{"rounded denominator touches zero", func(in *ValuationInput) {
			in.After.Windows[0].UsedPercent = 41
			in.Before.Windows[0].PrecisionPP, in.After.Windows[0].PrecisionPP = &one, &one
		}, 1, ValuationNoReliableDelta, nil},
		{"fractional rounded denominator touches zero", func(in *ValuationInput) {
			in.Before.Windows[0].UsedPercent, in.After.Windows[0].UsedPercent = 2.2, 2.3
			in.Before.Windows[0].PrecisionPP, in.After.Windows[0].PrecisionPP = &tenth, &tenth
		}, 0.1, ValuationNoReliableDelta, nil},
		{"unknown precision at saturation", func(in *ValuationInput) {
			in.After.Windows[0].UsedPercent = 100
		}, 60, ValuationSaturated, nil},
		{"rounded at saturation", func(in *ValuationInput) {
			in.After.Windows[0].UsedPercent = 100
			in.Before.Windows[0].PrecisionPP, in.After.Windows[0].PrecisionPP = &one, &one
		}, 60, ValuationSaturated, nil},
		{"zero denominator", func(in *ValuationInput) { in.After.Windows[0].UsedPercent = 40 }, 0, ValuationNoReliableDelta, nil},
		{"negative denominator", func(in *ValuationInput) { in.After.Windows[0].UsedPercent = 39 }, -1, ValuationNoReliableDelta, nil},
		{"invalid precision", func(in *ValuationInput) { in.After.Windows[0].PrecisionPP = &invalid }, 4, ValuationNoReliableDelta, nil},
		{"known zero dollar", func(in *ValuationInput) { in.Calls[0].Amount = "0" }, 4, ValuationNoReliableDelta, nil},
		{"no price", func(in *ValuationInput) { in.Calls[0].Amount, in.Calls[0].PriceComplete = "", false }, 4, ValuationPricingIncomplete, nil},
		{"no currency", func(in *ValuationInput) { in.Calls[0].Currency = "" }, 4, ValuationPricingIncomplete, nil},
		{"malformed decimal", func(in *ValuationInput) { in.Calls[0].Amount = "6/1" }, 4, ValuationPricingIncomplete, nil},
		{"observed ambiguity and incomplete price", func(in *ValuationInput) {
			in.After.Windows[0].UsedPercent = 40
			in.Calls[0].PriceComplete = false
		}, 0, ValuationPricingIncomplete, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := valuationFixture()
			tt.change(&input)
			row := valuationRow(t, input)
			assertObservedDelta(t, row, tt.delta)
			if !reflect.DeepEqual(row.Estimate, tt.estimate) || row.Reason != tt.reason {
				t.Fatalf("estimate %+v reason %q, want %+v and %q", row.Estimate, row.Reason, tt.estimate, tt.reason)
			}
			if row.Estimate == nil && len(row.Assumptions) != 0 {
				t.Fatalf("a missing estimate carried estimate assumptions %+v", row)
			}
			if tt.name == "known zero dollar" &&
				!reflect.DeepEqual(row.KnownBasis, []ValuationAmount{{"USD", "0.000000000"}}) {
				t.Fatalf("known zero basis not retained: %+v", row.KnownBasis)
			}
		})
	}
}

func TestEvaluateValuationEligibilityCompetitionAndPartialScope(t *testing.T) {
	input := valuationFixture()
	input.Calls[0].Eligibility = EligibilityUnknown
	prior := input.Calls[0]
	prior.OccurredAt = input.Before.ProbeStartedAt.Add(-time.Minute)
	prior.Amount = "18"
	excluded := input.Calls[0]
	excluded.Eligibility, excluded.Currency, excluded.Amount = EligibilityExcluded, "EUR", ""
	unrelated := input.Calls[0]
	unrelated.SessionID, unrelated.Pool = "other", "review"
	otherAccount := input.Calls[0]
	otherAccount.SessionID, otherAccount.AccountDigest = "other", "different"
	otherClient := input.Calls[0]
	otherClient.Client = ClientClaude
	later := input.Calls[0]
	later.OccurredAt = input.After.ProbeCompletedAt.Add(time.Minute)
	input.Calls = append(input.Calls, prior, excluded, unrelated, otherAccount, otherClient, later)
	result := EvaluateValuation(input)
	row := result.Windows[0]
	if result.Coverage != CoveragePortion || row.Estimate == nil || row.Estimate.BasisAmount != "6.000000000" ||
		len(row.Assumptions) == 0 || row.Assumptions[len(row.Assumptions)-1] != AssumeSubscriptionScope {
		t.Fatalf("unexpected partial result %+v, row %+v", result, row)
	}
	input.Calls[0].Eligibility = EligibilityExcluded
	row = valuationRow(t, input)
	assertObservedDelta(t, row, 4)
	if row.Estimate != nil || row.Reason != ValuationNoReliableDelta || len(row.KnownBasis) != 0 || len(row.Assumptions) != 0 {
		t.Fatalf("excluded-only numerator produced a value or assumption: %+v", row)
	}

	input.Calls[0].Eligibility = EligibilityIncluded
	local := input.Calls[0]
	local.SessionID, local.Pool, local.Eligibility = "other", "", EligibilityUnknown
	input.Calls = append(input.Calls, local)
	row = valuationRow(t, input)
	assertObservedDelta(t, row, 4)
	if row.Estimate != nil || row.Reason != ValuationOtherLocalUsage ||
		!reflect.DeepEqual(row.KnownBasis, []ValuationAmount{{"USD", "6.000000000"}}) {
		t.Fatalf("known local competition result %+v", row)
	}
}

func TestEvaluateValuationPoolMapping(t *testing.T) {
	input := valuationFixture()
	reviewBefore, reviewAfter := input.Before.Windows[0], input.After.Windows[0]
	reviewBefore.WindowKey, reviewBefore.Pool = "review", "review"
	reviewAfter.WindowKey, reviewAfter.Pool = "review", "review"
	input.Before.Windows = append(input.Before.Windows, reviewBefore)
	input.After.Windows = append(input.After.Windows, reviewAfter)
	input.Calls[0].Pool = ""
	for _, row := range EvaluateValuation(input).Windows {
		assertObservedDelta(t, row, 4)
		if row.Estimate != nil || row.Reason != ValuationPoolUnresolved {
			t.Fatalf("unresolved pool produced %+v", row)
		}
	}

	input.Calls[0].Pool = "codex"
	review := input.Calls[0]
	review.Pool, review.Amount = "review", "3"
	input.Calls = append(input.Calls, review)
	rows := EvaluateValuation(input).Windows
	if rows[0].Estimate == nil || rows[0].Estimate.Amount != "150.000000000" ||
		rows[1].Estimate == nil || rows[1].Estimate.Amount != "75.000000000" {
		t.Fatalf("explicit pool mapping produced %+v", rows)
	}
	input.Calls[0].Pool = ""
	input.Before.Windows, input.After.Windows = input.Before.Windows[:1], input.After.Windows[:1]
	row := valuationRow(t, input)
	if row.Estimate == nil || row.Estimate.BasisAmount != "6.000000000" {
		t.Fatalf("single possible pool did not match: %+v", row)
	}
}

func TestEvaluateValuationReasonPrecedence(t *testing.T) {
	input := valuationFixture()
	competing := input.Calls[0]
	competing.SessionID = "other"
	mixed := input.Calls[0]
	mixed.Eligibility = EligibilityMixed
	incomplete := input.Calls[0]
	incomplete.Amount, incomplete.PriceComplete = "1.25", false
	foreign := input.Calls[0]
	foreign.Currency, foreign.Amount = "EUR", "2"
	input.Calls = append(input.Calls, foreign, incomplete, mixed, competing)
	input.After.Windows[0].UsedPercent = 40
	input.Evidence = ValuationEvidence{SourceChanged: true, AccountChanged: true, Unsettled: true}
	input.After.Windows[0].ResetObserved = true

	tests := []struct {
		want   ValuationReason
		remove func()
		delta  bool
	}{
		{ValuationWindowUnverified, func() { input.Evidence.SourceChanged = false }, false},
		{ValuationAccountChanged, func() { input.Evidence.AccountChanged = false }, false},
		{ValuationResetDetected, func() { input.After.Windows[0].ResetObserved = false }, false},
		{ValuationOtherLocalUsage, func() { input.Calls = input.Calls[:4] }, true},
		{ValuationUnsettled, func() { input.Evidence.Unsettled = false }, true},
		{ValuationMixedBilling, func() { input.Calls = input.Calls[:3] }, true},
		{ValuationPricingIncomplete, func() { input.Calls = input.Calls[:2] }, true},
		{ValuationCurrencyMismatch, func() { input.Calls = input.Calls[:1] }, true},
		{ValuationNoReliableDelta, func() {}, true},
	}
	for _, tt := range tests {
		t.Run(string(tt.want), func(t *testing.T) {
			row := valuationRow(t, input)
			if row.Reason != tt.want || row.Estimate != nil || (row.ObservedDeltaPP != nil) != tt.delta {
				t.Fatalf("got %+v, want %q without estimate, delta present %t", row, tt.want, tt.delta)
			}
			if tt.want == ValuationPricingIncomplete {
				want := []ValuationAmount{{"EUR", "2.000000000"}, {"USD", "7.250000000"}}
				if !reflect.DeepEqual(row.KnownBasis, want) {
					t.Fatalf("known partial totals %+v, want %+v", row.KnownBasis, want)
				}
			}
		})
		tt.remove()
	}
}

func TestEvaluateValuationProbeAcquisitionBoundaries(t *testing.T) {
	input := valuationFixture()
	times := []struct {
		name string
		at   time.Time
		want ValuationReason
	}{
		{"call at begin completion", input.Before.ProbeCompletedAt, ""},
		{"call during begin", input.Before.ProbeStartedAt.Add(time.Second), ValuationUnsettled},
		{"call at finish start", input.After.ProbeStartedAt, ValuationUnsettled},
		{"call during finish", input.After.ProbeStartedAt.Add(time.Second), ValuationUnsettled},
		{"call at finish completion", input.After.ProbeCompletedAt, ValuationUnsettled},
		{"call has unknown chronology", time.Time{}, ValuationUnsettled},
	}
	for _, tt := range times {
		t.Run(tt.name, func(t *testing.T) {
			input.Calls[0].OccurredAt = tt.at
			row := valuationRow(t, input)
			assertObservedDelta(t, row, 4)
			if row.Reason != tt.want || (row.Estimate == nil) != (tt.want != "") {
				t.Fatalf("unexpected valuation at %v: %+v", tt.at, row)
			}
		})
	}
}

func TestEvaluateValuationCompetingProbeCalls(t *testing.T) {
	fixture := valuationFixture()
	tests := []struct {
		name    string
		at      time.Time
		account string
		want    ValuationReason
	}{
		{"during begin", fixture.Before.ProbeStartedAt.Add(time.Second), fixture.Before.AccountDigest, ValuationOtherLocalUsage},
		{"during finish", fixture.After.ProbeStartedAt.Add(time.Second), fixture.Before.AccountDigest, ValuationOtherLocalUsage},
		{"unknown chronology", time.Time{}, fixture.Before.AccountDigest, ValuationOtherLocalUsage},
		{"different account during finish", fixture.After.ProbeStartedAt.Add(time.Second), "different", ""},
		{"after finish", fixture.After.ProbeCompletedAt.Add(time.Second), fixture.Before.AccountDigest, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := valuationFixture()
			competingCall := input.Calls[0]
			competingCall.SessionID = "other"
			competingCall.OccurredAt = tt.at
			competingCall.AccountDigest = tt.account
			input.Calls = append(input.Calls, competingCall)
			row := valuationRow(t, input)
			assertObservedDelta(t, row, 4)
			if row.Reason != tt.want || (row.Estimate == nil) != (tt.want != "") {
				t.Fatalf("unexpected valuation with competing call at %v: %+v", tt.at, row)
			}
		})
	}
}

func TestEvaluateValuationWireDistinguishesZeroFromAbsent(t *testing.T) {
	input := valuationFixture()
	input.After.Windows[0].UsedPercent = 40
	window := valuationRow(t, input)
	encoded, err := json.Marshal(window)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["observed_delta_pp"]) != "0" || string(fields["reason"]) != `"no_reliable_delta"` ||
		fields["estimate"] != nil || fields["KnownBasis"] != nil {
		t.Fatalf("unexpected zero-observation wire %s", encoded)
	}

	input.After.AccountDigest = ""
	encoded, err = json.Marshal(valuationRow(t, input))
	if err != nil {
		t.Fatal(err)
	}
	fields = nil
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["observed_delta_pp"] != nil || fields["estimate"] != nil || fields["before"] == nil || fields["after"] == nil {
		t.Fatalf("unexpected unknown-observation wire %s", encoded)
	}
}

// claudeValuationFixture is the $6, 40→44 measurement on both shared windows.
func claudeValuationFixture(before, after Source, beforeDigest, afterDigest string) ValuationInput {
	input := valuationFixture()
	input.Client, input.Calls[0].Client, input.Calls[0].Pool = ClientClaude, ClientClaude, "claude"
	input.Before.Source, input.After.Source = before, after
	input.Before.AccountDigest, input.After.AccountDigest = beforeDigest, afterDigest
	for _, endpoint := range []*ValuationEndpoint{input.Before, input.After} {
		if endpoint.Source == SourceClaudeLocalCache {
			endpoint.ObservedAt = endpoint.ProbeStartedAt.Add(30 * time.Second)
		}
		window := &endpoint.Windows[0]
		window.WindowKey, window.Slot, window.Pool, window.Source = ClaudeWindowFiveHour, ClaudeWindowFiveHour, "claude", endpoint.Source
		weekly := *window
		weekly.WindowKey, weekly.Slot, weekly.WindowMinutes = ClaudeWindowSevenDay, ClaudeWindowSevenDay, 10080
		weekly.ResetsAt = weekly.ResetsAt.Add(72 * time.Hour)
		endpoint.Windows = append(endpoint.Windows, weekly)
	}
	return input
}

func addClaudeModelWindow(input *ValuationInput, before, after float64) {
	for i, endpoint := range []*ValuationEndpoint{input.Before, input.After} {
		window := endpoint.Windows[1]
		window.WindowKey, window.Slot, window.Pool = "seven_day_model:fable", "seven_day_model:fable", "claude:fable"
		window.UsedPercent = []float64{before, after}[i]
		endpoint.Windows = append(endpoint.Windows, window)
	}
}

func TestEvaluateValuationClaudeEndpointCombinations(t *testing.T) {
	const local, prose = SourceClaudeLocalCache, SourceClaudeProse
	common := []ValuationAssumption{AssumeAllChangeFromSelectedUsage, AssumeReportedUsageSettled, AssumeReportedPrecisionUnknown}
	for _, tc := range []struct {
		name                      string
		before, after             Source
		beforeDigest, afterDigest string
		reason                    ValuationReason
		account                   ValuationAssumption
	}{
		{name: "structured same account", before: local, after: local, beforeDigest: "a", afterDigest: "a", account: AssumeSessionUsesSampledAccount},
		{name: "structured different account", before: local, after: local, beforeDigest: "a", afterDigest: "b", reason: ValuationAccountChanged},
		{name: "text", before: prose, after: prose, account: AssumeAccountUnverified},
		{name: "structured then text", before: local, after: prose, beforeDigest: "a", reason: ValuationWindowUnverified},
		{name: "text then structured", before: prose, after: local, afterDigest: "a", reason: ValuationWindowUnverified},
		{name: "structured without start digest", before: local, after: local, afterDigest: "a", account: AssumeAccountUnverified},
		{name: "structured without finish digest", before: local, after: local, beforeDigest: "a", account: AssumeAccountUnverified},
		{name: "structured without digests", before: local, after: local, account: AssumeAccountUnverified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := EvaluateValuation(claudeValuationFixture(tc.before, tc.after, tc.beforeDigest, tc.afterDigest)).Windows
			if len(rows) != 2 {
				t.Fatalf("windows = %+v", rows)
			}
			for _, row := range rows {
				if row.Reason != tc.reason {
					t.Fatalf("row = %+v, want reason %q", row, tc.reason)
				}
				if tc.reason != "" {
					if row.Estimate != nil || row.ObservedDeltaPP != nil || len(row.Assumptions) != 0 {
						t.Fatalf("blocked row = %+v", row)
					}
					continue
				}
				assertObservedDelta(t, row, 4)
				if row.Estimate == nil || *row.Estimate != (WindowEstimate{Currency: "USD", Amount: "150.000000000", BasisAmount: "6.000000000"}) ||
					!reflect.DeepEqual(row.Assumptions, append([]ValuationAssumption{tc.account}, common...)) {
					t.Fatalf("valued row = %+v, %+v", row, row.Estimate)
				}
			}
		})
	}
}

func TestEvaluateValuationRejectsUnsupportedStructuredSource(t *testing.T) {
	input := valuationFixture()
	for _, endpoint := range []*ValuationEndpoint{input.Before, input.After} {
		endpoint.Source, endpoint.Windows[0].Source = SourceClaudeLocalCache, SourceClaudeLocalCache
		endpoint.ObservedAt = endpoint.ProbeStartedAt.Add(30 * time.Second)
	}
	if result := EvaluateValuation(input); result.Period == nil {
		t.Fatal("fixture has no ordered interval")
	}
	if row := valuationRow(t, input); row.Reason != ValuationWindowUnverified || row.Estimate != nil {
		t.Fatalf("Codex accepted a Claude cache endpoint: %+v", row)
	}
}

func TestEvaluateValuationModelWindowKeepsSharedRows(t *testing.T) {
	for _, source := range []Source{SourceClaudeLocalCache, SourceClaudeProse} {
		for _, callPool := range []string{"claude", ""} {
			input := claudeValuationFixture(source, source, "a", "a")
			input.Calls[0].Pool = callPool
			want := EvaluateValuation(input).Windows
			if want[0].Estimate == nil {
				t.Fatalf("shared fixture = %+v", want)
			}
			addClaudeModelWindow(&input, 10, 13)
			got := EvaluateValuation(input).Windows
			if len(got) != 3 || !reflect.DeepEqual(got[:2], want) {
				t.Fatalf("%s call pool %q: model window changed shared rows: %+v, want %+v", source, callPool, got, want)
			}
			model := got[2]
			assertObservedDelta(t, model, 3)
			if model.Reason != ValuationPoolUnresolved || model.Pool != "claude:fable" || model.Estimate != nil || model.KnownBasis != nil {
				t.Fatalf("model row = %+v", model)
			}
		}
	}
}

func TestEvaluateValuationModelWindowReasonOrder(t *testing.T) {
	const local = SourceClaudeLocalCache
	for _, tc := range []struct {
		name   string
		change func(*ValuationInput)
		reason ValuationReason
		delta  bool
	}{
		{"missing measurement endpoint", func(in *ValuationInput) { in.After = nil }, ValuationMeasurementInProgress, false},
		{"missing window", func(in *ValuationInput) { in.After.Windows = in.After.Windows[:2] }, ValuationWindowMissing, false},
		{"missing reset", func(in *ValuationInput) { in.After.Windows[2].ResetsAt = time.Time{} }, ValuationWindowUnverified, false},
		{"mixed sources", func(in *ValuationInput) { in.After.Source = SourceClaudeProse }, ValuationWindowUnverified, false},
		{"account changed", func(in *ValuationInput) { in.After.AccountDigest = "b" }, ValuationPoolUnresolved, false},
		{"reset", func(in *ValuationInput) { in.After.Windows[2].ResetObserved = true }, ValuationPoolUnresolved, false},
		{"account unverified", func(in *ValuationInput) { in.After.AccountDigest = "" }, ValuationPoolUnresolved, true},
		{"no change", func(in *ValuationInput) { in.After.Windows[2].UsedPercent = 10 }, ValuationPoolUnresolved, true},
		{"other local usage", func(in *ValuationInput) {
			other := in.Calls[0]
			other.SessionID = "other"
			in.Calls = append(in.Calls, other)
		}, ValuationPoolUnresolved, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := claudeValuationFixture(local, local, "a", "a")
			addClaudeModelWindow(&input, 10, 13)
			tc.change(&input)
			rows := EvaluateValuation(input).Windows
			row := rows[len(rows)-1]
			if row.WindowKey != "seven_day_model:fable" || row.Reason != tc.reason || (row.ObservedDeltaPP != nil) != tc.delta || row.Estimate != nil {
				t.Fatalf("row = %+v, want %s with delta %t", row, tc.reason, tc.delta)
			}
		})
	}
}

func TestEvaluateValuationClaudeLocalResetTolerance(t *testing.T) {
	const local, prose = SourceClaudeLocalCache, SourceClaudeProse
	for _, tc := range []struct {
		name   string
		source Source
		drift  time.Duration
		reset  bool
	}{
		{"sub-second across the hour", local, -time.Microsecond, false},
		{"sub-second", local, 400 * time.Millisecond, false},
		{"seconds earlier", local, -2 * time.Second, false},
		{"below the tolerance", local, 14*time.Minute + 59*time.Second, false},
		{"below the tolerance earlier", local, -14*time.Minute - 59*time.Second, false},
		{"at the tolerance", local, alertInstanceTolerance, false},
		{"above the tolerance", local, 15*time.Minute + time.Second, true},
		{"above the tolerance earlier", local, -15*time.Minute - time.Second, true},
		{"text stays exact", prose, time.Minute, true},
		{"Codex stays exact", SourceCodex, time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := claudeValuationFixture(tc.source, tc.source, "a", "a")
			if tc.source == SourceCodex {
				input.Client, input.Calls[0].Client = ClientCodex, ClientCodex
			}
			for i := range input.After.Windows {
				input.After.Windows[i].ResetsAt = input.After.Windows[i].ResetsAt.Add(tc.drift)
			}
			for _, row := range EvaluateValuation(input).Windows {
				if tc.reset {
					if row.Reason != ValuationResetDetected || row.Estimate != nil || row.ObservedDeltaPP != nil {
						t.Fatalf("drift %v = %+v, want a reset", tc.drift, row)
					}
					continue
				}
				assertObservedDelta(t, row, 4)
				if row.Reason != "" || row.Estimate == nil || row.Estimate.Amount != "150.000000000" {
					t.Fatalf("drift %v = %+v, want the same window", tc.drift, row)
				}
			}
		})
	}

	// A real reset moves a window by its whole length.
	for i, minutes := range []int{300, 10080} {
		input := claudeValuationFixture(local, local, "a", "a")
		before, after := &input.Before.Windows[i], &input.After.Windows[i]
		before.ResetsAt = input.Before.ProbeStartedAt.Add(12 * time.Minute)
		after.ResetsAt = before.ResetsAt.Add(time.Duration(minutes) * time.Minute)
		rows := EvaluateValuation(input).Windows
		if rows[i].Reason != ValuationResetDetected || rows[i].Estimate != nil || rows[1-i].Estimate == nil {
			t.Fatalf("%d minute reset = %+v", minutes, rows)
		}
	}

	// The tolerance covers only the scheduled time, not an observed reset.
	input := claudeValuationFixture(local, local, "a", "a")
	input.After.Windows[0].ResetObserved = true
	if rows := EvaluateValuation(input).Windows; rows[0].Reason != ValuationResetDetected {
		t.Fatalf("observed reset = %+v", rows[0])
	}
}

func TestEvaluateValuationClaudeObservationBounds(t *testing.T) {
	const local = SourceClaudeLocalCache
	base := claudeValuationFixture(local, local, "a", "a")
	startProbe, startDone := base.Before.ProbeStartedAt, base.Before.ProbeCompletedAt
	finishProbe, finishDone := base.After.ProbeStartedAt, base.After.ProbeCompletedAt
	start, finish := startProbe.Add(20*time.Second), finishProbe.Add(20*time.Second)
	older := finishProbe.Add(-2 * time.Minute)
	for _, tc := range []struct {
		name          string
		start, finish time.Time
		call          time.Time
		reason        ValuationReason
	}{
		{"between readings", start, finish, startDone.Add(time.Minute), ""},
		{"after the start reading, inside its probe", start, finish, start.Add(time.Second), ""},
		{"at the start reading", start, finish, start, ValuationUnsettled},
		{"within the start reading's millisecond", start, finish, start.Add(time.Millisecond - 1), ValuationUnsettled},
		{"one millisecond after the start reading", start, finish, start.Add(time.Millisecond), ""},
		{"before the start reading, inside its probe", start, finish, start.Add(-time.Second), ValuationUnsettled},
		{"at the start probe", start, finish, startProbe, ValuationUnsettled},
		{"before the start probe", start, finish, startProbe.Add(-1), ValuationNoReliableDelta},
		{"last moment before the finish probe", start, finish, finishProbe.Add(-1), ""},
		{"before the finish reading, inside its probe", start, finish, finish.Add(-time.Second), ValuationUnsettled},
		{"at the finish reading", start, finish, finish, ValuationUnsettled},
		{"after the finish reading, inside its probe", start, finish, finish.Add(time.Millisecond), ValuationNoReliableDelta},
		{"after the finish probe", start, finish, finishDone.Add(time.Second), ValuationNoReliableDelta},
		{"before an older finish reading", start, older, older.Add(-1), ""},
		{"at an older finish reading", start, older, older, ValuationUnsettled},
		{"after an older finish reading", start, older, older.Add(time.Minute), ValuationNoReliableDelta},
		{"at the finish probe after an older reading", start, older, finishProbe, ValuationNoReliableDelta},
		{"start reading older than its probe", startProbe.Add(-time.Millisecond), finish, startDone.Add(time.Minute), ValuationWindowUnverified},
		{"start reading at its probe", startProbe, finish, startDone.Add(time.Minute), ""},
		{"start reading fetched after its probe ended", startDone.Add(time.Millisecond), finish, startDone.Add(time.Minute), ValuationWindowUnverified},
		{"start reading at its probe end", startDone, finish, startDone.Add(time.Minute), ""},
		{"finish reading fetched after its probe ended", start, finishDone.Add(time.Millisecond), startDone.Add(time.Minute), ValuationWindowUnverified},
		{"finish reading at its probe end", start, finishDone, startDone.Add(time.Minute), ""},
		{"equal readings", start, start, startDone.Add(time.Minute), ValuationWindowUnverified},
		{"finish reading before the start reading", start, start.Add(-time.Second), startDone.Add(time.Minute), ValuationWindowUnverified},
	} {
		for _, selected := range []bool{true, false} {
			t.Run(tc.name+map[bool]string{true: "", false: " from another session"}[selected], func(t *testing.T) {
				input := claudeValuationFixture(local, local, "a", "a")
				input.Before.ObservedAt, input.After.ObservedAt = tc.start, tc.finish
				// A nearby baseline call makes another session's effect visible.
				input.Calls[0].OccurredAt = tc.call
				reason := tc.reason
				if !selected {
					other := input.Calls[0]
					other.SessionID = "other"
					input.Calls[0].OccurredAt = startDone.Add(5 * time.Minute)
					input.Calls = append(input.Calls, other)
					switch tc.reason {
					case "", ValuationUnsettled:
						reason = ValuationOtherLocalUsage
					case ValuationNoReliableDelta:
						reason = ""
					}
				}
				result := EvaluateValuation(input)
				if (result.Period == nil) != (tc.reason == ValuationWindowUnverified) {
					t.Fatalf("period = %+v", result.Period)
				}
				if result.Period != nil && (!result.Period.Start.Equal(tc.start) || !result.Period.End.Equal(tc.finish)) {
					t.Fatalf("period = %+v, want %v to %v", result.Period, tc.start, tc.finish)
				}
				for _, row := range result.Windows {
					if row.Reason != reason || (row.Estimate != nil) != (reason == "") {
						t.Fatalf("row = %+v, want %q", row, reason)
					}
					if row.Estimate != nil && row.Estimate.Amount != "150.000000000" {
						t.Fatalf("estimate = %+v", row.Estimate)
					}
					if !row.Before.ObservedAt.Equal(tc.start) || !row.After.ObservedAt.Equal(tc.finish) {
						t.Fatalf("reading times = %v, %v", row.Before.ObservedAt, row.After.ObservedAt)
					}
				}
			})
		}
	}
}

func TestEvaluateValuationObservationTimeOnlyBoundsFetchedEndpoints(t *testing.T) {
	for _, source := range []Source{SourceClaudeProse, SourceCodex} {
		input := claudeValuationFixture(source, source, "a", "a")
		if source == SourceCodex {
			input.Client, input.Calls[0].Client = ClientCodex, ClientCodex
		}
		want := EvaluateValuation(input)
		if want.Period == nil || !want.Period.Start.Equal(input.Before.ProbeCompletedAt) || !want.Period.End.Equal(input.After.ProbeStartedAt) ||
			!want.Windows[0].Before.ObservedAt.Equal(input.Before.ProbeCompletedAt) || want.Windows[0].Estimate == nil {
			t.Fatalf("%s without an observation time = %+v", source, want)
		}
		input.Before.ObservedAt, input.After.ObservedAt = input.Before.ProbeStartedAt.Add(-time.Hour), input.After.ProbeCompletedAt.Add(time.Hour)
		if got := EvaluateValuation(input); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s used an observation time: %+v, want %+v", source, got, want)
		}
	}
}

func TestEvaluateValuationObservationInsideWindow(t *testing.T) {
	const local = SourceClaudeLocalCache
	for _, tc := range []struct {
		name   string
		reset  func(ValuationInput) time.Time
		reason ValuationReason
	}{
		{"finish reading before the reset, probe after", func(in ValuationInput) time.Time { return in.After.ObservedAt.Add(time.Second) }, ""},
		{"finish reading at the reset", func(in ValuationInput) time.Time { return in.After.ObservedAt }, ValuationWindowUnverified},
		{"start reading before the window", func(in ValuationInput) time.Time { return in.Before.ObservedAt.Add(5*time.Hour + time.Second) }, ValuationWindowUnverified},
		{"start reading as the window opens", func(in ValuationInput) time.Time { return in.Before.ObservedAt.Add(5 * time.Hour) }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := claudeValuationFixture(local, local, "a", "a")
			input.Before.ObservedAt = input.Before.ProbeStartedAt.Add(20 * time.Second)
			input.After.ObservedAt = input.After.ProbeStartedAt.Add(20 * time.Second)
			reset := tc.reset(input)
			input.Before.Windows[0].ResetsAt, input.After.Windows[0].ResetsAt = reset, reset
			if row := EvaluateValuation(input).Windows[0]; row.Reason != tc.reason {
				t.Fatalf("row = %+v, want %q", row, tc.reason)
			}
		})
	}
}

func TestEvaluateValuationCacheEndpointNeedsObservationTime(t *testing.T) {
	for _, missing := range []string{"start", "finish", "both"} {
		t.Run(missing, func(t *testing.T) {
			input := claudeValuationFixture(SourceClaudeLocalCache, SourceClaudeLocalCache, "a", "a")
			if EvaluateValuation(input).Windows[0].Estimate == nil {
				t.Fatal("fixture has no estimate")
			}
			if missing != "finish" {
				input.Before.ObservedAt = time.Time{}
			}
			if missing != "start" {
				input.After.ObservedAt = time.Time{}
			}
			result := EvaluateValuation(input)
			if result.Period != nil || result.Coverage != CoverageUnknown {
				t.Fatalf("interval = %+v, coverage %s", result.Period, result.Coverage)
			}
			for _, row := range result.Windows {
				if row.Reason != ValuationWindowUnverified || row.Estimate != nil || row.ObservedDeltaPP != nil {
					t.Fatalf("row = %+v", row)
				}
			}
		})
	}
}

func TestEvaluateValuationCacheWindowUsesExactReset(t *testing.T) {
	second := valuationFixture().Before.ProbeStartedAt.Add(time.Second)
	for _, tc := range []struct {
		name          string
		start, finish time.Duration // Readings relative to their reference below.
		opens         time.Duration // Window opening; zero uses closes instead.
		closes        time.Duration // Window reset after the finish probe's first second.
		reason        ValuationReason
	}{
		{name: "start before a fractional opening", start: 100 * time.Millisecond, opens: 800 * time.Millisecond, reason: ValuationWindowUnverified},
		{name: "start just before the opening", start: 800 * time.Millisecond, opens: 800*time.Millisecond + 1, reason: ValuationWindowUnverified},
		{name: "start at a fractional opening", start: 800 * time.Millisecond, opens: 800 * time.Millisecond},
		{name: "finish before a fractional reset", finish: 100 * time.Millisecond, closes: 800 * time.Millisecond},
		{name: "finish at a fractional reset", finish: 800 * time.Millisecond, closes: 800 * time.Millisecond, reason: ValuationWindowUnverified},
		{name: "finish after a fractional reset", finish: 900 * time.Millisecond, closes: 800 * time.Millisecond, reason: ValuationWindowUnverified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := claudeValuationFixture(SourceClaudeLocalCache, SourceClaudeLocalCache, "a", "a")
			finishSecond := input.After.ProbeStartedAt.Add(time.Second)
			input.Before.ObservedAt, input.After.ObservedAt = second.Add(tc.start), finishSecond.Add(tc.finish)
			reset := second.Add(tc.opens).Add(5 * time.Hour)
			if tc.closes != 0 {
				reset = finishSecond.Add(tc.closes)
			}
			input.Before.Windows[0].ResetsAt, input.After.Windows[0].ResetsAt = reset, reset
			if row := EvaluateValuation(input).Windows[0]; row.Reason != tc.reason || (row.Estimate != nil) != (tc.reason == "") {
				t.Fatalf("row = %+v, want %q", row, tc.reason)
			}
		})
	}

	// Codex keeps its whole-second anchor.
	input := valuationFixture()
	input.Before.ProbeStartedAt = second.Add(100 * time.Millisecond)
	reset := second.Add(800 * time.Millisecond).Add(5 * time.Hour)
	input.Before.Windows[0].ResetsAt, input.After.Windows[0].ResetsAt = reset, reset
	if row := valuationRow(t, input); row.Reason != "" {
		t.Fatalf("Codex row = %+v", row)
	}
}

func TestEvaluateValuationResetCheckFollowsReadings(t *testing.T) {
	const local = SourceClaudeLocalCache
	probe := valuationFixture()
	startProbe, finishProbe, finishDone := probe.Before.ProbeStartedAt, probe.After.ProbeStartedAt, probe.After.ProbeCompletedAt
	start, older := startProbe.Add(20*time.Second), finishProbe.Add(-2*time.Minute)
	for _, tc := range []struct {
		name   string
		source Source
		at     time.Time
		reset  bool
	}{
		{"after the finish reading, before its probe", local, older.Add(90 * time.Second), false},
		{"just after the finish reading", local, older.Add(time.Millisecond), false},
		{"during the finish probe", local, finishDone, false},
		{"at the finish reading", local, older, true},
		{"between readings", local, start.Add(time.Minute), true},
		{"at the start reading", local, start, true},
		{"before the start reading, inside its probe", local, start.Add(-time.Millisecond), false},
		{"text at the start probe", SourceClaudeProse, startProbe, true},
		{"text at the finish probe end", SourceClaudeProse, finishDone, true},
		{"text after the finish probe", SourceClaudeProse, finishDone.Add(1), false},
		{"Codex at the start probe", SourceCodex, startProbe, true},
		{"Codex at the finish probe end", SourceCodex, finishDone, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := claudeValuationFixture(tc.source, tc.source, "a", "a")
			if tc.source == SourceCodex {
				input.Client, input.Calls[0].Client = ClientCodex, ClientCodex
			}
			input.Before.ObservedAt, input.After.ObservedAt = start, older
			input.After.Windows[0].ObservedResetAt, input.After.Windows[0].HasObservedResetAt = tc.at, true
			rows := EvaluateValuation(input).Windows
			want := ValuationReason("")
			if tc.reset {
				want = ValuationResetDetected
			}
			if rows[0].Reason != want || (rows[0].Estimate != nil) == tc.reset || rows[1].Estimate == nil {
				t.Fatalf("rows = %+v, want %q", rows, want)
			}
		})
	}
}

// A fetch time names a millisecond, not an instant.
func TestEvaluateValuationFetchTimeIsAMillisecond(t *testing.T) {
	probe := valuationFixture()
	start, finish := probe.Before.ProbeStartedAt.Add(20*time.Second), probe.After.ProbeStartedAt.Add(20*time.Second)
	for _, tc := range []struct {
		name   string
		change func(*ValuationInput)
		reason ValuationReason
	}{
		{"reset within the finish millisecond", func(in *ValuationInput) { observeReset(in, finish.Add(400*time.Microsecond)) }, ValuationResetDetected},
		{"reset at the end of the finish millisecond", func(in *ValuationInput) { observeReset(in, finish.Add(time.Millisecond-1)) }, ValuationResetDetected},
		{"reset after the finish millisecond", func(in *ValuationInput) { observeReset(in, finish.Add(time.Millisecond)) }, ""},
		{"reset within the start millisecond", func(in *ValuationInput) { observeReset(in, start.Add(400*time.Microsecond)) }, ValuationResetDetected},
		{"reset before the start millisecond", func(in *ValuationInput) { observeReset(in, start.Add(-1)) }, ""},
		{"window closes within the finish millisecond", func(in *ValuationInput) { closeWindow(in, finish.Add(400*time.Microsecond)) }, ValuationWindowUnverified},
		{"window closes after the finish millisecond", func(in *ValuationInput) { closeWindow(in, finish.Add(time.Millisecond)) }, ""},
		{"window opens within the start millisecond", func(in *ValuationInput) { closeWindow(in, start.Add(5*time.Hour+400*time.Microsecond)) }, ValuationWindowUnverified},
		{"window opens at the start millisecond", func(in *ValuationInput) { closeWindow(in, start.Add(5*time.Hour)) }, ""},
		{"probe starts within the start millisecond", func(in *ValuationInput) { in.Before.ProbeStartedAt = start.Add(400 * time.Microsecond) }, ValuationWindowUnverified},
		{"probe starts at the start millisecond", func(in *ValuationInput) { in.Before.ProbeStartedAt = start }, ""},
		{"call within the finish millisecond", func(in *ValuationInput) { in.Calls[0].OccurredAt = finish.Add(400 * time.Microsecond) }, ValuationUnsettled},
		{"call within the start millisecond", func(in *ValuationInput) { in.Calls[0].OccurredAt = start.Add(400 * time.Microsecond) }, ValuationUnsettled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := claudeValuationFixture(SourceClaudeLocalCache, SourceClaudeLocalCache, "a", "a")
			input.Before.ObservedAt, input.After.ObservedAt = start, finish
			tc.change(&input)
			row := EvaluateValuation(input).Windows[0]
			if row.Reason != tc.reason || (row.Estimate != nil) != (tc.reason == "") ||
				(tc.reason == ValuationResetDetected && row.ObservedDeltaPP != nil) {
				t.Fatalf("row = %+v, want %q", row, tc.reason)
			}
		})
	}
}

func observeReset(in *ValuationInput, at time.Time) {
	in.After.Windows[0].ObservedResetAt, in.After.Windows[0].HasObservedResetAt = at, true
}

func closeWindow(in *ValuationInput, at time.Time) {
	in.Before.Windows[0].ResetsAt, in.After.Windows[0].ResetsAt = at, at
}

func TestEvaluateValuationUnknownReadingTimeIsAbsent(t *testing.T) {
	input := claudeValuationFixture(SourceClaudeLocalCache, SourceClaudeLocalCache, "a", "a")
	input.Before.ObservedAt = time.Time{}
	for _, active := range []bool{false, true} {
		if active {
			input.After = nil
		}
		result := EvaluateValuation(input)
		if !result.StartedAt.Equal(input.Before.ProbeStartedAt) {
			t.Fatalf("operation start = %v", result.StartedAt)
		}
		for _, row := range result.Windows {
			encoded, err := json.Marshal(row.Before)
			if err != nil || string(encoded) != `{"used_percent":40,"source":"claude_local_cache"}` {
				t.Fatalf("reading = %s, %v", encoded, err)
			}
			if !active && !row.After.ObservedAt.Equal(input.After.ObservedAt) {
				t.Fatalf("known reading time = %v", row.After.ObservedAt)
			}
		}
	}

	text := claudeValuationFixture(SourceClaudeProse, SourceClaudeProse, "", "")
	if at := EvaluateValuation(text).Windows[0].Before.ObservedAt; !at.Equal(text.Before.ProbeCompletedAt) {
		t.Fatalf("text reading time = %v", at)
	}
}

// A call with no order against a reading is left out of the amount, so the
// measurement cannot claim to cover the whole session.
func TestEvaluateValuationUnorderedCallIsNotFullCoverage(t *testing.T) {
	base := claudeValuationFixture(SourceClaudeLocalCache, SourceClaudeLocalCache, "a", "a")
	start, finish := base.Before.ObservedAt, base.After.ObservedAt
	for _, tc := range []struct {
		name string
		call time.Time
		want ValuationCoverage
	}{
		{"at the start reading", start, CoveragePortion},
		{"within the start millisecond", start.Add(400 * time.Microsecond), CoveragePortion},
		{"after the start millisecond", start.Add(time.Millisecond), CoverageFull},
		{"last moment before the finish probe", base.After.ProbeStartedAt.Add(-1), CoverageFull},
		{"during the finish probe, before its reading", finish.Add(-time.Second), CoveragePortion},
		{"at the finish reading", finish, CoveragePortion},
		{"within the finish millisecond", finish.Add(400 * time.Microsecond), CoveragePortion},
		{"after the finish reading", finish.Add(time.Second), CoveragePortion},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := claudeValuationFixture(SourceClaudeLocalCache, SourceClaudeLocalCache, "a", "a")
			input.Calls[0].OccurredAt = tc.call
			result := EvaluateValuation(input)
			if result.Coverage != tc.want || (result.Windows[0].Estimate != nil) != (tc.want == CoverageFull) {
				t.Fatalf("coverage = %s, window %+v, want %s", result.Coverage, result.Windows[0], tc.want)
			}
			// One ordered call does not make the excluded one covered.
			extra := input.Calls[0]
			extra.OccurredAt = start.Add(5 * time.Minute)
			input.Calls = append(input.Calls, extra)
			if got := EvaluateValuation(input).Coverage; got != tc.want {
				t.Fatalf("coverage with another call = %s, want %s", got, tc.want)
			}
		})
	}
}
