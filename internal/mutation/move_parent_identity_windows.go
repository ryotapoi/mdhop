package mutation

import (
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
)

type MoveParentIdentity = disk.Path

func IdentifyMoveParent(path disk.Path, _ os.FileInfo) (MoveParentIdentity, error) {
	return disk.EvalSymlinks(path)
}
