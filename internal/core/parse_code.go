package core

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// CommonMark 0.31.2 uses the HTML5 email address grammar for email autolinks.
// https://spec.commonmark.org/0.31.2/#autolinks
const emailAutolinkDomainLabel = `[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?`

var emailAutolink = regexp.MustCompile(`^<[A-Za-z0-9.!#$%&'*+/=?^_\x60{|}~-]+@` +
	emailAutolinkDomainLabel + `(?:\.` + emailAutolinkDomainLabel + `)*>`)

func uriAutolinkEnd(text string) int {
	if len(text) < 2 || !isASCIILetter(text[1]) {
		return 0
	}
	schemeEnd := 2
	for schemeEnd < len(text) && isURISchemeByte(text[schemeEnd]) {
		schemeEnd++
	}
	if schemeEnd == len(text) || text[schemeEnd] != ':' {
		return 0
	}
	if !strings.HasPrefix(text[schemeEnd:], "://") && !strings.EqualFold(text[1:schemeEnd], "mailto") {
		return 0
	}
	start := schemeEnd + 1
	for offset, r := range text[start:] {
		if r == '>' {
			return start + offset + 1
		}
		if r == '<' || r < 0x20 || r == 0x7f || unicode.IsSpace(r) {
			break
		}
	}
	return 0
}

type codeSpanClosers map[int][]int

func paragraphCodeClosers(raw string) codeSpanClosers {
	if !strings.ContainsRune(raw, '`') {
		return nil
	}
	closers := make(codeSpanClosers)
	for offset := 0; offset < len(raw); {
		start := strings.IndexByte(raw[offset:], '`')
		if start < 0 {
			break
		}
		start += offset
		offset = backtickRunEnd(raw, start)
		length := offset - start
		closers[length] = append(closers[length], offset)
	}
	return closers
}

func backtickRunEnd(raw string, start int) int {
	end := start + 1
	for end < len(raw) && raw[end] == '`' {
		end++
	}
	return end
}

func (closers codeSpanClosers) mask(raw string, code []byte, start, codeEnd int) int {
	end := len(code)
	copy(code[start:], raw[start:end])
	blankCode(code, start, min(codeEnd, end))
	i := max(start, codeEnd)
	if len(closers) == 0 {
		return i
	}
	for i < end {
		if markdownEscapeAt(raw, i) {
			i += 2
			continue
		}
		switch raw[i] {
		case '<':
			if size := uriAutolinkEnd(raw[i:end]); size > 0 {
				i += size
				continue
			}
			if size := len(emailAutolink.FindString(raw[i:end])); size > 0 {
				i += size
				continue
			}
		case '`':
			openingEnd := backtickRunEnd(raw, i)
			ends := closers[openingEnd-i]
			next := sort.SearchInts(ends, openingEnd+1)
			if next < len(ends) {
				blankCode(code, i, min(ends[next], end))
				i = ends[next]
			} else {
				i = openingEnd
			}
			continue
		}
		i++
	}
	return i
}

func blankCode(code []byte, start, end int) {
	for i := start; i < end; i++ {
		if code[i] != '\r' && code[i] != '\n' {
			code[i] = ' '
		}
	}
}

func stripInlineCode(raw string) string {
	code := make([]byte, len(raw))
	paragraphCodeClosers(raw).mask(raw, code, 0, 0)
	return string(code)
}
