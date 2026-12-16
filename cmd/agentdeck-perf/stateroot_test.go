package main

import (
	"os"
	"path/filepath"
	"testing"
)

// reportIsolatedRoot answers like an uninstalled build: an isolated root
// beside the sources in the physical HOME.
const reportIsolatedRoot = `printf '{"schema_version":1,"command":"desktop.state-location","data":{"installed":false,"reason":"receipt_missing","state_root":"%s/.agentdeck-dev"},"warnings":[],"partial":false}\n' "$(cd "$HOME" && pwd -P)"`

// fakeStateLocation writes a helper whose desktop state-location runs body;
// any other command fails.
func fakeStateLocation(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agentdeck")
	script := "#!/bin/sh\nif [ \"$1 $2\" != \"desktop state-location\" ]; then exit 64; fi\n" + body + "\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func envelope(root string, installed bool) string {
	return `printf '{"schema_version":1,"command":"desktop.state-location","data":{"installed":` +
		map[bool]string{true: "true", false: "false"}[installed] + `,"reason":"receipt_missing","state_root":"%s"},"warnings":[],"partial":false}\n' "` + root + `"`
}

// The root comes only from the measured binary's own answer and must stay
// inside the batch HOME; every unsupported, refused or malformed answer is an
// error, never a guessed default. An older build without the command keeps
// its documented legacy root.
func TestStateRootFollowsTheMeasuredBinaryAndStaysInTheFixture(t *testing.T) {
	physical := `"$(cd "$HOME" && pwd -P)"`
	for _, test := range []struct {
		name, body, wantBase, source string
		setup                        func(t *testing.T, home string)
	}{
		{name: "isolated", body: reportIsolatedRoot, wantBase: ".agentdeck-dev", source: stateRootReported},
		{name: "legacy build", body: `printf 'Read desktop integration data\n\nUsage:\n  agentdeck desktop [command]\n'`, wantBase: ".agentdeck", source: stateRootLegacy},
		{name: "alias inside home", body: `printf '{"schema_version":1,"command":"desktop.state-location","data":{"installed":false,"state_root":"%s/.agentdeck"}}\n' ` + physical,
			wantBase: ".agentdeck", source: stateRootReported,
			setup: func(t *testing.T, home string) {
				if err := os.Mkdir(filepath.Join(home, ".agentdeck"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(".agentdeck", filepath.Join(home, ".agentdeck-dev")); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "installed program", body: envelope(`$(cd "$HOME" && pwd -P)/.agentdeck`, true)},
		{name: "outside home", body: envelope("/private/tmp/elsewhere/.agentdeck-dev", false)},
		{name: "home itself", body: envelope(`$(cd "$HOME" && pwd -P)`, false)},
		{name: "source root", body: envelope(`$(cd "$HOME" && pwd -P)/.codex`, false)},
		{name: "relative", body: envelope(".agentdeck-dev", false)},
		{name: "unclean", body: envelope(`$(cd "$HOME" && pwd -P)/x/../.agentdeck-dev`, false)},
		{name: "root is a link", body: reportIsolatedRoot, setup: func(t *testing.T, home string) {
			if err := os.Symlink(t.TempDir(), filepath.Join(home, ".agentdeck-dev")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "refused", body: `printf '{"schema_version":1,"command":"desktop.state-location","data":null,"error":{"code":"state_ownership_refused"}}\n'; exit 1`},
		{name: "malformed", body: `printf 'not json\n'`},
		{name: "wrong command", body: `printf '{"schema_version":1,"command":"desktop.snapshot","data":{"state_root":"/x"}}\n'`},
		{name: "empty", body: `:`},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "home")
			if err := os.Mkdir(home, 0o700); err != nil {
				t.Fatal(err)
			}
			if test.setup != nil {
				test.setup(t, home)
			}
			got, err := queryStateLocation(fakeStateLocation(t, test.body), home, "UTC")
			if test.wantBase == "" {
				if err == nil {
					t.Fatalf("accepted %+v", got)
				}
				return
			}
			physicalHome, _ := filepath.EvalSymlinks(home)
			if err != nil || got.Root != filepath.Join(physicalHome, test.wantBase) || got.Source != test.source {
				t.Fatalf("location = %+v, err = %v", got, err)
			}
		})
	}
}

// The real account's state stays protected even when the batch HOME is the
// account home: the shared state-path guard refuses it before any reset.
func TestStateRootRefusesTheProtectedAccountRoot(t *testing.T) {
	if _, err := queryStateLocation(fakeStateLocation(t, envelope(`$(cd "$HOME" && pwd -P)/.agentdeck`, false)), isolatedPerfAccount, "UTC"); err == nil {
		t.Fatal("the account's real state root was accepted as a batch state root")
	}
}

// Worker waits match the root under every spelling the process list shows.
func TestWorkerWaitMatchesEveryStateRootSpelling(t *testing.T) {
	got := pathAliases("/tmp/agentdeck-perf.1/home/.agentdeck-dev")
	for _, want := range []string{"/tmp/agentdeck-perf.1/home/.agentdeck-dev", "/private/tmp/agentdeck-perf.1/home/.agentdeck-dev"} {
		found := false
		for _, alias := range got {
			found = found || alias == want
		}
		if !found {
			t.Fatalf("aliases %v miss %q", got, want)
		}
	}
	if got := pathAliases("/private/tmp/agentdeck-perf.1/x"); len(got) < 2 || got[1] != "/tmp/agentdeck-perf.1/x" {
		t.Fatalf("aliases = %v", got)
	}
	if workerRunning("") {
		t.Fatal("an unbound root matched a worker")
	}
}
