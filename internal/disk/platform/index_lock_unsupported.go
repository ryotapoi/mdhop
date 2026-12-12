//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package platform

import "os"

const (
	IndexLockSupported = false
	IndexLockOpenFlags = 0
)

func LockIndexFile(*os.File) error { panic("unsupported index lock") }
func UnlockIndexFile(*os.File)     { panic("unsupported index lock") }
