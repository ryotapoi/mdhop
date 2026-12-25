package core

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func TestIndexSchemaChecksFrontmatterKeys(t *testing.T) {
	vault := t.TempDir()
	loc := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
	const source = "Source.md"
	writeInterpretationFiles(t, vault, map[string]string{
		source:       "---\nrelated: '[[Target]]'\npath: Target\ntags: fm-tag\n'': '[[Target]]'\n---\n[[Target]] #body-tag\n",
		"Target.md":  "",
		"mdhop.toml": "[meta]\nlink_keys = ['path']\n",
	})
	if _, err := Build(vault, loc); err != nil {
		t.Fatal(err)
	}
	checkKeys := func() {
		t.Helper()
		db := openTestDB(t, loc.DBPath)
		defer db.Close()
		got := indexRowsJSON(t, db, "SELECT link_type, frontmatter_key FROM edges ORDER BY link_type, frontmatter_key")
		want := []string{
			`["frontmatter","tags"]`,
			`["frontmatter_path","path"]`,
			`["frontmatter_wikilink",null]`,
			`["frontmatter_wikilink","related"]`,
			`["tag",null]`,
			`["wikilink",null]`,
		}
		if !slices.Equal(got, want) {
			t.Fatalf("stored keys = %v, want %v", got, want)
		}
	}
	checkKeys()
	if _, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{source}}, loc); err != nil {
		t.Fatal(err)
	}
	checkKeys()

	db := openTestDB(t, loc.DBPath)
	defer db.Close()
	for _, kind := range linkmodel.Where(func(linkmodel.LinkType) bool { return true }) {
		t.Run(kind.String(), func(t *testing.T) {
			for _, key := range []any{nil, "", "related"} {
				_, err := db.Exec(`INSERT INTO edges(source_id, target_id, link_type, raw_link, frontmatter_key)
					SELECT source_id, target_id, ?, raw_link, ? FROM edges LIMIT 1`, kind.String(), key)
				if key != "" && (key == nil || !kind.Body()) {
					if err != nil {
						t.Fatalf("insert with key %v: %v", key, err)
					}
					continue
				}
				var sqliteErr *sqlite.Error
				if !errors.As(err, &sqliteErr) || sqliteErr.Code() != sqlite3.SQLITE_CONSTRAINT_CHECK {
					t.Errorf("insert with key %v: got %v, want SQLITE_CONSTRAINT_CHECK", key, err)
				}
			}
		})
	}
}
