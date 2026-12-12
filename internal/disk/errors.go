package disk

import "syscall"

const (
	ErrNotDirectory      = syscall.ENOTDIR
	ErrDirectoryNotEmpty = syscall.ENOTEMPTY
	ErrIsDirectory       = syscall.EISDIR
	ErrSymlinkLoop       = syscall.ELOOP
)
