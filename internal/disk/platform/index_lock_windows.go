package platform

import (
	"os"

	"golang.org/x/sys/windows"
)

const (
	IndexLockSupported = true
	IndexLockOpenFlags = windows.FILE_FLAG_OPEN_REPARSE_POINT
)

func LockIndexFile(file *os.File) error {
	var offset windows.Overlapped
	err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &offset)
	if err == windows.ERROR_LOCK_VIOLATION {
		return ErrIndexLocked
	}
	return err
}

func UnlockIndexFile(file *os.File) {
	var offset windows.Overlapped
	windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, &offset)
}
