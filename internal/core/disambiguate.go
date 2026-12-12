package core

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type DisambiguateOptions struct {
	Name   string
	Target string
	Files  []string
}

type DisambiguateResult struct {
	Rewritten []RewrittenLink
}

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

	nameKey := vaultpath.ParseNoteName(opts.Name)
	var target vaultpath.Path
	if rm.mode.RecognizesWikilinks() {
		var candidates []string
		for path := range rm.pathToID {
			if vaultpath.NoteName(vaultpath.Normalize(filepath.Base(path.String()))) == nameKey {
				candidates = append(candidates, path.String())
			}
		}
		slices.Sort(candidates)
		targetPath, err := resolveDisambiguateTarget(opts.Name, candidates, opts.Target)
		if err != nil {
			return nil, err
		}
		target = vaultpath.Normalize(targetPath)
	}

	fileScope := make(map[vaultpath.Path]bool)
	var sourceIDs []int64
	for _, f := range opts.Files {
		path := vaultpath.Normalize(f)
		id, ok := rm.pathToID[path]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrFileNotRegistered, path)
		}
		if !fileScope[path] {
			fileScope[path] = true
			sourceIDs = append(sourceIDs, id)
		}
	}

	if !rm.mode.RecognizesWikilinks() {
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
			re.newRawLink = rewriteRawLink(re.rawLink, re.wikiSyntax, re.linkType, target.String(), rm.mode, rm, re.inTable)
		}
		if re.newRawLink == re.rawLink {
			continue
		}
		rewrites = append(rewrites, re)
	}

	if len(rewrites) == 0 {
		return &DisambiguateResult{}, nil
	}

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
			var written map[vaultpath.Path]indexedRewriteSnapshot
			if nearest {
				written = make(map[vaultpath.Path]indexedRewriteSnapshot, len(preparedRewrites))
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

func disambiguateLinkName(re rewriteEntry) vaultpath.NoteKey {
	parts := splitWikilinkParts(re.rawLink, re.wikiSyntax, re.inTable)
	return vaultpath.ParseNoteName(parts.target)
}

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

func pinDisambiguateLink(rm *resolveMaps, target vaultpath.Path, re rewriteEntry) (string, error) {
	for _, path := range []string{vaultpath.TrimMarkdownExtension(target.String()), target.String(), target.String() + ".md"} {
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
		normalized := vaultpath.Normalize(target).String()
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

func DisambiguateScan(vaultPath string, opts DisambiguateOptions, locations ...Locations) (*DisambiguateResult, error) {
	return (ConfiguredVault{vaultPath: vaultPath, locations: locations}).DisambiguateScan(opts)
}

// DisambiguateScan uses the configuration selected for this command.
func (v ConfiguredVault) DisambiguateScan(opts DisambiguateOptions) (*DisambiguateResult, error) {
	rewritten, err := v.scanAndRewrite(scanRewriteOptions{
		Prepare: func(mode linkmodel.WikilinkMode, _ *vaultDiskPathResolver, files []vaultpath.Path, _ []string, _ func(disk.Path) (bool, error)) (scanRewritePlan, error) {
			nameKey := vaultpath.ParseNoteName(opts.Name)
			recognizesWikilinks := mode.RecognizesWikilinks()
			fileSet := make(map[string]bool, len(files))
			var candidates []string
			for _, f := range files {
				fileSet[f.String()] = true
				if recognizesWikilinks && vaultpath.NoteName(vaultpath.Normalize(filepath.Base(f.String()))) == nameKey {
					candidates = append(candidates, f.String())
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
				np := vaultpath.Normalize(f).String()
				if !fileSet[np] {
					return scanRewritePlan{}, fmt.Errorf("%w: %s", ErrFileNotFound, np)
				}
				fileScope[np] = true
			}
			if !recognizesWikilinks {
				return scanRewritePlan{}, nil
			}
			target := vaultpath.Normalize(targetPath)
			shortPath := vaultpath.TrimMarkdownExtension(targetPath)
			pinPath := mode == linkmodel.WikilinkNearest || vaultpath.TrimMarkdownExtension(shortPath) != shortPath
			var rm *resolveMaps
			if pinPath {
				rm = newResolveMaps(files, nil)
			}
			var scanFiles []vaultpath.Path
			for _, f := range files {
				if (mode == linkmodel.WikilinkNearest || f != target) && (len(fileScope) == 0 || fileScope[f.String()]) {
					scanFiles = append(scanFiles, f)
				}
			}
			return scanRewritePlan{Files: scanFiles, Rewrite: func(sourcePath vaultpath.Path, content []byte, _ bool) ([]rewriteEntry, error) {
				links := parseLinks(string(content)).Links
				var entries []rewriteEntry
				for _, lo := range links {
					if !lo.linkType.PathChecked() || !lo.isBasename {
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
					if disambiguateLinkName(entry) != nameKey {
						continue
					}
					if pinPath {
						pinned, err := pinDisambiguateLink(rm, target, entry)
						if err != nil {
							return nil, err
						}
						entry.newRawLink = pinned
					} else {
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
