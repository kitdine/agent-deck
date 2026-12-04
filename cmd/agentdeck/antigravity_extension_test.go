package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/kitdine/agent-deck/internal/extension"
)

func TestAntigravityExtensionScanRetainsUnavailableSource(t *testing.T) {
	home, state, workdir := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(workdir)
	checkNoLaunch := stubAntigravityExecutable(t)
	defer checkNoLaunch()

	run := func(target any, args ...string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		command := append([]string{"--state-dir", state, "--format", "json", "extension"}, args...)
		if exit := execute(command, bytes.NewReader(nil), &stdout, &stderr); exit != 0 {
			t.Fatalf("%v: exit %d, stdout=%s, stderr=%s", args, exit, &stdout, &stderr)
		}
		for _, output := range [][]byte{stdout.Bytes(), stderr.Bytes()} {
			if bytes.Contains(output, []byte("FauxPrivateMCPCommand")) {
				t.Fatalf("%v exposed native config content", args)
			}
		}
		envelope := struct {
			Data any `json:"data"`
		}{Data: target}
		if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
			t.Fatalf("%v: decode: %v", args, err)
		}
	}
	scan := func() extension.Result {
		t.Helper()
		var result extension.Result
		run(&result, "scan")
		return result
	}
	doctor := func() extension.DoctorReport {
		t.Helper()
		var report extension.DoctorReport
		run(&report, "doctor")
		return report
	}
	list := func() []extension.DTO {
		t.Helper()
		var items []extension.DTO
		run(&items, "list", "--client", "antigravity")
		return items
	}

	const retainedID = "antigravity:mcp:user:retained"
	const observedID = "antigravity:mcp:user:observed"
	const unavailable = "antigravity_extension_source_unavailable"
	config := filepath.Join(home, ".gemini", "config", "mcp_config.json")
	app := filepath.Join(home, ".gemini", "antigravity", "mcp_config.json")
	writeCohortFile(t, config, `{"mcpServers":{"retained":{"version":"1.0","enabled":true,"command":"FauxPrivateMCPCommand"}}}`)
	writeCohortFile(t, app, `{"mcpServers":{"removed":{}}}`)
	if initial := scan(); initial.Found != 2 || initial.Added != 2 {
		t.Fatalf("initial scan: %+v", initial)
	}
	if report := doctor(); report.DiscoveryStatus != "ok" || report.Reason != "" {
		t.Fatalf("initial doctor: %+v", report)
	}
	var original extension.DTO
	run(&original, "show", retainedID)

	// The unprivileged path exercises EACCES. A privileged test runner can
	// still exercise open failure with a directory at the same config path.
	if err := os.Chmod(config, 0); err != nil {
		t.Fatal(err)
	}
	restore := func() {
		t.Helper()
		if err := os.Chmod(config, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if file, err := os.Open(config); err == nil {
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		saved := config + ".saved"
		if err := os.Rename(config, saved); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(config, 0o700); err != nil {
			t.Fatal(err)
		}
		restore = func() {
			t.Helper()
			if err := os.Remove(config); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(saved, config); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(config, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	} else if !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	if report := doctor(); report.DiscoveryStatus != "failed" || report.Reason != "extension_discovery_failed" ||
		report.StaleInventory != nil || report.MissingPaths != nil || report.RecoveryCommand != nil ||
		report.ActionKind != "manual_prerequisite" || report.ManualPrerequisite == nil ||
		*report.ManualPrerequisite != "prereq_extension_discovery_failed" ||
		!slices.Contains(report.Diagnostics, unavailable) {
		t.Errorf("doctor during source failure: %+v", report)
	}
	if partial := scan(); partial.Found != 1 || partial.Unchanged != 1 || partial.Removed != 0 ||
		!slices.Contains(partial.Diagnostics, unavailable) {
		t.Errorf("scan after losing access to only the config: %+v", partial)
	}
	if items := list(); len(items) != 2 || !reflect.DeepEqual(items[1], original) {
		t.Errorf("inventory after losing access to only the config: %+v", items)
	}

	writeCohortFile(t, app, `{"mcpServers":{"retained":{"version":"9.0"},"observed":{}}}`)
	if partial := scan(); partial.Found != 1 || partial.Added != 1 || partial.Removed != 1 || partial.Updated != 0 ||
		!slices.Contains(partial.Diagnostics, unavailable) {
		t.Errorf("scan during source failure: %+v", partial)
	}
	if items := list(); len(items) != 2 || items[0].ID != observedID || !reflect.DeepEqual(items[1], original) {
		t.Fatalf("inventory during source failure: %+v", items)
	}

	restore()
	writeCohortFile(t, app, `{"mcpServers":{"observed":{}}}`)
	writeCohortFile(t, config, `{"mcpServers":{"retained":{"version":"2.0","enabled":false}}}`)
	if recovered := scan(); recovered.Found != 2 || recovered.Updated != 2 || recovered.Removed != 0 || len(recovered.Diagnostics) != 0 {
		t.Fatalf("scan after restoration: %+v", recovered)
	}
	var restored extension.DTO
	run(&restored, "show", retainedID)
	if restored.Version != "2.0" || restored.Enabled != "disabled" || restored.Fingerprint == original.Fingerprint {
		t.Fatalf("restored inventory did not use current metadata: %+v", restored)
	}

	writeCohortFile(t, config, `{"mcpServers":`)
	if invalid := scan(); invalid.Found != 1 || invalid.Removed != 0 ||
		!slices.Contains(invalid.Diagnostics, "antigravity_extension_config_invalid") {
		t.Fatalf("scan with invalid config: %+v", invalid)
	}
	if items := list(); len(items) != 2 || !reflect.DeepEqual(items[1], restored) {
		t.Fatalf("inventory with invalid config: %+v", items)
	}

	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	if report := doctor(); report.DiscoveryStatus != "ok" || report.Reason != "extension_stale_inventory" ||
		!slices.Equal(report.StaleInventory, []string{retainedID}) || !slices.Equal(report.MissingPaths, report.StaleInventory) ||
		report.RecoveryCommand == nil || *report.RecoveryCommand != "agentdeck extension scan" {
		t.Fatalf("doctor after confirmed absence: %+v", report)
	}
	if removed := scan(); removed.Found != 1 || removed.Removed != 1 || len(removed.Diagnostics) != 0 {
		t.Fatalf("scan after confirmed absence: %+v", removed)
	}
	if items := list(); len(items) != 1 || items[0].ID != observedID {
		t.Fatalf("inventory after confirmed absence: %+v", items)
	}
	if report := doctor(); report.DiscoveryStatus != "ok" || report.Reason != "" || len(report.StaleInventory) != 0 {
		t.Fatalf("doctor after synchronization: %+v", report)
	}
}
