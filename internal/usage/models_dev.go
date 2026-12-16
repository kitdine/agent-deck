package usage

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	ModelsDevURL         = "https://models.dev/api.json"
	modelsDevKind        = "models_dev"
	bundledModelsDevKind = "bundled_models_dev"
	anthropicPricingURL  = "https://platform.claude.com/docs/en/about-claude/pricing"
)

var nativeModelProviders = []string{
	"openai", "anthropic", "google", "deepseek", "xai", "mistral", "cohere",
	"moonshotai", "minimax", "zai", "alibaba", "stepfun", "perplexity",
	"ai21", "inception", "nvidia", "meta", "sarvam", "upstage",
}

func ValidModelProvider(provider string) bool {
	for _, native := range nativeModelProviders {
		if native == provider {
			return true
		}
	}
	return false
}

// These providers also list third-party models in their first-party API.
func firstPartyModel(provider, id string) bool {
	switch provider {
	case "alibaba":
		return strings.HasPrefix(id, "qwen")
	case "nvidia":
		return strings.HasPrefix(id, "nvidia/")
	case "sarvam":
		return strings.HasPrefix(id, "sarvam-")
	default:
		return true
	}
}

var modelsDevID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:/@-]{0,191}$`)

// User-specified gateway mapping, not a vendor-published model alias.
var modelsDevAliases = map[string]string{
	"gemini-3.8-flash-n": "gemini-3.8-flash",
	// Antigravity displays this model without the suffix its only published
	// price carries.
	"gemini-3.1-pro": "gemini-3.1-pro-preview",
	// Antigravity agent names without a published price. The user mapped them
	// by name to the current Flash and Pro models on 2026-12-07.
	"gemini-flash-worker-agy":        "gemini-flash-latest",
	"gemini-pro-orchestrator-g1-pro": "gemini-pro-latest",
}

type modelsDevRates struct {
	Input  json.Number `json:"input"`
	Output json.Number `json:"output"`
	Read   json.Number `json:"cache_read"`
	Write  json.Number `json:"cache_write"`
}

func (r modelsDevRates) addTo(prices map[string]string, prefix string) error {
	for key, raw := range map[string]json.Number{
		"input": r.Input, "output": r.Output, "cache_read": r.Read, "cache_write": r.Write,
	} {
		if raw == "" {
			continue
		}
		if len(raw) > 32 {
			return fmt.Errorf("price has too many digits")
		}
		if exponent := strings.IndexAny(string(raw), "eE"); exponent >= 0 {
			n, err := strconv.Atoi(string(raw[exponent+1:]))
			if err != nil || n < -18 || n > 18 {
				return fmt.Errorf("price exponent is out of range")
			}
		}
		value, err := decimal(string(raw))
		if err != nil {
			return err
		}
		prices[prefix+key] = exactPrice(value, 0)
	}
	return nil
}

type modelsDevCost struct {
	modelsDevRates
	Tiers []struct {
		modelsDevRates
		Tier struct {
			Type string `json:"type"`
			Size int64  `json:"size"`
		} `json:"tier"`
	} `json:"tiers"`
}

func (c modelsDevCost) addTo(prices map[string]string, mode string) error {
	base := ""
	if mode != "standard" {
		base = "mode." + mode + "."
	}
	if err := c.modelsDevRates.addTo(prices, base); err != nil {
		return err
	}
	seen := make(map[int64]bool, len(c.Tiers))
	for _, tier := range c.Tiers {
		if tier.Tier.Type != "context" {
			continue
		}
		if tier.Tier.Size <= 0 || seen[tier.Tier.Size] {
			return fmt.Errorf("invalid or duplicate context threshold %d", tier.Tier.Size)
		}
		seen[tier.Tier.Size] = true
		prefix := "tier." + mode + "." + strconv.FormatInt(tier.Tier.Size, 10) + "."
		if err := tier.modelsDevRates.addTo(prices, prefix); err != nil {
			return err
		}
	}
	return nil
}

// modelsDevCatalog only imports first-party token prices. The existing
// prices_json map holds mode and context rate keys without a schema change.
// ModelsDevCoverageError reports the counts in a snapshot rejected for
// insufficient first-party coverage. Error preserves the CLI wire message.
type ModelsDevCoverageError struct {
	Models      int
	OpenAI      int
	Anthropic   int
	InvalidRows int
}

func (e *ModelsDevCoverageError) Error() string {
	return fmt.Sprintf("models.dev catalog has insufficient first-party coverage (%d models, %d OpenAI, %d Anthropic, %d invalid rows)",
		e.Models, e.OpenAI, e.Anthropic, e.InvalidRows)
}

func modelsDevCatalog(data []byte, retrieved time.Time) (catalog, error) {
	type providerSnapshot struct {
		Models map[string]json.RawMessage `json:"models"`
	}
	type modelSnapshot struct {
		Cost         *modelsDevCost `json:"cost"`
		Experimental struct {
			Modes map[string]struct {
				Cost *modelsDevCost `json:"cost"`
			} `json:"modes"`
		} `json:"experimental"`
	}
	var providers map[string]json.RawMessage
	if err := json.Unmarshal(data, &providers); err != nil {
		return catalog{}, fmt.Errorf("decode models.dev catalog: %w", err)
	}
	out := catalog{SchemaVersion: 1, Version: "models-dev-" + hash(data), Currency: pricingCurrency, Models: map[string]modelPrice{}}
	accepted := map[string]int{}
	for _, provider := range nativeModelProviders {
		raw := providers[provider]
		if raw == nil {
			continue
		}
		var snapshot providerSnapshot
		if err := json.Unmarshal(raw, &snapshot); err != nil {
			out.Skipped++
			continue
		}
		for id, raw := range snapshot.Models {
			if !firstPartyModel(provider, id) {
				continue
			}
			var model modelSnapshot
			if !modelsDevID.MatchString(id) || json.Unmarshal(raw, &model) != nil {
				out.Skipped++
				continue
			}
			if model.Cost == nil {
				continue
			}
			if model.Cost.Input == "" || model.Cost.Output == "" {
				out.Skipped++
				continue
			}
			prices := make(map[string]string)
			if err := model.Cost.addTo(prices, "standard"); err != nil {
				out.Skipped++
				continue
			}
			modes := make(map[string]bool, len(model.Experimental.Modes))
			bad := false
			for raw, mode := range model.Experimental.Modes {
				tier := pricingTier(raw)
				if mode.Cost != nil && tier != "" && tier != "standard" {
					if modes[tier] || mode.Cost.addTo(prices, tier) != nil {
						bad = true
						break
					}
					modes[tier] = true
				}
			}
			if bad {
				out.Skipped++
				continue
			}
			if _, exists := out.Models[id]; !exists {
				out.Models[id] = modelPrice{Provider: provider, EffectiveFrom: retrieved.UTC().Format(time.RFC3339Nano), Prices: prices}
				accepted[provider]++
			}
		}
	}
	if len(out.Models) < 100 || accepted["openai"] < 10 || accepted["anthropic"] < 10 {
		return catalog{}, &ModelsDevCoverageError{
			Models: len(out.Models), OpenAI: accepted["openai"], Anthropic: accepted["anthropic"], InvalidRows: out.Skipped,
		}
	}
	for alias, id := range modelsDevAliases {
		if _, exists := out.Models[alias]; exists {
			continue
		}
		if price, ok := out.Models[id]; ok {
			price.Aliases = append(price.Aliases, alias)
			out.Models[id] = price
		}
	}
	return out, nil
}

func isModelsDev(kind string) bool {
	return kind == modelsDevKind || kind == bundledModelsDevKind
}

// ReadModelsDevSnapshot accepts the original JSON bytes or their gzip archive.
func ReadModelsDevSnapshot(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var input io.Reader = file
	if strings.HasSuffix(path, ".gz") {
		compressed, err := gzip.NewReader(file)
		if err != nil {
			return nil, err
		}
		defer compressed.Close()
		input = compressed
	}
	data, err := io.ReadAll(io.LimitReader(input, priceCatalogMaxBytes+1))
	if err == nil && len(data) > priceCatalogMaxBytes {
		err = errors.New("models.dev snapshot exceeds size limit")
	}
	return data, err
}
