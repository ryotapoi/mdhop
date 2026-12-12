package platform

import (
	"errors"
	"os"
)

const (
	IndexLockSupported = true
	IndexLockOpenFlags = 0
)

var ErrIndexLocked = errors.New("fixture lock is busy")

func CatchBrokenPipe() func() { return func() {} }

func LockIndexFile(*os.File) error { return nil }

func UnlockIndexFile(*os.File) {}

func RenameNoReplace(string, string) error { return nil }

func RemoveEmptyDir(string) error { return nil }
