package usage

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"
)

func TestDesktopIdentityProjectionsAgreeWithUsageReportsAndPartitions(t *testing.T) {
	const august = "2026-08-18"
	const january = "2027-01-02"
	relayA := pricingIdentityInterval(identityRelay, "gpt-5.4", "2026-12-28T00:00:00Z", january+"T09:00:00Z", "api_key")
	relayB := pricingIdentityInterval(identityRelay, "gpt-5.6-luna", january+"T09:00:00Z", "2027-01-09T00:00:00Z", "personal_subscription", "api_key")
	steady := pricingIdentityInterval(identitySteady, "gpt-5.4", "2026-12-01T00:00:00Z", "2027-02-01T00:00:00Z", "api_key")
	splitA := pricingIdentityInterval(identitySplit, "gpt-5.4", january+"T00:00:00Z", january+"T09:00:00Z", "api_key")
	splitB := pricingIdentityInterval(identitySplit, "fixture-late-model", january+"T09:00:00Z", "2027-01-09T00:00:00Z", "api_key")
	type call struct {
		hour, model string
		route       ModelResolutionRoute
		actual      string
	}
	api := identityOfficialKey
	sub := identityOfficialSubscription
	unproven := ModelResolutionRoute{Channel: "api_key", Attribution: "unattributed"}
	multiEntries := []ModelIdentityEntry{pricingIdentityEntry(identityRelay, relayB, relayA), pricingIdentityEntry(identitySteady, steady)}
	fullyPriced := []call{
		{"01:00:00", "gpt-5.4", api, ""}, {"02:00:00", "gpt-5.4", api, ""},
		{"03:00:00", identityRelay, api, ""}, {"08:59:59", identityRelay, api, ""},
		{"04:00:00", identitySteady, api, ""}, {"05:00:00", identitySteady, api, ""},
		{"09:00:00", identityRelay, sub, ""},
	}
	type groupCounts struct {
		target                 string
		calls, priced, missing int64
	}
	type modelWant struct {
		model  string
		groups []groupCounts
		rest   int64
		amount string
	}
	for _, tc := range []struct {
		name, day string
		entries   []ModelIdentityEntry
		calls     []call
		models    []modelWant
		coverage  float64
		priced    int64
		unknown   map[string]string
	}{
		{"F-PRICING-1", august, []ModelIdentityEntry{pricingIdentityAcme("gpt-5.4")}, []call{
			{"02:00:00", identityAcme, api, ""}, {"05:59:59", identityAcme, api, ""},
			{"06:00:00", identityAcme, api, ""}, {"08:00:00", "codex-auto-review", api, ""},
			{"09:00:00", "gpt-5.4", api, ""},
		}, []modelWant{{identityAcme, []groupCounts{{"gpt-5.4", 2, 2, 0}}, 1, "0.029000000"}}, 60, 3,
			map[string]string{"codex-auto-review": "model_mapping_unproven"}},
		{"F-PRICING-3", january, multiEntries, append(slices.Clone(fullyPriced),
			call{"06:00:00", "codex-auto-review", api, ""}, call{"07:00:00", "fixture-mystery-model", api, ""}, call{"10:00:00", identityRelay, unproven, ""}),
			[]modelWant{
				{identityRelay, []groupCounts{{"gpt-5.4", 2, 2, 0}, {"gpt-5.6-luna", 1, 1, 0}}, 1, "0.030160000"},
				{identitySteady, []groupCounts{{"gpt-5.4", 2, 2, 0}}, 0, "0.029000000"},
			}, 70, 7, map[string]string{"codex-auto-review": "model_mapping_unproven", "fixture-mystery-model": "model_unresolved"}},
		{"F-PRICING-3-complete", january, multiEntries, fullyPriced, []modelWant{
			{identityRelay, []groupCounts{{"gpt-5.4", 2, 2, 0}, {"gpt-5.6-luna", 1, 1, 0}}, 0, "0.030160000"},
			{identitySteady, []groupCounts{{"gpt-5.4", 2, 2, 0}}, 0, "0.029000000"},
		}, 100, 7, nil},
		{"A3-SPLIT", january, []ModelIdentityEntry{pricingIdentityEntry(identitySplit, splitB, splitA)}, []call{
			{"02:00:00", identitySplit, api, ""}, {"09:30:00", identitySplit, api, ""},
			{"11:00:00", identitySplit, api, ""}, {"11:30:00", identitySplit, unproven, ""},
		}, []modelWant{{identitySplit, []groupCounts{{"gpt-5.4", 1, 1, 0}, {"fixture-late-model", 2, 1, 1}}, 1, "0.019300000"}}, 50, 2, nil},
		{"response fact without a rate", august, nil, []call{{"04:00:00", identityAcme, api, "fixture-unlisted-model"}},
			[]modelWant{{identityAcme, []groupCounts{{"fixture-unlisted-model", 1, 0, 1}}, 0, ""}}, 0, 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			injectPricingIdentities(t, tc.entries...)
			service := newIdentityPricingService(t, tc.day+"T12:00:00Z")
			if tc.name == "A3-SPLIT" {
				addIdentityPricingRates(t, service, "fixture-late-model", january+"T10:00:00Z", map[string]string{"input": "1", "cache_read": "0.1", "output": "4"})
			}
			execPricingSQL(t, service.Store, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,exact)
				VALUES(810,'codex','official','1','2026-08-12T00:00:00Z',1)`)
			for _, call := range tc.calls {
				at := tc.day + "T" + call.hour + "Z"
				fixture := identityInvocationCase{at: at, label: call.model, route: call.route, actual: call.actual}
				seedReportEvent(t, service.Store, "basis-fixture", fixture.event())
				if call.route.Endpoint == "official" {
					if _, err := service.Store.Exec(ctx, "UPDATE usage_events SET run_id=810 WHERE event_at=?", at); err != nil {
						t.Fatal(err)
					}
				}
			}

			stats, err := service.Stats(ctx, StatsOptions{From: pricingTime(tc.day + "T00:00:00Z"), To: service.now(),
				Client: "codex", GroupBy: "day", Metric: "tokens", Location: time.UTC})
			if err != nil {
				t.Fatal(err)
			}
			cold, err := service.Presentation(ctx, service.now(), time.UTC)
			if err != nil {
				t.Fatal(err)
			}
			for _, phase := range []string{"populate partitions", "reuse partitions"} {
				reads := service.eventsRangeReads.Load()
				projected, err := service.ProjectedPresentation(ctx, service.now(), time.UTC)
				if err != nil || !reflect.DeepEqual(projected.RequestPricing, cold.RequestPricing) ||
					!reflect.DeepEqual(projected.Scopes[1].Pricing, cold.Scopes[1].Pricing) {
					t.Fatalf("%s lost model identity projection: %v", phase, err)
				}
				if phase == "reuse partitions" && service.eventsRangeReads.Load() != reads {
					t.Fatal("did not exercise reuse of persisted event projections")
				}
			}

			today := cold.Scopes[1].Pricing.Items[0]
			all := cold.Scopes[0].Pricing.Items[0]
			rows := cold.RequestPricing.Scopes[1].Periods[0].Models
			coverage, err := strconv.ParseFloat(today.Coverage, 64)
			if err != nil || coverage != tc.coverage || today.PricedEvents != tc.priced ||
				today.UnpricedEvents != int64(len(tc.calls))-tc.priced || !reflect.DeepEqual(today.UnpricedReasons, tc.unknown) {
				t.Fatalf("Widget coverage or unmapped reasons = %+v", today)
			}
			if len(today.MappedIdentifiers) != len(tc.models) || len(all.MappedIdentifiers) != len(tc.models) {
				t.Fatalf("mapping identifier count = %+v", today.MappedIdentifiers)
			}
			var cliIndex int
			for index, model := range tc.models {
				rowIndex := slices.IndexFunc(rows, func(row PricingRow) bool { return row.Key == model.model })
				if rowIndex < 0 || cliIndex+len(model.groups) > len(stats.MappedModels) {
					t.Fatalf("missing menu-bar row or stats groups for %q", model.model)
				}
				row := rows[rowIndex]
				widget := today.MappedIdentifiers[index]
				_, _, amount := row.Pricing.DisplayAPI()
				if widget.Identifier != model.model || all.MappedIdentifiers[index].Identifier != "codex/"+model.model ||
					amount != model.amount || row.UnmappedUnpricedCalls != model.rest || widget.UnmappedUnpricedCalls != model.rest ||
					len(row.Mappings) != len(model.groups) || len(widget.Groups) != len(model.groups) {
					t.Fatalf("model %q projected differently: row=%+v widget=%+v", model.model, row, widget)
				}
				if model.rest > 0 && (!slices.Equal(row.UnmappedReasons, []string{"model_mapping_unproven"}) || !slices.Equal(widget.UnmappedReasons, row.UnmappedReasons)) {
					t.Fatalf("unmapped reasons for %s: %v / %v", model.model, row.UnmappedReasons, widget.UnmappedReasons)
				}
				for i, counts := range model.groups {
					cli := stats.MappedModels[cliIndex]
					cliIndex++
					got := widget.Groups[i]
					if cli.Model != model.model || got.ResolvedModel != counts.target || got.Calls != counts.calls ||
						got.PricedCalls != counts.priced || got.RateMissingCalls != counts.missing ||
						!reflect.DeepEqual(got, row.Mappings[i].PresentationMappingGroup) ||
						got.ResolvedModel != cli.ResolvedModel || got.Calls != cli.Calls || got.PricedCalls != cli.PricedCalls ||
						got.RateMissingCalls != cli.RateMissingCalls || got.EvidenceClass != cli.EvidenceClass ||
						!reflect.DeepEqual(got.Scope, cli.Scope) || !reflect.DeepEqual(got.RuleID, cli.RuleID) || !reflect.DeepEqual(got.EffectiveFrom, cli.EffectiveFrom) {
						t.Fatalf("%s group %d: menu=%+v widget=%+v stats=%+v", model.model, i, row.Mappings[i], got, cli)
					}
				}
				if tc.name == "A3-SPLIT" {
					first, second := row.Mappings[0], row.Mappings[1]
					if first.FromDate == nil || second.FromDate == nil || first.UntilDate == nil || second.UntilDate == nil ||
						*first.FromDate != january || *second.FromDate != january || *first.UntilDate != january || *second.UntilDate != "2027-01-08" ||
						!slices.Equal(row.UnpricedReasons, []string{"model_mapping_unproven", "model_unresolved"}) {
						t.Fatalf("display days or pricing reasons lost: %+v", row)
					}
				}
				if tc.name == "response fact without a rate" {
					fact := row.Mappings[0]
					if fact.RuleID != nil || fact.EffectiveFrom != nil || fact.Scope != nil || fact.FromDate != nil || fact.UntilDate != nil ||
						fact.EvidenceClass != "response_fact" || len(row.UnmappedReasons) != 0 {
						t.Fatalf("unexpected response-fact boundaries or reasons: %+v", row)
					}
				}
			}
			if cliIndex != len(stats.MappedModels) {
				t.Fatalf("unmatched stats groups: %+v", stats.MappedModels[cliIndex:])
			}
		})
	}
}
