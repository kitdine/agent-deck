package quota

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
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
