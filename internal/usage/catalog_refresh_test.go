package usage

import (
	"fmt"
	"strings"
	"testing"
)

func TestCatalogRefreshFollowsDatedLookup(t *testing.T) {
	const previous = `{"models":{"openai/example-2026-01-01[1m]":{"prices_per_million":{"input":"1"}},"claude-test-4.5-20260101":{"prices_per_million":{"input":"1"}}}}`
	for _, tc := range []struct {
		name string
		next string
	}{
		{"modern base", `{"models":{"example":{"prices_per_million":{"input":"2"}},"claude-test-4-5":{"prices_per_million":{"input":"2"}}}}`},
		{"fallback base", `{"fallback_models":{"example":{"prices_per_million":{"input":"1"}},"claude-test-4-5":{"prices_per_million":{"input":"1"}}}}`},
		{"exact fallback", `{"fallback_models":{"example-2026-01-01":{"prices_per_million":{"input":"1"}},"claude-test-4-5-20260101":{"prices_per_million":{"input":"1"}}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := CheckCatalogRefresh([]byte(previous), []byte(tc.next)); err != nil {
				t.Fatalf("priced dated IDs rejected: %v", err)
			}
		})
	}
}

func TestCatalogRefreshRejectsLostContextTiersAndSpeedModes(t *testing.T) {
	const previous = `{
		"models":{
			"context-model":{"prices_per_million":{"input":"2","tier.standard.200000.input":"4"}},
			"speed-model":{"prices_per_million":{"input":"2","mode.fast.input":"7"}},
			"still-current":{"prices_per_million":{"input":"2","tier.standard.200000.input":"4"}},
			"dated-20260101":{"prices_per_million":{"input":"2","mode.fast.input":"8"}}
		},
		"fallback_models":{
			"prior-fallback":{"prices_per_million":{"input":"2","output":"3","tier.fast.200000.output":"5"}}
		}
	}`
	const next = `{
		"models":{"still-current":{},"dated":{}},
		"fallback_models":{"context-model":{"prices_per_million":{"input":"2"}},"speed-model":{"prices_per_million":{"input":"2"}},"prior-fallback":{"prices_per_million":{"input":"2","output":"3"}}}
	}`
	err := CheckCatalogRefresh([]byte(previous), []byte(next))
	const want = "compiled fallback changes rates: context-model (input over 200000); prior-fallback (fast output over 200000); speed-model (fast input)"
	if err == nil || err.Error() != want {
		t.Fatalf("lost tier and mode entries = %v, want %s", err, want)
	}
}

func TestCatalogRefreshRejectsEmptyPreviousPrimary(t *testing.T) {
	const bundle = `{"models":{},"fallback_models":{"retired":{"prices_per_million":{"input":"2"}}}}`
	err := CheckCatalogRefresh([]byte(bundle), []byte(bundle))
	if err == nil || !strings.Contains(err.Error(), "previous bundle has no primary models") {
		t.Fatalf("previous bundle with empty primary accepted: %v", err)
	}
}

func TestCatalogRefreshRejectsUnpricedExactFallback(t *testing.T) {
	const previous = `{"models":{"example-2026-01-01":{"prices_per_million":{"input":"1"}}}}`
	const next = `{"fallback_models":{
		"example":{"prices_per_million":{"input":"2"}},
		"example-2026-01-01":{"prices_per_million":{"input":"invalid"}}
	}}`
	err := CheckCatalogRefresh([]byte(previous), []byte(next))
	if err == nil || !strings.Contains(err.Error(), "need compiled fallback rows: example-2026-01-01") {
		t.Fatalf("unpriced exact fallback covered a retired ID: %v", err)
	}
}

func TestCatalogRefreshKeepsAliasesPriced(t *testing.T) {
	const previous = `{"models":{"example":{"aliases":["example-gateway"],"prices_per_million":{"input":"1","tier.standard.200000.input":"2"}}}}`
	const missing = "removed models.dev models need compiled fallback rows: "
	const lost = "compiled fallback changes rates: "
	const bands = " (input over 200000)"
	for _, tc := range []struct{ name, next, want string }{
		{"model kept with alias", `{"models":{"example":{"aliases":["example-gateway"],"prices_per_million":{"input":"3"}}}}`, ""},
		{"model kept without alias", `{"models":{"example":{"prices_per_million":{"input":"3"}}}}`, missing + "example-gateway"},
		{"alias is its own model", `{"models":{"example":{"prices_per_million":{"input":"3"}},"example-gateway":{"prices_per_million":{"input":"4"}}}}`, ""},
		{"fallback without alias", `{"fallback_models":{"example":{"prices_per_million":{"input":"1"}}}}`, missing + "example-gateway\n" + lost + "example" + bands},
		{"fallback with alias", `{"fallback_models":{"example":{"aliases":["example-gateway"],"prices_per_million":{"input":"1"}}}}`, lost + "example" + bands + "; example-gateway" + bands},
		{"exact row wins over alias", `{"models":{"other":{"aliases":["example-gateway"],"prices_per_million":{"input":"3"}},"example":{"prices_per_million":{"input":"3"}}},"fallback_models":{"example-gateway":{"prices_per_million":{"output":"1"}}}}`, missing + "example-gateway"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ""
			if err := CheckCatalogRefresh([]byte(previous), []byte(tc.next)); err != nil {
				got = err.Error()
			}
			if got != tc.want {
				t.Fatalf("check = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCatalogRefreshRequiresEveryPreviousBaseRate(t *testing.T) {
	const previous = `{"models":{"example":{"prices_per_million":{"input":"1","output":"2","cache_read":"0"}}}}`
	for prices, kept := range map[string]bool{
		`{"input":"1","output":"2","cache_read":"0"}`:                   true,
		`{"input":"1","output":"2","cache_read":"0","cache_write":"3"}`: true,
		`{"cache_read":"0"}`:             false,
		`{"input":"1","output":"2"}`:     false,
		`{"input":"1","cache_read":"0"}`: false,
	} {
		err := CheckCatalogRefresh([]byte(previous), []byte(`{"fallback_models":{"example":{"prices_per_million":`+prices+`}}}`))
		if (err == nil) != kept {
			t.Errorf("fallback %s: %v, want kept=%v", prices, err, kept)
		}
	}
}

func TestCatalogRefreshPrefersModernBaseOverExactFallback(t *testing.T) {
	const previous = `{"models":{"example-2026-01-01":{"prices_per_million":{"input":"1","mode.fast.input":"2"}}}}`
	const next = `{"models":{"example":{"prices_per_million":{"input":"3"}}},"fallback_models":{"example-2026-01-01":{"prices_per_million":{"input":"1"}}}}`
	if err := CheckCatalogRefresh([]byte(previous), []byte(next)); err != nil {
		t.Fatalf("dated ID priced through its modern base was rejected: %v", err)
	}
}

func TestCatalogRefreshKeepsAModelNamedLikeAnAlias(t *testing.T) {
	const previous = `{"models":{"example":{"aliases":["example-gateway"],"prices_per_million":{"input":"1"}},"example-gateway":{"prices_per_million":{"input":"1","mode.fast.input":"2"}}}}`
	const next = `{"models":{"example":{"prices_per_million":{"input":"1"}}},"fallback_models":{"example-gateway":{"prices_per_million":{"input":"1"}}}}`
	err := CheckCatalogRefresh([]byte(previous), []byte(next))
	const want = "compiled fallback changes rates: example-gateway (fast input)"
	if err == nil || err.Error() != want {
		t.Fatalf("check = %v, want %s", err, want)
	}
}

func TestCatalogRefreshComparesEffectiveRows(t *testing.T) {
	for _, tc := range []struct{ name, previous, next, want string }{
		{"exact model shadows a normalized alias",
			`{"models":{"claude-x-4-5":{"prices_per_million":{"input":"1"}}},"fallback_models":{"owner":{"aliases":["claude-x-4.5"],"prices_per_million":{"input":"1","cache_read":"1"}}}}`,
			`{"fallback_models":{"claude-x-4-5":{"prices_per_million":{"input":"1"}},"owner":{"prices_per_million":{"input":"1","cache_read":"1"}}}}`, ""},
		{"dated alias was priced by a modern base",
			`{"models":{"claude-x-4-5":{"prices_per_million":{"input":"1","output":"2"}}},"fallback_models":{"owner":{"aliases":["claude-x-4-5-20260101"],"prices_per_million":{"input":"1"}}}}`,
			`{"fallback_models":{"claude-x-4-5":{"prices_per_million":{"input":"1","output":"2"}},"owner":{"aliases":["claude-x-4-5-20260101"],"prices_per_million":{"input":"1"}}}}`,
			"removed models.dev models need compiled fallback rows: claude-x-4-5-20260101"},
		{"cached_input substitutes cache_read",
			`{"models":{"x":{"prices_per_million":{"input":"1","cache_read":"1"}}}}`,
			`{"fallback_models":{"x":{"prices_per_million":{"input":"1","cached_input":"1"}}}}`, ""},
		{"cache_write_5m substitutes cache_write",
			`{"models":{"x":{"prices_per_million":{"input":"1","cache_write":"1"}}}}`,
			`{"fallback_models":{"x":{"prices_per_million":{"input":"1","cache_write_5m":"1"}}}}`, ""},
		{"negative rate is no price",
			`{"models":{"x":{"prices_per_million":{"input":"1"}}}}`,
			`{"fallback_models":{"x":{"prices_per_million":{"input":"-1"}}}}`,
			"removed models.dev models need compiled fallback rows: x"},
		{"anthropic one hour write is priced from input",
			`{"models":{"x":{"provider":"anthropic","prices_per_million":{"input":"1","cache_write_1h":"2"}}}}`,
			`{"fallback_models":{"x":{"provider":"anthropic","prices_per_million":{"input":"1"}}}}`, ""},
		{"provider change drops the implied one hour write",
			`{"models":{"x":{"provider":"anthropic","prices_per_million":{"input":"1"}}}}`,
			`{"fallback_models":{"x":{"provider":"openai","prices_per_million":{"input":"1"}}}}`,
			"removed models.dev models need compiled fallback rows: x"},
		{"alias alone loses its speed mode",
			`{"models":{"x":{"aliases":["x-gateway"],"prices_per_million":{"input":"1","mode.fast.input":"3"}}}}`,
			`{"models":{"x":{"prices_per_million":{"input":"1","mode.fast.input":"3"}}},"fallback_models":{"x-gateway":{"prices_per_million":{"input":"1"}}}}`,
			"compiled fallback changes rates: x-gateway (fast input)"},
		{"fallback keeps its speed mode",
			`{"fallback_models":{"x":{"prices_per_million":{"input":"1","mode.fast.input":"3"}}}}`,
			`{"fallback_models":{"x":{"prices_per_million":{"input":"1","mode.fast.input":"3"}}}}`, ""},
		{"fallback keeps a speed tier",
			`{"models":{"x":{"prices_per_million":{"input":"1","tier.fast.200000.input":"3"}}}}`,
			`{"fallback_models":{"x":{"prices_per_million":{"input":"1","tier.fast.200000.input":"3"}}}}`, ""},
		{"fallback cannot apply a standard context tier",
			`{"models":{"x":{"prices_per_million":{"input":"1","tier.standard.200000.input":"3"}}}}`,
			`{"fallback_models":{"x":{"prices_per_million":{"input":"1","tier.standard.200000.input":"3"}}}}`,
			"compiled fallback changes rates: x (input over 200000)"},
		{"legacy standard tiers never applied",
			`{"fallback_models":{"x":{"prices_per_million":{"input":"1","tier.standard.200000.input":"3"}}}}`,
			`{"fallback_models":{"x":{"prices_per_million":{"input":"1"}}}}`, ""},
		{"fallback loses its speed mode",
			`{"fallback_models":{"x":{"prices_per_million":{"input":"1","mode.fast.input":"3"}}}}`,
			`{"fallback_models":{"x":{"prices_per_million":{"input":"1"}}}}`,
			"compiled fallback changes rates: x (fast input)"},
		{"anthropic fast one hour write is downgraded",
			`{"models":{"x":{"provider":"anthropic","prices_per_million":{"input":"1","mode.fast.input":"3"}}}}`,
			`{"fallback_models":{"x":{"provider":"anthropic","prices_per_million":{"input":"1","cache_write_1h":"2","mode.fast.input":"3"}}}}`,
			"compiled fallback changes rates: x (fast cache_write_1h)"},
		{"ignored component does not count",
			`{"fallback_models":{"x":{"provider":"openai","prices_per_million":{"input":"1","cache_write":"2","mode.fast.cache_write":"4","mode.fast.cache_write_1h":"5"}}}}`,
			`{"fallback_models":{"x":{"provider":"openai","prices_per_million":{"input":"1","cache_write":"2","mode.fast.cache_write":"4"}}}}`, ""},
		{"fallback drops one of two speed tiers",
			`{"models":{"x":{"prices_per_million":{"input":"1","tier.fast.100.input":"2","tier.fast.200.input":"3"}}}}`,
			`{"fallback_models":{"x":{"prices_per_million":{"input":"1","tier.fast.100.input":"2"}}}}`,
			"compiled fallback changes rates: x (fast input over 200)"},
		{"fallback changes a base rate",
			`{"models":{"x":{"prices_per_million":{"input":"1","output":"2"}}}}`,
			`{"fallback_models":{"x":{"prices_per_million":{"input":"1","output":"3"}}}}`,
			"compiled fallback changes rates: x (output)"},
		{"tier at the base rate carries no amount",
			`{"models":{"x":{"prices_per_million":{"input":"1","tier.standard.100.input":"1"}}}}`,
			`{"fallback_models":{"x":{"prices_per_million":{"input":"1"}}}}`, ""},
		{"fallback adds a speed mode",
			`{"models":{"x":{"prices_per_million":{"input":"1"}}}}`,
			`{"fallback_models":{"x":{"prices_per_million":{"input":"1","mode.fast.input":"2"}}}}`,
			"compiled fallback changes rates: x (fast input)"},
		{"fallback adds a speed tier",
			`{"models":{"x":{"prices_per_million":{"input":"1"}}}}`,
			`{"fallback_models":{"x":{"prices_per_million":{"input":"1","tier.fast.100.input":"2"}}}}`,
			"compiled fallback changes rates: x (fast input over 100)"},
		{"a mode no call can use does not count",
			`{"models":{"x":{"prices_per_million":{"input":"1","mode.priority.input":"2","tier.priority.100.input":"4"}}}}`,
			`{"fallback_models":{"x":{"prices_per_million":{"input":"1","mode.priority.input":"3"}}}}`, ""},
		{"an unpriced kind may gain a price",
			`{"models":{"x":{"prices_per_million":{"input":"1"}}}}`,
			`{"fallback_models":{"x":{"prices_per_million":{"input":"1","cache_read":"1"}}}}`, ""},
		{"only anthropic has a one hour write price",
			`{"models":{"x":{"provider":"anthropic","prices_per_million":{"cache_write":"1","cache_write_1h":"2"}},"y":{"provider":"openai","prices_per_million":{"cache_write":"1"}}}}`,
			`{"fallback_models":{"x":{"provider":"anthropic","prices_per_million":{"cache_write":"1"}},"y":{"provider":"openai","prices_per_million":{"cache_write":"1"}}}}`,
			"removed models.dev models need compiled fallback rows: x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ""
			if err := CheckCatalogRefresh([]byte(withKept(tc.previous)), []byte(withKept(tc.next))); err != nil {
				got = err.Error()
			}
			if got != tc.want {
				t.Fatalf("check = %q, want %q", got, tc.want)
			}
		})
	}
}

func withKept(bundle string) string {
	if strings.HasPrefix(bundle, `{"models":{`) {
		return strings.Replace(bundle, `{"models":{`, `{"models":{"kept":{},`, 1)
	}
	return strings.Replace(bundle, `{"fallback_models":`, `{"models":{"kept":{}},"fallback_models":`, 1)
}

func TestCatalogRefreshIsStableForSharedKeys(t *testing.T) {
	const previous = `{"models":{"kept":{}},"fallback_models":{"claude-x-4-5":{"prices_per_million":{"input":"1"}},"claude-x-4.5":{"prices_per_million":{"input":"1","cache_read":"1"}}}}`
	const next = `{"models":{"kept":{}},"fallback_models":{"claude-x-4-5":{"prices_per_million":{"input":"1"}}}}`
	want := fmt.Sprint(CheckCatalogRefresh([]byte(previous), []byte(next)))
	for range 64 {
		if got := fmt.Sprint(CheckCatalogRefresh([]byte(previous), []byte(next))); got != want {
			t.Fatalf("check changed from %q to %q", want, got)
		}
	}
	price := modelPrice{Provider: "anthropic"}
	err := checkCatalogKeys(map[string]modelPrice{"claude-x-4-5": price, "claude-x-4.5": price})
	if err == nil || !strings.Contains(err.Error(), "claude-x-4-5 and claude-x-4.5 share the price key claude-x-4-5") {
		t.Fatalf("shared price key accepted: %v", err)
	}
	if err := checkCatalogKeys(map[string]modelPrice{"claude-x-4-5": price, "claude-x-4-6": price}); err != nil {
		t.Fatal(err)
	}
	aliased := func(alias string) modelPrice { return modelPrice{Aliases: []string{alias}} }
	err = checkCatalogKeys(map[string]modelPrice{"a": aliased("claude-y-4.5"), "b": aliased("claude-y-4-5")})
	if err == nil || !strings.Contains(err.Error(), "models a and b share the alias key claude-y-4-5") {
		t.Fatalf("shared alias key accepted: %v", err)
	}
	if err := checkCatalogKeys(map[string]modelPrice{"a": {Aliases: []string{"claude-y-4.5", "claude-y-4-5", "b"}}, "b": aliased("c")}); err != nil {
		t.Fatal(err)
	}
}
