//go:build darwin

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/usage"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

func TestUsageReportFreshnessInteractiveKeepsTheViewer(t *testing.T) {
	seed := newPriceSeed(t)
	addFreshnessReportEvent(seed, "today", freshnessReportEvent, "gpt-5.4", 100_000)
	h := startFreshnessReportHarness(t, seed)
	master, slave := openUsageStatsViewerPTY(t)
	defer master.Close()
	defer slave.Close()
	if err := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: 80, Row: 24}); err != nil {
		t.Fatal(err)
	}
	if err := master.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- execute([]string{"--state-dir", seed.state, "--no-color", "--quiet", "usage", "stats",
			"--period", "today", "--interactive", "--no-scan"}, slave, slave, &stderr)
	}()
	var frame strings.Builder
	var buffer [4096]byte
	for !strings.Contains(frame.String(), "[OVERVIEW]") {
		n, err := master.Read(buffer[:])
		frame.Write(buffer[:n])
		if err != nil {
			select {
			case exit := <-done:
				t.Fatalf("interactive stats exited %d before opening the viewer: %s", exit, stderr.String())
			default:
				t.Fatalf("read the interactive stats frame: %v (%q)", err, frame.String())
			}
		}
	}
	if _, err := master.WriteString("q"); err != nil {
		t.Fatal(err)
	}
	select {
	case exit := <-done:
		if exit != 0 || *h.calls != 0 {
			t.Fatalf("interactive stats exit=%d HTTP calls=%d stderr=%q", exit, *h.calls, stderr.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("interactive stats did not exit after q")
	}
	if text := frame.String(); strings.Contains(text, "New models may be unpriced.") || strings.Contains(text, usageWarningPriceCatalogStale) {
		t.Fatalf("the report freshness warning entered the viewer: %s", text)
	}
}

func TestRunUsageStatsViewerPTYExitRestoresScreen(t *testing.T) {
	master, slave := openUsageStatsViewerPTY(t)
	defer master.Close()
	defer slave.Close()
	if err := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: 80, Row: 24}); err != nil {
		t.Fatal(err)
	}
	before, err := term.GetState(int(slave.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- runUsageStatsViewer(context.Background(), slave, slave, usage.StatsReport{Metric: "tokens"}, nil, true, nil)
	}()
	time.Sleep(25 * time.Millisecond)
	if _, err := master.WriteString("q"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("usage viewer did not exit after q")
	}
	after, err := term.GetState(int(slave.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("raw mode was not restored")
	}
	if err := master.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 8192)
	n, err := master.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	output := string(buf[:n])
	for _, want := range []string{"\x1b[?1049h", "\x1b[?25l", "\x1b[?25h", "\x1b[?1049l"} {
		if !strings.Contains(output, want) {
			t.Fatalf("terminal output missing %q: %q", want, output)
		}
	}
	if strings.Contains(strings.ReplaceAll(output, "\r\n", ""), "\n") {
		t.Fatalf("raw-mode usage frame contains a bare LF: %q", output)
	}
}

func TestRunUsageStatsViewerPTYNavigatesToActivityHeatmap(t *testing.T) {
	master, slave := openUsageStatsViewerPTY(t)
	defer master.Close()
	defer slave.Close()
	if err := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: 80, Row: 24}); err != nil {
		t.Fatal(err)
	}

	activitySeen := make(chan struct{}, 1)
	overviewSeen := make(chan struct{}, 1)
	outputDone := make(chan string, 1)
	go func() {
		var output strings.Builder
		buffer := make([]byte, 4096)
		for {
			count, err := master.Read(buffer)
			if count > 0 {
				output.Write(buffer[:count])
				if strings.Contains(output.String(), "[OVERVIEW]") {
					select {
					case overviewSeen <- struct{}{}:
					default:
					}
				}
				if strings.Contains(output.String(), "1H BUCKET") {
					select {
					case activitySeen <- struct{}{}:
					default:
					}
				}
			}
			if err != nil {
				outputDone <- output.String()
				return
			}
		}
	}()

	report := usage.StatsReport{
		Metric: "tokens",
		Range:  usage.StatsRange{From: "2026-08-01T00:00:00Z", To: "2026-08-08T00:00:00Z"},
		Activity: []usage.StatsActivity{
			{Weekday: 0, Hour: 9, KnownMetricValue: "10"},
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- runUsageStatsViewer(ctx, slave, slave, report, nil, true, nil)
	}()
	select {
	case <-overviewSeen:
	case err := <-done:
		t.Fatalf("usage viewer exited before initial Overview frame: %v", err)
	case <-time.After(2 * time.Second):
		cancel()
		<-done
		t.Fatal("usage viewer did not render initial Overview frame")
	}
	if _, err := master.WriteString("\x1b[C\x1b[C"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-activitySeen:
	case <-time.After(2 * time.Second):
		cancel()
		<-done
		t.Fatal("usage viewer did not render Activity after two right-arrow keys")
	}
	if _, err := master.WriteString("q"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("usage viewer did not exit after Activity acceptance")
	}
	if err := slave.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case output := <-outputDone:
		for _, want := range []string{"[ACTIVITY]", "1H BUCKET", "Mon"} {
			if !strings.Contains(output, want) {
				t.Fatalf("PTY Activity output missing %q: %q", want, output)
			}
		}
	case <-time.After(time.Second):
		t.Fatal("PTY Activity reader did not finish after viewer exit")
	}
}

func TestRunUsageStatsViewerPTYCancellationRestoresTerminal(t *testing.T) {
	master, slave := openUsageStatsViewerPTY(t)
	defer master.Close()
	defer slave.Close()
	if err := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: 80, Row: 24}); err != nil {
		t.Fatal(err)
	}
	before, err := term.GetState(int(slave.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- runUsageStatsViewer(ctx, slave, slave, usage.StatsReport{Metric: "tokens"}, nil, true, nil)
	}()
	time.Sleep(25 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("usage viewer did not exit after cancellation")
	}
	after, err := term.GetState(int(slave.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("raw mode was not restored after cancellation")
	}
}

func TestRunUsageStatsViewerPTYInterruptExitsAndReleasesInput(t *testing.T) {
	master, slave := openUsageStatsViewerPTY(t)
	defer master.Close()
	defer slave.Close()
	if err := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: 80, Row: 24}); err != nil {
		t.Fatal(err)
	}
	before, err := term.GetState(int(slave.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_, _ = io.Copy(io.Discard, master)
	}()
	done := make(chan error, 1)
	go func() {
		done <- runUsageStatsViewer(context.Background(), slave, slave, usage.StatsReport{Metric: "tokens"}, nil, true, nil)
	}()
	time.Sleep(25 * time.Millisecond)
	if _, err := master.WriteString("\x03"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("usage viewer did not exit after ctrl-c")
	}
	after, err := term.GetState(int(slave.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("raw mode was not restored after ctrl-c")
	}
	// A surviving reader would consume this line instead of leaving it for the
	// terminal owner.
	if _, err := master.WriteString("released\n"); err != nil {
		t.Fatal(err)
	}
	if err := slave.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	n, err := slave.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(buf[:n]), "released") {
		t.Fatalf("terminal input after exit = %q", string(buf[:n]))
	}
}

func TestRunUsageStatsViewerPTYInputEOFRestoresTerminal(t *testing.T) {
	master, slave := openUsageStatsViewerPTY(t)
	defer slave.Close()
	if err := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: 80, Row: 24}); err != nil {
		t.Fatal(err)
	}
	before, err := term.GetState(int(slave.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- runUsageStatsViewer(context.Background(), slave, slave, usage.StatsReport{Metric: "tokens"}, nil, true, nil)
	}()
	time.Sleep(50 * time.Millisecond)
	// Drain the first frame from the same goroutine that closes the master, so
	// the viewer is blocked on input rather than on a full terminal buffer.
	if err := master.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := master.Read(make([]byte, 8192)); err != nil {
		t.Fatal(err)
	}
	master.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("input EOF error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("usage viewer did not exit after input EOF")
	}
	after, err := term.GetState(int(slave.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("raw mode was not restored after input EOF")
	}
}

func TestRunUsageStatsViewerPTYWriteFailureRestoresTerminal(t *testing.T) {
	master, slave := openUsageStatsViewerPTY(t)
	defer slave.Close()
	if err := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: 80, Row: 24}); err != nil {
		t.Fatal(err)
	}
	before, err := term.GetState(int(slave.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	master.Close()
	err = runUsageStatsViewer(context.Background(), slave, slave, usage.StatsReport{Metric: "tokens"}, nil, true, nil)
	if !errors.Is(err, syscall.EIO) {
		t.Fatalf("terminal write failure error = %v", err)
	}
	after, err := term.GetState(int(slave.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("raw mode was not restored after a terminal write failure")
	}
}

func TestRunUsageStatsViewerPTYResizeTooSmallAndRecover(t *testing.T) {
	master, slave := openUsageStatsViewerPTY(t)
	defer master.Close()
	defer slave.Close()
	setSize := func(columns, rows uint16) {
		t.Helper()
		if err := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: columns, Row: rows}); err != nil {
			t.Fatal(err)
		}
	}
	resize := func(columns, rows uint16) {
		t.Helper()
		setSize(columns, rows)
		if err := syscall.Kill(os.Getpid(), syscall.SIGWINCH); err != nil {
			t.Fatal(err)
		}
	}
	setSize(80, 24)

	initialSeen := make(chan struct{}, 1)
	tooSmallSeen := make(chan struct{}, 1)
	recoveredSeen := make(chan struct{}, 1)
	go func() {
		phase := 0
		var pending strings.Builder
		buffer := make([]byte, 4096)
		for {
			count, err := master.Read(buffer)
			if count > 0 {
				pending.Write(buffer[:count])
				frame := pending.String()
				switch phase {
				case 0:
					if strings.Contains(frame, "[OVERVIEW]") {
						initialSeen <- struct{}{}
						phase++
						pending.Reset()
					}
				case 1:
					if strings.Contains(frame, "Terminal too small") {
						tooSmallSeen <- struct{}{}
						phase++
						pending.Reset()
					}
				case 2:
					if strings.Contains(frame, "[OVERVIEW]") {
						recoveredSeen <- struct{}{}
						return
					}
				}
			}
			if err != nil {
				return
			}
		}
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- runUsageStatsViewer(ctx, slave, slave, usage.StatsReport{Metric: "tokens"}, nil, true, nil)
	}()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	waitFor := func(observed <-chan struct{}, description string) {
		t.Helper()
		select {
		case <-observed:
		case err := <-done:
			t.Fatalf("usage viewer exited before %s: %v", description, err)
		case <-timer.C:
			t.Fatalf("usage viewer did not render %s", description)
		}
	}

	waitFor(initialSeen, "initial Overview frame")
	resize(40, 9)
	waitFor(tooSmallSeen, "too-small frame")
	resize(80, 24)
	waitFor(recoveredSeen, "recovered Overview frame")
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("resize cancellation error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("usage viewer did not exit after resize recovery")
	}
}

func openUsageStatsViewerPTY(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	t.Setenv("TERM", "xterm-256color")
	return openSessionViewerPTY(t)
}
