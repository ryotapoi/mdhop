package core

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type SimplifyOptions struct {
	DryRun bool
	Files  []string
}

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

func (v ConfiguredVault) Simplify(opts SimplifyOptions) (*SimplifyResult, error) {
	vaultPath := v.vaultPath
	result := &SimplifyResult{}
	rewritten, err := v.scanAndRewrite(scanRewriteOptions{
		DryRun:               opts.DryRun,
		VerifySharedRewrites: true,
		Prepare: func(mode linkmodel.WikilinkMode, _ *vaultDiskPathResolver, files []vaultpath.Path, excludePaths []string, indexSkip func(disk.Path) (bool, error)) (scanRewritePlan, error) {
			assetFiles, err := collectAssetFiles(vaultPath, indexSkip)
			if err != nil {
				return scanRewritePlan{}, err
			}
			assetFiles = filterBuildExcludes(assetFiles, excludePaths)
			rm := newResolveMaps(files, assetFiles)
			fileSet := make(map[vaultpath.Path]bool, len(files))
			for _, f := range files {
				fileSet[f] = true
			}
			fileScope := make(map[vaultpath.Path]bool, len(opts.Files))
			for _, f := range opts.Files {
				np := vaultpath.Normalize(f)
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
			return scanRewritePlan{Files: scanFiles, Rewrite: func(sourcePath vaultpath.Path, content []byte, reportSkipped bool) ([]rewriteEntry, error) {
				links := parseLinksWithLinkKeys(string(content), nil, mode).Links
				var entries []rewriteEntry
				for _, lo := range links {
					if !lo.linkType.PathChecked() || lo.linkType.HasReferenceDefinition() {
						continue
					}
					if lo.isSelfLink() {
						continue
					}
					if lo.isBasename {
						continue
					}

					if isLinkEscaping(sourcePath.String(), lo) {
						continue
					}

					if lo.linkType.IsInlineMarkdown() {
						newRawLink, err := simplifyMarkdownLink(rm, sourcePath, lo, mode)
						if err != nil {
							return nil, err
						}
						if newRawLink != "" {
							entries = append(entries, rewriteEntry{inTable: lo.inTable, rawLink: lo.rawLink, linkType: lo.linkType, lineStart: lo.lineStart, sourcePath: sourcePath, newRawLink: newRawLink})
						}
						continue
					}

					resolvedPath, nodeType, ok := rm.lookupPath(resolveToVaultRelative(sourcePath.String(), lo))
					if !ok {
						continue
					}

					skipKey := skippedLinkKey{file: sourcePath.String(), rawLink: lo.rawLink}
					reportAmbiguity := reportSkipped && !skippedSet[skipKey]
					var canSimplify bool
					var skippedCandidates []string
					skippedBasename := vaultpath.Basename(resolvedPath.String())
					shortTarget := vaultpath.TrimMarkdownExtension(filepath.Base(resolvedPath.String()))
					if mode == linkmodel.WikilinkNearest {
						if shortTarget == "" && lo.subpath != "" {
							continue
						}
						canSimplify, skippedCandidates = canSimplifyNearest(shortTarget, rm, reportAmbiguity)
						skippedBasename = shortTarget
					} else if nodeType == linkmodel.NodeTypeAsset {
						// A note with the same basename key would capture the
						// simplified link, changing its resolution from asset to note.
						if rm.basenameCounts[vaultpath.MatchNoteBasename(filepath.Base(resolvedPath.String()))] > 0 {
							continue
						}
						canSimplify, skippedCandidates = canSimplifyAsset(resolvedPath, rm, reportAmbiguity)
						skippedBasename = filepath.Base(resolvedPath.String())
					} else {
						canSimplify, skippedCandidates = canSimplifyNote(resolvedPath, rm, reportAmbiguity)
					}

					if !canSimplify {
						if len(skippedCandidates) > 0 {
							skippedSet[skipKey] = true
							result.Skipped = append(result.Skipped, SkippedLink{
								File:       sourcePath.String(),
								RawLink:    lo.rawLink,
								Basename:   skippedBasename,
								Candidates: skippedCandidates,
							})
						}
						continue
					}

					if mode == linkmodel.WikilinkNearest || (mode == linkmodel.WikilinkStrict && nodeType == linkmodel.NodeTypeNote && shortTarget != "") {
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

func simplifyMarkdownLink(rm *resolveMaps, source vaultpath.Path, original linkOccur, mode linkmodel.WikilinkMode) (string, error) {
	resolver := dryLinkResolver{rm: rm}
	target, subpath, err := resolveLinkWithBackend(source, original, resolver)
	if err != nil || target == (vaultpath.Path{}) {
		return "", err
	}
	tail, ok := markdownRawLinkTail(original.rawLink, mode)
	if !ok {
		return "", nil
	}
	relative, err := filepath.Rel(filepath.Dir(source.String()), target.String())
	if err != nil {
		return "", err
	}
	relative = filepath.ToSlash(relative)
	if vaultpath.TrimMarkdownExtension(original.target) == original.target {
		relative = vaultpath.TrimMarkdownExtension(relative)
	}
	for _, path := range []string{relative, "./" + relative} {
		destination := encodeMarkdownDestination(path, subpath)
		raw := tail.rewrite(original.rawLink, destination)
		if len(raw) >= len(original.rawLink) {
			break
		}
		link, _, ok := markdownLink(destination, raw, original.linkType, original.lineStart)
		if !ok || resolveLinkPath(source, link).selfFallback != (vaultpath.Path{}) {
			continue
		}
		resolved, fragment, err := resolveLinkWithBackend(source, link, resolver)
		if err == nil && resolved == target && fragment == subpath {
			return raw, nil
		}
	}
	return "", nil
}

func canSimplifyNearest(name string, rm *resolveMaps, reportAmbiguity bool) (bool, []string) {
	noteKey := vaultpath.MatchNoteBasename(name)
	assetKey := vaultpath.MatchAssetBasename(name)
	if rm.basenameCounts[noteKey]+rm.assetBasenameCounts[assetKey] == 1 {
		return true, nil
	}
	if !reportAmbiguity {
		return false, nil
	}
	candidates := append(noteBasenameCandidates(noteKey, rm), assetBasenameCandidates(assetKey, rm)...)
	slices.Sort(candidates)
	return false, candidates
}

func canSimplifyNote(resolvedPath vaultpath.Path, rm *resolveMaps, reportAmbiguity bool) (bool, []string) {
	bk := vaultpath.NoteBasename(resolvedPath)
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
	if !reportAmbiguity {
		return false, nil
	}
	return false, noteBasenameCandidates(bk, rm)
}

func canSimplifyAsset(resolvedPath vaultpath.Path, rm *resolveMaps, reportAmbiguity bool) (bool, []string) {
	abk := vaultpath.AssetBasename(resolvedPath)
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
	if !reportAmbiguity {
		return false, nil
	}
	return false, assetBasenameCandidates(abk, rm)
}
