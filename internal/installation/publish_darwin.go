package installation

import "golang.org/x/sys/unix"

func swapPublicationPaths(source, destination string) error {
	return unix.RenamexNp(source, destination, unix.RENAME_SWAP)
}

func renamePublicationExclusive(source, destination string) error {
	return unix.RenamexNp(source, destination, unix.RENAME_EXCL)
}
