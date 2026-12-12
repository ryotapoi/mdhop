package core

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type mutationPlan struct {
	op, vaultPath string
	dbPath        indexfs.Path
	args          any
	recordPaths   []string
	rewrites      []mutationRewrite
	renames       []mutationRename
	removals      []disk.Path
	prepareIndex  func() error
	writeIndex    func(*sql.Tx, map[int64]fileSignature) error
	beforeCommit  string
	afterCommit   func() error
}

type mutationRewrite struct {
	path, savedPath         vaultpath.Path
	fullPath, savedFullPath disk.Path
	original, content       []byte
	info                    os.FileInfo
	sourceID                *int64
	set                     *setReplacement
}

type mutationRename struct {
	from, to         vaultpath.Path
	fromDisk, toDisk disk.Path
}

type moveDestinations struct {
	vault       disk.Path
	created     map[moveEntryKey][]moveCreatedEntry
	directories []disk.Path
}

type moveParentRoute struct {
	identity moveParentIdentity
	symlinks []moveEntryKey
}

type moveEntryKey struct {
	parent moveParentIdentity
	name   string
}

type moveCreatedEntry struct {
	path     disk.Path
	symlinks []moveEntryKey
}

func (destinations *moveDestinations) parentRoute(parent disk.Path) (moveParentRoute, error) {
	var route, ancestor moveParentRoute
	var err error
	if parent != destinations.vault {
		ancestor, err = destinations.parentRoute(disk.Dir(parent))
		if err != nil {
			return moveParentRoute{}, err
		}
		route.symlinks = ancestor.symlinks
	}
	info, err := disk.Lstat(parent)
	if err != nil {
		return moveParentRoute{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		if parent != destinations.vault {
			route.symlinks = append(route.symlinks, moveEntryKey{parent: ancestor.identity, name: disk.Base(parent)})
		}
		info, err = disk.Stat(parent)
		if err != nil {
			return moveParentRoute{}, err
		}
	}
	route.identity, err = identifyMoveParent(parent, info)
	if err != nil {
		return moveParentRoute{}, err
	}
	return route, nil
}

func (destinations *moveDestinations) previousEntry(path disk.Path, route moveParentRoute) disk.Path {
	key := moveEntryKey{parent: route.identity, name: vaultpath.NFC(disk.Base(path))}
	for _, entry := range destinations.created[key] {
		if moveRoutesShareNormalizedEntry(route.symlinks, entry.symlinks) {
			return entry.path
		}
	}
	return ""
}

func moveRoutesShareNormalizedEntry(first, second []moveEntryKey) bool {
	return !hasDistinctMoveSymlink(first, second) || !hasDistinctMoveSymlink(second, first)
}

func hasDistinctMoveSymlink(route, other []moveEntryKey) bool {
	for _, symlink := range route {
		if !slices.Contains(other, symlink) {
			return true
		}
	}
	return false
}

func (destinations *moveDestinations) recordEntry(path disk.Path, route moveParentRoute) {
	key := moveEntryKey{parent: route.identity, name: vaultpath.NFC(disk.Base(path))}
	destinations.created[key] = append(destinations.created[key], moveCreatedEntry{path: path, symlinks: route.symlinks})
}

func (destinations *moveDestinations) rename(rename mutationRename) error {
	if err := destinations.createParents(disk.Dir(rename.toDisk)); err != nil {
		return err
	}
	route, err := destinations.parentRoute(disk.Dir(rename.toDisk))
	if err != nil {
		return err
	}
	if destinations.previousEntry(rename.toDisk, route) != "" {
		return fmt.Errorf("%w: %s", ErrAlreadyExistsOnDisk, rename.to)
	}
	if err := checkMoveDestinationFree(rename.toDisk, rename.to.String()); err != nil {
		return err
	}
	if err := renameMoveEntry(rename.fromDisk, rename.toDisk, rename.to); err != nil {
		return err
	}
	destinations.recordEntry(rename.toDisk, route)
	return nil
}

func renameMoveEntry(from, to disk.Path, destination vaultpath.Path) error {
	err := moveRename(from, to)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%w: %s", ErrAlreadyExistsOnDisk, destination)
	}
	return err
}

func (destinations *moveDestinations) createParents(path disk.Path) error {
	info, err := disk.Stat(path)
	if err == nil && info.IsDir() {
		return nil
	}
	if os.IsNotExist(err) {
		if err := destinations.createParents(disk.Dir(path)); err != nil {
			return err
		}
	}
	route, err := destinations.parentRoute(disk.Dir(path))
	if err != nil {
		return err
	}
	if previous := destinations.previousEntry(path, route); previous != "" && previous != path {
		return ambiguousNormalizedDiskPath(previous, path)
	}
	if err := mutation.CreateMoveDirectory(path); err != nil {
		if os.IsExist(err) {
			if info, statErr := disk.Stat(path); statErr == nil && info.IsDir() {
				return nil
			}
		}
		return err
	}
	destinations.recordEntry(path, route)
	destinations.directories = append(destinations.directories, path)
	return nil
}

func (p mutationPlan) execute(db *sql.DB) (err error) {
	if err := validateMutationRewrites(p.vaultPath, p.rewrites); err != nil {
		return err
	}

	paths := append([]string(nil), p.recordPaths...)
	for _, rewrite := range p.rewrites {
		paths = append(paths, rewrite.path.String())
	}
	for _, rename := range p.renames {
		paths = append(paths, rename.from.String(), rename.to.String())
	}
	record, err := startMutationRecord(p.dbPath, p.op, p.args, paths)
	if err != nil {
		if len(p.rewrites) == 1 && p.rewrites[0].set != nil {
			return colocatedSetPermissionError(p.dbPath.Disk(), p.rewrites[0].set.target, err)
		}
		return err
	}

	var backups []rewriteBackup
	destinations := moveDestinations{
		vault:   disk.Join(diskPathFromOS(p.vaultPath), "."),
		created: make(map[moveEntryKey][]moveCreatedEntry),
	}
	var completedRenames int
	committed, removedFile, succeeded := false, false, false
	defer func() {
		if !committed {
			failures := rollbackMutationDisk(p.vaultPath, p.renames[:completedRenames], backups, destinations.directories)
			err = wrapRollbackFailures(err, failures)
		}
		var rollbackErr *failedMutationRollback
		if succeeded || (err != nil && !committed && !removedFile && !errors.As(err, &rollbackErr)) {
			if cleanupErr := removeMutationRecord(record); cleanupErr != nil {
				err = errors.Join(err, cleanupErr)
			}
		}
	}()

	var signatures map[int64]fileSignature
	signatures, backups, err = writeMutationRewrites(p.rewrites)
	if err != nil {
		return err
	}
	for _, rename := range p.renames {
		if err := destinations.rename(rename); err != nil {
			return err
		}
		completedRenames++
	}
	for _, path := range p.removals {
		if err := mutation.RemoveEntry(path); err == nil {
			removedFile = true
		} else if !os.IsNotExist(err) {
			return err
		}
	}

	if p.prepareIndex != nil {
		if err := p.prepareIndex(); err != nil {
			return err
		}
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := p.writeIndex(tx, signatures); err != nil {
		return err
	}
	if err := invalidateBuildState(tx); err != nil {
		return err
	}
	for _, rewrite := range p.rewrites {
		if rewrite.set != nil {
			if err := rewrite.set.verifySaved(rewrite.fullPath, rewrite.content); err != nil {
				return err
			}
			continue
		}
		path, fullPath := rewrite.path, rewrite.fullPath
		if rewrite.savedFullPath != "" {
			path, fullPath = rewrite.savedPath, rewrite.savedFullPath
		}
		if err := verifySavedRewrite(path.String(), fullPath, rewrite.content); err != nil {
			return err
		}
	}
	if p.beforeCommit != "" {
		replayPoint(p.beforeCommit)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	committed = true
	if record != (indexfs.Path{}) {
		replayPoint("mutation-after-commit")
	}
	if p.afterCommit != nil {
		if err := p.afterCommit(); err != nil {
			return err
		}
	}
	succeeded = true
	return nil
}

func validateMutationRewrites(vaultPath string, rewrites []mutationRewrite) error {
	for _, rewrite := range rewrites {
		if err := validateVaultWritePath(diskPathFromOS(vaultPath), rewrite.fullPath); err != nil {
			return err
		}
	}
	return nil
}

func writeMutationRewrites(rewrites []mutationRewrite) (map[int64]fileSignature, []rewriteBackup, error) {
	signatures := make(map[int64]fileSignature)
	var backups []rewriteBackup
	for _, rewrite := range rewrites {
		if rewrite.set != nil {
			info, err := replaceSetFile(rewrite.set.target, rewrite.fullPath, rewrite.info, rewrite.original, rewrite.content, rewrite.info.Mode().Perm(), false)
			if err != nil {
				return nil, backups, err
			}
			rewrite.set.published = info
			backups = append(backups, rewriteBackup{
				path: rewrite.path.String(), setTarget: rewrite.set.target, content: rewrite.original,
				perm: rewrite.info.Mode().Perm(), mtime: rewrite.info.ModTime(),
				writtenInfo: info, writtenContent: rewrite.content,
			})
			continue
		}
		current, info, err := checkRewriteContent(rewrite.fullPath, rewrite.original, rewrite.info, backups)
		if err != nil {
			return nil, backups, err
		}
		backups = append(backups, rewriteBackup{
			path: rewrite.path.String(), fullPath: rewrite.fullPath, content: current,
			perm: rewrite.info.Mode().Perm(), mtime: rewrite.info.ModTime(),
			writtenInfo: info, writtenContent: rewrite.content,
		})
		if err := rewriteWriteFile(rewrite.fullPath, rewrite.content, rewrite.info.Mode().Perm()); err != nil {
			return nil, backups, err
		}
		if rewrite.sourceID != nil {
			info, err := disk.Stat(rewrite.fullPath)
			if err != nil {
				return nil, backups, err
			}
			signatures[*rewrite.sourceID] = signatureOf(info)
		}
	}
	return signatures, backups, nil
}

func rollbackMutationDisk(vaultPath string, renames []mutationRename, backups []rewriteBackup, createdDirs []disk.Path) []rollbackFailure {
	var failures []rollbackFailure
	var protectedFiles map[disk.Path]os.FileInfo
	for i := len(renames) - 1; i >= 0; i-- {
		r := renames[i]
		checkErr := checkMoveDestinationFree(r.fromDisk, r.from.String())
		err := checkErr
		if err == nil {
			err = renameMoveEntry(r.toDisk, r.fromDisk, r.from)
		}
		if checkErr != nil || errors.Is(err, ErrAlreadyExistsOnDisk) {
			if protectedFiles == nil {
				protectedFiles = make(map[disk.Path]os.FileInfo)
			}
			for _, path := range []disk.Path{r.fromDisk, r.toDisk} {
				protectedFiles[path], _ = disk.Stat(path)
			}
		}
		if err != nil {
			failures = append(failures, rollbackFailure{action: "move back", path: r.to.String() + " -> " + r.from.String(), err: err})
		}
	}
	if len(protectedFiles) > 0 {
		backups = slices.DeleteFunc(backups, func(backup rewriteBackup) bool {
			if _, protected := protectedFiles[backup.fullPath]; protected {
				return true
			}
			info, err := disk.Stat(backup.fullPath)
			if err != nil {
				return false
			}
			for _, protected := range protectedFiles {
				if protected != nil && os.SameFile(info, protected) {
					return true
				}
			}
			return false
		})
	}
	failures = append(failures, restoreBackupFiles(vaultPath, backups)...)
	for i := len(createdDirs) - 1; i >= 0; i-- {
		if err := mutation.RemoveEntry(createdDirs[i]); err != nil && !os.IsNotExist(err) {
			failures = append(failures, rollbackFailure{action: "remove created directory", path: string(createdDirs[i]), err: err})
		}
	}
	return failures
}
