//go:build !windows

package disk

import "syscall"

func RemoveEmptyDir(path Path) error {
	return syscall.Rmdir(string(path))
}
