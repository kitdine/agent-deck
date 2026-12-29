package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"

	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usagehook"
)

type desktopStatusLineClient struct {
	Client              quota.Client  `json:"client"`
	Consent             bool          `json:"consent"`
	EffectiveCapture    bool          `json:"effective_capture"`
	PriorCommandPresent *bool         `json:"prior_command_present"`
	Owner               string        `json:"owner"`
	FingerprintMatches  *bool         `json:"fingerprint_matches"`
	CanRestore          bool          `json:"can_restore"`
	RouteReason         *quota.Reason `json:"route_reason"`
}

type desktopStatusLineRestore struct {
	Client  usagehook.Client  `json:"client"`
	Outcome usagehook.Outcome `json:"outcome"`
	Error   *string           `json:"error"`
}

func parseStatusLineClient(value string) (quota.Client, error) {
	switch client := quota.Client(value); client {
	case quota.ClientClaude, quota.ClientAntigravity:
		return client, nil
	default:
		return "", &inputError{err: fmt.Errorf("invalid status-line client %q: expected claude or antigravity", value)}
	}
}

var saveManagedQuotaSettings = quota.SaveManagedSettings

type quotaControlSnapshot struct {
	quota.Settings
	antigravityCaptureReady bool
}

type quotaControl struct {
	root, home string
	lock       *store.Lock
	manager    *usagehook.Manager
	snapshot   quotaControlSnapshot
}

func lockQuotaControl(ctx context.Context, opts *commandOptions) (*quotaControl, error) {
	root, err := opts.stateRoot()
	if err != nil {
		return nil, err
	}
	root, err = platform.GuardStateRoot(root)
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		if err := platform.EnsureStateRoot(root); err != nil {
			return nil, err
		}
	}
	lock, err := store.AcquireQuotaRefreshLock(ctx, root, 0)
	if err != nil {
		return nil, err
	}
	snapshot, err := readQuotaControlSettings(ctx, root)
	if err != nil {
		_ = lock.Release()
		return nil, err
	}
	home, err := userHomeDir()
	if err != nil {
		_ = lock.Release()
		return nil, err
	}
	manager, err := quotaStatusLineManager(opts, root)
	if err != nil {
		_ = lock.Release()
		return nil, err
	}
	return &quotaControl{root: root, home: home, lock: lock, manager: manager, snapshot: snapshot}, nil
}

// upgradeForWrite upgrades older state once a request has passed its checks
// and nothing has been written. The upgrade needs the locks and the settings
// read so far to be given up, so restart tells the caller to begin again.
func (c *quotaControl) upgradeForWrite(ctx context.Context, opts *commandOptions) (restart bool, err error) {
	pending, err := store.StateMigrationPending(ctx, c.root)
	if err != nil || !pending {
		return false, err
	}
	if err := c.lock.Release(); err != nil {
		return false, err
	}
	_, err = opts.upgradedStateRoot(ctx)
	return true, err
}

func readQuotaControlSettings(ctx context.Context, root string) (quotaControlSnapshot, error) {
	if _, err := os.Lstat(filepath.Join(root, "agentdeck.sqlite3")); errors.Is(err, os.ErrNotExist) {
		return quotaControlSnapshot{Settings: quota.DefaultSettings()}, nil
	}
	core, err := store.OpenReadOnly(ctx, root)
	if err != nil {
		return quotaControlSnapshot{}, err
	}
	defer core.Close()
	tx, err := core.DB.BeginTx(ctx, nil)
	if err != nil {
		return quotaControlSnapshot{}, err
	}
	defer tx.Rollback()
	settings, err := quota.LoadSettings(ctx, store.TransactionSettings{Tx: tx})
	if err != nil {
		return quotaControlSnapshot{}, err
	}
	return quotaControlSnapshot{
		Settings:                settings,
		antigravityCaptureReady: settings.AntigravityStatusLineConsent && quota.AntigravityCaptureReady(ctx, tx),
	}, nil
}

func (c *quotaControl) settingsResult(snapshot quotaControlSnapshot, claude, antigravity *usagehook.Result) desktopQuotaSettingsResult {
	settings := snapshot.Settings
	result := desktopQuotaSettingsResult{
		Settings: quotaSettingsView(settings), StatusLineRestore: claude,
		StatusLineClients: make([]desktopStatusLineClient, 0, 2), StatusLineRestores: []desktopStatusLineRestore{},
	}
	for _, client := range []quota.Client{quota.ClientClaude, quota.ClientAntigravity} {
		var preview usagehook.StatusLinePreview
		var route quota.Reason
		gateReady := true
		if client == quota.ClientAntigravity {
			gateReady = snapshot.antigravityCaptureReady
			route = quota.AntigravityGate(c.home, settings)
			preview = c.manager.AntigravityStatusLinePreview()
		} else {
			if !settings.ProbeEnabled || !settings.ClientEnabled(client) {
				route = quota.ReasonProbeDisabled
			}
			preview = c.manager.ClaudeStatusLinePreview()
		}
		consent := settings.CaptureConsent(client)
		entry := desktopStatusLineClient{
			Client: client, Consent: consent, Owner: preview.Owner, PriorCommandPresent: preview.PriorCommandPresent,
			FingerprintMatches: preview.FingerprintMatches, CanRestore: preview.CanRestore,
			EffectiveCapture: gateReady && route == "" && consent && preview.Owner == "self" && preview.FingerprintMatches != nil && *preview.FingerprintMatches,
		}
		if route != "" {
			entry.RouteReason = &route
		}
		result.StatusLineClients = append(result.StatusLineClients, entry)
	}
	for _, restore := range []*usagehook.Result{claude, antigravity} {
		if restore == nil {
			continue
		}
		entry := desktopStatusLineRestore{Client: restore.Client, Outcome: restore.Outcome}
		if reason := statusLineReason(*restore); reason != "" {
			entry.Error = &reason
		}
		result.StatusLineRestores = append(result.StatusLineRestores, entry)
	}
	return result
}

func statusLineReason(result usagehook.Result) string {
	if result.Outcome == usagehook.OutcomeRestoreIncomplete {
		return "restore_incomplete"
	}
	switch result.Error {
	case "", "config_changed", "owner_mismatch", "write_refused", "disable_write_refused", "restore_incomplete", "not_committed":
		return result.Error
	default:
		return "disable_write_refused"
	}
}

func runDesktopQuotaSettings(ctx context.Context, opts *commandOptions, apply func(*quota.Settings) error) error {
	control, err := lockQuotaControl(ctx, opts)
	if err != nil {
		return err
	}
	defer control.lock.Release()
	current := control.snapshot.Settings
	next := current
	if err := apply(&next); err != nil {
		return &inputError{err: err}
	}
	var claude, antigravity *usagehook.Result
	write := func(s quotaControlSnapshot) error {
		return writeResult(opts.stdout, opts.format, "desktop.quota-settings", control.settingsResult(s, claude, antigravity))
	}
	if reflect.DeepEqual(next, current) {
		return write(control.snapshot)
	}
	readingOff := current.ProbeEnabled && !next.ProbeEnabled
	removeClaude := current.ClientEnabled(quota.ClientClaude) && !next.ClientEnabled(quota.ClientClaude)
	removeAntigravity := current.ClientEnabled(quota.ClientAntigravity) && !next.ClientEnabled(quota.ClientAntigravity)
	if readingOff || removeClaude {
		next.StatusLineConsent = false
	}
	if readingOff || removeAntigravity {
		next.AntigravityStatusLineConsent = false
	}
	if err := next.Validate(); err != nil {
		return &inputError{err: err}
	}
	manager := control.manager
	fail := func(cause error) error {
		return errors.Join(cause, write(control.snapshot))
	}
	restoreClaude := (readingOff || removeClaude) &&
		(current.StatusLineConsent || manager.ClaudeStatusLinePreview().Owner == "self")
	if restoreClaude {
		if result, ok := manager.PreflightClaudeStatusLineRestore(); !ok {
			claude = &result
			return fail(fmt.Errorf("quota status-line restore failed: %s", result.Error))
		}
	}
	var agyChange *usagehook.AntigravityStatusLineChange
	if (readingOff || removeAntigravity) && (current.AntigravityStatusLineConsent ||
		manager.AntigravityCaptureManaged()) {
		change, result := manager.PlanAntigravityStatusLine(false, current.AntigravityStatusLineConsent)
		agyChange, antigravity = change, &result
		if result.Outcome == usagehook.OutcomeFailed {
			return fail(fmt.Errorf("quota status-line restore failed: %s", result.Error))
		}
	}
	if restart, err := control.upgradeForWrite(ctx, opts); err != nil {
		return err
	} else if restart {
		return runDesktopQuotaSettings(ctx, opts, apply)
	}
	core, err := store.Open(ctx, control.root)
	if err != nil {
		return err
	}
	defer core.Close()
	var compensateClaude bool
	compensate := func(cause error) error {
		if agyChange != nil {
			if err := agyChange.Compensate(); err != nil {
				antigravity.Outcome, antigravity.Error = usagehook.OutcomeRestoreIncomplete, "restore_incomplete"
				cause = errors.Join(cause, errors.New("Antigravity status-line compensation failed"))
			} else if antigravity.Outcome == usagehook.OutcomeRemoved {
				antigravity.Outcome, antigravity.Error = usagehook.OutcomeFailed, "not_committed"
			}
		}
		if compensateClaude {
			reinstall, err := manager.ReinstallRestoredStatusLine()
			if err != nil || reinstall.Outcome == usagehook.OutcomeFailed {
				claude.Outcome, claude.Error = usagehook.OutcomeRestoreIncomplete, "restore_incomplete"
				cause = errors.Join(cause, errors.New("restore quota status-line route: Claude compensation failed"))
			} else {
				claude.Outcome, claude.Error = usagehook.OutcomeFailed, "not_committed"
			}
		}
		return fail(cause)
	}
	if restoreClaude {
		result, err := manager.RestoreStatusLine()
		claude = &result
		if err != nil {
			return fail(err)
		}
		if result.Outcome == usagehook.OutcomeFailed {
			return fail(fmt.Errorf("quota status-line restore failed: %s", result.Error))
		}
		compensateClaude = result.Outcome == usagehook.OutcomeRemoved ||
			antigravity != nil && result.Outcome == usagehook.OutcomeRestoreIncomplete
	}
	if agyChange != nil {
		*antigravity = agyChange.Apply()
		if antigravity.Outcome == usagehook.OutcomeFailed {
			return compensate(fmt.Errorf("quota status-line restore failed: %s", antigravity.Error))
		}
	}
	if current.ClientEnabled(quota.ClientAntigravity) != next.ClientEnabled(quota.ClientAntigravity) ||
		current.AntigravityStatusLineConsent != next.AntigravityStatusLineConsent ||
		next.ClientEnabled(quota.ClientAntigravity) && current.ProbeEnabled != next.ProbeEnabled {
		err = saveManagedQuotaSettings(ctx, core, control.lock, current, next, false)
	} else {
		err = saveQuotaSettings(ctx, core, next)
	}
	if err != nil && !errors.Is(err, store.ErrSettingsSecureFilesFailed) {
		return compensate(err)
	}
	if err != nil && opts.stderr != nil {
		fmt.Fprintln(opts.stderr, "advisory: quota settings saved but permission hardening failed")
	}
	confirmed, readErr := readQuotaControlSettings(ctx, control.root)
	if readErr != nil {
		return readErr
	}
	return write(confirmed)
}

func runDesktopQuotaStatusLineForClient(ctx context.Context, opts *commandOptions, operation string, client quota.Client) error {
	control, err := lockQuotaControl(ctx, opts)
	if err != nil {
		return err
	}
	defer control.lock.Release()
	current := control.snapshot.Settings
	enable := operation == "enable"
	if enable && (!current.ProbeEnabled || !current.ClientEnabled(client)) {
		switch {
		case !current.ProbeEnabled:
			return &inputError{err: errors.New("the status-line route requires quota reading to be on")}
		case client == quota.ClientClaude:
			return &inputError{err: errors.New("the status-line route requires Claude quota reading")}
		default:
			return &inputError{err: errors.New("the status-line route requires Antigravity quota reading")}
		}
	}
	write := func(consent bool, result usagehook.Result) error {
		if err := writeResult(opts.stdout, opts.format, "desktop.quota-statusline."+operation, desktopQuotaStatusLineResult{Consent: consent, Result: result}); err != nil {
			return err
		}
		if result.Outcome == usagehook.OutcomeFailed {
			return fmt.Errorf("quota status-line %s failed: %s", operation, result.Error)
		}
		return nil
	}
	if client == quota.ClientAntigravity && enable {
		if reason := quota.AntigravityGate(control.home, current); reason != "" {
			return write(current.AntigravityStatusLineConsent, antigravityControlFailure(string(reason)))
		}
	}
	if control.statusLineWritesCore(client, enable) {
		if restart, err := control.upgradeForWrite(ctx, opts); err != nil {
			return err
		} else if restart {
			return runDesktopQuotaStatusLineForClient(ctx, opts, operation, client)
		}
	}
	if client == quota.ClientAntigravity {
		return control.changeAntigravityStatusLine(ctx, enable, write)
	}
	return control.changeClaudeStatusLine(ctx, enable, write)
}

// statusLineWritesCore reports whether a request goes on to write the core. It
// does not when the switch already is in the requested state or when the
// client's settings file refuses the change.
func (c *quotaControl) statusLineWritesCore(client quota.Client, enable bool) bool {
	consent := c.snapshot.CaptureConsent(client)
	if client == quota.ClientClaude {
		switch preview := c.manager.ClaudeStatusLinePreview(); preview.Owner {
		case "unknown":
			return false
		case "other":
			return !enable && consent
		case "self":
			// An enabled route of a replaced executable is installed anew.
			return enable != consent || !enable || !*preview.FingerprintMatches
		}
		return enable || consent
	}
	change, result := c.manager.PlanAntigravityStatusLine(enable, consent)
	switch {
	case result.Outcome == usagehook.OutcomeFailed:
		return false
	case change != nil || enable != consent:
		return true
	}
	return enable && !c.snapshot.antigravityCaptureReady
}

func antigravityControlFailure(reason string) usagehook.Result {
	return usagehook.Result{Client: usagehook.ClientAntigravity, Path: "~/.gemini/antigravity-cli/settings.json",
		Outcome: usagehook.OutcomeFailed, Configuration: usagehook.ConfigurationModified, Trust: usagehook.TrustNotApplicable, Error: reason}
}

func (c *quotaControl) changeAntigravityStatusLine(ctx context.Context, enable bool, write func(bool, usagehook.Result) error) error {
	prior := c.snapshot.Settings
	change, result := c.manager.PlanAntigravityStatusLine(enable, prior.AntigravityStatusLineConsent)
	if result.Outcome == usagehook.OutcomeFailed {
		return write(prior.AntigravityStatusLineConsent, result)
	}
	if !enable && change == nil && !prior.AntigravityStatusLineConsent {
		return write(enable, result)
	}
	if older, err := store.StateMigrationPending(ctx, c.root); err != nil {
		return err
	} else if older {
		// Only a switch that is on and ready keeps older state here.
		return write(prior.AntigravityStatusLineConsent, result)
	}
	core, err := store.Open(ctx, c.root)
	if err != nil {
		return err
	}
	defer core.Close()
	if enable {
		if err := quota.PrepareAntigravityDelivery(ctx, core, c.lock, c.root); err != nil {
			reason := "write_refused"
			if errors.Is(err, quota.ErrQuotaDeliveryBusy) {
				reason = "busy"
			}
			return write(prior.AntigravityStatusLineConsent, antigravityControlFailure(reason))
		}
		if change == nil && prior.AntigravityStatusLineConsent {
			return write(true, result)
		}
	}
	compensate := func(cause error) error {
		if change != nil {
			if err := change.Compensate(); err != nil {
				result = antigravityControlFailure("restore_incomplete")
				return errors.Join(cause, write(prior.AntigravityStatusLineConsent, result))
			}
		}
		return cause
	}
	if change != nil {
		result = change.Apply()
		if result.Outcome == usagehook.OutcomeFailed {
			return compensate(write(prior.AntigravityStatusLineConsent, result))
		}
	}
	if enable && (quota.AntigravityGate(c.home, prior) != "" || !c.manager.AntigravityCaptureManaged()) {
		return compensate(write(prior.AntigravityStatusLineConsent, antigravityControlFailure("config_changed")))
	}
	next := prior
	next.AntigravityStatusLineConsent = enable
	if err := saveManagedQuotaSettings(ctx, core, c.lock, prior, next, enable && change != nil); err != nil &&
		!errors.Is(err, store.ErrSettingsSecureFilesFailed) {
		return compensate(err)
	}
	confirmed, err := readQuotaControlSettings(ctx, c.root)
	if err != nil {
		return err
	}
	return write(confirmed.AntigravityStatusLineConsent, result)
}

func (c *quotaControl) changeClaudeStatusLine(ctx context.Context, enable bool, write func(bool, usagehook.Result) error) error {
	manager, prior := c.manager, c.snapshot.Settings
	var result usagehook.Result
	var err error
	if enable {
		result, err = manager.SetupStatusLine()
	} else {
		result, err = manager.RestoreStatusLine()
	}
	if err != nil {
		return err
	}
	untouched := result.Outcome == usagehook.OutcomeUnchanged || result.Outcome == usagehook.OutcomeAbsent ||
		result.Outcome == usagehook.OutcomeRestoreIncomplete && result.Configuration == usagehook.ConfigurationModified
	if result.Outcome == usagehook.OutcomeFailed || untouched && enable == prior.StatusLineConsent {
		return write(prior.StatusLineConsent, result)
	}
	rollback := func(cause error) error {
		var repair usagehook.Result
		var err error
		switch {
		case enable && result.Outcome == usagehook.OutcomeConfigured:
			repair, err = manager.RollbackStatusLineSetup()
		case !enable && result.Outcome == usagehook.OutcomeRemoved:
			repair, err = manager.ReinstallRestoredStatusLine()
		}
		if err != nil || repair.Outcome == usagehook.OutcomeFailed {
			return errors.Join(cause, errors.New("Claude status-line compensation failed"))
		}
		return cause
	}
	core, err := store.Open(ctx, c.root)
	if err != nil {
		return rollback(err)
	}
	defer core.Close()
	next := prior
	next.StatusLineConsent = enable
	if err := saveQuotaStatusLineSettings(ctx, core, next); err != nil && !errors.Is(err, store.ErrSettingsSecureFilesFailed) {
		return rollback(err)
	}
	confirmed, err := readQuotaControlSettings(ctx, c.root)
	if err != nil {
		return err
	}
	return write(confirmed.StatusLineConsent, result)
}
