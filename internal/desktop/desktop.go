// Package desktop owns the versioned, privacy-bounded desktop snapshot contract.
package desktop

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/doctor"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/provider"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/sessionorigin"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

const (
	WireVersion        = 1
	DefaultRecentLimit = 6
	MaxRecentLimit     = 20
	RefreshInterval    = time.Minute
)

var (
	ErrUnsupportedWireVersion = errors.New("unsupported_wire_version")
	ErrInvalidRecentLimit     = errors.New("invalid_recent_limit")
	ErrInvalidRequestID       = errors.New("invalid_request_id")
)

type Request struct {
	WireVersion int
	RecentLimit int
	// RequestID is the caller's opaque id for this delivery, returned
	// unchanged in subscription.presentation.request_id. Empty sends null.
	// It belongs to one call: a shared publication never stores it.
	RequestID string
}

// ValidRequestID accepts 1 to 128 printable ASCII characters without spaces.
func ValidRequestID(id string) bool {
	return id != "" && len(id) <= 128 && !strings.ContainsFunc(id, func(r rune) bool { return r <= ' ' || r > '~' })
}

func (r Request) Validate() error {
	if r.WireVersion != WireVersion {
		return fmt.Errorf("%w: got %d, supported %d", ErrUnsupportedWireVersion, r.WireVersion, WireVersion)
	}
	if r.RecentLimit < 1 || r.RecentLimit > MaxRecentLimit {
		return fmt.Errorf("%w: got %d, want 1-%d", ErrInvalidRecentLimit, r.RecentLimit, MaxRecentLimit)
	}
	if r.RequestID != "" && !ValidRequestID(r.RequestID) {
		return ErrInvalidRequestID
	}
	return nil
}

type Snapshot struct {
	WireVersion   int                        `json:"wire_version"`
	GeneratedAt   string                     `json:"generated_at"`
	NextRefreshAt string                     `json:"next_refresh_at"`
	Provider      ProviderSnapshot           `json:"provider"`
	Usage         UsageSnapshot              `json:"usage"`
	Pricing       *usage.PricingPresentation `json:"pricing,omitempty"`
	Sessions      SessionsSnapshot           `json:"sessions"`
	Health        HealthSnapshot             `json:"health"`
	// Subscription is architecture.md C11's additive section; WireVersion is
	// unchanged because an older consumer ignores the key.
	Subscription SubscriptionSnapshot `json:"subscription"`
	// SessionScopeView is the auxiliary-session-classification additive view
	// for the default selection. Sessions above keeps describing every indexed
	// session; a consumer never reads that as a scoped figure. A publication
	// without this key predates it, which a consumer shows as legacy.
	SessionScopeView *SessionScopeView `json:"session_scope_view,omitempty"`
}

type ProviderSnapshot struct {
	Available  bool                `json:"available"`
	Routes     []ProviderRoute     `json:"routes"`
	Candidates []ProviderCandidate `json:"candidates"`
}

type ProviderRoute struct {
	Client     string `json:"client"`
	Provider   string `json:"provider"`
	SelectedAt string `json:"selected_at"`
	ViaWrapper bool   `json:"via_wrapper"`
}

type ProviderCandidate struct {
	Provider    string                        `json:"provider"`
	BuiltIn     bool                          `json:"built_in"`
	Clients     []string                      `json:"clients"`
	Credentials []ProviderCandidateCredential `json:"credentials"`
	HasWrapper  bool                          `json:"has_wrapper"`
	Ready       bool                          `json:"ready"`
	Options     []ProviderSwitchOption        `json:"options"`
}

type ProviderCandidateCredential struct {
	Name    string   `json:"name"`
	Clients []string `json:"clients"`
	Present bool     `json:"present"`
}

type ProviderSwitchOption struct {
	Client     string  `json:"client"`
	Provider   string  `json:"provider"`
	Credential *string `json:"credential"`
	ViaWrapper bool    `json:"via_wrapper"`
	Ready      bool    `json:"ready"`
	ReasonCode *string `json:"reason_code"`
}

type UsageSnapshot struct {
	Available                   bool                     `json:"available"`
	From                        string                   `json:"from"`
	To                          string                   `json:"to"`
	Tokens                      map[string]int64         `json:"tokens"`
	Counts                      map[string]int64         `json:"counts"`
	AttributionReasons          map[string]int64         `json:"attribution_reasons"`
	CatalogBaseCost             *string                  `json:"catalog_base_cost"`
	ProviderCost                *string                  `json:"provider_cost"`
	KnownCatalogBaseCost        *string                  `json:"known_catalog_base_cost"`
	KnownProviderCost           *string                  `json:"known_provider_cost"`
	UnattributedCatalogBaseCost *string                  `json:"unattributed_catalog_base_cost"`
	PricingComplete             bool                     `json:"pricing_complete"`
	UnpricedComponents          int                      `json:"unpriced_components"`
	Warnings                    []string                 `json:"warnings"`
	Presentation                usage.PresentationReport `json:"presentation"`
}

type SessionsSnapshot struct {
	Available   bool                `json:"available"`
	Total       int                 `json:"total"`
	Periods     SessionsPeriods     `json:"periods"`
	WorkSignals WorkSignalsSnapshot `json:"work_signals"`
	Items       []RecentSession     `json:"items"`
}

// SessionsPeriods carries the per-period statistics the Sessions panel reads
// under a period filter. The recent list below it stays a recent list: the host
// never derives these figures from it, because a bounded list of the newest
// sessions cannot answer a question about a period.
type SessionsPeriods struct {
	Available bool                 `json:"available"`
	Items     []SessionsPeriodItem `json:"items"`
}

type SessionsPeriodItem struct {
	Period                string                `json:"period"`
	Client                string                `json:"client"`
	Sessions              int                   `json:"sessions"`
	TotalDurationSeconds  int64                 `json:"total_duration_seconds"`
	MedianDurationSeconds int64                 `json:"median_duration_seconds"`
	DistinctProjects      int                   `json:"distinct_projects"`
	Projects              []SessionsProjectItem `json:"projects"`
}

type WorkSignalsSnapshot struct {
	Activity WorkSignalActivityFamily `json:"activity"`
	Workflow WorkSignalWorkflowFamily `json:"workflow"`
	Tooling  WorkSignalToolingFamily  `json:"tooling"`
}

type WorkSignalActivityFamily struct {
	Available bool                     `json:"available"`
	Items     []WorkSignalActivityItem `json:"items"`
}

type WorkSignalActivityItem struct {
	Period    string                     `json:"period"`
	Client    string                     `json:"client"`
	CostBasis string                     `json:"cost_basis"`
	Kinds     []usage.SignalActivityKind `json:"kinds"`
}

type WorkSignalWorkflowFamily struct {
	Available bool                     `json:"available"`
	Items     []WorkSignalWorkflowItem `json:"items"`
}

type WorkSignalWorkflowItem struct {
	Period           string   `json:"period"`
	Client           string   `json:"client"`
	FirstEditSeconds *int     `json:"first_edit_seconds"`
	FilesTouched     *int     `json:"files_touched"`
	Retries          *int     `json:"retries"`
	EditsPerSession  *float64 `json:"edits_per_session"`
	TopFile          *string  `json:"top_file"`
	TopFileEdits     *int     `json:"top_file_edits"`
}

type WorkSignalToolingFamily struct {
	Available bool                    `json:"available"`
	Items     []WorkSignalToolingItem `json:"items"`
}

type WorkSignalToolingItem struct {
	Period       string                `json:"period"`
	Client       string                `json:"client"`
	Calls        int64                 `json:"calls"`
	Groups       int                   `json:"groups"`
	Rows         []usage.SignalToolRow `json:"rows"`
	TopMCPServer string                `json:"top_mcp_server,omitempty"`
	TopMCPCalls  int64                 `json:"top_mcp_calls,omitempty"`
}

type SessionsProjectItem struct {
	Project         string `json:"project,omitempty"`
	Sessions        int    `json:"sessions"`
	DurationSeconds int64  `json:"duration_seconds"`
}

type RecentSession struct {
	Client    string `json:"client"`
	SessionID string `json:"session_id"`
	Project   string `json:"project,omitempty"`
	Model     string `json:"model,omitempty"`
	FirstAt   string `json:"first_at,omitempty"`
	LastAt    string `json:"last_at,omitempty"`
}

type HealthSnapshot struct {
	Available bool          `json:"available"`
	Status    string        `json:"status,omitempty"`
	Healthy   bool          `json:"healthy"`
	Problems  int           `json:"problems"`
	Warnings  int           `json:"warnings"`
	Errors    int           `json:"errors"`
	Checks    []HealthCheck `json:"checks"`
}

type HealthCheck struct {
	Name               string               `json:"name"`
	Status             string               `json:"status"`
	Code               string               `json:"code,omitempty"`
	Count              int                  `json:"count,omitempty"`
	SupportedCount     int                  `json:"supported_count,omitempty"`
	Recovery           string               `json:"recovery_command,omitempty"`
	Resource           *string              `json:"resource,omitempty"`
	Reason             *string              `json:"reason,omitempty"`
	ActionKind         *string              `json:"action_kind,omitempty"`
	DiagnosticCommand  *string              `json:"diagnostic_command,omitempty"`
	ManualPrerequisite *string              `json:"manual_prerequisite,omitempty"`
	BasisAt            string               `json:"basis_at,omitempty"`
	AgeBasis           usage.FreshnessBasis `json:"age_basis,omitempty"`
	LastUpdateOutcome  string               `json:"last_update_outcome,omitempty"`
	LastUpdateAt       string               `json:"last_update_at,omitempty"`
}

type Service struct {
	// RegistrationProbe keeps deterministic fixture generation separate from native acceptance.
	// Nil uses the production read-only probe.
	RegistrationProbe func(context.Context, bool) doctor.RegistrationDetails
	// Nil uses usage.ReadPriceFreshnessFacts on the serving read's core handle.
	readPriceFreshnessFacts func(context.Context, *sql.DB) (usage.PriceFreshnessFacts, error)

	StateRoot string
	Home      string
	Workdir   string
	Vault     provider.CredentialVault
	Now       func() time.Time
	Location  *time.Location
	// QuotaBootStamp supplies the read and refresh monotonic time source.
	QuotaBootStamp func() *quota.BootStamp
	// QuotaCommand builds the subscription section for the public quota
	// command, which reports a paused route until a new reading replaces it.
	// BuildQuotaCommandSubscription sets it.
	QuotaCommand bool
	// QuotaProbeCodex and QuotaProbeClaudeProse are test seams for
	// RefreshQuota: nil in production, where RefreshQuota's quota.Scheduler
	// uses that package's own real probes. A test injects a fake here so it
	// never risks invoking the real "codex" or "claude" binary, mirroring
	// quota.Scheduler's own ProbeCodex/ProbeClaudeProse fields.
	QuotaProbeCodex          func(ctx context.Context, observedAt time.Time, timeout time.Duration) (quota.CodexResult, error)
	QuotaProbeCodexCycle     func(ctx context.Context, observedAt time.Time, identityDue, usageDue bool) quota.CodexCycleResult
	QuotaProbeClaudeIdentity func(context.Context, string) quota.IdentityObservation
	NewAntigravityProbe      func(string) (quota.AntigravityManualProbe, error)
	QuotaProbeClaudeProse    func(ctx context.Context, observedAt time.Time, timeout time.Duration) (quota.ClaudeProseResult, error)
}

type Result struct {
	usageErr        error
	Snapshot        Snapshot
	Partial         bool
	Warnings        []string
	DerivedCacheHit bool
}

func (s Service) Build(ctx context.Context, request Request) (Result, error) {
	root, err := platform.GuardStateRoot(s.StateRoot)
	if err != nil {
		return Result{}, err
	}
	s.StateRoot = root
	if err := request.Validate(); err != nil {
		return Result{}, err
	}
	now := s.now().UTC()
	result := Result{Snapshot: Snapshot{
		WireVersion:   request.WireVersion,
		GeneratedAt:   now.Format(time.RFC3339Nano),
		NextRefreshAt: now.Add(RefreshInterval).Format(time.RFC3339Nano),
		Provider:      ProviderSnapshot{Routes: []ProviderRoute{}, Candidates: []ProviderCandidate{}},
		Usage:         emptyUsageSnapshot(now, s.location()),
		Sessions:      emptySessionsSnapshot(),
		Health:        HealthSnapshot{Checks: []HealthCheck{}},
		Subscription:  unavailableSubscription(),
	}}

	quotaRoot, _ := quota.OpenReadRoot(s.StateRoot)
	defer quotaRoot.Close()
	core, err := store.OpenReadOnly(ctx, s.StateRoot)
	if err != nil {
		result.warn("provider_unavailable")
		result.warn("usage_unavailable")
		s.loadSubscription(ctx, quotaRoot, nil, request.RequestID, &result)
	} else {
		s.loadProvider(ctx, core, &result)
		if payload, cached := s.loadDerivedSnapshotCache(ctx, core, now, request.WireVersion); cached {
			s.applyDerivedSnapshotPayload(now, &result, payload)
			result.DerivedCacheHit = true
		} else {
			s.loadUsage(ctx, core, now, &result)
			s.loadWorkSignals(ctx, core, now, &result)
		}
		s.loadSubscription(ctx, quotaRoot, core, request.RequestID, &result)
		if closeErr := core.Close(); closeErr != nil {
			result.warn("state_close_failed")
		}
	}
	s.loadSessions(ctx, request.RecentLimit, now, &result)
	s.loadSessionScopeView(ctx, request.RecentLimit, now, &result)
	s.loadHealth(ctx, &result)
	sort.Strings(result.Warnings)
	return result, nil
}

// RefreshQuota runs architecture.md subscription-quota/C9's probe schedule
// for both clients against a writable core store. It is deliberately
// independent of Build/Snapshot, which stay strictly read-only per that
// command's own documented contract ("without scanning sources, creating
// state, or using the network") and open core via store.OpenReadOnly, which
// cannot write. RefreshQuota is for a caller that has already opened core
// for writing — the same posture refreshDesktopIndexes already uses for the
// usage/session scans, in cmd/agentdeck/desktop.go's separate
// `desktop refresh-indexes` command.
//
// No CLI command calls RefreshQuota yet. task 6 (wire-and-cli) adds the
// write-capable command surface and the preference plumbing that supplies
// probeEnabled/interval/maxBackoff from the user's actual settings; this
// task lands the scheduling mechanism ahead of that wiring, the same
// sequencing task 3 used for usagehook.SetupStatusLine/RestoreStatusLine,
// which also landed before any CLI verb called them.
//
// probeEnabled is C1's outer gate (the quotaProbe reading switch) — resolved
// by the caller, not here. interval and maxBackoff are C9's configured
// background cadence and backoff ceiling. Fail-open throughout, matching
// quota.Scheduler.Run: a provider- or usage-service error for one client
// skips that client's probe for this cycle rather than propagating, and
// never affects the other client.
//
// The returned map carries, per client, the Reason quota.Allowed computed
// this cycle — empty for a client the gate allowed. Nothing persists this to
// storage yet (no task has a documented consumer for it), but the caller
// must not silently discard it either (GS-R1-F5): a future caller (task 6)
// can read it directly instead of re-deriving C1's full gate — including its
// observed-provider cross-check — from scratch.
func (s Service) RefreshQuota(ctx context.Context, core *store.Store, home string, trigger quota.Trigger, probeEnabled bool, probeClients []quota.Client, interval, maxBackoff time.Duration) map[quota.Client]quota.Reason {
	scheduler := quota.Scheduler{
		Store: quota.NewStore(core.DB), Interval: interval, MaxBackoff: maxBackoff, Now: s.now,
		ProbeCodex: s.QuotaProbeCodex, ProbeClaudeProse: s.QuotaProbeClaudeProse,
	}
	outcome := s.refreshGates(ctx, core, home, probeEnabled, probeClients)
	for _, client := range []quota.Client{quota.ClientCodex, quota.ClientClaude} {
		scheduler.Run(ctx, client, trigger, outcome[client] == "")
	}
	return outcome
}

func (s Service) RefreshQuotaCycle(ctx context.Context, root *quota.RefreshCore, lock *store.Lock, home string, trigger quota.Trigger, settings quota.Settings, maxBackoff time.Duration) (quota.RefreshOutcome, quota.RefreshCycle, quota.RefreshDeliveryGuards, error) {
	gates := s.refreshGates(ctx, root.Core(), home, settings.ProbeEnabled, settings.ProbeClients)
	if settings.ClientEnabled(quota.ClientAntigravity) {
		gates[quota.ClientAntigravity] = quota.ReasonProbeDisabled
	}
	scheduler := quota.Scheduler{
		Store: root.Store(), Interval: settings.ProbeInterval, MaxBackoff: maxBackoff, Now: s.now, QuotaBootStamp: s.QuotaBootStamp,
		ClaudeHome: home, AntigravityHome: home, NewAntigravityProbe: s.NewAntigravityProbe,
		SampleUsagePending: usage.QuotaSampleUsagePending,
		ProbeCodex:         s.QuotaProbeCodex, ProbeCodexCycle: s.QuotaProbeCodexCycle,
		ProbeClaudeProse: s.QuotaProbeClaudeProse, ProbeClaudeIdentity: s.QuotaProbeClaudeIdentity,
	}
	c, g, outcome, err := scheduler.RunRefreshWithGuards(ctx, root, lock, trigger, gates)
	if _, included := gates[quota.ClientAntigravity]; !included {
		gates[quota.ClientAntigravity] = quota.ReasonProbeDisabled
	}
	return outcome, c, g, err
}

// IdleQuotaRefresh answers a refresh from a core that is open for reading.
// idle reports that every client is gated, so that RefreshQuotaCycle would run
// and write nothing.
func (s Service) IdleQuotaRefresh(ctx context.Context, core *store.Store, home string, settings quota.Settings) (outcome quota.RefreshOutcome, idle bool) {
	gates := s.refreshGates(ctx, core, home, settings.ProbeEnabled, settings.ProbeClients)
	for _, reason := range gates {
		// A gate that could not be read may read well after an upgrade.
		if reason == "" || reason == quota.ReasonProbeFailed {
			return outcome, false
		}
	}
	gates[quota.ClientAntigravity] = quota.ReasonProbeDisabled
	outcome.GateReasons = gates
	return outcome, !settings.ClientEnabled(quota.ClientAntigravity)
}

// QuotaRefreshGates reads what the recorded and observed provider refuse to
// Codex and Claude, and the native route to Antigravity. A refresh reads all
// of it again under the refresh lock.
func QuotaRefreshGates(ctx context.Context, core *store.Store, home string, settings quota.Settings) map[quota.Client]quota.Reason {
	gates := Service{}.refreshGates(ctx, core, home, settings.ProbeEnabled, settings.ProbeClients)
	gates[quota.ClientAntigravity] = quota.AntigravityGate(home, settings)
	return gates
}

func (s Service) refreshGates(ctx context.Context, core *store.Store, home string, probeEnabled bool, probeClients []quota.Client) map[quota.Client]quota.Reason {
	// Codex PR #5 tenth review, P2: a provider.Service.Current read failure
	// used to fall through as an empty selection set, which
	// quotaCurrentSelection reads identically to "no selection ever made" --
	// asserting ReasonNotOfficial for both clients even though official use
	// is unknown, not ruled out. Skip this cycle's gate for both clients
	// instead, fail-open like every other error here, but with a reason that
	// says the gate itself could not be evaluated.
	selections, err := (provider.Service{Store: core}).Current(ctx)
	selectionReadFailed := err != nil
	usageService := usage.New(core, home)
	outcome := make(map[quota.Client]quota.Reason, 2)
	for _, client := range []quota.Client{quota.ClientCodex, quota.ClientClaude} {
		clientEnabled := false
		for _, selected := range probeClients {
			if selected == client {
				clientEnabled = true
				break
			}
		}
		if selectionReadFailed {
			outcome[client] = quota.ReasonProbeFailed
			continue
		}
		recordedOfficial, selectedAt := quotaCurrentSelection(selections, client)
		observedKnown, observedOfficial := quotaObservedOfficial(ctx, usageService, client, selectedAt)
		_, reason := quota.Allowed(probeEnabled && clientEnabled, recordedOfficial, observedKnown, observedOfficial)
		outcome[client] = reason
	}
	return outcome
}

// quotaCurrentSelection is C1's recorded-selection half of the gate: official
// is false both for an explicit non-official selection and for a client with
// no completed selection at all, since neither establishes official use.
// selectedAt is the zero time in the no-selection case, which
// quotaObservedOfficial's staleness check treats as "no floor" — harmless,
// since quota.Allowed never consults the observed half when official is
// already false.
func quotaCurrentSelection(selections []provider.CurrentSelection, client quota.Client) (official bool, selectedAt time.Time) {
	for _, selection := range selections {
		if selection.Client == string(client) {
			selectedAt, _ = time.Parse(time.RFC3339Nano, selection.SelectedAt)
			return strings.EqualFold(selection.Provider, provider.OfficialProviderName), selectedAt
		}
	}
	return false, time.Time{}
}

// quotaObservedOfficial is C1's observed-provider cross-check. known is
// false whenever no Hook delivery has ever reported an observed provider for
// this client (the ordinary case without Hook integration), the lookup
// itself failed, or the observation predates selectedAt — the instant
// AgentDeck's own current selection was made. That last condition is
// GS-R1-F1's fix: without it, a Hook delivery observed before the user
// switched providers within AgentDeck would permanently suppress every probe
// after the switch, until some unrelated later delivery happened to arrive —
// exactly the silent-failure mode C1 chose the recorded selection to avoid
// in the first place. quota.Allowed treats known=false as "never suppress on
// this basis," so both a lookup failure and a stale observation fail open.
func quotaObservedOfficial(ctx context.Context, usageService *usage.Service, client quota.Client, selectedAt time.Time) (known, official bool) {
	observed, observedAt, ok, err := usageService.LatestObservedProvider(ctx, string(client))
	if err != nil || !ok {
		return false, false
	}
	if observedAt.Before(selectedAt) {
		return false, false
	}
	return true, strings.EqualFold(observed, provider.OfficialProviderName)
}

func (s Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s Service) location() *time.Location {
	if s.Location != nil {
		return s.Location
	}
	return time.Local
}

func (r *Result) warn(code string) {
	r.Partial = true
	for _, existing := range r.Warnings {
		if existing == code {
			return
		}
	}
	r.Warnings = append(r.Warnings, code)
}

func (s Service) loadProvider(ctx context.Context, core *store.Store, result *Result) {
	service := provider.Service{Store: core}
	values, err := service.Current(ctx)
	if err != nil {
		result.warn("provider_unavailable")
		return
	}
	snapshot := providerSnapshot(values)
	candidates, err := providerCandidates(ctx, service, values)
	if err != nil {
		result.Snapshot.Provider = snapshot
		result.warn("provider_candidates_unavailable")
		return
	}
	snapshot.Candidates = candidates
	result.Snapshot.Provider = snapshot
}

func providerSnapshot(values []provider.CurrentSelection) ProviderSnapshot {
	routes := make([]ProviderRoute, 0, len(values))
	for _, value := range values {
		routes = append(routes, ProviderRoute{
			Client: value.Client, Provider: value.Provider,
			SelectedAt: value.SelectedAt, ViaWrapper: value.ViaWrapper,
		})
	}
	return ProviderSnapshot{Available: true, Routes: routes, Candidates: []ProviderCandidate{}}
}

func providerCandidates(ctx context.Context, service provider.Service, current []provider.CurrentSelection) ([]ProviderCandidate, error) {
	definitions, err := service.List(ctx)
	if err != nil {
		return nil, err
	}
	currentByClient := map[string]provider.CurrentSelection{}
	for _, selection := range current {
		currentByClient[selection.Client] = selection
	}
	candidates := make([]ProviderCandidate, 0, len(definitions))
	for _, item := range definitions {
		definition := item.Definition
		clients := providerCandidateClients(definition.Clients)
		credentials, err := service.ListCredentials(ctx, definition.Name, "")
		if err != nil {
			return nil, err
		}
		candidate := ProviderCandidate{
			Provider: definition.Name, BuiltIn: definition.BuiltIn, Clients: clients,
			Credentials: []ProviderCandidateCredential{}, HasWrapper: definition.WrapperURL != "",
			Options: []ProviderSwitchOption{},
		}
		for _, credential := range credentials {
			bindings := append([]string(nil), credential.Clients...)
			sort.Slice(bindings, func(i, j int) bool { return providerClientLess(bindings[i], bindings[j]) })
			candidate.Credentials = append(candidate.Credentials, ProviderCandidateCredential{Name: credential.Name, Clients: bindings, Present: credential.Present})
		}
		candidate.Options = providerCandidateOptions(candidate, currentByClient)
		for _, option := range candidate.Options {
			candidate.Ready = candidate.Ready || option.Ready
		}
		candidates = append(candidates, candidate)
	}
	return candidates, nil
}

func providerCandidateClients(mappings []store.ClientMapping) []string {
	seen := map[string]bool{}
	clients := make([]string, 0, len(mappings))
	for _, mapping := range mappings {
		if !seen[mapping.Client] {
			seen[mapping.Client] = true
			clients = append(clients, mapping.Client)
		}
	}
	sort.Slice(clients, func(i, j int) bool { return providerClientLess(clients[i], clients[j]) })
	return clients
}

func providerClientLess(left, right string) bool {
	order := map[string]int{"codex": 0, "claude": 1}
	leftOrder, leftKnown := order[left]
	rightOrder, rightKnown := order[right]
	if leftKnown && rightKnown {
		return leftOrder < rightOrder
	}
	if leftKnown != rightKnown {
		return leftKnown
	}
	return left < right
}

func providerCandidateOptions(candidate ProviderCandidate, current map[string]provider.CurrentSelection) []ProviderSwitchOption {
	credentials := candidate.Credentials
	if candidate.BuiltIn || len(credentials) == 0 {
		credentials = []ProviderCandidateCredential{{}}
	}
	options := make([]ProviderSwitchOption, 0, len(candidate.Clients)*len(credentials)*2)
	for _, client := range candidate.Clients {
		for _, credential := range credentials {
			var credentialName *string
			if credential.Name != "" {
				copy := credential.Name
				credentialName = &copy
			}
			for _, viaWrapper := range []bool{false, true} {
				option := ProviderSwitchOption{Client: client, Provider: candidate.Provider, Credential: credentialName, ViaWrapper: viaWrapper}
				reason := providerOptionReason(candidate, credential, client, viaWrapper, current[client])
				if reason == "" {
					option.Ready = true
				} else {
					option.ReasonCode = &reason
				}
				options = append(options, option)
			}
		}
	}
	return options
}

func providerOptionReason(candidate ProviderCandidate, credential ProviderCandidateCredential, client string, viaWrapper bool, current provider.CurrentSelection) string {
	if !candidate.BuiltIn {
		if credential.Name == "" {
			return "credential_missing"
		}
		bound := false
		for _, value := range credential.Clients {
			bound = bound || value == client
		}
		if !bound {
			return "credential_client_mismatch"
		}
		if !credential.Present {
			return "credential_missing"
		}
	}
	if viaWrapper && !candidate.HasWrapper {
		return "wrapper_not_configured"
	}
	credentialName := ""
	if !candidate.BuiltIn {
		credentialName = credential.Name
	}
	if current.Client == client && current.Provider == candidate.Provider && current.Credential == credentialName && current.ViaWrapper == viaWrapper {
		return "already_selected"
	}
	return ""
}

func emptyUsageSnapshot(now time.Time, location *time.Location) UsageSnapshot {
	from, to := localDay(now, location)
	return UsageSnapshot{
		From: from.Format(time.RFC3339), To: to.Format(time.RFC3339),
		Tokens: map[string]int64{}, Counts: map[string]int64{}, AttributionReasons: map[string]int64{}, Warnings: []string{}, Presentation: usage.EmptyPresentationReport(),
	}
}

func (s Service) loadUsage(ctx context.Context, core *store.Store, now time.Time, result *Result) {
	from, to := localDay(now, s.location())
	service := usage.New(core, s.Home)
	service.Now = func() time.Time { return now }
	presentation, err := service.Presentation(ctx, now, s.location())
	if err != nil {
		result.usageErr = err
		result.warn("usage_unavailable")
		return
	}
	result.Snapshot.Usage = usageSnapshot(presentation.Summary, from, to)
	result.Snapshot.Usage.Presentation = presentation
	result.Snapshot.Pricing = presentation.RequestPricing
}

func usageSnapshot(summary usage.Summary, from, to time.Time) UsageSnapshot {
	return UsageSnapshot{
		Available: true, From: from.Format(time.RFC3339), To: to.Format(time.RFC3339),
		Tokens: nonNilMap(summary.Tokens), Counts: nonNilMap(summary.Counts), AttributionReasons: nonNilMap(summary.AttributionReasons),
		CatalogBaseCost: summary.CatalogBaseCost, ProviderCost: summary.ProviderCost,
		KnownCatalogBaseCost: summary.KnownCatalogBaseCost, KnownProviderCost: summary.KnownProviderCost,
		UnattributedCatalogBaseCost: summary.UnattributedCatalogBaseCost,
		PricingComplete:             len(summary.Unpriced) == 0, UnpricedComponents: len(summary.Unpriced),
		Warnings: nonNilStrings(summary.Warnings), Presentation: usage.EmptyPresentationReport(),
	}
}

func localDay(now time.Time, location *time.Location) (time.Time, time.Time) {
	local := now.In(location)
	from := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)
	return from, from.AddDate(0, 0, 1)
}

func (s Service) loadSessions(ctx context.Context, limit int, now time.Time, result *Result) {
	index, err := store.OpenSessionsReadOnly(ctx, s.StateRoot)
	if err != nil {
		result.warn("sessions_unavailable")
		return
	}
	defer func() {
		if closeErr := index.Close(); closeErr != nil {
			result.warn("sessions_close_failed")
		}
	}()
	values, err := session.List(ctx, index.DB)
	if err != nil {
		result.warn("sessions_unavailable")
		return
	}
	snapshot := sessionsSnapshot(s.Home, sessionorigin.ObserverDataDir(s.StateRoot), values, limit, now, s.location())
	snapshot.WorkSignals = result.Snapshot.Sessions.WorkSignals
	result.Snapshot.Sessions = snapshot
}

func sessionsSnapshot(home, observerDir string, values []session.Metadata, limit int, now time.Time, location *time.Location) SessionsSnapshot {
	whole := make([]*session.Metadata, 0, len(values))
	for i := range values {
		whole = append(whole, &values[i])
	}
	session.ResolveProjects(home, observerDir, whole)
	items := make([]RecentSession, 0, min(limit, len(values)))
	for _, value := range values[:min(limit, len(values))] {
		items = append(items, RecentSession{
			Client: value.Client, SessionID: value.SessionID,
			Project: value.ProjectLabel, Model: value.Model,
			FirstAt: value.FirstAt, LastAt: value.LastAt,
		})
	}
	return SessionsSnapshot{
		Available: true, Total: len(values),
		Periods: sessionsPeriods(values, now, location), Items: items,
	}
}

// emptySessionsSnapshot is the shape an unavailable session index reports. Every
// collection is a non-null empty array because `encoding/json` encodes a nil
// slice as `null`, and a decoder that accepts a missing additive family still
// rejects a present one whose `items` is null.
func emptySessionsSnapshot() SessionsSnapshot {
	return SessionsSnapshot{
		Periods:     SessionsPeriods{Items: []SessionsPeriodItem{}},
		WorkSignals: emptyWorkSignalsSnapshot(),
		Items:       []RecentSession{},
	}
}

func emptyWorkSignalsSnapshot() WorkSignalsSnapshot {
	return WorkSignalsSnapshot{
		Activity: WorkSignalActivityFamily{Items: []WorkSignalActivityItem{}},
		Workflow: WorkSignalWorkflowFamily{Items: []WorkSignalWorkflowItem{}},
		Tooling:  WorkSignalToolingFamily{Items: []WorkSignalToolingItem{}},
	}
}

type desktopPeriodRange struct {
	name       string
	start, end time.Time
}

func desktopPeriodRanges(now time.Time, location *time.Location) []desktopPeriodRange {
	if location == nil {
		location = time.Local
	}
	today, tomorrow := localDay(now, location)
	return []desktopPeriodRange{
		{name: "today", start: today, end: tomorrow},
		{name: "7d", start: today.AddDate(0, 0, -6), end: tomorrow},
		{name: "30d", start: today.AddDate(0, 0, -29), end: tomorrow},
	}
}

func (s Service) loadWorkSignals(ctx context.Context, core *store.Store, now time.Time, result *Result) {
	snapshot, err := s.workSignalsSnapshot(ctx, core, now)
	if err != nil {
		result.warn("work_signals_unavailable")
		return
	}
	result.Snapshot.Sessions.WorkSignals = snapshot
}

func (s Service) workSignalsSnapshot(ctx context.Context, core *store.Store, now time.Time) (WorkSignalsSnapshot, error) {
	return s.workSignalsSnapshotWithProjection(ctx, core, now, false)
}

func (s Service) workSignalsSnapshotWithProjection(ctx context.Context, core *store.Store, now time.Time, projected bool) (WorkSignalsSnapshot, error) {
	service := usage.New(core, s.Home)
	service.Now = func() time.Time { return now }
	var options []usage.SignalOptions
	for _, period := range desktopPeriodRanges(now, s.location()) {
		for _, scope := range SessionScopeBatchClients {
			client := scope
			if scope == "all" {
				client = ""
			}
			options = append(options, usage.SignalOptions{Period: period.name, From: period.start, To: period.end, Client: client, IncludeSub: true})
		}
	}
	loadReports := service.SignalsBatch
	if projected {
		loadReports = service.ProjectedSignalsBatch
	}
	reports, err := loadReports(ctx, options)
	if err != nil {
		return WorkSignalsSnapshot{}, err
	}
	reportIndex := 0
	snapshot := WorkSignalsSnapshot{
		Activity: WorkSignalActivityFamily{Available: true, Items: []WorkSignalActivityItem{}},
		Workflow: WorkSignalWorkflowFamily{Available: true, Items: []WorkSignalWorkflowItem{}},
		Tooling:  WorkSignalToolingFamily{Available: true, Items: []WorkSignalToolingItem{}},
	}
	for _, period := range desktopPeriodRanges(now, s.location()) {
		for _, client := range SessionScopeBatchClients {
			report := reports[reportIndex]
			reportIndex++
			if err := appendWorkSignalReport(&snapshot, period.name, client, report); err != nil {
				return WorkSignalsSnapshot{}, err
			}
		}
	}
	return snapshot, nil
}

// appendWorkSignalReport adds one (period, client) report's available families
// to a snapshot, rejecting a report whose shape the wire cannot carry.
func appendWorkSignalReport(snapshot *WorkSignalsSnapshot, period, client string, report usage.SignalReport) error {
	if report.Activity != nil && report.Activity.Available {
		if len(report.Activity.Kinds) != 4 {
			return errors.New("invalid work signal activity kinds")
		}
		for _, kind := range report.Activity.Kinds {
			if len(kind.Sub) > 4 {
				return errors.New("invalid work signal activity subcategories")
			}
		}
		snapshot.Activity.Items = append(snapshot.Activity.Items, WorkSignalActivityItem{
			Period: period, Client: client, CostBasis: report.Activity.CostBasis,
			Kinds: report.Activity.Kinds,
		})
	}
	if report.Workflow != nil && report.Workflow.Available {
		snapshot.Workflow.Items = append(snapshot.Workflow.Items, WorkSignalWorkflowItem{
			Period: period, Client: client,
			FirstEditSeconds: report.Workflow.FirstEditSeconds,
			FilesTouched:     report.Workflow.FilesTouched,
			Retries:          report.Workflow.Retries,
			EditsPerSession:  report.Workflow.EditsPerSession,
			TopFile:          report.Workflow.TopFile,
			TopFileEdits:     report.Workflow.TopFileEdits,
		})
	}
	if report.Tooling != nil && report.Tooling.Available {
		if report.Tooling.Groups != len(report.Tooling.Rows) || len(report.Tooling.Rows) > 5 {
			return errors.New("invalid work signal tooling rows")
		}
		snapshot.Tooling.Items = append(snapshot.Tooling.Items, WorkSignalToolingItem{
			Period: period, Client: client,
			Calls: report.Tooling.Calls, Groups: report.Tooling.Groups,
			Rows:         report.Tooling.Rows,
			TopMCPServer: report.Tooling.TopMCPServer,
			TopMCPCalls:  report.Tooling.TopMCPCalls,
		})
	}
	return nil
}

// sessionsPeriods emits one record for every supported period and client scope,
// in a fixed order, so a payload always carries the record a filter selects.
// A session belongs to a period when its last event falls inside it.
func sessionsPeriods(values []session.Metadata, now time.Time, location *time.Location) SessionsPeriods {
	periods := desktopPeriodRanges(now, location)
	items := make([]SessionsPeriodItem, 0, len(periods)*len(SessionScopeBatchClients))
	for _, period := range periods {
		for _, client := range SessionScopeBatchClients {
			items = append(items, sessionsPeriodItem(values, period.name, period.start, period.end, client))
		}
	}
	return SessionsPeriods{Available: true, Items: items}
}

// The interval is half-open on the local calendar, `start <= last < end`, where
// end is the next local midnight. Without the upper bound a future-dated session
// counts in today, 7d and 30d alike, inflating every figure the panel states.
// Both bounds come from calendar arithmetic on a local start-of-day, so a period
// still spans the intended number of days across a DST transition.
func sessionsPeriodItem(values []session.Metadata, period string, start, end time.Time, client string) SessionsPeriodItem {
	durations := make([]int64, 0, len(values))
	type projectAccumulator struct {
		identity string
		label    string
		sessions int
		duration int64
	}
	projectTotals := map[string]*projectAccumulator{}
	var total int64
	var selected int
	for _, value := range values {
		if client != "all" && value.Client != client {
			continue
		}
		last, err := time.Parse(time.RFC3339Nano, value.LastAt)
		if err != nil || last.Before(start) || !last.Before(end) {
			continue
		}
		selected++
		identity := value.ProjectID
		project := projectTotals[identity]
		if project == nil {
			project = &projectAccumulator{identity: identity, label: value.ProjectLabel}
			projectTotals[identity] = project
		}
		project.sessions++
		if duration, known := value.DurationWithin(start, end); known {
			durations = append(durations, duration)
			total += duration
			project.duration += duration
		}
	}
	projects := make([]*projectAccumulator, 0, len(projectTotals))
	for _, project := range projectTotals {
		projects = append(projects, project)
	}
	sort.Slice(projects, func(i, j int) bool {
		a, b := projects[i], projects[j]
		return cmp.Or(cmp.Compare(b.duration, a.duration), cmp.Compare(a.label, b.label),
			cmp.Compare(b.sessions, a.sessions), cmp.Compare(a.identity, b.identity)) < 0
	})
	projectItems := make([]SessionsProjectItem, 0, len(projects))
	for _, project := range projects {
		projectItems = append(projectItems, SessionsProjectItem{
			Project: project.label, Sessions: project.sessions, DurationSeconds: project.duration / 1000,
		})
	}
	return SessionsPeriodItem{
		Period: period, Client: client, Sessions: selected,
		TotalDurationSeconds: total / 1000, MedianDurationSeconds: medianDuration(durations) / 1000,
		DistinctProjects: len(projects), Projects: projectItems,
	}
}

func medianDuration(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]int64(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[middle]
	}
	return (sorted[middle-1] + sorted[middle]) / 2
}

func (s Service) loadHealth(ctx context.Context, result *Result) {
	report, err := (doctor.Service{
		StateRoot: s.StateRoot, Home: s.Home, Workdir: s.Workdir, Vault: s.Vault, RegistrationProbe: s.RegistrationProbe,
		Now: s.Now,
	}).Check(ctx, false)
	if err != nil {
		result.warn("health_unavailable")
		return
	}
	result.Snapshot.Health = healthSnapshot(report)
}

func healthSnapshot(report doctor.Report) HealthSnapshot {
	checks := make([]HealthCheck, 0, len(report.Checks))
	for _, check := range report.Checks {
		checks = append(checks, healthCheck(check))
	}
	return HealthSnapshot{
		Available: true, Status: report.Status, Healthy: report.Healthy,
		Problems: report.Problems, Warnings: report.Warnings, Errors: report.Errors,
		Checks: checks,
	}
}

// refreshLockHealth re-evaluates rows whose answers can change without a
// database commit: locks, installation and the age of the price catalog.
func (s Service) refreshLockHealth(health *HealthSnapshot) {
	checker := doctor.Service{StateRoot: s.StateRoot}
	replaceHealthRows(health, func(old HealthCheck) (doctor.Check, bool) {
		switch old.Name {
		case "installation":
			return doctor.InstallationCheck(), true
		case "price_freshness":
			basisAt, err := time.Parse(time.RFC3339Nano, old.BasisAt)
			if err != nil || basisAt.IsZero() || old.AgeBasis == "" {
				return doctor.Check{}, false
			}
			lastUpdateAt, _ := time.Parse(time.RFC3339Nano, old.LastUpdateAt)
			return doctor.PriceFreshnessCheck(usage.PriceFreshnessInputs{
				BasisAt: basisAt, AgeBasis: old.AgeBasis,
				LastUpdateOutcome: old.LastUpdateOutcome, LastUpdateAt: lastUpdateAt,
			}, s.now()), true
		default:
			return checker.LockCheck(old.Name)
		}
	})
}

// replaceHealthRows adjusts the summary by the status delta of replaced rows,
// preserving unrepresented counts and empty/sparse snapshots.
//
// Each replaced check is accounted once, however many rows name it. Doctor
// writes one row per check here, so repeated rows in a sparse or older publication
// cannot all be attributed to the summary: only the smallest contribution
// among them is removed, the rest stays as unattributed counts, and the check
// is served as a single fresh row.
//
// Every row still served is visible, so its known contribution is a floor of
// the summary: an old row is deducted only from what the summary holds
// beyond the retained rows, never from another visible warning or error.
// Persisted counts are accepted as non-negative and adjusted without
// wrapping near the int limit.
func replaceHealthRows(health *HealthSnapshot, replacement func(HealthCheck) (doctor.Check, bool)) {
	if !health.Available || len(health.Checks) == 0 {
		return
	}
	type rowAccount struct {
		oldP, oldW, oldE int
		oldKnown         bool
		newP, newW, newE int
		newKnown         bool
	}
	checks := make([]HealthCheck, 0, len(health.Checks))
	accounts := map[string]*rowAccount{}
	var order []string
	// Known contribution of the rows served unchanged.
	var keptP, keptW, keptE int
	for _, oldCheck := range health.Checks {
		oldP, oldW, oldE, oldKnown := healthCheckSummaryDelta(oldCheck.Status)
		if account, seen := accounts[oldCheck.Name]; seen {
			// A repeated row of an already replaced check: keep only what
			// every copy certainly contributed.
			account.oldKnown = account.oldKnown && oldKnown
			account.oldP, account.oldW, account.oldE = min(account.oldP, oldP), min(account.oldW, oldW), min(account.oldE, oldE)
			continue
		}
		fresh, ok := replacement(oldCheck)
		if !ok {
			checks = append(checks, oldCheck)
			keptP, keptW, keptE = keptP+oldP, keptW+oldW, keptE+oldE
			continue
		}
		newCheck := healthCheck(fresh)
		newP, newW, newE, newKnown := healthCheckSummaryDelta(newCheck.Status)
		accounts[oldCheck.Name] = &rowAccount{
			oldP: oldP, oldW: oldW, oldE: oldE, oldKnown: oldKnown,
			newP: newP, newW: newW, newE: newE, newKnown: newKnown,
		}
		order = append(order, oldCheck.Name)
		checks = append(checks, newCheck)
	}
	if len(order) == 0 {
		return
	}
	var deltaProblems, deltaWarnings, deltaErrors int
	for _, name := range order {
		account := accounts[name]
		if account.newKnown {
			// Replacement rows are visible too and join the floor.
			keptP, keptW, keptE = keptP+account.newP, keptW+account.newW, keptE+account.newE
		}
		if account.oldKnown && account.newKnown {
			deltaProblems += account.newP - account.oldP
			deltaWarnings += account.newW - account.oldW
			deltaErrors += account.newE - account.oldE
		} else if account.newKnown && !account.oldKnown && account.newP > 0 {
			// Unknown prior row status cannot justify decrementing counts,
			// but a newly observed problem must still surface.
			deltaProblems += account.newP
			deltaWarnings += account.newW
			deltaErrors += account.newE
		}
	}
	health.Checks = checks
	warnings := max(addSummaryCount(health.Warnings, deltaWarnings), keptW)
	errCount := max(addSummaryCount(health.Errors, deltaErrors), keptE)
	problems := max(addSummaryCount(health.Problems, deltaProblems), keptP, addSummaryCount(warnings, errCount))
	health.Warnings = warnings
	health.Errors = errCount
	health.Problems = problems

	// A refreshed row can change the status even when a sparse summary stays at zero.
	hasErrorCheck, hasNonOKCheck := false, false
	for _, check := range checks {
		if check.Status != "ok" {
			hasNonOKCheck = true
			if check.Status == "error" {
				hasErrorCheck = true
			}
		}
	}
	switch {
	case errCount > 0 || hasErrorCheck:
		health.Healthy = false
		health.Status = "unhealthy"
	case problems > 0 || warnings > 0 || hasNonOKCheck:
		health.Healthy = false
		health.Status = "degraded"
	default:
		health.Healthy = true
		health.Status = "healthy"
	}
}

// addSummaryCount adjusts a persisted summary count by delta. The count is
// accepted as non-negative and the result saturates at the int limit instead
// of wrapping, so a large or malformed count never reads as healthy.
func addSummaryCount(count, delta int) int {
	count = max(0, count)
	if delta > 0 && count > math.MaxInt-delta {
		return math.MaxInt
	}
	return max(0, count+delta)
}

func healthCheckSummaryDelta(status string) (problems, warnings, errCount int, known bool) {
	switch status {
	case "ok":
		return 0, 0, 0, true
	case "warning":
		return 1, 1, 0, true
	case "error":
		return 1, 0, 1, true
	default:
		return 0, 0, 0, false
	}
}

func healthCheck(check doctor.Check) HealthCheck {
	hc := HealthCheck{
		Name: check.Name, Status: check.Status, Code: check.Code,
		Count: check.Count, SupportedCount: check.SupportedCount, Recovery: check.Recovery,
		BasisAt: check.BasisAt, AgeBasis: check.AgeBasis,
		LastUpdateOutcome: check.LastUpdateOutcome, LastUpdateAt: check.LastUpdateAt,
	}
	if check.Resource != "" {
		res := check.Resource
		hc.Resource = &res
	}
	if check.Reason != "" {
		reason := check.Reason
		hc.Reason = &reason
	}
	if check.ActionKind != "" && check.ActionKind != "null" {
		actionKind := string(check.ActionKind)
		hc.ActionKind = &actionKind
	}
	if check.DiagnosticCommand != "" {
		diag := check.DiagnosticCommand
		hc.DiagnosticCommand = &diag
	}
	if check.ManualPrerequisite != "" {
		prereq := check.ManualPrerequisite
		hc.ManualPrerequisite = &prereq
	}
	return hc
}

func nonNilMap(values map[string]int64) map[string]int64 {
	if values == nil {
		return map[string]int64{}
	}
	return values
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
