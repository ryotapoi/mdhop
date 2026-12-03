package core

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
)

// moveInfo records one file move within a directory move.
type moveInfo struct {
	from      logicalPath // NFC vault-relative path for index and links
	to        logicalPath
	fromDisk  disk.Path // resolved disk path, retained before mutation
	toDisk    disk.Path
	toName    string
	nodeID    int64
	dbMtime   int64
	signature fileSignature
	isAsset   bool
}

func nodeKeyFor(path string, isAsset bool) string {
	if isAsset {
		return assetKey(path)
	}
	return noteKey(path)
}

func nodeNameFor(path string, isAsset bool) string {
	if isAsset {
		return filepath.Base(path)
	}
	return basename(path)
}

// diskOnlyMove records a non-registered file (not in DB) that must be moved alongside
// the registered files in a directory move.
type diskOnlyMove struct {
	from     logicalPath
	to       logicalPath
	fromDisk disk.Path
	toDisk   disk.Path
}

// validateMoveDirOptions checks that source and destination directories are well-formed
// and disjoint, returning the normalized fromDir/toDir or an error.
func validateMoveDirOptions(opts MoveDirOptions) (fromDir, toDir string, err error) {
	fromDir = NormalizePath(opts.FromDir)
	toDir = NormalizePath(opts.ToDir)

	if filepath.IsAbs(fromDir) {
		return "", "", fmt.Errorf("source directory must be vault-relative: %s", fromDir)
	}
	if filepath.IsAbs(toDir) {
		return "", "", fmt.Errorf("destination directory must be vault-relative: %s", toDir)
	}
	if pathEscapesVault(fromDir) {
		return "", "", fmt.Errorf("source directory escapes vault: %s", fromDir)
	}
	if pathEscapesVault(toDir) {
		return "", "", fmt.Errorf("destination directory escapes vault: %s", toDir)
	}
	if fromDir == toDir {
		return "", "", fmt.Errorf("source and destination are the same: %s", fromDir)
	}
	if strings.HasPrefix(toDir+"/", fromDir+"/") || strings.HasPrefix(fromDir+"/", toDir+"/") {
		return "", "", fmt.Errorf("source and destination directories overlap")
	}
	return fromDir, toDir, nil
}

// loadSingleMoveFromDB resolves one registered note or asset for single-file Move.
func loadSingleMoveFromDB(db dbExecer, from, to string) (moveInfo, error) {
	rm, err := buildMapsFromDB(db)
	if err != nil {
		return moveInfo{}, err
	}

	var nodeID int64
	var isAsset bool
	if id, ok := rm.pathToID[logicalPathOf(from)]; ok {
		nodeID = id
	} else if id, ok := rm.assetPathToID[logicalPathOf(from)]; ok {
		nodeID = id
		isAsset = true
	} else {
		return moveInfo{}, fmt.Errorf("%w: %s", ErrFileNotRegistered, from)
	}

	move := moveInfo{from: logicalPathOf(from), to: logicalPathOf(to), nodeID: nodeID, isAsset: isAsset}
	if err := db.QueryRow("SELECT mtime, mtime_ns, size FROM nodes WHERE id = ?", nodeID).Scan(&move.dbMtime, &move.signature.mtimeNS, &move.signature.size); err != nil {
		return moveInfo{}, err
	}
	return move, nil
}

// loadMovesFromDB loads the registered notes and assets under fromDir.
func loadMovesFromDB(db dbExecer, fromDir string) ([]moveInfo, error) {
	fromNotePaths, err := listDirNodesByType(db, fromDir, NodeTypeNote)
	if err != nil {
		return nil, err
	}
	fromAssetPaths, err := listDirNodesByType(db, fromDir, NodeTypeAsset)
	if err != nil {
		return nil, err
	}
	if len(fromNotePaths) == 0 && len(fromAssetPaths) == 0 {
		return nil, fmt.Errorf("no files registered under directory: %s", fromDir)
	}

	moves := make([]moveInfo, 0, len(fromNotePaths)+len(fromAssetPaths))
	for _, group := range []struct {
		paths   []string
		isAsset bool
	}{{fromNotePaths, false}, {fromAssetPaths, true}} {
		for _, from := range group.paths {
			m := moveInfo{
				from:    logicalPathOf(from),
				isAsset: group.isAsset,
			}
			if err := db.QueryRow("SELECT id, mtime, mtime_ns, size FROM nodes WHERE node_key = ?", nodeKeyFor(from, group.isAsset)).Scan(&m.nodeID, &m.dbMtime, &m.signature.mtimeNS, &m.signature.size); err != nil {
				return nil, err
			}
			moves = append(moves, m)
		}
	}
	return moves, nil
}

// checkDestinationsFree returns ErrAlreadyRegistered if any destination key already exists.
func checkDestinationsFree(db dbExecer, moves []moveInfo) error {
	for _, m := range moves {
		var existingID int64
		err := db.QueryRow("SELECT id FROM nodes WHERE node_key = ?", nodeKeyFor(m.to.normalized, m.isAsset)).Scan(&existingID)
		if err == nil {
			return fmt.Errorf("%w: %s", ErrAlreadyRegistered, m.to)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return nil
}

type directoryMoveDestination struct {
	sourceDir     disk.Path
	requestedName string
}

func (d directoryMoveDestination) resolveChild(diskPaths *vaultDiskPathResolver, source disk.Path) (disk.Path, logicalPath, error) {
	rel, err := disk.Rel(d.sourceDir, source)
	if err != nil {
		return "", logicalPath{}, err
	}
	path, err := diskPaths.movePath(filepath.Join(d.requestedName, rel))
	if err != nil {
		return "", logicalPath{}, err
	}
	rel, err = disk.Rel(diskPaths.vaultPath, path)
	if err != nil {
		return "", logicalPath{}, err
	}
	return path, logicalPathOf(rel), nil
}

// collectDiskOnlyFiles walks fromDir on disk and returns non-.md files that are not
// registered in the DB. They will be moved verbatim alongside the registered files.
// Returns an empty slice when fromDir does not exist on disk (already-moved mode).
func collectDiskOnlyFiles(vaultPath string, destination directoryMoveDestination, moves []moveInfo, indexFiles *indexFileMatcher) ([]diskOnlyMove, error) {
	var diskOnlyFiles []diskOnlyMove
	diskPaths := newVaultDiskPathResolver(vaultPath)
	registeredPaths := make(map[disk.Path]bool, len(moves))
	for _, m := range moves {
		registeredPaths[m.fromDisk] = true
	}
	if err := disk.WalkDir(destination.sourceDir, func(path disk.Path, d os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return filepath.SkipAll
			}
			return err
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		if strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			return nil
		}
		excluded, err := indexFiles.matches(path)
		if err != nil {
			return err
		}
		if excluded {
			return nil
		}
		if registeredPaths[path] {
			return nil
		}
		rel, err := disk.Rel(disk.Path(vaultPath), path)
		if err != nil {
			return err
		}
		toDisk, to, err := destination.resolveChild(diskPaths, path)
		if err != nil {
			return err
		}
		diskOnlyFiles = append(diskOnlyFiles, diskOnlyMove{
			from: logicalPathOf(rel), to: to, fromDisk: path, toDisk: toDisk,
		})
		return nil
	}); err != nil {
		return nil, err
	}
	return diskOnlyFiles, nil
}

// classifyDiskState determines whether the registered files still need to be moved on disk.
// It retains the resolved disk paths in moves for subsequent I/O and rollback.
// Returns needDiskMove=true when all files are at their from paths, false when they are
// already at the to paths. Mixed or missing states return an error.
//
// Callers must pass a non-empty moves slice; an empty slice returns (false, nil) which
// is meaningless. MoveDir guards this via loadMovesFromDB which errors on no matches.
func classifyDiskState(vaultPath string, moves []moveInfo) (needDiskMove bool, err error) {
	var normalMode, alreadyMovedMode bool
	diskPaths := newVaultDiskPathResolver(vaultPath)
	for i := range moves {
		m := &moves[i]
		if m.fromDisk == "" {
			m.fromDisk, err = diskPaths.movePath(m.from.normalized)
			if err != nil {
				return false, err
			}
		}
		fromOnDisk := fileExists(m.fromDisk)
		if m.toDisk == "" {
			destination := m.toName
			if destination == "" {
				destination = m.to.normalized
			}
			m.toDisk, err = diskPaths.movePath(destination)
			if err != nil {
				return false, err
			}
		}
		toOnDisk := fileExists(m.toDisk)
		switch {
		case fromOnDisk && !toOnDisk:
			normalMode = true
		case !fromOnDisk && toOnDisk:
			alreadyMovedMode = true
		case fromOnDisk && toOnDisk:
			return false, fmt.Errorf("%w: %s", ErrAlreadyExistsOnDisk, m.to)
		default:
			return false, fmt.Errorf("%w: %s", ErrSourceFileMissing, m.from)
		}
	}
	if normalMode && alreadyMovedMode {
		return false, fmt.Errorf("inconsistent disk state for directory move")
	}
	return normalMode, nil
}

// checkMovedFilesNotStale verifies that on-disk mtimes match the DB-recorded mtimes
// at the appropriate location for each move.
func checkMovedFilesNotStale(vaultPath string, moves []moveInfo, needDiskMove bool) error {
	for _, m := range moves {
		var checkPath disk.Path
		if needDiskMove {
			checkPath = m.fromDisk
		} else {
			checkPath = m.toDisk
		}
		info, err := disk.Stat(checkPath)
		if err != nil {
			return err
		}
		if info.ModTime().Unix() != m.dbMtime {
			if needDiskMove {
				return fmt.Errorf("%w: %s", ErrSourceStale, m.from)
			}
			return fmt.Errorf("%w: %s", ErrMovedFileStale, m.to)
		}
	}
	return nil
}

// fileExists checks if a file exists at the given path.
func fileExists(path disk.Path) bool {
	_, err := disk.Stat(path)
	return err == nil
}

// checkMoveSourcesProtectIndex validates the whole registered batch before mutation.
func checkMoveSourcesProtectIndex(vaultPath string, moves []moveInfo, indexFiles *indexFileMatcher) error {
	indexDiskPaths := newVaultDiskPathResolver(vaultPath)
	for _, move := range moves {
		if err := indexFiles.reject(move.from, indexDiskPaths); err != nil {
			return err
		}
	}
	return nil
}

// checkMoveDestinationFree rejects any existing entry, including a dangling symlink.
func checkMoveDestinationFree(vaultPath, to string) error {
	fullPath, err := newVaultDiskPathResolver(vaultPath).movePath(to)
	if err != nil {
		return err
	}
	_, err = disk.Lstat(fullPath)
	if err == nil {
		return fmt.Errorf("%w: %s", ErrAlreadyExistsOnDisk, to)
	}
	if !os.IsNotExist(err) {
		return err
	}
	return nil
}
