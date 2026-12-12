package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ryotapoi/mdhop/internal/linkparse"
	"github.com/ryotapoi/mdhop/internal/resolution"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type ConvertOptions struct {
	ToFormat string
	DryRun   bool
	Files    []string
}

type ConvertResult struct {
	Rewritten []RewrittenLink
}

// Convert converts wikilinks and inline Markdown links by scanning files
// directly (no DB required). Reference links and definitions are unchanged.
// Wikilinks within Markdown link labels are left unchanged.
func Convert(vaultPath string, opts ConvertOptions, locations ...Locations) (*ConvertResult, error) {
	return (ConfiguredVault{vaultPath: vaultPath, locations: locations}).Convert(opts)
}

// Convert uses the configuration selected for this command.
func (v ConfiguredVault) Convert(opts ConvertOptions) (*ConvertResult, error) {
	vaultPath := v.vaultPath
	if opts.ToFormat != "wikilink" && opts.ToFormat != "markdown" {
		return nil, diagnostic.Errorf("invalid ToFormat: %q (must be wikilink or markdown)", opts.ToFormat)
	}

	rewritten, err := v.scanAndRewrite(scanRewriteOptions{
		DryRun:               opts.DryRun,
		VerifySharedRewrites: true,
		Prepare: func(mode linkmodel.WikilinkMode, diskPaths *vaultDiskPathResolver, files []vaultpath.Path, excludePaths []string, indexSkip func(disk.Path) (bool, error)) (scanRewritePlan, error) {
			if !mode.RecognizesWikilinks() {
				return scanRewritePlan{}, diagnostic.Errorf("convert is unavailable in wikilink mode off")
			}
			assetFiles, err := collectAssetFiles(vaultPath, indexSkip)
			if err != nil {
				return scanRewritePlan{}, err
			}
			assetFiles = filterBuildExcludes(assetFiles, excludePaths)
			var spellings map[vaultpath.Path]string
			if mode == linkmodel.WikilinkNearest && opts.ToFormat == "markdown" {
				assetFiles, spellings, err = nearestMarkdownConvertCandidates(diskPaths, files, assetFiles)
				if err != nil {
					return scanRewritePlan{}, err
				}
			}
			rm := resolveMapsForMode(files, assetFiles, mode, spellings)
			fileSet := make(map[vaultpath.Path]bool, len(files))
			for _, f := range files {
				fileSet[f] = true
			}
			fileScope := make(map[vaultpath.Path]bool, len(opts.Files))
			for _, f := range opts.Files {
				np := vaultpath.Normalize(f)
				if !fileSet[np] {
					return scanRewritePlan{}, fmt.Errorf("file not found or excluded: %s", f)
				}
				fileScope[np] = true
			}

			var noteNameSet, notePathSet map[string]bool
			if opts.ToFormat == "markdown" {
				noteNameSet = make(map[string]bool, len(files))
				notePathSet = make(map[string]bool, len(files))
				for _, f := range files {
					name := strings.TrimSuffix(filepath.Base(f.String()), ".md")
					noteNameSet[vaultpath.MatchKey(name)] = true
					notePathSet[vaultpath.MatchKey(f.String())] = true
				}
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
			return scanRewritePlan{Files: scanFiles, Rewrite: func(sourcePath vaultpath.Path, content []byte, _ bool) ([]rewriteEntry, error) {
				isAssetTarget := func(target string) bool {
					return !isNoteTarget(target, sourcePath.String(), noteNameSet, notePathSet)
				}
				links := conversionOccurrences(string(content), opts.ToFormat)
				var entries []rewriteEntry
				for _, lo := range links {
					var newRawLink string

					switch opts.ToFormat {
					case "wikilink":
						if linkDestinationError(sourcePath, lo.Link) != nil {
							continue
						}
						newRawLink = markdownWikilinkConversion(rm, sourcePath, lo.bodyOccurrence)
					case "markdown":
						if linkDestinationError(sourcePath, lo.Link) != nil || lo.IsBasename() && isAmbiguousBasenameLink(lo.Target(), rm) {
							continue
						}
						assetTarget := isAssetTarget
						targetPath := ""
						var resolvedPath vaultpath.Path
						if lo.Target() != "" || mode == linkmodel.WikilinkNearest && lo.IsBasename() {
							var err error
							resolvedPath, _, err = resolveExistingLink(sourcePath, lo.Link, rm)
							if err != nil {
								return nil, err
							}
							targetPath = resolvedPath.String()
							if targetPath != "" {
								// Classify the resolved path before generating Markdown so
								// rewrite preserves the actual target's extension.
								_, targetType, _ := rm.lookupLinkPath(linkPath{ExplicitNote: resolvedPath, Fallback: resolvedPath})
								assetTarget = func(string) bool { return targetType == linkmodel.NodeTypeAsset }
							} else {
								targetPath = resolveToVaultRelative(sourcePath.String(), lo.Link).String()
								if isNoteTarget(lo.Target(), sourcePath.String(), noteNameSet, notePathSet) && !strings.HasSuffix(strings.ToLower(targetPath), ".md") {
									targetPath += ".md"
								}
							}
						}
						newRawLink = convertWikilinkToMarkdown(lo.RawLink(), lo.WikiSyntax(), assetTarget, lo.InTable())
						if mode == linkmodel.WikilinkNearest && resolvedPath != (vaultpath.Path{}) {
							tail, ok := linkparse.MarkdownRawLinkTail(newRawLink, mode)
							if !ok {
								continue
							}
							destination := rootMarkdownDestination(rm, targetPath, legacyNearestMarkdownPath(rm, resolvedPath), lo.Subpath())
							if destination == "" {
								continue
							}
							newRawLink = tail.Rewrite(newRawLink, destination)
						} else if targetPath != "" {
							var targetMaps *resolveMaps
							if resolvedPath != (vaultpath.Path{}) {
								targetMaps = rm
							}
							newRawLink = rewriteRawLink(newRawLink, "", linkmodel.Markdown, targetPath, mode, targetMaps, lo.InTable())
							if mode == linkmodel.WikilinkNearest && !preservesUnresolvedTarget(rm, sourcePath, lo.Link, newRawLink) {
								continue
							}
						}
					}

					if newRawLink == lo.RawLink() || newRawLink == "" {
						continue
					}

					entries = append(entries, rewriteEntry{
						inTable:      lo.InTable(),
						rawLink:      lo.RawLink(),
						wikiSyntax:   lo.WikiSyntax(),
						linkType:     lo.LinkType(),
						lineStart:    lo.LineStart(),
						sourcePath:   sourcePath,
						newRawLink:   newRawLink,
						sourceOffset: new(lo.sourceOffset),
					})
				}
				return entries, nil
			}}, nil
		},
	})
	if err != nil {
		return nil, err
	}

	return &ConvertResult{Rewritten: rewritten}, nil
}

func nearestMarkdownConvertCandidates(diskPaths *vaultDiskPathResolver, notes, assets []vaultpath.Path) ([]vaultpath.Path, map[vaultpath.Path]string, error) {
	spellings := make(map[vaultpath.Path]string)
	keptAssets := assets[:0]
	for _, group := range []struct {
		kind  linkmodel.NodeType
		paths []vaultpath.Path
	}{{linkmodel.NodeTypeNote, notes}, {linkmodel.NodeTypeAsset, assets}} {
		for _, path := range group.paths {
			fullPath, entry, err := diskPaths.existingPathInfo(path)
			if err != nil {
				return nil, nil, err
			}
			if group.kind == linkmodel.NodeTypeAsset {
				if entry.Mode()&os.ModeSymlink != 0 {
					_, statErr := disk.Stat(fullPath)
					if isUnavailableBuildSymlinkTarget(group.kind, statErr) {
						continue
					}
				}
				keptAssets = append(keptAssets, path)
			}
			relative, err := disk.Rel(diskPaths.vaultPath, fullPath)
			if err != nil {
				return nil, nil, err
			}
			if spelling := filepath.ToSlash(relative); spelling != path.String() {
				spellings[path] = spelling
			}
		}
	}
	return keptAssets, spellings, nil
}

func legacyNearestMarkdownPath(rm *resolveMaps, path vaultpath.Path) string {
	for _, candidate := range []string{path.String(), path.String() + ".md"} {
		if resolved, _, ok := rm.lookupPath(vaultpath.Normalize(vaultpath.TrimMarkdownExtension(candidate))); ok && resolved == path {
			return candidate
		}
	}
	return path.String()
}

func markdownWikilinkConversion(rm *resolveMaps, source vaultpath.Path, original bodyOccurrence) string {
	before, _, err := resolveExistingLink(source, original.Link, rm)
	if err != nil {
		return original.RawLink()
	}
	keepsTarget := func(wiki string) bool {
		if wiki == original.RawLink() {
			return false
		}
		converted, ok := linkparse.WikiOccurrence(wiki, "", original.LineStart(), original.InTable())
		if !ok || converted.Subpath() != original.Subpath() {
			return false
		}
		after, _, err := resolveExistingLink(source, converted, rm)
		if err != nil || before != after {
			return false
		}
		if before != (vaultpath.Path{}) {
			return true
		}
		beforeName := unresolvedPathName(resolveLinkPath(source, original.Link))
		afterName := unresolvedPathName(resolveLinkPath(source, converted))
		return vaultpath.PhantomName(beforeName) == vaultpath.PhantomName(afterName)
	}
	if wiki := convertMarkdownToWikilink(original, rm.mode); keepsTarget(wiki) {
		return wiki
	}
	_, targetType, _ := rm.lookupLinkPath(linkPath{ExplicitNote: before, Fallback: before})
	if before == (vaultpath.Path{}) || targetType != linkmodel.NodeTypeNote {
		return original.RawLink()
	}
	relative, err := filepath.Rel(filepath.Dir(source.String()), before.String())
	if err != nil {
		return original.RawLink()
	}
	target := explicitWikilinkPath(filepath.ToSlash(relative))
	if wiki := markdownWikilinkCandidate(original, wikilinkTargetSpelling(target)); keepsTarget(wiki) {
		return wiki
	}
	return original.RawLink()
}

func preservesUnresolvedTarget(rm *resolveMaps, source vaultpath.Path, original linkOccur, markdown string) bool {
	tail, ok := linkparse.MarkdownRawLinkTail(markdown, linkmodel.WikilinkStrict)
	if !ok {
		return false
	}
	converted, self, ok := linkparse.MarkdownLink(markdown[tail.Start:tail.End], markdown, linkmodel.Markdown, original.LineStart())
	if !ok || self || linkDestinationError(source, converted) != nil {
		return false
	}
	path := resolveLinkPath(source, converted)
	if _, _, found := rm.lookupLinkPath(path); found {
		return false
	}
	originalName := original.Target()
	if !original.IsBasename() {
		originalName = unresolvedPathName(resolveLinkPath(source, original))
	}
	return vaultpath.PhantomName(originalName) == vaultpath.PhantomName(unresolvedPathName(path))
}

type conversionOccurrence struct {
	bodyOccurrence
	sourceOffset int
}

func conversionOccurrences(content, format string) []conversionOccurrence {
	var links, selfLinks []conversionOccurrence
	for paragraph := range linkparse.ParseBody(content, linkmodel.WikilinkStrict) {
		for _, occ := range paragraph.Occurrences {
			link := conversionOccurrence{bodyOccurrence: occ, sourceOffset: paragraph.Offset + occ.Start}
			if format == "markdown" && (occ.LinkType().IsWikilink() && occ.LinkType().Body()) && !occ.InsideMarkdownLabel {
				links = append(links, link)
			}
			if format == "wikilink" && occ.LinkType().IsInlineMarkdown() {
				if occ.SelfLink {
					selfLinks = append(selfLinks, link)
				} else {
					links = append(links, link)
				}
			}
		}
	}
	return append(links, selfLinks...)
}

// Returns the original rawLink if conversion is not possible.
func convertMarkdownToWikilink(link bodyOccurrence, mode linkmodel.WikilinkMode) string {
	target := vaultpath.TrimMarkdownExtension(link.Target())
	if link.SelfLink || mode == linkmodel.WikilinkNearest && target == "" && link.Subpath() != "" {
		return markdownWikilinkCandidate(link, "")
	}
	target = explicitWikilinkPath(target)
	if mode == linkmodel.WikilinkNearest {
		target = wikilinkTargetSpelling(target)
	}
	return markdownWikilinkCandidate(link, target)
}

func explicitWikilinkPath(target string) string {
	if !strings.HasPrefix(target, "/") && !linkparse.IsRelativePath(target) {
		return "./" + target
	}
	return target
}

func markdownWikilinkCandidate(link bodyOccurrence, wikiTarget string) string {
	rawLink := link.RawLink()
	if link.MarkdownTitle {
		return rawLink
	}
	text := rawLink[1 : link.MarkdownLabelEnd-link.Start]
	subpath, inTable := link.Subpath(), link.InTable()

	if strings.Contains(text, "]]") || strings.ContainsAny(text, "\r\n") {
		return rawLink
	}
	defaultLabel := subpath
	if wikiTarget != "" {
		defaultLabel = filepath.Base(wikiTarget)
	}

	needAlias := text != defaultLabel && text != escapeMarkdownDisplay(defaultLabel, defaultLabel)
	if needAlias && wikiTarget != "" && subpath != "" {
		fragmentLabel := defaultLabel + subpath
		needAlias = text != fragmentLabel && text != escapeMarkdownDisplay(fragmentLabel, fragmentLabel)
	}
	alias := ""
	if needAlias {
		separator := "|"
		if inTable {
			separator = `\|`
		}
		alias = separator + text
	}
	if strings.HasSuffix(alias, "]") || !linkparse.WikilinkRepresentable(wikiTarget, subpath, alias, linkmodel.Wikilink) {
		return rawLink
	}
	candidate := "[[" + wikiTarget + subpath + alias + "]]"
	if inTable && linkparse.HasTableCellSeparator(candidate) {
		return rawLink
	}
	return candidate
}

// isAssetTarget determines if a target should be treated as an asset (no .md added).
// Returns the original rawLink if conversion is not possible.
func convertWikilinkToMarkdown(rawLink, wikiSyntax string, isAssetTarget func(string) bool, inTable bool) string {
	parts := linkparse.SplitWikilinkParts(rawLink, wikiSyntax, inTable)
	if parts.Target == "" && parts.Subpath == "" && parts.Alias == "" {
		return rawLink
	}

	target, subpath := parts.Target, parts.Subpath
	alias := strings.TrimPrefix(strings.TrimPrefix(parts.Alias, `\`), "|")
	aliasSyntax := parts.SyntaxAlias[len(parts.Alias)-len(alias):]

	// Self-link: [[#Heading]] or [[#Heading|alias]]
	if target == "" && subpath != "" {
		text, syntax := subpath, parts.SyntaxSubpath
		if alias != "" {
			text, syntax = alias, aliasSyntax
		}
		return "[" + escapeMarkdownDisplay(text, syntax) + "](" + linkparse.EncodeMarkdownDestination("", subpath) + ")"
	}

	mdTarget := target
	if isAssetTarget == nil || !isAssetTarget(target) {
		if !strings.HasSuffix(strings.ToLower(target), ".md") {
			mdTarget = target + ".md"
		}
	}

	baseName := filepath.Base(target)
	text, syntax := baseName+subpath, baseName+parts.SyntaxSubpath
	if alias != "" {
		text, syntax = alias, aliasSyntax
	}

	return "[" + escapeMarkdownDisplay(text, syntax) + "](" + linkparse.EncodeMarkdownDestination(mdTarget, subpath) + ")"
}

// escapeMarkdownDisplay preserves existing punctuation escapes and escapes
// brackets that would otherwise change the outer link boundary.
func escapeMarkdownDisplay(text, syntax string) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if linkparse.MarkdownEscapeAt(text, i) {
			out.WriteString(text[i : i+2])
			i++
			continue
		}
		if syntax[i] == '[' || syntax[i] == ']' || (syntax[i] == '\\' && i+1 == len(text)) {
			out.WriteByte('\\')
		}
		out.WriteByte(text[i])
	}
	return out.String()
}

// isNoteTarget determines if a wikilink target refers to a note (vs asset).
// Rules:
// 1. No extension → note
// 2. .md extension → note
// 3. Extension exists but matches a note basename (basename link) or path → note
// 4. Otherwise → asset
func isNoteTarget(target, sourcePath string, noteNameSet, notePathSet map[string]bool) bool {
	ext := filepath.Ext(target)
	if ext == "" {
		return true
	}
	if strings.EqualFold(ext, ".md") {
		return true
	}
	if linkparse.IsBasenameLink(target) {
		return noteNameSet[vaultpath.MatchKey(target)]
	}
	// Explicit paths must match a note at that path, not a basename elsewhere.
	notePath := resolution.VaultRelative(sourcePath, target, linkparse.IsRelativePath(target))
	return notePathSet[vaultpath.MatchKey(notePath.String()+".md")]
}
