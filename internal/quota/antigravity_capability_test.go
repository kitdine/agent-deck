package quota

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"golang.org/x/sys/unix"
)

func syntheticAntigravityUsageShapes() antigravityShapes {
	return antigravityShapes{
		id:      "synthetic-usage/v1",
		usage:   syntheticAntigravityQuotaDecoder("agentdeck.synthetic.antigravity.usage/v1"),
		credits: syntheticAntigravityShapes().credits,
	}
}

func syntheticAntigravityProfiles() antigravityProfileRegistry {
	return antigravityProfileRegistry{
		versions: []antigravityVersionFormat{{
			id: "synthetic-version/v1",
			parse: func(raw []byte) (string, bool) {
				return strings.CutPrefix(strings.TrimSpace(string(raw)), "agentdeck-fixture-agy ")
			},
		}},
		shapes: map[string]antigravityShapes{
			"1.5.21": syntheticAntigravityShapes(),
			"1.5.22": syntheticAntigravityUsageShapes(),
		},
	}
}

const syntheticAntigravityCommand = `
printf '%s\n' "$*" >> "$HOME/fixture-calls"
case "$*" in
  --version) /bin/cat "$HOME/version.txt" ;;
  'usage --json')
    if [ -f "$HOME/usage-exit" ]; then exit 1; fi
    /bin/cat "$HOME/usage.json"
    ;;
  '-p /quota --output-format json') /bin/cat "$HOME/quota.json" ;;
  '-p /credits --output-format json') /bin/cat "$HOME/credits.json" ;;
  *) exit 98 ;;
esac`

type antigravityCommandFixture struct {
	t         *testing.T
	root      *RefreshCore
	lock      *store.Lock
	scheduler Scheduler
	now       *time.Time
	home, bin string
	profiles  antigravityProfileRegistry
}

func newAntigravityCommandFixture(t *testing.T) *antigravityCommandFixture {
	t.Helper()
	root, lock, scheduler, _, now := antigravityManualFixture(t)
	f := &antigravityCommandFixture{
		t: t, root: root, lock: lock, scheduler: scheduler, now: now,
		home: scheduler.AntigravityHome, bin: os.Getenv("PATH"), profiles: syntheticAntigravityProfiles(),
	}
	f.scheduler.NewAntigravityProbe = nil
	f.scheduler.antigravityProfiles = &f.profiles
	f.scheduler.MaxBackoff = time.Hour
	copySyntheticAntigravitySamples(t, f.home)
	f.copy("usage-synthetic-v1.json", "usage.json")
	f.copy("version-synthetic-v1.txt", "version.txt")
	syntheticAntigravityExecutable(t, f.bin, syntheticAntigravityCommand)
	return f
}

func (f *antigravityCommandFixture) copy(fixture, name string) {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "antigravity", fixture))
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(name, string(data))
}

func (f *antigravityCommandFixture) write(name, value string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.home, name), []byte(value), 0600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *antigravityCommandFixture) cycle(trigger Trigger, want Reason, calls ...string) {
	f.t.Helper()
	path := filepath.Join(f.home, "fixture-calls")
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	reason, _ := runAntigravityCycle(f.t, f.root, f.lock, f.scheduler, trigger)
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	var got []string
	if len(raw) != 0 {
		got = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	}
	if reason != want || !slices.Equal(got, calls) {
		// Keep the exact comparison above, but do not echo arbitrary
		// arguments from a malformed invocation to hosted logs.
		for i, call := range got {
			switch call {
			case "--version", "usage --json", "-p /quota --output-format json", "-p /credits --output-format json":
			default:
				got[i] = "unexpected-command"
			}
		}
		f.t.Fatalf("trigger %d = %q with %v, want %q with %v", trigger, reason, got, want, calls)
	}
}

func (f *antigravityCommandFixture) capability() antigravityCapabilityRecord {
	f.t.Helper()
	return readAntigravityCapability(int(f.root.dir.Fd()))
}

func TestAntigravityCapabilityLegacyOnlyColdDiscoveryAndExecutableReplacement(t *testing.T) {
	f := newAntigravityCommandFixture(t)
	delete(f.profiles.shapes, "1.5.22")
	f.write("version.txt", "agentdeck-fixture-agy 1.5.21\n")
	f.cycle(TriggerLocalOnly, "")
	f.cycle(TriggerLegacyManual, "")
	f.cycle(TriggerBackground, "")
	f.cycle(TriggerManual, "", "--version", "-p /quota --output-format json", "-p /credits --output-format json")
	first := f.capability()
	if first.Capability != antigravityLegacyQuota || first.Version != "1.5.21" {
		t.Fatalf("legacy capability = %+v", first)
	}
	f.cycle(TriggerManual, "", "-p /quota --output-format json", "-p /credits --output-format json")

	replacement := syntheticAntigravityExecutable(t, t.TempDir(), syntheticAntigravityCommand)
	if err := os.Rename(replacement, filepath.Join(f.bin, "agy")); err != nil {
		t.Fatal(err)
	}
	f.copy("version-synthetic-v1.txt", "version.txt")
	f.cycle(TriggerManual, ReasonProbeFailed, "--version")
	second := f.capability()
	if second.Capability != antigravityUsage || second.Version != "1.5.22" || first.Executable.Inode == second.Executable.Inode {
		t.Fatalf("replacement capability = %+v", second)
	}
	f.cycle(TriggerManual, ReasonProbeFailed)
}

func TestAntigravityCapabilityUnknownExpiresAndUnsupportedPersists(t *testing.T) {
	f := newAntigravityCommandFixture(t)
	f.write("version.txt", "unregistered raw version response")
	f.cycle(TriggerManual, ReasonProbeFailed, "--version")
	unknown := f.capability()
	if unknown.Capability != antigravityUnknown || unknown.Version != "" || !unknown.FailureAt.Equal(*f.now) ||
		!unknown.BackoffUntil.Equal(f.now.Add(f.scheduler.Interval)) {
		t.Fatalf("unknown version state = %+v", unknown)
	}
	*f.now = unknown.BackoffUntil.Add(-time.Nanosecond)
	f.cycle(TriggerManual, ReasonProbeFailed)
	*f.now = unknown.BackoffUntil
	f.cycle(TriggerManual, ReasonProbeFailed, "--version")
	second := f.capability()
	if second.Capability != antigravityUnknown || !second.BackoffUntil.Equal(f.now.Add(2*f.scheduler.Interval)) {
		t.Fatalf("second unknown version state = %+v", second)
	}

	*f.now = second.BackoffUntil
	f.write("version.txt", "agentdeck-fixture-agy 1.5.20\n")
	f.cycle(TriggerManual, ReasonProbeFailed, "--version")
	unsupported := f.capability()
	if unsupported.Capability != antigravityUnsupported || unsupported.Version != "1.5.20" || !unsupported.BackoffUntil.IsZero() {
		t.Fatalf("confirmed unsupported state = %+v", unsupported)
	}
	*f.now = f.now.Add(24 * time.Hour)
	f.cycle(TriggerManual, ReasonProbeFailed)
	f.profiles.shapes["1.5.20"] = syntheticAntigravityShapes()
	f.cycle(TriggerManual, "", "--version", "-p /quota --output-format json", "-p /credits --output-format json")
	if f.capability().ShapesDigest == unsupported.ShapesDigest {
		t.Fatal("changing the registered profile set did not invalidate the cache")
	}
}

func TestAntigravityCapabilityRejectsUnsafeOrUnwritableCache(t *testing.T) {
	f := newAntigravityCommandFixture(t)
	success := []string{"--version", "usage --json", "-p /credits --output-format json"}
	f.cycle(TriggerManual, "", success...)
	path := filepath.Join(f.root.Root(), antigravityCapabilityName)
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("capability cache mode = %v, %v", info, err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	f.cycle(TriggerManual, "", success...)
	if err := os.WriteFile(path, []byte(`{"record_version":1,"capability":"usage"}`), 0600); err != nil {
		t.Fatal(err)
	}
	f.cycle(TriggerManual, "", success...)

	target := filepath.Join(f.home, "capability-target")
	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	f.cycle(TriggerManual, "", success...)
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("capability replacement followed a link: %v, %v", info, err)
	}
	if err := os.Link(path, filepath.Join(f.home, "capability-hardlink")); err != nil {
		t.Fatal(err)
	}
	f.cycle(TriggerManual, "", success...)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	f.cycle(TriggerManual, "", success...)
	f.cycle(TriggerManual, "", success...)
}

func TestAntigravityCapabilityRechecksExecutableBeforeQuotaStart(t *testing.T) {
	f := newAntigravityCommandFixture(t)
	ctx := refreshContext(t)
	cycle, err := f.root.store.BeginRefreshCycle(ctx, f.lock, *f.now)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := newAntigravityExecutor(f.home)
	if err != nil {
		t.Fatal(err)
	}
	probe.cache = antigravityCapabilityCache{root: f.root.Root(), cycle: cycle}
	probe.resolveCapability(ctx, f.scheduler, f.profiles)
	if f.capability().Capability != antigravityUsage {
		t.Fatal("usage capability was not discovered")
	}
	if err := os.Chmod(filepath.Join(f.bin, "agy"), 0500); err != nil {
		t.Fatal(err)
	}
	if _, reason := probe.Quota(ctx, *f.now); reason != ReasonProbeFailed {
		t.Fatalf("changed executable started quota: %s", reason)
	}
	raw, err := os.ReadFile(filepath.Join(f.home, "fixture-calls"))
	if err != nil || string(raw) != "--version\n" {
		t.Fatalf("changed executable calls = %q, %v", raw, err)
	}
	if _, err := os.Lstat(filepath.Join(f.root.Root(), antigravityCapabilityName)); !os.IsNotExist(err) {
		t.Fatalf("changed executable left cached capability: %v", err)
	}
}

// The shipped registry, driven end to end by a fixture executable that answers
// like agy 1.5.26: the version is read once, then the usage response is
// admitted by its structure and its windows are stored.
func TestShippedAntigravityRegistryStoresAUsageReadingEndToEnd(t *testing.T) {
	f := newAntigravityCommandFixture(t)
	f.profiles = registeredAntigravityProfiles
	f.write("version.txt", "1.5.26\n")
	f.copy("usage-1.5.26.json", "usage.json")
	f.cycle(TriggerManual, "", "--version", "usage --json")
	if got := f.capability(); got.Capability != antigravityUsage || got.Version != "1.5.26" {
		t.Fatalf("capability = %+v", got)
	}
	rows, err := f.root.core.DB.QueryContext(t.Context(),
		`SELECT label, window_minutes, used_percent FROM quota_windows_v2 WHERE client='antigravity' ORDER BY vendor_order`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var label string
		var minutes int
		var used float64
		if err := rows.Scan(&label, &minutes, &used); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%s/%d/%g", label, minutes, used))
	}
	want := []string{"Claude and GPT/300/0", "Claude and GPT/10080/0", "Gemini/300/0", "Gemini/10080/25"}
	if !slices.Equal(got, want) {
		t.Fatalf("stored windows = %v, want %v", got, want)
	}
	// The version is cached: the next read runs only the usage command.
	f.cycle(TriggerManual, "", "usage --json")
	// A response of another structure is refused, and an older agy is never asked.
	f.write("usage.json", `{"status":"SUCCESS","num_turns":1,"command":{"name":"usage","data":{"groups":[]}}}`)
	f.cycle(TriggerManual, ReasonParseFailed, "usage --json")

	old := newAntigravityCommandFixture(t)
	old.profiles = registeredAntigravityProfiles
	old.write("version.txt", "1.5.21\n")
	old.cycle(TriggerManual, ReasonProbeFailed, "--version")
	old.cycle(TriggerManual, ReasonProbeFailed)
}

// agy reports a lapsed sign-in on a usage read. The usage response names no
// account, so the next manual read that returns windows is what ends the
// signed-out state. A planned read does not query a signed-out client.
func TestShippedAntigravityRegistryRecoversFromSignedOutOnAManualRead(t *testing.T) {
	windows := func(f *antigravityCommandFixture) (count, confirmed int) {
		t.Helper()
		if err := f.root.core.DB.QueryRowContext(t.Context(),
			`SELECT count(*), COALESCE(sum(account_evidence),0) FROM quota_windows_v2 WHERE client='antigravity'`).Scan(&count, &confirmed); err != nil {
			t.Fatal(err)
		}
		return count, confirmed
	}
	for _, prior := range []bool{false, true} {
		f := newAntigravityCommandFixture(t)
		f.profiles = registeredAntigravityProfiles
		f.write("version.txt", "1.5.26\n")
		f.copy("usage-1.5.26.json", "usage.json")
		calls := []string{"--version", "usage --json"}
		if prior {
			f.cycle(TriggerManual, "", calls...)
			calls = calls[1:]
		}
		// Each read happens later than the one before, as it does outside a test.
		later := func() { *f.now = f.now.Add(time.Minute) }
		later()
		f.write("usage.json", "Authentication required.\n")
		f.cycle(TriggerManual, ReasonSignedOut, calls...)
		if count, _ := windows(f); count != 0 {
			t.Fatalf("prior=%v: %d windows kept after sign-out", prior, count)
		}
		later()
		f.cycle(TriggerManual, ReasonSignedOut, "usage --json")
		f.copy("usage-1.5.26.json", "usage.json")
		later()
		f.cycle(TriggerBackground, ReasonSignedOut)
		later()
		f.cycle(TriggerManual, "", "usage --json")
		if count, confirmed := windows(f); count != 4 || confirmed != 0 {
			t.Fatalf("prior=%v: %d windows, %d confirmed after signing in again", prior, count, confirmed)
		}
		var signedOut int
		if err := f.root.core.DB.QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM quota_identities WHERE client='antigravity' AND success_state='signed_out')
			+ (SELECT count(*) FROM quota_envelopes_v2 WHERE client='antigravity' AND (failure='signed_out' OR invalidated_reason<>''))`).Scan(&signedOut); err != nil || signedOut != 0 {
			t.Fatalf("prior=%v: signed-out state left behind: %d, %v", prior, signedOut, err)
		}
		later()
		f.cycle(TriggerManual, "", "usage --json")
	}
}

// A usage response names no account. Windows read while a status-line frame's
// account is still the current one keep that account, so attribution does not
// vanish after every read; without such an account they stay unconfirmed.
func TestShippedAntigravityRegistryKeepsTheProvenAccountAcrossAUsageRead(t *testing.T) {
	f := newAntigravityCommandFixture(t)
	f.profiles = registeredAntigravityProfiles
	f.write("version.txt", "1.5.26\n")
	f.copy("usage-1.5.26.json", "usage.json")
	confirmed := func() (count, confirmed int) {
		t.Helper()
		if err := f.root.core.DB.QueryRowContext(t.Context(),
			`SELECT count(*), COALESCE(sum(account_evidence),0) FROM quota_windows_v2 WHERE client='antigravity'`).Scan(&count, &confirmed); err != nil {
			t.Fatal(err)
		}
		return count, confirmed
	}
	f.cycle(TriggerManual, "", "--version", "usage --json")
	if count, got := confirmed(); count != 4 || got != 0 {
		t.Fatalf("no proven account: %d windows, %d confirmed", count, got)
	}
	dir, err := unix.Open(f.root.Root(), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(dir) })
	if err := createIdentityKey(dir, antigravityIdentityKeyName); err != nil {
		t.Fatal(err)
	}
	if err := writeAntigravityIdentity(t.Context(), f.root.core.DB, *f.now, "a***@example.test", "correlation", localAntigravityKeyID(dir), PlanSourceAntigravityStatusLine, ""); err != nil {
		t.Fatal(err)
	}
	*f.now = f.now.Add(time.Minute)
	f.cycle(TriggerManual, "", "usage --json")
	if count, got := confirmed(); count != 4 || got != 4 {
		t.Fatalf("proven account: %d windows, %d confirmed", count, got)
	}
	var credits int
	if err := f.root.core.DB.QueryRowContext(t.Context(),
		`SELECT credits_account_evidence FROM quota_envelopes_v2 WHERE client='antigravity'`).Scan(&credits); err != nil || credits != 0 {
		t.Fatalf("Credits evidence = %d, %v; a usage read proves none", credits, err)
	}
	// With the installation's key gone the stored identity proves nothing.
	if err := unix.Unlinkat(dir, antigravityIdentityKeyName, 0); err != nil {
		t.Fatal(err)
	}
	*f.now = f.now.Add(time.Minute)
	f.cycle(TriggerManual, "", "usage --json")
	if count, got := confirmed(); count != 4 || got != 0 {
		t.Fatalf("key gone: %d windows, %d confirmed", count, got)
	}
}

// A signed-out failure is not older than a read made at the same instant, so
// the general "a newer reading clears the failure" rule leaves it in place.
// The recovery clears it itself.
func TestShippedAntigravityRegistryClearsASignedOutFailureOfTheSameInstant(t *testing.T) {
	f := newAntigravityCommandFixture(t)
	f.profiles = registeredAntigravityProfiles
	f.write("version.txt", "1.5.26\n")
	f.write("usage.json", "Authentication required.\n")
	f.cycle(TriggerManual, ReasonSignedOut, "--version", "usage --json")
	f.copy("usage-1.5.26.json", "usage.json")
	f.cycle(TriggerManual, "", "usage --json")
	var failure string
	var windows int
	if err := f.root.core.DB.QueryRowContext(t.Context(), `SELECT failure,(SELECT count(*) FROM quota_windows_v2 WHERE client='antigravity')
		FROM quota_envelopes_v2 WHERE client='antigravity'`).Scan(&failure, &windows); err != nil || failure != "" || windows != 4 {
		t.Fatalf("failure = %q with %d windows, %v", failure, windows, err)
	}
}

func TestAntigravityCarriesTheProvenAccountOnlyForACurrentIdentifiedIdentity(t *testing.T) {
	proven := antigravityCaptureState{identity: IdentityIdentified, baseline: identityBaseline{correlation: "c", keyID: "k"}}
	if !proven.carriesProvenAccount("k", false) {
		t.Fatal("a current identified identity under the local key carries its account")
	}
	for name, tc := range map[string]struct {
		change    func(*antigravityCaptureState)
		key       string
		signedOut bool
	}{
		"signed out":       {func(*antigravityCaptureState) {}, "k", true},
		"not identified":   {func(s *antigravityCaptureState) { s.identity = IdentitySignedOut }, "k", false},
		"unknown identity": {func(s *antigravityCaptureState) { s.identity = "" }, "k", false},
		"no correlation":   {func(s *antigravityCaptureState) { s.baseline.correlation = "" }, "k", false},
		"no local key":     {func(*antigravityCaptureState) {}, "", false},
		"no baseline key":  {func(s *antigravityCaptureState) { s.baseline.keyID = "" }, "", false},
		"another key":      {func(*antigravityCaptureState) {}, "other", false},
	} {
		s := proven
		tc.change(&s)
		if s.carriesProvenAccount(tc.key, tc.signedOut) {
			t.Errorf("%s: carried", name)
		}
	}
}

// The commit step already denies a planned result for a signed-out client
// before it reaches applyAntigravityProbe. This pins the inner guard: only a
// manual reading with a usable window ends the signed-out state.
func TestAntigravityPlannedReadingNeverEndsASignedOutState(t *testing.T) {
	f := newAntigravityCommandFixture(t)
	f.profiles = registeredAntigravityProfiles
	f.write("version.txt", "1.5.26\n")
	f.write("usage.json", "Authentication required.\n")
	f.cycle(TriggerManual, ReasonSignedOut, "--version", "usage --json")
	raw, err := os.ReadFile(filepath.Join("testdata", "antigravity", "usage-1.5.26.json"))
	if err != nil {
		t.Fatal(err)
	}
	at := f.now.Add(time.Minute)
	reading, ok := decodeAntigravityUsageJSON(raw, at)
	if !ok {
		t.Fatal("fixture not admitted")
	}
	db := f.root.core.DB
	for _, tc := range []struct {
		trigger  Trigger
		disabled bool
		want     bool
	}{{TriggerBackground, false, false}, {TriggerManual, true, false}, {TriggerManual, false, true}} {
		state, err := readAntigravityCaptureState(t.Context(), db)
		if err != nil || !state.signedOut() {
			t.Fatalf("state = %+v, %v", state, err)
		}
		result := antigravityRefreshResult{trigger: tc.trigger, reading: reading, startedAt: at, at: at}
		result.reading.Windows = slices.Clone(reading.Windows)
		for i := range result.reading.Windows {
			result.reading.Windows[i].Disabled = tc.disabled
		}
		changed, _, _, _, err := applyAntigravityProbe(t.Context(), db, -1, antigravityRefreshInput{state: state}, result, nil)
		if err != nil || changed != tc.want {
			t.Fatalf("trigger %d, disabled %v: changed = %v, %v; want %v", tc.trigger, tc.disabled, changed, err, tc.want)
		}
	}
}
