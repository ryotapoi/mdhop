//go:build !windows

package core

import (
	"os"
	"syscall"

	"github.com/ryotapoi/mdhop/internal/disk"
)

func setLinkCount(_ *os.File, info os.FileInfo) (uint64, error) {
	return uint64(info.Sys().(*syscall.Stat_t).Nlink), nil
}

func setPathLinkCount(_ disk.Path, info os.FileInfo) (uint64, error) {
	return setLinkCount(nil, info)
}
