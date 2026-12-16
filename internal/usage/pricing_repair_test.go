package usage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestModelsDevActivationPrecedenceAndCompiledFallback(t *testing.T) {
	ctx := context.Background()
	s := New(openPricingTestStore(t, t.TempDir()), "")
	compiled, err := bundledModelsDev()
	if err != nil {
		t.Fatal(err)
	}
	now := compiled.retrieved.Add(-time.Hour)
	s.Now = func() time.Time { return now }
	snapshot := func(input int) string {
		return validModelsDevFixture(t, fmt.Sprintf(`{"openai":{"models":{"gpt-6.2-sol":{"cost":{"input":%d,"output":10}},"fixture-alternate-%d":{"cost":{"input":%d,"output":10}}}}}`, input, input, input))
	}
	update := func(body string) string {
		t.Helper()
		file := filepath.Join(t.TempDir(), "snapshot.json")
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		result, err := s.UpdateModelsDev(ctx, file, nil)
		if err != nil {
			t.Fatal(err)
		}
		return result["version"].(string)
	}
	const observed = "2026-11-30T10:00:00Z"
	for _, model := range []string{"gpt-6.2-sol", "gpt-6.2-astra"} {
		seedReportEvent(t, s.Store, model, codexPricingEvent(model, observed, 1000, 0, 0, 0))
	}
	assertSurfaces := func(active, sol, combined string) {
		t.Helper()
		status, err := s.PriceStatus(ctx)
		if err != nil || status["version"] != active {
			t.Fatalf("status = %+v, %v", status, err)
		}
		for model, expected := range map[string]string{"gpt-6.2-sol": sol, "gpt-6.2-astra": "8"} {
			list, err := s.PriceList(ctx, "openai", model)
			if err != nil || len(list) != 1 || list[0].Prices["input"] != expected {
				t.Fatalf("price list for %s = %+v, %v", model, list, err)
			}
		}
		summary, err := s.Summary(ctx)
		if err != nil {
			t.Fatal(err)
		}
		checkPriceAmount(t, *summary.Pricing.Cost, pricingComplete, combined, combined)
		desktop, err := s.ProjectedPresentation(ctx, now, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		checkPriceAmount(t, *desktop.RequestPricing.Scopes[0].Periods[0].Pricing.Cost, pricingComplete, combined, combined)
	}
	aBody := snapshot(99)
	a := update(aBody)
	assertSurfaces(compiled.Version, "2", "0.010000000")
	older, err := s.Store.UsageProjectionMetadataRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	update(aBody)
	if repeated, err := s.Store.UsageProjectionMetadataRevision(ctx); err != nil || repeated != older {
		t.Fatalf("re-import of older bytes dirtied the compiled view: %d, %v", repeated, err)
	}
	if err := s.ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	assertSurfaces(compiled.Version, "2", "0.010000000")
	alternateModel := "fixture-alternate-99"
	seedReportEvent(t, s.Store, "alternate", codexPricingEvent(alternateModel, observed, 1000, 0, 0, 0))
	alternate, err := s.PriceInvocations(ctx, InvocationPricingFilter{SessionID: "alternate"})
	if err != nil || len(alternate.Invocations) != 1 {
		t.Fatalf("alternate invocation: %+v, %v", alternate, err)
	}
	checkPriceAmount(t, alternate.Invocations[0].APIEquivalent, pricingComplete, "0.099000000", "0.099000000")
	alternateList, err := s.PriceList(ctx, "openai", alternateModel)
	if err != nil || len(alternateList) != 1 || alternateList[0].Provenance["input"].CatalogVersion != a {
		t.Fatalf("alternate price list: %+v, %v", alternateList, err)
	}
	execPricingSQL(t, s.Store, "DELETE FROM usage_events WHERE session_id='alternate'")

	type generations struct {
		serving int64
		usage   int64
		derived store.DerivedSnapshotGeneration
	}
	readGenerations := func() generations {
		t.Helper()
		var result generations
		if err := s.Store.DB.QueryRowContext(ctx, "SELECT revision FROM serving_generation WHERE singleton=1").Scan(&result.serving); err != nil {
			t.Fatal(err)
		}
		result.usage, err = s.Store.UsageProjectionMetadataRevision(ctx)
		if err != nil {
			t.Fatal(err)
		}
		result.derived, err = s.Store.DerivedSnapshotGeneration(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	readStamp := func() string {
		t.Helper()
		var stamp string
		if err := s.Store.DB.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", activePriceCatalogTimeKey).Scan(&stamp); err != nil {
			t.Fatal(err)
		}
		return stamp
	}
	assertStableReactivation := func() {
		t.Helper()
		before, err := s.PriceInvocations(ctx, InvocationPricingFilter{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Store.BeginDerivedSnapshotGenerationBuild(ctx); err != nil {
			t.Fatal(err)
		}
		beforeGen := readGenerations()
		now = now.Add(time.Minute)
		update(aBody)
		afterGen := readGenerations()
		// The re-import changes price_update_last_attempt, advancing the serving
		// revision (architecture B1); no other projection is invalidated.
		if afterGen.serving <= beforeGen.serving {
			t.Fatalf("recording the file re-import did not advance the serving revision: %+v -> %+v", beforeGen, afterGen)
		}
		afterGen.serving = beforeGen.serving
		if afterGen != beforeGen {
			t.Fatalf("unchanged precedence invalidated a projection: %+v -> %+v", beforeGen, afterGen)
		}
		if stamp := readStamp(); stamp != now.Format(time.RFC3339Nano) {
			t.Fatalf("re-import activation = %q, want %s", stamp, now)
		}
		after, err := s.PriceInvocations(ctx, InvocationPricingFilter{})
		if err != nil || after.RuleSet != before.RuleSet {
			t.Fatalf("unchanged precedence changed pricing identity: %s -> %s, %v", before.RuleSet, after.RuleSet, err)
		}
	}
	assertStableReactivation()

	// Establish a clean derived revision so a write cannot coalesce with
	// earlier catalog activity. The same bytes now cross the selection cutoff.
	if _, err := s.Store.BeginDerivedSnapshotGenerationBuild(ctx); err != nil {
		t.Fatal(err)
	}
	beforeFlip := readGenerations()
	now = compiled.retrieved
	if update(aBody) != a {
		t.Fatal("reactivation changed snapshot identity")
	}
	afterFlip := readGenerations()
	if afterFlip.usage <= beforeFlip.usage || afterFlip.serving <= beforeFlip.serving ||
		afterFlip.derived.Revision <= beforeFlip.derived.Revision || !afterFlip.derived.Dirty {
		t.Fatalf("changed precedence did not invalidate all projections: %+v -> %+v", beforeFlip, afterFlip)
	}
	assertSurfaces(a, "99", "0.107000000")
	now = now.Add(time.Minute)
	b := update(snapshot(20))
	assertSurfaces(b, "20", "0.028000000")
	before, err := s.Store.UsageProjectionMetadataRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if update(aBody) != a {
		t.Fatal("replay changed snapshot identity")
	}
	after, err := s.Store.UsageProjectionMetadataRevision(ctx)
	if err != nil || after == before {
		t.Fatalf("activating existing bytes did not invalidate the published generation: %+v %v", after, err)
	}
	assertSurfaces(a, "99", "0.107000000")
	assertStableReactivation()
	activeTime, activeGen := now, readGenerations()
	now = compiled.retrieved.Add(-time.Minute)
	update(aBody)
	if stamp := readStamp(); stamp != activeTime.Format(time.RFC3339Nano) {
		t.Fatalf("clock rollback moved activation to %s; want %s", stamp, activeTime)
	}
	// The earlier file attempt still changes price_update_last_attempt, so
	// the serving revision moves without changing the pricing projections.
	got := readGenerations()
	if got.serving <= activeGen.serving {
		t.Fatalf("recording the file re-import after clock rollback left the serving revision at %d", got.serving)
	}
	got.serving = activeGen.serving
	if got != activeGen {
		t.Fatalf("clock rollback invalidated projections: %+v -> %+v", activeGen, got)
	}
	now = activeTime
	assertSurfaces(a, "99", "0.107000000")
	// The compiled snapshot cannot contribute components to a model supplied by A.
	seedReportEvent(t, s.Store, "write", codexPricingEvent("gpt-6.2-sol", "2026-11-30T10:01:00Z", 1000, 0, 100, 0))
	list, err := s.PriceList(ctx, "openai", "gpt-6.2-sol")
	if err != nil || len(list) != 1 || list[0].Prices["cache_write"] != "" {
		t.Fatalf("wrong component fallback: %+v, %v", list, err)
	}
	calls, err := s.PriceInvocations(ctx, InvocationPricingFilter{SessionID: "write"})
	if err != nil || len(calls.Invocations) != 1 {
		t.Fatalf("write invocation: %+v, %v", calls, err)
	}
	checkPriceAmount(t, calls.Invocations[0].APIEquivalent, pricingPartial, "", "0.089100000")
}

func TestModelsDevCompleteAttributionWire(t *testing.T) {
	ctx := context.Background()
	s := New(openPricingTestStore(t, t.TempDir()), "")
	now := pricingTime("2026-11-30T12:00:00Z")
	at := now.Add(-time.Hour)
	rows := make([]OfficialOverride, 0, 60)
	for i := range 60 {
		model := fmt.Sprintf("fixture-wire-%02d", i)
		rows = append(rows, OfficialOverride{Model: model, Provider: "openai", EffectiveFrom: at.Add(-time.Hour),
			SourceURL: "https://developers.openai.com/api/docs/pricing", Prices: map[string]string{"input": "2"}})
		event := codexPricingEvent(model, at.Format(time.RFC3339Nano), 1000000, 0, 0, 0)
		if i == 59 {
			event.Tokens["output_tokens"] = 1
		}
		if i%2 == 0 {
			event.Facts.ExecutedTier = "fast"
		}
		seedReportEvent(t, s.Store, model, event)
	}
	if err := s.ImportOfficialOverrides(ctx, rows); err != nil {
		t.Fatal(err)
	}
	presentation, err := s.Presentation(ctx, now, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range presentation.RequestPricing.Scopes[:2] {
		for _, period := range scope.Periods {
			checkPriceAmount(t, *period.Pricing.Cost, pricingPartial, "", "120.000000000")
			if len(period.Models) != 60 || len(period.Tiers) != 2 || len(period.Providers) != 1 ||
				!slices.Equal(period.Pricing.UnpricedModels, []string{"fixture-wire-59"}) {
				t.Fatalf("scope %s period %s models=%d tiers=%d providers=%d unpriced=%v", scope.Client, period.Period,
					len(period.Models), len(period.Tiers), len(period.Providers), period.Pricing.UnpricedModels)
			}
			for _, dimension := range [][]PricingRow{period.Models, period.Tiers, period.Providers} {
				sum := new(big.Rat)
				var calls int
				for _, row := range dimension {
					sum.Add(sum, knownPricingAmount(row.Cost))
					calls += row.Calls
				}
				if sum.Cmp(big.NewRat(120, 1)) != 0 || calls != 60 {
					t.Fatalf("dimension amount=%s calls=%d", sum, calls)
				}
			}
			for _, row := range period.Quality {
				if row.Calls == 0 {
					if row.Cost == nil {
						t.Fatalf("empty quality row %s has null cost", row.Key)
					}
					checkPriceAmount(t, *row.Cost, pricingComplete, "0.000000000", "0.000000000")
				}
			}
		}
	}
	data, err := json.Marshal(presentation.RequestPricing)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("request pricing wire bytes for 60 models: %d", len(data))
}

func TestModelsDevDatedOverrideAndAppliedRates(t *testing.T) {
	ctx := context.Background()
	s := New(openPricingTestStore(t, t.TempDir()), "")
	launch := pricingTime("2026-11-17T00:00:00Z")
	at := pricingTime("2026-11-29T00:00:00Z")
	if err := s.ImportOfficialOverrides(ctx, []OfficialOverride{
		{Model: "gpt-6.2-sol-2026-11-17", Provider: "openai", EffectiveFrom: at, SourceURL: "https://developers.openai.com/api/docs/pricing", Prices: map[string]string{"input": "9"}},
	}); err != nil {
		t.Fatal(err)
	}
	read, err := s.openPricingRead(ctx, at)
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	event := codexPricingEvent("gpt-6.2-sol-2026-11-17", at.Format(time.RFC3339Nano), 1000, 0, 0, 100)
	event.Facts.ExecutedTier = "fast"
	event.Facts.Pricing.Channel = ""
	got := read.evaluate(event, launch.Add(24*time.Hour), eventAttribution{})
	checkPriceAmount(t, got.APIEquivalent, pricingComplete, "0.006000000", "0.006000000")
	got = read.evaluate(event, at, eventAttribution{provider: "relay", quality: "estimated", spendEligible: true, multiplier: "0.4"})
	checkPriceAmount(t, got.APIEquivalent, pricingComplete, "0.011000000", "0.011000000")
	if valueString(got.Legacy.ProviderCost) != "0.004400000" {
		t.Fatalf("provider amount = %+v", got.Legacy)
	}
	event.Facts.Pricing.Channel = "personal_subscription"
	confirmed := read.evaluate(event, at, eventAttribution{})
	checkPriceAmount(t, confirmed.APIEquivalent, pricingComplete, "0.011000000", "0.011000000")
	if confirmed.Subscription.SpeedPolicy == nil {
		t.Fatal("expected an applicable subscription multiplier on the invocation")
	}
	event.Facts.Pricing.Channel = ""
	event.Facts.ContextInputTokens = pricingInt(300000)
	got = read.evaluate(event, launch.Add(24*time.Hour), eventAttribution{})
	checkPriceAmount(t, got.APIEquivalent, pricingComplete, "0.011000000", "0.011000000")
	if got.ContextTier != "long" {
		t.Fatalf("last request context = %s", got.ContextTier)
	}
	event.Facts.ContextInputTokens = nil
	event.Model = "gpt-6.2-sol"
	event.Facts.ExecutedTier = "batch"
	got = read.evaluate(event, at, eventAttribution{provider: "official", quality: "exact", spendEligible: true, multiplier: "1"})
	checkPriceAmount(t, got.APIEquivalent, pricingPartial, "", "0.003000000")
	checkPricingReason(t, got, reasonMode)
}

func TestModelsDevImportCoverageAndExactResponseLimit(t *testing.T) {
	for _, tc := range []struct {
		name              string
		openai, anthropic int
	}{
		{"total", 50, 49}, {"openai", 9, 91}, {"anthropic", 91, 9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := func(prefix string, count int) map[string]any {
				rows := map[string]any{}
				for i := range count {
					rows[fmt.Sprintf("%s-%d", prefix, i)] = json.RawMessage(`{"cost":{"input":1,"output":2}}`)
				}
				return map[string]any{"models": rows}
			}
			data := mustMarshal(t, map[string]any{"openai": provider("openai", tc.openai), "anthropic": provider("anthropic", tc.anthropic)})
			if _, err := modelsDevCatalog(data, time.Now()); err == nil {
				t.Fatal("incomplete catalog was accepted")
			}
		})
	}
	body := strings.TrimSuffix(validModelsDevFixture(t, "{}"), "}") + `,"nvidia":[]}`
	service := New(openPricingTestStore(t, t.TempDir()), "")
	for _, size := range []int{priceCatalogMaxBytes, priceCatalogMaxBytes + 1} {
		content := io.MultiReader(strings.NewReader(body), bytes.NewReader(bytes.Repeat([]byte{' '}, size-len(body))))
		client := &http.Client{Transport: billingTransport(func(req *http.Request) (*http.Response, error) {
			if req.URL.String() != ModelsDevURL {
				t.Fatalf("unexpected endpoint %s", req.URL.String())
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(content)}, nil
		})}
		receipt, err := service.UpdateModelsDev(context.Background(), "", client)
		if size == priceCatalogMaxBytes && (err != nil || receipt["skipped"] != 1) {
			t.Fatalf("exact limit receipt=%v err=%v", receipt, err)
		}
		if size > priceCatalogMaxBytes && (err == nil || !strings.Contains(err.Error(), "exceeds")) {
			t.Fatalf("over-limit error = %v", err)
		}
	}
}

func TestModelsDevFactsExcludeCustomAuthAndPrivateSelectors(t *testing.T) {
	var cursor codexPricingCursor
	cursor.observeSettings(map[string]any{"thread_settings": map[string]any{"service_tier": "priority", "requires_openai_auth": true, "model_provider_id": "custom"}})
	if cursor.ChatGPT || cursor.Tier != "fast" {
		t.Fatalf("custom settings = %+v", cursor)
	}
	event := Event{Facts: &RequestFacts{Pricing: &RequestPricingEvidence{Region: "us", APIEndpoint: "fixture-api", ChannelEndpoint: "fixture-channel", ChatGPT: true}}}
	raw, err := encodeRequestFacts(event)
	if err != nil || event.Facts.Pricing.Region != "us" {
		t.Fatalf("encoding changed original bridge: %+v %v", event.Facts.Pricing, err)
	}
	for _, key := range []string{"region", "api_endpoint", "channel_endpoint"} {
		if strings.Contains(raw.String, key) {
			t.Fatalf("pricing facts retained %s: %s", key, raw.String)
		}
	}
}

func TestModelsDevSharedPlanRequiresCoveredPrefix(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	path := filepath.Join(home, ".codex", "sessions", "simple.jsonl")
	s := New(openPricingTestStore(t, t.TempDir()), home)
	writeFactsFixture(t, path, `{"type":"session_meta","payload":{"id":"s"}}
{"type":"turn_context","payload":{"turn_id":"t","model":"gpt-6.2-sol"}}
{"type":"event_msg","payload":{"type":"thread_settings_applied","thread_settings":{"service_tier":"priority"}}}
{"type":"event_msg","timestamp":"2026-11-30T10:00:01Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":1000},"total_token_usage":{"input_tokens":1000}}}}
`)
	if _, err := s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	assertStableUsageScan(t, s)
	if _, err := s.Store.Exec(ctx, `UPDATE usage_source_files SET parser_version=9 WHERE path=?`, path); err != nil {
		t.Fatal(err)
	}
	stable, err := s.Inventory(ctx)
	if err != nil || !slices.Equal(stable.Mutated, []string{path}) || !stable.ParserVersionReread {
		t.Fatalf("v9 source needs a full shared plan for its attribution upgrade: %+v %v", stable, err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(`{"type":"event_msg","timestamp":"2026-11-30T10:00:02Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":1000},"total_token_usage":{"input_tokens":2000}}}}
`)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		t.Fatalf("append %v close %v", err, closeErr)
	}
	inventory, err := s.Inventory(ctx)
	if err != nil || len(inventory.Entries) != 1 {
		t.Fatalf("changed inventory: %+v %v", inventory, err)
	}
	checkpoint, err := loadUsageCheckpoint(ctx, s.Store.DB, path)
	if err != nil {
		t.Fatal(err)
	}
	source := inventory.Entries[0].source()
	coord := ingest.NewCoordinator([]ingest.Source{source}, ingest.Options{RequirePlans: true})
	defer coord.Close()
	if err := coord.AbandonPlan(ingest.ConsumerSession); err != nil {
		t.Fatal(err)
	}
	if err := coord.Plan(path, ingest.ConsumerUsage, ingest.ReadRange{Start: checkpoint.cursor, End: source.Size}); err != nil {
		t.Fatal(err)
	}
	if err := coord.Seal(ingest.ConsumerUsage); err != nil {
		t.Fatal(err)
	}
	coord.Start(ctx)
	prepared, err := s.prepareSource(ctx, inventory.Entries[0], false, coord)
	if prepared != nil {
		prepared.close()
	}
	if !errors.Is(err, errUsageSourceChanged) {
		t.Fatalf("short plan accepted: %+v %v", prepared, err)
	}
	if still, err := loadUsageCheckpoint(ctx, s.Store.DB, path); err != nil || still != checkpoint {
		t.Fatalf("rejected range changed the committed checkpoint: %v", err)
	}
	if got := scanUsageWithSharedPlan(t, s); got["replaced"] != 1 || got["source_resets"] != 0 {
		t.Fatalf("covered upgrade did not replay the source exactly once: %v", got)
	}
	if current, err := loadUsageCheckpoint(ctx, s.Store.DB, path); err != nil || current.parserVersion != ParserVersion || current.cursor != source.Size {
		t.Fatalf("covered upgrade did not publish the final cursor: %+v %v", current, err)
	}
	assertStableUsageScan(t, s)
}

func TestModelsDevDiagnosticsUsesPaidGuardianRoute(t *testing.T) {
	ctx := context.Background()
	s := New(openPricingTestStore(t, t.TempDir()), "")
	event := codexPricingEvent("codex-auto-review", "2026-11-30T10:00:00Z", 1000, 0, 0, 0)
	event.Facts.Pricing.Channel = ""
	seedReportEvent(t, s.Store, "paid", event)
	execPricingSQL(t, s.Store, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,exact) VALUES(234,'codex','relay','1','2026-11-30T09:00:00Z',1);
UPDATE usage_events SET run_id=234`)
	bad, missing, _, err := s.PriceDiagnostics(ctx)
	if err != nil || bad != 0 || missing != 1 {
		t.Fatalf("paid diagnostic bad=%d missing=%d: %v", bad, missing, err)
	}
}

func TestModelsDevRepeatingRateRemainsExact(t *testing.T) {
	ctx := context.Background()
	s := New(openPricingTestStore(t, t.TempDir()), "")
	at := pricingTime("2026-11-30T20:00:00Z")
	s.Now = func() time.Time { return at }
	body := validModelsDevFixture(t, `{"openai":{"models":{"fixture-ratio":{"cost":{"input":3,"output":2,"tiers":[{"tier":{"type":"context","size":100000},"input":1}]},"experimental":{"modes":{"fast":{"cost":{"input":1}}}}},"fixture-subnano":{"cost":{"input":0.00012,"output":0}}}}}`)
	file := filepath.Join(t.TempDir(), "snapshot.json")
	if err := os.WriteFile(file, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateModelsDev(ctx, file, nil); err != nil {
		t.Fatal(err)
	}
	read, err := s.openPricingRead(ctx, at)
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	event := codexPricingEvent("fixture-ratio", at.Format(time.RFC3339), 300000, 0, 0, 0)
	event.Facts.ExecutedTier = "fast"
	quote := read.evaluate(event, at, eventAttribution{quality: "exact", spendEligible: true, multiplier: "2"})
	checkPriceAmount(t, quote.APIEquivalent, pricingComplete, "0.200000000", "0.200000000")
	if len(quote.Components) != 1 || valueString(quote.Components[0].Rate) != "2/3" {
		t.Fatalf("repeating rate rounded: %+v", quote.Components)
	}
	event.Tokens["input_tokens"] = 300001
	quote = read.evaluate(event, at, eventAttribution{})
	const recurring = "0.100000333333333333"
	checkPriceAmount(t, quote.APIEquivalent, pricingComplete, recurring, recurring)
	decoded, err := decimal(recurring)
	if err != nil || quote.APIEquivalent.value.Cmp(decoded) != 0 {
		t.Fatalf("accumulated amount %s differs from the displayed amount %s", quote.APIEquivalent.value, recurring)
	}
	tiny := codexPricingEvent("fixture-subnano", at.Format(time.RFC3339), 1, 0, 0, 0)
	result := read.evaluate(tiny, at, eventAttribution{})
	checkPriceAmount(t, result.APIEquivalent, pricingComplete, "0.00000000012", "0.00000000012")
}

func TestModelsDevUsesCurrentSubscriptionRulesBeforeVerification(t *testing.T) {
	ctx := context.Background()
	s := New(openPricingTestStore(t, t.TempDir()), "")
	read, err := s.openPricingRead(ctx, pricingTime("2026-11-29T12:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	for _, tc := range []struct{ model, tier, launch, amount string }{
		{"gpt-6.1-sol", "fast", "2026-09-29T00:00:00Z", "0.007500000"},
		{"gpt-6-astra", "ultrafast", "2026-09-04T00:00:00Z", "0.120000000"},
		{"gpt-6.2-sol", "fast", "2026-11-17T00:00:00Z", "0.006000000"},
	} {
		for _, day := range []string{tc.launch, "2026-11-29T23:59:59Z", "2026-11-30T00:00:00Z"} {
			event := codexPricingEvent(tc.model, day, 1000, 0, 0, 100)
			event.Facts.ExecutedTier = tc.tier
			event.Facts.Pricing.Channel = "personal_subscription"
			earnings := read.evaluate(event, pricingTime(day), eventAttribution{})
			checkPriceAmount(t, earnings.APIEquivalent, pricingComplete, tc.amount, tc.amount)
			if earnings.Subscription.SpeedPolicy == nil || earnings.Subscription.SpeedPolicy.SourceURL != "https://learn.chatgpt.com/docs/pricing" {
				t.Fatalf("current policy provenance: %+v", earnings.Subscription)
			}
		}
	}
}

func TestModelsDevRejectsInconsistentTTLAmounts(t *testing.T) {
	s := New(openPricingTestStore(t, t.TempDir()), "")
	at := pricingTime("2026-11-30T20:00:00Z")
	read, err := s.openPricingRead(context.Background(), at)
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	event := claudePricingEvent("claude-opus-5-5", at.Format(time.RFC3339), 1000, 0, 10, 8, 8, 100)
	got := read.evaluate(event, at, eventAttribution{})
	checkPriceAmount(t, got.APIEquivalent, pricingUnavailable, "", "")
	checkPricingReason(t, got, reasonCounts)
}

func TestModelsDevRegionalRulesStayOutOfGlobalRates(t *testing.T) {
	ctx := context.Background()
	s := New(openPricingTestStore(t, t.TempDir()), "")
	at := pricingTime("2026-11-29T00:00:00Z")
	policy := fixturePriceRule("regional-only-speed", "99")
	policy.Selector.Models = []string{"gpt-6.2-sol"}
	policy.Selector.Regions = []string{"us"}
	policy.Selector.ServiceTier = "flex"
	policy.Rates = nil
	policy.Unit = PriceRuleMultiplier
	policy.Policy = &PriceRuleEffect{Kind: "speed_multiplier", ID: "regional-only-speed", Multiplier: "99"}
	history := fixturePriceRule("regional-only-history", "99")
	history.Selector.Regions = []string{"us"}
	history.Selector.Models = []string{"gpt-6.2-sol"}
	history.Validity.To = &PriceRuleBoundary{Value: "2027-01-01", Precision: "date"}
	set, err := DecodePriceRules(marshalPriceRules(t, policy, history))
	if err != nil {
		t.Fatal(err)
	}
	c := catalog{Version: "regional-fixture", SchemaVersion: 1, Currency: "USD", Models: map[string]modelPrice{"gpt-irrelevant": {
		Provider: "openai", EffectiveFrom: "2026-10-01T00:00:00Z", Prices: map[string]string{"input": "1"},
	}}}
	raw := mustMarshal(t, struct {
		catalog
		Rules PriceRuleSet `json:"pricing_rules"`
	}{c, set})
	if err := s.ImportOfficialCatalog(ctx, raw, "https://developers.openai.com/api/docs/pricing"); err != nil {
		t.Fatal(err)
	}
	read, err := s.openPricingRead(ctx, at)
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	event := codexPricingEvent("gpt-6.2-sol", at.Format(time.RFC3339), 1000, 0, 0, 0)
	event.Facts.ExecutedTier = "flex"
	got := read.evaluate(event, at, eventAttribution{})
	checkPriceAmount(t, got.APIEquivalent, pricingPartial, "", "0.002000000")
	if err := read.tx.Commit(); err != nil {
		t.Fatal(err)
	}
	prices, err := s.PriceListAt(ctx, "openai", "gpt-6.2-sol", at)
	if err != nil || len(prices) != 1 {
		t.Fatalf("price list: %+v, %v", prices, err)
	}
	for _, tariff := range prices[0].Tariffs {
		if strings.HasPrefix(tariff.ID, "regional-only-") {
			t.Fatalf("regional tariff was published: %+v", tariff)
		}
	}
}

func TestModelsDevDatedAliasUsesModernRatesBeforeLegacy(t *testing.T) {
	ctx := context.Background()
	s := New(openPricingTestStore(t, t.TempDir()), "")
	at := pricingTime("2026-11-30T20:00:00Z")
	const id = "gpt-5.5-2026-04-23"
	compiled, err := bundledModelsDev()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := compiled.Fallback[id]; ok {
		t.Fatalf("embedded legacy row shadows a modern base: %s", id)
	}
	execPricingSQL(t, s.Store, `INSERT INTO price_catalogs VALUES('dated-legacy','litellm','https://example.invalid','','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','2026-11-01T00:00:00Z','2026-11-01T00:00:00Z','USD',1);
INSERT INTO model_prices VALUES('dated-legacy','gpt-5.5-2026-04-23','openai','2026-11-01T00:00:00Z','{"input":"5"}','[]')`)
	read, err := s.openPricingRead(ctx, at)
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	for _, tc := range []struct {
		tier   string
		tokens int64
		amount string
	}{
		{"standard", 300000, "3.000000000"},
		{"fast", 1000, "0.012500000"},
	} {
		event := codexPricingEvent(id, at.Format(time.RFC3339), tc.tokens, 0, 0, 0)
		event.Facts.ExecutedTier = tc.tier
		checkPriceAmount(t, read.evaluate(event, at, eventAttribution{}).APIEquivalent, pricingComplete, tc.amount, tc.amount)
	}
}

func TestModelsDevDatedAliasOverridePrecedence(t *testing.T) {
	ctx := context.Background()
	s := New(openPricingTestStore(t, t.TempDir()), "")
	at := pricingTime("2026-11-29T00:00:00Z")
	const model = "gpt-6.2-sol"
	const dated = model + "-2026-11-17"
	const source = "https://developers.openai.com/api/docs/pricing"
	if err := s.ImportOfficialOverrides(ctx, []OfficialOverride{
		{Model: model, Provider: "openai", EffectiveFrom: at, SourceURL: source, Prices: map[string]string{"input": "7", "output": "30"}},
		{Model: dated, Provider: "openai", EffectiveFrom: at.Add(time.Hour), SourceURL: source, Prices: map[string]string{"input": "9"}},
	}); err != nil {
		t.Fatal(err)
	}
	read, err := s.openPricingRead(ctx, at.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	defer read.tx.Rollback()
	event := codexPricingEvent(dated, at.Format(time.RFC3339), 1000, 0, 0, 100)
	checkPriceAmount(t, read.evaluate(event, at, eventAttribution{}).APIEquivalent, pricingComplete, "0.010000000", "0.010000000")
	checkPriceAmount(t, read.evaluate(event, at.Add(time.Hour), eventAttribution{}).APIEquivalent, pricingComplete, "0.012000000", "0.012000000")
}

func TestModelsDevPriceListIncludesOnlyEffectiveExactAliasOverrides(t *testing.T) {
	ctx := context.Background()
	s := New(openPricingTestStore(t, t.TempDir()), "")
	at := pricingTime("2026-11-29T00:00:00Z")
	const model = "gpt-6.2-sol"
	const dated = model + "-2026-11-17"
	const alias = "gemini-3.8-flash-n"
	for _, row := range []OfficialOverride{
		{Model: model, Provider: "openai", EffectiveFrom: at, SourceURL: "https://developers.openai.com/api/docs/pricing", Prices: map[string]string{"input": "66"}},
		{Model: dated, Provider: "openai", EffectiveFrom: at, SourceURL: "https://developers.openai.com/api/docs/pricing", Prices: map[string]string{"input": "9"}},
		{Model: alias, Provider: "google", EffectiveFrom: at, SourceURL: "https://ai.google.dev/gemini-api/docs/pricing", Prices: map[string]string{"input": "8"}},
	} {
		if err := s.ImportOfficialOverrides(ctx, []OfficialOverride{row}); err != nil {
			t.Fatal(err)
		}
	}
	for _, when := range []time.Time{at.Add(-time.Nanosecond), at} {
		prices, err := s.PriceListAt(ctx, "", "", when)
		if err != nil {
			t.Fatal(err)
		}
		wantRate, wantSource := "66", "official"
		if when.Before(at) {
			wantRate, wantSource = "2", bundledModelsDevKind
		}
		named, err := s.PriceListAt(ctx, "openai", model, when)
		if err != nil || len(named) != 1 {
			t.Fatalf("named model list at %s: %+v, %v", when, named, err)
		}
		i := slices.IndexFunc(prices, func(p EffectivePrice) bool { return p.Model == model })
		if i < 0 {
			t.Fatalf("complete model list at %s omitted %s", when, model)
		}
		for _, item := range []EffectivePrice{named[0], prices[i]} {
			if item.Prices["input"] != wantRate || item.Provenance["input"].SourceKind != wantSource {
				t.Fatalf("model list at %s returned input %s from %s, want %s from %s", when,
					item.Prices["input"], item.Provenance["input"].SourceKind, wantRate, wantSource)
			}
		}
		for id, rate := range map[string]string{dated: "9", alias: "8"} {
			i := slices.IndexFunc(prices, func(p EffectivePrice) bool { return p.Model == id })
			if when.Before(at) {
				if i >= 0 {
					t.Fatalf("future override for %s appeared: %+v", id, prices[i])
				}
			} else if i < 0 || prices[i].Prices["input"] != rate || prices[i].Provenance["input"].SourceKind != "official" {
				t.Fatalf("effective override for %s missing or incorrect", id)
			}
		}
	}
}

func TestPricingRuleSetChangesWithCompiledCatalogOnly(t *testing.T) {
	ctx := context.Background()
	s := New(openPricingTestStore(t, t.TempDir()), "")
	first, err := s.PriceInvocations(ctx, InvocationPricingFilter{})
	if err != nil {
		t.Fatal(err)
	}
	original := bundledModelsDev
	changed, err := original()
	if err != nil {
		t.Fatal(err)
	}
	changed.Version += "-fixture"
	bundledModelsDev = func() (compiledBillingCatalog, error) { return changed, nil }
	t.Cleanup(func() { bundledModelsDev = original })

	after, err := s.PriceInvocations(ctx, InvocationPricingFilter{})
	if err != nil || after.RuleSet == first.RuleSet {
		t.Fatalf("compiled catalog change left pricing identity at %s: %v", first.RuleSet, err)
	}
}

func TestModelsDevDatedExactAndLegacyFallbackPrecedence(t *testing.T) {
	ctx := context.Background()
	s := New(openPricingTestStore(t, t.TempDir()), "")
	compiled, err := bundledModelsDev()
	if err != nil {
		t.Fatal(err)
	}
	at := compiled.retrieved.Add(time.Hour)
	s.Now = func() time.Time { return at }
	const modern = "fixture-modern"
	const legacy = "fixture-legacy"
	const suffix = "-2026-01-01"
	body := validModelsDevFixture(t, `{"openai":{"models":{"fixture-modern":{"cost":{"input":1,"output":1}},"fixture-modern-2026-01-01":{"cost":{"input":5,"output":1}}}}}`)
	user, err := modelsDevCatalog([]byte(body), at)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.importParsedCatalog(ctx, user, modelsDevKind, ModelsDevURL, "", at, hash([]byte(body))); err != nil {
		t.Fatal(err)
	}
	execPricingSQL(t, s.Store, `INSERT INTO price_catalogs VALUES
('legacy-base','bundled','bundled://agentdeck/model-prices.json','','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z','USD',1),
('legacy-dated','litellm','https://example.invalid','','bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z','USD',1);
INSERT INTO model_prices VALUES
('legacy-base','fixture-legacy','openai','2026-01-01T00:00:00Z','{"input":"2"}','[]'),
('legacy-dated','fixture-legacy-2026-01-01','openai','2026-01-01T00:00:00Z','{"input":"7"}','[]')`)
	for _, tc := range []struct{ id, rate, cost, source string }{
		{modern + suffix, "5", "0.005000000", modelsDevKind},
		{legacy + suffix, "7", "0.007000000", "litellm"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			prices, err := s.PriceList(ctx, "openai", tc.id)
			if err != nil || len(prices) != 1 || prices[0].Prices["input"] != tc.rate || prices[0].Provenance["input"].SourceKind != tc.source {
				t.Fatalf("exact dated price for %s = %+v, %v", tc.id, prices, err)
			}
			seedReportEvent(t, s.Store, tc.id, codexPricingEvent(tc.id, at.Format(time.RFC3339Nano), 1000, 0, 0, 0))
			result, err := s.PriceInvocations(ctx, InvocationPricingFilter{SessionID: tc.id})
			if err != nil || len(result.Invocations) != 1 {
				t.Fatalf("priced invocation: %+v, %v", result, err)
			}
			checkPriceAmount(t, result.Invocations[0].APIEquivalent, pricingComplete, tc.cost, tc.cost)
		})
	}
}

func TestModelsDevAliasInheritsCanonicalOverride(t *testing.T) {
	ctx := context.Background()
	s := New(openPricingTestStore(t, t.TempDir()), "")
	at := pricingTime("2026-11-30T20:00:00Z")
	const alias = "gemini-3.8-flash-n"
	if err := s.ImportOfficialOverrides(ctx, []OfficialOverride{{
		Model: "gemini-3.8-flash", Provider: "google", EffectiveFrom: at,
		SourceURL: "https://ai.google.dev/gemini-api/docs/pricing", Prices: map[string]string{"input": "3"},
	}}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.PriceListAt(ctx, "google", alias, at)
	if err != nil || len(rows) != 1 || rows[0].Prices["input"] != "3" || rows[0].Provenance["input"].SourceKind != "official" {
		t.Fatalf("canonical override for alias: %+v, %v", rows, err)
	}
	seedReportEvent(t, s.Store, "alias", codexPricingEvent(alias, at.Format(time.RFC3339Nano), 1000, 0, 0, 0))
	calls, err := s.PriceInvocations(ctx, InvocationPricingFilter{})
	if err != nil || len(calls.Invocations) != 1 {
		t.Fatalf("alias invocation: %+v, %v", calls, err)
	}
	checkPriceAmount(t, calls.Invocations[0].APIEquivalent, pricingComplete, "0.003000000", "0.003000000")
}

func TestModelsDevLegacyActivationUsesOriginalImportTime(t *testing.T) {
	ctx := context.Background()
	compiled, err := bundledModelsDev()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, removal string }{
		{"missing timestamp", "DELETE FROM settings WHERE key='active_models_dev_activated_at'"},
		{"missing both settings", "DELETE FROM settings WHERE key IN ('active_models_dev_catalog','active_models_dev_activated_at')"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New(openPricingTestStore(t, t.TempDir()), "")
			imported := compiled.retrieved.Add(time.Hour)
			now := imported
			s.Now = func() time.Time { return now }
			body := validModelsDevFixture(t, `{"openai":{"models":{"gpt-6.2-sol":{"cost":{"input":9,"output":10}}}}}`)
			snapshot, err := modelsDevCatalog([]byte(body), imported)
			if err != nil {
				t.Fatal(err)
			}
			load := func() {
				t.Helper()
				if _, err := s.importParsedCatalog(ctx, snapshot, modelsDevKind, ModelsDevURL, "", imported, hash([]byte(body))); err != nil {
					t.Fatal(err)
				}
			}
			load()
			execPricingSQL(t, s.Store, tc.removal)
			now = compiled.retrieved.Add(-time.Hour)
			assertUserPrice := func() {
				t.Helper()
				rows, err := s.PriceList(ctx, "openai", "gpt-6.2-sol")
				if err != nil || len(rows) != 1 || rows[0].Prices["input"] != "9" || rows[0].Provenance["input"].CatalogVersion != snapshot.Version {
					t.Fatalf("legacy activation selected the wrong catalog: %+v, %v", rows, err)
				}
			}
			assertUserPrice()
			load()
			assertUserPrice()
			var stamp string
			if err := s.Store.DB.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", activePriceCatalogTimeKey).Scan(&stamp); err != nil || stamp != imported.Format(time.RFC3339Nano) {
				t.Fatalf("legacy activation time = %q, %v; want %s", stamp, err, imported)
			}
		})
	}
}

func TestModelsDevStatusReportsCompiledTariffsBeforeAndAfterImport(t *testing.T) {
	ctx := context.Background()
	s := New(openPricingTestStore(t, t.TempDir()), "")
	compiled, err := bundledModelsDev()
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"before import", "after import"} {
		t.Run(phase, func(t *testing.T) {
			if phase == "after import" {
				if err := s.ImportBundledCatalog(ctx); err != nil {
					t.Fatal(err)
				}
			}
			status, err := s.PriceStatus(ctx)
			if err != nil {
				t.Fatal(err)
			}
			history := status["catalogs"].([]PriceCatalog)
			i := slices.IndexFunc(history, func(item PriceCatalog) bool { return item.Version == compiled.Version })
			if i < 0 || history[i].TariffDigest != compiled.PricingRules.Digest || history[i].TariffRules != len(compiled.PricingRules.Rules) {
				t.Fatalf("compiled tariff metadata %s: %+v", phase, history)
			}
		})
	}
	t.Run("user snapshot", func(t *testing.T) {
		now := compiled.retrieved.Add(time.Hour)
		s.Now = func() time.Time { return now }
		body := []byte(validModelsDevFixture(t, "{}"))
		user, err := modelsDevCatalog(body, now)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.importParsedCatalog(ctx, user, modelsDevKind, ModelsDevURL, "", now, hash(body)); err != nil {
			t.Fatal(err)
		}
		assertUser := func(item PriceCatalog) {
			t.Helper()
			if item.Version != user.Version || item.SourceKind != modelsDevKind || item.TariffDigest != "" || item.TariffRules != 0 {
				t.Fatalf("user catalog picked up compiled tariff metadata: %+v", item)
			}
		}
		// Price status also reads the stored history for this version, so
		// check the current entry selected by priceListAt independently.
		_, current, _, err := priceListAt(ctx, s.Store.DB, "", "", now)
		if err != nil {
			t.Fatal(err)
		}
		assertUser(current)
		status, err := s.PriceStatus(ctx)
		if err != nil {
			t.Fatal(err)
		}
		history := status["catalogs"].([]PriceCatalog)
		i := slices.IndexFunc(history, func(item PriceCatalog) bool { return item.Version == user.Version })
		if status["version"] != user.Version || i < 0 {
			t.Fatalf("user snapshot is not current in price status: %+v", status)
		}
		assertUser(history[i])
	})
}

func TestCompiledCatalogPricesDatedIDsThroughBaseOrExactFallback(t *testing.T) {
	ctx := context.Background()
	s := New(openPricingTestStore(t, t.TempDir()), "")
	now := pricingTime("2026-11-30T20:00:00Z")
	s.Now = func() time.Time { return now }
	price := func(rate string) modelPrice {
		return modelPrice{Provider: "openai", EffectiveFrom: now.Format(time.RFC3339Nano), Prices: map[string]string{"input": rate}}
	}
	compiled := compiledBillingCatalog{
		retrieved: now,
		catalog: catalog{
			Version: "bundled-models-dev-fixture",
			Models: map[string]modelPrice{
				"modern-base": price("2"),
			},
			Fallback: map[string]modelPrice{
				"modern-base-2026-01-01":  price("77"),
				"fallback-base":           price("4"),
				"fallback-exact-20260101": price("5"),
				"unpriced-exact":          price("6"),
				"unpriced-exact-20260101": price(""),
			},
		},
	}
	original := bundledModelsDev
	bundledModelsDev = func() (compiledBillingCatalog, error) { return compiled, nil }
	t.Cleanup(func() { bundledModelsDev = original })
	for _, tc := range []struct{ id, status, amount string }{
		{"openai/modern-base-2026-01-01[1m]", pricingComplete, "0.002000000"},
		{"fallback-base-2026-01-01", pricingComplete, "0.004000000"},
		{"fallback-exact-20260101", pricingComplete, "0.005000000"},
		{"missing-20260101", pricingUnavailable, ""},
		{"unpriced-exact-20260101", pricingUnavailable, ""},
	} {
		t.Run(tc.id, func(t *testing.T) {
			seedReportEvent(t, s.Store, tc.id, codexPricingEvent(tc.id, now.Format(time.RFC3339Nano), 1000, 0, 0, 0))
			result, err := s.PriceInvocations(ctx, InvocationPricingFilter{SessionID: tc.id})
			if err != nil || len(result.Invocations) != 1 {
				t.Fatalf("priced invocation: %+v, %v", result, err)
			}
			checkPriceAmount(t, result.Invocations[0].APIEquivalent, tc.status, tc.amount, tc.amount)
		})
	}
}
