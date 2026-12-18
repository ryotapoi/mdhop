package mutation

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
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
		if outermostRoot == (disk.Path{}) {
			continue
		}
		for stop := disk.Dir(outermostRoot); dir != stop && !cleaned[dir]; dir = disk.Dir(dir) {
			if err := ValidateDeleteParent(vaultReal, dir, dir.String()); err != nil {
				return err
			}
			if err := removeEmptyDirectory(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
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

func validateLogicalVaultPath(vaultPath, path disk.Path) error {
	root, err := disk.Abs(vaultPath)
	if err != nil {
		return err
	}
	target, err := disk.Abs(path)
	if err != nil {
		return err
	}
	rel, err := disk.Rel(root, target)
	if err != nil {
		return err
	}
	if pathEscapesVault(filepath.ToSlash(rel)) {
		return fmt.Errorf("write path escapes vault: %s", path)
	}
	return nil
}

func ValidateVaultWritePath(vaultPath, path disk.Path) error {
	if err := validateLogicalVaultPath(vaultPath, path); err != nil {
		return err
	}
	ancestor := path
	for {
		_, err := disk.Lstat(ancestor)
		if err == nil {
			_, err = disk.EvalSymlinks(ancestor)
			return err
		}
		if !os.IsNotExist(err) {
			return err
		}
		parent := disk.Dir(ancestor)
		if parent == ancestor {
			return err
		}
		ancestor = parent
	}
}

func ValidateDeleteParent(vaultReal, target disk.Path, displayPath string) error {
	parentAbs, err := disk.Abs(disk.Dir(target))
	if err != nil {
		return err
	}
	parentReal, err := disk.EvalSymlinks(parentAbs)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	rel, err := disk.Rel(vaultReal, parentReal)
	if err != nil {
		return err
	}
	if pathEscapesVault(filepath.ToSlash(rel)) {
		return fmt.Errorf("path escapes vault: %s", displayPath)
	}
	return nil
}

type DirectoryCleanup struct {
	vaultReal                 disk.Path
	roots, assets, registered []disk.Path
	scanErr                   error
}

func PrepareDirectoryCleanup(vaultReal disk.Path, roots, assets, registered []disk.Path, scanErr error) *DirectoryCleanup {
	return &DirectoryCleanup{vaultReal: vaultReal, roots: slices.Clone(roots), assets: slices.Clone(assets), registered: slices.Clone(registered), scanErr: scanErr}
}

func cleanupDeletedDirectory(vaultPath, vaultReal disk.Path, roots, assets, cleanupPaths []disk.Path, scanErr error) error {
	for _, path := range assets {
		if err := TestHooks.RemoveAsset(path); err == nil {
			cleanupPaths = append(cleanupPaths, path)
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("remove %s: %w", path, err)
		}
	}
	if scanErr != nil {
		return scanErr
	}
	return TestHooks.RemoveEmptyDirectories(vaultPath, vaultReal, roots, cleanupPaths)
}

func pathEscapesVault(path string) bool {
	return path == ".." || strings.HasPrefix(path, "../")
}
