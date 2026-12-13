package core

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/resolution"

	"golang.org/x/text/unicode/norm"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

// Retain the original full-row lookup for reproducible before/after measurements.
func benchmarkBasenameFullScan(db indexdb.Querier, typ linkmodel.NodeType, key string) ([]resolution.Candidate, error) {
	rows, err := db.Query(`SELECT id, name, path FROM nodes WHERE type=?`, typ)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var matches []resolution.Candidate
	for rows.Next() {
		var m resolution.Candidate
		var name, path string
		if err := rows.Scan(&m.ID, &name, &path); err != nil {
			return nil, err
		}
		if strings.ToLower(vaultpath.NFC(name)) == key {
			m.Path = vaultpath.Normalize(path)
			matches = append(matches, m)
		}
	}
	return matches, rows.Err()
}

func BenchmarkBasenameLookup(b *testing.B) {
	cases := []struct {
		size                      int
		background, target, shape string
		typ                       linkmodel.NodeType
	}{
		{1000, "ASCII", "ASCII", "unique", linkmodel.NodeTypeNote},
		{10000, "ASCII", "ASCII", "unique", linkmodel.NodeTypeNote},
		{100000, "ASCII", "ASCII", "unique", linkmodel.NodeTypeNote},
		{100000, "ASCII", "NFC", "root", linkmodel.NodeTypeNote},
		{100000, "ASCII", "NFD", "ambiguous", linkmodel.NodeTypeNote},
		{100000, "ASCII", "ASCII", "miss", linkmodel.NodeTypeNote},
		{100000, "NFC", "NFC", "unique", linkmodel.NodeTypeNote},
		{100000, "NFD", "NFD", "unique", linkmodel.NodeTypeNote},
		{100000, "ASCII", "ASCII", "unique", linkmodel.NodeTypeAsset},
	}
	for _, tc := range cases {
		b.Run(fmt.Sprintf("%d/%s/%s/%s/%s", tc.size, tc.background, tc.target, tc.shape, tc.typ), func(b *testing.B) {
			file := filepath.Join(b.TempDir(), "index.sqlite")
			db, err := openSQLiteFixture(indexfs.FromLocation(disk.Path(file)))
			if err != nil {
				b.Fatal(err)
			}
			defer db.Close()
			if err := indexdb.InitSchema(db, linkmodel.WikilinkStrict); err != nil {
				b.Fatal(err)
			}
			tx, err := db.Begin()
			if err != nil {
				b.Fatal(err)
			}
			stmt, err := tx.Prepare(`INSERT INTO nodes(node_key,type,name,path) VALUES(?,?,?,?)`)
			if err != nil {
				b.Fatal(err)
			}
			for i := 0; i < tc.size; i++ {
				name := fmt.Sprintf("Note%06d", i)
				if tc.background != "ASCII" {
					name = "Café" + name
				}
				if tc.background == "NFD" {
					name = norm.NFD.String(name)
				}
				if _, err := stmt.Exec(fmt.Sprintf("row%d", i), tc.typ, name, fmt.Sprintf("sub/%d.md", i)); err != nil {
					b.Fatal(err)
				}
			}
			target := "Target"
			if tc.target != "ASCII" {
				target = "Café"
			}
			stored := target
			if tc.target == "NFD" {
				stored = norm.NFD.String(target)
			}
			if tc.shape != "miss" {
				paths := []string{"sub/Target.md"}
				if tc.shape == "root" {
					paths = append(paths, "Target.md")
				}
				if tc.shape == "ambiguous" {
					paths = append(paths, "other/Target.md")
				}
				for i, p := range paths {
					if _, err := stmt.Exec(fmt.Sprintf("target%d", i), tc.typ, stored, p); err != nil {
						b.Fatal(err)
					}
				}
			}
			if err := stmt.Close(); err != nil {
				b.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				b.Fatal(err)
			}
			key := strings.ToLower(target)
			for _, impl := range []struct {
				name   string
				lookup func(indexdb.Querier, linkmodel.NodeType, string) ([]resolution.Candidate, error)
			}{{"full_scan", benchmarkBasenameFullScan}, {"prefilter", benchmarkBasenamePrefilter}} {
				for _, mode := range []string{"warm", "open"} {
					if mode == "open" && (tc.size != 100000 || tc.shape != "unique" || tc.typ != linkmodel.NodeTypeNote || tc.target != tc.background) {
						continue
					}
					b.Run(impl.name+"/"+mode, func(b *testing.B) {
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							conn := db
							if mode == "open" {
								var err error
								conn, err = openSQLiteFixture(indexfs.FromLocation(disk.Path(file)))
								if err != nil {
									b.Fatal(err)
								}
							}
							matches, err := impl.lookup(conn, tc.typ, key)
							if mode == "open" {
								if closeErr := conn.Close(); closeErr != nil {
									b.Fatal(closeErr)
								}
							}
							if err != nil {
								b.Fatal(err)
							}
							want := 1
							if tc.shape == "miss" {
								want = 0
							}
							if tc.shape == "root" || tc.shape == "ambiguous" {
								want = 2
							}
							if len(matches) != want {
								b.Fatalf("matches=%d, want %d", len(matches), want)
							}
						}
					})
				}
			}
		})
	}
}

func benchmarkBasenamePrefilter(db indexdb.Querier, nodeType linkmodel.NodeType, name string) ([]resolution.Candidate, error) {
	if nodeType == linkmodel.NodeTypeAsset {
		candidates, err := queryBasenameMatches(db, vaultpath.MatchAssetBasename(name), linkmodel.WikilinkStrict)
		return candidates.matches, err
	}
	candidates, err := queryBasenameMatches(db, vaultpath.MatchNoteBasename(name), linkmodel.WikilinkStrict)
	return candidates.matches, err
}
