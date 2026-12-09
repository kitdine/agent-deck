package extension

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/store"
)

func TestAntigravityExtensionsUseAllowlistedNativeLayers(t *testing.T) {
	ctx := t.Context()
	home, workdir := t.TempDir(), t.TempDir()
	config := filepath.Join(home, ".gemini", "config")
	parent := filepath.Join(workdir, ".agents")
	write := func(path, contents string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(config, "config.json"), `{"plugins":{"user-plugin":{"version":"2.1.0","enabled":true,"token":"FauxPrivateConfigValue"}},"skills":{"user-configured":{"enabled":false}},"hooks":{"not-an-extension":{"command":"FauxNativeCommand"}}}`)
	write(filepath.Join(config, "plugins.json"), `{"plugins":{"configured-plugin":{"version":"3.0.0"}}}`)
	write(filepath.Join(config, "skills.json"), `{"skills":{"configured-skill":{"enabled":true}}}`)
	write(filepath.Join(config, "mcp_config.json"), `{"mcpServers":{"user-server":{"command":"FauxNativeCommand","args":["FauxPrivateArgument"]}},"plugins":["unsupported-section"]}`)
	write(filepath.Join(config, "skills", "native-skill", "SKILL.md"), "FauxPrivateInstructions")
	write(filepath.Join(config, "plugins", "native-plugin", "data"), "FauxPluginContent")
	write(filepath.Join(home, ".gemini", "antigravity", "mcp_config.json"), `{"mcpServers":{"app-server":{"url":"https://example.invalid/FauxPrivateEndpoint"}}}`)
	write(filepath.Join(home, ".gemini", "settings.json"), `{"mcpServers":{"gemini-cli-only":{}}}`)
	write(filepath.Join(home, ".gemini", "oauth_creds.json"), `{"private":"FauxPrivateCredential"}`)
	write(filepath.Join(parent, "mcp_config.json"), `{"mcpServers":{"project-native":{"enabled":true,"version":"1.0.0"}}}`)
	write(filepath.Join(workdir, ".agent", "mcp_config.json"), `{"mcpServers":{"project-native":{"enabled":false,"version":"9.0.0"}}}`)
	write(filepath.Join(workdir, "_agents", "skills", "underscore-skill", "SKILL.md"), "FauxPrivateInstructions")
	write(filepath.Join(workdir, "_agent", "plugins", "underscore-plugin", "data"), "FauxPluginContent")
	write(filepath.Join(parent, "hooks.json"), `{"mcpServers":{"lifecycle-only":{}}}`)
	write(filepath.Join(parent, "rules", "SKILL.md"), "FauxPrivateInstructions")
	write(filepath.Join(workdir, "GEMINI.md"), "FauxPrivateInstructions")

	// A symlink to another allowed-looking path cannot authorize discovery.
	outside := filepath.Join(home, ".t3", "userdata", "providers", "antigravity", "antigravity-acp")
	write(filepath.Join(outside, "SKILL.md"), "FauxPrivateACP")
	if err := os.Symlink(outside, filepath.Join(config, "skills", "outside")); err != nil {
		t.Fatal(err)
	}
	outsideConfig := filepath.Join(outside, "mcp.json")
	write(outsideConfig, `{"mcpServers":{"hardlinked":{}}}`)
	hardlink := filepath.Join(workdir, "_agents", "mcp_config.json")
	if err := os.Link(outsideConfig, hardlink); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	found, err := Scan(ctx, db, home, workdir)
	if err != nil || found.Found != 11 || !slices.Contains(found.Diagnostics, "antigravity_extension_duplicate_id") ||
		!slices.Contains(found.Diagnostics, antigravityUnreadable) {
		t.Fatalf("native inventory scan = %+v, %v", found, err)
	}
	values, err := List(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]DTO)
	for _, value := range values {
		if value.Client != "antigravity" || value.Managed || !slices.Equal(value.Capabilities, []string{ReadOnlyCapability}) || value.Fingerprint == "" {
			t.Fatalf("unverified capabilities or fingerprint: %+v", value)
		}
		got[value.ID] = value
	}
	for _, id := range []string{"plugin:user:user-plugin", "skill:user:user-configured", "plugin:user:configured-plugin",
		"skill:user:configured-skill", "mcp:user:user-server", "skill:user:native-skill", "plugin:user:native-plugin",
		"mcp:user:app-server", "mcp:project:project-native", "skill:project:underscore-skill", "plugin:project:underscore-plugin"} {
		if _, ok := got["antigravity:"+id]; !ok {
			t.Fatalf("missing native ID %s: %+v", id, got)
		}
	}
	projectID := "antigravity:mcp:project:project-native"
	if value := got[projectID]; value.Enabled != "enabled" || value.Version != "1.0.0" ||
		!slices.Equal(value.Diagnostics, []string{antigravityDuplicateID}) {
		t.Fatalf("native precedence = %+v", value)
	}
	if _, err := Adopt(ctx, db, projectID); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("adopting a native read-only extension: %v", err)
	}
	if err := SetEnabled(ctx, db, projectID, false); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("disabling a native read-only extension: %v", err)
	}
	if err := Release(ctx, db, projectID); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("releasing a native read-only extension: %v", err)
	}
	blocked, err := Doctor(ctx, db, home, workdir)
	if err != nil || blocked.DiscoveryStatus != "failed" || blocked.StaleInventory != nil ||
		!slices.Equal(blocked.Diagnostics, []string{antigravityUnreadable}) {
		t.Fatalf("native doctor with rejected hardlink = %+v, %v", blocked, err)
	}
	if err := os.Remove(hardlink); err != nil {
		t.Fatal(err)
	}
	report, err := Doctor(ctx, db, home, workdir)
	if err != nil || report.Reason != "extension_duplicate_id" || !slices.Equal(report.DuplicateIDs, []string{projectID}) {
		t.Fatalf("native doctor = %+v, %v", report, err)
	}
	wire, err := json.Marshal([]any{found, values, report})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(wire), "Faux") {
		t.Fatalf("native inventory copied source content: %s", wire)
	}
	if next, err := Scan(ctx, db, home, workdir); err != nil || next.Updated != 0 || next.Unchanged != len(values) {
		t.Fatalf("unchanged iteration = %+v, %v", next, err)
	}

	// A malformed config leaves its last verified rows intact.
	write(filepath.Join(config, "config.json"), `{"plugins":`)
	result, err := Scan(ctx, db, home, workdir)
	if err != nil || result.Found != len(values)-2 || result.Removed != 0 ||
		!slices.Contains(result.Diagnostics, antigravityInvalidConfig) {
		t.Fatalf("malformed discovery = %+v, %v", result, err)
	}
	if current, err := List(ctx, db); err != nil || !reflect.DeepEqual(current, values) {
		t.Fatalf("malformed discovery changed inventory: %+v, %v", current, err)
	}

	// A single bad entry keeps its previous row while other valid entries
	// in the same config can be added or confirmed absent.
	write(filepath.Join(config, "config.json"), `{"plugins":{"user-plugin":false,"new-plugin":{}}}`)
	result, err = Scan(ctx, db, home, workdir)
	if err != nil || result.Found != len(values)-1 || result.Added != 1 || result.Removed != 1 ||
		!slices.Contains(result.Diagnostics, antigravityInvalidMetadata) {
		t.Fatalf("invalid metadata discovery = %+v, %v", result, err)
	}
	const retainedID = "antigravity:plugin:user:user-plugin"
	if retained, err := Show(ctx, db, retainedID); err != nil || !reflect.DeepEqual(retained, got[retainedID]) {
		t.Fatalf("invalid metadata changed retained inventory: %+v, %v", retained, err)
	}
}

// Antigravity records a plugin both as an entry in its configuration and as a
// directory, and can hold one MCP server in both user files. Those repeat one
// definition; only entries that differ are duplicates.
func TestAntigravityRepeatedDefinitionsAreNotDuplicates(t *testing.T) {
	home := t.TempDir()
	config := filepath.Join(home, ".gemini", "config")
	write := func(path, contents string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(config, "config.json"), `{"plugins":{"installed":{"enabled":true},"two-configs":{"enabled":true}}}`)
	write(filepath.Join(config, "plugins.json"), `{"plugins":{"two-configs":{"enabled":false}}}`)
	write(filepath.Join(config, "plugins", "installed", "data"), "FauxPluginContent")
	write(filepath.Join(config, "plugins", "directory-only", "data"), "FauxPluginContent")
	write(filepath.Join(config, "mcp_config.json"), `{"mcpServers":{"same":{"command":"FauxCommand","args":["a"]},"different":{"command":"FauxCommand"}}}`)
	write(filepath.Join(home, ".gemini", "antigravity", "mcp_config.json"), "{\n  \"mcpServers\": {\n    \"same\": {\"args\": [\"a\"], \"command\": \"FauxCommand\"},\n    \"different\": {\"command\": \"FauxOtherCommand\"}\n  }\n}")

	discovered := scanAntigravityExtensions(home, "")
	items, _ := discovered.inventory(nil)
	for id, want := range map[string]struct {
		enabled   string
		duplicate bool
	}{
		"antigravity:plugin:user:installed":      {"enabled", false},
		"antigravity:plugin:user:directory-only": {unknown, false},
		"antigravity:plugin:user:two-configs":    {"disabled", true}, // plugins.json is read first
		"antigravity:mcp:user:same":              {unknown, false},
		"antigravity:mcp:user:different":         {unknown, true},
	} {
		item, ok := items[id]
		if !ok {
			t.Fatalf("%s was not discovered: %v", id, items)
		}
		if item.Enabled != want.enabled || slices.Contains(item.Diagnostics, antigravityDuplicateID) != want.duplicate {
			t.Fatalf("%s = enabled %q diagnostics %v, want enabled %q duplicate %v", id, item.Enabled, item.Diagnostics, want.enabled, want.duplicate)
		}
	}
	if len(items) != 5 {
		t.Fatalf("discovered %d items, want 5: %v", len(items), items)
	}
}
