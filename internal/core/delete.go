package core

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var deleteAssetWalk = filepath.Walk
var deleteAssetRemove = os.Remove
var deleteEmptyDirs = CleanupEmptyDirs

// DeleteOptions controls which files to remove from the index.
type DeleteOptions struct {
	Files       []string // vault-relative file or directory paths
	RemoveFiles bool     // remove registered files before the DB update and remaining non-Markdown directory files afterward
}

// DeleteResult reports which nodes were deleted or converted to phantom.
type DeleteResult struct {
	Deleted   []string // completely removed nodes
	Phantomed []string // converted to phantom
}

type indexedFile struct {
	id   int64
	name string
	path string
}

// Delete removes registered files from the index and can expand directory paths.
// Files with incoming references are converted to phantom nodes; other files are removed.
func Delete(vaultPath string, opts DeleteOptions, locations ...Locations) (*DeleteResult, error) {
	mutation, err := BeginIndexMutation(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	defer mutation.Close()
	return mutation.Delete(opts)
}

// Delete runs the operation while the mutation holds the selected index lock.
func (m *IndexMutation) Delete(opts DeleteOptions) (result *DeleteResult, resultErr error) {
	vaultPath, dbPath := m.vaultPath, m.dbPath
	db, err := openDBCheckedAt(dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	rm, err := buildMapsFromDB(db)
	if err != nil {
		return nil, err
	}

	files, directories, err := expandDeletePaths(vaultPath, db, opts.Files)
	if err != nil {
		return nil, err
	}

	// Phase 1: Normalize, deduplicate input paths, and collect node info for validation.
	seen := make(map[string]bool)
	var nodes []indexedFile
	for _, f := range files {
		np := NormalizePath(f)
		if seen[np] {
			continue
		}
		seen[np] = true
		// Try note first, then asset.
		if id, ok := rm.pathToID[np]; ok {
			nodes = append(nodes, indexedFile{id: id, name: basename(np), path: np})
			continue
		}
		if id, ok := rm.assetPathToID[np]; ok {
			nodes = append(nodes, indexedFile{id: id, name: filepath.Base(np), path: np})
			continue
		}
		return nil, fmt.Errorf("%w: %s", ErrFileNotRegistered, f)
	}

	indexFiles := m.indexFiles
	diskPaths := newVaultDiskPathResolver(vaultPath)
	for _, n := range nodes {
		if err := indexFiles.reject(n.path, diskPaths); err != nil {
			return nil, err
		}
	}

	// Phase 2: disk operations.
	var cleanupPaths, lateAssets []string
	var lateAssetPlanErr error
	var record string
	irreversible, succeeded := false, false
	defer func() {
		if succeeded || !irreversible {
			finishMutationRecord(record, succeeded, &resultErr)
		}
	}()
	if opts.RemoveFiles {
		// Check every target before removing any file.
		vaultAbs, err := filepath.Abs(vaultPath)
		if err != nil {
			return nil, err
		}
		vaultReal, err := filepath.EvalSymlinks(vaultAbs)
		if err != nil {
			return nil, err
		}
		var targets, plannedFiles []string
		for _, n := range nodes {
			diskPath, err := deleteDiskPath(diskPaths, n.path)
			if err != nil {
				return nil, err
			}
			targetAbs, err := filepath.Abs(diskPath)
			if err != nil {
				return nil, err
			}
			rel, err := filepath.Rel(vaultAbs, targetAbs)
			if err != nil {
				return nil, err
			}
			rel = filepath.ToSlash(rel)
			if rel == ".." || strings.HasPrefix(rel, "../") {
				return nil, fmt.Errorf("path escapes vault: %s", n.path)
			}
			// Remove acts on the final path entry, so resolve only its ancestors.
			parentReal, err := filepath.EvalSymlinks(filepath.Dir(targetAbs))
			if err != nil && !os.IsNotExist(err) {
				return nil, err
			}
			if err == nil {
				rel, err := filepath.Rel(vaultReal, parentReal)
				if err != nil {
					return nil, err
				}
				rel = filepath.ToSlash(rel)
				if rel == ".." || strings.HasPrefix(rel, "../") {
					return nil, fmt.Errorf("path escapes vault: %s", n.path)
				}
			}
			cleanupRel, err := filepath.Rel(vaultPath, diskPath)
			if err != nil {
				return nil, err
			}
			cleanupPaths = append(cleanupPaths, cleanupRel)
			if _, err := os.Lstat(targetAbs); os.IsNotExist(err) {
				continue
			} else if err != nil {
				return nil, err
			}
			targets = append(targets, targetAbs)
			plannedFiles = append(plannedFiles, n.path)
		}
		if len(directories) > 0 {
			lateAssets, lateAssetPlanErr = planDeletedDirectoryAssets(directories, diskPaths, indexFiles)
			for _, path := range lateAssets {
				rel, err := filepath.Rel(vaultPath, path)
				if err != nil {
					return nil, err
				}
				plannedFiles = append(plannedFiles, NormalizePath(rel))
			}
			if len(plannedFiles) == 0 {
				plannedFiles = append(plannedFiles, directories...)
			}
		}
		record, err = startMutationRecord(dbPath, "delete", opts, plannedFiles)
		if err != nil {
			return nil, err
		}
		for _, target := range targets {
			err := os.Remove(target)
			if err == nil {
				irreversible = true
			} else if !os.IsNotExist(err) {
				return nil, err
			}
		}
	} else {
		// Check that files no longer exist on disk.
		for _, n := range nodes {
			diskPath, err := deleteDiskPath(diskPaths, n.path)
			if err != nil {
				return nil, err
			}
			if _, err := os.Stat(diskPath); err == nil {
				return nil, fmt.Errorf("file still exists on disk: %s (delete the file first, then run delete)", n.path)
			} else if !os.IsNotExist(err) {
				return nil, err
			}
		}
	}

	// Phase 3: DB transaction.
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	removed, err := removeIndexedFiles(tx, nodes)
	if err != nil {
		return nil, err
	}

	if err := cleanupOrphanedNodes(tx); err != nil {
		return nil, err
	}

	if err := invalidateBuildState(tx); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if opts.RemoveFiles && len(directories) > 0 {
		irreversible = true
		if err := cleanupDeletedDirectories(vaultPath, cleanupPaths, lateAssets, lateAssetPlanErr); err != nil {
			return nil, fmt.Errorf("post-delete cleanup failed after registered files and database updates completed: %w", err)
		}
	}

	succeeded = true
	return &removed, nil
}

func removeIndexedFiles(tx dbExecer, files []indexedFile) (DeleteResult, error) {
	// Remove every outgoing edge first so references from files in this batch
	// cannot cause a phantom conversion.
	for _, file := range files {
		if _, err := tx.Exec("DELETE FROM edges WHERE source_id = ?", file.id); err != nil {
			return DeleteResult{}, err
		}
	}

	var result DeleteResult
	for _, file := range files {
		phantomized, err := removeOrPhantomize(tx, file.id, file.name)
		if err != nil {
			return DeleteResult{}, err
		}
		if phantomized {
			result.Phantomed = append(result.Phantomed, file.path)
		} else {
			result.Deleted = append(result.Deleted, file.path)
		}
	}
	slices.Sort(result.Deleted)
	slices.Sort(result.Phantomed)
	return result, nil
}

func expandDeletePaths(vaultPath string, db dbExecer, inputs []string) (files, directories []string, err error) {
	for _, input := range inputs {
		if !isDeleteDirectoryArg(vaultPath, input) {
			files = append(files, input)
			continue
		}

		dirPrefix := NormalizePath(strings.TrimSuffix(input, "/"))
		notes, err := listDirNodesByType(db, dirPrefix, NodeTypeNote)
		if err != nil {
			return nil, nil, err
		}
		assets, err := listDirNodesByType(db, dirPrefix, NodeTypeAsset)
		if err != nil {
			return nil, nil, err
		}
		if len(notes) == 0 && len(assets) == 0 {
			return nil, nil, fmt.Errorf("no files registered under directory: %s", input)
		}
		files = append(files, notes...)
		files = append(files, assets...)
		directories = append(directories, dirPrefix)
	}
	return files, directories, nil
}

func isDeleteDirectoryArg(vaultPath, path string) bool {
	if strings.HasSuffix(path, "/") {
		return true
	}
	diskPath, err := newVaultDiskPathResolver(vaultPath).existingPath(path)
	if err != nil {
		return false
	}
	info, err := os.Stat(diskPath)
	return err == nil && info.IsDir()
}

func planDeletedDirectoryAssets(directories []string, diskPaths *vaultDiskPathResolver, indexFiles *indexFileMatcher) (assets []string, err error) {
	for _, dir := range directories {
		absDir, err := deleteDiskPath(diskPaths, dir)
		if err != nil {
			return assets, err
		}
		if err := deleteAssetWalk(absDir, func(path string, info os.FileInfo, walkErr error) error {
			if walkErr != nil {
				if os.IsNotExist(walkErr) {
					return nil
				}
				return fmt.Errorf("walk %s: %w", path, walkErr)
			}
			if info.IsDir() {
				if strings.HasPrefix(info.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(strings.ToLower(info.Name()), ".md") {
				return nil
			}
			excluded, err := indexFiles.matches(path)
			if err != nil {
				return err
			}
			if excluded {
				return nil
			}
			assets = append(assets, path)
			return nil
		}); err != nil {
			return assets, err
		}
	}

	return assets, nil
}

func cleanupDeletedDirectories(vaultPath string, cleanupPaths, assets []string, planErr error) error {
	for _, path := range assets {
		if err := deleteAssetRemove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove %s: %w", path, err)
		}
	}
	if planErr != nil {
		return planErr
	}
	return deleteEmptyDirs(vaultPath, cleanupPaths)
}

// deleteDiskPath resolves the entry's spelling without following its final
// symlink for deletion. A missing entry still uses its existing parent's spelling.
func deleteDiskPath(diskPaths *vaultDiskPathResolver, path string) (string, error) {
	diskPath, err := diskPaths.existingPath(path)
	if err == nil {
		return diskPath, nil
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	parent, err := diskPaths.existingPath(filepath.Dir(path))
	if err == nil {
		return filepath.Join(parent, filepath.Base(path)), nil
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	return filepath.Join(diskPaths.vaultPath, path), nil
}
