package indexdb

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func TestSearchUsesNodeIDIndex(t *testing.T) {
	path := indexfs.FromLocation(disk.FromOS(filepath.Join(t.TempDir(), "index.sqlite")))
	writer, err := StageBuild(path, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Discard()
	if err := writer.InitSchema(linkmodel.WikilinkNearest); err != nil {
		t.Fatal(err)
	}
	if err := writer.CloseDatabase(); err != nil {
		t.Fatal(err)
	}
	if err := writer.Publish(path); err != nil {
		t.Fatal(err)
	}

	reader, err := OpenRead(path.Disk(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if _, ok := any(reader).(Writer); ok {
		t.Fatal("reader exposes write operations")
	}

	meta, err := reader.PrepareSearchMetadata([]string{"topic"}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer meta.Close()
	var tempStore int
	if err := reader.QueryRow("PRAGMA temp_store").Scan(&tempStore); err != nil || tempStore != 2 {
		t.Fatalf("temp_store = %d, %v, want SQLite MEMORY (2)", tempStore, err)
	}

	rows, err := reader.Query("EXPLAIN QUERY PLAN "+searchSelectedMetaSQL, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var details []string
	var usesNodeID bool
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		details = append(details, detail)
		usesNodeID = usesNodeID || strings.Contains(detail, "USING INDEX idx_meta_node_id (node_id=?)")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !usesNodeID {
		t.Fatalf("query plan does not constrain idx_meta_node_id: %v", details)
	}
}
