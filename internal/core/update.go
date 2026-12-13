package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type UpdateOptions struct {
	Files []string
}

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
	return withIndexMutation(vaultPath, selectedLocations(locations), "", false,
		func(writer *IndexOperations) (*UpdateResult, error) { return writer.Update(opts) })
}

func (m *IndexOperations) Update(opts UpdateOptions) (*UpdateResult, error) {
	if err := m.session.Check(); err != nil {
		return nil, err
	}
	db, err := openWriteIndexAt(m.dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	result := &UpdateResult{}
	plan := updateMutationPlan(func() (updateIndexWrite, error) {
		return prepareUpdateWithConfig(m.vaultPath, opts, db, result, nil, m.loadConfig)
	})
	if err := executeMutation(m.session, db, plan); err != nil {
		return nil, err
	}
	return result, nil
}

type updateIndexWrite func(*indexdb.MutationTx) error

func updateMutationPlan(prepare func() (updateIndexWrite, error)) mutationPlanInput {
	var write updateIndexWrite
	return mutationPlanInput{
		op: "update",
		prepareIndex: func() error {
			var err error
			write, err = prepare()
			return err
		},
		writeIndex: func(tx *indexdb.MutationTx, _ map[int64]fileSignature) error {
			return write(tx)
		},
		beforeCommit: "update-commit",
	}
}

type updateNoteSnapshot struct {
	indexedRewriteSnapshot
	path       string
	fullPath   disk.Path
	spelling   string
	aliases    []sharedIndexedRewrite
	loadConfig func() (Config, error)
}

func prepareUpdate(vaultPath string, opts UpdateOptions, db *indexdb.MutationWriter, result *UpdateResult, saved *updateNoteSnapshot, locations ...Locations) (updateIndexWrite, error) {
	if saved != nil && saved.loadConfig != nil {
		return prepareUpdateWithConfig(vaultPath, opts, db, result, saved, saved.loadConfig)
	}
	return prepareUpdateWithConfig(vaultPath, opts, db, result, saved, func() (Config, error) {
		return LoadConfig(vaultPath, locations...)
	})
}

func prepareUpdateWithConfig(vaultPath string, opts UpdateOptions, db *indexdb.MutationWriter, result *UpdateResult, saved *updateNoteSnapshot, loadConfig func() (Config, error)) (updateIndexWrite, error) {
	diskPaths := newReadVaultDiskPathResolver(vaultPath)

	rm, err := buildMapsFromDB(db)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]bool)
	var files []indexedFile
	for _, f := range opts.Files {
		np := vaultpath.Normalize(f).String()
		if seen[np] {
			continue
		}
		seen[np] = true

		file, ok := rm.indexedFile(vaultpath.Normalize(np))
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
	var selected map[vaultpath.Path]indexedRewriteSnapshot
	if rm.mode.UsesNearestBasename() && saved == nil {
		selected = make(map[vaultpath.Path]indexedRewriteSnapshot, len(files))
	}
	var missing []indexedFile
	for _, file := range files {
		if saved != nil && file.path == vaultpath.Normalize(saved.path) {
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

		if rm.mode.UsesNearestBasename() {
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
			content, info, err = mutation.ReadRewriteFile(file.fullPath)
			if os.IsNotExist(err) || (info != nil && !sameFileVersion(file.info, info)) {
				return nil, mutation.NewForwardRewriteConflict(file.fullPath, err)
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
		file.parsed, err = parseValidatedIndexNote(file.path, string(content), cfg.Meta, rm)
		if err != nil {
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
		content, info, err := mutation.ReadRewriteFile(alias.fullPath)
		if err != nil || !sameFileVersion(alias.info, info) {
			return nil, mutation.NewForwardRewriteConflict(alias.fullPath, err)
		}
		alias.content = content
	}

	return func(tx *indexdb.MutationTx) error {
		replayPoint("update-first-write")
		var change *nearestMutationChange
		if rm.mode.UsesNearestBasename() {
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
			if rm.mode.UsesNearestBasename() {
				info, err := disk.Stat(file.fullPath)
				if err != nil || !sameFileVersion(file.info, info) {
					return mutation.NewForwardRewriteConflict(file.fullPath, err)
				}
			}
			signature := signatureOf(file.info)
			result.Updated = append(result.Updated, file.path.String())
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

			ws, err := insertMetaEntries(tx, file.id, file.path.String(), file.parsed.Meta, cfg.Meta)
			if err != nil {
				return err
			}
			result.Warnings = appendMetaWarnings(result.Warnings, file.path.String(), ws)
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

func (parents updateParentSpellings) observe(rm *resolveMaps, file vaultpath.Path, spelling string) {
	if !rm.mode.UsesNearestBasename() {
		return
	}
	spelling = filepath.ToSlash(spelling)
	rm.setPathSpelling(file, spelling)
	logical, actual := strings.Split(file.String(), "/"), strings.Split(spelling, "/")
	prefixEnd := 0
	for i, dir := range logical[:len(logical)-1] {
		prefixEnd += len(dir)
		parents[file.String()[:prefixEnd]] = actual[i]
		prefixEnd++
	}
}

func (parents updateParentSpellings) apply(rm *resolveMaps) {
	if len(parents) == 0 {
		return
	}
	for _, ids := range []map[vaultpath.Path]int64{rm.pathToID, rm.assetPathToID} {
		for file := range ids {
			root, _, isNested := strings.Cut(file.String(), "/")
			if !isNested || parents[root] == "" {
				continue
			}
			logical := strings.Split(file.String(), "/")
			actual := strings.Split(rm.originalPath(file), "/")
			if len(actual) != len(logical) {
				continue
			}
			prefixEnd := 0
			changed := false
			for i, dir := range logical[:len(logical)-1] {
				prefixEnd += len(dir)
				if observed := parents[file.String()[:prefixEnd]]; observed != "" && observed != actual[i] {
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

func registeredPathSpelling(vaultPath string, registered vaultpath.Path, fullPath disk.Path) (string, error) {
	relative, err := disk.Rel(diskPathFromOS(vaultPath), fullPath)
	if err != nil {
		return "", err
	}
	if actual := vaultpath.Normalize(relative); actual != registered {
		return "", diagnostic.Errorf("registered path %q now resolves to %q; run mdhop build --wikilink-mode nearest for the same vault and index before retrying", registered, actual)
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
func buildMapsFromDB(db indexdb.Querier) (*resolveMaps, error) {
	notes, noteIDs, err := existingNodes(db, linkmodel.NodeTypeNote)
	if err != nil {
		return nil, err
	}
	assets, assetIDs, err := existingNodes(db, linkmodel.NodeTypeAsset)
	if err != nil {
		return nil, err
	}
	mode, err := indexdb.WikilinkMode(db)
	if err != nil {
		return nil, err
	}
	var spellings map[vaultpath.Path]string
	if mode.UsesNearestBasename() {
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

func existingNodes(db indexdb.Querier, nodeType linkmodel.NodeType) (paths []vaultpath.Path, ids map[vaultpath.Path]int64, err error) {
	rows, err := db.Query("SELECT id, path FROM nodes WHERE type=? AND exists_flag=1", nodeType)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	ids = make(map[vaultpath.Path]int64)
	for rows.Next() {
		var id int64
		var path vaultpath.Path
		if err := rows.Scan(&id, &path); err != nil {
			return nil, nil, err
		}
		paths = append(paths, path)
		ids[path] = id
	}
	return paths, ids, rows.Err()
}
