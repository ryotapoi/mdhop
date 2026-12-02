//go:build !windows

package core

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

func cacheDiskUsage(root string) (int64, error) {
	var size int64
	err := filepath.WalkDir(root, func(_ string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		bytes, err := cacheEntryDiskUsage(entry)
		size += bytes
		return err
	})
	return size, err
}

func cacheEntryDiskUsage(entry os.DirEntry) (int64, error) {
	info, err := entry.Info() // lstat semantics: count the symlink entry itself.
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	stat := info.Sys().(*syscall.Stat_t)
	return stat.Blocks * 512, nil
}
