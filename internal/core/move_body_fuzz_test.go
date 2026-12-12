package core

import (
	"flag"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

const (
	bodyRewriteSource = "docs/Source.md"
	bodyRewriteFrom   = "docs/old.md"
	bodyRewritePrefix = "# Source\n\n"
)

var bodyRewriteDestinations = []string{
	"new/Renamed.md",
	"new/with space.md",
	"new/open[.md",
	"new/literal%#fragment.md",
	// Keeps the unique basename, so move leaves basename wikilinks unchanged.
	"new/old.md",
}

func failSkippedSeed(t *testing.T) {
	t.Helper()
	if flag.Lookup("test.fuzz").Value.String() != "" {
		return
	}
	t.Cleanup(func() {
		if t.Skipped() {
			t.Errorf("seed skipped instead of reaching the checks")
		}
	})
}

func FuzzMoveBodyRewrite(f *testing.F) {
	for _, body := range []string{
		"[[old#Heading|alias]][[old]] ![[Kept]] [[A|`code`]] [[#Local]] #tag",
		"[shown](old.md#H%60I) [keep](Kept.md) [ref]\n\n[ref]: Kept.md",
		"[long `label`\n[[old]] continued](old.md#H)\n\n`[[old]]`\n~~~\n[[old]]\n~~~\n[[old]]",
		"| Note |\n| --- |\n| [[old\\|alias]] |",
		"![[old#H|shown]] ![image](old.md) [[docs/old|path]] [[old\\|x]]",
	} {
		f.Add(body, uint8(0))
	}
	f.Add("[shown](old.md#H)", uint8(1))
	f.Add("[shown](old.md#H)", uint8(2))
	f.Add("[shown](old.md#H)", uint8(3))
	f.Add("[[old|kept]] [[docs/old|path]] [shown](old.md#H)", uint8(4))
	f.Add("[[A|[[old]] and [[old]]", uint8(0))
	f.Add("[[unclosed\n次の行 [[old]]", uint8(0))
	f.Add("[[old|`code`]]", uint8(0))
	f.Add("[see [[old|`one`]] and ![[old|`two`]]](old.md)", uint8(0))
	f.Add("[see [[old]]](Kept.md)", uint8(0))
	f.Add("[0[[old]]](0)0", uint8(1))
	f.Add("[see [[old]]][r]\n\n[r]: Kept.md", uint8(0))
	f.Add("[0[[old]]](0)", uint8(1))
	f.Add("[](0[[old]]) [[old]]", uint8(1))
	f.Add("[](0[[old]]0) [[old]]", uint8(1))
	f.Add("[see [[old]]](<0[[old]]0.md> (title [[old]]))", uint8(1))
	f.Add("[see](bare [[old]] invalid.md)", uint8(1))
	f.Add("[t](old.md#`0`)", uint8(0))
	f.Add("[t](old.md#`0` \"subtitle\")", uint8(0))
	f.Add("[](old)[](]() x)", uint8(2))
	f.Fuzz(func(t *testing.T, body string, destination uint8) {
		failSkippedSeed(t)
		if len(body) > 4096 {
			t.Skip("body exceeds 4096 bytes")
		}
		to := bodyRewriteDestinations[int(destination)%len(bodyRewriteDestinations)]
		checkMoveBodyRewrite(t, body, to)
	})
}

// checkMoveBodyRewrite models incoming rewrites for one renamed note and one
// stationary source. Parsing and resolution determine what is selected. The
// destination, fragment and display expectations are independent of
// rewriteRawLink.
func checkMoveBodyRewrite(t *testing.T, body, to string) {
	t.Helper()
	content := bodyRewritePrefix + body
	links := linkparse.ParseStrict(content).Links
	kept := []string{bodyRewriteSource, "docs/Kept.md", "A.md"}
	before := newResolveMaps(testLogicalPaths(append(kept, bodyRewriteFrom)...), nil)
	after := newResolveMaps(testLogicalPaths(append(kept, to)...), nil)
	if err := validateParsedLinks(vaultpath.Normalize(bodyRewriteSource), links, before); err != nil {
		t.Skipf("input cannot be indexed: %v", err)
	}

	resolve := func(link linkOccur, rm *resolveMaps) string {
		path, _, err := resolveExistingLink(vaultpath.Normalize(bodyRewriteSource), link, rm)
		if err != nil {
			t.Fatalf("resolve %q on line %d: %v", link.RawLink(), link.LineStart(), err)
		}
		return path.String()
	}

	// Like collectIncomingRewritesForDir, keep a basename wikilink when the
	// moved note keeps its unique basename; it reaches the new path unchanged.
	keepsBasename := vaultpath.NoteBasename(vaultpath.Normalize(bodyRewriteFrom)) == vaultpath.NoteBasename(vaultpath.Normalize(to))
	var rewrites []rewriteEntry
	selected := make(map[int]int)
	wantPaths := make([]string, len(links))
	for i, link := range links {
		wantPaths[i] = resolve(link, before)
		rewritable := link.LinkType().String() == "wikilink" || link.LinkType().String() == "markdown"
		if wantPaths[i] == bodyRewriteFrom && rewritable && keepsBasename && link.LinkType().String() == "wikilink" && link.IsBasename() {
			wantPaths[i] = to
		} else if wantPaths[i] == bodyRewriteFrom && rewritable {
			selected[i] = len(rewrites)
			rewrites = append(rewrites, rewriteEntry{
				inTable:    link.InTable(),
				rawLink:    link.RawLink(),
				wikiSyntax: link.WikiSyntax(),
				linkType:   link.LinkType(),
				lineStart:  link.LineStart(),
				newRawLink: rewriteRawLink(link.RawLink(), link.WikiSyntax(), link.LinkType(), to, linkmodel.WikilinkStrict, after, link.InTable()),
			})
			continue
		}
		if validateParsedLink(bodyRewriteSource, link, after) != nil || resolve(link, after) != wantPaths[i] {
			// A reference guard or a change in resolution caused by the
			// vault layout alone is outside this candidate-rewrite check.
			// move refuses such links before writing.
			t.Skipf("unselected link changes resolution without a rewrite: %q", link.RawLink())
		}
	}

	if len(rewrites) == 0 {
		t.Skip("no incoming body link to rewrite")
	}
	originalLayout := bodyRewriteLayout(content)
	rewritten, err := rewriteContentCandidate([]byte(content), rewrites, linkmodel.WikilinkStrict)
	if err != nil {
		// A rewrite refused before writing cannot change the parsed links.
		t.Skipf("candidate rejected: %v", err)
	}
	candidate := string(rewritten.content)
	actual := linkparse.ParseStrict(candidate).Links
	if raw, ok := rewriteConsumedBySurroundingSyntax(candidate, actual, rewrites); ok {
		t.Skipf("rewritten link %q is absorbed by surrounding syntax; move refuses before writing", raw)
	}
	if len(actual) != len(links) {
		t.Fatalf("link count got %d, want %d after moving to %q: %q -> %q", len(actual), len(links), to, content, candidate)
	}
	originalSpelling := spellingsOf(originalLayout)
	candidateSpelling := spellingsOf(bodyRewriteLayout(candidate))
	actualIndex := 0
	for i, old := range links {
		originalText := takeBodyRewriteSpelling(t, originalSpelling, old)
		got := actual[actualIndex]
		actualIndex++
		candidateText := takeBodyRewriteSpelling(t, candidateSpelling, got)
		wantPath := wantPaths[i]
		path := resolve(got, after)
		if step, ok := selected[i]; ok {
			wantPath = to
			re := rewrites[step]
			if got.RawLink() != re.newRawLink || got.LinkType().String() != old.LinkType().String() ||
				got.LineStart() != old.LineStart() || got.LineEnd() != old.LineEnd() || got.Subpath() != old.Subpath() {
				t.Fatalf("selected link %d got %+v, want raw %q with kind, lines and subpath of %+v; candidate %q", i, got, re.newRawLink, old, candidate)
			}
			if candidateText.display != originalText.display {
				t.Fatalf("selected link %d on line %d: display got %q, want %q; candidate %q", i, old.LineStart(), candidateText.display, originalText.display, candidate)
			}
		} else {
			if !sameUnselectedBodyLink(old, got) {
				t.Fatalf("unselected link %d got %+v, want %+v; candidate %q", i, got, old, candidate)
			}
			if candidateText.withoutNestedWikis != originalText.withoutNestedWikis {
				t.Fatalf("unselected link %d on line %d: source text got %q, want %q; candidate %q", i, old.LineStart(), candidateText.withoutNestedWikis, originalText.withoutNestedWikis, candidate)
			}
		}
		if path != wantPath {
			t.Fatalf("link %d %q resolved to %q, want %q; candidate %q", i, got.RawLink(), path, wantPath, candidate)
		}
	}
}

// rewriteConsumedBySurroundingSyntax reports a selected rewrite whose new raw
// link is missing from the candidate links, counted by occurrence, although it
// parses back to itself when it stands alone and is written to the candidate
// from its line onward. move cannot find such an indexed link in the candidate
// and refuses before writing (prepareReindexedRewrites).
func rewriteConsumedBySurroundingSyntax(candidate string, actual []linkOccur, rewrites []rewriteEntry) (string, bool) {
	lines := strings.Split(candidate, "\n")
	occurrences := make(map[occurrenceKey]int)
	for _, link := range actual {
		key := link.Key()
		key.WikiSyntax = ""
		occurrences[key]++
	}
	for _, re := range rewrites {
		key := occurrenceKey{Line: re.lineStart, Raw: re.newRawLink, Kind: re.linkType.String(), InTable: re.inTable}
		if occurrences[key] > 0 {
			occurrences[key]--
			continue
		}
		written := strings.Contains(strings.Join(lines[min(re.lineStart-1, len(lines)):], "\n"), re.newRawLink)
		alone := linkparse.ParseStrict(re.newRawLink).Links
		if written && len(alone) == 1 && alone[0].RawLink() == re.newRawLink && alone[0].LinkType().String() == re.linkType.String() {
			return re.newRawLink, true
		}
	}
	return "", false
}

type bodyRewriteOccurrence struct {
	kind string
	line int
	raw  string
}

// bodyRewriteSpelling is one indexed link in the source bytes. display keeps
// what move must not change: the embed marker, a wikilink alias, or a
// Markdown label with contained wikilinks replaced by a placeholder because
// those are checked as links of their own.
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
		// Tags have generated index entries for each level of their hierarchy.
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

// bodyRewriteLayout uses the parser's span scanners and boundaries to inspect
// the original source bytes. Indexed raw links omit an embed marker. Keep all
// occurrences when identical indexed links share a line.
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
