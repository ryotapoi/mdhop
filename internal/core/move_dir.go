package core

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var moveRename = os.Rename

// MoveDirOptions controls the directory move operation.
type MoveDirOptions struct {
	FromDir string // vault-relative directory prefix (e.g., "sub")
	ToDir   string // vault-relative directory prefix (e.g., "newdir")
}

// MoveDirResult reports the outcome of the directory move operation.
type MoveDirResult struct {
	Moved     []MovedFile
	Rewritten []RewrittenLink
}

// MovedFile records a single file move within a directory move.
type MovedFile struct {
	From string
	To   string
}

// MoveDir moves registered files and visible disk-only non-Markdown files
// under a directory, updating the index and rewriting links in a single batch.
func MoveDir(vaultPath string, opts MoveDirOptions, locations ...Locations) (*MoveDirResult, error) {
	mutation, err := BeginIndexMutation(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	defer mutation.Close()
	return mutation.MoveDir(opts)
}

// MoveDir runs the operation while the mutation holds the selected index lock.
func (m *IndexMutation) MoveDir(opts MoveDirOptions) (*MoveDirResult, error) {
	vaultPath, dbPath, locations := m.vaultPath, m.dbPath, m.locations
	db, err := openDBCheckedAt(dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	cfg, err := LoadConfig(vaultPath, locations...)
	if err != nil {
		return nil, err
	}

	// Phase 0: validation and load.
	fromDir, toDir, err := validateMoveDirOptions(opts)
	if err != nil {
		return nil, err
	}
	moves, err := loadMovesFromDB(db, fromDir, toDir)
	if err != nil {
		return nil, err
	}
	indexFiles := m.indexFiles
	if err := checkMoveSourcesProtectIndex(vaultPath, moves, indexFiles); err != nil {
		return nil, err
	}
	if err := checkDestinationsFree(db, moves); err != nil {
		return nil, err
	}
	diskOnlyFiles, err := collectDiskOnlyFiles(vaultPath, fromDir, toDir, moves, indexFiles)
	if err != nil {
		return nil, err
	}
	needDiskMove, err := classifyDiskState(vaultPath, moves)
	if err != nil {
		return nil, err
	}
	if needDiskMove {
		if err := checkDiskOnlyDestinationsFree(vaultPath, diskOnlyFiles); err != nil {
			return nil, err
		}
	}
	if err := checkMovedFilesNotStale(vaultPath, moves, needDiskMove); err != nil {
		return nil, err
	}

	return executeMoves(vaultPath, db, cfg, moves, diskOnlyFiles, needDiskMove, indexFiles, opts)
}

func executeMoves(vaultPath string, db *sql.DB, cfg Config, moves []moveInfo, diskOnlyFiles []diskOnlyMove, needDiskMove bool, indexFiles *indexFileMatcher, args any) (result *MoveDirResult, err error) {
	if err := validateMoveDestinations(vaultPath, moves, diskOnlyFiles, needDiskMove, indexFiles); err != nil {
		return nil, err
	}
	prepared, err := prepareMoveRewrites(vaultPath, db, cfg.Meta.LinkKeys, moves, needDiskMove)
	if err != nil {
		return nil, err
	}
	dm := prepared.maps
	allExternalRewrites := prepared.externalEntries
	movedFileRewrites := prepared.moved
	preparedExternalRewrites := prepared.external

	files := rewriteFiles(preparedExternalRewrites)
	if needDiskMove {
		for _, move := range moves {
			files = append(files, move.from, move.to)
		}
		for _, move := range diskOnlyFiles {
			files = append(files, move.from, move.to)
		}
	} else {
		for _, rewrite := range movedFileRewrites {
			if len(rewrite.outRewrites) > 0 {
				files = append(files, rewrite.move.to)
			}
		}
	}
	record, err := startMutationRecord(indexFiles.dbPath, "move", args, files)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() { finishMutationRecord(record, committed, &err) }()

	// Phase 4: disk operations.
	result = &MoveDirResult{}

	// 4.1: apply external rewrites.
	externalMtimes, backups, externalRestoreFailures, err := applyPreparedFileRewrites(preparedExternalRewrites)
	if err != nil {
		return nil, wrapRollbackFailures(err, externalRestoreFailures)
	}

	// 4.2: apply outgoing rewrites to moved files.
	backups, err = applyMovedFileRewrites(vaultPath, movedFileRewrites, needDiskMove, backups)
	if err != nil {
		if _, conflict := err.(*forwardRewriteConflict); conflict {
			return nil, err
		}
		return nil, wrapRollbackFailures(err, restoreBackupFiles(vaultPath, backups))
	}

	// 4.3: disk moves (if needed).
	type completedRename struct {
		from        string
		to          string
		description string
	}
	var completedRenames []completedRename
	var createdDirs []string

	defer func() {
		if committed {
			return
		}
		var rollbackFailures []rollbackFailure
		// Rollback renames.
		for j := len(completedRenames) - 1; j >= 0; j-- {
			cr := completedRenames[j]
			if renameErr := moveRename(cr.to, cr.from); renameErr != nil {
				rollbackFailures = append(rollbackFailures, rollbackFailure{
					action: "move back",
					path:   cr.description,
					err:    renameErr,
				})
			}
		}
		// After rename rollback (if any), moved-file backups point at the
		// original disk locations.
		rollbackFailures = append(rollbackFailures, restoreBackupFiles(vaultPath, backups)...)
		for i := len(createdDirs) - 1; i >= 0; i-- {
			if removeErr := os.Remove(createdDirs[i]); removeErr != nil && !os.IsNotExist(removeErr) {
				rollbackFailures = append(rollbackFailures, rollbackFailure{
					action: "remove created directory",
					path:   createdDirs[i],
					err:    removeErr,
				})
			}
		}
		err = wrapRollbackFailures(err, rollbackFailures)
	}()

	if needDiskMove {
		for _, m := range moves {
			toFull := m.toDisk
			toFileDir := filepath.Dir(toFull)
			if err := createMoveParents(toFileDir, &createdDirs); err != nil {
				return nil, err
			}
			if err := checkMoveDestinationFree(vaultPath, m.to); err != nil {
				return nil, err
			}
			if err := moveRename(m.fromDisk, toFull); err != nil {
				return nil, err
			}
			completedRenames = append(completedRenames, completedRename{from: m.fromDisk, to: m.toDisk, description: m.to + " -> " + m.from})
		}
		// Move disk-only files (not registered in DB).
		for _, df := range diskOnlyFiles {
			toFull := df.toDisk
			toFileDir := filepath.Dir(toFull)
			if err := createMoveParents(toFileDir, &createdDirs); err != nil {
				return nil, err
			}
			if err := checkMoveDestinationFree(vaultPath, df.to); err != nil {
				return nil, err
			}
			if err := moveRename(df.fromDisk, toFull); err != nil {
				return nil, err
			}
			completedRenames = append(completedRenames, completedRename{from: df.fromDisk, to: df.toDisk, description: df.to + " -> " + df.from})
		}
	}

	// Collect mtimes at final locations.
	replayPoint("move-after-disk")
	toMtimes := make(map[int64]int64, len(moves))
	for _, m := range moves {
		info, err := os.Stat(m.toDisk)
		if err != nil {
			return nil, err
		}
		toMtimes[m.nodeID] = info.ModTime().Unix()
	}

	// Phase 5: DB transaction.
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() {
		if !committed {
			tx.Rollback()
		}
	}()

	// 5.1: update nodes for moved files.
	for _, m := range moves {
		var newName, toKeyStr string
		if m.isAsset {
			newName = filepath.Base(m.to)
			toKeyStr = assetKey(m.to)
		} else {
			newName = basename(m.to)
			toKeyStr = noteKey(m.to)
		}
		if _, err := tx.Exec(
			"UPDATE nodes SET node_key = ?, name = ?, path = ?, mtime = ? WHERE id = ?",
			toKeyStr, newName, m.to, toMtimes[m.nodeID], m.nodeID); err != nil {
			return nil, err
		}
	}

	// 5.2: delete old outgoing edges and re-parse (notes only; assets have no outgoing).
	for _, mfr := range movedFileRewrites {
		m := mfr.move
		if _, err := tx.Exec("DELETE FROM edges WHERE source_id = ?", m.nodeID); err != nil {
			return nil, err
		}
		parsed := parseLinksWithLinkKeys(string(mfr.content), cfg.Meta.LinkKeys)
		if err := deleteMetaByNode(tx, m.nodeID); err != nil {
			return nil, err
		}
		if _, err := insertMetaEntries(tx, m.nodeID, m.to, parsed.Meta, cfg.Meta); err != nil {
			return nil, err
		}
		newLinks := parsed.Links
		if err := validateParsedLinks(m.to, newLinks, dm.rm); err != nil {
			return nil, err
		}
		if err := indexParsedLinks(tx, m.nodeID, m.to, newLinks, dm.rm); err != nil {
			return nil, err
		}
	}

	// 5.3: reindex the rewritten external notes.
	externalRewritten, err := indexExternalRewrites(tx, cfg.Meta, dm.rm, preparedExternalRewrites, allExternalRewrites, externalMtimes)
	if err != nil {
		return nil, err
	}
	result.Rewritten = append(result.Rewritten, externalRewritten...)

	// Add outgoing rewrites to result.
	for _, mfr := range movedFileRewrites {
		for _, ow := range mfr.outRewrites {
			result.Rewritten = append(result.Rewritten, RewrittenLink{
				File:    mfr.move.to,
				OldLink: ow.rawLink,
				NewLink: ow.newRawLink,
			})
		}
	}

	// Build moved list.
	for _, m := range moves {
		result.Moved = append(result.Moved, MovedFile{From: m.from, To: m.to})
	}
	for _, df := range diskOnlyFiles {
		result.Moved = append(result.Moved, MovedFile{From: df.from, To: df.to})
	}

	// 5.5: phantom promotion.
	for _, m := range moves {
		var phantomName string
		if m.isAsset {
			phantomName = filepath.Base(m.to)
		} else {
			phantomName = basename(m.to)
		}
		if _, err := promotePhantom(tx, phantomName, m.nodeID, m.to, dm.rm); err != nil {
			return nil, err
		}
	}

	// Orphan cleanup.
	if err := cleanupOrphanedNodes(tx); err != nil {
		return nil, err
	}

	if err := invalidateBuildState(tx); err != nil {
		return nil, err
	}
	if err := verifySavedFileRewrites(preparedExternalRewrites); err != nil {
		return nil, err
	}
	for _, mfr := range movedFileRewrites {
		if len(mfr.outRewrites) > 0 {
			if err := verifySavedRewrite(mfr.move.to, mfr.move.toDisk, mfr.content); err != nil {
				return nil, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	committed = true

	return result, nil
}

func createMoveParents(path string, created *[]string) error {
	info, err := os.Stat(path)
	if err == nil && info.IsDir() {
		return nil
	}
	if os.IsNotExist(err) {
		if err := createMoveParents(filepath.Dir(path), created); err != nil {
			return err
		}
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		if os.IsExist(err) {
			if info, statErr := os.Stat(path); statErr == nil && info.IsDir() {
				return nil
			}
		}
		return err
	}
	*created = append(*created, path)
	return nil
}

type preparedMoveRewrites struct {
	maps            *dirMoveMaps
	external        []preparedFileRewrite
	externalEntries []rewriteEntry
	moved           []movedFileRewrite
}

func prepareMoveRewrites(vaultPath string, db dbExecer, linkKeys []string, moves []moveInfo, needDiskMove bool) (*preparedMoveRewrites, error) {
	// Phase 1: build maps and adjust for post-move state.
	dm, err := adjustMapsForDirMove(db, moves)
	if err != nil {
		return nil, err
	}

	// Frontmatter_path values and reference definitions must keep resolving to the same target
	// after the move (they cannot be rewritten).
	if err := validateFrontmatterPathEdges(db, dm.rm, dm.movedFromTo); err != nil {
		return nil, err
	}

	// Phase 2 + 2.5: external link rewrites (incoming + collateral).
	incomingRewrites, err := collectIncomingRewritesForDir(db, moves, dm)
	if err != nil {
		return nil, err
	}
	collateralRewrites, err := collectCollateralRewritesForDir(db, moves, dm)
	if err != nil {
		return nil, err
	}
	// Allocate a new slice to avoid aliasing incomingRewrites's backing array.
	allExternalRewrites := make([]rewriteEntry, 0, len(incomingRewrites)+len(collateralRewrites))
	allExternalRewrites = append(allExternalRewrites, incomingRewrites...)
	allExternalRewrites = append(allExternalRewrites, collateralRewrites...)

	// Phase 3: outgoing link rewrites for moved notes.
	movedFileRewrites, err := buildMovedFileRewrites(db, vaultPath, moves, dm, needDiskMove)
	if err != nil {
		return nil, err
	}
	// Prepare both sets before the operation's first disk side effect. In
	// particular, an unsupported rewrite inside a moved note must not let an
	// external rewrite start first.
	preparedExternalRewrites, err := prepareFileRewrites(vaultPath, allExternalRewrites)
	if err != nil {
		return nil, err
	}
	if err := prepareMovedFileRewrites(vaultPath, movedFileRewrites, needDiskMove); err != nil {
		return nil, err
	}
	if err := validateMoveAssetEdges(db, dm, allExternalRewrites, movedFileRewrites); err != nil {
		return nil, err
	}
	if err := prepareReindexedRewrites(db, linkKeys, preparedExternalRewrites, dm.rm, dm.movedFromTo); err != nil {
		return nil, err
	}
	if err := validateMovedMarkdownLabels(db, movedFileRewrites, dm); err != nil {
		return nil, err
	}
	return &preparedMoveRewrites{
		maps:            dm,
		external:        preparedExternalRewrites,
		externalEntries: allExternalRewrites,
		moved:           movedFileRewrites,
	}, nil
}

// validateMoveDestinations checks the entire batch before rewrites or mkdir/rename.
func validateMoveDestinations(vaultPath string, moves []moveInfo, diskOnlyFiles []diskOnlyMove, needDiskMove bool, indexFiles *indexFileMatcher) error {
	for _, m := range moves {
		fromNote := strings.HasSuffix(strings.ToLower(m.from), ".md")
		toNote := strings.HasSuffix(strings.ToLower(m.to), ".md")
		if fromNote != toNote {
			return fmt.Errorf("move cannot change note/asset type: %s -> %s; rename externally, then run 'mdhop build' to rebuild the index", m.from, m.to)
		}
		if toNote && basename(m.to) == "" {
			return fmt.Errorf("move destination note has an empty basename: %s", m.to)
		}
	}
	check := func(path, diskPath string) error {
		excluded, err := indexFiles.matches(diskPath)
		if err != nil {
			return err
		}
		if excluded {
			return fmt.Errorf("selected index resource cannot be mutated: %s", path)
		}
		if needDiskMove {
			return checkMoveDestinationFree(vaultPath, path)
		}
		return nil
	}
	for _, m := range moves {
		if err := check(m.to, m.toDisk); err != nil {
			return err
		}
	}
	if !needDiskMove {
		return nil
	}
	for _, m := range diskOnlyFiles {
		if err := check(m.to, m.toDisk); err != nil {
			return err
		}
	}
	return nil
}
