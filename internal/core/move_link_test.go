package core

import (
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func TestRewriteMovedOutgoingLink(t *testing.T) {
	tests := []struct {
		name      string
		link      linkOccur
		from      string
		to        string
		preTarget string
		maps      dirMoveMaps
		want      string
		wantOK    bool
		wantErr   string
	}{
		{
			name: "relative wikilink preserves alias and subpath",
			link: linkparse.ParseWikiLinks("[[./B#Heading|label]]", 1)[0],
			from: "A.md", to: "sub/A.md", want: "[[../B#Heading|label]]", wantOK: true,
		},
		{
			name: "relative frontmatter wikilink preserves syntax",
			link: testFrontmatterWiki("[[./B#Heading|label]]"),
			from: "A.md", to: "sub/A.md", want: "[[../B#Heading|label]]", wantOK: true,
		},
		{
			name: "relative frontmatter allows backtick target and subpath",
			link: testFrontmatterWiki("[[./X`Y#H`I|shown]]"),
			from: "A.md", to: "sub/A.md", want: "[[../X`Y#H`I|shown]]", wantOK: true,
		},
		{
			name: "relative body rejects backtick target",
			link: linkparse.ParseWikiLinks("[[./X`Y]]", 1)[0],
			from: "A.md", to: "sub/A.md", wantErr: "cannot preserve wikilink destination",
		},
		{
			name: "relative markdown preserves extension and fragment",
			link: parseMarkdownLinks("[label](./B.md#heading)", 1, linkmodel.WikilinkStrict)[0],
			from: "A.md", to: "sub/A.md", want: "[label](../B.md#heading)", wantOK: true,
		},
		{
			name: "relative markdown preserves image display",
			link: parseMarkdownLinks("[![logo](logo.png)](./B.md)", 1, linkmodel.WikilinkStrict)[0],
			from: "A.md", to: "sub/A.md", want: "[![logo](logo.png)](../B.md)", wantOK: true,
		},
		{
			name: "relative markdown allows dot dot filename",
			link: parseMarkdownLinks("[draft](..draft.md)", 1, linkmodel.WikilinkStrict)[0],
			from: "A.md", to: "sub/A.md", want: "[draft](../..draft.md)", wantOK: true,
		},
		{
			name: "relative wikilink dot dot filename keeps explicit relative path",
			link: linkparse.ParseWikiLinks("[[../..draft]]", 1)[0],
			from: "sub/deep/A.md", to: "sub/A.md", want: "[[./..draft]]", wantOK: true,
		},
		{
			name: "relative markdown preserves destination whitespace",
			link: parseMarkdownLinks("[link]( ./B.md )", 1, linkmodel.WikilinkStrict)[0],
			from: "A.md", to: "sub/A.md", want: "[link]( ../B.md )", wantOK: true,
		},
		{
			name: "relative markdown preserves whitespace and fragment for moved target",
			link: parseMarkdownLinks("[label](\t./B.md#heading \t)", 1, linkmodel.WikilinkStrict)[0],
			from: "old/A.md", to: "new/A.md",
			maps: dirMoveMaps{movedFromTo: map[string]string{"old/B.md": "else/B.md"}},
			want: "[label](\t../else/B.md#heading \t)", wantOK: true,
		},
		{
			name: "relative markdown unchanged destination preserves whitespace",
			link: parseMarkdownLinks("[link]( ./B.md )", 1, linkmodel.WikilinkStrict)[0],
			from: "old/A.md", to: "new/A.md",
			maps: dirMoveMaps{movedFromTo: map[string]string{"old/B.md": "new/B.md"}},
		},
		{
			name: "relative target moved with source",
			link: linkparse.ParseWikiLinks("[[./B]]", 1)[0],
			from: "old/A.md", to: "new/A.md",
			maps: dirMoveMaps{movedFromTo: map[string]string{"old/B.md": "else/B.md"}},
			want: "[[../else/B]]", wantOK: true,
		},
		{
			name:      "relative case mismatch uses resolved moved target",
			link:      linkparse.ParseWikiLinks("[[./b]]", 1)[0],
			from:      "old/A.md",
			to:        "new/A.md",
			preTarget: "old/B.md",
			maps:      dirMoveMaps{movedFromTo: map[string]string{"old/B.md": "new/B.md"}},
			want:      "[[./B]]",
			wantOK:    true,
		},
		{
			name:      "basename root priority changes target",
			link:      linkparse.ParseWikiLinks("[[A]]", 1)[0],
			preTarget: "sub/A.md",
			maps:      dirMoveMaps{rm: newResolveMaps(testLogicalPaths("A.md", "sub/A.md"), nil)},
			want:      "[[sub/A]]", wantOK: true,
		},
		{
			name:      "basename still resolves to same root target",
			link:      linkparse.ParseWikiLinks("[[A]]", 1)[0],
			preTarget: "A.md",
			maps:      dirMoveMaps{rm: newResolveMaps(testLogicalPaths("A.md", "sub/A.md"), nil)},
		},
		{
			name:      "ambiguous basename rewrites to the original target",
			link:      linkparse.ParseWikiLinks("[[A]]", 1)[0],
			preTarget: "sub/A.md",
			maps:      dirMoveMaps{rm: newResolveMaps(testLogicalPaths("sub/A.md", "other/A.md"), nil)},
			want:      "[[sub/A]]", wantOK: true,
		},
		{
			name: "basename missing target skips",
			link: linkparse.ParseWikiLinks("[[A]]", 1)[0],
		},
		{
			name:      "path target moved preserves markdown extension and fragment",
			link:      parseMarkdownLinks("[label](/old/B.md#heading)", 1, linkmodel.WikilinkStrict)[0],
			preTarget: "old/B.md",
			maps:      dirMoveMaps{movedFromTo: map[string]string{"old/B.md": "new/B.md"}},
			want:      "[label](/new/B.md#heading)", wantOK: true,
		},
		{
			name:      "root relative target not moved skips",
			link:      linkparse.ParseWikiLinks("[[root/B]]", 1)[0],
			preTarget: "root/B.md",
			maps:      dirMoveMaps{movedFromTo: map[string]string{"A.md": "sub/A.md"}},
		},
		{
			name:      "unsupported link type passes through",
			link:      linkparse.ParseStrict("#A").Links[0],
			preTarget: "A.md",
			maps:      dirMoveMaps{movedFromTo: map[string]string{"A.md": "B.md"}},
		},
		{
			name: "relative outside path with the same destination stays unchanged",
			link: linkparse.ParseWikiLinks("[[../../outside]]", 1)[0],
			from: "sub/A.md", to: "other/A.md",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.maps.rm == nil {
				paths := []string{"root/B.md"}
				for _, to := range tt.maps.movedFromTo {
					paths = append(paths, to)
				}
				tt.maps.rm = newResolveMaps(testLogicalPaths(paths...), nil)
			}
			tt.maps.rm.paths()
			mapsBefore := cloneMovedLinkMaps(tt.maps)
			got, ok, err := rewriteMovedOutgoingLink(tt.link, tt.from, tt.to, tt.preTarget, &tt.maps)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if ok != tt.wantOK {
				t.Fatalf("candidate = %v, want %v", ok, tt.wantOK)
			}
			if ok && got.newRawLink != tt.want {
				t.Errorf("new raw link = %q, want %q", got.newRawLink, tt.want)
			}
			if !reflect.DeepEqual(tt.maps, mapsBefore) {
				t.Errorf("rewrite mutated input maps: got %#v, want %#v", tt.maps, mapsBefore)
			}
		})
	}
}

func cloneMovedLinkMaps(linkMaps dirMoveMaps) dirMoveMaps {
	linkMaps.movedFromTo = maps.Clone(linkMaps.movedFromTo)
	return linkMaps
}

func TestRelativeOutgoingClosingBracketBoundary(t *testing.T) {
	for _, tt := range []struct{ raw, want, target, subpath string }{
		{"[[./A]]", "", "", ""},
		{"[[./A#H]]", "[[../B]#H]]", "../B]", "#H"},
		{"[[./A|shown]]", "[[../B]|shown]]", "../B]", ""},
		{"[[./A#H]|shown]]", "[[../B]#H]|shown]]", "../B]", "#H]"},
		{"[[./A#H]]]", "", "", ""},
	} {
		for _, kind := range []linkmodel.LinkType{linkmodel.Wikilink, linkmodel.FrontmatterWikilink} {
			maps := dirMoveMaps{rm: newResolveMaps(testLogicalPaths("B].md"), nil), movedFromTo: map[string]string{"A.md": "B].md"}}
			got, err := rewriteOutgoingRelativeLink(tt.raw, "", kind, "Source.md", "sub/Source.md", &maps, "A.md", false)
			if tt.want == "" {
				if err == nil {
					t.Fatalf("%s: expected rejection, got %q", tt.raw, got)
				}
				continue
			}
			if err != nil || got != tt.want {
				t.Fatalf("%s: got %q, %v", tt.raw, got, err)
			}
			links := linkparse.ParseWikiLinks(got, 1)
			if len(links) != 1 || links[0].RawLink() != got || links[0].Target() != tt.target || links[0].Subpath() != tt.subpath {
				t.Fatalf("reparse = %+v", links)
			}
		}
	}
}

func testFrontmatterWiki(raw string) linkOccur {
	link, _ := linkparse.SingleFrontmatterWikilink(raw, 1, "")
	return link
}

func parseMarkdownLinks(raw string, lineNum int, mode linkmodel.WikilinkMode) []linkOccur {
	paragraph := linkparse.ParseBodyParagraph(linkparse.BodyParagraphSource{Raw: raw, Line: lineNum}, nil, mode)
	var links []linkOccur
	for _, occ := range paragraph.Occurrences {
		if occ.LinkType().UsesMarkdownDestination() && !occ.IsMarkdownSelfLink() {
			links = append(links, occ.Link)
		}
	}
	return links
}
