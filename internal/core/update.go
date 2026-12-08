package core

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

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
	return (ConfiguredIndexMutation{mutation: m}).Update(opts)
}

// Update uses the configuration validated under the writer lock.
func (configured ConfiguredIndexMutation) Update(opts UpdateOptions) (*UpdateResult, error) {
	m := configured.mutation
	db, err := openWriteIndexAt(m.dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	result := &UpdateResult{}
	plan := updateMutationPlan(m.vaultPath, func() (updateIndexWrite, error) {
		return prepareUpdateWithConfig(m.vaultPath, opts, db, result, nil, configured.loadConfig)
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
	indexedRewriteSnapshot
	path     string
	fullPath disk.Path
	spelling string
	aliases  []sharedIndexedRewrite
}

func prepareUpdate(vaultPath string, opts UpdateOptions, db *sql.DB, result *UpdateResult, saved *updateNoteSnapshot, locations ...Locations) (updateIndexWrite, error) {
	return prepareUpdateWithConfig(vaultPath, opts, db, result, saved, func() (Config, error) {
		return LoadConfig(vaultPath, locations...)
	})
}

func prepareUpdateWithConfig(vaultPath string, opts UpdateOptions, db *sql.DB, result *UpdateResult, saved *updateNoteSnapshot, loadConfig func() (Config, error)) (updateIndexWrite, error) {
	diskPaths := newReadVaultDiskPathResolver(vaultPath)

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
		fullPath disk.Path
		info     os.FileInfo
		snapshot *updateNoteSnapshot
		parsed   parseResult
		lines    int
	}
	var present []presentFile
	parentSpellings := make(updateParentSpellings)
	var selected map[logicalPath]indexedRewriteSnapshot
	if rm.nearest != nil && saved == nil {
		selected = make(map[logicalPath]indexedRewriteSnapshot, len(files))
	}
	var missing []indexedFile
	for _, file := range files {
		if saved != nil && file.path == logicalPathOf(saved.path) {
			parentSpellings.observe(rm, file.path, saved.spelling)
			present = append(present, presentFile{indexedFile: file, fullPath: saved.fullPath, info: saved.info, snapshot: saved})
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
		} else {
			info, err = disk.Stat(fullPath)
		}
		if os.IsNotExist(err) || (file.isAsset && err == nil && info == nil) {
			missing = append(missing, file)
			continue
		}
		if err != nil {
			return nil, err
		}

		if rm.nearest != nil {
			relative, err := registeredPathSpelling(vaultPath, file.path, fullPath)
			if err != nil {
				return nil, err
			}
			parentSpellings.observe(rm, file.path, relative)
		}
		if selected != nil {
			selected[file.path] = indexedRewriteSnapshot{info: info}
		}

		present = append(present, presentFile{
			indexedFile: file,
			fullPath:    fullPath,
			info:        info,
		})
	}

	rm.removeFiles(missing)
	parentSpellings.apply(rm)
	rm.rebuildBasenameToPath(nil)
	rm.rebuildAssetBasenameToPath()

	// Load config for meta normalization.
	cfg, err := loadConfig()
	if err != nil {
		return nil, err
	}

	for i := range present {
		file := &present[i]
		if file.isAsset {
			continue
		}
		var content []byte
		switch {
		case file.snapshot != nil:
			content = file.snapshot.content
		case selected != nil:
			var info os.FileInfo
			content, info, err = readRewriteFile(file.fullPath)
			if os.IsNotExist(err) || (info != nil && !sameFileVersion(file.info, info)) {
				return nil, &forwardRewriteConflict{path: string(file.fullPath), cause: err}
			}
			if err != nil {
				return nil, err
			}
		default:
			content, err = disk.ReadFile(file.fullPath)
			if err != nil {
				return nil, err
			}
		}
		if snapshot, ok := selected[file.path]; ok {
			snapshot.content = content
			selected[file.path] = snapshot
		}
		file.parsed = parseIndexNote(file.path, string(content), cfg.Meta.LinkKeys, rm.mode)
		if err := validateParsedLinks(file.path, file.parsed.Links, rm); err != nil {
			return nil, err
		}
		file.lines = countLines(string(content))
	}

	aliases, err := indexedRewriteAliases(diskPaths, rm, selected)
	if err != nil {
		return nil, err
	}
	if saved != nil {
		aliases = saved.aliases
	}
	for i := range aliases {
		alias := &aliases[i]
		if alias.isAsset || alias.content != nil {
			continue
		}
		content, info, err := readRewriteFile(alias.fullPath)
		if err != nil || !sameFileVersion(alias.info, info) {
			return nil, &forwardRewriteConflict{path: string(alias.fullPath), cause: err}
		}
		alias.content = content
	}

	return func(tx *sql.Tx) error {
		replayPoint("update-first-write")
		var change *nearestMutationChange
		if rm.nearest != nil {
			change = &nearestMutationChange{virtualTargets: make(map[int64]bool)}
			for _, file := range files {
				if !file.isAsset {
					change.sources = append(change.sources, file.id)
				}
			}
			for _, alias := range aliases {
				if !alias.isAsset {
					change.sources = append(change.sources, alias.id)
				}
			}
			for _, file := range missing {
				change.removed = append(change.removed, file.id)
			}
			if err := change.collectVirtualTargets(tx); err != nil {
				return err
			}
		}
		// Phase A: update disk-present files.
		for _, file := range present {
			if rm.nearest != nil {
				info, err := disk.Stat(file.fullPath)
				if err != nil || !sameFileVersion(file.info, info) {
					return &forwardRewriteConflict{path: string(file.fullPath), cause: err}
				}
			}
			signature := signatureOf(file.info)
			result.Updated = append(result.Updated, file.path.normalized)
			if file.isAsset {
				if _, err := tx.Exec("UPDATE nodes SET mtime_ns=?, size=? WHERE id=?", signature.mtimeNS, signature.size, file.id); err != nil {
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
			if _, err := tx.Exec("UPDATE nodes SET exists_flag=1, mtime_ns=?, size=?, lines=? WHERE id=?", signature.mtimeNS, signature.size, file.lines, file.id); err != nil {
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

		warnings, err := indexSharedRewrites(tx, cfg.Meta, rm, aliases, true)
		if err != nil {
			return err
		}
		result.Warnings = append(result.Warnings, warnings...)

		removed, err := removeIndexedFiles(tx, missing, rm, change)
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

type updateParentSpellings map[string]string

func (parents updateParentSpellings) observe(rm *resolveMaps, file logicalPath, spelling string) {
	if rm.nearest == nil {
		return
	}
	spelling = filepath.ToSlash(spelling)
	rm.setPathSpelling(file, spelling)
	logical, actual := strings.Split(file.normalized, "/"), strings.Split(spelling, "/")
	prefixEnd := 0
	for i, dir := range logical[:len(logical)-1] {
		prefixEnd += len(dir)
		parents[file.normalized[:prefixEnd]] = actual[i]
		prefixEnd++
	}
}

func (parents updateParentSpellings) apply(rm *resolveMaps) {
	if len(parents) == 0 {
		return
	}
	for _, ids := range []map[logicalPath]int64{rm.pathToID, rm.assetPathToID} {
		for file := range ids {
			root, _, isNested := strings.Cut(file.normalized, "/")
			if !isNested || parents[root] == "" {
				continue
			}
			logical := strings.Split(file.normalized, "/")
			actual := strings.Split(rm.nearest.originalPath(file), "/")
			if len(actual) != len(logical) {
				continue
			}
			prefixEnd := 0
			changed := false
			for i, dir := range logical[:len(logical)-1] {
				prefixEnd += len(dir)
				if observed := parents[file.normalized[:prefixEnd]]; observed != "" && observed != actual[i] {
					actual[i] = observed
					changed = true
				}
				prefixEnd++
			}
			if changed {
				rm.setPathSpelling(file, strings.Join(actual, "/"))
			}
		}
	}
}

func registeredPathSpelling(vaultPath string, registered logicalPath, fullPath disk.Path) (string, error) {
	relative, err := disk.Rel(disk.Path(vaultPath), fullPath)
	if err != nil {
		return "", err
	}
	if actual := logicalPathOf(relative); actual != registered {
		return "", fmt.Errorf("registered path %q now resolves to %q; run mdhop build --wikilink-mode nearest for the same vault and index before retrying", registered, actual)
	}
	return relative, nil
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
	mode, err := wikilinkModeFromIndex(db)
	if err != nil {
		return nil, err
	}
	var spellings map[logicalPath]string
	if mode.usesNearestBasename() {
		spellings, err = loadNearestPathSpellings(db)
		if err != nil {
			return nil, err
		}
	}
	rm := resolveMapsForMode(notes, assets, mode, spellings)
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
