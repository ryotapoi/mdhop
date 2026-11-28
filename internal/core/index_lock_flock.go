//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly

package core

import (
	"os"
	"syscall"
)

const (
	indexLockSupported = true
	indexLockOpenFlags = syscall.O_NOFOLLOW
)

func lockIndexFile(file *os.File) error {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == syscall.EWOULDBLOCK {
		return ErrIndexLocked
	}
	return err
}

func unlockIndexFile(file *os.File) {
	syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
}
