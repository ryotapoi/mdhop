package core

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
)

// RepairOptions controls the repair operation.
type RepairOptions struct {
	DryRun  bool
	Path    []string // include globs for source notes (empty = all)
	Exclude []string // exclude globs for source notes
}

// RepairResult reports the outcome of the repair operation.
type RepairResult struct {
	Rewritten []RewrittenLink
	Skipped   []SkippedLink
}

// SkippedLink reports a broken path link that could not be auto-repaired.
type SkippedLink struct {
	File       string
	RawLink    string
	Basename   string
	Candidates []string
}

// Repair scans files directly for broken body links within the vault.
// Markdown repairs name an explicit vault-root path; wikilink repairs use
// basename form. Ambiguous repair candidates are skipped.
func Repair(vaultPath string, opts RepairOptions, locations ...Locations) (*RepairResult, error) {
	return (ConfiguredVault{vaultPath: vaultPath, locations: locations}).Repair(opts)
}

// Repair uses the configuration selected for this command.
func (v ConfiguredVault) Repair(opts RepairOptions) (*RepairResult, error) {
	vaultPath := v.vaultPath
	if err := validateGlobPatterns(opts.Path); err != nil {
		return nil, err
	}
	if err := validateGlobPatterns(opts.Exclude); err != nil {
		return nil, err
	}

	result := &RepairResult{}
	rewritten, err := v.scanAndRewrite(scanRewriteOptions{
		DryRun:               opts.DryRun,
		VerifySharedRewrites: true,
		Prepare: func(mode WikilinkMode, diskPaths *vaultDiskPathResolver, files []logicalPath, excludePaths []string, indexSkip func(disk.Path) (bool, error)) (scanRewritePlan, error) {
			pathSetLower := make(map[string]bool, len(files))
			basenameMap := make(map[string][]string)
			for _, f := range files {
				pathSetLower[matchKey(f.normalized)] = true
				key := strings.TrimSuffix(matchKey(filepath.Base(f.normalized)), ".md")
				basenameMap[key] = append(basenameMap[key], f.normalized)
			}
			assetFiles, err := collectAssetFiles(vaultPath, indexSkip)
			if err != nil {
				return scanRewritePlan{}, err
			}
			assetFiles = filterBuildExcludes(assetFiles, excludePaths)
			rm := newResolveMaps(files, assetFiles)
			assetBasenames := make(map[string][]string)
			for _, f := range assetFiles {
				key := matchKey(filepath.Base(f.normalized))
				assetBasenames[key] = append(assetBasenames[key], f.normalized)
			}
			pathExists := func(sourcePath logicalPath, link linkOccur) bool {
				if link.linkType == LinkTypeMarkdown || mode.usesNearestBasename() {
					_, _, found := rm.lookupLinkPath(resolveLinkPath(sourcePath, link))
					return found
				}
				return !isLinkBrokenForScan(sourcePath.normalized, link, pathSetLower)
			}
			var scanFiles []logicalPath
			for _, f := range files {
				if pathMatchesFilters(f.normalized, opts.Path, opts.Exclude) {
					scanFiles = append(scanFiles, f)
				}
			}
			skippedSet := make(map[string]bool) // "file\x00rawLink" dedup
			return scanRewritePlan{Files: scanFiles, Rewrite: func(sourcePath logicalPath, content []byte, reportSkipped bool) ([]rewriteEntry, error) {
				links := parseLinksWithLinkKeys(string(content), nil, mode).Links
				var entries []rewriteEntry
				for _, lo := range links {
					if !isBodyPathLinkType(lo.linkType) {
						continue
					}
					if lo.isSelfLink() {
						continue
					}
					if lo.isBasename {
						continue // already basename form
					}

					if isLinkEscaping(sourcePath.normalized, lo) ||
						pathExists(sourcePath, lo) ||
						linkTargetExistsRaw(diskPaths, sourcePath.normalized, lo) {
						continue
					}

					target := lo.target
					if lo.linkType == LinkTypeMarkdown {
						target = normalizeBasename(target)
					}
					bn := filepath.Base(target)
					bk := matchKey(bn) // Keep non-Markdown extensions in the key.
					candidates := basenameMap[bk]
					if len(candidates) == 0 && (lo.linkType == LinkTypeMarkdown || mode.usesNearestBasename()) {
						candidates = assetBasenames[bk]
					}

					if len(candidates) >= 2 {
						// Broken path link + 2+ candidates → skip, report with dedup
						key := sourcePath.normalized + "\x00" + lo.rawLink
						if reportSkipped && !skippedSet[key] {
							skippedSet[key] = true
							sorted := make([]string, len(candidates))
							copy(sorted, candidates)
							sort.Strings(sorted)
							result.Skipped = append(result.Skipped, SkippedLink{
								File:       sourcePath.normalized,
								RawLink:    lo.rawLink,
								Basename:   bn,
								Candidates: sorted,
							})
						}
						continue
					}

					// Markdown names the chosen path; wikilinks retain basename repair.
					targetPath := bn + ".md"
					if lo.linkType == LinkTypeMarkdown && filepath.Ext(bn) != "" {
						targetPath = bn
					}
					if lo.linkType == LinkTypeMarkdown && len(candidates) == 1 {
						targetPath = candidates[0]
					}
					var newRawLink string
					if mode == WikilinkNearest && lo.linkType == LinkTypeWikilink && len(candidates) == 1 {
						newRawLink = rewriteWikilinkPath(lo.rawLink, lo.wikiSyntax, lo.linkType, wikilinkTargetSpelling(bn), lo.inTable)
					} else {
						var targetMaps *resolveMaps
						if lo.linkType == LinkTypeMarkdown && len(candidates) == 1 {
							targetMaps = rm
						}
						newRawLink = rewriteRawLink(lo.rawLink, lo.wikiSyntax, lo.linkType, targetPath, mode, targetMaps, lo.inTable)
					}
					if newRawLink == lo.rawLink || lo.linkType == LinkTypeMarkdown && newRawLink == "" {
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

// isLinkBrokenForScan checks if a path link target does not resolve to any
// known file in the vault.
func isLinkBrokenForScan(sourcePath string, lo linkOccur, pathSetLower map[string]bool) bool {
	target := lo.target

	var resolved string
	if lo.isRelative {
		resolved = NormalizePath(filepath.Join(filepath.Dir(sourcePath), target))
	} else if strings.HasPrefix(target, "/") {
		resolved = strings.TrimPrefix(target, "/")
	} else {
		resolved = target
	}

	lower := matchKey(resolved)
	if pathSetLower[lower] {
		return false
	}
	// Try with .md extension.
	if !strings.HasSuffix(lower, ".md") && pathSetLower[lower+".md"] {
		return false
	}
	return true
}

// linkTargetExistsRaw checks if a link target resolves to an existing file on disk.
// Used to protect broken path links that point to files excluded by build.exclude_paths.
// NOT used for vault-escape links (they point outside the vault, so os.Stat is inappropriate).
func linkTargetExistsRaw(diskPaths *vaultDiskPathResolver, sourcePath string, lo linkOccur) bool {
	resolved := resolveToVaultRelative(sourcePath, lo)

	if repairPathExists(diskPaths, resolved) {
		return true
	}
	if lo.linkType == LinkTypeMarkdown {
		if fallback := resolveLinkPath(logicalPathOf(sourcePath), lo).fallback; fallback != resolved {
			return repairPathExists(diskPaths, fallback)
		}
	}
	return false
}

func repairPathExists(diskPaths *vaultDiskPathResolver, path logicalPath) bool {
	if _, err := diskPaths.existingPath(path); err == nil {
		return true
	}
	if strings.HasSuffix(matchKey(path.normalized), ".md") {
		return false
	}
	_, err := diskPaths.existingPath(logicalPathOf(path.normalized + ".md"))
	return err == nil
}

// isBodyPathLinkType reports whether linkType is a body link whose target
// resolves to a vault path. Repair only rewrites body links; other rewrite
// operations may include frontmatter wikilinks via isPathLinkType.
func isBodyPathLinkType(linkType LinkType) bool {
	switch linkType {
	case LinkTypeWikilink, LinkTypeMarkdown:
		return true
	}
	return false
}
