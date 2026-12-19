package linkparse

import (
	"iter"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type Link struct {
	target                  string
	isBasename              bool
	isRelative              bool
	linkType                linkmodel.LinkType
	rawLink                 string
	wikiSyntax              string
	frontmatterKey          string
	referenceTarget         string
	referenceDefinitionLine int
	inTable                 bool
	subpath                 string
	lineStart               int
	lineEnd                 int
}

type Result struct {
	Links []Link
	Meta  []FrontmatterEntry
}

func ParseStrict(content string) Result {
	return Parse(content, nil, linkmodel.WikilinkStrict)
}

func Parse(content string, linkKeys []string, mode linkmodel.WikilinkMode) Result {
	var out []Link
	lines := strings.Split(content, "\n")

	var result Result
	fmEnd := FrontmatterEnd(lines)
	if fmEnd > 0 {
		fm := ParseFrontmatter(lines[:fmEnd+1], linkKeys, mode)
		for _, link := range fm.links {
			out = append(out, link.Link)
		}
		result.Meta = fm.Meta
	}

	for paragraph := range ParseBodyBlocks(ScanBodyBlocks(content, lines, fmEnd, nil), mode) {
		for _, occ := range paragraph.Occurrences {
			if !occ.SelfLink {
				out = append(out, occ.Link)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].lineStart < out[j].lineStart })
	result.Links = out
	return result
}

type fenceDelimiter struct {
	marker byte
	length int
}

func parseFenceOpening(line string) (fenceDelimiter, bool) {
	line = unindentFenceLine(line)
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
	line = strings.TrimSpace(unindentFenceLine(line))
	length := 0
	for length < len(line) && line[length] == f.marker {
		length++
	}
	return length >= f.length && length == len(line)
}

func unindentFenceLine(line string) string {
	text, indent := blockIndent(line)
	if indent >= 4 {
		return ""
	}
	return text
}

func ParseWikiLinks(line, syntax string, lineNum int, table ...bool) []Link {
	var out []Link
	if syntax == "" {
		syntax = line
	}
	for _, span := range wikiLinkSpans(syntax) {
		if occ, ok := WikiOccurrence(line[span.start:span.end], span.Raw, lineNum, table...); ok {
			out = append(out, occ)
		}
	}
	return out
}

func WikiOccurrence(raw, syntax string, line int, table ...bool) (Link, bool) {
	parts := SplitWikilinkParts(raw, syntax, table...)
	if parts.Target == "" && parts.Subpath == "" {
		return Link{}, false
	}
	occ := Link{
		linkType:   linkmodel.Wikilink,
		rawLink:    raw,
		wikiSyntax: WikiSyntaxIfMasked(raw, syntax),
		inTable:    len(table) > 0 && table[0],
		subpath:    parts.Subpath,
		lineStart:  line,
		lineEnd:    line,
	}
	if parts.Target != "" {
		occ.target = vaultpath.TrimMarkdownExtension(parts.Target)
		occ.isBasename = IsBasenameLink(parts.Target)
		occ.isRelative = IsRelativePath(parts.Target)
	}
	return occ, true
}

type bodyWikilinkSpan struct {
	BodyLinkSpan
	Raw, Syntax string
	Line        int
}

func BodyWikilinkSpans(raw, syntax string, line int) iter.Seq[bodyWikilinkSpan] {
	return func(yield func(bodyWikilinkSpan) bool) {
		offset := 0
		for maskedLine := range strings.SplitSeq(syntax, "\n") {
			for _, span := range wikiLinkSpans(maskedLine) {
				start, end := offset+span.start, offset+span.end
				if !yield(bodyWikilinkSpan{BodyLinkSpan{start, end}, raw[start:end], span.Raw, line}) {
					return
				}
			}
			offset += len(maskedLine) + 1
			line++
		}
	}
}

type wikiLinkSpan struct {
	Raw        string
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
			spans = append(spans, wikiLinkSpan{Raw: line[start:end], start: start, end: end})
		}
		offset = end
	}
}

func ParseMarkdownLinks(raw string, lineNum int, mode linkmodel.WikilinkMode) []Link {
	p := ParseBodyParagraph(BodyParagraphSource{Raw: raw, Line: lineNum}, nil, mode)
	var links []Link
	for _, occ := range p.Occurrences {
		if !occ.SelfLink && occ.linkType.UsesMarkdownDestination() {
			links = append(links, occ.Link)
		}
	}
	return links
}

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

func isTagFirstRune(r rune) bool {
	return isTagRune(r) && !unicode.IsDigit(r) && r != '/'
}

func tagRawLink(text string) string {
	if utf8.ValidString(text) {
		return strings.Clone(text)
	}
	return string([]rune(text))
}

func bodyTagSpans(line string) iter.Seq[BodyLinkSpan] {
	return func(yield func(BodyLinkSpan) bool) {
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
				if tag[offset] == '/' && !yield(BodyLinkSpan{start, start + offset}) {
					return
				}
			}
			if !yield(BodyLinkSpan{start, start + len(tag)}) {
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

type WikilinkParts struct {
	Target        string
	Subpath       string
	SyntaxSubpath string
	Alias         string
	SyntaxAlias   string
}

func SplitWikilinkParts(rawLink, syntax string, table ...bool) WikilinkParts {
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
	return WikilinkParts{
		Target:        target,
		Subpath:       inner[len(target):aliasStart],
		SyntaxSubpath: syntaxSubpath,
		Alias:         inner[aliasStart:],
		SyntaxAlias:   syntaxInner[aliasStart:],
	}
}

func WikiSyntaxIfMasked(raw, syntax string) string {
	if syntax == raw {
		return ""
	}
	return syntax
}

func extractSubpath(input string) (string, string) {
	if idx := strings.Index(input, "#"); idx != -1 {
		return input[:idx], input[idx:]
	}
	return input, ""
}

func IsBasenameLink(target string) bool {
	if strings.HasPrefix(target, "./") || strings.HasPrefix(target, "../") || strings.HasPrefix(target, "/") {
		return false
	}
	return !strings.Contains(target, "/")
}

func IsRelativePath(target string) bool {
	return strings.HasPrefix(target, "./") || strings.HasPrefix(target, "../")
}

func IsURL(target string) bool {
	lower := strings.ToLower(target)
	if strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(lower, "ftp:") {
		return true
	}

	schemeEnd := strings.Index(lower, "://")
	return schemeEnd > 0 && IsURIScheme(lower[:schemeEnd])
}

func IsURIScheme(s string) bool {
	for i := 0; i < len(s); i++ {
		if !IsASCIILetter(s[i]) && (i == 0 || !IsURISchemeByte(s[i])) {
			return false
		}
	}
	return true
}

func IsURISchemeByte(b byte) bool {
	return IsASCIILetter(b) || (b >= '0' && b <= '9') || b == '+' || b == '-' || b == '.'
}

func IsASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func (link Link) Target() string               { return link.target }
func (link Link) IsBasename() bool             { return link.isBasename }
func (link Link) IsRelative() bool             { return link.isRelative }
func (link Link) LinkType() linkmodel.LinkType { return link.linkType }
func (link Link) RawLink() string              { return link.rawLink }
func (link Link) WikiSyntax() string           { return link.wikiSyntax }
func (link Link) FrontmatterKey() string       { return link.frontmatterKey }
func (link Link) ReferenceTarget() string      { return link.referenceTarget }
func (link Link) ReferenceDefinitionLine() int { return link.referenceDefinitionLine }
func (link Link) InTable() bool                { return link.inTable }
func (link Link) Subpath() string              { return link.subpath }
func (link Link) LineStart() int               { return link.lineStart }
func (link Link) LineEnd() int                 { return link.lineEnd }

func MarkdownTargetIsRelative(target string) bool {
	return target != "" && !strings.HasPrefix(target, "/")
}

func (link Link) IsSelfLink() bool { return link.target == "" && link.subpath != "" }
