//go:build !unix

package store

import (
	"database/sql/driver"
	"os"
)

// Without a descriptor to ask, no connection proves which file it opened.
func openedMain(driver.Conn) (dev, ino uint64, ok bool) { return 0, 0, false }

func fileNumbers(os.FileInfo) (dev, ino uint64, ok bool) { return 0, 0, false }
