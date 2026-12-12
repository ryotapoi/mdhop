package linkparse

import (
	"strings"
	"unicode"
)

func Headings(content string) []string {
	lines := strings.Split(content, "\n")
	fmEnd := FrontmatterEnd(lines)
	var headings []string
	ScanBodyBlocks(content, lines, fmEnd, func(raw string) {
		if h, ok := atxHeadingText(raw); ok {
			headings = append(headings, h)
		}
	})
	return headings
}

func atxHeadingText(line string) (string, bool) {
	s := strings.TrimLeft(line, " ")
	n := 0
	for n < len(s) && s[n] == '#' {
		n++
	}
	if n == 0 || n > 6 {
		return "", false
	}
	if n >= len(s) || (s[n] != ' ' && s[n] != '\t') {
		return "", false
	}
	text := strings.TrimSpace(s[n+1:])
	if text == "" {
		return "", false
	}
	return text, true
}

func Anchor(s string) (string, bool) {
	s = strings.TrimPrefix(s, "#")
	if strings.HasPrefix(s, "^") {
		return "", false
	}
	return HeadingText(s), true
}

func HeadingText(s string) string {
	var b strings.Builder
	prevSpace := false
	for _, r := range s {
		switch {
		case unicode.IsSpace(r):
			if !prevSpace {
				b.WriteRune(' ')
				prevSpace = true
			}
		case unicode.IsPunct(r) || unicode.IsSymbol(r):

		default:
			b.WriteRune(r)
			prevSpace = false
		}
	}
	return strings.TrimSpace(b.String())
}
