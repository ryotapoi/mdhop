package core

type indexedMarkdownPathEdge struct {
	rewriteEntry
	targetID   int64
	targetType NodeType
	target     logicalPath
	link       linkOccur
}

func indexedMarkdownPathEdges(db dbExecer, mode WikilinkMode) ([]indexedMarkdownPathEdge, error) {
	rows, err := db.Query(`SELECT e.id, e.target_id, t.type, COALESCE(t.path, ''), e.source_id, s.path, e.raw_link,
		COALESCE(e.reference_target, ''), e.link_type, e.in_table, e.line_start
		FROM edges e JOIN nodes s ON s.id = e.source_id JOIN nodes t ON t.id = e.target_id
		WHERE e.link_type IN (?, ?) ORDER BY e.id`, LinkTypeMarkdown, LinkTypeMarkdownReference)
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

type markdownPathChoice struct {
	target logicalPath
	legacy logicalPath
}

func (rm *resolveMaps) markdownPathChoice(source logicalPath, link linkOccur) markdownPathChoice {
	path := resolveLinkPath(source, link)
	target, _, _ := rm.lookupLinkPath(path)
	legacy := path.selfFallback
	if legacy == (logicalPath{}) {
		if fallback := legacyMarkdownPath(source, link.target); fallback != (logicalPath{}) {
			legacy, _, _ = rm.lookupPath(fallback)
		}
	}
	return markdownPathChoice{target: target, legacy: legacy}
}

func (before markdownPathChoice) retargetedByPriority(after markdownPathChoice) bool {
	return before.target != after.target && (before.target != before.legacy || after.target != after.legacy)
}

func refreshStrictMarkdownPaths(db dbExecer, rm, before *resolveMaps) (mutationTargetChanges, error) {
	var changed mutationTargetChanges
	edges, err := indexedMarkdownPathEdges(db, rm.mode)
	if err != nil {
		return changed, err
	}
	changed = mutationTargetChanges{promoted: make(map[int64]bool), phantomed: make(map[int64]bool)}
	for _, edge := range edges {
		original := before.markdownPathChoice(edge.sourcePath, edge.link)
		updated := rm.markdownPathChoice(edge.sourcePath, edge.link)
		if !original.retargetedByPriority(updated) {
			continue
		}
		targetID, _, err := resolveLink(db, edge.sourcePath, edge.link, rm)
		if err != nil {
			return changed, err
		}
		if targetID == edge.targetID {
			continue
		}
		if _, err := db.Exec("UPDATE edges SET target_id = ? WHERE id = ?", targetID, edge.edgeID); err != nil {
			return changed, err
		}
		if edge.targetType == NodeTypePhantom && updated.target != (logicalPath{}) {
			changed.promoted[targetID] = true
		}
		if updated.target == (logicalPath{}) && (edge.targetType == NodeTypeNote || edge.targetType == NodeTypeAsset) {
			changed.phantomed[edge.targetID] = true
		}
	}
	return changed, nil
}
