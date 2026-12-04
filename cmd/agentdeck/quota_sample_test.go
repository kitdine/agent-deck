package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/output"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestQuotaSampleCommandHandlers(t *testing.T) {
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		action quota.SampleAction
		status quota.MeasurementStatus
		text   string
	}{
		{quota.SampleStart, quota.MeasurementActive, "Measurement started"},
		{quota.SampleFinish, quota.MeasurementComplete, "Measurement completed"},
		{quota.SampleCancel, quota.MeasurementMissing, "Measurement cleared"},
	} {
		for _, format := range []string{"text", "json"} {
			t.Run(string(tc.action)+"/"+format, func(t *testing.T) {
				var stdout bytes.Buffer
				opts := &commandOptions{format: format, stdout: &stdout}
				result := quota.SampleResult{Action: tc.action, Status: tc.status}
				if tc.action != quota.SampleCancel {
					result.StartedAt = &now
				}
				if tc.action == quota.SampleFinish {
					result.FinishedAt = &now
				}
				command := quotaSampleFixtureCommand(opts, func(_ context.Context, action quota.SampleAction, client quota.Client, id string) (quota.SampleResult, error) {
					if action != tc.action || client != quota.ClientClaude || id != "session-fixture" {
						t.Fatalf("request = %s %s %s", action, client, id)
					}
					return result, nil
				})
				command.SetArgs([]string{"quota", "sample", string(tc.action), "--client", "claude", "--session", "session-fixture"})
				if err := command.Execute(); err != nil {
					t.Fatal(err)
				}
				if format == "text" {
					if !strings.HasPrefix(stdout.String(), tc.text) {
						t.Fatalf("text = %q", stdout.String())
					}
					return
				}
				var envelope struct {
					Command string             `json:"command"`
					Data    quota.SampleResult `json:"data"`
				}
				if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
					t.Fatal(err)
				}
				if envelope.Command != "quota.sample."+string(tc.action) || envelope.Data.Action != tc.action ||
					envelope.Data.Status != tc.status || !sameQuotaSampleTime(envelope.Data.StartedAt, result.StartedAt) ||
					!sameQuotaSampleTime(envelope.Data.FinishedAt, result.FinishedAt) {
					t.Fatalf("envelope = %+v", envelope)
				}
				for _, field := range []string{"account_digest", "generation", "start_json", "session-fixture"} {
					if strings.Contains(stdout.String(), field) {
						t.Fatalf("output included %q", field)
					}
				}
			})
		}
	}
}

func TestQuotaSampleCommandRefusals(t *testing.T) {
	for _, tc := range []struct {
		name    string
		format  string
		args    []string
		failure quota.SampleErrorCode
		exit    int
		code    string
	}{
		{name: "missing client", format: "json", args: []string{"--session", "fixture"}, exit: 2, code: "invalid_argument"},
		{name: "invalid client", format: "text", args: []string{"--client", "other", "--session", "fixture"}, exit: 2, code: "invalid_argument"},
		{name: "missing session", format: "json", args: []string{"--client", "codex"}, exit: 2, code: "invalid_argument"},
		{name: "positional argument", format: "json", args: []string{"fixture"}, exit: 2, code: "invalid_argument"},
		{name: "unsupported format", format: "ndjson", args: []string{"--client", "codex", "--session", "fixture"}, exit: 2, code: "invalid_argument"},
		{name: "unknown session", format: "json", args: []string{"--client", "codex", "--session", "fixture"}, failure: quota.SampleSessionNotFound, exit: 1, code: "session_not_found"},
		{name: "conflict", format: "json", args: []string{"--client", "codex", "--session", "fixture"}, failure: quota.SampleConflict, exit: 1, code: "measurement_conflict"},
		{name: "no first reading", format: "json", args: []string{"--client", "codex", "--session", "fixture"}, failure: quota.SampleMissing, exit: 1, code: "measurement_missing"},
		{name: "unsettled", format: "json", args: []string{"--client", "codex", "--session", "fixture"}, failure: quota.SampleUnsettled, exit: 1, code: "unsettled"},
		{name: "probe disabled", format: "json", args: []string{"--client", "codex", "--session", "fixture"}, failure: quota.SampleProbeDisabled, exit: 1, code: "probe_disabled"},
		{name: "non-official route", format: "json", args: []string{"--client", "codex", "--session", "fixture"}, failure: quota.SampleNotOfficial, exit: 1, code: "not_official"},
		{name: "failed probe", format: "json", args: []string{"--client", "codex", "--session", "fixture"}, failure: quota.SampleProbeFailed, exit: 1, code: "probe_failed"},
		{name: "account changed", format: "json", args: []string{"--client", "codex", "--session", "fixture"}, failure: quota.SampleAccountChanged, exit: 1, code: "measurement_missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout bytes.Buffer
			opts := &commandOptions{format: tc.format, stdout: &stdout}
			command := quotaSampleFixtureCommand(opts, func(context.Context, quota.SampleAction, quota.Client, string) (quota.SampleResult, error) {
				if tc.failure == "" {
					t.Fatal("invalid arguments reached the sampler")
				}
				return quota.SampleResult{}, &quota.SampleError{Code: tc.failure}
			})
			command.SetArgs(append([]string{"quota", "sample", "finish"}, tc.args...))
			selected, err := command.ExecuteC()
			if err == nil || errorExitCode(err) != tc.exit || stdout.Len() != 0 {
				t.Fatalf("error = %v, stdout = %q", err, stdout.String())
			}
			envelope := output.NewError(automationCommandName(selected), errorCode(err), errorMessage(err), time.Time{})
			if envelope.Error == nil || envelope.Error.Code != tc.code {
				t.Fatalf("error envelope = %+v", envelope)
			}
			if tc.failure != "" {
				var sampleErr *quota.SampleError
				if !errors.As(err, &sampleErr) || sampleErr.Code != tc.failure {
					t.Fatalf("sample error = %v, expected %q", err, tc.failure)
				}
				if tc.failure == quota.SampleAccountChanged && envelope.Error.Message != "The sampled account changed" {
					t.Fatalf("account change message = %q", envelope.Error.Message)
				}
			}
		})
	}
}

func quotaSampleFixtureCommand(opts *commandOptions, run func(context.Context, quota.SampleAction, quota.Client, string) (quota.SampleResult, error)) *cobra.Command {
	root := &cobra.Command{Use: "agentdeck", SilenceErrors: true, SilenceUsage: true}
	group := &cobra.Command{Use: "quota"}
	group.AddCommand(newQuotaSampleCommand(opts, run))
	root.AddCommand(group)
	return root
}

func sameQuotaSampleTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func TestLocalQuotaSampleCommandUsesTransactionFacts(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, "quota-state")
	core, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	execSQL := func(statement string, args ...any) {
		t.Helper()
		if _, err := core.DB.ExecContext(ctx, statement, args...); err != nil {
			t.Fatal(err)
		}
	}

	var migrated bool
	if err := core.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema
		WHERE type='table' AND name='quota_session_samples')`).Scan(&migrated); err != nil {
		t.Fatal(err)
	}
	if !migrated {
		t.Fatal("numbered migration did not create quota_session_samples")
	}

	baseline := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	now := baseline.Add(time.Minute)
	latestCall := baseline.Add(-time.Minute).Format(time.RFC3339Nano)
	execSQL(`INSERT INTO usage_sessions(client, session_id, first_at, last_at) VALUES ('claude','target',?,?)`, latestCall, latestCall)
	execSQL(`INSERT INTO usage_events(event_key, client, session_id, event_id, event_at, model, source_path, source_offset)
		VALUES ('first','claude','target','first',?,'fixture','fixture',0)`, latestCall)

	selection := func(name string, at time.Time) {
		t.Helper()
		if err := core.RecordSelection(ctx, store.Selection{Client: "claude", ProviderName: name,
			MultiplierSnapshot: "1", SelectedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	observe := func(id, route string, at time.Time) {
		t.Helper()
		execSQL(`INSERT INTO usage_session_observations(client,session_id,observed_at,hook_event,observed_provider,route_effect,delivery_id)
			VALUES ('claude','target',?,'ConfigChange',?,'no_change',?)`, at.Format(time.RFC3339Nano), route, id)
	}
	probeCalls := 0
	var duringProbe func()
	oldService := quotaRefreshService
	quotaRefreshService = func(stateRoot, home string) desktop.Service {
		return desktop.Service{StateRoot: stateRoot, Home: home, Now: func() time.Time { return now },
			QuotaProbeClaudeProse: func(_ context.Context, at time.Time, _ time.Duration) (quota.ClaudeProseResult, error) {
				probeCalls++
				if duringProbe != nil {
					duringProbe()
				}
				now = now.Add(time.Second)
				return quota.ClaudeProseResult{Windows: []quota.Observation{{
					Client: quota.ClientClaude, Source: quota.SourceClaudeProse, WindowKey: quota.ClaudeWindowFiveHour,
					UsedPercent: 41, ResetsAt: at.Add(time.Hour), WindowMinutes: 300,
				}}}, nil
			},
		}
	}
	t.Cleanup(func() { quotaRefreshService = oldService })

	call := func(action string, wantCode string, wantStatus quota.MeasurementStatus, wantProbes int) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		exit := execute([]string{"--state-dir", root, "--format", "json", "quota", "sample", action, "--client", "claude", "--session", "target"},
			bytes.NewReader(nil), &stdout, &stderr)
		wantExit := 0
		if wantCode != "" {
			wantExit = 1
		}
		if exit != wantExit {
			t.Fatalf("%s: exit=%d, want %d, output=%s %s", action, exit, wantExit, &stdout, &stderr)
		}
		if probeCalls != wantProbes {
			t.Fatalf("%s: %d probes, want %d", action, probeCalls, wantProbes)
		}
		if wantCode != "" {
			var envelope struct {
				Error *struct{ Code string } `json:"error"`
			}
			if err := json.Unmarshal(stderr.Bytes(), &envelope); err != nil ||
				envelope.Error == nil || envelope.Error.Code != wantCode || stdout.Len() != 0 {
				t.Fatalf("%s: want %s, output=%s %s, decode=%v", action, wantCode, &stdout, &stderr, err)
			}
			return
		}
		var envelope struct {
			Command string
			Data    quota.SampleResult
		}
		if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil ||
			envelope.Command != "quota.sample."+action || envelope.Data.Status != wantStatus || stderr.Len() != 0 {
			t.Fatalf("%s: output=%s %s, decode=%v", action, &stdout, &stderr, err)
		}
	}

	call("start", "probe_disabled", "", 0)
	settings := quota.DefaultSettings()
	settings.ProbeEnabled = true
	if err := quota.SaveSettings(ctx, core, settings); err != nil {
		t.Fatal(err)
	}
	call("start", "not_official", "", 0)
	selection("official", baseline.Add(time.Nanosecond))
	observe("stale", "third-party", baseline)
	call("start", "", quota.MeasurementActive, 1)
	call("start", "", quota.MeasurementActive, 1)

	signal := func(index int, id string, at time.Time) {
		t.Helper()
		execSQL(`INSERT INTO usage_work_signals(client,session_id,turn_index,started_at,state,message_class,source_path)
			VALUES ('claude',?,?,?,'pending','default_work','fixture')`, id, index, at.Format(time.RFC3339Nano))
	}
	signal(1, "target", baseline.Add(-2*time.Minute))
	signal(2, "other", baseline)
	signal(3, "target", baseline)
	call("finish", "unsettled", "", 1)
	execSQL(`UPDATE usage_work_signals SET state='classified' WHERE client='claude' AND session_id='target' AND turn_index=3`)

	duringProbe = func() {
		// Last-at is unchanged. The older call arrived while the probe ran.
		execSQL(`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,source_path,source_offset)
			VALUES ('late','claude','target','late',?,'fixture','fixture',1)`, baseline.Add(-2*time.Minute).Format(time.RFC3339Nano))
	}
	call("finish", "unsettled", "", 2)
	duringProbe = nil
	call("finish", "", quota.MeasurementComplete, 3)
	call("finish", "", quota.MeasurementComplete, 3)

	duringProbe = func() {
		observe("during-probe-away", "third-party", now.Add(time.Nanosecond))
		observe("during-probe-back", "official", now.Add(2*time.Nanosecond))
	}
	call("start", "not_official", "", 4)
	duringProbe = nil
	call("finish", "measurement_missing", "", 4)

	call("start", "", quota.MeasurementActive, 5)
	selection("third-party", now.Add(time.Nanosecond))
	selection("official", now.Add(2*time.Nanosecond))
	call("finish", "measurement_missing", "", 5)
	call("cancel", "", quota.MeasurementMissing, 5)
	call("cancel", "", quota.MeasurementMissing, 5)
}

func TestLocalQuotaSampleCommandReadsClaudeCacheFromHome(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if err := os.Unsetenv("CLAUDE_CONFIG_DIR"); err != nil {
		t.Fatal(err)
	}
	f := newQuotaCLIFixture(t, quota.ClientClaude)
	home, err := userHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	base := quotaRefreshService
	fetched := 0
	quotaRefreshService = func(root, home string) desktop.Service {
		service := base(root, home)
		probe := service.QuotaProbeClaudeProse
		service.QuotaProbeClaudeProse = func(ctx context.Context, at time.Time, timeout time.Duration) (quota.ClaudeProseResult, error) {
			result, err := probe(ctx, at, timeout)
			fetched++
			data := fmt.Sprintf(`{"oauthAccount":{"accountUuid":"private-fixture-account","emailAddress":"private-fixture@example.test","organizationUuid":"private-fixture-org"},
				"cachedUsageUtilization":{"accountUuid":"private-fixture-account","fetchedAtMs":%d,"utilization":{
				"five_hour":{"utilization":%d,"resets_at":%q},
				"limits":[{"kind":"weekly_scoped","percent":%d,"resets_at":%q,"scope":{"model":{"display_name":"Fable"}}}]}}}`,
				f.now.UnixMilli(), 36+4*fetched, f.baseline.Add(3*time.Hour).Format(time.RFC3339Nano),
				10+3*fetched, f.baseline.Add(24*time.Hour).Format(time.RFC3339Nano))
			if writeErr := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(data), 0600); writeErr != nil {
				t.Error(writeErr)
			}
			return result, err
		}
		return service
	}

	f.now = f.baseline.Add(time.Minute)
	f.sample(quota.SampleStart)
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); err != nil {
		t.Fatal(err)
	}
	f.event("inside", quotaFixtureSession, f.now.Add(time.Minute), 1_000_000, 0, f.eligible(), true)
	f.now = f.now.Add(10 * time.Minute)
	result := f.sample(quota.SampleFinish)
	if result.Valuation == nil || len(result.Valuation.Windows) != 2 {
		t.Fatalf("valuation = %+v", result.Valuation)
	}
	shared, model := result.Valuation.Windows[0], result.Valuation.Windows[1]
	if shared.Pool != "claude" || shared.ObservedDeltaPP == nil || *shared.ObservedDeltaPP != 4 || shared.Estimate == nil ||
		len(shared.Assumptions) == 0 || shared.Assumptions[0] != quota.AssumeAccountUnverified ||
		shared.Before.Source != quota.SourceClaudeLocalCache || shared.After.Source != quota.SourceClaudeLocalCache {
		t.Fatalf("shared window = %+v", shared)
	}
	if model.Pool != "claude:fable" || model.Reason != quota.ValuationPoolUnresolved || model.Estimate != nil ||
		model.ObservedDeltaPP == nil || *model.ObservedDeltaPP != 3 {
		t.Fatalf("model window = %+v", model)
	}
	var stored string
	if err := f.core.DB.QueryRowContext(f.ctx, `SELECT start_json||finish_json FROM quota_session_samples WHERE slot='latest'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, "private-fixture") || strings.Contains(stored, `"account_digest"`) || strings.Contains(stored, `"account_key_id"`) {
		t.Fatalf("stored endpoints = %s", stored)
	}
	windows, err := quota.NewWritableStore(f.core).Windows(f.ctx, quota.ClientClaude)
	if err != nil || len(windows) != 0 {
		t.Fatalf("ordinary windows before an identity refresh = %+v, %v", windows, err)
	}
}

func TestQuotaValuationTextNamesReadingSources(t *testing.T) {
	for source, want := range map[quota.Source]string{
		quota.SourceClaudeLocalCache: "Claude local cache",
		quota.SourceClaudeProse:      "Claude /usage",
		quota.SourceCodex:            "Codex rate limits",
		"unknown":                    "Source unavailable",
	} {
		lines := strings.Join(quotaValuationLines(&quota.ValuationResult{Status: quota.MeasurementActive, Windows: []quota.WindowValuation{{
			Label: "5-hour", Before: &quota.ValuationReading{UsedPercent: 40, Source: source},
		}}}, 200, quota.ClientClaude), "\n")
		if !strings.Contains(lines, " · "+want) {
			t.Fatalf("%s reading text = %s", source, lines)
		}
	}
}

func TestLocalQuotaSampleCommandWithoutHome(t *testing.T) {
	for _, client := range []quota.Client{quota.ClientCodex, quota.ClientClaude} {
		t.Run(string(client), func(t *testing.T) {
			f := newQuotaCLIFixture(t, client)
			t.Setenv("HOME", "")
			if err := os.Unsetenv("HOME"); err != nil {
				t.Fatal(err)
			}
			lookups := 0
			userHomeDir = func() (string, error) { // The fixture restores it.
				lookups++
				return os.UserHomeDir()
			}
			base := quotaRefreshService
			quotaRefreshService = func(root, home string) desktop.Service {
				if home != "" {
					t.Errorf("unset HOME resolved to %q", home)
				}
				return base(root, home)
			}
			wantLookups := 0
			step := func(action quota.SampleAction, status quota.MeasurementStatus) {
				t.Helper()
				if got := f.sample(action).Status; got != status {
					t.Fatalf("%s status = %s, want %s", action, got, status)
				}
				if client == quota.ClientClaude && action != quota.SampleCancel {
					wantLookups++
				}
				if lookups != wantLookups {
					t.Fatalf("%s resolved the home %d times, want %d", action, lookups, wantLookups)
				}
			}
			step(quota.SampleCancel, quota.MeasurementMissing)
			step(quota.SampleStart, quota.MeasurementActive)
			step(quota.SampleCancel, quota.MeasurementMissing)
			f.now = f.now.Add(time.Minute)
			step(quota.SampleStart, quota.MeasurementActive)
			f.now = f.now.Add(time.Minute)
			step(quota.SampleFinish, quota.MeasurementComplete)
			var source string
			if err := f.core.DB.QueryRowContext(f.ctx, `SELECT json_extract(finish_json,'$.source') FROM quota_session_samples WHERE slot='latest'`).Scan(&source); err != nil {
				t.Fatal(err)
			}
			want := quota.SourceCodex
			if client == quota.ClientClaude {
				want = quota.SourceClaudeProse
			}
			if source != string(want) {
				t.Fatalf("source = %s, want %s", source, want)
			}
		})
	}
}

func TestQuotaReadingWithoutTimeIsNotDatedByItsProbe(t *testing.T) {
	f := newQuotaCLIFixture(t, quota.ClientClaude)
	f.now = f.baseline.Add(time.Minute)
	f.sample(quota.SampleStart)
	f.now = f.now.Add(10 * time.Minute)
	f.sample(quota.SampleFinish)
	// Store the endpoints of a cache sample that lacks its fetch times.
	f.exec(`UPDATE quota_session_samples SET start_json=json_set(start_json,'$.source','claude_local_cache'),
		finish_json=json_set(finish_json,'$.source','claude_local_cache')`)
	args := []string{"quota", "sample", "finish", "--client", "claude", "--session", quotaFixtureSession}
	raw := f.cli("json", args...)
	var envelope struct {
		Data struct {
			FinishedAt string `json:"finished_at"`
			Valuation  struct {
				Windows []struct {
					Before, After map[string]any
					Reason        string
				} `json:"windows"`
			} `json:"quota_valuation"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || len(envelope.Data.Valuation.Windows) == 0 || envelope.Data.FinishedAt == "" {
		t.Fatalf("finish = %s, %v", raw, err)
	}
	for _, window := range envelope.Data.Valuation.Windows {
		for _, reading := range []map[string]any{window.Before, window.After} {
			if _, dated := reading["observed_at"]; dated || len(reading) != 2 || window.Reason != "window_unverified" {
				t.Fatalf("reading = %v, reason %q", reading, window.Reason)
			}
		}
	}
	for _, text := range []string{
		string(f.cli("text", args...)),
		string(f.cli("text", "session", "show", "--client", "claude", "--tokens", quotaFixtureSession)),
	} {
		if strings.Count(text, "Time unavailable") != 4 || strings.Contains(text, "0001") {
			t.Fatalf("text = %s", text)
		}
	}
	shown := f.cli("json", "session", "show", "--client", "claude", "--tokens", quotaFixtureSession)
	if bytes.Contains(shown, []byte("0001-01-01")) || bytes.Contains(shown, []byte(`"observed_at"`)) || !bytes.Contains(shown, []byte(`"claude_local_cache"`)) {
		t.Fatalf("session show = %s", shown)
	}
}
