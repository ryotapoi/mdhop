package linkparse

import (
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func TestIndexedWikilinksKeepFrontmatterGrammar(t *testing.T) {
	const pair = "[[A]] and [[B]]"
	mode := linkmodel.WikilinkStrict
	if got := ParseIndexedWikiLinks(pair, "", 2, false, linkmodel.Wikilink); len(got) != 2 {
		t.Fatalf("body links = %v, want both", got)
	}
	if got := ParseIndexedWikiLinks(pair, "", 2, false, linkmodel.FrontmatterWikilink); len(got) != 0 {
		t.Fatalf("frontmatter links = %v, want no whole-scalar wikilink", got)
	}
	if link, ok := IndexedOccurrence(pair, "", "", linkmodel.FrontmatterWikilink, false, mode); ok {
		t.Fatalf("indexed frontmatter accepted body prose: %+v", link)
	}
	if link, ok := IndexedOccurrence("[[A]]", "", "", linkmodel.FrontmatterWikilink, false, mode); !ok || link.Target() != "A" || link.LinkType().Body() {
		t.Fatalf("indexed frontmatter single wikilink = %+v, %v", link, ok)
	}
}

func TestMarkdownDestinationCannotCreateFrontmatterLink(t *testing.T) {
	for _, kind := range []linkmodel.LinkType{linkmodel.FrontmatterWikilink, linkmodel.FrontmatterPath} {
		if link, ok := MarkdownOccurrence("A.md", "[A](A.md)", kind, 1); ok {
			t.Fatalf("Markdown destination created frontmatter link: %+v", link)
		}
	}
}
