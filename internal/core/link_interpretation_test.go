package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestMarkdownDestinationInterpretation(t *testing.T) {
	tests := []struct {
		raw, target, fragment string
		external              bool
	}{
		{`a\(b\).md`, "a(b).md", "", false},
		{`a\).md`, "a).md", "", false},
		{"A&amp;B.md", "A&B.md", "", false},
		{"A&#38;B&#x21;.md", "A&B!.md", "", false},
		{`\&amp;.md`, "&amp;.md", "", false},
		{"&amp;amp;.md", "&amp;.md", "", false},
		{"&#92;&amp;.md", `\&.md`, "", false},
		{"&notit;&amp.md", "&notit;&amp.md", "", false},
		{"A%20B.md", "A B.md", "", false},
		{"A%2520B.md", "A%20B.md", "", false},
		{"A%23B.md#H%23I", "A#B.md", "#H#I", false},
		{"A&#35;B", "A", "#B", false},
		{"&semi;&CounterClockwiseContourIntegral;&fjlig;", ";∳fj", "", false},
		{"&CounterClockwiseContourIntegralX;", "&CounterClockwiseContourIntegralX;", "", false},
		{"&CounterClockwiseContourIntegral", "&CounterClockwiseContourIntegral", "", false},
		{"&#0000038;&#x000021;", "&!", "", false},
		{"&#00000038;", "&", "#00000038;", false},
		{"&#x0000021;", "&", "#x0000021;", false},
		{"&#0000038", "&", "#0000038", false},
		{"&#x000021", "&", "#x000021", false},
		{"&#0;&#xD800;&#x110000;", "���", "", false},
		{"A+B%2B%Q0%.md", "A+B+%Q0%.md", "", false},
		{"dir%2FA.md", "dir/A.md", "", false},
		{"%2E%2E%2FA.md", "../A.md", "", false},
		{"https&#58;//example.com", "", "", true},
		{"https%3A%2F%2Fexample.com", "https://example.com", "", false},
		{`a\z.md`, `a\z.md`, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			target, fragment, external := linkparse.MarkdownDestination(tt.raw)
			if target != tt.target || fragment != tt.fragment || external != tt.external {
				t.Fatalf("got %q %q %v, want %q %q %v", target, fragment, external, tt.target, tt.fragment, tt.external)
			}
		})
	}
	for _, raw := range []string{`[shown](a\).md)`, `![shown](a\(b\).md)`, "[shown](A&amp;B.md)", "[shown][id]\n[id]: A%2520B.md", `[shown][id]` + "\n" + `[id]: a\).md`, "[shown][id]\n[id]: <a\\>b.md>"} {
		links := linkparse.ParseStrict(raw).Links
		if len(links) != 1 {
			t.Fatalf("raw %q: links %+v", raw, links)
		}
	}
	for _, target := range []string{`A%20B.md`, "A#B(&).md", `dir/a\b.md`, "https://internal.md"} {
		raw := linkparse.EncodeMarkdownDestination(target, "#H#&(%20)")
		got, fragment, external := linkparse.MarkdownDestination(raw)
		if got != target || fragment != "#H#&(%20)" || external {
			t.Fatalf("round trip %q: %q %q %v", raw, got, fragment, external)
		}
	}
	wiki := linkparse.ParseStrict("[[A%20B&amp;]]").Links[0]
	if wiki.Target() != "A%20B&amp;" {
		t.Fatal(wiki)
	}
	raw, ok := linkparse.FrontmatterPath("A%20B&amp;.md", 1)
	if !ok || raw.Target() != "A%20B&amp;" {
		t.Fatal(raw, ok)
	}
}

func TestTableWikilinkContext(t *testing.T) {
	tests := []struct {
		name, content string
		tableLines    []int
	}{
		{"header and body", "| [[X\\|shown]] | next |\n| :--- | ---: |\n| [[X\\|shown]] | cell |", []int{1, 3}},
		{"one column bare delimiter", "| [[X\\|shown]] |\n---\n[[X\\|shown]]", []int{1, 3}},
		{"optional outer pipes", "[[X\\|shown]] | next\n:--- | ---:\n[[X\\|shown]] | cell", []int{1, 3}},
		{"autolink header and body", "<https://example.com> | [[X\\|shown]]\n--- | ---\n<https://example.com> | [[X\\|shown]]", []int{1, 3}},
		{"autolink body", "URL | Note\n--- | ---\n<https://example.com> | [[X\\|shown]]", []int{3}},
		{"email autolink", "<user@example.com> | [[X\\|shown]]\n--- | ---\n<user@example.com> | [[X\\|shown]]", []int{1, 3}},
		{"pipe leading HTML cells", "| <div> | [[X\\|shown]] |\n| --- | --- |\n| <div> | [[X\\|shown]] |", []int{1, 3}},
		{"inline HTML cells", "<span>text</span> | [[X\\|shown]]\n--- | ---\n<span>text</span> | [[X\\|shown]]", []int{1, 3}},
		{"mismatched cells", "[[X\\|shown]] | next\n--- | --- | ---\n[[X\\|shown]]", nil},
		{"invalid delimiter", "[[X\\|shown]] | next\n--- | :---::\n[[X\\|shown]]", nil},
		{"blank termination", "a | b\n--- | ---\n[[X\\|shown]] | c\n\n[[X\\|shown]]", []int{3}},
		{"block termination", "a | b\n--- | ---\n# Heading\n[[X\\|shown]]", nil},
		{"HTML block termination", "a | b\n--- | ---\n<DIV class=\"x\">\n[[X\\|shown]] | cell", nil},
		{"HTML block header", "<div> | [[X\\|shown]]\n--- | ---\n[[X\\|shown]] | cell", nil},
		{"HTML custom tag termination", "a | b\n--- | ---\n<custom-tag title=\"a > b\">\n[[X\\|shown]] | cell", nil},
		{"HTML comment termination", "a | b\n--- | ---\n<!-- comment -->\n[[X\\|shown]] | cell", nil},
		{"fence and inline code", "```\na | b\n--- | ---\n[[X\\|shown]] | c\n```\n`a | b`\n--- | ---\n`[[X\\|shown]]`", nil},
		{"frontmatter", "---\nref: '[[X\\|shown]]'\n---\na | b\n--- | ---\n[[X\\|shown]] | c", []int{6}},
		{"outside", "[[X\\|shown]] | prose", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tableLines []int
			for _, link := range linkparse.ParseStrict(tt.content).Links {
				if link.InTable() {
					tableLines = append(tableLines, link.LineStart())
					if link.Target() != "X" {
						t.Fatal(link)
					}
				} else if link.Target() != `X\` {
					t.Fatal(link)
				}
				if link.RawLink() != `[[X\|shown]]` || link.LineStart() != link.LineEnd() {
					t.Fatal(link)
				}
			}
			if !reflect.DeepEqual(tableLines, tt.tableLines) {
				t.Fatalf("table lines %v, want %v", tableLines, tt.tableLines)
			}
		})
	}
}

func TestTableWikilinkCellBoundaries(t *testing.T) {
	const heading = "| A | B |\n| --- | --- |\n"
	type occurrence struct {
		kind        linkmodel.LinkType
		raw, target string
	}
	for _, tc := range []struct {
		name, prefix, row string
		want              []occurrence
	}{
		{"two slashes", heading, `| [[X\\|shown]] |`, nil},
		{"header", "", `| [[X | shown]] | z |`, nil},
		{"quoted cells", "> | A | B |\n> | --- | --- |\n", `> | [[X | 字 [[Y]] |`, []occurrence{{linkmodel.Wikilink, "[[Y]]", "Y"}}},
		{"markdown mask", heading, `| [[X | [shown](Y.md) [[Y]] |`, []occurrence{{linkmodel.Wikilink, "[[Y]]", "Y"}, {linkmodel.Markdown, "[shown](Y.md)", "Y.md"}}},
		{"markdown inside zero-slash fragments", heading, `| [[X | [shown](Y.md) ]] |`, []occurrence{{linkmodel.Markdown, "[shown](Y.md)", "Y.md"}}},
		{"markdown inside two-slash fragments", heading, `| [[X\\| [shown](Y.md) ]] |`, []occurrence{{linkmodel.Markdown, "[shown](Y.md)", "Y.md"}}},
		{"markdown inside fragments with extra opening bracket", heading, `| [[X[ | [shown](Y.md) ]] |`, []occurrence{{linkmodel.Markdown, "[shown](Y.md)", "Y.md"}}},
		{"markdown inside fragments with enclosing bracket", heading, `| [prefix [[X | [shown](Y.md) ]] suffix] |`, []occurrence{{linkmodel.Markdown, "[shown](Y.md)", "Y.md"}}},
		{"markdown inside fragments without a target", heading, `| [[| [shown](Y.md) ]] |`, []occurrence{{linkmodel.Markdown, "[shown](Y.md)", "Y.md"}}},
		{"ordinary nested label after fragments", heading, `| [prefix [[X | [shown](Y.md) ]] [opaque [hidden](Y.md)] suffix] |`, []occurrence{{linkmodel.Markdown, "[shown](Y.md)", "Y.md"}}},
		{"markdown spanning cells", heading, `| [[shown | label]](Y.md) |`, nil},
		{"tag mask", heading, `| [[X | #visible ]] |`, []occurrence{{linkmodel.Tag, "#visible", "#visible"}}},
		{"separator in code", heading, "| [[X`part|part`shown]] |", nil},
		{"code across cells", heading, "| `[[X]] | [[Y]]` [[Z]] |", []occurrence{{linkmodel.Wikilink, "[[X]]", "X"}, {linkmodel.Wikilink, "[[Y]]", "Y"}, {linkmodel.Wikilink, "[[Z]]", "Z"}}},
		{"code within cells", heading, "| `[[X]] [hidden](Y.md) #hidden` | [[Y]] |", []occurrence{{linkmodel.Wikilink, "[[Y]]", "Y"}}},
		{"escaped aliases", heading, `| [[X\|shown]] | [[Y\\\|shown]] |`, []occurrence{{linkmodel.Wikilink, `[[X\|shown]]`, "X"}, {linkmodel.Wikilink, `[[Y\\\|shown]]`, `Y\\`}}},
		{"escaped markdown", heading, `| [foo \| bar](Y.md) |`, []occurrence{{linkmodel.Markdown, `[foo \| bar](Y.md)`, "Y.md"}}},
		{"outside table", "", `| [[X\\|shown]] |`, []occurrence{{linkmodel.Wikilink, `[[X\\|shown]]`, `X\\`}}},
		{"long hash runs", heading, "####### 字 [[Target\\|shown]] |\n########\n| `[[X]] | [[Y]]` |", []occurrence{
			{linkmodel.Wikilink, `[[Target\|shown]]`, "Target"},
			{linkmodel.Wikilink, "[[X]]", "X"},
			{linkmodel.Wikilink, "[[Y]]", "Y"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.prefix + tc.row
			if tc.name == "header" {
				body += "\n| --- | --- | --- |"
			}
			var got []occurrence
			for p := range linkparse.ParseBody(body, linkmodel.WikilinkStrict) {
				for _, occ := range p.Occurrences {
					got = append(got, occurrence{occ.LinkType(), occ.RawLink(), occ.Target()})
					before, _, found := strings.Cut(tc.row, occ.RawLink())
					if !found {
						t.Fatalf("raw link %q missing from row %q", occ.RawLink(), tc.row)
					}
					line := strings.Count(tc.prefix, "\n") + strings.Count(before, "\n") + 1
					column := utf8.RuneCountInString(before[strings.LastIndexByte(before, '\n')+1:]) + 1
					want := *loc(line, column, line, column+utf8.RuneCountInString(occ.RawLink()))

					if location := p.Location(occ.BodyLinkSpan); location != want {
						t.Fatalf("location of %q = %+v, want %+v", occ.RawLink(), location, want)
					}
					if tc.name == "escaped aliases" {
						if parts := linkparse.SplitWikilinkParts(occ.RawLink(), occ.WikiSyntax(), occ.InTable()); parts.Alias != `\|shown` {
							t.Fatalf("alias of %q = %q", occ.RawLink(), parts.Alias)
						}
					}
				}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("links = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestTableATXHeadingsEndTable(t *testing.T) {
	for count := 1; count <= 6; count++ {
		for _, suffix := range []string{" title", "\ttitle", ""} {
			heading := strings.Repeat("#", count) + suffix
			t.Run(fmt.Sprintf("%q", heading), func(t *testing.T) {
				body := "A | B\n--- | ---\n" + heading + "\n| [[X\\|shown]] |"
				links := linkparse.ParseStrict(body).Links
				if len(links) != 1 || links[0].Target() != `X\` {
					t.Fatalf("links after heading = %+v, want an ordinary wikilink to X followed by a backslash", links)
				}
			})
		}
	}
}

func TestTableHTMLBlockBoundaries(t *testing.T) {
	for _, start := range []string{
		"<script>", "<pre class=x", "<style", "<!--", "<?instruction",
		"<!DOCTYPE html>", "<![CDATA[", "</DIV>", "<div", "<div/>",
		"<custom-tag enabled value='x'>", "</custom-tag>",
	} {
		t.Run(start, func(t *testing.T) {
			links := linkparse.ParseStrict("a | b\n--- | ---\n" + start + "\n[[X\\|shown]] | cell").Links
			if len(links) != 1 || links[0].InTable() || links[0].Target() != `X\` {
				t.Fatalf("HTML block should end table: %+v", links)
			}
		})
	}
	for _, cell := range []string{"<scripture>", "<script/>", "<!doctype html>", "<divine>text", "<span title='x'>text</span>", "<custom-tag invalid=>", "<https://example.com>", "<user@example.com>"} {
		t.Run(cell, func(t *testing.T) {
			links := linkparse.ParseStrict("a | b\n--- | ---\n" + cell + " | [[X\\|shown]]").Links
			if len(links) != 1 || !links[0].InTable() || links[0].Target() != "X" {
				t.Fatalf("inline cell should remain in table: %+v", links)
			}
		})
	}
}

func writeInterpretationFiles(t *testing.T, vault string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(vault, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLinkInterpretationGraphAndUpdate(t *testing.T) {
	for _, exists := range []bool{false, true} {
		t.Run(map[bool]string{false: "phantoms", true: "existing"}[exists], func(t *testing.T) {
			vault := t.TempDir()
			content := "[paren](a\\(b\\).md)\n[amp](A&amp;B.md)\n[space](A%20B.md)\n![percent](A%2520B.md)\n[reference][id]\n[id]: A%2520B.md\n| column |\n| --- |\n| [[X\\|shown]] |\n"
			files := map[string]string{"Source.md": content, "Peer.md": "[[A B]]\n[[A%20B]]\n[[X]]"}
			if exists {
				for _, name := range []string{"a(b).md", "A&B.md", "A B.md", "A%20B.md", "X.md"} {
					files[name] = "target"
				}
			}
			writeInterpretationFiles(t, vault, files)
			buildVault(t, vault)
			assertGraph := func() {
				t.Helper()
				for raw, target := range map[string]string{`[paren](a\(b\).md)`: "a(b)", "[amp](A&amp;B.md)": "A&B", "[space](A%20B.md)": "A B", "[percent](A%2520B.md)": "A%20B", "[reference][id]": "A%20B", `[[X\|shown]]`: "X"} {
					got, err := Resolve(vault, "Source.md", raw)
					if err != nil || got.Name != target || got.Exists != exists {
						t.Fatalf("resolve %q = %+v, %v", raw, got, err)
					}
				}
				query, err := Query(vault, EntrySpec{File: "Source.md"}, QueryOptions{Relations: []string{"outgoing", "twohop"}})
				if err != nil {
					t.Fatal(err)
				}
				if len(query.Outgoing) != 5 {
					t.Fatalf("outgoing %+v", query.Outgoing)
				}
				peer := false
				for _, target := range query.TwoHop {
					peer = peer || target.Path == "Peer.md"
				}
				if !peer {
					t.Fatalf("twohop %+v", query.TwoHop)
				}
				entry := EntrySpec{Phantom: "A%20B"}
				if exists {
					entry = EntrySpec{File: "A%20B.md"}
				}
				back, err := Query(vault, entry, QueryOptions{Relations: []string{"backlinks"}})
				if err != nil || len(back.Backlinks) != 2 {
					t.Fatalf("backlinks %+v, %v", back, err)
				}
			}
			assertGraph()
			writeInterpretationFiles(t, vault, map[string]string{"Source.md": content + "\nupdated"})
			if _, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{"Source.md"}}); err != nil {
				t.Fatal(err)
			}
			assertGraph()
		})
	}
}

func TestExactRawTableResolveSnapshotAndAmbiguity(t *testing.T) {
	vault := t.TempDir()
	raw := `[[X\|shown]]`
	content := "| column |\n| --- |\n| " + raw + " |\n| " + raw + " |\n"
	writeInterpretationFiles(t, vault, map[string]string{"Source.md": content, "X.md": "x"})
	buildVault(t, vault)
	writeInterpretationFiles(t, vault, map[string]string{"Source.md": raw})
	if got, err := Resolve(vault, "Source.md", raw); err != nil || got.Path != "X.md" {
		t.Fatalf("snapshot %+v %v", got, err)
	}
	writeInterpretationFiles(t, vault, map[string]string{"Source.md": content + "\n" + raw})
	if _, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{"Source.md"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(vault, "Source.md", raw); !errors.Is(err, ErrAmbiguousLink) {
		t.Fatalf("ambiguous error %v", err)
	}
}

func TestOldIndexGate(t *testing.T) {
	vault := t.TempDir()
	writeInterpretationFiles(t, vault, map[string]string{"Source.md": "[space](A%20B.md)\n[a\\]b](A%20B.md)\n\\[odd](A%20B.md)\n\\\\[guide]\n[guide]: A%20B.md", "A B.md": "a"})
	buildVault(t, vault)
	db := openTestDB(t, dbPath(vault))
	if _, err := db.Exec("PRAGMA user_version = 8"); err != nil {
		t.Fatal(err)
	}
	// Simulate stale extraction with unchanged source files and build signatures.
	if _, err := db.Exec("DELETE FROM edges WHERE raw_link = ?", `[a\]b](A%20B.md)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE edges SET raw_link = '[odd](A%20B.md)' WHERE raw_link = '[guide]'"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	before, err := os.ReadFile(dbPath(vault))
	if err != nil {
		t.Fatal(err)
	}
	for _, operation := range []func() error{
		func() error { _, e := Resolve(vault, "Source.md", "[space](A%20B.md)"); return e },
		func() error {
			_, e := runMutationUpdate(t, vault, UpdateOptions{Files: []string{"Source.md"}})
			return e
		},
		func() error {
			_, e := runMutationMove(t, vault, MoveOptions{From: "A B.md", To: "Changed.md"})
			return e
		},
	} {
		if err := operation(); err == nil || !strings.Contains(err.Error(), "mdhop build") {
			t.Fatalf("gate %v", err)
		}
	}
	after, err := os.ReadFile(dbPath(vault))
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("old index changed", err)
	}
	if _, err := os.Stat(filepath.Join(vault, "A B.md")); err != nil {
		t.Fatal(err)
	}
	leftovers, _ := filepath.Glob(filepath.Join(vault, ".mdhop", "*.tmp-*"))
	if len(leftovers) != 0 {
		t.Fatal(leftovers)
	}
	buildVault(t, vault)
	assertEdgeRawLinks(t, vault, "Source.md", []string{"[space](A%20B.md)", `[a\]b](A%20B.md)`, "[guide]"})
	if edges := queryEdges(t, dbPath(vault), "Source.md"); len(edges) != 3 {
		t.Fatalf("rebuilt index retained escaped links: %+v", edges)
	}
	if got, err := Resolve(vault, "Source.md", "[space](A%20B.md)"); err != nil || got.Path != "A B.md" {
		t.Fatalf("rebuilt %+v %v", got, err)
	}
}

func TestInterpretedMutationRoundTrips(t *testing.T) {
	t.Run("incoming markdown and table aliases", func(t *testing.T) {
		vault := t.TempDir()
		source := "[space](A%20B.md#H%2520I)\n[percent](A%2520B.md)\n| column |\n| --- |\n| ![[X\\|shown]] |\n"
		writeInterpretationFiles(t, vault, map[string]string{"Source.md": source, "A B.md": "a", "A%20B.md": "b", "X.md": "x"})
		buildStrictVault(t, vault)
		for _, move := range []MoveOptions{{From: "A B.md", To: "renamed/A#B(&).md"}, {From: "X.md", To: "renamed/Y.md"}} {
			if _, err := runMutationMove(t, vault, move); err != nil {
				t.Fatal(err)
			}
		}
		content, err := os.ReadFile(filepath.Join(vault, "Source.md"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(content), `![[renamed/Y\|shown]]`) {
			t.Fatalf("table alias %q", content)
		}
		var movedRaw string
		for _, l := range linkparse.ParseStrict(string(content)).Links {
			if l.LinkType().String() == "markdown" && l.Target() == "/renamed/A#B(&).md" {
				movedRaw = l.RawLink()
				if l.Subpath() != "#H%20I" {
					t.Fatal(l)
				}
			}
		}
		if movedRaw == "" {
			t.Fatalf("new links %q", content)
		}
		for _, rebuild := range []bool{false, true} {
			if rebuild {
				buildVault(t, vault)
			}
			for raw, path := range map[string]string{movedRaw: "renamed/A#B(&).md", "[percent](A%2520B.md)": "A%20B.md", `[[renamed/Y\|shown]]`: "renamed/Y.md"} {
				if got, err := Resolve(vault, "Source.md", raw); err != nil || got.Path != path {
					t.Fatalf("%q: %+v %v", raw, got, err)
				}
			}
		}
	})
	t.Run("relative outgoing encoded path", func(t *testing.T) {
		vault := t.TempDir()
		writeInterpretationFiles(t, vault, map[string]string{"dir/Source.md": "![shown](../A%2520B.md#H%23I)", "A%20B.md": "a"})
		buildStrictVault(t, vault)
		if _, err := runMutationMove(t, vault, MoveOptions{From: "dir/Source.md", To: "else/deep/Source.md"}); err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(filepath.Join(vault, "else/deep/Source.md"))
		if err != nil {
			t.Fatal(err)
		}
		if string(content) != "![shown](../../A%2520B.md#H%23I)" {
			t.Fatalf("relative %q", content)
		}
		buildVault(t, vault)
		if got, err := Resolve(vault, "else/deep/Source.md", "[shown](../../A%2520B.md#H%23I)"); err != nil || got.Path != "A%20B.md" || got.Subpath != "#H#I" {
			t.Fatalf("relative %+v %v", got, err)
		}
	})
	t.Run("table and reference phantom promotion", func(t *testing.T) {
		vault := t.TempDir()
		writeInterpretationFiles(t, vault, map[string]string{"Source.md": "| column |\n| --- |\n| [[X\\|shown]] |\n\n[ref][id]\n[id]: A%2520B.md\n"})
		buildStrictVault(t, vault)
		writeInterpretationFiles(t, vault, map[string]string{"X.md": "x", "A%20B.md": "a"})
		if _, err := runMutationAdd(t, vault, AddOptions{Files: []string{"X.md", "A%20B.md"}}); err != nil {
			t.Fatal(err)
		}
		for raw, path := range map[string]string{`[[X\|shown]]`: "X.md", "[ref][id]": "A%20B.md"} {
			if got, err := Resolve(vault, "Source.md", raw); err != nil || got.Path != path {
				t.Fatalf("promotion %+v %v", got, err)
			}
		}
		before, _ := os.ReadFile(dbPath(vault))
		if _, err := runMutationMove(t, vault, MoveOptions{From: "A%20B.md", To: "Other.md"}); err == nil || !strings.Contains(err.Error(), "cannot be rewritten") {
			t.Fatalf("reference guard %v", err)
		}
		after, _ := os.ReadFile(dbPath(vault))
		if !reflect.DeepEqual(before, after) {
			t.Fatal("guard changed DB")
		}
		if _, err := os.Stat(filepath.Join(vault, "A%20B.md")); err != nil {
			t.Fatal(err)
		}
	})
}

func TestInterpretedConvertAndScanRewrites(t *testing.T) {
	t.Run("convert decodes skips and round trips table", func(t *testing.T) {
		vault := t.TempDir()
		original := "![shown](A%2520B.md#H%20I)\n[hash](A%23B.md)\n[pipe](A%7CB.md)\n| column |\n| --- |\n| [[X\\|shown]] |\n"
		writeInterpretationFiles(t, vault, map[string]string{"Source.md": original, "A%20B.md": "a", "A#B.md": "b", "A|B.md": "c", "X.md": "x"})
		if _, err := Convert(vault, ConvertOptions{ToFormat: "wikilink"}); err != nil {
			t.Fatal(err)
		}
		content, _ := os.ReadFile(filepath.Join(vault, "Source.md"))
		if !strings.Contains(string(content), "![[./A%20B#H I|shown]]") || !strings.Contains(string(content), "[hash](A%23B.md)") || !strings.Contains(string(content), "[pipe](A%7CB.md)") {
			t.Fatalf("convert %q", content)
		}
		if _, err := Convert(vault, ConvertOptions{ToFormat: "markdown"}); err != nil {
			t.Fatal(err)
		}
		content, _ = os.ReadFile(filepath.Join(vault, "Source.md"))
		if !strings.Contains(string(content), "![shown](/A%2520B.md#H%20I)") || !strings.Contains(string(content), "[shown](/X.md)") {
			t.Fatalf("markdown %q", content)
		}
		if _, err := Convert(vault, ConvertOptions{ToFormat: "wikilink"}); err != nil {
			t.Fatal(err)
		}
		content, _ = os.ReadFile(filepath.Join(vault, "Source.md"))
		if !strings.Contains(string(content), `[[/X\|shown]]`) {
			t.Fatalf("table convert %q", content)
		}
		buildVault(t, vault)
		if got, err := Resolve(vault, "Source.md", `[[/X\|shown]]`); err != nil || got.Path != "X.md" {
			t.Fatalf("table %+v %v", got, err)
		}
	})
	t.Run("repair and simplify use decoded paths", func(t *testing.T) {
		vault := t.TempDir()
		writeInterpretationFiles(t, vault, map[string]string{"Source.md": "[broken](missing/A%2520B.md)\n[long](sub/A%2520B.md)", "sub/A%20B.md": "a"})
		if _, err := Repair(vault, RepairOptions{}); err != nil {
			t.Fatal(err)
		}
		if _, err := Simplify(vault, SimplifyOptions{}); err != nil {
			t.Fatal(err)
		}
		content, _ := os.ReadFile(filepath.Join(vault, "Source.md"))
		if string(content) != "[broken](sub/A%2520B.md)\n[long](sub/A%2520B.md)" {
			t.Fatalf("scan %q", content)
		}
		buildVault(t, vault)
		if got, err := Resolve(vault, "Source.md", "[broken](sub/A%2520B.md)"); err != nil || got.Path != "sub/A%20B.md" {
			t.Fatalf("scan %+v %v", got, err)
		}
	})
}

func TestTableWikiConversionRepresentability(t *testing.T) {
	for _, tt := range []struct {
		name, raw, want string
		inTable         bool
	}{
		{"unsafe self alias in table", `[shown](#H%5C)`, `[shown](#H%5C)`, true},
		{"safe self alias in table", `[shown](#H)`, `[[#H\|shown]]`, true},
		{"escaped pipe in table display", `[foo \| bar](Target.md)`, `[[./Target\|foo \| bar]]`, true},
		{"even trailing backslashes in table", `[shown](#H%5C%5C)`, `[[#H\\\|shown]]`, true},
		{"self without alias in table", `[#H\\](#H%5C)`, `[[#H\]]`, true},
		{"escaped outer terminator is not a link", `[#H\](#H%5C)`, `[#H\](#H%5C)`, true},
		{"self alias outside table", `[shown](#H%5C)`, `[[#H\|shown]]`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := convertInlineMarkdown(t, tt.raw, tt.inTable); got != tt.want {
				t.Fatalf("conversion %q, want %q", got, tt.want)
			}
		})
	}
	raw := `[shown](X%5C.md)`
	if got := convertInlineMarkdown(t, raw, true); got != raw {
		t.Fatalf("unsafe table conversion %q", got)
	}
	if got := rewriteRawLink(`[[X\|shown]]`, "", linkmodel.Wikilink, `Y\.md`, linkmodel.WikilinkStrict, nil, true); got != "" {
		t.Fatalf("unsafe table rewrite %q", got)
	}
	content := "| [shown](#H%5C) |\n| --- |\n"
	links := conversionOccurrences(content, "wikilink")
	if len(links) != 1 || !links[0].InTable() {
		t.Fatalf("self table context %+v", links)
	}
	_, destination := extractMarkdownParts(links[0].RawLink())
	if target, subpath, external := linkparse.MarkdownDestination(destination); target != "" || subpath != `#H\` || external {
		t.Fatalf("self destination %q %q %v", target, subpath, external)
	}
}

func TestInterpretedAddCollateralDisambiguation(t *testing.T) {
	vault := t.TempDir()
	writeInterpretationFiles(t, vault, map[string]string{"Source.md": "[shown](old/A%2520B.md)\n| column |\n| --- |\n| [[X\\|shown]] |\n", "old/A%20B.md": "a", "old/X.md": "x"})
	buildStrictVault(t, vault)
	writeInterpretationFiles(t, vault, map[string]string{"new/A%20B.md": "b", "new/X.md": "y"})
	if _, err := runMutationAdd(t, vault, AddOptions{Files: []string{"new/A%20B.md", "new/X.md"}, AutoDisambiguate: true}); err != nil {
		t.Fatal(err)
	}
	content, _ := os.ReadFile(filepath.Join(vault, "Source.md"))
	if !strings.Contains(string(content), "[shown](old/A%2520B.md)") || !strings.Contains(string(content), `[[old/X\|shown]]`) {
		t.Fatalf("collateral %q", content)
	}
	buildVault(t, vault)
	if got, err := Resolve(vault, "Source.md", "[shown](old/A%2520B.md)"); err != nil || got.Path != "old/A%20B.md" {
		t.Fatalf("collateral %+v %v", got, err)
	}
	if got, err := Resolve(vault, "Source.md", `[[old/X\|shown]]`); err != nil || got.Path != "old/X.md" {
		t.Fatalf("collateral table %+v %v", got, err)
	}
}

func TestBacktickDestinationRewritePreservesRelations(t *testing.T) {
	t.Run("convert retains unrepresentable path and fragment", func(t *testing.T) {
		vault := t.TempDir()
		original := "[path](X%60Y.md)\n[fragment](Plain.md#H%60I)\n"
		writeInterpretationFiles(t, vault, map[string]string{"Source.md": original, "X`Y.md": "x", "Plain.md": "plain"})
		buildStrictVault(t, vault)
		if _, err := Convert(vault, ConvertOptions{ToFormat: "wikilink"}); err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(filepath.Join(vault, "Source.md"))
		if err != nil || string(content) != original {
			t.Fatalf("conversion changed unsupported destinations: %q, %v", content, err)
		}
		buildVault(t, vault)
		for _, tt := range []struct{ raw, path, fragment string }{{"[path](X%60Y.md)", "X`Y.md", ""}, {"[fragment](Plain.md#H%60I)", "Plain.md", "#H`I"}} {
			got, err := Resolve(vault, "Source.md", tt.raw)
			if err != nil || got.Path != tt.path || got.Subpath != tt.fragment {
				t.Fatalf("convert/rebuild %q: %+v, %v", tt.raw, got, err)
			}
		}
	})
	t.Run("markdown move encodes path and fragment", func(t *testing.T) {
		vault := t.TempDir()
		writeInterpretationFiles(t, vault, map[string]string{"Source.md": "[shown](X%60Y.md#H%60I)", "X`Y.md": "x"})
		buildStrictVault(t, vault)
		if _, err := runMutationMove(t, vault, MoveOptions{From: "X`Y.md", To: "Z`Q.md"}); err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(filepath.Join(vault, "Source.md"))
		raw := "[shown](/Z%60Q.md#H%60I)"
		if err != nil || string(content) != raw {
			t.Fatalf("move output %q, %v", content, err)
		}
		buildVault(t, vault)
		got, err := Resolve(vault, "Source.md", raw)
		if err != nil || got.Path != "Z`Q.md" || got.Subpath != "#H`I" {
			t.Fatalf("move/rebuild %+v, %v", got, err)
		}
		outgoing, err := Query(vault, EntrySpec{File: "Source.md"}, QueryOptions{Relations: []string{"outgoing"}})
		if err != nil || len(outgoing.Outgoing) != 1 || outgoing.Outgoing[0].Path != "Z`Q.md" {
			t.Fatalf("outgoing %+v, %v", outgoing, err)
		}
	})
}

func TestFrontmatterBacktickDestinationRewrite(t *testing.T) {
	for _, tt := range []struct {
		name, source, target, from, to, movedSource, oldRaw, raw, subpath string
	}{
		{"double quoted incoming", "---\nrelated: \"[[A]]\"\n---\nbody\n", "A.md", "A.md", "Z`Q.md", "Source.md", "[[A]]", "[[Z`Q]]", ""},
		{"single quoted target and subpath", "---\nrelated: '[[X`Y#H`I|shown]]'\n---\nbody\n", "X`Y.md", "X`Y.md", "Z`Q.md", "Source.md", "[[X`Y#H`I|shown]]", "[[Z`Q#H`I|shown]]", "#H`I"},
		{"moved relative outgoing", "---\nrelated: \"[[./X`Y#H`I|shown]]\"\n---\nbody\n", "X`Y.md", "Source.md", "sub/Source.md", "sub/Source.md", "[[./X`Y#H`I|shown]]", "[[../X`Y#H`I|shown]]", "#H`I"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			vault := newStrictMoveVault(t, map[string]string{"Source.md": tt.source, tt.target: "target\n"})
			beforeDB, err := os.ReadFile(dbPath(vault))
			if err != nil {
				t.Fatal(err)
			}
			if result, err := PlanMoveTemplate(vault, MoveTemplateOptions{From: tt.from, Template: tt.to}); err != nil || len(result.Moved) != 1 {
				t.Fatalf("dry-run: %+v, %v", result, err)
			}
			if afterDB, err := os.ReadFile(dbPath(vault)); err != nil || !reflect.DeepEqual(beforeDB, afterDB) {
				t.Fatal("dry-run changed DB", err)
			}
			if got := readVaultFile(t, vault, "Source.md"); got != tt.source {
				t.Fatal("dry-run changed source", got)
			}
			if _, err := os.Stat(filepath.Join(vault, tt.to)); !os.IsNotExist(err) {
				t.Fatal("dry-run created destination", err)
			}
			if _, err := runMutationMove(t, vault, MoveOptions{From: tt.from, To: tt.to}); err != nil {
				t.Fatal(err)
			}
			if got, want := readVaultFile(t, vault, tt.movedSource), strings.Replace(tt.source, tt.oldRaw, tt.raw, 1); got != want {
				t.Fatalf("source = %q, want %q", got, want)
			}
			wantTarget := tt.to
			if tt.from == "Source.md" {
				wantTarget = tt.target
			}
			check := func() {
				t.Helper()
				edges := queryEdges(t, dbPath(vault), tt.movedSource)
				if len(edges) != 1 || edges[0].rawLink != tt.raw || edges[0].targetKey != vaultpath.Normalize(wantTarget).NoteKey().String() || edges[0].subpath != tt.subpath || edges[0].linkType.String() != "frontmatter_wikilink" {
					t.Fatalf("edges: %+v", edges)
				}
				got, err := Resolve(vault, tt.movedSource, tt.raw)
				if err != nil || got.Path != wantTarget || got.Subpath != tt.subpath {
					t.Fatalf("resolve: %+v, %v", got, err)
				}
			}
			check()
			buildVault(t, vault)
			check()
		})
	}
}

func TestWikiRewritePreflightRejectsWithoutMutation(t *testing.T) {
	for _, tt := range []struct{ name, source, to, wantErr string }{
		{"body hash", "[[A|shown]]\n", "Y#Z.md", "cannot preserve wikilink destination"},
		{"body backtick", "[[A]]\n", "Z`Q.md", "cannot preserve wikilink destination"},
		{"encoded scalar backtick", "---\nrelated: \"\\u005b\\u005bA\\u005d\\u005d\"\n---\n", "Z`Q.md", "correspondence"},
		{"body closing bracket", "[[A]]\n", "B].md", "cannot preserve wikilink destination"},
		{"quoted frontmatter closing bracket", "---\nrelated: \"[[A]]\"\n---\n", "B].md", "cannot preserve wikilink destination"},
	} {
		for _, dryRun := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/dry=%v", tt.name, dryRun), func(t *testing.T) {
				vault := newStrictMoveVault(t, map[string]string{"Source.md": tt.source, "A.md": "target\n"})
				snapshot := func() map[string]string {
					files := map[string]string{}
					if err := filepath.WalkDir(vault, func(path string, entry os.DirEntry, err error) error {
						if err != nil {
							return err
						}
						if entry.IsDir() {
							files[path] = "directory"
							return nil
						}
						content, err := os.ReadFile(path)
						files[path] = string(content)
						return err
					}); err != nil {
						t.Fatal(err)
					}
					return files
				}
				before := snapshot()
				var err error
				if dryRun {
					_, err = PlanMoveTemplate(vault, MoveTemplateOptions{From: "A.md", Template: tt.to})
				} else {
					_, err = runMutationMove(t, vault, MoveOptions{From: "A.md", To: tt.to})
				}
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want %s", err, tt.wantErr)
				}
				if after := snapshot(); !reflect.DeepEqual(before, after) {
					t.Fatalf("rejected move changed vault: before=%v after=%v", before, after)
				}
			})
		}
	}
}

func TestClosingBracketMoveRoundTrip(t *testing.T) {
	original := "[[A#H]]\n[[A|shown]]\n[[A#H]|shown]]\n| column |\n| --- |\n| [[A\\|shown]] |\n---\n"
	vault := newStrictMoveVault(t, map[string]string{"Source.md": original, "A.md": "target\n", "Meta.md": "---\nrelated: '[[A|shown]]'\n---\n"})
	before, err := os.ReadFile(dbPath(vault))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := PlanMoveTemplate(vault, MoveTemplateOptions{From: "A.md", Template: "B].md"}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(dbPath(vault))
	if err != nil || !reflect.DeepEqual(before, after) || readVaultFile(t, vault, "Source.md") != original {
		t.Fatal("dry run mutated source or DB")
	}
	if _, err := runMutationMove(t, vault, MoveOptions{From: "A.md", To: "B].md"}); err != nil {
		t.Fatal(err)
	}
	check := func() {
		for _, tt := range []struct{ source, raw, subpath string }{
			{"Source.md", "[[B]#H]]", "#H"},
			{"Source.md", "[[B]|shown]]", ""},
			{"Source.md", "[[B]#H]|shown]]", "#H]"},
			{"Source.md", `[[B]\|shown]]`, ""},
			{"Meta.md", "[[B]|shown]]", ""},
		} {
			if !strings.Contains(readVaultFile(t, vault, tt.source), tt.raw) {
				t.Fatalf("missing output %s", tt.raw)
			}
			assertEdgeRawLinks(t, vault, tt.source, []string{tt.raw})
			got, err := Resolve(vault, tt.source, tt.raw)
			if err != nil || got.Path != "B].md" || got.Subpath != tt.subpath {
				t.Fatalf("resolve %s: %+v, %v", tt.raw, got, err)
			}
		}
	}
	check()
	buildVault(t, vault)
	check()
}

func TestTableListLikeRowsPreserveWikilinkTargets(t *testing.T) {
	const (
		header = "| H |\n| --- |\n"
		source = "Case.md"
		raw    = `[[Next\|label]]`
	)
	for _, tt := range []struct {
		name, prefix, target, markdown string
		inTable                        bool
		backlinks                      int
	}{
		{"tabbed bullet", "-\t", "note:path:Next.md", "[label](/Next.md)", true, 1},
		{"ten digit ordinal", "2026120301. ", `phantom:name:next\`, "[label](/Next%5C.md)", false, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			vault := filepath.Join(root, "vault")
			locs := Locations{DBPath: filepath.Join(root, "index.sqlite")}
			writeInterpretationFiles(t, vault, map[string]string{
				source:    header + tt.prefix + raw + "\n",
				"Next.md": "# Next\n",
			})
			if _, err := Build(vault, locs); err != nil {
				t.Fatal(err)
			}
			db := openTestDB(t, locs.DBPath)
			defer db.Close()
			var target, indexedRaw string
			var inTable bool
			if err := db.QueryRow(`
				SELECT tn.node_key, e.raw_link, e.in_table
				FROM edges e JOIN nodes sn ON e.source_id = sn.id JOIN nodes tn ON e.target_id = tn.id
				WHERE sn.path = ?`, source).Scan(&target, &indexedRaw, &inTable); err != nil {
				t.Fatal(err)
			}
			if target != tt.target || indexedRaw != raw || inTable != tt.inTable {
				t.Errorf("indexed target, raw link, table context = %q, %q, %t; want %q, %q, %t",
					target, indexedRaw, inTable, tt.target, raw, tt.inTable)
			}
			links, err := Query(vault, EntrySpec{File: "Next.md"}, QueryOptions{
				Relations: []string{FieldQueryBacklinks}, IncludeLocation: true,
			}, locs)
			if err != nil {
				t.Fatal(err)
			}
			if len(links.Backlinks) != tt.backlinks {
				t.Errorf("backlinks = %+v, want %d", links.Backlinks, tt.backlinks)
			} else if tt.backlinks == 1 {
				if got := links.Backlinks[0].Path; got != source {
					t.Errorf("backlink source = %q, want %q", got, source)
				}
				assertLocation(t, links.Backlinks[0], raw, loc(3, 3, 3, 18))
			}
			if _, err := Convert(vault, ConvertOptions{ToFormat: "markdown"}, locs); err != nil {
				t.Fatal(err)
			}
			want := header + tt.prefix + tt.markdown + "\n"
			if got := string(mustReadFile(t, filepath.Join(vault, source))); got != want {
				t.Errorf("converted content = %q, want %q", got, want)
			}
		})
	}
}

func TestTableCellsIsolateMarkdownLabels(t *testing.T) {
	const table = "| A | B |\n| --- | --- |\n"
	const shown = "[shown](Y.md)"
	const wiki = "[[Y]]"
	for _, tc := range []struct {
		name, row string
		shownCol  int
		wikiCol   int
	}{
		{"two slashes", `| [[X\\| [shown](Y.md) ] [[Y]] |`, 10, 26},
		{"open double bracket", `| [[X | [shown](Y.md) ] [[Y]] |`, 9, 25},
		{"open double bracket with no wiki", `| [[X | [shown](Y.md) ] |`, 9, 0},
		{"open single bracket", `| [a | [shown](Y.md) ] |`, 8, 0},
		{"nested label in one cell", `| [a [hidden](Y.md)] |`, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkStrict, linkmodel.WikilinkNearest, linkmodel.WikilinkOff} {
				want := map[string]LinkLocation{}
				if tc.shownCol != 0 {
					want[shown] = *loc(3, tc.shownCol, 3, tc.shownCol+len(shown))
				}
				if tc.wikiCol != 0 && mode.RecognizesWikilinks() {
					want[wiki] = *loc(3, tc.wikiCol, 3, tc.wikiCol+len(wiki))
				}
				content := table + tc.row
				for p := range linkparse.ParseBody(content, mode) {
					for _, occ := range p.Occurrences {
						loc := p.Location(occ.BodyLinkSpan)
						start, end := p.Offset+occ.Start, p.Offset+occ.End
						if expected, ok := want[occ.RawLink()]; !ok || loc != expected || content[start:end] != occ.RawLink() {
							t.Errorf("%s: unexpected %q at %+v, want %+v", mode, occ.RawLink(), loc, want)
						}
						delete(want, occ.RawLink())
					}
				}
				if len(want) != 0 {
					t.Errorf("%s: missing links at %+v", mode, want)
				}
			}
		})
	}
}
