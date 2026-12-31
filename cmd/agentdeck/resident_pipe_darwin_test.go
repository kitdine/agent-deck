//go:build darwin

package main

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func residentTestRuntimeFile(t *testing.T) int {
	// Darwin has no CPU cgroup. Keep an equivalent read-only CLOEXEC
	// ordinary file live in the child through admission.
	f, err := os.Open(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return int(f.Fd())
}

func TestResidentPipeDarwinInheritablePoller(t *testing.T) {
	fd, err := unix.Kqueue()
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	// Darwin sets CLOEXEC on creation. Clear it only on this private
	// queue to exercise the admission rule, never on Go's own poller.
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_SETFD, 0); err != nil {
		t.Fatal(err)
	}
	checkResidentInheritablePoller(t, fd)
}

func TestResidentPipeDarwinPoller(t *testing.T) {
	startResidentTestPoller(t)
	found := false
	if err := visitResidentFDs(func(fd int, info unix.Stat_t) error {
		if fd > 2 && info.Mode&unix.S_IFMT == unix.S_IFIFO {
			if _, err := unix.Kevent(fd, nil, nil, &unix.Timespec{}); err == nil {
				checkResidentCloexecFD(t, fd, true)
				found = true
			}
		}
		return nil
	}); err != nil || !found {
		t.Fatalf("expected a live Go kqueue: found=%v err=%v", found, err)
	}
}
