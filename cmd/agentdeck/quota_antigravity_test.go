package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kitdine/agent-deck/internal/installation"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usagehook"
)

func writeAntigravitySettings(t *testing.T, home, raw string) string {
	t.Helper()
	path := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAntigravityQuotaControlAndAtomicParentWithdrawal(t *testing.T) {
	home, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
	withTestHome(t, home)
	writeClaudeSettings(t, home, `{"statusLine":{"type":"command","command":"printf claude-fixture"}}`)
	const prior = `{"keep":true,"statusLine":{"type":"command","command":"cat"}}`
	agyPath := writeAntigravitySettings(t, home, prior)
	prefix := []string{"--state-dir", state, "--format", "json", "desktop"}
	command := func(args ...string) map[string]any { return runJSON(t, append(prefix, args...)...) }
	runFail := func(args ...string) (map[string]any, error) {
		t.Helper()
		var stdout bytes.Buffer
		err := run(append(prefix, args...), bytes.NewReader(nil), &stdout)
		data := struct{ Data map[string]any }{}
		if stdout.Len() != 0 {
			if err := json.Unmarshal(stdout.Bytes(), &data); err != nil {
				t.Fatal(err)
			}
		}
		return data.Data, err
	}
	command("quota-settings", "--reading", "on", "--clients", "claude,antigravity")
	command("quota-statusline", "enable")
	initial := command("quota-settings")
	previews := initial["statusline_clients"].([]any)
	if previews[0].(map[string]any)["consent"] != true || previews[1].(map[string]any)["consent"] != false ||
		previews[1].(map[string]any)["prior_command_present"] != true {
		t.Fatalf("independent explicit consent: %+v", initial)
	}
	command("quota-statusline", "enable", "--client", "antigravity")
	installed, err := os.ReadFile(agyPath)
	if err != nil {
		t.Fatal(err)
	}
	claudeCommand := claudeStatusLineCommand(t, home)
	if err := os.Chmod(agyPath, 0400); err != nil {
		t.Fatal(err)
	}
	declined, err := runFail("quota-settings", "--reading", "off")
	if err == nil || declined["settings"].(map[string]any)["reading"] != true ||
		declined["statusline_restores"].([]any)[0].(map[string]any)["error"] != "disable_write_refused" ||
		claudeStatusLineCommand(t, home) != claudeCommand {
		t.Fatalf("preflight refused after changing state: %+v %v", declined, err)
	}
	if err := os.Chmod(agyPath, 0600); err != nil {
		t.Fatal(err)
	}
	saver := saveManagedQuotaSettings
	t.Cleanup(func() { saveManagedQuotaSettings = saver })
	rejected := errors.New("synthetic settings commit refusal")
	saveManagedQuotaSettings = func(context.Context, *store.Store, *store.Lock, quota.Settings, quota.Settings, bool) error {
		return rejected
	}
	_, err = runFail("quota-settings", "--reading", "off")
	actual, readErr := os.ReadFile(agyPath)
	if !errors.Is(err, rejected) || readErr != nil || !bytes.Equal(actual, installed) || claudeStatusLineCommand(t, home) != claudeCommand {
		t.Fatalf("both configured routes did not compensate: %v, %v", err, readErr)
	}
	claudePath := claudeSettingsPath(home)
	claudeInstalled, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatal(err)
	}
	modified := bytes.Replace(claudeInstalled, []byte(`"type":"command"`), []byte(`"type":"command","layout_marker":1`), 1)
	if err := os.WriteFile(claudePath, modified, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = runFail("quota-settings", "--reading", "off")
	claudeAfter, readErr := os.ReadFile(claudePath)
	if !errors.Is(err, rejected) || readErr != nil || !bytes.Contains(claudeAfter, []byte(`"layout_marker":1`)) ||
		claudeStatusLineCommand(t, home) != claudeCommand {
		t.Fatalf("modified own route did not compensate: %v, %v", err, readErr)
	}
	if err := os.WriteFile(claudePath, claudeInstalled, 0600); err != nil {
		t.Fatal(err)
	}
	saveManagedQuotaSettings = saver
	// Revocation is independent of route eligibility.
	changed := bytes.Replace(installed, []byte(`"keep":true`), []byte(`"keep":true,"modelProvider":"gemini"`), 1)
	if err := os.WriteFile(agyPath, changed, 0600); err != nil {
		t.Fatal(err)
	}
	end := command("quota-settings", "--reading", "off")
	if end["settings"].(map[string]any)["reading"] != false || len(end["statusline_restores"].([]any)) != 2 ||
		claudeStatusLineCommand(t, home) != "printf claude-fixture" {
		t.Fatalf("two-client withdrawal = %+v", end)
	}
	if restored, err := os.ReadFile(agyPath); err != nil || !bytes.Contains(restored, []byte(`"command":"cat"`)) ||
		!bytes.Contains(restored, []byte(`"modelProvider":"gemini"`)) {
		t.Fatalf("native unrelated value or prior command lost: %v", err)
	}
	lock, err := store.AcquireQuotaRefreshLock(t.Context(), state, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	if _, err := runFail("quota-settings"); !errors.Is(err, store.ErrStateBusy) {
		t.Fatalf("settings preview with refresh lock held = %v", err)
	}
	if _, err := runFail("quota-statusline", "disable", "--client", "antigravity"); !errors.Is(err, store.ErrStateBusy) {
		t.Fatalf("status-line control with refresh lock held = %v", err)
	}
}

func TestAntigravityQuotaCaptureSecondaryProcess(t *testing.T) {
	if os.Getenv("AGENTDECK_AGY_CAPTURE_TEST_CHILD") != "1" {
		return
	}
	state, home := os.Args[len(os.Args)-2], os.Args[len(os.Args)-1]
	userHomeDir = func() (string, error) { return home, nil }
	err := run([]string{"--state-dir", state, "quota", "capture", "--client", "antigravity"}, os.Stdin, os.Stdout)
	if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func runAntigravityCaptureWithVirtualClock(t *testing.T, state, payload string, beforeRead func(*testing.T)) string {
	t.Helper()
	var stdout bytes.Buffer
	entryWall := time.Now().Round(0)
	synctest.Test(t, func(t *testing.T) {
		// Match the fixture's real timestamps. The CLI still captures the
		// kernel boot stamp and applies its 200 ms deadline to the virtual clock.
		time.Sleep(entryWall.Sub(time.Now()))
		input := &firstCaptureRead{Reader: strings.NewReader(payload)}
		if beforeRead != nil {
			input.before = func() { beforeRead(t) }
		}
		if err := run([]string{"--state-dir", state, "quota", "capture", "--client", "antigravity"}, input, &stdout); err != nil {
			t.Fatal(err)
		}
	})
	return stdout.String()
}

func TestAntigravityQuotaCapturePassThroughDuringWriteAndMissingCore(t *testing.T) {
	home, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
	withTestHome(t, home)
	writeAntigravitySettings(t, home, `{"statusLine":{"type":"command","command":"cat"}}`)
	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "on", "--clients", "antigravity")
	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-statusline", "enable", "--client", "antigravity")
	pass := func(raw string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run", "^TestAntigravityQuotaCaptureSecondaryProcess$", "--", state, home)
		cmd.Env = append(os.Environ(), "AGENTDECK_AGY_CAPTURE_TEST_CHILD=1")
		cmd.Stdin = strings.NewReader(raw)
		out, err := cmd.Output()
		if err != nil || string(out) != raw {
			t.Fatalf("capture forwarding changed (%d versus %d bytes): %v", len(out), len(raw), err)
		}
	}
	core, err := store.Open(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := core.DB.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	const payload = " \n" + `{"quota":{"synthetic-bucket":{"remaining_fraction":0.25}}}` + "\t\n"
	pass(payload)
	if _, err := conn.ExecContext(t.Context(), "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if rows, err := quota.NewStore(core.DB).Windows(t.Context(), quota.ClientAntigravity); err != nil || len(rows) != 0 {
		t.Fatalf("contended writer persisted %d windows: %v", len(rows), err)
	}
	if out := runAntigravityCaptureWithVirtualClock(t, state, payload, nil); out != payload {
		t.Fatalf("uncontended capture forwarding changed (%d versus %d bytes)", len(out), len(payload))
	}
	if rows, err := quota.NewStore(core.DB).Windows(t.Context(), quota.ClientAntigravity); err != nil || len(rows) != 1 {
		t.Fatalf("uncontended writer persisted %d windows: %v", len(rows), err)
	}
	if err := core.Close(); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(state, "agentdeck.sqlite3")
	if err := os.Rename(db, db+".fixture"); err != nil {
		t.Fatal(err)
	}
	pass(payload)
	pass(strings.Repeat("x", quota.MaxStatusLinePayloadBytes+1))
	if _, err := os.Lstat(db); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("capture recreated removed database: %v", err)
	}
}

func seedAntigravityRouteRecoveryAccountA(t *testing.T, state string) {
	t.Helper()
	ctx := t.Context()
	// Version 1 key and matching synthetic account facts for the starting generation.
	key := bytes.Repeat([]byte{'a'}, 32)
	if err := os.WriteFile(filepath.Join(state, "quota-identity-antigravity.key"),
		append([]byte("AGENTDECK-QUOTA-IDENTITY-KEY\n\x01"), key...), 0600); err != nil {
		t.Fatal(err)
	}
	digest := func(label string) string {
		mac := hmac.New(sha256.New, key)
		_, _ = mac.Write([]byte("agentdeck-quota-identity/v1\x00antigravity\x00" + label))
		return fmt.Sprintf("%x", mac.Sum(nil))
	}
	at := time.Now().UTC().Format(time.RFC3339Nano)
	core, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	tx, err := core.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO quota_identities(client,attempted_at,success_state,success_observed_at,account_kind,
		email_masked,identity_source,baseline_kind,baseline_correlation,baseline_key_id,baseline_observed_at)
		VALUES('antigravity',?,'identified',?,'subscription','f***r@example.invalid','antigravity_statusline','subscription',?,?,?)`,
		at, at, digest("email\x00first.owner@example.invalid"), digest("key-id/v1")[:16], at); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE quota_envelopes_v2 SET applicable=1,source='antigravity_statusline',observed_at=? WHERE client='antigravity'`, at); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO quota_windows_v2(client,window_key,source,observed_at,vendor_order,window_minutes_reason,
		label,used_percent,resets_at,account_evidence,used_percent_known,remaining_amount) VALUES
		('antigravity',?,'antigravity_statusline',?,0,'not_reported','Quota window',50,'',1,1,NULL),
		('antigravity',?,'antigravity_statusline',?,1,'not_reported','Quota window',0,'',1,0,10)`,
		fmt.Sprintf("agy:%x", sha256.Sum256([]byte("slot"))), at, fmt.Sprintf("agy:%x", sha256.Sum256([]byte("keep"))), at); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestAntigravityQuotaCaptureRejectsUnknownEntryAfterRouteRecovery(t *testing.T) {
	home, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
	withTestHome(t, home)
	t.Setenv("HOME", home)
	cfg := writeAntigravitySettings(t, home, `{"statusLine":{"type":"command","command":"cat"}}`)
	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-settings", "--reading", "on", "--clients", "antigravity")
	runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-statusline", "enable", "--client", "antigravity")
	personal, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var native map[string]json.RawMessage
	if err := json.Unmarshal(personal, &native); err != nil {
		t.Fatal(err)
	}
	native["modelProvider"] = json.RawMessage(`"unverified-fixture"`)
	unknown, err := json.Marshal(native)
	if err != nil {
		t.Fatal(err)
	}
	writeNative := func(t *testing.T, raw []byte) {
		t.Helper()
		if err := os.WriteFile(cfg, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}

	capture := func(raw string, before func(*testing.T)) {
		t.Helper()
		if out := runAntigravityCaptureWithVirtualClock(t, state, raw, before); out != raw {
			t.Fatalf("prior command forwarded %d bytes, want %d", len(out), len(raw))
		}
	}
	const accountB = " \n" + `{"email":"second.owner@example.invalid","quota":{"slot":{"remaining_fraction":0.75}}}` + "\t\n"
	// Seed the pre-existing state independently of the CLI's best-effort budget.
	seedAntigravityRouteRecoveryAccountA(t, state)

	core, err := store.OpenReadOnly(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	settings, err := quota.LoadSettings(t.Context(), core)
	if err != nil {
		t.Fatal(err)
	}
	type captureState struct {
		generation                        int
		gate, invalidation                string
		baseline, baselineKey, baselineAt string
		windows                           []quota.Window
	}
	readState := func() (snapshot captureState) {
		t.Helper()
		if err := core.DB.QueryRowContext(t.Context(), `SELECT context_generation,capture_gate,invalidated_reason,
			baseline_correlation,baseline_key_id,baseline_observed_at FROM quota_envelopes_v2
			JOIN quota_identities USING (client) WHERE client='antigravity'`).
			Scan(&snapshot.generation, &snapshot.gate, &snapshot.invalidation, &snapshot.baseline, &snapshot.baselineKey, &snapshot.baselineAt); err != nil {
			t.Fatal(err)
		}
		windows, err := quota.NewStore(core.DB).Windows(t.Context(), quota.ClientAntigravity)
		if err != nil {
			t.Fatal(err)
		}
		snapshot.windows = windows
		return snapshot
	}
	initial := readState()
	if initial.generation != 0 || initial.gate != "open" || initial.invalidation != "" ||
		initial.baseline == "" || initial.baselineKey == "" || initial.baselineAt == "" || len(initial.windows) != 2 {
		t.Fatalf("A fixture has generation=%d, gate=%q, invalidation=%q, windows=%d",
			initial.generation, initial.gate, initial.invalidation, len(initial.windows))
	}
	writeNative(t, unknown)
	capture(accountB, func(t *testing.T) {
		if reason := quota.AntigravityGate(home, settings); reason != quota.ReasonRouteUnknown {
			t.Fatalf("route at first stdin read = %q, want route_unknown", reason)
		}
		writeNative(t, personal)
	})
	if after := readState(); !reflect.DeepEqual(after, initial) {
		t.Fatalf("paused entry changed A state: generation=%d, gate=%q, invalidation=%q, windows=%d, baseline retained=%t",
			after.generation, after.gate, after.invalidation, len(after.windows),
			after.baseline == initial.baseline && after.baselineKey == initial.baselineKey && after.baselineAt == initial.baselineAt)
	}

	capture(accountB, nil)
	switched := readState()
	if switched.generation != 1 || switched.invalidation != string(quota.InvalidatedContextChanged) ||
		switched.baseline == "" || switched.baseline == initial.baseline || len(switched.windows) != 0 {
		t.Fatalf("eligible B entry: generation=%d, invalidation=%q, windows=%d, baseline changed=%t",
			switched.generation, switched.invalidation, len(switched.windows), switched.baseline != initial.baseline)
	}
	t.Run("key_replacement_after_switch", func(t *testing.T) {
		readQuota := func() (data, card map[string]any) {
			t.Helper()
			data = runJSON(t, "--state-dir", state, "--format", "json", "quota")
			return data, data["clients"].([]any)[0].(map[string]any)
		}
		data, card := readQuota()
		identity, _ := card["identity"].(map[string]any)
		contextBefore, _ := card["quota_context"].(map[string]any)
		if identity["state"] != "identified" || identity["freshness"] != "current" || identity["email_masked"] == nil ||
			contextBefore["reason"] != string(quota.InvalidatedContextChanged) || data["projection"] == nil {
			t.Fatalf("matching key lost the confirmed B identity: %+v", data)
		}

		keyPath := filepath.Join(state, "quota-identity-antigravity.key")
		original, err := os.ReadFile(keyPath)
		if err != nil || len(original) == 0 {
			t.Fatalf("fixture identity key unavailable: %v", err)
		}
		t.Cleanup(func() {
			if err := os.WriteFile(keyPath, original, 0600); err != nil {
				t.Errorf("restore fixture identity key: %v", err)
			}
		})
		// Keep the versioned header and change only the final key byte.
		replacement := bytes.Clone(original)
		replacement[len(replacement)-1] ^= 1
		if err := os.WriteFile(keyPath, replacement, 0600); err != nil {
			t.Fatal(err)
		}
		data, card = readQuota()
		contextAfter, _ := card["quota_context"].(map[string]any)
		if card["identity"] != nil || data["projection"] != nil ||
			contextAfter["reason"] != string(quota.InvalidatedIdentityKeyReset) {
			t.Fatalf("replaced key left old identity visible: %+v", data)
		}
	})
	if after := readState(); !reflect.DeepEqual(after, switched) {
		t.Fatal("read-only identity projection changed persisted quota state")
	}
	capture(accountB, nil)
	if after := readState(); after.generation != 1 || after.invalidation != "" ||
		after.baseline != switched.baseline || len(after.windows) != 1 || after.windows[0].AccountEvidence != 1 {
		t.Fatalf("eligible B follow-up: generation=%d, invalidation=%q, windows=%d, baseline retained=%t",
			after.generation, after.invalidation, len(after.windows), after.baseline == switched.baseline)
	}
}

func TestAntigravityQuotaReadOnlyRouteProjection(t *testing.T) {
	home, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
	withTestHome(t, home)
	const apiKeyMode = `{"modelProvider":"gemini","gcp":{"project":"synthetic"}}`
	cfg := writeAntigravitySettings(t, home, apiKeyMode)
	cli := []string{"--state-dir", state, "--format", "json"}
	runJSON(t, append(cli, "desktop", "quota-settings", "--reading", "on", "--clients", "antigravity")...)
	core, err := store.OpenReadOnly(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	type watermark struct {
		revision, generation, rows int
		gate                       string
	}
	readWatermark := func() (mark watermark) {
		t.Helper()
		if err := core.DB.QueryRow(`SELECT revision,context_generation,capture_gate,
			(SELECT count(*) FROM quota_windows_v2 WHERE client='antigravity')
			FROM quota_projection_revision, quota_envelopes_v2 WHERE client='antigravity'`).
			Scan(&mark.revision, &mark.generation, &mark.gate, &mark.rows); err != nil {
			t.Fatal(err)
		}
		return mark
	}
	settingsOnly := readWatermark()
	if settingsOnly.revision <= 0 || settingsOnly.gate != string(quota.CaptureBlocked) || settingsOnly.rows != 0 {
		t.Fatalf("expected settings-only blocked gate: %+v", settingsOnly)
	}
	readText := func(want string) {
		t.Helper()
		var out bytes.Buffer
		if err := run([]string{"--state-dir", state, "quota"}, bytes.NewReader(nil), &out); err != nil || out.String() != want {
			t.Fatalf("quota text = %q, want %q: %v", &out, want, err)
		}
	}
	readText("Antigravity: not applicable, Gemini API key mode\n")
	if err := os.WriteFile(cfg, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	readText("Antigravity: no figures, not yet observed\n")
	first := runJSON(t, append(cli, "quota")...)
	firstCard := first["clients"].([]any)[0].(map[string]any)
	identity, present := firstCard["identity"]
	if projection, ok := first["projection"]; !ok || projection != nil {
		t.Fatalf("first personal-route read returned projection %v at settings-only revision %d", projection, settingsOnly.revision)
	}
	if current := readWatermark(); current != settingsOnly {
		t.Fatalf("first personal-route read wrote SQLite: before %+v, after %+v", settingsOnly, current)
	}
	if !present || identity != nil || firstCard["applicable"] != true || firstCard["failure"] != "never_probed" || len(firstCard["windows"].([]any)) != 0 {
		t.Fatalf("first read must show a null identity and no windows: %+v", first)
	}
	runJSON(t, append(cli, "desktop", "quota-statusline", "enable", "--client", "antigravity")...)
	enabled := readWatermark()
	confirmed := runJSON(t, append(cli, "quota")...)
	version, _ := confirmed["projection"].(map[string]any)
	if enabled.gate != string(quota.CaptureOpen) || enabled.rows != 0 || enabled.revision <= settingsOnly.revision || version["revision"] != float64(enabled.revision) {
		t.Fatalf("verified personal route before first capture: watermark %+v, projection %v", enabled, version)
	}
	runAntigravityCaptureWithVirtualClock(t, state,
		`{"email":"safe.user@example.invalid","quota":{"bucket":{"remaining_fraction":0.35}}}`, nil)
	initial := readWatermark()
	if initial.rows != 1 {
		t.Fatalf("capture fixture missing: %+v", initial)
	}
	data := runJSON(t, append(cli, "quota")...)
	card := data["clients"].([]any)[0].(map[string]any)
	projection, _ := data["projection"].(map[string]any)
	if initial.revision <= enabled.revision || projection["revision"] != float64(initial.revision) {
		t.Fatalf("capture projection %v does not match committed revision %d", projection, initial.revision)
	}
	if card["attribution_confirmed"] != true {
		t.Fatalf("one current, comparable window failed attribution: %+v", card)
	}
	t.Run("missing_key_is_transient", func(t *testing.T) {
		identity, _ := card["identity"].(map[string]any)
		if data["projection"] == nil || identity["freshness"] != "current" || identity["email_masked"] == nil {
			t.Fatalf("missing committed identity fixture: %+v", data)
		}
		keyPath := filepath.Join(state, "quota-identity-antigravity.key")
		displaced := keyPath + ".fixture"
		if err := os.Rename(keyPath, displaced); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Rename(displaced, keyPath); err != nil {
				t.Errorf("restore fixture key: %v", err)
			}
		})
		missing := runJSON(t, append(cli, "quota")...)
		client := missing["clients"].([]any)[0].(map[string]any)
		lastRead, _ := client["identity"].(map[string]any)
		if missing["projection"] != nil || client["attribution_confirmed"] != false || len(client["windows"].([]any)) != 1 ||
			lastRead["state"] != "identified" || lastRead["freshness"] != "last_read" ||
			lastRead["current_until"] != nil || lastRead["email_masked"] != identity["email_masked"] {
			t.Fatalf("missing key must retain last-read identity without a committed projection: %+v", missing)
		}
		if current := readWatermark(); current != initial {
			t.Fatalf("missing key read wrote SQLite: before %+v, after %+v", initial, current)
		}
	})
	if err := os.WriteFile(cfg, []byte(`{"modelProvider":"unknown"}`), 0600); err != nil {
		t.Fatal(err)
	}
	readText("Antigravity: not applicable, personal subscription route could not be verified\n")
	if err := os.WriteFile(cfg, []byte(apiKeyMode), 0600); err != nil {
		t.Fatal(err)
	}
	data = runJSON(t, append(cli, "quota")...)
	card = data["clients"].([]any)[0].(map[string]any)
	invalidation, ok := card["quota_context"].(map[string]any)
	if !ok || invalidation["reason"] != "non_subscription" || card["applicable"] != true || card["applicable_reason"] != nil ||
		card["failure"] != nil || len(card["windows"].([]any)) != 0 || data["projection"] != nil {
		t.Fatalf("read-only route invalidation: %+v", data)
	}
	if current := readWatermark(); current != initial {
		t.Fatalf("quota reads changed SQLite: before %+v, after %+v", initial, current)
	}
}

func TestAntigravityQuotaReadOnlyRouteRecoveryHasNoCommittedProjection(t *testing.T) {
	home, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
	withTestHome(t, home)
	t.Setenv("HOME", home)
	config := writeAntigravitySettings(t, home, `{}`)
	cli := []string{"--state-dir", state, "--format", "json"}
	runJSON(t, append(cli, "desktop", "quota-settings", "--reading", "on", "--clients", "antigravity")...)
	runJSON(t, append(cli, "desktop", "quota-statusline", "enable", "--client", "antigravity")...)
	capture := func(remaining float64) {
		t.Helper()
		payload := fmt.Sprintf(`{"email":"fixture.owner@example.invalid","quota":{"first":{"remaining_fraction":%g},"second":{"remaining_fraction":0.7}}}`, remaining)
		runAntigravityCaptureWithVirtualClock(t, state, payload, nil)
	}
	read := func() (data, card map[string]any) {
		t.Helper()
		data = runJSON(t, append(cli, "quota")...)
		return data, data["clients"].([]any)[0].(map[string]any)
	}
	core, err := store.OpenReadOnly(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	type gateState struct {
		revision, generation, confirmed int64
		gate                            string
	}
	readGate := func() (s gateState) {
		t.Helper()
		if err := core.DB.QueryRow(`SELECT revision, context_generation, confirmed_generation, capture_gate
			FROM quota_projection_revision, quota_envelopes_v2 WHERE client='antigravity'`).
			Scan(&s.revision, &s.generation, &s.confirmed, &s.gate); err != nil {
			t.Fatal(err)
		}
		return s
	}
	checkPreview := func(before gateState, effective bool, route any) {
		t.Helper()
		settings := runJSON(t, append(cli, "desktop", "quota-settings")...)
		preview := settings["statusline_clients"].([]any)[1].(map[string]any)
		if preview["client"] != "antigravity" || preview["consent"] != true || preview["owner"] != "self" ||
			preview["fingerprint_matches"] != true || preview["can_restore"] != true ||
			preview["effective_capture"] != effective || preview["route_reason"] != route {
			t.Fatalf("preview with gate %+v, want effective=%t route=%v: %+v", before, effective, route, preview)
		}
		if after := readGate(); after != before {
			t.Fatalf("settings preview changed the gate: %+v -> %+v", before, after)
		}
	}
	checkWindows := func(card map[string]any, wantUsed float64) {
		t.Helper()
		windows := card["windows"].([]any)
		if len(windows) != 2 || math.Abs(windows[0].(map[string]any)["used_percent"].(float64)-wantUsed) > 1e-8 {
			t.Fatalf("want two windows with first used %.0f%%: %+v", wantUsed, windows)
		}
	}
	capture(0.7)
	personal, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	// Change only the route. Re-encoding statusLine can change its ownership fingerprint.
	pausedConfig := bytes.Replace(personal, []byte("{"), []byte(`{"modelProvider":"unverified-fixture",`), 1)
	if err := os.WriteFile(config, pausedConfig, 0600); err != nil {
		t.Fatal(err)
	}
	capture(0.5)
	blocked := readGate()
	if blocked.gate != "blocked" || blocked.confirmed != -1 {
		t.Fatalf("pause did not close the gate: %+v", blocked)
	}
	checkPreview(blocked, false, "route_unknown")
	paused, card := read()
	pausedProjection, _ := paused["projection"].(map[string]any)
	oldRevision, revisionOK := pausedProjection["revision"].(float64)
	if !revisionOK || card["applicable_reason"] != "route_unknown" || len(card["windows"].([]any)) != 0 {
		t.Fatalf("committed pause missing: %+v", paused)
	}
	if err := os.WriteFile(config, personal, 0600); err != nil {
		t.Fatal(err)
	}
	checkPreview(blocked, false, nil)
	restored, card := read()
	if restored["projection"] != nil || len(card["windows"].([]any)) != 2 {
		t.Fatalf("local recovery must display retained windows without the paused version: %+v", restored)
	}
	checkWindows(card, 30)
	capture(0.5)
	rearmed := readGate()
	if rearmed.gate != "open" || rearmed.confirmed != rearmed.generation || rearmed.revision <= blocked.revision {
		t.Fatalf("first restored frame did not confirm the gate: %+v -> %+v", blocked, rearmed)
	}
	checkPreview(rearmed, true, nil)
	committed, card := read()
	projection, _ := committed["projection"].(map[string]any)
	newRevision, revisionOK := projection["revision"].(float64)
	if !revisionOK || newRevision <= oldRevision || len(card["windows"].([]any)) != 2 {
		t.Fatalf("capture did not commit a newer recovered projection: %+v", committed)
	}
	checkWindows(card, 30)
	capture(0.5)
	_, card = read()
	checkWindows(card, 50)
}

func TestAntigravityQuotaSettingsRequiresCurrentCaptureGate(t *testing.T) {
	for name, change := range map[string]string{
		"previous generation": `UPDATE quota_envelopes_v2 SET context_generation=context_generation+1 WHERE client='antigravity'`,
		"previous boot":       `UPDATE quota_envelopes_v2 SET capture_open_boot='previous-fixture-boot' WHERE client='antigravity'`,
		"missing gate":        `DELETE FROM quota_envelopes_v2 WHERE client='antigravity'`,
	} {
		t.Run(name, func(t *testing.T) {
			home, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
			withTestHome(t, home)
			t.Setenv("HOME", home)
			writeAntigravitySettings(t, home, `{}`)
			cli := []string{"--state-dir", state, "--format", "json", "desktop"}
			runJSON(t, append(cli, "quota-settings", "--reading", "on", "--clients", "antigravity")...)
			runJSON(t, append(cli, "quota-statusline", "enable", "--client", "antigravity")...)
			core, err := store.Open(t.Context(), state)
			if err != nil {
				t.Fatal(err)
			}
			_, err = core.DB.ExecContext(t.Context(), change)
			if err := errors.Join(err, core.Close()); err != nil {
				t.Fatal(err)
			}
			data := runJSON(t, append(cli, "quota-settings")...)
			preview := data["statusline_clients"].([]any)[1].(map[string]any)
			if preview["effective_capture"] != false || preview["route_reason"] != nil ||
				preview["consent"] != true || preview["fingerprint_matches"] != true || preview["can_restore"] != true {
				t.Fatalf("unconfirmed gate with a managed personal route: %+v", preview)
			}
		})
	}
}

func TestAntigravityQuotaShowsCreditsWithoutOrdinaryWindows(t *testing.T) {
	home, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
	withTestHome(t, home)
	t.Setenv("HOME", home)
	writeAntigravitySettings(t, home, `{}`)
	cli := []string{"--state-dir", state, "--format", "json"}
	runJSON(t, append(cli, "desktop", "quota-settings", "--reading", "on", "--clients", "antigravity")...)
	runJSON(t, append(cli, "desktop", "quota-statusline", "enable", "--client", "antigravity")...)
	// The command drops a capture that outlasts its 200ms budget and reports
	// nothing. This projection needs both captures committed, so it runs the
	// command's capture step without that budget and checks the outcome.
	root, err := installation.StateRoot(state)
	if err != nil {
		t.Fatal(err)
	}
	executable, _ := quotaExecutable()
	manager := usagehook.New(usagehook.Environment{Home: home, StateDir: root, Executable: executable})
	capture := func(payload string) {
		t.Helper()
		entry := quota.BeginAntigravityStatusLineCapture(home)
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		out, err := quota.CaptureAntigravityStatusLine(ctx, root, entry, []byte(payload), manager.AntigravityCaptureManaged, nil)
		if err != nil || out != quota.WriteCommitted {
			t.Fatalf("capture outcome %d, want %d: %v", out, quota.WriteCommitted, err)
		}
	}
	capture(`{"email":"fixture.owner@example.invalid","quota":{"first":{"remaining_fraction":0.6},"second":{"remaining_fraction":0.7}}}`)
	core, err := store.Open(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := core.DB.ExecContext(t.Context(), `UPDATE quota_envelopes_v2
		SET credits_observed_at=?, credits_account_evidence=1 WHERE client='antigravity'`,
		time.Now().UTC().Format(time.RFC3339Nano))
	if err := errors.Join(writeErr, core.Close()); err != nil {
		t.Fatal(err)
	}
	assertCredits := func(wantWindows int) {
		t.Helper()
		data := runJSON(t, append(cli, "quota")...)
		card := data["clients"].([]any)[0].(map[string]any)
		if data["projection"] == nil || len(card["windows"].([]any)) != wantWindows || card["quota_context"] != nil ||
			card["credits_reported"] != true || card["credits_source"] != "antigravity_credits" {
			t.Fatalf("expected %d ordinary windows and reported Credits: %+v", wantWindows, data)
		}
	}
	assertCredits(2)
	capture(`{"email":"fixture.owner@example.invalid","quota":{"first":{"disabled":true},"second":{"disabled":true}}}`)
	assertCredits(0)
	var text bytes.Buffer
	if err := run([]string{"--state-dir", state, "quota"}, bytes.NewReader(nil), &text); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text.String(), "Credits: reported  (via antigravity_credits)") {
		t.Fatalf("Credits missing from text with no ordinary windows: %s", text.String())
	}
}
