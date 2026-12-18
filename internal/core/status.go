package core

import (
	"errors"
	"os"
	"sort"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type StatusResult struct {
	Untracked []string
	Modified  []string
	Deleted   []string
}

func Status(vaultPath string, locations ...Locations) (*StatusResult, error) {
	return (ConfiguredVault{vaultPath: vaultPath, locations: locations}).Status()
}

func (v ConfiguredVault) Status() (*StatusResult, error) {
	vaultPath, locations := v.vaultPath, v.locations
	indexFiles, err := resolveIndexFiles(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	tx, closeIndex, err := openReadIndexAt(indexFiles.dbPath.Disk())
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

	rows, err := tx.Query(`SELECT path, mtime_ns, size FROM nodes WHERE ` + indexdb.In("type", indexdb.NoteType+", "+indexdb.AssetType))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	indexed := make(map[vaultpath.Path]fileSignature)
	for rows.Next() {
		var path vaultpath.Path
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
		unreadable[vaultpath.Normalize(path).String()+"/"] = true
	}
	skipIndexFile := vaultPathFilter(indexFiles.matches)
	candidates := make(map[vaultpath.Path]linkmodel.NodeType)
	for _, kind := range []linkmodel.NodeType{linkmodel.NodeTypeNote, linkmodel.NodeTypeAsset} {
		paths, err := collectVaultFiles(vaultPath, kind, skipIndexFile, skipDirectory)
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			candidates[path] = kind
		}
	}

	result := &StatusResult{
		Untracked: make([]string, 0),
		Modified:  make([]string, 0),
		Deleted:   make([]string, 0),
	}
	diskPaths := newReadVaultDiskPathResolver(vaultPath)
	for path, kind := range candidates {
		if insideUnreadableDirectory(path, unreadable) {
			continue
		}
		indexedSignature, registered := indexed[path]
		if !registered && !pathMatchesFilters(path.String(), nil, cfg.Build.ExcludePaths) {
			continue
		}
		info, err := statStatusInput(diskPaths, path, kind)
		if !registered {
			if info != nil || err != nil {
				result.Untracked = append(result.Untracked, path.String())
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		if info == nil {
			continue
		}
		switch classifyVaultEntry(info.Mode()) {
		case regularEntry, directoryEntry:
		default:
			continue
		}
		delete(indexed, path)
		if signatureOf(info) != indexedSignature {
			result.Modified = append(result.Modified, path.String())
		}
	}
	for path := range indexed {
		if !insideUnreadableDirectory(path, unreadable) {
			result.Deleted = append(result.Deleted, path.String())
		}
	}

	sort.Strings(result.Untracked)
	sort.Strings(result.Modified)
	sort.Strings(result.Deleted)
	return result, nil
}

func statStatusInput(paths *vaultDiskPathResolver, path vaultpath.Path, kind linkmodel.NodeType) (os.FileInfo, error) {
	fullPath, err := paths.existingPath(path)
	if _, collision := errors.AsType[*normalizedDiskPathCollision](err); collision || os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	info, _, err := inspectIndexInput(fullPath, kind, true)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || info == nil || kind != linkmodel.NodeTypeNote {
		return info, err
	}
	file, err := disk.OpenNote(fullPath)
	if os.IsNotExist(err) || isNoteReadDenied(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return info, file.Close()
}

func insideUnreadableDirectory(path vaultpath.Path, unreadable map[string]bool) bool {
	for dir := range unreadable {
		if strings.HasPrefix(path.String(), dir) {
			return true
		}
	}
	return false
}
