package core

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/ryotapoi/mdhop/internal/linkparse"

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
				links := linkparse.Parse(string(content), nil, mode).Links
				var entries []rewriteEntry
				for _, lo := range links {
					if !lo.LinkType().PathChecked() || lo.LinkType().HasReferenceDefinition() {
						continue
					}
					if lo.IsSelfLink() {
						continue
					}
					if lo.IsBasename() {
						continue
					}

					if linkDestinationError(sourcePath, lo) != nil {
						continue
					}

					if lo.LinkType().IsInlineMarkdown() {
						newRawLink, err := simplifyMarkdownLink(rm, sourcePath, lo, mode)
						if err != nil {
							return nil, err
						}
						if newRawLink != "" {
							entries = append(entries, rewriteEntry{inTable: lo.InTable(), rawLink: lo.RawLink(), linkType: lo.LinkType(), lineStart: lo.LineStart(), sourcePath: sourcePath, newRawLink: newRawLink})
						}
						continue
					}

					resolvedPath, nodeType, ok := rm.lookupPath(resolveToVaultRelative(sourcePath.String(), lo))
					if !ok {
						continue
					}

					skipKey := skippedLinkKey{file: sourcePath.String(), rawLink: lo.RawLink()}
					reportAmbiguity := reportSkipped && !skippedSet[skipKey]
					var canSimplify bool
					var skippedCandidates []string
					skippedBasename := vaultpath.Basename(resolvedPath.String())
					shortTarget := vaultpath.TrimMarkdownExtension(filepath.Base(resolvedPath.String()))
					if mode == linkmodel.WikilinkNearest {
						if shortTarget == "" && lo.Subpath() != "" {
							continue
						}
						canSimplify, skippedCandidates = canSimplifyNearest(shortTarget, rm, reportAmbiguity)
						skippedBasename = shortTarget
					} else if nodeType == linkmodel.NodeTypeAsset {
						// A note with the same basename key would capture the
						// simplified link, changing its resolution from asset to note.
						if rm.paths().Notes(vaultpath.MatchNoteBasename(filepath.Base(resolvedPath.String()))).Count > 0 {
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
								RawLink:    lo.RawLink(),
								Basename:   skippedBasename,
								Candidates: skippedCandidates,
							})
						}
						continue
					}

					if mode == linkmodel.WikilinkNearest || (mode == linkmodel.WikilinkStrict && nodeType == linkmodel.NodeTypeNote && shortTarget != "") {
						shortTarget = wikilinkTargetSpelling(shortTarget)
					}
					newRawLink := rewriteWikilinkPath(lo.RawLink(), lo.WikiSyntax(), lo.LinkType(), shortTarget, lo.InTable())
					if newRawLink == lo.RawLink() {
						continue
					}

					entries = append(entries, rewriteEntry{
						inTable:    lo.InTable(),
						rawLink:    lo.RawLink(),
						wikiSyntax: lo.WikiSyntax(),
						linkType:   lo.LinkType(),
						lineStart:  lo.LineStart(),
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
	target, subpath, err := resolveExistingLink(source, original, rm)
	if err != nil || target == (vaultpath.Path{}) {
		return "", err
	}
	tail, ok := linkparse.MarkdownRawLinkTail(original.RawLink(), mode)
	if !ok {
		return "", nil
	}
	relative, err := filepath.Rel(filepath.Dir(source.String()), target.String())
	if err != nil {
		return "", err
	}
	relative = filepath.ToSlash(relative)
	if vaultpath.TrimMarkdownExtension(original.Target()) == original.Target() {
		relative = vaultpath.TrimMarkdownExtension(relative)
	}
	for _, path := range []string{relative, "./" + relative} {
		destination := linkparse.EncodeMarkdownDestination(path, subpath)
		raw := tail.Rewrite(original.RawLink(), destination)
		if len(raw) >= len(original.RawLink()) {
			break
		}
		link, _, ok := linkparse.MarkdownLink(destination, raw, original.LinkType(), original.LineStart())
		if !ok || resolveLinkPath(source, link).SelfFallback != (vaultpath.Path{}) {
			continue
		}
		resolved, fragment, err := resolveExistingLink(source, link, rm)
		if err == nil && resolved == target && fragment == subpath {
			return raw, nil
		}
	}
	return "", nil
}

func canSimplifyNearest(name string, rm *resolveMaps, reportAmbiguity bool) (bool, []string) {
	noteKey := vaultpath.MatchNoteBasename(name)
	assetKey := vaultpath.MatchAssetBasename(name)
	if rm.paths().Notes(noteKey).Count+rm.paths().Assets(assetKey).Count == 1 {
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
	matches := rm.paths().Notes(bk)
	if matches.Count == 1 {
		return true, nil
	}
	if rootPath := matches.Root; rootPath != (vaultpath.Path{}) {
		if resolvedPath == rootPath {
			return true, nil
		}
		return false, nil
	}
	if !reportAmbiguity {
		return false, nil
	}
	return false, noteBasenameCandidates(bk, rm)
}

func canSimplifyAsset(resolvedPath vaultpath.Path, rm *resolveMaps, reportAmbiguity bool) (bool, []string) {
	abk := vaultpath.AssetBasename(resolvedPath)
	matches := rm.paths().Assets(abk)
	if matches.Count == 1 {
		return true, nil
	}
	if rootPath := matches.Root; rootPath != (vaultpath.Path{}) {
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
