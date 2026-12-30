// Package usage imports read-only client usage logs and calculates catalog costs.
package usage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kitdine/agent-deck/internal/activity"
	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/perftrace"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/readset"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

//go:embed model-prices.json
var bundledCatalog []byte

const (
	bundledCatalogSourceURL       = "bundled://agentdeck/model-prices.json"
	legacyBundledCatalogSourceURL = "bundled://config/model-prices.json"
	// ParserVersion 16 rechecks overlapping legacy deltas on readable Codex
	// sources. Frozen events at missing paths retain their recorded amounts.
	// ParserVersion 15 restores late turn context on older native executions
	// and initializes the separate pending-context checkpoint.
	// ParserVersion 14 rereads Codex sources whose stored execution tier
	// could come from a later legacy record or turn context, or be missing
	// because the matching turn context was in an earlier capture.
	// ParserVersion 13 rereads Codex sources for three corrections to version
	// 12. A fork's turn is local when it started no earlier than the fork and
	// has its own context, and a declared history ordinal decides the prefix
	// only once the source holds that record and it has no evidence of an
	// earlier local prefix; version 12 withheld the requests of children whose
	// meta was rewritten after their own work. A dual-write
	// pair no longer needs equal cumulative endpoints, which version 12 counted
	// in both forms when the two counters started apart. A compaction's old
	// form is searched from the response to the next other request. A native
	// response in the active turn keeps the pricing settings at its record.
	// ParserVersion 12 repairs Codex opening coverage and persists pairing tails.
	// ParserVersion 11 rebuilds Codex sources with canonical rollout attribution.
	// ParserVersion 10 records Codex service tier and Guardian facts on new or changed sources.
	// ParserVersion 9 records the pricing facts of each request. Sources of both
	// clients are read once so that requests stored by an earlier version gain
	// the facts their transcript still proves. Nothing else differs from version
	// 8, or from version 7 for Claude, so their stored rows are kept as they are.
	//
	// ParserVersion 8 restores current Codex user envelopes and pending cursor
	// context.
	//
	// ParserVersion 7 captures each transcript's opening record as the
	// session's process start. It is only readable from offset zero, so version 6
	// sources must be re-read: an incremental scan skips a file whose size and
	// mtime are unchanged, which is every existing source, and the attribution
	// would keep falling back to the anchor walk for the whole store.
	//
	// ParserVersion 6 adds the activity-classification reduction and the
	// read-shaped shell flag used by workflow rework metrics. Version 5 sources
	// must be re-read after schema v21 replaces the reserved signal table, or an
	// upgraded store would expose empty signals until every source changed.
	ParserVersion                = 16
	usageParserVersion           = ParserVersion
	codexRolloutOwnershipVersion = 11
	// sessionStartLayout is RFC3339 with the fraction always written to nine
	// digits. time.RFC3339Nano drops trailing zeros, which makes its lexical
	// order disagree with time order inside a second — "…00Z" sorts after
	// "…00.5Z" because '.' precedes 'Z'. This value is compared as text by
	// SQL MIN when a session is rebuilt from several transcripts, so a padded
	// fraction is what keeps that aggregate a real minimum. It parses back with
	// time.RFC3339Nano unchanged.
	sessionStartLayout = "2006-01-02T15:04:05.000000000Z07:00"
)

var tokenNames = []string{"input_tokens", "cached_input_tokens", "output_tokens", "cache_read_tokens", "cache_creation_tokens", "cache_write_5m_tokens", "cache_write_1h_tokens", "cache_write_tokens"}

var errUsageSourceChanged = errors.New("usage source changed during inventory scan")

const ParserVersionRereadReason = "re-reading after parser update"

type Event struct {
	Key, Client, SessionID, EventID, EventAt, Model, SourcePath string
	ProviderID                                                  string `json:"provider_id,omitempty"`
	SourceOffset                                                int64
	TurnIndex                                                   int
	Tokens                                                      map[string]int64
	Facts                                                       *RequestFacts `json:"request_facts,omitempty"`
	// RequestID is the request a Claude record names. Only its digest is stored.
	RequestID string `json:"-"`
}
type Result struct {
	Tokens               map[string]int64 `json:"tokens"`
	CatalogBaseCost      *string          `json:"catalog_base_cost"`
	ProviderCost         *string          `json:"provider_cost"`
	KnownCatalogBaseCost string           `json:"known_catalog_base_cost"`
	KnownProviderCost    string           `json:"known_provider_cost"`
	Unpriced             []string         `json:"unpriced_components"`
	Warnings             []string         `json:"warnings,omitempty"`
}
type Summary struct {
	OpenCodeHistory             *OpenCodeHistoryCoverage `json:"opencode_history,omitempty"`
	Pricing                     *PricingReport           `json:"pricing,omitempty"`
	MappedModels                []MappedModel            `json:"mapped_models"`
	UnpricedModels              []StatsUnpricedModel     `json:"unpriced_models"`
	Tokens                      map[string]int64         `json:"tokens"`
	Counts                      map[string]int64         `json:"counts"`
	AttributionReasons          map[string]int64         `json:"attribution_reasons"`
	CatalogBaseCost             *string                  `json:"catalog_base_cost"`
	ProviderCost                *string                  `json:"provider_cost"`
	KnownCatalogBaseCost        *string                  `json:"known_catalog_base_cost"`
	KnownProviderCost           *string                  `json:"known_provider_cost"`
	UnattributedCatalogBaseCost *string                  `json:"unattributed_catalog_base_cost"`
	Models                      []ModelCoverage          `json:"model_coverage"`
	Unpriced                    []string                 `json:"unpriced_components"`
	Warnings                    []string                 `json:"warnings"`
}

type ModelCoverage struct {
	Client         string `json:"client"`
	Model          string `json:"model"`
	ProviderID     string `json:"provider_id,omitempty"`
	Events         int64  `json:"events"`
	PricedEvents   int64  `json:"priced_events"`
	UnpricedEvents int64  `json:"unpriced_events"`
}

type SessionSummary struct {
	SessionTree          *SessionTreeProjection   `json:"-"`
	OpenCodeHistory      *OpenCodeHistoryCoverage `json:"opencode_history,omitempty"`
	QuotaValuation       *quota.ValuationResult   `json:"quota_valuation,omitempty"`
	Pricing              *PricingReport           `json:"pricing,omitempty"`
	Client               string                   `json:"client"`
	SessionID            string                   `json:"session_id"`
	FirstAt              string                   `json:"first_at"`
	LastAt               string                   `json:"last_at"`
	Tokens               map[string]int64         `json:"tokens"`
	CatalogBaseCost      *string                  `json:"catalog_base_cost"`
	ProviderCost         *string                  `json:"provider_cost"`
	KnownCatalogBaseCost *string                  `json:"known_catalog_base_cost"`
	KnownProviderCost    *string                  `json:"known_provider_cost"`
	Unpriced             []string                 `json:"unpriced_components"`
	Warnings             []string                 `json:"warnings"`
}

type StatsOptions struct {
	From     time.Time
	To       time.Time
	GroupBy  string
	Metric   string
	Client   string
	Model    string
	Provider string
	Timezone string
	Location *time.Location
	Activity bool
	Sessions *SessionFilter
}

type StatsRange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type StatsTotals struct {
	Pricing              *PricingReport `json:"pricing,omitempty"`
	Tokens               int64          `json:"tokens"`
	InputTokens          int64          `json:"input_tokens"`
	OutputTokens         int64          `json:"output_tokens"`
	CachedReadTokens     int64          `json:"cached_read_tokens"`
	CacheWriteTokens     int64          `json:"cache_write_tokens"`
	Sessions             int64          `json:"sessions"`
	Events               int64          `json:"events"`
	CatalogBaseCost      *string        `json:"catalog_base_cost"`
	ProviderCost         *string        `json:"provider_cost"`
	KnownCatalogBaseCost string         `json:"known_catalog_base_cost"`
	KnownProviderCost    string         `json:"known_provider_cost"`
	AverageTokens        string         `json:"average_tokens_per_session"`
	AverageCost          *string        `json:"average_cost_per_session"`
	KnownAverageCost     string         `json:"known_average_cost_per_session"`
}

type StatsBucket struct {
	Pricing           *PricingReport `json:"pricing,omitempty"`
	Start             string         `json:"start"`
	End               string         `json:"end"`
	Tokens            int64          `json:"tokens"`
	InputTokens       int64          `json:"input_tokens"`
	OutputTokens      int64          `json:"output_tokens"`
	CachedReadTokens  int64          `json:"cached_read_tokens"`
	CacheWriteTokens  int64          `json:"cache_write_tokens"`
	Sessions          int64          `json:"sessions"`
	Events            int64          `json:"events"`
	ProviderCost      *string        `json:"provider_cost"`
	KnownProviderCost string         `json:"known_provider_cost"`
	MetricValue       *string        `json:"metric_value"`
	KnownMetricValue  string         `json:"known_metric_value"`
	Coverage          string         `json:"coverage"`
}

type StatsDimension struct {
	APIShare           *string             `json:"api_share"`
	Pricing            *PricingReport      `json:"pricing,omitempty"`
	Name               string              `json:"name"`
	Client             string              `json:"client,omitempty"`
	ProviderID         string              `json:"provider_id,omitempty"`
	Tokens             int64               `json:"tokens"`
	InputTokens        int64               `json:"input_tokens"`
	OutputTokens       int64               `json:"output_tokens"`
	CachedReadTokens   int64               `json:"cached_read_tokens"`
	CacheWriteTokens   int64               `json:"cache_write_tokens"`
	LogicalInputTokens int64               `json:"logical_input_tokens"`
	CacheHitRate       *string             `json:"cache_hit_rate"`
	Sessions           int64               `json:"sessions"`
	Events             int64               `json:"events"`
	ProviderCost       *string             `json:"provider_cost"`
	KnownProviderCost  string              `json:"known_provider_cost"`
	MetricValue        *string             `json:"metric_value"`
	KnownMetricValue   string              `json:"known_metric_value"`
	Share              *string             `json:"share"`
	KnownShare         string              `json:"known_share"`
	Coverage           string              `json:"coverage"`
	Activity           *StatsModelActivity `json:"activity,omitempty"`
	// WrapperEvents counts events whose selection was routed through the
	// provider's wrapper. It is reported metadata on the provider dimension
	// and never a grouping key: a wrapper carries no billing relationship, so
	// wrapped and direct events stay in one row under the provider's name.
	// Omitted when zero, which is every dimension other than providers and
	// every provider that was never selected through a wrapper.
	WrapperEvents int64 `json:"wrapper_events,omitempty"`
}

type StatsToolCount struct {
	Name  string `json:"name"`
	Calls int64  `json:"calls"`
}

type StatsModelActivity struct {
	ActiveSessions  int64            `json:"active_sessions"`
	ActiveDays      int64            `json:"active_days"`
	FirstAt         string           `json:"first_at,omitempty"`
	LastAt          string           `json:"last_at,omitempty"`
	ToolCalls       int64            `json:"tool_calls"`
	CompletedCalls  int64            `json:"completed_calls"`
	FailedCalls     int64            `json:"failed_calls"`
	TotalDurationMS int64            `json:"total_duration_ms"`
	AverageDuration *int64           `json:"average_duration_ms"`
	Tools           []StatsToolCount `json:"tools"`
}

type StatsCacheSession struct {
	Pricing            *PricingReport `json:"pricing,omitempty"`
	Client             string         `json:"client"`
	SessionID          string         `json:"session_id"`
	Models             []string       `json:"models"`
	InputTokens        int64          `json:"input_tokens"`
	OutputTokens       int64          `json:"output_tokens"`
	CachedReadTokens   int64          `json:"cached_read_tokens"`
	CacheWriteTokens   int64          `json:"cache_write_tokens"`
	LogicalInputTokens int64          `json:"logical_input_tokens"`
	CacheHitRate       *string        `json:"cache_hit_rate"`
	Events             int64          `json:"events"`
	FirstAt            string         `json:"first_at"`
	LastAt             string         `json:"last_at"`
	DetailCommand      string         `json:"detail_command"`
}

type StatsActivity struct {
	Pricing          *PricingReport `json:"pricing,omitempty"`
	Weekday          int            `json:"weekday"`
	Hour             int            `json:"hour"`
	Tokens           int64          `json:"tokens"`
	Sessions         int64          `json:"sessions"`
	Events           int64          `json:"events"`
	KnownCost        string         `json:"known_provider_cost"`
	MetricValue      *string        `json:"metric_value"`
	KnownMetricValue string         `json:"known_metric_value"`
}

type StatsPeak struct {
	Start      string  `json:"start"`
	End        string  `json:"end"`
	Value      *string `json:"value"`
	KnownValue string  `json:"known_value"`
	Coverage   string  `json:"coverage"`
}

type StatsCoverage struct {
	PricedEvents   int64  `json:"priced_events"`
	UnpricedEvents int64  `json:"unpriced_events"`
	TotalEvents    int64  `json:"total_events"`
	Percent        string `json:"percent"`
}

type StatsReport struct {
	OpenCodeHistory   *OpenCodeHistoryCoverage `json:"opencode_history,omitempty"`
	APIPeak           *StatsPeak               `json:"api_peak"`
	Range             StatsRange               `json:"range"`
	Timezone          string                   `json:"timezone"`
	GroupBy           string                   `json:"group_by"`
	Metric            string                   `json:"metric"`
	Warnings          []string                 `json:"warnings"`
	Totals            StatsTotals              `json:"totals"`
	Buckets           []StatsBucket            `json:"buckets"`
	Models            []StatsDimension         `json:"models"`
	Clients           []StatsDimension         `json:"clients"`
	Providers         []StatsDimension         `json:"providers"`
	CacheSessions     []StatsCacheSession      `json:"cache_sessions"`
	Activity          []StatsActivity          `json:"activity"`
	Peak              StatsPeak                `json:"peak"`
	Coverage          StatsCoverage            `json:"coverage"`
	MappedModels      []MappedModel            `json:"mapped_models"`
	UnpricedModels    []StatsUnpricedModel     `json:"unpriced_models"`
	Signals           *SignalReport            `json:"-"`
	ShowModelActivity bool                     `json:"-"`
}

type StatsUnpricedModel struct {
	Client                string   `json:"client"`
	Model                 string   `json:"model"`
	ProviderID            string   `json:"provider_id,omitempty"`
	Components            []string `json:"missing_components"`
	UnmappedUnpricedCalls int64    `json:"unmapped_unpriced_calls"`
	UnmappedReasons       []string `json:"unmapped_reasons"`
}
type SourceFile interface {
	io.Reader
	io.ReaderAt
	io.Seeker
	io.Closer
}

type InventoryEntry struct {
	trace      readset.Reason
	Path       string `json:"path"`
	Client     string `json:"client"`
	Identity   string `json:"identity"`
	Size       int64  `json:"size"`
	ModifiedAt int64  `json:"modified_at"`
	ChangedAt  int64  `json:"changed_at"`
	Stable     bool   `json:"stable"`
	// format is the format discovery chose, or "" for the client's default.
	format              string
	readError           error
	native              *ingest.AntigravitySource
	needsSourceIdentity bool
	// claude is the discovery this entry belongs to. claudeDue asks for a full
	// read, because a held message of the source can be decided now.
	// claudeSettled reports that the discovery checked an earlier read failure.
	claude         *claudeRound
	claudeDue      bool
	claudeSettled  bool
	claudeBackfill bool
	claudeHistory  *claudeHistory
	forceReplay    bool
	commandRebuild bool // an explicit Rebuild, distinct from targeted replays
	replaySession  string
	plannedReplay  *ingest.UsageReplayCapture
	// replayGroup is every session request that one read of the source
	// answers. replayClosure is the complete dependency set of a session that
	// another source of the plan holds together with other sessions.
	replayGroup   []UsageReplayMember
	replayClosure map[string][]sourceid.Key
}

type Inventory struct {
	Fingerprint         string           `json:"fingerprint"`
	Entries             []InventoryEntry `json:"entries"`
	Added               []string         `json:"added"`
	Appended            []string         `json:"appended"`
	Mutated             []string         `json:"mutated"`
	Removed             []string         `json:"removed"`
	ParserVersionReread bool             `json:"-"`
	PendingMissing      bool             `json:"-"`
	// hidden lists the stored sources that could not be seen and are not proven
	// gone.
	hidden []string
	// Only slices of a captured plan carry the round's recovery decisions.
	plannedBatch bool
	history      *claudeHistory
}

// ScanProgress is the source-file progress for one scan or rebuild operation.
// Processed counts entries whose scan decision has completed, including entries
// that were checked and found unchanged; Skipped is the subset of Processed
// that was unchanged and not re-scanned, so committed work is Processed-Skipped.
type ScanProgress struct {
	Processed int
	Skipped   int
	Total     int
	Reason    string
}

// ScanProgressReporter receives lifecycle and source-file progress for a scan
// or rebuild. Implementations must return promptly because they run in the
// scanner's synchronous path.
type ScanProgressReporter interface {
	Start()
	Update(ScanProgress)
	Stop()
}

type Service struct {
	ProcessAlive func(int) bool
	Store        *store.Store
	Home         string
	Now          func() time.Time
	// ClientProcesses is injectable so overlap handling has deterministic tests.
	ClientProcesses         func(string) ([]int, error)
	beforeSessionRouteWrite func()
	beforeTreeVerify        func(attempt int) // tests interleave writes before a tree read is verified
	afterTreeVerify         func(attempt int) // tests interleave writes after it is verified, before the rest of the read
	afterSourceReduced      func(path string) // tests observe a source reduced and waiting for publication
	eventsRangeReads        atomic.Int64      // stored-event range reads, for projection tests
	Stat                    func(string) (os.FileInfo, error)
	Open                    func(string) (SourceFile, error)
	MachineIdentity         func(context.Context) (string, error)
	Progress                ScanProgressReporter
	PreparedSources         []ingest.Source
	Coordinator             *ingest.Coordinator
	// The owner of scan.lock must supply the same ProofRound and, for
	// dual rounds, the exact AntigravityProofAccess.UsageFailures pointer
	// in Failures for every batch, retry and rebuild. The round keeps its
	// cache private; a separately loaded snapshot cannot protect a loan.
	// A standalone service never discovers or opens the session store.
	ProofRound          *store.AntigravityProofRound
	CoverageInventoryID string
	CoverageBatch       bool
	// ReduceWorkers overrides ingest.ReduceWorkers when positive.
	ReduceWorkers int
	// RebuildDatabases reads the databases of a rebuild again, after its files,
	// which it is given. Its failures leave the rebuild partial like theirs.
	RebuildDatabases func(context.Context, []ingest.Source) (map[string]int, error)
	// WatchParts are the other parts of the watch checkpoint, each from before
	// its sources were listed. They settle together with the inventory.
	WatchParts           map[string]string
	machineIdentityOnce  sync.Once
	machineIdentityValue string
	Failures             *ingest.FailureCache
	// Metrics counts the reads this service opens itself and its coverage
	// batches. Coordinator counts the streams it shares, so both may use the
	// same value.
	Metrics *ingest.Metrics
	// Admission is asked before every write of a source's facts, and before an
	// unchanged source is covered again. Nil admits every source.
	Admission AdmissionFunc
	held      []string
	// unbound are the sources of the last scan that ErrReplayUnbound names.
	unbound []InventoryEntry
}
type catalog struct {
	SchemaVersion int                   `json:"schema_version"`
	Version       string                `json:"catalog_version"`
	Currency      string                `json:"currency"`
	Models        map[string]modelPrice `json:"models"`
	PricingRules  *PriceRuleSet         `json:"-"`
	Skipped       int                   `json:"-"`
	Fallback      map[string]modelPrice `json:"fallback_models,omitempty"`
}
type modelPrice struct {
	SourceURL     string            `json:"source_url,omitempty"`
	Provider      string            `json:"provider"`
	Aliases       []string          `json:"aliases"`
	EffectiveFrom string            `json:"effective_from"`
	Prices        map[string]string `json:"prices_per_million"`
}

// OfficialOverride is a vendor-published component correction.  Its provenance
// and effective time are mandatory so it cannot masquerade as invoice data.
type OfficialOverride struct {
	Model         string            `json:"model"`
	Provider      string            `json:"provider"`
	SourceURL     string            `json:"source_url"`
	EffectiveFrom time.Time         `json:"effective_from"`
	Prices        map[string]string `json:"prices"`
}

type PriceCatalog struct {
	TariffDigest  string `json:"tariff_sha256,omitempty"`
	TariffRules   int    `json:"tariff_rules,omitempty"`
	Version       string `json:"version"`
	SourceKind    string `json:"source_kind"`
	SourceURL     string `json:"source_url"`
	CommitSHA     string `json:"commit_sha"`
	ContentSHA256 string `json:"content_sha256"`
	ImportedAt    string `json:"imported_at"`
	EffectiveFrom string `json:"effective_from"`
	Currency      string `json:"currency"`
	SchemaVersion int    `json:"schema_version"`
	Models        int64  `json:"models"`
	Components    int64  `json:"components"`
}

type PriceProvenance struct {
	CatalogVersion string `json:"catalog_version"`
	SourceKind     string `json:"source_kind"`
	SourceURL      string `json:"source_url"`
	CommitSHA      string `json:"commit_sha"`
	ContentSHA256  string `json:"content_sha256"`
	EffectiveFrom  string `json:"effective_from"`
}

type EffectivePrice struct {
	UserAliases map[string]string          `json:"user_aliases,omitempty"`
	Tariffs     []PriceTariff              `json:"tariffs,omitempty"`
	Provider    string                     `json:"provider"`
	Model       string                     `json:"model"`
	Unit        string                     `json:"unit"`
	Prices      map[string]string          `json:"prices"`
	Provenance  map[string]PriceProvenance `json:"provenance"`
}

type priceLayerOrder struct {
	active           bool
	sourceKind       string
	catalogEffective time.Time
	importedAt       time.Time
	version          string
}

func priceLayerBefore(left, right priceLayerOrder) bool {
	if left.active != right.active {
		return left.active
	}
	leftModels, rightModels := isModelsDev(left.sourceKind), isModelsDev(right.sourceKind)
	if leftModels != rightModels {
		return leftModels
	}
	if leftModels && left.catalogEffective.Equal(right.catalogEffective) && left.sourceKind != right.sourceKind {
		return left.sourceKind == modelsDevKind
	}
	leftOfficial, rightOfficial := left.sourceKind == "official", right.sourceKind == "official"
	if leftOfficial != rightOfficial {
		return leftOfficial
	}
	leftLiteLLM, rightLiteLLM := left.sourceKind == "litellm", right.sourceKind == "litellm"
	if leftLiteLLM != rightLiteLLM {
		return rightLiteLLM
	}
	if !left.catalogEffective.Equal(right.catalogEffective) {
		return left.catalogEffective.After(right.catalogEffective)
	}
	if !left.importedAt.Equal(right.importedAt) {
		return left.importedAt.After(right.importedAt)
	}
	return left.version > right.version
}

func New(s *store.Store, home string) *Service {
	return &Service{Store: s, Home: home, Now: time.Now, Stat: os.Stat, Open: func(path string) (SourceFile, error) { return os.Open(path) }, MachineIdentity: platform.MachineIdentity}
}
func (s *Service) stat(path string) (os.FileInfo, error) {
	if s.Stat != nil {
		return s.Stat(path)
	}
	return os.Stat(path)
}
func (s *Service) open(path string) (SourceFile, error) {
	if s.Open != nil {
		return s.Open(path)
	}
	return os.Open(path)
}
func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) activityMachineIdentity(ctx context.Context) string {
	s.machineIdentityOnce.Do(func() {
		if s.MachineIdentity == nil {
			return
		}
		if value, err := s.MachineIdentity(ctx); err == nil {
			s.machineIdentityValue = value
		}
	})
	return s.machineIdentityValue
}

func decimal(v string) (*big.Rat, error) {
	r, ok := new(big.Rat).SetString(v)
	if !ok || r.Sign() < 0 {
		return nil, fmt.Errorf("invalid decimal %q", v)
	}
	return r, nil
}
func money(r *big.Rat) string               { return exactPrice(r, 9) }
func multiplier(v string) (*big.Rat, error) { return decimal(v) }

func parseCatalog(data []byte) (catalog, error) {
	var document struct {
		catalog
		PricingRules packagedPriceRules `json:"pricing_rules"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		return document.catalog, err
	}
	c := document.catalog
	if c.SchemaVersion != 1 || c.Version == "" || c.Currency != "USD" || len(c.Models) == 0 {
		return c, errors.New("invalid price catalog")
	}
	for name, p := range c.Models {
		if !ValidModelProvider(p.Provider) || p.EffectiveFrom == "" {
			return c, fmt.Errorf("invalid model price: %s", name)
		}
	}
	c.PricingRules = document.PricingRules.set
	return c, nil
}

type compiledBillingCatalog struct {
	catalog
	origin    bundledCatalogOrigin
	retrieved time.Time
}

var bundledModelsDev = sync.OnceValues(func() (compiledBillingCatalog, error) {
	c, err := parseCatalog(bundledCatalog)
	if err != nil {
		return compiledBillingCatalog{}, err
	}
	origin, retrieved, err := modelsDevBundleOrigin(bundledCatalog)
	return compiledBillingCatalog{catalog: c, origin: origin, retrieved: retrieved}, err
})

// CompiledPricingVersion identifies the embedded catalog and its pricing rules,
// followed by the digest of the model identity table in effect (built in, or
// a fixture table a test installed). Derived and published caches compare this
// string, so a change to either one invalidates them.
func CompiledPricingVersion() (string, error) {
	compiled, err := bundledModelsDev()
	if err != nil {
		return compiled.Version, err
	}
	identityDigest, err := ModelIdentitiesDigest()
	if err != nil {
		return "", err
	}
	return compiled.Version + ";identities=" + identityDigest, nil
}

// ImportBundledCatalog installs the fixed models.dev snapshot compiled into the binary.
func (s *Service) ImportBundledCatalog(ctx context.Context) error {
	compiled, err := bundledModelsDev()
	if err != nil {
		return err
	}
	_, err = s.importParsedCatalog(ctx, compiled.catalog, bundledModelsDevKind, compiled.origin.URL, "", compiled.retrieved, compiled.origin.ContentSHA256)
	return err
}

// ImportOfficialOverrides creates an immutable, provenance-bearing catalog
// layer. Component maps are overlaid on the applicable local catalog at read
// time; omitted components therefore retain their prior catalog values.
func (s *Service) ImportOfficialOverrides(ctx context.Context, overrides []OfficialOverride) error {
	if len(overrides) == 0 {
		return errors.New("official price overrides are empty")
	}
	c := catalog{SchemaVersion: 1, Currency: "USD", Models: map[string]modelPrice{}}
	var source string
	for _, o := range overrides {
		if o.Model == "" || o.SourceURL == "" || o.EffectiveFrom.IsZero() || !ValidModelProvider(o.Provider) || len(o.Prices) == 0 {
			return errors.New("official override requires model, direct provider, source URL, effective time, and prices")
		}
		if source == "" {
			source = o.SourceURL
		}
		if source != o.SourceURL {
			return errors.New("official overrides must share one provenance URL")
		}
		for component, v := range o.Prices {
			if !validOverrideComponent(component) {
				return fmt.Errorf("official override for %q has unknown price component %q", o.Model, component)
			}
			if _, err := decimal(v); err != nil {
				return err
			}
		}
		c.Models[o.Model] = modelPrice{Provider: o.Provider, EffectiveFrom: o.EffectiveFrom.UTC().Format(time.RFC3339Nano), Prices: o.Prices}
	}
	encoded, err := json.Marshal(c)
	if err != nil {
		return err
	}
	c.Version = "official-" + hash(encoded)[:16]
	encoded, err = json.Marshal(c)
	if err != nil {
		return err
	}
	return s.importCatalog(ctx, encoded, "official", source, "", earliestOverride(overrides), hash(encoded))
}
func earliestOverride(items []OfficialOverride) time.Time {
	at := items[0].EffectiveFrom.UTC()
	for _, x := range items[1:] {
		if x.EffectiveFrom.Before(at) {
			at = x.EffectiveFrom.UTC()
		}
	}
	return at
}

func (s *Service) Scan(ctx context.Context) (map[string]int, error) {
	if s.Progress != nil {
		s.Progress.Start()
		defer s.Progress.Stop()
	}
	inventory, err := s.Inventory(ctx)
	if err != nil {
		return nil, err
	}
	return s.scanInventory(ctx, inventory, s.Progress)
}

func (s *Service) ScanInventory(ctx context.Context, inventory Inventory) (map[string]int, error) {
	return s.scanInventory(ctx, inventory, s.Progress)
}

func (s *Service) acceptsFailureCache(failures *ingest.FailureCache) bool {
	return failures != nil && failures == s.Failures || s.ProofRound.Store(ingest.AntigravityProofSession) == nil
}

func (s *Service) failureCache(ctx context.Context) (*ingest.FailureCache, error) {
	if s.Failures != nil {
		return s.Failures, nil
	}
	if !s.acceptsFailureCache(nil) {
		return nil, store.ErrAntigravityProofUnavailable
	}
	return s.Store.LoadSourceFailures(ctx, ingest.ConsumerUsage)
}

func (s *Service) scanInventory(ctx context.Context, inventory Inventory, progress ScanProgressReporter) (map[string]int, error) {
	if inventory.plannedBatch && !s.CoverageBatch {
		return nil, errors.New("usage batch requires batched coverage")
	}
	failures, err := s.failureCache(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.ImportBundledCatalog(ctx); err != nil {
		return nil, err
	}
	if !s.CoverageBatch {
		s.held = nil
	}
	s.unbound = nil
	if !inventory.plannedBatch {
		if err := s.RegisterClaudeHistory(ctx, inventory); err != nil {
			return nil, err
		}
	}
	out := newScanResult(len(inventory.Entries))
	reason := ""
	if inventory.ParserVersionReread {
		reason = ParserVersionRereadReason
	}
	if progress != nil {
		progress.Update(ScanProgress{Total: len(inventory.Entries), Reason: reason})
	}
	retain := s.plannedRemovalWriter(failures)
	var removalIssues error
	removed := make([]string, 0, len(inventory.Removed))
	for _, path := range inventory.Removed {
		if err := retain(ctx, path); err != nil {
			if !ingest.IsSourceReadError(err) {
				return nil, err
			}
			removalIssues = errors.Join(removalIssues, err)
			continue
		}
		removed = append(removed, path)
	}
	inventory.Removed = removed
	var recovering bool
	var recoveryCandidates map[string]bool
	if !inventory.plannedBatch {
		recovering, recoveryCandidates, err = s.orphanRecoveryCandidates(ctx, inventory.Entries, inventory.Removed, inventory.PendingMissing)
		if err != nil {
			return nil, err
		}
	}
	changed := make(map[string]bool, len(inventory.Added)+len(inventory.Appended)+len(inventory.Mutated))
	for _, paths := range [][]string{inventory.Added, inventory.Appended, inventory.Mutated} {
		for _, path := range paths {
			changed[path] = true
		}
	}
	forceRebuild := func(entry InventoryEntry) bool {
		return entry.forceReplay || recoveryCandidates[entry.Path] || failures.NeedsReplay(entry.Path)
	}
	// Partition once. A failed coverage observation belongs to this
	// inventory's issues, and must not be read again as fresh work.
	var unchanged, companions []InventoryEntry
	work := make([]InventoryEntry, 0, min(len(changed), len(inventory.Entries)))
	for _, entry := range inventory.Entries {
		knownFailure := failures.KnownFor(entry.source(), ingest.DomainUsage) != nil
		if entry.isClaudeCompanion() {
			entry.forceReplay = forceRebuild(entry)
			if knownFailure {
				changed[entry.Path] = true
			}
			companions = append(companions, entry)
			continue
		}
		if !forceRebuild(entry) && !changed[entry.Path] && !knownFailure {
			unchanged = append(unchanged, entry)
		} else {
			work = append(work, entry)
		}
	}
	coverageIssues := s.commitUnchangedSourcesCoverage(ctx, unchanged, failures)
	if coverageIssues != nil && !ingest.IsSourceReadError(coverageIssues) {
		return nil, coverageIssues
	}
	var failedCoverage map[string]bool
	if coverageIssues != nil {
		failedCoverage = make(map[string]bool)
		for _, failure := range ingest.SourceFailures(coverageIssues) {
			failedCoverage[failure.Path] = true
		}
	}
	skipped := 0
	for _, entry := range unchanged {
		if failedCoverage[entry.Path] {
			if s.Coordinator != nil {
				s.Coordinator.Discard(entry.Path, ingest.ConsumerUsage)
			}
			continue
		}
		if s.Coordinator != nil && s.CoverageBatch && entry.claude != nil {
			// An earlier batch may have asked for a replay that this batch's plan
			// has and the round's inventory has not. The next round makes it.
			s.Coordinator.Discard(entry.Path, ingest.ConsumerUsage)
		} else if s.Coordinator != nil {
			s.Coordinator.Skip(entry.Path, ingest.ConsumerUsage)
		}
		skipped++
		if progress != nil {
			progress.Update(ScanProgress{Processed: skipped, Skipped: skipped, Total: len(inventory.Entries), Reason: reason})
		}
	}
	processed := skipped
	applied := func(stats map[string]int) {
		processed++
		if progress != nil {
			progress.Update(ScanProgress{Processed: processed, Skipped: skipped, Total: len(inventory.Entries), Reason: reason})
		}
		mergeScanResult(out, stats)
	}
	scanErr := s.scanSources(ctx, work, failures, forceRebuild, applied)
	inventory.history.rememberFailures(errors.Join(coverageIssues, scanErr))
	if len(companions) > 0 && (scanErr == nil || ingest.IsSourceReadError(scanErr)) {
		// This call starts only after the ordinary writer flushed its last
		// transaction. An unchanged companion can have become decidable.
		work, reused, err := s.claudeCompanionWork(ctx, companions, changed)
		if err != nil {
			return out, err
		}
		coverage := s.commitUnchangedSourcesCoverage(ctx, reused, failures)
		if coverage != nil && !ingest.IsSourceReadError(coverage) {
			return out, coverage
		}
		coverageIssues = errors.Join(coverageIssues, coverage)
		skipped += len(reused)
		processed += len(reused)
		if len(reused) > 0 && progress != nil {
			progress.Update(ScanProgress{Processed: processed, Skipped: skipped, Total: len(inventory.Entries), Reason: reason})
		}
		decided := s.scanSources(ctx, work, failures, forceRebuild, applied)
		if decided != nil && !ingest.IsSourceReadError(decided) {
			return out, decided
		}
		scanErr = errors.Join(scanErr, decided)
	}
	if scanErr != nil && !ingest.IsSourceReadError(scanErr) {
		return out, scanErr
	}
	scanErr = errors.Join(coverageIssues, scanErr)
	if err := s.revokeHeldProofs(ctx, scanErr); err != nil {
		return out, err
	}
	if removalIssues != nil {
		scanErr = errors.Join(scanErr, removalIssues)
	}
	// Their facts are committed. Another read of the same plan would end no
	// more requests, so the caller must bind them first.
	for _, entry := range s.unbound {
		scanErr = errors.Join(scanErr, ingest.SourceFailure(entry.source(), ErrReplayUnbound))
	}
	if s.Failures == nil {
		if err := s.Store.SaveSourceFailures(ctx, ingest.ConsumerUsage, failures, inventory.sources()); err != nil {
			return out, err
		}
	}
	if recovering && !s.CoverageBatch {
		if err := s.finishMissingSources(ctx, inventory); err != nil {
			return nil, err
		}
	}
	if !s.CoverageBatch && len(s.held) == 0 && !ingest.NeedsRetry(scanErr) {
		if err := s.settleHistoryFingerprint(ctx, inventory); err != nil {
			return nil, err
		}
	}
	return out, scanErr
}

// FinalizeInventory runs global reconciliation only after every accepted batch.
// scanErr holds the source failures of those batches.
func (s *Service) FinalizeInventory(ctx context.Context, inventory Inventory, scanErr error) error {
	if inventory.PendingMissing || len(inventory.Removed) != 0 {
		if err := s.finishMissingSources(ctx, inventory); err != nil {
			return err
		}
	}
	held := s.held
	s.held = nil
	if len(held) > 0 || ingest.NeedsRetry(scanErr) {
		return nil
	}
	return s.settleHistoryFingerprint(ctx, inventory)
}

func (s *Service) Rebuild(ctx context.Context) (map[string]int, []string, error) {
	if s.Progress != nil {
		s.Progress.Start()
		defer s.Progress.Stop()
	}
	if err := s.ImportBundledCatalog(ctx); err != nil {
		return nil, nil, err
	}
	inventory, err := s.Inventory(ctx)
	if err != nil {
		return nil, nil, err
	}
	failures, err := s.failureCache(ctx)
	if err != nil {
		return nil, nil, err
	}
	s.held, s.unbound = nil, nil
	if err := s.RegisterClaudeHistory(ctx, inventory); err != nil {
		return nil, nil, err
	}
	out := newScanResult(len(inventory.Entries))
	if s.Progress != nil {
		s.Progress.Update(ScanProgress{Total: len(inventory.Entries)})
	}
	warningSet := map[string]bool{}
	retain := s.plannedRemovalWriter(failures)
	for _, path := range inventory.Removed {
		if err = retain(ctx, path); err != nil {
			warningSet["usage_source_rebuild_failed"] = true
		}
	}
	// Rebuild higher-priority paths first. Event ownership uses the same path
	// ordering, so a failed owner remains authoritative and a lower-priority
	// duplicate cannot take its row in a separately committed transaction.
	processed := 0
	ordinaryFailed := false
	for _, entry := range claudeRebuildOrder(inventory.Entries) {
		if err := ctx.Err(); err != nil {
			return out, nil, err
		}
		if entry.isClaudeCompanion() {
			ready, err := entry.claudeHistory.ready(ctx, s.Store.DB, entry.Path)
			if err != nil {
				return out, nil, err
			}
			if !ready || ordinaryFailed {
				if err := s.markHeldClaudeCompanions(ctx, []InventoryEntry{entry}); err != nil {
					return out, nil, err
				}
				warningSet["usage_source_rebuild_failed"] = true
				continue
			}
		}
		entry.commandRebuild = true
		var stats map[string]int
		rebuildErr := failures.KnownFormatFailure(entry.source(), ingest.DomainUsage)
		if rebuildErr == nil {
			stats, rebuildErr = s.scanFileWithFailures(ctx, entry, true, failures)
		} else {
			s.ProofRound.RememberFailure(failures, entry.source(), rebuildErr, s.Home, true)
		}
		if rebuildErr != nil {
			ordinaryFailed = ordinaryFailed || entry.Client == string(sourceid.Claude) && !entry.isClaudeCompanion()
			if err := s.revokeHeldProofs(ctx, rebuildErr); err != nil {
				return out, nil, err
			}
			warning := "usage_source_rebuild_failed"
			if errors.Is(rebuildErr, errUsageSourceChanged) || errors.Is(rebuildErr, ingest.ErrSourceChanged) {
				warning = "usage_source_unstable"
			}
			warningSet[warning] = true
			for _, issue := range ingest.SourceIssues(rebuildErr, s.Home) {
				if issue.Reason == ingest.ReasonSourceFormatUnrecognized {
					warningSet[issue.Category+" "+issue.String()] = true
				}
			}
			continue
		}
		// A held source is still due for the replay its failure asked for.
		if !slices.Contains(s.held, entry.Path) {
			failures.Clear(entry.Path)
		}
		processed++
		if s.Progress != nil {
			s.Progress.Update(ScanProgress{Processed: processed, Total: len(inventory.Entries)})
		}
		mergeScanResult(out, stats)
	}
	if s.RebuildDatabases != nil {
		stats, err := s.RebuildDatabases(ctx, inventory.sources())
		mergeScanResult(out, stats)
		if err != nil && !ingest.IsSourceReadError(err) {
			return out, nil, err
		}
		if err != nil {
			warning := "usage_source_rebuild_failed"
			if errors.Is(err, ingest.ErrSourceChanged) {
				warning = "usage_source_unstable"
			}
			warningSet[warning] = true
			for _, issue := range ingest.SourceIssues(err, s.Home) {
				warningSet[issue.Category+" "+issue.String()] = true
			}
		}
	}
	complete := len(warningSet) == 0
	// These sources were read, but requests they hold need another replay. It
	// is the source change that a scan reports for them.
	if len(s.unbound) > 0 {
		warningSet["usage_source_unstable"] = true
	}
	warnings := make([]string, 0, len(warningSet))
	for warning := range warningSet {
		warnings = append(warnings, warning)
	}
	sort.Strings(warnings)
	if err := s.Store.SaveSourceFailures(ctx, ingest.ConsumerUsage, failures, inventory.sources()); err != nil {
		return nil, nil, err
	}
	if complete {
		// A copy that could not be read here can still take over the facts of a
		// missing source, so the next scan visits the copies again.
		if err = s.finishMissingSources(ctx, inventory); err != nil {
			return nil, nil, err
		}
		if len(s.held)+len(s.unbound) == 0 {
			err = s.settleHistoryFingerprint(ctx, inventory)
		}
		if err != nil {
			return nil, nil, err
		}
	}
	return out, warnings, nil
}

func newScanResult(files int) map[string]int {
	return map[string]int{"files": files, "imported": 0, "updated": 0, "removed": 0, "ignored_non_usage": 0, "unsupported_usage": 0, "malformed": 0, "source_resets": 0, "replaced": 0, "unsupported": 0}
}

func mergeScanResult(total, stats map[string]int) {
	for key, value := range stats {
		total[key] += value
	}
}

func (s *Service) InventoryFingerprint() (string, error) {
	entries, err := s.inventoryEntries(context.Background())
	if err != nil {
		return "", err
	}
	return inventoryFingerprint(entries), nil
}

// Sources lists the sources a standalone scan observes.
func (s *Service) Sources(ctx context.Context) ([]ingest.Source, error) {
	sources, err := ingest.Discover(s.Home)
	if err != nil {
		return nil, err
	}
	return ingest.WithHidden(s.Home, sources, s.Store.KnownSources(ctx)), nil
}

func (s *Service) inventoryEntries(ctx context.Context) ([]InventoryEntry, error) {
	if s.PreparedSources != nil {
		entries := make([]InventoryEntry, 0, len(s.PreparedSources))
		for _, source := range s.PreparedSources {
			entries = append(entries, inventoryEntry(source))
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
		return entries, nil
	}
	sources, err := s.Sources(ctx)
	if err != nil {
		return nil, err
	}
	entries := make([]InventoryEntry, 0, len(sources))
	for _, src := range sources {
		if src.ReadError != nil || src.Native != nil {
			entries = append(entries, inventoryEntry(src))
			continue
		}
		info, err := s.stat(src.PhysicalPath())
		if err != nil {
			// Keep this logical source in the observation even if it changed
			// while discovery was in progress.
			src.ReadError = err
			entries = append(entries, inventoryEntry(src))
			continue
		}
		observed := ingest.ObserveSource(src.Client, src.PhysicalPath(), src.Priority, info)
		observed.Format = src.Format
		entries = append(entries, inventoryEntry(observed))
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, nil
}

func inventoryEntry(src ingest.Source) InventoryEntry {
	return InventoryEntry{Path: src.Path, Client: src.Client, Identity: src.Identity,
		Size: src.Size, ModifiedAt: src.ModifiedAt, ChangedAt: src.ChangedAt, Stable: src.Stable, format: src.Format, readError: src.ReadError, native: src.Native}
}

func (entry InventoryEntry) sourceKey() sourceid.Key {
	kind := sourceid.Transcript
	if entry.Client == ingest.Antigravity {
		kind = sourceid.Conversation
	}
	if format, ok := ingest.DefaultRegistry().Format(entry.format); ok {
		kind = format.Kind
	}
	return sourceid.PathKey(sourceid.Client(entry.Client), kind, entry.Path)
}

// usageRevision is the usage revision of the entry's own format.
func (entry InventoryEntry) usageRevision() ingest.Revision {
	if format, ok := ingest.DefaultRegistry().Format(entry.format); ok {
		return format.Revisions[ingest.DomainUsage]
	}
	return ingest.ClientRevision(entry.Client, ingest.DomainUsage)
}

func (entry InventoryEntry) source() ingest.Source {
	return ingest.Source{Path: entry.Path, Client: entry.Client, Identity: entry.Identity,
		Size: entry.Size, ModifiedAt: entry.ModifiedAt, ChangedAt: entry.ChangedAt, Stable: entry.Stable, Format: entry.format, Native: entry.native, ReadError: entry.readError}
}
func (inventory Inventory) sources() []ingest.Source {
	sources := make([]ingest.Source, 0, len(inventory.Entries))
	for _, entry := range inventory.Entries {
		sources = append(sources, entry.source())
	}
	return sources
}

func inventoryFingerprint(entries []InventoryEntry) string {
	records := make([]string, 0, len(entries))
	for _, entry := range entries {
		records = append(records, strings.Join([]string{entry.Path, entry.Identity, fmt.Sprint(entry.Size), fmt.Sprint(entry.ModifiedAt), fmt.Sprint(entry.ChangedAt)}, "\x00"))
	}
	return hash([]byte(strings.Join(records, "\n")))
}
func (s *Service) scanFile(ctx context.Context, entry InventoryEntry) (map[string]int, error) {
	return s.scanFileMode(ctx, entry, false)
}

func (s *Service) scanFileMode(ctx context.Context, entry InventoryEntry, forceRebuild bool) (map[string]int, error) {
	return s.scanFileWithFailures(ctx, entry, forceRebuild, s.Failures)
}

func (s *Service) scanFileWithFailures(ctx context.Context, entry InventoryEntry, forceRebuild bool, failures *ingest.FailureCache) (stats map[string]int, err error) {
	defer perftrace.Span(perftrace.UsageSource)()
	if !s.acceptsFailureCache(failures) {
		return newSourceStats(), store.ErrAntigravityProofUnavailable
	}
	// Register only after rollback and connection release, unless the
	// writer already settled its own failure.
	var settledFailure bool
	defer func() {
		if !settledFailure && err != nil && (forceRebuild || entry.Client == ingest.Antigravity) {
			s.ProofRound.RememberFailure(failures, entry.source(), err, s.Home, forceRebuild)
		}
	}()
	prepared, err := s.prepareSource(ctx, entry, forceRebuild, s.Coordinator)
	if err != nil {
		return prepared.r, err
	}
	if prepared.touchesAntigravity() {
		writer := usageWriter{s: s, ctx: ctx, failures: failures}
		defer writer.abort()
		settled, writeErr := writer.write(prepared, false)
		settledFailure = settled && writeErr != nil
		err = writeErr
		if err == nil && prepared.captureConflict {
			err = ingest.SourceFailure(entry.source(), errAntigravityEventConflict)
		}
		if err != nil {
			if prepared.proof.change.Action == ingest.AntigravityProofBorrow && errors.Is(err, store.ErrAntigravityProofUnavailable) {
				return newSourceStats(), err
			}
			prepared.r["malformed"] = 0
		} else if !prepared.unchanged && !prepared.held {
			failures.Clear(entry.Path)
		}
		return prepared.r, err
	}
	defer prepared.close()
	if prepared.unchanged {
		return prepared.r, s.commitUnchangedSourceCoverage(ctx, entry)
	}
	unchecked, err := uncheckedClaudeSources(ctx, s.Store.DB, prepared)
	if err != nil {
		return prepared.r, err
	}
	if err := s.checkClaudeRequests(ctx, prepared, unchecked, func(entry InventoryEntry, failure error) {
		s.ProofRound.RememberFailure(failures, entry.source(), failure, s.Home, false)
	}); err != nil {
		return prepared.r, err
	}
	finishWait := perftrace.Span(perftrace.UsagePublicationWait)
	tx, release, err := beginSourcePublication(ctx, s.Store.DB)
	finishWait()
	if err != nil {
		return prepared.r, err
	}
	defer release()
	if entry.Client == "codex" || entry.format == ingest.FormatClaudeModelCalls || entry.claudeBackfill {
		current, err := s.checkpointCurrent(ctx, tx, prepared)
		if err != nil {
			return prepared.r, err
		}
		if !current {
			return prepared.r, ingest.SourceFailure(entry.source(), ingest.ErrSourceChanged)
		}
	}
	// Lock acquisition can wait while the source is rewritten or truncated.
	// Validate after that wait, immediately before publishing the captured data.
	if err = prepared.validate(); err != nil {
		return prepared.r, err
	}
	if held, err := s.holdClaudeCompanion(ctx, tx, entry); err != nil || held {
		if held && err == nil {
			s.held = append(s.held, entry.Path)
		}
		return newSourceStats(), err
	}
	if err = s.publishPrepared(ctx, tx, prepared); err != nil {
		return prepared.r, err
	}
	if len(prepared.codexPeers) > 0 {
		if err := ingest.Validate(entry.source()); err != nil {
			return prepared.r, ingest.SourceFailure(entry.source(), err)
		}
		if err := prepared.codexPeers.validate(); err != nil {
			return prepared.r, err
		}
	}
	if entry.isClaudeCompanion() {
		if err := entry.claudeHistory.validate(entry.Path); err != nil {
			return prepared.r, ingest.SourceFailure(entry.source(), err)
		}
	}
	finishCommit := perftrace.Span(perftrace.UsageCommit)
	err = tx.Commit()
	finishCommit()
	if err == nil && prepared.held {
		s.held = append(s.held, entry.Path)
	}
	if err == nil && prepared.unbound {
		s.unbound = append(s.unbound, entry)
	}
	if err == nil && !prepared.held && !prepared.unbound && prepared.cursor == entry.Size {
		entry.claudeHistory.observe(entry, prepared.claudeSessions, prepared.claudeFromStart)
	}
	return prepared.r, err
}

// preparedSource is one usage source's reduce result: everything parsed from
// its captured range and the checkpoint snapshot the parse started from. It
// holds no transaction; the writer publishes it in inventory order.
type preparedSource struct {
	captureConflict bool
	// admission is an answer the prefix writer already got in the transaction
	// that publishPrepared continues.
	admission      SourceAdmission
	admissionAsked bool
	// held means that Admission let nothing of this source be written, and
	// split that a prefix block of it is already committed.
	held, split bool
	// unbound means that the source was read, but replay requests it holds
	// were not bound to the read and need another dispatch.
	unbound      bool
	entry        InventoryEntry
	forceRebuild bool
	r            map[string]int
	// unchanged sources only commit coverage; nothing was read.
	unchanged, checkpointOnly bool
	checkpoint                usageCheckpoint
	pendingReplay             ingest.UsageReplayCapture
	localExecutionSource      bool
	telemetrySettlement       *store.RolloutSettlement
	publicationAt             time.Time
	coverageInventoryID       string
	legacyExecutionStarts     map[string]int64
	legacyReplayOldKeys       map[[2]string][]string
	// provedPrefix is the end of the stored checkpoint's bytes that this read
	// verified in full. A matching trailing anchor alone proves nothing.
	provedPrefix                int64
	codexLegacyTimes            map[string]string
	unprovedLegacy              map[string]string
	codexSessions               map[string]bool
	undecided                   bool
	recognizedUsagePrefix       bool
	emptyPlainGeneration        bool
	formatID                    string
	found, reset, sourceMutated bool
	fullNativeReplay            bool
	state                       parseState
	priorStarted                string
	events                      []Event
	claudeReplaySnapshots       map[string][]Event
	// claudeCaptured keeps every event of a Claude capture while its blocks are
	// published. claudeFromStart marks a capture from a transcript's start.
	// claudeChecked holds other reads made to check what is already counted, and
	// claudeUnread the stored paths whose transcripts could not be read for it.
	// claudeReplay names those that were read and hold uncounted messages.
	// claudeHeld has the new messages, by event key, that need one of those.
	claudeCaptured  []Event
	claudeFromStart bool
	claudeSessions  map[string]bool
	claudeChecked   []claudeTranscriptRequests
	claudeUnread    []string
	claudeReplay    []sourceid.Key
	claudeHeld      map[string]heldClaudeEvent
	// disputedCalls are the returns of model calls whose request has different
	// ones. callsReparsed marks the first read of an unchanged part of the file
	// under a newer parser, the only one that corrects what a call counted.
	disputedCalls  []Event
	callsReparsed  bool
	codexResponses map[string][]codexResponseCandidate
	// codexReread marks a whole read that reread evidence started.
	codexReread   bool
	codexTailPair *codexTailPair
	codexPeers    codexPeerSources
	tools         []activity.Record
	// facts are the committed requests a backfill read again.
	facts            []Event
	cursor           int64
	anchorHash       string
	file             SourceFile
	validateCaptured func() error
	proof            usageProof
	readBytes        int64
	// thread is the source thread identity this publication stores: carried
	// from the checkpoint on an append, read from the source when the parse
	// started at its beginning, and invalid while it is not yet assessed.
	thread sql.NullString
}

func newSourceStats() map[string]int {
	return map[string]int{"imported": 0, "updated": 0, "ignored_non_usage": 0, "unsupported_usage": 0, "malformed": 0, "source_resets": 0, "replaced": 0, "unsupported": 0}
}

// Discovery can report a different client for a path from an earlier home.
// Protect a native checkpoint even when the current source looks unrelated.
func (p *preparedSource) touchesAntigravity() bool {
	checkpoint := p.checkpoint
	return p.entry.native != nil || ingest.IsAntigravitySourceIdentity(checkpoint.identity) ||
		(checkpoint.found && checkpoint.proofType != "null")
}

func (p *preparedSource) validate() error {
	if p.validateCaptured == nil {
		return nil
	}
	return p.validateCaptured()
}

func (p *preparedSource) close() {
	if p != nil && p.file != nil {
		_ = p.file.Close()
		p.file = nil
	}
}

// rows is the writer's work estimate for transaction sizing.
func (p *preparedSource) rows() int {
	return len(p.facts) + len(p.events) + len(p.codexResponses) + len(p.tools) + len(p.state.signals) + 1
}

// weight estimates the result's resident bytes for the admission budget.
func (p *preparedSource) weight() int64 {
	return int64(p.rows())*512 + p.readBytes
}

// usageCheckpoint is the committed per-source state a reduce starts from. The
// writer re-reads it inside its transaction; a difference means another source
// published first, and the result is recomputed from the committed state.
type usageCheckpoint struct {
	formatID                                      string
	found                                         bool
	cursor, size, modified, changed               int64
	identity, hash, session, turn, model, started string
	cumulative                                    string
	// Keep the SQLite storage class and original bytes comparable, including
	// an absent proof or a record that cannot be decoded under today's rules.
	proofType, proofBytes string
	parserVersion         int
	turnIndexRead         bool
	turnIndex             sql.NullInt64
	// thread is the stored source thread identity; invalid means unassessed.
	thread sql.NullString
}

type usageQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func loadUsageCheckpoint(ctx context.Context, q usageQueryer, path string) (usageCheckpoint, error) {
	return readUsageCheckpoint(ctx, q, path, "antigravity_proof")
}

func readUsageCheckpoint(ctx context.Context, q usageQueryer, path, proof string) (usageCheckpoint, error) {
	var c usageCheckpoint
	err := q.QueryRowContext(ctx, "SELECT cursor,identity,size,modified_at,changed_at,prefix_hash,format_id,COALESCE(session_id,''),COALESCE(turn_id,''),COALESCE(model,''),COALESCE(session_started_at,''),parser_version,codex_cumulative_json,thread_id,typeof("+proof+"),COALESCE("+proof+",'') FROM usage_source_files WHERE path=?", path).Scan(&c.cursor, &c.identity, &c.size, &c.modified, &c.changed, &c.hash, &c.formatID, &c.session, &c.turn, &c.model, &c.started, &c.parserVersion, &c.cumulative, &c.thread, &c.proofType, &c.proofBytes)
	if errors.Is(err, sql.ErrNoRows) {
		return c, nil
	}
	c.found = err == nil
	return c, err
}

func (p *preparedSource) captureReplay(ctx context.Context, q usageQueryer, session string) error {
	var err error
	p.pendingReplay, err = ingest.CaptureUsageReplay(ctx, q, p.entry.sourceKey(), session)
	if err == nil && p.entry.plannedReplay != nil && *p.entry.plannedReplay != p.pendingReplay {
		return ingest.SourceFailure(p.entry.source(), ingest.ErrSourceChanged)
	}
	if err == nil {
		err = verifyReplayGroup(ctx, q, p.entry)
	}
	p.forceRebuild = p.forceRebuild || p.pendingReplay.Pending() || len(p.entry.replayGroup) > 0
	return err
}

// Only a classified row counts as a committed turn index. A pending row
// carries the index its turn *will* commit to, so treating it as the high
// water mark makes the next assistant entry advance past it and strands the
// pending row forever — which is the scan boundary Decision 11 exists to
// survive, failing in the one place it was written to protect.
func loadPriorTurnIndex(ctx context.Context, q usageQueryer, path, client, session string) (sql.NullInt64, error) {
	var index sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT MAX(turn_index) FROM (SELECT turn_index FROM usage_events WHERE source_path=? UNION ALL SELECT turn_index FROM usage_tool_calls WHERE source_path=? UNION ALL SELECT turn_index FROM usage_work_signals WHERE client=? AND session_id=? AND state='classified')`, path, path, client, session).Scan(&index)
	return index, err
}

// checkpointCurrent reports whether the snapshot p was reduced from is still
// the committed state seen by tx.
func (s *Service) checkpointCurrent(ctx context.Context, tx *sql.Tx, p *preparedSource) (bool, error) {
	current, err := loadUsageCheckpoint(ctx, tx, p.entry.Path)
	if err != nil {
		return false, err
	}
	if p.unchanged || p.entry.plannedReplay != nil || p.entry.claudeHistory != nil || p.entry.claudeBackfill {
		if err := verifyUsageReplay(ctx, tx, p.entry, p.pendingReplay); err != nil {
			return false, err
		}
	}
	if err := verifyReplayGroup(ctx, tx, p.entry); err != nil {
		return false, err
	}
	if p.checkpoint.turnIndexRead {
		current.turnIndexRead = true
		if current.turnIndex, err = loadPriorTurnIndex(ctx, tx, p.entry.Path, p.entry.Client, current.session); err != nil {
			return false, err
		}
	}
	return current == p.checkpoint, nil
}

// Only a blank plain generation can cover bytes beyond the last newline.
// There is no partial JSON token, and a later append still needs recognition.
func (p *preparedSource) plainCursor(prior, offset int64, tail []byte, recognition ingest.Recognition) int64 {
	blankTail := len(bytes.Trim(tail, " \t\r\n")) == 0
	p.undecided = p.sourceMutated && p.formatID == "" && !blankTail
	if p.formatID == "" && blankTail && !recognition.HasRecord() {
		p.emptyPlainGeneration = prior == 0
		return p.entry.Size
	}
	return offset
}

// prepareSource reads and reduces one source from its committed checkpoint. It
// writes nothing; coordinator is nil to read the file directly.
func standaloneRollout(entry InventoryEntry, previous usageCheckpoint) bool {
	return entry.Client == "codex" && (ingest.CompressedIdentity(entry.Identity) ||
		ingest.CompressedIdentity(previous.identity) || previous.changed < 0)
}

func (s *Service) prepareSource(ctx context.Context, entry InventoryEntry, forceRebuild bool, coordinator *ingest.Coordinator) (*preparedSource, error) {
	return s.prepareSourceWithReplay(ctx, entry, forceRebuild, coordinator, codexReplayEvidence{})
}

func (s *Service) prepareSourceWithReplay(ctx context.Context, entry InventoryEntry, forceRebuild bool,
	coordinator *ingest.Coordinator, replay codexReplayEvidence) (p *preparedSource, err error) {
	finishPrepare := perftrace.Span(perftrace.UsagePrepare)
	defer finishPrepare()
	p = &preparedSource{entry: entry, forceRebuild: forceRebuild, codexReread: replay.reread, r: newSourceStats()}
	defer func() {
		if err != nil {
			p.close()
			if ingest.IsFileReadFailure(err) || errors.Is(err, errUsageSourceChanged) {
				err = ingest.SourceFailure(entry.source(), err)
			}
			if coordinator != nil && ingest.IsSourceReadError(err) {
				coordinator.Discard(entry.Path, ingest.ConsumerUsage)
			}
		}
	}()
	if entry.readError != nil {
		return p, ingest.SourceFailure(entry.source(), entry.readError)
	}
	if entry.native != nil {
		return p, s.prepareAntigravity(ctx, p, coordinator)
	}
	if entry.format == ingest.FormatClaudeModelCalls {
		return p, s.prepareClaudeModelCalls(ctx, p, coordinator)
	}
	r := p.r
	path, client := entry.Path, entry.Client
	checkpoint, err := loadUsageCheckpoint(ctx, s.Store.DB, path)
	if err != nil {
		return p, err
	}
	if err := p.captureReplay(ctx, s.Store.DB, checkpoint.session); err != nil {
		return p, err
	}
	promoted := entry.plannedReplay != nil || len(entry.replayGroup) > 0
	if entry.claudeDue || entry.claude != nil && p.pendingReplay.Pending() && !promoted && !entry.claudeBackfill {
		p.forceRebuild = true
		// The plan may be older, and hold another range. Only a promoted replay
		// was sealed with its whole source.
		if coordinator != nil {
			coordinator.Discard(path, ingest.ConsumerUsage)
			coordinator = nil
		}
	}
	forceRebuild = p.forceRebuild
	cursor := checkpoint.cursor
	state := parseState{codexCumulative: map[string]map[string]int64{}, session: checkpoint.session, turn: checkpoint.turn, model: checkpoint.model}
	// priorStarted survives the reset below on purpose. A rewritten transcript
	// has already dropped its earliest records, so the value captured before the
	// rewrite is the better observation and the one that stays.
	priorStarted := checkpoint.started
	state.startedAt = priorStarted
	found := checkpoint.found
	if found && client == "codex" {
		if err := json.Unmarshal([]byte(checkpoint.cumulative), &state.codexCumulative); err != nil {
			return p, fmt.Errorf("invalid Codex cumulative usage cursor for %q: %w", path, err)
		}
	}
	restoredCodexCursor := false
	if found && client == "codex" {
		var cursorErr error
		restoredCodexCursor, cursorErr = restoreCodexSignalCursor(&state)
		if cursorErr != nil {
			return p, cursorErr
		}
	}
	activityParser := activity.NewParser(client, path)
	activityParser.SetContext(state.session, state.turn, state.model)
	activityParser.SetTurnIndex(state.turnIndex)
	if client == "claude" && state.turn == claudePendingTurnMarker {
		state.claudePending = true
		activityParser.SetClaudePending(true)
	}
	if found && !restoredCodexCursor {
		checkpoint.turnIndexRead = true
		checkpoint.turnIndex, err = loadPriorTurnIndex(ctx, s.Store.DB, path, client, state.session)
		if err != nil {
			return p, err
		}
		if checkpoint.turnIndex.Valid {
			state.turnIndex = int(checkpoint.turnIndex.Int64)
			activityParser.SetTurnIndex(state.turnIndex)
		}
	}
	p.checkpoint = checkpoint
	oldIdentity, oldSize, oldModified, oldChanged, oldHash := checkpoint.identity, checkpoint.size, checkpoint.modified, checkpoint.changed, checkpoint.hash
	activityParser.SetMachineIdentity(s.activityMachineIdentity(ctx))
	parserOutdated := found && usageParserOutdated(client, checkpoint.parserVersion)
	stableMetadata := found && !parserOutdated && entry.Stable && oldChanged != 0 && oldChanged == entry.ChangedAt && oldIdentity == entry.Identity && oldSize == entry.Size && oldModified == entry.ModifiedAt
	if !forceRebuild && stableMetadata {
		if coordinator != nil {
			coordinator.Skip(path, ingest.ConsumerUsage)
		}
		p.unchanged = true
		return p, nil
	}
	events := make([]Event, 0)
	toolActivities := make([]activity.Record, 0)
	// A backfill reads the committed records before factsEnd again, only for
	// their request facts. Later records are reduced from the checkpoint.
	reparse := parserOutdated && !factsOnlyUpgrade(client, checkpoint.parserVersion)
	backfill := parserOutdated && !reparse && !forceRebuild
	factsEnd, facts := int64(0), []Event(nil)
	factsState := parseState{codexCumulative: map[string]map[string]int64{}}
	if entry.claudeHistory != nil {
		p.claudeSessions = make(map[string]bool)
	}
	codex := codexSourceReducer{state: &state, path: path, fromCursor: cursor > 0, replay: replay}
	emit := func(value map[string]any, recordOffset int64) {
		if p.claudeSessions != nil {
			if session, ok := value["sessionId"].(string); ok && session != "" {
				p.claudeSessions[session] = true
			}
		}
		// Claude only: Codex encodes its session creation time in a UUIDv7 id and
		// its branch of the judgement is unchanged, so nothing reads this for it.
		if client == "claude" && state.startedAt == "" {
			if ts, ok := value["timestamp"].(string); ok {
				if parsed, parseErr := time.Parse(time.RFC3339Nano, ts); parseErr == nil {
					state.startedAt = parsed.UTC().Format(sessionStartLayout)
				}
			}
		}
		ev, ok := parse(client, value, &state, path, recordOffset)
		if p.claudeSessions != nil && ev.SessionID != "" {
			p.claudeSessions[ev.SessionID] = true
		}
		if client == "codex" {
			ok = codex.observe(value, recordOffset, ev) || ok
			activityParser.SetContext(state.session, state.turn, state.model)
			activityParser.SetTurnIndex(state.turnIndex)
			if value["type"] != "session_meta" && value["type"] != "turn_context" {
				toolActivities = append(toolActivities, activityParser.Parse(value, recordOffset)...)
			}
		} else {
			toolActivities = append(toolActivities, activityParser.Parse(value, recordOffset)...)
		}
		if !ok {
			if looksLikeUsage(client, value) {
				r["unsupported_usage"]++
				r["unsupported"]++
			} else {
				r["ignored_non_usage"]++
			}
		} else if ev.Key != "" && client != "codex" {
			events = append(events, ev)
		}
	}
	recognition := ingest.NewRecognition(client, ingest.DomainUsage)
	consume := func(value map[string]any, malformed bool, recordOffset int64) {
		if !malformed {
			recognition.Observe(value)
		}
		if recordOffset < factsEnd {
			if !malformed {
				if ev, ok := parse(client, value, &factsState, path, recordOffset); ok && ev.Key != "" {
					facts = append(facts, ev)
				}
			}
			return
		}
		if malformed {
			r["malformed"]++
			if client == "codex" {
				state.codexRollout.Ordinal++
				codex.intervalBase = nil
			}
			return
		}
		if client == "codex" {
			codex.accept(value, recordOffset, emit)
		} else {
			emit(value, recordOffset)
		}
	}
	replayCodex := func() (*preparedSource, error) {
		p.close()
		evidence := codex.replay
		evidence.reread = true
		return s.prepareSourceWithReplay(ctx, entry, true, nil, evidence)
	}
	reduceCodex := func() error {
		if err := codex.checkPendingContextOverflow(ctx, s.Store.DB, checkpoint.cursor); err != nil {
			return err
		}
		events, p.codexResponses = codex.reduce()
		p.codexLegacyTimes = make(map[string]string, len(codex.legacy))
		for _, old := range codex.legacy {
			p.codexLegacyTimes[old.event.Key] = old.event.EventAt
		}
		p.legacyExecutionStarts, p.codexSessions = codex.legacyExecutionStarts, codex.sessions
		if pair := codex.tailPair; pair != nil {
			var held bool
			err := s.Store.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_correction_evidence
			  WHERE client='codex' AND kind='pending' AND record_family='codex_response' AND source_path=?
			  AND source_evidence=? AND range_start=?)`, path, pair.Digest, pair.Offset).Scan(&held)
			if err != nil {
				return err
			}
			// The companion can be pending instead of in the counted ledger.
			// Capture both producer records before consuming the late proof.
			codex.revisit = codex.revisit || held
		}
		return nil
	}
	if standaloneRollout(entry, checkpoint) {
		if coordinator != nil {
			coordinator.Skip(path, ingest.ConsumerUsage)
		}
		read := func(prior int64, verify func(ingest.PrefixProof) bool, reduce bool) (ingest.RolloutCapture, error) {
			var consumeRecord func(ingest.Record)
			if reduce {
				consumeRecord = func(record ingest.Record) {
					consume(record.Value, record.Malformed, record.Offset)
				}
			}
			return ingest.ReadRolloutWithMetrics(readset.With(ctx, "usage", path, readset.Why(found, parserOutdated, forceRebuild, replay.reread, prior)), entry.source(), func(path string) (io.ReadCloser, error) {
				return s.open(path)
			}, prior, nil, verify, consumeRecord, s.Metrics)
		}
		var capture ingest.RolloutCapture
		reappeared := found && checkpoint.changed < 0
		fullReplay := forceRebuild || reappeared || reparse
		backfill = backfill && !reappeared
		generationChanged := oldIdentity != entry.Identity || oldSize != entry.Size || oldChanged != entry.ChangedAt || oldModified != entry.ModifiedAt
		tryPrefix := found && (generationChanged || !reparse && !forceRebuild && !backfill)
		if tryPrefix {
			capture, err = read(cursor, func(proof ingest.PrefixProof) bool {
				return ingest.MatchPrefix(oldHash, proof, false)
			}, !fullReplay && !backfill)
		}
		sourceMutated := found && (errors.Is(err, ingest.ErrRolloutPrefix) || (!tryPrefix && generationChanged))
		if err != nil && !errors.Is(err, ingest.ErrRolloutPrefix) {
			return p, ingest.SourceFailure(entry.source(), err)
		}
		reset := found && (forceRebuild || reparse || sourceMutated)
		switch {
		case backfill && !sourceMutated:
			factsEnd = cursor
			capture, err = read(0, nil, true)
		case !tryPrefix || fullReplay || sourceMutated:
			state = parseState{codexCumulative: map[string]map[string]int64{}}
			codex = codexSourceReducer{state: &state, path: path, replay: replay}
			activityParser = activity.NewParser(client, path)
			activityParser.SetMachineIdentity(s.activityMachineIdentity(ctx))
			capture, err = read(0, nil, true)
			if reset && (reparse || sourceMutated || p.codexReread || entry.commandRebuild) {
				r["replaced"]++
			}
			if sourceMutated {
				r["source_resets"]++
			}
		}
		if err != nil {
			return p, ingest.SourceFailure(entry.source(), err)
		}
		var prior int64
		if tryPrefix && !sourceMutated && !fullReplay && !backfill {
			prior = cursor
		}
		p.formatID, err = recognition.FinishAppend(ctx, entry.source(), prior, checkpoint.formatID, capture.Partial)
		if err != nil {
			return p, err
		}
		if err = reduceCodex(); err != nil {
			return p, err
		}
		if codex.revisit {
			if err = capture.Validate(); err != nil {
				return p, err
			}
			return replayCodex()
		}
		p.codexTailPair = codex.tailPair
		if found && !sourceMutated && (tryPrefix || cursor == capture.Cursor && ingest.MatchPrefix(oldHash, capture.Complete, false)) {
			p.provedPrefix = fullyProvedPrefix(oldHash, cursor)
		}
		p.found, p.reset, p.sourceMutated = found, reset, sourceMutated
		if !entry.source().Compressed() {
			if end := p.plainCursor(prior, capture.Cursor, capture.Partial, recognition); end != capture.Cursor {
				capture.Cursor, capture.Complete, capture.Incomplete = end, capture.Whole, false
			}
		}
		p.state, p.priorStarted, p.events, p.tools = state, priorStarted, events, toolActivities
		p.facts, p.cursor = facts, capture.Cursor
		p.anchorHash = ingest.PackPrefix(capture.Complete.Anchor, capture.Complete.Digest, capture.Incomplete)
		p.checkpointOnly = found && !fullReplay && !reset && !backfill && cursor == capture.Cursor
		p.validateCaptured = func() error {
			if err := capture.Validate(); err != nil {
				return ingest.SourceFailure(entry.source(), err)
			}
			return nil
		}
		switch {
		case found && !reset && checkpoint.thread.Valid:
			p.thread = checkpoint.thread
		case state.threadSeen:
			p.thread = sql.NullString{String: state.thread, Valid: true}
		case !found || reset:
			p.thread = sql.NullString{Valid: true}
		}
		return p, nil
	}
	file, err := s.open(path)
	if err != nil {
		return p, ingest.SourceFailure(entry.source(), err)
	}
	p.file = file
	appendOnly := found && oldIdentity == entry.Identity && entry.Size >= cursor
	// An unchanged length with changed/unknown ctime is a rewrite candidate,
	// even when the suffix anchor and restored mtime happen to match.
	if entry.Size == oldSize && (!entry.Stable || oldChanged == 0 || oldChanged != entry.ChangedAt) {
		appendOnly = false
	}
	var previousAnchor []byte
	var previousAnchorStart int64
	if appendOnly && cursor > 0 {
		previousAnchorStart = max(int64(0), cursor-4096)
		previousAnchor = make([]byte, cursor-previousAnchorStart)
		if _, err = io.ReadFull(readset.Reader(s.verificationReader(file, previousAnchorStart, int64(len(previousAnchor))), "usage", path, "prefix_verify", "snapshot_anchor"), previousAnchor); err != nil {
			return p, err
		}
		oldAnchor, _, _ := ingest.UnpackPrefix(oldHash)
		appendOnly = hash(previousAnchor) == oldAnchor
	}
	// Anything rebuilding the committed prefix can check its full proof.
	// Matching the trailing anchor alone would let an earlier rewrite keep
	// the previous generation's run bindings during an upgrade.
	checkFullPrefix := backfill || client == "codex" && (reparse || forceRebuild)
	if _, digest, _ := ingest.UnpackPrefix(oldHash); appendOnly && checkFullPrefix && digest != "" {
		observed, digestErr := ingest.ExtendPrefixWithMetrics(ctx, readset.At(file, "usage", path, "checkpoint_digest"), 0, cursor, "", s.Metrics)
		if digestErr != nil {
			return p, digestErr
		}
		appendOnly = ingest.MatchPrefix(oldHash, ingest.PrefixProof{Digest: observed}, false)
	}
	if appendOnly && checkFullPrefix {
		p.provedPrefix = fullyProvedPrefix(oldHash, cursor)
	}
	sourceMutated := !appendOnly && found
	reset := sourceMutated || reparse || (forceRebuild && found)
	if reset {
		cursor = 0
		state = parseState{codexCumulative: map[string]map[string]int64{}}
		codex = codexSourceReducer{state: &state, path: path, replay: replay}
		activityParser = activity.NewParser(client, path)
		activityParser.SetMachineIdentity(s.activityMachineIdentity(ctx))
		if sourceMutated {
			r["source_resets"]++
		}
		if reparse || sourceMutated || p.codexReread || entry.commandRebuild {
			r["replaced"]++
		}
	} else if backfill {
		factsEnd, cursor = cursor, 0
	}
	var data []byte
	var sharedStream *ingest.Stream
	if coordinator != nil {
		stream, shared, streamErr := coordinator.Stream(ctx, path, ingest.ConsumerUsage)
		if streamErr != nil {
			if errors.Is(streamErr, ingest.ErrSourceChanged) {
				return p, errUsageSourceChanged
			}
			return p, streamErr
		}
		if shared {
			if cursor < stream.Start || stream.Source.Size != entry.Size || cursor > entry.Size {
				return p, errUsageSourceChanged
			}
			sharedStream = &stream
		}
	}
	if sharedStream == nil {
		body := s.Metrics.MeasureRead(io.NewSectionReader(file, cursor, entry.Size-cursor), ingest.ReadPlain)
		data, err = io.ReadAll(readset.Body(readset.With(ctx, "usage", path, readset.Why(found, parserOutdated, forceRebuild, replay.reread, cursor)), body, path, cursor, false, false, ""))
		if err != nil {
			return p, err
		}
		p.readBytes = int64(len(data))
	}
	var tail []byte
	offset := cursor
	if sharedStream != nil {
		for batch := range sharedStream.Batches {
			for _, record := range batch.Records {
				if record.Offset < cursor || record.End > entry.Size {
					continue
				}
				consume(record.Value, record.Malformed, record.Offset)
				offset = record.End
			}
		}
		if tail, err = sharedStream.Wait(ctx); err != nil {
			return p, err
		}
	} else {
		line := data
		for len(line) > 0 {
			idx := bytes.IndexByte(line, '\n')
			if idx < 0 {
				break
			}
			raw, next := line[:idx], int64(idx+1)
			var value map[string]any
			consume(value, json.Unmarshal(raw, &value) != nil, offset)
			offset += next
			line = line[idx+1:]
		}
		tail = line
	}
	capturedCursor := cursor
	p.validateCaptured = func() error {
		if sharedStream != nil {
			// Found during publication this ends only this source, as it does
			// while the source is prepared.
			if err := sharedStream.ValidateCapturedRange(); err != nil {
				return ingest.SourceFailure(entry.source(), errUsageSourceChanged)
			}
			return nil
		}
		return ingest.SourceFailure(entry.source(), s.validateSnapshot(path, file, entry, capturedCursor, data, previousAnchorStart, previousAnchor))
	}
	if err = p.validateCaptured(); err != nil {
		return p, err
	}
	p.formatID, err = recognition.FinishAppend(ctx, entry.source(), cursor, checkpoint.formatID, tail)
	if err != nil {
		return p, err
	}
	if client == "codex" {
		if err = reduceCodex(); err != nil {
			return p, err
		}
		if codex.revisit {
			return replayCodex()
		}
		p.codexTailPair = codex.tailPair
	}
	if entry.claudeBackfill {
		entry.claudeHistory.bodyBytes.Add(entry.Size - capturedCursor)
	}
	p.sourceMutated = sourceMutated
	cursor = p.plainCursor(cursor, offset, tail, recognition)
	anchorStart := max(int64(0), cursor-4096)
	anchor := make([]byte, cursor-anchorStart)
	if len(anchor) > 0 {
		if _, err = io.ReadFull(readset.Reader(s.verificationReader(file, anchorStart, int64(len(anchor))), "usage", entry.Path, "prefix_verify", "cursor_anchor"), anchor); err != nil {
			return p, err
		}
	}
	if client == "claude" {
		if capturedCursor > 0 && len(events) != 0 {
			revisit, err := hasEarlierClaudeReplayEvidence(ctx, s.Store.DB, path, capturedCursor, events)
			if err != nil {
				return p, err
			}
			if revisit {
				// The suffix can finish a message whose earlier snapshot is
				// pending. Verify both snapshots before clearing that evidence.
				p.close()
				return s.prepareSource(ctx, entry, true, nil)
			}
		}
		// Reduce before the writer can split a first import into blocks.
		events, p.claudeReplaySnapshots = finalClaudeReplayEvents(events)
		// A facts backfill reads its older part only for pricing facts.
		p.claudeCaptured = events
		p.claudeFromStart = capturedCursor == 0 && factsEnd == 0 &&
			(p.formatID == ingest.FormatClaudeProjectJSONL || offset == entry.Size && !recognition.HasRecord())
	}
	p.found, p.reset = found, reset
	p.state, p.priorStarted, p.events, p.tools = state, priorStarted, events, toolActivities
	p.facts, p.cursor, p.anchorHash = facts, cursor, hash(anchor)
	if client == "codex" {
		var digest string
		if sharedStream == nil {
			digest, err = ingest.ExtendPrefixFromSuffix(capturedCursor, oldHash, previousAnchor, data[:cursor-capturedCursor])
		} else {
			digest, err = ingest.ExtendPrefixWithMetrics(ctx, readset.At(file, "usage", path, "checkpoint_digest"), capturedCursor, cursor, oldHash, s.Metrics)
		}
		if err != nil {
			return p, err
		}
		p.anchorHash = ingest.PackPrefix(p.anchorHash, digest, cursor < entry.Size)
	}

	switch {
	case client != "codex":
		p.thread = sql.NullString{Valid: true}
	case found && !reset:
		p.thread = checkpoint.thread
		// An upgraded checkpoint has no identity, and an earlier parse may
		// have ended before the first metadata record arrived. Assess the
		// original head before publishing an append, never inherited metadata
		// encountered only in that append.
		if !p.thread.Valid || (p.thread.String == "" && state.threadSeen) {
			head, readErr := io.ReadAll(readset.Reader(io.NewSectionReader(file, 0, min(entry.Size, int64(sourceIdentityHeadBytes))), "usage", path, "discovery", "identity_head"))
			if readErr != nil {
				return p, readErr
			}
			if thread, decided := firstSessionThread(head, entry.Size <= sourceIdentityHeadBytes); decided {
				p.thread = sql.NullString{String: thread, Valid: true}
			}
			validateBody := p.validateCaptured
			p.validateCaptured = func() error {
				if err := validateBody(); err != nil {
					return err
				}
				return ingest.SourceFailure(entry.source(), s.validateSnapshot(path, file, entry, 0, head, 0, nil))
			}
			if err := p.validateCaptured(); err != nil {
				return p, err
			}
		}
	case state.threadSeen:
		p.thread = sql.NullString{String: state.thread, Valid: true}
	default:
		// A source read from its beginning without any session_meta carries no
		// thread identity once it holds a complete record.
		p.thread = sql.NullString{Valid: cursor > 0}
	}
	return p, nil
}

// publishFacts writes events and tool calls of one source, through the cold
// bulk path when cold allows it, and adds their logical changes to r. It
// returns the rejected native record offsets for the remaining signal writes.
func publishFacts(ctx context.Context, tx *sql.Tx, path string, cold bool, events []Event, tools []activity.Record, r map[string]int, replay *preparedSource) (map[int64]bool, error) {
	var heldClaude map[string]heldClaudeEvent
	if replay != nil {
		heldClaude = replay.claudeHeld
	}
	if cold && len(heldClaude) == 0 {
		handled, imported, updated, err := publishColdSource(ctx, tx, path, events, tools)
		if err != nil {
			return nil, err
		}
		if handled {
			r["imported"] += imported
			r["updated"] += updated
			r["replaced"] += updated
			return nil, nil
		}
	}
	prepared, err := prepareIngestion(ctx, tx)
	if err != nil {
		return nil, err
	}
	defer prepared.Close()
	var rejectedOffsets map[int64]bool
	var conflictingSteps map[string]bool
	withoutCalls := make(map[string]bool)
	for _, event := range events {
		oldKey, same, err := claudeRequestHolder(ctx, prepared, event)
		if err != nil {
			return nil, err
		}
		// The message takes the place of a call it proves equal.
		takeover := same && isClaudeCall(oldKey) && !isClaudeCall(event.Key)
		if oldKey != "" && !takeover {
			if err := aliasClaudeRequest(ctx, prepared, event, oldKey); err != nil {
				return nil, err
			}
		}
		if same && !takeover {
			// The request is counted under another event of the session.
			continue
		}
		var inserted, changed bool
		upsertErr := errConflictingReplay
		oldKeys, evidence := []string{oldKey}, ""
		if held, wait := heldClaude[event.Key]; wait && oldKey == "" {
			oldKeys, evidence = held.old, claudeUnread+held.unread
		} else if overlaps, err := newClaudeOverlaps(ctx, tx, event, oldKey, withoutCalls); err != nil {
			return nil, err
		} else if len(overlaps) != 0 {
			oldKeys, evidence = overlaps, claudeUnnumbered
		} else if oldKey == "" || takeover {
			oldKeys[0] = event.Key
			inserted, changed, upsertErr = upsertReplayEvent(ctx, prepared, event, replay)
			if upsertErr == nil && takeover {
				if err := takeOverClaudeCall(ctx, tx, event, oldKey); err != nil {
					return nil, err
				}
			}
			if upsertErr == nil || errors.Is(upsertErr, errConflictingReplay) {
				// Disputed counts leave the message's request undisputed.
				if err := registerClaudeRequest(ctx, prepared, event); err != nil {
					return nil, err
				}
			}
		}
		if errors.Is(upsertErr, errAntigravityEventConflict) || errors.Is(upsertErr, errConflictingReplay) {
			if rejectedOffsets == nil {
				rejectedOffsets = make(map[int64]bool)
			}
			// All facts from this native record share the same source offset.
			rejectedOffsets[event.SourceOffset] = true
			if replay == nil {
				return nil, upsertErr
			}
			family := ingest.DefaultRegistry().UsageFamily(ingest.FactIdentity{
				Client: sourceid.Client(event.Client), EventKey: event.Key,
			}).Name
			pending := pendingReplayFact(replay, event, family, oldKeys)
			pending.SourceEvidence = evidence
			if event.Client == "claude" {
				pending.Candidate.ClaudeCacheSplit = claudeCacheSplit(event.Facts)
			}
			if err := noteUncoveredCall(ctx, tx, replay, pending, r); err != nil {
				return nil, err
			}
			if err := putReplayPending(ctx, tx, pending); err != nil {
				return nil, err
			}
			if event.Client == ingest.Antigravity {
				// The native step key is stable across repeated log offsets.
				if conflictingSteps == nil {
					conflictingSteps = make(map[string]bool)
				}
				if !conflictingSteps[event.Key] {
					conflictingSteps[event.Key] = true
					r["native_conflicts"]++
				}
				if replay.proof.change.Action == ingest.AntigravityProofBorrow {
					return nil, ingest.SourceFailure(replay.entry.source(), errAntigravityEventConflict)
				}
				replay.proof.change.Action = ingest.AntigravityProofClear
			}
			continue
		}
		if upsertErr != nil {
			return nil, upsertErr
		}
		if changed {
			if inserted {
				r["imported"]++
			} else {
				r["updated"]++
				r["replaced"]++
			}
		}
	}
	for _, item := range tools {
		// Claude tool calls have their own identity, including when their
		// message's accounting is held for review.
		if item.Client != "claude" && rejectedOffsets[item.SourceOffset] {
			continue
		}
		if err = upsertToolActivityTx(ctx, prepared, item); err != nil {
			return nil, err
		}
	}
	return rejectedOffsets, nil
}

// publishRequestFacts adds the facts of requests that path already stored and
// changes nothing else of them. A request owned by another source, or stored
// with other values than its transcript proves, keeps what it has.
func publishRequestFacts(ctx context.Context, tx *sql.Tx, path string, events []Event, r map[string]int) error {
	if len(events) == 0 {
		return nil
	}
	statement, err := tx.PrepareContext(ctx, backfillRequestFactsSQL)
	if err != nil {
		return err
	}
	defer statement.Close()
	for _, e := range events {
		at, err := time.Parse(time.RFC3339Nano, e.EventAt)
		if err != nil {
			return fmt.Errorf("invalid usage event timestamp %q: %w", e.EventAt, err)
		}
		e.EventAt = at.UTC().Format(time.RFC3339Nano)
		facts, err := encodeRequestFacts(e)
		if err != nil {
			return err
		}
		if !facts.Valid {
			continue
		}
		result, err := statement.ExecContext(ctx, facts.String, e.Key, path, e.EventAt, e.Model, e.Tokens["input_tokens"], e.Tokens["cached_input_tokens"], e.Tokens["output_tokens"], e.Tokens["cache_read_tokens"], e.Tokens["cache_creation_tokens"], e.Tokens["cache_write_5m_tokens"], e.Tokens["cache_write_1h_tokens"], e.Tokens["cache_write_tokens"])
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		r["updated"] += int(changed)
		r["replaced"] += int(changed)
	}
	return nil
}

// fullyProvedPrefix returns the end of a prefix whose every byte was compared
// with the checkpoint. The caller has matched its digest, or its anchor when an
// older checkpoint has no digest. The anchor covers a short prefix completely.
func fullyProvedPrefix(checkpoint string, cursor int64) int64 {
	if _, digest, _ := ingest.UnpackPrefix(checkpoint); digest == "" && cursor > 4096 {
		return 0
	}
	return cursor
}

// publishPrepared writes one reduced source and its checkpoint in tx. The
// caller has validated the captured range and owns the commit.
func (s *Service) publishPrepared(ctx context.Context, tx *sql.Tx, p *preparedSource) error {
	defer perftrace.Span(perftrace.UsagePublication)()
	r, path, client, entry, state := p.r, p.entry.Path, p.entry.Client, p.entry, p.state
	p.publicationAt = s.now()
	p.coverageInventoryID = s.CoverageInventoryID
	p.telemetrySettlement = nil
	p.localExecutionSource = s.localCodexExecutionSource(p)
	reset, sourceMutated, found, cursor := p.reset, p.sourceMutated, p.found, p.cursor
	coverage := ingest.CoverageOffset(entry.Identity, entry.Size, cursor)
	if p.checkpointOnly {
		var err error
		if p.held, err = s.admitUnchanged(ctx, tx, entry); err != nil || p.held {
			p.r = newSourceStats()
			return err
		}
		if err := store.FillUsageSourceIdentity(ctx, tx, entry.sourceKey()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE usage_source_files SET identity=?,size=?,modified_at=?,changed_at=?,prefix_hash=?,antigravity_proof=NULL WHERE path=?`, entry.Identity, entry.Size, entry.ModifiedAt, entry.ChangedAt, p.anchorHash, path); err != nil {
			return err
		}
		return store.CommitUsageSourceCoverage(ctx, tx, s.CoverageInventoryID, path, entry.Identity, entry.Client, entry.Size, coverage)
	}
	if p.undecided {
		// Nothing in the rewritten source says what it is yet. Its facts,
		// tool calls, signals and checkpoint stay those of the generation
		// last recognized, so the next read compares against it again.
		return store.CommitUsageSourceCoverage(ctx, tx, s.CoverageInventoryID, path, entry.Identity, entry.Client, entry.Size, coverage)
	}
	admission, asked := p.admission, p.admissionAsked
	p.admissionAsked = false
	var err error
	if !asked {
		if admission, err = s.admitSource(ctx, tx, p); err != nil {
			return err
		}
	}
	if p.held = admission == HoldSource; p.held {
		if !p.recognizedUsagePrefix {
			p.r = newSourceStats()
		}
		return nil
	}
	// A held source writes nothing, so its requests are settled only now.
	if err := p.settleClaudeRequests(ctx, tx); err != nil {
		return err
	}
	if err := p.addDisputedCalls(ctx, tx); err != nil {
		return err
	}
	affected, err := affectedSessions(ctx, tx, path)
	if err != nil {
		return err
	}
	// A committed prefix read again with the part that continues it shows
	// which events the transcript no longer has, as a full replay does.
	_, claudeWhole := p.claudeWholeSource()
	fullReplay := p.fullUsageReplay() || found && claudeWhole
	var prior []replayUsageFact
	var legacyKeys map[string]bool
	var rebindLegacyPending map[string]bool
	var missingLegacy map[[2]string][]string
	var rewriteOverlap, cumulativeGap map[pendingReplayPosition][]string
	// The removal of a source ended its waits. When it reappears, its records
	// are compared with the detached ones again, as after a rewrite.
	reappeared := client == "codex" && found && p.checkpoint.changed < 0
	if fullReplay || reappeared {
		prior, err = replayFactsForSource(ctx, tx, entry)
		if err != nil {
			return err
		}
		if client == "codex" {
			if prior, err = p.renameRederivedLegacy(ctx, tx, prior, affected); err != nil {
				return err
			}
			legacyKeys = make(map[string]bool, len(prior))
			for _, fact := range prior {
				legacyKeys[fact.key] = true
			}
			if sourceMutated {
				rebindLegacyPending = uniqueRolloutCandidateKeys(p.events)
			}
			if sourceMutated || reappeared {
				legacyPrior := p.replayPriorForLegacy(prior)
				rewriteOverlap = replayOverlapByTurn(legacyPrior, p.events, path)
				cumulativeGap = legacyReplayCumulativeGaps(legacyPrior, p.events, path)
			} else if rewriteOverlap, err = p.heldLegacyReplay(ctx, tx, prior); err != nil {
				return err
			}
		}
	}
	if client == "codex" && (reset || !found) {
		if err := p.includeMissingLegacyCopies(ctx, tx, &missingLegacy); err != nil {
			return err
		}
		if _, err := p.holdRelocatedLegacy(ctx, tx); err != nil {
			return err
		}
	}
	if reset {
		if _, err = tx.ExecContext(ctx, "DELETE FROM usage_tool_calls WHERE source_path=?", path); err != nil {
			return err
		}
		// Decision 11: signals join the reset path the other two usage tables
		// already have. Deleting by source_path is also what removes orphans —
		// a row a rewritten or truncated log no longer produces. It is not
		// keyed on the absence of a tool row, because a conversation turn calls
		// no tool by definition and such a sweep would delete every chat-only
		// turn in the store.
		if _, err = tx.ExecContext(ctx, "DELETE FROM usage_work_signals WHERE source_path=?", path); err != nil {
			return err
		}
		if sourceMutated {
			if _, err = tx.ExecContext(ctx, "DELETE FROM usage_run_sources WHERE path=?", path); err != nil {
				return err
			}
		}
	}
	if err = publishRequestFacts(ctx, tx, path, p.facts, r); err != nil {
		return err
	}
	admitted := make([]Event, 0, len(p.events))
	booked, err := p.findReplayKeys(ctx, tx)
	if err != nil {
		return err
	}
	for _, event := range p.events {
		if booked[event.Key] == replayAlias {
			continue
		}
		if !legacyKeys[event.Key] && booked[event.Key] == replayUnbooked {
			pos := replayPosition(event, "codex_legacy")
			old := slices.Concat(missingLegacy[[2]string{event.SessionID, event.EventID}], rewriteOverlap[pos], cumulativeGap[pos])
			if key := p.unprovedLegacy[event.Key]; key != "" && event.SourcePath == path && !slices.Contains(old, key) {
				old = append(old, key)
			}
			if len(old) > 0 {
				if err := putReplayPending(ctx, tx, pendingReplayFact(p, event, "codex_legacy", old)); err != nil {
					return err
				}
				continue
			}
			admit, err := reconcilePreparedRollout(ctx, tx, p, event, "", "codex_legacy", p.legacyExecutionStarts[event.Key], rebindLegacyPending[event.Key], affected)
			if err != nil {
				return err
			}
			if !admit {
				continue
			}
		}
		admitted = append(admitted, event)
		affected[event.Client+"\x00"+event.SessionID] = [2]string{event.Client, event.SessionID}
	}
	// A replica conflict invalidates the capture. Conflicts found later against
	// stored steps are pending corrections and still advance the read cursor.
	p.captureConflict = entry.native != nil && r["native_conflicts"] > 0
	rejectedOffsets, err := publishFacts(ctx, tx, path, !found && entry.native == nil, admitted, p.tools, r, p)
	if err != nil {
		return err
	}
	if err := p.clearGenericReplayEvidence(ctx, tx, admitted, rejectedOffsets); err != nil {
		return err
	}
	if client == "codex" {
		if p.reset && p.sourceMutated {
			p.legacyReplayOldKeys = p.unpairedLegacyReplayKeys(prior)
		}
		if err = publishCodexResponses(ctx, tx, p, affected); err != nil {
			return err
		}
	}
	for _, signal := range state.signals {
		if rejectedOffsets[signal.sourceOffset] {
			continue
		}
		if err = upsertWorkSignalTx(ctx, tx, signal, path); err != nil {
			return err
		}
	}
	if err = classifySourceTurns(ctx, tx, path); err != nil {
		return err
	}
	if reset && !sourceMutated {
		if err = restoreEventRunBindingsForSourceRange(ctx, tx, path); err != nil {
			return err
		}
	}
	if p.captureConflict {
		// Publish independently verified steps as historical facts. The source
		// remains due for retry. Preserve its local prefix but revoke any
		// authority to lend the previous publication in the same transaction.
		r["malformed"] = 0
		if _, err = tx.ExecContext(ctx, "UPDATE usage_source_files SET antigravity_proof=NULL WHERE path=?", path); err != nil {
			return err
		}
		return rebuildSessions(ctx, tx, affected)
	}
	detach := fullReplay && p.replayComplete()
	if fullReplay && !detach && client == "claude" && sourceMutated {
		// The proof of this source's older events ends with its generation.
		// They leave with it now. One in the unfinished end returns by its key.
		if detach, err = claudeSourceProven(ctx, tx, path); err != nil {
			return err
		}
	}
	if detach {
		if err := p.detachMissingReplayFacts(ctx, tx, prior); err != nil {
			return err
		}
	}
	if err := p.recordClaudeSource(ctx, tx); err != nil {
		return err
	}
	cumulativeBytes, err := json.Marshal(state.codexCumulative)
	if err != nil {
		return err
	}
	// The stored start is a lower bound: whichever observation is earlier wins,
	// so a rewrite that lost the opening records cannot move a session's start
	// later and widen its span into a segment the process never ran in.
	startedAt := earlierSessionStart(p.priorStarted, state.startedAt)
	storedTurn := state.turn
	if client == "codex" {
		storedTurn = storedCodexTurn(state)
	}
	proof, err := s.usageProofValue(p)
	if err != nil {
		return err
	}
	var formatID string
	if p.formatID != "" {
		formatID = p.formatID
	} else if !p.emptyPlainGeneration && (p.recognizedUsagePrefix || len(p.events) != 0 || len(p.codexResponses) != 0) {
		// Retained responses cannot establish the format of a blank rewrite.
		if format, ok := ingest.DefaultRegistry().DefaultFormat(sourceid.Client(client)); ok {
			formatID = format.ID
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_source_files(
	  path,identity,size,cursor,prefix_hash,session_id,turn_id,model,session_started_at,parser_version,
	  codex_cumulative_json,imported,replaced,malformed,unsupported,modified_at,changed_at,thread_id,antigravity_proof,format_id)
	VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT(path) DO UPDATE SET antigravity_proof=excluded.antigravity_proof,thread_id=excluded.thread_id,
	  identity=excluded.identity,size=excluded.size,cursor=excluded.cursor,prefix_hash=excluded.prefix_hash,
	  session_id=excluded.session_id,turn_id=excluded.turn_id,model=excluded.model,session_started_at=excluded.session_started_at,
	  parser_version=excluded.parser_version,codex_cumulative_json=excluded.codex_cumulative_json,
	  imported=usage_source_files.imported+excluded.imported,replaced=usage_source_files.replaced+excluded.replaced,
	  malformed=usage_source_files.malformed+excluded.malformed,unsupported=usage_source_files.unsupported+excluded.unsupported,
	  modified_at=excluded.modified_at,changed_at=excluded.changed_at,
	  format_id=CASE WHEN ? THEN excluded.format_id ELSE COALESCE(NULLIF(excluded.format_id,''),usage_source_files.format_id) END`,
		path, entry.Identity, entry.Size, cursor, p.anchorHash, state.session, storedTurn, state.model, startedAt,
		entry.usageRevision().Current, string(cumulativeBytes), r["imported"], r["replaced"], r["malformed"], r["unsupported"],
		entry.ModifiedAt, entry.ChangedAt, p.thread, proof, formatID,
		// A whole read decides the format from its own records. Only an append
		// to a proved prefix keeps what that prefix established.
		p.fullUsageReplay())
	if err != nil {
		return err
	}
	if err := store.FillUsageSourceIdentity(ctx, tx, entry.sourceKey()); err != nil {
		return err
	}
	if p.telemetrySettlement != nil {
		if err := p.telemetrySettlement.Finalize(ctx, tx, p.publicationAt); err != nil {
			return err
		}
	}
	answered := true
	if coverage >= entry.Size {
		if answered, err = p.completeReplay(ctx, tx, state.session); err != nil {
			return err
		}
	}
	finishSessions := perftrace.Span(perftrace.UsageSessionRebuild)
	err = rebuildSessions(ctx, tx, affected)
	finishSessions()
	if err != nil || !answered {
		return err
	}
	return store.CommitUsageSourceCoverage(ctx, tx, s.CoverageInventoryID, path, entry.Identity, entry.Client, entry.Size, coverage)
}

func (s *Service) commitUnchangedSourceCoverage(ctx context.Context, entry InventoryEntry) error {
	return s.commitUnchangedSourcesCoverage(ctx, []InventoryEntry{entry}, nil)
}

// commitUnchangedSourcesCoverage commits in transactions of at most
// writeTxRows sources. Each row is independent; the inventory stays pending
// until every source has committed, so a split commit exposes nothing early.
func (s *Service) commitUnchangedSourcesCoverage(ctx context.Context, entries []InventoryEntry, failures *ingest.FailureCache) error {
	if s.CoverageInventoryID == "" {
		issues := s.retryUnchangedFailures(ctx, entries, failures)
		var upgrades []InventoryEntry
		for _, entry := range entries {
			// Without coverage a held source still withholds the fingerprint.
			if (entry.needsSourceIdentity || s.Admission != nil) && failures.KnownFor(entry.source(), ingest.DomainUsage) == nil {
				upgrades = append(upgrades, entry)
			}
		}
		if len(upgrades) == 0 || issues != nil && !ingest.IsSourceReadError(issues) {
			return issues
		}
		// These writes only label checkpoints. Keep the previous coverage
		// authority when there is no replacement inventory.
		for block := range slices.Chunk(upgrades, writeTxRows) {
			err := s.commitUnchangedCoverageBlock(ctx, block, failures)
			if err != nil && !ingest.IsSourceReadError(err) {
				return errors.Join(issues, err)
			}
			issues = errors.Join(issues, err)
		}
		return issues
	}
	var issues error
	for {
		count := min(len(entries), writeTxRows)
		err := s.commitUnchangedCoverageBlock(ctx, entries[:count], failures)
		if err != nil && !ingest.IsSourceReadError(err) {
			return err
		}
		issues = errors.Join(issues, err)
		if count == len(entries) {
			return issues
		}
		entries = entries[count:]
	}
}

// A replay registered after planning must not be acknowledged by a stale
// skip. Check both the member and its session in the coverage transaction.
func verifyUsageReplay(ctx context.Context, tx *sql.Tx, entry InventoryEntry, expected ingest.UsageReplayCapture) error {
	actual, err := ingest.CaptureUsageReplay(ctx, tx, entry.sourceKey(), expected.Session)
	if err != nil {
		return err
	}
	if actual != expected {
		return ingest.SourceFailure(entry.source(), ingest.ErrSourceChanged)
	}
	return nil
}

func (s *Service) commitUnchangedCoverageBlock(ctx context.Context, entries []InventoryEntry, failures *ingest.FailureCache) error {
	w := usageWriter{s: s, ctx: ctx, failures: failures}
	if err := w.begin(); err != nil {
		return err
	}
	defer w.abort()
	restoreCoverage := func() error { return nil }
	if s.CoverageInventoryID == "" {
		var err error
		restoreCoverage, err = store.PreserveSourceCoverage(ctx, w.tx)
		if err != nil {
			return err
		}
	}
	var issues error
	// Avoid a lookup per unchanged member when this transaction has no marks.
	var pending bool
	if err := w.tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM usage_replay_pending WHERE domain='usage')").Scan(&pending); err != nil {
		return err
	}
	confirmed := make([]InventoryEntry, 0, len(entries))
	var held []string
	for _, entry := range entries {
		var checkErr error
		if entry.native == nil && entry.Stable {
			if err := ingest.Validate(entry.source()); err != nil {
				checkErr = ingest.SourceFailure(entry.source(), err)
			}
		}
		if checkErr == nil && pending {
			checkErr = verifyUsageReplay(ctx, w.tx, entry, ingest.UsageReplayCapture{Session: entry.replaySession})
		}
		if checkErr == nil {
			var hold bool
			if hold, checkErr = s.admitUnchanged(ctx, w.tx, entry); checkErr == nil && hold {
				held = append(held, entry.Path)
				continue
			}
		}
		if checkErr == nil {
			checkErr = s.commitUnchangedCoverageTx(ctx, w.tx, entry)
		}
		if err := checkErr; err == nil {
			confirmed = append(confirmed, entry)
		} else {
			if !ingest.IsSourceReadError(err) {
				return err
			}
			// Source validation happens before the coverage update. There
			// is nothing to unwind for this entry. Record the failure after
			// releasing the writer and leave its checkpoint for the next scan.
			if failures != nil {
				w.rememberFailure(entry, err, false)
			}
			issues = errors.Join(issues, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := restoreCoverage(); err != nil {
		return err
	}
	if err := w.commit(); err != nil {
		return err
	}
	s.held = append(s.held, held...)
	if s.CoverageInventoryID != "" {
		s.Metrics.RecordBatch(ingest.BatchUsageCoverage)
	}
	// The commit released the writer. A confirmed entry was observed again
	// and its coverage is published, so an earlier retryable failure of the
	// same generation no longer holds.
	for _, entry := range confirmed {
		entry.clearConfirmed(failures)
	}
	return issues
}

// retryUnchangedFailures serves a scan without a coverage inventory, which
// otherwise skips an unchanged source unread. A source that still holds a
// retryable failure of this generation is observed again outside any write
// transaction: a clean observation clears the failure, and a failed one is
// recorded again and reported with this scan.
func (s *Service) retryUnchangedFailures(ctx context.Context, entries []InventoryEntry, failures *ingest.FailureCache) error {
	if failures == nil || len(entries) == 0 || !failures.NeedsRetry() {
		return nil
	}
	sources := make([]ingest.Source, len(entries))
	for i, entry := range entries {
		sources[i] = entry.source()
	}
	held := failures.Snapshot(sources)
	var issues error
	for i, entry := range entries {
		if _, found := held[entry.Path]; !found {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := ingest.Validate(sources[i]); err != nil {
			failure := ingest.SourceFailure(sources[i], err)
			if !ingest.IsSourceReadError(failure) {
				return failure
			}
			s.ProofRound.RememberFailure(failures, sources[i], failure, s.Home, false)
			issues = errors.Join(issues, failure)
			continue
		}
		entry.clearConfirmed(failures)
	}
	return issues
}

// clearConfirmed clears the failure of an entry whose metadata was observed
// again. That does not show that a Claude transcript can be read, and another
// source of this round may have just failed to read it, so the failure stays
// for the next discovery to check.
func (entry InventoryEntry) clearConfirmed(failures *ingest.FailureCache) {
	if entry.Client != string(sourceid.Claude) || entry.format != "" || entry.claudeSettled {
		failures.ClearConfirmed(entry.source())
	}
}

// verificationReader reads bytes that only prove what an earlier read consumed.
func (s *Service) verificationReader(file io.ReaderAt, offset, size int64) io.Reader {
	return s.Metrics.MeasureRead(io.NewSectionReader(file, offset, size), ingest.ReadVerification)
}
func (s *Service) validateSnapshot(path string, file SourceFile, entry InventoryEntry, cursor int64, data []byte, previousAnchorStart int64, previousAnchor []byte) error {
	latest, err := s.stat(path)
	if err != nil {
		return err
	}
	if ingest.FileIdentity(latest) != entry.Identity || latest.Size() < entry.Size {
		return errUsageSourceChanged
	}
	current := make([]byte, len(data))
	if len(current) > 0 {
		if _, err = io.ReadFull(readset.Reader(s.verificationReader(file, cursor, int64(len(current))), "usage", path, "prefix_verify", "snapshot_anchor"), current); err != nil {
			return err
		}
		if !bytes.Equal(current, data) {
			return errUsageSourceChanged
		}
	}
	if len(previousAnchor) > 0 {
		currentAnchor := make([]byte, len(previousAnchor))
		if _, err = io.ReadFull(readset.Reader(s.verificationReader(file, previousAnchorStart, int64(len(currentAnchor))), "usage", path, "prefix_verify", "snapshot_anchor"), currentAnchor); err != nil {
			return err
		}
		if !bytes.Equal(currentAnchor, previousAnchor) {
			return errUsageSourceChanged
		}
	}
	identity, changedAt, stable := ingest.FileGeneration(latest)
	if identity != entry.Identity || latest.Size() < entry.Size || (latest.Size() == entry.Size && (latest.ModTime().UnixNano() != entry.ModifiedAt || (entry.Stable && (!stable || changedAt != entry.ChangedAt)))) {
		return errUsageSourceChanged
	}
	return nil
}
func looksLikeUsage(client string, value map[string]any) bool {
	if client == "codex" {
		p, _ := value["payload"].(map[string]any)
		return value["type"] == "event_msg" && p["type"] == "token_count"
	}
	if value["type"] != "assistant" {
		return false
	}
	m, _ := value["message"].(map[string]any)
	_, ok := m["usage"]
	return ok
}
func hash(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }

type parseState struct {
	session, turn, model string
	// startedAt is the first record timestamp in this transcript. Claude writes
	// that record when the process creates the session file, so it dates the
	// process start: measured against the one startup route this store holds,
	// it trails the hook by 2.078 seconds, while first_at trails it by 26.6.
	// Only a scan that reads from offset zero can see it, so it is carried
	// forward from the stored value on every incremental scan.
	startedAt            string
	turnIndex            int
	claudePending        bool
	codexCumulative      map[string]map[string]int64
	codexHasSignal       bool
	codexOutput          bool
	codexAwaitingContext bool
	codexProducerVersion string
	codexPricing         codexPricingCursor
	// threadSeen and thread hold the source's own identity: the payload.id of
	// the first session_meta this parse read. Later session_meta records, such
	// as history a thread inherited, never replace it.
	threadSeen   bool
	thread       string
	codexRollout codexRolloutCursor
	// signals accumulates the reduction of each turn-opening message seen in
	// this scan. Only the reduction is kept, per Decision 2; the text does not
	// leave the parse call that read it.
	signals []turnSignal
}

// turnSignal is Decision 11's pending row before it reaches the database.
type turnSignal struct {
	client, session string
	sourceOffset    int64
	turnIndex       int
	startedAt       string
	messageClass    string
	intentSub       string
}

// note records a turn-opening message's reduction against the index that turn
// will carry. Consecutive messages with no assistant between them target the
// same index and replace one another, which is Decision 1 read from the storage
// side: those entries have produced no turn yet, and the one that finally draws
// an assistant reply is the one whose intent the turn carries.
func (state *parseState) note(client, startedAt, text string, turnIndex int) {
	messageClass, intentSub := activity.ScanMessage(text)
	signal := turnSignal{
		client:       client,
		session:      state.session,
		turnIndex:    turnIndex,
		startedAt:    startedAt,
		messageClass: messageClass,
		intentSub:    intentSub,
	}
	for i := range state.signals {
		if state.signals[i].session == signal.session && state.signals[i].turnIndex == turnIndex {
			state.signals[i] = signal
			return
		}
	}
	state.signals = append(state.signals, signal)
}

const claudePendingTurnMarker = "claude-pending-user-message"

func tokenUsage(value any) (map[string]int64, bool) {
	raw, _ := value.(map[string]any)
	if raw == nil || !validTokenFields(raw, "input_tokens", "cached_input_tokens", "output_tokens", "cache_write_input_tokens") {
		return nil, false
	}
	return map[string]int64{
		"input_tokens":        integer(raw["input_tokens"]),
		"cached_input_tokens": integer(raw["cached_input_tokens"]),
		"output_tokens":       integer(raw["output_tokens"]),
		"cache_write_tokens":  integer(raw["cache_write_input_tokens"]),
	}, true
}

func codexUsageDelta(state *parseState, lastValue, totalValue any) (map[string]int64, bool) {
	last, lastOK := tokenUsage(lastValue)
	total, totalOK := tokenUsage(totalValue)
	if state.codexCumulative == nil {
		state.codexCumulative = map[string]map[string]int64{}
	}
	previous, previousOK := state.codexCumulative[state.session]
	if !totalOK {
		delete(state.codexCumulative, state.session)
		return last, lastOK
	}
	state.codexCumulative[state.session] = total
	if previousOK {
		delta := map[string]int64{}
		for _, name := range []string{"input_tokens", "cached_input_tokens", "output_tokens", "cache_write_tokens"} {
			if total[name] < previous[name] {
				return last, lastOK
			}
			delta[name] = total[name] - previous[name]
		}
		return delta, true
	}
	return last, lastOK
}

func codexEventKey(state parseState, timestamp string, lastUsage map[string]any, totalUsage any) string {
	identity, _ := json.Marshal(struct {
		Timestamp  string         `json:"timestamp"`
		Model      string         `json:"model"`
		LastUsage  map[string]any `json:"last_token_usage"`
		TotalUsage any            `json:"total_token_usage,omitempty"`
	}{
		Timestamp:  timestamp,
		Model:      state.model,
		LastUsage:  lastUsage,
		TotalUsage: totalUsage,
	})
	return "codex:" + state.session + ":" + state.turn + ":" + hash(identity)
}

func integer(v any) int64 {
	f, ok := v.(float64)
	if !ok || f < 0 || f != float64(int64(f)) {
		return 0
	}
	return int64(f)
}
func validTokenFields(values map[string]any, names ...string) bool {
	for _, name := range names {
		value, present := values[name]
		if !present {
			continue
		}
		f, ok := value.(float64)
		if !ok || f < 0 || f != float64(int64(f)) {
			return false
		}
	}
	return true
}
func parse(client string, v map[string]any, state *parseState, path string, offset int64) (Event, bool) {
	if client == "codex" {
		p, _ := v["payload"].(map[string]any)
		typ, _ := v["type"].(string)
		if typ == "session_meta" {
			meta := ingest.ReadCodexRolloutMeta(p)
			if meta.Owner == "" {
				return Event{}, false
			}
			if !state.threadSeen {
				state.threadSeen = true
				state.thread, _ = store.NormalizeThreadID(stringValue(p, "id"))
			}
			state.session = meta.Owner
			state.turn, state.turnIndex = "", 0
			state.codexHasSignal, state.codexOutput, state.codexAwaitingContext = false, false, false
			state.codexPricing = codexPricingCursor{Guardian: meta.Role == "guardian"}
			state.codexProducerVersion = requestProducerVersion(stringValue(p, "cli_version"))
			return Event{}, false
		}
		if typ == "event_msg" && p["type"] == "thread_settings_applied" && state.session != "" {
			state.codexPricing.observeSettings(p)
			return Event{}, false
		}
		if typ == "turn_context" {
			turn := ingest.CodexRecordID(p["turn_id"])
			if turn != "" && turn != state.turn {
				state.turnIndex++
				state.codexOutput, state.codexAwaitingContext = false, false
			}
			state.turn = turn
			state.model, _ = p["model"].(string)
			return Event{}, false
		}
		if state.session != "" {
			if text, user := codexSignalMessage(typ, p); user {
				index := state.turnIndex
				if state.turn == "" || state.codexOutput || state.codexAwaitingContext {
					index++
					state.codexAwaitingContext = true
				}
				state.codexHasSignal = true
				state.note(client, stringValue(v, "timestamp"), text, index)
				return Event{}, false
			}
		}
		if state.turn != "" && codexHasOutput(typ, p) {
			state.codexOutput = true
		}
		if typ != "event_msg" || state.session == "" || state.turn == "" || state.model == "" {
			return Event{}, false
		}
		if p["type"] != "token_count" {
			return Event{}, false
		}
		info, _ := p["info"].(map[string]any)
		u, ok := codexUsageDelta(state, info["last_token_usage"], info["total_token_usage"])
		if !ok {
			return Event{}, false
		}
		if u["input_tokens"] == 0 && u["cached_input_tokens"] == 0 && u["output_tokens"] == 0 && u["cache_write_tokens"] == 0 {
			return Event{}, true
		}
		// token_count also carries rate-limit and empty-usage notifications.
		// Only an accepted nonzero usage delta proves assistant output.
		state.codexOutput = true
		timestamp := stringValue(v, "timestamp")
		lastUsage, _ := info["last_token_usage"].(map[string]any)
		return Event{Key: codexEventKey(*state, timestamp, lastUsage, info["total_token_usage"]), Client: client, SessionID: state.session, EventID: state.turn, EventAt: timestamp, Model: state.model, SourcePath: path, SourceOffset: offset, TurnIndex: state.turnIndex, Tokens: u, Facts: state.codexPricing.facts(codexRequestFacts(lastUsage, u, timestamp, state.codexProducerVersion), timestamp, state.codexProducerVersion)}, true
	}
	msg, _ := v["message"].(map[string]any)
	sid, _ := v["sessionId"].(string)
	if sid != "" && sid != state.session {
		state.session, state.turn, state.model, state.turnIndex, state.claudePending = sid, "", "", 0, false
	}
	if text, opens := activity.ClaudeTurnMessage(v, msg); opens {
		state.claudePending = true
		state.turn = claudePendingTurnMarker
		state.note(client, stringValue(v, "timestamp"), text, state.turnIndex+1)
		return Event{}, false
	}
	if v["type"] != "assistant" {
		return Event{}, false
	}
	if state.claudePending {
		state.turnIndex++
		state.claudePending = false
		state.turn = ""
	}
	id, _ := msg["id"].(string)
	model, _ := msg["model"].(string)
	usage, _ := msg["usage"].(map[string]any)
	if sid == "" || id == "" || model == "" || usage == nil || model == "<synthetic>" {
		return Event{}, false
	}
	creation, _ := usage["cache_creation"].(map[string]any)
	if !validTokenFields(usage, "input_tokens", "output_tokens", "cache_read_input_tokens", "cache_creation_input_tokens") || (creation != nil && !validTokenFields(creation, "ephemeral_5m_input_tokens", "ephemeral_1h_input_tokens")) {
		return Event{}, false
	}
	t := map[string]int64{"input_tokens": integer(usage["input_tokens"]), "output_tokens": integer(usage["output_tokens"]), "cache_read_tokens": integer(usage["cache_read_input_tokens"]), "cache_creation_tokens": integer(usage["cache_creation_input_tokens"])}
	if creation != nil {
		t["cache_write_5m_tokens"] = integer(creation["ephemeral_5m_input_tokens"])
		t["cache_write_1h_tokens"] = integer(creation["ephemeral_1h_input_tokens"])
	}
	at := stringValue(v, "timestamp")
	return Event{Key: "claude:" + sid + ":" + id, Client: client, SessionID: sid, EventID: id, EventAt: at, Model: model, SourcePath: path, SourceOffset: offset, TurnIndex: state.turnIndex, Tokens: t, Facts: claudeRequestFacts(usage, creation, at, stringValue(v, "version")), RequestID: stringValue(v, "requestId")}, true
}
func stringValue(v map[string]any, k string) string { x, _ := v[k].(string); return x }
func upsertTx(ctx context.Context, tx ingestionExecutor, e Event) (bool, bool, error) {
	return upsertReplayEvent(ctx, tx, e, nil)
}

func upsertReplayEvent(ctx context.Context, tx ingestionExecutor, e Event, replay *preparedSource) (inserted, changed bool, err error) {
	at, err := time.Parse(time.RFC3339Nano, e.EventAt)
	if err != nil {
		return false, false, fmt.Errorf("invalid usage event timestamp %q: %w", e.EventAt, err)
	}
	e.EventAt = at.UTC().Format(time.RFC3339Nano)
	var existingPath, existingEventAt, existingModel string
	var existingSourceIndexed int
	var existingInput, existingCachedInput, existingOutput, existingCacheRead, existingCacheCreation, existingCacheWrite5m, existingCacheWrite1h, existingCacheWrite int64
	var existingTurnIndex int
	var existingOffset int64
	var existingFacts sql.NullString
	lookupErr := tx.QueryRowContext(ctx, lookupUsageEventSQL, e.Key).Scan(&existingPath, &existingSourceIndexed, &existingEventAt, &existingModel, &existingTurnIndex, &existingInput, &existingCachedInput, &existingOutput, &existingCacheRead, &existingCacheCreation, &existingCacheWrite5m, &existingCacheWrite1h, &existingCacheWrite, &existingFacts, &existingOffset)
	exists := lookupErr == nil
	if lookupErr != nil && !errors.Is(lookupErr, sql.ErrNoRows) {
		return false, false, lookupErr
	}
	priorVector := store.UsageEvidenceVector{Input: existingInput, CachedInput: existingCachedInput,
		Output: existingOutput, Read: existingCacheRead, Creation: existingCacheCreation,
		Write5m: existingCacheWrite5m, Write1h: existingCacheWrite1h, Write: existingCacheWrite}
	preserveFacts, correctCall := false, false
	if exists && replay != nil && e.Client != ingest.Antigravity {
		incoming := replayUsageVector(e)
		incoming.Session, incoming.EventAt, incoming.Model = "", "", ""
		sameAccounting := priorVector == incoming && existingEventAt == e.EventAt && existingModel == e.Model
		// A different or rewritten source cannot overwrite a committed
		// vector solely by repeating the key. Stable-prefix appends and
		// re-reduction of the same bytes retain their producer order.
		unproved := existingPath != e.SourcePath || replay.sourceMutated
		checkPending := !unproved
		if isClaudeCall(e.Key) {
			sameAccounting = priorVector == incoming && usageDay(existingEventAt) == usageDay(e.EventAt) && existingModel == e.Model
			if !sameAccounting {
				if !replay.correctsClaudeCall(e, existingPath, existingOffset) {
					return false, false, errConflictingReplay
				}
				correctCall = true
			}
			checkPending = false
		} else if !sameAccounting && e.Client == "claude" {
			oldAt, err := time.Parse(time.RFC3339Nano, existingEventAt)
			oldInputs, newInputs := priorVector, incoming
			oldInputs.Output, newInputs.Output = 0, 0
			if !unproved && fillsClaudeCacheSplit(existingFacts, e.Facts) {
				oldInputs.Write5m, oldInputs.Write1h = newInputs.Write5m, newInputs.Write1h
			}
			if err != nil || existingModel != e.Model || oldInputs != newInputs {
				return false, false, errConflictingReplay
			}

			// This key identifies one Claude session and message. With equal
			// model, input and cache counts, later nondecreasing output
			// supersedes earlier output. Tied clocks need capture order.
			switch {
			case at.After(oldAt) && incoming.Output >= priorVector.Output:
				unproved, checkPending = false, false
			case at.Before(oldAt) && incoming.Output <= priorVector.Output:
				return false, false, nil
			case at.Equal(oldAt) && incoming.Output >= priorVector.Output:
				// A verified append or an exact earlier snapshot can order the tie.
			default:
				return false, false, errConflictingReplay
			}
		}
		if !sameAccounting && checkPending {
			if err := tx.QueryRowContext(ctx, lookupUnresolvedReplaySQL,
				e.Client, e.SourcePath, e.Key, e.Key).Scan(&unproved); err != nil {
				return false, false, err
			}
		}
		if e.Client == "claude" && !sameAccounting && unproved {
			unproved = !replay.provesClaudeStreamCompletion(e.Key, at, existingModel, priorVector)
		}
		if unproved {
			if !sameAccounting {
				return false, false, errConflictingReplay
			}
			preserveFacts = existingFacts.Valid
		}
	}
	if exists && e.Client == ingest.Antigravity {
		if err = mergeAntigravityRequest(&e, existingEventAt, existingModel, existingFacts); err != nil {
			return false, false, err
		}
	}
	if exists && existingSourceIndexed == 1 && existingPath > e.SourcePath {
		return false, false, nil
	}
	facts, err := encodeRequestFacts(e)
	if err != nil {
		return false, false, err
	}
	if _, err = tx.ExecContext(ctx, upsertUsageEventSQL, usageEventValues(e)...); err != nil {
		return false, false, err
	}
	if correctCall {
		priorVector.Session, priorVector.EventAt, priorVector.Model = e.SessionID, existingEventAt, existingModel
		if err = replay.recordClaudeCallCorrection(ctx, tx, e, priorVector); err != nil {
			return false, false, err
		}
	}
	if preserveFacts || exists && !facts.Valid {
		facts = existingFacts
	}
	factsChanged := facts != existingFacts
	if factsChanged {
		if facts.Valid {
			_, err = tx.ExecContext(ctx, upsertRequestFactsSQL, e.Key, facts.String)
		} else {
			_, err = tx.ExecContext(ctx, deleteRequestFactsSQL, e.Key)
		}
		if err != nil {
			return false, false, err
		}
	}
	if exists && e.Client == ingest.Antigravity && e.Model != existingModel && ingest.AntigravityModelName(e.Model) != "" {
		if _, err = tx.ExecContext(ctx, nameAntigravityRequestToolsSQL, e.Model, e.SessionID, existingTurnIndex, existingPath, e.EventAt); err != nil {
			return false, false, err
		}
	}
	logicalChanged := !exists || factsChanged || existingEventAt != e.EventAt || existingModel != e.Model || existingTurnIndex != e.TurnIndex || existingInput != e.Tokens["input_tokens"] || existingCachedInput != e.Tokens["cached_input_tokens"] || existingOutput != e.Tokens["output_tokens"] || existingCacheRead != e.Tokens["cache_read_tokens"] || existingCacheCreation != e.Tokens["cache_creation_tokens"] || existingCacheWrite5m != e.Tokens["cache_write_5m_tokens"] || existingCacheWrite1h != e.Tokens["cache_write_1h_tokens"] || existingCacheWrite != e.Tokens["cache_write_tokens"]
	return !exists, logicalChanged, nil
}

func upsertToolActivityTx(ctx context.Context, tx ingestionExecutor, record activity.Record) error {
	var existingPath, startedAt string
	var existingSourceIndexed int
	lookupErr := tx.QueryRowContext(ctx, lookupToolActivitySQL, record.Key).Scan(&existingPath, &startedAt, &existingSourceIndexed)
	exists := lookupErr == nil
	if lookupErr != nil && !errors.Is(lookupErr, sql.ErrNoRows) {
		return lookupErr
	}
	// All request occurrences have already been merged. A later sparse
	// occurrence may have named the request before its first tool is inserted.
	if record.Client == ingest.Antigravity && ingest.AntigravityModelName(record.Model) == "" {
		key := ingest.AntigravityEventKey(record.SessionID, strconv.Itoa(record.TurnIndex-1))
		var model string
		err := tx.QueryRowContext(ctx, lookupAntigravityToolRequestModelSQL, key, record.SessionID, record.TurnIndex, record.SourcePath, record.StartedAt).Scan(&model)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if name := ingest.AntigravityModelName(model); name != "" {
			record.Model = name
		}
	}
	if exists && record.Client == ingest.Antigravity {
		if record.Model != "" && !strings.HasPrefix(record.Model, "MODEL_") {
			if _, err := tx.ExecContext(ctx, nameAntigravityToolReplaySQL, record.Model, record.Key, record.Tool, record.StartedAt); err != nil {
				return err
			}
		}
		if record.Status == "completed" || record.Status == "failed" {
			_, err := tx.ExecContext(ctx, completeAntigravityToolReplaySQL, record.Status, nullableString(record.CompletedAt), record.Key, record.Tool, record.StartedAt)
			return err
		}
		return nil
	}
	if exists && existingSourceIndexed == 1 && existingPath > record.SourcePath {
		return nil
	}
	if record.StartedAt != "" {
		_, err := tx.ExecContext(ctx, startToolActivitySQL, record.Key, record.Client, record.SessionID, record.Model, record.Tool, record.StartedAt, record.SourcePath, record.SourceOffset, nullableInt(record.TurnIndex), record.ToolKind, nullableString(record.MCPServer), record.CommandRead, record.CommandHint)
		if err != nil {
			return err
		}
		if exists {
			if _, err = tx.ExecContext(ctx, deleteToolFilesSQL, record.Key); err != nil {
				return err
			}
		}
		for _, file := range record.Files {
			if _, err = tx.ExecContext(ctx, upsertToolFileSQL, record.Key, file.PathDigest, file.BaseName, file.Wrote); err != nil {
				return err
			}
		}
		if record.Client == ingest.Antigravity {
			_, err = tx.ExecContext(ctx, completeToolActivitySQL, nullableString(record.CompletedAt), record.Status, nil, record.SourcePath, record.Key)
			return err
		}
		return nil
	}
	if !exists || record.CompletedAt == "" {
		return nil
	}
	var duration any
	started, startErr := time.Parse(time.RFC3339Nano, startedAt)
	completed, completeErr := time.Parse(time.RFC3339Nano, record.CompletedAt)
	if startErr == nil && completeErr == nil && !completed.Before(started) {
		duration = completed.Sub(started).Milliseconds()
	}
	_, err := tx.ExecContext(ctx, completeToolActivitySQL, record.CompletedAt, record.Status, duration, record.SourcePath, record.Key)
	return err
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableInt(value int) any {
	if value == 0 {
		return nil
	}
	return value
}

func restoreEventRunBindingsForSourceRange(ctx context.Context, tx *sql.Tx, path string) error {
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO usage_run_bindings(event_key,run_id)
		SELECT e.event_key,r.run_id
		FROM usage_events e
		JOIN usage_run_sources r ON r.path=e.source_path
		JOIN usage_runs u ON u.id=r.run_id AND u.client=e.client
		LEFT JOIN usage_request_facts f ON f.event_key=e.event_key
		WHERE e.source_path=? AND r.end_offset IS NOT NULL AND e.source_offset>=r.start_offset AND e.source_offset<r.end_offset
		AND (r.start_hash<>'' OR rtrim(e.event_at,'Z')>=rtrim(u.started_at,'Z'))
		AND `+codexMeasuredSQL+` AND `+codexExecutionSQL+`
		ORDER BY r.run_id,e.source_offset,e.event_key`, path)
	return err
}

func affectedSessions(ctx context.Context, tx *sql.Tx, path string) (map[string][2]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT DISTINCT client,session_id FROM usage_events WHERE source_path=?", path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	affected := map[string][2]string{}
	for rows.Next() {
		var client, sessionID string
		if err = rows.Scan(&client, &sessionID); err != nil {
			return nil, err
		}
		affected[client+"\x00"+sessionID] = [2]string{client, sessionID}
	}
	return affected, rows.Err()
}

func rebuildSessions(ctx context.Context, tx *sql.Tx, affected map[string][2]string) error {
	const update = `
ON CONFLICT(client,session_id) DO UPDATE SET first_at=excluded.first_at,last_at=excluded.last_at,started_at=excluded.started_at
WHERE (usage_sessions.first_at,usage_sessions.last_at,usage_sessions.started_at) IS NOT (excluded.first_at,excluded.last_at,excluded.started_at)`
	for _, pair := range affected {
		// The span follows the executing session, including when a stored
		// requester anchor holds an independent Guardian subtotal.
		own := ` FROM usage_events e WHERE e.client=? AND e.session_id=?`
		query := `INSERT INTO usage_sessions(client,session_id,first_at,last_at,started_at) SELECT client,session_id,MIN(event_at),MAX(event_at),COALESCE((SELECT MIN(f.session_started_at) FROM usage_source_files f WHERE f.session_id=? AND f.client=usage_events.client AND f.session_started_at<>''),'') FROM usage_events WHERE client=? AND session_id=? GROUP BY client,session_id`
		if pair[0] == "codex" {
			own = ` FROM usage_events e LEFT JOIN usage_request_facts f USING(event_key)
WHERE e.client=? AND e.session_id=? AND ` + codexMeasuredSQL + ` AND ` + codexExecutionSQL
			query = `INSERT INTO usage_sessions(client,session_id,first_at,last_at,started_at)
SELECT e.client,e.session_id,MIN(e.event_at),MAX(e.event_at),
COALESCE((SELECT MIN(s.session_started_at) FROM usage_source_files s WHERE s.session_id=? AND s.client='codex' AND s.session_started_at<>''),'')` +
				own + ` GROUP BY e.client,e.session_id`
		}
		if pair[0] == ingest.Antigravity {
			// The adapter writes canonical UTC. Remove the suffix for ordering
			// so a whole second sorts before any fraction of that second.
			query = `INSERT INTO usage_sessions(client,session_id,first_at,last_at,started_at)
SELECT client,session_id,MIN(rtrim(event_at,'Z'))||'Z',MAX(rtrim(event_at,'Z'))||'Z',
COALESCE((SELECT MIN(rtrim(f.session_started_at,'Z'))||'Z' FROM usage_source_files f
WHERE f.session_id=? AND f.client='antigravity' AND f.source_kind='conversation' AND f.session_started_at<>''),'')
FROM usage_events WHERE client=? AND session_id=? GROUP BY client,session_id`
		}
		result, err := tx.ExecContext(ctx, query+update, pair[1], pair[0], pair[1])
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		// No aggregate row means either an unchanged session or no remaining
		// events. Only the latter removes the prior row and invalidates views.
		if changed == 0 {
			if _, err = tx.ExecContext(ctx, `DELETE FROM usage_sessions WHERE client=? AND session_id=? AND NOT EXISTS(SELECT 1`+own+`)`, pair[0], pair[1], pair[0], pair[1]); err != nil {
				return err
			}
		}
	}
	return nil
}

// Filesystem change times are positive for current transcripts. Reserve two
// negative values in the checkpoint to retain removed sources across scans
// and remember whether their existing duplicate candidates have been visited.
func (s *Service) retainMissingSource(ctx context.Context, path string) error {
	_, err := s.retainMissing(ctx, path, nil)
	return err
}

const nativeUsageCheckpointSQL = "(identity GLOB 'agy:*' OR antigravity_proof IS NOT NULL)"

const retainMissingSQL = `UPDATE usage_source_files SET changed_at=-1,antigravity_proof=NULL WHERE path=? AND changed_at>=0`

// A native conversation held behind a root issue (including a deferred
// summary rewrite) has a remembered failure at its logical log path. Keep
// its local prefix. Ordinary retryable read failures are not revocations.
func (s *Service) revokeHeldProofs(ctx context.Context, scanErr error) error {
	w := usageWriter{s: s, ctx: ctx}
	defer w.abort()
	for _, failure := range ingest.SourceFailures(scanErr) {
		if failure.Client != ingest.Antigravity || !failure.Remembered || filepath.Base(failure.Path) != platform.AntigravityPrimaryLog {
			continue
		}
		if err := w.begin(); err != nil {
			return err
		}
		if w.unverified() {
			// The failure cache still keeps this source from lending.
			continue
		}
		if err := w.mark(failure.Path); err != nil {
			return err
		}
		if _, err := w.tx.ExecContext(ctx, "UPDATE usage_source_files SET antigravity_proof=NULL WHERE path=? AND antigravity_proof IS NOT NULL", failure.Path); err != nil {
			return err
		}
		w.rows++
		if w.rows >= writeTxRows || time.Since(w.started) >= writeTxTime {
			if err := w.commit(); err != nil {
				return err
			}
		}
	}
	return w.commit()
}

func (s *Service) retainMissing(ctx context.Context, path string, validate func() error) (bool, error) {
	if validate != nil {
		if err := validate(); err != nil {
			return false, err
		}
	}
	w := usageWriter{s: s, ctx: ctx}
	if err := w.begin(); err != nil {
		return false, err
	}
	defer w.abort()
	if w.unverified() {
		if ingest.SourceClient(s.Home, path) == ingest.Antigravity {
			return false, nil
		}
		// The current inventory may not recognize a checkpoint from a previous home.
		var native bool
		err := w.tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM usage_source_files WHERE path=? AND "+nativeUsageCheckpointSQL+")", path).Scan(&native)
		if err != nil || native {
			return false, err
		}
	}
	if err := w.mark(path); err != nil {
		return false, err
	}
	if _, err := w.tx.ExecContext(ctx, retainMissingSQL, path); err != nil {
		return false, err
	}
	if validate != nil {
		if err := validate(); err != nil {
			return false, err
		}
	}
	err := w.commit()
	return err == nil, err
}

// A standalone scan may consume an inventory well after discovery. Bind its
// native removals to one summary snapshot and verify each staged tombstone.
func (s *Service) plannedRemovalWriter(failures *ingest.FailureCache) func(context.Context, string) error {
	proof := sync.OnceValue(func() *ingest.AntigravityDeletionProof { return ingest.CaptureAntigravityDeletion(s.Home) })
	return func(ctx context.Context, path string) error {
		var validate func() error
		if ingest.SourceClient(s.Home, path) == ingest.Antigravity {
			validate = func() error {
				if err := ctx.Err(); err != nil {
					return err
				}
				return proof().Validate([]string{path})
			}
		}
		confirmed, err := s.retainMissing(ctx, path, validate)
		if confirmed {
			failures.Clear(path)
		} else {
			failures.PreserveUnconfirmedRemoval(path)
		}
		return err
	}
}

// missingSessionsSQL lists the sessions with facts of missing sources: the
// pending ones and those of a JSON list.
const missingSessionsSQL = `WITH missing(path) AS (
SELECT path FROM usage_source_files WHERE changed_at=-1
UNION SELECT value FROM json_each(?) WHERE value IS NOT NULL
)
SELECT client,session_id FROM (
SELECT e.client,e.session_id FROM missing m CROSS JOIN usage_events e ON e.source_path=m.path
UNION SELECT a.client,a.session_id FROM missing m CROSS JOIN usage_tool_calls a ON a.source_path=m.path
UNION SELECT w.client,w.session_id FROM missing m CROSS JOIN usage_work_signals w ON w.source_path=m.path
)`

// finishMissingSources ends the transfer of missing sources' facts to their
// copies. A hidden source of the same session may be such a copy: it is read
// in full once it is seen again.
func (s *Service) finishMissingSources(ctx context.Context, inventory Inventory) error {
	defer perftrace.Span(perftrace.UsageOrphanCleanup)()
	hidden := map[string][]string{}
	for _, path := range inventory.hidden {
		client := ingest.SourceClient(s.Home, path)
		hidden[client] = append(hidden[client], path)
	}
	w := usageWriter{s: s, ctx: ctx}
	if err := w.begin(); err != nil {
		return err
	}
	defer w.abort()
	tx := w.tx
	// Rows that carry or could carry a proof stay pending on a connection that
	// proves nothing.
	retire := `UPDATE usage_source_files SET changed_at=-2,antigravity_proof=NULL WHERE changed_at=-1`
	if w.unverified() {
		retire += " AND NOT " + nativeUsageCheckpointSQL
		delete(hidden, ingest.Antigravity)
	} else if w.guard != nil {
		rows, err := tx.QueryContext(ctx, "SELECT path FROM usage_source_files WHERE changed_at=-1 AND "+nativeUsageCheckpointSQL)
		if err != nil {
			return err
		}
		for rows.Next() {
			var path string
			if err := rows.Scan(&path); err != nil {
				rows.Close()
				return err
			}
			if err := w.mark(path); err != nil {
				rows.Close()
				return err
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
	}
	for client, paths := range hidden {
		for _, path := range paths {
			if err := w.mark(path); err != nil {
				return err
			}
		}
		encoded, err := json.Marshal(paths)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE usage_source_files SET parser_version=?,antigravity_proof=NULL WHERE path IN (SELECT value FROM json_each(?)) AND session_id IN (SELECT session_id FROM (`+missingSessionsSQL+`) WHERE client=?)`, replayParserVersion, string(encoded), "[]", client); err != nil {
			return err
		}
	}
	if err := retireMissingCodexRepresentations(ctx, tx, s.CoverageInventoryID); err != nil {
		return err
	}
	query := `SELECT client,path FROM usage_source_files WHERE changed_at=-1 AND client<>''`
	if w.unverified() {
		query += " AND NOT " + nativeUsageCheckpointSQL
	}
	removed, err := tx.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	type removedSource struct {
		client sourceid.Client
		path   string
	}
	var confirmed []removedSource
	for removed.Next() {
		var source removedSource
		if err := removed.Scan(&source.client, &source.path); err != nil {
			removed.Close()
			return err
		}
		confirmed = append(confirmed, source)
	}
	if err := errors.Join(removed.Err(), removed.Close()); err != nil {
		return err
	}
	for _, source := range confirmed {
		if err := clearReplayEvidence(ctx, tx, source.client, s.CoverageInventoryID, "source_path=?", []any{source.path},
			func(pendingReplayPosition) bool { return false }); err != nil {
			return err
		}
		// Requests for any other reason wait for the source to return.
		if _, err := tx.ExecContext(ctx, `DELETE FROM usage_replay_pending WHERE client=? AND domain='usage'
		  AND target_kind='source' AND target_key=? AND reasons=? AND evidence_digest=?`,
			source.client, source.path, `["`+string(ingest.ReasonEvidence)+`"]`, renamedKeyEvidence); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, retire); err != nil {
		return err
	}
	return w.commit()
}

func (s *Service) orphanRecoveryCandidates(ctx context.Context, entries []InventoryEntry, removed []string, pending bool) (bool, map[string]bool, error) {
	candidates := map[string]bool{}
	if !pending && len(removed) == 0 {
		return false, candidates, nil
	}
	defer perftrace.Span(perftrace.UsageOrphanScan)()
	removedPaths, err := json.Marshal(removed)
	if err != nil {
		return false, nil, err
	}
	// Revisit already indexed copies of sessions whose owner just disappeared.
	// Future copies enter naturally through discovery and the stable-key upsert.
	rows, err := s.Store.DB.QueryContext(ctx, missingSessionsSQL, string(removedPaths))
	if err != nil {
		return false, nil, err
	}
	type sessionKey struct{ client, session string }
	orphanSessions := map[sessionKey]bool{}
	for rows.Next() {
		var key sessionKey
		if err = rows.Scan(&key.client, &key.session); err != nil {
			rows.Close()
			return false, nil, err
		}
		orphanSessions[key] = true
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return false, nil, err
	}
	if len(orphanSessions) == 0 {
		return true, candidates, nil
	}
	entryClients := make(map[string]string, len(entries))
	for _, entry := range entries {
		entryClients[entry.Path] = entry.Client
	}
	rows, err = s.Store.DB.QueryContext(ctx, `SELECT path,session_id FROM usage_source_files WHERE COALESCE(session_id,'')<>'' AND changed_at>=0`)
	if err != nil {
		return false, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var path, sessionID string
		if err = rows.Scan(&path, &sessionID); err != nil {
			return false, nil, err
		}
		if orphanSessions[sessionKey{client: entryClients[path], session: sessionID}] {
			candidates[path] = true
		}
	}
	return true, candidates, rows.Err()
}

func (s *Service) Diagnose(ctx context.Context) (map[string]any, error) {
	out := map[string]any{}
	for k, q := range map[string]string{"files": "SELECT COUNT(*) FROM usage_source_files WHERE changed_at>=0", "events": "SELECT COUNT(*) FROM usage_events", "sessions": "SELECT COUNT(*) FROM usage_sessions", "tool_calls": "SELECT COUNT(*) FROM usage_tool_calls", "exact_runs": "SELECT COUNT(*) FROM usage_runs WHERE ended_at IS NULL"} {
		var n int
		if err := s.Store.DB.QueryRowContext(ctx, q).Scan(&n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	var evidenceTable bool
	if err := s.Store.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master
	  WHERE type='table' AND name='usage_correction_evidence')`).Scan(&evidenceTable); err != nil {
		return nil, err
	}
	if evidenceTable {
		var conflicts int
		if err := s.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM usage_correction_evidence WHERE kind='pending'`).Scan(&conflicts); err != nil {
			return nil, err
		}
		if conflicts > 0 {
			out["usage_evidence_conflict"] = conflicts
		}
	}
	return out, nil
}

// CheckSourceReadability verifies indexed source handles without reading or
// returning their contents or paths.
func (s *Service) CheckSourceReadability(ctx context.Context) (int, error) {
	rows, err := s.Store.DB.QueryContext(ctx, "SELECT path,identity FROM usage_source_files WHERE changed_at>=0 AND source_kind<>'db-session' ORDER BY path")
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	unreadable := 0
	for rows.Next() {
		var path, identity string
		if err = rows.Scan(&path, &identity); err != nil {
			return 0, err
		}
		if ingest.IsAntigravitySourceIdentity(identity) {
			continue
		}
		file, openErr := os.Open(ingest.RolloutPhysicalPath(path, identity))
		if openErr != nil {
			unreadable++
			continue
		}
		if closeErr := file.Close(); closeErr != nil {
			unreadable++
		}
	}
	return unreadable, rows.Err()
}
func (s *Service) PriceHistory(ctx context.Context) ([]PriceCatalog, error) {
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	out, err := priceHistory(ctx, tx)
	if err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

func priceHistory(ctx context.Context, tx *sql.Tx) ([]PriceCatalog, error) {
	supported, err := pricingRulesSupported(ctx, tx)
	if err != nil {
		return nil, err
	}
	query := `SELECT c.version,c.source_kind,c.source_url,COALESCE(c.commit_sha,''),c.content_sha256,c.imported_at,c.effective_from,c.currency,c.schema_version,COUNT(mp.model),NULL FROM price_catalogs c LEFT JOIN model_prices mp ON mp.catalog_version=c.version GROUP BY c.version`
	if supported {
		query = `SELECT c.version,c.source_kind,c.source_url,COALESCE(c.commit_sha,''),c.content_sha256,c.imported_at,c.effective_from,c.currency,c.schema_version,COUNT(mp.model),p.rules_json FROM price_catalogs c LEFT JOIN model_prices mp ON mp.catalog_version=c.version LEFT JOIN price_rule_sets p ON c.source_kind!='bundled_models_dev' AND p.catalog_version=c.version GROUP BY c.version`
	}
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	compiled, err := bundledModelsDev()
	if err != nil {
		return nil, err
	}
	var out []PriceCatalog
	for rows.Next() {
		var item PriceCatalog
		var raw sql.NullString
		if err = rows.Scan(&item.Version, &item.SourceKind, &item.SourceURL, &item.CommitSHA, &item.ContentSHA256, &item.ImportedAt, &item.EffectiveFrom, &item.Currency, &item.SchemaVersion, &item.Models, &raw); err != nil {
			return nil, err
		}
		if raw.Valid {
			set, err := decodePriceRules([]byte(raw.String), true)
			if err != nil {
				return nil, err
			}
			item.TariffDigest, item.TariffRules = set.Digest, len(set.Rules)
		} else if item.SourceKind == bundledModelsDevKind && item.Version == compiled.Version && compiled.PricingRules != nil {
			item.TariffDigest, item.TariffRules = compiled.PricingRules.Digest, len(compiled.PricingRules.Rules)
		}
		out = append(out, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	var sortErr error
	sort.SliceStable(out, func(i, j int) bool {
		leftEffective, leftErr := time.Parse(time.RFC3339Nano, out[i].EffectiveFrom)
		rightEffective, rightErr := time.Parse(time.RFC3339Nano, out[j].EffectiveFrom)
		leftImported, leftImportedErr := time.Parse(time.RFC3339Nano, out[i].ImportedAt)
		rightImported, rightImportedErr := time.Parse(time.RFC3339Nano, out[j].ImportedAt)
		if leftErr != nil || rightErr != nil || leftImportedErr != nil || rightImportedErr != nil {
			sortErr = errors.Join(leftErr, rightErr, leftImportedErr, rightImportedErr)
			return false
		}
		if !leftEffective.Equal(rightEffective) {
			return leftEffective.Before(rightEffective)
		}
		if !leftImported.Equal(rightImported) {
			return leftImported.Before(rightImported)
		}
		return out[i].Version < out[j].Version
	})
	if sortErr != nil {
		return nil, fmt.Errorf("invalid price catalog time: %w", sortErr)
	}
	for index := range out {
		priceRows, queryErr := tx.QueryContext(ctx, `SELECT prices_json FROM model_prices WHERE catalog_version=?`, out[index].Version)
		if queryErr != nil {
			return nil, queryErr
		}
		for priceRows.Next() {
			var raw string
			if queryErr = priceRows.Scan(&raw); queryErr != nil {
				priceRows.Close()
				return nil, queryErr
			}
			var values map[string]string
			if queryErr = json.Unmarshal([]byte(raw), &values); queryErr != nil {
				priceRows.Close()
				return nil, queryErr
			}
			out[index].Components += int64(len(values))
		}
		if queryErr = priceRows.Close(); queryErr != nil {
			return nil, queryErr
		}
	}
	return out, nil
}

// PriceStatus reports the locally available catalog; it never accesses the network.
func (s *Service) PriceStatus(ctx context.Context) (map[string]any, error) {
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := s.now()
	// The freshness facts come first and from catalog-level fields only, so a
	// catalog whose rates cannot be read fails below exactly as before and
	// prints no freshness (architecture B3, "四种情形下的出口").
	facts, err := readPriceFreshnessFacts(ctx, tx)
	if err != nil {
		return nil, err
	}
	prices, current, _, err := priceListAt(ctx, tx, "", "", now)
	if err != nil {
		return nil, err
	}
	history, err := priceHistory(ctx, tx)
	if err != nil {
		return nil, err
	}
	history = slices.DeleteFunc(history, func(item PriceCatalog) bool {
		effective, _ := time.Parse(time.RFC3339Nano, item.EffectiveFrom)
		return !isModelsDev(item.SourceKind) && effective.After(now)
	})
	if !slices.ContainsFunc(history, func(item PriceCatalog) bool { return item.Version == current.Version }) {
		history = append(history, current)
	}
	components := 0
	for _, price := range prices {
		components += len(price.Prices)
	}
	identities, err := priceIdentitySummary(ctx, tx, now, prices)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	status := map[string]any{
		"available": true, "version": current.Version, "source_kind": current.SourceKind,
		"source_url": current.SourceURL, "commit_sha": current.CommitSHA,
		"content_sha256": current.ContentSHA256, "effective_from": current.EffectiveFrom,
		"aggregated_reference": false, "catalogs": history, "retrieved_at": current.EffectiveFrom,
		"models": len(prices), "components": components, "model_identities": identities,
	}
	if facts.Recognizable {
		status["freshness"] = CatalogFreshness(now, facts)
	}
	return status, nil
}

func (s *Service) PriceList(ctx context.Context, providerFilter, modelFilter string) ([]EffectivePrice, error) {
	at := s.now()
	prices, _, err := s.reportPriceList(ctx, providerFilter, modelFilter, at, at)
	return prices, err
}

// PriceDiagnostics returns only aggregate catalog health counts, and the number
// of events whose client recorded no model name. It never
// exposes catalog contents or contacts the network.
func (s *Service) PriceDiagnostics(ctx context.Context) (invalidProvenance, unpricedModels, modelNotRecorded int, err error) {
	read, err := s.openPricingRead(ctx, s.now())
	if err != nil {
		return 0, 0, 0, err
	}
	defer read.tx.Rollback()
	rows, err := read.tx.QueryContext(ctx, `SELECT source_kind,source_url,COALESCE(commit_sha,''),content_sha256,schema_version FROM price_catalogs`)
	if err != nil {
		return 0, 0, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, url, commit, content string
		var schema int
		if err = rows.Scan(&kind, &url, &commit, &content, &schema); err != nil {
			return 0, 0, 0, err
		}
		if !validPriceProvenance(kind, url, commit, content, schema) {
			invalidProvenance++
		}
	}
	if err = rows.Err(); err != nil {
		return 0, 0, 0, err
	}
	if err = rows.Close(); err != nil {
		return 0, 0, 0, err
	}
	unpriced := make(map[string]bool)
	err = read.visit(ctx, InvocationPricingFilter{}, func(event storedEvent, at time.Time) error {
		if key := negativeBillingToken(event.Tokens); key != "" {
			return fmt.Errorf("invalid token count: %s", key)
		}
		// A client that wrote no model name left nothing to look a price up by.
		// That is a gap in the source, not in the catalog.
		if event.Model == "" {
			modelNotRecorded++
			return nil
		}
		if unpriced[event.Model] {
			return nil
		}
		var route eventAttribution
		if read.resolver.billing.identityEntry(event.Client, event.Model) != nil ||
			event.Client == "codex" && (event.Model == "codex-auto-review" || event.Facts != nil &&
				(event.Facts.ExecutedTier != "" && event.Facts.ExecutedTier != "standard" || event.Facts.Pricing != nil && event.Facts.Pricing.Activity == "guardian_approval")) {
			var err error
			route, err = read.resolver.priceForEvent(event)
			if err != nil {
				return err
			}
		}
		priced := read.rules.evaluateCatalog(read.resolver.billing, event, at, route, catalogCoverage)
		if priced.APIEquivalent.Status != pricingComplete {
			unpriced[event.Model] = true
		}
		return nil
	})
	if err != nil {
		return 0, 0, 0, err
	}
	return invalidProvenance, len(unpriced), modelNotRecorded, read.tx.Commit()
}

func validPriceProvenance(kind, url, commit, content string, schema int) bool {
	if schema != 1 || !validSHA256(content) {
		return false
	}
	switch kind {
	case modelsDevKind, bundledModelsDevKind:
		return url == ModelsDevURL && commit == ""
	case "bundled":
		return (url == bundledCatalogSourceURL || url == legacyBundledCatalogSourceURL) && commit == ""
	case "official":
		return url != "" && commit == ""
	case "litellm":
		return validLiteLLMCommit(commit) && url == "https://raw.githubusercontent.com/BerriAI/litellm/"+commit+"/model_prices_and_context_window.json"
	default:
		return false
	}
}

func validLiteLLMCommit(commit string) bool {
	if len(commit) != 40 {
		return false
	}
	for _, character := range commit {
		if !((character >= '0' && character <= '9') || (character >= 'a' && character <= 'f')) {
			return false
		}
	}
	return true
}

func validSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// StartRun snapshots every known source's completed byte boundary before the
// child is launched.  A binding may subsequently use only bytes in this closed
// start/end snapshot range, never merely a matching timestamp or session ID.
func (s *Service) StartRun(ctx context.Context, client string, pid int) (int64, time.Time, error) {
	if client != "codex" && client != "claude" {
		return 0, time.Time{}, errors.New("unknown client")
	}
	if _, err := s.RecoverStaleRuns(ctx); err != nil {
		return 0, time.Time{}, err
	}
	snapshot, err := s.Store.CurrentProviderSnapshot(ctx, client)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, time.Time{}, errors.New("no provider selection for client")
	}
	if err != nil {
		return 0, time.Time{}, err
	}
	name, mult := snapshot.Name, snapshot.Multiplier
	start := s.now()
	exact, reason := 1, ""
	if pids, observeErr := s.clientProcesses(client); observeErr == nil {
		for _, other := range pids {
			if other != pid && other != 0 {
				exact, reason = 0, "external_client_overlap"
				break
			}
		}
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, time.Time{}, err
	}
	defer tx.Rollback()
	// The write comes first: a transaction that reads before it writes fails at
	// once, without waiting, when a background scan commits in between.
	if _, err := tx.ExecContext(ctx, "UPDATE usage_runs SET exact=0,ambiguity_reason='managed_client_overlap' WHERE client=? AND ended_at IS NULL AND exact=1", client); err != nil {
		return 0, time.Time{}, err
	}
	var active int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM usage_runs WHERE client=? AND ended_at IS NULL", client).Scan(&active); err != nil {
		return 0, time.Time{}, err
	}
	if active > 0 {
		exact, reason = 0, "managed_client_overlap"
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO usage_runs(client,provider,multiplier,started_at,process_pid,exact,ambiguity_reason) VALUES(?,?,?,?,?,?,?)`, client, name, mult, start.Format(time.RFC3339Nano), pid, exact, reason)
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("exact run overlap: %w", err)
	}
	id, _ := result.LastInsertId()
	rows, err := tx.QueryContext(ctx, `SELECT path,cursor,prefix_hash FROM usage_source_files WHERE changed_at>=0 AND substr(identity,1,4) <> 'agy:'`)
	if err != nil {
		return 0, time.Time{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var path, prefix string
		var cursor int64
		if err := rows.Scan(&path, &cursor, &prefix); err != nil {
			return 0, time.Time{}, err
		}
		if client == "codex" && s.Home != "" && ingest.SourceClient(s.Home, path) == "codex" && ingest.SourceGone("codex", path, nil, s.stat) {
			// A vanished source may still have an active checkpoint when
			// the wrapper starts between inventory rounds.
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO usage_run_sources(run_id,path,start_offset,start_hash) VALUES(?,?,?,?)`, id, path, cursor, prefix); err != nil {
			return 0, time.Time{}, err
		}
	}
	if err := rows.Err(); err != nil {
		return 0, time.Time{}, err
	}
	if err = tx.Commit(); err != nil {
		return 0, time.Time{}, err
	}
	return id, start, nil
}
func (s *Service) EndRun(ctx context.Context, runID int64, client string, start time.Time) error {
	end := s.now()
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Existing sources retain their start cursor. Newly seen sources also
	// need the run's time boundary because their beginning may be recovered history.
	// Both values are canonical UTC. Removing Z orders integral seconds before
	// fractional seconds without SQLite rounding nanoseconds to milliseconds.
	if _, err = tx.ExecContext(ctx, `INSERT INTO usage_run_sources(run_id,path,start_offset,start_hash) SELECT ?,path,0,'' FROM usage_source_files WHERE changed_at>=0 AND path NOT IN (SELECT path FROM usage_run_sources WHERE run_id=?)`, runID, runID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE usage_run_sources SET end_offset=(SELECT cursor FROM usage_source_files f WHERE f.path=usage_run_sources.path),end_hash=(SELECT prefix_hash FROM usage_source_files f WHERE f.path=usage_run_sources.path) WHERE run_id=?`, runID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO usage_run_bindings(event_key,run_id)
		SELECT e.event_key,? FROM usage_events e
		JOIN usage_run_sources r ON r.run_id=? AND r.path=e.source_path
		LEFT JOIN usage_request_facts f ON f.event_key=e.event_key
		WHERE e.client=? AND e.source_offset>=r.start_offset AND e.source_offset<r.end_offset
		AND (r.start_hash<>'' OR rtrim(e.event_at,'Z')>=rtrim(?,'Z'))
		AND `+codexMeasuredSQL+` AND `+codexExecutionSQL, runID, runID, client, start.UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE usage_runs SET ended_at=? WHERE id=? AND ended_at IS NULL", end.Format(time.RFC3339Nano), runID)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// FailRun closes a wrapper whose exact source range could not be proven.
func (s *Service) FailRun(ctx context.Context, runID int64, reason string) error {
	if reason == "" {
		reason = "wrapper_cleanup_failed"
	}
	_, err := s.Store.Exec(ctx, "UPDATE usage_runs SET ended_at=?,exact=0,ambiguity_reason=? WHERE id=? AND ended_at IS NULL", s.now().Format(time.RFC3339Nano), reason, runID)
	return err
}

func (s *Service) clientProcesses(client string) ([]int, error) {
	if s.ClientProcesses != nil {
		return s.ClientProcesses(client)
	}
	out, err := exec.Command("ps", "-axo", "pid=,comm=").Output()
	if err != nil {
		return nil, err
	}
	var ret []int
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		pid, err := strconv.Atoi(f[0])
		if err != nil {
			continue
		}
		if filepath.Base(f[len(f)-1]) == client {
			ret = append(ret, pid)
		}
	}
	return ret, nil
}
func (s *Service) SetRunPID(ctx context.Context, runID int64, pid int) error {
	_, err := s.Store.Exec(ctx, "UPDATE usage_runs SET process_pid=? WHERE id=?", pid, runID)
	return err
}

// RunStatus is intentionally read after EndRun so machine output never claims
// exact attribution when the wrapper discovered an overlapping client.
func (s *Service) RunStatus(ctx context.Context, runID int64) (bool, string, error) {
	var exact int
	var reason string
	err := s.Store.DB.QueryRowContext(ctx, "SELECT exact,ambiguity_reason FROM usage_runs WHERE id=?", runID).Scan(&exact, &reason)
	return exact == 1, reason, err
}

// RecoverStaleRuns closes interrupted wrappers. It never claims their events
// as exact because no end range can be proven.
func (s *Service) RecoverStaleRuns(ctx context.Context) (int64, error) {
	rows, err := s.Store.DB.QueryContext(ctx, "SELECT id,process_pid FROM usage_runs WHERE ended_at IS NULL")
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var stale []int64
	for rows.Next() {
		var id int64
		var pid sql.NullInt64
		if err := rows.Scan(&id, &pid); err != nil {
			return 0, err
		}
		if !pid.Valid || pid.Int64 <= 0 || !s.isProcessAlive(int(pid.Int64)) {
			stale = append(stale, id)
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, id := range stale {
		if _, err := s.Store.Exec(ctx, "UPDATE usage_runs SET ended_at=?,exact=0,ambiguity_reason='stale_wrapper' WHERE id=? AND ended_at IS NULL", s.now().Format(time.RFC3339Nano), id); err != nil {
			return 0, err
		}
	}
	return int64(len(stale)), nil
}

func (s *Service) isProcessAlive(pid int) bool {
	if s.ProcessAlive != nil {
		return s.ProcessAlive(pid)
	}
	return processAlive(pid)
}

func processAlive(pid int) bool {
	return exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "pid=").Run() == nil
}

type storedEvent struct {
	Event
	project       *openCodeProject
	treeScope     string
	treeWarning   string
	treeRoot      string
	treeCounted   bool
	runID         sql.NullInt64
	runExact      sql.NullInt64
	runMultiplier sql.NullString
	runProvider   sql.NullString
	// runStart is the instant the run pinned its provider, so an exact
	// run-bound event reads its route from the same moment its provider came
	// from rather than from the session start, which may predate a switch.
	runStart sql.NullString
	// sessionStart is first_at, the first billable event. processStart is the
	// transcript's opening record, which dates the process itself; it is empty
	// for a session scanned only after its transcript was rewritten.
	sessionStart sql.NullString
	processStart sql.NullString
	sessionEnd   sql.NullString
}

func (s *Service) Summary(ctx context.Context) (Summary, error) {
	return s.SummaryRange(ctx, time.Time{}, time.Time{})
}

func (s *Service) SummaryRange(ctx context.Context, from, to time.Time) (Summary, error) {
	return s.summaryRange(ctx, from, to, nil)
}

// SummaryRangeWithPriceCatalog returns summary data and its catalog freshness
// from one pricing read.
func (s *Service) SummaryRangeWithPriceCatalog(ctx context.Context, from, to time.Time) (Summary, UsagePriceCatalog, error) {
	var catalog UsagePriceCatalog
	report, err := s.summaryRange(ctx, from, to, &catalog)
	return report, catalog, err
}

func (s *Service) summaryRange(ctx context.Context, from, to time.Time, catalog *UsagePriceCatalog) (Summary, error) {
	var result Summary
	err := rereadTree(func(_ int) (err error) {
		result, err = s.readSummaryRange(ctx, from, to, catalog)
		return err
	})
	return result, err
}

func (s *Service) readSummaryRange(ctx context.Context, from, to time.Time, catalog *UsagePriceCatalog) (Summary, error) {
	now := s.now()
	read, err := s.openPricingRead(ctx, now)
	if err != nil {
		return Summary{}, err
	}
	defer read.tx.Rollback()
	summary := newUsageSummaryBuilder()
	var prices pricingReportFold
	var identities identityReportFold
	err = read.visit(ctx, InvocationPricingFilter{From: from, To: to}, func(event storedEvent, at time.Time) error {
		a, priced, err := read.price(event, at)
		if err != nil {
			return err
		}
		if err := legacyPricingError(priced); err != nil {
			return err
		}
		summary.add(event, a, priced.Legacy)
		prices.add(pricingContribution(priced))
		identities.add(priced)
		return nil
	})
	if err != nil {
		return Summary{}, err
	}
	out := summary.finish()
	out.OpenCodeHistory, err = read.openCodeHistoryCoverage(ctx, "")
	if err != nil {
		return Summary{}, err
	}
	out.Pricing = prices.result(read.rules.digest)
	out.MappedModels, out.UnpricedModels = identities.result()
	return out, read.commitUsageReport(ctx, now, catalog)
}

func (s *Service) EarliestEventAt(ctx context.Context) (*time.Time, error) {
	var raw sql.NullString
	if err := s.Store.DB.QueryRowContext(ctx, `SELECT MIN(event_at) FROM usage_events`).Scan(&raw); err != nil {
		return nil, err
	}
	if !raw.Valid {
		return nil, nil
	}
	at, err := time.Parse(time.RFC3339Nano, raw.String)
	if err != nil {
		return nil, err
	}
	return &at, nil
}

type statsAccumulator struct {
	pricing                                                     pricingReportFold
	tokens, input, output, cachedRead, cacheWrite, cacheWrite1h int64
	events, priced, unpriced                                    int64
	// wrapperEvents is only counted on the provider dimension, where the
	// route is reported metadata; every other dimension leaves it zero.
	wrapperEvents                     int64
	base, provider                    *big.Rat
	catalogComplete, providerComplete bool
	sessions                          map[string]struct{}
	missing                           map[string]struct{}
}

type statsSessionAccumulator struct {
	*statsAccumulator
	models          map[string]struct{}
	firstAt, lastAt string
}

type statsModelActivityAccumulator struct {
	sessions                                  map[string]struct{}
	days                                      map[string]struct{}
	tools                                     map[string]int64
	firstAt, lastAt                           string
	calls, completed, failed, timed, duration int64
}

func newStatsModelActivityAccumulator() *statsModelActivityAccumulator {
	return &statsModelActivityAccumulator{sessions: map[string]struct{}{}, days: map[string]struct{}{}, tools: map[string]int64{}}
}

func (a *statsModelActivityAccumulator) observe(client, sessionID, at string, location *time.Location) error {
	parsed, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return err
	}
	canonical := parsed.UTC().Format(time.RFC3339Nano)
	a.sessions[client+"\x00"+sessionID] = struct{}{}
	a.days[parsed.In(location).Format("2006-01-02")] = struct{}{}
	if a.firstAt == "" || canonical < a.firstAt {
		a.firstAt = canonical
	}
	if canonical > a.lastAt {
		a.lastAt = canonical
	}
	return nil
}

func (a *statsModelActivityAccumulator) summary() StatsModelActivity {
	tools := make([]StatsToolCount, 0, len(a.tools))
	for name, calls := range a.tools {
		tools = append(tools, StatsToolCount{Name: name, Calls: calls})
	}
	sort.Slice(tools, func(i, j int) bool {
		if tools[i].Calls != tools[j].Calls {
			return tools[i].Calls > tools[j].Calls
		}
		return tools[i].Name < tools[j].Name
	})
	var average *int64
	if a.timed > 0 {
		value := a.duration / a.timed
		average = &value
	}
	return StatsModelActivity{ActiveSessions: int64(len(a.sessions)), ActiveDays: int64(len(a.days)), FirstAt: a.firstAt, LastAt: a.lastAt, ToolCalls: a.calls, CompletedCalls: a.completed, FailedCalls: a.failed, TotalDurationMS: a.duration, AverageDuration: average, Tools: tools}
}

func newStatsAccumulator() *statsAccumulator {
	return &statsAccumulator{base: new(big.Rat), provider: new(big.Rat), catalogComplete: true, providerComplete: true, sessions: map[string]struct{}{}, missing: map[string]struct{}{}}
}

func (a *statsAccumulator) add(event storedEvent, result Result) error {
	return a.addWithParsedCosts(event, result, nil, nil)
}

func (a *statsAccumulator) addWithParsedCosts(event storedEvent, result Result, base, providerCost *big.Rat) error {
	a.tokens += eventTokenTotal(event.Client, event.Tokens)
	a.input += event.Tokens["input_tokens"]
	a.output += event.Tokens["output_tokens"]
	if event.Client == "codex" {
		a.cachedRead += event.Tokens["cached_input_tokens"]
		a.cacheWrite += event.Tokens["cache_write_tokens"]
	} else if event.Client == openCodeUsageClient {
		a.cachedRead += event.Tokens["cache_read_tokens"]
		a.cacheWrite += event.Tokens["cache_write_tokens"]
	} else {
		a.cachedRead += event.Tokens["cache_read_tokens"]
		cacheWrite := event.Tokens["cache_write_5m_tokens"] + event.Tokens["cache_write_1h_tokens"]
		if cacheWrite == 0 {
			cacheWrite = event.Tokens["cache_creation_tokens"]
		}
		a.cacheWrite += cacheWrite
		a.cacheWrite1h += event.Tokens["cache_write_1h_tokens"]
	}
	a.events++
	if !event.treeCounted {
		a.sessions[event.Client+"\x00"+event.SessionID] = struct{}{}
	} else if event.treeRoot != "" {
		a.sessions[event.Client+"\x00"+event.treeRoot] = struct{}{}
	}
	for _, component := range result.Unpriced {
		a.missing[component] = struct{}{}
	}
	var err error
	if base == nil {
		base, err = decimal(result.KnownCatalogBaseCost)
	}
	if err != nil {
		return err
	}
	if providerCost == nil {
		providerCost, err = decimal(result.KnownProviderCost)
	}
	if err != nil {
		return err
	}
	a.base.Add(a.base, base)
	a.provider.Add(a.provider, providerCost)
	if result.ProviderCost == nil {
		a.providerComplete = false
	}
	if result.CatalogBaseCost == nil {
		a.catalogComplete = false
		a.unpriced++
		return nil
	}
	a.priced++
	return nil
}

func eventTokenTotal(client string, tokens map[string]int64) int64 {
	if client == "codex" {
		return tokens["input_tokens"] + tokens["output_tokens"]
	}
	if client == openCodeUsageClient {
		return tokens["input_tokens"] + tokens["output_tokens"] + tokens["cache_read_tokens"] + tokens["cache_write_tokens"]
	}
	cacheWrite := tokens["cache_write_5m_tokens"] + tokens["cache_write_1h_tokens"]
	if cacheWrite == 0 {
		cacheWrite = tokens["cache_creation_tokens"]
	}
	return tokens["input_tokens"] + tokens["output_tokens"] + tokens["cache_read_tokens"] + cacheWrite
}

func statsCoverage(priced, unpriced int64) string {
	total := priced + unpriced
	if total == 0 {
		return "0.00"
	}
	return new(big.Rat).Mul(big.NewRat(priced, total), big.NewRat(100, 1)).FloatString(2)
}

func resultAmounts(result Result) (*big.Rat, *big.Rat, error) {
	base, err := decimal(result.KnownCatalogBaseCost)
	if err != nil {
		return nil, nil, err
	}
	if result.KnownProviderCost == result.KnownCatalogBaseCost {
		return base, base, nil
	}
	provider, err := decimal(result.KnownProviderCost)
	return base, provider, err
}

func statsCost(value *statsAccumulator) (*string, string) {
	known := money(value.provider)
	if !value.providerComplete {
		return nil, known
	}
	complete := known
	return &complete, known
}

func statsMetricValue(metric string, value *statsAccumulator) string {
	switch metric {
	case "cost":
		return money(value.provider)
	case "sessions":
		return strconv.Itoa(len(value.sessions))
	default:
		return strconv.FormatInt(value.tokens, 10)
	}
}

func statsMetricValues(metric string, value *statsAccumulator) (*string, string) {
	known := statsMetricValue(metric, value)
	if metric == "cost" && !value.providerComplete {
		return nil, known
	}
	complete := known
	return &complete, known
}

func bucketStart(at time.Time, group string, location *time.Location) time.Time {
	local := at.In(location)
	switch group {
	case "hour":
		elapsed := time.Duration(local.Minute())*time.Minute + time.Duration(local.Second())*time.Second + time.Duration(local.Nanosecond())
		return local.Add(-elapsed)
	case "week":
		day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)
		offset := (int(day.Weekday()) + 6) % 7
		return day.AddDate(0, 0, -offset)
	case "month":
		return time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, location)
	default:
		return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)
	}
}

func nextBucket(at time.Time, group string) time.Time {
	switch group {
	case "hour":
		return at.Add(time.Hour)
	case "week":
		return at.AddDate(0, 0, 7)
	case "month":
		return at.AddDate(0, 1, 0)
	default:
		return at.AddDate(0, 0, 1)
	}
}

func statsMetricRat(metric string, value *statsAccumulator) *big.Rat {
	switch metric {
	case "cost":
		return new(big.Rat).Set(value.provider)
	case "sessions":
		return big.NewRat(int64(len(value.sessions)), 1)
	default:
		return big.NewRat(value.tokens, 1)
	}
}

func statsKnownMetricRat(value string) *big.Rat {
	parsed, err := decimal(value)
	if err != nil {
		return new(big.Rat)
	}
	return parsed
}

func statsDimension(name, client, metric string, value *statsAccumulator, total *big.Rat, totalComplete bool) StatsDimension {
	cost, known := statsCost(value)
	knownShare := "0.00"
	metricValue := statsMetricRat(metric, value)
	if total.Sign() > 0 {
		knownShare = new(big.Rat).Mul(new(big.Rat).Quo(metricValue, total), big.NewRat(100, 1)).FloatString(2)
	}
	metricComplete, metricKnown := statsMetricValues(metric, value)
	var share *string
	if metric != "cost" || value.providerComplete && totalComplete {
		value := knownShare
		share = &value
	}
	clientName := client
	if clientName == "" {
		clientName = name
	}
	logicalInput := value.input
	var cacheHitRate *string
	if clientName == "codex" {
		cacheHitRate = percentPointer(value.cachedRead, value.input)
	} else if clientName == "claude" || clientName == ingest.Antigravity || clientName == openCodeUsageClient {
		logicalInput += value.cachedRead + value.cacheWrite
		cacheHitRate = percentPointer(value.cachedRead, logicalInput)
	}
	return StatsDimension{Name: name, Client: client, Tokens: value.tokens, InputTokens: value.input, OutputTokens: value.output, CachedReadTokens: value.cachedRead, CacheWriteTokens: value.cacheWrite, LogicalInputTokens: logicalInput, CacheHitRate: cacheHitRate, Sessions: int64(len(value.sessions)), Events: value.events, ProviderCost: cost, KnownProviderCost: known, MetricValue: metricComplete, KnownMetricValue: metricKnown, Share: share, KnownShare: knownShare, Coverage: statsCoverage(value.priced, value.unpriced), WrapperEvents: value.wrapperEvents}
}

func percentPointer(numerator, denominator int64) *string {
	value := "0.00"
	if denominator > 0 {
		value = new(big.Rat).Mul(big.NewRat(numerator, denominator), big.NewRat(100, 1)).FloatString(2)
	}
	return &value
}

type readPriceRow struct {
	model, sourceURL string
	commit, digest   string
	activation       time.Time
	catalogEffective time.Time
	modelEffective   time.Time
	order            priceLayerOrder
	price            modelPrice
}

type readSessionRoute struct {
	id         int64
	observedAt time.Time
	provider   string
	multiplier string
	viaWrapper bool
	hookEvent  string
}

type sessionRouteMatch struct {
	route      readSessionRoute
	prior      readSessionRoute
	priorFound bool
	routes     []readSessionRoute
}

type readPriceResolver struct {
	timeline store.ProviderTimeline
	routes   map[string][]readSessionRoute
	billing  billingCatalog
}

type priceRowsQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func loadReadPriceRows(ctx context.Context, db priceRowsQueryer, timeline store.ProviderTimeline) (readPriceResolver, error) {
	resolver := readPriceResolver{timeline: timeline, routes: map[string][]readSessionRoute{}}
	routeRows, err := db.QueryContext(ctx, `SELECT id,client,session_id,observed_at,provider,multiplier,via_wrapper,hook_event FROM usage_session_routes ORDER BY client,session_id,id`)
	if err != nil {
		return readPriceResolver{}, err
	}
	for routeRows.Next() {
		var client, sessionID, observedText string
		var route readSessionRoute
		if err := routeRows.Scan(&route.id, &client, &sessionID, &observedText, &route.provider, &route.multiplier, &route.viaWrapper, &route.hookEvent); err != nil {
			routeRows.Close()
			return readPriceResolver{}, err
		}
		route.observedAt, err = time.Parse(time.RFC3339Nano, observedText)
		if err != nil {
			routeRows.Close()
			return readPriceResolver{}, err
		}
		key := client + "\x00" + sessionID
		resolver.routes[key] = append(resolver.routes[key], route)
	}
	if err := routeRows.Err(); err != nil {
		routeRows.Close()
		return readPriceResolver{}, err
	}
	if err := routeRows.Close(); err != nil {
		return readPriceResolver{}, err
	}
	for key, routes := range resolver.routes {
		sortSessionRoutes(routes)
		resolver.routes[key] = routes
	}
	billingRows, err := loadCatalogRows(ctx, db)
	if err != nil {
		return readPriceResolver{}, err
	}
	resolver.billing, err = billingWithCompiled(billingRows)
	if err != nil {
		return readPriceResolver{}, err
	}
	return resolver, nil
}

func normalizePriceModel(model string) string {
	if vendor, name, ok := strings.Cut(model, "/"); ok && ValidModelProvider(vendor) {
		model = name
	}
	for _, suffix := range []string{"[1m]", "[200k]", "[500k]"} {
		model = strings.TrimSuffix(model, suffix)
	}
	if strings.HasPrefix(model, "claude-") {
		return strings.ReplaceAll(model, ".", "-")
	}
	return model
}

func sortSessionRoutes(routes []readSessionRoute) {
	sort.Slice(routes, func(i, j int) bool {
		if routes[i].observedAt.Equal(routes[j].observedAt) {
			return routes[i].id < routes[j].id
		}
		return routes[i].observedAt.Before(routes[j].observedAt)
	})
}

func positionedSessionRoute(routes []readSessionRoute, at time.Time) (sessionRouteMatch, bool) {
	index := sort.Search(len(routes), func(i int) bool { return routes[i].observedAt.After(at) })
	if index == 0 {
		return sessionRouteMatch{}, false
	}
	match := sessionRouteMatch{route: routes[index-1], routes: routes[:index]}
	if index > 1 {
		match.prior, match.priorFound = routes[index-2], true
	}
	return match, true
}

func (r readPriceResolver) sessionRouteAt(client, sessionID string, at time.Time) (sessionRouteMatch, bool) {
	return positionedSessionRoute(r.routes[client+"\x00"+sessionID], at)
}

func runtimeProviderName(value string) string {
	if value == "" {
		return "unknown"
	}
	return value
}

func runtimeProviderAt(timeline store.ProviderTimeline, client string, atValue sql.NullString) (string, error) {
	if !atValue.Valid || atValue.String == "" {
		return "unknown", nil
	}
	at, err := time.Parse(time.RFC3339Nano, atValue.String)
	if err != nil {
		return "", err
	}
	snapshot, err := timeline.SnapshotAt(client, at)
	if errors.Is(err, sql.ErrNoRows) {
		return "unknown", nil
	}
	if err != nil {
		return "", err
	}
	return runtimeProviderName(snapshot.Name), nil
}

// runtimeRouteWasWrapped reports whether the selection in effect at atValue
// routed provider through its wrapper. The route is reported metadata, never
// part of the key an event is grouped or filtered by, so this answer only ever
// adds a count to a row that already exists.
//
// It is asked at the instant the event's provider was pinned — the run start
// for an exact run-bound event, whose run records a provider but no route — so
// the route and the provider always come from the same moment. When the
// snapshot at that instant names a different provider than the event is
// attributed to, the route is left unreported rather than guessed: an
// unreported route is recoverable, a route attributed to the wrong provider is
// not. An estimated event needs no second lookup at all; its route comes from
// the same snapshot that already decided its provider.
func runtimeRouteWasWrapped(timeline store.ProviderTimeline, client, provider string, atValue sql.NullString) bool {
	if provider == "" || provider == "unknown" || !atValue.Valid || atValue.String == "" {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, atValue.String)
	if err != nil {
		return false
	}
	snapshot, err := timeline.SnapshotAt(client, at)
	if err != nil {
		return false
	}
	return runtimeProviderName(snapshot.Name) == provider && snapshot.ViaWrapper
}

// sessionSpan bounds the session an event belongs to. processObserved reports
// whether the opening bound is the process start itself rather than the first
// billable event, which is what decides if the span may be read as the interval
// the process actually ran in.
func sessionSpan(event storedEvent) (start, end time.Time, startKnown, processObserved bool, err error) {
	eventAt, err := time.Parse(time.RFC3339Nano, event.EventAt)
	if err != nil {
		return time.Time{}, time.Time{}, false, false, err
	}
	start, end = eventAt, eventAt
	if event.sessionStart.Valid && event.sessionStart.String != "" {
		start, err = time.Parse(time.RFC3339Nano, event.sessionStart.String)
		if err != nil {
			return time.Time{}, time.Time{}, false, false, err
		}
		startKnown = true
	}
	// The process start opens the span whenever it is the earlier of the two.
	// Taking the earlier one keeps it a lower bound, so a transcript rewritten
	// before it was ever scanned — its opening records already gone, leaving a
	// value later than first_at — narrows nothing and is simply ignored.
	if startKnown && event.processStart.Valid && event.processStart.String != "" {
		processStart, parseErr := time.Parse(time.RFC3339Nano, event.processStart.String)
		if parseErr != nil {
			return time.Time{}, time.Time{}, false, false, parseErr
		}
		if processStart.Before(start) {
			start = processStart
			processObserved = true
		}
	}
	if event.sessionEnd.Valid && event.sessionEnd.String != "" {
		sessionEnd, parseErr := time.Parse(time.RFC3339Nano, event.sessionEnd.String)
		if parseErr != nil {
			return time.Time{}, time.Time{}, false, false, parseErr
		}
		if sessionEnd.After(end) {
			end = sessionEnd
		}
	}
	return start, end, startKnown, processObserved, nil
}

const (
	attributionReasonExactRun         = "exact_run"
	attributionReasonEffectiveRoute   = "effective_route"
	attributionReasonAmbiguousRoute   = "ambiguous_route"
	attributionReasonTimelineSnapshot = "timeline_snapshot"
	attributionReasonBeforeAdoption   = "before_adoption"
	attributionReasonCoverageGap      = "coverage_gap"
)

func attributionReasons() [6]string {
	return [6]string{
		attributionReasonExactRun,
		attributionReasonEffectiveRoute,
		attributionReasonAmbiguousRoute,
		attributionReasonTimelineSnapshot,
		attributionReasonBeforeAdoption,
		attributionReasonCoverageGap,
	}
}

type resolvedSessionAttribution struct {
	provider      string
	multiplier    string
	quality       string
	reason        string
	viaWrapper    bool
	spendEligible bool
}

type sessionRouteLookup func(client, sessionID string, at time.Time) (sessionRouteMatch, bool, error)
type providerSnapshotLookup func(client string, at time.Time) (store.ProviderSnapshot, error)
type providerTimelineCoverageLookup func(client string, at time.Time) (bool, error)
type providerTimelineSnapshotsLookup func(client string, start, end time.Time) ([]store.ProviderSnapshot, error)

func routeQuality(client string, route readSessionRoute, prior, current store.ProviderSnapshot, priorFound, priorCredentialFound, currentFound bool) string {
	if runtimeProviderName(route.provider) == "unknown" {
		return "estimated"
	}
	switch route.hookEvent {
	case "SessionStart":
		return "exact"
	case "ConfigChange":
		// Codex applies configuration only when a process starts, so a
		// mid-session ConfigChange can never be an adopted route boundary.
		if client != "claude" || !priorFound || runtimeProviderName(prior.Name) == "unknown" {
			return "estimated"
		}
		if route.provider == prior.Name && route.multiplier == prior.Multiplier && route.viaWrapper == prior.ViaWrapper {
			return "exact"
		}
		if !priorCredentialFound || !currentFound || runtimeProviderName(current.Name) != route.provider {
			return "estimated"
		}
		// A resolved no-key to first-key transition advances to the route;
		// keyed rotation and removal retain the resolved prior route. Both
		// outcomes determine the effective provider and multiplier exactly.
		return "exact"
	default:
		return "estimated"
	}
}

// earlierSessionStart merges two observations of the same session's start by
// time, not by text. A value carried over from before a rewrite and one just
// read can differ in fractional digits, and comparing those as strings picks the
// wrong one inside a shared second.
func earlierSessionStart(left, right string) string {
	if left == "" {
		return right
	}
	if right == "" {
		return left
	}
	leftAt, leftErr := time.Parse(time.RFC3339Nano, left)
	rightAt, rightErr := time.Parse(time.RFC3339Nano, right)
	if leftErr != nil {
		return right
	}
	if rightErr != nil {
		return left
	}
	if leftAt.Before(rightAt) {
		return left
	}
	return right
}

// lastLiveAnchor returns the latest transition a running Claude process would
// have adopted. Such a transition is a synchronisation point: whenever the
// process started before it, it was re-authenticated there, so every possible
// start collapses onto the same provider and the history in front of it stops
// mattering. It is what makes a session determinable when its own start is not
// observed.
//
// Only a transition with both sides recorded qualifies. The timeline's own first
// snapshot does not: nothing says what the machine was configured with before
// AgentDeck first saw it, so a process that started earlier may still be holding
// that, and a first entry which is itself a rotation is evidence something
// preceded it. With no qualifying anchor the span is not determinable and the
// caller stays inferred.
// The anchor must hold against every start the evidence leaves open, so it
// cannot be found by comparing two adjacent timeline entries: writing a key is
// only picked up by a process that holds none, and once any keyed state exists
// in the history a process may be carrying it — precisely because the change
// that removed it was one no running process adopts. The transition safe against
// all of them is the first credential ever recorded, reached while everything
// before it was keyless.
//
// Whether the very first entry qualifies is a question about the state that
// preceded the timeline, and the two ways of not knowing are not the same.
//
// PriorKeyed false is recorded proof the client held nothing, so the write
// re-authenticated whatever was running. PriorKeyed true is recorded proof it
// held something AgentDeck never managed, and that is a live possibility rather
// than a hypothetical — on a store whose timeline is days old, a process from
// before it is an ordinary process — so that entry does not anchor.
//
// Unrecorded is the third case, and it is decided rather than derived: it would
// require a process older than the entire provider timeline to still be running
// and billing. Treating that as open would leave no reachable anchor on any
// store predating this column, which is every existing one, and an `exact` tier
// that no history can ever reach is not a tier. Such a selection therefore
// anchors, and the assumption is recorded in the fix record instead of being
// paid for in permanent fail-closed.
func firstKeyAnchor(timeline []store.ProviderSnapshot) (store.ProviderSnapshot, int, bool) {
	for index, snapshot := range timeline {
		if snapshot.Credential == "" {
			continue
		}
		if index == 0 && snapshot.PriorKeyed.Valid && snapshot.PriorKeyed.Bool {
			return store.ProviderSnapshot{}, 0, false
		}
		return snapshot, index, true
	}
	return store.ProviderSnapshot{}, 0, false
}

func sameRuntimeAttribution(left, right store.ProviderSnapshot) bool {
	return runtimeProviderName(left.Name) == runtimeProviderName(right.Name) &&
		left.Multiplier == right.Multiplier && left.ViaWrapper == right.ViaWrapper
}

// timelineSnapshotAttribution decides what a session without a route was billing
// at, and whether that is determinable. A session adopts the provider it started
// under and keeps it until something the process actually acts on changes it, so
// a span with no change is exact for both clients — the reading is fixed by the
// start, not by whatever the file names later.
//
// Claude has one transition a running process does adopt: writing its first
// credential while it holds none re-authenticates it mid-session. Rotating a
// key, removing one, or editing an endpoint does not, so those leave the process
// on what it already presented. That is why Claude resolves at least as much as
// Codex here rather than less, and it returns the effective snapshot because a
// live transition moves the provider the event must be priced at.
//
// A change the process does not adopt is only determinable while nothing could
// have restarted across it. A restart writes a route, and this path has none, so
// the span stops being determinable there.
func timelineSnapshotAttribution(client string, initial store.ProviderSnapshot, changes []store.ProviderSnapshot) (string, store.ProviderSnapshot) {
	switch client {
	case "codex":
		for _, change := range changes {
			if !sameRuntimeAttribution(initial, change) {
				return "estimated", initial
			}
		}
		return "exact", initial
	case "claude":
		effective := initial
		for _, change := range changes {
			if !configChangeRetainsPrior(effective, change) {
				effective = change
				continue
			}
			if sameRuntimeAttribution(effective, change) {
				continue
			}
			return "estimated", effective
		}
		return "exact", effective
	default:
		return "estimated", initial
	}
}

func resolvedRouteSnapshot(route readSessionRoute) store.ProviderSnapshot {
	return store.ProviderSnapshot{
		Name:       runtimeProviderName(route.provider),
		Multiplier: route.multiplier,
		ViaWrapper: route.viaWrapper,
		SelectedAt: route.observedAt,
	}
}

func snapshotCredential(snapshotAt providerSnapshotLookup, client string, route readSessionRoute) (store.ProviderSnapshot, bool, error) {
	snapshot, err := snapshotAt(client, route.observedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return store.ProviderSnapshot{}, false, nil
	}
	if err != nil {
		return store.ProviderSnapshot{}, false, err
	}
	if runtimeProviderName(snapshot.Name) != runtimeProviderName(route.provider) {
		return store.ProviderSnapshot{}, false, nil
	}
	return snapshot, true, nil
}

func configChangeRetainsPrior(prior, current store.ProviderSnapshot) bool {
	return !(prior.Credential == "" && current.Credential != "")
}

func resolvePositionedRoutes(client string, routes []readSessionRoute, sessionStart time.Time, sessionStartKnown bool, snapshotAt providerSnapshotLookup) (resolvedSessionAttribution, error) {
	result := resolvedSessionAttribution{provider: "unknown", multiplier: "1", quality: "unattributed"}
	effective := store.ProviderSnapshot{}
	effectiveFound, effectiveCredentialFound := false, false

	for _, route := range routes {
		if route.hookEvent == "SessionStart" {
			effective = resolvedRouteSnapshot(route)
			effectiveFound, effectiveCredentialFound = true, false
			result = resolvedSessionAttribution{
				provider: runtimeProviderName(effective.Name), multiplier: effective.Multiplier,
				quality: "exact", reason: attributionReasonEffectiveRoute,
				viaWrapper: effective.ViaWrapper, spendEligible: runtimeProviderName(effective.Name) != "unknown",
			}
			continue
		}

		prior, priorFound, priorCredentialFound := effective, effectiveFound, effectiveCredentialFound
		if priorFound && !priorCredentialFound {
			credentialRoute := readSessionRoute{provider: prior.Name, observedAt: prior.SelectedAt}
			credentialSnapshot, credentialFound, credentialErr := snapshotCredential(snapshotAt, client, credentialRoute)
			if credentialErr != nil {
				return resolvedSessionAttribution{}, credentialErr
			}
			if credentialFound {
				prior.Credential = credentialSnapshot.Credential
				priorCredentialFound = true
			}
		}

		current, currentFound, currentErr := snapshotCredential(snapshotAt, client, route)
		if currentErr != nil {
			return resolvedSessionAttribution{}, currentErr
		}
		if !priorFound && sessionStartKnown {
			sessionSnapshot, snapshotErr := snapshotAt(client, sessionStart)
			if snapshotErr == nil {
				routeBeforeStart := route.observedAt.Before(sessionStart)
				matchesRoute := runtimeProviderName(sessionSnapshot.Name) == runtimeProviderName(route.provider) && sessionSnapshot.Multiplier == route.multiplier && sessionSnapshot.ViaWrapper == route.viaWrapper
				if !routeBeforeStart || matchesRoute {
					prior, priorFound, priorCredentialFound = sessionSnapshot, true, true
				}
			} else if !errors.Is(snapshotErr, sql.ErrNoRows) {
				return resolvedSessionAttribution{}, snapshotErr
			}
		}

		quality := routeQuality(client, route, prior, current, priorFound, priorCredentialFound, currentFound)
		selected := resolvedRouteSnapshot(route)
		selectedCredentialFound := false
		if currentFound {
			selected.Credential = current.Credential
			selectedCredentialFound = true
		}
		if quality == "exact" && priorCredentialFound && currentFound && configChangeRetainsPrior(prior, current) {
			selected = prior
			selectedCredentialFound = true
		}
		reason := attributionReasonAmbiguousRoute
		if quality == "exact" {
			reason = attributionReasonEffectiveRoute
			effective, effectiveFound, effectiveCredentialFound = selected, true, selectedCredentialFound
		} else {
			effective, effectiveFound, effectiveCredentialFound = store.ProviderSnapshot{}, false, false
		}
		result = resolvedSessionAttribution{
			provider: runtimeProviderName(selected.Name), multiplier: selected.Multiplier,
			quality: quality, reason: reason,
			viaWrapper: selected.ViaWrapper, spendEligible: runtimeProviderName(selected.Name) != "unknown",
		}
	}
	return result, nil
}

// resolveSessionAttribution owns the shared time-positioning policy for both
// pricing paths. Effective session routes are positioned at the event time;
// the provider timeline fallback starts at the logical session start and uses
// later effective transitions only to decide whether that starting snapshot is
// still determinable. Route quality is derived from whether the positioned
// boundary took effect; the persisted quality column is legacy capture data.
func resolveSessionAttribution(event storedEvent, routeAt sessionRouteLookup, snapshotAt providerSnapshotLookup, timelineCovers providerTimelineCoverageLookup, snapshotsBetween providerTimelineSnapshotsLookup) (resolvedSessionAttribution, error) {
	result := resolvedSessionAttribution{
		provider: "unknown", multiplier: "1", quality: "unattributed",
	}
	eventAt, err := time.Parse(time.RFC3339Nano, event.EventAt)
	if err != nil {
		return resolvedSessionAttribution{}, err
	}
	startAt, endAt, startKnown, processObserved, err := sessionSpan(event)
	if err != nil {
		return resolvedSessionAttribution{}, err
	}
	if match, found, routeErr := routeAt(event.Client, event.SessionID, eventAt); routeErr != nil {
		return resolvedSessionAttribution{}, routeErr
	} else if found {
		routes := match.routes
		if len(routes) == 0 {
			routes = []readSessionRoute{match.route}
		}
		return resolvePositionedRoutes(event.Client, routes, startAt, startKnown, snapshotAt)
	}

	snapshot, err := snapshotAt(event.Client, startAt)
	if errors.Is(err, sql.ErrNoRows) {
		covered, coverageErr := timelineCovers(event.Client, startAt)
		if coverageErr != nil {
			return resolvedSessionAttribution{}, coverageErr
		}
		result.reason = attributionReasonBeforeAdoption
		if covered {
			result.reason = attributionReasonCoverageGap
		}
		return result, nil
	}
	if err != nil {
		return resolvedSessionAttribution{}, err
	}
	result.provider = runtimeProviderName(snapshot.Name)
	result.multiplier = snapshot.Multiplier
	if !startKnown {
		result.quality = "estimated"
		result.reason = attributionReasonTimelineSnapshot
		result.viaWrapper = result.provider != "unknown" && snapshot.ViaWrapper
		result.spendEligible = result.provider != "unknown"
		return result, nil
	}
	// Claude walks only as far as the event being priced, because a live
	// transition after it cannot have changed what this event billed at. Codex
	// keeps the whole session span it already used: it adopts nothing live, so
	// the two ends agree, and narrowing it would be an unrelated change.
	spanEnd := endAt
	if event.Client == "claude" {
		spanEnd = eventAt
	}
	// walkStart is where the process is known to have been. With an observed
	// process start that is the start itself. Without one — a transcript
	// rewritten before it was ever scanned, or a session stored before this was
	// captured — first_at only bounds the process from the wrong side, so the
	// walk falls back to the last transition a running process would have
	// adopted, which every earlier start collapses onto.
	walkFrom := snapshot
	var changes []store.ProviderSnapshot
	if event.Client == "claude" && !processObserved {
		timeline, timelineErr := snapshotsBetween(event.Client, time.Time{}, spanEnd)
		if timelineErr != nil {
			return resolvedSessionAttribution{}, timelineErr
		}
		anchor, index, anchored := firstKeyAnchor(timeline)
		if !anchored {
			result.quality = "estimated"
			result.reason = attributionReasonTimelineSnapshot
			result.viaWrapper = result.provider != "unknown" && snapshot.ViaWrapper
			result.spendEligible = result.provider != "unknown"
			return result, nil
		}
		walkFrom, changes = anchor, timeline[index+1:]
	} else {
		var changesErr error
		if changes, changesErr = snapshotsBetween(event.Client, startAt, spanEnd); changesErr != nil {
			return resolvedSessionAttribution{}, changesErr
		}
	}
	quality, effective := timelineSnapshotAttribution(event.Client, walkFrom, changes)
	result.quality = quality
	result.provider = runtimeProviderName(effective.Name)
	result.multiplier = effective.Multiplier
	result.reason = attributionReasonTimelineSnapshot
	result.viaWrapper = result.provider != "unknown" && effective.ViaWrapper
	result.spendEligible = result.provider != "unknown"
	return result, nil
}

// eventAttribution is everything one pass over the provider timeline decides
// about an event. Keeping the route here rather than resolving it again at the
// aggregation site is what holds the aggregation to a single SnapshotAt per
// event: an estimated event reuses the snapshot that chose its provider, and
// an exact one spends its single lookup at the run start.
type eventAttribution struct {
	multiplier    string
	quality       string
	reason        string
	provider      string
	viaWrapper    bool
	spendEligible bool
}

func exactRunRoute(event storedEvent) (provider, multiplier string, err error) {
	if !event.runMultiplier.Valid {
		return "", "", errors.New("exact usage run has no multiplier")
	}
	if !event.runProvider.Valid || runtimeProviderName(event.runProvider.String) == "unknown" {
		return "", "", errors.New("exact usage run has no provider")
	}
	return runtimeProviderName(event.runProvider.String), event.runMultiplier.String, nil
}

func (r readPriceResolver) priceForEvent(event storedEvent) (eventAttribution, error) {
	if event.Client == openCodeUsageClient {
		return unattributedPricingRoute(), nil
	}
	if event.Facts != nil && event.Facts.codexResponse != nil && event.Facts.codexResponse.Scope != codexExecution {
		// The identified requester anchors a subtotal. It does not identify
		// the execution channel of a forwarded response.
		return unattributedPricingRoute(), nil
	}
	attribution := unattributedPricingRoute()
	if event.Client == ingest.Antigravity {
		return antigravityOfficialRoute(), nil
	}
	if event.runID.Valid && event.runExact.Valid && event.runExact.Int64 == 1 {
		provider, multiplier, routeErr := exactRunRoute(event)
		if routeErr != nil {
			return eventAttribution{}, routeErr
		}
		attribution.quality, attribution.reason, attribution.multiplier, attribution.provider = "exact", attributionReasonExactRun, multiplier, provider
		attribution.viaWrapper = runtimeRouteWasWrapped(r.timeline, event.Client, attribution.provider, event.runStart)
		attribution.spendEligible = true
	} else {
		resolved, resolveErr := resolveSessionAttribution(
			event,
			func(client, sessionID string, at time.Time) (sessionRouteMatch, bool, error) {
				match, found := r.sessionRouteAt(client, sessionID, at)
				return match, found, nil
			},
			r.timeline.SnapshotAt,
			func(client string, at time.Time) (bool, error) { return r.timeline.HasClientAt(client, at), nil },
			r.timeline.SnapshotsBetween,
		)
		if resolveErr != nil {
			return eventAttribution{}, resolveErr
		}
		attribution.provider = resolved.provider
		attribution.multiplier = resolved.multiplier
		attribution.quality = resolved.quality
		attribution.reason = resolved.reason
		attribution.viaWrapper = resolved.viaWrapper
		attribution.spendEligible = resolved.spendEligible
	}
	return attribution, nil
}

// Stats follows a serving vector that moves under its tree capture, at most
// MaxTreeReadRetries times; the scan of an attempt starts only once its
// capture is verified.
func (s *Service) Stats(ctx context.Context, options StatsOptions) (StatsReport, error) {
	return s.stats(ctx, options, nil)
}

// StatsWithPriceCatalog includes freshness from the same successful pricing
// snapshot as the report, including when the tree read needs to be retried.
func (s *Service) StatsWithPriceCatalog(ctx context.Context, options StatsOptions) (StatsReport, UsagePriceCatalog, error) {
	var catalog UsagePriceCatalog
	report, err := s.stats(ctx, options, &catalog)
	return report, catalog, err
}

func (s *Service) stats(ctx context.Context, options StatsOptions, catalog *UsagePriceCatalog) (StatsReport, error) {
	var report StatsReport
	err := rereadTree(func(attempt int) (err error) {
		report, err = s.readStats(ctx, options, attempt, catalog)
		return err
	})
	return report, err
}

func (s *Service) readStats(ctx context.Context, options StatsOptions, attempt int, catalog *UsagePriceCatalog) (StatsReport, error) {
	location := options.Location
	if location == nil {
		location = time.Local
	}
	if !options.From.Before(options.To) {
		return StatsReport{}, errors.New("usage stats range must have from before to")
	}
	if options.GroupBy != "hour" && options.GroupBy != "day" && options.GroupBy != "week" && options.GroupBy != "month" {
		return StatsReport{}, fmt.Errorf("invalid usage stats group-by %q", options.GroupBy)
	}
	if options.Metric != "tokens" && options.Metric != "cost" && options.Metric != "sessions" {
		return StatsReport{}, fmt.Errorf("invalid usage stats metric %q", options.Metric)
	}
	now := s.now()
	read, err := s.openPricingRead(ctx, now)
	if err != nil {
		return StatsReport{}, err
	}
	defer read.tx.Rollback()
	var graph usageTreeRead
	if options.Client == "" || options.Client == "codex" {
		graph, err = s.readVerifiedTree(ctx, read, attempt, nil)
		if err != nil {
			return StatsReport{}, err
		}
	}
	ruleSet := read.rules.digest
	timeline := read.resolver.timeline
	total := newStatsAccumulator()
	var identities identityReportFold
	warnings := map[string]bool{}
	buckets := map[string]*statsAccumulator{}
	models := map[reportModelKey]*statsAccumulator{}
	clients := map[string]*statsAccumulator{}
	providers := map[string]*statsAccumulator{}
	sessions := map[string]*statsSessionAccumulator{}
	modelActivity := map[reportModelKey]*statsModelActivityAccumulator{}
	activity := map[[2]int]*statsAccumulator{}
	// An explicit OpenCode scope has no work signals. An All query with a
	// caller-supplied session selection still reports only that selection.
	filterSessions := options.Client != openCodeUsageClient
	err = read.visit(ctx, InvocationPricingFilter{From: options.From, To: options.To, Client: options.Client, occurrences: true}, func(event storedEvent, at time.Time) error {
		if filterSessions && !options.Sessions.Allows(event.Client, event.SessionID) {
			return nil
		}
		scope, measured, warning := codexEventScope(event)
		if !measured {
			if warning != "" {
				warnings[warning] = true
			}
			return nil
		}
		if options.Model != "" && event.Model != options.Model {
			return nil
		}
		attribution, err := read.resolver.priceForEvent(event)
		if err != nil {
			return err
		}
		runtimeProvider := attribution.provider
		if event.Client == openCodeUsageClient {
			runtimeProvider = event.ProviderID
			if options.Provider != "" && options.Client != openCodeUsageClient {
				return nil
			}
		}
		if options.Provider != "" && runtimeProvider != options.Provider {
			return nil
		}
		priced := read.rules.evaluateCatalog(read.resolver.billing, event, at, attribution, catalogAggregate)
		if err := legacyPricingError(priced); err != nil {
			return err
		}
		projection := pricingContribution(priced)
		identities.add(priced)
		result := aggregateAttributedResult(priced.Legacy, attribution)
		for _, warning := range result.Warnings {
			warnings[warning] = true
		}
		start := bucketStart(at, options.GroupBy, location)
		key := start.Format(time.RFC3339Nano)
		if buckets[key] == nil {
			buckets[key] = newStatsAccumulator()
		}
		modelKey := reportModelKey{event.Client, event.Model, event.ProviderID}
		if models[modelKey] == nil {
			models[modelKey] = newStatsAccumulator()
		}
		if clients[event.Client] == nil {
			clients[event.Client] = newStatsAccumulator()
		}
		providerKey := event.Client + "\x00" + runtimeProvider
		if providers[providerKey] == nil {
			providers[providerKey] = newStatsAccumulator()
		}
		if attribution.viaWrapper {
			providers[providerKey].wrapperEvents++
		}
		graph.countRoot(&event, warnings)
		sessionKey := event.Client + "\x00" + event.SessionID
		if scope == codexExecution && sessions[sessionKey] == nil {
			sessions[sessionKey] = &statsSessionAccumulator{statsAccumulator: newStatsAccumulator(), models: map[string]struct{}{}}
		}
		if event.Client != openCodeUsageClient && modelActivity[modelKey] == nil {
			modelActivity[modelKey] = newStatsModelActivityAccumulator()
		}
		local := at.In(location)
		activityKey := [2]int{(int(local.Weekday()) + 6) % 7, local.Hour()}
		if activity[activityKey] == nil {
			activity[activityKey] = newStatsAccumulator()
		}
		base, provider, err := resultAmounts(result)
		if err != nil {
			return err
		}
		for _, accumulator := range []*statsAccumulator{total, buckets[key], models[modelKey], clients[event.Client], providers[providerKey], activity[activityKey]} {
			if err = accumulator.addWithParsedCosts(event, result, base, provider); err != nil {
				return err
			}
			accumulator.pricing.add(projection)
		}
		if scope == codexExecution {
			own := sessions[sessionKey]
			if err = own.addWithParsedCosts(event, result, base, provider); err != nil {
				return err
			}
			own.pricing.add(projection)
			name := event.Model
			if event.Client == openCodeUsageClient {
				name = QualifiedOpenCodeModel(event.ProviderID, name)
			}
			own.models[name] = struct{}{}
			// The pricing visit is chronological, including fractional
			// seconds. RFC3339Nano's variable width is not lexical order.
			if own.firstAt == "" {
				own.firstAt = event.EventAt
			}
			own.lastAt = event.EventAt
			if detail := modelActivity[modelKey]; detail != nil {
				if err = detail.observe(event.Client, event.SessionID, event.EventAt, location); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return StatsReport{}, err
	}
	toolQuery := `SELECT t.client,t.session_id,t.model,t.tool_name,t.started_at,t.status,t.duration_ms,us.first_at FROM usage_tool_calls t LEFT JOIN usage_sessions us ON us.client=t.client AND us.session_id=t.session_id WHERE t.started_at>=? AND t.started_at<? AND t.client<>'opencode'`
	toolArgs := []any{options.From.UTC().Format(time.RFC3339Nano), options.To.UTC().Format(time.RFC3339Nano)}
	if options.Client != "" {
		toolQuery += ` AND t.client=?`
		toolArgs = append(toolArgs, options.Client)
	}
	if options.Model != "" {
		toolQuery += ` AND t.model=?`
		toolArgs = append(toolArgs, options.Model)
	}
	toolQuery += ` ORDER BY t.started_at,t.activity_key`
	toolRows, err := read.tx.QueryContext(ctx, toolQuery, toolArgs...)
	if err != nil {
		return StatsReport{}, err
	}
	for toolRows.Next() {
		var client, sessionID, model, tool, startedAt, status string
		var duration sql.NullInt64
		var sessionStart sql.NullString
		if err = toolRows.Scan(&client, &sessionID, &model, &tool, &startedAt, &status, &duration, &sessionStart); err != nil {
			toolRows.Close()
			return StatsReport{}, err
		}
		if model == "" || !options.Sessions.Allows(client, sessionID) {
			continue
		}
		if options.Provider != "" {
			// Unlike token events, tool calls have no run binding; use the session-start snapshot as a session-level approximation.
			provider, providerErr := runtimeProviderAt(timeline, client, sessionStart)
			if providerErr != nil {
				toolRows.Close()
				return StatsReport{}, providerErr
			}
			if provider != options.Provider {
				continue
			}
		}
		modelKey := reportModelKey{client: client, model: model}
		if models[modelKey] == nil {
			models[modelKey] = newStatsAccumulator()
		}
		if modelActivity[modelKey] == nil {
			modelActivity[modelKey] = newStatsModelActivityAccumulator()
		}
		value := modelActivity[modelKey]
		if err = value.observe(client, sessionID, startedAt, location); err != nil {
			toolRows.Close()
			return StatsReport{}, err
		}
		value.calls++
		value.tools[tool]++
		switch status {
		case "completed":
			value.completed++
		case "failed":
			value.failed++
		}
		if duration.Valid {
			value.timed++
			value.duration += duration.Int64
		}
	}
	if err = toolRows.Err(); err != nil {
		toolRows.Close()
		return StatsReport{}, err
	}
	if err = toolRows.Close(); err != nil {
		return StatsReport{}, err
	}
	timezone := options.Timezone
	if timezone == "" {
		timezone = location.String()
	}
	report := StatsReport{
		Range:    StatsRange{From: options.From.In(location).Format(time.RFC3339Nano), To: options.To.In(location).Format(time.RFC3339Nano)},
		Timezone: timezone, GroupBy: options.GroupBy, Metric: options.Metric,
		Warnings: []string{}, Buckets: []StatsBucket{}, Models: []StatsDimension{}, Clients: []StatsDimension{}, Providers: []StatsDimension{}, CacheSessions: []StatsCacheSession{}, Activity: []StatsActivity{}, ShowModelActivity: options.Activity,
		Coverage: StatsCoverage{PricedEvents: total.priced, UnpricedEvents: total.unpriced, TotalEvents: total.events, Percent: statsCoverage(total.priced, total.unpriced)},
	}
	report.OpenCodeHistory, err = read.openCodeHistoryCoverage(ctx, options.Client)
	if err != nil {
		return StatsReport{}, err
	}
	report.MappedModels, report.UnpricedModels = identities.result()
	completeProvider, _ := statsCost(total)
	knownBase := money(total.base)
	var completeBase *string
	if total.catalogComplete {
		value := knownBase
		completeBase = &value
	}
	zeroCost := "0.000000000"
	report.Totals = StatsTotals{Pricing: total.pricing.result(ruleSet), Tokens: total.tokens, InputTokens: total.input, OutputTokens: total.output, CachedReadTokens: total.cachedRead, CacheWriteTokens: total.cacheWrite, Sessions: int64(len(total.sessions)), Events: total.events, CatalogBaseCost: completeBase, ProviderCost: completeProvider, KnownCatalogBaseCost: knownBase, KnownProviderCost: money(total.provider), AverageTokens: "0.00", AverageCost: &zeroCost, KnownAverageCost: zeroCost}
	if len(total.sessions) > 0 {
		report.Totals.AverageTokens = new(big.Rat).Quo(big.NewRat(total.tokens, 1), big.NewRat(int64(len(total.sessions)), 1)).FloatString(2)
		report.Totals.KnownAverageCost = money(new(big.Rat).Quo(total.provider, big.NewRat(int64(len(total.sessions)), 1)))
		if total.providerComplete {
			value := report.Totals.KnownAverageCost
			report.Totals.AverageCost = &value
		} else {
			report.Totals.AverageCost = nil
		}
	}
	start := bucketStart(options.From, options.GroupBy, location)
	if start.Before(options.From) && options.GroupBy == "hour" {
		// Keep the first partial hour; its start is useful to chart consumers.
	}
	peakValue := new(big.Rat)
	for count := 0; start.Before(options.To); count++ {
		if count >= 10000 {
			return StatsReport{}, errors.New("usage stats range produces too many buckets")
		}
		end := nextBucket(start, options.GroupBy)
		value := buckets[start.Format(time.RFC3339Nano)]
		if value == nil {
			value = newStatsAccumulator()
		}
		cost, known := statsCost(value)
		metricComplete, metricKnown := statsMetricValues(options.Metric, value)
		bucket := StatsBucket{Pricing: value.pricing.result(ruleSet), Start: start.Format(time.RFC3339Nano), End: end.Format(time.RFC3339Nano), Tokens: value.tokens, InputTokens: value.input, OutputTokens: value.output, CachedReadTokens: value.cachedRead, CacheWriteTokens: value.cacheWrite, Sessions: int64(len(value.sessions)), Events: value.events, ProviderCost: cost, KnownProviderCost: known, MetricValue: metricComplete, KnownMetricValue: metricKnown, Coverage: statsCoverage(value.priced, value.unpriced)}
		report.Buckets = append(report.Buckets, bucket)
		candidate := statsMetricRat(options.Metric, value)
		if len(report.Buckets) == 1 || candidate.Cmp(peakValue) > 0 {
			peakValue.Set(candidate)
			report.Peak = StatsPeak{Start: bucket.Start, End: bucket.End, Value: bucket.MetricValue, KnownValue: bucket.KnownMetricValue, Coverage: bucket.Coverage}
		}
		if value.pricing.api.known > 0 && !value.pricing.api.conflict &&
			(report.APIPeak == nil || value.pricing.api.sum.Cmp(statsKnownMetricRat(report.APIPeak.KnownValue)) > 0) {
			amount := bucket.Pricing.APIEquivalent
			report.APIPeak = &StatsPeak{Start: bucket.Start, End: bucket.End, Value: amount.Amount, KnownValue: *amount.KnownAmount, Coverage: bucket.Coverage}
		}
		start = end
	}
	dimensionFor := func(name, client string, value *statsAccumulator) StatsDimension {
		dimension := statsDimension(name, client, options.Metric, value, statsMetricRat(options.Metric, total), total.providerComplete)
		dimension.Pricing = value.pricing.result(ruleSet)
		if costComparable(total.pricing.api, value.pricing.api) {
			dimension.APIShare = percentRat(&value.pricing.api.sum, &total.pricing.api.sum)
		}
		return dimension
	}
	for key, value := range models {
		dimension := dimensionFor(key.model, key.client, value)
		dimension.ProviderID = key.provider
		if modelActivity[key] != nil {
			summary := modelActivity[key].summary()
			dimension.Activity = &summary
		}
		report.Models = append(report.Models, dimension)
	}
	for name, value := range clients {
		report.Clients = append(report.Clients, dimensionFor(name, "", value))
	}
	for key, value := range providers {
		parts := strings.SplitN(key, "\x00", 2)
		report.Providers = append(report.Providers, dimensionFor(parts[1], parts[0], value))
	}
	for key, value := range sessions {
		if value.cachedRead == 0 && value.cacheWrite == 0 {
			continue
		}
		parts := strings.SplitN(key, "\x00", 2)
		models := make([]string, 0, len(value.models))
		for model := range value.models {
			models = append(models, model)
		}
		sort.Strings(models)
		logicalInput := value.input
		if parts[0] == "claude" || parts[0] == ingest.Antigravity || parts[0] == openCodeUsageClient {
			logicalInput += value.cachedRead + value.cacheWrite
		}
		detail := ""
		if parts[0] != openCodeUsageClient {
			detail = fmt.Sprintf("agentdeck session show %s --client %s --activity", parts[1], parts[0])
		}
		report.CacheSessions = append(report.CacheSessions, StatsCacheSession{Pricing: value.pricing.result(ruleSet), Client: parts[0], SessionID: parts[1], Models: models, InputTokens: value.input, OutputTokens: value.output, CachedReadTokens: value.cachedRead, CacheWriteTokens: value.cacheWrite, LogicalInputTokens: logicalInput, CacheHitRate: percentPointer(value.cachedRead, logicalInput), Events: value.events, FirstAt: value.firstAt, LastAt: value.lastAt, DetailCommand: detail})
	}
	sort.Slice(report.Models, func(i, j int) bool {
		left, right := statsReportOrder(report.Models[i], report.Models[j], options.Metric, report.Totals.Pricing)
		if comparison := left.Cmp(right); comparison != 0 {
			return comparison > 0
		}
		if report.Models[i].Client == report.Models[j].Client {
			if report.Models[i].Name == report.Models[j].Name {
				return report.Models[i].ProviderID < report.Models[j].ProviderID
			}
			return report.Models[i].Name < report.Models[j].Name
		}
		return report.Models[i].Client < report.Models[j].Client
	})
	sort.Slice(report.Providers, func(i, j int) bool {
		left, right := statsReportOrder(report.Providers[i], report.Providers[j], options.Metric, report.Totals.Pricing)
		if comparison := left.Cmp(right); comparison != 0 {
			return comparison > 0
		}
		if report.Providers[i].Client == report.Providers[j].Client {
			return report.Providers[i].Name < report.Providers[j].Name
		}
		return report.Providers[i].Client < report.Providers[j].Client
	})
	sort.Slice(report.Clients, func(i, j int) bool { return report.Clients[i].Name < report.Clients[j].Name })
	sort.Slice(report.CacheSessions, func(i, j int) bool {
		if report.CacheSessions[i].CachedReadTokens != report.CacheSessions[j].CachedReadTokens {
			return report.CacheSessions[i].CachedReadTokens > report.CacheSessions[j].CachedReadTokens
		}
		if report.CacheSessions[i].LogicalInputTokens != report.CacheSessions[j].LogicalInputTokens {
			return report.CacheSessions[i].LogicalInputTokens > report.CacheSessions[j].LogicalInputTokens
		}
		if report.CacheSessions[i].Client != report.CacheSessions[j].Client {
			return report.CacheSessions[i].Client < report.CacheSessions[j].Client
		}
		return report.CacheSessions[i].SessionID < report.CacheSessions[j].SessionID
	})
	for weekday := 0; weekday < 7; weekday++ {
		for hour := 0; hour < 24; hour++ {
			value := activity[[2]int{weekday, hour}]
			if value == nil {
				value = newStatsAccumulator()
			}
			metricComplete, metricKnown := statsMetricValues(options.Metric, value)
			report.Activity = append(report.Activity, StatsActivity{Pricing: value.pricing.result(ruleSet), Weekday: weekday, Hour: hour, Tokens: value.tokens, Sessions: int64(len(value.sessions)), Events: value.events, KnownCost: money(value.provider), MetricValue: metricComplete, KnownMetricValue: metricKnown})
		}
	}
	for warning := range warnings {
		report.Warnings = append(report.Warnings, warning)
	}
	sort.Strings(report.Warnings)
	return report, read.commitUsageReport(ctx, now, catalog)
}

func (s *Service) Sessions(ctx context.Context) ([]SessionSummary, error) {
	report, err := s.ReadSessionRows(ctx, SessionRowsOptions{})
	return report.Sessions, err
}

// All evidence comes from the same SQLite read snapshot as its event.
// The base selection also works against legacy read-only cores.
func requestEventSelect(supported, projects bool) string {
	facts, factsJoins := "NULL", ""
	if supported {
		facts, factsJoins = requestFactsSelection, requestFactsJoins
	}
	projectFacts, projectJoin := "NULL,NULL", ""
	if projects {
		projectFacts = "p.history_project_id,p.history_project_label"
		// A corrected record keeps its original source locator even if its
		// confirmed owning session changes within that lineage.
		projectJoin = ` LEFT JOIN usage_source_files owner ON e.client='opencode' AND owner.path=e.source_path
		  LEFT JOIN opencode_session_state p ON p.source_key=CASE WHEN owner.session_id=e.session_id THEN e.source_path
		  WHEN owner.identity IS NOT NULL THEN (SELECT min(f.path) FROM usage_source_files f WHERE f.client='opencode' AND f.source_kind='db-session'
		    AND f.identity=owner.identity AND f.session_id=e.session_id HAVING count(*)=1) END`
	}
	return `SELECT e.event_key,e.client,e.session_id,e.event_id,e.event_at,e.model,COALESCE(e.turn_index,0),e.input_tokens,e.cached_input_tokens,e.output_tokens,e.cache_read_tokens,e.cache_creation_tokens,e.cache_write_5m_tokens,e.cache_write_1h_tokens,e.cache_write_tokens,e.source_path,e.source_offset,COALESCE(b.run_id,e.run_id),r.exact,r.multiplier,r.provider,r.started_at,us.first_at,us.started_at,us.last_at,` + facts + "," + projectFacts +
		` FROM usage_events e LEFT JOIN usage_run_bindings b ON b.event_key=e.event_key LEFT JOIN usage_runs r ON r.id=COALESCE(b.run_id,e.run_id) LEFT JOIN usage_sessions us ON us.client=e.client AND us.session_id=e.session_id` + factsJoins + projectJoin
}

func (s *Service) events(ctx context.Context, client, session string) ([]storedEvent, error) {
	supported, err := s.hasPricingFactsStorage(ctx)
	if err != nil {
		return nil, err
	}
	q := requestEventSelect(supported, false)
	args := []any{}
	where := invocationReadClauses(supported, session != "")
	if client != "" {
		where = append(where, "e.client=?")
		args = append(args, client)
	}
	if session != "" {
		where = append(where, "e.session_id=?")
		args = append(args, session)
	}
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY e.event_at,e.event_key"
	rows, err := s.Store.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRequestEvents(rows)
}

func (s *Service) eventsRange(ctx context.Context, from, to time.Time, client, model string) ([]storedEvent, error) {
	return s.eventsRangeFiltered(ctx, from, to, client, model, false)
}

func (s *Service) eventsRangeFiltered(ctx context.Context, from, to time.Time, client, model string, exact bool) ([]storedEvent, error) {
	defer perftrace.Span(perftrace.UsageEventsRange)()
	s.eventsRangeReads.Add(1)
	supported, err := s.hasPricingFactsStorage(ctx)
	if err != nil {
		return nil, err
	}
	query := requestEventSelect(supported, false)
	where := append([]string{"e.event_at>=?", "e.event_at<?"}, invocationReadClauses(supported, false)...)
	query += " WHERE " + strings.Join(where, " AND ")
	args := []any{from.UTC().Format(time.RFC3339Nano), to.UTC().Format(time.RFC3339Nano)}
	if client != "" || exact {
		query += ` AND e.client=?`
		args = append(args, client)
	}
	if model != "" || exact {
		query += ` AND e.model=?`
		args = append(args, model)
	}
	query += ` ORDER BY e.event_at,e.event_key`
	rows, err := s.Store.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRequestEvents(rows)
}

func scanRequestEvents(rows *sql.Rows) ([]storedEvent, error) {
	out := []storedEvent{}
	err := visitRequestEvents(rows, func(e storedEvent) error {
		out = append(out, e)
		return nil
	})
	return out, err
}

func visitRequestEvents(rows *sql.Rows, visit func(storedEvent) error) error {
	for rows.Next() {
		var e storedEvent
		var facts RequestFacts
		var projectID, projectLabel sql.NullString
		var input, cached, output, read, creation, write5, write1, write int64
		if err := rows.Scan(&e.Key, &e.Client, &e.SessionID, &e.EventID, &e.EventAt, &e.Model, &e.TurnIndex, &input, &cached, &output, &read, &creation, &write5, &write1, &write, &e.SourcePath, &e.SourceOffset, &e.runID, &e.runExact, &e.runMultiplier, &e.runProvider, &e.runStart, &e.sessionStart, &e.processStart, &e.sessionEnd, &facts, &projectID, &projectLabel); err != nil {
			return err
		}
		e.Tokens = map[string]int64{"input_tokens": input, "cached_input_tokens": cached, "output_tokens": output, "cache_read_tokens": read, "cache_creation_tokens": creation, "cache_write_5m_tokens": write5, "cache_write_1h_tokens": write1, "cache_write_tokens": write}
		if facts.Source != "" || e.Client == openCodeUsageClient && facts.openCode != nil {
			e.Facts = &facts
		}
		if e.Client == openCodeUsageClient {
			if facts.openCode != nil {
				e.ProviderID = facts.openCode.Provider
			}
			e.project = reportOpenCodeProject(e.SourcePath, projectID.String, projectLabel.String)
		}
		if err := visit(e); err != nil {
			return err
		}
	}
	return rows.Err()
}

func aggregateAttributedResult(result Result, attribution eventAttribution) Result {
	if !attribution.spendEligible || result.CatalogBaseCost == nil {
		result.ProviderCost = nil
		result.KnownProviderCost = "0.000000000"
	}
	return result
}

func ParseMultiplier(v string) (string, error) {
	r, e := decimal(v)
	if e != nil {
		return "", e
	}
	return r.FloatString(max(0, 9)), nil
}
func ParseInt(v string) (int64, error) { return strconv.ParseInt(v, 10, 64) }
