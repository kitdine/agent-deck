package quota

import (
	"os"
	"path/filepath"

	"github.com/kitdine/agent-deck/internal/platform"
	"golang.org/x/sys/unix"
)

// ReadRoot pins the physical state directory and database file around one
// read. It creates, repairs and locks nothing. A nil ReadRoot is a root that
// could not be verified.
type ReadRoot struct {
	check QuotaDeliveryGuard
	dir   *os.File
	db    os.FileInfo
}

// OpenReadRoot must run before the core is opened, and Verify after the read
// transaction ends: only an unchanged directory and database file on both
// sides ties the transaction to this instance.
func OpenReadRoot(path string) (*ReadRoot, error) {
	root, err := platform.GuardStateRoot(path)
	if err != nil {
		return nil, err
	}
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, ErrQuotaDeliveryUnavailable
	}
	r := &ReadRoot{check: QuotaDeliveryGuard{root: root}, dir: os.NewFile(uintptr(fd), "quota read root")}
	if r.check.id, err = r.check.checkDirectory(fd); err != nil {
		r.Close()
		return nil, err
	}
	// A missing database leaves the directory verified and the section unread.
	r.db, _ = os.Lstat(r.database())
	return r, nil
}

func (r *ReadRoot) database() string { return filepath.Join(r.check.root, "agentdeck.sqlite3") }

// Verify returns the instance ID, the same decimal dev:ino a refresh reports.
func (r *ReadRoot) Verify() (string, bool) {
	if r == nil {
		return "", false
	}
	id, err := r.check.checkDirectory(int(r.dir.Fd()))
	if err != nil {
		return "", false
	}
	if db, err := os.Lstat(r.database()); (r.db == nil) != (err != nil) || r.db != nil && !os.SameFile(r.db, db) {
		return "", false
	}
	return id, true
}

func (r *ReadRoot) Close() {
	if r != nil {
		r.dir.Close()
	}
}
