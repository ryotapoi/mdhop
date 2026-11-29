package core

import (
	"slices"
	"strings"
	"testing"
)

func parseLinksSlice(content string) []linkOccur {
	return parseLinks(content).Links
}

func TestSplitWikilinkParts(t *testing.T) {
	tests := []struct {
		rawLink       string
		wantTarget    string
		wantSubpath   string
		wantAliasPart string
	}{
		{rawLink: "[[Target]]", wantTarget: "Target"},
		{rawLink: "[[Target|alias]]", wantTarget: "Target", wantAliasPart: "|alias"},
		{rawLink: "[[Target#Heading|alias]]", wantTarget: "Target", wantSubpath: "#Heading", wantAliasPart: "|alias"},
		{rawLink: "[[#Heading|]]", wantSubpath: "#Heading", wantAliasPart: "|"},
		{rawLink: "[[Target", wantTarget: "Target"},
		{rawLink: "Target]]", wantTarget: "Target"},
	}

	for _, tt := range tests {
		t.Run(tt.rawLink, func(t *testing.T) {
			got := splitWikilinkParts(tt.rawLink)
			if got.target != tt.wantTarget || got.subpath != tt.wantSubpath || got.alias != tt.wantAliasPart {
				t.Errorf("splitWikilinkParts(%q) = %#v, want target=%q subpath=%q alias=%q",
					tt.rawLink, got, tt.wantTarget, tt.wantSubpath, tt.wantAliasPart)
			}
		})
	}
}

func TestParseWikiLinkBasic(t *testing.T) {
	links := parseLinksSlice("# A\n\n[[B]]\n")
	var found bool
	for _, l := range links {
		if l.linkType == LinkTypeWikilink && l.target == "B" && l.isBasename {
			found = true
			if l.rawLink != "[[B]]" {
				t.Errorf("rawLink = %q, want [[B]]", l.rawLink)
			}
			if l.lineStart != 3 || l.lineEnd != 3 {
				t.Errorf("line = %d-%d, want 3-3", l.lineStart, l.lineEnd)
			}
		}
	}
	if !found {
		t.Fatalf("wikilink to B not found, got %+v", links)
	}
}

func TestParseWikiLinkWithAlias(t *testing.T) {
	links := parseLinksSlice("[[B|alias]]\n")
	if len(links) != 1 {
		t.Fatalf("expected 1 link, got %d", len(links))
	}
	l := links[0]
	if l.target != "B" {
		t.Errorf("target = %q, want B", l.target)
	}
	if l.rawLink != "[[B|alias]]" {
		t.Errorf("rawLink = %q, want [[B|alias]]", l.rawLink)
	}
}

func TestParseWikiLinkWithSubpath(t *testing.T) {
	links := parseLinksSlice("[[B#heading]]\n")
	if len(links) != 1 {
		t.Fatalf("expected 1 link, got %d", len(links))
	}
	l := links[0]
	if l.target != "B" {
		t.Errorf("target = %q, want B", l.target)
	}
	if l.subpath != "#heading" {
		t.Errorf("subpath = %q, want #heading", l.subpath)
	}
	if l.rawLink != "[[B#heading]]" {
		t.Errorf("rawLink = %q, want [[B#heading]]", l.rawLink)
	}
}

func TestParseWikiLinkSelfHeading(t *testing.T) {
	links := parseLinksSlice("[[#Heading]]\n")
	if len(links) != 1 {
		t.Fatalf("expected 1 link, got %d", len(links))
	}
	l := links[0]
	if l.target != "" {
		t.Errorf("target = %q, want empty", l.target)
	}
	if l.subpath != "#Heading" {
		t.Errorf("subpath = %q, want #Heading", l.subpath)
	}
	if l.linkType != LinkTypeWikilink {
		t.Errorf("linkType = %q, want wikilink", l.linkType)
	}
}

func TestParseWikiLinkLineNumber(t *testing.T) {
	content := "line1\n[[A]]\nline3\n[[B]]\n"
	links := parseLinksSlice(content)
	wikilinks := filterByType(links, "wikilink")
	if len(wikilinks) != 2 {
		t.Fatalf("expected 2 wikilinks, got %d", len(wikilinks))
	}
	if wikilinks[0].lineStart != 2 {
		t.Errorf("first link line = %d, want 2", wikilinks[0].lineStart)
	}
	if wikilinks[1].lineStart != 4 {
		t.Errorf("second link line = %d, want 4", wikilinks[1].lineStart)
	}
}

func TestParseMarkdownLink(t *testing.T) {
	links := parseLinksSlice("[link](sub/C.md)\n")
	if len(links) != 1 {
		t.Fatalf("expected 1 link, got %d", len(links))
	}
	l := links[0]
	if l.linkType != LinkTypeMarkdown {
		t.Errorf("linkType = %q, want markdown", l.linkType)
	}
	if l.target != "sub/C" {
		t.Errorf("target = %q, want sub/C", l.target)
	}
	if l.rawLink != "[link](sub/C.md)" {
		t.Errorf("rawLink = %q, want [link](sub/C.md)", l.rawLink)
	}
}

func TestParseMarkdownLinkRelative(t *testing.T) {
	links := parseLinksSlice("[up](../Root.md)\n")
	if len(links) != 1 {
		t.Fatalf("expected 1 link, got %d", len(links))
	}
	l := links[0]
	if !l.isRelative {
		t.Error("expected isRelative=true")
	}
	if l.target != "../Root" {
		t.Errorf("target = %q, want ../Root", l.target)
	}
}

func TestParseMarkdownLinkSubpath(t *testing.T) {
	links := parseLinksSlice("[link](note.md#section)\n")
	if len(links) != 1 {
		t.Fatalf("expected 1 link, got %d", len(links))
	}
	l := links[0]
	if l.target != "note" {
		t.Errorf("target = %q, want note", l.target)
	}
	if l.subpath != "#section" {
		t.Errorf("subpath = %q, want #section", l.subpath)
	}
}

func TestParseBodyTags(t *testing.T) {
	tests := []struct {
		name, line string
		want       []string
	}{
		{"inline", "Hello #tag world", []string{"#tag"}},
		{"nested expansion", "#a/b/c", []string{"#a", "#a/b", "#a/b/c"}},
		{"unicode", "text #あいうえお end", []string{"#あいうえお"}},
		{"unicode nested", "#日本語/サブタグ", []string{"#日本語", "#日本語/サブタグ"}},
		{"hyphenated", "text #my-tag end", []string{"#my-tag"}},
		{"mixed unicode and ascii", "#project-日本語", []string{"#project-日本語"}},
		{"multiple", "#alpha #ベータ #gamma-delta", []string{"#alpha", "#ベータ", "#gamma-delta"}},
		{"digit after first", "#tag123", []string{"#tag123"}},
		{"hyphen first", "#-tag", []string{"#-tag"}},
		{"unicode punctuation terminates", "#tag\u2014rest", []string{"#tag"}},
		{"trailing slash", "#tag/", []string{"#tag"}},
		{"trailing period", "#tag.", []string{"#tag"}},
		{"NBSP boundary", "text\u00A0#tag end", []string{"#tag"}},
		{"digit first", "#123", nil},
		{"slash first", "#/tag", nil},
		{"URL fragment", "https://example.com/#tag", nil},
		{"heading", "# Heading", nil},
		{"level two heading", "## Heading", nil},
		{"level three heading", "### Heading", nil},
		{"hashes without space", "##heading", nil},
		{"wikilink subpath", "[[#Heading]]", nil},
		{"markdown fragment", "[link](#heading)", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, tag := range filterByType(parseLinksSlice(tt.line+"\n"), LinkTypeTag) {
				got = append(got, tag.target)
				if tag.lineStart != 1 || tag.lineEnd != 1 {
					t.Errorf("%s line = %d-%d, want 1-1", tag.target, tag.lineStart, tag.lineEnd)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("tags = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseTagBetweenWikiAndMarkdownLinks(t *testing.T) {
	links := parseLinksSlice("[[Before]] #before [after](After.md)\n")
	want := []struct {
		target   string
		linkType LinkType
		rawLink  string
	}{
		{target: "Before", linkType: LinkTypeWikilink, rawLink: "[[Before]]"},
		{target: "After", linkType: LinkTypeMarkdown, rawLink: "[after](After.md)"},
		{target: "#before", linkType: LinkTypeTag, rawLink: "#before"},
	}
	if len(links) != len(want) {
		t.Fatalf("expected %d links including the intervening tag, got %d: %+v", len(want), len(links), links)
	}
	for _, expected := range want {
		var matches int
		for _, link := range links {
			if link.target != expected.target || link.linkType != expected.linkType {
				continue
			}
			matches++
			if link.rawLink != expected.rawLink {
				t.Errorf("%s rawLink = %q, want %q", expected.target, link.rawLink, expected.rawLink)
			}
			if link.lineStart != 1 || link.lineEnd != 1 {
				t.Errorf("%s line = %d-%d, want 1-1", expected.target, link.lineStart, link.lineEnd)
			}
		}
		if matches != 1 {
			t.Errorf("expected one %s link to %q, got %d: %+v", expected.linkType, expected.target, matches, links)
		}
	}
}

func TestParseCodeFenceDelimiters(t *testing.T) {
	tests := []struct {
		name         string
		content      string
		wantTargets  []string
		wantLastLine int
	}{
		{
			name:         "tilde fence",
			content:      "[[Before]] #before\n~~~go\n[[Hidden]] [hidden](Hidden.md) #hidden\n# Hidden\n~~~~  \n[[After]] #after\n",
			wantTargets:  []string{"Before", "#before", "After", "#after"},
			wantLastLine: 6,
		},
		{
			name:         "only a matching long enough blank-tailed fence closes",
			content:      "[[Before]]\n````\n[[Hidden]] #hidden\n```\n~~~\n```` trailing\n[[StillHidden]] #still-hidden\n````  \n[[After]] #after\n",
			wantTargets:  []string{"Before", "After", "#after"},
			wantLastLine: 9,
		},
		{
			name:         "short delimiter does not open a fence",
			content:      "``\n[[Visible]] #visible\n",
			wantTargets:  []string{"Visible", "#visible"},
			wantLastLine: 2,
		},
		{
			name:         "unclosed fence reaches eof",
			content:      "[[Before]]\n~~~\n[[Hidden]] #hidden\n",
			wantTargets:  []string{"Before"},
			wantLastLine: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			links := parseLinksSlice(tt.content)
			if len(links) != len(tt.wantTargets) {
				t.Fatalf("parsed %d links, want %d: %+v", len(links), len(tt.wantTargets), links)
			}
			for i, want := range tt.wantTargets {
				if links[i].target != want {
					t.Errorf("link[%d].target = %q, want %q", i, links[i].target, want)
				}
			}
			if got := links[len(links)-1].lineStart; got != tt.wantLastLine {
				t.Errorf("last parsed link line = %d, want %d", got, tt.wantLastLine)
			}
		})
	}
}

func TestParseFrontmatterTags(t *testing.T) {
	content := "---\ntags:\n  - foo\n  - bar\n---\n# Content\n"
	links := parseLinksSlice(content)
	fmTags := filterByType(links, "frontmatter")
	if len(fmTags) != 2 {
		t.Fatalf("expected 2 frontmatter tags, got %d: %+v", len(fmTags), fmTags)
	}
	if fmTags[0].target != "#foo" {
		t.Errorf("tag[0] = %q, want #foo", fmTags[0].target)
	}
	if fmTags[1].target != "#bar" {
		t.Errorf("tag[1] = %q, want #bar", fmTags[1].target)
	}
	// "---" is line 1, "tags:" is line 2, "  - foo" is line 3, "  - bar" is line 4
	if fmTags[0].lineStart != 3 {
		t.Errorf("foo lineStart = %d, want 3", fmTags[0].lineStart)
	}
	if fmTags[1].lineStart != 4 {
		t.Errorf("bar lineStart = %d, want 4", fmTags[1].lineStart)
	}
}

func TestParseFrontmatterNestedTags(t *testing.T) {
	content := "---\ntags:\n  - a/b/c\n---\n"
	links := parseLinksSlice(content)
	fmTags := filterByType(links, "frontmatter")
	if len(fmTags) != 3 {
		t.Fatalf("expected 3 frontmatter tags from nested expansion, got %d: %+v", len(fmTags), fmTags)
	}
	expected := []string{"#a", "#a/b", "#a/b/c"}
	for i, tag := range fmTags {
		if tag.target != expected[i] {
			t.Errorf("tag[%d] = %q, want %q", i, tag.target, expected[i])
		}
	}
}

func TestParseFrontmatterScalarTags(t *testing.T) {
	content := "---\ntags: foo, bar\n---\n"
	links := parseLinksSlice(content)
	fmTags := filterByType(links, "frontmatter")
	if len(fmTags) != 2 {
		t.Fatalf("expected 2 frontmatter tags, got %d: %+v", len(fmTags), fmTags)
	}
	if fmTags[0].target != "#foo" {
		t.Errorf("tag[0] = %q, want #foo", fmTags[0].target)
	}
	if fmTags[1].target != "#bar" {
		t.Errorf("tag[1] = %q, want #bar", fmTags[1].target)
	}
	// "---" is line 1, "tags: foo, bar" is line 2
	if fmTags[0].lineStart != 2 {
		t.Errorf("foo lineStart = %d, want 2", fmTags[0].lineStart)
	}
	if fmTags[1].lineStart != 2 {
		t.Errorf("bar lineStart = %d, want 2", fmTags[1].lineStart)
	}
	meta := parseMeta(content)
	if len(meta) != 2 || meta[0].Value != "foo" || meta[1].Value != "bar" {
		t.Errorf("meta = %+v, want comma-split values foo and bar", meta)
	}
}

func TestParseFrontmatterScalarHashPrefix(t *testing.T) {
	content := "---\ntags: \"#alpha, beta\"\n---\n"
	links := parseLinksSlice(content)
	fmTags := filterByType(links, "frontmatter")
	if len(fmTags) != 2 {
		t.Fatalf("expected 2 frontmatter tags, got %d: %+v", len(fmTags), fmTags)
	}
	if fmTags[0].target != "#alpha" {
		t.Errorf("tag[0] = %q, want #alpha", fmTags[0].target)
	}
	if fmTags[1].target != "#beta" {
		t.Errorf("tag[1] = %q, want #beta", fmTags[1].target)
	}
}

func TestParseFrontmatterScalarEmptySegment(t *testing.T) {
	content := "---\ntags: \"foo,, bar\"\n---\n"
	links := parseLinksSlice(content)
	fmTags := filterByType(links, "frontmatter")
	if len(fmTags) != 2 {
		t.Fatalf("expected 2 frontmatter tags (empty segment skipped), got %d: %+v", len(fmTags), fmTags)
	}
	if fmTags[0].target != "#foo" {
		t.Errorf("tag[0] = %q, want #foo", fmTags[0].target)
	}
	if fmTags[1].target != "#bar" {
		t.Errorf("tag[1] = %q, want #bar", fmTags[1].target)
	}
}

func TestParseFrontmatterWikilinkQuoted(t *testing.T) {
	content := "---\ntags:\n  - \"foo\"\nrelated: \"[[B]]\"\n---\n# A\n"
	links := parseLinksSlice(content)
	fmw := filterByType(links, "frontmatter_wikilink")
	if len(fmw) != 1 {
		t.Fatalf("expected 1 frontmatter wikilink, got %d: %+v", len(fmw), fmw)
	}
	if fmw[0].target != "B" {
		t.Errorf("target = %q, want B", fmw[0].target)
	}
	if fmw[0].rawLink != "[[B]]" {
		t.Errorf("rawLink = %q, want [[B]]", fmw[0].rawLink)
	}
	if !fmw[0].isBasename {
		t.Error("expected isBasename=true")
	}
	// The plain tag precedes the quoted wikilink on line 4.
	if fmw[0].lineStart != 4 {
		t.Errorf("lineStart = %d, want 4", fmw[0].lineStart)
	}
}

func TestParseFrontmatterWikilinkTaggedQuoted(t *testing.T) {
	for _, quote := range []string{`"`, `'`} {
		for _, prefix := range []string{"related: ", "related:\n  - "} {
			t.Run(prefix+quote, func(t *testing.T) {
				plain := "---\n" + prefix + quote + "[[B]]" + quote + "\n---\n"
				tagged := "---\n" + prefix + "!!str " + quote + "[[B]]" + quote + "\n---\n"
				want := filterByType(parseLinksSlice(plain), LinkTypeFrontmatterWikilink)
				got := filterByType(parseLinksSlice(tagged), LinkTypeFrontmatterWikilink)
				if len(want) != 1 || len(got) != 1 || got[0] != want[0] {
					t.Fatalf("tagged links = %+v, want untagged links %+v", got, want)
				}
			})
		}
	}
}

func TestParseFrontmatterWikilinkTaggedExcludedStyles(t *testing.T) {
	content := "---\nbare: !!str text [[B]]\nliteral: !!str |\n  [[B]]\nfolded: !!str >\n  [[B]]\ntags: [!!str \"[[B]]\", !!str '[[B]]']\nsafe: \"[[C]]\"\n---\n"
	if got := filterByType(parseLinksSlice(content), LinkTypeFrontmatterWikilink); len(got) != 1 || got[0].target != "C" {
		t.Fatalf("want only the quoted control wikilink, got %+v", got)
	}
}

func TestParseFrontmatterWikilinkBare(t *testing.T) {
	content := "---\nparent: [[B]]\n---\n"
	links := parseLinksSlice(content)
	fmw := filterByType(links, "frontmatter_wikilink")
	if len(fmw) != 0 {
		t.Fatalf("bare scalar [[B]] must not produce frontmatter wikilink, got %d: %+v", len(fmw), fmw)
	}
}

func TestParseFrontmatterWikilinkBareListItem(t *testing.T) {
	content := "---\nseealso:\n  - [[B]]\n  - \"[[C]]\"\n---\n"
	links := parseLinksSlice(content)
	fmw := filterByType(links, "frontmatter_wikilink")
	if len(fmw) != 1 {
		t.Fatalf("expected 1 quoted list-item wikilink, got %d: %+v", len(fmw), fmw)
	}
	if fmw[0].target != "C" {
		t.Errorf("target = %q, want C", fmw[0].target)
	}
	if fmw[0].lineStart != 4 {
		t.Errorf("lineStart = %d, want 4", fmw[0].lineStart)
	}
}

func TestParseFrontmatterWikilinkArray(t *testing.T) {
	content := "---\nseealso:\n  - \"[[B]]\"\n  - \"[[Sub/C]]\"\n---\n"
	links := parseLinksSlice(content)
	fmw := filterByType(links, "frontmatter_wikilink")
	if len(fmw) != 2 {
		t.Fatalf("expected 2 frontmatter wikilinks, got %d: %+v", len(fmw), fmw)
	}
	if fmw[0].target != "B" {
		t.Errorf("first target = %q, want B", fmw[0].target)
	}
	if fmw[1].target != "Sub/C" {
		t.Errorf("second target = %q, want Sub/C", fmw[1].target)
	}
	// "---" 1, "seealso:" 2, "  - [[B]]" 3, "  - [[Sub/C]]" 4
	if fmw[0].lineStart != 3 {
		t.Errorf("first lineStart = %d, want 3", fmw[0].lineStart)
	}
	if fmw[1].lineStart != 4 {
		t.Errorf("second lineStart = %d, want 4", fmw[1].lineStart)
	}
}

func TestParseFrontmatterWikilinkAliasAndSubpath(t *testing.T) {
	content := "---\nrelated: \"[[B#Heading|Display]]\"\n---\n"
	fmw := filterByType(parseLinksSlice(content), LinkTypeFrontmatterWikilink)
	if len(fmw) != 1 {
		t.Fatalf("expected 1 frontmatter wikilink, got %d: %+v", len(fmw), fmw)
	}
	if fmw[0].target != "B" || fmw[0].subpath != "#Heading" || fmw[0].rawLink != "[[B#Heading|Display]]" {
		t.Errorf("link = %+v, want target B, subpath #Heading, rawLink [[B#Heading|Display]]", fmw[0])
	}
}

func TestParseFrontmatterWikilinkNoneWhenAbsent(t *testing.T) {
	content := "---\nstatus: active\ntags:\n  - foo\n---\n# A\n[[BodyLink]]\n"
	links := parseLinksSlice(content)
	fmw := filterByType(links, "frontmatter_wikilink")
	if len(fmw) != 0 {
		t.Errorf("expected no frontmatter wikilinks, got %d: %+v", len(fmw), fmw)
	}
	// Body wikilink should still be detected as "wikilink".
	body := filterByType(links, "wikilink")
	if len(body) != 1 || body[0].target != "BodyLink" {
		t.Errorf("body wikilink missing or wrong: %+v", body)
	}
}

func TestParseFrontmatterWikilinkIgnoresBareComment(t *testing.T) {
	// "# [[B]]" appears inside a YAML comment on a bare-scalar line and must
	// not be turned into an edge.
	content := "---\nrelated: ok # [[B]] comment\nactual: \"[[C]]\"\n---\n"
	links := parseLinksSlice(content)
	fmw := filterByType(links, "frontmatter_wikilink")
	if len(fmw) != 1 {
		t.Fatalf("expected 1 frontmatter wikilink (C only), got %d: %+v", len(fmw), fmw)
	}
	if fmw[0].target != "C" {
		t.Errorf("target = %q, want C", fmw[0].target)
	}
}

func TestParseFrontmatterWikilinkTopLevelCommentAfterBlockScalar(t *testing.T) {
	// A top-level YAML comment that appears between a block scalar entry and
	// the next mapping key is NOT part of the block scalar body — its indent
	// is at or below the key indent. "# [[B]]" must be stripped as a comment
	// so it does not become an edge.
	content := "---\nnote: |\n  real text\n# [[B]] is a top-level YAML comment after the block scalar\nnext: \"[[C]]\"\n---\n"
	links := parseLinksSlice(content)
	fmw := filterByType(links, "frontmatter_wikilink")
	if len(fmw) != 1 {
		t.Fatalf("expected only [[C]] (B is in a top-level comment), got %d: %+v", len(fmw), fmw)
	}
	if fmw[0].target != "C" {
		t.Errorf("target = %q, want C", fmw[0].target)
	}
}

func TestParseFrontmatterWikilinkBlockScalarIgnored(t *testing.T) {
	// Block scalars are not Obsidian property links; wikilike text inside
	// `key: |` / `key: >` must not become frontmatter_wikilink edges.
	content := "---\nnote: |\n  # [[B]] is content in a block scalar\n  trailing\nfolded: >\n  # [[C]] folded scalar\n---\n"
	links := parseLinksSlice(content)
	fmw := filterByType(links, "frontmatter_wikilink")
	if len(fmw) != 0 {
		t.Fatalf("block scalar content must not produce frontmatter wikilinks, got %d: %+v", len(fmw), fmw)
	}
}

func TestParseFrontmatterWikilinkCommentAfterQuoted(t *testing.T) {
	// A YAML comment after a closed quoted scalar must strip "[[X]]" inside
	// the comment, while preserving the quoted "[[B]]" before it.
	content := "---\nref: \"[[B]]\" # see also [[X]]\n---\n"
	links := parseLinksSlice(content)
	fmw := filterByType(links, "frontmatter_wikilink")
	if len(fmw) != 1 {
		t.Fatalf("expected 1 frontmatter wikilink (B only), got %d: %+v", len(fmw), fmw)
	}
	if fmw[0].target != "B" {
		t.Errorf("target = %q, want B", fmw[0].target)
	}
}

func TestParseExternalURIsAndColonPaths(t *testing.T) {
	tests := []struct {
		name     string
		target   string
		wantLink bool
	}{
		{name: "mailto", target: "mailto:user@example.com"},
		{name: "uppercase FTP", target: "FTP://example.com/file"},
		{name: "ftp opaque form", target: "ftp:resource"},
		{name: "hierarchical URI", target: "git+ssh://example.com/repo"},
		{name: "opaque colon note", target: "foo:bar", wantLink: true},
		{name: "opaque colon filename", target: "foo:bar.md", wantLink: true},
		{name: "windows slash path", target: "C:/notes/a.md", wantLink: true},
		{name: "windows backslash path", target: `C:\notes\a.md`, wantLink: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			links := parseLinksSlice("[link](" + tt.target + ")\n")
			if tt.wantLink && len(links) != 1 {
				t.Fatalf("parseLinks(%q) returned %d links, want 1: %+v", tt.target, len(links), links)
			}
			if !tt.wantLink && len(links) != 0 {
				t.Fatalf("parseLinks(%q) returned external URI as link: %+v", tt.target, links)
			}
		})
	}

	links := parseLinksSlice("[[foo:bar]]\n")
	if len(links) != 1 || links[0].linkType != LinkTypeWikilink || links[0].target != "foo:bar" {
		t.Errorf("wikilink with colon = %+v, want wikilink to foo:bar", links)
	}
}

func TestParseWikiLinkWithMdExtension(t *testing.T) {
	links := parseLinksSlice("[[Note.md]]\n")
	if len(links) != 1 {
		t.Fatalf("expected 1 link, got %d", len(links))
	}
	if links[0].target != "Note" {
		t.Errorf("target = %q, want Note", links[0].target)
	}
}

func TestParseWikiLinkVaultRelative(t *testing.T) {
	links := parseLinksSlice("[[path/to/Note]]\n")
	if len(links) != 1 {
		t.Fatalf("expected 1 link, got %d", len(links))
	}
	l := links[0]
	if l.isBasename {
		t.Error("path/to/Note should not be basename")
	}
	if l.isRelative {
		t.Error("path/to/Note should not be relative")
	}
	if l.target != "path/to/Note" {
		t.Errorf("target = %q, want path/to/Note", l.target)
	}
}

func TestParseMarkdownLinkSlashPrefix(t *testing.T) {
	links := parseLinksSlice("[link](/sub/B.md)\n")
	if len(links) != 1 {
		t.Fatalf("expected 1 link, got %d", len(links))
	}
	l := links[0]
	if l.target != "/sub/B" {
		t.Errorf("target = %q, want /sub/B", l.target)
	}
	if l.isBasename {
		t.Error("/ prefix should not be basename")
	}
	if l.isRelative {
		t.Error("/ prefix should not be relative")
	}
}

func parseMeta(content string) []FrontmatterEntry {
	return parseLinks(content).Meta
}

func TestParseFrontmatterMetaScalar(t *testing.T) {
	content := "---\ntitle: Hello\ndate: 2024-01-15\n---\n"
	meta := parseMeta(content)
	if len(meta) != 2 {
		t.Fatalf("expected 2 meta entries, got %d: %+v", len(meta), meta)
	}
	if meta[0].Key != "title" || meta[0].Value != "Hello" {
		t.Errorf("meta[0] = %+v, want {Key:title, Value:Hello}", meta[0])
	}
	if meta[0].Line != 2 {
		t.Errorf("meta[0].Line = %d, want 2", meta[0].Line)
	}
	if meta[1].Key != "date" || meta[1].Value != "2024-01-15" {
		t.Errorf("meta[1] = %+v, want {Key:date, Value:2024-01-15}", meta[1])
	}
	if meta[1].Line != 3 {
		t.Errorf("meta[1].Line = %d, want 3", meta[1].Line)
	}
}

func TestParseFrontmatterMetaNoFrontmatter(t *testing.T) {
	content := "# No frontmatter\nsome content\n"
	meta := parseMeta(content)
	if meta != nil {
		t.Errorf("expected nil meta, got %+v", meta)
	}
}

func TestParseFrontmatterMetaSequenceMixed(t *testing.T) {
	content := "---\nmixed:\n  - simple\n  - {k: v}\n  - another\n---\n"
	meta := parseMeta(content)
	if len(meta) != 2 {
		t.Fatalf("expected 2 meta entries (mapping in sequence skipped), got %d: %+v", len(meta), meta)
	}
	if meta[0].Value != "simple" {
		t.Errorf("meta[0].Value = %q, want simple", meta[0].Value)
	}
	if meta[1].Value != "another" {
		t.Errorf("meta[1].Value = %q, want another", meta[1].Value)
	}
}

func TestParseFrontmatterMetaSkipEmpty(t *testing.T) {
	content := "---\nempty:\ntitle: Test\n---\n"
	meta := parseMeta(content)
	if len(meta) != 1 {
		t.Fatalf("expected 1 meta entry (empty skipped), got %d: %+v", len(meta), meta)
	}
	if meta[0].Key != "title" || meta[0].Value != "Test" {
		t.Errorf("meta[0] = %+v, want {Key:title, Value:Test}", meta[0])
	}
}

func TestParseFrontmatterMetaSkipMapping(t *testing.T) {
	content := "---\ntitle: Test\nnested:\n  k: v\nstatus: draft\n---\n"
	meta := parseMeta(content)
	if len(meta) != 2 {
		t.Fatalf("expected 2 meta entries (mapping skipped), got %d: %+v", len(meta), meta)
	}
	if meta[0].Key != "title" || meta[0].Value != "Test" {
		t.Errorf("meta[0] = %+v, want {Key:title, Value:Test}", meta[0])
	}
	if meta[1].Key != "status" || meta[1].Value != "draft" {
		t.Errorf("meta[1] = %+v, want {Key:status, Value:draft}", meta[1])
	}
}

func TestParseFrontmatterMetaTagsCoexist(t *testing.T) {
	content := "---\ntags:\n  - project\n  - status/active\n---\n"
	// Links: nested expansion → #project, #status, #status/active = 3 linkOccur
	links := parseLinksSlice(content)
	fmTags := filterByType(links, "frontmatter")
	if len(fmTags) != 3 {
		t.Fatalf("expected 3 frontmatter linkOccur (with expansion), got %d: %+v", len(fmTags), fmTags)
	}
	// Meta: no expansion → 2 entries
	meta := parseMeta(content)
	if len(meta) != 2 {
		t.Fatalf("expected 2 meta entries, got %d: %+v", len(meta), meta)
	}
	if meta[0].Key != "tags" || meta[0].Value != "project" {
		t.Errorf("meta[0] = %+v, want {Key:tags, Value:project}", meta[0])
	}
	if meta[1].Key != "tags" || meta[1].Value != "status/active" {
		t.Errorf("meta[1] = %+v, want {Key:tags, Value:status/active}", meta[1])
	}
}

func TestParseFrontmatterMetaSequence(t *testing.T) {
	content := "---\naliases:\n  - foo\n  - bar\n---\n"
	meta := parseMeta(content)
	if len(meta) != 2 {
		t.Fatalf("expected 2 meta entries, got %d: %+v", len(meta), meta)
	}
	if meta[0].Key != "aliases" || meta[0].Value != "foo" {
		t.Errorf("meta[0] = %+v, want {Key:aliases, Value:foo}", meta[0])
	}
	if meta[0].Line != 3 {
		t.Errorf("meta[0].Line = %d, want 3", meta[0].Line)
	}
	if meta[1].Key != "aliases" || meta[1].Value != "bar" {
		t.Errorf("meta[1] = %+v, want {Key:aliases, Value:bar}", meta[1])
	}
	if meta[1].Line != 4 {
		t.Errorf("meta[1].Line = %d, want 4", meta[1].Line)
	}
}

func TestParseFrontmatterMetaNullValues(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    int
	}{
		{"null keyword", "---\ntitle: null\nstatus: draft\n---\n", 1},
		{"tilde null", "---\ntitle: ~\nstatus: draft\n---\n", 1},
		{"tags null", "---\ntags: null\nstatus: draft\n---\n", 1},
		{"tags tilde", "---\ntags: ~\nstatus: draft\n---\n", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			meta := parseMeta(tt.content)
			if len(meta) != tt.want {
				t.Errorf("expected %d meta entries, got %d: %+v", tt.want, len(meta), meta)
			}
			if len(meta) > 0 && meta[0].Key != "status" {
				t.Errorf("meta[0].Key = %q, want status", meta[0].Key)
			}
			// Ensure no #null tag is generated
			links := parseLinksSlice(tt.content)
			for _, l := range links {
				if l.target == "#null" || l.target == "#~" {
					t.Errorf("unexpected tag link: %+v", l)
				}
			}
		})
	}
}

func filterByType(links []linkOccur, linkType LinkType) []linkOccur {
	var out []linkOccur
	for _, l := range links {
		if l.linkType == linkType {
			out = append(out, l)
		}
	}
	return out
}

func TestParseInlineCodeDelimiterRuns(t *testing.T) {
	for _, code := range []string{
		"`[[Hidden]] [hidden](Hidden.md) #hidden`",
		"``[[Hidden]] [hidden](Hidden.md) #hidden``",
		"```[[Hidden]] ` #hidden `` [hidden](Hidden.md)```",
		"``[[Hidden]] ` #hidden ``` [hidden](Hidden.md)``",
		"`[[Hidden]] [hidden](Hidden.md) #hidden\\`",
	} {
		t.Run(code, func(t *testing.T) {
			content := "text #before [[Before]] " + code + " [after](After.md) #after"
			want := []string{"[[Before]]", "[after](After.md)", "#before", "#after"}
			links := parseLinks(content).Links
			if len(links) != len(want) {
				t.Fatalf("links = %+v, want raw links %v", links, want)
			}
			for i, link := range links {
				if link.rawLink != want[i] {
					t.Errorf("link[%d] = %q, want %q", i, link.rawLink, want[i])
				}
			}
		})
	}
}

func TestStripInlineCodeEscapedDelimiters(t *testing.T) {
	tests := []struct {
		name, line, want string
	}{
		{"unclosed", "前 `hidden [hidden](Hidden.md) 后", "前 `hidden [hidden](Hidden.md) 后"},
		{"one backslash", "前 \\`[shown](Shown.md) 后 `", "前 \\`[shown](Shown.md) 后 `"},
		{"two backslashes", "前 \\\\`[hidden](Hidden.md) 后`", "前 \\\\" + strings.Repeat(" ", len("`[hidden](Hidden.md) 后`"))},
		{"three backslashes", "前 \\\\\\`[shown](Shown.md) 后 `", "前 \\\\\\`[shown](Shown.md) 后 `"},
		{"closed span", "前 `hidden` [shown](Shown.md) 后", "前          [shown](Shown.md) 后"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stripInlineCode(tt.line); got != tt.want {
				t.Errorf("stripInlineCode(%q) = %q, want %q", tt.line, got, tt.want)
			}
		})
	}
}

func TestParseMarkdownEscapedBacktickDestination(t *testing.T) {
	links := parseLinks("heading\n[shown](A\\`B.md) [later](C.md)\n").Links
	wantTargets := []string{"A`B", "C"}
	wantRaw := []string{"[shown](A\\`B.md)", "[later](C.md)"}
	if len(links) != len(wantTargets) {
		t.Fatalf("links = %+v, want targets %v", links, wantTargets)
	}
	for i, link := range links {
		if link.target != wantTargets[i] || link.rawLink != wantRaw[i] || link.lineStart != 2 || link.lineEnd != 2 {
			t.Errorf("link[%d] = %+v, want target=%q rawLink=%q at line 2", i, link, wantTargets[i], wantRaw[i])
		}
	}
}

func TestParseMarkdownBalancedParentheses(t *testing.T) {
	tests := []struct {
		name, content               string
		targets, rawLinks, subpaths []string
	}{
		{"balanced and following link", "[meeting](Meeting (weekly).md) [next](Next.md)", []string{"Meeting (weekly)", "Next"}, []string{"[meeting](Meeting (weekly).md)", "[next](Next.md)"}, []string{"", ""}},
		{"nested and subpath", "[meeting](Meeting (weekly (team)).md#Heading (detail))", []string{"Meeting (weekly (team))"}, []string{"[meeting](Meeting (weekly (team)).md#Heading (detail))"}, []string{"#Heading"}},
		{"missing outer close", "[meeting](Meeting (weekly).md", nil, nil, nil},
		{"link tags excluded", "[meeting](Meeting (weekly).md#Heading #part) #outside [next](Next.md)", []string{"Meeting (weekly)", "Next", "#outside"}, []string{"[meeting](Meeting (weekly).md#Heading #part)", "[next](Next.md)", "#outside"}, []string{"#Heading #part", "", ""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			links := parseLinksSlice(tt.content)
			if len(links) != len(tt.targets) {
				t.Fatalf("links = %+v, want targets %v", links, tt.targets)
			}
			for i, link := range links {
				if link.target != tt.targets[i] || link.rawLink != tt.rawLinks[i] || link.subpath != tt.subpaths[i] {
					t.Errorf("link[%d] = %+v, want target=%q rawLink=%q subpath=%q", i, link, tt.targets[i], tt.rawLinks[i], tt.subpaths[i])
				}
			}
		})
	}
}

func TestParseMarkdownSelfLinkExcluded(t *testing.T) {
	for _, content := range []string{"[section](#Section)", "[section](#Heading (detail))", "[section](#Heading (detail (nested)))"} {
		if links := parseLinksSlice(content); len(links) != 0 {
			t.Fatalf("normal parse must exclude Markdown self-links in %q, got %+v", content, links)
		}
	}
}
