package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/output"
	"github.com/kitdine/agent-deck/internal/store"
)

func residentCommandFixture(t *testing.T) (desktop.Service, *store.Store) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, "state")
	core, err := store.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = core.Close() })
	sessions, err := store.OpenSessions(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sessions.Close() })
	oldNow, oldLocation := desktopNow, displayLocation
	t.Cleanup(func() { desktopNow, displayLocation = oldNow, oldLocation })
	desktopNow = func() time.Time { return time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC) }
	displayLocation = func() *time.Location { return time.UTC }
	return desktop.Service{Home: home, StateRoot: root, Now: desktopNow, Location: time.UTC, RegistrationProbe: doctorRegistrationProbe}, core
}

type residentCommandEnvelope struct {
	SchemaVersion int             `json:"schema_version"`
	Command       string          `json:"command"`
	Data          json.RawMessage `json:"data"`
	Partial       bool            `json:"partial"`
	Warnings      []string        `json:"warnings"`
}

func runResidentReadCommand(t *testing.T, root string, args ...string) residentCommandEnvelope {
	t.Helper()
	var stdout, stderr bytes.Buffer
	argv := append([]string{"--state-dir", root, "--format", "json", "desktop"}, args...)
	if exit := execute(argv, bytes.NewReader(nil), &stdout, &stderr); exit != 0 || stderr.Len() != 0 {
		t.Fatalf("%v: exit=%d stderr=%s", args, exit, &stderr)
	}
	var envelope residentCommandEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil || envelope.SchemaVersion != output.SchemaVersion {
		t.Fatalf("%v: invalid output envelope: schema=%d err=%v", args, envelope.SchemaVersion, err)
	}
	return envelope
}

func TestResidentReadDesktopSnapshotCompatibility(t *testing.T) {
	s, core := residentCommandFixture(t)
	ctx := t.Context()
	request := desktop.Request{WireVersion: desktop.WireVersion, RecentLimit: 1}
	published, err := s.PublishServingSnapshot(ctx, request, false)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.StateRoot, "desktop-serving-snapshot.json")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	v1 := runResidentReadCommand(t, s.StateRoot, "snapshot", "--wire-version", "1", "--recent-limit", "1")
	var snapshot desktop.Snapshot
	if err := json.Unmarshal(v1.Data, &snapshot); err != nil || v1.Command != "desktop.snapshot" ||
		snapshot.WireVersion != desktop.WireVersion || snapshot.Health.Checks == nil {
		t.Fatalf("v1 snapshot contract changed: %s, wire %d, err %v", v1.Command, snapshot.WireVersion, err)
	}
	readV2 := func() desktop.ServingSnapshot {
		t.Helper()
		envelope := runResidentReadCommand(t, s.StateRoot, "snapshot", "--wire-version", "2", "--recent-limit", "1")
		var got desktop.ServingSnapshot
		if err := json.Unmarshal(envelope.Data, &got); err != nil || envelope.Command != "desktop.serving" ||
			got.Header.WireVersion != desktop.ServingWireVersion || got.Payload.SchemaVersion != 1 || got.Payload.Command != "desktop.snapshot" ||
			got.Payload.Data.WireVersion != desktop.WireVersion || got.Payload.Data.Health.Checks == nil ||
			envelope.Partial != got.Payload.Partial || !reflect.DeepEqual(envelope.Warnings, got.Payload.Warnings) {
			t.Fatalf("v2 snapshot contract changed: command=%s, header=%+v, err=%v", envelope.Command, got.Header, err)
		}
		return got
	}
	if got := readV2(); got.Header != published.Header {
		t.Fatalf("v2 CLI did not reuse publication: got %+v, want %+v", got.Header, published.Header)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, contents) {
		t.Fatalf("snapshot read changed the file: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := readV2(); got.Header.PublicationID == "" || got.Header.PublicationID == published.Header.PublicationID ||
		got.Header.SessionPrepared || got.Payload.Data.Sessions.Available || !got.Payload.Partial {
		t.Fatalf("CLI miss did not return a today-only result: %+v", got.Header)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("CLI fallback published a file: %v", err)
	}
	if after, err := store.ReadServingGeneration(ctx, s.StateRoot); err != nil || after != published.Header.Generation {
		t.Fatalf("CLI reads changed the committed generation: %+v, %v", after, err)
	}
	if _, err := core.Exec(ctx, "UPDATE schema_metadata SET version=?", store.CurrentSchemaVersion+1); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	argv := []string{"--state-dir", s.StateRoot, "--format", "json", "desktop", "snapshot", "--wire-version", "2"}
	exit := execute(argv, bytes.NewReader(nil), &stdout, &stderr)
	var failure output.Envelope
	if err := json.Unmarshal(stderr.Bytes(), &failure); err != nil || exit != 1 || stdout.Len() != 0 ||
		failure.Error == nil || failure.Error.Code != store.ErrSchemaAhead.Code {
		t.Fatalf("CLI masked schema ahead: exit=%d stderr=%s decode=%v", exit, &stderr, err)
	}
}

func TestResidentReadDesktopSessionScopeCompatibility(t *testing.T) {
	s, _ := residentCommandFixture(t)
	ctx := t.Context()
	instant := s.Now().Add(-2 * time.Hour)
	request := desktop.SessionScopeRequest{Scope: "work", Client: "all", Period: "today", RecentLimit: 1, AsOf: instant}
	want, err := s.SessionScopeBatch(ctx, request)
	if err != nil || len(want.Views) != 12 || want.Views[0].GenerationID == nil {
		t.Fatalf("could not verify fixture batch: views=%d err=%v", len(want.Views), err)
	}
	request.GenerationID = *want.Views[0].GenerationID
	args := []string{"session-scope", "--scope", "work", "--as-of", instant.Format(time.RFC3339Nano), "--recent-limit", "1", "--generation-id", request.GenerationID}
	envelope := runResidentReadCommand(t, s.StateRoot, append(args, "--batch")...)
	var batch desktop.SessionScopeBatch
	if err := json.Unmarshal(envelope.Data, &batch); err != nil || envelope.Command != "desktop.session-scope-batch" ||
		envelope.Partial || len(envelope.Warnings) != 0 || !reflect.DeepEqual(batch, want) {
		t.Fatalf("batch command differs from committed reads: %s partial=%v warnings=%v err=%v", envelope.Command, envelope.Partial, envelope.Warnings, err)
	}
	envelope = runResidentReadCommand(t, s.StateRoot, args...)
	var single desktop.SessionScopeView
	if err := json.Unmarshal(envelope.Data, &single); err != nil || envelope.Command != "desktop.session-scope" ||
		envelope.Partial || len(envelope.Warnings) != 0 || !reflect.DeepEqual(single, want.Views[0]) {
		t.Fatalf("single command differs from the pinned batch view: %s partial=%v warnings=%v err=%v", envelope.Command, envelope.Partial, envelope.Warnings, err)
	}
}
