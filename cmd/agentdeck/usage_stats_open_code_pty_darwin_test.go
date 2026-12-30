//go:build darwin

package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestUsageStatsOpenCodeInteractive(t *testing.T) {
	f := openCodeStats(t)
	t.Setenv("COLUMNS", "")
	master, slave := openUsageStatsViewerPTY(t)
	defer master.Close()
	defer slave.Close()
	if err := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: 100, Row: 30}); err != nil {
		t.Fatal(err)
	}
	// A read of the terminal can outlast its deadline, so this goroutine reads
	// and the test waits for what it passes on.
	output := make(chan string, 256)
	go func() {
		defer close(output)
		buffer := make([]byte, 8192)
		for {
			n, err := master.Read(buffer)
			if n > 0 {
				output <- string(buffer[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	var stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- execute(append([]string{"--state-dir", f.state, "--no-color", "--quiet"}, statsArgs("--client", "opencode", "--interactive")...), slave, slave, &stderr)
	}()
	seen := ""
	until := func(marks ...string) string {
		t.Helper()
		timeout := time.After(20 * time.Second)
		for {
			missing := false
			for _, mark := range marks {
				missing = missing || !strings.Contains(seen, mark)
			}
			if !missing {
				frame := seen
				seen = ""
				return frame
			}
			select {
			case text := <-output:
				seen += text
			case exit := <-done:
				t.Fatalf("the viewer exited %d: %s", exit, stderr.String())
			case <-timeout:
				t.Fatalf("no %q in %q", marks, seen)
			}
		}
	}
	press := func(key string) {
		t.Helper()
		if _, err := master.WriteString(key); err != nil {
			t.Fatal(err)
		}
	}
	before := until("[OVERVIEW]", "230")
	for _, section := range usageViewerSections[1:usageViewerCoverage] {
		press("\x1b[C")
		before += until("[" + section + "]")
	}
	press("\x1b[C")
	before += until("[COVERAGE]", "WARNINGS")
	if strings.Contains(before, workSignalsSentence) || strings.Contains(before, usageWarningWorkSignals) {
		t.Fatalf("the sentence is outside of the warnings: %q", before)
	}
	for _, want := range []string{"provider-a/model-x", "provider-b/model-x"} {
		if !strings.Contains(before, want) {
			t.Fatalf("no %q in the viewer: %q", want, before)
		}
	}
	press("\x1b[B\x1b[B")
	until(workSignalsSentence)
	press("q")
	select {
	case exit := <-done:
		if exit != 0 || stderr.Len() != 0 {
			t.Fatalf("exit %d: %s", exit, stderr.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the viewer did not exit")
	}
}
