//go:build !windows

package mutation

import (
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
)

type MoveParentIdentity struct {
	device, inode uint64
}

func IdentifyMoveParent(_ disk.Path, info os.FileInfo) (MoveParentIdentity, error) {
	device, inode := disk.DeviceAndInode(info)
	return MoveParentIdentity{device: device, inode: inode}, nil
}
