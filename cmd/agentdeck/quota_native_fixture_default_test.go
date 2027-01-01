//go:build !pricingacceptance && (!quotaacceptance || agentdeck_release)

package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestDefaultQuotaNativeFixtureIsInert(t *testing.T) {
	var stdout, stderr bytes.Buffer
	root := newRootCommandWithError(strings.NewReader(""), &stdout, &stderr)
	if found, _, _ := root.Find([]string{"seed-quota-fixture"}); found != root {
		t.Fatal("default command tree registered the quota fixture")
	}
	if runtime.GOOS != "darwin" {
		return // The valid fixture HOME is a macOS-only convention.
	}
	id := make([]byte, 6)
	if _, err := rand.Read(id); err != nil {
		t.Fatal(err)
	}
	run := hex.EncodeToString(id)
	parent := "/private/tmp/agentdeck-menubar-acceptance." + run
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(parent) })
	home := filepath.Join(parent, "home")
	state := filepath.Join(home, ".agentdeck-dev")
	if err := os.MkdirAll(state, 0700); err != nil {
		t.Fatal(err)
	}
	identity := func(path string) map[string]uint64 {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		raw := info.Sys().(*syscall.Stat_t)
		return map[string]uint64{"device": uint64(raw.Dev), "inode": uint64(raw.Ino)}
	}
	binding, err := json.Marshal(map[string]any{"run": run, "home": identity(home), "state": identity(state)})
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"quota-native-binding.json": binding,
		"clock.json":                []byte(`{"now":"2001-02-03T04:05:06Z"}`),
	} {
		if err := os.WriteFile(filepath.Join(home, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("AGENTDECK_QUOTA_FIXTURE_RUN", run)
	if delta := time.Since(commandNow()); delta < -time.Second || delta > time.Minute {
		t.Fatal("default build used the quota fixture clock")
	}
	if code := execute([]string{"version"}, strings.NewReader(""), &stdout, &stderr); code != 0 || stdout.Len() == 0 {
		t.Fatalf("normal version dispatch failed: code %d, %s", code, stderr.String())
	}
}
