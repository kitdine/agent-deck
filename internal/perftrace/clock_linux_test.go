package perftrace

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestLinuxLifetimeResourcesMatchKernelUnits(t *testing.T) {
	readKernel := func() unix.Rusage {
		t.Helper()
		var usage unix.Rusage
		if err := unix.Getrusage(unix.RUSAGE_SELF, &usage); err != nil {
			t.Fatal(err)
		}
		return usage
	}
	before := readKernel()
	got := lifetimeResources()
	after := readKernel()
	if got.maxRSSBytes < before.Maxrss*1024 || got.maxRSSBytes > after.Maxrss*1024 {
		t.Fatalf("RSS = %d bytes, kernel bounds [%d, %d] KiB", got.maxRSSBytes, before.Maxrss, after.Maxrss)
	}
	if got.userNS < before.Utime.Nano() || got.userNS > after.Utime.Nano() ||
		got.sysNS < before.Stime.Nano() || got.sysNS > after.Stime.Nano() {
		t.Fatalf("CPU = %d user ns, %d system ns, kernel bounds %v to %v", got.userNS, got.sysNS, before, after)
	}
}
