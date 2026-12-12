package core

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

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

func findEntryByKey(db dbExecer, key vaultpath.NodeKey, notFound error) (int64, NodeInfo, error) {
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
	path := vaultpath.Normalize(file)
	id, info, err := findEntryByKey(db, path.NoteKey(), sql.ErrNoRows)
	if !errors.Is(err, sql.ErrNoRows) {
		return id, info, err
	}
	return findEntryByKey(db, path.AssetKey(), fmt.Errorf("%w: %s", ErrFileNotRegistered, path))
}

func findEntryByTag(db dbExecer, tag string) (int64, NodeInfo, error) {
	if !strings.HasPrefix(tag, "#") {
		tag = "#" + tag
	}
	return findEntryByKey(db, vaultpath.TagName(tag), fmt.Errorf("tag not in index: %s: %w", tag, ErrEntryNotFound))
}

func findEntryByPhantom(db dbExecer, name string) (int64, NodeInfo, error) {
	return findEntryByKey(db, vaultpath.PhantomName(name), fmt.Errorf("phantom not in index: %s: %w", name, ErrEntryNotFound))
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
	for candidates, err := range indexedBasenameCandidates(db, name, linkmodel.WikilinkStrict) {
		if err != nil {
			return 0, NodeInfo{}, err
		}
		matches := candidates.matches
		if mode.UsesNearestBasename() && len(matches) > 1 {
			return 0, NodeInfo{}, fmt.Errorf("%w: %s matches %d %ss", ErrAmbiguousName, name, len(matches), candidates.nodeType)
		}
		if m, ok := pickBasenameMatch(matches); ok {
			info, err := fetchNodeInfo(db, m.id)
			if err != nil {
				return 0, NodeInfo{}, err
			}
			return m.id, info, nil
		}
		if len(matches) > 1 {
			return 0, NodeInfo{}, fmt.Errorf("%w: %s matches %d %ss", ErrAmbiguousName, name, len(matches), candidates.nodeType)
		}
	}

	return findEntryByKey(db, vaultpath.PhantomName(name), fmt.Errorf("name not found: %s: %w", name, ErrEntryNotFound))
}

func fetchNodeInfo(db dbExecer, nodeID int64) (NodeInfo, error) {
	var typ linkmodel.NodeType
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
