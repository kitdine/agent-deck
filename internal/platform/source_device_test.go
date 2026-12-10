package platform

import (
	"encoding/binary"
	"testing"

	"golang.org/x/sys/unix"
)

func resetSourceDevices(t *testing.T) {
	t.Helper()
	restore := func() {
		sourceDevices.Lock()
		sourceDevices.alias = nil
		sourceDevices.Unlock()
	}
	restore()
	t.Cleanup(restore)
}

// A volume can report another device number after a restart. Identities keep
// the number recorded on the state root, and a volume that now reports the
// recorded number does not share it.
func TestSourceDeviceKeepsTheRecordedNumber(t *testing.T) {
	resetSourceDevices(t)
	root := t.TempDir()
	var st unix.Stat_t
	if err := unix.Stat(root, &st); err != nil {
		t.Fatal(err)
	}
	current := uint64(st.Dev)

	bindSourceDevice(root, false)
	if _, ok := readSourceDevice(root); ok {
		t.Fatal("a read-only bind recorded a device number")
	}
	if got := SourceDevice(current); got != current {
		t.Fatalf("unrecorded root maps %d to %d", current, got)
	}

	// A read-only command passes the guard and must not create the record.
	if _, err := GuardStateRoot(root); err != nil {
		t.Fatal(err)
	}
	if _, ok := readSourceDevice(root); ok {
		t.Fatal("the guard recorded a device number")
	}

	bindSourceDevice(root, true)
	if recorded, ok := readSourceDevice(root); !ok || recorded != current {
		t.Fatalf("recorded = %d, %v", recorded, ok)
	}

	// The record was made while the volume reported another number.
	earlier := current + 7
	var value [8]byte
	binary.BigEndian.PutUint64(value[:], earlier)
	if err := unix.Setxattr(root, sourceDeviceAttr, value[:], unix.XATTR_REPLACE); err != nil {
		t.Fatal(err)
	}
	bindSourceDevice(root, true)
	if recorded, _ := readSourceDevice(root); recorded != earlier {
		t.Fatalf("an existing record was replaced with %d", recorded)
	}
	if got := SourceDevice(current); got != earlier {
		t.Fatalf("current number maps to %d, want the recorded %d", got, earlier)
	}
	if got := SourceDevice(earlier); got != current {
		t.Fatalf("a volume now reporting the recorded number maps to %d, want %d", got, current)
	}
	if got := SourceDevice(current + 99); got != current+99 {
		t.Fatalf("an unrelated volume maps to %d", got)
	}

	// A malformed record is not used.
	if err := unix.Setxattr(root, sourceDeviceAttr, []byte{1}, unix.XATTR_REPLACE); err != nil {
		t.Fatal(err)
	}
	resetSourceDevices(t)
	bindSourceDevice(root, true)
	if got := SourceDevice(current); got != current {
		t.Fatalf("malformed record maps %d to %d", current, got)
	}
}
