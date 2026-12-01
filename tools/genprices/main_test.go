package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	fixedSnapshot   = "models-dev-20261130.json.gz"
	fixedTimestamp  = "2026-11-30T14:26:17Z"
	bundledArtifact = "../../internal/usage/model-prices.json"
	officialRules   = "../../internal/usage/price-rules-v2.json"
)

func TestCheckedInModelsDevArtifactIsReproducible(t *testing.T) {
	if err := runModelsDev(fixedSnapshot, fixedTimestamp, bundledArtifact, officialRules, "litellm-rc1-fallback.json", "", true); err != nil {
		t.Fatal(err)
	}
}

func TestGeneratorKeepsExistingArtifactOnFailedCheckOrInvalidInput(t *testing.T) {
	out := filepath.Join(t.TempDir(), "catalog.json")
	sentinel := []byte("different artifact\n")
	if err := os.WriteFile(out, sentinel, 0600); err != nil {
		t.Fatal(err)
	}
	if err := runModelsDev(fixedSnapshot, fixedTimestamp, out, officialRules, "litellm-rc1-fallback.json", "", true); err == nil {
		t.Fatal("changed artifact passed")
	}
	invalid := filepath.Join(t.TempDir(), "snapshot.json")
	if err := os.WriteFile(invalid, []byte(`{"openai":{"models":{"fixture":{"cost":{"input":-1,"output":2}}}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runModelsDev(invalid, fixedTimestamp, out, officialRules, "litellm-rc1-fallback.json", "", false); err == nil {
		t.Fatal("invalid snapshot generated a catalog")
	}
	if data, err := os.ReadFile(out); err != nil || !bytes.Equal(sentinel, data) {
		t.Fatalf("existing artifact overwritten: %q, %v", data, err)
	}

	rules, err := os.ReadFile(officialRules)
	if err != nil {
		t.Fatal(err)
	}
	rules = bytes.Replace(rules, []byte("openai.codex.guardian.free.2026-10-06"), []byte("openai.codex.guardian.free.2026-10-07"), 1)
	changedRules := filepath.Join(t.TempDir(), "rules.json")
	if err := os.WriteFile(changedRules, rules, 0600); err != nil {
		t.Fatal(err)
	}
	if err := runModelsDev(fixedSnapshot, fixedTimestamp, out, officialRules, "litellm-rc1-fallback.json", "", false); err != nil {
		t.Fatal(err)
	}
	generated, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if err := runModelsDev(fixedSnapshot, fixedTimestamp, out, changedRules, "litellm-rc1-fallback.json", "", true); err == nil {
		t.Fatal("changed official rules did not invalidate the generated artifact")
	}
	if data, err := os.ReadFile(out); err != nil || !bytes.Equal(generated, data) {
		t.Fatalf("check rewrote the artifact: %v", err)
	}
}

func TestRefreshRequiresRemovedModelsInCompiledFallback(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "catalog.json")
	previous := filepath.Join(dir, "previous.json")
	const retired = "fixture-removed-model-2026-01-01"
	old := []byte(`{"models":{"gpt-6.2-sol":{"prices_per_million":{"input":"2"}},"` + retired + `":{"prices_per_million":{"input":"2"}}}}`)
	sentinel := []byte("existing output\n")
	if err := os.WriteFile(previous, old, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, sentinel, 0600); err != nil {
		t.Fatal(err)
	}
	err := runModelsDev(fixedSnapshot, fixedTimestamp, out, officialRules, "litellm-rc1-fallback.json", previous, false)
	if err == nil || !strings.Contains(err.Error(), "need compiled fallback rows: "+retired) {
		t.Fatalf("refresh without the removed model: %v", err)
	}
	if got, err := os.ReadFile(out); err != nil || !bytes.Equal(got, sentinel) {
		t.Fatalf("failed refresh overwrote the output: %v", err)
	}
	legacy, err := os.ReadFile("litellm-rc1-fallback.json")
	if err != nil {
		t.Fatal(err)
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(legacy, &envelope); err != nil {
		t.Fatal(err)
	}
	var models map[string]json.RawMessage
	if err := json.Unmarshal(envelope["models"], &models); err != nil {
		t.Fatal(err)
	}
	models[retired] = json.RawMessage(`{"provider":"openai","effective_from":"2026-01-01T00:00:00Z","source_url":"https://models.dev/api.json","prices_per_million":{"input":"2"}}`)
	envelope["models"], err = json.Marshal(models)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err = json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	fallback := filepath.Join(dir, "fallback.json")
	if err := os.WriteFile(fallback, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	if err := runModelsDev(fixedSnapshot, fixedTimestamp, out, officialRules, fallback, previous, false); err != nil {
		t.Fatal(err)
	}
	if err := runModelsDev(fixedSnapshot, fixedTimestamp, out, officialRules, fallback, "", true); err != nil {
		t.Fatalf("refresh cannot be reproduced from its pinned inputs: %v", err)
	}
	generated, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	// The next refresh must retain a model carried by the previous fallback.
	err = runModelsDev(fixedSnapshot, fixedTimestamp, out, officialRules, "litellm-rc1-fallback.json", out, false)
	if err == nil || !strings.Contains(err.Error(), "need compiled fallback rows: "+retired) {
		t.Fatalf("second refresh dropped the previously retained model: %v", err)
	}
	if got, err := os.ReadFile(out); err != nil || !bytes.Equal(got, generated) {
		t.Fatalf("failed second refresh overwrote the output: %v", err)
	}

}

func TestGeneratorRejectsFallbackRowsSharingAPriceKey(t *testing.T) {
	data, err := os.ReadFile("litellm-rc1-fallback.json")
	if err != nil {
		t.Fatal(err)
	}
	const row = `{"provider":"anthropic","effective_from":"2026-01-01T00:00:00Z","source_url":"https://models.dev/api.json","prices_per_million":{"input":"2"}}`
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(data, &envelope); err != nil {
		t.Fatal(err)
	}
	var models map[string]json.RawMessage
	if err := json.Unmarshal(envelope["models"], &models); err != nil {
		t.Fatal(err)
	}
	models["claude-fixture-4-5"], models["claude-fixture-4.5"] = json.RawMessage(row), json.RawMessage(row)
	if envelope["models"], err = json.Marshal(models); err != nil {
		t.Fatal(err)
	}
	if data, err = json.Marshal(envelope); err != nil {
		t.Fatal(err)
	}
	fallback := filepath.Join(t.TempDir(), "fallback.json")
	if err := os.WriteFile(fallback, data, 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "catalog.json")
	err = runModelsDev(fixedSnapshot, fixedTimestamp, out, officialRules, fallback, "", false)
	if err == nil || !strings.Contains(err.Error(), "claude-fixture-4-5 and claude-fixture-4.5 share the price key") {
		t.Fatalf("fallback rows sharing a price key: %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("rejected catalog was written: %v", err)
	}
}
