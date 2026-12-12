package disk

import (
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

func ExistingEntryName(path Path) string {
	fd, err := unix.Open(string(path), unix.O_EVTONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return ""
	}
	defer unix.Close(fd)
	var name [unix.PathMax]byte
	_, _, errno := unix.Syscall(unix.SYS_FCNTL, uintptr(fd), uintptr(unix.F_GETPATH), uintptr(unsafe.Pointer(&name[0])))
	if errno != 0 {
		return ""
	}
	return filepath.Base(unix.ByteSliceToString(name[:]))
}

func MissingNamesMatch(parent Path, name, otherName string) (bool, error) {
	if !strings.EqualFold(name, otherName) {
		return false, nil
	}
	const pathconfCaseSensitive = 11
	for {
		value, err := unix.Pathconf(string(parent), pathconfCaseSensitive)
		if !os.IsNotExist(err) {
			return value == 0, err
		}
		parent = Dir(parent)
	}
}

func NormalizesNewNames(parent Path) (bool, error) {
	var filesystem unix.Statfs_t
	if err := unix.Statfs(string(parent), &filesystem); err != nil {
		return false, err
	}
	return unix.ByteSliceToString(filesystem.Fstypename[:]) == "apfs", nil
}
