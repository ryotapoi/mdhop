package core

import (
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestRewriteMovedOutgoingLink(t *testing.T) {
	tests := []struct {
		name      string
		link      linkOccur
		from      string
		to        string
		preTarget string
		maps      movedLinkMaps
		want      string
		wantOK    bool
		wantErr   string
	}{
		{
			name: "relative wikilink preserves alias and subpath",
			link: linkOccur{rawLink: "[[./B#Heading|label]]", isRelative: true, linkType: linkmodel.Wikilink},
			from: "A.md", to: "sub/A.md", want: "[[../B#Heading|label]]", wantOK: true,
		},
		{
			name: "relative frontmatter wikilink preserves syntax",
			link: linkOccur{rawLink: "[[./B#Heading|label]]", isRelative: true, linkType: linkmodel.FrontmatterWikilink},
			from: "A.md", to: "sub/A.md", want: "[[../B#Heading|label]]", wantOK: true,
		},
		{
			name: "relative frontmatter allows backtick target and subpath",
			link: linkOccur{rawLink: "[[./X`Y#H`I|shown]]", isRelative: true, linkType: linkmodel.FrontmatterWikilink},
			from: "A.md", to: "sub/A.md", want: "[[../X`Y#H`I|shown]]", wantOK: true,
		},
		{
			name: "relative body rejects backtick target",
			link: linkOccur{rawLink: "[[./X`Y]]", isRelative: true, linkType: linkmodel.Wikilink},
			from: "A.md", to: "sub/A.md", wantErr: "cannot preserve wikilink destination",
		},
		{
			name: "relative markdown preserves extension and fragment",
			link: linkOccur{rawLink: "[label](./B.md#heading)", isRelative: true, linkType: linkmodel.Markdown},
			from: "A.md", to: "sub/A.md", want: "[label](../B.md#heading)", wantOK: true,
		},
		{
			name: "relative markdown preserves image display",
			link: linkOccur{rawLink: "[![logo](logo.png)](./B.md)", isRelative: true, linkType: linkmodel.Markdown},
			from: "A.md", to: "sub/A.md", want: "[![logo](logo.png)](../B.md)", wantOK: true,
		},
		{
			name: "relative markdown allows dot dot filename",
			link: parseMarkdownLinks("[draft](..draft.md)", 1, linkmodel.WikilinkStrict)[0],
			from: "A.md", to: "sub/A.md", want: "[draft](../..draft.md)", wantOK: true,
		},
		{
			name: "relative wikilink dot dot filename keeps explicit relative path",
			link: linkOccur{rawLink: "[[../..draft]]", isRelative: true, linkType: linkmodel.Wikilink},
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
			maps: movedLinkMaps{movedFromTo: map[string]string{"old/B.md": "else/B.md"}},
			want: "[label](\t../else/B.md#heading \t)", wantOK: true,
		},
		{
			name: "relative markdown unchanged destination preserves whitespace",
			link: parseMarkdownLinks("[link]( ./B.md )", 1, linkmodel.WikilinkStrict)[0],
			from: "old/A.md", to: "new/A.md",
			maps: movedLinkMaps{movedFromTo: map[string]string{"old/B.md": "new/B.md"}},
		},
		{
			name: "relative target moved with source",
			link: linkOccur{rawLink: "[[./B]]", isRelative: true, linkType: linkmodel.Wikilink},
			from: "old/A.md", to: "new/A.md",
			maps: movedLinkMaps{movedFromTo: map[string]string{"old/B.md": "else/B.md"}},
			want: "[[../else/B]]", wantOK: true,
		},
		{
			name:      "relative case mismatch uses resolved moved target",
			link:      linkOccur{rawLink: "[[./b]]", isRelative: true, linkType: linkmodel.Wikilink},
			from:      "old/A.md",
			to:        "new/A.md",
			preTarget: "old/B.md",
			maps:      movedLinkMaps{movedFromTo: map[string]string{"old/B.md": "new/B.md"}},
			want:      "[[./B]]",
			wantOK:    true,
		},
		{
			name:      "basename root priority changes target",
			link:      linkOccur{rawLink: "[[A]]", target: "A", isBasename: true, linkType: linkmodel.Wikilink},
			preTarget: "sub/A.md",
			maps:      movedLinkMaps{notes: moveBasenameSpace[vaultpath.NoteKey]{rootPaths: map[vaultpath.NoteKey]vaultpath.Path{vaultpath.MatchNoteBasename("a"): vaultpath.Normalize("A.md")}}},
			want:      "[[sub/A]]", wantOK: true,
		},
		{
			name:      "basename still resolves to same root target",
			link:      linkOccur{rawLink: "[[A]]", target: "A", isBasename: true, linkType: linkmodel.Wikilink},
			preTarget: "A.md",
			maps:      movedLinkMaps{notes: moveBasenameSpace[vaultpath.NoteKey]{rootPaths: map[vaultpath.NoteKey]vaultpath.Path{vaultpath.MatchNoteBasename("a"): vaultpath.Normalize("A.md")}}},
		},
		{
			name:      "ambiguous basename rewrites to the original target",
			link:      linkOccur{rawLink: "[[A]]", target: "A", isBasename: true, linkType: linkmodel.Wikilink},
			preTarget: "sub/A.md",
			maps:      movedLinkMaps{notes: moveBasenameSpace[vaultpath.NoteKey]{counts: map[vaultpath.NoteKey]int{vaultpath.MatchNoteBasename("a"): 2}}},
			want:      "[[sub/A]]", wantOK: true,
		},
		{
			name: "basename missing target skips",
			link: linkOccur{rawLink: "[[A]]", target: "A", isBasename: true, linkType: linkmodel.Wikilink},
		},
		{
			name:      "path target moved preserves markdown extension and fragment",
			link:      linkOccur{rawLink: "[label](/old/B.md#heading)", target: "/old/B.md", linkType: linkmodel.Markdown},
			preTarget: "old/B.md",
			maps:      movedLinkMaps{movedFromTo: map[string]string{"old/B.md": "new/B.md"}},
			want:      "[label](/new/B.md#heading)", wantOK: true,
		},
		{
			name:      "root relative target not moved skips",
			link:      linkOccur{rawLink: "[[root/B]]", target: "root/B", linkType: linkmodel.Wikilink},
			preTarget: "root/B.md",
			maps:      movedLinkMaps{movedFromTo: map[string]string{"A.md": "sub/A.md"}},
		},
		{
			name:      "unsupported link type passes through",
			link:      linkOccur{rawLink: "[[A]]", target: "A", isBasename: true, linkType: linkmodel.Tag},
			preTarget: "A.md",
			maps:      movedLinkMaps{movedFromTo: map[string]string{"A.md": "B.md"}},
		},
		{
			name: "relative outside path with the same destination stays unchanged",
			link: linkOccur{rawLink: "[[../../outside]]", isRelative: true, linkType: linkmodel.Wikilink},
			from: "sub/A.md", to: "other/A.md",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mapsBefore := cloneMovedLinkMaps(tt.maps)
			got, ok, err := rewriteMovedOutgoingLink(tt.link, tt.from, tt.to, tt.preTarget, tt.maps, linkmodel.WikilinkStrict)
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

func cloneMoveBasenameSpace[K comparable](space moveBasenameSpace[K]) moveBasenameSpace[K] {
	space.counts = maps.Clone(space.counts)
	space.preRoots = maps.Clone(space.preRoots)
	space.unique = maps.Clone(space.unique)
	space.rootPaths = maps.Clone(space.rootPaths)
	return space
}

func cloneMovedLinkMaps(linkMaps movedLinkMaps) movedLinkMaps {
	return movedLinkMaps{
		movedFromTo:   maps.Clone(linkMaps.movedFromTo),
		assetPathToID: maps.Clone(linkMaps.assetPathToID),
		notes:         cloneMoveBasenameSpace(linkMaps.notes),
		assets:        cloneMoveBasenameSpace(linkMaps.assets),
	}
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
			maps := movedLinkMaps{movedFromTo: map[string]string{"A.md": "B].md"}}
			got, err := rewriteOutgoingRelativeLink(tt.raw, "", kind, "Source.md", "sub/Source.md", maps, "A.md", linkmodel.WikilinkStrict)
			if tt.want == "" {
				if err == nil {
					t.Fatalf("%s: expected rejection, got %q", tt.raw, got)
				}
				continue
			}
			if err != nil || got != tt.want {
				t.Fatalf("%s: got %q, %v", tt.raw, got, err)
			}
			links := parseWikiLinks(got, "", 1)
			if len(links) != 1 || links[0].rawLink != got || links[0].target != tt.target || links[0].subpath != tt.subpath {
				t.Fatalf("reparse = %+v", links)
			}
		}
	}
}
