//go:build !windows

package platform

import "syscall"

func RemoveEmptyDir(path string) error {
	return syscall.Rmdir(path)
}
