package core

import (
	"strings"
	"unicode"
)

type markdownInlineTail struct {
	open, start, end, close int
	title                   bool
}

func parseMarkdownInlineTail(raw string, open int) (markdownInlineTail, bool) {
	rest := raw[open+1:]
	start := len(raw) - len(strings.TrimLeft(rest, " \t"))
	if start == len(raw) {
		return markdownInlineTail{}, false
	}
	end, after := start, start
	wrapped := raw[start] == '<'
	if wrapped {
		close := markdownAngleEnd(raw, start)
		if close < 0 {
			return markdownInlineTail{}, false
		}
		start, end, after = start+1, close, close+1
	} else {
		end = markdownBareEnd(raw, start, false)
		if end < 0 {
			return markdownInlineTail{}, false
		}
		after = end
	}
	rest = strings.TrimLeft(raw[after:], " \t")
	close := len(raw) - len(rest)
	if rest == "" {
		return markdownInlineTail{}, false
	}
	if raw[close] == ')' {
		return markdownInlineTail{open, start, end, close, false}, true
	}
	if close == after {
		return markdownInlineTail{}, false
	}
	titleEnd := markdownTitleEnd(raw, close)
	if titleEnd < 0 {
		return markdownInlineTail{}, false
	}
	rest = strings.TrimLeft(raw[titleEnd+1:], " \t")
	if !strings.HasPrefix(rest, ")") {
		return markdownInlineTail{}, false
	}
	if raw[close] == '(' && !wrapped && !strings.Contains(raw[start:titleEnd], "[[") {
		return markdownInlineTail{}, false
	}
	return markdownInlineTail{open, start, end, len(raw) - len(rest), true}, true
}

func scanLegacyRawMarkdownTail(raw string, code []byte, open int) (markdownInlineTail, bool) {
	close := markdownBareEnd(raw, open+1, true)
	if close < 0 || close == len(raw) || strings.Contains(raw[open+1:close], "[[") ||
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

func markdownBareEnd(raw string, start int, allowSpaces bool) int {
	depth := 0
	for i := start; i < len(raw); i++ {
		if markdownEscapeAt(raw, i) {
			i++
			continue
		}
		if raw[i] == '\r' || raw[i] == '\n' {
			return -1
		}
		if !allowSpaces && (raw[i] <= ' ' || raw[i] == 0x7f) {
			if depth == 0 {
				return i
			}
			return -1
		}
		switch raw[i] {
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return i
			}
			depth--
		}
	}
	if depth != 0 {
		return -1
	}
	return len(raw)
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

func markdownRawLinkTail(raw string) (markdownInlineTail, bool) {
	if !strings.HasPrefix(raw, "[") {
		return markdownInlineTail{}, false
	}
	boundaries := scanMarkdownBoundaries(raw, 1)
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

func (tail markdownInlineTail) rewriteParts(raw string) (prefix, suffix string) {
	prefix, suffix = raw[:tail.start], raw[tail.end:]
	if tail.title && !tail.angleWrapped(raw) {
		title := strings.TrimLeft(raw[tail.end:tail.close], " \t")
		if strings.HasPrefix(title, "(") && !strings.Contains(title, "[[") {
			return prefix + "<", ">" + suffix
		}
	}
	return prefix, suffix
}

func (tail markdownInlineTail) rewrite(raw, destination string) string {
	if tail.title || tail.angleWrapped(raw) {
		prefix, suffix := tail.rewriteParts(raw)
		return prefix + destination + suffix
	}
	return raw[:tail.open+1] + destination + ")"
}

func normalizeReferenceLabel(label string) string {
	return strings.ToLower(strings.Join(strings.FieldsFunc(label, func(r rune) bool { return r == ' ' || r == '\t' || r == '\r' || r == '\n' }), " "))
}

// referenceDefinition recognizes only independent, single-line definitions.
// Definition-shaped lines are consumed even when their destination is unsupported.
func referenceDefinition(line string) (label, destination string, definition bool) {
	line = strings.TrimSuffix(line, "\r")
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
	var tail string
	if rest[0] == '<' {
		close := markdownAngleEnd(rest, 0)
		if close < 0 {
			return label, "", true
		}
		destination, tail = rest[1:close], rest[close+1:]
	} else {
		depth, j := 0, 0
		for ; j < len(rest) && rest[j] != ' ' && rest[j] != '\t'; j++ {
			if rest[j] == '\\' && j+1 < len(rest) && asciiPunctuation(rest[j+1]) {
				j++
				continue
			}
			switch rest[j] {
			case '(':
				depth++
			case ')':
				depth--
				if depth < 0 {
					return label, "", true
				}
			case '<', '>':
				return label, "", true
			}
		}
		if depth != 0 {
			return label, "", true
		}
		destination, tail = rest[:j], rest[j:]
	}
	if strings.ContainsAny(destination, "\r\n") {
		return label, "", true
	}
	if tail != "" {
		if tail[0] != ' ' && tail[0] != '\t' {
			return label, "", true
		}
		tail = strings.TrimSpace(tail)
		if tail != "" {
			if markdownTitleEnd(tail, 0) != len(tail)-1 {
				return label, "", true
			}
		}
	}
	return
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

func markdownDestinationOccur(destination, raw string, typ LinkType, line int) (linkOccur, bool) {
	target, subpath, external := markdownDestination(destination)
	if target == "" || external {
		return linkOccur{}, false
	}
	occ := linkOccur{target: normalizeBasename(target), isBasename: false, isRelative: !strings.HasPrefix(target, "/"), linkType: typ, rawLink: raw, subpath: subpath, lineStart: line, lineEnd: line}
	if typ == LinkTypeMarkdownReference {
		occ.referenceTarget = destination
	}
	return occ, true
}

type markdownBoundaries struct {
	code  string
	text  string
	close []int
	valid []bool
	line  []int
	tails map[int]markdownInlineTail
}

func (b markdownBoundaries) legacyInlineClose(raw string, open int) int {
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

func scanMarkdownBoundaries(raw string, lineNum int) markdownBoundaries {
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
		copy(text[lineStart:lineEnd], maskWikiLinks(string(code[lineStart:lineEnd])))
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
				tail, strict := parseMarkdownInlineTail(raw[:lineEnd], open)
				if strict {
					lastInlineOpen = open
					if !tail.overridesMask(raw, code) {
						continue
					}
				} else {
					var ok bool
					tail, ok = scanLegacyRawMarkdownTail(raw[:lineEnd], code[:lineEnd], open)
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
					copy(text[after:lineEnd], maskWikiLinks(string(code[after:lineEnd])))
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
	start, end  int
	destination string
	typ         LinkType
}

// markdownSpans scans disjoint constructs using the precomputed boundaries.
// Unsupported nested/escaped references still own their entire closed span.
func markdownSpans(raw string, definitions map[string]string, b markdownBoundaries) []markdownSpan {
	clean := b.text
	var spans []markdownSpan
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
		i = end + 1
		label := raw[start+1 : end]
		destination, typ, used := "", LinkTypeMarkdownReference, false
		if i < len(clean) && clean[i] == '(' {
			if tail, ok := b.tails[i]; ok {
				destination = raw[tail.start:tail.end]
				i = tail.close + 1
			} else {
				close := b.legacyInlineClose(raw, i)
				if close < 0 {
					continue
				}
				destination = strings.TrimSpace(clean[i+1 : close])
				i = close + 1
			}
			typ, used = LinkTypeMarkdown, true
		} else {
			valid := b.valid[start]
			if i < len(clean) && clean[i] == '[' {
				close := b.close[i]
				if close < 0 {
					continue
				}
				valid = valid && b.valid[i]
				if close > i+1 {
					label = raw[i+1 : close]
				}
				i = close + 1
			}
			if valid {
				destination, used = definitions[normalizeReferenceLabel(label)]
			}
		}
		if used {
			spans = append(spans, markdownSpan{start, i, destination, typ})
		}
	}
	return spans
}

func parseBodyMarkdown(raw string, b markdownBoundaries, definitions map[string]string) ([]linkOccur, string) {
	masked := []byte(b.text)
	var out []linkOccur
	for _, span := range markdownSpans(raw, definitions, b) {
		if occ, ok := markdownDestinationOccur(span.destination, raw[span.start:span.end], span.typ, b.line[span.start]); ok {
			occ.lineEnd = b.line[span.end-1]
			out = append(out, occ)
		}
		for i := span.start; i < span.end; i++ {
			if masked[i] != '\n' && masked[i] != '\r' {
				masked[i] = ' '
			}
		}
	}
	return out, string(masked)
}
