package core

import (
	"database/sql"
	"fmt"
	"os"
)

// UpdateOptions controls which files to re-parse and update in the index.
type UpdateOptions struct {
	Files []string // vault-relative paths
}

// UpdateResult reports the outcome for each processed file.
type UpdateResult struct {
	Updated   []string // files whose content was re-parsed
	Deleted   []string // files completely removed (disk-absent, no references)
	Phantomed []string // files converted to phantom (disk-absent, has references)
	Warnings  []string // meta normalization warnings
}

// Update re-parses the specified files and updates the existing index DB in-place.
// Files that no longer exist on disk are treated like delete (phantom conversion
// or complete removal depending on incoming references).
func Update(vaultPath string, opts UpdateOptions, locations ...Locations) (*UpdateResult, error) {
	mutation, err := BeginIndexMutation(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	defer mutation.Close()
	return mutation.Update(opts)
}

// Update runs the operation while the mutation holds the selected index lock.
func (m *IndexMutation) Update(opts UpdateOptions) (*UpdateResult, error) {
	vaultPath, locations := m.vaultPath, m.locations
	db, err := openDBCheckedAt(m.dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return update(vaultPath, opts, db, locations...)
}

func update(vaultPath string, opts UpdateOptions, db *sql.DB, locations ...Locations) (*UpdateResult, error) {
	diskPaths := newVaultDiskPathResolver(vaultPath)

	rm, err := buildMapsFromDB(db)
	if err != nil {
		return nil, err
	}

	// Normalize and deduplicate input paths, collect node info for validation.
	type fileInfo struct {
		id   int64
		name string
		path string // normalized vault-relative path
	}
	seen := make(map[string]bool)
	var files []fileInfo
	for _, f := range opts.Files {
		np := NormalizePath(f)
		if seen[np] {
			continue
		}
		seen[np] = true

		id, ok := rm.pathToID[np]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrFileNotRegistered, f)
		}
		files = append(files, fileInfo{id: id, name: basename(np), path: np})
	}

	// Check disk existence for each file.
	type classifiedFile struct {
		fileInfo
		existsOnDisk bool
		diskMtime    int64
	}
	var classified []classifiedFile
	for _, fi := range files {
		fullPath, err := diskPaths.existingPath(fi.path)
		if os.IsNotExist(err) {
			classified = append(classified, classifiedFile{fileInfo: fi, existsOnDisk: false})
		} else if err != nil {
			return nil, err
		} else {
			info, err := os.Stat(fullPath)
			if err != nil {
				return nil, err
			}
			classified = append(classified, classifiedFile{
				fileInfo:     fi,
				existsOnDisk: true,
				diskMtime:    info.ModTime().Unix(),
			})
		}
	}

	// Inputs are registered and deduplicated above, so each missing note is
	// removed exactly once before resolving the surviving files' links.
	for _, cf := range classified {
		if !cf.existsOnDisk {
			rm.removeNote(cf.path)
		}
	}

	// Rebuild basenameToPath from adjusted basenameCounts.
	rm.rebuildBasenameToPath(nil)

	// Load config for meta normalization.
	cfg, err := LoadConfig(vaultPath, locations...)
	if err != nil {
		return nil, err
	}

	// Pre-mutation: read and validate disk-present files.
	type parsedFile struct {
		cf    classifiedFile
		lines int
		links []linkOccur
		meta  []FrontmatterEntry
	}
	var toUpdate []parsedFile
	for _, cf := range classified {
		if !cf.existsOnDisk {
			continue
		}
		fullPath, err := diskPaths.existingPath(cf.path)
		if err != nil {
			return nil, err
		}
		content, err := os.ReadFile(fullPath)
		if err != nil {
			return nil, err
		}
		pr := parseLinksWithLinkKeys(string(content), cfg.Meta.LinkKeys)
		links := pr.Links

		if err := validateParsedLinks(cf.path, links, rm); err != nil {
			return nil, err
		}

		toUpdate = append(toUpdate, parsedFile{cf: cf, lines: countLines(string(content)), links: links, meta: pr.Meta})
	}

	// Begin transaction.
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	result := &UpdateResult{}

	replayPoint("update-first-write")
	// Phase A: update disk-present files.
	for _, pf := range toUpdate {
		// Delete all outgoing edges.
		if _, err := tx.Exec("DELETE FROM edges WHERE source_id = ?", pf.cf.id); err != nil {
			return nil, err
		}

		// Delete existing meta entries.
		if err := deleteMetaByNode(tx, pf.cf.id); err != nil {
			return nil, err
		}

		// Update mtime, exists_flag and line count.
		if _, err := tx.Exec("UPDATE nodes SET exists_flag=1, mtime=?, lines=? WHERE id=?", pf.cf.diskMtime, pf.lines, pf.cf.id); err != nil {
			return nil, err
		}

		// Re-resolve links and create new edges.
		if err := indexParsedLinks(tx, pf.cf.id, pf.cf.path, pf.links, rm); err != nil {
			return nil, err
		}

		// Insert meta entries.
		ws, err := insertMetaEntries(tx, pf.cf.id, pf.cf.path, pf.meta, cfg.Meta)
		if err != nil {
			return nil, err
		}
		result.Warnings = append(result.Warnings, ws...)

		result.Updated = append(result.Updated, pf.cf.path)
	}

	// Phase B: handle disk-absent files (same logic as delete).
	for _, cf := range classified {
		if cf.existsOnDisk {
			continue
		}

		phantomized, err := removeOrPhantomize(tx, cf.id, cf.name)
		if err != nil {
			return nil, err
		}
		if phantomized {
			result.Phantomed = append(result.Phantomed, cf.path)
		} else {
			result.Deleted = append(result.Deleted, cf.path)
		}
	}

	replayPoint("update-after-write")
	// Orphan cleanup: remove tags/phantoms not referenced by any edge.
	if err := cleanupOrphanedNodes(tx); err != nil {
		return nil, err
	}

	if err := invalidateBuildState(tx); err != nil {
		return nil, err
	}
	replayPoint("update-commit")
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return result, nil
}

// buildMapsFromDB constructs in-memory resolveMaps from existing DB nodes,
// mirroring build's Pass 1 structure.
func buildMapsFromDB(db dbExecer) (*resolveMaps, error) {
	rm := &resolveMaps{
		pathToID:                make(map[string]int64),
		pathSet:                 make(map[string]string),
		basenameCounts:          make(map[string]int),
		basenameToPath:          make(map[string]string),
		rootBasenameToPath:      make(map[string]string),
		assetPathToID:           make(map[string]int64),
		assetPathSet:            make(map[string]string),
		assetBasenameCounts:     make(map[string]int),
		assetBasenameToPath:     make(map[string]string),
		assetRootBasenameToPath: make(map[string]string),
	}

	// Load notes.
	rows, err := db.Query("SELECT id, path FROM nodes WHERE type='note' AND exists_flag=1")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var id int64
		var path string
		if err := rows.Scan(&id, &path); err != nil {
			return nil, err
		}
		path = NormalizePath(path)
		rm.registerNote(path, id)
		rm.addNote(path)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Load assets.
	arows, err := db.Query("SELECT id, path FROM nodes WHERE type='asset' AND exists_flag=1")
	if err != nil {
		return nil, err
	}
	defer arows.Close()

	for arows.Next() {
		var id int64
		var path string
		if err := arows.Scan(&id, &path); err != nil {
			return nil, err
		}
		path = NormalizePath(path)
		rm.registerAsset(path, id)
		rm.addAsset(path)
	}
	if err := arows.Err(); err != nil {
		return nil, err
	}

	rm.rebuildBasenameToPath(nil)
	rm.rebuildAssetBasenameToPath()

	return rm, nil
}
