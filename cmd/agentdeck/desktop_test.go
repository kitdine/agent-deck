package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/output"
	"github.com/kitdine/agent-deck/internal/scanruntime"
	"github.com/kitdine/agent-deck/internal/session"
)

func TestDesktopSnapshotMissingStateReturnsStablePartialEnvelope(t *testing.T) {
	state := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	exit := execute([]string{
		"--state-dir", state, "--format", "json",
		"desktop", "snapshot", "--wire-version", "1", "--recent-limit", "3",
	}, bytes.NewReader(nil), &stdout, &stderr)
	if exit != 0 {
		t.Fatalf("desktop snapshot exit = %d, stderr = %s", exit, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("desktop snapshot stderr = %q", stderr.String())
	}
	var envelope struct {
		SchemaVersion int              `json:"schema_version"`
		Command       string           `json:"command"`
		Data          desktop.Snapshot `json:"data"`
		Warnings      []string         `json:"warnings"`
		Partial       bool             `json:"partial"`
		Error         *output.Error    `json:"error"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("Unmarshal stdout: %v\n%s", err, stdout.String())
	}
	if envelope.SchemaVersion != output.SchemaVersion || envelope.Command != "desktop.snapshot" || envelope.Data.WireVersion != desktop.WireVersion {
		t.Fatalf("envelope identity = %#v", envelope)
	}
	if !envelope.Partial || envelope.Error != nil {
		t.Fatalf("partial envelope = %#v", envelope)
	}
	wantWarnings := []string{"provider_unavailable", "sessions_unavailable", "subscription_unavailable", "usage_unavailable"}
	if !reflect.DeepEqual(envelope.Warnings, wantWarnings) {
		t.Fatalf("warnings = %#v, want %#v", envelope.Warnings, wantWarnings)
	}
	if envelope.Data.Provider.Routes == nil || envelope.Data.Sessions.Items == nil || envelope.Data.Usage.Warnings == nil {
		t.Fatalf("empty collections must encode as arrays: %#v", envelope.Data)
	}
	for _, name := range []string{"agentdeck.sqlite3", "sessions.sqlite3"} {
		if _, err := os.Stat(filepath.Join(state, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s after desktop snapshot: %v", name, err)
		}
	}
}

func TestDesktopRefreshIndexesKeepsIndependentWorkerDomainOutcomes(t *testing.T) {
	result := desktopIndexResultFromRound(scanruntime.Result{
		Usage:   scanruntime.UsageResult{State: "failed", ErrorCode: "scan_failed", Error: "usage parse failed"},
		Session: scanruntime.SessionResult{State: "completed", Scan: session.ScanResult{Documents: 2}},
	})
	if result.Usage.Success || result.Usage.failureStage != "scan" || result.Usage.Changes != nil {
		t.Fatalf("usage result = %#v", result.Usage)
	}
	if !result.Sessions.Success || !reflect.DeepEqual(result.Sessions.Changes, session.ScanResult{Documents: 2}) || result.Sessions.failureStage != "" {
		t.Fatalf("session result = %#v", result.Sessions)
	}
}

func TestDesktopIndexResultRecordsFailureStageWithoutChangingWireOutput(t *testing.T) {
	for _, test := range []struct {
		name, code, want string
	}{
		{name: "parser or scan", code: "scan_failed", want: "scan"},
		{name: "deadline", code: "deadline_exceeded", want: "deadline"},
		{name: "cancellation", code: "cancelled", want: "deadline"},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := desktopIndexResultFromRound(scanruntime.Result{Usage: scanruntime.UsageResult{State: "failed", ErrorCode: test.code, Error: "synthetic failure"}}).Usage
			if result.Success || result.failureStage != test.want || result.ErrorCode == "" {
				t.Fatalf("result = %#v, want failure stage %q", result, test.want)
			}
			encoded, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(encoded, []byte("failureStage")) || bytes.Contains(encoded, []byte("failure_stage")) {
				t.Fatalf("internal failure stage leaked into public JSON: %s", encoded)
			}
		})
	}
}

func TestDesktopRefreshIndexesReturnsBothIncrementalDomainResults(t *testing.T) {
	state := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	exit := execute([]string{
		"--state-dir", state, "--format", "json", "desktop", "refresh-indexes",
	}, bytes.NewReader(nil), &stdout, &stderr)
	if exit != 0 || stderr.Len() != 0 {
		t.Fatalf("desktop refresh-indexes = exit %d, stderr %q", exit, stderr.String())
	}
	var envelope struct {
		Command  string                    `json:"command"`
		Data     desktopIndexRefreshResult `json:"data"`
		Partial  bool                      `json:"partial"`
		Warnings []string                  `json:"warnings"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("Unmarshal stdout: %v", err)
	}
	if envelope.Command != "desktop.refresh-indexes" || envelope.Partial || len(envelope.Warnings) != 0 {
		t.Fatalf("envelope = %#v", envelope)
	}
	if !envelope.Data.Usage.Success || !envelope.Data.Sessions.Success {
		t.Fatalf("domain results = %#v", envelope.Data)
	}
}

func TestDesktopSnapshotStreamUsesBoundedOrderedIntegrityCheckedChunks(t *testing.T) {
	state := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	exit := execute([]string{
		"--state-dir", state, "--format", "json",
		"desktop", "snapshot", "--wire-version", "1", "--recent-limit", "3", "--stream",
	}, bytes.NewReader(nil), &stdout, &stderr)
	if exit != 0 || stderr.Len() != 0 {
		t.Fatalf("streamed desktop snapshot = exit %d, stderr %q", exit, stderr.String())
	}

	decoder := json.NewDecoder(bytes.NewReader(stdout.Bytes()))
	var rebuilt []byte
	var wantCount, wantBytes int
	var wantDigest string
	for index := 0; decoder.More(); index++ {
		var frame desktopSnapshotChunkEnvelope
		if err := decoder.Decode(&frame); err != nil {
			t.Fatalf("Decode frame %d: %v", index, err)
		}
		if frame.SchemaVersion != output.SchemaVersion || frame.Command != "desktop.snapshot.chunk" || frame.Data.Index != index {
			t.Fatalf("frame %d identity = %#v", index, frame)
		}
		if len(frame.Data.Payload) > base64.StdEncoding.EncodedLen(desktopSnapshotChunkBytes) {
			t.Fatalf("frame %d payload = %d encoded bytes", index, len(frame.Data.Payload))
		}
		chunk, err := base64.StdEncoding.DecodeString(frame.Data.Payload)
		if err != nil {
			t.Fatalf("Decode payload %d: %v", index, err)
		}
		rebuilt = append(rebuilt, chunk...)
		wantCount, wantBytes, wantDigest = frame.Data.Count, frame.Data.TotalBytes, frame.Data.SHA256
	}
	if wantCount == 0 || wantCount != (len(rebuilt)+desktopSnapshotChunkBytes-1)/desktopSnapshotChunkBytes {
		t.Fatalf("chunk count = %d for %d bytes", wantCount, len(rebuilt))
	}
	if wantBytes != len(rebuilt) {
		t.Fatalf("total bytes = %d, rebuilt = %d", wantBytes, len(rebuilt))
	}
	digest := sha256.Sum256(rebuilt)
	if hex.EncodeToString(digest[:]) != wantDigest {
		t.Fatalf("stream digest mismatch")
	}
	var envelope output.Envelope
	if err := json.Unmarshal(rebuilt, &envelope); err != nil {
		t.Fatalf("Unmarshal rebuilt envelope: %v", err)
	}
	if envelope.Command != "desktop.snapshot" || !envelope.Partial {
		t.Fatalf("rebuilt envelope = %#v", envelope)
	}
}

func TestDesktopSnapshotStreamNormalizesEmptyWarningsToArray(t *testing.T) {
	var streamed bytes.Buffer
	if err := writeDesktopSnapshotStream(&streamed, desktop.Result{Snapshot: desktop.Snapshot{WireVersion: desktop.WireVersion}}); err != nil {
		t.Fatalf("writeDesktopSnapshotStream: %v", err)
	}
	var frame desktopSnapshotChunkEnvelope
	if err := json.Unmarshal(streamed.Bytes(), &frame); err != nil {
		t.Fatalf("Unmarshal frame: %v", err)
	}
	payload, err := base64.StdEncoding.DecodeString(frame.Data.Payload)
	if err != nil {
		t.Fatalf("Decode payload: %v", err)
	}
	var envelope struct {
		Warnings json.RawMessage `json:"warnings"`
	}
	if err = json.Unmarshal(payload, &envelope); err != nil {
		t.Fatalf("Unmarshal payload: %v", err)
	}
	if string(envelope.Warnings) != "[]" {
		t.Fatalf("warnings = %s, want []", envelope.Warnings)
	}
}

func TestDesktopSnapshotInputErrorsHaveStableJSONCodesAndExitTwo(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
		code string
	}{
		{name: "unsupported wire", args: []string{"--wire-version", "3"}, code: desktop.ErrUnsupportedWireVersion.Error()},
		{name: "zero limit", args: []string{"--recent-limit", "0"}, code: desktop.ErrInvalidRecentLimit.Error()},
		{name: "large limit", args: []string{"--recent-limit", "21"}, code: desktop.ErrInvalidRecentLimit.Error()},
	} {
		t.Run(test.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := []string{"--state-dir", t.TempDir(), "--format", "json", "desktop", "snapshot"}
			args = append(args, test.args...)
			exit := execute(args, bytes.NewReader(nil), &stdout, &stderr)
			if exit != 2 {
				t.Fatalf("exit = %d, want 2; stderr = %s", exit, stderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout = %q", stdout.String())
			}
			var envelope output.Envelope
			if err := json.Unmarshal(stderr.Bytes(), &envelope); err != nil {
				t.Fatalf("Unmarshal stderr: %v\n%s", err, stderr.String())
			}
			if envelope.Command != "desktop.snapshot" || envelope.Error == nil || envelope.Error.Code != test.code {
				t.Fatalf("error envelope = %#v", envelope)
			}
		})
	}
}

func TestDesktopSnapshotRejectsTextOutput(t *testing.T) {
	var stdout, stderr bytes.Buffer
	exit := execute([]string{"--state-dir", t.TempDir(), "desktop", "snapshot"}, bytes.NewReader(nil), &stdout, &stderr)
	if exit != 2 || stderr.String() != "desktop snapshot requires --format json\n" {
		t.Fatalf("text invocation = exit %d, stdout %q, stderr %q", exit, stdout.String(), stderr.String())
	}
}

// desktop session-scope reads one explicit selection: a valid request always
// exits 0 with a typed view, an unavailable view is a partial envelope naming
// its reason, and an invalid selection is an input error that reads nothing.
func TestDesktopSessionScopeCommand(t *testing.T) {
	state := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	run := func(format string, args ...string) (int, []byte, []byte) {
		var stdout, stderr bytes.Buffer
		prefix := []string{"--state-dir", state}
		if format != "" {
			prefix = append(prefix, "--format", format)
		}
		exit := execute(append(append(prefix, "desktop", "session-scope"), args...), bytes.NewReader(nil), &stdout, &stderr)
		return exit, stdout.Bytes(), stderr.Bytes()
	}
	exit, stdout, stderr := run("json", "--scope", "auxiliary", "--client", "antigravity", "--period", "7d", "--recent-limit", "3")
	if exit != 0 || len(stderr) != 0 {
		t.Fatalf("exit %d stderr %s", exit, stderr)
	}
	var envelope struct {
		Command  string                   `json:"command"`
		Data     desktop.SessionScopeView `json:"data"`
		Warnings []string                 `json:"warnings"`
		Partial  bool                     `json:"partial"`
	}
	if err := json.Unmarshal(stdout, &envelope); err != nil {
		t.Fatalf("decode: %v\n%s", err, stdout)
	}
	view := envelope.Data
	if envelope.Command != "desktop.session-scope" || !envelope.Partial || view.Available || view.Counts != nil ||
		!reflect.DeepEqual(*view.Selection, desktop.SessionScopeSelection{Scope: "auxiliary", Client: "antigravity", Period: "7d"}) ||
		!reflect.DeepEqual(envelope.Warnings, []string{"sessions_unavailable"}) || view.Default.Confirmed {
		t.Fatalf("unavailable envelope %+v", envelope)
	}
	for _, name := range []string{"agentdeck.sqlite3", "sessions.sqlite3"} {
		if _, err := os.Stat(filepath.Join(state, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("session-scope created %s: %v", name, err)
		}
	}
	for _, args := range [][]string{
		{},
		{"--scope", "maintenance"},
		{"--scope", "work", "--client", "gemini"},
		{"--scope", "work", "--period", "1y"},
		{"--scope", "work", "--recent-limit", "21"},
		{"--scope", "work", "--generation-id", "not-a-generation"},
		{"--scope", "work", "--as-of", "yesterday"},
	} {
		if exit, _, stderr := run("json", args...); exit != 2 || !bytes.Contains(stderr, []byte(`"command":"desktop.session-scope"`)) {
			t.Fatalf("%v: exit %d stderr %s", args, exit, stderr)
		}
	}
	// A well-formed pin and instant pass validation and still read nothing
	// into existence: an absent state is unavailable, never created.
	exit, stdout, _ = run("json", "--scope", "work", "--generation-id", strings.Repeat("a", 64), "--as-of", "2026-08-13T10:00:00Z")
	if exit != 0 || !bytes.Contains(stdout, []byte(`"generation_id":null`)) {
		t.Fatalf("pinned read of absent state: exit %d %s", exit, stdout)
	}
	if exit, _, _ := run("", "--scope", "work"); exit != 2 {
		t.Fatalf("text output must be rejected, exit %d", exit)
	}
	// --batch answers the scope for every client and period in one envelope,
	// in the fixed all/codex/claude/antigravity × today/7d/30d order, and reads nothing
	// into existence either.
	exit, stdout, stderr = run("json", "--scope", "auxiliary", "--batch", "--as-of", "2026-08-13T10:00:00Z")
	if exit != 0 || len(stderr) != 0 {
		t.Fatalf("batch exit %d stderr %s", exit, stderr)
	}
	var batch struct {
		Command  string                    `json:"command"`
		Data     desktop.SessionScopeBatch `json:"data"`
		Warnings []string                  `json:"warnings"`
		Partial  bool                      `json:"partial"`
	}
	if err := json.Unmarshal(stdout, &batch); err != nil {
		t.Fatalf("decode batch: %v\n%s", err, stdout)
	}
	if batch.Command != "desktop.session-scope-batch" || !batch.Partial || len(batch.Data.Views) != 12 ||
		!reflect.DeepEqual(batch.Warnings, []string{"sessions_unavailable"}) {
		t.Fatalf("batch envelope %+v", batch)
	}
	for index, view := range batch.Data.Views {
		want := desktop.SessionScopeSelection{Scope: "auxiliary", Client: desktop.SessionScopeBatchClients[index/3], Period: desktop.SessionScopeBatchPeriods[index%3]}
		if view.Available || view.Selection == nil || *view.Selection != want {
			t.Fatalf("batch view %d = %+v, want unavailable %+v", index, view, want)
		}
	}
	for _, name := range []string{"agentdeck.sqlite3", "sessions.sqlite3"} {
		if _, err := os.Stat(filepath.Join(state, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("session-scope --batch created %s: %v", name, err)
		}
	}
	for _, args := range [][]string{
		{"--batch"},
		{"--scope", "work", "--batch", "--client", "codex"},
		{"--scope", "work", "--batch", "--period", "7d"},
	} {
		if exit, _, stderr := run("json", args...); exit != 2 || !bytes.Contains(stderr, []byte(`"command":"desktop.session-scope"`)) {
			t.Fatalf("%v: exit %d stderr %s", args, exit, stderr)
		}
	}
}

func TestScanV1OutputIgnoresAppFinalPublication(t *testing.T) {
	// Hold the clock still so the JSON timestamps are included in the byte comparison.
	synctest.Test(t, func(t *testing.T) {
		result := scanruntime.Result{
			RoundID: "fixture",
			Usage:   scanruntime.UsageResult{State: "completed", Changes: map[string]int{"imported": 7}},
			Session: scanruntime.SessionResult{State: "completed"},
		}
		withPublication := result
		withPublication.FinalPublication = &scanruntime.FinalPublicationResult{
			State: scanruntime.FinalPublicationSucceeded, PublicationID: "private-id",
		}
		for _, format := range []string{"text", "json", "ndjson"} {
			for _, scope := range []scanruntime.Scope{scanruntime.ScopeBoth, scanruntime.ScopeUsage, scanruntime.ScopeSession} {
				var before, after bytes.Buffer
				if err := writeScanResult(&before, format, scope, result, false, nil); err != nil {
					t.Fatal(err)
				}
				if err := writeScanResult(&after, format, scope, withPublication, false, nil); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(before.Bytes(), after.Bytes()) {
					t.Errorf("%s %s: App publication metadata changed CLI v1 bytes", format, scope)
				}
			}
		}
	})
}

func TestUsageRoundStreamsBootstrap(t *testing.T) {
	checkUsageRoundStream(t, "desktop.bootstrap", 2, "terminal")
}

// Use the exact CLI domain types, v1 result writer and v2 bootstrap encoder.
// These bounded results exercise independent failures without damaging a DB.
func TestUsageRoundStreamsDomainBoundaries(t *testing.T) {
	issue := []ingest.SourceIssue{{Path: "fixture", Category: "transcript", Reason: "unreadable"}}
	for _, tc := range []struct {
		name                       string
		usageIssues, sessionIssues []ingest.SourceIssue
		usageFailed, sessionFailed bool
	}{
		{"partial", issue, nil, false, false},
		{"session-issue", nil, issue, false, false},
		{"session-failed", nil, nil, false, true},
		{"partial-session-failed", issue, nil, false, true},
		{"usage-failed", nil, nil, true, false},
		{"both-failed", nil, nil, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := scanruntime.Result{RoundID: "controlled-round",
				Usage:   scanruntime.UsageResult{State: "completed", Changes: map[string]int{"malformed": 3}, Issues: tc.usageIssues},
				Session: scanruntime.SessionResult{State: "completed", Issues: tc.sessionIssues}}
			if tc.usageFailed {
				result.Usage.State, result.Usage.ErrorCode = "failed", "scan_failed"
			}
			if tc.sessionFailed {
				result.Session.State, result.Session.ErrorCode = "failed", "scan_failed"
			}
			progress := scanruntime.Progress{Sequence: 2, Stage: "completed",
				Usage: scanruntime.DomainProgress{State: result.Usage.State}, Session: scanruntime.DomainProgress{State: result.Session.State}}
			domainErr := result.ErrorFor(scanruntime.ScopeBoth)
			failed := tc.usageFailed || tc.sessionFailed
			if (domainErr != nil) != failed || (failed && errorExitCode(domainErr) != 1) {
				t.Fatal("domain exit changed")
			}
			warnings := sourceIssueWarnings(result.Usage.Issues, result.Session.Issues)
			if (len(warnings) > 0) != (tc.usageIssues != nil || tc.sessionIssues != nil) {
				t.Fatal("domain warnings changed")
			}
			var scan, bootstrap bytes.Buffer
			if err := writeScanEvent(&scan, "progress", scanruntime.ScopeBoth, progress, false); err != nil {
				t.Fatal(err)
			}
			if err := writeScanResult(&scan, "ndjson", scanruntime.ScopeBoth, result, failed, warnings); err != nil {
				t.Fatal(err)
			}
			encoder := json.NewEncoder(&bootstrap)
			for _, event := range []desktopBootstrapEvent{
				{SchemaVersion: 2, Command: "desktop.bootstrap", Type: "progress", Data: progress},
				{SchemaVersion: 2, Command: "desktop.bootstrap", Type: "terminal", Data: result},
			} {
				if err := encoder.Encode(event); err != nil {
					t.Fatal(err)
				}
			}
			for name, stream := range map[string]*bytes.Buffer{"scan": &scan, "desktop.bootstrap": &bootstrap} {
				lines := bytes.Split(bytes.TrimSpace(stream.Bytes()), []byte("\n"))
				if len(lines) != 2 {
					t.Fatal("expected progress and one terminal")
				}
				var last struct {
					Partial *bool
					Data    struct {
						Usage, Session map[string]json.RawMessage
						RoundID        string `json:"round_id"`
					}
				}
				if err := json.Unmarshal(lines[1], &last); err != nil {
					t.Fatal(err)
				}
				if name == "scan" && (last.Partial == nil || *last.Partial != (failed || len(warnings) > 0) || last.Data.RoundID != "") ||
					name == "desktop.bootstrap" && (last.Partial != nil || last.Data.RoundID != result.RoundID) ||
					(last.Data.Usage["source_issues"] != nil) != (tc.usageIssues != nil) ||
					(last.Data.Session["source_issues"] != nil) != (tc.sessionIssues != nil) ||
					string(last.Data.Usage["changes"]) != `{"malformed":3}` {
					t.Fatalf("unexpected %s terminal", name)
				}
				saveUsageRoundStream(t, name+"-"+tc.name, stream.Bytes())
			}
		})
	}
}
