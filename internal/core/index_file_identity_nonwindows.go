//go:build !windows

package core

import (
	"os"
	"syscall"
)

func hasIndexHardlinks(info os.FileInfo) bool {
	return info.Sys().(*syscall.Stat_t).Nlink > 1
}

func identifyIndexFile(_ string, info os.FileInfo) (indexFileIdentity, error) {
	stat := info.Sys().(*syscall.Stat_t)
	return indexFileIdentity{
		Device: uint64(stat.Dev), File: uint64(stat.Ino),
		Mtime: info.ModTime().UnixNano(), Size: info.Size(),
	}, nil
}
