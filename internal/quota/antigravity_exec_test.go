package quota

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func syntheticAntigravityExecutable(t *testing.T, dir, script string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "agy")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAntigravityTrustedExecutableExistence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	assert := func(want string, wantErr error) {
		t.Helper()
		got, err := FindAntigravityExecutable(home)
		if got != want || !errors.Is(err, wantErr) {
			t.Fatalf("discovery = %q, %v, want %q, %v", got, err, want, wantErr)
		}
	}
	assert("", exec.ErrNotFound)
	const marker = "printf invoked > \"$HOME/invocation\""
	fallback := syntheticAntigravityExecutable(t, filepath.Join(home, ".local", "bin"), marker)
	fallback, _ = filepath.EvalSymlinks(fallback)
	assert(fallback, nil)
	path := syntheticAntigravityExecutable(t, bin, marker)
	physical, _ := filepath.EvalSymlinks(path)
	assert(physical, nil)
	if err := os.Chmod(path, 0777); err != nil {
		t.Fatal(err)
	}
	assert("", errAntigravityExecutable)
	withRelative := filepath.Base(bin)
	t.Chdir(filepath.Dir(bin))
	t.Setenv("PATH", withRelative)
	assert("", exec.ErrDot)
	for _, forbidden := range []string{"Antigravity.app/Contents/MacOS", ".t3/userdata/providers/antigravity/fixture/antigravity-acp"} {
		t.Run(forbidden, func(t *testing.T) {
			inside := filepath.Join(home, forbidden)
			excluded := syntheticAntigravityExecutable(t, inside, marker)
			alias := filepath.Join(t.TempDir(), "bin")
			if err := os.Mkdir(alias, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(excluded, filepath.Join(alias, "agy")); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", alias)
			assert("", errAntigravityExecutable)
		})
	}
	if _, err := os.Stat(filepath.Join(home, "invocation")); !os.IsNotExist(err) {
		t.Fatalf("diagnostic lookup spawned the fixture: %v", err)
	}
}

func TestAntigravityTrustedFallbackRejectsMissingOwnerExecutePermission(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may execute a file with any execute bit set")
	}
	home := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	leaf := syntheticAntigravityExecutable(t, filepath.Join(home, ".local", "bin"), "exit 9")
	want, err := filepath.EvalSymlinks(leaf)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := FindAntigravityExecutable(home); err != nil || got != want {
		t.Fatalf("executable fallback = %q, %v, want %q", got, err, want)
	}
	if err := os.Chmod(leaf, 0601); err != nil {
		t.Fatal(err)
	}
	if got, err := FindAntigravityExecutable(home); got != "" || !errors.Is(err, errAntigravityExecutable) {
		t.Fatalf("fallback restricted to other users = %q, %v", got, err)
	}
}

func TestAntigravityTrustedFallbackTraversesSymlinksBeforeDotDot(t *testing.T) {
	tmp := t.TempDir()
	target := filepath.Join(tmp, "physical", "child")
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(tmp, "alias")); err != nil {
		t.Fatal(err)
	}
	want := syntheticAntigravityExecutable(t, filepath.Join(tmp, "physical", ".local", "bin"), "exit 9")
	want, _ = filepath.EvalSymlinks(want)
	_ = syntheticAntigravityExecutable(t, filepath.Join(tmp, ".local", "bin"), "exit 8")
	t.Setenv("PATH", t.TempDir())
	got, err := FindAntigravityExecutable(tmp + "/alias/..")
	if err != nil || got != want {
		t.Fatalf("lookup = %q, %v, want %q", got, err, want)
	}
}

func syntheticAntigravityShapes() antigravityShapes {
	return antigravityShapes{
		id:    "synthetic-legacy/v1",
		quota: syntheticAntigravityQuotaDecoder("agentdeck.synthetic.antigravity.quota/v1"),
		credits: func(raw []byte) bool {
			var fixture struct {
				Schema     string `json:"fixture_schema"`
				Applicable bool   `json:"applicable"`
			}
			_, err := orderedAntigravityObject(raw)
			return err == nil && json.Unmarshal(raw, &fixture) == nil &&
				fixture.Schema == "agentdeck.synthetic.antigravity.credits/v1" && fixture.Applicable
		},
	}
}

func syntheticAntigravityQuotaDecoder(schema string) antigravityQuotaDecoder {
	return func(raw []byte, at time.Time) (AntigravityQuotaReading, bool) {
		var fixture struct {
			Schema     string `json:"fixture_schema"`
			Plan       string `json:"plan_tier"`
			Applicable *bool  `json:"credits_applicable"`
		}
		if json.Unmarshal(raw, &fixture) != nil || fixture.Schema != schema {
			return AntigravityQuotaReading{}, false
		}
		frame, err := parseAntigravityStatusLineV1(raw, at)
		return AntigravityQuotaReading{Windows: frame.windows, Email: frame.email, PlanTier: fixture.Plan, CreditsApplicable: fixture.Applicable}, err == nil
	}
}

func copySyntheticAntigravitySamples(t *testing.T, home string) {
	t.Helper()
	for _, name := range []string{"quota", "credits"} {
		data, err := os.ReadFile(filepath.Join("testdata", "antigravity", "manual-"+name+"-synthetic-v1.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, name+".json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAntigravityExecutorUsesVersionedShapesAndSanitizedProcess(t *testing.T) {
	home, bin, tmp := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+":"+t.TempDir())
	t.Setenv("TMPDIR", tmp)
	t.Setenv("LANG", "en_US.UTF-8")
	t.Setenv("LC_CTYPE", "/fixture/deny")
	for _, name := range []string{"AGY_ACCOUNT", "ANTIGRAVITY_TEST", "GEMINI_HOME", "GOOGLE_APPLICATION_CREDENTIALS", "HTTPS_PROXY", "DYLD_INSERT_LIBRARIES"} {
		t.Setenv(name, "faux-private-routing-override")
	}
	copySyntheticAntigravitySamples(t, home)
	syntheticAntigravityExecutable(t, bin, `
if IFS= read -r input; then exit 99; fi
printf '%s\n' "$@" >> "$HOME/fixture-argv"
/usr/bin/env > "$HOME/fixture-env"
case "$2" in
  /quota) /bin/cat "$HOME/quota.json" ;;
  /credits) /bin/cat "$HOME/credits.json" ;;
  *) exit 98 ;;
esac`)
	executor, err := newAntigravityExecutor(home)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	when := time.Now().UTC()
	if _, reason := executor.Quota(ctx, when); reason != ReasonProbeFailed || executor.Credits(ctx) != ReasonProbeFailed {
		t.Fatalf("unregistered response shape did not gate command start: %s", reason)
	}
	executor.capability = antigravityLegacyQuota
	executor.shapes = syntheticAntigravityShapes()
	quota, reason := executor.Quota(ctx, when)
	if reason != "" || len(quota.Windows) != 4 || quota.CreditsApplicable == nil || !*quota.CreditsApplicable || executor.Credits(ctx) != "" {
		t.Fatalf("synthetic version rejected: %s", reason)
	}
	argv, err := os.ReadFile(filepath.Join(home, "fixture-argv"))
	if err != nil {
		t.Fatal(err)
	}
	want := "-p\n/quota\n--output-format\njson\n-p\n/credits\n--output-format\njson\n"
	if string(argv) != want {
		t.Fatalf("argv = %q", argv)
	}
	if len(executor.env) != 4 || !slices.Contains(executor.env, "LANG=en_US.UTF-8") ||
		!slices.ContainsFunc(executor.env, func(value string) bool { return strings.HasPrefix(value, "TMPDIR=") }) {
		t.Fatalf("constructed env = %v", executor.env)
	}
	observed, err := os.ReadFile(filepath.Join(home, "fixture-env"))
	if err != nil {
		t.Fatal(err)
	}
	env := bufio.NewScanner(bytes.NewReader(observed))
	for env.Scan() {
		name, _, _ := strings.Cut(env.Text(), "=")
		// The fixture's /bin/sh may add PWD, SHLVL, and _ itself.
		if !slices.Contains([]string{"HOME", "PATH", "TMPDIR", "LANG", "PWD", "SHLVL", "_"}, name) {
			t.Fatalf("unexpected env name %s", name)
		}
	}
}

func TestAntigravityExecutorAuthPromptAndDeadlineReapProcessGroup(t *testing.T) {
	for _, row := range []struct {
		name, prompt string
		want         Reason
	}{
		{"stdout", `printf 'Authentication re'; /bin/sleep 0.05; printf 'quired.'`, ReasonSignedOut},
		{"stderr", `printf 'Authentication re' >&2; /bin/sleep 0.05; printf 'quired.' >&2`, ReasonSignedOut},
		{"timeout", "", ReasonProbeFailed},
	} {
		t.Run(row.name, func(t *testing.T) {
			home, bin := t.TempDir(), t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("PATH", bin)
			syntheticAntigravityExecutable(t, bin, `/bin/sleep 30 &
printf '%s\n' "$!" > "$HOME/fixture-child"
`+row.prompt+"\nwait")
			executor, err := newAntigravityExecutor(home)
			if err != nil {
				t.Fatal(err)
			}
			executor.capability = antigravityUsage
			executor.shapes = syntheticAntigravityUsageShapes()
			witness := filepath.Join(home, "fixture-child")
			var reason Reason
			if row.name == "timeout" {
				reason = runAntigravityDeadlineAfterChildReady(t, executor, witness)
			} else {
				const limit = 4 * time.Second
				ctx, cancel := context.WithTimeout(t.Context(), limit)
				defer cancel()
				start := time.Now()
				_, reason = executor.Quota(ctx, start)
				if time.Since(start) >= limit+time.Second {
					t.Fatalf("process = %s after %v", reason, time.Since(start))
				}
			}
			if reason != row.want {
				t.Fatalf("process = %s, want %s", reason, row.want)
			}
			raw, err := os.ReadFile(witness)
			pid, parseErr := strconv.Atoi(strings.TrimSpace(string(raw)))
			if err != nil || parseErr != nil || pid <= 0 {
				t.Fatalf("synthetic child witness unavailable: %v %v", err, parseErr)
			}
			if !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
				// A killed orphan may remain as a zombie until its reaper runs.
				state, err := exec.Command("/bin/ps", "-p", strconv.Itoa(pid), "-o", "stat=").Output()
				if err == nil && !strings.HasPrefix(strings.TrimSpace(string(state)), "Z") {
					_ = syscall.Kill(pid, syscall.SIGKILL)
					t.Fatal("synthetic descendant remained live after quota returned")
				}
			}
		})
	}
}

func runAntigravityDeadlineAfterChildReady(t *testing.T, executor *antigravityExecutor, witness string) Reason {
	t.Helper()
	const startupLimit = 8 * time.Second
	const reapGrace = time.Second
	overall, stopOverall := context.WithTimeout(t.Context(), startupLimit+time.Second+reapGrace)
	defer stopOverall()
	startup, stopStartup := context.WithTimeout(overall, startupLimit)
	defer stopStartup()
	probe, cancelProbe := context.WithCancelCause(overall)
	type result struct {
		reason Reason
		at     time.Time
	}
	done := make(chan result, 1)
	go func() {
		defer close(done)
		_, reason := executor.Quota(probe, time.Now())
		done <- result{reason, time.Now()}
	}()
	defer func() {
		cancelProbe(context.Canceled)
		select {
		case <-done:
		case <-time.After(reapGrace):
			t.Error("synthetic quota probe remained active during cleanup")
		}
	}()

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		raw, err := os.ReadFile(witness)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("read synthetic child witness: %v", err)
		}
		if line, complete := bytes.CutSuffix(raw, []byte("\n")); complete {
			pid, err := strconv.Atoi(string(line))
			if err != nil || pid <= 0 {
				t.Fatalf("invalid synthetic child PID: %q", line)
			}
			status, err := exec.CommandContext(startup, "/bin/ps", "-p", strconv.Itoa(pid), "-o", "stat=").Output()
			state := strings.TrimSpace(string(status))
			if err != nil || state == "" || strings.HasPrefix(state, "Z") {
				t.Fatalf("synthetic child was not live at readiness: state=%q, err=%v", state, err)
			}
			break
		}
		select {
		case <-startup.Done():
			t.Fatalf("waiting for complete synthetic child witness: %v", startup.Err())
		case out := <-done:
			t.Fatalf("process returned before the synthetic child was ready: %s", out.reason)
		case <-ticker.C:
		}
	}

	// Start the one-second deadline with a live descendant. Forward its
	// expiration to the probe that is already running.
	deadline, stopDeadline := context.WithTimeout(overall, time.Second)
	defer stopDeadline()
	forward := context.AfterFunc(deadline, func() { cancelProbe(deadline.Err()) })
	defer forward()
	cutoff, _ := deadline.Deadline()
	returnBy := cutoff.Add(reapGrace)
	timer := time.NewTimer(time.Until(returnBy))
	defer timer.Stop()
	var out result
	select {
	case out = <-done:
	case <-timer.C:
		// Both can be ready if the test goroutine was delayed.
		select {
		case out = <-done:
		default:
			t.Fatal("process did not return within one second after the deadline")
			return ""
		}
	}
	if context.Cause(probe) != context.DeadlineExceeded || out.at.Before(cutoff) || !out.at.Before(returnBy) {
		t.Fatalf("process returned %s relative to the deadline with cause %v", out.at.Sub(cutoff), context.Cause(probe))
	}
	return out.reason
}

func TestAntigravityOutputBoundsBothStreamsAndDetectsEveryPromptSplit(t *testing.T) {
	for split := range len(antigravityAuthPrompt) {
		canceled := false
		w := antigravityOutput{cancel: func() { canceled = true }}
		_, _ = w.Write([]byte("prefix " + antigravityAuthPrompt[:split]))
		_, _ = w.Write([]byte(antigravityAuthPrompt[split:] + " suffix"))
		if !canceled || !w.auth {
			t.Fatalf("prompt split at %d escaped cancellation", split)
		}
	}
	for _, capture := range []bool{true, false} {
		canceled := false
		w := antigravityOutput{capture: capture, cancel: func() { canceled = true }}
		_, _ = w.Write(make([]byte, antigravityOutputLimit+1))
		if !canceled || !w.overflow || w.size != antigravityOutputLimit || w.data.Len() > antigravityOutputLimit ||
			!capture && w.data.Len() != 0 {
			t.Fatalf("stream capture=%t escaped output cap", capture)
		}
	}
}

// The 1.5.26 fixture keeps the field names and value types of a real
// `agy usage --json` response; every value is synthetic.
func TestDecodeAntigravityUsageJSONAdmitsByStructure(t *testing.T) {
	data, err := os.ReadFile("testdata/antigravity/usage-1.5.26.json")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 8, 5, 54, 50, 0, time.UTC)
	reading, ok := decodeAntigravityUsageJSON(data, at)
	if !ok || len(reading.Windows) != 4 || reading.Email != "" || reading.PlanTier != "" || reading.CreditsApplicable != nil {
		t.Fatalf("reading = %+v, ok=%v", reading, ok)
	}
	statusLine, err := os.ReadFile("testdata/antigravity/statusline-1.5.26.json")
	if err != nil {
		t.Fatal(err)
	}
	frame, err := parseAntigravityStatusLineV1(statusLine, at)
	if err != nil {
		t.Fatal(err)
	}
	passive := map[string]Observation{}
	for _, w := range frame.windows {
		passive[w.WindowKey] = w
	}
	for i, want := range []struct {
		label   string
		minutes int
		used    float64
		reset   time.Time
	}{
		// Ordered by bucket name, as the status line lists them.
		{"Claude and GPT", 300, 0, time.Time{}},
		{"Claude and GPT", 10080, 0, time.Time{}},
		{"Gemini", 300, 0, time.Date(2026, 12, 8, 10, 54, 49, 0, time.UTC)},
		{"Gemini", 10080, 25, time.Date(2026, 12, 13, 4, 22, 30, 0, time.UTC)},
	} {
		w := reading.Windows[i]
		if w.Label != want.label || w.WindowMinutes != want.minutes || w.UsedPercent != want.used || !w.UsedPercentKnown ||
			!w.ResetsAt.Equal(want.reset) || w.VendorOrder != i || w.Source != SourceAntigravityQuota || w.ObservedAt != at {
			t.Fatalf("window %d = %+v", i, w)
		}
		if same, ok := passive[w.WindowKey]; !ok || same.Label != w.Label || same.WindowMinutes != w.WindowMinutes || same.VendorOrder != w.VendorOrder {
			t.Fatalf("window %d does not share its key with the status line: %+v", i, w)
		}
	}
	edit := func(old, new string) []byte {
		if !strings.Contains(string(data), old) {
			t.Fatalf("fixture lacks %q", old)
		}
		return []byte(strings.Replace(string(data), old, new, 1))
	}
	for name, raw := range map[string][]byte{
		"failed status":               edit(`"status": "SUCCESS"`, `"status": "ERROR"`),
		"a turn was started":          edit(`"num_turns": 0`, `"num_turns": 1`),
		"turn count missing":          edit(`"num_turns": 0,`, ``),
		"another command":             edit(`"name": "usage"`, `"name": "quota"`),
		"no groups":                   edit(`"groups": [`, `"other": [`),
		"bucket without id":           edit(`"id": "gemini-5h", `, ``),
		"duplicate bucket":            edit(`"id": "gemini-5h"`, `"id": "gemini-weekly"`),
		"fraction missing":            edit(`"window": "5h", "remaining_fraction": 1, "reset_time": "2026-12-08T10:54:49Z"`, `"window": "5h"`),
		"fraction above one":          edit(`"remaining_fraction": 0.75`, `"remaining_fraction": 1.5`),
		"fraction as text":            edit(`"remaining_fraction": 0.75`, `"remaining_fraction": "0.75"`),
		"duplicate key":               edit(`"status": "SUCCESS",`, `"status": "SUCCESS", "status": "SUCCESS",`),
		"turn count shadowed by case": edit(`"num_turns": 0,`, `"num_turns": 7, "Num_Turns": 0,`),
		"status shadowed by case":     edit(`"status": "SUCCESS",`, `"status": "ERROR", "STATUS": "SUCCESS",`),
		"bucket id shadowed by case":  edit(`"id": "gemini-5h", `, `"id": "gemini-weekly", "ID": "gemini-5h", `),
		"status shadowed by a fold":   edit(`"status": "SUCCESS",`, `"status": "ERROR", "ſtatus": "SUCCESS",`),
		"turn count shadowed by fold": edit(`"num_turns": 0,`, `"num_turns": 7, "num_turnſ": 0,`),
		"not an object":               []byte(`[]`),
		"empty":                       nil,
	} {
		if reading, ok := decodeAntigravityUsageJSON(raw, at); ok || len(reading.Windows) != 0 {
			t.Errorf("%s admitted: %+v", name, reading)
		}
	}
	// An unknown bucket is kept under the generic name instead of refusing the reading.
	reading, ok = decodeAntigravityUsageJSON(edit(`"id": "gemini-5h"`, `"id": "new-pool-5h"`), at)
	if !ok || len(reading.Windows) != 4 || reading.Windows[3].Label != "Quota window" || reading.Windows[3].WindowMinutes != 0 {
		t.Fatalf("unknown bucket: %+v, ok=%v", reading.Windows, ok)
	}
}

func TestShippedAntigravityRegistryNeedsNoPerVersionEntry(t *testing.T) {
	r := registeredAntigravityProfiles
	for raw, want := range map[string]string{
		"1.5.22\n": "1.5.22", "1.5.26\n": "1.5.26", "1.5.26": "1.5.26", "2.0.0\n": "2.0.0", "10.20.30\n": "10.20.30",
	} {
		version, capability := r.parseVersion([]byte(raw))
		if version != want || capability != antigravityUsage || r.shapesFor(version).usage == nil || r.shapesFor(version).quota != nil {
			t.Errorf("%q: version=%q capability=%s", raw, version, capability)
		}
	}
	// An agy without the usage subcommand would read `usage` as a prompt.
	for _, raw := range []string{"1.5.21\n", "1.4.0\n", "0.9.9\n"} {
		version, capability := r.parseVersion([]byte(raw))
		if capability != antigravityUnsupported || r.shapesFor(version).usage != nil {
			t.Errorf("%q: version=%q capability=%s admitted", raw, version, capability)
		}
	}
	for _, raw := range []string{"", "\n", "1.5\n", "1.5.26.1\n", "v1.5.26\n", "agy 1.5.26\n", "1.5.26\n\n", " 1.5.26\n", "1.05.26\n", "1.5.26-beta\n", "1.5.26\r\n"} {
		if version, capability := r.parseVersion([]byte(raw)); version != "" || capability != antigravityUnknown {
			t.Errorf("%q parsed as %q (%s)", raw, version, capability)
		}
	}
	if !r.permitsDiscovery(TriggerBackground) || !r.permitsDiscovery(TriggerManual) {
		t.Fatal("the shipped registry does not permit discovery")
	}
	if (antigravityProfileRegistry{}).permitsDiscovery(TriggerManual) || r.digest() == (antigravityProfileRegistry{versions: r.versions}).digest() {
		t.Fatal("an empty registry permits discovery, or the digest ignores the usage decoder")
	}
}
