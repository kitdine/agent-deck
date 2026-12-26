package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"

	"github.com/kitdine/agent-deck/internal/store"
)

// The helper emits the current core schema in every serving publication.
// A native consumer left behind rejects all real data, even if its synthetic
// fixtures and the Go schema migration tests pass independently.
func TestNativeServingReaderSupportsCurrentCoreSchema(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("..", "..", "apps", "macos", "AgentDeckShared", "DesktopWire.swift"))
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`maximumSupportedCoreSchema\s*=\s*(\d+)`).FindSubmatch(source)
	if len(match) != 2 {
		t.Fatal("native serving schema limit not found")
	}
	supported, err := strconv.Atoi(string(match[1]))
	const wantSchema = 45
	if err != nil || supported != wantSchema || store.CurrentSchemaVersion != wantSchema {
		t.Fatalf("native serving reader supports schema %d, helper emits %d, want both at %d", supported, store.CurrentSchemaVersion, wantSchema)
	}
}

// The session index has its own limit: raising only the core limit would leave
// the native reader rejecting every publication, or accepting an older pair.
func TestNativeServingReaderRequiresCurrentSessionStorage(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("..", "..", "apps", "macos", "AgentDeckShared", "DesktopWire.swift"))
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`supportedSessionSchema\s*=\s*(\d+)`).FindSubmatch(source)
	if len(match) != 2 {
		t.Fatal("native session schema not found")
	}
	const wantSchema = 2
	if supported, err := strconv.Atoi(string(match[1])); err != nil || supported != wantSchema || store.ServingStorageVersion != wantSchema {
		t.Fatalf("native serving reader supports session schema %d, helper emits %d, want both at %d", supported, store.ServingStorageVersion, wantSchema)
	}
	// The limit counts only if validation compares the decoded value with it.
	checks := regexp.MustCompile(`generation\.sessionSchema\s*==\s*(\S+?),`).FindAllSubmatch(source, -1)
	if len(checks) != 1 || string(checks[0][1]) != "DesktopServingGenerationV2.supportedSessionSchema" {
		t.Fatalf("native validation of session_schema: %q", checks)
	}
}
