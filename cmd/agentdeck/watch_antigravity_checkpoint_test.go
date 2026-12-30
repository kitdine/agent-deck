package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/watch"
)

const antigravityCheckpoint = "SELECT group_concat(key||'='||value) FROM (SELECT key,value FROM settings WHERE key LIKE 'watch.fingerprint.%' ORDER BY key)"

// domainsScanned runs a watch of every domain for a short time and names the
// domains that it scanned.
func domainsScanned(f *openCodeCLI) string {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(f.t.Context(), 700*time.Millisecond)
	defer cancel()
	var out bytes.Buffer
	command := newRootCommand(bytes.NewReader(nil), &out)
	command.SetArgs([]string{"--state-dir", f.state, "--format", "ndjson", "watch", "--interval", "25ms"})
	if err := command.ExecuteContext(ctx); err != nil {
		f.t.Fatal(err)
	}
	var domains []string
	for decoder := json.NewDecoder(&out); decoder.More(); {
		var event watch.Event
		if err := decoder.Decode(&event); err != nil {
			f.t.Fatal(err)
		}
		if event.Type != "scan_completed" {
			f.t.Errorf("event %+v", event)
		}
		domains = append(domains, event.Domain)
	}
	return strings.Join(domains, ",")
}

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
	if got := domainsScanned(f); got != "usage,session,extension" {
		t.Fatalf("the first watch scanned %q", got)
	}
	quiet := func(when string) {
		t.Helper()
		before, inventories := f.query(antigravityCheckpoint), f.query("SELECT count(*) FROM inventory_runs")
		if got := domainsScanned(f); got != "" {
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
	if got := domainsScanned(f); got != "usage,session" {
		t.Fatalf("a watch after a change scanned %q", got)
	}
	quiet("after the change was watched")
	native(`{"changed":true}`)
	f.ok("scan")
	waitForScanCheckpoint(t, f.state)
	quiet("after the change was scanned")
	native(`{"changed":2}`)
	f.ok("usage", "rebuild")
	if got := domainsScanned(f); got != "session" {
		t.Fatalf("a watch after a usage rebuild scanned %q", got)
	}
	native(`{"changed":3}`)
	f.ok("session", "rebuild")
	if got := domainsScanned(f); got != "usage" {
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
	if got := domainsScanned(f); got != "usage,session" {
		t.Fatalf("a change after an earlier version's checkpoint scanned %q", got)
	}
	quiet("after the checkpoint was replaced")
	f.ok("usage", "scan")
	waitForScanCheckpoint(t, f.state)
	quiet("after a scan of the replaced checkpoint")

	// An earlier version's scan had already taken its part back. One round
	// settles that.
	f.core("DELETE FROM settings WHERE key IN ('watch.fingerprint.usage.antigravity','watch.fingerprint.session.antigravity')")
	if got := domainsScanned(f); got != "usage,session" {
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
}
