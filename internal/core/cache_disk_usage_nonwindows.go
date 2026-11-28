//go:build !windows

package core

import (
	"os"
	"path/filepath"
	"syscall"
)

func cacheDiskUsage(root string) (int64, error) {
	var size int64
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info() // lstat semantics: count the symlink entry itself.
		if err != nil {
			return err
		}
		stat := info.Sys().(*syscall.Stat_t)
		size += stat.Blocks * 512
		return nil
	})
	return size, err
}
