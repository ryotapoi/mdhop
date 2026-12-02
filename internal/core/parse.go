package core

import (
	"iter"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

type linkOccur struct {
	target     string
	isBasename bool
	isRelative bool
	linkType   LinkType
	rawLink    string
	wikiSyntax string
	// frontmatterKey is set only for links parsed from YAML frontmatter.
	// Body links keep it empty and are stored as NULL in edges.frontmatter_key.
	frontmatterKey          string
	referenceTarget         string
	referenceDefinitionLine int
	inTable                 bool
	subpath                 string
	lineStart               int
	lineEnd                 int
}

type parseResult struct {
	Links []linkOccur
	Meta  []FrontmatterEntry
}

func parseLinks(content string) parseResult {
	return parseLinksWithLinkKeys(content, nil)
}

func parseLinksWithLinkKeys(content string, linkKeys []string) parseResult {
	var out []linkOccur
	lines := strings.Split(content, "\n")

	// Parse frontmatter first.
	var result parseResult
	fmEnd := frontmatterEnd(lines)
	if fmEnd > 0 {
		fm := parseFrontmatter(lines[:fmEnd+1], linkKeys)
		for _, link := range fm.links {
			out = append(out, link.linkOccur)
		}
		result.Meta = fm.meta
	}

	definitions := bodyReferenceDefinitions(lines, fmEnd)
	tableLines := bodyTableLines(lines, fmEnd)
	walkBodyParagraphs(lines, fmEnd, tableLines, func(lineNum int, raw string) {
		boundaries := scanMarkdownBoundaries(raw, lineNum)
		// Wikilinks and tags retain their physical-line grammar.
		for span := range bodyWikilinkSpans(raw, boundaries.code, lineNum) {
			if occ, ok := wikilinkOccurrence(span.raw, span.syntax, span.line, tableLines[span.line]); ok {
				out = append(out, occ)
			}
		}
		links, tagText := parseBodyMarkdown(raw, boundaries, definitions)
		for i := range links {
			links[i].inTable = tableLines[links[i].lineStart]
		}
		out = append(out, links...)
		for i, line := range strings.Split(tagText, "\n") {
			out = append(out, parseTags(line, lineNum+i)...)
		}
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].lineStart < out[j].lineStart })
	result.Links = out
	return result
}

func bodyReferenceDefinitions(lines []string, fmEnd int) map[string]markdownReferenceDefinition {
	definitions := make(map[string]markdownReferenceDefinition)
	walkBodyLines(lines, fmEnd, func(lineNum int, raw string) {
		label, def, _ := referenceDefinition(raw)
		if def.destination() != "" {
			if _, exists := definitions[label]; !exists {
				def.line = lineNum
				definitions[label] = def
			}
		}
	})
	return definitions
}

// walkBodyLines iterates physical lines outside frontmatter and fenced code.
func walkBodyLines(lines []string, fmEnd int, fn func(lineNum int, raw string)) {
	var fence fenceDelimiter
	startLine := 0
	if fmEnd > 0 {
		startLine = fmEnd + 1
	}
	for i := startLine; i < len(lines); i++ {
		lineNum := i + 1 // 1-based
		trim := strings.TrimSpace(lines[i])
		if fence.marker != 0 {
			if fence.closes(trim) {
				fence = fenceDelimiter{}
			}
			continue
		}
		if opening, ok := parseFenceOpening(trim); ok {
			fence = opening
			continue
		}
		fn(lineNum, lines[i])
	}
}

// fenceDelimiter records the marker and length of an opening fenced code
// block. A closing fence must use the same marker at least as many times and
// contain only whitespace after it.
type fenceDelimiter struct {
	marker byte
	length int
}

func parseFenceOpening(line string) (fenceDelimiter, bool) {
	if len(line) == 0 || (line[0] != '`' && line[0] != '~') {
		return fenceDelimiter{}, false
	}
	length := 0
	for length < len(line) && line[length] == line[0] {
		length++
	}
	if length < 3 {
		return fenceDelimiter{}, false
	}
	if line[0] == '`' && strings.ContainsRune(line[length:], '`') {
		return fenceDelimiter{}, false
	}
	return fenceDelimiter{marker: line[0], length: length}, true
}

func (f fenceDelimiter) closes(line string) bool {
	length := 0
	for length < len(line) && line[length] == f.marker {
		length++
	}
	return length >= f.length && strings.TrimSpace(line[length:]) == ""
}

func parseWikiLinks(line, syntax string, lineNum int, table ...bool) []linkOccur {
	var out []linkOccur
	if syntax == "" {
		syntax = line
	}
	for _, span := range wikiLinkSpans(syntax) {
		if occ, ok := wikilinkOccurrence(line[span.start:span.end], span.raw, lineNum, table...); ok {
			out = append(out, occ)
		}
	}
	return out
}

func wikilinkOccurrence(raw, syntax string, line int, table ...bool) (linkOccur, bool) {
	parts := splitWikilinkParts(raw, syntax, table...)
	if parts.target == "" && parts.subpath == "" {
		return linkOccur{}, false
	}
	occ := linkOccur{
		linkType:   LinkTypeWikilink,
		rawLink:    raw,
		wikiSyntax: wikiSyntaxIfMasked(raw, syntax),
		inTable:    len(table) > 0 && table[0],
		subpath:    parts.subpath,
		lineStart:  line,
		lineEnd:    line,
	}
	if parts.target != "" {
		occ.target = normalizeBasename(parts.target)
		occ.isBasename = isBasenameLink(parts.target)
		occ.isRelative = isRelativePath(parts.target)
	}
	return occ, true
}

type bodyWikilinkSpan struct {
	bodyLinkSpan
	raw, syntax string
	line        int
}

func bodyWikilinkSpans(raw, syntax string, line int) iter.Seq[bodyWikilinkSpan] {
	return func(yield func(bodyWikilinkSpan) bool) {
		offset := 0
		for maskedLine := range strings.SplitSeq(syntax, "\n") {
			for _, span := range wikiLinkSpans(maskedLine) {
				start, end := offset+span.start, offset+span.end
				if !yield(bodyWikilinkSpan{bodyLinkSpan{start, end}, raw[start:end], span.raw, line}) {
					return
				}
			}
			offset += len(maskedLine) + 1
			line++
		}
	}
}

type wikiLinkSpan struct {
	raw        string
	start, end int
}

func wikiLinkSpans(line string) []wikiLinkSpan {
	var spans []wikiLinkSpan
	for offset := 0; ; {
		start := strings.Index(line[offset:], "[[")
		if start < 0 {
			return spans
		}
		start += offset
		close := strings.Index(line[start+2:], "]]")
		if close < 0 {
			return spans
		}
		end := start + 2 + close + 2
		inner := line[start+2 : end-2]
		name := splitAlias(inner)
		target, subpath := extractSubpath(name)
		if target != "" || subpath != "" {
			spans = append(spans, wikiLinkSpan{raw: line[start:end], start: start, end: end})
		}
		offset = end
	}
}

func parseMarkdownLinks(line string, lineNum int) []linkOccur {
	boundaries := scanMarkdownBoundaries(line, lineNum)
	links, _ := parseBodyMarkdown(line, boundaries, nil)
	return links
}

func maskWikiLinks(line string) string {
	masked := []byte(line)
	for _, span := range wikiLinkSpans(line) {
		for i := span.start; i < span.end; i++ {
			masked[i] = ' '
		}
	}
	return string(masked)
}

// isTagRune reports whether r is allowed in a tag body (blacklist approach, Obsidian-compatible).
func isTagRune(r rune) bool {
	if r <= 0x20 || unicode.IsSpace(r) {
		return false
	}
	switch r {
	case '\'', '"', '!', '#', '$', '%', '&', '(', ')', '*', '+', ',', '.', ':', ';',
		'<', '=', '>', '?', '@', '^', '{', '|', '}', '~', '[', ']', '\\', '`':
		return false
	}
	if r >= 0x2000 && r <= 0x206F {
		return false
	}
	if r >= 0x2E00 && r <= 0x2E7F {
		return false
	}
	return true
}

// isTagFirstRune reports whether r is allowed as the first character of a tag.
// Digits and '/' are not allowed at the start.
func isTagFirstRune(r rune) bool {
	return isTagRune(r) && !unicode.IsDigit(r) && r != '/'
}

func parseTags(line string, lineNum int) []linkOccur {
	var out []linkOccur
	for span := range bodyTagSpans(line) {
		raw := tagRawLink(line[span.start:span.end])
		out = append(out, linkOccur{
			target:    raw,
			linkType:  LinkTypeTag,
			rawLink:   raw,
			lineStart: lineNum,
			lineEnd:   lineNum,
		})
	}
	return out
}

// tagRawLink returns the indexed rawLink of tag text, replacing each invalid
// UTF-8 byte with one U+FFFD.
func tagRawLink(text string) string {
	if utf8.ValidString(text) {
		return strings.Clone(text)
	}
	return string([]rune(text))
}

func bodyTagSpans(line string) iter.Seq[bodyLinkSpan] {
	return func(yield func(bodyLinkSpan) bool) {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# ") || trimmed == "#" {
			return
		}
		for start, r := range line {
			if r != '#' {
				continue
			}
			if before, _ := utf8.DecodeLastRuneInString(line[:start]); start != 0 && !unicode.IsSpace(before) {
				continue
			}
			bodyStart := start + 1
			first, size := utf8.DecodeRuneInString(line[bodyStart:])
			if size == 0 || !isTagFirstRune(first) {
				continue
			}
			end := len(line)
			rest := bodyStart + size
			for offset, next := range line[rest:] {
				if !isTagRune(next) {
					end = rest + offset
					break
				}
			}
			tag := strings.TrimRight(line[start:end], "/")
			for offset := range tag {
				if tag[offset] == '/' && !yield(bodyLinkSpan{start, start + offset}) {
					return
				}
			}
			if !yield(bodyLinkSpan{start, start + len(tag)}) {
				return
			}
		}
	}
}

func splitAlias(input string) string {
	if idx := strings.Index(input, "|"); idx != -1 {
		return input[:idx]
	}
	return input
}

// wikilinkParts contains the structural pieces of a raw wikilink.
// alias retains its separator ("|", or "\|" in a table) so callers can preserve
// an explicitly empty alias when reconstructing their own syntax.
type wikilinkParts struct {
	target        string
	subpath       string
	syntaxSubpath string
	alias         string
	syntaxAlias   string
}

// splitWikilinkParts strips wikilink wrappers and splits its target, subpath,
// and alias. It intentionally does not apply any path or extension policy.
func splitWikilinkParts(rawLink, syntax string, table ...bool) wikilinkParts {
	if syntax == "" {
		syntax = rawLink
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(rawLink, "[["), "]]")
	syntaxInner := strings.TrimSuffix(strings.TrimPrefix(syntax, "[["), "]]")
	aliasStart := len(splitAlias(syntaxInner))
	if len(table) > 0 && table[0] && aliasStart > 0 && aliasStart < len(syntaxInner) && syntaxInner[aliasStart-1] == '\\' {
		aliasStart--
	}
	target, syntaxSubpath := extractSubpath(syntaxInner[:aliasStart])
	return wikilinkParts{
		target:        target,
		subpath:       inner[len(target):aliasStart],
		syntaxSubpath: syntaxSubpath,
		alias:         inner[aliasStart:],
		syntaxAlias:   syntaxInner[aliasStart:],
	}
}

func wikiSyntaxIfMasked(raw, syntax string) string {
	if syntax == raw {
		return ""
	}
	return syntax
}

// extractSubpath splits "target#subpath" into (target, "#subpath").
// Returns (input, "") if no subpath.
func extractSubpath(input string) (string, string) {
	if idx := strings.Index(input, "#"); idx != -1 {
		return input[:idx], input[idx:]
	}
	return input, ""
}

func normalizeBasename(input string) string {
	lower := strings.ToLower(input)
	if strings.HasSuffix(lower, ".md") && len(input) >= 3 {
		return input[:len(input)-3]
	}
	return input
}

func isBasenameLink(target string) bool {
	if strings.HasPrefix(target, "./") || strings.HasPrefix(target, "../") || strings.HasPrefix(target, "/") {
		return false
	}
	return !strings.Contains(target, "/")
}

func isRelativePath(target string) bool {
	return strings.HasPrefix(target, "./") || strings.HasPrefix(target, "../")
}

func isURL(target string) bool {
	lower := strings.ToLower(target)
	if strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(lower, "ftp:") {
		return true
	}

	// A hierarchical URI has a valid scheme followed by ://. Keep opaque
	// schemes other than the explicitly supported mailto and ftp internal so
	// colon-containing note names retain their existing interpretation.
	schemeEnd := strings.Index(lower, "://")
	return schemeEnd > 0 && isURIScheme(lower[:schemeEnd])
}

func isURIScheme(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isASCIILetter(s[i]) && (i == 0 || !isURISchemeByte(s[i])) {
			return false
		}
	}
	return true
}

func isURISchemeByte(b byte) bool {
	return isASCIILetter(b) || (b >= '0' && b <= '9') || b == '+' || b == '-' || b == '.'
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
