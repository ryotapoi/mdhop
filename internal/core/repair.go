package core

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type RepairOptions struct {
	DryRun  bool
	Path    []string
	Exclude []string
}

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
		Prepare: func(mode linkmodel.WikilinkMode, diskPaths *vaultDiskPathResolver, files []vaultpath.Path, excludePaths []string, indexSkip func(disk.Path) (bool, error)) (scanRewritePlan, error) {
			pathSetLower := make(map[string]bool, len(files))
			basenameMap := make(map[vaultpath.NoteKey][]string)
			for _, f := range files {
				pathSetLower[vaultpath.MatchKey(f.String())] = true
				key := vaultpath.ParseNoteName(filepath.Base(f.String()))
				basenameMap[key] = append(basenameMap[key], f.String())
			}
			assetFiles, err := collectAssetFiles(vaultPath, indexSkip)
			if err != nil {
				return scanRewritePlan{}, err
			}
			assetFiles = filterBuildExcludes(assetFiles, excludePaths)
			rm := newResolveMaps(files, assetFiles)
			assetBasenames := make(map[vaultpath.AssetBasenameKey][]string)
			for _, f := range assetFiles {
				key := vaultpath.AssetBasename(f)
				assetBasenames[key] = append(assetBasenames[key], f.String())
			}
			pathExists := func(sourcePath vaultpath.Path, link linkOccur) bool {
				if link.linkType.IsInlineMarkdown() || mode.UsesNearestBasename() {
					_, _, found := rm.lookupLinkPath(resolveLinkPath(sourcePath, link))
					return found
				}
				return !isLinkBrokenForScan(sourcePath.String(), link, pathSetLower)
			}
			var scanFiles []vaultpath.Path
			for _, f := range files {
				if pathMatchesFilters(f.String(), opts.Path, opts.Exclude) {
					scanFiles = append(scanFiles, f)
				}
			}
			skippedSet := make(map[string]bool)
			return scanRewritePlan{Files: scanFiles, Rewrite: func(sourcePath vaultpath.Path, content []byte, reportSkipped bool) ([]rewriteEntry, error) {
				links := parseLinksWithLinkKeys(string(content), nil, mode).Links
				var entries []rewriteEntry
				for _, lo := range links {
					if !lo.linkType.Body() || !lo.linkType.Rewritable() {
						continue
					}
					if lo.isSelfLink() {
						continue
					}
					if lo.isBasename {
						continue
					}

					if isLinkEscaping(sourcePath.String(), lo) ||
						pathExists(sourcePath, lo) ||
						linkTargetExistsRaw(diskPaths, sourcePath.String(), lo) {
						continue
					}

					target := lo.target
					if lo.linkType.IsInlineMarkdown() {
						target = vaultpath.TrimMarkdownExtension(target)
					}
					bn := filepath.Base(target)
					candidates := basenameMap[vaultpath.MatchNoteBasename(bn)]
					if len(candidates) == 0 && (lo.linkType.IsInlineMarkdown() || mode.UsesNearestBasename()) {
						candidates = assetBasenames[vaultpath.MatchAssetBasename(bn)]
					}

					if len(candidates) >= 2 {
						key := sourcePath.String() + "\x00" + lo.rawLink
						if reportSkipped && !skippedSet[key] {
							skippedSet[key] = true
							sorted := make([]string, len(candidates))
							copy(sorted, candidates)
							sort.Strings(sorted)
							result.Skipped = append(result.Skipped, SkippedLink{
								File:       sourcePath.String(),
								RawLink:    lo.rawLink,
								Basename:   bn,
								Candidates: sorted,
							})
						}
						continue
					}

					targetPath := bn + ".md"
					if lo.linkType.IsInlineMarkdown() && filepath.Ext(bn) != "" {
						targetPath = bn
					}
					if lo.linkType.IsInlineMarkdown() && len(candidates) == 1 {
						targetPath = candidates[0]
					}
					var newRawLink string
					if mode == linkmodel.WikilinkNearest && (lo.linkType.IsWikilink() && lo.linkType.Body()) && len(candidates) == 1 {
						newRawLink = rewriteWikilinkPath(lo.rawLink, lo.wikiSyntax, lo.linkType, wikilinkTargetSpelling(bn), lo.inTable)
					} else {
						var targetMaps *resolveMaps
						if lo.linkType.IsInlineMarkdown() && len(candidates) == 1 {
							targetMaps = rm
						}
						newRawLink = rewriteRawLink(lo.rawLink, lo.wikiSyntax, lo.linkType, targetPath, mode, targetMaps, lo.inTable)
					}
					if newRawLink == lo.rawLink || lo.linkType.IsInlineMarkdown() && newRawLink == "" {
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

func isLinkBrokenForScan(sourcePath string, lo linkOccur, pathSetLower map[string]bool) bool {
	target := lo.target

	var resolved string
	if lo.isRelative {
		resolved = vaultpath.Normalize(filepath.Join(filepath.Dir(sourcePath), target)).String()
	} else if strings.HasPrefix(target, "/") {
		resolved = strings.TrimPrefix(target, "/")
	} else {
		resolved = target
	}

	lower := vaultpath.MatchKey(resolved)
	if pathSetLower[lower] {
		return false
	}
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
	if lo.linkType.IsInlineMarkdown() {
		if fallback := resolveLinkPath(vaultpath.Normalize(sourcePath), lo).fallback; fallback != resolved {
			return repairPathExists(diskPaths, fallback)
		}
	}
	return false
}

func repairPathExists(diskPaths *vaultDiskPathResolver, path vaultpath.Path) bool {
	if _, err := diskPaths.existingPath(path); err == nil {
		return true
	}
	if strings.HasSuffix(vaultpath.MatchKey(path.String()), ".md") {
		return false
	}
	_, err := diskPaths.existingPath(vaultpath.Normalize(path.String() + ".md"))
	return err == nil
}
