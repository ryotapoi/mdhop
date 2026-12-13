package core

import (
	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type indexedMarkdownPathEdge struct {
	rewriteEntry
	targetID   int64
	targetType linkmodel.NodeType
	target     vaultpath.Path
	link       linkOccur
}

func indexedMarkdownPathEdges(db indexdb.Querier, mode linkmodel.WikilinkMode) ([]indexedMarkdownPathEdge, error) {
	typeSQL, args := indexdb.LinkTypeIn("e.link_type", markdownDestinationLinkTypes)
	rows, err := db.Query(`SELECT e.id, e.target_id, t.type, COALESCE(t.path, ''), e.source_id, s.path, e.raw_link,
		COALESCE(e.reference_target, ''), e.link_type, e.in_table, e.line_start
		FROM edges e JOIN nodes s ON s.id = e.source_id JOIN nodes t ON t.id = e.target_id
		WHERE `+typeSQL+` ORDER BY e.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var edges []indexedMarkdownPathEdge
	for rows.Next() {
		var edge indexedMarkdownPathEdge
		var text indexedLinkText
		if err := rows.Scan(&edge.edgeID, &edge.targetID, &edge.targetType, &edge.target, &edge.sourceID, &edge.sourcePath,
			&text.raw, &text.reference, &text.kind, &text.inTable, &edge.lineStart); err != nil {
			return nil, err
		}
		link, ok := text.occurrence(mode)
		if !ok {
			continue
		}
		edge.rawLink, edge.linkType, edge.inTable = text.raw, text.kind, text.inTable
		edge.link = link
		edges = append(edges, edge)
	}
	return edges, rows.Err()
}

func (rm *resolveMaps) markdownPathTarget(source vaultpath.Path, link linkOccur) vaultpath.Path {
	target, _, _ := rm.lookupLinkPath(resolveLinkPath(source, link))
	return target
}

func refreshStrictMarkdownPaths(db indexdb.Writer, rm, before *resolveMaps) (mutationTargetChanges, error) {
	var changed mutationTargetChanges
	edges, err := indexedMarkdownPathEdges(db, rm.mode)
	if err != nil {
		return changed, err
	}
	changed = mutationTargetChanges{promoted: make(map[int64]bool), phantomed: make(map[int64]bool)}
	for _, edge := range edges {
		original := before.markdownPathTarget(edge.sourcePath, edge.link)
		updated := rm.markdownPathTarget(edge.sourcePath, edge.link)
		if original == updated {
			continue
		}
		result, err := resolveLink(db, edge.sourcePath, edge.link, rm)
		if err != nil {
			return changed, err
		}
		if !result.IsSelected() {
			return changed, diagnostic.Errorf("cannot resolve indexed link %q in %s", edge.rawLink, edge.sourcePath)
		}
		targetID := result.Value().node.value
		if targetID == edge.targetID {
			continue
		}
		if _, err := db.Exec("UPDATE edges SET target_id = ? WHERE id = ?", targetID, edge.edgeID); err != nil {
			return changed, err
		}
		if edge.targetType == linkmodel.NodeTypePhantom && updated != (vaultpath.Path{}) {
			changed.promoted[targetID] = true
		}
		if updated == (vaultpath.Path{}) && (edge.targetType == linkmodel.NodeTypeNote || edge.targetType == linkmodel.NodeTypeAsset) {
			changed.phantomed[edge.targetID] = true
		}
	}
	return changed, nil
}
