//go:build !windows

package disk

import (
	"os"
	"syscall"
)

func FileLinkCount(_ *os.File, info os.FileInfo) (uint64, error) {
	return uint64(info.Sys().(*syscall.Stat_t).Nlink), nil
}

func PathLinkCount(_ Path, info os.FileInfo) (uint64, error) {
	return FileLinkCount(nil, info)
}
