package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/perftrace"
	"github.com/kitdine/agent-deck/internal/scanruntime"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestScanReportsUnverifiableAntigravityConnection(t *testing.T) {
	issues := []ingest.SourceIssue{
		{Path: "transcript.jsonl", Category: "transcript", Reason: "source_unreadable"},
		{Path: "transcript.jsonl", Category: "transcript", Reason: "source_proof_unverifiable"},
	}
	result := scanruntime.Result{
		Usage:   scanruntime.UsageResult{State: "completed", Issues: issues},
		Session: scanruntime.SessionResult{State: "completed", Issues: issues},
	}
	warnings := sourceIssueWarnings(result.Usage.Issues, result.Session.Issues)
	var buffer bytes.Buffer
	if err := writeScanResult(&buffer, "json", scanruntime.ScopeBoth, result, false, warnings); err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Partial  bool
		Warnings []string
		Data     scanCommandData
	}
	if err := json.Unmarshal(buffer.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	want := []string{`transcript "transcript.jsonl": source_unreadable`, `transcript "transcript.jsonl": source_proof_unverifiable`}
	if !envelope.Partial || !slices.Equal(envelope.Warnings, want) ||
		!slices.Equal(envelope.Data.Usage.Issues, issues) || !slices.Equal(envelope.Data.Session.Issues, issues) {
		t.Fatalf("scan JSON = %s", buffer.String())
	}
	const explanation = "AgentDeck could not verify the database connection. Affected Antigravity sources were skipped this scan and will be retried automatically."
	buffer.Reset()
	if err := writeScanResult(&buffer, "text", scanruntime.ScopeBoth, result, false, warnings); err != nil {
		t.Fatal(err)
	}
	if strings.Count(buffer.String(), explanation) != 1 {
		t.Fatalf("scan text = %s", buffer.String())
	}
	buffer.Reset()
	if err := writeScanResult(&buffer, "text", scanruntime.ScopeBoth, result, false, warnings[:1]); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buffer.String(), explanation) {
		t.Fatalf("ordinary unreadable source reported a database connection problem: %s", buffer.String())
	}
	buffer.Reset()
	if err := writeEnvelope(&buffer, "text", "session.rebuild", nil, true, warnings); err != nil {
		t.Fatal(err)
	}
	if text := buffer.String(); !strings.Contains(text, "The session index was preserved. Retry session rebuild.") || strings.Contains(text, explanation) {
		t.Fatalf("unexpected refused rebuild text: %s", text)
	}
}

func TestScanTracingPreservesStdoutAndRedactsSources(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".codex", "sessions", "private-session.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"type":"session_meta","payload":{"id":"private-session","cwd":"/private-project"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	traceDir := filepath.Join(t.TempDir(), "perf")
	if err := os.Mkdir(traceDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(traceDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{false, true} {
		if enabled {
			t.Setenv(perftrace.EnvOut, traceDir)
			if !perftrace.Start(perfRole([]string{"scan"})) {
				t.Fatal("tracing did not start")
			}
		}
		var stdout, stderr bytes.Buffer
		if exit := execute([]string{"--state-dir", t.TempDir(), "--format", "json", "scan"}, bytes.NewReader(nil), &stdout, &stderr); exit != 0 {
			t.Fatalf("scan exit=%d stderr=%q", exit, stderr.String())
		}
		if err := perftrace.Close(); err != nil {
			t.Fatal(err)
		}
		var envelope struct {
			Data map[string]json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		if len(envelope.Data) != 3 || envelope.Data["scope"] == nil || envelope.Data["usage"] == nil || envelope.Data["session"] == nil {
			t.Fatalf("tracing changed v1 stdout shape: %s", stdout.String())
		}
		if bytes.Contains(stderr.Bytes(), []byte("scan_performance")) {
			t.Fatalf("scan wrote diagnostics to stderr: %q", stderr.String())
		}
	}
	raw, err := os.ReadFile(filepath.Join(traceDir, "cli-000001.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(`"stage":"scan.end"`)) || !bytes.Contains(raw, []byte(`"read_bytes":`)) {
		t.Fatalf("trace lacks scan counters: %s", raw)
	}
	for _, secret := range []string{home, "private-session", "private-project"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("trace contains source data %q", secret)
		}
	}
}

func TestPerfRoleNamesHelperAndCollectorProcesses(t *testing.T) {
	for want, args := range map[perftrace.Role][]string{
		perftrace.RoleCollector: {"--state-dir", "/state", "scan-worker"},
		perftrace.RoleHelper:    {"--format", "json", "desktop", "snapshot"},
		perftrace.RoleCLI:       {"usage", "stats"},
	} {
		if got := perfRole(args); got != want {
			t.Fatalf("perfRole(%v) = %s, want %s", args, got, want)
		}
	}
}

func TestScanCommandReturnsOneCompletedSharedRound(t *testing.T) {
	state := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	var stdout, stderr bytes.Buffer
	exit := execute([]string{"--state-dir", state, "--format", "json", "scan"}, bytes.NewReader(nil), &stdout, &stderr)
	if exit != 0 {
		t.Fatalf("scan exit = %d, stderr = %q", exit, stderr.String())
	}
	if bytes.Contains(stderr.Bytes(), []byte("\x1b")) || bytes.Contains(stderr.Bytes(), []byte(state)) {
		t.Fatalf("non-TTY progress is unsafe: %q", stderr.String())
	}
	var envelope struct {
		Command string          `json:"command"`
		Data    scanCommandData `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("decode scan envelope: %v\n%s", err, stdout.String())
	}
	if envelope.Command != "scan" || envelope.Data.Scope != scanruntime.ScopeBoth {
		t.Fatalf("scan envelope = %#v", envelope)
	}
	if envelope.Data.Usage.State != "completed" || envelope.Data.Session.State != "completed" {
		t.Fatalf("scan terminal states = usage=%#v session=%#v", envelope.Data.Usage, envelope.Data.Session)
	}
	core, err := store.OpenReadOnly(context.Background(), state)
	if err != nil {
		t.Fatal(err)
	}
	checkpoint, found, settingErr := core.Setting(context.Background(), "watch.fingerprint.session")
	if closeErr := core.Close(); settingErr != nil || closeErr != nil || !found {
		t.Fatalf("session checkpoint found=%t settingErr=%v closeErr=%v", found, settingErr, closeErr)
	}
	if checkpoint == "" {
		t.Fatal("top-level scan persisted an empty session checkpoint")
	}
}

func TestScanCommandCompletesCombinedLegacySessionIndexMigration(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	legacy, err := sql.Open("sqlite", filepath.Join(state, "sessions.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacy.ExecContext(ctx, `
CREATE TABLE session_sources (
  source_path TEXT PRIMARY KEY,
  identity TEXT NOT NULL,
  cursor INTEGER NOT NULL,
  partial_line BLOB NOT NULL DEFAULT X'',
  size INTEGER NOT NULL,
  modified_at INTEGER NOT NULL,
  prefix_hash TEXT NOT NULL,
  priority INTEGER NOT NULL,
  parser_version INTEGER NOT NULL,
  scanned_at TEXT NOT NULL
);
CREATE TABLE session_metadata (
  source_path TEXT NOT NULL,
  client TEXT NOT NULL,
  session_id TEXT NOT NULL,
  project TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  parser_version INTEGER NOT NULL,
  first_at TEXT NOT NULL,
  last_at TEXT NOT NULL,
  PRIMARY KEY(source_path, client, session_id)
);
CREATE VIRTUAL TABLE session_documents USING fts5(
  source_path UNINDEXED,
  client UNINDEXED,
  session_id UNINDEXED,
  kind UNINDEXED,
  text
);`)
	if err != nil {
		legacy.Close()
		t.Fatal(err)
	}
	if err = legacy.Close(); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	if exit := execute([]string{"--state-dir", state, "--format", "json", "scan"}, bytes.NewReader(nil), &stdout, &stderr); exit != 0 {
		t.Fatalf("first combined legacy scan exit=%d stderr=%q", exit, stderr.String())
	}

	sessions, err := store.OpenSessionsReadOnly(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	for table, column := range map[string]string{
		"session_sources":   "changed_at",
		"session_documents": "event_at",
	} {
		var count int
		if err = sessions.DB.QueryRowContext(ctx, "SELECT count(*) FROM pragma_table_info(?) WHERE name=?", table, column).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Fatalf("%s.%s count=%d, want 1", table, column, count)
		}
	}
}

func TestScanCommandNDJSONStreamsProgressThenFrozenResult(t *testing.T) {
	state := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	var stdout, stderr bytes.Buffer
	exit := execute([]string{"--state-dir", state, "--format", "ndjson", "scan"}, bytes.NewReader(nil), &stdout, &stderr)
	if exit != 0 || stderr.Len() != 0 {
		t.Fatalf("scan exit=%d stderr=%q", exit, stderr.String())
	}
	lines := bytes.Split(bytes.TrimSpace(stdout.Bytes()), []byte("\n"))
	if len(lines) < 2 {
		t.Fatalf("scan stream=%q", stdout.String())
	}
	var lastSequence uint64
	for index, line := range lines {
		var envelope scanEventEnvelope
		if err := json.Unmarshal(line, &envelope); err != nil {
			t.Fatalf("line %d: %v\n%s", index, err, line)
		}
		if envelope.Command != "scan" || envelope.SchemaVersion != 1 || envelope.Scope != scanruntime.ScopeBoth {
			t.Fatalf("line %d envelope=%#v", index, envelope)
		}
		if index == len(lines)-1 {
			if envelope.Type != "result" || envelope.Partial {
				t.Fatalf("terminal envelope=%#v", envelope)
			}
			continue
		}
		if envelope.Type != "progress" {
			t.Fatalf("line %d type=%q", index, envelope.Type)
		}
		encoded, err := json.Marshal(envelope.Data)
		if err != nil {
			t.Fatal(err)
		}
		var progress scanruntime.Progress
		if err = json.Unmarshal(encoded, &progress); err != nil {
			t.Fatal(err)
		}
		if index > 0 && progress.Sequence <= lastSequence {
			t.Fatalf("non-increasing progress: previous=%d current=%d", lastSequence, progress.Sequence)
		}
		lastSequence = progress.Sequence
	}
	if bytes.Contains(stdout.Bytes(), []byte(home)) {
		t.Fatal("scan progress leaked a path")
	}
}

func TestScanCommandTextUsesSelectedScopeCompletionCopy(t *testing.T) {
	state := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	exit := execute([]string{"--state-dir", state, "--quiet", "scan", "--scope", "usage"}, bytes.NewReader(nil), &stdout, &stderr)
	if exit != 0 || stderr.Len() != 0 || stdout.String() != "Scan complete: usage.\n" {
		t.Fatalf("scan exit=%d stdout=%q stderr=%q", exit, stdout.String(), stderr.String())
	}
	waitForBackgroundScan(t, state)
}

func TestScanCommandRejectsUnsupportedScopeBeforeWorkerLaunch(t *testing.T) {
	var stdout, stderr bytes.Buffer
	exit := execute([]string{"--state-dir", t.TempDir(), "scan", "--scope", "extension"}, bytes.NewReader(nil), &stdout, &stderr)
	if exit == 0 {
		t.Fatal("scan accepted unsupported scope")
	}
	if !bytes.Contains(stderr.Bytes(), []byte("invalid scan scope")) {
		t.Fatalf("stderr = %q", stderr.String())
	}
}
