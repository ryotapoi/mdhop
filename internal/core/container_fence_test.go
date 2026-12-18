package core

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkparse"
)

const tableThenTabbedFence = "| H |\n| --- |\n-\t~~~text\n    [[Target]] #hidden\n    ~~~\n"

func TestContainerFencesExcludeBodyLinks(t *testing.T) {
	for _, tt := range []struct {
		name, fence string
	}{
		{"quote", "> ~~~\n> [[Target]] #hidden\n> ~~~\n"},
		{"list", "- ~~~text\n  [[Target]] #hidden\n  [hidden]: Target.md\n  ~~~\n"},
		{"tabbed list after table", tableThenTabbedFence},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const source = "Source.md"
			const tail = "[[Next]] [[Target]] #visible [hidden]\n"
			original := tt.fence + tail
			newVault := func(t *testing.T) (string, Locations) {
				t.Helper()
				root := t.TempDir()
				vault := filepath.Join(root, "vault")
				loc := Locations{DBPath: filepath.Join(root, "index.sqlite")}
				writeInterpretationFiles(t, vault, map[string]string{source: original, "Target.md": "# Target\n", "Next.md": "# Next\n"})
				return vault, loc
			}
			checkEdges := func(t *testing.T, vault string, loc Locations, want []string) {
				t.Helper()
				var raw []string
				for _, edge := range queryEdges(t, vault, source, loc) {
					raw = append(raw, edge.rawLink)
				}
				if !slices.Equal(raw, want) {
					t.Errorf("indexed raw links = %q, want %q", raw, want)
				}
			}
			t.Run("build", func(t *testing.T) {
				vault, loc := newVault(t)
				if _, err := Build(vault, loc); err != nil {
					t.Fatal(err)
				}
				checkEdges(t, vault, loc, []string{"[[Next]]", "[[Target]]", "#visible"})
			})
			t.Run("move", func(t *testing.T) {
				vault, loc := newVault(t)
				if _, err := buildStrict(vault, loc); err != nil {
					t.Fatal(err)
				}
				if _, err := runMutationMove(t, vault, MoveOptions{From: "Target.md", To: "Renamed.md"}, loc); err != nil {
					t.Fatal(err)
				}
				want := tt.fence + "[[Next]] [[Renamed]] #visible [hidden]\n"
				if got := string(mustReadFile(t, filepath.Join(vault, source))); got != want {
					t.Errorf("body after move = %q, want %q", got, want)
				}
				checkEdges(t, vault, loc, []string{"[[Next]]", "[[Renamed]]", "#visible"})
			})
			t.Run("convert", func(t *testing.T) {
				vault, loc := newVault(t)
				if _, err := Convert(vault, ConvertOptions{ToFormat: "markdown"}, loc); err != nil {
					t.Fatal(err)
				}
				want := tt.fence + "[Next](/Next.md) [Target](/Target.md) #visible [hidden]\n"
				if got := string(mustReadFile(t, filepath.Join(vault, source))); got != want {
					t.Errorf("body after convert = %q, want %q", got, want)
				}
				if _, err := Build(vault, loc); err != nil {
					t.Fatal(err)
				}
				checkEdges(t, vault, loc, []string{"[Next](/Next.md)", "[Target](/Target.md)", "#visible"})
			})
		})
	}
}

func TestContainerFenceScopeAndDelimiters(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		want       []string
	}{
		{"tabbed list after table", tableThenTabbedFence + "[[Next]]\n", []string{"[[Next]]"}},
		{"quote ends without closer", "> ~~~\n> [[Hidden]]\n[[Next]]\n", []string{"[[Next]]"}},
		{"list ends without closer", "- ~~~text\n  [[Hidden]]\n- [[Next]]\n", []string{"[[Next]]"}},
		{"nested containers and longer closer", "> - ~~~~text\n>   ~~~\n>   ````\n>   ~~~~not a closer\n>   [[Hidden]]\n>   ~~~~~\n>   [[Next]]\n", []string{"[[Next]]"}},
		{"four spaces before closing backticks", "```\n    ```\n[[Hidden]]\n   ```\n[[Next]]\n", []string{"[[Next]]"}},
		{"tab before closing tilde", "~~~\n\t~~~\n[[Hidden]]\n ~~~\n[[Next]]\n", []string{"[[Next]]"}},
		{"four spaces before closing tilde in nested containers", "> - ~~~\n>       ~~~\n>   [[Hidden]]\n>     ~~~\n>   [[Next]]\n", []string{"[[Next]]"}},
		{"ideographic space before closing backticks", "```\n[[Hidden]]\n\u3000```\n[[Next]]\n", []string{"[[Next]]"}},
		{"four spaces before tilde", "    ~~~\n[[Next]] #visible\n", []string{"[[Next]]", "#visible"}},
		{"four spaces before backticks", "    ```\n[[Next]] #visible\n", []string{"[[Next]]", "#visible"}},
		{"tab before tilde", "\t~~~\n[[Next]]\n", []string{"[[Next]]"}},
		{"three spaces before tilde", "   ~~~\n[[Hidden]]\n~~~\n[[Next]]\n", []string{"[[Next]]"}},
		{"three spaces before backticks", "   ```\n[[Hidden]]\n```\n[[Next]]\n", []string{"[[Next]]"}},
		{"four spaces inside quote", ">     ~~~\n> [[Next]]\n", []string{"[[Next]]"}},
		{"four spaces past list continuation", "- Item\n      ~~~\n  [[Next]]\n", []string{"[[Next]]"}},
		{"four spaces after list padding", "-     ~~~\n [[Next]]\n", []string{"[[Next]]"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var raw []string
			for _, link := range linkparse.ParseStrict(tt.body).Links {
				raw = append(raw, link.RawLink())
			}
			if !slices.Equal(raw, tt.want) {
				t.Fatalf("links from %q = %q, want %q", tt.body, raw, tt.want)
			}
		})
	}
}

func TestOverindentedTabbedListDoesNotInterruptTable(t *testing.T) {
	const link = `[[Next\|label]]`
	body := "| H |\n| --- |\n-\t  ~~~\n| " + link + " |\n"
	links := linkparse.ParseStrict(body).Links
	if len(links) != 1 || links[0].RawLink() != link || !links[0].InTable() {
		t.Fatalf("body links = %+v, want one wikilink in the table", links)
	}
}
