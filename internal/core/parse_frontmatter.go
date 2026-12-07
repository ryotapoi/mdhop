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
	column int
}

type frontmatterSource struct {
	fileLines []string
	yamlLines []frontmatterYAMLLine
}

type frontmatterYAMLLine struct {
	text     string
	fileLine int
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
	source := frontmatterSource{fileLines: lines}
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		key := mapping.Content[i]
		val := mapping.Content[i+1]
		if key.Value == "tags" {
			fr.collectTags(val)
			continue
		}
		fr.collectProperty(key.Value, val, 0, slices.Contains(linkKeys, key.Value), &source)
	}
	if mode.recognizesWikilinks() {
		for link, node := range frontmatterWikilinks(mapping) {
			fr.links = append(fr.links, frontmatterLink{link, node.Column})
		}
	}
	slices.SortStableFunc(fr.links, func(a, b frontmatterLink) int {
		return cmp.Or(cmp.Compare(a.lineStart, b.lineStart), cmp.Compare(a.column, b.column))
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

func frontmatterWikilinks(mapping *yaml.Node) iter.Seq2[linkOccur, *yaml.Node] {
	return func(yield func(linkOccur, *yaml.Node) bool) {
		for i := 0; i < len(mapping.Content)-1; i += 2 {
			key, value := mapping.Content[i], mapping.Content[i+1]
			if key.Value != "tags" && !walkFrontmatterWikilinks(key.Value, value, yield) {
				return
			}
		}
	}
}

func walkFrontmatterWikilinks(key string, node *yaml.Node, yield func(linkOccur, *yaml.Node) bool) bool {
	if node.Tag == "!!null" {
		return true
	}
	switch node.Kind {
	case yaml.SequenceNode:
		for _, item := range node.Content {
			if !walkFrontmatterWikilinks(key, item, yield) {
				return false
			}
		}
	case yaml.ScalarNode:
		if node.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0 {
			if link, ok := singleFrontmatterWikilink(node.Value, frontmatterFileLine(node)); ok {
				link.linkType = LinkTypeFrontmatterWikilink
				link.frontmatterKey = key
				return yield(link, node)
			}
		}
	}
	return true
}

// frontmatterFileLine converts a 1-based YAML line to its file line below the opening "---".
func frontmatterFileLine(node *yaml.Node) int {
	return node.Line + 1
}

func (fr *frontmatterResult) collectProperty(key string, val *yaml.Node, depth int, linkKey bool, source *frontmatterSource) {
	if val.Tag == "!!null" {
		return
	}
	switch val.Kind {
	case yaml.ScalarNode:
		if val.Value == "" {
			return
		}
		line := frontmatterFileLine(val)
		if depth <= 1 {
			fr.meta = append(fr.meta, FrontmatterEntry{Key: key, Value: val.Value, Line: line})
			if linkKey {
				if link, ok := frontmatterPathOccur(val.Value, line); ok {
					link.frontmatterKey = key
					if val.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
						link.lineEnd = source.blockScalarEndLine(val)
					}
					fr.links = append(fr.links, frontmatterLink{link, val.Column})
				}
			}
		}
	case yaml.SequenceNode:
		for _, item := range val.Content {
			fr.collectProperty(key, item, depth+1, linkKey, source)
		}
	}
}

func (s *frontmatterSource) blockScalarEndLine(value *yaml.Node) int {
	if s.yamlLines == nil {
		s.yamlLines = splitFrontmatterYAMLLines(s.fileLines)
	}
	start := value.Line - 1
	if start >= len(s.yamlLines) {
		return frontmatterFileLine(value)
	}
	offset, ok := utf8ColumnOffset(s.yamlLines[start].text, value.Column)
	if !ok {
		return frontmatterFileLine(value)
	}
	header := blockScalarHeaderLine(s.yamlLines, start, offset)
	if header < 0 {
		return frontmatterFileLine(value)
	}

	// YAML may fold ordinary lines, but preserves breaks before content made of spaces.
	content := strings.TrimRightFunc(value.Value, isYAMLBlockLineBreak)
	remaining, trailingBreaks := blockScalarExtent(content)
	for line := header + 1; line < len(s.yamlLines); line++ {
		characters, _ := blockScalarExtent(s.yamlLines[line].text)
		remaining -= characters
		if remaining <= 0 {
			end := line + trailingBreaks
			if end < len(s.yamlLines) {
				return max(frontmatterFileLine(value), s.yamlLines[end].fileLine)
			}
			break
		}
	}
	return frontmatterFileLine(value)
}

func splitFrontmatterYAMLLines(fileLines []string) []frontmatterYAMLLine {
	lines := make([]frontmatterYAMLLine, 0, len(fileLines)-2)
	for index, line := range fileLines[1 : len(fileLines)-1] {
		line = strings.TrimSuffix(line, "\r")
		start := 0
		for offset, r := range line {
			if isYAMLBlockLineBreak(r) {
				lines = append(lines, frontmatterYAMLLine{text: line[start:offset], fileLine: index + 2})
				start = offset + utf8.RuneLen(r)
			}
		}
		lines = append(lines, frontmatterYAMLLine{text: line[start:], fileLine: index + 2})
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

// collectTags handles the "tags" key, producing both links (with nested expansion)
// and metadata (normalized: # prefix removed, no nested expansion).
func (fr *frontmatterResult) collectTags(val *yaml.Node) {
	if val.Tag == "!!null" {
		return
	}
	switch val.Kind {
	case yaml.SequenceNode:
		for _, item := range val.Content {
			if item.Kind != yaml.ScalarNode || item.Value == "" || item.Tag == "!!null" {
				continue
			}
			fr.addTag(strings.TrimPrefix(item.Value, "#"), item)
		}
	case yaml.ScalarNode:
		for _, tag := range strings.Split(val.Value, ",") {
			if normalized := strings.TrimPrefix(strings.TrimSpace(tag), "#"); normalized != "" {
				fr.addTag(normalized, val)
			}
		}
	}
}

// addTag records a normalized tag name (without #) and links each of its indexed prefixes.
func (fr *frontmatterResult) addTag(normalized string, node *yaml.Node) {
	fileLine := frontmatterFileLine(node)
	fr.meta = append(fr.meta, FrontmatterEntry{Key: "tags", Value: normalized, Line: fileLine})
	parts := strings.Split(normalized, "/")
	for j := range parts {
		prefix := "#" + strings.Join(parts[:j+1], "/")
		fr.links = append(fr.links, frontmatterLink{
			linkOccur: linkOccur{
				target:         prefix,
				linkType:       LinkTypeFrontmatter,
				rawLink:        prefix,
				frontmatterKey: "tags",
				lineStart:      fileLine,
				lineEnd:        fileLine,
			},
			column: node.Column,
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
