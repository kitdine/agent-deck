package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"time"
)

// PriceHTTPClient is an injectable adapter for the explicit price update path.
// Production applies a bounded total timeout to the catalog download.
var PriceHTTPClient = newPriceHTTPClient

const (
	liteLLMPriceURLPrefix = "https://raw.githubusercontent.com/BerriAI/litellm/"
	liteLLMPriceURLSuffix = "/model_prices_and_context_window.json"
	priceHTTPTimeout      = 60 * time.Second
	priceHTTPAttempts     = 3
	priceCatalogMaxBytes  = 32 << 20
)

func newPriceHTTPClient() *http.Client {
	return &http.Client{Timeout: priceHTTPTimeout}
}

// UpdateModelsDev validates the complete snapshot before opening a write
// transaction. A failed download, validation or import leaves history intact.
//
// Every call leaves one record of itself in settings (architecture B1): a
// success inside the import transaction, a failure in a small transaction of its
// own after the catalog tables were left untouched.
func (s *Service) UpdateModelsDev(ctx context.Context, path string, client *http.Client) (map[string]any, error) {
	acquisition := priceAcquisitionDownload
	if path != "" {
		acquisition = priceAcquisitionFile
	}
	result, class, err := s.updateModelsDev(ctx, path, client, acquisition)
	if err != nil {
		s.recordFailedPriceUpdate(ctx, acquisition, class)
		return nil, err
	}
	return result, nil
}

func (s *Service) updateModelsDev(ctx context.Context, path string, client *http.Client, acquisition string) (map[string]any, string, error) {
	if client == nil {
		client = newPriceHTTPClient()
	}
	var data []byte
	var c catalog
	var err error
	var retrieved time.Time
	class := priceErrorNetwork
	for attempt := 1; ; attempt++ {
		var retry bool
		if path != "" {
			class = priceErrorStorage
			data, err = ReadModelsDevSnapshot(path)
			if err != nil && !isPathError(err) {
				class = priceErrorInvalidCatalog
			}
		} else {
			data, retry, err = fetchPriceBody(ctx, client, ModelsDevURL, nil, priceCatalogMaxBytes)
			class = classifyPriceFetchError(err)
		}
		if err == nil {
			retrieved = s.now().UTC()
			c, err = modelsDevCatalog(data, retrieved)
			class = priceErrorInvalidCatalog
			retry = path == "" && retryableTruncatedJSON(err)
		}
		if err == nil {
			break
		}
		if !retry || attempt == priceHTTPAttempts {
			return nil, class, fmt.Errorf("price update: %w", err)
		}
		if err = waitPriceRetry(ctx, attempt); err != nil {
			return nil, priceErrorNetwork, fmt.Errorf("price update: %w", err)
		}
	}
	digest := hash(data)
	recorded, err := s.importParsedCatalogWithRecord(ctx, c, modelsDevKind, ModelsDevURL, "", retrieved, digest,
		&priceUpdateRecord{acquisition: acquisition, at: retrieved})
	if err != nil {
		return nil, priceErrorStorage, err
	}
	return map[string]any{"version": c.Version, "models": len(c.Models), "source_url": ModelsDevURL,
		"retrieved_at": recorded, "content_sha256": digest, "skipped": c.Skipped}, "", nil
}

func isPathError(err error) bool {
	var pathErr *fs.PathError
	return errors.As(err, &pathErr)
}

// classifyPriceFetchError maps a failed download to its recorded class. Only the
// class is stored, never the error text, which can carry paths or response
// content.
func classifyPriceFetchError(err error) string {
	var status priceHTTPStatusError
	var tooLarge priceResponseTooLargeError
	switch {
	case err == nil:
		return priceErrorNetwork
	case errors.As(err, &status):
		return priceErrorHTTPStatus
	case errors.As(err, &tooLarge):
		return priceErrorInvalidCatalog
	default:
		return priceErrorNetwork
	}
}

func validOverrideComponent(component string) bool {
	switch component {
	case "input", "output", "cached_input", "cache_read", "cache_write", "cache_write_5m", "cache_write_1h":
		return true
	default:
		return false
	}
}

// ImportOfficialCatalog imports a local catalog envelope with its optional
// v2 rules. The catalog URL describes the document and each rule carries its
// own independently validated sources and validity bounds.
func (s *Service) ImportOfficialCatalog(ctx context.Context, data []byte, sourceURL string) error {
	source, err := url.Parse(sourceURL)
	if err != nil || source.Scheme != "https" || source.Hostname() == "" || source.User != nil {
		return errors.New("official catalog requires an absolute HTTPS provenance URL without user credentials")
	}
	c, err := parseCatalog(data)
	if err != nil {
		return err
	}
	for model, price := range c.Models {
		if _, err := time.Parse(time.RFC3339Nano, price.EffectiveFrom); err != nil {
			return fmt.Errorf("official catalog model %q effective_from: %w", model, err)
		}
		for component, amount := range price.Prices {
			if !validOverrideComponent(component) {
				return fmt.Errorf("official catalog model %q has unknown price component %q", model, component)
			}
			if _, err := decimal(amount); err != nil {
				return fmt.Errorf("official catalog model %q component %q: %w", model, component, err)
			}
		}
	}
	_, err = s.importParsedCatalog(ctx, c, "official", sourceURL, "", s.now(), hash(data))
	return err
}

func (s *Service) importCatalog(ctx context.Context, data []byte, kind, url, commit string, effective time.Time, contentHash string) error {
	c, err := parseCatalog(data)
	if err != nil {
		return err
	}
	_, err = s.importParsedCatalog(ctx, c, kind, url, commit, effective, contentHash)
	return err
}

func (s *Service) importParsedCatalog(ctx context.Context, c catalog, kind, url, commit string, effective time.Time, contentHash string) (string, error) {
	return s.importParsedCatalogWithRecord(ctx, c, kind, url, commit, effective, contentHash, nil)
}

// importParsedCatalogWithRecord imports like importParsedCatalog and, when the
// import is a price update, records it in the same transaction.
func (s *Service) importParsedCatalogWithRecord(ctx context.Context, c catalog, kind, url, commit string, effective time.Time, contentHash string, update *priceUpdateRecord) (string, error) {
	if !validSHA256(contentHash) {
		return "", errors.New("invalid catalog content SHA-256")
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	recorded := effective.Format(time.RFC3339Nano)
	result, err := tx.ExecContext(ctx, `INSERT INTO price_catalogs(version,source_kind,source_url,commit_sha,content_sha256,imported_at,effective_from,currency,schema_version)
VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(version) DO NOTHING`, c.Version, kind, url, commit, contentHash, s.now().Format(time.RFC3339Nano), recorded, c.Currency, c.SchemaVersion)
	if err != nil {
		return "", err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return "", err
	}
	if inserted == 0 {
		var existingHash, existingKind string
		if err = tx.QueryRowContext(ctx, `SELECT content_sha256,source_kind,effective_from FROM price_catalogs WHERE version=?`, c.Version).Scan(&existingHash, &existingKind, &recorded); err != nil {
			return "", err
		}
		if existingKind != kind {
			return "", fmt.Errorf("price catalog version %q already has another source kind", c.Version)
		}
		if existingHash != contentHash {
			if kind != "bundled" || existingKind != "bundled" {
				return "", fmt.Errorf("price catalog version %q already has different content", c.Version)
			}
			// Bundled versions identify semantic content. A different encoding
			// can keep the original provenance only if the stored rates match.
			matches, err := storedCatalogModelsMatch(ctx, tx, c)
			if err != nil {
				return "", err
			}
			if !matches {
				return "", fmt.Errorf("price catalog version %q already has different content", c.Version)
			}
		}
	} else {
		for name, p := range c.Models {
			prices, _ := json.Marshal(p.Prices)
			aliases, _ := json.Marshal(p.Aliases)
			if _, err = tx.ExecContext(ctx, `INSERT INTO model_prices(catalog_version,model,provider,effective_from,prices_json,aliases_json) VALUES(?,?,?,?,?,?)`, c.Version, name, p.Provider, p.EffectiveFrom, prices, aliases); err != nil {
				return "", err
			}
		}
	}
	switch {
	case kind == bundledModelsDevKind:
		// Compiled policies can use a newer rule vocabulary than another
		// binary opening the same core schema. Clear early development copies.
		if _, err := tx.ExecContext(ctx, `DELETE FROM price_rule_sets WHERE catalog_version IN
(SELECT version FROM price_catalogs WHERE source_kind=?)`, bundledModelsDevKind); err != nil {
			return "", err
		}
	case c.PricingRules != nil || inserted == 0:
		if err := storeCatalogPriceRules(ctx, tx, c.Version, c.PricingRules); err != nil {
			return "", err
		}
	}
	if kind == modelsDevKind {
		if err := activateModelsDevCatalog(ctx, tx, c.Version, s.now()); err != nil {
			return "", err
		}
		if update != nil {
			// After the activation function returns, never inside it: on the
			// same-selection path it saves the serving revision, rewrites the
			// activation time and writes the revision back, which would undo
			// any settings change made in between (architecture B1).
			if err := recordPriceUpdateSuccess(ctx, tx, contentHash, *update); err != nil {
				return "", err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return recorded, nil
}

const activePriceCatalogKey = "active_models_dev_catalog"
const activePriceCatalogTimeKey = "active_models_dev_activated_at"

func activateModelsDevCatalog(ctx context.Context, tx *sql.Tx, version string, at time.Time) error {
	compiled, err := bundledModelsDev()
	if err != nil {
		return err
	}
	var selected, stamp string
	err = tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT value FROM settings WHERE key=?),''),
COALESCE((SELECT value FROM settings WHERE key=?),'')`,
		activePriceCatalogKey, activePriceCatalogTimeKey).Scan(&selected, &stamp)
	if err != nil {
		return err
	}
	previous, _ := time.Parse(time.RFC3339Nano, stamp)
	if selected == version && !previous.IsZero() && !at.After(previous) {
		return nil
	}
	if selected == "" || previous.IsZero() {
		// Older states may lack one or both activation settings. Use the
		// same imported snapshot fallback as readers before changing them.
		rows, err := loadCatalogRows(ctx, tx)
		if err != nil {
			return err
		}
		if user := selectedModelsDevUser(rows); user != nil {
			selected, previous = user.order.version, modelsDevActivation(*user)
		}
		if selected == version && previous.After(at) {
			at = previous
		}
	}
	sameSelection := selected == version && modelsDevUserFirst(previous, compiled.retrieved) == modelsDevUserFirst(at, compiled.retrieved)
	var servingRevision int64
	if sameSelection {
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM serving_generation WHERE singleton=1").Scan(&servingRevision); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?),(?,?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value WHERE value!=excluded.value`, activePriceCatalogKey, version, activePriceCatalogTimeKey, at.UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	if sameSelection {
		// Schema 39 bumps the serving revision on every settings update.
		// Only the activation timestamp changed, so keep the previously
		// published revision. Both writes are private to this transaction.
		_, err = tx.ExecContext(ctx, "UPDATE serving_generation SET revision=? WHERE singleton=1", servingRevision)
		return err
	}
	// A different snapshot or precedence can change prices even if the
	// compiled snapshot still supplies most of the models.
	_, err = tx.ExecContext(ctx, `UPDATE price_catalogs SET imported_at=imported_at WHERE version=?`, version)
	return err
}

// Recorded update facts (architecture B1). They live in settings, which keeps
// the core schema unchanged.
const (
	priceConfirmedOnlineKeyPrefix = "price_catalog_confirmed_online:"
	priceUpdateLastAttemptKey     = "price_update_last_attempt"

	priceAcquisitionDownload = "download"
	priceAcquisitionFile     = "file"
	priceOutcomeSucceeded    = "succeeded"
	priceOutcomeFailed       = "failed"

	priceErrorNetwork        = "network"
	priceErrorHTTPStatus     = "http_status"
	priceErrorInvalidCatalog = "invalid_catalog"
	priceErrorStorage        = "storage"
)

type priceUpdateRecord struct {
	acquisition string
	at          time.Time
}

// priceUpdateAttemptRecord is the stored JSON of price_update_last_attempt.
type priceUpdateAttemptRecord struct {
	At          string `json:"at"`
	Acquisition string `json:"acquisition"`
	Outcome     string `json:"outcome"`
	ErrorClass  string `json:"error_class,omitempty"`
}

const upsertSettingSQL = `INSERT INTO settings(key,value) VALUES(?,?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value WHERE value!=excluded.value`

type settingExecer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func writePriceUpdateAttempt(ctx context.Context, db settingExecer, record priceUpdateAttemptRecord) error {
	encoded, err := json.Marshal(record)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, upsertSettingSQL, priceUpdateLastAttemptKey, string(encoded))
	return err
}

// recordPriceUpdateSuccess runs inside the import transaction. A download
// confirms the content online, also when the same content was downloaded again;
// a file import records the attempt but never writes a confirmation.
func recordPriceUpdateSuccess(ctx context.Context, tx *sql.Tx, contentHash string, update priceUpdateRecord) error {
	at := update.at.UTC().Format(time.RFC3339Nano)
	if update.acquisition == priceAcquisitionDownload {
		if _, err := tx.ExecContext(ctx, upsertSettingSQL, priceConfirmedOnlineKeyPrefix+contentHash, at); err != nil {
			return err
		}
	}
	return writePriceUpdateAttempt(ctx, tx, priceUpdateAttemptRecord{At: at, Acquisition: update.acquisition, Outcome: priceOutcomeSucceeded})
}

// recordFailedPriceUpdate writes the failure in a transaction of its own that
// touches only settings. When it cannot be written the record is lost and the
// original error still reaches the caller.
func (s *Service) recordFailedPriceUpdate(ctx context.Context, acquisition, class string) {
	_ = writePriceUpdateAttempt(context.WithoutCancel(ctx), s.Store.DB, priceUpdateAttemptRecord{
		At: s.now().UTC().Format(time.RFC3339Nano), Acquisition: acquisition, Outcome: priceOutcomeFailed, ErrorClass: class})
}

func storedCatalogModelsMatch(ctx context.Context, tx *sql.Tx, c catalog) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT model,provider,effective_from,prices_json,aliases_json FROM model_prices WHERE catalog_version=?`, c.Version)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	matched := 0
	for rows.Next() {
		var model, prices, aliases string
		var stored modelPrice
		if err := rows.Scan(&model, &stored.Provider, &stored.EffectiveFrom, &prices, &aliases); err != nil {
			return false, err
		}
		if err := json.Unmarshal([]byte(prices), &stored.Prices); err != nil {
			return false, err
		}
		if err := json.Unmarshal([]byte(aliases), &stored.Aliases); err != nil {
			return false, err
		}
		want, ok := c.Models[model]
		if !ok || stored.Provider != want.Provider || stored.EffectiveFrom != want.EffectiveFrom ||
			!maps.Equal(stored.Prices, want.Prices) || !slices.Equal(stored.Aliases, want.Aliases) {
			return false, nil
		}
		matched++
	}
	return matched == len(c.Models), rows.Err()
}

func storeCatalogPriceRules(ctx context.Context, tx *sql.Tx, version string, rules *PriceRuleSet) error {
	var stored string
	err := tx.QueryRowContext(ctx, `SELECT rules_json FROM price_rule_sets WHERE catalog_version=?`, version).Scan(&stored)
	missing := errors.Is(err, sql.ErrNoRows)
	if err != nil && !missing {
		return err
	}
	if rules == nil {
		if missing {
			return nil
		}
		return fmt.Errorf("price catalog version %q already has different pricing rules", version)
	}
	// State can be reopened by rc.1, which recognizes only these validity bases.
	for _, rule := range rules.Rules {
		switch rule.Validity.Basis {
		case PriceRuleEffective, PriceRuleObserved, PriceRuleAnnouncement:
		default:
			return fmt.Errorf("price rule %q: validity basis %q cannot be persisted", rule.ID, rule.Validity.Basis)
		}
	}
	encoded, err := json.Marshal(rules)
	if err != nil {
		return err
	}
	if missing {
		// A pre-migration catalog can have legacy model rows without its rule
		// set. Keep the original import and fill the rules in this transaction.
		_, err := tx.ExecContext(ctx, `INSERT INTO price_rule_sets(catalog_version,rules_json) VALUES(?,?)`, version, string(encoded))
		return err
	}
	if stored != string(encoded) {
		existing, err := decodePriceRules([]byte(stored), true)
		if err != nil {
			return err
		}
		if existing.Digest != rules.Digest {
			return fmt.Errorf("price catalog version %q already has different pricing rules", version)
		}
	}
	return nil
}

// CatalogPriceRules returns the validated rules for a stored version. A nil
// result means this version has no stored rule set.
func (s *Service) CatalogPriceRules(ctx context.Context, version string) (*PriceRuleSet, error) {
	supported, err := s.hasPricingFactsStorage(ctx)
	if err != nil || !supported {
		return nil, err
	}
	var raw string
	err = s.Store.DB.QueryRowContext(ctx, `SELECT p.rules_json FROM price_rule_sets p JOIN price_catalogs c ON c.version=p.catalog_version
WHERE p.catalog_version=? AND c.source_kind!=?`, version, bundledModelsDevKind).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rules, err := decodePriceRules([]byte(raw), true)
	if err != nil {
		return nil, err
	}
	return &rules, nil
}

func retryableTruncatedJSON(err error) bool {
	var syntaxErr *json.SyntaxError
	return errors.As(err, &syntaxErr) && syntaxErr.Error() == "unexpected end of JSON input"
}

func fetchPriceBody(ctx context.Context, client *http.Client, url string, headers map[string]string, maxBytes int64) ([]byte, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, false, err
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, ctx.Err() == nil, err
	}
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	closeErr := resp.Body.Close()
	if readErr != nil {
		return nil, true, readErr
	}
	if closeErr != nil {
		return nil, true, closeErr
	}
	if resp.StatusCode != http.StatusOK {
		return nil, retryablePriceStatus(resp.StatusCode), priceHTTPStatusError(resp.Status)
	}
	if len(data) > int(maxBytes) {
		return nil, false, priceResponseTooLargeError(maxBytes)
	}
	return data, false, nil
}

// priceHTTPStatusError is a non-200 response; its text is the response status.
type priceHTTPStatusError string

func (e priceHTTPStatusError) Error() string { return string(e) }

// priceResponseTooLargeError keeps the original message text; the type only
// lets the failure be recorded as an invalid catalog rather than a network fault.
type priceResponseTooLargeError int64

func (e priceResponseTooLargeError) Error() string {
	return fmt.Sprintf("response exceeds %d bytes", int64(e))
}

func retryablePriceStatus(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= http.StatusInternalServerError
}

func waitPriceRetry(ctx context.Context, attempt int) error {
	timer := time.NewTimer(time.Duration(attempt) * 100 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
