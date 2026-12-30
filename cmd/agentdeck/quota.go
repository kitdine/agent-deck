package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usagehook"
)

// quotaMaxBackoff bounds C9's geometric backoff for the desktop quota refresh.
const quotaMaxBackoff = time.Hour

// Seam so tests never spawn a real client. The helper posts no notification:
// due alerts are returned to the app, which delivers them (C10).
var quotaRefreshService = func(stateRoot, home string) desktop.Service {
	return desktop.Service{StateRoot: stateRoot, Home: home}
}

var quotaExecutable = os.Executable

// Seamed only so the failed-persistence rollback can be exercised without
// corrupting a real SQLite database in a command test.
var saveQuotaStatusLineSettings = quota.SaveSettings

// Seamed only so a command test can assert a no-op quota-settings read never
// calls this, without corrupting a real SQLite database.
var saveQuotaSettings = quota.SaveSettings

var readQuotaClaudeLocal = (*quota.SnapshotReader).ReadClaudeLocalProjection
var quotaCommandNow = time.Now

func newQuotaCommand(opts *commandOptions) *cobra.Command {
	command := &cobra.Command{
		Use:   "quota",
		Short: "Show subscription quota",
		Long: "Show each client's subscription quota: the gate, source, freshness, windows, and reset allowance. " +
			"It reads stored state and, when allowed, the Claude local cache file. It probes no client and writes nothing.",
		Example: "  agentdeck quota\n  agentdeck --format json quota",
		Args:    exactArgs(0),
		RunE: func(command *cobra.Command, _ []string) error {
			return runQuota(command.Context(), opts)
		},
	}
	command.AddCommand(newQuotaCaptureCommand(opts), newLocalQuotaSampleCommand(opts))
	return command
}

// runQuota is C12. The gate and probe failures are payload states at exit 0;
// only a condition that prevents producing a payload returns an error.
func runQuota(ctx context.Context, opts *commandOptions) error {
	if opts.format != "text" && opts.format != "json" {
		return &inputError{err: errors.New("quota supports only text or json format")}
	}
	subscription, err := loadQuotaSubscription(ctx, opts)
	if err != nil {
		return err
	}
	if opts.format == "json" {
		return writeResult(opts.stdout, opts.format, "quota", subscription)
	}
	return renderQuotaText(opts.stdout, subscription)
}

func loadQuotaSubscription(ctx context.Context, opts *commandOptions) (desktop.SubscriptionSnapshot, error) {
	stateRoot, err := opts.stateRoot()
	if err != nil {
		return desktop.SubscriptionSnapshot{}, err
	}
	home, err := userHomeDir()
	if err != nil {
		return desktop.SubscriptionSnapshot{}, err
	}
	if _, err := os.Stat(filepath.Join(stateRoot, "agentdeck.sqlite3")); errors.Is(err, os.ErrNotExist) {
		// A fresh installation has no state: every setting is its default, so
		// reading is off (requirements.md clause 1).
		return desktop.ReadingOffSubscription(), nil
	}
	core, err := store.OpenReadOnly(ctx, stateRoot)
	if err != nil {
		return desktop.SubscriptionSnapshot{}, err
	}
	defer core.Close()
	service := desktop.Service{Home: home, StateRoot: stateRoot, Now: quotaCommandNow}
	return service.BuildQuotaCommandSubscription(ctx, core, func(ctx context.Context, reader *quota.SnapshotReader, windows []quota.Window) (*quota.ClaudeLocalProjection, error) {
		return readQuotaClaudeLocal(reader, ctx, home, stateRoot, windows, quotaCommandNow)
	})
}

func renderQuotaText(w io.Writer, subscription desktop.SubscriptionSnapshot) error {
	var b strings.Builder
	if !subscription.Available {
		b.WriteString("Subscription quota is unavailable.\n")
	}
	for i, client := range subscription.Clients {
		if i > 0 {
			b.WriteString("\n")
		}
		name := quotaClientName(client.Client)
		if !client.Applicable {
			fmt.Fprintf(&b, "%s: not applicable, %s\n", name, quotaReasonPhrase(client.ApplicableReason))
			continue
		}
		var creditsLine string
		if client.CreditsReported != nil && *client.CreditsReported && client.CreditsSource != nil {
			creditsLine = fmt.Sprintf("  Credits: reported  (via %s)\n", *client.CreditsSource)
		}
		if client.Failure != nil && client.QuotaContext == nil && len(client.Windows) == 0 {
			fmt.Fprintf(&b, "%s: no figures, %s", name, quotaReasonPhrase(client.Failure))
			if client.ObservedAt != nil && *client.Failure != string(quota.ReasonSignedOut) {
				fmt.Fprintf(&b, " (attempted %s)", renderDisplayTimeWithZone(*client.ObservedAt))
			}
			b.WriteString("\n")
			b.WriteString(creditsLine)
			continue
		}
		header := []string{name}
		if client.Plan != nil {
			header = append(header, "plan "+*client.Plan)
		} else if client.PlanReason != nil {
			// Codex PR #5 sixth review, P2: a nil Plan with a PlanReason (e.g.
			// Codex omitting planType, or Claude's always-unsupported plan)
			// must still surface the field as unavailable with its reason,
			// matching the quota contract, instead of silently omitting it.
			header = append(header, "plan "+quotaReasonPhrase(client.PlanReason))
		}
		if client.Source != nil {
			header = append(header, "via "+quotaSourceName(*client.Source))
		}
		if client.ObservedAt != nil {
			header = append(header, "observed "+renderDisplayTimeWithZone(*client.ObservedAt))
		}
		if client.Stale {
			header = append(header, "stale")
		}
		if client.Failure != nil {
			header = append(header, "last "+quotaReasonPhrase(client.Failure))
		}
		b.WriteString(strings.Join(header, ", ") + "\n")
		if !client.AttributionConfirmed {
			b.WriteString("  account attribution cannot be confirmed\n")
		}
		for _, window := range client.Windows {
			resets := "reset time not reported"
			if window.ResetsAt != nil {
				resets = "resets " + renderDisplayTimeWithZone(*window.ResetsAt)
			}
			marker := ""
			if client.TightestWindowKey != nil && *client.TightestWindowKey == window.Key {
				marker = "  tightest"
			}
			percent := "    —"
			if window.UsedPercent != nil {
				percent = quotaPercentText(*window.UsedPercent)
			}
			fmt.Fprintf(&b, "  %-32s %s  %s%s", quotaWindowName(window), percent, resets, marker)
			// Codex PR #5 sixth review, P2: a partial mixed-age Claude update
			// can leave one window observed well before the client-level
			// timestamp above; print each window's own instant rather than
			// let it be read as observed then too.
			if window.ObservedAt != nil {
				fmt.Fprintf(&b, "  (observed %s)", renderDisplayTimeWithZone(*window.ObservedAt))
			}
			// Codex PR #5 ninth review, P2: the same partial mixed-age
			// update can leave one window from a different route than the
			// header's newest-source label; print each row's own source.
			if window.Source != nil {
				fmt.Fprintf(&b, "  (via %s)", quotaSourceName(*window.Source))
			}
			b.WriteString("\n")
		}
		// No readable count means no line: a reason alone reads as a figure.
		if allowance := client.ResetAllowance; allowance != nil && (allowance.Remaining != nil || allowance.Total != nil) {
			var details []string
			if allowance.Remaining != nil {
				details = append(details, fmt.Sprintf("%d remaining", *allowance.Remaining))
			} else if allowance.RemainingReason != nil {
				details = append(details, "remaining "+quotaReasonPhrase(allowance.RemainingReason))
			}
			if allowance.Total != nil {
				details = append(details, fmt.Sprintf("%d total", *allowance.Total))
			} else if allowance.TotalReason != nil {
				details = append(details, "total "+quotaReasonPhrase(allowance.TotalReason))
			}
			fmt.Fprintf(&b, "  reset allowance: %s\n", strings.Join(details, ", "))
		}
		if client.ObservedResetAt != nil {
			fmt.Fprintf(&b, "  last observed reset: %s\n", renderDisplayTimeWithZone(*client.ObservedResetAt))
		}
		b.WriteString(creditsLine)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func quotaClientName(client string) string {
	switch client {
	case "codex":
		return "Codex"
	case "claude":
		return "Claude"
	case "antigravity":
		return "Antigravity"
	default:
		return client
	}
}

func quotaSourceName(source string) string {
	switch quota.Source(source) {
	case quota.SourceAntigravityStatusLine:
		return "Antigravity status line"
	case quota.SourceAntigravityQuota:
		return "Antigravity /quota"
	default:
		return source
	}
}

func quotaReasonPhrase(reason *string) string {
	if reason == nil {
		return "unknown"
	}
	switch quota.Reason(*reason) {
	case quota.ReasonProbeDisabled:
		return "quota reading is off"
	case quota.ReasonNotOfficial:
		return "provider is not official"
	case quota.ReasonNeverProbed:
		return "not yet observed"
	case quota.ReasonProbeFailed:
		return "probe failed"
	case quota.ReasonParseFailed:
		return "output not recognized"
	case quota.ReasonNotConsented:
		return "status-line route not consented"
	case quota.ReasonNotReported:
		return "not reported"
	case quota.ReasonNonSubscription:
		return "Gemini API key mode"
	case quota.ReasonRouteConflict:
		return "non-personal subscription route"
	case quota.ReasonRouteUnknown:
		return "personal subscription route could not be verified"
	case quota.ReasonSignedOut:
		return "not signed in"
	default:
		return *reason
	}
}

// quotaPercentText renders usedPercent with only as much precision as the
// value actually needs. Codex PR #5 ninth review, P2: a structured Claude
// observation can carry a fractional usedPercent, and a flat "%4.0f%%"
// rounds a value like 89.6 up to a displayed "90%" that has not actually
// crossed the 90% threshold this same text implies.
func quotaPercentText(value float64) string {
	if math.Abs(math.Round(value)-value) < 0.05 {
		return fmt.Sprintf("%4.0f%%", value)
	}
	return fmt.Sprintf("%5.1f%%", value)
}

// quotaWindowName labels a window from its vendor label and length. The
// window key is opaque and never shown (C6).
func quotaWindowName(window desktop.SubscriptionWindow) string {
	length := ""
	if window.WindowMinutes != nil {
		minutes := *window.WindowMinutes
		switch {
		case minutes%1440 == 0:
			length = fmt.Sprintf("%d-day", minutes/1440)
		case minutes%60 == 0:
			length = fmt.Sprintf("%d-hour", minutes/60)
		default:
			length = fmt.Sprintf("%d-minute", minutes)
		}
	}
	switch {
	case window.Label != nil && length != "":
		return fmt.Sprintf("%s (%s)", *window.Label, length)
	case window.Label != nil:
		return *window.Label
	case length != "":
		return length + " window"
	default:
		return "window"
	}
}

// quotaAgentDeckCommand is the command registered in Claude's statusLine,
// built the same way as the usage hook's so RestoreStatusLine recognizes it.
func quotaAgentDeckCommand(opts *commandOptions) string {
	command := "agentdeck"
	if executable, err := quotaExecutable(); err == nil && filepath.Base(executable) == "agentdeck" {
		// Direct-download installs do not create a global `agentdeck` symlink.
		// The running embedded helper is nevertheless executable at this stable
		// bundle path, so register that exact path with shell-safe quoting.
		command = shellQuote(bundledHelperPath(executable))
	}
	if opts.stateDir != "" {
		// Codex PR #5 fifth review, P2: this command is persisted into
		// Claude's settings.json and invoked later from whatever working
		// directory Claude's own session or project happens to have at
		// refresh time, not this process's. A relative --state-dir would
		// then resolve against that different directory and open the wrong
		// (or a nonexistent) state root. filepath.Abs resolves against this
		// process's cwd, while it is still known; an already-absolute path
		// passes through unchanged. A resolution failure falls back to the
		// original value rather than silently dropping --state-dir.
		stateDir := opts.stateDir
		if abs, err := filepath.Abs(stateDir); err == nil {
			stateDir = abs
		}
		command += " --state-dir " + shellQuote(stateDir)
	}
	return command
}

// bundledHelperPath maps a link to the helper inside an app bundle onto the
// helper itself, so consent given through the Homebrew Cask link registers the
// same command the app registers. Any other link is kept as invoked: a formula
// link resolves into a versioned Cellar path that an upgrade removes.
func bundledHelperPath(executable string) string {
	// Only the link itself is followed, never a symlinked parent directory, so
	// a helper reached through a link and one run by its own path are spelled
	// the same way.
	resolved := executable
	for hops := 0; ; hops++ {
		info, err := os.Lstat(resolved)
		if err != nil {
			return executable
		}
		if info.Mode()&os.ModeSymlink == 0 {
			break
		}
		target, err := os.Readlink(resolved)
		if err != nil || hops == 8 {
			return executable
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(resolved), target)
		}
		resolved = filepath.Clean(target)
	}
	if resolved == executable || !filepath.IsAbs(resolved) || filepath.Base(resolved) != "agentdeck" {
		return executable
	}
	helpers := filepath.Dir(resolved)
	contents := filepath.Dir(helpers)
	if filepath.Base(helpers) != "Helpers" || filepath.Base(contents) != "Contents" || filepath.Ext(filepath.Dir(contents)) != ".app" {
		return executable
	}
	return resolved
}

func quotaStatusLineManager(opts *commandOptions, stateRoot string) (*usagehook.Manager, error) {
	home, err := userHomeDir()
	if err != nil {
		return nil, err
	}
	executable, _ := quotaExecutable()
	return usagehook.New(usagehook.Environment{Home: home, AgentDeckCommand: quotaAgentDeckCommand(opts), StateDir: stateRoot, Executable: executable}), nil
}

type desktopQuotaRefreshResult struct {
	StateRootID  string              `json:"state_root_id,omitempty"`
	StateRootIDs map[string]string   `json:"state_root_ids,omitempty"`
	GateReasons  map[string]*string  `json:"gate_reasons"`
	Alerts       []desktopQuotaAlert `json:"alerts"`
}

// desktopQuotaAlert is one due notice for the app to post (C10). Threshold is
// present only for a threshold notice; label is the vendor's window label, and
// window_minutes is null when the length is not reported.
type desktopQuotaAlert struct {
	Generation    quota.Generation `json:"generation"`
	ID            string           `json:"id"`
	Kind          string           `json:"kind"`
	Client        string           `json:"client"`
	Label         string           `json:"label,omitempty"`
	WindowMinutes *int             `json:"window_minutes"`
	UsedPercent   float64          `json:"used_percent"`
	Threshold     *float64         `json:"threshold,omitempty"`
}

func desktopQuotaAlertEnvelope(ctx context.Context, ledger *quota.Store, cycle quota.RefreshCycle, guards quota.RefreshDeliveryGuards, home string, settings quota.Settings, outcome quota.RefreshOutcome, now time.Time) (desktopQuotaRefreshResult, error) {
	// Do not start a prune that can consume the time reserved for output.
	// Keep the gate reasons and a valid empty envelope on this fail-open path.
	budgetOK := true
	if d, ok := ctx.Deadline(); ok {
		budgetOK = ctx.Err() == nil && time.Until(d) >= quota.RefreshReportBudget
	}
	ctx, cancel := context.WithTimeout(ctx, quota.RefreshReportBudget)
	defer cancel()
	proofs := make(map[quota.Client]quota.AlertDeliveryProof)
	rootIDs := make(map[string]string)
	alertClients := make(map[quota.Client]bool)
	var errs []error
	if outcome.AllowsAlerts(quota.ClientCodex) {
		alertClients[quota.ClientCodex] = true
	}
	guarded := [...]quota.Client{quota.ClientClaude, quota.ClientAntigravity}
	var due []quota.DueAlert
	if budgetOK {
		for _, client := range guarded {
			if !outcome.AllowsAlerts(client) {
				continue
			}
			proof, err := ledger.AlertDeliveryProof(ctx, cycle, guards[client], client, home, desktop.ClaudeAlertProviderEligible)
			if err != nil {
				errs = append(errs, err)
			} else if proof.StateRootID != "" {
				proofs[client], alertClients[client] = proof, true
			}
		}
		var err error
		due, err = quota.DueAlerts(ctx, ledger, settings.ProbeEnabled, alertClients, settings.AlertConfig(), now)
		errs = append(errs, err)
		for _, client := range guarded {
			if before, ok := proofs[client]; ok {
				after, err := ledger.AlertDeliveryProof(ctx, cycle, guards[client], client, home, desktop.ClaudeAlertProviderEligible)
				if err == nil && before != after {
					err = quota.ErrQuotaDeliveryUnavailable
				}
				if err != nil {
					delete(proofs, client)
					errs = append(errs, err)
				}
			}
		}
	} else {
		errs = append(errs, store.ErrStateBusy)
	}
	alerts := make([]desktopQuotaAlert, 0, len(due))
	for _, alert := range due {
		if alert.Client != quota.ClientCodex {
			proof, ok := proofs[alert.Client]
			if !ok || alert.Generation != proof.Generation {
				continue
			}
			rootIDs[string(alert.Client)] = proof.StateRootID
		}
		item := desktopQuotaAlert{ID: alert.ID, Kind: string(alert.Kind), Client: string(alert.Client), Label: alert.Label, UsedPercent: alert.UsedPercent, Generation: alert.Generation}
		if alert.WindowMinutes > 0 {
			minutes := alert.WindowMinutes
			item.WindowMinutes = &minutes
		}
		if alert.Kind == quota.AlertThreshold {
			threshold := alert.Threshold
			item.Threshold = &threshold
		}
		alerts = append(alerts, item)
	}
	result := desktopQuotaRefreshResult{StateRootID: rootIDs[string(quota.ClientClaude)], StateRootIDs: rootIDs, Alerts: alerts, GateReasons: map[string]*string{}}
	for client, reason := range outcome.GateReasons {
		var text *string
		if reason != "" {
			value := string(reason)
			text = &value
		}
		result.GateReasons[string(client)] = text
	}
	return result, errors.Join(errs...)
}

func newDesktopQuotaRefreshCommand(opts *commandOptions) *cobra.Command {
	var manual, localOnly, legacyManual bool
	command := &cobra.Command{
		Use:   "quota-refresh",
		Short: "Probe subscription quota per the stored settings, then evaluate quota alerts",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if opts.format != "json" {
				return &inputError{err: errors.New("desktop quota-refresh requires --format json")}
			}
			for _, pair := range [][2]string{{"local-only", "manual"}, {"local-only", "legacy-manual"}, {"manual", "legacy-manual"}} {
				if cmd.Flags().Changed(pair[0]) && cmd.Flags().Changed(pair[1]) {
					return &inputError{err: fmt.Errorf("desktop quota-refresh: --%s and --%s cannot be combined", pair[0], pair[1])}
				}
			}
			trigger := quota.TriggerBackground
			switch {
			case manual:
				trigger = quota.TriggerManual
			case legacyManual:
				trigger = quota.TriggerLegacyManual
			case localOnly:
				trigger = quota.TriggerLocalOnly
			}
			return runDesktopQuotaRefresh(cmd.Context(), opts, trigger)
		},
	}
	command.Flags().BoolVar(&manual, "manual", false, "A user-initiated refresh: bypass the quota interval and backoff")
	command.Flags().BoolVar(&localOnly, "local-only", false, "Refresh from local quota sources without running probes")
	command.Flags().BoolVar(&legacyManual, "legacy-manual", false, "Refresh Codex and Claude using the manual policy")
	_ = command.Flags().MarkHidden("legacy-manual")
	return command
}

// desktopQuotaSnapshotTimeout bounds the read-only helper on its own. It
// takes no lock and runs no client.
const desktopQuotaSnapshotTimeout = 10 * time.Second

type desktopQuotaSnapshotResult struct {
	WireVersion  int                          `json:"wire_version"`
	Subscription desktop.SubscriptionSnapshot `json:"subscription"`
}

// newDesktopQuotaSnapshotCommand is the App's read of the quota section
// between full refreshes. It never probes, scans, migrates or writes.
func newDesktopQuotaSnapshotCommand(opts *commandOptions) *cobra.Command {
	wireVersion := desktop.WireVersion
	var requestID string
	command := &cobra.Command{
		Use:         "quota-snapshot",
		Short:       "Read the desktop quota section from committed state",
		Hidden:      true,
		Annotations: map[string]string{internalRuntimeSurfaceOnlyAnnotation: "true"},
		Args:        exactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if opts.format != "json" {
				return &inputError{err: errors.New("desktop quota-snapshot requires --format json")}
			}
			if wireVersion != desktop.WireVersion {
				return &inputError{err: fmt.Errorf("%w: got %d, supported %d", desktop.ErrUnsupportedWireVersion, wireVersion, desktop.WireVersion)}
			}
			if cmd.Flags().Changed("request-id") && !desktop.ValidRequestID(requestID) {
				return &inputError{err: errors.New("desktop quota-snapshot: --request-id must be 1 to 128 printable ASCII characters without spaces")}
			}
			return runDesktopQuotaSnapshot(cmd.Context(), opts, requestID)
		},
	}
	command.Flags().IntVar(&wireVersion, "wire-version", desktop.WireVersion, "Desktop wire-contract version")
	command.Flags().StringVar(&requestID, "request-id", "", "An opaque id returned unchanged with the result")
	return command
}

func runDesktopQuotaSnapshot(ctx context.Context, opts *commandOptions, requestID string) error {
	ctx, cancel := context.WithTimeout(ctx, desktopQuotaSnapshotTimeout)
	defer cancel()
	stateRoot, err := opts.stateRoot()
	if err != nil {
		return err
	}
	home, err := userHomeDir()
	if err != nil {
		return err
	}
	// A root or core that cannot be read is an answer the App must tell apart
	// from a failed helper, so neither is a command error.
	root, _ := quota.OpenReadRoot(stateRoot)
	defer root.Close()
	var core *store.Store
	if root != nil {
		if core, err = store.OpenReadOnly(ctx, stateRoot); err != nil {
			core = nil
		} else {
			defer core.Close()
		}
	}
	section, err := quotaRefreshService(stateRoot, home).DesktopSubscription(ctx, root, core, requestID)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	warnings := []string{}
	if errors.Is(err, desktop.ErrSubscriptionRootUnverified) {
		warnings = append(warnings, "state_root_unverified")
	} else if err != nil {
		warnings = append(warnings, "subscription_unavailable")
	}
	return writeEnvelope(opts.stdout, opts.format, "desktop.quota-snapshot", desktopQuotaSnapshotResult{WireVersion: desktop.WireVersion, Subscription: section}, len(warnings) > 0, warnings)
}

// desktopQuotaDeadline is the end of the App's action, which has already spent
// part of its budget on finding and pairing this helper. It is zero for a
// command run by a person.
func desktopQuotaDeadline() (time.Time, error) {
	raw := os.Getenv("AGENTDECK_QUOTA_BUDGET_MS")
	if raw == "" {
		return time.Time{}, nil
	}
	ms, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || ms <= 0 || ms > quota.RefreshTimeout.Milliseconds() {
		return time.Time{}, &inputError{err: errors.New("invalid desktop quota refresh budget")}
	}
	return time.Now().Add(time.Duration(ms) * time.Millisecond), nil
}

// quotaQuerySignals ends a query with its command. The App stops a helper with
// SIGTERM; one that died at once would leave the client it started running.
// The App can send the signal twice, so a second one is ignored as well.
func quotaQuerySignals(ctx context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
}

func runDesktopQuotaRefresh(ctx context.Context, opts *commandOptions, trigger quota.Trigger) error {
	deadline, err := desktopQuotaDeadline()
	if err != nil {
		return err
	}
	var idle desktopQuotaRefreshResult
	if settled, err := opts.settleStored(ctx, func(core *store.Store) (done bool, err error) {
		idle, done = idleDesktopQuotaRefresh(ctx, core, trigger)
		return done, nil
	}); err != nil {
		return err
	} else if settled {
		return writeEnvelope(opts.stdout, opts.format, "desktop.quota-refresh", idle, false, []string{})
	}
	// An upgrade takes longer than a refresh may, and none is cut short for one.
	stateRoot, err := opts.upgradedStateRoot(ctx)
	if err != nil {
		return err
	}
	if deadline.IsZero() {
		deadline = time.Now().Add(quota.RefreshTimeout)
	}
	ctx, stop := quotaQuerySignals(ctx)
	defer stop()
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if quota.RefreshLockWait(ctx) <= 0 {
		return store.ErrStateBusy
	}
	root, err := quota.OpenRefreshCore(ctx, stateRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	result, warnings, err := collectDesktopQuotaRefresh(ctx, root, trigger)
	if err != nil {
		return err
	}
	return writeEnvelope(opts.stdout, opts.format, "desktop.quota-refresh", result, len(warnings) > 0, warnings)
}

// idleDesktopQuotaRefresh is collectDesktopQuotaRefresh for an older core, as
// long as no client may be read and no alert is recorded.
func idleDesktopQuotaRefresh(ctx context.Context, core *store.Store, trigger quota.Trigger) (result desktopQuotaRefreshResult, idle bool) {
	home, err := userHomeDir()
	if err != nil {
		return result, false
	}
	settings, err := quota.LoadSettings(ctx, core)
	if err != nil {
		return result, false
	}
	outcome, idle := quotaRefreshService("", home).IdleQuotaRefresh(ctx, core, home, settings)
	if !idle {
		return result, false
	}
	if trigger == quota.TriggerLocalOnly {
		outcome.GateReasons[quota.ClientCodex] = quota.ReasonProbeDisabled
	}
	result, err = desktopQuotaAlertEnvelope(ctx, quota.NewStore(core.DB), quota.RefreshCycle{}, nil, home, settings, outcome, time.Now())
	return result, err == nil
}

func collectDesktopQuotaRefresh(ctx context.Context, root *quota.RefreshCore, trigger quota.Trigger) (result desktopQuotaRefreshResult, warnings []string, err error) {
	core := root.Core()
	// AcquireQuotaRefreshLock intentionally returns plain ErrStateBusy without wrapping
	// it in ErrLockContention. On contention, the command error path projects it as
	// resource: unknown in schema-version-1 CLI output.
	cutoff := quota.RefreshLockDeadline(ctx)
	if !time.Now().Before(cutoff) {
		return result, nil, store.ErrStateBusy
	}
	settings, err := quota.LoadSettings(ctx, core)
	if err != nil {
		return result, nil, err
	}
	home, err := userHomeDir()
	if err != nil {
		return result, nil, err
	}
	gates := desktop.QuotaRefreshGates(ctx, core, home, settings)
	ctx, refreshLock, exclusions, err := root.AcquireDesktopRefresh(ctx, cutoff, trigger, settings, gates)
	if err != nil {
		return result, nil, err
	}
	if refreshLock == nil {
		result.Alerts = []desktopQuotaAlert{}
		result.GateReasons = make(map[string]*string, len(exclusions))
		for _, client := range []quota.Client{quota.ClientCodex, quota.ClientClaude, quota.ClientAntigravity} {
			reason := exclusions[client]
			if reason == "" {
				reason = quota.ReasonProbeDisabled
			}
			value := string(reason)
			result.GateReasons[string(client)] = &value
		}
		return result, nil, nil
	}
	defer func() {
		if releaseErr := refreshLock.Release(); err == nil && releaseErr != nil {
			err = releaseErr
		}
	}()
	settings, err = quota.LoadSettings(ctx, core)
	if err != nil {
		return result, nil, err
	}
	outcome, cycle, guards, err := quotaRefreshService(root.Root(), home).RefreshQuotaCycle(ctx, root, refreshLock, home, trigger, settings, quotaMaxBackoff)
	guardFailed := errors.Is(err, quota.ErrQuotaDeliveryUnavailable) || errors.Is(err, quota.ErrQuotaDeliveryBusy)
	if err != nil && !guardFailed {
		return result, nil, err
	}
	if trigger == quota.TriggerLocalOnly {
		outcome.GateReasons[quota.ClientCodex] = quota.ReasonProbeDisabled
	}

	warnings = []string{}
	// Alert eligibility follows the primary window result, including a valid
	// Antigravity quota read with an unsuccessful optional Credits query.
	result, alertErr := desktopQuotaAlertEnvelope(ctx, root.Store(), cycle, guards, home, settings, outcome, time.Now())
	if alertErr != nil || guardFailed {
		warnings = append(warnings, "quota_alerts_failed")
	}
	return result, warnings, nil
}

type desktopQuotaAlertsAckResult struct {
	Acknowledged int `json:"acknowledged"`
}

func newDesktopQuotaAlertsCommand(opts *commandOptions) *cobra.Command {
	command := &cobra.Command{Use: "quota-alerts", Short: "Acknowledge quota alerts the app delivered"}
	var ids []string
	ack := &cobra.Command{
		Use:   "ack",
		Short: "Record delivered quota alerts so they are not offered again",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if opts.format != "json" {
				return &inputError{err: errors.New("desktop quota-alerts ack requires --format json")}
			}
			if len(ids) == 0 {
				return &inputError{err: errors.New("desktop quota-alerts ack requires at least one --id")}
			}
			return runDesktopQuotaAlertsAck(cmd.Context(), opts, ids)
		},
	}
	ack.Flags().StringArrayVar(&ids, "id", nil, "The id of a delivered alert, as returned by desktop quota-refresh; repeatable")
	command.AddCommand(ack)
	return command
}

// runDesktopQuotaAlertsAck records the ledger entries for alerts the app
// posted (C10). Every id is validated before any is recorded, so a malformed
// id records nothing.
func runDesktopQuotaAlertsAck(ctx context.Context, opts *commandOptions, ids []string) error {
	if err := quota.ValidateAlertIDs(ids); err != nil {
		return &inputError{err: err}
	}
	accepted := 0
	if settled, err := opts.settleStored(ctx, func(core *store.Store) (done bool, err error) {
		accepted, done, err = quota.SettledAcknowledgements(ctx, core, ids)
		return done, err
	}); err != nil {
		return err
	} else if settled {
		return writeResult(opts.stdout, opts.format, "desktop.quota-alerts.ack", desktopQuotaAlertsAckResult{Acknowledged: accepted})
	}
	stateRoot, err := opts.upgradedStateRoot(ctx)
	if err != nil {
		return err
	}
	root, err := quota.OpenRefreshCore(ctx, stateRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	home, err := userHomeDir()
	if err != nil {
		return err
	}
	accepted, err = root.AcknowledgeAlerts(ctx, home, ids, time.Now(), desktop.ClaudeAlertProviderEligible)
	if err != nil {
		return err
	}
	return writeResult(opts.stdout, opts.format, "desktop.quota-alerts.ack", desktopQuotaAlertsAckResult{Acknowledged: accepted})
}

type desktopQuotaSettingsView struct {
	Reading     bool           `json:"reading"`
	Clients     []quota.Client `json:"clients"`
	Interval    string         `json:"interval"`
	Alerts      bool           `json:"alerts"`
	Thresholds  []float64      `json:"thresholds"`
	ResetNotice bool           `json:"reset_notice"`
	StatusLine  bool           `json:"statusline"`
}

func quotaSettingsView(s quota.Settings) desktopQuotaSettingsView {
	return desktopQuotaSettingsView{
		Reading: s.ProbeEnabled, Clients: s.ProbeClients, Interval: s.ProbeInterval.String(), Alerts: s.AlertsEnabled,
		Thresholds: s.AlertThresholds, ResetNotice: s.ResetNotice, StatusLine: s.StatusLineConsent,
	}
}

type desktopQuotaSettingsResult struct {
	Settings           desktopQuotaSettingsView   `json:"settings"`
	StatusLineRestore  *usagehook.Result          `json:"statusline_restore"`
	StatusLineClients  []desktopStatusLineClient  `json:"statusline_clients"`
	StatusLineRestores []desktopStatusLineRestore `json:"statusline_restores"`
}

func newDesktopQuotaSettingsCommand(opts *commandOptions) *cobra.Command {
	var reading, clients, interval, alerts, thresholds, resetNotice string
	command := &cobra.Command{
		Use:   "quota-settings",
		Short: "Show or change subscription-quota settings",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if opts.format != "json" {
				return &inputError{err: errors.New("desktop quota-settings requires --format json")}
			}
			flags := cmd.Flags()
			return runDesktopQuotaSettings(cmd.Context(), opts, func(next *quota.Settings) error {
				var err error
				if flags.Changed("reading") {
					if next.ProbeEnabled, err = quota.ParseSwitch(reading); err != nil {
						return err
					}
				}
				if flags.Changed("clients") {
					if next.ProbeClients, err = quota.ParseProbeClients(clients); err != nil {
						return err
					}
				}
				if flags.Changed("interval") {
					if next.ProbeInterval, err = quota.ParseProbeInterval(interval); err != nil {
						return err
					}
				}
				if flags.Changed("alerts") {
					if next.AlertsEnabled, err = quota.ParseSwitch(alerts); err != nil {
						return err
					}
				}
				if flags.Changed("thresholds") {
					if next.AlertThresholds, err = quota.ParseAlertThresholds(thresholds); err != nil {
						return err
					}
				}
				if flags.Changed("reset-notice") {
					if next.ResetNotice, err = quota.ParseSwitch(resetNotice); err != nil {
						return err
					}
				}
				return nil
			})
		},
	}
	command.Flags().StringVar(&reading, "reading", "", "Quota reading: on or off")
	command.Flags().StringVar(&clients, "clients", "", "Comma-separated quota clients: codex, claude, antigravity")
	command.Flags().StringVar(&interval, "interval", "", "Background probe interval: 5m, 15m, or 30m")
	command.Flags().StringVar(&alerts, "alerts", "", "Quota alerts: on or off")
	command.Flags().StringVar(&thresholds, "thresholds", "", "Alert thresholds: 75, 90, or 75,90")
	command.Flags().StringVar(&resetNotice, "reset-notice", "", "Notify when a window resets: on or off")
	return command
}

type desktopQuotaStatusLineResult struct {
	Consent bool             `json:"consent"`
	Result  usagehook.Result `json:"result"`
}

func newDesktopQuotaStatusLineCommand(opts *commandOptions) *cobra.Command {
	command := &cobra.Command{Use: "quota-statusline", Short: "Consent to or withdraw a client's status-line route"}
	for _, operation := range []string{"enable", "disable"} {
		operation := operation
		var client string
		sub := &cobra.Command{
			Use:   operation,
			Short: "Status-line route: " + operation,
			Args:  exactArgs(0),
			RunE: func(cmd *cobra.Command, _ []string) error {
				if opts.format != "json" {
					return &inputError{err: fmt.Errorf("desktop quota-statusline %s requires --format json", operation)}
				}
				target, err := parseStatusLineClient(client)
				if err != nil {
					return err
				}
				return runDesktopQuotaStatusLineForClient(cmd.Context(), opts, operation, target)
			},
		}
		sub.Flags().StringVar(&client, "client", "claude", "Status-line client: claude or antigravity")
		command.AddCommand(sub)
	}
	return command
}
