//go:build linux

package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func residentTestRuntimeFile(t *testing.T) int {
	if strings.Contains(os.Getenv("GODEBUG"), "containermaxprocs=") {
		t.Fatal("negative control requires the runtime default")
	}
	cpu := -1
	err := visitResidentFDs(func(fd int, info unix.Stat_t) error {
		if fd <= 2 || info.Mode&unix.S_IFMT != unix.S_IFREG {
			return nil
		}
		var fs unix.Statfs_t
		if err := unix.Fstatfs(fd, &fs); err != nil {
			return err
		}
		if fs.Type != unix.CGROUP2_SUPER_MAGIC && fs.Type != unix.CGROUP_SUPER_MAGIC {
			return nil
		}
		path, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
		if err != nil {
			return err
		}
		switch filepath.Base(path) {
		case "cpu.max", "cpu.cfs_quota_us", "cpu.cfs_period_us":
			cpu = fd
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if cpu == -1 {
		fmt.Fprintln(os.Stderr, "no CPU cgroup")
		os.Exit(77)
	}
	return cpu
}

func TestResidentPipeLinuxUnsupportedCommand(t *testing.T) {
	for _, pipe := range []bool{false, true} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		defer w.Close()
		var diagnostic *os.File
		if pipe {
			diagnostic = w
		} else {
			diagnostic, err = os.CreateTemp(t.TempDir(), "stderr")
			if err != nil {
				t.Fatal(err)
			}
			defer diagnostic.Close()
		}
		code := runResidentCommand(nil, r, w, diagnostic)
		if err := diagnostic.Close(); err != nil {
			t.Fatal(err)
		}
		var got []byte
		if pipe {
			got, err = io.ReadAll(r)
		} else {
			got, err = os.ReadFile(diagnostic.Name())
		}
		if err != nil || code != 1 || string(got) != "desktop-resident requires macOS\n" {
			t.Fatalf("pipe=%v exit=%d diagnostic=%q err=%v", pipe, code, got, err)
		}
	}
}

func TestResidentPipeLinuxInheritablePoller(t *testing.T) {
	fd, err := unix.EpollCreate1(0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	checkResidentInheritablePoller(t, fd)
}

func TestResidentPipeLinuxPoller(t *testing.T) {
	startResidentTestPoller(t)
	var epoll, wakeup bool
	if err := visitResidentFDs(func(fd int, info unix.Stat_t) error {
		if fd <= 2 || info.Mode&unix.S_IFMT != 0 {
			return nil
		}
		target, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
		if err != nil {
			return err
		}
		switch target {
		case "anon_inode:[eventpoll]":
			epoll = true
		case "anon_inode:[eventfd]":
			wakeup = true
		default:
			return nil
		}
		checkResidentCloexecFD(t, fd, true)
		return nil
	}); err != nil || !epoll || !wakeup {
		t.Fatalf("expected live Go poller: epoll=%v eventfd=%v err=%v", epoll, wakeup, err)
	}
	// A different anonymous inode has the same mode bits.
	timer, err := unix.TimerfdCreate(unix.CLOCK_MONOTONIC, unix.TFD_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(timer)
	checkResidentCloexecFD(t, timer, false)
}
