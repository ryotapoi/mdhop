package core

import (
	"strings"
	"testing"
)

func TestQueryHeadPlainText(t *testing.T) {
	const mixed = "---\r\ntitle: frontmatter\r\n---\r\n\r\n # First\r\n\r\n###### Still first ###\r\n **Bold** and *italic* and ~~deleted~~.\r\n" +
		"[**web**](https://example.com/a) [[Elsewhere|別名]] [[path/Note#Heading]] ![[Embed]]\r\n" +
		"![drop](picture.png) <div title=\"a > b\">kept <b>text</b></div>\r\n\r\n### Later\r\n" +
		"```md\r\n  *raw* [[Code]] <i>tag</i>\r\n\r\ncode\r\n```\r\n" +
		"`*inline* ![[Code]]` and <https://example.com> [reference][id].\r\n\r\n[id]: https://example.com\r\n"
	const visible = "Bold and italic and deleted.\nweb 別名 Note#Heading\n kept text\n\nLater\n" +
		"  *raw* [[Code]] <i>tag</i>\n\ncode\n*inline* ![[Code]] and https://example.com reference.\n"

	for _, tc := range []struct {
		name         string
		markdown     string
		lines, chars *int
		want         string
	}{
		{name: "mixed markup", markdown: mixed, lines: new(50), want: visible},
		{name: "blank lines count", markdown: "甲\n\n乙\n", lines: new(2), want: "甲\n"},
		{name: "line break from Markdown character reference", markdown: "first&#10;second\nthird", lines: new(1), want: "first"},
		{name: "blank lines collapse", markdown: "甲\n\n乙\n", chars: new(3), want: "甲 乙"},
		{name: "empty input", lines: new(1)},
		{name: "frontmatter only", markdown: "---\ntitle: only\n---", chars: new(1)},
		{name: "markup only", markdown: "# First\n\n## Second\n\n![drop](a.jpg)\n![[asset.jpg]]\n<span></span>\n", lines: new(5)},
		{name: "setext heading", markdown: "Title\n=====\n\nbody\n\nLater\n-----\n", lines: new(10), want: "body\n\nLater"},
		{name: "multiline HTML", markdown: "<div>\n**kept**\n</div>\nnext\n", lines: new(2), want: "kept\nnext"},
		{name: "grapheme combining mark", markdown: "**e\u0301**x", chars: new(1), want: "e\u0301"},
		{name: "grapheme joiners", markdown: "👩🏽‍💻🇯🇵x", chars: new(2), want: "👩🏽‍💻🇯🇵"},
		{name: "code before a heading", markdown: "`# literal`\n\n# Later\n", lines: new(3), want: "# literal\n\nLater"},
		{name: "leading Unicode whitespace", markdown: "\u3000  Text", lines: new(1), want: "Text"},
		{name: "Unicode whitespace before headings", markdown: "\u3000# Skip\n\n\u00a0## Skip this too\n\nbody", lines: new(9), want: "body"},
		{name: "Unicode whitespace before heading in character mode", markdown: "\u3000# Skip\n\nbody", chars: new(9), want: "body"},
		{name: "Unicode blank line between headings", markdown: "# Skip\n\u3000\n\u00a0## Skip this too\n\nbody", lines: new(9), want: "body"},
		{name: "heading after image", markdown: "![foo](foo.png)\n\n# Keep\n\ntext", lines: new(9), want: "Keep\n\ntext"},
		{name: "heading after image in character mode", markdown: "![foo](foo.png)\n\n# Keep\n\ntext", chars: new(9), want: "Keep text"},
		{name: "leading code indentation", markdown: "```python\n    inner\nnext\n```", lines: new(9), want: "    inner\nnext"},
		{name: "leading code indentation in character mode", markdown: "```python\n    inner\nnext\n```", chars: new(14), want: "    inner next"},
		{name: "leading code blank line", markdown: "```python\n\n    inner\n```", lines: new(2), want: "\n    inner"},
		{name: "table display lines", markdown: "| A | B |\n| --- | --- |\n| **x** | [title](foo) |\nlast", lines: new(2), want: "A B\nx title"},
		{name: "table display characters", markdown: "| A | B |\n| --- | --- |\n| **x** | [title](foo) |", chars: new(11), want: "A B x title"},
		{name: "table literal pipes and empty cells", markdown: "| A | B | C |\n| --- | --- | --- |\n| `x\\|y` | | [[Note\\|alias]] |", lines: new(2), want: "A B C\nx|y alias"},
		{name: "short characters with a reference definition later", markdown: "[**e\u0301**x][id]\n\n" + strings.Repeat("body\n", 40) + "\n[id]: https://example.com", chars: new(1), want: "e\u0301"},
		{name: "short lines in a long fenced block", markdown: "```\n  first\n\n" + strings.Repeat("code\n", 40) + "```", lines: new(2), want: "  first\n"},
		{name: "characters after a long run of blank lines", markdown: "e\n" + strings.Repeat("\n", 40) + "\u0301x", chars: new(2), want: "e \u0301"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := queryHead([]byte(tc.markdown), tc.lines, tc.chars); got != tc.want {
				t.Errorf("head = %q, want %q", got, tc.want)
			}
		})
	}
}
