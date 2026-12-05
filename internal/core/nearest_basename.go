package core

import (
	"cmp"
	"maps"
	"strings"
)

type nearestBasenames struct {
	notes     map[string][]logicalPath
	assets    map[string][]logicalPath
	spellings map[logicalPath]string
}

func collectNearestBasenames(notes, assets []logicalPath, spellings map[logicalPath]string) *nearestBasenames {
	result := &nearestBasenames{
		notes:     make(map[string][]logicalPath),
		assets:    make(map[string][]logicalPath),
		spellings: spellings,
	}
	for _, path := range notes {
		key := basenameKey(path.normalized)
		result.notes[key] = append(result.notes[key], path)
	}
	for _, path := range assets {
		key := assetBasenameKey(path.normalized)
		result.assets[key] = append(result.assets[key], path)
	}
	return result
}

func (n *nearestBasenames) originalPath(path logicalPath) string {
	return cmp.Or(n.spellings[path], path.normalized)
}

func loadNearestPathSpellings(db dbExecer) (map[logicalPath]string, error) {
	rows, err := db.Query("SELECT path, spelling FROM nearest_path_spellings")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	spellings := make(map[logicalPath]string)
	for rows.Next() {
		var path logicalPath
		var spelling string
		if err := rows.Scan(&path, &spelling); err != nil {
			return nil, err
		}
		spellings[path] = spelling
	}
	return spellings, rows.Err()
}

func updateNearestPathSpellings(db dbExecer, old, current map[logicalPath]string) error {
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

func pickNearestBasename[T any](source logicalPath, candidates []T, pathOf func(T) string) (T, bool) {
	var best T
	if len(candidates) == 0 {
		return best, false
	}
	best = candidates[0]
	if len(candidates) == 1 {
		return best, true
	}
	sourceParts := strings.Split(source.normalized, "/")
	sourceDirs := sourceParts[:len(sourceParts)-1]
	bestParts := strings.Split(pathOf(best), "/")
	bestAncestor := sharedDirectories(sourceDirs, bestParts)
	for _, candidate := range candidates[1:] {
		parts := strings.Split(pathOf(candidate), "/")
		ancestor := sharedDirectories(sourceDirs, parts)
		if ancestor > bestAncestor || (ancestor == bestAncestor && compareDirectoryTraversal(parts[ancestor:], bestParts[ancestor:]) < 0) {
			best, bestParts, bestAncestor = candidate, parts, ancestor
		}
	}
	return best, true
}

func sharedDirectories(sourceDirs, parts []string) int {
	shared := 0
	for shared < min(len(sourceDirs), len(parts)-1) && sourceDirs[shared] == normalizeTextNFC(parts[shared]) {
		shared++
	}
	return shared
}

func compareDirectoryTraversal(a, b []string) int {
	for i := 0; i < min(len(a), len(b)); i++ {
		switch {
		case i == len(a)-1 && i < len(b)-1:
			return -1
		case i == len(b)-1 && i < len(a)-1:
			return 1
		}
		if order := cmp.Or(strings.Compare(matchKey(a[i]), matchKey(b[i])), strings.Compare(a[i], b[i])); order != 0 {
			return order
		}
	}
	return 0
}
