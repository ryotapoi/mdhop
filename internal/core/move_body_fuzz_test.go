package core

import (
	"flag"
	"strings"
	"testing"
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

type moveBodySeed struct {
	body        string
	destination uint8
}

// Seeds whose rewrite move refuses before writing. Every other seed must reach
// the rewrite assertions.
var moveBodySeedSkips = map[moveBodySeed]bool{
	{"[[old]]]:", 2}:    true,
	{"[]([](old ))", 0}: true,
}

// failSkippedSeed fails a seed-corpus run that skips, so a change that routes
// seeds into a skip branch cannot leave the fuzz target checking nothing.
func failSkippedSeed(t *testing.T, allowed bool) {
	t.Helper()
	if allowed || flag.Lookup("test.fuzz").Value.String() != "" {
		return
	}
	t.Cleanup(func() {
		if t.Skipped() {
			t.Errorf("seed skipped instead of reaching the checks; fix the input or list it as an expected skip")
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
	f.Add("[[old]]]:", uint8(2))
	f.Add("[]([](old ))", uint8(0))
	f.Add("[](old)[](]() x)", uint8(2))
	f.Fuzz(func(t *testing.T, body string, destination uint8) {
		failSkippedSeed(t, moveBodySeedSkips[moveBodySeed{body, destination}])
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
	links := parseLinks(content).Links
	kept := []string{bodyRewriteSource, "docs/Kept.md", "A.md"}
	before := newResolveMaps(testLogicalPaths(append(kept, bodyRewriteFrom)...), nil)
	after := newResolveMaps(testLogicalPaths(append(kept, to)...), nil)
	if err := validateParsedLinks(logicalPathOf(bodyRewriteSource), links, before); err != nil {
		t.Skipf("input cannot be indexed: %v", err)
	}

	resolve := func(link linkOccur, rm *resolveMaps) string {
		path, _, err := resolveLinkWithBackend(logicalPathOf(bodyRewriteSource), link, dryLinkResolver{rm})
		if err != nil {
			t.Fatalf("resolve %q on line %d: %v", link.rawLink, link.lineStart, err)
		}
		return path.normalized
	}

	// Like collectIncomingRewritesForDir, keep a basename wikilink when the
	// moved note keeps its unique basename; it reaches the new path unchanged.
	keepsBasename := basenameKey(bodyRewriteFrom) == basenameKey(to)
	var rewrites []rewriteEntry
	selected := make(map[int]int)
	wantPaths := make([]string, len(links))
	for i, link := range links {
		wantPaths[i] = resolve(link, before)
		rewritable := link.linkType == LinkTypeWikilink || link.linkType == LinkTypeMarkdown
		if wantPaths[i] == bodyRewriteFrom && rewritable && keepsBasename && link.linkType == LinkTypeWikilink && link.isBasename {
			wantPaths[i] = to
		} else if wantPaths[i] == bodyRewriteFrom && rewritable {
			selected[i] = len(rewrites)
			rewrites = append(rewrites, rewriteEntry{
				inTable:    link.inTable,
				rawLink:    link.rawLink,
				wikiSyntax: link.wikiSyntax,
				linkType:   link.linkType,
				lineStart:  link.lineStart,
				newRawLink: rewriteRawLink(link.rawLink, link.wikiSyntax, link.linkType, to, WikilinkStrict, after, link.inTable),
			})
			continue
		}
		if validateParsedLink(bodyRewriteSource, link, after) != nil || resolve(link, after) != wantPaths[i] {
			// A reference guard or a change in resolution caused by the
			// vault layout alone is outside this candidate-rewrite check.
			// move refuses such links before writing.
			t.Skipf("unselected link changes resolution without a rewrite: %q", link.rawLink)
		}
	}

	if len(rewrites) == 0 {
		t.Skip("no incoming body link to rewrite")
	}
	originalLayout := bodyRewriteLayout(content)
	rewritten, err := rewriteContentCandidate([]byte(content), rewrites, WikilinkStrict)
	if err != nil {
		// A rewrite refused before writing cannot change the parsed links.
		t.Skipf("candidate rejected: %v", err)
	}
	candidate := string(rewritten.content)
	actual := parseLinks(candidate).Links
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
			if got.rawLink != re.newRawLink || got.linkType != old.linkType ||
				got.lineStart != old.lineStart || got.lineEnd != old.lineEnd || got.subpath != old.subpath {
				t.Fatalf("selected link %d got %+v, want raw %q with kind, lines and subpath of %+v; candidate %q", i, got, re.newRawLink, old, candidate)
			}
			if candidateText.display != originalText.display {
				t.Fatalf("selected link %d on line %d: display got %q, want %q; candidate %q", i, old.lineStart, candidateText.display, originalText.display, candidate)
			}
		} else {
			expected := old
			if old.linkType == LinkTypeMarkdown || old.linkType == LinkTypeMarkdownReference {
				expected.rawLink = got.rawLink
			}
			if got != expected {
				t.Fatalf("unselected link %d got %+v, want %+v; candidate %q", i, got, old, candidate)
			}
			if candidateText.withoutNestedWikis != originalText.withoutNestedWikis {
				t.Fatalf("unselected link %d on line %d: source text got %q, want %q; candidate %q", i, old.lineStart, candidateText.withoutNestedWikis, originalText.withoutNestedWikis, candidate)
			}
		}
		if path != wantPath {
			t.Fatalf("link %d %q resolved to %q, want %q; candidate %q", i, got.rawLink, path, wantPath, candidate)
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
		key := link.key()
		key.wikiSyntax = ""
		occurrences[key]++
	}
	for _, re := range rewrites {
		key := occurrenceKey{line: re.lineStart, raw: re.newRawLink, kind: re.linkType, inTable: re.inTable}
		if occurrences[key] > 0 {
			occurrences[key]--
			continue
		}
		written := strings.Contains(strings.Join(lines[min(re.lineStart-1, len(lines)):], "\n"), re.newRawLink)
		alone := parseLinks(re.newRawLink).Links
		if written && len(alone) == 1 && alone[0].rawLink == re.newRawLink && alone[0].linkType == re.linkType {
			return re.newRawLink, true
		}
	}
	return "", false
}

type bodyRewriteOccurrence struct {
	kind LinkType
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
	if link.linkType == LinkTypeTag {
		// Tags have generated index entries for each level of their hierarchy.
		return bodyRewriteSpelling{withoutNestedWikis: link.rawLink, display: link.rawLink}
	}
	key := bodyRewriteOccurrence{link.linkType, link.lineStart, link.rawLink}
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
	blocks := scanBodyBlocks(content, lines, 0, nil)
	withMarker := func(raw string, start int) int {
		if start > 0 && raw[start-1] == '!' {
			return start - 1
		}
		return start
	}
	for _, source := range blocks.paragraphs {
		lineNum, raw := source.line, source.raw
		boundaries := scanMarkdownBoundaries(raw, lineNum, WikilinkStrict)
		var paragraph bodyRewriteParagraph
		for wiki := range bodyWikilinkSpans(raw, boundaries.code, lineNum) {
			from := withMarker(raw, wiki.start)
			parts := splitWikilinkParts(wiki.raw, wiki.syntax, source.table)
			alias := wiki.end - 2 - len(parts.alias)
			paragraph.wikis = append(paragraph.wikis, bodyRewriteSpan{
				key:                bodyRewriteOccurrence{LinkTypeWikilink, wiki.line, wiki.raw},
				start:              wiki.start,
				end:                wiki.end,
				withoutNestedWikis: raw[from:wiki.end],
				display:            raw[from:wiki.start] + raw[alias:wiki.end-2],
			})
		}
		for _, span := range markdownSpans(source, blocks.definitions, boundaries, WikilinkStrict) {
			rawLink := raw[span.start:span.end]
			line := boundaries.line[span.start]
			if _, ok := markdownDestinationOccur(span.destination, rawLink, span.typ, line); !ok {
				continue
			}
			from := withMarker(raw, span.start)
			labelEnd := boundaries.close[span.start]
			paragraph.markdowns = append(paragraph.markdowns, bodyRewriteSpan{
				key:                bodyRewriteOccurrence{span.typ, line, rawLink},
				start:              span.start,
				end:                span.end,
				withoutNestedWikis: withoutWikilinks(raw, from, span.end, paragraph.wikis),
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
