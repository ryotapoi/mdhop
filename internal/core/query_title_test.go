package core

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestQueryTitleSources(t *testing.T) {
	for _, tc := range []struct {
		name, content, title string
	}{
		{"frontmatter before heading", "---\ntitle: '  Document title  '\n---\n# Heading", "Document title"},
		{"CRLF frontmatter and heading", "---\r\ntitle: '  '\r\n---\r\n \t\r\n\u3000# Heading ###\r\nbody", "Heading"},
		{"quoted number", "---\ntitle: '42'\n---\n# Heading", "42"},
		{"numeric value", "---\ntitle: 42\n---\n# Heading", "Heading"},
		{"null value", "---\ntitle: null\n---\n# Heading", "Heading"},
		{"sequence value", "---\ntitle: [First, Second]\n---\n# Heading", "Heading"},
		{"nested title", "---\nmeta:\n  title: Nested\n---\n# Heading", "Heading"},
		{"alias to string", "---\nlabel: &label Title\ntitle: *label\n---\n# Heading", "Title"},
		{"malformed YAML", "---\ntitle: [\n---\n# Heading", "Heading"},
		{"H1 tab separator", "#\tHeading", "Heading"},
		{"H1 literal trailing hashes", "# C##", "C##"},
		{"H1 display text", "# **見出し** [表示名](target.md) ##", "見出し 表示名"},
		{"H1 reference display text", "# [Shown][ref]\n\n[ref]: https://example.com\n", "Shown"},
		{"H1 reference display text with CRLF", "---\r\ntitle: null\r\n---\r\n\r\n# **[Shown][ref]** ##\r\n\r\n# Unselected\r\n\r\n[ref]: https://example.com\r\n", "Shown"},
		{"H1 without display text", "# ![Picture](picture.png)\n# Later", "Note.v2"},
		{"H2 before H1", "## Heading\n# Later", "Note.v2"},
		{"body before H1", "Body\n\n# Later", "Note.v2"},
		{"no required separator", "#Not a heading\n# Later", "Note.v2"},
		{"empty H1", "# ###\n# Later", "Note.v2"},
		{"setext heading", "Heading\n=======", "Note.v2"},
		{"unclosed frontmatter", "---\ntitle: Unclosed\n# Later", "Note.v2"},
		{"empty file", "", "Note.v2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := queryTitle([]byte(tc.content), "directory.with.dot/Note.v2.md"); got != tc.title {
				t.Errorf("title = %q, want %q", got, tc.title)
			}
		})
	}
}

func TestQueryTitleReadsCurrentFile(t *testing.T) {
	vault := locationVault(t, map[string]string{
		"Entry.md":  "[[Target]]",
		"Target.md": "---\ntitle: Old title\n---\n# Old heading\nOld body",
	})
	entry := EntrySpec{File: "Entry.md"}
	opts := QueryOptions{Relations: []string{FieldQueryOutgoing}, IncludeTitle: true, IncludeHeadChars: new(8)}
	writeVaultFile(t, vault, "Target.md", "---\ntitle: Edited title\n---\n# Edited heading\nEdited body")
	r, err := Query(vault, entry, opts)
	if err != nil {
		t.Fatal(err)
	}
	node := previewNode(t, r.Outgoing.Value(), "Target.md")
	if node.Title == nil || *node.Title != "Edited title" || node.Head == nil || *node.Head != "Edited b" {
		t.Fatalf("edited file previews = %+v", node)
	}
	if err := os.Remove(filepath.Join(vault, "Target.md")); err != nil {
		t.Fatal(err)
	}
	opts.IncludeHeadChars = nil
	if _, err := Query(vault, entry, opts); !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("missing title source error = %v", err)
	}
	opts.IncludeTitle = false
	if _, err := Query(vault, entry, opts); err != nil {
		t.Fatalf("query without previews: %v", err)
	}
}
