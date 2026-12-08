package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
)

func seedQuotaState(t *testing.T, state string, mutate func(*quota.Settings), officialClients ...string) {
	t.Helper()
	ctx := context.Background()
	database, err := store.Open(ctx, state)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer database.Close()
	settings := quota.DefaultSettings()
	mutate(&settings)
	if err := quota.SaveSettings(ctx, database, settings); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	for _, client := range officialClients {
		if err := database.RecordSelection(ctx, store.Selection{
			Client: client, ProviderName: "official", MultiplierSnapshot: "1",
			SelectedAt: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
		}); err != nil {
			t.Fatalf("RecordSelection: %v", err)
		}
	}
}

func runJSON(t *testing.T, args ...string) map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := run(args, bytes.NewReader(nil), &out); err != nil {
		t.Fatalf("run %v: %v (output %s)", args, err, out.String())
	}
	var envelope map[string]any
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatalf("decode %s: %v", out.String(), err)
	}
	data, _ := envelope["data"].(map[string]any)
	return data
}

func quotaClientFromJSON(t *testing.T, data map[string]any, name string) map[string]any {
	t.Helper()
	clients, _ := data["clients"].([]any)
	for _, raw := range clients {
		client, _ := raw.(map[string]any)
		if client["client"] == name {
			return client
		}
	}
	t.Fatalf("no %s client in %v", name, data)
	return nil
}

func TestQuotaCommandProjectsInvalidatedClaudeWithoutFailure(t *testing.T) {
	withTestHome(t, t.TempDir())
	state := filepath.Join(t.TempDir(), "state")
	seedQuotaState(t, state, func(s *quota.Settings) {
		s.ProbeEnabled, s.ProbeClients = true, []quota.Client{quota.ClientClaude}
	}, "claude")
	db, err := store.Open(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.DB.Exec(`INSERT INTO quota_envelopes_v2(client,capture_gate,context_generation,invalidated_at,invalidated_reason,
		failure,failure_observed_at) VALUES('claude','blocked',1,'2026-11-20T00:00:00Z','context_changed',
		'probe_failed','2026-11-20T00:01:00Z')`); err != nil {
		t.Fatal(err)
	}
	client := quotaClientFromJSON(t, runJSON(t, "--state-dir", state, "--format", "json", "quota"), "claude")
	if client["failure"] != nil || client["source"] != nil || client["observed_at"] != nil || client["tightest_window_key"] != nil ||
		client["reset_allowance_reason"] != "not_reported" || client["plan_reason"] != "not_reported" || client["quota_context"] == nil {
		t.Fatalf("invalidated quota JSON: %+v", client)
	}
	if windows, ok := client["windows"].([]any); !ok || len(windows) != 0 {
		t.Fatalf("invalidated quota windows = %#v", client["windows"])
	}
	var out bytes.Buffer
	if err := run([]string{"--state-dir", state, "quota"}, bytes.NewReader(nil), &out); err != nil {
		t.Fatal(err)
	}
	const want = "Claude, plan not reported\n  account attribution cannot be confirmed\n"
	if out.String() != want {
		t.Fatalf("invalidated quota text = %q, want %q", out.String(), want)
	}
}

func TestQuotaCommandOnAFreshInstallReportsReadingOff(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	withTestHome(t, t.TempDir())

	data := runJSON(t, "--state-dir", state, "--format", "json", "quota")
	for _, name := range []string{"codex", "claude"} {
		client := quotaClientFromJSON(t, data, name)
		if client["applicable"] != true || client["failure"] != "probe_disabled" {
			t.Fatalf("%s = %v, want reading off reported as probe_disabled", name, client)
		}
	}
	if _, err := os.Stat(filepath.Join(state, "agentdeck.sqlite3")); !os.IsNotExist(err) {
		t.Fatalf("agentdeck quota created state (stat err %v); it must write nothing", err)
	}
}

func TestQuotaCommandReportsTheGateAsAPayloadStateAtExitZero(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	withTestHome(t, t.TempDir())
	seedQuotaState(t, state, func(s *quota.Settings) { s.ProbeEnabled = true }, "claude")

	data := runJSON(t, "--state-dir", state, "--format", "json", "quota")
	codex := quotaClientFromJSON(t, data, "codex")
	if codex["applicable"] != false || codex["applicable_reason"] != "not_official" {
		t.Fatalf("codex = %v, want applicable false with not_official", codex)
	}
	claude := quotaClientFromJSON(t, data, "claude")
	if claude["failure"] != "never_probed" || claude["attribution_confirmed"] != false {
		t.Fatalf("claude = %v, want never_probed without confirmed attribution", claude)
	}

	var text bytes.Buffer
	if err := run([]string{"--state-dir", state, "quota"}, bytes.NewReader(nil), &text); err != nil {
		t.Fatalf("text quota: %v", err)
	}
	for _, want := range []string{"Codex: not applicable, provider is not official", "Claude: no figures, not yet observed"} {
		if !strings.Contains(text.String(), want) {
			t.Fatalf("text output %q does not contain %q", text.String(), want)
		}
	}
}

func TestQuotaCommandRendersFiguresAsText(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	withTestHome(t, t.TempDir())
	seedQuotaState(t, state, func(s *quota.Settings) { s.ProbeEnabled = true }, "claude")
	database, err := store.Open(context.Background(), state)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	now := time.Now().UTC()
	if _, _, _, err := quota.NewStore(database.DB).Record(context.Background(), quota.Observation{
		Client: quota.ClientClaude, WindowKey: quota.ClaudeWindowFiveHour, Source: quota.SourceClaudeStatusLine,
		ObservedAt: now, WindowMinutes: 300, UsedPercent: 64, ResetsAt: now.Add(2 * time.Hour),
	}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	database.Close()

	var text bytes.Buffer
	if err := run([]string{"--state-dir", state, "quota"}, bytes.NewReader(nil), &text); err != nil {
		t.Fatalf("text quota: %v", err)
	}
	for _, want := range []string{
		"Claude, plan not reported, via claude_statusline", "account attribution cannot be confirmed",
		"5-hour window", "64%", "tightest", "(observed ", "(via claude_statusline)",
	} {
		if !strings.Contains(text.String(), want) {
			t.Fatalf("text output %q does not contain %q", text.String(), want)
		}
	}
	// No allowance object means no line: an unavailable count reads as a figure.
	if strings.Contains(text.String(), "reset allowance") {
		t.Fatalf("text output %q names a reset allowance nobody reported", text.String())
	}
}

// Codex PR #5 twelfth review, P2: the text renderer printed wire-format
// RFC3339 timestamps verbatim (UTC offsets and sub-second precision) instead
// of routing them through the CLI's established local-display formatter,
// unlike every other human-readable time surface in this repo.
func TestQuotaCommandRendersTimestampsInTheLocalDisplayZone(t *testing.T) {
	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("America/New_York zoneinfo unavailable: %v", err)
	}
	usePinnedDisplayZone(t, location)

	state := filepath.Join(t.TempDir(), "state")
	withTestHome(t, t.TempDir())
	seedQuotaState(t, state, func(s *quota.Settings) { s.ProbeEnabled = true }, "claude")
	database, err := store.Open(context.Background(), state)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	observedAt := time.Date(2026, 9, 10, 14, 30, 0, 0, time.UTC)
	if _, _, _, err := quota.NewStore(database.DB).Record(context.Background(), quota.Observation{
		Client: quota.ClientClaude, WindowKey: quota.ClaudeWindowFiveHour, Source: quota.SourceClaudeStatusLine,
		ObservedAt: observedAt, WindowMinutes: 300, UsedPercent: 64, ResetsAt: observedAt.Add(2 * time.Hour),
	}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	database.Close()

	var text bytes.Buffer
	if err := run([]string{"--state-dir", state, "quota"}, bytes.NewReader(nil), &text); err != nil {
		t.Fatalf("text quota: %v", err)
	}
	output := text.String()
	if strings.Contains(output, "2026-09-10T") {
		t.Fatalf("text output %q still carries a raw RFC3339 timestamp instead of the local display zone", output)
	}
	for _, want := range []string{
		"observed 2026-09-10 10:30:00 America/New_York",
		"resets 2026-09-10 12:30:00 America/New_York",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("text output %q does not contain %q", output, want)
		}
	}
}

func strPtr(s string) *string { return &s }

// Codex PR #5 ninth review, P2: a flat "%.0f%%" rounded 89.6 up to a
// displayed "90%" that had not actually crossed the 90% threshold the tint
// and alert boundaries both still correctly evaluate against the raw value.
func TestQuotaPercentTextPreservesPrecisionAtThresholds(t *testing.T) {
	cases := []struct {
		value float64
		want  string
	}{
		{64, "  64%"},
		{89.6, " 89.6%"},
		{74.6, " 74.6%"},
		{90, "  90%"},
		{89.96, "  90%"},
	}
	for _, c := range cases {
		if got := quotaPercentText(c.value); got != c.want {
			t.Fatalf("quotaPercentText(%v) = %q, want %q", c.value, got, c.want)
		}
	}
}

func TestQuotaCommandRendersUnavailableResetAllowanceTotal(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	withTestHome(t, t.TempDir())
	seedQuotaState(t, state, func(s *quota.Settings) { s.ProbeEnabled = true }, "codex")
	database, err := store.Open(context.Background(), state)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	now := time.Now().UTC()
	quotaStore := quota.NewStore(database.DB)
	if _, _, _, err := quotaStore.Record(context.Background(), quota.Observation{
		Client: quota.ClientCodex, AccountID: "acct", WindowKey: "codex", Source: quota.SourceCodex,
		ObservedAt: now, WindowMinutes: 300, UsedPercent: 64, ResetsAt: now.Add(2 * time.Hour),
	}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	if err := quotaStore.PutEnvelope(context.Background(), quota.EnvelopeRecord{
		Client: quota.ClientCodex, AccountID: "acct", Applicable: true, Source: quota.SourceCodex, ObservedAt: now,
		ResetAllowance: quota.ResetAllowance{Remaining: 3, HasRemaining: true, TotalReason: quota.ReasonNotReported},
	}); err != nil {
		t.Fatalf("PutEnvelope: %v", err)
	}
	database.Close()

	var text bytes.Buffer
	if err := run([]string{"--state-dir", state, "quota"}, bytes.NewReader(nil), &text); err != nil {
		t.Fatalf("text quota: %v", err)
	}
	if want := "reset allowance: 3 remaining, total not reported"; !strings.Contains(text.String(), want) {
		t.Fatalf("text output %q does not contain %q", text.String(), want)
	}

	database, err = store.Open(context.Background(), state)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if _, err := database.DB.Exec(`UPDATE quota_envelopes_v2 SET reset_remaining=0,reset_has_remaining=0 WHERE client='codex'`); err != nil {
		t.Fatal(err)
	}
	database.Close()
	text.Reset()
	if err := run([]string{"--state-dir", state, "quota"}, bytes.NewReader(nil), &text); err != nil {
		t.Fatalf("text quota: %v", err)
	}
	if !strings.Contains(text.String(), "Codex, ") || strings.Contains(text.String(), "reset allowance") {
		t.Fatalf("text output %q names an allowance without any count", text.String())
	}
}

// TestDesktopQuotaRefreshManualFailureAfterSuccessStaysVisible is WC-R1-F1's
// regression: a manual failure leaves the envelope's FailureAt untouched
// (GS-R3-F1), so a probe that fails manually right after a success must not
// be judged by comparing that stale FailureAt against the last observation.
// It also covers WC-R1-F2 (the CLI text must not read "last probe probe
// failed") and WC-R2-F1 (a manual parse failure must still carry the
// observation instant of the failed attempt, requirements.md clause 6,
// even though FailureAt itself stays untouched).
func TestDesktopQuotaRefreshManualFailureAfterSuccessStaysVisible(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	withTestHome(t, t.TempDir())
	seedQuotaState(t, state, func(s *quota.Settings) { s.ProbeEnabled = true }, "codex", "claude")

	codexFail, claudeFail := false, false
	previousService := quotaRefreshService
	quotaRefreshService = func(stateRoot, home string) desktop.Service {
		return desktop.Service{
			StateRoot: stateRoot, Home: home,
			QuotaProbeCodex: func(_ context.Context, observedAt time.Time, _ time.Duration) (quota.CodexResult, error) {
				if codexFail {
					return quota.CodexResult{}, errors.New("boom")
				}
				return quota.CodexResult{AccountID: "acct", Plan: "pro", Windows: []quota.Observation{{
					Client: quota.ClientCodex, AccountID: "acct", WindowKey: "codex", Source: quota.SourceCodex,
					ObservedAt: observedAt, WindowMinutes: 300, UsedPercent: 40, ResetsAt: observedAt.Add(4 * time.Hour),
				}}}, nil
			},
			QuotaProbeClaudeProse: func(_ context.Context, observedAt time.Time, _ time.Duration) (quota.ClaudeProseResult, error) {
				if claudeFail {
					return quota.ClaudeProseResult{}, &quota.ClaudeFailureError{Kind: quota.ClaudeFailureParse, Err: errors.New("bad output")}
				}
				return quota.ClaudeProseResult{Windows: []quota.Observation{{
					Client: quota.ClientClaude, WindowKey: quota.ClaudeWindowFiveHour, Source: quota.SourceClaudeProse,
					ObservedAt: observedAt, WindowMinutes: 300, UsedPercent: 30, ResetsAt: observedAt.Add(3 * time.Hour),
				}}}, nil
			},
		}
	}
	t.Cleanup(func() { quotaRefreshService = previousService })

	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-refresh", "--manual")

	codexFail, claudeFail = true, true
	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-refresh", "--manual")

	data := runJSON(t, "--state-dir", state, "--format", "json", "quota")
	codex := quotaClientFromJSON(t, data, "codex")
	windows, _ := codex["windows"].([]any)
	if codex["failure"] != "probe_failed" || len(windows) != 1 {
		t.Fatalf("codex = %v, want the manual probe failure visible with the last figure kept (WC-R1-F1)", codex)
	}
	claude := quotaClientFromJSON(t, data, "claude")
	claudeWindows, _ := claude["windows"].([]any)
	if claude["failure"] != "parse_failed" || len(claudeWindows) != 0 {
		t.Fatalf("claude = %v, want the manual parse failure visible with no figure re-presented (requirements.md clause 6)", claude)
	}
	if claude["observed_at"] == nil || claude["observed_at"] == "" {
		t.Fatalf("claude = %v, want observed_at set to the manual attempt's instant (requirements.md clause 6, WC-R2-F1)", claude)
	}

	var text bytes.Buffer
	if err := run([]string{"--state-dir", state, "quota"}, bytes.NewReader(nil), &text); err != nil {
		t.Fatalf("text quota: %v", err)
	}
	if !strings.Contains(text.String(), "last probe failed") {
		t.Fatalf("text output %q does not contain %q", text.String(), "last probe failed")
	}
	if strings.Contains(text.String(), "probe probe") {
		t.Fatalf("text output %q duplicates the word probe (WC-R1-F2)", text.String())
	}
	if !strings.Contains(text.String(), "attempted") {
		t.Fatalf("text output %q does not report the failed attempt's instant (WC-R2-F1)", text.String())
	}
}

func TestQuotaCommandRejectsAnUnsupportedFormat(t *testing.T) {
	withTestHome(t, t.TempDir())
	if err := run([]string{"--state-dir", filepath.Join(t.TempDir(), "state"), "--format", "ndjson", "quota"}, bytes.NewReader(nil), &bytes.Buffer{}); err == nil {
		t.Fatal("agentdeck quota accepted --format ndjson")
	}
}

type fakeQuotaRefresh struct{ codexCalls, claudeCalls int }

func withFakeQuotaRefresh(t *testing.T, used float64) *fakeQuotaRefresh {
	t.Helper()
	fake := &fakeQuotaRefresh{}
	// One provider window keeps the same reset instant across refreshes.
	resetAt := time.Now().UTC().Add(3 * time.Hour).Truncate(time.Second)
	previousService := quotaRefreshService
	quotaRefreshService = func(stateRoot, home string) desktop.Service {
		return desktop.Service{
			StateRoot: stateRoot, Home: home,
			QuotaProbeCodex: func(_ context.Context, observedAt time.Time, _ time.Duration) (quota.CodexResult, error) {
				fake.codexCalls++
				return quota.CodexResult{AccountID: "acct", Plan: "pro", Windows: []quota.Observation{{
					Client: quota.ClientCodex, AccountID: "acct", WindowKey: "codex", Source: quota.SourceCodex,
					ObservedAt: observedAt, WindowMinutes: 300, UsedPercent: used, ResetsAt: resetAt,
				}}}, nil
			},
			QuotaProbeClaudeProse: func(_ context.Context, _ time.Time, _ time.Duration) (quota.ClaudeProseResult, error) {
				fake.claudeCalls++
				return quota.ClaudeProseResult{}, nil
			},
		}
	}
	t.Cleanup(func() { quotaRefreshService = previousService })
	return fake
}

func quotaRefreshAlerts(t *testing.T, data map[string]any) []map[string]any {
	t.Helper()
	raw, ok := data["alerts"].([]any)
	if !ok {
		t.Fatalf("alerts = %#v, want an array", data["alerts"])
	}
	alerts := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		alerts = append(alerts, item.(map[string]any))
	}
	return alerts
}

func TestDesktopQuotaRefreshReturnsDueAlertsForTheAppToDeliver(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	withTestHome(t, t.TempDir())
	seedQuotaState(t, state, func(s *quota.Settings) {
		s.ProbeEnabled, s.AlertsEnabled, s.AlertThresholds = true, true, []float64{75}
	}, "codex", "claude")
	fake := withFakeQuotaRefresh(t, 80)

	data := runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-refresh", "--manual")
	if fake.codexCalls != 1 || fake.claudeCalls != 1 {
		t.Fatalf("probes = codex %d, claude %d, want one each", fake.codexCalls, fake.claudeCalls)
	}
	alerts := quotaRefreshAlerts(t, data)
	if _, ok := data["state_root_id"]; ok {
		t.Fatal("unguarded refresh emitted root proof")
	}
	if len(alerts) != 1 || alerts[0]["generation"] != 0.0 || !strings.HasPrefix(fmt.Sprint(alerts[0]["id"]), "qa2.") {
		t.Fatal("incorrect Codex generation or ID", alerts)
	}
	if len(alerts) != 1 || alerts[0]["client"] != "codex" || alerts[0]["kind"] != "threshold" || alerts[0]["threshold"] != 75.0 ||
		alerts[0]["used_percent"] != 80.0 || alerts[0]["window_minutes"] != 300.0 || alerts[0]["id"] == "" {
		t.Fatalf("alerts = %+v, want one Codex threshold notice at 75 naming the window length and figure", alerts)
	}
	if encoded, _ := json.Marshal(alerts); strings.Contains(string(encoded), "acct") {
		t.Fatalf("alerts %s carry an account identifier", encoded)
	}
	gates, _ := data["gate_reasons"].(map[string]any)
	if gates["codex"] != nil || gates["claude"] != nil {
		t.Fatalf("gate_reasons = %v, want both allowed", gates)
	}

	// Not acknowledged: the app could not post it, so it is offered again.
	again := quotaRefreshAlerts(t, runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-refresh", "--manual"))
	if len(again) != 1 || again[0]["id"] != alerts[0]["id"] {
		t.Fatalf("unacknowledged alert on the next refresh = %+v, want the same id again", again)
	}

	ack := runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-alerts", "ack", "--id", alerts[0]["id"].(string))
	if ack["acknowledged"] != 1.0 {
		t.Fatalf("ack = %v, want acknowledged 1", ack)
	}
	if after := quotaRefreshAlerts(t, runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-refresh", "--manual")); len(after) != 0 {
		t.Fatalf("alerts after acknowledgement = %+v, want none", after)
	}
}

func TestDesktopQuotaAlertEnvelopeCycleBinding(t *testing.T) {
	ctx := context.Background()
	state := t.TempDir()
	core, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	lock, err := store.AcquireQuotaRefreshLock(ctx, state, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	settings := quota.DefaultSettings()
	settings.ProbeEnabled, settings.AlertsEnabled, settings.AlertThresholds = true, true, []float64{75}
	if err := quota.SaveSettings(ctx, core, settings); err != nil {
		t.Fatal(err)
	}
	if err := core.RecordSelection(ctx, store.Selection{Client: "claude", ProviderName: "official", SelectedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	s := quota.NewWritableStore(core)
	now := time.Now().UTC()
	cycle, err := s.BeginRefreshCycle(ctx, lock, now)
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.ReconcileQuotaDelivery(ctx, cycle)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := g.ApplyClaudeIdentity(ctx, quota.IdentityObservation{State: quota.IdentitySignedOut}, time.Time{}, time.Time{})
	if err != nil || identity.Generation != 1 {
		t.Fatal(identity, err)
	}
	out, err := s.CommitClaudeUsage(ctx, cycle, 1, quota.ClaudeProseResult{Windows: []quota.Observation{{WindowKey: "five_hour", UsedPercent: 90, ResetsAt: now.Add(time.Hour)}}}, identity)
	if err != nil || out != quota.WriteCommitted {
		t.Fatal(out, err)
	}
	due, err := quota.DueAlerts(ctx, s, true, map[quota.Client]bool{quota.ClientClaude: true}, quota.AlertConfig{Enabled: true, Thresholds: []float64{75}}, now)
	if err != nil || len(due) != 1 {
		t.Fatal(due, err)
	}
	check := func(c quota.RefreshCycle, guard *quota.QuotaDeliveryGuard, wantProof bool) {
		t.Helper()
		var buf bytes.Buffer
		result, err := desktopQuotaAlertEnvelope(ctx, s, c, quota.RefreshDeliveryGuards{quota.ClientClaude: guard}, "", settings, quota.RefreshOutcome{GateReasons: map[quota.Client]quota.Reason{quota.ClientClaude: ""}}, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeEnvelope(&buf, "json", "desktop.quota-refresh", result, false, nil); err != nil {
			t.Fatal(err)
		}
		var wire struct {
			Data struct {
				Root   *string           `json:"state_root_id"`
				Roots  map[string]string `json:"state_root_ids"`
				Alerts []struct {
					ID         string
					Generation *int64
				}
			}
		}
		if err := json.Unmarshal(buf.Bytes(), &wire); err != nil {
			t.Fatal(err)
		}
		if !wantProof {
			if wire.Data.Root != nil || len(wire.Data.Alerts) != 0 {
				t.Fatal("unbound Claude proof", buf.String())
			}
			return
		}
		if wire.Data.Root == nil || *wire.Data.Root != g.StateRootID() || len(wire.Data.Roots) != 1 || wire.Data.Roots["claude"] != *wire.Data.Root ||
			len(wire.Data.Alerts) != 1 || wire.Data.Alerts[0].Generation == nil || *wire.Data.Alerts[0].Generation != 1 || wire.Data.Alerts[0].ID != due[0].ID {
			t.Fatal(buf.String())
		}
	}
	check(cycle, g, true)
	missing, err := desktopQuotaAlertEnvelope(ctx, s, cycle, quota.RefreshDeliveryGuards{quota.ClientClaude: g}, "", settings, quota.RefreshOutcome{}, now)
	if err != nil || len(missing.Alerts) != 0 {
		t.Fatalf("missing provider outcome emitted alerts: %+v: %v", missing.Alerts, err)
	}
	check(cycle, nil, false)
	next, err := s.BeginRefreshCycle(ctx, lock, now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	check(next, g, false)
	check(cycle, g, false)
}

func TestDesktopQuotaRefreshWithReadingOffProbesAndEvaluatesNothing(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	withTestHome(t, t.TempDir())
	seedQuotaState(t, state, func(s *quota.Settings) { s.AlertsEnabled = true }, "codex", "claude")
	fake := withFakeQuotaRefresh(t, 95)

	data := runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-refresh", "--manual")
	if alerts := quotaRefreshAlerts(t, data); fake.codexCalls != 0 || fake.claudeCalls != 0 || len(alerts) != 0 {
		t.Fatalf("with reading off: probes codex %d claude %d, alerts %d, want none", fake.codexCalls, fake.claudeCalls, len(alerts))
	}
	gates, _ := data["gate_reasons"].(map[string]any)
	if gates["codex"] != "probe_disabled" || gates["claude"] != "probe_disabled" {
		t.Fatalf("gate_reasons = %v, want probe_disabled for both", gates)
	}
}

// Codex PR #5 eleventh review, P2: a provider-selection read failure now
// reports ReasonProbeFailed instead of falling through as a false
// not_official, but this handler's officialClients map still treated every
// reason other than ReasonNotOfficial as a confirmed official gate --
// letting a retained window whose gate is genuinely unknown still fire a
// threshold alert.
func TestDesktopQuotaRefreshSuppressesAlertsWhenTheProviderGateIsUnknown(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	withTestHome(t, t.TempDir())
	seedQuotaState(t, state, func(s *quota.Settings) {
		s.ProbeEnabled, s.AlertsEnabled, s.AlertThresholds = true, true, []float64{75}
	})
	withFakeQuotaRefresh(t, 80)

	database, err := store.Open(context.Background(), state)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	now := time.Now().UTC()
	if _, _, _, err := quota.NewStore(database.DB).Record(context.Background(), quota.Observation{
		Client: quota.ClientCodex, AccountID: "acct", WindowKey: "codex", Source: quota.SourceCodex,
		ObservedAt: now, WindowMinutes: 300, UsedPercent: 90, ResetsAt: now.Add(3 * time.Hour),
	}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	if _, err := database.DB.ExecContext(context.Background(), "DROP TABLE operations"); err != nil {
		t.Fatalf("DROP TABLE operations: %v", err)
	}
	database.Close()

	data := runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-refresh", "--manual")
	gates, _ := data["gate_reasons"].(map[string]any)
	if gates["codex"] != string(quota.ReasonProbeFailed) {
		t.Fatalf("gate_reasons = %v, want codex probe_failed", gates)
	}
	if alerts := quotaRefreshAlerts(t, data); len(alerts) != 0 {
		t.Fatalf("alerts = %+v, want none: a client whose gate could not be evaluated must not be treated as confirmed official", alerts)
	}
}

func TestDesktopQuotaAlertsAckRejectsAnInvalidIDAndRecordsNothing(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	withTestHome(t, t.TempDir())
	seedQuotaState(t, state, func(s *quota.Settings) {
		s.ProbeEnabled, s.AlertsEnabled, s.AlertThresholds = true, true, []float64{75}
	}, "codex", "claude")
	withFakeQuotaRefresh(t, 80)
	alerts := quotaRefreshAlerts(t, runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-refresh", "--manual"))
	if len(alerts) != 1 {
		t.Fatalf("alerts = %+v, want one", alerts)
	}

	var out bytes.Buffer
	err := run([]string{"--state-dir", state, "--format", "json", "desktop", "quota-alerts", "ack", "--id", alerts[0]["id"].(string), "--id", "qa1.forged"}, bytes.NewReader(nil), &out)
	var input *inputError
	if !errors.As(err, &input) {
		t.Fatalf("ack with a forged id = %v, want an input error", err)
	}
	if still := quotaRefreshAlerts(t, runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-refresh", "--manual")); len(still) != 1 {
		t.Fatalf("after a rejected batch = %+v, want the valid alert still due (nothing recorded)", still)
	}
	if err := run([]string{"--state-dir", state, "desktop", "quota-alerts", "ack", "--id", alerts[0]["id"].(string)}, bytes.NewReader(nil), &bytes.Buffer{}); err == nil {
		t.Fatal("ack accepted a non-json format")
	}
}

func claudeSettingsPath(home string) string {
	return filepath.Join(home, ".claude", "settings.json")
}

func writeClaudeSettings(t *testing.T, home, contents string) {
	t.Helper()
	path := claudeSettingsPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatalf("write settings.json: %v", err)
	}
}

func claudeStatusLineCommand(t *testing.T, home string) string {
	t.Helper()
	contents, err := os.ReadFile(claudeSettingsPath(home))
	if err != nil {
		t.Fatalf("read settings.json: %v", err)
	}
	var document struct {
		StatusLine struct {
			Command string `json:"command"`
		} `json:"statusLine"`
	}
	if err := json.Unmarshal(contents, &document); err != nil {
		t.Fatalf("decode settings.json %s: %v", contents, err)
	}
	return document.StatusLine.Command
}

func TestDesktopQuotaSettingsTurningReadingOffRestoresTheStatusLineAndKeepsObservations(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(t.TempDir(), "state")
	writeClaudeSettings(t, home, `{"statusLine":{"type":"command","command":"printf prior"}}`)

	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "on")
	enabled := runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-statusline", "enable")
	if enabled["consent"] != true || !strings.HasSuffix(claudeStatusLineCommand(t, home), " quota capture") {
		t.Fatalf("enable = %v, statusLine = %q, want AgentDeck's capture command registered", enabled, claudeStatusLineCommand(t, home))
	}

	database, err := store.Open(context.Background(), state)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	now := time.Now().UTC()
	if _, _, _, err := quota.NewStore(database.DB).Record(context.Background(), quota.Observation{
		Client: quota.ClientClaude, WindowKey: quota.ClaudeWindowFiveHour, Source: quota.SourceClaudeStatusLine,
		ObservedAt: now, WindowMinutes: 300, UsedPercent: 10, ResetsAt: now.Add(time.Hour),
	}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	database.Close()

	data := runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "off")
	settings, _ := data["settings"].(map[string]any)
	if settings["reading"] != false || settings["statusline"] != false {
		t.Fatalf("settings = %v, want reading and consent both off", settings)
	}
	restore, _ := data["statusline_restore"].(map[string]any)
	if restore == nil || restore["outcome"] == "restore_incomplete" || restore["outcome"] == "failed" {
		t.Fatalf("statusline_restore = %v, want a completed restore", restore)
	}
	if got := claudeStatusLineCommand(t, home); got != "printf prior" {
		t.Fatalf("statusLine after reading off = %q, want the prior command restored", got)
	}

	database, err = store.Open(context.Background(), state)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer database.Close()
	windows, err := quota.NewStore(database.DB).Windows(context.Background(), quota.ClientClaude)
	if err != nil || len(windows) != 1 {
		t.Fatalf("windows = (%+v, %v), want the stored observation untouched", windows, err)
	}
}

func TestDesktopQuotaSettingsDisablingClaudeRestoresItsStatusLineRoute(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(t.TempDir(), "state")
	writeClaudeSettings(t, home, `{"statusLine":{"type":"command","command":"printf prior"}}`)

	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "on")
	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-statusline", "enable")
	data := runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--clients", "codex")

	settings, _ := data["settings"].(map[string]any)
	clients, _ := settings["clients"].([]any)
	if len(clients) != 1 || clients[0] != "codex" || settings["statusline"] != false {
		t.Fatalf("settings = %v, want Codex selected and Claude statusline consent cleared", settings)
	}
	restore, _ := data["statusline_restore"].(map[string]any)
	if restore == nil || restore["outcome"] == "restore_incomplete" || restore["outcome"] == "failed" {
		t.Fatalf("statusline_restore = %v, want a completed restore", restore)
	}
	if got := claudeStatusLineCommand(t, home); got != "printf prior" {
		t.Fatalf("statusLine after disabling Claude = %q, want the prior command restored", got)
	}
}

func TestDesktopQuotaSettingsReadingOffReportsRestoreIncompleteWhenTheFileChanged(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(t.TempDir(), "state")
	writeClaudeSettings(t, home, `{}`)

	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "on")
	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-statusline", "enable")
	command := claudeStatusLineCommand(t, home)
	altered, err := json.Marshal(map[string]any{"statusLine": map[string]any{"type": "command", "command": command, "padding": 1}})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	writeClaudeSettings(t, home, string(altered))

	data := runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "off")
	restore, _ := data["statusline_restore"].(map[string]any)
	if restore == nil || restore["outcome"] != "restore_incomplete" {
		t.Fatalf("statusline_restore = %v, want restore_incomplete", restore)
	}
	settings, _ := data["settings"].(map[string]any)
	if settings["statusline"] != false {
		t.Fatalf("settings = %v, want consent cleared even when restore is incomplete", settings)
	}
}

// Codex PR #5 sixth review, P2: managedStatusLineCommand recognizes any
// AgentDeck installation's route regardless of --state-dir (by design, for
// RestoreStatusLine's own dead-lock safety), so a state directory with no
// consent of its own must not attempt -- and thereby delete -- a route that
// belongs to a *different*, actively consented state directory.
func TestDesktopQuotaSettingsReadingOffPreservesAnotherStateDirsStatusLineRoute(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)

	stateB := filepath.Join(t.TempDir(), "state-b")
	runJSON(t, "--state-dir", stateB, "--format", "json", "desktop", "quota-settings", "--reading", "on")
	runJSON(t, "--state-dir", stateB, "--format", "json", "desktop", "quota-statusline", "enable")
	commandB := claudeStatusLineCommand(t, home)
	if commandB == "" {
		t.Fatal("state B did not register its own statusLine command")
	}

	stateA := filepath.Join(t.TempDir(), "state-a")
	runJSON(t, "--state-dir", stateA, "--format", "json", "desktop", "quota-settings", "--reading", "on")
	data := runJSON(t, "--state-dir", stateA, "--format", "json", "desktop", "quota-settings", "--reading", "off")
	if restore := data["statusline_restore"]; restore != nil {
		t.Fatalf("statusline_restore = %v, want no restore attempt: state A has no consent of its own", restore)
	}
	if got := claudeStatusLineCommand(t, home); got != commandB {
		t.Fatalf("statusLine command = %q, want state B's route %q left untouched", got, commandB)
	}
}

func TestDesktopQuotaSettingsLeavesAUsersOwnStatusLineAlone(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(t.TempDir(), "state")
	original := `{"statusLine":{"type":"command","command":"python3 ~/.claude/statusline.py"}}`
	writeClaudeSettings(t, home, original)

	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "on")
	data := runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "off")
	if data["statusline_restore"] != nil {
		t.Fatalf("statusline_restore = %v, want nothing restored when AgentDeck never installed the route", data["statusline_restore"])
	}
	contents, err := os.ReadFile(claudeSettingsPath(home))
	if err != nil || string(contents) != original {
		t.Fatalf("settings.json = (%q, %v), want it untouched", contents, err)
	}
}

func TestDesktopQuotaStatusLineEnableRequiresReadingOn(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(t.TempDir(), "state")
	seedQuotaState(t, state, func(*quota.Settings) {})

	if err := run([]string{"--state-dir", state, "--format", "json", "desktop", "quota-statusline", "enable"}, bytes.NewReader(nil), &bytes.Buffer{}); err == nil {
		t.Fatal("status-line consent was reachable while reading is off")
	}
	if _, err := os.Stat(claudeSettingsPath(home)); !os.IsNotExist(err) {
		t.Fatalf("settings.json was written (stat err %v)", err)
	}
}

// Codex PR #5 P1: RestoreStatusLine reports a failed write as Outcome=Failed
// with no Go error; runDesktopQuotaStatusLine must not record consent as
// withdrawn when the file's actual on-disk state is unknown -- AgentDeck's
// registration may still be active there.
func TestDesktopQuotaStatusLineDisableKeepsConsentWhenTheRestoreWriteFails(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(t.TempDir(), "state")
	writeClaudeSettings(t, home, `{"statusLine":{"type":"command","command":"printf prior"}}`)

	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "on")
	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-statusline", "enable")

	settingsPath := claudeSettingsPath(home)
	if err := exec.Command("chflags", "uchg", settingsPath).Run(); err != nil {
		t.Skipf("chflags unavailable in this environment: %v", err)
	}
	t.Cleanup(func() { _ = exec.Command("chflags", "nouchg", settingsPath).Run() })

	if err := run([]string{"--state-dir", state, "--format", "json", "desktop", "quota-statusline", "disable"}, bytes.NewReader(nil), &bytes.Buffer{}); err == nil {
		t.Fatal("disable succeeded against an immutable settings.json")
	}

	database, err := store.Open(context.Background(), state)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer database.Close()
	settings, err := quota.LoadSettings(context.Background(), database)
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if !settings.StatusLineConsent {
		t.Fatalf("StatusLineConsent = false after a failed restore, want it preserved as true")
	}
}

func TestDesktopQuotaSettingsReadingOffKeepsConsentWhenRestoreFails(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(t.TempDir(), "state")
	writeClaudeSettings(t, home, `{"statusLine":{"type":"command","command":"printf prior"}}`)

	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "on")
	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-statusline", "enable")
	settingsPath := claudeSettingsPath(home)
	if err := exec.Command("chflags", "uchg", settingsPath).Run(); err != nil {
		t.Skipf("chflags unavailable in this environment: %v", err)
	}
	t.Cleanup(func() { _ = exec.Command("chflags", "nouchg", settingsPath).Run() })

	if err := run([]string{"--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "off"}, bytes.NewReader(nil), &bytes.Buffer{}); err == nil {
		t.Fatal("reading-off succeeded against an immutable settings.json")
	}
	database, err := store.Open(context.Background(), state)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer database.Close()
	settings, err := quota.LoadSettings(context.Background(), database)
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if !settings.StatusLineConsent {
		t.Fatal("failed restore cleared durable consent while AgentDeck's route may still be installed")
	}
}

// Codex PR #5 eighth review, P2: a failed restore used to leave next
// carrying StatusLineConsent=true with ProbeEnabled=false, a combination
// Settings.Validate() rejects with its own generic message before the
// caller ever sees the more specific, structured restore-failure result.
// The app needs that structured result -- a bare validation error is not
// decodable into the statusline-restore outcome it can present.
func TestDesktopQuotaSettingsReadingOffReportsTheStructuredRestoreFailure(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(t.TempDir(), "state")
	writeClaudeSettings(t, home, `{"statusLine":{"type":"command","command":"printf prior"}}`)

	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "on")
	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-statusline", "enable")
	settingsPath := claudeSettingsPath(home)
	if err := exec.Command("chflags", "uchg", settingsPath).Run(); err != nil {
		t.Skipf("chflags unavailable in this environment: %v", err)
	}
	t.Cleanup(func() { _ = exec.Command("chflags", "nouchg", settingsPath).Run() })

	var stdout bytes.Buffer
	if err := run([]string{"--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "off"}, bytes.NewReader(nil), &stdout); err == nil {
		t.Fatal("reading-off succeeded against an immutable settings.json")
	}
	var envelope map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("stdout is not decodable JSON (want the structured restore-failure result, not a generic invalid-settings error): %v\n%s", err, stdout.String())
	}
	data, _ := envelope["data"].(map[string]any)
	restore, _ := data["statusline_restore"].(map[string]any)
	if restore == nil || restore["outcome"] != "failed" {
		t.Fatalf("data.statusline_restore = %v, want the failed restore result surfaced instead of a generic invalid-settings error", data)
	}
}

func TestDesktopQuotaStatusLineEnableRollsBackRouteWhenConsentSaveFails(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(t.TempDir(), "state")
	writeClaudeSettings(t, home, `{"statusLine":{"type":"command","command":"printf prior"}}`)
	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "on")

	previousSave := saveQuotaStatusLineSettings
	saveQuotaStatusLineSettings = func(context.Context, quota.SettingStore, quota.Settings) error {
		return errors.New("injected settings write failure")
	}
	t.Cleanup(func() { saveQuotaStatusLineSettings = previousSave })

	if err := run([]string{"--state-dir", state, "--format", "json", "desktop", "quota-statusline", "enable"}, bytes.NewReader(nil), &bytes.Buffer{}); err == nil {
		t.Fatal("enable unexpectedly succeeded when consent persistence failed")
	}
	if got := claudeStatusLineCommand(t, home); got != "printf prior" {
		t.Fatalf("statusLine = %q, want the newly installed route rolled back to the prior command", got)
	}
}

// Codex PR #5 tenth review, P2: mirror image of the enable-side rollback
// above. A disable can have RestoreStatusLine already remove AgentDeck's
// route from settings.json before the consent-persistence write fails; core
// state then still carries the pre-call StatusLineConsent=true (the save
// never committed), so the next load would present capture as enabled while
// no route is actually installed. The route must be reinstalled so the file
// agrees with what core state still says.
// Codex PR #5 tenth review, P2: the app loads settings by running
// `quota-settings` with no mutation flags, which used to unconditionally
// save the just-read value back -- turning a read into a read-modify-write
// that could silently undo a confirmed write from a concurrent helper
// process landing between the read and this save. A call with no mutation
// flags must not persist anything at all.
func TestDesktopQuotaSettingsNoFlagsDoesNotPersist(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(t.TempDir(), "state")
	seedQuotaState(t, state, func(s *quota.Settings) { s.ProbeEnabled = true })

	previousSave := saveQuotaSettings
	saveCalls := 0
	saveQuotaSettings = func(ctx context.Context, store quota.SettingStore, s quota.Settings) error {
		saveCalls++
		return previousSave(ctx, store, s)
	}
	t.Cleanup(func() { saveQuotaSettings = previousSave })

	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings")

	if saveCalls != 0 {
		t.Fatalf("SaveSettings was called %d times for a no-flag (read-only) quota-settings invocation, want 0", saveCalls)
	}
}

// Companion to the read-only test above: an actual mutation must still
// persist normally, so the read-only fast path never swallows a real write.
func TestDesktopQuotaSettingsWithFlagsStillPersists(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(t.TempDir(), "state")
	seedQuotaState(t, state, func(s *quota.Settings) { s.ProbeEnabled = false })

	previousSave := saveQuotaSettings
	saveCalls := 0
	saveQuotaSettings = func(ctx context.Context, store quota.SettingStore, s quota.Settings) error {
		saveCalls++
		return previousSave(ctx, store, s)
	}
	t.Cleanup(func() { saveQuotaSettings = previousSave })

	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "on")

	if saveCalls != 1 {
		t.Fatalf("SaveSettings was called %d times for an actual reading change, want exactly 1", saveCalls)
	}
}

// Codex PR #5 twelfth review, P2: SetSettings commits before running
// secureFiles, so a post-commit ErrSettingsSecureFilesFailed means the
// write already persisted -- returning a bare error here (undecodable to
// the app, whose transport reads JSON not this process's exit status) made
// an already-committed change look uncommitted, and would skip the
// settingsRow==nil-gated snapshot refresh a real reading change triggers.
func TestDesktopQuotaSettingsReportsAPersistedResultWhenPermissionHardeningFails(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(t.TempDir(), "state")
	seedQuotaState(t, state, func(s *quota.Settings) { s.ProbeEnabled = false })

	previousSave := saveQuotaSettings
	saveQuotaSettings = func(ctx context.Context, database quota.SettingStore, s quota.Settings) error {
		if err := previousSave(ctx, database, s); err != nil {
			return err
		}
		return fmt.Errorf("%w: chmod denied", store.ErrSettingsSecureFilesFailed)
	}
	t.Cleanup(func() { saveQuotaSettings = previousSave })

	data := runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "on")
	settings, _ := data["settings"].(map[string]any)
	if settings["reading"] != true {
		t.Fatalf("data = %v, want the structured settings result the caller can decode despite the permission-hardening error", data)
	}

	database, err := store.Open(context.Background(), state)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer database.Close()
	persisted, err := quota.LoadSettings(context.Background(), database)
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if !persisted.ProbeEnabled {
		t.Fatal("ProbeEnabled = false, want the reading change durably persisted despite the permission-hardening error")
	}
}

func TestDesktopQuotaStatusLineDisableReinstallsRouteWhenConsentSaveFails(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(t.TempDir(), "state")
	writeClaudeSettings(t, home, `{"statusLine":{"type":"command","command":"printf prior"}}`)
	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "on")
	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-statusline", "enable")
	installed := claudeStatusLineCommand(t, home)
	if !strings.HasSuffix(installed, " quota capture") {
		t.Fatalf("statusLine = %q after enable, want AgentDeck's own managed command installed", installed)
	}

	previousSave := saveQuotaStatusLineSettings
	saveQuotaStatusLineSettings = func(context.Context, quota.SettingStore, quota.Settings) error {
		return errors.New("injected settings write failure")
	}
	t.Cleanup(func() { saveQuotaStatusLineSettings = previousSave })

	if err := run([]string{"--state-dir", state, "--format", "json", "desktop", "quota-statusline", "disable"}, bytes.NewReader(nil), &bytes.Buffer{}); err == nil {
		t.Fatal("disable unexpectedly succeeded when consent persistence failed")
	}
	if got := claudeStatusLineCommand(t, home); got != installed {
		t.Fatalf("statusLine = %q, want the removed route reinstalled as %q since core state still records consent=true", got, installed)
	}
}

func TestDesktopQuotaSettingsReadingOffReinstallsRouteWhenSettingsSaveFails(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(t.TempDir(), "state")
	writeClaudeSettings(t, home, `{"statusLine":{"type":"command","command":"printf prior"},"unrelated":{"keep":true}}`)
	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "on")
	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-statusline", "enable")
	installed := claudeStatusLineCommand(t, home)
	ctx := context.Background()
	database, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	before, err := quota.LoadSettings(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, _, _, err := quota.NewStore(database.DB).Record(ctx, quota.Observation{
		Client: quota.ClientClaude, WindowKey: quota.ClaudeWindowFiveHour, Source: quota.SourceClaudeStatusLine,
		ObservedAt: now, WindowMinutes: 300, UsedPercent: 10, ResetsAt: now.Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	database.Close()
	wantErr := errors.New("injected settings write failure")
	previousSave := saveQuotaSettings
	saveQuotaSettings = func(context.Context, quota.SettingStore, quota.Settings) error { return wantErr }
	t.Cleanup(func() { saveQuotaSettings = previousSave })
	err = run([]string{"--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "off"}, bytes.NewReader(nil), &bytes.Buffer{})
	if !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want original save failure", err)
	}
	database, err = store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	after, err := quota.LoadSettings(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("settings changed: before=%+v after=%+v", before, after)
	}
	windows, err := quota.NewStore(database.DB).Windows(ctx, quota.ClientClaude)
	if err != nil || len(windows) != 1 || windows[0].UsedPercent != 10 {
		t.Fatalf("observations = %+v, %v", windows, err)
	}
	if got := claudeStatusLineCommand(t, home); got != installed {
		t.Fatalf("statusLine = %q, want removed route reinstalled as %q while settings retain consent", got, installed)
	}
	contents, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(contents, []byte(`"unrelated":{"keep":true}`)) {
		t.Fatalf("unrelated config lost: %s", contents)
	}
	// A later successful disable must still restore the original third-party route.
	saveQuotaSettings = previousSave
	database.Close()
	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "off")
	if got := claudeStatusLineCommand(t, home); got != "printf prior" {
		t.Fatalf("prior = %q", got)
	}
}

func TestDesktopQuotaSettingsRemovalSaveFailureBoundaries(t *testing.T) {
	for _, operation := range []struct{ name, flag, value string }{{"reading-off", "--reading", "off"}, {"claude-disable", "--clients", "codex"}} {
		for _, scenario := range []string{"precommit", "postcommit", "third-party-after", "other-install-after", "compensation-failure", "absent", "modified", "restore-failure"} {
			t.Run(operation.name+"/"+scenario, func(t *testing.T) {
				home := t.TempDir()
				withTestHome(t, home)
				state := filepath.Join(t.TempDir(), "state")
				writeClaudeSettings(t, home, `{"statusLine":{"type":"command","command":"printf prior"},"keep":true}`)
				runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "on")
				runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-statusline", "enable")
				installed := claudeStatusLineCommand(t, home)
				path := filepath.Join(home, ".claude", "settings.json")
				if scenario == "absent" {
					writeClaudeSettings(t, home, `{"keep":true}`)
				}
				if scenario == "modified" {
					b, err := json.Marshal(map[string]any{"statusLine": map[string]any{"type": "command", "command": installed, "padding": 1}, "keep": true})
					if err != nil {
						t.Fatal(err)
					}
					writeClaudeSettings(t, home, string(b))
				}
				if scenario == "restore-failure" {
					if err := os.WriteFile(filepath.Join(state, "usagehook-statusline-prior.json"), []byte(`{"existed":true}`), 0600); err != nil {
						t.Fatal(err)
					}
				}
				originalSave := saveQuotaSettings
				wantErr := errors.New("injected precommit failure")
				calls := 0
				saveQuotaSettings = func(ctx context.Context, db quota.SettingStore, settings quota.Settings) error {
					calls++
					switch scenario {
					case "postcommit":
						if err := originalSave(ctx, db, settings); err != nil {
							return err
						}
						return fmt.Errorf("%w: injected chmod failure", store.ErrSettingsSecureFilesFailed)
					case "third-party-after":
						writeClaudeSettings(t, home, `{"statusLine":{"type":"command","command":"printf later"},"keep":true}`)
					case "other-install-after":
						writeClaudeSettings(t, home, `{"statusLine":{"type":"command","command":"agentdeck --state-dir /other quota capture"},"keep":true}`)
					case "compensation-failure":
						if err := os.Remove(path); err != nil {
							t.Fatal(err)
						}
						if err := os.Mkdir(path, 0700); err != nil {
							t.Fatal(err)
						}
					}
					return wantErr
				}
				t.Cleanup(func() { saveQuotaSettings = originalSave })
				var out, stderr bytes.Buffer
				opts := &commandOptions{stateDir: state, format: "json", stdout: &out, stderr: &stderr}
				cmd := newDesktopQuotaSettingsCommand(opts)
				cmd.SetArgs([]string{operation.flag, operation.value})
				err := cmd.Execute()
				if scenario == "restore-failure" {
					if err == nil || !strings.Contains(err.Error(), "restore failed") || calls != 0 {
						t.Fatalf("restore failure: %v, saves=%d", err, calls)
					}
				} else if scenario == "postcommit" {
					if err != nil || !strings.Contains(stderr.String(), "advisory:") {
						t.Fatalf("postcommit: %v, stderr=%s", err, &stderr)
					}
					var result map[string]any
					if err := json.Unmarshal(out.Bytes(), &result); err != nil {
						t.Fatal(err)
					}
				} else if !errors.Is(err, wantErr) {
					t.Fatalf("error=%v, want original failure", err)
				}
				if scenario == "compensation-failure" {
					if !strings.Contains(err.Error(), "restore quota status-line route") {
						t.Fatalf("missing compensation failure: %v", err)
					}
				} else {
					want := installed
					switch scenario {
					case "postcommit":
						want = "printf prior"
					case "third-party-after":
						want = "printf later"
					case "other-install-after":
						want = "agentdeck --state-dir /other quota capture"
					case "absent", "modified":
						want = ""
					}
					if got := claudeStatusLineCommand(t, home); got != want {
						t.Fatalf("route=%q want=%q", got, want)
					}
				}
				db, err := store.Open(context.Background(), state)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				settings, err := quota.LoadSettings(context.Background(), db)
				if err != nil {
					t.Fatal(err)
				}
				if scenario == "postcommit" {
					if settings.StatusLineConsent {
						t.Fatal("postcommit consent remained enabled")
					}
					if operation.name == "reading-off" && settings.ProbeEnabled {
						t.Fatal("postcommit reading remained enabled")
					}
					if operation.name == "claude-disable" && settings.ClientEnabled(quota.ClientClaude) {
						t.Fatal("postcommit Claude remained enabled")
					}
				} else if !settings.ProbeEnabled || !settings.StatusLineConsent || !settings.ClientEnabled(quota.ClientClaude) {
					t.Fatalf("precommit settings changed: %+v", settings)
				}
			})
		}
	}
}

func TestDesktopQuotaStatusLineUsesEmbeddedHelperAbsolutePath(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(t.TempDir(), "state")
	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "on")

	previousExecutable := quotaExecutable
	quotaExecutable = func() (string, error) {
		return "/Applications/AgentDeck.app/Contents/Helpers/agentdeck", nil
	}
	t.Cleanup(func() { quotaExecutable = previousExecutable })

	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-statusline", "enable")
	want := "'/Applications/AgentDeck.app/Contents/Helpers/agentdeck' --state-dir " + shellQuote(state) + " quota capture"
	if got := claudeStatusLineCommand(t, home); got != want {
		t.Fatalf("statusLine = %q, want direct-download helper command %q", got, want)
	}
}

// Codex PR #5 fifth review, P2: the persisted command is later invoked by
// Claude from its own session/project working directory, not this
// process's, so a relative --state-dir must be resolved absolute before it
// is written into settings.json.
func TestDesktopQuotaStatusLineResolvesRelativeStateDirToAbsolute(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	workdir := t.TempDir()
	t.Chdir(workdir)

	runJSON(t, "--state-dir", "relative-state", "--format", "json", "desktop", "quota-settings", "--reading", "on")
	runJSON(t, "--state-dir", "relative-state", "--format", "json", "desktop", "quota-statusline", "enable")

	want := "agentdeck --state-dir " + shellQuote(filepath.Join(workdir, "relative-state")) + " quota capture"
	if got := claudeStatusLineCommand(t, home); got != want {
		t.Fatalf("statusLine = %q, want the relative --state-dir resolved absolute: %q", got, want)
	}
}

func TestDesktopQuotaRefreshUsesCrossProcessLock(t *testing.T) {
	const peer = "quota-refresh-lock-peer"
	if len(os.Args) >= 4 && os.Args[len(os.Args)-3] == peer {
		state, wantBusy := os.Args[len(os.Args)-2], os.Args[len(os.Args)-1] == "busy"
		var out bytes.Buffer
		err := run([]string{"--state-dir", state, "--format", "json", "desktop", "quota-refresh", "--local-only"}, bytes.NewReader(nil), &out)
		if wantBusy && !errors.Is(err, store.ErrStateBusy) || !wantBusy && err != nil {
			t.Fatalf("peer wants contention=%t, got %v, output %s", wantBusy, err, &out)
		}
		return
	}
	home := t.TempDir()
	state := filepath.Join(home, "state")
	seedQuotaState(t, state, func(s *quota.Settings) {})
	lock, err := store.AcquireQuotaRefreshLock(context.Background(), state, 0)
	if err != nil {
		t.Fatalf("AcquireQuotaRefreshLock: %v", err)
	}
	t.Cleanup(func() {
		if lock != nil {
			_ = lock.Release()
		}
	})
	runPeer := func(expect string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestDesktopQuotaRefreshUsesCrossProcessLock$",
			"-test.timeout=20s", "--", peer, state, expect)
		cmd.Env = append(os.Environ(), "HOME="+home, "CFFIXED_USER_HOME="+home)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("peer %s: %v\n%s", expect, err, output)
		}
	}
	runPeer("busy")
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	lock = nil
	runPeer("admitted")
}

func TestDesktopQuotaStatusLineMigrationSaveFailureKeepsOriginalRoute(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(t.TempDir(), "state")
	writeClaudeSettings(t, home, `{"statusLine":{"type":"command","command":"printf prior"}}`)
	previousExecutable := quotaExecutable
	quotaExecutable = func() (string, error) { return "/old/agentdeck", nil }
	t.Cleanup(func() { quotaExecutable = previousExecutable })
	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "on")
	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-statusline", "enable")
	installed := claudeStatusLineCommand(t, home)
	quotaExecutable = func() (string, error) { return "/new/agentdeck", nil }
	previousSave := saveQuotaStatusLineSettings
	wantErr := errors.New("migration precommit failure")
	saveQuotaStatusLineSettings = func(context.Context, quota.SettingStore, quota.Settings) error { return wantErr }
	t.Cleanup(func() { saveQuotaStatusLineSettings = previousSave })
	err := run([]string{"--state-dir", state, "--format", "json", "desktop", "quota-statusline", "enable"}, bytes.NewReader(nil), &bytes.Buffer{})
	if !errors.Is(err, wantErr) {
		t.Fatalf("error=%v", err)
	}
	if got := claudeStatusLineCommand(t, home); got != installed {
		t.Fatalf("route=%q; want original enabled route %q", got, installed)
	}
}

func TestBundledHelperPathResolvesOnlyLinksIntoAnAppBundle(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(root, "AgentDeck.app", "Contents", "Helpers", "agentdeck")
	cellar := filepath.Join(root, "Cellar", "agentdeck", "1.0.0", "bin", "agentdeck")
	for _, file := range []string{helper, cellar} {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	caskLink, formulaLink := filepath.Join(bin, "agentdeck"), filepath.Join(bin, "formula", "agentdeck")
	if err := os.Mkdir(filepath.Dir(formulaLink), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(helper, caskLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cellar, formulaLink); err != nil {
		t.Fatal(err)
	}
	// Each of these targets misses one part of <X>.app/Contents/Helpers/agentdeck.
	for i, parts := range [][]string{
		{"AgentDeck.app", "Contents", "MacOS", "agentdeck"},
		{"AgentDeck.app", "Resources", "Helpers", "agentdeck"},
		{"AgentDeck", "Contents", "Helpers", "agentdeck"},
		{"AgentDeck.app", "Contents", "Helpers", "agentdeck-other"},
	} {
		target := filepath.Join(append([]string{root, fmt.Sprintf("other-%d", i)}, parts...)...)
		link := filepath.Join(bin, fmt.Sprintf("other-%d", i))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, nil, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		if got := bundledHelperPath(link); got != link {
			t.Errorf("link to %s resolved to %s", strings.Join(parts, "/"), got)
		}
	}
	// The same helper reached through a symlinked parent directory.
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(helper)))), alias); err != nil {
		t.Fatal(err)
	}
	viaAlias := filepath.Join(alias, "AgentDeck.app", "Contents", "Helpers", "agentdeck")
	if _, err := os.Stat(viaAlias); err != nil {
		t.Fatal(err)
	}
	aliasLink, relativeLink, chainedLink := filepath.Join(bin, "via-alias"), filepath.Join(bin, "relative"), filepath.Join(bin, "chained")
	relative, err := filepath.Rel(bin, helper)
	if err != nil {
		t.Fatal(err)
	}
	loopA, loopB, dangling := filepath.Join(bin, "loop-a"), filepath.Join(bin, "loop-b"), filepath.Join(bin, "dangling")
	for link, target := range map[string]string{
		aliasLink: viaAlias, relativeLink: relative, chainedLink: caskLink, loopA: loopB, loopB: loopA,
		dangling: filepath.Join(root, "Gone.app", "Contents", "Helpers", "agentdeck"),
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ name, in, want string }{
		{"cask link", caskLink, helper},
		{"helper itself", helper, helper},
		{"helper under a symlinked parent stays as invoked", viaAlias, viaAlias},
		{"link to a helper under a symlinked parent keeps the link's spelling", aliasLink, viaAlias},
		{"relative link", relativeLink, helper},
		{"chained link", chainedLink, helper},
		{"looping link", loopA, loopA},
		{"dangling link shaped like a bundle helper", dangling, dangling},
		{"formula link stays as invoked", formulaLink, formulaLink},
		{"missing", filepath.Join(root, "gone", "agentdeck"), filepath.Join(root, "gone", "agentdeck")},
	} {
		if got := bundledHelperPath(tc.in); got != tc.want {
			t.Errorf("%s: %s -> %s, want %s", tc.name, tc.in, got, tc.want)
		}
	}
	previous := quotaExecutable
	quotaExecutable = func() (string, error) { return caskLink, nil }
	t.Cleanup(func() { quotaExecutable = previous })
	if got := quotaAgentDeckCommand(&commandOptions{}); got != shellQuote(helper) {
		t.Fatalf("registered command = %s, want %s", got, shellQuote(helper))
	}
}
