package linkparse

import (
	"iter"
	"strings"
	"unicode/utf8"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

type OccurrenceKey struct {
	Line       int
	Raw        string
	Kind       string
	InTable    bool
	WikiSyntax string
}

func (link Link) Key() OccurrenceKey {
	return OccurrenceKey{link.lineStart, link.rawLink, link.linkType.String(), link.inTable, link.wikiSyntax}
}

type BodyLinkSpan struct {
	Start, End int
}

type BodyOccurrence struct {
	Link
	BodyLinkSpan
	MarkdownLabelEnd    int
	MarkdownTitle       bool
	InsideMarkdownLabel bool
	SelfLink            bool
}

type BodyParagraph struct {
	BodyParagraphSource
	Occurrences []BodyOccurrence
	Masked      string
}

func ParseBody(content string, mode linkmodel.WikilinkMode) iter.Seq[BodyParagraph] {
	lines := strings.Split(content, "\n")
	return ParseBodyBlocks(ScanBodyBlocks(content, lines, FrontmatterEnd(lines), nil), mode)
}

func ParseBodyBlocks(blocks bodyBlocks, mode linkmodel.WikilinkMode) iter.Seq[BodyParagraph] {
	return func(yield func(BodyParagraph) bool) {
		for _, source := range blocks.Paragraphs {
			if !yield(ParseBodyParagraph(source, blocks.Definitions, mode)) {
				return
			}
		}
	}
}

func ParseBodyParagraph(source BodyParagraphSource, definitions map[string]markdownReferenceDefinition, mode linkmodel.WikilinkMode) BodyParagraph {
	p := BodyParagraph{BodyParagraphSource: source}
	raw := p.Raw
	boundaries := ScanMarkdownBoundaries(raw, p.Line, mode)
	markdown := MarkdownSpans(source, definitions, boundaries, mode)
	if mode.RecognizesWikilinks() {
		labels := markdown
		for wiki := range BodyWikilinkSpans(raw, boundaries.Code, p.Line) {
			link, ok := WikiOccurrence(wiki.Raw, wiki.Syntax, wiki.Line, p.Table)
			if !ok {
				continue
			}
			for len(labels) > 0 && boundaries.Close[labels[0].Start] < wiki.End {
				labels = labels[1:]
			}
			p.Occurrences = append(p.Occurrences, BodyOccurrence{
				Link: link, BodyLinkSpan: wiki.BodyLinkSpan,
				InsideMarkdownLabel: len(labels) > 0 && labels[0].Start < wiki.Start,
			})
		}
	}

	masked := []byte(boundaries.text)
	for _, span := range markdown {
		if link, self, ok := markdownBodyOccurrence(span, raw, boundaries, p.Table); ok {
			labelEnd := boundaries.Close[span.Start]
			p.Occurrences = append(p.Occurrences, BodyOccurrence{
				Link: link, BodyLinkSpan: BodyLinkSpan{span.Start, span.End},
				MarkdownLabelEnd: labelEnd, MarkdownTitle: boundaries.tails[labelEnd+1].Title, SelfLink: self,
			})
		}
		blankCode(masked, span.Start, span.End)
	}
	p.Masked = string(masked)

	offset, lineNum := 0, p.Line
	for line := range strings.SplitSeq(p.Masked, "\n") {
		trimmed := strings.TrimSpace(line)
		if p.Table || (trimmed != "#" && !strings.HasPrefix(trimmed, "# ")) {
			for tag := range bodyTagSpans(line) {
				span := BodyLinkSpan{offset + tag.Start, offset + tag.End}
				tagRaw := tagRawLink(raw[span.Start:span.End])
				link := Link{target: tagRaw, rawLink: tagRaw, linkType: linkmodel.Tag, lineStart: lineNum, lineEnd: lineNum}
				p.Occurrences = append(p.Occurrences, BodyOccurrence{Link: link, BodyLinkSpan: span})
			}
		}
		offset += len(line) + 1
		lineNum++
	}
	return p
}

func (p BodyParagraphSource) Location(span BodyLinkSpan) LinkLocation {
	return LinkLocation{Start: p.position(span.Start), End: p.position(span.End)}
}

func (p BodyParagraphSource) position(offset int) LinkPosition {
	lineOffset := strings.LastIndexByte(p.Raw[:offset], '\n') + 1
	column := utf8.RuneCountInString(p.Raw[lineOffset:offset]) + 1
	if lineOffset == 0 {
		column += p.columnOffset
	}
	return LinkPosition{
		Line:   p.Line + strings.Count(p.Raw[:offset], "\n"),
		Column: column,
	}
}

type LinkPosition struct {
	Line   int
	Column int
}

type LinkLocation struct {
	Start LinkPosition
	End   LinkPosition
}
