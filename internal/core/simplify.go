package core

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
)

// SimplifyOptions controls the simplify operation.
type SimplifyOptions struct {
	DryRun bool
	Files  []string
}

// SimplifyResult reports the outcome of the simplify operation.
type SimplifyResult struct {
	Rewritten []RewrittenLink
	Skipped   []SkippedLink
}

// Simplify shortens Markdown paths relative to their source and rewrites wiki
// path links to basename links when the basename is unique or strict mode
// can resolve it via root-priority. It works by scanning files directly
// (no DB required). Shortening is explicit rather than automatic so recurring
// basename collisions do not cause unrelated Git diffs to oscillate.
func Simplify(vaultPath string, opts SimplifyOptions, locations ...Locations) (*SimplifyResult, error) {
	return (ConfiguredVault{vaultPath: vaultPath, locations: locations}).Simplify(opts)
}

// Simplify uses the configuration selected for this command.
func (v ConfiguredVault) Simplify(opts SimplifyOptions) (*SimplifyResult, error) {
	vaultPath := v.vaultPath
	result := &SimplifyResult{}
	rewritten, err := v.scanAndRewrite(scanRewriteOptions{
		DryRun:               opts.DryRun,
		VerifySharedRewrites: true,
		Prepare: func(mode WikilinkMode, _ *vaultDiskPathResolver, files []logicalPath, excludePaths []string, indexSkip func(disk.Path) (bool, error)) (scanRewritePlan, error) {
			assetFiles, err := collectAssetFiles(vaultPath, indexSkip)
			if err != nil {
				return scanRewritePlan{}, err
			}
			assetFiles = filterBuildExcludes(assetFiles, excludePaths)
			rm := newResolveMaps(files, assetFiles)
			fileSet := make(map[logicalPath]bool, len(files))
			for _, f := range files {
				fileSet[f] = true
			}
			fileScope := make(map[logicalPath]bool, len(opts.Files))
			for _, f := range opts.Files {
				np := logicalPathOf(f)
				if !fileSet[np] {
					return scanRewritePlan{}, fmt.Errorf("%w: %s", ErrFileNotFound, np)
				}
				fileScope[np] = true
			}
			scanFiles := files
			if len(fileScope) > 0 {
				scanFiles = nil
				for _, f := range files {
					if fileScope[f] {
						scanFiles = append(scanFiles, f)
					}
				}
			}
			skippedSet := make(map[string]bool) // "file\x00rawLink" dedup
			return scanRewritePlan{Files: scanFiles, Rewrite: func(sourcePath logicalPath, content []byte, reportSkipped bool) ([]rewriteEntry, error) {
				links := parseLinksWithLinkKeys(string(content), nil, mode).Links
				var entries []rewriteEntry
				for _, lo := range links {
					if !isPathLinkType(lo.linkType) || lo.linkType == LinkTypeMarkdownReference {
						continue
					}
					if lo.target == "" {
						continue // self-link
					}
					if lo.isBasename {
						continue // already basename
					}

					// Skip vault-escape links.
					if isLinkEscaping(sourcePath.normalized, lo) {
						continue
					}

					resolvedPath, nodeType, ok := rm.lookupPath(resolveToVaultRelative(sourcePath.normalized, lo))
					if !ok {
						continue // broken link, skip
					}

					if lo.linkType == LinkTypeMarkdown {
						tail, ok := markdownRawLinkTail(lo.rawLink, mode)
						if !ok {
							continue
						}
						rel, err := filepath.Rel(filepath.Dir(sourcePath.normalized), resolvedPath.normalized)
						if err != nil {
							return nil, err
						}
						rel = filepath.ToSlash(rel)
						oldTarget, frag, _ := markdownDestination(lo.rawLink[tail.start:tail.end])
						if !strings.HasSuffix(strings.ToLower(oldTarget), ".md") {
							rel = buildRewritePath(rel)
						}
						if mode.usesNearestBasename() {
							path := logicalPathOf(filepath.Join(filepath.Dir(sourcePath.normalized), normalizeBasename(rel)))
							if target, _, ok := rm.lookupPath(path); !ok || target != resolvedPath {
								continue
							}
						}
						newRawLink := tail.rewrite(lo.rawLink, encodeMarkdownDestination(rel, frag))
						if len(newRawLink) < len(lo.rawLink) {
							entries = append(entries, rewriteEntry{inTable: lo.inTable, rawLink: lo.rawLink, linkType: lo.linkType, lineStart: lo.lineStart, sourcePath: sourcePath, newRawLink: newRawLink})
						}
						continue
					}

					var canSimplify bool
					var skippedCandidates []string
					skippedBasename := basename(resolvedPath.normalized)
					shortTarget := buildRewritePath(filepath.Base(resolvedPath.normalized))
					if mode == WikilinkNearest {
						if shortTarget == "" && lo.subpath != "" {
							continue
						}
						canSimplify, skippedCandidates = canSimplifyNearest(matchKey(shortTarget), rm)
						skippedBasename = shortTarget
						shortTarget = wikilinkTargetSpelling(shortTarget)
					} else if nodeType == NodeTypeAsset {
						// A note with the same basename key would capture the
						// simplified link, changing its resolution from asset to note.
						if rm.basenameCounts[assetBasenameKey(resolvedPath.normalized)] > 0 {
							continue
						}
						canSimplify, skippedCandidates = canSimplifyAsset(resolvedPath.normalized, rm)
						skippedBasename = filepath.Base(resolvedPath.normalized)
					} else {
						canSimplify, skippedCandidates = canSimplifyNote(resolvedPath.normalized, rm)
					}

					if !canSimplify {
						key := sourcePath.normalized + "\x00" + lo.rawLink
						if reportSkipped && len(skippedCandidates) > 0 && !skippedSet[key] {
							skippedSet[key] = true
							result.Skipped = append(result.Skipped, SkippedLink{
								File:       sourcePath.normalized,
								RawLink:    lo.rawLink,
								Basename:   skippedBasename,
								Candidates: skippedCandidates,
							})
						}
						continue
					}

					newRawLink := rewriteWikilinkPath(lo.rawLink, lo.wikiSyntax, lo.linkType, shortTarget, lo.inTable)
					if newRawLink == lo.rawLink {
						continue
					}

					entries = append(entries, rewriteEntry{
						inTable:    lo.inTable,
						rawLink:    lo.rawLink,
						wikiSyntax: lo.wikiSyntax,
						linkType:   lo.linkType,
						lineStart:  lo.lineStart,
						sourcePath: sourcePath,
						newRawLink: newRawLink,
					})
				}
				return entries, nil
			}}, nil
		},
	})
	if err != nil {
		return nil, err
	}

	result.Rewritten = rewritten

	return result, nil
}

func canSimplifyNearest(key string, rm *resolveMaps) (bool, []string) {
	if rm.basenameCounts[key]+rm.assetBasenameCounts[key] == 1 {
		return true, nil
	}
	candidates := append(noteBasenameCandidates(key, rm), assetBasenameCandidates(key, rm)...)
	slices.Sort(candidates)
	return false, candidates
}

// canSimplifyNote checks if a note path link can be simplified to basename.
// Returns (canSimplify, candidatesIfSkipped).
// candidatesIfSkipped is non-nil only when the link is ambiguous and should be reported as skipped.
func canSimplifyNote(resolvedPath string, rm *resolveMaps) (bool, []string) {
	bk := basenameKey(resolvedPath)
	count := rm.basenameCounts[bk]
	if count == 1 {
		return true, nil
	}
	// count > 1: check root-priority.
	if rootPath, ok := rm.rootBasenameToPath[bk]; ok {
		if logicalPathOf(resolvedPath) == rootPath {
			return true, nil // link points to root file, basename resolves there
		}
		// Link points to non-root file, but basename would resolve to root.
		// This is an intentional path link, skip silently.
		return false, nil
	}
	// No root file — ambiguous, report as skipped.
	return false, noteBasenameCandidates(bk, rm)
}

// canSimplifyAsset checks if an asset path link can be simplified to basename.
func canSimplifyAsset(resolvedPath string, rm *resolveMaps) (bool, []string) {
	abk := assetBasenameKey(resolvedPath)
	count := rm.assetBasenameCounts[abk]
	if count == 1 {
		return true, nil
	}
	// count > 1: check root-priority.
	if rootPath, ok := rm.assetRootBasenameToPath[abk]; ok {
		if logicalPathOf(resolvedPath) == rootPath {
			return true, nil
		}
		return false, nil
	}
	return false, assetBasenameCandidates(abk, rm)
}
