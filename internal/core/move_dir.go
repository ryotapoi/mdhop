package core

import (
	"database/sql"
	"fmt"
	"os"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
)

var moveRename = disk.Rename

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
	fromDir, _, err := validateMoveDirOptions(opts)
	if err != nil {
		return nil, err
	}
	moves, err := loadMovesFromDB(db, fromDir)
	if err != nil {
		return nil, err
	}
	indexFiles := m.indexFiles
	if err := checkMoveSourcesProtectIndex(vaultPath, moves, indexFiles); err != nil {
		return nil, err
	}
	diskPaths := newVaultDiskPathResolver(vaultPath)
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
	diskOnlyFiles, err := collectDiskOnlyFiles(vaultPath, destination, moves, indexFiles)
	if err != nil {
		return nil, err
	}
	needDiskMove, err := classifyDiskState(vaultPath, moves)
	if err != nil {
		return nil, err
	}
	if err := checkMovedFilesNotStale(vaultPath, moves, needDiskMove); err != nil {
		return nil, err
	}

	return executeMoves(vaultPath, db, cfg, moves, diskOnlyFiles, needDiskMove, indexFiles, opts)
}

func executeMoves(vaultPath string, db *sql.DB, cfg Config, moves []moveInfo, diskOnlyFiles []diskOnlyMove, needDiskMove bool, indexFiles *indexFileMatcher, args any) (*MoveDirResult, error) {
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

	result := &MoveDirResult{}
	plan := mutationPlan{
		op: "move", dbPath: indexFiles.dbPath, vaultPath: vaultPath, args: args,
		rewrites: append(plannedFileRewrites(preparedExternalRewrites), plannedMovedFileRewrites(movedFileRewrites, needDiskMove)...),
		prepareIndex: func() error {
			parsedSignatures := make(map[int64]fileSignature, len(movedFileRewrites))
			for _, mfr := range movedFileRewrites {
				if len(mfr.outRewrites) == 0 {
					parsedSignatures[mfr.move.nodeID] = signatureOf(mfr.info)
				}
			}
			replayPoint("move-after-disk")
			for i, m := range moves {
				info, err := disk.Stat(m.toDisk)
				if err != nil {
					return err
				}
				if m.isAsset {
					continue
				}
				signature, parsedWithoutRewrite := parsedSignatures[m.nodeID]
				if !parsedWithoutRewrite {
					signature = signatureOf(info)
				}
				moves[i].signature = signature
			}
			return nil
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
				parsed := parseLinksWithLinkKeys(string(mfr.content), cfg.Meta.LinkKeys)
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

			externalRewritten, err := indexExternalRewrites(tx, cfg.Meta, dm.rm, preparedExternalRewrites, allExternalRewrites, externalSignatures)
			if err != nil {
				return err
			}
			result.Rewritten = append(result.Rewritten, externalRewritten...)

			// Add outgoing rewrites to result.
			for _, mfr := range movedFileRewrites {
				for _, ow := range mfr.outRewrites {
					result.Rewritten = append(result.Rewritten, RewrittenLink{
						File:    mfr.move.to.normalized,
						OldLink: ow.rawLink,
						NewLink: ow.newRawLink,
					})
				}
			}

			// Build moved list.
			result.Moved = movedFilesFromMoves(moves)
			for _, df := range diskOnlyFiles {
				result.Moved = append(result.Moved, MovedFile{From: df.from.normalized, To: df.to.normalized})
			}

			for _, m := range moves {
				if _, err := promotePhantom(tx, nodeNameFor(m.to.normalized, m.isAsset), m.nodeID, m.to.normalized, dm.rm); err != nil {
					return err
				}
			}

			// Orphan cleanup.
			if err := cleanupOrphanedNodes(tx); err != nil {
				return err
			}
			return nil
		},
	}
	if needDiskMove {
		for _, move := range moves {
			plan.renames = append(plan.renames, mutationRename{move.from, move.to, move.fromDisk, move.toDisk})
		}
		for _, move := range diskOnlyFiles {
			plan.renames = append(plan.renames, mutationRename{move.from, move.to, move.fromDisk, move.toDisk})
		}
	}
	if err := plan.execute(db); err != nil {
		return nil, err
	}

	return result, nil
}

func createMoveParents(path disk.Path, created *[]disk.Path) error {
	info, err := disk.Stat(path)
	if err == nil && info.IsDir() {
		return nil
	}
	if os.IsNotExist(err) {
		if err := createMoveParents(disk.Dir(path), created); err != nil {
			return err
		}
	}
	if err := disk.Mkdir(path, 0o755); err != nil {
		if os.IsExist(err) {
			if info, statErr := disk.Stat(path); statErr == nil && info.IsDir() {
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
	// Allocate a new slice to avoid aliasing incomingRewrites's backing array.
	allExternalRewrites := make([]rewriteEntry, 0, len(incomingRewrites)+len(collateralRewrites))
	allExternalRewrites = append(allExternalRewrites, incomingRewrites...)
	allExternalRewrites = append(allExternalRewrites, collateralRewrites...)

	// Phase 3: outgoing link rewrites for moved notes.
	movedFileRewrites, err := buildMovedFileRewrites(db, moves, dm, needDiskMove)
	if err != nil {
		return nil, err
	}
	referenceRewrites, err := planMoveReferenceRewrites(vaultPath, db, dm, movedFileRewrites)
	if err != nil {
		return nil, err
	}
	allExternalRewrites = append(allExternalRewrites, referenceRewrites...)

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
			return checkMoveDestinationFree(vaultPath, path)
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
