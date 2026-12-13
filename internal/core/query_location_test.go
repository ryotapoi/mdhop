package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func locationVault(t *testing.T, files map[string]string) string {
	t.Helper()
	return locationVaultWithBuild(t, files, buildForQuery)
}

func strictLocationVault(t *testing.T, files map[string]string) string {
	t.Helper()
	return locationVaultWithBuild(t, files, buildStrictVault)
}

func locationVaultWithBuild(t *testing.T, files map[string]string, build func(*testing.T, string)) string {
	t.Helper()
	vault := t.TempDir()
	for path, content := range files {
		writeVaultFile(t, vault, path, content)
	}
	build(t, vault)
	return vault
}

func loc(startLine, startColumn, endLine, endColumn int) *LinkLocation {
	return &LinkLocation{Start: LinkPosition{Line: startLine, Column: startColumn}, End: LinkPosition{Line: endLine, Column: endColumn}}
}

func assertLocation(t *testing.T, node QueryNode, raw string, want *LinkLocation) {
	t.Helper()
	if node.RawLink != raw {
		t.Fatalf("%s raw=%q, want %q", node.Path, node.RawLink, raw)
	}
	if (node.Location == nil) != (want == nil) || node.Location != nil && *node.Location != *want {
		t.Fatalf("%s location=%+v, want %+v", node.Path, node.Location, want)
	}
}

func TestQueryIncludeLocationBacklinks(t *testing.T) {
	vault := locationVault(t, map[string]string{
		"E.md":         "# E\n",
		"Other.md":     "# Other\n",
		"FM.md":        "---\ntitle: é\n---\nあい [[E]] x [[E]]\n",
		"CRLF.md":      "---\r\na: 1\r\n---\r\nx\r\n[[E]]\r\n",
		"Multi.md":     "[see\nthis](E.md)\n",
		"Code.md":      "`[[E]]` [[E]]\n",
		"CodeAlias.md": "Lead\nあ [[E|`猫`]] [[E|`犬`]]\n",
		"Mixed.md":     "[x](E.md) [[E]]\n",
		"Literal.md":   "[x](0[[E]]0.md) [[E]]\n",
		"FMFirst.md":   "---\nrel: \"[[E]]\"\n---\nbody [[E]]\n",
		"Paragraph.md": "[[Other]]\n\n[[E]]\n",
		"InlineRef.md": "[guide](Other.md) [guide]\n\n[guide]: E.md\n",
		"Escaped.md":   "\\[guide] [guide]\n\n[guide]: E.md\n",
		"Nested.md":    "[[Other|[[E]]]] [[E]]\n",
		"CodeRef.md":   "[see `code`][guide]\n\n[guide]: E.md\n",
		"Table.md":     "> >\t| A | B |\r\n>> | --- | --- |\r\n > >\t| 猫 [[X | [shown](E.md) ] |\r\n",
	})
	r, err := Query(vault, EntrySpec{File: "E.md"}, QueryOptions{Relations: []string{FieldQueryBacklinks}, IncludeLocation: true})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		path string
		raw  string
		want *LinkLocation
	}{
		{"FM.md", "[[E]]", loc(4, 4, 4, 9)},
		{"CRLF.md", "[[E]]", loc(5, 1, 5, 6)},
		{"Multi.md", "[see\nthis](E.md)", loc(1, 1, 2, 12)},
		{"Code.md", "[[E]]", loc(1, 9, 1, 14)},
		{"CodeAlias.md", "[[E|`猫`]]", loc(2, 3, 2, 12)},
		{"Mixed.md", "[x](E.md)", loc(1, 1, 1, 10)},
		{"Literal.md", "[[E]]", loc(1, 17, 1, 22)},
		{"FMFirst.md", "[[E]]", nil},
		{"Paragraph.md", "[[E]]", loc(3, 1, 3, 6)},
		{"InlineRef.md", "[guide]", loc(1, 19, 1, 26)},
		{"Escaped.md", "[guide]", loc(1, 10, 1, 17)},
		{"Nested.md", "[[E]]", loc(1, 17, 1, 22)},
		{"CodeRef.md", "[see `code`][guide]", loc(1, 1, 1, 20)},
		{"Table.md", "[shown](E.md)", loc(3, 16, 3, 29)},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			assertLocation(t, previewNode(t, r.Backlinks.Value(), tc.path), tc.raw, tc.want)
		})
	}
}

func TestQueryIncludeLocationTagSkipsWikilinkSubpath(t *testing.T) {
	vault := locationVault(t, map[string]string{
		"E.md": "# E\n",
		"T.md": "[[E#tag]] #tags #tag\n",
	})
	r, err := Query(vault, EntrySpec{Tag: "tag"}, QueryOptions{Relations: []string{FieldQueryBacklinks}, IncludeLocation: true})
	if err != nil {
		t.Fatal(err)
	}
	assertLocation(t, previewNode(t, r.Backlinks.Value(), "T.md"), "#tag", loc(1, 17, 1, 21))
}

func TestQueryIncludeLocationTagsInTableCells(t *testing.T) {
	vault := strictLocationVault(t, map[string]string{
		"Source.md": "| A | B |\n| --- | --- |\n" +
			"| # prose #lost | #kept |\n" +
			"| [[Target]] # prose #lostAfterLink | #keptToo |\n" +
			"\n# prose #outside\n[[Target]] # prose #maskedOutside\n",
		"Target.md": "# Target\n",
	})
	options := QueryOptions{Relations: []string{FieldQueryBacklinks}, IncludeLocation: true}
	for _, tc := range []struct {
		tag  string
		want *LinkLocation
	}{
		{"lost", loc(3, 11, 3, 16)},
		{"kept", loc(3, 19, 3, 24)},
		{"lostAfterLink", loc(4, 22, 4, 36)},
		{"keptToo", loc(4, 39, 4, 47)},
	} {
		t.Run(tc.tag, func(t *testing.T) {
			result, err := Query(vault, EntrySpec{Tag: tc.tag}, options)
			if err != nil {
				t.Fatal(err)
			}
			assertLocation(t, previewNode(t, result.Backlinks.Value(), "Source.md"), "#"+tc.tag, tc.want)
		})
	}
	for _, tag := range []string{"outside", "maskedOutside"} {
		if _, err := Query(vault, EntrySpec{Tag: tag}, options); !errors.Is(err, ErrEntryNotFound) {
			t.Errorf("query %s = %v, want %v", tag, err, ErrEntryNotFound)
		}
	}
}

func TestQueryIncludeLocationParagraphInlineCode(t *testing.T) {
	vault := strictLocationVault(t, map[string]string{
		"E.md":      "",
		"Wiki.md":   "前 `[[E]]\r\n後 [[E]]` [[E]]\r\n",
		"Inline.md": "前 `[x](E.md)\r\n後 [x](E.md)` [x](E.md)\r\n",
		"Tag.md":    "前 ` #tag\r\n後 #tag ` #tag\r\n",
	})
	options := QueryOptions{Relations: []string{FieldQueryBacklinks}, IncludeLocation: true}
	links, err := Query(vault, EntrySpec{File: "E.md"}, options)
	if err != nil {
		t.Fatal(err)
	}
	assertLocation(t, previewNode(t, links.Backlinks.Value(), "Wiki.md"), "[[E]]", loc(2, 10, 2, 15))
	assertLocation(t, previewNode(t, links.Backlinks.Value(), "Inline.md"), "[x](E.md)", loc(2, 14, 2, 23))
	tags, err := Query(vault, EntrySpec{Tag: "tag"}, options)
	if err != nil {
		t.Fatal(err)
	}
	assertLocation(t, previewNode(t, tags.Backlinks.Value(), "Tag.md"), "#tag", loc(2, 10, 2, 14))
	if _, err := runMutationMove(t, vault, MoveOptions{From: "E.md", To: "F.md"}); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"Wiki.md":   "前 `[[E]]\r\n後 [[E]]` [[F]]\r\n",
		"Inline.md": "前 `[x](E.md)\r\n後 [x](E.md)` [x](/F.md)\r\n",
	} {
		if got := readVaultFile(t, vault, path); got != want {
			t.Errorf("%s after move = %q, want %q", path, got, want)
		}
	}
}

func TestQueryIncludeLocationTagKeepsEmptyLevels(t *testing.T) {
	vault := locationVault(t, map[string]string{
		"Leaves.md":          "#a/b #a//b\n",
		"TrailingSlash.md":   "#a/ #a//b\n",
		"TrailingSlashes.md": "#a// #a///b\n",
	})
	for _, tc := range []struct {
		tag  string
		raw  string
		want map[string]*LinkLocation
	}{
		{"a", "#a", map[string]*LinkLocation{
			"Leaves.md": loc(1, 1, 1, 3), "TrailingSlash.md": loc(1, 1, 1, 3), "TrailingSlashes.md": loc(1, 1, 1, 3),
		}},
		{"a/", "#a/", map[string]*LinkLocation{
			"Leaves.md": loc(1, 6, 1, 9), "TrailingSlash.md": loc(1, 5, 1, 8), "TrailingSlashes.md": loc(1, 6, 1, 9),
		}},
		{"#a//", "#a//", map[string]*LinkLocation{"TrailingSlashes.md": loc(1, 6, 1, 10)}},
		{"#a/b", "#a/b", map[string]*LinkLocation{"Leaves.md": loc(1, 1, 1, 5)}},
		{"a//b", "#a//b", map[string]*LinkLocation{"Leaves.md": loc(1, 6, 1, 11), "TrailingSlash.md": loc(1, 5, 1, 10)}},
		{"a///b", "#a///b", map[string]*LinkLocation{"TrailingSlashes.md": loc(1, 6, 1, 12)}},
	} {
		t.Run(tc.tag, func(t *testing.T) {
			r, err := Query(vault, EntrySpec{Tag: tc.tag}, QueryOptions{Relations: []string{FieldQueryBacklinks}, IncludeLocation: true})
			if err != nil {
				t.Fatal(err)
			}
			if r.Entry.Type != linkmodel.NodeTypeTag || r.Entry.Name != tc.raw || len(r.Backlinks.Value()) != len(tc.want) {
				t.Fatalf("entry=%+v backlinks=%+v, want tag %q and %d backlinks", r.Entry, r.Backlinks.Value(), tc.raw, len(tc.want))
			}
			for path, want := range tc.want {
				assertLocation(t, previewNode(t, r.Backlinks.Value(), path), tc.raw, want)
			}
		})
	}
}

func TestQueryIncludeLocationTagWithInvalidUTF8(t *testing.T) {
	vault := locationVault(t, map[string]string{"Note.md": "x #caf\xe9\xff y #ok\n"})
	for _, tc := range []struct {
		tag  string
		raw  string
		want *LinkLocation
	}{
		{"caf��", "#caf��", loc(1, 3, 1, 9)},
		{"ok", "#ok", loc(1, 12, 1, 15)},
	} {
		r, err := Query(vault, EntrySpec{Tag: tc.tag}, QueryOptions{Relations: []string{FieldQueryBacklinks}, IncludeLocation: true})
		if err != nil {
			t.Fatal(err)
		}
		assertLocation(t, previewNode(t, r.Backlinks.Value(), "Note.md"), tc.raw, tc.want)
	}
}

func TestQueryIncludeLocationTwoHopRelation(t *testing.T) {
	vault := locationVault(t, map[string]string{
		"X.md": "[[V]]\n",
		"Y.md": "---\na: 1\n---\nsee [[V|v]]\n",
		"V.md": "# V\n",
	})
	r, err := Query(vault, EntrySpec{File: "X.md"}, QueryOptions{IncludeLocation: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.TwoHop.Value()) != 1 || r.TwoHop.Value()[0].Path != "Y.md" {
		t.Fatalf("twohop=%+v", r.TwoHop.Value())
	}
	assertLocation(t, r.TwoHop.Value()[0].QueryNode, "", nil)
	assertLocation(t, previewNode(t, r.TwoHop.Value()[0].Relation, "V.md"), "[[V|v]]", loc(4, 5, 4, 12))
	for _, node := range r.Outgoing.Value() {
		assertLocation(t, node, "", nil)
	}
}

func TestQueryIncludeLocationChangedSourcesKeepRawLink(t *testing.T) {
	vault := locationVault(t, map[string]string{
		"E.md":          "# E\n",
		"Deleted.md":    "[[E]]\n",
		"Touched.md":    "[[E|`code`]]\n",
		"Kept.md":       "[[E]]\n",
		"Replaced/A.md": "[[E]]\n",
	})
	if err := os.Remove(filepath.Join(vault, "Deleted.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(vault, "Replaced")); err != nil {
		t.Fatal(err)
	}
	writeVaultFile(t, vault, "Replaced", "regular file\n")
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(vault, "Touched.md"), later, later); err != nil {
		t.Fatal(err)
	}
	r, err := Query(vault, EntrySpec{File: "E.md"}, QueryOptions{Relations: []string{FieldQueryBacklinks}, IncludeLocation: true})
	if err != nil {
		t.Fatal(err)
	}
	assertLocation(t, previewNode(t, r.Backlinks.Value(), "Deleted.md"), "[[E]]", nil)
	assertLocation(t, previewNode(t, r.Backlinks.Value(), "Replaced/A.md"), "[[E]]", nil)
	assertLocation(t, previewNode(t, r.Backlinks.Value(), "Touched.md"), "[[E|`code`]]", nil)
	assertLocation(t, previewNode(t, r.Backlinks.Value(), "Kept.md"), "[[E]]", loc(1, 1, 1, 6))
}

func TestQueryIncludeLocationMatchesIndexedOccurrence(t *testing.T) {
	const original = "[ref]\n\n[ref]: E.md#one\n"
	const paddedSize = 64
	indexedTime := time.Unix(1700000000, 100000000)
	sameSecond := indexedTime.Add(100 * time.Millisecond)
	cases := []struct {
		name    string
		content string
		mtime   time.Time
		want    *LinkLocation
	}{
		{"unchanged", original, indexedTime, loc(1, 1, 1, 6)},
		{"shifted column with equal signature", "前 [ref]\n\n[ref]: E.md#one\n", indexedTime, loc(1, 3, 1, 8)},
		{"different mtime within same second", original, sameSecond, nil},
		{"different mtime second", original, indexedTime.Add(time.Second), nil},
		{"different kind", "[ref](E.md#one)\n\n[ref]: E.md#one\n", indexedTime, nil},
		{"different start line", "\n" + original, indexedTime, nil},
		{"different raw link", "[see][ref]\n\n[ref]: E.md#one\n", indexedTime, nil},
		{"different reference file", "[ref]\n\n[ref]: F.md#one\n", indexedTime, nil},
		{"different reference fragment", "[ref]\n\n[ref]: E.md#two\n", indexedTime, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			writeVaultFile(t, vault, "A.md", original+strings.Repeat(" ", paddedSize-len(original)))
			writeVaultFile(t, vault, "E.md", "")
			writeVaultFile(t, vault, "F.md", "")
			writeVaultFile(t, vault, "X.md", "[[E]]\n")
			path := filepath.Join(vault, "A.md")
			if err := os.Chtimes(path, indexedTime, indexedTime); err != nil {
				t.Fatal(err)
			}
			buildForQuery(t, vault)
			writeVaultFile(t, vault, "A.md", tc.content+strings.Repeat(" ", paddedSize-len(tc.content)))
			if err := os.Chtimes(path, tc.mtime, tc.mtime); err != nil {
				t.Fatal(err)
			}
			assertBacklinkAndTwoHopLocation(t, vault, "A.md", "E.md", "[ref]", tc.want)
		})
	}
}

func TestQueryIncludeLocationAfterMovingNestedWikilink(t *testing.T) {
	vault := strictLocationVault(t, map[string]string{
		"A.md":    "[outer [[Old]]](Kept.md)\n",
		"Kept.md": "",
		"Old.md":  "",
		"X.md":    "[[Old]] [[Kept]]\n",
	})
	if _, err := runMutationMove(t, vault, MoveOptions{From: "Old.md", To: "New.md"}); err != nil {
		t.Fatal(err)
	}
	assertBacklinkAndTwoHopLocation(t, vault, "A.md", "New.md", "[[New]]", loc(1, 8, 1, 15))
	assertBacklinkAndTwoHopLocation(t, vault, "A.md", "Kept.md", "[outer [[New]]](Kept.md)", loc(1, 1, 1, 25))
}

func assertBacklinkAndTwoHopLocation(t *testing.T, vault, source, target, raw string, want *LinkLocation) {
	t.Helper()
	t.Run(target+"/backlink", func(t *testing.T) {
		r, err := Query(vault, EntrySpec{File: target}, QueryOptions{Relations: []string{FieldQueryBacklinks}, IncludeLocation: true})
		if err != nil {
			t.Fatal(err)
		}
		assertLocation(t, previewNode(t, r.Backlinks.Value(), source), raw, want)
	})
	t.Run(target+"/two-hop", func(t *testing.T) {
		r, err := Query(vault, EntrySpec{File: "X.md"}, QueryOptions{Relations: []string{FieldQueryTwoHop}, IncludeLocation: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, node := range r.TwoHop.Value() {
			if node.Path == source {
				assertLocation(t, previewNode(t, node.Relation, target), raw, want)
				return
			}
		}
		t.Fatalf("missing two-hop target %s in %+v", source, r.TwoHop.Value())
	})
}

func TestQueryWithoutIncludeLocationDoesNotReadSources(t *testing.T) {
	vault := locationVault(t, map[string]string{
		"E.md": "# E\n",
		"A.md": "[[E]]\n",
	})
	if err := os.Remove(filepath.Join(vault, "A.md")); err != nil {
		t.Fatal(err)
	}
	r, err := Query(vault, EntrySpec{File: "E.md"}, QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	assertLocation(t, previewNode(t, r.Backlinks.Value(), "A.md"), "", nil)
}

func TestQueryLocationNeedsPositiveLineAndBodyLink(t *testing.T) {
	for _, tc := range []struct {
		name string
		edge locationEdge
		want bool
	}{
		{"body with line", locationEdge{linkType: linkmodel.Wikilink, lineStart: 2}, true},
		{"body without line", locationEdge{linkType: linkmodel.Wikilink}, false},
		{"frontmatter with line", locationEdge{linkType: linkmodel.FrontmatterWikilink, lineStart: 2}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := locationNeedsBody([]locationEdge{tc.edge}); got != tc.want {
				t.Errorf("needs the body = %v, want %v", got, tc.want)
			}
		})
	}
}
