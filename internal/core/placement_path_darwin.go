package core

import "syscall"

// _PC_CASE_SENSITIVE is defined in the Darwin SDK's sys/unistd.h.
const pathconfCaseSensitive = 11

func placementDirectoryIgnoresCase(path string) bool {
	value, err := syscall.Pathconf(path, pathconfCaseSensitive)
	return err == nil && value == 0
}
