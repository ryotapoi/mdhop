package core

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/linkparse"
)

func moveBodyDestinationOracle(link linkOccur, to string) string {
	raw := link.RawLink()
	name := strings.TrimSuffix(to, ".md")
	if link.LinkType().String() == "wikilink" {
		parts := linkparse.SplitWikilinkParts(raw, link.WikiSyntax(), link.InTable())
		return "[[" + name + parts.Subpath + parts.Alias + "]]"
	}

	tail, ok := linkparse.MarkdownRawLinkTail(raw, linkmodel.WikilinkStrict)
	if !ok {
		return raw
	}
	if strings.HasSuffix(strings.ToLower(link.Target()), ".md") {
		name = to
	}
	destination := "/" + escapeMoveBodyOraclePath(name)
	if fragment, ok := strings.CutPrefix(link.Subpath(), "#"); ok {
		destination += "#" + escapeMoveBodyOraclePath(fragment)
	}
	if tail.Title || raw[tail.Start-1] == '<' {
		return raw[tail.Open:tail.Start] + destination + raw[tail.End:]
	}
	return "(" + destination + ")"
}

func rewrittenBodyDestination(link linkOccur) string {
	raw := link.RawLink()
	if link.LinkType().String() == "markdown" {
		if tail, ok := linkparse.MarkdownRawLinkTail(raw, linkmodel.WikilinkStrict); ok {
			return raw[tail.Open:]
		}
	}
	return raw
}

func escapeMoveBodyOraclePath(value string) string {
	var escaped strings.Builder
	for i := range len(value) {
		ch := value[i]
		if ch > ' ' && ch != 127 && !strings.ContainsRune("%#&\\()[]<>|:`", rune(ch)) {
			escaped.WriteByte(ch)
		} else {
			fmt.Fprintf(&escaped, "%%%02X", ch)
		}
	}
	return escaped.String()
}

type bodyRewriteOccurrence struct {
	kind string
	line int
	raw  string
}

type bodyRewriteSpelling struct {
	withoutNestedWikis, display string
}

type bodyRewriteSpan struct {
	key                         bodyRewriteOccurrence
	start, end                  int
	withoutNestedWikis, display string
}

type bodyRewriteParagraph struct {
	wikis     []bodyRewriteSpan
	markdowns []bodyRewriteSpan
}

func takeBodyRewriteSpelling(t *testing.T, spellings map[bodyRewriteOccurrence][]bodyRewriteSpelling, link linkOccur) bodyRewriteSpelling {
	t.Helper()
	if link.LinkType().String() == "tag" {
		return bodyRewriteSpelling{withoutNestedWikis: link.RawLink(), display: link.RawLink()}
	}
	key := bodyRewriteOccurrence{link.LinkType().String(), link.LineStart(), link.RawLink()}
	occurrences := spellings[key]
	if len(occurrences) == 0 {
		t.Fatalf("oracle could not locate parsed link: %+v", link)
	}
	spellings[key] = occurrences[1:]
	return occurrences[0]
}

func spellingsOf(layout []bodyRewriteParagraph) map[bodyRewriteOccurrence][]bodyRewriteSpelling {
	spellings := make(map[bodyRewriteOccurrence][]bodyRewriteSpelling)
	for _, paragraph := range layout {
		for _, spans := range [][]bodyRewriteSpan{paragraph.wikis, paragraph.markdowns} {
			for _, span := range spans {
				spellings[span.key] = append(spellings[span.key], bodyRewriteSpelling{span.withoutNestedWikis, span.display})
			}
		}
	}
	return spellings
}

func bodyRewriteLayout(content string) []bodyRewriteParagraph {
	var layout []bodyRewriteParagraph
	lines := strings.Split(content, "\n")
	blocks := linkparse.ScanBodyBlocks(content, lines, 0, nil)
	withMarker := func(raw string, start int) int {
		if start > 0 && raw[start-1] == '!' {
			return start - 1
		}
		return start
	}
	for _, source := range blocks.Paragraphs {
		lineNum, raw := source.Line, source.Raw
		boundaries := linkparse.ScanMarkdownBoundaries(raw, lineNum, linkmodel.WikilinkStrict)
		var paragraph bodyRewriteParagraph
		for wiki := range linkparse.BodyWikilinkSpans(raw, boundaries.Code, lineNum) {
			from := withMarker(raw, wiki.Start)
			parts := linkparse.SplitWikilinkParts(wiki.Raw, wiki.Syntax, source.Table)
			alias := wiki.End - 2 - len(parts.Alias)
			paragraph.wikis = append(paragraph.wikis, bodyRewriteSpan{
				key:                bodyRewriteOccurrence{"wikilink", wiki.Line, wiki.Raw},
				start:              wiki.Start,
				end:                wiki.End,
				withoutNestedWikis: raw[from:wiki.End],
				display:            raw[from:wiki.Start] + raw[alias:wiki.End-2],
			})
		}
		for _, span := range linkparse.MarkdownSpans(source, blocks.Definitions, boundaries, linkmodel.WikilinkStrict) {
			rawLink := raw[span.Start:span.End]
			line := boundaries.Line[span.Start]
			if _, ok := linkparse.MarkdownOccurrence(span.Destination, rawLink, span.Typ, line); !ok {
				continue
			}
			from := withMarker(raw, span.Start)
			labelEnd := boundaries.Close[span.Start]
			paragraph.markdowns = append(paragraph.markdowns, bodyRewriteSpan{
				key:                bodyRewriteOccurrence{span.Typ.String(), line, rawLink},
				start:              span.Start,
				end:                span.End,
				withoutNestedWikis: withoutWikilinks(raw, from, span.End, paragraph.wikis),
				display:            withoutWikilinks(raw, from, labelEnd+1, paragraph.wikis),
			})
		}
		layout = append(layout, paragraph)
	}
	return layout
}

func withoutWikilinks(raw string, start, end int, wikis []bodyRewriteSpan) string {
	var spelling strings.Builder
	for _, wiki := range wikis {
		if wiki.start >= start && wiki.end <= end {
			spelling.WriteString(raw[start:wiki.start])
			spelling.WriteByte(0)
			start = wiki.end
		}
	}
	spelling.WriteString(raw[start:end])
	return spelling.String()
}

func sameUnselectedBodyLink(old, got linkOccur) bool {
	if !old.LinkType().UsesMarkdownDestination() {
		return reflect.DeepEqual(old, got)
	}
	return old.Target() == got.Target() &&
		old.IsBasename() == got.IsBasename() &&
		old.IsRelative() == got.IsRelative() &&
		old.LinkType().String() == got.LinkType().String() &&
		old.WikiSyntax() == got.WikiSyntax() &&
		old.FrontmatterKey() == got.FrontmatterKey() &&
		old.ReferenceTarget() == got.ReferenceTarget() &&
		old.ReferenceDefinitionLine() == got.ReferenceDefinitionLine() &&
		old.InTable() == got.InTable() &&
		old.Subpath() == got.Subpath() &&
		old.LineStart() == got.LineStart() &&
		old.LineEnd() == got.LineEnd()
}
