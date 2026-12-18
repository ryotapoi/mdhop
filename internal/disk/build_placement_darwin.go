package disk

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

func DistinctLinkIDs(path, other Path) bool {
	link := linkID(path)
	otherLink := linkID(other)
	return link != 0 && otherLink != 0 && link != otherLink
}

func linkID(path Path) uint64 {
	pathname, err := unix.BytePtrFromString(path.String())
	if err != nil {
		return 0
	}
	const attrCMNExtLinkID = 0x00000010
	attributes := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Forkattr: attrCMNExtLinkID}
	const sizeLength = 4
	var buffer [sizeLength + 8]byte
	_, _, errno := unix.Syscall6(unix.SYS_GETATTRLIST, uintptr(unsafe.Pointer(pathname)),
		uintptr(unsafe.Pointer(&attributes)), uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)),
		unix.FSOPT_ATTR_CMN_EXTENDED|unix.FSOPT_NOFOLLOW, 0)
	if errno != 0 || binary.NativeEndian.Uint32(buffer[:sizeLength]) != uint32(len(buffer)) {
		return 0
	}
	return binary.NativeEndian.Uint64(buffer[sizeLength:])
}

func ExistingEntryName(path Path) string {
	fd, err := unix.Open(path.String(), unix.O_EVTONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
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
		value, err := unix.Pathconf(parent.String(), pathconfCaseSensitive)
		if !os.IsNotExist(err) {
			return value == 0, err
		}
		parent = Dir(parent)
	}
}

func NormalizesNewNames(parent Path) (bool, error) {
	var filesystem unix.Statfs_t
	if err := unix.Statfs(parent.String(), &filesystem); err != nil {
		return false, err
	}
	return unix.ByteSliceToString(filesystem.Fstypename[:]) == "apfs", nil
}
