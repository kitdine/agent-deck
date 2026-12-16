package quota

import (
	"errors"

	"golang.org/x/sys/unix"
)

const deliveryAttributeMissing = unix.ENODATA

func deliveryAttributeMissingOnRead(err error) bool {
	return errors.Is(err, deliveryAttributeMissing)
}
