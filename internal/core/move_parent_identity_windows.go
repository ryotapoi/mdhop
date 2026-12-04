package core

import (
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
)

type moveParentIdentity = disk.Path

func identifyMoveParent(path disk.Path, _ os.FileInfo) (moveParentIdentity, error) {
	return disk.EvalSymlinks(path)
}
