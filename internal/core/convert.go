package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
)

// ConvertOptions controls the convert operation.
type ConvertOptions struct {
	ToFormat string // "wikilink" or "markdown"
	DryRun   bool
	Files    []string // limit to these source files
}

// ConvertResult reports the outcome of the convert operation.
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
		Prepare: func(mode WikilinkMode, diskPaths *vaultDiskPathResolver, files []logicalPath, excludePaths []string, indexSkip func(disk.Path) (bool, error)) (scanRewritePlan, error) {
			if !mode.recognizesWikilinks() {
				return scanRewritePlan{}, diagnostic.Errorf("convert is unavailable in wikilink mode off")
			}
			assetFiles, err := collectAssetFiles(vaultPath, indexSkip)
			if err != nil {
				return scanRewritePlan{}, err
			}
			assetFiles = filterBuildExcludes(assetFiles, excludePaths)
			var spellings map[logicalPath]string
			if mode == WikilinkNearest && opts.ToFormat == "markdown" {
				assetFiles, spellings, err = nearestMarkdownConvertCandidates(diskPaths, files, assetFiles)
				if err != nil {
					return scanRewritePlan{}, err
				}
			}
			rm := resolveMapsForMode(files, assetFiles, mode, spellings)
			fileSet := make(map[logicalPath]bool, len(files))
			for _, f := range files {
				fileSet[f] = true
			}
			fileScope := make(map[logicalPath]bool, len(opts.Files))
			for _, f := range opts.Files {
				np := logicalPathOf(f)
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
					name := strings.TrimSuffix(filepath.Base(f.normalized), ".md")
					noteNameSet[matchKey(name)] = true
					notePathSet[matchKey(NormalizePath(f.normalized))] = true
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
			return scanRewritePlan{Files: scanFiles, Rewrite: func(sourcePath logicalPath, content []byte, _ bool) ([]rewriteEntry, error) {
				isAssetTarget := func(target string) bool {
					return !isNoteTarget(target, sourcePath.normalized, noteNameSet, notePathSet)
				}
				links := conversionOccurrences(string(content), opts.ToFormat)
				var entries []rewriteEntry
				for _, lo := range links {
					var newRawLink string

					switch opts.ToFormat {
					case "wikilink":
						if isLinkEscaping(sourcePath.normalized, lo.linkOccur) {
							continue
						}
						newRawLink = markdownWikilinkConversion(rm, sourcePath, lo.bodyOccurrence)
					case "markdown":
						if isLinkEscaping(sourcePath.normalized, lo.linkOccur) || lo.isBasename && isAmbiguousBasenameLink(lo.target, rm) {
							continue
						}
						assetTarget := isAssetTarget
						targetPath := ""
						var resolvedPath logicalPath
						if lo.target != "" || mode == WikilinkNearest && lo.isBasename {
							var err error
							resolvedPath, _, err = resolveLinkWithBackend(sourcePath, lo.linkOccur, dryLinkResolver{rm: rm})
							if err != nil {
								return nil, err
							}
							targetPath = resolvedPath.normalized
							if targetPath != "" {
								// Classify the resolved path before generating Markdown so
								// rewrite preserves the actual target's extension.
								_, targetType, _ := rm.lookupLinkPath(linkPath{explicitNote: resolvedPath, fallback: resolvedPath})
								assetTarget = func(string) bool { return targetType == NodeTypeAsset }
							} else {
								targetPath = resolveToVaultRelative(sourcePath.normalized, lo.linkOccur).normalized
								if isNoteTarget(lo.target, sourcePath.normalized, noteNameSet, notePathSet) && !strings.HasSuffix(strings.ToLower(targetPath), ".md") {
									targetPath += ".md"
								}
							}
						}
						newRawLink = convertWikilinkToMarkdown(lo.rawLink, lo.wikiSyntax, assetTarget, lo.inTable)
						if mode == WikilinkNearest && resolvedPath != (logicalPath{}) {
							tail, ok := markdownRawLinkTail(newRawLink, mode)
							if !ok {
								continue
							}
							destination := rootMarkdownDestination(rm, targetPath, legacyNearestMarkdownPath(rm, resolvedPath), lo.subpath)
							if destination == "" {
								continue
							}
							newRawLink = tail.rewrite(newRawLink, destination)
						} else if targetPath != "" {
							var targetMaps *resolveMaps
							if resolvedPath != (logicalPath{}) {
								targetMaps = rm
							}
							newRawLink = rewriteRawLink(newRawLink, "", LinkTypeMarkdown, targetPath, mode, targetMaps, lo.inTable)
							if mode == WikilinkNearest && !preservesUnresolvedTarget(rm, sourcePath, lo.linkOccur, newRawLink) {
								continue
							}
						}
					}

					if newRawLink == lo.rawLink || newRawLink == "" {
						continue
					}

					entries = append(entries, rewriteEntry{
						inTable:      lo.inTable,
						rawLink:      lo.rawLink,
						wikiSyntax:   lo.wikiSyntax,
						linkType:     lo.linkType,
						lineStart:    lo.lineStart,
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

func nearestMarkdownConvertCandidates(diskPaths *vaultDiskPathResolver, notes, assets []logicalPath) ([]logicalPath, map[logicalPath]string, error) {
	spellings := make(map[logicalPath]string)
	keptAssets := assets[:0]
	for _, group := range []struct {
		kind  NodeType
		paths []logicalPath
	}{{NodeTypeNote, notes}, {NodeTypeAsset, assets}} {
		for _, path := range group.paths {
			fullPath, entry, err := diskPaths.existingPathInfo(path)
			if err != nil {
				return nil, nil, err
			}
			if group.kind == NodeTypeAsset {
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
			if spelling := filepath.ToSlash(relative); spelling != path.normalized {
				spellings[path] = spelling
			}
		}
	}
	return keptAssets, spellings, nil
}

func legacyNearestMarkdownPath(rm *resolveMaps, path logicalPath) string {
	for _, candidate := range []string{path.normalized, path.normalized + ".md"} {
		if resolved, _, ok := rm.lookupPath(logicalPathOf(normalizeBasename(candidate))); ok && resolved == path {
			return candidate
		}
	}
	return path.normalized
}

func markdownWikilinkConversion(rm *resolveMaps, source logicalPath, original bodyOccurrence) string {
	resolver := dryLinkResolver{rm: rm}
	before, _, err := resolveLinkWithBackend(source, original.linkOccur, resolver)
	if err != nil {
		return original.rawLink
	}
	keepsTarget := func(wiki string) bool {
		if wiki == original.rawLink {
			return false
		}
		converted, ok := wikilinkOccurrence(wiki, "", original.lineStart, original.inTable)
		if !ok || converted.subpath != original.subpath {
			return false
		}
		after, _, err := resolveLinkWithBackend(source, converted, resolver)
		if err != nil || before != after {
			return false
		}
		if before != (logicalPath{}) {
			return true
		}
		beforeName := unresolvedPathName(resolveLinkPath(source, original.linkOccur))
		afterName := unresolvedPathName(resolveLinkPath(source, converted))
		return phantomKey(beforeName) == phantomKey(afterName)
	}
	if wiki := convertMarkdownToWikilink(original, rm.mode); keepsTarget(wiki) {
		return wiki
	}
	_, targetType, _ := rm.lookupLinkPath(linkPath{explicitNote: before, fallback: before})
	if before == (logicalPath{}) || targetType != NodeTypeNote {
		return original.rawLink
	}
	relative, err := filepath.Rel(filepath.Dir(source.normalized), before.normalized)
	if err != nil {
		return original.rawLink
	}
	target := explicitWikilinkPath(filepath.ToSlash(relative))
	if wiki := markdownWikilinkCandidate(original, wikilinkTargetSpelling(target)); keepsTarget(wiki) {
		return wiki
	}
	return original.rawLink
}

func preservesUnresolvedTarget(rm *resolveMaps, source logicalPath, original linkOccur, markdown string) bool {
	tail, ok := markdownRawLinkTail(markdown, WikilinkStrict)
	if !ok {
		return false
	}
	converted, self, ok := markdownLink(markdown[tail.start:tail.end], markdown, LinkTypeMarkdown, original.lineStart)
	if !ok || self || isLinkEscaping(source.normalized, converted) {
		return false
	}
	path := resolveLinkPath(source, converted)
	if _, _, found := rm.lookupLinkPath(path); found {
		return false
	}
	originalName := original.target
	if !original.isBasename {
		originalName = unresolvedPathName(resolveLinkPath(source, original))
	}
	return phantomKey(originalName) == phantomKey(unresolvedPathName(path))
}

type conversionOccurrence struct {
	bodyOccurrence
	sourceOffset int
}

func conversionOccurrences(content, format string) []conversionOccurrence {
	var links, selfLinks []conversionOccurrence
	for paragraph := range parseBody(content, WikilinkStrict) {
		for _, occ := range paragraph.occurrences {
			link := conversionOccurrence{bodyOccurrence: occ, sourceOffset: paragraph.offset + occ.start}
			if format == "markdown" && occ.linkType == LinkTypeWikilink && !occ.insideMarkdownLabel {
				links = append(links, link)
			}
			if format == "wikilink" && occ.linkType == LinkTypeMarkdown {
				if occ.selfLink {
					selfLinks = append(selfLinks, link)
				} else {
					links = append(links, link)
				}
			}
		}
	}
	return append(links, selfLinks...)
}

// convertMarkdownToWikilink converts a markdown link rawLink to wikilink format.
// Returns the original rawLink if conversion is not possible.
func convertMarkdownToWikilink(link bodyOccurrence, mode WikilinkMode) string {
	target := normalizeBasename(link.target)
	if link.selfLink || mode == WikilinkNearest && target == "" && link.subpath != "" {
		return markdownWikilinkCandidate(link, "")
	}
	target = explicitWikilinkPath(target)
	if mode == WikilinkNearest {
		target = wikilinkTargetSpelling(target)
	}
	return markdownWikilinkCandidate(link, target)
}

func explicitWikilinkPath(target string) string {
	if !strings.HasPrefix(target, "/") && !isRelativePath(target) {
		return "./" + target
	}
	return target
}

func markdownWikilinkCandidate(link bodyOccurrence, wikiTarget string) string {
	rawLink := link.rawLink
	if link.markdownTitle {
		return rawLink
	}
	text := rawLink[1 : link.markdownLabelEnd-link.start]
	subpath, inTable := link.subpath, link.inTable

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
	if strings.HasSuffix(alias, "]") || !wikilinkRepresentable(wikiTarget, subpath, alias, LinkTypeWikilink) {
		return rawLink
	}
	candidate := "[[" + wikiTarget + subpath + alias + "]]"
	if inTable && hasTableCellSeparator(candidate) {
		return rawLink
	}
	return candidate
}

// convertWikilinkToMarkdown converts a wikilink rawLink to markdown link format.
// isAssetTarget determines if a target should be treated as an asset (no .md added).
// Returns the original rawLink if conversion is not possible.
func convertWikilinkToMarkdown(rawLink, wikiSyntax string, isAssetTarget func(string) bool, inTable bool) string {
	parts := splitWikilinkParts(rawLink, wikiSyntax, inTable)
	if parts.target == "" && parts.subpath == "" && parts.alias == "" {
		return rawLink
	}

	target, subpath := parts.target, parts.subpath
	alias := strings.TrimPrefix(strings.TrimPrefix(parts.alias, `\`), "|")
	aliasSyntax := parts.syntaxAlias[len(parts.alias)-len(alias):]

	// Self-link: [[#Heading]] or [[#Heading|alias]]
	if target == "" && subpath != "" {
		text, syntax := subpath, parts.syntaxSubpath
		if alias != "" {
			text, syntax = alias, aliasSyntax
		}
		return "[" + escapeMarkdownDisplay(text, syntax) + "](" + encodeMarkdownDestination("", subpath) + ")"
	}

	// Determine if we need to add .md extension.
	mdTarget := target
	if isAssetTarget == nil || !isAssetTarget(target) {
		// It's a note — add .md if not already present.
		if !strings.HasSuffix(strings.ToLower(target), ".md") {
			mdTarget = target + ".md"
		}
	}

	// Determine display text.
	baseName := filepath.Base(target)
	text, syntax := baseName+subpath, baseName+parts.syntaxSubpath
	if alias != "" {
		text, syntax = alias, aliasSyntax
	}

	return "[" + escapeMarkdownDisplay(text, syntax) + "](" + encodeMarkdownDestination(mdTarget, subpath) + ")"
}

// escapeMarkdownDisplay preserves existing punctuation escapes and escapes
// brackets that would otherwise change the outer link boundary.
func escapeMarkdownDisplay(text, syntax string) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if markdownEscapeAt(text, i) {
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
		return true // no extension → note
	}
	if strings.EqualFold(ext, ".md") {
		return true // .md → note
	}
	if isBasenameLink(target) {
		return noteNameSet[matchKey(target)]
	}
	// Explicit paths must match a note at that path, not a basename elsewhere.
	notePath := resolveToVaultRelative(sourcePath, linkOccur{target: target, isRelative: isRelativePath(target)})
	return notePathSet[matchKey(notePath.normalized+".md")]
}
