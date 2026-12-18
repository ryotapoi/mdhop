package core

import (
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ryotapoi/mdhop/internal/indexdb"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestExistingIndexDisappearsBeforeOpen(t *testing.T) {
	for name, open := range map[string]func(disk.Path) error{
		"read": func(path disk.Path) error {
			_, closeIndex, err := openReadIndexAt(path)
			if closeIndex != nil {
				closeIndex()
			}
			return err
		},
		"write": func(path disk.Path) error {
			db, err := openWriteIndexAt(indexfs.FromLocation(path))
			if db != nil {
				db.Close()
			}
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := disk.Join(disk.FromOS(t.TempDir()), "index.sqlite")
			db, err := openSQLiteFixture(indexfs.FromLocation(path))
			if err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(indexdb.InitSchema(db, linkmodel.WikilinkNearest), db.Close()); err != nil {
				t.Fatal(err)
			}
			ConcurrentIndexReplayPoint = func(point string) {
				if point == "index-version" {
					if err := os.Remove(path.String()); err != nil {
						t.Fatal(err)
					}
				}
			}
			t.Cleanup(func() { ConcurrentIndexReplayPoint = nil })

			err = open(path)
			if !errors.Is(err, ErrIndexNotFound) || !errors.Is(err, ErrIndexRequiresRebuild) {
				t.Errorf("open error = %v, want index not found requiring rebuild", err)
			}
			if _, err := disk.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("stat after open = %v, want missing index", err)
			}
		})
	}
}

func TestExistingIndexLiteralPathSupportsReadsAndWrites(t *testing.T) {
	path := disk.Join(disk.FromOS(t.TempDir()), "index%3F#mode=ro&other.sqlite")
	db, err := openSQLiteFixture(indexfs.FromLocation(path))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(indexdb.InitSchema(db, linkmodel.WikilinkNearest), db.Close()); err != nil {
		t.Fatal(err)
	}
	writer, err := openWriteIndexAt(indexfs.FromLocation(path))
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	write, err := writer.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer write.Rollback()
	if _, err := upsertNote(write, "a.md", "a", fileSignature{}, 1); err != nil {
		t.Fatal(err)
	}
	if err := write.Commit(); err != nil {
		t.Fatal(err)
	}
	tx, closeIndex, err := openReadIndexAt(path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeIndex()
	if _, err := getNodeID(tx, vaultpath.Normalize("a.md").NoteKey()); err != nil {
		t.Fatal(err)
	}
	var id int64
	err = tx.QueryRow("INSERT INTO nodes (node_key, type, name) VALUES ('N:b.md', ?, 'b') RETURNING id", linkmodel.NodeTypeNote).Scan(&id)
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) || sqliteErr.Code()&0xff != sqlite3.SQLITE_READONLY {
		t.Fatalf("write through read-only index = %v, want SQLITE_READONLY", err)
	}
}

func TestListDirNodesByType_LiteralPrefix(t *testing.T) {
	db := newTestDB(t)
	for _, node := range []struct {
		path   string
		typ    linkmodel.NodeType
		exists int
	}{
		{"docs/a.md", linkmodel.NodeTypeNote, 1},
		{"docs/sub/b.md", linkmodel.NodeTypeNote, 1},
		{"Docs/c.md", linkmodel.NodeTypeNote, 1},
		{"docs-extra/d.md", linkmodel.NodeTypeNote, 1},
		{"other/docs/e.md", linkmodel.NodeTypeNote, 1},
		{"docs", linkmodel.NodeTypeNote, 1},
		{"docs/missing.md", linkmodel.NodeTypeNote, 0},
		{"docs/image.png", linkmodel.NodeTypeAsset, 1},
		{"Docs/other.png", linkmodel.NodeTypeAsset, 1},
		{"docs/missing.png", linkmodel.NodeTypeAsset, 0},
		{"docs/phantom.md", linkmodel.NodeTypePhantom, 1},
		{"資料/é/a.md", linkmodel.NodeTypeNote, 1},
		{"資料/É/b.md", linkmodel.NodeTypeNote, 1},
		{"資料/é-extra/c.md", linkmodel.NodeTypeNote, 1},
		{"100%_done/a.md", linkmodel.NodeTypeNote, 1},
		{"100%_done/sub/b.md", linkmodel.NodeTypeNote, 1},
		{"100xxdone/c.md", linkmodel.NodeTypeNote, 1},
		{"100%xdone/d.md", linkmodel.NodeTypeNote, 1},
		{"100%_done-extra/e.md", linkmodel.NodeTypeNote, 1},
	} {
		if _, err := db.Exec(`INSERT INTO nodes (node_key, type, name, path, exists_flag) VALUES (?, ?, ?, ?, ?)`,
			string(node.typ)+":"+node.path, node.typ, node.path, node.path, node.exists); err != nil {
			t.Fatalf("insert %q: %v", node.path, err)
		}
	}

	for _, tc := range []struct {
		name, prefix string
		typ          linkmodel.NodeType
		want         []string
	}{
		{"lowercase notes", "docs", linkmodel.NodeTypeNote, []string{"docs/a.md", "docs/sub/b.md"}},
		{"uppercase notes", "Docs", linkmodel.NodeTypeNote, []string{"Docs/c.md"}},
		{"assets", "docs", linkmodel.NodeTypeAsset, []string{"docs/image.png"}},
		{"unicode", "資料/é", linkmodel.NodeTypeNote, []string{"資料/é/a.md"}},
		{"wildcard characters", "100%_done", linkmodel.NodeTypeNote, []string{"100%_done/a.md", "100%_done/sub/b.md"}},
		{"unregistered prefix", "DOCS", linkmodel.NodeTypeNote, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := listDirNodesByType(db, tc.prefix, tc.typ)
			if err != nil {
				t.Fatal(err)
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("paths = %v, want %v", got, tc.want)
			}
		})
	}
}

func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dbp := filepath.Join(t.TempDir(), "test.db")
	db, err := openSQLiteFixture(indexfs.FromLocation(disk.FromOS(dbp)))
	if err != nil {
		t.Fatalf("openSQLiteFixture failed: %v", err)
	}
	if err := indexdb.InitSchema(db, linkmodel.WikilinkStrict); err != nil {
		db.Close()
		t.Fatalf("indexdb.InitSchema failed: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestUpsertNodes_ConflictReturnsExistingIDAfterOtherInsert(t *testing.T) {
	db := newTestDB(t)

	note, err := upsertNote(db, "a.md", "a", fileSignature{mtimeNS: 100 * 1000000000}, 1)
	if err != nil {
		t.Fatal(err)
	}
	tag, err := upsertTag(db, "Topic")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := upsertNote(db, "b.md", "b", fileSignature{mtimeNS: 100 * 1000000000}, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := upsertPhantom(db, "missing"); err != nil {
		t.Fatal(err)
	}

	if got, err := upsertNote(db, "a.md", "a-renamed", fileSignature{mtimeNS: 200 * 1000000000}, 2); err != nil || got != note {
		t.Fatalf("note upsert = %d, %v; want %d", got, err, note)
	}
	if got, err := upsertTag(db, "topic"); err != nil || got != tag {
		t.Fatalf("tag upsert = %d, %v; want %d", got, err, tag)
	}

	var noteName string
	var mtime int64
	var lines int
	if err := db.QueryRow("SELECT name, mtime, lines FROM nodes WHERE id = ?", note).Scan(&noteName, &mtime, &lines); err != nil {
		t.Fatal(err)
	}
	if noteName != "a-renamed" || mtime != 200 || lines != 2 {
		t.Fatalf("updated note name, mtime, lines = %q, %d, %d; want a-renamed, 200, 2", noteName, mtime, lines)
	}
	var name string
	if err := db.QueryRow("SELECT name FROM nodes WHERE id = ?", tag).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != "Topic" {
		t.Fatalf("tag name = %q, want original case %q", name, "Topic")
	}
}

func intPtr(v int) *int {
	return &v
}

func TestIndexedMtimeRoundsDownBeforeEpoch(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "index.sqlite"))
	defer db.Close()
	if err := indexdb.InitSchema(db, linkmodel.WikilinkStrict); err != nil {
		t.Fatal(err)
	}
	id, err := upsertNote(db, "note.md", "note", fileSignature{mtimeNS: -1}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var seconds int64
	if err := db.QueryRow("SELECT mtime FROM nodes WHERE id = ?", id).Scan(&seconds); err != nil || seconds != -1 {
		t.Fatalf("pre-epoch seconds = %d, error = %v, want -1", seconds, err)
	}
}

func TestDeleteMetaByNode(t *testing.T) {
	db := newTestDB(t)

	node1, err := upsertNote(db, "a.md", "a", fileSignature{mtimeNS: 100 * 1000000000}, 0)
	if err != nil {
		t.Fatalf("upsertNote 1: %v", err)
	}
	node2, err := upsertNote(db, "b.md", "b", fileSignature{mtimeNS: 100 * 1000000000}, 0)
	if err != nil {
		t.Fatalf("upsertNote 2: %v", err)
	}

	if err := insertMeta(db, node1, "key1", "v1", 2, "v1", "string"); err != nil {
		t.Fatal(err)
	}
	if err := insertMeta(db, node1, "key2", "v2", 3, "v2", "string"); err != nil {
		t.Fatal(err)
	}
	if err := insertMeta(db, node2, "key1", "v1", 2, "v1", "string"); err != nil {
		t.Fatal(err)
	}

	if err := deleteMetaByNode(db, node1); err != nil {
		t.Fatalf("deleteMetaByNode: %v", err)
	}

	var count1, count2 int
	if err := db.QueryRow("SELECT COUNT(*) FROM meta WHERE node_id = ?", node1).Scan(&count1); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT COUNT(*) FROM meta WHERE node_id = ?", node2).Scan(&count2); err != nil {
		t.Fatal(err)
	}
	if count1 != 0 {
		t.Fatalf("expected 0 meta rows for node1, got %d", count1)
	}
	if count2 != 1 {
		t.Fatalf("expected 1 meta row for node2, got %d", count2)
	}
}

func TestQueryMetaByNode(t *testing.T) {
	db := newTestDB(t)

	nodeID, err := upsertNote(db, "docs/hello.md", "hello", fileSignature{mtimeNS: 100 * 1000000000}, 0)
	if err != nil {
		t.Fatalf("upsertNote: %v", err)
	}

	if err := insertMeta(db, nodeID, "date", "2024-01-15", 2, "2024-01-15", "date"); err != nil {
		t.Fatal(err)
	}
	if err := insertMeta(db, nodeID, "tags", "cli", 3, "cli", "string"); err != nil {
		t.Fatal(err)
	}
	if err := insertMeta(db, nodeID, "tags", "go", 4, "go", "string"); err != nil {
		t.Fatal(err)
	}
	if err := insertMeta(db, nodeID, "weight", "42", 5, "0000000042", "number"); err != nil {
		t.Fatal(err)
	}

	rows, err := queryMetaByNode(db, nodeID)
	if err != nil {
		t.Fatalf("queryMetaByNode: %v", err)
	}

	if len(rows) != 4 {
		t.Fatalf("expected 4 rows, got %d", len(rows))
	}

	expected := []MetaRow{
		{Key: "date", Value: "2024-01-15", SortValue: "2024-01-15", ValueType: "date"},
		{Key: "tags", Value: "cli", SortValue: "cli", ValueType: "string"},
		{Key: "tags", Value: "go", SortValue: "go", ValueType: "string"},
		{Key: "weight", Value: "42", SortValue: "0000000042", ValueType: "number"},
	}
	for i, exp := range expected {
		got := rows[i]
		if got != exp {
			t.Errorf("row %d: expected %+v, got %+v", i, exp, got)
		}
	}

	node2, err := upsertNote(db, "empty.md", "empty", fileSignature{mtimeNS: 100 * 1000000000}, 0)
	if err != nil {
		t.Fatal(err)
	}
	rows2, err := queryMetaByNode(db, node2)
	if err != nil {
		t.Fatalf("queryMetaByNode empty: %v", err)
	}
	if len(rows2) != 0 {
		t.Fatalf("expected 0 rows for empty node, got %d", len(rows2))
	}
}

func openSQLiteFixture(path indexfs.Path) (*sql.DB, error) {
	absolute, err := disk.Abs(path.Disk())
	if err != nil {
		return nil, err
	}
	params := url.Values{"_pragma": {"busy_timeout(5000)"}, "mode": {"rwc"}}
	uri := url.URL{Scheme: "file", Path: absolute.String(), RawQuery: params.Encode()}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	return db, nil
}
