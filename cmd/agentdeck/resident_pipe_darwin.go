package main

import "golang.org/x/sys/unix"

func residentAnonymousPipe(_ int, info unix.Stat_t) bool {
	// XNU pipe_stat leaves both fields zero. A named FIFO retains its
	// filesystem device even if it has already been unlinked.
	return info.Dev == 0 && info.Nlink == 0
}

func residentPollFD(fd int, info unix.Stat_t) bool {
	// Darwin reports kqueues as FIFOs. A kevent call with no changes
	// and no event slots verifies the type without consuming events.
	if info.Mode&unix.S_IFMT != unix.S_IFIFO {
		return false
	}
	_, err := unix.Kevent(fd, nil, nil, &unix.Timespec{})
	return err == nil
}
