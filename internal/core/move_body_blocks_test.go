package core

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func TestMoveBodyLinksAcrossBlockBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, before, after string
		linkLines           []int
	}{
		{"reported",
			"- Use `foo to start\n- See [[B]] and `bar`\n\n# Heading with ` tick\nSee [[B]] here `x`\n",
			"- Use `foo to start\n- See [[C]] and `bar`\n\n# Heading with ` tick\nSee [[C]] here `x`\n",
			[]int{2, 5}},
		{"ATX interrupts paragraph", "Start `code\n## [[B]] `\n", "Start `code\n## [[C]] `\n", []int{2}},
		{"setext dash", "Title ` tick\n---\nSee [[B]] `\n", "Title ` tick\n---\nSee [[C]] `\n", []int{3}},
		{"multiline setext heading", "Title ` [[B]]\ncontinued ` and ` tick\n=\nSee [[B]] `\n",
			"Title ` [[B]]\ncontinued ` and ` tick\n=\nSee [[C]] `\n", []int{4}},
		{"ordered items", "7) Use `foo\n8) See [[B]] and `bar`\n", "7) Use `foo\n8) See [[C]] and `bar`\n", []int{2}},
		{"nested items", "- outer\n  - Use `foo\n  - See [[B]] and `bar`\n",
			"- outer\n  - Use `foo\n  - See [[C]] and `bar`\n", []int{3}},
		{"table rows", "| Heading |\n| --- |\n| Use `foo |\n| See [[B]] and `bar` |\n",
			"| Heading |\n| --- |\n| Use `foo |\n| See [[C]] and `bar` |\n", []int{4}},
		{"quote starts", "Use `foo\n> See [[B]] and `bar`\n", "Use `foo\n> See [[C]] and `bar`\n", []int{2}},
		{"quote lazy continuation", "> Use `foo\n[[B]] here\n> close` then [[B]]\n",
			"> Use `foo\n[[B]] here\n> close` then [[C]]\n", []int{3}},
		{"quote heading exit", "> # Use `foo\nSee [[B]] and `bar`\n", "> # Use `foo\nSee [[C]] and `bar`\n", []int{2}},
		{"thematic break", "Use `foo\n* * *\nSee [[B]] and `bar`\n", "Use `foo\n* * *\nSee [[C]] and `bar`\n", []int{3}},
		{"HTML block", "Use `foo\n<div>\nSee [[B]] and `bar`\n</div>\n",
			"Use `foo\n<div>\nSee [[C]] and `bar`\n</div>\n", []int{3}},
		{"HTML explicit end", "<!-- `\n-->\nSee [[B]] and `bar`\n", "<!-- `\n-->\nSee [[C]] and `bar`\n", []int{3}},
		{"paragraph keeps code", "Use `foo\n[[B]] here ` and [[B]]\n", "Use `foo\n[[B]] here ` and [[C]]\n", []int{2}},
		{"list item keeps code", "- Use `foo\n  [[B]] here ` and [[B]]\n", "- Use `foo\n  [[B]] here ` and [[C]]\n", []int{2}},
		{"non-interrupting ordered marker", "Use `foo\n2. [[B]] here ` and [[B]]\n",
			"Use `foo\n2. [[B]] here ` and [[C]]\n", []int{2}},
		{"non-interrupting HTML tag", "Use `foo\n<custom>\n[[B]] here ` and [[B]]\n",
			"Use `foo\n<custom>\n[[B]] here ` and [[C]]\n", []int{3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			vault := filepath.Join(root, "vault")
			loc := Locations{DBPath: filepath.Join(root, "index.sqlite")}
			buildTestWrite(t, vault, "A.md", tc.before)
			buildTestWrite(t, vault, "B.md", "")
			if _, err := buildFullStrict(vault, loc); err != nil {
				t.Fatal(err)
			}
			checkLinks := func(target, raw string) {
				t.Helper()
				var lines []int
				for slot, got := range readIndexedMutationLinks(t, vault, loc) {
					if slot.source != "A.md" || got.kind.String() != "wikilink" {
						continue
					}
					if got.target != target || got.targetType != linkmodel.NodeTypeNote || got.raw != raw {
						t.Errorf("link at line %d = %+v, want %s to %s", slot.line, got, raw, target)
					}
					lines = append(lines, slot.line)
				}
				slices.Sort(lines)
				if !slices.Equal(lines, tc.linkLines) {
					t.Errorf("indexed link lines = %v, want %v", lines, tc.linkLines)
				}
			}
			checkLinks("B.md", "[[B]]")
			if _, err := runMutationMove(t, vault, MoveOptions{From: "B.md", To: "C.md"}, loc); err != nil {
				t.Fatal(err)
			}
			checkLinks("C.md", "[[C]]")
			if got := readVaultFile(t, vault, "A.md"); got != tc.after {
				t.Errorf("moved body = %q, want %q", got, tc.after)
			}
		})
	}
}
