package core

import (
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/resolution"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestBasenameUnicodeAndLiteralCandidates(t *testing.T) {
	tests := []struct {
		name, target string
		names        []string
		want         []int64
	}{
		{"ASCII case", "target", []string{"TARGET", "Other"}, []int64{1}},
		{"legacy NFD", "Café", []string{"Cafe\u0301", "Cafeteria"}, []int64{1}},
		{"Unicode case", "école", []string{"ÉCOLE", "School"}, []int64{1}},
		{"Kelvin to ASCII", "k", []string{"K", "K", "Other"}, []int64{1, 2}},
		{"dotted I to ASCII", "i", []string{"İ", "I", "Other"}, []int64{1, 2}},
		{"long s stays distinct", "s", []string{"ſ", "S"}, []int64{2}},
		{"literal patterns", "A%_*?[x]", []string{"A%_*?[x]", "A123", "Ax"}, []int64{1}},
		{"NUL before Unicode", "a\x00é", []string{"A\x00É", "A\x00E"}, []int64{1}},
		{"invalid UTF-8", "�", []string{"\xff", "Other"}, []int64{1}},
		{"miss", "Missing", []string{"Other", "別名"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openTestDB(t, filepath.Join(t.TempDir(), "index.sqlite"))
			defer db.Close()
			if err := indexdb.InitSchema(db, linkmodel.WikilinkStrict); err != nil {
				t.Fatal(err)
			}
			for i, name := range tt.names {
				if _, err := db.Exec(`INSERT INTO nodes(id,node_key,type,name,path) VALUES(?,?,'note',?,?)`, i+1, name, name, "sub/"+name+".md"); err != nil {
					t.Fatal(err)
				}
			}
			candidates, err := queryBasenameMatches(db, vaultpath.MatchNoteBasename(tt.target), linkmodel.WikilinkStrict)
			if err != nil {
				t.Fatal(err)
			}
			var ids []int64
			for _, m := range candidates.matches {
				ids = append(ids, m.ID)
			}
			// SQL does not promise candidate order.
			slices.Sort(ids)
			if !reflect.DeepEqual(ids, tt.want) {
				t.Fatalf("IDs=%v, want %v", ids, tt.want)
			}
			if len(tt.want) == 1 {
				id, _, err := findEntryByName(db, tt.target)
				if err != nil || id != tt.want[0] {
					t.Fatalf("query id=%d err=%v", id, err)
				}
				id, _, err = resolveBasenameFromDB(db, vaultpath.Normalize("sub/Source.md"), tt.target, linkOccur{})
				if err != nil || id != tt.want[0] {
					t.Fatalf("resolve id=%d err=%v", id, err)
				}
			}
		})
	}
}

func TestIndexedBasenameCandidatesKeepNodeTypesSeparate(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "index.sqlite"))
	defer db.Close()
	if err := indexdb.InitSchema(db, linkmodel.WikilinkStrict); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO nodes(id,node_key,type,name,path) VALUES
		(1,'note:path:notes/Café.MD.md','note',?,'notes/Café.MD.md'),
		(2,'asset:path:assets/Café.MD','asset',?,'assets/Café.MD')`, "Cafe\u0301.MD", "Cafe\u0301.MD"); err != nil {
		t.Fatal(err)
	}
	name := "CAFÉ.md"
	notes, err := queryBasenameMatches(db, vaultpath.MatchNoteBasename(name), linkmodel.WikilinkStrict)
	if err != nil || notes.nodeType != linkmodel.NodeTypeNote || len(notes.matches) != 1 || notes.matches[0].ID != 1 {
		t.Fatalf("note lookup = %+v, error = %v", notes, err)
	}
	assets, err := queryBasenameMatches(db, vaultpath.MatchAssetBasename(name), linkmodel.WikilinkStrict)
	if err != nil || assets.nodeType != linkmodel.NodeTypeAsset || len(assets.matches) != 1 || assets.matches[0].ID != 2 {
		t.Fatalf("asset lookup = %+v, error = %v", assets, err)
	}
	for _, want := range []int64{1, 2} {
		queryID, _, err := findEntryByName(db, name)
		if err != nil || queryID != want {
			t.Fatalf("query id = %d, error = %v, want %d", queryID, err, want)
		}
		resolveID, _, err := resolveBasenameFromDB(db, vaultpath.Normalize("source.md"), name, linkOccur{})
		if err != nil || resolveID != want {
			t.Fatalf("resolve id = %d, error = %v, want %d", resolveID, err, want)
		}
		if want == 1 {
			if _, err := db.Exec("DELETE FROM nodes WHERE id = ?", want); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func resolveBasenameFromDB(db indexdb.Querier, from vaultpath.Path, target string, _ linkOccur) (int64, string, error) {
	src := &dbCandidateSource{db: db}
	got, err := resolution.LookupBasename(src, from, target)
	if err != nil {
		return 0, "", err
	}
	return src.node(got)
}
