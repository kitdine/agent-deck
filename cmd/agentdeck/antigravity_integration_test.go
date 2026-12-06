package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kitdine/agent-deck/internal/backup"
	"github.com/kitdine/agent-deck/internal/desktop"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/scanruntime"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

const (
	mixedSessionID           = "mixed-integration"
	mixedAccount             = "native-quota-identity@example.invalid"
	mixedNativeCommand       = "FauxPrivateNativeCommand"
	mixedPrivateToolPath     = "/synthetic/FauxPrivateToolPath"
	mixedPrivateThought      = "FauxPrivateIntegrationThought"
	mixedPrivateBalance      = "FauxPrivateIntegrationBalance"
	mixedVisibleTerminalText = "漢字 cafe\u0301 👩‍💻"
)

// Use the real summary and transcript fixture writer for all three roots.
// The IDE only has the supported full transcript, and the shared ID in the
// CLI root must remain distinct from both legacy clients' records.
func seedMixedAntigravitySessions(t *testing.T, home string) {
	t.Helper()
	for i, root := range fixture.Roots(t, home) {
		id := []string{mixedSessionID, "mixed-app", "mixed-ide"}[i]
		summary := fixture.Summary(t, root, i == 1)
		fixture.Row(t, summary, id, filepath.Base(root), "")
		log := platform.AntigravityPrimaryLog
		if i == 2 {
			log = platform.AntigravityFullLog
		}
		fixture.Log(t, root, id, log, fixture.Planner(1, 10*(i+1), fmt.Sprintf(
			`,"text":%q,"thinking":%q,"tool_calls":[{"id":"read","name":"read_file","args":{"path":%q}}]`,
			id+" "+mixedVisibleTerminalText, mixedPrivateThought, mixedPrivateToolPath)))
	}
	writeCohortFile(t, filepath.Join(home, ".codex", "sessions", "mixed.jsonl"), strings.Join([]string{
		fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":%q}}`, fixture.At, mixedSessionID),
		`{"type":"turn_context","payload":{"turn_id":"mixed-turn","model":"gpt-5.4"}}`,
		fmt.Sprintf(`{"type":"event_msg","timestamp":%q,"payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":21,"cached_input_tokens":4,"output_tokens":1}}}}`, fixture.At),
		fmt.Sprintf(`{"type":"visible_user_prompt","session_id":%q,"payload":{"text":"FauxVisibleCodex"}}`, mixedSessionID),
	}, "\n")+"\n")
	writeCohortFile(t, filepath.Join(home, ".claude", "projects", "project", "mixed.jsonl"), strings.Join([]string{
		fmt.Sprintf(`{"type":"user","timestamp":%q,"sessionId":%q,"message":{"role":"user","content":"FauxVisibleClaude"}}`, fixture.At, mixedSessionID),
		fmt.Sprintf(`{"type":"assistant","timestamp":%q,"sessionId":%q,"message":{"id":"mixed-message","model":"claude-sonnet-4-6","usage":{"input_tokens":30,"output_tokens":2,"cache_read_input_tokens":3,"cache_creation_input_tokens":5}}}`, fixture.At, mixedSessionID),
	}, "\n")+"\n")
}

func scanMixedAntigravitySessions(t *testing.T, state string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if exit := execute([]string{"--state-dir", state, "scan"}, nil, &stdout, &stderr); exit != 0 {
		t.Fatalf("scan: exit %d stdout=%q stderr=%q", exit, &stdout, &stderr)
	}
	// The last publication can reach the command before the worker has
	// released its checkpoint. Wait before reading the joint serving view.
	release, err := scanruntime.AcquireMaintenance(t.Context(), state, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
}

func TestAntigravityIntegrationScansAndRestoresMixedClients(t *testing.T) {
	root := t.TempDir()
	home, state := t.TempDir(), filepath.Join(root, "state")
	withTestHome(t, home)
	t.Setenv("HOME", home)
	probe := withSyntheticAntigravityCLIProbe(t)
	t.Chdir(t.TempDir())
	useUTCDisplayClock(t)
	previousDesktopNow := desktopNow
	desktopNow = func() time.Time { return time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { desktopNow = previousDesktopNow })
	t.Cleanup(stubAntigravityExecutable(t))
	seedMixedAntigravitySessions(t, home)
	scanMixedAntigravitySessions(t, state)

	private := []string{mixedAccount, mixedNativeCommand, mixedPrivateToolPath, mixedPrivateThought, mixedPrivateBalance, "FauxPreviewPrivate"}
	noPrivateValues := func(label string, contents []byte) {
		t.Helper()
		for _, value := range private {
			if bytes.Contains(contents, []byte(value)) {
				t.Errorf("%s exposed synthetic sentinel %q", label, value)
			}
		}
	}
	invoke := func(dir, stdin string, target any, args ...string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		argv := append([]string{"--state-dir", dir, "--format", "json"}, args...)
		exit := execute(argv, strings.NewReader(stdin), &stdout, &stderr)
		if exit != 0 || stderr.Len() != 0 || !utf8.Valid(stdout.Bytes()) || bytes.Count(stdout.Bytes(), []byte("\n")) != 1 ||
			!bytes.HasSuffix(stdout.Bytes(), []byte("\n")) {
			t.Fatalf("%v: exit %d stdout=%q stderr=%q", args, exit, &stdout, &stderr)
		}
		noPrivateValues(strings.Join(args, " "), stdout.Bytes())
		var envelope struct {
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		if target != nil {
			if err := json.Unmarshal(envelope.Data, target); err != nil {
				t.Fatalf("%v: decode data: %v", args, err)
			}
		}
	}

	searchNative := func(dir, id string) {
		t.Helper()
		var hits []session.Document
		invoke(dir, "", &hits, "session", "search", `"`+id+`"`, "--client", "antigravity", "--session-scope", "all")
		if len(hits) != 1 || hits[0].SessionID != id || hits[0].Text != id+" "+mixedVisibleTerminalText {
			t.Fatalf("index result for %s = %+v", id, hits)
		}
	}
	for _, id := range []string{mixedSessionID, "mixed-app", "mixed-ide"} {
		searchNative(state, id)
	}
	for _, term := range []string{mixedPrivateThought, "FauxPrivateToolPath", "FauxPreviewPrivate"} {
		var hits []session.Document
		invoke(state, "", &hits, "session", "search", term, "--client", "antigravity", "--session-scope", "all")
		if len(hits) != 0 {
			t.Fatalf("private term %q became searchable", term)
		}
	}

	// Pin independently calculable scope totals and verify the actual Desktop
	// publication against the CLI's view of the same committed scan.
	var snapshot desktop.Snapshot
	invoke(state, "", &snapshot, "desktop", "snapshot", "--wire-version", "1", "--recent-limit", "5")
	desktopNow = previousDesktopNow
	if !snapshot.Usage.Available || !snapshot.Sessions.Available || snapshot.Sessions.Total != 5 ||
		!snapshot.Usage.Presentation.Available || len(snapshot.Usage.Presentation.Scopes) != 4 {
		t.Fatalf("mixed publication unavailable or incomplete: usage=%t sessions=%t/%d scopes=%d", snapshot.Usage.Available,
			snapshot.Sessions.Available, snapshot.Sessions.Total, len(snapshot.Usage.Presentation.Scopes))
	}
	for _, want := range []struct {
		client                string
		tokens, events, cache int64
	}{
		{"codex", 22, 1, 4}, {"claude", 40, 1, 3}, {"antigravity", 90, 3, 21}, {"all", 152, 5, 28},
	} {
		args := []string{"usage", "stats", "--period", "all", "--no-scan"}
		if want.client != "all" {
			args = append(args, "--client", want.client)
		}
		var stats usage.StatsReport
		invoke(state, "", &stats, args...)
		if stats.Totals.Tokens != want.tokens || stats.Totals.Events != want.events || stats.Totals.CachedReadTokens != want.cache {
			t.Fatalf("%s CLI totals = %+v, want %+v", want.client, stats.Totals, want)
		}
		i := slices.IndexFunc(snapshot.Usage.Presentation.Scopes, func(scope usage.PresentationScope) bool { return scope.Client == want.client })
		if i < 0 {
			t.Fatalf("missing published scope %s", want.client)
		}
		periods := snapshot.Usage.Presentation.Scopes[i].Periods
		i = slices.IndexFunc(periods.Items, func(period usage.PresentationPeriod) bool { return period.Period == "today" })
		if !periods.Available || i < 0 || periods.Items[i].Totals.Tokens != want.tokens ||
			periods.Items[i].Totals.Events != want.events || periods.Items[i].Totals.CachedReadTokens != want.cache {
			t.Fatalf("%s Desktop periods do not match the committed fixture: %+v", want.client, periods)
		}
	}

	for _, client := range []string{"codex", "claude", "antigravity"} {
		invoke(state, "", nil, "session", "classify", mixedSessionID, "--client", client, "--set", "auxiliary",
			"--expected-revision", "0", "--request-id", "mixed-"+client)
	}
	invoke(state, "", nil, "session", "classify", mixedSessionID, "--client", "antigravity", "--set", "work",
		"--expected-revision", "1", "--request-id", "mixed-antigravity-replacement")

	// Seed local-only state through the same CLI that a Desktop helper uses.
	writeAntigravitySettings(t, home, `{"statusLine":{"type":"command","command":": `+mixedNativeCommand+`"}}`)
	invoke(state, "", nil, "desktop", "quota-settings", "--reading", "on", "--clients", "codex,claude,antigravity")
	invoke(state, "", nil, "desktop", "quota-statusline", "enable", "--client", "antigravity")
	var sample quota.SampleResult
	invoke(state, "", &sample, "quota", "sample", "start", "--client", "antigravity", "--session", mixedSessionID)
	if sample.Status != quota.MeasurementPendingStart {
		t.Fatalf("portable test needs an active local sample slot: %+v", sample)
	}
	runAntigravityCaptureWithVirtualClock(t, state, fmt.Sprintf(`{"email":%q,"billing_balance":%q,
		"quota":{"mixed-bucket":{"remaining_amount":982746193}}}`, mixedAccount, mixedPrivateBalance), nil)
	var quotaView desktop.SubscriptionSnapshot
	invoke(state, "", &quotaView, "quota")
	i := slices.IndexFunc(quotaView.Clients, func(record desktop.SubscriptionClient) bool { return record.Client == "antigravity" })
	if i < 0 || len(quotaView.Clients[i].Windows) != 1 || quotaView.Clients[i].Windows[0].RemainingAmount == nil ||
		*quotaView.Clients[i].Windows[0].RemainingAmount != 982746193 || quotaView.Clients[i].Windows[0].UsedPercent != nil {
		t.Fatalf("native quota fixture did not publish the JSON-only amount: %+v", quotaView.Clients)
	}
	native := quotaView.Clients[i]
	window := native.Windows[0]
	if native.Identity == nil || !native.AttributionConfirmed || native.ObservedAt == nil || window.ResetsAtReason == nil ||
		*window.ResetsAtReason != "not_reported" || window.Source == nil || *window.Source != "antigravity_statusline" {
		t.Fatalf("native observation must carry comparable account evidence and an unknown reset: %+v", native)
	}
	at, err := time.Parse(time.RFC3339Nano, *native.ObservedAt)
	if err != nil {
		t.Fatal(err)
	}
	// The reviewed quota-unknown-percent transcript uses the fixed-width
	// em dash and the reset reason even when JSON has a raw amount.
	stamp := at.UTC().Format("2006-01-02 15:04:05 UTC")
	wantText := fmt.Sprintf("Antigravity, plan not reported, via Antigravity status line, observed %s\n"+
		"  %-32s     —  reset time not reported  (observed %s)  (via Antigravity status line)\n", stamp, "Quota window", stamp)
	var stdout, stderr bytes.Buffer
	exit := execute([]string{"--state-dir", state, "quota"}, nil, &stdout, &stderr)
	_, nativeText, present := strings.Cut(stdout.String(), "\n\nAntigravity,")
	if exit != 0 || stderr.Len() != 0 || !present || "Antigravity,"+nativeText != wantText {
		t.Fatalf("quota exit=%d stdout=%q stderr=%q; want native excerpt %q", exit, &stdout, &stderr, wantText)
	}
	// A valid prior email and a comparable StatusLine window cannot confirm
	// attribution for an additional manual window that has no account proof.
	probe.reading.Email = ""
	probe.reading.CreditsApplicable = nil
	probe.reading.Windows = probe.reading.Windows[:1]
	invoke(state, "", nil, "desktop", "quota-refresh", "--manual")
	var mixedQuota desktop.SubscriptionSnapshot
	invoke(state, "", &mixedQuota, "quota")
	i = slices.IndexFunc(mixedQuota.Clients, func(record desktop.SubscriptionClient) bool { return record.Client == "antigravity" })
	if i < 0 {
		t.Fatal("missing Antigravity card after synthetic manual refresh")
	}
	mixed := mixedQuota.Clients[i]
	if !slices.Equal(probe.calls, []string{"/quota"}) || len(mixed.Windows) != 2 || mixed.AttributionConfirmed ||
		mixed.TightestWindowKey == nil || *mixed.TightestWindowKey != probe.reading.Windows[0].WindowKey ||
		mixed.Identity == nil || mixed.Identity.QuotaAssociation == nil || *mixed.Identity.QuotaAssociation != "unconfirmed" ||
		!slices.ContainsFunc(mixed.Windows, func(retained desktop.SubscriptionWindow) bool {
			return retained.Key == window.Key && reflect.DeepEqual(retained.ObservedAt, window.ObservedAt)
		}) {
		t.Fatalf("manual window lost the stored reading or used cached account evidence: calls=%v card=%+v", probe.calls, mixed)
	}

	archive := filepath.Join(root, "portable.adb")
	const passphrase = "synthetic-passphrase\n"
	invoke(state, passphrase, nil, "backup", "create", archive, "--include-sessions")
	var manifest backup.Manifest
	invoke(state, passphrase, &manifest, "backup", "inspect", archive)
	if !slices.Equal(manifest.Included, []string{"agentdeck.sqlite3", "credentials.json", "sessions.sqlite3"}) ||
		manifest.DatabaseSchemas["agentdeck.sqlite3"] != store.CurrentSchemaVersion {
		t.Fatalf("portable manifest = %+v", manifest)
	}

	restoredState := filepath.Join(root, "restored")
	restoredHome := t.TempDir()
	withTestHome(t, restoredHome)
	t.Setenv("HOME", restoredHome)
	invoke(restoredState, passphrase, nil, "backup", "restore", archive)
	searchNative(restoredState, "mixed-ide")
	var restoredUsage usage.StatsReport
	invoke(restoredState, "", &restoredUsage, "usage", "stats", "--client", "antigravity", "--period", "all", "--no-scan")
	if restoredUsage.Totals.Tokens != 90 || restoredUsage.Totals.Events != 3 {
		t.Fatalf("portable native usage = %+v", restoredUsage.Totals)
	}
	core, err := store.OpenReadOnly(t.Context(), restoredState)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		client, value string
		revision      int64
	}{{"codex", "auxiliary", 1}, {"claude", "auxiliary", 1}, {"antigravity", "work", 2}} {
		got, found, err := core.OriginOverrideRecord(t.Context(), want.client, mixedSessionID)
		if err != nil || !found || got.Client != want.client || got.SessionID != mixedSessionID ||
			got.Value == nil || *got.Value != want.value || got.Revision != want.revision {
			t.Errorf("restored %s choice = %+v, found=%t, err=%v, want %+v", want.client, got, found, err, want)
		}
	}
	var localRows int
	if err := core.DB.QueryRow(`SELECT (SELECT count(*) FROM quota_windows_v2) + (SELECT count(*) FROM quota_envelopes_v2) +
		(SELECT count(*) FROM quota_identities) + (SELECT count(*) FROM quota_antigravity_samples) +
		(SELECT count(*) FROM settings WHERE key GLOB 'quota.statusline*')`).Scan(&localRows); err != nil || localRows != 0 {
		t.Errorf("restored local quota or consent rows = %d: %v", localRows, err)
	}
	if err := core.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"agentdeck.sqlite3", "sessions.sqlite3"} {
		contents, err := os.ReadFile(filepath.Join(restoredState, name))
		if err != nil {
			t.Fatal(err)
		}
		noPrivateValues("restored "+name, contents)
	}
	if entries, err := os.ReadDir(restoredHome); err != nil || len(entries) != 0 {
		t.Fatalf("restore wrote native material: %v, %v", entries, err)
	}
	var restoredQuota desktop.SubscriptionSnapshot
	invoke(restoredState, "", &restoredQuota, "quota")
	if !restoredQuota.Reading || restoredQuota.SelectedClients == nil || !reflect.DeepEqual(restoredQuota.SelectedClients, quotaView.SelectedClients) {
		t.Fatalf("portable reading preferences did not survive: %+v", restoredQuota)
	}
}
