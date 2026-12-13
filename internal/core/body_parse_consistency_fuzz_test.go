package core

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/testutil"
)

func FuzzBodyParseConsistency(f *testing.F) {
	for _, content := range []string{
		"[ref]\n\n[ref]: E.md#one\n",
		"[[E|`code`]] and ![[E|`x`]]\nLead\nあ [[E|`猫`]] [[E|`犬`]]\n",
		"[guide](Other.md) [guide]\n\n[guide]: E.md\n",
		"\\[guide] [guide]\n\n[guide]: E.md\n",
		"[[Other|[[E]]]] [[E]]\n",
		"[see `code`][guide] [x][guide]\n\n[guide]: E.md#H\n",
		"| Note | Link |\n| --- | --- |\n| [[A\\|alias]] | [x](B.md) #tag [s](#H) |\n",
		"[[A]] [b](B.md)\r\n#tag [c](#H)\r\n\r\n[r][]\r\n\r\n[r]: R.md\r\n",
		"[shown](#H) [#H](#H) [x](B.md#H) [t](#H \"title\") [u](https://example.com/#H)",
		"[![logo](logo.png)](/long/Target.md)",
		"#a/b/c #x/ #日本語/タグ `#code` x#not #1digit",
		"---\ntags: [a]\nlink: \"[[A]]\"\n---\n[[B]] #c [d](D.md)\n",
		"[long `label`\n[[old]] continued](old.md#H)\n\n`[[old]]`\n~~~\n[[old]]\n~~~\n[[old]]",
		"> [[A]] #quote\n> [b](B.md)\n- [[C]] #item\n  [d](#D)\n",
		"x #caf\xe9 y #ok [[caf\xe9]] [s](#caf\xe9)",
	} {
		f.Add(content)
	}
	testutil.FuzzText(f, func(t *testing.T, content string) {
		if len(content) > 4096 {
			t.Skip("content exceeds 4096 bytes")
		}
		checkBodyLocations(t, content, linkmodel.WikilinkStrict)
		checkBodyLocations(t, content, linkmodel.WikilinkOff)
		checkConvertSelfLinks(t, content)
	})
}

// checkBodyLocations requires every body occurrence from parse to receive a
// location whose text and start line match that occurrence.
func checkBodyLocations(t *testing.T, content string, mode linkmodel.WikilinkMode) {
	t.Helper()
	lines := strings.Split(content, "\n")
	file := indexBodyLocations(content, mode)
	for _, link := range linkparse.Parse(content, nil, mode).Links {
		if !mode.RecognizesWikilinks() && (link.LinkType().String() == "wikilink" || link.LinkType().String() == "frontmatter_wikilink") {
			t.Fatalf("off indexed %s %q in %q", link.LinkType(), link.RawLink(), content)
		}
		switch link.LinkType().String() {
		case "wikilink", "markdown", "markdown_reference", "tag":
		default:
			continue
		}
		occ := file.find(locationEdge{
			rawLink:         link.RawLink(),
			wikiSyntax:      link.WikiSyntax(),
			linkType:        link.LinkType(),
			lineStart:       link.LineStart(),
			referenceTarget: link.ReferenceTarget(),
		})
		if occ == nil {
			t.Fatalf("no location for %s %q on line %d in %q", link.LinkType(), link.RawLink(), link.LineStart(), content)
		}
		loc := occ.paragraph.Location(occ.span)
		if loc.Start.Line != link.LineStart() {
			t.Fatalf("location of %s %q starts on line %d, want %d in %q", link.LinkType(), link.RawLink(), loc.Start.Line, link.LineStart(), content)
		}
		source, ok := locationText(lines, loc)
		if !ok {
			t.Fatalf("location %+v of %s %q is outside %q", loc, link.LinkType(), link.RawLink(), content)
		}
		if link.LinkType().String() == "tag" {
			// Indexed tags replace each invalid UTF-8 byte with one U+FFFD.
			source = string([]rune(source))
		}
		if source != link.RawLink() {
			t.Fatalf("source text at location of %s %q is %q in %q", link.LinkType(), link.RawLink(), source, content)
		}
	}
}

func locationText(lines []string, loc LinkLocation) (string, bool) {
	if loc.Start.Line < 1 || loc.End.Line > len(lines) || loc.Start.Line > loc.End.Line {
		return "", false
	}
	start, ok := columnOffset(lines[loc.Start.Line-1], loc.Start.Column)
	if !ok {
		return "", false
	}
	end, ok := columnOffset(lines[loc.End.Line-1], loc.End.Column)
	if !ok {
		return "", false
	}
	text := strings.Join(lines[loc.Start.Line-1:loc.End.Line], "\n")
	end += len(text) - len(lines[loc.End.Line-1])
	if start > end {
		return "", false
	}
	return text[start:end], true
}

// columnOffset converts a 1-based column counted like utf8.RuneCountInString,
// where each invalid byte is one column, to a byte offset.
func columnOffset(line string, column int) (int, bool) {
	offset := 0
	for range column - 1 {
		if offset == len(line) {
			return 0, false
		}
		_, size := utf8.DecodeRuneInString(line[offset:])
		offset += size
	}
	return offset, column >= 1
}

// checkConvertSelfLinks requires convert's self-link decision on each inline
// Markdown occurrence to match how parse produced it: parseLinks emits links
// to other notes and convert also accepts self-links.
func checkConvertSelfLinks(t *testing.T, content string) {
	t.Helper()
	noteLinks := 0
	for _, link := range linkparse.ParseStrict(content).Links {
		if link.LinkType().String() == "markdown" {
			noteLinks++
		}
	}
	for i, link := range conversionOccurrences(content, "wikilink") {
		parsedSelf := i >= noteLinks
		text, url := extractMarkdownParts(link.RawLink())
		if text == "" && url == "" {
			continue
		}
		target, subpath, external := linkparse.MarkdownDestination(url)
		if external {
			t.Fatalf("parse emitted external Markdown link %q in %q", link.RawLink(), content)
		}
		if convertSelf := target == "" && subpath != ""; convertSelf != parsedSelf {
			t.Fatalf("convert self-link %v, parse self-link %v for %q in %q", convertSelf, parsedSelf, link.RawLink(), content)
		}
		if subpath != link.Subpath() {
			t.Fatalf("convert subpath %q, parse subpath %q for %q in %q", subpath, link.Subpath(), link.RawLink(), content)
		}
	}
}

func TestBodyOccurrenceSourceSpans(t *testing.T) {
	const prefix = "---\r\nkey: value\r\n---\r\n\r\n"
	const body = "猫 [[A]] [見出し\r\n続き](B.md) #a/b"
	var found bool
	for p := range linkparse.ParseBody(prefix+body, linkmodel.WikilinkStrict) {
		if found || p.Offset != len(prefix) || p.Raw != body {
			t.Fatalf("paragraph = %+v, want offset %d and %q", p.BodyParagraphSource, len(prefix), body)
		}
		found = true
		want := []struct {
			start, end int
			raw        string
			loc        LinkLocation
		}{
			{4, 9, "[[A]]", LinkLocation{Start: LinkPosition{Line: 5, Column: 3}, End: LinkPosition{Line: 5, Column: 8}}},
			{10, 35, "[見出し\r\n続き](B.md)", LinkLocation{Start: LinkPosition{Line: 5, Column: 9}, End: LinkPosition{Line: 6, Column: 10}}},
			{36, 38, "#a", LinkLocation{Start: LinkPosition{Line: 6, Column: 11}, End: LinkPosition{Line: 6, Column: 13}}},
			{36, 40, "#a/b", LinkLocation{Start: LinkPosition{Line: 6, Column: 11}, End: LinkPosition{Line: 6, Column: 15}}},
		}
		if len(p.Occurrences) != len(want) {
			t.Fatalf("occurrences = %+v, want %d", p.Occurrences, len(want))
		}
		for i, occ := range p.Occurrences {
			expected := want[i]
			if occ.Start != expected.start || occ.End != expected.end || occ.RawLink() != expected.raw ||
				p.Location(occ.BodyLinkSpan) != expected.loc {
				t.Errorf("occurrence %d = [%d,%d) %q at %+v, want %+v",
					i, occ.Start, occ.End, occ.RawLink(), p.Location(occ.BodyLinkSpan), expected)
			}
		}
	}
	if !found {
		t.Fatal("no body paragraph")
	}
}
