package quota

import (
	"errors"
	"time"

	"golang.org/x/sys/unix"
)

// The leader outlives a killed helper for as long as the query it left behind
// runs, so that the next query can tell whose processes those are and have
// them ended. The first line of its input is the request it obeys. The second
// read ends with the helper. It then looks for that request in the marker, and
// ends its own group, itself included, when it finds it.
var queryLeader = []string{"/bin/sh", "-c", `read -r request; read -r line; while /usr/bin/pgrep -g $$ >/dev/null; do /usr/bin/grep -qaxF "$request" "$MARKER" && kill -9 -$$; /bin/sleep 1; done`}

// A variable for the tests that need it to fail.
var queryGroupMembers = func(group int) ([]queryGroupMember, error) {
	const zombie = 5 // SZOMB
	processes, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", group)
	if err != nil {
		return nil, err
	}
	members := make([]queryGroupMember, 0, len(processes))
	for _, process := range processes {
		members = append(members, queryGroupMember{
			pid: int(process.Proc.P_pid), parent: int(process.Eproc.Ppid),
			started: time.Unix(process.Proc.P_starttime.Unix()), zombie: process.Proc.P_stat == zombie,
		})
	}
	return members, nil
}

// awaitClientExit blocks until a child has ended and leaves it uncollected.
// os.Process does not do that on macOS (os/wait_unimp.go): it notes the end
// after it has collected the child, and a Kill in between can reach another
// process. If the end cannot be watched, the child is no longer signaled.
func awaitClientExit(pid int) bool {
	queue, err := unix.Kqueue()
	if err != nil {
		return true
	}
	defer unix.Close(queue)
	watch := []unix.Kevent_t{{Ident: uint64(pid), Filter: unix.EVFILT_PROC, Flags: unix.EV_ADD | unix.EV_ONESHOT, Fflags: unix.NOTE_EXIT}}
	for {
		// A child that has already ended is reported as an error.
		if _, err := unix.Kevent(queue, watch, make([]unix.Kevent_t, 1), nil); !errors.Is(err, unix.EINTR) {
			return true
		}
	}
}
