//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly

package platform

import (
	"os"
	"syscall"
)

const (
	IndexLockSupported = true
	IndexLockOpenFlags = syscall.O_NOFOLLOW
)

func LockIndexFile(file *os.File) error {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == syscall.EWOULDBLOCK {
		return ErrIndexLocked
	}
	return err
}

func UnlockIndexFile(file *os.File) {
	syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
}
