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
	// Replay known violations on demand so the regular seed suite can run.
	if replayKnownMoveBodyViolations() {
		f.Add("[[A|[[old]] and [[old]]", uint8(0))
		f.Add("[see [[old]]](Kept.md)", uint8(0))
		f.Add("[0[[old]]](0)0", uint8(2))
		f.Add("[see [[old]]][r]\n\n[r]: Kept.md", uint8(0))
		f.Add("[t](old.md#`0`)", uint8(0))
		f.Add("[[old|`code`]]", uint8(0))
		f.Add("[[old]]", uint8(1))
		f.Add("[move](./old.md) [keep](./Kept.md)", uint8(1))
		f.Add("[](old )", uint8(1))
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
	if !replayKnownMoveBodyViolations() {
		if reason := knownMoveBodyViolation(originalLayout, links, selected, to); reason != "" {
			t.Skip(reason)
		}
	}
	candidate, err := rewriteContentCandidate([]byte(content), rewrites)
	if err != nil {
		// A rewrite refused before writing cannot change the parsed links.
		t.Skipf("candidate rejected: %v", err)
	}
	actual := parseLinks(string(candidate)).Links
	if len(actual) != len(links) {
		t.Fatalf("link count got %d, want %d after moving to %q: %q -> %q", len(actual), len(links), to, content, candidate)
	}
	originalSpelling := spellingsOf(originalLayout)
	candidateSpelling := spellingsOf(bodyRewriteLayout(string(candidate)))
	for i, old := range links {
		got := actual[i]
		originalText := takeBodyRewriteSpelling(t, originalSpelling, old)
		candidateText := takeBodyRewriteSpelling(t, candidateSpelling, got)
		wantPath := wantPaths[i]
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
			if got != old {
				t.Fatalf("unselected link %d got %+v, want %+v; candidate %q", i, got, old, candidate)
			}
			if candidateText.text != originalText.text {
				t.Fatalf("unselected link %d on line %d: source text got %q, want %q; candidate %q", i, old.lineStart, candidateText.text, originalText.text, candidate)
			}
		}
		if path := resolve(got, after); path != wantPath {
			t.Fatalf("link %d %q resolved to %q, want %q; candidate %q", i, got.rawLink, path, wantPath, candidate)
		}
	}
}

// knownMoveBodyViolation names the backlog task of a tracked counterexample
// shape. Each predicate matches only the construct the task describes, so
// fuzzing keeps searching other inputs. Remove a predicate when its task is
// fixed or decided.
func knownMoveBodyViolation(layout []bodyRewriteParagraph, links []linkOccur, selected map[int]int, to string) string {
	if to == ".md" {
		return "known: basename が空の .md を移動先として受け付けるか決める"
	}
	selectedKeys := make(map[bodyRewriteOccurrence]bool)
	for i := range selected {
		link := links[i]
		selectedKeys[bodyRewriteOccurrence{link.linkType, link.lineStart, link.rawLink}] = true
		if delimiter := markdownInlineDelimiter(link.rawLink); link.linkType == LinkTypeMarkdown && delimiter >= 0 && strings.Contains(link.rawLink[delimiter+2:], "`") {
			return "known: バッククォートを直書きした Markdown fragment の移動時の扱いを決める"
		}
	}
	for _, paragraph := range layout {
		for _, wiki := range paragraph.wikis {
			if !selectedKeys[wiki.key] {
				continue
			}
			if wiki.codeInDisplay {
				return "known: 移動時に wikilink の表示にあるインラインコードを消さない"
			}
			for _, other := range paragraph.wikis {
				// The rewrite searches the selected text anywhere outside code,
				// so it can start inside another wikilink's display.
				for at := other.start + 1; at < other.end; at++ {
					if strings.HasPrefix(paragraph.clean[at:], wiki.key.raw) {
						return "known: wikilink 内に見える別のリンク文字列を移動時に書き換えない"
					}
				}
			}
			for _, markdown := range paragraph.markdowns {
				if markdown.start < wiki.start && wiki.end <= markdown.labelEnd && !selectedKeys[markdown.key] {
					return "known: 書き換え対象の wikilink を表示に含む Markdown リンクの扱いを決める"
				}
			}
		}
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
	text, display string
}

type bodyRewriteSpan struct {
	key           bodyRewriteOccurrence
	start, end    int
	labelEnd      int
	text, display string
	// codeInDisplay reports inline code in a wikilink alias, which the index
	// stores masked.
	codeInDisplay bool
}

type bodyRewriteParagraph struct {
	clean     string
	wikis     []bodyRewriteSpan
	markdowns []bodyRewriteSpan
}

func takeBodyRewriteSpelling(t *testing.T, spellings map[bodyRewriteOccurrence][]bodyRewriteSpelling, link linkOccur) bodyRewriteSpelling {
	t.Helper()
	if link.linkType == LinkTypeTag {
		// Tags have generated index entries for each level of their hierarchy.
		return bodyRewriteSpelling{text: link.rawLink, display: link.rawLink}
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
				spellings[span.key] = append(spellings[span.key], bodyRewriteSpelling{span.text, span.display})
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
		paragraph := bodyRewriteParagraph{clean: clean}
		offset := 0
		for i, line := range strings.Split(clean, "\n") {
			for _, span := range wikiLinkSpans(line) {
				start, end := offset+span.start, offset+span.end
				from := withMarker(raw, start)
				// Split the alias where the parser does, on the code-masked text.
				name := splitAlias(clean[start+2 : end-2])
				alias := start + 2 + len(name)
				paragraph.wikis = append(paragraph.wikis, bodyRewriteSpan{
					key:           bodyRewriteOccurrence{LinkTypeWikilink, lineNum + i, span.raw},
					start:         start,
					end:           end,
					text:          raw[from:end],
					display:       raw[from:start] + raw[alias:end-2],
					codeInDisplay: raw[alias:end-2] != clean[alias:end-2],
				})
			}
			offset += len(line) + 1
		}
		masked := maskParagraphWikiLinks(clean)
		boundaries := scanMarkdownBoundaries(masked, lineNum)
		for _, span := range markdownSpans(raw, masked, definitions, boundaries) {
			rawLink := raw[span.start:span.end]
			line := boundaries.line[span.start]
			if _, ok := markdownDestinationOccur(span.destination, rawLink, span.typ, line); !ok {
				continue
			}
			from := withMarker(raw, span.start)
			labelEnd := boundaries.close[span.start]
			var label strings.Builder
			label.WriteString(raw[from:span.start])
			at := span.start
			for _, wiki := range paragraph.wikis {
				if wiki.start > span.start && wiki.end <= labelEnd {
					label.WriteString(raw[at:wiki.start])
					label.WriteString("\x00")
					at = wiki.end
				}
			}
			label.WriteString(raw[at : labelEnd+1])
			paragraph.markdowns = append(paragraph.markdowns, bodyRewriteSpan{
				key:      bodyRewriteOccurrence{span.typ, line, rawLink},
				start:    span.start,
				end:      span.end,
				labelEnd: labelEnd,
				text:     raw[from:span.end],
				display:  label.String(),
			})
		}
		layout = append(layout, paragraph)
	})
	return layout
}
