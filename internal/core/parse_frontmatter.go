package core

import (
	"cmp"
	"fmt"
	"iter"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// FrontmatterEntry is a single key/value occurrence in YAML frontmatter.
type FrontmatterEntry struct {
	Key   string
	Value string
	Line  int
}

// frontmatterResult holds links and metadata extracted from YAML frontmatter.
type frontmatterResult struct {
	links []frontmatterLink
	meta  []FrontmatterEntry
}

type frontmatterLink struct {
	linkOccur
	yamlLine int
	column   int
}

type frontmatterSource []frontmatterYAMLLine

type frontmatterYAMLLine struct {
	text       string
	fileLine   int
	byteOffset int
}

// frontmatterEnd returns the line index of the closing "---" of frontmatter.
// Returns -1 if no valid frontmatter is found.
func frontmatterEnd(lines []string) int {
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

// parseFrontmatter extracts tags and metadata from YAML frontmatter.
// lines should include the opening and closing "---".
func parseFrontmatter(lines []string, linkKeys []string, mode WikilinkMode) frontmatterResult {
	mapping, err := parseFrontmatterMapping(lines)
	if err != nil {
		return frontmatterResult{}
	}

	var fr frontmatterResult
	source := splitFrontmatterYAMLLines(lines)
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		key := mapping.Content[i].Value
		linkKey := slices.Contains(linkKeys, key)
		for entry, node := range source.metaValues(key, mapping.Content[i+1]) {
			fr.meta = append(fr.meta, entry)
			if key == "tags" {
				fr.addTagLinks(entry, node)
			} else if linkKey {
				if link, ok := frontmatterPathOccur(entry.Value, entry.Line); ok {
					link.frontmatterKey = key
					if isFrontmatterBlockScalar(node) {
						link.lineEnd = source.blockScalarEndLine(node)
					}
					fr.links = append(fr.links, frontmatterLink{link, node.Line, node.Column})
				}
			}
		}
	}
	if mode.recognizesWikilinks() {
		for link, node := range source.wikilinks(mapping) {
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

func parseFrontmatterMapping(lines []string) (*yaml.Node, error) {
	doc, err := decodeFrontmatterDocument(lines)
	if err != nil {
		return nil, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("frontmatter is not a YAML mapping")
	}
	return doc.Content[0], nil
}

func (s frontmatterSource) wikilinks(mapping *yaml.Node) iter.Seq2[linkOccur, *yaml.Node] {
	return func(yield func(linkOccur, *yaml.Node) bool) {
		for i := 0; i < len(mapping.Content)-1; i += 2 {
			key, value := mapping.Content[i], mapping.Content[i+1]
			if key.Value != "tags" && !s.walkWikilinks(key.Value, value, yield) {
				return
			}
		}
	}
}

func (s frontmatterSource) walkWikilinks(key string, node *yaml.Node, yield func(linkOccur, *yaml.Node) bool) bool {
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
			if link, ok := singleFrontmatterWikilink(node.Value, s.fileLine(node)); ok {
				link.linkType = LinkTypeFrontmatterWikilink
				link.frontmatterKey = key
				return yield(link, node)
			}
		}
	}
	return true
}

func (s frontmatterSource) fileLine(node *yaml.Node) int {
	if node.Line < 1 || node.Line > len(s) {
		return node.Line + 1
	}
	return s[node.Line-1].fileLine
}

func (s frontmatterSource) metaValues(key string, node *yaml.Node) iter.Seq2[FrontmatterEntry, *yaml.Node] {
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

func isFrontmatterBlockScalar(node *yaml.Node) bool {
	return node.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0
}

func (s frontmatterSource) blockScalarEndLine(value *yaml.Node) int {
	start := value.Line - 1
	fileLine := s.fileLine(value)
	if start < 0 || start >= len(s) {
		return fileLine
	}
	offset, ok := utf8ColumnOffset(s[start].text, value.Column)
	if !ok {
		return fileLine
	}
	header := blockScalarHeaderLine(s, start, offset)
	if header < 0 {
		return fileLine
	}

	// YAML may fold ordinary lines, but preserves breaks before content made of spaces.
	content := strings.TrimRightFunc(value.Value, isYAMLBlockLineBreak)
	remaining, trailingBreaks := blockScalarExtent(content)
	for line := header + 1; line < len(s); line++ {
		characters, _ := blockScalarExtent(s[line].text)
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

func splitFrontmatterYAMLLines(fileLines []string) frontmatterSource {
	lines := make(frontmatterSource, 0, len(fileLines)-2)
	fileOffset := len(fileLines[0]) + 1
	for index, physicalLine := range fileLines[1 : len(fileLines)-1] {
		line := strings.TrimSuffix(physicalLine, "\r")
		start := 0
		for offset, r := range line {
			if isYAMLBlockLineBreak(r) {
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
		for field := range strings.FieldsSeq(lines[line].text[offset:]) {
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
		case isYAMLBlockLineBreak(r):
			trailingBreaks++
		case r != ' ':
			characters++
			trailingBreaks = 0
		}
	}
	return characters, trailingBreaks
}

func isYAMLBlockLineBreak(r rune) bool {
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
			linkOccur: linkOccur{
				target:         prefix,
				linkType:       LinkTypeFrontmatter,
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

// frontmatterPathOccur classifies a single link-key value as a
// frontmatter_path linkOccur. ok is false for skipped values: empty, external
// URIs, and values containing "[[" (well-formed wikilinks are
// already parsed as frontmatter_wikilink; broken ones are not paths either).
func frontmatterPathOccur(value string, line int) (linkOccur, bool) {
	v := strings.TrimSpace(value)
	if v == "" || isURL(v) || strings.Contains(v, "[[") {
		return linkOccur{}, false
	}
	// normalizeBasename only strips a ".md" suffix, never a leading "./" or
	// "../", so isRelative classification (computed from v) stays valid for
	// the normalized target.
	return linkOccur{
		target:     normalizeBasename(v),
		isBasename: isBasenameLink(v),
		isRelative: isRelativePath(v),
		linkType:   LinkTypeFrontmatterPath,
		rawLink:    value,
		lineStart:  line,
		lineEnd:    line,
	}, true
}

// singleFrontmatterWikilink accepts only a decoded value occupied entirely by
// one wikilink. Body parsing continues to accept multiple links and prose.
func singleFrontmatterWikilink(value string, line int) (linkOccur, bool) {
	links := parseWikiLinks(value, value, line)
	if len(links) != 1 || links[0].rawLink != value {
		return linkOccur{}, false
	}
	return links[0], true
}
