package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

func TestPricingIdentitySwitchInvalidatesDerivedAndServingWithoutScan(t *testing.T) {
	const label = "identity-cache-alias"
	s, core, _ := newServingFixture(t)
	seedServingUsage(t, s, core)
	ctx := context.Background()
	if _, err := core.Exec(ctx, `
INSERT INTO usage_runs(id,client,provider,multiplier,started_at,exact) VALUES(811,'codex','official','1','2026-10-12T09:00:00Z',1);
UPDATE usage_events SET model='identity-cache-alias',run_id=811 WHERE session_id='serving-fixture';
INSERT OR REPLACE INTO usage_request_facts(event_key,facts_json)
SELECT event_key,'{"source":"codex_jsonl","association":"last_usage_matches_admitted_counts","observed_at":"2026-10-12T10:00:00Z","pricing_evidence":{"channel":"api_key"}}'
FROM usage_events WHERE session_id='serving-fixture';`); err != nil {
		t.Fatal(err)
	}
	table, err := usage.CurrentModelIdentities()
	if err != nil {
		t.Fatal(err)
	}
	install := func(t *testing.T, target string) {
		t.Helper()
		fixture := table
		fixture.Digest = ""
		fixture.Entries = append(append([]usage.ModelIdentityEntry{}, table.Entries...), usage.ModelIdentityEntry{
			ID: "fixture." + label, Client: "codex", Label: label, State: "display_name",
			Sources: []usage.ModelIdentitySource{}, PublicStatements: []usage.ModelIdentityStatement{},
			Intervals: []usage.ModelIdentityInterval{{
				ID: "fixture.identity-cache-alias.rule", EvidenceClass: "scoped_vendor_identity", Provider: "openai",
				ResolvesTo: target, From: "2026-10-12T00:00:00Z", To: "2026-10-13T00:00:00Z",
				Scope: &usage.ModelIdentityScope{Endpoint: "official", IncludeChannels: []string{"api_key"}},
				Sources: []usage.ModelIdentitySource{{Kind: "vendor_dated", URL: "https://example.invalid/fixture-identity",
					Revision: "fixture", VerifiedOn: "2026-10-12", Quote: "Synthetic evidence of label, target, date and route."}},
			}},
		})
		raw, err := json.Marshal(fixture)
		if err != nil {
			t.Fatal(err)
		}
		usage.InjectModelIdentitiesForTest(t, raw)
	}
	var httpCalls int
	previousClient, previousTransport := usage.PriceHTTPClient, http.DefaultTransport
	refuse := priceHealthTransport(func(_ *http.Request) (*http.Response, error) {
		httpCalls++
		return nil, errors.New("desktop pricing projection attempted HTTP")
	})
	usage.PriceHTTPClient = func() *http.Client { return &http.Client{Transport: refuse} }
	http.DefaultTransport = refuse
	t.Cleanup(func() { usage.PriceHTTPClient, http.DefaultTransport = previousClient, previousTransport })

	request := Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit}
	verify := func(t *testing.T, snapshot Snapshot, target string) string {
		t.Helper()
		if snapshot.Pricing == nil || !snapshot.Usage.Available {
			t.Fatalf("pricing projection unavailable: %+v", snapshot.Usage)
		}
		var ruleSet string
		var foundModel bool
		for _, scope := range snapshot.Pricing.Scopes {
			if scope.Client != "codex" {
				continue
			}
			ruleSet = scope.Periods[0].Pricing.RuleSet
			for _, row := range scope.Periods[0].Models {
				if row.Model != label {
					continue
				}
				foundModel = true
				if len(row.Mappings) != 1 || row.Mappings[0].ResolvedModel != target || row.Mappings[0].Calls != 1 {
					t.Fatalf("model row for %s: %+v", target, row.Mappings)
				}
			}
		}
		if !foundModel {
			t.Fatalf("missing menu-bar model row for %q", label)
		}
		for _, scope := range snapshot.Usage.Presentation.Scopes {
			if scope.Client != "codex" {
				continue
			}
			groups := scope.Pricing.Items[0].MappedIdentifiers
			if ruleSet == "" || len(groups) != 1 || groups[0].Identifier != label ||
				len(groups[0].Groups) != 1 || groups[0].Groups[0].ResolvedModel != target || groups[0].Groups[0].Calls != 1 {
				t.Fatalf("Widget projection for %s: %+v", target, groups)
			}
			return ruleSet
		}
		t.Fatal("missing Codex Widget scope")
		return ""
	}

	publish := func(t *testing.T, target string) string {
		t.Helper()
		if err := s.PublishDerivedSnapshotCache(ctx, WireVersion); err != nil {
			t.Fatal(err)
		}
		cached, err := s.Build(ctx, request)
		if err != nil || !cached.DerivedCacheHit {
			t.Fatalf("expected a derived cache hit for %s: hit=%t err=%v", target, cached.DerivedCacheHit, err)
		}
		rules := verify(t, cached.Snapshot, target)
		if _, err := s.PublishServingSnapshot(ctx, request, true); err != nil {
			t.Fatal(err)
		}
		served, err := s.ReadServingSnapshot(ctx)
		if err != nil || verify(t, served.Payload.Data, target) != rules {
			t.Fatalf("fresh publication disagrees with derived cache: %v", err)
		}
		return rules
	}
	rebuild := func(t *testing.T, target string) string {
		t.Helper()
		if _, err := s.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) {
			t.Fatalf("old publication still readable after identity-only change: %v", err)
		}
		result, err := s.Build(ctx, request)
		if err != nil || result.DerivedCacheHit {
			t.Fatalf("old derived cache reused after identity-only change: hit=%t err=%v", result.DerivedCacheHit, err)
		}
		rules := verify(t, result.Snapshot, target)
		boot, err := s.ReadOrBootstrapServingSnapshot(ctx, request)
		if err != nil || verify(t, boot.Payload.Data, target) != rules {
			t.Fatalf("read-only bootstrap disagrees with rebuilt projection: %v", err)
		}
		return rules
	}
	const targetA, targetB = "gpt-5.4", "gpt-5"
	install(t, targetA)
	rulesA := publish(t, targetA)
	versionA, err := usage.CompiledPricingVersion()
	if err != nil {
		t.Fatal(err)
	}
	generation, err := store.ReadServingGeneration(ctx, s.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("B", func(t *testing.T) {
		install(t, targetB)
		versionB, err := usage.CompiledPricingVersion()
		releaseA, _, _ := strings.Cut(versionA, ";identities=")
		releaseB, _, _ := strings.Cut(versionB, ";identities=")
		if err != nil || versionB == versionA || releaseA != releaseB {
			t.Fatalf("identity-only switch changed the compiled catalog prefix: %q / %q / %v", versionA, versionB, err)
		}
		rulesB := rebuild(t, targetB)
		if rulesB == rulesA || publish(t, targetB) != rulesB {
			t.Fatal("B did not get its own reproducible rule set")
		}
	})
	if again, err := usage.CompiledPricingVersion(); err != nil || again != versionA || rebuild(t, targetA) != rulesA {
		t.Fatalf("return to A did not restore its rule set: %q / %v", again, err)
	}
	after, err := store.ReadServingGeneration(ctx, s.StateRoot)
	if err != nil || !reflect.DeepEqual(after, generation) || httpCalls != 0 {
		t.Fatalf("identity-only scenario changed the data generation or attempted HTTP: before=%+v after=%+v HTTP=%d err=%v",
			generation, after, httpCalls, err)
	}
}
