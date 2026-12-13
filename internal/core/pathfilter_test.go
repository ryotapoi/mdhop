package core

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
)

func TestGlobMatchSQLiteEquivalenceForAcceptedPatterns(t *testing.T) {
	db, err := sql.Open("sqlite", fmt.Sprintf("file:%s", filepath.Join(t.TempDir(), "glob.sqlite")))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	cases := []struct {
		pattern string
		s       string
	}{
		{"a.md", "a.md"},
		{"a.md", "b.md"},
		{"", ""},
		{"", "a"},
		{"a", ""},
		{"A.md", "a.md"},
		{"notes/A.md", "notes/A.md"},
		{"*", ""},
		{"*", "a/b.md"},
		{"*.md", "a.md"},
		{"*.md", "a.png"},
		{"*.md", "notes/a.md"},
		{"notes/*", "notes/a.md"},
		{"notes/*", "notes/sub/a.md"},
		{"notes/*", "other/a.md"},
		{"notes/*", "notes/"},
		{"notes/*", "notes"},
		{"a*b*c", "aXbYc"},
		{"a*b*c", "abc"},
		{"a*b*c", "aXbY"},
		{"*a*a?b", "aaaaxb"},
		{"*a*a?b", "aaaxab"},
		{"*a*a", "aaa"},
		{"**", "anything"},
		{"a*", "a"},
		{"*a", "a"},
		{"*a*", "bab"},
		{"?.md", "a.md"},
		{"?.md", "ab.md"},
		{"?.md", ".md"},
		{"a?c", "abc"},
		{"a?c", "ac"},
		{"a?c", "a/c"},
		{"notes/*/deep?.md", "notes/x/deep1.md"},
		{"notes/*/deep?.md", "notes/x/y/deep1.md"},
		{"notes/*/deep?.md", "notes/x/deep.md"},
		{"?.md", "あ.md"},
		{"??.md", "あ.md"},
		{"メモ*", "メモ帳.md"},
		{"メモ?", "メモ帳"},
		{"archive/*", "archive/2024/note.md"},
		{"*/drafts/*", "work/drafts/a.md"},
		{"*/drafts/*", "drafts/a.md"},
	}

	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s_vs_%s", tc.pattern, tc.s), func(t *testing.T) {
			goGot := globMatch(tc.pattern, tc.s)

			sqlGot := sqliteGlobOracle(t, db, tc.pattern, tc.s)

			if goGot != sqlGot {
				t.Errorf("globMatch(%q, %q) = %v, SQLite GLOB = %v", tc.pattern, tc.s, goGot, sqlGot)
			}
		})
	}
}
