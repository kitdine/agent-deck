package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
)

func quotaLocalCLIFixture(t *testing.T, now string) (home, state string) {
	t.Helper()
	home, state = t.TempDir(), filepath.Join(t.TempDir(), "state")
	withTestHome(t, home)
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if err := os.Unsetenv("CLAUDE_CONFIG_DIR"); err != nil {
		t.Fatal(err)
	}
	oldNow, oldZone := quotaCommandNow, time.Local
	t.Cleanup(func() { quotaCommandNow, time.Local = oldNow, oldZone })
	quotaCommandNow, time.Local = func() time.Time { return quotaFixtureTime(t, now) }, time.UTC

	bin := t.TempDir()
	called := filepath.Join(bin, "called")
	t.Setenv("PATH", bin)
	t.Setenv("AGENTDECK_QUOTA_TEST_CALLED", called)
	for _, name := range []string{"claude", "codex"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n: > \"$AGENTDECK_QUOTA_TEST_CALLED\"\nexit 97\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		if _, err := os.Stat(called); !os.IsNotExist(err) {
			t.Errorf("a client executable was called (marker stat: %v)", err)
		}
	})
	return home, state
}

func quotaFixtureTime(t *testing.T, text string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, "2026-08-18T"+text+"Z")
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func writeQuotaLocalCLIConfig(t *testing.T, home, login, cachedLogin string, fiveHour bool) {
	t.Helper()
	const five = `"five_hour":{"utilization":22,"resets_at":"2026-08-18T17:50:00Z"},`
	var session string
	if fiveHour {
		session = five
	}
	payload := fmt.Sprintf(`{
		"oauthAccount":{"accountUuid":%[1]q,"emailAddress":"%[1]s@example.test","organizationUuid":"fixture-%[1]s",
			"organizationName":"Kitdine Labs","organizationType":"claude_max","organizationRateLimitTier":"default_claude_max_5x"},
		"cachedUsageUtilization":{"accountUuid":%[2]q,"fetchedAtMs":%[3]d,"utilization":{
			%[4]s"seven_day":{"utilization":18,"resets_at":"2026-08-24T19:30:00Z"},
			"limits":[{"kind":"weekly_scoped","scope":{"model":{"display_name":"Fable"}},"percent":41,
				"resets_at":"2026-08-24T19:30:00Z"}]
		}}
	}`, login, cachedLogin, quotaFixtureTime(t, "14:28:30").UnixMilli(), session)
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(payload), 0600); err != nil {
		t.Fatal(err)
	}
}

func readQuotaCLI(t *testing.T, state, format string) string {
	t.Helper()
	stdout, stderr, exit := runRouteCommand(t, "--state-dir", state, "--format", format, "quota")
	if exit != 0 || stderr != "" {
		t.Fatalf("quota %s: exit=%d stderr=%q", format, exit, stderr)
	}
	return stdout
}

func readQuotaSpecimen(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "..", path))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestQuotaCommandLocalProjectionSpecimens(t *testing.T) {
	ux := readQuotaSpecimen(t, "docs/topics/claude-local-quota/ux/cli.md")
	textCases := strings.Split(ux, "```text\n")
	for _, tc := range []struct {
		name, now, storedLogin, fileLogin string
		textCase                          int
	}{
		{"confirmed", "14:28:00", "cfixturee", "cfixturee", 1},
		{"unconfirmed", "14:28:00", "cfixturee", "cfixturee", 2},
		{"context-changed", "14:29:00", "newnow", "newnow", 0},
		{"file-identity-changed", "14:30:00", "cfixturee", "newnow", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, state := quotaLocalCLIFixture(t, tc.now)
			seedQuotaState(t, state, enableOnlyClaudeQuota, "claude")
			seedQuotaCLIBaseline(t, home, state, tc.storedLogin)
			core, err := store.Open(t.Context(), state)
			if err != nil {
				t.Fatal(err)
			}
			defer core.Close()
			switch tc.name {
			case "context-changed":
				_, err = core.DB.Exec(`INSERT INTO quota_envelopes_v2(client,capture_gate,context_generation,invalidated_at,invalidated_reason,
					failure,failure_observed_at) VALUES('claude','blocked',1,'2026-08-18T14:29:00Z','context_changed',
					'probe_failed','2026-08-18T14:29:00Z') ON CONFLICT(client) DO UPDATE SET
					capture_gate=excluded.capture_gate,context_generation=excluded.context_generation,
					invalidated_at=excluded.invalidated_at,invalidated_reason=excluded.invalidated_reason,
					failure=excluded.failure,failure_observed_at=excluded.failure_observed_at`)
			default:
				recordQuotaCLIStoredWindow(t, core, "14:27:30")
			}
			if err != nil {
				t.Fatal(err)
			}
			cacheLogin := tc.fileLogin
			if tc.textCase == 0 {
				cacheLogin = "claude"
			}
			writeQuotaLocalCLIConfig(t, home, tc.fileLogin, cacheLogin, tc.name == "confirmed")

			before := quotaCLIDatabaseHashes(t, state)
			gotText := readQuotaCLI(t, state, "text")
			gotJSON := quotaClientFromJSON(t, routeEnvelopeData(t, readQuotaCLI(t, state, "json")), "claude")
			if after := quotaCLIDatabaseHashes(t, state); after != before {
				t.Fatal("quota changed the core DB or WAL bytes")
			}
			prefix := "prototype/specimens/claude-local-quota-cli-"
			var wantText string
			if tc.textCase > 0 {
				wantText, _, _ = strings.Cut(textCases[tc.textCase], "```")
			} else {
				_, claude, _ := strings.Cut(readQuotaSpecimen(t, prefix+"text-"+tc.name+".txt"), "\n\nClaude")
				wantText = "Claude" + claude
			}
			if gotText != wantText {
				t.Fatalf("text:\n%s\nwant:\n%s", gotText, wantText)
			}
			wantJSON := map[string]any{}
			if err := json.Unmarshal([]byte(readQuotaSpecimen(t, prefix+"json-"+tc.name+".txt")), &wantJSON); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(gotJSON, wantJSON) {
				got, _ := json.MarshalIndent(gotJSON, "", "  ")
				t.Fatalf("Claude JSON differs from specimen:\n%s", got)
			}
			switch tc.name {
			case "file-identity-changed":
				writeQuotaLocalCLIConfig(t, home, tc.fileLogin, tc.fileLogin, false)
				assertQuotaCLIOnlyFileWindows(t, readQuotaCLI(t, state, "json"))
			case "unconfirmed":
				writeQuotaLocalCLIConfig(t, home, tc.fileLogin, tc.fileLogin, true)
				recordQuotaCLIStoredWindow(t, core, "14:28:30")
				client := quotaClientFromJSON(t, routeEnvelopeData(t, readQuotaCLI(t, state, "json")), "claude")
				windows := client["windows"].([]any)
				if len(windows) != 3 || windows[0].(map[string]any)["source"] != "claude_statusline" {
					t.Fatalf("an equal-age cache displaced StatusLine: %v", windows)
				}
				writeQuotaLocalCLIConfig(t, home, tc.fileLogin, "lagging", false)
				client = quotaClientFromJSON(t, routeEnvelopeData(t, readQuotaCLI(t, state, "json")), "claude")
				windows = client["windows"].([]any)
				if len(windows) != 1 || windows[0].(map[string]any)["source"] != "claude_statusline" {
					t.Fatalf("an invalid cache displaced matching stored windows: %v", windows)
				}
			}
		})
	}
}

func enableOnlyClaudeQuota(s *quota.Settings) {
	s.ProbeEnabled, s.ProbeClients = true, []quota.Client{quota.ClientClaude}
}

func seedQuotaCLIBaseline(t *testing.T, home, state, login string) {
	t.Helper()
	// Seed a real comparison with an invalid cache so the fixture cannot
	// acquire any of the file windows through persistence.
	writeQuotaLocalCLIConfig(t, home, login, "lagging", false)
	_, stderr, exit := runRouteCommand(t, "--state-dir", state, "--format", "json", "desktop", "quota-refresh", "--local-only")
	if exit != 0 || stderr != "" {
		t.Fatalf("seed baseline: exit=%d stderr=%q", exit, stderr)
	}
}

func recordQuotaCLIStoredWindow(t *testing.T, core *store.Store, at string) {
	t.Helper()
	accepted, _, _, err := quota.NewStore(core.DB).Record(t.Context(), quota.Observation{
		Client: quota.ClientClaude, WindowKey: quota.ClaudeWindowFiveHour, Source: quota.SourceClaudeStatusLine,
		ObservedAt: quotaFixtureTime(t, at), WindowMinutes: 300, UsedPercent: 22, ResetsAt: quotaFixtureTime(t, "17:50:00"),
	})
	if err != nil || !accepted {
		t.Fatalf("record stored window: accepted=%v err=%v", accepted, err)
	}
}

func quotaCLIDatabaseHashes(t *testing.T, state string) [2][sha256.Size]byte {
	t.Helper()
	var hashes [2][sha256.Size]byte
	for i, name := range []string{"agentdeck.sqlite3", "agentdeck.sqlite3-wal"} {
		body, err := os.ReadFile(filepath.Join(state, name))
		if err != nil {
			t.Fatal(err)
		}
		if len(body) == 0 {
			t.Fatalf("empty %s fixture", name)
		}
		hashes[i] = sha256.Sum256(body)
	}
	return hashes
}

func TestQuotaCommandLocalProjectionGatesBeforeRead(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings func(*quota.Settings)
		official []string
	}{
		{name: "no DB"},
		{name: "reading off", settings: func(*quota.Settings) {}, official: []string{"claude"}},
		{name: "Claude not selected", settings: func(s *quota.Settings) {
			s.ProbeEnabled, s.ProbeClients = true, []quota.Client{quota.ClientCodex}
		}, official: []string{"codex", "claude"}},
		{name: "non-official", settings: enableOnlyClaudeQuota},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, state := quotaLocalCLIFixture(t, "14:30:00")
			writeQuotaLocalCLIConfig(t, home, "claude", "claude", true)
			if tc.settings != nil {
				seedQuotaState(t, state, tc.settings, tc.official...)
			}
			previous := readQuotaClaudeLocal
			t.Cleanup(func() { readQuotaClaudeLocal = previous })
			reads := 0
			readQuotaClaudeLocal = func(reader *quota.SnapshotReader, ctx context.Context, home, root string, windows []quota.Window, now func() time.Time) (*quota.ClaudeLocalProjection, error) {
				reads++
				return previous(reader, ctx, home, root, windows, now)
			}
			readQuotaCLI(t, state, "json")
			if reads != 0 {
				t.Fatalf("read local Claude file %d times with closed gate", reads)
			}
		})
	}
}

func TestQuotaCommandLocalProjectionWithoutBaseline(t *testing.T) {
	home, state := quotaLocalCLIFixture(t, "14:30:00")
	seedQuotaState(t, state, enableOnlyClaudeQuota, "claude")
	core, err := store.Open(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	recordQuotaCLIStoredWindow(t, core, "14:29:00")
	read := func() map[string]any {
		return quotaClientFromJSON(t, routeEnvelopeData(t, readQuotaCLI(t, state, "json")), "claude")
	}
	stored := read()
	if identity := stored["identity"].(map[string]any); identity["quota_association"] != nil {
		t.Fatalf("unidentified quota association = %v", identity["quota_association"])
	}
	for _, body := range []string{`{"oauthAccount":`, `{"cachedUsageUtilization":{}}`} {
		if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if got := read(); !reflect.DeepEqual(got, stored) {
			t.Fatalf("unavailable account data changed the stored projection: %v", got)
		}
	}
	writeQuotaLocalCLIConfig(t, home, "claude", "claude", false)
	assertQuotaCLIOnlyFileWindows(t, readQuotaCLI(t, state, "json"))
	if _, err := os.Stat(filepath.Join(state, "quota-identity.key")); !os.IsNotExist(err) {
		t.Fatalf("quota did not leave the missing key absent: %v", err)
	}
	seedQuotaCLIBaseline(t, home, state, "claude")
	if _, err := core.DB.Exec(`DELETE FROM quota_identities WHERE client='claude'`); err != nil {
		t.Fatal(err)
	}
	writeQuotaLocalCLIConfig(t, home, "claude", "claude", false)
	assertQuotaCLIOnlyFileWindows(t, readQuotaCLI(t, state, "json"))
}

func assertQuotaCLIOnlyFileWindows(t *testing.T, encoded string) {
	t.Helper()
	got := quotaClientFromJSON(t, routeEnvelopeData(t, encoded), "claude")
	windows := got["windows"].([]any)
	identity := got["identity"].(map[string]any)
	if len(windows) != 2 || windows[0].(map[string]any)["key"] != "seven_day" ||
		windows[1].(map[string]any)["key"] != "seven_day_model:fable" ||
		identity["state"] != "identified" || identity["quota_association"] != "unconfirmed" || got["attribution_confirmed"] != false {
		t.Fatalf("quota for an unverified or different baseline mixed windows or confirmed attribution: %v", got)
	}
}

func TestQuotaCommandLocalProjectionPrunesLikeRefresh(t *testing.T) {
	home, state := quotaLocalCLIFixture(t, "14:30:00")
	seedQuotaState(t, state, enableOnlyClaudeQuota, "claude")
	const login = "cfixturee"
	seedQuotaCLIBaseline(t, home, state, login)
	core := openQuotaCLIRepairFixture(t, state)
	recordQuotaCLIStoredWindow(t, core, "14:27:30")
	accepted, _, _, err := quota.NewStore(core.DB).Record(t.Context(), quota.Observation{
		Client: quota.ClientClaude, WindowKey: "seven_day_model:removed", Source: quota.SourceClaudeStatusLine,
		ObservedAt: quotaFixtureTime(t, "14:28:30"), VendorOrder: 3, WindowMinutes: 10080, UsedPercent: 10,
	})
	if err != nil || !accepted {
		t.Fatalf("seed unclassified model: accepted=%v err=%v", accepted, err)
	}
	// A newer sibling must have its own direct proof. Admit it through the
	// protected file writer, keeping the other listed model unclassified.
	writeQuotaCLIRawConfig(t, home, fmt.Sprintf(`{"oauthAccount":{"accountUuid":%q,"emailAddress":"%s@example.test","organizationUuid":"fixture-%s"},
 "cachedUsageUtilization":{"accountUuid":%q,"fetchedAtMs":%d,"utilization":{"limits":[
 {"kind":"weekly_scoped","scope":{"model":{"display_name":"Removed"}}},
 {"kind":"weekly_scoped","scope":{"model":{"display_name":"Newer"}},"percent":10}]}}}`, login, login, login, login, quotaFixtureTime(t, "14:29:00").UnixMilli()))
	if _, stderr, exit := runRouteCommand(t, "--state-dir", state, "--format", "json", "desktop", "quota-refresh", "--local-only"); exit != 0 || stderr != "" {
		t.Fatal(exit, stderr)
	}
	if _, err := core.DB.Exec(`UPDATE quota_windows_v2 SET observed_reset_at='2026-08-18T14:27:00Z'
		WHERE client='claude' AND window_key='five_hour'`); err != nil {
		t.Fatal(err)
	}
	for _, limits := range []string{"", `,"limits":null`} {
		payload := fmt.Sprintf(`{"oauthAccount":{"accountUuid":%q,"emailAddress":"%s@example.test","organizationUuid":"fixture-%s"},
			"cachedUsageUtilization":{"accountUuid":%q,"fetchedAtMs":%d,"utilization":{"five_hour":{"utilization":22}%s}}}`,
			login, login, login, login, quotaFixtureTime(t, "14:28:30").UnixMilli(), limits)
		writeQuotaCLIRawConfig(t, home, payload)
		got := readQuotaClaudeClient(t, state)
		assertQuotaCLIWindowKeys(t, got, "five_hour", "seven_day_model:newer", "seven_day_model:removed")
		if got.AttributionConfirmed {
			t.Fatal("an omitted or null limits listing removed the unconfirmed model evidence")
		}
	}

	writeQuotaLocalCLIConfig(t, home, login, login, true)
	got := readQuotaClaudeClient(t, state)
	assertQuotaCLIWindowKeys(t, got, "five_hour", "seven_day", "seven_day_model:fable", "seven_day_model:newer")
	if !got.AttributionConfirmed || got.Identity.QuotaAssociation == nil || *got.Identity.QuotaAssociation != "confirmed" {
		t.Fatal("a pruned window still affects attribution")
	}
	if got.ObservedResetAt == nil || *got.ObservedResetAt != "2026-08-18T14:27:00Z" {
		t.Fatalf("replacement lost the prior observed reset: %v", got.ObservedResetAt)
	}
	if _, err := core.DB.Exec(`UPDATE quota_windows_v2 SET used_percent=82 WHERE client='claude' AND window_key='five_hour'`); err != nil {
		t.Fatal(err)
	}
	got = readQuotaClaudeClient(t, state)
	if got.ObservedResetAt == nil || *got.ObservedResetAt != "2026-08-18T14:28:30Z" {
		t.Fatalf("newly observed decrease did not advance the reset: %v", got.ObservedResetAt)
	}
	_, stderr, exit := runRouteCommand(t, "--state-dir", state, "--format", "json", "desktop", "quota-refresh", "--local-only")
	if exit != 0 || stderr != "" {
		t.Fatalf("local refresh: exit=%d stderr=%q", exit, stderr)
	}
	var observed string
	if err := core.DB.QueryRow("SELECT success_observed_at FROM quota_identities WHERE client='claude'").Scan(&observed); err != nil {
		t.Fatal(err)
	}
	now, err := time.Parse(time.RFC3339Nano, observed)
	if err != nil {
		t.Fatal(err)
	}
	refreshed, err := (desktop.Service{Home: home, StateRoot: state}).BuildSubscription(t.Context(), core, now)
	if err != nil {
		t.Fatal(err)
	}
	want := refreshed.Clients[0]
	// All remaining windows now have independent direct evidence.
	stored, err := (desktop.Service{}).BuildQuotaCommandSubscription(t.Context(), core, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Windows, want.Windows) || !reflect.DeepEqual(got.ObservedResetAt, want.ObservedResetAt) ||
		!want.AttributionConfirmed || want.Identity == nil || want.Presentation == nil || !want.Presentation.Confirmed || got.AttributionConfirmed != stored.Clients[0].AttributionConfirmed {
		t.Fatalf("read-only windows, reset and attribution differ from local refresh: got %+v, want %+v", got, want)
	}
}

func TestQuotaCommandLocalProjectionTiedWindowsMatchRefresh(t *testing.T) {
	home, state := quotaLocalCLIFixture(t, "14:30:00")
	seedQuotaState(t, state, enableOnlyClaudeQuota, "claude")
	const login = "cfixturee"
	seedQuotaCLIBaseline(t, home, state, login)
	core := openQuotaCLIRepairFixture(t, state)
	accepted, _, _, err := quota.NewStore(core.DB).Record(t.Context(), quota.Observation{
		Client: quota.ClientClaude, WindowKey: "seven_day_model:opus", Source: quota.SourceClaudeProse,
		ObservedAt: quotaFixtureTime(t, "14:28:30"), VendorOrder: 2, WindowMinutes: 10080,
		UsedPercent: 41, ResetsAt: quotaFixtureTime(t, "19:30:00"), AccountEvidence: 1,
	})
	if err != nil || !accepted {
		t.Fatalf("seed Opus: accepted=%v err=%v", accepted, err)
	}
	if _, err := core.DB.Exec(`UPDATE quota_windows_v2 SET observed_reset_at='2026-08-18T14:27:00Z'
		WHERE client='claude' AND window_key='seven_day_model:opus'`); err != nil {
		t.Fatal(err)
	}
	// Make an order-only SQL read return tied keys in reverse order.
	if _, err := core.DB.Exec(`CREATE INDEX test_quota_reverse_ties ON quota_windows_v2
		(client, vendor_order, window_key DESC)`); err != nil {
		t.Fatal(err)
	}
	writeQuotaCLIRawConfig(t, home, fmt.Sprintf(`{
		"oauthAccount":{"accountUuid":%[1]q,"emailAddress":"%[1]s@example.test","organizationUuid":"fixture-%[1]s"},
		"cachedUsageUtilization":{"accountUuid":%[1]q,"fetchedAtMs":%[2]d,"utilization":{
			"seven_day":{"utilization":18},
			"limits":[
				{"kind":"weekly_scoped","scope":{"model":{"display_name":"Fable"}},"percent":41},
				{"kind":"weekly_scoped","scope":{"model":{"display_name":"Opus"}},"percent":77}
			]
		}}}`, login, quotaFixtureTime(t, "14:28:30").UnixMilli()))
	got := readQuotaClaudeClient(t, state)
	assertQuotaCLIWindowKeys(t, got, "seven_day", "seven_day_model:fable", "seven_day_model:opus")
	if got.TightestWindowKey == nil || *got.TightestWindowKey != "seven_day_model:fable" {
		t.Fatalf("tied tightest window: %+v", got)
	}
	opus := got.Windows[2]
	if opus.UsedPercent == nil || *opus.UsedPercent != 41 || opus.ResetsAt == nil || *opus.ResetsAt != "2026-08-18T19:30:00Z" ||
		got.ObservedResetAt == nil || *got.ObservedResetAt != "2026-08-18T14:27:00Z" {
		t.Fatalf("the listed Opus window lost its stored value or reset: %+v", got)
	}
	_, stderr, exit := runRouteCommand(t, "--state-dir", state, "--format", "json", "desktop", "quota-refresh", "--local-only")
	if exit != 0 || stderr != "" {
		t.Fatalf("local refresh: exit=%d stderr=%q", exit, stderr)
	}
	refreshed, err := (desktop.Service{}).BuildSubscription(t.Context(), core, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	want := refreshed.Clients[0]
	if !reflect.DeepEqual(got.Windows, want.Windows) || !reflect.DeepEqual(got.TightestWindowKey, want.TightestWindowKey) ||
		!reflect.DeepEqual(got.ObservedResetAt, want.ObservedResetAt) {
		t.Fatalf("projection and persisted refresh disagree: projected %+v, persisted %+v", got, want)
	}
}

func TestQuotaCommandLocalProjectionIncomparableKeepsStored(t *testing.T) {
	home, state := quotaLocalCLIFixture(t, "14:30:00")
	seedQuotaState(t, state, enableOnlyClaudeQuota, "claude")
	seedQuotaCLIBaseline(t, home, state, "cfixturee")
	core := openQuotaCLIRepairFixture(t, state)
	recordQuotaCLIStoredWindow(t, core, "14:27:30")
	if err := os.Remove(filepath.Join(home, ".claude.json")); err != nil {
		t.Fatal(err)
	}
	want := readQuotaClaudeClient(t, state)
	for _, file := range []string{
		`{"oauthAccount":{}}`,
		fmt.Sprintf(`{"oauthAccount":{"accountUuid":"cfixturee","emailAddress":"cfixturee@example.test"},
			"cachedUsageUtilization":{"accountUuid":"cfixturee","fetchedAtMs":%d,"utilization":{"five_hour":{"utilization":95}}}}`,
			quotaFixtureTime(t, "14:28:30").UnixMilli()),
		fmt.Sprintf(`{"oauthAccount":{"accountUuid":"cfixturee","organizationUuid":"fixture-cfixturee"},
			"cachedUsageUtilization":{"accountUuid":"cfixturee","fetchedAtMs":%d,"utilization":{"five_hour":{"utilization":95}}}}`,
			quotaFixtureTime(t, "14:28:30").UnixMilli()),
	} {
		writeQuotaCLIRawConfig(t, home, file)
		if got := readQuotaClaudeClient(t, state); !reflect.DeepEqual(got, want) {
			t.Fatalf("incomparable oauthAccount displaced the stored projection: %+v", got)
		}
	}
}

func TestQuotaCommandLocalProjectionUsageAndContext(t *testing.T) {
	for _, name := range []string{"same-account reconfirmed", "changed account", "signed_out", "non_subscription", "rule4 missing key", "rule4 missing identity"} {
		t.Run(name, func(t *testing.T) {
			home, state := quotaLocalCLIFixture(t, "14:30:00")
			seedQuotaState(t, state, enableOnlyClaudeQuota, "claude")
			const login = "cfixturee"
			seedQuotaCLIBaseline(t, home, state, login)
			core := openQuotaCLIRepairFixture(t, state)
			recordQuotaCLIStoredWindow(t, core, "14:27:30")

			contextReason := "context_changed"
			if name == "signed_out" || name == "non_subscription" {
				contextReason = name
				if _, err := core.DB.Exec(`UPDATE quota_identities SET baseline_kind=?,success_state=?,baseline_correlation='',baseline_key_id=''
					WHERE client='claude'`, name, name); err != nil {
					t.Fatal(err)
				}
			}
			noBaseline := strings.HasPrefix(name, "rule4")
			if noBaseline {
				contextReason = ""
				if name == "rule4 missing key" {
					if err := os.Remove(filepath.Join(state, "quota-identity.key")); err != nil {
						t.Fatal(err)
					}
				} else if _, err := core.DB.Exec(`DELETE FROM quota_identities WHERE client='claude'`); err != nil {
					t.Fatal(err)
				}
			}
			invalidatedAt := ""
			failedAt := "2026-08-18T14:29:00Z"
			if noBaseline {
				failedAt = "2026-08-18T14:28:00Z"
			}
			if contextReason != "" {
				invalidatedAt = "2026-08-18T14:27:00Z"
			}
			if _, err := core.DB.Exec(`INSERT INTO quota_envelopes_v2(client, capture_gate, context_generation, invalidated_at, invalidated_reason,
				observed_at, source, failure, failure_observed_at) VALUES('claude','blocked',1,?,?,'2026-08-18T14:27:30Z','claude_status_line',
				'probe_failed',?) ON CONFLICT(client) DO UPDATE SET capture_gate=excluded.capture_gate,
				context_generation=excluded.context_generation,invalidated_at=excluded.invalidated_at,invalidated_reason=excluded.invalidated_reason,
				observed_at=excluded.observed_at,source=excluded.source,failure=excluded.failure,failure_observed_at=excluded.failure_observed_at`,
				invalidatedAt, contextReason, failedAt); err != nil {
				t.Fatal(err)
			}
			fileLogin := login
			if name == "changed account" {
				fileLogin = "newnow"
			}
			writeQuotaLocalCLIConfig(t, home, fileLogin, fileLogin, name == "same-account reconfirmed")
			got := readQuotaClaudeClient(t, state)
			if name == "same-account reconfirmed" {
				assertQuotaCLIWindowKeys(t, got, "five_hour", "seven_day", "seven_day_model:fable")
				if got.QuotaContext != nil || !got.AttributionConfirmed || got.Failure == nil || *got.Failure != "probe_failed" {
					t.Fatalf("same account did not clear only its context: %+v", got)
				}
				return
			}
			assertQuotaCLIWindowKeys(t, got, "seven_day", "seven_day_model:fable")
			if got.QuotaContext != nil || got.AttributionConfirmed || got.Identity.State != "identified" {
				t.Fatalf("unexpected context or identity: %+v", got)
			}
			if !noBaseline {
				if got.Failure != nil {
					t.Fatalf("changed identity kept the previous account's failure: %s", *got.Failure)
				}
				return
			}
			if got.Failure != nil {
				t.Fatalf("rule 4 newer cache did not supersede the stored failure in display: %+v", got)
			}
			writeQuotaLocalCLIConfig(t, home, fileLogin, "lagging", false)
			got = readQuotaClaudeClient(t, state)
			assertQuotaCLIWindowKeys(t, got)
			if got.Failure == nil || *got.Failure != "probe_failed" || got.ResetAllowanceReason == nil ||
				*got.ResetAllowanceReason != "probe_failed" || got.ObservedAt == nil || *got.ObservedAt != failedAt {
				t.Fatalf("rule 4 void cache failed to retain the stored failure: %+v", got)
			}
			if name == "rule4 missing key" {
				if _, err := os.Stat(filepath.Join(state, "quota-identity.key")); !os.IsNotExist(err) {
					t.Fatalf("quota recreated the missing key: %v", err)
				}
			}
		})
	}
}

func TestQuotaCommandLocalProjectionInvalidatedIdentity(t *testing.T) {
	for _, storedState := range []string{"signed_out", "non_subscription", "identity_key_reset"} {
		for _, missingKey := range []bool{false, true} {
			for _, validCache := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/missing_key=%t/valid_cache=%t", storedState, missingKey, validCache), func(t *testing.T) {
					home, state := quotaLocalCLIFixture(t, "14:30:00")
					seedQuotaState(t, state, enableOnlyClaudeQuota, "claude")
					seedQuotaCLIBaseline(t, home, state, "oldaccount")
					core := openQuotaCLIRepairFixture(t, state)
					recordQuotaCLIStoredWindow(t, core, "14:27:30")

					var invalidatedAt, invalidation string
					if storedState == "identity_key_reset" {
						invalidatedAt, invalidation = "2026-08-18T14:27:00Z", storedState
					} else if _, err := core.DB.Exec(`UPDATE quota_identities SET baseline_kind=?,success_state=?,
						baseline_correlation='',baseline_key_id='' WHERE client='claude'`, storedState, storedState); err != nil {
						t.Fatal(err)
					}
					if _, err := core.DB.Exec(`INSERT INTO quota_envelopes_v2(client, invalidated_at, invalidated_reason, failure, failure_observed_at)
						VALUES('claude', ?, ?, 'probe_failed', '2026-08-18T14:29:00Z') ON CONFLICT(client) DO UPDATE SET
						invalidated_at=excluded.invalidated_at, invalidated_reason=excluded.invalidated_reason,
						failure=excluded.failure, failure_observed_at=excluded.failure_observed_at`, invalidatedAt, invalidation); err != nil {
						t.Fatal(err)
					}
					if missingKey {
						if err := os.Remove(filepath.Join(state, "quota-identity.key")); err != nil {
							t.Fatal(err)
						}
					}
					cacheLogin := "oldaccount"
					if validCache {
						cacheLogin = "newaccount"
					}
					writeQuotaLocalCLIConfig(t, home, "newaccount", cacheLogin, false)
					got := readQuotaClaudeClient(t, state)
					if validCache {
						assertQuotaCLIWindowKeys(t, got, "seven_day", "seven_day_model:fable")
					} else {
						assertQuotaCLIWindowKeys(t, got)
					}
					if got.Failure != nil || got.QuotaContext != nil || got.Identity == nil ||
						got.Identity.State != "identified" || got.Identity.EmailMasked == nil || *got.Identity.EmailMasked != "n***t@example.test" ||
						got.Identity.QuotaAssociation == nil || *got.Identity.QuotaAssociation != "unconfirmed" || got.AttributionConfirmed {
						t.Fatalf("rule 5 projection retained the old account or discarded the new identity: %+v", got)
					}
				})
			}
		}
	}
}

func TestQuotaCommandLocalProjectionRule4ParseFailure(t *testing.T) {
	for _, tc := range []struct {
		name, failedAt string
		superseded     bool
	}{
		{"cache newer", "2026-08-18T14:28:00Z", true},
		{"failure newer", "2026-08-18T14:29:00Z", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, state := quotaLocalCLIFixture(t, "14:30:00")
			seedQuotaState(t, state, enableOnlyClaudeQuota, "claude")
			core := openQuotaCLIRepairFixture(t, state)
			if _, err := core.DB.Exec(`INSERT INTO quota_envelopes_v2(client, failure, failure_observed_at)
				VALUES('claude','parse_failed',?)`, tc.failedAt); err != nil {
				t.Fatal(err)
			}
			writeQuotaLocalCLIConfig(t, home, "cfixturee", "cfixturee", false)
			got := readQuotaClaudeClient(t, state)
			if tc.superseded {
				assertQuotaCLIWindowKeys(t, got, "seven_day", "seven_day_model:fable")
				if got.Failure != nil || got.FailureDetail != nil || got.ObservedAt == nil ||
					*got.ObservedAt != "2026-08-18T14:28:30Z" {
					t.Fatalf("newer cache did not supersede the displayed parse failure: %+v", got)
				}
			} else {
				assertQuotaCLIWindowKeys(t, got)
				if got.Failure == nil || *got.Failure != "parse_failed" || got.ObservedAt == nil || *got.ObservedAt != tc.failedAt {
					t.Fatalf("older cache changed the displayed parse failure: %+v", got)
				}
			}
			writeQuotaLocalCLIConfig(t, home, "cfixturee", "lagging", false)
			got = readQuotaClaudeClient(t, state)
			assertQuotaCLIWindowKeys(t, got)
			if got.Failure == nil || *got.Failure != "parse_failed" || got.ObservedAt == nil || *got.ObservedAt != tc.failedAt {
				t.Fatalf("void cache lost the stored parse failure: %+v", got)
			}
		})
	}
}

func openQuotaCLIRepairFixture(t *testing.T, state string) *store.Store {
	t.Helper()
	core, err := store.Open(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { core.Close() })
	return core
}

func writeQuotaCLIRawConfig(t *testing.T, home, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func readQuotaClaudeClient(t *testing.T, state string) desktop.SubscriptionClient {
	t.Helper()
	var envelope struct {
		Data desktop.SubscriptionSnapshot
	}
	if err := json.Unmarshal([]byte(readQuotaCLI(t, state, "json")), &envelope); err != nil {
		t.Fatal(err)
	}
	for _, client := range envelope.Data.Clients {
		if client.Client == "claude" {
			return client
		}
	}
	t.Fatal("missing Claude projection")
	return desktop.SubscriptionClient{}
}

func assertQuotaCLIWindowKeys(t *testing.T, client desktop.SubscriptionClient, want ...string) {
	t.Helper()
	keys := make([]string, 0, len(client.Windows))
	for _, window := range client.Windows {
		keys = append(keys, window.Key)
	}
	if strings.Join(keys, ",") != strings.Join(want, ",") {
		t.Fatalf("window keys %v, want %v", keys, want)
	}
}
