package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
	"golang.org/x/sys/unix"
)

type syntheticAntigravityCLIProbe struct {
	reading       quota.AntigravityQuotaReading
	calls         []string
	reason        quota.Reason
	creditsReason quota.Reason
}

func newSyntheticAntigravityCLIProbe(t *testing.T) *syntheticAntigravityCLIProbe {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "internal", "quota", "testdata", "antigravity", "manual-quota-synthetic-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Schema     string `json:"fixture_schema"`
		Email      string `json:"email"`
		Plan       string `json:"plan_tier"`
		Applicable *bool  `json:"credits_applicable"`
	}
	if err = json.Unmarshal(raw, &fixture); err != nil || fixture.Schema != "agentdeck.synthetic.antigravity.quota/v1" {
		t.Fatalf("unexpected synthetic fixture version: %v", err)
	}
	reset := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	var remaining int64
	return &syntheticAntigravityCLIProbe{reading: quota.AntigravityQuotaReading{
		Email: fixture.Email, PlanTier: fixture.Plan, CreditsApplicable: fixture.Applicable,
		Windows: []quota.Observation{
			{WindowKey: "fixture:manual", Label: "Fixture window", UsedPercent: 88, UsedPercentKnown: true, ResetsAt: reset},
			{WindowKey: "fixture:unknown", Label: "Quota window", WindowMinutesReason: quota.ReasonNotReported, ResetsAt: reset, RemainingAmount: &remaining},
			{WindowKey: "fixture:disabled", Label: "Quota window", Disabled: true, UsedPercent: 98, UsedPercentKnown: true, ResetsAt: reset},
			{WindowKey: "fixture:no_reset", Label: "Quota window", WindowMinutesReason: quota.ReasonNotReported, UsedPercent: 99, UsedPercentKnown: true},
		},
	}}
}

func (p *syntheticAntigravityCLIProbe) Quota(_ context.Context, _ time.Time) (quota.AntigravityQuotaReading, quota.Reason) {
	return p.readQuota("/quota")
}

func (p *syntheticAntigravityCLIProbe) readQuota(command string) (quota.AntigravityQuotaReading, quota.Reason) {
	p.calls = append(p.calls, command)
	out := p.reading
	out.Windows = slices.Clone(out.Windows)
	return out, p.reason
}

func (p *syntheticAntigravityCLIProbe) Credits(context.Context) quota.Reason {
	p.calls = append(p.calls, "/credits")
	return p.creditsReason
}

func withSyntheticAntigravityCLIProbe(t *testing.T) *syntheticAntigravityCLIProbe {
	t.Helper()
	probe := newSyntheticAntigravityCLIProbe(t)
	previous := quotaRefreshService
	quotaRefreshService = func(state, home string) desktop.Service {
		s := previous(state, home)
		s.NewAntigravityProbe = func(string) (quota.AntigravityManualProbe, error) { return probe, nil }
		return s
	}
	t.Cleanup(func() { quotaRefreshService = previous })
	return probe
}

func TestAntigravityDesktopRefreshDiscriminatesTriggersAndConflicts(t *testing.T) {
	home, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
	withTestHome(t, home)
	writeAntigravitySettings(t, home, "{}")
	seedQuotaState(t, state, func(settings *quota.Settings) {
		settings.ProbeEnabled = true
		settings.ProbeClients = []quota.Client{quota.ClientCodex, quota.ClientClaude, quota.ClientAntigravity}
	}, "codex", "claude")
	legacy := withFakeQuotaRefresh(t, 0)
	probe := withSyntheticAntigravityCLIProbe(t)
	cli := []string{"--state-dir", state, "--format", "json", "desktop", "quota-refresh"}
	runJSON(t, cli...)
	runJSON(t, append(cli, "--local-only")...)
	codex, claude := legacy.codexCalls, legacy.claudeCalls
	runJSON(t, append(cli, "--legacy-manual")...)
	if legacy.codexCalls != codex+1 || legacy.claudeCalls != claude+1 || len(probe.calls) != 0 {
		t.Fatalf("legacy dispatch = %d Codex, %d Claude, %v Antigravity", legacy.codexCalls-codex, legacy.claudeCalls-claude, probe.calls)
	}
	for _, flags := range [][2]string{{"--local-only", "--manual"}, {"--local-only", "--legacy-manual"}, {"--manual", "--legacy-manual"}, {"--manual=false", "--legacy-manual"}} {
		var output bytes.Buffer
		err := run(append(cli, flags[:]...), bytes.NewReader(nil), &output)
		if err == nil || errorExitCode(err) != 2 || output.Len() != 0 || !strings.Contains(err.Error(), "cannot be combined") {
			t.Fatalf("flags %v: %v, stdout %q", flags, err, output.String())
		}
	}
	if len(probe.calls) != 0 {
		t.Fatalf("invalid options executed Antigravity: %v", probe.calls)
	}
	if data := runJSON(t, append(cli, "--manual")...); data["gate_reasons"].(map[string]any)["antigravity"] != nil ||
		!slices.Equal(probe.calls, []string{"/quota", "/credits"}) {
		t.Fatalf("explicit refresh gates = %v, probes = %v", data["gate_reasons"], probe.calls)
	}
	card := quotaClientFromJSON(t, runJSON(t, "--state-dir", state, "--format", "json", "quota"), "antigravity")
	if card["source"] != "antigravity_quota" || card["plan"] != "fixture_pro" ||
		card["credits_reported"] != true || card["credits_source"] != "antigravity_credits" || card["attribution_confirmed"] != true {
		t.Fatalf("manual projection lost safe fields: %+v", card)
	}
	probe.reason = quota.ReasonSignedOut
	data := runJSON(t, append(cli, "--manual")...)
	if data["gate_reasons"].(map[string]any)["antigravity"] != "signed_out" || probe.calls[len(probe.calls)-1] != "/quota" {
		t.Fatalf("signed-out refresh = %+v, %v", data, probe.calls)
	}
}

type syntheticAntigravityCLIUsageProbe struct {
	*syntheticAntigravityCLIProbe
}

func (p syntheticAntigravityCLIUsageProbe) Usage(context.Context, time.Time) (quota.AntigravityQuotaReading, quota.Reason) {
	return p.readQuota("usage --json")
}

func TestAntigravityDesktopScheduledUsageSharesOneCadenceAndKeepsLocalEntriesLocal(t *testing.T) {
	home, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
	withTestHome(t, home)
	t.Setenv("PATH", t.TempDir())
	writeAntigravitySettings(t, home, "{}")
	seedQuotaState(t, state, func(settings *quota.Settings) {
		settings.ProbeEnabled = true
		settings.ProbeClients = []quota.Client{quota.ClientAntigravity}
	})
	probe := newSyntheticAntigravityCLIProbe(t)
	previous := quotaRefreshService
	quotaRefreshService = func(state, home string) desktop.Service {
		s := previous(state, home)
		s.NewAntigravityProbe = func(string) (quota.AntigravityManualProbe, error) {
			return syntheticAntigravityCLIUsageProbe{probe}, nil
		}
		return s
	}
	t.Cleanup(func() { quotaRefreshService = previous })
	prefix := []string{"--state-dir", state, "--format", "json"}
	refresh := append(slices.Clone(prefix), "desktop", "quota-refresh")
	view := append(slices.Clone(prefix), "quota")
	runJSON(t, view...)
	runJSON(t, append(slices.Clone(refresh), "--legacy-manual")...)
	runJSON(t, append(slices.Clone(refresh), "--local-only")...)
	if len(probe.calls) != 0 {
		t.Fatalf("local entries invoked a probe: %v", probe.calls)
	}
	first := runJSON(t, refresh...)
	runJSON(t, refresh...)
	runJSON(t, refresh...)
	card := quotaClientFromJSON(t, runJSON(t, view...), "antigravity")
	if first["gate_reasons"].(map[string]any)["antigravity"] != nil ||
		!slices.Equal(probe.calls, []string{"usage --json"}) || card["source"] != "antigravity_quota" ||
		card["attribution_confirmed"] != true || card["credits_reported"] == true || card["credits_source"] != nil {
		t.Fatalf("scheduled refresh = %v, calls %v, projection %v", first["gate_reasons"], probe.calls, card)
	}
}

func TestAntigravityDesktopNonSubscriptionClearsStandaloneCredits(t *testing.T) {
	home, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
	withTestHome(t, home)
	writeAntigravitySettings(t, home, "{}")
	prefix := []string{"--state-dir", state, "--format", "json"}
	runJSON(t, append(prefix, "desktop", "quota-settings", "--reading", "on", "--clients", "antigravity")...)
	probe := withSyntheticAntigravityCLIProbe(t)
	applicable := true
	probe.reading = quota.AntigravityQuotaReading{CreditsApplicable: &applicable}
	refresh := func(flag string) map[string]any {
		t.Helper()
		return runJSON(t, append(prefix, "desktop", "quota-refresh", flag)...)
	}
	card := func() map[string]any {
		t.Helper()
		return quotaClientFromJSON(t, runJSON(t, append(prefix, "quota")...), "antigravity")
	}
	refresh("--manual")
	if got := card(); got["credits_reported"] != true || got["credits_source"] != "antigravity_credits" || len(got["windows"].([]any)) != 0 {
		t.Fatalf("initial standalone Credits = %+v", got)
	}
	writeAntigravitySettings(t, home, `{"modelProvider":"gemini"}`)
	if data := refresh("--local-only"); data["gate_reasons"].(map[string]any)["antigravity"] != "non_subscription" {
		t.Fatalf("confirmed non-subscription route = %+v", data)
	}
	if got := card(); got["credits_reported"] != nil || got["credits_source"] != nil {
		t.Fatalf("blocked route reported Credits = %+v", got)
	}
	writeAntigravitySettings(t, home, "{}")
	refresh("--local-only")
	if got := card(); got["applicable"] != true || got["credits_reported"] != nil || got["credits_source"] != nil {
		t.Fatalf("restored personal route reused old Credits = %+v", got)
	}
	if !slices.Equal(probe.calls, []string{"/quota", "/credits"}) {
		t.Fatalf("local route changes launched a probe: %v", probe.calls)
	}
	refresh("--manual")
	if got := card(); got["credits_reported"] != true || got["credits_source"] != "antigravity_credits" {
		t.Fatalf("fresh Credits report = %+v", got)
	}
	if !slices.Equal(probe.calls, []string{"/quota", "/credits", "/quota", "/credits"}) {
		t.Fatalf("fresh manual probes = %v", probe.calls)
	}
}

// The public output over a paused route, unchanged by what the desktop shows.
func TestAntigravityQuotaCommandReportsThePauseUntilANewReading(t *testing.T) {
	home, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
	withTestHome(t, home)
	writeAntigravitySettings(t, home, "{}")
	prefix := []string{"--state-dir", state, "--format", "json"}
	runJSON(t, append(prefix, "desktop", "quota-settings", "--reading", "on", "--clients", "antigravity")...)
	probe := withSyntheticAntigravityCLIProbe(t)
	refresh := func(flag string) {
		t.Helper()
		runJSON(t, append(prefix, "desktop", "quota-refresh", flag)...)
	}
	read := func() (map[string]any, string) {
		t.Helper()
		var text bytes.Buffer
		if err := run([]string{"--state-dir", state, "quota"}, bytes.NewReader(nil), &text); err != nil {
			t.Fatal(err)
		}
		return quotaClientFromJSON(t, runJSON(t, append(prefix, "quota")...), "antigravity"), text.String()
	}
	refresh("--manual")
	writeAntigravitySettings(t, home, `{"modelProvider":"gemini"}`)
	refresh("--local-only")
	paused, pausedText := read()
	context, _ := paused["quota_context"].(map[string]any)
	if context["reason"] != "non_subscription" || context["invalidated_at"] == nil || paused["failure"] != nil || len(paused["windows"].([]any)) != 0 {
		t.Fatalf("paused = %+v", paused)
	}
	writeAntigravitySettings(t, home, "{}")
	for range 2 {
		refresh("--local-only")
		if got, text := read(); !reflect.DeepEqual(got, paused) || text != pausedText {
			t.Fatalf("after the return = %+v\n%s\nwant %+v\n%s", got, text, paused, pausedText)
		}
	}
	writeAntigravitySettings(t, home, `{"modelProvider":`)
	for range 2 {
		if got, text := read(); !reflect.DeepEqual(got, paused) || text != pausedText {
			t.Fatalf("over an unreadable route = %+v\n%s", got, text)
		}
		refresh("--local-only")
	}
	writeAntigravitySettings(t, home, "{}")
	refresh("--local-only")
	probe.reason = quota.ReasonProbeFailed
	refresh("--manual")
	if got, text := read(); !reflect.DeepEqual(got, paused) || text != pausedText {
		t.Fatalf("after a failed read = %+v\n%s", got, text)
	}
	probe.reason = ""
	refresh("--manual")
	if got, _ := read(); got["quota_context"] != nil || len(got["windows"].([]any)) != 3 {
		t.Fatalf("after a new reading = %+v", got)
	}
}

func TestAntigravityDesktopShowsFreshCreditsWithInvalidatedWindows(t *testing.T) {
	home, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
	withTestHome(t, home)
	writeAntigravitySettings(t, home, "{}")
	prefix := []string{"--state-dir", state, "--format", "json"}
	runJSON(t, append(prefix, "desktop", "quota-settings", "--reading", "on", "--clients", "antigravity")...)
	probe := withSyntheticAntigravityCLIProbe(t)
	probe.reading.Windows = probe.reading.Windows[:1]
	refresh := func(flag string) map[string]any {
		t.Helper()
		return runJSON(t, append(prefix, "desktop", "quota-refresh", flag)...)
	}
	card := func() map[string]any {
		t.Helper()
		return quotaClientFromJSON(t, runJSON(t, append(prefix, "quota")...), "antigravity")
	}
	refresh("--manual")
	if got := card(); len(got["windows"].([]any)) != 1 || got["credits_reported"] != true {
		t.Fatalf("initial windows and Credits = %+v", got)
	}
	writeAntigravitySettings(t, home, `{"modelProvider":"gemini"}`)
	if got := refresh("--local-only")["gate_reasons"].(map[string]any)["antigravity"]; got != "non_subscription" {
		t.Fatalf("confirmed route = %v", got)
	}
	writeAntigravitySettings(t, home, "{}")
	refresh("--local-only")
	if got := card(); got["credits_reported"] != nil || len(got["windows"].([]any)) != 0 {
		t.Fatalf("restored route exposed old quota = %+v", got)
	}
	probe.reading.Email = "new.fixture.owner@example.invalid"
	probe.reading.Windows = nil
	refresh("--manual")
	got := card()
	invalidated, ok := got["quota_context"].(map[string]any)
	// The reading names another account than the paused one, so the account
	// change is what withdraws the paused windows.
	if !ok || invalidated["reason"] != "context_changed" || len(got["windows"].([]any)) != 0 ||
		got["credits_reported"] != true || got["credits_source"] != "antigravity_credits" {
		t.Fatalf("fresh Credits with invalidated windows = %+v", got)
	}
	if !slices.Equal(probe.calls, []string{"/quota", "/credits", "/quota", "/credits"}) {
		t.Fatalf("manual and local probe sequence = %v", probe.calls)
	}
	var text bytes.Buffer
	if err := run([]string{"--state-dir", state, "quota"}, bytes.NewReader(nil), &text); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text.String(), "Credits: reported  (via antigravity_credits)") {
		t.Fatalf("fresh Credits missing from text: %s", text.String())
	}
}

func TestAntigravityDesktopReportsCreditsFailureAndKeepsValidWindows(t *testing.T) {
	for _, failure := range []quota.Reason{quota.ReasonParseFailed, quota.ReasonProbeFailed} {
		t.Run(string(failure), func(t *testing.T) {
			home, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
			withTestHome(t, home)
			writeAntigravitySettings(t, home, "{}")
			prefix := []string{"--state-dir", state, "--format", "json"}
			seedQuotaState(t, state, func(settings *quota.Settings) {
				settings.ProbeEnabled, settings.AlertsEnabled = true, true
				settings.ProbeClients = []quota.Client{quota.ClientAntigravity}
				settings.AlertThresholds = []float64{75}
			})
			probe := withSyntheticAntigravityCLIProbe(t)
			probe.reading.Windows = probe.reading.Windows[:1]
			probe.creditsReason = failure
			data := runJSON(t, append(prefix, "desktop", "quota-refresh", "--manual")...)
			if got := data["gate_reasons"].(map[string]any)["antigravity"]; got != string(failure) {
				t.Fatalf("Credits failure reason = %v, want %s", got, failure)
			}
			if !slices.Equal(probe.calls, []string{"/quota", "/credits"}) {
				t.Fatalf("manual probes = %v", probe.calls)
			}
			alerts := quotaRefreshAlerts(t, data)
			proofs, _ := data["state_root_ids"].(map[string]any)
			proof, _ := proofs["antigravity"].(string)
			if len(alerts) != 1 || alerts[0]["client"] != "antigravity" || alerts[0]["used_percent"] != 88.0 || proof == "" {
				t.Fatalf("valid quota alert after Credits failure = %+v", data)
			}
			card := quotaClientFromJSON(t, runJSON(t, append(prefix, "quota")...), "antigravity")
			if len(card["windows"].([]any)) != 1 || card["source"] != "antigravity_quota" ||
				card["credits_reported"] != nil || card["credits_source"] != nil {
				t.Fatalf("quota after Credits failure = %+v", card)
			}
			probe.reason = failure
			data = runJSON(t, append(prefix, "desktop", "quota-refresh", "--manual")...)
			if got := data["gate_reasons"].(map[string]any)["antigravity"]; got != string(failure) || len(quotaRefreshAlerts(t, data)) != 0 {
				t.Fatalf("primary quota failure allowed an alert = %+v", data)
			}
			if _, present := data["state_root_ids"]; present || !slices.Equal(probe.calls, []string{"/quota", "/credits", "/quota"}) {
				t.Fatalf("primary quota failure produced proof or extra probes = %+v, %v", data, probe.calls)
			}
		})
	}
}

func TestAntigravityDesktopCreditsFailureDoesNotAlertOnRejectedWindows(t *testing.T) {
	home, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
	withTestHome(t, home)
	writeAntigravitySettings(t, home, "{}")
	seedQuotaState(t, state, func(settings *quota.Settings) {
		settings.ProbeEnabled, settings.AlertsEnabled = true, true
		settings.ProbeClients = []quota.Client{quota.ClientAntigravity}
		settings.AlertThresholds = []float64{75}
	})
	now := time.Now().UTC().Truncate(time.Second)
	previous := quotaRefreshService
	quotaRefreshService = func(state, home string) desktop.Service {
		s := previous(state, home)
		s.Now = func() time.Time { return now }
		return s
	}
	t.Cleanup(func() { quotaRefreshService = previous })
	probe := withSyntheticAntigravityCLIProbe(t)
	email := probe.reading.Email
	probe.reading.Email = ""
	probe.reading.Windows = probe.reading.Windows[:1]
	prefix := []string{"--state-dir", state, "--format", "json"}
	initial := runJSON(t, append(prefix, "desktop", "quota-refresh", "--manual")...)
	if alerts := quotaRefreshAlerts(t, initial); len(alerts) != 1 || alerts[0]["used_percent"] != 88.0 {
		t.Fatalf("first eligible alert = %+v", initial)
	}
	card := func() map[string]any {
		t.Helper()
		return quotaClientFromJSON(t, runJSON(t, append(prefix, "quota")...), "antigravity")
	}
	before := card()["windows"].([]any)
	if len(before) != 1 || before[0].(map[string]any)["observed_at"] == nil {
		t.Fatalf("first committed window = %+v", before)
	}
	now = now.Add(-time.Second)
	probe.reading.Email = email
	probe.reading.Windows[0].UsedPercent = 12
	probe.creditsReason = quota.ReasonParseFailed
	data := runJSON(t, append(prefix, "desktop", "quota-refresh", "--manual")...)
	if data["gate_reasons"].(map[string]any)["antigravity"] != "parse_failed" || len(quotaRefreshAlerts(t, data)) != 0 {
		t.Fatalf("Credits failure returned a rejected window alert = %+v", data)
	}
	if _, present := data["state_root_ids"]; present || !slices.Equal(probe.calls, []string{"/quota", "/credits", "/quota", "/credits"}) {
		t.Fatalf("rejected window returned proof or unexpected calls = %+v, %v", data, probe.calls)
	}
	after := card()
	identity, identified := after["identity"].(map[string]any)
	if !identified || identity["state"] != "identified" {
		t.Fatalf("identity should be committed independently: %+v", after)
	}
	if windows := after["windows"].([]any); len(windows) != 1 || windows[0].(map[string]any)["used_percent"] != 88.0 ||
		windows[0].(map[string]any)["observed_at"] != before[0].(map[string]any)["observed_at"] {
		t.Fatalf("older primary observation replaced the window: %+v", after)
	}
}

func TestAntigravityDesktopAlertProofAndStaleAcknowledgement(t *testing.T) {
	home, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
	withTestHome(t, home)
	writeAntigravitySettings(t, home, "{}")
	seedQuotaState(t, state, func(settings *quota.Settings) {
		settings.ProbeEnabled, settings.AlertsEnabled, settings.AlertThresholds = true, true, []float64{75}
		settings.ProbeClients = []quota.Client{quota.ClientCodex, quota.ClientAntigravity}
	}, "codex")
	withFakeQuotaRefresh(t, 80)
	probe := withSyntheticAntigravityCLIProbe(t)
	prefix := []string{"--state-dir", state, "--format", "json", "desktop"}
	data := runJSON(t, append(prefix, "quota-refresh", "--manual")...)
	alerts := quotaRefreshAlerts(t, data)
	proofs, ok := data["state_root_ids"].(map[string]any)
	if _, oldField := data["state_root_id"]; oldField || !ok || len(proofs) != 1 || proofs["antigravity"] == nil || len(alerts) != 2 {
		t.Fatalf("proof binding or unknown/disabled/reset filtering failed: %+v", data)
	}
	codex, agy := alerts[0], alerts[1]
	if codex["client"] != "codex" || agy["client"] != "antigravity" || agy["used_percent"] != 88.0 || agy["generation"] != 0.0 {
		t.Fatalf("unexpected alerts: %+v", alerts)
	}
	codexID, agyID := codex["id"].(string), agy["id"].(string)
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(agyID, "qa2."))
	if err != nil {
		t.Fatal(err)
	}
	v1, ok := strings.CutSuffix(string(raw), `,"g":0}`)
	if !ok {
		t.Fatalf("unexpected qa2 fixture: %s", raw)
	}
	invalid := "qa1." + base64.RawURLEncoding.EncodeToString([]byte(v1+"}"))
	_, err = testAntigravityAck(t, prefix, codexID, invalid)
	if err == nil || errorExitCode(err) != 2 {
		t.Fatalf("legacy Antigravity ID accepted: %v", err)
	}
	if got := quotaRefreshAlerts(t, runJSON(t, append(prefix, "quota-refresh", "--legacy-manual")...)); len(got) != 2 {
		t.Fatalf("invalid batch modified ledger: %v", got)
	}

	lock, err := unix.Open(filepath.Join(state, "quota-delivery-antigravity.lock"), unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(lock)
	if err = unix.Flock(lock, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if results, err := testAntigravityAck(t, prefix, agyID, codexID); err != nil || results != 1 {
		t.Fatalf("busy Antigravity guard affected Codex ack: %d, %v", results, err)
	}
	if err = unix.Flock(lock, unix.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	writeAntigravitySettings(t, home, `{"modelProvider":"gemini"}`)
	if data := runJSON(t, append(prefix, "quota-refresh", "--local-only")...); data["gate_reasons"].(map[string]any)["antigravity"] != "non_subscription" {
		t.Fatalf("local invalidation = %+v", data)
	}
	writeAntigravitySettings(t, home, "{}")
	if count, err := testAntigravityAck(t, prefix, agyID); err != nil || count != 0 {
		t.Fatalf("stale generation acknowledged: %d, %v", count, err)
	}
	alerts = quotaRefreshAlerts(t, runJSON(t, append(prefix, "quota-refresh", "--manual")...))
	if len(alerts) != 1 || alerts[0]["client"] != "antigravity" || alerts[0]["generation"] != 1.0 ||
		!slices.Equal(probe.calls, []string{"/quota", "/credits", "/quota", "/credits"}) {
		t.Fatalf("new generation = %v, calls %v", alerts, probe.calls)
	}
	newID := alerts[0]["id"].(string)
	for range 2 {
		if count, err := testAntigravityAck(t, prefix, newID, newID); err != nil || count != 1 {
			t.Fatalf("ack replay = %d, %v", count, err)
		}
	}
}

func testAntigravityAck(t *testing.T, prefix []string, ids ...string) (int, error) {
	t.Helper()
	args := append(slices.Clone(prefix), "quota-alerts", "ack")
	for _, id := range ids {
		args = append(args, "--id", id)
	}
	var out bytes.Buffer
	if err := run(args, bytes.NewReader(nil), &out); err != nil {
		return 0, err
	}
	var response struct{ Data desktopQuotaAlertsAckResult }
	if err := json.Unmarshal(out.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return response.Data.Acknowledged, nil
}

func TestAntigravityDesktopAlertProofsCannotBeSubstituted(t *testing.T) {
	home, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
	withTestHome(t, home)
	writeAntigravitySettings(t, home, "{}")
	seedQuotaState(t, state, func(settings *quota.Settings) {
		settings.ProbeEnabled, settings.AlertsEnabled, settings.AlertThresholds = true, true, []float64{75}
		settings.ProbeClients = []quota.Client{quota.ClientClaude, quota.ClientAntigravity}
	}, "claude")
	ctx, cancel := context.WithTimeout(t.Context(), quota.RefreshTimeout)
	defer cancel()
	root, err := quota.OpenRefreshCore(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	lock, err := store.AcquireQuotaRefreshLock(ctx, root.Root(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	settings, err := quota.LoadSettings(ctx, root.Core())
	if err != nil {
		t.Fatal(err)
	}
	probe := newSyntheticAntigravityCLIProbe(t)
	scheduler := quota.Scheduler{
		Store: root.Store(), AntigravityHome: home,
		NewAntigravityProbe: func(string) (quota.AntigravityManualProbe, error) { return probe, nil },
	}
	cycle, guards, _, err := scheduler.RunRefreshWithGuards(ctx, root, lock, quota.TriggerManual, map[quota.Client]quota.Reason{quota.ClientAntigravity: ""})
	if err != nil || guards[quota.ClientAntigravity] == nil {
		t.Fatalf("Antigravity cycle failed: %v", err)
	}
	claude, err := root.Store().ReconcileQuotaDelivery(ctx, cycle)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := claude.ApplyClaudeIdentity(ctx, quota.IdentityObservation{State: quota.IdentitySignedOut}, time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	out, err := root.Store().CommitClaudeUsage(ctx, cycle, identity.Generation, quota.ClaudeProseResult{
		Windows: []quota.Observation{{WindowKey: "five_hour", UsedPercent: 95, ResetsAt: now.Add(time.Hour)}},
	}, identity)
	if err != nil || out != quota.WriteCommitted {
		t.Fatalf("synthetic Claude usage = %d, %v", out, err)
	}
	outcome := quota.RefreshOutcome{GateReasons: map[quota.Client]quota.Reason{quota.ClientClaude: "", quota.ClientAntigravity: ""}}
	report := func(bindings quota.RefreshDeliveryGuards) desktopQuotaRefreshResult {
		t.Helper()
		result, err := desktopQuotaAlertEnvelope(ctx, root.Store(), cycle, bindings, home, settings, outcome, now)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	agy := guards[quota.ClientAntigravity]
	both := quota.RefreshDeliveryGuards{quota.ClientClaude: claude, quota.ClientAntigravity: agy}
	combined := report(both)
	if len(combined.Alerts) != 2 || len(combined.StateRootIDs) != 2 || combined.StateRootID == "" ||
		combined.StateRootID != combined.StateRootIDs["claude"] || combined.StateRootID != combined.StateRootIDs["antigravity"] {
		t.Fatalf("missing independent proof for a shared root: %+v", combined)
	}
	for client, only := range map[quota.Client]*quota.QuotaDeliveryGuard{quota.ClientClaude: claude, quota.ClientAntigravity: agy} {
		result := report(quota.RefreshDeliveryGuards{quota.ClientClaude: only, quota.ClientAntigravity: only})
		if len(result.Alerts) != 1 || result.Alerts[0].Client != string(client) || len(result.StateRootIDs) != 1 {
			t.Fatalf("a substituted proof admitted a different client: %+v", result)
		}
	}
	if err := root.Core().RecordSelection(ctx, store.Selection{Client: "claude", ProviderName: "fixture-non-personal", MultiplierSnapshot: "1", SelectedAt: now.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	if updated := report(both); len(updated.Alerts) != 0 {
		t.Fatalf("revalidated cycle published guarded alerts: %+v", updated)
	}
	count, err := root.AcknowledgeAlerts(ctx, home, []string{combined.Alerts[0].ID, combined.Alerts[1].ID}, now, desktop.ClaudeAlertProviderEligible)
	if err != nil || count != 1 {
		t.Fatalf("Claude's stale provider gate affected a valid Antigravity ack: %d, %v", count, err)
	}
}

func TestAntigravityDesktopManualRefreshSingleFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		release := make(chan struct{})
		done := make(chan string, 2)
		refresh := func() (desktopQuotaRefreshResult, []string, error) {
			calls.Add(1)
			<-release
			return desktopQuotaRefreshResult{StateRootIDs: map[string]string{"antigravity": "synthetic-root"}}, nil, nil
		}
		request := func() {
			result, _, err := runDesktopQuotaRefreshFlight(t.Context(), "synthetic-root", quota.TriggerManual, refresh)
			if err != nil {
				t.Error(err)
			}
			done <- result.StateRootIDs["antigravity"]
		}
		go request()
		synctest.Wait()
		go request()
		synctest.Wait()
		close(release)
		if first, second := <-done, <-done; first != "synthetic-root" || second != first || calls.Load() != 1 {
			t.Fatalf("joined outcomes %q and %q from %d refreshes", first, second, calls.Load())
		}
	})
}
