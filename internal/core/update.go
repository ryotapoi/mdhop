package core

import (
	"database/sql"
	"fmt"
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
)

// UpdateOptions controls which registered files to update in the index.
type UpdateOptions struct {
	Files []string // vault-relative paths
}

// UpdateResult reports the outcome for each processed file.
type UpdateResult struct {
	Updated   []string // disk-present files whose index entries were refreshed
	Deleted   []string // files completely removed (disk-absent, no references)
	Phantomed []string // files converted to phantom (disk-absent, has references)
	Warnings  []MetaWarning
}

// Update re-parses notes and refreshes asset signatures in the existing index DB.
// Files that no longer exist on disk are treated like delete (phantom conversion
// or complete removal depending on incoming references).
func Update(vaultPath string, opts UpdateOptions, locations ...Locations) (*UpdateResult, error) {
	mutation, err := BeginIndexWrite(vaultPath, IndexWritePolicy{}, locations...)
	if err != nil {
		return nil, err
	}
	defer mutation.Close()
	return mutation.Update(opts)
}

// Update runs the operation while the mutation holds the selected index lock.
func (m *IndexMutation) Update(opts UpdateOptions) (*UpdateResult, error) {
	db, err := openStrictIndexAt(m.dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	result := &UpdateResult{}
	plan := updateMutationPlan(m.vaultPath, func() (updateIndexWrite, error) {
		return prepareUpdate(m.vaultPath, opts, db, result, nil, m.locations...)
	})
	if err := plan.execute(db); err != nil {
		return nil, err
	}
	return result, nil
}

type updateIndexWrite func(*sql.Tx) error

func updateMutationPlan(vaultPath string, prepare func() (updateIndexWrite, error)) mutationPlan {
	var write updateIndexWrite
	return mutationPlan{
		vaultPath: vaultPath,
		prepareIndex: func() error {
			var err error
			write, err = prepare()
			return err
		},
		writeIndex: func(tx *sql.Tx, _ map[int64]fileSignature) error {
			return write(tx)
		},
		beforeCommit: "update-commit",
	}
}

type updateNoteSnapshot struct {
	path      string
	content   []byte
	signature fileSignature
}

func prepareUpdate(vaultPath string, opts UpdateOptions, db *sql.DB, result *UpdateResult, saved *updateNoteSnapshot, locations ...Locations) (updateIndexWrite, error) {
	diskPaths := newVaultDiskPathResolver(vaultPath)

	rm, err := buildMapsFromDB(db)
	if err != nil {
		return nil, err
	}

	// Normalize and deduplicate input paths, then look up registered files.
	seen := make(map[string]bool)
	var files []indexedFile
	for _, f := range opts.Files {
		np := NormalizePath(f)
		if seen[np] {
			continue
		}
		seen[np] = true

		file, ok := rm.indexedFile(logicalPathOf(np))
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrFileNotRegistered, f)
		}
		files = append(files, file)
	}

	type presentFile struct {
		indexedFile
		fullPath  disk.Path
		signature fileSignature
		snapshot  *updateNoteSnapshot
		parsed    parseResult
		lines     int
	}
	var present []presentFile
	var missing []indexedFile
	for _, file := range files {
		if saved != nil && file.path == logicalPathOf(saved.path) {
			present = append(present, presentFile{indexedFile: file, signature: saved.signature, snapshot: saved})
			continue
		}
		fullPath, err := diskPaths.existingPath(file.path)
		if os.IsNotExist(err) {
			missing = append(missing, file)
			continue
		}
		if err != nil {
			return nil, err
		}

		var info os.FileInfo
		if file.isAsset {
			info, err = statUpdateAsset(fullPath)
			if os.IsNotExist(err) || (err == nil && info == nil) {
				missing = append(missing, file)
				continue
			}
		} else {
			info, err = disk.Stat(fullPath)
		}
		if err != nil {
			return nil, err
		}

		present = append(present, presentFile{
			indexedFile: file,
			fullPath:    fullPath,
			signature:   signatureOf(info),
		})
	}

	for _, file := range missing {
		if file.isAsset {
			rm.removeAsset(file.path)
		} else {
			rm.removeNote(file.path)
		}
	}
	rm.rebuildBasenameToPath(nil)
	rm.rebuildAssetBasenameToPath()

	// Load config for meta normalization.
	cfg, err := LoadConfig(vaultPath, locations...)
	if err != nil {
		return nil, err
	}

	for i := range present {
		file := &present[i]
		if file.isAsset {
			continue
		}
		var content []byte
		if file.snapshot != nil {
			content = file.snapshot.content
		} else {
			content, err = disk.ReadFile(file.fullPath)
			if err != nil {
				return nil, err
			}
		}
		file.parsed = parseIndexNote(file.path, string(content), cfg.Meta.LinkKeys)
		if err := validateParsedLinks(file.path, file.parsed.Links, rm); err != nil {
			return nil, err
		}
		file.lines = countLines(string(content))
	}

	return func(tx *sql.Tx) error {
		replayPoint("update-first-write")
		// Phase A: update disk-present files.
		for _, file := range present {
			result.Updated = append(result.Updated, file.path.normalized)
			if file.isAsset {
				if _, err := tx.Exec("UPDATE nodes SET mtime_ns=?, size=? WHERE id=?", file.signature.mtimeNS, file.signature.size, file.id); err != nil {
					return err
				}
				continue
			}

			if _, err := tx.Exec("DELETE FROM edges WHERE source_id = ?", file.id); err != nil {
				return err
			}
			if err := deleteMetaByNode(tx, file.id); err != nil {
				return err
			}
			if _, err := tx.Exec("UPDATE nodes SET exists_flag=1, mtime_ns=?, size=?, lines=? WHERE id=?", file.signature.mtimeNS, file.signature.size, file.lines, file.id); err != nil {
				return err
			}
			if err := indexParsedLinks(tx, file.id, file.path, file.parsed.Links, rm); err != nil {
				return err
			}

			ws, err := insertMetaEntries(tx, file.id, file.path.normalized, file.parsed.Meta, cfg.Meta)
			if err != nil {
				return err
			}
			result.Warnings = appendMetaWarnings(result.Warnings, file.path.normalized, ws)
		}

		removed, err := removeIndexedFiles(tx, missing)
		if err != nil {
			return err
		}
		result.Deleted = removed.Deleted
		result.Phantomed = removed.Phantomed

		replayPoint("update-after-write")
		// Orphan cleanup: remove tags/phantoms not referenced by any edge.
		if err := cleanupOrphanedNodes(tx); err != nil {
			return err
		}
		return nil
	}, nil
}

func statUpdateAsset(path disk.Path) (os.FileInfo, error) {
	entry, err := disk.Lstat(path)
	if err != nil {
		return nil, err
	}
	if entry.Mode().IsRegular() {
		return entry, nil
	}
	if entry.Mode()&os.ModeSymlink != 0 {
		target, err := disk.Stat(path)
		if err != nil {
			return nil, err
		}
		if target.Mode().IsRegular() || target.IsDir() {
			return target, nil
		}
	}
	return nil, nil
}

// buildMapsFromDB constructs in-memory resolveMaps from existing DB nodes,
// mirroring build's Pass 1 structure.
func buildMapsFromDB(db dbExecer) (*resolveMaps, error) {
	notes, noteIDs, err := existingNodes(db, NodeTypeNote)
	if err != nil {
		return nil, err
	}
	assets, assetIDs, err := existingNodes(db, NodeTypeAsset)
	if err != nil {
		return nil, err
	}
	rm := newResolveMaps(notes, assets)
	rm.pathToID = noteIDs
	rm.assetPathToID = assetIDs
	return rm, nil
}

func existingNodes(db dbExecer, nodeType NodeType) (paths []logicalPath, ids map[logicalPath]int64, err error) {
	rows, err := db.Query("SELECT id, path FROM nodes WHERE type=? AND exists_flag=1", nodeType)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	ids = make(map[logicalPath]int64)
	for rows.Next() {
		var id int64
		var path logicalPath
		if err := rows.Scan(&id, &path); err != nil {
			return nil, nil, err
		}
		paths = append(paths, path)
		ids[path] = id
	}
	return paths, ids, rows.Err()
}
