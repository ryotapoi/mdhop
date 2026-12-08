package core

import (
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
)

// AddOptions controls which files to add to the index.
type AddOptions struct {
	Files            []string
	AutoDisambiguate bool
}

// RewrittenLink records a single link rewrite performed by auto-disambiguate.
type RewrittenLink struct {
	File    string
	OldLink string
	NewLink string
}

// AddResult reports the outcome of the add operation.
type AddResult struct {
	Added      []string        // files added as new notes
	Promoted   []string        // phantom nodes promoted to notes
	Rewritten  []RewrittenLink // links rewritten by auto-disambiguate
	Warnings   []MetaWarning
	Retargeted []RetargetedLink
}

// Add inserts new Markdown notes into the existing index DB.
func Add(vaultPath string, opts AddOptions, locations ...Locations) (*AddResult, error) {
	mutation, err := BeginIndexWrite(vaultPath, IndexWritePolicy{}, locations...)
	if err != nil {
		return nil, err
	}
	defer mutation.Close()
	return mutation.Add(opts)
}

// Add runs the operation while the mutation holds the selected index lock.
func (m *IndexMutation) Add(opts AddOptions) (*AddResult, error) {
	return (ConfiguredIndexMutation{mutation: m}).Add(opts)
}

// Add uses the configuration validated under the writer lock.
func (configured ConfiguredIndexMutation) Add(opts AddOptions) (*AddResult, error) {
	m := configured.mutation
	db, err := openWriteIndexAt(m.dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	plan, err := prepareAdd(db, m.vaultPath, opts, m.indexFiles, configured.loadConfig)
	if err != nil {
		return nil, err
	}

	if err := plan.execute(db); err != nil {
		return nil, err
	}
	return &plan.result, nil
}

type preparedAdd struct {
	mutationPlan
	result AddResult
}

func prepareAdd(db *sql.DB, vaultPath string, opts AddOptions, indexFiles *indexFileMatcher, loadConfig func() (Config, error)) (*preparedAdd, error) {
	cfg, err := loadConfig()
	if err != nil {
		return nil, err
	}
	diskPaths := newReadVaultDiskPathResolver(vaultPath)

	// Normalize and deduplicate input paths.
	type addFile struct {
		path      logicalPath
		signature fileSignature
	}
	seen := make(map[logicalPath]bool)
	var files []addFile
	for _, f := range opts.Files {
		np := logicalPathOf(f)
		if np.normalized == ".." || strings.HasPrefix(np.normalized, "../") {
			return nil, fmt.Errorf("path escapes vault: %s", f)
		}
		if err := indexFiles.reject(np, diskPaths); err != nil {
			return nil, err
		}
		if !strings.HasSuffix(strings.ToLower(np.normalized), ".md") {
			return nil, fmt.Errorf("add requires a Markdown note (.md): %s", np)
		}
		if seen[np] {
			continue
		}
		seen[np] = true
		files = append(files, addFile{path: np})
	}

	// Build maps from DB. The maps normalize
	// existing DB paths, so they also catch pre-v0.12 NFD index rows.
	rm, err := buildMapsFromDB(db)
	if err != nil {
		return nil, err
	}
	var beforePaths *resolveMaps
	if rm.nearest == nil {
		beforePaths = rm.snapshotPathLookups()
	}

	// Check that no file is already registered.
	for _, f := range files {
		if _, ok := rm.pathToID[f.path]; ok {
			return nil, fmt.Errorf("%w: %s", ErrFileAlreadyRegistered, f.path)
		}
	}

	// Check disk existence.
	registeredEntries := make(map[logicalPath]bool, len(rm.pathToID))
	for path := range rm.pathToID {
		fullPath, err := diskPaths.existingPath(path)
		if os.IsNotExist(err) {
			continue // A stale registration has no disk entry to compare.
		}
		if err != nil {
			return nil, err
		}
		entryPath, err := disk.Rel(disk.Path(vaultPath), fullPath)
		if err != nil {
			return nil, err
		}
		registeredEntries[logicalPathOf(entryPath)] = true
	}
	for i := range files {
		fullPath, err := diskPaths.existingPath(files[i].path)
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s", ErrFileNotFound, files[i].path)
		}
		if err != nil {
			return nil, err
		}
		info, err := disk.Stat(fullPath)
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s", ErrFileNotFound, files[i].path)
		}
		if err != nil {
			return nil, err
		}
		entryPath, err := disk.Rel(disk.Path(vaultPath), fullPath)
		if err != nil {
			return nil, err
		}
		if err := indexFiles.rejectDBEntry(files[i].path, fullPath); err != nil {
			return nil, err
		}
		logicalEntry := logicalPathOf(entryPath)
		if registeredEntries[logicalEntry] {
			return nil, fmt.Errorf("%w: %s", ErrFileAlreadyRegistered, files[i].path)
		}
		registeredEntries[logicalEntry] = true
		files[i].signature = signatureOf(info)
		if rm.nearest != nil {
			files[i].path = logicalEntry
			rm.setPathSpelling(logicalEntry, entryPath)
		}
	}

	oldBasenameCounts := make(map[string]int, len(files))
	for _, f := range files {
		key := basenameKey(f.path.normalized)
		oldBasenameCounts[key] = rm.basenameCounts[key]
	}
	// addNote changes basenameCounts but not basenameToPath; rebuilding below replaces the map.
	oldBasenameToPath := rm.basenameToPath

	// Adjust maps for post-add state.
	for _, f := range files {
		rm.addNote(f.path)
	}

	var allRewrites []rewriteEntry

	if rm.nearest == nil {
		for _, bk := range slices.Sorted(maps.Keys(oldBasenameCounts)) {
			if rm.basenameCounts[bk] <= 1 {
				continue
			}
			oldCount := oldBasenameCounts[bk]
			if oldCount >= 2 {
				continue // already ambiguous before add
			}

			// Find the target node that existing basename links pointed to.
			var targetID int64
			var isPatternA bool
			if oldCount == 1 {
				// Pattern A: existing unique note becomes ambiguous.
				oldTarget := oldBasenameToPath[bk]
				if isRootFile(oldTarget.normalized) {
					continue // Root-priority: [[A]] still resolves to root A.md → no ambiguity.
				}
				targetID = rm.pathToID[oldTarget]
				isPatternA = true
			} else {
				// Pattern B: phantom (oldCount == 0, adding 2+ files with same basename).
				// No existing note shares bk, so a root entry here is a new file and wins root priority.
				if _, ok := rm.rootBasenameToPath[bk]; ok {
					continue
				}
				pk := phantomKey(bk)
				err := db.QueryRow("SELECT id FROM nodes WHERE node_key = ?", pk).Scan(&targetID)
				if errors.Is(err, sql.ErrNoRows) {
					continue // no phantom, so no existing basename links
				}
				if err != nil {
					return nil, err
				}
			}

			basenameEdges, err := queryBasenameEdgesTo(db, targetID)
			if err != nil {
				return nil, err
			}

			if len(basenameEdges) == 0 {
				continue
			}

			if isPatternA && opts.AutoDisambiguate {
				// Compute new raw links for each edge.
				oldTarget := oldBasenameToPath[bk]
				for i := range basenameEdges {
					re := &basenameEdges[i]
					re.newRawLink = rewriteRawLink(re.rawLink, re.wikiSyntax, re.linkType, oldTarget.normalized, rm.mode, rm, re.inTable)
				}
				allRewrites = append(allRewrites, basenameEdges...)
			} else {
				// Pattern B or auto-disambiguate not enabled → error.
				if isPatternA {
					return nil, fmt.Errorf("%w: %s", ErrAddingMakesAmbiguous, basename(oldBasenameToPath[bk].normalized))
				}
				return nil, fmt.Errorf("%w: %s", ErrAddingMakesAmbiguous, bk)
			}
		}
	}

	// Stale check for source files that need rewriting.
	if err := checkRewriteSourcesFresh(db, diskPaths, allRewrites); err != nil {
		return nil, err
	}

	// Rebuild basenameToPath (includes both existing and new files).
	extraPaths := make([]logicalPath, len(files))
	for i, f := range files {
		extraPaths[i] = f.path
	}
	rm.rebuildBasenameToPath(extraPaths)

	// Existing frontmatter_path values and reference definitions must keep resolving to the same
	// target after the add (they cannot be rewritten).
	if err := validateFrontmatterPathEdges(db, rm, nil, nil); err != nil {
		return nil, err
	}

	// Parse all new files and check for ambiguous links.
	type parsedFile struct {
		file  addFile
		lines int
		links []linkOccur
		meta  []FrontmatterEntry
	}
	var parsed []parsedFile
	for _, f := range files {
		fullPath, err := diskPaths.existingPath(f.path)
		if err != nil {
			return nil, err
		}
		content, err := disk.ReadFile(fullPath)
		if err != nil {
			return nil, err
		}
		pr := parseIndexNote(f.path, string(content), cfg.Meta.LinkKeys, rm.mode)
		links := pr.Links

		if err := validateParsedLinks(f.path, links, rm); err != nil {
			return nil, err
		}

		parsed = append(parsed, parsedFile{file: f, lines: countLines(string(content)), links: links, meta: pr.Meta})
	}

	preparedRewrites, err := prepareFileRewrites(diskPaths, allRewrites, rm.mode, nil)
	if err != nil {
		return nil, err
	}
	if err := prepareReindexedRewrites(db, cfg.Meta.LinkKeys, preparedRewrites, rm, nil); err != nil {
		return nil, err
	}
	plan := &preparedAdd{}
	plan.mutationPlan = mutationPlan{
		op: "add", dbPath: indexFiles.dbPath, vaultPath: vaultPath, args: opts,
		rewrites: plannedFileRewrites(preparedRewrites),
		writeIndex: func(tx *sql.Tx, newSignatures map[int64]fileSignature) error {
			// Insert all note nodes.
			for _, pf := range parsed {
				name := basename(pf.file.path.normalized)
				id, err := upsertNote(tx, pf.file.path.normalized, name, pf.file.signature, pf.lines)
				if err != nil {
					return err
				}
				rm.registerNote(pf.file.path, id)
				plan.result.Added = append(plan.result.Added, pf.file.path.normalized)
			}

			if rm.nearest == nil {
				changed, err := refreshStrictMarkdownPaths(tx, rm, beforePaths)
				if err != nil {
					return err
				}
				// Resolve phantom edges after all notes are registered, so basename root
				// priority and explicit paths can select different same-name candidates.
				for _, pf := range parsed {
					promoted, err := promotePhantom(tx, basename(pf.file.path.normalized), rm.pathToID[pf.file.path], pf.file.path.normalized, rm)
					if err != nil {
						return err
					}
					if !promoted && !changed.promoted[rm.pathToID[pf.file.path]] {
						continue
					}
					plan.result.Promoted = append(plan.result.Promoted, pf.file.path.normalized)
				}
			}

			// Resolve links and create edges.
			for _, pf := range parsed {
				sourceID := rm.pathToID[pf.file.path]
				if err := indexParsedLinks(tx, sourceID, pf.file.path, pf.links, rm); err != nil {
					return err
				}

				// Insert meta entries.
				ws, err := insertMetaEntries(tx, rm.pathToID[pf.file.path], pf.file.path.normalized, pf.meta, cfg.Meta)
				if err != nil {
					return err
				}
				plan.result.Warnings = appendMetaWarnings(plan.result.Warnings, pf.file.path.normalized, ws)
			}

			// Reindex the rewritten notes.
			if len(allRewrites) > 0 {
				rewritten, err := indexExternalRewrites(tx, cfg.Meta, rm, preparedRewrites, allRewrites, newSignatures)
				if err != nil {
					return err
				}
				plan.result.Rewritten = append(plan.result.Rewritten, rewritten...)
			}

			if rm.nearest != nil {
				change := nearestMutationChange{added: extraPaths, virtualTargets: make(map[int64]bool)}
				for _, path := range change.added {
					change.sources = append(change.sources, rm.pathToID[path])
				}
				changed, err := refreshNearestTargets(tx, rm, &change)
				if err != nil {
					return err
				}
				for _, pf := range parsed {
					if changed.promoted[rm.pathToID[pf.file.path]] {
						plan.result.Promoted = append(plan.result.Promoted, pf.file.path.normalized)
					}
				}
			}

			// Orphan cleanup.
			if err := cleanupOrphanedNodes(tx); err != nil {
				return err
			}
			return nil
		},
	}
	return plan, nil
}
