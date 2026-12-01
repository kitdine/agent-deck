package usage

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"
	"time"
)

// CheckCatalogRefresh reports the models and aliases of the previous bundle that
// the generated one no longer bills the same. Both bundles go through the
// catalog that bills calls. A model of the new snapshot may change its rates;
// one that is left to the compiled fallback must keep every rate, whatever row
// carries it.
func CheckCatalogRefresh(previous, generated []byte) error {
	old, err := bundleBilling(previous)
	if err != nil {
		return fmt.Errorf("previous bundle: %w", err)
	}
	if len(old.document.Models) == 0 {
		return errors.New("previous bundle has no primary models")
	}
	next, err := bundleBilling(generated)
	if err != nil {
		return err
	}
	ids := make(map[string]bool)
	for _, models := range []map[string]modelPrice{old.document.Models, old.document.Fallback} {
		for id, row := range models {
			ids[id] = true
			for _, alias := range row.Aliases {
				ids[alias] = true
			}
		}
	}
	var missing, changed []string
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		before, _ := old.model(id, time.Time{})
		after, _ := next.model(id, time.Time{})
		if isModernBillingModel(after) {
			continue
		}
		unpriced, rates := changedRates(before, after)
		if unpriced {
			missing = append(missing, id)
		}
		if len(rates) != 0 {
			changed = append(changed, fmt.Sprintf("%s (%s)", id, strings.Join(rates, ", ")))
		}
	}
	var failures []error
	if len(missing) != 0 {
		failures = append(failures, fmt.Errorf("removed models.dev models need compiled fallback rows: %s", strings.Join(missing, ", ")))
	}
	if len(changed) != 0 {
		failures = append(failures, fmt.Errorf("compiled fallback changes rates: %s", strings.Join(changed, "; ")))
	}
	return errors.Join(failures...)
}

// changedRates bills every token kind in every speed mode and context that
// either row distinguishes and a call can use. It reports whether a kind lost its price, then
// the rates that differ. A kind without a price may gain one.
func changedRates(before, after billingModel) (bool, []string) {
	modes, contexts := map[string]bool{"standard": true}, map[int64]bool{0: true}
	for _, model := range []billingModel{before, after} {
		for mode := range model.modes {
			modes[mode] = true
		}
		for mode, tiers := range model.tiers {
			modes[mode] = true
			for _, tier := range tiers {
				contexts[tier.over+1] = true
			}
		}
	}
	var unpriced bool
	var changed []string
	for _, mode := range pricingTiers {
		if !modes[mode] {
			continue
		}
		for _, context := range slices.Sorted(maps.Keys(contexts)) {
			for _, token := range []string{"input", "output", "cache_read", "cache_write", "cache_write_1h"} {
				previous, next := billedRate(before, mode, context, token), billedRate(after, mode, context, token)
				switch {
				case previous == nil:
				case next == nil:
					unpriced = true
				case previous.Cmp(next) != 0:
					label := token
					if mode != "standard" {
						label = mode + " " + label
					}
					if context != 0 {
						label = fmt.Sprintf("%s over %d", label, context-1)
					}
					changed = append(changed, label)
				}
			}
		}
	}
	return unpriced, changed
}

func billedRate(model billingModel, mode string, context int64, token string) *big.Rat {
	_, rate, _ := catalogRate(invocationRules{}, time.Time{}, tariffSelection{tier: mode, context: &context},
		model, billingToken{kind: token, count: 1}, nil, nil, catalogDetails)
	return rate
}

type bundleCatalog struct {
	billingCatalog
	document bundledCatalogDocument
}

func bundleBilling(data []byte) (bundleCatalog, error) {
	var out bundleCatalog
	if err := json.Unmarshal(data, &out.document); err != nil {
		return out, err
	}
	var rows []readPriceRow
	for _, layer := range []struct {
		models map[string]modelPrice
		kind   string
	}{{out.document.Models, bundledModelsDevKind}, {out.document.Fallback, "bundled"}} {
		for _, id := range slices.Sorted(maps.Keys(layer.models)) {
			rows = append(rows, readPriceRow{model: id, price: layer.models[id], order: priceLayerOrder{sourceKind: layer.kind}})
		}
	}
	out.billingCatalog = selectBillingCatalog(rows)
	return out, nil
}

// checkCatalogKeys rejects two IDs or two aliases of one table that price the
// same key: which one applies would depend on their order.
func checkCatalogKeys(models map[string]modelPrice) error {
	seen, owners := make(map[string]string, len(models)), make(map[string]string)
	for _, id := range slices.Sorted(maps.Keys(models)) {
		for _, alias := range models[id].Aliases {
			key := normalizePriceModel(alias)
			if other, ok := owners[key]; ok && other != id {
				return fmt.Errorf("models %s and %s share the alias key %s", other, id, key)
			}
			owners[key] = id
		}
		key := normalizePriceModel(id)
		if other, ok := seen[key]; ok {
			return fmt.Errorf("models %s and %s share the price key %s", other, id, key)
		}
		seen[key] = id
	}
	return nil
}
