package core

import (
	"fmt"
	"path/filepath"
	"strings"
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
// path links to basename links when the basename is unique
// or can be resolved via root-priority. It works by scanning files directly
// (no DB required). Shortening is explicit rather than automatic so recurring
// basename collisions do not cause unrelated Git diffs to oscillate.
func Simplify(vaultPath string, opts SimplifyOptions, locations ...Locations) (*SimplifyResult, error) {
	result := &SimplifyResult{}
	rewritten, err := scanAndRewrite(vaultPath, scanRewriteOptions{
		DryRun: opts.DryRun,
		Prepare: func(files, excludePaths []string) (scanRewritePlan, error) {
			assetFiles, err := collectAssetFiles(vaultPath, nil)
			if err != nil {
				return scanRewritePlan{}, err
			}
			assetFiles = filterBuildExcludes(assetFiles, excludePaths)
			rm := newResolveMaps(files, assetFiles)
			fileSet := make(map[string]bool, len(files))
			for _, f := range files {
				fileSet[f] = true
			}
			fileScope := make(map[string]bool, len(opts.Files))
			for _, f := range opts.Files {
				np := NormalizePath(f)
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
			return scanRewritePlan{Files: scanFiles, Rewrite: func(sourcePath string, content []byte) ([]rewriteEntry, error) {
				links := parseLinks(string(content)).Links
				var entries []rewriteEntry
				for _, lo := range links {
					if !isPathLinkType(lo.linkType) {
						continue
					}
					if lo.target == "" {
						continue // self-link
					}
					if lo.isBasename {
						continue // already basename
					}

					// Skip vault-escape links.
					if isLinkEscaping(sourcePath, lo) {
						continue
					}

					resolvedPath, nodeType, ok := rm.lookupPath(resolveToVaultRelative(sourcePath, lo))
					if !ok {
						continue // broken link, skip
					}

					if lo.linkType == LinkTypeMarkdown {
						tail, ok := markdownRawLinkTail(lo.rawLink)
						if !ok {
							continue
						}
						rel, err := filepath.Rel(filepath.Dir(sourcePath), resolvedPath)
						if err != nil {
							return nil, err
						}
						rel = filepath.ToSlash(rel)
						oldTarget, frag, _ := markdownDestination(lo.rawLink[tail.start:tail.end])
						if !strings.HasSuffix(strings.ToLower(oldTarget), ".md") {
							rel = buildRewritePath(rel)
						}
						newRawLink := tail.rewrite(lo.rawLink, encodeMarkdownDestination(rel, frag))
						if len(newRawLink) < len(lo.rawLink) {
							entries = append(entries, rewriteEntry{inTable: lo.inTable, rawLink: lo.rawLink, linkType: lo.linkType, lineStart: lo.lineStart, sourcePath: sourcePath, newRawLink: newRawLink})
						}
						continue
					}

					var canSimplify bool
					var skippedCandidates []string
					skippedBasename := basename(resolvedPath)
					if nodeType == NodeTypeAsset {
						// A note with the same basename key would capture the
						// simplified link, changing its resolution from asset to note.
						if rm.basenameCounts[assetBasenameKey(resolvedPath)] > 0 {
							continue
						}
						canSimplify, skippedCandidates = canSimplifyAsset(resolvedPath, rm)
						skippedBasename = filepath.Base(resolvedPath)
					} else {
						canSimplify, skippedCandidates = canSimplifyNote(resolvedPath, rm)
					}

					if !canSimplify {
						key := sourcePath + "\x00" + lo.rawLink
						if len(skippedCandidates) > 0 && !skippedSet[key] {
							skippedSet[key] = true
							result.Skipped = append(result.Skipped, SkippedLink{
								File:       sourcePath,
								RawLink:    lo.rawLink,
								Basename:   skippedBasename,
								Candidates: skippedCandidates,
							})
						}
						continue
					}

					newRawLink := rewriteRawLink(lo.rawLink, lo.wikiSyntax, lo.linkType, filepath.Base(resolvedPath), lo.inTable)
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
	}, locations...)
	if err != nil {
		return nil, err
	}

	result.Rewritten = rewritten

	return result, nil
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
		if resolvedPath == rootPath {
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
		if resolvedPath == rootPath {
			return true, nil
		}
		return false, nil
	}
	return false, assetBasenameCandidates(abk, rm)
}
