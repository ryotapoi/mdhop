package linkparse

import (
	"slices"
	"strings"
	"unicode/utf8"
)

type bodyContainer struct {
	marker byte
	indent int
}

type BodyParagraphSource struct {
	Raw          string
	Line         int
	Offset       int
	columnOffset int
	Table        bool
	quoteMarkers []int
}

type bodyBlocks struct {
	Paragraphs  []BodyParagraphSource
	Definitions map[string]markdownReferenceDefinition
}

func ScanBodyBlocks(content string, lines []string, fmEnd int, visitLine func(string)) bodyBlocks {
	blocks := bodyBlocks{Definitions: make(map[string]markdownReferenceDefinition)}
	var containers []bodyContainer
	var html htmlBlock
	var fence fenceDelimiter
	var table bodyTableState
	paragraph := BodyParagraphSource{}
	paragraphEnd := 0
	flush := func() {
		if paragraph.Line != 0 {
			paragraph.Raw = content[paragraph.Offset:paragraphEnd]
			blocks.Paragraphs = append(blocks.Paragraphs, paragraph)
			paragraph = BodyParagraphSource{}
		}
	}

	processLine := func(i, offset int, raw string, definition bool) bool {
		lineNum := i + 1
		line := expandBlockTabs(strings.TrimSuffix(raw, "\r"))
		matched := 0
		matchedQuotes := 0
		for _, container := range containers {
			rest, ok := container.continuation(line)
			if !ok {
				break
			}
			line = rest
			matched++
			if container.marker == '>' {
				matchedQuotes++
			}
		}
		if fence.marker != 0 {
			if matched == len(containers) {
				_, indent := blockIndent(line)
				if indent < 4 && fence.closes(strings.TrimSpace(line)) {
					fence = fenceDelimiter{}
				}
				return false
			}
			fence = fenceDelimiter{}
			containers = containers[:matched]
		}
		startFence := func() bool {
			opening, ok := parseFenceOpening(line)
			if ok {
				fence = opening
				flush()
				table = bodyTableState{}
				html = htmlBlock{}
				containers = containers[:matched]
			}
			return ok
		}
		if startFence() {
			return false
		}

		insideHTML := html.end != "" && matched == len(containers) &&
			!(html.end == htmlUntilBlank && strings.TrimSpace(line) == "")
		row := tableLine(raw)
		if row.quoteDepth != 0 && (insideHTML || slices.ContainsFunc(containers[:matched], func(c bodyContainer) bool {
			return c.marker != '>'
		})) {
			row = bodyTableLine{content: raw}
		}
		nextRaw := ""
		if i+1 < len(lines) {
			nextRaw = lines[i+1]
		}
		inTable := table.admit(row, nextRaw, definition)
		emitLine := func() {
			if !inTable {
				blocks.Paragraphs = append(blocks.Paragraphs, BodyParagraphSource{Raw: raw, Line: lineNum, Offset: offset})
				return
			}
			columnOffset := 0
			for start, end := range tableCellSpans(raw) {
				if start < end {
					blocks.Paragraphs = append(blocks.Paragraphs, BodyParagraphSource{
						Raw: raw[start:end], Line: lineNum, Offset: offset + start, columnOffset: columnOffset, Table: true,
					})
				}
				columnOffset += utf8.RuneCountInString(raw[start:end]) + 1
			}
		}
		if html.end != "" {
			if insideHTML {
				if !definition {
					emitLine()
				}
				if html.closes(line) {
					html = htmlBlock{}
				}
				return true
			}
			html = htmlBlock{}
		}
		if strings.TrimSpace(line) == "" || definition {
			flush()
			containers = containers[:matched]
			return true
		}
		if inTable {
			flush()
		}

		for {
			if inTable && matched >= row.quoteDepth && !listOpensFence(line) {
				containers = containers[:matched]
				emitLine()
				return true
			}
			text, indent := blockIndent(line)
			if indent < 4 {
				inParagraph := paragraph.Line != 0
				if inParagraph && matched == len(containers) && isSetextUnderline(text) {
					flush()
					return true
				}
				if IsATXHeading(text) || isThematicBreak(text) {
					flush()
					containers = containers[:matched]
					emitLine()
					return true
				}
				if block := htmlBlockStart(text, false); block.end != "" && (!inParagraph || block.interruptsParagraph) {
					flush()
					containers = containers[:matched]
					emitLine()
					if !block.closes(text) {
						html = block
					}
					return true
				}
				if rest, ok := blockquoteContent(line); ok {
					flush()
					containers = append(containers[:matched], bodyContainer{marker: '>'})
					matched++
					matchedQuotes++
					line = rest
					if startFence() {
						return false
					}
					continue
				}
				if marker, width, startsAtOne := listMarker(text); width != 0 {
					sibling := matched < len(containers) && marker == containers[matched].marker
					rest, padding := listContent(text[width:])
					if !inParagraph || sibling || rest != "" && startsAtOne {
						flush()
						containers = append(containers[:matched], bodyContainer{marker, indent + width + padding})
						matched++
						line = rest
						if startFence() {
							return false
						}
						continue
					}
				}
			}
			break
		}

		if paragraph.Line == 0 {
			containers = containers[:matched]
			if strings.TrimSpace(line) == "" {
				return true
			}
			paragraph = BodyParagraphSource{Line: lineNum, Offset: offset}
			if matchedQuotes == 1 {
				paragraph.quoteMarkers = make([]int, 0, 1)
			}
		}
		if paragraph.quoteMarkers != nil {
			marker := -1
			if matchedQuotes == 1 {
				marker = strings.IndexByte(raw, '>')
			}
			paragraph.quoteMarkers = append(paragraph.quoteMarkers, marker)
		}
		paragraphEnd = offset + len(raw)
		return true
	}

	start := 0
	if fmEnd > 0 {
		start = fmEnd + 1
	}
	offset := 0
	for i, raw := range lines {
		lineOffset := offset
		offset += len(raw) + 1
		if i < start {
			continue
		}
		label, def, definition := ReferenceDefinition(raw)
		if !processLine(i, lineOffset, raw, definition) {
			continue
		}
		if def.Destination() != "" {
			if _, exists := blocks.Definitions[label]; !exists {
				def.Line = i + 1
				blocks.Definitions[label] = def
			}
		}
		if visitLine != nil {
			visitLine(raw)
		}
	}
	flush()
	return blocks
}

func (c bodyContainer) continuation(line string) (string, bool) {
	if c.marker == '>' {
		return blockquoteContent(line)
	}
	if strings.TrimSpace(line) == "" {
		return "", true
	}
	_, indent := blockIndent(line)
	if indent < c.indent {
		return line, false
	}
	return line[c.indent:], true
}

func blockquoteContent(line string) (string, bool) {
	text, indent := blockIndent(line)
	if indent >= 4 || !strings.HasPrefix(text, ">") {
		return line, false
	}
	return strings.TrimPrefix(text[1:], " "), true
}

func blockIndent(line string) (string, int) {
	text := strings.TrimLeft(line, " ")
	return text, len(line) - len(text)
}

func expandBlockTabs(line string) string {
	if !strings.ContainsRune(line, '\t') {
		return line
	}
	var expanded strings.Builder
	column := 0
	for _, r := range line {
		if r == '\t' {
			spaces := 4 - column%4
			expanded.WriteString("    "[:spaces])
			column += spaces
		} else {
			expanded.WriteRune(r)
			column++
		}
	}
	return expanded.String()
}

func IsATXHeading(text string) bool {
	rest := strings.TrimLeft(text, "#")
	count := len(text) - len(rest)
	return count >= 1 && count <= 6 && (rest == "" || rest[0] == ' ' || rest[0] == '\t')
}

func isSetextUnderline(text string) bool {
	text = strings.TrimRight(text, " ")
	return text != "" && (strings.Trim(text, "-") == "" || strings.Trim(text, "=") == "")
}

func isThematicBreak(text string) bool {
	if text == "" || !strings.ContainsRune("-*_", rune(text[0])) {
		return false
	}
	count := 0
	for i := range len(text) {
		switch text[i] {
		case ' ':
		case text[0]:
			count++
		default:
			return false
		}
	}
	return count >= 3
}

func listOpensFence(line string) bool {
	text, indent := blockIndent(line)
	if _, width, _ := listMarker(text); indent < 4 && width != 0 {
		content, _ := listContent(text[width:])
		_, opens := parseFenceOpening(content)
		return opens
	}
	return false
}

func listContent(line string) (string, int) {
	text, padding := blockIndent(line)
	if text == "" {
		return "", 1
	}
	if padding > 4 {
		return line[1:], 1
	}
	return text, padding
}

func listMarker(text string) (marker byte, width int, startsAtOne bool) {
	if text == "" {
		return 0, 0, false
	}
	if strings.ContainsRune("-+*", rune(text[0])) && (len(text) == 1 || text[1] == ' ') {
		return text[0], 1, true
	}
	digits := 0
	for digits < len(text) && digits < 9 && text[digits] >= '0' && text[digits] <= '9' {
		digits++
	}
	if digits == 0 || digits == len(text) ||
		text[digits] != '.' && text[digits] != ')' ||
		digits+1 < len(text) && text[digits+1] != ' ' {
		return 0, 0, false
	}
	return text[digits], digits + 1, strings.TrimLeft(text[:digits], "0") == "1"
}
