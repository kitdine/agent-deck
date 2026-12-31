package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/watch"
)

const antigravityCheckpoint = "SELECT group_concat(key||'='||value) FROM (SELECT key,value FROM settings WHERE key LIKE 'watch.fingerprint.%' AND key<>'watch.fingerprint.extension' ORDER BY key)"

// A home with Antigravity roots is watched like any other: what a command read
// is not read again, and no command takes a checkpoint back.
func TestWatchCheckpointKeepsAntigravity(t *testing.T) {
	f := newOpenCodeCLI(t, "2026-08-18T14:00:00Z")
	t.Chdir(t.TempDir())
	brain := filepath.Join(f.home, ".gemini", "antigravity-cli", "brain")
	if err := os.MkdirAll(brain, 0o700); err != nil {
		t.Fatal(err)
	}
	native := func(content string) {
		if err := os.WriteFile(filepath.Join(filepath.Dir(brain), "settings.json"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.codexFile("first")
	if got := f.scannedDomains("usage,session"); got != "usage,session" {
		t.Fatalf("the first watch scanned %q", got)
	}
	quiet := func(when string) {
		t.Helper()
		before, inventories := f.query(antigravityCheckpoint), f.query("SELECT count(*) FROM inventory_runs")
		if got := f.scannedDomains("usage,session"); got != "" {
			t.Fatalf("%s: a watch scanned %q", when, got)
		}
		if f.query(antigravityCheckpoint) != before || f.query("SELECT count(*) FROM inventory_runs") != inventories {
			t.Fatalf("%s: a watch wrote", when)
		}
	}
	quiet("without a command")
	for _, args := range [][]string{{"usage", "scan"}, {"session", "scan"}, {"scan"}, {"usage", "rebuild"}, {"session", "rebuild"}} {
		f.ok(args...)
		waitForScanCheckpoint(t, f.state)
		quiet("after " + strings.Join(args, " "))
	}

	// A changed root is found, once, by whatever reads it first.
	native("{}")
	if got := f.scannedDomains("usage,session"); got != "usage,session" {
		t.Fatalf("a watch after a change scanned %q", got)
	}
	quiet("after the change was watched")
	native(`{"changed":true}`)
	f.ok("scan")
	waitForScanCheckpoint(t, f.state)
	quiet("after the change was scanned")
	native(`{"changed":2}`)
	f.ok("usage", "rebuild")
	if got := f.scannedDomains("usage,session"); got != "session" {
		t.Fatalf("a watch after a usage rebuild scanned %q", got)
	}
	native(`{"changed":3}`)
	f.ok("session", "rebuild")
	if got := f.scannedDomains("usage,session"); got != "usage" {
		t.Fatalf("a watch after a session rebuild scanned %q", got)
	}

	// Earlier versions kept both parts in one setting. A checkpoint of theirs is
	// still one, and the first change replaces it.
	core, err := store.Open(t.Context(), f.state)
	if err != nil {
		t.Fatal(err)
	}
	for _, domain := range []string{"usage", "session"} {
		joined, found, err := storedWatchFingerprint(t.Context(), core, domain)
		if err != nil || !found {
			t.Fatal(found, err)
		}
		if err := core.SetSetting(t.Context(), "watch.fingerprint."+domain, joined); err != nil {
			t.Fatal(err)
		}
	}
	if err := core.Close(); err != nil {
		t.Fatal(err)
	}
	f.core("DELETE FROM settings WHERE key IN ('watch.fingerprint.usage.antigravity','watch.fingerprint.usage.opencode','watch.fingerprint.session.antigravity')")
	quiet("with an earlier version's checkpoint")
	f.codexFile("second")
	if got := f.scannedDomains("usage,session"); got != "usage,session" {
		t.Fatalf("a change after an earlier version's checkpoint scanned %q", got)
	}
	quiet("after the checkpoint was replaced")
	f.ok("usage", "scan")
	waitForScanCheckpoint(t, f.state)
	quiet("after a scan of the replaced checkpoint")

	// An earlier version's scan had already taken its part back. One round
	// settles that.
	f.core("DELETE FROM settings WHERE key IN ('watch.fingerprint.usage.antigravity','watch.fingerprint.session.antigravity')")
	if got := f.scannedDomains("usage,session"); got != "usage,session" {
		t.Fatalf("an incomplete earlier checkpoint scanned %q", got)
	}
	quiet("after the incomplete checkpoint")

	// Without the roots there is nothing left to compare.
	if err := os.RemoveAll(filepath.Join(f.home, ".gemini")); err != nil {
		t.Fatal(err)
	}
	f.ok("scan")
	waitForScanCheckpoint(t, f.state)
	quiet("after the roots were removed and scanned")

	// A watch takes the parts back as well.
	if err := os.MkdirAll(brain, 0o700); err != nil {
		t.Fatal(err)
	}
	native("{}")
	parts := func(when, want string) {
		t.Helper()
		if got := f.scannedDomains("usage,session"); got != "usage,session" {
			t.Fatalf("%s: a watch scanned %q", when, got)
		}
		if got := f.query("SELECT count(*) FROM settings WHERE key LIKE 'watch.fingerprint.%.antigravity' AND value<>''"); got != want {
			t.Fatalf("%s: %s Antigravity parts, want %s", when, got, want)
		}
		quiet(when)
	}
	parts("after the roots came back", "2")
	if err := os.RemoveAll(filepath.Join(f.home, ".gemini")); err != nil {
		t.Fatal(err)
	}
	parts("after the roots were removed and watched", "0")
}

// Where there is only Codex, nothing leaves a setting for what is not there. Each
// one would advance the revision of the published subscriptions.
func TestCheckpointWithoutAntigravityHasNoPart(t *testing.T) {
	const (
		files      = "watch.fingerprint.session,watch.fingerprint.usage"
		extensions = "watch.fingerprint.extension,"
		revision   = "SELECT revision FROM quota_projection_revision"
	)
	for _, test := range []struct {
		name     string
		commands [][]string
		watch    string
		scanned  string
		keys     string
	}{
		{"session commands", [][]string{{"session", "scan"}, {"session", "rebuild"}}, "session", "session", extensions + files},
		{"usage commands", [][]string{{"usage", "scan"}, {"usage", "rebuild"}}, "usage", "usage", extensions + files},
		{"other commands", [][]string{{"scan"}, {"extension", "scan"}}, "usage,session", "usage,session", extensions + files},
		{"watch only", nil, "usage", "usage", extensions + "watch.fingerprint.usage"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newOpenCodeCLI(t, "2026-08-18T14:00:00Z")
			t.Chdir(t.TempDir())
			f.codexFile("first")
			empty := func(when string) {
				t.Helper()
				waitForScanCheckpoint(t, f.state)
				if got := f.query("SELECT coalesce(group_concat(key),'') FROM settings WHERE value=''"); got != "" {
					t.Fatalf("%s: empty settings %s", when, got)
				}
			}
			for _, args := range test.commands {
				f.ok(args...)
				empty(strings.Join(args, " "))
			}
			if test.commands == nil {
				f.scannedDomains(test.watch)
				empty("the first watch")
			}
			// A watch only changes the checkpoints of what it scanned, and that of
			// the extensions that end it.
			for _, id := range []string{"second", "third"} {
				f.codexFile(id)
				before := f.query(revision)
				if got := f.scannedDomains(test.watch); got != test.scanned {
					t.Fatalf("a watch after a change scanned %q", got)
				}
				empty("a watch")
				want := strconv.Itoa(len(strings.Split(test.scanned, ",")) + 1)
				if got := f.query("SELECT revision-" + before + " FROM quota_projection_revision"); got != want {
					t.Fatalf("%s: a watch made %s changes, want %s", id, got, want)
				}
			}
			if got := f.query("SELECT group_concat(key) FROM (SELECT key FROM settings WHERE key LIKE 'watch.fingerprint.%' ORDER BY key)"); got != test.keys {
				t.Fatalf("checkpoint %s, want %s", got, test.keys)
			}
		})
	}
}

// The default watch leaves no empty setting either.
func TestDefaultWatchLeavesNoEmptySetting(t *testing.T) {
	f := newOpenCodeCLI(t, "2026-08-18T14:00:00Z")
	t.Chdir(t.TempDir())
	f.codexFile("first")
	var domains []string
	f.watch("usage,session,extension", func(event watch.Event, count int) bool {
		if event.Type != "scan_completed" {
			t.Errorf("event %+v", event)
		}
		domains = append(domains, event.Domain)
		return count == 3
	})
	if got := strings.Join(domains, ","); got != "usage,session,extension" {
		t.Fatalf("scanned %s", got)
	}
	if got := f.query("SELECT coalesce(group_concat(key),'') FROM settings WHERE value=''"); got != "" {
		t.Fatalf("empty settings %s", got)
	}
}
