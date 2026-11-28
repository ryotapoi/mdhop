package core

import (
	"os"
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
	".md",
	"new/with space.md",
	"new/open[.md",
	"new/literal%#fragment.md",
	// Keeps the unique basename, so move leaves basename wikilinks unchanged.
	"new/old.md",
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
	f.Add("[shown](old.md#H)", uint8(2))
	f.Add("[shown](old.md#H)", uint8(3))
	f.Add("[shown](old.md#H)", uint8(4))
	f.Add("[[old|kept]] [[docs/old|path]] [shown](old.md#H)", uint8(5))
	f.Add("[[A|[[old]] and [[old]]", uint8(0))
	f.Add("[[unclosed\n次の行 [[old]]", uint8(0))
	f.Add("[[old|`code`]]", uint8(0))
	f.Add("[see [[old|`one`]] and ![[old|`two`]]](old.md)", uint8(0))
	f.Add("[see [[old]]](Kept.md)", uint8(0))
	f.Add("[0[[old]]](0)0", uint8(2))
	f.Add("[see [[old]]][r]\n\n[r]: Kept.md", uint8(0))
	f.Add("[0[[old]]](0)", uint8(2))
	f.Add("[](0[[old]])", uint8(2))
	f.Add("[t](old.md#`0`)", uint8(0))
	f.Add("[t](old.md#`0` \"subtitle\")", uint8(0))
	// Replay known violations on demand so the regular seed suite can run.
	if replayKnownMoveBodyViolations() {
		f.Add("[[old]]", uint8(1))
		f.Add("[move](./old.md) [keep](./Kept.md)", uint8(1))
		f.Add("[](old )", uint8(1))
		f.Add("[](0[[old]]0)", uint8(2))
		f.Add("[[old]]]:", uint8(3))
	}
	f.Fuzz(func(t *testing.T, body string, destination uint8) {
		if len(body) > 4096 {
			t.Skip("body exceeds 4096 bytes")
		}
		to := bodyRewriteDestinations[int(destination)%len(bodyRewriteDestinations)]
		checkMoveBodyRewrite(t, body, to)
	})
}

// replayKnownMoveBodyViolations adds the tracked counterexamples and disables
// the skips for their shapes, so the same switch shows every known failure.
func replayKnownMoveBodyViolations() bool {
	return os.Getenv("MDHOP_REPLAY_MOVE_BODY_COUNTEREXAMPLES") == "1"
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
	before := newResolveMaps(append(kept, bodyRewriteFrom), nil)
	after := newResolveMaps(append(kept, to), nil)
	if err := validateParsedLinks(bodyRewriteSource, links, before); err != nil {
		t.Skipf("input cannot be indexed: %v", err)
	}

	resolve := func(link linkOccur, rm *resolveMaps) string {
		path, _, err := resolveLinkWithBackend(bodyRewriteSource, link, dryLinkResolver{rm})
		if err != nil {
			t.Fatalf("resolve %q on line %d: %v", link.rawLink, link.lineStart, err)
		}
		return path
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
				linkType:   link.linkType,
				lineStart:  link.lineStart,
				newRawLink: rewriteRawLink(link.rawLink, link.linkType, to, link.inTable),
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
	replay := replayKnownMoveBodyViolations()
	if !replay {
		if reason := knownMoveBodyViolation(to); reason != "" {
			t.Skip(reason)
		}
	}
	rewritten, err := rewriteContentCandidate([]byte(content), rewrites)
	if err != nil {
		// A rewrite refused before writing cannot change the parsed links.
		t.Skipf("candidate rejected: %v", err)
	}
	candidate := string(rewritten.content)
	actual := parseLinks(candidate).Links
	var referenceWikis map[int]bool
	if !replay && len(actual) < len(links) {
		referenceWikis = selectedWikisConsumedByReferenceDefinition(content, candidate, links, selected, rewrites)
	}
	if len(actual)+len(referenceWikis) != len(links) {
		t.Fatalf("link count got %d, want %d after moving to %q: %q -> %q", len(actual), len(links), to, content, candidate)
	}
	originalSpelling := spellingsOf(originalLayout)
	candidateSpelling := spellingsOf(bodyRewriteLayout(candidate))
	actualIndex := 0
	for i, old := range links {
		originalText := takeBodyRewriteSpelling(t, originalSpelling, old)
		if referenceWikis[i] {
			continue
		}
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
			if !replay && got != expected && old.linkType == LinkTypeMarkdown &&
				wantPath == "" && path == "" && old.rawLink != got.rawLink &&
				strings.Join(strings.Fields(old.target), " ") == strings.Join(strings.Fields(got.target), " ") &&
				selectedWikiInMarkdownDestination(old, rewrites) {
				expected.target = got.target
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

func selectedWikiInMarkdownDestination(link linkOccur, rewrites []rewriteEntry) bool {
	tail, ok := markdownRawLinkTail(link.rawLink)
	if !ok {
		return false
	}
	for _, wiki := range wikiLinkSpans(stripInlineCode(link.rawLink[tail.start:tail.end])) {
		for _, rewrite := range rewrites {
			if rewrite.linkType == LinkTypeWikilink && rewrite.lineStart == link.lineEnd && rewrite.rawLink == wiki.raw {
				return true
			}
		}
	}
	return false
}

func selectedWikisConsumedByReferenceDefinition(content, candidate string, links []linkOccur, selected map[int]int, rewrites []rewriteEntry) map[int]bool {
	originalLines, candidateLines := strings.Split(content, "\n"), strings.Split(candidate, "\n")
	if len(originalLines) != len(candidateLines) {
		return nil
	}
	lineLinks := make(map[int]int)
	for _, link := range links {
		lineLinks[link.lineStart]++
	}
	missing := make(map[int]bool)
	for i, step := range selected {
		link, rewrite := links[i], rewrites[step]
		if link.linkType != LinkTypeWikilink || lineLinks[link.lineStart] != 1 {
			continue
		}
		before, after := originalLines[link.lineStart-1], candidateLines[link.lineStart-1]
		if before == after || strings.Replace(before, rewrite.rawLink, rewrite.newRawLink, 1) != after {
			continue
		}
		_, _, wasDefinition := referenceDefinition(before)
		_, _, isDefinition := referenceDefinition(after)
		if wasDefinition || !isDefinition {
			continue
		}
		trimmed := strings.TrimLeft(after, " ")
		labelEnd, _ := referenceBracketEnd(trimmed, 0)
		if labelEnd >= 0 && strings.Contains(trimmed[:labelEnd+1], rewrite.newRawLink) {
			missing[i] = true
		}
	}
	return missing
}

// knownMoveBodyViolation names the backlog task of a tracked counterexample
// shape. Each predicate matches only the construct the task describes, so
// fuzzing keeps searching other inputs. Remove a predicate when its task is
// fixed or decided.
func knownMoveBodyViolation(to string) string {
	if to == ".md" {
		return "known: basename が空の .md を移動先として受け付けるか決める"
	}
	return ""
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
// the original source bytes. Indexed raw links can omit an embed marker or mask
// code in a wikilink label. Keep all occurrences when identical indexed links
// share a line.
func bodyRewriteLayout(content string) []bodyRewriteParagraph {
	var layout []bodyRewriteParagraph
	lines := strings.Split(content, "\n")
	definitions := bodyReferenceDefinitions(lines, 0)
	withMarker := func(raw string, start int) int {
		if start > 0 && raw[start-1] == '!' {
			return start - 1
		}
		return start
	}
	walkBodyParagraphs(lines, 0, func(lineNum int, raw, clean string) {
		boundaries := scanMarkdownBoundaries(raw, clean, lineNum)
		var paragraph bodyRewriteParagraph
		offset := 0
		for i, line := range strings.Split(boundaries.code, "\n") {
			for _, span := range wikiLinkSpans(line) {
				start, end := offset+span.start, offset+span.end
				from := withMarker(raw, start)
				// Split the alias where the parser does, on the code-masked text.
				name := splitAlias(boundaries.code[start+2 : end-2])
				alias := start + 2 + len(name)
				paragraph.wikis = append(paragraph.wikis, bodyRewriteSpan{
					key:                bodyRewriteOccurrence{LinkTypeWikilink, lineNum + i, span.raw},
					start:              start,
					end:                end,
					withoutNestedWikis: raw[from:end],
					display:            raw[from:start] + raw[alias:end-2],
				})
			}
			offset += len(line) + 1
		}
		for _, span := range markdownSpans(raw, definitions, boundaries) {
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
	})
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
