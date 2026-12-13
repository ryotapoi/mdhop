package core

import (
	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/linkparse"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type markdownOverlap struct {
	start     int
	original  linkOccur
	candidate linkOccur
	inLabel   bool
}

func parseRewrittenMarkdownOverlaps(candidate string, labels []markdownOverlap, mode linkmodel.WikilinkMode) {
	if len(labels) == 0 {
		return
	}
	for paragraph := range linkparse.ParseBody(candidate, mode) {
		for _, occ := range paragraph.Occurrences {
			if occ.SelfLink || !occ.LinkType().UsesMarkdownDestination() {
				continue
			}
			start := paragraph.Offset + occ.Start
			for len(labels) > 0 && labels[0].start < start {
				labels = labels[1:]
			}
			if len(labels) == 0 {
				return
			}
			if start == labels[0].start && occ.LinkType().IsInlineMarkdown() == labels[0].original.LinkType().IsInlineMarkdown() {
				labels[0].candidate = occ.Link
			}
		}
	}
}

type indexedRewriteTarget struct {
	id   int64
	link occurrenceKey
	path string
}

func existingRewriteTargets(db indexdb.Querier, sourceID int64) ([]indexedRewriteTarget, error) {
	rows, err := db.Query(`SELECT e.id, e.raw_link, e.link_type, e.line_start, e.in_table, e.wiki_syntax, tn.path
		FROM edges e
		JOIN nodes tn ON tn.id = e.target_id AND tn.exists_flag = 1 AND `+indexdb.In("tn.type", "?, ?")+`
		WHERE e.source_id = ? ORDER BY e.id`, linkmodel.NodeTypeNote, linkmodel.NodeTypeAsset, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var targets []indexedRewriteTarget
	for rows.Next() {
		var edge indexedRewriteTarget
		if err := rows.Scan(&edge.id, &edge.link.Raw, &edge.link.Kind, &edge.link.Line, &edge.link.InTable, &edge.link.WikiSyntax, &edge.path); err != nil {
			return nil, err
		}
		targets = append(targets, edge)
	}
	return targets, rows.Err()
}

func prepareReindexedRewrites(db indexdb.Querier, linkKeys []string, files []preparedFileRewrite, rm *resolveMaps, movedFromTo map[string]string) error {
	for i := range files {
		file := &files[i]
		file.parsed = parseIndexNote(file.path, string(file.candidate), linkKeys, rm.mode)
		if err := validateParsedLinks(file.path, file.parsed.Links, rm); err != nil {
			return err
		}
		targets, err := existingRewriteTargets(db, file.entries[0].sourceID)
		if err != nil {
			return err
		}
		replaced := make(map[int64]rewriteEntry, len(file.entries))
		for _, entry := range file.entries {
			replaced[entry.edgeID] = entry
		}
		labels := make(map[occurrenceKey][]linkOccur, len(file.markdownOverlaps))
		for _, label := range file.markdownOverlaps {
			key := label.original.Key()
			labels[key] = append(labels[key], label.candidate)
		}
		occurrences := make(map[occurrenceKey][]linkOccur)
		for _, link := range file.parsed.Links {
			if link.LinkType().PathChecked() {
				key := link.Key()
				occurrences[key] = append(occurrences[key], link)
			}
		}
		for _, edge := range targets {
			key := edge.link
			if changed := labels[key]; len(changed) > 0 {
				labels[key] = changed[1:]
				key = changed[0].Key()
			} else if replacement, ok := replaced[edge.id]; ok {
				key = replacement.replacementKey()
				if replacement.newTargetPath != (vaultpath.Path{}) {
					edge.path = replacement.newTargetPath.String()
				}
			}
			var candidate linkOccur
			if matches := occurrences[key]; len(matches) > 0 {
				candidate = matches[0]
				occurrences[key] = matches[1:]
			}
			if err := validateRewrittenTarget(file.path.String(), file.path.String(), edge, candidate, rm, movedFromTo); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateMovedMarkdownLabels(db indexdb.Querier, files []movedFileRewrite, dm *dirMoveMaps) error {
	for _, file := range files {
		if len(file.markdownOverlaps) == 0 {
			continue
		}
		targets, err := existingRewriteTargets(db, file.move.nodeID)
		if err != nil {
			return err
		}
		byLink := make(map[occurrenceKey]indexedRewriteTarget, len(targets))
		for _, edge := range targets {
			byLink[edge.link] = edge
		}
		for _, label := range file.markdownOverlaps {
			if !label.inLabel {
				continue
			}
			if edge, ok := byLink[label.original.Key()]; ok {
				if err := validateRewrittenTarget(file.move.from.String(), file.move.to.String(), edge, label.candidate, dm.rm, dm.movedFromTo); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func validateMovedNearestRewrites(linkKeys []string, files []movedFileRewrite, rm *resolveMaps) error {
	if !rm.mode.UsesNearestBasename() {
		return nil
	}
	for _, file := range files {
		planned := make(map[occurrenceKey][]outgoingRewrite)
		for _, rewrite := range file.outRewrites {
			if rewrite.targetPath == (vaultpath.Path{}) {
				continue
			}
			syntax := rewrittenWikilinkSyntax(rewrite.rawLink, rewrite.wikiSyntax, rewrite.newRawLink, rewrite.inTable)
			key := occurrenceKey{Line: rewrite.lineStart, Raw: rewrite.newRawLink, Kind: rewrite.linkType.String(), InTable: rewrite.inTable, WikiSyntax: syntax}
			planned[key] = append(planned[key], rewrite)
		}
		if len(planned) == 0 {
			continue
		}
		for _, link := range parseIndexNote(file.move.to, string(file.content), linkKeys, rm.mode).Links {
			key := link.Key()
			rewrites := planned[key]
			if len(rewrites) == 0 {
				continue
			}
			resolved, _, err := resolveExistingLink(file.move.to, link, rm)
			if err != nil || resolved != rewrites[0].targetPath {
				return diagnostic.Errorf("rewritten link %q in %s would no longer resolve to %s", link.RawLink(), file.move.to, rewrites[0].targetPath)
			}
			if len(rewrites) == 1 {
				delete(planned, key)
			} else {
				planned[key] = rewrites[1:]
			}
		}
		for _, rewrites := range planned {
			rewrite := rewrites[0]
			return &missingRewriteLink{file.move.to.String(), rewrite.lineStart, rewrite.newRawLink}
		}
	}
	return nil
}

func validateRewrittenTarget(source, candidateSource string, before indexedRewriteTarget, candidate linkOccur, rm *resolveMaps, movedFromTo map[string]string) error {
	expected := vaultpath.Normalize(before.path).String()
	if to, ok := movedFromTo[expected]; ok {
		expected = to
	}
	if candidate.RawLink() != "" {
		if rm.mode.UsesNearestBasename() && candidate.IsBasename() && candidate.RawLink() == before.link.Raw && candidate.Key().Kind == before.link.Kind {
			return nil
		}
		resolved, _, err := resolveExistingLink(vaultpath.Normalize(candidateSource), candidate, rm)
		if err != nil {
			return err
		}
		if resolved == vaultpath.Normalize(expected) {
			return nil
		}
	}
	return diagnostic.Errorf("link %q in %s at line %d would no longer resolve to %s after this operation", before.link.Raw, source, before.link.Line, expected)
}
