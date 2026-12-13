package core

import (
	"slices"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func TestQueryFetchesFortyThousandLinkEdges(t *testing.T) {
	const count = 40_000
	vault := newMoveVault(t, map[string]string{"related.md": "# Related\n"})
	db := openTestDB(t, dbPath(vault))
	var related int64
	if err := db.QueryRow("SELECT id FROM nodes WHERE path='related.md'").Scan(&related); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`WITH RECURSIVE ids(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM ids WHERE n < ?)
 INSERT INTO nodes (node_key, type, name, exists_flag)
 SELECT 'P:target' || n, ?, printf('target%05d', n), 0 FROM ids`, count, linkmodel.NodeTypePhantom); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO edges (source_id, target_id, link_type, raw_link, line_start, line_end)
 SELECT ?, id, ?, name, 1, 1 FROM nodes WHERE type=?`, related, linkmodel.Wikilink, linkmodel.NodeTypePhantom); err != nil {
		t.Fatal(err)
	}

	reader, closeIndex, err := openReadIndex(vault)
	if err != nil {
		t.Fatal(err)
	}
	defer closeIndex()
	rows, err := reader.Query("SELECT id FROM nodes WHERE type=? ORDER BY id", linkmodel.NodeTypePhantom)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	ids := make([]int64, 0, count)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(ids) != count {
		t.Fatalf("fixture destinations = %d, want %d", len(ids), count)
	}
	edges, err := queryFirstLinkEdges(reader, related, ids, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(edges) != count {
		t.Fatalf("retrieved edges = %d, want %d", len(edges), count)
	}
	if !slices.EqualFunc(edges[ids[count-1]], []string{"target40000"}, func(edge locationEdge, raw string) bool {
		return edge.path == "related.md" && edge.rawLink == raw && edge.lineStart == 1
	}) {
		t.Fatalf("last destination edges = %+v", edges[ids[count-1]])
	}
}
