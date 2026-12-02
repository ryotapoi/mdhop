package core

import (
	"os"
	"sort"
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
	indexFiles, err := resolveIndexFiles(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	tx, closeIndex, err := openReadIndexAt(indexFiles.dbPath)
	if err != nil {
		return nil, err
	}
	defer closeIndex()

	cfg, err := LoadConfig(vaultPath, locations...)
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

	indexed := make(map[string]fileSignature)
	for rows.Next() {
		var path string
		var signature fileSignature
		if err := rows.Scan(&path, &signature.mtimeNS, &signature.size); err != nil {
			return nil, err
		}
		indexed[NormalizePath(path)] = signature
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	closeIndex()

	replayPoint("status-before-scan")
	noteFiles, err := collectMarkdownFiles(vaultPath, indexFiles.matches)
	if err != nil {
		return nil, err
	}
	assetFiles, err := collectAssetFiles(vaultPath, indexFiles.matches)
	if err != nil {
		return nil, err
	}
	allDiskFiles := append(noteFiles, assetFiles...)
	diskFiles := append(filterBuildExcludes(noteFiles, cfg.Build.ExcludePaths), filterBuildExcludes(assetFiles, cfg.Build.ExcludePaths)...)
	diskPathSet := make(map[string]bool, len(allDiskFiles))
	for _, path := range allDiskFiles {
		diskPathSet[path] = true
	}

	result := &StatusResult{
		Untracked: make([]string, 0),
		Modified:  make([]string, 0),
		Deleted:   make([]string, 0),
	}
	for _, path := range diskFiles {
		if _, ok := indexed[path]; !ok {
			result.Untracked = append(result.Untracked, path)
		}
	}

	diskPaths := newVaultDiskPathResolver(vaultPath)
	for path, indexedSignature := range indexed {
		// Use the spelling returned by the walk to distinguish a case-only
		// rename on case-insensitive filesystems. existingPath below still
		// resolves NFC-equivalent disk paths.
		if !diskPathSet[path] {
			result.Deleted = append(result.Deleted, path)
			continue
		}
		fullPath, err := diskPaths.existingPath(path)
		if os.IsNotExist(err) {
			result.Deleted = append(result.Deleted, path)
			continue
		}
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(fullPath)
		if os.IsNotExist(err) {
			result.Deleted = append(result.Deleted, path)
			continue
		}
		if err != nil {
			return nil, err
		}
		// The walk omits ordinary directories, but keeps directory symlinks
		// as terminal inputs. Stat follows the target as build does.
		if !info.Mode().IsRegular() && !info.IsDir() {
			result.Deleted = append(result.Deleted, path)
			continue
		}
		if signatureOf(info) != indexedSignature {
			result.Modified = append(result.Modified, path)
		}
	}

	sort.Strings(result.Untracked)
	sort.Strings(result.Modified)
	sort.Strings(result.Deleted)
	return result, nil
}
