//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package core

import "os"

const (
	indexLockSupported = false
	indexLockOpenFlags = 0
)

func lockIndexFile(*os.File) error { panic("unsupported index lock") }
func unlockIndexFile(*os.File)     { panic("unsupported index lock") }
