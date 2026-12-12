package linkparse

import (
	"cmp"
	"fmt"
	"iter"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type FrontmatterEntry struct {
	Key   string
	Value string
	Line  int
}

type frontmatterResult struct {
	links []frontmatterLink
	Meta  []FrontmatterEntry
}

type frontmatterLink struct {
	Link
	yamlLine int
	column   int
}

type FrontmatterSource []frontmatterYAMLLine

type frontmatterYAMLLine struct {
	Text       string
	fileLine   int
	ByteOffset int
}

func FrontmatterEnd(lines []string) int {
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return -1
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimRightFunc(lines[i], unicode.IsSpace) == "---" {
			return i
		}
	}
	return -1
}

func ParseFrontmatter(lines []string, linkKeys []string, mode linkmodel.WikilinkMode) frontmatterResult {
	mapping, err := ParseFrontmatterMapping(lines)
	if err != nil {
		return frontmatterResult{}
	}

	var fr frontmatterResult
	source := SplitFrontmatterYAMLLines(lines)
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		key := mapping.Content[i].Value
		linkKey := slices.Contains(linkKeys, key)
		for entry, node := range source.MetaValues(key, mapping.Content[i+1]) {
			fr.Meta = append(fr.Meta, entry)
			if key == "tags" {
				fr.addTagLinks(entry, node)
			} else if linkKey {
				if link, ok := FrontmatterPath(entry.Value, entry.Line); ok {
					link.frontmatterKey = key
					if IsFrontmatterBlockScalar(node) {
						link.lineEnd = source.blockScalarEndLine(node)
					}
					fr.links = append(fr.links, frontmatterLink{link, node.Line, node.Column})
				}
			}
		}
	}
	if mode.RecognizesWikilinks() {
		for link, node := range source.Wikilinks(mapping) {
			fr.links = append(fr.links, frontmatterLink{link, node.Line, node.Column})
		}
	}
	slices.SortStableFunc(fr.links, func(a, b frontmatterLink) int {
		return cmp.Or(cmp.Compare(a.yamlLine, b.yamlLine), cmp.Compare(a.column, b.column))
	})
	return fr
}

func decodeFrontmatterDocument(lines []string) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:len(lines)-1], "\n")), &doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

func ParseFrontmatterMapping(lines []string) (*yaml.Node, error) {
	doc, err := decodeFrontmatterDocument(lines)
	if err != nil {
		return nil, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("frontmatter is not a YAML mapping")
	}
	return doc.Content[0], nil
}

func (s FrontmatterSource) Wikilinks(mapping *yaml.Node) iter.Seq2[Link, *yaml.Node] {
	return func(yield func(Link, *yaml.Node) bool) {
		for i := 0; i < len(mapping.Content)-1; i += 2 {
			key, value := mapping.Content[i], mapping.Content[i+1]
			if key.Value != "tags" && !s.walkWikilinks(key.Value, value, yield) {
				return
			}
		}
	}
}

func (s FrontmatterSource) walkWikilinks(key string, node *yaml.Node, yield func(Link, *yaml.Node) bool) bool {
	if node.Tag == "!!null" {
		return true
	}
	switch node.Kind {
	case yaml.SequenceNode:
		for _, item := range node.Content {
			if !s.walkWikilinks(key, item, yield) {
				return false
			}
		}
	case yaml.ScalarNode:
		if node.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0 {
			if link, ok := SingleFrontmatterWikilink(node.Value, s.fileLine(node), key); ok {
				return yield(link, node)
			}
		}
	}
	return true
}

func (s FrontmatterSource) fileLine(node *yaml.Node) int {
	if node.Line < 1 || node.Line > len(s) {
		return node.Line + 1
	}
	return s[node.Line-1].fileLine
}

func (s FrontmatterSource) MetaValues(key string, node *yaml.Node) iter.Seq2[FrontmatterEntry, *yaml.Node] {
	return func(yield func(FrontmatterEntry, *yaml.Node) bool) {
		if node.Tag == "!!null" {
			return
		}
		scalars := []*yaml.Node{node}
		sequence := node.Kind == yaml.SequenceNode
		if sequence {
			scalars = node.Content
		}
		for _, scalar := range scalars {
			if scalar.Kind != yaml.ScalarNode || scalar.Tag == "!!null" || scalar.Value == "" {
				continue
			}
			line := s.fileLine(scalar)
			if key != "tags" {
				if !yield(FrontmatterEntry{Key: key, Value: scalar.Value, Line: line}, scalar) {
					return
				}
			} else if sequence {
				if !yield(FrontmatterEntry{Key: key, Value: strings.TrimPrefix(scalar.Value, "#"), Line: line}, scalar) {
					return
				}
			} else {
				for tag := range strings.SplitSeq(scalar.Value, ",") {
					normalized := strings.TrimPrefix(strings.TrimSpace(tag), "#")
					if normalized != "" && !yield(FrontmatterEntry{Key: key, Value: normalized, Line: line}, scalar) {
						return
					}
				}
			}
		}
	}
}

func IsFrontmatterBlockScalar(node *yaml.Node) bool {
	return node.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0
}

func (s FrontmatterSource) blockScalarEndLine(value *yaml.Node) int {
	start := value.Line - 1
	fileLine := s.fileLine(value)
	if start < 0 || start >= len(s) {
		return fileLine
	}
	offset, ok := UTF8ColumnOffset(s[start].Text, value.Column)
	if !ok {
		return fileLine
	}
	header := blockScalarHeaderLine(s, start, offset)
	if header < 0 {
		return fileLine
	}

	content := strings.TrimRightFunc(value.Value, IsYAMLBlockLineBreak)
	remaining, trailingBreaks := blockScalarExtent(content)
	for line := header + 1; line < len(s); line++ {
		characters, _ := blockScalarExtent(s[line].Text)
		remaining -= characters
		if remaining <= 0 {
			end := line + trailingBreaks
			if end < len(s) {
				return max(fileLine, s[end].fileLine)
			}
			break
		}
	}
	return fileLine
}

func SplitFrontmatterYAMLLines(fileLines []string) FrontmatterSource {
	lines := make(FrontmatterSource, 0, len(fileLines)-2)
	fileOffset := len(fileLines[0]) + 1
	for index, physicalLine := range fileLines[1 : len(fileLines)-1] {
		line := strings.TrimSuffix(physicalLine, "\r")
		start := 0
		for offset, r := range line {
			if IsYAMLBlockLineBreak(r) {
				lines = append(lines, frontmatterYAMLLine{line[start:offset], index + 2, fileOffset + start})
				start = offset + utf8.RuneLen(r)
			}
		}
		lines = append(lines, frontmatterYAMLLine{line[start:], index + 2, fileOffset + start})
		fileOffset += len(physicalLine) + 1
	}
	return lines
}

func blockScalarHeaderLine(lines []frontmatterYAMLLine, start, offset int) int {
	for line := start; line < len(lines); line++ {
		for field := range strings.FieldsSeq(lines[line].Text[offset:]) {
			if field[0] == '#' {
				break
			}
			if field[0] == '|' || field[0] == '>' {
				return line
			}
		}
		offset = 0
	}
	return -1
}

func blockScalarExtent(s string) (characters, trailingBreaks int) {
	for _, r := range s {
		switch {
		case IsYAMLBlockLineBreak(r):
			trailingBreaks++
		case r != ' ':
			characters++
			trailingBreaks = 0
		}
	}
	return characters, trailingBreaks
}

func IsYAMLBlockLineBreak(r rune) bool {
	switch r {
	case '\r', '\n', '\u0085', '\u2028', '\u2029':
		return true
	}
	return false
}

func (fr *frontmatterResult) addTagLinks(entry FrontmatterEntry, node *yaml.Node) {
	parts := strings.Split(entry.Value, "/")
	for j := range parts {
		prefix := "#" + strings.Join(parts[:j+1], "/")
		fr.links = append(fr.links, frontmatterLink{
			Link: Link{
				target:         prefix,
				linkType:       linkmodel.Frontmatter,
				rawLink:        prefix,
				frontmatterKey: "tags",
				lineStart:      entry.Line,
				lineEnd:        entry.Line,
			},
			yamlLine: node.Line,
			column:   node.Column,
		})
	}
}

func FrontmatterPath(value string, line int) (Link, bool) {
	v := strings.TrimSpace(value)
	if v == "" || IsURL(v) || strings.Contains(v, "[[") {
		return Link{}, false
	}
	return Link{
		target:     vaultpath.TrimMarkdownExtension(v),
		isBasename: IsBasenameLink(v),
		isRelative: IsRelativePath(v),
		linkType:   linkmodel.FrontmatterPath,
		rawLink:    value,
		lineStart:  line,
		lineEnd:    line,
	}, true
}

func SingleFrontmatterWikilink(value string, line int, key string) (Link, bool) {
	links := ParseWikiLinks(value, value, line)
	if len(links) != 1 || links[0].rawLink != value {
		return Link{}, false
	}
	link := links[0]
	link.linkType = linkmodel.FrontmatterWikilink
	link.frontmatterKey = key
	return link, true
}

func UTF8ColumnOffset(line string, column int) (int, bool) {
	if column < 1 {
		return 0, false
	}
	for offset, current := 0, 1; ; current++ {
		if current == column {
			return offset, true
		}
		if offset == len(line) {
			return 0, false
		}
		_, size := utf8.DecodeRuneInString(line[offset:])
		offset += size
	}
}

func (s FrontmatterSource) QuotedScalar(content string, value *yaml.Node) (int, string, bool) {
	if value.Line < 1 || value.Line > len(s) {
		return 0, "", false
	}
	line := s[value.Line-1]
	startInLine, ok := UTF8ColumnOffset(line.Text, value.Column)
	if !ok || startInLine >= len(line.Text) {
		return 0, "", false
	}
	quote := line.Text[startInLine]
	if (value.Style&yaml.DoubleQuotedStyle != 0 && quote != '"') || (value.Style&yaml.SingleQuotedStyle != 0 && quote != '\'') {
		return 0, "", false
	}
	start := line.ByteOffset + startInLine + 1
	tail := content[start:]
	end := strings.IndexAny(tail, string(quote)+"\n")
	if end < 0 || tail[end] != quote {
		return 0, "", false
	}
	return start, tail[:end], true
}
