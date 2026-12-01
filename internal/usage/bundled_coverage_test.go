package usage

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

// coldStartModels is the set of models observed in real use when this plan was
// measured. It is the fixture that keeps the bundled catalog from silently
// decaying back toward the two-model stub it started as: a regeneration that
// drops one of these fails here rather than showing up as UNPRICED on a fresh
// install.

var coldStartModels = []struct {
	client     string
	model      string
	wantPriced bool
	why        string
}{
	{client: "codex", model: "gpt-5.6-sol", wantPriced: true},
	{client: "codex", model: "gpt-5.6-terra", wantPriced: true},
	{client: "codex", model: "gpt-5.6-luna", wantPriced: true},
	{client: "codex", model: "gpt-5.5", wantPriced: true},
	{client: "codex", model: "gpt-5.4", wantPriced: true},
	{client: "codex", model: "gpt-5.4-mini", wantPriced: true},
	{client: "claude", model: "claude-opus-4-8", wantPriced: true},
	{client: "claude", model: "claude-sonnet-5", wantPriced: true},
	{client: "claude", model: "claude-sonnet-4-6", wantPriced: true},
	{client: "claude", model: "claude-fable-5", wantPriced: true},
	{client: "claude", model: "claude-haiku-4-5-20251001", wantPriced: true},
	// Dotted spellings the claude- punctuation rule normalizes onto the
	// hyphenated catalog rows; they must price without their own entries.
	{client: "claude", model: "claude-haiku-4.5", wantPriced: true},
	{client: "claude", model: "claude-opus-4.8", wantPriced: true},
	{
		client: "codex", model: "gpt-5.3-codex-spark", wantPriced: true,
	},
	{
		client: "codex", model: "codex-auto-review", wantPriced: true,
	},
}

// TestBundledCatalogPricesRealModelsWithoutNetwork is the cold-start guarantee:
// a fresh install that has never reached the network must price the models
// people actually run, using only the catalog compiled into the binary.
func TestBundledCatalogPricesRealModelsWithoutNetwork(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// No UpdateLiteLLM, no ImportOfficialOverrides: bundled only.
	service := New(s, "")
	at := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return at }
	if err = service.ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}

	for index, want := range coldStartModels {
		insert := `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,cache_write_5m_tokens,cache_write_1h_tokens,source_path,source_offset) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,'fixture',?)`
		key := fmt.Sprintf("e%d", index)
		// Only exercise components the client actually reports, so an
		// unpriced-component gap cannot masquerade as an unpriced model.
		var cachedInput, cacheRead, cacheCreation, write5m, write1h int64
		if want.client == "codex" {
			cachedInput = 1000
		} else {
			cacheRead = 1000
			if want.model == "claude-haiku-4.5" || want.model == "claude-opus-4.8" || want.model == "claude-opus-4-8" {
				cacheCreation = 1000
			} else {
				write5m, write1h = 1000, 1000
			}
		}
		if _, err = s.Exec(ctx, insert, key, want.client, key, key,
			at.Format(time.RFC3339Nano), want.model,
			10000, cachedInput, 5000, cacheRead, cacheCreation, write5m, write1h, index); err != nil {
			t.Fatal(err)
		}
		if _, err = s.Exec(ctx, `INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES(?,?,?,?)`,
			want.client, key, at.Format(time.RFC3339Nano), at.Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
	}

	summary, err := service.Summary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	priced := map[string]bool{}
	for _, m := range summary.Models {
		priced[m.Client+"/"+m.Model] = m.PricedEvents > 0 && m.UnpricedEvents == 0
	}
	for _, want := range coldStartModels {
		key := want.client + "/" + want.model
		got, seen := priced[key]
		if !seen {
			t.Fatalf("model %s missing from summary entirely: %+v", key, summary.Models)
		}
		if got != want.wantPriced {
			if want.wantPriced {
				t.Errorf("cold start does not price %s from the bundled catalog; a fresh install would show it UNPRICED", key)
			} else {
				t.Errorf("cold start now prices %s, which this plan deliberately leaves unpriced (%s); if that changed on purpose, update coldStartModels and the plan", key, want.why)
			}
		}
	}
}

// TestBundledCatalogIsNotAStub guards the other direction: the catalog must
// stay broad. The stub it replaced carried two models and covered 7.5% of real
// tokens.
func TestBundledCatalogIsNotAStub(t *testing.T) {
	parsed, err := parseCatalog(bundledCatalog)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Models) < 50 {
		t.Fatalf("bundled catalog carries only %d models; it has decayed back toward the two-model stub this plan replaced", len(parsed.Models))
	}
	var openai, anthropic, google int
	for _, p := range parsed.Models {
		switch p.Provider {
		case "openai":
			openai++
		case "anthropic":
			anthropic++
		case "google":
			google++
		}
	}
	if openai == 0 || anthropic == 0 || google == 0 {
		t.Fatalf("bundled providers openai=%d anthropic=%d google=%d", openai, anthropic, google)
	}
	if !strings.HasPrefix(parsed.Version, "bundled-models-dev-g") {
		t.Fatalf("bundled catalog version %q lost its generated prefix %q", parsed.Version, "bundled-models-dev-g")
	}
}

// TestNewerBundledCatalogOutranksAPreviouslyInstalledOne is the upgrade
// regression. An install that already imported an earlier release's bundled
// catalog keeps those rows forever — they are never deleted, only outranked —
// so the catalog compiled into the running binary must win. It did not: with
// the catalog date derived from the earliest model, this build's catalog
// recorded 2026-02-12 while the shipped v0.1.0 stub recorded 2026-07-13, and
// priceLayerBefore handed every shared model back to the retired stub.
func TestNewerBundledCatalogOutranksAPreviouslyInstalledOne(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	service := New(s, "")
	service.Now = func() time.Time { return time.Date(2026, 7, 23, 0, 0, 0, 0, time.UTC) }

	// The catalog a previous release installed: the real retired version
	// string, its real 2026-07-13 date, imported before this upgrade, and a
	// price this release corrects.
	if _, err = s.Exec(ctx, `
INSERT INTO price_catalogs(version,source_kind,source_url,content_sha256,imported_at,effective_from,currency,schema_version) VALUES
 ('2026-07-13-openai-standard-v1','bundled','bundled://agentdeck/model-prices.json','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','2026-07-15T00:00:00Z','2026-07-13T00:00:00Z','USD',1);
INSERT INTO model_prices(catalog_version,model,provider,effective_from,prices_json,aliases_json) VALUES
 ('2026-07-13-openai-standard-v1','gpt-5.4','openai','2026-07-13T00:00:00Z','{"input":"999","cached_input":"999","output":"999"}','[]')`); err != nil {
		t.Fatal(err)
	}
	if err = service.ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}

	compiled, err := parseCatalog(bundledCatalog)
	if err != nil {
		t.Fatal(err)
	}
	prices, err := service.PriceList(ctx, "openai", "gpt-5.4")
	if err != nil || len(prices) != 1 {
		t.Fatalf("price list = %#v, %v", prices, err)
	}
	for _, component := range []string{"input", "cache_read", "output"} {
		got := prices[0].Provenance[component]
		if got.CatalogVersion != compiled.Version {
			t.Errorf("%s is served by catalog %q, want this binary's %q; an upgraded install is keeping a retired catalog's price (%s)",
				component, got.CatalogVersion, compiled.Version, prices[0].Prices[component])
		}
	}
}
