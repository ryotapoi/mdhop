package core

import (
	"iter"
	"strings"
	"unicode/utf8"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

type occurrenceKey struct {
	line       int
	raw        string
	kind       string
	inTable    bool
	wikiSyntax string
}

func (link linkOccur) key() occurrenceKey {
	return occurrenceKey{link.lineStart, link.rawLink, link.linkType.String(), link.inTable, link.wikiSyntax}
}

type bodyLinkSpan struct {
	start, end int
}

type bodyOccurrence struct {
	linkOccur
	bodyLinkSpan
	markdownLabelEnd    int
	markdownTitle       bool
	insideMarkdownLabel bool
	selfLink            bool
}

type bodyParagraph struct {
	bodyParagraphSource
	occurrences []bodyOccurrence
	masked      string
}

func parseBody(content string, mode linkmodel.WikilinkMode) iter.Seq[bodyParagraph] {
	lines := strings.Split(content, "\n")
	return parseBodyBlocks(scanBodyBlocks(content, lines, frontmatterEnd(lines), nil), mode)
}

func parseBodyBlocks(blocks bodyBlocks, mode linkmodel.WikilinkMode) iter.Seq[bodyParagraph] {
	return func(yield func(bodyParagraph) bool) {
		for _, source := range blocks.paragraphs {
			if !yield(parseBodyParagraph(source, blocks.definitions, mode)) {
				return
			}
		}
	}
}

func parseBodyParagraph(source bodyParagraphSource, definitions map[string]markdownReferenceDefinition, mode linkmodel.WikilinkMode) bodyParagraph {
	p := bodyParagraph{bodyParagraphSource: source}
	raw := p.raw
	boundaries := scanMarkdownBoundaries(raw, p.line, mode)
	markdown := markdownSpans(source, definitions, boundaries, mode)
	if mode.RecognizesWikilinks() {
		labels := markdown
		for wiki := range bodyWikilinkSpans(raw, boundaries.code, p.line) {
			link, ok := wikilinkOccurrence(wiki.raw, wiki.syntax, wiki.line, p.table)
			if !ok {
				continue
			}
			for len(labels) > 0 && boundaries.close[labels[0].start] < wiki.end {
				labels = labels[1:]
			}
			p.occurrences = append(p.occurrences, bodyOccurrence{
				linkOccur: link, bodyLinkSpan: wiki.bodyLinkSpan,
				insideMarkdownLabel: len(labels) > 0 && labels[0].start < wiki.start,
			})
		}
	}

	masked := []byte(boundaries.text)
	for _, span := range markdown {
		if link, self, ok := markdownBodyOccurrence(span, raw, boundaries, p.table); ok {
			labelEnd := boundaries.close[span.start]
			p.occurrences = append(p.occurrences, bodyOccurrence{
				linkOccur: link, bodyLinkSpan: bodyLinkSpan{span.start, span.end},
				markdownLabelEnd: labelEnd, markdownTitle: boundaries.tails[labelEnd+1].title, selfLink: self,
			})
		}
		blankCode(masked, span.start, span.end)
	}
	p.masked = string(masked)

	offset, lineNum := 0, p.line
	for line := range strings.SplitSeq(p.masked, "\n") {
		trimmed := strings.TrimSpace(line)
		if p.table || (trimmed != "#" && !strings.HasPrefix(trimmed, "# ")) {
			for tag := range bodyTagSpans(line) {
				span := bodyLinkSpan{offset + tag.start, offset + tag.end}
				tagRaw := tagRawLink(raw[span.start:span.end])
				link := linkOccur{target: tagRaw, rawLink: tagRaw, linkType: linkmodel.Tag, lineStart: lineNum, lineEnd: lineNum}
				p.occurrences = append(p.occurrences, bodyOccurrence{linkOccur: link, bodyLinkSpan: span})
			}
		}
		offset += len(line) + 1
		lineNum++
	}
	return p
}

func (p bodyParagraphSource) location(span bodyLinkSpan) LinkLocation {
	return LinkLocation{Start: p.position(span.start), End: p.position(span.end)}
}

func (p bodyParagraphSource) position(offset int) LinkPosition {
	lineOffset := strings.LastIndexByte(p.raw[:offset], '\n') + 1
	column := utf8.RuneCountInString(p.raw[lineOffset:offset]) + 1
	if lineOffset == 0 {
		column += p.columnOffset
	}
	return LinkPosition{
		Line:   p.line + strings.Count(p.raw[:offset], "\n"),
		Column: column,
	}
}
