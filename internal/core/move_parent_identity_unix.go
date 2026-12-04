//go:build !windows

package core

import (
	"os"
	"syscall"

	"github.com/ryotapoi/mdhop/internal/disk"
)

type moveParentIdentity struct {
	device, inode uint64
}

func identifyMoveParent(_ disk.Path, info os.FileInfo) (moveParentIdentity, error) {
	stat := info.Sys().(*syscall.Stat_t)
	return moveParentIdentity{device: uint64(stat.Dev), inode: uint64(stat.Ino)}, nil
}
