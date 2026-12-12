//go:build !windows

package platform

import (
	"os"
	"syscall"
)

func PreserveSetOwnership(_ *os.File, temp *os.File, sourceInfo os.FileInfo) error {
	info, err := temp.Stat()
	if err != nil {
		return err
	}
	original := sourceInfo.Sys().(*syscall.Stat_t)
	staged := info.Sys().(*syscall.Stat_t)
	uid, gid := -1, -1
	if original.Uid != staged.Uid {
		uid = int(original.Uid)
	}
	if original.Gid != staged.Gid {
		gid = int(original.Gid)
	}
	if uid == -1 && gid == -1 {
		return nil
	}
	return temp.Chown(uid, gid)
}
