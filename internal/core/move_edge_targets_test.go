package core

import (
	"database/sql"
	"fmt"
	"testing"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func TestMovedEdgeTargetsPreserveLookupMeaning(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := indexdb.InitSchema(db, linkmodel.WikilinkStrict); err != nil {
		t.Fatal(err)
	}
	for i, path := range []any{"Source.md", "First.md", "Second.md", nil} {
		if _, err := db.Exec(`INSERT INTO nodes (id,node_key,type,name,path) VALUES (?,?,?,?,?)`, i+1, fmt.Sprint(i), linkmodel.NodeTypeNote, fmt.Sprint(i), path); err != nil {
			t.Fatal(err)
		}
	}
	fixtures := []struct {
		target int
		raw    string
		line   any
		table  int
		kind   linkmodel.LinkType
	}{
		{3, "[[same]]", 2, 0, linkmodel.Wikilink}, {2, "[[same]]", 3, 0, linkmodel.Tag},
		{4, "[[missing]]", 4, 0, linkmodel.Markdown}, {3, "[[other]]", 1, 0, linkmodel.FrontmatterWikilink},
		{2, "[[repeat]]", 5, 0, linkmodel.Wikilink}, {2, "[[repeat]]", 5, 0, linkmodel.Markdown},
		{2, "[[null-line]]", nil, 0, linkmodel.Wikilink},
	}
	for _, f := range fixtures {
		if _, err := db.Exec(`INSERT INTO edges(source_id,target_id,raw_link,line_start,in_table,link_type) VALUES(1,?,?,?,?,?)`, f.target, f.raw, f.line, f.table, f.kind); err != nil {
			t.Fatal(err)
		}
	}
	targets, err := loadMovedEdgeTargets(db, 1)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		key  movedEdgeKey
		want string
	}{
		{movedEdgeKey{"[[same]]", 2, false, ""}, "Second.md"},
		{movedEdgeKey{"[[same]]", 3, false, ""}, ""},
		{movedEdgeKey{"[[missing]]", 4, false, ""}, ""},
		{movedEdgeKey{"[[other]]", 1, false, ""}, "Second.md"},
		{movedEdgeKey{"[[repeat]]", 5, false, ""}, "First.md"},
		{movedEdgeKey{"[[absent]]", 1, false, ""}, ""},
		{movedEdgeKey{"[[null-line]]", 0, false, ""}, ""},
	}
	for _, c := range cases {
		if got := targets[c.key]; got != c.want {
			t.Errorf("%+v = %q, want %q", c.key, got, c.want)
		}
	}
}
