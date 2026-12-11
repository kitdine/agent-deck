//go:build darwin

package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"os"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/kitdine/agent-deck/internal/scanruntime"
	"github.com/kitdine/agent-deck/internal/store"
)

// ptyFrames reads whole frames from a terminal master. A frame starts at the
// clear-and-home sequence and ends at its last line, so an assertion never
// sees half of a redraw. Every wait is bounded by a read deadline.
type ptyFrames struct {
	t      *testing.T
	master *os.File
	reader *bufio.Reader
}

func openTreePTY(t *testing.T, cols, rows uint16) (*ptyFrames, *os.File) {
	t.Helper()
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "1")
	master, slave := openSessionViewerPTY(t)
	t.Cleanup(func() { master.Close(); slave.Close() })
	// openSessionViewerPTY needs Fd for its setup ioctls, which can switch the
	// master to blocking I/O and defeat a read deadline.
	if err := unix.SetNonblock(int(master.Fd()), true); err != nil {
		t.Fatal(err)
	}
	frames := &ptyFrames{t: t, master: master, reader: bufio.NewReader(master)}
	frames.resize(slave, cols, rows, false)
	return frames, slave
}

func (f *ptyFrames) resize(slave *os.File, cols, rows uint16, signal bool) {
	f.t.Helper()
	if err := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: cols, Row: rows}); err != nil {
		f.t.Fatal(err)
	}
	if signal {
		if err := syscall.Kill(os.Getpid(), syscall.SIGWINCH); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *ptyFrames) send(keys string) {
	f.t.Helper()
	if _, err := f.master.WriteString(keys); err != nil {
		f.t.Fatal(err)
	}
}

// next returns the first complete frame, ending at a line with end, that
// satisfies want.
func (f *ptyFrames) next(end string, want func(lines []string) bool) []string {
	f.t.Helper()
	if err := f.master.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		f.t.Fatal(err)
	}
	var lines []string
	for {
		line, err := f.reader.ReadString('\n')
		if err != nil {
			f.t.Fatalf("no matching frame before the read deadline (%v); latest frame:\n%s", err, strings.Join(lines, "\n"))
		}
		if _, rest, found := strings.Cut(line, "\x1b[H\x1b[2J"); found {
			lines, line = nil, rest
		}
		if row := strings.TrimRight(line, "\r\n"); row != "" || len(lines) > 0 {
			lines = append(lines, row)
		}
		if strings.Contains(line, end) && want(lines) {
			return lines
		}
	}
}

func (f *ptyFrames) restored() {
	f.t.Helper()
	if err := f.master.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		f.t.Fatal(err)
	}
	const sequence = "\x1b[?25h\x1b[?1049l"
	var seen strings.Builder
	buffer := make([]byte, 4096)
	for !strings.Contains(seen.String(), sequence) {
		n, err := f.master.Read(buffer)
		if err != nil {
			f.t.Fatalf("the cursor and main screen were not restored (%v): %q", err, seen.String())
		}
		seen.Write(buffer[:n])
	}
}

func treeHas(_ []string, parts ...string) func([]string) bool {
	return func(frame []string) bool {
		text := strings.Join(frame, "\n")
		for _, part := range parts {
			if !strings.Contains(text, part) {
				return false
			}
		}
		return true
	}
}

func treeFits(t *testing.T, lines []string, cols, rows int) {
	t.Helper()
	if len(lines) > rows {
		t.Fatalf("%dx%d frame emitted %d rows:\n%s", cols, rows, len(lines), strings.Join(lines, "\n"))
	}
	for _, line := range lines {
		if statsVisibleWidth(line) > cols {
			t.Fatalf("%dx%d frame emitted a %d-cell row %q", cols, rows, statsVisibleWidth(line), line)
		}
	}
}

// settleState drains the detached scan worker a fixture scan leaves behind,
// then folds the write-ahead logs into the database files, so a before/after
// comparison of the files sees only what the interactive command itself
// changes. The worker outlives its scan until its idle timeout and may still
// be finishing the other domain; the maintenance barrier waits for it, and a
// checkpoint that reports busy would leave pages behind in the log.
func settleState(t *testing.T, lab *treeLab) map[string]string {
	t.Helper()
	ctx := context.Background()
	release, err := scanruntime.AcquireMaintenance(ctx, lab.state, 10*time.Second)
	if err != nil {
		t.Fatalf("the detached scan worker did not finish: %v", err)
	}
	defer func() {
		if err := release(); err != nil {
			t.Errorf("release the maintenance barrier: %v", err)
		}
	}()
	checkpoint := func(name string, database *sql.DB) {
		t.Helper()
		var busy, logFrames, checkpointed int
		if err := database.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointed); err != nil {
			t.Fatalf("%s checkpoint: %v", name, err)
		}
		if busy != 0 {
			t.Fatalf("%s checkpoint was blocked (busy=%d log=%d checkpointed=%d)", name, busy, logFrames, checkpointed)
		}
	}
	core, err := store.Open(ctx, lab.state)
	if err != nil {
		t.Fatal(err)
	}
	checkpoint("core", core.DB)
	if err := core.Close(); err != nil {
		t.Fatal(err)
	}
	sessions, err := store.OpenSessions(ctx, lab.state)
	if err != nil {
		t.Fatal(err)
	}
	checkpoint("sessions", sessions.DB)
	if err := sessions.Close(); err != nil {
		t.Fatal(err)
	}
	return stateFileBytes(t, lab.state)
}

// The browser is driven end to end on a terminal: a root list, one level
// opened at a time, a node opened in the viewer and left again, a resize, a
// scope switch, and a quit that restores the terminal. None of it writes.
func TestCodexSessionTreePTYBrowserOpensNodesResizesAndRestores(t *testing.T) {
	lab := deepLab(t)
	frames, slave := openTreePTY(t, 80, 24)
	before, err := term.GetState(int(slave.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	stateBefore := settleState(t, lab)
	command := newRootCommand(slave, slave)
	command.SetArgs([]string{"--state-dir", lab.state, "session", "--interactive"})
	done, stop := startSessionBrowserPTYOwner(command.ExecuteContext)
	defer stop()

	roots := frames.next("q/esc quit", treeHas(nil, "2 SESSIONS", "[+] "+treeP[:8]))
	if strings.Contains(strings.Join(roots, "\n"), "Spawn") || !strings.Contains(selectedLine(t, roots), treeP[:8]) {
		t.Fatalf("the first frame must hold roots only:\n%s", strings.Join(roots, "\n"))
	}
	frames.send("\x1b[C") // Right opens P
	opened := frames.next("q/esc quit", treeHas(nil, "Spawn"))
	if !strings.Contains(strings.Join(opened, "\n"), "[-] ") || strings.Contains(strings.Join(opened, "\n"), "Review") {
		t.Fatalf("Right must open exactly one level:\n%s", strings.Join(opened, "\n"))
	}
	frames.send("\x1b[B") // Down: C
	frames.next("q/esc quit", func(lines []string) bool { return strings.Contains(selectedLine(t, lines), "Spawn") })
	frames.send("\r")
	overview := frames.next("q/esc back", treeHas(nil, "[OVERVIEW]", "ROLE", "PARENT", "ROOT", "SCOPE"))
	text := strings.Join(overview, "\n")
	for _, want := range []string{"Spawn", treeP, "Work"} {
		if !strings.Contains(text, want) {
			t.Fatalf("overview lacks %q:\n%s", want, text)
		}
	}
	frames.send("\x1b[D") // Left from Overview wraps to TOKENS
	tokens := frames.next("q/esc back", treeHas(nil, "[TOKENS]", "SELF", "DESCENDANTS", "TOTAL"))
	if strings.Contains(strings.Join(tokens, "\n"), "GUARDIAN") {
		t.Fatalf("no independent subtotal exists:\n%s", strings.Join(tokens, "\n"))
	}
	frames.send("\x1b") // Esc: back to the same row and open branches
	back := frames.next("q/esc quit", func(lines []string) bool { return strings.Contains(selectedLine(t, lines), "Spawn") })
	if !strings.Contains(strings.Join(back, "\n"), "[-] ") {
		t.Fatalf("returning from the viewer closed a branch:\n%s", strings.Join(back, "\n"))
	}

	for _, size := range [][2]uint16{{48, 10}, {120, 40}} {
		frames.resize(slave, size[0], size[1], true)
		frame := frames.next("q/esc quit", func(lines []string) bool {
			return len(lines) > 0 && strings.Contains(strings.Join(lines, "\n"), "row 2/") && strings.Contains(selectedLine(t, lines), "Spawn")
		})
		treeFits(t, frame, int(size[0]), int(size[1]))
	}
	frames.resize(slave, 80, 24, true)
	frames.next("q/esc quit", treeHas(nil, "row 2/"))

	// Switch to an empty scope and back: the opened branches and the first
	// root come back with the Work tree.
	frames.send("s")
	frames.next("esc cancel", treeHas(nil, "SESSION SCOPE"))
	frames.send("\x1b[B\r") // Auxiliary
	frames.next("q/esc quit", treeHas(nil, "No auxiliary sessions in this selection."))
	frames.send("s")
	frames.next("esc cancel", treeHas(nil, "SESSION SCOPE"))
	frames.send("\x1b[A\r") // Work
	again := frames.next("q/esc quit", treeHas(nil, "Scope: work", "Spawn"))
	if !strings.Contains(selectedLine(t, again), treeP[:8]) {
		t.Fatalf("a returned scope selects its first root:\n%s", strings.Join(again, "\n"))
	}

	frames.send("q")
	frames.restored()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the browser did not exit after q")
	}
	if after, err := term.GetState(int(slave.Fd())); err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("terminal state was not restored: %v", err)
	}
	if after := stateFileBytes(t, lab.state); !reflect.DeepEqual(stateBefore, after) {
		for name := range after {
			if after[name] != stateBefore[name] {
				t.Logf("changed: %s (%d -> %d bytes)", name, len(stateBefore[name]), len(after[name]))
			}
		}
		t.Fatal("browsing the tree wrote to the state")
	}
}

// Escape leaves a node opened straight from `session show`, and Tokens pages
// the node's own calls without touching the tree summary.
func TestCodexSessionTreePTYViewerPagesTokensAndLeavesWithEscape(t *testing.T) {
	lab := newTreeLab(t)
	nodes := treeBasic()
	for index := 0; index < 24; index++ {
		nodes[0].calls = append(nodes[0].calls, treeCall{response: fmt.Sprintf("resp-more-%02d", index),
			at: fmt.Sprintf("2026-11-12T03:10:%02dZ", index), input: 1, output: 1})
	}
	for _, node := range nodes {
		lab.write(t, node)
	}
	lab.scan(t)
	frames, slave := openTreePTY(t, 80, 24)
	stateBefore := settleState(t, lab)
	var stderr bytes.Buffer
	exit := make(chan int, 1)
	go func() {
		exit <- execute([]string{"--state-dir", lab.state, "session", "show", treeP, "--client", "codex", "--interactive"}, slave, slave, &stderr)
	}()

	frames.next("q/esc back", treeHas(nil, "[OVERVIEW]", "ROLE", "Root"))
	frames.send("\x1b[D")
	first := frames.next("q/esc back", treeHas(nil, "[TOKENS]", "page 1/2", "SELF"))
	treeFits(t, first, 80, 24)
	if text := strings.Join(first, "\n"); !strings.Contains(text, "#1 ") || strings.Contains(text, "#21 ") || !strings.Contains(text, "SELF         I 124") {
		t.Fatalf("the first page lists the node's own first calls:\n%s", text)
	}
	frames.send("\x1b[6~") // PgDn
	second := frames.next("q/esc back", treeHas(nil, "page 2/2", "SELF", "TOTAL"))
	treeFits(t, second, 80, 24)
	if text := strings.Join(second, "\n"); !strings.Contains(text, "#21 ") || strings.Contains(text, "#1 ") || !strings.Contains(text, "SELF         I 124") || !strings.Contains(text, "TOTAL        I 204") {
		t.Fatalf("the second page continues the calls and keeps the tree summary:\n%s", text)
	}
	frames.send("\x1b")
	frames.restored()
	select {
	case code := <-exit:
		if code != 0 || stderr.Len() != 0 {
			t.Fatalf("exit=%d stderr=%q", code, &stderr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the viewer did not exit on Escape")
	}
	if after := stateFileBytes(t, lab.state); !reflect.DeepEqual(stateBefore, after) {
		t.Fatal("viewing a node wrote to the state")
	}
}

// treeBrowser is the session browser running on a terminal of its own, with
// the terminal and the state it must leave as it found them.
type treeBrowser struct {
	t           *testing.T
	lab         *treeLab
	frames      *ptyFrames
	slave       *os.File
	done        <-chan error
	termBefore  *term.State
	stateBefore map[string]string
}

func startTreeBrowser(t *testing.T, lab *treeLab, cols, rows uint16) *treeBrowser {
	t.Helper()
	frames, slave := openTreePTY(t, cols, rows)
	before, err := term.GetState(int(slave.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	stateBefore := settleState(t, lab)
	command := newRootCommand(slave, slave)
	command.SetArgs([]string{"--state-dir", lab.state, "session", "--interactive"})
	done, stop := startSessionBrowserPTYOwner(command.ExecuteContext)
	t.Cleanup(stop)
	return &treeBrowser{t: t, lab: lab, frames: frames, slave: slave, done: done, termBefore: before, stateBefore: stateBefore}
}

// finish waits, within a bound, for the browser to return without an error,
// then checks the terminal and the state are as they were.
func (b *treeBrowser) finish() {
	b.t.Helper()
	select {
	case err := <-b.done:
		if err != nil {
			b.t.Fatalf("the browser returned %v", err)
		}
	case <-time.After(3 * time.Second):
		b.t.Fatal("the browser did not exit")
	}
	if after, err := term.GetState(int(b.slave.Fd())); err != nil || !reflect.DeepEqual(b.termBefore, after) {
		b.t.Fatalf("terminal state was not restored: %v", err)
	}
	if after := stateFileBytes(b.t, b.lab.state); !reflect.DeepEqual(b.stateBefore, after) {
		b.t.Fatal("browsing the tree wrote to the state")
	}
}

// onRow matches a frame whose position line reads row k and whose selected
// row holds every part.
func (b *treeBrowser) onRow(k int, parts ...string) func([]string) bool {
	return func(lines []string) bool {
		text := strings.Join(lines, "\n")
		if !strings.Contains(text, fmt.Sprintf("row %d/", k)) {
			return false
		}
		for _, line := range lines {
			if strings.HasPrefix(line, "> ") {
				for _, part := range parts {
					if !strings.Contains(line, part) {
						return false
					}
				}
				return true
			}
		}
		return false
	}
}

const treeBrowserEnd = "q/esc quit"

// openDeepGuardian opens one level at a time down to the Guardian L, four
// levels below its root: P, C, R, D, L are rows 1 to 5 once opened.
func (b *treeBrowser) openDeepGuardian() []string {
	b.t.Helper()
	b.frames.next(treeBrowserEnd, b.onRow(1, "[+] "))
	for row := 1; row <= 3; row++ {
		b.frames.send("\x1b[C")
		b.frames.next(treeBrowserEnd, b.onRow(row, "[-] "))
		b.frames.send("\x1b[B")
		b.frames.next(treeBrowserEnd, b.onRow(row+1))
	}
	b.frames.send("\x1b[C")
	b.frames.next(treeBrowserEnd, b.onRow(4, "[-] "))
	b.frames.send("\x1b[B")
	return b.frames.next(treeBrowserEnd, b.onRow(5, "Guardian"))
}

// A snapshot with an unconnected node and a legacy row is partial. In the
// smallest terminal the notice is one line, the selected row, preview, position
// and keys keep their rows, and nothing is written.
func TestCodexSessionTreePTYPartialCoverageTakesOneLineAt48x10(t *testing.T) {
	browser := startTreeBrowser(t, partialTreeLab(t), 48, 10)
	frame := browser.frames.next(treeBrowserEnd, treeHas(nil, "2 SESSIONS", "row 1/2"))
	treeFits(t, frame, 48, 10)
	notices := 0
	for _, line := range frame {
		if strings.HasPrefix(line, "PARTIAL") {
			notices++
			if !strings.HasPrefix(line, sessionTreeLinksCopy) {
				t.Fatalf("notice %q, want the unavailable-links notice", line)
			}
		}
	}
	text := strings.Join(frame, "\n")
	if notices != 1 || len(frame) != 10 || !strings.Contains(selectedLine(t, frame), "codex") || !strings.Contains(text, "←/→ tree") || strings.Contains(text, sessionTreeRescanCopy) {
		t.Fatalf("%d notices in %d rows:\n%s", notices, len(frame), text)
	}
	browser.frames.send("\x1b[B\x1b[C") // the second root opens its one child
	opened := browser.frames.next(treeBrowserEnd, browser.onRow(2, "[-] "))
	treeFits(t, opened, 48, 10)
	if got := strings.Count(strings.Join(opened, "\n"), "PARTIAL"); got != 1 {
		t.Fatalf("an opened branch changed the notice count to %d:\n%s", got, strings.Join(opened, "\n"))
	}
	browser.frames.send("q")
	browser.frames.restored()
	browser.finish()
}

// A deep Guardian with a 36-character ID and a CJK title keeps its role, depth
// and whole characters at 80 and 120 columns; opened in the viewer, its
// overview names its full parent and root IDs.
func TestCodexSessionTreePTYDeepNodeWithCJKTitleAt80And120Columns(t *testing.T) {
	const title = "逐笔核对压缩后会话的归属与已知用量"
	lab := newTreeLab(t)
	lab.titles(t, map[string]string{treeL: title})
	for _, node := range treeDeep() {
		lab.write(t, node)
	}
	lab.scan(t)
	browser := startTreeBrowser(t, lab, 80, 24)
	narrow := browser.openDeepGuardian()
	treeFits(t, narrow, 80, 24)
	if cell := selectedLine(t, narrow); !strings.Contains(cell, "d4 [+] 8… Guardian") || !strings.Contains(cell, "WORK codex") {
		t.Fatalf("80 columns: selected row %q", cell)
	}
	if text := strings.Join(narrow, "\n"); !strings.Contains(text, "SELECTED · depth 4 · "+title) || !strings.Contains(text, "row 5/6") {
		t.Fatalf("80 columns: preview or position missing:\n%s", text)
	}
	browser.frames.resize(browser.slave, 120, 24, true)
	wide := browser.frames.next(treeBrowserEnd, browser.onRow(5, "depth 4 [+] 8199b283-463… Guardian"))
	treeFits(t, wide, 120, 24)
	if text := strings.Join(wide, "\n"); !strings.Contains(text, "SELECTED · depth 4 · "+title) || strings.Count(text, "�") != 0 {
		t.Fatalf("120 columns: the title was cut inside a character:\n%s", text)
	}
	browser.frames.resize(browser.slave, 80, 24, true)
	browser.frames.next(treeBrowserEnd, browser.onRow(5, "d4 [+] 8… Guardian"))

	browser.frames.send("\r")
	overview := browser.frames.next("q/esc back", treeHas(nil, "[OVERVIEW]", "ROLE", "PARENT", "ROOT"))
	treeFits(t, overview, 80, 24)
	if text := strings.Join(overview, "\n"); !strings.Contains(text, "Guardian") || !strings.Contains(text, treeD) || !strings.Contains(text, treeP) {
		t.Fatalf("overview lacks the role or a full 36-character ID:\n%s", text)
	}
	browser.frames.send("\x1b")
	browser.frames.next(treeBrowserEnd, browser.onRow(5, "Guardian"))
	browser.frames.send("q")
	browser.frames.restored()
	browser.finish()
}

// Below 48 columns or 10 rows only the size notice and the way out remain;
// growing the terminal back returns the same place.
func TestCodexSessionTreePTYTooSmallTerminalKeepsPlaceAndWayOut(t *testing.T) {
	browser := startTreeBrowser(t, deepLab(t), 80, 24)
	browser.frames.next(treeBrowserEnd, browser.onRow(1, "[+] "))
	browser.frames.send("\x1b[C\x1b[B")
	browser.frames.next(treeBrowserEnd, browser.onRow(2, "Spawn"))
	for _, size := range [][2]uint16{{40, 8}, {47, 24}, {80, 9}} {
		browser.frames.resize(browser.slave, size[0], size[1], true)
		small := browser.frames.next(treeBrowserEnd, treeHas(nil, "Terminal too small for session browser.", "Resize to at least 48x10."))
		if strings.Join(small, "\n") != "AGENTDECK · SESSIONS\nTerminal too small for session browser.\nResize to at least 48x10.\nq/esc quit" {
			t.Fatalf("%dx%d notice = %q", size[0], size[1], small)
		}
		treeFits(t, small, int(size[0]), int(size[1]))
	}
	browser.frames.resize(browser.slave, 48, 10, true)
	exact := browser.frames.next(treeBrowserEnd, browser.onRow(2, "Spawn"))
	treeFits(t, exact, 48, 10)
	browser.frames.resize(browser.slave, 80, 24, true)
	back := browser.frames.next(treeBrowserEnd, browser.onRow(2, "Spawn"))
	if text := strings.Join(back, "\n"); !strings.Contains(text, "[-] ") || strings.Contains(text, "Terminal too small") {
		t.Fatalf("growing the terminal lost the opened branch:\n%s", text)
	}
	browser.frames.resize(browser.slave, 40, 8, true)
	browser.frames.next(treeBrowserEnd, treeHas(nil, "Terminal too small"))
	browser.frames.send("q") // the way out works in the notice too
	browser.frames.restored()
	browser.finish()
}

// Ctrl-C leaves the browser and EOF (the terminal closing) ends it; both
// restore the terminal and neither writes the state.
func TestCodexSessionTreePTYCtrlCAndEOFLeaveAndRestoreTheTerminal(t *testing.T) {
	t.Run("ctrl-c", func(t *testing.T) {
		browser := startTreeBrowser(t, deepLab(t), 80, 24)
		browser.frames.next(treeBrowserEnd, browser.onRow(1, "[+] "))
		browser.frames.send("\x1b[C\x1b[B\r") // inside a node's viewer too
		browser.frames.next("q/esc back", treeHas(nil, "[OVERVIEW]"))
		browser.frames.send("\x03")
		browser.frames.restored()
		browser.finish()
	})
	t.Run("ctrl-c in the list", func(t *testing.T) {
		browser := startTreeBrowser(t, deepLab(t), 80, 24)
		browser.frames.next(treeBrowserEnd, browser.onRow(1, "[+] "))
		browser.frames.send("\x03")
		browser.frames.restored()
		browser.finish()
	})
	t.Run("eof", func(t *testing.T) {
		browser := startTreeBrowser(t, deepLab(t), 80, 24)
		browser.frames.next(treeBrowserEnd, browser.onRow(1, "[+] "))
		if err := browser.frames.master.Close(); err != nil {
			t.Fatal(err)
		}
		browser.finish()
	})
}

// Without a terminal the interactive entries fail the way they always did and
// name the plain commands that give the same data.
func TestCodexSessionTreeInteractiveWithoutATerminalFailsBeforeReading(t *testing.T) {
	lab := deepLab(t)
	before := stateFileBytes(t, lab.state)
	for _, args := range [][]string{{"session", "--interactive"}, {"session", "show", treeP, "--client", "codex", "--interactive"}} {
		result := lab.run(t, args...)
		if result.exit == 0 || result.stdout != "" || !strings.Contains(result.stderr, "TTY") {
			t.Fatalf("%v: exit=%d stdout=%q stderr=%q", args, result.exit, result.stdout, result.stderr)
		}
	}
	if after := stateFileBytes(t, lab.state); !reflect.DeepEqual(before, after) {
		t.Fatal("a refused interactive command wrote to the state")
	}
}
