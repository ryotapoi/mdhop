package core

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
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
		if rewrite.linkType.IsWikilink() && !rewrite.linkType.Body() {
			frontmatterRewrites = append(frontmatterRewrites, rewrite)
		}
	}
	if len(frontmatterRewrites) == 0 {
		return append([]byte(nil), content...), nil
	}

	original := string(content)
	lines := strings.Split(original, "\n")
	fmEnd := frontmatterEnd(lines)
	if fmEnd <= 0 {
		rewrite := frontmatterRewrites[0]
		return nil, &missingRewriteLink{rewrite.sourcePath.String(), rewrite.lineStart, rewrite.rawLink}
	}

	originalMapping, err := parseFrontmatterMapping(lines[:fmEnd+1])
	if err != nil {
		return nil, fmt.Errorf("parse frontmatter source: %w", err)
	}
	occurrences := frontmatterRewriteOccurrences(original, splitFrontmatterYAMLLines(lines[:fmEnd+1]), originalMapping)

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
			return nil, &missingRewriteLink{rewrite.sourcePath.String(), rewrite.lineStart, rewrite.rawLink}
		}

		occurrence := occurrences[found]
		if !occurrence.supported {
			return nil, fmt.Errorf("frontmatter quoted scalar at line %d cannot prove decoded/source correspondence", rewrite.lineStart)
		}
		used[found] = true
		updated := link
		updated.linkType = linkmodel.FrontmatterWikilink
		updated.frontmatterKey = occurrence.frontmatterKey
		expectedOccurrences[found] = updated
		expectedValues[occurrence.scalar] = rewrite.newRawLink
		replacements = append(replacements, frontmatterSourceReplacement{start: occurrence.start, end: occurrence.start + len(occurrence.rawLink), new: rewrite.newRawLink})
	}

	candidate := applyFrontmatterSourceReplacements(original, replacements)
	candidateLines := strings.Split(candidate, "\n")
	if candidateEnd := frontmatterEnd(candidateLines); candidateEnd != fmEnd {
		return nil, fmt.Errorf("frontmatter wikilink rewrite changes frontmatter boundaries")
	}
	candidateMapping, err := parseFrontmatterMapping(candidateLines[:fmEnd+1])
	if err != nil {
		return nil, fmt.Errorf("frontmatter wikilink rewrite produces invalid YAML: %w", err)
	}
	if !sameFrontmatterMeaning(originalMapping, candidateMapping, expectedValues) {
		return nil, fmt.Errorf("frontmatter wikilink rewrite changes YAML interpretation")
	}
	if !reflect.DeepEqual(frontmatterWikilinkOccurrences(candidate), expectedOccurrences) {
		return nil, fmt.Errorf("frontmatter wikilink rewrite does not match the planned occurrence sequence")
	}
	return []byte(candidate), nil
}

func frontmatterRewriteOccurrences(content string, source frontmatterSource, mapping *yaml.Node) []frontmatterRewriteOccurrence {
	var occurrences []frontmatterRewriteOccurrence
	for link, node := range source.wikilinks(mapping) {
		start, literal, ok := source.quotedScalar(content, node)
		occurrences = append(occurrences, frontmatterRewriteOccurrence{
			linkOccur: link,
			start:     start,
			scalar:    node,
			supported: ok && literal == node.Value,
		})
	}
	return occurrences
}

func (s frontmatterSource) quotedScalar(content string, value *yaml.Node) (int, string, bool) {
	if value.Line < 1 || value.Line > len(s) {
		return 0, "", false
	}
	line := s[value.Line-1]
	startInLine, ok := utf8ColumnOffset(line.text, value.Column)
	if !ok || startInLine >= len(line.text) {
		return 0, "", false
	}
	quote := line.text[startInLine]
	if (value.Style&yaml.DoubleQuotedStyle != 0 && quote != '"') || (value.Style&yaml.SingleQuotedStyle != 0 && quote != '\'') {
		return 0, "", false
	}
	start := line.byteOffset + startInLine + 1
	tail := content[start:]
	end := strings.IndexAny(tail, string(quote)+"\n")
	if end < 0 || tail[end] != quote {
		return 0, "", false
	}
	return start, tail[:end], true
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
		if occurrence.linkType.IsWikilink() && !occurrence.linkType.Body() {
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
