package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
	"github.com/kitdine/agent-deck/internal/usagehook"
)

func TestAntigravityQuotaSampleCLIAndTokensUseTheSameMeasurement(t *testing.T) {
	home, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
	withTestHome(t, home)
	useUTCDisplayClock(t)
	writeAntigravitySettings(t, home, "{}")
	ctx := t.Context()
	index, err := store.OpenSessions(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if err := session.ReplaceDocuments(ctx, index.DB, string(quota.ClientAntigravity), quotaFixtureSession,
		[]session.Document{{Client: string(quota.ClientAntigravity), SessionID: quotaFixtureSession, Kind: "user_prompt", Text: "synthetic usage"}}); err != nil {
		t.Fatal(err)
	}
	core, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	f := &quotaCLIFixture{t: t, ctx: ctx, core: core, home: home, state: state, client: quota.ClientAntigravity, model: "gemini-2.5-pro"}
	at := time.Now().UTC().Add(-time.Hour)
	const neverSampled = "never-sampled"
	for _, id := range []string{quotaFixtureSession, "other", neverSampled} {
		f.exec(`INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES('antigravity',?,?,?)`, id, at.Format(time.RFC3339Nano), at.Format(time.RFC3339Nano))
	}
	if err := usage.New(core, home).ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}

	request := func(action quota.SampleAction, id string) []string {
		return []string{"quota", "sample", string(action), "--client", string(quota.ClientAntigravity), "--session", id}
	}
	fail := func(format string, action quota.SampleAction, id string, exit int, code, message string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		argv := append([]string{"--state-dir", state, "--format", format}, request(action, id)...)
		if got := execute(argv, strings.NewReader(""), &stdout, &stderr); got != exit || stdout.Len() != 0 {
			t.Fatalf("%s %s %s exit=%d stdout=%q stderr=%q", action, id, format, got, &stdout, &stderr)
		}
		if !utf8.Valid(stderr.Bytes()) || bytes.Count(stderr.Bytes(), []byte("\n")) != 1 || !bytes.HasSuffix(stderr.Bytes(), []byte("\n")) {
			t.Fatalf("%s %s %s stderr must be a single UTF-8 line: %q", action, id, format, &stderr)
		}
		if format == "text" {
			if stderr.String() != message+"\n" {
				t.Fatalf("stderr = %q, want %q", &stderr, message)
			}
			return
		}
		var envelope struct {
			Command string          `json:"command"`
			Data    json.RawMessage `json:"data"`
			Error   struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		err := json.Unmarshal(stderr.Bytes(), &envelope)
		if err != nil || envelope.Command != "quota.sample."+string(action) || string(envelope.Data) != "null" ||
			envelope.Error.Code != code || envelope.Error.Message != message {
			t.Fatalf("error envelope: %s, %v", &stderr, err)
		}
	}
	fail("json", quota.SampleStart, "missing", 1, "session_not_found", `no session "missing" is known`)
	fail("json", quota.SampleStart, quotaFixtureSession, 1, "probe_disabled", "Quota reading is off")
	fail("json", quota.SampleStart, "", 2, "invalid_argument", "--session is required")
	f.cli("json", "desktop", "quota-settings", "--reading", "on", "--clients", "claude")
	fail("text", quota.SampleStart, quotaFixtureSession, 1, "probe_disabled", "Antigravity is not selected for quota reading")
	f.cli("json", "desktop", "quota-settings", "--reading", "on", "--clients", "antigravity")
	f.cli("json", "desktop", "quota-statusline", "enable", "--client", "antigravity")
	executable, err := quotaExecutable()
	if err != nil {
		t.Fatal(err)
	}
	manager := usagehook.New(usagehook.Environment{Home: home, StateDir: state, Executable: executable})
	probe := withSyntheticAntigravityCLIProbe(t)
	hash := sha256.Sum256([]byte("synthetic-bucket"))
	probe.reading.Windows[0].WindowKey = fmt.Sprintf("agy:%x", hash)
	probe.reading.Windows[0].WindowMinutes = 300
	probe.reading.Windows[0].ResetsAt = at.Add(3 * time.Hour).Truncate(time.Second)

	capture := func(email string) {
		t.Helper()
		raw := fmt.Sprintf(`{"conversation_id":%q,"email":%q,"quota":{"synthetic-bucket":{"remaining_fraction":0.6,"remaining_amount":19427}}}`, quotaFixtureSession, email)
		entry := quota.BeginAntigravityStatusLineCapture(home)
		// Exercise the production publisher under the fixture's deadline.
		captureCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if outcome, err := quota.CaptureAntigravityStatusLine(captureCtx, state, entry, []byte(raw),
			manager.AntigravityCaptureManaged, usage.QuotaSampleUsagePending); err != nil || outcome != quota.WriteCommitted {
			t.Fatalf("capture publication = %v, %v", outcome, err)
		}
	}
	capture(probe.reading.Email)
	capture(probe.reading.Email)
	fail("text", quota.SampleFinish, neverSampled, 1, "measurement_missing", "Start a measurement first")
	probe.reading.Email = "second-synthetic-account@example.invalid"
	capture(probe.reading.Email)
	var generation, sampleCount int
	var invalidation string
	if err := core.DB.QueryRowContext(ctx, `SELECT context_generation,invalidated_reason,(SELECT COUNT(*) FROM quota_antigravity_samples)
		FROM quota_envelopes_v2 WHERE client='antigravity'`).Scan(&generation, &invalidation, &sampleCount); err != nil ||
		generation != 1 || invalidation != "context_changed" || sampleCount != 0 {
		t.Fatalf("ordinary switch = generation %d, reason %q, samples %d: %v", generation, invalidation, sampleCount, err)
	}
	fail("json", quota.SampleFinish, neverSampled, 1, "measurement_missing", "Start a measurement first")
	fail("json", quota.SampleFinish, quotaFixtureSession, 1, "measurement_missing", "Start a measurement first")
	if text := string(f.cli("text", request(quota.SampleStart, quotaFixtureSession)...)); text != "Waiting for a start reading\n" {
		t.Fatalf("start text = %q", text)
	}
	if r := f.sample(quota.SampleStart); r.Status != quota.MeasurementPendingStart || r.StartedAt != nil || r.Valuation != nil {
		t.Fatalf("start replay = %+v", r)
	}
	if r := f.show().Data.Usage.QuotaValuation; r.Status != quota.MeasurementPendingStart || r.Coverage != quota.CoverageUnknown || len(r.Windows) != 0 {
		t.Fatalf("Tokens awaiting start = %+v", r)
	}
	fail("json", quota.SampleStart, "other", 1, "measurement_conflict", "Another measurement is active")
	fail("json", quota.SampleFinish, quotaFixtureSession, 1, "unsettled", "Usage is still settling")

	capture(probe.reading.Email)
	capture(probe.reading.Email)
	active := f.sample(quota.SampleStart)
	if active.Status != quota.MeasurementActive || active.StartedAt == nil {
		t.Fatalf("live capture did not record start: %+v", active)
	}
	f.event("outside", quotaFixtureSession, active.StartedAt.Add(-time.Minute), 100, 10, nil, true)
	f.event("inside", quotaFixtureSession, active.StartedAt.Add(time.Nanosecond), 200, 20, nil, true)
	if text := string(f.cli("text", request(quota.SampleFinish, quotaFixtureSession)...)); text != "Waiting for a finish reading\n" {
		t.Fatalf("finish text = %q", text)
	}
	if r := f.sample(quota.SampleStart); r.Status != quota.MeasurementPendingFinish || !reflect.DeepEqual(r.StartedAt, active.StartedAt) {
		t.Fatalf("start replay while finishing = %+v", r)
	}
	if r := f.show().Data.Usage.QuotaValuation; r.Status != quota.MeasurementPendingFinish || r.Coverage != quota.CoverageUnknown ||
		len(r.Windows) != 1 || r.Windows[0].Reason != quota.ValuationMeasurementInProgress || r.Windows[0].After != nil {
		t.Fatalf("Tokens awaiting finish = %+v", r)
	}
	f.checkViewer("Quota valuation · Waiting for a finish reading", "Antigravity status line")
	f.exec(`INSERT INTO usage_work_signals(client,session_id,turn_index,started_at,state,message_class,source_path)
		VALUES ('antigravity',?,1,?,'pending','default_work','fixture')`,
		quotaFixtureSession, time.Now().UTC().Format(time.RFC3339Nano))
	f.cli("json", "desktop", "quota-refresh", "--manual")
	if r := f.sample(quota.SampleFinish); r.Status != quota.MeasurementPendingFinish || r.FinishedAt != nil {
		t.Fatalf("late pending usage was lost: %+v", r)
	}
	f.exec(`UPDATE usage_work_signals SET state='classified' WHERE client='antigravity' AND session_id=?`, quotaFixtureSession)
	f.cli("json", "desktop", "quota-refresh", "--manual")
	result := f.sample(quota.SampleFinish)
	report := result.Valuation
	if result.Status != quota.MeasurementComplete || result.FinishedAt == nil || report == nil || report.Coverage != quota.CoveragePortion ||
		len(report.Windows) < 2 || report.Windows[0].Reason != quota.ValuationWindowUnverified || report.Windows[0].Estimate != nil ||
		len(report.Windows[0].Assumptions) != 0 || report.Windows[1].Reason != quota.ValuationWindowMissing {
		t.Fatalf("unexpected mixed-source result: %+v, %+v", result, report)
	}
	page := f.show("--page", "2", "--limit", "1")
	if len(page.Data.Invocations) != 1 || page.Data.Invocations[0].Sequence != 2 || !reflect.DeepEqual(page.Data.Usage.QuotaValuation, report) {
		t.Fatalf("paged Tokens and finish disagree: %+v vs %+v", page.Data.Usage.QuotaValuation, report)
	}
	for _, argv := range [][]string{
		request(quota.SampleFinish, quotaFixtureSession),
		{"session", "show", quotaFixtureSession, "--client", "antigravity", "--tokens"},
	} {
		raw := f.cli("text", argv...)
		for _, want := range []string{"Quota valuation", "5-hour window", "Antigravity status line", "Antigravity /quota", "Window or account could not be verified"} {
			if !bytes.Contains(raw, []byte(want)) {
				t.Fatalf("%v did not render %q: %s", argv, want, raw)
			}
		}
		quotaFixturePrivacy(t, raw)
	}
	f.checkViewer("Quota valuation", "5-hour window", "Window or account could not be verified")
	if count := len(probe.calls); count != 4 {
		t.Fatalf("only the two explicit refreshes may query: %v", probe.calls)
	}

	f.cli("json", request(quota.SampleStart, "other")...)
	if got := f.sample(quota.SampleFinish); !reflect.DeepEqual(got, result) {
		t.Fatalf("another session's active slot blocked latest replay: %+v", got)
	}
	if text := string(f.cli("text", request(quota.SampleCancel, quotaFixtureSession)...)); text != "No active measurement for this session\n" {
		t.Fatalf("unmatched cancel = %q", text)
	}
	if text := string(f.cli("text", request(quota.SampleCancel, "other")...)); text != "Measurement cleared\n" {
		t.Fatalf("matched cancel = %q", text)
	}
	f.cli("json", request(quota.SampleStart, "other")...)
	const thirdAccount = "third-synthetic-account@example.invalid"
	capture(thirdAccount)
	for _, id := range []string{quotaFixtureSession, "other"} {
		fail("json", quota.SampleFinish, id, 1, "measurement_missing", "The sampled account changed")
		fail("text", quota.SampleFinish, id, 1, "measurement_missing", "The sampled account changed")
	}
	fail("json", quota.SampleFinish, neverSampled, 1, "measurement_missing", "Start a measurement first")
	fail("text", quota.SampleFinish, neverSampled, 1, "measurement_missing", "Start a measurement first")

	// An ordinary reading for the new account clears the projection's
	// invalidation reason while the affected sessions remain attributable.
	capture(thirdAccount)
	if err := core.DB.QueryRowContext(ctx, `SELECT invalidated_reason FROM quota_envelopes_v2 WHERE client='antigravity'`).
		Scan(&invalidation); err != nil || invalidation != "" {
		t.Fatalf("ordinary reading invalidation = %q: %v", invalidation, err)
	}
	fail("json", quota.SampleFinish, "other", 1, "measurement_missing", "The sampled account changed")
	f.cli("json", request(quota.SampleStart, quotaFixtureSession)...)
	fail("json", quota.SampleFinish, "other", 1, "measurement_conflict", "Another measurement is active")
	f.cli("json", request(quota.SampleCancel, quotaFixtureSession)...)
	fail("json", quota.SampleFinish, quotaFixtureSession, 1, "measurement_missing", "Start a measurement first")
	fail("json", quota.SampleFinish, "other", 1, "measurement_missing", "The sampled account changed")
	capture("fourth-synthetic-account@example.invalid")
	fail("json", quota.SampleFinish, "other", 1, "measurement_missing", "Start a measurement first")
	writeAntigravitySettings(t, home, `{"modelProvider":"gemini"}`)
	for _, format := range []string{"text", "json"} {
		fail(format, quota.SampleStart, quotaFixtureSession, 1, "not_official", "A verified personal subscription route is required for quota sampling")
	}
	if len(probe.calls) != 4 {
		t.Fatalf("sampling and refusal queried the native client: %v", probe.calls)
	}
}
