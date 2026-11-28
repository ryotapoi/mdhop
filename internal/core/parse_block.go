package core

import "strings"

type bodyContainer struct {
	marker byte
	indent int
}

func walkBodyParagraphs(lines []string, fmEnd int, tableLines map[int]bool, fn func(int, string)) {
	var paragraph []string
	var containers []bodyContainer
	var html htmlBlock
	start, previous := 0, 0
	flush := func() {
		if len(paragraph) > 0 {
			fn(start, strings.Join(paragraph, "\n"))
		}
		paragraph = nil
	}

	walkBodyLines(lines, fmEnd, func(lineNum int, raw string) {
		if lineNum != previous+1 {
			flush()
			containers = nil
			html = htmlBlock{}
		}
		previous = lineNum

		line := expandBlockTabs(strings.TrimSuffix(raw, "\r"))
		matched := 0
		for _, container := range containers {
			rest, ok := container.continuation(line)
			if !ok {
				break
			}
			line = rest
			matched++
		}

		_, _, definition := referenceDefinition(raw)
		if html.end != "" {
			if matched == len(containers) && !(html.end == htmlUntilBlank && strings.TrimSpace(line) == "") {
				if !definition {
					fn(lineNum, raw)
				}
				if html.closes(line) {
					html = htmlBlock{}
				}
				return
			}
			html = htmlBlock{}
		}
		if strings.TrimSpace(line) == "" || definition {
			flush()
			containers = containers[:matched]
			return
		}
		if tableLines[lineNum] {
			flush()
			containers = containers[:matched]
			fn(lineNum, raw)
			return
		}

		for {
			text, indent := blockIndent(line)
			if indent < 4 {
				inParagraph := len(paragraph) > 0
				if inParagraph && matched == len(containers) && isSetextUnderline(text) {
					flush()
					return
				}
				if isATXHeading(text) || isThematicBreak(text) {
					flush()
					containers = containers[:matched]
					fn(lineNum, raw)
					return
				}
				if block := htmlBlockStart(text, false); block.end != "" && (!inParagraph || block.interruptsParagraph) {
					flush()
					containers = containers[:matched]
					fn(lineNum, raw)
					if !block.closes(text) {
						html = block
					}
					return
				}
				if rest, ok := blockquoteContent(line); ok {
					flush()
					containers = append(containers[:matched], bodyContainer{marker: '>'})
					matched++
					line = rest
					continue
				}
				if marker, width, startsAtOne := listMarker(text); width != 0 {
					sibling := matched < len(containers) && marker == containers[matched].marker
					rest, padding := blockIndent(text[width:])
					if !inParagraph || sibling || rest != "" && startsAtOne {
						flush()
						if rest == "" || padding > 4 {
							padding = 1
						}
						containers = append(containers[:matched], bodyContainer{marker, indent + width + padding})
						matched++
						line = text[min(width+padding, len(text)):]
						continue
					}
				}
			}
			break
		}

		if len(paragraph) == 0 {
			containers = containers[:matched]
			if strings.TrimSpace(line) == "" {
				return
			}
			start = lineNum
		}
		paragraph = append(paragraph, raw)
	})
	flush()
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

func isATXHeading(text string) bool {
	rest := strings.TrimLeft(text, "#")
	count := len(text) - len(rest)
	return count >= 1 && count <= 6 && (rest == "" || rest[0] == ' ')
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
