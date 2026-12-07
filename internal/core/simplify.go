package core

import (
	"fmt"
	"path/filepath"
	"slices"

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
			type skippedLinkKey struct {
				file    string
				rawLink string
			}
			skippedSet := make(map[skippedLinkKey]bool)
			return scanRewritePlan{Files: scanFiles, Rewrite: func(sourcePath logicalPath, content []byte, reportSkipped bool) ([]rewriteEntry, error) {
				links := parseLinksWithLinkKeys(string(content), nil, mode).Links
				var entries []rewriteEntry
				for _, lo := range links {
					if !isPathLinkType(lo.linkType) || lo.linkType == LinkTypeMarkdownReference {
						continue
					}
					if lo.isSelfLink() {
						continue
					}
					if lo.isBasename {
						continue // already basename
					}

					// Skip vault-escape links.
					if isLinkEscaping(sourcePath.normalized, lo) {
						continue
					}

					if lo.linkType == LinkTypeMarkdown {
						newRawLink, err := simplifyMarkdownLink(rm, sourcePath, lo, mode)
						if err != nil {
							return nil, err
						}
						if newRawLink != "" {
							entries = append(entries, rewriteEntry{inTable: lo.inTable, rawLink: lo.rawLink, linkType: lo.linkType, lineStart: lo.lineStart, sourcePath: sourcePath, newRawLink: newRawLink})
						}
						continue
					}

					resolvedPath, nodeType, ok := rm.lookupPath(resolveToVaultRelative(sourcePath.normalized, lo))
					if !ok {
						continue
					}

					skipKey := skippedLinkKey{file: sourcePath.normalized, rawLink: lo.rawLink}
					reportAmbiguity := reportSkipped && !skippedSet[skipKey]
					var canSimplify bool
					var skippedCandidates []string
					skippedBasename := basename(resolvedPath.normalized)
					shortTarget := buildRewritePath(filepath.Base(resolvedPath.normalized))
					if mode == WikilinkNearest {
						if shortTarget == "" && lo.subpath != "" {
							continue
						}
						canSimplify, skippedCandidates = canSimplifyNearest(matchKey(shortTarget), rm, reportAmbiguity)
						skippedBasename = shortTarget
					} else if nodeType == NodeTypeAsset {
						// A note with the same basename key would capture the
						// simplified link, changing its resolution from asset to note.
						if rm.basenameCounts[assetBasenameKey(resolvedPath.normalized)] > 0 {
							continue
						}
						canSimplify, skippedCandidates = canSimplifyAsset(resolvedPath.normalized, rm, reportAmbiguity)
						skippedBasename = filepath.Base(resolvedPath.normalized)
					} else {
						canSimplify, skippedCandidates = canSimplifyNote(resolvedPath.normalized, rm, reportAmbiguity)
					}

					if !canSimplify {
						if len(skippedCandidates) > 0 {
							skippedSet[skipKey] = true
							result.Skipped = append(result.Skipped, SkippedLink{
								File:       sourcePath.normalized,
								RawLink:    lo.rawLink,
								Basename:   skippedBasename,
								Candidates: skippedCandidates,
							})
						}
						continue
					}

					if mode == WikilinkNearest || (mode == WikilinkStrict && nodeType == NodeTypeNote && shortTarget != "") {
						shortTarget = wikilinkTargetSpelling(shortTarget)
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

func simplifyMarkdownLink(rm *resolveMaps, source logicalPath, original linkOccur, mode WikilinkMode) (string, error) {
	resolver := dryLinkResolver{rm: rm}
	target, subpath, err := resolveLinkWithBackend(source, original, resolver)
	if err != nil || target == (logicalPath{}) {
		return "", err
	}
	tail, ok := markdownRawLinkTail(original.rawLink, mode)
	if !ok {
		return "", nil
	}
	relative, err := filepath.Rel(filepath.Dir(source.normalized), target.normalized)
	if err != nil {
		return "", err
	}
	relative = filepath.ToSlash(relative)
	if normalizeBasename(original.target) == original.target {
		relative = buildRewritePath(relative)
	}
	for _, path := range []string{relative, "./" + relative} {
		destination := encodeMarkdownDestination(path, subpath)
		raw := tail.rewrite(original.rawLink, destination)
		if len(raw) >= len(original.rawLink) {
			break
		}
		link, _, ok := markdownLink(destination, raw, original.linkType, original.lineStart)
		if !ok || resolveLinkPath(source, link).selfFallback != (logicalPath{}) {
			continue
		}
		resolved, fragment, err := resolveLinkWithBackend(source, link, resolver)
		if err == nil && resolved == target && fragment == subpath {
			return raw, nil
		}
	}
	return "", nil
}

func canSimplifyNearest(key string, rm *resolveMaps, reportAmbiguity bool) (bool, []string) {
	if rm.basenameCounts[key]+rm.assetBasenameCounts[key] == 1 {
		return true, nil
	}
	if !reportAmbiguity {
		return false, nil
	}
	candidates := append(noteBasenameCandidates(key, rm), assetBasenameCandidates(key, rm)...)
	slices.Sort(candidates)
	return false, candidates
}

func canSimplifyNote(resolvedPath string, rm *resolveMaps, reportAmbiguity bool) (bool, []string) {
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
	if !reportAmbiguity {
		return false, nil
	}
	return false, noteBasenameCandidates(bk, rm)
}

func canSimplifyAsset(resolvedPath string, rm *resolveMaps, reportAmbiguity bool) (bool, []string) {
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
	if !reportAmbiguity {
		return false, nil
	}
	return false, assetBasenameCandidates(abk, rm)
}
