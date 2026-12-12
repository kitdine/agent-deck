package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/credentialvault"
	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/installation"
	"github.com/kitdine/agent-deck/internal/output"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/scanruntime"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
	"github.com/kitdine/agent-deck/internal/usagehook"
	"golang.org/x/sys/unix"
)

func TestIsolatedEndToEndFlow(t *testing.T) {
	// Keep the command contract's historical fixture while putting the
	// synthetic selection, managed run and event on one UTC timeline.
	useUTCDisplayClock(t)
	previousProcesses, previousClock, previousDesktopClock := runClientProcesses, runClientNow, desktopNow
	runClientProcesses = func(string) ([]int, error) { return nil, nil }
	fixtureClock := time.Date(2026, 7, 14, 0, 0, 0, 0, time.UTC)
	runClientNow = func() time.Time { return fixtureClock }
	desktopNow = func() time.Time { return time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC) }
	t.Cleanup(func() {
		runClientProcesses, runClientNow, desktopNow = previousProcesses, previousClock, previousDesktopClock
	})
	fixture := loadGUIContract(t)
	observed := make(map[string]guiCommandContract, len(fixture.Contracts))
	root := t.TempDir()
	state, restoredState := filepath.Join(root, "state"), filepath.Join(root, "restored")
	waitForDetachedScanCleanup(t, state)
	home, bin := filepath.Join(root, "home"), filepath.Join(root, "bin")
	if err := os.MkdirAll(filepath.Join(home, ".codex", "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(home, ".codex", "config.toml")
	if err := os.WriteFile(config, []byte("model = 'synthetic'\n[mcp_servers.synthetic]\ncommand = 'synthetic'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(home, ".codex", "sessions", "run.jsonl")
	script := "#!/bin/sh\nmkdir -p \"$(dirname \"$AGENTDECK_PHASE7_LOG\")\"\nprintf '%s\\n' " +
		"'{\"timestamp\":\"2026-07-14T00:00:00Z\",\"type\":\"session_meta\",\"payload\":{\"session_id\":\"phase7-run\"}}' " +
		"'{\"type\":\"turn_context\",\"payload\":{\"turn_id\":\"phase7-turn\",\"model\":\"gpt-5.4\"}}' " +
		"'{\"timestamp\":\"2026-07-14T00:00:00Z\",\"type\":\"event_msg\",\"payload\":{\"type\":\"user_message\",\"message\":\"implement phase7\"}}' " +
		"'{\"timestamp\":\"2026-07-14T00:00:00.500Z\",\"type\":\"response_item\",\"payload\":{\"item\":{\"type\":\"mcp_tool_call\",\"call_id\":\"phase7-mcp\",\"name\":\"explore\",\"server\":\"codegraph\"}}}' " +
		"'{\"timestamp\":\"2026-07-14T00:00:01Z\",\"type\":\"event_msg\",\"payload\":{\"type\":\"token_count\",\"info\":{\"last_token_usage\":{\"input_tokens\":10,\"cached_input_tokens\":0,\"output_tokens\":2}}}}' " +
		"'{\"type\":\"visible_user_prompt\",\"session_id\":\"phase7-run\",\"payload\":{\"text\":\"phase7 visible prompt\"}}' > \"$AGENTDECK_PHASE7_LOG\"\n"

	for _, client := range []string{"codex", "claude"} {
		clientScript := script
		if client == "claude" {
			// This stub exercises the Claude launcher envelope, not Codex
			// ingestion. Rewriting the same Codex source here invalidates the
			// earlier exact-run binding once ctime changes are honored.
			clientScript = "#!/bin/sh\nexit 0\n"
		}
		if err := os.WriteFile(filepath.Join(bin, client), []byte(clientScript), 0700); err != nil {
			t.Fatal(err)
		}
	}
	oldHome := userHomeDir
	oldPriceHTTPClient := usage.PriceHTTPClient
	userHomeDir = func() (string, error) { return home, nil }
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("AGENTDECK_PHASE7_LOG", log)
	t.Cleanup(func() {
		userHomeDir = oldHome
		usage.PriceHTTPClient = oldPriceHTTPClient
	})
	runStateJSON := func(stateDir, command, stdin string, args ...string) []byte {
		t.Helper()
		var stdout bytes.Buffer
		if err := run(append([]string{"--state-dir", stateDir, "--format", "json"}, args...), bytes.NewBufferString(stdin), &stdout); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		assertJSONEnvelope(t, stdout.Bytes(), command)
		contract := observed[command]
		contract.Success = jsonSchema(t, stdout.Bytes())
		observed[command] = contract
		return stdout.Bytes()
	}
	runJSON := func(command, stdin string, args ...string) []byte {
		t.Helper()
		return runStateJSON(state, command, stdin, args...)
	}
	runJSON("state.migrate", "", "state", "migrate")
	runJSON("provider.add", "phase7-e2e-secret\n", "provider", "add", "phase7", "--endpoint", "https://example.invalid", "--clients", "codex")
	runJSON("provider.add", "disposable-secret\n", "provider", "add", "disposable", "--endpoint", "https://example.invalid", "--clients", "codex")
	runJSON("provider.remove", "", "provider", "remove", "disposable")
	// Set the wrapper before the definition reads so their captured schemas
	// carry the additive wrapper_url field; the route fields on a selection
	// are captured by the second provider.status call after the switches.
	runJSON("provider.set-wrapper", "", "provider", "set-wrapper", "phase7", "--url", "https://wrapper.invalid")
	providerList := runJSON("provider.list", "", "provider", "list")
	assertProviderDefinitionsExcludeCredentialMetadata(t, providerList)
	providerStatus := runJSON("provider.status", "", "provider", "status")
	assertProviderDefinitionsExcludeCredentialMetadata(t, providerStatus)
	providerShow := runJSON("provider.show", "", "provider", "show", "phase7")
	assertProviderDefinitionsExcludeCredentialMetadata(t, providerShow)
	runJSON("credential.list", "", "credential", "list")
	runJSON("credential.show", "", "credential", "show", "phase7")
	runJSON("credential.update", "phase7-e2e-secret\n", "credential", "update", "phase7", "--rotate")
	runJSON("credential.add", "temporary-secret\n", "credential", "add", "phase7", "--credential", "temporary", "--endpoint", "https://example.invalid", "--clients", "codex")
	runJSON("credential.remove", "", "credential", "remove", "phase7", "--credential", "temporary")
	runJSON("provider.update", "", "provider", "update", "phase7", "--multiplier", "1")
	pendingStore, err := store.Open(context.Background(), state)
	if err != nil {
		t.Fatal(err)
	}
	if err = pendingStore.CreateOperation(context.Background(), store.Operation{ID: "phase7-contract-pending", Kind: "provider.use", State: "prepared", Client: "codex"}); err != nil {
		pendingStore.Close()
		t.Fatal(err)
	}
	if err = pendingStore.Close(); err != nil {
		t.Fatal(err)
	}
	runJSON("provider.recover", "", "provider", "recover")
	runJSON("provider.use", "", "provider", "use", "phase7", "--via")
	claudeConfig := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(claudeConfig), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudeConfig, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	runJSON("provider.add", "phase7-claude-secret\n", "provider", "add", "phase7-claude", "--endpoint", "https://example.invalid", "--clients", "claude")
	runJSON("provider.use", "", "provider", "use", "phase7-claude")
	runJSON("provider.current", "", "provider", "current")
	// Re-read status after both switches so the captured schema covers an
	// active selection, including the route fields a selection carries.
	assertProviderDefinitionsExcludeCredentialMetadata(t, runJSON("provider.status", "", "provider", "status"))
	fixtureStore, err := store.Open(context.Background(), state)
	if err != nil {
		t.Fatal(err)
	}
	// The preceding commands exercise the real selection wire contract.
	// Align their synthetic history before asserting historical attribution.
	_, err = fixtureStore.DB.Exec(`UPDATE provider_selections SET selected_at=? WHERE client='codex'`, fixtureClock.Add(-time.Second).Format(time.RFC3339Nano))
	if closeErr := fixtureStore.Close(); err != nil || closeErr != nil {
		t.Fatalf("fixture selection timeline: %v %v", err, closeErr)
	}
	runResult := runJSON("run.codex", "", "run", "codex", "--", "phase7")
	var runEnvelope struct {
		Data struct {
			Exact       bool   `json:"exact"`
			Attribution string `json:"attribution"`
		} `json:"data"`
	}
	if err := json.Unmarshal(runResult, &runEnvelope); err != nil || !runEnvelope.Data.Exact || runEnvelope.Data.Attribution != "exact" {
		t.Fatalf("exact run = %#v, %v", runEnvelope.Data, err)
	}
	runJSON("run.claude", "", "run", "claude", "--", "phase7")
	seedAntigravityObservation(t, home, "phase7-native")
	acpInstance, acpSentinels := seedAntigravityACPObservation(t, home, "phase7-acp")
	noNativeExecution := stubAntigravityExecutable(t)
	scanOut := runJSON("scan", "", "scan")
	usageScanOut := runJSON("usage.scan", "", "usage", "scan")
	usageSummaryOut := runJSON("usage.summary", "", "usage", "summary")
	usageStatsOut := runJSON("usage.stats", "", "usage", "stats", "--from", "2026-07-14", "--to", "2026-07-20")
	assertPhase7Stats(t, "unfiltered", usageStatsOut)
	usageSignalsOut := runJSON("usage.signals", "", "usage", "signals", "--period", "all", "--sub")
	providerStats := runJSON("usage.stats", "", "usage", "stats", "--from", "2026-07-14", "--to", "2026-07-20", "--provider", "phase7")
	filtered := assertPhase7Stats(t, "--provider phase7", providerStats)
	if len(filtered.Providers) != 1 || filtered.Providers[0].Name != "phase7" || filtered.Providers[0].Client != "codex" {
		t.Fatalf("provider-filtered stats providers = %+v", filtered.Providers)
	}
	usageSessionsOut := runJSON("usage.sessions", "", "usage", "sessions")
	if !bytes.Contains(usageSessionsOut, []byte("phase7-acp")) {
		t.Fatalf("usage sessions omitted ACP session: %s", usageSessionsOut)
	}
	usageDiagnoseOut := runJSON("usage.diagnose", "", "usage", "diagnose")
	usage.PriceHTTPClient = func() *http.Client {
		return &http.Client{Transport: contractRoundTrip(func(request *http.Request) (*http.Response, error) {
			if request.URL.String() != usage.ModelsDevURL {
				return nil, fmt.Errorf("unexpected URL %s", request.URL)
			}
			body := validModelsDevFixture(t, `{"openai":{"models":{"gpt-5.4":{"cost":{"input":2.5,"output":15,"cache_read":0.25}}}},"anthropic":{"models":{"claude-haiku-4-5":{"cost":{"input":1,"output":5,"cache_read":0.1,"cache_write":1.25}}}}}`)
			return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
		})}
	}
	runJSON("price.update", "", "price", "update")
	overridePath := filepath.Join(root, "official-overrides.json")
	if err := os.WriteFile(overridePath, []byte(`[{"model":"gpt-5.4","provider":"openai","source_url":"https://example.invalid/pricing","effective_from":"2026-07-14T00:00:00Z","prices":{"output":"9"}}]`), 0600); err != nil {
		t.Fatal(err)
	}
	runJSON("price.override", "", "price", "override", "--file", overridePath)
	runJSON("price.history", "", "price", "history")
	runJSON("price.status", "", "price", "status")
	// The bundled tariffs have validity boundaries; freeze the projection date
	// so the wire contract does not change as those tariffs expire.
	runJSON("price.list", "", "price", "list", "--at", "2026-11-27T12:00:00Z")
	sessionScanOut := runJSON("session.scan", "", "session", "scan")
	sessionListOut := runJSON("session.list", "", "session", "list")
	if !bytes.Contains(sessionListOut, []byte("phase7-acp")) {
		t.Fatalf("session list omitted ACP session: %s", sessionListOut)
	}
	runJSON("session.show", "", "session", "show", "phase7-run")
	search := runJSON("session.search", "", "session", "search", "phase7")
	runJSON("session.classify", "", "session", "classify", "phase7-run")
	runJSON("session.classify.list", "", "session", "classify", "list")
	runJSON("session.scope.get", "", "session", "scope", "get")
	waitForScanCheckpoint(t, state)
	runJSON("session.scope.set", "", "session", "scope", "set", "work")
	runJSON("session.origin_source.status", "", "session", "origin-source", "status")
	runJSON("session.origin_source.set", "", "session", "origin-source", "set", "claude-mem", "--data-dir", filepath.Join(t.TempDir(), "claude-mem"))
	waitForScanCheckpoint(t, state)
	runJSON("session.origin_source.disable", "", "session", "origin-source", "disable", "claude-mem")
	releaseScan, err := scanruntime.AcquireMaintenance(context.Background(), state, 5*time.Second)
	if err != nil {
		t.Fatalf("wait for complete scan round before desktop snapshot: %v", err)
	}
	if err = releaseScan(); err != nil {
		t.Fatalf("release scan maintenance boundary: %v", err)
	}
	snapshot := runJSON("desktop.snapshot", "", "desktop", "snapshot", "--wire-version", "1", "--recent-limit", "5")
	if !bytes.Contains(snapshot, []byte(`"client":"antigravity"`)) {
		t.Fatal("desktop contract omitted the Antigravity scope")
	}
	agyScope := runJSON("desktop.session-scope", "", "desktop", "session-scope", "--client", "antigravity", "--scope", "work", "--period", "30d", "--as-of", "2026-11-20T12:00:00Z")
	if !bytes.Contains(agyScope, []byte(`"selection":{"scope":"work","client":"antigravity","period":"30d"}`)) {
		t.Fatalf("native single-scope contract = %s", agyScope)
	}
	if !bytes.Contains(search, []byte("phase7 visible prompt")) {
		t.Fatalf("session search did not return approved synthetic content: %s", search)
	}
	runJSON("extension.scan", "", "extension", "scan")
	extensions := runJSON("extension.list", "", "extension", "list")
	var extensionEnvelope struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(extensions, &extensionEnvelope); err != nil || len(extensionEnvelope.Data) == 0 {
		t.Fatalf("extensions = %#v, %v", extensionEnvelope, err)
	}
	const extensionID = "codex:mcp:user:synthetic"
	const nativeExtensionID = "antigravity:mcp:user:native-fixture"
	nativeInventory := runJSON("extension.list", "", "extension", "list", "--client", "antigravity", "--kind", "mcp")
	if !bytes.Contains(nativeInventory, []byte(nativeExtensionID)) {
		t.Fatal("native extension missing from filtered inventory")
	}
	if bytes.Contains(nativeInventory, []byte("acp-ignored")) {
		t.Fatalf("ACP extension was not excluded from inventory: %s", nativeInventory)
	}
	nativeExtension := runJSON("extension.show", "", "extension", "show", nativeExtensionID)
	runJSON("extension.show", "", "extension", "show", extensionID)
	runJSON("extension.doctor", "", "extension", "doctor")
	runJSON("extension.adopt", "", "extension", "adopt", extensionID)
	runJSON("extension.release", "", "extension", "release", extensionID)
	archive := filepath.Join(state, "backups", "portable", "phase7.adb")
	backupCreateOut := runJSON("backup.create", "passphrase\n", "backup", "create", archive)
	backupListOut := runJSON("backup.list", "", "backup", "list")
	backupInspectOut := runJSON("backup.inspect", "passphrase\n", "backup", "inspect", archive)
	doctorOut := runJSON("doctor", "", "doctor", "--full")
	runJSON("version", "", "version")
	var restoredOutput bytes.Buffer
	if err := run([]string{"--state-dir", restoredState, "--format", "json", "backup", "restore", archive}, bytes.NewBufferString("passphrase\n"), &restoredOutput); err != nil {
		t.Fatal(err)
	}
	assertNonNullJSONEnvelope(t, restoredOutput.Bytes(), "backup.restore")
	restoreContract := observed["backup.restore"]
	restoreContract.Success = jsonSchema(t, restoredOutput.Bytes())
	observed["backup.restore"] = restoreContract
	restoredCredentials, err := store.OpenReadOnly(context.Background(), restoredState)
	if err != nil {
		t.Fatal(err)
	}
	restoredCredential, err := restoredCredentials.ProviderCredential(context.Background(), "phase7", "default")
	if err != nil {
		restoredCredentials.Close()
		t.Fatal(err)
	}
	restoredSecret, err := restoredCredentials.CredentialSecret(context.Background(), restoredCredential.ID)
	if err != nil {
		restoredCredentials.Close()
		t.Fatal(err)
	}
	value, err := credentialvault.New(restoredState, machineIdentity).Open(context.Background(), restoredCredential.CredentialRef, credentialvault.Sealed{Algorithm: restoredSecret.Algorithm, KeyVersion: restoredSecret.KeyVersion, KeyID: restoredSecret.KeyID, Nonce: restoredSecret.Nonce, Ciphertext: restoredSecret.Ciphertext})
	if closeErr := restoredCredentials.Close(); err == nil {
		err = closeErr
	}
	if err != nil || value != "phase7-e2e-secret" {
		t.Fatalf("restored synthetic credential = %q, %v", value, err)
	}
	source, err := store.OpenReadOnly(context.Background(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	var bindings int
	if err = source.DB.QueryRowContext(context.Background(), "SELECT count(*) FROM usage_run_bindings").Scan(&bindings); err != nil || bindings == 0 {
		t.Fatalf("run bindings = %d, %v", bindings, err)
	}
	runJSON("usage.rebuild", "", "usage", "rebuild")
	restored, err := store.OpenReadOnly(context.Background(), restoredState)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	providers, err := restored.ListProviders(context.Background())
	if err != nil || len(providers) != 2 || providers[0].Name != "phase7" || providers[1].Name != "phase7-claude" {
		t.Fatalf("restored providers = %#v, %v", providers, err)
	}
	var restoredEvents, restoredACPEvents int
	if err = restored.DB.QueryRowContext(context.Background(), "SELECT count(*) FROM usage_events").Scan(&restoredEvents); err != nil || restoredEvents == 0 {
		t.Fatalf("restored usage events = %d, %v", restoredEvents, err)
	}
	if err = restored.DB.QueryRowContext(context.Background(), "SELECT count(*) FROM usage_events WHERE client='antigravity' AND session_id='phase7-acp'").Scan(&restoredACPEvents); err != nil || restoredACPEvents != 1 {
		t.Fatalf("restored ACP usage events = %d, %v", restoredACPEvents, err)
	}
	if _, err = os.Stat(filepath.Join(restoredState, "sessions.sqlite3")); !os.IsNotExist(err) {
		t.Fatalf("default restore sessions database = %v", err)
	}
	runJSON("session.exclude", "", "session", "exclude", "--kind", "session", "--value", "phase7-run")
	runJSON("session.rebuild", "", "session", "rebuild")
	runJSON("session.purge-index", "", "session", "purge-index")
	watchSchema, watchLine := runWatchCommandSchema(t, state)
	watchContract := observed["watch"]
	watchContract.Success = watchSchema
	observed["watch"] = watchContract
	captureCommandErrorContracts(t, state, observed)
	captureQuotaSampleSuccessContracts(t, filepath.Join(root, "quota-sample-state"), runStateJSON)
	captureAntigravityQuotaContracts(t, filepath.Join(root, "antigravity-quota-state"), home, runStateJSON)
	noNativeExecution()
	restoredCoreBytes, err := os.ReadFile(filepath.Join(restoredState, "agentdeck.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	archiveForbidden := append([]string{"FauxPrivateThought", "FauxPrivateCommand", "FauxPrivateExtensionValue", acpInstance}, acpSentinels...)
	assertACPArchiveClean(t, archive, "passphrase", false, archiveForbidden)
	privateValues := append([]string{"phase7-e2e-secret"}, archiveForbidden...)
	for _, contents := range [][]byte{
		scanOut, usageScanOut, usageSummaryOut, usageStatsOut, providerStats, usageSignalsOut, usageSessionsOut, usageDiagnoseOut,
		sessionScanOut, sessionListOut, snapshot, agyScope, nativeInventory, nativeExtension, search,
		backupCreateOut, backupListOut, backupInspectOut, doctorOut, restoredOutput.Bytes(), watchLine,
		restoredCoreBytes,
	} {
		for _, private := range privateValues {
			if bytes.Contains(contents, []byte(private)) {
				t.Fatalf("end-to-end output exposed private fixture content %q", private)
			}
		}
	}
	if os.Getenv("UPDATE_AGENTDECK_GOLDEN") == "1" {
		fixture.LeafCommands = leafCommandPaths(newRootCommand(bytes.NewReader(nil), &bytes.Buffer{}))
		fixture.Contracts = observed
		encoded, err := json.MarshalIndent(fixture, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join("testdata", "phase7", "gui-json-contract.json"), append(encoded, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	assertCommandContracts(t, fixture.Contracts, observed)
}

// Both invocations share one schema entry. Check each response independently
// so the provider-filtered sample cannot hide a missing call in the first.
func assertPhase7Stats(t *testing.T, scope string, encoded []byte) usage.StatsReport {
	t.Helper()
	var envelope struct {
		Data usage.StatsReport `json:"data"`
	}
	if err := json.Unmarshal(encoded, &envelope); err != nil {
		t.Fatalf("usage.stats %s: %v", scope, err)
	}
	stats := envelope.Data
	if totals := stats.Totals; totals.Events != 1 || totals.Tokens != 12 || totals.Sessions != 1 {
		t.Fatalf("usage.stats %s: events=%d tokens=%d sessions=%d", scope, totals.Events, totals.Tokens, totals.Sessions)
	}
	if len(stats.Models) != 1 || stats.Models[0].Client != "codex" || stats.Models[0].Name != "gpt-5.4" {
		t.Fatalf("usage.stats %s: models=%+v", scope, stats.Models)
	}
	activity := stats.Models[0].Activity
	if activity == nil || activity.FirstAt != "2026-07-14T00:00:00.5Z" || activity.LastAt != "2026-07-14T00:00:01Z" ||
		activity.ToolCalls != 1 || activity.CompletedCalls != 0 || activity.FailedCalls != 0 ||
		!reflect.DeepEqual(activity.Tools, []usage.StatsToolCount{{Name: "explore", Calls: 1}}) {
		t.Fatalf("usage.stats %s: model activity=%+v", scope, activity)
	}
	return stats
}

func captureAntigravityQuotaContracts(t *testing.T, state, home string, runStateJSON func(string, string, string, ...string) []byte) {
	t.Helper()
	cfg := writeAntigravitySettings(t, home, `{"statusLine":{"type":"command","command":"cat","enabled":true},"keep":"faux-private-native-setting"}`)
	settings := runStateJSON(state, "desktop.quota-settings", "", "desktop", "quota-settings", "--reading", "on", "--clients", "antigravity")
	enabled := runStateJSON(state, "desktop.quota-statusline.enable", "", "desktop", "quota-statusline", "enable", "--client", "antigravity")
	const first = `{"email":"faux.private.account@example.invalid","plan_tier":"faux_unverified_plan","quota":{"faux-native-first-bucket":{"remaining_fraction":0.25,"remaining_amount":0,"reset_in_seconds":42}}}`
	const partial = `{"quota":{"faux-native-second-bucket":{"remaining_amount":120}}}`
	root, err := installation.StateRoot(state)
	if err != nil {
		t.Fatal(err)
	}
	executable, _ := quotaExecutable()
	manager := usagehook.New(usagehook.Environment{Home: home, StateDir: root, Executable: executable})
	guard, err := unix.Open(filepath.Join(root, "quota-delivery-antigravity.lock"), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(guard)
	for i, payload := range []string{first, partial} {
		entry := quota.BeginAntigravityStatusLineCapture(home)
		// A busy guard makes the CLI exercise byte-exact fail-open forwarding.
		// Publish each forwarded frame separately through the real capture step
		// so the contract does not depend on scheduling within the CLI's 200 ms.
		if err := unix.Flock(guard, unix.LOCK_EX|unix.LOCK_NB); err != nil {
			t.Fatal(err)
		}
		var stdout bytes.Buffer
		runErr := run([]string{"--state-dir", state, "quota", "capture", "--client", "antigravity"}, strings.NewReader(payload), &stdout)
		if err := unix.Flock(guard, unix.LOCK_UN); err != nil {
			t.Fatal(err)
		}
		if runErr != nil || stdout.String() != payload {
			t.Fatalf("Antigravity capture chain did not preserve stdin for frame %d: %v", i+1, runErr)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		out, err := quota.CaptureAntigravityStatusLine(ctx, root, entry, stdout.Bytes(),
			manager.AntigravityCaptureManaged, usage.QuotaSampleUsagePending)
		cancel()
		if err != nil || out != quota.WriteCommitted {
			t.Fatalf("Antigravity capture frame %d outcome = %d, want %d: %v", i+1, out, quota.WriteCommitted, err)
		}
		t.Logf("Antigravity capture frame %d forwarded byte-for-byte and committed", i+1)
	}
	read := runStateJSON(state, "quota", "", "quota")
	var observed struct {
		Data desktop.SubscriptionSnapshot
	}
	if err := json.Unmarshal(read, &observed); err != nil {
		t.Fatal(err)
	}
	if len(observed.Data.Clients) != 1 || observed.Data.SelectedClients == nil || len(*observed.Data.SelectedClients) != 1 {
		t.Fatalf("Antigravity quota selection = %+v", observed.Data)
	}
	projected := observed.Data.Clients[0]
	if len(projected.Windows) != 2 || projected.Identity == nil || projected.Identity.State != "identified" ||
		!projected.AttributionConfirmed || projected.TightestWindowKey == nil ||
		projected.Windows[0].Shared || projected.Windows[1].Shared ||
		!bytes.Contains(read, []byte(`"shared":false`)) ||
		!bytes.Contains(read, []byte(`"used_percent":null`)) || !bytes.Contains(read, []byte(`"remaining_amount":120`)) {
		t.Fatalf("Antigravity partial quota wire = %+v", projected)
	}
	var text bytes.Buffer
	if err := run([]string{"--state-dir", state, "quota"}, bytes.NewReader(nil), &text); err != nil ||
		!strings.Contains(text.String(), "Antigravity, plan faux_unverified_plan, via Antigravity status line") ||
		!strings.Contains(text.String(), "—  reset time not reported") || strings.Contains(text.String(), "120") {
		t.Fatalf("Antigravity quota text = %q, %v", text.String(), err)
	}
	disabled := runStateJSON(state, "desktop.quota-statusline.disable", "", "desktop", "quota-statusline", "disable", "--client", "antigravity")
	runStateJSON(state, "desktop.quota-statusline.enable", "", "desktop", "quota-statusline", "enable", "--client", "antigravity")
	restored := runStateJSON(state, "desktop.quota-settings", "", "desktop", "quota-settings", "--reading", "off")
	manualState := filepath.Join(filepath.Dir(state), "antigravity-manual-state")
	probe := withSyntheticAntigravityCLIProbe(t)
	runJSON(t, "--state-dir", manualState, "--format", "json", "desktop", "quota-settings", "--reading", "on", "--clients", "antigravity", "--alerts", "on", "--thresholds", "75")
	refresh := runStateJSON(manualState, "desktop.quota-refresh", "", "desktop", "quota-refresh", "--manual")
	var notice struct{ Data desktopQuotaRefreshResult }
	if err := json.Unmarshal(refresh, &notice); err != nil ||
		notice.Data.StateRootIDs["antigravity"] == "" || notice.Data.StateRootID != "" ||
		len(notice.Data.Alerts) != 1 || len(probe.calls) != 2 {
		t.Fatalf("synthetic manual quota refresh did not emit one guarded notice: %v", err)
	}
	ack := runStateJSON(manualState, "desktop.quota-alerts.ack", "", "desktop", "quota-alerts", "ack", "--id", notice.Data.Alerts[0].ID)
	manual := runStateJSON(manualState, "quota", "", "quota")
	if !bytes.Contains(manual, []byte(`"credits_reported":true`)) || !bytes.Contains(manual, []byte(`"credits_source":"antigravity_credits"`)) ||
		!bytes.Contains(ack, []byte(`"acknowledged":1`)) {
		t.Fatal("synthetic manual quota or acknowledgement contract is missing")
	}
	// The plan name is shown once the frame's account is the confirmed one
	// (user decision, 2026-12-07); it is no longer among the values withheld.
	for _, body := range [][]byte{settings, enabled, read, text.Bytes(), disabled, restored, refresh, ack, manual} {
		for _, secret := range []string{home, state, manualState, "faux.private.account@example.invalid", "faux-native-", "faux-private-native-setting", probe.reading.Email, `"synthetic_balance"`, `"command":"cat"`} {
			if bytes.Contains(body, []byte(secret)) {
				t.Fatal("Antigravity quota projection disclosed private fixture content")
			}
		}
	}
	raw, err := os.ReadFile(cfg)
	if err != nil || !bytes.Contains(raw, []byte(`"command":"cat"`)) || bytes.Contains(raw, []byte("quota capture")) {
		t.Fatalf("Antigravity prior config did not restore: %v", err)
	}
}

func captureQuotaSampleSuccessContracts(t *testing.T, state string, runStateJSON func(string, string, string, ...string) []byte) {
	t.Helper()
	const sessionID = "phase7-private-quota-session"
	const windowLabel = "phase7-private-quota-window"
	ctx := context.Background()
	now := time.Date(2026, 7, 14, 0, 1, 0, 0, time.UTC)
	database, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	lastCallAt := now.Add(-time.Minute).Format(time.RFC3339Nano)
	if _, err := database.Exec(ctx, `INSERT INTO usage_sessions (client, session_id, first_at, last_at) VALUES (?, ?, ?, ?)`,
		quota.ClientClaude, sessionID, lastCallAt, lastCallAt); err != nil {
		t.Fatal(err)
	}
	if err := database.RecordSelection(ctx, store.Selection{
		Client: string(quota.ClientClaude), ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: now.Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	settings := quota.DefaultSettings()
	settings.ProbeEnabled = true
	if err := quota.SaveSettings(ctx, database, settings); err != nil {
		t.Fatal(err)
	}

	probes := 0
	previousService := quotaRefreshService
	quotaRefreshService = func(stateRoot, home string) desktop.Service {
		return desktop.Service{
			StateRoot: stateRoot, Home: home, Now: func() time.Time { return now },
			QuotaProbeCodex: func(context.Context, time.Time, time.Duration) (quota.CodexResult, error) {
				return quota.CodexResult{}, fmt.Errorf("unexpected Codex probe in quota sample contract fixture")
			},
			QuotaProbeClaudeProse: func(_ context.Context, at time.Time, _ time.Duration) (quota.ClaudeProseResult, error) {
				probes++
				now = now.Add(time.Second)
				return quota.ClaudeProseResult{Windows: []quota.Observation{{
					Client: quota.ClientClaude, Source: quota.SourceClaudeProse, WindowKey: quota.ClaudeWindowFiveHour,
					Label: windowLabel, UsedPercent: float64(36 + probes*2), WindowMinutes: 300,
					ResetsAt: at.Truncate(time.Minute).Add(time.Hour),
				}}}, nil
			},
		}
	}
	defer func() { quotaRefreshService = previousService }()
	for _, action := range []quota.SampleAction{quota.SampleStart, quota.SampleCancel, quota.SampleStart, quota.SampleFinish} {
		now = now.Add(time.Second)
		encoded := runStateJSON(state, "quota.sample."+string(action), "", "quota", "sample", string(action), "--client", "claude", "--session", sessionID)
		for _, private := range []string{sessionID, windowLabel, "account_digest", "generation", "start_json", "finish_json"} {
			if bytes.Contains(encoded, []byte(private)) {
				t.Fatalf("quota sample %s exposed %q", action, private)
			}
		}
	}
	if probes != 3 {
		t.Fatalf("quota sample contract used %d probes, want 3", probes)
	}
}

func assertProviderDefinitionsExcludeCredentialMetadata(t *testing.T, encoded []byte) {
	t.Helper()
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(encoded, &envelope); err != nil {
		t.Fatal(err)
	}
	var items []map[string]json.RawMessage
	if len(envelope.Data) > 0 && envelope.Data[0] == '[' {
		if err := json.Unmarshal(envelope.Data, &items); err != nil {
			t.Fatal(err)
		}
	} else {
		var item map[string]json.RawMessage
		if err := json.Unmarshal(envelope.Data, &item); err != nil {
			t.Fatal(err)
		}
		items = []map[string]json.RawMessage{item}
	}
	for _, item := range items {
		if _, exists := item["credential"]; exists {
			t.Fatalf("provider status contains deprecated singular credential field: %s", encoded)
		}
		var definition map[string]json.RawMessage
		if err := json.Unmarshal(item["definition"], &definition); err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"credential_ref", "endpoint", "multiplier", "credentials"} {
			if _, exists := definition[field]; exists {
				t.Fatalf("provider definition contains credential-owned field %q: %s", field, encoded)
			}
		}
	}
}

type cancelAfterLineWriter struct {
	bytes.Buffer
	cancel func()
}

func (w *cancelAfterLineWriter) Write(data []byte) (int, error) {
	written, err := w.Buffer.Write(data)
	if bytes.Contains(data, []byte("\n")) {
		w.cancel()
	}
	return written, err
}

func runWatchCommandSchema(t *testing.T, state string) (any, []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	writer := &cancelAfterLineWriter{cancel: cancel}
	root := newRootCommand(bytes.NewReader(nil), writer)
	root.SetContext(ctx)
	root.SetArgs([]string{"--state-dir", state, "--format", "ndjson", "watch", "--interval", "10ms"})
	if err := root.Execute(); err != nil {
		t.Fatalf("watch command: %v", err)
	}
	line := bytes.Split(bytes.TrimSpace(writer.Bytes()), []byte("\n"))[0]
	if len(line) == 0 {
		t.Fatal("watch command emitted no NDJSON")
	}
	return jsonSchema(t, line), line
}

func captureCommandErrorContracts(t *testing.T, state string, observed map[string]guiCommandContract) {
	t.Helper()
	root := newRootCommand(bytes.NewReader(nil), &bytes.Buffer{})
	for _, leaf := range leafCommands(root) {
		args := append([]string{"--state-dir", state, "--format", "json"}, invalidArgsForLeaf(leaf)...)
		var stdout, stderr bytes.Buffer
		if exit := execute(args, bytes.NewReader(nil), &stdout, &stderr); exit != 2 {
			t.Fatalf("%s error exit = %d, want 2", commandOutputName(leaf), exit)
		}
		var envelope struct {
			Command string `json:"command"`
			Error   struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(stderr.Bytes(), &envelope); err != nil {
			t.Fatalf("decode %s error: %v", commandOutputName(leaf), err)
		}
		commands := []string{commandOutputName(leaf)}
		if commands[0] == "run" {
			commands = []string{"run.codex", "run.claude"}
		}
		for _, command := range commands {
			contract := observed[command]
			contract.Error = jsonSchema(t, stderr.Bytes())
			contract.ErrorCode = envelope.Error.Code
			contract.ErrorCommand = envelope.Command
			observed[command] = contract
		}
	}
	for _, command := range []string{"extension.enable", "extension.disable"} {
		args := []string{"--state-dir", state, "--format", "json", "extension", strings.TrimPrefix(command, "extension."), "synthetic"}
		var stdout, stderr bytes.Buffer
		if exit := execute(args, bytes.NewReader(nil), &stdout, &stderr); exit != 1 {
			t.Fatalf("%s runtime error exit = %d, want 1", command, exit)
		}
		var envelope struct {
			Command string `json:"command"`
			Error   struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(stderr.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		contract := observed[command]
		contract.Error = jsonSchema(t, stderr.Bytes())
		contract.ErrorCode = envelope.Error.Code
		contract.ErrorCommand = envelope.Command
		observed[command] = contract
	}
}

func jsonSchema(t *testing.T, encoded []byte) any {
	t.Helper()
	var value any
	if err := json.Unmarshal(encoded, &value); err != nil {
		t.Fatalf("decode schema JSON %q: %v", encoded, err)
	}
	return jsonValueSchema(t, value)
}

func jsonValueSchema(t *testing.T, value any) any {
	t.Helper()
	switch typed := value.(type) {
	case nil:
		return nil
	case bool:
		return "boolean"
	case float64:
		return "number"
	case string:
		return "string"
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, child := range typed {
			result[key] = jsonValueSchema(t, child)
		}
		return result
	case []any:
		if len(typed) == 0 {
			return []any{}
		}
		unique := make(map[string]any)
		for _, child := range typed {
			schema := jsonValueSchema(t, child)
			encoded, err := json.Marshal(schema)
			if err != nil {
				t.Fatal(err)
			}
			unique[string(encoded)] = schema
		}
		keys := make([]string, 0, len(unique))
		for key := range unique {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		result := make([]any, 0, len(keys))
		for _, key := range keys {
			result = append(result, unique[key])
		}
		return result
	default:
		t.Fatalf("unsupported JSON value %T", value)
		return nil
	}
}

func assertCommandContracts(t *testing.T, expected, actual map[string]guiCommandContract) {
	t.Helper()
	if reflect.DeepEqual(expected, actual) {
		return
	}
	for command, want := range expected {
		if got, found := actual[command]; !found || !reflect.DeepEqual(want, got) {
			t.Fatalf("command contract %s differs\nwant=%#v\ngot=%#v", command, want, got)
		}
	}
	encoded, err := json.MarshalIndent(actual, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	t.Fatalf("command contracts differ; actual contracts:\n%s", encoded)
}

func TestProviderRemoveGolden(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	if err := run([]string{"--state-dir", state, "provider", "add", "disposable", "--endpoint", "https://example.invalid", "--clients", "codex"}, bytes.NewBufferString("disposable-secret\n"), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	if err := run([]string{"--state-dir", state, "--format", "json", "provider", "remove", "disposable"}, bytes.NewReader(nil), &stdout); err != nil {
		t.Fatal(err)
	}
	assertJSONEnvelope(t, stdout.Bytes(), "provider.remove")
	database, err := store.OpenReadOnly(context.Background(), state)
	if err != nil {
		t.Fatal(err)
	}
	var secrets int
	if err = database.DB.QueryRowContext(context.Background(), `SELECT count(*) FROM credential_secrets`).Scan(&secrets); err != nil {
		database.Close()
		t.Fatal(err)
	}
	if closeErr := database.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if secrets != 0 {
		t.Fatalf("removed credential ciphertext count = %d", secrets)
	}
}

func assertJSONEnvelope(t *testing.T, encoded []byte, command string) {
	t.Helper()
	var envelope map[string]any
	if err := json.Unmarshal(encoded, &envelope); err != nil {
		t.Fatalf("decode %s: %q: %v", command, encoded, err)
	}
	if envelope["schema_version"] != float64(output.SchemaVersion) || envelope["command"] != command {
		t.Fatalf("%s envelope = %#v", command, envelope)
	}
}

func assertNonNullJSONEnvelope(t *testing.T, encoded []byte, command string) {
	t.Helper()
	var envelope map[string]any
	if err := json.Unmarshal(encoded, &envelope); err != nil {
		t.Fatalf("decode %s: %q: %v", command, encoded, err)
	}
	if envelope["schema_version"] != float64(output.SchemaVersion) || envelope["command"] != command || envelope["data"] == nil {
		t.Fatalf("%s envelope = %#v", command, envelope)
	}
}
