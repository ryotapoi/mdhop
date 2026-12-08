package core

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
)

var moveRename = disk.RenameNoReplace

// MoveDirOptions controls the directory move operation.
type MoveDirOptions struct {
	FromDir string // vault-relative directory prefix (e.g., "sub")
	ToDir   string // vault-relative directory prefix (e.g., "newdir")
}

// MoveDirResult reports the outcome of the directory move operation.
type MoveDirResult struct {
	Moved      []MovedFile
	Rewritten  []RewrittenLink
	Retargeted []RetargetedLink
}

// MovedFile records a single file move within a directory move.
type MovedFile struct {
	From string
	To   string
}

func movedFilesFromMoves(moves []moveInfo) []MovedFile {
	moved := make([]MovedFile, 0, len(moves))
	for _, m := range moves {
		moved = append(moved, MovedFile{From: m.from.normalized, To: m.to.normalized})
	}
	return moved
}

// MoveDir moves registered files and visible disk-only non-Markdown files
// under a directory, updating the index and rewriting links in a single batch.
func MoveDir(vaultPath string, opts MoveDirOptions, locations ...Locations) (*MoveDirResult, error) {
	mutation, err := BeginIndexWrite(vaultPath, IndexWritePolicy{}, locations...)
	if err != nil {
		return nil, err
	}
	defer mutation.Close()
	return mutation.MoveDir(opts)
}

// MoveDir runs the operation while the mutation holds the selected index lock.
func (m *IndexMutation) MoveDir(opts MoveDirOptions) (*MoveDirResult, error) {
	return (ConfiguredIndexMutation{mutation: m}).MoveDir(opts)
}

// MoveDir uses the configuration validated under the writer lock.
func (configured ConfiguredIndexMutation) MoveDir(opts MoveDirOptions) (*MoveDirResult, error) {
	m := configured.mutation
	vaultPath, dbPath := m.vaultPath, m.dbPath
	db, err := openWriteIndexAt(dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	cfg, err := configured.loadConfig()
	if err != nil {
		return nil, err
	}

	indexFiles := m.indexFiles
	diskPaths := newReadVaultDiskPathResolver(vaultPath)
	batch, err := prepareDirectoryMove(diskPaths, db, opts, indexFiles)
	if err != nil {
		return nil, err
	}
	return executeMoves(diskPaths, db, cfg, batch, indexFiles, opts)
}

func prepareDirectoryMove(diskPaths *vaultDiskPathResolver, db dbExecer, opts MoveDirOptions, indexFiles *indexFileMatcher) (*moveBatch, error) {
	fromDir, _, err := validateMoveDirOptions(opts)
	if err != nil {
		return nil, err
	}
	moves, err := loadMovesFromDB(db, fromDir)
	if err != nil {
		return nil, err
	}
	if err := checkMoveSourcesProtectIndex(diskPaths, moves, indexFiles); err != nil {
		return nil, err
	}
	sourceDir, err := diskPaths.movePath(fromDir)
	if err != nil {
		return nil, err
	}
	destination := directoryMoveDestination{sourceDir: sourceDir, requestedName: opts.ToDir}
	for i := range moves {
		move := &moves[i]
		move.fromDisk, err = diskPaths.movePath(move.from.normalized)
		if err != nil {
			return nil, err
		}
		move.toDisk, move.to, err = destination.resolveChild(diskPaths, move.fromDisk)
		if err != nil {
			return nil, err
		}
	}
	if err := checkDestinationsFree(db, moves); err != nil {
		return nil, err
	}
	diskOnlyFiles, err := collectDiskOnlyFiles(diskPaths, destination, moves, indexFiles)
	if err != nil {
		return nil, err
	}
	needDiskMove, err := classifyDiskState(diskPaths, moves)
	if err != nil {
		return nil, err
	}
	if err := checkMovedFilesNotStale(string(diskPaths.vaultPath), moves, needDiskMove); err != nil {
		return nil, err
	}

	return &moveBatch{moves: moves, diskOnlyFiles: diskOnlyFiles, needDiskMove: needDiskMove}, nil
}

type moveBatch struct {
	moves         []moveInfo
	diskOnlyFiles []diskOnlyMove
	needDiskMove  bool
}

func (b *moveBatch) prepareRewrites(diskPaths *vaultDiskPathResolver, db dbExecer, cfg Config, indexFiles *indexFileMatcher) (*preparedMoveRewrites, error) {
	if err := validateMoveDestinations(diskPaths, b.moves, b.diskOnlyFiles, b.needDiskMove, indexFiles); err != nil {
		return nil, err
	}
	return prepareMoveRewrites(diskPaths, db, cfg.Meta.LinkKeys, b.moves, b.diskOnlyFiles, b.needDiskMove)
}

func (b *moveBatch) result(prepared *preparedMoveRewrites) *MoveDirResult {
	result := &MoveDirResult{
		Moved:     movedFilesFromMoves(b.moves),
		Rewritten: rewrittenLinksFromEntries(prepared.externalEntries),
	}
	for _, file := range b.diskOnlyFiles {
		result.Moved = append(result.Moved, MovedFile{From: file.from.normalized, To: file.to.normalized})
	}
	for _, file := range prepared.moved {
		for _, rewrite := range file.outRewrites {
			result.Rewritten = append(result.Rewritten, RewrittenLink{
				File:    file.move.to.normalized,
				OldLink: rewrite.rawLink,
				NewLink: rewrite.newRawLink,
			})
		}
	}
	return result
}

func executeMoves(diskPaths *vaultDiskPathResolver, db *sql.DB, cfg Config, batch *moveBatch, indexFiles *indexFileMatcher, args any) (*MoveDirResult, error) {
	vaultPath := string(diskPaths.vaultPath)
	moves := batch.moves
	prepared, err := batch.prepareRewrites(diskPaths, db, cfg, indexFiles)
	if err != nil {
		return nil, err
	}
	dm := prepared.maps
	movedFileRewrites := prepared.moved
	preparedExternalRewrites := prepared.external
	nearest := dm.rm.nearest != nil

	plan := mutationPlan{
		op: "move", dbPath: indexFiles.dbPath, vaultPath: vaultPath, args: args,
		rewrites: prepared.diskRewrites,
		prepareIndex: func() error {
			replayPoint("move-after-disk")
			return captureMovedIndexFiles(vaultPath, moves, movedFileRewrites, dm.rm)
		},
		writeIndex: func(tx *sql.Tx, externalSignatures map[int64]fileSignature) error {
			for _, m := range moves {
				if _, err := tx.Exec(
					"UPDATE nodes SET node_key = ?, name = ?, path = ?, mtime_ns = ?, size = ? WHERE id = ?",
					nodeKeyFor(m.to.normalized, m.isAsset), nodeNameFor(m.to.normalized, m.isAsset), m.to, m.signature.mtimeNS, m.signature.size, m.nodeID); err != nil {
					return err
				}
			}

			// Assets have no outgoing edges.
			for _, mfr := range movedFileRewrites {
				m := mfr.move
				if _, err := tx.Exec("DELETE FROM edges WHERE source_id = ?", m.nodeID); err != nil {
					return err
				}
				content := string(mfr.content)
				parsed := parseIndexNote(m.to, content, cfg.Meta.LinkKeys, dm.rm.mode)
				if nearest || len(mfr.outRewrites) == 0 {
					if _, err := tx.Exec("UPDATE nodes SET lines=? WHERE id=?", countLines(content), m.nodeID); err != nil {
						return err
					}
				}
				if err := deleteMetaByNode(tx, m.nodeID); err != nil {
					return err
				}
				if _, err := insertMetaEntries(tx, m.nodeID, m.to.normalized, parsed.Meta, cfg.Meta); err != nil {
					return err
				}
				newLinks := parsed.Links
				if err := validateParsedLinks(m.to, newLinks, dm.rm); err != nil {
					return err
				}
				if err := indexParsedLinks(tx, m.nodeID, m.to, newLinks, dm.rm); err != nil {
					return err
				}
			}

			if dm.rm.nearest != nil {
				for _, file := range preparedExternalRewrites {
					info, err := disk.Stat(file.fullPath)
					if err != nil {
						return err
					}
					externalSignatures[file.entries[0].sourceID] = signatureOf(info)
				}
			}
			if err := updateExternalRewriteIndex(tx, cfg.Meta, dm.rm, preparedExternalRewrites, externalSignatures); err != nil {
				return err
			}

			if nearest {
				aliases := slices.DeleteFunc(prepared.aliases, func(alias sharedIndexedRewrite) bool {
					return dm.movedNodeIDs[alias.id]
				})
				if _, err := indexSharedRewrites(tx, cfg.Meta, dm.rm, aliases, false); err != nil {
					return err
				}
				if err := refreshNearestIndex(tx, dm.rm); err != nil {
					return err
				}
			} else {
				if _, err := refreshStrictMarkdownPaths(tx, dm.rm, dm.beforePaths); err != nil {
					return err
				}
				for _, m := range moves {
					if _, err := promotePhantom(tx, nodeNameFor(m.to.normalized, m.isAsset), m.nodeID, m.to.normalized, dm.rm); err != nil {
						return err
					}
				}
			}
			return cleanupOrphanedNodes(tx)
		},
	}
	if batch.needDiskMove {
		for _, move := range moves {
			plan.renames = append(plan.renames, mutationRename{move.from, move.to, move.fromDisk, move.toDisk})
		}
		for _, move := range batch.diskOnlyFiles {
			plan.renames = append(plan.renames, mutationRename{move.from, move.to, move.fromDisk, move.toDisk})
		}
	}
	if err := plan.execute(db); err != nil {
		return nil, err
	}

	return batch.result(prepared), nil
}

type preparedMoveRewrites struct {
	maps            *dirMoveMaps
	external        []preparedFileRewrite
	externalEntries []rewriteEntry
	moved           []movedFileRewrite
	diskRewrites    []mutationRewrite
	aliases         []sharedIndexedRewrite
}

func prepareMoveRewrites(diskPaths *vaultDiskPathResolver, db dbExecer, linkKeys []string, moves []moveInfo, diskOnlyFiles []diskOnlyMove, needDiskMove bool) (*preparedMoveRewrites, error) {
	// Phase 1: build maps and adjust for post-move state.
	dm, err := adjustMapsForDirMove(db, diskPaths.vaultPath, moves)
	if err != nil {
		return nil, err
	}
	if err := validateMovePhantomWikilinks(db, moves, dm.rm); err != nil {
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
	pathRewrites, err := collectMarkdownPathRewrites(db, dm)
	if err != nil {
		return nil, err
	}
	// Allocate a new slice to avoid aliasing incomingRewrites's backing array.
	allExternalRewrites := make([]rewriteEntry, 0, len(incomingRewrites)+len(collateralRewrites)+len(pathRewrites))
	allExternalRewrites = append(allExternalRewrites, incomingRewrites...)
	allExternalRewrites = append(allExternalRewrites, collateralRewrites...)
	allExternalRewrites = append(allExternalRewrites, pathRewrites...)

	// Phase 3: outgoing link rewrites for moved notes.
	movedFileRewrites, err := buildMovedFileRewrites(db, linkKeys, moves, dm, needDiskMove)
	if err != nil {
		return nil, err
	}
	referenceRewrites, referenceSnapshots, err := planMoveReferenceRewrites(diskPaths, db, dm, movedFileRewrites)
	if err != nil {
		return nil, err
	}
	allExternalRewrites = append(allExternalRewrites, referenceRewrites...)

	// Prepare both sets before the operation's first disk side effect. In
	// particular, an unsupported rewrite inside a moved note must not let an
	// external rewrite start first.
	preparedExternalRewrites, err := prepareFileRewrites(diskPaths, allExternalRewrites, dm.rm.mode, referenceSnapshots)
	if err != nil {
		return nil, err
	}
	if err := prepareMovedFileRewrites(string(diskPaths.vaultPath), movedFileRewrites, needDiskMove, dm.rm.mode); err != nil {
		return nil, err
	}
	if err := prepareMovedRewriteTargets(db, linkKeys, dm, moves, diskOnlyFiles, movedFileRewrites, needDiskMove); err != nil {
		return nil, err
	}
	aliases, err := prepareSharedMoveRewrites(diskPaths, db, linkKeys, dm, moves, needDiskMove, preparedExternalRewrites, allExternalRewrites, movedFileRewrites)
	if err != nil {
		return nil, err
	}
	if err := validateMovedNearestRewrites(linkKeys, movedFileRewrites, dm.rm); err != nil {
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
	diskRewrites := append(plannedFileRewrites(preparedExternalRewrites), plannedMovedFileRewrites(movedFileRewrites, needDiskMove)...)
	if err := validateReusedMovedContent(movedFileRewrites, diskRewrites); err != nil {
		return nil, err
	}
	return &preparedMoveRewrites{
		maps:            dm,
		external:        preparedExternalRewrites,
		externalEntries: allExternalRewrites,
		moved:           movedFileRewrites,
		diskRewrites:    diskRewrites,
		aliases:         aliases,
	}, nil
}

func captureMovedIndexFiles(vaultPath string, moves []moveInfo, notes []movedFileRewrite, rm *resolveMaps) error {
	nearest := rm.nearest != nil
	byID := make(map[int64]*movedFileRewrite, len(notes))
	for i := range notes {
		byID[notes[i].move.nodeID] = &notes[i]
	}
	for i := range moves {
		move := &moves[i]
		if nearest {
			spelling, err := registeredPathSpelling(vaultPath, move.to, move.toDisk)
			if err != nil {
				return err
			}
			rm.setPathSpelling(move.to, spelling)
		}
		note := byID[move.nodeID]
		if note != nil && len(note.outRewrites) == 0 {
			if !nearest {
				info, err := disk.Stat(move.toDisk)
				if err != nil {
					return err
				}
				if !info.Mode().IsRegular() {
					return fmt.Errorf("move destination note is not a regular file: %s", move.to)
				}
			}
			content, info, err := readRewriteFile(move.toDisk)
			if err != nil {
				return err
			}
			if note.rewriteTarget != nil && !bytes.Equal(content, note.content) {
				return &forwardRewriteConflict{path: move.to.normalized}
			}
			note.content = content
			move.signature = signatureOf(info)
			continue
		}
		info, err := disk.Stat(move.toDisk)
		if err != nil {
			return err
		}
		if note != nil && note.rewriteTarget != nil && !os.SameFile(info, note.rewriteTarget) {
			return &forwardRewriteConflict{path: move.to.normalized}
		}
		if nearest || !move.isAsset {
			move.signature = signatureOf(info)
		}
	}
	return nil
}

// validateMoveDestinations checks the entire batch before rewrites or mkdir/rename.
func validateMoveDestinations(diskPaths *vaultDiskPathResolver, moves []moveInfo, diskOnlyFiles []diskOnlyMove, needDiskMove bool, indexFiles *indexFileMatcher) error {
	for _, m := range moves {
		fromNote := strings.HasSuffix(strings.ToLower(m.from.normalized), ".md")
		toNote := strings.HasSuffix(strings.ToLower(m.to.normalized), ".md")
		if fromNote != toNote {
			return fmt.Errorf("move cannot change note/asset type: %s -> %s; rename externally, then run 'mdhop build' to rebuild the index", m.from, m.to)
		}
		if toNote && basename(m.to.normalized) == "" {
			return fmt.Errorf("move destination note has an empty basename: %s", m.to)
		}
	}
	check := func(path string, diskPath disk.Path) error {
		excluded, err := indexFiles.matches(diskPath)
		if err != nil {
			return err
		}
		if excluded {
			return fmt.Errorf("selected index resource cannot be mutated: %s", path)
		}
		if needDiskMove {
			resolved, err := diskPaths.movePath(path)
			if err != nil {
				return err
			}
			return checkMoveDestinationFree(resolved, path)
		}
		return nil
	}
	for _, m := range moves {
		if err := check(m.to.normalized, m.toDisk); err != nil {
			return err
		}
	}
	if !needDiskMove {
		return nil
	}
	for _, m := range diskOnlyFiles {
		if err := check(m.to.normalized, m.toDisk); err != nil {
			return err
		}
	}
	return nil
}
