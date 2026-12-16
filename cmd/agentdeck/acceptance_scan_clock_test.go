//go:build pricingacceptance

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/scanruntime"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestPricingAcceptanceOverlappingScanClock(t *testing.T) {
	home := newPricingAcceptanceTestHome(t)
	prohibitAcceptanceNetwork(t)
	priceAcceptanceCLI(t, 0, "acceptance", "seed-freshness", "--scenario", "29-day")
	state := filepath.Join(home, ".agentdeck-dev")
	// Supply a private, short Unix socket path on macOS.
	runtime, err := os.MkdirTemp("/private/tmp", "ad8-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(runtime) })
	t.Setenv("TMPDIR", runtime)
	now := time.Date(2027, 1, 8, 12, 0, 0, 0, time.UTC)
	oldClock, oldExecutable, oldLocal := commandNow, scanRuntimeExecutable, scanRuntimeForceLocal
	commandNow = func() time.Time { return now }
	// Both callers must connect to the test's real worker. A missing socket
	// cannot fall back to launching another executable.
	scanRuntimeExecutable = func() string { return filepath.Join(runtime, "no-second-worker") }
	scanRuntimeForceLocal = func() bool { return false }
	t.Cleanup(func() {
		commandNow, scanRuntimeExecutable, scanRuntimeForceLocal = oldClock, oldExecutable, oldLocal
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	worker := startPricingScanCall(func() error { return scanruntime.Serve(ctx, state) })
	defer func() {
		cancel()
		if err := <-worker; err != nil {
			t.Errorf("scan worker: %v", err)
		}
	}()
	waitForPricingScan(t, ctx, "worker socket", func() bool {
		sockets, _ := filepath.Glob(filepath.Join(runtime, "ad-s", "*", "w"))
		return len(sockets) == 1
	})
	lock, err := store.AcquireLock(ctx, state, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if lock != nil {
			_ = lock.Release()
		}
	}()
	gate, cancelGate := context.WithTimeout(ctx, 3*time.Second)
	defer cancelGate()
	client := scanruntime.Client{StateRoot: state, Home: home, Executable: scanRuntimeExecutable(), Now: commandNow, RequestID: "held-round"}
	pending := []<-chan error{startPricingScanCall(func() error {
		_, err := client.Request(ctx, scanruntime.ScopeBoth)
		return err
	})}
	var activeRound string
	waitForPricingScan(t, gate, "held round receipt", func() bool {
		for _, receipt := range pricingScanReceipts(t, state) {
			if receipt.ID == "held-round" {
				activeRound = receipt.RoundID
			}
		}
		return activeRound != ""
	})

	// The lock holds the first round in its core-store open after discovery.
	// Wait for a usage request to queue behind it before starting the desktop
	// refresh. Receipts prove overlap without sleeping for a presumed schedule.
	var queuedRound string
	for queuedRound == "" {
		count := len(pricingScanReceipts(t, state))
		pending = append(pending, startPricingScanCall(func() error {
			_, err := requestScanRoundWithProgress(ctx, &commandOptions{format: "json"}, scanruntime.ScopeUsage, func(scanruntime.Progress) {})
			return err
		}))
		waitForPricingScan(t, gate, "usage receipt", func() bool {
			receipts := pricingScanReceipts(t, state)
			for _, receipt := range receipts {
				if receipt.Scope == scanruntime.ScopeUsage && receipt.RoundID != activeRound {
					queuedRound = receipt.RoundID
				}
			}
			return len(receipts) > count
		})
	}
	desktop := startPricingScanCall(func() error {
		result, _, _, err := refreshDesktopIndexes(ctx, state, home)
		if err == nil && (!result.Usage.Success || !result.Sessions.Success) {
			return fmt.Errorf("desktop index refresh incomplete: %+v", result)
		}
		return err
	})
	waitForPricingScan(t, gate, "same-clock desktop joining queued usage", func() bool {
		select {
		case err := <-desktop:
			t.Fatalf("desktop finished before joining queued usage: %v", err)
		default:
		}
		return slices.ContainsFunc(pricingScanReceipts(t, state), func(receipt pricingScanReceipt) bool {
			return receipt.Scope == scanruntime.ScopeBoth && receipt.RoundID == queuedRound
		})
	})
	differentClock := client
	differentClock.Now = func() time.Time { return now.Add(time.Nanosecond) }
	differentClock.RequestID = "different-clock"
	if _, err := differentClock.Request(gate, scanruntime.ScopeBoth); err == nil || err.Error() != "incompatible scan worker cache clock" {
		t.Fatalf("different clock = %v, want incompatible scan worker cache clock", err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	lock = nil
	for _, finished := range append(pending, desktop) {
		if err := <-finished; err != nil {
			t.Fatalf("same-clock scan: %v", err)
		}
	}
}

func startPricingScanCall(call func() error) <-chan error {
	finished := make(chan error, 1)
	go func() { finished <- call() }()
	return finished
}

func waitForPricingScan(t *testing.T, ctx context.Context, description string, ready func() bool) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for !ready() {
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for %s: %v", description, ctx.Err())
		case <-ticker.C:
		}
	}
}

type pricingScanReceipt struct {
	ID      string            `json:"id"`
	RoundID string            `json:"round_id"`
	Scope   scanruntime.Scope `json:"scope"`
}

func pricingScanReceipts(t *testing.T, state string) []pricingScanReceipt {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(state, "scan-receipts.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var journal struct{ Entries []pricingScanReceipt }
	if err := json.Unmarshal(data, &journal); err != nil {
		t.Fatal(err)
	}
	return journal.Entries
}

func TestPricingAcceptanceResultEnvelopeClock(t *testing.T) {
	newPricingAcceptanceTestHome(t)
	prohibitAcceptanceNetwork(t)
	clock := commandNow
	commandNow = func() time.Time { return time.Date(2027, 1, 7, 12, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { commandNow = clock })
	priceAcceptanceCLI(t, 0, "acceptance", "seed-freshness", "--scenario", "29-day")
	for _, test := range []struct {
		name string
		args []string
		exit int
	}{
		{"result", []string{"acceptance", "set-clock", "--at", "2027-01-08T12:00:00Z"}, 0},
		{"doctor", []string{"doctor"}, 0},
		{"usage", []string{"usage", "stats", "--period", "today", "--no-scan"}, 0},
		{"error", []string{"acceptance", "set-clock", "--at", "invalid"}, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := execute(append([]string{"--format", "json"}, test.args...), strings.NewReader(""), &stdout, &stderr); code != test.exit {
				t.Fatalf("exit=%d, want %d: %s", code, test.exit, &stderr)
			}
			response := &stdout
			if test.exit != 0 {
				response = &stderr
			}
			var envelope struct {
				GeneratedAt string `json:"generated_at"`
			}
			if err := json.NewDecoder(response).Decode(&envelope); err != nil {
				t.Fatal(err)
			}
			if envelope.GeneratedAt != freshnessNow {
				t.Fatalf("generated_at=%q, want %q", envelope.GeneratedAt, freshnessNow)
			}
		})
	}
}

func TestPricingAcceptanceLauncherDirectoryMode(t *testing.T) {
	home := newPricingAcceptanceTestHome(t)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		mode fs.FileMode
		exit int
		want string
	}{
		{0o700, 1, "is not ignored by Git"},
		{fs.ModeSticky | 0o700, 2, "refusing unsafe --test-home"},
	} {
		if err := os.Chmod(home, test.mode); err != nil {
			t.Fatal(err)
		}
		command := exec.CommandContext(t.Context(), "/bin/bash", "../../scripts/run-macos-acceptance-app.sh", "--test-home", home)
		command.Env = []string{"HOME=" + home, "PATH=" + bin + ":/usr/bin:/bin"}
		output, err := command.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != test.exit || !strings.Contains(string(output), test.want) {
			t.Fatalf("mode %v: %v, output=%q; want exit %d and %q", test.mode, err, output, test.exit, test.want)
		}
	}
}
