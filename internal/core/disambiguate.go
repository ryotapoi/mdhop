package core

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
)

// DisambiguateOptions controls which basename links to rewrite.
type DisambiguateOptions struct {
	Name   string   // basename to disambiguate (required)
	Target string   // target file path (required if multiple candidates)
	Files  []string // limit rewriting to these source files
}

// DisambiguateResult reports the outcome of the disambiguate operation.
type DisambiguateResult struct {
	Rewritten []RewrittenLink
}

// Disambiguate rewrites basename links to full paths for the given basename.
func Disambiguate(vaultPath string, opts DisambiguateOptions, locations ...Locations) (*DisambiguateResult, error) {
	mutation, err := BeginIndexWrite(vaultPath, IndexWritePolicy{}, locations...)
	if err != nil {
		return nil, err
	}
	defer mutation.Close()
	return mutation.Disambiguate(opts)
}

// Disambiguate runs the operation while the mutation holds the selected index lock.
func (m *IndexMutation) Disambiguate(opts DisambiguateOptions) (*DisambiguateResult, error) {
	return (ConfiguredIndexMutation{mutation: m}).Disambiguate(opts)
}

// Disambiguate uses the configuration validated under the writer lock.
func (configured ConfiguredIndexMutation) Disambiguate(opts DisambiguateOptions) (*DisambiguateResult, error) {
	m := configured.mutation
	vaultPath, dbPath := m.vaultPath, m.dbPath
	db, err := openWriteIndexAt(dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	cfg, err := configured.loadConfig()
	if err != nil {
		return nil, err
	}

	rm, err := buildMapsFromDB(db)
	if err != nil {
		return nil, err
	}

	nameKey := noteNameKey(opts.Name)
	var target logicalPath
	if rm.mode.recognizesWikilinks() {
		var candidates []string
		for path := range rm.pathToID {
			if basenameKey(path.normalized) == nameKey {
				candidates = append(candidates, path.normalized)
			}
		}
		slices.Sort(candidates)
		targetPath, err := resolveDisambiguateTarget(opts.Name, candidates, opts.Target)
		if err != nil {
			return nil, err
		}
		target = logicalPathOf(targetPath)
	}

	fileScope := make(map[logicalPath]bool)
	var sourceIDs []int64
	for _, f := range opts.Files {
		path := logicalPathOf(f)
		id, ok := rm.pathToID[path]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrFileNotRegistered, path)
		}
		if !fileScope[path] {
			fileScope[path] = true
			sourceIDs = append(sourceIDs, id)
		}
	}

	if !rm.mode.recognizesWikilinks() {
		return &DisambiguateResult{}, nil
	}

	nearest := rm.nearest != nil
	retarget := nearest && len(sourceIDs) > 0
	var basenameEdges []rewriteEntry
	if retarget {
		for _, id := range sourceIDs {
			edges, err := queryBasenameEdges(db, "e.source_id", id)
			if err != nil {
				return nil, err
			}
			basenameEdges = append(basenameEdges, edges...)
		}
	} else {
		basenameEdges, err = queryBasenameEdgesTo(db, rm.pathToID[target])
		if err != nil {
			return nil, err
		}
	}
	var rewrites []rewriteEntry
	for _, re := range basenameEdges {
		if retarget {
			if disambiguateLinkName(re) != nameKey {
				continue
			}
		} else if re.sourcePath == target || len(fileScope) > 0 && !fileScope[re.sourcePath] {
			continue
		}
		if nearest {
			pinned, err := pinDisambiguateLink(rm, target, re)
			if err != nil {
				return nil, err
			}
			re.newRawLink = pinned
			re.newTargetPath = target
		} else {
			re.newRawLink = rewriteRawLink(re.rawLink, re.wikiSyntax, re.linkType, target.normalized, rm.mode, rm, re.inTable)
		}
		if re.newRawLink == re.rawLink {
			continue
		}
		rewrites = append(rewrites, re)
	}

	// No rewrites needed.
	if len(rewrites) == 0 {
		return &DisambiguateResult{}, nil
	}

	// Stale check on source files.
	diskPaths := newVaultDiskPathResolver(vaultPath)
	if err := checkRewriteSourcesFresh(db, diskPaths, rewrites); err != nil {
		return nil, err
	}

	preparedRewrites, err := prepareFileRewrites(diskPaths, rewrites, rm.mode, nil)
	if err != nil {
		return nil, err
	}
	if err := prepareReindexedRewrites(db, cfg.Meta.LinkKeys, preparedRewrites, rm, nil); err != nil {
		return nil, err
	}
	result := &DisambiguateResult{}
	plan := mutationPlan{
		op: "disambiguate", dbPath: dbPath, vaultPath: vaultPath, args: opts,
		rewrites: plannedFileRewrites(preparedRewrites),
		writeIndex: func(tx *sql.Tx, newSignatures map[int64]fileSignature) error {
			var written map[logicalPath]indexedRewriteSnapshot
			if nearest {
				written = make(map[logicalPath]indexedRewriteSnapshot, len(preparedRewrites))
				for _, file := range preparedRewrites {
					info, err := disk.Stat(file.fullPath)
					if err != nil {
						return err
					}
					newSignatures[file.entries[0].sourceID] = signatureOf(info)
					written[file.path] = indexedRewriteSnapshot{info: info, content: file.candidate}
				}
			}
			rewritten, err := indexExternalRewrites(tx, cfg.Meta, rm, preparedRewrites, rewrites, newSignatures)
			if err != nil {
				return err
			}
			result.Rewritten = append(result.Rewritten, rewritten...)
			if nearest {
				aliases, err := indexedRewriteAliases(newReadVaultDiskPathResolver(vaultPath), rm, written)
				if err != nil {
					return err
				}
				if _, err := indexSharedRewrites(tx, cfg.Meta, rm, aliases, false); err != nil {
					return err
				}
				if err := refreshNearestIndex(tx, rm); err != nil {
					return err
				}
				return cleanupOrphanedNodes(tx)
			}
			return nil
		},
	}
	if err := plan.execute(db); err != nil {
		return nil, err
	}

	return result, nil
}

// noteNameKey strips only the Markdown suffix; other dots belong to the note name.
func noteNameKey(name string) string {
	return strings.TrimSuffix(matchKey(name), ".md")
}

func disambiguateLinkName(re rewriteEntry) string {
	parts := splitWikilinkParts(re.rawLink, re.wikiSyntax, re.inTable)
	return noteNameKey(parts.target)
}

// queryBasenameEdgesTo returns the rewritable basename links that point to targetID
// from existing source notes.
func queryBasenameEdgesTo(db *sql.DB, targetID int64) ([]rewriteEntry, error) {
	return queryBasenameEdges(db, "e.target_id", targetID)
}

func queryBasenameEdges(db *sql.DB, idColumn string, nodeID int64) ([]rewriteEntry, error) {
	rewriteLinkTypeSQL, rewriteLinkTypeArgs := linkTypeSQLIn("e.link_type", rewriteLinkTypes)
	rows, err := db.Query(fmt.Sprintf(
		`SELECT e.id, e.raw_link, e.wiki_syntax, e.link_type, e.line_start, sn.path, sn.id, e.in_table
		 FROM edges e JOIN nodes sn ON sn.id = e.source_id AND sn.exists_flag = 1
		 WHERE %s = ? AND %s`, idColumn, rewriteLinkTypeSQL),
		append([]any{nodeID}, rewriteLinkTypeArgs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var edges []rewriteEntry
	for rows.Next() {
		var re rewriteEntry
		if err := rows.Scan(&re.edgeID, &re.rawLink, &re.wikiSyntax, &re.linkType, &re.lineStart, &re.sourcePath, &re.sourceID, &re.inTable); err != nil {
			return nil, err
		}
		if isBasenameRawLink(re.rawLink, re.wikiSyntax, re.linkType, re.inTable) {
			edges = append(edges, re)
		}
	}
	return edges, rows.Err()
}

func pinDisambiguateLink(rm *resolveMaps, target logicalPath, re rewriteEntry) (string, error) {
	for _, path := range []string{buildRewritePath(target.normalized), target.normalized, target.normalized + ".md"} {
		if isRootFile(path) {
			path = "/" + path
		}
		raw := rewriteWikilinkPath(re.rawLink, re.wikiSyntax, re.linkType, path, re.inTable)
		if raw == "" {
			continue
		}
		syntax := rewrittenWikilinkSyntax(re.rawLink, re.wikiSyntax, raw, re.inTable)
		link, ok := wikilinkOccurrence(raw, syntax, re.lineStart, re.inTable)
		if !ok || link.isBasename || link.target == "" {
			continue
		}
		resolved, _, err := resolveLinkWithBackend(re.sourcePath, link, dryLinkResolver{rm: rm})
		if err == nil && resolved == target {
			return raw, nil
		}
	}
	return "", diagnostic.Errorf("cannot pin wikilink %q in %s to %s", re.rawLink, re.sourcePath, target)
}

// resolveDisambiguateTarget picks the target path from candidates.
// If target is specified, it normalizes and matches against candidates.
// If target is empty and there is exactly one candidate, it auto-selects.
// Otherwise it returns an error listing candidates.
func resolveDisambiguateTarget(name string, candidates []string, target string) (string, error) {
	if len(candidates) == 0 {
		return "", fmt.Errorf("no note found with basename: %s", name)
	}
	if target != "" {
		normalized := NormalizePath(target)
		normalizedMd := normalized
		if !strings.HasSuffix(strings.ToLower(normalized), ".md") {
			normalizedMd = normalized + ".md"
		}
		for _, c := range candidates {
			if c == normalized || c == normalizedMd {
				return c, nil
			}
		}
		return "", fmt.Errorf("target not found among candidates: %s", target)
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	return "", fmt.Errorf("multiple candidates for basename %s, --target is required: %s",
		name, strings.Join(candidates, ", "))
}

// DisambiguateScan rewrites basename links in the vault files directly.
// It uses the selected index only to check the wikilink mode.
func DisambiguateScan(vaultPath string, opts DisambiguateOptions, locations ...Locations) (*DisambiguateResult, error) {
	return (ConfiguredVault{vaultPath: vaultPath, locations: locations}).DisambiguateScan(opts)
}

// DisambiguateScan uses the configuration selected for this command.
func (v ConfiguredVault) DisambiguateScan(opts DisambiguateOptions) (*DisambiguateResult, error) {
	rewritten, err := v.scanAndRewrite(scanRewriteOptions{
		Prepare: func(mode WikilinkMode, _ *vaultDiskPathResolver, files []logicalPath, _ []string, _ func(disk.Path) (bool, error)) (scanRewritePlan, error) {
			nameKey := noteNameKey(opts.Name)
			recognizesWikilinks := mode.recognizesWikilinks()
			fileSet := make(map[string]bool, len(files))
			var candidates []string
			for _, f := range files {
				fileSet[f.normalized] = true
				if recognizesWikilinks && basenameKey(f.normalized) == nameKey {
					candidates = append(candidates, f.normalized)
				}
			}
			var targetPath string
			if recognizesWikilinks {
				path, err := resolveDisambiguateTarget(opts.Name, candidates, opts.Target)
				if err != nil {
					return scanRewritePlan{}, err
				}
				targetPath = path
			}
			fileScope := make(map[string]bool, len(opts.Files))
			for _, f := range opts.Files {
				np := NormalizePath(f)
				if !fileSet[np] {
					return scanRewritePlan{}, fmt.Errorf("%w: %s", ErrFileNotFound, np)
				}
				fileScope[np] = true
			}
			if !recognizesWikilinks {
				return scanRewritePlan{}, nil
			}
			target := logicalPathOf(targetPath)
			var rm *resolveMaps
			if mode == WikilinkNearest {
				rm = newResolveMaps(files, nil)
			}
			var scanFiles []logicalPath
			for _, f := range files {
				if (mode == WikilinkNearest || f != target) && (len(fileScope) == 0 || fileScope[f.normalized]) {
					scanFiles = append(scanFiles, f)
				}
			}
			return scanRewritePlan{Files: scanFiles, Rewrite: func(sourcePath logicalPath, content []byte, _ bool) ([]rewriteEntry, error) {
				links := parseLinks(string(content)).Links
				var entries []rewriteEntry
				for _, lo := range links {
					if !isPathLinkType(lo.linkType) || !lo.isBasename {
						continue
					}
					entry := rewriteEntry{
						inTable:    lo.inTable,
						rawLink:    lo.rawLink,
						wikiSyntax: lo.wikiSyntax,
						linkType:   lo.linkType,
						lineStart:  lo.lineStart,
						sourcePath: sourcePath,
					}
					if mode == WikilinkNearest {
						if disambiguateLinkName(entry) != nameKey {
							continue
						}
						pinned, err := pinDisambiguateLink(rm, target, entry)
						if err != nil {
							return nil, err
						}
						entry.newRawLink = pinned
					} else {
						if noteNameKey(filepath.Base(lo.target)) != nameKey {
							continue
						}
						entry.newRawLink = rewriteRawLink(lo.rawLink, lo.wikiSyntax, lo.linkType, targetPath, mode, rm, lo.inTable)
					}
					if entry.newRawLink == lo.rawLink {
						continue
					}
					entries = append(entries, entry)
				}
				return entries, nil
			}}, nil
		},
	})
	if err != nil {
		return nil, err
	}

	return &DisambiguateResult{Rewritten: rewritten}, nil
}
