package core

import (
	"regexp"
	"strings"
)

// Type 7 HTML blocks require a complete tag alone on the line. Other HTML
// starts below need only a prefix.
var htmlTagLine = regexp.MustCompile(`^(?:<[A-Za-z][A-Za-z0-9-]*(?:[ \t\r\n\f]+[A-Za-z_:][A-Za-z0-9_.:-]*(?:[ \t\r\n\f]*=[ \t\r\n\f]*(?:[^ \t\r\n\f"'=<>\x60]+|'[^']*'|"[^"]*"))?)*[ \t\r\n\f]*/?>|</[A-Za-z][A-Za-z0-9-]*[ \t\r\n\f]*>)[ \t\r\n\f]*$`)

type htmlBlock struct {
	end                 string
	interruptsParagraph bool
}

const (
	htmlUntilBlank = "\n"
	htmlRawText    = "</"
)

func (b htmlBlock) closes(line string) bool {
	if b.end == htmlRawText {
		line = strings.ToLower(line)
		return strings.Contains(line, "</pre>") || strings.Contains(line, "</script>") ||
			strings.Contains(line, "</style>") || strings.Contains(line, "</textarea>")
	}
	return b.end != htmlUntilBlank && strings.Contains(line, b.end)
}

func htmlBlockStart(line string, gfm bool) htmlBlock {
	if len(line) < 2 || line[0] != '<' {
		return htmlBlock{}
	}
	switch {
	case strings.HasPrefix(line, "<!--"):
		return htmlBlock{"-->", true}
	case strings.HasPrefix(line, "<?"):
		return htmlBlock{"?>", true}
	case strings.HasPrefix(line, "<![CDATA["):
		return htmlBlock{"]]>", true}
	case len(line) > 2 && line[1] == '!' && isASCIILetter(line[2]) && (!gfm || line[2] <= 'Z'):
		return htmlBlock{">", true}
	}
	start := 1
	closing := line[start] == '/'
	if closing {
		start++
	}
	end := start
	for end < len(line) && (line[end] >= 'A' && line[end] <= 'Z' || line[end] >= 'a' && line[end] <= 'z' || line[end] >= '0' && line[end] <= '9' || line[end] == '-') {
		end++
	}
	if end == start {
		return htmlBlock{}
	}
	spaceOrEnd := end == len(line) || strings.ContainsRune(" \t\r\n\f", rune(line[end]))
	if !spaceOrEnd && line[end] != '>' && !strings.HasPrefix(line[end:], "/>") {
		return htmlBlock{}
	}
	// Only known block tags need case folding, bounded by the longest name.
	if end-start <= len("blockquote") {
		switch name := strings.ToLower(line[start:end]); name {
		case "script", "pre", "style", "textarea":
			if !closing && (spaceOrEnd || line[end] == '>') && (!gfm || name != "textarea") {
				return htmlBlock{htmlRawText, true}
			}
			if !gfm && !closing {
				return htmlBlock{}
			}
		case "search":
			if !gfm {
				return htmlBlock{htmlUntilBlank, true}
			}
		case "source":
			if gfm {
				return htmlBlock{htmlUntilBlank, true}
			}
		case "address", "article", "aside", "base", "basefont", "blockquote", "body", "caption", "center", "col", "colgroup", "dd", "details", "dialog", "dir", "div", "dl", "dt", "fieldset", "figcaption", "figure", "footer", "form", "frame", "frameset", "h1", "h2", "h3", "h4", "h5", "h6", "head", "header", "hr", "html", "iframe", "legend", "li", "link", "main", "menu", "menuitem", "nav", "noframes", "ol", "optgroup", "option", "p", "param", "section", "summary", "table", "tbody", "td", "tfoot", "th", "thead", "title", "tr", "track", "ul":
			return htmlBlock{htmlUntilBlank, true}
		}
	}
	if htmlTagLine.MatchString(line) {
		return htmlBlock{htmlUntilBlank, false}
	}
	return htmlBlock{}
}
