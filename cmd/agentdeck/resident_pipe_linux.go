package main

import (
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

func residentAnonymousPipe(fd int, info unix.Stat_t) bool {
	// Linux creates anonymous pipes on pipefs with one link. A named
	// FIFO can also have one link, so the count alone is insufficient.
	var fs unix.Statfs_t
	return info.Nlink == 1 && unix.Fstatfs(fd, &fs) == nil && fs.Type == unix.PIPEFS_MAGIC
}

func residentPollFD(fd int, info unix.Stat_t) bool {
	// The Go netpoller uses epoll and its eventfd wakeup. Both are
	// anonymous inodes without file type bits, not pipes or sockets.
	if info.Mode&unix.S_IFMT != 0 {
		return false
	}
	target, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
	return err == nil && (target == "anon_inode:[eventpoll]" || target == "anon_inode:[eventfd]")
}
