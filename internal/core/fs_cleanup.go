package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func cleanupEmptyDirs(vaultPath, vaultReal string, roots, paths []string) error {
	vaultPath = filepath.Clean(vaultPath)
	selected := make(map[string]bool, len(roots))
	for _, root := range roots {
		selected[root] = true
	}
	cleaned := make(map[string]bool)
	for _, path := range paths {
		dir := filepath.Dir(path)
		rel, err := filepath.Rel(vaultPath, dir)
		if err != nil || pathEscapesVault(filepath.ToSlash(rel)) {
			continue
		}
		var outermostRoot string
		for ancestor := dir; ancestor != vaultPath; ancestor = filepath.Dir(ancestor) {
			if selected[ancestor] {
				outermostRoot = ancestor
			}
		}
		if outermostRoot == "" {
			continue
		}
		for stop := filepath.Dir(outermostRoot); dir != stop && !cleaned[dir]; dir = filepath.Dir(dir) {
			if err := validateDeleteParent(vaultReal, dir, dir); err != nil {
				return err
			}
			if err := os.Remove(dir); err != nil {
				if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTEMPTY) {
					break
				}
				return fmt.Errorf("remove empty directory %s: %w", dir, err)
			}
			cleaned[dir] = true
		}
	}
	return nil
}
