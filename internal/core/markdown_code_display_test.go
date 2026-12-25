package core

import (
	"errors"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func TestMarkdownCodeDisplayRaw(t *testing.T) {
	for _, tt := range []struct {
		raw, definition string
		typ             linkmodel.LinkType
	}{
		{"[読む `](fake)`](B.md#Heading)", "", linkmodel.Markdown},
		{"[読む `](fake)`][guide]", "[guide]: B.md#Heading\n", linkmodel.MarkdownReference},
		{"[読む `code`][]", "[読む `code`]: B.md#Heading\n", linkmodel.MarkdownReference},
		{"[読む `code`]", "[読む `code`]: B.md#Heading\n", linkmodel.MarkdownReference},
	} {
		t.Run(tt.raw, func(t *testing.T) {
			content := tt.definition + "前 ` [ignored](D.md) ` " + tt.raw + " [other](C.md)\n~~~\n[ignored](D.md)\n~~~\n"
			links := linkparse.ParseStrict(content).Links
			line := 1
			if tt.definition != "" {
				line = 2
			}
			if len(links) != 2 || links[0].RawLink() != tt.raw || links[0].LinkType().String() != tt.typ.String() || links[0].Target() != "B.md" || links[0].Subpath() != "#Heading" || links[0].LineStart() != line || links[0].LineEnd() != line || links[1].RawLink() != "[other](C.md)" {
				t.Fatalf("links=%+v", links)
			}
		})
	}
}

func TestMarkdownCodeDisplayParts(t *testing.T) {
	raw := "[読む `](fake)`]( ./B.md#Heading )"
	text, url := extractMarkdownParts(raw)
	if text != "読む `](fake)`" || url != "./B.md#Heading" {
		t.Fatalf("parts=(%q,%q)", text, url)
	}
	parts, ok := parseRelativeLink(raw, "", linkmodel.Markdown, linkmodel.WikilinkStrict, false)
	if !ok || parts.prefix != "[読む `](fake)`]( " || parts.target != "./B.md" || parts.suffix != "#Heading )" {
		t.Fatalf("relative=%+v ok=%v", parts, ok)
	}
	if got := rewriteRawLink(raw, "", linkmodel.Markdown, "C.md", linkmodel.WikilinkStrict, nil, false); got != "[読む `](fake)`](/C.md#Heading)" {
		t.Fatalf("rewrite=%q", got)
	}
}

func TestMarkdownCodeDisplayMoveAndResolve(t *testing.T) {
	raw := "[読む `](fake)`](B.md#Heading)"
	protected := "`[ignored](B.md)`\n~~~\n[ignored](B.md)\n~~~\n"
	content := "# A\n前 " + raw + " [other `code`](B.md)\n" + protected
	v := newStrictMoveVault(t, map[string]string{"A.md": content, "B.md": "# Heading\n"})
	r, err := ResolveAtLine(v, "A.md", raw, 2)
	if err != nil || r.Path != "B.md" || r.Subpath != "#Heading" {
		t.Fatalf("resolve=%+v err=%v", r, err)
	}
	if _, err := ResolveAtLine(v, "A.md", raw, 1); !errors.Is(err, ErrLinkNotFound) {
		t.Fatalf("wrong line=%v", err)
	}
	if _, err := runMutationMove(t, v, MoveOptions{From: "B.md", To: "C.md"}); err != nil {
		t.Fatal(err)
	}
	wantRaw := "[読む `](fake)`](/C.md#Heading)"
	want := "# A\n前 " + wantRaw + " [other `code`](/C.md)\n" + protected
	if got := readVaultFile(t, v, "A.md"); got != want {
		t.Fatalf("body=%q want=%q", got, want)
	}
	edges := queryEdges(t, v, "A.md")
	if len(edges) != 2 {
		t.Fatalf("edges=%+v", edges)
	}
	for _, raw := range []string{wantRaw, "[other `code`](/C.md)"} {
		r, err := ResolveAtLine(v, "A.md", raw, 2)
		if err != nil || r.Path != "C.md" {
			t.Fatalf("moved resolve=%+v err=%v", r, err)
		}
	}
	if _, err := runMutationMove(t, v, MoveOptions{From: "A.md", To: "sub/A.md"}); err != nil {
		t.Fatal(err)
	}
	if got := readVaultFile(t, v, "sub/A.md"); got != want {
		t.Fatalf("source moved body=%q", got)
	}
}
