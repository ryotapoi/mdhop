package disk

import "golang.org/x/sys/unix"

func HasExactDirectoryName(path Path) bool {
	fd, err := unix.Open(Dir(path).String(), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer unix.Close(fd)
	var filesystem unix.Statfs_t
	if err := unix.Fstatfs(fd, &filesystem); err != nil {
		return false
	}
	return directoryLookupUsesLiteralNames(uint32(filesystem.Type), func() (uint32, error) {
		return unix.IoctlGetUint32(fd, unix.FS_IOC_GETFLAGS)
	})
}

func directoryLookupUsesLiteralNames(filesystem uint32, readFlags func() (uint32, error)) bool {
	switch filesystem {
	case unix.EXT4_SUPER_MAGIC, unix.F2FS_SUPER_MAGIC:
		flags, err := readFlags()
		const fsCasefoldFlag = 0x40000000
		return err == nil && flags&fsCasefoldFlag == 0
	default:
		return false
	}
}
