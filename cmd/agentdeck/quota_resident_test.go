package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/store/storetest"
)

// These bound a test that has gone wrong; none of them is a measurement. A held
// fixture ends before the request that waits for it, and a peer before its test.
const (
	residentQuotaHold = 15 * time.Second
	residentQuotaWait = 20 * time.Second
	residentQuotaPeer = 30 * time.Second
)

type residentQuotaResult struct {
	value desktopQuotaRefreshResult
	err   error
}

func residentQuotaRefresh(ctx context.Context, root *quota.RefreshCore, trigger quota.Trigger) <-chan residentQuotaResult {
	done := make(chan residentQuotaResult, 1)
	go func() {
		value, _, err := collectDesktopQuotaRefresh(ctx, root, trigger)
		done <- residentQuotaResult{value, err}
	}()
	return done
}

func waitResidentQuotaResult(t *testing.T, done <-chan residentQuotaResult) desktopQuotaRefreshResult {
	t.Helper()
	select {
	case result := <-done:
		if result.err != nil {
			t.Fatal(result.err)
		}
		return result.value
	case <-time.After(residentQuotaWait):
		t.Fatal("quota request did not settle")
		return desktopQuotaRefreshResult{}
	}
}

func openResidentQuotaTestRoot(t *testing.T, state string, clients ...quota.Client) *quota.RefreshCore {
	t.Helper()
	if len(clients) != 0 {
		seedQuotaState(t, state, func(settings *quota.Settings) {
			settings.ProbeEnabled = true
			settings.ProbeClients = clients
		}, "claude", "codex")
	}
	root, err := quota.OpenRefreshCore(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	return root
}

func setResidentQuotaService(t *testing.T, service desktop.Service) {
	t.Helper()
	previous := quotaRefreshService
	quotaRefreshService = func(_, _ string) desktop.Service { return service }
	t.Cleanup(func() { quotaRefreshService = previous })
}

func waitResidentQuotaFile(ctx context.Context, path string) error {
	timer := time.NewTicker(5 * time.Millisecond)
	defer timer.Stop()
	for {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func assertResidentQuotaGate(t *testing.T, result desktopQuotaRefreshResult, client string, want quota.Reason) {
	t.Helper()
	got, present := result.GateReasons[client]
	if !present || want == "" && got != nil || want != "" && (got == nil || *got != string(want)) {
		t.Fatalf("%s gate: %v, want %q", client, result.GateReasons, want)
	}
}

func TestResidentQuotaOtherClientContinuesWithoutReprobing(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	writeAntigravitySettings(t, home, "{}")
	state := filepath.Join(home, "state")
	root := openResidentQuotaTestRoot(t, state, quota.ClientClaude, quota.ClientAntigravity)
	ctx, cancel := context.WithTimeout(t.Context(), quota.RefreshTimeout)
	defer cancel()
	active := make(chan struct{})
	release := make(chan struct{})
	finish := sync.OnceFunc(func() { close(release) })
	defer finish()
	var claudeCalls atomic.Int32
	agy := newSyntheticAntigravityCLIProbe(t)
	setResidentQuotaService(t, desktop.Service{
		QuotaProbeClaudeIdentity: func(context.Context, string) quota.IdentityObservation {
			return quota.IdentityObservation{Failure: quota.IdentityProbeFailed}
		},
		QuotaProbeClaudeProse: func(ctx context.Context, _ time.Time, _ time.Duration) (quota.ClaudeProseResult, error) {
			if claudeCalls.Add(1) == 1 {
				close(active)
				select {
				case <-release:
				case <-ctx.Done():
					return quota.ClaudeProseResult{}, ctx.Err()
				case <-time.After(residentQuotaHold):
					return quota.ClaudeProseResult{}, errors.New("blocked Claude fixture timed out")
				}
			}
			return quota.ClaudeProseResult{Windows: []quota.Observation{{WindowKey: "five_hour", UsedPercent: 42, ResetsAt: time.Now().Add(time.Hour)}}}, nil
		},
		NewAntigravityProbe: func(string) (quota.AntigravityManualProbe, error) { return agy, nil },
	})
	first := residentQuotaRefresh(ctx, root, quota.TriggerLegacyManual)
	select {
	case <-active:
	case <-time.After(residentQuotaWait):
		t.Fatal("Claude fixture did not start")
	}
	second := residentQuotaRefresh(ctx, root, quota.TriggerManual)
	until, stop := context.WithTimeout(ctx, residentQuotaWait)
	defer stop()
	// Legacy never opens this marker. Its creation confirms that the
	// button's admission pass already checked Claude and reached Antigravity.
	if err := waitResidentQuotaFile(until, filepath.Join(state, "quota-query-antigravity.lock")); err != nil {
		t.Fatal(err)
	}
	select {
	case early := <-second:
		t.Fatalf("remaining client bypassed quota-refresh.lock: %+v", early)
	default:
	}
	finish()
	waitResidentQuotaResult(t, first)
	result := waitResidentQuotaResult(t, second)
	assertResidentQuotaGate(t, result, "claude", quota.RefreshQueryBusy)
	assertResidentQuotaGate(t, result, "antigravity", "")
	if claudeCalls.Load() != 1 || len(agy.calls) == 0 || agy.calls[0] != "/quota" {
		t.Fatalf("wrong probe counts after release: Claude %d, Antigravity %v", claudeCalls.Load(), agy.calls)
	}
}

// startResidentQuotaPeer runs a Codex query in another process and returns once
// the query is running. release lets it end; the test waits for its exit.
func startResidentQuotaPeer(t *testing.T, home, state string) (release func()) {
	t.Helper()
	ctx, stop := context.WithTimeout(t.Context(), residentQuotaPeer)
	peer := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestResidentQuotaExternalQuerySettlesBeforeRelease$", "-test.timeout=25s")
	peer.Env = append(os.Environ(), "AGENTDECK_RESIDENT_QUOTA_PEER="+state, "HOME="+home, "CFFIXED_USER_HOME="+home)
	if err := peer.Start(); err != nil {
		stop()
		t.Fatal(err)
	}
	release = sync.OnceFunc(func() {
		if err := os.WriteFile(filepath.Join(state, "fixture-release"), nil, 0600); err != nil {
			t.Error(err)
		}
		if err := peer.Wait(); err != nil {
			t.Errorf("isolated peer: %v", err)
		}
		stop()
	})
	t.Cleanup(release)
	ready, cancel := context.WithTimeout(ctx, residentQuotaWait)
	defer cancel()
	if err := waitResidentQuotaFile(ready, filepath.Join(state, "fixture-probing")); err != nil {
		t.Fatal(err)
	}
	return release
}

func TestResidentQuotaExternalQuerySettlesBeforeRelease(t *testing.T) {
	if state := os.Getenv("AGENTDECK_RESIDENT_QUOTA_PEER"); state != "" {
		root := openResidentQuotaTestRoot(t, state)
		ctx, cancel := context.WithTimeout(t.Context(), quota.RefreshTimeout)
		defer cancel()
		setResidentQuotaService(t, desktop.Service{
			QuotaProbeCodex: func(ctx context.Context, _ time.Time, _ time.Duration) (quota.CodexResult, error) {
				mark := filepath.Join(root.Root(), "fixture-probing")
				if err := os.WriteFile(mark, nil, 0600); err != nil {
					return quota.CodexResult{}, err
				}
				until, cancel := context.WithTimeout(ctx, residentQuotaHold)
				defer cancel()
				if err := waitResidentQuotaFile(until, filepath.Join(root.Root(), "fixture-release")); err != nil {
					return quota.CodexResult{}, err
				}
				return quota.CodexResult{AccountID: "fixture-codex"}, nil
			},
			NewAntigravityProbe: func(string) (quota.AntigravityManualProbe, error) {
				t.Error("the peer queried Antigravity")
				return nil, errors.New("not part of this fixture")
			},
		})
		// This refresh has no right to query Antigravity.
		select {
		case result := <-residentQuotaRefresh(ctx, root, quota.TriggerLegacyManual):
			if result.err != nil {
				t.Fatal(result.err)
			}
		case <-time.After(residentQuotaWait):
			t.Fatal("peer refresh did not settle")
		}
		return
	}
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(home, "state")
	root := openResidentQuotaTestRoot(t, state, quota.ClientCodex)
	ctx, cancel := context.WithTimeout(t.Context(), quota.RefreshTimeout)
	defer cancel()
	release := startResidentQuotaPeer(t, home, state)
	var calls atomic.Int32
	setResidentQuotaService(t, desktop.Service{QuotaProbeCodex: func(context.Context, time.Time, time.Duration) (quota.CodexResult, error) {
		calls.Add(1)
		return quota.CodexResult{}, nil
	}})
	for trigger, want := range map[quota.Trigger]quota.Reason{
		quota.TriggerManual: quota.RefreshQueryBusy, quota.TriggerLegacyManual: quota.RefreshQueryBusy, quota.TriggerBackground: quota.ReasonProbeDisabled,
	} {
		result := waitResidentQuotaResult(t, residentQuotaRefresh(ctx, root, trigger))
		assertResidentQuotaGate(t, result, "codex", want)
	}
	release()
	if calls.Load() != 0 {
		t.Fatalf("blocked requests ran %d local probes", calls.Load())
	}
}

func TestResidentQuotaExternalQueryLeavesTheOtherClientAdmitted(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	writeAntigravitySettings(t, home, "{}")
	state := filepath.Join(home, "state")
	root := openResidentQuotaTestRoot(t, state, quota.ClientCodex, quota.ClientAntigravity)
	ctx, cancel := context.WithTimeout(t.Context(), quota.RefreshTimeout)
	defer cancel()
	release := startResidentQuotaPeer(t, home, state)
	var codexCalls atomic.Int32
	agy := newSyntheticAntigravityCLIProbe(t)
	setResidentQuotaService(t, desktop.Service{
		QuotaProbeCodex: func(context.Context, time.Time, time.Duration) (quota.CodexResult, error) {
			codexCalls.Add(1)
			return quota.CodexResult{AccountID: "fixture-codex"}, nil
		},
		NewAntigravityProbe: func(string) (quota.AntigravityManualProbe, error) { return agy, nil },
	})
	button := residentQuotaRefresh(ctx, root, quota.TriggerManual)
	until, stop := context.WithTimeout(ctx, residentQuotaWait)
	defer stop()
	// The peer never opens this marker: the button has checked Codex by now.
	if err := waitResidentQuotaFile(until, filepath.Join(state, "quota-query-antigravity.lock")); err != nil {
		t.Fatal(err)
	}
	select {
	case early := <-button:
		t.Fatalf("the admitted client bypassed the other process's write lock: %+v", early)
	case <-time.After(75 * time.Millisecond):
	}
	release()
	result := waitResidentQuotaResult(t, button)
	assertResidentQuotaGate(t, result, "codex", quota.RefreshQueryBusy)
	assertResidentQuotaGate(t, result, "antigravity", "")
	if codexCalls.Load() != 0 || !slices.Equal(agy.calls, []string{"/quota", "/credits"}) {
		t.Fatalf("after the other process ended: Codex %d, Antigravity %v", codexCalls.Load(), agy.calls)
	}
}

// Both clients are selected for reading and only Codex is used officially. The
// other one has nothing to do here, so it must not hold back the answer.
func TestResidentQuotaRefusedClientDoesNotDelayAConflict(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(home, "state")
	seedQuotaState(t, state, func(settings *quota.Settings) {
		settings.ProbeEnabled = true
		settings.ProbeClients = []quota.Client{quota.ClientCodex, quota.ClientClaude}
	}, "codex")
	root := openResidentQuotaTestRoot(t, state)
	ctx, cancel := context.WithTimeout(t.Context(), quota.RefreshTimeout)
	defer cancel()
	release := startResidentQuotaPeer(t, home, state)
	var calls atomic.Int32
	setResidentQuotaService(t, desktop.Service{
		QuotaProbeCodex: func(context.Context, time.Time, time.Duration) (quota.CodexResult, error) {
			calls.Add(1)
			return quota.CodexResult{AccountID: "fixture-codex"}, nil
		},
		QuotaProbeClaudeProse: func(context.Context, time.Time, time.Duration) (quota.ClaudeProseResult, error) {
			calls.Add(1)
			return quota.ClaudeProseResult{}, nil
		},
	})
	for trigger, want := range map[quota.Trigger]quota.Reason{
		quota.TriggerManual: quota.RefreshQueryBusy, quota.TriggerLegacyManual: quota.RefreshQueryBusy, quota.TriggerBackground: quota.ReasonProbeDisabled,
	} {
		select {
		case result := <-residentQuotaRefresh(ctx, root, trigger):
			if result.err != nil {
				t.Fatal(result.err)
			}
			assertResidentQuotaGate(t, result.value, "codex", want)
			assertResidentQuotaGate(t, result.value, "claude", quota.ReasonNotOfficial)
			assertResidentQuotaGate(t, result.value, "antigravity", quota.ReasonProbeDisabled)
		case <-time.After(residentQuotaHold / 2):
			t.Fatalf("trigger %d waited for a client that may not be queried", trigger)
		}
	}
	release()
	if calls.Load() != 0 {
		t.Fatalf("the refused requests ran %d queries", calls.Load())
	}
	if _, err := os.Lstat(filepath.Join(state, "quota-query-claude.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the marker of a client that may not be queried was opened: %v", err)
	}
}

// What a client was refused when the action arrived, the action does not gain
// while it waits: nothing was recorded about that client's queries by then.
func TestResidentQuotaWaitingActionGainsNoRights(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(home, "state")
	seedQuotaState(t, state, func(settings *quota.Settings) {
		settings.ProbeEnabled = true
		settings.ProbeClients = []quota.Client{quota.ClientCodex, quota.ClientClaude}
	}, "codex")
	root := openResidentQuotaTestRoot(t, state)
	ctx, cancel := context.WithTimeout(t.Context(), quota.RefreshTimeout)
	defer cancel()
	lock, err := store.AcquireQuotaRefreshLock(ctx, root.Root(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	var codexCalls, claudeCalls atomic.Int32
	setResidentQuotaService(t, desktop.Service{
		QuotaProbeCodex: func(context.Context, time.Time, time.Duration) (quota.CodexResult, error) {
			codexCalls.Add(1)
			return quota.CodexResult{AccountID: "fixture-codex"}, nil
		},
		QuotaProbeClaudeIdentity: func(context.Context, string) quota.IdentityObservation {
			return quota.IdentityObservation{Failure: quota.IdentityProbeFailed}
		},
		QuotaProbeClaudeProse: func(context.Context, time.Time, time.Duration) (quota.ClaudeProseResult, error) {
			claudeCalls.Add(1)
			return quota.ClaudeProseResult{}, nil
		},
	})
	button := residentQuotaRefresh(ctx, root, quota.TriggerManual)
	until, stop := context.WithTimeout(ctx, residentQuotaWait)
	defer stop()
	if err := waitResidentQuotaFile(until, filepath.Join(state, "quota-query-codex.lock")); err != nil {
		t.Fatal(err)
	}
	if err := root.Core().RecordSelection(ctx, store.Selection{
		Client: "claude", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	result := waitResidentQuotaResult(t, button)
	assertResidentQuotaGate(t, result, "codex", "")
	assertResidentQuotaGate(t, result, "claude", quota.ReasonNotOfficial)
	if codexCalls.Load() != 1 || claudeCalls.Load() != 0 {
		t.Fatalf("the waiting button ran %d Codex and %d Claude queries", codexCalls.Load(), claudeCalls.Load())
	}
	assertResidentQuotaGate(t, waitResidentQuotaResult(t, residentQuotaRefresh(ctx, root, quota.TriggerManual)), "claude", "")
	if claudeCalls.Load() != 1 {
		t.Fatalf("the next button ran %d Claude queries", claudeCalls.Load())
	}
}

// Antigravity has a right to be queried and local work that needs none. An
// action keeps the right it had when it arrived, and does the local work for
// whatever is selected by the time it holds the lock.
func TestResidentQuotaWaitingActionGainsNoAntigravityQuery(t *testing.T) {
	const deselected = "client deselected"
	for _, row := range []struct {
		name    string
		reading bool
		clients []quota.Client
		route   string
		change  []string // the settings that change during the wait, or the route does
		reason  quota.Reason
	}{
		{"client selected", true, []quota.Client{quota.ClientCodex}, "{}", []string{"--clients", "codex,antigravity"}, quota.ReasonProbeDisabled},
		{"reading turned on", false, []quota.Client{quota.ClientCodex, quota.ClientAntigravity}, "{}", []string{"--reading", "on"}, quota.ReasonProbeDisabled},
		{"route changed", true, []quota.Client{quota.ClientCodex, quota.ClientAntigravity}, `{"modelProvider":"gemini"}`, nil, quota.ReasonNonSubscription},
		{deselected, true, []quota.Client{quota.ClientCodex, quota.ClientAntigravity}, "{}", []string{"--clients", "codex"}, quota.ReasonProbeDisabled},
	} {
		for trigger, name := range map[quota.Trigger]string{quota.TriggerManual: "button", quota.TriggerBackground: "periodic", quota.TriggerLegacyManual: "legacy"} {
			t.Run(row.name+"/"+name, func(t *testing.T) {
				home := t.TempDir()
				withTestHome(t, home)
				writeAntigravitySettings(t, home, row.route)
				state := filepath.Join(home, "state")
				seedQuotaState(t, state, func(settings *quota.Settings) {
					settings.ProbeEnabled, settings.ProbeClients = row.reading, row.clients
				}, "codex")
				root := openResidentQuotaTestRoot(t, state)
				ctx, cancel := context.WithTimeout(t.Context(), quota.RefreshTimeout)
				defer cancel()
				probes := newResidentQuotaProbes(t)
				setResidentQuotaService(t, probes.service(home, root.Root()))

				held, resume := make(chan struct{}), make(chan struct{})
				release := sync.OnceFunc(func() { close(resume) })
				defer release()
				hold := func() {
					close(held)
					select {
					case <-resume:
					case <-ctx.Done():
					}
				}
				changed := make(chan error, 1)
				if row.change != nil {
					previous := saveManagedQuotaSettings
					t.Cleanup(func() { saveManagedQuotaSettings = previous })
					saveManagedQuotaSettings = func(ctx context.Context, core *store.Store, lock *store.Lock, before, after quota.Settings, consent bool) error {
						hold()
						return previous(ctx, core, lock, before, after, consent)
					}
					go func() {
						changed <- run(append([]string{"--state-dir", state, "--format", "json", "desktop", "quota-settings"}, row.change...), bytes.NewReader(nil), &bytes.Buffer{})
					}()
				} else {
					lock, err := store.AcquireQuotaRefreshLock(ctx, root.Root(), 0)
					if err != nil {
						t.Fatal(err)
					}
					go func() {
						hold()
						writeAntigravitySettings(t, home, "{}")
						changed <- lock.Release()
					}()
				}
				select {
				case <-held:
				case err := <-changed:
					t.Fatalf("the change did not reach the write lock: %v", err)
				}
				// The action has read its settings when it asks for the home
				// directory, and its route when it opens the first marker.
				arrived, arrive := make(chan struct{}), sync.Once{}
				userHomeDir = func() (string, error) {
					arrive.Do(func() { close(arrived) })
					return home, nil
				}
				action := residentQuotaRefresh(ctx, root, trigger)
				select {
				case <-arrived:
				case early := <-action:
					t.Fatalf("the action did not wait: %+v", early)
				}
				if row.reading {
					until, stop := context.WithTimeout(ctx, residentQuotaWait)
					defer stop()
					if err := waitResidentQuotaFile(until, filepath.Join(state, "quota-query-codex.lock")); err != nil {
						t.Fatal(err)
					}
				}
				release()
				if err := <-changed; err != nil {
					t.Fatal(err)
				}
				want := row.reason
				if trigger == quota.TriggerLegacyManual && row.name != deselected {
					want = "" // it never had the right, and its local work is allowed
				}
				assertResidentQuotaGate(t, waitResidentQuotaResult(t, action), "antigravity", want)
				if calls := probes.antigravity.started(); len(calls) != 0 {
					t.Fatalf("the waiting action queried Antigravity: %v", calls)
				}
				var checked bool
				if err := root.Core().DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM quota_envelopes_v2 WHERE client='antigravity' AND applicable=1 AND applicable_reason='')`).Scan(&checked); err != nil {
					t.Fatal(err)
				}
				if checked == (row.name == deselected) {
					t.Fatalf("the route was checked locally: %v", checked)
				}
				next := waitResidentQuotaResult(t, residentQuotaRefresh(ctx, root, quota.TriggerManual))
				if row.name == deselected {
					assertResidentQuotaGate(t, next, "antigravity", quota.ReasonProbeDisabled)
				} else if assertResidentQuotaGate(t, next, "antigravity", ""); !slices.Equal(probes.antigravity.started(), []string{"/quota", "/credits"}) {
					t.Fatalf("the next button queried Antigravity with %v", probes.antigravity.started())
				}
			})
		}
	}
}

// This client leaves its query to a worker, as an installed command can. It
// knows no account. The worker runs until it is released, whatever happens to
// the programs that started it, and gives up in the end.
const residentQuotaLauncher = `#!/bin/sh
[ "$1" = auth ] && exit 1
/bin/sh "${0%/*}/worker" &
echo "$$ $!" >> "${0%/*}/queries"
wait
`

const residentQuotaWorker = `#!/bin/sh
n=0
while [ ! -e "${0%/*}/release" ] && [ $n -lt 300 ]; do
	n=$((n + 1))
	/bin/sleep 0.05
done
`

// A helper can end in the middle of its query: the App sends SIGTERM when an
// action is canceled or the App quits, and a crash gives no notice at all.
func TestResidentQuotaEndedHelperAndItsQuery(t *testing.T) {
	const peerState = "AGENTDECK_RESIDENT_QUOTA_ENDING_PEER"
	if state := os.Getenv(peerState); state != "" {
		withTestHome(t, filepath.Dir(state))
		runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-refresh", "--manual")
		return
	}
	for _, client := range []quota.Client{quota.ClientCodex, quota.ClientClaude} {
		for name, signal := range map[string]syscall.Signal{"terminated": syscall.SIGTERM, "killed": syscall.SIGKILL} {
			t.Run(string(client)+"/"+name, func(t *testing.T) {
				if signal == syscall.SIGKILL && runtime.GOOS != "darwin" {
					t.Skip("a leftover query is recognized on macOS only")
				}
				testResidentQuotaEndedHelper(t, client, signal, peerState)
			})
		}
	}
}

func testResidentQuotaEndedHelper(t *testing.T, client quota.Client, signal syscall.Signal, peerState string) {
	home := t.TempDir()
	withTestHome(t, home)
	state, bin := filepath.Join(home, "state"), filepath.Join(home, "bin")
	if err := errors.Join(os.Mkdir(bin, 0700), os.WriteFile(filepath.Join(bin, string(client)), []byte(residentQuotaLauncher), 0700),
		os.WriteFile(filepath.Join(bin, "worker"), []byte(residentQuotaWorker), 0700)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	root := openResidentQuotaTestRoot(t, state, client)
	type query struct{ launcher, worker int }
	queries := func() (started []query) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(bin, "queries"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		for _, line := range strings.SplitAfter(string(raw), "\n") {
			var q query
			if !strings.HasSuffix(line, "\n") {
				continue
			}
			if _, err := fmt.Sscan(line, &q.launcher, &q.worker); err != nil {
				t.Fatal(err)
			}
			started = append(started, q)
		}
		return started
	}
	refresh := func(trigger quota.Trigger, want quota.Reason, ran int) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), quota.RefreshTimeout)
		defer cancel()
		result := waitResidentQuotaResult(t, residentQuotaRefresh(ctx, root, trigger))
		assertResidentQuotaGate(t, result, string(client), want)
		if got := queries(); len(got) != ran {
			t.Fatalf("queries started so far = %v, want %d", got, ran)
		}
	}
	release := sync.OnceFunc(func() {
		if err := os.WriteFile(filepath.Join(bin, "release"), nil, 0600); err != nil {
			t.Error(err)
		}
	})
	defer release()
	ctx, stop := context.WithTimeout(t.Context(), residentQuotaPeer)
	defer stop()
	peer := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestResidentQuotaEndedHelperAndItsQuery$", "-test.timeout=25s")
	peer.Env = append(os.Environ(), peerState+"="+state)
	var output bytes.Buffer
	peer.Stdout, peer.Stderr = &output, &output
	if err := peer.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { defer close(exited); _ = peer.Wait() }()
	defer func() { stop(); <-exited }()
	for len(queries()) == 0 {
		select {
		case <-exited:
			t.Fatalf("the helper ended without a query: %s", output.String())
		case <-time.After(5 * time.Millisecond):
		}
	}
	first := queries()[0]
	if err := peer.Process.Signal(signal); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
	case <-time.After(residentQuotaHold / 2):
		t.Fatal("the helper outlived its signal")
	}
	ended := func(pid int) bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }
	settles := func(what string, pid int, limit time.Duration) {
		t.Helper()
		for until := time.Now().Add(limit); !ended(pid); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(until) {
				t.Fatalf("the %s goes on", what)
			}
		}
	}
	if signal == syscall.SIGTERM {
		// They have been killed by now. Whoever adopted them still has to
		// collect them. Nothing releases the worker before the next query.
		settles("launcher of an ended helper", first.launcher, residentQuotaHold/3)
		settles("worker of an ended helper", first.worker, residentQuotaHold/3)
	} else {
		if ended(first.launcher) || ended(first.worker) {
			t.Fatal("the query did not outlive its helper")
		}
		refresh(quota.TriggerManual, quota.RefreshQueryBusy, 1)
		// The worker is the query, with or without its launcher.
		if err := syscall.Kill(first.launcher, syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		settles("killed launcher", first.launcher, residentQuotaWait)
		refresh(quota.TriggerManual, quota.RefreshQueryBusy, 1)
		refresh(quota.TriggerBackground, quota.ReasonProbeDisabled, 1)
		if ended(first.worker) {
			t.Fatal("a query within its budget was ended")
		}
	}
	release()
	settles("released worker", first.worker, residentQuotaWait)
	refresh(quota.TriggerManual, "", 2)
}

func TestResidentQuotaLocalWriteWaitsAndRunsOriginalButton(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(home, "state")
	root := openResidentQuotaTestRoot(t, state, quota.ClientCodex)
	ctx, cancel := context.WithTimeout(t.Context(), quota.RefreshTimeout)
	defer cancel()
	lock, err := store.AcquireQuotaRefreshLock(ctx, root.Root(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	var calls atomic.Int32
	setResidentQuotaService(t, desktop.Service{QuotaProbeCodex: func(context.Context, time.Time, time.Duration) (quota.CodexResult, error) {
		calls.Add(1)
		return quota.CodexResult{AccountID: "fixture-codex"}, nil
	}})
	done := residentQuotaRefresh(ctx, root, quota.TriggerManual)
	until, stop := context.WithTimeout(ctx, residentQuotaWait)
	defer stop()
	if err := waitResidentQuotaFile(until, filepath.Join(state, "quota-query-codex.lock")); err != nil {
		t.Fatal(err)
	}
	select {
	case early := <-done:
		t.Fatalf("local write did not leave the original button awaiting admission: %+v", early)
	case <-time.After(75 * time.Millisecond):
	}
	if calls.Load() != 0 {
		t.Fatal("query jumped the writer lock")
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	result := waitResidentQuotaResult(t, done)
	assertResidentQuotaGate(t, result, "codex", "")
	if calls.Load() != 1 {
		t.Fatalf("original button ran %d probes", calls.Load())
	}
}

// residentQuotaProbes counts the queries of each client, also while they run.
type residentQuotaProbes struct {
	codex, claude atomic.Int32
	antigravity   residentAntigravityProbe
}

func newResidentQuotaProbes(t *testing.T) *residentQuotaProbes {
	return &residentQuotaProbes{antigravity: residentAntigravityProbe{&sync.Mutex{}, syntheticAntigravityCLIUsageProbe{newSyntheticAntigravityCLIProbe(t)}}}
}

func (p *residentQuotaProbes) service(home, state string) desktop.Service {
	return desktop.Service{
		Home: home, StateRoot: state,
		QuotaProbeCodex: func(context.Context, time.Time, time.Duration) (quota.CodexResult, error) {
			p.codex.Add(1)
			return quota.CodexResult{AccountID: "fixture-codex"}, nil
		},
		QuotaProbeClaudeProse: func(context.Context, time.Time, time.Duration) (quota.ClaudeProseResult, error) {
			p.claude.Add(1)
			return quota.ClaudeProseResult{}, nil
		},
		NewAntigravityProbe: func(string) (quota.AntigravityManualProbe, error) { return p.antigravity, nil },
	}
}

func (p *residentQuotaProbes) assert(t *testing.T, when string, queries int32, antigravity ...string) {
	t.Helper()
	if calls := p.antigravity.started(); p.codex.Load() != queries || p.claude.Load() != queries || !slices.Equal(calls, antigravity) {
		t.Fatalf("%s: %d Codex and %d Claude queries, Antigravity %v, want %d, %d, %v", when,
			p.codex.Load(), p.claude.Load(), calls, queries, queries, antigravity)
	}
}

func TestResidentQuotaLocalHoldersDoNotConsumeTheButton(t *testing.T) {
	for _, holder := range []string{"claude-file", "antigravity-sample", "statusline-control"} {
		t.Run(holder, func(t *testing.T) {
			home := t.TempDir()
			withTestHome(t, home)
			writeAntigravitySettings(t, home, "{}")
			writeClaudeSettings(t, home, "{}")
			state := filepath.Join(home, "state")
			root := openResidentQuotaTestRoot(t, state, quota.ClientCodex, quota.ClientClaude, quota.ClientAntigravity)
			ctx, cancel := context.WithTimeout(t.Context(), quota.RefreshTimeout)
			defer cancel()
			entered, resumed := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(resumed) })
			defer release()
			pause := sync.OnceFunc(func() {
				close(entered)
				select {
				case <-resumed:
				case <-time.After(residentQuotaHold):
				}
			})
			probes := newResidentQuotaProbes(t)
			service := probes.service(home, root.Root())
			setResidentQuotaService(t, service)
			var runHolder func() error
			switch holder {
			case "claude-file":
				if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"oauthAccount":{}}`), 0600); err != nil {
					t.Fatal(err)
				}
				var calls atomic.Int32
				quotaRefreshService = func(_, _ string) desktop.Service {
					if calls.Add(1) == 1 {
						pause()
					}
					return service
				}
				runHolder = func() error {
					_, _, err := collectDesktopQuotaRefresh(ctx, root, quota.TriggerLocalOnly)
					return err
				}
			case "antigravity-sample":
				at := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
				if _, err := root.Core().DB.ExecContext(ctx, `INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES('antigravity','fixture',?,?)`, at, at); err != nil {
					t.Fatal(err)
				}
				sampler := service
				sampler.Now = func() time.Time { pause(); return time.Now() }
				runHolder = func() error {
					_, err := sampler.SampleQuota(ctx, root.Core(), time.Second, quota.SampleStart, quota.ClientAntigravity, "fixture")
					return err
				}
			case "statusline-control":
				previous := saveQuotaStatusLineSettings
				t.Cleanup(func() { saveQuotaStatusLineSettings = previous })
				saveQuotaStatusLineSettings = func(ctx context.Context, core quota.SettingStore, settings quota.Settings) error {
					pause()
					return previous(ctx, core, settings)
				}
				runHolder = func() error {
					return run([]string{"--state-dir", state, "--format", "json", "desktop", "quota-statusline", "enable"}, bytes.NewReader(nil), &bytes.Buffer{})
				}
			}
			holderDone := make(chan error, 1)
			go func() { holderDone <- runHolder() }()
			select {
			case <-entered:
			case err := <-holderDone:
				t.Fatalf("holder settled before acquiring quota-refresh.lock: %v", err)
			case <-time.After(residentQuotaWait):
				t.Fatal("local holder did not reach its lock-held operation")
			}
			button := residentQuotaRefresh(ctx, root, quota.TriggerManual)
			until, stop := context.WithTimeout(ctx, residentQuotaWait)
			defer stop()
			if err := waitResidentQuotaFile(until, filepath.Join(state, "quota-query-antigravity.lock")); err != nil {
				t.Fatal(err)
			}
			select {
			case early := <-button:
				t.Fatalf("button settled before local holder released: %+v", early)
			case <-time.After(75 * time.Millisecond):
			}
			probes.assert(t, "while the local holder ran", 0)
			release()
			select {
			case err := <-holderDone:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(residentQuotaWait):
				t.Fatal("local holder did not settle after release")
			}
			result := waitResidentQuotaResult(t, button)
			for _, client := range []string{"codex", "claude", "antigravity"} {
				assertResidentQuotaGate(t, result, client, "")
			}
			probes.assert(t, "after the release", 1, "/quota", "/credits")
		})
	}
}

func TestResidentQuotaIndependentLocalOnlyUsesWriterLock(t *testing.T) {
	const peerState = "AGENTDECK_RESIDENT_LOCAL_QUOTA_PEER"
	if state := os.Getenv(peerState); state != "" {
		setResidentQuotaService(t, desktop.Service{})
		quotaRefreshService = func(root, _ string) desktop.Service {
			if root != "" {
				if err := os.WriteFile(filepath.Join(root, "fixture-local-held"), nil, 0600); err != nil {
					t.Error(err)
				}
				until, cancel := context.WithTimeout(t.Context(), residentQuotaHold)
				defer cancel()
				if err := waitResidentQuotaFile(until, filepath.Join(root, "fixture-local-release")); err != nil {
					t.Error(err)
				}
			}
			return desktop.Service{}
		}
		runJSON(t, "--state-dir", state, "--format", "json", "desktop", "quota-refresh", "--local-only")
		return
	}
	home := t.TempDir()
	withTestHome(t, home)
	writeAntigravitySettings(t, home, "{}")
	state := filepath.Join(home, "state")
	root := openResidentQuotaTestRoot(t, state, quota.ClientCodex, quota.ClientClaude, quota.ClientAntigravity)
	ctx, cancel := context.WithTimeout(t.Context(), quota.RefreshTimeout)
	defer cancel()
	peerCtx, stop := context.WithTimeout(ctx, residentQuotaPeer)
	defer stop()
	peer := exec.CommandContext(peerCtx, os.Args[0], "-test.run=^TestResidentQuotaIndependentLocalOnlyUsesWriterLock$", "-test.timeout=25s")
	peer.Env = append(os.Environ(), peerState+"="+state, "HOME="+home, "CFFIXED_USER_HOME="+home)
	if err := peer.Start(); err != nil {
		t.Fatal(err)
	}
	release := sync.OnceFunc(func() {
		if err := os.WriteFile(filepath.Join(state, "fixture-local-release"), nil, 0600); err != nil {
			t.Error(err)
		}
	})
	defer func() {
		release()
		if err := peer.Wait(); err != nil {
			t.Errorf("local quota peer: %v", err)
		}
	}()
	probes := newResidentQuotaProbes(t)
	setResidentQuotaService(t, probes.service(home, root.Root()))
	ready, stopReady := context.WithTimeout(ctx, residentQuotaWait)
	defer stopReady()
	if err := waitResidentQuotaFile(ready, filepath.Join(state, "fixture-local-held")); err != nil {
		t.Fatal(err)
	}
	done := residentQuotaRefresh(ctx, root, quota.TriggerManual)
	if err := waitResidentQuotaFile(ready, filepath.Join(state, "quota-query-antigravity.lock")); err != nil {
		t.Fatal(err)
	}
	select {
	case early := <-done:
		t.Fatalf("button did not wait for local-only peer: %+v", early)
	case <-time.After(75 * time.Millisecond):
	}
	probes.assert(t, "during the independent local-only refresh", 0)
	release()
	result := waitResidentQuotaResult(t, done)
	for _, client := range []string{"codex", "claude", "antigravity"} {
		assertResidentQuotaGate(t, result, client, "")
	}
	probes.assert(t, "after the release", 1, "/quota", "/credits")
}

func TestResidentQuotaSimultaneousButtonsQueryOnce(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	root := openResidentQuotaTestRoot(t, filepath.Join(home, "state"), quota.ClientCodex)
	ctx, cancel := context.WithTimeout(t.Context(), quota.RefreshTimeout)
	defer cancel()
	settled := make(chan struct{})
	finish := sync.OnceFunc(func() { close(settled) })
	defer finish()
	var calls atomic.Int32
	setResidentQuotaService(t, desktop.Service{QuotaProbeCodex: func(ctx context.Context, _ time.Time, _ time.Duration) (quota.CodexResult, error) {
		calls.Add(1)
		select {
		case <-settled:
			return quota.CodexResult{AccountID: "fixture-codex"}, nil
		case <-ctx.Done():
			return quota.CodexResult{}, ctx.Err()
		case <-time.After(residentQuotaHold):
			return quota.CodexResult{}, errors.New("blocked Codex fixture timed out")
		}
	}})
	const presses = 4
	results := make(chan residentQuotaResult, presses)
	start := make(chan struct{})
	for range presses {
		go func() {
			<-start
			value, _, err := collectDesktopQuotaRefresh(ctx, root, quota.TriggerManual)
			results <- residentQuotaResult{value, err}
		}()
	}
	close(start)
	for range presses - 1 {
		assertResidentQuotaGate(t, waitResidentQuotaResult(t, results), "codex", quota.RefreshQueryBusy)
	}
	finish()
	assertResidentQuotaGate(t, waitResidentQuotaResult(t, results), "codex", "")
	if calls.Load() != 1 {
		t.Fatalf("%d presses ran %d queries", presses, calls.Load())
	}
}

type residentAntigravityProbe struct {
	mu   *sync.Mutex
	next syntheticAntigravityCLIUsageProbe
}

func (p residentAntigravityProbe) started() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.next.calls)
}

func (p residentAntigravityProbe) Quota(ctx context.Context, at time.Time) (quota.AntigravityQuotaReading, quota.Reason) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.next.Quota(ctx, at)
}

func (p residentAntigravityProbe) Usage(ctx context.Context, at time.Time) (quota.AntigravityQuotaReading, quota.Reason) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.next.Usage(ctx, at)
}

func (p residentAntigravityProbe) Credits(ctx context.Context) quota.Reason {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.next.Credits(ctx)
}

func TestResidentQuotaOverlappingSourcesKeepTheirOwnRights(t *testing.T) {
	names := map[quota.Trigger]string{quota.TriggerBackground: "periodic", quota.TriggerLegacyManual: "legacy", quota.TriggerManual: "button"}
	periodic, legacy, button := quota.TriggerBackground, quota.TriggerLegacyManual, quota.TriggerManual
	for _, order := range [][]quota.Trigger{
		{periodic, legacy, button}, {periodic, button, legacy}, {legacy, periodic, button},
		{legacy, button, periodic}, {button, periodic, legacy}, {button, legacy, periodic},
	} {
		t.Run(names[order[0]]+"-"+names[order[1]]+"-"+names[order[2]], func(t *testing.T) {
			home := t.TempDir()
			withTestHome(t, home)
			writeAntigravitySettings(t, home, "{}")
			root := openResidentQuotaTestRoot(t, filepath.Join(home, "state"), quota.ClientClaude, quota.ClientAntigravity)
			ctx, cancel := context.WithTimeout(t.Context(), quota.RefreshTimeout)
			defer cancel()
			active, release := make(chan struct{}), make(chan struct{})
			finish := sync.OnceFunc(func() { close(release) })
			defer finish()
			var claudeCalls atomic.Int32
			agy := newSyntheticAntigravityCLIProbe(t)
			probe := residentAntigravityProbe{&sync.Mutex{}, syntheticAntigravityCLIUsageProbe{agy}}
			setResidentQuotaService(t, desktop.Service{
				QuotaProbeClaudeIdentity: func(context.Context, string) quota.IdentityObservation {
					return quota.IdentityObservation{Failure: quota.IdentityProbeFailed}
				},
				QuotaProbeClaudeProse: func(ctx context.Context, _ time.Time, _ time.Duration) (quota.ClaudeProseResult, error) {
					if claudeCalls.Add(1) == 1 {
						close(active)
						select {
						case <-release:
						case <-ctx.Done():
							return quota.ClaudeProseResult{}, ctx.Err()
						case <-time.After(residentQuotaHold):
							return quota.ClaudeProseResult{}, errors.New("blocked Claude fixture timed out")
						}
					}
					return quota.ClaudeProseResult{Windows: []quota.Observation{{WindowKey: "five_hour", UsedPercent: 42, ResetsAt: time.Now().Add(time.Hour)}}}, nil
				},
				NewAntigravityProbe: func(string) (quota.AntigravityManualProbe, error) { return probe, nil },
			})
			running := map[quota.Trigger]<-chan residentQuotaResult{order[0]: residentQuotaRefresh(ctx, root, order[0])}
			select {
			case <-active:
			case <-time.After(residentQuotaWait):
				t.Fatal("the first request did not query Claude")
			}
			for _, trigger := range order[1:] {
				running[trigger] = residentQuotaRefresh(ctx, root, trigger)
				time.Sleep(60 * time.Millisecond) // More than one check of the markers.
			}
			finish()
			results := map[quota.Trigger]desktopQuotaRefreshResult{}
			for trigger, done := range running {
				results[trigger] = waitResidentQuotaResult(t, done)
			}
			if claudeCalls.Load() != 1 {
				t.Fatalf("Claude was queried %d times", claudeCalls.Load())
			}
			for _, trigger := range order {
				want := quota.RefreshQueryBusy
				if trigger == order[0] {
					want = ""
				} else if trigger == periodic {
					want = quota.ReasonProbeDisabled
				}
				assertResidentQuotaGate(t, results[trigger], "claude", want)
			}
			// Only the button and the periodic check may query Antigravity,
			// each with its own command and each at most once.
			var wantButton []string
			if gate := results[button].GateReasons["antigravity"]; gate == nil {
				wantButton = []string{"/quota", "/credits"}
			} else if *gate != string(quota.RefreshQueryBusy) {
				t.Fatalf("button gate = %q", *gate)
			}
			gotButton := slices.DeleteFunc(slices.Clone(agy.calls), func(call string) bool { return call == "usage --json" })
			usage := len(agy.calls) - len(gotButton)
			if !slices.Equal(gotButton, wantButton) || usage > 1 || usage == 1 && results[periodic].GateReasons["antigravity"] != nil {
				t.Fatalf("Antigravity calls %v, button gate %v, periodic gate %v", agy.calls,
					results[button].GateReasons["antigravity"], results[periodic].GateReasons["antigravity"])
			}
			if order[0] == button && wantButton == nil || order[0] == periodic && usage != 1 {
				t.Fatalf("the first request lost its own Antigravity query: %v", agy.calls)
			}
		})
	}
}

func TestResidentQuotaBudgetFromTheAppBoundsOnlyTheRefresh(t *testing.T) {
	home := t.TempDir()
	withTestHome(t, home)
	state := filepath.Join(home, "state")
	seedQuotaState(t, state, func(settings *quota.Settings) {
		settings.ProbeEnabled = true
		settings.ProbeClients = []quota.Client{quota.ClientCodex}
	}, "codex")
	var calls atomic.Int32
	setResidentQuotaService(t, desktop.Service{QuotaProbeCodex: func(context.Context, time.Time, time.Duration) (quota.CodexResult, error) {
		calls.Add(1)
		return quota.CodexResult{AccountID: "fixture-codex"}, nil
	}})
	refresh := func(budget string) (int, string) {
		t.Helper()
		t.Setenv("AGENTDECK_QUOTA_BUDGET_MS", budget)
		var stdout, stderr bytes.Buffer
		exit := execute([]string{"--state-dir", state, "--format=json", "desktop", "quota-refresh", "--manual"}, bytes.NewReader(nil), &stdout, &stderr)
		return exit, stderr.String()
	}
	for _, budget := range []string{"soon", "0", "-1", "50001"} {
		if exit, output := refresh(budget); exit != 2 || !bytes.Contains([]byte(output), []byte("invalid_argument")) {
			t.Fatalf("budget %q: exit %d, %s", budget, exit, output)
		}
	}
	current := stateVersions(t, state)
	execState(t, state, "agentdeck.sqlite3", storetest.CoreSchema42)
	if older := stateVersions(t, state); older == current {
		t.Fatalf("the fixture is not older than %v", current)
	}
	if exit, output := refresh("1"); exit != 1 || !bytes.Contains([]byte(output), []byte("state_busy")) || calls.Load() != 0 {
		t.Fatalf("spent budget: exit %d, %d queries, %s", exit, calls.Load(), output)
	}
	if upgraded := stateVersions(t, state); upgraded != current {
		t.Fatalf("the spent budget cut the upgrade short: %v, want %v", upgraded, current)
	}
	if exit, output := refresh("50000"); exit != 0 || calls.Load() != 1 {
		t.Fatalf("full budget: exit %d, %d queries, %s", exit, calls.Load(), output)
	}
}
