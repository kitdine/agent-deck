package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
)

// SubscriptionSnapshot is architecture.md C11's additive section. It is also
// the data `agentdeck quota` prints (C12). Available is false only when the
// section could not be built at all; every per-client state, including the
// gate and reading off, is a client record rather than a missing section.
type SubscriptionSnapshot struct {
	Projection      *SubscriptionProjection `json:"projection"`
	Available       bool                    `json:"available"`
	Reading         bool                    `json:"reading"`
	SelectedClients *[]quota.Client         `json:"selected_clients,omitempty"`
	Clients         []SubscriptionClient    `json:"clients"`
	// Presentation is set only on a desktop delivery, never by the public
	// quota command. See DesktopSubscription.
	Presentation *SubscriptionPresentation `json:"presentation,omitempty"`

	transaction *SubscriptionTransaction
}

// SubscriptionClient follows the prototype's quota fixture: an absent field is
// null with a *_reason from C6's closed set. It carries no account identifier
// and no billing balance (C11).
type SubscriptionClient struct {
	// Presentation stays in the process; a delivery carries Delivery and each
	// window's Display instead.
	Presentation         *quota.RetentionProjection  `json:"-"`
	Delivery             *SubscriptionDelivery       `json:"delivery,omitempty"`
	PlanDisplay          *SubscriptionPlan           `json:"plan_display"`
	Identity             *SubscriptionIdentity       `json:"identity"`
	FailureDetail        *string                     `json:"failure_detail"`
	QuotaContext         *SubscriptionContext        `json:"quota_context"`
	Client               string                      `json:"client"`
	Applicable           bool                        `json:"applicable"`
	ApplicableReason     *string                     `json:"applicable_reason"`
	Source               *string                     `json:"source"`
	ObservedAt           *string                     `json:"observed_at"`
	Stale                bool                        `json:"stale"`
	AttributionConfirmed bool                        `json:"attribution_confirmed"`
	Plan                 *string                     `json:"plan"`
	PlanReason           *string                     `json:"plan_reason"`
	Windows              []SubscriptionWindow        `json:"windows"`
	TightestWindowKey    *string                     `json:"tightest_window_key"`
	ResetAllowance       *SubscriptionResetAllowance `json:"reset_allowance"`
	ResetAllowanceReason *string                     `json:"reset_allowance_reason"`
	ObservedResetAt      *string                     `json:"observed_reset_at"`
	Failure              *string                     `json:"failure"`
	CreditsReported      *bool                       `json:"credits_reported,omitempty"`
	CreditsSource        *string                     `json:"credits_source,omitempty"`
}

// SubscriptionWindow keeps the vendor's order within Clients[].Windows (C11).
type SubscriptionWindow struct {
	Key                 string   `json:"key"`
	Label               *string  `json:"label"`
	WindowMinutes       *int     `json:"window_minutes"`
	WindowMinutesReason *string  `json:"window_minutes_reason"`
	UsedPercent         *float64 `json:"used_percent"`
	RemainingAmount     *int64   `json:"remaining_amount,omitempty"`
	PoolKey             *string  `json:"pool_key,omitempty"`
	PrecisionPP         *float64 `json:"precision_pp,omitempty"`
	ResetsAt            *string  `json:"resets_at"`
	// ResetsAtReason is set only when ResetsAt is absent (C6): both adapters
	// leave a window's ResetsAt at its zero value whenever the vendor's own
	// payload omits it, the one cause this can ever have, so it is derived
	// here at projection time rather than persisted through the domain model
	// and store the way WindowMinutesReason's several distinct causes are
	// (Codex PR #5 eleventh review, P2: the menu bar and widget surfaces
	// conditionally omitted the reset time entirely instead of rendering it
	// unavailable with a reason, unlike every other absent field here).
	ResetsAtReason *string `json:"resets_at_reason"`
	// ObservedAt is this window's own observation instant (additive at
	// unchanged WireVersion=1, matching the subscription section itself):
	// the client-level observed_at is derived from the newest window or
	// envelope (BuildSubscription), so a surface that must date the windows
	// it actually displays -- not the client as a whole -- needs each
	// window's own instant, not the client's.
	ObservedAt *string `json:"observed_at"`
	Shared     bool    `json:"shared"`
	// Source is this window's own provenance, additive for the same reason
	// as ObservedAt: a status-line refresh that updates only one Claude
	// window leaves the other stored window from the prose route (C5), and
	// newestWindowSource's single client-level Source would otherwise
	// mislabel it as coming from whichever route reported most recently
	// (Codex PR #5 sixth review, P2).
	Source      *string                    `json:"source"`
	Display     *SubscriptionWindowDisplay `json:"display,omitempty"`
	antigravity bool
}

func (w SubscriptionWindow) MarshalJSON() ([]byte, error) {
	type window SubscriptionWindow
	if !w.antigravity && (w.Source == nil || (*w.Source != string(quota.SourceAntigravityStatusLine) && *w.Source != string(quota.SourceAntigravityQuota))) {
		return json.Marshal(window(w))
	}
	return json.Marshal(struct {
		window
		RemainingAmount *int64   `json:"remaining_amount"`
		PoolKey         *string  `json:"pool_key"`
		PrecisionPP     *float64 `json:"precision_pp"`
	}{window(w), w.RemainingAmount, w.PoolKey, w.PrecisionPP})
}

// SubscriptionResetAllowance is the Codex reset allowance (C6). Credits carry
// no account-scoped credit identifier: Key is positional.
type SubscriptionResetAllowance struct {
	Remaining       *int                      `json:"remaining"`
	RemainingReason *string                   `json:"remaining_reason"`
	Total           *int                      `json:"total"`
	TotalReason     *string                   `json:"total_reason"`
	Credits         []SubscriptionResetCredit `json:"credits"`
}

type SubscriptionResetCredit struct {
	Key       string  `json:"key"`
	Title     string  `json:"title"`
	Status    string  `json:"status"`
	GrantedAt *string `json:"granted_at"`
	ExpiresAt *string `json:"expires_at"`
}

func unavailableSubscription() SubscriptionSnapshot {
	return SubscriptionSnapshot{Reading: true, Clients: []SubscriptionClient{}}
}

// ReadingOffSubscription is the section before any state exists: every
// setting is its default, so reading is off for both clients.
func ReadingOffSubscription() SubscriptionSnapshot {
	clients := make([]SubscriptionClient, 0, 2)
	selected := quota.DefaultSettings().ProbeClients
	for _, client := range selected {
		entry, _ := subscriptionClient(context.Background(), nil, nil, client, false, quota.ReasonProbeDisabled, 0, time.Time{}, nil)
		clients = append(clients, entry)
	}
	return SubscriptionSnapshot{Available: true, Reading: false, Clients: clients, SelectedClients: &selected}
}

// core is nil when it could not be opened under a root that may still be the
// verified one.
func (s Service) loadSubscription(ctx context.Context, root *quota.ReadRoot, core *store.Store, requestID string, result *Result) {
	subscription, err := s.DesktopSubscription(ctx, root, core, requestID)
	if err != nil {
		result.warn("subscription_unavailable")
	}
	result.Snapshot.Subscription = subscription
}

// BuildSubscription assembles the section from core, which may be opened
// read-only: it reads the quota settings, the provider gate's inputs, and the
// stored quota state, and writes nothing.
func (s Service) BuildSubscription(ctx context.Context, core *store.Store, now time.Time) (SubscriptionSnapshot, error) {
	return s.buildSubscription(ctx, core, now, nil, true)
}

// BuildQuotaCommandSubscription uses the stored projection with a gated,
// read-only Claude local overlay for the quota command.
func (s Service) BuildQuotaCommandSubscription(ctx context.Context, core *store.Store, readLocal func(context.Context, *quota.SnapshotReader, []quota.Window) (*quota.ClaudeLocalProjection, error)) (SubscriptionSnapshot, error) {
	s.QuotaCommand = true
	return s.buildSubscription(ctx, core, time.Time{}, readLocal, false)
}

type claudeLocalReader func(context.Context, *quota.SnapshotReader, []quota.Window) (*quota.ClaudeLocalProjection, error)

func (s Service) buildSubscription(ctx context.Context, core *store.Store, now time.Time, readLocal claudeLocalReader, desktop bool) (SubscriptionSnapshot, error) {
	tx, err := core.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return unavailableSubscription(), err
	}
	defer tx.Rollback()
	reader, err := quota.NewSnapshotReader(ctx, tx)
	if err != nil {
		return unavailableSubscription(), err
	}
	version := reader.ReadVersion()
	var stamp *quota.BootStamp
	var observed time.Time
	if desktop && s.QuotaBootStamp != nil {
		stamp = s.QuotaBootStamp()
		if now.IsZero() && s.Now == nil {
			observed = time.Now()
		}
	} else {
		clock := quota.BeginStatusLineCapture()
		stamp, observed = clock.BootStamp(), clock.ObservedAt
	}
	if now.IsZero() {
		now = observed
		if s.Now != nil {
			now = s.Now()
		}
	}
	transaction := &SubscriptionTransaction{CoreEpoch: version.CoreEpoch, Revision: version.Revision}
	unread := unavailableSubscription()
	unread.transaction = transaction
	if version.Schema < quota.MinSchemaVersion {
		return ReadingOffSubscription(), nil
	}
	var projection *SubscriptionProjection
	if stamp != nil {
		transaction.Boot, transaction.Mono = &stamp.Boot, &stamp.Mono
		projection = &SubscriptionProjection{version.CoreEpoch, version.Revision, stamp.Boot, stamp.Mono}
	}
	inputs := subscriptionInputs{tx}
	settings, err := quota.LoadSettings(ctx, inputs)
	if err != nil {
		return unread, err
	}
	projectRetention := desktop && settings.ProbeEnabled && version.Schema >= 36
	reading := quota.ObservationClock{Wall: now}
	if stamp != nil {
		reading.Stamp = *stamp
	}
	project := func(entry *SubscriptionClient, client quota.Client, unknown bool) error {
		if !projectRetention {
			return nil
		}
		var facts quota.RetentionProjection
		if entry.Presentation != nil {
			facts = *entry.Presentation
		} else {
			var err error
			facts, err = reader.DesktopRetention(ctx, s.StateRoot, client, reading, settings.ProbeInterval)
			if err != nil {
				return err
			}
		}
		if client == quota.ClientClaude && entry.Applicable {
			home := s.Home
			if unknown {
				home = ""
			}
			if err := reader.ProjectClaudeDisplay(ctx, home, s.StateRoot, reading, settings.ProbeInterval, &facts); err != nil {
				return err
			}
			if len(facts.Windows) > 0 && !facts.Withdrawn && !facts.Paused {
				entry.QuotaContext = nil
			}
		}
		if unknown {
			entry.Applicable = true
			entry.Identity, entry.Plan, entry.PlanDisplay, entry.ResetAllowance = nil, nil, nil, nil
			entry.CreditsReported, entry.CreditsSource = nil, nil
			facts.Confirmed = false
			projection = nil
			for i := range facts.Windows {
				facts.Windows[i].Confirmed = false
			}
		}
		// Antigravity can report the live route through quota_context before
		// the writer commits the invalidation. Do not merge the old rows back.
		pausedRoute := client == quota.ClientAntigravity && entry.QuotaContext != nil && entry.QuotaContext.Reason == string(quota.InvalidatedNonSubscription)
		if (!entry.Applicable || pausedRoute) && !unknown && !facts.Withdrawn {
			facts.Windows = nil
			facts.Paused = true
			facts.Confirmed = false
		}
		applyDesktopRetention(entry, client, facts, now)
		return nil
	}
	clients := make([]SubscriptionClient, 0, len(settings.ProbeClients))
	for _, client := range settings.ProbeClients {
		if client == quota.ClientAntigravity {
			entry, transient, err := s.subscriptionAntigravity(ctx, reader, tx, settings, reading, projectRetention)
			if err != nil {
				return unread, err
			}
			if transient {
				projection = nil
			}
			if err := project(&entry, client, reasonIsDesktop(entry.ApplicableReason, quota.ReasonRouteUnknown)); err != nil {
				return unread, err
			}
			clients = append(clients, entry)
			continue
		}
		allowed, reason, err := inputs.providerGate(ctx, client, settings.ProbeEnabled, desktop)
		unknown := desktop && settings.ProbeEnabled && err != nil
		if unknown {
			allowed, reason = true, ""
		} else if err != nil {
			return unread, err
		}
		var local claudeLocalReader
		if client == quota.ClientClaude {
			local = readLocal
		}
		entry, err := subscriptionClient(ctx, reader, tx, client, allowed, reason, settings.ProbeInterval, now, local)
		if err != nil {
			return unread, err
		}
		if err := project(&entry, client, unknown); err != nil {
			return unread, err
		}
		clients = append(clients, entry)
	}
	selected := append([]quota.Client{}, settings.ProbeClients...)
	return SubscriptionSnapshot{Available: true, Reading: settings.ProbeEnabled, Clients: clients, Projection: projection, SelectedClients: &selected, transaction: transaction}, nil
}

func reasonIsDesktop(reason *string, want quota.Reason) bool {
	return reason != nil && *reason == string(want)
}

// Rebuild the compatibility card from the same admitted windows. The public
// quota command deliberately retains its own age and parse-failure rules.
func applyDesktopRetention(entry *SubscriptionClient, c quota.Client, facts quota.RetentionProjection, now time.Time) {
	entry.Presentation = &facts
	if facts.Withdrawn || facts.Paused {
		entry.Windows = []SubscriptionWindow{}
		entry.Identity, entry.Plan, entry.PlanDisplay, entry.ResetAllowance = nil, nil, nil, nil
		entry.CreditsReported, entry.CreditsSource = nil, nil
		entry.Source, entry.ObservedAt, entry.TightestWindowKey, entry.ObservedResetAt = nil, nil, nil, nil
		entry.Failure, entry.FailureDetail = nil, nil
		entry.AttributionConfirmed, entry.Stale = false, false
		if facts.KeyState == quota.KeyReplaced {
			entry.QuotaContext = &SubscriptionContext{now.UTC().Format(time.RFC3339Nano), string(quota.InvalidatedIdentityKeyReset)}
		}
		if facts.Paused && entry.Applicable {
			entry.Applicable = false
			entry.ApplicableReason = reasonText(quota.ReasonNonSubscription)
		}
		return
	}
	if len(facts.Windows) == 0 && len(entry.Windows) == 0 && !facts.HasRejection {
		return
	}
	entry.AttributionConfirmed = facts.Confirmed
	if !facts.Confirmed {
		entry.Identity, entry.Plan, entry.PlanDisplay, entry.ResetAllowance = nil, nil, nil, nil
		entry.CreditsReported, entry.CreditsSource = nil, nil
		if entry.PlanReason == nil {
			entry.PlanReason = reasonText(quota.ReasonNotReported)
		}
		if entry.ResetAllowanceReason == nil {
			entry.ResetAllowanceReason = reasonText(quota.ReasonNotReported)
		}
	} else if entry.Identity != nil {
		entry.Identity.QuotaAssociation = optional("confirmed")
	}
	entry.Windows = []SubscriptionWindow{}
	entry.Source, entry.ObservedAt, entry.TightestWindowKey, entry.ObservedResetAt = nil, nil, nil, nil
	entry.Stale = false
	if !facts.Failed {
		entry.Failure, entry.FailureDetail = nil, nil
	} else if entry.Failure == nil {
		entry.Failure = reasonText(quota.ReasonProbeFailed)
	}
	var latest, reset time.Time
	var tight *quota.Window
	for _, row := range facts.Windows {
		w := row.Reading
		item := subscriptionWindow(c, *w)
		if c == quota.ClientAntigravity {
			item.antigravity = true
			item.RemainingAmount, item.PoolKey, item.PrecisionPP = w.RemainingAmount, w.PoolKey, w.PrecisionPP
			if !w.UsedPercentKnown {
				item.UsedPercent = nil
			}
		}
		entry.Windows = append(entry.Windows, item)
		if w.ObservedAt.After(latest) {
			latest = w.ObservedAt
			entry.Source, entry.ObservedAt = sourceText(w.Source), timeText(latest)
		}
		if w.HasObservedResetAt && w.ObservedResetAt.After(reset) {
			reset = w.ObservedResetAt
			entry.ObservedResetAt = timeText(reset)
		}
		if !row.PreviousPeriod && item.UsedPercent != nil && (tight == nil || w.UsedPercent > tight.UsedPercent) {
			tight = w
			entry.TightestWindowKey = &w.WindowKey
		}
		entry.Stale = entry.Stale || row.Expired
	}
}

// subscriptionClient projects one client. Reading off keeps applicable true
// and reports probe_disabled as the failure, as the prototype's reading-off
// variant does; a provider other than official makes the client not
// applicable. A parse failure after the last success presents no figure
// (requirements.md clause 6); a probe failure keeps the last figure with its
// real age (C9).
func subscriptionClient(ctx context.Context, qs *quota.SnapshotReader, tx *sql.Tx, client quota.Client, allowed bool, gateReason quota.Reason, interval time.Duration, now time.Time, readLocal claudeLocalReader) (SubscriptionClient, error) {
	out := SubscriptionClient{
		Client:               string(client),
		Applicable:           true,
		AttributionConfirmed: quota.AttributionConfirmed(client),
		Windows:              []SubscriptionWindow{},
	}
	if client == quota.ClientClaude {
		// Claude reports neither a plan nor a reset allowance (C6).
		out.PlanReason = reasonText(quota.ReasonNotReported)
		out.ResetAllowanceReason = reasonText(quota.ReasonNotReported)
	}
	absent := func(reason quota.Reason) {
		if client == quota.ClientCodex {
			out.PlanReason = reasonText(reason)
		}
		out.ResetAllowanceReason = reasonText(reason)
	}

	if !allowed {
		if gateReason == quota.ReasonProbeDisabled {
			out.Failure = reasonText(gateReason)
		} else {
			out.Applicable = false
			out.ApplicableReason = reasonText(gateReason)
		}
		absent(gateReason)
		return out, nil
	}

	windows, err := qs.Windows(ctx, client)
	if err != nil {
		return SubscriptionClient{}, err
	}
	usage, hasRecord, err := qs.Usage(ctx, client)
	if err != nil {
		return SubscriptionClient{}, err
	}
	if err := projectSubscriptionFacts(ctx, &out, qs, tx, client, usage, now, interval); err != nil {
		return SubscriptionClient{}, err
	}
	if readLocal != nil {
		local, err := readLocal(ctx, qs, windows)
		if err != nil {
			return SubscriptionClient{}, err
		}
		if local != nil {
			windows = local.Windows
			out.Identity = localSubscriptionIdentity(local.Display, local.ReadAt, interval)
			now = local.ReadAt
			switch {
			case local.ChangedAccount || (!local.SameAccount && out.QuotaContext != nil):
				usage, hasRecord = quota.UsageRecord{}, false
				out.QuotaContext = nil
				if len(windows) == 0 {
					return out, nil
				}
			case local.SameAccount:
				if local.HasFileWindows && usage.Claude.Gate == quota.CaptureBlocked {
					out.QuotaContext = nil
				}
			default:
				// No comparable baseline: retain failure information, but
				// never fall back to the stored success as an observation.
				usage.Envelope.ObservedAt = time.Time{}
			}
		}
	}
	if out.QuotaContext != nil && len(windows) == 0 {
		return out, nil
	}
	rec := usage.Envelope
	source, observedAt := newestWindowSource(windows)
	if (client == quota.ClientCodex || len(windows) == 0) && hasRecord && rec.ObservedAt.After(observedAt) {
		source, observedAt = rec.Source, rec.ObservedAt
	}
	// A passive cache read and StatusLine can coexist with a /usage failure.
	// Compare with the actual failed attempt, including manual attempts.
	failed := hasRecord && rec.Failure != "" &&
		!(client == quota.ClientClaude && usage.ClaudeFailureSuperseded(windows))
	if failed && client == quota.ClientClaude && rec.Failure == quota.ReasonParseFailed {
		switch usage.Detail {
		case quota.DetailMissingLine, quota.DetailShapeInvalid, quota.DetailTimezoneUnresolved:
			out.FailureDetail = optional(string(usage.Detail))
		}
	}

	switch {
	case observedAt.IsZero() && !failed:
		out.Failure = reasonText(quota.ReasonNeverProbed)
		absent(quota.ReasonNeverProbed)
		return out, nil
	case failed && (observedAt.IsZero() || rec.Failure == quota.ReasonParseFailed):
		out.Failure = reasonText(rec.Failure)
		// FailureObservedAt, not FailureAt: a manual failure leaves FailureAt
		// untouched to protect the backoff chain (GS-R3-F1), but always
		// carries its own real attempt instant in FailureObservedAt
		// (WC-R2-F1) — requirements.md clause 6's "observation instant of the
		// failed attempt".
		out.ObservedAt = timeText(rec.FailureObservedAt)
		if out.ObservedAt == nil {
			out.ObservedAt = timeText(rec.FailureAt)
		}
		// The envelope records only these probe routes. Retained windows name
		// the last successful observation, not this failure-only attempt.
		failureSource := quota.SourceCodex
		if client == quota.ClientClaude {
			failureSource = quota.SourceClaudeProse
		}
		out.Source = sourceText(failureSource)
		absent(rec.Failure)
		return out, nil
	}

	out.Source = sourceText(source)
	out.ObservedAt = timeText(observedAt)
	out.Stale = quota.Stale(now, windows, interval)
	if failed {
		out.Failure = reasonText(rec.Failure)
	}

	var tightest *quota.Window
	var observedResetAt time.Time
	for i := range windows {
		w := windows[i]
		out.Windows = append(out.Windows, subscriptionWindow(client, w))
		if tightest == nil || w.UsedPercent > tightest.UsedPercent {
			tightest = &windows[i]
		}
		if w.HasObservedResetAt && w.ObservedResetAt.After(observedResetAt) {
			observedResetAt = w.ObservedResetAt
		}
	}
	if tightest != nil {
		key := tightest.WindowKey
		out.TightestWindowKey = &key
	}
	out.ObservedResetAt = timeText(observedResetAt)

	if client == quota.ClientClaude {
		projectWindowAttribution(&out, windows)
	}
	if client == quota.ClientCodex {
		if !hasRecord || rec.ObservedAt.IsZero() {
			absent(quota.ReasonNotReported)
		} else {
			if rec.Plan != "" {
				out.Plan = &rec.Plan
			} else {
				out.PlanReason = reasonText(reasonOr(rec.PlanReason, quota.ReasonNotReported))
			}
			if rec.ResetAllowanceReason != "" {
				out.ResetAllowanceReason = reasonText(rec.ResetAllowanceReason)
			} else {
				out.ResetAllowance = resetAllowance(rec.ResetAllowance)
			}
		}
	}
	return out, nil
}

// newestWindowSource uses the same per-client precedence as persistence.
func newestWindowSource(windows []quota.Window) (quota.Source, time.Time) {
	var best quota.Observation
	for _, w := range windows {
		current := quota.Observation{Source: w.Source, ObservedAt: w.ObservedAt}
		if quota.Accept(best, current) {
			best = current
		}
	}
	return best.Source, best.ObservedAt
}

func subscriptionWindow(client quota.Client, w quota.Window) SubscriptionWindow {
	out := SubscriptionWindow{Key: w.WindowKey, UsedPercent: &w.UsedPercent, ResetsAt: timeText(w.ResetsAt), ObservedAt: timeText(w.ObservedAt), Source: sourceText(w.Source)}
	// Only registered account-wide windows have shared-pool evidence.
	switch client {
	case quota.ClientCodex:
		out.Shared = w.WindowKey == "codex" || w.WindowKey == "codex_secondary"
	case quota.ClientClaude:
		out.Shared = w.WindowKey == quota.ClaudeWindowFiveHour || w.WindowKey == quota.ClaudeWindowSevenDay
	}
	if w.Label != "" {
		label := w.Label
		out.Label = &label
	}
	if w.WindowMinutesReason != "" {
		out.WindowMinutesReason = reasonText(w.WindowMinutesReason)
	} else {
		minutes := w.WindowMinutes
		out.WindowMinutes = &minutes
	}
	if w.ResetsAt.IsZero() {
		out.ResetsAtReason = reasonText(quota.ReasonNotReported)
	}
	return out
}

func resetAllowance(allowance quota.ResetAllowance) *SubscriptionResetAllowance {
	out := &SubscriptionResetAllowance{Credits: []SubscriptionResetCredit{}}
	if allowance.HasRemaining {
		remaining := allowance.Remaining
		out.Remaining = &remaining
	} else {
		out.RemainingReason = reasonText(quota.ReasonNotReported)
	}
	if allowance.TotalReason != "" {
		out.TotalReason = reasonText(allowance.TotalReason)
	} else {
		total := allowance.Total
		out.Total = &total
	}
	for i, credit := range allowance.Credits {
		out.Credits = append(out.Credits, SubscriptionResetCredit{
			Key:       fmt.Sprintf("c%d", i+1),
			Title:     credit.Title,
			Status:    credit.Status,
			GrantedAt: timeText(credit.GrantedAt),
			ExpiresAt: timeText(credit.ExpiresAt),
		})
	}
	return out
}

// sourceText maps the domain's route names to the wire names the prototype
// fixes, so the surfaces read the vocabulary they were designed against.
func sourceText(source quota.Source) *string {
	var name string
	switch source {
	case quota.SourceCodex:
		name = "codex_app_server"
	case quota.SourceClaudeStatusLine:
		name = "claude_statusline"
	case quota.SourceClaudeProse:
		name = "claude_usage_prose"
	case quota.SourceClaudeLocalCache:
		name = "claude_local_cache"
	case quota.SourceAntigravityStatusLine, quota.SourceAntigravityQuota:
		name = string(source)
	default:
		return nil
	}
	return &name
}

func reasonText(reason quota.Reason) *string {
	if reason == "" {
		return nil
	}
	text := string(reason)
	return &text
}

func reasonOr(reason, fallback quota.Reason) quota.Reason {
	if reason == "" {
		return fallback
	}
	return reason
}

func timeText(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	text := t.UTC().Format(time.RFC3339Nano)
	return &text
}
