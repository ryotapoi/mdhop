package core

import "strings"

type bodyTableState struct {
	active          bool
	expectDelimiter bool
	previousCanHead bool
}

func (s *bodyTableState) admit(lines []string, i int, definition bool) bool {
	raw := lines[i]
	boundary := tableBlockBoundary(raw, definition)
	previousCanHead := s.previousCanHead
	s.previousCanHead = !boundary
	if s.expectDelimiter {
		s.expectDelimiter = false
		s.active = true
		return true
	}
	if s.active {
		if !boundary {
			return true
		}
		s.active = previousCanHead && isTablePair(lines[i-1], raw)
		return s.active
	}
	if !boundary && i+1 < len(lines) && isTablePair(raw, lines[i+1]) {
		s.expectDelimiter = true
		return true
	}
	return false
}

func isTablePair(rawHeader, rawDelimiter string) bool {
	if !strings.Contains(rawHeader, "|") && !strings.Contains(rawDelimiter, "|") {
		return false
	}
	header, hasPipe := tableCells(rawHeader)
	delimiter, delimiterPipe := tableCells(rawDelimiter)
	if !hasPipe && !delimiterPipe || len(header) != len(delimiter) {
		return false
	}
	for _, cell := range delimiter {
		cell = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(cell), ":"), ":")
		if cell == "" || strings.Trim(cell, "-") != "" {
			return false
		}
	}
	return true
}

func tableCells(raw string) ([]string, bool) {
	line := strings.TrimSpace(raw)
	var cells []string
	start, slashes := 0, 0
	hasPipe := false
	for i := 0; i < len(line); i++ {
		if line[i] == '|' && slashes%2 == 0 {
			cells = append(cells, line[start:i])
			start = i + 1
			hasPipe = true
		}
		if line[i] == '\\' {
			slashes++
		} else {
			slashes = 0
		}
	}
	cells = append(cells, line[start:])
	if hasPipe && cells[0] == "" {
		cells = cells[1:]
	}
	if hasPipe && len(cells) > 0 && cells[len(cells)-1] == "" {
		cells = cells[:len(cells)-1]
	}
	return cells, hasPipe
}

func tableBlockBoundary(raw string, definition bool) bool {
	trim := strings.TrimSpace(raw)
	if trim == "" || strings.HasPrefix(raw, "    ") || strings.HasPrefix(raw, "\t") {
		return true
	}
	if definition {
		return true
	}
	heading := strings.TrimLeft(trim, "#")
	if len(heading) < len(trim) && (heading == "" || strings.HasPrefix(heading, " ") || strings.HasPrefix(heading, "\t")) || strings.HasPrefix(trim, ">") || htmlBlockStart(trim, true).end != "" {
		return true
	}
	if strings.HasPrefix(trim, "- ") || strings.HasPrefix(trim, "+ ") || strings.HasPrefix(trim, "* ") {
		return true
	}
	digits := 0
	for digits < len(trim) && trim[digits] >= '0' && trim[digits] <= '9' {
		digits++
	}
	if digits > 0 && digits+1 < len(trim) && (trim[digits] == '.' || trim[digits] == ')') && trim[digits+1] == ' ' {
		return true
	}
	if !strings.Contains(trim, "|") && (strings.Trim(trim, "- ") == "" || strings.Trim(trim, "* ") == "" || strings.Trim(trim, "_ ") == "") {
		return true
	}
	return false
}
