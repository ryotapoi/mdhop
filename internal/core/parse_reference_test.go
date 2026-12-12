package core

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func TestMarkdownOpeningBracketEscapes(t *testing.T) {
	for _, form := range []struct {
		name, raw string
		typ       linkmodel.LinkType
		counts    []int
	}{
		{"inline", "[guide](B.md)", linkmodel.Markdown, []int{0, 1, 2, 3}},
		{"full", "[text][guide]", linkmodel.MarkdownReference, []int{1, 2}},
		{"collapsed", "[guide][]", linkmodel.MarkdownReference, []int{1, 2}},
		{"shortcut", "[guide]", linkmodel.MarkdownReference, []int{0, 1, 2, 3}},
	} {
		for _, count := range form.counts {
			t.Run(fmt.Sprintf("%s/%d", form.name, count), func(t *testing.T) {
				content := "[guide]: B.md\n" + strings.Repeat(`\`, count) + form.raw + " [later](C.md)"
				want := []string{form.raw, "[later](C.md)"}
				if count%2 == 1 {
					want = []string{"[later](C.md)"}
					if form.name == "full" {
						// The literal opening bracket leaves a standalone shortcut.
						want = []string{"[guide]", "[later](C.md)"}
					}
				}
				links := linkparse.ParseStrict(content).Links
				if len(links) != len(want) {
					t.Fatalf("links = %+v, want raw links %v", links, want)
				}
				for i, raw := range want {
					target, typ := "B.md", form.typ
					if raw == "[later](C.md)" {
						target, typ = "C.md", linkmodel.Markdown
					}
					got := links[i]
					if got.RawLink() != raw || got.Target() != target || got.LinkType().String() != typ.String() || got.LineStart() != 2 || got.LineEnd() != 2 {
						t.Fatalf("link %d = %+v, want %q / %q / %s on line 2", i, got, raw, target, typ)
					}
				}
			})
		}
	}
	for _, content := range []string{
		"[guide]: B.md\n`\\\\[guide] \\\\[text](B.md)`\n~~~\n\\\\[guide] \\\\[text](B.md)\n~~~",
		"[guide]: B.md\n\\\\[nested[guide]][guide] \\\\[gu\\ide]",
	} {
		if links := linkparse.ParseStrict(content).Links; len(links) != 0 {
			t.Fatalf("unsupported or code syntax produced links: %+v", links)
		}
	}
	content := "\\[literal\n[normal](B.md) [guide] ]\n[guide]: B.md"
	if links := linkparse.ParseStrict(content).Links; len(links) != 2 || links[0].RawLink() != "[normal](B.md)" || links[1].RawLink() != "[guide]" || links[0].LineStart() != 2 || links[1].LineStart() != 2 {
		t.Fatalf("escaped bracket started a multiline reference: %+v", links)
	}
}

func TestMarkdownReferenceLineEndings(t *testing.T) {
	for _, ending := range []struct{ name, value string }{{"LF", "\n"}, {"CRLF", "\r\n"}} {
		for _, destination := range []string{"B.md", "<B.md>"} {
			t.Run(ending.name+"/"+destination, func(t *testing.T) {
				content := strings.Join([]string{"# Note", "", "[guide]: " + destination, "", "[guide]", "", "[guide]", ""}, ending.value)
				links := linkparse.ParseStrict(content).Links
				if len(links) != 2 {
					t.Fatalf("links = %+v, want two reference uses", links)
				}
				for i, line := range []int{5, 7} {
					got := links[i]
					if got.Target() != "B.md" || got.ReferenceTarget() != "B.md" || got.RawLink() != "[guide]" || got.LinkType().String() != "markdown_reference" || got.LineStart() != line || got.LineEnd() != line {
						t.Fatalf("link %d = %+v, want reference to B.md on line %d", i, got, line)
					}
				}
			})
		}
	}
}

func TestParseMarkdownReferences(t *testing.T) {
	tests := []struct {
		name, content string
		raw, targets  []string
	}{
		{"forms and later definition", "[Read][guide] [guide][] [guide] ![image][guide]\n[guide]: B.md", []string{"[Read][guide]", "[guide][]", "[guide]", "[image][guide]"}, []string{"B.md", "B.md", "B.md", "B.md"}},
		{"normalization and first valid definition", "   [ Ä  Guide ]: <folder/B.md#Heading> \"title\"\n[ä guide]: C.md\n[text][ä\tguide]", []string{"[text][ä\tguide]"}, []string{"folder/B.md"}},
		{"balanced parentheses and titles", "[a]: B(test).md 'title'\n[b]: C.md (title)\n[a] [b]", []string{"[a]", "[b]"}, []string{"B(test).md", "C.md"}},
		{"undefined full is not shortcut", "[known]: B.md\n[known][missing] [missing][known] [missing][]", []string{"[missing][known]"}, []string{"B.md"}},
		{"unused external and self definitions", "[unused]: B.md\n[url]: https://example.com\n[self]: #Heading\n[missing] [url] [self]", nil, nil},
		{"code and frontmatter", "---\nref: '[guide]'\n---\n[guide]: B.md\n`[guide]`\n~~~\n[guide]\n~~~\n[guide]", []string{"[guide]"}, []string{"B.md"}},
		{"parenthesized titles", `[a]: old(1).md (escaped \(title\) [[skip]])` + "\n[b]: Meeting (2024)\n[a] [b]", []string{"[a]", "[b]"}, []string{"old(1).md", "Meeting"}},
		{"invalid parenthesized titles", "[a]: old.md (title (draft))\n[b]: Meeting (2024\n[a] [b]", nil, nil},
		{"invalid definitions", "[guide]: B.md junk\n[x]: <C.md>junk\n[guide] [x]", nil, nil},
		{"multiline labels", "[id]: B.md\n[text\n][id] [text][\nid]", []string{"[text\n][id]", "[text][\nid]"}, []string{"B.md", "B.md"}},
		{"nested multiline label is not partial shortcut", "[id]: B.md\n[text\n[inner]][id]", nil, nil},
		{"three-line nested reference is not partial shortcut", "[text\n[id]\n][id]\n[id]: B.md\n", nil, nil},
		{"nested syntax is not partial shortcut", "[id]: B.md\n[outer [inner]][id] [text][nested[id]]", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pr := linkparse.ParseStrict(tt.content)
			var raw, targets []string
			for _, l := range pr.Links {
				if l.LinkType().String() != "markdown_reference" {
					t.Fatalf("unexpected link: %+v", l)
				}
				raw = append(raw, l.RawLink())
				targets = append(targets, l.Target())
				if l.ReferenceTarget() == "" {
					t.Fatal("missing definition destination")
				}
			}
			if !reflect.DeepEqual(raw, tt.raw) || !reflect.DeepEqual(targets, tt.targets) {
				t.Fatalf("raw=%v targets=%v, want %v %v", raw, targets, tt.raw, tt.targets)
			}
		})
	}
}

func TestMarkdownReferenceMixedSpansAndTags(t *testing.T) {
	pr := linkparse.ParseStrict("[guide]: B.md#Heading \"#notTag\"\n[#notTag][guide] [normal](C.md) [[D]] [guide][] #real")
	var raw []string
	for _, l := range pr.Links {
		raw = append(raw, l.RawLink())
		if l.LineStart() != 2 || l.LineEnd() != 2 {
			t.Fatalf("wrong occurrence line: %+v", l)
		}
	}
	want := []string{"[[D]]", "[#notTag][guide]", "[normal](C.md)", "[guide][]", "#real"}
	if !reflect.DeepEqual(raw, want) {
		t.Fatalf("raw = %v, want %v", raw, want)
	}
}

func TestMarkdownReferenceUnmatchedProseBracket(t *testing.T) {
	for _, separator := range []string{"\n", "", "```\ncode\n```\n", "[unused]: C.md\n"} {
		t.Run(separator, func(t *testing.T) {
			pr := linkparse.ParseStrict("Literal opening bracket [\n" + separator + "[normal](B.md) [g]\n[g]: B.md\n")
			if len(pr.Links) != 2 {
				t.Fatalf("links = %+v, want normal and reference links", pr.Links)
			}
			for i, want := range []linkmodel.LinkType{linkmodel.Markdown, linkmodel.MarkdownReference} {
				if pr.Links[i].LinkType().String() != want.String() || pr.Links[i].Target() != "B.md" {
					t.Fatalf("link %d = %+v", i, pr.Links[i])
				}
			}
			if pr.Links[0].RawLink() != "[normal](B.md)" || pr.Links[1].RawLink() != "[g]" {
				t.Fatalf("raw links = %+v", pr.Links)
			}
		})
	}
}

func TestMarkdownWikilinkDestinationAndTitle(t *testing.T) {
	tests := []struct {
		name, content string
		raw, targets  []string
	}{
		{"bare destination", "[aa](bb[[cc]]dd.md)", []string{"[aa](bb[[cc]]dd.md)"}, []string{"bb[[cc]]dd.md"}},
		{"valid link inside invalid tail", "[words](type [aa](bb[[cc]]dd.md))", []string{"[aa](bb[[cc]]dd.md)"}, []string{"bb[[cc]]dd.md"}},
		{"wiki-free link inside invalid tail", "[words](type [aa](/Renamed.md))", []string{"[aa](/Renamed.md)"}, []string{"/Renamed.md"}},
		{"valid outer destination can contain brackets", "[words](type[aa](other.md))", []string{"[words](type[aa](other.md))"}, []string{"type[aa](other.md)"}},
		{"angle destination", "[aa](<bb[[cc note]]dd.md>)", []string{"[aa](<bb[[cc note]]dd.md>)"}, []string{"bb[[cc note]]dd.md"}},
		{"angle destination with surrounding space", "[aa]( < bb[[cc]]dd.md > )", []string{"[aa]( < bb[[cc]]dd.md > )"}, []string{" bb[[cc]]dd.md "}},
		{"quoted titles", "[aa](bb[[cc]].md \"[[cc]]\") [bb](bb.md '[[cc]]')", []string{"[aa](bb[[cc]].md \"[[cc]]\")", "[bb](bb.md '[[cc]]')"}, []string{"bb[[cc]].md", "bb.md"}},
		{"parenthesized title", "[aa](bb.md (see [[cc]]))", []string{"[aa](bb.md (see [[cc]]))"}, []string{"bb.md"}},
		{"reference definition", "[aa][ref]\n\n[ref]: bb[[cc]]dd.md \"[[cc]]\"", []string{"[aa][ref]"}, []string{"bb[[cc]]dd.md"}},
		{"angle reference definition with leading space", "[aa][ref]\n\n[ref]: < bb[[cc]]dd.md> \"[[cc]]\"", []string{"[aa][ref]"}, []string{" bb[[cc]]dd.md"}},
		{"label and text", "[see [[cc]]](bb[[cc]]dd.md) [[cc]]", []string{"[[cc]]", "[[cc]]", "[see [[cc]]](bb[[cc]]dd.md)"}, []string{"cc", "cc", "bb[[cc]]dd.md"}},
		{"unpaired brackets in destination", "[aa](bb[[cc.md) [[cc]]", []string{"[[cc]]", "[aa](bb[[cc.md)"}, []string{"cc", "bb[[cc.md"}},
		{"invalid bare destination", "[aa](bb[[cc note]]dd.md) [bb](Later.md)", []string{"[[cc note]]", "[bb](Later.md)"}, []string{"cc note", "Later.md"}},
		{"invalid unquoted title", "[aa](bb.md see [[cc]])", []string{"[[cc]]"}, []string{"cc"}},
		{"external destination", "[aa](https://example.com/[[cc]]) [[cc]]", []string{"[[cc]]"}, []string{"cc"}},
		{"self fragment with wiki", "[aa](#Heading[[cc]]) [[cc]]", []string{"[[cc]]"}, []string{"cc"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var raw, targets []string
			for _, link := range linkparse.ParseStrict(tt.content).Links {
				raw = append(raw, link.RawLink())
				targets = append(targets, link.Target())
			}
			if !reflect.DeepEqual(raw, tt.raw) || !reflect.DeepEqual(targets, tt.targets) {
				t.Fatalf("raw = %q, targets = %q; want %q, %q", raw, targets, tt.raw, tt.targets)
			}
		})
	}
}
