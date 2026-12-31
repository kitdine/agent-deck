package quota

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func markerRecord(t *testing.T, dir *os.File, client Client) queryRecord {
	t.Helper()
	marker, err := openQuotaQueryMarker(dir, client)
	if err != nil {
		t.Fatal(err)
	}
	defer marker.Close()
	record, err := readQueryRecord(marker)
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func processLives(pid int) bool {
	const zombie = 5
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	return err == nil && info.Proc.P_stat != zombie
}

func waitProcessEnd(t *testing.T, pid int) {
	t.Helper()
	for until := time.Now().Add(10 * time.Second); processLives(pid); time.Sleep(time.Millisecond) {
		if time.Now().After(until) {
			t.Fatalf("process %d did not end", pid)
		}
	}
}

// heldClient is a client program that names its process and then runs until
// the test has looked at it. It gives up in the end.
type heldClient struct{ dir string }

func newHeldClient(t *testing.T) heldClient {
	held := heldClient{t.TempDir()}
	t.Cleanup(func() { held.release(t) })
	return held
}

func (h heldClient) script() string {
	return `echo $$ > '` + h.dir + `/new' && /bin/mv '` + h.dir + `/new' '` + h.dir + `/pid'
n=0
while [ ! -e '` + h.dir + `/release' ] && [ $n -lt 300 ]; do n=$((n+1)); /bin/sleep .02; done
`
}

// program is a file with that script.
func (h heldClient) program(t *testing.T) string {
	t.Helper()
	path := filepath.Join(h.dir, "program")
	if err := os.WriteFile(path, []byte(h.script()), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

// stillNamed checks that the client outlived its query and that the marker
// goes on naming its group, so that no other query starts either.
func (h heldClient) stillNamed(t *testing.T, root *RefreshCore, client Client) {
	t.Helper()
	pid := h.pid(t)
	group, err := syscall.Getpgid(pid)
	if record := markerRecord(t, root.dir, client); err != nil || !processLives(pid) || record.Started != 1 || record.PID != int64(group) {
		t.Fatalf("%s marker = %+v for process %d of group %d, %v", client, record, pid, group, err)
	}
	if started, inFlight, err := root.queryStatus(client); started != 1 || !inFlight || err != nil {
		t.Errorf("status = %d queries, in flight %v, %v", started, inFlight, err)
	}
}

func (h heldClient) pid(t *testing.T) int {
	t.Helper()
	for until := time.Now().Add(20 * time.Second); ; time.Sleep(time.Millisecond) {
		raw, err := os.ReadFile(filepath.Join(h.dir, "pid"))
		if err == nil {
			pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
			if err != nil {
				t.Fatal(err)
			}
			return pid
		}
		if !errors.Is(err, os.ErrNotExist) || time.Now().After(until) {
			t.Fatalf("the client did not start: %v", err)
		}
	}
}

func (h heldClient) release(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(h.dir, "release"), nil, 0600); err != nil {
		t.Error(err)
	}
}

// check compares the marker with the client while that one runs, and lets it
// go on afterwards.
func (h heldClient) check(t *testing.T, dir *os.File, client Client) {
	t.Helper()
	pid := h.pid(t)
	record := markerRecord(t, dir, client)
	group, err := syscall.Getpgid(pid)
	if err != nil || !processLives(pid) {
		t.Fatalf("%s ended before it was looked at: %v", client, err)
	}
	h.release(t)
	leader, err := unix.SysctlKinfoProc("kern.proc.pid", group)
	if err != nil {
		t.Fatal(err)
	}
	seconds, nanos := leader.Proc.P_starttime.Unix()
	if want := (queryRecord{1, int64(group), seconds, nanos / 1000}); record != want || group == pid || group == syscall.Getpgrp() {
		t.Errorf("%s marker = %+v, want %+v for process %d", client, record, want, pid)
	}
}

// Whatever starts a client under its marker has to name the client's process
// group there for as long as the client runs.
func TestResidentQuotaMarkerNamesEachClientsProcess(t *testing.T) {
	settled := func(t *testing.T, dir *os.File, done <-chan error, clients ...Client) {
		t.Helper()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("the released clients did not settle")
		}
		for _, client := range clients {
			if record := markerRecord(t, dir, client); record != (queryRecord{Started: 1}) {
				t.Errorf("%s marker after its query = %+v", client, record)
			}
		}
	}
	t.Run("refresh", func(t *testing.T) {
		f := newAntigravityCommandFixture(t)
		codex, claude, antigravity := newHeldClient(t), newHeldClient(t), newHeldClient(t)
		syntheticAntigravityExecutable(t, f.bin, antigravity.script()+syntheticAntigravityCommand)
		withFakeCodex(t, codex.script())
		withFakeClaude(t, claude.script())
		ctx, done := refreshContext(t), make(chan error, 1)
		go func() {
			_, _, _, err := f.scheduler.RunRefreshWithGuards(ctx, f.root, f.lock, TriggerManual, map[Client]Reason{ClientCodex: "", ClientClaude: "", ClientAntigravity: ""})
			done <- err
		}()
		codex.check(t, f.root.dir, ClientCodex)
		claude.check(t, f.root.dir, ClientClaude)
		antigravity.check(t, f.root.dir, ClientAntigravity)
		settled(t, f.root.dir, done, ClientCodex, ClientClaude, ClientAntigravity)
	})
	t.Run("sign-in", func(t *testing.T) {
		_, root, lock := refreshFixture(t)
		scheduler := &Scheduler{Store: root.Store(), ClaudeHome: t.TempDir(), MaxBackoff: time.Hour}
		held, program := newHeldClient(t), filepath.Join(t.TempDir(), "claude")
		// The usage query follows under the same marker and does not wait.
		body := "#!/bin/sh\n[ \"$*\" = 'auth status --json' ] || exit 19\n" + held.script()
		if err := os.WriteFile(program, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
		previous := claudeProseCommandArgs
		claudeProseCommandArgs = []string{program, "-p", "/usage"}
		t.Cleanup(func() { claudeProseCommandArgs = previous })
		ctx, done := refreshContext(t), make(chan error, 1)
		go func() {
			_, _, _, err := scheduler.RunRefreshWithGuards(ctx, root, lock, TriggerBackground, map[Client]Reason{ClientClaude: ""})
			done <- err
		}()
		held.check(t, root.dir, ClientClaude)
		settled(t, root.dir, done, ClientClaude)
	})
	t.Run("sample", func(t *testing.T) {
		f := newSampleFixture(t)
		f.sampler.Scheduler.ProbeCodex, f.sampler.Scheduler.ProbeClaudeProse = nil, nil
		dir, err := os.Open(f.sampler.StateRoot)
		if err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
		for client, fake := range map[Client]func(*testing.T, string){ClientCodex: withFakeCodex, ClientClaude: withFakeClaude} {
			held := newHeldClient(t)
			fake(t, held.script())
			done := make(chan error, 1)
			go func() {
				var failure *SampleError
				_, err := f.sampler.Run(t.Context(), SampleStart, client, "selected")
				if errors.As(err, &failure) && failure.Code == SampleProbeFailed {
					err = nil // the client answered nothing
				}
				done <- err
			}()
			held.check(t, dir, client)
			settled(t, dir, done, client)
		}
	})
}

// A client that the marker cannot name does not start, and that is reported as
// a broken marker, not as an answer of the client.
func TestResidentQuotaUnnamedProcessIsNotStarted(t *testing.T) {
	previous := queryGroupMembers
	t.Cleanup(func() { queryGroupMembers = previous })
	unlisted := errors.New("no process list")
	queryGroupMembers = func(int) ([]queryGroupMember, error) { return nil, unlisted }
	started := filepath.Join(t.TempDir(), "started")
	script := "echo \"$0 $*\" >> '" + started + "'\n"
	refused := func(t *testing.T, err error) {
		t.Helper()
		if !errors.Is(err, errQuotaQueryMarker) || !errors.Is(err, unlisted) {
			t.Errorf("refused start = %v", err)
		}
		if raw, err := os.ReadFile(started); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("a client started without a record: %s, %v", raw, err)
		}
	}
	for _, client := range quotaQueryClients {
		t.Run("refresh "+string(client), func(t *testing.T) {
			f := newAntigravityCommandFixture(t)
			syntheticAntigravityExecutable(t, f.bin, script+syntheticAntigravityCommand)
			withFakeCodex(t, script)
			withFakeClaude(t, script)
			_, _, _, err := f.scheduler.RunRefreshWithGuards(refreshContext(t), f.root, f.lock, TriggerManual, map[Client]Reason{client: ""})
			refused(t, err)
			if state, err := f.scheduler.scheduleState(t.Context(), client); err != nil || !state.usage.Envelope.FailureAt.IsZero() || !state.identity.AttemptedAt.IsZero() {
				t.Errorf("a refused start was recorded against %s: %+v, %v", client, state, err)
			}
			if _, err := os.Lstat(filepath.Join(f.root.Root(), antigravityCapabilityName)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("a refused start decided the capability: %v", err)
			}
		})
	}
	t.Run("usage with a local sign-in", func(t *testing.T) {
		useDefaultClaudeConfigDir(t)
		_, root, lock := refreshFixture(t)
		home, now := t.TempDir(), time.Now().UTC()
		claudeScheduleFixture{fetched: now, reset: now.Add(time.Hour), percent: 10}.write(t, home)
		withFakeClaude(t, script)
		scheduler := &Scheduler{Store: root.Store(), ClaudeHome: home, Interval: time.Minute, MaxBackoff: time.Hour}
		ctx := refreshContext(t)
		_, _, _, err := scheduler.RunRefreshWithGuards(ctx, root, lock, TriggerManual, map[Client]Reason{ClientClaude: ""})
		refused(t, err)
		if state, err := scheduler.scheduleState(ctx, ClientClaude); err != nil || state.identity.Source != PlanSourceClaudeLocalConfig || !state.usage.claudeSchedule.AttemptedAt.IsZero() {
			t.Errorf("a refused start was recorded as a usage query: %+v, %v", state, err)
		}
	})
	t.Run("sign-in", func(t *testing.T) {
		_, root, lock := refreshFixture(t)
		scheduler := &Scheduler{Store: root.Store(), ClaudeHome: t.TempDir(), MaxBackoff: time.Hour}
		program := filepath.Join(t.TempDir(), "claude")
		if err := os.WriteFile(program, []byte("#!/bin/sh\n"+script), 0700); err != nil {
			t.Fatal(err)
		}
		previous := claudeProseCommandArgs
		claudeProseCommandArgs = []string{program, "-p", "/usage"}
		t.Cleanup(func() { claudeProseCommandArgs = previous })
		ctx := refreshContext(t)
		_, _, _, err := scheduler.RunRefreshWithGuards(ctx, root, lock, TriggerManual, map[Client]Reason{ClientClaude: ""})
		refused(t, err)
		if state, err := scheduler.scheduleState(ctx, ClientClaude); err != nil || !state.identity.AttemptedAt.IsZero() {
			t.Errorf("a refused start was recorded as a sign-in: %+v, %v", state.identity, err)
		}
	})
	t.Run("sample", func(t *testing.T) {
		f := newSampleFixture(t)
		f.sampler.Scheduler.ProbeCodex, f.sampler.Scheduler.ProbeClaudeProse = nil, nil
		withFakeCodex(t, script)
		withFakeClaude(t, script)
		for _, client := range []Client{ClientCodex, ClientClaude} {
			_, err := f.sampler.Run(t.Context(), SampleStart, client, "selected")
			refused(t, err)
		}
	})
}

// A group ID is reserved only until the leader has been collected. After that
// a signal could reach strangers.
func TestResidentQuotaGroupIsNotSignaledWithoutItsLeader(t *testing.T) {
	signals := recordSignals(t, func(pid int, signal syscall.Signal) error {
		if _, err := unix.SysctlKinfoProc("kern.proc.pid", -pid); err != nil {
			t.Errorf("group %d was signaled without its leader: %v", -pid, err)
		}
		return syscall.Kill(pid, signal)
	})
	for name, program := range map[string][]string{
		"ends":                     {"/bin/sh", "-c", "exit 0"},
		"is canceled":              {"/bin/sleep", "20"},
		"has left and is canceled": {"/usr/bin/perl", "-e", leaveGroup + `sleep 20`},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(refreshContext(t))
			defer cancel()
			cmd := exec.Command(program[0], program[1:]...)
			output, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			var killed atomic.Bool
			group, err := startQueryProcess(ctx, cmd, func() { killed.Store(true) })
			if err != nil {
				t.Fatal(err)
			}
			if name == "has left and is canceled" {
				if _, err := output.Read(make([]byte, 5)); err != nil {
					t.Fatal(err)
				}
			}
			if name != "ends" {
				cancel()
			}
			err = group.wait()
			status := cmd.ProcessState.Sys().(syscall.WaitStatus)
			if (err == nil) != (name == "ends") || status.Signaled() && status.Signal() != syscall.SIGKILL {
				t.Errorf("the client ended with %v", err)
			}
			group.end()
			if killed.Load() != (name != "ends") {
				t.Errorf("the client was reported killed: %v", killed.Load())
			}
			killed.Store(false)
			sent := len(signals())
			group.cancel(func() { killed.Store(true) })
			if killed.Load() || sent == 0 || len(signals()) != sent {
				t.Errorf("a late cancellation reported %v after %d signals, now %v", killed.Load(), sent, signals())
			}
		})
	}
}

// os.Process collects a child on macOS before it notes the end. A client must
// be out of reach by then, so its end is seen while it still holds its ID.
func TestResidentQuotaClientIsOutOfReachBeforeItIsCollected(t *testing.T) {
	for name, script := range map[string]string{"has ended": "exit 0", "is running": "/bin/sleep .3"} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command("/bin/sh", "-c", script)
			group, err := startQueryProcess(refreshContext(t), cmd, nil)
			if err != nil {
				t.Fatal(err)
			}
			pid := cmd.Process.Pid
			if name == "has ended" {
				waitProcessEnd(t, pid)
			}
			begin := time.Now()
			if !awaitClientExit(pid) || name == "is running" && time.Since(begin) < 200*time.Millisecond {
				t.Errorf("the end of the client was not waited for, only %v", time.Since(begin))
			}
			waitProcessEnd(t, pid)
			if _, err := unix.SysctlKinfoProc("kern.proc.pid", pid); err != nil || cmd.ProcessState != nil {
				t.Errorf("the client was collected already: %v, %v", cmd.ProcessState, err)
			}
			if err := group.wait(); err != nil || !group.exited {
				t.Errorf("the client ended with %v, out of reach %v", err, group.exited)
			}
			group.end()
		})
	}
	t.Run("is not signaled any more", func(t *testing.T) {
		// Nothing but a signal to the client itself reaches this one.
		cmd := exec.Command("/usr/bin/perl", "-e", leaveGroup+`sleep 20`)
		output, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		group, err := startQueryProcess(refreshContext(t), cmd, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := output.Read(make([]byte, 5)); err != nil {
			t.Fatal(err)
		}
		group.exited = true
		group.cancel(func() { t.Error("a client that had ended was reported killed") })
		time.Sleep(50 * time.Millisecond)
		if !processLives(cmd.Process.Pid) {
			t.Error("the ID of a client that had ended was signaled")
		}
		group.exited = false
		group.cancel(nil)
		_ = group.wait()
		group.end()
	})
}

// leaveGroup makes a client leave its group and say so.
const leaveGroup = `setpgrp(0, 0); $| = 1; print "left\n"; `

// recordSignals replaces the signals sent to groups. send says what becomes of
// them.
func recordSignals(t *testing.T, send func(int, syscall.Signal) error) func() []int {
	var mu sync.Mutex
	var signaled []int
	previous := killQueryProcess
	t.Cleanup(func() { killQueryProcess = previous })
	killQueryProcess = func(pid int, signal syscall.Signal) error {
		mu.Lock()
		signaled = append(signaled, pid)
		mu.Unlock()
		return send(pid, signal)
	}
	return func() []int {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(signaled)
	}
}

func setQuotaQueryClock(t *testing.T, now func() time.Time) {
	previous := quotaQueryNow
	t.Cleanup(func() { quotaQueryNow = previous })
	quotaQueryNow = now
}

// The leader and what it starts to wait are not the query, and only a leader
// that still runs can be asked to end it.
func TestResidentQuotaGroupRunsWhileItsQueryDoes(t *testing.T) {
	started := time.Unix(2_000_000, 123456000)
	leader := queryGroupMember{pid: 41001, parent: 1, started: started}
	ended, later := leader, leader
	ended.zombie, later.started = true, started.Add(time.Microsecond)
	worker := queryGroupMember{pid: 41002, parent: 1, started: started}
	collected := worker
	collected.zombie = true
	previous := queryGroupMembers
	t.Cleanup(func() { queryGroupMembers = previous })
	for name, row := range map[string]struct {
		members             []queryGroupMember
		running, identified bool
	}{
		"nothing":                {},
		"leader":                 {[]queryGroupMember{leader}, false, true},
		"leader that waits":      {[]queryGroupMember{leader, {pid: 41003, parent: leader.pid}}, false, true},
		"worker":                 {[]queryGroupMember{leader, worker}, true, true},
		"ended worker":           {[]queryGroupMember{leader, collected}, false, true},
		"worker, leader ended":   {[]queryGroupMember{worker, ended}, true, false},
		"worker, leader is gone": {[]queryGroupMember{worker}, true, false},
		"another leader":         {[]queryGroupMember{worker, later}, false, false},
	} {
		queryGroupMembers = func(int) ([]queryGroupMember, error) { return row.members, nil }
		if running, identified, err := queryGroupRuns(leader.pid, &started); running != row.running || identified != row.identified || err != nil {
			t.Errorf("%s: runs %v, identified %v, %v", name, running, identified, err)
		}
	}
}

// What a killed helper leaves behind is a query in flight until the refresh it
// belonged to would have ended. After that it makes room for the next one. The
// helper that wants to query asks for that and sends no signal: it cannot know
// whose process an ID names by then.
func TestResidentQuotaLeftoverQuery(t *testing.T) {
	const within, overdue = RefreshTimeout - time.Millisecond, RefreshTimeout
	_, root, _ := refreshFixture(t)
	for _, row := range []struct {
		name    string
		age     time.Duration
		change  func(t *testing.T, f *leftoverFixture)
		waiting bool // a refresh takes it for a query in flight
		asked   bool // a new query asks for its end
		refused bool // the new query does not start
	}{
		{name: "within the budget", age: within, waiting: true, refused: true},
		{name: "overdue", age: overdue, asked: true},
		{name: "overdue and cannot be ended", age: overdue, asked: true, refused: true, change: func(t *testing.T, f *leftoverFixture) { f.stop(t) }},
		{name: "a process has left", age: overdue, asked: true, change: func(t *testing.T, f *leftoverFixture) { f.leave(t) }},
		{name: "another end is asked for", age: within, waiting: true, refused: true, change: func(t *testing.T, f *leftoverFixture) { f.askAnother(t) }},
		{name: "ended and not collected", age: within, change: func(t *testing.T, f *leftoverFixture) { f.kill(t, f.worker) }},
		{name: "leader started a microsecond later", age: overdue, change: func(_ *testing.T, f *leftoverFixture) { f.record.StartedMicros-- }},
		{name: "leader started a microsecond earlier", age: within, change: func(_ *testing.T, f *leftoverFixture) { f.record.StartedMicros++ }},
		{name: "leader is gone", age: overdue, waiting: true, refused: true, change: func(t *testing.T, f *leftoverFixture) { f.kill(t, f.leader) }},
		{name: "another group", age: overdue, change: func(_ *testing.T, f *leftoverFixture) { f.record.PID = 1 }},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newLeftoverFixture(t, root, ClientClaude)
			if row.change != nil {
				row.change(t, f)
			}
			if err := writeQueryRecord(f.marker, f.record); err != nil {
				t.Fatal(err)
			}
			f.setAge(t, row.age)
			signals := recordSignals(t, syscall.Kill)
			running := processLives(f.worker)

			if queries, inFlight, err := root.queryStatus(ClientClaude); err != nil || inFlight != row.waiting || queries != 1 {
				t.Errorf("status = %d queries, in flight %v, %v, want %v", queries, inFlight, err, row.waiting)
			}
			limit := 10 * time.Second
			if row.refused {
				limit = 300 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(t.Context(), limit)
			defer cancel()
			query, err := beginQuotaQuery(ctx, root.dir, ClientClaude)
			if query != nil {
				defer query.release()
			}
			if row.refused != errors.Is(err, errQuotaQueryInFlight) || !row.refused && err != nil {
				t.Errorf("a new query = %v, want refused %v", err, row.refused)
			}
			if want := running && (!row.asked || row.refused); processLives(f.worker) != want {
				t.Errorf("the leftover runs = %v, want %v", !want, want)
			}
			if f.left != 0 && !processLives(f.left) {
				t.Error("a process that had left the group was ended")
			}
			if sent := signals(); len(sent) != 0 || f.asked(t) != row.asked {
				t.Errorf("asked for the end = %v, want %v, signals went to %v", !row.asked, row.asked, sent)
			}
			want := queryRecord{Started: 2}
			if row.refused {
				want = f.record
			}
			if record := markerRecord(t, root.dir, ClientClaude); record != want {
				t.Errorf("marker = %+v, want %+v", record, want)
			}
		})
	}
	t.Run("processes cannot be listed", func(t *testing.T) {
		f := newLeftoverFixture(t, root, ClientClaude)
		signals := recordSignals(t, syscall.Kill)
		unlisted, previous := errors.New("no process list"), queryGroupMembers
		t.Cleanup(func() { queryGroupMembers = previous })
		queryGroupMembers = func(int) ([]queryGroupMember, error) { return nil, unlisted }
		if _, inFlight, err := root.queryStatus(ClientClaude); inFlight || !errors.Is(err, unlisted) {
			t.Errorf("status = in flight %v, %v", inFlight, err)
		}
		if _, err := beginQuotaQuery(refreshContext(t), root.dir, ClientClaude); !errors.Is(err, unlisted) || !errors.Is(err, errQuotaQueryMarker) {
			t.Errorf("a new query = %v", err)
		}
		if sent := signals(); len(sent) != 0 || f.asked(t) {
			t.Errorf("signals went to %v, asked for the end = %v", sent, f.asked(t))
		}
	})
}

// Antigravity asks for its marker in the middle of its own steps. A periodic
// query is an attempt only once the leftover has made room for it.
func TestResidentQuotaOverdueAntigravityLeftover(t *testing.T) {
	f := newAntigravityCommandFixture(t)
	calls := filepath.Join(f.home, "fixture-calls")
	attempted := func() time.Time {
		t.Helper()
		state, err := f.scheduler.scheduleState(t.Context(), ClientAntigravity)
		if err != nil {
			t.Fatal(err)
		}
		return state.usage.claudeSchedule.AttemptedAt
	}
	for _, trigger := range []Trigger{TriggerBackground, TriggerManual} {
		leftover := newLeftoverFixture(t, f.root, ClientAntigravity)
		leftover.setAge(t, RefreshTimeout)
		before := attempted()
		refresh := func(ctx context.Context, want Reason, wantErr error) {
			t.Helper()
			gates := map[Client]Reason{ClientAntigravity: ""}
			_, _, _, err := f.scheduler.RunRefreshWithGuards(ctx, f.root, f.lock, trigger, gates)
			if gates[ClientAntigravity] != want || !errors.Is(err, wantErr) {
				t.Errorf("trigger %d = %q, %v, want %q, %v", trigger, gates[ClientAntigravity], err, want, wantErr)
			}
		}
		resume := leftover.stop(t)
		ctx, cancel := context.WithCancel(refreshContext(t))
		stopped := make(chan bool, 1)
		go func() { // the budget ends before the leftover does
			defer cancel()
			for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(time.Millisecond) {
				if leftover.asked(t) {
					stopped <- true
					return
				}
			}
			stopped <- false
		}()
		if trigger == TriggerManual {
			refresh(ctx, RefreshQueryBusy, ErrQuotaDeliveryBusy)
		} else {
			refresh(ctx, "", nil)
		}
		if !<-stopped {
			t.Fatalf("trigger %d did not ask for the end of the leftover", trigger)
		}
		if raw, err := os.ReadFile(calls); !errors.Is(err, os.ErrNotExist) || !processLives(leftover.worker) {
			t.Fatalf("a new query ran beside the leftover: %q, %v", raw, err)
		}
		if at, record := attempted(), markerRecord(t, f.root.dir, ClientAntigravity); !at.Equal(before) || record != leftover.record {
			t.Errorf("a skipped query was recorded: attempted %v, before %v, marker %+v", at, before, record)
		}
		resume()

		refresh(refreshContext(t), "", nil)
		if raw, err := os.ReadFile(calls); err != nil || !strings.Contains(string(raw), "usage --json") || processLives(leftover.worker) {
			t.Fatalf("the next query ran %q, %v, the leftover runs %v", raw, err, processLives(leftover.worker))
		}
		if at := attempted(); trigger == TriggerBackground && !at.Equal(*f.now) {
			t.Errorf("the query was recorded as attempted at %v, want %v", at, *f.now)
		}
		if record := markerRecord(t, f.root.dir, ClientAntigravity); record != (queryRecord{Started: 2}) {
			t.Errorf("marker = %+v after one more query", record)
		}
		if err := os.Remove(calls); err != nil {
			t.Fatal(err)
		}
		*f.now = f.now.Add(time.Second)
	}

	// Without a query that is due there is nothing to make room for.
	leftover := newLeftoverFixture(t, f.root, ClientAntigravity)
	leftover.setAge(t, RefreshTimeout)
	f.cycle(TriggerBackground, "")
	if leftover.asked(t) || !processLives(leftover.worker) || markerRecord(t, f.root.dir, ClientAntigravity) != leftover.record {
		t.Error("a refresh without a due query ended the leftover")
	}
}

// killOnlyLeaders leaves the clients of a group running, as if they could not
// be ended.
func killOnlyLeaders(t *testing.T) {
	recordSignals(t, func(pid int, signal syscall.Signal) error { return syscall.Kill(-pid, signal) })
}

// A command whose process group does not end is a query in flight for the next
// command of the same refresh too. What it has answered still counts.
func TestResidentQuotaCommandDoesNotStartBesideThePreviousOne(t *testing.T) {
	const version, usage, credits = "--version", "usage --json", "-p /credits --output-format json"
	for _, row := range []struct {
		name, stuck string
		trigger     Trigger
		want        Reason
		wantErr     error
		calls, next []string
		committed   bool
	}{
		{"version, manual", version, TriggerManual, RefreshQueryBusy, ErrQuotaDeliveryBusy, []string{version}, []string{usage, credits}, false},
		{"version, periodic", version, TriggerBackground, "", nil, []string{version}, []string{usage, credits}, false},
		{"usage", usage, TriggerManual, ReasonProbeFailed, nil, []string{version, usage}, []string{usage, credits}, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newAntigravityCommandFixture(t)
			held := newHeldClient(t)
			syntheticAntigravityExecutable(t, f.bin, "if [ \"$*\" = '"+row.stuck+"' ]; then\n( exec /bin/sh '"+held.program(t)+"' ) >/dev/null 2>&1 &\nuntil [ -e '"+held.dir+"/pid' ]; do /bin/sleep .01; done\nfi\n"+syntheticAntigravityCommand)
			killOnlyLeaders(t)
			gates := map[Client]Reason{ClientAntigravity: ""}
			_, _, outcome, err := f.scheduler.RunRefreshWithGuards(refreshContext(t), f.root, f.lock, row.trigger, gates)
			if gates[ClientAntigravity] != row.want || !errors.Is(err, row.wantErr) || outcome.antigravityQuotaCommitted != row.committed {
				t.Errorf("refresh = %q, %v, committed %v", gates[ClientAntigravity], err, outcome.antigravityQuotaCommitted)
			}
			held.stillNamed(t, f.root, ClientAntigravity)
			raw, err := os.ReadFile(filepath.Join(f.home, "fixture-calls"))
			if want := strings.Join(row.calls, "\n") + "\n"; err != nil || string(raw) != want {
				t.Errorf("commands = %q, %v, want %q", raw, err, want)
			}
			held.release(t)
			waitProcessEnd(t, held.pid(t))
			f.cycle(TriggerManual, "", row.next...)
		})
	}
	t.Run("sign-in", func(t *testing.T) {
		_, root, lock := refreshFixture(t)
		held, dir := newHeldClient(t), t.TempDir()
		program, used := filepath.Join(dir, "claude"), filepath.Join(dir, "used")
		body := "#!/bin/sh\nif [ \"$*\" = 'auth status --json' ]; then\n( exec /bin/sh '" + held.program(t) + "' ) >/dev/null 2>&1 &\nuntil [ -e '" + held.dir + "/pid' ]; do /bin/sleep .01; done\necho '{\"loggedIn\":true,\"authMethod\":\"future\",\"apiProvider\":\"firstParty\"}'\nelse echo \"$*\" >> '" + used + "'; fi\n"
		if err := os.WriteFile(program, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
		previous := claudeProseCommandArgs
		claudeProseCommandArgs = []string{program, "-p", "/usage"}
		t.Cleanup(func() { claudeProseCommandArgs = previous })
		scheduler := &Scheduler{Store: root.Store(), ClaudeHome: t.TempDir(), MaxBackoff: time.Hour}
		refresh := func(want Reason) {
			t.Helper()
			gates := map[Client]Reason{ClientClaude: ""}
			if _, _, _, err := scheduler.RunRefreshWithGuards(refreshContext(t), root, lock, TriggerManual, gates); err != nil || gates[ClientClaude] != want {
				t.Errorf("refresh = %q, %v, want %q", gates[ClientClaude], err, want)
			}
		}
		killOnlyLeaders(t)
		refresh(RefreshQueryBusy)
		held.stillNamed(t, root, ClientClaude)
		if raw, err := os.ReadFile(used); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("usage ran beside the sign-in: %q, %v", raw, err)
		}
		held.release(t)
		waitProcessEnd(t, held.pid(t))
		refresh("")
		if raw, err := os.ReadFile(used); err != nil || string(raw) != "-p /usage\n" {
			t.Errorf("usage after the sign-in had ended = %q, %v", raw, err)
		}
	})
}

// leftoverFixture is a query as a killed helper leaves it.
type leftoverFixture struct {
	marker         *os.File
	record         queryRecord
	leader, worker int
	left           int // a process that leaves the group once it has been listed
	path           string
}

func newLeftoverFixture(t *testing.T, root *RefreshCore, client Client) *leftoverFixture {
	t.Helper()
	marker, err := openQuotaQueryMarker(root.dir, client)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = marker.Close() })
	f := &leftoverFixture{marker: marker, path: filepath.Join(root.Root(), marker.Name())}
	leader := exec.Command(queryLeader[0], queryLeader[1], strings.Replace(queryLeader[2], "/bin/sleep 1", "/bin/sleep .05", 1))
	leader.Env = []string{"MARKER=" + f.path}
	leader.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	input, err := leader.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := leader.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { defer close(ended); _ = leader.Wait() }()
	t.Cleanup(func() { _ = leader.Process.Kill(); <-ended })
	f.leader = leader.Process.Pid
	f.worker = f.start(t, "/bin/sleep", "30").Process.Pid
	// Nothing of an earlier query stays in the marker.
	if err := errors.Join(marker.Truncate(0), writeQueryRecord(marker, queryRecord{Started: 1})); err != nil {
		t.Fatal(err)
	}
	if f.record, err = (&quotaQuery{marker: marker}).register(f.leader); err != nil {
		t.Fatal(err)
	}
	// The helper named the request to its leader and is gone.
	if _, err := input.Write([]byte(f.record.endRequest() + "\n")); err != nil {
		t.Fatal(err)
	}
	if err := input.Close(); err != nil {
		t.Fatal(err)
	}
	return f
}

// start runs a process in the group of the leftover.
func (f *leftoverFixture) start(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: f.leader}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return cmd
}

func (f *leftoverFixture) kill(t *testing.T, pid int) {
	t.Helper()
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	waitProcessEnd(t, pid)
}

// setAge makes now the time at which the leftover has that age.
func (f *leftoverFixture) setAge(t *testing.T, age time.Duration) {
	started := time.Unix(f.record.StartedSeconds, f.record.StartedMicros*1000)
	setQuotaQueryClock(t, func() time.Time { return started.Add(age) })
}

// asked says whether the marker asks the leader to end the group.
func (f *leftoverFixture) asked(t *testing.T) bool {
	t.Helper()
	raw, err := os.ReadFile(f.path)
	if err != nil {
		t.Error(err)
	}
	return strings.Contains(string(raw), "\n"+f.record.endRequest()+"\n")
}

// askAnother leaves the request for a group with the same ID, and gives the
// leader the time to look at it.
func (f *leftoverFixture) askAnother(t *testing.T) {
	t.Helper()
	other := f.record
	other.StartedMicros++
	if _, err := f.marker.WriteAt([]byte("\n"+other.endRequest()+"\n"), int64(binary.Size(other))); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
}

// stop keeps the leader from obeying. resume withdraws what it was asked for
// and lets it go on.
func (f *leftoverFixture) stop(t *testing.T) (resume func()) {
	t.Helper()
	return stopLeader(t, f.path, f.leader)
}

func stopLeader(t *testing.T, path string, leader int) (resume func()) {
	t.Helper()
	if err := syscall.Kill(leader, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := errors.Join(os.Truncate(path, int64(binary.Size(queryRecord{}))), syscall.Kill(leader, syscall.SIGCONT)); err != nil {
			t.Fatal(err)
		}
	}
}

// leave adds a process that is in the group when a new query lists it, and has
// left before the query does anything with the list.
func (f *leftoverFixture) leave(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	exists := func(name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }
	f.left = f.start(t, "/usr/bin/perl", "-e", `chdir shift; sub note { open my $f, ">", shift } note("ready");
		until (-e "leave") { select undef, undef, undef, .002 } setpgrp 0, 0; note("left"); sleep 30`, dir).Process.Pid
	for until := time.Now().Add(10 * time.Second); !exists("ready"); time.Sleep(time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("the process that leaves did not start")
		}
	}
	previous, looks := queryGroupMembers, 0
	t.Cleanup(func() { queryGroupMembers = previous })
	queryGroupMembers = func(group int) ([]queryGroupMember, error) {
		members, err := previous(group)
		// The first look is the one that finds no query in flight.
		if looks++; looks != 2 || err != nil {
			return members, err
		}
		if !slices.ContainsFunc(members, func(m queryGroupMember) bool { return m.pid == f.left }) {
			t.Error("the process had left before it was listed")
		}
		if err := os.WriteFile(filepath.Join(dir, "leave"), nil, 0600); err != nil {
			t.Error(err)
		}
		for until := time.Now().Add(10 * time.Second); !exists("left"); time.Sleep(time.Millisecond) {
			if time.Now().After(until) {
				t.Error("the process did not leave")
				break
			}
		}
		return members, nil
	}
}

// residentQuotaLauncher is a client program that leaves the query to a second
// process, as an installed command can. The worker notes any other one that is
// still running when it starts, and runs until it is released.
func residentQuotaLauncher(t *testing.T) (dir, program string) {
	t.Helper()
	dir = t.TempDir()
	program = filepath.Join(dir, "client")
	worker := `#!/bin/sh
for other in $(/bin/cat "$0.pids" 2>/dev/null); do
	case $(/bin/ps -o stat= -p $other) in ''|Z*) ;; *) echo $other >> "$0.overlaps" ;; esac
done
echo $$ >> "$0.pids"
n=0
while [ ! -e "$0.release" ] && [ $n -lt 400 ]; do n=$((n+1)); /bin/sleep .05; done
`
	launcher := "#!/bin/sh\n/bin/sh '" + dir + "/worker' &\nwait\n"
	if err := errors.Join(os.WriteFile(filepath.Join(dir, "worker"), []byte(worker), 0700), os.WriteFile(program, []byte(launcher), 0700)); err != nil {
		t.Fatal(err)
	}
	return dir, program
}

// waitWorkers returns the workers once count of them have started.
func waitWorkers(t *testing.T, dir string, count int) (pids []int) {
	t.Helper()
	for until := time.Now().Add(20 * time.Second); ; time.Sleep(time.Millisecond) {
		raw, err := os.ReadFile(filepath.Join(dir, "worker.pids"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if lines := strings.Fields(string(raw)); len(lines) >= count {
			for _, line := range lines {
				pid, err := strconv.Atoi(line)
				if err != nil {
					t.Fatal(err)
				}
				pids = append(pids, pid)
			}
			return pids
		}
		if time.Now().After(until) {
			t.Fatalf("worker %d did not start: %q", count, raw)
		}
	}
}

func useClientProgram(t *testing.T, program string) {
	codex, claude := codexCommandArgs, claudeProseCommandArgs
	t.Cleanup(func() { codexCommandArgs, claudeProseCommandArgs = codex, claude })
	codexCommandArgs, claudeProseCommandArgs = []string{"/bin/sh", program}, []string{"/bin/sh", program}
}

// This is the whole way of a query whose helper was killed: in flight at
// first, then ended by the next refresh, so that two never run at once.
func TestResidentQuotaOverdueLeftoverEndsBeforeTheNextQuery(t *testing.T) {
	const peerRoot, peerProgram, peerClient = "AGENTDECK_QUOTA_LEFTOVER_ROOT", "AGENTDECK_QUOTA_LEFTOVER_PROGRAM", "AGENTDECK_QUOTA_LEFTOVER_CLIENT"
	if path := os.Getenv(peerRoot); path != "" {
		useClientProgram(t, os.Getenv(peerProgram))
		ctx := refreshContext(t)
		root, err := OpenRefreshCore(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		client := Client(os.Getenv(peerClient))
		query, err := beginQuotaQuery(ctx, root.dir, client)
		if err != nil {
			t.Fatal(err)
		}
		defer query.release()
		if client == ClientCodex {
			_, err = ProbeCodex(query.running(ctx), time.Now(), RefreshTimeout)
		} else {
			_, err = ProbeClaudeProse(query.running(ctx), time.Now(), RefreshTimeout)
		}
		t.Fatalf("the peer was not killed during its query: %v", err)
	}
	for _, client := range []Client{ClientCodex, ClientClaude} {
		t.Run(string(client), func(t *testing.T) {
			_, root, lock := refreshFixture(t)
			dir, program := residentQuotaLauncher(t)
			useClientProgram(t, program)
			release := sync.OnceFunc(func() {
				if err := os.WriteFile(filepath.Join(dir, "worker.release"), nil, 0600); err != nil {
					t.Error(err)
				}
			})
			defer release()
			peerCtx, stop := context.WithTimeout(t.Context(), 30*time.Second)
			defer stop()
			peer := exec.CommandContext(peerCtx, os.Args[0], "-test.run=^TestResidentQuotaOverdueLeftoverEndsBeforeTheNextQuery$", "-test.timeout=25s")
			peer.Env = append(os.Environ(), peerRoot+"="+root.Root(), peerProgram+"="+program, peerClient+"="+string(client))
			if err := peer.Start(); err != nil {
				t.Fatal(err)
			}
			old := waitWorkers(t, dir, 1)[0]
			if err := peer.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			_ = peer.Wait()
			record := markerRecord(t, root.dir, client)
			started := time.Unix(record.StartedSeconds, record.StartedMicros*1000)
			var age time.Duration
			setQuotaQueryClock(t, func() time.Time { return started.Add(age) })

			scheduler := Scheduler{Store: root.Store(), ClaudeHome: t.TempDir(), MaxBackoff: time.Hour}
			refresh := func(ctx context.Context, trigger Trigger, want Reason) {
				t.Helper()
				gates := map[Client]Reason{client: ""}
				if _, _, _, err := scheduler.RunRefreshWithGuards(ctx, root, lock, trigger, gates); err != nil || gates[client] != want {
					t.Errorf("refresh = %q, %v, want %q", gates[client], err, want)
				}
			}
			unchanged := func(when string) {
				t.Helper()
				if pids := waitWorkers(t, dir, 1); len(pids) != 1 || !processLives(old) {
					t.Fatalf("%s: workers %v, the first one runs %v", when, pids, processLives(old))
				}
			}
			age = RefreshTimeout - time.Millisecond
			refresh(refreshContext(t), TriggerManual, RefreshQueryBusy)
			unchanged("within the budget")
			age = RefreshTimeout
			signals := recordSignals(t, syscall.Kill)
			path := filepath.Join(root.Root(), "quota-query-"+string(client)+".lock")
			resume := stopLeader(t, path, int(record.PID))
			for trigger, want := range map[Trigger]Reason{TriggerManual: RefreshQueryBusy, TriggerLegacyManual: RefreshQueryBusy, TriggerBackground: ReasonProbeDisabled} {
				stuck, cancel := context.WithCancel(refreshContext(t))
				previous := queryGroupMembers
				looks := 0
				queryGroupMembers = func(group int) ([]queryGroupMember, error) {
					if looks++; looks > 3 {
						cancel() // the budget ends before the leftover does
					}
					return previous(group)
				}
				refresh(stuck, trigger, want)
				queryGroupMembers = previous
				cancel()
				unchanged("cannot be ended")
			}
			if sent := signals(); len(sent) != 0 {
				t.Errorf("signals went to %v", sent)
			}
			resume()

			ctx, done := refreshContext(t), make(chan struct{})
			go func() { defer close(done); refresh(ctx, TriggerManual, "") }()
			pids := waitWorkers(t, dir, 2)
			release()
			select {
			case <-done:
			case <-time.After(30 * time.Second):
				t.Fatal("the new query did not settle")
			}
			if overlaps, err := os.ReadFile(filepath.Join(dir, "worker.overlaps")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("queries overlapped with %q, %v", overlaps, err)
			}
			if len(pids) != 2 || processLives(old) {
				t.Errorf("workers %v, the first one runs %v", pids, processLives(old))
			}
			// The leader that waited for the leftover has nothing left to do.
			waitProcessEnd(t, int(record.PID))
		})
	}
}
