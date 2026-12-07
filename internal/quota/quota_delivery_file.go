package quota

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	deliveryName      = "quota-delivery.lock"
	deliveryPending   = ".quota-delivery.lock.pending"
	deliveryAttr      = "user.agentdeck.quota-delivery-lock"
	deliveryOpenFlags = unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
)

type deliveryInode [16]byte

type deliveryLayout struct {
	lock, pending, attr, epoch string
}

func (g *QuotaDeliveryGuard) layout() deliveryLayout {
	if g.client == ClientAntigravity {
		return deliveryLayout{
			lock: "quota-delivery-antigravity.lock", pending: ".quota-delivery-antigravity.lock.pending",
			attr: "user.agentdeck.quota-delivery-antigravity-lock", epoch: "quota-delivery-antigravity.epoch",
		}
	}
	return deliveryLayout{deliveryName, deliveryPending, deliveryAttr, quotaEpochName}
}

func deliveryID(st *unix.Stat_t) (id deliveryInode) {
	binary.BigEndian.PutUint64(id[:8], uint64(st.Dev))
	binary.BigEndian.PutUint64(id[8:], uint64(st.Ino))
	return
}

func deliveryBinding(dir int) (id deliveryInode, present bool, err error) {
	return (deliveryLayout{attr: deliveryAttr}).binding(dir)
}

func (names deliveryLayout) binding(dir int) (id deliveryInode, present bool, err error) {
	n, err := unix.Fgetxattr(dir, names.attr, id[:])
	// Darwin returns ENOATTR and Linux returns ENODATA. Other xattr errors
	// (including unsupported filesystems and oversized values) fail closed.
	var errno syscall.Errno
	if errors.Is(err, unix.ENODATA) || (errors.As(err, &errno) && unix.ErrnoName(errno) == "ENOATTR") {
		return id, false, nil
	}
	if err != nil || n != len(id) {
		return id, false, ErrQuotaDeliveryUnavailable
	}
	// The binding names an inode of this directory. A volume's device number
	// can differ after a restart, so the recorded one is not compared: the
	// directory the attribute is read from supplies the current number.
	var st unix.Stat_t
	if unix.Fstat(dir, &st) != nil {
		return id, false, ErrQuotaDeliveryUnavailable
	}
	binary.BigEndian.PutUint64(id[:8], uint64(st.Dev))
	return id, true, nil
}

func deliveryEntry(dir int, name string) (st unix.Stat_t, present bool, err error) {
	err = unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return st, false, nil
	}
	if err != nil {
		return st, false, ErrQuotaDeliveryUnavailable
	}
	return st, true, nil
}

func requireDeliveryAbsent(dir int, name string) error {
	_, exists, err := deliveryEntry(dir, name)
	if err != nil || exists {
		return ErrQuotaDeliveryUnavailable
	}
	return nil
}

func privateDeliveryInode(st *unix.Stat_t, links int) bool {
	return st.Mode&unix.S_IFMT == unix.S_IFREG && st.Uid == uint32(os.Geteuid()) &&
		st.Mode&07777 == 0600 && uint64(st.Nlink) == uint64(links)
}

func checkDeliveryEntry(dir int, name string, id deliveryInode, links int) error {
	named, exists, err := deliveryEntry(dir, name)
	if err != nil || !exists || !privateDeliveryInode(&named, links) || deliveryID(&named) != id {
		return ErrQuotaDeliveryUnavailable
	}
	return nil
}

func checkDeliveryFile(dir, fd int, name string, id deliveryInode, links int) error {
	if err := checkDeliveryEntry(dir, name, id, links); err != nil {
		return err
	}
	var held unix.Stat_t
	if unix.Fstat(fd, &held) != nil || !privateDeliveryInode(&held, links) || deliveryID(&held) != id {
		return ErrQuotaDeliveryUnavailable
	}
	return nil
}

type deliverySetup struct {
	guard *QuotaDeliveryGuard
	ctx   context.Context
	until time.Time
	dir   int
}

func (a deliverySetup) budget() error {
	if err := a.ctx.Err(); err != nil {
		return err
	}
	now := time.Now()
	if d, ok := a.ctx.Deadline(); ok && !now.Before(d) {
		return context.DeadlineExceeded
	}
	if !now.Before(a.until) {
		return ErrQuotaDeliveryBusy
	}
	return nil
}

func (a deliverySetup) next() error {
	if err := a.budget(); err != nil {
		return err
	}
	if _, err := a.guard.checkDirectory(a.dir); err != nil {
		return err
	}
	return a.budget()
}

func (a deliverySetup) sync(fd int) error {
	if err := a.next(); err != nil {
		return err
	}
	if err := a.guard.syncFD(fd); err != nil {
		return ErrQuotaDeliveryUnavailable
	}
	return nil
}

// prepare is called only by reconciliation under the cycle's refresh and
// ownership leases. A surviving official name or epoch excludes first use.
// The bound pending inode is the sole recoverable publication source.
func (a deliverySetup) prepare() error {
	if err := a.next(); err != nil {
		return err
	}
	names := a.guard.layout()
	id, bound, err := names.binding(a.dir)
	if err != nil {
		return err
	}
	official, live, err := deliveryEntry(a.dir, names.lock)
	if err != nil {
		return err
	}
	stage, pending, err := deliveryEntry(a.dir, names.pending)
	if err != nil {
		return err
	}
	if live && (!bound || deliveryID(&official) != id) {
		return ErrQuotaDeliveryUnavailable
	}
	if live && !pending {
		if !privateDeliveryInode(&official, 1) {
			return ErrQuotaDeliveryUnavailable
		}
		// A previous unlink may have completed just before its directory sync.
		return a.sync(a.dir)
	}
	_, epoch, err := deliveryEntry(a.dir, names.epoch)
	if err != nil || epoch || (bound && !pending) {
		return ErrQuotaDeliveryUnavailable
	}
	links := 1
	if live {
		links = 2
	}
	if pending && (!privateDeliveryInode(&stage, links) || (bound && deliveryID(&stage) != id)) {
		return ErrQuotaDeliveryUnavailable
	}
	flags := deliveryOpenFlags
	if !pending {
		flags = unix.O_RDWR | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC | unix.O_CREAT | unix.O_EXCL
	}
	if err := a.next(); err != nil {
		return err
	}
	fd, err := unix.Openat(a.dir, names.pending, flags, 0600)
	if err != nil {
		return ErrQuotaDeliveryUnavailable
	}
	defer unix.Close(fd)
	if !bound {
		var st unix.Stat_t
		if unix.Fstat(fd, &st) != nil {
			return ErrQuotaDeliveryUnavailable
		}
		id = deliveryID(&st)
		if pending && id != deliveryID(&stage) {
			return ErrQuotaDeliveryUnavailable
		}
		if err := checkDeliveryFile(a.dir, fd, names.pending, id, 1); err != nil {
			return err
		}
		if err := a.sync(fd); err != nil {
			return err
		}
		if err := a.sync(a.dir); err != nil {
			return err
		}
		if err := a.next(); err != nil {
			return err
		}
		if err := checkDeliveryFile(a.dir, fd, names.pending, id, 1); err != nil {
			return err
		}
		if err := requireDeliveryAbsent(a.dir, names.lock); err != nil {
			return err
		}
		if err := requireDeliveryAbsent(a.dir, names.epoch); err != nil {
			return err
		}
		if err := a.budget(); err != nil {
			return err
		}
		if unix.Fsetxattr(a.dir, names.attr, id[:], unix.XATTR_CREATE) != nil {
			return ErrQuotaDeliveryUnavailable
		}
	}
	verify := func(n int) error {
		if err := a.next(); err != nil {
			return err
		}
		got, ok, err := names.binding(a.dir)
		if err != nil || !ok || got != id {
			return ErrQuotaDeliveryUnavailable
		}
		if err := requireDeliveryAbsent(a.dir, names.epoch); err != nil {
			return err
		}
		return checkDeliveryFile(a.dir, fd, names.pending, id, n)
	}
	if err := verify(links); err != nil {
		return err
	}
	// Also required on resumption after XATTR_CREATE returned but fsync failed.
	if err := a.sync(a.dir); err != nil {
		return err
	}
	if !live {
		if err := verify(1); err != nil {
			return err
		}
		if err := a.budget(); err != nil {
			return err
		}
		if unix.Linkat(a.dir, names.pending, a.dir, names.lock, 0) != nil {
			return ErrQuotaDeliveryUnavailable
		}
	}
	if err := verify(2); err != nil {
		return err
	}
	if err := checkDeliveryFile(a.dir, fd, names.lock, id, 2); err != nil {
		return err
	}
	// Make the second name durable before dropping the first.
	if err := a.sync(a.dir); err != nil {
		return err
	}
	if err := verify(2); err != nil {
		return err
	}
	if err := checkDeliveryFile(a.dir, fd, names.lock, id, 2); err != nil {
		return err
	}
	if err := a.budget(); err != nil {
		return err
	}
	if unix.Unlinkat(a.dir, names.pending, 0) != nil {
		return ErrQuotaDeliveryUnavailable
	}
	return a.sync(a.dir)
}

type heldDeliveryGuard struct {
	dir, file int
	rootID    string
	inode     deliveryInode
}

func (g *QuotaDeliveryGuard) verify(lock heldDeliveryGuard) error {
	id, err := g.checkDirectory(lock.dir)
	if err != nil || id != lock.rootID {
		return ErrQuotaDeliveryUnavailable
	}
	names := g.layout()
	bound, ok, err := names.binding(lock.dir)
	if err != nil || !ok || bound != lock.inode {
		return ErrQuotaDeliveryUnavailable
	}
	if err := requireDeliveryAbsent(lock.dir, names.pending); err != nil {
		return err
	}
	return checkDeliveryFile(lock.dir, lock.file, names.lock, bound, 1)
}

// DeliveryGuardUsable reports, without changing anything, whether client's
// delivery guard has been set up in root and whether its lock file, staged
// file, generation file and binding still agree, by the rules its setup
// applies. A guard whose files disagree refuses every commit of that client's
// readings, and nothing else reports it. A setup that can still resume counts
// as usable. Other reasons a guard can be refused are not examined here.
func DeliveryGuardUsable(root string, client Client) (present, usable bool) {
	dir, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return false, false
	}
	defer unix.Close(dir)
	names := (&QuotaDeliveryGuard{client: client}).layout()
	official, live, liveErr := deliveryEntry(dir, names.lock)
	stage, pending, pendingErr := deliveryEntry(dir, names.pending)
	_, epoch, epochErr := deliveryEntry(dir, names.epoch)
	id, bound, bindErr := names.binding(dir)
	if liveErr == nil && pendingErr == nil && epochErr == nil && !live && !pending && !epoch && (bindErr != nil || !bound) {
		return false, false
	}
	if bindErr != nil || liveErr != nil || pendingErr != nil || epochErr != nil {
		return true, false
	}
	if live && (!bound || deliveryID(&official) != id) {
		return true, false
	}
	if !pending {
		return true, live && privateDeliveryInode(&official, 1)
	}
	links := 1
	if live {
		links = 2
	}
	return true, !epoch && privateDeliveryInode(&stage, links) && (!bound || deliveryID(&stage) == id)
}

// resetDeliveryGuard removes client's guard files and binding from the state
// root open as dir so the next reconciliation sets the guard up again and
// publishes the committed generation. Only names, never directories, are
// removed. The caller holds the quota refresh lock, has verified dir, and has
// found the guard unusable.
func resetDeliveryGuard(dir int, client Client) error {
	names := (&QuotaDeliveryGuard{client: client}).layout()
	for _, name := range []string{names.lock, names.pending, names.epoch} {
		if err := unix.Unlinkat(dir, name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
			return ErrQuotaDeliveryUnavailable
		}
	}
	if err := unix.Fremovexattr(dir, names.attr); err != nil && !errors.Is(err, unix.ENOATTR) {
		return ErrQuotaDeliveryUnavailable
	}
	if unix.Fsync(dir) != nil {
		return ErrQuotaDeliveryUnavailable
	}
	return nil
}
