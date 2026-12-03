package core

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"gopkg.in/yaml.v3"
)

type frontmatterRewriteOccurrence struct {
	linkOccur
	start     int
	scalar    *yaml.Node
	supported bool
}

type frontmatterSourceReplacement struct {
	start int
	end   int
	new   string
}

// rewriteFrontmatterCandidate returns a validated, in-memory candidate for a
// set of quoted-frontmatter rewrites used by common rewrite and move preflight paths.
func rewriteFrontmatterCandidate(content []byte, rewrites []rewriteEntry) ([]byte, error) {
	frontmatterRewrites := make([]rewriteEntry, 0, len(rewrites))
	for _, rewrite := range rewrites {
		if rewrite.linkType == LinkTypeFrontmatterWikilink {
			frontmatterRewrites = append(frontmatterRewrites, rewrite)
		}
	}
	if len(frontmatterRewrites) == 0 {
		return append([]byte(nil), content...), nil
	}

	lines := strings.Split(string(content), "\n")
	fmEnd := frontmatterEnd(lines)
	if fmEnd <= 0 {
		rewrite := frontmatterRewrites[0]
		return nil, &missingRewriteLink{rewrite.sourcePath.normalized, rewrite.lineStart, rewrite.rawLink}
	}

	originalDoc, err := parseFrontmatterDocument(lines[:fmEnd+1])
	if err != nil {
		return nil, fmt.Errorf("parse frontmatter source: %w", err)
	}
	occurrences := frontmatterRewriteOccurrences(lines, originalDoc)

	used := make([]bool, len(occurrences))
	expectedOccurrences := make([]linkOccur, len(occurrences))
	for i, occurrence := range occurrences {
		expectedOccurrences[i] = occurrence.linkOccur
	}
	replacements := make([]frontmatterSourceReplacement, 0, len(frontmatterRewrites))
	// Each rewritable scalar is exactly one wikilink, so its planned value is the new raw link.
	expectedValues := make(map[*yaml.Node]string, len(frontmatterRewrites))
	for _, rewrite := range frontmatterRewrites {
		link, ok := singleFrontmatterWikilink(rewrite.newRawLink, rewrite.lineStart)
		if !ok {
			return nil, diagnostic.Errorf("frontmatter wikilink %q has invalid planned replacement %q", rewrite.rawLink, rewrite.newRawLink)
		}

		found := -1
		for i, occurrence := range occurrences {
			if !used[i] && occurrence.lineStart == rewrite.lineStart && occurrence.rawLink == rewrite.rawLink {
				found = i
				break
			}
		}
		if found < 0 {
			return nil, &missingRewriteLink{rewrite.sourcePath.normalized, rewrite.lineStart, rewrite.rawLink}
		}

		occurrence := occurrences[found]
		if !occurrence.supported {
			return nil, fmt.Errorf("frontmatter quoted scalar at line %d cannot prove decoded/source correspondence", rewrite.lineStart)
		}
		used[found] = true
		updated := link
		updated.linkType = LinkTypeFrontmatterWikilink
		updated.frontmatterKey = occurrence.frontmatterKey
		expectedOccurrences[found] = updated
		expectedValues[occurrence.scalar] = rewrite.newRawLink
		replacements = append(replacements, frontmatterSourceReplacement{start: occurrence.start, end: occurrence.start + len(occurrence.rawLink), new: rewrite.newRawLink})
	}

	candidate := applyFrontmatterSourceReplacements(string(content), replacements)
	candidateLines := strings.Split(candidate, "\n")
	if candidateEnd := frontmatterEnd(candidateLines); candidateEnd != fmEnd {
		return nil, fmt.Errorf("frontmatter wikilink rewrite changes frontmatter boundaries")
	}
	candidateDoc, err := parseFrontmatterDocument(candidateLines[:fmEnd+1])
	if err != nil {
		return nil, fmt.Errorf("frontmatter wikilink rewrite produces invalid YAML: %w", err)
	}
	if !sameFrontmatterMeaning(originalDoc, candidateDoc, expectedValues) {
		return nil, fmt.Errorf("frontmatter wikilink rewrite changes YAML interpretation")
	}
	if !slices.Equal(frontmatterWikilinkOccurrences(candidate), expectedOccurrences) {
		return nil, fmt.Errorf("frontmatter wikilink rewrite does not match the planned occurrence sequence")
	}
	return []byte(candidate), nil
}

func parseFrontmatterDocument(lines []string) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:len(lines)-1], "\n")), &doc); err != nil {
		return nil, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("frontmatter is not a YAML mapping")
	}
	return &doc, nil
}

func frontmatterRewriteOccurrences(lines []string, doc *yaml.Node) []frontmatterRewriteOccurrence {
	var occurrences []frontmatterRewriteOccurrence
	for i := 0; i < len(doc.Content[0].Content)-1; i += 2 {
		key, value := doc.Content[0].Content[i], doc.Content[0].Content[i+1]
		if key.Value != "tags" {
			occurrences = appendRewriteOccurrences(lines, key.Value, value, occurrences)
		}
	}
	return occurrences
}

func appendRewriteOccurrences(lines []string, key string, value *yaml.Node, out []frontmatterRewriteOccurrence) []frontmatterRewriteOccurrence {
	if value == nil || value.Tag == "!!null" {
		return out
	}
	if value.Kind == yaml.SequenceNode {
		for _, item := range value.Content {
			out = appendRewriteOccurrences(lines, key, item, out)
		}
		return out
	}
	if value.Kind != yaml.ScalarNode || value.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) == 0 {
		return out
	}
	link, ok := singleFrontmatterWikilink(value.Value, value.Line+1)
	if !ok {
		return out
	}

	start, literal, ok := quotedScalarSource(lines, value)
	link.linkType = LinkTypeFrontmatterWikilink
	link.frontmatterKey = key
	return append(out, frontmatterRewriteOccurrence{
		linkOccur: link,
		start:     start,
		scalar:    value,
		supported: ok && literal == value.Value,
	})
}

// quotedScalarSource returns the file offset and source text between the
// quotes of a single-line quoted scalar.
func quotedScalarSource(lines []string, value *yaml.Node) (int, string, bool) {
	if value.Line < 1 || value.Line >= len(lines) {
		return 0, "", false
	}
	line := lines[value.Line] // YAML line 1 is file line 2; Node.Column is UTF-8 character based.
	startInLine, ok := utf8ColumnOffset(line, value.Column)
	if !ok || startInLine >= len(line) {
		return 0, "", false
	}
	quote := line[startInLine]
	if (value.Style&yaml.DoubleQuotedStyle != 0 && quote != '"') || (value.Style&yaml.SingleQuotedStyle != 0 && quote != '\'') {
		return 0, "", false
	}
	literal, _, ok := strings.Cut(line[startInLine+1:], string(quote))
	if !ok {
		return 0, "", false
	}
	return fileOffset(lines, value.Line) + startInLine + 1, literal, true
}

func utf8ColumnOffset(line string, column int) (int, bool) {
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

func fileOffset(lines []string, line int) int {
	offset := 0
	for i := 0; i < line; i++ {
		offset += len(lines[i]) + 1
	}
	return offset
}

func applyFrontmatterSourceReplacements(content string, replacements []frontmatterSourceReplacement) string {
	sort.Slice(replacements, func(i, j int) bool { return replacements[i].start > replacements[j].start })
	for i := 1; i < len(replacements); i++ {
		if replacements[i-1].start < replacements[i].end {
			panic("overlapping frontmatter source replacements")
		}
	}
	for _, replacement := range replacements {
		content = content[:replacement.start] + replacement.new + content[replacement.end:]
	}
	return content
}

func frontmatterWikilinkOccurrences(content string) []linkOccur {
	var out []linkOccur
	for _, occurrence := range parseLinks(content).Links {
		if occurrence.linkType == LinkTypeFrontmatterWikilink {
			out = append(out, occurrence)
		}
	}
	return out
}

func sameFrontmatterMeaning(original, candidate *yaml.Node, expected map[*yaml.Node]string) bool {
	var same func(*yaml.Node, *yaml.Node) bool
	same = func(left, right *yaml.Node) bool {
		if left.Kind != right.Kind || left.Tag != right.Tag || left.Style != right.Style || len(left.Content) != len(right.Content) {
			return false
		}
		want := left.Value
		if replacement, ok := expected[left]; ok {
			want = replacement
		}
		if right.Value != want {
			return false
		}
		for i := range left.Content {
			if !same(left.Content[i], right.Content[i]) {
				return false
			}
		}
		return true
	}
	return same(original, candidate)
}
