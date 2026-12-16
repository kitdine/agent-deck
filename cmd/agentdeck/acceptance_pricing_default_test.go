//go:build !pricingacceptance

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/usage"
)

func TestDefaultPricingAcceptanceIgnoresFixture(t *testing.T) {
	if home := os.Getenv("AGENTDECK_TEST_PRICING_DEFAULT_HOME"); home != "" {
		t.Setenv("HOME", home)
		var stdout, stderr bytes.Buffer
		// The root accepts zero arguments, so Cobra reports an argument
		// count error for unknown subcommands. Check dispatch independently.
		root := newRootCommandWithError(strings.NewReader(""), &stdout, &stderr)
		if found, _, _ := root.Find([]string{"acceptance"}); found != root {
			t.Fatal("default command tree registered acceptance")
		}
		if code := execute([]string{"acceptance"}, strings.NewReader(""), &stdout, &stderr); code != 2 || stderr.Len() == 0 {
			t.Fatalf("default build recognized the acceptance command: code %d, %s", code, &stderr)
		}
		table, err := usage.CurrentModelIdentities()
		if err != nil || len(table.Entries) != 1 || table.Entries[0].Label != "codex-auto-review" {
			t.Fatalf("default build used a fixture table: %+v, %v", table, err)
		}
		if delta := time.Since(commandNow()); delta < -time.Second || delta > time.Minute || time.Local.String() == "UTC" {
			t.Fatal("default build used the fixture clock or time zone")
		}
		return
	}
	tempRoot := os.TempDir()
	if runtime.GOOS == "darwin" {
		tempRoot = "/private/tmp"
	}
	home, err := os.MkdirTemp(tempRoot, "agentdeck-menubar-acceptance.")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	directory := filepath.Join(home, ".agentdeck-acceptance")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"clock.json":            `{"schema_version":1,"now":"2027-01-02T12:00:00Z","time_zone":"UTC"}`,
		"model-identities.json": `{"schema_version":1,"entries":[{"id":"fixture.default","client":"codex","label":"fixture-default","state":"display_name","sources":[{"url":"https://example.invalid/fixture","revision":"fixture","verified_on":"2026-08-18","kind":"upstream_code"}],"public_statements":[],"intervals":[]}]}`,
	} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(t.Context(), executable, "-test.run=^TestDefaultPricingAcceptanceIgnoresFixture$", "-test.v")
	child.Dir = home
	child.Env = []string{
		"HOME=" + home, "PATH=/usr/bin:/bin", "TMPDIR=" + os.TempDir(), "TZ=America/Los_Angeles",
		"AGENTDECK_TEST_PRICING_DEFAULT_HOME=" + home,
	}
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatalf("default helper process: %v\n%s", err, output)
	}
}
