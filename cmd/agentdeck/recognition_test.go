package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
)

func TestScanUnrecognizedChannels(t *testing.T) {
	home, state := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".codex/sessions/x.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const warning = `codex_active ".codex/sessions/x.jsonl": source_format_unrecognized`
	issues := []ingest.SourceIssue{{Path: ".codex/sessions/x.jsonl", Category: "codex_active", Reason: "source_format_unrecognized"}}
	for _, cmd := range []string{"scan", "usage scan", "session scan"} {
		for _, format := range []string{"text", "json", "ndjson"} {
			if format == "ndjson" && cmd != "scan" {
				continue
			}
			var out, stderr bytes.Buffer
			args := append([]string{"--state-dir", state, "--format", format}, strings.Fields(cmd)...)
			if code := execute(args, bytes.NewReader(nil), &out, &stderr); code != 0 || strings.Contains(stderr.String(), "source_format_unrecognized") {
				t.Fatalf("%v exit=%d stderr=%s", args, code, stderr.String())
			}
			waitForBackgroundScan(t, state)
			if format == "text" {
				first := map[string]string{"scan": "Scan partial: usage and sessions. Some sources could not be read.", "usage scan": "USAGE SCAN", "session scan": "Partial session.scan. Some sources could not be read."}[cmd]
				if !strings.Contains(out.String(), first) || !strings.HasSuffix(out.String(), "warnings: "+warning+"\n") {
					t.Fatalf("%s: %s", cmd, out.String())
				}
				continue
			}
			lines := bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n"))
			var envelope struct {
				Command, Type string
				Partial       bool
				Warnings      []string
				Data          json.RawMessage
			}
			if err := json.Unmarshal(lines[len(lines)-1], &envelope); err != nil || !envelope.Partial || envelope.Command != strings.ReplaceAll(cmd, " ", ".") {
				t.Fatalf("%v: %s %v", args, out.String(), err)
			}
			if format == "json" && !slices.Equal(envelope.Warnings, []string{warning}) {
				t.Fatal(envelope.Warnings)
			}
			if format == "ndjson" && (envelope.Type != "result" || strings.Count(out.String(), `"type":"result"`) != 1) {
				t.Fatal(out.String())
			}
			if cmd == "scan" {
				var data scanCommandData
				if err := json.Unmarshal(envelope.Data, &data); err != nil || data.Usage.State != "completed" || data.Session.State != "completed" || !slices.Equal(data.Usage.Issues, issues) || !slices.Equal(data.Session.Issues, issues) {
					t.Fatal(out.String())
				}
			} else if bytes.Contains(envelope.Data, []byte("source_issues")) || bytes.Contains(envelope.Data, []byte("partial")) {
				t.Fatal(out.String())
			}
		}
	}
}

func TestScanUnrecognizedWatchSettles(t *testing.T) {
	home, state := watchOriginFixture(t)
	path := filepath.Join(home, ".codex/sessions/bad.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if event := runOneSessionWatchEvent(t, state); event.Type != "scan_completed" || event.Reason != "source_unreadable" {
		t.Fatal(event)
	}
}
