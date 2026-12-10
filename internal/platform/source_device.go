package platform

import (
	"encoding/binary"
	"errors"
	"sync"

	"golang.org/x/sys/unix"
)

// A stored source identity holds the device number its file had when it was
// read. The same volume can report another number after a restart, which would
// make every stored identity differ from its file. The state root therefore
// records the number its volume first had, and identities are written with the
// recorded number while the volume reports a different one.
const sourceDeviceAttr = "user.agentdeck.source-device"

var sourceDevices struct {
	sync.RWMutex
	alias map[uint64]uint64
}

// SourceDevice returns the device number a source identity is written with.
func SourceDevice(device uint64) uint64 {
	sourceDevices.RLock()
	defer sourceDevices.RUnlock()
	if recorded, ok := sourceDevices.alias[device]; ok {
		return recorded
	}
	return device
}

// bindSourceDevice makes identities on the state root's volume use the device
// number recorded on the root. record writes the current number when the root
// has none; it never replaces one. A root that cannot be read changes nothing.
func bindSourceDevice(root string, record bool) {
	var st unix.Stat_t
	if unix.Stat(root, &st) != nil {
		return
	}
	current := uint64(st.Dev)
	recorded, ok := readSourceDevice(root)
	if !ok && record {
		var value [8]byte
		binary.BigEndian.PutUint64(value[:], current)
		if err := unix.Setxattr(root, sourceDeviceAttr, value[:], unix.XATTR_CREATE); err != nil && !errors.Is(err, unix.EEXIST) {
			return
		}
		recorded, ok = readSourceDevice(root)
	}
	if !ok {
		return
	}
	alias := map[uint64]uint64{current: recorded}
	if recorded != current {
		// Another volume that now reports the recorded number is written
		// with this volume's current one, so no two volumes share a number.
		alias[recorded] = current
	}
	sourceDevices.Lock()
	sourceDevices.alias = alias
	sourceDevices.Unlock()
}

func readSourceDevice(root string) (uint64, bool) {
	var value [9]byte
	n, err := unix.Getxattr(root, sourceDeviceAttr, value[:])
	if err != nil || n != 8 {
		return 0, false
	}
	return binary.BigEndian.Uint64(value[:8]), true
}
