package core

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type mutationTargetChanges struct {
	promoted  map[int64]bool
	phantomed map[int64]bool
}

type nearestMutationEdge struct {
	id, targetID          int64
	targetType            linkmodel.NodeType
	source                vaultpath.Path
	targetKey, targetName string
	indexedLinkText
}

func refreshNearestIndex(db indexdb.Writer, rm *resolveMaps) error {
	_, err := refreshNearestTargets(db, rm, nil)
	return err
}

type nearestMutationChange struct {
	sources        []int64
	removed        []int64
	added          []vaultpath.Path
	virtualTargets map[int64]bool
}

func (c *nearestMutationChange) collectVirtualTargets(db indexdb.Querier) error {
	for _, source := range c.sources {
		rows, err := db.Query(`SELECT DISTINCT t.id FROM edges e JOIN nodes t ON t.id=e.target_id
			WHERE e.source_id=? AND `+indexdb.In("t.type", "?, ?"), source, linkmodel.NodeTypePhantom, linkmodel.NodeTypeTag)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			c.virtualTargets[id] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return nil
}

func refreshNearestTargets(db indexdb.Writer, rm *resolveMaps, change *nearestMutationChange) (mutationTargetChanges, error) {
	var changed mutationTargetChanges
	if !rm.mode.UsesNearestBasename() {
		return changed, nil
	}
	changed = mutationTargetChanges{promoted: make(map[int64]bool), phantomed: make(map[int64]bool)}
	oldSpellings, err := loadNearestPathSpellings(db)
	if err != nil {
		return changed, err
	}
	if err := updateNearestPathSpellings(db, oldSpellings, rm.spellings); err != nil {
		return changed, err
	}
	if change != nil && nearestExistingSpellingChanged(rm, oldSpellings, change.added) {
		change = nil
	}
	var edges []nearestMutationEdge
	if change == nil {
		edges, err = readNearestMutationEdges(db, rm, "")
	} else {
		if err := change.collectVirtualTargets(db); err != nil {
			return changed, err
		}
		edges, err = change.affectedEdges(db, rm)
	}
	if err != nil {
		return changed, err
	}
	sortNearestMutationEdges(edges, rm)

	virtualIDs := make(map[vaultpath.NamedNodeKey]int64)
	for _, edge := range edges {
		link, ok := edge.occurrence(rm.mode)
		if !ok {
			return changed, diagnostic.Errorf("cannot resolve indexed link %q in %s", edge.raw, edge.source)
		}
		virtual, err := resolveVirtualName(edge.source, link, rm)
		if err != nil {
			return changed, err
		}
		var targetID int64
		if virtual.key == nil {
			result, err := resolveLink(db, edge.source, link, rm)
			if err != nil {
				return changed, err
			}
			if !result.IsSelected() {
				return changed, diagnostic.Errorf("cannot resolve indexed link %q in %s", edge.raw, edge.source)
			}
			targetID = result.Value().node.value
		} else if cached, ok := virtualIDs[virtual.key]; ok {
			targetID = cached
		} else {
			targetID, err = nearestVirtualTarget(db, edge, virtual, change == nil)
			if err == nil {
				virtualIDs[virtual.key] = targetID
			}
		}
		if err != nil {
			return changed, err
		}
		if targetID == edge.targetID {
			continue
		}
		if _, err := db.Exec("UPDATE edges SET target_id=? WHERE id=?", targetID, edge.id); err != nil {
			return changed, err
		}
		if change != nil {
			if edge.targetType == linkmodel.NodeTypePhantom || edge.targetType == linkmodel.NodeTypeTag {
				change.virtualTargets[edge.targetID] = true
			}
			if virtual.key != nil {
				change.virtualTargets[targetID] = true
			}
		}
		if edge.targetType == linkmodel.NodeTypePhantom && virtual.key == nil {
			changed.promoted[targetID] = true
		}
		if virtual.key != nil && (edge.targetType == linkmodel.NodeTypeNote || edge.targetType == linkmodel.NodeTypeAsset) {
			changed.phantomed[edge.targetID] = true
		}
	}
	if change != nil {
		return changed, refreshNearestVirtualNames(db, rm, change.virtualTargets)
	}
	return changed, nil
}

func nearestVirtualTarget(db indexdb.Writer, edge nearestMutationEdge, virtual buildVirtualName, rename bool) (int64, error) {
	if edge.targetKey == virtual.key.String() {
		if rename && edge.targetName != virtual.name {
			_, err := db.Exec("UPDATE nodes SET name=? WHERE id=?", virtual.name, edge.targetID)
			return edge.targetID, err
		}
		return edge.targetID, nil
	}
	kind := linkmodel.NodeTypePhantom
	if edge.kind.IsTag() {
		kind = linkmodel.NodeTypeTag
	}
	id, err := upsertNamedNode(db, virtual.key, kind, virtual.name)
	if err != nil || !rename {
		return id, err
	}
	_, err = db.Exec("UPDATE nodes SET name=? WHERE id=? AND name!=?", virtual.name, id, virtual.name)
	return id, err
}

func readNearestMutationEdges(db indexdb.Querier, rm *resolveMaps, filter string, args ...any) ([]nearestMutationEdge, error) {
	rows, err := db.Query(`SELECT e.id, e.target_id, t.type, s.path, t.node_key, t.name, e.raw_link, e.wiki_syntax,
		COALESCE(e.reference_target,''), e.link_type, e.in_table
		FROM edges e JOIN nodes s ON s.id=e.source_id JOIN nodes t ON t.id=e.target_id
		WHERE s.type=? AND s.exists_flag=1`+filter+` ORDER BY e.id`, append([]any{linkmodel.NodeTypeNote}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var edges []nearestMutationEdge
	for rows.Next() {
		var e nearestMutationEdge
		if err := rows.Scan(&e.id, &e.targetID, &e.targetType, &e.source, &e.targetKey, &e.targetName, &e.raw, &e.syntax, &e.reference, &e.kind, &e.inTable); err != nil {
			return nil, err
		}
		if _, present := rm.pathToID[e.source]; !present {
			continue
		}
		edges = append(edges, e)
	}
	return edges, rows.Err()
}

func sortNearestMutationEdges(edges []nearestMutationEdge, rm *resolveMaps) {
	diskParts := make(map[vaultpath.Path][]string)
	for _, edge := range edges {
		if _, known := diskParts[edge.source]; !known {
			diskParts[edge.source] = strings.Split(rm.originalPath(edge.source), "/")
		}
	}
	// Full build assigns virtual names from filesystem traversal order, then parser order.
	slices.SortStableFunc(edges, func(a, b nearestMutationEdge) int {
		return slices.Compare(diskParts[a.source], diskParts[b.source])
	})
}

func nearestExistingSpellingChanged(rm *resolveMaps, old map[vaultpath.Path]string, added []vaultpath.Path) bool {
	if maps.Equal(old, rm.spellings) {
		return false
	}
	for path, spelling := range old {
		if _, exists := rm.indexedFile(path); exists && rm.spellings[path] != spelling {
			return true
		}
	}
	for path := range rm.spellings {
		if old[path] == "" && !slices.Contains(added, path) {
			return true
		}
	}
	return false
}

func (c *nearestMutationChange) affectedEdges(db indexdb.Querier, rm *resolveMaps) ([]nearestMutationEdge, error) {
	if len(c.added) > 0 {
		ids, err := nearestEdgesToAddedCandidates(db, rm, c.added)
		if err != nil {
			return nil, err
		}
		return readNearestEdgesByID(db, rm, "e.id", ids)
	}
	return readNearestEdgesByID(db, rm, "e.target_id", c.removed)
}

func readNearestEdgesByID(db indexdb.Querier, rm *resolveMaps, column string, ids []int64) ([]nearestMutationEdge, error) {
	var edges []nearestMutationEdge
	for batch := range slices.Chunk(ids, 500) {
		args := make([]any, len(batch))
		for i, id := range batch {
			args[i] = id
		}
		found, err := readNearestMutationEdges(db, rm, " AND "+indexdb.In(column, indexdb.Placeholders(len(batch))), args...)
		if err != nil {
			return nil, err
		}
		edges = append(edges, found...)
	}
	return edges, nil
}

func nearestEdgesToAddedCandidates(db indexdb.Querier, rm *resolveMaps, added []vaultpath.Path) ([]int64, error) {
	tagSQL, args := tagLinkTypeSQLIn("link_type")
	rows, err := db.Query(`SELECT id, source_id, raw_link, wiki_syntax, COALESCE(reference_target,''), link_type, in_table
		FROM edges WHERE NOT (`+tagSQL+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type sourceDirectory struct {
		path vaultpath.Path
		dir  string
	}
	addedPaths := make(map[vaultpath.Path]bool, len(added))
	for _, path := range added {
		addedPaths[path] = true
	}
	sources := make(map[int64]sourceDirectory, len(rm.pathToID))
	for path, id := range rm.pathToID {
		if !addedPaths[path] {
			sources[id] = sourceDirectory{path: path, dir: filepath.Dir(path.String())}
		}
	}
	newFiles := resolveMapsForMode(added, nil, rm.mode, nil)
	type dependency struct {
		raw, syntax, reference, kind, dir string
		inTable                           bool
	}
	var affected []int64
	canReachNewFile := make(map[dependency]bool)
	for rows.Next() {
		var id, sourceID int64
		var text indexedLinkText
		if err := rows.Scan(&id, &sourceID, &text.raw, &text.syntax, &text.reference, &text.kind, &text.inTable); err != nil {
			return nil, err
		}
		source, exists := sources[sourceID]
		if !exists {
			continue
		}
		key := dependency{text.raw, text.syntax, text.reference, text.kind.String(), source.dir, text.inTable}
		canReach, known := canReachNewFile[key]
		if !known {
			link, ok := text.occurrence(rm.mode)
			if !ok {
				return nil, diagnostic.Errorf("cannot resolve indexed link %q in %s", text.raw, source.path)
			}
			target, _, err := resolveExistingLink(source.path, link, newFiles)
			if err != nil {
				return nil, err
			}
			canReach = addedPaths[target]
			canReachNewFile[key] = canReach
		}
		if canReach {
			affected = append(affected, id)
		}
	}
	return affected, rows.Err()
}

func refreshNearestVirtualNames(db indexdb.Writer, rm *resolveMaps, targets map[int64]bool) error {
	edges, err := readNearestEdgesByID(db, rm, "e.target_id", slices.Collect(maps.Keys(targets)))
	if err != nil {
		return err
	}
	sortNearestMutationEdges(edges, rm)
	for _, edge := range edges {
		if !targets[edge.targetID] {
			continue
		}
		link, ok := edge.occurrence(rm.mode)
		if !ok {
			return diagnostic.Errorf("cannot resolve indexed link %q in %s", edge.raw, edge.source)
		}
		virtual, err := resolveVirtualName(edge.source, link, rm)
		if err != nil {
			return err
		}
		if virtual.name != edge.targetName {
			if _, err := db.Exec("UPDATE nodes SET name=? WHERE id=?", virtual.name, edge.targetID); err != nil {
				return err
			}
		}
		delete(targets, edge.targetID)
	}
	return nil
}
