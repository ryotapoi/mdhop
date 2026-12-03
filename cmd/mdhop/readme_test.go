package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

var readmeCommandTables = []struct {
	path    string
	heading string
	columns [2]string
}{
	{"README.md", "## Commands", [2]string{"Command", "Description"}},
	{"README.ja.md", "## コマンド一覧", [2]string{"コマンド", "説明"}},
}

func TestREADMECommandTables(t *testing.T) {
	registered := make(map[string]bool)
	for _, cmd := range commands {
		if registered[cmd.name] {
			t.Errorf("command %q registered more than once", cmd.name)
		}
		registered[cmd.name] = true
	}

	for _, doc := range readmeCommandTables {
		t.Run(doc.path, func(t *testing.T) {
			data, err := os.ReadFile("../../" + doc.path)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
			rows, sectionFound := readmeCommandTableRows(lines, doc.heading, doc.columns)
			if !sectionFound {
				t.Fatalf("missing section %q", doc.heading)
			}
			if rows == nil {
				t.Fatalf("missing command table with matching command and description columns under %q", doc.heading)
			}

			seen := make(map[string]bool)
			for _, line := range rows {
				name := readmeCommandName(readmeTableCells(line)[0])
				if !registered[name] {
					t.Errorf("unregistered command %q in table", name)
				}
				if seen[name] {
					t.Errorf("duplicate command %q in table", name)
				}
				seen[name] = true
			}
			for _, cmd := range commands {
				if !seen[cmd.name] {
					t.Errorf("missing command %q from table", cmd.name)
				}
			}
		})
	}
}

func readmeCommandTableRows(lines []string, heading string, columns [2]string) ([]string, bool) {
	var fence, htmlBlockEnd string
	sectionFound := false
	for i, raw := range lines {
		line := strings.Trim(raw, " \t")
		if htmlBlockEnd == "" && readmeCodeIndent.MatchString(raw) {
			continue
		}
		if fence != "" {
			if strings.HasPrefix(line, fence) && strings.Trim(line, fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		if htmlBlockEnd == "" {
			switch {
			case strings.HasPrefix(line, readmeCommentStart):
				htmlBlockEnd = "-->"
			case readmePre.MatchString(line):
				htmlBlockEnd = "</pre>"
			}
		}
		if htmlBlockEnd != "" {
			if strings.Contains(strings.ToLower(line), htmlBlockEnd) {
				htmlBlockEnd = ""
			}
			continue
		}
		if marker := readmeFence.FindString(line); marker != "" &&
			(marker[0] == '~' || !strings.ContainsRune(line[len(marker):], '`')) {
			fence = marker
			continue
		}
		if !sectionFound {
			sectionFound = line == heading
			continue
		}
		if readmeSectionHeading.MatchString(line) {
			break
		}
		if commandTableEnd.MatchString(line) || i+1 == len(lines) || readmeCodeIndent.MatchString(lines[i+1]) {
			continue
		}
		if readmeSetextUnderline.MatchString(lines[i+1]) {
			break
		}
		if commandTableDelimiter.MatchString(lines[i+1]) && readmeCommandTableHeader(line, columns) {
			start, end := i+2, i+2
			for end < len(lines) && !readmeCodeIndent.MatchString(lines[end]) &&
				!commandTableEnd.MatchString(strings.TrimSpace(lines[end])) {
				end++
			}
			return lines[start:end], true
		}
	}
	return nil, sectionFound
}

func readmeCommandTableHeader(line string, columns [2]string) bool {
	cells := readmeTableCells(line)
	return len(cells) == len(columns) && strings.TrimSpace(cells[0]) == columns[0] && strings.TrimSpace(cells[1]) == columns[1]
}

func readmeCommandName(cell string) string {
	name := strings.TrimSpace(cell)
	opening := len(name) - len(strings.TrimLeft(name, "`"))
	closing := len(name) - len(strings.TrimRight(name, "`"))
	if opening > 0 && opening == closing && opening+closing < len(name) {
		return name[opening : len(name)-closing]
	}
	return name
}

func TestREADMECommandTableSection(t *testing.T) {
	const delimiter = "| --- | --- |\n"
	const example = "| OS | Package manager |\n" + delimiter + "| Linux | apt |"
	var exampleWithAllCommands strings.Builder
	exampleWithAllCommands.WriteString("| Example | Explanation |\n" + delimiter)
	for _, cmd := range commands {
		exampleWithAllCommands.WriteString("| `" + cmd.name + "` | Example |\n")
	}
	for _, doc := range readmeCommandTables {
		t.Run(doc.path, func(t *testing.T) {
			const row = "| `build` | Build the index |"
			const addRow = "| `add` | Add a note |"
			header := "| " + strings.Join(doc.columns[:], " | ") + " |\n" + delimiter
			table := header + row
			section := doc.heading + "\n\nThe available commands are below.\n\n"
			pre := "<PRE class=\"example\"><code>\n## Example\n\n" + table + "\n\n</code></pRe>"
			for _, test := range []struct {
				name string
				body string
				want string
			}{
				{"after prose", table, row},
				{"in subsection", "### Details\n\n" + table, row},
				{"in another section", "## Example\n\n" + table, ""},
				{"after Setext heading", "Example\n---\n\n" + table, ""},
				{"in code fence", "```md\n" + table + "\n```", ""},
				{"after fenced heading", "```md\n## Example\n```\n\n" + table, row},
				{"in preformatted code", pre, ""},
				{"after preformatted code", pre + "\n\n" + table, row},
				{"before preformatted code", table + "\n" + pre, row},
				{"after unrelated table", example + "\n\n" + table, row},
				{"missing build despite example table", exampleWithAllCommands.String() + "\n" + header + addRow, addRow},
			} {
				t.Run(test.name, func(t *testing.T) {
					rows, found := readmeCommandTableRows(strings.Split(section+test.body, "\n"), doc.heading, doc.columns)
					if !found || strings.Join(rows, "\n") != test.want {
						t.Fatalf("got rows %q, section found %t; want %q in the section", rows, found, test.want)
					}
				})
			}
		})
	}
}

func TestREADMECommandName(t *testing.T) {
	for _, test := range []struct{ cell, want string }{
		{" build ", "build"},
		{" `build` ", "build"},
		{" ``build`` ", "build"},
		{" `build ", "`build"},
		{" build` ", "build`"},
		{" ``build` ", "``build`"},
		{" `build`` ", "`build``"},
		{" `` ", "``"},
	} {
		if got := readmeCommandName(test.cell); got != test.want {
			t.Errorf("readmeCommandName(%q) = %q, want %q", test.cell, got, test.want)
		}
	}
}

func readmeTableCells(line string) []string {
	line = strings.TrimPrefix(strings.TrimSpace(line), "|")
	var cells []string
	start := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\\':
			i++
		case '|':
			cells = append(cells, line[start:i])
			start = i + 1
		}
	}
	if start < len(line) || len(cells) == 0 {
		cells = append(cells, line[start:])
	}
	return cells
}

const (
	readmeCommentStart = "<!--"
	readmePreStart     = `(?i:<pre(?:\s|>|$))`
)

var (
	readmeCodeIndent      = regexp.MustCompile(`^(?: {4}| {0,3}\t)`)
	readmeFence           = regexp.MustCompile(`^(?:\x60{3,}|~{3,})`)
	readmePre             = regexp.MustCompile(`^` + readmePreStart)
	readmeSectionHeading  = regexp.MustCompile(`^#{1,2}(?:\s|$)`)
	readmeSetextUnderline = regexp.MustCompile(`^ {0,3}(?:=+|-+)[ \t]*$`)
	commandTableDelimiter = regexp.MustCompile(`^\s*\|?\s*:?-+:?\s*\|\s*:?-+:?\s*\|?\s*$`)
	commandTableEnd       = regexp.MustCompile(`^(?:$|` + readmeCommentStart + `|` + readmePreStart + `|#{1,6}(?:\s|$)|>|\x60{3,}|~{3,}|[-+*](?:\s|$)|1[.)](?:\s|$)|(?:-\s*){3,}$|(?:\*\s*){3,}$|(?:_\s*){3,}$)`)
)
