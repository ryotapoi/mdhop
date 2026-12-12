package platform

import "golang.org/x/sys/unix"

func RenameNoReplace(from, to string) error {
	return unix.RenamexNp(from, to, unix.RENAME_EXCL)
}
