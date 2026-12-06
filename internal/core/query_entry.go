package core

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// findEntryNode resolves an EntrySpec to a node ID and NodeInfo.
func findEntryNode(db dbExecer, spec EntrySpec) (int64, NodeInfo, error) {
	count := 0
	if spec.File != "" {
		count++
	}
	if spec.Tag != "" {
		count++
	}
	if spec.Phantom != "" {
		count++
	}
	if spec.Name != "" {
		count++
	}
	if count == 0 {
		return 0, NodeInfo{}, errors.New("no entry specified: provide --file, --tag, --phantom, or --name")
	}
	if count > 1 {
		return 0, NodeInfo{}, errors.New("multiple entry specs: provide exactly one of --file, --tag, --phantom, --name")
	}

	if spec.File != "" {
		return findEntryByFile(db, spec.File)
	}
	if spec.Tag != "" {
		return findEntryByTag(db, spec.Tag)
	}
	if spec.Phantom != "" {
		return findEntryByPhantom(db, spec.Phantom)
	}
	return findEntryByName(db, spec.Name)
}

func findEntryByKey(db dbExecer, key string, notFound error) (int64, NodeInfo, error) {
	id, err := getNodeID(db, key)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, NodeInfo{}, notFound
		}
		return 0, NodeInfo{}, err
	}
	info, err := fetchNodeInfo(db, id)
	if err != nil {
		return 0, NodeInfo{}, err
	}
	return id, info, nil
}

func findEntryByFile(db dbExecer, file string) (int64, NodeInfo, error) {
	path := NormalizePath(file)
	id, info, err := findEntryByKey(db, noteKey(path), sql.ErrNoRows)
	if !errors.Is(err, sql.ErrNoRows) {
		return id, info, err
	}
	return findEntryByKey(db, assetKey(path), fmt.Errorf("%w: %s", ErrFileNotRegistered, path))
}

func findEntryByTag(db dbExecer, tag string) (int64, NodeInfo, error) {
	if !strings.HasPrefix(tag, "#") {
		tag = "#" + tag
	}
	return findEntryByKey(db, tagKey(tag), fmt.Errorf("tag not in index: %s: %w", tag, ErrEntryNotFound))
}

func findEntryByPhantom(db dbExecer, name string) (int64, NodeInfo, error) {
	return findEntryByKey(db, phantomKey(name), fmt.Errorf("phantom not in index: %s: %w", name, ErrEntryNotFound))
}

func findEntryByName(db dbExecer, name string) (int64, NodeInfo, error) {
	if strings.HasPrefix(name, "#") {
		return findEntryByTag(db, name)
	}

	mode, err := wikilinkModeFromIndex(db)
	if err != nil {
		return 0, NodeInfo{}, err
	}
	// Notes take precedence over assets. Only strict uses root priority.
	lower := matchKey(name)
	for _, typ := range []NodeType{NodeTypeNote, NodeTypeAsset} {
		matches, err := queryBasenameMatches(db, typ, lower)
		if err != nil {
			return 0, NodeInfo{}, err
		}
		if mode.usesNearestBasename() && len(matches) > 1 {
			return 0, NodeInfo{}, fmt.Errorf("%w: %s matches %d %ss", ErrAmbiguousName, name, len(matches), typ)
		}
		if m, ok := pickBasenameMatch(matches); ok {
			info, err := fetchNodeInfo(db, m.id)
			if err != nil {
				return 0, NodeInfo{}, err
			}
			return m.id, info, nil
		}
		if len(matches) > 1 {
			return 0, NodeInfo{}, fmt.Errorf("%w: %s matches %d %ss", ErrAmbiguousName, name, len(matches), typ)
		}
	}

	return findEntryByKey(db, phantomKey(name), fmt.Errorf("name not found: %s: %w", name, ErrEntryNotFound))
}

// fetchNodeInfo retrieves NodeInfo for a node by ID.
func fetchNodeInfo(db dbExecer, nodeID int64) (NodeInfo, error) {
	var typ NodeType
	var name, path string
	var existsFlag int

	err := db.QueryRow(
		`SELECT type, name, COALESCE(path,''), exists_flag FROM nodes WHERE id = ?`,
		nodeID,
	).Scan(&typ, &name, &path, &existsFlag)
	if err != nil {
		return NodeInfo{}, err
	}

	return NodeInfo{
		Type:   typ,
		Name:   name,
		Path:   path,
		Exists: existsFlag == 1,
	}, nil
}
