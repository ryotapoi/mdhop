package core

import (
	"errors"
	"os"
	"sort"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
)

// StatusResult lists differences between the current disk contents and the
// indexed note and asset records.
type StatusResult struct {
	Untracked []string
	Modified  []string
	Deleted   []string
}

// Status compares the current build inputs with the indexed note and asset
// records. It does not update the index or the vault.
func Status(vaultPath string, locations ...Locations) (*StatusResult, error) {
	return (ConfiguredVault{vaultPath: vaultPath, locations: locations}).Status()
}

// Status uses the configuration selected for this command.
func (v ConfiguredVault) Status() (*StatusResult, error) {
	vaultPath, locations := v.vaultPath, v.locations
	indexFiles, err := resolveIndexFiles(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	tx, closeIndex, err := openReadIndexAt(indexFiles.dbPath)
	if err != nil {
		return nil, err
	}
	defer closeIndex()

	cfg, err := v.loadConfig()
	if err != nil {
		return nil, err
	}
	if err := validateGlobPatterns(cfg.Build.ExcludePaths); err != nil {
		return nil, err
	}

	rows, err := tx.Query(`SELECT path, mtime_ns, size FROM nodes WHERE type IN ('note', 'asset')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	indexed := make(map[logicalPath]fileSignature)
	for rows.Next() {
		var path logicalPath
		var signature fileSignature
		if err := rows.Scan(&path, &signature.mtimeNS, &signature.size); err != nil {
			return nil, err
		}
		indexed[path] = signature
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	closeIndex()

	replayPoint("status-before-scan")
	unreadable := make(map[string]bool)
	skipDirectory := func(path string, _ error) {
		unreadable[NormalizePath(path)+"/"] = true
	}
	skipNote := func(path disk.Path, entry os.DirEntry) (bool, error) {
		excluded, err := indexFiles.matches(path)
		if err != nil || excluded || entry.Type()&os.ModeSymlink == 0 {
			return excluded, err
		}
		target, err := disk.Stat(path)
		return err == nil && target.IsDir(), nil
	}
	noteFiles, err := collectVaultFiles(vaultPath, NodeTypeNote, skipNote, skipDirectory)
	if err != nil {
		return nil, err
	}
	assetFiles, err := collectVaultFiles(vaultPath, NodeTypeAsset, vaultPathFilter(indexFiles.matches), skipDirectory)
	if err != nil {
		return nil, err
	}
	allDiskFiles := append(noteFiles, assetFiles...)
	diskPathSet := make(map[logicalPath]bool, len(allDiskFiles))
	for _, path := range allDiskFiles {
		diskPathSet[path] = true
	}

	result := &StatusResult{
		Untracked: make([]string, 0),
		Modified:  make([]string, 0),
		Deleted:   make([]string, 0),
	}
	diskPaths := newReadVaultDiskPathResolver(vaultPath)
	for path := range diskPathSet {
		if _, ok := indexed[path]; ok || insideUnreadableDirectory(path, unreadable) ||
			!pathMatchesFilters(path.normalized, nil, cfg.Build.ExcludePaths) {
			continue
		}
		// The walk establishes untracked paths. A second lookup only rules
		// out collisions, so disappearance or another lookup error does
		// not invalidate the walk or stop status.
		_, err := diskPaths.resolvePath(path, "", false)
		if _, collision := errors.AsType[*normalizedDiskPathCollision](err); collision {
			continue
		}
		result.Untracked = append(result.Untracked, path.normalized)
	}

	for path, indexedSignature := range indexed {
		if insideUnreadableDirectory(path, unreadable) {
			continue
		}
		// Use the spelling returned by the walk to distinguish a case-only
		// rename on case-insensitive filesystems. existingPath below still
		// resolves NFC-equivalent disk paths.
		if !diskPathSet[path] {
			result.Deleted = append(result.Deleted, path.normalized)
			continue
		}
		fullPath, err := diskPaths.existingPath(path)
		_, collision := errors.AsType[*normalizedDiskPathCollision](err)
		if os.IsNotExist(err) || collision {
			result.Deleted = append(result.Deleted, path.normalized)
			continue
		}
		if err != nil {
			return nil, err
		}
		info, err := disk.Stat(fullPath)
		if os.IsNotExist(err) {
			result.Deleted = append(result.Deleted, path.normalized)
			continue
		}
		if err != nil {
			return nil, err
		}
		// An asset symlink can refer to a directory as a terminal input.
		if !info.Mode().IsRegular() && !info.IsDir() {
			result.Deleted = append(result.Deleted, path.normalized)
			continue
		}
		if signatureOf(info) != indexedSignature {
			result.Modified = append(result.Modified, path.normalized)
		}
	}

	sort.Strings(result.Untracked)
	sort.Strings(result.Modified)
	sort.Strings(result.Deleted)
	return result, nil
}

func insideUnreadableDirectory(path logicalPath, unreadable map[string]bool) bool {
	for dir := range unreadable {
		if strings.HasPrefix(path.normalized, dir) {
			return true
		}
	}
	return false
}
