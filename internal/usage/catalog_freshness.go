package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// How old a price catalog may get before AgentDeck calls it stale. The window is
// measured in elapsed time, so it is not affected by time zones or daylight
// saving changes (requirements R9).
const (
	PriceCatalogStaleAfterDays = 30
	priceCatalogStaleAfter     = PriceCatalogStaleAfterDays * 24 * time.Hour
)

// FreshnessState is the verdict on the age of the current price catalog.
type FreshnessState string

const (
	FreshnessCurrent     FreshnessState = "current"
	FreshnessStale       FreshnessState = "stale"
	FreshnessUnverified  FreshnessState = "unverified"
	FreshnessUnknown     FreshnessState = "unknown"
	FreshnessUnavailable FreshnessState = "unavailable"
)

// FreshnessBasis says what the age was measured from.
type FreshnessBasis string

const (
	// FreshnessBasisOnlineConfirmation is an exact basis: the content was last
	// confirmed online at BasisAt.
	FreshnessBasisOnlineConfirmation FreshnessBasis = "online_confirmation"
	// FreshnessBasisContentLowerBound is a lower bound: the content has been on
	// this Mac since BasisAt, with no online confirmation on record.
	FreshnessBasisContentLowerBound FreshnessBasis = "content_lower_bound"
	// FreshnessBasisNone means no usable time exists.
	FreshnessBasisNone FreshnessBasis = "none"
)

// Why a freshness is unknown.
const (
	FreshnessUnknownTimeMissing  = "time_missing"
	FreshnessUnknownTimeInFuture = "time_in_future"
)

// Where a confirmation came from.
const (
	ConfirmationBundledSnapshot = "bundled_snapshot"
	ConfirmationDownload        = "download"
)

// Outcomes of the last update attempt.
const (
	UpdateOutcomeNone      = "none"
	UpdateOutcomeSucceeded = priceOutcomeSucceeded
	UpdateOutcomeFailed    = priceOutcomeFailed
)

// PriceUpdateAttempt is the last `price update` that left a record. At is the
// zero time when the record has no usable time.
type PriceUpdateAttempt struct {
	Outcome     string
	At          time.Time
	Acquisition string
	ErrorClass  string
}

// PriceFreshnessFacts is the data a freshness verdict is made from. It carries
// no verdict itself, so the same facts always judge the same way.
type PriceFreshnessFacts struct {
	// Present is true when a current catalog exists at all.
	Present bool
	// Recognizable is true when the catalog-level records identify the current
	// content. A damaged selection field makes it false; no age is derived then.
	Recognizable  bool
	ContentSHA256 string
	// ConfirmedAt and ConfirmationSource describe the later of the stored
	// confirmation for this content and the bundled snapshot's retrieval time
	// (when the content is the bundled snapshot's). Zero when none applies.
	ConfirmedAt        time.Time
	ConfirmationSource string
	// FirstSeenAt is the earliest usable time this content appeared on this Mac.
	FirstSeenAt time.Time
	LastUpdate  PriceUpdateAttempt
}

// PriceFreshnessInputs is the part of the facts that a health row carries, which
// is all the row needs to be judged again later at another time.
type PriceFreshnessInputs struct {
	// BasisAt is the time the age is measured from; zero when missing.
	BasisAt time.Time
	// AgeBasis is FreshnessBasisOnlineConfirmation or
	// FreshnessBasisContentLowerBound; empty when BasisAt is missing.
	AgeBasis FreshnessBasis
	// LastUpdateOutcome is empty or UpdateOutcomeNone when nothing was recorded.
	LastUpdateOutcome string
	// LastUpdateAt is zero when the last attempt has no usable time.
	LastUpdateAt time.Time
}

// Inputs reduces the facts to what a health row carries.
func (f PriceFreshnessFacts) Inputs() PriceFreshnessInputs {
	in := PriceFreshnessInputs{LastUpdateOutcome: f.LastUpdate.Outcome, LastUpdateAt: f.LastUpdate.At}
	switch {
	case !f.ConfirmedAt.IsZero():
		in.BasisAt, in.AgeBasis = f.ConfirmedAt, FreshnessBasisOnlineConfirmation
	case !f.FirstSeenAt.IsZero():
		in.BasisAt, in.AgeBasis = f.FirstSeenAt, FreshnessBasisContentLowerBound
	}
	return in
}

// FreshnessJudgement is the verdict, without the facts it came from.
type FreshnessJudgement struct {
	State         FreshnessState
	UnknownReason string
	// AgeDays is the number of whole elapsed 24-hour blocks; meaningful only
	// when AgeKnown.
	AgeDays  int
	AgeKnown bool
	// StaleAt is basis + 720h; zero when the age is unknown.
	StaleAt time.Time
	// FailureShown reports whether the last attempt's failure is to be written
	// out (requirements R10). One rule serves the CLI hint and the health row.
	FailureShown bool
}

// JudgeFreshness is the single place that turns recorded times into a verdict.
func JudgeFreshness(now time.Time, in PriceFreshnessInputs) FreshnessJudgement {
	failed := in.LastUpdateOutcome == UpdateOutcomeFailed
	switch {
	case in.BasisAt.IsZero():
		return FreshnessJudgement{State: FreshnessUnknown, UnknownReason: FreshnessUnknownTimeMissing, FailureShown: failed}
	case in.BasisAt.After(now):
		return FreshnessJudgement{State: FreshnessUnknown, UnknownReason: FreshnessUnknownTimeInFuture, FailureShown: failed}
	}
	age := now.Sub(in.BasisAt)
	judgement := FreshnessJudgement{AgeDays: int(age / (24 * time.Hour)), AgeKnown: true, StaleAt: in.BasisAt.Add(priceCatalogStaleAfter)}
	switch {
	case age > priceCatalogStaleAfter:
		judgement.State = FreshnessStale
	case in.AgeBasis == FreshnessBasisOnlineConfirmation:
		judgement.State = FreshnessCurrent
	default:
		judgement.State = FreshnessUnverified
	}
	// A failure older than the basis was superseded by the later confirmation.
	judgement.FailureShown = failed && (in.LastUpdateAt.IsZero() || in.LastUpdateAt.After(in.BasisAt))
	return judgement
}

// Freshness is the full report for the current price catalog. Its JSON form is
// the `freshness` object of `price status`.
type Freshness struct {
	State              FreshnessState
	UnknownReason      string
	Basis              FreshnessBasis
	BasisAt            time.Time
	ConfirmedOnlineAt  time.Time
	ConfirmationSource string
	FirstSeenAt        time.Time
	StaleAfterDays     int
	AgeDays            int
	AgeKnown           bool
	AgeIsLowerBound    bool
	StaleAt            time.Time
	LastUpdate         PriceUpdateAttempt
	// FailureShown carries JudgeFreshness's verdict on the last failure to the
	// renderers; it is not part of the JSON.
	FailureShown bool
}

// CatalogFreshness judges the facts at now. Facts that name no recognizable
// catalog give unavailable.
func CatalogFreshness(now time.Time, facts PriceFreshnessFacts) Freshness {
	if !facts.Present || !facts.Recognizable {
		return Freshness{State: FreshnessUnavailable, StaleAfterDays: PriceCatalogStaleAfterDays, LastUpdate: facts.LastUpdate}
	}
	in := facts.Inputs()
	judgement := JudgeFreshness(now, in)
	basis := in.AgeBasis
	if in.BasisAt.IsZero() {
		basis = FreshnessBasisNone
	}
	return Freshness{State: judgement.State, UnknownReason: judgement.UnknownReason, Basis: basis, BasisAt: in.BasisAt,
		ConfirmedOnlineAt: facts.ConfirmedAt, ConfirmationSource: facts.ConfirmationSource, FirstSeenAt: facts.FirstSeenAt,
		StaleAfterDays: PriceCatalogStaleAfterDays, AgeDays: judgement.AgeDays, AgeKnown: judgement.AgeKnown,
		AgeIsLowerBound: basis == FreshnessBasisContentLowerBound, StaleAt: judgement.StaleAt, LastUpdate: facts.LastUpdate,
		FailureShown: judgement.FailureShown}
}

// UsagePriceCatalog is the catalog freshness subset shared by usage reports.
// It describes catalog age independently of the totals computed for a range.
type UsagePriceCatalog struct {
	State              FreshnessState  `json:"state"`
	UnknownReason      string          `json:"unknown_reason,omitempty"`
	Basis              *FreshnessBasis `json:"basis"`
	BasisAt            *string         `json:"basis_at"`
	ConfirmedOnlineAt  *string         `json:"confirmed_online_at"`
	ConfirmationSource *string         `json:"confirmation_source"`
	AgeDays            *int            `json:"age_days"`
	AgeIsLowerBound    *bool           `json:"age_is_lower_bound"`
	StaleAfterDays     int             `json:"stale_after_days"`
	StaleAt            *string         `json:"stale_at"`
}

func usagePriceCatalog(f Freshness) UsagePriceCatalog {
	catalog := UsagePriceCatalog{State: f.State, UnknownReason: f.UnknownReason, StaleAfterDays: f.StaleAfterDays}
	if f.State == FreshnessUnavailable {
		return catalog
	}
	catalog.Basis = &f.Basis
	catalog.BasisAt = freshnessTime(f.BasisAt)
	catalog.ConfirmedOnlineAt = freshnessTime(f.ConfirmedOnlineAt)
	catalog.ConfirmationSource = emptyToNil(f.ConfirmationSource)
	catalog.AgeIsLowerBound = &f.AgeIsLowerBound
	catalog.StaleAt = freshnessTime(f.StaleAt)
	if f.AgeKnown {
		catalog.AgeDays = &f.AgeDays
	}
	return catalog
}

// commitUsageReport obtains optional freshness from the pricing snapshot that
// supplied the report's amounts. A caller with no metadata keeps the same
// transaction work as a data-only read.
func (r *pricingRead) commitUsageReport(ctx context.Context, now time.Time, catalog *UsagePriceCatalog) error {
	if catalog != nil {
		facts, err := readPriceFreshnessFacts(ctx, r.tx)
		if err != nil {
			return err
		}
		*catalog = usagePriceCatalog(CatalogFreshness(now, facts))
	}
	return r.tx.Commit()
}

func freshnessTime(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	text := t.UTC().Format(time.RFC3339Nano)
	return &text
}

// MarshalJSON writes the documented `last_update` object: an empty record is
// only its outcome; any attempt has `at` (null when it has no usable time) and
// `acquisition`, and a failure its `error_class`.
func (a PriceUpdateAttempt) MarshalJSON() ([]byte, error) {
	if a.Outcome == "" || a.Outcome == UpdateOutcomeNone {
		return json.Marshal(struct {
			Outcome string `json:"outcome"`
		}{UpdateOutcomeNone})
	}
	return json.Marshal(struct {
		Outcome     string  `json:"outcome"`
		At          *string `json:"at"`
		Acquisition string  `json:"acquisition"`
		ErrorClass  string  `json:"error_class,omitempty"`
	}{a.Outcome, freshnessTime(a.At), a.Acquisition, a.ErrorClass})
}

// MarshalJSON writes the documented `freshness` object. Unavailable keeps only
// state, stale_after_days and last_update; every other field is null.
func (f Freshness) MarshalJSON() ([]byte, error) {
	var basis *string
	var lower *bool
	var age *int
	if f.State != FreshnessUnavailable {
		text, bound := string(f.Basis), f.AgeIsLowerBound
		basis, lower = &text, &bound
		if f.AgeKnown {
			age = &f.AgeDays
		}
	}
	return json.Marshal(struct {
		State              FreshnessState     `json:"state"`
		UnknownReason      string             `json:"unknown_reason,omitempty"`
		Basis              *string            `json:"basis"`
		BasisAt            *string            `json:"basis_at"`
		ConfirmedOnlineAt  *string            `json:"confirmed_online_at"`
		ConfirmationSource *string            `json:"confirmation_source"`
		FirstSeenAt        *string            `json:"first_seen_at"`
		StaleAfterDays     int                `json:"stale_after_days"`
		AgeDays            *int               `json:"age_days"`
		AgeIsLowerBound    *bool              `json:"age_is_lower_bound"`
		StaleAt            *string            `json:"stale_at"`
		LastUpdate         PriceUpdateAttempt `json:"last_update"`
	}{f.State, f.UnknownReason, basis, freshnessTime(f.BasisAt), freshnessTime(f.ConfirmedOnlineAt),
		emptyToNil(f.ConfirmationSource), freshnessTime(f.FirstSeenAt), f.StaleAfterDays, age, lower,
		freshnessTime(f.StaleAt), f.LastUpdate})
}

func emptyToNil(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// priceReadConn opens the read-only transaction facts are read in; both
// *sql.DB and *sql.Conn satisfy it.
type priceReadConn interface {
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
}

// ReadPriceFreshnessFacts reads the facts in one read-only transaction on the
// caller's connection. It never loads model rows or rate JSON and so does not
// share the baseline's all-or-nothing parse: each catalog-level time is parsed
// on its own, and a damaged one that the selection does not need is ignored.
func ReadPriceFreshnessFacts(ctx context.Context, conn priceReadConn) (PriceFreshnessFacts, error) {
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return PriceFreshnessFacts{}, err
	}
	defer tx.Rollback()
	facts, err := readPriceFreshnessFacts(ctx, tx)
	if err != nil {
		return PriceFreshnessFacts{}, err
	}
	return facts, tx.Commit()
}

// PriceFreshness reads the facts and judges them at the service clock. The
// boolean is false when the current content cannot be recognized; that is not an
// error and the Freshness is then the zero value. It never touches the network.
func (s *Service) PriceFreshness(ctx context.Context) (Freshness, bool, error) {
	facts, err := ReadPriceFreshnessFacts(ctx, s.Store.DB)
	if err != nil {
		return Freshness{}, false, err
	}
	if !facts.Recognizable {
		return Freshness{}, false, nil
	}
	return CatalogFreshness(s.now(), facts), true, nil
}

type priceFreshnessQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readPriceFreshnessFacts(ctx context.Context, q priceFreshnessQueryer) (PriceFreshnessFacts, error) {
	compiled, err := bundledModelsDev()
	if err != nil {
		return PriceFreshnessFacts{}, err
	}
	facts := PriceFreshnessFacts{Present: true}
	if facts.LastUpdate, err = readLastPriceUpdate(ctx, q); err != nil {
		return PriceFreshnessFacts{}, err
	}
	var active, activated string
	if err = q.QueryRowContext(ctx, `SELECT COALESCE((SELECT value FROM settings WHERE key=?),''),
COALESCE((SELECT value FROM settings WHERE key=?),'')`, activePriceCatalogKey, activePriceCatalogTimeKey).Scan(&active, &activated); err != nil {
		return PriceFreshnessFacts{}, err
	}
	// Only a catalog with at least one model row can be selected: the baseline
	// reads catalogs through a join with model_prices.
	rows, err := q.QueryContext(ctx, `SELECT c.version,c.content_sha256,c.effective_from,c.imported_at FROM price_catalogs c
WHERE c.source_kind=? AND EXISTS (SELECT 1 FROM model_prices mp WHERE mp.catalog_version=c.version) ORDER BY c.version`, modelsDevKind)
	if err != nil {
		return PriceFreshnessFacts{}, err
	}
	defer rows.Close()
	var levels []catalogLevel
	for rows.Next() {
		var level catalogLevel
		var effective, imported string
		if err = rows.Scan(&level.version, &level.digest, &effective, &imported); err != nil {
			return PriceFreshnessFacts{}, err
		}
		level.catalogEffective, level.effectiveErr = time.Parse(time.RFC3339Nano, effective)
		level.importedAt, level.importedErr = time.Parse(time.RFC3339Nano, imported)
		if level.active = level.version == active; level.active && activated != "" {
			level.activation, level.activationErr = time.Parse(time.RFC3339Nano, activated)
		}
		levels = append(levels, level)
	}
	if err = rows.Err(); err != nil {
		return PriceFreshnessFacts{}, err
	}
	if err = rows.Close(); err != nil {
		return PriceFreshnessFacts{}, err
	}
	selection, err := selectModelsDevCatalog(levels, compiled.retrieved)
	if err != nil {
		return facts, nil
	}
	facts.Recognizable = true
	facts.ContentSHA256 = compiled.origin.ContentSHA256
	if selection.user != nil && selection.userFirst {
		facts.ContentSHA256 = selection.user.digest
	}
	bundled := facts.ContentSHA256 == compiled.origin.ContentSHA256
	if facts.ConfirmedAt, facts.ConfirmationSource, err = readConfirmation(ctx, q, facts.ContentSHA256, compiled.retrieved, bundled); err != nil {
		return PriceFreshnessFacts{}, err
	}
	if facts.FirstSeenAt, err = readFirstSeen(ctx, q, facts.ContentSHA256, compiled.retrieved, bundled); err != nil {
		return PriceFreshnessFacts{}, err
	}
	return facts, nil
}

// readConfirmation returns the later of this content's stored online
// confirmation and, for the bundled snapshot's own bytes, the snapshot's
// retrieval time. A stored value that does not parse does not apply.
func readConfirmation(ctx context.Context, q priceFreshnessQueryer, digest string, bundledAt time.Time, bundled bool) (time.Time, string, error) {
	var at time.Time
	var source string
	stored, found, err := readSetting(ctx, q, priceConfirmedOnlineKeyPrefix+digest)
	if err != nil {
		return time.Time{}, "", err
	}
	if found {
		if parsed, parseErr := time.Parse(time.RFC3339Nano, stored); parseErr == nil && !parsed.IsZero() {
			at, source = parsed.UTC(), ConfirmationDownload
		}
	}
	if bundled && !bundledAt.Before(at) {
		at, source = bundledAt.UTC(), ConfirmationBundledSnapshot
	}
	return at, source, nil
}

// readFirstSeen returns the earliest usable effective_from of any catalog row
// with this content, and for the bundled snapshot's bytes also its retrieval
// time. Rows whose time does not parse are skipped.
func readFirstSeen(ctx context.Context, q priceFreshnessQueryer, digest string, bundledAt time.Time, bundled bool) (time.Time, error) {
	var first time.Time
	if bundled {
		first = bundledAt.UTC()
	}
	rows, err := q.QueryContext(ctx, `SELECT effective_from FROM price_catalogs WHERE content_sha256=?`, digest)
	if err != nil {
		return time.Time{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return time.Time{}, err
		}
		if at, parseErr := time.Parse(time.RFC3339Nano, raw); parseErr == nil && !at.IsZero() && (first.IsZero() || at.Before(first)) {
			first = at.UTC()
		}
	}
	return first, rows.Err()
}

// readLastPriceUpdate decodes the last attempt. A record that does not decode
// counts as no record; a record whose time does not parse keeps its outcome and
// loses only the time.
func readLastPriceUpdate(ctx context.Context, q priceFreshnessQueryer) (PriceUpdateAttempt, error) {
	raw, found, err := readSetting(ctx, q, priceUpdateLastAttemptKey)
	if err != nil || !found {
		return PriceUpdateAttempt{Outcome: UpdateOutcomeNone}, err
	}
	var record priceUpdateAttemptRecord
	if json.Unmarshal([]byte(raw), &record) != nil ||
		record.Outcome != priceOutcomeSucceeded && record.Outcome != priceOutcomeFailed {
		return PriceUpdateAttempt{Outcome: UpdateOutcomeNone}, nil
	}
	attempt := PriceUpdateAttempt{Outcome: record.Outcome, Acquisition: record.Acquisition, ErrorClass: record.ErrorClass}
	if at, parseErr := time.Parse(time.RFC3339Nano, record.At); parseErr == nil && !at.IsZero() {
		attempt.At = at.UTC()
	}
	return attempt, nil
}

func readSetting(ctx context.Context, q priceFreshnessQueryer, key string) (string, bool, error) {
	var value string
	err := q.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return value, err == nil, err
}
