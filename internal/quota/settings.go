package quota

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

// The quota preferences live in the core state's settings table (wire-and-cli
// task, operator-approved), so `agentdeck quota`, the desktop snapshot, and the
// desktop's quota refresh read one authority. An absent key means the product
// default.
const (
	settingProbeEnabled                 = "quota.probe"
	settingProbeClients                 = "quota.probe.clients"
	settingProbeInterval                = "quota.interval"
	settingAlertsEnabled                = "quota.alerts"
	settingAlertThresholds              = "quota.thresholds"
	settingResetNotice                  = "quota.reset_notice"
	settingStatusLineConsent            = "quota.statusline"
	settingAntigravityStatusLineConsent = "quota.statusline.antigravity"
)

// ProbeIntervals are C9's three selectable background cadences.
var ProbeIntervals = []time.Duration{5 * time.Minute, 15 * time.Minute, 30 * time.Minute}

// AlertThresholdChoices are the threshold values ux/settings-quota.md offers.
var AlertThresholdChoices = []float64{75, 90}

// Settings is the subscription-quota settings group.
type Settings struct {
	ProbeEnabled                 bool
	ProbeClients                 []Client
	ProbeInterval                time.Duration
	AlertsEnabled                bool
	AlertThresholds              []float64
	ResetNotice                  bool
	StatusLineConsent            bool
	AntigravityStatusLineConsent bool
}

// DefaultSettings is the product default: the three switches off
// (requirements.md clause 1, ux/settings-quota.md), the 5m interval, both
// thresholds, and the reset notice on beneath the still-off alerts switch, as
// the prototype's defaults have it.
func DefaultSettings() Settings {
	return Settings{
		ProbeClients: []Client{ClientCodex, ClientClaude}, ProbeInterval: 5 * time.Minute,
		AlertThresholds: []float64{75, 90}, ResetNotice: true,
	}
}

func (s Settings) ClientEnabled(client Client) bool {
	return slices.Contains(s.ProbeClients, client)
}

func (s Settings) CaptureConsent(client Client) bool {
	switch client {
	case ClientClaude:
		return s.StatusLineConsent
	case ClientAntigravity:
		return s.AntigravityStatusLineConsent
	default:
		return false
	}
}

// AlertConfig projects the alert half for DueAlerts.
func (s Settings) AlertConfig() AlertConfig {
	return AlertConfig{Enabled: s.AlertsEnabled, Thresholds: slices.Clone(s.AlertThresholds), ResetNotice: s.ResetNotice}
}

// probeClients defines both admission and canonical selection order.
var probeClients = []Client{ClientCodex, ClientClaude, ClientAntigravity}

// Validate rejects states the settings group cannot reach: status-line consent
// while reading is off (requirements.md clause 14), an interval outside C9's
// three values, and thresholds outside the offered choices.
func (s Settings) Validate() error {
	if (s.StatusLineConsent || s.AntigravityStatusLineConsent) && !s.ProbeEnabled {
		return errors.New("status-line consent requires quota reading to be on")
	}
	if s.StatusLineConsent && !s.ClientEnabled(ClientClaude) {
		return errors.New("status-line consent requires Claude quota reading")
	}
	if s.AntigravityStatusLineConsent && !s.ClientEnabled(ClientAntigravity) {
		return errors.New("status-line consent requires Antigravity quota reading")
	}
	if len(s.ProbeClients) == 0 {
		return errors.New("at least one quota client is required")
	}
	seenClients := make(map[Client]bool, len(s.ProbeClients))
	for _, client := range s.ProbeClients {
		if !slices.Contains(probeClients, client) {
			return fmt.Errorf("unsupported quota client %q", client)
		}
		if seenClients[client] {
			return fmt.Errorf("duplicate quota client %q", client)
		}
		seenClients[client] = true
	}
	if !slices.Contains(ProbeIntervals, s.ProbeInterval) {
		return fmt.Errorf("quota interval %s is not one of 5m, 15m, 30m", s.ProbeInterval)
	}
	if len(s.AlertThresholds) == 0 {
		return errors.New("at least one alert threshold is required")
	}
	for _, threshold := range s.AlertThresholds {
		if !slices.Contains(AlertThresholdChoices, threshold) {
			return fmt.Errorf("alert threshold %s is not one of 75, 90", strconv.FormatFloat(threshold, 'f', -1, 64))
		}
	}
	return nil
}

// SettingReader is the read half of the core state's settings table.
type SettingReader interface {
	Setting(ctx context.Context, key string) (string, bool, error)
}

// SettingStore adds the write half. SetSettings must write its whole batch
// in one transaction (SaveSettings relies on this for the settings group's
// atomicity), while SetSetting remains for a genuinely single-key write.
type SettingStore interface {
	SettingReader
	SetSetting(ctx context.Context, key, value string) error
	SetSettings(ctx context.Context, values map[string]string) error
}

// LoadSettings reads the settings group, applying the product default for any
// absent key. A stored value that does not parse is an error rather than a
// silent default: the reading switch is the topic's kill switch, and guessing
// its state is not a decision this function may make.
func LoadSettings(ctx context.Context, r SettingReader) (Settings, error) {
	s := DefaultSettings()
	load := func(key string, apply func(string) error) error {
		value, ok, err := r.Setting(ctx, key)
		if err != nil || !ok {
			return err
		}
		if err := apply(value); err != nil {
			return fmt.Errorf("stored %s: %w", key, err)
		}
		return nil
	}
	switchInto := func(target *bool) func(string) error {
		return func(value string) (err error) {
			*target, err = ParseSwitch(value)
			return err
		}
	}
	for _, step := range []struct {
		key   string
		apply func(string) error
	}{
		{settingProbeEnabled, switchInto(&s.ProbeEnabled)},
		{settingProbeClients, func(value string) (err error) { s.ProbeClients, err = ParseProbeClients(value); return err }},
		{settingProbeInterval, func(value string) (err error) { s.ProbeInterval, err = ParseProbeInterval(value); return err }},
		{settingAlertsEnabled, switchInto(&s.AlertsEnabled)},
		{settingAlertThresholds, func(value string) (err error) { s.AlertThresholds, err = ParseAlertThresholds(value); return err }},
		{settingResetNotice, switchInto(&s.ResetNotice)},
		{settingStatusLineConsent, switchInto(&s.StatusLineConsent)},
		{settingAntigravityStatusLineConsent, switchInto(&s.AntigravityStatusLineConsent)},
	} {
		if err := load(step.key, step.apply); err != nil {
			return Settings{}, err
		}
	}
	return s, nil
}

// SaveSettings validates and writes every key of the settings group in one
// transaction (SettingStore.SetSettings), so a write error or a concurrent
// reader can never observe only part of the validated group -- map iteration
// order made that partial state nondeterministic before this was atomic.
func SaveSettings(ctx context.Context, w SettingStore, s Settings) error {
	return saveSettingsWithClock(ctx, w, s, time.Now)
}

func saveSettingsWithClock(ctx context.Context, w SettingStore, s Settings, now func() time.Time) error {
	if err := s.Validate(); err != nil {
		return err
	}
	values := settingsValues(s)
	if !s.AntigravityStatusLineConsent {
		_, exists, err := w.Setting(ctx, settingAntigravityStatusLineConsent)
		if err != nil {
			return err
		}
		if !exists {
			delete(values, settingAntigravityStatusLineConsent)
		}
	}
	if core, ok := w.(*store.Store); ok {
		return core.SetSettingsAnd(ctx, values, func(tx *sql.Tx) error { return applyDisplayInterval(ctx, tx, s.ProbeInterval, now().UTC()) })
	}
	return w.SetSettings(ctx, values)
}

// SaveManagedSettings changes only the requested settings. The passive
// capture watermark and consent change together under the refresh lock.
func SaveManagedSettings(ctx context.Context, core *store.Store, lock *store.Lock, prior, next Settings, rebindAntigravity bool) error {
	return saveManagedWithClock(ctx, core, lock, prior, next, rebindAntigravity, time.Now)
}

func saveManagedWithClock(ctx context.Context, core *store.Store, lock *store.Lock, prior, next Settings, rebindAntigravity bool, now func() time.Time) error {
	if err := next.Validate(); err != nil {
		return err
	}
	if err := core.CheckQuotaRefreshLock(lock); err != nil {
		return err
	}
	before, after := settingsValues(prior), settingsValues(next)
	for key, value := range after {
		if before[key] == value {
			delete(after, key)
		}
	}
	selected := next.ClientEnabled(ClientAntigravity)
	wasSelected := prior.ClientEnabled(ClientAntigravity)
	gateChanged := rebindAntigravity || prior.AntigravityStatusLineConsent != next.AntigravityStatusLineConsent ||
		wasSelected != selected || selected && prior.ProbeEnabled != next.ProbeEnabled
	if !gateChanged && prior.ProbeInterval == next.ProbeInterval {
		if len(after) == 0 {
			return nil
		}
		return core.SetSettings(ctx, after)
	}
	return core.SetSettingsAnd(ctx, after, func(tx *sql.Tx) error {
		if prior.ProbeInterval != next.ProbeInterval {
			if err := applyDisplayInterval(ctx, tx, next.ProbeInterval, now().UTC()); err != nil {
				return err
			}
		}
		if !gateChanged {
			return nil
		}
		stamp, stamped := refreshBootStamp()
		return setAntigravityCaptureGate(ctx, tx, stamped && antigravityCaptureSelected(next), stamp)
	})
}

func settingsValues(s Settings) map[string]string {
	return map[string]string{
		settingProbeEnabled:                 FormatSwitch(s.ProbeEnabled),
		settingProbeClients:                 FormatProbeClients(s.ProbeClients),
		settingProbeInterval:                s.ProbeInterval.String(),
		settingAlertsEnabled:                FormatSwitch(s.AlertsEnabled),
		settingAlertThresholds:              FormatAlertThresholds(s.AlertThresholds),
		settingResetNotice:                  FormatSwitch(s.ResetNotice),
		settingStatusLineConsent:            FormatSwitch(s.StatusLineConsent),
		settingAntigravityStatusLineConsent: FormatSwitch(s.AntigravityStatusLineConsent),
	}
}

func ParseProbeClients(value string) ([]Client, error) {
	seen := map[Client]bool{}
	for _, part := range strings.Split(value, ",") {
		client := Client(strings.TrimSpace(part))
		if !slices.Contains(probeClients, client) {
			return nil, fmt.Errorf("%q is not a quota client selection (codex, claude, antigravity)", value)
		}
		if seen[client] {
			return nil, fmt.Errorf("%q repeats quota client %q", value, client)
		}
		seen[client] = true
	}
	clients := make([]Client, 0, len(seen))
	for _, client := range probeClients {
		if seen[client] {
			clients = append(clients, client)
		}
	}
	return clients, nil
}

func FormatProbeClients(clients []Client) string {
	parts := make([]string, 0, len(clients))
	for _, client := range clients {
		parts = append(parts, string(client))
	}
	return strings.Join(parts, ",")
}

// ParseSwitch accepts "on" or "off".
func ParseSwitch(value string) (bool, error) {
	switch strings.TrimSpace(value) {
	case "on":
		return true, nil
	case "off":
		return false, nil
	default:
		return false, fmt.Errorf("%q is not on or off", value)
	}
}

func FormatSwitch(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// ParseProbeInterval accepts one of C9's three cadences, written as 5m, 15m,
// or 30m.
func ParseProbeInterval(value string) (time.Duration, error) {
	interval, err := time.ParseDuration(strings.TrimSpace(value))
	if err != nil || !slices.Contains(ProbeIntervals, interval) {
		return 0, fmt.Errorf("%q is not one of 5m, 15m, 30m", value)
	}
	return interval, nil
}

// ParseAlertThresholds accepts "75", "90", or both comma-separated.
func ParseAlertThresholds(value string) ([]float64, error) {
	var thresholds []float64
	for _, part := range strings.Split(value, ",") {
		threshold, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
		if err != nil || !slices.Contains(AlertThresholdChoices, threshold) {
			return nil, fmt.Errorf("%q is not 75, 90, or 75,90", value)
		}
		if !slices.Contains(thresholds, threshold) {
			thresholds = append(thresholds, threshold)
		}
	}
	slices.Sort(thresholds)
	return thresholds, nil
}

func FormatAlertThresholds(thresholds []float64) string {
	parts := make([]string, 0, len(thresholds))
	for _, threshold := range thresholds {
		parts = append(parts, strconv.FormatFloat(threshold, 'f', -1, 64))
	}
	return strings.Join(parts, ",")
}

func applyDisplayInterval(ctx context.Context, tx *sql.Tx, base time.Duration, at time.Time) error {
	for _, c := range []Client{ClientClaude, ClientCodex, ClientAntigravity} {
		if err := replanWindows(ctx, tx, c, base, at); err != nil {
			return err
		}
	}
	return nil
}
