package perftrace

import "golang.org/x/sys/unix"

const ClockName = "CLOCK_MONOTONIC_RAW"

func Now() int64 {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC_RAW, &ts); err != nil {
		return 0
	}
	return ts.Nano()
}

type resources struct{ maxRSSBytes, userNS, sysNS int64 }

func lifetimeResources() resources {
	var usage unix.Rusage
	if err := unix.Getrusage(unix.RUSAGE_SELF, &usage); err != nil {
		return resources{}
	}
	// Linux reports ru_maxrss in KiB.
	return resources{maxRSSBytes: usage.Maxrss * 1024, userNS: usage.Utime.Nano(), sysNS: usage.Stime.Nano()}
}
