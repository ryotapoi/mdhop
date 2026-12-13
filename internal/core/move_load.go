package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/resolution"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type moveInfo struct {
	from      vaultpath.Path // NFC vault-relative path for index and links
	to        vaultpath.Path
	fromDisk  disk.Path // resolved disk path, retained before mutation
	toDisk    disk.Path
	toName    string
	nodeID    int64
	signature fileSignature
	isAsset   bool
}

func nodeKeyFor(path vaultpath.Path, isAsset bool) vaultpath.NodeKey {
	if isAsset {
		return path.AssetKey()
	}
	return path.NoteKey()
}

func nodeNameFor(path string, isAsset bool) string {
	if isAsset {
		return filepath.Base(path)
	}
	return vaultpath.Basename(path)
}

// diskOnlyMove records a non-registered file (not in DB) that must be moved alongside
// the registered files in a directory move.
type diskOnlyMove struct {
	from     vaultpath.Path
	to       vaultpath.Path
	fromDisk disk.Path
	toDisk   disk.Path
}

func validateMoveDirOptions(opts MoveDirOptions) (fromDir, toDir string, err error) {
	fromDir = vaultpath.Normalize(opts.FromDir).String()
	toDir = vaultpath.Normalize(opts.ToDir).String()

	if filepath.IsAbs(fromDir) {
		return "", "", fmt.Errorf("source directory must be vault-relative: %s", fromDir)
	}
	if filepath.IsAbs(toDir) {
		return "", "", fmt.Errorf("destination directory must be vault-relative: %s", toDir)
	}
	if _, err := resolution.VaultDestination(fromDir); err != nil {
		return "", "", fmt.Errorf("source directory escapes vault: %s", fromDir)
	}
	if _, err := resolution.VaultDestination(toDir); err != nil {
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

func loadSingleMoveFromDB(db indexdb.Querier, from, to string) (moveInfo, error) {
	move := moveInfo{from: vaultpath.Normalize(from), to: vaultpath.Normalize(to)}
	var nodeType linkmodel.NodeType
	err := db.QueryRow(`SELECT id, type, mtime_ns, size FROM nodes
		WHERE path = ? AND exists_flag = 1 AND `+indexdb.In("type", indexdb.NoteType+", "+indexdb.AssetType)+`
		ORDER BY type = `+indexdb.NoteType+` DESC LIMIT 1`, move.from).
		Scan(&move.nodeID, &nodeType, &move.signature.mtimeNS, &move.signature.size)
	if errors.Is(err, indexdb.ErrNoRows) {
		return moveInfo{}, fmt.Errorf("%w: %s", ErrFileNotRegistered, from)
	}
	if err != nil {
		return moveInfo{}, err
	}
	move.isAsset = nodeType == linkmodel.NodeTypeAsset
	return move, nil
}

func loadMovesFromDB(db indexdb.Querier, fromDir string) ([]moveInfo, error) {
	fromNotePaths, err := listDirNodesByType(db, fromDir, linkmodel.NodeTypeNote)
	if err != nil {
		return nil, err
	}
	fromAssetPaths, err := listDirNodesByType(db, fromDir, linkmodel.NodeTypeAsset)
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
				from:    vaultpath.Normalize(from),
				isAsset: group.isAsset,
			}
			if err := db.QueryRow("SELECT id, mtime_ns, size FROM nodes WHERE node_key = ?", nodeKeyFor(m.from, group.isAsset)).Scan(&m.nodeID, &m.signature.mtimeNS, &m.signature.size); err != nil {
				return nil, err
			}
			moves = append(moves, m)
		}
	}
	return moves, nil
}

func checkDestinationsFree(db indexdb.Querier, moves []moveInfo) error {
	for _, m := range moves {
		var existingID int64
		err := db.QueryRow("SELECT id FROM nodes WHERE node_key = ?", nodeKeyFor(m.to, m.isAsset)).Scan(&existingID)
		if err == nil {
			return fmt.Errorf("%w: %s", ErrAlreadyRegistered, m.to)
		}
		if !errors.Is(err, indexdb.ErrNoRows) {
			return err
		}
	}
	return nil
}

type directoryMoveDestination struct {
	sourceDir     disk.Path
	requestedName string
}

func (d directoryMoveDestination) resolveChild(diskPaths *vaultDiskPathResolver, source disk.Path) (disk.Path, vaultpath.Path, error) {
	rel, err := disk.Rel(d.sourceDir, source)
	if err != nil {
		return "", vaultpath.Path{}, err
	}
	path, err := diskPaths.movePath(filepath.Join(d.requestedName, rel))
	if err != nil {
		return "", vaultpath.Path{}, err
	}
	rel, err = disk.Rel(diskPaths.vaultPath, path)
	if err != nil {
		return "", vaultpath.Path{}, err
	}
	return path, vaultpath.Normalize(rel), nil
}

// collectDiskOnlyFiles walks fromDir on disk and returns non-.md files that are not
// registered in the DB. They will be moved verbatim alongside the registered files.
// Returns an empty slice when fromDir does not exist on disk (already-moved mode).
func collectDiskOnlyFiles(diskPaths *vaultDiskPathResolver, destination directoryMoveDestination, moves []moveInfo, indexFiles *indexFileMatcher) ([]diskOnlyMove, error) {
	var diskOnlyFiles []diskOnlyMove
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
		rel, err := disk.Rel(diskPaths.vaultPath, path)
		if err != nil {
			return err
		}
		toDisk, to, err := destination.resolveChild(diskPaths, path)
		if err != nil {
			return err
		}
		diskOnlyFiles = append(diskOnlyFiles, diskOnlyMove{
			from: vaultpath.Normalize(rel), to: to, fromDisk: path, toDisk: toDisk,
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
type moveDiskState uint8

const (
	moveMissing moveDiskState = iota
	moveReconcile
	moveRequired
	moveOccupied
)

var moveDiskStates = [2][2]moveDiskState{
	{moveMissing, moveReconcile},
	{moveRequired, moveOccupied},
}

func movePathPresence(exists bool) int {
	if exists {
		return 1
	}
	return 0
}

func classifyDiskState(diskPaths *vaultDiskPathResolver, moves []moveInfo) (needDiskMove bool, err error) {
	var normalMode, alreadyMovedMode bool
	for i := range moves {
		m := &moves[i]
		if m.fromDisk == "" {
			m.fromDisk, err = diskPaths.movePath(m.from.String())
			if err != nil {
				return false, err
			}
		}
		if m.toDisk == "" {
			destination := m.toName
			if destination == "" {
				destination = m.to.String()
			}
			m.toDisk, err = diskPaths.movePath(destination)
			if err != nil {
				return false, err
			}
		}
		_, fromErr := disk.Lstat(m.fromDisk)
		switch moveDiskStates[movePathPresence(fromErr == nil)][movePathPresence(fileExists(m.toDisk))] {
		case moveRequired:
			normalMode = true
		case moveReconcile:
			alreadyMovedMode = true
		case moveOccupied:
			return false, fmt.Errorf("%w: %s", ErrAlreadyExistsOnDisk, m.to)
		case moveMissing:
			return false, fmt.Errorf("%w: %s", ErrSourceFileMissing, m.from)
		}
	}
	if normalMode && alreadyMovedMode {
		return false, fmt.Errorf("inconsistent disk state for directory move")
	}
	return normalMode, nil
}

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
		if signatureOf(info) != m.signature {
			if needDiskMove {
				return fmt.Errorf("%w: %s", ErrSourceStale, m.from)
			}
			return fmt.Errorf("%w: %s", ErrMovedFileStale, m.to)
		}
	}
	return nil
}

func fileExists(path disk.Path) bool {
	_, err := disk.Stat(path)
	return err == nil
}

// checkMoveSourcesProtectIndex validates the whole registered batch before mutation.
func checkMoveSourcesProtectIndex(diskPaths *vaultDiskPathResolver, moves []moveInfo, indexFiles *indexFileMatcher) error {
	for _, move := range moves {
		if err := indexFiles.reject(move.from, diskPaths); err != nil {
			return err
		}
	}
	return nil
}

// checkMoveDestinationFree rejects any existing entry, including a dangling symlink.
var checkMoveDestinationFree = mutation.CheckMoveDestinationFree
