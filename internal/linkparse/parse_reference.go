package linkparse

import (
	"strings"
	"unicode"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

type MarkdownInlineTail struct {
	Open, Start, End, Close int
	Title                   bool
}

type inlineTailSyntax uint8

const (
	legacyInlineTail inlineTailSyntax = iota
	strictInlineTail
	invalidInlineTail
)

func parseMarkdownInlineTail(raw string, open int) (MarkdownInlineTail, inlineTailSyntax) {
	rest := raw[open+1:]
	start := len(raw) - len(strings.TrimLeft(rest, " \t"))
	if start == len(raw) {
		return MarkdownInlineTail{}, legacyInlineTail
	}
	if raw[start] == '<' {
		close := markdownAngleEnd(raw, start)
		if close < 0 {
			return MarkdownInlineTail{}, legacyInlineTail
		}
		return parseInlineTailAfterDestination(raw, open, start+1, close, close+1)
	}

	end, _ := scanMarkdownBare(raw, start, false)
	if end >= 0 {
		tail, syntax := parseInlineTailAfterDestination(raw, open, start, end, end)
		if syntax != legacyInlineTail {
			return tail, syntax
		}
	}
	close, title := scanMarkdownBare(raw, start, true)
	if title < 0 {
		return MarkdownInlineTail{}, legacyInlineTail
	}
	if close < 0 || close == len(raw) || markdownTitleEnd(raw, title) < 0 {
		return MarkdownInlineTail{}, invalidInlineTail
	}
	end = len(strings.TrimRight(raw[:title], " \t"))
	return MarkdownInlineTail{open, start, end, close, true}, strictInlineTail
}

func parseInlineTailAfterDestination(raw string, open, start, end, after int) (MarkdownInlineTail, inlineTailSyntax) {
	rest := strings.TrimLeft(raw[after:], " \t")
	title := len(raw) - len(rest)
	if rest == "" {
		return MarkdownInlineTail{}, legacyInlineTail
	}
	if raw[title] == ')' {
		return MarkdownInlineTail{open, start, end, title, false}, strictInlineTail
	}
	if title == after {
		return MarkdownInlineTail{}, legacyInlineTail
	}
	titleEnd := markdownTitleEnd(raw, title)
	if titleEnd < 0 {
		if raw[title] == '(' {
			close, _ := scanMarkdownBare(raw, title+1, true)
			if close < 0 || close == len(raw) || strings.HasPrefix(strings.TrimLeft(raw[close+1:], " \t"), ")") {
				return MarkdownInlineTail{}, invalidInlineTail
			}
		}
		return MarkdownInlineTail{}, legacyInlineTail
	}
	rest = strings.TrimLeft(raw[titleEnd+1:], " \t")
	if !strings.HasPrefix(rest, ")") {
		if raw[title] == '(' && (rest == "" || rest == "\r") {
			return MarkdownInlineTail{}, invalidInlineTail
		}
		return MarkdownInlineTail{}, legacyInlineTail
	}
	return MarkdownInlineTail{open, start, end, len(raw) - len(rest), true}, strictInlineTail
}

func scanLegacyRawMarkdownTail(raw string, code []byte, open int, mode linkmodel.WikilinkMode) (MarkdownInlineTail, bool) {
	close, _ := scanMarkdownBare(raw, open+1, true)
	if close < 0 || close == len(raw) || mode.RecognizesWikilinks() && strings.Contains(raw[open+1:close], "[[") ||
		!hasMaskedBacktick(raw[open+1:close+1], string(code[open+1:close+1])) {
		return MarkdownInlineTail{}, false
	}
	return legacyMarkdownTail(raw, open, close), true
}

func (tail MarkdownInlineTail) overridesMask(raw string, code []byte) bool {

	return tail.Title || tail.angleWrapped(raw) || strings.Contains(raw[tail.Open+1:tail.Close], "[[") ||
		hasMaskedBacktick(raw[tail.Open+1:tail.Close+1], string(code[tail.Open+1:tail.Close+1]))
}

func scanMarkdownBare(raw string, start int, allowSpaces bool) (end, terminalTitle int) {
	depth := 0
	terminalTitle = -1
	for i := start; i < len(raw); i++ {
		c := raw[i]
		if c == '\r' || c == '\n' {
			return -1, terminalTitle
		}
		if !allowSpaces && (c <= ' ' || c == 0x7f) {
			if depth == 0 {
				return i, -1
			}
			return -1, -1
		}
		if allowSpaces && depth == 0 && c != ')' && c != ' ' && c != '\t' {
			terminalTitle = -1
			if c == '(' && i > start && (raw[i-1] == ' ' || raw[i-1] == '\t') {
				terminalTitle = i
			}
		}
		if MarkdownEscapeAt(raw, i) {
			i++
			continue
		}
		switch c {
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return i, terminalTitle
			}
			depth--
		}
	}
	if depth != 0 {
		return -1, terminalTitle
	}
	return len(raw), terminalTitle
}

func markdownAngleEnd(raw string, start int) int {
	for i := start + 1; i < len(raw); i++ {
		if MarkdownEscapeAt(raw, i) {
			i++
			continue
		}
		switch raw[i] {
		case '<', '\r', '\n':
			return -1
		case '>':
			return i
		}
	}
	return -1
}

func markdownTitleEnd(raw string, start int) int {
	open, close := raw[start], raw[start]
	switch open {
	case '(':
		close = ')'
	case '"', '\'':
	default:
		return -1
	}
	for i := start + 1; i < len(raw); i++ {
		if MarkdownEscapeAt(raw, i) {
			i++
			continue
		}
		if raw[i] == close {
			return i
		}
		if raw[i] == '\r' || raw[i] == '\n' || open == '(' && raw[i] == open {
			return -1
		}
	}
	return -1
}

func MarkdownRawLinkTail(raw string, mode linkmodel.WikilinkMode) (MarkdownInlineTail, bool) {
	if !strings.HasPrefix(raw, "[") {
		return MarkdownInlineTail{}, false
	}
	boundaries := ScanMarkdownBoundaries(raw, 1, mode)
	delimiter := boundaries.Close[0]
	if delimiter < 0 || delimiter+1 >= len(raw) || raw[delimiter+1] != '(' {
		return MarkdownInlineTail{}, false
	}
	open := delimiter + 1
	tail, ok := boundaries.tails[open]
	if !ok && boundaries.legacyInlineClose(raw, open) == len(raw)-1 {
		tail, ok = legacyMarkdownTail(raw, open, len(raw)-1), true
	}
	return tail, ok && tail.Close == len(raw)-1
}

func legacyMarkdownTail(raw string, open, close int) MarkdownInlineTail {
	destination := raw[open+1 : close]
	start := close - len(strings.TrimLeftFunc(destination, unicode.IsSpace))
	end := start + len(strings.TrimRightFunc(raw[start:close], unicode.IsSpace))
	return MarkdownInlineTail{open, start, end, close, false}
}

func (tail MarkdownInlineTail) angleWrapped(raw string) bool {
	return raw[tail.Start-1] == '<'
}

func (tail MarkdownInlineTail) Rewrite(raw, destination string) string {
	if tail.Title || tail.angleWrapped(raw) {
		return raw[:tail.Start] + destination + raw[tail.End:]
	}
	return raw[:tail.Open+1] + destination + ")"
}

func normalizeReferenceLabel(label string) string {
	return strings.ToLower(strings.Join(strings.FieldsFunc(label, func(r rune) bool { return r == ' ' || r == '\t' || r == '\r' || r == '\n' }), " "))
}

func (source BodyParagraphSource) referenceLabel(open, close, startLine int) string {
	label := source.Raw[open+1 : close]
	if source.quoteMarkers == nil {
		return label
	}
	first, continuations, multiline := strings.Cut(label, "\n")
	lineIndex := startLine - source.Line
	if !multiline || source.quoteMarkers[lineIndex] < 0 {
		return label
	}
	var unquoted strings.Builder
	unquoted.WriteString(first)
	for line := range strings.SplitSeq(continuations, "\n") {
		lineIndex++
		marker := source.quoteMarkers[lineIndex]
		if marker < 0 {
			return label
		}
		unquoted.WriteByte('\n')
		unquoted.WriteString(line[marker+1:])
	}
	return unquoted.String()
}

type markdownReferenceDefinition struct {
	Raw                string
	Start, End, Line   int
	ParenthesizedTitle bool
}

func (d markdownReferenceDefinition) Destination() string {
	return d.Raw[d.Start:d.End]
}

func ReferenceDefinition(raw string) (label string, def markdownReferenceDefinition, definition bool) {
	line := strings.TrimSuffix(raw, "\r")
	i := 0
	for i < len(line) && line[i] == ' ' {
		i++
	}
	if i > 3 || i == len(line) || line[i] != '[' {
		return
	}
	end, valid := referenceBracketEnd(line, i)
	if end < 0 || end+1 >= len(line) || line[end+1] != ':' {
		return
	}
	definition = true
	if !valid {
		return
	}
	label = normalizeReferenceLabel(line[i+1 : end])
	if label == "" {
		return
	}
	rest := strings.TrimLeft(line[end+2:], " \t")
	if rest == "" {
		return
	}
	start := len(line) - len(rest)
	var tail string
	if rest[0] == '<' {
		close := markdownAngleEnd(rest, 0)
		if close < 0 {
			return
		}
		start, end, tail = start+1, start+close, rest[close+1:]
	} else {
		depth, j := 0, 0
		for ; j < len(rest) && rest[j] != ' ' && rest[j] != '\t'; j++ {
			if MarkdownEscapeAt(rest, j) {
				j++
				continue
			}
			switch rest[j] {
			case '(':
				depth++
			case ')':
				depth--
				if depth < 0 {
					return
				}
			case '<', '>':
				return
			}
		}
		if depth != 0 {
			return
		}
		end, tail = start+j, rest[j:]
	}
	if strings.ContainsAny(line[start:end], "\r\n") {
		return
	}
	parenthesizedTitle := false
	if tail != "" {
		if tail[0] != ' ' && tail[0] != '\t' {
			return
		}
		tail = strings.TrimSpace(tail)
		if tail != "" {
			if markdownTitleEnd(tail, 0) != len(tail)-1 {
				return
			}
			parenthesizedTitle = tail[0] == '('
		}
	}
	return label, markdownReferenceDefinition{Raw: line, Start: start, End: end, ParenthesizedTitle: parenthesizedTitle}, true
}

func MarkdownEscapeAt(line string, i int) bool {
	return line[i] == '\\' && i+1 < len(line) && asciiPunctuation(line[i+1])
}

func referenceBracketEnd(line string, start int) (int, bool) {
	depth, valid := 1, true
	for i := start + 1; i < len(line); i++ {
		switch line[i] {
		case '\\':
			valid = false
			if MarkdownEscapeAt(line, i) {
				i++
			}
		case '[':
			depth++
			valid = false
		case ']':
			depth--
			if depth == 0 {
				return i, valid
			}
		}
	}
	return -1, false
}

func MarkdownOccurrence(destination, raw string, typ linkmodel.LinkType, line int) (Link, bool) {
	link, self, ok := MarkdownLink(destination, raw, typ, line)
	return link, ok && !self
}

func MarkdownLink(destination, raw string, typ linkmodel.LinkType, line int) (Link, bool, bool) {
	if !typ.UsesMarkdownDestination() {
		return Link{}, false, false
	}
	target, subpath, external := MarkdownDestination(destination)
	if external || target == "" && (!typ.IsInlineMarkdown() || subpath == "") {
		return Link{}, false, false
	}
	occ := Link{target: target, isRelative: MarkdownTargetIsRelative(target), linkType: typ, rawLink: raw, subpath: subpath, lineStart: line, lineEnd: line}
	if typ.HasReferenceDefinition() {
		occ.referenceTarget = destination
	}
	return occ, target == "", true
}

type markdownBoundaries struct {
	Code         string
	text         string
	Close        []int
	valid        []bool
	Line         []int
	tails        map[int]MarkdownInlineTail
	invalidTails map[int]bool
}

func (b markdownBoundaries) legacyInlineClose(raw string, open int) int {
	if b.invalidTails[open] {
		return -1
	}
	close := b.Close[open]
	if close >= 0 {
		code := b.Code[open+1 : close]
		if code != b.text[open+1:close] || hasMaskedBacktick(raw[open+1:close], code) {
			return -1
		}
	}
	return close
}

func hasMaskedBacktick(raw, clean string) bool {
	return strings.ContainsRune(raw, '`') && raw != clean
}

type markdownParen struct {
	Open       int
	inlineTail bool
}

func copyMarkdownText(text, code []byte, mode linkmodel.WikilinkMode) {
	copy(text, code)
	if mode.RecognizesWikilinks() {
		for _, span := range wikiLinkSpans(string(code)) {
			blankCode(text, span.start, span.end)
		}
	}
}

func ScanMarkdownBoundaries(raw string, lineNum int, mode linkmodel.WikilinkMode) markdownBoundaries {
	code, text := make([]byte, len(raw)), make([]byte, len(raw))
	closers := paragraphCodeClosers(raw)
	b := markdownBoundaries{
		Close: make([]int, len(raw)), valid: make([]bool, len(raw)), Line: make([]int, len(raw)),
	}
	for i := range b.Close {
		b.Close[i] = -1
		b.valid[i] = true
	}
	var brackets []int
	codeEnd, lineStart := 0, 0
	for line := range strings.SplitSeq(raw, "\n") {
		lineEnd := lineStart + len(line)
		codeEnd = closers.mask(raw, code[:lineEnd], lineStart, codeEnd)
		copyMarkdownText(text[lineStart:lineEnd], code[lineStart:lineEnd], mode)
		var parens []markdownParen
		lastInlineOpen := -1
		for i := lineStart; i < lineEnd; i++ {
			b.Line[i] = lineNum
			if text[i] == '\\' {
				if len(brackets) > 0 {
					b.valid[brackets[len(brackets)-1]] = false
				}
				if i+1 < lineEnd && asciiPunctuation(text[i+1]) {
					i++
					b.Line[i] = lineNum
				}
				continue
			}
			switch text[i] {
			case '[':
				if len(brackets) > 0 {
					b.valid[brackets[len(brackets)-1]] = false
				}
				brackets = append(brackets, i)
			case ']':
				if len(brackets) == 0 {
					continue
				}
				start := brackets[len(brackets)-1]
				brackets = brackets[:len(brackets)-1]
				b.Close[start] = i
				if i+1 >= lineEnd || text[i+1] != '(' {
					continue
				}
				open := i + 1
				tail, syntax := parseMarkdownInlineTail(raw[:lineEnd], open)
				switch syntax {
				case invalidInlineTail:
					if b.invalidTails == nil {
						b.invalidTails = make(map[int]bool)
					}
					b.invalidTails[open] = true
					continue
				case strictInlineTail:
					lastInlineOpen = open
					if !tail.overridesMask(raw, code) {
						continue
					}
				case legacyInlineTail:
					var ok bool
					tail, ok = scanLegacyRawMarkdownTail(raw[:lineEnd], code[:lineEnd], open, mode)
					if !ok {
						continue
					}
				}
				if b.tails == nil {
					b.tails = make(map[int]MarkdownInlineTail)
				}
				b.tails[i+1] = tail
				for j := i + 1; j <= tail.Close; j++ {
					b.Line[j] = lineNum
				}
				if text[tail.Close] != ')' {
					after := tail.Close + 1
					codeEnd = closers.mask(raw, code[:lineEnd], after, after)
					copyMarkdownText(text[after:lineEnd], code[after:lineEnd], mode)
				}
				blankCode(code, tail.Open+1, tail.Close)
				blankCode(text, tail.Open+1, tail.Close)
				i = tail.Close
			case '(':
				parens = append(parens, markdownParen{Open: i, inlineTail: i == lastInlineOpen})
			case ')':
				if len(parens) > 0 {
					paren := parens[len(parens)-1]
					parens = parens[:len(parens)-1]
					if paren.inlineTail || lastInlineOpen <= paren.Open {
						b.Close[paren.Open] = i
					}
				}
			}
		}
		if lineEnd < len(raw) {
			code[lineEnd], text[lineEnd] = '\n', '\n'
			b.Line[lineEnd] = lineNum
		}
		lineNum++
		lineStart = lineEnd + 1
	}
	b.Code = string(code)
	b.text = string(text)
	return b
}

type markdownSpan struct {
	Start, End     int
	Destination    string
	Typ            linkmodel.LinkType
	definitionLine int
}

func MarkdownSpans(source BodyParagraphSource, definitions map[string]markdownReferenceDefinition, b markdownBoundaries, mode linkmodel.WikilinkMode) []markdownSpan {
	raw := source.Raw
	clean := b.text
	containsLiteralDoubleBrackets := func(start, end int) bool {
		return !mode.RecognizesWikilinks() && strings.Contains(clean[start:end+1], "[[")
	}
	var spans []markdownSpan
	literalBracketsEnd := -1
	for i := 0; i < len(clean); {
		if MarkdownEscapeAt(clean, i) {
			i += 2
			continue
		}
		if clean[i] != '[' || b.Close[i] < 0 {
			i++
			continue
		}
		start, end := i, b.Close[i]
		if start >= literalBracketsEnd && containsLiteralDoubleBrackets(start, end) {
			literalBracketsEnd = end
		}
		i = end + 1
		destination, typ, used := "", linkmodel.MarkdownReference, false
		definitionLine := 0
		if i < len(clean) && clean[i] == '(' {
			if tail, ok := b.tails[i]; ok {
				destination = raw[tail.Start:tail.End]
				i = tail.Close + 1
			} else {
				close := b.legacyInlineClose(raw, i)
				if close < 0 {
					if start < literalBracketsEnd {
						i = start + 1
					}
					continue
				}
				destination = strings.TrimSpace(clean[i+1 : close])
				i = close + 1
			}
			typ, used = linkmodel.Markdown, true
		} else {
			valid := b.valid[start]
			labelOpen, labelClose := start, end
			if (valid || start >= literalBracketsEnd) && i < len(clean) && clean[i] == '[' {
				close := b.Close[i]
				if close < 0 {
					continue
				}

				if b.valid[i] || !containsLiteralDoubleBrackets(i, close) {
					valid = valid && b.valid[i]
					if close > i+1 {
						labelOpen, labelClose = i, close
					}
					i = close + 1
				}
			}
			if valid {
				label := source.referenceLabel(labelOpen, labelClose, b.Line[labelOpen])
				def, ok := definitions[normalizeReferenceLabel(label)]
				destination, definitionLine, used = def.Destination(), def.Line, ok
			}
		}
		if used {
			spans = append(spans, markdownSpan{start, i, destination, typ, definitionLine})
		} else if start < literalBracketsEnd {
			i = start + 1
		}
	}
	return spans
}

func markdownBodyOccurrence(span markdownSpan, raw string, b markdownBoundaries, inTable bool) (Link, bool, bool) {
	link, self, ok := MarkdownLink(span.Destination, raw[span.Start:span.End], span.Typ, b.Line[span.Start])
	if ok {
		link.lineEnd = b.Line[span.End-1]
		link.referenceDefinitionLine = span.definitionLine
		link.inTable = inTable
	}
	return link, self, ok
}
