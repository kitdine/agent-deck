package session

import (
	"strings"
	"syscall"
)

// openNoFollow is O_NOFOLLOW_ANY, which refuses a link in any path component,
// and O_NONBLOCK, so a FIFO cannot block the open.
const openNoFollow = 0x20000000 | syscall.O_NONBLOCK

const mntNoWait = 2

// foreignMounts lists the mount points of every volume but the system's own,
// from the kernel's table, without asking a volume.
func foreignMounts() ([]string, bool) {
	count, err := syscall.Getfsstat(nil, mntNoWait)
	if err != nil {
		return nil, false
	}
	mounted := make([]syscall.Statfs_t, count+8)
	if count, err = syscall.Getfsstat(mounted, mntNoWait); err != nil {
		return nil, false
	}
	var out []string
	for _, item := range mounted[:min(count, len(mounted))] {
		var name []byte
		for _, char := range item.Mntonname {
			if char == 0 {
				break
			}
			name = append(name, byte(char))
		}
		// The data volume holds the same directories under its own name.
		at := strings.TrimPrefix(string(name), "/System/Volumes/Data")
		if at != "/" && at != "" {
			out = append(out, at)
		}
	}
	return out, true
}
