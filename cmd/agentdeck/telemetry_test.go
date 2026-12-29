package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/telemetry"
)

func telemetryState(t *testing.T) (string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	return filepath.Join(t.TempDir(), "state"), home
}

func runTelemetry(t *testing.T, state string, args ...string) (string, string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := execute(append([]string{"--state-dir", state}, args...), bytes.NewReader(nil), &stdout, &stderr)
	return stdout.String(), stderr.String(), code
}

func decodeEnvelope(t *testing.T, raw string) map[string]any {
	t.Helper()
	var envelope map[string]any
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
		t.Fatalf("decode %q: %v", raw, err)
	}
	return envelope
}

func writeCodexConfigFile(t *testing.T, home, content string) string {
	t.Helper()
	path := filepath.Join(home, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTelemetryStatusUsesSpecimenFieldsAndKeepsUnknowns(t *testing.T) {
	state, _ := telemetryState(t)
	stdout, stderr, code := runTelemetry(t, state, "--format", "json", "telemetry", "status")
	if code != 0 || stderr != "" {
		t.Fatalf("status exit %d stderr %q", code, stderr)
	}
	envelope := decodeEnvelope(t, stdout)
	data := envelope["data"].(map[string]any)
	if envelope["command"] != "telemetry.status" || data["receiver"] != "disabled" || data["listener"] != "stopped" || data["engine_mode"] != "none" ||
		data["metering"] != "disabled" || data["producer_configured"] != "unknown" || data["last_received_at"] != nil ||
		data["reception"] != "unknown" || data["historical_coverage"] != "unknown" || data["codex_memories"] != "unknown" || data["codex_exporter"] != "unknown" {
		t.Fatalf("default status = %v", data)
	}
	if _, err := os.Stat(state); err == nil {
		t.Fatal("status created state")
	}
	runTelemetry(t, state, "telemetry", "enable")
	text, _, _ := runTelemetry(t, state, "telemetry", "status")
	for _, want := range []string{"Receiver: enabled", "Producer configuration: unknown", "Codex Memories: unknown", "Codex exporter: unknown",
		"Reception: waiting for first verified event", "Connection: unknown (independent HTTP requests)", "Metering: capture_only",
		"Reason: no verified producer event received yet", "Historical coverage: unknown"} {
		if !strings.Contains(text, want) {
			t.Fatalf("status text missing %q:\n%s", want, text)
		}
	}
	token, _ := telemetry.ReadToken(state)
	if strings.Contains(text, token) {
		t.Fatal("status leaked the local token")
	}
}

func TestTelemetryStatusFollowsTheMemoriesLinkage(t *testing.T) {
	state, home := telemetryState(t)
	writeCodexConfigFile(t, home, "[features]\nmemories = true\n")
	stdout, _, code := runTelemetry(t, state, "--format", "json", "telemetry", "status")
	envelope := decodeEnvelope(t, stdout)
	warnings := envelope["warnings"].([]any)
	if code != 0 || len(warnings) != 1 || warnings[0] != telemetry.WarningMemoriesNotCounted || envelope["data"].(map[string]any)["codex_memories"] != "on" {
		t.Fatalf("memories on, collection off = %v", envelope)
	}
	text, _, _ := runTelemetry(t, state, "telemetry", "status")
	if !strings.Contains(text, "Warning: Codex Memories background usage is not counted.\nRun agentdeck telemetry enable --write-codex-config to count it.") {
		t.Fatalf("missing warning:\n%s", text)
	}
	writeCodexConfigFile(t, home, "[features]\nmemories = false\n")
	runTelemetry(t, state, "telemetry", "enable")
	text, _, _ = runTelemetry(t, state, "telemetry", "status")
	if !strings.Contains(text, "Listener: stopped (Codex Memories is off; collection is not needed)") || !strings.Contains(text, "Codex Memories: off") {
		t.Fatalf("memories off status:\n%s", text)
	}
}

func TestTelemetryEnableWritesCodexConfigOnlyWithConsent(t *testing.T) {
	state, home := telemetryState(t)
	original := "model = \"gpt-6-astra\"\n\n[features]\nmemories = true\n"
	path := writeCodexConfigFile(t, home, original)
	out, _, code := runTelemetry(t, state, "telemetry", "enable")
	if code != 0 || !strings.Contains(out, "Codex configuration was not changed") {
		t.Fatalf("plain enable = %d %q", code, out)
	}
	if now, _ := os.ReadFile(path); string(now) != original {
		t.Fatal("enable without consent changed Codex configuration")
	}
	out, _, code = runTelemetry(t, state, "telemetry", "enable", "--write-codex-config")
	if code != 0 || !strings.Contains(out, "Appended AgentDeck's [otel] block to ~/.codex/config.toml.\nRestart Codex for it to take effect.") {
		t.Fatalf("consented enable = %d %q", code, out)
	}
	written, _ := os.ReadFile(path)
	if !bytes.HasPrefix(written, []byte(original)) || !bytes.Contains(written, []byte("# BEGIN AgentDeck OTel (managed)")) {
		t.Fatalf("written config:\n%s", written)
	}
	out, _, code = runTelemetry(t, state, "--format", "json", "telemetry", "disable")
	data := decodeEnvelope(t, out)["data"].(map[string]any)
	if code != 0 || data["receiver"] != "disabled" || data["codex_config"] != "removed" {
		t.Fatalf("disable = %d %v", code, data)
	}
	if now, _ := os.ReadFile(path); string(now) != original {
		t.Fatalf("disable did not restore the original bytes:\n%s", now)
	}
}

func TestTelemetryCodexConfigFailuresChangeNothing(t *testing.T) {
	state, home := telemetryState(t)
	other := "[otel]\nexporter = { otlp-http = { endpoint = \"https://collector.example/v1/logs\" } }\n"
	path := writeCodexConfigFile(t, home, other)
	stdout, stderr, code := runTelemetry(t, state, "telemetry", "enable", "--write-codex-config")
	if code != 1 || stdout != "" || !strings.HasPrefix(stderr, "codex_otel_conflict: ~/.codex/config.toml already has an [otel] section.\nNothing was changed.") {
		t.Fatalf("conflict = %d %q %q", code, stdout, stderr)
	}
	stdout, stderr, _ = runTelemetry(t, state, "--format", "json", "telemetry", "enable", "--write-codex-config")
	envelope := decodeEnvelope(t, stderr)
	if stdout != "" || envelope["data"] != nil || envelope["error"].(map[string]any)["code"] != "codex_otel_conflict" {
		t.Fatalf("conflict JSON = %q %v", stdout, envelope)
	}
	if config, _ := telemetry.LoadConfig(state); config.Enabled {
		t.Fatal("a refused Codex write still enabled the receiver")
	}
	if now, _ := os.ReadFile(path); string(now) != other {
		t.Fatal("conflict changed Codex configuration")
	}
	// Restore incomplete: the managed block was edited after it was written.
	writeCodexConfigFile(t, home, "[features]\nmemories = true\n")
	runTelemetry(t, state, "telemetry", "enable", "--write-codex-config")
	edited, _ := os.ReadFile(path)
	edited = bytes.Replace(edited, []byte("log_user_prompt = false"), []byte("log_user_prompt = true"), 1)
	_ = os.WriteFile(path, edited, 0o644)
	stdout, stderr, code = runTelemetry(t, state, "telemetry", "disable")
	if code != 0 || !strings.Contains(stdout, "Receiver disabled.") || stderr != "codex_config_restore_incomplete: the [otel] block was changed elsewhere and was left untouched.\n" {
		t.Fatalf("restore incomplete = %d %q %q", code, stdout, stderr)
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(now, edited) {
		t.Fatal("incomplete restore changed the file")
	}
}

func TestTelemetryEnableFailureAfterCodexWriteLeavesNoUnmanagedBlock(t *testing.T) {
	state, home := telemetryState(t)
	original := "[features]\nmemories = true\n"
	path := writeCodexConfigFile(t, home, original)
	// The managed record cannot be written: nothing may change.
	recordPath := filepath.Join(telemetry.Dir(state), "codex-config.json")
	if err := os.MkdirAll(recordPath, 0o700); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := runTelemetry(t, state, "telemetry", "enable", "--write-codex-config")
	if code != 1 || stdout != "" || !strings.HasPrefix(stderr, "codex_config_write_failed: ~/.codex/config.toml could not be updated.\nNothing was changed.") {
		t.Fatalf("record failure = %d %q %q", code, stdout, stderr)
	}
	if now, _ := os.ReadFile(path); string(now) != original {
		t.Fatal("record failure changed Codex configuration")
	}
	if config, _ := telemetry.LoadConfig(state); config.Enabled {
		t.Fatal("record failure enabled the receiver")
	}
	if err := os.Remove(recordPath); err != nil {
		t.Fatal(err)
	}
	// The receiver preference cannot be saved: the written block is taken back.
	saveErr := errors.New("receiver preference not saved")
	saveTelemetryConfig = func(string, telemetry.Config) error { return saveErr }
	t.Cleanup(func() { saveTelemetryConfig = telemetry.SaveConfig })
	stdout, stderr, code = runTelemetry(t, state, "telemetry", "enable", "--write-codex-config")
	if code != 1 || stdout != "" || strings.Contains(stderr, "codex_config_write_failed") {
		t.Fatalf("save failure = %d %q %q", code, stdout, stderr)
	}
	if now, _ := os.ReadFile(path); string(now) != original {
		t.Fatalf("save failure left the Codex block:\n%s", now)
	}
	// Retrying after the failure writes and later removes the block.
	saveTelemetryConfig = telemetry.SaveConfig
	if _, _, code := runTelemetry(t, state, "telemetry", "enable", "--write-codex-config"); code != 0 {
		t.Fatalf("retry = %d", code)
	}
	out, _, _ := runTelemetry(t, state, "--format", "json", "telemetry", "disable")
	if data := decodeEnvelope(t, out)["data"].(map[string]any); data["codex_config"] != "removed" {
		t.Fatalf("disable after retry = %v", data)
	}
	if now, _ := os.ReadFile(path); string(now) != original {
		t.Fatal("disable after retry did not restore the original bytes")
	}
}

func TestTelemetryEnableReportsABlockThatCouldNotBeTakenBack(t *testing.T) {
	state, home := telemetryState(t)
	path := writeCodexConfigFile(t, home, "[features]\nmemories = true\n")
	t.Cleanup(func() { saveTelemetryConfig = telemetry.SaveConfig })
	saveTelemetryConfig = func(string, telemetry.Config) error {
		// The block is edited before the rollback, so it must stay.
		edited, _ := os.ReadFile(path)
		_ = os.WriteFile(path, bytes.Replace(edited, []byte("log_user_prompt = false"), []byte("log_user_prompt = true"), 1), 0o644)
		return errors.New("receiver preference not saved")
	}
	stdout, stderr, code := runTelemetry(t, state, "telemetry", "enable", "--write-codex-config")
	if code != 1 || stdout != "" || strings.Contains(stderr, "Nothing was changed") ||
		!strings.HasPrefix(stderr, "codex_config_write_failed: ~/.codex/config.toml was updated, but the receiver was not enabled") {
		t.Fatalf("block remains = %d %q %q", code, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(telemetry.Dir(state), "codex-config.json")); err != nil {
		t.Fatalf("managed record was not kept: %v", err)
	}
}

func TestTelemetryConfigPreviewRedactsTokenUnlessRevealed(t *testing.T) {
	state, _ := telemetryState(t)
	runTelemetry(t, state, "telemetry", "enable")
	token, _ := telemetry.ReadToken(state)
	redacted, _, code := runTelemetry(t, state, "telemetry", "config-preview")
	if code != 0 || strings.Contains(redacted, token) || !strings.Contains(redacted, "Codex config was not changed") || !strings.Contains(redacted, "[otel]") ||
		!strings.Contains(redacted, `protocol = "json"`) || !strings.Contains(redacted, telemetry.TokenHeader) {
		t.Fatalf("redacted preview = %q", redacted)
	}
	revealed, _, _ := runTelemetry(t, state, "--format", "json", "telemetry", "config-preview", "--reveal-local-token")
	data := decodeEnvelope(t, revealed)["data"].(map[string]any)
	if data["applied"] != false || data["token_shown"] != true || !strings.Contains(data["snippet"].(string), token) {
		t.Fatalf("revealed preview = %v", data)
	}
}

const importFixture = `{"resourceLogs":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"codex_exec"}},{"key":"service.version","value":{"stringValue":"0.165.0"}}]},"scopeLogs":[{"logRecords":[{"timeUnixNano":"1793272990000000000","eventName":"event otel/src/events/session_telemetry.rs:1132","body":{"stringValue":"PRIVATE BODY"},"attributes":[{"key":"event.name","value":{"stringValue":"codex.sse_event"}},{"key":"event.kind","value":{"stringValue":"response.completed"}},{"key":"conversation.id","value":{"stringValue":"bg-cli-1"}},{"key":"originator","value":{"stringValue":"codex_exec"}},{"key":"model","value":{"stringValue":"gpt-5.6-terra"}},{"key":"input_token_count","value":{"intValue":"1021"}},{"key":"output_token_count","value":{"intValue":"13"}}]}]}]}]}`

func TestTelemetryImportNamesObservationsByCount(t *testing.T) {
	var export struct {
		ResourceLogs []json.RawMessage `json:"resourceLogs"`
	}
	if err := json.Unmarshal([]byte(importFixture), &export); err != nil {
		t.Fatal(err)
	}
	second := strings.NewReplacer("bg-cli-1", "bg-cli-2", "1793272990000000000", "1793272991000000000")
	export.ResourceLogs = append(export.ResourceLogs, json.RawMessage(second.Replace(string(export.ResourceLogs[0]))))
	for _, tc := range []struct {
		name  string
		count int
		line  string
	}{
		{"single", 1, "Imported 1 observation (0 already present)."},
		{"multiple", 2, "Imported 2 observations (0 already present)."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state, _ := telemetryState(t)
			file := filepath.Join(t.TempDir(), "otel.json")
			sample := export
			sample.ResourceLogs = sample.ResourceLogs[:tc.count]
			if err := os.WriteFile(file, mustJSON(t, sample), 0o600); err != nil {
				t.Fatal(err)
			}
			stdout, stderr, code := runTelemetry(t, state, "telemetry", "import", file)
			line, _, _ := strings.Cut(stdout, "\n")
			if code != 0 || line != tc.line {
				t.Fatalf("import = %d, line %q, stderr %q; want %q", code, line, stderr, tc.line)
			}
		})
	}
}

func TestTelemetryImportIsPartialWhilePendingAndRepeatsAsNoOp(t *testing.T) {
	state, _ := telemetryState(t)
	file := filepath.Join(t.TempDir(), "otel.json")
	if err := os.WriteFile(file, []byte(importFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, _, code := runTelemetry(t, state, "--format", "json", "telemetry", "import", file)
	envelope := decodeEnvelope(t, stdout)
	data := envelope["data"].(map[string]any)
	if code != 0 || envelope["partial"] != true || data["inserted"] != float64(1) || data["pending"] != float64(1) || len(envelope["warnings"].([]any)) != 1 {
		t.Fatalf("first import = %v", envelope)
	}
	repeat, _, code := runTelemetry(t, state, "telemetry", "import", file)
	if code != 0 || !strings.Contains(repeat, "No new observations (1 already imported)") {
		t.Fatalf("repeat import = %q", repeat)
	}
	bad := filepath.Join(t.TempDir(), "cpa.csv")
	_ = os.WriteFile(bad, []byte("time,model,input\n"), 0o600)
	if _, stderr, code := runTelemetry(t, state, "telemetry", "import", bad); code != 1 || stderr == "" {
		t.Fatalf("unsupported import exit %d stderr %q", code, stderr)
	}
	database, _ := os.ReadFile(filepath.Join(state, "agentdeck.sqlite3"))
	if bytes.Contains(database, []byte("PRIVATE BODY")) {
		t.Fatal("import stored a log body")
	}
}

func TestBackgroundSessionIsVisibleThroughSessionCommands(t *testing.T) {
	state, _ := telemetryState(t)
	ctx := context.Background()
	core, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	records, err := telemetry.Decode([]byte(importFixture))
	if err != nil {
		t.Fatal(err)
	}
	received := time.Now().Add(-time.Hour)
	if _, err := telemetry.Import(ctx, core, records, received); err != nil {
		t.Fatal(err)
	}
	if _, err := core.DB.Exec(`INSERT INTO inventory_runs(inventory_id, epoch, captured_at, source_count, state) VALUES('inv', 1, ?, 0, 'complete')`, time.Now().Add(-30*time.Minute).UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	index, err := store.OpenSessions(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := telemetry.SettleAndProject(ctx, core, index, time.Now(), nil); err != nil || !changed {
		t.Fatalf("settle = %v %v", changed, err)
	}
	index.Close()
	core.Close()
	listed, _, code := runTelemetry(t, state, "--format", "json", "session", "list")
	if code != 0 || !strings.Contains(listed, `"session_id":"bg-cli-1"`) || !strings.Contains(listed, `"source_path":"otel:codex/bg-cli-1"`) {
		t.Fatalf("session list = %d %s", code, listed)
	}
	shown, stderr, code := runTelemetry(t, state, "session", "show", "bg-cli-1")
	if code != 0 || strings.Contains(shown+stderr, "session scan") || strings.Contains(shown, "otel:codex") {
		t.Fatalf("session show = %d %q %q", code, shown, stderr)
	}
	shownJSON, _, code := runTelemetry(t, state, "--format", "json", "session", "show", "bg-cli-1", "--activity")
	if code != 0 || !strings.Contains(shownJSON, `"source_path":"otel:codex/bg-cli-1"`) {
		t.Fatalf("session show JSON = %d %s", code, shownJSON)
	}
	// The session index can be rebuilt: the projection is regenerated.
	if _, _, code := runTelemetry(t, state, "session", "rebuild"); code != 0 {
		t.Fatal("session rebuild failed")
	}
	if relisted, _, _ := runTelemetry(t, state, "--format", "json", "session", "list"); !strings.Contains(relisted, `"session_id":"bg-cli-1"`) {
		t.Fatalf("rebuild lost the projection: %s", relisted)
	}
}

func TestTelemetryImportConflictRetainsUsageAndRestoresSessionIndex(t *testing.T) {
	state, _ := telemetryState(t)
	ctx := context.Background()
	core, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	records, err := telemetry.Decode([]byte(importFixture))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := telemetry.Import(ctx, core, records, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := core.DB.Exec(`INSERT INTO inventory_runs(inventory_id, epoch, captured_at, source_count, state) VALUES('inv', 1, ?, 0, 'complete')`, time.Now().Add(-30*time.Minute).UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	index, err := store.OpenSessions(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := telemetry.SettleAndProject(ctx, core, index, time.Now(), nil); err != nil || !changed {
		t.Fatalf("settle = %v %v", changed, err)
	}
	index.Close()
	core.Close()
	if listed, _, _ := runTelemetry(t, state, "--format", "json", "session", "list"); !strings.Contains(listed, `"session_id":"bg-cli-1"`) {
		t.Fatalf("background session not projected: %s", listed)
	}
	// Simulate interruption between the durable contribution and projection.
	const path = "otel:codex/bg-cli-1"
	index, err = store.OpenSessions(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	for _, table := range []string{"session_metadata", "session_sources"} {
		res, err := index.DB.Exec("DELETE FROM "+table+" WHERE source_path=?", path)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			t.Fatalf("remove %s: %d %v", table, n, err)
		}
	}
	// A conflicting delivery alone cannot displace the counted observation
	// or remove its projection.
	file := filepath.Join(t.TempDir(), "conflict.json")
	if err := os.WriteFile(file, []byte(strings.Replace(importFixture, `"intValue":"13"`, `"intValue":"14"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if stdout, _, code := runTelemetry(t, state, "--format", "json", "telemetry", "import", file); code != 0 || decodeEnvelope(t, stdout)["data"].(map[string]any)["conflict"] == float64(0) {
		t.Fatalf("conflicting import = %d %s", code, stdout)
	}
	var count int
	if err := index.DB.QueryRow(`SELECT count(*) FROM session_metadata JOIN session_sources USING(source_path)
	WHERE source_path=? AND client='codex' AND session_id='bg-cli-1'`, path).Scan(&count); err != nil || count != 1 {
		t.Fatalf("restored OTel projection = %d: %v", count, err)
	}
	core, err = store.OpenReadOnly(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	if err := core.DB.QueryRow(`SELECT count(*) FROM usage_events WHERE client='codex' AND session_id='bg-cli-1' AND source_path GLOB 'otel:*' AND input_tokens=1021 AND output_tokens=13`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("retained OTel contribution = %d: %v", count, err)
	}
	if listed, _, code := runTelemetry(t, state, "--format", "json", "session", "list"); code != 0 || strings.Count(listed, `"session_id":"bg-cli-1"`) != 1 {
		t.Fatalf("expected one retained session: %d %s", code, listed)
	}
}

func TestTelemetryListenerWaitsOutAHeldStateLock(t *testing.T) {
	state, _ := telemetryState(t)
	ctx := context.Background()
	core, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	core.Close()
	lock, err := store.AcquireLock(ctx, state, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	released := time.Now().Add(6 * time.Second)
	go func() {
		time.Sleep(time.Until(released))
		_ = lock.Release()
	}()
	database, err := openTelemetryStore(ctx, (&commandOptions{stateDir: state, format: "text"}).openStore)
	if err != nil {
		t.Fatalf("listener gave up while the state lock was held: %v", err)
	}
	database.Close()
	if time.Now().Before(released) {
		t.Fatal("store opened while the lock was still held")
	}
}

func TestTelemetryImportReportsIncompleteSourceIdentityAndRecovers(t *testing.T) {
	state, home := telemetryState(t)
	ctx := context.Background()
	core, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".codex", "sessions", "unreadable-copy.jsonl")
	writeCohortFile(t, path, "{}\n")
	for _, q := range []string{
		`INSERT INTO usage_source_files(client,source_kind,path,identity,size,cursor,prefix_hash) VALUES('codex','transcript','` + path + `','missing',0,0,'')`,
		`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset) VALUES('e','codex','parent','e','2026-10-01T00:00:00Z','gpt-5',10,1,'` + path + `',0)`,
	} {
		if _, err = core.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(t.TempDir(), "import.json")
	if err = os.WriteFile(file, []byte(importFixture), 0600); err != nil {
		t.Fatal(err)
	}
	core.Close()
	_, stderr, code := runTelemetry(t, state, "telemetry", "import", file)
	if code == 0 || !strings.Contains(stderr, "source identity preparation is incomplete") {
		t.Fatalf("import %d %q", code, stderr)
	}
	core, err = store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err = core.DB.QueryRow(`SELECT count(*) FROM telemetry_observations`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("receipt lost %d %v", n, err)
	}
	if _, err = core.DB.Exec(`DELETE FROM usage_events; DELETE FROM usage_source_files`); err != nil {
		t.Fatal(err)
	}
	core.Close()
	if _, stderr, code = runTelemetry(t, state, "telemetry", "import", file); code != 0 {
		t.Fatalf("recovery %d %q", code, stderr)
	}
}

func TestTelemetryImportAutomaticallyRefreshesBuiltinClassification(t *testing.T) {
	state, _ := telemetryState(t)
	ctx := context.Background()
	core, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	records, err := telemetry.Decode([]byte(importFixture))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = telemetry.Import(ctx, core, records, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err = core.AcceptInventory(ctx, "later", 1, nil, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err = core.FinishInventory(ctx, "later", "complete"); err != nil {
		t.Fatal(err)
	}
	core.Close()
	file := filepath.Join(t.TempDir(), "export.json")
	if err = os.WriteFile(file, []byte(importFixture), 0600); err != nil {
		t.Fatal(err)
	}
	for pass := 0; pass < 2; pass++ {
		if _, stderr, code := runTelemetry(t, state, "telemetry", "import", file); code != 0 {
			t.Fatalf("pass %d: %d %s", pass, code, stderr)
		}
		core, err = store.Open(ctx, state)
		if err != nil {
			t.Fatal(err)
		}
		var class, reason, rule string
		if err = core.DB.QueryRow(`SELECT automatic,reason_code,rule_version FROM session_origins WHERE session_id='bg-cli-1'`).Scan(&class, &reason, &rule); err != nil || class != "work" || reason != "default_work" || rule != "codex-otel-exec-work-v1" {
			t.Fatalf("%s %s %s %v", class, reason, rule, err)
		}
		if pass == 0 {
			if _, err = core.DB.Exec(`UPDATE session_origins SET automatic='auxiliary',reason_code='maintenance_origin',rule_version='codex-otel-background-v1',input_token='old'`); err != nil {
				t.Fatal(err)
			}
		}
		core.Close()
	}
}

// TestI3EntryImport runs the CLI import entry while source identities are
// pending: the records are stored, the single settlement keeps every counted
// column of an earlier OTel contribution, the stored session is projected,
// and nothing new is counted. The next import, with identities ready, stores
// nothing twice.
func TestI3EntryImport(t *testing.T) {
	state, home := telemetryState(t)
	ctx := context.Background()
	core, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	const counted = "019a1234-abcd-7000-8000-0000000000e1"
	path := filepath.Join(home, ".codex", "sessions", "unreadable-copy.jsonl")
	writeCohortFile(t, path, "{}\n")
	for _, q := range []string{
		`INSERT INTO inventory_runs(inventory_id,epoch,captured_at,source_count,state) VALUES('inv0',1,'2026-10-02T00:00:00Z',0,'complete')`,
		`INSERT INTO telemetry_observations(observation_key,source,producer,producer_version,originator,event_name,event_kind,transport,record_at,observed_at,received_at,model,response_id,request_id,attempt_id,thread_id,source_class,input_tokens,cached_tokens,output_tokens,cache_write_tokens,metered,support_entry,state,reason)
 VALUES('K1','import','codex_exec','0.169.0','codex_exec','codex.sse_event','response.completed','sse','2026-10-01T01:02:03Z','','2026-10-01T01:02:03Z','gpt-5','r1','','','` + counted + `','',13,3,7,2,1,'s','pending','ownership_not_settled')`,
	} {
		if _, err = core.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := core.SettleTelemetry(ctx, time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC), time.Minute); err != nil || got.Owned != 1 {
		t.Fatalf("fixture settlement %+v %v", got, err)
	}
	for _, q := range []string{
		`INSERT INTO usage_source_files(client,source_kind,path,identity,size,cursor,prefix_hash) VALUES('codex','transcript','` + path + `','missing',0,0,'')`,
		`INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset) VALUES('e','codex','parent','e','2026-10-01T00:00:00Z','gpt-5',10,1,'` + path + `',0)`,
	} {
		if _, err = core.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	core.Close()
	file := filepath.Join(t.TempDir(), "import.json")
	if err = os.WriteFile(file, []byte(importFixture), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(step string, observations int) {
		t.Helper()
		core, err := store.Open(ctx, state)
		if err != nil {
			t.Fatal(err)
		}
		defer core.Close()
		var n, kept, links int
		if err := core.DB.QueryRow(`SELECT (SELECT count(*) FROM telemetry_observations),
		  (SELECT count(*) FROM usage_events WHERE event_key='otel:K1' AND client='codex' AND session_id=? AND input_tokens=13 AND cached_input_tokens=3 AND output_tokens=7
		    AND cache_read_tokens=0 AND cache_creation_tokens=0 AND cache_write_tokens=2 AND cache_write_5m_tokens=0 AND cache_write_1h_tokens=0),
		  (SELECT count(*) FROM telemetry_contributions)`, counted).Scan(&n, &kept, &links); err != nil {
			t.Fatal(err)
		}
		if n != observations || kept != 1 || links != 1 {
			t.Fatalf("%s: observations=%d kept=%d links=%d", step, n, kept, links)
		}
		if got := countRows(t, core, `SELECT count(*) FROM telemetry_observations WHERE thread_id='bg-cli-1' AND state='pending'`); got != 1 {
			t.Fatalf("%s: imported observation pending=%d", step, got)
		}
		index, err := store.OpenSessions(ctx, state)
		if err != nil {
			t.Fatal(err)
		}
		defer index.Close()
		if got := countRows(t, index, `SELECT count(*) FROM session_metadata WHERE client='codex' AND session_id=? AND substr(source_path,1,5)='otel:'`, counted); got != 1 {
			t.Fatalf("%s: counted session projected %d times", step, got)
		}
	}
	runImport := func(step string) (string, error) {
		t.Helper()
		var stdout bytes.Buffer
		command := newRootCommand(bytes.NewReader(nil), &stdout)
		command.SetArgs([]string{"--state-dir", state, "telemetry", "import", file})
		observed := &i3ImportPhaseContext{Context: ctx}
		err := command.ExecuteContext(observed)
		want := []string{"prepare", "settle", "project"}
		if !slices.Equal(observed.phases, want) {
			t.Errorf("%s import phases = %v, want %v", step, observed.phases, want)
		} else {
			t.Logf("%s import phases = %v", step, observed.phases)
		}
		return stdout.String(), err
	}
	if _, err := runImport("pending"); !errors.Is(err, store.ErrTelemetrySourceIdentityPending) ||
		!strings.Contains(err.Error(), "source identity preparation is incomplete") {
		t.Fatalf("pending import: %v", err)
	}
	check("pending", 2)
	core, err = store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = core.DB.Exec(`DELETE FROM usage_events WHERE event_key='e'; DELETE FROM usage_source_files WHERE path=?`, path); err != nil {
		t.Fatal(err)
	}
	core.Close()
	stdout, err := runImport("recovered")
	if err != nil || !strings.Contains(stdout, "No new observations (1 already imported)") {
		t.Fatalf("recovered import: %v, stdout %q", err, stdout)
	}
	check("recovered", 2)
}

type i3ImportPhaseContext struct {
	context.Context
	phases []string
}

// Each phase checks the command context while acquiring a SQL connection:
// the preparation's upper-bound query, the settlement writer reservation,
// and the session projection transaction. Statements on an acquired
// connection and calls from opening the stores do not count.
func (c *i3ImportPhaseContext) Done() <-chan struct{} {
	var stack [24]uintptr
	frames := runtime.CallersFrames(stack[:runtime.Callers(2, stack[:])])
	frame, more := frames.Next()
	if frame.Function == "database/sql.(*DB).conn" {
		const pkg = "github.com/kitdine/agent-deck/internal/"
		for more {
			frame, more = frames.Next()
			switch frame.Function {
			case pkg + "store.(*Store).LastUnassessedSourcePath":
				c.phases = append(c.phases, "prepare")
			case pkg + "store.beginTelemetrySettlement":
				c.phases = append(c.phases, "settle")
			case pkg + "session.ProjectTelemetrySessions":
				c.phases = append(c.phases, "project")
			}
		}
	}
	return c.Context.Done()
}

func countRows(t *testing.T, db *store.Store, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.DB.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
