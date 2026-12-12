package core

import (
	"strings"
	"unicode"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

type markdownInlineTail struct {
	open, start, end, close int
	title                   bool
}

type inlineTailSyntax uint8

const (
	legacyInlineTail inlineTailSyntax = iota
	strictInlineTail
	invalidInlineTail
)

func parseMarkdownInlineTail(raw string, open int) (markdownInlineTail, inlineTailSyntax) {
	rest := raw[open+1:]
	start := len(raw) - len(strings.TrimLeft(rest, " \t"))
	if start == len(raw) {
		return markdownInlineTail{}, legacyInlineTail
	}
	if raw[start] == '<' {
		close := markdownAngleEnd(raw, start)
		if close < 0 {
			return markdownInlineTail{}, legacyInlineTail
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
		return markdownInlineTail{}, legacyInlineTail
	}
	if close < 0 || close == len(raw) || markdownTitleEnd(raw, title) < 0 {
		return markdownInlineTail{}, invalidInlineTail
	}
	end = len(strings.TrimRight(raw[:title], " \t"))
	return markdownInlineTail{open, start, end, close, true}, strictInlineTail
}

func parseInlineTailAfterDestination(raw string, open, start, end, after int) (markdownInlineTail, inlineTailSyntax) {
	rest := strings.TrimLeft(raw[after:], " \t")
	title := len(raw) - len(rest)
	if rest == "" {
		return markdownInlineTail{}, legacyInlineTail
	}
	if raw[title] == ')' {
		return markdownInlineTail{open, start, end, title, false}, strictInlineTail
	}
	if title == after {
		return markdownInlineTail{}, legacyInlineTail
	}
	titleEnd := markdownTitleEnd(raw, title)
	if titleEnd < 0 {
		if raw[title] == '(' {
			close, _ := scanMarkdownBare(raw, title+1, true)
			if close < 0 || close == len(raw) || strings.HasPrefix(strings.TrimLeft(raw[close+1:], " \t"), ")") {
				return markdownInlineTail{}, invalidInlineTail
			}
		}
		return markdownInlineTail{}, legacyInlineTail
	}
	rest = strings.TrimLeft(raw[titleEnd+1:], " \t")
	if !strings.HasPrefix(rest, ")") {
		if raw[title] == '(' && (rest == "" || rest == "\r") {
			return markdownInlineTail{}, invalidInlineTail
		}
		return markdownInlineTail{}, legacyInlineTail
	}
	return markdownInlineTail{open, start, end, len(raw) - len(rest), true}, strictInlineTail
}

func scanLegacyRawMarkdownTail(raw string, code []byte, open int, mode linkmodel.WikilinkMode) (markdownInlineTail, bool) {
	close, _ := scanMarkdownBare(raw, open+1, true)
	if close < 0 || close == len(raw) || mode.RecognizesWikilinks() && strings.Contains(raw[open+1:close], "[[") ||
		!hasMaskedBacktick(raw[open+1:close+1], string(code[open+1:close+1])) {
		return markdownInlineTail{}, false
	}
	return legacyMarkdownTail(raw, open, close), true
}

func (tail markdownInlineTail) overridesMask(raw string, code []byte) bool {
	// Ordinary wiki-free paths retain the existing bracket boundaries.
	return tail.title || tail.angleWrapped(raw) || strings.Contains(raw[tail.open+1:tail.close], "[[") ||
		hasMaskedBacktick(raw[tail.open+1:tail.close+1], string(code[tail.open+1:tail.close+1]))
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
		if markdownEscapeAt(raw, i) {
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
		if markdownEscapeAt(raw, i) {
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
		if markdownEscapeAt(raw, i) {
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

func markdownRawLinkTail(raw string, mode linkmodel.WikilinkMode) (markdownInlineTail, bool) {
	if !strings.HasPrefix(raw, "[") {
		return markdownInlineTail{}, false
	}
	boundaries := scanMarkdownBoundaries(raw, 1, mode)
	delimiter := boundaries.close[0]
	if delimiter < 0 || delimiter+1 >= len(raw) || raw[delimiter+1] != '(' {
		return markdownInlineTail{}, false
	}
	open := delimiter + 1
	tail, ok := boundaries.tails[open]
	if !ok && boundaries.legacyInlineClose(raw, open) == len(raw)-1 {
		tail, ok = legacyMarkdownTail(raw, open, len(raw)-1), true
	}
	return tail, ok && tail.close == len(raw)-1
}

func legacyMarkdownTail(raw string, open, close int) markdownInlineTail {
	destination := raw[open+1 : close]
	start := close - len(strings.TrimLeftFunc(destination, unicode.IsSpace))
	end := start + len(strings.TrimRightFunc(raw[start:close], unicode.IsSpace))
	return markdownInlineTail{open, start, end, close, false}
}

func (tail markdownInlineTail) angleWrapped(raw string) bool {
	return raw[tail.start-1] == '<'
}

func (tail markdownInlineTail) rewrite(raw, destination string) string {
	if tail.title || tail.angleWrapped(raw) {
		return raw[:tail.start] + destination + raw[tail.end:]
	}
	return raw[:tail.open+1] + destination + ")"
}

func normalizeReferenceLabel(label string) string {
	return strings.ToLower(strings.Join(strings.FieldsFunc(label, func(r rune) bool { return r == ' ' || r == '\t' || r == '\r' || r == '\n' }), " "))
}

func (source bodyParagraphSource) referenceLabel(open, close, startLine int) string {
	label := source.raw[open+1 : close]
	if source.quoteMarkers == nil {
		return label
	}
	first, continuations, multiline := strings.Cut(label, "\n")
	lineIndex := startLine - source.line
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
	raw                string
	start, end, line   int
	parenthesizedTitle bool
}

func (d markdownReferenceDefinition) destination() string {
	return d.raw[d.start:d.end]
}

// referenceDefinition recognizes only independent, single-line definitions.
// Definition-shaped lines are consumed even when their destination is unsupported.
func referenceDefinition(raw string) (label string, def markdownReferenceDefinition, definition bool) {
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
			if markdownEscapeAt(rest, j) {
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
	return label, markdownReferenceDefinition{raw: line, start: start, end: end, parenthesizedTitle: parenthesizedTitle}, true
}

// markdownEscapeAt identifies the CommonMark ASCII punctuation escape pair.
func markdownEscapeAt(line string, i int) bool {
	return line[i] == '\\' && i+1 < len(line) && asciiPunctuation(line[i+1])
}

// referenceBracketEnd shares inline bracket boundaries, while valid keeps
// escaped and nested reference labels outside the supported reference grammar.
func referenceBracketEnd(line string, start int) (int, bool) {
	depth, valid := 1, true
	for i := start + 1; i < len(line); i++ {
		switch line[i] {
		case '\\':
			valid = false
			if markdownEscapeAt(line, i) {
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

func markdownDestinationOccur(destination, raw string, typ linkmodel.LinkType, line int) (linkOccur, bool) {
	link, self, ok := markdownLink(destination, raw, typ, line)
	return link, ok && !self
}

func markdownLink(destination, raw string, typ linkmodel.LinkType, line int) (linkOccur, bool, bool) {
	target, subpath, external := markdownDestination(destination)
	if external || target == "" && (!typ.IsInlineMarkdown() || subpath == "") {
		return linkOccur{}, false, false
	}
	occ := linkOccur{target: target, isRelative: markdownTargetIsRelative(target), linkType: typ, rawLink: raw, subpath: subpath, lineStart: line, lineEnd: line}
	if typ.HasReferenceDefinition() {
		occ.referenceTarget = destination
	}
	return occ, target == "", true
}

type markdownBoundaries struct {
	code         string
	text         string
	close        []int
	valid        []bool
	line         []int
	tails        map[int]markdownInlineTail
	invalidTails map[int]bool
}

func (b markdownBoundaries) legacyInlineClose(raw string, open int) int {
	if b.invalidTails[open] {
		return -1
	}
	close := b.close[open]
	if close >= 0 {
		code := b.code[open+1 : close]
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
	open       int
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

func scanMarkdownBoundaries(raw string, lineNum int, mode linkmodel.WikilinkMode) markdownBoundaries {
	code, text := make([]byte, len(raw)), make([]byte, len(raw))
	closers := paragraphCodeClosers(raw)
	b := markdownBoundaries{
		close: make([]int, len(raw)), valid: make([]bool, len(raw)), line: make([]int, len(raw)),
	}
	for i := range b.close {
		b.close[i] = -1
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
			b.line[i] = lineNum
			if text[i] == '\\' {
				if len(brackets) > 0 {
					b.valid[brackets[len(brackets)-1]] = false
				}
				if i+1 < lineEnd && asciiPunctuation(text[i+1]) {
					i++
					b.line[i] = lineNum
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
				b.close[start] = i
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
					b.tails = make(map[int]markdownInlineTail)
				}
				b.tails[i+1] = tail
				for j := i + 1; j <= tail.close; j++ {
					b.line[j] = lineNum
				}
				if text[tail.close] != ')' {
					after := tail.close + 1
					codeEnd = closers.mask(raw, code[:lineEnd], after, after)
					copyMarkdownText(text[after:lineEnd], code[after:lineEnd], mode)
				}
				blankCode(code, tail.open+1, tail.close)
				blankCode(text, tail.open+1, tail.close)
				i = tail.close
			case '(':
				parens = append(parens, markdownParen{open: i, inlineTail: i == lastInlineOpen})
			case ')':
				if len(parens) > 0 {
					paren := parens[len(parens)-1]
					parens = parens[:len(parens)-1]
					if paren.inlineTail || lastInlineOpen <= paren.open {
						b.close[paren.open] = i
					}
				}
			}
		}
		if lineEnd < len(raw) {
			code[lineEnd], text[lineEnd] = '\n', '\n'
			b.line[lineEnd] = lineNum
		}
		lineNum++
		lineStart = lineEnd + 1
	}
	b.code = string(code)
	b.text = string(text)
	return b
}

type markdownSpan struct {
	start, end     int
	destination    string
	typ            linkmodel.LinkType
	definitionLine int
}

// markdownSpans scans disjoint constructs using the precomputed boundaries.
// Unsupported nested/escaped references own their closed span unless it is
// double-bracket text in off mode, where independent Markdown may lie inside.
func markdownSpans(source bodyParagraphSource, definitions map[string]markdownReferenceDefinition, b markdownBoundaries, mode linkmodel.WikilinkMode) []markdownSpan {
	raw := source.raw
	clean := b.text
	containsLiteralDoubleBrackets := func(start, end int) bool {
		return !mode.RecognizesWikilinks() && strings.Contains(clean[start:end+1], "[[")
	}
	var spans []markdownSpan
	literalBracketsEnd := -1
	for i := 0; i < len(clean); {
		if markdownEscapeAt(clean, i) {
			i += 2
			continue
		}
		if clean[i] != '[' || b.close[i] < 0 {
			i++
			continue
		}
		start, end := i, b.close[i]
		if start >= literalBracketsEnd && containsLiteralDoubleBrackets(start, end) {
			literalBracketsEnd = end
		}
		i = end + 1
		destination, typ, used := "", linkmodel.MarkdownReference, false
		definitionLine := 0
		if i < len(clean) && clean[i] == '(' {
			if tail, ok := b.tails[i]; ok {
				destination = raw[tail.start:tail.end]
				i = tail.close + 1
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
				close := b.close[i]
				if close < 0 {
					continue
				}
				// Literal bracket text leaves the first label eligible as a
				// shortcut and the second span available to scan on its own.
				if b.valid[i] || !containsLiteralDoubleBrackets(i, close) {
					valid = valid && b.valid[i]
					if close > i+1 {
						labelOpen, labelClose = i, close
					}
					i = close + 1
				}
			}
			if valid {
				label := source.referenceLabel(labelOpen, labelClose, b.line[labelOpen])
				def, ok := definitions[normalizeReferenceLabel(label)]
				destination, definitionLine, used = def.destination(), def.line, ok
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

func markdownBodyOccurrence(span markdownSpan, raw string, b markdownBoundaries, inTable bool) (linkOccur, bool, bool) {
	link, self, ok := markdownLink(span.destination, raw[span.start:span.end], span.typ, b.line[span.start])
	if ok {
		link.lineEnd = b.line[span.end-1]
		link.referenceDefinitionLine = span.definitionLine
		link.inTable = inTable
	}
	return link, self, ok
}
