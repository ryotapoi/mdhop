//go:build !windows

package core

import (
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
)

type moveParentIdentity struct {
	device, inode uint64
}

func identifyMoveParent(_ disk.Path, info os.FileInfo) (moveParentIdentity, error) {
	device, inode := disk.DeviceAndInode(info)
	return moveParentIdentity{device: device, inode: inode}, nil
}
