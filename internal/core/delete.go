package core

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
)

var deleteAssetWalk = disk.Walk
var deleteAssetRemove = disk.Remove
var deleteEmptyDirs = cleanupEmptyDirs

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
	id      int64
	path    logicalPath
	isAsset bool
}

func (rm *resolveMaps) indexedFile(path logicalPath) (indexedFile, bool) {
	if id, ok := rm.pathToID[path]; ok {
		return indexedFile{id: id, path: path}, true
	}
	if id, ok := rm.assetPathToID[path]; ok {
		return indexedFile{id: id, path: path, isAsset: true}, true
	}
	return indexedFile{}, false
}

// Delete removes registered files from the index and can expand directory paths.
// Files with incoming references are converted to phantom nodes; other files are removed.
func Delete(vaultPath string, opts DeleteOptions, locations ...Locations) (*DeleteResult, error) {
	mutation, err := BeginIndexWrite(vaultPath, IndexWritePolicy{}, locations...)
	if err != nil {
		return nil, err
	}
	defer mutation.Close()
	return mutation.Delete(opts)
}

// Delete runs the operation while the mutation holds the selected index lock.
func (m *IndexMutation) Delete(opts DeleteOptions) (*DeleteResult, error) {
	vaultPath, dbPath := m.vaultPath, m.dbPath
	db, err := openWriteIndexAt(dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	rm, err := buildMapsFromDB(db)
	if err != nil {
		return nil, err
	}

	diskPaths := newVaultDiskPathResolver(vaultPath)
	files, directories, err := expandDeletePaths(diskPaths, db, rm, opts.Files)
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
		node, ok := rm.indexedFile(logicalPathOf(np))
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrFileNotRegistered, f)
		}
		nodes = append(nodes, node)
	}

	indexFiles := m.indexFiles
	for _, n := range nodes {
		if err := indexFiles.reject(n.path, diskPaths); err != nil {
			return nil, err
		}
	}

	plan := mutationPlan{op: "delete", dbPath: dbPath, vaultPath: vaultPath, args: opts}
	if opts.RemoveFiles {
		// Check every target before removing any file.
		vaultAbs, err := filepath.Abs(vaultPath)
		if err != nil {
			return nil, err
		}
		vaultReal, err := disk.EvalSymlinks(disk.Path(vaultAbs))
		if err != nil {
			return nil, err
		}
		var registeredPaths []disk.Path
		for _, n := range nodes {
			diskPath, err := deleteDiskPath(diskPaths, n.path)
			if err != nil {
				return nil, err
			}
			targetAbs, err := disk.Abs(diskPath)
			if err != nil {
				return nil, err
			}
			rel, err := disk.Rel(disk.Path(vaultAbs), targetAbs)
			if err != nil {
				return nil, err
			}
			rel = filepath.ToSlash(rel)
			if rel == ".." || strings.HasPrefix(rel, "../") {
				return nil, fmt.Errorf("path escapes vault: %s", n.path)
			}
			if err := validateDeleteParent(vaultReal, targetAbs, n.path.normalized); err != nil {
				return nil, err
			}
			registeredPaths = append(registeredPaths, diskPath)
			if _, err := disk.Lstat(targetAbs); os.IsNotExist(err) {
				continue
			} else if err != nil {
				return nil, err
			}
			plan.removals = append(plan.removals, targetAbs)
			plan.recordPaths = append(plan.recordPaths, n.path.normalized)
		}
		if len(directories) > 0 {
			directoryCleanup := planDeletedDirectoryCleanup(directories, diskPaths, indexFiles, registeredPaths)
			for _, path := range directoryCleanup.assets {
				rel, err := disk.Rel(disk.Path(vaultPath), path)
				if err != nil {
					return nil, err
				}
				normalized := NormalizePath(rel)
				if err := validateDeleteParent(vaultReal, path, normalized); err != nil {
					return nil, err
				}
				plan.recordPaths = append(plan.recordPaths, normalized)
			}
			if len(plan.recordPaths) == 0 {
				plan.recordPaths = append(plan.recordPaths, directories...)
			}
			plan.afterCommit = func() error {
				if err := directoryCleanup.remove(disk.Path(vaultPath), vaultReal, registeredPaths); err != nil {
					return fmt.Errorf("post-delete cleanup failed after registered files and database updates completed: %w", err)
				}
				return nil
			}
		}
	} else {
		// Check that files no longer exist on disk.
		for _, n := range nodes {
			diskPath, err := deleteDiskPath(diskPaths, n.path)
			if err != nil {
				return nil, err
			}
			if _, err := disk.Stat(diskPath); err == nil {
				return nil, fmt.Errorf("file still exists on disk: %s (delete the file first, then run delete)", n.path)
			} else if !os.IsNotExist(err) {
				return nil, err
			}
		}
	}

	var removed DeleteResult
	plan.writeIndex = func(tx *sql.Tx, _ map[int64]fileSignature) error {
		var err error
		rm.removeFiles(nodes)
		removed, err = removeIndexedFiles(tx, nodes, rm, nil)
		if err != nil {
			return err
		}
		return cleanupOrphanedNodes(tx)
	}
	if err := plan.execute(db); err != nil {
		return nil, err
	}

	return &removed, nil
}

func (rm *resolveMaps) removeFiles(files []indexedFile) {
	for _, file := range files {
		if file.isAsset {
			rm.removeAsset(file.path)
		} else {
			rm.removeNote(file.path)
		}
	}
}

func removeIndexedFiles(tx dbExecer, files []indexedFile, rm *resolveMaps, change *nearestMutationChange) (DeleteResult, error) {
	// Remove every outgoing edge first so references from files in this batch
	// cannot cause a phantom conversion.
	for _, file := range files {
		if _, err := tx.Exec("DELETE FROM edges WHERE source_id = ?", file.id); err != nil {
			return DeleteResult{}, err
		}
	}

	changed, err := refreshNearestTargets(tx, rm, change)
	if err != nil {
		return DeleteResult{}, err
	}
	if rm.nearest == nil && len(files) > 0 {
		before, err := buildMapsFromDB(tx)
		if err != nil {
			return DeleteResult{}, err
		}
		changed, err = refreshStrictMarkdownPaths(tx, rm, before)
		if err != nil {
			return DeleteResult{}, err
		}
	}
	var result DeleteResult
	for _, file := range files {
		phantomized, err := removeOrPhantomize(tx, file.id, nodeNameFor(file.path.normalized, file.isAsset))
		if err != nil {
			return DeleteResult{}, err
		}
		if phantomized || changed.phantomed[file.id] {
			result.Phantomed = append(result.Phantomed, file.path.normalized)
		} else {
			result.Deleted = append(result.Deleted, file.path.normalized)
		}
	}
	slices.Sort(result.Deleted)
	slices.Sort(result.Phantomed)
	return result, nil
}

func expandDeletePaths(diskPaths *vaultDiskPathResolver, db dbExecer, rm *resolveMaps, inputs []string) (files, directories []string, err error) {
	for _, input := range inputs {
		if !isDeleteDirectoryArg(diskPaths, rm, input) {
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

func isDeleteDirectoryArg(diskPaths *vaultDiskPathResolver, rm *resolveMaps, path string) bool {
	if strings.HasSuffix(path, "/") {
		return true
	}
	logical := logicalPathOf(path)
	diskPath, err := diskPaths.existingPath(logical)
	if err != nil {
		return false
	}
	if file, ok := rm.indexedFile(logical); ok && file.isAsset {
		info, err := disk.Lstat(diskPath)
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			return false
		}
	}
	info, err := disk.Stat(diskPath)
	return err == nil && info.IsDir()
}

type directoryDeleteCleanup struct {
	roots, assets []disk.Path
	scanErr       error
}

func planDeletedDirectoryCleanup(directories []string, diskPaths *vaultDiskPathResolver, indexFiles *indexFileMatcher, registeredPaths []disk.Path) directoryDeleteCleanup {
	registered := make(map[disk.Path]bool, len(registeredPaths))
	for _, path := range registeredPaths {
		registered[path] = true
	}
	var cleanup directoryDeleteCleanup
	for _, dir := range directories {
		diskDir, err := deleteDiskPath(diskPaths, logicalPathOf(dir))
		if err != nil {
			cleanup.scanErr = err
			break
		}
		cleanup.roots = append(cleanup.roots, diskDir)
		if err := deleteAssetWalk(diskDir, func(path disk.Path, info os.FileInfo, walkErr error) error {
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
			if registered[path] || strings.HasSuffix(strings.ToLower(info.Name()), ".md") {
				return nil
			}
			excluded, err := indexFiles.matches(path)
			if err != nil {
				return err
			}
			if excluded {
				return nil
			}
			cleanup.assets = append(cleanup.assets, path)
			return nil
		}); err != nil {
			cleanup.scanErr = err
			break
		}
	}

	return cleanup
}

func (c directoryDeleteCleanup) remove(vaultPath, vaultReal disk.Path, cleanupPaths []disk.Path) error {
	for _, path := range c.assets {
		if err := deleteAssetRemove(path); err == nil {
			cleanupPaths = append(cleanupPaths, path)
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("remove %s: %w", path, err)
		}
	}
	if c.scanErr != nil {
		return c.scanErr
	}
	return deleteEmptyDirs(vaultPath, vaultReal, c.roots, cleanupPaths)
}

func validateDeleteParent(vaultReal, target disk.Path, displayPath string) error {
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

// deleteDiskPath resolves the entry's spelling without following its final
// symlink for deletion. A missing entry still uses its existing parent's spelling.
func deleteDiskPath(diskPaths *vaultDiskPathResolver, path logicalPath) (disk.Path, error) {
	diskPath, err := diskPaths.existingPath(path)
	if err == nil {
		return diskPath, nil
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	parent, err := diskPaths.existingPath(logicalPathOf(filepath.Dir(path.normalized)))
	if err == nil {
		return disk.Join(parent, filepath.Base(path.normalized)), nil
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	return disk.Join(diskPaths.vaultPath, path.normalized), nil
}
