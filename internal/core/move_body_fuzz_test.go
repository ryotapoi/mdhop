package core

import (
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/testutil"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

const (
	bodyRewriteSource       = "docs/Source.md"
	bodyRewriteFrom         = "docs/old.md"
	bodyRewritePrefix       = "# Source\n\n"
	bodyRewriteSameBasename = "new/old.md"
)

var bodyRewriteDestinations = []string{
	"new/Renamed.md",
	"new/with space.md",
	"new/open[.md",
	"new/literal%#fragment.md",
	bodyRewriteSameBasename,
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
	testutil.FuzzTextByte(f, func(t *testing.T, body string, destination uint8) {
		if len(body) > 4096 {
			t.Skip("body exceeds 4096 bytes")
		}
		to := bodyRewriteDestinations[int(destination)%len(bodyRewriteDestinations)]
		checkMoveBodyRewrite(t, body, to)
	})
}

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

	keepsBasename := to == bodyRewriteSameBasename
	var rewrites []rewriteEntry
	selected := make(map[int]bool)
	wantPaths := make([]string, len(links))
	for i, link := range links {
		wantPaths[i] = resolve(link, before)
		rewritable := link.LinkType().String() == "wikilink" || link.LinkType().String() == "markdown"
		if wantPaths[i] == bodyRewriteFrom && rewritable && keepsBasename && link.LinkType().String() == "wikilink" && link.IsBasename() {
			wantPaths[i] = to
		} else if wantPaths[i] == bodyRewriteFrom && rewritable {
			selected[i] = true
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
			t.Skipf("move refuses before writing when an unselected link changes resolution: %q", link.RawLink())
		}
	}

	if len(rewrites) == 0 {
		t.Skip("no incoming body link to rewrite")
	}
	originalLayout := bodyRewriteLayout(content)
	rewritten, err := rewriteContentCandidate([]byte(content), rewrites, linkmodel.WikilinkStrict)
	if err != nil {
		t.Skipf("move refuses the candidate before writing: %v", err)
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
		if selected[i] {
			wantPath = to
			wantDestination := moveBodyDestinationOracle(old, to)
			if rewrittenBodyDestination(got) != wantDestination || got.LinkType().String() != old.LinkType().String() ||
				got.LineStart() != old.LineStart() || got.LineEnd() != old.LineEnd() || got.Subpath() != old.Subpath() {
				t.Fatalf("selected link %d got %+v, want destination spelling %q with kind, lines and subpath of %+v; candidate %q", i, got, wantDestination, old, candidate)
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
