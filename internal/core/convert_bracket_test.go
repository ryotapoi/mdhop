package core

import (
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func TestConvertBracketDisplay(t *testing.T) {
	for _, tt := range []struct{ wiki, markdown string }{
		{`[[Target|a]b]]`, `[a\]b](Target.md)`},
		{`[[Target|a[b]]`, `[a\[b](Target.md)`},
		{`[[Target|a\]b]]`, `[a\]b](Target.md)`},
		{`[[Target|a\\]b]]`, `[a\\\]b](Target.md)`},
		{`[[Target|a\\\]b]]`, `[a\\\]b](Target.md)`},
		{`[[Target|a\]]`, `[a\\](Target.md)`},
		{`[[#H|a]b]]`, `[a\]b](#H)`},
		{`[[A[B]]`, `[A\[B](A%5BB.md)`},
	} {
		t.Run(tt.wiki, func(t *testing.T) {
			got := convertWikilinkToMarkdown(tt.wiki, "", nil, false)
			if got != tt.markdown {
				t.Fatalf("conversion = %q, want %q", got, tt.markdown)
			}
			links := conversionOccurrences(got, "wikilink")
			if len(links) != 1 || links[0].RawLink() != got {
				t.Fatalf("reparsed links = %+v", links)
			}
			wantTarget := "Target.md"
			if tt.wiki == `[[#H|a]b]]` {
				wantTarget = ""
			} else if tt.wiki == `[[A[B]]` {
				wantTarget = "A[B.md"
			}
			if links[0].Target() != wantTarget {
				t.Fatalf("target = %q, want %q", links[0].Target(), wantTarget)
			}
		})
	}
}

func TestConvertBracketThenBuild(t *testing.T) {
	vault := t.TempDir()
	writeInterpretationFiles(t, vault, map[string]string{"Source.md": "[[Target|a]b]]\n![[Target|a[b]]\n| col |\n| --- |\n| [[Target\\|a]b]] |\n[[#H\\|a]b]]\n\n[literal\\] [[Target|a]b]]\n[literal\\] [[#H|a]b]]\n", "Target.md": "target"})
	const want = "[a\\]b](/Target.md)\n![a\\[b](/Target.md)\n| col |\n| --- |\n| [a\\]b](/Target.md) |\n[a\\]b](#H)\n\n[literal\\] [a\\]b](/Target.md)\n[literal\\] [a\\]b](#H)\n"
	convert := func(format, want string) {
		t.Helper()
		if _, err := Convert(vault, ConvertOptions{ToFormat: format}); err != nil {
			t.Fatal(err)
		}
		if got := readVaultFile(t, vault, "Source.md"); want != "" && got != want {
			t.Fatalf("content = %q, want %q", got, want)
		}
	}
	convert("markdown", want)
	buildStrictVault(t, vault)
	for _, line := range []int{1, 5, 8} {
		if got, err := ResolveAtLine(vault, "Source.md", `[a\]b](/Target.md)`, line); err != nil || got.Path != "Target.md" {
			t.Fatalf("resolve line %d = %+v, %v", line, got, err)
		}
	}
	convert("wikilink", "")
	convert("markdown", want)
	if _, err := runMutationMove(t, vault, MoveOptions{From: "Target.md", To: "Renamed.md"}); err != nil {
		t.Fatal(err)
	}
	if got := readVaultFile(t, vault, "Source.md"); got != strings.ReplaceAll(want, "/Target.md", "/Renamed.md") {
		t.Fatalf("content after move = %q", got)
	}
}

func TestMarkdownBracketBoundaries(t *testing.T) {
	for _, tt := range []struct {
		content string
		want    []string
	}{
		{`[a\]b](Target.md)`, []string{`[a\]b](Target.md)`}},
		{`[a\\]b](Target.md) [later](Later.md)`, []string{`[later](Later.md)`}},
		{`[a\\\]b](Target.md)`, []string{`[a\\\]b](Target.md)`}},
		{`[a\[b](Target.md)`, []string{`[a\[b](Target.md)`}},
		{`[a[b]c](Target.md)`, []string{`[a[b]c](Target.md)`}},
		{"[a `]` b](Target.md)", []string{"[a `]` b](Target.md)"}},
		{"[guide]: Target.md\n[a\\]b][guide] [later](Later.md)", []string{`[later](Later.md)`}},
		{"[guide]: Target.md\n[a\\[b\nend][guide] [later](Later.md)", []string{`[later](Later.md)`}},
		{"[guide]: Target.md\n[a\n\\]b][guide] [later](Later.md)", []string{`[later](Later.md)`}},
	} {
		t.Run(tt.content, func(t *testing.T) {
			got := linkparse.ParseStrict(tt.content).Links
			if len(got) != len(tt.want) {
				t.Fatalf("links = %+v, want %v", got, tt.want)
			}
			for i, raw := range tt.want {
				if got[i].RawLink() != raw {
					t.Fatalf("link = %+v, want %q", got[i], raw)
				}
			}
		})
	}
	for _, tt := range []struct {
		content string
		count   int
	}{
		{`\[a\]b](#H)`, 0}, {`\\[a\]b](#H)`, 1},
	} {
		if got := conversionOccurrences(tt.content, "wikilink"); len(got) != tt.count {
			t.Fatalf("self links %q = %+v", tt.content, got)
		}
	}
}

func TestMarkdownUnmatchedBracketKeepsLaterLink(t *testing.T) {
	for _, content := range []string{
		`[literal\] [later](Target.md)`,
		`[literal\] [a\]b](Target.md)`,
	} {
		got := linkparse.ParseStrict(content).Links
		if len(got) != 1 || got[0].Target() != "Target.md" {
			t.Fatalf("links %q = %+v", content, got)
		}
		link := got[0]
		rewrite := rewriteEntry{
			rawLink: link.RawLink(), wikiSyntax: link.WikiSyntax(), newRawLink: rewriteRawLink(link.RawLink(), link.WikiSyntax(), link.LinkType(), "Moved.md", linkmodel.WikilinkStrict, nil, false),
			linkType: link.LinkType(), lineStart: link.LineStart(),
		}
		rewritten, err := rewriteContentCandidate([]byte(content), []rewriteEntry{rewrite}, linkmodel.WikilinkStrict)
		want := strings.Replace(content, "(Target.md)", "(/Moved.md)", 1)
		if err != nil || string(rewritten.content) != want {
			t.Fatalf("rewrite %q = %q, %v; want %q", content, rewritten.content, err, want)
		}
	}
	if got := conversionOccurrences(`[literal\] [a\]b](#H)`, "wikilink"); len(got) != 1 {
		t.Fatalf("self links = %+v", got)
	}
	for _, content := range []string{
		"[literal\\] [later](Target.md)\nend][id]\n[id]: Target.md",
		"[literal\\] [later](Target.md)][id]\n[id]: Target.md",
	} {
		if got := linkparse.ParseStrict(content).Links; len(got) != 0 {
			t.Fatalf("unsupported reference = %+v", got)
		}
	}
}
