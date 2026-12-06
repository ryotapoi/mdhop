package core

import (
	"fmt"
	"slices"
	"strings"
)

type nearestMutationTargets struct {
	promoted  map[int64]bool
	phantomed map[int64]bool
}

type nearestMutationEdge struct {
	id, targetID           int64
	targetType             NodeType
	source                 logicalPath
	targetKey, targetName  string
	raw, syntax, reference string
	kind                   LinkType
	inTable                bool
}

func (e nearestMutationEdge) occurrence(mode WikilinkMode) (linkOccur, bool) {
	var link linkOccur
	var ok bool
	switch e.kind {
	case LinkTypeWikilink, LinkTypeFrontmatterWikilink:
		link, ok = wikilinkOccurrence(e.raw, e.syntax, 0, e.inTable)
	case LinkTypeFrontmatterPath:
		return frontmatterPathOccur(e.raw, 0)
	case LinkTypeMarkdownReference:
		return markdownDestinationOccur(e.reference, e.raw, e.kind, 0)
	case LinkTypeMarkdown:
		parsed := parseBodyParagraph(bodyParagraphSource{raw: e.raw, table: e.inTable}, nil, mode)
		for _, candidate := range parsed.occurrences {
			if candidate.linkType == e.kind && candidate.rawLink == e.raw && !candidate.selfLink {
				return candidate.linkOccur, true
			}
		}
	default:
		if isTagLinkType(e.kind) {
			return linkOccur{rawLink: e.raw, target: e.raw, linkType: e.kind}, true
		}
	}
	link.linkType = e.kind
	return link, ok
}

func refreshNearestIndex(db dbExecer, rm *resolveMaps) error {
	_, err := refreshNearestTargets(db, rm)
	return err
}

func refreshNearestTargets(db dbExecer, rm *resolveMaps) (nearestMutationTargets, error) {
	var changed nearestMutationTargets
	if rm.nearest == nil {
		return changed, nil
	}
	changed = nearestMutationTargets{promoted: make(map[int64]bool), phantomed: make(map[int64]bool)}
	oldSpellings, err := loadNearestPathSpellings(db)
	if err != nil {
		return changed, err
	}
	if err := updateNearestPathSpellings(db, oldSpellings, rm.nearest.spellings); err != nil {
		return changed, err
	}
	edges, err := nearestMutationEdges(db, rm)
	if err != nil {
		return changed, err
	}

	virtualIDs := make(map[string]int64)
	for _, edge := range edges {
		link, ok := edge.occurrence(rm.mode)
		if !ok {
			return changed, fmt.Errorf("cannot resolve indexed link %q in %s", edge.raw, edge.source)
		}
		virtual, _, err := resolveLinkWithBackend(edge.source, link, buildVirtualNameResolver{rm})
		if err != nil {
			return changed, err
		}
		var targetID int64
		if virtual.key == "" {
			targetID, _, err = resolveLink(db, edge.source, link, rm)
		} else if cached, ok := virtualIDs[virtual.key]; ok {
			targetID = cached
		} else {
			targetID, err = nearestVirtualTarget(db, edge, virtual)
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
		if edge.targetType == NodeTypePhantom && virtual.key == "" {
			changed.promoted[targetID] = true
		}
		if virtual.key != "" && (edge.targetType == NodeTypeNote || edge.targetType == NodeTypeAsset) {
			changed.phantomed[edge.targetID] = true
		}
	}
	return changed, nil
}

func nearestVirtualTarget(db dbExecer, edge nearestMutationEdge, virtual buildVirtualName) (int64, error) {
	if edge.targetKey == virtual.key {
		if edge.targetName != virtual.name {
			_, err := db.Exec("UPDATE nodes SET name=? WHERE id=?", virtual.name, edge.targetID)
			return edge.targetID, err
		}
		return edge.targetID, nil
	}
	kind := NodeTypePhantom
	if isTagLinkType(edge.kind) {
		kind = NodeTypeTag
	}
	id, err := upsertNamedNode(db, virtual.key, kind, virtual.name)
	if err != nil {
		return 0, err
	}
	_, err = db.Exec("UPDATE nodes SET name=? WHERE id=? AND name!=?", virtual.name, id, virtual.name)
	return id, err
}

func nearestMutationEdges(db dbExecer, rm *resolveMaps) ([]nearestMutationEdge, error) {
	rows, err := db.Query(`SELECT e.id, e.target_id, t.type, s.path, t.node_key, t.name, e.raw_link, e.wiki_syntax,
		COALESCE(e.reference_target,''), e.link_type, e.in_table
		FROM edges e JOIN nodes s ON s.id=e.source_id JOIN nodes t ON t.id=e.target_id
		WHERE s.type=? AND s.exists_flag=1 ORDER BY e.id`, NodeTypeNote)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var edges []nearestMutationEdge
	diskParts := make(map[logicalPath][]string)
	for rows.Next() {
		var e nearestMutationEdge
		if err := rows.Scan(&e.id, &e.targetID, &e.targetType, &e.source, &e.targetKey, &e.targetName, &e.raw, &e.syntax, &e.reference, &e.kind, &e.inTable); err != nil {
			return nil, err
		}
		if _, present := rm.pathToID[e.source]; !present {
			continue
		}
		edges = append(edges, e)
		if _, known := diskParts[e.source]; !known {
			diskParts[e.source] = strings.Split(rm.nearest.originalPath(e.source), "/")
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Full build assigns virtual names from filesystem traversal order, then parser order.
	slices.SortStableFunc(edges, func(a, b nearestMutationEdge) int {
		return slices.Compare(diskParts[a.source], diskParts[b.source])
	})
	return edges, nil
}
