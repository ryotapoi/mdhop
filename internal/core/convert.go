package core

import (
	"fmt"
	"path/filepath"
	"strings"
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
func Convert(vaultPath string, opts ConvertOptions, locations ...Locations) (*ConvertResult, error) {
	if opts.ToFormat != "wikilink" && opts.ToFormat != "markdown" {
		return nil, fmt.Errorf("invalid ToFormat: %q (must be wikilink or markdown)", opts.ToFormat)
	}

	result := &ConvertResult{}
	rewrites, err := scanAndRewrite(vaultPath, scanRewriteOptions{
		DryRun: opts.DryRun,
		Prepare: func(files, excludePaths []string) (scanRewritePlan, error) {
			assetFiles, err := collectAssetFiles(vaultPath, nil)
			if err != nil {
				return scanRewritePlan{}, err
			}
			rm := newResolveMaps(files, filterBuildExcludes(assetFiles, excludePaths))
			fileSet := make(map[string]bool, len(files))
			for _, f := range files {
				fileSet[f] = true
			}
			fileScope := make(map[string]bool, len(opts.Files))
			for _, f := range opts.Files {
				np := NormalizePath(f)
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
					name := strings.TrimSuffix(filepath.Base(f), ".md")
					noteNameSet[strings.ToLower(name)] = true
					notePathSet[strings.ToLower(NormalizePath(f))] = true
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
			return scanRewritePlan{Files: scanFiles, Rewrite: func(sourcePath string, content []byte) ([]rewriteEntry, error) {
				isAssetTarget := func(target string) bool {
					return !isNoteTarget(target, sourcePath, noteNameSet, notePathSet)
				}
				var links []linkOccur
				if opts.ToFormat == "wikilink" {
					links = parseLinksForConvert(string(content)).Links
				} else {
					links = parseLinks(string(content)).Links
				}
				var entries []rewriteEntry
				for _, lo := range links {
					var newRawLink string

					switch opts.ToFormat {
					case "wikilink":
						if lo.linkType != LinkTypeMarkdown {
							continue
						}
						if isLinkEscaping(sourcePath, lo) {
							continue
						}
						newRawLink = convertMarkdownToWikilink(lo.rawLink, lo.inTable)
					case "markdown":
						if lo.linkType != LinkTypeWikilink {
							continue
						}
						if isLinkEscaping(sourcePath, lo) || lo.isBasename && isAmbiguousBasenameLink(lo.target, rm) {
							continue
						}
						assetTarget := isAssetTarget
						targetPath := ""
						if lo.target != "" {
							resolvedPath, _, err := resolveLinkWithBackend(sourcePath, lo, dryLinkResolver{rm: rm})
							if err != nil {
								return nil, err
							}
							targetPath = resolvedPath
							if targetPath != "" {
								// Classify the resolved path before generating Markdown so
								// rewrite preserves the actual target's extension.
								_, targetType, _ := rm.lookupPath(targetPath)
								assetTarget = func(string) bool { return targetType == NodeTypeAsset }
							} else {
								targetPath = resolveToVaultRelative(sourcePath, lo)
								if isNoteTarget(lo.target, sourcePath, noteNameSet, notePathSet) && !strings.HasSuffix(strings.ToLower(targetPath), ".md") {
									targetPath += ".md"
								}
							}
						}
						newRawLink = convertWikilinkToMarkdown(lo.rawLink, assetTarget, lo.inTable)
						if targetPath != "" {
							newRawLink = rewriteRawLink(newRawLink, LinkTypeMarkdown, targetPath, lo.inTable)
						}
					}

					if newRawLink == lo.rawLink || newRawLink == "" {
						continue
					}

					entries = append(entries, rewriteEntry{
						inTable:    lo.inTable,
						rawLink:    lo.rawLink,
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

	// Build rewritten result entries.
	for _, re := range rewrites {
		result.Rewritten = append(result.Rewritten, RewrittenLink{
			File:    re.sourcePath,
			OldLink: re.rawLink,
			NewLink: re.newRawLink,
		})
	}

	return result, nil
}

// convertMarkdownToWikilink converts a markdown link rawLink to wikilink format.
// Returns the original rawLink if conversion is not possible.
func convertMarkdownToWikilink(rawLink string, table ...bool) string {
	text, url := extractMarkdownParts(rawLink)
	if text == "" && url == "" {
		return rawLink
	}

	// Skip URLs.
	target, subpath, external := markdownDestination(url)
	if external {
		return rawLink
	}

	if strings.Contains(text, "]]") || strings.ContainsAny(text, "\r\n") {
		return rawLink
	}
	separator := "|"
	if len(table) > 0 && table[0] {
		separator = `\|`
	}

	// Self-link: [text](#heading)
	if target == "" && subpath != "" {
		wikiTarget := subpath // e.g. "#Section"
		alias := ""
		if text != subpath && text != escapeMarkdownDisplay(subpath) {
			alias = separator + text
		}
		if !wikilinkRepresentable("", subpath, alias, LinkTypeWikilink) {
			return rawLink
		}
		if text == subpath || text == escapeMarkdownDisplay(subpath) {
			return "[[" + wikiTarget + "]]"
		}
		if len(table) > 0 && table[0] && !tableWikiAliasSafe(subpath) {
			return rawLink
		}
		return "[[" + wikiTarget + separator + text + "]]"
	}

	// Build wikilink target: strip .md for notes.
	wikiTarget := buildRewritePath(target)
	if !strings.HasPrefix(wikiTarget, "/") && !isRelativePath(wikiTarget) {
		wikiTarget = "./" + wikiTarget
	}

	// Determine if alias is needed.
	// Wikilink [[path/to/Name]] displays as "Name" (basename).
	// Wikilink [[Name#H]] displays as "Name#H" (or "Name > H" in Obsidian).
	// No alias needed if text matches either:
	//   - basename alone (e.g. text="Name" for [[Name#H]])
	//   - basename + subpath (e.g. text="Name#H" for [[Name#H]])
	baseName := filepath.Base(wikiTarget)
	needAlias := text != baseName && text != escapeMarkdownDisplay(baseName)
	if subpath != "" && (text == baseName+subpath || text == escapeMarkdownDisplay(baseName+subpath)) {
		needAlias = false
	}
	alias := ""
	if needAlias {
		alias = separator + text
	}
	if !wikilinkRepresentable(wikiTarget, subpath, alias, LinkTypeWikilink) {
		return rawLink
	}
	if needAlias {
		if len(table) > 0 && table[0] && !tableWikiAliasSafe(wikiTarget+subpath) {
			return rawLink
		}
		return "[[" + wikiTarget + subpath + separator + text + "]]"
	}
	return "[[" + wikiTarget + subpath + "]]"
}

// convertWikilinkToMarkdown converts a wikilink rawLink to markdown link format.
// isAssetTarget determines if a target should be treated as an asset (no .md added).
// Returns the original rawLink if conversion is not possible.
func convertWikilinkToMarkdown(rawLink string, isAssetTarget func(string) bool, table ...bool) string {
	parts := splitWikilinkParts(rawLink, table...)
	if parts.target == "" && parts.subpath == "" && parts.alias == "" {
		return rawLink
	}

	target, subpath := parts.target, parts.subpath
	alias := strings.TrimPrefix(strings.TrimPrefix(parts.alias, `\`), "|")

	// Self-link: [[#Heading]] or [[#Heading|alias]]
	if target == "" && subpath != "" {
		text := subpath // e.g. "#Section"
		if alias != "" {
			text = alias
		}
		return "[" + escapeMarkdownDisplay(text) + "](" + encodeMarkdownDestination("", subpath) + ")"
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
	text := baseName
	if subpath != "" {
		text = baseName + subpath
	}
	if alias != "" {
		text = alias
	}

	return "[" + escapeMarkdownDisplay(text) + "](" + encodeMarkdownDestination(mdTarget, subpath) + ")"
}

// escapeMarkdownDisplay preserves existing punctuation escapes and escapes
// brackets that would otherwise change the outer link boundary.
func escapeMarkdownDisplay(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if markdownEscapeAt(text, i) {
			out.WriteString(text[i : i+2])
			i++
			continue
		}
		if text[i] == '[' || text[i] == ']' || (text[i] == '\\' && i+1 == len(text)) {
			out.WriteByte('\\')
		}
		out.WriteByte(text[i])
	}
	return out.String()
}

// extractMarkdownParts extracts text and URL when a wikilink can retain both.
func extractMarkdownParts(rawLink string) (text, url string) {
	tail, ok := markdownRawLinkTail(rawLink)
	if !ok {
		if delimiter := markdownLooseInlineDelimiter(rawLink); delimiter >= 0 {
			var syntax inlineTailSyntax
			tail, syntax = parseMarkdownInlineTail(rawLink, delimiter+1)
			ok = syntax == strictInlineTail && tail.close == len(rawLink)-1
		}
	}
	if !ok || tail.title {
		return "", ""
	}
	return rawLink[1 : tail.open-1], rawLink[tail.start:tail.end]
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
		return noteNameSet[strings.ToLower(target)]
	}
	// Explicit paths must match a note at that path, not a basename elsewhere.
	notePath := resolveToVaultRelative(sourcePath, linkOccur{target: target, isRelative: isRelativePath(target)})
	return notePathSet[strings.ToLower(notePath+".md")]
}

// parseLinksForConvert extends parseLinks with markdown self-link support.
// Markdown self-links [text](#heading) are not captured by parseMarkdownLinks
// (which requires target != ""), so we add an extra pass.
func parseLinksForConvert(content string) parseResult {
	pr := parseLinks(content)

	lines := strings.Split(content, "\n")
	fmEnd := frontmatterEnd(lines)
	tableLines := bodyTableLines(lines, fmEnd)
	walkBodyParagraphs(lines, fmEnd, tableLines, func(lineNum int, raw string) {
		links := parseMarkdownSelfLinks(raw, lineNum)
		for i := range links {
			links[i].inTable = tableLines[links[i].lineStart]
		}
		pr.Links = append(pr.Links, links...)
	})
	return pr
}

// parseMarkdownSelfLinks uses the body parser's span model for convert-only
// inline self-links, preserving the original display bytes.
func parseMarkdownSelfLinks(raw string, lineNum int) []linkOccur {
	b := scanMarkdownBoundaries(raw, lineNum)
	var out []linkOccur
	for _, span := range markdownSpans(raw, nil, b) {
		target, subpath, external := markdownDestination(span.destination)
		if target == "" && subpath != "" && !external {
			out = append(out, linkOccur{linkType: LinkTypeMarkdown, rawLink: raw[span.start:span.end], subpath: subpath, lineStart: b.line[span.start], lineEnd: b.line[span.end-1]})
		}
	}
	return out
}
