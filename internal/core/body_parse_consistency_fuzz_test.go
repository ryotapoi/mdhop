package core

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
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
	f.Fuzz(func(t *testing.T, content string) {
		failSkippedSeed(t)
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
	for _, link := range parseLinksWithLinkKeys(content, nil, mode).Links {
		if !mode.RecognizesWikilinks() && (link.linkType.String() == "wikilink" || link.linkType.String() == "frontmatter_wikilink") {
			t.Fatalf("off indexed %s %q in %q", link.linkType, link.rawLink, content)
		}
		switch link.linkType.String() {
		case "wikilink", "markdown", "markdown_reference", "tag":
		default:
			continue
		}
		occ := file.find(locationEdge{
			rawLink:         link.rawLink,
			wikiSyntax:      link.wikiSyntax,
			linkType:        link.linkType,
			lineStart:       link.lineStart,
			referenceTarget: link.referenceTarget,
		})
		if occ == nil {
			t.Fatalf("no location for %s %q on line %d in %q", link.linkType, link.rawLink, link.lineStart, content)
		}
		loc := occ.paragraph.location(occ.span)
		if loc.Start.Line != link.lineStart {
			t.Fatalf("location of %s %q starts on line %d, want %d in %q", link.linkType, link.rawLink, loc.Start.Line, link.lineStart, content)
		}
		source, ok := locationText(lines, loc)
		if !ok {
			t.Fatalf("location %+v of %s %q is outside %q", loc, link.linkType, link.rawLink, content)
		}
		if link.linkType.String() == "tag" {
			// Indexed tags replace each invalid UTF-8 byte with one U+FFFD.
			source = string([]rune(source))
		}
		if source != link.rawLink {
			t.Fatalf("source text at location of %s %q is %q in %q", link.linkType, link.rawLink, source, content)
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
	for _, link := range parseLinks(content).Links {
		if link.linkType.String() == "markdown" {
			noteLinks++
		}
	}
	for i, link := range conversionOccurrences(content, "wikilink") {
		parsedSelf := i >= noteLinks
		text, url := extractMarkdownParts(link.rawLink)
		if text == "" && url == "" {
			continue
		}
		target, subpath, external := markdownDestination(url)
		if external {
			t.Fatalf("parse emitted external Markdown link %q in %q", link.rawLink, content)
		}
		if convertSelf := target == "" && subpath != ""; convertSelf != parsedSelf {
			t.Fatalf("convert self-link %v, parse self-link %v for %q in %q", convertSelf, parsedSelf, link.rawLink, content)
		}
		if subpath != link.subpath {
			t.Fatalf("convert subpath %q, parse subpath %q for %q in %q", subpath, link.subpath, link.rawLink, content)
		}
	}
}

func TestBodyOccurrenceSourceSpans(t *testing.T) {
	const prefix = "---\r\nkey: value\r\n---\r\n\r\n"
	const body = "猫 [[A]] [見出し\r\n続き](B.md) #a/b"
	var found bool
	for p := range parseBody(prefix+body, linkmodel.WikilinkStrict) {
		if found || p.offset != len(prefix) || p.raw != body {
			t.Fatalf("paragraph = %+v, want offset %d and %q", p.bodyParagraphSource, len(prefix), body)
		}
		found = true
		want := []struct {
			start, end int
			raw        string
			loc        LinkLocation
		}{
			{4, 9, "[[A]]", LinkLocation{LinkPosition{5, 3}, LinkPosition{5, 8}}},
			{10, 35, "[見出し\r\n続き](B.md)", LinkLocation{LinkPosition{5, 9}, LinkPosition{6, 10}}},
			{36, 38, "#a", LinkLocation{LinkPosition{6, 11}, LinkPosition{6, 13}}},
			{36, 40, "#a/b", LinkLocation{LinkPosition{6, 11}, LinkPosition{6, 15}}},
		}
		if len(p.occurrences) != len(want) {
			t.Fatalf("occurrences = %+v, want %d", p.occurrences, len(want))
		}
		for i, occ := range p.occurrences {
			expected := want[i]
			if occ.start != expected.start || occ.end != expected.end || occ.rawLink != expected.raw ||
				p.location(occ.bodyLinkSpan) != expected.loc {
				t.Errorf("occurrence %d = [%d,%d) %q at %+v, want %+v",
					i, occ.start, occ.end, occ.rawLink, p.location(occ.bodyLinkSpan), expected)
			}
		}
	}
	if !found {
		t.Fatal("no body paragraph")
	}
}
