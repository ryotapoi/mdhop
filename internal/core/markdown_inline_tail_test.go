package core

import (
	"fmt"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkparse"
)

func TestMarkdownInlineRawTails(t *testing.T) {
	for _, tt := range []struct {
		raw, target, subpath string
	}{
		{"[t](old.md#`0`)", "old.md", "#`0`"},
		{"[t](old.md#%600%60)", "old.md", "#`0`"},
		{"[t](old.md#`0)", "old.md", "#`0"},
		{"[t](old.md#`0` (detail))", "old.md", "#`0`"},
		{"[t](old.md#`0` \"a) `title\")", "old.md", "#`0`"},
		{"[t](old.md#`0 'title with an escaped \\' and )')", "old.md", "#`0"},
		{"[t](Meeting (weekly).md#Heading (detail))", "Meeting (weekly).md", "#Heading"},
		{"[t](Project Notes.md (title))", "Project Notes.md", ""},
		{"[t](Project Notes.md ([[old]]))", "Project Notes.md", ""},
		{`[t](Project Notes.md (escaped \(opening and \)closing))`, "Project Notes.md", ""},
		{"[t](Meeting (2024 (Q1)).md)", "Meeting (2024 (Q1)).md", ""},
		{`[t](Meeting(weekly).md (escaped \(opening and \)closing))`, "Meeting(weekly).md", ""},
		{"[t](old.md ([[old]]))", "old.md", ""},
		{"[t](Meeting (weekly))", "Meeting", ""},
		{"[t](a.other (draft))", "a.other", ""},
		{"[t](Meeting%20(weekly).md \"title\")", "Meeting (weekly).md", ""},
		{"[t](Meeting notes \"draft\")", "Meeting notes \"draft\"", ""},
		{"[t](old\\).md#`heading`)", "old).md", "#`heading`"},
	} {
		t.Run(tt.raw, func(t *testing.T) {
			later := "[later `label`](/Kept.md)"
			body := "`[ignored](old.md)` " + tt.raw + " " + later + "\n[t](old.md\n \"title\")"
			links := linkparse.ParseStrict(body).Links
			if len(links) != 2 || links[0].RawLink() != tt.raw || links[0].Target() != tt.target || links[0].Subpath() != tt.subpath ||
				links[0].LineStart() != 1 || links[0].LineEnd() != 1 || links[1].RawLink() != later {
				t.Fatalf("links = %+v", links)
			}
		})
	}
}

func TestMovePreservesDottedMarkdownDestinationWithParentheses(t *testing.T) {
	const raw = "[t](a.other (draft).notes)"
	const from = "a.other (draft).notes.md"
	const to = "new/Renamed.md"
	vault := newStrictMoveVault(t, map[string]string{"Source.md": raw, from: "", "a.other.md": ""})
	check := func(spelling, target string) {
		t.Helper()
		got, err := ResolveAtLine(vault, "Source.md", spelling, 1)
		if err != nil || got.Path != target || got.Subpath != "" {
			t.Fatalf("resolve %q = %+v, err %v, want %q", spelling, got, err, target)
		}
	}
	check(raw, from)
	if _, err := runMutationMove(t, vault, MoveOptions{From: from, To: to}); err != nil {
		t.Fatal(err)
	}
	const rewritten = "[t](/new/Renamed)"
	check(rewritten, to)
	if _, err := BuildFull(vault); err != nil {
		t.Fatal(err)
	}
	check(rewritten, to)
}

func TestMovePreservesMarkdownDestinationsWithParentheses(t *testing.T) {
	const moved = "new/Renamed.md"
	for _, test := range []struct {
		name, raw, target, competing, subpath, afterRaw, afterTarget string
	}{
		{
			name:        "competing-note-names",
			raw:         "[t](a.md (draft))",
			target:      "a.md",
			competing:   "a.md (draft).md",
			afterRaw:    "[t](/new/Renamed.md (draft))",
			afterTarget: moved,
		},
		{
			name:        "competing-note-names-with-spaces",
			raw:         "[t](Project Notes.md (draft))",
			target:      "Project Notes.md",
			competing:   "Project Notes.md (draft).md",
			afterRaw:    "[t](/new/Renamed.md (draft))",
			afterTarget: moved,
		},
		{
			name:        "heading",
			raw:         "[t](Meeting (weekly).md#Heading (detail))",
			target:      "Meeting (weekly).md",
			subpath:     "#Heading",
			afterRaw:    "[t](/new/Renamed.md#Heading (detail))",
			afterTarget: moved,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			const source = "Source.md"
			files := map[string]string{source: test.raw, test.target: "# Heading (detail)\n\n# Heading\n"}
			if test.competing != "" {
				files[test.competing] = ""
			}
			vault := newStrictMoveVault(t, files)
			checkEdge := func(raw, target string) {
				t.Helper()
				edges := queryEdges(t, dbPath(vault), source)
				if len(edges) != 1 || edges[0].rawLink != raw || edges[0].targetKey != "note:path:"+target || edges[0].subpath != test.subpath {
					t.Fatalf("edges = %+v, want one edge from %q to %q with subpath %q", edges, raw, target, test.subpath)
				}
			}
			checkEdge(test.raw, test.target)
			if _, err := runMutationMove(t, vault, MoveOptions{From: test.target, To: moved}); err != nil {
				t.Fatal(err)
			}
			if body := readVaultFile(t, vault, source); body != test.afterRaw {
				t.Fatalf("body = %q, want %q", body, test.afterRaw)
			}
			checkEdge(test.afterRaw, test.afterTarget)
			if _, err := BuildFull(vault); err != nil {
				t.Fatal(err)
			}
			checkEdge(test.afterRaw, test.afterTarget)
		})
	}
}

func TestMovePreservesMarkdownRawTail(t *testing.T) {
	const (
		source = "docs/Source.md"
		target = "docs/old.md"
		label  = "[label `](fake)`\ncontinued]"
		title  = " \t(detail \\(draft\\) [[old]])"
		later  = " [later `label`](/Kept.md)\n"
		frag   = "#`0`"
	)
	for _, tt := range []struct {
		name, from, to, finalSource, finalTarget, destination string
	}{
		{"incoming", target, "new/old.md", source, "new/old.md", "/new/old.md"},
		{"outgoing", source, "new/deep/Source.md", "new/deep/Source.md", target, "../../docs/old.md"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw := fmt.Sprintf("%s(old.md%s%s)", label, frag, title)
			vault := newStrictMoveVault(t, map[string]string{source: raw + later, target: "", "Kept.md": ""})
			check := func(from, to, spelling string) {
				t.Helper()
				got, err := ResolveAtLine(vault, from, spelling, 1)
				if err != nil || got.Path != to || got.Subpath != frag {
					t.Fatalf("resolved %q from %q to %+v, error %v, want %q with %q", spelling, from, got, err, to, frag)
				}
			}
			check(source, target, raw)
			if _, err := runMutationMove(t, vault, MoveOptions{From: tt.from, To: tt.to}); err != nil {
				t.Fatal(err)
			}
			rewritten := fmt.Sprintf("%s(%s#%%600%%60%s)", label, tt.destination, title)
			if got := readVaultFile(t, vault, tt.finalSource); got != rewritten+later {
				t.Fatalf("body = %q, want %q", got, rewritten+later)
			}
			check(tt.finalSource, tt.finalTarget, rewritten)
			if _, err := BuildFull(vault); err != nil {
				t.Fatal(err)
			}
			check(tt.finalSource, tt.finalTarget, rewritten)
		})
	}
}

func TestMarkdownInlineTailPreservesLabelSelection(t *testing.T) {
	const body = "[one [inner](folder/[.md) more](old.md)"
	const raw = "[inner](folder/[.md)"
	vault := newMoveVault(t, map[string]string{"Source.md": body, "folder/[.md": "", "old.md": ""})
	assertEdgeRawLinks(t, vault, "Source.md", []string{raw})
	got, err := ResolveAtLine(vault, "Source.md", raw, 1)
	if err != nil || got.Path != "folder/[.md" {
		t.Fatalf("resolve = %+v, err = %v", got, err)
	}
}

func TestMarkdownInlineTailsRequireBalancedRawDestinations(t *testing.T) {
	const body = "[](old`(#`) [kept](c.md)"
	links := linkparse.ParseStrict(body).Links
	if len(links) != 1 || links[0].RawLink() != "[kept](c.md)" {
		t.Fatalf("links = %+v", links)
	}
}

func TestMovePreservesLinksAroundMarkdownInlineTail(t *testing.T) {
	for _, tt := range []struct {
		name, raw, rewritten, suffix, moveFrom string
		otherEdges                             []string
	}{
		{"suffix-code", "[a](a.md#`literal)", "[a](/different/renamed.md#%60literal)", " `[[b]]` [kept](c.md)", "a.md", []string{"[kept](c.md)"}},
		{"suffix-wikilink-and-tag", "[a](a.md#`literal)", "[a](/different/renamed.md#%60literal)", " #tag [[b]] [kept](c.md)", "a.md", []string{"#tag", "[[b]]", "[kept](c.md)"}},
		{"title-wikilink-same-note", `[a](a.md "title [[a]]")`, `[a](/different/renamed.md "title [[a]]")`, " [[b]]", "a.md", []string{"[[b]]"}},
		{"title-wikilink-other-note", `[a](a.md "title [[b]]")`, `[a](a.md "title [[b]]")`, "", "b.md", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			vault := newStrictMoveVault(t, map[string]string{"Source.md": tt.raw + tt.suffix, "a.md": "", "b.md": "", "c.md": ""})
			checkEdges := func(raw string) {
				t.Helper()
				want := append([]string{raw}, tt.otherEdges...)
				if got := queryEdges(t, dbPath(vault), "Source.md"); len(got) != len(want) {
					t.Fatalf("edges = %+v, want exactly %v", got, want)
				}
				assertEdgeRawLinks(t, vault, "Source.md", want)
			}
			checkEdges(tt.raw)
			const moved = "different/renamed.md"
			if _, err := runMutationMove(t, vault, MoveOptions{From: tt.moveFrom, To: moved}); err != nil {
				t.Fatal(err)
			}
			if got := readVaultFile(t, vault, "Source.md"); got != tt.rewritten+tt.suffix {
				t.Fatalf("body = %q, want %q", got, tt.rewritten+tt.suffix)
			}
			checkEdges(tt.rewritten)
			if _, err := BuildFull(vault); err != nil {
				t.Fatal(err)
			}
			checkEdges(tt.rewritten)
		})
	}
}

func TestMarkdownRejectsMalformedParenthesizedTitles(t *testing.T) {
	for _, body := range []string{
		"[nested](old.md (title (draft)))",
		"[nested](Project Notes.md (title (draft)))",
		"[unclosed](Project Notes.md (title)",
		"[unclosed](old.md (title)",
		"[unclosed](old.md (title \r\ncontinued))",
		"[masked](old.md (title `(`))",
	} {
		if links := linkparse.ParseStrict(body).Links; len(links) != 0 {
			t.Errorf("parsed %q as %+v", body, links)
		}
	}
}
