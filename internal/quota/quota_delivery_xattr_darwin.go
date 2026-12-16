package quota

import (
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

const deliveryAttributeMissing = unix.ENOATTR

func deliveryAttributeMissingOnRead(err error) bool {
	var errno syscall.Errno
	return errors.Is(err, unix.ENODATA) || (errors.As(err, &errno) && unix.ErrnoName(errno) == "ENOATTR")
}
