package usage

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

const genTestCommit = "f2479cc704f6e63d5510929d30ce8e11ffe43467"

func legacyFallbackFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("../../tools/genprices/litellm-rc1-fallback.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestRecordedLiteLLMCommit covers the check-path discovery that replaced the
// Makefile's python3 subprocess, including the failure modes that must not
// silently fall back to a different pin.
func TestRecordedLiteLLMCommit(t *testing.T) {
	generated := legacyFallbackFixture(t)
	got, err := RecordedLiteLLMCommit(generated)
	if err != nil || got != genTestCommit {
		t.Fatalf("RecordedLiteLLMCommit(generated) = %q, %v; want %q", got, err, genTestCommit)
	}
	// The current artifact identifies its byte-pinned models.dev source.
	origin, retrieved, err := modelsDevBundleOrigin(bundledCatalog)
	if err != nil || origin.ContentSHA256 != "25edf090fbd187ba0b1e3c8a50868983ae9e547693c5d3fb77e8d89e989b9b0c" ||
		retrieved.Format(time.RFC3339) != "2026-11-30T14:26:17Z" {
		t.Fatalf("bundled models.dev provenance = %+v, %v, %v", origin, retrieved, err)
	}

	for _, test := range []struct{ name, data, wantErr string }{
		{"malformed json", "{not json", "read recorded LiteLLM commit"},
		{"no generated_from", `{"models":{}}`, "records no litellm entry"},
		{"no litellm kind", `{"generated_from":[{"kind":"curated"}]}`, "records no litellm entry"},
		{"ambiguous", `{"generated_from":[{"kind":"litellm","commit_sha":"` + genTestCommit + `"},{"kind":"litellm","commit_sha":"` + genTestCommit + `"}]}`, "ambiguous"},
		{"invalid sha", `{"generated_from":[{"kind":"litellm","commit_sha":"main"}]}`, "invalid pinned LiteLLM commit"},
		{"empty sha", `{"generated_from":[{"kind":"litellm","commit_sha":""}]}`, "invalid pinned LiteLLM commit"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := RecordedLiteLLMCommit([]byte(test.data))
			if err == nil {
				t.Fatalf("accepted %s; check mode would compare against the wrong input", test.name)
			}
			if !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("wrong error for %s: %v (want substring %q)", test.name, err, test.wantErr)
			}
		})
	}
}
