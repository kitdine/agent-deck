package usage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

const RequestPricingVersion = 1

const (
	pricingComplete    = "complete"
	pricingPartial     = "partial"
	pricingUnavailable = "unavailable"
)

const (
	reasonModel = "model_unresolved"

	reasonUnmetered = "component_unmetered"
	reasonCounts    = "conflicting_counts"

	reasonCoverage = "activity_coverage_unavailable"
)

// RequestPricingEvidence contains only pricing selectors independently tied
// to this admitted invocation by its fact producer. APIEndpoint identifies
// the corresponding public API operation; ChannelEndpoint is where it ran.
// Eligibility holds allowlisted tariff qualifications, never account IDs.
type RequestPricingEvidence struct {
	ActualModel     string   `json:"actual_model,omitempty"`
	RequestedTier   string   `json:"requested_tier,omitempty"`
	APIEndpoint     string   `json:"api_endpoint,omitempty"`
	Region          string   `json:"region,omitempty"`
	Channel         string   `json:"channel,omitempty"`
	ChannelEndpoint string   `json:"channel_endpoint,omitempty"`
	Activity        string   `json:"activity,omitempty"`
	ChatGPT         bool     `json:"chatgpt,omitempty"`
	Eligibility     []string `json:"eligibility,omitempty"`
}

// The scanner can attach a verified native channel to an invocation fact.
// A live route, AgentDeck provider selection, or an unbound observation cannot
// change an earlier call's billing channel.
func antigravityPricingEvidence(event storedEvent) RequestPricingEvidence {
	facts := event.Facts
	if facts == nil || facts.Source != "antigravity_jsonl" || facts.Association != "planner_response" ||
		facts.ObservedAt != event.EventAt || facts.Pricing == nil {
		return RequestPricingEvidence{}
	}
	switch facts.Pricing.Channel {
	case "personal_subscription", "api_key":
		return RequestPricingEvidence{Channel: facts.Pricing.Channel}
	default:
		return RequestPricingEvidence{}
	}
}

// antigravityOfficialRoute attributes every Antigravity call to the built-in
// official provider. AgentDeck cannot switch Antigravity to another provider,
// so its calls, past ones included, ran on the native sign-in.
func antigravityOfficialRoute() eventAttribution {
	return eventAttribution{provider: "official", multiplier: "1", quality: "exact",
		reason: attributionReasonEffectiveRoute, spendEligible: true}
}

func unattributedPricingRoute() eventAttribution {
	return eventAttribution{provider: "unknown", multiplier: "1", quality: "unattributed"}
}

type PricingAmount struct {
	value       *big.Rat
	Currency    string  `json:"currency"`
	Status      string  `json:"status"`
	Amount      *string `json:"amount"`
	KnownAmount *string `json:"known_amount"`
}

type PricingReference struct {
	Basis         string   `json:"basis"`
	Currency      string   `json:"currency"`
	AsOf          string   `json:"as_of,omitempty"`
	Amount        *string  `json:"amount"`
	Lower         *string  `json:"lower,omitempty"`
	Upper         *string  `json:"upper,omitempty"`
	Tier          string   `json:"tier,omitempty"`
	ContextUnit   string   `json:"context_unit,omitempty"`
	TTLCandidates []string `json:"ttl_candidates,omitempty"`
}

type PricingComponent struct {
	Kind           string             `json:"kind"`
	Quantity       int64              `json:"quantity"`
	Unit           string             `json:"unit"`
	Currency       string             `json:"currency"`
	Rate           *string            `json:"rate"`
	Amount         *string            `json:"amount"`
	RuleID         string             `json:"rule_id"`
	SourceURL      string             `json:"source_url,omitempty"`
	EffectiveFrom  *PriceRuleBoundary `json:"effective_from,omitempty"`
	EffectiveUntil *PriceRuleBoundary `json:"effective_until,omitempty"`
	Modifier       *PricingPolicy     `json:"modifier,omitempty"`
	Treatment      *PricingPolicy     `json:"treatment,omitempty"`
}

type PricingPolicy struct {
	ID         string `json:"policy_id"`
	RuleID     string `json:"rule_id"`
	SourceURL  string `json:"source_url,omitempty"`
	Multiplier string `json:"multiplier,omitempty"`
}

type PricingSubscription struct {
	Channel                 string         `json:"channel"`
	Status                  string         `json:"status"`
	Activity                string         `json:"activity"`
	QuotaEligibility        string         `json:"quota_eligibility"`
	QuotaReason             string         `json:"quota_reason"`
	SubscriptionLongContext string         `json:"subscription_long_context"`
	PolicyID                string         `json:"policy_id,omitempty"`
	SpeedPolicy             *PricingPolicy `json:"speed_policy,omitempty"`
}

// InvocationPricing is the shared calculation result, including the identity
// and evidence needed by quota consumers. Reporting owns its wire projection.
type InvocationPricing struct {
	Client        string
	EventKey      string
	SessionID     string
	EventAt       string
	Version       int
	RuleSet       string
	ObservedModel string
	PricedModel   string
	RequestedTier string
	ExecutedTier  string
	ContextTier   string
	APIEquivalent PricingAmount
	Components    []PricingComponent
	Subscription  PricingSubscription
	Reasons       []string
	Legacy        Result
	LegacyError   string
}

type InvocationPricingFilter struct {
	Client    string
	SessionID string
	Model     string
	From      time.Time
	To        time.Time
	// Tree accounting reads the occurrence before selecting its subtotal.
	treeIDs     []string
	occurrences bool
}

type InvocationPricingRead struct {
	KnowledgeCutoff time.Time
	RuleSet         string
	Invocations     []InvocationPricing
	Reasons         []string
}

// PriceInvocations evaluates precisely the admitted events and returns the
// quota handoff. Reporting uses the same reader inside its reducers.
func (s *Service) PriceInvocations(ctx context.Context, filter InvocationPricingFilter) (InvocationPricingRead, error) {
	return s.projectedReader().priceInvocations(ctx, filter)
}

// A retry that recaptures the tree also rebuilds the request projection.
type usageReader struct{ *Service }

func (s usageReader) open(ctx context.Context, cutoff time.Time) (*pricingRead, error) {
	read, _, err := s.openWithTree(ctx, cutoff, false, 0, nil)
	return read, err
}

// Verify the two-database vector before scanning the evidence. A moved tree
// discards this attempt's transaction without paying for a full projection.
func (s usageReader) openWithTree(ctx context.Context, cutoff time.Time, tree bool, attempt int, pinned *store.ServingGeneration) (*pricingRead, usageTreeRead, error) {
	read, err := s.openPricingRead(ctx, cutoff)
	if err != nil {
		return nil, usageTreeRead{}, err
	}
	var view usageTreeRead
	if tree {
		view, err = s.readVerifiedTree(ctx, read, attempt, pinned)
	}
	if err != nil {
		read.tx.Rollback()
		return nil, usageTreeRead{}, err
	}
	// The Codex projection is built in this transaction the first time a
	// read can observe a Codex row. A selection of another client does
	// not depend on Codex evidence and never pays for or fails on it.
	read.codexLazy = true
	return read, view, nil
}

func (s usageReader) priceInvocations(ctx context.Context, filter InvocationPricingFilter) (InvocationPricingRead, error) {
	read, err := s.open(ctx, s.now())
	if err != nil {
		return InvocationPricingRead{}, err
	}
	defer read.tx.Rollback()
	out := InvocationPricingRead{KnowledgeCutoff: read.rules.cutoff, RuleSet: read.rules.digest, Invocations: []InvocationPricing{}}
	err = read.visit(ctx, filter, func(event storedEvent, at time.Time) error {
		_, priced, err := read.priceDetailed(event, at)
		if err != nil {
			return err
		}
		out.Invocations = append(out.Invocations, priced)
		return nil
	})
	if err != nil {
		return InvocationPricingRead{}, err
	}
	if err := read.tx.Commit(); err != nil {
		return InvocationPricingRead{}, err
	}
	return out, nil
}

type pricingRead struct {
	tx    *sql.Tx
	codex *codexReadView
	// codexLazy defers codex to the first read that can observe Codex.
	// codexErr keeps that read's failure for every later Codex read.
	codexLazy bool
	codexErr  error
	resolver  readPriceResolver
	rules     invocationRules
	supported bool
	native    bool // the snapshot holds a native Codex response
	revision  int64
}

// Provider history, request facts, and the catalog come from one read snapshot.
func (s *Service) openPricingRead(ctx context.Context, cutoff time.Time) (*pricingRead, error) {
	r, err := s.openEventRead(ctx)
	if err != nil {
		return nil, err
	}
	if err := r.loadPricing(ctx, cutoff); err != nil {
		r.tx.Rollback()
		return nil, err
	}
	return r, nil
}

// Standalone signal queries may need only the projected occurrences.
// Keep pricing on this same transaction when a selected call needs it.
func (s *Service) openEventRead(ctx context.Context) (*pricingRead, error) {
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			tx.Rollback()
		}
	}()
	var schema int
	var native bool
	// The projection asks whether any native response exists. Answer it in
	// the snapshot's first statement so each read keeps its query count.
	if err := tx.QueryRowContext(ctx, `SELECT version,EXISTS(SELECT 1 FROM usage_events WHERE event_key GLOB 'codex:response:*') FROM schema_metadata`).Scan(&schema, &native); err != nil {
		return nil, err
	}
	// Schema 32 added the revision used by the derived publication cache.
	var revision int64
	if schema >= 32 {
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM usage_derived_metadata WHERE singleton=1").Scan(&revision); err != nil {
			return nil, err
		}
	}
	success = true
	return &pricingRead{tx: tx, supported: schema >= store.PricingFactsSchemaVersion, native: native, revision: revision}, nil
}

func (r *pricingRead) loadPricing(ctx context.Context, cutoff time.Time) error {
	timeline, err := store.ReadProviderTimeline(ctx, r.tx)
	if err != nil {
		return err
	}
	r.resolver, err = loadReadPriceRows(ctx, r.tx, timeline)
	if err != nil {
		return err
	}
	r.rules, err = loadInvocationRules(ctx, r.tx, cutoff, r.supported, r.resolver.billing.layers)
	return err
}

func (s *Service) openProjectedEvents(ctx context.Context) (*pricingRead, error) {
	r, err := s.openEventRead(ctx)
	if err != nil {
		return nil, err
	}
	r.codexLazy = true
	return r, nil
}

func (r *pricingRead) price(event storedEvent, at time.Time) (eventAttribution, InvocationPricing, error) {
	attribution, err := r.resolver.priceForEvent(event)
	if err != nil {
		return attribution, InvocationPricing{}, err
	}
	return attribution, r.rules.evaluateCatalog(r.resolver.billing, event, at, attribution, catalogAggregate), nil
}

func (r *pricingRead) priceDetailed(event storedEvent, at time.Time) (eventAttribution, InvocationPricing, error) {
	attribution, err := r.resolver.priceForEvent(event)
	if err != nil {
		return attribution, InvocationPricing{}, err
	}
	return attribution, r.evaluate(event, at, attribution), nil
}

func (r *pricingRead) evaluate(event storedEvent, at time.Time, attribution eventAttribution) InvocationPricing {
	return r.rules.catalogPrice(r.resolver.billing, event, at, attribution)
}

func (r *pricingRead) visit(ctx context.Context, filter InvocationPricingFilter, visit func(storedEvent, time.Time) error) error {
	return r.visitPage(ctx, filter, 0, 0, false, visit)
}

func (r *pricingRead) visitPage(ctx context.Context, filter InvocationPricingFilter, limit, offset int, exactPartition bool, visit func(storedEvent, time.Time) error) error {
	if r.codex == nil && !r.codexLazy {
		return r.visitStoredPage(ctx, filter, limit, offset, exactPartition, visit)
	}
	v, err := r.codexFor(ctx, filter.Client)
	if err != nil {
		return err
	}
	return r.visitProjectedPage(ctx, v, filter, limit, offset, exactPartition, visit)
}

func (r *pricingRead) visitStoredPage(ctx context.Context, filter InvocationPricingFilter, limit, offset int, exactPartition bool, visit func(storedEvent, time.Time) error) error {
	query := requestEventSelect(r.supported)
	var clauses []string
	if !filter.occurrences {
		clauses = invocationReadClauses(r.supported, filter.SessionID != "")
	}
	var args []any
	add := func(clause string, value any) {
		clauses, args = append(clauses, clause), append(args, value)
	}
	if filter.Client != "" || exactPartition {
		add("e.client=?", filter.Client)
	}
	if filter.SessionID != "" {
		add("e.session_id=?", filter.SessionID)
	}
	if len(filter.treeIDs) != 0 {
		ids, err := json.Marshal(filter.treeIDs)
		if err != nil {
			return err
		}
		add("e.session_id IN (SELECT value FROM json_each(?))", string(ids))
	}
	if filter.Model != "" || exactPartition {
		add("e.model=?", filter.Model)
	}
	if !filter.From.IsZero() {
		add("e.event_at>=?", filter.From.UTC().Truncate(time.Second).Format("2006-01-02T15:04:05"))
	}
	if !filter.To.IsZero() {
		add("e.event_at<?", filter.To.UTC().Truncate(time.Second).Add(time.Second).Format("2006-01-02T15:04:05"))
	}
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	query += " ORDER BY substr(e.event_at,1,19),substr(e.event_at,20,length(e.event_at)-20),e.event_key"
	if limit > 0 {
		query += " LIMIT ? OFFSET ?"
		args = append(args, limit, offset)
	}
	rows, err := r.tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	return visitRequestEvents(rows, func(event storedEvent) error {
		at, err := time.Parse(time.RFC3339Nano, event.EventAt)
		if err != nil {
			return err
		}
		if (!filter.From.IsZero() && at.Before(filter.From)) || (!filter.To.IsZero() && !at.Before(filter.To)) {
			return nil
		}
		return visit(event, at)
	})
}

func pricingRulesSupported(ctx context.Context, tx *sql.Tx) (bool, error) {
	var schema int
	err := tx.QueryRowContext(ctx, "SELECT version FROM schema_metadata").Scan(&schema)
	return schema >= store.PricingFactsSchemaVersion, err
}

func loadInvocationRules(ctx context.Context, tx *sql.Tx, cutoff time.Time, supported bool, layers modelsDevLayers) (invocationRules, error) {
	out := invocationRules{cutoff: cutoff, models: map[ruleModel][]*invocationRule{}}
	query := `SELECT c.version,c.content_sha256,NULL,c.source_kind FROM price_catalogs c
WHERE c.source_kind NOT IN ('bundled_models_dev','models_dev') ORDER BY c.version`
	if supported {
		query = `SELECT c.version,c.content_sha256,p.rules_json,c.source_kind FROM price_catalogs c
LEFT JOIN price_rule_sets p ON c.source_kind='official' AND p.catalog_version=c.version
WHERE c.source_kind NOT IN ('bundled_models_dev','models_dev') ORDER BY c.version`
	}
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	digest := sha256.New()
	loadedRules := map[string]bool{}
	for rows.Next() {
		var version, content, kind string
		var raw sql.NullString
		if err = rows.Scan(&version, &content, &raw, &kind); err != nil {
			return out, err
		}
		var set PriceRuleSet
		if raw.Valid && kind == "official" {
			set, err = decodePriceRules([]byte(raw.String), true)
			if err != nil {
				return out, err
			}
			if !loadedRules[set.Digest] {
				out.add(set)
				loadedRules[set.Digest] = true
			}
		}
		// Quoted keys keep the encoding unambiguous for imported version IDs.
		fmt.Fprintf(digest, "%q\t%s\t%s\n", version, content, set.Digest)
	}
	compiled, err := bundledModelsDev()
	if err != nil {
		return out, err
	}
	fmt.Fprintln(digest, compiled.Version)
	fmt.Fprintf(digest, "%q\t%t\n", layers.userVersion, layers.userFirst)
	if set := compiled.PricingRules; set != nil && !loadedRules[set.Digest] {
		out.add(*set)
		fmt.Fprintln(digest, set.Digest)
	}
	out.digest = hex.EncodeToString(digest.Sum(nil))
	return out, rows.Err()
}

type pricingReasons []string

func (r *pricingReasons) add(reason string) {
	if reason != "" && !slices.Contains(*r, reason) {
		*r = append(*r, reason)
	}
}

func validThirdPartyRoute(a eventAttribution) bool {
	return a.spendEligible && a.quality == "exact" && a.provider != "" && a.provider != "unknown" && a.provider != "official"
}

func evidencedQualifications(raw []string, tier string) []string {
	var result []string
	for _, value := range raw {
		switch value {
		case "background_2h_eligible", "background_8h_eligible":
			result = append(result, value)
		}
	}
	if tier == "ultrafast" {
		result = append(result, "actual_ultrafast")
	}
	return result
}
