package core

import (
	"database/sql"
	"errors"
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
)

type mutationPlan struct {
	op, vaultPath string
	dbPath        disk.Path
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
	path, savedPath         logicalPath
	fullPath, savedFullPath disk.Path
	original, content       []byte
	info                    os.FileInfo
	sourceID                *int64
	set                     *setReplacement
}

type mutationRename struct {
	from, to         logicalPath
	fromDisk, toDisk disk.Path
}

func (p mutationPlan) execute(db *sql.DB) (err error) {
	if err := validateMutationRewrites(p.vaultPath, p.rewrites); err != nil {
		return err
	}

	paths := append([]string(nil), p.recordPaths...)
	for _, rewrite := range p.rewrites {
		paths = append(paths, rewrite.path.normalized)
	}
	for _, rename := range p.renames {
		paths = append(paths, rename.from.normalized, rename.to.normalized)
	}
	record, err := startMutationRecord(p.dbPath, p.op, p.args, paths)
	if err != nil {
		if len(p.rewrites) == 1 && p.rewrites[0].set != nil {
			return colocatedSetPermissionError(p.dbPath, p.rewrites[0].set.target, err)
		}
		return err
	}

	var backups []rewriteBackup
	var createdDirs []disk.Path
	var completedRenames int
	committed, removedFile, succeeded := false, false, false
	defer func() {
		if !committed {
			failures := rollbackMutationDisk(p.vaultPath, p.renames[:completedRenames], backups, createdDirs)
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
		if err := createMoveParents(disk.Dir(rename.toDisk), &createdDirs); err != nil {
			return err
		}
		if err := checkMoveDestinationFree(p.vaultPath, rename.to.normalized); err != nil {
			return err
		}
		if err := moveRename(rename.fromDisk, rename.toDisk); err != nil {
			return err
		}
		completedRenames++
	}
	for _, path := range p.removals {
		if err := disk.Remove(path); err == nil {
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
		if err := verifySavedRewrite(path.normalized, fullPath, rewrite.content); err != nil {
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
	if record != "" {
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
		if err := validateVaultWritePath(disk.Path(vaultPath), rewrite.fullPath); err != nil {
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
			info, err := replaceSetFile(rewrite.set.target, rewrite.fullPath, rewrite.info, rewrite.original, rewrite.content, rewrite.info.Mode().Perm())
			if err != nil {
				return nil, backups, err
			}
			rewrite.set.published = info
			backups = append(backups, rewriteBackup{
				path: rewrite.path.normalized, setTarget: rewrite.set.target, content: rewrite.original,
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
			path: rewrite.path.normalized, fullPath: rewrite.fullPath, content: current,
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
	for i := len(renames) - 1; i >= 0; i-- {
		r := renames[i]
		if err := moveRename(r.toDisk, r.fromDisk); err != nil {
			failures = append(failures, rollbackFailure{action: "move back", path: r.to.normalized + " -> " + r.from.normalized, err: err})
		}
	}
	failures = append(failures, restoreBackupFiles(vaultPath, backups)...)
	for i := len(createdDirs) - 1; i >= 0; i-- {
		if err := disk.Remove(createdDirs[i]); err != nil && !os.IsNotExist(err) {
			failures = append(failures, rollbackFailure{action: "remove created directory", path: string(createdDirs[i]), err: err})
		}
	}
	return failures
}
