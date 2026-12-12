package core

import (
	"os"

	. "github.com/ryotapoi/mdhop/internal/disk/platform"
)

func indexLock(file *os.File) error {
	if !IndexLockSupported {
		return ErrIndexLocked
	}
	_ = IndexLockOpenFlags
	_ = LockIndexFile(file)
	defer UnlockIndexFile(file)

	_ = RemoveEmptyDir("directory")
	rename := RenameNoReplace
	_ = CatchBrokenPipe
	return rename("old", "new")
}
