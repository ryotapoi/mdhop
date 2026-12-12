package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/mutation"
)

func cleanupEmptyDirs(vaultPath, vaultReal disk.Path, roots, paths []disk.Path) error {
	vaultPath = disk.Clean(vaultPath)
	selected := make(map[disk.Path]bool, len(roots))
	for _, root := range roots {
		selected[root] = true
	}
	cleaned := make(map[disk.Path]bool)
	for _, path := range paths {
		dir := disk.Dir(path)
		rel, err := disk.Rel(vaultPath, dir)
		if err != nil || pathEscapesVault(filepath.ToSlash(rel)) {
			continue
		}
		var outermostRoot disk.Path
		for ancestor := dir; ancestor != vaultPath; ancestor = disk.Dir(ancestor) {
			if selected[ancestor] {
				outermostRoot = ancestor
			}
		}
		if outermostRoot == "" {
			continue
		}
		for stop := disk.Dir(outermostRoot); dir != stop && !cleaned[dir]; dir = disk.Dir(dir) {
			if err := validateDeleteParent(vaultReal, dir, string(dir)); err != nil {
				return err
			}
			if err := mutation.RemoveEmptyDirectory(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
				if errors.Is(err, disk.ErrDirectoryNotEmpty) {
					break
				}
				if errors.Is(err, disk.ErrNotDirectory) {
					if info, statErr := disk.Lstat(dir); statErr == nil && !info.IsDir() {
						break
					}
				}
				return fmt.Errorf("remove empty directory %s: %w", dir, err)
			}
			cleaned[dir] = true
		}
	}
	return nil
}
