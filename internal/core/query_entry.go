package core

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/resolution"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func findEntryNode(db indexdb.Querier, spec EntrySpec) (int64, NodeInfo, error) {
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

func findEntryByKey(db indexdb.Querier, key vaultpath.NodeKey, notFound error) (int64, NodeInfo, error) {
	id, err := getNodeID(db, key)
	if err != nil {
		if errors.Is(err, indexdb.ErrNoRows) {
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

func findEntryByFile(db indexdb.Querier, file string) (int64, NodeInfo, error) {
	path := vaultpath.Normalize(file)
	id, info, err := findEntryByKey(db, path.NoteKey(), indexdb.ErrNoRows)
	if !errors.Is(err, indexdb.ErrNoRows) {
		return id, info, err
	}
	return findEntryByKey(db, path.AssetKey(), fmt.Errorf("%w: %s", ErrFileNotRegistered, path))
}

func findEntryByTag(db indexdb.Querier, tag string) (int64, NodeInfo, error) {
	if !strings.HasPrefix(tag, "#") {
		tag = "#" + tag
	}
	return findEntryByKey(db, vaultpath.TagName(tag), fmt.Errorf("tag not in index: %s: %w", tag, ErrEntryNotFound))
}

func findEntryByPhantom(db indexdb.Querier, name string) (int64, NodeInfo, error) {
	return findEntryByKey(db, vaultpath.PhantomName(name), fmt.Errorf("phantom not in index: %s: %w", name, ErrEntryNotFound))
}

func findEntryByName(db indexdb.Querier, name string) (int64, NodeInfo, error) {
	if strings.HasPrefix(name, "#") {
		return findEntryByTag(db, name)
	}

	target, err := resolution.ResolveName(&dbCandidateSource{db: db}, name)
	var ambiguous *resolution.AmbiguousBasename
	if errors.As(err, &ambiguous) {
		return 0, NodeInfo{}, fmt.Errorf("%w: %s matches %d %ss", ErrAmbiguousName, name, ambiguous.Count(), ambiguous.Type())
	}
	if err != nil {
		return 0, NodeInfo{}, err
	}
	if target.ID != 0 {
		info, err := fetchNodeInfo(db, target.ID)
		if err != nil {
			return 0, NodeInfo{}, err
		}
		return target.ID, info, nil
	}

	return findEntryByKey(db, vaultpath.PhantomName(name), fmt.Errorf("name not found: %s: %w", name, ErrEntryNotFound))
}

func fetchNodeInfo(db indexdb.Querier, nodeID int64) (NodeInfo, error) {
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
