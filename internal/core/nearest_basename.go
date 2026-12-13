package core

import (
	"maps"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func loadNearestPathSpellings(db indexdb.Querier) (map[vaultpath.Path]string, error) {
	rows, err := db.Query("SELECT path, spelling FROM nearest_path_spellings")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	spellings := make(map[vaultpath.Path]string)
	for rows.Next() {
		var path vaultpath.Path
		var spelling string
		if err := rows.Scan(&path, &spelling); err != nil {
			return nil, err
		}
		spellings[path] = spelling
	}
	return spellings, rows.Err()
}

func updateNearestPathSpellings(db indexdb.Writer, old, current map[vaultpath.Path]string) error {
	if maps.Equal(old, current) {
		return nil
	}
	for path := range old {
		if _, ok := current[path]; !ok {
			if _, err := db.Exec("DELETE FROM nearest_path_spellings WHERE path=?", path); err != nil {
				return err
			}
		}
	}
	for path, spelling := range current {
		if old[path] != spelling {
			if _, err := db.Exec("INSERT OR REPLACE INTO nearest_path_spellings(path, spelling) VALUES(?,?)", path, spelling); err != nil {
				return err
			}
		}
	}
	return nil
}
