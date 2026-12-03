//go:build !windows

package core

import (
	"os"
	"syscall"
)

func setLinkCount(_ *os.File, info os.FileInfo) (uint64, error) {
	return uint64(info.Sys().(*syscall.Stat_t).Nlink), nil
}

func setPathLinkCount(_ string, info os.FileInfo) (uint64, error) {
	return setLinkCount(nil, info)
}
