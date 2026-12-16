package usage

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

const embeddedFallbackVersion = "embedded_litellm_fallback"

func loadCatalogRows(ctx context.Context, db priceRowsQueryer) ([]readPriceRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT mp.model,mp.provider,c.effective_from,mp.effective_from,mp.prices_json,
mp.aliases_json,c.source_kind,c.imported_at,c.version,c.source_url,COALESCE(c.commit_sha,''),c.content_sha256,
COALESCE(c.version=(SELECT value FROM settings WHERE key='active_models_dev_catalog'),0),
COALESCE((SELECT value FROM settings WHERE key='active_models_dev_activated_at'),'')
FROM model_prices mp JOIN price_catalogs c ON c.version=mp.catalog_version ORDER BY mp.model`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []readPriceRow
	for rows.Next() {
		var row readPriceRow
		var catalogAt, modelAt, importedAt, activatedAt, prices, aliases string
		if err := rows.Scan(&row.model, &row.price.Provider, &catalogAt, &modelAt, &prices, &aliases,
			&row.order.sourceKind, &importedAt, &row.order.version, &row.sourceURL, &row.commit, &row.digest,
			&row.order.active, &activatedAt); err != nil {
			return nil, err
		}
		if row.catalogEffective, err = time.Parse(time.RFC3339Nano, catalogAt); err != nil {
			return nil, err
		}
		row.order.catalogEffective = row.catalogEffective
		if row.modelEffective, err = time.Parse(time.RFC3339Nano, modelAt); err != nil {
			return nil, err
		}
		row.price.EffectiveFrom = modelAt
		if row.order.importedAt, err = time.Parse(time.RFC3339Nano, importedAt); err != nil {
			return nil, err
		}
		if row.order.active && activatedAt != "" {
			if row.activation, err = time.Parse(time.RFC3339Nano, activatedAt); err != nil {
				return nil, err
			}
		}
		if err = json.Unmarshal([]byte(prices), &row.price.Prices); err != nil {
			return nil, err
		}
		if aliases != "" {
			if err = json.Unmarshal([]byte(aliases), &row.price.Aliases); err != nil {
				return nil, err
			}
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

type modelsDevLayers struct {
	userVersion string
	userFirst   bool
}

func modelsDevUserFirst(activated, compiled time.Time) bool {
	return !activated.Before(compiled)
}

// catalogLevel holds the catalog-level fields that decide which models.dev
// user catalog is current, and nothing from model rows or rate JSON. Each time
// is parsed on its own, so a reader that must tolerate a damaged field can tell
// which field failed and whether the selection needed it.
type catalogLevel struct {
	version string
	digest  string
	active  bool
	// activation is the parsed active_models_dev_activated_at setting; it is the
	// zero time when the setting is missing, empty or parses to the zero time.
	activation       time.Time
	catalogEffective time.Time
	importedAt       time.Time
	activationErr    error
	effectiveErr     error
	importedErr      error
}

func (l catalogLevel) order() priceLayerOrder {
	return priceLayerOrder{active: l.active, sourceKind: modelsDevKind, catalogEffective: l.catalogEffective,
		importedAt: l.importedAt, version: l.version}
}

// modelsDevSelection is the outcome of the catalog-level selection: the user
// catalog, if any, and whether it ranks above the compiled snapshot.
type modelsDevSelection struct {
	user      *catalogLevel
	userFirst bool
}

// selectModelsDevCatalog is the only place that chooses the current models.dev
// user catalog. levels holds every models.dev catalog that has at least one
// joinable model row; a catalog without one never enters the baseline join, so
// naming it in active_models_dev_catalog selects nothing. It follows the same
// order as selectedModelsDevUser and modelsDevActivation and reports an error
// only for a time field it actually had to read.
func selectModelsDevCatalog(levels []catalogLevel, compiledRetrieved time.Time) (modelsDevSelection, error) {
	var user *catalogLevel
	for i := range levels {
		if levels[i].active {
			user = &levels[i]
			break
		}
	}
	if user == nil {
		switch len(levels) {
		case 0:
			return modelsDevSelection{}, nil
		case 1:
			user = &levels[0]
		default:
			for i := range levels {
				level := &levels[i]
				if err := errors.Join(level.effectiveErr, level.importedErr); err != nil {
					return modelsDevSelection{}, err
				}
				if user == nil || priceLayerBefore(level.order(), user.order()) {
					user = level
				}
			}
		}
	}
	if user.active && user.activationErr != nil {
		return modelsDevSelection{}, user.activationErr
	}
	activation := user.activation
	if !user.active || activation.IsZero() {
		if user.importedErr != nil {
			return modelsDevSelection{}, user.importedErr
		}
		activation = user.importedAt
	}
	return modelsDevSelection{user: user, userFirst: modelsDevUserFirst(activation, compiledRetrieved)}, nil
}

// catalogLevels reduces loaded rows to one level per models.dev user catalog.
func catalogLevels(rows []readPriceRow) []catalogLevel {
	var levels []catalogLevel
	seen := map[string]bool{}
	for _, row := range rows {
		if row.order.sourceKind != modelsDevKind || seen[row.order.version] {
			continue
		}
		seen[row.order.version] = true
		levels = append(levels, catalogLevel{version: row.order.version, digest: row.digest, active: row.order.active,
			activation: row.activation, catalogEffective: row.order.catalogEffective, importedAt: row.order.importedAt})
	}
	return levels
}

func selectedModelsDevUser(rows []readPriceRow) *readPriceRow {
	var user *readPriceRow
	for i := range rows {
		row := &rows[i]
		if row.order.sourceKind == modelsDevKind && (user == nil || priceLayerBefore(row.order, user.order)) {
			user = row
		}
	}
	return user
}

func modelsDevActivation(user readPriceRow) time.Time {
	if user.activation.IsZero() {
		return user.order.importedAt
	}
	return user.activation
}

// currentCatalogRows orders both models.dev snapshots before the legacy sources.
func currentCatalogRows(rows []readPriceRow) ([]readPriceRow, PriceCatalog, modelsDevLayers, error) {
	compiled, err := bundledModelsDev()
	if err != nil {
		return nil, PriceCatalog{}, modelsDevLayers{}, err
	}
	current := readPriceRow{catalogEffective: compiled.retrieved, sourceURL: compiled.origin.URL,
		digest: compiled.origin.ContentSHA256, order: priceLayerOrder{
			sourceKind: bundledModelsDevKind, version: compiled.Version, importedAt: compiled.retrieved}}
	selection, err := selectModelsDevCatalog(catalogLevels(rows), compiled.retrieved)
	if err != nil {
		return nil, PriceCatalog{}, modelsDevLayers{}, err
	}
	var layers modelsDevLayers
	if selection.user != nil {
		layers = modelsDevLayers{userVersion: selection.user.version, userFirst: selection.userFirst}
		if layers.userFirst {
			// The first loaded row of the chosen catalog stands for it, as
			// selectedModelsDevUser's strict comparison always did.
			for _, row := range rows {
				if row.order.version == layers.userVersion {
					current = row
					break
				}
			}
		}
	}
	var selected []readPriceRow
	appendUser := func() {
		for _, row := range rows {
			if row.order.version == layers.userVersion {
				selected = append(selected, row)
			}
		}
	}
	appendCompiled := func(models map[string]modelPrice, kind, version string, at time.Time) {
		for id, model := range models {
			source := model.SourceURL
			if source == "" {
				source = compiled.origin.URL
			}
			effective, _ := time.Parse(time.RFC3339Nano, model.EffectiveFrom)
			selected = append(selected, readPriceRow{model: id, price: model, sourceURL: source,
				digest: compiled.origin.ContentSHA256, catalogEffective: at, modelEffective: effective,
				order: priceLayerOrder{sourceKind: kind, version: version}})
		}
	}
	if layers.userFirst {
		appendUser()
	}
	appendCompiled(compiled.Models, bundledModelsDevKind, compiled.Version, compiled.retrieved)
	if selection.user != nil && !layers.userFirst {
		appendUser()
	}
	slices.SortStableFunc(rows, func(a, b readPriceRow) int {
		if priceLayerBefore(a.order, b.order) {
			return -1
		}
		if priceLayerBefore(b.order, a.order) {
			return 1
		}
		return 0
	})
	for _, row := range rows {
		if !isModelsDev(row.order.sourceKind) {
			selected = append(selected, row)
		}
	}
	appendCompiled(compiled.Fallback, "bundled", embeddedFallbackVersion, time.Time{})
	catalog := PriceCatalog{Version: current.order.version, SourceKind: current.order.sourceKind,
		SourceURL: current.sourceURL, CommitSHA: current.commit, ContentSHA256: current.digest,
		EffectiveFrom: current.catalogEffective.Format(time.RFC3339Nano), ImportedAt: current.order.importedAt.Format(time.RFC3339Nano),
		Currency: pricingCurrency, SchemaVersion: 1}
	if catalog.SourceKind == bundledModelsDevKind && compiled.PricingRules != nil {
		catalog.TariffDigest, catalog.TariffRules = compiled.PricingRules.Digest, len(compiled.PricingRules.Rules)
	}
	for _, row := range selected {
		if row.order.version == catalog.Version {
			catalog.Models++
			catalog.Components += int64(len(row.price.Prices))
		}
	}
	return selected, catalog, layers, nil
}

func priceListAt(ctx context.Context, db priceRowsQueryer, providerFilter, modelFilter string, at time.Time) ([]EffectivePrice, PriceCatalog, modelsDevLayers, error) {
	rows, err := loadCatalogRows(ctx, db)
	if err != nil {
		return nil, PriceCatalog{}, modelsDevLayers{}, err
	}
	rows, current, layers, err := currentCatalogRows(rows)
	if err != nil {
		return nil, PriceCatalog{}, modelsDevLayers{}, err
	}
	models := selectBillingCatalog(rows)
	out := make([]EffectivePrice, 0, len(rows))
	list := func(id string, model billingModel, overrides []readPriceRow) {
		if model.id == "" || providerFilter != "" && model.provider != providerFilter {
			return
		}
		price := EffectivePrice{Provider: model.provider, Model: id, Unit: "USD / 1M tokens",
			Prices: map[string]string{}, Provenance: map[string]PriceProvenance{}}
		for alias, target := range modelsDevAliases {
			if model.id == target {
				if price.UserAliases == nil {
					price.UserAliases = map[string]string{}
				}
				price.UserAliases[alias] = target
			}
		}
		add := func(row readPriceRow) {
			for key, rate := range row.price.Prices {
				name := catalogComponentKey(key)
				if _, exists := price.Prices[name]; exists || name != key && row.price.Prices[name] != "" {
					continue
				}
				key = name
				price.Prices[key] = rate
				kind, version := row.order.sourceKind, row.order.version
				if version == embeddedFallbackVersion {
					kind = "embedded_litellm_fallback"
				}
				price.Provenance[key] = PriceProvenance{CatalogVersion: version, SourceKind: kind, SourceURL: row.sourceURL,
					CommitSHA: row.commit, ContentSHA256: row.digest, EffectiveFrom: row.price.EffectiveFrom}
			}
		}
		for _, row := range overrides {
			if !at.Before(row.modelEffective) {
				add(row)
			}
		}
		if len(model.legacy) != 0 {
			for _, row := range model.legacy {
				add(row)
			}
		} else if model.basis != nil {
			add(*model.basis)
		}
		out = append(out, price)
	}
	if modelFilter != "" {
		model, overrides := models.model(modelFilter, at)
		list(modelFilter, model, overrides)
	} else {
		displayed, named := map[string]bool{}, map[string]bool{}
		for _, row := range rows {
			if displayed[row.model] {
				continue
			}
			model, overrides := models.model(row.model, at)
			if model.id == row.model || slices.ContainsFunc(overrides, func(override readPriceRow) bool {
				return override.model == row.model && !at.Before(override.modelEffective)
			}) {
				list(row.model, model, overrides)
				displayed[row.model], named[normalizePriceModel(row.model)] = true, true
			}
		}
		for _, row := range rows {
			if row.order.sourceKind != "official" || at.Before(row.modelEffective) {
				continue
			}
			// The shortest spelling stands for the aliases of one lookup key.
			aliases := slices.SortedFunc(slices.Values(row.price.Aliases), func(a, b string) int {
				return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
			})
			for _, alias := range aliases {
				key := normalizePriceModel(alias)
				if named[key] {
					continue
				}
				model, overrides := models.model(alias, at)
				if slices.ContainsFunc(overrides, func(override readPriceRow) bool {
					return override.order == row.order && override.model == row.model
				}) {
					list(alias, model, overrides)
					named[key] = true
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b EffectivePrice) int {
		return strings.Compare(a.Provider+"\x00"+a.Model, b.Provider+"\x00"+b.Model)
	})
	return out, current, layers, nil
}

func catalogComponentKey(key string) string {
	switch key {
	case "cached_input":
		return "cache_read"
	case "cache_write_5m":
		return "cache_write"
	default:
		return key
	}
}
