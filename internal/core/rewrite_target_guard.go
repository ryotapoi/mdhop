package core

import "github.com/ryotapoi/mdhop/internal/diagnostic"

type markdownOverlap struct {
	start     int
	original  linkOccur
	candidate linkOccur
	inLabel   bool
}

func parseRewrittenMarkdownOverlaps(candidate string, lineNum int, definitions map[string]markdownReferenceDefinition, labels []markdownOverlap) {
	if len(labels) == 0 {
		return
	}
	boundaries := scanMarkdownBoundaries(candidate, lineNum)
	for _, span := range markdownSpans(candidate, definitions, boundaries) {
		for len(labels) > 0 && labels[0].start < span.start {
			labels = labels[1:]
		}
		if len(labels) == 0 {
			return
		}
		if span.start == labels[0].start && span.typ == labels[0].original.linkType {
			if link, ok := markdownDestinationOccur(span.destination, candidate[span.start:span.end], span.typ, boundaries.line[span.start]); ok {
				link.inTable = labels[0].original.inTable
				labels[0].candidate = link
			}
		}
	}
}

type indexedRewriteTarget struct {
	id   int64
	link bodyRewriteKey
	path string
}

func existingRewriteTargets(db dbExecer, sourceID int64) ([]indexedRewriteTarget, error) {
	rows, err := db.Query(`SELECT e.id, e.raw_link, e.link_type, e.line_start, e.in_table, e.wiki_syntax, tn.path
		FROM edges e
		JOIN nodes tn ON tn.id = e.target_id AND tn.exists_flag = 1 AND tn.type IN (?, ?)
		WHERE e.source_id = ? ORDER BY e.id`, NodeTypeNote, NodeTypeAsset, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var targets []indexedRewriteTarget
	for rows.Next() {
		var edge indexedRewriteTarget
		if err := rows.Scan(&edge.id, &edge.link.raw, &edge.link.kind, &edge.link.line, &edge.link.inTable, &edge.link.wikiSyntax, &edge.path); err != nil {
			return nil, err
		}
		targets = append(targets, edge)
	}
	return targets, rows.Err()
}

func rewriteKey(link linkOccur) bodyRewriteKey {
	return bodyRewriteKey{link.lineStart, link.rawLink, link.linkType, link.inTable, link.wikiSyntax}
}

func prepareReindexedRewrites(db dbExecer, linkKeys []string, files []preparedFileRewrite, rm *resolveMaps, movedFromTo map[string]string) error {
	for i := range files {
		file := &files[i]
		file.parsed = parseLinksWithLinkKeys(string(file.candidate), linkKeys)
		if err := validateParsedLinks(file.path, file.parsed.Links, rm); err != nil {
			return err
		}
		targets, err := existingRewriteTargets(db, file.entries[0].sourceID)
		if err != nil {
			return err
		}
		replaced := make(map[int64]bodyRewriteKey, len(file.entries))
		for _, entry := range file.entries {
			replaced[entry.edgeID] = entry.replacementKey()
		}
		labels := make(map[bodyRewriteKey][]linkOccur, len(file.markdownOverlaps))
		for _, label := range file.markdownOverlaps {
			key := rewriteKey(label.original)
			labels[key] = append(labels[key], label.candidate)
		}
		occurrences := make(map[bodyRewriteKey][]linkOccur)
		for _, link := range file.parsed.Links {
			if isPathLinkType(link.linkType) {
				key := rewriteKey(link)
				occurrences[key] = append(occurrences[key], link)
			}
		}
		for _, edge := range targets {
			key := edge.link
			if changed := labels[key]; len(changed) > 0 {
				labels[key] = changed[1:]
				key = rewriteKey(changed[0])
			} else if replacement, ok := replaced[edge.id]; ok {
				key = replacement
			}
			var candidate linkOccur
			if matches := occurrences[key]; len(matches) > 0 {
				candidate = matches[0]
				occurrences[key] = matches[1:]
			}
			if err := validateRewrittenTarget(file.path, file.path, edge, candidate, rm, movedFromTo); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateMovedMarkdownLabels(db dbExecer, files []movedFileRewrite, dm *dirMoveMaps) error {
	for _, file := range files {
		if len(file.markdownOverlaps) == 0 {
			continue
		}
		targets, err := existingRewriteTargets(db, file.move.nodeID)
		if err != nil {
			return err
		}
		byLink := make(map[bodyRewriteKey]indexedRewriteTarget, len(targets))
		for _, edge := range targets {
			byLink[edge.link] = edge
		}
		for _, label := range file.markdownOverlaps {
			if !label.inLabel {
				continue
			}
			if edge, ok := byLink[rewriteKey(label.original)]; ok {
				if err := validateRewrittenTarget(file.move.from, file.move.to, edge, label.candidate, dm.rm, dm.movedFromTo); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func validateRewrittenTarget(source, candidateSource string, before indexedRewriteTarget, candidate linkOccur, rm *resolveMaps, movedFromTo map[string]string) error {
	expected := NormalizePath(before.path)
	if to, ok := movedFromTo[expected]; ok {
		expected = to
	}
	if candidate.rawLink != "" {
		resolved, _, err := resolveLinkWithBackend(candidateSource, candidate, dryLinkResolver{rm: rm})
		if err != nil {
			return err
		}
		if resolved == expected {
			return nil
		}
	}
	return diagnostic.Errorf("link %q in %s at line %d would no longer resolve to %s after this operation", before.link.raw, source, before.link.line, expected)
}
