package core

import (
	"strings"
	"unicode"
)

type markdownInlineTail struct {
	open, start, end, close int
	title                   bool
}

func parseMarkdownInlineTail(raw string, start int) (markdownInlineTail, bool) {
	line := raw[start:]
	leading := len(line) - len(strings.TrimLeftFunc(line, func(r rune) bool {
		return r != '\n' && r != '\r' && unicode.IsSpace(r)
	}))
	depth := 0
	for i := leading; i < len(line); i++ {
		if markdownEscapeAt(line, i) {
			i++
			continue
		}
		if depth == 0 && i > leading && (line[i-1] == ' ' || line[i-1] == '\t') {
			if close, ok := markdownTitleClose(line, i); ok {
				end := len(strings.TrimRightFunc(line[:i], unicode.IsSpace))
				if !strings.ContainsFunc(line[leading:end], unicode.IsSpace) {
					return markdownInlineTail{start - 1, start + leading, start + end, start + close, true}, true
				}
			}
		}
		switch line[i] {
		case '\r', '\n':
			return markdownInlineTail{}, false
		case '(':
			depth++
		case ')':
			if depth == 0 {
				end := leading + len(strings.TrimRightFunc(line[leading:i], unicode.IsSpace))
				return markdownInlineTail{start - 1, start + leading, start + end, start + i, false}, true
			}
			depth--
		}
	}
	return markdownInlineTail{}, false
}

func markdownTitleClose(line string, start int) (int, bool) {
	closing := line[start]
	if closing != '"' && closing != '\'' {
		return 0, false
	}
	for i := start + 1; i < len(line); i++ {
		if line[i] == '\r' || line[i] == '\n' {
			break
		}
		if markdownEscapeAt(line, i) {
			i++
			continue
		}
		if line[i] == closing {
			rest := strings.TrimLeft(line[i+1:], " \t")
			if strings.HasPrefix(rest, ")") {
				return len(line) - len(rest), true
			}
			break
		}
	}
	return 0, false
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
		destination := raw[open+1 : len(raw)-1]
		start := len(destination) - len(strings.TrimLeftFunc(destination, unicode.IsSpace))
		end := start + len(strings.TrimRightFunc(destination[start:], unicode.IsSpace))
		tail, ok = markdownInlineTail{open, open + 1 + start, open + 1 + end, len(raw) - 1, false}, true
	}
	return tail, ok && tail.close == len(raw)-1
}

func (tail markdownInlineTail) rewrite(raw, destination string) string {
	if tail.title {
		return raw[:tail.start] + destination + raw[tail.end:]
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
		close := -1
		for j := 1; j < len(rest); j++ {
			if rest[j] == '\\' && j+1 < len(rest) && asciiPunctuation(rest[j+1]) {
				j++
				continue
			}
			if rest[j] == '<' || rest[j] == '\r' || rest[j] == '\n' {
				return label, "", true
			}
			if rest[j] == '>' {
				close = j
				break
			}
		}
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
			if len(tail) < 2 {
				return label, "", true
			}
			closing := tail[0]
			if closing == '(' {
				closing = ')'
			} else if closing != '\'' && closing != '"' {
				return label, "", true
			}
			if tail[len(tail)-1] != closing || strings.ContainsRune(tail[1:len(tail)-1], rune(closing)) {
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
	if close >= 0 && hasMaskedBacktick(raw[open+1:close], b.code[open+1:close]) {
		return -1
	}
	return close
}

func hasMaskedBacktick(raw, clean string) bool {
	return strings.ContainsRune(raw, '`') && raw != clean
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
		var parens []int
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
				tail, ok := parseMarkdownInlineTail(raw, i+2)
				if !ok {
					continue
				}
				if !tail.title && !hasMaskedBacktick(raw[i+2:tail.close+1], string(code[i+2:tail.close+1])) {
					continue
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
				if tail.title {
					blankCode(code, tail.end, tail.close)
					blankCode(text, tail.end, tail.close)
				}
				i = tail.close
			case '(':
				parens = append(parens, i)
			case ')':
				if len(parens) > 0 {
					start := parens[len(parens)-1]
					parens = parens[:len(parens)-1]
					b.close[start] = i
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
				if strings.Contains(destination, "[[") {
					destination = maskWikiLinks(destination)
				}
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
