package main

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/scanruntime"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
	"github.com/kitdine/agent-deck/internal/watch"
)

// seedAntigravityACPObservation creates one readable synthetic T3 ACP instance
// with fictional instance name and non-allowlisted sentinel files.
func seedAntigravityACPObservation(t *testing.T, home, id string) (instance string, sentinels []string) {
	t.Helper()
	instance = "faux-acp-inst-phase7-8319"
	acpRoot := fixture.ACPRoot(t, home, instance)
	db := fixture.Summary(t, acpRoot, false)
	fixture.Row(t, db, id, platform.AntigravityACPRootName, "")
	fixture.Log(t, acpRoot, id, platform.AntigravityPrimaryLog,
		fixture.Planner(1, 15, `,"text":"FauxApprovedACPText","thinking":"FauxPrivateACPThought"`))
	sentinels = append(seedACPSentinels(t, home, acpRoot, "Phase7"), "FauxPrivateACPThought", "FauxPreviewPrivate")
	return instance, sentinels
}

func seedACPSentinels(t *testing.T, home, acpRoot, tag string) []string {
	t.Helper()
	instanceDir := filepath.Dir(acpRoot)
	t3Userdata := filepath.Join(home, ".t3", "userdata")
	files := []struct {
		path, marker, body string
	}{
		{
			path:   filepath.Join(acpRoot, "settings.json"),
			marker: "FauxACPSettingsMarker" + tag,
			body:   `{"auth":{"token":"FauxACPSettingsMarker` + tag + `"}}`,
		},
		{
			path:   filepath.Join(acpRoot, "cache", "acp-auth-state.json"),
			marker: "FauxACPCacheMarker" + tag,
			body:   `{"state":"FauxACPCacheMarker` + tag + `"}`,
		},
		{
			path:   filepath.Join(acpRoot, "log", "acp.log"),
			marker: "FauxACPLogMarker" + tag,
			body:   "FauxACPLogMarker" + tag + "\n",
		},
		{
			path:   filepath.Join(acpRoot, "installation_id"),
			marker: "FauxACPInstallMarker" + tag,
			body:   "FauxACPInstallMarker" + tag + "\n",
		},
		{
			path:   filepath.Join(instanceDir, "t3-runtime-modes.json"),
			marker: "FauxACPModesMarker" + tag,
			body:   `{"authMethod":"api_key","note":"FauxACPModesMarker` + tag + `"}`,
		},
		{
			path:   filepath.Join(instanceDir, "config", "mcp_config.json"),
			marker: "FauxACPMCPMarker" + tag,
			body:   `{"mcpServers":{"acp-ignored":{"command":"FauxACPMCPMarker` + tag + `"}}}`,
		},
		{
			path:   filepath.Join(t3Userdata, "t3-state.json"),
			marker: "FauxACPT3StateMarker" + tag,
			body:   `{"secret":"FauxACPT3StateMarker` + tag + `"}`,
		},
	}
	markers := make([]string, 0, len(files))
	for _, item := range files {
		writeCohortFile(t, item.path, item.body)
		markers = append(markers, item.marker)
	}
	return markers
}

func assertNoACPForbiddenBytes(t *testing.T, label string, data []byte, forbidden []string) {
	t.Helper()
	for _, token := range forbidden {
		if token != "" && bytes.Contains(data, []byte(token)) {
			t.Fatalf("%s exposed forbidden ACP sentinel %q", label, token)
		}
	}
}

// assertACPArchiveClean decrypts an age-encrypted portable backup archive and
// inspects every tar entry (including core and optional session SQLite
// snapshots) for forbidden sentinels, fictional instance names, and ACP paths.
func assertACPArchiveClean(t *testing.T, archivePath, passphrase string, wantSessions bool, forbidden []string) {
	t.Helper()
	file, err := os.Open(archivePath)
	if err != nil {
		t.Fatalf("open archive %s: %v", archivePath, err)
	}
	defer file.Close()
	identity, err := age.NewScryptIdentity(strings.TrimRight(passphrase, "\r\n"))
	if err != nil {
		t.Fatalf("scrypt identity: %v", err)
	}
	decrypted, err := age.Decrypt(file, identity)
	if err != nil {
		t.Fatalf("decrypt archive %s: %v", archivePath, err)
	}
	reader := tar.NewReader(decrypted)
	seen := make(map[string]bool)
	for {
		hdr, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("read tar entry in %s: %v", archivePath, err)
		}
		seen[hdr.Name] = true
		if strings.Contains(hdr.Name, ".t3") || strings.Contains(hdr.Name, platform.AntigravityACPRootName) {
			t.Fatalf("archive %s unexpectedly included ACP entry %q", filepath.Base(archivePath), hdr.Name)
		}
		assertNoACPForbiddenBytes(t, filepath.Base(archivePath)+" entry name "+hdr.Name, []byte(hdr.Name), forbidden)
		body, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("read entry %s in %s: %v", hdr.Name, archivePath, err)
		}
		assertNoACPForbiddenBytes(t, filepath.Base(archivePath)+":"+hdr.Name, body, forbidden)
	}
	for _, required := range []string{"manifest.json", "agentdeck.sqlite3"} {
		if !seen[required] {
			t.Fatalf("archive %s missing expected entry %q (seen=%v)", filepath.Base(archivePath), required, seen)
		}
	}
	if wantSessions && !seen["sessions.sqlite3"] {
		t.Fatalf("archive %s missing expected sessions.sqlite3 entry (seen=%v)", filepath.Base(archivePath), seen)
	}
}

func waitACPScanIdle(t *testing.T, state string) {
	t.Helper()
	release, err := scanruntime.AcquireMaintenance(t.Context(), state, 5*time.Second)
	if err != nil {
		t.Fatalf("acquire scan maintenance: %v", err)
	}
	if err := release(); err != nil {
		t.Fatalf("release scan maintenance: %v", err)
	}
}

func TestAntigravityACPEndToEndOutputsAndPrivacy(t *testing.T) {
	root := t.TempDir()
	home, state := t.TempDir(), filepath.Join(root, "state")
	withTestHome(t, home)
	t.Setenv("HOME", home)
	t.Chdir(t.TempDir())
	noExecution := stubAntigravityExecutable(t)

	const instance = "faux-acp-inst-e2e-4921"
	const convID = "acp-e2e-session-01"
	acpRoot := fixture.ACPRoot(t, home, instance)
	db := fixture.Summary(t, acpRoot, true)
	fixture.Row(t, db, convID, platform.AntigravityACPRootName, "FauxACPVisibleTitle")
	logPath := fixture.Log(t, acpRoot, convID, platform.AntigravityPrimaryLog,
		fixture.Planner(1, 25, `,"text":"FauxACPVisibleAnswer","thinking":"FauxACPPrivateThought"`))
	forbidden := append([]string{instance, "FauxACPPrivateThought", "FauxPreviewPrivate"},
		seedACPSentinels(t, home, acpRoot, "ReadableE2E")...)

	execCmd := func(stdin string, args ...string) ([]byte, []byte) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		full := append([]string{"--state-dir", state}, args...)
		exit := execute(full, strings.NewReader(stdin), &stdout, &stderr)
		if exit != 0 {
			t.Fatalf("%v: exit=%d stdout=%q stderr=%q", args, exit, stdout.String(), stderr.String())
		}
		assertNoACPForbiddenBytes(t, strings.Join(args, " ")+" stdout", stdout.Bytes(), forbidden)
		assertNoACPForbiddenBytes(t, strings.Join(args, " ")+" stderr", stderr.Bytes(), forbidden)
		return stdout.Bytes(), stderr.Bytes()
	}

	// scan in text, JSON, and NDJSON formats.
	execCmd("", "scan")
	waitACPScanIdle(t, state)
	execCmd("", "--format", "json", "scan")
	waitACPScanIdle(t, state)
	execCmd("", "--format", "ndjson", "scan")
	waitACPScanIdle(t, state)

	// usage scan & stats in text and JSON formats.
	execCmd("", "usage", "scan")
	waitACPScanIdle(t, state)
	execCmd("", "--format", "json", "usage", "scan")
	waitACPScanIdle(t, state)
	execCmd("", "usage", "stats", "--client", "antigravity", "--period", "all", "--no-scan")
	statsRaw, _ := execCmd("", "--format", "json", "usage", "stats", "--client", "antigravity", "--period", "all", "--no-scan")
	var statsEnv struct {
		Data usage.StatsReport `json:"data"`
	}
	if err := json.Unmarshal(statsRaw, &statsEnv); err != nil {
		t.Fatal(err)
	}
	if statsEnv.Data.Totals.Events != 1 || statsEnv.Data.Totals.Tokens != 35 || statsEnv.Data.Totals.CachedReadTokens != 7 {
		t.Fatalf("ACP usage stats = %+v, want 1 event / 35 tokens / 7 cache read", statsEnv.Data.Totals)
	}

	// session scan & search in text and JSON formats.
	execCmd("", "session", "scan")
	waitACPScanIdle(t, state)
	execCmd("", "--format", "json", "session", "scan")
	waitACPScanIdle(t, state)
	execCmd("", "session", "search", "FauxACPVisibleAnswer", "--client", "antigravity")
	searchRaw, _ := execCmd("", "--format", "json", "session", "search", "FauxACPVisibleAnswer", "--client", "antigravity")
	var searchEnv struct {
		Data []session.Document `json:"data"`
	}
	if err := json.Unmarshal(searchRaw, &searchEnv); err != nil || len(searchEnv.Data) != 1 || searchEnv.Data[0].SessionID != convID {
		t.Fatalf("ACP session search = %+v, err=%v", searchEnv.Data, err)
	}

	// doctor in text and JSON formats (default and --full).
	execCmd("", "doctor")
	execCmd("", "--format", "json", "doctor")
	execCmd("", "doctor", "--full")
	execCmd("", "--format", "json", "doctor", "--full")

	// backup create (text & JSON), then decrypt and inspect every tar entry
	// (including agentdeck.sqlite3 and sessions.sqlite3 snapshots).
	const passphrase = "acp-e2e-passphrase\n"
	archiveText := filepath.Join(root, "acp-text.adb")
	archiveJSON := filepath.Join(root, "acp-json.adb")
	execCmd(passphrase, "backup", "create", archiveText, "--include-sessions")
	execCmd(passphrase, "--format", "json", "backup", "create", archiveJSON, "--include-sessions")
	execCmd(passphrase, "backup", "inspect", archiveText)
	execCmd(passphrase, "--format", "json", "backup", "inspect", archiveJSON)
	for _, archivePath := range []string{archiveText, archiveJSON} {
		assertACPArchiveClean(t, archivePath, passphrase, true, forbidden)
	}

	// Restore into an isolated home and confirm restore does not create ~/.t3.
	restoredState := filepath.Join(root, "restored-state")
	restoredHome := t.TempDir()
	withTestHome(t, restoredHome)
	t.Setenv("HOME", restoredHome)
	var restoreOut, restoreErr bytes.Buffer
	if exit := execute([]string{"--state-dir", restoredState, "--format", "json", "backup", "restore", archiveJSON},
		strings.NewReader(passphrase), &restoreOut, &restoreErr); exit != 0 {
		t.Fatalf("restore: exit=%d stdout=%q stderr=%q", exit, restoreOut.String(), restoreErr.String())
	}
	assertNoACPForbiddenBytes(t, "backup restore stdout", restoreOut.Bytes(), forbidden)
	assertNoACPForbiddenBytes(t, "backup restore stderr", restoreErr.Bytes(), forbidden)
	if _, err := os.Stat(filepath.Join(restoredHome, ".t3")); !os.IsNotExist(err) {
		t.Fatalf("backup restore touched ~/.t3: %v", err)
	}
	withTestHome(t, home)
	t.Setenv("HOME", home)

	// Append a second step so watch runs a fresh scan and inspect NDJSON & text outputs.
	fixture.Append(t, logPath, fixture.Planner(2, 12, `,"text":"FauxACPWatchSecondStep"`))
	for _, format := range []string{"ndjson", "text"} {
		if format == "text" {
			fixture.Append(t, logPath, fixture.Planner(3, 14, `,"text":"FauxACPWatchThirdStep"`))
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		writer := &cancelAfterLineWriter{cancel: cancel}
		var errBuf bytes.Buffer
		cmd := newRootCommand(bytes.NewReader(nil), writer)
		cmd.SetErr(&errBuf)
		cmd.SetContext(ctx)
		args := []string{"--state-dir", state, "watch", "--domains", "usage,session", "--interval", "10ms"}
		if format == "ndjson" {
			args = append([]string{"--format", "ndjson"}, args...)
		}
		cmd.SetArgs(args)
		err := cmd.Execute()
		cancel()
		if err != nil {
			t.Fatalf("watch (%s): %v stderr=%q", format, err, errBuf.String())
		}
		if writer.Len() == 0 {
			t.Fatalf("watch (%s) emitted no output", format)
		}
		assertNoACPForbiddenBytes(t, "watch "+format+" stdout", writer.Bytes(), forbidden)
		assertNoACPForbiddenBytes(t, "watch "+format+" stderr", errBuf.Bytes(), forbidden)
	}

	// Database raw bytes must also be free of instance name and non-allowlisted markers.
	for _, dbName := range []string{"agentdeck.sqlite3", "sessions.sqlite3"} {
		raw, err := os.ReadFile(filepath.Join(state, dbName))
		if err != nil {
			t.Fatal(err)
		}
		assertNoACPForbiddenBytes(t, dbName, raw, forbidden)
	}
	noExecution()
}

func TestAntigravityACPUnreadableRootWarningsDoctorWatchAndPrivacy(t *testing.T) {
	cases := []struct {
		name       string
		wantReason string
		setupBad   func(t *testing.T, home, instance string)
	}{
		{
			name:       "regular_file",
			wantReason: "source_unreadable",
			setupBad: func(t *testing.T, home, instance string) {
				t.Helper()
				badPath := filepath.Join(fixture.ACPContainer(t, home), instance, platform.AntigravityACPRootName)
				writeCohortFile(t, badPath, "not-a-directory\n")
			},
		},
		{
			name:       "permission_denied",
			wantReason: "source_permission_denied",
			setupBad: func(t *testing.T, home, instance string) {
				t.Helper()
				if os.Geteuid() == 0 {
					t.Skip("root ignores chmod 0000")
				}
				badRoot := fixture.ACPRoot(t, home, instance)
				if err := os.Chmod(badRoot, 0o000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(badRoot, 0o700) })
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			home, state := t.TempDir(), filepath.Join(root, "state")
			withTestHome(t, home)
			t.Setenv("HOME", home)
			t.Chdir(t.TempDir())
			noExecution := stubAntigravityExecutable(t)

			goodInstance := "faux-acp-good-4041-" + tc.name
			badInstance := "faux-acp-bad-7731-" + tc.name
			goodRoot := fixture.ACPRoot(t, home, goodInstance)
			db := fixture.Summary(t, goodRoot, false)
			fixture.Row(t, db, "acp-good-conv", platform.AntigravityACPRootName, "FauxACPGoodTitle")
			fixture.Log(t, goodRoot, "acp-good-conv", platform.AntigravityPrimaryLog,
				fixture.Planner(1, 18, `,"text":"FauxACPGoodVisible","thinking":"FauxACPBadCaseThought"`))
			sentinels := seedACPSentinels(t, home, goodRoot, tc.name)
			tc.setupBad(t, home, badInstance)
			writeCohortFile(t, filepath.Join(fixture.ACPContainer(t, home), badInstance, "t3-runtime-modes.json"),
				`{"secret":"FauxACPBadSiblingMarker`+tc.name+`"}`)

			forbidden := append([]string{
				goodInstance, badInstance,
				"FauxACPBadCaseThought", "FauxPreviewPrivate",
				"FauxACPBadSiblingMarker" + tc.name,
			}, sentinels...)
			wantWarning := fmt.Sprintf("transcript %q: %s", platform.AntigravityACPRootName, tc.wantReason)

			execCmd := func(stdin string, args ...string) ([]byte, []byte) {
				t.Helper()
				var stdout, stderr bytes.Buffer
				exit := execute(append([]string{"--state-dir", state}, args...), strings.NewReader(stdin), &stdout, &stderr)
				if exit != 0 {
					t.Fatalf("%v: exit=%d stdout=%q stderr=%q", args, exit, stdout.String(), stderr.String())
				}
				assertNoACPForbiddenBytes(t, strings.Join(args, " ")+" stdout", stdout.Bytes(), forbidden)
				assertNoACPForbiddenBytes(t, strings.Join(args, " ")+" stderr", stderr.Bytes(), forbidden)
				return stdout.Bytes(), stderr.Bytes()
			}

			// Verify scan, usage scan, and session scan in both JSON and text (plus scan NDJSON).
			for _, scanCmd := range [][]string{{"scan"}, {"usage", "scan"}, {"session", "scan"}} {
				jsonOut, _ := execCmd("", append([]string{"--format", "json"}, scanCmd...)...)
				waitACPScanIdle(t, state)
				var env struct {
					Partial  bool     `json:"partial"`
					Warnings []string `json:"warnings"`
				}
				if err := json.Unmarshal(jsonOut, &env); err != nil {
					t.Fatalf("%v json decode: %v", scanCmd, err)
				}
				if !env.Partial || !slices.Contains(env.Warnings, wantWarning) {
					t.Fatalf("%v json warnings = %v (partial=%t), want %q", scanCmd, env.Warnings, env.Partial, wantWarning)
				}

				textOut, _ := execCmd("", scanCmd...)
				waitACPScanIdle(t, state)
				if !bytes.Contains(textOut, []byte(wantWarning)) {
					t.Fatalf("%v text output missing warning %q:\n%s", scanCmd, wantWarning, textOut)
				}
			}

			ndjsonScan, _ := execCmd("", "--format", "ndjson", "scan")
			waitACPScanIdle(t, state)
			if !bytes.Contains(ndjsonScan, []byte(`"category":"transcript"`)) ||
				!bytes.Contains(ndjsonScan, []byte(`"path":"antigravity-acp"`)) ||
				!bytes.Contains(ndjsonScan, []byte(`"reason":"`+tc.wantReason+`"`)) {
				t.Fatalf("scan ndjson missing expected issue fields:\n%s", ndjsonScan)
			}

			// Verify doctor text and JSON (default and --full): only check name "source",
			// resource "transcript", reason code, and count; no path or record key.
			docText, _ := execCmd("", "doctor")
			if bytes.Contains(docText, []byte(".agentdeck-acp")) {
				t.Fatalf("doctor text leaked record key:\n%s", docText)
			}
			for _, docArgs := range [][]string{{"doctor"}, {"doctor", "--full"}} {
				docJSON, _ := execCmd("", append([]string{"--format", "json"}, docArgs...)...)
				if bytes.Contains(docJSON, []byte(".agentdeck-acp")) || bytes.Contains(docJSON, []byte(platform.AntigravityACPRootName)) {
					t.Fatalf("%v json leaked root name or record key:\n%s", docArgs, docJSON)
				}
				var docEnv struct {
					Data struct {
						Checks []map[string]any `json:"checks"`
					} `json:"data"`
				}
				if err := json.Unmarshal(docJSON, &docEnv); err != nil {
					t.Fatalf("%v decode: %v", docArgs, err)
				}
				var matched map[string]any
				for _, check := range docEnv.Data.Checks {
					if check["name"] == "source" && check["resource"] == "transcript" && check["reason"] == tc.wantReason {
						matched = check
						break
					}
				}
				if matched == nil {
					t.Fatalf("%v missing source check (resource=transcript reason=%s): %+v", docArgs, tc.wantReason, docEnv.Data.Checks)
				}
				if matched["status"] != "warning" || matched["code"] != "source_unreadable" {
					t.Fatalf("%v source check status/code = %+v", docArgs, matched)
				}
				count, ok := matched["count"].(float64)
				if !ok || count < 1 {
					t.Fatalf("%v source check count = %#v", docArgs, matched["count"])
				}
				allowedKeys := map[string]bool{"name": true, "status": true, "code": true, "resource": true, "reason": true, "count": true}
				for key := range matched {
					if !allowedKeys[key] {
						t.Fatalf("%v source check had unexpected field %q in %+v", docArgs, key, matched)
					}
				}
			}

			// Verify backup create while root is unreadable: decrypt archive and
			// inspect every entry (core and session SQLite snapshots).
			const passphrase = "acp-unreadable-passphrase\n"
			archivePath := filepath.Join(root, "unreadable-"+tc.name+".adb")
			execCmd(passphrase, "backup", "create", archivePath, "--include-sessions")
			execCmd(passphrase, "--format", "json", "backup", "inspect", archivePath)
			assertACPArchiveClean(t, archivePath, passphrase, true, forbidden)

			// Migrate a separate empty store before timing the first watch poll.
			// With no saved fingerprint, watch still scans the unreadable root.
			watchState := filepath.Join(root, "watch-state")
			watchStore, err := store.Open(t.Context(), watchState)
			if err != nil {
				t.Fatalf("initialize watch state: %v", err)
			}
			if err := watchStore.Close(); err != nil {
				t.Fatalf("close initial watch state: %v", err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			writer := &cancelAfterLineWriter{cancel: cancel}
			var watchErrBuf bytes.Buffer
			cmd := newRootCommand(bytes.NewReader(nil), writer)
			cmd.SetErr(&watchErrBuf)
			cmd.SetContext(ctx)
			cmd.SetArgs([]string{"--state-dir", watchState, "--format", "ndjson", "watch", "--domains", "usage", "--interval", "10ms"})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("watch unreadable: %v stderr=%q", err, watchErrBuf.String())
			}
			line := bytes.TrimSpace(writer.Bytes())
			assertNoACPForbiddenBytes(t, "watch ndjson stdout", line, forbidden)
			assertNoACPForbiddenBytes(t, "watch ndjson stderr", watchErrBuf.Bytes(), forbidden)
			if len(line) == 0 {
				t.Fatalf("watch emitted no NDJSON: context=%v stderr=%q", ctx.Err(), watchErrBuf.String())
			}
			if bytes.Contains(line, []byte(".agentdeck-acp")) || bytes.Contains(line, []byte(platform.AntigravityACPRootName)) {
				t.Fatalf("watch event leaked path/record key: %s", line)
			}
			var event watch.Event
			if err := json.Unmarshal(line, &event); err != nil {
				t.Fatalf("watch event decode: %v (%s)", err, line)
			}
			if event.Type != "scan_completed" || event.Domain != "usage" || event.Reason != "source_unreadable" {
				t.Fatalf("watch unreadable event = %+v, want scan_completed/usage/source_unreadable", event)
			}
			var rawEvent map[string]any
			if err := json.Unmarshal(line, &rawEvent); err != nil {
				t.Fatal(err)
			}
			for _, forbiddenKey := range []string{"path", "warnings", "issues", "error"} {
				if _, exists := rawEvent[forbiddenKey]; exists {
					t.Fatalf("watch event carried unexpected field %q: %s", forbiddenKey, line)
				}
			}

			for _, dbName := range []string{"agentdeck.sqlite3", "sessions.sqlite3"} {
				raw, err := os.ReadFile(filepath.Join(state, dbName))
				if err != nil {
					t.Fatal(err)
				}
				assertNoACPForbiddenBytes(t, dbName, raw, forbidden)
			}
			noExecution()
		})
	}
}

// syncedLineWriter delivers each emitted NDJSON line to the test and pauses
// watch's emit loop until acknowledged, so fixture mutations happen strictly
// between completed polls with no mid-poll race or quiet-window timing.
type syncedLineWriter struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	lines chan []byte
	ack   chan struct{}
	done  <-chan struct{}
}

func (w *syncedLineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.buf.Write(p)
	for {
		data := w.buf.Bytes()
		idx := bytes.IndexByte(data, '\n')
		if idx < 0 {
			break
		}
		line := append([]byte(nil), data[:idx]...)
		w.buf.Next(idx + 1)
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		select {
		case w.lines <- line:
		case <-w.done:
			return n, err
		}
		select {
		case <-w.ack:
		case <-w.done:
			return n, err
		}
	}
	return n, err
}

func TestAntigravityACPWatchReobservesRelocatedRoot(t *testing.T) {
	const before, after = "faux-watch-root-before", "faux-watch-root-after"
	const id, message = "faux-acp-watch-relocation", "FauxAcpWatchRelocation"
	forbidden := []string{before, after, id}
	seed := func(t *testing.T) (string, func() error) {
		t.Helper()
		home := t.TempDir()
		root := fixture.ACPRoot(t, home, before)
		fixture.Row(t, fixture.Summary(t, root, false), id, platform.AntigravityACPRootName, "")
		fixture.Log(t, root, id, platform.AntigravityPrimaryLog,
			fixture.Planner(1, 15, `,"text":"FauxAcpWatchRelocation"`))
		moved := filepath.Join(fixture.ACPContainer(t, home), after)
		return home, func() error { return os.Rename(filepath.Dir(root), moved) }
	}

	t.Run("session", func(t *testing.T) {
		home, move := seed(t)
		state := t.TempDir()
		withTestHome(t, home)
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		discover := discoverSessionInventory
		t.Cleanup(func() { discoverSessionInventory = discover })
		calls := 0
		discoverSessionInventory = func(home string) ([]ingest.Source, error) {
			sources, err := discover(home)
			if err != nil {
				return nil, err
			}
			calls++
			switch calls {
			case 1:
				// Move the root after the old inventory is available.
				err = move()
			case 5:
				// Allow subsequent stable polls without a time-based assertion.
				cancel()
			}
			return sources, err
		}

		var output bytes.Buffer
		cmd := newRootCommand(bytes.NewReader(nil), &output)
		cmd.SetContext(ctx)
		cmd.SetArgs([]string{"--state-dir", state, "--format", "ndjson", "watch", "--domains", "session", "--interval", "1ms"})
		if err := cmd.Execute(); err != nil || calls != 5 {
			t.Fatalf("session watch stopped after %d observations: %v", calls, err)
		}
		assertNoACPForbiddenBytes(t, "session watch output", output.Bytes(), forbidden)
		var event watch.Event
		if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &event); err != nil ||
			event.Domain != "session" || event.Type != "scan_completed" || event.Reason != "" || event.Changes != 1 {
			t.Errorf("expected one clean session scan in the first poll: %s", output.String())
		}
		index, err := store.OpenSessionsReadOnly(t.Context(), state)
		if err != nil {
			t.Fatal(err)
		}
		defer index.Close()
		if documents, err := session.Search(t.Context(), index.DB, message); err != nil || len(documents) != 1 {
			t.Errorf("relocated session search found %d documents, want 1: %v", len(documents), err)
		}
	})

	t.Run("usage", func(t *testing.T) {
		home, move := seed(t)
		ctx, state := t.Context(), t.TempDir()
		core, err := store.Open(ctx, state)
		if err != nil {
			t.Fatal(err)
		}
		defer core.Close()
		scanner := usage.New(core, home)
		var inventory usage.Inventory
		var firstFingerprint string
		var result map[string]int
		calls := 0
		service := watch.Service{
			StateRoot: state,
			Lock: func(ctx context.Context) (func() error, error) {
				return scanruntime.AcquireMaintenance(ctx, state, 0)
			},
			Sources: watch.SourceSet{{
				Domain: "usage",
				Snapshot: func(ctx context.Context) (string, error) {
					files, native, err := observeStableInventory(ctx, home, func() (string, error) {
						next, err := scanner.Inventory(ctx)
						if err != nil {
							return "", err
						}
						inventory = next
						calls++
						if calls == 1 {
							firstFingerprint = inventory.Fingerprint
							err = move()
						}
						return inventory.Fingerprint, err
					})
					return files + native, err
				},
				Scan: func(ctx context.Context) (int, error) {
					var err error
					result, err = scanner.ScanInventory(ctx, inventory)
					return result["imported"] + result["updated"] + result["removed"], err
				},
			}},
			PersistFingerprint: func(ctx context.Context, domain, value string) error {
				assertNoACPForbiddenBytes(t, "usage watch fingerprint", []byte(value), forbidden)
				return persistWatchFingerprint(ctx, core, domain, value)
			},
		}
		events, err := service.Poll(ctx)
		if err != nil || calls != 2 || result["imported"] != 1 || len(events) != 1 ||
			events[0].Type != "scan_completed" || events[0].Reason != "" || events[0].Changes != 1 {
			t.Errorf("first usage poll: observations=%d imported=%d events=%+v err=%v", calls, result["imported"], events, err)
		}
		if inventory.Fingerprint != firstFingerprint {
			t.Error("a root rename changed the logical usage inventory fingerprint")
		}
		events, err = service.Poll(ctx)
		if err != nil || calls != 3 || len(events) != 0 {
			t.Errorf("stable usage poll: observations=%d events=%+v err=%v", calls, events, err)
		}
	})
}

func TestAntigravityACPWatchStableProblemBoundsRescans(t *testing.T) {
	root := t.TempDir()
	home, state := t.TempDir(), filepath.Join(root, "state")
	withTestHome(t, home)
	t.Setenv("HOME", home)
	t.Chdir(t.TempDir())
	noExecution := stubAntigravityExecutable(t)

	// Control source in the independent extension domain so each poll cycle is
	// observed deterministically without timing windows.
	controlConfig := filepath.Join(home, ".codex", "config.toml")
	writeControl := func(step int) {
		t.Helper()
		writeCohortFile(t, controlConfig, fmt.Sprintf("[mcp_servers.ctrl_%d]\ncommand = \"ctrl-%d\"\n", step, step))
	}
	writeControl(0)

	// Exceed the 64-root cap with 65 fictional ACP instances to create a stable
	// container-level ACP problem (source_unreadable, Stable: true).
	totalInstances := platform.AntigravityACPMaxRoots + 1
	forbidden := make([]string, 0, totalInstances+2)
	for i := 1; i <= totalInstances; i++ {
		inst := fmt.Sprintf("faux-acp-cap-%03d", i)
		forbidden = append(forbidden, inst)
		acpRoot := fixture.ACPRoot(t, home, inst)
		if i == 1 {
			db := fixture.Summary(t, acpRoot, false)
			fixture.Row(t, db, "acp-cap-conv-1", platform.AntigravityACPRootName, "FauxACPCapTitle")
			fixture.Log(t, acpRoot, "acp-cap-conv-1", platform.AntigravityPrimaryLog,
				fixture.Planner(1, 11, `,"text":"FauxACPCapVisible"`))
		}
	}
	overflowInstance := fmt.Sprintf("faux-acp-cap-%03d", totalInstances)
	writeCohortFile(t, filepath.Join(fixture.ACPContainer(t, home), overflowInstance, platform.AntigravityACPRootName, "settings.json"),
		`{"auth":{"token":"FauxACPCapSettingsMarker"}}`)
	forbidden = append(forbidden, "FauxACPCapSettingsMarker", "FauxPreviewPrivate")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	writer := &syncedLineWriter{
		lines: make(chan []byte),
		ack:   make(chan struct{}),
		done:  ctx.Done(),
	}
	var errBuf bytes.Buffer
	cmd := newRootCommand(bytes.NewReader(nil), writer)
	cmd.SetErr(&errBuf)
	cmd.SetContext(ctx)
	// Source order in watch is usage, session, extension. Observing an extension
	// event therefore proves neither usage nor session rescanned in that poll.
	cmd.SetArgs([]string{"--state-dir", state, "--format", "ndjson", "watch", "--domains", "usage,session,extension", "--interval", "10ms"})

	done := make(chan error, 1)
	go func() {
		done <- cmd.Execute()
	}()

	readEvent := func(timeout time.Duration) (watch.Event, []byte, bool) {
		t.Helper()
		select {
		case line := <-writer.lines:
			assertNoACPForbiddenBytes(t, "watch ndjson", line, forbidden)
			if bytes.Contains(line, []byte(".agentdeck-acp")) || bytes.Contains(line, []byte(platform.AntigravityACPRootName)) {
				t.Fatalf("watch ndjson leaked path/record key: %s", line)
			}
			var event watch.Event
			if err := json.Unmarshal(line, &event); err != nil {
				t.Fatalf("decode watch event: %v (%s)", err, line)
			}
			return event, line, true
		case <-time.After(timeout):
			return watch.Event{}, nil, false
		}
	}
	resume := func() {
		t.Helper()
		select {
		case writer.ack <- struct{}{}:
		case <-ctx.Done():
		}
	}

	// Poll 1: usage and session each scan once with source_unreadable, followed
	// by the extension control domain. Hold the loop paused on the last event.
	for i, wantDomain := range []string{"usage", "session", "extension"} {
		event, line, ok := readEvent(10 * time.Second)
		if !ok {
			t.Fatalf("poll 1 timed out waiting for domain %s", wantDomain)
		}
		wantReason := "source_unreadable"
		if wantDomain == "extension" {
			wantReason = ""
		}
		if event.Domain != wantDomain || event.Type != "scan_completed" || event.Reason != wantReason {
			t.Fatalf("poll 1 event[%d] = %+v (%s), want domain=%s type=scan_completed reason=%q", i, event, line, wantDomain, wantReason)
		}
		if i < 2 {
			resume()
		}
	}

	// Polls 2 and 3 while the stable ACP problem persists: mutate only the
	// extension control source between polls and verify each poll emits only
	// extension with zero usage or session rescans.
	for poll := 2; poll <= 3; poll++ {
		writeControl(poll)
		resume()
		event, line, ok := readEvent(10 * time.Second)
		if !ok {
			t.Fatalf("control poll %d timed out waiting for extension event", poll)
		}
		if event.Domain != "extension" || event.Type != "scan_completed" || event.Reason != "" {
			t.Fatalf("watch rescanned %q while stable ACP problem persisted (poll %d): %+v (%s)", event.Domain, poll, event, line)
		}
	}

	// While paused strictly between Poll 3 and Poll 4, eliminate the cap problem
	// by removing the 65th instance directory.
	if err := os.RemoveAll(filepath.Join(fixture.ACPContainer(t, home), overflowInstance)); err != nil {
		t.Fatal(err)
	}
	resume()

	// Poll 4 after problem elimination: usage and session each scan once cleanly.
	for i, wantDomain := range []string{"usage", "session"} {
		event, line, ok := readEvent(3 * time.Second)
		if !ok {
			t.Fatalf("watch did not rescan %s after stable ACP problem was cleared", wantDomain)
		}
		if event.Domain != wantDomain || event.Type != "scan_completed" || event.Reason != "" {
			t.Fatalf("recovered event[%d] = %+v (%s), want domain=%s type=scan_completed with empty reason", i, event, line, wantDomain)
		}
		if i == 0 {
			resume()
		}
	}

	// Poll 5 steady state after recovery: mutate only the control source and
	// verify neither usage nor session rescans again.
	writeControl(5)
	resume()
	event, line, ok := readEvent(10 * time.Second)
	if !ok {
		t.Fatalf("post-recovery control poll timed out waiting for extension event")
	}
	if event.Domain != "extension" || event.Type != "scan_completed" || event.Reason != "" {
		t.Fatalf("watch unexpectedly rescanned %q after recovery settled: %+v (%s)", event.Domain, event, line)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("watch exit: %v stderr=%q", err, errBuf.String())
	}
	assertNoACPForbiddenBytes(t, "watch stderr", errBuf.Bytes(), forbidden)
	noExecution()
}
