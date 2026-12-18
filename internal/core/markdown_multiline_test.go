package core

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/linkmodel"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

func TestParagraphInlineCodeLinks(t *testing.T) {
	type indexedLink struct {
		line int
		raw  string
		kind linkmodel.LinkType
	}
	tests := []struct {
		name, body string
		want       []indexedLink
	}{
		{"closed across lines", "前 ``[[Hidden]] #hidden\r\n` [hidden](Hidden.md) #hidden\r\n[[Hidden]]`` [[Shown]] [shown](Shown.md) #shown", []indexedLink{
			{line: 3, raw: "[[Shown]]", kind: linkmodel.Wikilink},
			{line: 3, raw: "[shown](Shown.md)", kind: linkmodel.Markdown},
			{line: 3, raw: "#shown", kind: linkmodel.Tag},
		}},
		{"unmatched with a shorter span", "前 `` [[Shown]]\n`[[Hidden]]\n#hidden` #shown", []indexedLink{
			{line: 1, raw: "[[Shown]]", kind: linkmodel.Wikilink},
			{line: 3, raw: "#shown", kind: linkmodel.Tag},
		}},
		{"destination owns backtick", "[dest](Dest.md#H`) [[Shown]]\n`[[Hidden]]\n#hidden` #shown", []indexedLink{
			{line: 1, raw: "[[Shown]]", kind: linkmodel.Wikilink},
			{line: 1, raw: "[dest](Dest.md#H`)", kind: linkmodel.Markdown},
			{line: 3, raw: "#shown", kind: linkmodel.Tag},
		}},
		{"title owns backtick", "[dest](Dest.md \"` [[Hidden]] #hidden\") [[Shown]]\n`[[Hidden]]\n#hidden` #shown", []indexedLink{
			{line: 1, raw: "[[Shown]]", kind: linkmodel.Wikilink},
			{line: 1, raw: "[dest](Dest.md \"` [[Hidden]] #hidden\")", kind: linkmodel.Markdown},
			{line: 3, raw: "#shown", kind: linkmodel.Tag},
		}},
		{"URI autolink owns backtick", "<https://example.org/a`>\n`[[Hidden]] #hidden` [[Shown]] #shown", []indexedLink{
			{line: 2, raw: "[[Shown]]", kind: linkmodel.Wikilink},
			{line: 2, raw: "#shown", kind: linkmodel.Tag},
		}},
		{"earlier code owns URI backtick", "前 `[[Hidden]]\n<https://example.org/a`> [[Shown]]", []indexedLink{
			{line: 2, raw: "[[Shown]]", kind: linkmodel.Wikilink},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []indexedLink
			for _, link := range linkparse.ParseStrict(tt.body).Links {
				got = append(got, indexedLink{link.LineStart(), link.RawLink(), link.LinkType()})
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("links = %+v, want %+v", got, tt.want)
			}
		})
	}
	for _, boundary := range []string{"\n\n", "\n~~~\n[[Hidden]]\n~~~\n", "\n[id]: B.md\n"} {
		body := "前 ` [[First]]" + boundary + "` [[Second]]"
		links := linkparse.ParseStrict(body).Links
		if len(links) != 2 || links[0].RawLink() != "[[First]]" || links[1].RawLink() != "[[Second]]" {
			t.Errorf("boundary %q: links = %+v", boundary, links)
		}
	}
}

func TestMarkdownMultilineOccurrences(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
		t.Run(newline, func(t *testing.T) {
			inline := "[長い `code [x]` 説明" + newline + "続き](B.md#H)"
			full := "[display" + newline + "continued][long" + newline + "label]"
			collapsed := "[long" + newline + "label][]"
			shortcut := "[long" + newline + "label]"
			content := strings.Join([]string{"[long label]: B.md", inline, full, collapsed, shortcut}, newline)
			links := linkparse.ParseStrict(content).Links
			if len(links) != 4 {
				t.Fatalf("links: %+v", links)
			}
			for i, raw := range []string{inline, full, collapsed, shortcut} {
				lo := links[i]
				start, end := 2, 3
				if i == 1 {
					start, end = 4, 6
				}
				if i == 2 {
					start, end = 7, 8
				}
				if i == 3 {
					start, end = 9, 10
				}
				if lo.RawLink() != raw || lo.Target() != "B.md" || lo.LineStart() != start || lo.LineEnd() != end {
					t.Fatalf("link %d: %+v", i, lo)
				}
				if i == 0 && lo.Subpath() != "#H" {
					t.Fatal(lo)
				}
			}
		})
	}
}

func TestQuotedMultilineReferenceOccurrences(t *testing.T) {
	for _, tc := range []struct {
		name, usage, raw, label string
		start, end              int
	}{
		{"shortcut", "> [alpha\n> beta]", "[alpha\n> beta]", "alpha beta", 1, 2},
		{"collapsed", " > [alpha\n  >\tbeta][]", "[alpha\n  >\tbeta][]", "alpha beta", 1, 2},
		{"quote inside a list continuation", "- intro\n  > [alpha\n    > beta]", "[alpha\n    > beta]", "alpha beta", 2, 3},
		{"quote inside an ordered list with tabs", "100. intro\n     > [alpha\n\t > beta]", "[alpha\n\t > beta]", "alpha beta", 2, 3},
		{"list inside a quote", "> - [alpha\n>   beta]", "[alpha\n>   beta]", "alpha beta", 1, 2},
		{"list marker before opening quote", "- > [alpha\n  > beta]", "[alpha\n  > beta]", "alpha beta", 1, 2},
		{"full", "> [display\n> text][alpha\n> beta\n> gamma]", "[display\n> text][alpha\n> beta\n> gamma]", "alpha beta gamma", 1, 4},
		{"full with single-line label", "> [display\n> text][alpha beta]", "[display\n> text][alpha beta]", "alpha beta", 1, 2},
		{"literal greater-than", "> [alpha >\n> beta]", "[alpha >\n> beta]", "alpha > beta", 1, 2},
		{"unquoted multiline", "[alpha\nbeta]", "[alpha\nbeta]", "alpha beta", 1, 2},
		{"unquoted literal line prefix", "[alpha\n    > beta]", "[alpha\n    > beta]", "alpha > beta", 1, 2},
		{"quoted single-line", "> [alpha beta]", "[alpha beta]", "alpha beta", 1, 1},
		{"lazy", "> [alpha\nbeta]", "[alpha\nbeta]", "alpha beta", 1, 2},
		{"leading tab leaves a literal prefix", "> [alpha\n\t> beta]", "[alpha\n\t> beta]", "alpha > beta", 1, 2},
		{"partially lazy", "> [alpha\n> beta\ngamma]", "", "alpha beta gamma", 0, 0},
		{"full label starts on a lazy line", "> [display\ntext][alpha\n> beta]", "", "alpha beta", 0, 0},
		{"nested", "> > [alpha\n> > beta]", "", "alpha beta", 0, 0},
		{"nested existing match", "> > [alpha\n> > beta]", "[alpha\n> > beta]", "alpha > > beta", 1, 2},
		{"nested lazy", "> - > intro\n> [alpha\n> beta]", "", "alpha beta", 0, 0},
	} {
		for _, newline := range []string{"\n", "\r\n"} {
			t.Run(tc.name+newline, func(t *testing.T) {
				use := strings.ReplaceAll(tc.usage, "\n", newline)
				raw := strings.ReplaceAll(tc.raw, "\n", newline)
				body := use + newline + newline + "[" + tc.label + "]: Target.md" + newline
				links := linkparse.ParseStrict(body).Links
				if raw == "" {
					if len(links) != 0 {
						t.Fatalf("links = %+v, want none", links)
					}
					return
				}
				if len(links) != 1 {
					t.Fatalf("links = %+v, want one reference", links)
				}
				got := links[0]
				if got.LinkType().String() != "markdown_reference" || got.Target() != "Target.md" || got.RawLink() != raw ||
					got.LineStart() != tc.start || got.LineEnd() != tc.end {
					t.Fatalf("link = %+v, want markdown reference %q to Target.md on lines %d–%d", got, raw, tc.start, tc.end)
				}
			})
		}
	}
}

func TestQuotedMultilineReferenceMove(t *testing.T) {
	const source = "Source.md"
	const raw = "[alpha\n> beta]"
	const prefix = "> " + raw + "\n\n[alpha beta]: "
	const target = "Target.md"
	const moved = "Renamed.md"
	for _, tc := range []struct {
		name, title string
	}{
		{"guard", ""},
		{"rewrite", " (title)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initial := prefix + target + tc.title + "\n"
			vault := referenceVault(t, map[string]string{source: initial, target: ""})
			check := func(path string) {
				t.Helper()
				edges := queryEdges(t, vault, source)
				if len(edges) != 1 || edges[0].targetType != linkmodel.NodeTypeNote || edges[0].linkType.String() != "markdown_reference" ||
					edges[0].rawLink != raw || edges[0].lineStart != 1 || edges[0].lineEnd != 2 {
					t.Fatalf("indexed edges = %+v, want one note reference %q on lines 1–2", edges, raw)
				}
				if got, err := ResolveAtLine(vault, source, raw, 1); err != nil || got.Path != path {
					t.Fatalf("start-line resolve = %+v, %v, want %s", got, err, path)
				}
				backlinks, err := Query(vault, EntrySpec{File: path}, QueryOptions{
					Relations: []string{FieldQueryBacklinks}, IncludeSnippet: new(0),
				})
				if err != nil || len(backlinks.Backlinks.Value()) != 1 {
					t.Fatalf("reference backlinks = %+v, %v", backlinks, err)
				}
				snippets := backlinks.Backlinks.Value()[0].Snippet.Value()
				if len(snippets) != 1 || snippets[0].LineStart != 1 || snippets[0].LineEnd != 2 {
					t.Fatalf("reference snippets = %+v, want one snippet on lines 1–2", snippets)
				}
				if _, err := ResolveAtLine(vault, source, raw, 2); !errors.Is(err, ErrLinkNotFound) {
					t.Fatalf("end-line resolve = %v, want link not found", err)
				}
			}
			check(target)
			result, err := runMutationMove(t, vault, MoveOptions{From: target, To: moved})
			if tc.title == "" {
				if err == nil {
					t.Fatalf("move = %+v, want rejection", result)
				}
				if got := readVaultFile(t, vault, source); got != initial {
					t.Fatalf("source = %q, want %q", got, initial)
				}
				if _, err := os.Stat(filepath.Join(vault, target)); err != nil {
					t.Fatal(err)
				}
				check(target)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := prefix + "/" + moved + tc.title + "\n"
			if got := readVaultFile(t, vault, source); got != want {
				t.Fatalf("source = %q, want %q", got, want)
			}
			check(moved)
		})
	}
}

func TestMarkdownRecoveryAndParagraphBoundaries(t *testing.T) {
	for _, prose := range []string{"[ unfinished ", "[ unfinished\n", "[bad](unclosed ", "[bad](unclosed\n"} {
		content := "[id]: B.md\n" + prose + "[inline](B.md) [text][id] [id][] [id]"
		var raws []string
		for _, lo := range linkparse.ParseStrict(content).Links {
			raws = append(raws, lo.RawLink())
		}
		if want := []string{"[inline](B.md)", "[text][id]", "[id][]", "[id]"}; !reflect.DeepEqual(raws, want) {
			t.Fatalf("%q: %v", prose, raws)
		}
	}
	for _, boundary := range []string{"\n\n", "\n```\ncode\n```\n", "\n[id]: B.md\n"} {
		if links := linkparse.ParseStrict("[start" + boundary + "end](B.md)").Links; len(links) != 0 {
			t.Fatalf("boundary %q: %+v", boundary, links)
		}
	}
	for _, content := range []string{"`[not](B.md)`\n~~~\n[not\nlink](B.md)\n~~~", "[text](B.md\n)", "[known]: B.md\n[known\n][missing]", "[id]: B.md\n[outer\n[inner]][id] [es\\caped\nlabel][id]"} {
		if links := linkparse.ParseStrict(content).Links; len(links) != 0 {
			t.Fatalf("unsupported %q: %+v", content, links)
		}
	}
	text := strings.Repeat("[", 20000) + " [valid\ncontinued](B.md)"
	if links := linkparse.ParseStrict(text).Links; len(links) != 1 || links[0].RawLink() != "[valid\ncontinued](B.md)" {
		t.Fatalf("long unmatched: %+v", links)
	}
	long := "[" + strings.Repeat("long display\n", 2000) + "end](B.md)"
	if links := linkparse.ParseStrict(long).Links; len(links) != 1 || links[0].RawLink() != long || links[0].LineEnd() != 2001 {
		t.Fatalf("long multiline: %d occurrences", len(links))
	}

}

func TestMultilineMoveResolveAndRebuild(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
		t.Run(newline, func(t *testing.T) {
			vault := t.TempDir()
			raw := "[long `code`" + newline + "[[B]] continued](B.md#H)"
			second := "[other" + newline + "label](B.md)"
			content := raw + " " + second + newline + "`[untouched](B.md)`" + newline
			writeInterpretationFiles(t, vault, map[string]string{"Source.md": content, "B.md": "# H"})
			buildStrictVault(t, vault)
			got, err := ResolveAtLine(vault, "Source.md", raw, 1)
			if err != nil || got.Path != "B.md" || got.Subpath != "#H" {
				t.Fatalf("resolve: %+v %v", got, err)
			}
			if _, err := ResolveAtLine(vault, "Source.md", raw, 2); !errors.Is(err, ErrLinkNotFound) {
				t.Fatal(err)
			}
			if _, err := runMutationMove(t, vault, MoveOptions{From: "B.md", To: "C.md"}); err != nil {
				t.Fatal(err)
			}
			want := "[long `code`" + newline + "[[C]] continued](/C.md#H) [other" + newline + "label](/C.md)" + newline + "`[untouched](B.md)`" + newline
			if actual := readVaultFile(t, vault, "Source.md"); actual != want {
				t.Fatalf("content %q, want %q", actual, want)
			}
			incremental := indexSnapshot(t, vault)
			if _, err := BuildFull(vault); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(incremental, indexSnapshot(t, vault)) {
				t.Fatal("incremental index differs from full build")
			}
			if err := os.WriteFile(filepath.Join(vault, "Source.md"), []byte("\n"+want), 0644); err != nil {
				t.Fatal(err)
			}
			if _, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{"Source.md"}}); err != nil {
				t.Fatal(err)
			}
			updatedRaw := "[long `code`" + newline + "[[C]] continued](/C.md#H)"
			if _, err := ResolveAtLine(vault, "Source.md", updatedRaw, 1); !errors.Is(err, ErrLinkNotFound) {
				t.Fatal(err)
			}
			if got, err := ResolveAtLine(vault, "Source.md", updatedRaw, 2); err != nil || got.Path != "C.md" {
				t.Fatalf("updated resolve %+v %v", got, err)
			}
		})
	}
}

func TestMultilineReferenceMutationGuard(t *testing.T) {
	vault := referenceVault(t, map[string]string{"Source.md": "[long\nlabel][guide]\n[guide]: B.md", "B.md": ""})
	raw := "[long\nlabel][guide]"
	if got, err := ResolveAtLine(vault, "Source.md", raw, 1); err != nil || got.Path != "B.md" {
		t.Fatalf("reference resolve %+v %v", got, err)
	}
	testutil.AssertVaultUntouched(t, vault, dbPath(vault), func() {
		if _, err := runMutationMove(t, vault, MoveOptions{From: "B.md", To: "C.md"}); err == nil {
			t.Fatal("reference move succeeded")
		}
	})
}

func TestMultilineConvertPreservesUnrepresentableDisplay(t *testing.T) {
	vault := t.TempDir()
	content := "[long `code`\nlabel](B.md) [long\nself](#H) [single `code`](#H)\n"
	writeInterpretationFiles(t, vault, map[string]string{"Source.md": content, "B.md": ""})
	if _, err := Convert(vault, ConvertOptions{ToFormat: "wikilink"}); err != nil {
		t.Fatal(err)
	}
	want := "[long `code`\nlabel](B.md) [long\nself](#H) [[#H|single `code`]]\n"
	if got := readVaultFile(t, vault, "Source.md"); got != want {
		t.Fatalf("converted %q", got)
	}
	buildVault(t, vault)
	if got, err := ResolveAtLine(vault, "Source.md", "[long `code`\nlabel](B.md)", 1); err != nil || got.Path != "B.md" {
		t.Fatalf("convert/build %+v %v", got, err)
	}
}

func TestMultilineMovePreservesBodyBoundaries(t *testing.T) {
	for _, prefix := range []struct{ name, text string }{
		{"blank", "[unfinished\n\n"},
		{"fence", "[unfinished\n```\n[ignored](B.md)\n```\n"},
		{"definition", "[unfinished\n[unused]: Other.md\n"},
		{"frontmatter", "---\ntitle: '[unfinished'\n---\n"},
	} {
		for _, newline := range []string{"\n", "\r\n"} {
			t.Run(prefix.name+newline, func(t *testing.T) {
				vault := t.TempDir()
				raw := "[long\nlabel](B.md)"
				content := strings.ReplaceAll(prefix.text+raw+"\n]\n", "\n", newline)
				raw = strings.ReplaceAll(raw, "\n", newline)
				writeInterpretationFiles(t, vault, map[string]string{"Source.md": content, "B.md": ""})
				buildStrictVault(t, vault)
				line := 1 + strings.Count(prefix.text, "\n")
				if got, err := ResolveAtLine(vault, "Source.md", raw, line); err != nil || got.Path != "B.md" {
					t.Fatalf("before move: %+v %v", got, err)
				}
				if _, err := runMutationMove(t, vault, MoveOptions{From: "B.md", To: "C.md"}); err != nil {
					t.Fatal(err)
				}
				newRaw := strings.ReplaceAll(raw, "(B.md)", "(/C.md)")
				want := strings.Replace(content, raw, newRaw, 1)
				if got := readVaultFile(t, vault, "Source.md"); got != want {
					t.Fatalf("source %q, want %q", got, want)
				}
				if got, err := ResolveAtLine(vault, "Source.md", newRaw, line); err != nil || got.Path != "C.md" {
					t.Fatalf("after move: %+v %v", got, err)
				}
				incremental := indexSnapshot(t, vault)
				if _, err := BuildFull(vault); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(incremental, indexSnapshot(t, vault)) {
					t.Fatal("move index differs from full build")
				}
			})
		}
	}
}
